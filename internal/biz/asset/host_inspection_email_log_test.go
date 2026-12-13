package asset

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
)

func TestHostInspectionEmailLogGormTagsMatchSQLDefaults(t *testing.T) {
	modelType := reflect.TypeOf(HostInspectionEmailLog{})
	fields := []string{
		"ReportID",
		"BatchID",
		"ScheduleID",
		"ReceiverCount",
		"CreatedBy",
	}
	requiredTags := []string{"not null", "default:0"}

	for _, fieldName := range fields {
		field, ok := modelType.FieldByName(fieldName)
		if !ok {
			t.Fatalf("HostInspectionEmailLog missing field %s", fieldName)
		}
		tag := field.Tag.Get("gorm")
		for _, requiredTag := range requiredTags {
			if !strings.Contains(tag, requiredTag) {
				t.Errorf("%s gorm tag = %q, want to contain %q", fieldName, tag, requiredTag)
			}
		}
	}
}

func TestHostInspectionEmailLogVOUnmarshalsJSONAndFormatsTimes(t *testing.T) {
	sentAt := time.Date(2026, 6, 26, 9, 30, 45, 0, time.UTC)
	createdAt := time.Date(2026, 6, 25, 18, 20, 15, 0, time.UTC)

	log := &HostInspectionEmailLog{
		Model:                    gorm.Model{ID: 42, CreatedAt: createdAt},
		SourceType:               HostInspectionEmailLogSourceManual,
		TargetType:               HostInspectionEmailLogTargetReport,
		ReportID:                 11,
		BatchID:                  22,
		ScheduleID:               33,
		Subject:                  "巡检报告",
		ChannelIDsJSON:           hostInspectionEmailLogJSON([]uint{1, 3, 5}),
		ReceiverCount:            2,
		ReceiverEmailsMaskedJSON: hostInspectionEmailLogJSON([]string{"al***@example.com", "b***@example.com"}),
		AttachmentFormat:         "docx",
		AttachmentScope:          "single_report",
		AttachmentFilesJSON:      hostInspectionEmailLogJSON([]string{"report-11.docx", "summary.xlsx"}),
		Status:                   HostInspectionEmailLogStatusSuccess,
		ErrorMessage:             "",
		CreatedByName:            "admin",
		SentAt:                   &sentAt,
	}

	vo := hostInspectionEmailLogVO(log)
	if vo == nil {
		t.Fatal("hostInspectionEmailLogVO returned nil")
	}
	if vo.ID != 42 || vo.SourceType != HostInspectionEmailLogSourceManual || vo.TargetType != HostInspectionEmailLogTargetReport {
		t.Fatalf("basic fields = %#v", vo)
	}
	if vo.ReportID != 11 || vo.BatchID != 22 || vo.ScheduleID != 33 {
		t.Fatalf("target IDs = report:%d batch:%d schedule:%d", vo.ReportID, vo.BatchID, vo.ScheduleID)
	}
	if !reflect.DeepEqual(vo.ChannelIDs, []uint{1, 3, 5}) {
		t.Fatalf("ChannelIDs = %#v", vo.ChannelIDs)
	}
	if !reflect.DeepEqual(vo.ReceiverEmailsMasked, []string{"al***@example.com", "b***@example.com"}) {
		t.Fatalf("ReceiverEmailsMasked = %#v", vo.ReceiverEmailsMasked)
	}
	if !reflect.DeepEqual(vo.AttachmentFiles, []string{"report-11.docx", "summary.xlsx"}) {
		t.Fatalf("AttachmentFiles = %#v", vo.AttachmentFiles)
	}
	if vo.SentAt != "2026-06-26 09:30:45" {
		t.Fatalf("SentAt = %q", vo.SentAt)
	}
	if vo.CreatedAt != "2026-06-25 18:20:15" {
		t.Fatalf("CreatedAt = %q", vo.CreatedAt)
	}
}

func TestHostInspectionUseCaseListEmailLogsMapsVO(t *testing.T) {
	sentAt := time.Date(2026, 6, 26, 9, 30, 45, 0, time.UTC)
	createdAt := time.Date(2026, 6, 25, 18, 20, 15, 0, time.UTC)
	repo := &fakeExportInspectionRepo{
		emailLogs: []*HostInspectionEmailLog{{
			Model:                    gorm.Model{ID: 42, CreatedAt: createdAt},
			SourceType:               HostInspectionEmailLogSourceManual,
			TargetType:               HostInspectionEmailLogTargetReport,
			ReportID:                 21,
			BatchID:                  0,
			ScheduleID:               7,
			Subject:                  "巡检报告发送记录",
			ChannelIDsJSON:           hostInspectionEmailLogJSON([]uint{3, 9}),
			ReceiverCount:            2,
			ReceiverEmailsMaskedJSON: hostInspectionEmailLogJSON([]string{"op***@example.com", "db***@example.com"}),
			AttachmentFormat:         "docx",
			AttachmentScope:          "single_report",
			AttachmentFilesJSON:      hostInspectionEmailLogJSON([]string{"HIR-21.docx"}),
			Status:                   HostInspectionEmailLogStatusSuccess,
			CreatedByName:            "admin",
			SentAt:                   &sentAt,
		}},
	}
	uc := &HostInspectionUseCase{repo: repo}
	query := HostInspectionEmailLogQuery{
		Page:       1,
		PageSize:   10,
		TargetType: HostInspectionEmailLogTargetReport,
		ReportID:   21,
		Status:     HostInspectionEmailLogStatusSuccess,
	}

	list, total, err := uc.ListEmailLogs(context.Background(), query)
	if err != nil {
		t.Fatalf("ListEmailLogs() error = %v", err)
	}
	if total != 1 {
		t.Fatalf("total = %d, want 1", total)
	}
	if repo.emailLogQuery != query {
		t.Fatalf("query = %#v, want %#v", repo.emailLogQuery, query)
	}
	if len(list) != 1 {
		t.Fatalf("list len = %d, want 1", len(list))
	}
	got := list[0]
	if got.ID != 42 || got.Subject != "巡检报告发送记录" || got.Status != HostInspectionEmailLogStatusSuccess {
		t.Fatalf("basic VO fields = %#v", got)
	}
	if got.ReportID != 21 || got.ScheduleID != 7 || got.CreatedByName != "admin" {
		t.Fatalf("target/operator fields = %#v", got)
	}
	if !reflect.DeepEqual(got.ChannelIDs, []uint{3, 9}) {
		t.Fatalf("ChannelIDs = %#v", got.ChannelIDs)
	}
	if !reflect.DeepEqual(got.ReceiverEmailsMasked, []string{"op***@example.com", "db***@example.com"}) {
		t.Fatalf("ReceiverEmailsMasked = %#v", got.ReceiverEmailsMasked)
	}
	if !reflect.DeepEqual(got.AttachmentFiles, []string{"HIR-21.docx"}) {
		t.Fatalf("AttachmentFiles = %#v", got.AttachmentFiles)
	}
	if got.SentAt != "2026-06-26 09:30:45" || got.CreatedAt != "2026-06-25 18:20:15" {
		t.Fatalf("times = sent:%q created:%q", got.SentAt, got.CreatedAt)
	}
}

func TestMaskHostInspectionEmail(t *testing.T) {
	tests := []struct {
		name  string
		email string
		want  string
	}{
		{name: "trims whitespace and masks normal local part", email: "  alice@example.com  ", want: "al***@example.com"},
		{name: "masks two character local part", email: "bo@example.com", want: "b***@example.com"},
		{name: "masks one character local part", email: "a@example.com", want: "a***@example.com"},
		{name: "passes through invalid email", email: "not-an-email", want: "not-an-email"},
		{name: "passes through empty local part", email: "@example.com", want: "@example.com"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := maskHostInspectionEmail(tt.email); got != tt.want {
				t.Fatalf("maskHostInspectionEmail(%q) = %q, want %q", tt.email, got, tt.want)
			}
		})
	}
}

func (r *fakeExportInspectionRepo) CreateEmailLog(ctx context.Context, log *HostInspectionEmailLog) error {
	log.ID = uint(len(r.emailLogs) + 1)
	r.emailLogs = append(r.emailLogs, copyHostInspectionEmailLogForTest(log))
	return nil
}

func (r *fakeExportInspectionRepo) UpdateEmailLog(ctx context.Context, log *HostInspectionEmailLog) error {
	r.emailLogUpdates++
	if r.failUpdateOnCanceledContext {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	for i := range r.emailLogs {
		if r.emailLogs[i].ID == log.ID {
			r.emailLogs[i] = copyHostInspectionEmailLogForTest(log)
			return nil
		}
	}
	r.emailLogs = append(r.emailLogs, copyHostInspectionEmailLogForTest(log))
	return nil
}

func (r *fakeExportInspectionRepo) ListEmailLogs(ctx context.Context, query HostInspectionEmailLogQuery) ([]*HostInspectionEmailLog, int64, error) {
	r.emailLogQuery = query
	return r.emailLogs, int64(len(r.emailLogs)), nil
}

func (r *fakeScheduleInspectionRepo) CreateEmailLog(ctx context.Context, log *HostInspectionEmailLog) error {
	return nil
}

func (r *fakeScheduleInspectionRepo) UpdateEmailLog(ctx context.Context, log *HostInspectionEmailLog) error {
	return nil
}

func (r *fakeScheduleInspectionRepo) ListEmailLogs(ctx context.Context, query HostInspectionEmailLogQuery) ([]*HostInspectionEmailLog, int64, error) {
	return nil, 0, nil
}

func copyHostInspectionEmailLogForTest(log *HostInspectionEmailLog) *HostInspectionEmailLog {
	if log == nil {
		return nil
	}
	copied := *log
	if log.SentAt != nil {
		sentAt := *log.SentAt
		copied.SentAt = &sentAt
	}
	return &copied
}
