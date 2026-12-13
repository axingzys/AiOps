package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
)

type storageOperationExecutor struct {
	plans  *StoragePlanService
	action string
}

func RegisterStorageOperationExecutors(ops *ResourceOperationService, plans *StoragePlanService) error {
	for _, action := range storageActions {
		if action == storageMetadataAction {
			if err := ops.Register("storage.metadata.update", ClusterGovernanceExecute, &storageMetadataExecutor{plans}); err != nil {
				return err
			}
			continue
		}
		if err := ops.Register("storage."+action, ClusterGovernanceExecute, &storageOperationExecutor{plans, action}); err != nil {
			return err
		}
	}
	plans.operations = ops
	ops.storagePlans = plans
	return nil
}
func (s *ResourceOperationService) StoragePlans() *StoragePlanService {
	if s == nil {
		return nil
	}
	return s.storagePlans
}
func storageOperationPayload(raw json.RawMessage) (storagePlanPayload, error) {
	var p storagePlanPayload
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&p) != nil || len(p.PlanID) != 36 || len(p.Hash) != 64 {
		return p, ErrStoragePlanRejected
	}
	return p, nil
}
func (e *storageOperationExecutor) Authorize(ctx context.Context, r ResourceOperationRequest) error {
	payload, err := storageOperationPayload(r.Payload)
	if err != nil {
		return err
	}
	var p model.StoragePlan
	if err = e.plans.db.WithContext(ctx).Where("id = ? AND actor_id = ? AND cluster_id = ?", payload.PlanID, r.ActorID, r.Target.ClusterID).First(&p).Error; err != nil {
		return err
	}
	if p.Action != e.action || r.Kind != "storage."+p.Action || p.Hash != payload.Hash || p.Target != r.Target {
		return ErrStoragePlanRejected
	}
	var preview StoragePlanPreview
	if json.Unmarshal([]byte(p.PublicJSON), &preview) != nil {
		return ErrStoragePlanRejected
	}
	// Historical task access is deliberately independent of expiry, consumption,
	// current write flags and old UID/RV. Current principal and rights still apply.
	return e.plans.authorizeAction(ctx, r.ActorID, r.Target.ClusterID, e.action, p.Target, preview.Sources)
}
func (e *storageOperationExecutor) load(ctx context.Context, r ResourceOperationRequest) (*model.StoragePlan, storagePlanMaterial, error) {
	payload, err := storageOperationPayload(r.Payload)
	if err != nil {
		return nil, storagePlanMaterial{}, err
	}
	return e.plans.load(ctx, r.ActorID, r.Target.ClusterID, payload.PlanID, payload.Hash)
}
func (e *storageOperationExecutor) Validate(ctx context.Context, r ResourceOperationRequest) error {
	p, m, err := e.load(ctx, r)
	if err != nil {
		return err
	}
	if p.Action != e.action || p.Target != r.Target {
		return ErrStoragePlanRejected
	}
	cfg, err := e.plans.config(ctx, r.ActorID, p.ClusterID)
	if err != nil {
		return err
	}
	k, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return err
	}
	return e.plans.recheck(ctx, k, p, m)
}
func (e *storageOperationExecutor) Execute(ctx context.Context, x *ResourceOperationExecution) (json.RawMessage, error) {
	p, m, err := e.load(ctx, operationRequest(&x.Operation))
	if err != nil {
		return nil, ResourceOperationSafeFailure("StoragePlanInvalid", "计划不可核实，未执行变更")
	}
	cfg, err := e.plans.config(ctx, p.ActorID, p.ClusterID)
	if err != nil {
		return nil, ResourceOperationSafeFailure("StorageAuthorizationDenied", "当前授权失效，未执行变更")
	}
	k, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, ResourceOperationSafeFailure("StorageConnectionUnavailable", "集群连接不可用，未执行变更")
	}
	if err = e.plans.recheck(ctx, k, p, m); err != nil {
		return nil, ResourceOperationSafeFailure("StorageBaselineChanged", "计划、策略或对象基线已变化，未执行变更，请重新生成计划")
	}
	if err = x.Emit(ctx, "storage_preflight_verified", "已重新核验目标身份、当前授权及动作策略"); err != nil {
		return nil, storageBeforeWriteFailure(err)
	}
	guard := func(ctx context.Context) error {
		if err := x.Check(ctx); err != nil {
			return err
		}
		return StorageRequireActionEnabled(ctx, e.plans.db, p.ClusterID, p.Action)
	}
	switch p.Action {
	case "pvc.create":
		var desired corev1.PersistentVolumeClaim
		if json.Unmarshal(m.Object, &desired) != nil {
			return nil, ResourceOperationSafeFailure("StoragePlanInvalid", "计划内容无效，未执行变更")
		}
		if err = guard(ctx); err != nil {
			return nil, storageBeforeWriteFailure(err)
		}
		created, err := k.CoreV1().PersistentVolumeClaims(p.Target.Namespace).Create(ctx, &desired, metav1.CreateOptions{FieldValidation: "Strict"})
		if err != nil {
			return nil, storageWriteFailure(err)
		}
		result := storageCreatedResult(p, StorageResourceRef(p.ClusterID, "PersistentVolumeClaim", created), string(created.Status.Phase), m.BindingMode)
		if err = x.Emit(ctx, "storage_object_created", "PVC 已创建；是否绑定及业务可用需按资源详情分别核验"); err != nil {
			return result, err
		}
		return result, nil
	case "storageclass.create":
		var desired storagev1.StorageClass
		if json.Unmarshal(m.Object, &desired) != nil {
			return nil, ResourceOperationSafeFailure("StoragePlanInvalid", "计划内容无效，未执行变更")
		}
		if err = guard(ctx); err != nil {
			return nil, storageBeforeWriteFailure(err)
		}
		created, err := k.StorageV1().StorageClasses().Create(ctx, &desired, metav1.CreateOptions{FieldValidation: "Strict"})
		if err != nil {
			return nil, storageWriteFailure(err)
		}
		result := storageCreatedResult(p, StorageResourceRef(p.ClusterID, "StorageClass", created), "", m.BindingMode)
		if err = x.Emit(ctx, "storage_object_created", "存储类已创建；平台未安装或部署供应器"); err != nil {
			return result, err
		}
		return result, nil
	case "pvc.expand":
		if err = guard(ctx); err != nil {
			return nil, storageBeforeWriteFailure(err)
		}
		updated, err := k.CoreV1().PersistentVolumeClaims(p.Target.Namespace).Patch(ctx, p.Target.Name, types.JSONPatchType, m.Patch, metav1.PatchOptions{FieldValidation: "Strict"})
		if err != nil {
			return nil, storageWriteFailure(err)
		}
		result, _ := json.Marshal(map[string]interface{}{"completionGoal": "capacity_reconciled", "stage": "request_submitted", "target": StorageResourceRef(p.ClusterID, "PersistentVolumeClaim", updated), "targetRequest": m.TargetCapacity, "runtimeVerified": false, "applicationVerified": false})
		if err = x.Emit(ctx, "storage_request_submitted", "扩容 request 已提交，正在等待控制器与节点的容量报告"); err != nil {
			return result, err
		}
		return e.waitExpansion(ctx, x, p, m, result)
	default:
		return e.plans.executeSnapshot(ctx, x, p, m, k, guard)
	}
}
func storageBeforeWriteFailure(err error) error {
	if errors.Is(err, ErrResourceOperationCancelled) {
		return ResourceOperationSafeFailure("Cancelled", "任务在外部变更前停止，没有执行回滚")
	}
	return ResourceOperationSafeFailure("StorageWriteGuardRejected", "当前授权、策略或执行租约不可核实，未执行变更")
}
func storageWriteFailure(err error) error {
	// A completed Kubernetes rejection is a known no-effect result. Transport
	// timeouts/5xx after sending a request are uncertain and keep the reservation.
	if apierrors.IsInvalid(err) || apierrors.IsBadRequest(err) || apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) || apierrors.IsAlreadyExists(err) || apierrors.IsConflict(err) || apierrors.IsNotFound(err) {
		return ResourceOperationSafeFailure("StorageWriteRejected", "Kubernetes 已拒绝本次变更，未写入资源；请重新预检查")
	}
	return err
}
func storageCreatedResult(p *model.StoragePlan, created model.ResourceRef, phase, binding string) json.RawMessage {
	raw, _ := json.Marshal(map[string]interface{}{"completionGoal": "object_created", "stage": "object_created", "createdRef": created, "phase": phase, "bindingMode": binding, "bindingVerified": false, "runtimeVerified": false, "applicationVerified": false})
	return raw
}
func storageExpansionState(pvc *corev1.PersistentVolumeClaim, target resource.Quantity) (bool, string) {
	requested := pvc.Spec.Resources.Requests[corev1.ResourceStorage]
	capacity := pvc.Status.Capacity[corev1.ResourceStorage]
	if requested.Cmp(target) < 0 {
		return false, "request_changed"
	}
	for _, condition := range pvc.Status.Conditions {
		if condition.Status != corev1.ConditionTrue {
			continue
		}
		if strings.Contains(strings.ToLower(string(condition.Type)), "error") || strings.Contains(strings.ToLower(string(condition.Type)), "failed") {
			return false, "resize_error"
		}
		if condition.Type == corev1.PersistentVolumeClaimFileSystemResizePending {
			return false, "waiting_node"
		}
		if condition.Type == corev1.PersistentVolumeClaimResizing {
			return false, "waiting_controller"
		}
	}
	if allocated := pvc.Status.AllocatedResourceStatuses[corev1.ResourceStorage]; allocated != "" {
		return false, "waiting_resize_status"
	}
	if capacity.Cmp(target) < 0 {
		return false, "waiting_controller"
	}
	return true, "capacity_reconciled"
}
func (e *storageOperationExecutor) waitExpansion(ctx context.Context, x *ResourceOperationExecution, p *model.StoragePlan, m storagePlanMaterial, lastResult json.RawMessage) (json.RawMessage, error) {
	target := resource.MustParse(m.TargetCapacity)
	lastStage := ""
	timer := time.NewTicker(e.plans.pollInterval)
	defer timer.Stop()
	for {
		if err := x.Check(ctx); err != nil {
			return lastResult, err
		}
		cfg, err := e.plans.config(ctx, p.ActorID, p.ClusterID)
		if err != nil {
			return lastResult, err
		}
		k, err := kubernetes.NewForConfig(StorageReadConfig(ctx, cfg))
		if err != nil {
			return lastResult, err
		}
		pvc, err := k.CoreV1().PersistentVolumeClaims(p.Target.Namespace).Get(ctx, p.Target.Name, metav1.GetOptions{})
		if err != nil {
			return lastResult, err
		}
		if string(pvc.UID) != p.Target.UID {
			return lastResult, ErrStorageResourceReplaced
		}
		done, stage := storageExpansionState(pvc, target)
		lastResult, _ = json.Marshal(map[string]interface{}{"completionGoal": "capacity_reconciled", "stage": stage, "target": StorageResourceRef(p.ClusterID, "PersistentVolumeClaim", pvc), "targetRequest": m.TargetCapacity, "reportedCapacityBytes": quantityString(pvc.Status.Capacity[corev1.ResourceStorage]), "runtimeVerified": false, "applicationVerified": false})
		if stage == "resize_error" || stage == "request_changed" {
			return lastResult, ErrStoragePlanRejected
		}
		if stage != lastStage {
			message := map[string]string{"waiting_node": "控制器已处理请求，等待节点文件系统扩容；平台不会创建临时挂载 Pod", "waiting_controller": "等待控制器报告目标容量", "waiting_resize_status": "驱动仍报告扩容处理状态", "capacity_reconciled": "Kubernetes 报告容量已达标；运行时文件系统和应用使用仍需分别核验"}[stage]
			if err = x.Emit(ctx, "storage_"+stage, message); err != nil {
				return lastResult, err
			}
			lastStage = stage
		}
		if done {
			return lastResult, nil
		}
		select {
		case <-ctx.Done():
			return lastResult, ctx.Err()
		case <-timer.C:
		}
	}
}
