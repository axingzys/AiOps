package asset

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/common/expfmt"
	"github.com/prometheus/common/model"
)

func TestWindowsSiteGatewaySelfIOExportsMeasuredCounters(t *testing.T) {
	var report AgentReportRequest
	err := json.Unmarshal([]byte(`{
		"disk": [{"device":"C:","mountPoint":"C:","fstype":"NTFS","total":4096}],
		"network": [{"name":"以太网","bytesRecv":800,"bytesSent":1200}],
		"diskIo": [{"device":"C:","readBytes":1024,"writeBytes":2048,"readCount":20,"writeCount":40}]
	}`), &report)
	if err != nil {
		t.Fatal(err)
	}
	host := &Host{IP: "192.168.1.9", OSType: OSTypeWindows}
	host.ID = 2
	parser := expfmt.NewTextParser(model.LegacyValidation)
	input := buildSiteAgentReportMetrics(host, 1, &report, time.Unix(1700000000, 0))
	families, err := parser.TextToMetricFamilies(strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]float64{
		"network_receive_bytes_total": 800, "network_transmit_bytes_total": 1200,
		"disk_read_bytes_total": 1024, "disk_write_bytes_total": 2048,
		"disk_reads_completed_total": 20, "disk_writes_completed_total": 40,
	} {
		metrics := families["opshub_agent_"+name].GetMetric()
		if len(metrics) != 1 || metrics[0].GetUntyped().GetValue() != want {
			t.Errorf("%s = %v, want %v", name, metrics, want)
		}
	}
	for _, name := range []string{"disk_read_time_seconds_total", "disk_write_time_seconds_total",
		"disk_io_time_seconds_total", "disk_io_weighted_time_seconds_total", "disk_io_in_flight"} {
		if _, ok := families["opshub_agent_"+name]; ok {
			t.Errorf("unexpected Windows gateway pressure series %s", name)
		}
	}
}

func TestDiskOperationCountersWithoutTimingLeaveAwaitUnset(t *testing.T) {
	reads := []prometheusMatrixSeries{metricSeries("C:", []prometheusSample{
		{Timestamp: 0, Value: 200}, {Timestamp: 60, Value: 320}, {Timestamp: 120, Value: 320},
	})}
	writes := []prometheusMatrixSeries{metricSeries("C:", []prometheusSample{
		{Timestamp: 0, Value: 350}, {Timestamp: 60, Value: 530}, {Timestamp: 120, Value: 530},
	})}
	series := buildDiskPressureTrendSeries(reads, writes, nil, nil, nil, nil, nil)
	if series.IOPS[60] != 5 || len(series.AwaitSeconds) != 0 || len(series.ReadAwaitSeconds) != 0 || len(series.WriteAwaitSeconds) != 0 {
		t.Fatalf("operation-only trend = %+v, want 5 IOPS and no await", series)
	}
	if idle, ok := series.IOPS[120]; !ok || idle != 0 {
		t.Fatalf("idle IOPS = (%v, %v), want (0, true)", idle, ok)
	}
	devices := buildDiskPressureDeviceSummary(reads, writes, nil, nil, nil, nil, nil, nil)
	if len(devices) != 1 || devices[0].IOPSMax == nil || *devices[0].IOPSMax != 5 ||
		devices[0].AwaitSecondsMax != nil || devices[0].ReadAwaitSecondsMax != nil || devices[0].WriteAwaitSecondsMax != nil {
		t.Fatalf("operation-only devices = %+v, want 5 IOPS and no await", devices)
	}
}
