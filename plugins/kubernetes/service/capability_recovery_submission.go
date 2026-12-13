// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/lifecycle"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrCapabilityRecoverySubmissionInvalid = errors.New("capability recovery submission is invalid")

type CapabilityRecoverySubmissionService struct {
	base exceptionalCapabilityOperationSubmission
}

func NewCapabilityRecoverySubmissionService(
	db *gorm.DB,
	preflights *CapabilityPreflightService,
	gate CapabilityOperationSubmissionGate,
) (*CapabilityRecoverySubmissionService, error) {
	base, err := newExceptionalCapabilityOperationSubmission(db, preflights, gate)
	if err != nil {
		return nil, err
	}
	return &CapabilityRecoverySubmissionService{base: base}, nil
}

func newCapabilityRecoverySubmissionServiceForTest(
	db *gorm.DB,
	preflights capabilityOperationPreflightBindingProvider,
	gate CapabilityOperationSubmissionGate,
) (*CapabilityRecoverySubmissionService, error) {
	base, err := newExceptionalCapabilityOperationSubmission(db, preflights, gate)
	if err != nil {
		return nil, err
	}
	return &CapabilityRecoverySubmissionService{base: base}, nil
}

// Submit is the API-facing recovery entrypoint. It does not create or accept a
// synthetic Recovery Hold: the hold and its Failed(RECOVERY_REQUIRED) source
// must already have been written by the Worker. The signed preflight is then
// consumed while the resolution Operation and hold reservation are committed.
func (service *CapabilityRecoverySubmissionService) Submit(
	ctx context.Context,
	request CapabilityOperationSubmissionRequest,
) (CapabilityOperationSubmissionResult, error) {
	if service == nil {
		return CapabilityOperationSubmissionResult{}, errors.New("capability recovery submission service is unavailable")
	}
	mutation, binding, err := service.base.resolve(ctx, request, capability.ActionInstallationResolveRecovery)
	if err != nil {
		return CapabilityOperationSubmissionResult{}, err
	}
	spec, err := decodeCapabilityRecoverySubmissionSpec(mutation.ActionSpecJSON, binding.ReleaseName)
	if err != nil {
		return CapabilityOperationSubmissionResult{}, err
	}

	var installation model.Installation
	var operationRow model.Operation
	var replayed bool
	err = service.base.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var submitErr error
		installation, operationRow, replayed, submitErr = submitCapabilityRecoveryTransaction(
			tx, mutation, binding, spec,
		)
		return submitErr
	})
	if err != nil {
		return CapabilityOperationSubmissionResult{}, err
	}
	return exceptionalCapabilityOperationResult(installation, operationRow, replayed), nil
}

func submitCapabilityRecoveryTransaction(
	tx *gorm.DB,
	mutation capabilityOperationSubmissionMutation,
	binding CapabilityPreflightExecutionBinding,
	spec lifecycle.InstallationRecoveryActionSpec,
) (model.Installation, model.Operation, bool, error) {
	if tx == nil || !operationTransactionActive(tx) {
		return model.Installation{}, model.Operation{}, false, ErrCapabilityRecoverySubmissionInvalid
	}
	request := mutation.Request
	scopeKey := capabilityOperationOwnershipKey(request.ClusterID, binding.Namespace, binding.ReleaseName)
	now, err := capabilityOperationDatabaseTime(tx)
	if err != nil {
		return model.Installation{}, model.Operation{}, false, err
	}

	ownership, err := lockExceptionalCapabilityOwnership(tx, scopeKey)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return model.Installation{}, model.Operation{}, false, ErrCapabilityOperationSubmissionOwnershipConflict
		}
		return model.Installation{}, model.Operation{}, false, err
	}
	existing, existingErr := lockExceptionalCapabilityOperation(tx, request.ActorID, scopeKey, request.IdempotencyKey)
	if existingErr != nil && !errors.Is(existingErr, gorm.ErrRecordNotFound) {
		return model.Installation{}, model.Operation{}, false, existingErr
	}
	existingOperation := existingErr == nil
	if !existingOperation {
		if err := lockExceptionalActiveOperation(tx, scopeKey); err != nil {
			return model.Installation{}, model.Operation{}, false, err
		}
	}

	storeTX := &gormCapabilityOperationSubmissionTx{db: tx}
	installation, err := storeTX.LockInstallationByUID(request.ClusterID, request.InstallationUID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return model.Installation{}, model.Operation{}, false, ErrCapabilityOperationSubmissionInstallationNotFound
		}
		return model.Installation{}, model.Operation{}, false, err
	}
	if installation.OwnershipKey != scopeKey || installation.Namespace != binding.Namespace ||
		installation.ReleaseName != binding.ReleaseName || installation.UID != binding.InstallationUID {
		return model.Installation{}, model.Operation{}, false, ErrCapabilityOperationSubmissionOwnershipConflict
	}
	receipt, err := storeTX.LockPreflight(binding.PreflightUID, request.ClusterID, request.ActorID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return model.Installation{}, model.Operation{}, false, ErrCapabilityPreflightNotFound
		}
		return model.Installation{}, model.Operation{}, false, err
	}
	if err := validateLockedCapabilityPreflightBinding(receipt, binding, mutation); err != nil {
		return model.Installation{}, model.Operation{}, false, err
	}
	target, err := parseCapabilityOperationSubmissionTarget(receipt)
	if err != nil || target.Namespace != binding.Namespace || target.ReleaseName != binding.ReleaseName ||
		target.InstallationUID != installation.UID || !capabilityOperationActionSpecBound(mutation.ActionSpecJSON, receipt.TargetJSON) {
		return model.Installation{}, model.Operation{}, false, ErrCapabilityOperationSubmissionPreflightMismatch
	}

	if existingOperation {
		if ownership.Owner != model.EngineOwnerNew || ownership.OwnershipEpoch != binding.OwnershipEpoch ||
			existing.OwnershipEpoch != binding.OwnershipEpoch || installation.Generation != existing.DesiredGeneration {
			return model.Installation{}, model.Operation{}, false, ErrCapabilityOperationSubmissionIdempotencyConflict
		}
		if err := validateCapabilityOperationIdempotentReplay(existing, receipt, mutation, binding, target, installation, true); err != nil {
			return model.Installation{}, model.Operation{}, false, err
		}
		return installation, existing, true, nil
	}

	if !now.Before(receipt.ExpiresAt.UTC()) {
		return model.Installation{}, model.Operation{}, false, ErrCapabilityPreflightExpired
	}
	if ownership.Owner != model.EngineOwnerNew || ownership.OwnershipEpoch != binding.OwnershipEpoch ||
		target.OwnershipEpoch != binding.OwnershipEpoch || installation.ManagementMode == model.InstallationManagementModeDetached ||
		installation.Generation != receipt.BaseGeneration || receipt.InstallationID == nil || *receipt.InstallationID != installation.ID ||
		receipt.RenderContextHash != request.Body.RequestHash {
		return model.Installation{}, model.Operation{}, false, ErrCapabilityOperationSubmissionPreflightMismatch
	}
	if (installation.CurrentRevisionID == nil) != (receipt.BaseRevisionID == nil) ||
		(installation.CurrentRevisionID != nil && *installation.CurrentRevisionID != *receipt.BaseRevisionID) {
		return model.Installation{}, model.Operation{}, false, ErrCapabilityOperationSubmissionPreconditionFailed
	}
	if err := validateCapabilityOperationCAS(mutation, receipt, installation, true); err != nil {
		return model.Installation{}, model.Operation{}, false, err
	}
	if err := validateCapabilityOperationRiskApprovals(receipt.ResultJSON, receipt.RiskSetHash, mutation.RiskApprovals, true); err != nil {
		return model.Installation{}, model.Operation{}, false, err
	}
	version, packageRecord, err := storeTX.LockPackageVersion(receipt.PackageVersionID)
	if err != nil || version.PackageID != packageRecord.ID || packageRecord.PackageKey != binding.PackageKey ||
		version.ArtifactDigest != receipt.ArtifactDigest || installation.PackageID != packageRecord.ID {
		return model.Installation{}, model.Operation{}, false, ErrCapabilityOperationSubmissionPreflightMismatch
	}

	var hold model.RecoveryHold
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("scope_key = ?", scopeKey).Take(&hold).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return model.Installation{}, model.Operation{}, false, ErrCapabilityOperationSubmissionRecoveryRequired
		}
		return model.Installation{}, model.Operation{}, false, err
	}
	if hold.Status != model.RecoveryHoldStatusActive || hold.Generation != spec.HoldGeneration || hold.ReleasedAt != nil ||
		hold.ResolutionOperationID != nil || hold.ReasonCode != "RECOVERY_REQUIRED" || hold.SourceOperationID == 0 {
		return model.Installation{}, model.Operation{}, false, ErrCapabilityOperationSubmissionRecoveryRequired
	}
	var source model.Operation
	if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Where("id = ?", hold.SourceOperationID).Take(&source).Error; err != nil {
		return model.Installation{}, model.Operation{}, false, err
	}
	if source.ScopeKey != scopeKey || source.TargetType != "installation" || source.TargetUID != installation.UID ||
		source.ClusterID == nil || *source.ClusterID != request.ClusterID || source.OwnershipEpoch != ownership.OwnershipEpoch ||
		source.DesiredGeneration != receipt.BaseGeneration || source.Status != model.OperationStatusFailed ||
		source.ErrorCode == nil || *source.ErrorCode != "RECOVERY_REQUIRED" {
		return model.Installation{}, model.Operation{}, false, ErrCapabilityOperationSubmissionRecoveryRequired
	}
	if spec.Strategy == lifecycle.InstallationRecoveryReconcileToRevision {
		revision, err := storeTX.LockInstallationRevisionByUID(installation.ID, spec.TargetRevisionID)
		if err != nil || revision.InstallationID != installation.ID || revision.PackageVersionID != version.ID ||
			revision.ArtifactDigest != receipt.ArtifactDigest {
			return model.Installation{}, model.Operation{}, false, ErrCapabilityOperationSubmissionPreconditionFailed
		}
	}

	baseGeneration := installation.Generation
	installation.Generation = baseGeneration + 1
	installation.DesiredPackageVersionID = &version.ID
	installation.LifecycleStatus = model.InstallationLifecycleStatusPending
	installation.SyncStatus = "Pending"
	installation.HealthStatus = "Unknown"
	installation.UpdatedBy = request.ActorID
	installation.UpdatedAt = now
	updated := tx.Model(&model.Installation{}).
		Where("id = ? AND generation = ? AND ownership_key = ? AND management_mode <> ?",
			installation.ID, baseGeneration, scopeKey, model.InstallationManagementModeDetached).
		Updates(map[string]any{
			"desired_package_version_id": version.ID, "generation": installation.Generation,
			"lifecycle_status": installation.LifecycleStatus, "sync_status": installation.SyncStatus,
			"health_status": installation.HealthStatus, "updated_by": request.ActorID, "updated_at": now,
		})
	if updated.Error != nil {
		return model.Installation{}, model.Operation{}, false, updated.Error
	}
	if updated.RowsAffected != 1 {
		return model.Installation{}, model.Operation{}, false, ErrCapabilityOperationSubmissionPreconditionFailed
	}

	operationRow, err := buildCapabilityOperationSubmissionRecords(mutation, receipt, installation, ownership, now)
	if err != nil {
		return model.Installation{}, model.Operation{}, false, err
	}
	if err := storeTX.CreateOperation(&operationRow); err != nil {
		return model.Installation{}, model.Operation{}, false, err
	}
	reserved := tx.Model(&model.RecoveryHold{}).
		Where("scope_key = ? AND status = ? AND generation = ? AND source_operation_id = ? AND resolution_operation_id IS NULL",
			scopeKey, model.RecoveryHoldStatusActive, spec.HoldGeneration, source.ID).
		Updates(map[string]any{"resolution_operation_id": operationRow.ID, "updated_at": now})
	if reserved.Error != nil {
		return model.Installation{}, model.Operation{}, false, reserved.Error
	}
	if reserved.RowsAffected != 1 {
		return model.Installation{}, model.Operation{}, false, ErrCapabilityOperationSubmissionRecoveryRequired
	}
	event, outbox, err := buildCapabilityOperationSubmissionEventAndOutbox(operationRow, packageRecord.PackageKey, request, now)
	if err != nil {
		return model.Installation{}, model.Operation{}, false, err
	}
	if err := storeTX.CreateOperationEvent(&event); err != nil {
		return model.Installation{}, model.Operation{}, false, err
	}
	if err := storeTX.CreateAuditOutbox(&outbox); err != nil {
		return model.Installation{}, model.Operation{}, false, err
	}
	if err := storeTX.ConsumePreflight(receipt.ID, operationRow.ID, now); err != nil {
		return model.Installation{}, model.Operation{}, false, err
	}
	return installation, operationRow, false, nil
}

func decodeCapabilityRecoverySubmissionSpec(raw, releaseName string) (lifecycle.InstallationRecoveryActionSpec, error) {
	var spec lifecycle.InstallationRecoveryActionSpec
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&spec); err != nil {
		return lifecycle.InstallationRecoveryActionSpec{}, ErrCapabilityRecoverySubmissionInvalid
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return lifecycle.InstallationRecoveryActionSpec{}, ErrCapabilityRecoverySubmissionInvalid
	}
	if spec.ObserveReportID != strings.ToUpper(strings.TrimSpace(spec.ObserveReportID)) ||
		spec.TargetRevisionID != strings.ToUpper(strings.TrimSpace(spec.TargetRevisionID)) ||
		spec.ConfirmedReleaseName != strings.TrimSpace(spec.ConfirmedReleaseName) || spec.Reason != strings.TrimSpace(spec.Reason) ||
		spec.Ticket != strings.TrimSpace(spec.Ticket) ||
		(spec.Ticket != "" && (!capabilityOperationSubmissionSafeMetadata.MatchString(spec.Ticket) || len(spec.Ticket) > 120)) {
		return lifecycle.InstallationRecoveryActionSpec{}, ErrCapabilityRecoverySubmissionInvalid
	}
	if err := lifecycle.ValidateInstallationRecoveryActionSpec(spec, releaseName); err != nil {
		return lifecycle.InstallationRecoveryActionSpec{}, ErrCapabilityRecoverySubmissionInvalid
	}
	return spec, nil
}

func CapabilityRecoverySubmissionErrorCode(err error) string {
	if errors.Is(err, ErrCapabilityRecoverySubmissionInvalid) {
		return "INVALID_RECOVERY_SUBMISSION"
	}
	return CapabilityOperationSubmissionErrorCode(err)
}
