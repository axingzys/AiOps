package aiops

import "time"

type SnapshotProcessItem struct {
	PID           int     `json:"pid"`
	Name          string  `json:"name"`
	User          string  `json:"user,omitempty"`
	CPUPercent    float64 `json:"cpuPercent"`
	MemoryPercent float64 `json:"memoryPercent"`
	RSSBytes      uint64  `json:"rssBytes,omitempty"`
	ReadBytes     uint64  `json:"readBytes,omitempty"`
	WriteBytes    uint64  `json:"writeBytes,omitempty"`
	Command       string  `json:"command,omitempty"`
}

type SnapshotPortItem struct {
	Protocol    string `json:"protocol"`
	Address     string `json:"address"`
	Port        int    `json:"port"`
	ProcessName string `json:"processName,omitempty"`
	PID         int    `json:"pid,omitempty"`
}

type SnapshotDiskItem struct {
	MountPoint  string  `json:"mountPoint"`
	UsedPercent float64 `json:"usedPercent"`
	TotalBytes  uint64  `json:"totalBytes"`
	FreeBytes   uint64  `json:"freeBytes"`
}

type SnapshotLogItem struct {
	SourceID  uint   `json:"sourceId,omitempty"`
	Timestamp string `json:"timestamp"`
	Level     string `json:"level"`
	Message   string `json:"message"`
}

type SceneSnapshotPayload struct {
	RuleName     string                `json:"ruleName,omitempty"`
	MetricKey    string                `json:"metricKey"`
	MetricLabel  string                `json:"metricLabel"`
	Dimension    string                `json:"dimension,omitempty"`
	Value        float64               `json:"value"`
	ValueText    string                `json:"valueText"`
	Threshold    float64               `json:"threshold"`
	Severity     string                `json:"severity"`
	Summary      string                `json:"summary,omitempty"`
	Measurements map[string]string     `json:"measurements,omitempty"`
	TopProcesses []SnapshotProcessItem `json:"topProcesses,omitempty"`
	Ports        []SnapshotPortItem    `json:"ports,omitempty"`
	Disks        []SnapshotDiskItem    `json:"disks,omitempty"`
	RecentLogs   []SnapshotLogItem     `json:"recentLogs,omitempty"`
	Truncated    bool                  `json:"truncated,omitempty"`
}

// SceneSnapshot captures first-scene evidence at initial firing and critical escalation (<= 32KB).
type SceneSnapshot struct {
	ID            uint64     `gorm:"primaryKey;autoIncrement" json:"id"`
	SourceType    string     `gorm:"size:32;not null;index:idx_scene_src_occ" json:"sourceType"`
	OccurrenceKey string     `gorm:"size:128;not null;index:idx_scene_src_occ;uniqueIndex:uk_scene_occ_stage" json:"occurrenceKey"`
	CaptureStage  string     `gorm:"size:20;not null;uniqueIndex:uk_scene_occ_stage" json:"captureStage"` // initial | peak_critical
	HostID        uint       `gorm:"not null;default:0;index:idx_scene_host_time" json:"hostId"`
	SiteGatewayID uint       `gorm:"not null;default:0;index" json:"siteGatewayId"`
	MetricKey     string     `gorm:"size:80;not null;default:''" json:"metricKey"`
	Severity      string     `gorm:"size:16;not null;default:'warning'" json:"severity"`
	TriggerAt     time.Time  `gorm:"type:datetime(3);not null;index:idx_scene_host_time" json:"triggerAt"`
	SampledAt     *time.Time `gorm:"type:datetime(3)" json:"sampledAt,omitempty"`
	LagSeconds    *int       `gorm:"column:lag_seconds" json:"lagSeconds,omitempty"`
	PayloadJSON   string     `gorm:"column:payload_json;type:mediumtext;not null" json:"-"`
	CreatedAt     time.Time  `gorm:"type:datetime(3);not null;index:idx_scene_created_at" json:"createdAt"`
}

func (SceneSnapshot) TableName() string {
	return "aiops_scene_snapshots"
}

// DiagnosisRun stores each full-chain context collection and AI elimination run.
type DiagnosisRun struct {
	ID               uint64    `gorm:"primaryKey;autoIncrement" json:"id"`
	Scenario         string    `gorm:"size:40;not null;index" json:"scenario"`
	TargetKey        string    `gorm:"size:160;not null;index:idx_run_target_created" json:"targetKey"`
	SubjectTitle     string    `gorm:"size:255;not null;default:''" json:"subjectTitle"`
	Fingerprint      string    `gorm:"size:96;not null;default:'';index:idx_run_fingerprint" json:"fingerprint"`
	BundleHash       string    `gorm:"size:64;not null;index:idx_run_cache_lookup" json:"-"`
	Status           string    `gorm:"size:24;not null;index:idx_run_cache_lookup" json:"status"` // context_only | completed | degraded | failed
	PrimaryCategory  string    `gorm:"size:40;not null;default:''" json:"primaryCategory"`
	VerdictSummary   string    `gorm:"size:512;not null;default:''" json:"verdictSummary"`
	Provider         string    `gorm:"size:48;not null;default:''" json:"provider"`
	Model            string    `gorm:"size:128;not null;default:''" json:"model"`
	ContextCostMs    int64     `gorm:"not null;default:0" json:"contextCostMs"`
	LLMLatencyMs     int64     `gorm:"not null;default:0" json:"llmLatencyMs"`
	PromptTokens     int       `gorm:"not null;default:0" json:"promptTokens"`
	CompletionTokens int       `gorm:"not null;default:0" json:"completionTokens"`
	BundleJSON       string    `gorm:"column:bundle_json;type:mediumtext;not null" json:"-"`
	ResultJSON       string    `gorm:"column:result_json;type:mediumtext" json:"-"`
	ReasoningText    string    `gorm:"column:reasoning_text;type:mediumtext" json:"-"`
	ErrorMessage     string    `gorm:"size:500;not null;default:''" json:"errorMessage,omitempty"`
	OperatorID       uint      `gorm:"not null;default:0;index:idx_run_cache_lookup" json:"operatorId"`
	OperatorName     string    `gorm:"size:64;not null;default:''" json:"operatorName"`
	CreatedAt        time.Time `gorm:"type:datetime(3);not null;index:idx_run_target_created;index:idx_run_cache_lookup;index:idx_run_fingerprint;index:idx_run_created_at" json:"createdAt"`
}

func (DiagnosisRun) TableName() string {
	return "aiops_diagnosis_runs"
}

// CaseMemory persists operator-confirmed root causes and resolutions for future matching.
type CaseMemory struct {
	ID                uint64    `gorm:"primaryKey;autoIncrement" json:"id"`
	Scenario          string    `gorm:"size:40;not null;index" json:"scenario"`
	TargetScope       string    `gorm:"size:160;not null;index:idx_case_scope_time" json:"targetScope"`
	Fingerprint       string    `gorm:"size:96;not null;index:idx_case_fingerprint" json:"fingerprint"`
	SymptomTitle      string    `gorm:"size:255;not null" json:"symptomTitle"`
	RootCauseCategory string    `gorm:"size:40;not null" json:"rootCauseCategory"`
	ConfirmedCause    string    `gorm:"size:500;not null" json:"confirmedCause"`
	ResolutionAction  string    `gorm:"size:500;not null" json:"resolutionAction"`
	SourceRunID       uint64    `gorm:"not null;default:0" json:"sourceRunId"`
	HitCount          uint      `gorm:"not null;default:0" json:"hitCount"`
	ConfirmedBy       string    `gorm:"size:64;not null;default:''" json:"confirmedBy"`
	CreatedAt         time.Time `gorm:"type:datetime(3);not null;index:idx_case_scope_time" json:"createdAt"`
	UpdatedAt         time.Time `gorm:"type:datetime(3);not null" json:"updatedAt"`
}

func (CaseMemory) TableName() string {
	return "aiops_case_memories"
}

// ChatSession stores an interactive agentic investigation conversation scoped to a user.
type ChatSession struct {
	ID               uint64    `gorm:"primaryKey;autoIncrement" json:"id"`
	UserID           uint      `gorm:"not null;index:idx_chat_user_updated" json:"userId"`
	Username         string    `gorm:"size:64;not null;default:''" json:"username"`
	Title            string    `gorm:"size:200;not null;default:''" json:"title"`
	AnchorScenario   string    `gorm:"size:40;not null;default:''" json:"anchorScenario,omitempty"`
	AnchorTargetKey  string    `gorm:"size:160;not null;default:'';index" json:"anchorTargetKey,omitempty"`
	AnchorTargetJSON string    `gorm:"column:anchor_target_json;type:text" json:"-"`
	BaseRunID        uint64    `gorm:"not null;default:0;index" json:"baseRunId,omitempty"`
	AutoApproveSSH   bool      `gorm:"not null;default:false" json:"autoApproveSsh"`
	Status           string    `gorm:"size:24;not null;default:'idle'" json:"status"` // idle | awaiting_approval
	CreatedAt        time.Time `gorm:"type:datetime(3);not null;index" json:"createdAt"`
	UpdatedAt        time.Time `gorm:"type:datetime(3);not null;index:idx_chat_user_updated" json:"updatedAt"`
}

func (ChatSession) TableName() string {
	return "aiops_chat_sessions"
}

// ChatMessage persists user turns, assistant tool-calling turns, and redacted tool execution cards.
type ChatMessage struct {
	ID            uint64    `gorm:"primaryKey;autoIncrement" json:"id"`
	SessionID     uint64    `gorm:"not null;index:idx_chat_msg_session" json:"sessionId"`
	Role          string    `gorm:"size:20;not null" json:"role"` // user | assistant | tool
	Content       string    `gorm:"type:mediumtext;not null" json:"content"`
	ReasoningText string    `gorm:"column:reasoning_text;type:mediumtext" json:"reasoningText,omitempty"`
	ToolCallsJSON string    `gorm:"column:tool_calls_json;type:text" json:"-"`
	ToolCallID    string    `gorm:"size:96;not null;default:'';index" json:"toolCallId,omitempty"`
	ToolName      string    `gorm:"size:64;not null;default:''" json:"toolName,omitempty"`
	ToolMetaJSON  string    `gorm:"column:tool_meta_json;type:mediumtext" json:"-"`
	CreatedAt     time.Time `gorm:"type:datetime(3);not null;index:idx_chat_msg_session;index:idx_chat_msg_created" json:"createdAt"`
}

func (ChatMessage) TableName() string {
	return "aiops_chat_messages"
}

// HostCommandAudit records every read-only SSH command proposed, approved, skipped, or blocked during AI investigation.
type HostCommandAudit struct {
	ID             uint64    `gorm:"primaryKey;autoIncrement" json:"id"`
	SessionID      uint64    `gorm:"not null;default:0;index" json:"sessionId"`
	UserID         uint      `gorm:"not null;default:0;index" json:"userId"`
	Username       string    `gorm:"size:64;not null;default:''" json:"username"`
	ClientIP       string    `gorm:"size:64;not null;default:''" json:"clientIp"`
	HostID         uint      `gorm:"not null;default:0;index" json:"hostId"`
	HostName       string    `gorm:"size:128;not null;default:''" json:"hostName"`
	HostIP         string    `gorm:"size:64;not null;default:''" json:"hostIp"`
	ViaSiteGateway string    `gorm:"size:128;not null;default:''" json:"viaSiteGateway,omitempty"`
	Command        string    `gorm:"size:500;not null" json:"command"`
	Purpose        string    `gorm:"size:255;not null;default:''" json:"purpose"`
	ApprovalMode   string    `gorm:"size:32;not null;default:''" json:"approvalMode"` // manual_approved | session_auto | skipped | blocked
	ExitCode       int       `gorm:"not null;default:0" json:"exitCode"`
	DurationMs     int64     `gorm:"not null;default:0" json:"durationMs"`
	OutputPreview  string    `gorm:"type:text" json:"outputPreview,omitempty"`
	ErrorMessage   string    `gorm:"size:500;not null;default:''" json:"errorMessage,omitempty"`
	CreatedAt      time.Time `gorm:"type:datetime(3);not null;index" json:"createdAt"`
}

func (HostCommandAudit) TableName() string {
	return "aiops_host_command_audits"
}
