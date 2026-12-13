package model

import "time"

const (
	KubernetesAlertResourceCluster   = "kubernetes_cluster"
	KubernetesAlertResourceNode      = "kubernetes_node"
	KubernetesAlertResourceNamespace = "kubernetes_namespace"
	KubernetesAlertResourceWorkload  = "kubernetes_workload"
	KubernetesAlertResourcePod       = "kubernetes_pod"

	KubernetesAlertMetricNodeReady           = "node_ready"
	KubernetesAlertMetricCPUUsage            = "cpu_usage"
	KubernetesAlertMetricMemoryUsage         = "memory_usage"
	KubernetesAlertMetricRestartCount        = "restart_count"
	KubernetesAlertMetricUnavailableReplicas = "unavailable_replicas"
	KubernetesAlertMetricTargetUp            = "target_up"

	KubernetesAlertStateFiring   = "firing"
	KubernetesAlertStateResolved = "resolved"
)

// KubernetesAlertRule describes an OpsHub-side alert rule for Kubernetes resources.
type KubernetesAlertRule struct {
	ID              uint      `gorm:"primarykey" json:"id"`
	Name            string    `gorm:"type:varchar(120);not null" json:"name"`
	ClusterID       uint64    `gorm:"not null;index" json:"clusterId"`
	ResourceType    string    `gorm:"type:varchar(40);not null;index" json:"resourceType"`
	Namespace       string    `gorm:"type:varchar(120);index" json:"namespace"`
	Kind            string    `gorm:"type:varchar(60);index" json:"kind"`
	ResourceName    string    `gorm:"type:varchar(200);index" json:"resourceName"`
	Metric          string    `gorm:"type:varchar(80);not null;index" json:"metric"`
	Operator        string    `gorm:"type:varchar(20);not null;default:'>'" json:"operator"`
	Threshold       *float64  `gorm:"type:double" json:"threshold"`
	DurationSeconds int       `gorm:"type:int;not null;default:0" json:"durationSeconds"`
	AlertInterval   int       `gorm:"type:int;not null;default:600" json:"alertInterval"`
	Severity        string    `gorm:"type:varchar(20);not null;default:'warning'" json:"severity"`
	Enabled         bool      `gorm:"type:tinyint(1);not null;default:1" json:"enabled"`
	Description     string    `gorm:"type:varchar(255)" json:"description"`
	ChannelIDsJSON  string    `gorm:"column:channel_ids_json;type:json;comment:告警通道ID列表" json:"-"`
	ChannelIDs      []uint    `gorm:"-" json:"channelIds"`
	CreatedBy       uint64    `gorm:"not null;default:0" json:"createdBy"`
	CreatedAt       time.Time `gorm:"type:datetime(3);not null" json:"createdAt"`
	UpdatedAt       time.Time `gorm:"type:datetime(3);not null" json:"updatedAt"`
}

func (KubernetesAlertRule) TableName() string {
	return "k8s_alert_rules"
}

// KubernetesAlertState stores the last lifecycle state for one rule/resource fingerprint.
type KubernetesAlertState struct {
	ID               uint       `gorm:"primarykey" json:"id"`
	RuleID           uint       `gorm:"not null;index" json:"ruleId"`
	Fingerprint      string     `gorm:"type:varchar(255);not null;uniqueIndex:uk_k8s_alert_state_fingerprint" json:"fingerprint"`
	ClusterID        uint64     `gorm:"not null;index" json:"clusterId"`
	ResourceType     string     `gorm:"type:varchar(40);not null;index" json:"resourceType"`
	Namespace        string     `gorm:"type:varchar(120);index" json:"namespace"`
	Kind             string     `gorm:"type:varchar(60);index" json:"kind"`
	ResourceName     string     `gorm:"type:varchar(200);index" json:"resourceName"`
	Metric           string     `gorm:"type:varchar(80);not null;index" json:"metric"`
	Status           string     `gorm:"type:varchar(20);not null;index" json:"status"`
	LastValue        *float64   `gorm:"type:double" json:"lastValue"`
	ThresholdValue   *float64   `gorm:"type:double" json:"thresholdValue"`
	FirstTriggeredAt *time.Time `gorm:"type:datetime(3);index" json:"firstTriggeredAt"`
	LastTriggeredAt  *time.Time `gorm:"type:datetime(3);index" json:"lastTriggeredAt"`
	LastResolvedAt   *time.Time `gorm:"type:datetime(3);index" json:"lastResolvedAt"`
	LastSentAt       *time.Time `gorm:"type:datetime(3);index" json:"lastSentAt"`
	Message          string     `gorm:"type:text" json:"message"`
	CreatedAt        time.Time  `gorm:"type:datetime(3);not null" json:"createdAt"`
	UpdatedAt        time.Time  `gorm:"type:datetime(3);not null" json:"updatedAt"`
}

func (KubernetesAlertState) TableName() string {
	return "k8s_alert_states"
}
