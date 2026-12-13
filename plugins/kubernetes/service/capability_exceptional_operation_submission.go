// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// exceptionalCapabilityOperationSubmission contains the dependencies shared by
// the two operations which deliberately do not use the ordinary managed-Helm
// submission path: the one-way Legacy -> New ownership handoff and recovery
// resolution. Keeping this boundary private prevents a route from bypassing a
// signed preflight while still allowing both services to use one lock order.
type exceptionalCapabilityOperationSubmission struct {
	db         *gorm.DB
	preflights capabilityOperationPreflightBindingProvider
	gate       CapabilityOperationSubmissionGate
}

func newExceptionalCapabilityOperationSubmission(
	db *gorm.DB,
	preflights capabilityOperationPreflightBindingProvider,
	gate CapabilityOperationSubmissionGate,
) (exceptionalCapabilityOperationSubmission, error) {
	if db == nil || db.Config == nil || db.Dialector == nil || db.Dialector.Name() != "mysql" || preflights == nil {
		return exceptionalCapabilityOperationSubmission{}, errors.New("exceptional capability operation submission requires MySQL 8 and signed preflights")
	}
	return exceptionalCapabilityOperationSubmission{db: db, preflights: preflights, gate: gate}, nil
}

func (service exceptionalCapabilityOperationSubmission) resolve(
	ctx context.Context,
	request CapabilityOperationSubmissionRequest,
	action capability.ActionName,
) (capabilityOperationSubmissionMutation, CapabilityPreflightExecutionBinding, error) {
	if ctx == nil || service.db == nil || service.preflights == nil || request.Body.Action != action {
		return capabilityOperationSubmissionMutation{}, CapabilityPreflightExecutionBinding{}, ErrCapabilityOperationSubmissionInvalid
	}
	mutation, err := normalizeCapabilityOperationSubmission(request)
	if err != nil {
		return capabilityOperationSubmissionMutation{}, CapabilityPreflightExecutionBinding{}, err
	}
	binding, err := service.preflights.GetExecutionBindingForOperationSubmission(
		ctx, mutation.Request.ClusterID, mutation.Request.ActorID, mutation.Request.Body.PreflightToken,
	)
	if err != nil {
		return capabilityOperationSubmissionMutation{}, CapabilityPreflightExecutionBinding{}, err
	}
	if err := validateExceptionalCapabilityExecutionBinding(binding, mutation, action); err != nil {
		return capabilityOperationSubmissionMutation{}, CapabilityPreflightExecutionBinding{}, err
	}
	if service.gate == nil {
		return capabilityOperationSubmissionMutation{}, CapabilityPreflightExecutionBinding{}, ErrCapabilityOperationSubmissionDisabled
	}
	allowed, err := service.gate.AllowsOperationSubmission(ctx, mutation.Request.ClusterID, binding.PackageKey)
	if err != nil {
		return capabilityOperationSubmissionMutation{}, CapabilityPreflightExecutionBinding{}, fmt.Errorf("evaluate exceptional operation kind allowlist: %w", err)
	}
	if !allowed {
		return capabilityOperationSubmissionMutation{}, CapabilityPreflightExecutionBinding{}, ErrCapabilityOperationSubmissionDisabled
	}
	mutation.Binding = binding
	return mutation, binding, nil
}

func validateExceptionalCapabilityExecutionBinding(
	binding CapabilityPreflightExecutionBinding,
	mutation capabilityOperationSubmissionMutation,
	action capability.ActionName,
) error {
	request := mutation.Request
	if binding.ClusterID != request.ClusterID || binding.ActorID != request.ActorID || binding.Action != action ||
		binding.RiskSetHash != request.Body.RiskSetHash || binding.PackageKey != normalizeCapabilityPreflightPackageKey(binding.PackageKey) ||
		binding.ExecutorRef == "" || binding.ExecutorCredentialVersion == "" || strings.TrimSpace(binding.ClusterUID) == "" ||
		strings.TrimSpace(binding.ActorUID) == "" || strings.TrimSpace(binding.ActorTenantUID) == "" || binding.PackageVersionID == 0 ||
		!capabilityPreflightUIDPattern.MatchString(binding.PreflightUID) || !capabilityPreflightUIDPattern.MatchString(binding.InstallationUID) ||
		binding.OwnershipEpoch == 0 || !safeCapabilityOperationKubernetesName(binding.Namespace) ||
		!safeCapabilityOperationKubernetesName(binding.ReleaseName) || !capabilityPreflightDigestPattern.MatchString(binding.ArtifactDigest) ||
		!capabilityPreflightDigestPattern.MatchString(binding.DisplayManifestDigest) ||
		!capabilityPreflightDigestPattern.MatchString(binding.ResourceBaselineHash) || binding.ExecutionBundleMAC == "" ||
		binding.ExecutionMACKeyVersion == "" {
		return ErrCapabilityOperationSubmissionPreflightMismatch
	}
	return nil
}

func exceptionalCapabilityOperationResult(
	installation model.Installation,
	operation model.Operation,
	replayed bool,
) CapabilityOperationSubmissionResult {
	return CapabilityOperationSubmissionResult{
		SchemaVersion:    capability.SchemaVersion,
		InstallationID:   installation.UID,
		InstallationETag: capability.ETag(installation.UID, installation.Generation, installation.UpdatedAt),
		OperationID:      operation.UID,
		Status:           operation.Status,
		Replayed:         replayed,
	}
}

func lockExceptionalCapabilityOwnership(tx *gorm.DB, scopeKey string) (model.EngineOwnership, error) {
	var ownership model.EngineOwnership
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("scope_key = ?", scopeKey).Take(&ownership).Error
	return ownership, err
}

func lockExceptionalCapabilityOperation(
	tx *gorm.DB,
	actorID uint64,
	scopeKey, idempotencyKey string,
) (model.Operation, error) {
	var operation model.Operation
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("operator_id = ? AND scope_key = ? AND idempotency_key = ?", actorID, scopeKey, idempotencyKey).
		Take(&operation).Error
	return operation, err
}

func lockExceptionalActiveOperation(tx *gorm.DB, scopeKey string) error {
	var operation model.Operation
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("scope_key = ? AND status IN ?", scopeKey, []model.OperationStatus{model.OperationStatusPending, model.OperationStatusRunning}).
		Order("id ASC").Take(&operation).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return ErrCapabilityOperationSubmissionInProgress
}
