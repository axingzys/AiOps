package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
)

var _ assetbiz.HostInspectionMonitorProvider = (*HostAlertService)(nil)

func (s *HostAlertService) ListInspectionRules(ctx context.Context) ([]assetbiz.HostInspectionMonitorRule, error) {
	rules, err := s.ListRules(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]assetbiz.HostInspectionMonitorRule, 0, len(rules))
	for _, rule := range rules {
		result = append(result, inspectionMonitorRule(&rule))
	}
	return result, nil
}

func inspectionMonitorRule(rule *model.HostAlertRule) assetbiz.HostInspectionMonitorRule {
	// Freeze only settings used to read and evaluate samples.
	config := model.HostAlertRule{ID: rule.ID, Name: rule.Name, HostID: rule.HostID, HostIDs: rule.HostIDs, Metric: rule.Metric, Threshold: rule.Threshold,
		WindowSeconds: rule.WindowSeconds, Aggregation: rule.Aggregation, TriggerCount: rule.TriggerCount, TriggerTotal: rule.TriggerTotal,
		RecoverThreshold: rule.RecoverThreshold, RecoverCount: rule.RecoverCount, Datasource: rule.Datasource, DimensionKey: rule.DimensionKey,
		DimensionValue: rule.DimensionValue, NoDataPolicy: rule.NoDataPolicy, Severity: rule.Severity, Enabled: rule.Enabled, WatchConfig: rule.WatchConfig}
	raw, err := json.Marshal(config)
	if err != nil {
		return assetbiz.HostInspectionMonitorRule{}
	}
	op := ">="
	if hostAlertMetricIsLowerBad(rule.Metric) {
		op = "<"
	}
	if rule.Metric == hostAlertMetricAgentOffline || rule.Metric == hostAlertMetricAgentReportStale || rule.Metric == hostAlertMetricAgentMetricsStale {
		op = ">"
	}
	return assetbiz.HostInspectionMonitorRule{ID: rule.ID, Source: "host", Name: rule.Name, Metric: rule.Metric,
		Target: inspectionRuleTarget(rule), Threshold: "告警 " + op + " " + inspectionRuleValue(rule.Metric, rule.Threshold),
		Severity: rule.Severity, Datasource: rule.Datasource, Enabled: rule.Enabled, EnabledAt: rule.EnabledAt, Revision: rule.Revision, HostIDs: effectiveHostAlertRuleHostIDs(rule), Config: raw, Condition: inspectionMonitorCondition(rule)}
}

func inspectionRuleTarget(rule *model.HostAlertRule) string {
	if watch := normalizedHostAlertWatchConfig(rule); watch != nil {
		switch watch.Type {
		case "process":
			target := "进程 " + firstNonEmptyString(watch.NameRegex, watch.CmdlineRegex, watch.WatchID)
			if watch.NameRegex != "" && watch.CmdlineRegex != "" {
				target += " · 命令 " + watch.CmdlineRegex
			}
			return target
		case "port":
			return fmt.Sprintf("%s %s:%d", strings.ToUpper(watch.Protocol), firstNonEmptyString(watch.Address, "*"), watch.Port)
		default:
			return fmt.Sprintf("%s://%s:%d%s", watch.Scheme, firstNonEmptyString(watch.Address, "主机地址"), watch.Port, watch.Path)
		}
	}
	return hostAlertMetricText(rule.Metric) + hostAlertDimensionText(rule.DimensionKey, rule.DimensionValue)
}

func inspectionMonitorCondition(rule *model.HostAlertRule) string {
	cfg := effectiveHostAlertRuleConfig(rule)
	op, recovery := "≥", "≤"
	if hostAlertMetricIsLowerBad(rule.Metric) {
		op, recovery = "<", "≥"
	}
	if rule.Metric == hostAlertMetricAgentOffline || rule.Metric == hostAlertMetricAgentReportStale || rule.Metric == hostAlertMetricAgentMetricsStale {
		op = ">"
	}
	trigger := fmt.Sprintf("连续 %d 次", cfg.TriggerCount)
	if cfg.TriggerCount != cfg.TriggerTotal {
		trigger = fmt.Sprintf("%d 次中命中 %d 次", cfg.TriggerTotal, cfg.TriggerCount)
	}
	condition := fmt.Sprintf("%s %s，%s；恢复 %s %s，连续 %d 次", op, inspectionRuleValue(rule.Metric, rule.Threshold), trigger, recovery, inspectionRuleValue(rule.Metric, cfg.RecoverThreshold), cfg.RecoverCount)
	if strings.EqualFold(cfg.Datasource, "prometheus") && cfg.WindowSeconds > 0 {
		condition += fmt.Sprintf("；统计窗口 %d 秒", cfg.WindowSeconds)
	}
	return condition
}

func inspectionRuleValue(metric string, value float64) string {
	unit := ""
	switch metric {
	case hostAlertMetricProcessMissing, hostAlertMetricJVMThreadCount:
		unit = " 个"
	case hostAlertMetricAgentOffline, hostAlertMetricAgentReportStale, hostAlertMetricAgentMetricsStale, hostAlertMetricDiskIOAwait:
		unit = " 秒"
	case hostAlertMetricProcessCPUUsage:
		unit = "%（单核累计）"
	case hostAlertMetricCPUUsage, hostAlertMetricMemoryUsage, hostAlertMetricMemoryAvailable, hostAlertMetricDiskUsage, hostAlertMetricInodeUsage, hostAlertMetricCPUIOWait, hostAlertMetricDiskIOPressure, hostAlertMetricProcessMemoryUsage, hostAlertMetricJVMHeapUsage:
		unit = "%"
	case hostAlertMetricDiskTemperature:
		unit = " °C"
	}
	return formatHostAlertTemplateFloat(value) + unit
}
