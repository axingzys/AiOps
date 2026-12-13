// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/operation"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrCapabilityOwnershipMigrationInvalid = errors.New("capability ownership migration is invalid")
	ErrCapabilityOwnershipMigrationBusy    = errors.New("capability ownership migration has active work")
	ErrCapabilityOwnershipMigrationLineage = errors.New("capability ownership migration lineage is not authoritative")
)

const capabilityOwnershipMigrationAdoptionStrategy = "adoptExistingHelmRelease"

// CapabilityOwnershipMigrationAdoptionPlan is intentionally narrow. The first
// migration release may adopt only the already-bound Helm release and must add
// the capability-v2 ownership annotations through the verified post-renderer.
type CapabilityOwnershipMigrationAdoptionPlan struct {
	Strategy                    string `json:"strategy"`
	ExpectedNamespace           string `json:"expectedNamespace"`
	ExpectedReleaseName         string `json:"expectedReleaseName"`
	RequireOwnershipAnnotations bool   `json:"requireOwnershipAnnotations"`
}

// CapabilityOwnershipMigrationActionSpec is signed into the preflight and
// copied verbatim into the immutable Operation command. The rendered ownership
// epoch is expectedLegacyOwnershipEpoch+1; the old epoch itself is never
// inferred from client-visible Installation state. The Helm baseline is the
// bounded, payload-verified storage snapshot hash (Secret CAS, labels, decoded
// release metadata and exact manifest), never a metadata-only fingerprint.
type CapabilityOwnershipMigrationActionSpec struct {
	LegacyAddonKey               string                                   `json:"legacyAddonKey"`
	TargetPackageVersionID       string                                   `json:"targetPackageVersionId"`
	ExpectedLegacyOwnershipEpoch uint64                                   `json:"expectedLegacyOwnershipEpoch"`
	ExpectedHelmReleaseBaseline  string                                   `json:"expectedHelmReleaseBaselineHash"`
	AdoptionPlan                 CapabilityOwnershipMigrationAdoptionPlan `json:"adoptionPlan"`
	FailurePolicy                map[string]json.Number                   `json:"failurePolicy,omitempty"`
}

type CapabilityOwnershipMigrationSubmissionService struct {
	base exceptionalCapabilityOperationSubmission
}

func NewCapabilityOwnershipMigrationSubmissionService(
	db *gorm.DB,
	preflights *CapabilityPreflightService,
	gate CapabilityOperationSubmissionGate,
) (*CapabilityOwnershipMigrationSubmissionService, error) {
	base, err := newExceptionalCapabilityOperationSubmission(db, preflights, gate)
	if err != nil {
		return nil, err
	}
	return &CapabilityOwnershipMigrationSubmissionService{base: base}, nil
}

func newCapabilityOwnershipMigrationSubmissionServiceForTest(
	db *gorm.DB,
	preflights capabilityOperationPreflightBindingProvider,
	gate CapabilityOperationSubmissionGate,
) (*CapabilityOwnershipMigrationSubmissionService, error) {
	base, err := newExceptionalCapabilityOperationSubmission(db, preflights, gate)
	if err != nil {
		return nil, err
	}
	return &CapabilityOwnershipMigrationSubmissionService{base: base}, nil
}

// Submit performs the handoff and queues its Helm adoption as one transaction:
// owner+epoch, Installation generation/mode, Operation/Event/outbox and receipt
// consumption either all commit or all roll back.
func (service *CapabilityOwnershipMigrationSubmissionService) Submit(
	ctx context.Context,
	request CapabilityOperationSubmissionRequest,
) (CapabilityOperationSubmissionResult, error) {
	if service == nil {
		return CapabilityOperationSubmissionResult{}, errors.New("capability ownership migration service is unavailable")
	}
	mutation, binding, err := service.base.resolve(ctx, request, capability.ActionInstallationMigrate)
	if err != nil {
		return CapabilityOperationSubmissionResult{}, err
	}
	spec, err := decodeCapabilityOwnershipMigrationActionSpec(mutation.ActionSpecJSON, binding)
	if err != nil {
		return CapabilityOperationSubmissionResult{}, err
	}

	var installation model.Installation
	var operationRow model.Operation
	var replayed bool
	err = service.base.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var submitErr error
		installation, operationRow, replayed, submitErr = submitCapabilityOwnershipMigrationTransaction(
			ctx, tx, mutation, binding, spec,
		)
		return submitErr
	})
	if err != nil {
		return CapabilityOperationSubmissionResult{}, normalizeCapabilityOwnershipMigrationError(err)
	}
	return exceptionalCapabilityOperationResult(installation, operationRow, replayed), nil
}

func submitCapabilityOwnershipMigrationTransaction(
	ctx context.Context,
	tx *gorm.DB,
	mutation capabilityOperationSubmissionMutation,
	binding CapabilityPreflightExecutionBinding,
	spec CapabilityOwnershipMigrationActionSpec,
) (model.Installation, model.Operation, bool, error) {
	if tx == nil || !operationTransactionActive(tx) {
		return model.Installation{}, model.Operation{}, false, ErrCapabilityOwnershipMigrationInvalid
	}
	request := mutation.Request
	scopeKey := capabilityOperationOwnershipKey(request.ClusterID, binding.Namespace, binding.ReleaseName)
	now, err := capabilityOperationDatabaseTime(tx)
	if err != nil {
		return model.Installation{}, model.Operation{}, false, err
	}

	// Global order: ownership -> operation -> Installation -> preflight/version.
	ownership, err := lockExceptionalCapabilityOwnership(tx, scopeKey)
	if err != nil {
		return model.Installation{}, model.Operation{}, false, normalizeMissingOwnershipMigrationRow(err)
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
			installation.Generation != existing.DesiredGeneration || installation.ManagementMode != model.InstallationManagementModeAdopted ||
			existing.OwnershipEpoch != binding.OwnershipEpoch {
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
	if ownership.Owner != model.EngineOwnerLegacy || ownership.OwnershipEpoch != spec.ExpectedLegacyOwnershipEpoch ||
		binding.OwnershipEpoch != spec.ExpectedLegacyOwnershipEpoch+1 || target.OwnershipEpoch != binding.OwnershipEpoch {
		return model.Installation{}, model.Operation{}, false, ErrCapabilityOperationSubmissionOwnershipConflict
	}
	if installation.ManagementMode != model.InstallationManagementModeLegacyManaged ||
		installation.LifecycleStatus != model.InstallationLifecycleStatusInstalled ||
		installation.ObservedGeneration != installation.Generation || installation.Generation != receipt.BaseGeneration ||
		installation.CurrentRevisionID == nil || receipt.BaseRevisionID == nil ||
		*installation.CurrentRevisionID != *receipt.BaseRevisionID {
		return model.Installation{}, model.Operation{}, false, ErrCapabilityOperationSubmissionPreconditionFailed
	}
	if receipt.InstallationID == nil || *receipt.InstallationID != installation.ID ||
		receipt.RenderContextHash != request.Body.RequestHash ||
		spec.AdoptionPlan.ExpectedNamespace != installation.Namespace ||
		spec.AdoptionPlan.ExpectedReleaseName != installation.ReleaseName {
		return model.Installation{}, model.Operation{}, false, ErrCapabilityOperationSubmissionPreflightMismatch
	}
	if err := validateCapabilityOperationCAS(mutation, receipt, installation, true); err != nil {
		return model.Installation{}, model.Operation{}, false, err
	}
	if err := validateCapabilityOperationRiskApprovals(receipt.ResultJSON, receipt.RiskSetHash, mutation.RiskApprovals, true); err != nil {
		return model.Installation{}, model.Operation{}, false, err
	}
	if err := rejectActiveExceptionalRecoveryHold(tx, scopeKey); err != nil {
		return model.Installation{}, model.Operation{}, false, err
	}
	legacySource, err := lockAuthoritativeOwnershipMigrationSource(tx, installation, spec)
	if err != nil {
		return model.Installation{}, model.Operation{}, false, err
	}
	version, packageRecord, err := storeTX.LockPackageVersion(receipt.PackageVersionID)
	if err != nil || version.PackageID != packageRecord.ID || packageRecord.PackageKey != binding.PackageKey ||
		version.UID != spec.TargetPackageVersionID || version.ArtifactDigest != receipt.ArtifactDigest ||
		version.Status != model.PackageLifecycleStatusActive || packageRecord.LifecycleStatus != model.PackageLifecycleStatusActive ||
		installation.PackageID != packageRecord.ID {
		return model.Installation{}, model.Operation{}, false, ErrCapabilityOperationSubmissionPreflightMismatch
	}

	transitioned, err := operation.TransitionLegacyToNew(ctx, tx, operation.LegacyToNewOwnershipTransition{
		ScopeKey: scopeKey, ClusterID: request.ClusterID, PackageKey: packageRecord.PackageKey,
		LegacyAddonKey: legacySource.AddonKey, ExpectedEpoch: spec.ExpectedLegacyOwnershipEpoch, ActorID: request.ActorID,
	})
	if err != nil {
		return model.Installation{}, model.Operation{}, false, err
	}
	if transitioned.Owner != model.EngineOwnerNew || transitioned.OwnershipEpoch != binding.OwnershipEpoch {
		return model.Installation{}, model.Operation{}, false, ErrCapabilityOperationSubmissionOwnershipConflict
	}

	baseGeneration := installation.Generation
	installation.PackageID = packageRecord.ID
	installation.DesiredPackageVersionID = &version.ID
	installation.ManagementMode = model.InstallationManagementModeAdopted
	installation.LifecycleStatus = model.InstallationLifecycleStatusPending
	installation.Generation = baseGeneration + 1
	installation.SyncStatus = "Pending"
	installation.HealthStatus = "Unknown"
	installation.UpdatedBy = request.ActorID
	installation.UpdatedAt = now
	updated := tx.Model(&model.Installation{}).
		Where("id = ? AND generation = ? AND ownership_key = ? AND management_mode = ?",
			installation.ID, baseGeneration, scopeKey, model.InstallationManagementModeLegacyManaged).
		Updates(map[string]any{
			"package_id": installation.PackageID, "desired_package_version_id": version.ID,
			"management_mode": installation.ManagementMode, "lifecycle_status": installation.LifecycleStatus,
			"generation": installation.Generation, "sync_status": installation.SyncStatus,
			"health_status": installation.HealthStatus, "updated_by": request.ActorID, "updated_at": now,
		})
	if updated.Error != nil {
		return model.Installation{}, model.Operation{}, false, updated.Error
	}
	if updated.RowsAffected != 1 {
		return model.Installation{}, model.Operation{}, false, ErrCapabilityOperationSubmissionPreconditionFailed
	}

	operationRow, err := buildCapabilityOperationSubmissionRecords(mutation, receipt, installation, transitioned, now)
	if err != nil {
		return model.Installation{}, model.Operation{}, false, err
	}
	if err := storeTX.CreateOperation(&operationRow); err != nil {
		return model.Installation{}, model.Operation{}, false, err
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

func lockAuthoritativeOwnershipMigrationSource(
	tx *gorm.DB,
	installation model.Installation,
	spec CapabilityOwnershipMigrationActionSpec,
) (model.ClusterAddon, error) {
	source, err := loadAuthoritativeOwnershipMigrationSource(tx, installation)
	if err != nil {
		return model.ClusterAddon{}, err
	}
	if source.AddonKey != spec.LegacyAddonKey {
		return model.ClusterAddon{}, ErrCapabilityOwnershipMigrationLineage
	}
	return source, nil
}

// loadAuthoritativeOwnershipMigrationSource derives the only accepted legacy
// source from the shadow-import mapping. It never accepts an addon key from an
// API request; callers that bind such a key compare it only after this lookup.
func loadAuthoritativeOwnershipMigrationSource(
	tx *gorm.DB,
	installation model.Installation,
) (model.ClusterAddon, error) {
	if tx == nil || installation.ID == 0 || installation.ClusterID == 0 || installation.UID == "" {
		return model.ClusterAddon{}, ErrCapabilityOwnershipMigrationLineage
	}
	var mappings []model.MigrationMapping
	if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).
		Where("source_table = ? AND source_fragment = ? AND target_type = ? AND target_uid = ?",
			(model.ClusterAddon{}).TableName(), "record", "installation", installation.UID).
		Order("id ASC").Limit(2).Find(&mappings).Error; err != nil {
		return model.ClusterAddon{}, err
	}
	if len(mappings) != 1 || mappings[0].SourceChecksum == "" || mappings[0].MigrationVersion == "" {
		return model.ClusterAddon{}, ErrCapabilityOwnershipMigrationLineage
	}
	sourceID, err := strconv.ParseUint(mappings[0].SourcePK, 10, 64)
	if err != nil || sourceID == 0 || strconv.FormatUint(sourceID, 10) != mappings[0].SourcePK {
		return model.ClusterAddon{}, ErrCapabilityOwnershipMigrationLineage
	}
	var source model.ClusterAddon
	if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).
		Where("id = ? AND cluster_id = ? AND deleted_at IS NULL", sourceID, installation.ClusterID).
		Take(&source).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return model.ClusterAddon{}, ErrCapabilityOwnershipMigrationLineage
		}
		return model.ClusterAddon{}, err
	}
	checksum, err := legacyAddonSourceChecksum(&source)
	if err != nil || checksum != mappings[0].SourceChecksum {
		return model.ClusterAddon{}, ErrCapabilityOwnershipMigrationLineage
	}
	namespace := ""
	if source.Namespace != nil {
		namespace = strings.TrimSpace(*source.Namespace)
	}
	addonKey := strings.ToLower(strings.TrimSpace(source.AddonKey))
	if addonKey == "" || addonKey != source.AddonKey ||
		strings.ToLower(strings.TrimSpace(source.Mode)) != "managed" || namespace != installation.Namespace ||
		strings.TrimSpace(source.Status) == "" {
		return model.ClusterAddon{}, ErrCapabilityOwnershipMigrationLineage
	}
	var unresolved int64
	if err := tx.Model(&model.MigrationIssue{}).
		Where("source_table = ? AND source_pk = ? AND source_fragment = ? AND resolution_status = ?",
			mappings[0].SourceTable, mappings[0].SourcePK, mappings[0].SourceFragment, "Unresolved").
		Count(&unresolved).Error; err != nil {
		return model.ClusterAddon{}, err
	}
	if unresolved != 0 {
		return model.ClusterAddon{}, ErrCapabilityOwnershipMigrationLineage
	}
	return source, nil
}

func decodeCapabilityOwnershipMigrationActionSpec(
	raw string,
	binding CapabilityPreflightExecutionBinding,
) (CapabilityOwnershipMigrationActionSpec, error) {
	var spec CapabilityOwnershipMigrationActionSpec
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	if err := decoder.Decode(&spec); err != nil {
		return CapabilityOwnershipMigrationActionSpec{}, ErrCapabilityOwnershipMigrationInvalid
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return CapabilityOwnershipMigrationActionSpec{}, ErrCapabilityOwnershipMigrationInvalid
	}
	spec.LegacyAddonKey = strings.TrimSpace(spec.LegacyAddonKey)
	spec.TargetPackageVersionID = strings.ToUpper(strings.TrimSpace(spec.TargetPackageVersionID))
	spec.ExpectedHelmReleaseBaseline = strings.ToLower(strings.TrimSpace(spec.ExpectedHelmReleaseBaseline))
	plan := spec.AdoptionPlan
	if !capabilityPreflightKeyPattern.MatchString(spec.LegacyAddonKey) ||
		!capabilityPreflightUIDPattern.MatchString(spec.TargetPackageVersionID) || spec.ExpectedLegacyOwnershipEpoch == 0 ||
		!capabilityPreflightDigestPattern.MatchString(spec.ExpectedHelmReleaseBaseline) ||
		spec.ExpectedLegacyOwnershipEpoch == math.MaxUint64 || binding.OwnershipEpoch != spec.ExpectedLegacyOwnershipEpoch+1 ||
		plan.Strategy != capabilityOwnershipMigrationAdoptionStrategy || !safeCapabilityOperationKubernetesName(plan.ExpectedNamespace) ||
		!safeCapabilityOperationKubernetesName(plan.ExpectedReleaseName) || !plan.RequireOwnershipAnnotations ||
		plan.ExpectedNamespace != binding.Namespace || plan.ExpectedReleaseName != binding.ReleaseName {
		return CapabilityOwnershipMigrationActionSpec{}, ErrCapabilityOwnershipMigrationInvalid
	}
	if spec.FailurePolicy != nil {
		policy := make(map[string]any, len(spec.FailurePolicy))
		for key, value := range spec.FailurePolicy {
			policy[key] = value
		}
		if !validCapabilityOperationFailurePolicy(policy) {
			return CapabilityOwnershipMigrationActionSpec{}, ErrCapabilityOwnershipMigrationInvalid
		}
	}
	return spec, nil
}

func rejectActiveExceptionalRecoveryHold(tx *gorm.DB, scopeKey string) error {
	var hold model.RecoveryHold
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("scope_key = ? AND status = ?", scopeKey, model.RecoveryHoldStatusActive).Take(&hold).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return ErrCapabilityOperationSubmissionRecoveryHold
}

func normalizeMissingOwnershipMigrationRow(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return operation.ErrLegacyEngineOwnershipRequired
	}
	return err
}

func normalizeCapabilityOwnershipMigrationError(err error) error {
	if errors.Is(err, operation.ErrEngineOwnershipMigrationBusy) {
		return fmt.Errorf("%w: %v", ErrCapabilityOwnershipMigrationBusy, err)
	}
	return err
}

func operationTransactionActive(tx *gorm.DB) bool {
	if tx == nil || tx.Statement == nil || tx.Statement.ConnPool == nil {
		return false
	}
	_, ok := tx.Statement.ConnPool.(gorm.TxCommitter)
	return ok
}

// CapabilityOwnershipMigrationErrorCode is stable for the future HTTP route.
func CapabilityOwnershipMigrationErrorCode(err error) string {
	switch {
	case errors.Is(err, ErrCapabilityOwnershipMigrationInvalid):
		return "INVALID_OWNERSHIP_MIGRATION"
	case errors.Is(err, ErrCapabilityOwnershipMigrationBusy), errors.Is(err, operation.ErrEngineOwnershipMigrationBusy):
		return "OWNERSHIP_MIGRATION_BUSY"
	case errors.Is(err, ErrCapabilityOwnershipMigrationLineage):
		return "OWNERSHIP_MIGRATION_LINEAGE_CONFLICT"
	case errors.Is(err, operation.ErrInstallationManagedByNewEngine):
		return "INSTALLATION_MANAGED_BY_NEW_ENGINE"
	case errors.Is(err, operation.ErrLegacyEngineOwnershipRequired), errors.Is(err, operation.ErrEngineOwnershipFenceLost):
		return "LEGACY_OWNERSHIP_REQUIRED"
	case errors.Is(err, operation.ErrEngineOwnershipMigrationExhausted):
		return "OWNERSHIP_EPOCH_EXHAUSTED"
	default:
		return CapabilityOperationSubmissionErrorCode(err)
	}
}
