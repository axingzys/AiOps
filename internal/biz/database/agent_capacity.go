package database

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/pkg/agentdb"
)

const (
	agentCapacityPending  = "pending"
	agentCapacityInterval = 6 * time.Hour
	agentCapacityWindow   = 65 * time.Second
	agentCapacityRetry    = 5 * time.Minute
)

type InstanceAgentCapacityJob struct {
	ID           string                     `json:"id"`
	DatabaseName string                     `json:"databaseName,omitempty"`
	AllDatabases bool                       `json:"allDatabases,omitempty"`
	Status       string                     `json:"status"`
	RequestedAt  time.Time                  `json:"requestedAt"`
	ExpiresAt    time.Time                  `json:"expiresAt"`
	NextAt       time.Time                  `json:"nextAt"`
	Result       *DatabaseCapacityCollectVO `json:"result,omitempty"`
}

func (uc *UseCase) agentCapacityEnabled(ctx context.Context, instance *DatabaseInstance) (bool, error) {
	if uc.instancePerformanceRepo == nil || !agentdb.EngineSupported(normalizeDBType(instance.DBType)) {
		return false, nil
	}
	config, err := uc.instancePerformanceRepo.GetConfig(ctx, instance.ID)
	return config != nil && config.Engine == normalizeDBType(instance.DBType) &&
		config.Collector == PerformanceCollectorAgent && config.AgentCapacityEnabled, err
}

func (uc *UseCase) queueAgentCapacity(ctx context.Context, instance *DatabaseInstance, force bool) (*InstanceAgentCapacityJob, error) {
	now := time.Now().Truncate(time.Millisecond)
	targetKey := instancePerformanceTargetKey(instance)
	engine := normalizeDBType(instance.DBType)
	databaseName := ""
	if force && engine == DBTypePostgreSQL {
		databaseName = DatabaseNameForInstance(ctx, instance.ID)
	}
	allDatabases := engine == DBTypePostgreSQL && instance.ShowAllDatabases && databaseName == ""
	var result *InstanceAgentCapacityJob
	err := uc.instancePerformanceRepo.UpdateConfig(ctx, performanceConfigInitial(instance, now), func(config *InstancePerformanceConfig) (bool, error) {
		if config.Collector != PerformanceCollectorAgent || !config.AgentCapacityEnabled || config.Agent == nil ||
			config.Engine != engine || config.Agent.TargetKey != targetKey || instance.Status != DatabaseInstanceStatusEnabled {
			return false, ErrPerformanceAgentAssignment
		}
		current := config.AgentCapacityJob
		if current != nil {
			if current.Status == agentCapacityPending && current.ExpiresAt.After(now) {
				if force && (current.DatabaseName != databaseName || current.AllDatabases != allDatabases) {
					return false, errors.New("Agent 正在采集该实例的其他容量范围，请稍后重试")
				}
				result = current
				return false, nil
			}
			if !force && current.NextAt.After(now) {
				result = current
				return false, nil
			}
		}
		result = &InstanceAgentCapacityJob{
			ID: uuid.NewString(), Status: agentCapacityPending, RequestedAt: now,
			ExpiresAt: now.Add(agentCapacityWindow), NextAt: now.Add(agentCapacityRetry),
			DatabaseName: databaseName, AllDatabases: allDatabases,
		}
		if databaseName != "" && instance.ShowAllDatabases && current != nil && current.NextAt.After(now) {
			result.NextAt = current.NextAt
		}
		config.AgentCapacityJob = result
		return true, nil
	})
	return result, err
}

func (uc *UseCase) agentCapacityAssignment(ctx context.Context, instance *DatabaseInstance, config *InstancePerformanceConfig, options agentdb.Options) (*agentdb.CapacityTask, error) {
	now := time.Now()
	job := config.AgentCapacityJob
	// Most config polls find a recently completed or failed job and only read the config.
	if job == nil || !job.NextAt.After(now) {
		var err error
		job, err = uc.queueAgentCapacity(ctx, instance, false)
		if err != nil {
			return nil, err
		}
		fresh, err := uc.instancePerformanceRepo.GetConfig(ctx, instance.ID)
		if err != nil {
			return nil, err
		}
		if fresh == nil || fresh.Agent == nil || fresh.AgentHostID != config.AgentHostID ||
			fresh.AgentCapacityJob == nil || fresh.AgentCapacityJob.ID != job.ID || !fresh.AgentCapacityEnabled ||
			fresh.Agent.TargetKey != instancePerformanceTargetKey(instance) {
			return nil, ErrPerformanceAgentAssignment
		}
		config = fresh
	}
	if job.Status != agentCapacityPending || !job.ExpiresAt.After(now) {
		return nil, nil
	}
	return &agentdb.CapacityTask{
		InstanceID: instance.ID, RequestID: job.ID, Address: config.Agent.Address,
		Engine: normalizeDBType(instance.DBType), CredentialRef: config.Agent.CredentialRef, TLS: instance.TLSEnabled,
		Options: options, DatabaseName: job.DatabaseName, AllDatabases: job.AllDatabases,
	}, nil
}

func (uc *UseCase) ReportAgentCapacity(ctx context.Context, hostID uint, report agentdb.CapacityReport) error {
	now := time.Now()
	if _, err := uuid.Parse(report.RequestID); err != nil || hostID == 0 || report.InstanceID == 0 ||
		report.SampledAt.Before(now.Add(-agentCapacityWindow)) || report.SampledAt.After(now.Add(2*time.Second)) || !report.Valid() {
		return ErrPerformanceAgentPayload
	}
	instance, err := uc.instanceRepo.GetByID(ctx, report.InstanceID)
	if err != nil {
		return err
	}
	engine := agentdb.ReportEngine(report.Engine)
	if instance == nil || normalizeDBType(instance.DBType) != engine || instance.Status != DatabaseInstanceStatusEnabled {
		return ErrPerformanceAgentAssignment
	}
	targetKey := instancePerformanceTargetKey(instance)
	_, instance, err = uc.resolveDatabaseInstance(ctx, instance)
	if err != nil {
		return err
	}
	collectedAt := report.SampledAt.In(time.Local).Truncate(time.Millisecond)
	return uc.instancePerformanceRepo.CompleteAgentCapacity(ctx, instance.ID, hostID, targetKey, report.RequestID, collectedAt,
		func(config *InstancePerformanceConfig) ([]*DatabaseCapacitySnapshot, error) {
			job := config.AgentCapacityJob
			if config.Engine != engine {
				return nil, ErrPerformanceAgentAssignment
			}
			job.Status = report.Status
			if report.Status != agentdb.StatusOK && (job.DatabaseName == "" || !instance.ShowAllDatabases) {
				job.NextAt = now.Add(agentCapacityRetry)
			}
			if report.Status != agentdb.StatusOK {
				return nil, nil
			}
			if !capacityTargetMatches(config.Agent, report) {
				job.Status = agentdb.StatusIdentityChanged
				return nil, nil
			}
			snapshots, result, err := buildAgentCapacitySnapshots(instance, job, report, collectedAt)
			if err != nil {
				return nil, err
			}
			if job.DatabaseName == "" || !instance.ShowAllDatabases {
				job.NextAt = collectedAt.Add(agentCapacityInterval)
			}
			job.Result = result
			job.Result.Message = "Agent 容量快照采集完成"
			return snapshots, nil
		})
}

func capacityTargetMatches(target *InstancePerformanceAgentTarget, report agentdb.CapacityReport) bool {
	switch agentdb.ReportEngine(report.Engine) {
	case DBTypeMySQL:
		return report.Catalog.Identity == target.ServerUUID
	case DBTypePostgreSQL:
		return target.ClusterIdentity == "" || target.ClusterIdentity == report.PostgreSQL.ClusterIdentity
	case DBTypeRedis:
		return target.RedisMode == "" || target.RedisMode == report.Redis.Mode
	default:
		return false
	}
}

func buildAgentCapacitySnapshots(instance *DatabaseInstance, job *InstanceAgentCapacityJob, report agentdb.CapacityReport, at time.Time) ([]*DatabaseCapacitySnapshot, *DatabaseCapacityCollectVO, error) {
	switch agentdb.ReportEngine(report.Engine) {
	case DBTypeMySQL:
		schemas, tables := sqlCapacityObjects(report.Catalog.Schemas, report.Catalog.Tables, instance.ID, at)
		snapshots := buildCapacitySnapshots(instance, schemas, tables, at)
		return snapshots, capacityCollectResult(instance, snapshots, schemas, tables, at, mysqlCapacityNote(report.Catalog.Fresh)), nil
	case DBTypePostgreSQL:
		return buildAgentPostgreSQLCapacitySnapshots(instance, job, report.PostgreSQL, at)
	case DBTypeRedis:
		raw := report.Redis
		data := &redisCapacityData{
			usedMemory: raw.UsedMemory, usedMemoryDataset: raw.DatasetMemory, keyspaces: make(map[int]*redisKeyspaceAggregate, len(raw.KeyCounts)),
		}
		for db, count := range raw.KeyCounts {
			data.keyspaces[db] = &redisKeyspaceAggregate{dbIndex: db, keyCount: count}
		}
		for _, key := range raw.Keys {
			data.keys = append(data.keys, &DatabaseRedisKeySample{
				DBIndex: key.DBIndex, KeyspaceName: redisSchemaName(key.DBIndex), KeyName: key.Name,
				MemoryUsageBytes: key.MemoryBytes, ValueSize: key.ValueSize,
			})
		}
		snapshots := compactCapacityDetails(buildRedisCapacitySnapshots(instance, data, at), 100)
		result := capacityCollectResult(instance, snapshots, nil, nil, at, "")
		initial := findInstanceCapacitySnapshot(snapshots)
		result.SchemaCount, result.TableCount = initial.SchemaCount, initial.TableCount
		return snapshots, result, nil
	default:
		return nil, nil, ErrPerformanceAgentPayload
	}
}

func buildAgentPostgreSQLCapacitySnapshots(instance *DatabaseInstance, job *InstanceAgentCapacityJob, catalog *agentdb.PostgreSQLCapacity, at time.Time) ([]*DatabaseCapacitySnapshot, *DatabaseCapacityCollectVO, error) {
	name := job.DatabaseName
	if name == "" {
		name = instance.ConnectionDatabase
	}
	if catalog.InitialDatabase != instance.ConnectionDatabase ||
		job.AllDatabases != (instance.ShowAllDatabases && job.DatabaseName == "") ||
		(!job.AllDatabases && (len(catalog.Databases) != 1 || catalog.Databases[0].Name != name)) {
		return nil, nil, ErrPerformanceAgentPayload
	}
	var snapshots []*DatabaseCapacitySnapshot
	var result *DatabaseCapacityCollectVO
	for _, db := range catalog.Databases {
		target := *instance
		target.ConnectionDatabase = db.Name
		schemas, tables := sqlCapacityObjects(db.Schemas, db.Tables, instance.ID, at)
		items := buildCapacitySnapshots(&target, schemas, tables, at)
		snapshots = append(snapshots, items...)
		if db.Name == name {
			result = capacityCollectResult(&target, items, schemas, tables, at, "")
		}
	}
	if result == nil {
		return nil, nil, ErrPerformanceAgentPayload
	}
	return snapshots, result, nil
}

func (uc *UseCase) waitAgentCapacity(ctx context.Context, instanceID uint, job *InstanceAgentCapacityJob) (*DatabaseCapacityCollectVO, error) {
	// The browser's existing request timeout is 60 seconds. A job can still
	// finish after the browser leaves and the next refresh will find it.
	wait, cancel := context.WithTimeout(ctx, 48*time.Second)
	defer cancel()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for wait.Err() == nil {
		config, err := uc.instancePerformanceRepo.GetConfig(wait, instanceID)
		if err != nil {
			return nil, err
		}
		if config == nil || !config.AgentCapacityEnabled || config.AgentCapacityJob == nil || config.AgentCapacityJob.ID != job.ID {
			return nil, ErrPerformanceAgentAssignment
		}
		current := config.AgentCapacityJob
		switch current.Status {
		case agentdb.StatusOK:
			if current.Result == nil {
				return nil, errors.New("Agent 容量快照结果不完整")
			}
			return current.Result, nil
		case agentCapacityPending:
		case agentdb.StatusIdentityChanged:
			return nil, errors.New("Agent 数据库实例与已绑定的采集目标不一致")
		case agentdb.StatusCredentials, agentdb.StatusPermissionDenied:
			return nil, errors.New("Agent 容量采集凭据或权限不可用")
		case agentdb.StatusIncomplete:
			return nil, errors.New("Agent 容量采集范围不完整")
		case agentdb.StatusCapacityTooLarge:
			return nil, agentdb.ErrCapacityTooLarge
		default:
			return nil, errors.New("Agent 容量采集失败")
		}
		select {
		case <-wait.Done():
		case <-ticker.C:
		}
	}
	return nil, errors.New("Agent 尚未返回容量快照，请刷新容量趋势")
}
