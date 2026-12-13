package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/internal/conf"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newMockOverviewDB(t *testing.T) (*gorm.DB, sqlmock.Sqlmock) {
	t.Helper()
	sqlDB, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherRegexp))
	if err != nil {
		t.Fatalf("sqlmock.New() error = %v", err)
	}
	mock.MatchExpectationsInOrder(false)
	t.Cleanup(func() { _ = sqlDB.Close() })
	gdb, err := gorm.Open(mysql.New(mysql.Config{
		Conn:                      sqlDB,
		SkipInitializeWithVersion: true,
	}), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("gorm.Open() error = %v", err)
	}
	return gdb, mock
}

func TestOverviewGroupHierarchyAndRecursiveCounts(t *testing.T) {
	groups := []assetbiz.AssetGroup{
		{Model: gorm.Model{ID: 10}, Name: "A机柜", Category: "rack", ParentID: 0},
		{Model: gorm.Model{ID: 11}, Name: "192.168.169.244", Category: "general", ParentID: 10},
		{Model: gorm.Model{ID: 12}, Name: "空机柜", Category: "rack", ParentID: 0},
	}
	groupByID := make(map[uint]*assetbiz.AssetGroup, len(groups))
	children := make(map[uint][]uint)
	for i := range groups {
		g := &groups[i]
		groupByID[g.ID] = g
		children[g.ParentID] = append(children[g.ParentID], g.ID)
	}
	directCounts := map[uint]int{10: 1, 11: 10}

	allOpts := buildOverviewGroupOptions(groups, groupByID, children, directCounts, false)
	if len(allOpts) != 3 {
		t.Fatalf("expected 3 group options for unrestricted admin, got %d", len(allOpts))
	}
	if allOpts[0].ID != 10 || allOpts[0].HostCount != 11 || allOpts[0].PathName != "A机柜" {
		t.Fatalf("unexpected root group option: %+v", allOpts[0])
	}
	if allOpts[1].ID != 11 || allOpts[1].HostCount != 10 || allOpts[1].PathName != "A机柜 / 192.168.169.244" || allOpts[1].Depth != 1 {
		t.Fatalf("unexpected child group option: %+v", allOpts[1])
	}

	restrictedOpts := buildOverviewGroupOptions(groups, groupByID, children, directCounts, true)
	if len(restrictedOpts) != 2 {
		t.Fatalf("expected empty group hidden for restricted user, got %+v", restrictedOpts)
	}

	desc := collectDescendantGroupIDs(10, children)
	if !desc[10] || !desc[11] || desc[12] {
		t.Fatalf("unexpected descendant set: %+v", desc)
	}
}

func TestEvaluateOverviewHostHealthSupportsGatewaySelfHost(t *testing.T) {
	now := time.Now()
	fresh := now.Add(-10 * time.Second)
	stale := now.Add(-2 * time.Minute)
	selfID := uint(102)

	selfHost := &assetbiz.Host{
		Model:          gorm.Model{ID: selfID},
		Name:           "珠海消防-10.42.188.93",
		OSType:         assetbiz.OSTypeWindows,
		ManagementMode: assetbiz.ManagementModeAgent,
		LastCollectAt:  &fresh,
		CPUUsage:       82.5,
		MemoryUsage:    61.0,
		DiskUsage:      45.0,
	}
	onlineGateway := &assetbiz.AgentSiteGateway{
		ID:           3,
		Name:         "zhxf-93",
		Enabled:      true,
		LastSeenAt:   &fresh,
		SelfHostID:   &selfID,
		SelfReportAt: &fresh,
	}
	health, text := evaluateOverviewHostHealth(selfHost, onlineGateway, now)
	if health != "warning" || text != "告警" {
		t.Fatalf("expected online gateway self-host with 82.5%% CPU to be warning, got %s (%s)", health, text)
	}

	offlineGateway := &assetbiz.AgentSiteGateway{
		ID:           3,
		Name:         "zhxf-93",
		Enabled:      true,
		LastSeenAt:   &stale,
		SelfHostID:   &selfID,
		SelfReportAt: &stale,
	}
	offHealth, _ := evaluateOverviewHostHealth(selfHost, offlineGateway, now)
	if offHealth != "offline" {
		t.Fatalf("expected stale gateway self-host to be offline, got %s", offHealth)
	}
}

func TestBuildOverviewHotspotsAndClusterTrend(t *testing.T) {
	now := time.Now()
	fresh := now.Add(-15 * time.Second)
	selfID := uint(102)
	gw := &assetbiz.AgentSiteGateway{
		ID:           3,
		Name:         "zhxf-93",
		Enabled:      true,
		LastSeenAt:   &fresh,
		SelfHostID:   &selfID,
		SelfReportAt: &fresh,
	}
	hosts := []*assetbiz.Host{
		{
			Model:                gorm.Model{ID: 101},
			Name:                 "zhxf-linux-152",
			IP:                   "10.101.167.152",
			OSType:               assetbiz.OSTypeLinux,
			ManagementMode:       assetbiz.ManagementModeAgent,
			AgentID:              "agent-101",
			AgentLastHeartbeatAt: &fresh,
			AgentSiteGatewayID:   3,
			CPUUsage:             40,
			MemoryUsage:          72,
			DiskUsage:            85,
		},
		{
			Model:          gorm.Model{ID: selfID},
			Name:           "珠海消防-10.42.188.93",
			IP:             "10.42.188.93",
			OSType:         assetbiz.OSTypeWindows,
			ManagementMode: assetbiz.ManagementModeAgent,
			DesktopEnabled: true,
			LastCollectAt:  &fresh,
			CPUUsage:       65,
			MemoryUsage:    55,
			DiskUsage:      50,
		},
	}

	t1 := now.Add(-4 * time.Minute).Unix()
	t2 := now.Add(-2 * time.Minute).Unix()
	prom := overviewPromTelemetry{
		status:         OverviewDatasourceStatus{Configured: true, Available: true},
		cpuInstant:     map[uint]float64{101: 91.4, 102: 66.2},
		memInstant:     map[uint]float64{101: 73.5, 102: 58.0},
		load1Instant:   map[uint]float64{101: 3.45},
		diskBusyPct:    map[uint]float64{101: 88.2},
		diskAwaitMs:    map[uint]float64{101: 54.6},
		netRxBytesPerS: map[uint]float64{101: 12 * 1024 * 1024},
		netTxBytesPerS: map[uint]float64{101: 4 * 1024 * 1024},
		cpuSeries: map[uint][]prometheusSample{
			101: {{Timestamp: t1, Value: 80}, {Timestamp: t2, Value: 91.4}},
			102: {{Timestamp: t1, Value: 60}, {Timestamp: t2, Value: 66.2}},
		},
		memSeries: map[uint][]prometheusSample{
			101: {{Timestamp: t1, Value: 70}, {Timestamp: t2, Value: 73.5}},
			102: {{Timestamp: t1, Value: 50}, {Timestamp: t2, Value: 58.0}},
		},
	}

	hotspots := buildOverviewHotspots(
		hosts,
		now,
		prom,
		map[uint]int{101: 2},
		map[uint]*assetbiz.AgentSiteGateway{3: gw},
		map[uint]*assetbiz.AssetGroup{},
		map[uint]*assetbiz.Host{101: hosts[0], selfID: hosts[1]},
		func(h *assetbiz.Host) uint {
			if h.ID == selfID {
				return 3
			}
			return h.AgentSiteGatewayID
		},
		func(h *assetbiz.Host) *assetbiz.AgentSiteGateway {
			if h.ID == selfID {
				return gw
			}
			return nil
		},
		OverviewActor{CanHostManage: true},
	)

	if len(hotspots.CPU) != 2 || hotspots.CPU[0].HostID != 101 || hotspots.CPU[0].Severity != "critical" {
		t.Fatalf("unexpected CPU hotspots: %+v", hotspots.CPU)
	}
	if !hotspots.CPU[0].CanOpenTerminal || hotspots.CPU[0].CanOpenDesktop {
		t.Fatalf("expected linux host terminal capability true, got %+v", hotspots.CPU[0])
	}
	if !hotspots.CPU[1].CanOpenDesktop || hotspots.CPU[1].CanOpenTerminal {
		t.Fatalf("expected windows self-host desktop capability true, got %+v", hotspots.CPU[1])
	}
	if hotspots.CPU[1].RoleTag != "网关本机" {
		t.Fatalf("expected gateway self-host RoleTag=网关本机, got %q", hotspots.CPU[1].RoleTag)
	}
	if len(hotspots.DiskIO) != 1 || hotspots.DiskIO[0].SecondaryValue != "54.6 ms" || hotspots.DiskIO[0].Severity != "critical" {
		t.Fatalf("unexpected DiskIO hotspot: %+v", hotspots.DiskIO)
	}
	if len(hotspots.Network) != 1 || hotspots.Network[0].Percent != 100 {
		t.Fatalf("unexpected Network hotspot: %+v", hotspots.Network)
	}

	trend := buildOverviewClusterTrend(resolveOverviewRange("1h"), hosts, prom)
	if trend.Source != "prometheus" || len(trend.Points) != 2 {
		t.Fatalf("unexpected cluster trend: %+v", trend)
	}
	if *trend.Points[0].CPUAvg != 70 || *trend.Points[0].CPUMax != 80 {
		t.Fatalf("unexpected first point CPU avg/max: %+v", trend.Points[0])
	}
}

func TestOverviewServiceCacheSingleflightAndPrometheusDegradation(t *testing.T) {
	now := time.Now()
	fresh := now.Add(-10 * time.Second)

	var promHits atomic.Int32
	var failProm atomic.Bool
	promSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		promHits.Add(1)
		if failProm.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("unavailable"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if strings.HasPrefix(r.URL.Path, "/api/v1/query_range") {
			_, _ = fmt.Fprintf(w, `{"status":"success","data":{"resultType":"matrix","result":[{"metric":{"host_id":"101"},"values":[[%d,"62.5"],[%d,"68.0"]]}]}}`,
				now.Add(-4*time.Minute).Unix(), now.Unix())
			return
		}
		q := r.URL.Query().Get("query")
		if strings.Contains(q, `job="opshub_agent"`) {
			_, _ = fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"host_id":"101","opshub_gateway_id":"3"},"value":[%d,"1"]}]}}`, now.Unix())
			return
		}
		_, _ = fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"host_id":"101"},"value":[%d,"68.0"]}]}}`, now.Unix())
	}))
	defer promSrv.Close()

	db, mock := newMockOverviewDB(t)
	seedExpectations := func() {
		mock.ExpectQuery("SELECT \\* FROM `hosts`").WillReturnRows(
			sqlmock.NewRows([]string{
				"id", "name", "group_id", "os_type", "ip", "management_mode", "agent_id",
				"agent_last_heartbeat_at", "agent_site_gateway_id", "cpu_usage", "memory_usage", "disk_usage", "status",
			}).AddRow(101, "zhxf-agent-1", 10, "linux", "10.101.167.152", "agent", "ag-101", fresh, 3, 45.0, 52.0, 61.0, 1).
				AddRow(102, "zhxf-gw-self", 10, "windows", "10.42.188.93", "agent", "", nil, 0, 32.0, 48.0, 40.0, 1),
		)
		mock.ExpectQuery("SELECT \\* FROM `asset_groups`").WillReturnRows(
			sqlmock.NewRows([]string{"id", "name", "code", "category", "parent_id", "sort", "status"}).
				AddRow(10, "珠海消防", "zhxf", "site", 0, 1, 1),
		)
		mock.ExpectQuery("SELECT \\* FROM `asset_agent_site_gateways`").WillReturnRows(
			sqlmock.NewRows([]string{"id", "name", "url", "enabled", "last_seen_at", "version", "self_host_id", "default_group_id", "self_report_at", "created_at"}).
				AddRow(3, "zhxf-93", "https://10.42.188.93:443", true, fresh, "0.1.2", 102, 10, fresh, now.Add(-24*time.Hour)),
		)
		mock.ExpectQuery("SELECT \\* FROM `alert_incidents`").WillReturnRows(
			sqlmock.NewRows([]string{"id", "rule_id", "host_id", "resource_name", "resource_target", "metric", "severity", "status", "current_value", "threshold_value", "starts_at", "created_at"}).
				AddRow(501, 1, 101, "zhxf-agent-1", "10.101.167.152", "cpu_usage", "critical", "firing", 92.3, 85.0, now.Add(-5*time.Minute), now.Add(-5*time.Minute)),
		)
		mock.ExpectQuery("SELECT host_id, COUNT\\(\\*\\) AS count FROM `alert_incidents`").WillReturnRows(
			sqlmock.NewRows([]string{"host_id", "count"}).AddRow(101, 1),
		)
	}

	svc := NewMonitorOverviewServiceWithPrometheus(db, conf.PrometheusConfig{
		Enabled:             true,
		BaseURL:             promSrv.URL,
		QueryTimeoutSeconds: 2,
	})
	svc.nowFunc = func() time.Time { return now }

	actor := OverviewActor{
		UserID:            1,
		IsPlatformAdmin:   true,
		CanManageAllHosts: true,
		CanOverview:       true,
		CanHosts:          true,
		CanHostAlerts:     true,
		CanHostManage:     true,
		CanSiteGateways:   true,
	}

	seedExpectations()
	res1, err := svc.GetOverview(context.Background(), actor, OverviewQuery{
		ScopeType: OverviewScopeSite,
		ScopeID:   3,
		Range:     OverviewRange1H,
	})
	if err != nil {
		t.Fatalf("GetOverview() unexpected error: %v", err)
	}
	// Both bound host 101 AND gateway self-host 102 must be included in site 3!
	if res1.Pulse.MonitoredHosts != 2 || res1.Pulse.OfflineHosts != 0 {
		t.Fatalf("expected 2 online monitored hosts (agent + self-host) in site 3, got %+v", res1.Pulse)
	}
	if !res1.PrometheusStatus.Available || res1.PrometheusStatus.Degraded {
		t.Fatalf("expected prometheus status available, got %+v", res1.PrometheusStatus)
	}
	if len(res1.SiteMatrix) != 1 || res1.SiteMatrix[0].MetricsStatus != "up" || res1.SiteMatrix[0].FiringAlerts != 1 {
		t.Fatalf("unexpected site matrix card: %+v", res1.SiteMatrix)
	}
	if res1.Pulse.ActiveAlertTotal != 1 || len(res1.ActiveIncidents) != 1 || !res1.ActiveIncidents[0].CanAck {
		t.Fatalf("unexpected active incidents: %+v", res1.ActiveIncidents)
	}

	hitsAfterFirst := promHits.Load()
	if hitsAfterFirst == 0 {
		t.Fatal("expected Prometheus queries on cold request")
	}

	// Second call within 10s TTL must hit cache without touching Prometheus or DB.
	res2, err := svc.GetOverview(context.Background(), actor, OverviewQuery{
		ScopeType: OverviewScopeSite,
		ScopeID:   3,
		Range:     OverviewRange1H,
	})
	if err != nil || res2 == nil {
		t.Fatalf("cached GetOverview() failed: %v", err)
	}
	if promHits.Load() != hitsAfterFirst {
		t.Fatalf("expected cache hit without new Prometheus calls, hits went from %d to %d", hitsAfterFirst, promHits.Load())
	}

	// Simulate Prometheus outage + manual Refresh=true: must degrade gracefully without returning 500!
	failProm.Store(true)
	seedExpectations()
	res3, err := svc.GetOverview(context.Background(), actor, OverviewQuery{
		ScopeType: OverviewScopeSite,
		ScopeID:   3,
		Range:     OverviewRange1H,
		Refresh:   true,
	})
	if err != nil {
		t.Fatalf("GetOverview() should degrade gracefully when Prometheus fails, got error: %v", err)
	}
	if !res3.PrometheusStatus.Degraded || res3.PrometheusStatus.Available {
		t.Fatalf("expected degraded Prometheus status, got %+v", res3.PrometheusStatus)
	}
	if len(res3.Hotspots.CPU) != 2 || res3.Hotspots.CPU[0].Value != 45.0 {
		t.Fatalf("expected snapshot fallback CPU hotspot=45.0, got %+v", res3.Hotspots.CPU)
	}
}

func TestGetPulseReportsDegradedWhenAlertQueryFails(t *testing.T) {
	db, mock := newMockOverviewDB(t)
	mock.ExpectQuery("SELECT \\* FROM `hosts`").WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectQuery("SELECT \\* FROM `asset_agent_site_gateways`").WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectQuery("SELECT severity, COUNT\\(\\*\\) AS count FROM `alert_incidents`").WillReturnError(fmt.Errorf("db timeout"))

	svc := NewMonitorOverviewService(db)
	pulse, err := svc.GetPulse(context.Background(), OverviewActor{
		UserID:          1,
		IsPlatformAdmin: true,
		CanOverview:     true,
		CanHostAlerts:   true,
	})
	if err != nil {
		t.Fatalf("GetPulse() returned unexpected error: %v", err)
	}
	if !pulse.DataIncomplete || pulse.Posture == "healthy" || pulse.HealthScore == 100 {
		t.Fatalf("expected degraded incomplete pulse instead of 100 healthy, got %+v", pulse)
	}
}

func TestOverviewCacheKeyIncludesHostInspectionAndTargetSanitizerStripsQuery(t *testing.T) {
	svc := &MonitorOverviewService{}
	q := OverviewQuery{ScopeType: OverviewScopeAll, Range: OverviewRange1H}
	k1 := svc.cacheKey(OverviewActor{UserID: 9, CanHostInspection: false}, q)
	k2 := svc.cacheKey(OverviewActor{UserID: 9, CanHostInspection: true}, q)
	if k1 == k2 {
		t.Fatalf("expected cacheKey to differ when CanHostInspection changes: %s", k1)
	}

	got := availabilitySafeTarget("https://user:pass@probe.example.com:8443/healthz?token=secret123#frag")
	if got != "https://probe.example.com:8443/healthz" {
		t.Fatalf("expected query, userinfo, and fragment to be stripped, got %q", got)
	}
}

func TestExtractCriticalDiskMountAndOfflineTopologyHotspots(t *testing.T) {
	disksJSON := `[
		{"mountPoint":"/run","fstype":"tmpfs","total":8589934592,"free":100000,"usage":99.1},
		{"mountPoint":"/var/lib/docker/overlay2/abc","fstype":"overlay","total":107374182400,"free":5368709120,"usage":95.0},
		{"mountPoint":"/","fstype":"ext4","total":53687091200,"free":26843545600,"usage":50.0},
		{"mountPoint":"/data/mysql","fstype":"xfs","total":214748364800,"free":16320875724,"usage":92.4}
	]`
	mp, usage, ro, freeB, hasFree := extractCriticalDiskMount(disksJSON)
	if mp != "/data/mysql" || usage != 92.4 || ro || !hasFree || freeB != 16320875724 {
		t.Fatalf("unexpected critical disk mount: mp=%q usage=%v ro=%v free=%d hasFree=%v", mp, usage, ro, freeB, hasFree)
	}

	roJSON := `[
		{"mountPoint":"/data","fstype":"ext4","total":107374182400,"free":53687091200,"usage":50.0,"readOnly":true},
		{"mountPoint":"/logs","fstype":"ext4","total":107374182400,"free":10737418240,"usage":90.0,"readOnly":false}
	]`
	mpRo, _, isRo, _, _ := extractCriticalDiskMount(roJSON)
	if mpRo != "/data" || !isRo {
		t.Fatalf("expected read-only mount prioritized over high-usage RW mount, got mp=%q ro=%v", mpRo, isRo)
	}

	now := time.Now()
	fresh := now.Add(-15 * time.Second)
	staleRecent := now.Add(-4 * time.Minute)
	staleOld := now.Add(-3 * time.Hour)
	hosts := []*assetbiz.Host{
		{
			Model:                gorm.Model{ID: 201},
			Name:                 "esxi-rack-a",
			IP:                   "192.168.169.244",
			OSType:               assetbiz.OSTypeLinux,
			HostRole:             assetbiz.HostRoleHypervisor,
			HypervisorType:       assetbiz.HypervisorTypeESXi,
			ManagementMode:       assetbiz.ManagementModeAgent,
			AgentID:              "ag-201",
			AgentLastHeartbeatAt: &fresh,
			CPUUsage:             35,
		},
		{
			Model:                gorm.Model{ID: 202},
			Name:                 "vm-order-api",
			IP:                   "192.168.169.251",
			OSType:               assetbiz.OSTypeLinux,
			MachineType:          assetbiz.HostMachineTypeVirtual,
			ParentHostID:         201,
			ManagementMode:       assetbiz.ManagementModeAgent,
			AgentID:              "ag-202",
			AgentLastHeartbeatAt: &staleRecent,
			AgentLastError:       "dial tcp 192.168.169.251:19100: i/o timeout",
			Status:               0,
		},
		{
			Model:                gorm.Model{ID: 203},
			Name:                 "vm-legacy-batch",
			IP:                   "192.168.169.252",
			OSType:               assetbiz.OSTypeLinux,
			MachineType:          assetbiz.HostMachineTypeVirtual,
			ManagementMode:       assetbiz.ManagementModeAgent,
			AgentID:              "ag-203",
			AgentLastHeartbeatAt: &staleOld,
			Status:               0,
		},
	}
	hostByID := map[uint]*assetbiz.Host{201: hosts[0], 202: hosts[1], 203: hosts[2]}
	hotspots := buildOverviewHotspots(
		hosts,
		now,
		overviewPromTelemetry{},
		map[uint]int{},
		map[uint]*assetbiz.AgentSiteGateway{},
		map[uint]*assetbiz.AssetGroup{},
		hostByID,
		func(h *assetbiz.Host) uint { return h.AgentSiteGatewayID },
		func(*assetbiz.Host) *assetbiz.AgentSiteGateway { return nil },
		OverviewActor{CanHostManage: true},
	)
	if len(hotspots.CPU) != 1 || hotspots.CPU[0].RoleTag != "ESXI 宿主机" {
		t.Fatalf("expected online hypervisor RoleTag='ESXI 宿主机', got %+v", hotspots.CPU)
	}
	if len(hotspots.Offline) != 2 {
		t.Fatalf("expected 2 offline hosts, got %+v", hotspots.Offline)
	}
	if hotspots.Offline[0].HostID != 202 || hotspots.Offline[0].RoleTag != "VM" || hotspots.Offline[0].ParentHostName != "esxi-rack-a" {
		t.Fatalf("expected most recently dropped VM first with ParentHostName='esxi-rack-a', got %+v", hotspots.Offline[0])
	}
}

func TestCollectKubernetesTelemetryAggregatesClustersAndAlerts(t *testing.T) {
	now := time.Now()
	db, mock := newMockOverviewDB(t)
	mock.ExpectQuery("SELECT id, name, alias, version, status, node_count, pod_count FROM `k8s_clusters`").WillReturnRows(
		sqlmock.NewRows([]string{"id", "name", "alias", "version", "status", "node_count", "pod_count"}).
			AddRow(1, "prod-k8s", "生产容器集群", "v1.29.2", 1, 6, 84).
			AddRow(2, "edge-k8s", "边缘集群", "v1.28.4", 2, 3, 21),
	)
	mock.ExpectQuery("SELECT .* FROM k8s_alert_states AS s INNER JOIN k8s_alert_rules r").WillReturnRows(
		sqlmock.NewRows([]string{
			"id", "rule_id", "cluster_id", "resource_type", "namespace", "kind", "resource_name",
			"metric", "last_value", "threshold_value", "first_triggered_at", "last_triggered_at",
			"message", "created_at", "rule_name", "rule_severity",
		}).AddRow(
			91, 11, 1, "kubernetes_workload", "payment", "Deployment", "pay-core",
			"unavailable_replicas", 2.0, 0.0, now.Add(-8*time.Minute), now.Add(-1*time.Minute),
			"Deployment pay-core 存在 2 个不可用副本", now.Add(-8*time.Minute), "工作负载副本不可用", "critical",
		),
	)

	svc := NewMonitorOverviewService(db)
	domain, incidents := svc.collectKubernetesTelemetry(context.Background(), now, OverviewActor{
		UserID:          1,
		IsPlatformAdmin: true,
		CanKubernetes:   true,
	}, OverviewScopeAll)

	if !domain.Authorized || !domain.Configured || domain.TotalClusters != 2 || domain.HealthyClusters != 1 || domain.AbnormalClusters != 1 {
		t.Fatalf("unexpected k8s domain counts: %+v", domain)
	}
	if domain.TotalNodes != 9 || domain.TotalPods != 105 || domain.FiringAlerts != 1 {
		t.Fatalf("unexpected k8s node/pod/alert totals: %+v", domain)
	}
	if len(incidents) != 2 {
		t.Fatalf("expected 2 k8s incidents (1 unreachable cluster + 1 firing alert), got %+v", incidents)
	}
	if incidents[0].JumpPath != "/kubernetes/clusters" || incidents[1].JumpPath != "/kubernetes/applications" || incidents[1].JumpQuery["namespace"] != "payment" {
		t.Fatalf("unexpected k8s incident jump paths: %+v", incidents)
	}
}
