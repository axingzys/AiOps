// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package lifecycle

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/operation"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type InstallationRecoveryStrategy string

const (
	InstallationRecoveryAcceptObserved      InstallationRecoveryStrategy = "acceptObserved"
	InstallationRecoveryReconcileToRevision InstallationRecoveryStrategy = "reconcileToRevision"
	InstallationRecoveryDetach              InstallationRecoveryStrategy = "detach"
)

var (
	errInstallationRecoveryEvidenceInvalid = errors.New("installation recovery evidence is invalid")
	errInstallationRecoveryOutcomeUnknown  = errors.New("installation recovery outcome is unknown")
)

// InstallationRecoveryActionSpec is persisted in the signed preflight and the
// immutable Operation command. holdGeneration makes an old recovery wizard
// unusable after any later uncertainty refreshes the hold.
type InstallationRecoveryActionSpec struct {
	Strategy             InstallationRecoveryStrategy `json:"strategy"`
	HoldGeneration       uint64                       `json:"holdGeneration"`
	ObserveReportID      string                       `json:"observeReportId"`
	TargetRevisionID     string                       `json:"targetRevisionId,omitempty"`
	ConfirmedReleaseName string                       `json:"confirmedReleaseName,omitempty"`
	Reason               string                       `json:"reason,omitempty"`
	Ticket               string                       `json:"ticket,omitempty"`
	FailurePolicy        json.RawMessage              `json:"failurePolicy,omitempty"`
}

type installationRecoveryEvidence struct {
	Operation       model.Operation
	Installation    model.Installation
	Ownership       model.EngineOwnership
	Hold            model.RecoveryHold
	SourceOperation model.Operation
	Preflight       model.Preflight
	Spec            InstallationRecoveryActionSpec
}

type installationRecoveryEvidenceStore interface {
	LoadInstallationRecovery(context.Context, model.Operation) (installationRecoveryEvidence, error)
}

// InstallationRecoveryObservation contains only the durable state that an
// isolated, target-bound observer positively confirmed. Unknown observations
// must return Confirmed=false and can never release the hold.
type InstallationRecoveryObservation struct {
	Confirmed   bool
	RevisionUID string
	Health      string
	Sync        string
}

type InstallationRecoveryObservationRequest struct {
	ClusterID          uint64
	InstallationUID    string
	Namespace          string
	ReleaseName        string
	OwnershipEpoch     uint64
	ObserveReportID    string
	TargetRevisionID   string
	SourceOperationUID string
}

// InstallationRecoveryObserver must be bound to the exact signed kind target
// consumed by the Worker. It performs read-only live observation; it may not
// infer success from a timeout or missing response.
type InstallationRecoveryObserver interface {
	ObserveInstallationRecovery(
		context.Context,
		operation.ExecutionGuard,
		model.Operation,
		InstallationRecoveryObservationRequest,
	) (InstallationRecoveryObservation, error)
	VerifyIsolatedKindTargetBinding(*operation.IsolatedKindTargetGate) error
}

type installationRecoveryTargetVerifier interface {
	Verify(context.Context, model.Operation) error
	VerifyBinding(*operation.IsolatedKindTargetGate) error
}

type sealedInstallationRecoveryTargetVerifier struct {
	target *operation.IsolatedKindTargetGate
}

func (verifier sealedInstallationRecoveryTargetVerifier) Verify(ctx context.Context, durable model.Operation) error {
	if verifier.target == nil || durable.ClusterID == nil || *durable.ClusterID == 0 {
		return operation.ErrIsolatedKindTargetNotTrusted
	}
	claims, err := verifier.target.VerifiedClaims(ctx)
	if err != nil || claims.TargetProvider != operation.IsolatedKindTargetProvider || claims.ClusterID != *durable.ClusterID {
		if err == nil {
			err = operation.ErrIsolatedKindTargetNotTrusted
		}
		return err
	}
	return nil
}

func (verifier sealedInstallationRecoveryTargetVerifier) VerifyBinding(target *operation.IsolatedKindTargetGate) error {
	if verifier.target == nil || target == nil || verifier.target != target {
		return operation.ErrIsolatedKindTargetNotTrusted
	}
	return nil
}

// InstallationRecoveryExecutor is deliberately separate from Helm execution:
// resolveRecovery is a domain decision, not an alias for helm upgrade. detach
// is DB-only; acceptObserved requires positive target-bound observation; and
// reconcileToRevision remains fail-closed until a dedicated verified driver is
// injected rather than silently selecting a Helm command.
type InstallationRecoveryExecutor struct {
	store    installationRecoveryEvidenceStore
	observer InstallationRecoveryObserver
	target   installationRecoveryTargetVerifier
}

var _ operation.IsolatedKindTargetBoundExecutor = (*InstallationRecoveryExecutor)(nil)

func NewInstallationRecoveryExecutor(
	db *gorm.DB,
	target *operation.IsolatedKindTargetGate,
	observer InstallationRecoveryObserver,
) (*InstallationRecoveryExecutor, error) {
	if db == nil || db.Config == nil || db.Dialector == nil || db.Dialector.Name() != "mysql" || target == nil {
		return nil, errors.New("installation recovery executor requires MySQL 8 and an isolated kind target")
	}
	return &InstallationRecoveryExecutor{
		store: &gormInstallationRecoveryEvidenceStore{db: db}, observer: observer,
		target: sealedInstallationRecoveryTargetVerifier{target: target},
	}, nil
}

func (executor *InstallationRecoveryExecutor) VerifyIsolatedKindTargetBinding(target *operation.IsolatedKindTargetGate) error {
	if executor == nil || executor.store == nil || executor.target == nil {
		return operation.ErrIsolatedKindTargetNotTrusted
	}
	if err := executor.target.VerifyBinding(target); err != nil {
		return err
	}
	if executor.observer != nil {
		return executor.observer.VerifyIsolatedKindTargetBinding(target)
	}
	return nil
}

// VerifyOperationEvidence lets the isolated runtime's non-injectable execution
// guard re-read the same durable recovery evidence before the Worker dispatches
// to this executor. It intentionally returns no evidence value: callers cannot
// cache, mutate, or serialize recovery state outside the executor boundary.
func (executor *InstallationRecoveryExecutor) VerifyOperationEvidence(
	ctx context.Context,
	durable model.Operation,
) error {
	_, err := executor.load(ctx, durable)
	return err
}

func (executor *InstallationRecoveryExecutor) Execute(
	ctx context.Context,
	guard operation.ExecutionGuard,
	durable model.Operation,
) (operation.ExecutionResult, error) {
	evidence, err := executor.load(ctx, durable)
	if err != nil {
		return operation.ExecutionResult{}, recoveryExecutionError(
			"RECOVERY_EVIDENCE_UNAVAILABLE", "Recovery evidence could not be verified.", true, err,
		)
	}
	return executor.executeResolved(ctx, guard, durable, evidence)
}

func (executor *InstallationRecoveryExecutor) executeResolved(
	ctx context.Context,
	guard operation.ExecutionGuard,
	durable model.Operation,
	evidence installationRecoveryEvidence,
) (operation.ExecutionResult, error) {
	if guard == nil {
		return operation.ExecutionResult{}, recoveryExecutionError(
			"RECOVERY_GUARD_UNAVAILABLE", "Recovery authorization could not be verified.", true, nil,
		)
	}
	if err := guard.Check(ctx, operation.GuardRequest{Stage: operation.GuardStageBeforeMutation}); err != nil {
		return operation.ExecutionResult{}, err
	}

	result := installationRecoveryExecutionValue{Evidence: evidence}
	switch evidence.Spec.Strategy {
	case InstallationRecoveryDetach:
		result.Observation = InstallationRecoveryObservation{Confirmed: true, Health: "Unknown", Sync: "Unknown"}
	case InstallationRecoveryAcceptObserved:
		if executor.observer == nil {
			return operation.ExecutionResult{}, recoveryExecutionError(
				"RECOVERY_OBSERVATION_UNAVAILABLE", "The observed installation state could not be confirmed.", true, nil,
			)
		}
		observation, err := executor.observer.ObserveInstallationRecovery(ctx, guard, durable, InstallationRecoveryObservationRequest{
			ClusterID: *durable.ClusterID, InstallationUID: evidence.Installation.UID,
			Namespace: evidence.Installation.Namespace, ReleaseName: evidence.Installation.ReleaseName,
			OwnershipEpoch: durable.OwnershipEpoch, ObserveReportID: evidence.Spec.ObserveReportID,
			TargetRevisionID: evidence.Spec.TargetRevisionID, SourceOperationUID: evidence.SourceOperation.UID,
		})
		if err != nil || !validInstallationRecoveryObservation(observation) || observation.RevisionUID == "" {
			return operation.ExecutionResult{}, recoveryExecutionError(
				"RECOVERY_OBSERVATION_UNKNOWN", "The observed installation state remains uncertain.", true,
				errors.Join(errInstallationRecoveryOutcomeUnknown, err),
			)
		}
		result.Observation = observation
	case InstallationRecoveryReconcileToRevision:
		return operation.ExecutionResult{}, recoveryExecutionError(
			"RECOVERY_RECONCILE_DRIVER_UNAVAILABLE", "Verified recovery reconciliation is not available.", true, nil,
		)
	default:
		return operation.ExecutionResult{}, recoveryExecutionError(
			"RECOVERY_STRATEGY_INVALID", "The recovery strategy is invalid.", true, nil,
		)
	}

	summary, _ := json.Marshal(map[string]any{
		"holdGeneration": evidence.Hold.Generation,
		"strategy":       evidence.Spec.Strategy,
		"verified":       result.Observation.Confirmed,
	})
	return operation.ExecutionResult{SummaryJSONRedacted: string(summary), Value: result}, nil
}

func (executor *InstallationRecoveryExecutor) Recover(
	ctx context.Context,
	guard operation.ExecutionGuard,
	durable model.Operation,
) (operation.RecoveryDecision, error) {
	evidence, err := executor.load(ctx, durable)
	if err != nil {
		return installationRecoveryRequiredDecision("RECOVERY_EVIDENCE_UNAVAILABLE", "Recovery evidence could not be verified.", err), nil
	}
	if evidence.Spec.Strategy == InstallationRecoveryDetach {
		// detach has no external side effect before the single terminal database
		// transaction, so an expired worker can safely execute it again.
		return operation.RecoveryDecision{
			Disposition: operation.RecoveryRetry,
			Failure: operation.SanitizedFailure{
				Code: "RECOVERY_CONFIRMED_NOT_STARTED", Message: "The detach transaction did not commit and can be retried.", Retryable: true,
			},
		}, nil
	}
	if evidence.Spec.Strategy != InstallationRecoveryAcceptObserved || executor.observer == nil || guard == nil {
		return installationRecoveryRequiredDecision("RECOVERY_OBSERVATION_UNAVAILABLE", "Recovery observation is unavailable.", nil), nil
	}
	result, executeErr := executor.executeResolved(ctx, guard, durable, evidence)
	if executeErr != nil {
		return installationRecoveryRequiredDecision("RECOVERY_OBSERVATION_UNKNOWN", "The observed installation state remains uncertain.", executeErr), nil
	}
	return operation.RecoveryDecision{Disposition: operation.RecoverySucceeded, Result: result}, nil
}

func (executor *InstallationRecoveryExecutor) FinalizeSuccess(
	ctx context.Context,
	tx operation.DBTX,
	durable model.Operation,
	result operation.ExecutionResult,
) error {
	value, ok := result.Value.(installationRecoveryExecutionValue)
	if !ok || value.Evidence.Operation.ID != durable.ID || value.Evidence.Operation.UID != durable.UID ||
		!validInstallationRecoveryObservation(value.Observation) {
		return fmt.Errorf("%w: terminal result is incomplete", errInstallationRecoveryEvidenceInvalid)
	}
	db, err := installationRecoveryFinalizerDB(tx)
	if err != nil {
		return err
	}
	locked, err := lockInstallationRecoveryFinalizerRows(db, durable, value.Evidence.Spec.HoldGeneration)
	if err != nil {
		return err
	}
	if err := validateInstallationRecoveryFinalizerRows(locked, durable, value.Evidence); err != nil {
		return err
	}
	now, err := helmFinalizerDatabaseTime(db)
	if err != nil {
		return err
	}

	updates := map[string]any{
		"observed_generation": durable.DesiredGeneration,
		"health_status":       value.Observation.Health,
		"sync_status":         value.Observation.Sync,
		"updated_by":          durable.OperatorID,
		"updated_at":          now,
	}
	switch value.Evidence.Spec.Strategy {
	case InstallationRecoveryDetach:
		updates["management_mode"] = model.InstallationManagementModeDetached
		updates["lifecycle_status"] = model.InstallationLifecycleStatusDetached
		updates["health_status"] = "Unknown"
		updates["sync_status"] = "Unknown"
	case InstallationRecoveryAcceptObserved:
		var revision model.Revision
		if err := db.Clauses(clause.Locking{Strength: "SHARE"}).
			Where("installation_id = ? AND uid = ?", locked.installation.ID, value.Observation.RevisionUID).
			Take(&revision).Error; err != nil {
			return fmt.Errorf("lock accepted recovery revision: %w", err)
		}
		updates["current_revision_id"] = revision.ID
		updates["desired_package_version_id"] = revision.PackageVersionID
		updates["lifecycle_status"] = model.InstallationLifecycleStatusInstalled
	default:
		return fmt.Errorf("%w: unsupported terminal strategy", errInstallationRecoveryEvidenceInvalid)
	}

	installationUpdate := db.Session(&gorm.Session{SkipDefaultTransaction: true}).Model(&model.Installation{}).
		Where("id = ? AND generation = ? AND ownership_key = ?", locked.installation.ID, durable.DesiredGeneration, durable.ScopeKey).
		Updates(updates)
	if installationUpdate.Error != nil {
		return installationUpdate.Error
	}
	if installationUpdate.RowsAffected != 1 {
		return operation.ErrLeaseLost
	}

	note := "resolved:" + string(value.Evidence.Spec.Strategy)
	holdUpdate := db.Session(&gorm.Session{SkipDefaultTransaction: true}).Model(&model.RecoveryHold{}).
		Where("scope_key = ? AND status = ? AND generation = ? AND source_operation_id = ? AND (resolution_operation_id IS NULL OR resolution_operation_id = ?)",
			durable.ScopeKey, model.RecoveryHoldStatusActive, value.Evidence.Spec.HoldGeneration, locked.hold.SourceOperationID, durable.ID).
		Updates(map[string]any{
			"status": model.RecoveryHoldStatusReleased, "released_at": now, "released_by": durable.OperatorName,
			"resolution_operation_id": durable.ID, "resolution_note": note, "updated_at": now,
		})
	if holdUpdate.Error != nil {
		return holdUpdate.Error
	}
	if holdUpdate.RowsAffected != 1 {
		return operation.ErrLeaseLost
	}
	return nil
}

func (executor *InstallationRecoveryExecutor) FinalizeFailure(
	ctx context.Context,
	tx operation.DBTX,
	durable model.Operation,
	failure operation.SanitizedFailure,
) error {
	_ = ctx
	db, err := installationRecoveryFinalizerDB(tx)
	if err != nil {
		return err
	}
	spec, err := installationRecoverySpecFromOperation(durable)
	if err != nil {
		return err
	}
	locked, err := lockInstallationRecoveryFinalizerRows(db, durable, spec.HoldGeneration)
	if err != nil {
		return err
	}
	// A failed/cancelled resolution never releases the hold. The generic Worker
	// promotes every resolveRecovery failure to RECOVERY_REQUIRED and, after
	// this finalizer returns, atomically rotates the Hold to this failed operation,
	// increments its generation, and clears the reservation. Requiring the exact
	// reservation here prevents a late worker from reopening newer evidence.
	if locked.ownership.Owner != model.EngineOwnerNew || locked.ownership.OwnershipEpoch != durable.OwnershipEpoch ||
		locked.installation.Generation != durable.DesiredGeneration || locked.hold.Status != model.RecoveryHoldStatusActive ||
		locked.hold.Generation != spec.HoldGeneration || locked.hold.ResolutionOperationID == nil ||
		*locked.hold.ResolutionOperationID != durable.ID || locked.source.ID != locked.hold.SourceOperationID ||
		locked.source.ScopeKey != durable.ScopeKey || locked.source.TargetUID != durable.TargetUID ||
		locked.source.Status != model.OperationStatusFailed || locked.source.ErrorCode == nil ||
		*locked.source.ErrorCode != "RECOVERY_REQUIRED" || failure.Code != "RECOVERY_REQUIRED" || !failure.OutcomeUncertain {
		return operation.ErrLeaseLost
	}
	return nil
}

func (executor *InstallationRecoveryExecutor) load(ctx context.Context, durable model.Operation) (installationRecoveryEvidence, error) {
	if executor == nil || executor.store == nil || executor.target == nil || ctx == nil ||
		capability.ActionName(durable.Action) != capability.ActionInstallationResolveRecovery {
		return installationRecoveryEvidence{}, errInstallationRecoveryEvidenceInvalid
	}
	if err := executor.target.Verify(ctx, durable); err != nil {
		return installationRecoveryEvidence{}, err
	}
	return executor.store.LoadInstallationRecovery(ctx, durable)
}

type installationRecoveryExecutionValue struct {
	Evidence    installationRecoveryEvidence
	Observation InstallationRecoveryObservation
}

type gormInstallationRecoveryEvidenceStore struct{ db *gorm.DB }

func (store *gormInstallationRecoveryEvidenceStore) LoadInstallationRecovery(
	ctx context.Context,
	claimed model.Operation,
) (installationRecoveryEvidence, error) {
	if store == nil || store.db == nil || store.db.Config == nil || store.db.Dialector == nil || store.db.Dialector.Name() != "mysql" {
		return installationRecoveryEvidence{}, errors.New("installation recovery evidence requires MySQL 8")
	}
	var evidence installationRecoveryEvidence
	err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("id = ? AND status = ?", claimed.ID, model.OperationStatusRunning).Take(&evidence.Operation).Error; err != nil {
			return err
		}
		if claimed.ClusterID == nil || *claimed.ClusterID == 0 {
			return errInstallationRecoveryEvidenceInvalid
		}
		if err := tx.Where("uid = ? AND cluster_id = ?", claimed.TargetUID, *claimed.ClusterID).Take(&evidence.Installation).Error; err != nil {
			return err
		}
		if err := tx.Where("scope_key = ?", claimed.ScopeKey).Take(&evidence.Ownership).Error; err != nil {
			return err
		}
		if err := tx.Where("scope_key = ? AND status = ?", claimed.ScopeKey, model.RecoveryHoldStatusActive).Take(&evidence.Hold).Error; err != nil {
			return err
		}
		if err := tx.Where("id = ?", evidence.Hold.SourceOperationID).Take(&evidence.SourceOperation).Error; err != nil {
			return err
		}
		if err := tx.Where("consumed_operation_id = ? AND consumed_at IS NOT NULL", claimed.ID).Take(&evidence.Preflight).Error; err != nil {
			return err
		}
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return installationRecoveryEvidence{}, fmt.Errorf("load installation recovery evidence: %w", err)
	}
	if err := validateInstallationRecoveryEvidence(evidence, claimed); err != nil {
		return installationRecoveryEvidence{}, err
	}
	spec, err := installationRecoverySpecFromOperation(evidence.Operation)
	if err != nil {
		return installationRecoveryEvidence{}, err
	}
	var command persistentOperationCommand
	if err := decodeStrictJSONObject(evidence.Operation.CommandJSONRedacted, 128<<10, &command); err != nil ||
		command.PreflightUID != evidence.Preflight.UID {
		return installationRecoveryEvidence{}, fmt.Errorf("%w: operation/preflight binding changed", errInstallationRecoveryEvidenceInvalid)
	}
	evidence.Spec = spec
	if err := ValidateInstallationRecoveryActionSpec(spec, evidence.Installation.ReleaseName); err != nil {
		return installationRecoveryEvidence{}, fmt.Errorf("%w: %v", errInstallationRecoveryEvidenceInvalid, err)
	}
	if spec.HoldGeneration != evidence.Hold.Generation || !persistentOperationActionSpecBound(extractRecoveryActionSpec(evidence.Operation), evidence.Preflight.TargetJSON) {
		return installationRecoveryEvidence{}, fmt.Errorf("%w: hold generation or preflight action changed", errInstallationRecoveryEvidenceInvalid)
	}
	return evidence, nil
}

func validateInstallationRecoveryEvidence(evidence installationRecoveryEvidence, claimed model.Operation) error {
	op := evidence.Operation
	if claimed.ID == 0 || op.ID != claimed.ID || op.UID != claimed.UID || op.Status != model.OperationStatusRunning ||
		op.TargetType != "installation" || op.TargetUID != claimed.TargetUID || op.ScopeKey != claimed.ScopeKey ||
		capability.ActionName(op.Action) != capability.ActionInstallationResolveRecovery || op.Action != claimed.Action ||
		op.ClusterID == nil || claimed.ClusterID == nil || *op.ClusterID != *claimed.ClusterID || op.OwnershipEpoch == 0 ||
		op.OwnershipEpoch != claimed.OwnershipEpoch || op.DesiredGeneration == 0 || op.DesiredGeneration != claimed.DesiredGeneration ||
		op.CommandJSONRedacted != claimed.CommandJSONRedacted || op.RequestHash != claimed.RequestHash || op.OperatorID != claimed.OperatorID {
		return fmt.Errorf("%w: operation identity changed", errInstallationRecoveryEvidenceInvalid)
	}
	if evidence.Installation.ID == 0 || evidence.Installation.UID != op.TargetUID || evidence.Installation.ClusterID != *op.ClusterID ||
		evidence.Installation.OwnershipKey != op.ScopeKey || evidence.Installation.Generation != op.DesiredGeneration ||
		evidence.Installation.ManagementMode == model.InstallationManagementModeDetached {
		return fmt.Errorf("%w: installation target changed", errInstallationRecoveryEvidenceInvalid)
	}
	if evidence.Ownership.ScopeKey != op.ScopeKey || evidence.Ownership.Owner != model.EngineOwnerNew || evidence.Ownership.OwnershipEpoch != op.OwnershipEpoch {
		return fmt.Errorf("%w: ownership epoch changed", errInstallationRecoveryEvidenceInvalid)
	}
	if evidence.Hold.ScopeKey != op.ScopeKey || evidence.Hold.Status != model.RecoveryHoldStatusActive || evidence.Hold.Generation == 0 ||
		evidence.Hold.ReasonCode != "RECOVERY_REQUIRED" || evidence.Hold.ReleasedAt != nil ||
		evidence.Hold.SourceOperationID == op.ID || (evidence.Hold.ResolutionOperationID != nil && *evidence.Hold.ResolutionOperationID != op.ID) {
		return fmt.Errorf("%w: active hold changed", errInstallationRecoveryEvidenceInvalid)
	}
	if evidence.SourceOperation.ID != evidence.Hold.SourceOperationID || evidence.SourceOperation.ScopeKey != op.ScopeKey ||
		evidence.SourceOperation.TargetType != "installation" || evidence.SourceOperation.TargetUID != op.TargetUID ||
		evidence.SourceOperation.ClusterID == nil || *evidence.SourceOperation.ClusterID != *op.ClusterID ||
		evidence.SourceOperation.OwnershipEpoch != op.OwnershipEpoch ||
		evidence.SourceOperation.DesiredGeneration != evidence.Preflight.BaseGeneration ||
		evidence.SourceOperation.Status != model.OperationStatusFailed || evidence.SourceOperation.ErrorCode == nil ||
		*evidence.SourceOperation.ErrorCode != "RECOVERY_REQUIRED" {
		return fmt.Errorf("%w: hold source is not Failed(RECOVERY_REQUIRED)", errInstallationRecoveryEvidenceInvalid)
	}
	if evidence.Preflight.ID == 0 || evidence.Preflight.ConsumedOperationID == nil || *evidence.Preflight.ConsumedOperationID != op.ID ||
		evidence.Preflight.ConsumedAt == nil || evidence.Preflight.ClusterID != *op.ClusterID || evidence.Preflight.OperatorID != op.OperatorID ||
		evidence.Preflight.Action != op.Action || evidence.Preflight.InstallationID == nil || *evidence.Preflight.InstallationID != evidence.Installation.ID ||
		evidence.Preflight.BaseGeneration+1 != op.DesiredGeneration || evidence.Preflight.RenderContextHash != op.RequestHash {
		return fmt.Errorf("%w: consumed preflight changed", errInstallationRecoveryEvidenceInvalid)
	}
	return nil
}

func installationRecoverySpecFromOperation(durable model.Operation) (InstallationRecoveryActionSpec, error) {
	var command persistentOperationCommand
	if err := decodeStrictJSONObject(durable.CommandJSONRedacted, 128<<10, &command); err != nil ||
		command.SchemaVersion != capability.SchemaVersion || command.Action != capability.ActionInstallationResolveRecovery ||
		command.PreflightUID == "" {
		return InstallationRecoveryActionSpec{}, fmt.Errorf("%w: recovery command is invalid", errInstallationRecoveryEvidenceInvalid)
	}
	var spec InstallationRecoveryActionSpec
	if err := decodeStrictJSONObject(string(command.ActionSpec), 64<<10, &spec); err != nil {
		return InstallationRecoveryActionSpec{}, fmt.Errorf("%w: recovery action specification is invalid", errInstallationRecoveryEvidenceInvalid)
	}
	canonicalReport := strings.ToUpper(strings.TrimSpace(spec.ObserveReportID))
	canonicalRevision := strings.ToUpper(strings.TrimSpace(spec.TargetRevisionID))
	if spec.ObserveReportID != canonicalReport || spec.TargetRevisionID != canonicalRevision ||
		spec.ConfirmedReleaseName != strings.TrimSpace(spec.ConfirmedReleaseName) ||
		spec.Reason != strings.TrimSpace(spec.Reason) || spec.Ticket != strings.TrimSpace(spec.Ticket) {
		return InstallationRecoveryActionSpec{}, fmt.Errorf("%w: recovery action specification is not canonical", errInstallationRecoveryEvidenceInvalid)
	}
	if spec.HoldGeneration == 0 || !durableUIDPattern.MatchString(spec.ObserveReportID) {
		return InstallationRecoveryActionSpec{}, fmt.Errorf("%w: recovery hold/report binding is invalid", errInstallationRecoveryEvidenceInvalid)
	}
	switch spec.Strategy {
	case InstallationRecoveryAcceptObserved, InstallationRecoveryDetach:
		if spec.TargetRevisionID != "" {
			return InstallationRecoveryActionSpec{}, fmt.Errorf("%w: target revision is not valid for this strategy", errInstallationRecoveryEvidenceInvalid)
		}
	case InstallationRecoveryReconcileToRevision:
		if !durableUIDPattern.MatchString(spec.TargetRevisionID) {
			return InstallationRecoveryActionSpec{}, fmt.Errorf("%w: target revision is required", errInstallationRecoveryEvidenceInvalid)
		}
	default:
		return InstallationRecoveryActionSpec{}, fmt.Errorf("%w: unknown strategy", errInstallationRecoveryEvidenceInvalid)
	}
	return spec, nil
}

// ValidateInstallationRecoveryActionSpec is shared by the API submission and
// Worker evidence loaders. That makes a command which bypassed the public
// submission service fail closed at execution time as well.
func ValidateInstallationRecoveryActionSpec(spec InstallationRecoveryActionSpec, releaseName string) error {
	releaseName = strings.TrimSpace(releaseName)
	if releaseName == "" || strings.TrimSpace(spec.ObserveReportID) != spec.ObserveReportID ||
		strings.ToUpper(spec.ObserveReportID) != spec.ObserveReportID || !durableUIDPattern.MatchString(spec.ObserveReportID) ||
		spec.HoldGeneration == 0 || strings.TrimSpace(spec.TargetRevisionID) != spec.TargetRevisionID ||
		strings.TrimSpace(spec.ConfirmedReleaseName) != spec.ConfirmedReleaseName ||
		strings.TrimSpace(spec.Reason) != spec.Reason || strings.TrimSpace(spec.Ticket) != spec.Ticket {
		return errors.New("recovery action specification is not canonical")
	}
	if len(spec.FailurePolicy) != 0 {
		var policy struct {
			TimeoutSeconds json.Number `json:"timeoutSeconds"`
		}
		if err := decodeStrictJSONObject(string(spec.FailurePolicy), 4<<10, &policy); err != nil {
			return errors.New("recovery failure policy is invalid")
		}
		seconds, err := policy.TimeoutSeconds.Int64()
		if err != nil || seconds < 1 || seconds > int64(MaximumHelmMutationTimeout/time.Second) {
			return errors.New("recovery failure policy is outside the safe range")
		}
	}
	switch spec.Strategy {
	case InstallationRecoveryDetach:
		if spec.TargetRevisionID != "" || spec.ConfirmedReleaseName != releaseName ||
			utf8.RuneCountInString(spec.Reason) < 10 || utf8.RuneCountInString(spec.Reason) > 500 || len(spec.FailurePolicy) != 0 {
			return errors.New("detach requires exact release confirmation and an audit reason")
		}
	case InstallationRecoveryAcceptObserved:
		if spec.TargetRevisionID != "" || spec.ConfirmedReleaseName != "" || spec.Reason != "" || spec.Ticket != "" || len(spec.FailurePolicy) != 0 {
			return errors.New("acceptObserved cannot carry detach or reconcile controls")
		}
	case InstallationRecoveryReconcileToRevision:
		if strings.ToUpper(spec.TargetRevisionID) != spec.TargetRevisionID || !durableUIDPattern.MatchString(spec.TargetRevisionID) ||
			spec.ConfirmedReleaseName != "" || spec.Reason != "" || spec.Ticket != "" {
			return errors.New("reconcileToRevision requires one immutable target revision")
		}
	default:
		return errors.New("recovery strategy is unknown")
	}
	return nil
}

func extractRecoveryActionSpec(durable model.Operation) json.RawMessage {
	var command persistentOperationCommand
	if decodeStrictJSONObject(durable.CommandJSONRedacted, 128<<10, &command) != nil {
		return nil
	}
	return command.ActionSpec
}

func validInstallationRecoveryObservation(observation InstallationRecoveryObservation) bool {
	if !observation.Confirmed {
		return false
	}
	if observation.Health != "Healthy" && observation.Health != "Degraded" && observation.Health != "Unknown" {
		return false
	}
	if observation.Sync != "Synced" && observation.Sync != "OutOfSync" && observation.Sync != "Unknown" {
		return false
	}
	return observation.RevisionUID == "" || durableUIDPattern.MatchString(strings.ToUpper(observation.RevisionUID))
}

func recoveryExecutionError(code, message string, uncertain bool, cause error) error {
	return &operation.ExecutionError{Failure: operation.SanitizedFailure{
		Code: code, Message: message, DetailsJSONRedacted: `{}`, OutcomeUncertain: uncertain, Cause: cause,
	}}
}

func installationRecoveryRequiredDecision(code, message string, cause error) operation.RecoveryDecision {
	return operation.RecoveryDecision{
		Disposition: operation.RecoveryRequiresOperator,
		Failure: operation.SanitizedFailure{
			Code: code, Message: message, DetailsJSONRedacted: `{}`, OutcomeUncertain: true, Cause: cause,
		},
	}
}

type installationRecoveryFinalizerRows struct {
	ownership    model.EngineOwnership
	installation model.Installation
	hold         model.RecoveryHold
	source       model.Operation
}

func lockInstallationRecoveryFinalizerRows(db *gorm.DB, durable model.Operation, holdGeneration uint64) (installationRecoveryFinalizerRows, error) {
	var rows installationRecoveryFinalizerRows
	if err := db.Clauses(clause.Locking{Strength: "UPDATE"}).Where("scope_key = ?", durable.ScopeKey).Take(&rows.ownership).Error; err != nil {
		return rows, err
	}
	if err := db.Clauses(clause.Locking{Strength: "UPDATE"}).Where("uid = ?", durable.TargetUID).Take(&rows.installation).Error; err != nil {
		return rows, err
	}
	if err := db.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("scope_key = ? AND status = ? AND generation = ?", durable.ScopeKey, model.RecoveryHoldStatusActive, holdGeneration).
		Take(&rows.hold).Error; err != nil {
		return rows, err
	}
	if err := db.Clauses(clause.Locking{Strength: "SHARE"}).Where("id = ?", rows.hold.SourceOperationID).Take(&rows.source).Error; err != nil {
		return rows, err
	}
	return rows, nil
}

func validateInstallationRecoveryFinalizerRows(
	rows installationRecoveryFinalizerRows,
	durable model.Operation,
	evidence installationRecoveryEvidence,
) error {
	if rows.ownership.ScopeKey != durable.ScopeKey || rows.ownership.Owner != model.EngineOwnerNew ||
		rows.ownership.OwnershipEpoch != durable.OwnershipEpoch || rows.installation.ID != evidence.Installation.ID ||
		rows.installation.UID != durable.TargetUID || rows.installation.OwnershipKey != durable.ScopeKey ||
		rows.installation.Generation != durable.DesiredGeneration || rows.hold.ScopeKey != durable.ScopeKey ||
		rows.hold.Status != model.RecoveryHoldStatusActive || rows.hold.Generation != evidence.Spec.HoldGeneration ||
		rows.hold.ReasonCode != "RECOVERY_REQUIRED" || rows.hold.ReleasedAt != nil ||
		rows.hold.SourceOperationID != evidence.Hold.SourceOperationID ||
		rows.hold.ResolutionOperationID == nil || *rows.hold.ResolutionOperationID != durable.ID ||
		rows.source.ID != rows.hold.SourceOperationID || rows.source.ScopeKey != durable.ScopeKey ||
		rows.source.TargetType != "installation" || rows.source.TargetUID != durable.TargetUID ||
		rows.source.ClusterID == nil || durable.ClusterID == nil || *rows.source.ClusterID != *durable.ClusterID ||
		rows.source.OwnershipEpoch != durable.OwnershipEpoch || rows.source.DesiredGeneration != evidence.Preflight.BaseGeneration ||
		rows.source.Status != model.OperationStatusFailed ||
		rows.source.ErrorCode == nil || *rows.source.ErrorCode != "RECOVERY_REQUIRED" {
		return operation.ErrLeaseLost
	}
	return nil
}

func installationRecoveryFinalizerDB(tx operation.DBTX) (*gorm.DB, error) {
	if tx == nil || tx.GormDB() == nil {
		return nil, errors.New("installation recovery finalizer requires the worker terminal transaction")
	}
	db := tx.GormDB()
	if db.Config == nil || db.Dialector == nil || db.Dialector.Name() != "mysql" {
		return nil, errors.New("installation recovery finalizer requires MySQL 8")
	}
	return db, nil
}
