package asset

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestBatchSummaryTracksResultsAndKnownRisksWithoutScores(t *testing.T) {
	now := time.Now()
	complete := &HostInspectionReport{Status: HostInspectionStatusSuccess, HealthScore: 92, RiskLevel: HostInspectionRiskLow, DataSourceStatus: "ok", GeneratedAt: &now, CoverageJSON: `{"applicable":2,"evaluated":2,"skipped":0}`, DataFreshnessJSON: `{"confidenceLevel":"high"}`}
	complete.ID = 11
	incomplete := &HostInspectionReport{Status: HostInspectionStatusPartialFailed, HealthScore: 100, RiskLevel: HostInspectionRiskHigh, DataSourceStatus: "partial", GeneratedAt: &now, CoverageJSON: `{"applicable":2,"evaluated":1,"skipped":1}`, DataFreshnessJSON: `{"confidenceLevel":"medium"}`}
	incomplete.ID = 12
	complete.CheckResultsJSON = encodeInspectionJSON([]HostInspectionCheckResult{
		{Category: "resource", CheckKey: "cpu_usage", Status: HostInspectionCheckPassed},
		{Category: "disk", CheckKey: "disk_usage", Status: HostInspectionCheckPassed},
	})
	incomplete.CheckResultsJSON = encodeInspectionJSON([]HostInspectionCheckResult{
		{Category: "disk", CheckKey: "disk_usage", Status: HostInspectionCheckFailed, Severity: HostInspectionSeverityHigh},
		{Category: "metric", CheckKey: "disk_io_pressure", Status: HostInspectionCheckSkipped},
	})
	repo := &fakeExportInspectionRepo{
		batch:   &HostInspectionBatch{BatchNo: "coverage", TotalHosts: 3},
		reports: []*HostInspectionReport{complete, incomplete},
		items: []*HostInspectionBatchItem{
			{HostID: 1, ReportID: 11, Status: HostInspectionStatusSuccess},
			{HostID: 2, ReportID: 12, Status: HostInspectionStatusPartialFailed},
			{HostID: 3, Status: HostInspectionStatusTimeout},
		},
		findings: []*HostInspectionFinding{{ReportID: 12, HostID: 2, CheckKey: "disk_usage", Status: HostInspectionFindingStatusFailed, Severity: HostInspectionSeverityHigh, Title: "磁盘容量不足"}},
	}
	uc := &HostInspectionUseCase{repo: repo}
	summary, err := uc.BuildBatchSummary(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if summary.EvaluatedHostCount != 2 || summary.AvgHealthScore != nil || summary.ScoredHostCount != 0 {
		t.Fatalf("summary still computes scores: %+v", summary)
	}
	if summary.RiskHostCount != 1 || summary.HighCount != 1 || summary.HighestRiskLevel != HostInspectionRiskHigh {
		t.Fatalf("known risk was lost without a score: %+v", summary)
	}
	if summary.Hosts[0].HealthScore != nil || summary.Hosts[1].HealthScore != nil || summary.Hosts[2].HealthScore != nil {
		t.Fatal("incomplete/failed hosts must not display a score")
	}
	count := 0
	for _, row := range summary.DataSourceRows {
		count += row.Count
	}
	if count != 3 {
		t.Fatalf("data coverage rows double counted hosts: %d", count)
	}
	if summary.PartialHosts != 1 || summary.DataSourcePartialHosts != 1 || summary.DataSourceMissingHosts != 0 {
		t.Fatalf("partial execution and data-source states were counted incorrectly: %+v", summary)
	}
	if summary.Coverage.Applicable != 4 || summary.Coverage.Passed != 2 || summary.Coverage.Failed != 1 || summary.Coverage.Skipped != 1 {
		t.Fatalf("missing data was counted more than once: %+v", summary.Coverage)
	}

	complete.CoverageJSON = `{"applicable":2,"evaluated":1,"skipped":1}`
	complete.DataSourceStatus = "partial"
	complete.DataFreshnessJSON = `{"confidenceLevel":"medium"}`
	complete.CheckResultsJSON = encodeInspectionJSON([]HostInspectionCheckResult{
		{Category: "resource", CheckKey: "cpu_usage", Status: HostInspectionCheckPassed},
		{Category: "disk", CheckKey: "disk_usage", Status: HostInspectionCheckSkipped},
	})
	summary, err = uc.BuildBatchSummary(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if summary.AvgHealthScore != nil || summary.ScoredHostCount != 0 || strings.Contains(summary.Conclusion, "评分") || summary.HighestRiskLevel != HostInspectionRiskHigh || summary.RiskHostCount != 1 {
		t.Fatalf("unscored summary must preserve the known risk: %s", summary.Conclusion)
	}
	if summary.Coverage.Skipped != 2 || !strings.Contains(summary.Conclusion, "数据不足 2") {
		t.Fatalf("summary did not retain both incomplete report samples: %+v", summary.Coverage)
	}
}

func TestInspectionCompletenessRequiresValidEvidence(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name, status, coverage, freshness string
		want                              bool
	}{
		{"complete", "success", `{"applicable":2,"evaluated":2}`, `{"confidenceLevel":"high"}`, true},
		{"bad coverage", "success", `invalid`, `{"confidenceLevel":"high"}`, false},
		{"no applicable checks", "success", `{"applicable":0,"evaluated":0}`, `{"confidenceLevel":"high"}`, false},
		{"unknown confidence", "success", `{"applicable":2,"evaluated":2}`, `{}`, false},
		{"failed execution", "failed", `{"applicable":2,"evaluated":2}`, `{"confidenceLevel":"high"}`, false},
		{"legacy", "success", "", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report := &HostInspectionReport{Status: tc.status, CoverageJSON: tc.coverage, DataFreshnessJSON: tc.freshness, DataSourceStatus: "ok", GeneratedAt: &now}
			if got := isInspectionReportComplete(report); got != tc.want {
				t.Fatalf("scorable=%v want %v", got, tc.want)
			}
		})
	}
}
