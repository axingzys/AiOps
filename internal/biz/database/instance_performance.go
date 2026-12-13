package database

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentdb"
	"gorm.io/gorm"
)

const (
	instancePerformanceRetention       = 24 * time.Hour
	instancePerformanceDefaultInterval = 30

	InstancePerformanceOK       = "ok"
	performanceUnreachable      = "unreachable"
	performancePermissionDenied = "permission_denied"
	performanceSampleFailed     = "sample_failed"
	performanceIncomplete       = "incomplete"
)

type InstancePerformanceConfig struct {
	InstanceID           uint                            `gorm:"primaryKey;autoIncrement:false"`
	Engine               string                          `gorm:"size:24;not null;default:mysql"`
	Enabled              bool                            `gorm:"not null;index:idx_mysql_perf_due"`
	IntervalSeconds      int                             `gorm:"not null;default:30"`
	ChangedAt            time.Time                       `gorm:"type:datetime(3);not null"`
	NextSampleAt         time.Time                       `gorm:"type:datetime(3);not null;index:idx_mysql_perf_due"`
	ClaimToken           string                          `gorm:"size:36;not null;default:''"`
	ConsecutiveFailures  int                             `gorm:"not null;default:0"`
	Collector            string                          `gorm:"size:16;not null;default:server"`
	AgentHostID          uint                            `gorm:"not null;default:0;index"`
	Agent                *InstancePerformanceAgentTarget `gorm:"serializer:json;type:json"`
	AgentTrialHostID     uint                            `gorm:"not null;default:0;index"`
	AgentTrial           *InstancePerformanceAgentTrial  `gorm:"serializer:json;type:json"`
	AgentCapacityEnabled bool                            `gorm:"not null;default:false"`
	AgentCapacityJob     *InstanceAgentCapacityJob       `gorm:"serializer:json;type:json"`
}

// Retain the original storage names so the upgrade preserves MySQL history and settings.
func (InstancePerformanceConfig) TableName() string { return "database_mysql_performance_configs" }

type InstancePerformanceSample struct {
	ID          uint64                      `gorm:"primaryKey"`
	InstanceID  uint                        `gorm:"not null;index:idx_mysql_perf_series"`
	TargetKey   string                      `gorm:"type:char(64);not null;index:idx_mysql_perf_series"`
	SampledAt   time.Time                   `gorm:"type:datetime(3);not null;index:idx_mysql_perf_series;index:idx_mysql_perf_retention"`
	Engine      string                      `gorm:"-"`
	Status      string                      `gorm:"size:24;not null"`
	Collector   string                      `gorm:"size:16;not null;default:server"`
	Summary     *InstancePerformanceSummary `gorm:"serializer:json;type:json"`
	Counters    map[string]uint64           `gorm:"serializer:json;type:json"`
	Values      *InstancePerformanceValues  `gorm:"column:metric_values;serializer:json;type:json"`
	BreakBefore bool                        `gorm:"not null;default:false"`
}

func (InstancePerformanceSample) TableName() string { return "database_mysql_performance_samples" }

type InstancePerformanceRepo interface {
	GetConfig(ctx context.Context, instanceID uint) (*InstancePerformanceConfig, error)
	UpdateConfig(ctx context.Context, initial InstancePerformanceConfig, apply func(*InstancePerformanceConfig) (bool, error)) error
	ListAgentConfigs(ctx context.Context, hostID uint) ([]InstancePerformanceConfig, error)
	StoreAgentSample(ctx context.Context, hostID uint, revision string, sample *InstancePerformanceSample) error
	CompleteAgentCapacity(ctx context.Context, instanceID, hostID uint, targetKey, requestID string, sampledAt time.Time, apply func(*InstancePerformanceConfig) ([]*DatabaseCapacitySnapshot, error)) error
	ListDue(ctx context.Context, now time.Time, limit int) ([]InstancePerformanceConfig, error)
	Claim(ctx context.Context, job InstancePerformanceConfig, token string, now, until time.Time) (bool, error)
	Complete(ctx context.Context, instanceID uint, token string, sample *InstancePerformanceSample, nextAt time.Time, failures int) error
	Latest(ctx context.Context, instanceID uint, targetKey string, since time.Time, successfulOnly bool) (*InstancePerformanceSample, error)
	Trend(ctx context.Context, instanceID uint, targetKey string, since, until time.Time) ([]InstancePerformanceSample, error)
	ArchivedTrend(ctx context.Context, instanceID uint, targetKey string, since, until time.Time) ([]InstancePerformanceMinute, []InstancePerformanceSample, error)
	ArchiveExpiredSamples(ctx context.Context, cutoff, oldest time.Time, limit int) (bool, error)
}

type InstancePerformanceSummary struct {
	Version          string  `json:"version"`
	Identity         string  `json:"serverUuid"`
	ProbeIdentity    string  `json:"probeIdentity,omitempty"`
	ClusterIdentity  string  `json:"clusterIdentity,omitempty"`
	ReadOnly         bool    `json:"readOnly"`
	LatencyMs        float64 `json:"latencyMs"`
	MaxConnections   uint64  `json:"maxConnections"`
	SlowLogEnabled   bool    `json:"slowLogEnabled"`
	LongQuerySeconds float64 `json:"longQuerySeconds"`
	Role             string  `json:"role,omitempty"`
	Mode             string  `json:"mode,omitempty"`
	PrimaryCount     int     `json:"primaryCount,omitempty"`
	MemoryUnlimited  bool    `json:"memoryUnlimited,omitempty"`
}

type InstancePerformanceValues struct {
	Connections      *float64 `json:"connections,omitempty"`
	ActiveThreads    *float64 `json:"activeThreads,omitempty"`
	QPS              *float64 `json:"qps,omitempty"`
	ReceivedBytesPS  *float64 `json:"receivedBytesPerSecond,omitempty"`
	SentBytesPS      *float64 `json:"sentBytesPerSecond,omitempty"`
	SelectPS         *float64 `json:"selectPerSecond,omitempty"`
	InsertPS         *float64 `json:"insertPerSecond,omitempty"`
	UpdatePS         *float64 `json:"updatePerSecond,omitempty"`
	DeletePS         *float64 `json:"deletePerSecond,omitempty"`
	BufferHitPercent *float64 `json:"bufferHitPercent,omitempty"`
	DiskTempPercent  *float64 `json:"diskTempPercent,omitempty"`
	SlowQueriesDelta *uint64  `json:"slowQueriesDelta,omitempty"`
	WindowSeconds    float64  `json:"windowSeconds,omitempty"`
	ActiveSessions   *float64 `json:"activeSessions,omitempty"`
	TransactionsPS   *float64 `json:"transactionsPerSecond,omitempty"`
	CommitsPS        *float64 `json:"commitsPerSecond,omitempty"`
	RollbacksPS      *float64 `json:"rollbacksPerSecond,omitempty"`
	TempBytesPS      *float64 `json:"tempBytesPerSecond,omitempty"`
	DeadlocksDelta   *uint64  `json:"deadlocksDelta,omitempty"`
	OpsPerSecond     *float64 `json:"opsPerSecond,omitempty"`
	BlockedClients   *float64 `json:"blockedClients,omitempty"`
	UsedMemoryBytes  *float64 `json:"usedMemoryBytes,omitempty"`
	MaxMemoryBytes   *float64 `json:"maxMemoryBytes,omitempty"`
	Keys             *float64 `json:"keys,omitempty"`
	HitsPercent      *float64 `json:"hitsPercent,omitempty"`
	EvictedDelta     *uint64  `json:"evictedDelta,omitempty"`
	ExpiredDelta     *uint64  `json:"expiredDelta,omitempty"`
	EvictedPS        *float64 `json:"evictedPerSecond,omitempty"`
	ExpiredPS        *float64 `json:"expiredPerSecond,omitempty"`
}

type InstancePerformancePoint struct {
	At        time.Time                          `json:"at"`
	Values    *InstancePerformanceValues         `json:"values"`
	Aggregate *InstancePerformanceTrendAggregate `json:"aggregate,omitempty"`
}

type InstancePerformanceLatest struct {
	At               time.Time                  `json:"at"`
	Version          string                     `json:"version"`
	ReadOnly         bool                       `json:"readOnly"`
	LatencyMs        float64                    `json:"latencyMs"`
	MaxConnections   uint64                     `json:"maxConnections"`
	UptimeSeconds    *uint64                    `json:"uptimeSeconds,omitempty"`
	SlowQueriesTotal *uint64                    `json:"slowQueriesTotal,omitempty"`
	SlowLogEnabled   bool                       `json:"slowLogEnabled"`
	LongQuerySeconds float64                    `json:"longQuerySeconds"`
	Values           *InstancePerformanceValues `json:"values"`
	Role             string                     `json:"role,omitempty"`
	Mode             string                     `json:"mode,omitempty"`
	PrimaryCount     int                        `json:"primaryCount,omitempty"`
	MemoryUnlimited  bool                       `json:"memoryUnlimited,omitempty"`
}

type InstancePerformanceResult struct {
	InstanceID           uint                                `json:"instanceId"`
	Engine               string                              `json:"engine"`
	CanConfigure         bool                                `json:"canConfigure"`
	Enabled              bool                                `json:"enabled"`
	IntervalSeconds      int                                 `json:"intervalSeconds"`
	Status               string                              `json:"status"`
	LastAttemptAt        *time.Time                          `json:"lastAttemptAt,omitempty"`
	From                 time.Time                           `json:"from"`
	To                   time.Time                           `json:"to"`
	Points               []InstancePerformancePoint          `json:"points"`
	TrendBucketSeconds   int                                 `json:"trendBucketSeconds,omitempty"`
	CollectionEvents     []InstanceCollectionEvent           `json:"collectionEvents,omitempty"`
	Latest               *InstancePerformanceLatest          `json:"latest,omitempty"`
	Capacity             *DatabaseWorkbenchCapacitySummaryVO `json:"capacity,omitempty"`
	CapacityStatus       string                              `json:"capacityStatus"`
	CapacityDatabase     string                              `json:"capacityDatabase,omitempty"`
	Collector            string                              `json:"collector"`
	AgentHostID          uint                                `json:"agentHostId,omitempty"`
	AgentHostName        string                              `json:"agentHostName,omitempty"`
	AgentTarget          *InstancePerformanceAgentTarget     `json:"agentTarget,omitempty"`
	AgentTrial           *InstancePerformanceAgentTrial      `json:"agentTrial,omitempty"`
	AgentCapacityEnabled bool                                `json:"agentCapacityEnabled"`
	CanConfigureCapacity bool                                `json:"canConfigureCapacity"`
	AgentCapacityStatus  string                              `json:"agentCapacityStatus,omitempty"`
}

func (uc *UseCase) WithInstancePerformance(repo InstancePerformanceRepo) {
	uc.instancePerformanceRepo = repo
}

func (uc *UseCase) performanceInstance(ctx context.Context, instanceID uint, expectedEngine string) (*DatabaseInstance, error) {
	if uc.instancePerformanceRepo == nil {
		return nil, fmt.Errorf("实例性能采集尚未配置")
	}
	instance, err := uc.instanceRepo.GetByID(ctx, instanceID)
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && instance == nil) {
		return nil, fmt.Errorf("数据库实例不存在")
	}
	if err != nil {
		return nil, err
	}
	engine := normalizeDBType(instance.DBType)
	if !agentdb.EngineSupported(engine) {
		return nil, fmt.Errorf("该实例类型暂不支持性能采集")
	}
	if expectedEngine != "" && engine != expectedEngine {
		return nil, fmt.Errorf("实例引擎已变更，请刷新页面")
	}
	return instance, nil
}

func (uc *UseCase) ConfigureInstancePerformance(ctx context.Context, instanceID uint, engine string, enabled bool, intervalSeconds int) error {
	return uc.ConfigureInstancePerformanceCollector(ctx, instanceID, engine, enabled, intervalSeconds, "", "", nil)
}

func (uc *UseCase) GetInstancePerformance(ctx context.Context, instanceID uint, engine string, window time.Duration, includeCapacity bool) (*InstancePerformanceResult, error) {
	instance, err := uc.performanceInstance(ctx, instanceID, engine)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	config, err := uc.instancePerformanceRepo.GetConfig(ctx, instanceID)
	if err != nil {
		return nil, err
	}

	result := &InstancePerformanceResult{
		InstanceID: instanceID, Engine: normalizeDBType(instance.DBType), IntervalSeconds: instancePerformanceDefaultInterval,
		Status: "disabled", Collector: PerformanceCollectorServer, CapacityStatus: "denied", From: now.Add(-window), To: now,
		Points: []InstancePerformancePoint{},
	}
	if includeCapacity {
		result.CapacityStatus = "missing"
		result.loadCapacity(ctx, uc, instance, now)
	}

	if config != nil && config.Engine == result.Engine {
		result.Enabled = config.Enabled
		result.IntervalSeconds = config.IntervalSeconds
		if config.Collector != "" {
			result.Collector = config.Collector
		}
		if config.Agent != nil && config.Collector == PerformanceCollectorAgent {
			result.AgentHostID, result.AgentHostName = config.AgentHostID, config.Agent.HostName
		}
		result.AgentTarget, result.AgentTrial = config.Agent, config.AgentTrial
		result.AgentCapacityEnabled = config.Collector == PerformanceCollectorAgent && config.AgentCapacityEnabled
		if result.AgentCapacityEnabled && includeCapacity {
			result.AgentCapacityStatus = "waiting"
			if config.AgentCapacityJob != nil {
				result.AgentCapacityStatus = config.AgentCapacityJob.Status
				if config.AgentCapacityJob.Status == agentCapacityPending && !config.AgentCapacityJob.ExpiresAt.After(now) {
					result.AgentCapacityStatus = "timed_out"
				}
			}
		}
		if err := uc.loadInstancePerformanceHistory(ctx, instance, config, result); err != nil {
			return nil, err
		}
	}
	if instance.Status != DatabaseInstanceStatusEnabled {
		result.Status = "instance_disabled"
	}
	return result, nil
}

func (result *InstancePerformanceResult) loadCapacity(ctx context.Context, uc *UseCase, instance *DatabaseInstance, now time.Time) {
	if uc.capacitySnapshotRepo == nil {
		return
	}
	target, err := uc.ResolveDatabaseTarget(ctx, instance.ID, "")
	if err != nil {
		result.CapacityStatus = "error"
		return
	}
	result.CapacityDatabase = target.DatabaseName
	ctx = WithDatabaseTarget(ctx, target)
	workbench := &DatabaseInstanceWorkbenchVO{Freshness: &DatabaseWorkbenchFreshnessVO{}}
	if err := uc.loadWorkbenchCapacity(ctx, result.InstanceID, now, workbench); err != nil {
		result.CapacityStatus = "error"
		return
	}
	if workbench.CapacitySummary != nil {
		result.CapacityStatus = "ok"
		result.Capacity = workbench.CapacitySummary
	}
}

func (uc *UseCase) loadInstancePerformanceHistory(ctx context.Context, instance *DatabaseInstance, config *InstancePerformanceConfig, result *InstancePerformanceResult) error {
	targetKey := instancePerformanceTargetKey(instance)
	if err := uc.loadLatestInstancePerformance(ctx, instance, config, result); err != nil {
		return err
	}
	var samples []InstancePerformanceSample
	if window := result.To.Sub(result.From); window > instancePerformanceRetention {
		bucket := 5 * time.Minute
		if window > 7*24*time.Hour {
			bucket = 15 * time.Minute
		}
		minutes, raw, err := uc.instancePerformanceRepo.ArchivedTrend(ctx, instance.ID, targetKey, result.From.Truncate(time.Minute), result.To)
		if err != nil {
			return err
		}
		samples = raw
		result.Points, err = instancePerformanceArchivedSeries(minutes, raw, result.From, bucket)
		if err != nil {
			return err
		}
		result.TrendBucketSeconds = int(bucket.Seconds())
	} else {
		var err error
		samples, err = uc.instancePerformanceRepo.Trend(ctx, instance.ID, targetKey, result.From, result.To)
		if err != nil {
			return err
		}
		result.Points = instancePerformanceSeries(samples, result.To.Sub(result.From) > time.Hour)
	}
	if config.Enabled && instance.Status == DatabaseInstanceStatusEnabled {
		result.CollectionEvents = instanceCollectionEvents(samples, config.ChangedAt, result)
	}
	return nil
}

func (uc *UseCase) loadLatestInstancePerformance(ctx context.Context, instance *DatabaseInstance, config *InstancePerformanceConfig, result *InstancePerformanceResult) error {
	repo := uc.instancePerformanceRepo
	targetKey := instancePerformanceTargetKey(instance)
	since := result.To.Add(-instancePerformanceRetention)
	attempt, err := repo.Latest(ctx, instance.ID, targetKey, since, false)
	if err != nil {
		return err
	}
	latest := attempt
	if attempt != nil && attempt.Status != InstancePerformanceOK {
		latest, err = repo.Latest(ctx, instance.ID, targetKey, since, true)
		if err != nil {
			return err
		}
	}
	if latest != nil && latest.Summary != nil {
		result.Latest = instancePerformanceLatest(latest)
	}
	if attempt != nil {
		result.LastAttemptAt = &attempt.SampledAt
	}
	if config.Enabled {
		result.Status = "waiting"
		if attempt != nil && !attempt.SampledAt.Before(config.ChangedAt) {
			result.Status = attempt.Status
			if result.Status == InstancePerformanceOK && result.To.Sub(attempt.SampledAt) > 3*time.Duration(config.IntervalSeconds)*time.Second {
				result.Status = "stale"
			}
		}
	}
	return nil
}

func instancePerformanceLatest(sample *InstancePerformanceSample) *InstancePerformanceLatest {
	summary := sample.Summary
	return &InstancePerformanceLatest{
		At: sample.SampledAt, Version: summary.Version, ReadOnly: summary.ReadOnly,
		LatencyMs: summary.LatencyMs, MaxConnections: summary.MaxConnections,
		UptimeSeconds:    performanceCounter(sample.Counters, "uptime"),
		SlowQueriesTotal: performanceCounter(sample.Counters, "slow_queries"),
		SlowLogEnabled:   summary.SlowLogEnabled, LongQuerySeconds: summary.LongQuerySeconds,
		Role: summary.Role, Mode: summary.Mode, PrimaryCount: summary.PrimaryCount, MemoryUnlimited: summary.MemoryUnlimited,
		Values: sample.Values,
	}
}

func instancePerformanceTargetKey(instance *DatabaseInstance) string {
	identity := fmt.Sprintf("%q:%d/%d/%t", strings.TrimSpace(instance.Host), instance.Port, instance.CredentialID, instance.TLSEnabled)
	switch normalizeDBType(instance.DBType) {
	case DBTypePostgreSQL:
		identity += fmt.Sprintf("/postgresql/%q", strings.TrimSpace(instance.DefaultDatabase))
	case DBTypeRedis:
		identity += "/redis"
		if params, err := parseConnectionParams(instance); err == nil {
			if sentinel, err := parseRedisSentinelSettingsFromParams(instance, nil, params); err == nil && sentinel != nil {
				addresses := append([]string(nil), sentinel.SentinelAddrs...)
				sort.Strings(addresses)
				identity += fmt.Sprintf("/sentinel/%q/%q", sentinel.MasterName, addresses)
			}
			identity += fmt.Sprintf("/%t", connectionParamBool(params, false, "insecureSkipVerify", "insecure_skip_verify"))
		}
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(identity)))
}

func performanceCounter(counters map[string]uint64, key string) *uint64 {
	if value, ok := counters[key]; ok {
		return &value
	}
	return nil
}

func performanceCounterDelta(previous, current map[string]uint64, key string) *uint64 {
	before, okBefore := previous[key]
	after, okAfter := current[key]
	if !okBefore || !okAfter || after < before {
		return nil
	}
	diff := after - before
	return &diff
}

func performanceRatio(previous, current *InstancePerformanceSample, numerator, denominator string) *float64 {
	num := performanceCounterDelta(previous.Counters, current.Counters, numerator)
	den := performanceCounterDelta(previous.Counters, current.Counters, denominator)
	if num == nil || den == nil || *den == 0 || *num > *den {
		return nil
	}
	return performanceNumber(100 * float64(*num) / float64(*den))
}

func performanceNumber(value float64) *float64 { return &value }

func performanceCounterValue(counters map[string]uint64, key string) *float64 {
	if value, found := counters[key]; found {
		return performanceNumber(float64(value))
	}
	return nil
}

func performanceRate(previous, current *InstancePerformanceSample, key string, seconds float64) *float64 {
	if delta := performanceCounterDelta(previous.Counters, current.Counters, key); delta != nil {
		return performanceNumber(float64(*delta) / seconds)
	}
	return nil
}

func deriveInstancePerformanceValues(engine string, current, previous *InstancePerformanceSample, config InstancePerformanceConfig) {
	values := &InstancePerformanceValues{}
	current.Values = values
	gauge := func(key string) *float64 { return performanceCounterValue(current.Counters, key) }
	switch engine {
	case DBTypeMySQL:
		values.Connections = gauge("threads_connected")
		values.ActiveThreads = gauge("threads_running")
	case DBTypePostgreSQL:
		values.Connections = gauge("connections")
		values.ActiveSessions = gauge("active_sessions")
	case DBTypeRedis:
		values.Connections = gauge("connected_clients")
		values.BlockedClients = gauge("blocked_clients")
		values.OpsPerSecond = gauge("instantaneous_ops_per_sec")
		values.UsedMemoryBytes = gauge("used_memory")
		values.MaxMemoryBytes = gauge("maxmemory")
		values.Keys = gauge("keys")
	}

	current.BreakBefore = true
	if previous == nil || previous.Status != InstancePerformanceOK || previous.Summary == nil ||
		previous.Summary.Identity != current.Summary.Identity || previous.SampledAt.Before(config.ChangedAt) {
		return
	}
	elapsed := current.SampledAt.Sub(previous.SampledAt).Seconds()
	uptime := performanceCounterDelta(previous.Counters, current.Counters, "uptime")
	if elapsed <= 0 || elapsed > 2*float64(config.IntervalSeconds) || uptime == nil || float64(*uptime)+2 < elapsed {
		return
	}
	if !continuousPerformanceCounters(engine, previous.Counters, current.Counters) {
		return
	}

	current.BreakBefore = false
	values.WindowSeconds = elapsed
	switch engine {
	case DBTypeMySQL:
		deriveMySQLPerformanceRates(current, previous, elapsed)
	case DBTypePostgreSQL:
		derivePostgreSQLPerformanceRates(current, previous, elapsed)
	case DBTypeRedis:
		deriveRedisPerformanceRates(current, previous, elapsed)
	}
}

func continuousPerformanceCounters(engine string, previous, current map[string]uint64) bool {
	switch engine {
	case DBTypeMySQL:
		return performanceCounterDelta(previous, current, "questions") != nil
	case DBTypePostgreSQL:
		return performanceCounterDelta(previous, current, "xact_commit") != nil &&
			performanceCounterDelta(previous, current, "xact_rollback") != nil
	case DBTypeRedis:
		if performanceCounterDelta(previous, current, "total_commands_processed") == nil {
			return false
		}
		// A single primary can reset while other primaries keep the total increasing.
		for key := range previous {
			if strings.HasPrefix(key, "commands:") && performanceCounterDelta(previous, current, key) == nil {
				return false
			}
		}
	}
	return true
}

func performanceHitPercent(hits, misses *uint64) *float64 {
	if hits == nil || misses == nil || (*hits == 0 && *misses == 0) {
		return nil
	}
	return performanceNumber(100 * float64(*hits) / (float64(*hits) + float64(*misses)))
}

func instancePerformanceSeries(samples []InstancePerformanceSample, coarse bool) []InstancePerformancePoint {
	points := make([]InstancePerformancePoint, 0, len(samples))
	for _, sample := range samples {
		last := len(points) - 1
		if sample.Values == nil {
			if last < 0 || points[last].Values != nil {
				points = append(points, InstancePerformancePoint{At: sample.SampledAt})
			}
			continue
		}
		point := InstancePerformancePoint{At: sample.SampledAt, Values: sample.Values}
		if last >= 0 && points[last].Values != nil {
			if sample.BreakBefore {
				middle := points[last].At.Add(sample.SampledAt.Sub(points[last].At) / 2)
				points = append(points, InstancePerformancePoint{At: middle})
			} else if coarse && points[last].At.Truncate(time.Minute).Equal(sample.SampledAt.Truncate(time.Minute)) {
				points[last] = point
				continue
			}
		}
		points = append(points, point)
	}
	return points
}
