package model

import "time"

// Rule history is independent of samples and survives deletion of the rule.
type HostAlertRuleEvent struct {
	ID             uint      `gorm:"primaryKey"`
	RuleID         uint      `gorm:"index:idx_rule_event_time,priority:1"`
	Action         string    `gorm:"size:30"`
	OccurredAt     time.Time `gorm:"type:datetime(3);index:idx_rule_event_time,priority:2"`
	BeforeSnapshot string    `gorm:"type:text"`
	RuleSnapshot   string    `gorm:"type:text;not null"`
}

func (HostAlertRuleEvent) TableName() string { return "host_alert_rule_events" }
