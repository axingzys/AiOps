package asset

import (
	"time"

	"gorm.io/gorm"
)

const (
	HostInspectionModeQuick = "quick"
	HostInspectionModeLive  = "live"

	HostInspectionReportTypeManual = "manual"
	HostInspectionReportTypeBatch  = "batch"

	HostInspectionTriggerTypeManual   = "manual"
	HostInspectionTriggerTypeSchedule = "schedule"

	HostInspectionScheduleTargetSelectedHosts = "selected_hosts"
	HostInspectionScheduleTargetSiteGateways  = "site_gateways"

	HostInspectionSiteGatewayRoleSelf   = "self"
	HostInspectionSiteGatewayRoleMember = "member"

	HostInspectionScheduleTypeDaily  = "daily"
	HostInspectionScheduleTypeWeekly = "weekly"
	HostInspectionScheduleTypeCron   = "cron"

	HostInspectionScheduleOverlapSkip = "skip"

	HostInspectionEmailReportScopeBatchSummary             = "batch_summary"
	HostInspectionEmailReportScopeSingleReportsZip         = "single_reports_zip"
	HostInspectionEmailReportScopeBatchSummaryAndSingleZip = "batch_summary_and_single_reports_zip"

	HostInspectionStatusPending       = "pending"
	HostInspectionStatusRunning       = "running"
	HostInspectionStatusSuccess       = "success"
	HostInspectionStatusPartialFailed = "partial_failed"
	HostInspectionStatusFailed        = "failed"
	HostInspectionStatusTimeout       = "timeout"
	HostInspectionStatusCanceled      = "canceled"

	HostInspectionRiskLow      = "low"
	HostInspectionRiskMedium   = "medium"
	HostInspectionRiskHigh     = "high"
	HostInspectionRiskCritical = "critical"

	HostInspectionFindingStatusPassed        = "passed"
	HostInspectionFindingStatusFailed        = "failed"
	HostInspectionFindingStatusSkipped       = "skipped"
	HostInspectionFindingStatusNotApplicable = "not_applicable"

	HostInspectionSeverityInfo     = "info"
	HostInspectionSeverityWarning  = "warning"
	HostInspectionSeverityHigh     = "high"
	HostInspectionSeverityCritical = "critical"
)

type HostInspectionReport struct {
	AlertHistoryJSON      string `gorm:"type:longtext" json:"-"`
	MonitoringSummaryJSON string `gorm:"type:longtext" json:"-"`
	gorm.Model
	TemplateID             uint       `gorm:"index" json:"templateId"`
	TemplateVersion        int        `json:"templateVersion"`
	TemplateNameSnapshot   string     `gorm:"type:varchar(120)" json:"templateName"`
	TemplateSnapshotHash   string     `gorm:"type:varchar(64);index" json:"templateSnapshotHash"`
	TemplateSnapshotJSON   string     `gorm:"type:longtext" json:"-"`
	CheckResultsJSON       string     `gorm:"type:longtext" json:"-"`
	CoverageJSON           string     `gorm:"type:text" json:"-"`
	ReportNo               string     `gorm:"column:report_no;type:varchar(64);not null;uniqueIndex" json:"reportNo"`
	BatchID                uint       `gorm:"column:batch_id;index" json:"batchId"`
	ScheduleID             uint       `gorm:"column:schedule_id;index" json:"scheduleId"`
	TriggerType            string     `gorm:"column:trigger_type;type:varchar(20);not null;default:'manual';index" json:"triggerType"`
	HostID                 uint       `gorm:"column:host_id;not null;index" json:"hostId"`
	HostNameSnapshot       string     `gorm:"column:host_name_snapshot;type:varchar(100)" json:"hostNameSnapshot"`
	HostIPSnapshot         string     `gorm:"column:host_ip_snapshot;type:varchar(50)" json:"hostIpSnapshot"`
	HostGroupIDSnapshot    uint       `gorm:"column:host_group_id_snapshot" json:"hostGroupIdSnapshot"`
	HostGroupNameSnapshot  string     `gorm:"column:host_group_name_snapshot;type:varchar(100)" json:"hostGroupNameSnapshot"`
	OSTypeSnapshot         string     `gorm:"column:os_type_snapshot;type:varchar(20)" json:"osTypeSnapshot"`
	ManagementModeSnapshot string     `gorm:"column:management_mode_snapshot;type:varchar(20)" json:"managementModeSnapshot"`
	ReportType             string     `gorm:"column:report_type;type:varchar(30);not null;index" json:"reportType"`
	CollectMode            string     `gorm:"column:collect_mode;type:varchar(20);not null;index" json:"collectMode"`
	MetricWindow           string     `gorm:"column:metric_window;type:varchar(20)" json:"metricWindow"`
	Status                 string     `gorm:"column:status;type:varchar(20);not null;default:'pending';index" json:"status"`
	HealthScore            int        `gorm:"column:health_score;default:0" json:"-"`
	RiskLevel              string     `gorm:"column:risk_level;type:varchar(20);index" json:"riskLevel"`
	Summary                string     `gorm:"column:summary;type:varchar(500)" json:"summary"`
	SnapshotJSON           string     `gorm:"column:snapshot_json;type:longtext" json:"-"`
	ResourceSummaryJSON    string     `gorm:"column:resource_summary_json;type:longtext" json:"-"`
	DiskSummaryJSON        string     `gorm:"column:disk_summary_json;type:longtext" json:"-"`
	AgentSummaryJSON       string     `gorm:"column:agent_summary_json;type:longtext" json:"-"`
	NetworkSummaryJSON     string     `gorm:"column:network_summary_json;type:longtext" json:"-"`
	ProcessSummaryJSON     string     `gorm:"column:process_summary_json;type:longtext" json:"-"`
	ProcessSnapshotJSON    string     `gorm:"column:process_snapshot_json;type:longtext" json:"-"`
	MetricSummaryJSON      string     `gorm:"column:metric_summary_json;type:longtext" json:"-"`
	AlertSummaryJSON       string     `gorm:"column:alert_summary_json;type:longtext" json:"-"`
	DataFreshnessJSON      string     `gorm:"column:data_freshness_json;type:longtext" json:"-"`
	DataSourceStatus       string     `gorm:"column:data_source_status;type:varchar(30)" json:"dataSourceStatus"`
	FindingTotal           int        `gorm:"column:finding_total;default:0" json:"findingTotal"`
	CriticalCount          int        `gorm:"column:critical_count;default:0" json:"criticalCount"`
	HighCount              int        `gorm:"column:high_count;default:0" json:"highCount"`
	WarningCount           int        `gorm:"column:warning_count;default:0" json:"warningCount"`
	InfoCount              int        `gorm:"column:info_count;default:0" json:"infoCount"`
	RuleVersion            string     `gorm:"column:rule_version;type:varchar(30)" json:"ruleVersion"`
	SchemaVersion          string     `gorm:"column:schema_version;type:varchar(30)" json:"schemaVersion"`
	IdempotencyKey         *string    `gorm:"column:idempotency_key;type:varchar(100);index:idx_report_operator_idempotency" json:"idempotencyKey,omitempty"`
	OperatorID             uint       `gorm:"column:operator_id;index:idx_report_operator_idempotency" json:"operatorId"`
	OperatorName           string     `gorm:"column:operator_name;type:varchar(100)" json:"operatorName"`
	Remark                 string     `gorm:"column:remark;type:varchar(500)" json:"remark"`
	StartedAt              *time.Time `gorm:"column:started_at" json:"startedAt,omitempty"`
	FinishedAt             *time.Time `gorm:"column:finished_at" json:"finishedAt,omitempty"`
	GeneratedAt            *time.Time `gorm:"column:generated_at;index" json:"generatedAt,omitempty"`
	DurationMS             int64      `gorm:"column:duration_ms;default:0" json:"durationMs"`
	ErrorMessage           string     `gorm:"column:error_message;type:varchar(1000)" json:"errorMessage,omitempty"`
}

func (HostInspectionReport) TableName() string {
	return "asset_host_inspection_reports"
}

type HostInspectionFinding struct {
	gorm.Model
	ResourceKey  string `gorm:"type:varchar(500);index" json:"resourceKey"`
	ReportID     uint   `gorm:"column:report_id;not null;index" json:"reportId"`
	HostID       uint   `gorm:"column:host_id;not null;index" json:"hostId"`
	Category     string `gorm:"column:category;type:varchar(40);not null;index" json:"category"`
	CheckKey     string `gorm:"column:check_key;type:varchar(80);not null" json:"checkKey"`
	Title        string `gorm:"column:title;type:varchar(200);not null" json:"title"`
	Severity     string `gorm:"column:severity;type:varchar(20);not null;index" json:"severity"`
	Status       string `gorm:"column:status;type:varchar(20);not null;index" json:"status"`
	ScoreDeduct  int    `gorm:"column:score_deduct;default:0" json:"-"`
	CurrentValue string `gorm:"column:current_value;type:varchar(200)" json:"currentValue"`
	Threshold    string `gorm:"column:threshold_value;type:varchar(200)" json:"threshold"`
	EvidenceJSON string `gorm:"column:evidence_json;type:longtext" json:"-"`
	Suggestion   string `gorm:"column:suggestion;type:varchar(1000)" json:"suggestion"`
	SortOrder    int    `gorm:"column:sort_order;default:0" json:"sortOrder"`
}

func (HostInspectionFinding) TableName() string {
	return "asset_host_inspection_findings"
}

type HostInspectionBatch struct {
	gorm.Model
	TemplateID               uint       `gorm:"index" json:"templateId"`
	TemplateVersion          int        `json:"templateVersion"`
	TemplateNameSnapshot     string     `gorm:"type:varchar(120)" json:"templateName"`
	TemplateSnapshotHash     string     `gorm:"type:varchar(64)" json:"templateSnapshotHash"`
	TemplateSnapshotJSON     string     `gorm:"type:longtext" json:"-"`
	NotificationSnapshotJSON string     `gorm:"column:notification_snapshot_json;type:longtext" json:"-"`
	BatchNo                  string     `gorm:"column:batch_no;type:varchar(64);not null;uniqueIndex" json:"batchNo"`
	ScheduleID               uint       `gorm:"column:schedule_id;index" json:"scheduleId"`
	TriggerType              string     `gorm:"column:trigger_type;type:varchar(20);not null;default:'manual';index" json:"triggerType"`
	BatchName                string     `gorm:"column:batch_name;type:varchar(200)" json:"batchName"`
	CollectMode              string     `gorm:"column:collect_mode;type:varchar(20);not null;default:'quick'" json:"collectMode"`
	MetricWindow             string     `gorm:"column:metric_window;type:varchar(20)" json:"metricWindow"`
	Status                   string     `gorm:"column:status;type:varchar(20);not null;default:'pending';index" json:"status"`
	TotalHosts               int        `gorm:"column:total_hosts;default:0" json:"totalHosts"`
	SuccessCount             int        `gorm:"column:success_count;default:0" json:"successCount"`
	FailedCount              int        `gorm:"column:failed_count;default:0" json:"failedCount"`
	RunningCount             int        `gorm:"column:running_count;default:0" json:"runningCount"`
	SkippedCount             int        `gorm:"column:skipped_count;default:0" json:"skippedCount"`
	Concurrency              int        `gorm:"column:concurrency;default:1" json:"concurrency"`
	IdempotencyKey           *string    `gorm:"column:idempotency_key;type:varchar(100);index:idx_batch_operator_idempotency" json:"idempotencyKey,omitempty"`
	OperatorID               uint       `gorm:"column:operator_id;index:idx_batch_operator_idempotency" json:"operatorId"`
	OperatorName             string     `gorm:"column:operator_name;type:varchar(100)" json:"operatorName"`
	Remark                   string     `gorm:"column:remark;type:varchar(500)" json:"remark"`
	StartedAt                *time.Time `gorm:"column:started_at" json:"startedAt,omitempty"`
	FinishedAt               *time.Time `gorm:"column:finished_at" json:"finishedAt,omitempty"`
	DurationMS               int64      `gorm:"column:duration_ms;default:0" json:"durationMs"`
	ErrorMessage             string     `gorm:"column:error_message;type:varchar(1000)" json:"errorMessage,omitempty"`
}

func (HostInspectionBatch) TableName() string {
	return "asset_host_inspection_batches"
}

type HostInspectionBatchItem struct {
	gorm.Model
	BatchID          uint       `gorm:"column:batch_id;not null;index" json:"batchId"`
	HostID           uint       `gorm:"column:host_id;not null;index" json:"hostId"`
	ReportID         uint       `gorm:"column:report_id;index" json:"reportId"`
	HostNameSnapshot        string     `gorm:"column:host_name_snapshot;type:varchar(100)" json:"hostNameSnapshot"`
	HostIPSnapshot          string     `gorm:"column:host_ip_snapshot;type:varchar(50)" json:"hostIpSnapshot"`
	SiteGatewayIDSnapshot   uint       `gorm:"column:site_gateway_id_snapshot;not null;default:0;index" json:"siteGatewayId,omitempty"`
	SiteGatewayNameSnapshot string     `gorm:"column:site_gateway_name_snapshot;type:varchar(120)" json:"siteGatewayName,omitempty"`
	SiteGatewayRoleSnapshot string     `gorm:"column:site_gateway_role_snapshot;type:varchar(20)" json:"siteGatewayRole,omitempty"`
	Status           string     `gorm:"column:status;type:varchar(20);not null;default:'pending';index" json:"status"`
	HealthScore      int        `gorm:"column:health_score;default:0" json:"-"`
	RiskLevel        string     `gorm:"column:risk_level;type:varchar(20)" json:"riskLevel"`
	ErrorMessage     string     `gorm:"column:error_message;type:varchar(1000)" json:"errorMessage,omitempty"`
	StartedAt        *time.Time `gorm:"column:started_at" json:"startedAt,omitempty"`
	FinishedAt       *time.Time `gorm:"column:finished_at" json:"finishedAt,omitempty"`
	DurationMS       int64      `gorm:"column:duration_ms;default:0" json:"durationMs"`
}

func (HostInspectionBatchItem) TableName() string {
	return "asset_host_inspection_batch_items"
}

type HostInspectionSchedule struct {
	gorm.Model
	TemplateID                    uint       `gorm:"index" json:"templateId"`
	CategoriesJSON                string     `gorm:"type:text" json:"-"`
	Name                          string     `gorm:"column:name;type:varchar(120);not null" json:"name"`
	Enabled                       bool       `gorm:"column:enabled;not null;default:true;index" json:"enabled"`
	TargetType                    string     `gorm:"column:target_type;type:varchar(30);not null;default:'selected_hosts'" json:"targetType"`
	HostIDsJSON                   string     `gorm:"column:host_ids_json;type:longtext" json:"-"`
	TargetScopeJSON               string     `gorm:"column:target_scope_json;type:longtext" json:"-"`
	CollectMode                   string     `gorm:"column:collect_mode;type:varchar(20);not null;default:'quick'" json:"collectMode"`
	MetricWindow                  string     `gorm:"column:metric_window;type:varchar(20);not null;default:'24h'" json:"metricWindow"`
	Concurrency                   int        `gorm:"column:concurrency;not null;default:5" json:"concurrency"`
	ScheduleType                  string     `gorm:"column:schedule_type;type:varchar(20);not null" json:"scheduleType"`
	ScheduleTime                  string     `gorm:"column:schedule_time;type:varchar(20)" json:"scheduleTime"`
	WeekdaysJSON                  string     `gorm:"column:weekdays_json;type:varchar(100)" json:"-"`
	CronExpr                      string     `gorm:"column:cron_expr;type:varchar(120);not null" json:"cronExpr"`
	Timezone                      string     `gorm:"column:timezone;type:varchar(60);not null;default:'Asia/Shanghai'" json:"timezone"`
	OverlapPolicy                 string     `gorm:"column:overlap_policy;type:varchar(20);not null;default:'skip'" json:"overlapPolicy"`
	NextRunAt                     *time.Time `gorm:"column:next_run_at;index" json:"nextRunAt,omitempty"`
	LastRunAt                     *time.Time `gorm:"column:last_run_at" json:"lastRunAt,omitempty"`
	LastBatchID                   uint       `gorm:"column:last_batch_id;index" json:"lastBatchId"`
	LastStatus                    string     `gorm:"column:last_status;type:varchar(20)" json:"lastStatus"`
	LastError                     string     `gorm:"column:last_error;type:varchar(1000)" json:"lastError"`
	NotifyEnabled                 bool       `gorm:"column:notify_enabled;not null;default:true" json:"notifyEnabled"`
	NotifyChannelIDsJSON          string     `gorm:"column:notify_channel_ids_json;type:varchar(500)" json:"-"`
	NotifyStatusesJSON            string     `gorm:"column:notify_statuses_json;type:varchar(300)" json:"-"`
	NotifyEmailAttachmentEnabled  *bool      `gorm:"column:notify_email_attachment_enabled;not null;default:true" json:"notifyEmailAttachmentEnabled"`
	NotifyEmailAttachmentFormat   string     `gorm:"column:notify_email_attachment_format;type:varchar(20);not null;default:'docx'" json:"notifyEmailAttachmentFormat"`
	NotifyEmailReportEnabled      *bool      `gorm:"column:notify_email_report_enabled;not null;default:false" json:"notifyEmailReportEnabled"`
	NotifyEmailReportStatusesJSON string     `gorm:"column:notify_email_report_statuses_json;type:varchar(300)" json:"-"`
	NotifyEmailReportScope        string     `gorm:"column:notify_email_report_scope;type:varchar(40);not null;default:'batch_summary_and_single_reports_zip'" json:"notifyEmailReportScope"`
	NotifyEmailReceiverEmailsJSON string     `gorm:"column:notify_email_receiver_emails_json;type:text" json:"-"`
	LastNotifiedBatchID           uint       `gorm:"column:last_notified_batch_id;index" json:"lastNotifiedBatchId"`
	LastNotifyStatus              string     `gorm:"column:last_notify_status;type:varchar(20)" json:"lastNotifyStatus"`
	LastNotifyError               string     `gorm:"column:last_notify_error;type:varchar(1000)" json:"lastNotifyError"`
	CreatedBy                     uint       `gorm:"column:created_by;index" json:"createdBy"`
	CreatedByName                 string     `gorm:"column:created_by_name;type:varchar(100)" json:"createdByName"`
	Remark                        string     `gorm:"column:remark;type:varchar(500)" json:"remark"`
}

func (HostInspectionSchedule) TableName() string {
	return "asset_host_inspection_schedules"
}

type HostInspectionOperator struct {
	ID       uint
	Username string
}

type HostInspectionAlert struct {
	ID             uint       `json:"id"`
	HostID         uint       `json:"hostId"`
	Metric         string     `json:"metric"`
	Severity       string     `json:"severity"`
	Summary        string     `json:"summary"`
	CurrentValue   string     `json:"currentValue"`
	ThresholdValue string     `json:"thresholdValue"`
	StartsAt       *time.Time `json:"startsAt"`
}

type RunHostInspectionRequest struct {
	TemplateID     uint     `json:"templateId"`
	Mode           string   `json:"mode"`
	MetricWindow   string   `json:"metricWindow"`
	Categories     []string `json:"categories"`
	IdempotencyKey string   `json:"idempotencyKey"`
	Remark         string   `json:"remark"`
}

type BatchRunHostInspectionRequest struct {
	Categories         []string `json:"categories"`
	TemplateID         uint     `json:"templateId"`
	HostIDs            []uint   `json:"hostIds"`
	SiteGatewayIDs     []uint   `json:"siteGatewayIds,omitempty"`
	IncludeGatewaySelf *bool    `json:"includeGatewaySelf,omitempty"`
	Mode               string   `json:"mode"`
	MetricWindow       string   `json:"metricWindow"`
	Concurrency        int      `json:"concurrency"`
	IdempotencyKey     string   `json:"idempotencyKey"`
	Remark             string   `json:"remark"`
}

type HostInspectionScheduleTargetScope struct {
	SiteGatewayIDs     []uint `json:"siteGatewayIds,omitempty"`
	IncludeGatewaySelf *bool  `json:"includeGatewaySelf,omitempty"`
}

type HostInspectionScheduleRequest struct {
	Categories                   []string `json:"categories"`
	TemplateID                   uint     `json:"templateId"`
	Name                         string   `json:"name"`
	Enabled                      bool     `json:"enabled"`
	TargetType                   string   `json:"targetType"`
	HostIDs                      []uint   `json:"hostIds"`
	SiteGatewayIDs               []uint   `json:"siteGatewayIds"`
	IncludeGatewaySelf           *bool    `json:"includeGatewaySelf"`
	MetricWindow                 string   `json:"metricWindow"`
	Concurrency                  int      `json:"concurrency"`
	ScheduleType                 string   `json:"scheduleType"`
	ScheduleTime                 string   `json:"scheduleTime"`
	Weekdays                     []int    `json:"weekdays"`
	CronExpr                     string   `json:"cronExpr"`
	Timezone                     string   `json:"timezone"`
	NotifyEnabled                bool     `json:"notifyEnabled"`
	NotifyChannelIDs             []uint   `json:"notifyChannelIds"`
	NotifyStatuses               []string `json:"notifyStatuses"`
	NotifyEmailAttachmentEnabled *bool    `json:"notifyEmailAttachmentEnabled"`
	NotifyEmailAttachmentFormat  *string  `json:"notifyEmailAttachmentFormat"`
	NotifyEmailReportEnabled     *bool    `json:"notifyEmailReportEnabled"`
	NotifyEmailReportStatuses    []string `json:"notifyEmailReportStatuses"`
	NotifyEmailReportScope       *string  `json:"notifyEmailReportScope"`
	NotifyEmailReceiverEmails    []string `json:"notifyEmailReceiverEmails"`
	Remark                       string   `json:"remark"`
}

type HostInspectionEmailRequest struct {
	Format         string   `json:"format"`
	ReportScope    string   `json:"reportScope,omitempty"`
	ChannelIDs     []uint   `json:"channelIds"`
	ReceiverEmails []string `json:"receiverEmails"`
	Subject        string   `json:"subject"`
	Body           string   `json:"body"`
	OperatorID     uint     `json:"-"`
	OperatorName   string   `json:"-"`
}

type HostInspectionEmailResultVO struct {
	ChannelSummary string `json:"channelSummary"`
	ReceiverCount  int    `json:"receiverCount"`
	Filename       string `json:"filename"`
	Format         string `json:"format"`
	Message        string `json:"message"`
}

type HostInspectionReportQuery struct {
	Page              int
	PageSize          int
	HostID            uint
	GroupID           uint
	GroupIDs          []uint
	Keyword           string
	Status            string
	RiskLevel         string
	ReportType        string
	CollectMode       string
	StartTime         *time.Time
	EndTime           *time.Time
	AccessibleHostIDs []uint
}

type HostInspectionBatchQuery struct {
	Page       int
	PageSize   int
	Keyword    string
	Status     string
	OperatorID uint
}

type HostInspectionScheduleQuery struct {
	Page      int
	PageSize  int
	Keyword   string
	Enabled   *bool
	Status    string
	CreatedBy uint
}

type HostInspectionReportListItemVO struct {
	Coverage             *HostInspectionCoverage `json:"coverage"`
	TemplateID           uint                    `json:"templateId"`
	TemplateVersion      int                     `json:"templateVersion"`
	TemplateName         string                  `json:"templateName"`
	TemplateSnapshotHash string                  `json:"templateSnapshotHash"`
	ID                   uint                    `json:"id"`
	ReportNo             string                  `json:"reportNo"`
	BatchID              uint                    `json:"batchId"`
	HostID               uint                    `json:"hostId"`
	HostName             string                  `json:"hostName"`
	HostIP               string                  `json:"hostIp"`
	GroupName            string                  `json:"groupName"`
	ReportType           string                  `json:"reportType"`
	CollectMode          string                  `json:"collectMode"`
	MetricWindow         string                  `json:"metricWindow"`
	Status               string                  `json:"status"`
	HealthScore          int                     `json:"-"`
	RiskLevel            string                  `json:"riskLevel"`
	Summary              string                  `json:"summary"`
	FindingTotal         int                     `json:"findingTotal"`
	CriticalCount        int                     `json:"criticalCount"`
	HighCount            int                     `json:"highCount"`
	WarningCount         int                     `json:"warningCount"`
	InfoCount            int                     `json:"infoCount"`
	DataSourceStatus     string                  `json:"dataSourceStatus"`
	OperatorName         string                  `json:"operatorName"`
	GeneratedAt          string                  `json:"generatedAt"`
	StartedAt            string                  `json:"startedAt"`
	FinishedAt           string                  `json:"finishedAt"`
	DurationMS           int64                   `json:"durationMs"`
	ErrorMessage         string                  `json:"errorMessage,omitempty"`
	RiskLevelExplanation string                  `json:"riskLevelExplanation"`
	CreatedAt            string                  `json:"createdAt"`
}

type HostInspectionFindingVO struct {
	ResourceKey  string `json:"resourceKey"`
	ID           uint   `json:"id"`
	Category     string `json:"category"`
	CheckKey     string `json:"checkKey"`
	Title        string `json:"title"`
	Severity     string `json:"severity"`
	Status       string `json:"status"`
	ScoreDeduct  int    `json:"-"`
	CurrentValue string `json:"currentValue"`
	Threshold    string `json:"threshold"`
	Evidence     any    `json:"evidence"`
	Suggestion   string `json:"suggestion"`
	Reason       string `json:"reason"`
	Impact       string `json:"impact"`
	Verify       string `json:"verify"`
	Source       string `json:"source"`
	CollectedAt  string `json:"collectedAt"`
	SortOrder    int    `json:"sortOrder"`
}

type HostInspectionDataSourceVO struct {
	Key          string `json:"key"`
	Name         string `json:"name"`
	Status       string `json:"status"`
	Time         string `json:"time"`
	UsedForScore bool   `json:"-"`
	Message      string `json:"message"`
}

type HostInspectionResourceItemVO struct {
	Key       string `json:"key"`
	Name      string `json:"name"`
	Value     any    `json:"value"`
	Unit      string `json:"unit"`
	Threshold string `json:"threshold"`
	Status    string `json:"status"`
}

type HostInspectionKeyValueVO struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Value any    `json:"value"`
}

type HostInspectionReportDetailVO struct {
	BasicInformation     []*HostInspectionKeyValueVO     `json:"basicInformation"`
	ProcessSnapshot      *HostInspectionProcessSnapshot  `json:"processSnapshot,omitempty"`
	AlertHistory         HostInspectionAlertHistory      `json:"alertHistory"`
	MonitoringSummary    HostInspectionMonitoringSummary `json:"monitoringSummary"`
	Followup             *HostInspectionRetryLink        `json:"followup,omitempty"`
	TemplateSnapshot     *HostInspectionTemplateSnapshot `json:"templateSnapshot,omitempty"`
	Checks               []HostInspectionCheckResult     `json:"checks"`
	Coverage             *HostInspectionCoverage         `json:"coverage"`
	Report               *HostInspectionReportListItemVO `json:"report"`
	Findings             []*HostInspectionFindingVO      `json:"findings"`
	Snapshot             any                             `json:"snapshot"`
	ResourceSummary      any                             `json:"resourceSummary"`
	DiskSummary          any                             `json:"diskSummary"`
	AgentSummary         any                             `json:"agentSummary"`
	NetworkSummary       any                             `json:"networkSummary"`
	ProcessSummary       any                             `json:"processSummary"`
	MetricSummary        any                             `json:"metricSummary"`
	AlertSummary         any                             `json:"alertSummary"`
	DataFreshness        any                             `json:"dataFreshness"`
	DataSources          []*HostInspectionDataSourceVO   `json:"dataSources"`
	ResourceItems        []*HostInspectionResourceItemVO `json:"resourceItems"`
	DiskItems            any                             `json:"diskItems"`
	NetworkPorts         any                             `json:"networkPorts"`
	ProcessItems         any                             `json:"processItems"`
	AgentItems           []*HostInspectionKeyValueVO     `json:"agentItems"`
	AlertItems           any                             `json:"alertItems"`
	RiskLevelExplanation string                          `json:"riskLevelExplanation"`
}

type HostInspectionBatchVO struct {
	Exceptions           []HostInspectionBatchExceptionVO `json:"exceptions"`
	Appendices           []string                         `json:"appendices"`
	AlertHistory         HostInspectionAlertHistory       `json:"alertHistory"`
	MonitoringSummary    HostInspectionMonitoringSummary  `json:"monitoringSummary"`
	Coverage             HostInspectionCoverage           `json:"coverage"`
	Followup             *HostInspectionRetryLink         `json:"followup,omitempty"`
	TemplateID           uint                             `json:"templateId"`
	TemplateVersion      int                              `json:"templateVersion"`
	TemplateName         string                           `json:"templateName"`
	TemplateSnapshotHash string                           `json:"templateSnapshotHash"`
	ID                   uint                             `json:"id"`
	BatchNo              string                           `json:"batchNo"`
	BatchName            string                           `json:"batchName"`
	SiteGatewayNames     []string                         `json:"siteGatewayNames,omitempty"`
	CollectMode          string                           `json:"collectMode"`
	MetricWindow         string                           `json:"metricWindow"`
	Status               string                           `json:"status"`
	TotalHosts           int                              `json:"totalHosts"`
	SuccessCount         int                              `json:"successCount"`
	FailedCount          int                              `json:"failedCount"`
	RunningCount         int                              `json:"runningCount"`
	SkippedCount         int                              `json:"skippedCount"`
	Concurrency          int                              `json:"concurrency"`
	OperatorName         string                           `json:"operatorName"`
	StartedAt            string                           `json:"startedAt"`
	FinishedAt           string                           `json:"finishedAt"`
	DurationMS           int64                            `json:"durationMs"`
	ErrorMessage         string                           `json:"errorMessage,omitempty"`
	CreatedAt            string                           `json:"createdAt"`
	Items                []*HostInspectionBatchItemVO     `json:"items"`
}

type HostInspectionBatchItemVO struct {
	OS                string                          `json:"os"`
	ProcessCount      *int                            `json:"processCount,omitempty"`
	ProcessComplete   bool                            `json:"processComplete"`
	EnabledRuleCount  int                             `json:"enabledRuleCount"`
	AlertHistory      HostInspectionAlertHistory      `json:"alertHistory"`
	MonitoringSummary HostInspectionMonitoringSummary `json:"monitoringSummary"`
	Coverage          *HostInspectionCoverage         `json:"coverage"`
	FindingTotal      int                             `json:"findingTotal"`
	CriticalCount     int                             `json:"criticalCount"`
	HighCount         int                             `json:"highCount"`
	WarningCount      int                             `json:"warningCount"`
	DataSourceStatus  string                          `json:"dataSourceStatus"`
	ConfidenceLevel   string                          `json:"confidenceLevel"`
	ID                uint                            `json:"id"`
	HostID            uint                            `json:"hostId"`
	ReportID          uint                            `json:"reportId"`
	HostName          string                          `json:"hostName"`
	HostIP            string                          `json:"hostIp"`
	SiteGatewayID     uint                            `json:"siteGatewayId,omitempty"`
	SiteGatewayName   string                          `json:"siteGatewayName,omitempty"`
	SiteGatewayRole   string                          `json:"siteGatewayRole,omitempty"`
	Status            string                          `json:"status"`
	HealthScore       int                             `json:"-"`
	RiskLevel         string                          `json:"riskLevel"`
	ErrorMessage      string                          `json:"errorMessage,omitempty"`
	StartedAt         string                          `json:"startedAt"`
	FinishedAt        string                          `json:"finishedAt"`
	DurationMS        int64                           `json:"durationMs"`
}

type HostInspectionBatchExceptionVO struct {
	HostID        uint   `json:"hostId"`
	ReportID      uint   `json:"reportId"`
	HostName      string `json:"hostName"`
	HostIP        string `json:"hostIp"`
	Title         string `json:"title"`
	MonitorObject string `json:"monitorObject"`
	CurrentValue  string `json:"currentValue"`
	Threshold     string `json:"threshold"`
	Status        string `json:"status"`
	Reason        string `json:"reason"`
}

type HostInspectionScheduleVO struct {
	TemplateID                   uint     `json:"templateId"`
	Categories                   []string `json:"categories"`
	ID                           uint     `json:"id"`
	Name                         string   `json:"name"`
	Enabled                      bool     `json:"enabled"`
	TargetType                   string   `json:"targetType"`
	HostIDs                      []uint   `json:"hostIds"`
	SiteGatewayIDs               []uint   `json:"siteGatewayIds"`
	SiteGatewayNames             []string `json:"siteGatewayNames"`
	IncludeGatewaySelf           bool     `json:"includeGatewaySelf"`
	HostCount                    int      `json:"hostCount"`
	CollectMode                  string   `json:"collectMode"`
	MetricWindow                 string   `json:"metricWindow"`
	Concurrency                  int      `json:"concurrency"`
	ScheduleType                 string   `json:"scheduleType"`
	ScheduleTime                 string   `json:"scheduleTime"`
	Weekdays                     []int    `json:"weekdays"`
	CronExpr                     string   `json:"cronExpr"`
	Timezone                     string   `json:"timezone"`
	OverlapPolicy                string   `json:"overlapPolicy"`
	NextRunAt                    string   `json:"nextRunAt"`
	LastRunAt                    string   `json:"lastRunAt"`
	LastBatchID                  uint     `json:"lastBatchId"`
	LastStatus                   string   `json:"lastStatus"`
	LastError                    string   `json:"lastError"`
	NotifyEnabled                bool     `json:"notifyEnabled"`
	NotifyChannelIDs             []uint   `json:"notifyChannelIds"`
	NotifyStatuses               []string `json:"notifyStatuses"`
	NotifyEmailAttachmentEnabled bool     `json:"notifyEmailAttachmentEnabled"`
	NotifyEmailAttachmentFormat  string   `json:"notifyEmailAttachmentFormat"`
	NotifyEmailReportEnabled     bool     `json:"notifyEmailReportEnabled"`
	NotifyEmailReportStatuses    []string `json:"notifyEmailReportStatuses"`
	NotifyEmailReportScope       string   `json:"notifyEmailReportScope"`
	NotifyEmailReceiverEmails    []string `json:"notifyEmailReceiverEmails"`
	LastNotifiedBatchID          uint     `json:"lastNotifiedBatchId"`
	LastNotifyStatus             string   `json:"lastNotifyStatus"`
	LastNotifyError              string   `json:"lastNotifyError"`
	Remark                       string   `json:"remark"`
	CreatedByName                string   `json:"createdByName"`
	CreatedAt                    string   `json:"createdAt"`
	UpdatedAt                    string   `json:"updatedAt"`
}

type HostInspectionBatchSummaryVO struct {
	AlertHistory           HostInspectionAlertHistory                `json:"alertHistory"`
	MonitoringSummary      HostInspectionMonitoringSummary           `json:"monitoringSummary"`
	Coverage               HostInspectionCoverage                    `json:"coverage"`
	ID                     uint                                      `json:"id"`
	BatchNo                string                                    `json:"batchNo"`
	BatchName              string                                    `json:"batchName"`
	SiteGatewayNames       []string                                  `json:"siteGatewayNames,omitempty"`
	CollectMode            string                                    `json:"collectMode"`
	MetricWindow           string                                    `json:"metricWindow"`
	Status                 string                                    `json:"status"`
	OperatorName           string                                    `json:"operatorName"`
	StartedAt              string                                    `json:"startedAt"`
	FinishedAt             string                                    `json:"finishedAt"`
	DurationMS             int64                                     `json:"durationMs"`
	TotalHosts             int                                       `json:"totalHosts"`
	SuccessHosts           int                                       `json:"successHosts"`
	PartialHosts           int                                       `json:"partialHosts"`
	FailedHosts            int                                       `json:"failedHosts"`
	TimeoutHosts           int                                       `json:"timeoutHosts"`
	CanceledHosts          int                                       `json:"canceledHosts"`
	UnfinishedHosts        int                                       `json:"unfinishedHosts"`
	SkippedHosts           int                                       `json:"skippedHosts"`
	EvaluatedHostCount     int                                       `json:"evaluatedHostCount"`
	ScoredHostCount        int                                       `json:"-"`
	AvgHealthScore         *float64                                  `json:"-"`
	MinHealthScore         *int                                      `json:"-"`
	MaxHealthScore         *int                                      `json:"-"`
	HighestRiskLevel       string                                    `json:"highestRiskLevel"`
	RiskHostCount          int                                       `json:"riskHostCount"`
	ActionableFindingTotal int                                       `json:"actionableFindingTotal"`
	CriticalCount          int                                       `json:"criticalCount"`
	HighCount              int                                       `json:"highCount"`
	WarningCount           int                                       `json:"warningCount"`
	DataSourcePartialHosts int                                       `json:"dataSourcePartialHosts"`
	DataSourceMissingHosts int                                       `json:"dataSourceMissingHosts"`
	Conclusion             string                                    `json:"conclusion"`
	Hosts                  []*HostInspectionHostSummaryVO            `json:"hosts"`
	PriorityFindings       []*HostInspectionPriorityFindingVO        `json:"priorityFindings"`
	CommonIssues           []*HostInspectionCommonIssueVO            `json:"commonIssues"`
	CategorySummaries      []*HostInspectionCategorySummaryVO        `json:"categorySummaries"`
	FailedItems            []*HostInspectionFailedItemVO             `json:"failedItems"`
	DataSourceRows         []*HostInspectionBatchDataSourceSummaryVO `json:"dataSourceRows"`
}

type HostInspectionHostSummaryVO struct {
	AlertHistory      HostInspectionAlertHistory      `json:"alertHistory"`
	MonitoringSummary HostInspectionMonitoringSummary `json:"monitoringSummary"`
	Coverage          *HostInspectionCoverage         `json:"coverage"`
	HostID            uint                            `json:"hostId"`
	ReportID          uint                            `json:"reportId"`
	HostName          string                          `json:"hostName"`
	HostIP            string                          `json:"hostIp"`
	SiteGatewayID     uint                            `json:"siteGatewayId,omitempty"`
	SiteGatewayName   string                          `json:"siteGatewayName,omitempty"`
	SiteGatewayRole   string                          `json:"siteGatewayRole,omitempty"`
	Status            string                          `json:"status"`
	HealthScore       *int                            `json:"-"`
	RiskLevel         string                          `json:"riskLevel"`
	CriticalCount     int                             `json:"criticalCount"`
	HighCount         int                             `json:"highCount"`
	WarningCount      int                             `json:"warningCount"`
	DataSourceStatus  string                          `json:"dataSourceStatus"`
	MainIssues        []string                        `json:"mainIssues"`
	ErrorMessage      string                          `json:"errorMessage,omitempty"`
}

type HostInspectionPriorityFindingVO struct {
	HostID       uint   `json:"hostId"`
	HostName     string `json:"hostName"`
	HostIP       string `json:"hostIp"`
	HealthScore  int    `json:"-"`
	Severity     string `json:"severity"`
	Category     string `json:"category"`
	CheckKey     string `json:"checkKey"`
	Title        string `json:"title"`
	CurrentValue string `json:"currentValue"`
	Threshold    string `json:"threshold"`
	Suggestion   string `json:"suggestion"`
	ScoreDeduct  int    `json:"-"`
	SortOrder    int    `json:"sortOrder"`
	FindingID    uint   `json:"findingId"`
}

type HostInspectionCommonIssueVO struct {
	CheckKey     string   `json:"checkKey"`
	Category     string   `json:"category"`
	Title        string   `json:"title"`
	Severity     string   `json:"severity"`
	HostCount    int      `json:"hostCount"`
	FindingCount int      `json:"findingCount"`
	HostExamples []string `json:"hostExamples"`
	Suggestion   string   `json:"suggestion"`
}

type HostInspectionCategorySummaryVO struct {
	Category      string   `json:"category"`
	CategoryName  string   `json:"categoryName"`
	CriticalCount int      `json:"criticalCount"`
	HighCount     int      `json:"highCount"`
	WarningCount  int      `json:"warningCount"`
	AffectedHosts int      `json:"affectedHosts"`
	Examples      []string `json:"examples"`
	Summary       string   `json:"summary"`
}

type HostInspectionFailedItemVO struct {
	HostID       uint   `json:"hostId"`
	HostName     string `json:"hostName"`
	HostIP       string `json:"hostIp"`
	Status       string `json:"status"`
	ReportID     uint   `json:"reportId"`
	ErrorMessage string `json:"errorMessage"`
}

type HostInspectionBatchDataSourceSummaryVO struct {
	Status string `json:"status"`
	Count  int    `json:"count"`
	Remark string `json:"remark"`
}
