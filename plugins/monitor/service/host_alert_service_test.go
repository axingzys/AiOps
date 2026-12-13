package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
)

func TestApplyHostAlertEvaluationRequiresFourOfFiveSamples(t *testing.T) {
	cfg := hostAlertRuleConfig{
		TriggerCount:     4,
		TriggerTotal:     5,
		RecoverThreshold: 70,
		RecoverCount:     3,
		RepeatInterval:   10 * time.Minute,
	}
	incident := &model.AlertIncident{
		Status:          model.AlertIncidentStatusNormal,
		LabelsJSON:      "{}",
		AnnotationsJSON: "{}",
	}
	now := time.Date(2026, 5, 31, 10, 0, 0, 0, time.UTC)

	for i, alerting := range []bool{true, true, true, false} {
		action := applyHostAlertEvaluation(incident, cfg, hostAlertEvaluation{
			Alerting:         alerting,
			Recovering:       false,
			CurrentValue:     90,
			Threshold:        80,
			RecoverThreshold: 70,
		}, now.Add(time.Duration(i)*time.Minute))
		if action != hostAlertActionNone {
			t.Fatalf("sample %d action = %q, want none", i+1, action)
		}
		if incident.Status != model.AlertIncidentStatusNormal {
			t.Fatalf("sample %d status = %q, want normal", i+1, incident.Status)
		}
	}

	action := applyHostAlertEvaluation(incident, cfg, hostAlertEvaluation{
		Alerting:         true,
		Recovering:       false,
		CurrentValue:     91,
		Threshold:        80,
		RecoverThreshold: 70,
	}, now.Add(4*time.Minute))
	if action != hostAlertActionTrigger {
		t.Fatalf("action = %q, want trigger", action)
	}
	if incident.Status != model.AlertIncidentStatusFiring {
		t.Fatalf("status = %q, want firing", incident.Status)
	}
	if incident.StartsAt == nil {
		t.Fatal("startsAt is nil after trigger")
	}
	if incident.ConsecutiveTriggerCount != 4 {
		t.Fatalf("trigger count = %d, want 4", incident.ConsecutiveTriggerCount)
	}
}

func TestApplyHostAlertEvaluationRecoversAfterConsecutiveSamples(t *testing.T) {
	cfg := hostAlertRuleConfig{
		TriggerCount:     4,
		TriggerTotal:     5,
		RecoverThreshold: 70,
		RecoverCount:     3,
		RepeatInterval:   10 * time.Minute,
	}
	now := time.Date(2026, 5, 31, 10, 0, 0, 0, time.UTC)
	incident := &model.AlertIncident{
		Status:          model.AlertIncidentStatusFiring,
		LabelsJSON:      "{}",
		AnnotationsJSON: "{}",
		LastNotifiedAt:  &now,
	}

	for i := 0; i < 2; i++ {
		action := applyHostAlertEvaluation(incident, cfg, hostAlertEvaluation{
			Alerting:         false,
			Recovering:       true,
			CurrentValue:     60,
			Threshold:        80,
			RecoverThreshold: 70,
		}, now.Add(time.Duration(i+1)*time.Minute))
		if action != hostAlertActionNone {
			t.Fatalf("recover sample %d action = %q, want none", i+1, action)
		}
		if incident.Status != model.AlertIncidentStatusFiring {
			t.Fatalf("recover sample %d status = %q, want firing", i+1, incident.Status)
		}
	}

	action := applyHostAlertEvaluation(incident, cfg, hostAlertEvaluation{
		Alerting:         false,
		Recovering:       true,
		CurrentValue:     59,
		Threshold:        80,
		RecoverThreshold: 70,
	}, now.Add(3*time.Minute))
	if action != hostAlertActionRecover {
		t.Fatalf("action = %q, want recover", action)
	}
	if incident.Status != model.AlertIncidentStatusResolved {
		t.Fatalf("status = %q, want resolved", incident.Status)
	}
	if incident.ResolvedAt == nil || incident.EndsAt == nil {
		t.Fatal("resolvedAt or endsAt is nil after recovery")
	}
}

func TestApplyHostAlertEvaluationRepeatsAfterInterval(t *testing.T) {
	cfg := hostAlertRuleConfig{
		TriggerCount:     1,
		TriggerTotal:     1,
		RecoverThreshold: 70,
		RecoverCount:     1,
		RepeatInterval:   10 * time.Minute,
	}
	lastNotifiedAt := time.Date(2026, 5, 31, 10, 0, 0, 0, time.UTC)
	incident := &model.AlertIncident{
		Status:          model.AlertIncidentStatusFiring,
		LabelsJSON:      "{}",
		AnnotationsJSON: "{}",
		LastNotifiedAt:  &lastNotifiedAt,
	}

	action := applyHostAlertEvaluation(incident, cfg, hostAlertEvaluation{
		Alerting:         true,
		Recovering:       false,
		CurrentValue:     92,
		Threshold:        80,
		RecoverThreshold: 70,
	}, lastNotifiedAt.Add(11*time.Minute))
	if action != hostAlertActionRepeat {
		t.Fatalf("action = %q, want repeat", action)
	}
}

func TestShouldResolveSiblingHostAlertIncidentsForRecoveredPrometheusDimension(t *testing.T) {
	cfg := hostAlertRuleConfig{
		Datasource:       "prometheus",
		DimensionKey:     "mount_point",
		DimensionValue:   "",
		RecoverThreshold: 1,
	}
	evaluation := hostAlertEvaluation{
		Recovering:       true,
		DimensionKey:     "mount_point",
		DimensionValue:   "/",
		CurrentValue:     0,
		RecoverThreshold: 1,
	}
	if !shouldResolveSiblingHostAlertIncidents(cfg, evaluation) {
		t.Fatal("expected recovered worst Prometheus dimension to resolve stale sibling incidents")
	}

	cfg.DimensionValue = "/"
	if shouldResolveSiblingHostAlertIncidents(cfg, evaluation) {
		t.Fatal("fixed dimension rules should not resolve sibling incidents")
	}
}

func TestEffectiveHostAlertRuleConfigDefaultsCPU(t *testing.T) {
	rule := &model.HostAlertRule{
		Metric:        hostAlertMetricCPUUsage,
		Threshold:     80,
		TriggerCount:  1,
		TriggerTotal:  1,
		AlertInterval: 600,
	}

	cfg := effectiveHostAlertRuleConfig(rule)
	if cfg.TriggerCount != 4 || cfg.TriggerTotal != 5 {
		t.Fatalf("trigger config = %d/%d, want 4/5", cfg.TriggerCount, cfg.TriggerTotal)
	}
	if cfg.RecoverThreshold != 70 {
		t.Fatalf("recover threshold = %.2f, want 70", cfg.RecoverThreshold)
	}
	if cfg.RepeatInterval != 10*time.Minute {
		t.Fatalf("repeat interval = %s, want 10m", cfg.RepeatInterval)
	}
}

func TestHostAlertRuleHostIDsFallbackAndDedupe(t *testing.T) {
	legacyHostID := uint(9)
	rule := &model.HostAlertRule{HostID: &legacyHostID}
	encodeHostAlertRuleRuntimeFields(rule)
	if len(rule.HostIDs) != 1 || rule.HostIDs[0] != legacyHostID {
		t.Fatalf("host ids = %#v, want [%d]", rule.HostIDs, legacyHostID)
	}
	if rule.HostIDsJSON != "[9]" {
		t.Fatalf("host ids json = %q, want [9]", rule.HostIDsJSON)
	}

	rule = &model.HostAlertRule{HostIDsJSON: `[3,0,3,5]`}
	decodeHostAlertRuleRuntimeFields(rule)
	if len(rule.HostIDs) != 2 || rule.HostIDs[0] != 3 || rule.HostIDs[1] != 5 {
		t.Fatalf("decoded host ids = %#v, want [3 5]", rule.HostIDs)
	}
	if rule.HostID == nil || *rule.HostID != 3 {
		t.Fatalf("legacy host id = %#v, want 3", rule.HostID)
	}
}

func TestBuildHostAlertPromQLUsesWindowAndDimension(t *testing.T) {
	host := &assetbiz.Host{CPUCores: 4}
	host.ID = 7
	cfg := hostAlertRuleConfig{
		WindowSeconds: 300,
		Aggregation:   "avg",
		Datasource:    "prometheus",
	}

	cpuExpr, _, ok := buildHostAlertPromQL(host, &model.HostAlertRule{Metric: hostAlertMetricCPUUsage}, cfg)
	if !ok {
		t.Fatal("cpu promql not built")
	}
	if !strings.Contains(cpuExpr, `avg_over_time(opshub_agent_cpu_usage_percent{host_id="7"}[5m])`) {
		t.Fatalf("cpu promql = %s", cpuExpr)
	}

	diskCfg := cfg
	diskCfg.DimensionKey = "mount_point"
	diskCfg.DimensionValue = "/var"
	diskExpr, _, ok := buildHostAlertPromQL(host, &model.HostAlertRule{Metric: hostAlertMetricDiskUsage}, diskCfg)
	if !ok {
		t.Fatal("disk promql not built")
	}
	if !strings.Contains(diskExpr, `mount_point="/var"`) {
		t.Fatalf("disk promql = %s", diskExpr)
	}
}

func TestBuildHostAlertPromQLDiskIOMetrics(t *testing.T) {
	host := &assetbiz.Host{CPUCores: 4}
	host.ID = 7
	cfg := hostAlertRuleConfig{
		WindowSeconds:  300,
		Aggregation:    "avg",
		Datasource:     "prometheus",
		DimensionKey:   "device",
		DimensionValue: "sda",
	}

	awaitExpr, _, ok := buildHostAlertPromQL(host, &model.HostAlertRule{Metric: hostAlertMetricDiskIOAwait}, cfg)
	if !ok {
		t.Fatal("disk io await promql not built")
	}
	for _, want := range []string{
		`opshub_agent_disk_read_time_seconds_total{host_id="7",device="sda"}`,
		`opshub_agent_disk_reads_completed_total{host_id="7",device="sda"}`,
		`by (device)`,
	} {
		if !strings.Contains(awaitExpr, want) {
			t.Fatalf("disk io await promql = %s, want fragment %s", awaitExpr, want)
		}
	}

	pressureExpr, _, ok := buildHostAlertPromQL(host, &model.HostAlertRule{Metric: hostAlertMetricDiskIOPressure, Threshold: 80}, cfg)
	if !ok {
		t.Fatal("disk io pressure promql not built")
	}
	for _, want := range []string{
		`opshub_agent_disk_io_time_seconds_total{host_id="7",device="sda"}`,
		`and on(device)`,
		`> 0.05`,
	} {
		if !strings.Contains(pressureExpr, want) {
			t.Fatalf("disk io pressure promql = %s, want fragment %s", pressureExpr, want)
		}
	}

	iowaitExpr, _, ok := buildHostAlertPromQL(host, &model.HostAlertRule{Metric: hostAlertMetricCPUIOWait}, cfg)
	if !ok {
		t.Fatal("cpu iowait promql not built")
	}
	if !strings.Contains(iowaitExpr, `mode="iowait"`) || !strings.Contains(iowaitExpr, `* 100`) {
		t.Fatalf("cpu iowait promql = %s", iowaitExpr)
	}
}

func TestBuildHostAlertPromQLDiskIOPressureUsesConfiguredAwaitThreshold(t *testing.T) {
	host := &assetbiz.Host{}
	host.ID = 7
	cfg := hostAlertRuleConfig{
		WindowSeconds: 300,
		Datasource:    "prometheus",
	}
	rule := &model.HostAlertRule{
		Metric:    hostAlertMetricDiskIOPressure,
		Threshold: 80,
		WatchConfig: &model.HostAlertWatchConfig{
			AwaitThresholdSeconds: 0.02,
		},
	}

	expr, _, ok := buildHostAlertPromQL(host, rule, cfg)
	if !ok {
		t.Fatal("disk io pressure promql not built")
	}
	if !strings.Contains(expr, `> 0.02`) {
		t.Fatalf("disk io pressure promql = %s, want configured await threshold", expr)
	}
	if strings.Contains(expr, `> 0.05`) {
		t.Fatalf("disk io pressure promql = %s, should not use default await threshold", expr)
	}
}

func TestBuildHostAlertPromQLFilesystemMetrics(t *testing.T) {
	host := &assetbiz.Host{}
	host.ID = 7
	cfg := hostAlertRuleConfig{WindowSeconds: 300, Datasource: "prometheus", DimensionKey: "mount_point"}

	inodeExpr, _, ok := buildHostAlertPromQL(host, &model.HostAlertRule{Metric: hostAlertMetricInodeUsage}, cfg)
	if !ok {
		t.Fatal("inode usage promql not built")
	}
	if !strings.Contains(inodeExpr, `opshub_agent_filesystem_files_used`) || !strings.Contains(inodeExpr, `opshub_agent_filesystem_files_total`) {
		t.Fatalf("inode usage promql = %s", inodeExpr)
	}

	readonlyExpr, _, ok := buildHostAlertPromQL(host, &model.HostAlertRule{Metric: hostAlertMetricFilesystemReadonly}, cfg)
	if !ok {
		t.Fatal("filesystem readonly promql not built")
	}
	if !strings.Contains(readonlyExpr, `opshub_agent_filesystem_readonly`) || !strings.Contains(readonlyExpr, `max_over_time`) {
		t.Fatalf("readonly promql = %s", readonlyExpr)
	}
}

func TestBuildHostAlertPromQLP2P3Metrics(t *testing.T) {
	host := &assetbiz.Host{}
	host.ID = 7
	cfg := hostAlertRuleConfig{WindowSeconds: 300, Datasource: "prometheus", DimensionKey: "device", DimensionValue: "nvme0n1"}

	smartExpr, _, ok := buildHostAlertPromQL(host, &model.HostAlertRule{Metric: hostAlertMetricSmartHealth}, cfg)
	if !ok {
		t.Fatal("smart health promql not built")
	}
	if !strings.Contains(smartExpr, `opshub_agent_disk_health{host_id="7",device="nvme0n1"}`) || !strings.Contains(smartExpr, `min_over_time`) {
		t.Fatalf("smart promql = %s", smartExpr)
	}

	tempExpr, _, ok := buildHostAlertPromQL(host, &model.HostAlertRule{Metric: hostAlertMetricDiskTemperature}, cfg)
	if !ok {
		t.Fatal("disk temperature promql not built")
	}
	if !strings.Contains(tempExpr, `opshub_agent_disk_temperature_celsius`) || !strings.Contains(tempExpr, `max_over_time`) {
		t.Fatalf("temperature promql = %s", tempExpr)
	}

	netCfg := hostAlertRuleConfig{WindowSeconds: 300, Datasource: "prometheus", DimensionKey: "interface", DimensionValue: "eth0"}
	netExpr, _, ok := buildHostAlertPromQL(host, &model.HostAlertRule{Metric: hostAlertMetricNetworkErrorsRate}, netCfg)
	if !ok {
		t.Fatal("network errors promql not built")
	}
	for _, want := range []string{`opshub_agent_network_receive_errors_total{host_id="7",interface="eth0"}`, `opshub_agent_network_transmit_errors_total`, `sum by (interface)`} {
		if !strings.Contains(netExpr, want) {
			t.Fatalf("network promql = %s, want fragment %s", netExpr, want)
		}
	}

	jvmCfg := hostAlertRuleConfig{WindowSeconds: 300, Datasource: "prometheus", DimensionKey: "watch_id", DimensionValue: "jvm_http"}
	gcExpr, _, ok := buildHostAlertPromQL(host, &model.HostAlertRule{Metric: hostAlertMetricJVMGCTimeRate}, jvmCfg)
	if !ok {
		t.Fatal("jvm gc time promql not built")
	}
	if !strings.Contains(gcExpr, `opshub_agent_jvm_gc_collection_time_seconds_total{host_id="7",watch_id="jvm_http"}`) || !strings.Contains(gcExpr, `rate(`) {
		t.Fatalf("jvm gc promql = %s", gcExpr)
	}
}

func TestLowerBadHostAlertMetrics(t *testing.T) {
	if !hostAlertMetricIsAlerting(hostAlertMetricMemoryAvailable, 10, 15) {
		t.Fatal("memory available below threshold should alert")
	}
	if !hostAlertMetricIsRecovering(hostAlertMetricMemoryAvailable, 20, 20) {
		t.Fatal("memory available at recover threshold should recover")
	}
	if !hostAlertMetricIsAlerting(hostAlertMetricPromTargetDown, 0, 0.99) {
		t.Fatal("prometheus target availability below threshold should alert")
	}
	if !hostAlertMetricIsRecovering(hostAlertMetricPromTargetDown, 1, 0.99) {
		t.Fatal("prometheus target availability restored should recover")
	}
	if !hostAlertMetricIsAlerting(hostAlertMetricHTTPHealth, 0, 1) {
		t.Fatal("http health below threshold should alert")
	}
	if !hostAlertMetricIsAlerting(hostAlertMetricSmartHealth, 0, 1) {
		t.Fatal("smart health below threshold should alert")
	}
}

func TestEffectiveHostAlertRuleConfigDefaultsPrometheusDiskDimension(t *testing.T) {
	rule := &model.HostAlertRule{
		Metric:     hostAlertMetricDiskUsage,
		Threshold:  85,
		Datasource: "prometheus",
	}

	cfg := effectiveHostAlertRuleConfig(rule)
	if cfg.DimensionKey != "mount_point" {
		t.Fatalf("dimension key = %q, want mount_point", cfg.DimensionKey)
	}
}

func TestEffectiveHostAlertRuleConfigDefaultsDiskIODimensions(t *testing.T) {
	for _, metric := range []string{hostAlertMetricDiskIOAwait, hostAlertMetricDiskIOPressure} {
		rule := &model.HostAlertRule{Metric: metric, Threshold: 80, Datasource: "prometheus"}
		cfg := effectiveHostAlertRuleConfig(rule)
		if cfg.DimensionKey != "device" {
			t.Fatalf("%s dimension key = %q, want device", metric, cfg.DimensionKey)
		}
	}

	for _, metric := range []string{hostAlertMetricInodeUsage, hostAlertMetricFilesystemReadonly} {
		rule := &model.HostAlertRule{Metric: metric, Threshold: 80, Datasource: "prometheus"}
		cfg := effectiveHostAlertRuleConfig(rule)
		if cfg.DimensionKey != "mount_point" {
			t.Fatalf("%s dimension key = %q, want mount_point", metric, cfg.DimensionKey)
		}
	}
}

func TestHostAlertRuleTemplatesIncludeDiskIOButNoIOPS(t *testing.T) {
	service := &HostAlertService{agentReportInterval: 60 * time.Second}
	templates, err := service.ListRuleTemplates(context.Background())
	if err != nil {
		t.Fatalf("ListRuleTemplates() error = %v", err)
	}

	metrics := make(map[string]struct{}, len(templates))
	for _, item := range templates {
		metrics[item.Metric] = struct{}{}
		if strings.Contains(item.Key, "iops") || strings.Contains(item.Metric, "iops") {
			t.Fatalf("IOPS should not be a default template: %#v", item)
		}
	}
	for _, metric := range []string{
		hostAlertMetricDiskIOAwait,
		hostAlertMetricDiskIOPressure,
		hostAlertMetricInodeUsage,
		hostAlertMetricFilesystemReadonly,
		hostAlertMetricCPUIOWait,
		hostAlertMetricNetworkErrorsRate,
		hostAlertMetricNetworkDropsRate,
		hostAlertMetricProcessRestarted,
		hostAlertMetricHTTPHealth,
		hostAlertMetricSmartHealth,
		hostAlertMetricDiskTemperature,
		hostAlertMetricJVMHeapUsage,
		hostAlertMetricJVMThreadCount,
		hostAlertMetricJVMGCTimeRate,
	} {
		if _, ok := metrics[metric]; !ok {
			t.Fatalf("missing template metric %s", metric)
		}
	}
}

func TestDefaultHostAlertWatchIDMatchesAgentSanitizing(t *testing.T) {
	httpID := defaultHostAlertWatchID(&model.HostAlertWatchConfig{Type: "http", Path: "/actuator/health", Port: 8080})
	if httpID != "http__actuator_health" {
		t.Fatalf("http watch id = %q, want http__actuator_health", httpID)
	}
	jvmID := defaultHostAlertWatchID(&model.HostAlertWatchConfig{Type: "jvm_http", Path: "/metrics", Port: 9404})
	if jvmID != "jvm__metrics" {
		t.Fatalf("jvm watch id = %q, want jvm__metrics", jvmID)
	}
}

func TestBuildAgentWatchConfigsFromRulesFiltersHostScopeAndNormalizes(t *testing.T) {
	hostID := uint(5)
	otherHostID := uint(7)
	rules := []model.HostAlertRule{
		{
			Metric:  hostAlertMetricHTTPHealth,
			Enabled: true,
			HostIDs: []uint{hostID},
			WatchConfig: &model.HostAlertWatchConfig{
				WatchID:        "api_health",
				Type:           "http",
				Address:        "127.0.0.1",
				Port:           8080,
				Path:           "/health",
				ExpectedStatus: 200,
			},
		},
		{
			Metric:  hostAlertMetricJVMGCTimeRate,
			Enabled: true,
			HostID:  &hostID,
			WatchConfig: &model.HostAlertWatchConfig{
				WatchID: "jvm_metrics",
				Type:    "jvm_http",
				Address: "127.0.0.1",
				Port:    9404,
				Path:    "/actuator/prometheus",
			},
		},
		{
			Metric:  hostAlertMetricProcessRestarted,
			Enabled: true,
			HostID:  &otherHostID,
			WatchConfig: &model.HostAlertWatchConfig{
				WatchID:   "other_process",
				Type:      "process",
				NameRegex: "java",
			},
		},
		{
			Metric:  hostAlertMetricHTTPHealth,
			Enabled: false,
			HostIDs: []uint{hostID},
			WatchConfig: &model.HostAlertWatchConfig{
				WatchID: "disabled",
				Type:    "http",
				Port:    8081,
			},
		},
	}

	watches := buildAgentWatchConfigsFromRules(rules, hostID)
	if len(watches) != 2 {
		t.Fatalf("watch len = %d, want 2: %#v", len(watches), watches)
	}
	if watches[0].WatchID != "api_health" || watches[0].Type != "http" || watches[0].Method != "GET" || watches[0].TimeoutSeconds != 3 {
		t.Fatalf("unexpected http watch: %#v", watches[0])
	}
	if watches[1].WatchID != "jvm_metrics" || watches[1].Type != "jvm_http" || watches[1].Path != "/actuator/prometheus" {
		t.Fatalf("unexpected jvm watch: %#v", watches[1])
	}
}

func TestApplyHostAlertIncidentEvidenceAddsTopIOForDiskAlerts(t *testing.T) {
	incident := &model.AlertIncident{AnnotationsJSON: "{}"}
	rule := &model.HostAlertRule{Metric: hostAlertMetricDiskIOPressure, Threshold: 80}
	evaluation := hostAlertEvaluation{
		CurrentValue:   86.2,
		Threshold:      80,
		DimensionKey:   "device",
		DimensionValue: "sda",
	}
	inventory := &assetbiz.AssetHostInventory{
		TopProcessesJSON: mustHostAlertTestJSON(t, []assetbiz.AgentProcessInfo{
			{PID: 200, Name: "writer", DisplayName: "writer", Command: "writer --token secret", WriteBytesRate: 4096, WriteOpsRate: 8},
			{PID: 100, Name: "idle"},
		}),
	}

	applyHostAlertIncidentEvidence(incident, rule, evaluation, inventory)

	var annotations map[string]any
	if err := json.Unmarshal([]byte(incident.AnnotationsJSON), &annotations); err != nil {
		t.Fatalf("decode annotations: %v", err)
	}
	evidence, ok := annotations["evidence"].(map[string]any)
	if !ok {
		t.Fatalf("missing evidence in annotations: %#v", annotations)
	}
	if evidence["dimensionValue"] != "sda" {
		t.Fatalf("dimension value = %#v, want sda", evidence["dimensionValue"])
	}
	items, ok := evidence["topIoProcesses"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("topIoProcesses = %#v, want one item", evidence["topIoProcesses"])
	}
	first, _ := items[0].(map[string]any)
	if first["pid"].(float64) != 200 {
		t.Fatalf("top io pid = %#v, want 200", first["pid"])
	}
	if strings.Contains(first["command"].(string), "secret") {
		t.Fatalf("top io command leaked secret: %#v", first["command"])
	}
}

func TestApplyHostAlertIncidentEvidenceAddsDiskIOPressureDetails(t *testing.T) {
	incident := &model.AlertIncident{AnnotationsJSON: "{}"}
	rule := &model.HostAlertRule{Metric: hostAlertMetricDiskIOPressure, Threshold: 80}
	evaluation := hostAlertEvaluation{
		CurrentValue:   86.2,
		Threshold:      80,
		DimensionKey:   "device",
		DimensionValue: "sda",
		ExtraEvidence: map[string]any{
			"diskIOPressure": map[string]any{
				"busyRatio":    86.2,
				"awaitSeconds": 0.023,
				"queueDepth":   1.7,
				"deviceType":   "ssd",
			},
		},
	}

	applyHostAlertIncidentEvidence(incident, rule, evaluation, nil)

	var annotations map[string]any
	if err := json.Unmarshal([]byte(incident.AnnotationsJSON), &annotations); err != nil {
		t.Fatalf("decode annotations: %v", err)
	}
	evidence, ok := annotations["evidence"].(map[string]any)
	if !ok {
		t.Fatalf("missing evidence in annotations: %#v", annotations)
	}
	diskEvidence, ok := evidence["diskIOPressure"].(map[string]any)
	if !ok {
		t.Fatalf("missing diskIOPressure evidence: %#v", evidence)
	}
	if diskEvidence["busyRatio"].(float64) != 86.2 {
		t.Fatalf("busy ratio = %#v, want 86.2", diskEvidence["busyRatio"])
	}
	if diskEvidence["awaitSeconds"].(float64) != 0.023 {
		t.Fatalf("await = %#v, want 0.023", diskEvidence["awaitSeconds"])
	}
	if diskEvidence["queueDepth"].(float64) != 1.7 {
		t.Fatalf("queue = %#v, want 1.7", diskEvidence["queueDepth"])
	}
	if diskEvidence["deviceType"].(string) != "ssd" {
		t.Fatalf("device type = %#v, want ssd", diskEvidence["deviceType"])
	}
}

func mustHostAlertTestJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal json: %v", err)
	}
	return string(data)
}

func TestBuildHostAlertFingerprintIncludesDimension(t *testing.T) {
	rule := &model.HostAlertRule{ID: 2, Metric: hostAlertMetricDiskUsage}
	host := &assetbiz.Host{}
	host.ID = 7
	root := buildHostAlertFingerprint(rule, host, "mount_point", "/")
	varPath := buildHostAlertFingerprint(rule, host, "mount_point", "/var")
	if root == varPath {
		t.Fatal("fingerprint should include dimension value")
	}
}

func TestEvaluateHostAlertProcessWatchSnapshot(t *testing.T) {
	watch := &model.HostAlertWatchConfig{
		WatchID:   "nginx",
		Type:      "process",
		NameRegex: "nginx",
		MinCount:  2,
	}
	result := evaluateHostAlertProcessWatchSnapshot([]assetbiz.AgentProcessInfo{
		{Name: "nginx", Command: "nginx: master", CPUPercent: 12, MemoryPercent: 1.5},
		{Name: "nginx", Command: "nginx: worker", CPUPercent: 30, MemoryPercent: 3.2},
		{Name: "mysql", Command: "mysqld", CPUPercent: 80, MemoryPercent: 10},
	}, watch)
	if !result.Matched {
		t.Fatal("process watch should match two nginx processes")
	}
	if result.Count != 2 {
		t.Fatalf("count = %d, want 2", result.Count)
	}
	if result.CPUPercent != 30 {
		t.Fatalf("cpu = %.2f, want 30", result.CPUPercent)
	}
}

func TestEvaluateHostAlertPortWatchSnapshot(t *testing.T) {
	ports := []assetbiz.AgentPortInfo{
		{Protocol: "tcp", Port: 80, ListenAddr: "0.0.0.0"},
		{Protocol: "tcp", Port: 80, ListenAddr: "::"},
		{Protocol: "tcp", Port: 53, ListenAddr: "127.0.0.54"},
		{Protocol: "udp", Port: 53, ListenAddr: "127.0.0.1"},
	}

	tests := []struct {
		name        string
		watch       *model.HostAlertWatchConfig
		wantMatched bool
		wantCount   int
	}{
		{
			name: "any address matches all tcp listeners on the port",
			watch: &model.HostAlertWatchConfig{
				WatchID:  "tcp_80",
				Type:     "port",
				Protocol: "tcp",
				Port:     80,
				MinCount: 1,
			},
			wantMatched: true,
			wantCount:   2,
		},
		{
			name: "exact address matches the selected loopback listener",
			watch: &model.HostAlertWatchConfig{
				WatchID:  "tcp_53_loopback",
				Type:     "port",
				Protocol: "tcp",
				Address:  "127.0.0.54",
				Port:     53,
				MinCount: 1,
			},
			wantMatched: true,
			wantCount:   1,
		},
		{
			name: "protocol mismatch does not match",
			watch: &model.HostAlertWatchConfig{
				WatchID:  "udp_80",
				Type:     "port",
				Protocol: "udp",
				Port:     80,
				MinCount: 1,
			},
			wantMatched: false,
			wantCount:   0,
		},
		{
			name: "missing port does not match",
			watch: &model.HostAlertWatchConfig{
				WatchID:  "tcp_443",
				Type:     "port",
				Protocol: "tcp",
				Port:     443,
				MinCount: 1,
			},
			wantMatched: false,
			wantCount:   0,
		},
		{
			name: "minimum count must be satisfied",
			watch: &model.HostAlertWatchConfig{
				WatchID:  "tcp_80_min_3",
				Type:     "port",
				Protocol: "tcp",
				Port:     80,
				MinCount: 3,
			},
			wantMatched: false,
			wantCount:   2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := evaluateHostAlertPortWatchSnapshot(ports, tt.watch)
			if result.Matched != tt.wantMatched {
				t.Fatalf("matched = %v, want %v", result.Matched, tt.wantMatched)
			}
			if result.Count != tt.wantCount {
				t.Fatalf("count = %d, want %d", result.Count, tt.wantCount)
			}
		})
	}
}

func TestMaintenanceWindowActiveCrossMidnight(t *testing.T) {
	window := model.HostAlertMaintenanceWindow{
		Enabled:  true,
		Weekdays: []int{1},
		Start:    "23:00",
		End:      "02:00",
	}
	mondayLate := time.Date(2026, 6, 1, 23, 30, 0, 0, time.UTC)
	tuesdayEarly := time.Date(2026, 6, 2, 1, 30, 0, 0, time.UTC)
	tuesdayNoon := time.Date(2026, 6, 2, 12, 0, 0, 0, time.UTC)
	if !maintenanceWindowActive(window, mondayLate) {
		t.Fatal("maintenance window should be active on start day")
	}
	if !maintenanceWindowActive(window, tuesdayEarly) {
		t.Fatal("maintenance window should be active after midnight")
	}
	if maintenanceWindowActive(window, tuesdayNoon) {
		t.Fatal("maintenance window should not be active at noon")
	}
}

func TestRenderHostAlertNotificationTemplate(t *testing.T) {
	host := &assetbiz.Host{Name: "app-1", IP: "10.0.0.1"}
	rule := &model.HostAlertRule{
		Name:                 "CPU high",
		Metric:               hostAlertMetricCPUUsage,
		Severity:             "critical",
		NotificationTemplate: "{{host}} {{metricText}} {{current}}/{{threshold}} {{status}}",
	}
	evaluation := hostAlertEvaluation{
		CurrentValue: 91.2,
		Threshold:    80,
	}
	message := renderHostAlertNotificationTemplate(rule, host, evaluation, "firing", "fallback")
	if message != "app-1 CPU 使用率 91.20/80 firing" {
		t.Fatalf("message = %q", message)
	}
}

func TestEvaluateHostAlertProcessWatchSnapshotUsesNameAndCmdlineRegex(t *testing.T) {
	processes := []assetbiz.AgentProcessInfo{
		{
			PID:           1001,
			Name:          "java",
			DisplayName:   "order-service.jar",
			Command:       "java -jar /opt/apps/order-service.jar --spring.profiles.active=prod",
			CPUPercent:    42.5,
			MemoryPercent: 33.2,
		},
		{
			PID:           1002,
			Name:          "java",
			DisplayName:   "billing-service.jar",
			Command:       "java -jar /opt/apps/billing-service.jar --spring.profiles.active=prod",
			CPUPercent:    10.1,
			MemoryPercent: 12.3,
		},
	}

	result := evaluateHostAlertProcessWatchSnapshot(processes, &model.HostAlertWatchConfig{
		WatchID:      "process_7_java_order",
		Type:         "process",
		NameRegex:    "^java$",
		CmdlineRegex: "order-service\\.jar",
		MinCount:     1,
	})

	if !result.Matched {
		t.Fatal("expected process watch to match order-service")
	}
	if result.Count != 1 {
		t.Fatalf("count = %d, want 1", result.Count)
	}
	if result.CPUPercent != 42.5 {
		t.Fatalf("cpu percent = %.1f, want 42.5", result.CPUPercent)
	}
	if result.MemoryPercent != 33.2 {
		t.Fatalf("memory percent = %.1f, want 33.2", result.MemoryPercent)
	}
}
