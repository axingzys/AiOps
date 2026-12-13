package service

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

func (s *StoragePlanService) snapshotClient(ctx context.Context, p *model.StoragePlan) (dynamic.Interface, error) {
	cfg, e := s.config(ctx, p.ActorID, p.ClusterID)
	if e != nil {
		return nil, e
	}
	return dynamic.NewForConfig(cfg)
}
func (s *StoragePlanService) prepareSnapshot(ctx context.Context, k kubernetes.Interface, p *model.StoragePlan, r StoragePlanRequest) (storagePlanMaterial, map[string]interface{}, []string, error) {
	m := storagePlanMaterial{Request: r, Sources: []model.ResourceRef{}}
	summary := map[string]interface{}{}
	risks := []string{"存储级快照不自动证明应用一致性或异地备份；不会创建辅助 Pod 或切换业务挂载。"}
	if e := storageDiscoveryScope(k, "VolumeSnapshot"); e != nil {
		if apierrors.IsNotFound(e) {
			e = ErrStorageAPINotProvided
		}
		return m, nil, nil, e
	}
	client, e := s.snapshotClient(ctx, p)
	if e != nil {
		return m, nil, nil, e
	}
	switch r.Action {
	case "snapshot.create":
		if r.Source == nil || r.Source.ClusterID != p.ClusterID || r.Source.Kind != "PersistentVolumeClaim" || r.Source.Namespace != r.Namespace || ValidateStorageResourceRef(*r.Source) != nil || r.Source.ResourceVersion == "" || r.SnapshotClassName == "" {
			return m, nil, nil, ErrStoragePlanRejected
		}
		if _, e = storageGetSnapshotObject(ctx, k, p.Target); !apierrors.IsNotFound(e) {
			if e == nil {
				e = ErrStoragePlanRejected
			}
			return m, nil, nil, e
		}
		pvc, e := k.CoreV1().PersistentVolumeClaims(r.Namespace).Get(ctx, r.Source.Name, metav1.GetOptions{})
		if e != nil {
			return m, nil, nil, e
		}
		if string(pvc.UID) != r.Source.UID || pvc.ResourceVersion != r.Source.ResourceVersion || pvc.Status.Phase != corev1.ClaimBound || pvc.DeletionTimestamp != nil {
			return m, nil, nil, ErrStoragePlanRejected
		}
		pv, e := k.CoreV1().PersistentVolumes().Get(ctx, pvc.Spec.VolumeName, metav1.GetOptions{})
		if e != nil {
			return m, nil, nil, e
		}
		if !storageWorkbenchV2BindingMatches(pvc, pv) || pv.Spec.CSI == nil {
			return m, nil, nil, ErrStoragePlanRejected
		}
		class, e := storageGetSnapshotObject(ctx, k, storageAddress(p.ClusterID, "VolumeSnapshotClass", "", r.SnapshotClassName))
		if e != nil {
			return m, nil, nil, e
		}
		if class.GetDeletionTimestamp() != nil || snapString(class, "driver") != pv.Spec.CSI.Driver || !validSnapshotDeletionPolicy(snapString(class, "deletionPolicy")) {
			return m, nil, nil, ErrStoragePlanRejected
		}
		m.Sources = []model.ResourceRef{StorageResourceRef(p.ClusterID, "PersistentVolumeClaim", pvc), StorageResourceRef(p.ClusterID, "PersistentVolume", pv), StorageResourceRef(p.ClusterID, "VolumeSnapshotClass", class)}
		m.Driver = pv.Spec.CSI.Driver
		m.DeletionPolicy = snapString(class, "deletionPolicy")
		desired := &unstructured.Unstructured{Object: map[string]interface{}{"apiVersion": "snapshot.storage.k8s.io/v1", "kind": "VolumeSnapshot", "metadata": map[string]interface{}{"name": r.Name, "namespace": r.Namespace, "annotations": map[string]interface{}{"opshub.ydcloud.com/storage-plan": p.ID}}, "spec": map[string]interface{}{"volumeSnapshotClassName": r.SnapshotClassName, "source": map[string]interface{}{"persistentVolumeClaimName": r.Source.Name}}}}
		gvr, _, _ := StorageKindResource("VolumeSnapshot")
		if _, e = client.Resource(gvr).Namespace(r.Namespace).Create(ctx, desired, metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}, FieldValidation: "Strict"}); e != nil {
			return m, nil, nil, e
		}
		m.Object, _ = json.Marshal(desired)
		summary = map[string]interface{}{"source": r.Source, "snapshotClass": r.SnapshotClassName, "driver": m.Driver, "deletionPolicy": m.DeletionPolicy, "completionGoal": "snapshot_ready", "mustNotExist": true}
	case "snapshot.restore":
		if r.Source == nil || r.Source.ClusterID != p.ClusterID || r.Source.Kind != "VolumeSnapshot" || r.Source.Namespace != r.Namespace || ValidateStorageResourceRef(*r.Source) != nil || r.Source.ResourceVersion == "" || r.VolumeName != "" || r.StorageClassMode == "none" {
			return m, nil, nil, ErrStoragePlanRejected
		}
		snapshot, e := storageGetSnapshotObject(ctx, k, *r.Source)
		if e != nil {
			return m, nil, nil, e
		}
		if string(snapshot.GetUID()) != r.Source.UID || snapshot.GetResourceVersion() != r.Source.ResourceVersion || !snapBool(snapshot, "status", "readyToUse") || snapshot.GetDeletionTimestamp() != nil || snapString(snapshot, "status", "error", "message") != "" {
			return m, nil, nil, ErrStoragePlanRejected
		}
		content, e := storageBoundSnapshotContent(ctx, k, p.ClusterID, snapshot)
		if e != nil {
			return m, nil, nil, e
		}
		if !snapBool(content, "status", "readyToUse") || snapString(content, "status", "error", "message") != "" {
			return m, nil, nil, ErrStoragePlanRejected
		}
		restoreSize, known := snapshotRestoreSize(snapshot)
		target := resource.MustParse(r.Capacity)
		if !known || target.Cmp(restoreSize) < 0 {
			return m, nil, nil, fmt.Errorf("%w: 缺少恢复大小或目标容量小于 restoreSize", ErrStoragePlanRejected)
		}
		sourceMode := snapString(content, "spec", "sourceVolumeMode")
		if sourceMode == "" || sourceMode != string(r.VolumeMode) {
			return m, nil, nil, fmt.Errorf("%w: Content 未提供兼容卷模式证据", ErrStoragePlanRejected)
		}
		m.Sources = append(m.Sources, StorageResourceRef(p.ClusterID, "VolumeSnapshot", snapshot))
		cr := StorageResourceRef(p.ClusterID, "VolumeSnapshotContent", content)
		m.SourceContent = &cr
		m.Sources = append(m.Sources, cr)
		m.Driver = snapString(content, "spec", "driver")
		m.DeletionPolicy = snapString(content, "spec", "deletionPolicy")
		class, mode, e := storageCreationClass(ctx, k, r, &m)
		if e != nil {
			return m, nil, nil, e
		}
		if class == "" {
			return m, nil, nil, ErrStoragePlanRejected
		}
		sc, e := k.StorageV1().StorageClasses().Get(ctx, class, metav1.GetOptions{})
		if e != nil {
			return m, nil, nil, e
		}
		if sc.Provisioner != m.Driver {
			return m, nil, nil, ErrStoragePlanRejected
		}
		m.BindingMode = mode
		if _, e = k.CoreV1().PersistentVolumeClaims(r.Namespace).Get(ctx, r.Name, metav1.GetOptions{}); !apierrors.IsNotFound(e) {
			if e == nil {
				e = ErrStoragePlanRejected
			}
			return m, nil, nil, e
		}
		group := "snapshot.storage.k8s.io"
		pvc := &corev1.PersistentVolumeClaim{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "PersistentVolumeClaim"}, ObjectMeta: metav1.ObjectMeta{Name: r.Name, Namespace: r.Namespace, Annotations: map[string]string{"opshub.ydcloud.com/storage-plan": p.ID}}, Spec: corev1.PersistentVolumeClaimSpec{StorageClassName: &class, VolumeMode: &r.VolumeMode, AccessModes: r.AccessModes, Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: target}}, DataSource: &corev1.TypedLocalObjectReference{APIGroup: &group, Kind: "VolumeSnapshot", Name: snapshot.GetName()}}}
		if _, e = k.CoreV1().PersistentVolumeClaims(r.Namespace).Create(ctx, pvc, metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}, FieldValidation: "Strict"}); e != nil {
			return m, nil, nil, e
		}
		m.Object, _ = json.Marshal(pvc)
		m.TargetCapacity = r.Capacity
		summary = map[string]interface{}{"sourceSnapshot": r.Source, "content": cr, "driver": m.Driver, "restoreSizeBytes": quantityString(restoreSize), "targetCapacity": r.Capacity, "storageClass": class, "bindingMode": mode, "sourceVolumeMode": sourceMode, "completionGoal": "object_created", "mustNotExist": true}
		risks = append(risks, "新 PVC 创建成功后仍保留源快照依赖，直到只读核验目标 UID、绑定及恢复供卷证据；卷内数据与应用需另行验证。")
	case "snapshot.delete":
		snapshot, e := storageGetSnapshotObject(ctx, k, p.Target)
		if e != nil {
			return m, nil, nil, e
		}
		if string(snapshot.GetUID()) != p.Target.UID || snapshot.GetResourceVersion() != p.Target.ResourceVersion || snapshot.GetDeletionTimestamp() != nil {
			return m, nil, nil, ErrStoragePlanRejected
		}
		content, e := storageBoundSnapshotContent(ctx, k, p.ClusterID, snapshot)
		if e != nil {
			return m, nil, nil, e
		}
		policy := snapString(content, "spec", "deletionPolicy")
		if !validSnapshotDeletionPolicy(policy) {
			return m, nil, nil, ErrStoragePlanRejected
		}
		cr := StorageResourceRef(p.ClusterID, "VolumeSnapshotContent", content)
		m.SourceContent = &cr
		m.Sources = append(m.Sources, cr)
		m.DeletionPolicy = policy
		m.Driver = snapString(content, "spec", "driver")
		uid, rv := types.UID(p.Target.UID), p.Target.ResourceVersion
		gvr, _, _ := StorageKindResource("VolumeSnapshot")
		if e = client.Resource(gvr).Namespace(p.Target.Namespace).Delete(ctx, p.Target.Name, metav1.DeleteOptions{DryRun: []string{metav1.DryRunAll}, Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &rv}}); e != nil {
			return m, nil, nil, e
		}
		if e = s.snapshotDeleteAvailable(ctx, p.Target); e != nil {
			return m, nil, nil, e
		}
		summary = map[string]interface{}{"snapshot": p.Target, "content": cr, "deletionPolicy": policy, "driver": m.Driver, "completionGoal": "snapshot_deleted"}
		risks = append(risks, map[string]string{"Delete": "当前 Content 策略为 Delete，控制器可能删除底层恢复点。", "Retain": "当前 Content 策略为 Retain，底层恢复点和 Content 应保留，平台不代为清理。"}[policy], "仅请求删除所选 Snapshot；不会直接删除 Content、底层快照或 finalizer。对象 404 不能证明底层数据已擦除。")
	default:
		return m, nil, nil, ErrStoragePlanRejected
	}
	return m, summary, risks, nil
}
func validSnapshotDeletionPolicy(p string) bool { return p == "Retain" || p == "Delete" }
func (s *StoragePlanService) recheckSnapshot(ctx context.Context, k kubernetes.Interface, p *model.StoragePlan, m storagePlanMaterial) error {
	if p.Action == "snapshot.create" {
		_, e := storageGetSnapshotObject(ctx, k, p.Target)
		if !apierrors.IsNotFound(e) {
			if e != nil {
				return e
			}
			return ErrStoragePlanRejected
		}
		return nil
	}
	var ref model.ResourceRef
	if p.Action == "snapshot.delete" {
		ref = p.Target
	} else if m.Request.Source != nil {
		ref = *m.Request.Source
	} else {
		return ErrStoragePlanRejected
	}
	snapshot, e := storageGetSnapshotObject(ctx, k, ref)
	if e != nil {
		return e
	}
	if string(snapshot.GetUID()) != ref.UID || snapshot.GetResourceVersion() != ref.ResourceVersion || snapshot.GetDeletionTimestamp() != nil {
		return ErrStoragePlanRejected
	}
	content, e := storageBoundSnapshotContent(ctx, k, p.ClusterID, snapshot)
	if e != nil {
		return e
	}
	if m.SourceContent == nil || string(content.GetUID()) != m.SourceContent.UID || content.GetResourceVersion() != m.SourceContent.ResourceVersion || snapString(content, "spec", "driver") != m.Driver || snapString(content, "spec", "deletionPolicy") != m.DeletionPolicy {
		return ErrStoragePlanRejected
	}
	if p.Action == "snapshot.restore" && !snapBool(snapshot, "status", "readyToUse") {
		return ErrStoragePlanRejected
	}
	if p.Action == "snapshot.delete" {
		return s.snapshotDeleteAvailable(ctx, ref)
	}
	return nil
}
func (s *StoragePlanService) executeSnapshot(ctx context.Context, x *ResourceOperationExecution, p *model.StoragePlan, m storagePlanMaterial, k kubernetes.Interface, guard func(context.Context) error) (json.RawMessage, error) {
	if p.Action == "snapshot.restore" {
		var pvc corev1.PersistentVolumeClaim
		if json.Unmarshal(m.Object, &pvc) != nil {
			return nil, ResourceOperationSafeFailure("StoragePlanInvalid", "恢复计划无效")
		}
		if e := guard(ctx); e != nil {
			return nil, storageBeforeWriteFailure(e)
		}
		created, e := k.CoreV1().PersistentVolumeClaims(p.Target.Namespace).Create(ctx, &pvc, metav1.CreateOptions{FieldValidation: "Strict"})
		if e != nil {
			return nil, storageWriteFailure(e)
		}
		result, _ := json.Marshal(map[string]interface{}{"completionGoal": "object_created", "stage": "new_pvc_created", "createdRef": StorageResourceRef(p.ClusterID, "PersistentVolumeClaim", created), "newPvcCreated": true, "bindingState": string(created.Status.Phase), "mountVerification": "not_verified", "applicationVerification": "not_verified", "sourceDependency": "held_until_provisioning_verified"})
		if e = x.Emit(ctx, "storage_restore_pvc_created", "新 PVC 已创建；源依赖继续保留，绑定、挂载与应用验证分别进行"); e != nil {
			return result, e
		}
		return result, nil
	}
	client, e := s.snapshotClient(ctx, p)
	if e != nil {
		return nil, storageBeforeWriteFailure(e)
	}
	gvr, _, _ := StorageKindResource("VolumeSnapshot")
	endpoint := client.Resource(gvr).Namespace(p.Target.Namespace)
	var ref model.ResourceRef
	if p.Action == "snapshot.create" {
		var desired unstructured.Unstructured
		if json.Unmarshal(m.Object, &desired) != nil {
			return nil, ResourceOperationSafeFailure("StoragePlanInvalid", "快照计划无效")
		}
		if e = guard(ctx); e != nil {
			return nil, storageBeforeWriteFailure(e)
		}
		created, e := endpoint.Create(ctx, &desired, metav1.CreateOptions{FieldValidation: "Strict"})
		if e != nil {
			return nil, storageWriteFailure(e)
		}
		ref = StorageResourceRef(p.ClusterID, "VolumeSnapshot", created)
	} else if p.Action == "snapshot.delete" {
		if e = s.verifySnapshotDeleteIntent(ctx, p.Target, x.Operation.ID); e != nil {
			return nil, storageBeforeWriteFailure(e)
		}
		if e = guard(ctx); e != nil {
			return nil, storageBeforeWriteFailure(e)
		}
		uid, rv := types.UID(p.Target.UID), p.Target.ResourceVersion
		if e = endpoint.Delete(ctx, p.Target.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &rv}}); e != nil {
			return nil, storageWriteFailure(e)
		}
		ref = p.Target
	} else {
		return nil, ResourceOperationSafeFailure("StorageActionUnavailable", "不支持的快照动作")
	}
	result, _ := json.Marshal(map[string]interface{}{"completionGoal": map[bool]string{true: "snapshot_ready", false: "snapshot_deleted"}[p.Action == "snapshot.create"], "createdRef": ref, "stage": "request_submitted", "backendState": "not_verified", "applicationVerified": false})
	if e = x.Emit(ctx, "storage_snapshot_request_submitted", "请求已提交，正在核验 Snapshot 对象状态"); e != nil {
		return result, e
	}
	timer := time.NewTicker(s.pollInterval)
	defer timer.Stop()
	for {
		if e = x.Check(ctx); e != nil {
			return result, e
		}
		cfg, e := s.config(ctx, p.ActorID, p.ClusterID)
		if e != nil {
			return result, e
		}
		read, e := kubernetes.NewForConfig(StorageReadConfig(ctx, cfg))
		if e != nil {
			return result, e
		}
		current, e := storageGetSnapshotObject(ctx, read, ref)
		if p.Action == "snapshot.delete" && apierrors.IsNotFound(e) {
			backend := "not_verified"
			if m.SourceContent != nil {
				content, ce := storageGetSnapshotObject(ctx, read, *m.SourceContent)
				if apierrors.IsNotFound(ce) {
					backend = "content_not_found"
				} else if ce == nil && string(content.GetUID()) == m.SourceContent.UID && m.DeletionPolicy == "Retain" {
					backend = "content_retained"
				}
			}
			result, _ = json.Marshal(map[string]interface{}{"completionGoal": "snapshot_deleted", "stage": "snapshot_deleted", "target": ref, "deletionPolicy": m.DeletionPolicy, "backendState": backend, "backendDataErasedVerified": false})
			return result, nil
		}
		if e != nil {
			return result, e
		}
		if string(current.GetUID()) != ref.UID {
			return result, ErrStorageResourceReplaced
		}
		if p.Action == "snapshot.create" {
			if message := snapString(current, "status", "error", "message"); message != "" {
				result, _ = json.Marshal(map[string]interface{}{"completionGoal": "snapshot_ready", "stage": "controller_error", "createdRef": ref, "error": storageEvidenceText(message), "applicationVerified": false})
				return result, fmt.Errorf("快照控制器报告错误")
			}
			if snapBool(current, "status", "readyToUse") {
				content, e := storageBoundSnapshotContent(ctx, read, p.ClusterID, current)
				if e != nil {
					return result, e
				}
				if snapString(content, "spec", "driver") != m.Driver || !snapBool(content, "status", "readyToUse") {
					return result, ErrStoragePlanRejected
				}
				result, _ = json.Marshal(map[string]interface{}{"completionGoal": "snapshot_ready", "stage": "snapshot_ready", "createdRef": StorageResourceRef(p.ClusterID, "VolumeSnapshot", current), "content": StorageResourceRef(p.ClusterID, "VolumeSnapshotContent", content), "applicationVerified": false, "consistency": "storage_level"})
				return result, nil
			}
		}
		select {
		case <-ctx.Done():
			return result, ctx.Err()
		case <-timer.C:
		}
	}
}
