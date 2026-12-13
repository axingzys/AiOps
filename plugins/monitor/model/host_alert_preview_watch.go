package model

import "time"

// HostAlertPreviewWatch is a short-lived collection request, never an alert rule.
type HostAlertPreviewWatch struct {
	WatchID          string `gorm:"type:varchar(64);primaryKey"`
	HostID           uint   `gorm:"not null;index"`
	WatchConfigJSON  string `gorm:"type:json;not null"`
	CreatedAt        time.Time
	ExpiresAt        time.Time `gorm:"not null;index"`
	ResultJSON       *string   `gorm:"type:json"`
	CollectedAt      *time.Time
	CollectingUntil  *time.Time
	LastAttemptAt    *time.Time
	CollectionOwner  string `gorm:"type:varchar(36)"`
	CollectViaReport bool   `gorm:"not null;default:false"`
	CollectionError  string `gorm:"type:varchar(32)"`
}

func (HostAlertPreviewWatch) TableName() string {
	return "host_alert_preview_watches"
}
