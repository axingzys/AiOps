package service

import (
	"context"
	"encoding/json"
	"time"

	"github.com/ydcloud-dy/opshub/internal/biz/inspection"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func recordHostAlertRuleEvent(tx *gorm.DB, rule *model.HostAlertRule, before *inspection.RuleSnapshot, action string, at time.Time) error {
	raw, err := json.Marshal(inspectionMonitorRule(rule))
	if err != nil {
		return err
	}
	previous := ""
	if before != nil {
		value, err := json.Marshal(before)
		if err != nil {
			return err
		}
		previous = string(value)
	}
	return tx.Create(&model.HostAlertRuleEvent{RuleID: rule.ID, Action: action, OccurredAt: at, BeforeSnapshot: previous, RuleSnapshot: string(raw)}).Error
}

// Existing rules get an observation, not an invented activation timestamp.
func InitializeHostAlertRuleHistory(ctx context.Context, db *gorm.DB) error {
	var ids []uint
	if err := db.WithContext(ctx).Model(&model.HostAlertRule{}).Pluck("id", &ids).Error; err != nil {
		return err
	}
	for _, id := range ids {
		if err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var rule model.HostAlertRule
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&rule, id).Error; err != nil {
				if err == gorm.ErrRecordNotFound {
					return nil
				}
				return err
			}
			var count int64
			if err := tx.Model(&model.HostAlertRuleEvent{}).Where("rule_id = ?", id).Count(&count).Error; err != nil {
				return err
			}
			if count > 0 {
				return nil
			}
			decodeHostAlertRuleRuntimeFields(&rule)
			return recordHostAlertRuleEvent(tx, &rule, nil, "observed", time.Now().Truncate(time.Millisecond))
		}); err != nil {
			return err
		}
	}
	return nil
}

func (s *HostAlertService) ListRuleHistory(ctx context.Context, ruleID uint) ([]inspection.RuleEvent, error) {
	var rows []model.HostAlertRuleEvent
	if err := s.db.WithContext(ctx).Where("rule_id = ?", ruleID).Order("occurred_at DESC, id DESC").Find(&rows).Error; err != nil {
		return nil, err
	}
	result := []inspection.RuleEvent{}
	for _, row := range rows {
		event, err := inspection.DecodeRuleEvent(row.ID, row.RuleID, row.Action, row.OccurredAt, row.BeforeSnapshot, row.RuleSnapshot)
		if err != nil {
			return nil, err
		}
		result = append(result, event)
	}
	return result, nil
}
