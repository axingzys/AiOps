package service

import (
	"context"
	"encoding/json"

	"errors"
	"strconv"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

func storageSnapshotKind(kind string) bool {
	return kind == "VolumeSnapshot" || kind == "VolumeSnapshotClass" || kind == "VolumeSnapshotContent"
}
func storageSnapshotPath(kind, ns, name string) (string, error) {
	gvr, namespaced, ok := StorageKindResource(kind)
	if ns != "" && len(validation.IsDNS1123Label(ns)) != 0 || name != "" && len(validation.IsDNS1123Subdomain(name)) != 0 || name != "" && namespaced && ns == "" {
		return "", ErrResourceOperationInvalid
	}
	if !ok || !storageSnapshotKind(kind) || !namespaced && ns != "" {
		return "", ErrResourceOperationInvalid
	}
	path := "/apis/snapshot.storage.k8s.io/v1"
	if ns != "" {
		path += "/namespaces/" + ns
	}
	path += "/" + gvr.Resource
	if name != "" {
		path += "/" + name
	}
	return path, nil
}

// Fixed GVR paths through the existing read-only discovery transport. Callers
// validate names/namespace before this function; no arbitrary custom GVR enters.
func storageGetSnapshotObject(ctx context.Context, k kubernetes.Interface, ref model.ResourceRef) (*unstructured.Unstructured, error) {
	path, err := storageSnapshotPath(ref.Kind, ref.Namespace, ref.Name)
	if err != nil {
		return nil, err
	}
	raw, err := k.Discovery().RESTClient().Get().AbsPath(path).Do(ctx).Raw()
	if err != nil {
		return nil, err
	}
	obj := &unstructured.Unstructured{}
	err = json.Unmarshal(raw, obj)
	return obj, err
}
func storageReadSnapshotObjects(ctx context.Context, k kubernetes.Interface, kind, ns string) ([]unstructured.Unstructured, bool, error) {
	path, err := storageSnapshotPath(kind, ns, "")
	if err != nil {
		return nil, false, err
	}
	max := 10000
	if kind == "VolumeSnapshotClass" {
		max = 2000
	}
	return storagePagedItems(ctx, max, func(ctx context.Context, o metav1.ListOptions) ([]unstructured.Unstructured, string, error) {
		raw, e := k.Discovery().RESTClient().Get().AbsPath(path).Param("limit", strconv.FormatInt(o.Limit, 10)).Param("continue", o.Continue).Do(ctx).Raw()
		if e != nil {
			return nil, "", e
		}
		var list unstructured.UnstructuredList
		if e = json.Unmarshal(raw, &list); e != nil {
			return nil, "", e
		}
		return list.Items, list.GetContinue(), nil
	})
}
func snapString(o *unstructured.Unstructured, path ...string) string {
	value, _, _ := unstructured.NestedString(o.Object, path...)
	return value
}
func snapBool(o *unstructured.Unstructured, path ...string) bool {
	value, _, _ := unstructured.NestedBool(o.Object, path...)
	return value
}
func snapshotRestoreSize(o *unstructured.Unstructured) (resource.Quantity, bool) {
	value, exists, _ := unstructured.NestedFieldNoCopy(o.Object, "status", "restoreSize")
	if !exists {
		return resource.Quantity{}, false
	}
	switch v := value.(type) {
	case string:
		q, e := resource.ParseQuantity(v)
		return q, e == nil && q.Sign() >= 0
	case int64:
		q := resource.NewQuantity(v, resource.BinarySI)
		return *q, v >= 0
	case float64:
		if v < 0 || v > 9007199254740991 {
			return resource.Quantity{}, false
		}
		q := resource.NewQuantity(int64(v), resource.BinarySI)
		return *q, true
	}
	return resource.Quantity{}, false
}
func storageSnapshotOverview(o *unstructured.Unstructured) map[string]interface{} {
	out := map[string]interface{}{"createdAt": formatRFC3339(o.GetCreationTimestamp().Time), "deleting": o.GetDeletionTimestamp() != nil}
	switch o.GetKind() {
	case "VolumeSnapshot":
		out["readyToUse"] = snapBool(o, "status", "readyToUse")
		out["sourcePVC"] = snapString(o, "spec", "source", "persistentVolumeClaimName")
		out["snapshotClass"] = snapString(o, "spec", "volumeSnapshotClassName")
		out["contentName"] = snapString(o, "status", "boundVolumeSnapshotContentName")
		out["snapshotCreationTime"] = snapString(o, "status", "creationTime")
		size, ok := snapshotRestoreSize(o)
		if ok {
			out["restoreSizeBytes"] = quantityString(size)
		}
		if message := snapString(o, "status", "error", "message"); message != "" {
			out["error"] = storageEvidenceText(message)
		}
	case "VolumeSnapshotClass":
		out["driver"] = snapString(o, "driver")
		out["deletionPolicy"] = snapString(o, "deletionPolicy")
		out["isDefault"] = o.GetAnnotations()["snapshot.storage.kubernetes.io/is-default-class"] == "true"
	case "VolumeSnapshotContent":
		out["driver"] = snapString(o, "spec", "driver")
		out["deletionPolicy"] = snapString(o, "spec", "deletionPolicy")
		out["sourceVolumeMode"] = snapString(o, "spec", "sourceVolumeMode")
		out["snapshotName"] = snapString(o, "spec", "volumeSnapshotRef", "name")
		out["snapshotNamespace"] = snapString(o, "spec", "volumeSnapshotRef", "namespace")
		out["snapshotUID"] = snapString(o, "spec", "volumeSnapshotRef", "uid")
		out["readyToUse"] = snapBool(o, "status", "readyToUse")
		if size, ok := snapshotRestoreSize(o); ok {
			out["restoreSizeBytes"] = quantityString(size)
		}
		if message := snapString(o, "status", "error", "message"); message != "" {
			out["error"] = storageEvidenceText(message)
		}
	}
	return out
}
func ReadStorageSnapshotInventory(ctx context.Context, k kubernetes.Interface, cluster uint, kind, ns string, page, size int) (*StorageInventory, error) {
	ctx, cancel := context.WithTimeout(ctx, storageReadTimeout)
	defer cancel()
	if !storageSnapshotKind(kind) {
		return nil, ErrResourceOperationInvalid
	}
	if ns != "" {
		if len(validation.IsDNS1123Label(ns)) != 0 {
			return nil, ErrResourceOperationInvalid
		}
	}
	if err := storageDiscoveryScope(k, kind); err != nil {
		if apierrors.IsNotFound(err) || errors.Is(err, ErrStorageAPINotProvided) {
			return nil, ErrStorageAPINotProvided
		}
		return nil, err
	}
	rows, cut, err := storageReadSnapshotObjects(ctx, k, kind, ns)
	if err != nil {
		return nil, err
	}
	out := &StorageInventory{Items: []StorageInventoryRow{}, Total: len(rows), TotalComplete: !cut, Page: page, PageSize: size, ObservedAt: time.Now().UTC().Format(time.RFC3339)}
	out.Sources = []StorageSourceCoverage{{Source: kind, State: storageSourceState(nil, cut, len(rows)), Truncated: cut, ObservedAt: out.ObservedAt, Scanned: len(rows)}}
	start := min((page-1)*size, len(rows))
	end := min(start+size, len(rows))
	for i := start; i < end; i++ {
		out.Items = append(out.Items, StorageInventoryRow{StorageResourceRef(cluster, kind, &rows[i]), storageSnapshotOverview(&rows[i])})
	}
	return out, nil
}
func storageBoundSnapshotContent(ctx context.Context, k kubernetes.Interface, cluster uint, snapshot *unstructured.Unstructured) (*unstructured.Unstructured, error) {
	name := snapString(snapshot, "status", "boundVolumeSnapshotContentName")
	if name == "" {
		return nil, ErrStoragePlanRejected
	}
	content, err := storageGetSnapshotObject(ctx, k, storageAddress(cluster, "VolumeSnapshotContent", "", name))
	if err != nil {
		return nil, err
	}
	if snapString(content, "spec", "volumeSnapshotRef", "uid") != string(snapshot.GetUID()) || snapString(content, "spec", "volumeSnapshotRef", "name") != snapshot.GetName() || snapString(content, "spec", "volumeSnapshotRef", "namespace") != snapshot.GetNamespace() || content.GetDeletionTimestamp() != nil || content.GetUID() == "" {
		return nil, ErrStoragePlanRejected
	}
	return content, nil
}
func (d *StorageResourceDetail) collectSnapshotRelations(ctx context.Context, k kubernetes.Interface, o *unstructured.Unstructured) {
	switch o.GetKind() {
	case "VolumeSnapshot":
		if name := snapString(o, "spec", "volumeSnapshotClassName"); name != "" {
			sc, e := storageGetSnapshotObject(ctx, k, storageAddress(d.Ref.ClusterID, "VolumeSnapshotClass", "", name))
			d.addSource("snapshotclass", e, false, boolCount(e == nil))
			if e == nil {
				d.addRelation(StorageResourceRef(d.Ref.ClusterID, "VolumeSnapshotClass", sc), "snapshot-policy")
			}
		}
		content, e := storageBoundSnapshotContent(ctx, k, d.Ref.ClusterID, o)
		d.addSource("snapshotcontent", e, false, boolCount(e == nil))
		if e == nil {
			d.addRelation(StorageResourceRef(d.Ref.ClusterID, "VolumeSnapshotContent", content), "snapshot-content")
			d.Overview.(map[string]interface{})["driver"] = snapString(content, "spec", "driver")
			d.Overview.(map[string]interface{})["deletionPolicy"] = snapString(content, "spec", "deletionPolicy")
		}
		// Names alone cannot prove the lifetime of a historical source PVC. Show it
		// as a source label, not a verified relation to a potentially recreated PVC.
		d.Findings = append(d.Findings, StorageFinding{Code: "snapshot_consistency_unverified", Severity: "info", Message: "此对象是存储级快照，未自动核验应用一致性或异地备份", Suggestion: "恢复为新 PVC 后独立验证数据及应用，再计划业务挂载切换"})
	case "VolumeSnapshotContent":
		r := storageAddress(d.Ref.ClusterID, "VolumeSnapshot", snapString(o, "spec", "volumeSnapshotRef", "namespace"), snapString(o, "spec", "volumeSnapshotRef", "name"))
		snapshot, e := storageGetSnapshotObject(ctx, k, r)
		d.addSource("snapshot", e, false, boolCount(e == nil))
		if e == nil && string(snapshot.GetUID()) == snapString(o, "spec", "volumeSnapshotRef", "uid") && snapString(snapshot, "status", "boundVolumeSnapshotContentName") == o.GetName() {
			d.addRelation(StorageResourceRef(d.Ref.ClusterID, "VolumeSnapshot", snapshot), "snapshot-owner")
		}
	}
}
func (s *StoragePlanService) snapshotVerificationContext(ctx context.Context, cfg *rest.Config, out *StorageOperationVerification) (*StorageOperationVerification, error) {
	k, err := kubernetes.NewForConfig(StorageReadConfig(ctx, cfg))
	if err != nil {
		return nil, err
	}
	o, err := storageGetSnapshotObject(ctx, k, out.Target)
	if apierrors.IsNotFound(err) {
		out.ResourceAbsent = true
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	ref := StorageResourceRef(out.Target.ClusterID, out.Target.Kind, o)
	out.LiveRef = &ref
	return out, nil
}
