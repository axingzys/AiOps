package model

import "time"

// AlertOccurrence is one trigger-to-recovery cycle. Rule deletion never deletes history.
type AlertOccurrence struct {
	ID                uint       `gorm:"primaryKey"`
	EpisodeKey        string     `gorm:"size:120;not null;uniqueIndex"`
	IncidentID        uint       `gorm:"index"`
	RuleID            uint       `gorm:"index"`
	HostID            uint       `gorm:"index:idx_alert_history_host_time,priority:1"`
	HostName          string     `gorm:"size:120"`
	HostIP            string     `gorm:"size:100"`
	RuleName          string     `gorm:"size:200"`
	MonitorObject     string     `gorm:"type:text"`
	Metric            string     `gorm:"size:100"`
	Severity          string     `gorm:"size:30"`
	Status            string     `gorm:"size:30;index"`
	TriggerValue      string     `gorm:"size:100"`
	RecoveryValue     string     `gorm:"size:100"`
	CurrentValue      string     `gorm:"size:100"`
	Threshold         string     `gorm:"size:150"`
	RecoveryThreshold string     `gorm:"size:150"`
	StartsAt          *time.Time `gorm:"type:datetime(3);index:idx_alert_history_host_time,priority:2"`
	EndsAt            *time.Time `gorm:"type:datetime(3);index"`
	RecoveredAt       *time.Time `gorm:"type:datetime(3)"`
	ClosedAt          *time.Time `gorm:"type:datetime(3)"`
	LastEvaluatedAt   *time.Time `gorm:"type:datetime(3)"`
	CloseReason       string     `gorm:"size:200"`
	HistorySource     string     `gorm:"size:30"`
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

func (AlertOccurrence) TableName() string { return "host_alert_occurrences" }

// Records the beginning of durable history, independently of whether alerts fired.
type HostAlertHistoryState struct {
	ID                 uint      `gorm:"primaryKey"`
	RecordingStartedAt time.Time `gorm:"type:datetime(3)"`
}

func (HostAlertHistoryState) TableName() string { return "host_alert_history_state" }
