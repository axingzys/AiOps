package model

import (
	"time"

	"gorm.io/gorm"
)

// LoggingQueryRecord stores sanitized metadata for logging queries and shares.
type LoggingQueryRecord struct {
	ID          uint64     `gorm:"primaryKey" json:"id"`
	QueryID     string     `gorm:"size:64;uniqueIndex;not null" json:"queryId"`
	ShareID     *string    `gorm:"size:64;uniqueIndex" json:"shareId,omitempty"`
	Shared      bool       `gorm:"not null;default:false" json:"shared"`
	ShareExpire *time.Time `json:"shareExpire,omitempty"`

	ClusterID    uint64 `gorm:"index;not null" json:"clusterId"`
	AddonKey     string `gorm:"size:64;index;not null;default:logging" json:"addonKey"`
	Action       string `gorm:"size:32;index;not null" json:"action"`
	Scope        string `gorm:"size:32;index" json:"scope"`
	Namespace    string `gorm:"size:255;index" json:"namespace"`
	WorkloadKind string `gorm:"size:64" json:"workloadKind"`
	WorkloadName string `gorm:"size:255" json:"workloadName"`
	Pod          string `gorm:"size:255" json:"pod"`
	Container    string `gorm:"size:255" json:"container"`

	StartAt   *time.Time `json:"startAt,omitempty"`
	EndAt     *time.Time `json:"endAt,omitempty"`
	Limit     int        `json:"limit"`
	Direction string     `gorm:"size:16" json:"direction"`
	RawLogQL  bool       `json:"rawLogQL"`
	QueryHash string     `gorm:"size:64;index" json:"queryHash"`

	RequestJSON  string `gorm:"type:json" json:"requestJson"`
	WarningsJSON string `gorm:"type:json" json:"warningsJson"`
	ResultLines  int    `json:"resultLines"`
	Truncated    bool   `json:"truncated"`
	DurationMs   int64  `json:"durationMs"`
	Status       string `gorm:"size:32;index" json:"status"`
	ErrorCode    string `gorm:"size:64" json:"errorCode"`

	OperatorID   uint64 `gorm:"index" json:"operatorId"`
	OperatorName string `gorm:"size:128" json:"operatorName"`
	ClientIP     string `gorm:"size:64" json:"clientIp"`
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

func (LoggingQueryRecord) TableName() string {
	return "k8s_logging_query_records"
}

func (r *LoggingQueryRecord) BeforeSave(_ *gorm.DB) error {
	if r.AddonKey == "" {
		r.AddonKey = "logging"
	}
	if r.RequestJSON == "" {
		r.RequestJSON = "{}"
	}
	if r.WarningsJSON == "" {
		r.WarningsJSON = "[]"
	}
	return nil
}

// LoggingTailSession stores the owner and sanitized request behind an SSE tail stream.
type LoggingTailSession struct {
	ID           uint64     `gorm:"primaryKey" json:"id"`
	SessionID    string     `gorm:"size:64;uniqueIndex;not null" json:"sessionId"`
	ClusterID    uint64     `gorm:"index;not null" json:"clusterId"`
	UserID       uint64     `gorm:"index;not null" json:"userId"`
	QueryHash    string     `gorm:"size:64;index" json:"queryHash"`
	RequestJSON  string     `gorm:"type:json" json:"requestJson"`
	Status       string     `gorm:"size:32;index;not null" json:"status"`
	CloseReason  string     `gorm:"size:128" json:"closeReason"`
	OperatorName string     `gorm:"size:128" json:"operatorName"`
	ClientIP     string     `gorm:"size:64" json:"clientIp"`
	ExpiresAt    time.Time  `gorm:"index" json:"expiresAt"`
	LastAccessAt time.Time  `json:"lastAccessAt"`
	ClosedAt     *time.Time `json:"closedAt,omitempty"`
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

func (LoggingTailSession) TableName() string {
	return "k8s_logging_tail_sessions"
}

func (s *LoggingTailSession) BeforeSave(_ *gorm.DB) error {
	if s.RequestJSON == "" {
		s.RequestJSON = "{}"
	}
	if s.Status == "" {
		s.Status = "active"
	}
	return nil
}
