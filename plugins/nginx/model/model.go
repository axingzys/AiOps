// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy of
// this software and associated documentation files (the "Software"), to deal in
// the Software without restriction, including without limitation the rights to
// use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of
// the Software, and to permit persons to whom the Software is furnished to do so,
// subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS
// FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR
// COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER
// IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN
// CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.

package model

import (
	"time"
)

// ============== Source Types ==============

// NginxSourceType Nginx 数据源类型
type NginxSourceType string

const (
	SourceTypeHost       NginxSourceType = "host"        // 主机上的 Nginx
	SourceTypeK8sIngress NginxSourceType = "k8s_ingress" // K8s Ingress-Nginx
)

// LogFormat 日志格式类型
type LogFormat string

const (
	LogFormatCombined LogFormat = "combined" // 标准 combined 格式
	LogFormatJSON     LogFormat = "json"     // JSON 格式
	LogFormatCustom   LogFormat = "custom"   // 自定义格式
)

// NginxSource Nginx 数据源配置
type NginxSource struct {
	ID          uint            `gorm:"primarykey" json:"id"`
	Name        string          `gorm:"type:varchar(100);not null" json:"name"`
	Type        NginxSourceType `gorm:"type:varchar(20);not null" json:"type"`
	Description string          `gorm:"type:varchar(500)" json:"description"`
	Status      int             `gorm:"type:tinyint;default:1" json:"status"`

	// 主机类型配置
	HostID    *uint  `gorm:"index" json:"hostId"`
	LogPath   string `gorm:"type:varchar(500)" json:"logPath"`
	LogFormat string `gorm:"type:varchar(50);default:'combined'" json:"logFormat"`

	// K8s Ingress 类型配置
	ClusterID        *uint  `gorm:"index" json:"clusterId"`
	Namespace        string `gorm:"type:varchar(100)" json:"namespace"`
	IngressName      string `gorm:"type:varchar(100)" json:"ingressName"`
	K8sPodSelector   string `gorm:"type:varchar(200)" json:"k8sPodSelector"`   // Pod 标签选择器
	K8sContainerName string `gorm:"type:varchar(100)" json:"k8sContainerName"` // 容器名称

	// 高级配置
	LogFormatConfig       string `gorm:"type:text" json:"logFormatConfig"`                                     // 自定义日志格式配置
	ParserConfigID        *uint  `gorm:"index" json:"parserConfigId,omitempty"`                                // 当前启用的解析规则版本
	GeoEnabled            bool   `gorm:"type:tinyint;default:1" json:"geoEnabled"`                             // 是否启用地理位置解析
	SessionEnabled        bool   `gorm:"type:tinyint;default:0" json:"sessionEnabled"`                         // 是否启用会话跟踪
	SessionTimeoutMinutes int    `gorm:"type:int;default:30" json:"sessionTimeoutMinutes"`                     // 会话超时时间
	VisitorKeyStrategy    string `gorm:"type:varchar(30);default:'ip_ua'" json:"visitorKeyStrategy,omitempty"` // 访客识别策略
	VisitorKeyHeader      string `gorm:"type:varchar(100)" json:"visitorKeyHeader,omitempty"`                  // Header 访客键名称（需日志格式采集该字段）
	VisitorKeyCookie      string `gorm:"type:varchar(100)" json:"visitorKeyCookie,omitempty"`                  // Cookie 访客键名称（需日志格式采集 Cookie）
	RealIPEnabled         bool   `gorm:"type:tinyint;default:1" json:"realIpEnabled"`                          // 是否按代理/CDN Header 提取真实 IP
	RealIPHeaderPriority  string `gorm:"type:varchar(500)" json:"realIpHeaderPriority"`                        // 真实 IP Header 优先级，逗号分隔
	RealIPXFFMode         string `gorm:"type:varchar(30);default:'first_untrusted'" json:"realIpXffMode"`      // XFF 提取模式：first/first_untrusted
	TrustedProxyCIDRs     string `gorm:"type:text" json:"trustedProxyCidrs"`                                   // 可信代理 CIDR，逗号或换行分隔
	MaskIPEnabled         bool   `gorm:"type:tinyint;default:0" json:"maskIpEnabled"`                          // 查询展示时是否脱敏 IP
	MaskQueryEnabled      bool   `gorm:"type:tinyint;default:0" json:"maskQueryEnabled"`                       // 查询展示时是否脱敏 URI/Referer 参数
	SensitiveQueryKeys    string `gorm:"type:varchar(500)" json:"sensitiveQueryKeys"`                          // 需要脱敏的参数名，逗号分隔

	// 通用配置
	CollectInterval              int        `gorm:"type:int;default:60" json:"collectInterval"`
	RetentionDays                int        `gorm:"type:int;default:30" json:"retentionDays"`
	SecurityRetentionDays        int        `gorm:"type:int;not null;default:30" json:"securityRetentionDays"`
	SecurityHighRetentionDays    int        `gorm:"type:int;not null;default:90" json:"securityHighRetentionDays"`
	SessionRetentionDays         int        `gorm:"type:int;not null;default:14" json:"sessionRetentionDays"`
	HourlyRetentionDays          int        `gorm:"type:int;not null;default:90" json:"hourlyRetentionDays"`
	DailyRetentionDays           int        `gorm:"type:int;not null;default:180" json:"dailyRetentionDays"`
	TaskRetentionDays            int        `gorm:"type:int;not null;default:90" json:"taskRetentionDays"`
	ParseFailureRetentionDays    int        `gorm:"type:int;not null;default:0" json:"-"`
	RetentionAutoCleanupEnabled  bool       `gorm:"type:tinyint;default:0" json:"retentionAutoCleanupEnabled"`
	RetentionCleanupIntervalHour int        `gorm:"type:int;default:24" json:"retentionCleanupIntervalHour"`
	ExcludeAgentLogSuccess       bool       `gorm:"default:false;not null" json:"excludeAgentLogSuccess"`
	LastRetentionCleanupAt       *time.Time `gorm:"type:datetime" json:"lastRetentionCleanupAt,omitempty"`
	NextRetentionCleanupAt       *time.Time `gorm:"type:datetime;index" json:"nextRetentionCleanupAt,omitempty"`

	// 采集状态
	LastCollectAt   *time.Time `gorm:"type:datetime" json:"lastCollectAt"`
	LastCollectLogs int64      `gorm:"type:bigint;default:0" json:"lastCollectLogs"`
	LastError       string     `gorm:"type:varchar(500)" json:"lastError"`

	// 文件偏移量追踪（用于增量采集大文件）
	LastFileSize   int64  `gorm:"type:bigint;default:0" json:"lastFileSize"`   // 上次采集时文件大小
	LastFileOffset int64  `gorm:"type:bigint;default:0" json:"lastFileOffset"` // 上次读取的字节偏移量
	LastFileInode  uint64 `gorm:"type:bigint;default:0" json:"lastFileInode"`  // 文件inode（检测日志轮转）

	CreatedAt time.Time  `json:"createdAt"`
	UpdatedAt time.Time  `json:"updatedAt"`
	DeletedAt *time.Time `gorm:"index" json:"deletedAt,omitempty"`
}

func (NginxSource) TableName() string {
	return "nginx_sources"
}

// NginxParserConfig stores versioned parser settings for one source.
type NginxParserConfig struct {
	ID          uint       `gorm:"primarykey" json:"id"`
	SourceID    uint       `gorm:"index:idx_nginx_parser_source_version,priority:1;not null" json:"sourceId"`
	Name        string     `gorm:"type:varchar(100);not null" json:"name"`
	ParserType  string     `gorm:"type:varchar(30);not null;default:'combined'" json:"parserType"`
	FormatText  string     `gorm:"type:text" json:"formatText"`
	JSONMapping string     `gorm:"type:text" json:"jsonMapping"`
	Version     int        `gorm:"type:int;index:idx_nginx_parser_source_version,priority:2;not null;default:1" json:"version"`
	Enabled     bool       `gorm:"type:tinyint;default:0;index" json:"enabled"`
	TestLine    string     `gorm:"type:text" json:"testLine"`
	TestStatus  string     `gorm:"type:varchar(30)" json:"testStatus"`
	TestError   string     `gorm:"type:varchar(1000)" json:"testError"`
	LastTestAt  *time.Time `gorm:"type:datetime" json:"lastTestAt,omitempty"`
	CreatedBy   uint       `gorm:"index" json:"createdBy"`
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
}

func (NginxParserConfig) TableName() string {
	return "nginx_parser_configs"
}

// NginxParseFailureSample stores failed parse lines so operators can replay them after parser fixes.
type NginxParseFailureSample struct {
	ID                     uint64     `gorm:"primarykey" json:"id"`
	SourceID               uint       `gorm:"index:idx_nginx_parse_failure_source_status,priority:1;index:idx_nginx_parse_failure_source_created,priority:1;not null" json:"sourceId"`
	CollectBatchID         uint64     `gorm:"index" json:"collectBatchId"`
	ParserConfigID         *uint      `gorm:"index" json:"parserConfigId,omitempty"`
	ParserConfigVersion    int        `gorm:"type:int;default:0" json:"parserConfigVersion"`
	FilePath               string     `gorm:"type:varchar(500)" json:"filePath"`
	FileInode              uint64     `gorm:"type:bigint;default:0" json:"fileInode"`
	LineOffset             int64      `gorm:"type:bigint;default:0" json:"lineOffset"`
	LineHash               string     `gorm:"type:char(64);index" json:"lineHash"`
	RawLine                string     `gorm:"type:text" json:"rawLine"`
	FailureReason          string     `gorm:"type:varchar(1000)" json:"failureReason"`
	Status                 string     `gorm:"type:varchar(30);index:idx_nginx_parse_failure_source_status,priority:2;default:'open'" json:"status"`
	ResolvedParserConfigID *uint      `gorm:"index" json:"resolvedParserConfigId,omitempty"`
	ResolvedAt             *time.Time `gorm:"type:datetime" json:"resolvedAt,omitempty"`
	CreatedAt              time.Time  `gorm:"index:idx_nginx_parse_failure_source_created,priority:2" json:"createdAt"`
	UpdatedAt              time.Time  `json:"updatedAt"`
}

func (NginxParseFailureSample) TableName() string {
	return "nginx_parse_failure_samples"
}

// NginxExportAudit records access log and report export operations.
type NginxExportAudit struct {
	ID            uint64     `gorm:"primarykey" json:"id"`
	SourceID      uint       `gorm:"index" json:"sourceId"`
	UserID        uint       `gorm:"index" json:"userId"`
	Username      string     `gorm:"type:varchar(100)" json:"username"`
	ExportType    string     `gorm:"type:varchar(30);index;not null" json:"exportType"`
	Format        string     `gorm:"type:varchar(20);not null" json:"format"`
	RawExport     bool       `gorm:"type:tinyint;default:0;index" json:"rawExport"`
	MaskedExport  bool       `gorm:"type:tinyint;default:1" json:"maskedExport"`
	FilterSummary string     `gorm:"type:text" json:"filterSummary"`
	RowCount      int64      `gorm:"type:bigint;default:0" json:"rowCount"`
	Status        string     `gorm:"type:varchar(30);index;not null" json:"status"`
	ErrorMessage  string     `gorm:"type:varchar(1000)" json:"errorMessage"`
	StartedAt     time.Time  `gorm:"index;not null" json:"startedAt"`
	FinishedAt    *time.Time `gorm:"type:datetime" json:"finishedAt,omitempty"`
	ExpiresAt     *time.Time `gorm:"type:datetime;index" json:"expiresAt,omitempty"`
	CreatedAt     time.Time  `json:"createdAt"`
}

func (NginxExportAudit) TableName() string {
	return "nginx_export_audits"
}

// NginxAlertRule stores Nginx metric alert rules and uses monitor alert channels for dispatch.
type NginxAlertRule struct {
	ID              uint       `gorm:"primarykey" json:"id"`
	Name            string     `gorm:"type:varchar(120);not null" json:"name"`
	SourceID        *uint      `gorm:"index" json:"sourceId,omitempty"`
	Metric          string     `gorm:"type:varchar(50);index;not null" json:"metric"`
	Operator        string     `gorm:"type:varchar(10);not null;default:'>'" json:"operator"`
	Threshold       float64    `gorm:"type:double;not null" json:"threshold"`
	WindowMinutes   int        `gorm:"type:int;default:5" json:"windowMinutes"`
	CooldownMinutes int        `gorm:"type:int;default:0" json:"cooldownMinutes"`
	Severity        string     `gorm:"type:varchar(20);default:'warning'" json:"severity"`
	Enabled         bool       `gorm:"type:tinyint;default:1;index" json:"enabled"`
	ChannelIDs      string     `gorm:"type:varchar(500)" json:"channelIds"` // comma-separated monitor alert channel ids
	SilencedUntil   *time.Time `gorm:"type:datetime;index" json:"silencedUntil,omitempty"`
	LastValue       *float64   `gorm:"type:double" json:"lastValue,omitempty"`
	LastTriggeredAt *time.Time `gorm:"type:datetime;index" json:"lastTriggeredAt,omitempty"`
	LastEvaluatedAt *time.Time `gorm:"type:datetime;index" json:"lastEvaluatedAt,omitempty"`
	LastError       string     `gorm:"type:varchar(1000)" json:"lastError"`
	CreatedAt       time.Time  `json:"createdAt"`
	UpdatedAt       time.Time  `json:"updatedAt"`
}

func (NginxAlertRule) TableName() string {
	return "nginx_alert_rules"
}

// NginxSecurityActionRule stores operator decisions for security analysis.
type NginxSecurityActionRule struct {
	ID        uint64     `gorm:"primarykey" json:"id"`
	SourceID  *uint      `gorm:"index" json:"sourceId,omitempty"`
	Action    string     `gorm:"type:varchar(30);index;not null" json:"action"` // ignore / blacklist
	Scope     string     `gorm:"type:varchar(30);index;not null" json:"scope"`  // ip / uri / feature
	Value     string     `gorm:"type:varchar(500);index;not null" json:"value"`
	Reason    string     `gorm:"type:varchar(500)" json:"reason"`
	Enabled   bool       `gorm:"type:tinyint;default:1;index" json:"enabled"`
	ExpiresAt *time.Time `gorm:"type:datetime;index" json:"expiresAt,omitempty"`
	CreatedBy uint       `gorm:"index" json:"createdBy"`
	CreatedAt time.Time  `json:"createdAt"`
	UpdatedAt time.Time  `json:"updatedAt"`
}

func (NginxSecurityActionRule) TableName() string {
	return "nginx_security_action_rules"
}

// NginxSecurityActionExecution records manual or external security action dispatch attempts.
type NginxSecurityActionExecution struct {
	ID           uint64     `gorm:"primarykey" json:"id"`
	RuleID       uint64     `gorm:"index" json:"ruleId"`
	SourceID     *uint      `gorm:"index" json:"sourceId,omitempty"`
	Action       string     `gorm:"type:varchar(30);index;not null" json:"action"`
	Scope        string     `gorm:"type:varchar(30);index;not null" json:"scope"`
	Value        string     `gorm:"type:varchar(500);index;not null" json:"value"`
	Provider     string     `gorm:"type:varchar(80);index;not null" json:"provider"`
	Mode         string     `gorm:"type:varchar(30);index;not null" json:"mode"` // manual / webhook / waf / firewall
	DryRun       bool       `gorm:"type:tinyint;default:1" json:"dryRun"`
	Status       string     `gorm:"type:varchar(30);index;not null" json:"status"`
	RequestBody  string     `gorm:"type:text" json:"requestBody"`
	ResponseBody string     `gorm:"type:text" json:"responseBody"`
	ErrorMessage string     `gorm:"type:varchar(1000)" json:"errorMessage"`
	ExecutedBy   uint       `gorm:"index" json:"executedBy"`
	StartedAt    time.Time  `gorm:"type:datetime;index;not null" json:"startedAt"`
	FinishedAt   *time.Time `gorm:"type:datetime" json:"finishedAt,omitempty"`
	CreatedAt    time.Time  `json:"createdAt"`
}

func (NginxSecurityActionExecution) TableName() string {
	return "nginx_security_action_executions"
}

// NginxImportAudit records uploaded, server-path, and URL-based log imports.
type NginxImportAudit struct {
	ID             uint64     `gorm:"primarykey" json:"id"`
	SourceID       uint       `gorm:"index:idx_nginx_import_source_started,priority:1;not null" json:"sourceId"`
	UserID         uint       `gorm:"index" json:"userId"`
	ImportType     string     `gorm:"type:varchar(30);index;not null" json:"importType"`
	FilePath       string     `gorm:"type:varchar(1000)" json:"filePath"`
	FileSize       int64      `gorm:"type:bigint;default:0" json:"fileSize"`
	FileHash       string     `gorm:"type:char(64);index" json:"fileHash"`
	DryRun         bool       `gorm:"type:tinyint;default:0;index" json:"dryRun"`
	Status         string     `gorm:"type:varchar(30);index;not null" json:"status"`
	CollectBatchID uint64     `gorm:"index" json:"collectBatchId"`
	LineTotal      int64      `gorm:"type:bigint;default:0" json:"lineTotal"`
	LineParsed     int64      `gorm:"type:bigint;default:0" json:"lineParsed"`
	LineInserted   int64      `gorm:"type:bigint;default:0" json:"lineInserted"`
	LineDuplicate  int64      `gorm:"type:bigint;default:0" json:"lineDuplicate"`
	LineFailed     int64      `gorm:"type:bigint;default:0" json:"lineFailed"`
	ErrorMessage   string     `gorm:"type:varchar(1000)" json:"errorMessage"`
	StartedAt      time.Time  `gorm:"index:idx_nginx_import_source_started,priority:2;not null" json:"startedAt"`
	FinishedAt     *time.Time `gorm:"type:datetime" json:"finishedAt,omitempty"`
	CreatedAt      time.Time  `json:"createdAt"`
}

func (NginxImportAudit) TableName() string {
	return "nginx_import_audits"
}

// NginxPolicyChangeAudit records source policy changes that affect privacy, retention, and visitor semantics.
type NginxPolicyChangeAudit struct {
	ID        uint64    `gorm:"primarykey" json:"id"`
	SourceID  uint      `gorm:"index:idx_nginx_policy_source_created,priority:1;not null" json:"sourceId"`
	UserID    uint      `gorm:"index" json:"userId"`
	Action    string    `gorm:"type:varchar(30);index;not null" json:"action"`
	Field     string    `gorm:"type:varchar(100);index;not null" json:"field"`
	Before    string    `gorm:"type:text" json:"before"`
	After     string    `gorm:"type:text" json:"after"`
	CreatedAt time.Time `gorm:"index:idx_nginx_policy_source_created,priority:2" json:"createdAt"`
}

func (NginxPolicyChangeAudit) TableName() string {
	return "nginx_policy_change_audits"
}

// NginxReportSubscription stores scheduled daily/weekly report push settings.
type NginxReportSubscription struct {
	ID                  uint       `gorm:"primarykey" json:"id"`
	Name                string     `gorm:"type:varchar(120);not null" json:"name"`
	SourceID            uint       `gorm:"index;not null" json:"sourceId"`
	Period              string     `gorm:"type:varchar(20);default:'daily'" json:"period"`
	SendTime            string     `gorm:"type:varchar(10);default:'09:00'" json:"sendTime"`
	ChannelIDs          string     `gorm:"type:varchar(500)" json:"channelIds"`
	AttachmentFormats   string     `gorm:"type:varchar(100);default:'txt,csv'" json:"attachmentFormats"`
	RetryEnabled        bool       `gorm:"type:tinyint;default:1" json:"retryEnabled"`
	MaxRetryCount       int        `gorm:"type:int;default:3" json:"maxRetryCount"`
	RetryBackoffMinutes int        `gorm:"type:int;default:5" json:"retryBackoffMinutes"`
	Enabled             bool       `gorm:"type:tinyint;default:1;index" json:"enabled"`
	LastRunAt           *time.Time `gorm:"type:datetime;index" json:"lastRunAt,omitempty"`
	NextRunAt           *time.Time `gorm:"type:datetime;index" json:"nextRunAt,omitempty"`
	LastStatus          string     `gorm:"type:varchar(30)" json:"lastStatus"`
	LastError           string     `gorm:"type:varchar(1000)" json:"lastError"`
	CreatedBy           uint       `gorm:"index" json:"createdBy"`
	CreatedAt           time.Time  `json:"createdAt"`
	UpdatedAt           time.Time  `json:"updatedAt"`
}

func (NginxReportSubscription) TableName() string {
	return "nginx_report_subscriptions"
}

// NginxReportTask records one report generation or push attempt.
type NginxReportTask struct {
	ID                uint64     `gorm:"primarykey" json:"id"`
	SubscriptionID    uint       `gorm:"index" json:"subscriptionId"`
	SourceID          uint       `gorm:"index" json:"sourceId"`
	Period            string     `gorm:"type:varchar(20)" json:"period"`
	ReportDate        time.Time  `gorm:"type:date;index" json:"reportDate"`
	Status            string     `gorm:"type:varchar(30);index;not null" json:"status"`
	ChannelSummary    string     `gorm:"type:varchar(500)" json:"channelSummary"`
	ErrorMessage      string     `gorm:"type:varchar(1000)" json:"errorMessage"`
	Summary           string     `gorm:"type:text" json:"summary"`
	AttachmentFormats string     `gorm:"type:varchar(100)" json:"attachmentFormats"`
	RetryOfTaskID     uint64     `gorm:"index" json:"retryOfTaskId"`
	RetryCount        int        `gorm:"type:int;default:0" json:"retryCount"`
	NextRetryAt       *time.Time `gorm:"type:datetime;index" json:"nextRetryAt,omitempty"`
	StartedAt         time.Time  `gorm:"index;not null" json:"startedAt"`
	FinishedAt        *time.Time `gorm:"type:datetime" json:"finishedAt,omitempty"`
	CreatedAt         time.Time  `json:"createdAt"`
}

func (NginxReportTask) TableName() string {
	return "nginx_report_tasks"
}

// NginxReportSubscriptionAudit records report subscription changes.
type NginxReportSubscriptionAudit struct {
	ID             uint64    `gorm:"primarykey" json:"id"`
	SubscriptionID uint      `gorm:"index" json:"subscriptionId"`
	SourceID       uint      `gorm:"index" json:"sourceId"`
	Action         string    `gorm:"type:varchar(30);index;not null" json:"action"`
	UserID         uint      `gorm:"index" json:"userId"`
	Before         string    `gorm:"type:text" json:"before"`
	After          string    `gorm:"type:text" json:"after"`
	CreatedAt      time.Time `json:"createdAt"`
}

func (NginxReportSubscriptionAudit) TableName() string {
	return "nginx_report_subscription_audits"
}

// NginxCollectBatch records one collect attempt for a source.
type NginxCollectBatch struct {
	ID            uint64     `gorm:"primarykey" json:"id"`
	SourceID      uint       `gorm:"index:idx_nginx_batch_source_started,priority:1;not null" json:"sourceId"`
	TriggerType   string     `gorm:"type:varchar(30);not null" json:"triggerType"`
	Status        string     `gorm:"type:varchar(30);index;not null" json:"status"`
	FilePath      string     `gorm:"type:varchar(500);not null" json:"filePath"`
	FileInode     uint64     `gorm:"type:bigint;default:0" json:"fileInode"`
	FileSize      int64      `gorm:"type:bigint;default:0" json:"fileSize"`
	OffsetStart   int64      `gorm:"type:bigint;default:0" json:"offsetStart"`
	OffsetEnd     int64      `gorm:"type:bigint;default:0" json:"offsetEnd"`
	BytesRead     int64      `gorm:"type:bigint;default:0" json:"bytesRead"`
	LineTotal     int64      `gorm:"type:bigint;default:0" json:"lineTotal"`
	LineParsed    int64      `gorm:"type:bigint;default:0" json:"lineParsed"`
	LineInserted  int64      `gorm:"type:bigint;default:0" json:"lineInserted"`
	LineDuplicate int64      `gorm:"type:bigint;default:0" json:"lineDuplicate"`
	LineFailed    int64      `gorm:"type:bigint;default:0" json:"lineFailed"`
	ErrorMessage  string     `gorm:"type:varchar(1000)" json:"errorMessage"`
	StartedAt     time.Time  `gorm:"index:idx_nginx_batch_source_started,priority:2;not null" json:"startedAt"`
	FinishedAt    *time.Time `gorm:"type:datetime" json:"finishedAt,omitempty"`
	CreatedAt     time.Time  `json:"createdAt"`
	UpdatedAt     time.Time  `json:"updatedAt"`
}

func (NginxCollectBatch) TableName() string {
	return "nginx_collect_batches"
}

// NginxRetentionCleanupAudit records manual and automatic data retention cleanup executions.
type NginxRetentionCleanupAudit struct {
	ID             uint64     `gorm:"primarykey" json:"id"`
	SourceID       uint       `gorm:"index:idx_nginx_retention_audit_source_started,priority:1;not null" json:"sourceId"`
	Mode           string     `gorm:"type:varchar(30);index;not null" json:"mode"` // manual / auto
	CollectBatchID uint64     `gorm:"index" json:"collectBatchId"`
	RetentionDays  int        `gorm:"type:int;default:0" json:"retentionDays"`
	DetailCutoff   time.Time  `gorm:"type:datetime" json:"detailCutoff"`
	HourlyCutoff   time.Time  `gorm:"type:datetime" json:"hourlyCutoff"`
	TaskCutoff     time.Time  `gorm:"type:datetime" json:"taskCutoff"`
	RowsMatched    int64      `gorm:"type:bigint;default:0" json:"rowsMatched"`
	RowsDeleted    int64      `gorm:"type:bigint;default:0" json:"rowsDeleted"`
	Status         string     `gorm:"type:varchar(30);index;not null" json:"status"`
	ErrorMessage   string     `gorm:"type:varchar(1000)" json:"errorMessage"`
	StartedAt      time.Time  `gorm:"index:idx_nginx_retention_audit_source_started,priority:2;not null" json:"startedAt"`
	FinishedAt     *time.Time `gorm:"type:datetime" json:"finishedAt,omitempty"`
	CreatedAt      time.Time  `json:"createdAt"`
}

func (NginxRetentionCleanupAudit) TableName() string {
	return "nginx_retention_cleanup_audits"
}

// NginxCollectLock prevents concurrent collection of one source across instances.
type NginxCollectLock struct {
	SourceID    uint      `gorm:"primarykey" json:"sourceId"`
	LockOwner   string    `gorm:"type:varchar(100);not null" json:"lockOwner"`
	LockedAt    time.Time `gorm:"type:datetime;not null" json:"lockedAt"`
	ExpiresAt   time.Time `gorm:"type:datetime;index;not null" json:"expiresAt"`
	HeartbeatAt time.Time `gorm:"type:datetime" json:"heartbeatAt"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

func (NginxCollectLock) TableName() string {
	return "nginx_collect_locks"
}

// NginxCollectCheckpoint stores file-level collection progress.
type NginxCollectCheckpoint struct {
	ID                 uint64     `gorm:"primarykey" json:"id"`
	SourceID           uint       `gorm:"uniqueIndex:idx_nginx_checkpoint_source_hash_path_hash,priority:1;not null" json:"sourceId"`
	SourceIdentity     string     `gorm:"type:varchar(300);not null" json:"sourceIdentity"`
	FilePath           string     `gorm:"type:varchar(500);not null" json:"filePath"`
	SourceIdentityHash string     `gorm:"type:char(64);uniqueIndex:idx_nginx_checkpoint_source_hash_path_hash,priority:2" json:"sourceIdentityHash"`
	FilePathHash       string     `gorm:"type:char(64);uniqueIndex:idx_nginx_checkpoint_source_hash_path_hash,priority:3" json:"filePathHash"`
	FileInode          uint64     `gorm:"type:bigint;default:0" json:"fileInode"`
	FileSize           int64      `gorm:"type:bigint;default:0" json:"fileSize"`
	LastOffset         int64      `gorm:"type:bigint;default:0" json:"lastOffset"`
	LastLineHash       string     `gorm:"type:varchar(64)" json:"lastLineHash"`
	LastCollectAt      *time.Time `gorm:"type:datetime" json:"lastCollectAt,omitempty"`
	CreatedAt          time.Time  `json:"createdAt"`
	UpdatedAt          time.Time  `json:"updatedAt"`
}

func (NginxCollectCheckpoint) TableName() string {
	return "nginx_collect_checkpoints"
}

// NginxSourceHealth keeps the latest collection health snapshot for one source.
type NginxSourceHealth struct {
	ID                  uint       `gorm:"primarykey" json:"id"`
	SourceID            uint       `gorm:"uniqueIndex;not null" json:"sourceId"`
	Status              string     `gorm:"type:varchar(30);index;not null" json:"status"`
	LastBatchID         uint64     `gorm:"index" json:"lastBatchId"`
	LastCollectAt       *time.Time `gorm:"type:datetime" json:"lastCollectAt,omitempty"`
	LastSuccessAt       *time.Time `gorm:"type:datetime" json:"lastSuccessAt,omitempty"`
	LastFailureAt       *time.Time `gorm:"type:datetime" json:"lastFailureAt,omitempty"`
	ConsecutiveFailures int        `gorm:"type:int;default:0" json:"consecutiveFailures"`
	LastBytesRead       int64      `gorm:"type:bigint;default:0" json:"lastBytesRead"`
	LastLineTotal       int64      `gorm:"type:bigint;default:0" json:"lastLineTotal"`
	LastLineParsed      int64      `gorm:"type:bigint;default:0" json:"lastLineParsed"`
	LastLineInserted    int64      `gorm:"type:bigint;default:0" json:"lastLineInserted"`
	LastLineDuplicate   int64      `gorm:"type:bigint;default:0" json:"lastLineDuplicate"`
	LastLineFailed      int64      `gorm:"type:bigint;default:0" json:"lastLineFailed"`
	CurrentOffset       int64      `gorm:"type:bigint;default:0" json:"currentOffset"`
	CurrentInode        uint64     `gorm:"type:bigint;default:0" json:"currentInode"`
	LogFileSize         int64      `gorm:"type:bigint;default:0" json:"logFileSize"`
	CollectDelaySeconds int64      `gorm:"type:bigint;default:0" json:"collectDelaySeconds"`
	ParseFailureRate    float64    `gorm:"type:decimal(8,4);default:0" json:"parseFailureRate"`
	LastError           string     `gorm:"type:varchar(1000)" json:"lastError"`
	CreatedAt           time.Time  `json:"createdAt"`
	UpdatedAt           time.Time  `json:"updatedAt"`
}

func (NginxSourceHealth) TableName() string {
	return "nginx_source_health"
}

// ============== Dimension Tables ==============

// NginxDimIP IP 维度表 (含地理位置信息)
type NginxDimIP struct {
	ID        uint64 `gorm:"primarykey" json:"id"`
	IPAddress string `gorm:"type:varchar(50);uniqueIndex;not null" json:"ipAddress"`
	Country   string `gorm:"type:varchar(50)" json:"country"`
	Province  string `gorm:"type:varchar(50)" json:"province"`
	City      string `gorm:"type:varchar(50)" json:"city"`
	ISP       string `gorm:"type:varchar(100)" json:"isp"`
	IsBot     bool   `gorm:"type:tinyint;default:0" json:"isBot"`

	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (NginxDimIP) TableName() string {
	return "nginx_dim_ip"
}

// NginxDimURL URL 维度表
type NginxDimURL struct {
	ID            uint64 `gorm:"primarykey" json:"id"`
	URLHash       string `gorm:"type:varchar(64);uniqueIndex;not null" json:"urlHash"`
	URLPath       string `gorm:"type:varchar(2000)" json:"urlPath"`
	URLNormalized string `gorm:"type:varchar(500);index" json:"urlNormalized"` // 去除参数的规范化路径
	Host          string `gorm:"type:varchar(255);index" json:"host"`

	CreatedAt time.Time `json:"createdAt"`
}

func (NginxDimURL) TableName() string {
	return "nginx_dim_url"
}

// NginxDimReferer Referer 维度表
type NginxDimReferer struct {
	ID            uint64 `gorm:"primarykey" json:"id"`
	RefererHash   string `gorm:"type:varchar(64);uniqueIndex;not null" json:"refererHash"`
	RefererURL    string `gorm:"type:varchar(2000)" json:"refererUrl"`
	RefererDomain string `gorm:"type:varchar(255);index" json:"refererDomain"`
	RefererType   string `gorm:"type:varchar(20)" json:"refererType"` // direct, search, social, other

	CreatedAt time.Time `json:"createdAt"`
}

func (NginxDimReferer) TableName() string {
	return "nginx_dim_referer"
}

// NginxDimUserAgent User-Agent 维度表
type NginxDimUserAgent struct {
	ID             uint64 `gorm:"primarykey" json:"id"`
	UAHash         string `gorm:"type:varchar(64);uniqueIndex;not null" json:"uaHash"`
	UserAgent      string `gorm:"type:varchar(500)" json:"userAgent"`
	Browser        string `gorm:"type:varchar(50);index" json:"browser"`
	BrowserVersion string `gorm:"type:varchar(20)" json:"browserVersion"`
	OS             string `gorm:"type:varchar(50);index" json:"os"`
	OSVersion      string `gorm:"type:varchar(20)" json:"osVersion"`
	DeviceType     string `gorm:"type:varchar(20);index" json:"deviceType"` // desktop, mobile, tablet, bot
	IsBot          bool   `gorm:"type:tinyint;default:0;index" json:"isBot"`

	CreatedAt time.Time `json:"createdAt"`
}

func (NginxDimUserAgent) TableName() string {
	return "nginx_dim_user_agent"
}

// ============== Fact Table ==============

// NginxFactAccessLog Nginx 访问日志事实表
type NginxFactAccessLog struct {
	ID        uint64    `gorm:"primarykey" json:"id"`
	SourceID  uint      `gorm:"index:idx_source_time;index:idx_nginx_fact_source_rawhash,priority:1;index:idx_nginx_fact_source_inode_offset,priority:1;index:idx_nginx_fact_source_session,priority:1;index:idx_nginx_fact_source_visitor_time,priority:1;index:idx_nginx_fact_source_time_session,priority:1;not null" json:"sourceId"`
	Timestamp time.Time `gorm:"type:datetime;index:idx_source_time;index:idx_nginx_fact_source_visitor_time,priority:3;index:idx_nginx_fact_source_time_session,priority:2;not null" json:"timestamp"`

	CollectBatchID     uint64 `gorm:"index" json:"collectBatchId"`
	FilePath           string `gorm:"type:varchar(500)" json:"filePath"`
	FileInode          uint64 `gorm:"type:bigint;index:idx_nginx_fact_source_inode_offset,priority:2;default:0" json:"fileInode"`
	LineOffset         int64  `gorm:"type:bigint;index:idx_nginx_fact_source_inode_offset,priority:3;default:0" json:"lineOffset"`
	LineHash           string `gorm:"type:varchar(64)" json:"lineHash"`
	RawHash            string `gorm:"type:varchar(64);index:idx_nginx_fact_source_rawhash,priority:2" json:"rawHash"`
	OriginalRemoteAddr string `gorm:"type:varchar(50)" json:"originalRemoteAddr"`
	RealIPSource       string `gorm:"type:varchar(80)" json:"realIpSource"`

	// 维度外键
	IPID      uint64 `gorm:"index" json:"ipId"`
	URLID     uint64 `gorm:"index" json:"urlId"`
	RefererID uint64 `gorm:"index" json:"refererId"`
	UAID      uint64 `gorm:"index" json:"uaId"`

	RemoteUser string `gorm:"type:varchar(100)" json:"remoteUser"`
	Request    string `gorm:"type:varchar(2000)" json:"request"`

	// 度量字段
	Method        string  `gorm:"type:varchar(20);index" json:"method"`
	Protocol      string  `gorm:"type:varchar(50)" json:"protocol"`
	Status        int     `gorm:"type:int;index" json:"status"`
	BodyBytesSent int64   `gorm:"type:bigint" json:"bodyBytesSent"`
	RequestTime   float64 `gorm:"type:decimal(10,3)" json:"requestTime"`
	UpstreamTime  float64 `gorm:"type:decimal(10,3)" json:"upstreamTime"`

	// K8s 特有字段
	IngressName string `gorm:"type:varchar(100)" json:"ingressName"`
	ServiceName string `gorm:"type:varchar(100)" json:"serviceName"`
	PodName     string `gorm:"type:varchar(100)" json:"podName"`

	// 扩展字段
	IsPV                   bool   `gorm:"type:tinyint;default:1" json:"isPv"` // 是否为页面访问
	RequestType            string `gorm:"type:varchar(30);index" json:"requestType"`
	IsStaticAsset          bool   `gorm:"type:tinyint;default:0" json:"isStaticAsset"`
	IsAPIRequest           bool   `gorm:"type:tinyint;default:0" json:"isApiRequest"`
	IsHealthCheck          bool   `gorm:"type:tinyint;default:0" json:"isHealthCheck"`
	IsBot                  bool   `gorm:"type:tinyint;default:0" json:"isBot"`
	BotName                string `gorm:"type:varchar(100)" json:"botName"`
	IncludeInPV            bool   `gorm:"column:include_in_pv;type:tinyint;default:0" json:"includeInPv"`
	IncludeInSession       bool   `gorm:"column:include_in_session;type:tinyint;default:0" json:"includeInSession"`
	IncludeInSecurityStats bool   `gorm:"column:include_in_security_stats;type:tinyint;default:0" json:"includeInSecurityStats"`
	IncludeInErrorStats    bool   `gorm:"column:include_in_error_stats;type:tinyint;default:0" json:"includeInErrorStats"`
	SecurityEventType      string `gorm:"column:security_event_type;type:varchar(50);index" json:"securityEventType"`
	SessionID              string `gorm:"type:varchar(80);index:idx_nginx_fact_source_session,priority:2;index:idx_nginx_fact_source_time_session,priority:3" json:"sessionId"` // 会话业务ID
	VisitorKeyHash         string `gorm:"type:char(64);index:idx_nginx_fact_source_visitor_time,priority:2" json:"visitorKeyHash"`                                              // 脱敏访客标识
	VisitorKeyType         string `gorm:"type:varchar(30)" json:"visitorKeyType"`                                                                                               // 访客识别策略
	SessionSeq             int    `gorm:"type:int;default:0" json:"sessionSeq"`                                                                                                 // 会话内请求序号

	CreatedAt time.Time `json:"createdAt"`
}

func (NginxFactAccessLog) TableName() string {
	return "nginx_fact_access_logs"
}

// NginxSecurityEvent stores normalized security-relevant events derived from fact logs.
type NginxSecurityEvent struct {
	ID             uint64    `gorm:"primarykey" json:"id"`
	SourceID       uint      `gorm:"index:idx_nginx_sec_source_time,priority:1;not null" json:"sourceId"`
	FactID         uint64    `gorm:"uniqueIndex:uk_nginx_sec_fact_type,priority:1;index" json:"factId"`
	CollectBatchID uint64    `gorm:"index" json:"collectBatchId"`
	EventType      string    `gorm:"type:varchar(50);uniqueIndex:uk_nginx_sec_fact_type,priority:2;index;not null" json:"eventType"`
	Severity       string    `gorm:"type:varchar(20);index;default:'warning'" json:"severity"`
	ClientIP       string    `gorm:"type:varchar(50);index" json:"clientIp"`
	Method         string    `gorm:"type:varchar(20)" json:"method"`
	URI            string    `gorm:"type:varchar(1000)" json:"uri"`
	Status         int       `gorm:"type:int;index" json:"status"`
	UserAgent      string    `gorm:"type:varchar(500)" json:"userAgent"`
	Reason         string    `gorm:"type:varchar(500)" json:"reason"`
	DetectedAt     time.Time `gorm:"type:datetime;index:idx_nginx_sec_source_time,priority:2;not null" json:"detectedAt"`
	CreatedAt      time.Time `json:"createdAt"`
}

func (NginxSecurityEvent) TableName() string {
	return "nginx_security_events"
}

// NginxVisitor stores the deduplicated visitor identity derived from access logs.
type NginxVisitor struct {
	ID             uint64     `gorm:"primarykey" json:"id"`
	SourceID       uint       `gorm:"uniqueIndex:uk_nginx_visitor_source_hash,priority:1;index:idx_nginx_visitor_source_seen,priority:1;not null" json:"sourceId"`
	VisitorKeyHash string     `gorm:"type:char(64);uniqueIndex:uk_nginx_visitor_source_hash,priority:2;not null" json:"visitorKeyHash"`
	VisitorKeyType string     `gorm:"type:varchar(30);not null" json:"visitorKeyType"`
	FirstSeenAt    time.Time  `gorm:"type:datetime;index:idx_nginx_visitor_source_seen,priority:2;not null" json:"firstSeenAt"`
	LastSeenAt     time.Time  `gorm:"type:datetime;index:idx_nginx_visitor_source_seen,priority:3;not null" json:"lastSeenAt"`
	FirstIPID      uint64     `gorm:"index" json:"firstIpId"`
	LastIPID       uint64     `gorm:"index" json:"lastIpId"`
	FirstUAID      uint64     `gorm:"index" json:"firstUaId"`
	LastUAID       uint64     `gorm:"index" json:"lastUaId"`
	SessionCount   int64      `gorm:"type:bigint;default:0" json:"sessionCount"`
	RequestCount   int64      `gorm:"type:bigint;default:0" json:"requestCount"`
	PageViewCount  int64      `gorm:"type:bigint;default:0" json:"pageViewCount"`
	IsBot          bool       `gorm:"type:tinyint;default:0;index" json:"isBot"`
	LastSessionKey string     `gorm:"type:varchar(80)" json:"lastSessionKey"`
	LastSessionAt  *time.Time `gorm:"type:datetime" json:"lastSessionAt,omitempty"`
	CreatedAt      time.Time  `json:"createdAt"`
	UpdatedAt      time.Time  `json:"updatedAt"`
}

func (NginxVisitor) TableName() string {
	return "nginx_visitors"
}

// NginxSession stores one derived visit session. SessionKey is the stable business ID used by fact rows.
type NginxSession struct {
	ID              uint64    `gorm:"primarykey" json:"id"`
	SourceID        uint      `gorm:"uniqueIndex:uk_nginx_session_source_key,priority:1;index:idx_nginx_session_source_started,priority:1;index:idx_nginx_session_source_visitor_seen,priority:1;not null" json:"sourceId"`
	SessionKey      string    `gorm:"type:varchar(80);uniqueIndex:uk_nginx_session_source_key,priority:2;not null" json:"sessionKey"`
	VisitorKeyHash  string    `gorm:"type:char(64);index:idx_nginx_session_source_visitor_seen,priority:2;not null" json:"visitorKeyHash"`
	VisitorKeyType  string    `gorm:"type:varchar(30);not null" json:"visitorKeyType"`
	StartedAt       time.Time `gorm:"type:datetime;index:idx_nginx_session_source_started,priority:2;not null" json:"startedAt"`
	LastSeenAt      time.Time `gorm:"type:datetime;index:idx_nginx_session_source_visitor_seen,priority:3;not null" json:"lastSeenAt"`
	DurationSeconds int64     `gorm:"type:bigint;default:0" json:"durationSeconds"`
	RequestCount    int64     `gorm:"type:bigint;default:0" json:"requestCount"`
	PageViewCount   int64     `gorm:"type:bigint;default:0" json:"pageViewCount"`
	EntryURLID      uint64    `gorm:"index" json:"entryUrlId"`
	ExitURLID       uint64    `gorm:"index" json:"exitUrlId"`
	RefererID       uint64    `gorm:"index" json:"refererId"`
	UAID            uint64    `gorm:"index" json:"uaId"`
	IPID            uint64    `gorm:"index" json:"ipId"`
	Status          string    `gorm:"type:varchar(20);index;default:'active'" json:"status"`
	IsBounce        bool      `gorm:"type:tinyint;default:0;index" json:"isBounce"`
	IsBot           bool      `gorm:"type:tinyint;default:0;index" json:"isBot"`
	FirstFactID     uint64    `gorm:"index" json:"firstFactId"`
	LastFactID      uint64    `gorm:"index" json:"lastFactId"`
	CreatedAt       time.Time `json:"createdAt"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

func (NginxSession) TableName() string {
	return "nginx_sessions"
}

// NginxSessionRebuildJob tracks session rebuild work for UI progress and troubleshooting.
type NginxSessionRebuildJob struct {
	ID              uint64     `gorm:"primarykey" json:"id"`
	SourceID        uint       `gorm:"index:idx_nginx_session_job_source_started,priority:1;not null" json:"sourceId"`
	Status          string     `gorm:"type:varchar(30);index;not null" json:"status"`
	StartTime       time.Time  `gorm:"type:datetime;not null" json:"startTime"`
	EndTime         time.Time  `gorm:"type:datetime;not null" json:"endTime"`
	ScanStartTime   time.Time  `gorm:"type:datetime;not null" json:"scanStartTime"`
	TimeoutMinutes  int        `gorm:"type:int;default:30" json:"timeoutMinutes"`
	FactRows        int64      `gorm:"type:bigint;default:0" json:"factRows"`
	UpdatedFactRows int64      `gorm:"type:bigint;default:0" json:"updatedFactRows"`
	SessionRows     int64      `gorm:"type:bigint;default:0" json:"sessionRows"`
	VisitorRows     int64      `gorm:"type:bigint;default:0" json:"visitorRows"`
	ErrorMessage    string     `gorm:"type:varchar(1000)" json:"errorMessage"`
	StartedAt       time.Time  `gorm:"type:datetime;index:idx_nginx_session_job_source_started,priority:2;not null" json:"startedAt"`
	FinishedAt      *time.Time `gorm:"type:datetime" json:"finishedAt,omitempty"`
	CreatedAt       time.Time  `json:"createdAt"`
	UpdatedAt       time.Time  `json:"updatedAt"`
}

func (NginxSessionRebuildJob) TableName() string {
	return "nginx_session_rebuild_jobs"
}

// ============== Legacy Table (保持兼容) ==============

// NginxAccessLog 解析、导出及升级读取的行结构，不再加入运行表迁移。
type NginxAccessLog struct {
	ID                 uint64    `gorm:"primarykey" json:"id"`
	SourceID           uint      `gorm:"index:idx_source_time,priority:1;index:idx_nginx_access_source_inode_offset,priority:1;not null" json:"sourceId"`
	Timestamp          time.Time `gorm:"type:datetime;index:idx_source_time,priority:2;not null" json:"timestamp"`
	CollectBatchID     uint64    `gorm:"index" json:"collectBatchId"`
	FilePath           string    `gorm:"type:varchar(500)" json:"filePath"`
	FileInode          uint64    `gorm:"type:bigint;index:idx_nginx_access_source_inode_offset,priority:2;default:0" json:"fileInode"`
	LineOffset         int64     `gorm:"type:bigint;index:idx_nginx_access_source_inode_offset,priority:3;default:0" json:"lineOffset"`
	LineHash           string    `gorm:"type:varchar(64);index" json:"lineHash"`
	RawHash            string    `gorm:"type:varchar(64);index" json:"rawHash"`
	RemoteAddr         string    `gorm:"type:varchar(50);index:idx_source_ip,priority:2" json:"remoteAddr"`
	OriginalRemoteAddr string    `gorm:"type:varchar(50)" json:"originalRemoteAddr"`
	RealIPSource       string    `gorm:"type:varchar(80)" json:"realIpSource"`
	RemoteUser         string    `gorm:"type:varchar(100)" json:"remoteUser"`
	Request            string    `gorm:"type:varchar(2000)" json:"request"`
	Method             string    `gorm:"type:varchar(20)" json:"method"`
	URI                string    `gorm:"type:varchar(1000)" json:"uri"`
	Protocol           string    `gorm:"type:varchar(50)" json:"protocol"`
	Status             int       `gorm:"type:int;index:idx_source_status,priority:2" json:"status"`
	BodyBytesSent      int64     `gorm:"type:bigint" json:"bodyBytesSent"`
	HTTPReferer        string    `gorm:"type:varchar(1000)" json:"httpReferer"`
	HTTPUserAgent      string    `gorm:"type:varchar(500)" json:"httpUserAgent"`
	RequestTime        float64   `gorm:"type:decimal(10,3)" json:"requestTime"`
	UpstreamTime       float64   `gorm:"type:decimal(10,3)" json:"upstreamTime"`
	Host               string    `gorm:"type:varchar(255)" json:"host"`

	// 地理位置字段
	Country  string `gorm:"type:varchar(50);index:idx_source_country,priority:2" json:"country"`
	Province string `gorm:"type:varchar(50)" json:"province"`
	City     string `gorm:"type:varchar(50)" json:"city"`
	ISP      string `gorm:"type:varchar(100)" json:"isp"`

	// UA 解析字段
	Browser        string `gorm:"type:varchar(50)" json:"browser"`
	BrowserVersion string `gorm:"type:varchar(20)" json:"browserVersion"`
	OS             string `gorm:"type:varchar(50)" json:"os"`
	OSVersion      string `gorm:"type:varchar(20)" json:"osVersion"`
	DeviceType     string `gorm:"type:varchar(20);index:idx_source_device,priority:2" json:"deviceType"` // desktop, mobile, tablet, bot
	RequestType    string `gorm:"type:varchar(30);index" json:"requestType"`
	IsStaticAsset  bool   `gorm:"type:tinyint;default:0" json:"isStaticAsset"`
	IsAPIRequest   bool   `gorm:"type:tinyint;default:0" json:"isApiRequest"`
	IsHealthCheck  bool   `gorm:"type:tinyint;default:0" json:"isHealthCheck"`
	IsBot          bool   `gorm:"type:tinyint;default:0;index" json:"isBot"`
	BotName        string `gorm:"type:varchar(100)" json:"botName"`

	// K8s Ingress 特有字段
	IngressName     string `gorm:"type:varchar(100)" json:"ingressName"`
	ServiceName     string `gorm:"type:varchar(100)" json:"serviceName"`
	PodName         string `gorm:"-" json:"podName,omitempty"`
	VisitorKeyValue string `gorm:"-" json:"-"`

	CreatedAt time.Time `json:"createdAt"`
}

func (NginxAccessLog) TableName() string {
	return "nginx_access_logs"
}

// ============== Aggregation Tables ==============

// NginxAggHourly 小时聚合统计
type NginxAggHourly struct {
	ID       uint      `gorm:"primarykey" json:"id"`
	SourceID uint      `gorm:"uniqueIndex:idx_source_hour;not null" json:"sourceId"`
	Hour     time.Time `gorm:"type:datetime;uniqueIndex:idx_source_hour;not null" json:"hour"`

	// 基础指标
	TotalRequests   int64   `gorm:"type:bigint;default:0" json:"totalRequests"`
	PVCount         int64   `gorm:"type:bigint;default:0" json:"pvCount"`
	UniqueIPs       int64   `gorm:"type:bigint;default:0" json:"uniqueIps"`
	TotalBandwidth  int64   `gorm:"type:bigint;default:0" json:"totalBandwidth"`
	AvgResponseTime float64 `gorm:"type:decimal(10,3);default:0" json:"avgResponseTime"`
	MaxResponseTime float64 `gorm:"type:decimal(10,3);default:0" json:"maxResponseTime"`
	MinResponseTime float64 `gorm:"type:decimal(10,3);default:0" json:"minResponseTime"`
	SessionCount    int64   `gorm:"type:bigint;default:0" json:"sessionCount"`
	BounceCount     int64   `gorm:"type:bigint;default:0" json:"bounceCount"`
	AvgSessionTime  float64 `gorm:"type:decimal(10,3);default:0" json:"avgSessionTime"`

	// 状态码统计
	Status2xx int64 `gorm:"column:status_2xx;type:bigint;default:0" json:"status2xx"`
	Status3xx int64 `gorm:"column:status_3xx;type:bigint;default:0" json:"status3xx"`
	Status4xx int64 `gorm:"column:status_4xx;type:bigint;default:0" json:"status4xx"`
	Status5xx int64 `gorm:"column:status_5xx;type:bigint;default:0" json:"status5xx"`

	// 方法分布 (JSON)
	MethodDistribution string `gorm:"type:text" json:"methodDistribution"`

	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (NginxAggHourly) TableName() string {
	return "nginx_agg_hourly"
}

// NginxAggDaily 日聚合统计
type NginxAggDaily struct {
	ID       uint      `gorm:"primarykey" json:"id"`
	SourceID uint      `gorm:"uniqueIndex:idx_source_date;not null" json:"sourceId"`
	Date     time.Time `gorm:"type:date;uniqueIndex:idx_source_date;not null" json:"date"`

	// 基础指标
	TotalRequests   int64   `gorm:"type:bigint;default:0" json:"totalRequests"`
	PVCount         int64   `gorm:"type:bigint;default:0" json:"pvCount"`
	UniqueIPs       int64   `gorm:"type:bigint;default:0" json:"uniqueIps"`
	TotalBandwidth  int64   `gorm:"type:bigint;default:0" json:"totalBandwidth"`
	AvgResponseTime float64 `gorm:"type:decimal(10,3);default:0" json:"avgResponseTime"`
	MaxResponseTime float64 `gorm:"type:decimal(10,3);default:0" json:"maxResponseTime"`
	MinResponseTime float64 `gorm:"type:decimal(10,3);default:0" json:"minResponseTime"`
	SessionCount    int64   `gorm:"type:bigint;default:0" json:"sessionCount"`
	BounceCount     int64   `gorm:"type:bigint;default:0" json:"bounceCount"`
	AvgSessionTime  float64 `gorm:"type:decimal(10,3);default:0" json:"avgSessionTime"`

	// 状态码统计
	Status2xx int64 `gorm:"column:status_2xx;type:bigint;default:0" json:"status2xx"`
	Status3xx int64 `gorm:"column:status_3xx;type:bigint;default:0" json:"status3xx"`
	Status4xx int64 `gorm:"column:status_4xx;type:bigint;default:0" json:"status4xx"`
	Status5xx int64 `gorm:"column:status_5xx;type:bigint;default:0" json:"status5xx"`

	// Top N 数据 (JSON)
	TopURLs      string `gorm:"type:text" json:"topUrls"`
	TopIPs       string `gorm:"type:text" json:"topIps"`
	TopReferers  string `gorm:"type:text" json:"topReferers"`
	TopCountries string `gorm:"type:text" json:"topCountries"`
	TopBrowsers  string `gorm:"type:text" json:"topBrowsers"`
	TopDevices   string `gorm:"type:text" json:"topDevices"`

	// 每小时流量分布 (JSON)
	HourlyTraffic string `gorm:"type:text" json:"hourlyTraffic"`

	// 方法分布 (JSON)
	MethodDistribution string `gorm:"type:text" json:"methodDistribution"`

	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (NginxAggDaily) TableName() string {
	return "nginx_agg_daily"
}

// NginxAggDomainDaily stores domain-level daily aggregates for cross-source comparison.
type NginxAggDomainDaily struct {
	ID             uint      `gorm:"primarykey" json:"id"`
	SourceID       uint      `gorm:"uniqueIndex:idx_nginx_domain_daily,priority:1;index;not null" json:"sourceId"`
	Date           time.Time `gorm:"type:date;uniqueIndex:idx_nginx_domain_daily,priority:2;not null" json:"date"`
	Host           string    `gorm:"type:varchar(255);uniqueIndex:idx_nginx_domain_daily,priority:3;index;not null" json:"host"`
	RequestCount   int64     `gorm:"type:bigint;default:0" json:"requestCount"`
	PVCount        int64     `gorm:"type:bigint;default:0" json:"pvCount"`
	UniqueIPs      int64     `gorm:"type:bigint;default:0" json:"uniqueIps"`
	Status4xx      int64     `gorm:"column:status_4xx;type:bigint;default:0" json:"status4xx"`
	Status5xx      int64     `gorm:"column:status_5xx;type:bigint;default:0" json:"status5xx"`
	TotalBandwidth int64     `gorm:"type:bigint;default:0" json:"totalBandwidth"`
	AvgRequestTime float64   `gorm:"type:decimal(10,3);default:0" json:"avgRequestTime"`
	CreatedAt      time.Time `json:"createdAt"`
	UpdatedAt      time.Time `json:"updatedAt"`
}

func (NginxAggDomainDaily) TableName() string {
	return "nginx_agg_domain_daily"
}

// ============== Legacy Aggregation Tables (保持兼容) ==============

// NginxDailyStats 旧报表返回结构；运行读取新日聚合，不创建旧表。
type NginxDailyStats struct {
	ID              uint      `gorm:"primarykey" json:"id"`
	SourceID        uint      `gorm:"index;not null" json:"sourceId"`
	Date            time.Time `gorm:"type:date;index;not null" json:"date"`
	TotalRequests   int64     `gorm:"type:bigint;default:0" json:"totalRequests"`
	UniqueVisitors  int64     `gorm:"type:bigint;default:0" json:"uniqueVisitors"`
	TotalBandwidth  int64     `gorm:"type:bigint;default:0" json:"totalBandwidth"`
	AvgResponseTime float64   `gorm:"type:decimal(10,3);default:0" json:"avgResponseTime"`
	Status2xx       int64     `gorm:"column:status_2xx;type:bigint;default:0" json:"status2xx"`
	Status3xx       int64     `gorm:"column:status_3xx;type:bigint;default:0" json:"status3xx"`
	Status4xx       int64     `gorm:"column:status_4xx;type:bigint;default:0" json:"status4xx"`
	Status5xx       int64     `gorm:"column:status_5xx;type:bigint;default:0" json:"status5xx"`

	// Top 数据 (JSON)
	TopURIs       string `gorm:"type:text" json:"topURIs"`
	TopIPs        string `gorm:"type:text" json:"topIPs"`
	TopReferers   string `gorm:"type:text" json:"topReferers"`
	TopUserAgents string `gorm:"type:text" json:"topUserAgents"`

	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (NginxDailyStats) TableName() string {
	return "nginx_daily_stats"
}

// NginxHourlyStats 旧报表返回结构；运行读取新小时聚合，不创建旧表。
type NginxHourlyStats struct {
	ID              uint      `gorm:"primarykey" json:"id"`
	SourceID        uint      `gorm:"index;not null" json:"sourceId"`
	Hour            time.Time `gorm:"type:datetime;index;not null" json:"hour"`
	TotalRequests   int64     `gorm:"type:bigint;default:0" json:"totalRequests"`
	UniqueVisitors  int64     `gorm:"type:bigint;default:0" json:"uniqueVisitors"`
	TotalBandwidth  int64     `gorm:"type:bigint;default:0" json:"totalBandwidth"`
	AvgResponseTime float64   `gorm:"type:decimal(10,3);default:0" json:"avgResponseTime"`
	Status2xx       int64     `gorm:"column:status_2xx;type:bigint;default:0" json:"status2xx"`
	Status3xx       int64     `gorm:"column:status_3xx;type:bigint;default:0" json:"status3xx"`
	Status4xx       int64     `gorm:"column:status_4xx;type:bigint;default:0" json:"status4xx"`
	Status5xx       int64     `gorm:"column:status_5xx;type:bigint;default:0" json:"status5xx"`

	CreatedAt time.Time `json:"createdAt"`
}

func (NginxHourlyStats) TableName() string {
	return "nginx_hourly_stats"
}

// ============== Response/DTO Models ==============

// NginxRealTimeStats 实时统计数据 (内存中)
type NginxRealTimeStats struct {
	SourceID        uint      `json:"sourceId"`
	Timestamp       time.Time `json:"timestamp"`
	RequestsPerSec  float64   `json:"requestsPerSec"`
	BandwidthPerSec int64     `json:"bandwidthPerSec"`
	ActiveConns     int64     `json:"activeConns"`
	AvgResponseTime float64   `json:"avgResponseTime"`
	Status2xxRate   float64   `json:"status2xxRate"`
	Status4xxRate   float64   `json:"status4xxRate"`
	Status5xxRate   float64   `json:"status5xxRate"`
}

// OverviewStats 概况统计
type OverviewStats struct {
	TotalSources       int64            `json:"totalSources"`
	ActiveSources      int64            `json:"activeSources"`
	TodayRequests      int64            `json:"todayRequests"`
	TodayVisitors      int64            `json:"todayVisitors"`
	TodayBandwidth     int64            `json:"todayBandwidth"`
	TodayPV            int64            `json:"todayPv"`
	TodayErrorRate     float64          `json:"todayErrorRate"`
	AvgResponseTime    float64          `json:"avgResponseTime"`
	RequestsTrend      []TrendPoint     `json:"requestsTrend"`
	BandwidthTrend     []TrendPoint     `json:"bandwidthTrend"`
	StatusDistribution map[string]int64 `json:"statusDistribution"`
}

// TrendPoint 趋势数据点
type TrendPoint struct {
	Time  string `json:"time"`
	Value int64  `json:"value"`
}

// TopItem Top 统计项
type TopItem struct {
	Name    string  `json:"name"`
	Value   int64   `json:"value"`
	Percent float64 `json:"percent,omitempty"`
}

// GeoStats 地理位置统计
type GeoStats struct {
	Country  string  `json:"country"`
	Province string  `json:"province,omitempty"`
	City     string  `json:"city,omitempty"`
	Count    int64   `json:"count"`
	Percent  float64 `json:"percent"`
}

// BrowserStats 浏览器统计
type BrowserStats struct {
	Browser string  `json:"browser"`
	Version string  `json:"version,omitempty"`
	Count   int64   `json:"count"`
	Percent float64 `json:"percent"`
}

// DeviceStats 设备统计
type DeviceStats struct {
	DeviceType string  `json:"deviceType"`
	Count      int64   `json:"count"`
	Percent    float64 `json:"percent"`
}

// ResponseTimeStats 响应时间统计
type ResponseTimeStats struct {
	Avg float64 `json:"avg"`
	Max float64 `json:"max"`
	Min float64 `json:"min"`
	P50 float64 `json:"p50"`
	P90 float64 `json:"p90"`
	P95 float64 `json:"p95"`
	P99 float64 `json:"p99"`
}

// TimeSeriesPoint 时间序列点
type TimeSeriesPoint struct {
	Time            string  `json:"time"`
	Requests        int64   `json:"requests"`
	Bandwidth       int64   `json:"bandwidth"`
	UniqueIPs       int64   `json:"uniqueIps"`
	AvgResponseTime float64 `json:"avgResponseTime"`
	ErrorRate       float64 `json:"errorRate"`
}

// AccessLogView 访问日志视图 (带维度信息)
type AccessLogView struct {
	ID                 uint64    `json:"id"`
	Timestamp          time.Time `json:"timestamp"`
	RemoteAddr         string    `json:"remoteAddr"`
	OriginalRemoteAddr string    `json:"originalRemoteAddr,omitempty"`
	RealIPSource       string    `json:"realIpSource,omitempty"`
	Country            string    `json:"country"`
	City               string    `json:"city"`
	Method             string    `json:"method"`
	URI                string    `json:"uri"`
	Host               string    `json:"host"`
	Protocol           string    `json:"protocol"`
	Status             int       `json:"status"`
	BodyBytesSent      int64     `json:"bodyBytesSent"`
	RequestTime        float64   `json:"requestTime"`
	HTTPReferer        string    `json:"httpReferer"`
	Browser            string    `json:"browser"`
	OS                 string    `json:"os"`
	DeviceType         string    `json:"deviceType"`
	IsBot              bool      `json:"isBot"`
}

// ============== Overview DTO Models ==============

// CoreMetrics 核心指标（今日/昨日/预计今日/昨日此时）
type CoreMetrics struct {
	Today        MetricSet `json:"today"`
	Yesterday    MetricSet `json:"yesterday"`
	PredictToday MetricSet `json:"predictToday"`
	YesterdayNow MetricSet `json:"yesterdayNow"`
}

// MetricSet 指标集合
type MetricSet struct {
	StatusHits  int64   `json:"statusHits"`
	PV          int64   `json:"pv"`
	UV          int64   `json:"uv"`
	RealtimeOps float64 `json:"realtimeOps"`
	PeakOps     float64 `json:"peakOps"`
	Status2xx   int64   `json:"status2xx"`
	Status3xx   int64   `json:"status3xx"`
	Status4xx   int64   `json:"status4xx"`
	Status5xx   int64   `json:"status5xx"`
}

// VisitorComparison 新老访客对比
type VisitorComparison struct {
	TodayNew       int64   `json:"todayNew"`
	TodayReturning int64   `json:"todayReturning"`
	TodayNewPct    float64 `json:"todayNewPct"`
	TodayRetPct    float64 `json:"todayRetPct"`
	YestNew        int64   `json:"yesterdayNew"`
	YestReturning  int64   `json:"yesterdayReturning"`
	YestNewPct     float64 `json:"yesterdayNewPct"`
	YestRetPct     float64 `json:"yesterdayRetPct"`
}

// OverviewTrendPoint 概况趋势数据点（含UV和PV）
type OverviewTrendPoint struct {
	Time string `json:"time"`
	PV   int64  `json:"pv"`
	UV   int64  `json:"uv"`
}

// RefererItem 来路项
type RefererItem struct {
	Domain   string `json:"domain"`
	Visitors int64  `json:"visitors"`
}

// PageItem 页面项
type PageItem struct {
	Path  string `json:"path"`
	Count int64  `json:"count"`
}

// NginxSessionSummary 会话统计摘要
type NginxSessionSummary struct {
	SourceID                uint      `json:"sourceId"`
	StartTime               time.Time `json:"startTime"`
	EndTime                 time.Time `json:"endTime"`
	SessionCount            int64     `json:"sessionCount"`
	VisitorCount            int64     `json:"visitorCount"`
	NewVisitorCount         int64     `json:"newVisitorCount"`
	ReturningVisitorCount   int64     `json:"returningVisitorCount"`
	NewVisitorRate          float64   `json:"newVisitorRate"`
	ReturningVisitorRate    float64   `json:"returningVisitorRate"`
	BounceCount             int64     `json:"bounceCount"`
	BounceRate              float64   `json:"bounceRate"`
	AvgSessionDuration      float64   `json:"avgSessionDuration"`
	AvgPagesPerSession      float64   `json:"avgPagesPerSession"`
	TotalPageViews          int64     `json:"totalPageViews"`
	TotalSessionRequests    int64     `json:"totalSessionRequests"`
	TrackedFactCount        int64     `json:"trackedFactCount"`
	UntrackedFactCount      int64     `json:"untrackedFactCount"`
	SessionEnabledSourceCnt int64     `json:"sessionEnabledSourceCount"`
}

// NginxSessionListItem 会话列表项
type NginxSessionListItem struct {
	ID              uint64    `json:"id"`
	SourceID        uint      `json:"sourceId"`
	SourceName      string    `json:"sourceName"`
	SessionKey      string    `json:"sessionKey"`
	VisitorKeyHash  string    `json:"visitorKeyHash"`
	VisitorKeyType  string    `json:"visitorKeyType"`
	StartedAt       time.Time `json:"startedAt"`
	LastSeenAt      time.Time `json:"lastSeenAt"`
	DurationSeconds int64     `json:"durationSeconds"`
	RequestCount    int64     `json:"requestCount"`
	PageViewCount   int64     `json:"pageViewCount"`
	EntryURL        string    `json:"entryUrl"`
	ExitURL         string    `json:"exitUrl"`
	Referer         string    `json:"referer"`
	IP              string    `json:"ip"`
	UserAgent       string    `json:"userAgent"`
	DeviceType      string    `json:"deviceType"`
	Status          string    `json:"status"`
	IsBounce        bool      `json:"isBounce"`
	IsBot           bool      `json:"isBot"`
}

// NginxSessionPathItem 会话访问路径项
type NginxSessionPathItem struct {
	Seq            int       `json:"seq"`
	Time           time.Time `json:"time"`
	Method         string    `json:"method"`
	URL            string    `json:"url"`
	Status         int       `json:"status"`
	RequestTime    float64   `json:"requestTime"`
	BodyBytesSent  int64     `json:"bodyBytesSent"`
	Referer        string    `json:"referer"`
	RequestType    string    `json:"requestType"`
	IsPV           bool      `json:"isPv"`
	IsStaticAsset  bool      `json:"isStaticAsset"`
	IsAPIRequest   bool      `json:"isApiRequest"`
	IsHealthCheck  bool      `json:"isHealthCheck"`
	IsBot          bool      `json:"isBot"`
	CollectBatchID uint64    `json:"collectBatchId"`
	FactID         uint64    `json:"factId"`
}

// ParsedLogEntry 解析后的日志条目
type ParsedLogEntry struct {
	Timestamp     time.Time
	RemoteAddr    string
	RemoteUser    string
	Method        string
	URI           string
	Protocol      string
	Status        int
	BodyBytesSent int64
	HTTPReferer   string
	HTTPUserAgent string
	RequestTime   float64
	UpstreamTime  float64
	Host          string

	// K8s 字段
	IngressName string
	ServiceName string
	PodName     string
}
