package aiops

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"gorm.io/gorm"
)

type ScenarioType string

const (
	ScenarioK8sPod            ScenarioType = "k8s_pod"
	ScenarioK8sWorkload       ScenarioType = "k8s_workload"
	ScenarioK8sNode           ScenarioType = "k8s_node"
	ScenarioK8sTrace          ScenarioType = "k8s_trace"
	ScenarioHostIncident      ScenarioType = "host_incident"
	ScenarioSiteTopology      ScenarioType = "site_topology"
	ScenarioDatabaseDiagnosis ScenarioType = "database_diagnosis"
	ScenarioTaskFailure       ScenarioType = "task_failure"
	ScenarioInspectionSummary ScenarioType = "inspection_summary"
)

func ValidScenario(s ScenarioType) bool {
	switch s {
	case ScenarioK8sPod, ScenarioK8sWorkload, ScenarioK8sNode, ScenarioK8sTrace,
		ScenarioHostIncident, ScenarioSiteTopology, ScenarioDatabaseDiagnosis,
		ScenarioTaskFailure, ScenarioInspectionSummary:
		return true
	default:
		return false
	}
}

func ScenarioLabel(s ScenarioType) string {
	switch s {
	case ScenarioK8sPod:
		return "K8s Pod 全链路研判"
	case ScenarioK8sWorkload:
		return "K8s 工作负载与应用研判"
	case ScenarioK8sNode:
		return "K8s 节点与宿主机穿透研判"
	case ScenarioK8sTrace:
		return "K8s 调用链与 APM 拓扑穿透研判"
	case ScenarioHostIncident:
		return "主机与告警现场全链路研判"
	case ScenarioSiteTopology:
		return "跨网段站点拓扑事件簇研判"
	case ScenarioDatabaseDiagnosis:
		return "数据库与宿主机 IO 联合研判"
	case ScenarioTaskFailure:
		return "任务执行失败归因研判"
	case ScenarioInspectionSummary:
		return "巡检风险聚类智能综述"
	default:
		return "智能全链路研判"
	}
}

type DiagnosisTarget struct {
	Scenario         ScenarioType `json:"scenario"`
	ClusterID        uint         `json:"clusterId,omitempty"`
	Namespace        string       `json:"namespace,omitempty"`
	ResourceKind     string       `json:"resourceKind,omitempty"`
	ResourceName     string       `json:"resourceName,omitempty"`
	ApplicationID    string       `json:"applicationId,omitempty"`
	ServiceName      string       `json:"serviceName,omitempty"`
	ServiceNamespace string       `json:"serviceNamespace,omitempty"`
	CallerService    string       `json:"callerService,omitempty"`
	Endpoint         string       `json:"endpoint,omitempty"`
	ExternalPeer     string       `json:"externalPeer,omitempty"`
	TraceID          string       `json:"traceId,omitempty"`
	SpanID           string       `json:"spanId,omitempty"`
	HostID           uint         `json:"hostId,omitempty"`
	SiteGatewayID    uint         `json:"siteGatewayId,omitempty"`
	IncidentID       uint         `json:"incidentId,omitempty"`
	OccurrenceKey    string       `json:"occurrenceKey,omitempty"`
	IncidentSource   string       `json:"incidentSource,omitempty"` // host_alert | app_log | availability
	DatabaseID       uint         `json:"databaseId,omitempty"`
	DatabaseName     string       `json:"databaseName,omitempty"`
	TaskType         string       `json:"taskType,omitempty"` // job | ansible
	TaskID           uint         `json:"taskId,omitempty"`
	InspectionID     uint         `json:"inspectionId,omitempty"`
	IsBatchInspect   bool         `json:"isBatchInspect,omitempty"`
	WindowMinutes    int          `json:"windowMinutes,omitempty"`
	ForceRefresh     bool         `json:"forceRefresh,omitempty"`
}

type ActorContext struct {
	UserID            uint
	Username          string
	ClientIP          string
	IsPlatformAdmin   bool
	CanManageAllHosts bool
	AllowedHostIDs    map[uint]bool
	CanViewHosts      bool
	CanTerminalAudit  bool
	CanViewTasks      bool
	CanDatabaseDiag   bool
	CanHostInspection bool
}

func (a ActorContext) CanReadHost(hostID uint) bool {
	if hostID == 0 {
		return false
	}
	if a.IsPlatformAdmin || a.CanManageAllHosts {
		return true
	}
	if len(a.AllowedHostIDs) > 0 {
		return a.AllowedHostIDs[hostID]
	}
	return a.CanViewHosts
}

type LayerKey string

const (
	LayerL1Instance  LayerKey = "L1_INSTANCE"
	LayerL2Change    LayerKey = "L2_CHANGE"
	LayerL3LogTrace  LayerKey = "L3_LOG_TRACE"
	LayerL4InfraNode LayerKey = "L4_INFRA_NODE"
	LayerL5NetDep    LayerKey = "L5_NET_DEP"
)

func LayerTitle(k LayerKey) string {
	switch k {
	case LayerL1Instance:
		return "L1 实例、编排与第一现场态"
	case LayerL2Change:
		return "L2 配置、发版与人为变更态"
	case LayerL3LogTrace:
		return "L3 崩溃日志与 APM 调用链态"
	case LayerL4InfraNode:
		return "L4 节点、宿主机与虚拟化资源态"
	case LayerL5NetDep:
		return "L5 网络传输与下游依赖对账态"
	default:
		return string(k)
	}
}

type LayerCollectionStatus string

const (
	LayerStatusAnomaly       LayerCollectionStatus = "anomaly"
	LayerStatusHealthy       LayerCollectionStatus = "healthy"
	LayerStatusPartial       LayerCollectionStatus = "partial"
	LayerStatusNotConfigured LayerCollectionStatus = "not_configured"
	LayerStatusRestricted    LayerCollectionStatus = "restricted"
	LayerStatusTimeout       LayerCollectionStatus = "timeout"
)

type ActionLink struct {
	Type          string `json:"type"` // webssh | k8s_logs | k8s_workload | k8s_tracing | terminal_replay | host_detail | database_workbench | task_history
	Label         string `json:"label"`
	RoutePath     string `json:"routePath,omitempty"`
	HostID        uint   `json:"hostId,omitempty"`
	HostName      string `json:"hostName,omitempty"`
	HostIP        string `json:"hostIp,omitempty"`
	SessionID     uint   `json:"sessionId,omitempty"`
	OffsetSeconds int    `json:"offsetSeconds,omitempty"`
	ClusterID     uint   `json:"clusterId,omitempty"`
	Namespace     string `json:"namespace,omitempty"`
	PodName       string `json:"podName,omitempty"`
	ContainerName string `json:"containerName,omitempty"`
	ServiceName   string `json:"serviceName,omitempty"`
	TraceID       string `json:"traceId,omitempty"`
	SpanID        string `json:"spanId,omitempty"`
}

type TopologyNode struct {
	Role     string      `json:"role"` // upstream | pod | workload | config | k8s_node | asset_host | hypervisor | site_gateway | downstream_db | probe
	ID       string      `json:"id"`
	Name     string      `json:"name"`
	Subtitle string      `json:"subtitle,omitempty"`
	Status   string      `json:"status"` // healthy | warning | critical | offline | unknown
	Layer    LayerKey    `json:"layer,omitempty"`
	Action   *ActionLink `json:"action,omitempty"`
}

type FormattedMetric struct {
	Label     string `json:"label"`
	ValueText string `json:"valueText"`
	State     string `json:"state"` // normal | elevated | critical
}

type EvidenceFact struct {
	ID          string            `json:"id"` // E1, E2, ...
	Layer       LayerKey          `json:"layer"`
	Timestamp   string            `json:"timestamp,omitempty"`
	Category    string            `json:"category"`
	Severity    string            `json:"severity"` // critical | warning | info | normal
	Title       string            `json:"title"`
	DetailBlock string            `json:"detailBlock,omitempty"`
	BlockLang   string            `json:"blockLang,omitempty"` // log | diff | sql | yaml | text
	Metrics     []FormattedMetric `json:"metrics,omitempty"`
	JumpLink    *ActionLink       `json:"jumpLink,omitempty"`
}

type LayerSummary struct {
	Key        LayerKey              `json:"key"`
	Title      string                `json:"title"`
	Status     LayerCollectionStatus `json:"status"`
	Headline   string                `json:"headline"`
	DurationMs int64                 `json:"durationMs"`
	Facts      []EvidenceFact        `json:"facts"`
}

type CaseMemoryBrief struct {
	ID                uint64 `json:"id"`
	SymptomTitle      string `json:"symptomTitle"`
	RootCauseCategory string `json:"rootCauseCategory"`
	ConfirmedCause    string `json:"confirmedCause"`
	ResolutionAction  string `json:"resolutionAction"`
	ConfirmedBy       string `json:"confirmedBy"`
	CreatedAt         string `json:"createdAt"`
	MatchReason       string `json:"matchReason"`
}

type ContextBundle struct {
	BundleID      string            `json:"bundleId"`
	Scenario      ScenarioType      `json:"scenario"`
	ScenarioLabel string            `json:"scenarioLabel"`
	TargetKey     string            `json:"targetKey"`
	TargetScope   string            `json:"targetScope"`
	SubjectTitle  string            `json:"subjectTitle"`
	SubjectStatus string            `json:"subjectStatus"` // critical | warning | healthy | unknown
	SubjectMeta   map[string]string `json:"subjectMeta"`
	QuickActions  []ActionLink      `json:"quickActions,omitempty"`
	WindowStart   time.Time         `json:"windowStart"`
	WindowEnd     time.Time         `json:"windowEnd"`
	CollectedAt   time.Time         `json:"collectedAt"`
	TotalCostMs   int64             `json:"totalCostMs"`
	Fingerprint   string            `json:"fingerprint"`
	TopologyChain []TopologyNode    `json:"topologyChain"`
	Layers        []LayerSummary    `json:"layers"`
	MatchedCases  []CaseMemoryBrief `json:"matchedCases"`
}

type DimensionCheck struct {
	Dimension   string   `json:"dimension"` // config_release | node_resource | network_dependency | app_runtime
	Label       string   `json:"label"`
	Verdict     string   `json:"verdict"` // confirmed | suspected | ruled_out | insufficient
	Reason      string   `json:"reason"`
	EvidenceIDs []string `json:"evidenceIds"`
}

type CausalStep struct {
	Step       int    `json:"step"`
	Stage      string `json:"stage"`
	Text       string `json:"text"`
	EvidenceID string `json:"evidenceId,omitempty"`
}

type HypothesisItem struct {
	Title            string   `json:"title"`
	Confidence       string   `json:"confidence"` // high | medium | low
	EvidenceIDs      []string `json:"evidenceIds"`
	CounterOrGap     string   `json:"counterOrGap,omitempty"`
	VerificationStep string   `json:"verificationStep,omitempty"`
}

type RecommendedCommand struct {
	Env     string `json:"env"` // k8s | linux
	Purpose string `json:"purpose"`
	Command string `json:"command"`
}

type EliminationResult struct {
	Verdict             string               `json:"verdict"`
	PrimaryCategory     string               `json:"primaryCategory"` // config_change | node_resource | network_dependency | app_runtime | unknown
	PrimaryCategoryText string               `json:"primaryCategoryText"`
	Confidence          string               `json:"confidence"` // high | medium | low
	DimensionChecks     []DimensionCheck     `json:"dimensionChecks"`
	CausalChain         []CausalStep         `json:"causalChain"`
	Hypotheses          []HypothesisItem     `json:"hypotheses"`
	RecommendedCommands []RecommendedCommand `json:"recommendedCommands"`
}

type DiagnosisResponse struct {
	RunID         uint64             `json:"runId"`
	Status        string             `json:"status"` // context_only | completed | degraded | failed
	ModelEnabled  bool               `json:"modelEnabled"`
	Cached        bool               `json:"cached"`
	Provider      string             `json:"provider,omitempty"`
	Model         string             `json:"model,omitempty"`
	ContextCostMs int64              `json:"contextCostMs"`
	LLMLatencyMs  int64              `json:"llmLatencyMs"`
	ReasoningText string             `json:"reasoningText,omitempty"`
	ErrorMessage  string             `json:"errorMessage,omitempty"`
	Bundle        ContextBundle      `json:"bundle"`
	Result        *EliminationResult `json:"result,omitempty"`
}

const ConfigKey = "aiops_settings"
const SecretKeyNamespace = "aiops_provider_key"

type Config struct {
	Enabled               bool   `json:"enabled"`
	Provider              string `json:"provider"` // deepseek | qwen | ollama | custom
	BaseURL               string `json:"baseUrl"`
	Model                 string `json:"model"`
	EnableStreaming       bool   `json:"enableStreaming"`
	TimeoutSeconds        int    `json:"timeoutSeconds"`
	AllowPrivateEndpoint  bool   `json:"allowPrivateEndpoint"`
	EnableSceneSnapshot   bool   `json:"enableSceneSnapshot"`
	SnapshotRetentionDays int    `json:"snapshotRetentionDays"`
	RunAuditRetentionDays int    `json:"runAuditRetentionDays"`
	KeyConfigured         bool   `json:"keyConfigured"`
	KeyCipher             string `json:"keyCipher,omitempty"`
}

func DefaultConfig() Config {
	return Config{
		Enabled:               false,
		Provider:              "deepseek",
		BaseURL:               "https://api.deepseek.com/v1",
		Model:                 "deepseek-chat",
		EnableStreaming:       true,
		TimeoutSeconds:        45,
		AllowPrivateEndpoint:  false,
		EnableSceneSnapshot:   true,
		SnapshotRetentionDays: 30,
		RunAuditRetentionDays: 90,
	}
}

func LoadConfig(ctx context.Context, db *gorm.DB) Config {
	cfg := DefaultConfig()
	if db == nil {
		return cfg
	}
	var row struct {
		Value string
	}
	err := db.WithContext(ctx).Table("sys_config").
		Select("value").
		Where("`key` = ? AND deleted_at IS NULL", ConfigKey).
		Limit(1).
		Scan(&row).Error
	if err != nil || row.Value == "" {
		return cfg
	}
	if err := json.Unmarshal([]byte(row.Value), &cfg); err != nil {
		return DefaultConfig()
	}
	if cfg.TimeoutSeconds < 10 || cfg.TimeoutSeconds > 120 {
		cfg.TimeoutSeconds = 45
	}
	if cfg.SnapshotRetentionDays < 3 || cfg.SnapshotRetentionDays > 180 {
		cfg.SnapshotRetentionDays = 30
	}
	if cfg.RunAuditRetentionDays < 7 || cfg.RunAuditRetentionDays > 365 {
		cfg.RunAuditRetentionDays = 90
	}
	cfg.KeyConfigured = cfg.KeyCipher != ""
	return cfg
}

// APMDownstreamTarget describes a downstream external middleware or network peer
// discovered via APM service-graph / OpenTelemetry client spans, together with
// any resolved OpsHub managed Host and Database asset IDs.
type APMDownstreamTarget struct {
	Canonical      string   `json:"canonical"`
	DisplayName    string   `json:"displayName,omitempty"`
	Alias          string   `json:"alias,omitempty"`
	MiddlewareType string   `json:"middlewareType,omitempty"`
	Endpoint       string   `json:"endpoint,omitempty"`
	ResolvedIP     string   `json:"resolvedIp,omitempty"`
	Requests       float64  `json:"requests"`
	FailedRequests float64  `json:"failedRequests"`
	RPM            float64  `json:"rpm"`
	ErrorRate      float64  `json:"errorRate"`
	AvgMs          *float64 `json:"avgMs,omitempty"`
	P95Ms          *float64 `json:"p95Ms,omitempty"`
	LinkedHostID   uint     `json:"linkedHostId,omitempty"`
	LinkedDBIDs    []uint   `json:"linkedDbIds,omitempty"`
}

// K8sNodeLink carries the resolved K8s worker node IP and APM downstream asset
// targets so the orchestrator can automatically penetrate into asset.Host,
// Prometheus, Agent Inventory, ESXi, and managed Database instances.
type K8sNodeLink struct {
	ClusterID            uint
	ClusterName          string
	NodeName             string
	NodeInternalIP       string
	NodeReady            bool
	MemoryPressure       bool
	DiskPressure         bool
	PIDPressure          bool
	NetworkUnavail       bool
	CandidateEndpoints   []string
	APMDownstreamTargets []APMDownstreamTarget
}

type APMChatInspectRequest struct {
	ClusterID        uint    `json:"clusterId"`
	Namespace        string  `json:"namespace,omitempty"`
	Action           string  `json:"action,omitempty"` // service_overview | topology_and_blast_radius | search_traces | trace_critical_path
	ServiceName      string  `json:"serviceName,omitempty"`
	ServiceNamespace string  `json:"serviceNamespace,omitempty"`
	CallerService    string  `json:"callerService,omitempty"`
	ExternalPeer     string  `json:"externalPeer,omitempty"`
	TraceID          string  `json:"traceId,omitempty"`
	SpanID           string  `json:"spanId,omitempty"`
	MinDurationMs    float64 `json:"minDurationMs,omitempty"`
	ErrorOnly        bool    `json:"errorOnly,omitempty"`
	WindowMinutes    int     `json:"windowMinutes,omitempty"`
	Limit            int     `json:"limit,omitempty"`
}

type ReverseAPMQuery struct {
	HostID     uint     `json:"hostId,omitempty"`
	HostIPs    []string `json:"hostIps,omitempty"`
	DatabaseID uint     `json:"databaseId,omitempty"`
	DBHost     string   `json:"dbHost,omitempty"`
	DBPort     int      `json:"dbPort,omitempty"`
}

type ReverseAPMCallerEdge struct {
	ServiceName      string   `json:"serviceName"`
	ServiceNamespace string   `json:"serviceNamespace,omitempty"`
	Requests         float64  `json:"requests"`
	FailedRequests   float64  `json:"failedRequests"`
	RPM              float64  `json:"rpm"`
	ErrorRate        float64  `json:"errorRate"`
	AvgMs            *float64 `json:"avgMs,omitempty"`
	P95Ms            *float64 `json:"p95Ms,omitempty"`
}

type ReverseAPMCallerFact struct {
	ClusterID         uint                   `json:"clusterId"`
	ClusterName       string                 `json:"clusterName"`
	Namespace         string                 `json:"namespace"`
	ExternalCanonical string                 `json:"externalCanonical"`
	DisplayName       string                 `json:"displayName"`
	Alias             string                 `json:"alias,omitempty"`
	MiddlewareType    string                 `json:"middlewareType,omitempty"`
	Endpoint          string                 `json:"endpoint,omitempty"`
	TotalRPM          float64                `json:"totalRpm"`
	TotalFailed       float64                `json:"totalFailed"`
	MaxErrorRate      float64                `json:"maxErrorRate"`
	MaxP95Ms          float64                `json:"maxP95Ms"`
	Callers           []ReverseAPMCallerEdge `json:"callers"`
}

type APMGrayFailureItem struct {
	ID              string          `json:"id"`
	ClusterID       uint            `json:"clusterId"`
	ClusterName     string          `json:"clusterName"`
	Namespace       string          `json:"namespace"`
	Title           string          `json:"title"`
	Severity        string          `json:"severity"` // critical | warning
	MetricLabel     string          `json:"metricLabel"`
	Summary         string          `json:"summary"`
	DiagnosisTarget DiagnosisTarget `json:"diagnosisTarget"`
}

type KubernetesContextProvider interface {
	CollectK8sContext(ctx context.Context, actor ActorContext, target DiagnosisTarget, windowStart, windowEnd time.Time) (
		subjectTitle string,
		subjectStatus string,
		subjectMeta map[string]string,
		quickActions []ActionLink,
		topo []TopologyNode,
		l1 LayerSummary,
		l2 LayerSummary,
		l3 LayerSummary,
		l5Partial []EvidenceFact,
		nodeLink *K8sNodeLink,
		err error,
	)
	InspectK8sForChat(ctx context.Context, actor ActorContext, req K8sChatInspectRequest) (string, error)
	InspectAPMForChat(ctx context.Context, actor ActorContext, req APMChatInspectRequest) (string, error)
	FindReverseAPMCallers(ctx context.Context, actor ActorContext, query ReverseAPMQuery, windowStart, windowEnd time.Time) ([]ReverseAPMCallerFact, error)
	ScanAPMGrayFailures(ctx context.Context, userID uint, isPlatformAdmin bool) ([]APMGrayFailureItem, error)
}

type K8sChatInspectRequest struct {
	ClusterID     uint   `json:"clusterId"`
	Namespace     string `json:"namespace,omitempty"`
	ResourceKind  string `json:"resourceKind,omitempty"` // Pod | Deployment | StatefulSet | DaemonSet | Node | AbnormalPods
	ResourceName  string `json:"resourceName,omitempty"`
	ContainerName string `json:"containerName,omitempty"`
	PreviousLogs  bool   `json:"previousLogs,omitempty"`
	LogKeyword    string `json:"logKeyword,omitempty"`
	TailLines     int    `json:"tailLines,omitempty"`
}

type HostSSHExecResult struct {
	HostID         uint   `json:"hostId"`
	HostName       string `json:"hostName"`
	HostIP         string `json:"hostIp"`
	ViaSiteGateway string `json:"viaSiteGateway,omitempty"`
	Command        string `json:"command"`
	Output         string `json:"output"`
	ExitCode       int    `json:"exitCode"`
	DurationMs     int64  `json:"durationMs"`
	Truncated      bool   `json:"truncated,omitempty"`
}

type HostSSHProvider interface {
	ExecuteReadOnlySSH(ctx context.Context, userID uint, isPlatformAdmin bool, hostID uint, command string, timeout time.Duration) (HostSSHExecResult, error)
}

type HostPromMetricsSummary struct {
	Available       bool
	CPUPercent      *float64
	CPUPeakPercent  *float64
	MemPercent      *float64
	MemPeakPercent  *float64
	DiskPercent     *float64
	DiskIOBusyPeak  *float64
	DiskIOAwaitPeak *float64
	NetDropRatePeak *float64
	NetErrRatePeak  *float64
	Load1           *float64
	UpStatus        *float64
	AnomalyNotes    []string
}

type MonitorContextProvider interface {
	QueryHostPromSummary(ctx context.Context, hostID uint, hostIP string, start, end time.Time) HostPromMetricsSummary
	QueryHostAppLogErrors(ctx context.Context, hostID uint, start, end time.Time, limit int) (sourceCount int, errorLines []string)
}

type DatabaseLiveEvidence struct {
	MetricsCards []FormattedMetric
	SlowQueries  []string
	LockWaits    []string
	ActiveConns  int
}

type DatabaseContextProvider interface {
	CollectLiveDatabaseEvidence(ctx context.Context, actor ActorContext, instanceID uint) (DatabaseLiveEvidence, error)
}

var (
	regMu           sync.RWMutex
	k8sProvider     KubernetesContextProvider
	monProvider     MonitorContextProvider
	dbProvider      DatabaseContextProvider
	hostSSHProvider HostSSHProvider
)

func RegisterKubernetesProvider(p KubernetesContextProvider) {
	regMu.Lock()
	defer regMu.Unlock()
	k8sProvider = p
}

func GetKubernetesProvider() KubernetesContextProvider {
	regMu.RLock()
	defer regMu.RUnlock()
	return k8sProvider
}

func RegisterMonitorProvider(p MonitorContextProvider) {
	regMu.Lock()
	defer regMu.Unlock()
	monProvider = p
}

func GetMonitorProvider() MonitorContextProvider {
	regMu.RLock()
	defer regMu.RUnlock()
	return monProvider
}

func RegisterDatabaseProvider(p DatabaseContextProvider) {
	regMu.Lock()
	defer regMu.Unlock()
	dbProvider = p
}

func GetDatabaseProvider() DatabaseContextProvider {
	regMu.RLock()
	defer regMu.RUnlock()
	return dbProvider
}

func RegisterHostSSHProvider(p HostSSHProvider) {
	regMu.Lock()
	defer regMu.Unlock()
	hostSSHProvider = p
}

func GetHostSSHProvider() HostSSHProvider {
	regMu.RLock()
	defer regMu.RUnlock()
	return hostSSHProvider
}
