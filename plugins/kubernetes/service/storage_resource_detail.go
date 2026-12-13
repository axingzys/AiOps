package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"k8s.io/apimachinery/pkg/api/resource"
	"strconv"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/yaml"
)

var ErrStorageResourceReplaced = errors.New("原存储资源已不存在或已重建")

type StorageSourceCoverage struct {
	Source     string `json:"source"`
	State      string `json:"state"`
	ObservedAt string `json:"observedAt"`
	Truncated  bool   `json:"truncated"`
	Scanned    int    `json:"scanned,omitempty"`
	ReasonCode string `json:"reasonCode,omitempty"`
}
type StorageResourceRelation struct {
	Ref        model.ResourceRef `json:"ref"`
	Relation   string            `json:"relation"`
	VerifiedAt string            `json:"verifiedAt"`
}
type StorageResourceConsumer struct {
	Pod           model.ResourceRef  `json:"pod"`
	Workload      *model.ResourceRef `json:"workload,omitempty"`
	Node          *model.ResourceRef `json:"node,omitempty"`
	Container     string             `json:"container"`
	ContainerType string             `json:"containerType"`
	VolumeName    string             `json:"volumeName"`
	MountPath     string             `json:"mountPath,omitempty"`
	DevicePath    string             `json:"devicePath,omitempty"`
	ReadOnly      bool               `json:"readOnly"`
}
type StorageResourceDetail struct {
	VolumeUsage *StorageV3Volume            `json:"volumeUsage,omitempty"`
	Ref         model.ResourceRef           `json:"ref"`
	ObservedAt  string                      `json:"observedAt"`
	Overview    interface{}                 `json:"overview"`
	Relations   []StorageResourceRelation   `json:"relations"`
	Consumers   []StorageResourceConsumer   `json:"consumers"`
	Findings    []StorageFinding            `json:"findings"`
	DataGaps    []StorageWorkbenchV2DataGap `json:"dataGaps"`
	Sources     []StorageSourceCoverage     `json:"sources"`
	YAML        string                      `json:"yaml,omitempty"`
}

func StorageKindResource(kind string) (schema.GroupVersionResource, bool, bool) {
	switch kind {
	case "VolumeSnapshot":
		return schema.GroupVersionResource{Group: "snapshot.storage.k8s.io", Version: "v1", Resource: "volumesnapshots"}, true, true
	case "VolumeSnapshotClass":
		return schema.GroupVersionResource{Group: "snapshot.storage.k8s.io", Version: "v1", Resource: "volumesnapshotclasses"}, false, true
	case "VolumeSnapshotContent":
		return schema.GroupVersionResource{Group: "snapshot.storage.k8s.io", Version: "v1", Resource: "volumesnapshotcontents"}, false, true
	case "PersistentVolumeClaim":
		return schema.GroupVersionResource{Version: "v1", Resource: "persistentvolumeclaims"}, true, true
	case "PersistentVolume":
		return schema.GroupVersionResource{Version: "v1", Resource: "persistentvolumes"}, false, true
	case "CSIDriver":
		return schema.GroupVersionResource{Group: "storage.k8s.io", Version: "v1", Resource: "csidrivers"}, false, true
	case "CSINode":
		return schema.GroupVersionResource{Group: "storage.k8s.io", Version: "v1", Resource: "csinodes"}, false, true
	case "VolumeAttachment":
		return schema.GroupVersionResource{Group: "storage.k8s.io", Version: "v1", Resource: "volumeattachments"}, false, true
	case "CSIStorageCapacity":
		return schema.GroupVersionResource{Group: "storage.k8s.io", Version: "v1", Resource: "csistoragecapacities"}, true, true
	case "StorageClass":
		return schema.GroupVersionResource{Group: "storage.k8s.io", Version: "v1", Resource: "storageclasses"}, false, true
	}
	return schema.GroupVersionResource{}, false, false
}
func ValidateStorageResourceRef(ref model.ResourceRef) error {
	gvr, ns, ok := StorageKindResource(ref.Kind)
	if !ok || ref.ClusterID == 0 || ref.APIGroup != gvr.Group || ref.Version != gvr.Version || ref.Resource != gvr.Resource || ref.UID == "" || len(ref.UID) > 128 || strings.ContainsAny(ref.UID, "\x00\r\n/") || len(validation.IsDNS1123Subdomain(ref.Name)) > 0 || (ns && (ref.Namespace == "" || len(validation.IsDNS1123Label(ref.Namespace)) > 0)) || (!ns && ref.Namespace != "") {
		return fmt.Errorf("无效的存储资源身份")
	}
	return nil
}
func StorageResourceRef(cluster uint, kind string, o metav1.Object) model.ResourceRef {
	gvr, _, _ := StorageKindResource(kind)
	return model.ResourceRef{ClusterID: cluster, APIGroup: gvr.Group, Version: gvr.Version, Resource: gvr.Resource, Kind: kind, Namespace: o.GetNamespace(), Name: o.GetName(), UID: string(o.GetUID()), ResourceVersion: o.GetResourceVersion()}
}
func storageSourceState(err error, cut bool, n int) string {
	if apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) || errors.Is(err, ErrClusterAccessDenied) {
		return "forbidden"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	if apierrors.IsNotFound(err) {
		return "empty"
	}
	if err != nil {
		return "error"
	}
	if cut {
		return "partial"
	}
	if n == 0 {
		return "empty"
	}
	return "ready"
}
func (d *StorageResourceDetail) addSource(source string, err error, cut bool, n int) {
	state := storageSourceState(err, cut, n)
	d.Sources = append(d.Sources, StorageSourceCoverage{Source: source, State: state, ObservedAt: time.Now().UTC().Format(time.RFC3339), Truncated: cut, Scanned: n})
	if err != nil || cut {
		d.DataGaps = append(d.DataGaps, StorageWorkbenchV2DataGap{Code: source + "_" + state, Message: source + " 来源" + map[string]string{"forbidden": "权限不可见", "timeout": "查询超时", "error": "暂不可用", "partial": "读取达到上限", "empty": "目标未找到"}[state], Suggestion: "核对当前权限、资源身份或查询范围"})
	}
}
func (d *StorageResourceDetail) addRelation(ref model.ResourceRef, relation string) {
	for _, r := range d.Relations {
		if r.Ref.Key() == ref.Key() && r.Relation == relation {
			return
		}
	}
	if len(d.Relations) >= 100 {
		for _, source := range d.Sources {
			if source.Source == "relations" {
				return
			}
		}
		d.addSource("relations", nil, true, len(d.Relations))
		return
	}
	d.Relations = append(d.Relations, StorageResourceRelation{Ref: ref, Relation: relation, VerifiedAt: d.ObservedAt})
}

// Snapshot detail independently verifies the primary UID before collecting any
// related evidence. Optional sources can fail without hiding the primary object.
func ReadStorageResourceDetail(ctx context.Context, k kubernetes.Interface, ref model.ResourceRef, usageLoaders ...StorageWorkbenchV2UsageLoader) (*StorageResourceDetail, error) {
	if err := ValidateStorageResourceRef(ref); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, storageReadTimeout)
	defer cancel()
	d := &StorageResourceDetail{Ref: ref, ObservedAt: time.Now().UTC().Format(time.RFC3339), Relations: []StorageResourceRelation{}, Consumers: []StorageResourceConsumer{}, Findings: []StorageFinding{}, DataGaps: []StorageWorkbenchV2DataGap{}, Sources: []StorageSourceCoverage{}}
	var primary interface{}
	switch ref.Kind {
	case "PersistentVolumeClaim":
		pvc, err := k.CoreV1().PersistentVolumeClaims(ref.Namespace).Get(ctx, ref.Name, metav1.GetOptions{})
		if err != nil {
			return nil, err
		}
		if string(pvc.UID) != ref.UID {
			return nil, ErrStorageResourceReplaced
		}
		d.Ref = StorageResourceRef(ref.ClusterID, ref.Kind, pvc)
		pvc.TypeMeta = metav1.TypeMeta{APIVersion: "v1", Kind: "PersistentVolumeClaim"}
		primary = pvc
		var pv *corev1.PersistentVolume
		var pvErr, errorClass error
		if pvc.Spec.VolumeName != "" {
			pv, pvErr = k.CoreV1().PersistentVolumes().Get(ctx, pvc.Spec.VolumeName, metav1.GetOptions{})
			d.addSource("pv", pvErr, false, boolCount(pvErr == nil))
			if pvErr == nil && storageWorkbenchV2BindingMatches(pvc, pv) {
				d.addRelation(StorageResourceRef(ref.ClusterID, "PersistentVolume", pv), "bound-to")
				d.collectVolumeCSI(ctx, k, pv)
			} else if pvErr == nil {
				d.Findings = append(d.Findings, StorageFinding{Code: "binding_inconsistent", Severity: "warning", Message: "PVC 与 PV 的绑定身份不一致", Suggestion: "核对当前 claimRef UID 和控制器事件"})
			}
		}
		var scName string
		if pvc.Spec.StorageClassName != nil {
			scName = *pvc.Spec.StorageClassName
		}
		var scDetail interface{}
		if scName != "" {
			sc, e := k.StorageV1().StorageClasses().Get(ctx, scName, metav1.GetOptions{})
			errorClass = e
			d.addSource("storageclass", e, false, boolCount(e == nil))
			if e == nil {
				d.addRelation(StorageResourceRef(ref.ClusterID, "StorageClass", sc), "provisioned-by")
				scDetail = buildStorageClassDetail(sc)
			}
		}
		pods, cut, podErr := storageReadPods(ctx, k, ref.Namespace)
		d.addSource("pods", podErr, cut, len(pods))
		legacy := NewStorageOverviewService().buildVolumeItem(pvc, pv, nil, buildPVCUsageMap(pods)[pvcKey(ref.Namespace, ref.Name)], map[bool]string{true: "collected", false: "unknown"}[podErr == nil && !cut], "", pvErr, errorClass, normalizeStorageOverviewQuery(StorageOverviewQuery{}))
		volumes := []StorageWorkbenchV2Volume{storageWorkbenchV2ClaimFromLegacy(pvc, pv, legacy, legacy.PodRefs.Status)}
		volumes[0].Ref.ClusterID = ref.ClusterID
		if len(usageLoaders) > 0 && usageLoaders[0] != nil {
			usage, metrics := usageLoaders[0](ctx, storageWorkbenchV2UsageTargets(volumes))
			applyStorageWorkbenchV2Usage(volumes, usage, metrics)
		}
		volumeUsage := storageV3Volume(volumes[0])
		d.VolumeUsage = &volumeUsage
		d.Overview = map[string]interface{}{"phase": pvc.Status.Phase, "requestedBytes": fmt.Sprint(pvcRequestedBytes(pvc)), "capacityBytes": quantityString(pvc.Status.Capacity[corev1.ResourceStorage]), "accessModes": pvc.Spec.AccessModes, "volumeMode": pvcVolumeMode(pvc), "storageClass": scName, "createdAt": formatRFC3339(pvc.CreationTimestamp.Time), "conditions": pvc.Status.Conditions, "storageClassDetails": scDetail, "bindingState": legacy.RelationStatus}
		d.Findings = append(d.Findings, legacy.Findings...)
		if podErr == nil {
			d.collectConsumers(ctx, k, pods, ref)
			if pv != nil && storageWorkbenchV2BindingMatches(pvc, pv) && pv.Spec.CSI != nil {
				seen := map[string]bool{}
				for _, consumer := range d.Consumers {
					if consumer.Node != nil && !seen[consumer.Node.Name] {
						seen[consumer.Node.Name] = true
						d.collectCSINode(ctx, k, consumer.Node.Name, pv.Spec.CSI.Driver)
					}
				}
			}
		}
	case "PersistentVolume":
		pv, e := k.CoreV1().PersistentVolumes().Get(ctx, ref.Name, metav1.GetOptions{})
		if e != nil {
			return nil, e
		}
		if string(pv.UID) != ref.UID {
			return nil, ErrStorageResourceReplaced
		}
		d.Ref = StorageResourceRef(ref.ClusterID, ref.Kind, pv)
		pv.TypeMeta = metav1.TypeMeta{APIVersion: "v1", Kind: "PersistentVolume"}
		primary = pv
		d.collectVolumeCSI(ctx, k, pv)
		d.Overview = map[string]interface{}{"phase": pv.Status.Phase, "capacityBytes": quantityString(pv.Spec.Capacity[corev1.ResourceStorage]), "accessModes": pv.Spec.AccessModes, "volumeMode": pv.Spec.VolumeMode, "reclaimPolicy": pv.Spec.PersistentVolumeReclaimPolicy, "storageClass": pv.Spec.StorageClassName, "nodeAffinity": pv.Spec.NodeAffinity, "createdAt": formatRFC3339(pv.CreationTimestamp.Time), "backend": backendInfoFromPV(pv)}
		if claim := pv.Spec.ClaimRef; claim != nil {
			pvc, e := k.CoreV1().PersistentVolumeClaims(claim.Namespace).Get(ctx, claim.Name, metav1.GetOptions{})
			d.addSource("pvc", e, false, boolCount(e == nil))
			if e == nil && string(pvc.UID) == string(claim.UID) && pvc.Spec.VolumeName == pv.Name {
				d.addRelation(StorageResourceRef(ref.ClusterID, "PersistentVolumeClaim", pvc), "claimed-by")
			}
		}
		if pv.Spec.StorageClassName != "" {
			sc, e := k.StorageV1().StorageClasses().Get(ctx, pv.Spec.StorageClassName, metav1.GetOptions{})
			d.addSource("storageclass", e, false, boolCount(e == nil))
			if e == nil {
				d.addRelation(StorageResourceRef(ref.ClusterID, "StorageClass", sc), "provisioned-by")
			}
		}
	case "StorageClass":
		sc, e := k.StorageV1().StorageClasses().Get(ctx, ref.Name, metav1.GetOptions{})
		if e != nil {
			return nil, e
		}
		if string(sc.UID) != ref.UID {
			return nil, ErrStorageResourceReplaced
		}
		d.Ref = StorageResourceRef(ref.ClusterID, ref.Kind, sc)
		sc.TypeMeta = metav1.TypeMeta{APIVersion: "storage.k8s.io/v1", Kind: "StorageClass"}
		primary = sc
		d.Overview = buildStorageClassDetail(sc)
		pvcs, cut, e := storageReadPVCs(ctx, k, "")
		d.addSource("pvcs", e, cut, len(pvcs))
		if e == nil {
			for i := range pvcs {
				if storageClassNameFromPVC(&pvcs[i]) == sc.Name {
					d.addRelation(StorageResourceRef(ref.ClusterID, "PersistentVolumeClaim", &pvcs[i]), "used-by")
				}
			}
		}
		pvs, cut, e := storageReadPVs(ctx, k)
		d.addSource("pvs", e, cut, len(pvs))
		if e == nil {
			for i := range pvs {
				if pvs[i].Spec.StorageClassName == sc.Name {
					d.addRelation(StorageResourceRef(ref.ClusterID, "PersistentVolume", &pvs[i]), "used-by")
				}
			}
		}
	default:
		if storageSnapshotKind(ref.Kind) {
			obj, e := storageGetSnapshotObject(ctx, k, ref)
			if e != nil {
				return nil, e
			}
			if string(obj.GetUID()) != ref.UID {
				return nil, ErrStorageResourceReplaced
			}
			d.Ref = StorageResourceRef(ref.ClusterID, ref.Kind, obj)
			d.Overview = storageSnapshotOverview(obj)
			primary = obj
			d.collectSnapshotRelations(ctx, k, obj)
			break
		}
		obj, e := storageGetCSIObject(ctx, k, ref)
		if e != nil {
			return nil, e
		}
		if string(obj.GetUID()) != ref.UID {
			return nil, ErrStorageResourceReplaced
		}
		d.Ref = StorageResourceRef(ref.ClusterID, ref.Kind, obj)
		d.Overview = storageCSIOverview(obj)
		primary = obj
		d.collectCSIObjectRelations(ctx, k, obj)
	}
	d.addSource("primary", nil, false, 1)
	// Apply the same sensitive-value projection to overview fields and YAML.
	if safe, err := StorageSafeResourceYAML(d.Overview); err == nil {
		var overview interface{}
		if yaml.Unmarshal([]byte(safe), &overview) == nil {
			d.Overview = overview
		}
	}
	d.YAML, _ = StorageSafeResourceYAML(primary)
	for i := range d.Findings {
		d.Findings[i].Message = storageEvidenceText(d.Findings[i].Message)
		d.Findings[i].Suggestion = storageEvidenceText(d.Findings[i].Suggestion)
	}
	// Re-read the primary UID after collecting related data to avoid returning a
	// mixed lifetime if the object was replaced during collection.
	if err := VerifyStorageResourceUID(ctx, k, d.Ref); err != nil {
		return nil, err
	}
	return d, nil
}

func VerifyStorageResourceUID(ctx context.Context, k kubernetes.Interface, ref model.ResourceRef) error {
	var o metav1.Object
	var e error
	switch ref.Kind {
	case "PersistentVolumeClaim":
		o, e = k.CoreV1().PersistentVolumeClaims(ref.Namespace).Get(ctx, ref.Name, metav1.GetOptions{})
	case "PersistentVolume":
		o, e = k.CoreV1().PersistentVolumes().Get(ctx, ref.Name, metav1.GetOptions{})
	case "StorageClass":
		o, e = k.StorageV1().StorageClasses().Get(ctx, ref.Name, metav1.GetOptions{})
	default:
		if storageSnapshotKind(ref.Kind) {
			o, e = storageGetSnapshotObject(ctx, k, ref)
		} else {
			o, e = storageGetCSIObject(ctx, k, ref)
		}
	}
	if e != nil {
		return e
	}
	if string(o.GetUID()) != ref.UID {
		return ErrStorageResourceReplaced
	}
	return nil
}
func boolCount(ok bool) int {
	if ok {
		return 1
	}
	return 0
}
func quantityString(q resource.Quantity) string {
	if q.IsZero() {
		return ""
	}
	return strconv.FormatInt(q.Value(), 10)
}

func (d *StorageResourceDetail) collectConsumers(ctx context.Context, k kubernetes.Interface, pods []corev1.Pod, ref model.ResourceRef) {
	nodes := map[string]*model.ResourceRef{}
	for i := range pods {
		p := &pods[i]
		for _, v := range p.Spec.Volumes {
			if v.PersistentVolumeClaim == nil || v.PersistentVolumeClaim.ClaimName != ref.Name {
				continue
			}
			var node *model.ResourceRef
			workload, workloadErr := storagePodWorkloadRef(ctx, k, ref.ClusterID, p)
			if workloadErr != nil {
				d.addSource("workload", workloadErr, false, 0)
			}
			if p.Spec.NodeName != "" {
				var exists bool
				node, exists = nodes[p.Spec.NodeName]
				if !exists && len(nodes) < 100 {
					n, e := k.CoreV1().Nodes().Get(ctx, p.Spec.NodeName, metav1.GetOptions{})
					if e == nil {
						r := model.ResourceRef{ClusterID: ref.ClusterID, Version: "v1", Resource: "nodes", Kind: "Node", Name: n.Name, UID: string(n.UID), ResourceVersion: n.ResourceVersion}
						node = &r
					}
					nodes[p.Spec.NodeName] = node
					d.addSource("node", e, false, boolCount(e == nil))
				}
			}
			podRef := model.ResourceRef{ClusterID: ref.ClusterID, Version: "v1", Resource: "pods", Kind: "Pod", Namespace: p.Namespace, Name: p.Name, UID: string(p.UID), ResourceVersion: p.ResourceVersion}
			appendContainers := func(containers []corev1.Container, kind string) {
				for _, c := range containers {
					for _, m := range c.VolumeMounts {
						if m.Name == v.Name && len(d.Consumers) < 500 {
							d.Consumers = append(d.Consumers, StorageResourceConsumer{Pod: podRef, Node: node, Workload: workload, Container: c.Name, ContainerType: kind, VolumeName: v.Name, MountPath: m.MountPath, ReadOnly: m.ReadOnly || v.PersistentVolumeClaim.ReadOnly})
						}
					}
					for _, m := range c.VolumeDevices {
						if m.Name == v.Name && len(d.Consumers) < 500 {
							d.Consumers = append(d.Consumers, StorageResourceConsumer{Pod: podRef, Node: node, Workload: workload, Container: c.Name, ContainerType: kind, VolumeName: v.Name, DevicePath: m.DevicePath, ReadOnly: v.PersistentVolumeClaim.ReadOnly})
						}
					}
				}
			}
			appendContainers(p.Spec.Containers, "container")
			appendContainers(p.Spec.InitContainers, "init")
		}
	}
	if len(d.Consumers) >= 500 {
		d.addSource("consumers", nil, true, len(d.Consumers))
	}
}

// New detail YAML is a read-only projection. Annotation values and sensitive
// storage parameters never enter the browser. It is not an editable manifest.
func StorageSafeResourceYAML(value interface{}) (string, error) {
	data, e := json.Marshal(value)
	if e != nil {
		return "", e
	}
	var object map[string]interface{}
	if e = json.Unmarshal(data, &object); e != nil {
		return "", e
	}
	if m, ok := object["metadata"].(map[string]interface{}); ok {
		delete(m, "managedFields")
		if a, ok := m["annotations"].(map[string]interface{}); ok {
			for key := range a {
				a[key] = "[redacted]"
			}
		}
	}
	var protect func(interface{}) interface{}
	protect = func(v interface{}) interface{} {
		switch x := v.(type) {
		case map[string]interface{}:
			for key, val := range x {
				if storageSensitiveKey(key) || key == "snapshotHandle" || key == "volumeHandle" || key == "nodeID" {
					x[key] = "[redacted]"
				} else {
					x[key] = protect(val)
				}
			}
		case []interface{}:
			for i := range x {
				x[i] = protect(x[i])
			}
		case string:
			return storageEvidenceText(x)
		}
		return v
	}
	object = protect(object).(map[string]interface{})
	data, e = yaml.Marshal(object)
	return string(data), e
}
func storageSensitiveKey(key string) bool {
	key = strings.ToLower(key)
	for _, s := range []string{"secret", "password", "passwd", "token", "credential", "accesskey", "access_key", "authorization"} {
		if strings.Contains(key, s) {
			return true
		}
	}
	return false
}

func storagePodWorkloadRef(ctx context.Context, k kubernetes.Interface, cluster uint, pod *corev1.Pod) (*model.ResourceRef, error) {
	refs := pod.OwnerReferences
	for depth := 0; depth < 2; depth++ {
		var owner *metav1.OwnerReference
		for i := range refs {
			if refs[i].Controller != nil && *refs[i].Controller {
				owner = &refs[i]
				break
			}
		}
		if owner == nil {
			return nil, nil
		}
		var obj metav1.Object
		var err error
		group, version, resourceName := "apps", "v1", ""
		switch owner.Kind {
		case "ReplicaSet":
			obj, err = k.AppsV1().ReplicaSets(pod.Namespace).Get(ctx, owner.Name, metav1.GetOptions{})
			resourceName = "replicasets"
		case "Deployment":
			obj, err = k.AppsV1().Deployments(pod.Namespace).Get(ctx, owner.Name, metav1.GetOptions{})
			resourceName = "deployments"
		case "StatefulSet":
			obj, err = k.AppsV1().StatefulSets(pod.Namespace).Get(ctx, owner.Name, metav1.GetOptions{})
			resourceName = "statefulsets"
		case "DaemonSet":
			obj, err = k.AppsV1().DaemonSets(pod.Namespace).Get(ctx, owner.Name, metav1.GetOptions{})
			resourceName = "daemonsets"
		case "Job":
			obj, err = k.BatchV1().Jobs(pod.Namespace).Get(ctx, owner.Name, metav1.GetOptions{})
			group = "batch"
			resourceName = "jobs"
		case "CronJob":
			obj, err = k.BatchV1().CronJobs(pod.Namespace).Get(ctx, owner.Name, metav1.GetOptions{})
			group = "batch"
			resourceName = "cronjobs"
		default:
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if obj.GetUID() != owner.UID {
			return nil, ErrStorageResourceReplaced
		}
		if owner.Kind == "ReplicaSet" && len(obj.GetOwnerReferences()) > 0 {
			refs = obj.GetOwnerReferences()
			continue
		}
		ref := model.ResourceRef{ClusterID: cluster, APIGroup: group, Version: version, Resource: resourceName, Kind: owner.Kind, Namespace: pod.Namespace, Name: obj.GetName(), UID: string(obj.GetUID()), ResourceVersion: obj.GetResourceVersion()}
		return &ref, nil
	}
	return nil, nil
}

func ReadStorageResourceEvents(ctx context.Context, k kubernetes.Interface, ref model.ResourceRef) ([]StorageEvent, error) {
	if err := ValidateStorageResourceRef(ref); err != nil {
		return nil, err
	}
	if err := VerifyStorageResourceUID(ctx, k, ref); err != nil {
		return nil, err
	}
	events, err := NewStorageOverviewService().listEventsForObjectUID(ctx, k, ref.Namespace, ref.Kind, ref.Name, ref.UID)
	if err != nil {
		return nil, err
	}
	if err := VerifyStorageResourceUID(ctx, k, ref); err != nil {
		return nil, err
	}
	return events, nil
}
