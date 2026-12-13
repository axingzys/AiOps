package database

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentdb"
	"gorm.io/gorm"
)

type DatabaseMonitoringMetrics struct {
	LatencyMs          *float64 `json:"latencyMs,omitempty"`
	UptimeSeconds      *uint64  `json:"uptimeSeconds,omitempty"`
	Connections        *float64 `json:"connections,omitempty"`
	MaxConnections     *uint64  `json:"maxConnections,omitempty"`
	ConnectionUsagePct *float64 `json:"connectionUsagePercent,omitempty"`
	ActiveSessions     *float64 `json:"activeSessions,omitempty"`
	BlockedClients     *float64 `json:"blockedClients,omitempty"`
	ThroughputPS       *float64 `json:"throughputPerSecond,omitempty"`
	ThroughputUnit     string   `json:"throughputUnit,omitempty"`
	HitRatePct         *float64 `json:"hitRatePercent,omitempty"`
	SlowQueriesDelta   *uint64  `json:"slowQueriesDelta,omitempty"`
	SlowQueriesTotal   *uint64  `json:"slowQueriesTotal,omitempty"`
	DeadlocksDelta     *uint64  `json:"deadlocksDelta,omitempty"`
	UsedMemoryBytes    *float64 `json:"usedMemoryBytes,omitempty"`
	MaxMemoryBytes     *float64 `json:"maxMemoryBytes,omitempty"`
	MemoryUsagePct     *float64 `json:"memoryUsagePercent,omitempty"`
	MemoryUnlimited    bool     `json:"memoryUnlimited,omitempty"`
	KeysCount          *float64 `json:"keysCount,omitempty"`
	EvictedDelta       *uint64  `json:"evictedDelta,omitempty"`
	ClusterStatus      string   `json:"clusterStatus,omitempty"`
	NodeCount          *int     `json:"nodeCount,omitempty"`
	ActiveShards       *int     `json:"activeShards,omitempty"`
	UnassignedShards   *int     `json:"unassignedShards,omitempty"`
	DocCount           *int64   `json:"docCount,omitempty"`
}

type DatabaseMonitoringHostBrief struct {
	HostID       uint    `json:"hostId"`
	Name         string  `json:"name"`
	IP           string  `json:"ip"`
	OSType       string  `json:"osType"`
	Online       bool    `json:"online"`
	HealthStatus string  `json:"healthStatus"`
	CPUUsage     float64 `json:"cpuUsage"`
	MemoryUsage  float64 `json:"memoryUsage"`
	DiskUsage    float64 `json:"diskUsage"`
}

type DatabaseMonitoringInstance struct {
	ID                    uint                         `json:"id"`
	Name                  string                       `json:"name"`
	HostIP                string                       `json:"hostIp,omitempty"`
	AgentHostID           uint                         `json:"agentHostId,omitempty"`
	Endpoint              string                       `json:"endpoint"`
	Engine                string                       `json:"engine"`
	EngineName            string                       `json:"engineName"`
	Category              string                       `json:"category"`
	CategoryText          string                       `json:"categoryText"`
	Environment           string                       `json:"environment"`
	BusinessSystem        string                       `json:"businessSystem,omitempty"`
	Owner                 string                       `json:"owner,omitempty"`
	Version               string                       `json:"version,omitempty"`
	Role                  string                       `json:"role,omitempty"`
	RoleText              string                       `json:"roleText,omitempty"`
	Collector             string                       `json:"collector,omitempty"`
	IntervalSeconds       int                          `json:"intervalSeconds,omitempty"`
	PerformanceSupported  bool                         `json:"performanceSupported"`
	TopologySupported     bool                         `json:"topologySupported"`
	CanConfigure          bool                         `json:"canConfigure"`
	CanViewTopology       bool                         `json:"canViewTopology"`
	CanViewCapacity       bool                         `json:"canViewCapacity"`
	Status                string                       `json:"status"`
	HealthLevel           string                       `json:"healthLevel"`
	HealthText            string                       `json:"healthText"`
	RiskReasons           []string                     `json:"riskReasons,omitempty"`
	LastSuccessAt         *time.Time                   `json:"lastSuccessAt,omitempty"`
	LastAttemptAt         *time.Time                   `json:"lastAttemptAt,omitempty"`
	ReplicationHealth     string                       `json:"replicationHealth,omitempty"`
	ReplicationLagSeconds *int64                       `json:"replicationLagSeconds,omitempty"`
	CapacitySizeBytes     *int64                       `json:"capacitySizeBytes,omitempty"`
	CapacitySizeText      string                       `json:"capacitySizeText,omitempty"`
	Metrics               *DatabaseMonitoringMetrics   `json:"metrics,omitempty"`
	Host                  *DatabaseMonitoringHostBrief `json:"host,omitempty"`
}

type DatabaseMonitoringAccess struct {
	InstanceMetrics bool
	Replication     bool
	Topology        bool
	Capacity        bool
	CanConfigure    bool
}

type searchMonitoringSnapshot struct {
	Status           string
	Version          string
	ClusterName      string
	ClusterStatus    string
	NodeCount        int
	ActiveShards     int
	UnassignedShards int
	LatencyMs        float64
	CheckedAt        time.Time
}

type cachedSearchSnapshotEntry struct {
	expiresAt time.Time
	snapshot  searchMonitoringSnapshot
}

var (
	searchSnapshotMu    sync.Mutex
	searchSnapshotCache = make(map[string]cachedSearchSnapshotEntry)
)

const (
	searchSnapshotCacheTTL = 25 * time.Second
	searchSnapshotMaxItems = 256
	searchSnapshotTimeout  = 2500 * time.Millisecond
)

func classifyMiddlewareCategory(engine string) (string, string) {
	switch engine {
	case DBTypeRedis:
		return "cache", "缓存与 KV"
	case DBTypeElasticsearch, DBTypeOpenSearch:
		return "search", "搜索引擎"
	case DBTypeMongoDB:
		return "document", "文档存储"
	default:
		return "relational", "关系型数据库"
	}
}

func supportsMiddlewareTopology(engine string) bool {
	switch engine {
	case DBTypeMySQL, DBTypeMariaDB, DBTypePostgreSQL, DBTypeRedis, DBTypeMongoDB, DBTypeElasticsearch, DBTypeOpenSearch:
		return true
	default:
		return false
	}
}

func formatMiddlewareRoleText(engine, role, mode string, primaryCount int) string {
	r := strings.ToLower(strings.TrimSpace(role))
	m := strings.ToLower(strings.TrimSpace(mode))
	if engine == DBTypeRedis {
		if m == "cluster" {
			if primaryCount > 0 {
				return fmt.Sprintf("Cluster (%d主)", primaryCount)
			}
			return "Cluster"
		}
		if m == "sentinel" {
			return "哨兵主从"
		}
	}
	switch r {
	case "primary", "master":
		return "主节点"
	case "replica", "slave", "standby":
		return "从节点"
	case "standalone":
		return "单机"
	default:
		return ""
	}
}

func formatMonitoringBytes(b int64) string {
	if b <= 0 {
		return "0 B"
	}
	units := []string{"B", "KiB", "MiB", "GiB", "TiB"}
	val := float64(b)
	idx := 0
	for val >= 1024 && idx < len(units)-1 {
		val /= 1024
		idx++
	}
	if val >= 10 || idx == 0 {
		return fmt.Sprintf("%.1f %s", val, units[idx])
	}
	return fmt.Sprintf("%.2f %s", val, units[idx])
}

func roundMonitoringPct(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	return math.Round(v*10) / 10
}

// ListMonitoringInstances uses platform snapshots (and bounded short-TTL search health cache)
// so refreshing the list remains fast and safe.
func (uc *UseCase) ListMonitoringInstances(ctx context.Context, req DatabaseInstanceListRequest, access func(*DatabaseInstance) (DatabaseMonitoringAccess, error)) ([]DatabaseMonitoringInstance, error) {
	rows := make([]DatabaseMonitoringInstance, 0)
	now := time.Now()
	req.PageSize = 200
	for req.Page = 1; ; req.Page++ {
		instances, total, err := uc.instanceRepo.List(ctx, &req)
		if err != nil {
			return nil, err
		}
		for _, instance := range instances {
			permissions, err := access(instance)
			if err != nil {
				return nil, err
			}
			row, err := uc.monitoringInstance(ctx, instance, permissions, now)
			if err != nil {
				return nil, err
			}
			rows = append(rows, row)
		}
		if len(instances) == 0 || int64(req.Page*req.PageSize) >= total {
			return rows, nil
		}
	}
}

func (uc *UseCase) monitoringInstance(ctx context.Context, instance *DatabaseInstance, access DatabaseMonitoringAccess, now time.Time) (DatabaseMonitoringInstance, error) {
	engine := normalizeDBType(instance.DBType)
	cat, catText := classifyMiddlewareCategory(engine)
	perfSupported := agentdb.EngineSupported(engine)
	topoSupported := supportsMiddlewareTopology(engine)

	row := DatabaseMonitoringInstance{
		ID:                   instance.ID,
		Name:                 instance.Name,
		HostIP:               strings.TrimSpace(instance.Host),
		Endpoint:             fmt.Sprintf("%s:%d", instance.Host, instance.Port),
		Engine:               engine,
		EngineName:           DBTypeText(engine),
		Category:             cat,
		CategoryText:         catText,
		Environment:          instance.Environment,
		BusinessSystem:       strings.TrimSpace(instance.BusinessSystem),
		Owner:                strings.TrimSpace(instance.Owner),
		Version:              strings.TrimSpace(instance.Version),
		PerformanceSupported: perfSupported,
		TopologySupported:    topoSupported,
		CanConfigure:         perfSupported && access.CanConfigure,
		CanViewTopology:      topoSupported && access.Topology,
		CanViewCapacity:      access.Capacity,
		Status:               "disabled",
	}

	switch {
	case instance.Status != DatabaseInstanceStatusEnabled:
		row.Status = "instance_disabled"
	case !access.InstanceMetrics:
		row.Status = "database_scope"
	case engine == DBTypeElasticsearch || engine == DBTypeOpenSearch:
		uc.populateSearchMonitoringRow(ctx, instance, &row, now)
	case !perfSupported:
		row.Status = "unsupported"
	case uc.instancePerformanceRepo != nil:
		config, err := uc.instancePerformanceRepo.GetConfig(ctx, instance.ID)
		if err != nil {
			return row, err
		}
		if config != nil && config.Engine == engine {
			row.Collector = config.Collector
			if row.Collector == "" {
				row.Collector = PerformanceCollectorServer
			}
			row.IntervalSeconds = config.IntervalSeconds
			if config.Collector == PerformanceCollectorAgent && config.AgentHostID > 0 {
				row.AgentHostID = config.AgentHostID
			}
			latest := &InstancePerformanceResult{Status: "disabled", To: now, IntervalSeconds: config.IntervalSeconds}
			if err := uc.loadLatestInstancePerformance(ctx, instance, config, latest); err != nil {
				return row, err
			}
			row.Status, row.LastAttemptAt = latest.Status, latest.LastAttemptAt
			if latest.Latest != nil {
				row.LastSuccessAt = &latest.Latest.At
				if strings.TrimSpace(latest.Latest.Version) != "" {
					row.Version = strings.TrimSpace(latest.Latest.Version)
				}
				row.Role = latest.Latest.Role
				row.RoleText = formatMiddlewareRoleText(engine, latest.Latest.Role, latest.Latest.Mode, latest.Latest.PrimaryCount)
				row.Metrics = buildMonitoringMetricsFromLatest(engine, latest.Latest)
			}
		}
	}

	if access.Replication && instance.Status == DatabaseInstanceStatusEnabled && uc.replicationCheckRepo != nil {
		check, err := uc.replicationCheckRepo.LatestByInstanceID(ctx, instance.ID)
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return row, err
		}
		if check != nil {
			row.ReplicationHealth = check.HealthStatus
			if check.SecondsBehindSource >= 0 {
				lag := int64(check.SecondsBehindSource)
				row.ReplicationLagSeconds = &lag
			}
			if row.RoleText == "" && check.RoleDetected != "" && check.RoleDetected != DatabaseReplicationRoleUnknown {
				row.Role = check.RoleDetected
				row.RoleText = formatMiddlewareRoleText(engine, check.RoleDetected, "", 0)
			}
		}
	}

	if access.Capacity && instance.Status == DatabaseInstanceStatusEnabled && uc.capacitySnapshotRepo != nil {
		snap, err := uc.capacitySnapshotRepo.LatestInstance(ctx, instance.ID)
		if err == nil && snap != nil && snap.TotalSizeBytes > 0 {
			sz := snap.TotalSizeBytes
			row.CapacitySizeBytes = &sz
			row.CapacitySizeText = formatMonitoringBytes(sz)
		}
	}

	evaluateMiddlewareRisk(&row)
	return row, nil
}

func buildMonitoringMetricsFromLatest(engine string, latest *InstancePerformanceLatest) *DatabaseMonitoringMetrics {
	if latest == nil {
		return nil
	}
	lat := roundMonitoringPct(latest.LatencyMs)
	m := &DatabaseMonitoringMetrics{
		LatencyMs:        &lat,
		UptimeSeconds:    latest.UptimeSeconds,
		SlowQueriesTotal: latest.SlowQueriesTotal,
		MemoryUnlimited:  latest.MemoryUnlimited,
	}
	if latest.MaxConnections > 0 {
		mc := latest.MaxConnections
		m.MaxConnections = &mc
	}
	v := latest.Values
	if v == nil {
		return m
	}
	m.Connections = v.Connections
	if v.Connections != nil && latest.MaxConnections > 0 {
		pct := roundMonitoringPct((*v.Connections / float64(latest.MaxConnections)) * 100)
		if pct > 100 {
			pct = 100
		}
		m.ConnectionUsagePct = &pct
	}

	switch engine {
	case DBTypePostgreSQL:
		m.ActiveSessions = v.ActiveSessions
		m.ThroughputPS = v.TransactionsPS
		m.ThroughputUnit = "TPS"
		m.HitRatePct = v.HitsPercent
		m.DeadlocksDelta = v.DeadlocksDelta
	case DBTypeRedis:
		m.BlockedClients = v.BlockedClients
		m.ThroughputPS = v.OpsPerSecond
		m.ThroughputUnit = "OPS"
		m.HitRatePct = v.HitsPercent
		m.UsedMemoryBytes = v.UsedMemoryBytes
		m.MaxMemoryBytes = v.MaxMemoryBytes
		m.KeysCount = v.Keys
		m.EvictedDelta = v.EvictedDelta
		if v.UsedMemoryBytes != nil && v.MaxMemoryBytes != nil && *v.MaxMemoryBytes > 0 && !latest.MemoryUnlimited {
			mpct := roundMonitoringPct((*v.UsedMemoryBytes / *v.MaxMemoryBytes) * 100)
			if mpct > 100 {
				mpct = 100
			}
			m.MemoryUsagePct = &mpct
		}
		if latest.PrimaryCount > 0 {
			nc := latest.PrimaryCount
			m.NodeCount = &nc
		}
	default:
		m.ActiveSessions = v.ActiveThreads
		m.ThroughputPS = v.QPS
		m.ThroughputUnit = "QPS"
		m.HitRatePct = v.BufferHitPercent
		m.SlowQueriesDelta = v.SlowQueriesDelta
	}
	return m
}

func (uc *UseCase) populateSearchMonitoringRow(ctx context.Context, instance *DatabaseInstance, row *DatabaseMonitoringInstance, now time.Time) {
	row.Collector = "search_http"
	if uc.credentialResolver == nil && instance.CredentialID > 0 {
		row.Status = "disabled"
		return
	}
	cacheKey := fmt.Sprintf("%d:%s:%d:%d:%t", instance.ID, strings.TrimSpace(instance.Host), instance.Port, instance.CredentialID, instance.TLSEnabled)
	searchSnapshotMu.Lock()
	if hit, ok := searchSnapshotCache[cacheKey]; ok && now.Before(hit.expiresAt) {
		snap := hit.snapshot
		searchSnapshotMu.Unlock()
		applySearchSnapshotToRow(row, snap)
		return
	}
	searchSnapshotMu.Unlock()

	snap := uc.probeSearchHealthSnapshot(ctx, instance, now)

	searchSnapshotMu.Lock()
	if len(searchSnapshotCache) >= searchSnapshotMaxItems {
		for k, v := range searchSnapshotCache {
			if !now.Before(v.expiresAt) {
				delete(searchSnapshotCache, k)
			}
		}
		if len(searchSnapshotCache) >= searchSnapshotMaxItems {
			clear(searchSnapshotCache)
		}
	}
	searchSnapshotCache[cacheKey] = cachedSearchSnapshotEntry{
		expiresAt: now.Add(searchSnapshotCacheTTL),
		snapshot:  snap,
	}
	searchSnapshotMu.Unlock()

	applySearchSnapshotToRow(row, snap)
}

func (uc *UseCase) probeSearchHealthSnapshot(ctx context.Context, instance *DatabaseInstance, now time.Time) searchMonitoringSnapshot {
	snap := searchMonitoringSnapshot{
		Status:    performanceUnreachable,
		CheckedAt: now,
	}
	var cred *ConnectionCredential
	if instance.CredentialID > 0 && uc.credentialResolver != nil {
		resolved, err := uc.credentialResolver(ctx, instance.CredentialID)
		if err != nil {
			snap.Status = "credential_missing"
			return snap
		}
		cred = resolved
	}
	probeCtx, cancel := context.WithTimeout(ctx, searchSnapshotTimeout)
	defer cancel()

	t0 := time.Now()
	var health map[string]any
	if err := searchGetJSON(probeCtx, instance, cred, "/_cluster/health", &health); err != nil {
		errMsg := strings.ToLower(err.Error())
		if strings.Contains(errMsg, "http 401") || strings.Contains(errMsg, "http 403") {
			snap.Status = performancePermissionDenied
		} else {
			snap.Status = performanceUnreachable
		}
		return snap
	}
	snap.LatencyMs = roundMonitoringPct(float64(time.Since(t0).Microseconds()) / 1000.0)
	snap.Status = InstancePerformanceOK
	snap.ClusterName = anyToString(health["cluster_name"])
	snap.ClusterStatus = strings.ToLower(strings.TrimSpace(anyToString(health["status"])))
	snap.NodeCount = int(anyToInt64(health["number_of_nodes"]))
	snap.ActiveShards = int(anyToInt64(health["active_shards"]))
	snap.UnassignedShards = int(anyToInt64(health["unassigned_shards"]))

	var root map[string]any
	if err := searchGetJSON(probeCtx, instance, cred, "/", &root); err == nil {
		snap.Version = strings.TrimSpace(stringFromMap(root, "version.number"))
	}
	return snap
}

func applySearchSnapshotToRow(row *DatabaseMonitoringInstance, snap searchMonitoringSnapshot) {
	checked := snap.CheckedAt
	row.LastAttemptAt = &checked
	row.Status = snap.Status
	if snap.Status != InstancePerformanceOK {
		return
	}
	row.LastSuccessAt = &checked
	if snap.Version != "" {
		row.Version = snap.Version
	}
	if snap.ClusterStatus != "" {
		row.Role = snap.ClusterStatus
		row.RoleText = strings.ToUpper(snap.ClusterStatus)
	}
	lat := snap.LatencyMs
	nc := snap.NodeCount
	as := snap.ActiveShards
	us := snap.UnassignedShards
	row.Metrics = &DatabaseMonitoringMetrics{
		LatencyMs:        &lat,
		ClusterStatus:    snap.ClusterStatus,
		NodeCount:        &nc,
		ActiveShards:     &as,
		UnassignedShards: &us,
	}
}

func evaluateMiddlewareRisk(row *DatabaseMonitoringInstance) {
	if row == nil {
		return
	}
	reasons := make([]string, 0, 4)
	level := "healthy"
	escalate := func(target string, reason string) {
		if reason != "" {
			reasons = append(reasons, reason)
		}
		if target == "critical" {
			level = "critical"
		} else if target == "warning" && level == "healthy" {
			level = "warning"
		}
	}

	switch row.Status {
	case "instance_disabled":
		row.HealthLevel = "disabled"
		row.HealthText = "实例已停用"
		return
	case "disabled":
		row.HealthLevel = "unconfigured"
		row.HealthText = "待启用采集"
		return
	case "unsupported":
		row.HealthLevel = "unconfigured"
		row.HealthText = "按需拓扑巡检"
		return
	case "database_scope":
		row.HealthLevel = "healthy"
		row.HealthText = "库级诊断可用"
		return
	case "waiting":
		row.HealthLevel = "healthy"
		row.HealthText = "首次采样中"
		return
	case "unreachable":
		escalate("critical", "连接目标不可达或超时")
	case "permission_denied":
		escalate("critical", "采集凭据认证或权限不足")
	case "credential_missing":
		escalate("critical", "采集凭据缺失")
	case "identity_mismatch":
		escalate("critical", "Agent 采集目标身份不匹配")
	case "stale":
		escalate("warning", "性能采样已超时过期")
	case "sample_failed":
		escalate("warning", "最近一次指标采样失败")
	case "incomplete":
		escalate("warning", "集群部分节点指标缺失")
	}

	switch row.ReplicationHealth {
	case "critical":
		escalate("critical", "主从复制中断或严重异常")
	case "warning":
		if row.ReplicationLagSeconds != nil && *row.ReplicationLagSeconds > 0 {
			escalate("warning", fmt.Sprintf("主从复制延迟 %ds", *row.ReplicationLagSeconds))
		} else {
			escalate("warning", "主从复制告警")
		}
	}

	if m := row.Metrics; m != nil {
		switch m.ClusterStatus {
		case "red":
			escalate("critical", "ES 集群 RED（存在主分片不可用）")
		case "yellow":
			if m.UnassignedShards != nil && *m.UnassignedShards > 0 {
				escalate("warning", fmt.Sprintf("ES 集群 YELLOW（%d 个副本分片未分配）", *m.UnassignedShards))
			} else {
				escalate("warning", "ES 集群状态为 YELLOW")
			}
		}
		if m.ConnectionUsagePct != nil {
			if *m.ConnectionUsagePct >= 90 {
				escalate("critical", fmt.Sprintf("连接池即将耗尽 (%.0f%%)", *m.ConnectionUsagePct))
			} else if *m.ConnectionUsagePct >= 78 {
				escalate("warning", fmt.Sprintf("连接池水位偏高 (%.0f%%)", *m.ConnectionUsagePct))
			}
		}
		if m.MemoryUsagePct != nil {
			if *m.MemoryUsagePct >= 92 {
				escalate("critical", fmt.Sprintf("Redis 内存逼近上限 (%.0f%%)", *m.MemoryUsagePct))
			} else if *m.MemoryUsagePct >= 82 {
				escalate("warning", fmt.Sprintf("Redis 内存水位偏高 (%.0f%%)", *m.MemoryUsagePct))
			}
		}
		if m.EvictedDelta != nil && *m.EvictedDelta > 0 {
			if *m.EvictedDelta >= 100 {
				escalate("critical", fmt.Sprintf("发生大量内存淘汰键 (+%d)", *m.EvictedDelta))
			} else {
				escalate("warning", fmt.Sprintf("发生内存淘汰键 (+%d)", *m.EvictedDelta))
			}
		}
		if m.BlockedClients != nil && *m.BlockedClients >= 5 {
			escalate("warning", fmt.Sprintf("存在 %.0f 个阻塞客户端", *m.BlockedClients))
		}
		if m.DeadlocksDelta != nil && *m.DeadlocksDelta > 0 {
			escalate("critical", fmt.Sprintf("检测到新增死锁 (+%d)", *m.DeadlocksDelta))
		}
		if m.SlowQueriesDelta != nil && *m.SlowQueriesDelta >= 20 {
			escalate("warning", fmt.Sprintf("周期内慢查询突增 (+%d)", *m.SlowQueriesDelta))
		}
		if m.HitRatePct != nil && *m.HitRatePct < 70 && m.ThroughputPS != nil && *m.ThroughputPS >= 5 {
			escalate("warning", fmt.Sprintf("缓存命中率偏低 (%.1f%%)", *m.HitRatePct))
		}
		if m.LatencyMs != nil && *m.LatencyMs >= 250 {
			escalate("warning", fmt.Sprintf("探活延迟偏高 (%.0fms)", *m.LatencyMs))
		}
	}

	row.HealthLevel = level
	row.RiskReasons = reasons
	switch level {
	case "critical":
		row.HealthText = "异常告警"
	case "warning":
		row.HealthText = "亚健康预警"
	default:
		row.HealthText = "运行健康"
	}
}

type InstanceCollectionEvent struct {
	Status          string     `json:"status"`
	StartedAt       time.Time  `json:"startedAt"`
	RecoveredAt     *time.Time `json:"recoveredAt,omitempty"`
	DurationSeconds int64      `json:"durationSeconds"`
}

func instanceCollectionEvents(samples []InstancePerformanceSample, changedAt time.Time, result *InstancePerformanceResult) []InstanceCollectionEvent {
	var events []InstanceCollectionEvent
	var active *InstanceCollectionEvent
	for _, sample := range samples {
		if sample.SampledAt.Before(changedAt) {
			continue
		}
		if sample.Status == InstancePerformanceOK {
			if active != nil {
				recoveredAt := sample.SampledAt
				active.RecoveredAt = &recoveredAt
				active.DurationSeconds = int64(recoveredAt.Sub(active.StartedAt).Seconds())
				events = append(events, *active)
				active = nil
			}
		} else if active == nil {
			active = &InstanceCollectionEvent{Status: sample.Status, StartedAt: sample.SampledAt}
		}
	}
	if active == nil && result.Status == "stale" && result.LastAttemptAt != nil {
		threshold := 3 * time.Duration(result.IntervalSeconds) * time.Second
		active = &InstanceCollectionEvent{Status: "stale", StartedAt: result.LastAttemptAt.Add(threshold)}
	}
	if active != nil {
		active.DurationSeconds = int64(result.To.Sub(active.StartedAt).Seconds())
		events = append(events, *active)
	}
	return events
}
