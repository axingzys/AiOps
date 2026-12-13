package service

import (
	"context"
	"fmt"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/yaml"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

var storageCSIResources = map[string]string{"drivers": "CSIDriver", "nodes": "CSINode", "attachments": "VolumeAttachment", "capacities": "CSIStorageCapacity"}

func StorageCSIResourceKind(resource string) (string, bool) {
	k, ok := storageCSIResources[resource]
	return k, ok
}
func storageDiscoveryScope(k kubernetes.Interface, kind string) error {
	gvr, ns, ok := StorageKindResource(kind)
	if !ok {
		return ErrResourceOperationInvalid
	}
	discovered, err := k.Discovery().ServerResourcesForGroupVersion(gvr.GroupVersion().String())
	if err != nil {
		if apierrors.IsNotFound(err) {
			return ErrStorageAPINotProvided
		}
		return err
	}
	for _, r := range discovered.APIResources {
		if r.Name == gvr.Resource {
			if r.Kind != kind || r.Namespaced != ns {
				return fmt.Errorf("存储 API 作用域与允许的接口不一致")
			}
			return nil
		}
	}
	return fmt.Errorf("%w: %s", ErrStorageAPINotProvided, kind)
}

var ErrStorageAPINotProvided = fmt.Errorf("目标集群未提供此存储 API")

type StorageInventoryRow struct {
	Ref      model.ResourceRef `json:"ref"`
	Overview interface{}       `json:"overview"`
}
type StorageInventory struct {
	Items         []StorageInventoryRow   `json:"items"`
	Total         int                     `json:"total"`
	TotalComplete bool                    `json:"totalComplete"`
	Page          int                     `json:"page"`
	PageSize      int                     `json:"pageSize"`
	Sources       []StorageSourceCoverage `json:"sources"`
	ObservedAt    string                  `json:"observedAt"`
}

func ReadStorageCSIInventory(ctx context.Context, k kubernetes.Interface, cluster uint, kind, namespace string, page, size int) (*StorageInventory, error) {
	ctx, cancel := context.WithTimeout(ctx, storageReadTimeout)
	defer cancel()
	if namespace != "" && len(validation.IsDNS1123Label(namespace)) != 0 {
		return nil, ErrResourceOperationInvalid
	}
	if _, ns, ok := StorageKindResource(kind); !ok || !ns && namespace != "" || kind != "CSIDriver" && kind != "CSINode" && kind != "VolumeAttachment" && kind != "CSIStorageCapacity" {
		return nil, ErrResourceOperationInvalid
	}
	if err := storageDiscoveryScope(k, kind); err != nil {
		return nil, err
	}
	objects, cut, err := storageReadCSIObjects(ctx, k, kind, namespace)
	if err != nil {
		return nil, err
	}
	out := &StorageInventory{Items: []StorageInventoryRow{}, Total: len(objects), TotalComplete: !cut, Page: page, PageSize: size, ObservedAt: time.Now().UTC().Format(time.RFC3339)}
	out.Sources = []StorageSourceCoverage{{Source: kind, State: storageSourceState(nil, cut, len(objects)), Truncated: cut, Scanned: len(objects), ObservedAt: out.ObservedAt}}
	start := min((page-1)*size, len(objects))
	end := min(start+size, len(objects))
	for _, o := range objects[start:end] {
		out.Items = append(out.Items, StorageInventoryRow{StorageResourceRef(cluster, kind, o), storageCSIOverview(o)})
	}
	return out, nil
}
func storageReadCSIObjects(ctx context.Context, k kubernetes.Interface, kind, ns string) ([]metav1.Object, bool, error) {
	var objects []metav1.Object
	var cut bool
	var err error
	switch kind {
	case "CSIDriver":
		var rows []storagev1.CSIDriver
		rows, cut, err = storagePagedItems(ctx, 2000, func(ctx context.Context, o metav1.ListOptions) ([]storagev1.CSIDriver, string, error) {
			l, e := k.StorageV1().CSIDrivers().List(ctx, o)
			if e != nil {
				return nil, "", e
			}
			return l.Items, l.Continue, nil
		})
		for i := range rows {
			objects = append(objects, &rows[i])
		}
	case "CSINode":
		var rows []storagev1.CSINode
		rows, cut, err = storagePagedItems(ctx, 10000, func(ctx context.Context, o metav1.ListOptions) ([]storagev1.CSINode, string, error) {
			l, e := k.StorageV1().CSINodes().List(ctx, o)
			if e != nil {
				return nil, "", e
			}
			return l.Items, l.Continue, nil
		})
		for i := range rows {
			objects = append(objects, &rows[i])
		}
	case "VolumeAttachment":
		var rows []storagev1.VolumeAttachment
		rows, cut, err = storagePagedItems(ctx, 20000, func(ctx context.Context, o metav1.ListOptions) ([]storagev1.VolumeAttachment, string, error) {
			l, e := k.StorageV1().VolumeAttachments().List(ctx, o)
			if e != nil {
				return nil, "", e
			}
			return l.Items, l.Continue, nil
		})
		for i := range rows {
			objects = append(objects, &rows[i])
		}
	case "CSIStorageCapacity":
		var rows []storagev1.CSIStorageCapacity
		rows, cut, err = storagePagedItems(ctx, 10000, func(ctx context.Context, o metav1.ListOptions) ([]storagev1.CSIStorageCapacity, string, error) {
			l, e := k.StorageV1().CSIStorageCapacities(ns).List(ctx, o)
			if e != nil {
				return nil, "", e
			}
			return l.Items, l.Continue, nil
		})
		for i := range rows {
			objects = append(objects, &rows[i])
		}
	default:
		return nil, false, ErrResourceOperationInvalid
	}
	return objects, cut, err
}
func storageGetCSIObject(ctx context.Context, k kubernetes.Interface, ref model.ResourceRef) (metav1.Object, error) {
	switch ref.Kind {
	case "CSIDriver":
		return k.StorageV1().CSIDrivers().Get(ctx, ref.Name, metav1.GetOptions{})
	case "CSINode":
		return k.StorageV1().CSINodes().Get(ctx, ref.Name, metav1.GetOptions{})
	case "VolumeAttachment":
		return k.StorageV1().VolumeAttachments().Get(ctx, ref.Name, metav1.GetOptions{})
	case "CSIStorageCapacity":
		return k.StorageV1().CSIStorageCapacities(ref.Namespace).Get(ctx, ref.Name, metav1.GetOptions{})
	}
	return nil, ErrResourceOperationInvalid
}
func storageCSIOverview(obj metav1.Object) interface{} {
	var value interface{}
	switch o := obj.(type) {
	case *storagev1.CSIDriver:
		value = map[string]interface{}{"driver": o.Name, "attachRequired": o.Spec.AttachRequired, "podInfoOnMount": o.Spec.PodInfoOnMount, "storageCapacity": o.Spec.StorageCapacity, "fsGroupPolicy": o.Spec.FSGroupPolicy, "volumeLifecycleModes": o.Spec.VolumeLifecycleModes, "requiresRepublish": o.Spec.RequiresRepublish, "seLinuxMount": o.Spec.SELinuxMount}
	case *storagev1.CSINode:
		value = map[string]interface{}{"drivers": o.Spec.Drivers, "createdAt": formatRFC3339(o.CreationTimestamp.Time)}
	case *storagev1.CSIStorageCapacity:
		capacity, maximum := "", ""
		if o.Capacity != nil {
			capacity = quantityString(*o.Capacity)
		}
		if o.MaximumVolumeSize != nil {
			maximum = quantityString(*o.MaximumVolumeSize)
		}
		value = map[string]interface{}{"namespace": o.Namespace, "storageClass": o.StorageClassName, "nodeTopology": o.NodeTopology, "capacityBytes": capacity, "maximumVolumeSizeBytes": maximum, "scopeNote": "拓扑供卷容量声明，不是 PVC 文件系统剩余容量"}
	case *storagev1.VolumeAttachment:
		value = map[string]interface{}{"attacher": o.Spec.Attacher, "pvName": o.Spec.Source.PersistentVolumeName, "nodeName": o.Spec.NodeName, "attached": o.Status.Attached, "attachError": o.Status.AttachError, "detachError": o.Status.DetachError, "deleting": o.DeletionTimestamp != nil, "finalizers": o.Finalizers}
	}
	safe, _ := StorageSafeResourceYAML(value)
	var out map[string]interface{}
	_ = yaml.Unmarshal([]byte(safe), &out)
	return out
}
func (d *StorageResourceDetail) collectCSIObjectRelations(ctx context.Context, k kubernetes.Interface, obj metav1.Object) {
	switch o := obj.(type) {
	case *storagev1.VolumeAttachment:
		if name := o.Spec.Source.PersistentVolumeName; name != nil {
			pv, e := k.CoreV1().PersistentVolumes().Get(ctx, *name, metav1.GetOptions{})
			d.addSource("pv", e, false, boolCount(e == nil))
			if e == nil && pv.Spec.CSI != nil && pv.Spec.CSI.Driver == o.Spec.Attacher {
				d.addRelation(StorageResourceRef(d.Ref.ClusterID, "PersistentVolume", pv), "attached-volume")
			}
		}
		d.collectCSINode(ctx, k, o.Spec.NodeName, o.Spec.Attacher)
		for code, issue := range map[string]*storagev1.VolumeError{"attach_error": o.Status.AttachError, "detach_error": o.Status.DetachError} {
			if issue != nil {
				d.Findings = append(d.Findings, StorageFinding{Code: code, Severity: "warning", Message: storageEvidenceText(issue.Message), Suggestion: "结合 Attachment、Pod 与 Node 的 UID 事件核对驱动状态"})
			}
		}
	case *storagev1.CSINode:
		for _, driver := range o.Spec.Drivers {
			d.collectCSINode(ctx, k, o.Name, driver.Name)
		}
	case *storagev1.CSIStorageCapacity:
		sc, e := k.StorageV1().StorageClasses().Get(ctx, o.StorageClassName, metav1.GetOptions{})
		d.addSource("storageclass", e, false, boolCount(e == nil))
		if e == nil {
			d.addRelation(StorageResourceRef(d.Ref.ClusterID, "StorageClass", sc), "capacity-for")
		}
	}
}
func (d *StorageResourceDetail) collectCSINode(ctx context.Context, k kubernetes.Interface, nodeName, driver string) {
	node, e := k.CoreV1().Nodes().Get(ctx, nodeName, metav1.GetOptions{})
	d.addSource("node", e, false, boolCount(e == nil))
	if e == nil {
		d.addRelation(model.ResourceRef{ClusterID: d.Ref.ClusterID, Version: "v1", Resource: "nodes", Kind: "Node", Name: node.Name, UID: string(node.UID), ResourceVersion: node.ResourceVersion}, "scheduled-node")
	}
	csi, e := k.StorageV1().CSINodes().Get(ctx, nodeName, metav1.GetOptions{})
	d.addSource("csinode", e, false, boolCount(e == nil))
	if e != nil {
		return
	}
	d.addRelation(StorageResourceRef(d.Ref.ClusterID, "CSINode", csi), "node-registration")
	registered := false
	for _, r := range csi.Spec.Drivers {
		if r.Name == driver {
			registered = true
			break
		}
	}
	if !registered {
		d.Findings = append(d.Findings, StorageFinding{Code: "node_driver_missing", Severity: "warning", Message: "该 CSINode 当前未登记卷使用的驱动", Suggestion: "核对节点侧驱动部署和注册事件，平台不会重启驱动"})
	}
}
func (d *StorageResourceDetail) collectVolumeCSI(ctx context.Context, k kubernetes.Interface, pv *corev1.PersistentVolume) {
	if pv.Spec.CSI == nil {
		return
	}
	driver, e := k.StorageV1().CSIDrivers().Get(ctx, pv.Spec.CSI.Driver, metav1.GetOptions{})
	d.addSource("csidriver", e, false, boolCount(e == nil))
	if e == nil {
		d.addRelation(StorageResourceRef(d.Ref.ClusterID, "CSIDriver", driver), "driver-declaration")
	}
	objects, cut, e := storageReadCSIObjects(ctx, k, "VolumeAttachment", "")
	d.addSource("attachments", e, cut, len(objects))
	if e != nil {
		return
	}
	found := 0
	for _, obj := range objects {
		attachment := obj.(*storagev1.VolumeAttachment)
		if attachment.Spec.Source.PersistentVolumeName != nil && *attachment.Spec.Source.PersistentVolumeName == pv.Name && attachment.Spec.Attacher == pv.Spec.CSI.Driver {
			if found >= 100 {
				d.addSource("attachment-relations", nil, true, found)
				break
			}
			found++
			d.addRelation(StorageResourceRef(d.Ref.ClusterID, "VolumeAttachment", attachment), "attached-by")
			d.collectCSIObjectRelations(ctx, k, attachment)
		}
	}
	if found == 0 && !cut {
		message := "当前可见清单未发现该 PV 的 Attachment；不能据此推断卷已挂载"
		if driver != nil && driver.Spec.AttachRequired != nil && !*driver.Spec.AttachRequired {
			message = "驱动声明 attachRequired=false；没有 Attachment 可以是预期行为，仍需核对 Pod 与节点事件"
		}
		d.Findings = append(d.Findings, StorageFinding{Code: "attachment_not_observed", Severity: "info", Message: message, Suggestion: "按可见 Pod 的调度节点查看 CSINode 与挂载事件"})
	}
}
