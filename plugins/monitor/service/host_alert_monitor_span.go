package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Called under the rule lock, in the same transaction as alert evaluation.
func recordHostMonitorSpan(tx *gorm.DB, rule *model.HostAlertRule, hostID uint, valid bool, now time.Time, unavailableReason ...string) error {
	now = now.Truncate(time.Millisecond)
	snapshot := inspectionMonitorRule(rule)
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	hash := sha256.Sum256(raw)
	ruleHash := hex.EncodeToString(hash[:])
	key := fmt.Sprintf("%d:%d", rule.ID, hostID)
	state, reason := "valid", ""
	if !valid {
		state, reason = "no_data", "采样无效"
		if len(unavailableReason) > 0 && unavailableReason[0] != "" {
			reason = unavailableReason[0]
		}
	}
	var previous model.HostAlertMonitorSpan
	err = tx.Where("active_key = ?", key).First(&previous).Error
	if err != nil && err != gorm.ErrRecordNotFound {
		return err
	}
	if err == nil {
		if !now.After(previous.LastEvaluatedAt) {
			return nil
		}
		if previous.RuleHash == ruleHash && previous.State == state && previous.Reason == reason && now.Sub(previous.LastEvaluatedAt) <= assetbiz.InspectionMonitorHeartbeatGrace {
			return tx.Model(&previous).Update("last_evaluated_at", now).Error
		}
		if err := endHostMonitorSpan(tx, &previous, now); err != nil {
			return err
		}
	}
	return tx.Create(&model.HostAlertMonitorSpan{ActiveKey: &key, RuleID: rule.ID, HostID: hostID, RuleHash: ruleHash,
		RuleSnapshot: string(raw), State: state, Reason: reason, StartedAt: now, LastEvaluatedAt: now}).Error
}

func endHostMonitorSpan(tx *gorm.DB, span *model.HostAlertMonitorSpan, at time.Time) error {
	end := at
	if span.State == "valid" || span.State == "no_data" {
		if limit := span.LastEvaluatedAt.Add(assetbiz.InspectionMonitorHeartbeatGrace); limit.Before(end) {
			end = limit
		}
	}
	return tx.Model(span).Updates(map[string]any{"active_key": nil, "ended_at": end}).Error
}

// Rule lifecycle changes are kept even when the rule is subsequently deleted.
func closeHostMonitorSpans(tx *gorm.DB, rule *model.HostAlertRule, state, reason string, changedAt ...time.Time) error {
	var spans []model.HostAlertMonitorSpan
	if err := tx.Where("rule_id = ? AND active_key IS NOT NULL", rule.ID).Find(&spans).Error; err != nil {
		return err
	}
	config := *rule
	decodeHostAlertRuleRuntimeFields(&config)
	raw, err := json.Marshal(inspectionMonitorRule(&config))
	if err != nil {
		return err
	}
	hash := sha256.Sum256(raw)
	// Include new host assignments and rules changed before their first scan.
	query := applyAgentManagedHostScope(tx.Model(&assetbiz.Host{}), "")
	if ids := effectiveHostAlertRuleHostIDs(&config); len(ids) > 0 {
		query = query.Where("id IN ?", ids)
	}
	var hostIDs []uint
	if err := query.Pluck("id", &hostIDs).Error; err != nil {
		return err
	}
	seen := map[uint]bool{}
	for _, span := range spans {
		seen[span.HostID] = true
	}
	for _, hostID := range hostIDs {
		if !seen[hostID] {
			key := fmt.Sprintf("%d:%d", rule.ID, hostID)
			spans = append(spans, model.HostAlertMonitorSpan{ActiveKey: &key, RuleID: rule.ID, HostID: hostID})
		}
	}
	now := time.Now().Truncate(time.Millisecond)
	if len(changedAt) > 0 {
		now = changedAt[0].Truncate(time.Millisecond)
	}
	for _, span := range spans {
		key := span.ActiveKey
		if span.ID != 0 {
			if err := endHostMonitorSpan(tx, &span, now); err != nil {
				return err
			}
		}
		span.ActiveKey = key
		span.ID, span.State, span.Reason = 0, state, reason
		span.RuleHash, span.RuleSnapshot = hex.EncodeToString(hash[:]), string(raw)
		span.StartedAt, span.LastEvaluatedAt, span.EndedAt = now, now, nil
		if err := tx.Create(&span).Error; err != nil {
			return err
		}
	}
	return nil
}

func (s *HostAlertService) recordUnavailableMonitor(ctx context.Context, rule *model.HostAlertRule, hostID uint, now time.Time, reason string) {
	// Failure to persist leaves a heartbeat gap, never an inferred normal result.
	_ = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current model.HostAlertRule
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&current, rule.ID).Error; err != nil {
			return err
		}
		if !current.Enabled || !current.UpdatedAt.Equal(rule.UpdatedAt) {
			return nil
		}
		return recordHostMonitorSpan(tx, rule, hostID, false, now, reason)
	})
}
