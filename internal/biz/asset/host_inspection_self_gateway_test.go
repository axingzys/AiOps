package asset

import (
	"context"
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
	"github.com/ydcloud-dy/opshub/pkg/agentprocess"
	"gorm.io/gorm"
)

func TestEvaluateHostInspectionRulesForOnlineSelfGatewayHost(t *testing.T) {
	now := time.Date(2026, 12, 10, 10, 5, 0, 0, time.Local)
	recent := now.Add(-15 * time.Second)
	selfID := uint(102)
	host := &Host{
		Model:          gorm.Model{ID: selfID},
		Name:           "珠海消防-10.42.188.93",
		IP:             "10.42.188.93",
		OSType:         OSTypeWindows,
		ManagementMode: ManagementModeAgent,
		CollectStatus:  CollectStatusOnline,
		LastCollectAt:  &recent,
		CPUUsage:       12.5,
		MemoryUsage:    27.0,
		DiskUsage:      12.2,
	}
	gateway := &AgentSiteGateway{
		ID:           3,
		Name:         "zhxf-93",
		Enabled:      true,
		LastSeenAt:   &recent,
		SelfHostID:   &selfID,
		SelfReportAt: &recent,
	}
	snapshot := DefaultHostInspectionTemplateSnapshot()

	// Upgraded gateway reporting non-null listening ports.
	invWithPorts := &AssetHostInventory{
		HostID:             selfID,
		CollectedAt:        &recent,
		DisksJSON:          `[{"mountPoint":"C:","device":"C:","fstype":"NTFS","usage":35}]`,
		ListeningPortsJSON: `[{"protocol":"tcp","port":18443,"listenAddr":"10.42.188.93","processName":"opshub-site-gateway.exe","pid":4200}]`,
		TopProcessesJSON:   `[]`,
	}
	invVO := &HostInventoryVO{
		HostID: selfID,
		Disks:  []collectorDiskVO{{MountPoint: "C:", Device: "C:", Fstype: "NTFS", Usage: 35}},
		ListeningPorts: []AgentPortInfo{
			{Protocol: "tcp", Port: 18443, ListenAddr: "10.42.188.93", ProcessName: "opshub-site-gateway.exe", PID: 4200},
		},
	}

	checks, findings := evaluateHostInspectionRulesWithSelfGateway(snapshot, host, invVO, nil, nil, invWithPorts, gateway, now, nil, nil, false)
	if len(findings) != 0 {
		t.Fatalf("expected 0 findings for healthy online self-gateway host, got %d: %+v", len(findings), findings)
	}
	byKey := make(map[string]HostInspectionCheckResult, len(checks))
	for _, c := range checks {
		byKey[c.CheckKey] = c
	}
	for _, key := range []string{"collect_channel", "collect_status", "collect_freshness", "agent_registered", "agent_heartbeat", "agent_inventory", "network_source"} {
		c, ok := byKey[key]
		if !ok {
			t.Fatalf("missing check %q", key)
		}
		if c.Status != HostInspectionCheckPassed {
			t.Fatalf("check %q status = %q (reason=%q), want passed", key, c.Status, c.Reason)
		}
	}
	if !strings.Contains(byKey["agent_registered"].CurrentValue, "zhxf-93") {
		t.Fatalf("agent_registered currentValue = %q, want gateway name zhxf-93", byKey["agent_registered"].CurrentValue)
	}

	// Older gateway reporting null listening ports should give upgrade guidance instead of false Agent errors.
	oldInv := &AssetHostInventory{
		HostID:             selfID,
		CollectedAt:        &recent,
		DisksJSON:          `[{"mountPoint":"C:","device":"C:","fstype":"NTFS","usage":35}]`,
		ListeningPortsJSON: `null`,
		TopProcessesJSON:   `null`,
	}
	oldChecks, oldFindings := evaluateHostInspectionRulesWithSelfGateway(snapshot, host, &HostInventoryVO{HostID: selfID, Disks: invVO.Disks}, nil, nil, oldInv, gateway, now, nil, nil, false)
	if len(oldFindings) != 0 {
		t.Fatalf("old gateway self-host should not produce false agent findings, got %+v", oldFindings)
	}
	oldByKey := make(map[string]HostInspectionCheckResult, len(oldChecks))
	for _, c := range oldChecks {
		oldByKey[c.CheckKey] = c
	}
	if oldByKey["agent_registered"].Status != HostInspectionCheckPassed {
		t.Fatalf("old gateway agent_registered = %q, want passed", oldByKey["agent_registered"].Status)
	}
	if !strings.Contains(oldByKey["network_source"].Reason, "请升级站点网关") {
		t.Fatalf("old gateway network_source reason = %q, want upgrade guidance", oldByKey["network_source"].Reason)
	}
}

func TestEvaluateHostInspectionRulesForDisabledOrStaleSelfGatewayHost(t *testing.T) {
	now := time.Date(2026, 12, 10, 10, 5, 0, 0, time.Local)
	stale := now.Add(-15 * time.Minute)
	selfID := uint(102)
	host := &Host{
		Model:          gorm.Model{ID: selfID},
		Name:           "zhxf-gw",
		IP:             "10.42.188.93",
		OSType:         OSTypeWindows,
		ManagementMode: ManagementModeAgent,
		CollectStatus:  CollectStatusOnline,
		LastCollectAt:  &stale,
	}
	snapshot := DefaultHostInspectionTemplateSnapshot()

	disabledGW := &AgentSiteGateway{ID: 3, Name: "zhxf-93", Enabled: false, SelfHostID: &selfID, LastSeenAt: &stale, SelfReportAt: &stale}
	checks, _ := evaluateHostInspectionRulesWithSelfGateway(snapshot, host, &HostInventoryVO{}, nil, nil, nil, disabledGW, now, nil, nil, false)
	byKey := make(map[string]HostInspectionCheckResult, len(checks))
	for _, c := range checks {
		byKey[c.CheckKey] = c
	}
	if byKey["agent_registered"].Status != HostInspectionCheckFailed || byKey["collect_channel"].Status != HostInspectionCheckFailed {
		t.Fatalf("disabled gateway checks = registered:%s channel:%s, want both failed", byKey["agent_registered"].Status, byKey["collect_channel"].Status)
	}

	staleGW := &AgentSiteGateway{ID: 3, Name: "zhxf-93", Enabled: true, SelfHostID: &selfID, LastSeenAt: &stale, SelfReportAt: &stale}
	staleChecks, _ := evaluateHostInspectionRulesWithSelfGateway(snapshot, host, &HostInventoryVO{}, nil, nil, nil, staleGW, now, nil, nil, false)
	staleByKey := make(map[string]HostInspectionCheckResult, len(staleChecks))
	for _, c := range staleChecks {
		staleByKey[c.CheckKey] = c
	}
	if staleByKey["agent_heartbeat"].Status != HostInspectionCheckFailed || staleByKey["agent_inventory"].Status != HostInspectionCheckFailed {
		t.Fatalf("stale gateway checks = hb:%s inv:%s, want both failed", staleByKey["agent_heartbeat"].Status, staleByKey["agent_inventory"].Status)
	}
}

type selfProcessTaskGatewayRepo struct {
	AgentSiteGatewayRepo
	mu      sync.Mutex
	gateway AgentSiteGateway
	task    *AgentSiteTask
}

func (r *selfProcessTaskGatewayRepo) GetGateway(_ context.Context, id uint) (*AgentSiteGateway, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if id != r.gateway.ID {
		return nil, gorm.ErrRecordNotFound
	}
	cp := r.gateway
	return &cp, nil
}

func (r *selfProcessTaskGatewayRepo) ListSelfGateways(_ context.Context, hostIDs []uint) ([]AgentSiteGateway, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.gateway.SelfHostID == nil {
		return nil, nil
	}
	for _, id := range hostIDs {
		if id == *r.gateway.SelfHostID {
			return []AgentSiteGateway{r.gateway}, nil
		}
	}
	return nil, nil
}

func (r *selfProcessTaskGatewayRepo) CreateSiteTask(_ context.Context, task *AgentSiteTask) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	task.ID = 77
	cp := *task
	r.task = &cp
	return nil
}

func (r *selfProcessTaskGatewayRepo) ClaimSiteTask(_ context.Context, gatewayID uint, leaseHash string, _ time.Time) (*AgentSiteTask, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.task == nil || r.task.GatewayID != gatewayID || r.task.Status != siteTaskPending {
		return nil, nil
	}
	r.task.Status = siteTaskRunning
	r.task.LeaseHash = leaseHash
	cp := *r.task
	return &cp, nil
}

func (r *selfProcessTaskGatewayRepo) GetSiteTask(_ context.Context, id uint) (*AgentSiteTask, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.task == nil || r.task.ID != id {
		return nil, gorm.ErrRecordNotFound
	}
	cp := *r.task
	return &cp, nil
}

func (r *selfProcessTaskGatewayRepo) CompleteSiteTask(_ context.Context, gatewayID, taskID uint, leaseHash, status, errText string, snapshot []byte, _ time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.task == nil || r.task.ID != taskID || r.task.GatewayID != gatewayID || r.task.LeaseHash != leaseHash {
		return ErrSiteTaskLease
	}
	r.task.Status = status
	r.task.Error = errText
	r.task.Snapshot = append([]byte(nil), snapshot...)
	return nil
}

func TestCollectProcessSnapshotForGatewaySelfHost(t *testing.T) {
	now := time.Now()
	selfID := uint(102)
	runtimeHash := "gw-runtime-hash"
	host := &Host{Model: gorm.Model{ID: selfID}, Name: "zhxf-gw", IP: "10.42.188.93", OSType: OSTypeWindows}
	gwRepo := &selfProcessTaskGatewayRepo{
		gateway: AgentSiteGateway{
			ID:          3,
			Name:        "zhxf-93",
			URL:         "https://10.42.188.93:18443",
			Enabled:     true,
			RuntimeHash: &runtimeHash,
			LastSeenAt:  &now,
			SelfHostID:  &selfID,
		},
	}
	hostRepo := gatewaySelfHostRepo{host: host}
	agentUC := &AgentUseCase{hostRepo: hostRepo, siteGatewayRepo: gwRepo}
	hostUC := &HostUseCase{siteGateway: agentUC}

	// 1. Old gateway (heartbeat reported SelfProcessSnapshot=false) fast-fails without queuing a task.
	agentUC.SetSiteSelfProcessCapability(&gwRepo.gateway, false)
	if _, err := hostUC.CollectProcessSnapshot(context.Background(), host); err == nil || !strings.Contains(err.Error(), "请升级站点网关") {
		t.Fatalf("old gateway error = %v, want upgrade hint", err)
	}
	if gwRepo.task != nil {
		t.Fatal("old gateway should not queue a doomed task when capability is known false")
	}

	// 2. Upgraded gateway (SelfProcessSnapshot=true) claims ActionSelfProcessSnapshot and returns snapshot.
	agentUC.SetSiteSelfProcessCapability(&gwRepo.gateway, true)
	cpuVal, memVal := 3.5, 1.2
	wantSnap := agentprocess.Snapshot{
		Version:         agentprocess.SnapshotVersion,
		LogicalCPUCount: 4,
		CPUCountSource:  "site_gateway",
		StartedAt:       now.Add(-500 * time.Millisecond),
		CollectedAt:     now,
		Total:           1,
		Complete:        true,
		Items: []agentprocess.Process{{
			PID:           4200,
			StartTime:     now.Add(-time.Hour).UnixMilli(),
			Name:          "opshub-site-gateway.exe",
			DisplayName:   "opshub-site-gateway.exe",
			CPUPercent:    &cpuVal,
			MemoryPercent: &memVal,
		}},
	}
	payload, _ := json.Marshal(wantSnap)

	done := make(chan struct{})
	var gotSnap agentprocess.Snapshot
	var gotErr error
	go func() {
		defer close(done)
		gotSnap, gotErr = hostUC.CollectProcessSnapshot(context.Background(), host)
	}()

	var assignment *agentgateway.Assignment
	for range 50 {
		a, err := agentUC.ClaimSiteGatewayTask(context.Background(), &gwRepo.gateway)
		if err != nil {
			t.Fatalf("ClaimSiteGatewayTask() error = %v", err)
		}
		if a != nil {
			assignment = a
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if assignment == nil {
		t.Fatal("gateway never received ActionSelfProcessSnapshot assignment")
	}
	if assignment.Action != agentgateway.ActionSelfProcessSnapshot || assignment.HostID != selfID {
		t.Fatalf("assignment = %+v, want ActionSelfProcessSnapshot for host %d", assignment, selfID)
	}
	if err := agentUC.CompleteSiteGatewayTask(context.Background(), gwRepo.gateway.ID, assignment.ID, agentgateway.Result{
		Lease:    assignment.Lease,
		Snapshot: payload,
	}); err != nil {
		t.Fatalf("CompleteSiteGatewayTask() error = %v", err)
	}
	<-done
	if gotErr != nil {
		t.Fatalf("CollectProcessSnapshot() error = %v", gotErr)
	}
	if !gotSnap.Complete || len(gotSnap.Items) != 1 || gotSnap.Items[0].PID != 4200 {
		t.Fatalf("gotSnap = %+v, want complete snapshot with PID 4200", gotSnap)
	}
}

func TestAgentSiteTaskActionColumnFitsAllProtocolActions(t *testing.T) {
	field, ok := reflect.TypeOf(AgentSiteTask{}).FieldByName("Action")
	if !ok {
		t.Fatal("AgentSiteTask missing Action field")
	}
	tag := field.Tag.Get("gorm")
	size := 0
	for _, part := range strings.Split(tag, ";") {
		if after, found := strings.CutPrefix(strings.TrimSpace(part), "size:"); found {
			parsed, err := strconv.Atoi(after)
			if err != nil {
				t.Fatalf("invalid size tag %q: %v", tag, err)
			}
			size = parsed
		}
	}
	if size == 0 {
		t.Fatalf("missing size tag on AgentSiteTask.Action: %q", tag)
	}
	for _, action := range []string{
		agentgateway.ActionPreflight,
		agentgateway.ActionInstall,
		agentgateway.ActionSnapshot,
		agentgateway.ActionProcessSnapshot,
		agentgateway.ActionSelfProcessSnapshot,
		agentgateway.ActionUpgrade,
	} {
		if len(action) > size {
			t.Fatalf("action %q (len=%d) exceeds AgentSiteTask.Action size %d", action, len(action), size)
		}
	}
}

func TestEvaluateHostInspectionRulesWindowsDiskIOPressure(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.Local)
	recent := now.Add(-15 * time.Second)
	selfID := uint(102)
	host := &Host{
		Model:          gorm.Model{ID: selfID},
		Name:           "珠海消防-10.42.188.93",
		IP:             "10.42.188.93",
		OSType:         OSTypeWindows,
		ManagementMode: ManagementModeAgent,
		CollectStatus:  CollectStatusOnline,
		LastCollectAt:  &recent,
	}
	gateway := &AgentSiteGateway{
		ID:           3,
		Name:         "zhxf-93",
		Enabled:      true,
		LastSeenAt:   &recent,
		SelfHostID:   &selfID,
		SelfReportAt: &recent,
	}
	snapshot := DefaultHostInspectionTemplateSnapshot()

	floatPtr := func(v float64) *float64 { return &v }
	checkByKey := func(checks []HostInspectionCheckResult, key string) HostInspectionCheckResult {
		for _, c := range checks {
			if c.CheckKey == key {
				return c
			}
		}
		t.Fatalf("check %q not found", key)
		return HostInspectionCheckResult{}
	}

	// 1. Healthy Windows disk pressure metrics -> Passed.
	healthyTrend := &HostMetricTrendVO{
		HostID: selfID,
		OSType: OSTypeWindows,
		Points: []*HostMetricTrendPoint{{
			Timestamp: recent.Unix(),
			CPUUsage:  floatPtr(2.5),
			WindowsPerformanceTrendPoint: WindowsPerformanceTrendPoint{
				WindowsDiskBusy:       floatPtr(1.33),
				WindowsReadLatencyMs:  floatPtr(4.73),
				WindowsWriteLatencyMs: floatPtr(2.25),
				WindowsDiskQueue:      floatPtr(0),
				WindowsBusyState:      agentgateway.WindowsMetricMeasured,
				WindowsReadState:      agentgateway.WindowsMetricMeasured,
				WindowsWriteState:     agentgateway.WindowsMetricMeasured,
				WindowsSlowDisk:       "C:",
			},
		}},
	}
	checks, findings := evaluateHostInspectionRulesWithSelfGateway(snapshot, host, &HostInventoryVO{HostID: selfID}, healthyTrend, nil, nil, gateway, now, nil, nil, false)
	ioCheck := checkByKey(checks, "disk_io_pressure")
	if ioCheck.Status != HostInspectionCheckPassed || !strings.Contains(ioCheck.CurrentValue, "1.33%") || !strings.Contains(ioCheck.CurrentValue, "4.73 ms") {
		t.Fatalf("healthy Windows disk_io_pressure = %+v", ioCheck)
	}
	if ioCheck.Evidence["slowDisk"] != "C:" {
		t.Fatalf("expected slowDisk=C: in evidence, got %+v", ioCheck.Evidence)
	}
	for _, f := range findings {
		if f.CheckKey == "disk_io_pressure" {
			t.Fatalf("unexpected finding for healthy Windows disk IO: %+v", f)
		}
	}

	// 2. Idle Windows disk (Waiting read/write states with low busy) -> Passed idle.
	idleTrend := &HostMetricTrendVO{
		HostID: selfID,
		OSType: OSTypeWindows,
		Points: []*HostMetricTrendPoint{{
			Timestamp: recent.Unix(),
			WindowsPerformanceTrendPoint: WindowsPerformanceTrendPoint{
				WindowsDiskBusy:   floatPtr(0.0),
				WindowsDiskQueue:  floatPtr(0),
				WindowsBusyState:  agentgateway.WindowsMetricMeasured,
				WindowsReadState:  agentgateway.WindowsMetricWaiting,
				WindowsWriteState: agentgateway.WindowsMetricWaiting,
			},
		}},
	}
	idleChecks, _ := evaluateHostInspectionRulesWithSelfGateway(snapshot, host, &HostInventoryVO{HostID: selfID}, idleTrend, nil, nil, gateway, now, nil, nil, false)
	idleIO := checkByKey(idleChecks, "disk_io_pressure")
	if idleIO.Status != HostInspectionCheckPassed || !strings.Contains(idleIO.CurrentValue, "空闲无读写") {
		t.Fatalf("idle Windows disk_io_pressure = %+v", idleIO)
	}

	// 3. Saturated Windows disk -> Failed with finding.
	busyTrend := &HostMetricTrendVO{
		HostID: selfID,
		OSType: OSTypeWindows,
		Points: []*HostMetricTrendPoint{{
			Timestamp: recent.Unix(),
			WindowsPerformanceTrendPoint: WindowsPerformanceTrendPoint{
				WindowsDiskBusy:       floatPtr(95.0),
				WindowsWriteLatencyMs: floatPtr(120.0),
				WindowsBusyState:      agentgateway.WindowsMetricMeasured,
				WindowsReadState:      agentgateway.WindowsMetricWaiting,
				WindowsWriteState:     agentgateway.WindowsMetricMeasured,
				WindowsSlowDisk:       "D:",
			},
		}},
	}
	busyChecks, busyFindings := evaluateHostInspectionRulesWithSelfGateway(snapshot, host, &HostInventoryVO{HostID: selfID}, busyTrend, nil, nil, gateway, now, nil, nil, false)
	busyIO := checkByKey(busyChecks, "disk_io_pressure")
	if busyIO.Status != HostInspectionCheckFailed || busyIO.Severity != HostInspectionSeverityHigh {
		t.Fatalf("saturated Windows disk_io_pressure = %+v", busyIO)
	}
	foundIOFinding := false
	for _, f := range busyFindings {
		if f.CheckKey == "disk_io_pressure" {
			foundIOFinding = true
		}
	}
	if !foundIOFinding {
		t.Fatal("expected finding for saturated Windows disk IO")
	}

	// 4. Busy present but latency unavailable -> Skipped with partial busy reason.
	partialTrend := &HostMetricTrendVO{
		HostID: selfID,
		OSType: OSTypeWindows,
		Points: []*HostMetricTrendPoint{{
			Timestamp: recent.Unix(),
			WindowsPerformanceTrendPoint: WindowsPerformanceTrendPoint{
				WindowsDiskBusy:   floatPtr(12.5),
				WindowsBusyState:  agentgateway.WindowsMetricMeasured,
				WindowsReadState:  agentgateway.WindowsMetricUnavailable,
				WindowsWriteState: agentgateway.WindowsMetricUnavailable,
			},
		}},
	}
	partialChecks, _ := evaluateHostInspectionRulesWithSelfGateway(snapshot, host, &HostInventoryVO{HostID: selfID}, partialTrend, nil, nil, gateway, now, nil, nil, false)
	partialIO := checkByKey(partialChecks, "disk_io_pressure")
	if partialIO.Status != HostInspectionCheckSkipped || !strings.Contains(partialIO.Reason, "12.50%") {
		t.Fatalf("partial Windows disk_io_pressure = %+v", partialIO)
	}
}
