package database

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

func TestCollectionEventsMergeFailuresAndRecordRecovery(t *testing.T) {
	start := time.Unix(100, 0)
	samples := []InstancePerformanceSample{
		{SampledAt: start.Add(-time.Second), Status: performanceSampleFailed},
		{SampledAt: start, Status: InstancePerformanceOK},
		{SampledAt: start.Add(10 * time.Second), Status: performanceUnreachable},
		{SampledAt: start.Add(20 * time.Second), Status: performanceSampleFailed},
		{SampledAt: start.Add(30 * time.Second), Status: InstancePerformanceOK},
		{SampledAt: start.Add(40 * time.Second), Status: performanceUnreachable},
	}
	now := start.Add(60 * time.Second)
	events := instanceCollectionEvents(samples, start, &InstancePerformanceResult{To: now})
	if len(events) != 2 || events[0].DurationSeconds != 20 || events[0].RecoveredAt == nil || !events[0].RecoveredAt.Equal(samples[4].SampledAt) {
		t.Fatalf("unexpected recovery history: %+v", events)
	}
	if events[1].RecoveredAt != nil || events[1].DurationSeconds != 20 {
		t.Fatalf("unexpected ongoing event: %+v", events[1])
	}
}

func TestBuildMonitoringMetricsAndSubHealthRiskEvaluation(t *testing.T) {
	conns := 184.0
	tps := 312.5
	hits := 99.2
	deadlocks := uint64(2)
	pgLatest := &InstancePerformanceLatest{
		At:             time.Now(),
		Version:        "15.6",
		LatencyMs:      4.2,
		MaxConnections: 200,
		Role:           "primary",
		Values: &InstancePerformanceValues{
			Connections:    &conns,
			TransactionsPS: &tps,
			HitsPercent:    &hits,
			DeadlocksDelta: &deadlocks,
		},
	}
	pgRow := DatabaseMonitoringInstance{
		ID:       1,
		Name:     "prod-pg",
		Engine:   DBTypePostgreSQL,
		Category: "relational",
		Status:   InstancePerformanceOK,
		Metrics:  buildMonitoringMetricsFromLatest(DBTypePostgreSQL, pgLatest),
	}
	evaluateMiddlewareRisk(&pgRow)
	if pgRow.HealthLevel != "critical" {
		t.Fatalf("expected critical health for 92%% connections + deadlocks, got %s (%v)", pgRow.HealthLevel, pgRow.RiskReasons)
	}
	if pgRow.Metrics.ConnectionUsagePct == nil || *pgRow.Metrics.ConnectionUsagePct != 92 {
		t.Fatalf("expected 92%% connection usage, got %+v", pgRow.Metrics)
	}
	if pgRow.Metrics.ThroughputUnit != "TPS" || *pgRow.Metrics.ThroughputPS != 312.5 {
		t.Fatalf("expected 312.5 TPS, got %+v", pgRow.Metrics)
	}

	usedMem := float64(7 * 1024 * 1024 * 1024)
	maxMem := float64(8 * 1024 * 1024 * 1024)
	ops := 4820.0
	evicted := uint64(15)
	redisLatest := &InstancePerformanceLatest{
		At:           time.Now(),
		Version:      "7.2.4",
		LatencyMs:    1.1,
		Mode:         "cluster",
		PrimaryCount: 3,
		Values: &InstancePerformanceValues{
			OpsPerSecond:    &ops,
			UsedMemoryBytes: &usedMem,
			MaxMemoryBytes:  &maxMem,
			EvictedDelta:    &evicted,
		},
	}
	redisRow := DatabaseMonitoringInstance{
		ID:       2,
		Name:     "prod-redis",
		Engine:   DBTypeRedis,
		Category: "cache",
		Status:   InstancePerformanceOK,
		RoleText: formatMiddlewareRoleText(DBTypeRedis, "master", "cluster", 3),
		Metrics:  buildMonitoringMetricsFromLatest(DBTypeRedis, redisLatest),
	}
	evaluateMiddlewareRisk(&redisRow)
	if redisRow.RoleText != "Cluster (3主)" {
		t.Fatalf("unexpected redis RoleText: %q", redisRow.RoleText)
	}
	if redisRow.HealthLevel != "warning" || len(redisRow.RiskReasons) < 2 {
		t.Fatalf("expected warning health with memory + eviction reasons, got %s (%v)", redisRow.HealthLevel, redisRow.RiskReasons)
	}
}

func TestSearchMonitoringSnapshotAndDiagnosisMetrics(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/_cluster/health":
			_, _ = w.Write([]byte(`{"cluster_name":"opshub-es","status":"yellow","number_of_nodes":3,"number_of_data_nodes":3,"active_shards":42,"unassigned_shards":4}`))
		case "/":
			_, _ = w.Write([]byte(`{"cluster_name":"opshub-es","version":{"number":"8.12.2"}}`))
		case "/_cat/indices":
			_, _ = w.Write([]byte(`[{"docs.count":"120500","store.size":"1073741824"}]`))
		case "/_cat/nodes":
			_, _ = w.Write([]byte(`[{"heap.percent":"68","cpu":"24"}]`))
		case "/_tasks":
			_, _ = w.Write([]byte(`{"nodes":{"n1":{"name":"es-node-1","ip":"10.0.0.9","tasks":{"n1:99":{"id":99,"action":"indices:data/read/search","description":"indices[logs-*]","running_time_in_nanos":3000000000,"cancellable":true}}}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse server url: %v", err)
	}
	port, _ := strconv.Atoi(u.Port())
	inst := &DatabaseInstance{
		Name:   "ids-service-dev-es",
		DBType: DBTypeElasticsearch,
		Host:   u.Hostname(),
		Port:   port,
		Status: DatabaseInstanceStatusEnabled,
	}

	clear(searchSnapshotCache)
	uc := &UseCase{}
	now := time.Now()
	row1, err := uc.monitoringInstance(context.Background(), inst, DatabaseMonitoringAccess{InstanceMetrics: true, Topology: true}, now)
	if err != nil {
		t.Fatalf("monitoringInstance(es) error: %v", err)
	}
	if row1.Status != InstancePerformanceOK || row1.Version != "8.12.2" || row1.RoleText != "YELLOW" {
		t.Fatalf("unexpected ES monitoring row: %+v", row1)
	}
	if row1.HealthLevel != "warning" || row1.Metrics == nil || *row1.Metrics.ActiveShards != 42 || *row1.Metrics.UnassignedShards != 4 {
		t.Fatalf("unexpected ES risk/metrics: level=%s reasons=%v metrics=%+v", row1.HealthLevel, row1.RiskReasons, row1.Metrics)
	}

	hitsAfterFirst := hits.Load()
	_, err = uc.monitoringInstance(context.Background(), inst, DatabaseMonitoringAccess{InstanceMetrics: true}, now.Add(5*time.Second))
	if err != nil {
		t.Fatalf("cached monitoringInstance(es) error: %v", err)
	}
	if hits.Load() != hitsAfterFirst {
		t.Fatalf("expected ES snapshot cache hit, HTTP hits went from %d to %d", hitsAfterFirst, hits.Load())
	}

	cards, err := collectDatabaseMetrics(context.Background(), inst, &ConnectionCredential{})
	if err != nil || len(cards) != 6 || cards[0].Value != "YELLOW" {
		t.Fatalf("unexpected ES diagnosis cards: err=%v cards=%+v", err, cards)
	}
	tasks, err := collectDatabaseSessions(context.Background(), inst, &ConnectionCredential{}, 10)
	if err != nil || len(tasks) != 1 || tasks[0].DurationSeconds != 3 {
		t.Fatalf("unexpected ES active tasks: err=%v tasks=%+v", err, tasks)
	}
}
