package asset

import (
	"context"
	"testing"
	"time"
)

func (r *fakeExportInspectionRepo) ListTasks(context.Context, HostInspectionTaskQuery) ([]*HostInspectionTaskVO, int64, error) {
	return nil, 0, r.err
}

func (r *fakeExportInspectionRepo) SummarizeTasks(context.Context, HostInspectionTaskQuery) (HostInspectionTaskSummary, error) {
	return HostInspectionTaskSummary{}, r.err
}

func (r *fakeScheduleInspectionRepo) ListTasks(context.Context, HostInspectionTaskQuery) ([]*HostInspectionTaskVO, int64, error) {
	return nil, 0, nil
}

func (r *fakeScheduleInspectionRepo) SummarizeTasks(context.Context, HostInspectionTaskQuery) (HostInspectionTaskSummary, error) {
	return HostInspectionTaskSummary{}, nil
}

func TestHostInspectionTaskCountsSeparateExecutionAndAssessment(t *testing.T) {
	now := time.Now()
	tests := []struct {
		name      string
		report    HostInspectionReport
		completed int
		failed    int
		risk      int
		unknown   int
	}{
		{name: "pending is unassessed", report: HostInspectionReport{Status: HostInspectionStatusPending}},
		{name: "failed is not a healthy report", report: HostInspectionReport{Status: HostInspectionStatusFailed, WarningCount: 1}, completed: 1, failed: 1},
		{name: "canceled is terminal", report: HostInspectionReport{Status: HostInspectionStatusCanceled}, completed: 1, failed: 1},
		{name: "healthy with complete data", report: HostInspectionReport{Status: HostInspectionStatusSuccess, GeneratedAt: &now, DataSourceStatus: "ok", DataFreshnessJSON: `{"confidenceLevel":"high"}`}, completed: 1},
		{name: "available but stale data", report: HostInspectionReport{Status: HostInspectionStatusSuccess, GeneratedAt: &now, DataSourceStatus: "ok", DataFreshnessJSON: `{"confidenceLevel":"medium"}`}, completed: 1, unknown: 1},
		{name: "available data without confidence", report: HostInspectionReport{Status: HostInspectionStatusSuccess, GeneratedAt: &now, DataSourceStatus: "ok"}, completed: 1, unknown: 1},
		{name: "invalid historical confidence JSON", report: HostInspectionReport{Status: HostInspectionStatusSuccess, GeneratedAt: &now, DataSourceStatus: "ok", DataFreshnessJSON: "invalid"}, completed: 1, unknown: 1},
		{name: "partial execution is incomplete", report: HostInspectionReport{Status: HostInspectionStatusPartialFailed, GeneratedAt: &now, DataSourceStatus: "ok", DataFreshnessJSON: `{"confidenceLevel":"high"}`}, completed: 1, unknown: 1},
		{name: "risk and missing data overlap", report: HostInspectionReport{Status: HostInspectionStatusPartialFailed, GeneratedAt: &now, DataSourceStatus: "partial", WarningCount: 1}, completed: 1, risk: 1, unknown: 1},
		{name: "legacy data status is unknown", report: HostInspectionReport{Status: HostInspectionStatusSuccess, GeneratedAt: &now}, completed: 1, unknown: 1},
		{name: "no generated report is unassessed", report: HostInspectionReport{Status: HostInspectionStatusSuccess, WarningCount: 1}, completed: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := HostInspectionReportTask(&tt.report)
			if got.CompletedHosts != tt.completed || got.FailedHosts != tt.failed || got.RiskHosts != tt.risk || got.UnknownHosts != tt.unknown {
				t.Fatalf("counts = completed:%d failed:%d risk:%d unknown:%d", got.CompletedHosts, got.FailedHosts, got.RiskHosts, got.UnknownHosts)
			}
		})
	}
}

func TestNormalizeHostInspectionTaskQueryBoundsAndValidation(t *testing.T) {
	query, err := NormalizeHostInspectionTaskQuery(HostInspectionTaskQuery{Page: -1, PageSize: 1000, Result: " risk "})
	if err != nil || query.Page != 1 || query.PageSize != 100 || query.Result != HostInspectionTaskResultRisk {
		t.Fatalf("normalized query = %#v, error = %v", query, err)
	}
	for _, result := range []string{"", "active", "risk", "insufficient", "failed", "clean"} {
		if _, err := NormalizeHostInspectionTaskQuery(HostInspectionTaskQuery{Result: result}); err != nil {
			t.Fatalf("expected valid result %q to pass: %v", result, err)
		}
	}
	for _, query := range []HostInspectionTaskQuery{{Kind: "anything"}, {TriggerType: "anything"}, {Status: "anything"}, {Result: "anything"}} {
		if _, err := NormalizeHostInspectionTaskQuery(query); err == nil {
			t.Fatalf("expected invalid query to fail: %#v", query)
		}
	}
}
