package model

import "time"

const (
	AlertIncidentStatusNormal   = "normal"
	AlertIncidentStatusFiring   = "firing"
	AlertIncidentStatusResolved = "resolved"
)

// AlertIncident 记录同一资源告警的当前状态和最近一次生命周期。
type AlertIncident struct {
	ID                      uint       `gorm:"primarykey" json:"id"`
	Fingerprint             string     `gorm:"type:varchar(128);not null;uniqueIndex" json:"fingerprint"`
	RuleID                  uint       `gorm:"not null;index" json:"ruleId"`
	ResourceType            string     `gorm:"type:varchar(32);not null;default:'host';index:idx_alert_incident_resource" json:"resourceType"`
	ResourceID              uint       `gorm:"not null;index:idx_alert_incident_resource" json:"resourceId"`
	ResourceName            string     `gorm:"type:varchar(255)" json:"resourceName"`
	ResourceTarget          string     `gorm:"type:varchar(255)" json:"resourceTarget"`
	HostID                  uint       `gorm:"not null;index" json:"hostId"`
	Metric                  string     `gorm:"type:varchar(64);not null;index" json:"metric"`
	DimensionKey            string     `gorm:"type:varchar(64)" json:"dimensionKey"`
	DimensionValue          string     `gorm:"type:varchar(255)" json:"dimensionValue"`
	Severity                string     `gorm:"type:varchar(32);not null;index" json:"severity"`
	Status                  string     `gorm:"type:varchar(32);not null;index" json:"status"`
	CurrentValue            *float64   `gorm:"type:double" json:"currentValue"`
	ThresholdValue          *float64   `gorm:"type:double" json:"thresholdValue"`
	RecoverThresholdValue   *float64   `gorm:"type:double" json:"recoverThresholdValue"`
	StartsAt                *time.Time `gorm:"type:datetime(3)" json:"startsAt"`
	EndsAt                  *time.Time `gorm:"type:datetime(3)" json:"endsAt"`
	FirstTriggeredAt        *time.Time `gorm:"type:datetime(3)" json:"firstTriggeredAt"`
	LastEvaluatedAt         *time.Time `gorm:"type:datetime(3);index" json:"lastEvaluatedAt"`
	LastStateChangeAt       *time.Time `gorm:"type:datetime(3)" json:"lastStateChangeAt"`
	LastNotifiedAt          *time.Time `gorm:"type:datetime(3)" json:"lastNotifiedAt"`
	ResolvedAt              *time.Time `gorm:"type:datetime(3);index" json:"resolvedAt"`
	AcknowledgedAt          *time.Time `gorm:"type:datetime(3)" json:"acknowledgedAt"`
	AcknowledgedBy          string     `gorm:"type:varchar(100)" json:"acknowledgedBy"`
	Acknowledgement         string     `gorm:"type:varchar(255)" json:"acknowledgement"`
	SuppressedUntil         *time.Time `gorm:"type:datetime(3);index" json:"suppressedUntil"`
	NotifyCount             int        `gorm:"type:int;default:0" json:"notifyCount"`
	EvalCount               int        `gorm:"type:int;default:0" json:"evalCount"`
	ConsecutiveTriggerCount int        `gorm:"type:int;default:0" json:"consecutiveTriggerCount"`
	ConsecutiveRecoverCount int        `gorm:"type:int;default:0" json:"consecutiveRecoverCount"`
	Summary                 string     `gorm:"type:varchar(512)" json:"summary"`
	LabelsJSON              string     `gorm:"column:labels_json;type:json" json:"-"`
	AnnotationsJSON         string     `gorm:"column:annotations_json;type:json" json:"-"`
	CreatedAt               time.Time  `json:"createdAt"`
	UpdatedAt               time.Time  `json:"updatedAt"`
}

func (AlertIncident) TableName() string {
	return "alert_incidents"
}
