// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/lifecycle"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrCapabilityExceptionalPreflightConflict = errors.New("capability exceptional preflight conflicts with durable state")

// CapabilityLegacyHelmReleaseVerifier performs bounded decoding and exact
// manifest comparison inside lifecycle. Only sanitized metadata and digests
// cross into the service layer; raw Helm Secret material never does.
type CapabilityLegacyHelmReleaseVerifier interface {
	VerifyHelmReleaseSnapshot(
		context.Context,
		lifecycle.HelmReleaseSnapshotRequest,
	) (lifecycle.VerifiedHelmReleaseSnapshot, error)
}

// CapabilityExceptionalPreflightResolver owns the two actions whose durable
// state intentionally differs from an ordinary managed installation. Ordinary
// actions continue through the existing resolver unchanged.
type CapabilityExceptionalPreflightResolver struct {
	ordinary *GormCapabilityPreflightResolver
	helm     CapabilityLegacyHelmReleaseVerifier
}

var _ CapabilityPreflightResolver = (*CapabilityExceptionalPreflightResolver)(nil)

func NewCapabilityExceptionalPreflightResolver(
	ordinary *GormCapabilityPreflightResolver,
	helm CapabilityLegacyHelmReleaseVerifier,
) (*CapabilityExceptionalPreflightResolver, error) {
	if ordinary == nil || ordinary.db == nil || ordinary.artifacts == nil || ordinary.security == nil ||
		ordinary.renderCapabilities == nil || helm == nil {
		return nil, ErrCapabilityPreflightResolutionUnavailable
	}
	return &CapabilityExceptionalPreflightResolver{ordinary: ordinary, helm: helm}, nil
}

func (resolver *CapabilityExceptionalPreflightResolver) Resolve(
	ctx context.Context,
	request CapabilityPreflightResolveRequest,
) (ResolvedCapabilityPreflight, error) {
	if resolver == nil || resolver.ordinary == nil {
		return ResolvedCapabilityPreflight{}, ErrCapabilityPreflightResolutionUnavailable
	}
	switch request.Intent.Action {
	case capability.ActionInstallationMigrate:
		return resolver.resolveOwnershipMigration(ctx, request)
	case capability.ActionInstallationResolveRecovery:
		return resolver.resolveRecovery(ctx, request)
	default:
		return resolver.ordinary.Resolve(ctx, request)
	}
}

type capabilityOwnershipMigrationPreflightIntent struct {
	TargetPackageVersionID       string                                   `json:"targetPackageVersionId"`
	ExpectedLegacyOwnershipEpoch uint64                                   `json:"expectedLegacyOwnershipEpoch"`
	AdoptionPlan                 CapabilityOwnershipMigrationAdoptionPlan `json:"adoptionPlan"`
	FailurePolicy                map[string]json.Number                   `json:"failurePolicy,omitempty"`
}

type capabilityExceptionalPreflightEvidence struct {
	installation model.Installation
	ownership    model.EngineOwnership
	baseRevision model.Revision
	execution    model.Revision
	legacySource model.ClusterAddon
	hold         model.RecoveryHold
	source       model.Operation
}

func (resolver *CapabilityExceptionalPreflightResolver) resolveOwnershipMigration(
	ctx context.Context,
	request CapabilityPreflightResolveRequest,
) (ResolvedCapabilityPreflight, error) {
	if err := validateCapabilityExceptionalPreflightValues(request.Intent.Values); err != nil {
		return ResolvedCapabilityPreflight{}, err
	}
	target, err := decodeCapabilityPreflightTargetDocument(request.Intent.Target)
	if err != nil || target.InstallationID == "" {
		return ResolvedCapabilityPreflight{}, ErrCapabilityPreflightInvalid
	}
	intentSpec, err := decodeCapabilityOwnershipMigrationPreflightIntent(target.ActionSpec, target, request.Intent.PackageVersion)
	if err != nil {
		return ResolvedCapabilityPreflight{}, err
	}
	catalog, err := resolver.ordinary.loadCatalogEvidence(ctx, request.Intent.PackageKey, request.Intent.PackageVersion)
	if err != nil {
		return ResolvedCapabilityPreflight{}, fmt.Errorf("catalog evidence: %w", err)
	}
	evidence, err := resolver.loadOwnershipMigrationEvidence(ctx, request, target, intentSpec, catalog)
	if err != nil {
		return ResolvedCapabilityPreflight{}, err
	}
	if evidence.baseRevision.HelmRevision == nil || *evidence.baseRevision.HelmRevision == 0 {
		return ResolvedCapabilityPreflight{}, ErrCapabilityExceptionalPreflightConflict
	}
	security, err := resolver.resolveExceptionalSecurity(ctx, request)
	if err != nil {
		return ResolvedCapabilityPreflight{}, err
	}
	currentRelease, err := resolver.ordinary.reconstructLegacyCurrentHelmReleaseEvidence(
		ctx, evidence.installation, evidence.baseRevision, security,
	)
	if err != nil {
		return ResolvedCapabilityPreflight{}, fmt.Errorf("%w: immutable legacy Helm evidence is unavailable", ErrCapabilityExceptionalPreflightConflict)
	}
	proposedEpoch := evidence.ownership.OwnershipEpoch + 1
	snapshot, err := resolver.helm.VerifyHelmReleaseSnapshot(ctx, lifecycle.HelmReleaseSnapshotRequest{
		Namespace: evidence.installation.Namespace, ReleaseName: evidence.installation.ReleaseName,
		Revision: *evidence.baseRevision.HelmRevision, InstallationUID: evidence.installation.UID,
		OwnershipEpoch: proposedEpoch, ExpectedBundle: currentRelease.Bundle, LegacyOwnership: true,
	})
	if err != nil || !capabilityPreflightDigestPattern.MatchString(snapshot.StorageBaselineHash) {
		return ResolvedCapabilityPreflight{}, fmt.Errorf("%w: live Helm release baseline is unavailable", ErrCapabilityExceptionalPreflightConflict)
	}
	effectiveSpec := CapabilityOwnershipMigrationActionSpec{
		LegacyAddonKey: evidence.legacySource.AddonKey, TargetPackageVersionID: catalog.Version.UID,
		ExpectedLegacyOwnershipEpoch: intentSpec.ExpectedLegacyOwnershipEpoch,
		ExpectedHelmReleaseBaseline:  snapshot.StorageBaselineHash,
		AdoptionPlan:                 intentSpec.AdoptionPlan,
		FailurePolicy:                intentSpec.FailurePolicy,
	}
	effectiveTarget, err := encodeCapabilityExceptionalPreflightTarget(target, effectiveSpec)
	if err != nil {
		return ResolvedCapabilityPreflight{}, err
	}
	return resolver.buildExceptionalResolved(
		ctx, request, target, catalog, evidence, proposedEpoch, security,
		effectiveTarget, evidence.baseRevision.ResourceInventoryJSON, &currentRelease, false,
	)
}

func (resolver *CapabilityExceptionalPreflightResolver) resolveRecovery(
	ctx context.Context,
	request CapabilityPreflightResolveRequest,
) (ResolvedCapabilityPreflight, error) {
	if err := validateCapabilityExceptionalPreflightValues(request.Intent.Values); err != nil {
		return ResolvedCapabilityPreflight{}, err
	}
	target, err := decodeCapabilityPreflightTargetDocument(request.Intent.Target)
	if err != nil || target.InstallationID == "" {
		return ResolvedCapabilityPreflight{}, ErrCapabilityPreflightInvalid
	}
	spec, err := decodeCapabilityRecoverySubmissionSpec(string(target.ActionSpec), target.ReleaseName)
	if err != nil {
		return ResolvedCapabilityPreflight{}, ErrCapabilityPreflightInvalid
	}
	dbOnly := spec.Strategy == lifecycle.InstallationRecoveryDetach
	if dbOnly && (len(request.Intent.SecretReferences) != 0 || len(target.SecretRefBindings) != 0) {
		return ResolvedCapabilityPreflight{}, ErrCapabilityPreflightInvalid
	}
	catalog, err := resolver.ordinary.loadCatalogEvidence(ctx, request.Intent.PackageKey, request.Intent.PackageVersion)
	if err != nil {
		return ResolvedCapabilityPreflight{}, fmt.Errorf("catalog evidence: %w", err)
	}
	evidence, err := resolver.loadRecoveryEvidence(ctx, request, target, spec, catalog)
	if err != nil {
		return ResolvedCapabilityPreflight{}, err
	}
	security, err := resolver.resolveExceptionalSecurity(ctx, request)
	if err != nil {
		return ResolvedCapabilityPreflight{}, err
	}
	canonicalTarget, _, err := canonicalCapabilityPreflightJSONObject(request.Intent.Target)
	if err != nil {
		return ResolvedCapabilityPreflight{}, ErrCapabilityPreflightInvalid
	}
	resolved, err := resolver.buildExceptionalResolved(
		ctx, request, target, catalog, evidence, evidence.ownership.OwnershipEpoch, security,
		canonicalTarget, "", nil, dbOnly,
	)
	if err != nil {
		return ResolvedCapabilityPreflight{}, err
	}
	// detach is a database-only recovery decision. It must still be rendered
	// and signed for immutable request binding, but it must not fabricate chart
	// ownership checks, Kubernetes SARs/dry-runs, or CRD/Secret phase approvals.
	return resolved, nil
}

func validateCapabilityExceptionalPreflightValues(raw json.RawMessage) error {
	_, values, err := canonicalCapabilityPreflightJSONObject(raw)
	if err != nil || len(values) != 0 {
		return ErrCapabilityPreflightInvalid
	}
	return nil
}

func decodeCapabilityOwnershipMigrationPreflightIntent(
	raw json.RawMessage,
	target capabilityPreflightTargetDocument,
	packageVersionUID string,
) (capabilityOwnershipMigrationPreflightIntent, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	var spec capabilityOwnershipMigrationPreflightIntent
	if err := decoder.Decode(&spec); err != nil {
		return capabilityOwnershipMigrationPreflightIntent{}, ErrCapabilityPreflightInvalid
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return capabilityOwnershipMigrationPreflightIntent{}, ErrCapabilityPreflightInvalid
	}
	spec.TargetPackageVersionID = strings.ToUpper(strings.TrimSpace(spec.TargetPackageVersionID))
	plan := spec.AdoptionPlan
	if spec.TargetPackageVersionID != packageVersionUID || !capabilityPreflightUIDPattern.MatchString(spec.TargetPackageVersionID) ||
		spec.ExpectedLegacyOwnershipEpoch == 0 || spec.ExpectedLegacyOwnershipEpoch == math.MaxUint64 ||
		plan.Strategy != capabilityOwnershipMigrationAdoptionStrategy || plan.ExpectedNamespace != target.Namespace ||
		plan.ExpectedReleaseName != target.ReleaseName || !plan.RequireOwnershipAnnotations {
		return capabilityOwnershipMigrationPreflightIntent{}, ErrCapabilityPreflightInvalid
	}
	if spec.FailurePolicy != nil {
		policy := make(map[string]any, len(spec.FailurePolicy))
		for key, value := range spec.FailurePolicy {
			policy[key] = value
		}
		if !validCapabilityOperationFailurePolicy(policy) {
			return capabilityOwnershipMigrationPreflightIntent{}, ErrCapabilityPreflightInvalid
		}
	}
	return spec, nil
}

func (resolver *CapabilityExceptionalPreflightResolver) loadOwnershipMigrationEvidence(
	ctx context.Context,
	request CapabilityPreflightResolveRequest,
	target capabilityPreflightTargetDocument,
	spec capabilityOwnershipMigrationPreflightIntent,
	catalog capabilityPreflightCatalogEvidence,
) (capabilityExceptionalPreflightEvidence, error) {
	var evidence capabilityExceptionalPreflightEvidence
	err := resolver.ordinary.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).
			Where("cluster_id = ? AND uid = ?", request.ClusterID, target.InstallationID).
			Take(&evidence.installation).Error; err != nil {
			return err
		}
		installation := evidence.installation
		if installation.PackageID != catalog.Package.ID || installation.Namespace != target.Namespace ||
			installation.ReleaseName != target.ReleaseName || installation.ManagementMode != model.InstallationManagementModeLegacyManaged ||
			installation.LifecycleStatus != model.InstallationLifecycleStatusInstalled || installation.CurrentRevisionID == nil ||
			installation.Generation == 0 || installation.ObservedGeneration != installation.Generation || installation.NextRevisionNumber == 0 {
			return ErrCapabilityExceptionalPreflightConflict
		}
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Where("scope_key = ?", installation.OwnershipKey).
			Take(&evidence.ownership).Error; err != nil {
			return err
		}
		if evidence.ownership.Owner != model.EngineOwnerLegacy || evidence.ownership.OwnershipEpoch != spec.ExpectedLegacyOwnershipEpoch {
			return ErrCapabilityExceptionalPreflightConflict
		}
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).
			Where("id = ? AND installation_id = ?", *installation.CurrentRevisionID, installation.ID).
			Take(&evidence.baseRevision).Error; err != nil {
			return err
		}
		if !capabilityExceptionalRevisionMatchesCatalog(evidence.baseRevision, catalog) {
			return ErrCapabilityExceptionalPreflightConflict
		}
		evidence.execution = evidence.baseRevision
		if err := rejectCapabilityExceptionalActiveHold(tx, installation.OwnershipKey); err != nil {
			return err
		}
		if err := rejectCapabilityExceptionalActiveOperation(tx, installation.OwnershipKey); err != nil {
			return err
		}
		source, err := loadAuthoritativeOwnershipMigrationSource(tx, installation)
		if err != nil {
			return err
		}
		evidence.legacySource = source
		var activeLegacy int64
		if err := tx.Model(&model.ClusterAddonTask{}).
			Where("cluster_id = ? AND addon_key = ? AND LOWER(status) IN ? AND deleted_at IS NULL",
				installation.ClusterID, source.AddonKey, []string{"pending", "running"}).
			Count(&activeLegacy).Error; err != nil {
			return err
		}
		if activeLegacy != 0 {
			return ErrCapabilityExceptionalPreflightConflict
		}
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) || errors.Is(err, ErrCapabilityOwnershipMigrationLineage) {
			return capabilityExceptionalPreflightEvidence{}, ErrCapabilityExceptionalPreflightConflict
		}
		return capabilityExceptionalPreflightEvidence{}, err
	}
	return evidence, nil
}

func (resolver *CapabilityExceptionalPreflightResolver) loadRecoveryEvidence(
	ctx context.Context,
	request CapabilityPreflightResolveRequest,
	target capabilityPreflightTargetDocument,
	spec lifecycle.InstallationRecoveryActionSpec,
	catalog capabilityPreflightCatalogEvidence,
) (capabilityExceptionalPreflightEvidence, error) {
	var evidence capabilityExceptionalPreflightEvidence
	err := resolver.ordinary.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).
			Where("cluster_id = ? AND uid = ?", request.ClusterID, target.InstallationID).
			Take(&evidence.installation).Error; err != nil {
			return err
		}
		installation := evidence.installation
		if installation.PackageID != catalog.Package.ID || installation.Namespace != target.Namespace ||
			installation.ReleaseName != target.ReleaseName || installation.ManagementMode == model.InstallationManagementModeDetached ||
			installation.CurrentRevisionID == nil || installation.Generation == 0 || installation.NextRevisionNumber == 0 {
			return ErrCapabilityExceptionalPreflightConflict
		}
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Where("scope_key = ?", installation.OwnershipKey).
			Take(&evidence.ownership).Error; err != nil {
			return err
		}
		if evidence.ownership.Owner != model.EngineOwnerNew || evidence.ownership.OwnershipEpoch == 0 {
			return ErrCapabilityExceptionalPreflightConflict
		}
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).
			Where("id = ? AND installation_id = ?", *installation.CurrentRevisionID, installation.ID).
			Take(&evidence.baseRevision).Error; err != nil {
			return err
		}
		evidence.execution = evidence.baseRevision
		if spec.Strategy == lifecycle.InstallationRecoveryReconcileToRevision {
			evidence.execution = model.Revision{}
			if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).
				Where("installation_id = ? AND uid = ?", installation.ID, spec.TargetRevisionID).
				Take(&evidence.execution).Error; err != nil {
				return err
			}
		}
		if !capabilityExceptionalRevisionMatchesCatalog(evidence.execution, catalog) {
			return ErrCapabilityExceptionalPreflightConflict
		}
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Where("scope_key = ?", installation.OwnershipKey).
			Take(&evidence.hold).Error; err != nil {
			return err
		}
		if evidence.hold.Status != model.RecoveryHoldStatusActive || evidence.hold.Generation != spec.HoldGeneration ||
			evidence.hold.ReleasedAt != nil || evidence.hold.ResolutionOperationID != nil || evidence.hold.ReasonCode != "RECOVERY_REQUIRED" ||
			evidence.hold.SourceOperationID == 0 {
			return ErrCapabilityExceptionalPreflightConflict
		}
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Where("id = ?", evidence.hold.SourceOperationID).
			Take(&evidence.source).Error; err != nil {
			return err
		}
		source := evidence.source
		if source.ScopeKey != installation.OwnershipKey || source.TargetType != "installation" || source.TargetUID != installation.UID ||
			source.ClusterID == nil || *source.ClusterID != installation.ClusterID || source.OwnershipEpoch != evidence.ownership.OwnershipEpoch ||
			source.DesiredGeneration != installation.Generation || source.Status != model.OperationStatusFailed ||
			source.ErrorCode == nil || *source.ErrorCode != "RECOVERY_REQUIRED" {
			return ErrCapabilityExceptionalPreflightConflict
		}
		return rejectCapabilityExceptionalActiveOperation(tx, installation.OwnershipKey)
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return capabilityExceptionalPreflightEvidence{}, ErrCapabilityExceptionalPreflightConflict
		}
		return capabilityExceptionalPreflightEvidence{}, err
	}
	return evidence, nil
}

func (resolver *CapabilityExceptionalPreflightResolver) buildExceptionalResolved(
	ctx context.Context,
	request CapabilityPreflightResolveRequest,
	target capabilityPreflightTargetDocument,
	catalog capabilityPreflightCatalogEvidence,
	evidence capabilityExceptionalPreflightEvidence,
	ownershipEpoch uint64,
	security CapabilityPreflightSecurityContext,
	effectiveTarget json.RawMessage,
	expectedInventory string,
	currentRelease *lifecycle.CurrentHelmReleaseEvidence,
	dbOnly bool,
) (ResolvedCapabilityPreflight, error) {
	if strings.TrimSpace(security.ClusterUID) == "" || strings.TrimSpace(security.Actor.UID) == "" ||
		strings.TrimSpace(security.Actor.TenantUID) == "" || strings.TrimSpace(security.Executor.Ref) == "" ||
		strings.TrimSpace(security.Executor.CredentialVersion) == "" {
		return ResolvedCapabilityPreflight{}, ErrCapabilityPreflightResolutionUnavailable
	}
	var values map[string]interface{}
	var refs []capability.CanonicalSecretRef
	var err error
	if dbOnly {
		values, err = decodeCapabilityPreflightValues(json.RawMessage(evidence.execution.EffectiveValuesRedactedJSON))
	} else {
		values, refs, err = resolveCapabilityPreflightRevisionInputs(evidence.execution, request.Intent.SecretReferences)
	}
	if err != nil {
		return ResolvedCapabilityPreflight{}, fmt.Errorf("historical revision inputs: %w", err)
	}
	if !dbOnly && (len(refs) != 0 || len(target.SecretRefBindings) != 0) {
		sourcePreflight, sourceErr := resolver.ordinary.loadCapabilityPreflightRevisionSource(ctx, evidence.execution)
		if sourceErr != nil {
			return ResolvedCapabilityPreflight{}, fmt.Errorf("historical SecretRef source: %w", sourceErr)
		}
		target.SecretRefBindings, err = resolveCapabilityPreflightRevisionSecretBindings(
			sourcePreflight,
			evidence.installation,
			refs,
			target.SecretRefBindings,
		)
		if err != nil {
			return ResolvedCapabilityPreflight{}, fmt.Errorf("historical SecretRef bindings: %w", err)
		}
		effectiveTarget, err = encodeCapabilityPreflightTargetBindings(effectiveTarget, target.SecretRefBindings)
		if err != nil {
			return ResolvedCapabilityPreflight{}, err
		}
	}
	uiSchema, err := resolveCapabilityPreflightUISchema(catalog.Version)
	if err != nil {
		return ResolvedCapabilityPreflight{}, fmt.Errorf("verified UI schema: %w", err)
	}
	secretScope := capability.SecretScope{TenantUID: security.Actor.TenantUID, ClusterUID: security.ClusterUID, Namespace: target.Namespace}
	var bindings []lifecycle.SecretRefBinding
	var materializations []lifecycle.SecretMaterializationSpec
	if len(refs) != 0 {
		values, err = removeCapabilityPreflightRevisionSecretNames(
			values, uiSchema, target.SecretRefBindings, secretScope, evidence.installation.UID, ownershipEpoch,
		)
		if err != nil {
			return ResolvedCapabilityPreflight{}, err
		}
		bindings, err = resolveCapabilityPreflightSecretBindings(uiSchema, target.SecretRefBindings, refs, values, secretScope)
		if err != nil {
			return ResolvedCapabilityPreflight{}, err
		}
		materializations, err = lifecycle.BuildSecretMaterializationSpecs(
			secretScope, evidence.installation.UID, ownershipEpoch, refs, bindings,
		)
		if err != nil {
			return ResolvedCapabilityPreflight{}, ErrCapabilityPreflightInvalid
		}
		values, err = injectCapabilityPreflightSecretTargetNames(values, uiSchema, materializations)
		if err != nil {
			return ResolvedCapabilityPreflight{}, err
		}
	}
	storedValues, storedErr := decodeCapabilityPreflightValues(json.RawMessage(evidence.execution.EffectiveValuesRedactedJSON))
	if storedErr != nil || !equalCapabilityPreflightValues(values, storedValues) {
		return ResolvedCapabilityPreflight{}, ErrCapabilityPreflightResolutionUnavailable
	}
	archive, err := resolver.ordinary.readVerifiedArtifact(ctx, catalog.Artifact)
	if err != nil {
		return ResolvedCapabilityPreflight{}, fmt.Errorf("artifact evidence: %w", err)
	}
	if _, err := capability.InspectHelmArchive(bytes.NewReader(archive), capability.ArchiveLimits{
		MaxCompressedBytes: resolver.ordinary.maximumArtifactBytes, MaxUncompressedBytes: resolver.ordinary.maximumArtifactBytes * 4,
		MaxFileBytes: resolver.ordinary.maximumArtifactBytes, MaxFiles: 4096,
	}); err != nil {
		return ResolvedCapabilityPreflight{}, ErrCapabilityPreflightResolutionUnavailable
	}
	var kubeVersion string
	var apiVersions []string
	if dbOnly {
		kubeVersion, apiVersions, err = resolver.loadImmutableExceptionalRenderContext(ctx, evidence.execution, target)
	} else {
		kubeVersion, apiVersions, err = resolver.ordinary.renderCapabilities.RenderCapabilities(ctx)
	}
	if err != nil {
		return ResolvedCapabilityPreflight{}, err
	}
	if evidence.baseRevision.HelmRevision == nil || *evidence.baseRevision.HelmRevision == 0 || ownershipEpoch == 0 {
		return ResolvedCapabilityPreflight{}, ErrCapabilityPreflightResolutionUnavailable
	}
	installationID, revisionID := evidence.installation.ID, evidence.baseRevision.ID
	return ResolvedCapabilityPreflight{
		PackageKey: catalog.Package.PackageKey, PackageVersionID: catalog.Version.ID, PackageVersionUID: catalog.Version.UID,
		ArtifactDigest: catalog.Artifact.Digest, InstallationID: &installationID, BaseRevisionID: &revisionID,
		BaseGeneration: evidence.installation.Generation, EffectiveTarget: effectiveTarget,
		ExpectedResourceInventoryJSON: expectedInventory,
		Request: lifecycle.PreflightRequest{
			Action: request.Intent.Action, Actor: security.Actor, Executor: security.Executor,
			Scope: capability.AuthorizationScope{ClusterUID: security.ClusterUID, Namespace: target.Namespace},
			Render: lifecycle.RenderCommand{
				ChartArchive: archive, ReleaseName: target.ReleaseName, Namespace: target.Namespace,
				Revision: int(*evidence.baseRevision.HelmRevision) + 1, IsUpgrade: true, Values: values,
				KubeVersion: kubeVersion, APIVersions: append([]string(nil), apiVersions...),
				OwnershipAnnotations: map[string]string{
					lifecycle.AnnotationInstallationUID: evidence.installation.UID,
					lifecycle.AnnotationOwnershipEpoch:  fmt.Sprint(ownershipEpoch),
				},
			},
			SecretRefs: refs, SecretMaterializations: materializations, CurrentRelease: currentRelease, DBOnly: dbOnly,
		},
	}, nil
}

func (resolver *CapabilityExceptionalPreflightResolver) loadImmutableExceptionalRenderContext(
	ctx context.Context,
	revision model.Revision,
	target capabilityPreflightTargetDocument,
) (string, []string, error) {
	if resolver == nil || resolver.ordinary == nil || resolver.ordinary.db == nil || ctx == nil ||
		revision.ID == 0 || revision.HelmRevision == nil || *revision.HelmRevision == 0 || revision.SourceOperationID == 0 {
		return "", nil, ErrCapabilityPreflightResolutionUnavailable
	}
	var version model.PackageVersion
	var artifact model.Artifact
	var preflight model.Preflight
	err := resolver.ordinary.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return loadCapabilityPreflightRevisionRenderEvidence(tx, revision, &version, &artifact, &preflight)
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return "", nil, ErrCapabilityPreflightResolutionUnavailable
	}
	var command capabilityStoredRevisionRenderCommand
	decoder := json.NewDecoder(strings.NewReader(preflight.CanonicalCommandJSONRedacted))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&command) != nil {
		return "", nil, ErrCapabilityPreflightResolutionUnavailable
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return "", nil, ErrCapabilityPreflightResolutionUnavailable
	}
	if !capabilityPreflightActionAllowed(command.Action) || command.ReleaseName != target.ReleaseName ||
		command.Namespace != target.Namespace || command.Revision != int(*revision.HelmRevision) ||
		strings.TrimSpace(command.KubeVersion) == "" || command.Executor.Ref == "" || command.Executor.CredentialVersion == "" {
		return "", nil, ErrCapabilityPreflightResolutionUnavailable
	}
	return command.KubeVersion, append([]string(nil), command.APIVersions...), nil
}

func (resolver *CapabilityExceptionalPreflightResolver) resolveExceptionalSecurity(
	ctx context.Context,
	request CapabilityPreflightResolveRequest,
) (CapabilityPreflightSecurityContext, error) {
	if resolver == nil || resolver.ordinary == nil || resolver.ordinary.security == nil {
		return CapabilityPreflightSecurityContext{}, ErrCapabilityPreflightResolutionUnavailable
	}
	security, err := resolver.ordinary.security.ResolvePreflightSecurity(ctx, request.ClusterID, request.ActorID)
	if err != nil {
		return CapabilityPreflightSecurityContext{}, err
	}
	if strings.TrimSpace(security.ClusterUID) == "" || strings.TrimSpace(security.Actor.UID) == "" ||
		strings.TrimSpace(security.Actor.TenantUID) == "" || strings.TrimSpace(security.Executor.Ref) == "" ||
		strings.TrimSpace(security.Executor.CredentialVersion) == "" {
		return CapabilityPreflightSecurityContext{}, ErrCapabilityPreflightResolutionUnavailable
	}
	return security, nil
}

// validateCapabilityExceptionalPreflightRun closes the read/read race between
// the resolver's server-derived migration actionSpec and lifecycle's signed
// mutation plan. A Helm storage change between those reads must invalidate the
// whole preflight instead of persisting two internally inconsistent baselines.
func validateCapabilityExceptionalPreflightRun(
	resolved ResolvedCapabilityPreflight,
	run CapabilityPreflightRunResult,
) error {
	if resolved.Request.Action != capability.ActionInstallationMigrate {
		return nil
	}
	target, err := decodeCapabilityPreflightTargetDocument(resolved.EffectiveTarget)
	if err != nil || len(bytes.TrimSpace(target.ActionSpec)) == 0 || run.Result.HelmMutationPlan == nil ||
		resolved.Request.CurrentRelease == nil {
		return ErrCapabilityPreflightEvidenceUnsafe
	}
	decoder := json.NewDecoder(bytes.NewReader(target.ActionSpec))
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	var spec CapabilityOwnershipMigrationActionSpec
	if decoder.Decode(&spec) != nil {
		return ErrCapabilityPreflightEvidenceUnsafe
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return ErrCapabilityPreflightEvidenceUnsafe
	}
	plan := run.Result.HelmMutationPlan
	if plan.Action != capability.ActionInstallationMigrate || plan.ReleaseRevision != resolved.Request.CurrentRelease.Revision ||
		!capabilityPreflightDigestPattern.MatchString(spec.ExpectedHelmReleaseBaseline) ||
		spec.ExpectedHelmReleaseBaseline != plan.ReleaseStorageBaselineHash {
		return ErrCapabilityPreflightEvidenceUnsafe
	}
	return nil
}

func capabilityExceptionalRevisionMatchesCatalog(revision model.Revision, catalog capabilityPreflightCatalogEvidence) bool {
	return revision.ID != 0 && revision.PackageVersionID == catalog.Version.ID && revision.ArtifactID != nil &&
		*revision.ArtifactID == catalog.Artifact.ID && revision.ArtifactDigest == catalog.Artifact.Digest &&
		revision.HelmRevision != nil && *revision.HelmRevision != 0
}

func rejectCapabilityExceptionalActiveHold(tx *gorm.DB, scopeKey string) error {
	var count int64
	if err := tx.Model(&model.RecoveryHold{}).
		Where("scope_key = ? AND status = ?", scopeKey, model.RecoveryHoldStatusActive).Count(&count).Error; err != nil {
		return err
	}
	if count != 0 {
		return ErrCapabilityExceptionalPreflightConflict
	}
	return nil
}

func rejectCapabilityExceptionalActiveOperation(tx *gorm.DB, scopeKey string) error {
	var count int64
	if err := tx.Model(&model.Operation{}).
		Where("scope_key = ? AND status IN ?", scopeKey, []model.OperationStatus{model.OperationStatusPending, model.OperationStatusRunning}).
		Count(&count).Error; err != nil {
		return err
	}
	if count != 0 {
		return ErrCapabilityExceptionalPreflightConflict
	}
	return nil
}

func encodeCapabilityExceptionalPreflightTarget(
	target capabilityPreflightTargetDocument,
	actionSpec CapabilityOwnershipMigrationActionSpec,
) (json.RawMessage, error) {
	target.ActionSpec = nil
	encoded, err := json.Marshal(struct {
		Namespace         string                                 `json:"namespace"`
		ReleaseName       string                                 `json:"releaseName"`
		InstallationID    string                                 `json:"installationId"`
		ActionSpec        CapabilityOwnershipMigrationActionSpec `json:"actionSpec"`
		SecretRefBindings []lifecycle.SecretRefBinding           `json:"secretRefBindings,omitempty"`
	}{
		Namespace: target.Namespace, ReleaseName: target.ReleaseName, InstallationID: target.InstallationID,
		ActionSpec: actionSpec, SecretRefBindings: target.SecretRefBindings,
	})
	if err != nil {
		return nil, err
	}
	canonical, _, err := canonicalCapabilityPreflightJSONObject(encoded)
	return canonical, err
}
