package inspection

import (
	"context"
	"time"
)

type Range struct {
	Start  time.Time `json:"start"`
	End    time.Time `json:"end"`
	Kind   string    `json:"kind,omitempty"`
	Reason string    `json:"reason,omitempty"`
}

type Revision struct {
	Start     time.Time `json:"start"`
	End       time.Time `json:"end"`
	Name      string    `json:"name"`
	Target    string    `json:"target"`
	Condition string    `json:"condition"`
	State     string    `json:"state"`
}

// EnabledPeriod describes rule activation within the report window. A missing
// start means the original activation time was not recorded.
type EnabledPeriod struct {
	Start           *time.Time `json:"start,omitempty"`
	End             time.Time  `json:"end"`
	DurationSeconds *int64     `json:"durationSeconds"`
}

type RuleReport struct {
	Source                 string          `json:"source,omitempty"`
	SourceName             string          `json:"sourceName,omitempty"`
	Resource               Resource        `json:"resource"`
	RelatedResources       []Resource      `json:"relatedResources,omitempty"`
	RuleID                 uint            `json:"ruleId"`
	HostID                 uint            `json:"hostId"`
	HostName               string          `json:"hostName"`
	HostIP                 string          `json:"hostIp"`
	RuleName               string          `json:"ruleName"`
	MonitorObject          string          `json:"monitorObject"`
	Condition              string          `json:"condition"`
	Severity               string          `json:"severity"`
	RuleState              string          `json:"ruleState"`
	EnabledAt              *time.Time      `json:"enabledAt,omitempty"`
	Revision               uint            `json:"revision"`
	LifecycleRecorded      bool            `json:"lifecycleRecorded"`
	Lifecycle              []RuleEvent     `json:"lifecycle"`
	ActivePeriods          []ActivePeriod  `json:"activePeriods"`
	ActiveSeconds          int64           `json:"activeSeconds"`
	InactiveSeconds        int64           `json:"inactiveSeconds"`
	EnabledPeriods         []EnabledPeriod `json:"enabledPeriods"`
	EnabledDurationSeconds *int64          `json:"enabledDurationSeconds"`
	RecordedSince          *time.Time      `json:"recordedSince,omitempty"`
	CurrentValue           string          `json:"currentValue"`
	SnapshotStatus         string          `json:"snapshotStatus"`
	CheckStatus            string          `json:"checkStatus"` // frozen sample result, used by report totals
	SnapshotAt             *time.Time      `json:"snapshotAt,omitempty"`
	SnapshotSource         string          `json:"snapshotSource,omitempty"`
	EvaluationReason       string          `json:"evaluationReason,omitempty"`
	Status                 string          `json:"status"` // retained period-evidence verdict
	AlertCount             int             `json:"alertCount"`
	AlertCountKnown        bool            `json:"alertCountKnown"`
	FiringAtEnd            int             `json:"firingAtEnd"`
	RecoveredInPeriod      int             `json:"recoveredInPeriod"`
	ClosedInPeriod         int             `json:"closedInPeriod"`
	AlertDurationSeconds   int64           `json:"alertDurationSeconds"`
	AlertDurationKnown     bool            `json:"alertDurationKnown"`
	CoveredSeconds         int64           `json:"coveredSeconds"`
	MissingSeconds         int64           `json:"missingSeconds"`
	Missing                []Range         `json:"missing"`
	CoverageBreakdown      []Coverage      `json:"coverageBreakdown"`
	Revisions              []Revision      `json:"revisions"`
}

type Coverage struct {
	Kind    string `json:"kind"`
	Label   string `json:"label"`
	Seconds int64  `json:"seconds"`
	Count   int    `json:"count"`
}

type AlertRecord struct {
	Source                string     `json:"source,omitempty" gorm:"-"`
	SourceName            string     `json:"sourceName,omitempty" gorm:"-"`
	ID                    uint       `json:"id"`
	EpisodeKey            string     `json:"episodeKey"`
	IncidentID            uint       `json:"incidentId"`
	RuleID                uint       `json:"ruleId"`
	HostID                uint       `json:"hostId"`
	HostName              string     `json:"hostName"`
	HostIP                string     `json:"hostIp"`
	RuleName              string     `json:"ruleName"`
	MonitorObject         string     `json:"monitorObject"`
	Metric                string     `json:"metric"`
	Severity              string     `json:"severity"`
	Status                string     `json:"status"`
	TriggerValue          string     `json:"triggerValue"`
	RecoveryValue         string     `json:"recoveryValue"`
	CurrentValue          string     `json:"currentValue"`
	Threshold             string     `json:"threshold"`
	RecoveryThreshold     string     `json:"recoveryThreshold"`
	StartsAt              *time.Time `json:"startsAt"`
	EndsAt                *time.Time `json:"-"`
	RecoveredAt           *time.Time `json:"recoveredAt"`
	ClosedAt              *time.Time `json:"closedAt"`
	LastEvaluatedAt       *time.Time `json:"lastEvaluatedAt"`
	CloseReason           string     `json:"closeReason"`
	HistorySource         string     `json:"historySource"`
	DurationSeconds       *int64     `json:"durationSeconds" gorm:"-"`
	PeriodDurationSeconds *int64     `json:"periodDurationSeconds" gorm:"-"`
	RecoveredAfterPeriod  bool       `json:"recoveredAfterPeriod" gorm:"-"`
	ClosedAfterPeriod     bool       `json:"closedAfterPeriod" gorm:"-"`
}

// Capture must return only rules associated with Resource, with values and
// conclusions as of End. Alerts are occurrence records, never notifications.
type CaptureRequest struct {
	Resource   Resource
	OperatorID uint
	Start      time.Time
	End        time.Time
}

type SourceReport struct {
	Rules         []RuleReport
	Alerts        []AlertRecord
	HistoryStatus string
	RecordedSince *time.Time
}

// Source is the report contract for future middleware and application monitors.
// Implementations own sampling and rule evaluation; report layouts are shared.
type Source interface {
	Key() string
	Name() string
	Capture(context.Context, CaptureRequest) (SourceReport, error)
	Refresh(context.Context, CaptureRequest, []AlertRecord) ([]AlertRecord, error)
}
