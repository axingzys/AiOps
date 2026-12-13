package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"gorm.io/gorm"
)

// Inspection reads a consistent engine snapshot. It must never advance trigger
// or recovery counters, re-evaluate a single sample, or dispatch notifications.
func (s *HostAlertService) EvaluateInspectionRule(ctx context.Context, host *assetbiz.Host, snapshot assetbiz.HostInspectionMonitorRule, maxAge time.Duration) (assetbiz.HostInspectionCheckResult, error) {
	result := assetbiz.HostInspectionCheckResult{Source: "alertEngine", Status: assetbiz.HostInspectionCheckSkipped, CurrentValue: "—", Reason: "尚无有效告警评估结果"}
	if host == nil {
		return result, fmt.Errorf("巡检主机不存在")
	}
	result.MonitorObject = firstNonEmptyHostValue(host.PrimaryPrivateIP, host.IP, host.Name) + " · " + snapshot.Target
	var frozen model.HostAlertRule
	if err := json.Unmarshal(snapshot.Config, &frozen); err != nil {
		return result, fmt.Errorf("监控规则快照无效: %w", err)
	}
	if frozen.ID == 0 || frozen.ID != snapshot.ID {
		return result, fmt.Errorf("监控规则快照标识不一致")
	}
	if !hostAlertRuleAppliesToHost(&frozen, host.ID) {
		result.Status, result.Reason = assetbiz.HostInspectionCheckNotApplicable, "当前主机不在此监控规则范围内"
		return result, nil
	}
	if !frozen.Enabled {
		result.Reason = "所选主机监控规则已停用"
		return result, nil
	}
	applyHostAlertRuleResponseDefaults(&frozen)
	if maxAge <= 0 {
		maxAge = 180 * time.Second
	}
	now := time.Now()
	fresh := func(at *time.Time) bool {
		return at != nil && !at.After(now.Add(5*time.Second)) && now.Sub(*at) <= maxAge
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current model.HostAlertRule
		if err := tx.First(&current, frozen.ID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				result.Reason = "监控规则已删除"
				return nil
			}
			return err
		}
		decodeHostAlertRuleRuntimeFields(&current)
		applyHostAlertRuleResponseDefaults(&current)
		if !current.Enabled {
			result.Reason = "监控规则已停用"
			return nil
		}
		if !hostAlertRuleAppliesToHost(&current, host.ID) {
			result.Status, result.Reason = assetbiz.HostInspectionCheckNotApplicable, "主机已移出规则范围"
			return nil
		}
		if current.Revision != snapshot.Revision || hostAlertEvaluationIdentity(&current) != hostAlertEvaluationIdentity(&frozen) {
			result.Reason = "规则在任务创建后已调整"
			return nil
		}
		var span model.HostAlertMonitorSpan
		if err := tx.Where("active_key = ? AND rule_id = ? AND host_id = ?", fmt.Sprintf("%d:%d", frozen.ID, host.ID), frozen.ID, host.ID).First(&span).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		if !fresh(&span.LastEvaluatedAt) {
			result.Reason = "告警评估结果已过期"
			return nil
		}
		if span.State != "valid" || span.EndedAt != nil {
			result.Reason = "告警评估尚无有效数据"
			if span.Reason != "" {
				result.Reason += "：" + span.Reason
			}
			return nil
		}
		var evaluated assetbiz.HostInspectionMonitorRule
		var evaluatedRule model.HostAlertRule
		if json.Unmarshal([]byte(span.RuleSnapshot), &evaluated) != nil || json.Unmarshal(evaluated.Config, &evaluatedRule) != nil {
			result.Reason = "告警评估未记录规则版本"
			return nil
		}
		applyHostAlertRuleResponseDefaults(&evaluatedRule)
		if evaluated.ID != frozen.ID || evaluated.Revision != snapshot.Revision || !evaluated.Enabled || hostAlertEvaluationIdentity(&evaluatedRule) != hostAlertEvaluationIdentity(&frozen) {
			result.Reason = "规则变更后尚未完成有效评估"
			return nil
		}
		cfg := effectiveHostAlertRuleConfig(&frozen)
		query := tx.Where("rule_id = ? AND host_id = ? AND resource_type = ? AND metric = ?", frozen.ID, host.ID, "host", frozen.Metric)
		if cfg.DimensionKey != "" {
			query = query.Where("dimension_key = ?", cfg.DimensionKey)
		}
		if cfg.DimensionValue != "" {
			query = query.Where("dimension_value = ?", cfg.DimensionValue)
		}
		var incidents []model.AlertIncident
		if err := query.Order("last_evaluated_at DESC, id DESC").Find(&incidents).Error; err != nil {
			return err
		}
		var selected *model.AlertIncident
		unconfirmedFiring := false
		for i := range incidents {
			incident := &incidents[i]
			valid := fresh(incident.LastEvaluatedAt) && !incident.LastEvaluatedAt.Before(span.StartedAt) && !incident.LastEvaluatedAt.After(span.LastEvaluatedAt) && incident.CurrentValue != nil && !math.IsNaN(*incident.CurrentValue) && !math.IsInf(*incident.CurrentValue, 0)
			if incident.Status == model.AlertIncidentStatusFiring {
				if valid {
					selected = incident
					break
				}
				unconfirmedFiring = true
			}
			if valid && incident.LastEvaluatedAt.Equal(span.LastEvaluatedAt) && selected == nil {
				selected = incident
			}
		}
		if selected == nil {
			return nil
		}
		if selected.Status != model.AlertIncidentStatusFiring && unconfirmedFiring {
			result.Reason = "已有告警对象尚未重新评估，不能确认恢复"
			return nil
		}
		annotations := decodeHostAlertIncidentAnnotations(selected.AnnotationsJSON)
		result.CollectedAt = selected.LastEvaluatedAt
		result.CurrentValue = inspectionRuleValue(frozen.Metric, *selected.CurrentValue)
		result.Threshold = inspectionMonitorCondition(&frozen)
		result.Evidence = map[string]any{"evaluationMode": "alert_engine", "ruleId": frozen.ID, "revision": snapshot.Revision, "incidentId": selected.ID, "engineStatus": selected.Status, "metric": frozen.Metric, "datasource": cfg.Datasource, "currentValue": *selected.CurrentValue, "threshold": frozen.Threshold, "recoverThreshold": cfg.RecoverThreshold, "triggerCount": cfg.TriggerCount, "triggerTotal": cfg.TriggerTotal, "sampleCount": len(annotations.TriggerSamples), "hitCount": countTrueSamples(annotations.TriggerSamples), "recoverCount": cfg.RecoverCount, "recoveryHits": selected.ConsecutiveRecoverCount, "dimensionKey": selected.DimensionKey, "dimensionValue": selected.DimensionValue, "windowSeconds": cfg.WindowSeconds, "aggregation": cfg.Aggregation}
		switch selected.Status {
		case model.AlertIncidentStatusFiring:
			result.Status, result.Severity, result.Trustworthy = assetbiz.HostInspectionCheckFailed, frozen.Severity, true
			result.Reason = "告警引擎判定为告警中，尚未满足恢复条件"
		case model.AlertIncidentStatusResolved:
			result.Status, result.Trustworthy = assetbiz.HostInspectionCheckPassed, true
			result.Reason = "告警已按规则恢复，当前未再次满足触发条件"
		case model.AlertIncidentStatusNormal:
			result.Status, result.Trustworthy = assetbiz.HostInspectionCheckPassed, true
			if len(annotations.TriggerSamples) < cfg.TriggerTotal {
				result.Reason = fmt.Sprintf("当前评估正常，已评估 %d/%d 次，命中 %d 次", len(annotations.TriggerSamples), cfg.TriggerTotal, countTrueSamples(annotations.TriggerSamples))
			} else {
				result.Reason = fmt.Sprintf("最近 %d 次评估命中 %d 次，未满足 %d 次触发条件", len(annotations.TriggerSamples), countTrueSamples(annotations.TriggerSamples), cfg.TriggerCount)
			}
		default:
			result.Reason = "告警状态尚未确认"
		}
		if selected.DimensionKey != "watch_id" {
			result.MonitorObject += hostAlertDimensionText(selected.DimensionKey, selected.DimensionValue)
		}
		return nil
	})
	return result, err
}
