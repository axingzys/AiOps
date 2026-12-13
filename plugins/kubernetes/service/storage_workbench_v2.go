package service

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/kubernetes"
)

const (
	storageWorkbenchV2DefaultPageSize = 20
	storageWorkbenchV2MaxPageSize     = 200
	storageWorkbenchV2WarningPercent  = 80.0
	storageWorkbenchV2CriticalPercent = 90.0
	storageWorkbenchV2GracePeriod     = 24 * time.Hour
)

// StorageWorkbenchV2Service owns the read-only storage workbench projection.
// It deliberately has no mutation methods and no request-controlled risk policy.
type StorageWorkbenchV2Service struct {
	overview *StorageOverviewService
}

func NewStorageWorkbenchV2Service() *StorageWorkbenchV2Service {
	return &StorageWorkbenchV2Service{overview: NewStorageOverviewService()}
}

type StorageWorkbenchV2VolumeQuery struct {
	ClusterID    uint
	Q            string
	Usage        string
	Namespace    string
	Status       string
	Attention    *bool
	StorageClass string
	Page         int
	PageSize     int
}

type StorageWorkbenchV2PolicyQuery struct {
	ClusterID uint
	Q         string
	Attention *bool
}

type StorageWorkbenchV2Finding struct {
	Code       string `json:"code"`
	Severity   string `json:"severity"`
	Message    string `json:"message"`
	Suggestion string `json:"suggestion,omitempty"`
}

type StorageWorkbenchV2Usage struct {
	Measurement    string                   `json:"measurement,omitempty"`
	CapacityBasis  string                   `json:"capacityBasis,omitempty"`
	Backend        *StorageWorkbenchV2Usage `json:"backend,omitempty"`
	Status         string                   `json:"status"`
	UsedBytes      *int64                   `json:"usedBytes,omitempty"`
	CapacityBytes  *int64                   `json:"capacityBytes,omitempty"`
	AvailableBytes *int64                   `json:"availableBytes,omitempty"`
	UsagePercent   *float64                 `json:"usagePercent,omitempty"`
	Reason         string                   `json:"reason,omitempty"`
	Source         string                   `json:"source,omitempty"`
	Scope          string                   `json:"scope,omitempty"`
	SharedBackend  bool                     `json:"sharedBackend,omitempty"`
	CollectedAt    string                   `json:"collectedAt,omitempty"`
}

type StorageWorkbenchV2Volume struct {
	NFS            *StorageNFSDirectoryTarget  `json:"-"`
	Ref            model.ResourceRef           `json:"ref"`
	ID             string                      `json:"id"`
	Kind           string                      `json:"kind"`
	Name           string                      `json:"name"`
	Namespace      string                      `json:"namespace,omitempty"`
	PVCName        string                      `json:"pvcName,omitempty"`
	PVName         string                      `json:"pvName,omitempty"`
	Phase          string                      `json:"phase"`
	RelationStatus string                      `json:"relationStatus,omitempty"`
	StorageClass   string                      `json:"storageClass,omitempty"`
	RequestedBytes *int64                      `json:"requestedBytes,omitempty"`
	CapacityBytes  *int64                      `json:"capacityBytes,omitempty"`
	Usage          *StorageWorkbenchV2Usage    `json:"usage,omitempty"`
	ConsumerStatus string                      `json:"consumerStatus"`
	ConsumerCount  int                         `json:"consumerCount"`
	ConsumerNames  []string                    `json:"consumerNames,omitempty"`
	Findings       []StorageWorkbenchV2Finding `json:"findings"`
	DataGaps       []StorageWorkbenchV2DataGap `json:"dataGaps"`
	CreatedAt      string                      `json:"createdAt,omitempty"`
}

type StorageWorkbenchV2Summary struct {
	UsageBackendOnly int `json:"usageBackendOnly"`
	UsageUnavailable int `json:"usageUnavailable"`
	UsageStale       int `json:"usageStale"`
	Total            int `json:"total"`
	Attention        int `json:"attention"`
	Pending          int `json:"pending"`
	Lost             int `json:"lost"`
	Released         int `json:"released"`
	Failed           int `json:"failed"`
	UsageCollected   int `json:"usageCollected"`
	UsageTotal       int `json:"usageTotal"`
}

type StorageWorkbenchV2DataStatus struct {
	KubernetesAPI string `json:"kubernetesApi"`
	Prometheus    string `json:"prometheus,omitempty"`
	Metrics       string `json:"metrics"`
	Consumers     string `json:"consumers,omitempty"`
}

type StorageWorkbenchV2FacetValue struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

type StorageWorkbenchV2Facets struct {
	Namespaces     []StorageWorkbenchV2FacetValue `json:"namespaces"`
	StorageClasses []StorageWorkbenchV2FacetValue `json:"storageClasses"`
	Statuses       []StorageWorkbenchV2FacetValue `json:"statuses"`
}

type StorageWorkbenchV2VolumePage struct {
	SnapshotAt string                       `json:"snapshotAt"`
	Summary    StorageWorkbenchV2Summary    `json:"summary"`
	DataStatus StorageWorkbenchV2DataStatus `json:"dataStatus"`
	Facets     StorageWorkbenchV2Facets     `json:"facets"`
	Items      []StorageWorkbenchV2Volume   `json:"items"`
	Page       int                          `json:"page"`
	PageSize   int                          `json:"pageSize"`
	Total      int                          `json:"total"`
}

type StorageWorkbenchV2Policy struct {
	UsageBackendOnly     int                         `json:"usageBackendOnly"`
	UsageUnavailable     int                         `json:"usageUnavailable"`
	UsageStale           int                         `json:"usageStale"`
	Ref                  model.ResourceRef           `json:"ref"`
	Name                 string                      `json:"name"`
	IsDefault            bool                        `json:"isDefault"`
	Provisioner          string                      `json:"provisioner"`
	ReclaimPolicy        string                      `json:"reclaimPolicy,omitempty"`
	VolumeBindingMode    string                      `json:"volumeBindingMode,omitempty"`
	AllowExpansion       bool                        `json:"allowExpansion"`
	VolumeCount          int                         `json:"volumeCount"`
	AttentionCount       int                         `json:"attentionCount"`
	RelatedVolumesStatus string                      `json:"relatedVolumesStatus"`
	AttentionStatus      string                      `json:"attentionStatus"`
	UsageCollected       int                         `json:"usageCollected"`
	UsageTotal           int                         `json:"usageTotal"`
	UsageUnsupported     int                         `json:"usageUnsupported"`
	DataGaps             []StorageWorkbenchV2DataGap `json:"dataGaps"`
	Findings             []StorageWorkbenchV2Finding `json:"findings"`
}

type StorageWorkbenchV2PolicyPage struct {
	SnapshotAt string                       `json:"snapshotAt"`
	DataStatus StorageWorkbenchV2DataStatus `json:"dataStatus"`
	Items      []StorageWorkbenchV2Policy   `json:"items"`
	Total      int                          `json:"total"`
}

type StorageWorkbenchV2UsageTarget struct {
	NFS           *StorageNFSDirectoryTarget
	UID           string
	CreatedAt     string
	Namespace     string
	Name          string
	Phase         string
	VolumeMode    string
	CapacityBytes *int64
	Scope         string
	SharedBackend bool
}

// Populated only from a visible PV whose claimRef UID matches the current PVC.
// Never derive a directory path from a PVC name or provisioner naming convention.
type StorageNFSDirectoryTarget struct {
	Server, Path, PVUID, CreatedAt string
}

type StorageWorkbenchV2MetricsStatus struct {
	Prometheus string
	Metrics    string
}

// StorageWorkbenchV2UsageLoader is injected by the HTTP layer so that the
// service can enrich every logical volume before attention filtering/sorting.
type StorageWorkbenchV2UsageLoader func(context.Context, []StorageWorkbenchV2UsageTarget) (map[string]StorageRuntimeUsage, StorageWorkbenchV2MetricsStatus)

type storageWorkbenchV2Resources struct {
	pvcs                   []corev1.PersistentVolumeClaim
	pvs                    []corev1.PersistentVolume
	storageClasses         []storagev1.StorageClass
	pods                   []corev1.Pod
	kubernetesAPI          string
	persistentVolumeClaims bool
	persistentVolumes      bool
	storagePolicies        bool
	podConsumers           bool
}

type storageWorkbenchV2CollectionOptions struct {
	namespace             string
	includePods           bool
	requirePVCs           bool
	requireStorageClasses bool
}

func (s *StorageWorkbenchV2Service) ListVolumes(ctx context.Context, clientset kubernetes.Interface, query StorageWorkbenchV2VolumeQuery, usageLoader StorageWorkbenchV2UsageLoader) (*StorageWorkbenchV2VolumePage, error) {
	query = normalizeStorageWorkbenchV2VolumeQuery(query)
	resources, err := s.collectResources(ctx, clientset, storageWorkbenchV2CollectionOptions{
		namespace: query.Namespace, includePods: true, requirePVCs: true,
	})
	if err != nil {
		return nil, err
	}
	items := s.projectVolumes(resources)
	for i := range items {
		items[i].Ref.ClusterID = query.ClusterID
	}
	metricsStatus := StorageWorkbenchV2MetricsStatus{Prometheus: "not_configured", Metrics: "not_configured"}
	if usageLoader != nil {
		targets := storageWorkbenchV2UsageTargets(items)
		usage, status := usageLoader(ctx, targets)
		metricsStatus = normalizeStorageWorkbenchV2MetricsStatus(status)
		applyStorageWorkbenchV2Usage(items, usage, metricsStatus)
	}
	annotateStorageWorkbenchV2DataGaps(resources, items)

	facets := buildStorageWorkbenchV2Facets(items)
	filtered := filterStorageWorkbenchV2Volumes(items, query)
	sortStorageWorkbenchV2Volumes(filtered)
	// Summary actions retain the search/namespace/policy scope, independently
	// of the selected status, attention or metric-coverage shortcut.
	summaryQuery := query
	summaryQuery.Status, summaryQuery.Usage, summaryQuery.Attention = "", "", nil
	summary := summarizeStorageWorkbenchV2Volumes(filterStorageWorkbenchV2Volumes(items, summaryQuery))
	total := len(filtered)
	query.Page = clampStorageWorkbenchV2Page(query.Page, query.PageSize, total)
	paged := paginateStorageWorkbenchV2Volumes(filtered, query.Page, query.PageSize)

	return &StorageWorkbenchV2VolumePage{
		SnapshotAt: time.Now().UTC().Format(time.RFC3339),
		Summary:    summary,
		DataStatus: storageWorkbenchV2DataStatus(resources, metricsStatus),
		Facets:     facets,
		Items:      paged,
		Page:       query.Page,
		PageSize:   query.PageSize,
		Total:      total,
	}, nil
}

func (s *StorageWorkbenchV2Service) ListPolicies(ctx context.Context, clientset kubernetes.Interface, query StorageWorkbenchV2PolicyQuery, usageLoader StorageWorkbenchV2UsageLoader) (*StorageWorkbenchV2PolicyPage, error) {
	resources, err := s.collectResources(ctx, clientset, storageWorkbenchV2CollectionOptions{
		includePods: true, requireStorageClasses: true,
	})
	if err != nil {
		return nil, err
	}
	volumes := s.projectVolumes(resources)
	metricsStatus := StorageWorkbenchV2MetricsStatus{Prometheus: "not_configured", Metrics: "not_configured"}
	if usageLoader != nil {
		usage, status := usageLoader(ctx, storageWorkbenchV2UsageTargets(volumes))
		metricsStatus = normalizeStorageWorkbenchV2MetricsStatus(status)
		applyStorageWorkbenchV2Usage(volumes, usage, metricsStatus)
	}
	annotateStorageWorkbenchV2DataGaps(resources, volumes)
	items := projectStorageWorkbenchV2Policies(resources, volumes)
	for i := range items {
		items[i].Ref.ClusterID = query.ClusterID
	}
	items = filterStorageWorkbenchV2Policies(items, query)
	return &StorageWorkbenchV2PolicyPage{
		SnapshotAt: time.Now().UTC().Format(time.RFC3339),
		DataStatus: storageWorkbenchV2DataStatus(resources, metricsStatus),
		Items:      items,
		Total:      len(items),
	}, nil
}

func (s *StorageWorkbenchV2Service) collectResources(ctx context.Context, clientset kubernetes.Interface, options storageWorkbenchV2CollectionOptions) (storageWorkbenchV2Resources, error) {
	if clientset == nil {
		return storageWorkbenchV2Resources{}, fmt.Errorf("kubernetes client is required")
	}
	result := storageWorkbenchV2Resources{
		kubernetesAPI:          "ok",
		persistentVolumeClaims: true,
		persistentVolumes:      true,
		storagePolicies:        true,
		podConsumers:           options.includePods,
	}

	var (
		pvcs       *corev1.PersistentVolumeClaimList
		pvs        *corev1.PersistentVolumeList
		classes    *storagev1.StorageClassList
		pods       *corev1.PodList
		pvcErr     error
		pvErr      error
		classErr   error
		podErr     error
		collection sync.WaitGroup
	)
	collection.Add(3)
	go func() {
		defer collection.Done()
		items, truncated, err := storageReadPVCs(ctx, clientset, options.namespace)
		pvcErr = err
		if truncated && err == nil {
			pvcErr = fmt.Errorf("PVC 读取达到上限，请缩小命名空间范围")
		}
		pvcs = &corev1.PersistentVolumeClaimList{Items: items}
	}()
	go func() {
		defer collection.Done()
		items, truncated, err := storageReadPVs(ctx, clientset)
		pvErr = err
		if truncated && err == nil {
			pvErr = fmt.Errorf("PV 读取达到上限")
		}
		pvs = &corev1.PersistentVolumeList{Items: items}
	}()
	go func() {
		defer collection.Done()
		items, truncated, err := storageReadClasses(ctx, clientset)
		classErr = err
		if truncated && err == nil {
			classErr = fmt.Errorf("存储类读取达到上限")
		}
		classes = &storagev1.StorageClassList{Items: items}
	}()
	if options.includePods {
		collection.Add(1)
		go func() {
			defer collection.Done()
			items, truncated, err := storageReadPods(ctx, clientset, options.namespace)
			podErr = err
			if truncated && err == nil {
				podErr = fmt.Errorf("Pod 读取达到上限，请缩小命名空间范围")
			}
			pods = &corev1.PodList{Items: items}
		}()
	}
	collection.Wait()

	if pvcErr != nil {
		if !apierrors.IsForbidden(pvcErr) || options.requirePVCs {
			return result, pvcErr
		}
		result.kubernetesAPI = "partial"
		result.persistentVolumeClaims = false
	}
	if pvcErr == nil && pvcs != nil {
		result.pvcs = pvcs.Items
	}
	if pvErr != nil {
		if !apierrors.IsForbidden(pvErr) {
			return result, pvErr
		}
		result.kubernetesAPI = "partial"
		result.persistentVolumes = false
	} else if pvs != nil {
		result.pvs = pvs.Items
	}
	if classErr != nil {
		if !apierrors.IsForbidden(classErr) || options.requireStorageClasses {
			return result, classErr
		}
		result.kubernetesAPI = "partial"
		result.storagePolicies = false
	} else if classes != nil {
		result.storageClasses = classes.Items
	}
	if options.includePods {
		if podErr != nil {
			if !apierrors.IsForbidden(podErr) {
				return result, podErr
			}
			result.kubernetesAPI = "partial"
			result.podConsumers = false
		} else if pods != nil {
			result.pods = pods.Items
		}
	}
	if options.namespace != "" && result.persistentVolumes {
		result.pvs = storageWorkbenchV2PVsForNamespace(result.pvs, result.pvcs, options.namespace)
	}
	return result, nil
}

func storageWorkbenchV2PVsForNamespace(pvs []corev1.PersistentVolume, pvcs []corev1.PersistentVolumeClaim, namespace string) []corev1.PersistentVolume {
	referenced := make(map[string]struct{}, len(pvcs))
	for i := range pvcs {
		if pvcs[i].Spec.VolumeName != "" {
			referenced[pvcs[i].Spec.VolumeName] = struct{}{}
		}
	}
	result := make([]corev1.PersistentVolume, 0, len(pvs))
	for i := range pvs {
		_, referencedByVisiblePVC := referenced[pvs[i].Name]
		claimedInNamespace := pvs[i].Spec.ClaimRef != nil && pvs[i].Spec.ClaimRef.Namespace == namespace
		if referencedByVisiblePVC || claimedInNamespace {
			result = append(result, pvs[i])
		}
	}
	return result
}

func (s *StorageWorkbenchV2Service) projectVolumes(resources storageWorkbenchV2Resources) []StorageWorkbenchV2Volume {
	pvByName := make(map[string]*corev1.PersistentVolume, len(resources.pvs))
	for i := range resources.pvs {
		pvByName[resources.pvs[i].Name] = &resources.pvs[i]
	}
	scByName := make(map[string]*storagev1.StorageClass, len(resources.storageClasses))
	for i := range resources.storageClasses {
		scByName[resources.storageClasses[i].Name] = &resources.storageClasses[i]
	}
	defaultClass := effectiveDefaultStorageClass(resources.storageClasses)
	podRefs := buildPVCUsageMap(resources.pods)
	podStatus := "denied"
	if resources.podConsumers {
		podStatus = "collected"
	}

	items := make([]StorageWorkbenchV2Volume, 0, len(resources.pvcs)+len(resources.pvs))
	pairedPVs := make(map[string]struct{}, len(resources.pvcs))
	for i := range resources.pvcs {
		pvc := &resources.pvcs[i]
		pv := pvByName[pvc.Spec.VolumeName]
		legacy := s.overview.buildVolumeItem(
			pvc, pv, scByName[storageClassNameFromPVC(pvc)],
			podRefs[pvcKey(pvc.Namespace, pvc.Name)], podStatus, defaultClass,
			permissionError(resources.persistentVolumes), permissionError(resources.storagePolicies),
			normalizeStorageOverviewQuery(StorageOverviewQuery{}),
		)
		item := storageWorkbenchV2ClaimFromLegacy(pvc, pv, legacy, podStatus)
		normalizeStorageWorkbenchV2PendingFindings(&item, pvc, time.Now())
		if pv != nil {
			if storageWorkbenchV2BindingMatches(pvc, pv) {
				pairedPVs[pv.Name] = struct{}{}
				item.RelationStatus = "bound"
			} else {
				item.RelationStatus = storageWorkbenchV2BindingMismatch(pvc, pv)
				item.Findings = upsertStorageWorkbenchV2Finding(item.Findings, StorageWorkbenchV2Finding{
					Code: "binding_inconsistent", Severity: "warning",
					Message: "PVC 与 PV 的 claimRef 不一致", Suggestion: "核对 PVC UID、PV claimRef 与控制器事件",
				})
			}
		} else if pvc.Spec.VolumeName != "" && resources.persistentVolumes {
			item.RelationStatus = "pv_not_found"
			item.Findings = upsertStorageWorkbenchV2Finding(item.Findings, StorageWorkbenchV2Finding{
				Code: "pv_not_found", Severity: "warning", Message: "PVC 指向的 PV 不存在", Suggestion: "检查绑定对象是否被删除",
			})
		}
		items = append(items, item)
	}

	pvcByUID := make(map[string]*corev1.PersistentVolumeClaim, len(resources.pvcs))
	pvcByName := make(map[string]*corev1.PersistentVolumeClaim, len(resources.pvcs))
	for i := range resources.pvcs {
		pvc := &resources.pvcs[i]
		if pvc.UID != "" {
			pvcByUID[string(pvc.UID)] = pvc
		}
		pvcByName[pvcKey(pvc.Namespace, pvc.Name)] = pvc
	}
	for i := range resources.pvs {
		pv := &resources.pvs[i]
		if _, ok := pairedPVs[pv.Name]; ok {
			continue
		}
		legacy := buildPVListItem(pv, pvcByUID)
		item := storageWorkbenchV2OrphanFromLegacy(pv, legacy)
		validateStorageWorkbenchV2ReverseBinding(&item, pv, pvcByUID, pvcByName)
		items = append(items, item)
	}
	return items
}

func permissionError(allowed bool) error {
	if allowed {
		return nil
	}
	return apierrors.NewForbidden(corev1.Resource("storage"), "", fmt.Errorf("permission denied"))
}

func storageWorkbenchV2ClaimFromLegacy(pvc *corev1.PersistentVolumeClaim, pv *corev1.PersistentVolume, legacy StorageVolumeCardItem, consumerStatus string) StorageWorkbenchV2Volume {
	requested := legacy.RequestedBytes
	item := StorageWorkbenchV2Volume{
		NFS:            storageWorkbenchNFSDirectoryTarget(pvc, pv),
		Ref:            model.ResourceRef{Version: "v1", Resource: "persistentvolumeclaims", Kind: "PersistentVolumeClaim", Namespace: pvc.Namespace, Name: pvc.Name, UID: string(pvc.UID), ResourceVersion: pvc.ResourceVersion},
		ID:             storageWorkbenchV2ID("claim", string(pvc.UID), pvc.Namespace+"/"+pvc.Name),
		Kind:           "claim",
		Name:           pvc.Name,
		Namespace:      pvc.Namespace,
		PVCName:        pvc.Name,
		PVName:         pvc.Spec.VolumeName,
		Phase:          string(pvc.Status.Phase),
		RelationStatus: legacy.RelationStatus,
		StorageClass:   legacy.StorageClassName,
		RequestedBytes: &requested,
		CapacityBytes:  legacy.CapacityBytes,
		Usage:          storageWorkbenchV2UsageFromLegacy(legacy),
		ConsumerStatus: consumerStatus,
		ConsumerCount:  legacy.PodRefs.ActivePods,
		ConsumerNames:  storageWorkbenchV2ConsumerNames(legacy.PodRefs.Items),
		Findings:       storageWorkbenchV2Findings(legacy.Findings),
		CreatedAt:      legacy.CreationTimestamp,
	}
	if pv != nil && item.PVName == "" {
		item.PVName = pv.Name
	}
	return item
}

func storageWorkbenchNFSDirectoryTarget(pvc *corev1.PersistentVolumeClaim, pv *corev1.PersistentVolume) *StorageNFSDirectoryTarget {
	if !storageWorkbenchV2BindingMatches(pvc, pv) || pv.Spec.NFS == nil || pv.UID == "" || pvc.UID == "" || pv.Spec.ClaimRef.UID != pvc.UID {
		return nil
	}
	return &StorageNFSDirectoryTarget{Server: pv.Spec.NFS.Server, Path: pv.Spec.NFS.Path, PVUID: string(pv.UID), CreatedAt: pv.CreationTimestamp.UTC().Format(time.RFC3339)}
}

func storageWorkbenchV2OrphanFromLegacy(pv *corev1.PersistentVolume, legacy StoragePVListItem) StorageWorkbenchV2Volume {
	item := StorageWorkbenchV2Volume{
		Ref:            model.ResourceRef{Version: "v1", Resource: "persistentvolumes", Kind: "PersistentVolume", Name: pv.Name, UID: string(pv.UID), ResourceVersion: pv.ResourceVersion},
		ID:             storageWorkbenchV2ID("orphan-pv", string(pv.UID), pv.Name),
		Kind:           "orphan_pv",
		Name:           pv.Name,
		PVName:         pv.Name,
		Phase:          string(pv.Status.Phase),
		RelationStatus: "unclaimed",
		StorageClass:   storageClassNameFromPV(pv),
		CapacityBytes:  legacy.CapacityBytes,
		ConsumerStatus: "not_applicable",
		ConsumerCount:  0,
		Findings:       storageWorkbenchV2Findings(legacy.Findings),
		CreatedAt:      legacy.CreationTimestamp,
	}
	if pv.Spec.ClaimRef != nil {
		item.Namespace = pv.Spec.ClaimRef.Namespace
		item.PVCName = pv.Spec.ClaimRef.Name
		item.RelationStatus = "claim_missing"
	}
	switch pv.Status.Phase {
	case corev1.VolumeReleased:
		item.RelationStatus = "released"
		if !storageWorkbenchV2ReleasedPastGrace(pv, time.Now()) {
			for i := range item.Findings {
				if item.Findings[i].Code == "pv_released" || item.Findings[i].Code == "retain_released" {
					item.Findings[i].Severity = "info"
					item.Findings[i].Message = "PV 已 Released，仍处于 24 小时观察期"
				}
			}
		}
	case corev1.VolumeFailed:
		item.RelationStatus = "failed"
	case corev1.VolumeAvailable:
		item.RelationStatus = "available"
	}
	if !hasStorageWorkbenchV2Attention(item) {
		item.Findings = upsertStorageWorkbenchV2Finding(item.Findings, StorageWorkbenchV2Finding{
			Code: "orphan_pv", Severity: "info", Message: "PV 未与当前可见 PVC 建立有效 UID 绑定", Suggestion: "确认该 PV 是待分配、保留还是等待回收",
		})
	}
	return item
}

func storageWorkbenchV2BindingMatches(pvc *corev1.PersistentVolumeClaim, pv *corev1.PersistentVolume) bool {
	if pvc == nil || pv == nil || pvc.Spec.VolumeName == "" || pvc.Spec.VolumeName != pv.Name || pv.Spec.ClaimRef == nil {
		return false
	}
	ref := pv.Spec.ClaimRef
	if ref.Namespace != pvc.Namespace || ref.Name != pvc.Name {
		return false
	}
	if ref.UID != "" && pvc.UID != "" {
		return ref.UID == pvc.UID
	}
	return true
}

func storageWorkbenchV2BindingMismatch(pvc *corev1.PersistentVolumeClaim, pv *corev1.PersistentVolume) string {
	if pv.Spec.ClaimRef == nil {
		return "claim_ref_missing"
	}
	if pv.Spec.ClaimRef.UID != "" && pvc.UID != "" && pv.Spec.ClaimRef.UID != pvc.UID {
		return "claim_uid_mismatch"
	}
	return "claim_ref_mismatch"
}

func normalizeStorageWorkbenchV2PendingFindings(item *StorageWorkbenchV2Volume, pvc *corev1.PersistentVolumeClaim, now time.Time) {
	if item == nil || pvc == nil || pvc.Status.Phase != corev1.ClaimPending || pvc.CreationTimestamp.Time.IsZero() {
		return
	}
	if now.Sub(pvc.CreationTimestamp.Time) >= storageWorkbenchV2GracePeriod {
		return
	}
	for i := range item.Findings {
		if item.Findings[i].Code != "pvc_pending_with_consumer" {
			continue
		}
		item.Findings[i].Severity = "info"
		item.Findings[i].Message = "PVC 已有消费者，仍处于短暂的 WaitForFirstConsumer 绑定期"
	}
}

func validateStorageWorkbenchV2ReverseBinding(item *StorageWorkbenchV2Volume, pv *corev1.PersistentVolume, pvcByUID, pvcByName map[string]*corev1.PersistentVolumeClaim) {
	if item == nil || pv == nil || pv.Spec.ClaimRef == nil {
		return
	}
	ref := pv.Spec.ClaimRef
	var referenced *corev1.PersistentVolumeClaim
	if ref.UID != "" {
		referenced = pvcByUID[string(ref.UID)]
	}
	if referenced == nil && ref.UID == "" {
		referenced = pvcByName[pvcKey(ref.Namespace, ref.Name)]
	}
	if referenced != nil {
		if referenced.Namespace != ref.Namespace || referenced.Name != ref.Name || referenced.Spec.VolumeName != pv.Name {
			item.RelationStatus = "binding_inconsistent"
			item.Findings = upsertStorageWorkbenchV2Finding(item.Findings, StorageWorkbenchV2Finding{
				Code:       "binding_inconsistent",
				Severity:   "warning",
				Message:    "PV claimRef 与 PVC 的反向绑定不一致",
				Suggestion: "同时核对 PVC spec.volumeName 与 PV claimRef 的 UID、Namespace 和名称",
			})
		}
		return
	}
	if named := pvcByName[pvcKey(ref.Namespace, ref.Name)]; named != nil && ref.UID != "" && named.UID != "" && named.UID != ref.UID {
		item.RelationStatus = "claim_uid_mismatch"
		item.Findings = upsertStorageWorkbenchV2Finding(item.Findings, StorageWorkbenchV2Finding{
			Code:       "claim_uid_mismatch",
			Severity:   "warning",
			Message:    "PV claimRef UID 与当前可见 PVC 不一致",
			Suggestion: "核对是否为已删除后重建的同名 PVC",
		})
	}
}

func storageWorkbenchV2ReleasedPastGrace(pv *corev1.PersistentVolume, now time.Time) bool {
	if pv == nil || pv.Status.Phase != corev1.VolumeReleased {
		return false
	}
	transitionedAt := pv.CreationTimestamp.Time
	if pv.Status.LastPhaseTransitionTime != nil && !pv.Status.LastPhaseTransitionTime.Time.IsZero() {
		transitionedAt = pv.Status.LastPhaseTransitionTime.Time
	}
	if transitionedAt.IsZero() {
		return true
	}
	return now.Sub(transitionedAt) >= storageWorkbenchV2GracePeriod
}

func storageWorkbenchV2ID(kind, uid, fallback string) string {
	if uid != "" {
		return kind + ":" + uid
	}
	return kind + ":" + fallback
}

func storageWorkbenchV2ConsumerNames(refs []StoragePodRef) []string {
	seen := map[string]struct{}{}
	for _, ref := range refs {
		if ref.Terminating || ref.Phase == string(corev1.PodSucceeded) || ref.Phase == string(corev1.PodFailed) {
			continue
		}
		name := ref.Name
		if ref.Workload != "" {
			name = ref.Workload + " (Pod/" + ref.Name + ")"
		}
		if ref.Namespace != "" {
			name = ref.Namespace + "/" + name
		}
		if name != "" {
			seen[name] = struct{}{}
		}
	}
	result := make([]string, 0, len(seen))
	for value := range seen {
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}

func storageWorkbenchV2Findings(source []StorageFinding) []StorageWorkbenchV2Finding {
	result := make([]StorageWorkbenchV2Finding, 0, len(source))
	for _, finding := range source {
		severity := finding.Severity
		if finding.Code == "host_path_volume" {
			severity = "info"
		}
		result = append(result, StorageWorkbenchV2Finding{
			Code: finding.Code, Severity: severity, Message: finding.Message, Suggestion: finding.Suggestion,
		})
	}
	return result
}

func storageWorkbenchV2UsageFromRuntime(usage StorageRuntimeUsage) *StorageWorkbenchV2Usage {
	result := &StorageWorkbenchV2Usage{
		Measurement: usage.Measurement, CapacityBasis: usage.CapacityBasis,
		Status: usage.Status, UsedBytes: usage.UsedBytes, CapacityBytes: usage.CapacityBytes,
		AvailableBytes: usage.AvailableBytes, UsagePercent: usage.UsagePercent,
		Reason: usage.Reason, Source: usage.Source, Scope: usage.Scope,
		SharedBackend: usage.SharedBackend, CollectedAt: usage.CollectedAt,
	}
	if usage.Backend != nil {
		result.Backend = storageWorkbenchV2UsageFromRuntime(*usage.Backend)
	}
	return result
}

func storageWorkbenchV2UsageFromLegacy(legacy StorageVolumeCardItem) *StorageWorkbenchV2Usage {
	usage := storageWorkbenchV2UsageFromRuntime(legacy.Usage)
	if storageWorkbenchV2LegacyBackendIsShared(legacy) {
		usage.Scope = "backend"
		usage.SharedBackend = true
	}
	return usage
}

func storageWorkbenchV2LegacyBackendIsShared(legacy StorageVolumeCardItem) bool {
	for _, mode := range legacy.AccessModes {
		if mode == string(corev1.ReadWriteMany) || mode == string(corev1.ReadOnlyMany) {
			return true
		}
	}
	backend := strings.ToLower(strings.Join([]string{legacy.BackendType, legacy.BackendSummary}, " "))
	for _, marker := range []string{
		"nfs", "smb", "cifs", "cephfs", "gluster", "lustre",
		"file.csi.azure.com", "efs.csi.aws.com", "filestore.csi.storage.gke.io",
		"nas.csi.alibabacloud.com", "cfs.csi", "sfs.csi",
	} {
		if strings.Contains(backend, marker) {
			return true
		}
	}
	return false
}

func storageWorkbenchV2UsageTargets(items []StorageWorkbenchV2Volume) []StorageWorkbenchV2UsageTarget {
	result := make([]StorageWorkbenchV2UsageTarget, 0, len(items))
	for _, item := range items {
		if item.Kind != "claim" || item.Phase != string(corev1.ClaimBound) || (item.Usage != nil && item.Usage.Status == "not_supported") {
			continue
		}
		target := StorageWorkbenchV2UsageTarget{
			NFS: item.NFS,
			UID: item.Ref.UID, CreatedAt: item.CreatedAt, Namespace: item.Namespace, Name: item.PVCName, Phase: item.Phase, CapacityBytes: item.CapacityBytes,
		}
		if item.Usage != nil {
			target.Scope = item.Usage.Scope
			target.SharedBackend = item.Usage.SharedBackend
		}
		result = append(result, target)
	}
	return result
}

func applyStorageWorkbenchV2Usage(items []StorageWorkbenchV2Volume, usage map[string]StorageRuntimeUsage, metricsStatus StorageWorkbenchV2MetricsStatus) {
	for i := range items {
		item := &items[i]
		if item.Kind != "claim" || item.Phase != string(corev1.ClaimBound) || (item.Usage != nil && item.Usage.Status == "not_supported") {
			continue
		}
		value, ok := usage[pvcKey(item.Namespace, item.PVCName)]
		if ok {
			if item.Usage != nil && value.Measurement != "directory_allocated_bytes" {
				value.Scope = firstNonEmptyStorageWorkbenchV2(value.Scope, item.Usage.Scope)
				value.SharedBackend = value.SharedBackend || item.Usage.SharedBackend
			}
			item.Usage = storageWorkbenchV2UsageFromRuntime(value)
			if value.CapacityBasis != "request" && value.Status != "stale" && value.UsagePercent != nil && *value.UsagePercent >= storageWorkbenchV2WarningPercent {
				if value.Scope == "pvc" && !value.SharedBackend {
					severity := "warning"
					if *value.UsagePercent >= storageWorkbenchV2CriticalPercent {
						severity = "error"
					}
					item.Findings = upsertStorageWorkbenchV2Finding(item.Findings, StorageWorkbenchV2Finding{
						Code: "usage_high", Severity: severity,
						Message:    fmt.Sprintf("PVC 运行时用量 %.2f%%，已超过平台阈值", *value.UsagePercent),
						Suggestion: "结合业务增长确认扩容或数据清理计划",
					})
				} else {
					item.Findings = upsertStorageWorkbenchV2Finding(item.Findings, StorageWorkbenchV2Finding{
						Code:       "shared_backend_usage",
						Severity:   "info",
						Message:    fmt.Sprintf("共享或未知范围的后端用量为 %.2f%%，不作为单个 PVC 告警", *value.UsagePercent),
						Suggestion: "请在存储后端维度确认容量水位",
					})
				}
			}
			continue
		}
		usageStatus := &StorageWorkbenchV2Usage{Status: "not_collected", CapacityBytes: item.CapacityBytes}
		if item.Usage != nil {
			usageStatus.Scope = item.Usage.Scope
			usageStatus.SharedBackend = item.Usage.SharedBackend
		}
		switch {
		case metricsStatus.Prometheus == "not_configured":
			usageStatus.Reason = "prometheus_not_configured"
		case metricsStatus.Prometheus == "error" || metricsStatus.Metrics == "error":
			usageStatus.Status = "error"
			usageStatus.Reason = "usage_metrics_error"
			usageStatus.Source = "prometheus:kubelet_volume_stats"
		case metricsStatus.Prometheus == "ok":
			usageStatus.Reason = "usage_metrics_missing"
			usageStatus.Source = "prometheus:kubelet_volume_stats"
			item.Findings = upsertStorageWorkbenchV2Finding(item.Findings, StorageWorkbenchV2Finding{
				Code: "usage_metrics_missing", Severity: "info", Message: "当前 PVC 未找到 kubelet volume stats 指标", Suggestion: "确认 kubelet 指标是否已被 Prometheus 采集",
			})
		}
		item.Usage = usageStatus
	}
}

func upsertStorageWorkbenchV2Finding(items []StorageWorkbenchV2Finding, next StorageWorkbenchV2Finding) []StorageWorkbenchV2Finding {
	for i := range items {
		if items[i].Code == next.Code {
			items[i] = next
			return items
		}
	}
	return append(items, next)
}

func normalizeStorageWorkbenchV2VolumeQuery(query StorageWorkbenchV2VolumeQuery) StorageWorkbenchV2VolumeQuery {
	query.Q = strings.ToLower(strings.TrimSpace(query.Q))
	query.Namespace = strings.TrimSpace(query.Namespace)
	if query.Namespace == "*" {
		query.Namespace = ""
	}
	query.Status = strings.TrimSpace(query.Status)
	query.StorageClass = strings.TrimSpace(query.StorageClass)
	if query.Page <= 0 {
		query.Page = 1
	}
	if query.PageSize <= 0 {
		query.PageSize = storageWorkbenchV2DefaultPageSize
	}
	if query.PageSize > storageWorkbenchV2MaxPageSize {
		query.PageSize = storageWorkbenchV2MaxPageSize
	}
	return query
}

func filterStorageWorkbenchV2Volumes(items []StorageWorkbenchV2Volume, query StorageWorkbenchV2VolumeQuery) []StorageWorkbenchV2Volume {
	result := make([]StorageWorkbenchV2Volume, 0, len(items))
	for _, item := range items {
		if query.Namespace != "" && item.Namespace != query.Namespace {
			continue
		}
		if query.Status != "" && !strings.EqualFold(item.Phase, query.Status) && !strings.EqualFold(item.RelationStatus, query.Status) {
			continue
		}
		if query.StorageClass != "" && item.StorageClass != query.StorageClass {
			continue
		}
		if query.Usage == "missing" && !storageWorkbenchV2UsageMissing(item) {
			continue
		}
		if query.Attention != nil && hasStorageWorkbenchV2Attention(item) != *query.Attention {
			continue
		}
		if query.Q != "" && !storageWorkbenchV2VolumeMatches(item, query.Q) {
			continue
		}
		result = append(result, item)
	}
	return result
}

func storageWorkbenchV2VolumeMatches(item StorageWorkbenchV2Volume, q string) bool {
	values := []string{item.Name, item.Namespace, item.PVCName, item.PVName, item.StorageClass, item.Phase, item.RelationStatus}
	values = append(values, item.ConsumerNames...)
	for _, value := range values {
		if strings.Contains(strings.ToLower(value), q) {
			return true
		}
	}
	return false
}

func hasStorageWorkbenchV2Attention(item StorageWorkbenchV2Volume) bool {
	for _, finding := range item.Findings {
		if finding.Severity == "error" || finding.Severity == "warning" {
			return true
		}
	}
	return false
}

func sortStorageWorkbenchV2Volumes(items []StorageWorkbenchV2Volume) {
	sort.SliceStable(items, func(i, j int) bool {
		leftAttention := hasStorageWorkbenchV2Attention(items[i])
		rightAttention := hasStorageWorkbenchV2Attention(items[j])
		if leftAttention != rightAttention {
			return leftAttention
		}
		leftRank := storageWorkbenchV2SeverityRank(items[i].Findings)
		rightRank := storageWorkbenchV2SeverityRank(items[j].Findings)
		if leftRank != rightRank {
			return leftRank < rightRank
		}
		if items[i].Namespace != items[j].Namespace {
			return items[i].Namespace < items[j].Namespace
		}
		return items[i].Name < items[j].Name
	})
}

func storageWorkbenchV2SeverityRank(findings []StorageWorkbenchV2Finding) int {
	rank := 3
	for _, finding := range findings {
		switch finding.Severity {
		case "error":
			return 0
		case "warning":
			if rank > 1 {
				rank = 1
			}
		case "info":
			if rank > 2 {
				rank = 2
			}
		}
	}
	return rank
}

func paginateStorageWorkbenchV2Volumes(items []StorageWorkbenchV2Volume, page, pageSize int) []StorageWorkbenchV2Volume {
	if len(items) == 0 || page <= 0 || pageSize <= 0 {
		return []StorageWorkbenchV2Volume{}
	}
	// Compare before multiplying so an attacker-controlled page cannot overflow int.
	if page-1 > len(items)/pageSize {
		return []StorageWorkbenchV2Volume{}
	}
	start := (page - 1) * pageSize
	if start < 0 || start >= len(items) {
		return []StorageWorkbenchV2Volume{}
	}
	end := len(items)
	if pageSize < len(items)-start {
		end = start + pageSize
	}
	return items[start:end]
}

func clampStorageWorkbenchV2Page(page, pageSize, total int) int {
	if page <= 0 || pageSize <= 0 || total <= 0 {
		return 1
	}
	lastPage := (total-1)/pageSize + 1
	if page > lastPage {
		return lastPage
	}
	return page
}

func summarizeStorageWorkbenchV2Volumes(items []StorageWorkbenchV2Volume) StorageWorkbenchV2Summary {
	summary := StorageWorkbenchV2Summary{Total: len(items)}
	for _, item := range items {
		if hasStorageWorkbenchV2Attention(item) {
			summary.Attention++
		}
		switch item.Phase {
		case string(corev1.ClaimPending):
			summary.Pending++
		case string(corev1.ClaimLost):
			summary.Lost++
		case string(corev1.VolumeReleased):
			summary.Released++
		case string(corev1.VolumeFailed):
			summary.Failed++
		}
		if storageWorkbenchV2UsageEligible(item) {
			summary.UsageTotal++
			if !storageWorkbenchV2UsageMissing(item) {
				summary.UsageCollected++
			} else if storageWorkbenchV2UsageStale(item) {
				summary.UsageStale++
			} else if storageWorkbenchV2BackendOnly(item) {
				summary.UsageBackendOnly++
			} else {
				summary.UsageUnavailable++
			}
		}
	}
	return summary
}

func buildStorageWorkbenchV2Facets(items []StorageWorkbenchV2Volume) StorageWorkbenchV2Facets {
	namespaces := map[string]int{}
	classes := map[string]int{}
	statuses := map[string]int{}
	for _, item := range items {
		if item.Namespace != "" {
			namespaces[item.Namespace]++
		}
		if item.StorageClass != "" {
			classes[item.StorageClass]++
		}
		if item.Phase != "" {
			statuses[item.Phase]++
		}
	}
	return StorageWorkbenchV2Facets{
		Namespaces:     storageWorkbenchV2FacetValues(namespaces),
		StorageClasses: storageWorkbenchV2FacetValues(classes),
		Statuses:       storageWorkbenchV2FacetValues(statuses),
	}
}

func storageWorkbenchV2FacetValues(counts map[string]int) []StorageWorkbenchV2FacetValue {
	result := make([]StorageWorkbenchV2FacetValue, 0, len(counts))
	for value, count := range counts {
		result = append(result, StorageWorkbenchV2FacetValue{Value: value, Count: count})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Value < result[j].Value })
	return result
}

func projectStorageWorkbenchV2Policies(resources storageWorkbenchV2Resources, volumes []StorageWorkbenchV2Volume) []StorageWorkbenchV2Policy {
	counts := map[string]int{}
	attention := map[string]int{}
	attentionComplete := map[string]bool{}
	coverage := map[string]StorageWorkbenchV2Summary{}
	unsupported := map[string]int{}
	gaps := map[string][]StorageWorkbenchV2DataGap{}
	for i := range resources.storageClasses {
		attentionComplete[resources.storageClasses[i].Name] = resources.podConsumers
		gaps[resources.storageClasses[i].Name] = storageWorkbenchV2ResourceGaps(resources)
	}
	for _, volume := range volumes {
		counts[volume.StorageClass]++
		if storageWorkbenchV2UsageEligible(volume) {
			entry := coverage[volume.StorageClass]
			entry.UsageTotal++
			if !storageWorkbenchV2UsageMissing(volume) {
				entry.UsageCollected++
			} else if storageWorkbenchV2UsageStale(volume) {
				entry.UsageStale++
			} else if storageWorkbenchV2BackendOnly(volume) {
				entry.UsageBackendOnly++
			} else {
				entry.UsageUnavailable++
			}
			coverage[volume.StorageClass] = entry
		}
		if volume.Kind == "claim" && volume.Usage != nil && volume.Usage.Status == "not_supported" {
			unsupported[volume.StorageClass]++
		}
		for _, gap := range volume.DataGaps {
			if gap.Count > 0 {
				gaps[volume.StorageClass] = mergeStorageWorkbenchV2Gap(gaps[volume.StorageClass], gap)
			}
		}
		if hasStorageWorkbenchV2Attention(volume) {
			attention[volume.StorageClass]++
		}
		if storageWorkbenchV2UsageMissing(volume) {
			attentionComplete[volume.StorageClass] = false
		}
	}
	defaultCount := 0
	for i := range resources.storageClasses {
		if storageClassIsDefault(&resources.storageClasses[i]) {
			defaultCount++
		}
	}
	relatedVolumesStatus := "complete"
	if !resources.persistentVolumeClaims || !resources.persistentVolumes {
		relatedVolumesStatus = "partial"
		for name := range attentionComplete {
			attentionComplete[name] = false
		}
	}
	items := make([]StorageWorkbenchV2Policy, 0, len(resources.storageClasses))
	for i := range resources.storageClasses {
		sc := &resources.storageClasses[i]
		findings := []StorageWorkbenchV2Finding{}
		attentionStatus := "complete"
		if !attentionComplete[sc.Name] {
			attentionStatus = "partial"
		}
		if defaultCount > 1 && storageClassIsDefault(sc) {
			findings = append(findings, StorageWorkbenchV2Finding{Code: "multiple_default_storage_classes", Severity: "info", Message: "集群存在多个默认 StorageClass", Suggestion: "如需唯一默认行为，请保留一个明确的默认 StorageClass"})
		}
		items = append(items, StorageWorkbenchV2Policy{
			Ref:  model.ResourceRef{APIGroup: "storage.k8s.io", Version: "v1", Resource: "storageclasses", Kind: "StorageClass", Name: sc.Name, UID: string(sc.UID), ResourceVersion: sc.ResourceVersion},
			Name: sc.Name, IsDefault: storageClassIsDefault(sc), Provisioner: sc.Provisioner,
			ReclaimPolicy: storageClassReclaimPolicy(sc), VolumeBindingMode: storageClassBindingMode(sc),
			AllowExpansion: storageClassAllowExpansion(sc), VolumeCount: counts[sc.Name], AttentionCount: attention[sc.Name],
			RelatedVolumesStatus: relatedVolumesStatus, AttentionStatus: attentionStatus, Findings: findings,
			UsageCollected: coverage[sc.Name].UsageCollected, UsageTotal: coverage[sc.Name].UsageTotal,
			UsageBackendOnly: coverage[sc.Name].UsageBackendOnly, UsageUnavailable: coverage[sc.Name].UsageUnavailable, UsageStale: coverage[sc.Name].UsageStale,
			UsageUnsupported: unsupported[sc.Name], DataGaps: gaps[sc.Name],
		})
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].IsDefault != items[j].IsDefault {
			return items[i].IsDefault
		}
		return items[i].Name < items[j].Name
	})
	return items
}

func filterStorageWorkbenchV2Policies(items []StorageWorkbenchV2Policy, query StorageWorkbenchV2PolicyQuery) []StorageWorkbenchV2Policy {
	q := strings.ToLower(strings.TrimSpace(query.Q))
	result := make([]StorageWorkbenchV2Policy, 0, len(items))
	for _, item := range items {
		isAttention := item.AttentionCount > 0 || storageWorkbenchV2SeverityRank(item.Findings) < 2
		if query.Attention != nil && isAttention != *query.Attention {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(strings.Join([]string{item.Name, item.Provisioner, item.ReclaimPolicy, item.VolumeBindingMode}, " ")), q) {
			continue
		}
		result = append(result, item)
	}
	return result
}

func firstNonEmptyStorageWorkbenchV2(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func normalizeStorageWorkbenchV2MetricsStatus(status StorageWorkbenchV2MetricsStatus) StorageWorkbenchV2MetricsStatus {
	status.Prometheus = firstNonEmptyStorageWorkbenchV2(status.Prometheus, "unknown")
	status.Metrics = firstNonEmptyStorageWorkbenchV2(status.Metrics, "not_collected")
	if status.Prometheus == "not_configured" {
		status.Metrics = "not_configured"
	} else if status.Prometheus == "error" {
		status.Metrics = "error"
	}
	return status
}

func storageWorkbenchV2DataStatus(resources storageWorkbenchV2Resources, metrics StorageWorkbenchV2MetricsStatus) StorageWorkbenchV2DataStatus {
	consumers := "collected"
	if !resources.podConsumers {
		consumers = "denied"
	}
	return StorageWorkbenchV2DataStatus{
		KubernetesAPI: resources.kubernetesAPI,
		Prometheus:    metrics.Prometheus,
		Metrics:       metrics.Metrics,
		Consumers:     consumers,
	}
}
