package asset

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/common/expfmt"
	"github.com/prometheus/common/model"
)

func TestSiteAgentReportMetricsPreserveCountersAndSampleTime(t *testing.T) {
	var report AgentReportRequest
	raw := `{
	  "cpu": {"usage": 2.5},
	  "memory": {"total": 1024, "used": 400, "available": 624, "usage": 39.06},
	  "load": {"load1": 0},
	  "cpuSeconds": [{"mode":"iowait", "seconds":25.5}],
	  "network": [{"name":"eth0", "bytesRecv":5000, "bytesSent":123, "errorsRecv":4}],
	  "pressureIo": [{"type":"some","window":"60s","ratio":0.2}],
	  "disk": [
	    {"device":"/dev/sda1","mountPoint":"/","fstype":"ext4","total":4000,"used":1000,"inodesTotal":30,"inodesUsed":15},
	    {"device":"tmpfs","mountPoint":"/run","fstype":"tmpfs","total":700}
	  ],
	  "diskIo": [
	    {"device":"sda1","readBytes":2000,"readCount":40,"weightedIoTimeSeconds":0.5},
	    {"device":"loop0","readBytes":50000}
	  ],
	  "diskDevices": [{"device":"sda1","rotational":"false","type":"ssd"}]
	}`
	if err := json.Unmarshal([]byte(raw), &report); err != nil {
		t.Fatal(err)
	}
	host := &Host{
		Name: "site \"node\"\npath\\name", IP: "10.42.188.95", AgentPort: 19100,
		OSType: "linux", AgentSiteGatewayID: 7,
	}
	host.ID = 101
	sampledAt := time.UnixMilli(1700000000123)
	parser := expfmt.NewTextParser(model.LegacyValidation)
	families, err := parser.TextToMetricFamilies(strings.NewReader(buildSiteAgentReportMetrics(host, host.AgentSiteGatewayID, &report, sampledAt)))
	if err != nil {
		t.Fatal(err)
	}
	for name, expected := range map[string]float64{
		"up": 1, "opshub_agent_cpu_usage_percent": 2.5, "opshub_agent_load1": 0,
		"opshub_agent_cpu_seconds_total": 25.5, "opshub_agent_network_receive_bytes_total": 5000,
		"opshub_agent_network_receive_errors_total": 4, "opshub_agent_network_receive_drops_total": 0,
		"opshub_agent_disk_reads_completed_total": 40, "opshub_agent_disk_io_weighted_time_seconds_total": 0.5,
		"opshub_agent_disk_total_bytes": 4000, "opshub_agent_filesystem_files_used": 15,
		"opshub_agent_disk_device_info": 1, "opshub_agent_pressure_io_some_ratio": 0.2,
	} {
		metrics := families[name].GetMetric()
		if len(metrics) != 1 || metrics[0].GetUntyped().GetValue() != expected || metrics[0].GetTimestampMs() != sampledAt.UnixMilli() {
			t.Errorf("%s has wrong value, timestamp or device count: %v", name, metrics)
			continue
		}
		labels := make(map[string]string)
		for _, label := range metrics[0].GetLabel() {
			labels[label.GetName()] = label.GetValue()
		}
		if labels["host_name"] != host.Name || labels["host_id"] != "101" || labels["opshub_gateway_id"] != "7" || labels["job"] != "opshub_agent" {
			t.Errorf("%s has wrong labels: %v", name, labels)
		}
	}
	if families["opshub_agent_load5"] != nil {
		t.Fatal("missing load average must remain absent")
	}
}

func TestSiteAgentReportMetricsTolerateMissingAndMalformedOptionalFields(t *testing.T) {
	var report AgentReportRequest
	if err := json.Unmarshal([]byte(`{"cpu":{"usage":12},"network":"unsupported","pressureIo":null}`), &report); err != nil {
		t.Fatal(err)
	}
	host := &Host{AgentSiteGatewayID: 7}
	host.ID = 101
	rows := buildSiteAgentReportMetrics(host, host.AgentSiteGatewayID, &report, time.Unix(1700000000, 0))
	if !strings.Contains(rows, "opshub_agent_cpu_usage_percent{") || strings.Contains(rows, "_network_") ||
		strings.Contains(rows, "_disk_io_") || strings.Contains(rows, "_pressure_io_") {
		t.Fatalf("unexpected series for partial report:\n%s", rows)
	}
}

func TestSiteAgentReportMetricsRetainsMapperDMDiskIO(t *testing.T) {
	var report AgentReportRequest
	raw := `{
	  "disk": [
	    {"device":"/dev/mapper/centos-root","mountPoint":"/","fstype":"xfs","total":4000,"used":1000},
	    {"device":"/dev/sda1","mountPoint":"/boot","fstype":"xfs","total":1000,"used":200}
	  ],
	  "diskIo": [
	    {"device":"dm-0","readBytes":8000,"readCount":120,"ioTimeSeconds":1.2},
	    {"device":"sda1","readBytes":0,"readCount":0,"ioTimeSeconds":0},
	    {"device":"loop0","readBytes":9999,"readCount":50}
	  ]
	}`
	if err := json.Unmarshal([]byte(raw), &report); err != nil {
		t.Fatal(err)
	}
	host := &Host{Name: "zhuhai-94", IP: "10.42.188.94", OSType: "linux", AgentSiteGatewayID: 1}
	host.ID = 94
	rows := buildSiteAgentReportMetrics(host, 1, &report, time.Unix(1700000000, 0))
	if !strings.Contains(rows, `device="dm-0"`) || !strings.Contains(rows, `device="sda1"`) {
		t.Fatalf("expected dm-0 and sda1 disk IO metrics for LVM host:\n%s", rows)
	}
	if strings.Contains(rows, `device="loop0"`) {
		t.Fatalf("unexpected loop0 disk IO metric:\n%s", rows)
	}
}
