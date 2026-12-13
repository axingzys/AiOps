package asset

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
	"github.com/ydcloud-dy/opshub/internal/pkg/reportpdf"
	"github.com/ydcloud-dy/opshub/pkg/agentprocess"
)

type fakeExportInspectionRepo struct {
	report                      *HostInspectionReport
	batch                       *HostInspectionBatch
	batches                     []*HostInspectionBatch
	items                       []*HostInspectionBatchItem
	reports                     []*HostInspectionReport
	findings                    []*HostInspectionFinding
	emailLogs                   []*HostInspectionEmailLog
	emailLogQuery               HostInspectionEmailLogQuery
	emailLogUpdates             int
	failUpdateOnCanceledContext bool
	err                         error
}

func (r *fakeExportInspectionRepo) CreateReport(ctx context.Context, report *HostInspectionReport) error {
	return nil
}
func (r *fakeExportInspectionRepo) CreateBatch(ctx context.Context, batch *HostInspectionBatch, items []*HostInspectionBatchItem, reports []*HostInspectionReport) error {
	return nil
}
func (r *fakeExportInspectionRepo) FinalizeReport(ctx context.Context, report *HostInspectionReport, findings []*HostInspectionFinding) (bool, error) {
	return true, nil
}
func (r *fakeExportInspectionRepo) UpdateReport(ctx context.Context, report *HostInspectionReport) error {
	return nil
}
func (r *fakeExportInspectionRepo) UpdateBatch(ctx context.Context, batch *HostInspectionBatch) error {
	return nil
}
func (r *fakeExportInspectionRepo) UpdateBatchItem(ctx context.Context, item *HostInspectionBatchItem) error {
	return nil
}
func (r *fakeExportInspectionRepo) ReplaceFindings(ctx context.Context, reportID uint, findings []*HostInspectionFinding) error {
	return nil
}
func (r *fakeExportInspectionRepo) GetReportByID(ctx context.Context, id uint) (*HostInspectionReport, error) {
	if r.err != nil {
		return nil, r.err
	}
	if r.report == nil {
		for _, report := range r.reports {
			if report != nil && report.ID == id {
				return report, nil
			}
		}
		return nil, errors.New("not found")
	}
	return r.report, nil
}
func (r *fakeExportInspectionRepo) GetReportsByIDs(ctx context.Context, ids []uint) ([]*HostInspectionReport, error) {
	if len(r.reports) > 0 {
		seen := make(map[uint]struct{}, len(ids))
		for _, id := range ids {
			seen[id] = struct{}{}
		}
		result := make([]*HostInspectionReport, 0, len(r.reports))
		for _, report := range r.reports {
			if report == nil {
				continue
			}
			if _, ok := seen[report.ID]; ok {
				result = append(result, report)
			}
		}
		return result, nil
	}
	if r.report != nil {
		return []*HostInspectionReport{r.report}, nil
	}
	return nil, nil
}
func (r *fakeExportInspectionRepo) GetLatestReportByHostID(ctx context.Context, hostID uint) (*HostInspectionReport, error) {
	return nil, errors.New("not implemented")
}
func (r *fakeExportInspectionRepo) GetFindingsByReportID(ctx context.Context, reportID uint) ([]*HostInspectionFinding, error) {
	return r.findings, nil
}
func (r *fakeExportInspectionRepo) GetFindingsByReportIDs(ctx context.Context, reportIDs []uint) ([]*HostInspectionFinding, error) {
	seen := make(map[uint]struct{}, len(reportIDs))
	for _, id := range reportIDs {
		seen[id] = struct{}{}
	}
	result := make([]*HostInspectionFinding, 0, len(r.findings))
	for _, finding := range r.findings {
		if finding == nil {
			continue
		}
		if _, ok := seen[finding.ReportID]; ok {
			result = append(result, finding)
		}
	}
	return result, nil
}
func (r *fakeExportInspectionRepo) ListFiringAlerts(ctx context.Context, hostID uint) ([]HostInspectionAlert, error) {
	return nil, nil
}
func (r *fakeExportInspectionRepo) ListReports(ctx context.Context, query HostInspectionReportQuery) ([]*HostInspectionReport, int64, error) {
	return nil, 0, nil
}
func (r *fakeExportInspectionRepo) ListBatches(ctx context.Context, query HostInspectionBatchQuery) ([]*HostInspectionBatch, int64, error) {
	filtered := make([]*HostInspectionBatch, 0, len(r.batches))
	for _, batch := range r.batches {
		if batch == nil {
			continue
		}
		if query.OperatorID > 0 && batch.OperatorID != query.OperatorID {
			continue
		}
		filtered = append(filtered, batch)
	}
	for i := 0; i < len(filtered)-1; i++ {
		for j := i + 1; j < len(filtered); j++ {
			if filtered[j].CreatedAt.After(filtered[i].CreatedAt) {
				filtered[i], filtered[j] = filtered[j], filtered[i]
			}
		}
	}
	total := int64(len(filtered))
	page := query.Page
	if page <= 0 {
		page = 1
	}
	pageSize := query.PageSize
	if pageSize <= 0 {
		pageSize = 10
	}
	start := (page - 1) * pageSize
	if start >= len(filtered) {
		return []*HostInspectionBatch{}, total, nil
	}
	end := start + pageSize
	if end > len(filtered) {
		end = len(filtered)
	}
	return filtered[start:end], total, nil
}
func (r *fakeExportInspectionRepo) CreateSchedule(ctx context.Context, schedule *HostInspectionSchedule) error {
	return nil
}
func (r *fakeExportInspectionRepo) UpdateSchedule(ctx context.Context, schedule *HostInspectionSchedule) error {
	return nil
}
func (r *fakeExportInspectionRepo) DeleteSchedule(ctx context.Context, id uint) error {
	return nil
}
func (r *fakeExportInspectionRepo) GetScheduleByID(ctx context.Context, id uint) (*HostInspectionSchedule, error) {
	return nil, errors.New("not implemented")
}
func (r *fakeExportInspectionRepo) ListSchedules(ctx context.Context, query HostInspectionScheduleQuery) ([]*HostInspectionSchedule, int64, error) {
	return nil, 0, nil
}
func (r *fakeExportInspectionRepo) ClaimDueSchedule(ctx context.Context, now time.Time) (*HostInspectionSchedule, bool, error) {
	return nil, false, nil
}
func (r *fakeExportInspectionRepo) UpdateScheduleRunResult(ctx context.Context, scheduleID uint, batchID uint, lastRunAt time.Time, nextRunAt *time.Time, status string, errorMessage string) error {
	return nil
}
func (r *fakeExportInspectionRepo) ListCompletedUnnotifiedSchedules(ctx context.Context, limit int) ([]*HostInspectionSchedule, error) {
	return nil, nil
}
func (r *fakeExportInspectionRepo) UpdateScheduleNotifyResult(ctx context.Context, scheduleID uint, batchID uint, status string, errorMessage string) error {
	return nil
}
func (r *fakeExportInspectionRepo) ListBatchesByScheduleID(ctx context.Context, scheduleID uint, query HostInspectionBatchQuery) ([]*HostInspectionBatch, int64, error) {
	return nil, 0, nil
}
func (r *fakeExportInspectionRepo) GetPendingReport(ctx context.Context) (*HostInspectionReport, error) {
	return nil, errors.New("not implemented")
}
func (r *fakeExportInspectionRepo) GetRunningReportsOlderThan(ctx context.Context, cutoff time.Time, limit int) ([]*HostInspectionReport, error) {
	return nil, nil
}
func (r *fakeExportInspectionRepo) FindActiveReport(ctx context.Context, operatorID, hostID uint, mode string, since time.Time) (*HostInspectionReport, error) {
	return nil, errors.New("not implemented")
}
func (r *fakeExportInspectionRepo) FindReportByIdempotencyKey(ctx context.Context, operatorID uint, key string) (*HostInspectionReport, error) {
	return nil, errors.New("not implemented")
}
func (r *fakeExportInspectionRepo) ClaimReport(ctx context.Context, id uint, startedAt time.Time) (*HostInspectionReport, bool, error) {
	return nil, false, errors.New("not implemented")
}
func (r *fakeExportInspectionRepo) GetBatchByID(ctx context.Context, id uint) (*HostInspectionBatch, error) {
	if r.batch == nil {
		return nil, errors.New("not implemented")
	}
	return r.batch, nil
}
func (r *fakeExportInspectionRepo) GetBatchItems(ctx context.Context, batchID uint) ([]*HostInspectionBatchItem, error) {
	return r.items, nil
}
func (r *fakeExportInspectionRepo) FindBatchByIdempotencyKey(ctx context.Context, operatorID uint, key string) (*HostInspectionBatch, error) {
	return nil, errors.New("not implemented")
}
func (r *fakeExportInspectionRepo) UpdateBatchItemByReport(ctx context.Context, report *HostInspectionReport) error {
	return nil
}
func (r *fakeExportInspectionRepo) RefreshBatchStatus(ctx context.Context, batchID uint) (*HostInspectionBatch, error) {
	return nil, errors.New("not implemented")
}
func (r *fakeExportInspectionRepo) MarkRunningBatchesTimeout(ctx context.Context, cutoff time.Time) error {
	return nil
}

func TestExportReportDOCXReportNotFound(t *testing.T) {
	uc := &HostInspectionUseCase{repo: &fakeExportInspectionRepo{err: errors.New("not found")}}
	_, _, err := uc.ExportReportDOCX(context.Background(), 1)
	if err == nil {
		t.Fatal("ExportReportDOCX() error = nil, want not found")
	}
}

func TestListBatchesReturnsOperatorScopedPage(t *testing.T) {
	now := time.Date(2026, 6, 17, 9, 54, 0, 0, time.Local)
	oldBatch := &HostInspectionBatch{BatchNo: "HIB-old", Status: HostInspectionStatusSuccess, OperatorID: 7, TotalHosts: 2, SuccessCount: 2}
	oldBatch.ID = 1
	oldBatch.CreatedAt = now.Add(-time.Minute)
	newBatch := &HostInspectionBatch{BatchNo: "HIB-new", Status: HostInspectionStatusPartialFailed, OperatorID: 7, TotalHosts: 3, SuccessCount: 2, FailedCount: 1}
	newBatch.ID = 2
	newBatch.CreatedAt = now
	otherBatch := &HostInspectionBatch{BatchNo: "HIB-other", Status: HostInspectionStatusSuccess, OperatorID: 8, TotalHosts: 1, SuccessCount: 1}
	otherBatch.ID = 3
	otherBatch.CreatedAt = now.Add(time.Minute)
	uc := &HostInspectionUseCase{repo: &fakeExportInspectionRepo{
		batches: []*HostInspectionBatch{oldBatch, newBatch, otherBatch},
	}}

	list, total, err := uc.ListBatches(context.Background(), HostInspectionBatchQuery{Page: 1, PageSize: 1, OperatorID: 7})
	if err != nil {
		t.Fatalf("ListBatches() error = %v", err)
	}
	if total != 2 {
		t.Fatalf("total = %d, want 2", total)
	}
	if len(list) != 1 {
		t.Fatalf("list len = %d, want 1", len(list))
	}
	if list[0].BatchNo != "HIB-new" {
		t.Fatalf("list[0].BatchNo = %q, want HIB-new", list[0].BatchNo)
	}
}

func TestReportListItemIncludesBatchID(t *testing.T) {
	uc := &HostInspectionUseCase{}
	item := uc.toReportListItem(&HostInspectionReport{
		ReportNo:    "HIR-1",
		BatchID:     99,
		HostID:      3,
		ReportType:  HostInspectionReportTypeBatch,
		CollectMode: HostInspectionModeQuick,
		Status:      HostInspectionStatusSuccess,
	})
	if item.BatchID != 99 {
		t.Fatalf("BatchID = %d, want 99", item.BatchID)
	}
}

func TestExportReportDOCXEmptyReport(t *testing.T) {
	now := time.Now()
	report := &HostInspectionReport{
		ReportNo:              "HIR-empty",
		HostNameSnapshot:      "host-1",
		HostIPSnapshot:        "192.168.1.188",
		HostGroupNameSnapshot: "default",
		CollectMode:           HostInspectionModeLive,
		MetricWindow:          "1h",
		Status:                HostInspectionStatusSuccess,
		HealthScore:           100,
		RiskLevel:             HostInspectionRiskLow,
		GeneratedAt:           &now,
		OperatorName:          "admin",
	}
	report.ID = 1
	uc := &HostInspectionUseCase{repo: &fakeExportInspectionRepo{report: report}}

	data, filename, err := uc.ExportReportDOCX(context.Background(), report.ID)
	if err != nil {
		t.Fatalf("ExportReportDOCX() error = %v", err)
	}
	if filename != "HIR-empty.docx" {
		t.Fatalf("filename = %q, want HIR-empty.docx", filename)
	}
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("open exported docx: %v", err)
	}
	foundDocument := false
	for _, file := range reader.File {
		if file.Name == "word/document.xml" {
			foundDocument = true
			rc, err := file.Open()
			if err != nil {
				t.Fatalf("open document.xml: %v", err)
			}
			buf := new(bytes.Buffer)
			_, _ = buf.ReadFrom(rc)
			_ = rc.Close()
			if !strings.Contains(buf.String(), "无数据") {
				t.Fatalf("empty export should include placeholder: %s", buf.String())
			}
		}
	}
	if !foundDocument {
		t.Fatal("exported docx missing word/document.xml")
	}
}

func TestBuildBatchSummaryAggregatesScoredHostsAndCommonIssues(t *testing.T) {
	now := time.Now()
	report1 := &HostInspectionReport{
		ReportNo:              "HIR-1",
		HostID:                1,
		HostNameSnapshot:      "host-a",
		HostIPSnapshot:        "10.0.0.1",
		Status:                HostInspectionStatusSuccess,
		HealthScore:           88,
		RiskLevel:             HostInspectionRiskLow,
		DataSourceStatus:      "ok",
		GeneratedAt:           &now,
		FinishedAt:            &now,
		HostGroupNameSnapshot: "prod",
	}
	report1.ID = 11
	report2 := &HostInspectionReport{
		ReportNo:         "HIR-2",
		HostID:           2,
		HostNameSnapshot: "host-b",
		HostIPSnapshot:   "10.0.0.2",
		Status:           HostInspectionStatusPartialFailed,
		HealthScore:      70,
		RiskLevel:        HostInspectionRiskHigh,
		DataSourceStatus: "partial",
		GeneratedAt:      &now,
		FinishedAt:       &now,
	}
	report2.ID = 12
	report1.CheckResultsJSON = encodeInspectionJSON([]HostInspectionCheckResult{
		{Category: "agent", CheckKey: "agent_heartbeat_stale", Status: HostInspectionCheckFailed, Severity: HostInspectionSeverityHigh},
	})
	report2.CheckResultsJSON = encodeInspectionJSON([]HostInspectionCheckResult{
		{Category: "agent", CheckKey: "agent_heartbeat_stale", Status: HostInspectionCheckFailed, Severity: HostInspectionSeverityHigh},
		{Category: "disk", CheckKey: "mount_usage_warning", Status: HostInspectionCheckFailed, Severity: HostInspectionSeverityWarning},
		{Category: "metric", CheckKey: "prometheus_skipped", Status: HostInspectionCheckSkipped},
	})
	repo := &fakeExportInspectionRepo{
		batch: &HostInspectionBatch{
			BatchNo:      "HIB-1",
			BatchName:    "主机批量巡检",
			CollectMode:  HostInspectionModeQuick,
			MetricWindow: "1h",
			Status:       HostInspectionStatusPartialFailed,
			TotalHosts:   3,
			SkippedCount: 1,
			OperatorName: "admin",
		},
		items: []*HostInspectionBatchItem{
			{HostID: 1, ReportID: 11, HostNameSnapshot: "host-a", HostIPSnapshot: "10.0.0.1", Status: HostInspectionStatusSuccess, HealthScore: 88, RiskLevel: HostInspectionRiskLow},
			{HostID: 2, ReportID: 12, HostNameSnapshot: "host-b", HostIPSnapshot: "10.0.0.2", Status: HostInspectionStatusPartialFailed, HealthScore: 70, RiskLevel: HostInspectionRiskHigh},
			{HostID: 3, HostNameSnapshot: "host-c", HostIPSnapshot: "10.0.0.3", Status: HostInspectionStatusFailed, ErrorMessage: "连接失败"},
		},
		reports: []*HostInspectionReport{report1, report2},
		findings: []*HostInspectionFinding{
			{ReportID: 11, HostID: 1, Category: "agent", CheckKey: "agent_heartbeat_stale", Title: "Agent 心跳已过期", Severity: HostInspectionSeverityHigh, Status: HostInspectionFindingStatusFailed, ScoreDeduct: 12, CurrentValue: "10分钟前", Threshold: "180s 内", Suggestion: "检查 Agent 进程", SortOrder: 1},
			{ReportID: 12, HostID: 2, Category: "agent", CheckKey: "agent_heartbeat_stale", Title: "Agent 心跳已过期", Severity: HostInspectionSeverityHigh, Status: HostInspectionFindingStatusFailed, ScoreDeduct: 12, CurrentValue: "20分钟前", Threshold: "180s 内", Suggestion: "检查 Agent 进程", SortOrder: 1},
			{ReportID: 12, HostID: 2, Category: "disk", CheckKey: "mount_usage_warning", Title: "挂载点磁盘使用率偏高", Severity: HostInspectionSeverityWarning, Status: HostInspectionFindingStatusFailed, ScoreDeduct: 6, CurrentValue: "/data 82%", Threshold: "< 80%", Suggestion: "规划容量", SortOrder: 2},
			{ReportID: 12, HostID: 2, Category: "metric", CheckKey: "prometheus_skipped", Title: "Prometheus 暂无可用数据", Severity: HostInspectionSeverityInfo, Status: HostInspectionFindingStatusSkipped, SortOrder: 3},
		},
	}
	uc := &HostInspectionUseCase{repo: repo}

	summary, err := uc.BuildBatchSummary(context.Background(), 1)
	if err != nil {
		t.Fatalf("BuildBatchSummary() error = %v", err)
	}
	if summary.SuccessHosts != 1 || summary.PartialHosts != 1 || summary.FailedHosts != 1 || summary.SkippedHosts != 1 {
		t.Fatalf("status counts = success %d partial %d failed %d skipped %d", summary.SuccessHosts, summary.PartialHosts, summary.FailedHosts, summary.SkippedHosts)
	}
	if summary.EvaluatedHostCount != 2 || summary.AvgHealthScore != nil {
		t.Fatalf("result count=%d, score=%v", summary.EvaluatedHostCount, summary.AvgHealthScore)
	}
	if summary.RiskHostCount != 2 || summary.HighestRiskLevel != HostInspectionRiskHigh {
		t.Fatalf("risk summary = hosts %d level %q", summary.RiskHostCount, summary.HighestRiskLevel)
	}
	if summary.ActionableFindingTotal != 3 || summary.HighCount != 2 || summary.WarningCount != 1 {
		t.Fatalf("finding counts = total %d high %d warning %d", summary.ActionableFindingTotal, summary.HighCount, summary.WarningCount)
	}
	if len(summary.CommonIssues) == 0 || summary.CommonIssues[0].CheckKey != "agent_heartbeat_stale" || summary.CommonIssues[0].HostCount != 2 {
		t.Fatalf("common issues not aggregated: %#v", summary.CommonIssues)
	}
	if len(summary.FailedItems) != 1 || summary.FailedItems[0].HostName != "host-c" {
		t.Fatalf("failed items = %#v", summary.FailedItems)
	}
	if summary.Coverage.Applicable != 4 || summary.Coverage.Failed != 3 || summary.Coverage.Skipped != 1 {
		t.Fatalf("check counts do not match frozen report results: %+v", summary.Coverage)
	}
	if !strings.Contains(summary.Conclusion, "检查项 4") || !strings.Contains(summary.Conclusion, "异常 3") || !strings.Contains(summary.Conclusion, "数据不足 1") || strings.Contains(summary.Conclusion, "健康分") {
		t.Fatalf("conclusion = %s", summary.Conclusion)
	}
}

func TestExportBatchDOCXUsesSummaryReport(t *testing.T) {
	now := time.Now()
	report := &HostInspectionReport{
		ReportNo:         "HIR-1",
		HostID:           1,
		HostNameSnapshot: "host-a",
		HostIPSnapshot:   "10.0.0.1",
		Status:           HostInspectionStatusSuccess,
		HealthScore:      92,
		RiskLevel:        HostInspectionRiskLow,
		DataSourceStatus: "ok",
		GeneratedAt:      &now,
	}
	report.ID = 11
	ApplyHostInspectionTemplateSnapshot(report, DefaultHostInspectionTemplateSnapshot())
	if err := ApplyHostInspectionCheckResults(report, []HostInspectionCheckResult{
		{Category: "resource", CheckKey: "memory_usage", ResourceKey: "memory", Title: "内存使用率", Status: HostInspectionCheckFailed, Severity: HostInspectionSeverityHigh, Trustworthy: true, CurrentValue: "96.00%", Threshold: "异常 ≥ 90.00%"},
		{Category: "metric", CheckKey: "inode_usage", ResourceKey: "filesystem:all", Title: "inode 使用率", Status: HostInspectionCheckSkipped, Reason: "最新指标采样缺失或已过期"},
		{Category: "process", CheckKey: "top_process_high_usage", ResourceKey: "process:normal", Title: "正常进程资源明细", Status: HostInspectionCheckPassed, Trustworthy: true, CurrentValue: "内存 1.00%"},
	}); err != nil {
		t.Fatal(err)
	}
	uc := &HostInspectionUseCase{repo: &fakeExportInspectionRepo{
		batch:   &HostInspectionBatch{BatchNo: "HIB-docx", BatchName: "主机批量巡检", Status: HostInspectionStatusSuccess, TotalHosts: 1, OperatorName: "admin"},
		items:   []*HostInspectionBatchItem{{HostID: 1, ReportID: 11, HostNameSnapshot: "host-a", HostIPSnapshot: "10.0.0.1", Status: HostInspectionStatusSuccess, HealthScore: 92, RiskLevel: HostInspectionRiskLow}},
		reports: []*HostInspectionReport{report},
	}}

	data, filename, err := uc.ExportBatchDOCX(context.Background(), 1)
	if err != nil {
		t.Fatalf("ExportBatchDOCX() error = %v", err)
	}
	if filename != "HIB-docx.docx" {
		t.Fatalf("filename = %q, want HIB-docx.docx", filename)
	}
	documentXML := readDocxDocumentXML(t, data)
	for _, expected := range []string{"主机巡检汇总报告", "主机检查汇总", "异常明细", "周期告警记录", "host-a", "内存使用率", "96.00%", "inode 使用率", "数据不足"} {
		if !strings.Contains(documentXML, expected) {
			t.Fatalf("summary document missing %q", expected)
		}
	}
	for _, detailedOnly := range []string{"基础巡检", "正常进程资源明细"} {
		if strings.Contains(documentXML, detailedOnly) {
			t.Fatalf("summary unexpectedly expands individual report details: %q", detailedOnly)
		}
	}

	t.Run("single_host_docx_retains_full_checks", func(t *testing.T) {
		data, filename, err := uc.ExportReportDOCX(context.Background(), report.ID)
		if err != nil {
			t.Fatal(err)
		}
		if filename != "HIR-1.docx" {
			t.Fatalf("single report filename = %q", filename)
		}
		document := readDocxDocumentXML(t, data)
		for _, expected := range []string{"主机巡检报告", "内存使用率", "inode 使用率", "正常进程资源明细"} {
			if !strings.Contains(document, expected) {
				t.Fatalf("single report missing %q", expected)
			}
		}
	})

	for _, tc := range []struct {
		name     string
		export   func(context.Context, uint) ([]byte, string, error)
		id       uint
		filename string
		sheet    string
		summary  bool
	}{
		{"summary_xlsx_retains_exceptions", uc.ExportBatchXLSX, 1, "HIB-docx.xlsx", "异常明细", true},
		{"single_host_xlsx_retains_full_checks", uc.ExportReportXLSX, report.ID, "HIR-1.xlsx", "基础巡检", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, filename, err := tc.export(context.Background(), tc.id)
			if err != nil {
				t.Fatal(err)
			}
			if filename != tc.filename {
				t.Fatalf("workbook filename = %q, want %q", filename, tc.filename)
			}
			workbook, err := excelize.OpenReader(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			defer workbook.Close()
			rows, err := workbook.GetRows(tc.sheet)
			if err != nil {
				t.Fatal(err)
			}
			text := ""
			for _, row := range rows {
				text += strings.Join(row, " ") + "\n"
			}
			for _, expected := range []string{"内存使用率", "96.00%", "inode 使用率", "数据不足"} {
				if !strings.Contains(text, expected) {
					t.Fatalf("%s missing %q", tc.sheet, expected)
				}
			}
			if strings.Contains(text, "正常进程资源明细") == tc.summary {
				t.Fatalf("normal process details do not match the export scope: %s", tc.name)
			}
			if tc.summary {
				for _, name := range workbook.GetSheetList() {
					if name == "基础巡检" {
						t.Fatal("summary workbook unexpectedly expands all host checks")
					}
				}
			}
		})
	}
}

func TestDocxDisplayFindingsMergesWildcardIPv4IPv6SensitivePort(t *testing.T) {
	findings := []*HostInspectionFindingVO{
		{
			Category:     "network",
			CheckKey:     "sensitive_port_exposed",
			Title:        "MySQL 敏感端口监听范围较大",
			Severity:     HostInspectionSeverityHigh,
			Status:       HostInspectionFindingStatusFailed,
			ScoreDeduct:  12,
			CurrentValue: "tcp/3306 0.0.0.0",
			Threshold:    "仅监听必要地址",
			Evidence: map[string]any{
				"protocol":    "tcp",
				"listenAddr":  "0.0.0.0",
				"port":        3306,
				"processName": "docker-proxy",
				"pid":         3285,
			},
			Suggestion: "收敛监听地址、限制安全组或增加访问控制",
			Reason:     "MySQL 敏感端口监听范围较大：当前值为 tcp/3306 0.0.0.0，期望值为 仅监听必要地址。",
			Impact:     "监听范围过大可能扩大服务暴露面，增加被扫描、爆破或误访问风险。",
			Verify:     "收敛监听地址或安全组后重新巡检，确认敏感端口不再暴露。",
			Source:     "inventory.listening_ports_json",
			SortOrder:  52,
		},
		{
			Category:     "network",
			CheckKey:     "sensitive_port_exposed",
			Title:        "MySQL 敏感端口监听范围较大",
			Severity:     HostInspectionSeverityHigh,
			Status:       HostInspectionFindingStatusFailed,
			ScoreDeduct:  12,
			CurrentValue: "tcp/3306 ::",
			Threshold:    "仅监听必要地址",
			Evidence: map[string]any{
				"protocol":    "tcp",
				"listenAddr":  "::",
				"port":        3306,
				"processName": "docker-proxy",
				"pid":         3294,
			},
			Suggestion: "收敛监听地址、限制安全组或增加访问控制",
			Reason:     "MySQL 敏感端口监听范围较大：当前值为 tcp/3306 ::，期望值为 仅监听必要地址。",
			Impact:     "监听范围过大可能扩大服务暴露面，增加被扫描、爆破或误访问风险。",
			Verify:     "收敛监听地址或安全组后重新巡检，确认敏感端口不再暴露。",
			Source:     "inventory.listening_ports_json",
			SortOrder:  53,
		},
		{
			Category:     "network",
			CheckKey:     "sensitive_port_exposed",
			Title:        "MySQL 敏感端口监听范围较大",
			Severity:     HostInspectionSeverityWarning,
			Status:       HostInspectionFindingStatusFailed,
			CurrentValue: "tcp/3306 192.168.1.12",
			Threshold:    "仅监听必要地址",
			Evidence: map[string]any{
				"protocol":    "tcp",
				"listenAddr":  "192.168.1.12",
				"port":        3306,
				"processName": "mysqld",
				"pid":         3306,
			},
			Suggestion: "收敛监听地址、限制安全组或增加访问控制",
			SortOrder:  54,
		},
	}

	display := docxDisplayFindings(findings)
	if len(display) != 2 {
		t.Fatalf("display findings len = %d, want 2", len(display))
	}
	if display[0].CurrentValue != "tcp/3306 0.0.0.0、::" {
		t.Fatalf("merged current value = %q", display[0].CurrentValue)
	}
	if !strings.Contains(display[0].Reason, "tcp/3306 0.0.0.0、::") {
		t.Fatalf("merged reason did not use merged current value: %s", display[0].Reason)
	}
	if display[1].CurrentValue != "tcp/3306 192.168.1.12" {
		t.Fatalf("non-wildcard finding should not merge: %q", display[1].CurrentValue)
	}

	priorityRows := docxPriorityRows(display)
	if len(priorityRows) != 1 {
		t.Fatalf("priority rows len = %d, want 1", len(priorityRows))
	}
	details := docxFindingDetails(display)
	if len(details) != 2 || details[0].CurrentValue != "tcp/3306 0.0.0.0、::" {
		t.Fatalf("details not merged: %#v", details)
	}
}

func TestInspectionExportValueFallsBackForDisplayName(t *testing.T) {
	row := map[string]any{
		"processName": "java",
		"name":        "ignored",
	}
	if got := inspectionExportValue(row, "displayName"); got != "java" {
		t.Fatalf("displayName fallback = %v, want java", got)
	}

	row["displayName"] = "order-service"
	if got := inspectionExportValue(row, "displayName"); got != "order-service" {
		t.Fatalf("displayName = %v, want order-service", got)
	}
}

func TestExportBatchTier1DeliveryDOCXXLSXPDFAndArchive(t *testing.T) {
	now := time.Now()
	report1 := &HostInspectionReport{
		ReportNo:              "HIR-t1-1",
		HostID:                1,
		HostNameSnapshot:      "web-prod-01",
		HostIPSnapshot:        "10.10.1.10",
		HostGroupNameSnapshot: "核心交易",
		OSTypeSnapshot:        "linux",
		ManagementModeSnapshot: "agent",
		Status:                HostInspectionStatusSuccess,
		RiskLevel:             HostInspectionRiskHigh,
		DataSourceStatus:      "ok",
		GeneratedAt:           &now,
		FinishedAt:            &now,
		ResourceSummaryJSON:   `{"cpuCores":8,"cpuUsage":42.5,"memoryTotal":34359738368,"memoryUsage":81.2,"diskTotal":536870912000,"diskUsage":86.4,"uptime":"45天"}`,
		MetricSummaryJSON:     `{"cpuMax":78.5,"memoryMax":88.0,"diskMax":86.4,"load1Max":2.35,"diskBusyRatioMax":18.4}`,
		DiskSummaryJSON:       `[{"device":"/dev/vda1","mountPoint":"/data","fstype":"ext4","usage":86.4,"storageType":"local"}]`,
		DataFreshnessJSON:     `{"confidenceLevel":"high","hostSnapshot":{"status":"ok"},"inventory":{"status":"ok"},"prometheus":{"status":"ok"}}`,
	}
	report1.ID = 101
	ApplyHostInspectionTemplateSnapshot(report1, DefaultHostInspectionTemplateSnapshot())
	if err := ApplyHostInspectionCheckResults(report1, []HostInspectionCheckResult{
		{Category: "resource", CheckKey: "memory_usage", ResourceKey: "memory", Title: "内存使用率", Status: HostInspectionCheckFailed, Severity: HostInspectionSeverityHigh, Trustworthy: true, CurrentValue: "81.20%", Threshold: "warning 75.00% / high 90.00%"},
		{Category: "disk", CheckKey: "mount_usage", ResourceKey: "mount:/data", Title: "挂载点容量 /data", Status: HostInspectionCheckFailed, Severity: HostInspectionSeverityWarning, Trustworthy: true, CurrentValue: "86.40%", Threshold: "warning 80.00% / high 90.00%"},
	}); err != nil {
		t.Fatal(err)
	}

	repo := &fakeExportInspectionRepo{
		batch: &HostInspectionBatch{
			BatchNo:      "HIB-tier1-001",
			BatchName:    "核心交易周度巡检",
			Status:       HostInspectionStatusPartialFailed,
			TotalHosts:   2,
			SkippedCount: 1,
			OperatorName: "ops-lead",
			DurationMS:   15000,
			TemplateSnapshotJSON: report1.TemplateSnapshotJSON,
		},
		items: []*HostInspectionBatchItem{
			{HostID: 1, ReportID: 101, HostNameSnapshot: "web-prod-01", HostIPSnapshot: "10.10.1.10", Status: HostInspectionStatusSuccess, RiskLevel: HostInspectionRiskHigh},
			{HostID: 2, HostNameSnapshot: "db-prod-02", HostIPSnapshot: "10.10.1.20", Status: HostInspectionStatusTimeout, ErrorMessage: "Agent 连接超时"},
		},
		reports: []*HostInspectionReport{report1},
		findings: []*HostInspectionFinding{
			{ReportID: 101, HostID: 1, Category: "resource", CheckKey: "memory_usage", ResourceKey: "memory", Title: "内存使用率偏高", Severity: HostInspectionSeverityHigh, Status: HostInspectionFindingStatusFailed, CurrentValue: "81.20%", Threshold: ">= 75%", Suggestion: "排查 Java 堆内存占用", EvidenceJSON: `{"impact":"可能触发 OOM","verify":"复查内存水位"}`, SortOrder: 1},
		},
	}
	uc := &HostInspectionUseCase{repo: repo}
	uc.SetBrandProvider(func(context.Context) string { return "CloudOps交付" })

	// 1. DOCX checks
	docxData, docxName, err := uc.ExportBatchDOCX(context.Background(), 1)
	if err != nil {
		t.Fatalf("ExportBatchDOCX() error = %v", err)
	}
	if docxName != "HIB-tier1-001.docx" {
		t.Fatalf("docx filename = %q", docxName)
	}
	docXML := readDocxDocumentXML(t, docxData)
	for _, want := range []string{
		"CloudOps交付", "主机巡检汇总报告", "核心交易周度巡检",
		"一、巡检概览与变化趋势", "按业务分组健康统计", "核心交易",
		"共性问题 Top N", "二、重点风险与处置建议", "优先处置清单", "排查 Java 堆内存占用", "可能触发 OOM",
		"执行失败与未完成主机清单", "Agent 连接超时",
		"三、主机健康与资源水位全景", "主机资源与容量水位全景", "86.4% (/data)", "Load 2.35",
		"四、监控规则覆盖与周期告警", "五、数据可信度与巡检口径", "交付签核",
	} {
		if !strings.Contains(docXML, want) {
			t.Fatalf("batch DOCX missing Tier-1 content %q", want)
		}
	}
	for _, forbidden := range []string{"健康分", "评分", "扣分", "参与评分", "OpsHub", "基础巡检"} {
		if strings.Contains(docXML, forbidden) {
			t.Fatalf("batch DOCX leaked forbidden term %q", forbidden)
		}
	}

	// 2. XLSX checks
	xlsxData, xlsxName, err := uc.ExportBatchXLSX(context.Background(), 1)
	if err != nil {
		t.Fatalf("ExportBatchXLSX() error = %v", err)
	}
	if xlsxName != "HIB-tier1-001.xlsx" {
		t.Fatalf("xlsx filename = %q", xlsxName)
	}
	book, err := excelize.OpenReader(bytes.NewReader(xlsxData))
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	sheets := book.GetSheetList()
	sheetSet := map[string]bool{}
	for _, s := range sheets {
		sheetSet[s] = true
	}
	for _, wantSheet := range []string{"报告概览", "主机检查汇总", "资源水位全景", "优先处置清单", "异常明细", "共性问题", "业务分组汇总", "周期告警记录", "数据可信度", "判定阈值标准"} {
		if !sheetSet[wantSheet] {
			t.Fatalf("batch XLSX missing sheet %q, got %v", wantSheet, sheets)
		}
	}
	if sheetSet["基础巡检"] {
		t.Fatal("batch XLSX unexpectedly contains 基础巡检 sheet")
	}

	// 3. PDF & Archive ZIP checks with stubbed PDF converter
	origPDF := reportpdf.HTMLToPDF
	defer func() { reportpdf.HTMLToPDF = origPDF }()
	reportpdf.HTMLToPDF = func(_ context.Context, htmlContent string, _ reportpdf.PDFPageOptions) ([]byte, error) {
		return []byte("%PDF-1.4\n" + htmlContent[:minInt(len(htmlContent), 64)]), nil
	}

	pdfData, pdfName, err := uc.ExportBatchPDF(context.Background(), 1)
	if err != nil {
		t.Fatalf("ExportBatchPDF() error = %v", err)
	}
	if pdfName != "HIB-tier1-001.pdf" || !bytes.HasPrefix(pdfData, []byte("%PDF-")) {
		t.Fatalf("unexpected batch PDF result: name=%q len=%d", pdfName, len(pdfData))
	}

	zipData, zipName, err := uc.ExportBatchArchive(context.Background(), 1, "pdf", true)
	if err != nil {
		t.Fatalf("ExportBatchArchive(pdf) error = %v", err)
	}
	if !strings.HasSuffix(zipName, "-all-reports.zip") {
		t.Fatalf("unexpected zip name %q", zipName)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipData), int64(len(zipData)))
	if err != nil {
		t.Fatal(err)
	}
	hasSummaryPDF, hasHostPDF := false, false
	for _, f := range zr.File {
		if strings.HasPrefix(f.Name, "汇总报告-") && strings.HasSuffix(f.Name, ".pdf") {
			hasSummaryPDF = true
		}
		if strings.HasPrefix(f.Name, "主机明细/") && strings.HasSuffix(f.Name, ".pdf") {
			hasHostPDF = true
		}
	}
	if !hasSummaryPDF || !hasHostPDF {
		t.Fatalf("archive zip missing pdf entries: summary=%v host=%v", hasSummaryPDF, hasHostPDF)
	}
}

func TestExportZhuhaiRealWorldRefinements(t *testing.T) {
	now := time.Now()
	periodStart := now.Add(-5 * 24 * time.Hour)

	procItems := make([]HostInspectionProcess, 0, 120)
	for i := 0; i < 5; i++ {
		cpu := 1.5 - float64(i)*0.2
		mem := 4.2 + float64(i)*0.5
		procItems = append(procItems, HostInspectionProcess{
			Process:   agentprocess.Process{PID: 2000 + i, Name: "java", DisplayName: fmt.Sprintf("twms-service-%d.jar", i+1), CPUPercent: &cpu, MemoryPercent: &mem},
			Status:    HostInspectionCheckPassed,
			Threshold: "内存 < 80.00%",
		})
	}
	for i := 0; i < 115; i++ {
		zero := 0.0
		procItems = append(procItems, HostInspectionProcess{
			Process:   agentprocess.Process{PID: 100 + i, Name: fmt.Sprintf("kworker/0:%d", i), CPUPercent: &zero, MemoryPercent: &zero},
			Status:    HostInspectionCheckPassed,
			Threshold: "内存 < 80.00%",
		})
	}
	procSnapBytes, err := json.Marshal(HostInspectionProcessSnapshot{
		Version:         agentprocess.SnapshotVersion,
		CPUPercentBasis: "host",
		LogicalCPUCount: 40,
		CollectedAt:     now,
		Total:           len(procItems),
		Complete:        true,
		Items:           procItems,
	})
	if err != nil {
		t.Fatal(err)
	}

	monItems := make([]InspectionMonitorPeriodItem, 0, 20)
	ruleNames := []string{"错误日志持续增多", "请求超时频繁", "下游连接失败", "JVM 内存溢出"}
	for svc := 1; svc <= 5; svc++ {
		for _, rn := range ruleNames {
			monItems = append(monItems, InspectionMonitorPeriodItem{
				Source:         "application_logs",
				SourceName:     "应用日志监控",
				RuleName:       rn,
				HostIP:         "10.42.188.94",
				MonitorObject:  fmt.Sprintf("twms-service-%d", svc),
				RuleState:      "enabled",
				EnabledAt:      &periodStart,
				Condition:      "300 秒内 ≥ 5 次",
				CurrentValue:   "300 秒内 0 次",
				CoveredSeconds: 432000,
			})
		}
	}
	monBytes, err := json.Marshal(HostInspectionMonitoringSummary{
		Version:     1,
		PeriodStart: periodStart,
		PeriodEnd:   now,
		Items:       monItems,
	})
	if err != nil {
		t.Fatal(err)
	}

	linuxReport := &HostInspectionReport{
		ReportNo:               "HIR-zhuhai-linux",
		HostID:                 1,
		HostNameSnapshot:       "珠海消防-10.42.188.94",
		HostIPSnapshot:         "10.42.188.94",
		HostGroupNameSnapshot:  "珠海消防",
		OSTypeSnapshot:         "linux",
		ManagementModeSnapshot: "agent",
		Status:                 HostInspectionStatusSuccess,
		RiskLevel:              HostInspectionRiskHigh,
		DataSourceStatus:       "ok",
		GeneratedAt:            &now,
		FinishedAt:             &now,
		SnapshotJSON:           `{"host":{"hostname":"localhost.localdomain","os":"centos 7.9.2009","arch":"x86_64","kernel":"3.10.0","managementMode":"agent"}}`,
		ResourceSummaryJSON:    `{"cpuCores":40,"cpuUsage":1.18,"memoryTotal":100824358912,"memoryUsage":80.03,"diskTotal":6597069766656,"diskUsage":83.95,"uptime":"774d 6h 6m"}`,
		DiskSummaryJSON:        `[{"device":"nfsd","mountPoint":"/proc/fs/nfsd","fstype":"nfsd","usage":0.0},{"device":"gvfs","mountPoint":"/run/user/0/gvfs","fstype":"fuse.gvfsd-fuse","usage":0.0},{"device":"/dev/sda3","mountPoint":"/home","fstype":"ext4","usage":85.17,"storageType":"local"}]`,
		ProcessSnapshotJSON:    string(procSnapBytes),
		MonitoringSummaryJSON:  string(monBytes),
		DataFreshnessJSON:      `{"confidenceLevel":"high","hostSnapshot":{"status":"ok"},"inventory":{"status":"ok"},"prometheus":{"status":"ok"}}`,
	}
	linuxReport.ID = 201
	ApplyHostInspectionTemplateSnapshot(linuxReport, DefaultHostInspectionTemplateSnapshot())
	if err := ApplyHostInspectionCheckResults(linuxReport, []HostInspectionCheckResult{
		{Category: "resource", CheckKey: "memory_usage", ResourceKey: "memory", Title: "内存使用率", Status: HostInspectionCheckPassed, Severity: HostInspectionSeverityWarning, Trustworthy: true, CurrentValue: "80.03%", Threshold: "warning 75.00% / high 90.00%"},
		{Category: "disk", CheckKey: "mount_usage", ResourceKey: "mount:/proc/fs/nfsd", Title: "挂载点容量 /proc/fs/nfsd", Status: HostInspectionCheckPassed, Trustworthy: true, CurrentValue: "0.00%", Threshold: "warning 80.00% / high 90.00%"},
		{Category: "disk", CheckKey: "mount_usage", ResourceKey: "mount:/run/user/0/gvfs", Title: "挂载点容量 /run/user/0/gvfs", Status: HostInspectionCheckPassed, Trustworthy: true, CurrentValue: "0.00%", Threshold: "warning 80.00% / high 90.00%"},
		{Category: "disk", CheckKey: "mount_usage", ResourceKey: "mount:/home", Title: "挂载点容量 /home", Status: HostInspectionCheckPassed, Severity: HostInspectionSeverityWarning, Trustworthy: true, CurrentValue: "85.17%", Threshold: "warning 80.00% / high 90.00%"},
		{Category: "metric", CheckKey: "inode_usage", ResourceKey: "filesystem:all", Title: "inode 使用率", Status: HostInspectionCheckPassed, Trustworthy: true, CurrentValue: "0.17", Threshold: "warning 85.00 / high 95.00"},
		{Category: "metric", CheckKey: "filesystem_readonly", ResourceKey: "filesystem:all", Title: "文件系统只读状态", Status: HostInspectionCheckPassed, Trustworthy: true, CurrentValue: "0.00", Threshold: "warning 1.00 / high 1.00"},
		{Category: "network", CheckKey: "sensitive_port_exposed", ResourceKey: "port:tcp:3306", Title: "MySQL 敏感端口监听范围较大", Status: HostInspectionCheckFailed, Severity: HostInspectionSeverityHigh, Trustworthy: true, CurrentValue: "tcp/3306 ::", Threshold: "仅监听必要地址"},
	}); err != nil {
		t.Fatal(err)
	}

	winReport := &HostInspectionReport{
		ReportNo:               "HIR-zhuhai-win",
		HostID:                 2,
		HostNameSnapshot:       "珠海消防-10.42.188.93",
		HostIPSnapshot:         "10.42.188.93",
		HostGroupNameSnapshot:  "珠海消防",
		OSTypeSnapshot:         "windows",
		ManagementModeSnapshot: "agent",
		Status:                 HostInspectionStatusPartialFailed,
		RiskLevel:              HostInspectionRiskHigh,
		DataSourceStatus:       "partial",
		GeneratedAt:            &now,
		FinishedAt:             &now,
		SnapshotJSON:           `{"host":{"hostname":"WIN-HODQP3GKRAS","os":"Microsoft Windows Server 2016 Standard","arch":"x86_64"}}`,
		ResourceSummaryJSON:    `{"cpuCores":20,"cpuUsage":5.70,"memoryTotal":68354408448,"memoryUsage":26.0,"diskTotal":4793870000000,"diskUsage":12.18,"uptime":"8d 8h 28m"}`,
		DataFreshnessJSON:      `{"confidenceLevel":"low","hostSnapshot":{"status":"ok"},"inventory":{"status":"missing"}}`,
	}
	winReport.ID = 202
	ApplyHostInspectionTemplateSnapshot(winReport, DefaultHostInspectionTemplateSnapshot())
	if err := ApplyHostInspectionCheckResults(winReport, []HostInspectionCheckResult{
		{Category: "agent", CheckKey: "agent_registered", ResourceKey: "agent", Title: "Agent 注册状态", Status: HostInspectionCheckFailed, Severity: HostInspectionSeverityHigh, Trustworthy: true, CurrentValue: "Agent 模式但尚未注册", Threshold: "Agent 已完成注册"},
		{Category: "agent", CheckKey: "agent_heartbeat", ResourceKey: "agent", Title: "Agent 心跳", Status: HostInspectionCheckSkipped, CurrentValue: "尚无上报时间", Threshold: "180 秒内更新"},
		{Category: "agent", CheckKey: "agent_inventory", ResourceKey: "agent", Title: "Agent 库存上报", Status: HostInspectionCheckSkipped, CurrentValue: "尚无上报时间", Threshold: "180 秒内更新"},
		{Category: "network", CheckKey: "network_source", ResourceKey: "ports:all", Title: "监听端口数据源", Status: HostInspectionCheckSkipped, CurrentValue: "完整监听端口列表缺失或已过期"},
		{Category: "metric", CheckKey: "inode_usage", ResourceKey: "filesystem:all", Title: "inode 使用率", Status: HostInspectionCheckSkipped, CurrentValue: "—", Threshold: "warning 85.00 / high 95.00"},
		{Category: "metric", CheckKey: "filesystem_readonly", ResourceKey: "filesystem:all", Title: "文件系统只读状态", Status: HostInspectionCheckSkipped, CurrentValue: "—", Threshold: "warning 1.00 / high 1.00"},
		{Category: "metric", CheckKey: "disk_io_pressure", ResourceKey: "disk:all", Title: "磁盘 IO 压力", Status: HostInspectionCheckSkipped, CurrentValue: "—"},
		{Category: "process", CheckKey: "process_collection", ResourceKey: "process:all", Title: "全量进程采集", Status: HostInspectionCheckSkipped, CurrentValue: "获取 Agent 记录失败: record not found", Threshold: "完整采集全部进程"},
	}); err != nil {
		t.Fatal(err)
	}

	repo := &fakeExportInspectionRepo{
		batch: &HostInspectionBatch{
			BatchNo:              "HIB-zhuhai-01",
			BatchName:            "珠海消防基础设施巡检",
			Status:               HostInspectionStatusPartialFailed,
			TotalHosts:           2,
			OperatorName:         "ops",
			TemplateSnapshotJSON: linuxReport.TemplateSnapshotJSON,
		},
		items: []*HostInspectionBatchItem{
			{HostID: 1, ReportID: 201, HostNameSnapshot: "珠海消防-10.42.188.94", HostIPSnapshot: "10.42.188.94", Status: HostInspectionStatusSuccess, RiskLevel: HostInspectionRiskHigh},
			{HostID: 2, ReportID: 202, HostNameSnapshot: "珠海消防-10.42.188.93", HostIPSnapshot: "10.42.188.93", Status: HostInspectionStatusPartialFailed, RiskLevel: HostInspectionRiskHigh},
		},
		reports: []*HostInspectionReport{linuxReport, winReport},
		findings: []*HostInspectionFinding{
			{ReportID: 201, HostID: 1, Category: "network", CheckKey: "sensitive_port_exposed", ResourceKey: "port:tcp:3306", Title: "MySQL 敏感端口监听范围较大", Severity: HostInspectionSeverityHigh, Status: HostInspectionFindingStatusFailed, CurrentValue: "tcp/3306 ::", Threshold: "仅监听必要地址", Suggestion: "收敛监听地址"},
			{ReportID: 202, HostID: 2, Category: "agent", CheckKey: "agent_registered", ResourceKey: "agent", Title: "Agent 注册状态", Severity: HostInspectionSeverityHigh, Status: HostInspectionFindingStatusFailed, CurrentValue: "Agent 模式但尚未注册", Threshold: "Agent 已完成注册", Suggestion: "完成 Agent 注册"},
		},
	}
	uc := &HostInspectionUseCase{repo: repo}

	// 1. Batch DOCX checks
	batchDocx, _, err := uc.ExportBatchDOCX(context.Background(), 1)
	if err != nil {
		t.Fatalf("ExportBatchDOCX() error = %v", err)
	}
	batchXML := readDocxDocumentXML(t, batchDocx)
	for _, want := range []string{"CentOS 7", "超过 365 天", "774 天", "内存 ≥75% 或磁盘 ≥80%", "数据不足与待核实明细", "采集不完整（共 5 项未判定）", "/home"} {
		if !strings.Contains(batchXML, want) {
			t.Fatalf("batch DOCX missing refinement %q", want)
		}
	}
	for _, unwanted := range []string{"record not found", "/proc/fs/nfsd", "/run/user/0/gvfs", "健康分", "评分", "扣分", "参与评分", "OpsHub"} {
		if strings.Contains(batchXML, unwanted) {
			t.Fatalf("batch DOCX leaked unwanted text %q", unwanted)
		}
	}

	// 2. Single Linux DOCX checks
	linuxDocx, _, err := uc.ExportReportDOCX(context.Background(), linuxReport.ID)
	if err != nil {
		t.Fatalf("ExportReportDOCX(linux) error = %v", err)
	}
	linuxXML := readDocxDocumentXML(t, linuxDocx)
	for _, want := range []string{"珠海消防-10.42.188.94（OS: localhost.localdomain）", "关注", "0.17%", "无只读挂载（0 个）", "不允许存在只读挂载", "共 20 条规则（覆盖 5 个监控对象）", "本统计周期内未触发告警记录", "进程检查摘要（共 120 个"} {
		if !strings.Contains(linuxXML, want) {
			t.Fatalf("single linux DOCX missing %q", want)
		}
	}
	for _, unwanted := range []string{"kworker/0:110", "/proc/fs/nfsd", "/run/user/0/gvfs", "twms-service-1\n"} {
		if strings.Contains(linuxXML, unwanted) {
			t.Fatalf("single linux DOCX unexpectedly contains %q", unwanted)
		}
	}

	// 3. Single Linux XLSX still retains full 120 processes
	linuxXLSX, _, err := uc.ExportReportXLSX(context.Background(), linuxReport.ID)
	if err != nil {
		t.Fatalf("ExportReportXLSX(linux) error = %v", err)
	}
	wb, err := excelize.OpenReader(bytes.NewReader(linuxXLSX))
	if err != nil {
		t.Fatal(err)
	}
	defer wb.Close()
	procRows, err := wb.GetRows("进程明细")
	if err != nil {
		t.Fatal(err)
	}
	if len(procRows) != 121 {
		t.Fatalf("XLSX 进程明细 rows = %d, want 121 (header + 120 processes)", len(procRows))
	}

	// 4. Single Windows DOCX hides inode/readonly & sanitizes record not found
	winDocx, _, err := uc.ExportReportDOCX(context.Background(), winReport.ID)
	if err != nil {
		t.Fatalf("ExportReportDOCX(win) error = %v", err)
	}
	winXML := readDocxDocumentXML(t, winDocx)
	if strings.Contains(winXML, "record not found") {
		t.Fatal("single windows DOCX leaked raw record not found")
	}
	if strings.Contains(winXML, "inode 使用率") || strings.Contains(winXML, "文件系统只读状态") {
		t.Fatal("single windows DOCX did not filter Linux-only inode/readonly checks")
	}

	// 5. ZIP archive Modified timestamps are set properly (not 1980)
	origPDF := reportpdf.HTMLToPDF
	defer func() { reportpdf.HTMLToPDF = origPDF }()
	var capturedBatchHTML, capturedSingleHTML string
	reportpdf.HTMLToPDF = func(_ context.Context, htmlContent string, opts reportpdf.PDFPageOptions) ([]byte, error) {
		if opts.Title == "主机巡检汇总报告" {
			capturedBatchHTML = htmlContent
		} else if strings.Contains(htmlContent, "twms-service-1.jar") {
			capturedSingleHTML = htmlContent
		}
		return []byte("%PDF-1.4\n"), nil
	}
	zipData, _, err := uc.ExportBatchArchive(context.Background(), 1, "pdf", true)
	if err != nil {
		t.Fatalf("ExportBatchArchive(pdf) error = %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipData), int64(len(zipData)))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range zr.File {
		if f.Modified.Year() < 2026 {
			t.Fatalf("zip entry %s has stale Modified year %d", f.Name, f.Modified.Year())
		}
	}
	if !strings.Contains(capturedBatchHTML, "数据不足与待核实明细") || !strings.Contains(capturedBatchHTML, "CentOS 7") {
		t.Fatal("batch PDF HTML missing refinements")
	}
	if !strings.Contains(capturedSingleHTML, "进程检查摘要（共 120 个") || !strings.Contains(capturedSingleHTML, "关注") || strings.Contains(capturedSingleHTML, "kworker/0:110") {
		t.Fatal("single linux PDF HTML missing process/status refinements")
	}
}

func readDocxDocumentXML(t *testing.T, data []byte) string {
	t.Helper()
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("open exported docx: %v", err)
	}
	for _, file := range reader.File {
		if file.Name != "word/document.xml" {
			continue
		}
		rc, err := file.Open()
		if err != nil {
			t.Fatalf("open document.xml: %v", err)
		}
		buf := new(bytes.Buffer)
		_, _ = buf.ReadFrom(rc)
		_ = rc.Close()
		return buf.String()
	}
	t.Fatal("exported docx missing word/document.xml")
	return ""
}
