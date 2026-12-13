// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/lifecycle"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrCapabilityOperationSubmissionDisabled              = errors.New("capability operation submission is disabled")
	ErrCapabilityOperationSubmissionInvalid               = errors.New("capability operation submission is invalid")
	ErrCapabilityOperationSubmissionInvalidIdempotencyKey = errors.New("capability operation submission idempotency key is invalid")
	ErrCapabilityOperationSubmissionPreflightMismatch     = errors.New("capability operation submission does not match preflight")
	ErrCapabilityOperationSubmissionPreflightConsumed     = errors.New("capability operation preflight is already consumed")
	ErrCapabilityOperationSubmissionIdempotencyConflict   = errors.New("capability operation idempotency key was reused")
	ErrCapabilityOperationSubmissionPreconditionRequired  = errors.New("capability operation precondition is required")
	ErrCapabilityOperationSubmissionPreconditionFailed    = errors.New("capability operation precondition failed")
	ErrCapabilityOperationSubmissionInstallationNotFound  = errors.New("capability installation was not found")
	ErrCapabilityOperationSubmissionInstallationExists    = errors.New("capability installation already exists")
	ErrCapabilityOperationSubmissionInProgress            = errors.New("another capability operation is active for this scope")
	ErrCapabilityOperationSubmissionRecoveryHold          = errors.New("capability installation is protected by a recovery hold")
	ErrCapabilityOperationSubmissionRecoveryRequired      = errors.New("capability installation has no active recovery hold")
	ErrCapabilityOperationSubmissionOwnershipConflict     = errors.New("capability installation is owned by another engine")
	ErrCapabilityOperationSubmissionRiskApproval          = errors.New("capability operation risk acknowledgement is incomplete")
	ErrCapabilityOperationSubmissionUnsafeEvidence        = errors.New("capability operation preflight evidence is unsafe")
)

var capabilityOperationSubmissionSafeMetadata = regexp.MustCompile(`^[\x20-\x7E]{1,120}$`)

// CapabilityOperationSubmissionBody is the complete public JSON body. Actor,
// executor, cluster, installation identity, CAS and idempotency data are owned
// by routing/authentication/headers and can never be supplied through JSON.
type CapabilityOperationSubmissionBody struct {
	Action               capability.ActionName `json:"action"`
	PreflightToken       string                `json:"preflightToken"`
	RequestHash          string                `json:"requestHash"`
	RiskSetHash          string                `json:"riskSetHash"`
	ExpectedGeneration   *uint64               `json:"expectedGeneration"`
	RiskAcknowledgements []string              `json:"riskAcknowledgements"`
	ActionSpec           json.RawMessage       `json:"actionSpec"`
}

type CapabilityOperationSubmissionRequest struct {
	ClusterID       uint64
	InstallationUID string
	ActorID         uint64
	ActorName       string
	IdempotencyKey  string
	IfMatch         string
	IfNoneMatch     string
	RequestID       string
	TraceID         string
	Body            CapabilityOperationSubmissionBody
}

type CapabilityOperationSubmissionResult struct {
	SchemaVersion    string                `json:"schemaVersion"`
	InstallationID   string                `json:"installationId"`
	InstallationETag string                `json:"installationEtag"`
	OperationID      string                `json:"operationId"`
	Status           model.OperationStatus `json:"status"`
	Replayed         bool                  `json:"replayed"`
}

type CapabilityOperationSubmissionTarget struct {
	ClusterID  uint64
	PackageKey string
}

// CapabilityOperationSubmissionGate is only configured by the isolated kind
// overlay. A nil/erroring gate and every unlisted exact pair fail closed.
type CapabilityOperationSubmissionGate interface {
	AllowsOperationSubmission(context.Context, uint64, string) (bool, error)
}

type StaticKindCapabilityOperationSubmissionGate struct {
	targets map[string]struct{}
}

func NewStaticKindCapabilityOperationSubmissionGate(targets ...CapabilityOperationSubmissionTarget) *StaticKindCapabilityOperationSubmissionGate {
	gate := &StaticKindCapabilityOperationSubmissionGate{targets: make(map[string]struct{}, len(targets))}
	for _, target := range targets {
		packageKey := normalizeCapabilityPreflightPackageKey(target.PackageKey)
		if target.ClusterID == 0 || !capabilityPreflightKeyPattern.MatchString(packageKey) {
			continue
		}
		gate.targets[capabilityOperationSubmissionGateKey(target.ClusterID, packageKey)] = struct{}{}
	}
	return gate
}

func (gate *StaticKindCapabilityOperationSubmissionGate) AllowsOperationSubmission(_ context.Context, clusterID uint64, packageKey string) (bool, error) {
	if gate == nil {
		return false, nil
	}
	_, allowed := gate.targets[capabilityOperationSubmissionGateKey(clusterID, normalizeCapabilityPreflightPackageKey(packageKey))]
	return allowed, nil
}

func capabilityOperationSubmissionGateKey(clusterID uint64, packageKey string) string {
	return strconv.FormatUint(clusterID, 10) + "\x00" + packageKey
}

type capabilityOperationPreflightBindingProvider interface {
	GetExecutionBindingForOperationSubmission(context.Context, uint64, uint64, string) (CapabilityPreflightExecutionBinding, error)
}

type capabilityOperationSubmissionMutation struct {
	Request        CapabilityOperationSubmissionRequest
	Binding        CapabilityPreflightExecutionBinding
	ExpectedETag   string
	ActionSpecJSON string
	RiskApprovals  []string
	SubmissionHash string
}

type capabilityOperationSubmissionMutationResult struct {
	Installation model.Installation
	Operation    model.Operation
	Replayed     bool
}

type capabilityOperationSubmissionStore interface {
	WithinTransaction(context.Context, func(capabilityOperationSubmissionTx) error) error
}

type capabilityOperationSubmissionTx interface {
	DatabaseTime() (time.Time, error)
	LockPreflight(string, uint64, uint64) (model.Preflight, error)
	LockPackageVersion(uint64) (model.PackageVersion, model.Package, error)
	LockInstallationByUID(uint64, string) (model.Installation, error)
	LockInstallationByTarget(uint64, string, string) (model.Installation, error)
	LockInstallationRevision(uint64, uint64) (model.Revision, error)
	LockInstallationRevisionByUID(uint64, string) (model.Revision, error)
	LockOwnership(string) (model.EngineOwnership, error)
	LockOrCreateOwnership(model.EngineOwnership) (model.EngineOwnership, error)
	LockRecoveryHold(string) (model.RecoveryHold, error)
	LockIdempotentOperation(uint64, string, string) (model.Operation, error)
	LockActiveOperation(string) (model.Operation, error)
	CreateInstallation(*model.Installation) error
	UpdateInstallation(*model.Installation, uint64) error
	CreateOperation(*model.Operation) error
	CreateOperationEvent(*model.OperationEvent) error
	CreateAuditOutbox(*model.AuditOutbox) error
	ConsumePreflight(uint64, uint64, time.Time) error
}

type CapabilityOperationSubmissionService struct {
	preflights capabilityOperationPreflightBindingProvider
	store      capabilityOperationSubmissionStore
	gate       CapabilityOperationSubmissionGate
}

var _ capabilityOperationPreflightBindingProvider = (*CapabilityPreflightService)(nil)
var _ capabilityOperationSubmissionStore = (*gormCapabilityOperationSubmissionStore)(nil)
var _ capabilityOperationSubmissionTx = (*gormCapabilityOperationSubmissionTx)(nil)

func NewCapabilityOperationSubmissionService(
	db *gorm.DB,
	preflights *CapabilityPreflightService,
	gate CapabilityOperationSubmissionGate,
) (*CapabilityOperationSubmissionService, error) {
	if db == nil || preflights == nil {
		return nil, errors.New("capability operation submission dependencies are incomplete")
	}
	return &CapabilityOperationSubmissionService{
		preflights: preflights,
		store:      &gormCapabilityOperationSubmissionStore{db: db},
		gate:       gate,
	}, nil
}

func newCapabilityOperationSubmissionServiceForTest(
	preflights capabilityOperationPreflightBindingProvider,
	store capabilityOperationSubmissionStore,
	gate CapabilityOperationSubmissionGate,
) *CapabilityOperationSubmissionService {
	return &CapabilityOperationSubmissionService{preflights: preflights, store: store, gate: gate}
}

func (service *CapabilityOperationSubmissionService) Submit(ctx context.Context, request CapabilityOperationSubmissionRequest) (CapabilityOperationSubmissionResult, error) {
	if service == nil || service.preflights == nil || service.store == nil {
		return CapabilityOperationSubmissionResult{}, errors.New("capability operation submission service is unavailable")
	}
	mutation, err := normalizeCapabilityOperationSubmission(request)
	if err != nil {
		return CapabilityOperationSubmissionResult{}, err
	}
	request = mutation.Request
	binding, err := service.preflights.GetExecutionBindingForOperationSubmission(ctx, request.ClusterID, request.ActorID, request.Body.PreflightToken)
	if err != nil {
		return CapabilityOperationSubmissionResult{}, err
	}
	if binding.ClusterID != request.ClusterID || binding.ActorID != request.ActorID || binding.Action != request.Body.Action ||
		binding.RiskSetHash != request.Body.RiskSetHash || binding.PackageKey != normalizeCapabilityPreflightPackageKey(binding.PackageKey) ||
		binding.ExecutorRef == "" || binding.ExecutorCredentialVersion == "" || binding.ClusterUID == "" || binding.ActorUID == "" ||
		binding.PackageVersionID == 0 || !capabilityPreflightUIDPattern.MatchString(binding.PreflightUID) ||
		!capabilityPreflightUIDPattern.MatchString(binding.InstallationUID) || binding.OwnershipEpoch == 0 ||
		!safeCapabilityOperationKubernetesName(binding.Namespace) || !safeCapabilityOperationKubernetesName(binding.ReleaseName) ||
		!capabilityPreflightDigestPattern.MatchString(binding.ArtifactDigest) || !capabilityPreflightDigestPattern.MatchString(binding.DisplayManifestDigest) ||
		!capabilityPreflightDigestPattern.MatchString(binding.ResourceBaselineHash) || binding.ExecutionBundleMAC == "" || binding.ExecutionMACKeyVersion == "" {
		return CapabilityOperationSubmissionResult{}, ErrCapabilityOperationSubmissionPreflightMismatch
	}
	if service.gate == nil {
		return CapabilityOperationSubmissionResult{}, ErrCapabilityOperationSubmissionDisabled
	}
	allowed, gateErr := service.gate.AllowsOperationSubmission(ctx, request.ClusterID, binding.PackageKey)
	if gateErr != nil {
		return CapabilityOperationSubmissionResult{}, fmt.Errorf("evaluate operation kind allowlist: %w", gateErr)
	}
	if !allowed {
		return CapabilityOperationSubmissionResult{}, ErrCapabilityOperationSubmissionDisabled
	}
	mutation.Binding = binding

	var stored capabilityOperationSubmissionMutationResult
	err = service.store.WithinTransaction(ctx, func(tx capabilityOperationSubmissionTx) error {
		result, submitErr := submitCapabilityOperationTransaction(tx, mutation)
		if submitErr == nil {
			stored = result
		}
		return submitErr
	})
	if err != nil {
		return CapabilityOperationSubmissionResult{}, normalizeCapabilityOperationSubmissionDatabaseError(err)
	}
	return CapabilityOperationSubmissionResult{
		SchemaVersion:    capability.SchemaVersion,
		InstallationID:   stored.Installation.UID,
		InstallationETag: capability.ETag(stored.Installation.UID, stored.Installation.Generation, stored.Installation.UpdatedAt),
		OperationID:      stored.Operation.UID,
		Status:           stored.Operation.Status,
		Replayed:         stored.Replayed,
	}, nil
}

func normalizeCapabilityOperationSubmission(request CapabilityOperationSubmissionRequest) (capabilityOperationSubmissionMutation, error) {
	request.ActorName = strings.TrimSpace(request.ActorName)
	request.IdempotencyKey = strings.TrimSpace(request.IdempotencyKey)
	request.InstallationUID = strings.ToUpper(strings.TrimSpace(request.InstallationUID))
	request.RequestID = strings.TrimSpace(request.RequestID)
	request.TraceID = strings.TrimSpace(request.TraceID)
	request.Body.PreflightToken = strings.TrimSpace(request.Body.PreflightToken)
	request.Body.RequestHash = strings.ToLower(strings.TrimSpace(request.Body.RequestHash))
	request.Body.RiskSetHash = strings.ToLower(strings.TrimSpace(request.Body.RiskSetHash))

	if request.ClusterID == 0 || request.ActorID == 0 || request.ActorName == "" || len(request.ActorName) > 160 ||
		!capabilityOperationSubmissionSafeMetadata.MatchString(request.RequestID) || len(request.TraceID) > 120 ||
		(request.TraceID != "" && !capabilityOperationSubmissionSafeMetadata.MatchString(request.TraceID)) ||
		request.Body.PreflightToken == "" || len(request.Body.PreflightToken) > 1024 || request.Body.ExpectedGeneration == nil ||
		!capabilityPreflightDigestPattern.MatchString(request.Body.RequestHash) || !capabilityPreflightDigestPattern.MatchString(request.Body.RiskSetHash) ||
		!capabilityPreflightActionAllowed(request.Body.Action) {
		return capabilityOperationSubmissionMutation{}, ErrCapabilityOperationSubmissionInvalid
	}
	if capability.ValidateIdempotencyKey(request.IdempotencyKey) != nil {
		return capabilityOperationSubmissionMutation{}, ErrCapabilityOperationSubmissionInvalidIdempotencyKey
	}

	expectedETag := ""
	if request.Body.Action == capability.ActionInstallationInstall {
		if request.InstallationUID != "" || strings.TrimSpace(request.IfMatch) != "" || strings.TrimSpace(request.IfNoneMatch) != "*" || *request.Body.ExpectedGeneration != 0 {
			return capabilityOperationSubmissionMutation{}, ErrCapabilityOperationSubmissionPreconditionRequired
		}
	} else {
		if !capabilityPreflightUIDPattern.MatchString(request.InstallationUID) || strings.TrimSpace(request.IfNoneMatch) != "" {
			return capabilityOperationSubmissionMutation{}, ErrCapabilityOperationSubmissionPreconditionRequired
		}
		var err error
		expectedETag, err = capability.ParseIfMatch(request.IfMatch)
		if err != nil {
			return capabilityOperationSubmissionMutation{}, ErrCapabilityOperationSubmissionPreconditionRequired
		}
	}

	actionSpec, actionSpecValue, err := canonicalCapabilityPreflightJSONObject(request.Body.ActionSpec)
	if err != nil || capabilityOperationSubmissionContainsSensitiveKey(actionSpecValue) {
		return capabilityOperationSubmissionMutation{}, ErrCapabilityOperationSubmissionInvalid
	}
	if len(actionSpec) > 64*1024 {
		return capabilityOperationSubmissionMutation{}, ErrCapabilityOperationSubmissionInvalid
	}
	if err := validateCapabilityOperationActionSpec(request.Body.Action, actionSpecValue); err != nil {
		return capabilityOperationSubmissionMutation{}, err
	}
	approvals, err := normalizeCapabilityOperationRiskApprovals(request.Body.RiskAcknowledgements)
	if err != nil {
		return capabilityOperationSubmissionMutation{}, err
	}
	request.Body.ActionSpec = json.RawMessage(actionSpec)
	request.Body.RiskAcknowledgements = approvals
	return capabilityOperationSubmissionMutation{
		Request: request, ExpectedETag: expectedETag, ActionSpecJSON: string(actionSpec),
		RiskApprovals: approvals, SubmissionHash: request.Body.RequestHash,
	}, nil
}

func normalizeCapabilityOperationRiskApprovals(values []string) ([]string, error) {
	result := make([]string, 0, len(values))
	seen := map[string]struct{}{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if !capabilityPreflightSafeCode.MatchString(value) {
			return nil, ErrCapabilityOperationSubmissionInvalid
		}
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	sort.Strings(result)
	return result, nil
}

func capabilityOperationSubmissionContainsSensitiveKey(value any) bool {
	var walk func(any) bool
	walk = func(current any) bool {
		switch typed := current.(type) {
		case map[string]any:
			for key, child := range typed {
				normalized := strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(key, "_", ""), "-", ""))
				for _, fragment := range []string{"secret", "password", "token", "credential", "executor", "privatekey"} {
					if strings.Contains(normalized, fragment) {
						return true
					}
				}
				if walk(child) {
					return true
				}
			}
		case []any:
			for _, child := range typed {
				if walk(child) {
					return true
				}
			}
		}
		return false
	}
	return walk(value)
}

func submitCapabilityOperationTransaction(tx capabilityOperationSubmissionTx, mutation capabilityOperationSubmissionMutation) (capabilityOperationSubmissionMutationResult, error) {
	now, err := tx.DatabaseTime()
	if err != nil {
		return capabilityOperationSubmissionMutationResult{}, err
	}
	request, binding := mutation.Request, mutation.Binding
	scopeKey := capabilityOperationOwnershipKey(request.ClusterID, binding.Namespace, binding.ReleaseName)

	// Every transaction which can contend with a terminal worker follows the
	// same global lock order: Ownership -> Operation -> OperationLock ->
	// Installation -> Preflight / PackageVersion / Revision. The verified
	// preflight binding carries the immutable namespace/release pair so the
	// scope can be resolved before locking the receipt itself. The receipt is
	// fully revalidated after it is locked below.
	ownership, ownershipExists, err := lockCapabilityOperationSubmissionOwnership(tx, mutation, scopeKey, now)
	if err != nil {
		return capabilityOperationSubmissionMutationResult{}, err
	}

	existing, err := tx.LockIdempotentOperation(request.ActorID, scopeKey, request.IdempotencyKey)
	existingOperation := err == nil
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return capabilityOperationSubmissionMutationResult{}, err
	}
	activeOperation := false
	if !existingOperation {
		if _, err := tx.LockActiveOperation(scopeKey); err == nil {
			activeOperation = true
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return capabilityOperationSubmissionMutationResult{}, err
		}
	}

	target := capabilityOperationSubmissionTarget{Namespace: binding.Namespace, ReleaseName: binding.ReleaseName}
	installation, installationExists, err := lockCapabilityOperationInstallation(tx, mutation, target)
	if err != nil {
		return capabilityOperationSubmissionMutationResult{}, err
	}
	if installationExists && installation.OwnershipKey != scopeKey {
		return capabilityOperationSubmissionMutationResult{}, ErrCapabilityOperationSubmissionOwnershipConflict
	}

	receipt, err := tx.LockPreflight(binding.PreflightUID, request.ClusterID, request.ActorID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return capabilityOperationSubmissionMutationResult{}, ErrCapabilityPreflightNotFound
		}
		return capabilityOperationSubmissionMutationResult{}, err
	}
	if err := validateLockedCapabilityPreflightBinding(receipt, binding, mutation); err != nil {
		return capabilityOperationSubmissionMutationResult{}, err
	}

	target, err = parseCapabilityOperationSubmissionTarget(receipt)
	if err != nil {
		return capabilityOperationSubmissionMutationResult{}, err
	}
	if target.Namespace != binding.Namespace || target.ReleaseName != binding.ReleaseName ||
		!capabilityOperationActionSpecBound(mutation.ActionSpecJSON, receipt.TargetJSON) {
		return capabilityOperationSubmissionMutationResult{}, ErrCapabilityOperationSubmissionPreflightMismatch
	}
	if existingOperation {
		if err := validateCapabilityOperationIdempotentReplay(existing, receipt, mutation, binding, target, installation, installationExists); err != nil {
			return capabilityOperationSubmissionMutationResult{}, err
		}
		return capabilityOperationSubmissionMutationResult{Installation: installation, Operation: existing, Replayed: true}, nil
	}
	if !now.Before(receipt.ExpiresAt.UTC()) {
		return capabilityOperationSubmissionMutationResult{}, ErrCapabilityPreflightExpired
	}
	version, pkg, err := tx.LockPackageVersion(receipt.PackageVersionID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return capabilityOperationSubmissionMutationResult{}, ErrCapabilityOperationSubmissionPreflightMismatch
		}
		return capabilityOperationSubmissionMutationResult{}, err
	}
	if version.PackageID != pkg.ID || pkg.PackageKey != binding.PackageKey || version.ArtifactDigest != receipt.ArtifactDigest ||
		!capabilityPreflightUIDPattern.MatchString(version.UID) || version.Status != model.PackageLifecycleStatusActive ||
		pkg.LifecycleStatus != model.PackageLifecycleStatusActive {
		return capabilityOperationSubmissionMutationResult{}, ErrCapabilityOperationSubmissionPreflightMismatch
	}
	if target.OwnershipEpoch != ownership.OwnershipEpoch {
		return capabilityOperationSubmissionMutationResult{}, ErrCapabilityOperationSubmissionPreflightMismatch
	}
	if err := validateCapabilityOperationInstallationBinding(mutation, receipt, pkg, target, installation, installationExists); err != nil {
		return capabilityOperationSubmissionMutationResult{}, err
	}
	if receipt.ConsumedOperationID != nil || receipt.ConsumedAt != nil {
		return capabilityOperationSubmissionMutationResult{}, ErrCapabilityOperationSubmissionPreflightConsumed
	}
	if receipt.RenderContextHash != request.Body.RequestHash || receipt.BaseGeneration != *request.Body.ExpectedGeneration {
		return capabilityOperationSubmissionMutationResult{}, ErrCapabilityOperationSubmissionPreflightMismatch
	}
	if err := validateCapabilityOperationRiskApprovals(receipt.ResultJSON, receipt.RiskSetHash, mutation.RiskApprovals, true); err != nil {
		return capabilityOperationSubmissionMutationResult{}, err
	}
	if request.Body.Action == capability.ActionInstallationInstall && installationExists {
		return capabilityOperationSubmissionMutationResult{}, ErrCapabilityOperationSubmissionInstallationExists
	}
	if installationExists && capabilityOperationUsesManagedHelmState(request.Body.Action) {
		if err := validateCapabilityOperationMutableState(tx, mutation, receipt, version, installation); err != nil {
			return capabilityOperationSubmissionMutationResult{}, err
		}
	}

	if err := validateCapabilityOperationCAS(mutation, receipt, installation, installationExists); err != nil {
		return capabilityOperationSubmissionMutationResult{}, err
	}
	if !ownershipExists || ownership.Owner != model.EngineOwnerNew || ownership.OwnershipEpoch == 0 {
		return capabilityOperationSubmissionMutationResult{}, ErrCapabilityOperationSubmissionOwnershipConflict
	}
	if err := validateCapabilityOperationRecoveryHold(tx, scopeKey, request.Body.Action); err != nil {
		return capabilityOperationSubmissionMutationResult{}, err
	}
	if activeOperation {
		return capabilityOperationSubmissionMutationResult{}, ErrCapabilityOperationSubmissionInProgress
	}

	baseGeneration := uint64(0)
	if installationExists {
		baseGeneration = installation.Generation
	}
	if baseGeneration == ^uint64(0) {
		return capabilityOperationSubmissionMutationResult{}, ErrCapabilityOperationSubmissionPreconditionFailed
	}
	desiredGeneration := baseGeneration + 1
	if !installationExists {
		installation = model.Installation{
			CapabilityV2Identity: model.CapabilityV2Identity{UID: target.InstallationUID},
			ClusterID:            request.ClusterID, PackageID: pkg.ID, ReleaseName: target.ReleaseName, Namespace: target.Namespace,
			ManagementMode: model.InstallationManagementModeManaged, LifecycleStatus: model.InstallationLifecycleStatusPending,
			DesiredPackageVersionID: &version.ID, NextRevisionNumber: 1, Generation: desiredGeneration,
			ObservedGeneration: 0, SyncStatus: "Pending", HealthStatus: "Unknown", OwnershipKey: scopeKey,
			CreatedBy: request.ActorID, UpdatedBy: request.ActorID,
			CapabilityV2Timestamps: model.CapabilityV2Timestamps{CreatedAt: now, UpdatedAt: now},
		}
		if err := tx.CreateInstallation(&installation); err != nil {
			return capabilityOperationSubmissionMutationResult{}, err
		}
	} else {
		installation.Generation = desiredGeneration
		installation.DesiredPackageVersionID = &version.ID
		installation.LifecycleStatus = model.InstallationLifecycleStatusPending
		installation.SyncStatus = "Pending"
		installation.UpdatedBy = request.ActorID
		installation.UpdatedAt = now
		if err := tx.UpdateInstallation(&installation, baseGeneration); err != nil {
			return capabilityOperationSubmissionMutationResult{}, err
		}
	}

	operation, err := buildCapabilityOperationSubmissionRecords(mutation, receipt, installation, ownership, now)
	if err != nil {
		return capabilityOperationSubmissionMutationResult{}, err
	}
	if err := tx.CreateOperation(&operation); err != nil {
		return capabilityOperationSubmissionMutationResult{}, err
	}
	event, outbox, err := buildCapabilityOperationSubmissionEventAndOutbox(operation, pkg.PackageKey, request, now)
	if err != nil {
		return capabilityOperationSubmissionMutationResult{}, err
	}
	if err := tx.CreateOperationEvent(&event); err != nil {
		return capabilityOperationSubmissionMutationResult{}, err
	}
	if err := tx.CreateAuditOutbox(&outbox); err != nil {
		return capabilityOperationSubmissionMutationResult{}, err
	}
	if err := tx.ConsumePreflight(receipt.ID, operation.ID, now); err != nil {
		return capabilityOperationSubmissionMutationResult{}, err
	}
	return capabilityOperationSubmissionMutationResult{Installation: installation, Operation: operation}, nil
}

type capabilityOperationSubmissionTarget struct {
	ReleaseName     string
	Namespace       string
	InstallationUID string
	OwnershipEpoch  uint64
	ExecutorRef     string
	ExecutorVersion string
}

func parseCapabilityOperationSubmissionTarget(receipt model.Preflight) (capabilityOperationSubmissionTarget, error) {
	var target struct {
		ReleaseName    string `json:"releaseName"`
		Namespace      string `json:"namespace"`
		InstallationID string `json:"installationId"`
	}
	var command struct {
		ReleaseName          string            `json:"releaseName"`
		Namespace            string            `json:"namespace"`
		OwnershipAnnotations map[string]string `json:"ownershipAnnotations"`
		Executor             struct {
			Ref               string `json:"ref"`
			CredentialVersion string `json:"credentialVersion"`
		} `json:"executor"`
	}
	if json.Unmarshal([]byte(receipt.TargetJSON), &target) != nil || json.Unmarshal([]byte(receipt.CanonicalCommandJSONRedacted), &command) != nil {
		return capabilityOperationSubmissionTarget{}, ErrCapabilityOperationSubmissionUnsafeEvidence
	}
	if target.ReleaseName == "" {
		target.ReleaseName = command.ReleaseName
	}
	if target.Namespace == "" {
		target.Namespace = command.Namespace
	}
	if target.ReleaseName != command.ReleaseName || target.Namespace != command.Namespace || !safeCapabilityOperationKubernetesName(target.ReleaseName) || !safeCapabilityOperationKubernetesName(target.Namespace) {
		return capabilityOperationSubmissionTarget{}, ErrCapabilityOperationSubmissionUnsafeEvidence
	}
	plannedInstallationUID := strings.ToUpper(strings.TrimSpace(command.OwnershipAnnotations[lifecycle.AnnotationInstallationUID]))
	targetInstallationUID := strings.ToUpper(strings.TrimSpace(target.InstallationID))
	ownershipEpoch, epochErr := strconv.ParseUint(strings.TrimSpace(command.OwnershipAnnotations[lifecycle.AnnotationOwnershipEpoch]), 10, 64)
	if len(command.OwnershipAnnotations) != 2 || !capabilityPreflightUIDPattern.MatchString(plannedInstallationUID) || epochErr != nil || ownershipEpoch == 0 {
		return capabilityOperationSubmissionTarget{}, ErrCapabilityOperationSubmissionUnsafeEvidence
	}
	if capability.ActionName(receipt.Action) == capability.ActionInstallationInstall {
		if targetInstallationUID != "" {
			return capabilityOperationSubmissionTarget{}, ErrCapabilityOperationSubmissionUnsafeEvidence
		}
	} else if targetInstallationUID != plannedInstallationUID {
		return capabilityOperationSubmissionTarget{}, ErrCapabilityOperationSubmissionUnsafeEvidence
	}
	return capabilityOperationSubmissionTarget{
		ReleaseName: target.ReleaseName, Namespace: target.Namespace,
		InstallationUID: plannedInstallationUID, OwnershipEpoch: ownershipEpoch,
		ExecutorRef: command.Executor.Ref, ExecutorVersion: command.Executor.CredentialVersion,
	}, nil
}

func safeCapabilityOperationKubernetesName(value string) bool {
	if value == "" || len(value) > 253 || strings.TrimSpace(value) != value {
		return false
	}
	parts := strings.Split(value, ".")
	for _, part := range parts {
		if part == "" || len(part) > 63 || part[0] == '-' || part[len(part)-1] == '-' {
			return false
		}
		for _, character := range part {
			if !(character >= 'a' && character <= 'z') && !(character >= '0' && character <= '9') && character != '-' {
				return false
			}
		}
	}
	return true
}

func validateLockedCapabilityPreflightBinding(receipt model.Preflight, binding CapabilityPreflightExecutionBinding, mutation capabilityOperationSubmissionMutation) error {
	request := mutation.Request
	if receipt.UID != binding.PreflightUID || receipt.ClusterID != request.ClusterID || receipt.OperatorID != request.ActorID ||
		receipt.Action != string(request.Body.Action) || receipt.PackageVersionID != binding.PackageVersionID ||
		receipt.ArtifactDigest != binding.ArtifactDigest || receipt.DisplayManifestDigest != binding.DisplayManifestDigest ||
		receipt.ResourceBaselineHash != binding.ResourceBaselineHash || receipt.RiskSetHash != binding.RiskSetHash ||
		receipt.ExecutionBundleMAC != binding.ExecutionBundleMAC || receipt.MACKeyVersion != binding.ExecutionMACKeyVersion ||
		receipt.ExpiresAt.UTC().Unix() != binding.ExpiresAt.UTC().Unix() {
		return ErrCapabilityOperationSubmissionPreflightMismatch
	}
	target, err := parseCapabilityOperationSubmissionTarget(receipt)
	if err != nil || target.ExecutorRef != binding.ExecutorRef || target.ExecutorVersion != binding.ExecutorCredentialVersion ||
		target.InstallationUID != binding.InstallationUID || target.OwnershipEpoch != binding.OwnershipEpoch {
		return ErrCapabilityOperationSubmissionPreflightMismatch
	}
	if err := validateCapabilityOperationRiskApprovals(receipt.ResultJSON, receipt.RiskSetHash, nil, false); err != nil {
		return err
	}
	return nil
}

func validateCapabilityOperationIdempotentReplay(
	existing model.Operation,
	receipt model.Preflight,
	mutation capabilityOperationSubmissionMutation,
	binding CapabilityPreflightExecutionBinding,
	target capabilityOperationSubmissionTarget,
	installation model.Installation,
	installationExists bool,
) error {
	request := mutation.Request
	if !installationExists || existing.ID == 0 || existing.OperatorID != request.ActorID || existing.ScopeKey != installation.OwnershipKey ||
		existing.TargetType != "installation" || existing.TargetUID != installation.UID || existing.Action != string(request.Body.Action) ||
		existing.IdempotencyKey != request.IdempotencyKey || existing.RequestHash != mutation.SubmissionHash ||
		receipt.RenderContextHash != mutation.SubmissionHash || receipt.BaseGeneration != *request.Body.ExpectedGeneration ||
		receipt.ConsumedOperationID == nil || *receipt.ConsumedOperationID != existing.ID || receipt.ConsumedAt == nil ||
		target.InstallationUID != installation.UID || installation.ClusterID != request.ClusterID ||
		installation.Namespace != target.Namespace || installation.ReleaseName != target.ReleaseName ||
		installation.Generation != existing.DesiredGeneration ||
		existing.ClusterID == nil || *existing.ClusterID != request.ClusterID ||
		existing.DesiredGeneration != receipt.BaseGeneration+1 {
		return ErrCapabilityOperationSubmissionIdempotencyConflict
	}
	var command struct {
		SchemaVersion             string                `json:"schemaVersion"`
		PreflightUID              string                `json:"preflightUid"`
		PackageKey                string                `json:"packageKey"`
		PackageVersionInternalID  uint64                `json:"packageVersionInternalId"`
		Action                    capability.ActionName `json:"action"`
		ActionSpec                json.RawMessage       `json:"actionSpec"`
		RiskAcknowledgements      []string              `json:"riskAcknowledgements"`
		ExecutorRef               string                `json:"executorRef"`
		ExecutorCredentialVersion string                `json:"executorCredentialVersion"`
	}
	decoder := json.NewDecoder(strings.NewReader(existing.CommandJSONRedacted))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&command); err != nil {
		return ErrCapabilityOperationSubmissionIdempotencyConflict
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return ErrCapabilityOperationSubmissionIdempotencyConflict
	}
	canonicalSpec, _, err := canonicalCapabilityPreflightJSONObject(command.ActionSpec)
	if err != nil || string(canonicalSpec) != mutation.ActionSpecJSON ||
		command.SchemaVersion != capability.SchemaVersion || command.PreflightUID != receipt.UID ||
		command.PackageKey != binding.PackageKey || command.PackageVersionInternalID != receipt.PackageVersionID ||
		command.Action != request.Body.Action || command.ExecutorRef != binding.ExecutorRef ||
		command.ExecutorCredentialVersion != binding.ExecutorCredentialVersion ||
		!equalCapabilityOperationStrings(command.RiskAcknowledgements, mutation.RiskApprovals) {
		return ErrCapabilityOperationSubmissionIdempotencyConflict
	}
	return nil
}

func equalCapabilityOperationStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func validateCapabilityOperationRiskApprovals(resultJSON, expectedHash string, approvals []string, requireApprovals bool) error {
	var result struct {
		Risks []lifecycle.Risk `json:"risks"`
	}
	if json.Unmarshal([]byte(resultJSON), &result) != nil || lifecycle.RiskSetHash(result.Risks) != expectedHash {
		return ErrCapabilityOperationSubmissionUnsafeEvidence
	}
	known, required := map[string]struct{}{}, map[string]struct{}{}
	for _, risk := range result.Risks {
		if !capabilityPreflightSafeCode.MatchString(risk.Code) {
			return ErrCapabilityOperationSubmissionUnsafeEvidence
		}
		known[risk.Code] = struct{}{}
		if risk.RequiresApproval {
			required[risk.Code] = struct{}{}
		}
	}
	if !requireApprovals {
		return nil
	}
	for _, approval := range approvals {
		if _, exists := known[approval]; !exists {
			return ErrCapabilityOperationSubmissionRiskApproval
		}
		delete(required, approval)
	}
	if len(required) != 0 {
		return ErrCapabilityOperationSubmissionRiskApproval
	}
	return nil
}

func capabilityOperationActionSpecBound(actionSpecJSON, targetJSON string) bool {
	var spec, target map[string]any
	if json.Unmarshal([]byte(actionSpecJSON), &spec) != nil || json.Unmarshal([]byte(targetJSON), &target) != nil {
		return false
	}
	nested, hasNested := target["actionSpec"]
	if !hasNested {
		return len(spec) == 0
	}
	left, leftErr := json.Marshal(spec)
	right, rightErr := json.Marshal(nested)
	return leftErr == nil && rightErr == nil && bytes.Equal(left, right)
}

func validateCapabilityOperationActionSpec(action capability.ActionName, spec map[string]any) error {
	if spec == nil {
		return ErrCapabilityOperationSubmissionInvalid
	}
	allowed := map[string]struct{}{"failurePolicy": {}}
	requireSafeUID := func(key string) bool {
		value, ok := spec[key].(string)
		return ok && value == strings.ToUpper(strings.TrimSpace(value)) && capabilityPreflightUIDPattern.MatchString(value)
	}
	switch action {
	case capability.ActionInstallationInstall:
	case capability.ActionInstallationUpgrade:
		allowed["targetPackageVersionId"] = struct{}{}
		if !requireSafeUID("targetPackageVersionId") {
			return ErrCapabilityOperationSubmissionInvalid
		}
	case capability.ActionInstallationRollback:
		allowed["targetRevisionId"] = struct{}{}
		if !requireSafeUID("targetRevisionId") {
			return ErrCapabilityOperationSubmissionInvalid
		}
	case capability.ActionInstallationReconcile:
		allowed["strategy"] = struct{}{}
		allowed["expectedDisplayManifestDigest"] = struct{}{}
		strategy, strategyOK := spec["strategy"].(string)
		digest, digestOK := spec["expectedDisplayManifestDigest"].(string)
		if !strategyOK || strategy != "apply" || !digestOK || !capabilityPreflightDigestPattern.MatchString(digest) {
			return ErrCapabilityOperationSubmissionInvalid
		}
	case capability.ActionInstallationUninstall:
		allowed["mode"] = struct{}{}
		allowed["confirmedReleaseName"] = struct{}{}
		allowed["retention"] = struct{}{}
		mode, modeOK := spec["mode"].(string)
		confirmed, confirmedOK := spec["confirmedReleaseName"].(string)
		retention, retentionOK := spec["retention"].(map[string]any)
		if !modeOK || mode != "workloads" || !confirmedOK || !safeCapabilityOperationKubernetesName(confirmed) ||
			!retentionOK || !validCapabilityOperationConservativeRetention(retention) {
			return ErrCapabilityOperationSubmissionInvalid
		}
	case capability.ActionInstallationMigrate, capability.ActionInstallationResolveRecovery:
		// Dedicated ownership/recovery paths validate their private action specs.
		return nil
	default:
		return ErrCapabilityOperationSubmissionInvalid
	}
	for key := range spec {
		if _, ok := allowed[key]; !ok {
			return ErrCapabilityOperationSubmissionInvalid
		}
	}
	if policy, exists := spec["failurePolicy"]; exists && !validCapabilityOperationFailurePolicy(policy) {
		return ErrCapabilityOperationSubmissionInvalid
	}
	return nil
}

func validCapabilityOperationFailurePolicy(value any) bool {
	policy, ok := value.(map[string]any)
	if !ok || len(policy) != 1 {
		return false
	}
	raw, ok := policy["timeoutSeconds"].(json.Number)
	if !ok {
		return false
	}
	seconds, err := raw.Int64()
	return err == nil && seconds >= 1 && seconds <= int64(lifecycle.MaximumHelmMutationTimeout/time.Second)
}

func validCapabilityOperationConservativeRetention(retention map[string]any) bool {
	if len(retention) != 4 {
		return false
	}
	for _, key := range []string{"pvc", "crd", "namespace", "sharedRbac"} {
		value, ok := retention[key].(bool)
		if !ok || !value {
			return false
		}
	}
	return true
}

func capabilityOperationUsesManagedHelmState(action capability.ActionName) bool {
	switch action {
	case capability.ActionInstallationUpgrade,
		capability.ActionInstallationRollback,
		capability.ActionInstallationReconcile,
		capability.ActionInstallationUninstall:
		return true
	default:
		return false
	}
}

func validateCapabilityOperationMutableState(
	tx capabilityOperationSubmissionTx,
	mutation capabilityOperationSubmissionMutation,
	receipt model.Preflight,
	version model.PackageVersion,
	installation model.Installation,
) error {
	if installation.ManagementMode != model.InstallationManagementModeManaged ||
		installation.LifecycleStatus != model.InstallationLifecycleStatusInstalled ||
		installation.CurrentRevisionID == nil || installation.ObservedGeneration != installation.Generation ||
		installation.NextRevisionNumber == 0 || receipt.BaseRevisionID == nil ||
		*receipt.BaseRevisionID != *installation.CurrentRevisionID {
		return ErrCapabilityOperationSubmissionPreconditionFailed
	}
	base, err := tx.LockInstallationRevision(installation.ID, *installation.CurrentRevisionID)
	if err != nil || base.ID != *installation.CurrentRevisionID || base.InstallationID != installation.ID ||
		!capabilityPreflightUIDPattern.MatchString(base.UID) || !capabilityPreflightDigestPattern.MatchString(base.ArtifactDigest) {
		return ErrCapabilityOperationSubmissionPreconditionFailed
	}
	var spec map[string]any
	if err := json.Unmarshal([]byte(mutation.ActionSpecJSON), &spec); err != nil {
		return ErrCapabilityOperationSubmissionInvalid
	}
	switch mutation.Request.Body.Action {
	case capability.ActionInstallationUpgrade:
		if spec["targetPackageVersionId"] != version.UID {
			return ErrCapabilityOperationSubmissionPreflightMismatch
		}
	case capability.ActionInstallationRollback:
		targetUID, _ := spec["targetRevisionId"].(string)
		target, targetErr := tx.LockInstallationRevisionByUID(installation.ID, targetUID)
		if targetErr != nil || target.ID == base.ID || target.InstallationID != installation.ID ||
			target.PackageVersionID != version.ID || target.ArtifactDigest != receipt.ArtifactDigest ||
			target.HelmRevision == nil || *target.HelmRevision == 0 {
			return ErrCapabilityOperationSubmissionPreconditionFailed
		}
	case capability.ActionInstallationReconcile:
		if base.PackageVersionID != version.ID || base.ArtifactDigest != receipt.ArtifactDigest ||
			spec["expectedDisplayManifestDigest"] != base.DisplayManifestDigest {
			return ErrCapabilityOperationSubmissionPreflightMismatch
		}
	case capability.ActionInstallationUninstall:
		if base.PackageVersionID != version.ID || base.ArtifactDigest != receipt.ArtifactDigest ||
			spec["confirmedReleaseName"] != installation.ReleaseName {
			return ErrCapabilityOperationSubmissionPreflightMismatch
		}
	default:
		return ErrCapabilityOperationSubmissionInvalid
	}
	return nil
}

func lockCapabilityOperationInstallation(tx capabilityOperationSubmissionTx, mutation capabilityOperationSubmissionMutation, target capabilityOperationSubmissionTarget) (model.Installation, bool, error) {
	request := mutation.Request
	if request.Body.Action == capability.ActionInstallationInstall {
		installation, err := tx.LockInstallationByTarget(request.ClusterID, target.Namespace, target.ReleaseName)
		if err == nil {
			return installation, true, nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return model.Installation{}, false, err
		}
		return model.Installation{}, false, nil
	}
	installation, err := tx.LockInstallationByUID(request.ClusterID, request.InstallationUID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.Installation{}, false, ErrCapabilityOperationSubmissionInstallationNotFound
	}
	if err != nil {
		return model.Installation{}, false, err
	}
	return installation, true, nil
}

func validateCapabilityOperationInstallationBinding(
	mutation capabilityOperationSubmissionMutation,
	receipt model.Preflight,
	pkg model.Package,
	target capabilityOperationSubmissionTarget,
	installation model.Installation,
	installationExists bool,
) error {
	if !installationExists {
		if mutation.Request.Body.Action != capability.ActionInstallationInstall || receipt.InstallationID != nil || receipt.BaseGeneration != 0 ||
			!capabilityPreflightUIDPattern.MatchString(target.InstallationUID) {
			return ErrCapabilityOperationSubmissionPreflightMismatch
		}
		return nil
	}
	if installation.ClusterID != mutation.Request.ClusterID || installation.PackageID != pkg.ID ||
		installation.Namespace != target.Namespace || installation.ReleaseName != target.ReleaseName || installation.UID != target.InstallationUID {
		if mutation.Request.Body.Action == capability.ActionInstallationInstall {
			return ErrCapabilityOperationSubmissionInstallationExists
		}
		return ErrCapabilityOperationSubmissionPreflightMismatch
	}
	if mutation.Request.Body.Action != capability.ActionInstallationInstall &&
		(receipt.InstallationID == nil || *receipt.InstallationID != installation.ID) {
		return ErrCapabilityOperationSubmissionPreflightMismatch
	}
	return nil
}

func validateCapabilityOperationCAS(mutation capabilityOperationSubmissionMutation, receipt model.Preflight, installation model.Installation, exists bool) error {
	if !exists {
		if mutation.Request.Body.Action != capability.ActionInstallationInstall || receipt.BaseGeneration != 0 || *mutation.Request.Body.ExpectedGeneration != 0 {
			return ErrCapabilityOperationSubmissionPreconditionFailed
		}
		return nil
	}
	if installation.Generation != receipt.BaseGeneration || installation.Generation != *mutation.Request.Body.ExpectedGeneration {
		return ErrCapabilityOperationSubmissionPreconditionFailed
	}
	actual := capability.ETag(installation.UID, installation.Generation, installation.UpdatedAt)
	if mutation.ExpectedETag == "" || !bytes.Equal([]byte(actual), []byte(mutation.ExpectedETag)) {
		return ErrCapabilityOperationSubmissionPreconditionFailed
	}
	return nil
}

func lockCapabilityOperationOwnership(tx capabilityOperationSubmissionTx, scopeKey string) (model.EngineOwnership, bool, error) {
	ownership, err := tx.LockOwnership(scopeKey)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.EngineOwnership{}, false, nil
	}
	return ownership, err == nil, err
}

func lockCapabilityOperationSubmissionOwnership(
	tx capabilityOperationSubmissionTx,
	mutation capabilityOperationSubmissionMutation,
	scopeKey string,
	now time.Time,
) (model.EngineOwnership, bool, error) {
	if mutation.Request.Body.Action != capability.ActionInstallationInstall {
		ownership, exists, err := lockCapabilityOperationOwnership(tx, scopeKey)
		if err != nil {
			return model.EngineOwnership{}, false, err
		}
		if !exists {
			return model.EngineOwnership{}, false, ErrCapabilityOperationSubmissionOwnershipConflict
		}
		return ownership, true, nil
	}
	ownership, err := tx.LockOrCreateOwnership(model.EngineOwnership{
		ScopeKey: scopeKey, Owner: model.EngineOwnerNew, OwnershipEpoch: 1,
		UpdatedAt: now, UpdatedBy: mutation.Request.ActorID,
	})
	if err != nil {
		return model.EngineOwnership{}, false, err
	}
	return ownership, true, nil
}

func validateCapabilityOperationRecoveryHold(tx capabilityOperationSubmissionTx, scopeKey string, action capability.ActionName) error {
	hold, err := tx.LockRecoveryHold(scopeKey)
	active := err == nil && hold.Status == model.RecoveryHoldStatusActive
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	if action == capability.ActionInstallationResolveRecovery {
		if !active {
			return ErrCapabilityOperationSubmissionRecoveryRequired
		}
		return nil
	}
	if active {
		return ErrCapabilityOperationSubmissionRecoveryHold
	}
	return nil
}

func capabilityOperationOwnershipKey(clusterID uint64, namespace, releaseName string) string {
	digest := sha256.Sum256([]byte(strconv.FormatUint(clusterID, 10) + "\x00" + namespace + "\x00" + releaseName))
	return "installation:" + hex.EncodeToString(digest[:])
}

func buildCapabilityOperationSubmissionRecords(mutation capabilityOperationSubmissionMutation, receipt model.Preflight, installation model.Installation, ownership model.EngineOwnership, now time.Time) (model.Operation, error) {
	request, binding := mutation.Request, mutation.Binding
	operationUID, err := capability.NewUID()
	if err != nil {
		return model.Operation{}, err
	}
	command, err := json.Marshal(map[string]any{
		"schemaVersion": capability.SchemaVersion, "preflightUid": receipt.UID,
		"packageKey": binding.PackageKey, "packageVersionInternalId": receipt.PackageVersionID,
		"action": request.Body.Action, "actionSpec": json.RawMessage(mutation.ActionSpecJSON),
		"riskAcknowledgements": mutation.RiskApprovals, "executorRef": binding.ExecutorRef,
		"executorCredentialVersion": binding.ExecutorCredentialVersion,
	})
	if err != nil {
		return model.Operation{}, err
	}
	clusterID := request.ClusterID
	executorVersion := binding.ExecutorCredentialVersion
	traceID := optionalCapabilityOperationSubmissionString(request.TraceID)
	return model.Operation{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: operationUID},
		TargetType:           "installation", TargetUID: installation.UID, ClusterID: &clusterID,
		Action: string(request.Body.Action), ScopeKey: installation.OwnershipKey,
		Status: model.OperationStatusPending, ExecutionPhase: "Pending", RequestID: request.RequestID,
		TraceID: traceID, IdempotencyKey: request.IdempotencyKey, RequestHash: mutation.SubmissionHash,
		CommandJSONRedacted: string(command), DesiredGeneration: installation.Generation,
		OwnershipEpoch: ownership.OwnershipEpoch, CompletedSteps: 0, TotalSteps: 0, Attempt: 0, MaxAttempts: 3,
		NotBefore: now, ErrorDetailsJSON: "{}", OperatorID: request.ActorID, OperatorName: request.ActorName,
		ExecutorCredentialVersion: &executorVersion,
		CapabilityV2Timestamps:    model.CapabilityV2Timestamps{CreatedAt: now, UpdatedAt: now},
	}, nil
}

func buildCapabilityOperationSubmissionEventAndOutbox(operation model.Operation, packageKey string, request CapabilityOperationSubmissionRequest, now time.Time) (model.OperationEvent, model.AuditOutbox, error) {
	eventUID, err := capability.NewUID()
	if err != nil {
		return model.OperationEvent{}, model.AuditOutbox{}, err
	}
	outboxUID, err := capability.NewUID()
	if err != nil {
		return model.OperationEvent{}, model.AuditOutbox{}, err
	}
	details, err := json.Marshal(map[string]any{"action": operation.Action, "packageKey": packageKey})
	if err != nil {
		return model.OperationEvent{}, model.AuditOutbox{}, err
	}
	payload, err := json.Marshal(map[string]any{
		"action": operation.Action, "clusterId": strconv.FormatUint(request.ClusterID, 10),
		"operationUid": operation.UID, "packageKey": packageKey,
		"targetType": operation.TargetType, "targetUid": operation.TargetUID,
	})
	if err != nil {
		return model.OperationEvent{}, model.AuditOutbox{}, err
	}
	operationID := operation.ID
	event := model.OperationEvent{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: eventUID}, OperationID: operation.ID,
		Sequence: 1, StepKey: "queued", Level: "info", Code: "OPERATION_QUEUED",
		Message: "Operation was accepted and queued.", DetailsJSON: string(details), CreatedAt: now,
	}
	outbox := model.AuditOutbox{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: outboxUID},
		AggregateType:        operation.TargetType, AggregateUID: operation.TargetUID, EventType: "OperationSubmitted",
		PayloadRedactedJSON: string(payload), RequestID: request.RequestID,
		TraceID: optionalCapabilityOperationSubmissionString(request.TraceID), ActorID: request.ActorID, ActorName: request.ActorName,
		OperationID: &operationID, DedupeKey: "operation:" + operation.UID + ":submitted",
		DeliveryStatus: "Pending", AvailableAt: now,
		CapabilityV2Timestamps: model.CapabilityV2Timestamps{CreatedAt: now, UpdatedAt: now},
	}
	return event, outbox, nil
}

func optionalCapabilityOperationSubmissionString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func normalizeCapabilityOperationSubmissionDatabaseError(err error) error {
	return err
}

// CapabilityOperationSubmissionErrorCode is stable across transport adapters.
func CapabilityOperationSubmissionErrorCode(err error) string {
	switch {
	case errors.Is(err, ErrCapabilityOperationSubmissionDisabled):
		return "MANAGED_WRITES_DISABLED"
	case errors.Is(err, ErrCapabilityOperationSubmissionInvalidIdempotencyKey):
		return "INVALID_IDEMPOTENCY_KEY"
	case errors.Is(err, ErrCapabilityOperationSubmissionInvalid):
		return "INVALID_OPERATION_SUBMISSION"
	case errors.Is(err, ErrCapabilityOperationSubmissionPreflightMismatch), errors.Is(err, ErrCapabilityOperationSubmissionUnsafeEvidence):
		return "PREFLIGHT_MISMATCH"
	case errors.Is(err, ErrCapabilityOperationSubmissionPreflightConsumed):
		return "PREFLIGHT_ALREADY_CONSUMED"
	case errors.Is(err, ErrCapabilityOperationSubmissionIdempotencyConflict):
		return "IDEMPOTENCY_KEY_REUSED"
	case errors.Is(err, ErrCapabilityOperationSubmissionPreconditionRequired):
		return "PRECONDITION_REQUIRED"
	case errors.Is(err, ErrCapabilityOperationSubmissionPreconditionFailed):
		return "PRECONDITION_FAILED"
	case errors.Is(err, ErrCapabilityOperationSubmissionInstallationNotFound):
		return "INSTALLATION_NOT_FOUND"
	case errors.Is(err, ErrCapabilityOperationSubmissionInstallationExists):
		return "INSTALLATION_ALREADY_EXISTS"
	case errors.Is(err, ErrCapabilityOperationSubmissionInProgress):
		return "INSTALLATION_OPERATION_IN_PROGRESS"
	case errors.Is(err, ErrCapabilityOperationSubmissionRecoveryHold):
		return "RECOVERY_HOLD_ACTIVE"
	case errors.Is(err, ErrCapabilityOperationSubmissionRecoveryRequired):
		return "RECOVERY_HOLD_REQUIRED"
	case errors.Is(err, ErrCapabilityOperationSubmissionOwnershipConflict):
		return "INSTALLATION_MANAGED_BY_OTHER_ENGINE"
	case errors.Is(err, ErrCapabilityOperationSubmissionRiskApproval):
		return "RISK_ACKNOWLEDGEMENT_REQUIRED"
	case errors.Is(err, ErrCapabilityPreflightNotFound), errors.Is(err, gorm.ErrRecordNotFound):
		return "PREFLIGHT_NOT_FOUND"
	case errors.Is(err, ErrCapabilityPreflightExpired):
		return "PREFLIGHT_EXPIRED"
	case errors.Is(err, ErrCapabilityPreflightEvidenceUnsafe):
		return "PREFLIGHT_EVIDENCE_UNSAFE"
	default:
		return "OPERATION_SUBMISSION_FAILED"
	}
}

type gormCapabilityOperationSubmissionStore struct {
	db *gorm.DB
}

func (store *gormCapabilityOperationSubmissionStore) WithinTransaction(ctx context.Context, run func(capabilityOperationSubmissionTx) error) error {
	if store == nil || store.db == nil {
		return errors.New("capability operation submission database is unavailable")
	}
	if store.db.Dialector.Name() != "mysql" {
		return errors.New("capability operation submission requires MySQL row locking")
	}
	return store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return run(&gormCapabilityOperationSubmissionTx{db: tx})
	})
}

type gormCapabilityOperationSubmissionTx struct {
	db *gorm.DB
}

func (tx *gormCapabilityOperationSubmissionTx) DatabaseTime() (time.Time, error) {
	return capabilityOperationDatabaseTime(tx.db)
}

func (tx *gormCapabilityOperationSubmissionTx) LockPreflight(uid string, clusterID, actorID uint64) (model.Preflight, error) {
	var row model.Preflight
	err := tx.db.Clauses(clause.Locking{Strength: "UPDATE"}).Where("uid = ? AND cluster_id = ? AND operator_id = ?", uid, clusterID, actorID).Take(&row).Error
	return row, err
}

func (tx *gormCapabilityOperationSubmissionTx) LockPackageVersion(id uint64) (model.PackageVersion, model.Package, error) {
	var version model.PackageVersion
	if err := tx.db.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).Take(&version).Error; err != nil {
		return model.PackageVersion{}, model.Package{}, err
	}
	var pkg model.Package
	if err := tx.db.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", version.PackageID).Take(&pkg).Error; err != nil {
		return model.PackageVersion{}, model.Package{}, err
	}
	return version, pkg, nil
}

func (tx *gormCapabilityOperationSubmissionTx) LockInstallationByUID(clusterID uint64, uid string) (model.Installation, error) {
	var row model.Installation
	err := tx.db.Clauses(clause.Locking{Strength: "UPDATE"}).Where("cluster_id = ? AND uid = ?", clusterID, uid).Take(&row).Error
	return row, err
}

func (tx *gormCapabilityOperationSubmissionTx) LockInstallationByTarget(clusterID uint64, namespace, releaseName string) (model.Installation, error) {
	var row model.Installation
	err := tx.db.Clauses(clause.Locking{Strength: "UPDATE"}).Where("cluster_id = ? AND namespace = ? AND release_name = ?", clusterID, namespace, releaseName).Take(&row).Error
	return row, err
}

func (tx *gormCapabilityOperationSubmissionTx) LockInstallationRevision(installationID, revisionID uint64) (model.Revision, error) {
	var row model.Revision
	err := tx.db.Clauses(clause.Locking{Strength: "SHARE"}).Where("installation_id = ? AND id = ?", installationID, revisionID).Take(&row).Error
	return row, err
}

func (tx *gormCapabilityOperationSubmissionTx) LockInstallationRevisionByUID(installationID uint64, revisionUID string) (model.Revision, error) {
	var row model.Revision
	err := tx.db.Clauses(clause.Locking{Strength: "SHARE"}).Where("installation_id = ? AND uid = ?", installationID, revisionUID).Take(&row).Error
	return row, err
}

func (tx *gormCapabilityOperationSubmissionTx) LockOwnership(scopeKey string) (model.EngineOwnership, error) {
	var row model.EngineOwnership
	err := tx.db.Clauses(clause.Locking{Strength: "UPDATE"}).Where("scope_key = ?", scopeKey).Take(&row).Error
	return row, err
}

func (tx *gormCapabilityOperationSubmissionTx) LockOrCreateOwnership(candidate model.EngineOwnership) (model.EngineOwnership, error) {
	// Materialize the stable scope row before touching Operation rows. The
	// no-op conflict clause waits for a concurrent creator; SELECT FOR UPDATE
	// then returns the canonical owner and epoch instead of trusting candidate.
	if err := tx.db.Clauses(clause.OnConflict{DoNothing: true}).Create(&candidate).Error; err != nil {
		return model.EngineOwnership{}, err
	}
	return tx.LockOwnership(candidate.ScopeKey)
}

func (tx *gormCapabilityOperationSubmissionTx) LockRecoveryHold(scopeKey string) (model.RecoveryHold, error) {
	var row model.RecoveryHold
	err := tx.db.Clauses(clause.Locking{Strength: "UPDATE"}).Where("scope_key = ?", scopeKey).Take(&row).Error
	return row, err
}

func (tx *gormCapabilityOperationSubmissionTx) LockIdempotentOperation(actorID uint64, scopeKey, idempotencyKey string) (model.Operation, error) {
	var row model.Operation
	err := tx.db.Clauses(clause.Locking{Strength: "UPDATE"}).Where("operator_id = ? AND scope_key = ? AND idempotency_key = ?", actorID, scopeKey, idempotencyKey).Take(&row).Error
	return row, err
}

func (tx *gormCapabilityOperationSubmissionTx) LockActiveOperation(scopeKey string) (model.Operation, error) {
	var row model.Operation
	err := tx.db.Clauses(clause.Locking{Strength: "UPDATE"}).Where("scope_key = ? AND status IN ?", scopeKey, []model.OperationStatus{model.OperationStatusPending, model.OperationStatusRunning}).Order("id ASC").Take(&row).Error
	return row, err
}

func (tx *gormCapabilityOperationSubmissionTx) CreateInstallation(row *model.Installation) error {
	err := tx.db.Create(row).Error
	if capabilityOperationSubmissionDuplicateError(err) {
		return ErrCapabilityOperationSubmissionInstallationExists
	}
	return err
}

func (tx *gormCapabilityOperationSubmissionTx) UpdateInstallation(row *model.Installation, baseGeneration uint64) error {
	result := tx.db.Model(&model.Installation{}).Where("id = ? AND generation = ?", row.ID, baseGeneration).Updates(map[string]any{
		"desired_package_version_id": row.DesiredPackageVersionID, "generation": row.Generation,
		"lifecycle_status": row.LifecycleStatus, "sync_status": row.SyncStatus,
		"updated_by": row.UpdatedBy, "updated_at": row.UpdatedAt,
	})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrCapabilityOperationSubmissionPreconditionFailed
	}
	return nil
}

func (tx *gormCapabilityOperationSubmissionTx) CreateOperation(row *model.Operation) error {
	err := tx.db.Create(row).Error
	if capabilityOperationSubmissionDuplicateError(err) {
		return ErrCapabilityOperationSubmissionIdempotencyConflict
	}
	return err
}

func (tx *gormCapabilityOperationSubmissionTx) CreateOperationEvent(row *model.OperationEvent) error {
	return tx.db.Create(row).Error
}

func (tx *gormCapabilityOperationSubmissionTx) CreateAuditOutbox(row *model.AuditOutbox) error {
	return tx.db.Create(row).Error
}

func (tx *gormCapabilityOperationSubmissionTx) ConsumePreflight(preflightID, operationID uint64, now time.Time) error {
	result := tx.db.Model(&model.Preflight{}).Where("id = ? AND consumed_operation_id IS NULL AND consumed_at IS NULL", preflightID).Updates(map[string]any{
		"consumed_operation_id": operationID, "consumed_at": now, "updated_at": now,
	})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrCapabilityOperationSubmissionPreflightConsumed
	}
	return nil
}

func capabilityOperationSubmissionDuplicateError(err error) bool {
	return errors.Is(err, gorm.ErrDuplicatedKey) || (err != nil && strings.Contains(strings.ToLower(err.Error()), "duplicate entry"))
}
