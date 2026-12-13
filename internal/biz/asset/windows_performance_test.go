package asset

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
	"gorm.io/gorm"
)

func TestWindowsSelfReportPressurePreservesZero(t *testing.T) {
	req := &AgentReportRequest{
		agentReportPerformance: agentReportPerformance{
			WindowsPerformance: json.RawMessage(`{"processorQueue":0,"disks":[{"device":"C:","queue":0,"readLatency":{"state":2},"writeLatency":{"state":3,"value":0.00002},"busy":{"state":3}}]}`),
		},
	}
	host := &Host{Model: gorm.Model{ID: 102}, Name: "windows", IP: "192.0.2.102", OSType: OSTypeWindows}
	out := buildSiteAgentReportMetrics(host, 3, req, time.Unix(20, 0))
	labels := `host_id="102",host_name="windows",instance="192.0.2.102",os_type="windows",job="opshub_agent",opshub_gateway_id="3"`
	for _, want := range []string{
		"opshub_agent_windows_processor_queue{" + labels + "} 0 20000",
		"opshub_agent_windows_disk_read_latency_seconds_state{" + labels + `,device="C:"} 2 20000`,
		"opshub_agent_windows_disk_busy_percent{" + labels + `,device="C:"} 0 20000`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("did not find %s in %s", want, out)
		}
	}
	if strings.Contains(out, "opshub_agent_windows_disk_read_latency_seconds{") {
		t.Fatalf("an idle sample emitted a numeric read latency: %s", out)
	}
	host.AgentSiteGatewayID = 3
	if out := buildSiteAgentReportMetrics(host, 3, req, time.Unix(20, 0)); strings.Contains(out, windowsMetricPrefix) {
		t.Fatalf("a relayed Agent emitted gateway self-collection metrics: %s", out)
	}
}

func TestWindowsPressureTrendFiltersLookbackAndPreservesLatency(t *testing.T) {
	series := func(name, device string, first, second float64) prometheusMatrixSeries {
		return prometheusMatrixSeries{
			Metric: map[string]string{"__name__": windowsMetricPrefix + name, "device": device},
			Values: [][]interface{}{{int64(20), first}, {int64(80), second}},
		}
	}
	points, disks := buildWindowsPerformanceTrend([]prometheusMatrixSeries{
		series("processor_queue_available", "", 1, 0),
		series("processor_queue", "", 0, 0),
		series("disk_sample_timestamp_ms", "", 19_900, 79_900),
		series("disk_seen_timestamp_ms", "C:", 19_900, 79_900),
		series("disk_queue", "C:", 0, 1),
		series("disk_read_latency_seconds_state", "C:", 3, 2),
		series("disk_read_latency_seconds", "C:", 0.000004, 0.000004),
		series("disk_busy_percent_state", "C:", 3, 3),
		series("disk_busy_percent", "C:", 0, 11),
		series("disk_seen_timestamp_ms", "D:", 19_900, 19_900),
		series("disk_queue", "D:", 5, 5),
		series("disk_write_latency_seconds_state", "D:", 3, 3),
		series("disk_write_latency_seconds", "D:", 0.3, 0.3),
	})
	first, second := points[20], points[80]
	if first.ProcessorQueueLength == nil || *first.ProcessorQueueLength != 0 ||
		first.WindowsDiskQueue == nil || *first.WindowsDiskQueue != 5 ||
		first.WindowsReadLatencyMs == nil || math.Abs(*first.WindowsReadLatencyMs-0.004) > 1e-10 ||
		first.WindowsDiskBusy == nil || *first.WindowsDiskBusy != 0 || first.WindowsSlowDisk != "D:" {
		t.Fatalf("unexpected first point: %+v", first)
	}
	if second.ProcessorQueueLength != nil || second.WindowsDiskQueue == nil || *second.WindowsDiskQueue != 1 ||
		second.WindowsReadLatencyMs != nil || second.WindowsReadState != agentgateway.WindowsMetricNoIO ||
		second.WindowsWriteLatencyMs != nil || second.WindowsSlowDisk != "" {
		t.Fatalf("unexpected second point: %+v", second)
	}
	if len(disks) != 2 || disks[0].Device != "C:" || disks[0].ReadState != agentgateway.WindowsMetricNoIO ||
		disks[1].WriteLatencyMsMax == nil || *disks[1].WriteLatencyMsMax != 300 {
		t.Fatalf("unexpected device summaries: %+v", disks)
	}
}
