package asset

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	"github.com/ydcloud-dy/opshub/internal/conf"
	rbacService "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"gorm.io/gorm"
)

type inspectionIssueServiceRepo struct {
	serviceFakeInspectionRepo
	assetbiz.HostInspectionFollowupRepo
	issue          *assetbiz.HostInspectionIssue
	items          []*assetbiz.HostInspectionBatchItem
	actionCalls    int
	retryCalls     int
	createdBatch   *assetbiz.HostInspectionBatch
	createdItems   []*assetbiz.HostInspectionBatchItem
	createdReports []*assetbiz.HostInspectionReport
}

func (r *inspectionIssueServiceRepo) GetInspectionIssue(context.Context, uint) (*assetbiz.HostInspectionIssue, error) {
	return r.issue, nil
}
func (r *inspectionIssueServiceRepo) ApplyInspectionIssueAction(_ context.Context, _ uint, _ assetbiz.HostInspectionIssueAction, _ assetbiz.HostInspectionOperator) (*assetbiz.HostInspectionIssue, error) {
	r.actionCalls++
	return r.issue, nil
}
func (r *inspectionIssueServiceRepo) GetBatchItems(_ context.Context, id uint) ([]*assetbiz.HostInspectionBatchItem, error) {
	if r.createdBatch != nil && id == r.createdBatch.ID {
		return r.createdItems, nil
	}
	return r.items, nil
}
func (r *inspectionIssueServiceRepo) GetBatchByID(_ context.Context, id uint) (*assetbiz.HostInspectionBatch, error) {
	if r.createdBatch != nil && id == r.createdBatch.ID {
		return r.createdBatch, nil
	}
	return r.batch, nil
}
func (r *inspectionIssueServiceRepo) CreateInspectionBatchRetry(_ context.Context, batch *assetbiz.HostInspectionBatch, items []*assetbiz.HostInspectionBatchItem, reports []*assetbiz.HostInspectionReport, _ *assetbiz.HostInspectionRetryLink) (*assetbiz.HostInspectionBatch, error) {
	r.retryCalls++
	batch.ID = 99
	r.createdBatch = batch
	r.createdItems = items
	r.createdReports = reports
	return batch, nil
}

type inspectionIssuePermissionRepo struct {
	serviceFakeAssetPermissionRepo
	view          bool
	collect       map[uint]bool
	collectChecks []uint
}

func (r *inspectionIssuePermissionRepo) CheckHostOperationPermission(_ context.Context, _ uint, hostID, operation uint) (bool, error) {
	if operation == rbacbiz.PermissionView {
		return r.view, nil
	}
	if operation == rbacbiz.PermissionCollect {
		r.collectChecks = append(r.collectChecks, hostID)
		return r.collect[hostID], nil
	}
	return false, nil
}

type inspectionIssueHostRepo struct {
	assetbiz.HostRepo
	hosts map[uint]*assetbiz.Host
}

func (r *inspectionIssueHostRepo) GetByID(_ context.Context, id uint) (*assetbiz.Host, error) {
	if host := r.hosts[id]; host != nil {
		return host, nil
	}
	return nil, errors.New("host removed")
}

func inspectionIssueTestContext(userID uint, body string) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set(rbacService.UserIdKey, userID)
	c.Set(rbacService.UsernameKey, "operator")
	c.Params = gin.Params{{Key: "id", Value: "1"}}
	c.Request = httptest.NewRequest(http.MethodPost, "/inspection/1", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	return c, w
}
func inspectionIssueResponseCode(t *testing.T, w *httptest.ResponseRecorder) int {
	t.Helper()
	var body struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body.Code
}

func TestInspectionIssueActionsRequireCurrentViewAndCollectPermissions(t *testing.T) {
	for _, tt := range []struct {
		name          string
		userID        uint
		view, collect bool
		body          string
		code          int
		calls         int
	}{
		{"anonymous", 0, true, true, `{"action":"claim","version":1}`, 403, 0},
		{"lost view", 42, false, true, `{"action":"claim","version":1}`, 403, 0},
		{"lost collect", 42, true, false, `{"action":"claim","version":1}`, 403, 0},
		{"unknown action", 42, true, true, `{"action":"resolve","version":1}`, 400, 0},
		{"ignore without reason", 42, true, true, `{"action":"ignore","version":1}`, 400, 0},
		{"arbitrary assignee rejected", 42, true, true, `{"action":"claim","version":1,"assigneeId":99}`, 400, 0},
		{"null rejected", 42, true, true, `null`, 400, 0},
		{"multiple objects rejected", 42, true, true, `{"action":"claim","version":1} {}`, 400, 0},
		{"claim own identity", 42, true, true, `{"action":"claim","version":1}`, 0, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo := &inspectionIssueServiceRepo{issue: &assetbiz.HostInspectionIssue{ID: 1, HostID: 7, Version: 1}}
			permissions := &inspectionIssuePermissionRepo{view: tt.view, collect: map[uint]bool{7: tt.collect}}
			uc := assetbiz.NewHostInspectionUseCase(repo, nil, nil, nil, nil, conf.HostInspectionConfig{}, conf.AgentConfig{})
			service := NewHostInspectionService(uc, nil, nil, rbacbiz.NewAssetPermissionUseCase(permissions), conf.HostInspectionConfig{})
			c, w := inspectionIssueTestContext(tt.userID, tt.body)
			service.ApplyIssueAction(c)
			if got := inspectionIssueResponseCode(t, w); got != tt.code || repo.actionCalls != tt.calls {
				t.Fatalf("response=%s calls=%d", w.Body.String(), repo.actionCalls)
			}
		})
	}
}

func TestInspectionBatchRetryRechecksCurrentPermissionsAndPreservesSnapshot(t *testing.T) {
	source := inspectionReplayTestBatch()
	repo := &inspectionIssueServiceRepo{serviceFakeInspectionRepo: serviceFakeInspectionRepo{batch: source}, items: []*assetbiz.HostInspectionBatchItem{{HostID: 7, Status: "failed"}, {HostID: 8, Status: "timeout"}, {HostID: 9, Status: "canceled"}, {HostID: 10, Status: "success"}}}
	permissions := &inspectionIssuePermissionRepo{view: true, collect: map[uint]bool{7: true, 8: false, 9: true, 10: true}}
	hosts := &inspectionIssueHostRepo{hosts: map[uint]*assetbiz.Host{7: {Model: gorm.Model{ID: 7}, Name: "allowed"}, 10: {Model: gorm.Model{ID: 10}, Name: "already-successful"}}}
	uc := assetbiz.NewHostInspectionUseCase(repo, hosts, nil, nil, nil, conf.HostInspectionConfig{}, conf.AgentConfig{})
	service := NewHostInspectionService(uc, nil, nil, rbacbiz.NewAssetPermissionUseCase(permissions), conf.HostInspectionConfig{})
	c, w := inspectionIssueTestContext(42, `{"idempotencyKey":"retry-once"}`)
	service.RetryFailedBatch(c)
	if inspectionIssueResponseCode(t, w) != 0 || repo.retryCalls != 1 {
		t.Fatalf("response=%s retryCalls=%d", w.Body.String(), repo.retryCalls)
	}
	if len(repo.createdReports) != 1 || repo.createdReports[0].HostID != 7 || repo.createdBatch.SkippedCount != 2 || repo.createdBatch.TotalHosts != 1 {
		t.Fatalf("retry must exclude revoked/deleted/successful hosts: batch=%#v reports=%#v", repo.createdBatch, repo.createdReports)
	}
	if repo.createdBatch.TemplateSnapshotJSON != source.TemplateSnapshotJSON || repo.createdBatch.TemplateSnapshotHash != source.TemplateSnapshotHash || repo.createdBatch.MetricWindow != source.MetricWindow || repo.createdBatch.Concurrency != source.Concurrency || repo.createdBatch.TemplateID != 5 || repo.createdBatch.TemplateVersion != 2 {
		t.Fatal("retry did not preserve original execution policy")
	}
	snapshot, err := assetbiz.DecodeHostInspectionTemplateSnapshot(repo.createdReports[0].TemplateSnapshotJSON)
	if err != nil || snapshot.ID != 5 || snapshot.Version != 2 || snapshot.Thresholds.CPUHigh != 93 || snapshot.ReportWindow != "7d" || len(snapshot.MonitorRules) != 1 || snapshot.MonitorRules[0].ID != 1 || snapshot.MonitorRules[0].Revision != 3 || repo.createdReports[0].MetricWindow != "7d" {
		t.Fatalf("host-scoped frozen policy changed: %+v %v", snapshot, err)
	}
	if repo.createdReports[0].TemplateSnapshotHash == source.TemplateSnapshotHash {
		t.Fatal("host-scoped rules must have their own evidence hash")
	}
	for _, id := range permissions.collectChecks {
		if id == 10 {
			t.Fatal("successful host should not be considered for retry")
		}
	}
	if source.Status != "partial_failed" {
		t.Fatal("original batch status changed")
	}
	other, w := inspectionIssueTestContext(99, `{}`)
	service.RetryFailedBatch(other)
	if inspectionIssueResponseCode(t, w) != 403 || repo.retryCalls != 1 {
		t.Fatalf("non-owner retry response=%s", w.Body.String())
	}
}

func inspectionReplayTestBatch() *assetbiz.HostInspectionBatch {
	snapshot := assetbiz.DefaultHostInspectionTemplateSnapshot()
	snapshot.ID, snapshot.Name, snapshot.Version = 5, "original", 2
	snapshot.MonitorMode, snapshot.ReportWindow = "selected", "7d"
	snapshot.Thresholds.CPUHigh = 93
	snapshot.MonitorRuleIDs = []uint{1, 2}
	snapshot.MonitorRules = []assetbiz.HostInspectionMonitorRule{
		{ID: 1, Revision: 3, Name: "allowed host", HostIDs: []uint{7}, Config: json.RawMessage(`{"threshold":1}`)},
		{ID: 2, Revision: 4, Name: "revoked host", HostIDs: []uint{8}, Config: json.RawMessage(`{"threshold":2}`)},
	}
	policy := &assetbiz.HostInspectionReport{MetricWindow: "7d"}
	assetbiz.ApplyHostInspectionTemplateSnapshot(policy, snapshot)
	return &assetbiz.HostInspectionBatch{Model: gorm.Model{ID: 1}, BatchNo: "source", OperatorID: 42, Status: "partial_failed", CollectMode: "quick", MetricWindow: "7d", Concurrency: 3, TemplateID: policy.TemplateID, TemplateVersion: policy.TemplateVersion, TemplateNameSnapshot: policy.TemplateNameSnapshot, TemplateSnapshotHash: policy.TemplateSnapshotHash, TemplateSnapshotJSON: policy.TemplateSnapshotJSON}
}

func TestInspectionBatchRetryRejectsUnreplayableEvidenceWithoutCreatingRun(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*assetbiz.HostInspectionBatch)
	}{
		{"missing", func(b *assetbiz.HostInspectionBatch) { b.TemplateSnapshotJSON = "" }},
		{"placeholder", func(b *assetbiz.HostInspectionBatch) { b.TemplateSnapshotJSON = `{"immutable":true}` }},
		{"null", func(b *assetbiz.HostInspectionBatch) { b.TemplateSnapshotJSON = "null" }},
		{"array", func(b *assetbiz.HostInspectionBatch) { b.TemplateSnapshotJSON = "[]" }},
		{"changed hash", func(b *assetbiz.HostInspectionBatch) { b.TemplateSnapshotHash = strings.Repeat("0", 64) }},
		{"inconsistent version", func(b *assetbiz.HostInspectionBatch) { b.TemplateVersion++ }},
		{"invalid window", func(b *assetbiz.HostInspectionBatch) { b.MetricWindow = "2h" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := inspectionReplayTestBatch()
			tc.mutate(source)
			repo := &inspectionIssueServiceRepo{serviceFakeInspectionRepo: serviceFakeInspectionRepo{batch: source}, items: []*assetbiz.HostInspectionBatchItem{{HostID: 7, Status: "failed"}}}
			permissions := &inspectionIssuePermissionRepo{view: true, collect: map[uint]bool{7: true}}
			hosts := &inspectionIssueHostRepo{hosts: map[uint]*assetbiz.Host{7: {Model: gorm.Model{ID: 7}}}}
			uc := assetbiz.NewHostInspectionUseCase(repo, hosts, nil, nil, nil, conf.HostInspectionConfig{}, conf.AgentConfig{})
			service := NewHostInspectionService(uc, nil, nil, rbacbiz.NewAssetPermissionUseCase(permissions), conf.HostInspectionConfig{})
			c, w := inspectionIssueTestContext(42, `{}`)
			service.RetryFailedBatch(c)
			if inspectionIssueResponseCode(t, w) != 400 || repo.retryCalls != 0 || repo.createdBatch != nil || !strings.Contains(w.Body.String(), "原巡检") {
				t.Fatalf("invalid evidence created a retry: %s calls=%d", w.Body.String(), repo.retryCalls)
			}
		})
	}
}
