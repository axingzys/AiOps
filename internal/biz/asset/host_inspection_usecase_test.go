package asset

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestHostInspectionRiskLevelFallbackUsesHighestFinding(t *testing.T) {
	findings := []*HostInspectionFinding{
		{
			Category:    "network",
			Severity:    HostInspectionSeverityHigh,
			Status:      HostInspectionFindingStatusFailed,
			ScoreDeduct: 0,
		},
	}

	risk := inspectionRiskFromFindings(findings)
	if risk != HostInspectionRiskHigh {
		t.Fatalf("risk = %q, want %q", risk, HostInspectionRiskHigh)
	}
}

func TestNormalizeInspectionWindowAllowsExtendedWindows(t *testing.T) {
	for _, window := range []string{"7d", "15d", "30d"} {
		if got := normalizeInspectionWindow(window, true); got != window {
			t.Fatalf("batch window = %q, want %q", got, window)
		}
		if got := normalizeInspectionWindow(window, false); got != window {
			t.Fatalf("single host window = %q, want %q", got, window)
		}
	}
	if got := normalizeInspectionWindow("unknown", true); got != "1h" {
		t.Fatalf("unknown window = %q, want 1h", got)
	}
}

func TestCreateBatchInspectionRejectsExtendedWindowOverTenHosts(t *testing.T) {
	hosts := make([]*Host, 0, hostInspectionExtendedWindowMaxHosts+1)
	for i := 0; i < hostInspectionExtendedWindowMaxHosts+1; i++ {
		host := &Host{Name: "host", IP: "192.168.1.10"}
		host.ID = uint(i + 1)
		hosts = append(hosts, host)
	}

	uc := &HostInspectionUseCase{}
	_, err := uc.CreateBatchInspection(context.Background(), hosts, 0, BatchRunHostInspectionRequest{
		Mode:         HostInspectionModeQuick,
		MetricWindow: "30d",
	}, HostInspectionOperator{ID: 1, Username: "admin"})
	if err == nil || !strings.Contains(err.Error(), "最多支持 24 小时") {
		t.Fatalf("expected extended window host limit error, got %v", err)
	}
}

func TestSanitizeInspectionTextMasksSecrets(t *testing.T) {
	input := `--password=abc token: "secret-token" access_key=ak`
	got := sanitizeInspectionText(input)
	if got == input {
		t.Fatal("sanitizeInspectionText did not mask sensitive values")
	}
	for _, leaked := range []string{"abc", "secret-token", "ak"} {
		if contains(got, leaked) {
			t.Fatalf("sanitized text leaked %q: %s", leaked, got)
		}
	}
}

func TestAgentInventoryProcessAndPortDisplayFieldsDecode(t *testing.T) {
	var processInfo AgentProcessInfo
	if err := json.Unmarshal([]byte(`{"pid":1507777,"name":"java","displayName":"order-service","command":"java -jar order-service.jar"}`), &processInfo); err != nil {
		t.Fatalf("decode process info: %v", err)
	}
	if processInfo.DisplayName != "order-service" || processInfo.Command != "java -jar order-service.jar" {
		t.Fatalf("process display fields = %#v", processInfo)
	}
	if err := json.Unmarshal([]byte(`{"pid":1507777,"name":"java","readBytesRate":1024,"writeBytesRate":2048,"readOpsRate":3,"writeOpsRate":4}`), &processInfo); err != nil {
		t.Fatalf("decode process io fields: %v", err)
	}
	if processInfo.ReadBytesRate != 1024 || processInfo.WriteBytesRate != 2048 || processInfo.ReadOpsRate != 3 || processInfo.WriteOpsRate != 4 {
		t.Fatalf("process io fields = %#v", processInfo)
	}

	var portInfo AgentPortInfo
	if err := json.Unmarshal([]byte(`{"protocol":"tcp","port":8801,"processName":"java","displayName":"order-service","command":"java -jar order-service.jar","pid":1507777}`), &portInfo); err != nil {
		t.Fatalf("decode port info: %v", err)
	}
	if portInfo.DisplayName != "order-service" || portInfo.Command != "java -jar order-service.jar" {
		t.Fatalf("port display fields = %#v", portInfo)
	}
}

func TestSanitizeInspectionJSONPreservesLongValidJSON(t *testing.T) {
	ports := make([]AgentPortInfo, 0, 120)
	for i := 0; i < 120; i++ {
		ports = append(ports, AgentPortInfo{
			Protocol:    "tcp",
			Port:        10000 + i,
			ListenAddr:  "0.0.0.0",
			ProcessName: "nginx",
			PID:         2000 + i,
		})
	}

	raw := encodeInspectionJSON(map[string]any{
		"listeningPorts": ports,
		"token":          "secret-token",
		"command":        strings.Repeat("x", 1400) + " password=plain",
	})
	if len(raw) <= 1000 {
		t.Fatalf("encoded json len = %d, want > 1000", len(raw))
	}
	if !json.Valid([]byte(raw)) {
		t.Fatalf("encoded json is invalid: %s", raw)
	}
	if contains(raw, "secret-token") || contains(raw, "plain") {
		t.Fatalf("encoded json leaked sensitive value: %s", raw)
	}

	var decoded map[string]any
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		t.Fatalf("decode sanitized json: %v", err)
	}
	if decoded["token"] != "******" {
		t.Fatalf("token = %q, want masked", decoded["token"])
	}
	items, ok := decoded["listeningPorts"].([]any)
	if !ok || len(items) != len(ports) {
		t.Fatalf("listeningPorts len = %d, want %d", len(items), len(ports))
	}
}

func TestFillReportSummariesPreservesLongNetworkAndProcessJSON(t *testing.T) {
	ports := make([]AgentPortInfo, 0, 80)
	processes := make([]AgentProcessInfo, 0, 20)
	for i := 0; i < 80; i++ {
		ports = append(ports, AgentPortInfo{
			Protocol:    "tcp",
			Port:        20000 + i,
			ListenAddr:  "0.0.0.0",
			ProcessName: "svc",
			PID:         3000 + i,
		})
	}
	for i := 0; i < 20; i++ {
		processes = append(processes, AgentProcessInfo{
			PID:           4000 + i,
			Name:          "worker",
			Command:       strings.Repeat("cmd ", 80),
			CPUPercent:    float64(i),
			MemoryPercent: float64(i) / 2,
		})
	}

	uc := &HostInspectionUseCase{}
	report := &HostInspectionReport{MetricWindow: "1h"}
	host := &Host{Name: "host-1", IP: "192.168.1.10", ManagementMode: ManagementModeAgent}
	host.ID = 1
	inventory := &HostInventoryVO{
		HostID:         host.ID,
		PrivateIPs:     []string{"192.168.1.10"},
		ListeningPorts: ports,
		TopProcesses:   processes,
	}
	uc.fillReportSummaries(report, host, "default", inventory, nil, nil, &AssetHostInventory{}, false)

	if !json.Valid([]byte(report.NetworkSummaryJSON)) {
		t.Fatalf("network summary json is invalid: %s", report.NetworkSummaryJSON)
	}
	if !json.Valid([]byte(report.ProcessSummaryJSON)) {
		t.Fatalf("process summary json is invalid: %s", report.ProcessSummaryJSON)
	}

	network := decodeInspectionJSON(report.NetworkSummaryJSON)
	networkPorts := inspectionMapValueList(network, "listeningPorts")
	portItems, ok := networkPorts.([]any)
	if !ok || len(portItems) != len(ports) {
		t.Fatalf("network ports len = %d, want %d", len(portItems), len(ports))
	}
	processItems, ok := normalizeInspectionList(decodeInspectionJSON(report.ProcessSummaryJSON)).([]any)
	if !ok || len(processItems) != len(processes) {
		t.Fatalf("process items len = %d, want %d", len(processItems), len(processes))
	}
}

func TestNetworkPortFindingsUsePublicIPForSeverity(t *testing.T) {
	host := &Host{PrimaryPublicIP: "203.0.113.10"}
	inventory := &HostInventoryVO{
		ListeningPorts: []AgentPortInfo{{Port: 6379, Protocol: "tcp", ListenAddr: "0.0.0.0"}},
	}

	findings := networkPortFindings(host, inventory)
	if len(findings) != 1 {
		t.Fatalf("findings len = %d, want 1", len(findings))
	}
	if findings[0].Severity != HostInspectionSeverityCritical {
		t.Fatalf("severity = %q, want critical", findings[0].Severity)
	}

	host.PrimaryPublicIP = ""
	findings = networkPortFindings(host, inventory)
	if len(findings) != 1 {
		t.Fatalf("findings len without public ip = %d, want 1", len(findings))
	}
	if findings[0].Severity != HostInspectionSeverityWarning {
		t.Fatalf("severity without public ip = %q, want warning", findings[0].Severity)
	}
}

func TestEnrichInspectionEvidenceAddsReportFields(t *testing.T) {
	finding := newFinding(
		1,
		"network",
		"sensitive_port_exposed",
		"敏感端口对外监听",
		HostInspectionSeverityHigh,
		HostInspectionFindingStatusFailed,
		12,
		"tcp/6379 0.0.0.0",
		"仅监听必要地址",
		map[string]any{"port": 6379},
		"收敛监听地址",
		50,
	)

	raw := enrichInspectionEvidenceJSON(finding, &Host{}, nil, nil)
	var evidence map[string]any
	if err := json.Unmarshal([]byte(raw), &evidence); err != nil {
		t.Fatalf("evidence json decode failed: %v", err)
	}
	for _, key := range []string{"source", "reason", "impact", "verify"} {
		if evidence[key] == nil || evidence[key] == "" {
			t.Fatalf("evidence[%s] is empty: %#v", key, evidence)
		}
	}
	if evidence["source"] != "inventory.listening_ports_json" {
		t.Fatalf("source = %q, want inventory.listening_ports_json", evidence["source"])
	}
	if evidence["port"] == nil {
		t.Fatalf("existing evidence was not preserved: %#v", evidence)
	}
}

func TestDeriveTopIOProcessesSortsAndFiltersIOProcesses(t *testing.T) {
	items := deriveTopIOProcesses([]AgentProcessInfo{
		{PID: 1, Name: "idle", CPUPercent: 99},
		{PID: 2, Name: "writer", WriteBytesRate: 4096, WriteOpsRate: 8},
		{PID: 3, Name: "reader", ReadBytesRate: 8192, ReadOpsRate: 4},
	}, 2)

	if len(items) != 2 {
		t.Fatalf("top io len = %d, want 2", len(items))
	}
	if items[0].PID != 3 || items[1].PID != 2 {
		t.Fatalf("unexpected top io order: %#v", items)
	}
}

func TestMetricSummaryIncludesDiskPressureFields(t *testing.T) {
	busy := 86.2
	await := 0.061
	iops := 120.0
	inode := 91.5
	readonly := 1.0
	trend := &HostMetricTrendVO{
		Range: "1h",
		Points: []*HostMetricTrendPoint{{
			DiskBusyRatio:           &busy,
			DiskAwaitSeconds:        &await,
			DiskIOPS:                &iops,
			InodeUsage:              &inode,
			FilesystemReadonlyCount: &readonly,
		}},
	}

	summary := metricSummary(trend)
	for _, key := range []string{"diskBusyRatioMax", "diskAwaitSecondsMax", "diskIOPSMax", "inodeUsageMax", "filesystemReadonlyCountMax"} {
		if _, ok := summary[key].(float64); !ok {
			t.Fatalf("summary missing %s: %#v", key, summary)
		}
	}
}

func TestMetricFindingsIncludeDiskPressureAndFilesystemRisks(t *testing.T) {
	now := time.Date(2026, time.November, 19, 8, 0, 0, 0, time.UTC)
	busy := 86.2
	await := 0.061
	inode := 91.5
	readonly := 1.0
	trend := &HostMetricTrendVO{
		Range: "1h",
		Points: []*HostMetricTrendPoint{{
			Timestamp:               now.Unix(),
			DiskBusyRatio:           &busy,
			DiskAwaitSeconds:        &await,
			InodeUsage:              &inode,
			FilesystemReadonlyCount: &readonly,
		}},
	}

	snapshot := DefaultHostInspectionTemplateSnapshot()
	snapshot.Categories = []string{"metric"}
	checks, findings := evaluateHostInspectionRules(snapshot, &Host{}, &HostInventoryVO{}, trend, nil, nil, now, nil, nil, false)
	if len(findings) != 3 {
		t.Fatalf("fresh metric results = %d findings; want three", len(findings))
	}
	keys := map[string]bool{}
	for _, finding := range findings {
		keys[finding.CheckKey] = true
	}
	for _, key := range []string{"disk_io_pressure", "inode_usage", "filesystem_readonly"} {
		if !keys[key] {
			t.Fatalf("missing finding %s in %#v", key, keys)
		}
	}
	for key := range keys {
		check := inspectionRuleCheck(t, checks, key)
		if check.Status != HostInspectionCheckFailed || !check.Trustworthy || check.CollectedAt == nil || !check.CollectedAt.Equal(now) {
			t.Fatalf("fresh high metric did not establish a timestamped failure: %#v", check)
		}
	}

	for _, tc := range []struct {
		name string
		at   int64
	}{
		{"missing_timestamp", 0},
		{"stale_sample", now.Add(-time.Hour).Unix()},
		{"future_sample", now.Add(time.Minute).Unix()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			point := *trend.Points[0]
			point.Timestamp = tc.at
			invalidTrend := &HostMetricTrendVO{Range: "1h", Points: []*HostMetricTrendPoint{&point}}
			checks, findings := evaluateHostInspectionRules(snapshot, &Host{}, &HostInventoryVO{}, invalidTrend, nil, nil, now, nil, nil, false)
			if len(findings) != 0 {
				t.Fatalf("invalid sample generated %d findings", len(findings))
			}
			for key := range keys {
				check := inspectionRuleCheck(t, checks, key)
				if check.Status != HostInspectionCheckSkipped || check.Trustworthy {
					t.Fatalf("invalid sample established a verdict: %#v", check)
				}
			}
		})
	}

	t.Run("latest_normal_sample_overrides_old_peaks", func(t *testing.T) {
		point := *trend.Points[0]
		point.Timestamp = now.Add(-time.Minute).Unix()
		normal := 0.0
		latestTrend := &HostMetricTrendVO{Range: "1h", Points: []*HostMetricTrendPoint{
			&point,
			{Timestamp: now.Unix(), DiskBusyRatio: &normal, DiskAwaitSeconds: &normal, InodeUsage: &normal, FilesystemReadonlyCount: &normal},
		}}
		checks, findings := evaluateHostInspectionRules(snapshot, &Host{}, &HostInventoryVO{}, latestTrend, nil, nil, now, nil, nil, false)
		if len(findings) != 0 {
			t.Fatalf("latest normal sample generated %d findings", len(findings))
		}
		for key := range keys {
			check := inspectionRuleCheck(t, checks, key)
			if check.Status != HostInspectionCheckPassed || !check.Trustworthy {
				t.Fatalf("old peak affected the current metric verdict: %#v", check)
			}
		}
	})
}

func TestEnrichInspectionEvidenceAddsTopIOForDiskPressure(t *testing.T) {
	finding := newFinding(
		1,
		"metric",
		"metric_disk_io_pressure",
		"近窗口磁盘 IO 压力偏高",
		HostInspectionSeverityWarning,
		HostInspectionFindingStatusFailed,
		6,
		"busy 86.20% await 61.00ms",
		"busy < 80% 且 await < 50ms",
		map[string]any{"diskBusyRatioMax": 86.2},
		"查看 Top IO 进程",
		85,
	)
	inventory := &AssetHostInventory{
		TopProcessesJSON: encodeJSON([]AgentProcessInfo{
			{PID: 2, Name: "writer", DisplayName: "writer", Command: "writer --token secret", WriteBytesRate: 4096, WriteOpsRate: 8},
			{PID: 1, Name: "idle"},
		}),
	}

	raw := enrichInspectionEvidenceJSON(finding, &Host{}, inventory, nil)
	var evidence map[string]any
	if err := json.Unmarshal([]byte(raw), &evidence); err != nil {
		t.Fatalf("evidence json decode failed: %v", err)
	}
	items, ok := evidence["topIoProcesses"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("topIoProcesses = %#v, want one item", evidence["topIoProcesses"])
	}
	first, _ := items[0].(map[string]any)
	if first["pid"].(float64) != 2 {
		t.Fatalf("top io pid = %#v, want 2", first["pid"])
	}
	if strings.Contains(first["command"].(string), "secret") {
		t.Fatalf("top io command leaked secret: %#v", first["command"])
	}
}

func TestBuildDataFreshnessConfidenceForMissingSources(t *testing.T) {
	now := time.Now()
	data := buildDataFreshness(&Host{LastCollectAt: &now}, nil, nil, nil, false)

	if data["confidenceLevel"] != "low" {
		t.Fatalf("confidenceLevel = %q, want low", data["confidenceLevel"])
	}
	if data["confidenceScore"] != 55 {
		t.Fatalf("confidenceScore = %v, want 55", data["confidenceScore"])
	}
	missing, ok := data["missingSources"].([]string)
	if !ok {
		t.Fatalf("missingSources type = %T, want []string", data["missingSources"])
	}
	if !stringSliceContains(missing, "inventory") || !stringSliceContains(missing, "prometheus") {
		t.Fatalf("missingSources = %#v, want inventory and prometheus", missing)
	}
}

func contains(value, sub string) bool {
	for i := 0; i+len(sub) <= len(value); i++ {
		if value[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func stringSliceContains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
