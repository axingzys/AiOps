package asset

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	appLogger "github.com/ydcloud-dy/opshub/pkg/logger"
	"go.uber.org/zap"
)

type fakeHostInspectionEmailDispatcher struct {
	message         HostInspectionScheduleAlertMessage
	channelIDs      []uint
	emailChannelIDs []uint
	result          string
	err             error
	called          bool
	onDispatch      func()
}

func (d *fakeHostInspectionEmailDispatcher) SupportsEmail(channelIDs ...uint) (bool, error) {
	return true, nil
}

func (d *fakeHostInspectionEmailDispatcher) EmailChannelIDs(channelIDs ...uint) ([]uint, error) {
	if d.emailChannelIDs != nil {
		return append([]uint(nil), d.emailChannelIDs...), nil
	}
	return append([]uint(nil), channelIDs...), nil
}

func (d *fakeHostInspectionEmailDispatcher) Dispatch(message HostInspectionScheduleAlertMessage, channelIDs ...uint) (string, error) {
	d.called = true
	d.message = message
	d.channelIDs = append([]uint(nil), channelIDs...)
	if d.onDispatch != nil {
		d.onDispatch()
	}
	if d.result != "" || d.err != nil {
		return d.result, d.err
	}
	return "sent", nil
}

func TestBuildBatchSingleReportZipAttachment(t *testing.T) {
	now := time.Now()
	report := &HostInspectionReport{
		ReportNo:         "HIR-zip",
		HostIPSnapshot:   "10.0.0.30",
		Status:           HostInspectionStatusSuccess,
		GeneratedAt:      &now,
		FinishedAt:       &now,
		DataSourceStatus: "ok",
	}
	report.ID = 30
	batch := &HostInspectionBatch{
		BatchNo:    "HIB-zip",
		Status:     HostInspectionStatusSuccess,
		TotalHosts: 1,
	}
	batch.ID = 30
	repo := &fakeExportInspectionRepo{
		batch:   batch,
		items:   []*HostInspectionBatchItem{{ReportID: 30, HostIPSnapshot: "10.0.0.30", Status: HostInspectionStatusSuccess}},
		reports: []*HostInspectionReport{report},
	}
	uc := NewHostInspectionEmailUseCase(&HostInspectionUseCase{repo: repo}, &fakeHostInspectionEmailDispatcher{})

	attachment, err := uc.buildBatchSingleReportZipAttachment(context.Background(), repo.batch, "docx")
	if err != nil {
		t.Fatalf("buildBatchSingleReportZipAttachment() error = %v", err)
	}
	if attachment.Filename != "HIB-zip-host-reports.zip" {
		t.Fatalf("filename = %q, want HIB-zip-host-reports.zip", attachment.Filename)
	}
	if attachment.ContentType != "application/zip" {
		t.Fatalf("content type = %q, want application/zip", attachment.ContentType)
	}
	reader, err := zip.NewReader(bytes.NewReader(attachment.Data), int64(len(attachment.Data)))
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	if len(reader.File) != 1 {
		t.Fatalf("zip entries = %d, want 1", len(reader.File))
	}
	if !strings.Contains(reader.File[0].Name, "10.0.0.30-HIR-zip.docx") {
		t.Fatalf("zip entry name = %q, want host-prefixed report docx", reader.File[0].Name)
	}
}

func TestBuildBatchSingleReportZipAttachmentRejectsMissingBatch(t *testing.T) {
	now := time.Now()
	report := &HostInspectionReport{
		ReportNo:         "HIR-missing-batch",
		HostIPSnapshot:   "10.0.0.31",
		Status:           HostInspectionStatusSuccess,
		GeneratedAt:      &now,
		FinishedAt:       &now,
		DataSourceStatus: "ok",
	}
	report.ID = 31
	batch := &HostInspectionBatch{
		BatchNo:    "HIB-missing",
		Status:     HostInspectionStatusSuccess,
		TotalHosts: 1,
	}
	batch.ID = 31
	repo := &fakeExportInspectionRepo{
		items:   []*HostInspectionBatchItem{{ReportID: 31, HostIPSnapshot: "10.0.0.31", Status: HostInspectionStatusSuccess}},
		reports: []*HostInspectionReport{report},
	}
	uc := NewHostInspectionEmailUseCase(&HostInspectionUseCase{repo: repo}, &fakeHostInspectionEmailDispatcher{})

	attachment, err := uc.buildBatchSingleReportZipAttachment(context.Background(), batch, "docx")
	if err == nil {
		t.Fatal("buildBatchSingleReportZipAttachment() error = nil, want missing batch error")
	}
	if len(attachment.Data) != 0 || attachment.Filename != "" {
		t.Fatalf("attachment = %#v, want empty attachment on missing batch", attachment)
	}
}

func TestBuildBatchSingleReportZipAttachmentUsesStoredBatchNo(t *testing.T) {
	now := time.Now()
	report := &HostInspectionReport{
		ReportNo:         "HIR-stored-batch",
		HostIPSnapshot:   "10.0.0.32",
		Status:           HostInspectionStatusSuccess,
		GeneratedAt:      &now,
		FinishedAt:       &now,
		DataSourceStatus: "ok",
	}
	report.ID = 32
	staleBatch := &HostInspectionBatch{
		BatchNo:    "stale",
		Status:     HostInspectionStatusSuccess,
		TotalHosts: 1,
	}
	staleBatch.ID = 32
	storedBatch := &HostInspectionBatch{
		BatchNo:    "HIB-db",
		Status:     HostInspectionStatusSuccess,
		TotalHosts: 1,
	}
	storedBatch.ID = staleBatch.ID
	repo := &fakeExportInspectionRepo{
		batch:   storedBatch,
		items:   []*HostInspectionBatchItem{{ReportID: 32, HostIPSnapshot: "10.0.0.32", Status: HostInspectionStatusSuccess}},
		reports: []*HostInspectionReport{report},
	}
	uc := NewHostInspectionEmailUseCase(&HostInspectionUseCase{repo: repo}, &fakeHostInspectionEmailDispatcher{})

	attachment, err := uc.buildBatchSingleReportZipAttachment(context.Background(), staleBatch, "xlsx")
	if err != nil {
		t.Fatalf("buildBatchSingleReportZipAttachment() error = %v", err)
	}
	if attachment.Filename != "HIB-db-host-reports.zip" {
		t.Fatalf("filename = %q, want HIB-db-host-reports.zip", attachment.Filename)
	}
	if attachment.ContentType != "application/zip" {
		t.Fatalf("content type = %q, want application/zip", attachment.ContentType)
	}
	reader, err := zip.NewReader(bytes.NewReader(attachment.Data), int64(len(attachment.Data)))
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	if len(reader.File) != 1 {
		t.Fatalf("zip entries = %d, want 1", len(reader.File))
	}
	if !strings.HasSuffix(reader.File[0].Name, ".xlsx") {
		t.Fatalf("zip entry name = %q, want xlsx entry", reader.File[0].Name)
	}
}

func TestBuildBatchSingleReportZipAttachmentMakesEntryNamesUnique(t *testing.T) {
	now := time.Now()
	batch := &HostInspectionBatch{
		BatchNo:    "HIB-unique",
		Status:     HostInspectionStatusSuccess,
		TotalHosts: 3,
	}
	batch.ID = 33
	reports := []*HostInspectionReport{
		{ReportNo: "HIR", HostIPSnapshot: "host", Status: HostInspectionStatusSuccess, GeneratedAt: &now, FinishedAt: &now, DataSourceStatus: "ok"},
		{ReportNo: "HIR-2", HostIPSnapshot: "host", Status: HostInspectionStatusSuccess, GeneratedAt: &now, FinishedAt: &now, DataSourceStatus: "ok"},
		{ReportNo: "HIR", HostIPSnapshot: "host", Status: HostInspectionStatusSuccess, GeneratedAt: &now, FinishedAt: &now, DataSourceStatus: "ok"},
	}
	reports[0].ID = 3301
	reports[1].ID = 3302
	reports[2].ID = 3303
	repo := &fakeExportInspectionRepo{
		batch: batch,
		items: []*HostInspectionBatchItem{
			{ReportID: 3301, HostNameSnapshot: "host", Status: HostInspectionStatusSuccess},
			{ReportID: 3302, HostNameSnapshot: "host", Status: HostInspectionStatusSuccess},
			{ReportID: 3303, HostNameSnapshot: "host", Status: HostInspectionStatusSuccess},
		},
		reports: reports,
	}
	uc := NewHostInspectionEmailUseCase(&HostInspectionUseCase{repo: repo}, &fakeHostInspectionEmailDispatcher{})

	attachment, err := uc.buildBatchSingleReportZipAttachment(context.Background(), batch, "docx")
	if err != nil {
		t.Fatalf("buildBatchSingleReportZipAttachment() error = %v", err)
	}
	reader, err := zip.NewReader(bytes.NewReader(attachment.Data), int64(len(attachment.Data)))
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	if len(reader.File) != 3 {
		t.Fatalf("zip entries = %d, want 3", len(reader.File))
	}
	seen := make(map[string]struct{}, len(reader.File))
	for _, file := range reader.File {
		if _, ok := seen[file.Name]; ok {
			t.Fatalf("duplicate zip entry name %q in %#v", file.Name, reader.File)
		}
		seen[file.Name] = struct{}{}
	}
}

func TestBuildBatchSingleReportZipAttachmentRejectsNoEligibleReports(t *testing.T) {
	batch := &HostInspectionBatch{
		BatchNo:    "HIB-empty",
		Status:     HostInspectionStatusSuccess,
		TotalHosts: 2,
	}
	batch.ID = 34
	repo := &fakeExportInspectionRepo{
		batch: batch,
		items: []*HostInspectionBatchItem{
			{ReportID: 0, HostIPSnapshot: "10.0.0.34", Status: HostInspectionStatusSuccess},
			{ReportID: 3401, HostIPSnapshot: "10.0.0.35", Status: HostInspectionStatusRunning},
		},
	}
	uc := NewHostInspectionEmailUseCase(&HostInspectionUseCase{repo: repo}, &fakeHostInspectionEmailDispatcher{})

	attachment, err := uc.buildBatchSingleReportZipAttachment(context.Background(), batch, "docx")
	if err == nil {
		t.Fatal("buildBatchSingleReportZipAttachment() error = nil, want no eligible reports error")
	}
	if len(attachment.Data) != 0 || attachment.Filename != "" {
		t.Fatalf("attachment = %#v, want empty attachment on no eligible reports", attachment)
	}
}

func TestEmailHostInspectionReportWritesSuccessLog(t *testing.T) {
	report := &HostInspectionReport{
		ReportNo:         "HIR-log",
		HostIPSnapshot:   "10.0.0.21",
		Status:           HostInspectionStatusSuccess,
		ReportType:       HostInspectionReportTypeManual,
		CollectMode:      HostInspectionModeQuick,
		GeneratedAt:      hostInspectionEmailTestTime(),
		FinishedAt:       hostInspectionEmailTestTime(),
		DataSourceStatus: "ok",
	}
	report.ID = 21
	repo := &fakeExportInspectionRepo{report: report}
	dispatcher := &fakeHostInspectionEmailDispatcher{result: "email"}
	uc := NewHostInspectionEmailUseCase(&HostInspectionUseCase{repo: repo}, dispatcher)

	_, err := uc.EmailReport(context.Background(), report.ID, HostInspectionEmailRequest{
		ChannelIDs:     []uint{7},
		ReceiverEmails: []string{"ops@example.com"},
		OperatorID:     42,
		OperatorName:   "admin",
	})
	if err != nil {
		t.Fatalf("EmailReport() error = %v", err)
	}
	if len(repo.emailLogs) != 1 {
		t.Fatalf("email log count = %d, want 1", len(repo.emailLogs))
	}
	if repo.emailLogUpdates != 1 {
		t.Fatalf("email log updates = %d, want 1", repo.emailLogUpdates)
	}
	log := repo.emailLogs[0]
	if log.Status != HostInspectionEmailLogStatusSuccess {
		t.Fatalf("status = %q, want %q", log.Status, HostInspectionEmailLogStatusSuccess)
	}
	if log.TargetType != HostInspectionEmailLogTargetReport || log.SourceType != HostInspectionEmailLogSourceManual {
		t.Fatalf("source/target = %s/%s, want manual/report", log.SourceType, log.TargetType)
	}
	if log.ReportID != report.ID {
		t.Fatalf("report ID = %d, want %d", log.ReportID, report.ID)
	}
	if log.CreatedBy != 42 || log.CreatedByName != "admin" {
		t.Fatalf("created by = %d/%q, want 42/admin", log.CreatedBy, log.CreatedByName)
	}
	assertEmailLogJSON(t, log.ChannelIDsJSON, []uint{7})
	assertEmailLogJSON(t, log.ReceiverEmailsMaskedJSON, []string{"op***@example.com"})
	assertEmailLogJSON(t, log.AttachmentFilesJSON, []string{"HIR-log.docx"})
	if log.ReceiverCount != 1 {
		t.Fatalf("receiver count = %d, want 1", log.ReceiverCount)
	}
	if log.AttachmentFormat != "docx" {
		t.Fatalf("attachment format = %q, want docx", log.AttachmentFormat)
	}
	if log.AttachmentScope != "single_report" {
		t.Fatalf("attachment scope = %q, want single_report", log.AttachmentScope)
	}
	if log.SentAt == nil {
		t.Fatal("sent at is nil, want success timestamp")
	}
}

func TestEmailHostInspectionReportUpdatesLogWithCanceledRequestContext(t *testing.T) {
	report := &HostInspectionReport{
		ReportNo:         "HIR-canceled-context",
		HostIPSnapshot:   "10.0.0.24",
		Status:           HostInspectionStatusSuccess,
		ReportType:       HostInspectionReportTypeManual,
		CollectMode:      HostInspectionModeQuick,
		GeneratedAt:      hostInspectionEmailTestTime(),
		FinishedAt:       hostInspectionEmailTestTime(),
		DataSourceStatus: "ok",
	}
	report.ID = 24
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	previousLogger, previousSugar := appLogger.Log, appLogger.Sugar
	appLogger.Log = zap.NewNop()
	appLogger.Sugar = appLogger.Log.Sugar()
	defer func() {
		appLogger.Log = previousLogger
		appLogger.Sugar = previousSugar
	}()
	repo := &fakeExportInspectionRepo{
		report:                      report,
		failUpdateOnCanceledContext: true,
	}
	dispatcher := &fakeHostInspectionEmailDispatcher{
		result:     "email",
		onDispatch: cancel,
	}
	uc := NewHostInspectionEmailUseCase(&HostInspectionUseCase{repo: repo}, dispatcher)

	_, err := uc.EmailReport(ctx, report.ID, HostInspectionEmailRequest{
		ChannelIDs:     []uint{7},
		ReceiverEmails: []string{"ops@example.com"},
		OperatorID:     42,
		OperatorName:   "admin",
	})
	if err != nil {
		t.Fatalf("EmailReport() error = %v", err)
	}
	if repo.emailLogUpdates != 1 {
		t.Fatalf("email log updates = %d, want 1", repo.emailLogUpdates)
	}
	if len(repo.emailLogs) != 1 {
		t.Fatalf("email log count = %d, want 1", len(repo.emailLogs))
	}
	log := repo.emailLogs[0]
	if log.Status != HostInspectionEmailLogStatusSuccess {
		t.Fatalf("status = %q, want %q", log.Status, HostInspectionEmailLogStatusSuccess)
	}
	if log.SentAt == nil {
		t.Fatal("sent at is nil, want success timestamp")
	}
}

func TestEmailHostInspectionReportLogCreateFailureSkipsDispatch(t *testing.T) {
	report := &HostInspectionReport{
		ReportNo:         "HIR-log-create-fail",
		HostIPSnapshot:   "10.0.0.23",
		Status:           HostInspectionStatusSuccess,
		ReportType:       HostInspectionReportTypeManual,
		CollectMode:      HostInspectionModeQuick,
		GeneratedAt:      hostInspectionEmailTestTime(),
		FinishedAt:       hostInspectionEmailTestTime(),
		DataSourceStatus: "ok",
	}
	report.ID = 23
	createErr := errors.New("create log failed")
	repo := &fakeCreateEmailLogFailureRepo{
		fakeExportInspectionRepo: &fakeExportInspectionRepo{report: report},
		err:                      createErr,
	}
	dispatcher := &fakeHostInspectionEmailDispatcher{result: "email"}
	uc := NewHostInspectionEmailUseCase(&HostInspectionUseCase{repo: repo}, dispatcher)

	_, err := uc.EmailReport(context.Background(), report.ID, HostInspectionEmailRequest{
		ChannelIDs:     []uint{7},
		ReceiverEmails: []string{"ops@example.com"},
		OperatorID:     42,
		OperatorName:   "admin",
	})
	if err == nil || !strings.Contains(err.Error(), "create log failed") {
		t.Fatalf("EmailReport() error = %v, want create log failed", err)
	}
	if dispatcher.called {
		t.Fatal("dispatcher should not be called when email log creation fails")
	}
}

func TestEmailHostInspectionBatchWritesFailedLog(t *testing.T) {
	now := hostInspectionEmailTestTime()
	report := &HostInspectionReport{
		ReportNo:         "HIR-batch-log",
		HostID:           1,
		HostNameSnapshot: "host-a",
		HostIPSnapshot:   "10.0.0.22",
		Status:           HostInspectionStatusSuccess,
		HealthScore:      91,
		RiskLevel:        HostInspectionRiskLow,
		DataSourceStatus: "ok",
		GeneratedAt:      now,
		FinishedAt:       now,
	}
	report.ID = 32
	batch := &HostInspectionBatch{
		BatchNo:      "HIB-log",
		Status:       HostInspectionStatusSuccess,
		TotalHosts:   1,
		SuccessCount: 1,
		OperatorName: "admin",
	}
	batch.ID = 31
	repo := &fakeExportInspectionRepo{
		batch:   batch,
		items:   []*HostInspectionBatchItem{{HostID: 1, ReportID: report.ID, HostNameSnapshot: "host-a", HostIPSnapshot: "10.0.0.22", Status: HostInspectionStatusSuccess, HealthScore: 91, RiskLevel: HostInspectionRiskLow}},
		reports: []*HostInspectionReport{report},
	}
	dispatcher := &fakeHostInspectionEmailDispatcher{err: errors.New("smtp failed")}
	uc := NewHostInspectionEmailUseCase(&HostInspectionUseCase{repo: repo}, dispatcher)

	_, err := uc.EmailBatch(context.Background(), batch.ID, HostInspectionEmailRequest{
		ChannelIDs:     []uint{7},
		ReceiverEmails: []string{"ops@example.com"},
		OperatorID:     43,
		OperatorName:   "admin",
	})
	if err == nil || !strings.Contains(err.Error(), "smtp failed") {
		t.Fatalf("EmailBatch() error = %v, want smtp failed", err)
	}
	if len(repo.emailLogs) != 1 {
		t.Fatalf("email log count = %d, want 1", len(repo.emailLogs))
	}
	if repo.emailLogUpdates != 1 {
		t.Fatalf("email log updates = %d, want 1", repo.emailLogUpdates)
	}
	log := repo.emailLogs[0]
	if log.Status != HostInspectionEmailLogStatusFailed {
		t.Fatalf("status = %q, want %q", log.Status, HostInspectionEmailLogStatusFailed)
	}
	if log.TargetType != HostInspectionEmailLogTargetBatch || log.SourceType != HostInspectionEmailLogSourceManual {
		t.Fatalf("source/target = %s/%s, want manual/batch", log.SourceType, log.TargetType)
	}
	if log.BatchID != batch.ID {
		t.Fatalf("batch ID = %d, want %d", log.BatchID, batch.ID)
	}
	if !strings.Contains(log.ErrorMessage, "smtp failed") {
		t.Fatalf("error message = %q, want smtp failed", log.ErrorMessage)
	}
	if log.SentAt == nil {
		t.Fatal("sent at is nil, want failed timestamp")
	}
}

func TestEmailHostInspectionReportRejectsRunningReport(t *testing.T) {
	report := &HostInspectionReport{
		ReportNo:         "HIR-running",
		HostIPSnapshot:   "10.0.0.10",
		Status:           HostInspectionStatusRunning,
		ReportType:       HostInspectionReportTypeManual,
		CollectMode:      HostInspectionModeQuick,
		GeneratedAt:      hostInspectionEmailTestTime(),
		FinishedAt:       hostInspectionEmailTestTime(),
		DataSourceStatus: "ok",
	}
	report.ID = 1
	uc := NewHostInspectionEmailUseCase(
		&HostInspectionUseCase{repo: &fakeExportInspectionRepo{report: report}},
		&fakeHostInspectionEmailDispatcher{},
	)

	_, err := uc.EmailReport(context.Background(), report.ID, HostInspectionEmailRequest{
		ReceiverEmails: []string{"ops@example.com"},
	})
	if err == nil || !strings.Contains(err.Error(), "巡检报告完成后才能发送邮件") {
		t.Fatalf("EmailReport() error = %v, want running report rejection", err)
	}
}

func TestEmailHostInspectionReportSendsAttachment(t *testing.T) {
	report := &HostInspectionReport{
		ReportNo:              "HIR-email",
		HostID:                1,
		HostNameSnapshot:      "host-a",
		HostIPSnapshot:        "10.0.0.11",
		HostGroupNameSnapshot: "prod",
		Status:                HostInspectionStatusSuccess,
		ReportType:            HostInspectionReportTypeManual,
		CollectMode:           HostInspectionModeQuick,
		MetricWindow:          "1h",
		HealthScore:           96,
		RiskLevel:             HostInspectionRiskLow,
		GeneratedAt:           hostInspectionEmailTestTime(),
		FinishedAt:            hostInspectionEmailTestTime(),
		DataSourceStatus:      "ok",
	}
	report.ID = 2
	dispatcher := &fakeHostInspectionEmailDispatcher{result: "ok"}
	uc := NewHostInspectionEmailUseCase(
		&HostInspectionUseCase{repo: &fakeExportInspectionRepo{report: report}},
		dispatcher,
	)

	result, err := uc.EmailReport(context.Background(), report.ID, HostInspectionEmailRequest{
		Format:         "docx",
		ChannelIDs:     []uint{10, 20},
		ReceiverEmails: []string{"Ops@Example.com", "ops@example.com"},
	})
	if err != nil {
		t.Fatalf("EmailReport() error = %v", err)
	}
	if len(dispatcher.message.Attachments) != 1 {
		t.Fatalf("attachments len = %d, want 1", len(dispatcher.message.Attachments))
	}
	if dispatcher.message.Attachments[0].Filename != "HIR-email.docx" {
		t.Fatalf("attachment filename = %q, want HIR-email.docx", dispatcher.message.Attachments[0].Filename)
	}
	if got := dispatcher.message.DirectEmails; len(got) != 1 || got[0] != "ops@example.com" {
		t.Fatalf("direct emails = %#v, want lower-case deduped email", got)
	}
	if dispatcher.message.AlertType != "host_inspection_report_email" {
		t.Fatalf("alert type = %q", dispatcher.message.AlertType)
	}
	wantSubject := "opscenter 主机巡检报告 - 10.0.0.11 - HIR-email"
	if dispatcher.message.SubjectText != wantSubject {
		t.Fatalf("subject = %q, want %q", dispatcher.message.SubjectText, wantSubject)
	}
	if result == nil || result.Filename != "HIR-email.docx" || result.Format != "docx" || result.ReceiverCount != 1 || result.Message != "ok" {
		t.Fatalf("result = %#v", result)
	}
}

func TestEmailHostInspectionReportAllowsChannelOnlyRecipients(t *testing.T) {
	report := &HostInspectionReport{
		ReportNo:         "HIR-channel-only",
		HostIPSnapshot:   "10.0.0.14",
		Status:           HostInspectionStatusSuccess,
		ReportType:       HostInspectionReportTypeManual,
		CollectMode:      HostInspectionModeQuick,
		GeneratedAt:      hostInspectionEmailTestTime(),
		FinishedAt:       hostInspectionEmailTestTime(),
		DataSourceStatus: "ok",
	}
	report.ID = 4
	dispatcher := &fakeHostInspectionEmailDispatcher{result: "email"}
	uc := NewHostInspectionEmailUseCase(
		&HostInspectionUseCase{repo: &fakeExportInspectionRepo{report: report}},
		dispatcher,
	)

	result, err := uc.EmailReport(context.Background(), report.ID, HostInspectionEmailRequest{
		ChannelIDs: []uint{7},
	})
	if err != nil {
		t.Fatalf("EmailReport() error = %v", err)
	}
	if len(dispatcher.message.DirectEmails) != 0 {
		t.Fatalf("direct emails = %#v, want empty", dispatcher.message.DirectEmails)
	}
	if len(dispatcher.channelIDs) != 1 || dispatcher.channelIDs[0] != 7 {
		t.Fatalf("channel IDs = %#v, want %#v", dispatcher.channelIDs, []uint{7})
	}
	if result == nil || result.ReceiverCount != 0 || result.Message != "email" {
		t.Fatalf("result = %#v", result)
	}
}

func TestEmailHostInspectionReportRequiresExplicitChannel(t *testing.T) {
	report := &HostInspectionReport{
		ReportNo:         "HIR-no-channel",
		HostIPSnapshot:   "10.0.0.15",
		Status:           HostInspectionStatusSuccess,
		ReportType:       HostInspectionReportTypeManual,
		CollectMode:      HostInspectionModeQuick,
		GeneratedAt:      hostInspectionEmailTestTime(),
		FinishedAt:       hostInspectionEmailTestTime(),
		DataSourceStatus: "ok",
	}
	report.ID = 5
	dispatcher := &fakeHostInspectionEmailDispatcher{}
	uc := NewHostInspectionEmailUseCase(
		&HostInspectionUseCase{repo: &fakeExportInspectionRepo{report: report}},
		dispatcher,
	)

	_, err := uc.EmailReport(context.Background(), report.ID, HostInspectionEmailRequest{
		ReceiverEmails: []string{"ops@example.com"},
	})
	if err == nil || !strings.Contains(err.Error(), "邮件通道") {
		t.Fatalf("EmailReport() error = %v, want explicit channel rejection", err)
	}
	if dispatcher.called {
		t.Fatal("dispatcher should not be called without an explicit channel")
	}
}

func TestEmailHostInspectionReportRejectsNonEmailChannel(t *testing.T) {
	report := &HostInspectionReport{
		ReportNo:         "HIR-non-email-channel",
		HostIPSnapshot:   "10.0.0.16",
		Status:           HostInspectionStatusSuccess,
		ReportType:       HostInspectionReportTypeManual,
		CollectMode:      HostInspectionModeQuick,
		GeneratedAt:      hostInspectionEmailTestTime(),
		FinishedAt:       hostInspectionEmailTestTime(),
		DataSourceStatus: "ok",
	}
	report.ID = 6
	dispatcher := &fakeHostInspectionEmailDispatcher{emailChannelIDs: []uint{}}
	repo := &fakeExportInspectionRepo{report: report}
	uc := NewHostInspectionEmailUseCase(
		&HostInspectionUseCase{repo: repo},
		dispatcher,
	)

	_, err := uc.EmailReport(context.Background(), report.ID, HostInspectionEmailRequest{
		ChannelIDs:     []uint{7},
		ReceiverEmails: []string{"ops@example.com"},
	})
	if err == nil || !strings.Contains(err.Error(), "邮件通道") {
		t.Fatalf("EmailReport() error = %v, want email channel rejection", err)
	}
	if dispatcher.called {
		t.Fatal("dispatcher should not be called for a non-email channel")
	}
	if len(repo.emailLogs) != 0 {
		t.Fatalf("email log count = %d, want 0", len(repo.emailLogs))
	}
}

func TestEmailHostInspectionBatchDispatchesResolvedEmailChannelIDs(t *testing.T) {
	now := time.Now()
	report := &HostInspectionReport{
		ReportNo:         "HIR-batch-resolved-email",
		HostID:           1,
		HostNameSnapshot: "host-a",
		HostIPSnapshot:   "10.0.0.17",
		Status:           HostInspectionStatusSuccess,
		HealthScore:      92,
		RiskLevel:        HostInspectionRiskLow,
		DataSourceStatus: "ok",
		GeneratedAt:      &now,
		FinishedAt:       &now,
	}
	report.ID = 12
	dispatcher := &fakeHostInspectionEmailDispatcher{
		emailChannelIDs: []uint{9},
	}
	repo := &fakeExportInspectionRepo{
		batch:   &HostInspectionBatch{BatchNo: "HIB-email-resolved", Status: HostInspectionStatusSuccess, TotalHosts: 1, SuccessCount: 1, OperatorName: "admin"},
		items:   []*HostInspectionBatchItem{{HostID: 1, ReportID: 12, HostNameSnapshot: "host-a", HostIPSnapshot: "10.0.0.17", Status: HostInspectionStatusSuccess, HealthScore: 92, RiskLevel: HostInspectionRiskLow}},
		reports: []*HostInspectionReport{report},
	}
	uc := NewHostInspectionEmailUseCase(
		&HostInspectionUseCase{repo: repo},
		dispatcher,
	)

	_, err := uc.EmailBatch(context.Background(), 1, HostInspectionEmailRequest{
		ChannelIDs:     []uint{0, 9, 9},
		ReceiverEmails: []string{"ops@example.com"},
	})
	if err != nil {
		t.Fatalf("EmailBatch() error = %v", err)
	}
	if !reflect.DeepEqual(dispatcher.channelIDs, []uint{9}) {
		t.Fatalf("channel IDs = %#v, want resolved email channel IDs [9]", dispatcher.channelIDs)
	}
	if len(repo.emailLogs) != 1 {
		t.Fatalf("email log count = %d, want 1", len(repo.emailLogs))
	}
	assertEmailLogJSON(t, repo.emailLogs[0].ChannelIDsJSON, []uint{9})
}

func TestEmailHostInspectionBatchSendsSummaryAttachment(t *testing.T) {
	now := time.Now()
	report := &HostInspectionReport{
		ReportNo:         "HIR-batch-email",
		HostID:           1,
		HostNameSnapshot: "host-a",
		HostIPSnapshot:   "10.0.0.12",
		Status:           HostInspectionStatusSuccess,
		HealthScore:      92,
		RiskLevel:        HostInspectionRiskLow,
		DataSourceStatus: "ok",
		GeneratedAt:      &now,
		FinishedAt:       &now,
	}
	report.ID = 11
	dispatcher := &fakeHostInspectionEmailDispatcher{}
	uc := NewHostInspectionEmailUseCase(
		&HostInspectionUseCase{repo: &fakeExportInspectionRepo{
			batch:   &HostInspectionBatch{BatchNo: "HIB-email", Status: HostInspectionStatusSuccess, TotalHosts: 1, SuccessCount: 1, OperatorName: "admin"},
			items:   []*HostInspectionBatchItem{{HostID: 1, ReportID: 11, HostNameSnapshot: "host-a", HostIPSnapshot: "10.0.0.12", Status: HostInspectionStatusSuccess, HealthScore: 92, RiskLevel: HostInspectionRiskLow}},
			reports: []*HostInspectionReport{report},
		}},
		dispatcher,
	)

	result, err := uc.EmailBatch(context.Background(), 1, HostInspectionEmailRequest{
		ChannelIDs:     []uint{9},
		ReceiverEmails: []string{"ops@example.com"},
	})
	if err != nil {
		t.Fatalf("EmailBatch() error = %v", err)
	}
	if len(dispatcher.message.Attachments) != 1 {
		t.Fatalf("attachments len = %d, want 1", len(dispatcher.message.Attachments))
	}
	if dispatcher.message.Attachments[0].Filename != "HIB-email.docx" {
		t.Fatalf("attachment filename = %q, want HIB-email.docx", dispatcher.message.Attachments[0].Filename)
	}
	wantSubject := "opscenter 主机巡检汇总报告 - HIB-email"
	if dispatcher.message.SubjectText != wantSubject {
		t.Fatalf("subject = %q, want %q", dispatcher.message.SubjectText, wantSubject)
	}
	if result == nil || result.Filename != "HIB-email.docx" {
		t.Fatalf("result = %#v", result)
	}
}

func TestEmailHostInspectionRejectsInvalidReceiverEmail(t *testing.T) {
	report := &HostInspectionReport{
		ReportNo:       "HIR-invalid-email",
		HostIPSnapshot: "10.0.0.13",
		Status:         HostInspectionStatusSuccess,
		ReportType:     HostInspectionReportTypeManual,
		CollectMode:    HostInspectionModeQuick,
		GeneratedAt:    hostInspectionEmailTestTime(),
		FinishedAt:     hostInspectionEmailTestTime(),
	}
	report.ID = 3
	uc := NewHostInspectionEmailUseCase(
		&HostInspectionUseCase{repo: &fakeExportInspectionRepo{report: report}},
		&fakeHostInspectionEmailDispatcher{},
	)

	_, err := uc.EmailReport(context.Background(), report.ID, HostInspectionEmailRequest{
		ReceiverEmails: []string{"not an email"},
	})
	if err == nil || !strings.Contains(err.Error(), "邮箱地址") {
		t.Fatalf("EmailReport() error = %v, want invalid email rejection", err)
	}
}

func hostInspectionEmailTestTime() *time.Time {
	now := time.Date(2026, 6, 26, 10, 0, 0, 0, time.Local)
	return &now
}

func assertEmailLogJSON[T any](t *testing.T, raw string, want T) {
	t.Helper()
	var got T
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("decode email log JSON %q: %v", raw, err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("email log JSON = %#v, want %#v", got, want)
	}
}

type fakeCreateEmailLogFailureRepo struct {
	*fakeExportInspectionRepo
	err error
}

func (r *fakeCreateEmailLogFailureRepo) CreateEmailLog(ctx context.Context, log *HostInspectionEmailLog) error {
	return r.err
}
