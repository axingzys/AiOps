package model

import "time"

// ApplicationLogSource binds one ingestion identity and Loki tenant to one host.
// Collector credentials are write-only; only their digest is persisted.
type ApplicationLogSource struct {
	ID                     uint       `gorm:"primaryKey" json:"id"`
	OwnerID                uint       `gorm:"index;not null" json:"ownerId"`
	HostID                 uint       `gorm:"index;not null" json:"hostId"`
	Name                   string     `gorm:"size:120;not null" json:"name"`
	Application            string     `gorm:"size:120;not null" json:"application"`
	Directory              string     `gorm:"size:1024;not null" json:"directory"`
	Files                  []string   `gorm:"serializer:json;type:json" json:"files"`
	Enabled                bool       `json:"enabled"`
	CollectorMode          string     `gorm:"size:20;not null;default:alloy" json:"collectorMode"`
	Format                 string     `gorm:"size:20" json:"format"`
	AppliedRevision        string     `gorm:"size:80" json:"appliedRevision"`
	ControlRevision        uint       `gorm:"not null;default:0" json:"controlRevision"`
	AppliedControlRevision uint       `gorm:"not null;default:0" json:"appliedControlRevision"`
	RuntimeState           string     `gorm:"size:20" json:"runtimeState"`
	RuntimeSeenAt          *time.Time `json:"runtimeSeenAt"`
	ControlError           string     `gorm:"size:300" json:"controlError"`
	ActiveFiles            int        `json:"activeFiles"`
	PendingBytes           int64      `json:"pendingBytes"`
	PendingBatches         int        `gorm:"not null;default:0" json:"pendingBatches"`
	UnreadBytes            int64      `gorm:"not null;default:0" json:"unreadBytes"`
	Backfilling            bool       `gorm:"not null;default:false" json:"backfilling"`
	OldestPendingAt        *time.Time `json:"oldestPendingAt"`
	UploadedLines          uint64     `json:"uploadedLines"`
	EnabledAt              *time.Time `json:"enabledAt"`
	TokenHash              string     `gorm:"size:64" json:"-"`
	LastHeartbeatAt        *time.Time `json:"lastHeartbeatAt"`
	LastIngestedAt         *time.Time `json:"lastIngestedAt"`
	RecordingStartedAt     *time.Time `json:"recordingStartedAt"`
	CollectorError         string     `gorm:"size:300" json:"collectorError"`
	CollectorWarning       string     `gorm:"size:300" json:"collectorWarning"`
	LastPushError          string     `gorm:"size:300" json:"lastPushError"`
	DeletedAt              *time.Time `gorm:"index" json:"-"`
	CreatedAt              time.Time  `json:"createdAt"`
	UpdatedAt              time.Time  `json:"updatedAt"`
}

func (ApplicationLogSource) TableName() string { return "application_log_sources" }

type ApplicationLogRule struct {
	ID               uint       `gorm:"primaryKey" json:"id"`
	SourceID         uint       `gorm:"index;not null" json:"sourceId"`
	TemplateID       uint       `gorm:"index" json:"templateId"`
	TemplateKey      string     `gorm:"size:80" json:"templateKey"`
	TemplateRevision uint       `json:"templateRevision"`
	Name             string     `gorm:"size:120;not null" json:"name"`
	Level            string     `gorm:"size:12" json:"level"`
	Pattern          string     `gorm:"size:500" json:"pattern"`
	Regex            bool       `json:"regex"`
	Exclude          string     `gorm:"size:500" json:"exclude"`
	WindowSeconds    int        `json:"windowSeconds"`
	Threshold        int64      `json:"threshold"`
	TriggerCount     int        `json:"triggerCount"`
	RecoverThreshold int64      `json:"recoverThreshold"`
	RecoverCount     int        `json:"recoverCount"`
	Severity         string     `gorm:"size:20" json:"severity"`
	ChannelIDs       []uint     `gorm:"serializer:json;type:json" json:"channelIds"`
	RepeatSeconds    int        `json:"repeatSeconds"`
	ManualRecovery   bool       `json:"manualRecovery"`
	Enabled          bool       `json:"enabled"`
	EnabledAt        *time.Time `json:"enabledAt"`
	Revision         uint       `json:"revision"`
	Status           string     `gorm:"size:20" json:"status"`
	CurrentCount     *int64     `json:"currentCount"`
	LastEvaluatedAt  *time.Time `json:"lastEvaluatedAt"`
	LastError        string     `gorm:"size:300" json:"lastError"`
	TriggerStreak    int        `json:"-"`
	RecoverStreak    int        `json:"-"`
	ActiveIncidentID *uint      `gorm:"index" json:"activeIncidentId"`
	LastNotifiedAt   *time.Time `json:"-"`
	DeletedAt        *time.Time `gorm:"index" json:"-"`
	CreatedAt        time.Time  `json:"createdAt"`
	UpdatedAt        time.Time  `json:"updatedAt"`
}

func (ApplicationLogRule) TableName() string { return "application_log_rules" }

type ApplicationLogTemplateRule struct {
	Key  string             `json:"key"`
	Rule ApplicationLogRule `json:"rule"`
}
type ApplicationLogTemplate struct {
	ID        uint                         `gorm:"primaryKey" json:"id"`
	OwnerID   uint                         `gorm:"index" json:"ownerId"`
	Name      string                       `gorm:"size:120" json:"name"`
	Profile   string                       `gorm:"size:20" json:"profile"`
	Rules     []ApplicationLogTemplateRule `gorm:"serializer:json;type:json" json:"rules"`
	Revision  uint                         `json:"revision"`
	CreatedAt time.Time                    `json:"createdAt"`
	UpdatedAt time.Time                    `json:"updatedAt"`
}

func (ApplicationLogTemplate) TableName() string { return "application_log_templates" }

type ApplicationLogDiscovery struct {
	ID          string    `gorm:"size:64;primaryKey" json:"id"`
	OwnerID     uint      `gorm:"index" json:"-"`
	HostID      uint      `gorm:"index" json:"hostId"`
	RequestJSON string    `gorm:"type:text" json:"-"`
	ResultJSON  string    `gorm:"type:mediumtext" json:"-"`
	Status      string    `gorm:"size:20" json:"status"`
	ExpiresAt   time.Time `gorm:"index" json:"expiresAt"`
	CreatedAt   time.Time `json:"createdAt"`
}

func (ApplicationLogDiscovery) TableName() string { return "application_log_discoveries" }

type ApplicationLogBackfill struct {
	ID              uint      `gorm:"primaryKey" json:"id"`
	HostID          uint      `gorm:"index:idx_app_backfill_host_status" json:"-"`
	SourceID        uint      `gorm:"index" json:"sourceId"`
	SourceRevision  string    `gorm:"size:80" json:"-"`
	ControlRevision uint      `json:"-"`
	File            string    `gorm:"size:128" json:"file"`
	StartAt         time.Time `gorm:"type:datetime(3)" json:"startAt"`
	EndAt           time.Time `gorm:"type:datetime(3)" json:"endAt"`
	Status          string    `gorm:"size:18;index:idx_app_backfill_host_status" json:"status"`
	Snapshot        string    `gorm:"size:160" json:"-"`
	SnapshotBytes   int64     `json:"snapshotBytes"`
	Offset          int64     `json:"offset"`
	Imported        int64     `json:"imported"`
	Skipped         int64     `json:"skipped"`
	LastError       string    `gorm:"size:300" json:"lastError,omitempty"`
	CreatedAt       time.Time `json:"createdAt"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

func (ApplicationLogBackfill) TableName() string { return "application_log_backfills" }

type ApplicationLogRuleEvent struct {
	ID         uint      `gorm:"primaryKey" json:"id"`
	RuleID     uint      `gorm:"index" json:"ruleId"`
	SourceID   uint      `gorm:"index" json:"sourceId"`
	Action     string    `gorm:"size:20" json:"action"`
	Enabled    bool      `json:"enabled"`
	Revision   uint      `json:"revision"`
	Condition  string    `gorm:"size:1500" json:"condition"`
	OccurredAt time.Time `gorm:"type:datetime(3);index" json:"occurredAt"`
}

func (ApplicationLogRuleEvent) TableName() string { return "application_log_rule_events" }

// ApplicationLogCheck is the latest evaluation per rule, not an alert event or
// historical time series. Incidents and frozen inspection reports own evidence.
type ApplicationLogCheck struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	RuleID    uint      `gorm:"index:idx_app_log_check,priority:1" json:"ruleId"`
	Revision  uint      `json:"revision"`
	Count     *int64    `json:"count"`
	Status    string    `gorm:"size:20" json:"status"`
	Error     string    `gorm:"size:300" json:"error"`
	CheckedAt time.Time `gorm:"type:datetime(3);index:idx_app_log_check,priority:2" json:"checkedAt"`
}

func (ApplicationLogCheck) TableName() string { return "application_log_checks" }

type ApplicationLogLine struct {
	Timestamp string            `json:"timestamp"`
	Level     string            `json:"level"`
	Message   string            `json:"message"`
	Labels    map[string]string `json:"labels"`
}

type ApplicationLogIncident struct {
	ID            uint                 `gorm:"primaryKey" json:"id"`
	RuleID        uint                 `gorm:"index" json:"ruleId"`
	SourceID      uint                 `gorm:"index" json:"sourceId"`
	HostID        uint                 `gorm:"index" json:"hostId"`
	RuleName      string               `gorm:"size:120" json:"ruleName"`
	Application   string               `gorm:"size:120" json:"application"`
	Condition     string               `gorm:"size:1500" json:"condition"`
	Severity      string               `gorm:"size:20" json:"severity"`
	Status        string               `gorm:"size:20;index" json:"status"`
	TriggerCount  int64                `json:"triggerCount"`
	RecoveryCount *int64               `json:"recoveryCount"`
	StartedAt     time.Time            `gorm:"type:datetime(3);index" json:"startedAt"`
	LastMatchedAt time.Time            `gorm:"type:datetime(3)" json:"lastMatchedAt"`
	EndedAt       *time.Time           `gorm:"type:datetime(3)" json:"endedAt"`
	RecoveredAt   *time.Time           `gorm:"type:datetime(3)" json:"recoveredAt"`
	ClosedAt      *time.Time           `gorm:"type:datetime(3)" json:"closedAt"`
	CloseReason   string               `gorm:"size:300" json:"closeReason"`
	Samples       []ApplicationLogLine `gorm:"serializer:json;type:json" json:"samples"`
	CreatedAt     time.Time            `json:"createdAt"`
	UpdatedAt     time.Time            `json:"updatedAt"`
}

func (ApplicationLogIncident) TableName() string { return "application_log_incidents" }

// Durable outbox; delivery leases prevent multiple workers sending one task.
type ApplicationLogNotification struct {
	ID          uint   `gorm:"primaryKey"`
	Key         string `gorm:"size:150;uniqueIndex"`
	IncidentID  uint   `gorm:"index"`
	RuleID      uint   `gorm:"index"`
	Kind        string `gorm:"size:20"`
	Channels    []uint `gorm:"serializer:json;type:json"`
	Message     string `gorm:"type:text"`
	Status      string `gorm:"size:20;index"`
	Attempts    int
	NextAttempt time.Time `gorm:"index"`
	LeaseUntil  *time.Time
	LeaseToken  string `gorm:"size:64"`
	LastError   string `gorm:"size:300"`
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

func (ApplicationLogNotification) TableName() string { return "application_log_notifications" }
