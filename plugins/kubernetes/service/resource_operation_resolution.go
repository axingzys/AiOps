package service

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// This is an explicit human attestation, not an automatically verified live
// reconciliation. Only structured object identity is recorded, never pasted
// kubectl output. Releasing a reservation does not declare success or undo work.
type ResourceOperationResolutionRequest struct {
	Acknowledgement         string `json:"acknowledgement"`
	ExecutionStopped        bool   `json:"executionStopped"`
	ExpectedTargetUID       string `json:"expectedTargetUID"`
	ObservedUID             string `json:"observedUID"`
	ObservedResourceVersion string `json:"observedResourceVersion"`
	ResourceAbsent          bool   `json:"resourceAbsent"`
}

func validResolutionIdentity(value string) bool {
	if len(value) == 0 || len(value) > 128 {
		return false
	}
	for _, c := range value {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == ':') {
			return false
		}
	}
	return true
}

func validateResourceResolution(op *model.ResourceOperation, req ResourceOperationResolutionRequest) error {
	if req.Acknowledgement != "I_VERIFIED_EXTERNAL_STATE" || !req.ExecutionStopped || req.ExpectedTargetUID != op.Target.UID {
		return ErrResourceOperationInvalid
	}
	if req.ResourceAbsent {
		if req.ObservedUID != "" || req.ObservedResourceVersion != "" {
			return ErrResourceOperationInvalid
		}
	} else if !validResolutionIdentity(req.ObservedUID) || !validResolutionIdentity(req.ObservedResourceVersion) {
		return ErrResourceOperationInvalid
	}
	return nil
}

func (s *ResourceOperationService) Resolve(ctx context.Context, actorID uint, id string, req ResourceOperationResolutionRequest) (*model.ResourceOperation, error) {
	admin, err := resolveActivePlatformAdmin(ctx, s.db, actorID)
	if err != nil {
		return nil, err
	}
	var op model.ResourceOperation
	query := s.db.WithContext(ctx).Where("id = ?", id)
	if !admin {
		query = query.Where("actor_id = ?", actorID)
	}
	if err := query.First(&op).Error; err != nil {
		return nil, err
	}
	if !admin {
		if err := NewClusterAccessService(s.db).Check(ctx, uint64(op.Target.ClusterID), actorID, ClusterGovernanceManage); err != nil {
			return nil, err
		}
	}
	if err := validateResourceResolution(&op, req); err != nil {
		return nil, err
	}
	if op.Status != model.ResourceOperationNeedsAttention {
		return nil, ErrResourceOperationNotUncertain
	}
	if strings.HasPrefix(op.Kind, "storage.") {
		if s.storagePlans == nil {
			return nil, ErrStorageWriteDisabled
		}
		current, e := s.storagePlans.VerificationContext(ctx, actorID, op.Target.ClusterID, id)
		if e != nil {
			return nil, e
		}
		if current.ResourceAbsent != req.ResourceAbsent || !req.ResourceAbsent && (current.LiveRef == nil || current.LiveRef.UID != req.ObservedUID || current.LiveRef.ResourceVersion != req.ObservedResourceVersion) {
			return nil, ErrResourceOperationConflict
		}
	}
	proof, _ := json.Marshal(req)
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", op.ID).First(&op).Error; err != nil {
			return err
		}
		if op.Status != model.ResourceOperationNeedsAttention {
			return ErrResourceOperationNotUncertain
		}
		if op.ResolvedAt != nil {
			return nil
		}
		if s.storagePlans != nil {
			if err := s.storagePlans.resolveSnapshotCoordination(tx, &op); err != nil {
				return err
			}
		}
		now := time.Now().UTC()
		op.ResolvedAt = &now
		op.ResolvedBy = actorID
		op.Resolution = proof
		if err := tx.Model(&op).Updates(map[string]any{"resolved_at": now, "resolved_by": actorID, "resolution": proof}).Error; err != nil {
			return err
		}
		if err := tx.Where("target_key = ? AND operation_id = ?", op.TargetKey, op.ID).Delete(&model.ResourceOperationLock{}).Error; err != nil {
			return err
		}
		return appendResourceOperationEvent(tx, &op, "resolved", "已声明人工核实外部资源并解除目标占用；原任务仍为待核实，不代表成功或回滚")
	})
	if actorID != op.ActorID {
		op.Result = nil
		op.ActorID = 0
		op.ErrorMessage = ""
		op.Resolution = nil
	}
	return &op, err
}
