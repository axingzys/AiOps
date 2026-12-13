package model

import "time"

// A span compresses consecutive evaluations of one rule on one host. Missing
// scheduler heartbeats split spans; they never count as successful monitoring.
type HostAlertMonitorSpan struct {
	ID              uint       `gorm:"primaryKey"`
	ActiveKey       *string    `gorm:"size:90;uniqueIndex"`
	RuleID          uint       `gorm:"index"`
	HostID          uint       `gorm:"index:idx_monitor_span_host_time,priority:1"`
	RuleHash        string     `gorm:"size:64"`
	RuleSnapshot    string     `gorm:"type:text"`
	State           string     `gorm:"size:30"`
	Reason          string     `gorm:"size:200"`
	StartedAt       time.Time  `gorm:"type:datetime(3);index:idx_monitor_span_host_time,priority:2"`
	LastEvaluatedAt time.Time  `gorm:"type:datetime(3)"`
	EndedAt         *time.Time `gorm:"type:datetime(3);index"`
}

func (HostAlertMonitorSpan) TableName() string { return "host_alert_monitor_spans" }
