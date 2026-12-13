package asset

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/internal/conf"
)

func TestBuildAgentMonitoringCapabilityReadyLinuxHost(t *testing.T) {
	now := time.Now()
	agentModel := &AssetAgent{
		Version:      "opshub-agent/0.1.2",
		Status:       AgentStatusRunning,
		LastReportAt: &now,
	}
	inventory := &HostInventoryVO{
		HostID: 7,
		Disks: []collectorDiskVO{{
			Device:      "nvme0n1",
			MountPoint:  "/data",
			Fstype:      "ext4",
			InodesTotal: 100,
			InodesUsed:  10,
		}},
		TopIOProcesses: []AgentProcessInfo{{
			PID:            101,
			Name:           "java",
			DisplayName:    "order-service.jar",
			ReadBytesRate:  1024,
			WriteBytesRate: 4096,
		}},
		WatchResults: []AgentWatchResult{{
			WatchID:   "jvm_http",
			Type:      "jvm_http",
			Healthy:   true,
			HeapUsage: 42,
		}},
		ConfigSummary: AgentConfigSummary{
			AgentVersion: "opshub-agent/0.1.2",
			DiskHealth: []AgentDiskHealthInfo{{
				Device:             "nvme0n1",
				Type:               "nvme",
				Healthy:            true,
				Available:          true,
				TemperatureCelsius: 38,
			}},
		},
		CollectedAt: now.Format(time.RFC3339),
	}
	busy := 82.0
	await := 0.021
	psi := 0.04
	trend := &HostMetricTrendVO{
		Points: []*HostMetricTrendPoint{{
			DiskBusyRatio:       &busy,
			DiskAwaitSeconds:    &await,
			PressureIOSomeRatio: &psi,
		}},
		DiskPressureDevices: []HostDiskPressureDevicePoint{{
			Device:          "nvme0n1",
			Type:            "nvme",
			BusyRatioMax:    &busy,
			AwaitSecondsMax: &await,
		}},
	}

	result := BuildAgentMonitoringCapability(&Host{OSType: OSTypeLinux, AgentID: "agent-7", AgentVersion: "opshub-agent/0.1.2"}, agentModel, inventory, trend, agentPrometheusTargetHealth{Health: "up"}, true, []AgentWatchConfig{{WatchID: "jvm_http", Type: "jvm_http"}})

	assertCapability(t, result, "agent", "ready")
	assertCapability(t, result, "prometheus", "ready")
	assertCapability(t, result, "disk_pressure", "ready")
	assertCapability(t, result, "filesystem", "ready")
	assertCapability(t, result, "psi", "ready")
	assertCapability(t, result, "smart", "ready")
	assertCapability(t, result, "top_io", "ready")
	assertCapability(t, result, "jvm", "ready")
}

func TestBuildAgentMonitoringCapabilityExplainsMissingAdvancedData(t *testing.T) {
	now := time.Now()
	agentModel := &AssetAgent{
		Version:      "opshub-agent/0.1.0",
		Status:       AgentStatusRunning,
		LastReportAt: &now,
	}

	result := BuildAgentMonitoringCapability(&Host{OSType: OSTypeLinux, AgentID: "agent-old", AgentVersion: "opshub-agent/0.1.0"}, agentModel, &HostInventoryVO{CollectedAt: now.Format(time.RFC3339)}, &HostMetricTrendVO{}, agentPrometheusTargetHealth{Health: "down", LastError: "connection refused"}, true, nil)

	if result.OverallStatus != "action_required" {
		t.Fatalf("overall status = %q, want action_required", result.OverallStatus)
	}
	assertCapability(t, result, "prometheus", "error")
	assertCapability(t, result, "disk_pressure", "missing")
	assertCapability(t, result, "smart", "missing")
	assertCapability(t, result, "jvm", "not_configured")
}

func TestBuildAgentMonitoringCapabilityMarksWindowsDiskPressureUnsupported(t *testing.T) {
	now := time.Now()
	result := BuildAgentMonitoringCapability(&Host{OSType: OSTypeWindows, AgentID: "agent-win", AgentVersion: "opshub-agent/0.1.2"}, &AssetAgent{Version: "opshub-agent/0.1.2", Status: AgentStatusRunning, LastReportAt: &now}, &HostInventoryVO{CollectedAt: now.Format(time.RFC3339)}, &HostMetricTrendVO{}, agentPrometheusTargetHealth{Health: "up"}, true, nil)

	assertCapability(t, result, "disk_pressure", "unsupported")
	assertCapability(t, result, "psi", "unsupported")
	assertCapability(t, result, "top_io", "unsupported")
}

func TestAgentUseCaseGetMonitoringCapabilityUsesHostInventoryAndWatches(t *testing.T) {
	now := time.Now()
	host := &Host{OSType: OSTypeLinux, AgentID: "agent-7", AgentVersion: agentVersionMVP}
	host.ID = 7
	uc := NewAgentUseCase(
		&capabilityHostRepo{host: host},
		nil,
		&capabilityAgentRepo{agent: &AssetAgent{HostID: 7, Version: agentVersionMVP, Status: AgentStatusRunning, LastReportAt: &now}},
		&capabilityInventoryRepo{inventory: &AssetHostInventory{
			HostID:            7,
			DisksJSON:         `[{"device":"sda1","mountPoint":"/","fstype":"ext4","inodesTotal":100,"inodesUsed":20}]`,
			TopProcessesJSON:  `[{"pid":101,"name":"java","displayName":"order-service.jar","readBytesRate":1000,"writeBytesRate":3000}]`,
			WatchResultsJSON:  `[{"watchId":"jvm_http","type":"jvm_http","healthy":true,"heapUsage":42}]`,
			ConfigSummaryJSON: `{"agentVersion":"opshub-agent/0.1.1","diskHealth":[{"device":"sda","type":"ssd","healthy":true,"available":true}]}`,
			CollectedAt:       &now,
		}},
		nil,
		nil,
		"secret",
		conf.AgentConfig{},
		conf.PrometheusConfig{Enabled: true},
	)
	uc.SetWatchConfigProvider(capabilityWatchProvider{watches: []AgentWatchConfig{{WatchID: "jvm_http", Type: "jvm_http"}}})

	result, err := uc.GetMonitoringCapability(context.Background(), 7)
	if err != nil {
		t.Fatalf("GetMonitoringCapability() error = %v", err)
	}
	assertCapability(t, result, "agent", "ready")
	assertCapability(t, result, "filesystem", "ready")
	assertCapability(t, result, "smart", "ready")
	assertCapability(t, result, "top_io", "ready")
	assertCapability(t, result, "jvm", "ready")
}

func TestAgentUseCaseGetMonitoringCapabilityMarksPSIReadyFromPrometheus(t *testing.T) {
	now := time.Now()
	prometheus := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/targets":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"success","data":{"activeTargets":[{"labels":{"job":"opshub_agent","host_id":"7"},"scrapeUrl":"http://agent:19100/metrics","health":"up","lastError":"","lastScrape":"2026-06-24T03:00:00Z"}]}}`))
		case "/api/v1/query_range":
			if !strings.Contains(r.URL.Query().Get("query"), "opshub_agent_pressure_io_") {
				t.Fatalf("unexpected Prometheus query: %s", r.URL.Query().Get("query"))
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[{"metric":{"host_id":"7","window":"60s"},"values":[[1782271600,"0.0043"],[1782271660,"0.0037"]]}]}}`))
		default:
			t.Fatalf("unexpected Prometheus path: %s", r.URL.Path)
		}
	}))
	defer prometheus.Close()

	host := &Host{OSType: OSTypeLinux, AgentID: "agent-7", AgentVersion: agentVersionMVP}
	host.ID = 7
	uc := NewAgentUseCase(
		&capabilityHostRepo{host: host},
		nil,
		&capabilityAgentRepo{agent: &AssetAgent{HostID: 7, Version: agentVersionMVP, Status: AgentStatusRunning, LastReportAt: &now}},
		&capabilityInventoryRepo{inventory: &AssetHostInventory{HostID: 7, CollectedAt: &now}},
		nil,
		nil,
		"secret",
		conf.AgentConfig{},
		conf.PrometheusConfig{Enabled: true, BaseURL: prometheus.URL},
	)

	result, err := uc.GetMonitoringCapability(context.Background(), 7)
	if err != nil {
		t.Fatalf("GetMonitoringCapability() error = %v", err)
	}
	assertCapability(t, result, "prometheus", "ready")
	assertCapability(t, result, "psi", "ready")
}

func TestBuildAgentMonitoringRecommendations(t *testing.T) {
	capability := &AgentMonitoringCapabilityVO{
		HostID: 7,
		Items: []AgentMonitoringCapabilityItem{
			{Key: "prometheus", Status: AgentCapabilityStatusReady},
			{Key: "disk_pressure", Status: AgentCapabilityStatusReady},
			{Key: "filesystem", Status: AgentCapabilityStatusReady},
			{Key: "smart", Status: AgentCapabilityStatusReady},
			{Key: "jvm", Status: AgentCapabilityStatusNotConfigured},
		},
	}
	inventory := &HostInventoryVO{
		HostID: 7,
		TopProcesses: []AgentProcessInfo{{
			PID:         101,
			Name:        "java",
			DisplayName: "order-service.jar",
			Command:     "java -jar order-service.jar",
		}},
		ListeningPorts: []AgentPortInfo{{
			Port:        8801,
			Protocol:    "tcp",
			ProcessName: "java",
			DisplayName: "order-service.jar",
		}},
	}

	items := BuildAgentMonitoringRecommendations(&Host{Name: "app-1"}, capability, inventory)
	assertRecommendation(t, items, "disk_io_pressure", "ready")
	assertRecommendation(t, items, "inode_usage", "ready")
	assertRecommendation(t, items, "filesystem_readonly", "ready")
	assertRecommendation(t, items, "smart_health", "ready")
	assertRecommendation(t, items, "jvm_http", "ready")
}

func TestBuildAgentMonitoringRecommendationsBlocksPrometheusRulesWhenPipelineMissing(t *testing.T) {
	capability := &AgentMonitoringCapabilityVO{
		HostID: 7,
		Items: []AgentMonitoringCapabilityItem{
			{Key: "prometheus", Status: AgentCapabilityStatusNotConfigured},
			{Key: "disk_pressure", Status: AgentCapabilityStatusReady},
		},
	}

	items := BuildAgentMonitoringRecommendations(&Host{Name: "app-1"}, capability, &HostInventoryVO{HostID: 7})
	assertRecommendation(t, items, "cpu_usage", "ready")
	assertRecommendation(t, items, "memory_usage", "ready")
	assertRecommendation(t, items, "disk_usage", "ready")
	assertRecommendation(t, items, "agent_report_stale", "ready")
	assertRecommendation(t, items, "disk_io_pressure", "blocked")
}

func TestBuildAgentMonitoringCapabilityBuiltinSnapshotAndSiteGatewayZeroNoise(t *testing.T) {
	now := time.Now()
	gw := &AgentSiteGateway{
		ID:         3,
		Name:       "zhxf-93",
		URL:        "https://10.42.188.93",
		Version:    "0.1.2",
		Enabled:    true,
		LastSeenAt: &now,
	}
	host := &Host{
		Name:               "珠海消防-10.42.188.94",
		OSType:             OSTypeLinux,
		AgentID:            "agent-94",
		AgentVersion:       "opshub-agent/0.1.2",
		AgentSiteGatewayID: 3,
	}
	host.ID = 94
	inventory := &HostInventoryVO{
		HostID: 94,
		Disks: []collectorDiskVO{{
			Device:      "/dev/sda1",
			MountPoint:  "/",
			Fstype:      "xfs",
			InodesTotal: 1000,
			InodesUsed:  120,
		}},
		TopProcesses: []AgentProcessInfo{{PID: 88, Name: "java", Command: "java -jar app.jar"}},
		CollectedAt:  now.Format(time.RFC3339),
	}

	result := BuildAgentMonitoringCapabilityWithContext(
		host,
		&AssetAgent{HostID: 94, Version: "opshub-agent/0.1.2", Status: AgentStatusRunning, LastReportAt: &now},
		inventory,
		nil,
		agentPrometheusTargetHealth{},
		false,
		nil,
		AgentMonitoringCapabilityContext{
			BoundGateway:       gw,
			LatestAgentVersion: agentVersionCurrent,
			MaintenancePreflight: &SiteGatewayPreflightResult{
				Status:    SitePreflightStatusPassed,
				CheckedAt: now,
			},
		},
	)

	if result.OverallStatus != AgentMonitoringOverallReady {
		t.Fatalf("overallStatus = %q, want ready (items=%#v)", result.OverallStatus, result.Items)
	}
	if result.ActionableIssueCount != 0 {
		t.Fatalf("actionableIssueCount = %d, want 0", result.ActionableIssueCount)
	}
	if result.CollectionMode != "site_gateway_agent" {
		t.Fatalf("collectionMode = %q, want site_gateway_agent", result.CollectionMode)
	}
	if result.PipelineMode != "builtin_snapshot" {
		t.Fatalf("pipelineMode = %q, want builtin_snapshot", result.PipelineMode)
	}
	if !result.UpgradeAvailable {
		t.Fatalf("upgradeAvailable = false, want true when agent version < %s", agentVersionCurrent)
	}
	if result.SiteGateway == nil || result.SiteGateway.Name != "zhxf-93" || !result.SiteGateway.Online {
		t.Fatalf("unexpected siteGateway VO: %#v", result.SiteGateway)
	}
	if result.MaintenancePreflight == nil || result.MaintenancePreflight.Status != SitePreflightStatusPassed {
		t.Fatalf("unexpected maintenancePreflight: %#v", result.MaintenancePreflight)
	}
	assertCapability(t, result, "agent", "ready")
	assertCapability(t, result, "prometheus", "ready")
	assertCapability(t, result, "disk_pressure", "ready")
	assertCapability(t, result, "filesystem", "ready")

	recs := BuildAgentMonitoringRecommendations(host, result, inventory)
	assertRecommendation(t, recs, "cpu_usage", "ready")
	assertRecommendation(t, recs, "memory_usage", "ready")
	assertRecommendation(t, recs, "disk_usage", "ready")
	assertRecommendation(t, recs, "agent_report_stale", "ready")
	assertRecommendation(t, recs, "jvm_http", "ready")
	for _, rec := range recs {
		if rec.Key == "jvm_http" {
			if ds, _ := rec.Rule["datasource"].(string); ds != "agent_snapshot" {
				t.Fatalf("jvm_http datasource in builtin mode = %q, want agent_snapshot", ds)
			}
		}
	}
}

func TestBuildAgentMonitoringCapabilitySupportsSiteGatewaySelfCollection(t *testing.T) {
	now := time.Now()
	hostID := uint(93)
	host := &Host{
		Name:   "珠海消防-10.42.188.93",
		OSType: OSTypeWindows,
	}
	host.ID = hostID
	selfGw := &AgentSiteGateway{
		ID:           3,
		Name:         "zhxf-93",
		Enabled:      true,
		LastSeenAt:   &now,
		SelfHostID:   &hostID,
		SelfReportAt: &now,
		Version:      "0.1.2",
	}
	result := BuildAgentMonitoringCapabilityWithContext(
		host,
		nil,
		&HostInventoryVO{HostID: hostID, CollectedAt: now.Format(time.RFC3339)},
		nil,
		agentPrometheusTargetHealth{},
		false,
		nil,
		AgentMonitoringCapabilityContext{SelfGateway: selfGw},
	)
	if result.CollectionMode != "site_gateway_self" {
		t.Fatalf("collectionMode = %q, want site_gateway_self", result.CollectionMode)
	}
	if result.OverallStatus != AgentMonitoringOverallReady || result.ActionableIssueCount != 0 {
		t.Fatalf("selfGateway capability = (%s, issues=%d), want (ready, 0)", result.OverallStatus, result.ActionableIssueCount)
	}
	assertCapability(t, result, "agent", "ready")
	assertCapability(t, result, "prometheus", "ready")

	disabledGw := *selfGw
	disabledGw.Enabled = false
	disabledResult := BuildAgentMonitoringCapabilityWithContext(
		host,
		nil,
		nil,
		nil,
		agentPrometheusTargetHealth{},
		false,
		nil,
		AgentMonitoringCapabilityContext{SelfGateway: &disabledGw},
	)
	if disabledResult.OverallStatus != AgentMonitoringOverallActionRequired || disabledResult.ActionableIssueCount == 0 {
		t.Fatalf("disabled selfGateway capability = (%s, issues=%d), want action_required with issues>0", disabledResult.OverallStatus, disabledResult.ActionableIssueCount)
	}
}

func assertCapability(t *testing.T, result *AgentMonitoringCapabilityVO, key, status string) {
	t.Helper()
	if result == nil {
		t.Fatal("capability result is nil")
	}
	for _, item := range result.Items {
		if item.Key == key {
			if item.Status != status {
				t.Fatalf("%s status = %q, want %q; item = %#v", key, item.Status, status, item)
			}
			return
		}
	}
	t.Fatalf("capability %q not found in %#v", key, result.Items)
}

func assertRecommendation(t *testing.T, items []AgentMonitoringRecommendation, key, readiness string) {
	t.Helper()
	for _, item := range items {
		if item.Key == key {
			if item.Readiness != readiness {
				t.Fatalf("%s readiness = %q, want %q; item = %#v", key, item.Readiness, readiness, item)
			}
			return
		}
	}
	t.Fatalf("recommendation %q not found in %#v", key, items)
}

type capabilityHostRepo struct {
	HostRepo
	host *Host
}

func (r *capabilityHostRepo) Create(context.Context, *Host) error          { return nil }
func (r *capabilityHostRepo) CreateOrUpdate(context.Context, *Host) error  { return nil }
func (r *capabilityHostRepo) Update(context.Context, *Host) error          { return nil }
func (r *capabilityHostRepo) Delete(context.Context, uint) error           { return nil }
func (r *capabilityHostRepo) GetByID(context.Context, uint) (*Host, error) { return r.host, nil }
func (r *capabilityHostRepo) List(context.Context, HostListQuery) ([]*Host, int64, error) {
	return nil, 0, nil
}
func (r *capabilityHostRepo) MachineTypeFacets(context.Context, HostListQuery) (*HostMachineTypeFacets, error) {
	return &HostMachineTypeFacets{}, nil
}
func (r *capabilityHostRepo) GetByGroupID(context.Context, uint) ([]*Host, error) { return nil, nil }
func (r *capabilityHostRepo) GetByIP(context.Context, string) (*Host, error)      { return nil, nil }
func (r *capabilityHostRepo) GetByCloudInstanceID(context.Context, string) (*Host, error) {
	return nil, nil
}
func (r *capabilityHostRepo) CountByCredentialID(context.Context, uint) (int64, error) { return 0, nil }

type capabilityAgentRepo struct {
	agent *AssetAgent
}

func (r *capabilityAgentRepo) Create(context.Context, *AssetAgent) error { return nil }
func (r *capabilityAgentRepo) Update(context.Context, *AssetAgent) error { return nil }
func (r *capabilityAgentRepo) GetByHostID(context.Context, uint) (*AssetAgent, error) {
	return r.agent, nil
}
func (r *capabilityAgentRepo) GetByAgentID(context.Context, string) (*AssetAgent, error) {
	return r.agent, nil
}
func (r *capabilityAgentRepo) List(context.Context, AgentListQuery) ([]*AssetAgent, int64, error) {
	return nil, 0, nil
}
func (r *capabilityAgentRepo) ListGovernance(context.Context, []uint) ([]*AgentGovernanceRecord, error) {
	return nil, nil
}
func (r *capabilityAgentRepo) ListUnconfirmedOlderThan(context.Context, time.Time, int) ([]*AssetAgent, error) {
	return nil, nil
}
func (r *capabilityAgentRepo) DeleteByHostID(context.Context, uint) error { return nil }

type capabilityInventoryRepo struct {
	inventory *AssetHostInventory
}

func (r *capabilityInventoryRepo) Upsert(context.Context, *AssetHostInventory) error { return nil }
func (r *capabilityInventoryRepo) GetByHostID(context.Context, uint) (*AssetHostInventory, error) {
	return r.inventory, nil
}
func (r *capabilityInventoryRepo) DeleteByHostID(context.Context, uint) error { return nil }

type capabilityWatchProvider struct {
	watches []AgentWatchConfig
}

func (p capabilityWatchProvider) ListAgentWatchConfigs(context.Context, uint) ([]AgentWatchConfig, error) {
	return p.watches, nil
}
