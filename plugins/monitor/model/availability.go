package model

import (
	"github.com/ydcloud-dy/opshub/pkg/availabilityprobe"
	"gorm.io/gorm"
	"time"
)

type AvailabilityGroup struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	OwnerID   uint      `gorm:"index;not null;uniqueIndex:idx_availability_group_name,priority:1" json:"-"`
	Name      string    `gorm:"size:100;not null;uniqueIndex:idx_availability_group_name,priority:2" json:"name"`
	CreatedAt time.Time `json:"createdAt"`
}

func (AvailabilityGroup) TableName() string { return "availability_groups" }

// Configuration, current engine state and the execution lease share one row so
// stale workers can never commit results after a configuration change.
type AvailabilityMonitor struct {
	Observed               string                    `gorm:"size:500" json:"observed"`
	PushTokenAt            *time.Time                `gorm:"type:datetime(3)" json:"-"`
	NotificationSuppressed bool                      `json:"notificationSuppressed"`
	Options                availabilityprobe.Options `gorm:"serializer:json;type:json" json:"options"`
	ProbeNodeID            uint                      `gorm:"index" json:"probeNodeId"`
	Dependencies           []uint                    `gorm:"serializer:json;type:json" json:"dependencies"`
	MaintenanceSchedule    AvailabilitySchedule      `gorm:"serializer:json;type:json" json:"maintenanceSchedule"`
	PushTokenHash          *string                   `gorm:"size:64;uniqueIndex" json:"-"`
	PushLastAt             *time.Time                `gorm:"type:datetime(3)" json:"pushLastAt"`
	PushState              string                    `gorm:"size:20" json:"-"`
	PushLatency            *float64                  `json:"-"`
	Value                  *float64                  `json:"value"`
	ID                     uint                      `gorm:"primaryKey" json:"id"`
	OwnerID                uint                      `gorm:"index;not null" json:"-"`
	Name                   string                    `gorm:"size:200;not null" json:"name"`
	Type                   string                    `gorm:"size:20;not null;index" json:"type"`
	Target                 string                    `gorm:"size:2048;not null" json:"target"`
	GroupID                uint                      `gorm:"index" json:"groupId"`
	HostID                 uint                      `gorm:"index" json:"hostId"`
	Tags                   string                    `gorm:"size:500" json:"tags"`
	Enabled                bool                      `gorm:"index;not null" json:"enabled"`
	EnabledAt              *time.Time                `gorm:"type:datetime(3)" json:"enabledAt"`
	Interval               int                       `gorm:"not null" json:"interval"`
	Timeout                int                       `gorm:"not null" json:"timeout"`
	FailureThreshold       int                       `gorm:"not null" json:"failureThreshold"`
	RecoveryThreshold      int                       `gorm:"not null" json:"recoveryThreshold"`
	RepeatInterval         int                       `json:"repeatInterval"`
	Notify                 bool                      `json:"notify"`
	NotifyRecovery         bool                      `json:"notifyRecovery"`
	ChannelIDs             []uint                    `gorm:"serializer:json;type:json" json:"channelIds"`
	Method                 string                    `gorm:"size:12" json:"method"`
	AcceptedCodes          string                    `gorm:"size:200" json:"acceptedCodes"`
	VerifyTLS              bool                      `json:"verifyTLS"`
	SSLWarningDays         int                       `json:"sslWarningDays"`
	ResponseThreshold      int                       `json:"responseThreshold"`
	CredentialID           uint                      `json:"credentialId"`
	RequestCiphertext      string                    `gorm:"type:longtext" json:"-"`
	Revision               uint                      `gorm:"not null" json:"revision"`
	Status                 string                    `gorm:"size:20;index" json:"status"`
	ResponseTime           *float64                  `json:"responseTime"`
	StatusCode             int                       `json:"statusCode"`
	Message                string                    `gorm:"size:500" json:"message"`
	SSLExpiry              *time.Time                `json:"sslExpiry"`
	LastCheck              *time.Time                `gorm:"type:datetime(3)" json:"lastCheck"`
	NextCheck              *time.Time                `gorm:"type:datetime(3);index" json:"nextCheck"`
	FailureCount           int                       `json:"-"`
	RecoveryCount          int                       `json:"-"`
	FirstFailureAt         *time.Time                `gorm:"type:datetime(3)" json:"-"`
	LastNotifiedAt         *time.Time                `json:"-"`
	LastCertificateNotice  *time.Time                `json:"-"`
	MaintenanceStart       *time.Time                `gorm:"type:datetime(3)" json:"maintenanceStart"`
	MaintenanceEnd         *time.Time                `gorm:"type:datetime(3)" json:"maintenanceEnd"`
	LeaseToken             string                    `gorm:"size:80" json:"-"`
	LeaseUntil             *time.Time                `gorm:"type:datetime(3);index" json:"-"`
	SourceKey              *string                   `gorm:"size:191;uniqueIndex" json:"-"`
	LegacyDomainID         *uint                     `gorm:"uniqueIndex" json:"legacyDomainId,omitempty"`
	CreatedAt              time.Time                 `json:"createdAt"`
	UpdatedAt              time.Time                 `json:"updatedAt"`
	DeletedAt              gorm.DeletedAt            `gorm:"index" json:"-"`
}

func (AvailabilityMonitor) TableName() string { return "availability_monitors" }

type AvailabilityCheck struct {
	Observed     string     `gorm:"size:500" json:"observed"`
	ProbeNodeID  uint       `json:"probeNodeId"`
	Location     string     `gorm:"size:300" json:"location"`
	Value        *float64   `json:"value"`
	EngineStatus string     `gorm:"size:20" json:"engineStatus"`
	HostID       uint       `gorm:"index" json:"hostId"`
	ID           uint       `gorm:"primaryKey" json:"id"`
	MonitorID    uint       `gorm:"index:idx_availability_check_time,priority:1;not null" json:"monitorId"`
	Revision     uint       `json:"revision"`
	RunKey       string     `gorm:"size:80;uniqueIndex" json:"-"`
	Status       string     `gorm:"size:20;not null" json:"status"`
	ResponseTime *float64   `json:"responseTime"`
	StatusCode   int        `json:"statusCode"`
	Message      string     `gorm:"size:500" json:"message"`
	SSLExpiry    *time.Time `json:"sslExpiry"`
	CheckedAt    time.Time  `gorm:"type:datetime(3);index:idx_availability_check_time,priority:2;not null" json:"checkedAt"`
	ValidUntil   time.Time  `gorm:"type:datetime(3);index;not null" json:"validUntil"`
}

func (AvailabilityCheck) TableName() string { return "availability_checks" }

type AvailabilityIncident struct {
	Target          string     `gorm:"size:2048" json:"target"`
	HostID          uint       `gorm:"index" json:"hostId"`
	ID              uint       `gorm:"primaryKey" json:"id"`
	MonitorID       uint       `gorm:"index:idx_availability_incident_time,priority:1;not null" json:"monitorId"`
	MonitorName     string     `gorm:"size:200" json:"monitorName"`
	Status          string     `gorm:"size:20;index;not null" json:"status"`
	Reason          string     `gorm:"size:500" json:"reason"`
	StartedAt       time.Time  `gorm:"type:datetime(3);index:idx_availability_incident_time,priority:2" json:"startedAt"`
	ConfirmedAt     time.Time  `gorm:"type:datetime(3)" json:"confirmedAt"`
	RecoveredAt     *time.Time `gorm:"type:datetime(3)" json:"recoveredAt"`
	ClosedAt        *time.Time `gorm:"type:datetime(3)" json:"closedAt"`
	EndedAt         *time.Time `gorm:"type:datetime(3);index" json:"endedAt"`
	CloseReason     string     `gorm:"size:200" json:"closeReason"`
	DurationSeconds int64      `gorm:"-" json:"durationSeconds"`
}

func (AvailabilityIncident) TableName() string { return "availability_incidents" }

type AvailabilityEvent struct {
	HostID     uint      `gorm:"index" json:"hostId"`
	Enabled    bool      `json:"enabled"`
	ID         uint      `gorm:"primaryKey" json:"id"`
	MonitorID  uint      `gorm:"index:idx_availability_event_time,priority:1" json:"monitorId"`
	OperatorID uint      `json:"operatorId"`
	Action     string    `gorm:"size:30" json:"action"`
	Revision   uint      `json:"revision"`
	Summary    string    `gorm:"size:500" json:"summary"`
	OccurredAt time.Time `gorm:"type:datetime(3);index:idx_availability_event_time,priority:2" json:"occurredAt"`
}

func (AvailabilityEvent) TableName() string { return "availability_events" }

type AvailabilityNotification struct {
	ID                 uint `gorm:"primaryKey"`
	MonitorID          uint `gorm:"index"`
	IncidentID         uint
	ChannelID          uint
	EventKey           string `gorm:"size:191;uniqueIndex"`
	Kind               string `gorm:"size:30"`
	MessageJSON        string `gorm:"type:longtext"`
	SnapshotCiphertext string `gorm:"type:longtext"`
	Status             string `gorm:"size:20;index"`
	Attempts           int
	NextAttempt        time.Time  `gorm:"type:datetime(3);index"`
	LeaseToken         string     `gorm:"size:80"`
	LeaseUntil         *time.Time `gorm:"type:datetime(3)"`
	LastError          string     `gorm:"size:500"`
	CreatedAt          time.Time
	SentAt             *time.Time
}

func (AvailabilityNotification) TableName() string { return "availability_notifications" }

type AvailabilityRollup struct {
	ID             uint      `gorm:"primaryKey"`
	MonitorID      uint      `gorm:"uniqueIndex:idx_availability_hour,priority:1;not null"`
	Hour           time.Time `gorm:"type:datetime(3);uniqueIndex:idx_availability_hour,priority:2;index;not null"`
	OnlineSeconds  float64
	OfflineSeconds float64
	ResponseSum    float64
	ResponseCount  int64
}

func (AvailabilityRollup) TableName() string { return "availability_rollups" }
