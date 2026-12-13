package database

import (
	"testing"
	"time"
)

func TestMySQLPerformanceRatesAndBreaks(t *testing.T) {
	start := time.Date(2026, 11, 19, 8, 0, 0, 0, time.UTC)
	config := InstancePerformanceConfig{IntervalSeconds: 10, ChangedAt: start}
	sample := func(at time.Time, uptime, questions uint64) *InstancePerformanceSample {
		return &InstancePerformanceSample{
			SampledAt: at, Status: InstancePerformanceOK, Summary: &InstancePerformanceSummary{Identity: "server-a"},
			Counters: map[string]uint64{"uptime": uptime, "questions": questions, "threads_connected": 4, "slow_queries": 0},
		}
	}
	previous := sample(start, 100, 500)
	previous.Counters["bytes_received"] = 100
	previous.Counters["innodb_buffer_pool_read_requests"] = 900
	previous.Counters["innodb_buffer_pool_reads"] = 20
	deriveInstancePerformanceValues(DBTypeMySQL, previous, nil, config)
	if previous.Values.QPS != nil || previous.Values.Connections == nil || *previous.Values.Connections != 4 {
		t.Fatalf("first sample should only expose gauges: %+v", previous.Values)
	}

	current := sample(start.Add(11*time.Second), 111, 522)
	current.Counters["bytes_received"] = 1200
	current.Counters["innodb_buffer_pool_read_requests"] = 1000
	current.Counters["innodb_buffer_pool_reads"] = 30
	deriveInstancePerformanceValues(DBTypeMySQL, current, previous, config)
	values := current.Values
	if current.BreakBefore || values.QPS == nil || *values.QPS != 2 || values.WindowSeconds != 11 ||
		values.ReceivedBytesPS == nil || *values.ReceivedBytesPS != 100 ||
		values.BufferHitPercent == nil || *values.BufferHitPercent != 90 ||
		values.SlowQueriesDelta == nil || *values.SlowQueriesDelta != 0 || values.DiskTempPercent != nil {
		t.Fatalf("incorrect interval or missing counter handling: %+v", values)
	}

	for _, test := range []struct {
		name   string
		update func(*InstancePerformanceSample)
	}{
		{"instance restarted", func(next *InstancePerformanceSample) { next.Counters["uptime"] = 3 }},
		{"server switched", func(next *InstancePerformanceSample) { next.Summary.Identity = "server-b" }},
		{"counter cleared", func(next *InstancePerformanceSample) { next.Counters["questions"] = 0 }},
		{"collecting resumed after a gap", func(next *InstancePerformanceSample) { next.SampledAt = start.Add(time.Minute) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			next := sample(start.Add(22*time.Second), 122, 544)
			test.update(next)
			deriveInstancePerformanceValues(DBTypeMySQL, next, current, config)
			if !next.BreakBefore || next.Values.QPS != nil {
				t.Fatalf("a discontinuity should start a new baseline: %+v", next)
			}
			points := instancePerformanceSeries([]InstancePerformanceSample{*current, *next}, true)
			if len(points) != 3 || points[1].Values != nil {
				t.Fatalf("the chart should keep the gap even within a minute: %+v", points)
			}
		})
	}
}
