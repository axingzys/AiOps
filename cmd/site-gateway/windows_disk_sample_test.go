package main

import (
	"math"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
)

func TestWindowsDiskPressureSamples(t *testing.T) {
	now := time.Unix(1, 0)
	state := selfPerformanceState{}
	row := windowsDiskPressureCounters{
		Name: " c: ", CurrentDiskQueueLength: 2,
		AvgDisksecPerRead_Base: 100, AvgDisksecPerWrite_Base: 200,
		PercentDiskReadTime: 1_000_000, PercentDiskWriteTime: 2_000_000,
		PercentIdleTime: 700_000_000, PercentIdleTime_Base: 1_000_000_000,
	}
	first := state.sampleWindowsDisks(now, []windowsDiskPressureCounters{row, {Name: "_Total"}})
	if len(first) != 1 || first[0].Device != "C:" || first[0].Queue != 2 ||
		first[0].ReadLatency.State != agentgateway.WindowsMetricWaiting {
		t.Fatalf("first sample = %+v", first)
	}
	row.CurrentDiskQueueLength = 0
	row.AvgDisksecPerRead_Base += 20
	row.PercentDiskReadTime += 50_000
	row.PercentIdleTime += 480_000_000
	row.PercentIdleTime_Base += 600_000_000
	second := state.sampleWindowsDisks(now.Add(time.Minute), []windowsDiskPressureCounters{row})[0]
	if second.Queue != 0 || second.ReadLatency.State != agentgateway.WindowsMetricMeasured ||
		math.Abs(second.ReadLatency.Value-0.00025) > 1e-10 ||
		second.WriteLatency.State != agentgateway.WindowsMetricNoIO ||
		second.Busy.State != agentgateway.WindowsMetricMeasured || second.Busy.Value != 20 {
		t.Fatalf("second sample = %+v", second)
	}
	row.PercentIdleTime += 600_010_000
	row.PercentIdleTime_Base += 600_000_000
	idle := state.sampleWindowsDisks(now.Add(2*time.Minute), []windowsDiskPressureCounters{row})[0]
	if idle.Busy.State != agentgateway.WindowsMetricMeasured || idle.Busy.Value != 0 ||
		idle.ReadLatency.State != agentgateway.WindowsMetricNoIO {
		t.Fatalf("idle sample = %+v", idle)
	}
	gap := state.sampleWindowsDisks(now.Add(6*time.Minute), []windowsDiskPressureCounters{row})[0]
	if gap.Busy.State != agentgateway.WindowsMetricWaiting || gap.ReadLatency.State != agentgateway.WindowsMetricWaiting {
		t.Fatalf("sample after gap = %+v", gap)
	}
}
