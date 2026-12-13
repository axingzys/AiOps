package server

import (
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
)

func TestNormalizeRetentionDays(t *testing.T) {
	if got := normalizeRetentionDays(0, &model.NginxSource{RetentionDays: 45}); got != 45 {
		t.Fatalf("expected source retention days, got %d", got)
	}
	if got := normalizeRetentionDays(0, &model.NginxSource{}); got != defaultRetentionDays {
		t.Fatalf("expected default retention days, got %d", got)
	}
	if got := normalizeRetentionDays(-1, nil); got != defaultRetentionDays {
		t.Fatalf("expected default retention days for invalid request, got %d", got)
	}
	if got := normalizeRetentionDays(maxRetentionDays+99, nil); got != maxRetentionDays {
		t.Fatalf("expected retention days to be capped, got %d", got)
	}
}

func TestBuildRetentionCleanupPlan(t *testing.T) {
	now := time.Date(2026, 5, 16, 12, 0, 0, 0, time.UTC)
	plan := buildRetentionCleanupPlan(7, 30, 0, now)

	if plan.sourceID != 7 {
		t.Fatalf("unexpected source id: %d", plan.sourceID)
	}
	if !plan.detailCutoff.Equal(now.AddDate(0, 0, -30)) {
		t.Fatalf("unexpected detail cutoff: %s", plan.detailCutoff)
	}
	if !plan.hourlyCutoff.Equal(now.AddDate(0, 0, -90)) {
		t.Fatalf("unexpected hourly cutoff: %s", plan.hourlyCutoff)
	}
	if !plan.taskCutoff.Equal(now.AddDate(0, 0, -minTaskRetentionDays)) {
		t.Fatalf("unexpected task cutoff: %s", plan.taskCutoff)
	}
	if !plan.parseFailureCutoff.Equal(plan.taskCutoff) {
		t.Fatalf("default failure retention should follow task retention: %s", plan.parseFailureCutoff)
	}
	shortSamplePlan := buildRetentionCleanupPlan(7, 30, 3, now)
	if !shortSamplePlan.parseFailureCutoff.Equal(now.AddDate(0, 0, -3)) || !shortSamplePlan.taskCutoff.Equal(plan.taskCutoff) {
		t.Fatalf("sample retention should apply independently: %+v", shortSamplePlan)
	}

	longPlan := buildRetentionCleanupPlan(7, 120, 0, now)
	if !longPlan.taskCutoff.Equal(now.AddDate(0, 0, -90)) {
		t.Fatalf("unexpected long task cutoff: %s", longPlan.taskCutoff)
	}
}

func TestRetentionCleanupResultSumRows(t *testing.T) {
	result := &retentionCleanupResult{
		LegacyAccessLogRows:   1,
		FactAccessLogRows:     2,
		LegacyHourlyRows:      3,
		AggHourlyRows:         4,
		SessionRows:           5,
		SessionRebuildJobRows: 6,
		CollectBatchRows:      7,
	}
	if got, want := result.sumRows(), int64(28); got != want {
		t.Fatalf("unexpected row sum: got %d want %d", got, want)
	}
}
