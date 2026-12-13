package service

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

var ErrStorageSnapshotInUse = errors.New("源快照正在被平台操作使用或删除，当前动作不可提交")

func storageSnapshotSourceKey(ref model.ResourceRef) string {
	return operationDigest([]interface{}{ref.ClusterID, ref.UID})
}
func storageLockSnapshotFence(tx *gorm.DB, ref model.ResourceRef) (*model.StorageSnapshotFence, error) {
	row := model.StorageSnapshotFence{SourceKey: storageSnapshotSourceKey(ref)}
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
		return nil, err
	}
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("source_key = ?", row.SourceKey).First(&row).Error; err != nil {
		return nil, err
	}
	return &row, nil
}
func (s *StoragePlanService) coordinateSnapshotSubmission(tx *gorm.DB, op *model.ResourceOperation, p *model.StoragePlan, m storagePlanMaterial) error {
	if p.Action != "snapshot.restore" && p.Action != "snapshot.delete" {
		return nil
	}
	ref := p.Target
	if p.Action == "snapshot.restore" {
		if m.Request.Source == nil {
			return ErrStoragePlanRejected
		}
		ref = *m.Request.Source
	}
	fence, e := storageLockSnapshotFence(tx, ref)
	if e != nil {
		return e
	}
	if fence.DeleteOperationID != "" {
		return ErrStorageSnapshotInUse
	}
	if p.Action == "snapshot.restore" {
		return tx.Create(&model.StorageSnapshotUse{OperationID: op.ID, ActorID: p.ActorID, SourceKey: fence.SourceKey, Source: ref, Target: p.Target, State: "held"}).Error
	}
	var count int64
	if e = tx.Model(&model.StorageSnapshotUse{}).Where("source_key = ? AND released_at IS NULL", fence.SourceKey).Count(&count).Error; e != nil {
		return e
	}
	if count > 0 {
		return ErrStorageSnapshotInUse
	}
	return tx.Model(fence).Update("delete_operation_id", op.ID).Error
}
func (s *StoragePlanService) snapshotDeleteAvailable(ctx context.Context, ref model.ResourceRef) error {
	var count int64
	err := s.db.WithContext(ctx).Model(&model.StorageSnapshotUse{}).Where("source_key = ? AND released_at IS NULL", storageSnapshotSourceKey(ref)).Count(&count).Error
	if err != nil {
		return err
	}
	if count > 0 {
		return ErrStorageSnapshotInUse
	}
	return nil
}
func (s *StoragePlanService) verifySnapshotDeleteIntent(ctx context.Context, ref model.ResourceRef, operation string) error {
	var fence model.StorageSnapshotFence
	if err := s.db.WithContext(ctx).Where("source_key = ?", storageSnapshotSourceKey(ref)).First(&fence).Error; err != nil {
		return err
	}
	if fence.DeleteOperationID != operation {
		return ErrStorageSnapshotInUse
	}
	return s.snapshotDeleteAvailable(ctx, ref)
}

// Called in the operation finish/cancel transaction. Known no-effect failures
// release source intentions; object_created restore success deliberately does not.
func (s *StoragePlanService) finishSnapshotCoordination(tx *gorm.DB, op *model.ResourceOperation, status string, result json.RawMessage) error {
	if op.Kind == "storage.snapshot.delete" && status != model.ResourceOperationNeedsAttention {
		fence, e := storageLockSnapshotFence(tx, op.Target)
		if e != nil {
			return e
		}
		return tx.Model(fence).Where("delete_operation_id = ?", op.ID).Update("delete_operation_id", "").Error
	}
	if op.Kind != "storage.snapshot.restore" {
		return nil
	}
	var use model.StorageSnapshotUse
	e := tx.Where("operation_id = ?", op.ID).First(&use).Error
	if errors.Is(e, gorm.ErrRecordNotFound) {
		return nil
	}
	if e != nil {
		return e
	}
	if _, e = storageLockSnapshotFence(tx, use.Source); e != nil {
		return e
	}
	var output struct {
		CreatedRef model.ResourceRef `json:"createdRef"`
	}
	_ = json.Unmarshal(result, &output)
	if output.CreatedRef.UID != "" {
		if output.CreatedRef.ClusterID != use.Target.ClusterID || output.CreatedRef.Name != use.Target.Name || output.CreatedRef.Namespace != use.Target.Namespace || output.CreatedRef.Kind != "PersistentVolumeClaim" {
			return ErrStoragePlanRejected
		}
		if e = tx.Model(&use).Updates(&model.StorageSnapshotUse{Target: output.CreatedRef}).Error; e != nil {
			return e
		}
	}
	if status == model.ResourceOperationFailed || status == model.ResourceOperationCancelled {
		return tx.Model(&use).Where("released_at IS NULL").Updates(map[string]interface{}{"state": "released", "released_at": time.Now().UTC(), "evidence_code": "no_external_mutation"}).Error
	}
	return nil
}
func (s *StoragePlanService) resolveSnapshotCoordination(tx *gorm.DB, op *model.ResourceOperation) error {
	if op.Kind == "storage.snapshot.delete" {
		return s.finishSnapshotCoordination(tx, op, model.ResourceOperationFailed, nil)
	}
	return nil
}

// A restore reference in an old PVC spec is not a permanent dependency. Release
// only after fresh UID, plan marker, dataSource and CSI binding are all proven.
func (s *StoragePlanService) reconcileSnapshotUse(ctx context.Context, use model.StorageSnapshotUse) (bool, error) {
	_ = s.db.WithContext(ctx).Model(&model.StorageSnapshotUse{}).Where("operation_id = ?", use.OperationID).Update("last_checked_at", time.Now().UTC()).Error
	cfg, e := s.config(ctx, use.ActorID, use.Source.ClusterID)
	if e != nil {
		return false, e
	}
	k, e := kubernetes.NewForConfig(StorageReadConfig(ctx, cfg))
	if e != nil {
		return false, e
	}
	var op model.ResourceOperation
	if e = s.db.WithContext(ctx).Where("id = ? AND actor_id = ?", use.OperationID, use.ActorID).First(&op).Error; e != nil {
		return false, e
	}
	if op.Status != model.ResourceOperationSucceeded || use.Target.UID == "" {
		return false, nil
	}
	payload, e := storageOperationPayload(op.Payload)
	if e != nil {
		return false, e
	}
	p, m, e := s.load(ctx, use.ActorID, use.Source.ClusterID, payload.PlanID, payload.Hash)
	if e != nil {
		return false, e
	}
	if m.SourceContent == nil {
		return false, ErrStoragePlanRejected
	}
	pvc, e := k.CoreV1().PersistentVolumeClaims(use.Target.Namespace).Get(ctx, use.Target.Name, metav1.GetOptions{})
	if e != nil {
		return false, e
	}
	source := pvc.Spec.DataSource
	if string(pvc.UID) != use.Target.UID || pvc.Annotations["opshub.ydcloud.com/storage-plan"] != p.ID || pvc.DeletionTimestamp != nil || pvc.Status.Phase != corev1.ClaimBound || source == nil || source.APIGroup == nil || *source.APIGroup != "snapshot.storage.k8s.io" || source.Kind != "VolumeSnapshot" || source.Name != use.Source.Name {
		return false, nil
	}
	snapshot, e := storageGetSnapshotObject(ctx, k, use.Source)
	if e != nil {
		return false, e
	}
	if string(snapshot.GetUID()) != use.Source.UID || !snapBool(snapshot, "status", "readyToUse") {
		return false, ErrStorageResourceReplaced
	}
	content, e := storageBoundSnapshotContent(ctx, k, use.Source.ClusterID, snapshot)
	if e != nil {
		return false, e
	}
	if string(content.GetUID()) != m.SourceContent.UID || snapString(content, "spec", "driver") != m.Driver {
		return false, ErrStoragePlanRejected
	}
	pv, e := k.CoreV1().PersistentVolumes().Get(ctx, pvc.Spec.VolumeName, metav1.GetOptions{})
	if e != nil {
		return false, e
	}
	if !storageWorkbenchV2BindingMatches(pvc, pv) || pv.Spec.CSI == nil || pv.Spec.CSI.Driver != m.Driver {
		return false, nil
	}
	if e = VerifyStorageResourceUID(ctx, k, use.Target); e != nil {
		return false, e
	}
	if e = VerifyStorageResourceUID(ctx, k, use.Source); e != nil {
		return false, e
	}
	e = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, e := storageLockSnapshotFence(tx, use.Source); e != nil {
			return e
		}
		return tx.Model(&model.StorageSnapshotUse{}).Where("operation_id = ? AND released_at IS NULL", use.OperationID).Updates(map[string]interface{}{"state": "released", "released_at": time.Now().UTC(), "evidence_code": "target_uid_csi_restore_bound"}).Error
	})
	return e == nil, e
}
func (s *StoragePlanService) reconcileSnapshotUses(ctx context.Context) {
	var uses []model.StorageSnapshotUse
	if s.db.WithContext(ctx).Where("released_at IS NULL").Order("last_checked_at ASC, created_at ASC").Limit(10).Find(&uses).Error != nil {
		return
	}
	for _, use := range uses {
		if ctx.Err() != nil {
			return
		}
		_, _ = s.reconcileSnapshotUse(ctx, use)
	}
}

type StorageSnapshotUseStatus struct {
	OperationID  string            `json:"operationId"`
	Source       model.ResourceRef `json:"source"`
	Target       model.ResourceRef `json:"target"`
	State        string            `json:"state"`
	EvidenceCode string            `json:"evidenceCode,omitempty"`
}

func (s *StoragePlanService) ReconcileOwnSnapshotUse(ctx context.Context, actor, cluster uint, id string) (*StorageSnapshotUseStatus, error) {
	var use model.StorageSnapshotUse
	if e := s.db.WithContext(ctx).Where("operation_id = ? AND actor_id = ?", id, actor).First(&use).Error; e != nil {
		return nil, e
	}
	if use.Source.ClusterID != cluster {
		return nil, ErrClusterAccessDenied
	}
	if _, e := s.operations.Get(ctx, actor, id); e != nil {
		return nil, e
	}
	if use.ReleasedAt == nil {
		_, e := s.reconcileSnapshotUse(ctx, use)
		if e != nil {
			return nil, e
		}
		use = model.StorageSnapshotUse{}
		if e = s.db.WithContext(ctx).Where("operation_id = ? AND actor_id = ?", id, actor).First(&use).Error; e != nil {
			return nil, e
		}
	}
	return &StorageSnapshotUseStatus{use.OperationID, use.Source, use.Target, use.State, use.EvidenceCode}, nil
}

// Separate from resolving the target lock. An administrator must explicitly
// attest that this restore no longer needs the source snapshot; active tasks
// cannot be manually released even with an attestation.
func (s *StoragePlanService) ReleaseSnapshotUse(ctx context.Context, actor, cluster uint, id string, req ResourceOperationResolutionRequest) error {
	current, e := s.VerificationContext(ctx, actor, cluster, id)
	if e != nil {
		return e
	}
	if current.Kind != "storage.snapshot.restore" || current.Status == model.ResourceOperationPending || current.Status == model.ResourceOperationRunning || !req.ExecutionStopped || req.Acknowledgement != "I_VERIFIED_RESTORE_DEPENDENCY_RESOLVED" || current.Target.UID != req.ExpectedTargetUID || current.ResourceAbsent != req.ResourceAbsent || !req.ResourceAbsent && (current.LiveRef == nil || current.LiveRef.UID != req.ObservedUID || current.LiveRef.ResourceVersion != req.ObservedResourceVersion) {
		return ErrResourceOperationInvalid
	}
	var use model.StorageSnapshotUse
	if e = s.db.WithContext(ctx).Where("operation_id = ?", id).First(&use).Error; e != nil {
		return e
	}
	cfg, e := s.config(ctx, actor, cluster)
	if e != nil {
		return e
	}
	k, e := kubernetes.NewForConfig(cfg)
	if e != nil {
		return e
	}
	if e = storageSSAR(ctx, k, use.Source, "get"); e != nil {
		return e
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, e := storageLockSnapshotFence(tx, use.Source); e != nil {
			return e
		}
		var op model.ResourceOperation
		if e := tx.Where("id = ?", id).First(&op).Error; e != nil {
			return e
		}
		if op.Status == model.ResourceOperationPending || op.Status == model.ResourceOperationRunning {
			return ErrResourceOperationConflict
		}
		return tx.Model(&use).Where("released_at IS NULL").Updates(map[string]interface{}{"state": "released", "released_at": time.Now().UTC(), "released_by": actor, "evidence_code": "administrator_external_dependency_verified"}).Error
	})
}
