package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func alertEpisodeKey(incident *model.AlertIncident) string {
	if incident.StartsAt == nil {
		return fmt.Sprintf("%d:legacy", incident.ID)
	}
	return fmt.Sprintf("%d:%d", incident.ID, incident.StartsAt.UnixMilli())
}

// syncAlertOccurrence runs in the same transaction as the incident transition.
// An episode's name, target, thresholds and trigger value are never overwritten.
func syncAlertOccurrence(tx *gorm.DB, incident *model.AlertIncident, rule *model.HostAlertRule, triggered bool) error {
	if incident.Status == model.AlertIncidentStatusNormal || (incident.StartsAt == nil && incident.Status != model.AlertIncidentStatusFiring) {
		return nil
	}
	var row model.AlertOccurrence
	err := tx.Where("episode_key = ?", alertEpisodeKey(incident)).First(&row).Error
	if err != nil && err != gorm.ErrRecordNotFound {
		return err
	}
	if err == gorm.ErrRecordNotFound {
		target, name := hostAlertMetricText(incident.Metric), hostAlertMetricText(incident.Metric)
		if rule != nil && rule.ID != 0 {
			decodeHostAlertRuleRuntimeFields(rule)
			target, name = inspectionRuleTarget(rule), rule.Name
		}
		if incident.DimensionValue != "" && incident.DimensionKey != "watch_id" && !strings.Contains(target, incident.DimensionValue) {
			target += " " + incident.DimensionValue
		}
		row = model.AlertOccurrence{EpisodeKey: alertEpisodeKey(incident), IncidentID: incident.ID, RuleID: incident.RuleID, HostID: incident.HostID, HostName: incident.ResourceName, HostIP: incident.ResourceTarget, RuleName: name, MonitorObject: target, Metric: incident.Metric, Severity: incident.Severity, StartsAt: incident.StartsAt, HistorySource: "legacy"}
		if triggered {
			row.HistorySource = "recorded"
			if incident.CurrentValue != nil {
				row.TriggerValue = inspectionRuleValue(incident.Metric, *incident.CurrentValue)
			}
		}
		op, recoveryOp := ">=", "<="
		if incident.Metric == hostAlertMetricAgentOffline || incident.Metric == hostAlertMetricAgentReportStale || incident.Metric == hostAlertMetricAgentMetricsStale {
			op = ">"
		}
		if hostAlertMetricIsLowerBad(incident.Metric) {
			op, recoveryOp = "<", ">="
		}
		if incident.ThresholdValue != nil {
			row.Threshold = op + " " + inspectionRuleValue(incident.Metric, *incident.ThresholdValue)
		}
		if incident.RecoverThresholdValue != nil {
			row.RecoveryThreshold = recoveryOp + " " + inspectionRuleValue(incident.Metric, *incident.RecoverThresholdValue)
		}
	}
	// Old terminal incidents did not distinguish recovery from administrative
	// closure. Preserve their end boundary without asserting a recovery.
	importedTerminal := row.ID == 0 && !triggered && incident.Status == model.AlertIncidentStatusResolved
	if row.ID != 0 && row.HistorySource == "legacy" && (row.Status == "unknown" || row.Status == "closed") && incident.Status == model.AlertIncidentStatusResolved {
		return nil
	}
	previousStatus := row.Status
	row.Status, row.LastEvaluatedAt = incident.Status, incident.LastEvaluatedAt
	row.EndsAt = incident.EndsAt
	if incident.CurrentValue != nil {
		row.CurrentValue = inspectionRuleValue(incident.Metric, *incident.CurrentValue)
	}
	if incident.Status == model.AlertIncidentStatusResolved {
		row.RecoveredAt = incident.ResolvedAt
		// Legacy rows only contain the latest sample, not necessarily the recovery sample.
		if previousStatus == model.AlertIncidentStatusFiring && row.RecoveryValue == "" {
			row.RecoveryValue = row.CurrentValue
		}
	}
	if incident.Status == "closed" {
		row.ClosedAt = incident.EndsAt
		row.CloseReason = incident.Summary
	}
	if importedTerminal {
		row.Status = "unknown"
		row.RecoveredAt = nil
	}
	return tx.Save(&row).Error
}

// Backfill only the last cycle whose original timestamps still exist. Earlier
// cycles and original trigger values cannot be reconstructed from incidents.
func BackfillHostAlertOccurrences(ctx context.Context, db *gorm.DB) error {
	var incidents []model.AlertIncident
	if err := db.WithContext(ctx).Where("resource_type = ? AND (starts_at IS NOT NULL OR status = ?)", "host", model.AlertIncidentStatusFiring).FindInBatches(&incidents, 200, func(tx *gorm.DB, _ int) error {
		for _, item := range incidents {
			if err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
				var incident model.AlertIncident
				if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&incident, item.ID).Error; err != nil {
					return err
				}
				var count int64
				if err := tx.Model(&model.AlertOccurrence{}).Where("episode_key = ?", alertEpisodeKey(&incident)).Count(&count).Error; err != nil {
					return err
				}
				if count > 0 {
					return nil
				}
				var rule model.HostAlertRule
				err := tx.First(&rule, incident.RuleID).Error
				if err != nil && err != gorm.ErrRecordNotFound {
					return err
				}
				if err == gorm.ErrRecordNotFound {
					return syncAlertOccurrence(tx, &incident, nil, false)
				}
				return syncAlertOccurrence(tx, &incident, &rule, false)
			}); err != nil {
				return err
			}
		}
		return nil
	}).Error; err != nil {
		return err
	}
	return ReconcileOrphanHostAlertIncidents(ctx, db)
}

func applyActiveFiringHostAlertFilter(query *gorm.DB) *gorm.DB {
	if query == nil {
		return nil
	}
	return query.Where(
		"rule_id IN (SELECT id FROM host_alert_rules WHERE enabled = ?) AND host_id IN (SELECT id FROM hosts WHERE deleted_at IS NULL)",
		true,
	)
}

// ReconcileOrphanHostAlertIncidents closes legacy or orphaned firing host alerts
// whose rule was disabled/deleted or whose target host was deleted, unassigned,
// or switched off Agent collection, keeping alert_incidents and host_alert_occurrences consistent.
func ReconcileOrphanHostAlertIncidents(ctx context.Context, db *gorm.DB) error {
	if db == nil {
		return nil
	}
	var firingIncidents []model.AlertIncident
	if err := db.WithContext(ctx).
		Where("resource_type = ? AND status = ?", "host", model.AlertIncidentStatusFiring).
		Find(&firingIncidents).Error; err != nil {
		return err
	}

	if len(firingIncidents) > 0 {
		ruleIDs := make([]uint, 0, len(firingIncidents))
		hostIDs := make([]uint, 0, len(firingIncidents))
		seenRule := make(map[uint]struct{}, len(firingIncidents))
		seenHost := make(map[uint]struct{}, len(firingIncidents))
		for i := range firingIncidents {
			rid := firingIncidents[i].RuleID
			if rid != 0 {
				if _, ok := seenRule[rid]; !ok {
					seenRule[rid] = struct{}{}
					ruleIDs = append(ruleIDs, rid)
				}
			}
			hid := firingIncidents[i].HostID
			if hid != 0 {
				if _, ok := seenHost[hid]; !ok {
					seenHost[hid] = struct{}{}
					hostIDs = append(hostIDs, hid)
				}
			}
		}

		ruleByID := make(map[uint]*model.HostAlertRule, len(ruleIDs))
		if len(ruleIDs) > 0 {
			var rules []model.HostAlertRule
			if err := db.WithContext(ctx).Where("id IN ?", ruleIDs).Find(&rules).Error; err != nil {
				return err
			}
			for i := range rules {
				decodeHostAlertRuleRuntimeFields(&rules[i])
				ruleByID[rules[i].ID] = &rules[i]
			}
		}

		hostByID := make(map[uint]*assetbiz.Host, len(hostIDs))
		if len(hostIDs) > 0 {
			var hosts []assetbiz.Host
			if err := db.WithContext(ctx).Where("id IN ?", hostIDs).Find(&hosts).Error; err != nil {
				return err
			}
			for i := range hosts {
				hostByID[hosts[i].ID] = &hosts[i]
			}
		}

		for i := range firingIncidents {
			item := firingIncidents[i]
			rule := ruleByID[item.RuleID]
			host := hostByID[item.HostID]

			var reason string
			switch {
			case rule == nil:
				reason = "规则已删除"
			case !rule.Enabled:
				reason = "规则已停用"
			case host == nil:
				reason = "监控目标主机已删除"
			case strings.TrimSpace(host.AgentID) == "" && host.ManagementMode != assetbiz.ManagementModeAgent:
				reason = "主机已停用 Agent 采集"
			case !hostAlertRuleAppliesToHost(rule, host.ID):
				reason = "监控目标已移出规则范围"
			}
			if reason == "" {
				continue
			}

			if err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
				var incident model.AlertIncident
				if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&incident, item.ID).Error; err != nil {
					if err == gorm.ErrRecordNotFound {
						return nil
					}
					return err
				}
				if incident.Status != model.AlertIncidentStatusFiring {
					return nil
				}
				var lockedRule *model.HostAlertRule
				var r model.HostAlertRule
				if err := tx.First(&r, incident.RuleID).Error; err == nil {
					decodeHostAlertRuleRuntimeFields(&r)
					lockedRule = &r
				} else if err != gorm.ErrRecordNotFound {
					return err
				}

				// Re-verify under row lock so a concurrent rule re-enable is respected.
				closeReason := ""
				switch {
				case lockedRule == nil:
					closeReason = "规则已删除"
				case !lockedRule.Enabled:
					closeReason = "规则已停用"
				default:
					var h assetbiz.Host
					if err := tx.First(&h, incident.HostID).Error; err != nil {
						if err == gorm.ErrRecordNotFound {
							closeReason = "监控目标主机已删除"
						} else {
							return err
						}
					} else if strings.TrimSpace(h.AgentID) == "" && h.ManagementMode != assetbiz.ManagementModeAgent {
						closeReason = "主机已停用 Agent 采集"
					} else if !hostAlertRuleAppliesToHost(lockedRule, h.ID) {
						closeReason = "监控目标已移出规则范围"
					}
				}
				if closeReason == "" {
					return nil
				}

				now := time.Now().Truncate(time.Millisecond)
				if err := syncAlertOccurrence(tx, &incident, lockedRule, false); err != nil {
					return err
				}
				incident.Status, incident.EndsAt, incident.ResolvedAt = "closed", &now, nil
				incident.LastStateChangeAt, incident.Summary = &now, closeReason
				incident.ConsecutiveTriggerCount, incident.ConsecutiveRecoverCount = 0, 0
				incident.AnnotationsJSON = "{}"
				if err := tx.Save(&incident).Error; err != nil {
					return err
				}
				return syncAlertOccurrence(tx, &incident, lockedRule, false)
			}); err != nil {
				return err
			}
		}
	}

	// Also reconcile any stale host_alert_occurrences rows stuck at status='firing'
	// whose parent alert_incidents row is already closed/resolved or deleted.
	var firingOccurrences []model.AlertOccurrence
	if err := db.WithContext(ctx).
		Where("status = ?", model.AlertIncidentStatusFiring).
		Find(&firingOccurrences).Error; err != nil {
		return err
	}
	for i := range firingOccurrences {
		occ := firingOccurrences[i]
		var inc model.AlertIncident
		err := db.WithContext(ctx).First(&inc, occ.IncidentID).Error
		if err == nil && inc.Status == model.AlertIncidentStatusFiring {
			continue
		}
		if err != nil && err != gorm.ErrRecordNotFound {
			return err
		}
		now := time.Now().Truncate(time.Millisecond)
		updates := map[string]any{
			"status":       "closed",
			"ends_at":      &now,
			"closed_at":    &now,
			"close_reason": "规则已停用或告警记录已关闭",
		}
		if err == nil {
			switch inc.Status {
			case model.AlertIncidentStatusResolved:
				endAt := inc.ResolvedAt
				if endAt == nil {
					endAt = inc.EndsAt
				}
				if endAt == nil {
					endAt = &now
				}
				updates = map[string]any{
					"status":       model.AlertIncidentStatusResolved,
					"ends_at":      endAt,
					"recovered_at": endAt,
				}
			case "closed":
				endAt := inc.EndsAt
				if endAt == nil {
					endAt = &now
				}
				reason := strings.TrimSpace(inc.Summary)
				if reason == "" {
					reason = "规则已停用"
				}
				updates = map[string]any{
					"status":       "closed",
					"ends_at":      endAt,
					"closed_at":    endAt,
					"close_reason": reason,
				}
			}
		}
		if err := db.WithContext(ctx).Model(&model.AlertOccurrence{}).
			Where("id = ? AND status = ?", occ.ID, model.AlertIncidentStatusFiring).
			Updates(updates).Error; err != nil {
			return err
		}
	}

	return nil
}

func closeHostAlertOccurrences(tx *gorm.DB, ruleID uint, reason string) error {
	var rule model.HostAlertRule
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&rule, ruleID).Error; err != nil {
		return err
	}
	var incidents []model.AlertIncident
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("rule_id = ? AND status = ?", ruleID, model.AlertIncidentStatusFiring).Find(&incidents).Error; err != nil {
		return err
	}
	now := time.Now().Truncate(time.Millisecond)
	for i := range incidents {
		incident := &incidents[i]
		if err := syncAlertOccurrence(tx, incident, &rule, false); err != nil {
			return err
		}
		incident.Status, incident.EndsAt, incident.ResolvedAt = "closed", &now, nil
		incident.LastStateChangeAt, incident.Summary = &now, reason
		incident.ConsecutiveTriggerCount, incident.ConsecutiveRecoverCount = 0, 0
		incident.AnnotationsJSON = "{}"
		if err := tx.Save(incident).Error; err != nil {
			return err
		}
		if err := syncAlertOccurrence(tx, incident, &rule, false); err != nil {
			return err
		}
	}
	return nil
}

func InitializeHostAlertHistory(ctx context.Context, db *gorm.DB) error {
	return db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&model.HostAlertHistoryState{ID: 1, RecordingStartedAt: time.Now()}).Error
}

// A changed evaluation policy starts a new cycle; it cannot retroactively
// supply a recovery threshold for an older occurrence.
func hostAlertEvaluationIdentity(rule *model.HostAlertRule) string {
	raw, _ := json.Marshal(struct {
		Metric           string
		HostIDs          []uint
		Datasource       string
		DimensionKey     string
		DimensionValue   string
		WatchConfig      *model.HostAlertWatchConfig
		Threshold        float64
		RecoverThreshold *float64
		WindowSeconds    int
		Aggregation      string
		TriggerCount     int
		TriggerTotal     int
		RecoverCount     int
		NoDataPolicy     string
	}{rule.Metric, effectiveHostAlertRuleHostIDs(rule), rule.Datasource, rule.DimensionKey, rule.DimensionValue, rule.WatchConfig, rule.Threshold, rule.RecoverThreshold, rule.WindowSeconds, rule.Aggregation, rule.TriggerCount, rule.TriggerTotal, rule.RecoverCount, rule.NoDataPolicy})
	return string(raw)
}
