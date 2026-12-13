package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/internal/conf"
	assetdata "github.com/ydcloud-dy/opshub/internal/data/asset"
	"github.com/ydcloud-dy/opshub/pkg/agentprocess"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	hostAlertMetricCPUUsage           = "cpu_usage"
	hostAlertMetricMemoryUsage        = "memory_usage"
	hostAlertMetricMemoryAvailable    = "memory_available_percent"
	hostAlertMetricDiskUsage          = "disk_usage"
	hostAlertMetricDiskIOAwait        = "disk_io_await"
	hostAlertMetricDiskIOPressure     = "disk_io_pressure"
	hostAlertMetricInodeUsage         = "inode_usage"
	hostAlertMetricFilesystemReadonly = "filesystem_readonly"
	hostAlertMetricCPUIOWait          = "cpu_iowait"
	hostAlertMetricLoadPerCore        = "load_per_core"
	hostAlertMetricNetworkErrorsRate  = "network_errors_rate"
	hostAlertMetricNetworkDropsRate   = "network_drops_rate"
	hostAlertMetricAgentOffline       = "agent_offline"
	hostAlertMetricAgentReportStale   = "agent_report_stale"
	hostAlertMetricPromTargetDown     = "prometheus_target_down"
	hostAlertMetricAgentMetricsStale  = "agent_metrics_stale"
	hostAlertMetricProcessMissing     = "process_missing"
	hostAlertMetricProcessCPUUsage    = "process_cpu_usage"
	hostAlertMetricProcessMemoryUsage = "process_memory_usage"
	hostAlertMetricProcessRestarted   = "process_restarted"
	hostAlertMetricPortListen         = "port_listen"
	hostAlertMetricHTTPHealth         = "http_health"
	hostAlertMetricSmartHealth        = "smart_health"
	hostAlertMetricDiskTemperature    = "disk_temperature"
	hostAlertMetricJVMHeapUsage       = "jvm_heap_usage"
	hostAlertMetricJVMThreadCount     = "jvm_thread_count"
	hostAlertMetricJVMGCTimeRate      = "jvm_gc_time_rate"

	hostAlertDefaultWindowSeconds  = 300
	hostAlertDefaultRepeatInterval = 600
	hostAlertDefaultDatasource     = "db_snapshot"
	hostAlertDefaultAggregation    = "avg"
	hostAlertNoDataPolicyIgnore    = "ignore"
	hostAlertNoDataPolicyAlert     = "alert"
)

var (
	hostAlertEvidenceSensitiveKeyValuePattern = regexp.MustCompile(`(?i)((?:^|\s)(?:--|-D)?[A-Za-z0-9_.-]*(?:password|passwd|pwd|token|secret|access[-_]?key|private[-_]?key|authorization|credential)[A-Za-z0-9_.-]*\s*=\s*)("[^"]*"|'[^']*'|[^\s]+)`)
	hostAlertEvidenceSensitiveFlagPattern     = regexp.MustCompile(`(?i)((?:^|\s)--(?:password|passwd|pwd|token|secret|access[-_]?key|private[-_]?key|authorization|credential)\s+)("[^"]*"|'[^']*'|[^\s]+)`)
)

type HostAlertService struct {
	processPreviewCollector func(context.Context, *assetbiz.Host, agentprocess.Request) (agentprocess.Result, error)
	selfGatewayLookup       func(context.Context, uint) *assetbiz.AgentSiteGateway
	db                      *gorm.DB
	dispatcher              *AlertDispatcher
	promCfg                 conf.PrometheusConfig
	agentReportInterval     time.Duration
}

type HostAlertIncidentListResult struct {
	List     []model.AlertIncident `json:"list"`
	Total    int64                 `json:"total"`
	Page     int                   `json:"page"`
	PageSize int                   `json:"pageSize"`
}

type hostAlertRuleConfig struct {
	WindowSeconds    int
	Aggregation      string
	TriggerCount     int
	TriggerTotal     int
	RecoverThreshold float64
	RecoverCount     int
	RepeatInterval   time.Duration
	Datasource       string
	DimensionKey     string
	DimensionValue   string
	NoDataPolicy     string
}

type hostAlertEvaluation struct {
	UnavailableReason string
	Alerting          bool
	Recovering        bool
	CurrentValue      float64
	Threshold         float64
	RecoverThreshold  float64
	DimensionKey      string
	DimensionValue    string
	Summary           string
	TriggerMessage    string
	RecoveryMessage   string
	ExtraEvidence     map[string]any
}

type HostAlertRuleTemplate struct {
	Key              string                      `json:"key"`
	Name             string                      `json:"name"`
	Metric           string                      `json:"metric"`
	Datasource       string                      `json:"datasource"`
	Threshold        float64                     `json:"threshold"`
	RecoverThreshold float64                     `json:"recoverThreshold"`
	WindowSeconds    int                         `json:"windowSeconds"`
	Aggregation      string                      `json:"aggregation"`
	TriggerCount     int                         `json:"triggerCount"`
	TriggerTotal     int                         `json:"triggerTotal"`
	RecoverCount     int                         `json:"recoverCount"`
	RepeatInterval   int                         `json:"repeatInterval"`
	Severity         string                      `json:"severity"`
	DimensionKey     string                      `json:"dimensionKey,omitempty"`
	NoDataPolicy     string                      `json:"noDataPolicy,omitempty"`
	WatchConfig      *model.HostAlertWatchConfig `json:"watchConfig,omitempty"`
	Tags             []string                    `json:"tags,omitempty"`
}

type HostAlertRulePreviewResult struct {
	Items                    []HostAlertRulePreviewItem `json:"items"`
	Total                    int                        `json:"total"`
	Alerting                 int                        `json:"alerting"`
	RetryAfterSeconds        int                        `json:"retryAfterSeconds,omitempty"`
	CollectionTimeoutSeconds int                        `json:"collectionTimeoutSeconds,omitempty"`
}

type HostAlertRulePreviewItem struct {
	HostID               uint       `json:"hostId"`
	HostName             string     `json:"hostName"`
	HostTarget           string     `json:"hostTarget"`
	Available            bool       `json:"available"`
	WaitingForCollection bool       `json:"waitingForCollection,omitempty"`
	Alerting             bool       `json:"alerting"`
	Recovering           bool       `json:"recovering"`
	CurrentValue         *float64   `json:"currentValue,omitempty"`
	Threshold            float64    `json:"threshold"`
	DimensionKey         string     `json:"dimensionKey,omitempty"`
	DimensionValue       string     `json:"dimensionValue,omitempty"`
	Summary              string     `json:"summary"`
	CollectedAt          *time.Time `json:"collectedAt,omitempty"`
	DataSource           string     `json:"dataSource,omitempty"`
}

type hostAlertIncidentAnnotations struct {
	TriggerSamples []bool `json:"triggerSamples,omitempty"`
	RecoverSamples []bool `json:"recoverSamples,omitempty"`
	Evidence       any    `json:"evidence,omitempty"`
}

type hostAlertAction string

const (
	hostAlertActionNone    hostAlertAction = ""
	hostAlertActionTrigger hostAlertAction = "trigger"
	hostAlertActionRepeat  hostAlertAction = "repeat"
	hostAlertActionRecover hostAlertAction = "recover"
)

func NewHostAlertService(db *gorm.DB) *HostAlertService {
	var promCfg conf.PrometheusConfig
	agentReportInterval := 60 * time.Second
	var processCollector func(context.Context, *assetbiz.Host, agentprocess.Request) (agentprocess.Result, error)
	if cfg := conf.Get(); cfg != nil {
		promCfg = cfg.Monitoring.Prometheus
		agentReportInterval = time.Duration(cfg.Agent.GetReportIntervalSeconds()) * time.Second
		hostUseCase := assetbiz.NewHostUseCase(nil, nil, nil, nil, assetdata.NewAssetAgentRepo(db), assetdata.NewAssetHostInventoryRepo(db), promCfg, []byte(cfg.Server.JWTSecret))
		processCollector = hostUseCase.PreviewAgentProcesses
	}
	return &HostAlertService{
		processPreviewCollector: processCollector,
		db:                      db,
		dispatcher:              NewAlertDispatcher(db),
		promCfg:                 promCfg,
		agentReportInterval:     agentReportInterval,
	}
}

func newHostAlertServiceForTest(db *gorm.DB, promCfg conf.PrometheusConfig) *HostAlertService {
	return &HostAlertService{
		db:                  db,
		dispatcher:          NewAlertDispatcher(db),
		promCfg:             promCfg,
		agentReportInterval: 60 * time.Second,
	}
}

func (s *HostAlertService) ListRules(ctx context.Context) ([]model.HostAlertRule, error) {
	var rules []model.HostAlertRule
	if err := s.db.WithContext(ctx).Order("updated_at DESC").Find(&rules).Error; err != nil {
		return nil, err
	}
	for i := range rules {
		decodeHostAlertRuleRuntimeFields(&rules[i])
		applyHostAlertRuleResponseDefaults(&rules[i])
	}
	return rules, nil
}

func (s *HostAlertService) GetRule(ctx context.Context, id uint) (*model.HostAlertRule, error) {
	var rule model.HostAlertRule
	if err := s.db.WithContext(ctx).First(&rule, id).Error; err != nil {
		return nil, err
	}
	decodeHostAlertRuleRuntimeFields(&rule)
	applyHostAlertRuleResponseDefaults(&rule)
	return &rule, nil
}

func (s *HostAlertService) CreateRule(ctx context.Context, rule *model.HostAlertRule) error {
	enabled := rule.Enabled
	now := time.Now().Truncate(time.Millisecond)
	rule.ID, rule.Revision = 0, 1
	rule.CreatedAt, rule.UpdatedAt, rule.EnabledAt = now, now, nil
	if enabled {
		rule.EnabledAt = &now
	}
	applyHostAlertRuleSaveDefaults(rule)
	encodeHostAlertRuleRuntimeFields(rule)
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(rule).Error; err != nil {
			return err
		}
		// Persist an explicit false as well; GORM applies the model's true default.
		rule.Enabled = enabled
		if err := tx.Model(rule).Update("enabled", enabled).Error; err != nil {
			return err
		}
		if err := recordHostAlertRuleEvent(tx, rule, nil, "created", now); err != nil {
			return err
		}
		state, reason := "pending", "规则已启用，等待首次采样"
		if !enabled {
			state, reason = "disabled", "规则已停用"
		}
		return closeHostMonitorSpans(tx, rule, state, reason, now)
	}); err != nil {
		return err
	}
	decodeHostAlertRuleRuntimeFields(rule)
	applyHostAlertRuleResponseDefaults(rule)
	return nil
}

func (s *HostAlertService) UpdateRule(ctx context.Context, id uint, req *model.HostAlertRule) (*model.HostAlertRule, error) {
	return s.UpdateRuleForScope(ctx, id, req, nil)
}

func (s *HostAlertService) UpdateRuleForScope(ctx context.Context, id uint, req *model.HostAlertRule, allowedHostIDs []uint) (*model.HostAlertRule, error) {
	if !HostAlertRuleWithinScope(req, allowedHostIDs) {
		return nil, ErrHostAlertScopeDenied
	}

	var current model.HostAlertRule
	rule := &current
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(rule, id).Error; err != nil {
			return err
		}
		decodeHostAlertRuleRuntimeFields(rule)
		if !HostAlertRuleWithinScope(rule, allowedHostIDs) {
			return ErrHostAlertScopeDenied
		}
		applyHostAlertRuleResponseDefaults(rule)
		before := inspectionMonitorRule(rule)
		previousEvaluation, previousEnabled := hostAlertEvaluationIdentity(rule), rule.Enabled
		rule.Name = req.Name
		rule.HostID = req.HostID
		rule.HostIDs = req.HostIDs
		rule.Metric = req.Metric
		rule.Threshold = req.Threshold
		rule.AlertInterval = req.AlertInterval
		rule.WindowSeconds = req.WindowSeconds
		rule.Aggregation = req.Aggregation
		rule.TriggerCount = req.TriggerCount
		rule.TriggerTotal = req.TriggerTotal
		rule.RecoverThreshold = req.RecoverThreshold
		rule.RecoverCount = req.RecoverCount
		rule.RepeatInterval = req.RepeatInterval
		rule.Datasource = req.Datasource
		rule.DimensionKey = req.DimensionKey
		rule.DimensionValue = req.DimensionValue
		rule.NoDataPolicy = req.NoDataPolicy
		rule.Severity = req.Severity
		rule.Enabled = req.Enabled
		rule.Description = req.Description
		rule.WatchConfig = req.WatchConfig
		rule.MaintenanceWindows = req.MaintenanceWindows
		rule.SuppressForMinutes = req.SuppressForMinutes
		rule.GroupKey = req.GroupKey
		rule.NotificationTemplate = req.NotificationTemplate
		rule.ChannelIDs = sanitizeChannelIDs(req.ChannelIDs)

		applyHostAlertRuleSaveDefaults(rule)
		encodeHostAlertRuleRuntimeFields(rule)
		now := time.Now().Truncate(time.Millisecond)
		if rule.Enabled && !previousEnabled {
			rule.EnabledAt = &now
		}
		after := inspectionMonitorRule(rule)
		beforeJSON, _ := json.Marshal(before)
		afterJSON, _ := json.Marshal(after)
		changed := string(beforeJSON) != string(afterJSON)
		if changed {
			rule.Revision++
		}
		if err := tx.Save(rule).Error; err != nil {
			return err
		}
		if changed {
			action := "updated"
			if rule.Enabled != previousEnabled {
				action = "disabled"
				if rule.Enabled {
					action = "enabled"
				}
			}
			if err := recordHostAlertRuleEvent(tx, rule, &before, action, now); err != nil {
				return err
			}
		}
		if !rule.Enabled {
			if changed {
				if err := closeHostMonitorSpans(tx, rule, "disabled", "规则已停用", now); err != nil {
					return err
				}
			}
			return closeHostAlertOccurrences(tx, rule.ID, "规则已停用")
		}
		if previousEvaluation != hostAlertEvaluationIdentity(rule) {
			if err := closeHostMonitorSpans(tx, rule, "changed", "规则配置已调整，等待采样", now); err != nil {
				return err
			}
			return closeHostAlertOccurrences(tx, rule.ID, "规则配置已调整")
		}
		if !previousEnabled {
			return closeHostMonitorSpans(tx, rule, "pending", "规则已启用，等待采样", now)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	decodeHostAlertRuleRuntimeFields(rule)
	applyHostAlertRuleResponseDefaults(rule)
	return rule, nil
}

var ErrHostAlertScopeDenied = errors.New("主机告警目标不在授权范围内")

func (s *HostAlertService) DeleteRule(ctx context.Context, id uint) error {
	return s.DeleteRuleForScope(ctx, id, nil)
}

func (s *HostAlertService) DeleteRuleForScope(ctx context.Context, id uint, allowedHostIDs []uint) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var rule model.HostAlertRule
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&rule, id).Error; err != nil {
			return err
		}
		decodeHostAlertRuleRuntimeFields(&rule)
		if !HostAlertRuleWithinScope(&rule, allowedHostIDs) {
			return ErrHostAlertScopeDenied
		}
		before := inspectionMonitorRule(&rule)
		rule.Enabled, rule.Revision = false, rule.Revision+1
		now := time.Now().Truncate(time.Millisecond)
		if err := recordHostAlertRuleEvent(tx, &rule, &before, "deleted", now); err != nil {
			return err
		}
		if err := closeHostMonitorSpans(tx, &rule, "deleted", "规则已删除", now); err != nil {
			return err
		}
		if err := closeHostAlertOccurrences(tx, id, "规则已删除"); err != nil {
			return err
		}
		if err := tx.Delete(&model.HostAlertRule{}, id).Error; err != nil {
			return err
		}
		return tx.Where("rule_id = ?", id).Delete(&model.AlertIncident{}).Error
	})
}

func (s *HostAlertService) GetStats(ctx context.Context) (map[string]int64, error) {
	return s.GetStatsForScope(ctx, nil)
}

func (s *HostAlertService) GetStatsForScope(ctx context.Context, allowedHostIDs []uint) (map[string]int64, error) {
	if allowedHostIDs != nil {
		rules, err := s.ListRules(ctx)
		if err != nil {
			return nil, err
		}
		var total, enabled, firing int64
		for i := range rules {
			if HostAlertRuleWithinScope(&rules[i], allowedHostIDs) {
				total++
				if rules[i].Enabled {
					enabled++
				}
			}
		}
		err = applyActiveFiringHostAlertFilter(
			s.db.WithContext(ctx).Model(&model.AlertIncident{}).
				Where("status = ? AND host_id IN ?", model.AlertIncidentStatusFiring, allowedHostIDs),
		).Count(&firing).Error
		return map[string]int64{"total": total, "enabled": enabled, "disabled": total - enabled, "firing": firing}, err
	}

	var total int64
	if err := s.db.WithContext(ctx).Model(&model.HostAlertRule{}).Count(&total).Error; err != nil {
		return nil, err
	}
	var enabled int64
	if err := s.db.WithContext(ctx).Model(&model.HostAlertRule{}).Where("enabled = ?", true).Count(&enabled).Error; err != nil {
		return nil, err
	}
	var firing int64
	if err := applyActiveFiringHostAlertFilter(
		s.db.WithContext(ctx).Model(&model.AlertIncident{}).
			Where("status = ?", model.AlertIncidentStatusFiring),
	).Count(&firing).Error; err != nil {
		return nil, err
	}
	return map[string]int64{
		"total":    total,
		"enabled":  enabled,
		"disabled": total - enabled,
		"firing":   firing,
	}, nil
}

func (s *HostAlertService) ListRuleTemplates(ctx context.Context) ([]HostAlertRuleTemplate, error) {
	reportSeconds := int(s.agentReportInterval / time.Second)
	if reportSeconds <= 0 {
		reportSeconds = 60
	}
	staleThreshold := float64(reportSeconds * 3)
	return []HostAlertRuleTemplate{
		{
			Key:              "cpu-db-warning",
			Name:             "CPU 使用率持续偏高",
			Metric:           hostAlertMetricCPUUsage,
			Datasource:       hostAlertDefaultDatasource,
			Threshold:        85,
			RecoverThreshold: 75,
			WindowSeconds:    300,
			Aggregation:      hostAlertDefaultAggregation,
			TriggerCount:     4,
			TriggerTotal:     5,
			RecoverCount:     3,
			RepeatInterval:   hostAlertDefaultRepeatInterval,
			Severity:         "warning",
			Tags:             []string{"v1.1", "db_snapshot"},
		},
		{
			Key:              "memory-db-warning",
			Name:             "内存使用率持续偏高",
			Metric:           hostAlertMetricMemoryUsage,
			Datasource:       hostAlertDefaultDatasource,
			Threshold:        90,
			RecoverThreshold: 85,
			WindowSeconds:    300,
			Aggregation:      hostAlertDefaultAggregation,
			TriggerCount:     4,
			TriggerTotal:     5,
			RecoverCount:     3,
			RepeatInterval:   hostAlertDefaultRepeatInterval,
			Severity:         "warning",
			Tags:             []string{"v1.1", "db_snapshot"},
		},
		{
			Key:              "disk-db-warning",
			Name:             "磁盘汇总使用率持续偏高",
			Metric:           hostAlertMetricDiskUsage,
			Datasource:       hostAlertDefaultDatasource,
			Threshold:        85,
			RecoverThreshold: 80,
			WindowSeconds:    300,
			Aggregation:      hostAlertDefaultAggregation,
			TriggerCount:     3,
			TriggerTotal:     3,
			RecoverCount:     3,
			RepeatInterval:   hostAlertDefaultRepeatInterval,
			Severity:         "warning",
			Tags:             []string{"v1.1", "db_snapshot"},
		},
		{
			Key:              "agent-report-stale",
			Name:             "Agent 上报超时",
			Metric:           hostAlertMetricAgentReportStale,
			Datasource:       hostAlertDefaultDatasource,
			Threshold:        staleThreshold,
			RecoverThreshold: staleThreshold,
			WindowSeconds:    180,
			Aggregation:      "last",
			TriggerCount:     1,
			TriggerTotal:     1,
			RecoverCount:     2,
			RepeatInterval:   hostAlertDefaultRepeatInterval,
			Severity:         "warning",
			Tags:             []string{"v1.1", "db_snapshot"},
		},
		{
			Key:              "cpu-prometheus-avg",
			Name:             "CPU 5 分钟平均值",
			Metric:           hostAlertMetricCPUUsage,
			Datasource:       "prometheus",
			Threshold:        85,
			RecoverThreshold: 75,
			WindowSeconds:    300,
			Aggregation:      "avg",
			TriggerCount:     1,
			TriggerTotal:     1,
			RecoverCount:     3,
			RepeatInterval:   hostAlertDefaultRepeatInterval,
			Severity:         "warning",
			Tags:             []string{"v2", "prometheus"},
		},
		{
			Key:              "memory-available-prometheus",
			Name:             "内存可用率过低",
			Metric:           hostAlertMetricMemoryAvailable,
			Datasource:       "prometheus",
			Threshold:        15,
			RecoverThreshold: 20,
			WindowSeconds:    300,
			Aggregation:      "avg",
			TriggerCount:     1,
			TriggerTotal:     1,
			RecoverCount:     3,
			RepeatInterval:   hostAlertDefaultRepeatInterval,
			Severity:         "warning",
			Tags:             []string{"v2", "prometheus"},
		},
		{
			Key:              "disk-mount-prometheus",
			Name:             "磁盘挂载点使用率",
			Metric:           hostAlertMetricDiskUsage,
			Datasource:       "prometheus",
			Threshold:        85,
			RecoverThreshold: 80,
			WindowSeconds:    600,
			Aggregation:      "avg",
			TriggerCount:     1,
			TriggerTotal:     1,
			RecoverCount:     3,
			RepeatInterval:   hostAlertDefaultRepeatInterval,
			Severity:         "warning",
			DimensionKey:     "mount_point",
			Tags:             []string{"v2", "prometheus"},
		},
		{
			Key:              "disk-io-await-prometheus",
			Name:             "磁盘 IO 延迟高（通用/HDD）",
			Metric:           hostAlertMetricDiskIOAwait,
			Datasource:       "prometheus",
			Threshold:        0.05,
			RecoverThreshold: 0.04,
			WindowSeconds:    300,
			Aggregation:      "avg",
			TriggerCount:     1,
			TriggerTotal:     1,
			RecoverCount:     3,
			RepeatInterval:   hostAlertDefaultRepeatInterval,
			Severity:         "warning",
			DimensionKey:     "device",
			WatchConfig: &model.HostAlertWatchConfig{
				DiskType:              "hdd",
				AwaitThresholdSeconds: 0.05,
			},
			Tags: []string{"v2", "prometheus", "disk_io"},
		},
		{
			Key:              "disk-io-await-ssd-prometheus",
			Name:             "磁盘 IO 延迟高（SSD）",
			Metric:           hostAlertMetricDiskIOAwait,
			Datasource:       "prometheus",
			Threshold:        0.02,
			RecoverThreshold: 0.016,
			WindowSeconds:    300,
			Aggregation:      "avg",
			TriggerCount:     1,
			TriggerTotal:     1,
			RecoverCount:     3,
			RepeatInterval:   hostAlertDefaultRepeatInterval,
			Severity:         "warning",
			DimensionKey:     "device",
			WatchConfig: &model.HostAlertWatchConfig{
				DiskType:              "ssd",
				AwaitThresholdSeconds: 0.02,
			},
			Tags: []string{"v2", "prometheus", "disk_io", "ssd"},
		},
		{
			Key:              "disk-io-await-nvme-prometheus",
			Name:             "磁盘 IO 延迟高（NVMe）",
			Metric:           hostAlertMetricDiskIOAwait,
			Datasource:       "prometheus",
			Threshold:        0.01,
			RecoverThreshold: 0.008,
			WindowSeconds:    300,
			Aggregation:      "avg",
			TriggerCount:     1,
			TriggerTotal:     1,
			RecoverCount:     3,
			RepeatInterval:   hostAlertDefaultRepeatInterval,
			Severity:         "warning",
			DimensionKey:     "device",
			WatchConfig: &model.HostAlertWatchConfig{
				DiskType:              "nvme",
				AwaitThresholdSeconds: 0.01,
			},
			Tags: []string{"v2", "prometheus", "disk_io", "nvme"},
		},
		{
			Key:              "disk-io-pressure-prometheus",
			Name:             "磁盘忙且慢",
			Metric:           hostAlertMetricDiskIOPressure,
			Datasource:       "prometheus",
			Threshold:        80,
			RecoverThreshold: 70,
			WindowSeconds:    300,
			Aggregation:      "avg",
			TriggerCount:     1,
			TriggerTotal:     1,
			RecoverCount:     3,
			RepeatInterval:   hostAlertDefaultRepeatInterval,
			Severity:         "warning",
			DimensionKey:     "device",
			WatchConfig: &model.HostAlertWatchConfig{
				DiskType:              "hdd",
				AwaitThresholdSeconds: 0.05,
			},
			Tags: []string{"v2", "prometheus", "disk_io"},
		},
		{
			Key:              "inode-usage-prometheus",
			Name:             "inode 使用率高",
			Metric:           hostAlertMetricInodeUsage,
			Datasource:       "prometheus",
			Threshold:        85,
			RecoverThreshold: 80,
			WindowSeconds:    600,
			Aggregation:      "avg",
			TriggerCount:     1,
			TriggerTotal:     1,
			RecoverCount:     3,
			RepeatInterval:   hostAlertDefaultRepeatInterval,
			Severity:         "warning",
			DimensionKey:     "mount_point",
			Tags:             []string{"v2", "prometheus", "filesystem"},
		},
		{
			Key:              "filesystem-readonly-prometheus",
			Name:             "文件系统只读",
			Metric:           hostAlertMetricFilesystemReadonly,
			Datasource:       "prometheus",
			Threshold:        1,
			RecoverThreshold: 1,
			WindowSeconds:    180,
			Aggregation:      "max",
			TriggerCount:     1,
			TriggerTotal:     1,
			RecoverCount:     1,
			RepeatInterval:   hostAlertDefaultRepeatInterval,
			Severity:         "critical",
			DimensionKey:     "mount_point",
			Tags:             []string{"v2", "prometheus", "filesystem"},
		},
		{
			Key:              "load-per-core-prometheus",
			Name:             "Load per core 偏高",
			Metric:           hostAlertMetricLoadPerCore,
			Datasource:       "prometheus",
			Threshold:        1,
			RecoverThreshold: 0.7,
			WindowSeconds:    300,
			Aggregation:      "avg",
			TriggerCount:     1,
			TriggerTotal:     1,
			RecoverCount:     3,
			RepeatInterval:   hostAlertDefaultRepeatInterval,
			Severity:         "warning",
			Tags:             []string{"v2", "prometheus"},
		},
		{
			Key:              "cpu-iowait-prometheus",
			Name:             "CPU iowait 偏高",
			Metric:           hostAlertMetricCPUIOWait,
			Datasource:       "prometheus",
			Threshold:        10,
			RecoverThreshold: 7,
			WindowSeconds:    300,
			Aggregation:      "avg",
			TriggerCount:     1,
			TriggerTotal:     1,
			RecoverCount:     3,
			RepeatInterval:   hostAlertDefaultRepeatInterval,
			Severity:         "warning",
			Tags:             []string{"v2", "prometheus", "disk_io"},
		},
		{
			Key:              "prometheus-target-down",
			Name:             "Prometheus 抓取 Agent 失败",
			Metric:           hostAlertMetricPromTargetDown,
			Datasource:       "prometheus",
			Threshold:        0.99,
			RecoverThreshold: 0.99,
			WindowSeconds:    180,
			Aggregation:      "avg",
			TriggerCount:     1,
			TriggerTotal:     1,
			RecoverCount:     2,
			RepeatInterval:   hostAlertDefaultRepeatInterval,
			Severity:         "warning",
			NoDataPolicy:     hostAlertNoDataPolicyAlert,
			Tags:             []string{"v2", "prometheus"},
		},
		{
			Key:              "agent-metrics-stale",
			Name:             "Agent metrics 时间戳过期",
			Metric:           hostAlertMetricAgentMetricsStale,
			Datasource:       "prometheus",
			Threshold:        staleThreshold,
			RecoverThreshold: staleThreshold,
			WindowSeconds:    300,
			Aggregation:      "last",
			TriggerCount:     1,
			TriggerTotal:     1,
			RecoverCount:     2,
			RepeatInterval:   hostAlertDefaultRepeatInterval,
			Severity:         "warning",
			NoDataPolicy:     hostAlertNoDataPolicyAlert,
			Tags:             []string{"v2", "prometheus"},
		},
		{
			Key:              "nginx-process-missing",
			Name:             "关键进程不存在",
			Metric:           hostAlertMetricProcessMissing,
			Datasource:       "agent_snapshot",
			Threshold:        1,
			RecoverThreshold: 1,
			WindowSeconds:    180,
			Aggregation:      "last",
			TriggerCount:     1,
			TriggerTotal:     1,
			RecoverCount:     2,
			RepeatInterval:   hostAlertDefaultRepeatInterval,
			Severity:         "critical",
			DimensionKey:     "watch_id",
			WatchConfig: &model.HostAlertWatchConfig{
				WatchID:   "nginx",
				Type:      "process",
				NameRegex: "nginx",
				MinCount:  1,
			},
			Tags: []string{"v3", "agent_snapshot"},
		},
		{
			Key:              "key-port-not-listening",
			Name:             "关键端口未监听",
			Metric:           hostAlertMetricPortListen,
			Datasource:       "agent_snapshot",
			Threshold:        1,
			RecoverThreshold: 1,
			WindowSeconds:    180,
			Aggregation:      "last",
			TriggerCount:     1,
			TriggerTotal:     1,
			RecoverCount:     2,
			RepeatInterval:   hostAlertDefaultRepeatInterval,
			Severity:         "critical",
			DimensionKey:     "watch_id",
			WatchConfig: &model.HostAlertWatchConfig{
				WatchID:  "tcp_80",
				Type:     "port",
				Protocol: "tcp",
				Port:     80,
				MinCount: 1,
			},
			Tags: []string{"v3", "agent_snapshot"},
		},
		{
			Key:              "key-process-cpu-high",
			Name:             "关键进程 CPU 持续偏高",
			Metric:           hostAlertMetricProcessCPUUsage,
			Datasource:       "agent_snapshot",
			Threshold:        80,
			RecoverThreshold: 70,
			WindowSeconds:    300,
			Aggregation:      "last",
			TriggerCount:     3,
			TriggerTotal:     5,
			RecoverCount:     3,
			RepeatInterval:   hostAlertDefaultRepeatInterval,
			Severity:         "warning",
			DimensionKey:     "watch_id",
			WatchConfig: &model.HostAlertWatchConfig{
				WatchID:   "java",
				Type:      "process",
				NameRegex: "java",
				MinCount:  1,
			},
			Tags: []string{"v3", "agent_snapshot"},
		},
		{
			Key:              "network-errors-rate-prometheus",
			Name:             "网卡错误速率偏高",
			Metric:           hostAlertMetricNetworkErrorsRate,
			Datasource:       "prometheus",
			Threshold:        1,
			RecoverThreshold: 0.5,
			WindowSeconds:    300,
			Aggregation:      "avg",
			TriggerCount:     1,
			TriggerTotal:     1,
			RecoverCount:     2,
			RepeatInterval:   hostAlertDefaultRepeatInterval,
			Severity:         "warning",
			DimensionKey:     "interface",
			Tags:             []string{"v3", "prometheus", "network"},
		},
		{
			Key:              "network-drops-rate-prometheus",
			Name:             "网卡丢包速率偏高",
			Metric:           hostAlertMetricNetworkDropsRate,
			Datasource:       "prometheus",
			Threshold:        1,
			RecoverThreshold: 0.5,
			WindowSeconds:    300,
			Aggregation:      "avg",
			TriggerCount:     1,
			TriggerTotal:     1,
			RecoverCount:     2,
			RepeatInterval:   hostAlertDefaultRepeatInterval,
			Severity:         "warning",
			DimensionKey:     "interface",
			Tags:             []string{"v3", "prometheus", "network"},
		},
		{
			Key:              "process-restarted",
			Name:             "关键进程发生重启",
			Metric:           hostAlertMetricProcessRestarted,
			Datasource:       "agent_snapshot",
			Threshold:        1,
			RecoverThreshold: 1,
			WindowSeconds:    180,
			Aggregation:      "last",
			TriggerCount:     1,
			TriggerTotal:     1,
			RecoverCount:     1,
			RepeatInterval:   hostAlertDefaultRepeatInterval,
			Severity:         "warning",
			DimensionKey:     "watch_id",
			WatchConfig: &model.HostAlertWatchConfig{
				WatchID:   "java",
				Type:      "process",
				NameRegex: "java",
				MinCount:  1,
			},
			Tags: []string{"v3", "agent_snapshot", "process"},
		},
		{
			Key:              "http-health",
			Name:             "HTTP 健康检查失败",
			Metric:           hostAlertMetricHTTPHealth,
			Datasource:       "agent_snapshot",
			Threshold:        1,
			RecoverThreshold: 1,
			WindowSeconds:    180,
			Aggregation:      "last",
			TriggerCount:     1,
			TriggerTotal:     1,
			RecoverCount:     2,
			RepeatInterval:   hostAlertDefaultRepeatInterval,
			Severity:         "critical",
			DimensionKey:     "watch_id",
			WatchConfig: &model.HostAlertWatchConfig{
				WatchID:        "http_health",
				Type:           "http",
				Scheme:         "http",
				Address:        "127.0.0.1",
				Port:           8080,
				Path:           "/health",
				Method:         http.MethodGet,
				ExpectedStatus: 200,
				TimeoutSeconds: 3,
			},
			Tags: []string{"v3", "agent_snapshot", "http"},
		},
		{
			Key:              "smart-health-prometheus",
			Name:             "磁盘 SMART/NVMe 健康异常",
			Metric:           hostAlertMetricSmartHealth,
			Datasource:       "prometheus",
			Threshold:        1,
			RecoverThreshold: 1,
			WindowSeconds:    300,
			Aggregation:      "min",
			TriggerCount:     1,
			TriggerTotal:     1,
			RecoverCount:     1,
			RepeatInterval:   hostAlertDefaultRepeatInterval,
			Severity:         "critical",
			DimensionKey:     "device",
			Tags:             []string{"v3", "prometheus", "hardware"},
		},
		{
			Key:              "disk-temperature-prometheus",
			Name:             "磁盘温度偏高",
			Metric:           hostAlertMetricDiskTemperature,
			Datasource:       "prometheus",
			Threshold:        70,
			RecoverThreshold: 65,
			WindowSeconds:    300,
			Aggregation:      "max",
			TriggerCount:     1,
			TriggerTotal:     1,
			RecoverCount:     2,
			RepeatInterval:   hostAlertDefaultRepeatInterval,
			Severity:         "warning",
			DimensionKey:     "device",
			Tags:             []string{"v3", "prometheus", "hardware"},
		},
		{
			Key:              "jvm-heap-usage",
			Name:             "JVM Heap 使用率偏高",
			Metric:           hostAlertMetricJVMHeapUsage,
			Datasource:       "agent_snapshot",
			Threshold:        85,
			RecoverThreshold: 75,
			WindowSeconds:    300,
			Aggregation:      "last",
			TriggerCount:     2,
			TriggerTotal:     3,
			RecoverCount:     3,
			RepeatInterval:   hostAlertDefaultRepeatInterval,
			Severity:         "warning",
			DimensionKey:     "watch_id",
			WatchConfig: &model.HostAlertWatchConfig{
				WatchID:        "jvm_http",
				Type:           "jvm_http",
				Scheme:         "http",
				Address:        "127.0.0.1",
				Port:           9404,
				Path:           "/metrics",
				Method:         http.MethodGet,
				ExpectedStatus: 200,
				TimeoutSeconds: 3,
			},
			Tags: []string{"v3", "agent_snapshot", "jvm"},
		},
		{
			Key:              "jvm-thread-count",
			Name:             "JVM 线程数偏高",
			Metric:           hostAlertMetricJVMThreadCount,
			Datasource:       "agent_snapshot",
			Threshold:        1000,
			RecoverThreshold: 800,
			WindowSeconds:    300,
			Aggregation:      "last",
			TriggerCount:     2,
			TriggerTotal:     3,
			RecoverCount:     3,
			RepeatInterval:   hostAlertDefaultRepeatInterval,
			Severity:         "warning",
			DimensionKey:     "watch_id",
			WatchConfig: &model.HostAlertWatchConfig{
				WatchID:        "jvm_http",
				Type:           "jvm_http",
				Scheme:         "http",
				Address:        "127.0.0.1",
				Port:           9404,
				Path:           "/metrics",
				Method:         http.MethodGet,
				ExpectedStatus: 200,
				TimeoutSeconds: 3,
			},
			Tags: []string{"v3", "agent_snapshot", "jvm"},
		},
		{
			Key:              "jvm-gc-time-rate-prometheus",
			Name:             "JVM GC 时间速率偏高",
			Metric:           hostAlertMetricJVMGCTimeRate,
			Datasource:       "prometheus",
			Threshold:        0.25,
			RecoverThreshold: 0.2,
			WindowSeconds:    300,
			Aggregation:      "avg",
			TriggerCount:     2,
			TriggerTotal:     3,
			RecoverCount:     3,
			RepeatInterval:   hostAlertDefaultRepeatInterval,
			Severity:         "warning",
			DimensionKey:     "watch_id",
			WatchConfig: &model.HostAlertWatchConfig{
				WatchID:        "jvm_http",
				Type:           "jvm_http",
				Scheme:         "http",
				Address:        "127.0.0.1",
				Port:           9404,
				Path:           "/metrics",
				Method:         http.MethodGet,
				ExpectedStatus: 200,
				TimeoutSeconds: 3,
			},
			Tags: []string{"v3", "prometheus", "jvm"},
		},
	}, nil
}

func (s *HostAlertService) ListIncidents(ctx context.Context, status string, hostID uint, page, pageSize int) (*HostAlertIncidentListResult, error) {
	return s.ListIncidentsForScope(ctx, status, hostID, page, pageSize, nil)
}

func (s *HostAlertService) ListIncidentsForScope(ctx context.Context, status string, hostID uint, page, pageSize int, allowedHostIDs []uint) (*HostAlertIncidentListResult, error) {
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 100 {
		pageSize = 20
	}

	query := s.db.WithContext(ctx).Model(&model.AlertIncident{}).
		Where("status <> ?", model.AlertIncidentStatusNormal)
	if allowedHostIDs != nil {
		query = query.Where("host_id IN ?", allowedHostIDs)
	}
	status = strings.TrimSpace(status)
	if status != "" && status != "all" {
		query = query.Where("status = ?", status)
		if status == model.AlertIncidentStatusFiring {
			query = applyActiveFiringHostAlertFilter(query)
		}
	}
	if hostID > 0 {
		query = query.Where("host_id = ?", hostID)
	}

	var total int64
	if err := query.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, err
	}

	orderBy := "last_evaluated_at DESC, id DESC"
	switch status {
	case model.AlertIncidentStatusFiring:
		orderBy = "last_state_change_at DESC, id DESC"
	case model.AlertIncidentStatusResolved:
		orderBy = "resolved_at DESC, id DESC"
	}

	var incidents []model.AlertIncident
	if err := query.Session(&gorm.Session{}).Order(orderBy).
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&incidents).Error; err != nil {
		return nil, err
	}

	return &HostAlertIncidentListResult{
		List:     incidents,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	}, nil
}

func (s *HostAlertService) ListAssignableHosts(ctx context.Context) ([]assetbiz.HostListVO, error) {
	return s.ListAssignableHostsForScope(ctx, nil)
}

func (s *HostAlertService) ListAssignableHostsForScope(ctx context.Context, allowedHostIDs []uint) ([]assetbiz.HostListVO, error) {
	var hosts []assetbiz.Host
	query := applyAgentManagedHostScope(s.db.WithContext(ctx), "")
	if allowedHostIDs != nil {
		query = query.Where("id IN ?", allowedHostIDs)
	}
	if err := query.Order("os_type ASC, name ASC").
		Find(&hosts).Error; err != nil {
		return nil, err
	}

	result := make([]assetbiz.HostListVO, 0, len(hosts))
	for _, host := range hosts {
		result = append(result, assetbiz.HostListVO{
			ID:               host.ID,
			Name:             host.Name,
			IP:               host.IP,
			Status:           host.Status,
			Port:             host.Port,
			SSHUser:          host.SSHUser,
			OSType:           host.OSType,
			ManagementMode:   host.ManagementMode,
			CollectStatus:    host.CollectStatus,
			DesktopEnabled:   host.DesktopEnabled,
			DesktopPort:      host.DesktopPort,
			OS:               host.OS,
			PrimaryPrivateIP: host.PrimaryPrivateIP,
			PrimaryPublicIP:  host.PrimaryPublicIP,
		})
	}
	return result, nil
}

func (s *HostAlertService) PreviewRule(ctx context.Context, rule *model.HostAlertRule) (*HostAlertRulePreviewResult, error) {
	return s.PreviewRuleWithRefresh(ctx, rule, false)
}

func (s *HostAlertService) PreviewRuleWithRefresh(ctx context.Context, rule *model.HostAlertRule, forceRefresh bool) (*HostAlertRulePreviewResult, error) {
	if rule == nil {
		return &HostAlertRulePreviewResult{}, nil
	}
	rule.Enabled = true
	applyHostAlertRuleSaveDefaults(rule)
	encodeHostAlertRuleRuntimeFields(rule)
	decodeHostAlertRuleRuntimeFields(rule)
	cfg := effectiveHostAlertRuleConfig(rule)

	hosts, err := s.listRuleHosts(ctx, rule)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	result := &HostAlertRulePreviewResult{
		Items: make([]HostAlertRulePreviewItem, 0, len(hosts)),
		Total: len(hosts),
	}
	// Bound a whole preview independently of host count. Subsequent polls
	// reuse completed samples while the remaining hosts get their turn.
	instantCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	items := make([]HostAlertRulePreviewItem, len(hosts))
	errors := make([]error, len(hosts))
	var workers sync.WaitGroup
	indices := make(chan int)
	for worker := 0; worker < min(4, len(hosts)); worker++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for i := range indices {
				items[i], errors[i] = s.previewHostRule(ctx, instantCtx, &hosts[i], rule, cfg, now, forceRefresh)
			}
		}()
	}
	for i := range hosts {
		indices <- i
	}
	close(indices)
	workers.Wait()
	for i := range items {
		if errors[i] != nil {
			return nil, errors[i]
		}
		if items[i].Alerting {
			result.Alerting++
		}
		if items[i].WaitingForCollection {
			result.RetryAfterSeconds = 2
			result.CollectionTimeoutSeconds = int(s.processPreviewTimeout() / time.Second)
		}
		result.Items = append(result.Items, items[i])
	}
	return result, nil
}

func (s *HostAlertService) previewHostRule(ctx, instantCtx context.Context, host *assetbiz.Host, rule *model.HostAlertRule, cfg hostAlertRuleConfig, now time.Time, forceRefresh bool) (HostAlertRulePreviewItem, error) {
	item := HostAlertRulePreviewItem{
		HostID:     host.ID,
		HostName:   host.Name,
		HostTarget: firstNonEmptyHostValue(host.PrimaryPrivateIP, host.IP, host.PrimaryPublicIP),
		Threshold:  rule.Threshold,
		Summary:    "无可用数据",
	}
	if isHostAlertProcessMetric(rule.Metric) {
		preview, err := s.processPreview(ctx, instantCtx, host, rule, forceRefresh, now)
		if err != nil {
			return item, err
		}
		item.WaitingForCollection, item.Summary = preview.Waiting, preview.Summary
		if preview.Sample == nil {
			return item, nil
		}
		watch := *rule.WatchConfig
		watch.WatchID = preview.Sample.WatchID
		inventory := assetbiz.AssetHostInventory{WatchResultsJSON: mustEncodeProcessPreviewResult(*preview.Sample)}
		current, key, value, ok := agentWatchHostAlertMetricValue(&inventory, rule, &watch)
		if !ok {
			return item, nil
		}
		item.Available, item.WaitingForCollection, item.CurrentValue = true, false, &current
		item.Alerting = hostAlertMetricIsAlerting(rule.Metric, current, rule.Threshold)
		item.Recovering = hostAlertMetricIsRecovering(rule.Metric, current, cfg.RecoverThreshold)
		item.DimensionKey, item.DimensionValue = key, value
		item.CollectedAt, item.DataSource = &preview.CollectedAt, preview.Source
		item.Summary = buildHostAlertSummary(host, rule, current, cfg.RecoverThreshold, key, value)
		return item, nil
	}
	evaluation, ok := s.evaluateHostAlertRuleSample(ctx, host, rule, cfg, now)
	if ok {
		current := evaluation.CurrentValue
		item.Available = true
		item.Alerting = evaluation.Alerting
		item.Recovering = evaluation.Recovering
		item.CurrentValue = &current
		item.DimensionKey = evaluation.DimensionKey
		item.DimensionValue = evaluation.DimensionValue
		item.Summary = evaluation.Summary
	}
	return item, nil
}

func (s *HostAlertService) AcknowledgeIncident(ctx context.Context, id uint, operator, note string) (*model.AlertIncident, error) {
	return s.AcknowledgeIncidentForScope(ctx, id, operator, note, nil)
}

func (s *HostAlertService) AcknowledgeIncidentForScope(ctx context.Context, id uint, operator, note string, allowedHostIDs []uint) (*model.AlertIncident, error) {
	var incident model.AlertIncident
	query := s.db.WithContext(ctx)
	if allowedHostIDs != nil {
		query = query.Where("host_id IN ?", allowedHostIDs)
	}
	if err := query.First(&incident, id).Error; err != nil {
		return nil, err
	}
	now := time.Now()
	incident.AcknowledgedAt = &now
	incident.AcknowledgedBy = firstNonEmptyString(operator, "manual")
	incident.Acknowledgement = strings.TrimSpace(note)
	if err := s.db.WithContext(ctx).Save(&incident).Error; err != nil {
		return nil, err
	}
	return &incident, nil
}

func (s *HostAlertService) UnacknowledgeIncident(ctx context.Context, id uint) (*model.AlertIncident, error) {
	return s.UnacknowledgeIncidentForScope(ctx, id, nil)
}

func (s *HostAlertService) UnacknowledgeIncidentForScope(ctx context.Context, id uint, allowedHostIDs []uint) (*model.AlertIncident, error) {
	var incident model.AlertIncident
	query := s.db.WithContext(ctx)
	if allowedHostIDs != nil {
		query = query.Where("host_id IN ?", allowedHostIDs)
	}
	if err := query.First(&incident, id).Error; err != nil {
		return nil, err
	}
	incident.AcknowledgedAt = nil
	incident.AcknowledgedBy = ""
	incident.Acknowledgement = ""
	if err := s.db.WithContext(ctx).Save(&incident).Error; err != nil {
		return nil, err
	}
	return &incident, nil
}

func (s *HostAlertService) CheckRules(ctx context.Context) {
	_ = ReconcileOrphanHostAlertIncidents(ctx, s.db)

	var rules []model.HostAlertRule
	if err := s.db.WithContext(ctx).Where("enabled = ?", true).Find(&rules).Error; err != nil {
		return
	}

	for i := range rules {
		rule := &rules[i]
		decodeHostAlertRuleRuntimeFields(rule)
		cfg := effectiveHostAlertRuleConfig(rule)
		hosts, err := s.listRuleHosts(ctx, rule)
		if err != nil {
			continue
		}
		for j := range hosts {
			host := &hosts[j]
			now := time.Now()
			evaluation, ok := s.evaluateHostAlertRuleSample(ctx, host, rule, cfg, now)
			if !ok {
				s.recordUnavailableMonitor(ctx, rule, host.ID, now, evaluation.UnavailableReason)
				continue
			}
			s.evaluateIncident(ctx, rule, cfg, host, evaluation, now)
		}
	}
}

func (s *HostAlertService) evaluateIncident(ctx context.Context, rule *model.HostAlertRule, cfg hostAlertRuleConfig, host *assetbiz.Host, evaluation hostAlertEvaluation, now time.Time) {
	fingerprint := buildHostAlertFingerprint(rule, host, evaluation.DimensionKey, evaluation.DimensionValue)
	var incident *model.AlertIncident

	now = now.Truncate(time.Millisecond)
	var action hostAlertAction
	var prevSeverity string
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var currentRule model.HostAlertRule
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&currentRule, rule.ID).Error; err != nil {
			return err
		}
		if !currentRule.Enabled || !currentRule.UpdatedAt.Equal(rule.UpdatedAt) {
			return fmt.Errorf("监控规则已变更")
		}
		transactionService := *s
		transactionService.db = tx
		var err error
		incident, err = transactionService.getOrCreateIncident(ctx, fingerprint, rule, cfg, host, evaluation, now)
		if err != nil {
			return err
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(incident, incident.ID).Error; err != nil {
			return err
		}
		incident.ResourceName = host.Name
		incident.ResourceTarget = firstNonEmptyHostValue(host.PrimaryPrivateIP, host.IP, host.PrimaryPublicIP)
		// Preserve the last cycle before a new trigger resets StartsAt.
		if err := syncAlertOccurrence(tx, incident, rule, false); err != nil {
			return err
		}
		prevSeverity = incident.Severity
		action = applyHostAlertEvaluation(incident, cfg, evaluation, now)
		applyHostAlertIncidentLabels(incident, rule, host, evaluation)
		var inventory *assetbiz.AssetHostInventory
		if hostAlertMetricNeedsInventoryEvidence(rule.Metric) {
			inventory = transactionService.loadHostAlertInventoryForEvidence(ctx, host)
		}
		applyHostAlertIncidentEvidence(incident, rule, evaluation, inventory)
		if err := tx.Save(incident).Error; err != nil {
			return err
		}
		if err := syncAlertOccurrence(tx, incident, rule, action == hostAlertActionTrigger); err != nil {
			return err
		}
		return recordHostMonitorSpan(tx, rule, host.ID, true, now)
	})
	if err != nil {
		return
	}
	FreezeHostAlertSceneSnapshotAsync(s.db, host, rule, incident, prevSeverity, action == hostAlertActionTrigger, now)

	var message AlertMessage
	switch action {
	case hostAlertActionTrigger, hostAlertActionRepeat:
		message = buildHostAlertMessage(host, rule, evaluation)
	case hostAlertActionRecover:
		message = buildHostRecoveryMessage(host, rule, evaluation)
	}

	if action != hostAlertActionNone {
		applyHostAlertCardData(&message, rule, cfg, incident, evaluation, action, now, hostAlertCardFrontendURL())
		if shouldSuppressHostAlertNotification(rule, incident, action, now) {
			incident.Summary = strings.TrimSpace(firstNonEmptyString(incident.Summary, evaluation.Summary))
		} else if s.dispatchAndLog(ctx, rule, host, message) {
			incident.LastNotifiedAt = &now
			incident.NotifyCount++
			if action == hostAlertActionTrigger || action == hostAlertActionRepeat {
				applyHostAlertSuppressionWindow(rule, incident, now)
			}
		}
	}
	// Notification delivery cannot roll back a recorded trigger or recovery.
	if incident.LastNotifiedAt != nil && incident.LastNotifiedAt.Equal(now) {
		_ = s.db.WithContext(ctx).Model(&model.AlertIncident{}).Where("id = ? AND starts_at = ? AND status = ?", incident.ID, incident.StartsAt, incident.Status).Updates(map[string]any{"last_notified_at": incident.LastNotifiedAt, "notify_count": incident.NotifyCount, "suppressed_until": incident.SuppressedUntil}).Error
	}
	if shouldResolveSiblingHostAlertIncidents(cfg, evaluation) {
		var siblings []model.AlertIncident
		if s.db.WithContext(ctx).Where("rule_id = ? AND host_id = ? AND status = ? AND dimension_key = ? AND dimension_value <> ?", rule.ID, host.ID, model.AlertIncidentStatusFiring, evaluation.DimensionKey, evaluation.DimensionValue).Find(&siblings).Error == nil {
			for _, sibling := range siblings {
				scoped := *rule
				scoped.DimensionKey, scoped.DimensionValue = sibling.DimensionKey, sibling.DimensionValue
				scopedConfig := effectiveHostAlertRuleConfig(&scoped)
				if sample, ok := s.evaluateHostAlertRuleSample(ctx, host, &scoped, scopedConfig, now); ok {
					s.evaluateIncident(ctx, &scoped, scopedConfig, host, sample, now)
				}
			}
		}
	}

}

func (s *HostAlertService) loadHostAlertInventoryForEvidence(ctx context.Context, host *assetbiz.Host) *assetbiz.AssetHostInventory {
	if s == nil || s.db == nil || host == nil || host.ID == 0 {
		return nil
	}
	var inventory assetbiz.AssetHostInventory
	if err := s.db.WithContext(ctx).Where("host_id = ?", host.ID).First(&inventory).Error; err != nil {
		return nil
	}
	return &inventory
}

func applyHostAlertIncidentEvidence(incident *model.AlertIncident, rule *model.HostAlertRule, evaluation hostAlertEvaluation, inventory *assetbiz.AssetHostInventory) {
	if incident == nil || rule == nil || !hostAlertMetricNeedsInventoryEvidence(rule.Metric) {
		return
	}
	evidence := map[string]any{
		"metric":         strings.TrimSpace(rule.Metric),
		"currentValue":   evaluation.CurrentValue,
		"threshold":      evaluation.Threshold,
		"dimensionKey":   strings.TrimSpace(evaluation.DimensionKey),
		"dimensionValue": strings.TrimSpace(evaluation.DimensionValue),
	}
	if topIO := hostAlertTopIOProcessEvidence(inventory, defaultHostAlertTopIOProcessLimit); len(topIO) > 0 {
		evidence["topIoProcesses"] = topIO
	}
	if watchResult, ok := hostAlertWatchResultEvidence(inventory, rule, evaluation); ok {
		evidence["watchResult"] = watchResult
	}
	if diskHealth, ok := hostAlertDiskHealthEvidence(inventory, evaluation.DimensionValue); ok {
		evidence["diskHealth"] = diskHealth
	}
	for key, value := range evaluation.ExtraEvidence {
		if strings.TrimSpace(key) == "" || value == nil {
			continue
		}
		evidence[key] = value
	}
	annotations := decodeHostAlertIncidentAnnotations(incident.AnnotationsJSON)
	annotations.Evidence = evidence
	incident.AnnotationsJSON = encodeHostAlertIncidentAnnotations(annotations)
}

const defaultHostAlertTopIOProcessLimit = 10

func hostAlertMetricNeedsInventoryEvidence(metric string) bool {
	if hostAlertMetricNeedsTopIOEvidence(metric) || isHostAlertWatchMetric(metric) {
		return true
	}
	switch strings.TrimSpace(metric) {
	case hostAlertMetricSmartHealth, hostAlertMetricDiskTemperature:
		return true
	default:
		return false
	}
}

func hostAlertMetricNeedsTopIOEvidence(metric string) bool {
	switch strings.TrimSpace(metric) {
	case hostAlertMetricDiskIOAwait, hostAlertMetricDiskIOPressure:
		return true
	default:
		return false
	}
}

func hostAlertTopIOProcessEvidence(inventory *assetbiz.AssetHostInventory, limit int) []map[string]any {
	if inventory == nil || limit <= 0 {
		return nil
	}
	var processes []assetbiz.AgentProcessInfo
	if !decodeHostAlertJSON(inventory.TopProcessesJSON, &processes) {
		return nil
	}
	topIO := assetbiz.DeriveTopIOProcesses(processes, limit)
	if len(topIO) == 0 {
		return nil
	}
	items := make([]map[string]any, 0, len(topIO))
	for _, process := range topIO {
		items = append(items, map[string]any{
			"pid":            process.PID,
			"name":           process.Name,
			"displayName":    process.DisplayName,
			"command":        sanitizeHostAlertEvidenceCommand(process.Command),
			"readBytesRate":  process.ReadBytesRate,
			"writeBytesRate": process.WriteBytesRate,
			"readOpsRate":    process.ReadOpsRate,
			"writeOpsRate":   process.WriteOpsRate,
		})
	}
	return items
}

func hostAlertWatchResultEvidence(inventory *assetbiz.AssetHostInventory, rule *model.HostAlertRule, evaluation hostAlertEvaluation) (map[string]any, bool) {
	if inventory == nil || rule == nil || !isHostAlertWatchMetric(rule.Metric) {
		return nil, false
	}
	watchID := strings.TrimSpace(evaluation.DimensionValue)
	if watchID == "" {
		if watch := normalizedHostAlertWatchConfig(rule); watch != nil {
			watchID = watch.WatchID
		}
	}
	result, ok := selectHostAlertWatchResult(inventory.WatchResultsJSON, watchID)
	if !ok {
		return nil, false
	}
	return map[string]any{
		"watchId":                 result.WatchID,
		"type":                    result.Type,
		"matched":                 result.Matched,
		"value":                   result.Value,
		"count":                   result.Count,
		"pid":                     result.PID,
		"processName":             result.ProcessName,
		"processStartedAt":        result.ProcessStartedAt,
		"restarted":               result.Restarted,
		"restartCount":            result.RestartCount,
		"lastRestartAt":           result.LastRestartAt,
		"statusCode":              result.StatusCode,
		"latencyMs":               result.LatencyMs,
		"healthy":                 result.Healthy,
		"heapUsage":               result.HeapUsage,
		"nonHeapUsage":            result.NonHeapUsage,
		"threadCount":             result.ThreadCount,
		"gcCollectionCount":       result.GCCollectionCount,
		"gcCollectionTimeSeconds": result.GCCollectionTimeSeconds,
		"classesLoaded":           result.ClassesLoaded,
		"classesUnloadedTotal":    result.ClassesUnloadedTotal,
		"message":                 result.Message,
	}, true
}

func hostAlertDiskHealthEvidence(inventory *assetbiz.AssetHostInventory, device string) (map[string]any, bool) {
	if inventory == nil {
		return nil, false
	}
	var summary assetbiz.AgentConfigSummary
	if !decodeHostAlertJSON(inventory.ConfigSummaryJSON, &summary) {
		return nil, false
	}
	device = strings.TrimSpace(device)
	for _, item := range summary.DiskHealth {
		if device != "" && item.Device != device {
			continue
		}
		return map[string]any{
			"device":             item.Device,
			"type":               item.Type,
			"healthy":            item.Healthy,
			"available":          item.Available,
			"temperatureCelsius": item.TemperatureCelsius,
			"mediaErrors":        item.MediaErrors,
			"criticalWarning":    item.CriticalWarning,
			"message":            item.Message,
		}, true
	}
	return nil, false
}

func sanitizeHostAlertEvidenceCommand(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	value = hostAlertEvidenceSensitiveKeyValuePattern.ReplaceAllString(value, `${1}******`)
	value = hostAlertEvidenceSensitiveFlagPattern.ReplaceAllString(value, `${1}******`)
	return value
}

func (s *HostAlertService) getOrCreateIncident(ctx context.Context, fingerprint string, rule *model.HostAlertRule, cfg hostAlertRuleConfig, host *assetbiz.Host, evaluation hostAlertEvaluation, now time.Time) (*model.AlertIncident, error) {
	var incident model.AlertIncident
	if err := s.db.WithContext(ctx).Where("fingerprint = ?", fingerprint).First(&incident).Error; err != nil {
		if err != gorm.ErrRecordNotFound {
			return nil, err
		}
		threshold := rule.Threshold
		recoverThreshold := cfg.RecoverThreshold
		incident = model.AlertIncident{
			Fingerprint:           fingerprint,
			RuleID:                rule.ID,
			ResourceType:          "host",
			ResourceID:            host.ID,
			ResourceName:          host.Name,
			ResourceTarget:        firstNonEmptyHostValue(host.PrimaryPrivateIP, host.IP, host.PrimaryPublicIP),
			HostID:                host.ID,
			Metric:                rule.Metric,
			DimensionKey:          evaluation.DimensionKey,
			DimensionValue:        evaluation.DimensionValue,
			Severity:              firstNonEmptyString(rule.Severity, "warning"),
			Status:                model.AlertIncidentStatusNormal,
			ThresholdValue:        &threshold,
			RecoverThresholdValue: &recoverThreshold,
			LastEvaluatedAt:       &now,
			LastStateChangeAt:     &now,
			LabelsJSON:            "{}",
			AnnotationsJSON:       "{}",
		}
		if err := s.db.WithContext(ctx).Create(&incident).Error; err != nil {
			return nil, err
		}
		return &incident, nil
	}
	incident.ResourceName = host.Name
	incident.ResourceTarget = firstNonEmptyHostValue(host.PrimaryPrivateIP, host.IP, host.PrimaryPublicIP)
	incident.DimensionKey = evaluation.DimensionKey
	incident.DimensionValue = evaluation.DimensionValue
	return &incident, nil
}

func (s *HostAlertService) listRuleHosts(ctx context.Context, rule *model.HostAlertRule) ([]assetbiz.Host, error) {
	query := applyAgentManagedHostScope(s.db.WithContext(ctx).Model(&assetbiz.Host{}), "")
	if hostIDs := effectiveHostAlertRuleHostIDs(rule); len(hostIDs) > 0 {
		query = query.Where("id IN ?", hostIDs)
	}

	var hosts []assetbiz.Host
	if err := query.Find(&hosts).Error; err != nil {
		return nil, err
	}
	return hosts, nil
}

func (s *HostAlertService) ListAgentWatchConfigs(ctx context.Context, hostID uint) ([]assetbiz.AgentWatchConfig, error) {
	if s == nil || s.db == nil || hostID == 0 {
		return []assetbiz.AgentWatchConfig{}, nil
	}
	var rules []model.HostAlertRule
	if err := s.db.WithContext(ctx).Where("enabled = ?", true).Find(&rules).Error; err != nil {
		errText := strings.ToLower(err.Error())
		if strings.Contains(errText, "no such table") || strings.Contains(errText, "doesn't exist") || strings.Contains(errText, "1146") {
			return []assetbiz.AgentWatchConfig{}, nil
		}
		return nil, err
	}
	for i := range rules {
		decodeHostAlertRuleRuntimeFields(&rules[i])
	}
	watches := buildAgentWatchConfigsFromRules(rules, hostID)
	previewWatches, err := s.listProcessPreviewWatches(ctx, hostID, time.Now())
	if err != nil {
		return nil, err
	}
	return append(watches, previewWatches...), nil
}

func buildAgentWatchConfigsFromRules(rules []model.HostAlertRule, hostID uint) []assetbiz.AgentWatchConfig {
	if hostID == 0 || len(rules) == 0 {
		return []assetbiz.AgentWatchConfig{}
	}
	items := make([]assetbiz.AgentWatchConfig, 0, len(rules))
	seen := make(map[string]struct{}, len(rules))
	for i := range rules {
		rule := &rules[i]
		if !rule.Enabled || !hostAlertMetricProducesAgentWatch(rule.Metric) || !hostAlertRuleAppliesToHost(rule, hostID) {
			continue
		}
		watch := normalizedHostAlertWatchConfig(rule)
		if watch == nil {
			continue
		}
		if strings.TrimSpace(watch.WatchID) == "" {
			continue
		}
		if _, ok := seen[watch.WatchID]; ok {
			continue
		}
		seen[watch.WatchID] = struct{}{}
		items = append(items, assetbiz.AgentWatchConfig{
			WatchID:        watch.WatchID,
			Type:           watch.Type,
			NameRegex:      watch.NameRegex,
			CmdlineRegex:   watch.CmdlineRegex,
			MinCount:       watch.MinCount,
			Protocol:       watch.Protocol,
			Scheme:         watch.Scheme,
			Address:        watch.Address,
			Port:           watch.Port,
			Path:           watch.Path,
			Method:         watch.Method,
			Expected:       watch.Expected,
			ExpectedStatus: watch.ExpectedStatus,
			TimeoutSeconds: watch.TimeoutSeconds,
			BodyRegex:      watch.BodyRegex,
		})
	}
	if items == nil {
		return []assetbiz.AgentWatchConfig{}
	}
	return items
}

func hostAlertMetricProducesAgentWatch(metric string) bool {
	if isHostAlertWatchMetric(metric) {
		return true
	}
	return strings.TrimSpace(metric) == hostAlertMetricJVMGCTimeRate
}

func hostAlertRuleAppliesToHost(rule *model.HostAlertRule, hostID uint) bool {
	if rule == nil || hostID == 0 {
		return false
	}
	hostIDs := effectiveHostAlertRuleHostIDs(rule)
	if len(hostIDs) == 0 {
		return true
	}
	for _, item := range hostIDs {
		if item == hostID {
			return true
		}
	}
	return false
}

func (s *HostAlertService) dispatchAndLog(ctx context.Context, rule *model.HostAlertRule, host *assetbiz.Host, message AlertMessage) bool {
	channelSummary, err := s.dispatcher.Dispatch(message, rule.ChannelIDs...)
	status := "success"
	errorMsg := ""
	if err != nil {
		status = "failed"
		errorMsg = err.Error()
	}
	s.writeAlertLog(ctx, rule, host, message, status, channelSummary, errorMsg)
	return err == nil
}

func (s *HostAlertService) writeAlertLog(ctx context.Context, rule *model.HostAlertRule, host *assetbiz.Host, message AlertMessage, status, channel, errorMsg string) {
	currentValue := message.CurrentValue
	thresholdValue := message.ThresholdValue

	alertLog := &model.AlertLog{
		AlertType:       message.AlertType,
		ResourceType:    "host",
		ResourceID:      host.ID,
		ResourceName:    host.Name,
		ResourceTarget:  firstNonEmptyHostValue(host.PrimaryPrivateIP, host.IP, host.PrimaryPublicIP),
		Metric:          rule.Metric,
		Severity:        firstNonEmptyString(rule.Severity, "warning"),
		CurrentValue:    currentValue,
		ThresholdValue:  thresholdValue,
		AlertRuleID:     &rule.ID,
		DomainMonitorID: 0,
		Domain:          firstNonEmptyHostValue(host.Name, host.IP),
		Status:          status,
		Message:         message.Message,
		ChannelType:     channel,
		ErrorMsg:        errorMsg,
		SentAt:          time.Now(),
	}
	_ = s.db.WithContext(ctx).Create(alertLog).Error
}

func (s *HostAlertService) resolveRuleIncidents(ctx context.Context, ruleID uint) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error { return closeHostAlertOccurrences(tx, ruleID, "规则已停用") })
}

func shouldResolveSiblingHostAlertIncidents(cfg hostAlertRuleConfig, evaluation hostAlertEvaluation) bool {
	return strings.EqualFold(strings.TrimSpace(cfg.Datasource), "prometheus") &&
		strings.TrimSpace(cfg.DimensionKey) != "" &&
		strings.TrimSpace(cfg.DimensionValue) == "" &&
		strings.TrimSpace(evaluation.DimensionKey) != "" &&
		strings.TrimSpace(evaluation.DimensionValue) != "" &&
		evaluation.Recovering
}

func applyHostAlertEvaluation(incident *model.AlertIncident, cfg hostAlertRuleConfig, evaluation hostAlertEvaluation, now time.Time) hostAlertAction {
	if incident.Status == "" {
		incident.Status = model.AlertIncidentStatusNormal
	}
	annotations := decodeHostAlertIncidentAnnotations(incident.AnnotationsJSON)
	annotations.TriggerSamples = appendBoolSample(annotations.TriggerSamples, evaluation.Alerting, cfg.TriggerTotal)

	current := evaluation.CurrentValue
	threshold := evaluation.Threshold
	recoverThreshold := evaluation.RecoverThreshold
	incident.CurrentValue = &current
	incident.ThresholdValue = &threshold
	incident.RecoverThresholdValue = &recoverThreshold
	incident.LastEvaluatedAt = &now
	incident.EvalCount++
	incident.Summary = evaluation.Summary
	incident.ConsecutiveTriggerCount = countTrueSamples(annotations.TriggerSamples)

	action := hostAlertActionNone
	if incident.Status != model.AlertIncidentStatusFiring && isTriggerWindowSatisfied(annotations.TriggerSamples, cfg) {
		incident.Status = model.AlertIncidentStatusFiring
		incident.StartsAt = &now
		incident.EndsAt = nil
		incident.ResolvedAt = nil
		if incident.FirstTriggeredAt == nil {
			incident.FirstTriggeredAt = &now
		}
		incident.LastStateChangeAt = &now
		incident.AcknowledgedAt = nil
		incident.AcknowledgedBy = ""
		incident.Acknowledgement = ""
		incident.SuppressedUntil = nil
		incident.ConsecutiveRecoverCount = 0
		annotations.RecoverSamples = nil
		action = hostAlertActionTrigger
	} else if incident.Status == model.AlertIncidentStatusFiring {
		if evaluation.Recovering {
			annotations.RecoverSamples = appendBoolSample(annotations.RecoverSamples, true, cfg.RecoverCount)
		} else {
			annotations.RecoverSamples = nil
		}
		incident.ConsecutiveRecoverCount = len(annotations.RecoverSamples)
		if isRecoverWindowSatisfied(annotations.RecoverSamples, cfg) {
			incident.Status = model.AlertIncidentStatusResolved
			incident.EndsAt = &now
			incident.ResolvedAt = &now
			incident.LastStateChangeAt = &now
			incident.ConsecutiveTriggerCount = 0
			incident.SuppressedUntil = nil
			annotations.TriggerSamples = nil
			action = hostAlertActionRecover
		} else if evaluation.Alerting && shouldRepeatHostAlertIncident(incident, cfg, now) {
			action = hostAlertActionRepeat
		}
	} else {
		annotations.RecoverSamples = nil
	}

	incident.AnnotationsJSON = encodeHostAlertIncidentAnnotations(annotations)
	if strings.TrimSpace(incident.LabelsJSON) == "" {
		incident.LabelsJSON = "{}"
	}
	return action
}

func (s *HostAlertService) findActiveSelfGateway(ctx context.Context, hostID uint) *assetbiz.AgentSiteGateway {
	if s == nil || hostID == 0 {
		return nil
	}
	if s.selfGatewayLookup != nil {
		return s.selfGatewayLookup(ctx, hostID)
	}
	if s.db == nil {
		return nil
	}
	var gateway assetbiz.AgentSiteGateway
	err := s.db.WithContext(ctx).
		Select("id", "name", "enabled", "last_seen_at", "self_host_id", "self_report_at").
		Where("self_host_id = ? AND enabled = ?", hostID, true).
		First(&gateway).Error
	if err != nil {
		return nil
	}
	return &gateway
}

func (s *HostAlertService) evaluateHostAlertRuleSample(ctx context.Context, host *assetbiz.Host, rule *model.HostAlertRule, cfg hostAlertRuleConfig, now time.Time) (hostAlertEvaluation, bool) {
	if host == nil || rule == nil || !rule.Enabled {
		return hostAlertEvaluation{}, false
	}
	metric := strings.TrimSpace(rule.Metric)
	var selfGateway *assetbiz.AgentSiteGateway
	if strings.TrimSpace(host.AgentID) == "" {
		selfGateway = s.findActiveSelfGateway(ctx, host.ID)
	}
	if strings.TrimSpace(host.AgentID) == "" && selfGateway == nil && metric != hostAlertMetricAgentOffline && metric != hostAlertMetricAgentReportStale && metric != hostAlertMetricPromTargetDown && metric != hostAlertMetricAgentMetricsStale {
		return hostAlertEvaluation{UnavailableReason: "未关联 Agent"}, false
	}

	if !strings.EqualFold(cfg.Datasource, "prometheus") && metric != hostAlertMetricAgentOffline && metric != hostAlertMetricAgentReportStale && metric != hostAlertMetricAgentMetricsStale {
		maxAge := max(3*time.Minute, 3*s.agentReportInterval)
		fresh := func(at *time.Time) bool {
			return at != nil && !at.After(now.Add(5*time.Second)) && now.Sub(*at) <= maxAge
		}
		selfFresh := selfGateway != nil && fresh(selfGateway.SelfReportAt)
		if !fresh(host.AgentLastReportAt) && !fresh(host.LastCollectAt) && !selfFresh {
			reason := "主机采样已过期"
			if host.AgentLastReportAt == nil && host.LastCollectAt == nil && (selfGateway == nil || selfGateway.SelfReportAt == nil) {
				reason = "主机采样缺失"
			}
			return hostAlertEvaluation{UnavailableReason: reason}, false
		}
	}

	current, dimensionKey, dimensionValue, ok := s.currentHostAlertMetricValueWithSelfGateway(ctx, host, selfGateway, rule, cfg, now)
	if !ok {
		return hostAlertEvaluation{UnavailableReason: "未取得有效采样"}, false
	}
	if math.IsNaN(current) || math.IsInf(current, 0) {
		return hostAlertEvaluation{UnavailableReason: "采样值无效"}, false
	}

	alerting := hostAlertMetricIsAlerting(metric, current, rule.Threshold)
	recovering := hostAlertMetricIsRecovering(metric, current, cfg.RecoverThreshold)
	if metric == hostAlertMetricAgentOffline || metric == hostAlertMetricAgentReportStale || metric == hostAlertMetricAgentMetricsStale {
		alerting = current > rule.Threshold
		recovering = current <= cfg.RecoverThreshold
	}

	summary := buildHostAlertSummary(host, rule, current, cfg.RecoverThreshold, dimensionKey, dimensionValue)
	extraEvidence := s.hostAlertExtraEvidence(ctx, host, rule, cfg, now, current, dimensionKey, dimensionValue)
	return hostAlertEvaluation{
		Alerting:         alerting,
		Recovering:       recovering,
		CurrentValue:     current,
		Threshold:        rule.Threshold,
		RecoverThreshold: cfg.RecoverThreshold,
		DimensionKey:     dimensionKey,
		DimensionValue:   dimensionValue,
		Summary:          summary,
		TriggerMessage:   buildHostAlertTriggerText(host, rule, current, dimensionKey, dimensionValue),
		RecoveryMessage:  buildHostAlertRecoveryText(host, rule, current, cfg.RecoverThreshold, dimensionKey, dimensionValue),
		ExtraEvidence:    extraEvidence,
	}, true
}

func (s *HostAlertService) hostAlertExtraEvidence(ctx context.Context, host *assetbiz.Host, rule *model.HostAlertRule, cfg hostAlertRuleConfig, now time.Time, current float64, dimensionKey, dimensionValue string) map[string]any {
	if s == nil || host == nil || rule == nil {
		return nil
	}
	if strings.TrimSpace(rule.Metric) != hostAlertMetricDiskIOPressure || !strings.EqualFold(cfg.Datasource, "prometheus") {
		return nil
	}
	device := strings.TrimSpace(dimensionValue)
	if strings.TrimSpace(dimensionKey) != "device" || device == "" {
		return nil
	}
	hostID := strconv.FormatUint(uint64(host.ID), 10)
	window := prometheusDuration(cfg.WindowSeconds)
	matcher := prometheusHostLabelMatcher(hostID, "device", device)
	detail := map[string]any{
		"busyRatio": current,
		"device":    device,
	}
	if value, ok := s.querySinglePrometheusValue(ctx, prometheusDiskIOBusyExpr(matcher, window), now, "device", device); ok {
		detail["busyRatio"] = value
	}
	if value, ok := s.querySinglePrometheusValue(ctx, prometheusDiskIOAwaitExpr(matcher, window), now, "device", device); ok {
		detail["awaitSeconds"] = value
	}
	if value, ok := s.querySinglePrometheusValue(ctx, prometheusDiskIOQueueDepthExpr(matcher, window), now, "device", device); ok {
		detail["queueDepth"] = value
	}
	if info, ok := s.queryDiskDeviceInfo(ctx, hostID, device, now); ok {
		for key, value := range info {
			detail[key] = value
		}
	}
	if len(detail) <= 2 {
		return nil
	}
	return map[string]any{"diskIOPressure": detail}
}

func (s *HostAlertService) querySinglePrometheusValue(ctx context.Context, expr string, at time.Time, dimensionKey, dimensionValue string) (float64, bool) {
	samples, err := s.queryPrometheusInstant(ctx, expr, at)
	if err != nil || len(samples) == 0 {
		return 0, false
	}
	sample := selectPrometheusAlertSample(samples, "", dimensionKey, dimensionValue)
	return sample.Value, true
}

func (s *HostAlertService) queryDiskDeviceInfo(ctx context.Context, hostID, device string, at time.Time) (map[string]any, bool) {
	matcher := prometheusHostLabelMatcher(hostID, "device", device)
	samples, err := s.queryPrometheusInstant(ctx, fmt.Sprintf("opshub_agent_disk_device_info{%s}", matcher), at)
	if err != nil || len(samples) == 0 {
		return nil, false
	}
	sample := selectPrometheusAlertSample(samples, "", "device", device)
	result := map[string]any{}
	if value := strings.TrimSpace(sample.Metric["type"]); value != "" {
		result["deviceType"] = value
	}
	if value := strings.TrimSpace(sample.Metric["rotational"]); value != "" {
		result["rotational"] = value
	}
	return result, len(result) > 0
}

func (s *HostAlertService) currentHostAlertMetricValue(ctx context.Context, host *assetbiz.Host, rule *model.HostAlertRule, cfg hostAlertRuleConfig, now time.Time) (float64, string, string, bool) {
	return s.currentHostAlertMetricValueWithSelfGateway(ctx, host, nil, rule, cfg, now)
}

func (s *HostAlertService) currentHostAlertMetricValueWithSelfGateway(ctx context.Context, host *assetbiz.Host, selfGateway *assetbiz.AgentSiteGateway, rule *model.HostAlertRule, cfg hostAlertRuleConfig, now time.Time) (float64, string, string, bool) {
	metric := strings.TrimSpace(rule.Metric)
	if strings.EqualFold(cfg.Datasource, "prometheus") {
		return s.currentPrometheusHostAlertMetricValue(ctx, host, rule, cfg, now)
	}
	switch metric {
	case hostAlertMetricCPUUsage:
		return host.CPUUsage, "", "", true
	case hostAlertMetricMemoryUsage:
		return host.MemoryUsage, "", "", true
	case hostAlertMetricDiskUsage:
		return host.DiskUsage, strings.TrimSpace(rule.DimensionKey), strings.TrimSpace(rule.DimensionValue), true
	case hostAlertMetricAgentOffline, hostAlertMetricAgentReportStale:
		if selfGateway != nil && strings.TrimSpace(host.AgentID) == "" {
			for _, value := range []*time.Time{selfGateway.SelfReportAt, host.LastCollectAt, selfGateway.LastSeenAt} {
				if value != nil && !value.IsZero() {
					return now.Sub(*value).Seconds(), "", "", true
				}
			}
		}
		return computeAgentReportStaleSecondsAt(host, rule.Threshold, now), "", "", true
	case hostAlertMetricProcessMissing, hostAlertMetricProcessCPUUsage, hostAlertMetricProcessMemoryUsage, hostAlertMetricProcessRestarted, hostAlertMetricPortListen, hostAlertMetricHTTPHealth, hostAlertMetricJVMHeapUsage, hostAlertMetricJVMThreadCount:
		return s.currentAgentWatchHostAlertMetricValue(ctx, host, rule)
	default:
		return 0, "", "", false
	}
}

func (s *HostAlertService) currentAgentWatchHostAlertMetricValue(ctx context.Context, host *assetbiz.Host, rule *model.HostAlertRule) (float64, string, string, bool) {
	if host == nil || rule == nil {
		return 0, "", "", false
	}
	watch := normalizedHostAlertWatchConfig(rule)
	if watch == nil {
		return 0, "", "", false
	}

	var inventory assetbiz.AssetHostInventory
	if err := s.db.WithContext(ctx).Where("host_id = ?", host.ID).First(&inventory).Error; err != nil {
		return 0, "", "", false
	}
	now := time.Now()
	if inventory.CollectedAt == nil || inventory.CollectedAt.After(now.Add(5*time.Second)) || now.Sub(*inventory.CollectedAt) > max(3*time.Minute, 3*s.agentReportInterval) {
		return 0, "", "", false
	}
	return agentWatchHostAlertMetricValue(&inventory, rule, watch)
}

func agentWatchHostAlertMetricValue(inventory *assetbiz.AssetHostInventory, rule *model.HostAlertRule, watch *model.HostAlertWatchConfig) (float64, string, string, bool) {

	watchID := strings.TrimSpace(watch.WatchID)
	dimensionKey := "watch_id"
	dimensionValue := watchID
	if dimensionValue == "" {
		dimensionValue = defaultHostAlertWatchID(watch)
	}

	if result, ok := selectHostAlertWatchResult(inventory.WatchResultsJSON, watchID); ok {
		if isHostAlertProcessMetric(rule.Metric) && (result.Type != "process" || strings.TrimSpace(result.Message) != "") {
			return 0, dimensionKey, dimensionValue, false
		}
		if isHostAlertProcessMetric(rule.Metric) && (result.Count < 0 || (result.ProcessConfigHash != "" && result.ProcessConfigHash != agentprocess.PatternKey(watch.NameRegex, watch.CmdlineRegex))) {
			return 0, dimensionKey, dimensionValue, false
		}
		switch strings.TrimSpace(rule.Metric) {
		case hostAlertMetricProcessMissing:
			return float64(result.Count), dimensionKey, dimensionValue, true
		case hostAlertMetricProcessCPUUsage:
			return result.CPUPercent, dimensionKey, dimensionValue, true
		case hostAlertMetricProcessMemoryUsage:
			return result.MemoryPercent, dimensionKey, dimensionValue, true
		case hostAlertMetricProcessRestarted:
			if result.Restarted {
				return 1, dimensionKey, dimensionValue, true
			}
			return 0, dimensionKey, dimensionValue, true
		case hostAlertMetricPortListen:
			if result.Value > 0 || result.Matched {
				return 1, dimensionKey, dimensionValue, true
			}
			return 0, dimensionKey, dimensionValue, true
		case hostAlertMetricHTTPHealth:
			if result.Healthy || result.Value > 0 || result.Matched {
				return 1, dimensionKey, dimensionValue, true
			}
			return 0, dimensionKey, dimensionValue, true
		case hostAlertMetricJVMHeapUsage:
			return result.HeapUsage, dimensionKey, dimensionValue, true
		case hostAlertMetricJVMThreadCount:
			return result.ThreadCount, dimensionKey, dimensionValue, true
		}
	}

	switch strings.TrimSpace(rule.Metric) {
	case hostAlertMetricPortListen:
		var ports []assetbiz.AgentPortInfo
		if !decodeHostAlertJSON(inventory.ListeningPortsJSON, &ports) {
			return 0, "", "", false
		}
		result := evaluateHostAlertPortWatchSnapshot(ports, watch)
		if result.Matched {
			return 1, dimensionKey, dimensionValue, true
		}
		return 0, dimensionKey, dimensionValue, true
	default:
		return 0, "", "", false
	}
}

type hostAlertWatchSnapshotResult struct {
	Matched       bool
	Count         int
	CPUPercent    float64
	MemoryPercent float64
}

func evaluateHostAlertProcessWatchSnapshot(processes []assetbiz.AgentProcessInfo, watch *model.HostAlertWatchConfig) hostAlertWatchSnapshotResult {
	result := hostAlertWatchSnapshotResult{}
	if watch == nil {
		return result
	}
	if strings.TrimSpace(watch.NameRegex) == "" && strings.TrimSpace(watch.CmdlineRegex) == "" {
		return result
	}
	minCount := watch.MinCount
	if minCount <= 0 {
		minCount = 1
	}
	for _, item := range processes {
		if !matchHostAlertWatchText(item.Name, watch.NameRegex) || !matchHostAlertWatchText(item.Command, watch.CmdlineRegex) {
			continue
		}
		result.Count++
		if item.CPUPercent > result.CPUPercent {
			result.CPUPercent = item.CPUPercent
		}
		if item.MemoryPercent > result.MemoryPercent {
			result.MemoryPercent = item.MemoryPercent
		}
	}
	result.Matched = result.Count >= minCount
	return result
}

func evaluateHostAlertPortWatchSnapshot(ports []assetbiz.AgentPortInfo, watch *model.HostAlertWatchConfig) hostAlertWatchSnapshotResult {
	result := hostAlertWatchSnapshotResult{}
	if watch == nil || watch.Port <= 0 {
		return result
	}
	protocol := strings.ToLower(firstNonEmptyString(watch.Protocol, "tcp"))
	minCount := watch.MinCount
	if minCount <= 0 {
		minCount = 1
	}
	for _, item := range ports {
		if item.Port != watch.Port {
			continue
		}
		if !strings.EqualFold(firstNonEmptyString(item.Protocol, "tcp"), protocol) {
			continue
		}
		if !hostAlertWatchAddressMatches(watch.Address, item.ListenAddr) {
			continue
		}
		result.Count++
	}
	result.Matched = result.Count >= minCount
	return result
}

func selectHostAlertWatchResult(raw, watchID string) (assetbiz.AgentWatchResult, bool) {
	var results []assetbiz.AgentWatchResult
	if !decodeHostAlertJSON(raw, &results) {
		return assetbiz.AgentWatchResult{}, false
	}
	watchID = strings.TrimSpace(watchID)
	for _, item := range results {
		if watchID == "" || item.WatchID == watchID {
			return item, true
		}
	}
	return assetbiz.AgentWatchResult{}, false
}

func normalizedHostAlertWatchConfig(rule *model.HostAlertRule) *model.HostAlertWatchConfig {
	if rule == nil {
		return nil
	}
	watch := rule.WatchConfig
	if watch == nil {
		return nil
	}
	copy := *watch
	copy.Type = strings.ToLower(strings.TrimSpace(copy.Type))
	if copy.Type == "" {
		switch strings.TrimSpace(rule.Metric) {
		case hostAlertMetricPortListen:
			copy.Type = "port"
		case hostAlertMetricHTTPHealth:
			copy.Type = "http"
		case hostAlertMetricJVMHeapUsage, hostAlertMetricJVMThreadCount, hostAlertMetricJVMGCTimeRate:
			copy.Type = "jvm_http"
		default:
			copy.Type = "process"
		}
	}
	copy.WatchID = strings.TrimSpace(copy.WatchID)
	if copy.WatchID == "" {
		copy.WatchID = defaultHostAlertWatchID(&copy)
	}
	if copy.MinCount <= 0 {
		copy.MinCount = 1
	}
	if copy.Protocol == "" && copy.Type == "port" {
		copy.Protocol = "tcp"
	}
	if copy.Method == "" && (copy.Type == "http" || copy.Type == "jvm_http") {
		copy.Method = http.MethodGet
	}
	if copy.Scheme == "" && (copy.Type == "http" || copy.Type == "jvm_http") {
		copy.Scheme = "http"
	}
	if copy.TimeoutSeconds <= 0 && (copy.Type == "http" || copy.Type == "jvm_http") {
		copy.TimeoutSeconds = 3
	}
	return &copy
}

func defaultHostAlertWatchID(watch *model.HostAlertWatchConfig) string {
	if watch == nil {
		return "watch"
	}
	switch strings.ToLower(strings.TrimSpace(watch.Type)) {
	case "port":
		return sanitizeHostAlertWatchID(fmt.Sprintf("port_%s_%d", firstNonEmptyString(watch.Protocol, "tcp"), watch.Port))
	case "process":
		return sanitizeHostAlertWatchID("process_" + firstNonEmptyString(watch.NameRegex, watch.CmdlineRegex, "watch"))
	case "http":
		return sanitizeHostAlertWatchID("http_" + firstNonEmptyString(watch.Path, strconv.Itoa(watch.Port), "http"))
	case "jvm_http":
		return sanitizeHostAlertWatchID("jvm_" + firstNonEmptyString(watch.Path, strconv.Itoa(watch.Port), "jvm"))
	default:
		return "watch"
	}
}

func sanitizeHostAlertWatchID(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "watch"
	}
	var builder strings.Builder
	builder.Grow(len(value))
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == ':' || r == '.' {
			builder.WriteRune(r)
		} else {
			builder.WriteByte('_')
		}
	}
	return builder.String()
}

func matchHostAlertWatchText(value, pattern string) bool {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" {
		return true
	}
	if re, err := regexp.Compile(pattern); err == nil {
		return re.MatchString(value)
	}
	return strings.Contains(strings.ToLower(value), strings.ToLower(pattern))
}

func hostAlertWatchAddressMatches(expected, actual string) bool {
	expected = strings.Trim(expected, "[] ")
	actual = strings.Trim(actual, "[] ")
	if expected == "" || expected == "*" {
		return true
	}
	if expected == actual {
		return true
	}
	return actual == "0.0.0.0" || actual == "::" || actual == ""
}

func decodeHostAlertJSON(raw string, target interface{}) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" {
		return false
	}
	return json.Unmarshal([]byte(raw), target) == nil
}

func (s *HostAlertService) currentPrometheusHostAlertMetricValue(ctx context.Context, host *assetbiz.Host, rule *model.HostAlertRule, cfg hostAlertRuleConfig, now time.Time) (float64, string, string, bool) {
	expr, postProcess, ok := buildHostAlertPromQL(host, rule, cfg)
	if !ok {
		return 0, "", "", false
	}
	samples, err := s.queryPrometheusInstant(ctx, expr, now)
	if err != nil {
		return 0, "", "", false
	}
	if len(samples) == 0 {
		switch strings.TrimSpace(rule.Metric) {
		case hostAlertMetricPromTargetDown:
			if cfg.NoDataPolicy == hostAlertNoDataPolicyAlert {
				return 0, strings.TrimSpace(rule.DimensionKey), strings.TrimSpace(rule.DimensionValue), true
			}
		case hostAlertMetricAgentMetricsStale:
			if cfg.NoDataPolicy == hostAlertNoDataPolicyAlert {
				return rule.Threshold + 1, strings.TrimSpace(rule.DimensionKey), strings.TrimSpace(rule.DimensionValue), true
			}
		}
		return 0, "", "", false
	}

	sample := selectPrometheusAlertSample(samples, rule.Metric, cfg.DimensionKey, cfg.DimensionValue)
	value := sample.Value
	if postProcess != nil {
		value = postProcess(value)
	}
	dimensionKey := strings.TrimSpace(cfg.DimensionKey)
	dimensionValue := strings.TrimSpace(cfg.DimensionValue)
	if dimensionKey != "" && dimensionValue == "" {
		dimensionValue = strings.TrimSpace(sample.Metric[dimensionKey])
	}
	return value, dimensionKey, dimensionValue, true
}

type hostAlertPromPostProcess func(float64) float64

func buildHostAlertPromQL(host *assetbiz.Host, rule *model.HostAlertRule, cfg hostAlertRuleConfig) (string, hostAlertPromPostProcess, bool) {
	if host == nil || rule == nil {
		return "", nil, false
	}
	hostID := strconv.FormatUint(uint64(host.ID), 10)
	window := prometheusDuration(cfg.WindowSeconds)
	metric := strings.TrimSpace(rule.Metric)
	labelMatcher := prometheusHostLabelMatcher(hostID, cfg.DimensionKey, cfg.DimensionValue)
	switch metric {
	case hostAlertMetricCPUUsage:
		return prometheusRangeAggregation("opshub_agent_cpu_usage_percent", labelMatcher, window, cfg.Aggregation), nil, true
	case hostAlertMetricMemoryUsage:
		return prometheusRangeAggregation("opshub_agent_memory_usage_percent", labelMatcher, window, cfg.Aggregation), nil, true
	case hostAlertMetricMemoryAvailable:
		return prometheusRangeAggregation("opshub_agent_memory_available_percent", labelMatcher, window, cfg.Aggregation), nil, true
	case hostAlertMetricDiskUsage:
		return prometheusRangeAggregation("opshub_agent_disk_usage_percent", labelMatcher, window, cfg.Aggregation), nil, true
	case hostAlertMetricDiskIOAwait:
		return prometheusDiskIOAwaitExpr(labelMatcher, window), nil, true
	case hostAlertMetricDiskIOPressure:
		busyExpr := prometheusDiskIOBusyExpr(labelMatcher, window)
		awaitExpr := prometheusDiskIOAwaitExpr(labelMatcher, window)
		return fmt.Sprintf("((%s) and on(device) ((%s) > %.3f)) or on(device) ((%s) * 0)", busyExpr, awaitExpr, diskIOPressureAwaitThreshold(rule), busyExpr), nil, true
	case hostAlertMetricInodeUsage:
		return prometheusInodeUsageExpr(labelMatcher), nil, true
	case hostAlertMetricFilesystemReadonly:
		return fmt.Sprintf("max by (mount_point) (max_over_time(opshub_agent_filesystem_readonly{%s}[%s]))", labelMatcher, window), nil, true
	case hostAlertMetricCPUIOWait:
		hostMatcher := fmt.Sprintf(`host_id=%s`, strconv.Quote(hostID))
		return fmt.Sprintf("(sum(rate(opshub_agent_cpu_seconds_total{%s,mode=\"iowait\"}[%s])) / sum(rate(opshub_agent_cpu_seconds_total{%s}[%s]))) * 100", hostMatcher, window, hostMatcher, window), nil, true
	case hostAlertMetricLoadPerCore:
		cores := host.CPUCores
		if cores <= 0 {
			cores = 1
		}
		return prometheusRangeAggregation("opshub_agent_load5", labelMatcher, window, cfg.Aggregation), func(value float64) float64 {
			return value / float64(cores)
		}, true
	case hostAlertMetricNetworkErrorsRate:
		return prometheusNetworkCounterRateExpr("opshub_agent_network_receive_errors_total", "opshub_agent_network_transmit_errors_total", labelMatcher, window), nil, true
	case hostAlertMetricNetworkDropsRate:
		return prometheusNetworkCounterRateExpr("opshub_agent_network_receive_drops_total", "opshub_agent_network_transmit_drops_total", labelMatcher, window), nil, true
	case hostAlertMetricSmartHealth:
		return fmt.Sprintf("min by (device) (min_over_time(opshub_agent_disk_health{%s}[%s]))", labelMatcher, window), nil, true
	case hostAlertMetricDiskTemperature:
		return fmt.Sprintf("max by (device) (max_over_time(opshub_agent_disk_temperature_celsius{%s}[%s]))", labelMatcher, window), nil, true
	case hostAlertMetricJVMHeapUsage:
		return prometheusRangeAggregation("opshub_agent_jvm_heap_usage_percent", labelMatcher, window, cfg.Aggregation), nil, true
	case hostAlertMetricJVMThreadCount:
		return prometheusRangeAggregation("opshub_agent_jvm_thread_count", labelMatcher, window, cfg.Aggregation), nil, true
	case hostAlertMetricJVMGCTimeRate:
		return fmt.Sprintf("sum by (watch_id) (rate(opshub_agent_jvm_gc_collection_time_seconds_total{%s}[%s]))", labelMatcher, window), nil, true
	case hostAlertMetricPromTargetDown:
		matcher := fmt.Sprintf(`job="opshub_agent",host_id=%s`, strconv.Quote(hostID))
		return fmt.Sprintf("avg_over_time(up{%s}[%s])", matcher, prometheusDuration(maxInt(cfg.WindowSeconds, 180))), nil, true
	case hostAlertMetricAgentMetricsStale:
		matcher := fmt.Sprintf(`host_id=%s`, strconv.Quote(hostID))
		return fmt.Sprintf("time() - max_over_time(opshub_agent_last_report_timestamp_seconds{%s}[%s])", matcher, prometheusDuration(maxInt(cfg.WindowSeconds, 300))), nil, true
	default:
		return "", nil, false
	}
}

const hostAlertDiskIOPressureAwaitThresholdSeconds = 0.05

func diskIOPressureAwaitThreshold(rule *model.HostAlertRule) float64 {
	if rule != nil && rule.WatchConfig != nil && rule.WatchConfig.AwaitThresholdSeconds > 0 {
		return rule.WatchConfig.AwaitThresholdSeconds
	}
	return hostAlertDiskIOPressureAwaitThresholdSeconds
}

func prometheusDiskIOBusyExpr(matcher, window string) string {
	return fmt.Sprintf("sum by (device) (rate(opshub_agent_disk_io_time_seconds_total{%s}[%s])) * 100", matcher, window)
}

func prometheusDiskIOAwaitExpr(matcher, window string) string {
	readTime := fmt.Sprintf("sum by (device) (rate(opshub_agent_disk_read_time_seconds_total{%s}[%s]))", matcher, window)
	writeTime := fmt.Sprintf("sum by (device) (rate(opshub_agent_disk_write_time_seconds_total{%s}[%s]))", matcher, window)
	reads := fmt.Sprintf("sum by (device) (rate(opshub_agent_disk_reads_completed_total{%s}[%s]))", matcher, window)
	writes := fmt.Sprintf("sum by (device) (rate(opshub_agent_disk_writes_completed_total{%s}[%s]))", matcher, window)
	return fmt.Sprintf("((%s) + (%s)) / ((%s) + (%s))", readTime, writeTime, reads, writes)
}

func prometheusDiskIOQueueDepthExpr(matcher, window string) string {
	return fmt.Sprintf("sum by (device) (rate(opshub_agent_disk_io_weighted_time_seconds_total{%s}[%s]))", matcher, window)
}

func prometheusInodeUsageExpr(matcher string) string {
	used := fmt.Sprintf("max by (mount_point) (opshub_agent_filesystem_files_used{%s})", matcher)
	total := fmt.Sprintf("max by (mount_point) (opshub_agent_filesystem_files_total{%s})", matcher)
	return fmt.Sprintf("((%s) / (%s)) * 100", used, total)
}

func prometheusNetworkCounterRateExpr(receiveMetric, transmitMetric, matcher, window string) string {
	receive := fmt.Sprintf("sum by (interface) (rate(%s{%s}[%s]))", receiveMetric, matcher, window)
	transmit := fmt.Sprintf("sum by (interface) (rate(%s{%s}[%s]))", transmitMetric, matcher, window)
	return fmt.Sprintf("(%s) + (%s)", receive, transmit)
}

func prometheusHostLabelMatcher(hostID, dimensionKey, dimensionValue string) string {
	parts := []string{fmt.Sprintf("host_id=%s", strconv.Quote(hostID))}
	if strings.TrimSpace(dimensionKey) != "" && strings.TrimSpace(dimensionValue) != "" {
		parts = append(parts, fmt.Sprintf("%s=%s", prometheusLabelName(strings.TrimSpace(dimensionKey)), strconv.Quote(strings.TrimSpace(dimensionValue))))
	}
	return strings.Join(parts, ",")
}

func prometheusRangeAggregation(metric, matcher, window, aggregation string) string {
	base := fmt.Sprintf("%s{%s}", metric, matcher)
	switch strings.ToLower(strings.TrimSpace(aggregation)) {
	case "max":
		return fmt.Sprintf("max_over_time(%s[%s])", base, window)
	case "min":
		return fmt.Sprintf("min_over_time(%s[%s])", base, window)
	case "last":
		return base
	default:
		return fmt.Sprintf("avg_over_time(%s[%s])", base, window)
	}
}

func prometheusDuration(seconds int) string {
	if seconds <= 0 {
		seconds = hostAlertDefaultWindowSeconds
	}
	if seconds%3600 == 0 {
		return fmt.Sprintf("%dh", seconds/3600)
	}
	if seconds%60 == 0 {
		return fmt.Sprintf("%dm", seconds/60)
	}
	return fmt.Sprintf("%ds", seconds)
}

func prometheusLabelName(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "dimension"
	}
	for i, r := range value {
		if i == 0 {
			if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || r == '_' {
				continue
			}
			return "dimension"
		}
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			continue
		}
		return "dimension"
	}
	return value
}

type prometheusInstantSample struct {
	Metric map[string]string
	Value  float64
}

type prometheusQueryInstantResponse struct {
	Status    string `json:"status"`
	ErrorType string `json:"errorType"`
	Error     string `json:"error"`
	Data      struct {
		ResultType string `json:"resultType"`
		Result     []struct {
			Metric map[string]string `json:"metric"`
			Value  []interface{}     `json:"value"`
		} `json:"result"`
	} `json:"data"`
}

func (s *HostAlertService) queryPrometheusInstant(ctx context.Context, expr string, at time.Time) ([]prometheusInstantSample, error) {
	baseURL := s.promCfg.GetBaseURL()
	if strings.TrimSpace(baseURL) == "" {
		return nil, nil
	}

	values := url.Values{}
	values.Set("query", expr)
	if !at.IsZero() {
		values.Set("time", strconv.FormatInt(at.Unix(), 10))
	}

	queryCtx, cancel := context.WithTimeout(ctx, time.Duration(s.promCfg.GetQueryTimeoutSeconds())*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(queryCtx, http.MethodGet, baseURL+"/api/v1/query?"+values.Encode(), nil)
	if err != nil {
		return nil, err
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求 Prometheus 失败: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Prometheus 返回异常状态 %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var result prometheusQueryInstantResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("解析 Prometheus 响应失败: %w", err)
	}
	if result.Status != "success" {
		errText := strings.TrimSpace(result.Error)
		if errText == "" {
			errText = "unknown error"
		}
		return nil, fmt.Errorf("Prometheus 查询失败: %s", errText)
	}

	samples := make([]prometheusInstantSample, 0, len(result.Data.Result))
	for _, item := range result.Data.Result {
		if len(item.Value) != 2 {
			continue
		}
		valueText, ok := item.Value[1].(string)
		if !ok {
			continue
		}
		value, err := strconv.ParseFloat(valueText, 64)
		if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
			continue
		}
		samples = append(samples, prometheusInstantSample{
			Metric: item.Metric,
			Value:  value,
		})
	}
	return samples, nil
}

func selectPrometheusAlertSample(samples []prometheusInstantSample, metric, dimensionKey, dimensionValue string) prometheusInstantSample {
	if len(samples) == 0 {
		return prometheusInstantSample{}
	}
	dimensionKey = strings.TrimSpace(dimensionKey)
	dimensionValue = strings.TrimSpace(dimensionValue)
	if dimensionKey != "" && dimensionValue != "" {
		for _, sample := range samples {
			if sample.Metric[dimensionKey] == dimensionValue {
				return sample
			}
		}
	}
	selected := samples[0]
	for _, sample := range samples[1:] {
		if hostAlertMetricIsLowerBad(metric) {
			if sample.Value < selected.Value {
				selected = sample
			}
		} else if sample.Value > selected.Value {
			selected = sample
		}
	}
	return selected
}

func hostAlertMetricIsLowerBad(metric string) bool {
	switch strings.TrimSpace(metric) {
	case hostAlertMetricMemoryAvailable, hostAlertMetricPromTargetDown, hostAlertMetricProcessMissing, hostAlertMetricPortListen, hostAlertMetricHTTPHealth, hostAlertMetricSmartHealth:
		return true
	default:
		return false
	}
}

func hostAlertMetricIsAlerting(metric string, current, threshold float64) bool {
	if hostAlertMetricIsLowerBad(metric) {
		return current < threshold
	}
	return current >= threshold
}

func hostAlertMetricIsRecovering(metric string, current, recoverThreshold float64) bool {
	if hostAlertMetricIsLowerBad(metric) {
		return current >= recoverThreshold
	}
	return current < recoverThreshold
}

func computeAgentReportStaleSecondsAt(host *assetbiz.Host, threshold float64, now time.Time) float64 {
	if host == nil {
		return 0
	}
	for _, value := range []*time.Time{host.AgentLastReportAt, host.AgentLastHeartbeatAt, host.LastSeen} {
		if value != nil && !value.IsZero() {
			return now.Sub(*value).Seconds()
		}
	}
	if threshold <= 0 {
		threshold = 180
	}
	return threshold + 1
}

func buildHostAlertMessage(host *assetbiz.Host, rule *model.HostAlertRule, evaluation hostAlertEvaluation) AlertMessage {
	message := baseHostAlertMessage(host, rule, mapHostAlertType(rule.Metric))
	message.Status = firstNonEmptyString(rule.Severity, "warning")
	alertMessageWithValues(&message, evaluation.CurrentValue, evaluation.Threshold)
	message.Message = evaluation.TriggerMessage
	message.Message = renderHostAlertNotificationTemplate(rule, host, evaluation, "firing", message.Message)
	return message
}

func buildHostRecoveryMessage(host *assetbiz.Host, rule *model.HostAlertRule, evaluation hostAlertEvaluation) AlertMessage {
	message := baseHostAlertMessage(host, rule, mapHostRecoveryAlertType(rule.Metric))
	message.Status = model.AlertIncidentStatusResolved
	alertMessageWithValues(&message, evaluation.CurrentValue, evaluation.RecoverThreshold)
	message.Message = evaluation.RecoveryMessage
	message.Message = renderHostAlertNotificationTemplate(rule, host, evaluation, "resolved", message.Message)
	return message
}

func baseHostAlertMessage(host *assetbiz.Host, rule *model.HostAlertRule, alertType string) AlertMessage {
	now := time.Now()
	resourceTarget := firstNonEmptyHostValue(host.PrimaryPrivateIP, host.IP, host.PrimaryPublicIP)
	return AlertMessage{
		AlertType:      alertType,
		ResourceType:   "host",
		ResourceID:     host.ID,
		ResourceName:   host.Name,
		ResourceTarget: resourceTarget,
		Metric:         rule.Metric,
		Severity:       firstNonEmptyString(rule.Severity, "warning"),
		Timestamp:      now.Format("2006-01-02 15:04:05"),
		AlertRuleID:    &rule.ID,
	}
}

func buildHostAlertTriggerText(host *assetbiz.Host, rule *model.HostAlertRule, current float64, dimensionKey, dimensionValue string) string {
	dimension := hostAlertDimensionText(dimensionKey, dimensionValue)
	switch rule.Metric {
	case hostAlertMetricCPUUsage:
		return fmt.Sprintf("主机 %s CPU 使用率 %.2f%%，超过阈值 %.2f%%", host.Name, current, rule.Threshold)
	case hostAlertMetricMemoryUsage:
		return fmt.Sprintf("主机 %s 内存使用率 %.2f%%，超过阈值 %.2f%%", host.Name, current, rule.Threshold)
	case hostAlertMetricMemoryAvailable:
		return fmt.Sprintf("主机 %s 内存可用率 %.2f%%，低于阈值 %.2f%%", host.Name, current, rule.Threshold)
	case hostAlertMetricDiskUsage:
		return fmt.Sprintf("主机 %s 磁盘使用率%s %.2f%%，超过阈值 %.2f%%", host.Name, dimension, current, rule.Threshold)
	case hostAlertMetricDiskIOAwait:
		return fmt.Sprintf("主机 %s 磁盘 IO 延迟%s %.3f 秒，超过阈值 %.3f 秒", host.Name, dimension, current, rule.Threshold)
	case hostAlertMetricDiskIOPressure:
		return fmt.Sprintf("主机 %s 磁盘 IO 压力%s busy %.2f%%，超过阈值 %.2f%% 且延迟偏高", host.Name, dimension, current, rule.Threshold)
	case hostAlertMetricInodeUsage:
		return fmt.Sprintf("主机 %s inode 使用率%s %.2f%%，超过阈值 %.2f%%", host.Name, dimension, current, rule.Threshold)
	case hostAlertMetricFilesystemReadonly:
		return fmt.Sprintf("主机 %s 文件系统%s只读状态 %.0f，达到阈值 %.0f", host.Name, dimension, current, rule.Threshold)
	case hostAlertMetricCPUIOWait:
		return fmt.Sprintf("主机 %s CPU iowait %.2f%%，超过阈值 %.2f%%", host.Name, current, rule.Threshold)
	case hostAlertMetricLoadPerCore:
		return fmt.Sprintf("主机 %s Load per core %.2f，超过阈值 %.2f", host.Name, current, rule.Threshold)
	case hostAlertMetricPromTargetDown:
		return fmt.Sprintf("主机 %s Prometheus 抓取可用率 %.2f，低于阈值 %.2f", host.Name, current, rule.Threshold)
	case hostAlertMetricAgentOffline, hostAlertMetricAgentReportStale:
		return fmt.Sprintf("主机 %s Agent 上报已超时 %.0f 秒，超过阈值 %.0f 秒", host.Name, current, rule.Threshold)
	case hostAlertMetricAgentMetricsStale:
		return fmt.Sprintf("主机 %s Agent metrics 时间戳已过期 %.0f 秒，超过阈值 %.0f 秒", host.Name, current, rule.Threshold)
	case hostAlertMetricProcessMissing:
		return fmt.Sprintf("主机 %s 关键进程%s匹配数量 %.0f，低于阈值 %.0f", host.Name, dimension, current, rule.Threshold)
	case hostAlertMetricProcessCPUUsage:
		return fmt.Sprintf("主机 %s 关键进程%s CPU 使用率 %.2f%%，超过阈值 %.2f%%", host.Name, dimension, current, rule.Threshold)
	case hostAlertMetricProcessMemoryUsage:
		return fmt.Sprintf("主机 %s 关键进程%s内存使用率 %.2f%%，超过阈值 %.2f%%", host.Name, dimension, current, rule.Threshold)
	case hostAlertMetricPortListen:
		return fmt.Sprintf("主机 %s 关键端口%s监听状态 %.0f，低于阈值 %.0f", host.Name, dimension, current, rule.Threshold)
	default:
		return fmt.Sprintf("主机 %s 触发告警规则 %s", host.Name, rule.Name)
	}
}

func buildHostAlertRecoveryText(host *assetbiz.Host, rule *model.HostAlertRule, current, recoverThreshold float64, dimensionKey, dimensionValue string) string {
	dimension := hostAlertDimensionText(dimensionKey, dimensionValue)
	switch rule.Metric {
	case hostAlertMetricCPUUsage:
		return fmt.Sprintf("主机 %s CPU 使用率已恢复到 %.2f%%，低于恢复阈值 %.2f%%", host.Name, current, recoverThreshold)
	case hostAlertMetricMemoryUsage:
		return fmt.Sprintf("主机 %s 内存使用率已恢复到 %.2f%%，低于恢复阈值 %.2f%%", host.Name, current, recoverThreshold)
	case hostAlertMetricMemoryAvailable:
		return fmt.Sprintf("主机 %s 内存可用率已恢复到 %.2f%%，高于恢复阈值 %.2f%%", host.Name, current, recoverThreshold)
	case hostAlertMetricDiskUsage:
		return fmt.Sprintf("主机 %s 磁盘使用率%s已恢复到 %.2f%%，低于恢复阈值 %.2f%%", host.Name, dimension, current, recoverThreshold)
	case hostAlertMetricDiskIOAwait:
		return fmt.Sprintf("主机 %s 磁盘 IO 延迟%s已恢复到 %.3f 秒，低于恢复阈值 %.3f 秒", host.Name, dimension, current, recoverThreshold)
	case hostAlertMetricDiskIOPressure:
		return fmt.Sprintf("主机 %s 磁盘 IO 压力%s已恢复到 %.2f%%，低于恢复阈值 %.2f%% 或延迟已恢复", host.Name, dimension, current, recoverThreshold)
	case hostAlertMetricInodeUsage:
		return fmt.Sprintf("主机 %s inode 使用率%s已恢复到 %.2f%%，低于恢复阈值 %.2f%%", host.Name, dimension, current, recoverThreshold)
	case hostAlertMetricFilesystemReadonly:
		return fmt.Sprintf("主机 %s 文件系统%s只读状态已恢复到 %.0f", host.Name, dimension, current)
	case hostAlertMetricCPUIOWait:
		return fmt.Sprintf("主机 %s CPU iowait 已恢复到 %.2f%%，低于恢复阈值 %.2f%%", host.Name, current, recoverThreshold)
	case hostAlertMetricLoadPerCore:
		return fmt.Sprintf("主机 %s Load per core 已恢复到 %.2f，低于恢复阈值 %.2f", host.Name, current, recoverThreshold)
	case hostAlertMetricPromTargetDown:
		return fmt.Sprintf("主机 %s Prometheus 抓取可用率已恢复到 %.2f，高于恢复阈值 %.2f", host.Name, current, recoverThreshold)
	case hostAlertMetricAgentOffline, hostAlertMetricAgentReportStale:
		return fmt.Sprintf("主机 %s Agent 上报已恢复，当前超时 %.0f 秒", host.Name, current)
	case hostAlertMetricAgentMetricsStale:
		return fmt.Sprintf("主机 %s Agent metrics 时间戳已恢复，当前过期 %.0f 秒", host.Name, current)
	case hostAlertMetricProcessMissing:
		return fmt.Sprintf("主机 %s 关键进程%s匹配数量已恢复到 %.0f", host.Name, dimension, current)
	case hostAlertMetricProcessCPUUsage:
		return fmt.Sprintf("主机 %s 关键进程%s CPU 使用率已恢复到 %.2f%%，低于恢复阈值 %.2f%%", host.Name, dimension, current, recoverThreshold)
	case hostAlertMetricProcessMemoryUsage:
		return fmt.Sprintf("主机 %s 关键进程%s内存使用率已恢复到 %.2f%%，低于恢复阈值 %.2f%%", host.Name, dimension, current, recoverThreshold)
	case hostAlertMetricPortListen:
		return fmt.Sprintf("主机 %s 关键端口%s监听已恢复", host.Name, dimension)
	default:
		return fmt.Sprintf("主机 %s 告警规则 %s 已恢复", host.Name, rule.Name)
	}
}

func buildHostAlertSummary(host *assetbiz.Host, rule *model.HostAlertRule, current, recoverThreshold float64, dimensionKey, dimensionValue string) string {
	dimension := hostAlertDimensionText(dimensionKey, dimensionValue)
	switch rule.Metric {
	case hostAlertMetricAgentOffline, hostAlertMetricAgentReportStale:
		return fmt.Sprintf("%s 当前上报超时 %.0f 秒，触发阈值 %.0f 秒，恢复阈值 %.0f 秒", host.Name, current, rule.Threshold, recoverThreshold)
	case hostAlertMetricAgentMetricsStale:
		return fmt.Sprintf("%s 当前 metrics 时间戳过期 %.0f 秒，触发阈值 %.0f 秒，恢复阈值 %.0f 秒", host.Name, current, rule.Threshold, recoverThreshold)
	case hostAlertMetricDiskIOAwait:
		return fmt.Sprintf("%s 当前%s%s %.3f 秒，触发阈值 %.3f 秒，恢复阈值 %.3f 秒", host.Name, hostAlertMetricText(rule.Metric), dimension, current, rule.Threshold, recoverThreshold)
	case hostAlertMetricLoadPerCore, hostAlertMetricPromTargetDown, hostAlertMetricProcessMissing, hostAlertMetricPortListen, hostAlertMetricFilesystemReadonly:
		return fmt.Sprintf("%s 当前%s%s %.2f，触发阈值 %.2f，恢复阈值 %.2f", host.Name, hostAlertMetricText(rule.Metric), dimension, current, rule.Threshold, recoverThreshold)
	default:
		return fmt.Sprintf("%s 当前%s%s %.2f%%，触发阈值 %.2f%%，恢复阈值 %.2f%%", host.Name, hostAlertMetricText(rule.Metric), dimension, current, rule.Threshold, recoverThreshold)
	}
}

func alertMessageWithValues(message *AlertMessage, current, threshold float64) {
	message.CurrentValue = &current
	message.ThresholdValue = &threshold
}

func evaluateHostAlertRule(host *assetbiz.Host, rule *model.HostAlertRule) bool {
	cfg := effectiveHostAlertRuleConfig(rule)
	service := &HostAlertService{agentReportInterval: 60 * time.Second}
	evaluation, ok := service.evaluateHostAlertRuleSample(context.Background(), host, rule, cfg, time.Now())
	return ok && evaluation.Alerting
}

func computeOfflineSeconds(host *assetbiz.Host) float64 {
	return computeAgentReportStaleSecondsAt(host, 180, time.Now())
}

func mapHostAlertType(metric string) string {
	switch metric {
	case hostAlertMetricCPUUsage:
		return "high_cpu_usage"
	case hostAlertMetricMemoryUsage:
		return "high_memory_usage"
	case hostAlertMetricMemoryAvailable:
		return "low_memory_available"
	case hostAlertMetricDiskUsage:
		return "high_disk_usage"
	case hostAlertMetricDiskIOAwait:
		return "high_disk_io_await"
	case hostAlertMetricDiskIOPressure:
		return "high_disk_io_pressure"
	case hostAlertMetricInodeUsage:
		return "high_inode_usage"
	case hostAlertMetricFilesystemReadonly:
		return "filesystem_readonly"
	case hostAlertMetricCPUIOWait:
		return "high_cpu_iowait"
	case hostAlertMetricLoadPerCore:
		return "high_load_per_core"
	case hostAlertMetricNetworkErrorsRate:
		return "high_network_errors_rate"
	case hostAlertMetricNetworkDropsRate:
		return "high_network_drops_rate"
	case hostAlertMetricPromTargetDown:
		return "prometheus_target_down"
	case hostAlertMetricAgentOffline, hostAlertMetricAgentReportStale:
		return "agent_report_stale"
	case hostAlertMetricAgentMetricsStale:
		return "agent_metrics_stale"
	case hostAlertMetricProcessMissing:
		return "process_missing"
	case hostAlertMetricProcessCPUUsage:
		return "high_process_cpu_usage"
	case hostAlertMetricProcessMemoryUsage:
		return "high_process_memory_usage"
	case hostAlertMetricProcessRestarted:
		return "process_restarted"
	case hostAlertMetricPortListen:
		return "port_not_listening"
	case hostAlertMetricHTTPHealth:
		return "http_health_failed"
	case hostAlertMetricSmartHealth:
		return "disk_smart_unhealthy"
	case hostAlertMetricDiskTemperature:
		return "high_disk_temperature"
	case hostAlertMetricJVMHeapUsage:
		return "high_jvm_heap_usage"
	case hostAlertMetricJVMThreadCount:
		return "high_jvm_thread_count"
	case hostAlertMetricJVMGCTimeRate:
		return "high_jvm_gc_time_rate"
	default:
		return metric
	}
}

func mapHostRecoveryAlertType(metric string) string {
	alertType := mapHostAlertType(metric)
	if strings.HasSuffix(alertType, "_recovered") {
		return alertType
	}
	return alertType + "_recovered"
}

func hostAlertMetricText(metric string) string {
	switch metric {
	case hostAlertMetricCPUUsage:
		return "CPU 使用率"
	case hostAlertMetricMemoryUsage:
		return "内存使用率"
	case hostAlertMetricMemoryAvailable:
		return "内存可用率"
	case hostAlertMetricDiskUsage:
		return "磁盘使用率"
	case hostAlertMetricDiskIOAwait:
		return "磁盘 IO 延迟"
	case hostAlertMetricDiskIOPressure:
		return "磁盘 IO 压力"
	case hostAlertMetricInodeUsage:
		return "inode 使用率"
	case hostAlertMetricFilesystemReadonly:
		return "文件系统只读"
	case hostAlertMetricCPUIOWait:
		return "CPU iowait"
	case hostAlertMetricLoadPerCore:
		return "Load per core"
	case hostAlertMetricNetworkErrorsRate:
		return "网络错误速率"
	case hostAlertMetricNetworkDropsRate:
		return "网络丢包速率"
	case hostAlertMetricPromTargetDown:
		return "Prometheus 抓取可用率"
	case hostAlertMetricAgentOffline, hostAlertMetricAgentReportStale:
		return "Agent 上报超时"
	case hostAlertMetricAgentMetricsStale:
		return "Agent metrics 时间戳过期"
	case hostAlertMetricProcessMissing:
		return "关键进程数量"
	case hostAlertMetricProcessCPUUsage:
		return "关键进程 CPU 使用率"
	case hostAlertMetricProcessMemoryUsage:
		return "关键进程内存使用率"
	case hostAlertMetricProcessRestarted:
		return "关键进程重启"
	case hostAlertMetricPortListen:
		return "关键端口监听状态"
	case hostAlertMetricHTTPHealth:
		return "HTTP 健康检查"
	case hostAlertMetricSmartHealth:
		return "磁盘健康状态"
	case hostAlertMetricDiskTemperature:
		return "磁盘温度"
	case hostAlertMetricJVMHeapUsage:
		return "JVM Heap 使用率"
	case hostAlertMetricJVMThreadCount:
		return "JVM 线程数"
	case hostAlertMetricJVMGCTimeRate:
		return "JVM GC 时间速率"
	default:
		return metric
	}
}

func hostAlertDimensionText(dimensionKey, dimensionValue string) string {
	dimensionKey = strings.TrimSpace(dimensionKey)
	dimensionValue = strings.TrimSpace(dimensionValue)
	if dimensionKey == "" || dimensionValue == "" {
		return ""
	}
	return fmt.Sprintf("（%s=%s）", dimensionKey, dimensionValue)
}

func renderHostAlertNotificationTemplate(rule *model.HostAlertRule, host *assetbiz.Host, evaluation hostAlertEvaluation, status, fallback string) string {
	if rule == nil || strings.TrimSpace(rule.NotificationTemplate) == "" {
		return fallback
	}
	return renderHostAlertTemplateText(rule.NotificationTemplate, rule, host, evaluation, status, fallback)
}

func renderHostAlertGroupKey(rule *model.HostAlertRule, host *assetbiz.Host, evaluation hostAlertEvaluation) string {
	if rule == nil || strings.TrimSpace(rule.GroupKey) == "" {
		return ""
	}
	return renderHostAlertTemplateText(rule.GroupKey, rule, host, evaluation, "", evaluation.Summary)
}

func renderHostAlertTemplateText(template string, rule *model.HostAlertRule, host *assetbiz.Host, evaluation hostAlertEvaluation, status, fallback string) string {
	text := strings.TrimSpace(template)
	if text == "" {
		return fallback
	}
	hostName := ""
	hostTarget := ""
	if host != nil {
		hostName = host.Name
		hostTarget = firstNonEmptyHostValue(host.PrimaryPrivateIP, host.IP, host.PrimaryPublicIP)
	}
	ruleName := ""
	metric := ""
	severity := ""
	if rule != nil {
		ruleName = rule.Name
		metric = rule.Metric
		severity = firstNonEmptyString(rule.Severity, "warning")
	}
	replacements := map[string]string{
		"{{rule}}":             ruleName,
		"{{host}}":             hostName,
		"{{target}}":           hostTarget,
		"{{metric}}":           metric,
		"{{metricText}}":       hostAlertMetricText(metric),
		"{{current}}":          formatHostAlertTemplateFloat(evaluation.CurrentValue),
		"{{threshold}}":        formatHostAlertTemplateFloat(evaluation.Threshold),
		"{{recoverThreshold}}": formatHostAlertTemplateFloat(evaluation.RecoverThreshold),
		"{{dimension}}":        hostAlertDimensionText(evaluation.DimensionKey, evaluation.DimensionValue),
		"{{dimensionKey}}":     evaluation.DimensionKey,
		"{{dimensionValue}}":   evaluation.DimensionValue,
		"{{severity}}":         severity,
		"{{status}}":           status,
		"{{summary}}":          evaluation.Summary,
		"{{message}}":          fallback,
	}
	for key, value := range replacements {
		text = strings.ReplaceAll(text, key, value)
	}
	return text
}

func formatHostAlertTemplateFloat(value float64) string {
	if value == math.Trunc(value) {
		return strconv.FormatInt(int64(value), 10)
	}
	return strconv.FormatFloat(value, 'f', 2, 64)
}

func applyHostAlertIncidentLabels(incident *model.AlertIncident, rule *model.HostAlertRule, host *assetbiz.Host, evaluation hostAlertEvaluation) {
	if incident == nil {
		return
	}
	labels := decodeHostAlertStringMap(incident.LabelsJSON)
	if labels == nil {
		labels = map[string]string{}
	}
	if groupKey := renderHostAlertGroupKey(rule, host, evaluation); groupKey != "" {
		labels["group_key"] = groupKey
	}
	if rule != nil {
		labels["rule_name"] = rule.Name
		labels["metric"] = rule.Metric
	}
	if evaluation.DimensionKey != "" && evaluation.DimensionValue != "" {
		labels["dimension_key"] = evaluation.DimensionKey
		labels["dimension_value"] = evaluation.DimensionValue
	}
	data, err := json.Marshal(labels)
	if err != nil {
		incident.LabelsJSON = "{}"
		return
	}
	incident.LabelsJSON = string(data)
}

func decodeHostAlertStringMap(raw string) map[string]string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" {
		return map[string]string{}
	}
	var labels map[string]string
	if err := json.Unmarshal([]byte(raw), &labels); err != nil {
		return map[string]string{}
	}
	return labels
}

func buildHostAlertFingerprint(rule *model.HostAlertRule, host *assetbiz.Host, dimensionKey, dimensionValue string) string {
	resource := fmt.Sprintf(
		"%d|host|%d|%s|%s|%s",
		rule.ID,
		host.ID,
		strings.TrimSpace(rule.Metric),
		strings.TrimSpace(dimensionKey),
		strings.TrimSpace(dimensionValue),
	)
	sum := sha256.Sum256([]byte(resource))
	return hex.EncodeToString(sum[:])
}

func applyHostAlertRuleSaveDefaults(rule *model.HostAlertRule) {
	if rule == nil {
		return
	}
	normalizeHostAlertRuleHostScope(rule)
	if strings.TrimSpace(rule.Severity) == "" {
		rule.Severity = "warning"
	}
	if rule.WindowSeconds <= 0 {
		rule.WindowSeconds = hostAlertDefaultWindowSeconds
	}
	if strings.TrimSpace(rule.Aggregation) == "" {
		rule.Aggregation = hostAlertDefaultAggregation
	}
	if strings.TrimSpace(rule.Datasource) == "" {
		rule.Datasource = hostAlertDefaultDatasource
	}
	if isHostAlertWatchMetric(rule.Metric) {
		rule.Datasource = "agent_snapshot"
		if rule.WatchConfig != nil {
			normalized := normalizedHostAlertWatchConfig(rule)
			rule.WatchConfig = normalized
			rule.DimensionKey = "watch_id"
			rule.DimensionValue = normalized.WatchID
		}
	}
	rule.Datasource = strings.TrimSpace(rule.Datasource)
	rule.DimensionKey = strings.TrimSpace(rule.DimensionKey)
	rule.DimensionValue = strings.TrimSpace(rule.DimensionValue)
	rule.GroupKey = strings.TrimSpace(rule.GroupKey)
	if strings.TrimSpace(rule.NoDataPolicy) == "" {
		rule.NoDataPolicy = hostAlertNoDataPolicyIgnore
	}
	rule.NoDataPolicy = strings.TrimSpace(rule.NoDataPolicy)
	profile := hostAlertMetricDefaultProfile(rule.Metric)
	if rule.TriggerCount <= 0 {
		rule.TriggerCount = profile.triggerCount
	}
	if rule.TriggerTotal <= 0 {
		rule.TriggerTotal = profile.triggerTotal
	}
	if rule.TriggerTotal < rule.TriggerCount {
		rule.TriggerTotal = rule.TriggerCount
	}
	if rule.RecoverCount <= 0 {
		rule.RecoverCount = profile.recoverCount
	}
	if rule.RepeatInterval <= 0 {
		rule.RepeatInterval = rule.AlertInterval
	}
	if rule.RepeatInterval <= 0 {
		rule.RepeatInterval = hostAlertDefaultRepeatInterval
	}
	if rule.AlertInterval <= 0 {
		rule.AlertInterval = rule.RepeatInterval
	}
	if rule.SuppressForMinutes < 0 {
		rule.SuppressForMinutes = 0
	}
}

func applyHostAlertRuleResponseDefaults(rule *model.HostAlertRule) {
	if rule == nil {
		return
	}
	applyHostAlertRuleSaveDefaults(rule)
	cfg := effectiveHostAlertRuleConfig(rule)
	rule.WindowSeconds = cfg.WindowSeconds
	rule.Aggregation = cfg.Aggregation
	rule.TriggerCount = cfg.TriggerCount
	rule.TriggerTotal = cfg.TriggerTotal
	rule.RecoverCount = cfg.RecoverCount
	rule.RepeatInterval = int(cfg.RepeatInterval / time.Second)
	rule.Datasource = cfg.Datasource
	rule.DimensionKey = cfg.DimensionKey
	rule.DimensionValue = cfg.DimensionValue
	rule.NoDataPolicy = cfg.NoDataPolicy
	if rule.RecoverThreshold == nil {
		recoverThreshold := cfg.RecoverThreshold
		rule.RecoverThreshold = &recoverThreshold
	}
}

func effectiveHostAlertRuleConfig(rule *model.HostAlertRule) hostAlertRuleConfig {
	profile := hostAlertMetricDefaultProfile("")
	if rule != nil {
		profile = hostAlertMetricDefaultProfile(rule.Metric)
	}
	cfg := hostAlertRuleConfig{
		WindowSeconds:    hostAlertDefaultWindowSeconds,
		Aggregation:      hostAlertDefaultAggregation,
		TriggerCount:     profile.triggerCount,
		TriggerTotal:     profile.triggerTotal,
		RecoverThreshold: profile.recoverThreshold,
		RecoverCount:     profile.recoverCount,
		RepeatInterval:   time.Duration(hostAlertDefaultRepeatInterval) * time.Second,
		Datasource:       hostAlertDefaultDatasource,
		NoDataPolicy:     hostAlertNoDataPolicyIgnore,
	}
	if rule == nil {
		return cfg
	}
	if rule.WindowSeconds > 0 {
		cfg.WindowSeconds = rule.WindowSeconds
	}
	if strings.TrimSpace(rule.Aggregation) != "" {
		cfg.Aggregation = strings.TrimSpace(rule.Aggregation)
	}
	if strings.TrimSpace(rule.Datasource) != "" {
		cfg.Datasource = strings.TrimSpace(rule.Datasource)
	}
	cfg.DimensionKey = strings.TrimSpace(rule.DimensionKey)
	cfg.DimensionValue = strings.TrimSpace(rule.DimensionValue)
	if strings.EqualFold(cfg.Datasource, "prometheus") && cfg.DimensionKey == "" {
		switch rule.Metric {
		case hostAlertMetricDiskUsage, hostAlertMetricInodeUsage, hostAlertMetricFilesystemReadonly:
			cfg.DimensionKey = "mount_point"
		case hostAlertMetricDiskIOAwait, hostAlertMetricDiskIOPressure, hostAlertMetricSmartHealth, hostAlertMetricDiskTemperature:
			cfg.DimensionKey = "device"
		case hostAlertMetricNetworkErrorsRate, hostAlertMetricNetworkDropsRate:
			cfg.DimensionKey = "interface"
		case hostAlertMetricJVMGCTimeRate:
			cfg.DimensionKey = "watch_id"
		}
	}
	if isHostAlertWatchMetric(rule.Metric) {
		cfg.Datasource = "agent_snapshot"
		cfg.DimensionKey = "watch_id"
		if watch := normalizedHostAlertWatchConfig(rule); watch != nil {
			cfg.DimensionValue = watch.WatchID
		}
	}
	if strings.TrimSpace(rule.NoDataPolicy) != "" {
		cfg.NoDataPolicy = strings.TrimSpace(rule.NoDataPolicy)
	}
	if rule.TriggerCount > 0 {
		cfg.TriggerCount = rule.TriggerCount
	}
	if rule.TriggerTotal > 0 {
		cfg.TriggerTotal = rule.TriggerTotal
	}
	if cfg.TriggerTotal < cfg.TriggerCount {
		cfg.TriggerTotal = cfg.TriggerCount
	}
	if rule.Metric == hostAlertMetricCPUUsage && cfg.TriggerCount <= 1 && cfg.TriggerTotal <= 1 {
		cfg.TriggerCount = 4
		cfg.TriggerTotal = 5
	}
	if rule.RecoverThreshold != nil {
		cfg.RecoverThreshold = *rule.RecoverThreshold
	} else {
		cfg.RecoverThreshold = defaultRecoverThreshold(rule.Metric, rule.Threshold)
	}
	if rule.RecoverCount > 0 {
		cfg.RecoverCount = rule.RecoverCount
	}
	repeatSeconds := rule.RepeatInterval
	if repeatSeconds <= 0 {
		repeatSeconds = rule.AlertInterval
	}
	if repeatSeconds <= 0 {
		repeatSeconds = hostAlertDefaultRepeatInterval
	}
	cfg.RepeatInterval = time.Duration(repeatSeconds) * time.Second
	return cfg
}

type hostAlertMetricProfile struct {
	triggerCount     int
	triggerTotal     int
	recoverCount     int
	recoverThreshold float64
}

func hostAlertMetricDefaultProfile(metric string) hostAlertMetricProfile {
	switch metric {
	case hostAlertMetricCPUUsage:
		return hostAlertMetricProfile{triggerCount: 4, triggerTotal: 5, recoverCount: 3, recoverThreshold: 70}
	case hostAlertMetricMemoryUsage:
		return hostAlertMetricProfile{triggerCount: 4, triggerTotal: 5, recoverCount: 3, recoverThreshold: 85}
	case hostAlertMetricMemoryAvailable:
		return hostAlertMetricProfile{triggerCount: 1, triggerTotal: 1, recoverCount: 3, recoverThreshold: 20}
	case hostAlertMetricDiskUsage:
		return hostAlertMetricProfile{triggerCount: 3, triggerTotal: 3, recoverCount: 3, recoverThreshold: 80}
	case hostAlertMetricDiskIOAwait:
		return hostAlertMetricProfile{triggerCount: 1, triggerTotal: 1, recoverCount: 3, recoverThreshold: 0.04}
	case hostAlertMetricDiskIOPressure:
		return hostAlertMetricProfile{triggerCount: 1, triggerTotal: 1, recoverCount: 3, recoverThreshold: 70}
	case hostAlertMetricInodeUsage:
		return hostAlertMetricProfile{triggerCount: 1, triggerTotal: 1, recoverCount: 3, recoverThreshold: 80}
	case hostAlertMetricFilesystemReadonly:
		return hostAlertMetricProfile{triggerCount: 1, triggerTotal: 1, recoverCount: 1, recoverThreshold: 1}
	case hostAlertMetricCPUIOWait:
		return hostAlertMetricProfile{triggerCount: 1, triggerTotal: 1, recoverCount: 3, recoverThreshold: 7}
	case hostAlertMetricLoadPerCore:
		return hostAlertMetricProfile{triggerCount: 1, triggerTotal: 1, recoverCount: 3, recoverThreshold: 0.7}
	case hostAlertMetricNetworkErrorsRate, hostAlertMetricNetworkDropsRate:
		return hostAlertMetricProfile{triggerCount: 1, triggerTotal: 1, recoverCount: 2, recoverThreshold: 0.5}
	case hostAlertMetricSmartHealth:
		return hostAlertMetricProfile{triggerCount: 1, triggerTotal: 1, recoverCount: 1, recoverThreshold: 1}
	case hostAlertMetricDiskTemperature:
		return hostAlertMetricProfile{triggerCount: 1, triggerTotal: 1, recoverCount: 2, recoverThreshold: 65}
	case hostAlertMetricHTTPHealth:
		return hostAlertMetricProfile{triggerCount: 1, triggerTotal: 1, recoverCount: 2, recoverThreshold: 1}
	case hostAlertMetricProcessRestarted:
		return hostAlertMetricProfile{triggerCount: 1, triggerTotal: 1, recoverCount: 1, recoverThreshold: 1}
	case hostAlertMetricJVMHeapUsage:
		return hostAlertMetricProfile{triggerCount: 2, triggerTotal: 3, recoverCount: 3, recoverThreshold: 75}
	case hostAlertMetricJVMThreadCount:
		return hostAlertMetricProfile{triggerCount: 2, triggerTotal: 3, recoverCount: 3, recoverThreshold: 800}
	case hostAlertMetricJVMGCTimeRate:
		return hostAlertMetricProfile{triggerCount: 2, triggerTotal: 3, recoverCount: 3, recoverThreshold: 0.2}
	case hostAlertMetricPromTargetDown:
		return hostAlertMetricProfile{triggerCount: 1, triggerTotal: 1, recoverCount: 2, recoverThreshold: 0.99}
	case hostAlertMetricAgentOffline, hostAlertMetricAgentReportStale, hostAlertMetricAgentMetricsStale:
		return hostAlertMetricProfile{triggerCount: 1, triggerTotal: 1, recoverCount: 2, recoverThreshold: 180}
	case hostAlertMetricProcessMissing, hostAlertMetricPortListen:
		return hostAlertMetricProfile{triggerCount: 1, triggerTotal: 1, recoverCount: 2, recoverThreshold: 1}
	case hostAlertMetricProcessCPUUsage:
		return hostAlertMetricProfile{triggerCount: 3, triggerTotal: 5, recoverCount: 3, recoverThreshold: 70}
	case hostAlertMetricProcessMemoryUsage:
		return hostAlertMetricProfile{triggerCount: 3, triggerTotal: 5, recoverCount: 3, recoverThreshold: 75}
	default:
		return hostAlertMetricProfile{triggerCount: 1, triggerTotal: 1, recoverCount: 1, recoverThreshold: 0}
	}
}

func defaultRecoverThreshold(metric string, threshold float64) float64 {
	if threshold <= 0 {
		return hostAlertMetricDefaultProfile(metric).recoverThreshold
	}
	switch metric {
	case hostAlertMetricAgentOffline, hostAlertMetricAgentReportStale, hostAlertMetricAgentMetricsStale, hostAlertMetricProcessMissing, hostAlertMetricPortListen, hostAlertMetricHTTPHealth, hostAlertMetricSmartHealth:
		return threshold
	case hostAlertMetricMemoryAvailable:
		return threshold + 5
	case hostAlertMetricPromTargetDown:
		return threshold
	case hostAlertMetricLoadPerCore:
		return maxFloat64(0, threshold-0.3)
	case hostAlertMetricDiskIOAwait:
		return threshold * 0.8
	case hostAlertMetricCPUIOWait:
		return maxFloat64(0, threshold-3)
	case hostAlertMetricFilesystemReadonly, hostAlertMetricProcessRestarted:
		return threshold
	case hostAlertMetricNetworkErrorsRate, hostAlertMetricNetworkDropsRate:
		return maxFloat64(0, threshold*0.5)
	case hostAlertMetricMemoryUsage, hostAlertMetricDiskUsage, hostAlertMetricInodeUsage, hostAlertMetricDiskTemperature, hostAlertMetricJVMHeapUsage, hostAlertMetricJVMThreadCount:
		return maxFloat64(0, threshold-5)
	case hostAlertMetricJVMGCTimeRate:
		return maxFloat64(0, threshold*0.8)
	case hostAlertMetricDiskIOPressure:
		return maxFloat64(0, threshold-10)
	default:
		return maxFloat64(0, threshold-10)
	}
}

func isHostAlertWatchMetric(metric string) bool {
	switch strings.TrimSpace(metric) {
	case hostAlertMetricProcessMissing, hostAlertMetricProcessCPUUsage, hostAlertMetricProcessMemoryUsage, hostAlertMetricProcessRestarted, hostAlertMetricPortListen, hostAlertMetricHTTPHealth, hostAlertMetricJVMHeapUsage, hostAlertMetricJVMThreadCount:
		return true
	default:
		return false
	}
}

func shouldSuppressHostAlertNotification(rule *model.HostAlertRule, incident *model.AlertIncident, action hostAlertAction, now time.Time) bool {
	if rule == nil || incident == nil || action == hostAlertActionNone || action == hostAlertActionRecover {
		return false
	}
	if isHostAlertRuleInMaintenance(rule, now) {
		return true
	}
	if incident.AcknowledgedAt != nil && incident.Status == model.AlertIncidentStatusFiring {
		return true
	}
	return incident.SuppressedUntil != nil && now.Before(*incident.SuppressedUntil)
}

func applyHostAlertSuppressionWindow(rule *model.HostAlertRule, incident *model.AlertIncident, now time.Time) {
	if rule == nil || incident == nil || rule.SuppressForMinutes <= 0 {
		return
	}
	until := now.Add(time.Duration(rule.SuppressForMinutes) * time.Minute)
	if incident.SuppressedUntil == nil || until.After(*incident.SuppressedUntil) {
		incident.SuppressedUntil = &until
	}
}

func isHostAlertRuleInMaintenance(rule *model.HostAlertRule, now time.Time) bool {
	if rule == nil || len(rule.MaintenanceWindows) == 0 || now.IsZero() {
		return false
	}
	for _, window := range rule.MaintenanceWindows {
		if !window.Enabled {
			continue
		}
		if maintenanceWindowActive(window, now) {
			return true
		}
	}
	return false
}

func maintenanceWindowActive(window model.HostAlertMaintenanceWindow, now time.Time) bool {
	start, ok := parseHostAlertClockMinute(window.Start)
	if !ok {
		return false
	}
	end, ok := parseHostAlertClockMinute(window.End)
	if !ok || start == end {
		return false
	}
	current := now.Hour()*60 + now.Minute()
	weekday := int(now.Weekday())
	if start < end {
		return hostAlertWeekdayAllowed(window.Weekdays, weekday) && current >= start && current < end
	}
	if current >= start {
		return hostAlertWeekdayAllowed(window.Weekdays, weekday)
	}
	previousWeekday := (weekday + 6) % 7
	return current < end && hostAlertWeekdayAllowed(window.Weekdays, previousWeekday)
}

func parseHostAlertClockMinute(value string) (int, bool) {
	parts := strings.Split(strings.TrimSpace(value), ":")
	if len(parts) != 2 {
		return 0, false
	}
	hour, err := strconv.Atoi(parts[0])
	if err != nil || hour < 0 || hour > 23 {
		return 0, false
	}
	minute, err := strconv.Atoi(parts[1])
	if err != nil || minute < 0 || minute > 59 {
		return 0, false
	}
	return hour*60 + minute, true
}

func hostAlertWeekdayAllowed(weekdays []int, weekday int) bool {
	if len(weekdays) == 0 {
		return true
	}
	for _, item := range weekdays {
		if item == weekday {
			return true
		}
	}
	return false
}

func shouldRepeatHostAlertIncident(incident *model.AlertIncident, cfg hostAlertRuleConfig, now time.Time) bool {
	if incident == nil || incident.Status != model.AlertIncidentStatusFiring {
		return false
	}
	if cfg.RepeatInterval <= 0 {
		cfg.RepeatInterval = time.Duration(hostAlertDefaultRepeatInterval) * time.Second
	}
	if incident.LastNotifiedAt == nil || incident.LastNotifiedAt.IsZero() {
		return true
	}
	return now.Sub(*incident.LastNotifiedAt) >= cfg.RepeatInterval
}

func isTriggerWindowSatisfied(samples []bool, cfg hostAlertRuleConfig) bool {
	total := cfg.TriggerTotal
	if total <= 0 {
		total = 1
	}
	count := cfg.TriggerCount
	if count <= 0 {
		count = 1
	}
	if len(samples) < total {
		return false
	}
	return countTrueSamples(samples) >= count
}

func isRecoverWindowSatisfied(samples []bool, cfg hostAlertRuleConfig) bool {
	count := cfg.RecoverCount
	if count <= 0 {
		count = 1
	}
	return len(samples) >= count
}

func appendBoolSample(samples []bool, value bool, limit int) []bool {
	if limit <= 0 {
		limit = 1
	}
	samples = append(samples, value)
	if len(samples) > limit {
		samples = samples[len(samples)-limit:]
	}
	return samples
}

func countTrueSamples(samples []bool) int {
	count := 0
	for _, sample := range samples {
		if sample {
			count++
		}
	}
	return count
}

func decodeHostAlertIncidentAnnotations(raw string) hostAlertIncidentAnnotations {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return hostAlertIncidentAnnotations{}
	}
	var annotations hostAlertIncidentAnnotations
	if err := json.Unmarshal([]byte(raw), &annotations); err != nil {
		return hostAlertIncidentAnnotations{}
	}
	return annotations
}

func encodeHostAlertIncidentAnnotations(annotations hostAlertIncidentAnnotations) string {
	data, err := json.Marshal(annotations)
	if err != nil || len(data) == 0 {
		return "{}"
	}
	return string(data)
}

func firstNonEmptyHostValue(values ...string) string {
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			return value
		}
	}
	return ""
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			return value
		}
	}
	return ""
}

func maxFloat64(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func decodeHostAlertRuleRuntimeFields(rule *model.HostAlertRule) {
	if rule == nil {
		return
	}
	decodeHostAlertRuleHostIDs(rule)
	decodeHostAlertRuleChannelIDs(rule)
	if raw := strings.TrimSpace(rule.WatchConfigJSON); raw != "" && raw != "null" {
		var watch model.HostAlertWatchConfig
		if err := json.Unmarshal([]byte(raw), &watch); err == nil {
			rule.WatchConfig = &watch
		}
	}
	if raw := strings.TrimSpace(rule.MaintenanceWindowsJSON); raw != "" && raw != "null" {
		var windows []model.HostAlertMaintenanceWindow
		if err := json.Unmarshal([]byte(raw), &windows); err == nil {
			rule.MaintenanceWindows = windows
		}
	}
}

func encodeHostAlertRuleRuntimeFields(rule *model.HostAlertRule) {
	if rule == nil {
		return
	}
	normalizeHostAlertRuleHostScope(rule)
	rule.HostIDsJSON = encodeHostAlertRuleHostIDs(rule.HostIDs)
	rule.ChannelIDs = sanitizeChannelIDs(rule.ChannelIDs)
	rule.ChannelIDsJSON = encodeHostAlertRuleChannelIDs(rule.ChannelIDs)
	rule.WatchConfigJSON = encodeHostAlertRuleWatchConfig(rule.WatchConfig)
	rule.MaintenanceWindowsJSON = encodeHostAlertMaintenanceWindows(rule.MaintenanceWindows)
}

func encodeHostAlertRuleWatchConfig(watch *model.HostAlertWatchConfig) string {
	if watch == nil {
		return "null"
	}
	data, err := json.Marshal(watch)
	if err != nil || len(data) == 0 {
		return "null"
	}
	return string(data)
}

func encodeHostAlertMaintenanceWindows(windows []model.HostAlertMaintenanceWindow) string {
	if len(windows) == 0 {
		return "[]"
	}
	data, err := json.Marshal(windows)
	if err != nil || len(data) == 0 {
		return "[]"
	}
	return string(data)
}

func decodeHostAlertRuleHostIDs(rule *model.HostAlertRule) {
	if rule == nil {
		return
	}
	raw := strings.TrimSpace(rule.HostIDsJSON)
	if raw != "" && raw != "null" {
		var hostIDs []uint
		if err := json.Unmarshal([]byte(raw), &hostIDs); err == nil {
			rule.HostIDs = sanitizeHostIDs(hostIDs)
		}
	}
	normalizeHostAlertRuleHostScope(rule)
}

func encodeHostAlertRuleHostIDs(hostIDs []uint) string {
	hostIDs = sanitizeHostIDs(hostIDs)
	if len(hostIDs) == 0 {
		return "[]"
	}
	data, err := json.Marshal(hostIDs)
	if err != nil {
		return "[]"
	}
	return string(data)
}

func normalizeHostAlertRuleHostScope(rule *model.HostAlertRule) {
	if rule == nil {
		return
	}
	hostIDs := sanitizeHostIDs(rule.HostIDs)
	if len(hostIDs) == 0 && rule.HostID != nil && *rule.HostID > 0 {
		hostIDs = []uint{*rule.HostID}
	}
	rule.HostIDs = hostIDs
	if len(hostIDs) == 0 {
		rule.HostID = nil
		return
	}
	hostID := hostIDs[0]
	rule.HostID = &hostID
}

// HostAlertRuleWithinScope checks the effective target scope used by the rule
// evaluator. A nil scope represents an administrator; an empty one grants no hosts.
func HostAlertRuleWithinScope(rule *model.HostAlertRule, allowedHostIDs []uint) bool {
	if allowedHostIDs == nil {
		return true
	}
	targets := effectiveHostAlertRuleHostIDs(rule)
	if len(targets) == 0 {
		return false
	}
	for _, hostID := range targets {
		if !containsUintID(allowedHostIDs, hostID) {
			return false
		}
	}
	return true
}

func effectiveHostAlertRuleHostIDs(rule *model.HostAlertRule) []uint {
	if rule == nil {
		return []uint{}
	}
	hostIDs := sanitizeHostIDs(rule.HostIDs)
	if len(hostIDs) > 0 {
		return hostIDs
	}
	if rule.HostID != nil && *rule.HostID > 0 {
		return []uint{*rule.HostID}
	}
	return []uint{}
}

func decodeHostAlertRuleChannelIDs(rule *model.HostAlertRule) {
	if rule == nil {
		return
	}
	rule.ChannelIDs = sanitizeChannelIDs(rule.ChannelIDs)
	raw := strings.TrimSpace(rule.ChannelIDsJSON)
	if raw == "" {
		return
	}
	var channelIDs []uint
	if err := json.Unmarshal([]byte(raw), &channelIDs); err != nil {
		rule.ChannelIDs = []uint{}
		return
	}
	rule.ChannelIDs = sanitizeChannelIDs(channelIDs)
}

func encodeHostAlertRuleChannelIDs(channelIDs []uint) string {
	channelIDs = sanitizeChannelIDs(channelIDs)
	if len(channelIDs) == 0 {
		return "[]"
	}
	data, err := json.Marshal(channelIDs)
	if err != nil {
		return "[]"
	}
	return string(data)
}

func sanitizeChannelIDs(channelIDs []uint) []uint {
	return sanitizeUintIDs(channelIDs)
}

func sanitizeHostIDs(hostIDs []uint) []uint {
	return sanitizeUintIDs(hostIDs)
}

func containsUintID(ids []uint, target uint) bool {
	for _, id := range ids {
		if id == target {
			return true
		}
	}
	return false
}

func sanitizeUintIDs(ids []uint) []uint {
	if len(ids) == 0 {
		return []uint{}
	}
	seen := make(map[uint]struct{}, len(ids))
	result := make([]uint, 0, len(ids))
	for _, id := range ids {
		if id == 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		result = append(result, id)
	}
	return result
}
