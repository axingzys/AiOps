package service

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	authv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	eventsv1 "k8s.io/api/events/v1"
	storagev1 "k8s.io/api/storage/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

const (
	VolumeUsageSourceNone    = "none"
	VolumeUsageSourceUnknown = "unknown"
	usageUnavailableMessage  = "当前集群未接入 Prometheus 或 kubelet volume stats 指标不可用"

	storagePermissionAllowed = "allowed"
	storagePermissionDenied  = "denied"
	storagePermissionUnknown = "unknown"

	storageDataSourceOK            = "ok"
	storageDataSourceNotConfigured = "not_configured"
	storageDataSourceNotCollected  = "not_collected"
	storageDataSourceDenied        = "denied"
	storageDataSourcePartial       = "partial"

	storageSeverityError   = "error"
	storageSeverityWarning = "warning"
	storageSeverityInfo    = "info"
)

// StorageOverviewService aggregates Kubernetes storage resources for the storage workbench.
type StorageOverviewService struct{}

func NewStorageOverviewService() *StorageOverviewService {
	return &StorageOverviewService{}
}

type StorageOverviewQuery struct {
	Namespace            string
	StorageClass         string
	Phase                string
	Provisioner          string
	AccessMode           string
	VolumeMode           string
	UsageStatus          string
	RiskType             string
	RiskLevel            string
	RiskSeverity         string
	RiskCode             string
	Keyword              string
	Page                 int
	PageSize             int
	Limit                int
	Continue             string
	SortBy               string
	SortOrder            string
	SummaryOnly          bool
	WarningUsagePercent  float64
	CriticalUsagePercent float64
	PendingAgeHours      int
	RetainRiskEnabled    bool
	UnmountedRiskEnabled bool
	RiskRulesConfigured  bool
}

type StorageOverviewResponse struct {
	GeneratedAt     string                          `json:"generatedAt"`
	Scope           StorageScope                    `json:"scope"`
	Degraded        bool                            `json:"degraded"`
	DegradedReasons []StorageDegradedReason         `json:"degradedReasons,omitempty"`
	DataSources     StorageDataSources              `json:"dataSources"`
	Permissions     StoragePermissions              `json:"permissions"`
	DefaultClasses  *StorageDefaultClassDiagnostics `json:"defaultClassDiagnostics,omitempty"`
	Summary         StorageSummary                  `json:"summary"`
	StorageClasses  []StorageClassGroup             `json:"storageClassGroups"`
	Groups          []StorageClassGroup             `json:"groups"`
	RiskSummary     StorageRiskSummary              `json:"riskSummary"`
	FindingSummary  []StorageFindingSummary         `json:"findingSummary,omitempty"`
	UsageSummary    StorageUsageSummary             `json:"usageSummary"`
	TopRiskItems    []StorageVolumeCardItem         `json:"topRiskItems,omitempty"`
	Preview         StorageOverviewPreview          `json:"preview"`
	Page            int                             `json:"page"`
	PageSize        int                             `json:"pageSize"`
	Total           int                             `json:"total"`
}

type StorageScope struct {
	Namespace     string `json:"namespace"`
	AllNamespaces bool   `json:"allNamespaces"`
}

type StorageDegradedReason struct {
	Code    string `json:"code"`
	Scope   string `json:"scope"`
	Message string `json:"message"`
}

type StorageDataSources struct {
	KubernetesAPI string `json:"kubernetesApi"`
	Prometheus    string `json:"prometheus"`
	Metrics       string `json:"metrics"`
}

type StoragePermissions struct {
	PersistentVolumeClaims string `json:"persistentVolumeClaims"`
	PersistentVolumes      string `json:"persistentVolumes"`
	StorageClasses         string `json:"storageClasses"`
	Pods                   string `json:"pods"`
	Events                 string `json:"events"`
}

type StorageDefaultClassDiagnostics struct {
	Count                 int                       `json:"count"`
	EffectiveDefaultClass string                    `json:"effectiveDefaultClass,omitempty"`
	Reason                string                    `json:"reason"`
	Items                 []StorageDefaultClassItem `json:"items,omitempty"`
}

type StorageDefaultClassItem struct {
	Name              string `json:"name"`
	CreationTimestamp string `json:"creationTimestamp"`
}

type StorageRiskSummary struct {
	ErrorCount        int `json:"errorCount"`
	WarningCount      int `json:"warningCount"`
	NoticeCount       int `json:"noticeCount"`
	RiskObjectCount   int `json:"riskObjectCount"`
	NoticeObjectCount int `json:"noticeObjectCount"`
}

type StorageFindingSummary struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Resource string `json:"resource"`
	Count    int    `json:"count"`
	Label    string `json:"label"`
}

type StorageUsageSummary struct {
	Total             int `json:"total"`
	CollectedCount    int `json:"collectedCount"`
	PartialCount      int `json:"partialCount"`
	NotCollectedCount int `json:"notCollectedCount"`
	ErrorCount        int `json:"errorCount"`
}

type StorageNamespaceSummaryResponse struct {
	Items []StorageNamespaceSummary `json:"items"`
}

type StorageNamespaceSummary struct {
	Namespace              string `json:"namespace"`
	PVCCount               int    `json:"pvcCount"`
	BoundPVCCount          int    `json:"boundPVCCount"`
	PendingPVCCount        int    `json:"pendingPVCCount"`
	LostPVCCount           int    `json:"lostPVCCount"`
	RequestedBytes         int64  `json:"requestedBytes"`
	PVCapacityBytes        *int64 `json:"pvCapacityBytes,omitempty"`
	UsedBytes              *int64 `json:"usedBytes,omitempty"`
	UsageCollectedCount    int    `json:"usageCollectedCount"`
	UsagePartialCount      int    `json:"usagePartialCount"`
	UsageNotCollectedCount int    `json:"usageNotCollectedCount"`
	UsageErrorCount        int    `json:"usageErrorCount"`
	RiskObjectCount        int    `json:"riskObjectCount"`
	NoticeObjectCount      int    `json:"noticeObjectCount"`
}

type StorageOverviewPreview struct {
	PersistentVolumeClaims StoragePVCListPage `json:"persistentVolumeClaims"`
	PersistentVolumes      StoragePVListPage  `json:"persistentVolumes"`
}

type StoragePVCListPage struct {
	Items          []StorageVolumeCardItem `json:"items"`
	Limit          int                     `json:"limit"`
	Continue       string                  `json:"continue,omitempty"`
	TotalEstimated int                     `json:"totalEstimated"`
}

type StoragePVListPage struct {
	Items          []StoragePVListItem `json:"items"`
	Limit          int                 `json:"limit"`
	Continue       string              `json:"continue,omitempty"`
	TotalEstimated int                 `json:"totalEstimated"`
}

type StorageSummary struct {
	StorageClassCount   int    `json:"storageClassCount"`
	PVCount             int    `json:"pvCount"`
	PVCCount            int    `json:"pvcCount"`
	BoundPVCCount       int    `json:"boundPVCCount"`
	PendingPVCCount     int    `json:"pendingPVCCount"`
	TotalRequestedBytes int64  `json:"totalRequestedBytes"`
	TotalUsedBytes      *int64 `json:"totalUsedBytes,omitempty"`
	UncollectedPVCCount int    `json:"uncollectedPVCCount"`
	RiskVolumeCount     int    `json:"riskVolumeCount"`
	NoticeVolumeCount   int    `json:"noticeVolumeCount"`
	UsageSource         string `json:"usageSource"`
	LostPVCCount        int    `json:"lostPVCCount"`
	ReleasedPVCount     int    `json:"releasedPVCount"`
	FailedPVCount       int    `json:"failedPVCount"`
	RetainPVCount       int    `json:"retainPVCount"`
	UnmountedPVCCount   int    `json:"unmountedPVCCount"`
	HighUsagePVCCount   int    `json:"highUsagePVCCount"`
	RBACLimitedCount    int    `json:"rbacLimitedCount"`
}

type StorageClassGroup struct {
	StorageClassName  string                  `json:"storageClassName"`
	DisplayName       string                  `json:"displayName"`
	Provisioner       string                  `json:"provisioner,omitempty"`
	ReclaimPolicy     string                  `json:"reclaimPolicy,omitempty"`
	VolumeBindingMode string                  `json:"volumeBindingMode,omitempty"`
	AllowExpansion    bool                    `json:"allowExpansion"`
	IsDefault         bool                    `json:"isDefault"`
	DefaultClass      bool                    `json:"defaultClass"`
	PVCount           int                     `json:"pvCount"`
	PVCCount          int                     `json:"pvcCount"`
	BoundCount        int                     `json:"boundCount"`
	PendingCount      int                     `json:"pendingCount"`
	FailedCount       int                     `json:"failedCount"`
	RequestedBytes    int64                   `json:"requestedBytes"`
	UsedBytes         *int64                  `json:"usedBytes,omitempty"`
	UsageSource       string                  `json:"usageSource"`
	RiskCounts        map[string]int          `json:"riskCounts,omitempty"`
	Findings          []StorageFinding        `json:"findings,omitempty"`
	RiskReasons       []StorageFinding        `json:"riskReasons,omitempty"`
	ParametersSummary map[string]string       `json:"parametersSummary,omitempty"`
	Redaction         *StorageRedaction       `json:"redaction,omitempty"`
	MountOptions      []string                `json:"mountOptions,omitempty"`
	AllowedTopologies []string                `json:"allowedTopologies,omitempty"`
	AgeSeconds        int64                   `json:"ageSeconds"`
	Volumes           []StorageVolumeCardItem `json:"volumes,omitempty"`
}

type StorageVolumeCardItem struct {
	UID                     string              `json:"uid"`
	ResourceVersion         string              `json:"resourceVersion"`
	CreationTimestamp       string              `json:"creationTimestamp"`
	PVCName                 string              `json:"pvcName"`
	Name                    string              `json:"name"`
	Namespace               string              `json:"namespace"`
	PVName                  string              `json:"pvName,omitempty"`
	StorageClassName        string              `json:"storageClassName,omitempty"`
	StorageClass            StorageClassRef     `json:"storageClass"`
	RelationStatus          string              `json:"relationStatus"`
	RelationDegraded        bool                `json:"relationDegraded"`
	RelationDegradedReasons []string            `json:"relationDegradedReasons,omitempty"`
	Phase                   string              `json:"phase"`
	RequestedBytes          int64               `json:"requestedBytes"`
	PVCapacityBytes         *int64              `json:"pvCapacityBytes,omitempty"`
	UsedBytes               *int64              `json:"usedBytes,omitempty"`
	CapacityBytes           *int64              `json:"capacityBytes,omitempty"`
	AvailableBytes          *int64              `json:"availableBytes,omitempty"`
	UsagePercent            *float64            `json:"usagePercent,omitempty"`
	UsageSource             string              `json:"usageSource"`
	UsageCollectedAt        string              `json:"usageCollectedAt,omitempty"`
	UsageUnavailableReason  string              `json:"usageUnavailableReason,omitempty"`
	Usage                   StorageRuntimeUsage `json:"usage"`
	AccessModes             []string            `json:"accessModes"`
	VolumeMode              string              `json:"volumeMode"`
	PodCount                int                 `json:"podCount"`
	PodRefs                 StoragePodRefs      `json:"podRefs"`
	BackendType             string              `json:"backendType,omitempty"`
	BackendSummary          string              `json:"backendSummary,omitempty"`
	CreatedAt               string              `json:"createdAt,omitempty"`
	AgeSeconds              int64               `json:"ageSeconds"`
	Findings                []StorageFinding    `json:"findings,omitempty"`
	RiskReasons             []StorageFinding    `json:"riskReasons,omitempty"`
}

type StorageClassRef struct {
	Name                 string `json:"name"`
	State                string `json:"state"`
	ResolvedDefaultClass string `json:"resolvedDefaultClass,omitempty"`
}

type StorageRuntimeUsage struct {
	Measurement    string               `json:"measurement,omitempty"`
	CapacityBasis  string               `json:"capacityBasis,omitempty"`
	Backend        *StorageRuntimeUsage `json:"backend,omitempty"`
	Status         string               `json:"status"`
	Reason         string               `json:"reason,omitempty"`
	UsedBytes      *int64               `json:"usedBytes,omitempty"`
	AvailableBytes *int64               `json:"availableBytes,omitempty"`
	CapacityBytes  *int64               `json:"capacityBytes,omitempty"`
	UsagePercent   *float64             `json:"usagePercent,omitempty"`
	Source         string               `json:"source,omitempty"`
	Scope          string               `json:"scope,omitempty"`
	SharedBackend  bool                 `json:"sharedBackend,omitempty"`
	CollectedAt    string               `json:"collectedAt,omitempty"`
}

type StoragePodRefs struct {
	Status          string          `json:"status"`
	ActivePods      int             `json:"activePods"`
	TerminatingPods int             `json:"terminatingPods"`
	TerminalPods    int             `json:"terminalPods"`
	TotalPods       int             `json:"totalPods"`
	Items           []StoragePodRef `json:"items,omitempty"`
}

type StorageFinding struct {
	Code       string                 `json:"code"`
	Severity   string                 `json:"severity"`
	Scope      string                 `json:"scope"`
	Message    string                 `json:"message"`
	Suggestion string                 `json:"suggestion,omitempty"`
	Evidence   map[string]interface{} `json:"evidence,omitempty"`
	Type       string                 `json:"type,omitempty"`
	Level      string                 `json:"level,omitempty"`
}

type VolumeRiskReason = StorageFinding

type StorageRedaction struct {
	RedactedKeys   int  `json:"redactedKeys"`
	HiddenByPolicy bool `json:"hiddenByPolicy"`
}

type StoragePVListItem struct {
	UID               string             `json:"uid"`
	ResourceVersion   string             `json:"resourceVersion"`
	CreationTimestamp string             `json:"creationTimestamp"`
	Name              string             `json:"name"`
	Phase             string             `json:"phase"`
	StorageClassName  string             `json:"storageClassName,omitempty"`
	ClaimRef          *StorageClaimRef   `json:"claimRef,omitempty"`
	RelationStatus    string             `json:"relationStatus"`
	CapacityBytes     *int64             `json:"capacityBytes,omitempty"`
	VolumeMode        string             `json:"volumeMode,omitempty"`
	AccessModes       []string           `json:"accessModes"`
	ReclaimPolicy     string             `json:"reclaimPolicy,omitempty"`
	Backend           StorageBackendInfo `json:"backend"`
	Findings          []StorageFinding   `json:"findings,omitempty"`
	RiskReasons       []StorageFinding   `json:"riskReasons,omitempty"`
}

type StorageVolumeDetailResponse struct {
	PVC          StoragePVCDetail         `json:"pvc"`
	PV           *StoragePVDetail         `json:"pv,omitempty"`
	StorageClass *StorageClassDetail      `json:"storageClass,omitempty"`
	Backend      StorageBackendInfo       `json:"backend"`
	Pods         []StoragePodRef          `json:"pods"`
	VolumeUses   []StoragePodVolumeUse    `json:"volumeUses,omitempty"`
	Events       []StorageEvent           `json:"events"`
	Usage        StorageUsage             `json:"usage"`
	Permissions  StorageVolumePermissions `json:"permissions"`
	Source       *StoragePVCSource        `json:"source,omitempty"`
	Findings     []StorageFinding         `json:"findings,omitempty"`
	RiskReasons  []StorageFinding         `json:"riskReasons,omitempty"`
}

type StoragePodVolumeUse struct {
	PodNamespace  string `json:"podNamespace"`
	PodName       string `json:"podName"`
	WorkloadKind  string `json:"workloadKind,omitempty"`
	WorkloadName  string `json:"workloadName,omitempty"`
	ContainerName string `json:"containerName,omitempty"`
	VolumeName    string `json:"volumeName"`
	MountPath     string `json:"mountPath,omitempty"`
	DevicePath    string `json:"devicePath,omitempty"`
	ReadOnly      bool   `json:"readOnly,omitempty"`
	NodeName      string `json:"nodeName,omitempty"`
	Phase         string `json:"phase,omitempty"`
	Terminating   bool   `json:"terminating,omitempty"`
}

type StoragePVCSource struct {
	DataSource    map[string]string      `json:"dataSource,omitempty"`
	DataSourceRef map[string]string      `json:"dataSourceRef,omitempty"`
	Selector      map[string]interface{} `json:"selector,omitempty"`
	VolumeName    string                 `json:"volumeName,omitempty"`
	BindingMode   string                 `json:"bindingMode"`
}

type StoragePVCDetail struct {
	UID                       string                `json:"uid"`
	ResourceVersion           string                `json:"resourceVersion"`
	Name                      string                `json:"name"`
	Namespace                 string                `json:"namespace"`
	Phase                     string                `json:"phase"`
	RequestedBytes            int64                 `json:"requestedBytes"`
	CapacityBytes             *int64                `json:"capacityBytes,omitempty"`
	AccessModes               []string              `json:"accessModes"`
	VolumeMode                string                `json:"volumeMode"`
	VolumeAttributesClassName string                `json:"volumeAttributesClassName,omitempty"`
	StorageClassName          string                `json:"storageClassName,omitempty"`
	StorageClass              StorageClassRef       `json:"storageClass"`
	PVName                    string                `json:"pvName,omitempty"`
	RelationStatus            string                `json:"relationStatus"`
	CreatedAt                 string                `json:"createdAt,omitempty"`
	Conditions                []StoragePVCCondition `json:"conditions,omitempty"`
	AllocatedResources        map[string]int64      `json:"allocatedResources,omitempty"`
	AllocatedResourceStatuses map[string]string     `json:"allocatedResourceStatuses,omitempty"`
	Labels                    map[string]string     `json:"labels,omitempty"`
	Annotations               map[string]string     `json:"annotations,omitempty"`
}

type StoragePVDetail struct {
	UID              string              `json:"uid"`
	ResourceVersion  string              `json:"resourceVersion"`
	Name             string              `json:"name"`
	Phase            string              `json:"phase"`
	CapacityBytes    *int64              `json:"capacityBytes,omitempty"`
	AccessModes      []string            `json:"accessModes"`
	ReclaimPolicy    string              `json:"reclaimPolicy,omitempty"`
	StorageClassName string              `json:"storageClassName,omitempty"`
	VolumeMode       string              `json:"volumeMode,omitempty"`
	ClaimRef         *StorageClaimRef    `json:"claimRef,omitempty"`
	NodeAffinity     []StorageNodeSelect `json:"nodeAffinity,omitempty"`
	CreatedAt        string              `json:"createdAt,omitempty"`
}

type StorageClassDetail struct {
	Name                 string            `json:"name"`
	Provisioner          string            `json:"provisioner,omitempty"`
	ReclaimPolicy        string            `json:"reclaimPolicy,omitempty"`
	VolumeBindingMode    string            `json:"volumeBindingMode,omitempty"`
	AllowVolumeExpansion bool              `json:"allowVolumeExpansion"`
	IsDefault            bool              `json:"isDefault"`
	DefaultClass         bool              `json:"defaultClass"`
	CreatedAt            string            `json:"createdAt,omitempty"`
	ParametersSummary    map[string]string `json:"parametersSummary,omitempty"`
	Redaction            *StorageRedaction `json:"redaction,omitempty"`
	MountOptions         []string          `json:"mountOptions,omitempty"`
	AllowedTopologies    []string          `json:"allowedTopologies,omitempty"`
}

type StorageClassDetailResponse struct {
	StorageClass *StorageClassDetail      `json:"storageClass,omitempty"`
	PVCPreview   []StorageVolumeCardItem  `json:"pvcPreview,omitempty"`
	PVPreview    []StoragePVListItem      `json:"pvPreview,omitempty"`
	Findings     []StorageFinding         `json:"findings,omitempty"`
	Permissions  StorageVolumePermissions `json:"permissions"`
}

type StorageClaimRef struct {
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name,omitempty"`
	UID       string `json:"uid,omitempty"`
}

type StorageNodeSelect struct {
	Key      string   `json:"key"`
	Operator string   `json:"operator"`
	Values   []string `json:"values,omitempty"`
}

type StorageBackendInfo struct {
	Type    string            `json:"type"`
	Summary string            `json:"summary,omitempty"`
	Fields  map[string]string `json:"fields,omitempty"`
}

type StoragePodRef struct {
	UID             string `json:"uid,omitempty"`
	ResourceVersion string `json:"resourceVersion,omitempty"`
	Namespace       string `json:"namespace"`
	Name            string `json:"name"`
	NodeName        string `json:"nodeName,omitempty"`
	Phase           string `json:"phase,omitempty"`
	Workload        string `json:"workload,omitempty"`
	CreatedAt       string `json:"createdAt,omitempty"`
	Terminating     bool   `json:"terminating,omitempty"`
}

type StorageEvent struct {
	UID               string `json:"uid,omitempty"`
	InvolvedUID       string `json:"involvedUID,omitempty"`
	CollectedAt       string `json:"collectedAt,omitempty"`
	ReceivedAt        string `json:"receivedAt,omitempty"`
	TimeBasis         string `json:"timeBasis,omitempty"`
	Type              string `json:"type"`
	Reason            string `json:"reason"`
	Message           string `json:"message"`
	Source            string `json:"source,omitempty"`
	Count             int32  `json:"count"`
	FirstTimestamp    string `json:"firstTimestamp,omitempty"`
	LastTimestamp     string `json:"lastTimestamp,omitempty"`
	InvolvedKind      string `json:"involvedKind,omitempty"`
	InvolvedName      string `json:"involvedName,omitempty"`
	InvolvedNamespace string `json:"involvedNamespace,omitempty"`
}

type StoragePVCCondition struct {
	Type               string `json:"type"`
	Status             string `json:"status"`
	Reason             string `json:"reason,omitempty"`
	Message            string `json:"message,omitempty"`
	LastTransitionTime string `json:"lastTransitionTime,omitempty"`
}

type StorageUsage struct {
	RequestedBytes         int64    `json:"requestedBytes"`
	UsedBytes              *int64   `json:"usedBytes,omitempty"`
	CapacityBytes          *int64   `json:"capacityBytes,omitempty"`
	AvailableBytes         *int64   `json:"availableBytes,omitempty"`
	UsagePercent           *float64 `json:"usagePercent,omitempty"`
	UsageSource            string   `json:"usageSource"`
	UsageCollectedAt       string   `json:"usageCollectedAt,omitempty"`
	UsageUnavailableReason string   `json:"usageUnavailableReason,omitempty"`
	Status                 string   `json:"status"`
	Reason                 string   `json:"reason,omitempty"`
	Source                 string   `json:"source,omitempty"`
	Scope                  string   `json:"scope,omitempty"`
	SharedBackend          bool     `json:"sharedBackend,omitempty"`
	CollectedAt            string   `json:"collectedAt,omitempty"`
}

type StorageVolumePermissions struct {
	PersistentVolumes string `json:"persistentVolumes,omitempty"`
	StorageClasses    string `json:"storageClasses,omitempty"`
	Pods              string `json:"pods,omitempty"`
	Events            string `json:"events,omitempty"`
	Reason            string `json:"reason,omitempty"`
}

type StorageDiagnosticsResponse struct {
	Summary StorageDiagnosticsSummary `json:"summary"`
	Checks  []StorageDiagnosticCheck  `json:"checks"`
}

type StorageDiagnosticsSummary struct {
	PVCCount            int `json:"pvcCount"`
	UncollectedPVCCount int `json:"uncollectedPVCCount"`
	RiskVolumeCount     int `json:"riskVolumeCount"`
	PendingPVCCount     int `json:"pendingPVCCount"`
	RetainPVCount       int `json:"retainPVCount"`
	UnmountedPVCCount   int `json:"unmountedPVCCount"`
	LostPVCCount        int `json:"lostPVCCount"`
	ReleasedPVCount     int `json:"releasedPVCount"`
	FailedPVCount       int `json:"failedPVCount"`
	HighUsagePVCCount   int `json:"highUsagePVCCount"`
	RBACLimitedCount    int `json:"rbacLimitedCount"`
}

type StorageDiagnosticCheck struct {
	Key      string `json:"key"`
	Title    string `json:"title"`
	Status   string `json:"status"`
	Message  string `json:"message"`
	Severity string `json:"severity"`
}

func (s *StorageOverviewService) BuildOverview(ctx context.Context, clientset kubernetes.Interface, query StorageOverviewQuery) (*StorageOverviewResponse, error) {
	query = normalizeStorageOverviewQuery(query)
	generatedAt := time.Now().UTC().Format(time.RFC3339)

	pvcs, err := s.listPVCs(ctx, clientset, query.Namespace)
	if err != nil {
		return nil, err
	}
	pvs, pvListErr := clientset.CoreV1().PersistentVolumes().List(ctx, metav1.ListOptions{})
	if pvListErr != nil && !apierrors.IsForbidden(pvListErr) {
		return nil, pvListErr
	}
	if pvs == nil {
		pvs = &corev1.PersistentVolumeList{}
	}
	storageClasses, scListErr := clientset.StorageV1().StorageClasses().List(ctx, metav1.ListOptions{})
	if scListErr != nil && !apierrors.IsForbidden(scListErr) {
		return nil, scListErr
	}
	if storageClasses == nil {
		storageClasses = &storagev1.StorageClassList{}
	}
	pods, podListErr := s.listPods(ctx, clientset, query.Namespace)
	if podListErr != nil && !apierrors.IsForbidden(podListErr) {
		return nil, podListErr
	}
	if pods == nil {
		pods = &corev1.PodList{}
	}

	pvByName := make(map[string]*corev1.PersistentVolume)
	pvCountBySC := make(map[string]int)
	for i := range pvs.Items {
		pv := &pvs.Items[i]
		pvByName[pv.Name] = pv
		pvCountBySC[storageClassNameFromPV(pv)]++
	}

	scByName := make(map[string]*storagev1.StorageClass)
	for i := range storageClasses.Items {
		sc := &storageClasses.Items[i]
		scByName[sc.Name] = sc
	}
	defaultClassName := effectiveDefaultStorageClass(storageClasses.Items)
	defaultClassDiagnostics := defaultStorageClassDiagnostics(storageClasses.Items)
	if apierrors.IsForbidden(scListErr) {
		defaultClassDiagnostics = nil
	}

	podRefsByPVC := buildPVCUsageMap(pods.Items)
	items := make([]StorageVolumeCardItem, 0, len(pvcs.Items))
	for i := range pvcs.Items {
		pvc := &pvcs.Items[i]
		pv := pvByName[pvc.Spec.VolumeName]
		refs := podRefsByPVC[pvcKey(pvc.Namespace, pvc.Name)]
		podRefStatus := "collected"
		if apierrors.IsForbidden(podListErr) {
			podRefStatus = "denied"
		}
		item := s.buildVolumeItem(pvc, pv, scByName[storageClassNameFromPVC(pvc)], refs, podRefStatus, defaultClassName, pvListErr, scListErr, query)
		if !s.matchOverviewFilters(item, pv, scByName[item.StorageClassName], query) {
			continue
		}
		items = append(items, item)
	}

	sortVolumeItems(items, query)

	summary := buildStorageSummary(items, len(scByName), len(pvByName))
	total := len(items)
	pageItems, nextContinue := paginateVolumeItems(items, query.Page, query.PageSize)
	pvItems := buildPVListItems(pvs.Items, pvcs.Items, query)
	sortPVItems(pvItems, query)
	rawGroups := s.groupVolumeItems(items, scByName, pvCountBySC, shouldIncludeEmptyStorageClasses(query))
	findingSummary := buildFindingSummary(items, pvItems, rawGroups, defaultClassDiagnostics)
	groups := stripStorageClassGroupVolumes(rawGroups)
	pvPreviewItems, pvNextContinue := paginatePVItems(pvItems, query.Page, query.PageSize)
	permissions := s.probeStoragePermissions(ctx, clientset, query.Namespace, pvListErr, scListErr, podListErr, nil)
	degradedReasons := buildStorageDegradedReasons(permissions)
	dataSources := StorageDataSources{
		KubernetesAPI: storageDataSourceOK,
		Prometheus:    storageDataSourceNotConfigured,
		Metrics:       storageDataSourceNotCollected,
	}
	topItems := topRiskItems(items, 10)
	if query.SummaryOnly {
		pageItems = []StorageVolumeCardItem{}
		nextContinue = ""
		pvPreviewItems = []StoragePVListItem{}
		pvNextContinue = ""
		groups = []StorageClassGroup{}
		topItems = nil
	}

	return &StorageOverviewResponse{
		GeneratedAt:     generatedAt,
		Scope:           storageScope(query.Namespace),
		Degraded:        len(degradedReasons) > 0,
		DegradedReasons: degradedReasons,
		DataSources:     dataSources,
		Permissions:     permissions,
		DefaultClasses:  defaultClassDiagnostics,
		Summary:         summary,
		StorageClasses:  groups,
		Groups:          groups,
		RiskSummary:     buildRiskSummary(items),
		FindingSummary:  findingSummary,
		UsageSummary:    buildUsageSummary(items),
		TopRiskItems:    topItems,
		Preview: StorageOverviewPreview{
			PersistentVolumeClaims: StoragePVCListPage{Items: pageItems, Limit: query.PageSize, Continue: nextContinue, TotalEstimated: total},
			PersistentVolumes:      StoragePVListPage{Items: pvPreviewItems, Limit: query.PageSize, Continue: pvNextContinue, TotalEstimated: len(pvItems)},
		},
		Page:     query.Page,
		PageSize: query.PageSize,
		Total:    total,
	}, nil
}

func (s *StorageOverviewService) BuildPVCPage(ctx context.Context, clientset kubernetes.Interface, query StorageOverviewQuery) (*StoragePVCListPage, error) {
	query = normalizeStorageOverviewQuery(query)

	pvcs, err := s.listPVCs(ctx, clientset, query.Namespace)
	if err != nil {
		return nil, err
	}
	pvs, pvListErr := clientset.CoreV1().PersistentVolumes().List(ctx, metav1.ListOptions{})
	if pvListErr != nil && !apierrors.IsForbidden(pvListErr) {
		return nil, pvListErr
	}
	if pvs == nil {
		pvs = &corev1.PersistentVolumeList{}
	}
	storageClasses, scListErr := clientset.StorageV1().StorageClasses().List(ctx, metav1.ListOptions{})
	if scListErr != nil && !apierrors.IsForbidden(scListErr) {
		return nil, scListErr
	}
	if storageClasses == nil {
		storageClasses = &storagev1.StorageClassList{}
	}
	pods, podListErr := s.listPods(ctx, clientset, query.Namespace)
	if podListErr != nil && !apierrors.IsForbidden(podListErr) {
		return nil, podListErr
	}
	if pods == nil {
		pods = &corev1.PodList{}
	}

	pvByName := make(map[string]*corev1.PersistentVolume)
	for i := range pvs.Items {
		pv := &pvs.Items[i]
		pvByName[pv.Name] = pv
	}
	scByName := make(map[string]*storagev1.StorageClass)
	for i := range storageClasses.Items {
		sc := &storageClasses.Items[i]
		scByName[sc.Name] = sc
	}
	defaultClassName := effectiveDefaultStorageClass(storageClasses.Items)
	podRefsByPVC := buildPVCUsageMap(pods.Items)
	podRefStatus := "collected"
	if apierrors.IsForbidden(podListErr) {
		podRefStatus = "denied"
	}

	items := make([]StorageVolumeCardItem, 0, len(pvcs.Items))
	for i := range pvcs.Items {
		pvc := &pvcs.Items[i]
		pv := pvByName[pvc.Spec.VolumeName]
		item := s.buildVolumeItem(
			pvc,
			pv,
			scByName[storageClassNameFromPVC(pvc)],
			podRefsByPVC[pvcKey(pvc.Namespace, pvc.Name)],
			podRefStatus,
			defaultClassName,
			pvListErr,
			scListErr,
			query,
		)
		if !s.matchOverviewFilters(item, pv, scByName[item.StorageClassName], query) {
			continue
		}
		items = append(items, item)
	}

	sortVolumeItems(items, query)
	pageItems, nextContinue := paginateVolumeItems(items, query.Page, query.PageSize)
	return &StoragePVCListPage{Items: pageItems, Limit: query.PageSize, Continue: nextContinue, TotalEstimated: len(items)}, nil
}

func (s *StorageOverviewService) BuildNamespaceSummaries(ctx context.Context, clientset kubernetes.Interface, query StorageOverviewQuery) (*StorageNamespaceSummaryResponse, error) {
	query = normalizeStorageOverviewQuery(query)

	pvcs, err := s.listPVCs(ctx, clientset, query.Namespace)
	if err != nil {
		return nil, err
	}
	pvs, pvListErr := clientset.CoreV1().PersistentVolumes().List(ctx, metav1.ListOptions{})
	if pvListErr != nil && !apierrors.IsForbidden(pvListErr) {
		return nil, pvListErr
	}
	if pvs == nil {
		pvs = &corev1.PersistentVolumeList{}
	}
	storageClasses, scListErr := clientset.StorageV1().StorageClasses().List(ctx, metav1.ListOptions{})
	if scListErr != nil && !apierrors.IsForbidden(scListErr) {
		return nil, scListErr
	}
	if storageClasses == nil {
		storageClasses = &storagev1.StorageClassList{}
	}
	pods, podListErr := s.listPods(ctx, clientset, query.Namespace)
	if podListErr != nil && !apierrors.IsForbidden(podListErr) {
		return nil, podListErr
	}
	if pods == nil {
		pods = &corev1.PodList{}
	}

	pvByName := make(map[string]*corev1.PersistentVolume)
	for i := range pvs.Items {
		pv := &pvs.Items[i]
		pvByName[pv.Name] = pv
	}
	scByName := make(map[string]*storagev1.StorageClass)
	for i := range storageClasses.Items {
		sc := &storageClasses.Items[i]
		scByName[sc.Name] = sc
	}
	defaultClassName := effectiveDefaultStorageClass(storageClasses.Items)
	podRefsByPVC := buildPVCUsageMap(pods.Items)
	podRefStatus := "collected"
	if apierrors.IsForbidden(podListErr) {
		podRefStatus = "denied"
	}

	byNamespace := make(map[string]*StorageNamespaceSummary)
	for i := range pvcs.Items {
		pvc := &pvcs.Items[i]
		pv := pvByName[pvc.Spec.VolumeName]
		item := s.buildVolumeItem(
			pvc,
			pv,
			scByName[storageClassNameFromPVC(pvc)],
			podRefsByPVC[pvcKey(pvc.Namespace, pvc.Name)],
			podRefStatus,
			defaultClassName,
			pvListErr,
			scListErr,
			query,
		)
		if !s.matchOverviewFilters(item, pv, scByName[item.StorageClassName], query) {
			continue
		}
		summary := byNamespace[item.Namespace]
		if summary == nil {
			summary = &StorageNamespaceSummary{Namespace: item.Namespace}
			byNamespace[item.Namespace] = summary
		}
		summary.PVCCount++
		summary.RequestedBytes += item.RequestedBytes
		switch item.Phase {
		case string(corev1.ClaimBound):
			summary.BoundPVCCount++
		case string(corev1.ClaimPending):
			summary.PendingPVCCount++
		case string(corev1.ClaimLost):
			summary.LostPVCCount++
		}
		if capacity := firstStorageInt64Ptr(item.PVCapacityBytes, item.CapacityBytes); capacity != nil {
			addInt64Ptr(&summary.PVCapacityBytes, *capacity)
		}
		if item.UsedBytes != nil {
			addInt64Ptr(&summary.UsedBytes, *item.UsedBytes)
		}
		switch item.Usage.Status {
		case "collected":
			summary.UsageCollectedCount++
		case "partial":
			summary.UsagePartialCount++
		case "error":
			summary.UsageErrorCount++
		default:
			summary.UsageNotCollectedCount++
		}
		if hasRiskSeverity(item) {
			summary.RiskObjectCount++
		}
		if hasNoticeSeverity(item) {
			summary.NoticeObjectCount++
		}
	}

	items := make([]StorageNamespaceSummary, 0, len(byNamespace))
	for _, summary := range byNamespace {
		items = append(items, *summary)
	}
	sortNamespaceSummaries(items, query)
	return &StorageNamespaceSummaryResponse{Items: items}, nil
}

func firstStorageInt64Ptr(values ...*int64) *int64 {
	for _, value := range values {
		if value != nil {
			return value
		}
	}
	return nil
}

func addInt64Ptr(target **int64, value int64) {
	if *target == nil {
		next := int64(0)
		*target = &next
	}
	**target += value
}

func sortNamespaceSummaries(items []StorageNamespaceSummary, query StorageOverviewQuery) {
	sort.SliceStable(items, func(i, j int) bool {
		left := items[i]
		right := items[j]
		desc := query.SortOrder != "asc"
		switch query.SortBy {
		case "namespace", "name":
			if desc {
				return left.Namespace > right.Namespace
			}
			return left.Namespace < right.Namespace
		case "pvcCount":
			if left.PVCCount != right.PVCCount {
				if desc {
					return left.PVCCount > right.PVCCount
				}
				return left.PVCCount < right.PVCCount
			}
		case "risk", "riskSeverity":
			leftRisk := left.RiskObjectCount
			rightRisk := right.RiskObjectCount
			if leftRisk != rightRisk {
				if desc {
					return leftRisk > rightRisk
				}
				return leftRisk < rightRisk
			}
		default:
			if left.RequestedBytes != right.RequestedBytes {
				if desc {
					return left.RequestedBytes > right.RequestedBytes
				}
				return left.RequestedBytes < right.RequestedBytes
			}
		}
		return left.Namespace < right.Namespace
	})
}

func (s *StorageOverviewService) BuildPVPage(ctx context.Context, clientset kubernetes.Interface, query StorageOverviewQuery) (*StoragePVListPage, error) {
	query = normalizeStorageOverviewQuery(query)

	pvs, err := clientset.CoreV1().PersistentVolumes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	pvcs, pvcErr := s.listPVCs(ctx, clientset, "")
	if pvcErr != nil && !apierrors.IsForbidden(pvcErr) {
		return nil, pvcErr
	}
	if pvcs == nil {
		pvcs = &corev1.PersistentVolumeClaimList{}
	}

	items := buildPVListItems(pvs.Items, pvcs.Items, query)
	sortPVItems(items, query)
	pageItems, nextContinue := paginatePVItems(items, query.Page, query.PageSize)
	return &StoragePVListPage{Items: pageItems, Limit: query.PageSize, Continue: nextContinue, TotalEstimated: len(items)}, nil
}

func (s *StorageOverviewService) BuildStorageClassGroups(ctx context.Context, clientset kubernetes.Interface, query StorageOverviewQuery) ([]StorageClassGroup, *StorageDefaultClassDiagnostics, error) {
	query = normalizeStorageOverviewQuery(query)

	storageClasses, err := clientset.StorageV1().StorageClasses().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, nil, err
	}
	pvs, pvErr := clientset.CoreV1().PersistentVolumes().List(ctx, metav1.ListOptions{})
	if pvErr != nil && !apierrors.IsForbidden(pvErr) {
		return nil, nil, pvErr
	}
	if pvs == nil {
		pvs = &corev1.PersistentVolumeList{}
	}
	pvcs, pvcErr := s.listPVCs(ctx, clientset, query.Namespace)
	if pvcErr != nil && !apierrors.IsForbidden(pvcErr) {
		return nil, nil, pvcErr
	}
	if pvcs == nil {
		pvcs = &corev1.PersistentVolumeClaimList{}
	}

	pvByName := make(map[string]*corev1.PersistentVolume)
	pvCountBySC := make(map[string]int)
	for i := range pvs.Items {
		pv := &pvs.Items[i]
		pvByName[pv.Name] = pv
		pvCountBySC[storageClassNameFromPV(pv)]++
	}
	scByName := make(map[string]*storagev1.StorageClass)
	for i := range storageClasses.Items {
		sc := &storageClasses.Items[i]
		scByName[sc.Name] = sc
	}
	defaultClassName := effectiveDefaultStorageClass(storageClasses.Items)

	items := make([]StorageVolumeCardItem, 0, len(pvcs.Items))
	for i := range pvcs.Items {
		pvc := &pvcs.Items[i]
		pv := pvByName[pvc.Spec.VolumeName]
		item := s.buildVolumeItem(pvc, pv, scByName[storageClassNameFromPVC(pvc)], nil, "unknown", defaultClassName, pvErr, nil, query)
		if !s.matchOverviewFilters(item, pv, scByName[item.StorageClassName], query) {
			continue
		}
		items = append(items, item)
	}

	groups := stripStorageClassGroupVolumes(s.groupVolumeItems(items, scByName, pvCountBySC, true))
	return groups, defaultStorageClassDiagnostics(storageClasses.Items), nil
}

func (s *StorageOverviewService) BuildStorageClassDetail(ctx context.Context, clientset kubernetes.Interface, name string) (*StorageClassDetailResponse, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("storageClass name is required")
	}
	sc, err := clientset.StorageV1().StorageClasses().Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	query := StorageOverviewQuery{StorageClass: name, Limit: 10, SortBy: "risk", SortOrder: "desc"}
	pvcPage, pvcErr := s.BuildPVCPage(ctx, clientset, query)
	if pvcErr != nil && !apierrors.IsForbidden(pvcErr) {
		return nil, pvcErr
	}
	pvPage, pvErr := s.BuildPVPage(ctx, clientset, query)
	if pvErr != nil && !apierrors.IsForbidden(pvErr) {
		return nil, pvErr
	}
	groups, _, groupErr := s.BuildStorageClassGroups(ctx, clientset, query)
	if groupErr != nil && !apierrors.IsForbidden(groupErr) {
		return nil, groupErr
	}
	var findings []StorageFinding
	for _, group := range groups {
		if group.StorageClassName == name {
			findings = group.Findings
			break
		}
	}
	response := &StorageClassDetailResponse{
		StorageClass: buildStorageClassDetail(sc),
		Findings:     findings,
		Permissions: StorageVolumePermissions{
			PersistentVolumes: permissionStatusFromErr(pvErr),
			StorageClasses:    storagePermissionAllowed,
		},
	}
	if pvcPage != nil {
		response.PVCPreview = pvcPage.Items
	}
	if pvPage != nil {
		response.PVPreview = pvPage.Items
	}
	return response, nil
}

func (s *StorageOverviewService) BuildVolumeDetail(ctx context.Context, clientset kubernetes.Interface, namespace string, pvcName string) (*StorageVolumeDetailResponse, error) {
	pvc, err := clientset.CoreV1().PersistentVolumeClaims(namespace).Get(ctx, pvcName, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}

	var pv *corev1.PersistentVolume
	var pvGetErr error
	if pvc.Spec.VolumeName != "" {
		if pvObj, getErr := clientset.CoreV1().PersistentVolumes().Get(ctx, pvc.Spec.VolumeName, metav1.GetOptions{}); getErr == nil {
			pv = pvObj
		} else if !apierrors.IsForbidden(getErr) && !apierrors.IsNotFound(getErr) {
			return nil, getErr
		} else {
			pvGetErr = getErr
		}
	}

	var sc *storagev1.StorageClass
	scName := storageClassNameFromPVC(pvc)
	var scGetErr error
	if scName != "" {
		if scObj, getErr := clientset.StorageV1().StorageClasses().Get(ctx, scName, metav1.GetOptions{}); getErr == nil {
			sc = scObj
		} else if !apierrors.IsForbidden(getErr) && !apierrors.IsNotFound(getErr) {
			return nil, getErr
		} else {
			scGetErr = getErr
		}
	}

	pods, podErr := s.listPods(ctx, clientset, namespace)
	if podErr != nil && !apierrors.IsForbidden(podErr) {
		return nil, podErr
	}
	if pods == nil {
		pods = &corev1.PodList{}
	}
	podRefs := buildPVCUsageMap(pods.Items)[pvcKey(namespace, pvcName)]
	events, eventErr := s.listEventsForObjectUID(ctx, clientset, namespace, "PersistentVolumeClaim", pvcName, string(pvc.UID))
	if eventErr != nil && !apierrors.IsForbidden(eventErr) {
		return nil, eventErr
	}
	if events == nil {
		events = []StorageEvent{}
	}

	podRefStatus := "collected"
	if apierrors.IsForbidden(podErr) {
		podRefStatus = "denied"
	}
	defaultClassName := ""
	if pvc.Spec.StorageClassName == nil {
		if storageClasses, listErr := clientset.StorageV1().StorageClasses().List(ctx, metav1.ListOptions{}); listErr == nil {
			defaultClassName = effectiveDefaultStorageClass(storageClasses.Items)
		}
	} else if sc != nil && storageClassIsDefault(sc) {
		defaultClassName = sc.Name
	}
	card := s.buildVolumeItem(pvc, pv, sc, podRefs, podRefStatus, defaultClassName, pvGetErr, scGetErr, normalizeStorageOverviewQuery(StorageOverviewQuery{}))
	if !apierrors.IsForbidden(eventErr) {
		events = append(events, s.listRelatedEvents(ctx, clientset, pv, podRefs)...)
	}
	sortStorageEvents(events)
	return &StorageVolumeDetailResponse{
		PVC:          buildPVCDetail(pvc, card),
		PV:           buildPVDetail(pv),
		StorageClass: buildStorageClassDetail(sc),
		Backend:      backendInfoFromPV(pv),
		Pods:         card.PodRefs.Items,
		VolumeUses:   buildPVCVolumeUses(pods.Items, namespace, pvcName),
		Events:       events,
		Usage: StorageUsage{
			RequestedBytes:         card.RequestedBytes,
			UsedBytes:              card.UsedBytes,
			CapacityBytes:          card.CapacityBytes,
			AvailableBytes:         card.AvailableBytes,
			UsagePercent:           card.UsagePercent,
			UsageSource:            card.UsageSource,
			UsageCollectedAt:       card.UsageCollectedAt,
			UsageUnavailableReason: card.UsageUnavailableReason,
			Status:                 card.Usage.Status,
			Reason:                 card.Usage.Reason,
			Source:                 card.Usage.Source,
			Scope:                  card.Usage.Scope,
			SharedBackend:          card.Usage.SharedBackend,
			CollectedAt:            card.Usage.CollectedAt,
		},
		Permissions: StorageVolumePermissions{
			PersistentVolumes: permissionStatusFromErr(pvGetErr),
			StorageClasses:    permissionStatusFromErr(scGetErr),
			Pods:              permissionStatusFromErr(podErr),
			Events:            permissionStatusFromErr(eventErr),
		},
		Source:      buildPVCSource(pvc),
		Findings:    card.Findings,
		RiskReasons: card.RiskReasons,
	}, nil
}

func (s *StorageOverviewService) BuildPVDetail(ctx context.Context, clientset kubernetes.Interface, name string) (*StoragePVListItem, error) {
	pv, err := clientset.CoreV1().PersistentVolumes().Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	pvcs, listErr := s.listPVCs(ctx, clientset, "")
	if listErr != nil && !apierrors.IsForbidden(listErr) {
		return nil, listErr
	}
	if pvcs == nil {
		pvcs = &corev1.PersistentVolumeClaimList{}
	}
	pvcByUID := make(map[string]*corev1.PersistentVolumeClaim)
	for i := range pvcs.Items {
		pvc := &pvcs.Items[i]
		pvcByUID[string(pvc.UID)] = pvc
	}
	item := buildPVListItem(pv, pvcByUID)
	return &item, nil
}

func (s *StorageOverviewService) BuildDiagnostics(ctx context.Context, clientset kubernetes.Interface, query StorageOverviewQuery) (*StorageDiagnosticsResponse, error) {
	query.Page = 1
	query.PageSize = 500
	overview, err := s.BuildOverview(ctx, clientset, query)
	if err != nil {
		return nil, err
	}

	summary := StorageDiagnosticsSummary{
		PVCCount:            overview.Summary.PVCCount,
		UncollectedPVCCount: overview.Summary.UncollectedPVCCount,
		RiskVolumeCount:     overview.Summary.RiskVolumeCount,
		PendingPVCCount:     overview.Summary.PendingPVCCount,
		RetainPVCount:       overview.Summary.RetainPVCount,
		UnmountedPVCCount:   overview.Summary.UnmountedPVCCount,
		LostPVCCount:        overview.Summary.LostPVCCount,
		ReleasedPVCount:     overview.Summary.ReleasedPVCount,
		FailedPVCount:       overview.Summary.FailedPVCount,
		HighUsagePVCCount:   overview.Summary.HighUsagePVCCount,
		RBACLimitedCount:    overview.Summary.RBACLimitedCount,
	}
	checks := []StorageDiagnosticCheck{
		{
			Key:      "prometheus",
			Title:    "容量指标",
			Status:   "info",
			Severity: storageSeverityInfo,
			Message:  usageUnavailableMessage,
		},
		{
			Key:      "metrics_missing",
			Title:    "未采集 PVC",
			Status:   diagnosticStatus(summary.UncollectedPVCCount == 0),
			Severity: diagnosticSeverity(summary.UncollectedPVCCount == 0),
			Message:  fmt.Sprintf("%d 个 PVC 暂无容量使用量指标", summary.UncollectedPVCCount),
		},
		{
			Key:      "abnormal_pvc",
			Title:    "异常 PVC",
			Status:   diagnosticStatus(summary.PendingPVCCount == 0 && summary.LostPVCCount == 0),
			Severity: diagnosticSeverity(summary.PendingPVCCount == 0 && summary.LostPVCCount == 0),
			Message:  fmt.Sprintf("%d 个 Pending，%d 个 Lost", summary.PendingPVCCount, summary.LostPVCCount),
		},
		{
			Key:      "abnormal_pv",
			Title:    "异常 PV",
			Status:   diagnosticStatus(summary.ReleasedPVCount == 0 && summary.FailedPVCount == 0),
			Severity: diagnosticSeverity(summary.ReleasedPVCount == 0 && summary.FailedPVCount == 0),
			Message:  fmt.Sprintf("%d 个 Released，%d 个 Failed", summary.ReleasedPVCount, summary.FailedPVCount),
		},
		{
			Key:      "unmounted",
			Title:    "未挂载 PVC",
			Status:   diagnosticStatus(summary.UnmountedPVCCount == 0),
			Severity: diagnosticSeverity(summary.UnmountedPVCCount == 0),
			Message:  fmt.Sprintf("%d 个 Bound PVC 当前未被 Pod 使用", summary.UnmountedPVCCount),
		},
		{
			Key:      "retain",
			Title:    "Retain PV",
			Status:   diagnosticStatus(summary.RetainPVCount == 0),
			Severity: diagnosticSeverity(summary.RetainPVCount == 0),
			Message:  fmt.Sprintf("%d 个 PV 回收策略为 Retain", summary.RetainPVCount),
		},
		{
			Key:      "readonly_scope",
			Title:    "只读边界",
			Status:   "ok",
			Severity: storageSeverityInfo,
			Message:  "资源总览不创建 helper Pod，不读取 PVC 内文件，不提供上传、下载、编辑或删除文件能力",
		},
	}
	return &StorageDiagnosticsResponse{Summary: summary, Checks: checks}, nil
}

func normalizeStorageOverviewQuery(query StorageOverviewQuery) StorageOverviewQuery {
	query.Namespace = strings.TrimSpace(query.Namespace)
	if query.Namespace == "*" {
		query.Namespace = ""
	}
	query.StorageClass = strings.TrimSpace(query.StorageClass)
	query.Phase = strings.TrimSpace(query.Phase)
	query.Provisioner = strings.TrimSpace(query.Provisioner)
	query.AccessMode = strings.TrimSpace(query.AccessMode)
	query.VolumeMode = strings.TrimSpace(query.VolumeMode)
	query.UsageStatus = strings.TrimSpace(query.UsageStatus)
	query.RiskType = strings.TrimSpace(query.RiskType)
	query.RiskLevel = strings.TrimSpace(query.RiskLevel)
	query.RiskSeverity = strings.TrimSpace(query.RiskSeverity)
	query.RiskCode = strings.TrimSpace(query.RiskCode)
	query.Keyword = strings.TrimSpace(strings.ToLower(query.Keyword))
	query.Continue = strings.TrimSpace(query.Continue)
	query.SortBy = strings.TrimSpace(query.SortBy)
	query.SortOrder = strings.TrimSpace(strings.ToLower(query.SortOrder))
	if query.UsageStatus == "uncollected" {
		query.UsageStatus = "not_collected"
	}
	if query.SortBy == "riskSeverity" {
		query.SortBy = "risk"
	}
	if query.SortBy == "" {
		query.SortBy = "risk"
	}
	if query.SortBy == "risk" && query.SortOrder == "" {
		query.SortOrder = "desc"
	}
	if query.Page <= 0 {
		query.Page = 1
	}
	if query.Continue != "" {
		if nextPage := parseContinuePage(query.Continue); nextPage > 0 {
			query.Page = nextPage
		}
	}
	if query.Limit > 0 {
		query.PageSize = query.Limit
	}
	if query.PageSize <= 0 {
		query.PageSize = 50
	}
	if query.PageSize > 200 {
		query.PageSize = 200
	}
	if query.WarningUsagePercent <= 0 {
		query.WarningUsagePercent = 80
	}
	if query.CriticalUsagePercent <= 0 {
		query.CriticalUsagePercent = 90
	}
	if query.CriticalUsagePercent <= query.WarningUsagePercent {
		query.CriticalUsagePercent = query.WarningUsagePercent + 1
	}
	if query.PendingAgeHours <= 0 {
		query.PendingAgeHours = 24
	}
	if !query.RiskRulesConfigured {
		query.RetainRiskEnabled = true
		query.UnmountedRiskEnabled = true
	}
	return query
}

func (s *StorageOverviewService) listPVCs(ctx context.Context, clientset kubernetes.Interface, namespace string) (*corev1.PersistentVolumeClaimList, error) {
	if namespace != "" {
		return clientset.CoreV1().PersistentVolumeClaims(namespace).List(ctx, metav1.ListOptions{})
	}
	return clientset.CoreV1().PersistentVolumeClaims("").List(ctx, metav1.ListOptions{})
}

func parseContinuePage(value string) int {
	page, err := strconv.Atoi(value)
	if err != nil || page <= 0 {
		return 0
	}
	return page
}

func storageScope(namespace string) StorageScope {
	if namespace == "" {
		return StorageScope{Namespace: "*", AllNamespaces: true}
	}
	return StorageScope{Namespace: namespace, AllNamespaces: false}
}

func buildStoragePermissions(pvErr error, scErr error, podErr error, eventErr error) StoragePermissions {
	return StoragePermissions{
		PersistentVolumeClaims: storagePermissionAllowed,
		PersistentVolumes:      permissionStatusFromErr(pvErr),
		StorageClasses:         permissionStatusFromErr(scErr),
		Pods:                   permissionStatusFromErr(podErr),
		Events:                 permissionStatusFromErr(eventErr),
	}
}

func (s *StorageOverviewService) probeStoragePermissions(ctx context.Context, clientset kubernetes.Interface, namespace string, pvErr error, scErr error, podErr error, eventErr error) StoragePermissions {
	permissions := buildStoragePermissions(pvErr, scErr, podErr, eventErr)
	permissions.PersistentVolumeClaims = s.permissionForResource(ctx, clientset, "list", "", "persistentvolumeclaims", "", namespace, nil)
	permissions.PersistentVolumes = s.permissionForResource(ctx, clientset, "list", "", "persistentvolumes", "", "", pvErr)
	permissions.StorageClasses = s.permissionForResource(ctx, clientset, "list", "storage.k8s.io", "storageclasses", "", "", scErr)
	permissions.Pods = s.permissionForResource(ctx, clientset, "list", "", "pods", "", namespace, podErr)
	permissions.Events = s.eventsPermission(ctx, clientset, namespace, eventErr)
	return permissions
}

func (s *StorageOverviewService) permissionForResource(ctx context.Context, clientset kubernetes.Interface, verb string, group string, resource string, subresource string, namespace string, fallbackErr error) string {
	allowed, reason, err := selfSubjectStorageAllowed(ctx, clientset, verb, group, resource, subresource, namespace)
	if err == nil {
		if allowed {
			return storagePermissionAllowed
		}
		if reason != "" {
			return storagePermissionDenied
		}
	}
	return permissionStatusFromErr(fallbackErr)
}

func (s *StorageOverviewService) eventsPermission(ctx context.Context, clientset kubernetes.Interface, namespace string, fallbackErr error) string {
	eventsV1 := s.permissionForResource(ctx, clientset, "list", "events.k8s.io", "events", "", namespace, fallbackErr)
	coreEvents := s.permissionForResource(ctx, clientset, "list", "", "events", "", namespace, fallbackErr)
	if eventsV1 == storagePermissionAllowed || coreEvents == storagePermissionAllowed {
		return storagePermissionAllowed
	}
	if eventsV1 == storagePermissionDenied && coreEvents == storagePermissionDenied {
		return storagePermissionDenied
	}
	return permissionStatusFromErr(fallbackErr)
}

func permissionStatusFromErr(err error) string {
	if err == nil {
		return storagePermissionAllowed
	}
	if apierrors.IsForbidden(err) {
		return storagePermissionDenied
	}
	return storagePermissionUnknown
}

func buildStorageDegradedReasons(permissions StoragePermissions) []StorageDegradedReason {
	reasons := make([]StorageDegradedReason, 0)
	if permissions.PersistentVolumes == storagePermissionDenied {
		reasons = append(reasons, StorageDegradedReason{Code: "persistent_volumes_denied", Scope: "permission", Message: "当前用户无 PV 读取权限，PVC 与 PV 的绑定详情可能不完整"})
	}
	if permissions.StorageClasses == storagePermissionDenied {
		reasons = append(reasons, StorageDegradedReason{Code: "storage_classes_denied", Scope: "permission", Message: "当前用户无 StorageClass 读取权限，只展示 PVC 上的 StorageClass 名称"})
	}
	if permissions.Pods == storagePermissionDenied {
		reasons = append(reasons, StorageDegradedReason{Code: "pods_denied", Scope: "permission", Message: "当前用户无 Pod 读取权限，无法判断 PVC 是否被工作负载使用"})
	}
	if permissions.Events == storagePermissionDenied {
		reasons = append(reasons, StorageDegradedReason{Code: "events_denied", Scope: "permission", Message: "当前用户无 Events 读取权限，事件诊断不可用"})
	}
	return reasons
}

func sortVolumeItems(items []StorageVolumeCardItem, query StorageOverviewQuery) {
	sort.SliceStable(items, func(i, j int) bool {
		left := items[i]
		right := items[j]
		if query.SortBy != "" {
			if less, decided := compareVolumeSort(left, right, query); decided {
				return less
			}
		}
		leftRank := storageVolumeRiskSortRank(left)
		rightRank := storageVolumeRiskSortRank(right)
		if leftRank != rightRank {
			return leftRank < rightRank
		}
		leftPhase := phaseRank(left.Phase)
		rightPhase := phaseRank(right.Phase)
		if leftPhase != rightPhase {
			return leftPhase < rightPhase
		}
		if left.Namespace == right.Namespace {
			return left.PVCName < right.PVCName
		}
		return left.Namespace < right.Namespace
	})
}

func compareVolumeSort(left StorageVolumeCardItem, right StorageVolumeCardItem, query StorageOverviewQuery) (bool, bool) {
	desc := query.SortOrder == "desc"
	switch query.SortBy {
	case "createdAt", "creationTimestamp":
		less := left.CreationTimestamp < right.CreationTimestamp
		if desc {
			less = left.CreationTimestamp > right.CreationTimestamp
		}
		return less, left.CreationTimestamp != right.CreationTimestamp
	case "namespace":
		less := left.Namespace < right.Namespace
		if desc {
			less = left.Namespace > right.Namespace
		}
		return less, left.Namespace != right.Namespace
	case "name":
		less := left.PVCName < right.PVCName
		if desc {
			less = left.PVCName > right.PVCName
		}
		return less, left.PVCName != right.PVCName
	case "phase":
		less := phaseRank(left.Phase) < phaseRank(right.Phase)
		if desc {
			less = phaseRank(left.Phase) > phaseRank(right.Phase)
		}
		return less, left.Phase != right.Phase
	case "requestedBytes":
		less := left.RequestedBytes < right.RequestedBytes
		if desc {
			less = left.RequestedBytes > right.RequestedBytes
		}
		return less, left.RequestedBytes != right.RequestedBytes
	case "risk", "riskSeverity":
		leftRank := storageVolumeRiskSortRank(left)
		rightRank := storageVolumeRiskSortRank(right)
		less := leftRank < rightRank
		if desc {
			less = leftRank < rightRank
		} else {
			less = leftRank > rightRank
		}
		return less, leftRank != rightRank
	}
	return false, false
}

func storageVolumeRiskSortRank(item StorageVolumeCardItem) int {
	if volumeHasSeverity(item, storageSeverityError) {
		return 0
	}
	if volumeHasSeverity(item, storageSeverityWarning) {
		return 1
	}
	if item.Phase == string(corev1.ClaimLost) {
		return 2
	}
	if item.Phase == string(corev1.ClaimPending) {
		return 3
	}
	if volumeHasRisk(item, "usage_metrics_missing") {
		return 4
	}
	if volumeHasSeverity(item, storageSeverityInfo) {
		return 5
	}
	return 6
}

func findingRank(item StorageVolumeCardItem) int {
	if volumeHasSeverity(item, storageSeverityError) {
		return 0
	}
	if volumeHasSeverity(item, storageSeverityWarning) {
		return 1
	}
	if volumeHasSeverity(item, storageSeverityInfo) {
		return 2
	}
	return 3
}

func phaseRank(phase string) int {
	switch phase {
	case string(corev1.ClaimLost), string(corev1.VolumeFailed):
		return 0
	case string(corev1.ClaimPending):
		return 1
	case string(corev1.VolumeReleased):
		return 2
	case string(corev1.ClaimBound):
		return 3
	default:
		return 4
	}
}

func buildRiskSummary(items []StorageVolumeCardItem) StorageRiskSummary {
	summary := StorageRiskSummary{}
	for _, item := range items {
		hasRisk := false
		hasNotice := false
		for _, finding := range item.Findings {
			switch finding.Severity {
			case storageSeverityError:
				summary.ErrorCount++
				hasRisk = true
			case storageSeverityWarning:
				summary.WarningCount++
				hasRisk = true
			case storageSeverityInfo:
				summary.NoticeCount++
				hasNotice = true
			}
		}
		if hasRisk {
			summary.RiskObjectCount++
		}
		if hasNotice {
			summary.NoticeObjectCount++
		}
	}
	return summary
}

func buildUsageSummary(items []StorageVolumeCardItem) StorageUsageSummary {
	summary := StorageUsageSummary{Total: len(items)}
	for _, item := range items {
		switch item.Usage.Status {
		case "collected":
			summary.CollectedCount++
		case "partial":
			summary.PartialCount++
		case "error":
			summary.ErrorCount++
		default:
			summary.NotCollectedCount++
		}
	}
	return summary
}

func buildFindingSummary(items []StorageVolumeCardItem, pvItems []StoragePVListItem, groups []StorageClassGroup, defaultClasses *StorageDefaultClassDiagnostics) []StorageFindingSummary {
	type key struct {
		code     string
		severity string
		resource string
	}
	counts := make(map[key]int)
	labels := make(map[key]string)
	add := func(code string, severity string, resource string, message string) {
		code = strings.TrimSpace(code)
		severity = strings.TrimSpace(severity)
		resource = normalizeFindingResource(resource)
		if code == "" || severity == "" || resource == "" {
			return
		}
		k := key{code: code, severity: severity, resource: resource}
		counts[k]++
		if labels[k] == "" {
			labels[k] = storageFindingLabel(code, message)
		}
	}
	for _, item := range items {
		seen := map[key]struct{}{}
		for _, finding := range item.Findings {
			resource := normalizeFindingResource(finding.Scope)
			if resource == "pv" || resource == "storageclass" {
				continue
			}
			k := key{code: finding.Code, severity: finding.Severity, resource: resource}
			if _, ok := seen[k]; ok {
				continue
			}
			seen[k] = struct{}{}
			add(finding.Code, finding.Severity, resource, finding.Message)
		}
	}
	for _, item := range pvItems {
		seen := map[key]struct{}{}
		for _, finding := range item.Findings {
			k := key{code: finding.Code, severity: finding.Severity, resource: "pv"}
			if _, ok := seen[k]; ok {
				continue
			}
			seen[k] = struct{}{}
			add(finding.Code, finding.Severity, "pv", finding.Message)
		}
	}
	for _, group := range groups {
		for _, finding := range group.Findings {
			if normalizeFindingResource(finding.Scope) != "storageclass" {
				continue
			}
			add(finding.Code, finding.Severity, "storageclass", finding.Message)
		}
	}
	if defaultClasses != nil {
		switch {
		case defaultClasses.Count == 0:
			add("no_default_storage_class", storageSeverityWarning, "storageclass", "当前集群没有默认 StorageClass")
		case defaultClasses.Count > 1:
			add("multiple_default_storage_classes", storageSeverityWarning, "storageclass", "存在多个默认 StorageClass")
		}
	}
	result := make([]StorageFindingSummary, 0, len(counts))
	for k, count := range counts {
		result = append(result, StorageFindingSummary{
			Code:     k.code,
			Severity: k.severity,
			Resource: k.resource,
			Count:    count,
			Label:    labels[k],
		})
	}
	sort.SliceStable(result, func(i, j int) bool {
		leftRank := severitySummaryRank(result[i].Severity)
		rightRank := severitySummaryRank(result[j].Severity)
		if leftRank != rightRank {
			return leftRank < rightRank
		}
		if result[i].Resource != result[j].Resource {
			return result[i].Resource < result[j].Resource
		}
		if result[i].Count != result[j].Count {
			return result[i].Count > result[j].Count
		}
		return result[i].Code < result[j].Code
	})
	return result
}

func normalizeFindingResource(scope string) string {
	switch strings.ToLower(strings.TrimSpace(scope)) {
	case "pv":
		return "pv"
	case "storageclass", "storage_class", "storageclasses":
		return "storageclass"
	default:
		return "pvc"
	}
}

func storageFindingLabel(code string, message string) string {
	if message != "" {
		return message
	}
	return code
}

func severitySummaryRank(severity string) int {
	switch severity {
	case storageSeverityError:
		return 0
	case storageSeverityWarning:
		return 1
	case storageSeverityInfo:
		return 2
	default:
		return 3
	}
}

func topRiskItems(items []StorageVolumeCardItem, limit int) []StorageVolumeCardItem {
	if limit <= 0 {
		return nil
	}
	result := make([]StorageVolumeCardItem, 0, limit)
	for _, item := range items {
		if hasRiskSeverity(item) {
			result = append(result, item)
			if len(result) >= limit {
				break
			}
		}
	}
	return result
}

func buildPVListItems(pvs []corev1.PersistentVolume, pvcs []corev1.PersistentVolumeClaim, query StorageOverviewQuery) []StoragePVListItem {
	pvcByUID := make(map[string]*corev1.PersistentVolumeClaim)
	for i := range pvcs {
		pvc := &pvcs[i]
		pvcByUID[string(pvc.UID)] = pvc
	}
	items := make([]StoragePVListItem, 0, len(pvs))
	for i := range pvs {
		pv := &pvs[i]
		item := buildPVListItem(pv, pvcByUID)
		if query.StorageClass != "" && item.StorageClassName != query.StorageClass {
			continue
		}
		if query.Phase != "" && item.Phase != query.Phase {
			continue
		}
		if query.RiskSeverity != "" && !pvHasSeverity(item, query.RiskSeverity) {
			continue
		}
		if query.RiskLevel != "" && !pvMatchesRiskLevel(item, query.RiskLevel) {
			continue
		}
		if query.RiskCode != "" && !pvHasRisk(item, query.RiskCode) {
			continue
		}
		if query.Keyword != "" && !matchPVKeyword(item, query.Keyword) {
			continue
		}
		items = append(items, item)
	}
	return items
}

func buildPVListItem(pv *corev1.PersistentVolume, pvcByUID map[string]*corev1.PersistentVolumeClaim) StoragePVListItem {
	item := StoragePVListItem{
		UID:               string(pv.UID),
		ResourceVersion:   pv.ResourceVersion,
		CreationTimestamp: formatRFC3339(pv.CreationTimestamp.Time),
		Name:              pv.Name,
		Phase:             string(pv.Status.Phase),
		StorageClassName:  storageClassNameFromPV(pv),
		CapacityBytes:     pvCapacityBytes(pv),
		VolumeMode:        pvVolumeMode(pv),
		AccessModes:       accessModesToStrings(pv.Spec.AccessModes),
		ReclaimPolicy:     string(pv.Spec.PersistentVolumeReclaimPolicy),
		Backend:           backendInfoFromPV(pv),
		RelationStatus:    "pending",
	}
	if pv.Spec.ClaimRef != nil {
		item.ClaimRef = &StorageClaimRef{Namespace: pv.Spec.ClaimRef.Namespace, Name: pv.Spec.ClaimRef.Name, UID: string(pv.Spec.ClaimRef.UID)}
		if pvcByUID[string(pv.Spec.ClaimRef.UID)] != nil {
			item.RelationStatus = "bound"
		} else if pv.Spec.ClaimRef.UID != "" {
			item.RelationStatus = "claim_uid_mismatch"
		}
	}
	item.Findings = buildPVRisks(pv)
	item.RiskReasons = item.Findings
	return item
}

func buildPVRisks(pv *corev1.PersistentVolume) []StorageFinding {
	findings := make([]StorageFinding, 0)
	switch pv.Status.Phase {
	case corev1.VolumeReleased:
		if pv.Spec.PersistentVolumeReclaimPolicy == corev1.PersistentVolumeReclaimRetain {
			findings = append(findings, newStorageFinding("retain_released", storageSeverityWarning, "pv", "PV 已 Released 且回收策略为 Retain，后端数据可能仍保留", "确认是否需要手动回收、重新绑定或清理后端资源"))
		} else {
			findings = append(findings, newStorageFinding("pv_released", storageSeverityWarning, "pv", "PV 已 Released，需要确认回收流程", "检查 PVC 删除和后端存储回收状态"))
		}
	case corev1.VolumeFailed:
		findings = append(findings, newStorageFinding("pv_failed", storageSeverityError, "pv", "PV 处于 Failed 状态", "检查存储后端、PV 事件和 provisioner 日志"))
	case corev1.VolumeBound:
		if pv.Spec.PersistentVolumeReclaimPolicy == corev1.PersistentVolumeReclaimRetain {
			findings = append(findings, newStorageFinding("retain_bound", storageSeverityInfo, "pv", "PV 回收策略为 Retain，删除 PVC 后数据不会自动清理", "按数据保留策略确认是否符合预期"))
		}
	}
	if pv.Spec.HostPath != nil {
		findings = append(findings, newStorageFinding("host_path_volume", storageSeverityWarning, "pv", "该 PV 使用 HostPath，节点路径已脱敏", "确认是否符合集群安全和租户隔离要求"))
	}
	return sanitizeStorageFindings(attachPVFindingEvidence(findings, pv))
}

func sortPVItems(items []StoragePVListItem, query StorageOverviewQuery) {
	sort.SliceStable(items, func(i, j int) bool {
		left := items[i]
		right := items[j]
		if query.SortBy == "risk" || query.SortBy == "riskSeverity" {
			leftRank := pvFindingRank(left)
			rightRank := pvFindingRank(right)
			if leftRank != rightRank {
				if query.SortOrder == "asc" {
					return leftRank > rightRank
				}
				return leftRank < rightRank
			}
		}
		if query.SortBy == "createdAt" || query.SortBy == "creationTimestamp" {
			if query.SortOrder == "asc" {
				return left.CreationTimestamp < right.CreationTimestamp
			}
			return left.CreationTimestamp > right.CreationTimestamp
		}
		leftRank := pvFindingRank(left)
		rightRank := pvFindingRank(right)
		if leftRank != rightRank {
			return leftRank < rightRank
		}
		return left.Name < right.Name
	})
}

func paginatePVItems(items []StoragePVListItem, page int, pageSize int) ([]StoragePVListItem, string) {
	start := (page - 1) * pageSize
	if start >= len(items) {
		return []StoragePVListItem{}, ""
	}
	end := start + pageSize
	if end > len(items) {
		end = len(items)
	}
	nextContinue := ""
	if end < len(items) {
		nextContinue = strconv.Itoa(page + 1)
	}
	return items[start:end], nextContinue
}

func (s *StorageOverviewService) listPods(ctx context.Context, clientset kubernetes.Interface, namespace string) (*corev1.PodList, error) {
	if namespace != "" {
		return clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{})
	}
	return clientset.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
}

func (s *StorageOverviewService) buildVolumeItem(pvc *corev1.PersistentVolumeClaim, pv *corev1.PersistentVolume, sc *storagev1.StorageClass, podRefs []StoragePodRef, podRefStatus string, defaultClassName string, pvErr error, scErr error, query StorageOverviewQuery) StorageVolumeCardItem {
	requestedBytes := pvcRequestedBytes(pvc)
	capacityBytes := pvcCapacityBytes(pvc)
	if capacityBytes == nil && pv != nil {
		capacityBytes = pvCapacityBytes(pv)
	}
	volumeMode := pvcVolumeMode(pvc)
	usageSource := VolumeUsageSourceNone
	usageReason := usageUnavailableMessage
	if pvc.Status.Phase != corev1.ClaimBound {
		usageReason = "PVC 尚未绑定，容量使用量不可用"
	}
	podRefsSummary := summarizePodRefs(podRefs, podRefStatus)
	storageClassRef := storageClassRefFromPVC(pvc, defaultClassName, sc, scErr)
	relationStatus, relationDegraded, relationReasons := pvcRelationStatus(pvc, pv, pvErr, scErr)
	backend := backendInfoFromPV(pv)
	usage := StorageRuntimeUsage{
		Status:        "not_collected",
		Reason:        "prometheus_not_configured",
		CapacityBytes: capacityBytes,
		Source:        "",
		Scope:         storageUsageScope(backend, volumeMode),
		SharedBackend: storageBackendIsShared(backend),
	}
	if volumeMode == string(corev1.PersistentVolumeBlock) {
		usage.Status = "not_supported"
		usage.Reason = "block_volume"
		usageSource = VolumeUsageSourceNone
		usageReason = "Block volume 不支持文件系统用量采集"
	}

	item := StorageVolumeCardItem{
		UID:                     string(pvc.UID),
		ResourceVersion:         pvc.ResourceVersion,
		CreationTimestamp:       formatRFC3339(pvc.CreationTimestamp.Time),
		PVCName:                 pvc.Name,
		Name:                    pvc.Name,
		Namespace:               pvc.Namespace,
		PVName:                  pvc.Spec.VolumeName,
		StorageClassName:        storageClassNameFromPVC(pvc),
		StorageClass:            storageClassRef,
		RelationStatus:          relationStatus,
		RelationDegraded:        relationDegraded,
		RelationDegradedReasons: relationReasons,
		Phase:                   string(pvc.Status.Phase),
		RequestedBytes:          requestedBytes,
		PVCapacityBytes:         capacityBytes,
		CapacityBytes:           capacityBytes,
		UsageSource:             usageSource,
		UsageUnavailableReason:  usageReason,
		Usage:                   usage,
		AccessModes:             accessModesToStrings(pvc.Spec.AccessModes),
		VolumeMode:              volumeMode,
		PodCount:                podRefsSummary.ActivePods,
		PodRefs:                 podRefsSummary,
		BackendType:             backend.Type,
		BackendSummary:          backend.Summary,
		CreatedAt:               formatRFC3339(pvc.CreationTimestamp.Time),
		AgeSeconds:              ageSeconds(pvc.CreationTimestamp.Time),
	}
	item.Findings = buildVolumeRisks(pvc, pv, sc, item, podRefsSummary, query)
	item.RiskReasons = item.Findings
	return item
}

func (s *StorageOverviewService) matchOverviewFilters(item StorageVolumeCardItem, pv *corev1.PersistentVolume, sc *storagev1.StorageClass, query StorageOverviewQuery) bool {
	if query.StorageClass != "" && item.StorageClassName != query.StorageClass {
		return false
	}
	if query.Phase != "" && item.Phase != query.Phase {
		return false
	}
	if query.AccessMode != "" && !hasAccessMode(item.AccessModes, query.AccessMode) {
		return false
	}
	if query.VolumeMode != "" && item.VolumeMode != query.VolumeMode {
		return false
	}
	if query.Provisioner != "" && (sc == nil || !strings.Contains(strings.ToLower(sc.Provisioner), strings.ToLower(query.Provisioner))) {
		return false
	}
	if query.UsageStatus != "" && !matchUsageStatus(item, query.UsageStatus, query) {
		return false
	}
	if query.RiskType != "" && !volumeHasRisk(item, query.RiskType) {
		return false
	}
	if query.RiskSeverity != "" && !volumeHasSeverity(item, query.RiskSeverity) {
		return false
	}
	if query.RiskLevel != "" && !volumeMatchesRiskLevel(item, query.RiskLevel) {
		return false
	}
	if query.RiskCode != "" && !volumeHasRisk(item, query.RiskCode) {
		return false
	}
	if query.Keyword != "" && !matchStorageKeyword(item, pv, sc, query.Keyword) {
		return false
	}
	return true
}

func (s *StorageOverviewService) groupVolumeItems(items []StorageVolumeCardItem, scByName map[string]*storagev1.StorageClass, pvCountBySC map[string]int, includeEmptyStorageClasses bool) []StorageClassGroup {
	groupsByName := make(map[string]*StorageClassGroup)
	if includeEmptyStorageClasses {
		for name, sc := range scByName {
			groupsByName[name] = newStorageClassGroup(name, sc, pvCountBySC)
		}
	}
	for _, item := range items {
		name := item.StorageClassName
		group, ok := groupsByName[name]
		if !ok {
			group = newStorageClassGroup(name, scByName[name], pvCountBySC)
			groupsByName[name] = group
		}
		group.PVCCount++
		group.RequestedBytes += item.RequestedBytes
		switch item.Phase {
		case string(corev1.ClaimBound):
			group.BoundCount++
		case string(corev1.ClaimPending):
			group.PendingCount++
		case string(corev1.ClaimLost):
			group.FailedCount++
		}
		group.Findings = mergeRisks(group.Findings, item.Findings)
		group.RiskReasons = group.Findings
		for _, finding := range item.Findings {
			if group.RiskCounts == nil {
				group.RiskCounts = make(map[string]int)
			}
			group.RiskCounts[finding.Severity]++
		}
		group.Volumes = append(group.Volumes, item)
	}

	groups := make([]StorageClassGroup, 0, len(groupsByName))
	for _, group := range groupsByName {
		groups = append(groups, *group)
	}
	sort.Slice(groups, func(i, j int) bool {
		return groups[i].DisplayName < groups[j].DisplayName
	})
	return groups
}

func shouldIncludeEmptyStorageClasses(query StorageOverviewQuery) bool {
	return query.StorageClass == "" &&
		query.Phase == "" &&
		query.Provisioner == "" &&
		query.AccessMode == "" &&
		query.VolumeMode == "" &&
		query.UsageStatus == "" &&
		query.RiskType == "" &&
		query.RiskLevel == "" &&
		query.RiskSeverity == "" &&
		query.RiskCode == "" &&
		query.Keyword == ""
}

func newStorageClassGroup(name string, sc *storagev1.StorageClass, pvCountBySC map[string]int) *StorageClassGroup {
	return &StorageClassGroup{
		StorageClassName:  name,
		DisplayName:       displayStorageClassName(name),
		Provisioner:       storageClassProvisioner(sc),
		ReclaimPolicy:     storageClassReclaimPolicy(sc),
		VolumeBindingMode: storageClassBindingMode(sc),
		AllowExpansion:    storageClassAllowExpansion(sc),
		IsDefault:         storageClassIsDefault(sc),
		DefaultClass:      storageClassIsDefault(sc),
		PVCount:           pvCountBySC[name],
		UsageSource:       VolumeUsageSourceNone,
		RiskCounts:        map[string]int{"error": 0, "warning": 0, "info": 0},
		ParametersSummary: storageClassParametersSummary(sc),
		Redaction:         storageClassRedaction(sc),
		MountOptions:      storageClassMountOptions(sc),
		AllowedTopologies: storageClassAllowedTopologies(sc),
		AgeSeconds:        storageClassAgeSeconds(sc),
		Volumes:           make([]StorageVolumeCardItem, 0),
	}
}

func stripStorageClassGroupVolumes(groups []StorageClassGroup) []StorageClassGroup {
	for i := range groups {
		groups[i].Volumes = nil
	}
	return groups
}

func buildStorageSummary(items []StorageVolumeCardItem, storageClassCount int, pvCount int) StorageSummary {
	summary := StorageSummary{
		StorageClassCount: storageClassCount,
		PVCount:           pvCount,
		PVCCount:          len(items),
		UsageSource:       VolumeUsageSourceNone,
	}
	for _, item := range items {
		summary.TotalRequestedBytes += item.RequestedBytes
		if item.Phase == string(corev1.ClaimBound) {
			summary.BoundPVCCount++
		}
		if item.Phase == string(corev1.ClaimPending) {
			summary.PendingPVCCount++
		}
		if item.Phase == string(corev1.ClaimLost) {
			summary.LostPVCCount++
		}
		if item.UsageSource == VolumeUsageSourceNone {
			summary.UncollectedPVCCount++
		}
		if hasRiskSeverity(item) {
			summary.RiskVolumeCount++
		}
		if hasNoticeSeverity(item) {
			summary.NoticeVolumeCount++
		}
		if volumeHasAnyRisk(item, "pv_released", "retain_released") {
			summary.ReleasedPVCount++
		}
		if volumeHasRisk(item, "pv_failed") {
			summary.FailedPVCount++
		}
		if volumeHasAnyRisk(item, "retain_bound", "retain_released") {
			summary.RetainPVCount++
		}
		if volumeHasRisk(item, "unmounted") {
			summary.UnmountedPVCCount++
		}
		if volumeHasRisk(item, "usage_high") {
			summary.HighUsagePVCCount++
		}
	}
	return summary
}

func paginateVolumeItems(items []StorageVolumeCardItem, page int, pageSize int) ([]StorageVolumeCardItem, string) {
	start := (page - 1) * pageSize
	if start >= len(items) {
		return []StorageVolumeCardItem{}, ""
	}
	end := start + pageSize
	if end > len(items) {
		end = len(items)
	}
	nextContinue := ""
	if end < len(items) {
		nextContinue = strconv.Itoa(page + 1)
	}
	return items[start:end], nextContinue
}

func buildPVCUsageMap(pods []corev1.Pod) map[string][]StoragePodRef {
	refs := make(map[string][]StoragePodRef)
	for i := range pods {
		pod := &pods[i]
		for _, volume := range pod.Spec.Volumes {
			if volume.PersistentVolumeClaim == nil {
				continue
			}
			key := pvcKey(pod.Namespace, volume.PersistentVolumeClaim.ClaimName)
			refs[key] = append(refs[key], StoragePodRef{
				UID: string(pod.UID), ResourceVersion: pod.ResourceVersion,
				Namespace:   pod.Namespace,
				Name:        pod.Name,
				NodeName:    pod.Spec.NodeName,
				Phase:       string(pod.Status.Phase),
				Workload:    podWorkload(pod),
				CreatedAt:   formatRFC3339(pod.CreationTimestamp.Time),
				Terminating: pod.DeletionTimestamp != nil,
			})
		}
	}
	return refs
}

func buildPVCVolumeUses(pods []corev1.Pod, namespace string, pvcName string) []StoragePodVolumeUse {
	uses := make([]StoragePodVolumeUse, 0)
	for i := range pods {
		pod := &pods[i]
		if pod.Namespace != namespace {
			continue
		}
		workloadKind, workloadName := podWorkloadParts(pod)
		for _, volume := range pod.Spec.Volumes {
			if volume.PersistentVolumeClaim == nil || volume.PersistentVolumeClaim.ClaimName != pvcName {
				continue
			}
			base := StoragePodVolumeUse{
				PodNamespace: pod.Namespace,
				PodName:      pod.Name,
				WorkloadKind: workloadKind,
				WorkloadName: workloadName,
				VolumeName:   volume.Name,
				ReadOnly:     volume.PersistentVolumeClaim.ReadOnly,
				NodeName:     pod.Spec.NodeName,
				Phase:        string(pod.Status.Phase),
				Terminating:  pod.DeletionTimestamp != nil,
			}
			byContainer := make(map[string]*StoragePodVolumeUse)
			for _, container := range appendPodContainers(pod.Spec.InitContainers, pod.Spec.Containers) {
				for _, mount := range container.VolumeMounts {
					if mount.Name != volume.Name {
						continue
					}
					use := ensureContainerVolumeUse(byContainer, base, container.Name)
					use.MountPath = mount.MountPath
					use.ReadOnly = use.ReadOnly || mount.ReadOnly
				}
				for _, device := range container.VolumeDevices {
					if device.Name != volume.Name {
						continue
					}
					use := ensureContainerVolumeUse(byContainer, base, container.Name)
					use.DevicePath = device.DevicePath
				}
			}
			if len(byContainer) == 0 {
				uses = append(uses, base)
				continue
			}
			names := make([]string, 0, len(byContainer))
			for name := range byContainer {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				uses = append(uses, *byContainer[name])
			}
		}
	}
	return uses
}

func appendPodContainers(initContainers []corev1.Container, containers []corev1.Container) []corev1.Container {
	result := make([]corev1.Container, 0, len(initContainers)+len(containers))
	result = append(result, initContainers...)
	result = append(result, containers...)
	return result
}

func ensureContainerVolumeUse(items map[string]*StoragePodVolumeUse, base StoragePodVolumeUse, containerName string) *StoragePodVolumeUse {
	if use := items[containerName]; use != nil {
		return use
	}
	next := base
	next.ContainerName = containerName
	items[containerName] = &next
	return &next
}

func buildPVCSource(pvc *corev1.PersistentVolumeClaim) *StoragePVCSource {
	if pvc == nil {
		return nil
	}
	source := &StoragePVCSource{
		DataSource:    typedLocalObjectRefMap(pvc.Spec.DataSource),
		DataSourceRef: typedObjectRefMap(pvc.Spec.DataSourceRef),
		Selector:      labelSelectorMap(pvc.Spec.Selector),
		VolumeName:    pvc.Spec.VolumeName,
		BindingMode:   pvcBindingMode(pvc),
	}
	if source.DataSource == nil && source.DataSourceRef == nil && source.Selector == nil && source.VolumeName == "" && source.BindingMode == "unknown" {
		return nil
	}
	return source
}

func pvcBindingMode(pvc *corev1.PersistentVolumeClaim) string {
	if pvc == nil {
		return "unknown"
	}
	if pvc.Spec.VolumeName != "" {
		return "static-volume-name"
	}
	if pvc.Spec.Selector != nil {
		return "static-selector"
	}
	if pvc.Spec.StorageClassName != nil {
		return "dynamic"
	}
	return "unknown"
}

func typedLocalObjectRefMap(ref *corev1.TypedLocalObjectReference) map[string]string {
	if ref == nil {
		return nil
	}
	result := map[string]string{"kind": ref.Kind, "name": ref.Name}
	if ref.APIGroup != nil && *ref.APIGroup != "" {
		result["apiGroup"] = *ref.APIGroup
	}
	return result
}

func typedObjectRefMap(ref *corev1.TypedObjectReference) map[string]string {
	if ref == nil {
		return nil
	}
	result := map[string]string{"kind": ref.Kind, "name": ref.Name}
	if ref.APIGroup != nil && *ref.APIGroup != "" {
		result["apiGroup"] = *ref.APIGroup
	}
	if ref.Namespace != nil && *ref.Namespace != "" {
		result["namespace"] = *ref.Namespace
	}
	return result
}

func labelSelectorMap(selector *metav1.LabelSelector) map[string]interface{} {
	if selector == nil {
		return nil
	}
	result := make(map[string]interface{})
	if len(selector.MatchLabels) > 0 {
		result["matchLabels"] = selector.MatchLabels
	}
	if len(selector.MatchExpressions) > 0 {
		expressions := make([]map[string]interface{}, 0, len(selector.MatchExpressions))
		for _, expression := range selector.MatchExpressions {
			expressions = append(expressions, map[string]interface{}{
				"key":      expression.Key,
				"operator": string(expression.Operator),
				"values":   expression.Values,
			})
		}
		result["matchExpressions"] = expressions
	}
	if len(result) == 0 {
		return nil
	}
	return result
}

func summarizePodRefs(items []StoragePodRef, status string) StoragePodRefs {
	if status == "" {
		status = "collected"
	}
	refs := StoragePodRefs{Status: status, Items: items, TotalPods: len(items)}
	if status != "collected" {
		return refs
	}
	for _, item := range items {
		if item.Terminating {
			refs.TerminatingPods++
			continue
		}
		switch item.Phase {
		case string(corev1.PodSucceeded), string(corev1.PodFailed):
			refs.TerminalPods++
		default:
			refs.ActivePods++
		}
	}
	return refs
}

func hasPodWithNodeName(items []StoragePodRef) bool {
	for _, item := range items {
		if item.NodeName != "" {
			return true
		}
	}
	return false
}

func storageClassRefFromPVC(pvc *corev1.PersistentVolumeClaim, defaultClassName string, sc *storagev1.StorageClass, scErr error) StorageClassRef {
	if pvc.Spec.StorageClassName == nil {
		return StorageClassRef{Name: defaultClassName, State: "unset", ResolvedDefaultClass: defaultClassName}
	}
	name := *pvc.Spec.StorageClassName
	if name == "" {
		return StorageClassRef{State: "empty"}
	}
	state := "set"
	if apierrors.IsForbidden(scErr) {
		state = "denied"
	} else if scErr != nil || sc == nil {
		state = "not_found"
	}
	return StorageClassRef{Name: name, State: state}
}

func pvcRelationStatus(pvc *corev1.PersistentVolumeClaim, pv *corev1.PersistentVolume, pvErr error, scErr error) (string, bool, []string) {
	reasons := make([]string, 0)
	if apierrors.IsForbidden(pvErr) {
		return "pv_denied", true, []string{"persistent_volumes_denied"}
	}
	if pvc.Spec.VolumeName == "" {
		if pvc.Status.Phase == corev1.ClaimPending {
			return "pending", false, reasons
		}
		return "pv_not_found", false, reasons
	}
	if pv == nil {
		return "pv_not_found", false, reasons
	}
	if pv.Spec.ClaimRef != nil && pv.Spec.ClaimRef.UID != "" && pv.Spec.ClaimRef.UID != pvc.UID {
		return "claim_uid_mismatch", false, reasons
	}
	if apierrors.IsForbidden(scErr) {
		reasons = append(reasons, "storage_classes_denied")
		return "storage_class_denied", true, reasons
	}
	if scErr != nil {
		return "storage_class_not_found", false, reasons
	}
	return "bound", false, reasons
}

func newStorageFinding(code string, severity string, scope string, message string, suggestion string) StorageFinding {
	level := severity
	if severity == storageSeverityError {
		level = "danger"
	}
	return StorageFinding{
		Code:       code,
		Severity:   severity,
		Scope:      scope,
		Message:    message,
		Suggestion: suggestion,
		Type:       code,
		Level:      level,
	}
}

func attachPVFindingEvidence(findings []StorageFinding, pv *corev1.PersistentVolume) []StorageFinding {
	if pv == nil || len(findings) == 0 {
		return findings
	}
	strong := map[string]interface{}{
		"pvName":        pv.Name,
		"pvPhase":       string(pv.Status.Phase),
		"reclaimPolicy": string(pv.Spec.PersistentVolumeReclaimPolicy),
		"storageClass":  pv.Spec.StorageClassName,
		"volumeMode":    pvVolumeMode(pv),
	}
	if pv.Spec.ClaimRef != nil {
		strong["claimRef"] = map[string]interface{}{
			"namespace": pv.Spec.ClaimRef.Namespace,
			"name":      pv.Spec.ClaimRef.Name,
			"uid":       string(pv.Spec.ClaimRef.UID),
		}
	}
	if nodeAffinity := nodeAffinityTerms(pv); len(nodeAffinity) > 0 {
		strong["nodeAffinity"] = nodeAffinity
	}
	for i := range findings {
		mergeFindingEvidence(&findings[i], strong, nil)
	}
	return findings
}

func attachPVCFindingEvidence(findings []StorageFinding, pvc *corev1.PersistentVolumeClaim, pv *corev1.PersistentVolume, sc *storagev1.StorageClass, item StorageVolumeCardItem, podRefs StoragePodRefs) []StorageFinding {
	if pvc == nil || len(findings) == 0 {
		return findings
	}
	strong := map[string]interface{}{
		"pvc": map[string]interface{}{
			"namespace": pvc.Namespace,
			"name":      pvc.Name,
			"uid":       string(pvc.UID),
			"phase":     string(pvc.Status.Phase),
		},
		"relationStatus": item.RelationStatus,
		"volumeMode":     item.VolumeMode,
		"accessModes":    item.AccessModes,
		"requestedBytes": item.RequestedBytes,
	}
	if item.StorageClass.Name != "" || item.StorageClass.State != "" {
		strong["storageClass"] = item.StorageClass
	}
	if sc != nil {
		strong["storageClassSpec"] = map[string]interface{}{
			"name":              sc.Name,
			"volumeBindingMode": storageClassBindingMode(sc),
			"allowExpansion":    storageClassAllowExpansion(sc),
			"reclaimPolicy":     storageClassReclaimPolicy(sc),
		}
	}
	if pv != nil {
		strong["pv"] = map[string]interface{}{
			"name":          pv.Name,
			"phase":         string(pv.Status.Phase),
			"reclaimPolicy": string(pv.Spec.PersistentVolumeReclaimPolicy),
		}
		if pv.Spec.ClaimRef != nil {
			strong["pvClaimRef"] = map[string]interface{}{
				"namespace": pv.Spec.ClaimRef.Namespace,
				"name":      pv.Spec.ClaimRef.Name,
				"uid":       string(pv.Spec.ClaimRef.UID),
			}
		}
		if nodeAffinity := nodeAffinityTerms(pv); len(nodeAffinity) > 0 {
			strong["pvNodeAffinity"] = nodeAffinity
		}
	}
	if podRefs.Status != "" {
		strong["podRefs"] = map[string]interface{}{
			"status":          podRefs.Status,
			"activePods":      podRefs.ActivePods,
			"terminatingPods": podRefs.TerminatingPods,
			"terminalPods":    podRefs.TerminalPods,
			"totalPods":       podRefs.TotalPods,
		}
	}
	for i := range findings {
		mergeFindingEvidence(&findings[i], strong, nil)
	}
	return findings
}

func mergeFindingEvidence(finding *StorageFinding, strong map[string]interface{}, weak map[string]interface{}) {
	if finding == nil {
		return
	}
	evidence := map[string]interface{}{}
	for key, value := range finding.Evidence {
		evidence[key] = value
	}
	if len(strong) > 0 {
		current, _ := evidence["strongEvidence"].(map[string]interface{})
		if current == nil {
			current = map[string]interface{}{}
		}
		for key, value := range strong {
			if _, exists := current[key]; !exists {
				current[key] = value
			}
		}
		evidence["strongEvidence"] = current
	}
	if len(weak) > 0 {
		current, _ := evidence["weakEvidence"].(map[string]interface{})
		if current == nil {
			current = map[string]interface{}{}
		}
		for key, value := range weak {
			if _, exists := current[key]; !exists {
				current[key] = value
			}
		}
		evidence["weakEvidence"] = current
	}
	finding.Evidence = sanitizeEvidenceMap(evidence)
}

func buildVolumeRisks(pvc *corev1.PersistentVolumeClaim, pv *corev1.PersistentVolume, sc *storagev1.StorageClass, item StorageVolumeCardItem, podRefs StoragePodRefs, query StorageOverviewQuery) []StorageFinding {
	risks := make([]StorageFinding, 0)
	switch pvc.Status.Phase {
	case corev1.ClaimPending:
		bindingMode := storageClassBindingMode(sc)
		if bindingMode == string(storagev1.VolumeBindingWaitForFirstConsumer) {
			if podRefs.ActivePods == 0 {
				risks = append(risks, newStorageFinding("waiting_first_consumer", storageSeverityInfo, "pvc", "PVC 正在等待第一个 Pod 消费后再绑定", "确认是否已有工作负载引用该 PVC"))
			} else {
				risks = append(risks, newStorageFinding("pvc_pending_with_consumer", storageSeverityWarning, "pvc", "PVC 使用 WaitForFirstConsumer 且已有 Pod 消费，但仍处于 Pending", "查看 Pod 调度事件和 StorageClass 拓扑约束"))
				if hasPodWithNodeName(podRefs.Items) {
					risks = append(risks, newStorageFinding("wait_first_consumer_with_node_name", storageSeverityWarning, "pod", "使用 WaitForFirstConsumer 的 Pod 设置了 spec.nodeName，调度器可能被绕过", "移除 Pod spec.nodeName，让调度器参与卷绑定决策"))
				}
			}
		} else if query.PendingAgeHours > 0 && time.Since(pvc.CreationTimestamp.Time) >= time.Duration(query.PendingAgeHours)*time.Hour {
			risks = append(risks, newStorageFinding("pvc_pending_timeout", storageSeverityWarning, "pvc", fmt.Sprintf("PVC Pending 已超过 %d 小时", query.PendingAgeHours), "检查 StorageClass、动态 provisioner、配额和 PV 匹配条件"))
		} else {
			risks = append(risks, newStorageFinding("pvc_pending_recent", storageSeverityInfo, "pvc", "PVC 尚未绑定到 PV", "刚创建的 PVC 可以短暂处于 Pending"))
		}
	case corev1.ClaimLost:
		risks = append(risks, newStorageFinding("pvc_lost", storageSeverityError, "pvc", "PVC 绑定关系已丢失", "检查 PV 是否被删除或绑定关系是否异常"))
	}
	if pv != nil {
		switch pv.Status.Phase {
		case corev1.VolumeReleased:
			if pv.Spec.PersistentVolumeReclaimPolicy == corev1.PersistentVolumeReclaimRetain {
				risks = append(risks, newStorageFinding("retain_released", storageSeverityWarning, "pv", "PV 已 Released 且回收策略为 Retain，后端数据可能仍保留", "确认是否需要手动回收、重新绑定或清理后端资源"))
			} else {
				risks = append(risks, newStorageFinding("pv_released", storageSeverityWarning, "pv", "PV 已 Released，需要确认回收流程", "检查 PVC 删除和后端存储回收状态"))
			}
		case corev1.VolumeFailed:
			risks = append(risks, newStorageFinding("pv_failed", storageSeverityError, "pv", "PV 处于 Failed 状态", "检查存储后端、PV 事件和 provisioner 日志"))
		}
		if query.RetainRiskEnabled && pv.Status.Phase == corev1.VolumeBound && pv.Spec.PersistentVolumeReclaimPolicy == corev1.PersistentVolumeReclaimRetain {
			risks = append(risks, newStorageFinding("retain_bound", storageSeverityInfo, "pv", "PV 回收策略为 Retain，删除 PVC 后数据不会自动清理", "按数据保留策略确认是否符合预期"))
		}
	}
	if item.UsagePercent != nil && *item.UsagePercent >= query.WarningUsagePercent {
		severity := storageSeverityWarning
		if *item.UsagePercent >= query.CriticalUsagePercent {
			severity = storageSeverityError
		}
		risks = append(risks, newStorageFinding("usage_high", severity, "metrics", fmt.Sprintf("容量使用率 %.0f%%，超过 %.0f%% 阈值", *item.UsagePercent, query.WarningUsagePercent), "确认业务增长、清理策略或扩容计划"))
	}
	risks = append(risks, buildPVCResizeFindings(pvc, sc, item)...)
	if pvc.Status.Phase == corev1.ClaimBound && item.VolumeMode == string(corev1.PersistentVolumeBlock) {
		risks = append(risks, newStorageFinding("block_volume", storageSeverityInfo, "pvc", "该 PVC 是 Block volume，以原始块设备方式使用", "Block volume 不提供文件系统层用量或文件视图"))
	}
	if hasAccessMode(item.AccessModes, "ReadWriteOncePod") {
		risks = append(risks, newStorageFinding("access_mode_rwop", storageSeverityInfo, "pvc", "该 PVC 使用 ReadWriteOncePod，语义上限制为整个集群单个 Pod 读写", "确认业务是否需要 RWOP 访问语义"))
	}
	if query.UnmountedRiskEnabled && pvc.Status.Phase == corev1.ClaimBound && podRefs.Status == "collected" && podRefs.ActivePods == 0 && time.Since(pvc.CreationTimestamp.Time) >= 30*time.Minute {
		risks = append(risks, newStorageFinding("unmounted", storageSeverityInfo, "pvc", "当前无非终态 Pod 使用该 PVC", "确认是否为 StatefulSet 保留卷、备份恢复或可回收资源"))
	}
	return sanitizeStorageFindings(attachPVCFindingEvidence(risks, pvc, pv, sc, item, podRefs))
}

func buildPVCDetail(pvc *corev1.PersistentVolumeClaim, item StorageVolumeCardItem) StoragePVCDetail {
	return StoragePVCDetail{
		UID:                       string(pvc.UID),
		ResourceVersion:           pvc.ResourceVersion,
		Name:                      pvc.Name,
		Namespace:                 pvc.Namespace,
		Phase:                     string(pvc.Status.Phase),
		RequestedBytes:            pvcRequestedBytes(pvc),
		CapacityBytes:             pvcCapacityBytes(pvc),
		AccessModes:               accessModesToStrings(pvc.Spec.AccessModes),
		VolumeMode:                pvcVolumeMode(pvc),
		VolumeAttributesClassName: pvcVolumeAttributesClassName(pvc),
		StorageClassName:          storageClassNameFromPVC(pvc),
		StorageClass:              item.StorageClass,
		PVName:                    pvc.Spec.VolumeName,
		RelationStatus:            item.RelationStatus,
		CreatedAt:                 formatRFC3339(pvc.CreationTimestamp.Time),
		Conditions:                pvcConditions(pvc),
		AllocatedResources:        pvcAllocatedResources(pvc),
		AllocatedResourceStatuses: pvcAllocatedResourceStatuses(pvc),
		Labels:                    pvc.Labels,
		Annotations:               pvc.Annotations,
	}
}

func buildPVCResizeFindings(pvc *corev1.PersistentVolumeClaim, sc *storagev1.StorageClass, item StorageVolumeCardItem) []StorageFinding {
	findings := make([]StorageFinding, 0)
	if pvc == nil {
		return findings
	}
	for _, condition := range pvc.Status.Conditions {
		if condition.Status != corev1.ConditionTrue {
			continue
		}
		switch condition.Type {
		case corev1.PersistentVolumeClaimResizing, corev1.PersistentVolumeClaimVolumeModifyingVolume:
			findings = append(findings, pvcResizeFinding("pvc_resize_pending", storageSeverityInfo, "PVC 正在进行扩容或卷修改", "等待存储控制器完成扩容，并结合 Events 查看进度", condition))
		case corev1.PersistentVolumeClaimFileSystemResizePending:
			findings = append(findings, pvcResizeFinding("pvc_filesystem_resize_pending", storageSeverityInfo, "PVC 文件系统扩容等待节点侧完成", "确认使用该 PVC 的 Pod 是否已重启或 kubelet 是否完成文件系统扩容", condition))
		case corev1.PersistentVolumeClaimControllerResizeError, corev1.PersistentVolumeClaimNodeResizeError, corev1.PersistentVolumeClaimVolumeModifyVolumeError:
			findings = append(findings, pvcResizeFinding("pvc_resize_failed", storageSeverityWarning, "PVC 扩容或卷修改出现错误", "查看 PVC/PV Events、CSI controller 和 kubelet 日志定位失败原因", condition))
		}
	}
	for resourceName, status := range pvc.Status.AllocatedResourceStatuses {
		if resourceName != corev1.ResourceStorage {
			continue
		}
		switch status {
		case corev1.PersistentVolumeClaimControllerResizeInProgress, corev1.PersistentVolumeClaimNodeResizePending, corev1.PersistentVolumeClaimNodeResizeInProgress:
			findings = append(findings, newStorageFinding("pvc_resize_pending", storageSeverityInfo, "pvc", "PVC 扩容状态正在推进", "等待控制面或节点侧完成扩容"))
		case corev1.PersistentVolumeClaimControllerResizeInfeasible, corev1.PersistentVolumeClaimNodeResizeInfeasible:
			findings = append(findings, newStorageFinding("pvc_resize_failed", storageSeverityWarning, "pvc", "PVC 扩容状态不可完成", "检查 StorageClass、CSI driver、配额和后端存储限制"))
		}
	}
	if currentCapacity, ok := pvcCurrentCapacityBytes(item); ok && pvcRequestedBytes(pvc) > currentCapacity && sc != nil && !storageClassAllowExpansion(sc) {
		findings = append(findings, newStorageFinding("storage_class_expansion_disabled", storageSeverityWarning, "pvc", "PVC 申请容量大于当前容量，但 StorageClass 未启用扩容", "确认是否需要更换支持扩容的 StorageClass 或按变更流程处理"))
	}
	return uniqueStorageFindings(findings)
}

func pvcResizeFinding(code string, severity string, message string, suggestion string, condition corev1.PersistentVolumeClaimCondition) StorageFinding {
	finding := newStorageFinding(code, severity, "pvc", message, suggestion)
	finding.Evidence = map[string]interface{}{
		"conditionType": string(condition.Type),
		"status":        string(condition.Status),
	}
	if condition.Reason != "" {
		finding.Evidence["reason"] = condition.Reason
	}
	if condition.Message != "" {
		finding.Evidence["message"] = condition.Message
	}
	return finding
}

func uniqueStorageFindings(findings []StorageFinding) []StorageFinding {
	seen := make(map[string]struct{}, len(findings))
	result := make([]StorageFinding, 0, len(findings))
	for _, finding := range findings {
		if _, ok := seen[finding.Code]; ok {
			continue
		}
		seen[finding.Code] = struct{}{}
		result = append(result, finding)
	}
	return result
}

func sanitizeStorageFindings(findings []StorageFinding) []StorageFinding {
	for i := range findings {
		findings[i].Evidence = sanitizeEvidenceMap(findings[i].Evidence)
	}
	return findings
}

func sanitizeEvidenceMap(evidence map[string]interface{}) map[string]interface{} {
	if len(evidence) == 0 {
		return evidence
	}
	result := make(map[string]interface{}, len(evidence))
	for key, value := range evidence {
		if storageEvidenceKeySensitive(key) {
			result[key] = "已脱敏"
			continue
		}
		result[key] = sanitizeEvidenceValue(value)
	}
	return result
}

func sanitizeEvidenceValue(value interface{}) interface{} {
	switch typed := value.(type) {
	case map[string]interface{}:
		return sanitizeEvidenceMap(typed)
	case map[string]string:
		next := make(map[string]interface{}, len(typed))
		for key, item := range typed {
			next[key] = item
		}
		return sanitizeEvidenceMap(next)
	case []interface{}:
		result := make([]interface{}, 0, len(typed))
		for _, item := range typed {
			result = append(result, sanitizeEvidenceValue(item))
		}
		return result
	case []StorageNodeSelect:
		result := make([]interface{}, 0, len(typed))
		for _, item := range typed {
			result = append(result, map[string]interface{}{
				"key":      item.Key,
				"operator": item.Operator,
				"values":   item.Values,
			})
		}
		return result
	default:
		return value
	}
}

func storageEvidenceKeySensitive(key string) bool {
	key = strings.ToLower(key)
	sensitiveParts := []string{
		"secret",
		"password",
		"passwd",
		"token",
		"credential",
		"accesskey",
		"secretkey",
		"privatekey",
		"volumehandle",
		"hostpath",
		"localpath",
		"nodepath",
	}
	for _, part := range sensitiveParts {
		if strings.Contains(key, part) {
			return true
		}
	}
	return false
}

func pvcCurrentCapacityBytes(item StorageVolumeCardItem) (int64, bool) {
	for _, value := range []*int64{item.CapacityBytes, item.PVCapacityBytes} {
		if value != nil {
			return *value, true
		}
	}
	return 0, false
}

func pvcConditions(pvc *corev1.PersistentVolumeClaim) []StoragePVCCondition {
	if pvc == nil || len(pvc.Status.Conditions) == 0 {
		return nil
	}
	items := make([]StoragePVCCondition, 0, len(pvc.Status.Conditions))
	for _, condition := range pvc.Status.Conditions {
		items = append(items, StoragePVCCondition{
			Type:               string(condition.Type),
			Status:             string(condition.Status),
			Reason:             condition.Reason,
			Message:            condition.Message,
			LastTransitionTime: formatRFC3339(condition.LastTransitionTime.Time),
		})
	}
	return items
}

func pvcAllocatedResources(pvc *corev1.PersistentVolumeClaim) map[string]int64 {
	if pvc == nil || len(pvc.Status.AllocatedResources) == 0 {
		return nil
	}
	result := make(map[string]int64, len(pvc.Status.AllocatedResources))
	for name, quantity := range pvc.Status.AllocatedResources {
		result[string(name)] = quantity.Value()
	}
	return result
}

func pvcAllocatedResourceStatuses(pvc *corev1.PersistentVolumeClaim) map[string]string {
	if pvc == nil || len(pvc.Status.AllocatedResourceStatuses) == 0 {
		return nil
	}
	result := make(map[string]string, len(pvc.Status.AllocatedResourceStatuses))
	for name, status := range pvc.Status.AllocatedResourceStatuses {
		result[string(name)] = string(status)
	}
	return result
}

func buildPVDetail(pv *corev1.PersistentVolume) *StoragePVDetail {
	if pv == nil {
		return nil
	}
	detail := &StoragePVDetail{
		UID:              string(pv.UID),
		ResourceVersion:  pv.ResourceVersion,
		Name:             pv.Name,
		Phase:            string(pv.Status.Phase),
		CapacityBytes:    pvCapacityBytes(pv),
		AccessModes:      accessModesToStrings(pv.Spec.AccessModes),
		ReclaimPolicy:    string(pv.Spec.PersistentVolumeReclaimPolicy),
		StorageClassName: storageClassNameFromPV(pv),
		VolumeMode:       pvVolumeMode(pv),
		CreatedAt:        formatRFC3339(pv.CreationTimestamp.Time),
		NodeAffinity:     nodeAffinityTerms(pv),
	}
	if pv.Spec.ClaimRef != nil {
		detail.ClaimRef = &StorageClaimRef{Namespace: pv.Spec.ClaimRef.Namespace, Name: pv.Spec.ClaimRef.Name, UID: string(pv.Spec.ClaimRef.UID)}
	}
	return detail
}

func buildStorageClassDetail(sc *storagev1.StorageClass) *StorageClassDetail {
	if sc == nil {
		return nil
	}
	return &StorageClassDetail{
		Name:                 sc.Name,
		Provisioner:          sc.Provisioner,
		ReclaimPolicy:        storageClassReclaimPolicy(sc),
		VolumeBindingMode:    storageClassBindingMode(sc),
		AllowVolumeExpansion: storageClassAllowExpansion(sc),
		IsDefault:            storageClassIsDefault(sc),
		DefaultClass:         storageClassIsDefault(sc),
		CreatedAt:            formatRFC3339(sc.CreationTimestamp.Time),
		ParametersSummary:    storageClassParametersSummary(sc),
		Redaction:            storageClassRedaction(sc),
		MountOptions:         storageClassMountOptions(sc),
		AllowedTopologies:    storageClassAllowedTopologies(sc),
	}
}

func backendInfoFromPV(pv *corev1.PersistentVolume) StorageBackendInfo {
	if pv == nil {
		return StorageBackendInfo{Type: "unknown"}
	}
	switch {
	case pv.Spec.NFS != nil:
		return StorageBackendInfo{
			Type:    "nfs",
			Summary: fmt.Sprintf("%s:%s", pv.Spec.NFS.Server, pv.Spec.NFS.Path),
			Fields:  map[string]string{"server": pv.Spec.NFS.Server, "path": pv.Spec.NFS.Path},
		}
	case pv.Spec.CSI != nil:
		fields := map[string]string{
			"driver":       pv.Spec.CSI.Driver,
			"volumeHandle": redactIdentifier(pv.Spec.CSI.VolumeHandle),
		}
		if pv.Spec.CSI.FSType != "" {
			fields["fsType"] = pv.Spec.CSI.FSType
		}
		return StorageBackendInfo{Type: "csi", Summary: pv.Spec.CSI.Driver, Fields: fields}
	case pv.Spec.Local != nil:
		return StorageBackendInfo{Type: "local", Summary: "路径已脱敏", Fields: map[string]string{"path": "已脱敏"}}
	case pv.Spec.HostPath != nil:
		return StorageBackendInfo{Type: "hostPath", Summary: "HostPath，路径已脱敏", Fields: map[string]string{"path": "已脱敏"}}
	default:
		return StorageBackendInfo{Type: "unknown"}
	}
}

func storageUsageScope(backend StorageBackendInfo, volumeMode string) string {
	if volumeMode == string(corev1.PersistentVolumeBlock) {
		return "unknown"
	}
	if storageBackendIsShared(backend) {
		return "backend"
	}
	if backend.Type == "unknown" || backend.Type == "" {
		return "unknown"
	}
	return "pvc"
}

func storageBackendIsShared(backend StorageBackendInfo) bool {
	backendType := strings.ToLower(backend.Type)
	summary := strings.ToLower(backend.Summary)
	return strings.Contains(backendType, "nfs") || strings.Contains(summary, "nfs") || strings.Contains(summary, "shared")
}

func (s *StorageOverviewService) listPVCEvents(ctx context.Context, clientset kubernetes.Interface, namespace string, pvcName string) ([]StorageEvent, error) {
	pvc, err := clientset.CoreV1().PersistentVolumeClaims(namespace).Get(ctx, pvcName, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	return s.listEventsForObjectUID(ctx, clientset, namespace, "PersistentVolumeClaim", pvcName, string(pvc.UID))
}

func (s *StorageOverviewService) listRelatedEvents(ctx context.Context, clientset kubernetes.Interface, pv *corev1.PersistentVolume, podRefs []StoragePodRef) []StorageEvent {
	result := make([]StorageEvent, 0)
	seen := make(map[string]struct{})
	if pv != nil {
		events, err := s.listEventsForObjectUID(ctx, clientset, "", "PersistentVolume", pv.Name, string(pv.UID))
		if err == nil {
			result = appendUniqueStorageEvents(result, events, seen)
		}
	}
	for _, pod := range podRefs {
		events, err := s.listEventsForObjectUID(ctx, clientset, pod.Namespace, "Pod", pod.Name, pod.UID)
		if err == nil {
			result = appendUniqueStorageEvents(result, events, seen)
		}
	}
	sortStorageEvents(result)
	return result
}

func (s *StorageOverviewService) listEventsForObject(ctx context.Context, clientset kubernetes.Interface, namespace, kind, name string) ([]StorageEvent, error) {
	var uid string
	switch kind {
	case "Pod":
		o, e := clientset.CoreV1().Pods(namespace).Get(ctx, name, metav1.GetOptions{})
		if e != nil {
			return nil, e
		}
		uid = string(o.UID)
	case "PersistentVolume":
		o, e := clientset.CoreV1().PersistentVolumes().Get(ctx, name, metav1.GetOptions{})
		if e != nil {
			return nil, e
		}
		uid = string(o.UID)
	case "PersistentVolumeClaim":
		o, e := clientset.CoreV1().PersistentVolumeClaims(namespace).Get(ctx, name, metav1.GetOptions{})
		if e != nil {
			return nil, e
		}
		uid = string(o.UID)
	default:
		return nil, fmt.Errorf("不支持的存储事件对象")
	}
	return s.listEventsForObjectUID(ctx, clientset, namespace, kind, name, uid)
}

func (s *StorageOverviewService) listEventsV1ForObject(ctx context.Context, clientset kubernetes.Interface, namespace, kind, name string) ([]StorageEvent, error) {
	return s.listEventsForObject(ctx, clientset, namespace, kind, name)
}

func (s *StorageOverviewService) listEventsForObjectUID(ctx context.Context, k kubernetes.Interface, ns, kind, name, uid string) ([]StorageEvent, error) {
	events, cut, err := s.storageEventsInventory(ctx, k, ns, kind, name, uid)
	if err != nil {
		return nil, err
	}
	if cut {
		return nil, fmt.Errorf("事件读取达到上限")
	}
	return limitStorageEvents(events, 50), nil
}
func (s *StorageOverviewService) storageEventsInventory(ctx context.Context, k kubernetes.Interface, ns, kind, name, uid string) ([]StorageEvent, bool, error) {
	if uid == "" {
		return []StorageEvent{}, false, nil
	}
	result := []StorageEvent{}
	events, cut, err := storagePagedItems(ctx, 500, func(ctx context.Context, o metav1.ListOptions) ([]eventsv1.Event, string, error) {
		o.FieldSelector = fmt.Sprintf("regarding.uid=%s", uid)
		l, e := k.EventsV1().Events(ns).List(ctx, o)
		if e != nil {
			return nil, "", e
		}
		return l.Items, l.Continue, nil
	})
	if err == nil {
		for _, e := range events {
			if string(e.Regarding.UID) == uid && e.Regarding.Kind == kind && e.Regarding.Name == name {
				result = append(result, storageEventFromEventsV1(e))
			}
		}
	} else if apierrors.IsNotFound(err) || apierrors.IsMethodNotSupported(err) {
		core, coreCut, e := storagePagedItems(ctx, 500, func(ctx context.Context, o metav1.ListOptions) ([]corev1.Event, string, error) {
			o.FieldSelector = fmt.Sprintf("involvedObject.uid=%s", uid)
			l, e := k.CoreV1().Events(ns).List(ctx, o)
			if e != nil {
				return nil, "", e
			}
			return l.Items, l.Continue, nil
		})
		if e != nil {
			return nil, false, e
		}
		cut = coreCut
		for _, e := range core {
			if string(e.InvolvedObject.UID) == uid && e.InvolvedObject.Kind == kind && e.InvolvedObject.Name == name {
				result = append(result, storageEventFromCoreEvent(e))
			}
		}
	} else {
		return nil, false, err
	}
	sortStorageEvents(result)
	return result, cut, nil
}

func storageEventFromCoreEvent(event corev1.Event) StorageEvent {
	return StorageEvent{
		Type:    event.Type,
		Reason:  event.Reason,
		Message: storageEvidenceText(event.Message),
		UID:     string(event.UID), InvolvedUID: string(event.InvolvedObject.UID), CollectedAt: time.Now().UTC().Format(time.RFC3339), ReceivedAt: formatRFC3339(event.CreationTimestamp.Time), TimeBasis: "event_last_timestamp",
		Source:            event.Source.Component,
		Count:             event.Count,
		FirstTimestamp:    formatRFC3339(event.FirstTimestamp.Time),
		LastTimestamp:     formatRFC3339(event.LastTimestamp.Time),
		InvolvedKind:      event.InvolvedObject.Kind,
		InvolvedName:      event.InvolvedObject.Name,
		InvolvedNamespace: event.InvolvedObject.Namespace,
	}
}

func storageEventFromEventsV1(event eventsv1.Event) StorageEvent {
	first, last := event.EventTime.Time, event.EventTime.Time
	basis := "event_time"
	count := event.DeprecatedCount
	if count < 1 {
		count = 1
	}
	if !event.DeprecatedFirstTimestamp.IsZero() {
		first = event.DeprecatedFirstTimestamp.Time
	}
	if !event.DeprecatedLastTimestamp.IsZero() {
		last = event.DeprecatedLastTimestamp.Time
		basis = "deprecated_last_timestamp"
	}
	if event.Series != nil && !event.Series.LastObservedTime.IsZero() {
		last = event.Series.LastObservedTime.Time
		count = event.Series.Count
		basis = "series_last_observed_time"
	}
	if last.IsZero() {
		last = event.CreationTimestamp.Time
		basis = "received_at"
	}
	if first.IsZero() {
		first = last
	}
	return StorageEvent{UID: string(event.UID), InvolvedUID: string(event.Regarding.UID), CollectedAt: time.Now().UTC().Format(time.RFC3339), ReceivedAt: formatRFC3339(event.CreationTimestamp.Time), TimeBasis: basis, Type: event.Type, Reason: event.Reason, Message: storageEvidenceText(event.Note), Source: event.ReportingController, Count: count, FirstTimestamp: formatRFC3339(first), LastTimestamp: formatRFC3339(last), InvolvedKind: event.Regarding.Kind, InvolvedName: event.Regarding.Name, InvolvedNamespace: event.Regarding.Namespace}
}

func limitStorageEvents(events []StorageEvent, limit int) []StorageEvent {
	if limit <= 0 || len(events) <= limit {
		return events
	}
	return events[:limit]
}

func appendUniqueStorageEvents(base []StorageEvent, next []StorageEvent, seen map[string]struct{}) []StorageEvent {
	if seen == nil {
		seen = make(map[string]struct{}, len(base))
	}
	for _, event := range base {
		seen[storageEventKey(event)] = struct{}{}
	}
	for _, event := range next {
		key := storageEventKey(event)
		if _, ok := seen[key]; ok {
			continue
		}
		base = append(base, event)
		seen[key] = struct{}{}
	}
	return base
}

func storageEventKey(event StorageEvent) string {
	return strings.Join([]string{
		event.InvolvedNamespace,
		event.InvolvedKind,
		event.InvolvedName,
		event.Reason,
		event.Message,
		event.LastTimestamp,
	}, "\x00")
}

func sortStorageEvents(events []StorageEvent) {
	sort.SliceStable(events, func(i, j int) bool {
		return storageEventSortTime(events[i]).After(storageEventSortTime(events[j]))
	})
}

func storageEventSortTime(event StorageEvent) time.Time {
	if event.LastTimestamp != "" {
		if t, err := time.Parse(time.RFC3339, event.LastTimestamp); err == nil {
			return t
		}
	}
	if event.FirstTimestamp != "" {
		if t, err := time.Parse(time.RFC3339, event.FirstTimestamp); err == nil {
			return t
		}
	}
	return time.Time{}
}

func pvcRequestedBytes(pvc *corev1.PersistentVolumeClaim) int64 {
	if pvc == nil || pvc.Spec.Resources.Requests == nil {
		return 0
	}
	if value, ok := pvc.Spec.Resources.Requests[corev1.ResourceStorage]; ok {
		return value.Value()
	}
	return 0
}

func pvcCapacityBytes(pvc *corev1.PersistentVolumeClaim) *int64 {
	if pvc == nil || pvc.Status.Capacity == nil {
		return nil
	}
	if value, ok := pvc.Status.Capacity[corev1.ResourceStorage]; ok {
		bytes := value.Value()
		return &bytes
	}
	return nil
}

func pvCapacityBytes(pv *corev1.PersistentVolume) *int64 {
	if pv == nil || pv.Spec.Capacity == nil {
		return nil
	}
	if value, ok := pv.Spec.Capacity[corev1.ResourceStorage]; ok {
		bytes := value.Value()
		return &bytes
	}
	return nil
}

func pvcVolumeMode(pvc *corev1.PersistentVolumeClaim) string {
	if pvc == nil || pvc.Spec.VolumeMode == nil {
		return string(corev1.PersistentVolumeFilesystem)
	}
	return string(*pvc.Spec.VolumeMode)
}

func pvcVolumeAttributesClassName(pvc *corev1.PersistentVolumeClaim) string {
	if pvc == nil || pvc.Spec.VolumeAttributesClassName == nil {
		return ""
	}
	return *pvc.Spec.VolumeAttributesClassName
}

func pvVolumeMode(pv *corev1.PersistentVolume) string {
	if pv == nil || pv.Spec.VolumeMode == nil {
		return string(corev1.PersistentVolumeFilesystem)
	}
	return string(*pv.Spec.VolumeMode)
}

func storageClassNameFromPVC(pvc *corev1.PersistentVolumeClaim) string {
	if pvc == nil || pvc.Spec.StorageClassName == nil {
		return ""
	}
	return *pvc.Spec.StorageClassName
}

func storageClassNameFromPV(pv *corev1.PersistentVolume) string {
	if pv == nil {
		return ""
	}
	return pv.Spec.StorageClassName
}

func displayStorageClassName(name string) string {
	if name == "" {
		return "未指定 StorageClass"
	}
	return name
}

func accessModesToStrings(modes []corev1.PersistentVolumeAccessMode) []string {
	result := make([]string, 0, len(modes))
	for _, mode := range modes {
		result = append(result, string(mode))
	}
	return result
}

func hasAccessMode(modes []string, mode string) bool {
	for _, item := range modes {
		if item == mode {
			return true
		}
	}
	return false
}

func pvcKey(namespace string, name string) string {
	return namespace + "/" + name
}

func ageSeconds(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	seconds := int64(time.Since(t).Seconds())
	if seconds < 0 {
		return 0
	}
	return seconds
}

func formatRFC3339(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339)
}

func storageClassProvisioner(sc *storagev1.StorageClass) string {
	if sc == nil {
		return ""
	}
	return sc.Provisioner
}

func storageClassReclaimPolicy(sc *storagev1.StorageClass) string {
	if sc == nil || sc.ReclaimPolicy == nil {
		return ""
	}
	return string(*sc.ReclaimPolicy)
}

func storageClassBindingMode(sc *storagev1.StorageClass) string {
	if sc == nil || sc.VolumeBindingMode == nil {
		return ""
	}
	return string(*sc.VolumeBindingMode)
}

func storageClassAllowExpansion(sc *storagev1.StorageClass) bool {
	return sc != nil && sc.AllowVolumeExpansion != nil && *sc.AllowVolumeExpansion
}

func storageClassIsDefault(sc *storagev1.StorageClass) bool {
	if sc == nil {
		return false
	}
	return sc.Annotations["storageclass.kubernetes.io/is-default-class"] == "true" ||
		sc.Annotations["storageclass.beta.kubernetes.io/is-default-class"] == "true"
}

func effectiveDefaultStorageClass(items []storagev1.StorageClass) string {
	var current *storagev1.StorageClass
	for i := range items {
		sc := &items[i]
		if !storageClassIsDefault(sc) {
			continue
		}
		if current == nil || sc.CreationTimestamp.After(current.CreationTimestamp.Time) {
			current = sc
		}
	}
	if current == nil {
		return ""
	}
	return current.Name
}

func defaultStorageClassDiagnostics(items []storagev1.StorageClass) *StorageDefaultClassDiagnostics {
	defaults := make([]storagev1.StorageClass, 0)
	for i := range items {
		if storageClassIsDefault(&items[i]) {
			defaults = append(defaults, items[i])
		}
	}
	sort.Slice(defaults, func(i, j int) bool {
		return defaults[i].CreationTimestamp.Before(&defaults[j].CreationTimestamp)
	})
	diagnostics := &StorageDefaultClassDiagnostics{
		Count:  len(defaults),
		Reason: "no_default_class",
		Items:  make([]StorageDefaultClassItem, 0, len(defaults)),
	}
	for _, sc := range defaults {
		diagnostics.Items = append(diagnostics.Items, StorageDefaultClassItem{
			Name:              sc.Name,
			CreationTimestamp: formatRFC3339(sc.CreationTimestamp.Time),
		})
	}
	if len(defaults) == 0 {
		return diagnostics
	}
	effective := defaults[len(defaults)-1]
	diagnostics.EffectiveDefaultClass = effective.Name
	diagnostics.Reason = "single_default"
	if len(defaults) > 1 {
		diagnostics.Reason = "multiple_defaults_latest_created_wins"
	}
	return diagnostics
}

func storageClassParametersSummary(sc *storagev1.StorageClass) map[string]string {
	if sc == nil || len(sc.Parameters) == 0 {
		return nil
	}
	allowed := map[string]struct{}{
		"type":      {},
		"fstype":    {},
		"fsType":    {},
		"encrypted": {},
	}
	result := make(map[string]string)
	for key, value := range sc.Parameters {
		if _, ok := allowed[key]; ok && !isSensitiveStorageKey(key) {
			result[key] = value
		}
	}
	if len(result) == 0 {
		return nil
	}
	return result
}

func storageClassRedaction(sc *storagev1.StorageClass) *StorageRedaction {
	if sc == nil || len(sc.Parameters) == 0 {
		return nil
	}
	visible := len(storageClassParametersSummary(sc))
	redacted := len(sc.Parameters) - visible
	if redacted <= 0 {
		return nil
	}
	return &StorageRedaction{RedactedKeys: redacted, HiddenByPolicy: true}
}

func isSensitiveStorageKey(key string) bool {
	lower := strings.ToLower(key)
	sensitive := []string{"secret", "password", "passwd", "token", "credential", "accesskey", "secretkey", "privatekey"}
	for _, item := range sensitive {
		if strings.Contains(lower, item) {
			return true
		}
	}
	return strings.Contains(lower, "csi.storage.k8s.io") || lower == "storage.kubernetes.io/csiprovisioneridentity"
}

func storageClassMountOptions(sc *storagev1.StorageClass) []string {
	if sc == nil {
		return nil
	}
	return append([]string{}, sc.MountOptions...)
}

func storageClassAllowedTopologies(sc *storagev1.StorageClass) []string {
	if sc == nil {
		return nil
	}
	result := make([]string, 0)
	for _, term := range sc.AllowedTopologies {
		for _, expr := range term.MatchLabelExpressions {
			result = append(result, fmt.Sprintf("%s %s", expr.Key, strings.Join(expr.Values, ",")))
		}
	}
	return result
}

func storageClassAgeSeconds(sc *storagev1.StorageClass) int64 {
	if sc == nil {
		return 0
	}
	return ageSeconds(sc.CreationTimestamp.Time)
}

func redactIdentifier(value string) string {
	if value == "" {
		return ""
	}
	if len(value) <= 8 {
		return "****"
	}
	return "****" + value[len(value)-4:]
}

func matchUsageStatus(item StorageVolumeCardItem, status string, query StorageOverviewQuery) bool {
	switch status {
	case "not_collected", "uncollected":
		return item.Usage.Status == "not_collected" || item.UsageSource == VolumeUsageSourceNone
	case "partial":
		return item.Usage.Status == "partial"
	case "collected":
		return item.Usage.Status == "collected"
	case "error":
		return item.Usage.Status == "error"
	case "not_supported":
		return item.Usage.Status == "not_supported"
	case "normal":
		return item.UsagePercent != nil && *item.UsagePercent < query.WarningUsagePercent
	case "warning":
		return item.UsagePercent != nil && *item.UsagePercent >= query.WarningUsagePercent && *item.UsagePercent < query.CriticalUsagePercent
	case "critical":
		return item.UsagePercent != nil && *item.UsagePercent >= query.CriticalUsagePercent
	default:
		return true
	}
}

func volumeHasRisk(item StorageVolumeCardItem, riskType string) bool {
	if riskType == "any" {
		return len(item.Findings) > 0
	}
	if riskType == "abnormal_phase" {
		return volumeHasAnyRisk(item, "pvc_pending_timeout", "pvc_lost", "pv_released", "retain_released", "pv_failed")
	}
	if riskType == "pv_abnormal" {
		return volumeHasAnyRisk(item, "pv_released", "retain_released", "pv_failed")
	}
	for _, risk := range item.Findings {
		if risk.Code == riskType || risk.Type == riskType {
			return true
		}
	}
	return false
}

func volumeMatchesRiskLevel(item StorageVolumeCardItem, level string) bool {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "", "all":
		return true
	case "problem":
		return hasRiskSeverity(item)
	case "notice":
		return hasNoticeSeverity(item)
	default:
		return false
	}
}

func volumeHasAnyRisk(item StorageVolumeCardItem, riskTypes ...string) bool {
	for _, risk := range item.Findings {
		for _, riskType := range riskTypes {
			if risk.Code == riskType || risk.Type == riskType {
				return true
			}
		}
	}
	return false
}

func volumeHasSeverity(item StorageVolumeCardItem, severity string) bool {
	for _, finding := range item.Findings {
		if finding.Severity == severity {
			return true
		}
	}
	return false
}

func hasRiskSeverity(item StorageVolumeCardItem) bool {
	return volumeHasSeverity(item, storageSeverityError) || volumeHasSeverity(item, storageSeverityWarning)
}

func hasNoticeSeverity(item StorageVolumeCardItem) bool {
	return volumeHasSeverity(item, storageSeverityInfo)
}

func pvHasRisk(item StoragePVListItem, riskType string) bool {
	for _, finding := range item.Findings {
		if finding.Code == riskType || finding.Type == riskType {
			return true
		}
	}
	return false
}

func pvHasSeverity(item StoragePVListItem, severity string) bool {
	for _, finding := range item.Findings {
		if finding.Severity == severity {
			return true
		}
	}
	return false
}

func pvMatchesRiskLevel(item StoragePVListItem, level string) bool {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "", "all":
		return true
	case "problem":
		return pvHasSeverity(item, storageSeverityError) || pvHasSeverity(item, storageSeverityWarning)
	case "notice":
		return pvHasSeverity(item, storageSeverityInfo)
	default:
		return false
	}
}

func pvFindingRank(item StoragePVListItem) int {
	if pvHasSeverity(item, storageSeverityError) {
		return 0
	}
	if pvHasSeverity(item, storageSeverityWarning) {
		return 1
	}
	if pvHasSeverity(item, storageSeverityInfo) {
		return 2
	}
	return 3
}

func matchStorageKeyword(item StorageVolumeCardItem, pv *corev1.PersistentVolume, sc *storagev1.StorageClass, keyword string) bool {
	values := []string{
		item.PVCName,
		item.Namespace,
		item.PVName,
		item.StorageClassName,
		item.BackendSummary,
		item.BackendType,
	}
	if pv != nil {
		values = append(values, pv.Name)
	}
	if sc != nil {
		values = append(values, sc.Name, sc.Provisioner)
	}
	for _, value := range values {
		if strings.Contains(strings.ToLower(value), keyword) {
			return true
		}
	}
	return false
}

func matchPVKeyword(item StoragePVListItem, keyword string) bool {
	values := []string{
		item.Name,
		item.StorageClassName,
		item.Phase,
		item.RelationStatus,
		item.Backend.Type,
		item.Backend.Summary,
	}
	if item.ClaimRef != nil {
		values = append(values, item.ClaimRef.Namespace, item.ClaimRef.Name, item.ClaimRef.UID)
	}
	for _, value := range item.Backend.Fields {
		values = append(values, value)
	}
	for _, value := range values {
		if strings.Contains(strings.ToLower(value), keyword) {
			return true
		}
	}
	return false
}

func mergeRisks(base []VolumeRiskReason, next []VolumeRiskReason) []VolumeRiskReason {
	seen := make(map[string]struct{}, len(base))
	for _, risk := range base {
		seen[risk.Code] = struct{}{}
	}
	for _, risk := range next {
		if _, ok := seen[risk.Code]; ok {
			continue
		}
		base = append(base, risk)
		seen[risk.Code] = struct{}{}
	}
	return base
}

func nodeAffinityTerms(pv *corev1.PersistentVolume) []StorageNodeSelect {
	if pv == nil || pv.Spec.NodeAffinity == nil || pv.Spec.NodeAffinity.Required == nil {
		return nil
	}
	result := make([]StorageNodeSelect, 0)
	for _, term := range pv.Spec.NodeAffinity.Required.NodeSelectorTerms {
		for _, expr := range term.MatchExpressions {
			result = append(result, StorageNodeSelect{
				Key:      expr.Key,
				Operator: string(expr.Operator),
				Values:   expr.Values,
			})
		}
	}
	return result
}

func podWorkload(pod *corev1.Pod) string {
	if pod == nil || len(pod.OwnerReferences) == 0 {
		return ""
	}
	owner := pod.OwnerReferences[0]
	return owner.Kind + "/" + owner.Name
}

func podWorkloadParts(pod *corev1.Pod) (string, string) {
	if pod == nil || len(pod.OwnerReferences) == 0 {
		return "", ""
	}
	owner := pod.OwnerReferences[0]
	return owner.Kind, owner.Name
}

func selfSubjectStorageAllowed(ctx context.Context, clientset kubernetes.Interface, verb string, group string, resource string, subresource string, namespace string) (bool, string, error) {
	review := &authv1.SelfSubjectAccessReview{
		Spec: authv1.SelfSubjectAccessReviewSpec{
			ResourceAttributes: &authv1.ResourceAttributes{
				Namespace:   namespace,
				Verb:        verb,
				Group:       group,
				Resource:    resource,
				Subresource: subresource,
			},
		},
	}
	result, err := clientset.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, review, metav1.CreateOptions{})
	if err != nil {
		return false, "", err
	}
	return result.Status.Allowed, result.Status.Reason, nil
}

func diagnosticStatus(ok bool) string {
	if ok {
		return "pass"
	}
	return "warning"
}

func diagnosticSeverity(ok bool) string {
	if ok {
		return "info"
	}
	return "warning"
}
