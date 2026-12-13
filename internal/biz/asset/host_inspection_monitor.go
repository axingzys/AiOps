package asset

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/internal/biz/inspection"
)

// HostInspectionMonitorRule is frozen with the template when a run is queued.
// Config contains only evaluation settings, never notification recipients.
type HostInspectionMonitorRule = inspection.RuleSnapshot

// Evaluations read samples without advancing alert incidents or sending alerts.
type HostInspectionMonitorProvider interface {
	ListInspectionRules(context.Context) ([]HostInspectionMonitorRule, error)
	EvaluateInspectionRule(context.Context, *Host, HostInspectionMonitorRule, time.Duration) (HostInspectionCheckResult, error)
}

func (uc *HostInspectionUseCase) SetMonitorProvider(provider HostInspectionMonitorProvider) {
	uc.monitorProvider = provider
}

func normalizeInspectionMonitorIDs(ids []uint) ([]uint, error) {
	if len(ids) > 100 {
		return nil, fmt.Errorf("每个模板最多选择100条主机监控规则")
	}
	result := []uint{}
	seen := map[uint]bool{}
	for _, id := range ids {
		if id == 0 {
			return nil, fmt.Errorf("主机监控规则ID无效")
		}
		if !seen[id] {
			result = append(result, id)
			seen[id] = true
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i] < result[j] })
	return result, nil
}

func (uc *HostInspectionUseCase) resolveInspectionMonitorRules(ctx context.Context, ids []uint) ([]HostInspectionMonitorRule, error) {
	if uc.monitorProvider == nil {
		return nil, fmt.Errorf("主机监控规则服务未配置")
	}
	rules, err := uc.monitorProvider.ListInspectionRules(ctx)
	if err != nil {
		return nil, err
	}
	byID := map[uint]HostInspectionMonitorRule{}
	for _, rule := range rules {
		byID[rule.ID] = rule
	}
	result := make([]HostInspectionMonitorRule, 0, len(ids))
	for _, id := range ids {
		rule, ok := byID[id]
		if !ok {
			return nil, fmt.Errorf("主机监控规则 %d 已不存在，请调整巡检模板", id)
		}
		result = append(result, rule)
	}
	return result, nil
}

// nil means unrestricted; an empty non-nil scope grants access to no rules.
func (uc *HostInspectionUseCase) ListInspectionMonitorRules(ctx context.Context, accessible []uint) ([]HostInspectionMonitorRule, error) {
	if uc.monitorProvider == nil {
		return []HostInspectionMonitorRule{}, nil
	}
	rules, err := uc.monitorProvider.ListInspectionRules(ctx)
	if err != nil {
		return nil, err
	}
	allowed := map[uint]bool{}
	for _, id := range accessible {
		allowed[id] = true
	}
	result := []HostInspectionMonitorRule{}
	for _, rule := range rules {
		if accessible != nil {
			if len(accessible) == 0 {
				continue
			}
			if len(rule.HostIDs) > 0 {
				scoped := []uint{}
				for _, id := range rule.HostIDs {
					if allowed[id] {
						scoped = append(scoped, id)
					}
				}
				if len(scoped) == 0 {
					continue
				}
				rule.HostIDs = scoped
			}
		}
		rule.Config = nil
		result = append(result, rule)
	}
	return result, nil
}

func (uc *HostInspectionUseCase) appendInspectionMonitorChecks(ctx context.Context, snapshot HostInspectionTemplateSnapshot, host *Host, checks []HostInspectionCheckResult, findings []*HostInspectionFinding) ([]HostInspectionCheckResult, []*HostInspectionFinding) {
	e := &inspectionRuleEvaluation{hostID: host.ID, checks: checks, findings: findings}
	for _, rule := range snapshot.MonitorRules {
		c := HostInspectionCheckResult{Category: "monitor", CheckKey: fmt.Sprintf("monitor_rule_%d", rule.ID), ResourceKey: fmt.Sprintf("monitor:%d:host:%d", rule.ID, host.ID), Title: rule.Name, MonitorRuleID: rule.ID, MonitorObject: rule.Target, Threshold: rule.Threshold, Source: rule.Datasource, Status: HostInspectionCheckSkipped, Reason: "主机监控规则服务不可用"}
		if uc.monitorProvider != nil {
			result, err := uc.monitorProvider.EvaluateInspectionRule(ctx, host, rule, time.Duration(snapshot.Thresholds.AgentInventoryStaleSeconds*float64(time.Second)))
			if result.Source != "" {
				c.Source = result.Source
			}
			if err != nil {
				c.Reason = "读取监控数据失败：" + sanitizeInspectionText(err.Error())
			} else {
				c.Status, c.Severity, c.Trustworthy, c.Reason = result.Status, result.Severity, result.Trustworthy, result.Reason
				c.CurrentValue, c.CollectedAt, c.Evidence = result.CurrentValue, result.CollectedAt, result.Evidence
				if result.MonitorObject != "" {
					c.MonitorObject = result.MonitorObject
				}
				if result.Threshold != "" {
					c.Threshold = result.Threshold
				}
			}
		}
		e.add(c, "按主机监控规则核对监控对象与采集状态，处理后重新巡检")
	}
	return e.checks, e.findings
}

// Decode typed alerts to normalize both legacy Go field names and camelCase.
func decodeInspectionAlerts(raw string) []HostInspectionAlert {
	alerts := []HostInspectionAlert{}
	_ = json.Unmarshal([]byte(raw), &alerts)
	return alerts
}

func inspectionSnapshotForHost(snapshot HostInspectionTemplateSnapshot, hostID uint) HostInspectionTemplateSnapshot {
	rules := []HostInspectionMonitorRule{}
	ids := []uint{}
	for _, rule := range snapshot.MonitorRules {
		applies := len(rule.HostIDs) == 0
		for _, id := range rule.HostIDs {
			if id == hostID {
				applies = true
				break
			}
		}
		if applies {
			rules = append(rules, rule)
			ids = append(ids, rule.ID)
		}
	}
	snapshot.MonitorRules, snapshot.MonitorRuleIDs = rules, ids
	return snapshot
}

// A configured host monitor owns its metric's threshold. Do not also evaluate
// a generic built-in threshold for the same scope.
func deduplicateInspectionChecks(snapshot HostInspectionTemplateSnapshot, checks []HostInspectionCheckResult, findings []*HostInspectionFinding) ([]HostInspectionCheckResult, []*HostInspectionFinding) {
	overrides := map[string]bool{}
	mounts := map[string]bool{}
	for _, rule := range snapshot.MonitorRules {
		if !rule.Enabled {
			continue
		}
		var cfg struct {
			DimensionKey   string `json:"dimensionKey"`
			DimensionValue string `json:"dimensionValue"`
		}
		_ = json.Unmarshal(rule.Config, &cfg)
		if cfg.DimensionValue == "" {
			overrides[rule.Metric] = true
		} else if rule.Metric == "disk_usage" && cfg.DimensionKey == "mountpoint" {
			mounts[cfg.DimensionValue] = true
		}
	}
	result := []HostInspectionCheckResult{}
	removed := map[string]bool{}
	for _, c := range checks {
		managed := overrides[c.CheckKey]
		if c.CheckKey == "mount_usage" {
			managed = overrides["disk_usage"] || mounts[strings.TrimPrefix(c.ResourceKey, "mount:")]
		}
		if c.Category == "alert" {
			removed[c.CheckKey+":"+c.ResourceKey] = true
			continue
		}
		if managed {
			removed[c.CheckKey+":"+c.ResourceKey] = true
			c.ObservationOnly, c.Severity = true, ""
			c.Threshold = "按主机告警规则"
			if c.Status != HostInspectionCheckSkipped {
				c.Status = HostInspectionCheckNotApplicable
				c.Reason = "保留本次资源采样，检查结论由对应主机告警规则判定"
			}
		}
		if c.MonitorObject == "" {
			c.MonitorObject = inspectionBuiltinObject(c)
		}
		c.Threshold = strings.NewReplacer("warning ", "关注 ≥ ", "high ", "异常 ≥ ", "MEM ", "内存 ").Replace(c.Threshold)
		result = append(result, c)
	}
	kept := []*HostInspectionFinding{}
	for _, finding := range findings {
		if !removed[finding.CheckKey+":"+finding.ResourceKey] {
			kept = append(kept, finding)
		}
	}
	return result, kept
}
func inspectionBuiltinObject(c HostInspectionCheckResult) string {
	for _, prefix := range []string{"mount:", "process:", "port:"} {
		if strings.HasPrefix(c.ResourceKey, prefix) {
			return strings.TrimPrefix(c.ResourceKey, prefix)
		}
	}
	if c.ResourceKey == "disk:all" || c.ResourceKey == "filesystem:all" {
		return "全部文件系统"
	}
	if c.Category == "agent" {
		return "Agent"
	}
	return "主机"
}

// Match the monitored process selectors before applying generic resource checks.
func inspectionProcessOverrides(snapshot HostInspectionTemplateSnapshot, name, command string) (bool, bool) {
	cpu, memory := false, false
	for _, rule := range snapshot.MonitorRules {
		if !rule.Enabled {
			continue
		}
		if rule.Metric != "process_cpu_usage" && rule.Metric != "process_memory_usage" {
			continue
		}
		var config struct {
			WatchConfig *struct {
				NameRegex    string `json:"nameRegex"`
				CmdlineRegex string `json:"cmdlineRegex"`
			} `json:"watchConfig"`
		}
		if json.Unmarshal(rule.Config, &config) != nil || config.WatchConfig == nil {
			continue
		}
		watch := config.WatchConfig
		if watch.NameRegex == "" && watch.CmdlineRegex == "" {
			continue
		}
		if watch.NameRegex != "" {
			if match, err := regexp.MatchString(watch.NameRegex, name); err != nil || !match {
				continue
			}
		}
		if watch.CmdlineRegex != "" {
			if match, err := regexp.MatchString(watch.CmdlineRegex, command); err != nil || !match {
				continue
			}
		}
		if rule.Metric == "process_cpu_usage" {
			cpu = true
		} else {
			memory = true
		}
	}
	return cpu, memory
}
