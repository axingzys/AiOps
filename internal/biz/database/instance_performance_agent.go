package database

import (
	"context"
	"errors"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/pkg/agentdb"
)

const (
	PerformanceCollectorServer = "server"
	PerformanceCollectorAgent  = "agent"
	performanceAgentTrialTTL   = 5 * time.Minute
)

var (
	ErrPerformanceAgentAssignment = errors.New("数据库采集任务已变更")
	ErrPerformanceAgentPayload    = errors.New("无效的数据库采样结果")
	agentCredentialRefPattern     = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,64}$`)
)

type InstancePerformanceAgentTarget struct {
	HostID          uint   `json:"hostId"`
	HostName        string `json:"hostName"`
	Revision        string `json:"revision"`
	Address         string `json:"address"`
	CredentialRef   string `json:"credentialRef"`
	TargetKey       string `json:"targetKey"`
	ServerUUID      string `json:"serverUuid,omitempty"`
	ClusterIdentity string `json:"clusterIdentity,omitempty"`
	RedisMode       string `json:"redisMode,omitempty"`
}

type InstancePerformanceAgentTrial struct {
	InstancePerformanceAgentTarget
	RequestedAt   time.Time            `json:"requestedAt"`
	ExpiresAt     time.Time            `json:"expiresAt"`
	SampledAt     *time.Time           `json:"sampledAt,omitempty"`
	ProbeIdentity string               `json:"probeIdentity,omitempty"`
	Result        *agentdb.Performance `json:"result,omitempty"`
}

func performanceConfigInitial(instance *DatabaseInstance, now time.Time) InstancePerformanceConfig {
	return InstancePerformanceConfig{
		InstanceID: instance.ID, Engine: normalizeDBType(instance.DBType), Collector: PerformanceCollectorServer,
		IntervalSeconds: instancePerformanceDefaultInterval, ChangedAt: now, NextSampleAt: now,
	}
}

func (uc *UseCase) GetInstancePerformanceConfig(ctx context.Context, instanceID uint) (*InstancePerformanceConfig, error) {
	return uc.instancePerformanceRepo.GetConfig(ctx, instanceID)
}

func (uc *UseCase) ConfigureInstancePerformanceCollector(ctx context.Context, instanceID uint, engine string, enabled bool, intervalSeconds int, collector, trialRevision string, agentCapacity *bool) error {
	instance, err := uc.performanceInstance(ctx, instanceID, engine)
	if err != nil {
		return err
	}
	if intervalSeconds != 10 && intervalSeconds != instancePerformanceDefaultInterval {
		return errors.New("采样间隔应为 10 或 30 秒")
	}
	if enabled && instance.Status != DatabaseInstanceStatusEnabled {
		return errors.New("请先启用数据库实例")
	}
	now := time.Now().Truncate(time.Millisecond)
	initial := performanceConfigInitial(instance, now)
	targetKey := instancePerformanceTargetKey(instance)
	return uc.instancePerformanceRepo.UpdateConfig(ctx, initial, func(config *InstancePerformanceConfig) (bool, error) {
		capacityEnabled := config.AgentCapacityEnabled
		if agentCapacity != nil {
			capacityEnabled = *agentCapacity
		}
		mode := collector
		if mode == "" {
			mode = config.Collector
		}
		if mode == "" {
			mode = PerformanceCollectorServer
		}
		if mode != PerformanceCollectorServer && mode != PerformanceCollectorAgent {
			return false, errors.New("无效的性能采集方式")
		}
		if mode != PerformanceCollectorAgent {
			if agentCapacity != nil && *agentCapacity {
				return false, errors.New("需要先选择主机 Agent 采集")
			}
			capacityEnabled = false
		}
		if mode == PerformanceCollectorAgent {
			if trialRevision != "" {
				trial := config.AgentTrial
				if trial == nil || trial.Revision != trialRevision || trial.TargetKey != targetKey ||
					trial.Result == nil || trial.Result.Status != agentdb.StatusOK || !trial.ExpiresAt.After(now) {
					return false, errors.New("需要先完成当前实例的 Agent 试采")
				}
				binding := trial.InstancePerformanceAgentTarget
				switch initial.Engine {
				case DBTypeMySQL:
					binding.ServerUUID = trial.Result.Identity
				case DBTypePostgreSQL:
					binding.ClusterIdentity = trial.Result.ClusterIdentity
				case DBTypeRedis:
					binding.RedisMode = trial.Result.Mode
				}
				config.Agent, config.AgentHostID = &binding, binding.HostID
				config.AgentTrial, config.AgentTrialHostID = nil, 0
			} else if config.Collector != PerformanceCollectorAgent || config.Agent == nil ||
				(enabled && config.Agent.TargetKey != targetKey) {
				return false, errors.New("需要先完成当前实例的 Agent 试采")
			}
		}
		performanceChanged := trialRevision != "" || config.Collector != mode || config.Engine != initial.Engine ||
			config.Enabled != enabled || config.IntervalSeconds != intervalSeconds
		capacityChanged := config.AgentCapacityEnabled != capacityEnabled || trialRevision != ""
		if !performanceChanged && !capacityChanged {
			return false, nil
		}
		if capacityChanged {
			config.AgentCapacityEnabled = capacityEnabled
			config.AgentCapacityJob = nil
		}
		if performanceChanged {
			if mode == PerformanceCollectorAgent && config.Agent != nil {
				config.Agent.Revision = uuid.NewString()
			}
			config.Engine, config.Collector, config.Enabled = initial.Engine, mode, enabled
			config.IntervalSeconds, config.ChangedAt = intervalSeconds, now
			if config.ClaimToken == "" || !config.NextSampleAt.After(now) {
				config.NextSampleAt = now
			}
			config.ClaimToken, config.ConsecutiveFailures = "", 0
		}
		return true, nil
	})
}

func (uc *UseCase) StartInstancePerformanceAgentTrial(ctx context.Context, instanceID, hostID uint, hostName, address, credentialRef string) (*InstancePerformanceAgentTrial, error) {
	instance, err := uc.performanceInstance(ctx, instanceID, "")
	if err != nil {
		return nil, err
	}
	if instance.Status != DatabaseInstanceStatusEnabled {
		return nil, errors.New("请先启用数据库实例")
	}
	address, credentialRef = strings.TrimSpace(address), strings.TrimSpace(credentialRef)
	if address == "" {
		address = net.JoinHostPort(strings.TrimSpace(instance.Host), strconv.Itoa(instance.Port))
	}
	host, portText, err := net.SplitHostPort(address)
	port, portErr := strconv.Atoi(portText)
	if err != nil || host == "" || len(address) > 255 || strings.ContainsAny(host, " /\\@\r\n\t") || portErr != nil || port < 1 || port > 65535 {
		return nil, errors.New("无效的 Agent 数据库地址，请使用主机:端口")
	}
	if hostID == 0 || !agentCredentialRefPattern.MatchString(credentialRef) {
		return nil, errors.New("请选择 Agent 主机并填写有效的本机凭据名称")
	}
	now := time.Now().Truncate(time.Millisecond)
	targetKey := instancePerformanceTargetKey(instance)
	last, err := uc.instancePerformanceRepo.Latest(ctx, instanceID, targetKey, now.Add(-instancePerformanceRetention), true)
	if err != nil {
		return nil, err
	}
	trial := &InstancePerformanceAgentTrial{
		InstancePerformanceAgentTarget: InstancePerformanceAgentTarget{
			HostID: hostID, HostName: hostName, Revision: uuid.NewString(), TargetKey: targetKey,
			Address: net.JoinHostPort(host, strconv.Itoa(port)), CredentialRef: credentialRef,
		},
		RequestedAt: now, ExpiresAt: now.Add(performanceAgentTrialTTL),
	}
	if last != nil && last.Summary != nil {
		if normalizeDBType(instance.DBType) == DBTypePostgreSQL {
			trial.ProbeIdentity, trial.ClusterIdentity = last.Summary.ProbeIdentity, last.Summary.ClusterIdentity
		} else {
			trial.ProbeIdentity = last.Summary.Identity
		}
	}
	err = uc.instancePerformanceRepo.UpdateConfig(ctx, performanceConfigInitial(instance, now), func(config *InstancePerformanceConfig) (bool, error) {
		config.AgentTrialHostID, config.AgentTrial = hostID, trial
		return true, nil
	})
	return trial, err
}

func (uc *UseCase) InstancePerformanceAgentAssignments(ctx context.Context, hostID uint, version string) (agentdb.Assignment, error) {
	result := agentdb.Assignment{Performance: []agentdb.PerformanceTask{}}
	configs, err := uc.instancePerformanceRepo.ListAgentConfigs(ctx, hostID)
	if err != nil {
		return result, err
	}
	now := time.Now()
	for _, cfg := range configs {
		instance, err := uc.instanceRepo.GetByID(ctx, cfg.InstanceID)
		if err != nil {
			return result, err
		}
		if instance == nil || instance.Status != DatabaseInstanceStatusEnabled {
			continue
		}
		engine := normalizeDBType(instance.DBType)
		if cfg.Engine != engine || !agentdb.EngineSupported(engine) ||
			!agentdb.SupportsVersion(version, agentdb.RequiredVersion(engine, false)) {
			continue
		}
		targetKey := instancePerformanceTargetKey(instance)
		options, optionsErr := uc.agentDatabaseOptions(ctx, instance)
		if optionsErr != nil {
			continue
		}
		if cfg.Collector == PerformanceCollectorAgent && cfg.AgentHostID == hostID &&
			cfg.Agent != nil && cfg.Agent.TargetKey == targetKey {
			if cfg.Enabled {
				result.Performance = append(result.Performance, performanceAgentTask(instance, cfg.Agent, options, cfg.IntervalSeconds, false))
			}
			if cfg.AgentCapacityEnabled && agentdb.SupportsVersion(version, agentdb.RequiredVersion(engine, true)) {
				task, err := uc.agentCapacityAssignment(ctx, instance, &cfg, options)
				if err != nil && !errors.Is(err, ErrPerformanceAgentAssignment) {
					return result, err
				}
				if task != nil {
					result.Capacity = append(result.Capacity, *task)
				}
			}
		}
		trial := cfg.AgentTrial
		if cfg.AgentTrialHostID == hostID && trial != nil && trial.Result == nil &&
			trial.ExpiresAt.After(now) && trial.TargetKey == targetKey {
			result.Performance = append(result.Performance, performanceAgentTask(instance, &trial.InstancePerformanceAgentTarget, options, cfg.IntervalSeconds, true))
		}
	}
	return result, nil
}

func performanceAgentTask(instance *DatabaseInstance, target *InstancePerformanceAgentTarget, options agentdb.Options, interval int, trial bool) agentdb.PerformanceTask {
	return agentdb.PerformanceTask{
		InstanceID: instance.ID, Revision: target.Revision, Address: target.Address, CredentialRef: target.CredentialRef,
		Engine: normalizeDBType(instance.DBType), TLS: instance.TLSEnabled, IntervalSeconds: interval, Trial: trial, Options: options,
	}
}

func (uc *UseCase) agentDatabaseOptions(ctx context.Context, instance *DatabaseInstance) (agentdb.Options, error) {
	switch normalizeDBType(instance.DBType) {
	case DBTypePostgreSQL:
		target, err := uc.ResolveDatabaseTarget(ctx, instance.ID, "")
		return agentdb.Options{Database: target.InitialDatabase}, err
	case DBTypeRedis:
		params, err := parseConnectionParams(instance)
		if err != nil {
			return agentdb.Options{}, err
		}
		db, err := resolveRedisDBIndex(instance, "", false)
		if err != nil {
			return agentdb.Options{}, err
		}
		return agentdb.Options{
			RedisDB:            db,
			InsecureSkipVerify: connectionParamBool(params, false, "insecureSkipVerify", "insecure_skip_verify"),
			SentinelMaster:     connectionParamString(params, "masterName", "master_name", "sentinelMasterName", "sentinel_master_name"),
			SentinelAddresses:  connectionParamStringList(params, "sentinelAddrs", "sentinel_addrs", "sentinels", "sentinelNodes", "sentinel_nodes"),
		}, nil
	default:
		return agentdb.Options{}, nil
	}
}

func (uc *UseCase) ReportInstancePerformanceAgent(ctx context.Context, hostID uint, report agentdb.PerformanceReport) error {
	now := time.Now()
	_, revisionErr := uuid.Parse(report.Revision)
	if hostID == 0 || report.InstanceID == 0 || revisionErr != nil ||
		report.SampledAt.Before(now.Add(-2*time.Minute)) || report.SampledAt.After(now.Add(2*time.Second)) || !report.Valid() {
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
	sampled := report.SampledAt.Truncate(time.Millisecond)
	config, err := uc.instancePerformanceRepo.GetConfig(ctx, instance.ID)
	if err != nil {
		return err
	}
	if config == nil {
		return ErrPerformanceAgentAssignment
	}
	if config.AgentTrialHostID == hostID && config.AgentTrial != nil && config.AgentTrial.Revision == report.Revision {
		return uc.instancePerformanceRepo.UpdateConfig(ctx, performanceConfigInitial(instance, now), func(current *InstancePerformanceConfig) (bool, error) {
			trial := current.AgentTrial
			if current.AgentTrialHostID != hostID || trial == nil || trial.Revision != report.Revision ||
				trial.TargetKey != targetKey || !trial.ExpiresAt.After(now) || sampled.Before(trial.RequestedAt) {
				return false, ErrPerformanceAgentAssignment
			}
			if trial.Result != nil {
				return false, nil
			}
			if report.Result.Status == agentdb.StatusOK && !sameTrialTarget(engine, trial, report.Result) {
				report.Result = agentdb.Performance{Status: agentdb.StatusIdentityChanged}
			}
			trial.Result, trial.SampledAt = &report.Result, &sampled
			return true, nil
		})
	}
	sample := &InstancePerformanceSample{
		InstanceID: instance.ID, Engine: engine, TargetKey: targetKey, SampledAt: sampled, Collector: PerformanceCollectorAgent,
	}
	sample.Status = applyAgentPerformance(sample, report.Result)
	return uc.instancePerformanceRepo.StoreAgentSample(ctx, hostID, report.Revision, sample)
}

func sameTrialTarget(engine string, trial *InstancePerformanceAgentTrial, result agentdb.Performance) bool {
	reference, received := trial.ProbeIdentity, result.Identity
	if engine == DBTypePostgreSQL {
		received = result.ProbeIdentity
		if trial.ClusterIdentity != "" && result.ClusterIdentity != "" && trial.ClusterIdentity != result.ClusterIdentity {
			return false
		}
	} else if engine == DBTypeMySQL && reference == "" {
		// Trials created by the previous server used this field.
		reference = trial.ServerUUID
	}
	return reference == "" || reference == received
}

func PrepareAgentPerformanceSample(config *InstancePerformanceConfig, sample, previous *InstancePerformanceSample) {
	if sample.Status != InstancePerformanceOK {
		return
	}
	if (config.Engine == DBTypeMySQL && config.Agent.ServerUUID != sample.Summary.Identity) ||
		(config.Engine == DBTypePostgreSQL && config.Agent.ClusterIdentity != "" && config.Agent.ClusterIdentity != sample.Summary.ClusterIdentity) ||
		(config.Engine == DBTypeRedis && config.Agent.RedisMode != "" && config.Agent.RedisMode != sample.Summary.Mode) {
		sample.Status, sample.Summary, sample.Counters = agentdb.StatusIdentityChanged, nil, nil
		return
	}
	deriveInstancePerformanceValues(config.Engine, sample, previous, *config)
}
