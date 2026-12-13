package asset

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	"github.com/ydcloud-dy/opshub/internal/conf"
	rbacService "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"gorm.io/gorm"
)

func TestNormalizeHostInspectionExportFormat(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
		ok   bool
	}{
		{name: "default", in: "", want: hostInspectionExportFormatDOCX, ok: true},
		{name: "docx", in: "docx", want: hostInspectionExportFormatDOCX, ok: true},
		{name: "xlsx", in: "xlsx", want: hostInspectionExportFormatXLSX, ok: true},
		{name: "excel", in: "excel", want: hostInspectionExportFormatXLSX, ok: true},
		{name: "pdf", in: "pdf", want: hostInspectionExportFormatPDF, ok: true},
		{name: "invalid", in: "csv", want: "", ok: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := normalizeHostInspectionExportFormat(tt.in)
			if got != tt.want || ok != tt.ok {
				t.Fatalf("normalizeHostInspectionExportFormat(%q) = %q, %v; want %q, %v", tt.in, got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestExportReportNoPermissionReturnsJSON(t *testing.T) {
	gin.SetMode(gin.TestMode)
	report := &assetbiz.HostInspectionReport{
		ReportNo: "HIR-no-permission",
		HostID:   100,
	}
	useCase := assetbiz.NewHostInspectionUseCase(
		&serviceFakeInspectionRepo{report: report},
		nil,
		nil,
		nil,
		nil,
		conf.HostInspectionConfig{},
		conf.AgentConfig{},
	)
	service := NewHostInspectionService(
		useCase,
		nil,
		nil,
		rbacbiz.NewAssetPermissionUseCase(&serviceFakeAssetPermissionRepo{allowed: false}),
		conf.HostInspectionConfig{},
	)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/host-inspection-reports/1/export?format=docx", nil)
	c.Params = gin.Params{{Key: "id", Value: "1"}}

	service.ExportReport(c)

	if strings.Contains(w.Header().Get("Content-Type"), docxContentType) {
		t.Fatalf("unauthorized export wrote docx content type: %s", w.Header().Get("Content-Type"))
	}
	if !strings.Contains(w.Body.String(), "权限不足") {
		t.Fatalf("response body = %s, want permission error", w.Body.String())
	}
}

func TestEmailReportNoPermissionReturnsJSON(t *testing.T) {
	gin.SetMode(gin.TestMode)
	report := &assetbiz.HostInspectionReport{
		ReportNo: "HIR-email-no-permission",
		HostID:   100,
	}
	useCase := assetbiz.NewHostInspectionUseCase(
		&serviceFakeInspectionRepo{report: report},
		nil,
		nil,
		nil,
		nil,
		conf.HostInspectionConfig{},
		conf.AgentConfig{},
	)
	service := NewHostInspectionService(
		useCase,
		nil,
		nil,
		rbacbiz.NewAssetPermissionUseCase(&serviceFakeAssetPermissionRepo{allowed: false}),
		conf.HostInspectionConfig{},
	)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/host-inspection-reports/1/email", strings.NewReader(`{"format":"docx"}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "id", Value: "1"}}

	service.EmailReport(c)

	if !strings.Contains(w.Body.String(), `"code":403`) {
		t.Fatalf("response body = %s, want business code 403", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "权限不足") {
		t.Fatalf("response body = %s, want permission error", w.Body.String())
	}
}

func TestEmailReportDispatchesWithAuthorizedRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	report := &assetbiz.HostInspectionReport{
		ReportNo:         "HIR-email-service",
		HostID:           100,
		HostIPSnapshot:   "10.0.0.20",
		Status:           assetbiz.HostInspectionStatusSuccess,
		ReportType:       assetbiz.HostInspectionReportTypeManual,
		CollectMode:      assetbiz.HostInspectionModeQuick,
		GeneratedAt:      serviceHostInspectionTime(),
		FinishedAt:       serviceHostInspectionTime(),
		DataSourceStatus: "ok",
	}
	report.ID = 1
	repo := &serviceFakeInspectionRepo{report: report}
	useCase := assetbiz.NewHostInspectionUseCase(
		repo,
		nil,
		nil,
		nil,
		nil,
		conf.HostInspectionConfig{},
		conf.AgentConfig{},
	)
	dispatcher := &serviceFakeHostInspectionEmailDispatcher{result: "email"}
	service := NewHostInspectionService(
		useCase,
		nil,
		assetbiz.NewHostInspectionEmailUseCase(useCase, dispatcher),
		rbacbiz.NewAssetPermissionUseCase(&serviceFakeAssetPermissionRepo{allowed: true}),
		conf.HostInspectionConfig{},
	)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set(rbacService.UserIdKey, uint(42))
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/host-inspection-reports/1/email", strings.NewReader(`{"format":"docx","channelIds":[12],"receiverEmails":["Ops@Example.com"]}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "id", Value: "1"}}

	service.EmailReport(c)

	if !strings.Contains(w.Body.String(), `"code":0`) {
		t.Fatalf("response body = %s, want success", w.Body.String())
	}
	if !dispatcher.called {
		t.Fatal("dispatcher was not called")
	}
	if len(dispatcher.channelIDs) != 1 || dispatcher.channelIDs[0] != 12 {
		t.Fatalf("channel IDs = %#v, want [12]", dispatcher.channelIDs)
	}
	if dispatcher.message.ResourceType != "host_inspection_report" || dispatcher.message.ResourceID != report.ID {
		t.Fatalf("message resource = %s/%d, want host_inspection_report/%d", dispatcher.message.ResourceType, dispatcher.message.ResourceID, report.ID)
	}
	if got := dispatcher.message.DirectEmails; len(got) != 1 || got[0] != "ops@example.com" {
		t.Fatalf("direct emails = %#v, want normalized receiver", got)
	}
}

func TestEmailBatchValidationErrorReturnsBadRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	batch := &assetbiz.HostInspectionBatch{
		BatchNo:    "HIB-email-service",
		Status:     assetbiz.HostInspectionStatusSuccess,
		OperatorID: 42,
		TotalHosts: 1,
	}
	batch.ID = 7
	repo := &serviceFakeInspectionRepo{batch: batch}
	useCase := assetbiz.NewHostInspectionUseCase(
		repo,
		nil,
		nil,
		nil,
		nil,
		conf.HostInspectionConfig{},
		conf.AgentConfig{},
	)
	dispatcher := &serviceFakeHostInspectionEmailDispatcher{}
	service := NewHostInspectionService(
		useCase,
		nil,
		assetbiz.NewHostInspectionEmailUseCase(useCase, dispatcher),
		rbacbiz.NewAssetPermissionUseCase(&serviceFakeAssetPermissionRepo{allowed: true}),
		conf.HostInspectionConfig{},
	)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set(rbacService.UserIdKey, uint(42))
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/host-inspection-batches/7/email", strings.NewReader(`{"receiverEmails":["ops@example.com"]}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "id", Value: "7"}}

	service.EmailBatch(c)

	if !strings.Contains(w.Body.String(), `"code":400`) {
		t.Fatalf("response body = %s, want business code 400", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "邮件通道") {
		t.Fatalf("response body = %s, want channel validation error", w.Body.String())
	}
	if dispatcher.called {
		t.Fatal("dispatcher should not be called on validation error")
	}
}

func TestListBatchesWithoutUserReturnsForbidden(t *testing.T) {
	gin.SetMode(gin.TestMode)
	useCase := assetbiz.NewHostInspectionUseCase(
		&serviceFakeInspectionRepo{},
		nil,
		nil,
		nil,
		nil,
		conf.HostInspectionConfig{},
		conf.AgentConfig{},
	)
	service := NewHostInspectionService(
		useCase,
		nil,
		nil,
		rbacbiz.NewAssetPermissionUseCase(&serviceFakeAssetPermissionRepo{allowed: true}),
		conf.HostInspectionConfig{},
	)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/host-inspection-batches", nil)

	service.ListBatches(c)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}
	if !strings.Contains(w.Body.String(), `"code":403`) {
		t.Fatalf("response body = %s, want business code 403", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "权限不足") {
		t.Fatalf("response body = %s, want permission error", w.Body.String())
	}
}

func TestListEmailLogsHandlerReturnsQueryResult(t *testing.T) {
	gin.SetMode(gin.TestMode)
	sentAt := time.Date(2026, 6, 26, 10, 30, 0, 0, time.UTC)
	report := &assetbiz.HostInspectionReport{
		ReportNo: "HIR-email-log-service",
		HostID:   100,
	}
	report.ID = 21
	repo := &serviceFakeInspectionRepo{
		report: report,
		emailLogs: []*assetbiz.HostInspectionEmailLog{{
			SourceType:               assetbiz.HostInspectionEmailLogSourceManual,
			TargetType:               assetbiz.HostInspectionEmailLogTargetReport,
			ReportID:                 21,
			Subject:                  "OpsHub 巡检报告",
			ChannelIDsJSON:           `[3]`,
			ReceiverCount:            1,
			ReceiverEmailsMaskedJSON: `["op***@example.com"]`,
			AttachmentFormat:         "docx",
			AttachmentScope:          "single_report",
			AttachmentFilesJSON:      `["HIR-21.docx"]`,
			Status:                   assetbiz.HostInspectionEmailLogStatusSuccess,
			CreatedByName:            "admin",
			SentAt:                   &sentAt,
		}},
	}
	repo.emailLogs[0].ID = 9
	useCase := assetbiz.NewHostInspectionUseCase(
		repo,
		nil,
		nil,
		nil,
		nil,
		conf.HostInspectionConfig{},
		conf.AgentConfig{},
	)
	service := NewHostInspectionService(
		useCase,
		nil,
		nil,
		rbacbiz.NewAssetPermissionUseCase(&serviceFakeAssetPermissionRepo{allowed: true}),
		conf.HostInspectionConfig{},
	)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set(rbacService.UserIdKey, uint(42))
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/host-inspection-email-logs?page=1&pageSize=10&targetType=report&reportId=21&status=success", nil)

	service.ListEmailLogs(c)

	body := w.Body.String()
	if !strings.Contains(body, `"code":0`) {
		t.Fatalf("response body = %s, want success", body)
	}
	if !strings.Contains(body, `"subject":"OpsHub 巡检报告"`) || !strings.Contains(body, `"status":"success"`) {
		t.Fatalf("response body = %s, want email log fields", body)
	}
	if !strings.Contains(body, `"total":1`) {
		t.Fatalf("response body = %s, want total", body)
	}
	wantQuery := assetbiz.HostInspectionEmailLogQuery{
		Page:       1,
		PageSize:   10,
		TargetType: assetbiz.HostInspectionEmailLogTargetReport,
		ReportID:   21,
		Status:     assetbiz.HostInspectionEmailLogStatusSuccess,
	}
	if repo.emailLogQuery != wantQuery {
		t.Fatalf("query = %#v, want %#v", repo.emailLogQuery, wantQuery)
	}
}

func TestListEmailLogsReportRequiresHostViewPermission(t *testing.T) {
	gin.SetMode(gin.TestMode)
	report := &assetbiz.HostInspectionReport{
		ReportNo: "HIR-email-log-no-permission",
		HostID:   100,
	}
	report.ID = 21
	repo := &serviceFakeInspectionRepo{
		report: report,
		emailLogs: []*assetbiz.HostInspectionEmailLog{{
			Subject: "should not leak",
			Status:  assetbiz.HostInspectionEmailLogStatusSuccess,
		}},
	}
	useCase := assetbiz.NewHostInspectionUseCase(
		repo,
		nil,
		nil,
		nil,
		nil,
		conf.HostInspectionConfig{},
		conf.AgentConfig{},
	)
	service := NewHostInspectionService(
		useCase,
		nil,
		nil,
		rbacbiz.NewAssetPermissionUseCase(&serviceFakeAssetPermissionRepo{allowed: false}),
		conf.HostInspectionConfig{},
	)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set(rbacService.UserIdKey, uint(42))
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/host-inspection-email-logs?targetType=report&reportId=21", nil)

	service.ListEmailLogs(c)

	body := w.Body.String()
	if !strings.Contains(body, `"code":403`) {
		t.Fatalf("response body = %s, want business code 403", body)
	}
	if strings.Contains(body, "should not leak") {
		t.Fatalf("response body = %s, leaked email log", body)
	}
	if repo.emailLogCalls != 0 {
		t.Fatalf("ListEmailLogs calls = %d, want 0", repo.emailLogCalls)
	}
}

func TestListEmailLogsBatchRequiresOwner(t *testing.T) {
	gin.SetMode(gin.TestMode)
	batch := &assetbiz.HostInspectionBatch{
		BatchNo:    "HIB-email-log-no-owner",
		OperatorID: 7,
	}
	batch.ID = 33
	repo := &serviceFakeInspectionRepo{
		batch: batch,
		emailLogs: []*assetbiz.HostInspectionEmailLog{{
			Subject: "should not leak",
			Status:  assetbiz.HostInspectionEmailLogStatusSuccess,
		}},
	}
	useCase := assetbiz.NewHostInspectionUseCase(
		repo,
		nil,
		nil,
		nil,
		nil,
		conf.HostInspectionConfig{},
		conf.AgentConfig{},
	)
	service := NewHostInspectionService(
		useCase,
		nil,
		nil,
		rbacbiz.NewAssetPermissionUseCase(&serviceFakeAssetPermissionRepo{allowed: true}),
		conf.HostInspectionConfig{},
	)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set(rbacService.UserIdKey, uint(42))
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/host-inspection-email-logs?targetType=batch&batchId=33", nil)

	service.ListEmailLogs(c)

	body := w.Body.String()
	if !strings.Contains(body, `"code":403`) {
		t.Fatalf("response body = %s, want business code 403", body)
	}
	if strings.Contains(body, "should not leak") {
		t.Fatalf("response body = %s, leaked email log", body)
	}
	if repo.emailLogCalls != 0 {
		t.Fatalf("ListEmailLogs calls = %d, want 0", repo.emailLogCalls)
	}
}

func TestListEmailLogsRejectsUnsafeTargetQueries(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tests := []struct {
		name string
		path string
	}{
		{name: "no target", path: "/api/v1/host-inspection-email-logs"},
		{name: "ambiguous report and batch", path: "/api/v1/host-inspection-email-logs?reportId=21&batchId=33"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &serviceFakeInspectionRepo{}
			useCase := assetbiz.NewHostInspectionUseCase(
				repo,
				nil,
				nil,
				nil,
				nil,
				conf.HostInspectionConfig{},
				conf.AgentConfig{},
			)
			service := NewHostInspectionService(
				useCase,
				nil,
				nil,
				rbacbiz.NewAssetPermissionUseCase(&serviceFakeAssetPermissionRepo{allowed: true}),
				conf.HostInspectionConfig{},
			)

			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Set(rbacService.UserIdKey, uint(42))
			c.Request = httptest.NewRequest(http.MethodGet, tt.path, nil)

			service.ListEmailLogs(c)

			body := w.Body.String()
			if !strings.Contains(body, `"code":400`) {
				t.Fatalf("response body = %s, want business code 400", body)
			}
			if repo.emailLogCalls != 0 {
				t.Fatalf("ListEmailLogs calls = %d, want 0", repo.emailLogCalls)
			}
		})
	}
}

func TestListEmailLogsScheduleOnlyReturnsQueryResult(t *testing.T) {
	gin.SetMode(gin.TestMode)
	schedule := &assetbiz.HostInspectionSchedule{
		Name:      "daily email logs",
		CreatedBy: 42,
	}
	schedule.ID = 5
	repo := &serviceFakeInspectionRepo{
		schedule: schedule,
		emailLogs: []*assetbiz.HostInspectionEmailLog{{
			SourceType: assetbiz.HostInspectionEmailLogSourceSchedule,
			ScheduleID: 5,
			Subject:    "scheduled report",
			Status:     assetbiz.HostInspectionEmailLogStatusSuccess,
		}},
	}
	useCase := assetbiz.NewHostInspectionUseCase(
		repo,
		nil,
		nil,
		nil,
		nil,
		conf.HostInspectionConfig{},
		conf.AgentConfig{},
	)
	scheduleUseCase := assetbiz.NewHostInspectionScheduleUseCase(
		repo,
		nil,
		useCase,
		conf.HostInspectionConfig{},
		nil,
	)
	service := NewHostInspectionService(
		useCase,
		scheduleUseCase,
		nil,
		rbacbiz.NewAssetPermissionUseCase(&serviceFakeAssetPermissionRepo{allowed: true}),
		conf.HostInspectionConfig{},
	)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set(rbacService.UserIdKey, uint(42))
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/host-inspection-email-logs?page=1&pageSize=10&scheduleId=5", nil)

	service.ListEmailLogs(c)

	body := w.Body.String()
	if !strings.Contains(body, `"code":0`) {
		t.Fatalf("response body = %s, want success", body)
	}
	if !strings.Contains(body, `"subject":"scheduled report"`) {
		t.Fatalf("response body = %s, want scheduled email log", body)
	}
	if repo.emailLogQuery.ScheduleID != 5 {
		t.Fatalf("repo query scheduleId = %d, want 5", repo.emailLogQuery.ScheduleID)
	}
}

func TestListEmailLogsScheduleRequiresOwner(t *testing.T) {
	gin.SetMode(gin.TestMode)
	schedule := &assetbiz.HostInspectionSchedule{
		Name:      "foreign schedule",
		CreatedBy: 7,
	}
	schedule.ID = 5
	repo := &serviceFakeInspectionRepo{
		schedule: schedule,
		emailLogs: []*assetbiz.HostInspectionEmailLog{{
			Subject: "should not leak",
			Status:  assetbiz.HostInspectionEmailLogStatusSuccess,
		}},
	}
	useCase := assetbiz.NewHostInspectionUseCase(
		repo,
		nil,
		nil,
		nil,
		nil,
		conf.HostInspectionConfig{},
		conf.AgentConfig{},
	)
	scheduleUseCase := assetbiz.NewHostInspectionScheduleUseCase(
		repo,
		nil,
		useCase,
		conf.HostInspectionConfig{},
		nil,
	)
	service := NewHostInspectionService(
		useCase,
		scheduleUseCase,
		nil,
		rbacbiz.NewAssetPermissionUseCase(&serviceFakeAssetPermissionRepo{allowed: true}),
		conf.HostInspectionConfig{},
	)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set(rbacService.UserIdKey, uint(42))
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/host-inspection-email-logs?scheduleId=5", nil)

	service.ListEmailLogs(c)

	body := w.Body.String()
	if !strings.Contains(body, `"code":403`) {
		t.Fatalf("response body = %s, want business code 403", body)
	}
	if strings.Contains(body, "should not leak") {
		t.Fatalf("response body = %s, leaked email log", body)
	}
	if repo.emailLogCalls != 0 {
		t.Fatalf("ListEmailLogs calls = %d, want 0", repo.emailLogCalls)
	}
}

func TestListEmailLogsNormalizesPageSize(t *testing.T) {
	gin.SetMode(gin.TestMode)
	report := &assetbiz.HostInspectionReport{
		ReportNo: "HIR-email-log-page-size",
		HostID:   100,
	}
	report.ID = 21
	repo := &serviceFakeInspectionRepo{report: report}
	useCase := assetbiz.NewHostInspectionUseCase(
		repo,
		nil,
		nil,
		nil,
		nil,
		conf.HostInspectionConfig{},
		conf.AgentConfig{},
	)
	service := NewHostInspectionService(
		useCase,
		nil,
		nil,
		rbacbiz.NewAssetPermissionUseCase(&serviceFakeAssetPermissionRepo{allowed: true}),
		conf.HostInspectionConfig{},
	)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set(rbacService.UserIdKey, uint(42))
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/host-inspection-email-logs?page=1&pageSize=100&targetType=report&reportId=21", nil)

	service.ListEmailLogs(c)

	body := w.Body.String()
	if !strings.Contains(body, `"code":0`) {
		t.Fatalf("response body = %s, want success", body)
	}
	if !strings.Contains(body, `"pageSize":10`) {
		t.Fatalf("response body = %s, want normalized pageSize 10", body)
	}
	if repo.emailLogQuery.PageSize != 10 {
		t.Fatalf("repo query pageSize = %d, want 10", repo.emailLogQuery.PageSize)
	}
}

type serviceFakeInspectionRepo struct {
	report        *assetbiz.HostInspectionReport
	batch         *assetbiz.HostInspectionBatch
	schedule      *assetbiz.HostInspectionSchedule
	emailLogs     []*assetbiz.HostInspectionEmailLog
	emailLogQuery assetbiz.HostInspectionEmailLogQuery
	emailLogCalls int
}

func (r *serviceFakeInspectionRepo) CreateReport(ctx context.Context, report *assetbiz.HostInspectionReport) error {
	return nil
}
func (r *serviceFakeInspectionRepo) CreateBatch(ctx context.Context, batch *assetbiz.HostInspectionBatch, items []*assetbiz.HostInspectionBatchItem, reports []*assetbiz.HostInspectionReport) error {
	return nil
}
func (r *serviceFakeInspectionRepo) FinalizeReport(ctx context.Context, report *assetbiz.HostInspectionReport, findings []*assetbiz.HostInspectionFinding) (bool, error) {
	return true, nil
}
func (r *serviceFakeInspectionRepo) UpdateReport(ctx context.Context, report *assetbiz.HostInspectionReport) error {
	return nil
}
func (r *serviceFakeInspectionRepo) UpdateBatch(ctx context.Context, batch *assetbiz.HostInspectionBatch) error {
	return nil
}
func (r *serviceFakeInspectionRepo) UpdateBatchItem(ctx context.Context, item *assetbiz.HostInspectionBatchItem) error {
	return nil
}
func (r *serviceFakeInspectionRepo) ReplaceFindings(ctx context.Context, reportID uint, findings []*assetbiz.HostInspectionFinding) error {
	return nil
}
func (r *serviceFakeInspectionRepo) GetReportByID(ctx context.Context, id uint) (*assetbiz.HostInspectionReport, error) {
	if r.report == nil {
		return nil, errors.New("not found")
	}
	return r.report, nil
}
func (r *serviceFakeInspectionRepo) GetReportsByIDs(ctx context.Context, ids []uint) ([]*assetbiz.HostInspectionReport, error) {
	if r.report == nil {
		return nil, nil
	}
	return []*assetbiz.HostInspectionReport{r.report}, nil
}
func (r *serviceFakeInspectionRepo) GetLatestReportByHostID(ctx context.Context, hostID uint) (*assetbiz.HostInspectionReport, error) {
	return nil, errors.New("not implemented")
}
func (r *serviceFakeInspectionRepo) GetFindingsByReportID(ctx context.Context, reportID uint) ([]*assetbiz.HostInspectionFinding, error) {
	return nil, nil
}
func (r *serviceFakeInspectionRepo) GetFindingsByReportIDs(ctx context.Context, reportIDs []uint) ([]*assetbiz.HostInspectionFinding, error) {
	return nil, nil
}
func (r *serviceFakeInspectionRepo) ListFiringAlerts(ctx context.Context, hostID uint) ([]assetbiz.HostInspectionAlert, error) {
	return nil, nil
}
func (r *serviceFakeInspectionRepo) ListReports(ctx context.Context, query assetbiz.HostInspectionReportQuery) ([]*assetbiz.HostInspectionReport, int64, error) {
	return nil, 0, nil
}
func (r *serviceFakeInspectionRepo) ListBatches(ctx context.Context, query assetbiz.HostInspectionBatchQuery) ([]*assetbiz.HostInspectionBatch, int64, error) {
	return nil, 0, nil
}
func (r *serviceFakeInspectionRepo) CreateSchedule(ctx context.Context, schedule *assetbiz.HostInspectionSchedule) error {
	return nil
}
func (r *serviceFakeInspectionRepo) UpdateSchedule(ctx context.Context, schedule *assetbiz.HostInspectionSchedule) error {
	return nil
}
func (r *serviceFakeInspectionRepo) DeleteSchedule(ctx context.Context, id uint) error {
	return nil
}
func (r *serviceFakeInspectionRepo) GetScheduleByID(ctx context.Context, id uint) (*assetbiz.HostInspectionSchedule, error) {
	if r.schedule == nil {
		return nil, errors.New("not found")
	}
	return r.schedule, nil
}
func (r *serviceFakeInspectionRepo) ListSchedules(ctx context.Context, query assetbiz.HostInspectionScheduleQuery) ([]*assetbiz.HostInspectionSchedule, int64, error) {
	return nil, 0, nil
}
func (r *serviceFakeInspectionRepo) ClaimDueSchedule(ctx context.Context, now time.Time) (*assetbiz.HostInspectionSchedule, bool, error) {
	return nil, false, nil
}
func (r *serviceFakeInspectionRepo) UpdateScheduleRunResult(ctx context.Context, scheduleID uint, batchID uint, lastRunAt time.Time, nextRunAt *time.Time, status string, errorMessage string) error {
	return nil
}
func (r *serviceFakeInspectionRepo) ListCompletedUnnotifiedSchedules(ctx context.Context, limit int) ([]*assetbiz.HostInspectionSchedule, error) {
	return nil, nil
}
func (r *serviceFakeInspectionRepo) UpdateScheduleNotifyResult(ctx context.Context, scheduleID uint, batchID uint, status string, errorMessage string) error {
	return nil
}
func (r *serviceFakeInspectionRepo) ListBatchesByScheduleID(ctx context.Context, scheduleID uint, query assetbiz.HostInspectionBatchQuery) ([]*assetbiz.HostInspectionBatch, int64, error) {
	return nil, 0, nil
}
func (r *serviceFakeInspectionRepo) CreateEmailLog(ctx context.Context, log *assetbiz.HostInspectionEmailLog) error {
	return nil
}
func (r *serviceFakeInspectionRepo) UpdateEmailLog(ctx context.Context, log *assetbiz.HostInspectionEmailLog) error {
	return nil
}
func (r *serviceFakeInspectionRepo) ListEmailLogs(ctx context.Context, query assetbiz.HostInspectionEmailLogQuery) ([]*assetbiz.HostInspectionEmailLog, int64, error) {
	r.emailLogCalls++
	r.emailLogQuery = query
	return r.emailLogs, int64(len(r.emailLogs)), nil
}
func (r *serviceFakeInspectionRepo) GetPendingReport(ctx context.Context) (*assetbiz.HostInspectionReport, error) {
	return nil, errors.New("not implemented")
}
func (r *serviceFakeInspectionRepo) GetRunningReportsOlderThan(ctx context.Context, cutoff time.Time, limit int) ([]*assetbiz.HostInspectionReport, error) {
	return nil, nil
}
func (r *serviceFakeInspectionRepo) FindActiveReport(ctx context.Context, operatorID, hostID uint, mode string, since time.Time) (*assetbiz.HostInspectionReport, error) {
	return nil, errors.New("not implemented")
}
func (r *serviceFakeInspectionRepo) FindReportByIdempotencyKey(ctx context.Context, operatorID uint, key string) (*assetbiz.HostInspectionReport, error) {
	return nil, errors.New("not implemented")
}
func (r *serviceFakeInspectionRepo) ClaimReport(ctx context.Context, id uint, startedAt time.Time) (*assetbiz.HostInspectionReport, bool, error) {
	return nil, false, errors.New("not implemented")
}
func (r *serviceFakeInspectionRepo) GetBatchByID(ctx context.Context, id uint) (*assetbiz.HostInspectionBatch, error) {
	if r.batch == nil {
		return nil, errors.New("not found")
	}
	return r.batch, nil
}
func (r *serviceFakeInspectionRepo) GetBatchItems(ctx context.Context, batchID uint) ([]*assetbiz.HostInspectionBatchItem, error) {
	return nil, nil
}
func (r *serviceFakeInspectionRepo) FindBatchByIdempotencyKey(ctx context.Context, operatorID uint, key string) (*assetbiz.HostInspectionBatch, error) {
	return nil, errors.New("not implemented")
}
func (r *serviceFakeInspectionRepo) UpdateBatchItemByReport(ctx context.Context, report *assetbiz.HostInspectionReport) error {
	return nil
}
func (r *serviceFakeInspectionRepo) RefreshBatchStatus(ctx context.Context, batchID uint) (*assetbiz.HostInspectionBatch, error) {
	return nil, errors.New("not implemented")
}
func (r *serviceFakeInspectionRepo) MarkRunningBatchesTimeout(ctx context.Context, cutoff time.Time) error {
	return nil
}

type serviceFakeAssetPermissionRepo struct {
	allowed bool
}

func (r *serviceFakeAssetPermissionRepo) CreateBatch(ctx context.Context, roleID, assetGroupID uint, hostIDs []uint) error {
	return nil
}
func (r *serviceFakeAssetPermissionRepo) CreateBatchWithPermissions(ctx context.Context, roleID, assetGroupID uint, hostIDs []uint, permissions uint, includeChildren bool) error {
	return nil
}
func (r *serviceFakeAssetPermissionRepo) DeleteByRoleAndGroup(ctx context.Context, roleID, assetGroupID uint) error {
	return nil
}
func (r *serviceFakeAssetPermissionRepo) Delete(ctx context.Context, id uint) error {
	return nil
}
func (r *serviceFakeAssetPermissionRepo) GetDetailByID(ctx context.Context, id uint) (*rbacbiz.AssetPermissionDetailVO, error) {
	return nil, errors.New("not implemented")
}
func (r *serviceFakeAssetPermissionRepo) UpdateAssetPermission(ctx context.Context, id uint, roleID, assetGroupID uint, hostIDs []uint, permissions uint, includeChildren *bool) error {
	return nil
}
func (r *serviceFakeAssetPermissionRepo) GetByRoleID(ctx context.Context, roleID uint) ([]*rbacbiz.AssetPermissionInfo, error) {
	return nil, nil
}
func (r *serviceFakeAssetPermissionRepo) GetByAssetGroupID(ctx context.Context, assetGroupID uint) ([]*rbacbiz.AssetPermissionInfo, error) {
	return nil, nil
}
func (r *serviceFakeAssetPermissionRepo) List(ctx context.Context, page, pageSize int, roleID, assetGroupID *uint) ([]*rbacbiz.AssetPermissionInfo, int64, error) {
	return nil, 0, nil
}
func (r *serviceFakeAssetPermissionRepo) CanChangeGroupParent(context.Context, uint, uint, uint) (bool, error) {
	return false, nil
}
func (r *serviceFakeAssetPermissionRepo) CanMoveHostToGroup(context.Context, uint, uint, uint) (bool, error) {
	return r.allowed, nil
}
func (r *serviceFakeAssetPermissionRepo) IsAdmin(context.Context, uint) (bool, error) {
	return false, nil
}

func (r *serviceFakeAssetPermissionRepo) PreviewGroupHosts(context.Context, uint, bool, []uint, int, int) ([]rbacbiz.AssetPermissionPreviewHost, int64, error) {
	return nil, 0, nil
}

func (r *serviceFakeAssetPermissionRepo) CheckHostPermission(ctx context.Context, userID, hostID uint) (bool, error) {
	return r.allowed, nil
}
func (r *serviceFakeAssetPermissionRepo) CheckHostOperationPermission(ctx context.Context, userID, hostID uint, operation uint) (bool, error) {
	return r.allowed, nil
}
func (r *serviceFakeAssetPermissionRepo) GetUserHostPermissions(ctx context.Context, userID, hostID uint) (uint, error) {
	if r.allowed {
		return rbacbiz.PermissionView, nil
	}
	return 0, nil
}
func (r *serviceFakeAssetPermissionRepo) GetUserHostPermissionMasks(context.Context, uint, []uint) (map[uint]uint, error) {
	return nil, nil
}
func (r *serviceFakeAssetPermissionRepo) GetUserAccessibleHostIDs(ctx context.Context, userID uint) ([]uint, error) {
	return nil, nil
}

func (r *serviceFakeAssetPermissionRepo) GetUserAccessibleHostIDsWithPermission(ctx context.Context, userID, permission uint) ([]uint, error) {
	return nil, nil
}

type serviceFakeHostInspectionEmailDispatcher struct {
	message    assetbiz.HostInspectionScheduleAlertMessage
	channelIDs []uint
	result     string
	err        error
	called     bool
}

func (d *serviceFakeHostInspectionEmailDispatcher) SupportsEmail(channelIDs ...uint) (bool, error) {
	return true, nil
}

func (d *serviceFakeHostInspectionEmailDispatcher) EmailChannelIDs(channelIDs ...uint) ([]uint, error) {
	return append([]uint(nil), channelIDs...), nil
}

func (d *serviceFakeHostInspectionEmailDispatcher) Dispatch(message assetbiz.HostInspectionScheduleAlertMessage, channelIDs ...uint) (string, error) {
	d.called = true
	d.message = message
	d.channelIDs = append([]uint(nil), channelIDs...)
	if d.result != "" || d.err != nil {
		return d.result, d.err
	}
	return "sent", nil
}

func serviceHostInspectionTime() *time.Time {
	now := time.Date(2026, 6, 26, 10, 0, 0, 0, time.Local)
	return &now
}

type serviceFakeSiteGatewayRepo struct {
	assetbiz.AgentSiteGatewayRepo
	gateways map[uint]*assetbiz.AgentSiteGateway
	members  map[uint][]assetbiz.Host
}

func (r *serviceFakeSiteGatewayRepo) ListGateways(context.Context) ([]assetbiz.AgentSiteGateway, error) {
	out := make([]assetbiz.AgentSiteGateway, 0, len(r.gateways))
	for _, gw := range r.gateways {
		if gw != nil {
			out = append(out, *gw)
		}
	}
	return out, nil
}

func (r *serviceFakeSiteGatewayRepo) GetGateway(_ context.Context, id uint) (*assetbiz.AgentSiteGateway, error) {
	gw, ok := r.gateways[id]
	if !ok || gw == nil {
		return nil, errors.New("record not found")
	}
	cp := *gw
	return &cp, nil
}

func (r *serviceFakeSiteGatewayRepo) ListGatewayHosts(_ context.Context, gwID uint) ([]assetbiz.Host, error) {
	return append([]assetbiz.Host(nil), r.members[gwID]...), nil
}

type serviceFakeHostRepo struct {
	assetbiz.HostRepo
	hosts map[uint]*assetbiz.Host
}

func (r *serviceFakeHostRepo) GetByID(_ context.Context, id uint) (*assetbiz.Host, error) {
	h, ok := r.hosts[id]
	if !ok || h == nil {
		return nil, errors.New("not found")
	}
	return h, nil
}

type serviceScopedPermissionRepo struct {
	serviceFakeAssetPermissionRepo
	allowedHosts map[uint]bool
}

func (r *serviceScopedPermissionRepo) CheckHostOperationPermission(_ context.Context, _ uint, hostID uint, _ uint) (bool, error) {
	return r.allowedHosts[hostID], nil
}

type serviceSiteBatchInspectionRepo struct {
	serviceFakeInspectionRepo
	items []*assetbiz.HostInspectionBatchItem
}

func (r *serviceSiteBatchInspectionRepo) CreateBatch(_ context.Context, batch *assetbiz.HostInspectionBatch, items []*assetbiz.HostInspectionBatchItem, reports []*assetbiz.HostInspectionReport) error {
	if batch.ID == 0 {
		batch.ID = 1
	}
	for i, report := range reports {
		report.ID = uint(i + 1)
		if i < len(items) {
			items[i].ID = uint(i + 1)
			items[i].BatchID = batch.ID
			items[i].ReportID = report.ID
		}
	}
	r.batch = batch
	r.items = items
	return nil
}

func (r *serviceSiteBatchInspectionRepo) GetBatchItems(_ context.Context, _ uint) ([]*assetbiz.HostInspectionBatchItem, error) {
	return r.items, nil
}

func TestCreateBatchBySiteGatewayReturnsOfflineWarningsAndChecksPermissions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	stale := time.Now().Add(-30 * time.Minute)
	selfID := uint(102)
	gwRepo := &serviceFakeSiteGatewayRepo{
		gateways: map[uint]*assetbiz.AgentSiteGateway{
			3: {ID: 3, Name: "zhxf-93", Enabled: true, LastSeenAt: &stale, SelfHostID: &selfID},
		},
		members: map[uint][]assetbiz.Host{
			3: {
				{Model: gorm.Model{ID: 103}, Name: "zh-1", IP: "10.42.188.95", AgentSiteGatewayID: 3},
				{Model: gorm.Model{ID: 104}, Name: "zh-2", IP: "10.42.188.94", AgentSiteGatewayID: 3},
			},
		},
	}
	hostRepo := &serviceFakeHostRepo{
		hosts: map[uint]*assetbiz.Host{
			102: {Model: gorm.Model{ID: 102}, Name: "zhxf-gw", IP: "10.42.188.93", OSType: assetbiz.OSTypeWindows},
			103: {Model: gorm.Model{ID: 103}, Name: "zh-1", IP: "10.42.188.95", OSType: assetbiz.OSTypeLinux, AgentSiteGatewayID: 3},
			104: {Model: gorm.Model{ID: 104}, Name: "zh-2", IP: "10.42.188.94", OSType: assetbiz.OSTypeLinux, AgentSiteGatewayID: 3},
		},
	}
	inspectionRepo := &serviceSiteBatchInspectionRepo{}
	useCase := assetbiz.NewHostInspectionUseCase(
		inspectionRepo,
		hostRepo,
		nil,
		nil,
		nil,
		conf.HostInspectionConfig{},
		conf.AgentConfig{},
	)
	useCase.SetMonitorProvider(&serviceMonitorProvider{})
	useCase.SetSiteGatewayRepo(gwRepo)
	permRepo := &serviceScopedPermissionRepo{
		allowedHosts: map[uint]bool{102: true, 103: true, 104: false},
	}
	service := NewHostInspectionService(
		useCase,
		nil,
		nil,
		rbacbiz.NewAssetPermissionUseCase(permRepo),
		conf.HostInspectionConfig{},
	)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/host-inspection-batches", strings.NewReader(`{"siteGatewayIds":[3],"includeGatewaySelf":true,"mode":"quick"}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set(rbacService.UserIdKey, uint(7))
	c.Set("username", "operator")

	service.CreateBatch(c)

	body := w.Body.String()
	if !strings.Contains(body, `"code":0`) {
		t.Fatalf("CreateBatch response = %s, want code 0", body)
	}
	if !strings.Contains(body, `"acceptedHostCount":2`) || !strings.Contains(body, `"skippedHostCount":1`) {
		t.Fatalf("CreateBatch response = %s, want acceptedHostCount=2 and skippedHostCount=1", body)
	}
	if !strings.Contains(body, "zhxf-93") || !strings.Contains(body, `"warnings"`) {
		t.Fatalf("CreateBatch response = %s, want offline warning for zhxf-93", body)
	}
}
