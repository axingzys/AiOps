package model

import "time"

// TrafficGovernanceSnapshot is an immutable, content-verified observation used
// by the canonical P6 workbench. GET handlers only read one of these rows; they
// must never collect live Kubernetes state as a side effect.
type TrafficGovernanceSnapshot struct {
	ID             uint64    `gorm:"primaryKey;index:idx_k8s_tg_snapshot_latest,priority:3,sort:desc" json:"-"`
	UID            string    `gorm:"type:char(26);not null;uniqueIndex:uk_k8s_tg_snapshot_uid" json:"uid"`
	ClusterID      uint64    `gorm:"not null;index:idx_k8s_tg_snapshot_latest,priority:1;uniqueIndex:uk_k8s_tg_snapshot_scan,priority:1;uniqueIndex:uk_k8s_tg_snapshot_idempotency,priority:1" json:"clusterId"`
	ScanID         string    `gorm:"type:varchar(64);not null;uniqueIndex:uk_k8s_tg_snapshot_scan,priority:2" json:"scanId"`
	IdempotencyKey string    `gorm:"type:varchar(128);not null;uniqueIndex:uk_k8s_tg_snapshot_idempotency,priority:2" json:"-"`
	PayloadJSON    string    `gorm:"column:payload_json;type:mediumtext;not null" json:"-"`
	PayloadSHA256  string    `gorm:"type:char(64);not null" json:"payloadSha256"`
	ObservedAt     time.Time `gorm:"type:datetime(3);not null;index:idx_k8s_tg_snapshot_latest,priority:2,sort:desc" json:"observedAt"`
	CreatedAt      time.Time `gorm:"type:datetime(3);not null" json:"createdAt"`
}

func (TrafficGovernanceSnapshot) TableName() string {
	return "k8s_traffic_governance_snapshots"
}

// TrafficGatewayDiagnosticAction stores operator acknowledgement or temporary ignore decisions for diagnostics.
type TrafficGatewayDiagnosticAction struct {
	ID              uint64    `gorm:"primaryKey" json:"id"`
	ClusterID       uint64    `gorm:"not null;uniqueIndex:uk_k8s_tg_diag_action;index;comment:集群ID" json:"clusterId"`
	Fingerprint     string    `gorm:"type:varchar(128);not null;uniqueIndex:uk_k8s_tg_diag_action;index;comment:诊断fingerprint" json:"fingerprint"`
	RuleID          string    `gorm:"type:varchar(120);not null;index;comment:规则ID" json:"ruleId"`
	ResourceRefJSON string    `gorm:"column:resource_ref_json;type:json;comment:资源引用" json:"-"`
	Action          string    `gorm:"type:varchar(30);not null;index;comment:acknowledged/ignored" json:"action"`
	Reason          string    `gorm:"type:varchar(1000);not null;comment:原因" json:"reason"`
	Owner           string    `gorm:"type:varchar(100);not null;comment:负责人" json:"owner"`
	OperatorID      uint64    `gorm:"not null;default:0;index;comment:操作人ID" json:"operatorId"`
	CreatedAt       time.Time `gorm:"type:datetime(3);not null" json:"createdAt"`
	ExpiresAt       time.Time `gorm:"type:datetime(3);not null;index;comment:过期时间" json:"expiresAt"`
	UpdatedAt       time.Time `gorm:"type:datetime(3);not null" json:"updatedAt"`
}

func (TrafficGatewayDiagnosticAction) TableName() string {
	return "k8s_traffic_gateway_diagnostic_actions"
}

// TrafficGatewayAudit records internal traffic-gateway governance actions.
type TrafficGatewayAudit struct {
	ID          uint64    `gorm:"primaryKey" json:"id"`
	ClusterID   uint64    `gorm:"not null;index;comment:集群ID" json:"clusterId"`
	Action      string    `gorm:"type:varchar(80);not null;index;comment:动作" json:"action"`
	TargetID    uint64    `gorm:"not null;default:0;index;comment:目标ID" json:"targetId"`
	Fingerprint string    `gorm:"type:varchar(128);index;comment:诊断fingerprint" json:"fingerprint,omitempty"`
	RuleID      string    `gorm:"type:varchar(120);index;comment:规则ID" json:"ruleId,omitempty"`
	RequestJSON string    `gorm:"column:request_json;type:json;comment:请求摘要" json:"-"`
	Result      string    `gorm:"type:varchar(40);not null;index;comment:结果" json:"result"`
	Message     string    `gorm:"type:varchar(1000);comment:消息" json:"message,omitempty"`
	OperatorID  uint64    `gorm:"not null;default:0;index;comment:操作人ID" json:"operatorId"`
	Operator    string    `gorm:"type:varchar(100);comment:操作人" json:"operator,omitempty"`
	ClientIP    string    `gorm:"type:varchar(64);comment:客户端IP" json:"clientIp,omitempty"`
	CreatedAt   time.Time `gorm:"type:datetime(3);not null;index" json:"createdAt"`
}

func (TrafficGatewayAudit) TableName() string {
	return "k8s_traffic_gateway_audits"
}

// TrafficGatewayReportExport records diagnostic report export attempts.
type TrafficGatewayReportExport struct {
	ID              uint64     `gorm:"primaryKey" json:"id"`
	ClusterID       uint64     `gorm:"not null;index;comment:集群ID" json:"clusterId"`
	ScanID          string     `gorm:"type:varchar(120);not null;index;comment:扫描ID" json:"scanId"`
	Format          string     `gorm:"type:varchar(20);not null;index;comment:json/markdown" json:"format"`
	DiagnosticCount int        `gorm:"not null;default:0;comment:诊断数量" json:"diagnosticCount"`
	Status          string     `gorm:"type:varchar(30);not null;index;comment:状态" json:"status"`
	ErrorMessage    string     `gorm:"type:varchar(1000);comment:错误信息" json:"errorMessage,omitempty"`
	OperatorID      uint64     `gorm:"not null;default:0;index;comment:操作人ID" json:"operatorId"`
	Operator        string     `gorm:"type:varchar(100);comment:操作人" json:"operator,omitempty"`
	ClientIP        string     `gorm:"type:varchar(64);comment:客户端IP" json:"clientIp,omitempty"`
	StartedAt       time.Time  `gorm:"type:datetime(3);not null;index" json:"startedAt"`
	FinishedAt      *time.Time `gorm:"type:datetime(3)" json:"finishedAt,omitempty"`
	CreatedAt       time.Time  `gorm:"type:datetime(3);not null" json:"createdAt"`
}

func (TrafficGatewayReportExport) TableName() string {
	return "k8s_traffic_gateway_report_exports"
}

// TrafficGatewayManagedController stores OpsHub-managed ingress controller lifecycle metadata.
type TrafficGatewayManagedController struct {
	ID                   uint64    `gorm:"primaryKey" json:"id"`
	ClusterID            uint64    `gorm:"not null;uniqueIndex:uk_k8s_tg_managed_controller;index;comment:集群ID" json:"clusterId"`
	ControllerType       string    `gorm:"type:varchar(60);not null;uniqueIndex:uk_k8s_tg_managed_controller;index;comment:controller 类型" json:"controllerType"`
	InstallMode          string    `gorm:"type:varchar(60);not null;comment:安装模式" json:"installMode"`
	Namespace            string    `gorm:"type:varchar(100);not null;comment:命名空间" json:"namespace"`
	ReleaseName          string    `gorm:"type:varchar(120);not null;comment:release 名称" json:"releaseName"`
	ChartRepo            string    `gorm:"type:varchar(255);not null;comment:chart repo" json:"chartRepo"`
	ChartName            string    `gorm:"type:varchar(120);not null;comment:chart 名称" json:"chartName"`
	ChartVersion         string    `gorm:"type:varchar(80);not null;comment:chart 版本" json:"chartVersion"`
	FeaturesJSON         string    `gorm:"column:features_json;type:json;comment:启用能力" json:"-"`
	ValuesHash           string    `gorm:"type:varchar(128);comment:values hash" json:"valuesHash"`
	AppliedResourcesJSON string    `gorm:"column:applied_resources_json;type:json;comment:已应用资源摘要" json:"-"`
	Status               string    `gorm:"type:varchar(40);not null;default:NotInstalled;index;comment:状态" json:"status"`
	Health               string    `gorm:"type:varchar(40);not null;default:Unknown;comment:健康状态" json:"health"`
	ManagedByOpsHub      bool      `gorm:"not null;default:true;index;comment:是否 OpsHub 托管" json:"managedByOpsHub"`
	GatewayClass         string    `gorm:"type:varchar(120);comment:GatewayClass" json:"gatewayClass,omitempty"`
	IngressClass         string    `gorm:"type:varchar(120);comment:IngressClass" json:"ingressClass,omitempty"`
	ServiceRef           string    `gorm:"type:varchar(180);comment:Service 引用" json:"serviceRef,omitempty"`
	LastTaskID           string    `gorm:"type:varchar(120);index;comment:最近任务ID" json:"lastTaskId,omitempty"`
	InstalledBy          uint64    `gorm:"not null;default:0;comment:安装人" json:"installedBy"`
	CreatedAt            time.Time `gorm:"type:datetime(3);not null" json:"createdAt"`
	UpdatedAt            time.Time `gorm:"type:datetime(3);not null" json:"updatedAt"`
}

func (TrafficGatewayManagedController) TableName() string {
	return "k8s_traffic_gateway_managed_controllers"
}
