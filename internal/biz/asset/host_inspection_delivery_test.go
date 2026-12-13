package asset

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/internal/conf"
	"gorm.io/gorm"
)

func deliverySnapshotForTest(t *testing.T, notify, auto bool) string {
	t.Helper()
	yes, no := true, false
	snapshot := hostInspectionDeliverySnapshot{Schedule: HostInspectionSchedule{Name: "original schedule", NotifyEnabled: notify, NotifyEmailReportEnabled: &no, NotifyEmailAttachmentEnabled: &no, NotifyEmailAttachmentFormat: "docx", NotifyEmailReportScope: HostInspectionEmailReportScopeBatchSummary}, NotifyStatuses: `["success"]`, EmailStatuses: `["success"]`, ReceiverEmails: `["old@example.com"]`, Channels: []HostInspectionDeliveryChannel{{ID: 1, Name: "email", Type: "email", Snapshot: "saved-email-target"}, {ID: 2, Name: "webhook", Type: "webhook", Snapshot: "saved-webhook-target"}}}
	if auto {
		snapshot.Schedule.NotifyEmailReportEnabled = &yes
	}
	snapshot.Schedule.ID = 3
	raw, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
func TestInspectionDeliveriesSnapshotAndChannelDeduplication(t *testing.T) {
	batch := &HostInspectionBatch{Model: gorm.Model{ID: 7}, ScheduleID: 3, OperatorID: 8, Status: HostInspectionStatusSuccess, NotificationSnapshotJSON: deliverySnapshotForTest(t, true, true)}
	rows, err := BuildHostInspectionDeliveries(batch, time.Now())
	if err != nil || len(rows) != 2 {
		t.Fatalf("rows=%v err=%v", rows, err)
	}
	if rows[0].Purpose != HostInspectionDeliveryEmailReport || rows[1].Purpose != HostInspectionDeliveryNotify {
		t.Fatalf("purposes=%s,%s", rows[0].Purpose, rows[1].Purpose)
	}
	snapshot, err := decodeHostInspectionDeliverySnapshot(rows[0].PayloadJSON)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Schedule.NotifyEmailReceiverEmailsJSON != `["old@example.com"]` || len(snapshot.Channels) != 1 || snapshot.Channels[0].Snapshot != "saved-email-target" {
		t.Fatalf("snapshot corrupted")
	}
	// Serialization must not leak credentials or raw recipients through either the
	// queue row or the parent batch, even if directly passed to a response helper.
	serialized, _ := json.Marshal(rows[0])
	batchJSON, _ := json.Marshal(batch)
	for _, raw := range []string{string(serialized), string(batchJSON)} {
		if strings.Contains(raw, "saved-email-target") || strings.Contains(raw, "old@example.com") {
			t.Fatal("private snapshot exposed")
		}
	}
	batch.NotificationSnapshotJSON = deliverySnapshotForTest(t, false, true)
	rows, err = BuildHostInspectionDeliveries(batch, time.Now())
	if err != nil || len(rows) != 1 || rows[0].Purpose != HostInspectionDeliveryEmailReport {
		t.Fatalf("auto only=%v %v", rows, err)
	}
	batch.Status = HostInspectionStatusFailed
	rows, err = BuildHostInspectionDeliveries(batch, time.Now())
	if err != nil || len(rows) != 0 {
		t.Fatalf("status filtering=%v %v", rows, err)
	}
}

type deliveryTestRepo struct {
	*fakeScheduleEmailLogRepo
	row         *HostInspectionDelivery
	finishError string
	finishNext  *time.Time
	finishCount int
}

func (r *deliveryTestRepo) ClaimDelivery(context.Context, time.Time) (*HostInspectionDelivery, bool, error) {
	return r.row, r.row != nil, nil
}
func (r *deliveryTestRepo) RenewDeliveryLease(context.Context, uint, string, time.Time) (bool, error) {
	return true, nil
}
func (r *deliveryTestRepo) FinishDelivery(_ context.Context, _ uint, _ string, _ time.Time, message string, next *time.Time) (bool, error) {
	r.finishError = message
	r.finishNext = next
	r.finishCount++
	return true, nil
}
func (r *deliveryTestRepo) ListDeliveries(context.Context, HostInspectionDeliveryQuery) ([]*HostInspectionDelivery, int64, error) {
	return nil, 0, nil
}
func (r *deliveryTestRepo) GetDelivery(context.Context, uint) (*HostInspectionDelivery, error) {
	return r.row, nil
}
func (r *deliveryTestRepo) RetryDelivery(context.Context, uint, uint, time.Time) (bool, error) {
	return false, nil
}

type deliveryTestDispatcher struct {
	fakeScheduleAlertDispatcher
	calls         int
	err           error
	snapshot, key string
}

func (d *deliveryTestDispatcher) SnapshotChannels(...uint) ([]HostInspectionDeliveryChannel, error) {
	return nil, nil
}
func (d *deliveryTestDispatcher) DispatchSnapshot(message HostInspectionScheduleAlertMessage, snapshot, key string) (string, error) {
	d.calls++
	d.snapshot = snapshot
	d.key = key
	return "webhook", d.err
}

func TestInspectionDeliveryFailureBackoffAndSafeError(t *testing.T) {
	now := time.Date(2026, 10, 13, 1, 0, 0, 0, time.UTC)
	batch := &HostInspectionBatch{Model: gorm.Model{ID: 7}, Status: HostInspectionStatusSuccess, NotificationSnapshotJSON: deliverySnapshotForTest(t, true, false)}
	rows, err := BuildHostInspectionDeliveries(batch, now)
	if err != nil {
		t.Fatal(err)
	}
	repo := &deliveryTestRepo{fakeScheduleEmailLogRepo: newFakeScheduleEmailLogRepo(), row: rows[1]}
	repo.row.Attempts = 2
	repo.batches[7] = batch
	dispatcher := &deliveryTestDispatcher{err: errors.New("POST https://private.example.com/hook?token=supersecret failed for old@example.com")}
	uc := NewHostInspectionScheduleUseCase(repo, nil, &HostInspectionUseCase{repo: repo}, conf.HostInspectionConfig{}, dispatcher)
	uc.now = func() time.Time { return now }
	worked, err := uc.DispatchCompletedNotificationsOnce(context.Background())
	if err != nil || !worked {
		t.Fatalf("worked=%v err=%v", worked, err)
	}
	if repo.finishNext == nil || !repo.finishNext.Equal(now.Add(2*time.Minute)) {
		t.Fatalf("next=%v", repo.finishNext)
	}
	if strings.Contains(repo.finishError, "supersecret") || strings.Contains(repo.finishError, "example.com") || repo.finishError == "" {
		t.Fatalf("unsafe error=%s", repo.finishError)
	}
	if dispatcher.snapshot != "saved-webhook-target" || dispatcher.key != repo.row.IdempotencyKey {
		t.Fatal("did not dispatch immutable snapshot/key")
	}
	dispatcher.err = nil
	_, err = uc.DispatchCompletedNotificationsOnce(context.Background())
	if err != nil || repo.finishError != "" || repo.finishNext != nil {
		t.Fatalf("success finish=%s %v %v", repo.finishError, repo.finishNext, err)
	}
	repo.row.Attempts = repo.row.MaxAttempts
	dispatcher.err = errors.New("failed")
	_, err = uc.DispatchCompletedNotificationsOnce(context.Background())
	if err != nil || repo.finishNext != nil {
		t.Fatal("retry budget not enforced")
	}
}

func TestInspectionDeliveryLogFailureCannotResendSuccessfulEmail(t *testing.T) {
	now := time.Now().UTC()
	batch := &HostInspectionBatch{Model: gorm.Model{ID: 7}, BatchNo: "HIB-test", Status: HostInspectionStatusSuccess, NotificationSnapshotJSON: deliverySnapshotForTest(t, false, true)}
	rows, err := BuildHostInspectionDeliveries(batch, now)
	if err != nil {
		t.Fatal(err)
	}
	repo := &deliveryTestRepo{fakeScheduleEmailLogRepo: newFakeScheduleEmailLogRepo(), row: rows[0]}
	repo.batches[7] = batch
	repo.updateEmailLogErr = errors.New("temporary log update failure")
	dispatcher := &deliveryTestDispatcher{}
	uc := NewHostInspectionScheduleUseCase(repo, nil, &HostInspectionUseCase{repo: repo}, conf.HostInspectionConfig{}, dispatcher)
	worked, err := uc.DispatchCompletedNotificationsOnce(context.Background())
	if err != nil || !worked {
		t.Fatalf("worked=%v err=%v", worked, err)
	}
	if dispatcher.calls != 1 || repo.finishError != "" || repo.finishNext != nil {
		t.Fatalf("successful transport was marked retryable")
	}
	if len(repo.emailLogs) != 1 {
		t.Fatal("email audit log was not retained")
	}
}
