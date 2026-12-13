package database

import (
	"testing"
	"time"
)

func TestArchivedPerformanceSeriesJoinsRawAndArchive(t *testing.T) {
	start := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	archived := InstancePerformanceMinute{MinuteAt: start, SuccessCount: 3, FailedCount: 2,
		Metrics: map[string]InstancePerformanceMetricSummary{"qps": {Sum: 24, Peak: 12, Count: 3}}}
	qps := 16.0
	raw := []InstancePerformanceSample{
		{SampledAt: start.Add(time.Minute), Status: InstancePerformanceOK, Values: &InstancePerformanceValues{QPS: &qps}},
		{SampledAt: start.Add(2 * time.Minute), Status: InstancePerformanceOK},
		{SampledAt: start.Add(10 * time.Minute), Status: performanceUnreachable},
	}
	points, err := instancePerformanceArchivedSeries([]InstancePerformanceMinute{archived}, raw, start, 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(points) != 3 || points[1].Aggregate != nil {
		t.Fatalf("expected a gap between the two buckets: %+v", points)
	}
	first := points[0].Aggregate
	if first.SampleCount != 7 || first.FailedCount != 2 || first.Average["qps"] != 10 || first.Peak["qps"] != 16 {
		t.Fatalf("unexpected statistics: %+v", first)
	}
	failed := points[2].Aggregate
	if failed.SampleCount != 1 || failed.FailedCount != 1 || len(failed.Average) != 0 {
		t.Fatalf("failed samples should create a gap, not a zero metric: %+v", failed)
	}
}
