package asset

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
)

func inspectionRulesFixture(categories ...string) (HostInspectionTemplateSnapshot, *Host, *HostInventoryVO, *AssetHostInventory, time.Time) {
	now := time.Now()
	snapshot := DefaultHostInspectionTemplateSnapshot()
	snapshot.Categories = categories
	host := &Host{Model: gorm.Model{ID: 1}, ManagementMode: ManagementModeSSH, CollectStatus: CollectStatusOnline, LastCollectAt: &now, CPUUsage: 20, MemoryUsage: 30, DiskUsage: 40}
	inv := &HostInventoryVO{}
	model := &AssetHostInventory{CollectedAt: &now, DisksJSON: "[]", ListeningPortsJSON: "[]", TopProcessesJSON: "[]"}
	return snapshot, host, inv, model, now
}
func inspectionRuleCheck(t *testing.T, checks []HostInspectionCheckResult, key string) HostInspectionCheckResult {
	t.Helper()
	for _, check := range checks {
		if check.CheckKey == key {
			return check
		}
	}
	t.Fatalf("check %q not found in %#v", key, checks)
	return HostInspectionCheckResult{}
}
func inspectionMetricValue(v float64) *float64 { return &v }

func TestInspectionRulesSelectedCategoriesAndMissingEvidence(t *testing.T) {
	snapshot, host, inventory, model, now := inspectionRulesFixture("resource")
	checks, findings := evaluateHostInspectionRules(snapshot, host, inventory, nil, nil, model, now, nil, errors.New("alerts disabled"), false)
	coverage := BuildHostInspectionCoverage(checks)
	if len(checks) != 2 || len(findings) != 0 || coverage.Percent != 100 || coverage.Passed != 2 {
		t.Fatalf("selected resource checks = %#v, %#v", checks, coverage)
	}
	report := &HostInspectionReport{Status: HostInspectionStatusSuccess}
	ApplyHostInspectionTemplateSnapshot(report, snapshot)
	if err := ApplyHostInspectionCheckResults(report, checks); err != nil {
		t.Fatal(err)
	}
	if report.DataSourceStatus != "ok" {
		t.Fatalf("unselected sources affected confidence: %s", report.DataFreshnessJSON)
	}
	host.LastCollectAt = nil
	checks, findings = evaluateHostInspectionRules(snapshot, host, inventory, nil, nil, model, now, nil, nil, false)
	coverage = BuildHostInspectionCoverage(checks)
	if coverage.Skipped != 2 || coverage.Passed != 0 || coverage.Percent != 0 || len(findings) != 0 {
		t.Fatalf("missing data counted healthy: %#v", coverage)
	}
	if err := ApplyHostInspectionCheckResults(report, checks); err != nil {
		t.Fatal(err)
	}
	if report.DataSourceStatus == "ok" || strings.Contains(report.DataFreshnessJSON, `"confidenceLevel":"high"`) {
		t.Fatalf("incomplete report appears healthy: %#v", report)
	}
}

func TestInspectionRulesCurrentResourcesDoNotUsePeaksOrAlerts(t *testing.T) {
	snapshot, host, inventory, model, now := inspectionRulesFixture("resource", "metric", "alert")
	host.CPUUsage = 92
	trend := &HostMetricTrendVO{Range: "24h", Points: []*HostMetricTrendPoint{{CPUUsage: inspectionMetricValue(96), MemoryUsage: inspectionMetricValue(20), DiskUsage: inspectionMetricValue(20)}}}
	alerts := []HostInspectionAlert{{ID: 1, Metric: "cpu_usage", Severity: "critical"}, {ID: 2, Metric: "cpu", Severity: "warning"}}
	checks, findings := evaluateHostInspectionRules(snapshot, host, inventory, trend, alerts, model, now, nil, nil, false)
	cpu := inspectionRuleCheck(t, checks, "cpu_usage")
	if cpu.Status != HostInspectionCheckFailed || cpu.Severity != HostInspectionSeverityHigh || cpu.CurrentValue != "92.00%" {
		t.Fatalf("current CPU was replaced by a peak or alert: %#v", cpu)
	}
	if cpu.Evidence["windowPeak"] != nil || cpu.Evidence["alerts"] != nil || cpu.Evidence["currentValue"] != float64(92) {
		t.Fatalf("historical evidence affected the current check: %#v", cpu.Evidence)
	}
	host.CPUUsage = 20
	checks, _ = evaluateHostInspectionRules(snapshot, host, inventory, trend, alerts, model, now, nil, nil, false)
	if inspectionRuleCheck(t, checks, "cpu_usage").Status != HostInspectionCheckPassed {
		t.Fatal("old peaks or incidents kept a recovered CPU abnormal")
	}
	snapshot.Categories = []string{"resource"}
	host.CPUUsage = 92
	snapshot.Thresholds.CPUWarning, snapshot.Thresholds.CPUHigh = 97, 99
	checks, findings = evaluateHostInspectionRules(snapshot, host, inventory, trend, alerts, model, now, nil, nil, false)
	if inspectionRuleCheck(t, checks, "cpu_usage").Status != HostInspectionCheckPassed || len(findings) != 0 {
		t.Fatalf("custom thresholds ignored: %#v", checks)
	}
}

func TestInspectionRulesDiskIOUsesTheLatestPairedSample(t *testing.T) {
	snapshot, host, inventory, model, now := inspectionRulesFixture("metric", "alert")
	trend := &HostMetricTrendVO{Points: []*HostMetricTrendPoint{
		nil,
		{Timestamp: now.Add(-time.Minute).Unix(), DiskBusyRatio: inspectionMetricValue(99), DiskAwaitSeconds: inspectionMetricValue(.2)},
		{Timestamp: now.Unix(), DiskBusyRatio: inspectionMetricValue(1), DiskAwaitSeconds: inspectionMetricValue(.2)},
	}}
	checks, _ := evaluateHostInspectionRules(snapshot, host, inventory, trend, nil, model, now, nil, nil, false)
	if inspectionRuleCheck(t, checks, "disk_io_pressure").Status != HostInspectionCheckPassed {
		t.Fatal("unrelated peaks created an IO failure")
	}
	trend.Points = append(trend.Points, &HostMetricTrendPoint{Timestamp: now.Add(time.Second).Unix(), DiskBusyRatio: inspectionMetricValue(99), DiskAwaitSeconds: inspectionMetricValue(.2)})
	checks, findings := evaluateHostInspectionRules(snapshot, host, inventory, trend, []HostInspectionAlert{{ID: 1, Metric: "disk_io_await", Severity: "high"}}, model, now, nil, nil, false)
	if inspectionRuleCheck(t, checks, "disk_io_pressure").Status != HostInspectionCheckFailed || len(findings) != 2 {
		t.Fatalf("current IO and alert checks were conflated: %#v", findings)
	}
}

func TestInspectionRulesDiskIOIdleZeroOpsAndWindowLookback(t *testing.T) {
	snapshot, host, inventory, model, now := inspectionRulesFixture("metric")

	// 1. Idle 0-IOPS disk (busy=0%, iops=0, await=nil) should pass as idle rather than skipped
	idleTrend := &HostMetricTrendVO{Points: []*HostMetricTrendPoint{
		{Timestamp: now.Unix(), DiskBusyRatio: inspectionMetricValue(0), DiskIOPS: inspectionMetricValue(0)},
	}}
	checks, findings := evaluateHostInspectionRules(snapshot, host, inventory, idleTrend, nil, model, now, nil, nil, false)
	ioCheck := inspectionRuleCheck(t, checks, "disk_io_pressure")
	if ioCheck.Status != HostInspectionCheckPassed || len(findings) != 0 {
		t.Fatalf("idle zero-ops disk marked %s (%s)", ioCheck.Status, ioCheck.Reason)
	}

	// 2. High-busy wedged disk with 0 completed IOPS and nil await must NOT be falsely passed
	wedgedTrend := &HostMetricTrendVO{Points: []*HostMetricTrendPoint{
		{Timestamp: now.Unix(), DiskBusyRatio: inspectionMetricValue(95), DiskIOPS: inspectionMetricValue(0)},
	}}
	checks, _ = evaluateHostInspectionRules(snapshot, host, inventory, wedgedTrend, nil, model, now, nil, nil, false)
	if got := inspectionRuleCheck(t, checks, "disk_io_pressure"); got.Status != HostInspectionCheckSkipped {
		t.Fatalf("wedged disk unexpectedly evaluated as %s", got.Status)
	}

	// 3. Trailing empty grid tick at now + valid paired sample 60s ago (within 180s maxAge)
	lookbackTrend := &HostMetricTrendVO{Points: []*HostMetricTrendPoint{
		{Timestamp: now.Add(-60 * time.Second).Unix(), DiskBusyRatio: inspectionMetricValue(1.5), DiskAwaitSeconds: inspectionMetricValue(0.004)},
		{Timestamp: now.Unix(), InodeUsage: inspectionMetricValue(0.17)},
	}}
	checks, _ = evaluateHostInspectionRules(snapshot, host, inventory, lookbackTrend, nil, model, now, nil, nil, false)
	if got := inspectionRuleCheck(t, checks, "disk_io_pressure"); got.Status != HostInspectionCheckPassed {
		t.Fatalf("fresh lookback sample within maxAge not used: %+v", got)
	}
}

func TestInspectionCurrentChecksRejectStaleAndFailedLiveCollection(t *testing.T) {
	snapshot, host, inventory, model, now := inspectionRulesFixture("resource", "metric")
	old := now.Add(-time.Hour)
	host.LastCollectAt = &old
	trend := &HostMetricTrendVO{Points: []*HostMetricTrendPoint{{Timestamp: now.Unix(), CPUUsage: inspectionMetricValue(20)}}}
	checks, _ := evaluateHostInspectionRules(snapshot, host, inventory, trend, nil, model, now, nil, nil, false)
	if inspectionRuleCheck(t, checks, "cpu_usage").Status != HostInspectionCheckSkipped {
		t.Fatal("history replaced a stale host sample")
	}
	host.LastCollectAt = &now
	checks, _ = evaluateHostInspectionRules(snapshot, host, inventory, trend, nil, model, now, errors.New("collection failed"), nil, true)
	if inspectionRuleCheck(t, checks, "cpu_usage").Status != HostInspectionCheckSkipped {
		t.Fatal("failed live collection used an older cached value")
	}
}

func TestInspectionManagedResourcesRetainValuesWithoutDuplicateVerdicts(t *testing.T) {
	snapshot, host, inventory, model, now := inspectionRulesFixture("resource")
	host.CPUUsage = 95
	snapshot.MonitorRules = []HostInspectionMonitorRule{{ID: 7, Metric: "cpu_usage", Enabled: true}}
	checks, findings := evaluateHostInspectionRules(snapshot, host, inventory, nil, nil, model, now, nil, nil, false)
	checks, findings = deduplicateInspectionChecks(snapshot, checks, findings)
	cpu := inspectionRuleCheck(t, checks, "cpu_usage")
	coverage := BuildHostInspectionCoverage(checks)
	if !cpu.ObservationOnly || cpu.CurrentValue != "95.00%" || cpu.Threshold != "按主机告警规则" || len(findings) != 0 || coverage.Applicable != 1 || coverage.Passed != 1 {
		t.Fatalf("rule-owned resource was lost or counted twice: %+v %+v %+v", cpu, coverage, findings)
	}
	rows := compactInspectionCheckRows(checks)
	if len(rows) != 2 || rows[0][4] != "按告警规则" {
		t.Fatalf("export lost the observed resource: %+v", rows)
	}
}

func TestInspectionRulesPortIdentityAndCompleteSource(t *testing.T) {
	snapshot, host, inventory, model, now := inspectionRulesFixture("network")
	inventory.ListeningPorts = []AgentPortInfo{{Protocol: "tcp", Port: 6379, ListenAddr: "127.0.0.1"}, {Protocol: "tcp", Port: 6379, ListenAddr: "0.0.0.0"}, {Protocol: "tcp", Port: 6379, ListenAddr: "::"}}
	model.ListeningPortsJSON = encodeInspectionJSON(inventory.ListeningPorts)
	checks, findings := evaluateHostInspectionRules(snapshot, host, inventory, nil, nil, model, now, nil, nil, false)
	port := inspectionRuleCheck(t, checks, "sensitive_port_exposed")
	if port.ResourceKey != "port:tcp:6379" || port.Status != HostInspectionCheckFailed || len(findings) != 1 || len(port.Evidence["listenAddresses"].([]string)) != 3 {
		t.Fatalf("port not grouped: %#v / %d", port, len(findings))
	}
	inventory.ListeningPorts = inventory.ListeningPorts[:1]
	model.ListeningPortsJSON = encodeInspectionJSON(inventory.ListeningPorts)
	checks, _ = evaluateHostInspectionRules(snapshot, host, inventory, nil, nil, model, now, nil, nil, false)
	resolved := inspectionRuleCheck(t, checks, "sensitive_port_exposed")
	if resolved.ResourceKey != port.ResourceKey || resolved.Status != HostInspectionCheckPassed {
		t.Fatalf("address fix lost stable identity: %#v", resolved)
	}
	inventory.ListeningPorts = nil
	for _, raw := range []string{"", "null", "[invalid", "{}", "[1]"} {
		model.ListeningPortsJSON = raw
		checks, _ = evaluateHostInspectionRules(snapshot, host, inventory, nil, nil, model, now, nil, nil, false)
		if inspectionRuleCheck(t, checks, "network_source").Status != HostInspectionCheckSkipped {
			t.Fatalf("incomplete JSON %q proved no listeners", raw)
		}
	}
	model.ListeningPortsJSON = "[]"
	checks, _ = evaluateHostInspectionRules(snapshot, host, inventory, nil, nil, model, now, nil, nil, false)
	if inspectionRuleCheck(t, checks, "network_source").Status != HostInspectionCheckPassed {
		t.Fatal("complete empty listener list is not evidence")
	}
}

func TestInspectionRulesDiskMountRiskIsNotDeductedTwice(t *testing.T) {
	snapshot, host, inventory, model, now := inspectionRulesFixture("disk")
	host.DiskUsage = 94
	inventory.Disks = []collectorDiskVO{{MountPoint: "/", Usage: 94}}
	model.DisksJSON = encodeInspectionJSON(inventory.Disks)
	checks, findings := evaluateHostInspectionRules(snapshot, host, inventory, nil, nil, model, now, nil, nil, false)
	if len(findings) != 1 || findings[0].CheckKey != "mount_usage" {
		t.Fatalf("same disk deducted twice: %#v", findings)
	}
	if _, ok := inspectionRuleCheck(t, checks, "disk_usage").Evidence["mergedInto"]; !ok {
		t.Fatal("aggregate check lacks deduction explanation")
	}
	model.DisksJSON = "null"
	checks, _ = evaluateHostInspectionRules(snapshot, host, inventory, nil, nil, model, now, nil, nil, false)
	if inspectionRuleCheck(t, checks, "mount_usage").Status != HostInspectionCheckSkipped {
		t.Fatal("missing disk inventory treated as not applicable")
	}
}

func TestInspectionRulesLiveSuccessHasExplicitCheckAndQuickDoesNot(t *testing.T) {
	snapshot, host, inventory, model, now := inspectionRulesFixture("connectivity")
	checks, _ := evaluateHostInspectionRules(snapshot, host, inventory, nil, nil, model, now, nil, nil, true)
	if inspectionRuleCheck(t, checks, "live_collect").Status != HostInspectionCheckPassed {
		t.Fatal("live success has no recovery evidence")
	}
	checks, _ = evaluateHostInspectionRules(snapshot, host, inventory, nil, nil, model, now, nil, nil, false)
	for _, c := range checks {
		if c.CheckKey == "live_collect" {
			t.Fatal("quick run inferred live collection success")
		}
	}
}

func TestInspectionRuleCoverageExcludesOnlyNotApplicable(t *testing.T) {
	c := BuildHostInspectionCoverage([]HostInspectionCheckResult{{Status: "passed"}, {Status: "failed"}, {Status: "skipped"}, {Status: "not_applicable"}})
	if c.Total != 4 || c.Applicable != 3 || c.Evaluated != 2 || c.Percent != 66.67 {
		t.Fatalf("coverage = %#v", c)
	}
}

func TestInspectionWorkerUsesImmutableTemplateSnapshot(t *testing.T) {
	repo := newWorkerInspectionRepo(1)
	hostRepo := newFakeScheduleHostRepo()
	hostRepo.hosts[1] = newScheduleTestHost(1, "host-a", "10.0.0.1")
	now := time.Now()
	hostRepo.hosts[1].LastCollectAt, hostRepo.hosts[1].CollectStatus, hostRepo.hosts[1].CPUUsage = &now, CollectStatusOnline, 85
	snapshot := DefaultHostInspectionTemplateSnapshot()
	snapshot.ID, snapshot.Categories, snapshot.Thresholds.CPUWarning, snapshot.Thresholds.CPUHigh = 123, []string{"resource"}, 90, 99
	ApplyHostInspectionTemplateSnapshot(repo.reports[0], snapshot)
	original := repo.reports[0].TemplateSnapshotHash
	uc := &HostInspectionUseCase{repo: repo, hostRepo: hostRepo, inventoryRepo: &capabilityInventoryRepo{}}
	if _, err := uc.RunWorkerOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if repo.reports[0].TemplateSnapshotHash != original || repo.reports[0].HealthScore != 0 || len(repo.findings) != 0 {
		t.Fatalf("worker re-resolved template instead of snapshot: %#v", repo.reports[0])
	}
}
