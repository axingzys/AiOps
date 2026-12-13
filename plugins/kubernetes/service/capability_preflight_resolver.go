// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"gorm.io/gorm"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/lifecycle"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

const defaultCapabilityPreflightMaximumArtifactBytes = int64(lifecycle.DefaultMaximumHelmArtifactBytes)

var ErrCapabilityPreflightResolutionUnavailable = errors.New("capability preflight resolution is unavailable")

// CapabilityPreflightSecurityResolver deliberately resolves both identities
// from trusted server-side state. HTTP input never carries executor identity or
// a credential version.
type CapabilityPreflightSecurityResolver interface {
	ResolvePreflightSecurity(context.Context, uint64, uint64) (CapabilityPreflightSecurityContext, error)
}

// CapabilityPreflightRenderCapabilities reads the exact target API discovery
// used for deterministic Helm rendering.
type CapabilityPreflightRenderCapabilities interface {
	RenderCapabilities(context.Context) (kubeVersion string, apiVersions []string, err error)
}

// GormCapabilityPreflightResolver is the production resolver for an isolated
// runtime. It accepts only a version in the repository's current atomic active
// snapshot, with a verified content-addressed artifact. Existing-installation
// actions are reconstructed from the Installation and immutable Revision rows;
// the HTTP caller cannot replace their generation, ownership epoch, artifact,
// values, SecretRefs, release name or namespace.
type GormCapabilityPreflightResolver struct {
	db                   *gorm.DB
	artifacts            capability.ArtifactStore
	security             CapabilityPreflightSecurityResolver
	renderCapabilities   CapabilityPreflightRenderCapabilities
	maximumArtifactBytes int64
}

var _ CapabilityPreflightResolver = (*GormCapabilityPreflightResolver)(nil)

func NewGormCapabilityPreflightResolver(
	db *gorm.DB,
	artifacts capability.ArtifactStore,
	security CapabilityPreflightSecurityResolver,
	renderCapabilities CapabilityPreflightRenderCapabilities,
) (*GormCapabilityPreflightResolver, error) {
	if db == nil || db.Config == nil || db.Dialector == nil || db.Dialector.Name() != "mysql" ||
		artifacts == nil || security == nil || renderCapabilities == nil {
		return nil, ErrCapabilityPreflightResolutionUnavailable
	}
	return &GormCapabilityPreflightResolver{
		db: db, artifacts: artifacts, security: security, renderCapabilities: renderCapabilities,
		maximumArtifactBytes: defaultCapabilityPreflightMaximumArtifactBytes,
	}, nil
}

type capabilityPreflightTargetDocument struct {
	Namespace         string                       `json:"namespace"`
	ReleaseName       string                       `json:"releaseName"`
	InstallationID    string                       `json:"installationId,omitempty"`
	ActionSpec        json.RawMessage              `json:"actionSpec,omitempty"`
	SecretRefBindings []lifecycle.SecretRefBinding `json:"secretRefBindings,omitempty"`
}

type capabilityPreflightCatalogEvidence struct {
	Package  model.Package
	Version  model.PackageVersion
	Artifact model.Artifact
}

type capabilityPreflightLifecycleEvidence struct {
	Installation       model.Installation
	Ownership          model.EngineOwnership
	BaseRevision       model.Revision
	BaseVersion        model.PackageVersion
	BaseArtifact       model.Artifact
	BasePreflight      model.Preflight
	ExecutionRevision  model.Revision
	ExecutionVersion   model.PackageVersion
	ExecutionArtifact  model.Artifact
	ExecutionPreflight model.Preflight
}

func (resolver *GormCapabilityPreflightResolver) Resolve(
	ctx context.Context,
	request CapabilityPreflightResolveRequest,
) (ResolvedCapabilityPreflight, error) {
	if resolver == nil || resolver.db == nil || resolver.artifacts == nil || resolver.security == nil ||
		resolver.renderCapabilities == nil || ctx == nil || request.ClusterID == 0 || request.ActorID == 0 {
		return ResolvedCapabilityPreflight{}, ErrCapabilityPreflightResolutionUnavailable
	}
	if err := ctx.Err(); err != nil {
		return ResolvedCapabilityPreflight{}, err
	}
	if !capabilityPreflightManagedHelmAction(request.Intent.Action) {
		return ResolvedCapabilityPreflight{}, fmt.Errorf("%w: lifecycle action %q is not enabled", ErrCapabilityPreflightResolutionUnavailable, request.Intent.Action)
	}
	target, err := decodeCapabilityPreflightTargetDocument(request.Intent.Target)
	if err != nil {
		return ResolvedCapabilityPreflight{}, ErrCapabilityPreflightInvalid
	}
	actionSpec, err := decodeCapabilityPreflightActionSpec(request.Intent.Action, target.ActionSpec)
	if err != nil {
		return ResolvedCapabilityPreflight{}, err
	}
	if request.Intent.Action == capability.ActionInstallationInstall {
		if target.InstallationID != "" {
			return ResolvedCapabilityPreflight{}, ErrCapabilityPreflightInvalid
		}
	} else if target.InstallationID == "" {
		return ResolvedCapabilityPreflight{}, ErrCapabilityPreflightInvalid
	}
	security, err := resolver.security.ResolvePreflightSecurity(ctx, request.ClusterID, request.ActorID)
	if err != nil {
		return ResolvedCapabilityPreflight{}, err
	}
	if strings.TrimSpace(security.ClusterUID) == "" || strings.TrimSpace(security.Actor.UID) == "" ||
		strings.TrimSpace(security.Actor.TenantUID) == "" || strings.TrimSpace(security.Executor.Ref) == "" ||
		strings.TrimSpace(security.Executor.CredentialVersion) == "" {
		return ResolvedCapabilityPreflight{}, ErrCapabilityPreflightResolutionUnavailable
	}
	evidence, err := resolver.loadCatalogEvidence(ctx, request.Intent.PackageKey, request.Intent.PackageVersion)
	if err != nil {
		return ResolvedCapabilityPreflight{}, fmt.Errorf("catalog evidence: %w", err)
	}
	var lifecycleEvidence capabilityPreflightLifecycleEvidence
	plannedInstallationUID := ""
	var effectiveTarget json.RawMessage
	baseGeneration := uint64(0)
	var installationID, baseRevisionID *uint64
	renderRevision := 1
	isUpgrade := false
	values, err := decodeCapabilityPreflightValues(request.Intent.Values)
	if err != nil {
		return ResolvedCapabilityPreflight{}, err
	}
	secretRefs, err := parseCapabilityPreflightSecretReferences(request.Intent.SecretReferences)
	if err != nil {
		return ResolvedCapabilityPreflight{}, err
	}
	if request.Intent.Action == capability.ActionInstallationInstall {
		plannedInstallationUID, err = capability.NewUID()
		if err != nil {
			return ResolvedCapabilityPreflight{}, err
		}
	} else {
		lifecycleEvidence, err = resolver.loadLifecycleEvidence(ctx, request, target, actionSpec, evidence)
		if err != nil {
			return ResolvedCapabilityPreflight{}, fmt.Errorf("lifecycle evidence: %w", err)
		}
		plannedInstallationUID = lifecycleEvidence.Installation.UID
		baseGeneration = lifecycleEvidence.Installation.Generation
		installationIDValue := lifecycleEvidence.Installation.ID
		baseRevisionIDValue := lifecycleEvidence.BaseRevision.ID
		installationID, baseRevisionID = &installationIDValue, &baseRevisionIDValue
		isUpgrade = true
		if lifecycleEvidence.BaseRevision.HelmRevision == nil || *lifecycleEvidence.BaseRevision.HelmRevision == 0 {
			return ResolvedCapabilityPreflight{}, fmt.Errorf("%w: current revision has no Helm revision", ErrCapabilityPreflightResolutionUnavailable)
		}
		renderRevision = int(*lifecycleEvidence.BaseRevision.HelmRevision) + 1
		if request.Intent.Action == capability.ActionInstallationUninstall {
			renderRevision = int(*lifecycleEvidence.BaseRevision.HelmRevision)
			if len(secretRefs) != 0 || len(target.SecretRefBindings) != 0 {
				return ResolvedCapabilityPreflight{}, ErrCapabilityPreflightInvalid
			}
			values, err = decodeCapabilityPreflightValues(json.RawMessage(lifecycleEvidence.ExecutionRevision.EffectiveValuesRedactedJSON))
			if err != nil {
				return ResolvedCapabilityPreflight{}, ErrCapabilityPreflightResolutionUnavailable
			}
		} else if request.Intent.Action != capability.ActionInstallationUpgrade {
			values, secretRefs, err = resolveCapabilityPreflightRevisionInputs(
				lifecycleEvidence.ExecutionRevision, request.Intent.SecretReferences,
			)
			if err != nil {
				return ResolvedCapabilityPreflight{}, fmt.Errorf("historical revision inputs: %w", err)
			}
			target.SecretRefBindings, err = resolveCapabilityPreflightRevisionSecretBindings(
				lifecycleEvidence.ExecutionPreflight,
				lifecycleEvidence.Installation,
				secretRefs,
				target.SecretRefBindings,
			)
			if err != nil {
				return ResolvedCapabilityPreflight{}, fmt.Errorf("historical SecretRef bindings: %w", err)
			}
			effectiveTarget, err = encodeCapabilityPreflightTargetBindings(request.Intent.Target, target.SecretRefBindings)
			if err != nil {
				return ResolvedCapabilityPreflight{}, err
			}
		}
	}
	uiSchema, err := resolveCapabilityPreflightUISchema(evidence.Version)
	if err != nil {
		return ResolvedCapabilityPreflight{}, fmt.Errorf("verified UI schema: %w", err)
	}
	archive, err := resolver.readVerifiedArtifact(ctx, evidence.Artifact)
	if err != nil {
		return ResolvedCapabilityPreflight{}, fmt.Errorf("artifact evidence: %w", err)
	}
	if _, err := capability.InspectHelmArchive(bytes.NewReader(archive), capability.ArchiveLimits{
		MaxCompressedBytes:   resolver.maximumArtifactBytes,
		MaxUncompressedBytes: resolver.maximumArtifactBytes * 4,
		MaxFileBytes:         resolver.maximumArtifactBytes,
		MaxFiles:             4096,
	}); err != nil {
		return ResolvedCapabilityPreflight{}, fmt.Errorf("%w: verified chart archive is unsafe", ErrCapabilityPreflightResolutionUnavailable)
	}
	kubeVersion, apiVersions, err := resolver.renderCapabilities.RenderCapabilities(ctx)
	if err != nil {
		return ResolvedCapabilityPreflight{}, fmt.Errorf("render capabilities: %w", err)
	}
	if request.Intent.Action == capability.ActionInstallationUninstall {
		isUpgrade, err = resolveCapabilityPreflightUninstallRenderMode(
			ctx, archive, values, kubeVersion, apiVersions, target, lifecycleEvidence,
			capability.SecretScope{TenantUID: security.Actor.TenantUID, ClusterUID: security.ClusterUID, Namespace: target.Namespace},
		)
		if err != nil {
			return ResolvedCapabilityPreflight{}, err
		}
	}
	secretScope := capability.SecretScope{
		TenantUID: security.Actor.TenantUID, ClusterUID: security.ClusterUID, Namespace: target.Namespace,
	}
	if request.Intent.Action != capability.ActionInstallationInstall && request.Intent.Action != capability.ActionInstallationUpgrade && len(secretRefs) != 0 {
		values, err = removeCapabilityPreflightRevisionSecretNames(
			values, uiSchema, target.SecretRefBindings, secretScope, plannedInstallationUID,
			lifecycleEvidence.Ownership.OwnershipEpoch,
		)
		if err != nil {
			return ResolvedCapabilityPreflight{}, err
		}
	}
	var bindings []lifecycle.SecretRefBinding
	var secretMaterializations []lifecycle.SecretMaterializationSpec
	if request.Intent.Action != capability.ActionInstallationUninstall {
		bindings, err = resolveCapabilityPreflightSecretBindings(
			uiSchema, target.SecretRefBindings, secretRefs, values, secretScope,
		)
		if err != nil {
			return ResolvedCapabilityPreflight{}, fmt.Errorf("secret binding evidence: %w", err)
		}
		secretMaterializations, err = lifecycle.BuildSecretMaterializationSpecs(
			secretScope, plannedInstallationUID, capabilityPreflightOwnershipEpoch(request.Intent.Action, lifecycleEvidence), secretRefs, bindings,
		)
		if err != nil {
			return ResolvedCapabilityPreflight{}, ErrCapabilityPreflightInvalid
		}
		values, err = injectCapabilityPreflightSecretTargetNames(values, uiSchema, secretMaterializations)
		if err != nil {
			return ResolvedCapabilityPreflight{}, fmt.Errorf("secret target projection: %w", err)
		}
	}
	if request.Intent.Action != capability.ActionInstallationInstall && request.Intent.Action != capability.ActionInstallationUpgrade {
		storedValues, decodeErr := decodeCapabilityPreflightValues(json.RawMessage(lifecycleEvidence.ExecutionRevision.EffectiveValuesRedactedJSON))
		if decodeErr != nil || !equalCapabilityPreflightValues(values, storedValues) {
			return ResolvedCapabilityPreflight{}, fmt.Errorf("%w: historical values changed during deterministic reconstruction", ErrCapabilityPreflightResolutionUnavailable)
		}
	}
	ownershipEpoch := capabilityPreflightOwnershipEpoch(request.Intent.Action, lifecycleEvidence)
	var currentRelease *lifecycle.CurrentHelmReleaseEvidence
	if request.Intent.Action != capability.ActionInstallationInstall {
		current, currentErr := resolver.reconstructCurrentHelmReleaseEvidence(
			ctx, lifecycleEvidence.Installation, lifecycleEvidence.Ownership.OwnershipEpoch,
			lifecycleEvidence.BaseRevision, lifecycleEvidence.BaseArtifact, lifecycleEvidence.BasePreflight,
			security, request.Intent.Action == capability.ActionInstallationUninstall,
		)
		if currentErr != nil {
			return ResolvedCapabilityPreflight{}, currentErr
		}
		if request.Intent.Action == capability.ActionInstallationRollback {
			historical, historicalErr := resolver.reconstructHistoricalHelmReleaseEvidence(
				ctx, lifecycleEvidence.Installation, lifecycleEvidence.Ownership.OwnershipEpoch,
				lifecycleEvidence.ExecutionRevision, lifecycleEvidence.ExecutionArtifact, lifecycleEvidence.ExecutionPreflight,
				security,
			)
			if historicalErr != nil {
				return ResolvedCapabilityPreflight{}, historicalErr
			}
			current.NativeRollbackTarget = &historical
		}
		currentRelease = &current
	}
	return ResolvedCapabilityPreflight{
		PackageKey: evidence.Package.PackageKey, PackageVersionID: evidence.Version.ID,
		PackageVersionUID: evidence.Version.UID, ArtifactDigest: evidence.Artifact.Digest,
		InstallationID: installationID, BaseRevisionID: baseRevisionID, BaseGeneration: baseGeneration,
		EffectiveTarget: effectiveTarget,
		Request: lifecycle.PreflightRequest{
			Action: request.Intent.Action, Actor: security.Actor, Executor: security.Executor,
			Scope: capability.AuthorizationScope{ClusterUID: security.ClusterUID, Namespace: target.Namespace},
			Render: lifecycle.RenderCommand{
				ChartArchive: archive, ReleaseName: target.ReleaseName, Namespace: target.Namespace,
				Revision: renderRevision, IsUpgrade: isUpgrade, Values: values, KubeVersion: kubeVersion,
				APIVersions: append([]string(nil), apiVersions...), OwnershipAnnotations: map[string]string{
					lifecycle.AnnotationInstallationUID: plannedInstallationUID,
					lifecycle.AnnotationOwnershipEpoch:  strconv.FormatUint(ownershipEpoch, 10),
				},
			},
			SecretRefs: secretRefs, SecretMaterializations: secretMaterializations, CurrentRelease: currentRelease,
		},
	}, nil
}

func capabilityPreflightManagedHelmAction(action capability.ActionName) bool {
	switch action {
	case capability.ActionInstallationInstall, capability.ActionInstallationUpgrade,
		capability.ActionInstallationRollback, capability.ActionInstallationReconcile,
		capability.ActionInstallationUninstall:
		return true
	default:
		return false
	}
}

func capabilityPreflightOwnershipEpoch(action capability.ActionName, evidence capabilityPreflightLifecycleEvidence) uint64 {
	if action == capability.ActionInstallationInstall {
		return 1
	}
	return evidence.Ownership.OwnershipEpoch
}

// resolveCapabilityPreflightUninstallRenderMode reconstructs the exact chart
// manifest recorded by the immutable current Revision. Uninstall must not
// blindly render with .Release.IsUpgrade=true: charts are allowed to branch on
// that flag, and Helm will delete the deployed release manifest rather than a
// newly rendered approximation. The source preflight is used only to rebuild
// material-free Secret target metadata for the historical display digest; no
// SecretRef is returned to, or resubmitted by, the client.
func resolveCapabilityPreflightUninstallRenderMode(
	ctx context.Context,
	archive []byte,
	values map[string]interface{},
	kubeVersion string,
	apiVersions []string,
	target capabilityPreflightTargetDocument,
	evidence capabilityPreflightLifecycleEvidence,
	secretScope capability.SecretScope,
) (bool, error) {
	if ctx == nil || len(archive) == 0 || evidence.ExecutionRevision.HelmRevision == nil ||
		*evidence.ExecutionRevision.HelmRevision == 0 || evidence.ExecutionPreflight.ID == 0 ||
		!capabilityPreflightDigestPattern.MatchString(evidence.ExecutionRevision.DisplayManifestDigest) {
		return false, fmt.Errorf("%w: immutable uninstall render evidence is incomplete", ErrCapabilityPreflightResolutionUnavailable)
	}
	sourceTarget, err := decodeCapabilityPreflightTargetDocument(json.RawMessage(evidence.ExecutionPreflight.TargetJSON))
	if err != nil || sourceTarget.Namespace != target.Namespace || sourceTarget.ReleaseName != target.ReleaseName ||
		(sourceTarget.InstallationID != "" && sourceTarget.InstallationID != evidence.Installation.UID) {
		return false, fmt.Errorf("%w: immutable uninstall target changed", ErrCapabilityPreflightResolutionUnavailable)
	}
	refs, err := decodeCapabilityPreflightRevisionSecretRefs(evidence.ExecutionRevision.SecretRefsJSON)
	if err != nil {
		return false, fmt.Errorf("%w: immutable uninstall SecretRef metadata changed", ErrCapabilityPreflightResolutionUnavailable)
	}
	var sourceIdentity struct {
		ActorTenantUID string `json:"actorTenantUid"`
		ClusterUID     string `json:"clusterUid"`
	}
	if json.Unmarshal([]byte(evidence.ExecutionPreflight.ResultJSON), &sourceIdentity) != nil ||
		strings.TrimSpace(sourceIdentity.ActorTenantUID) != secretScope.TenantUID ||
		strings.TrimSpace(sourceIdentity.ClusterUID) != secretScope.ClusterUID {
		return false, fmt.Errorf("%w: immutable uninstall execution scope changed", ErrCapabilityPreflightResolutionUnavailable)
	}
	secretTargets, err := lifecycle.BuildSecretMaterializationSpecs(
		secretScope,
		evidence.Installation.UID,
		evidence.Ownership.OwnershipEpoch,
		refs,
		sourceTarget.SecretRefBindings,
	)
	if err != nil {
		return false, fmt.Errorf("%w: immutable uninstall Secret target metadata changed", ErrCapabilityPreflightResolutionUnavailable)
	}
	base := lifecycle.RenderCommand{
		ChartArchive: archive, ReleaseName: target.ReleaseName, Namespace: target.Namespace,
		Revision: int(*evidence.ExecutionRevision.HelmRevision), Values: values,
		KubeVersion: kubeVersion, APIVersions: append([]string(nil), apiVersions...),
		OwnershipAnnotations: map[string]string{
			lifecycle.AnnotationInstallationUID: evidence.Installation.UID,
			lifecycle.AnnotationOwnershipEpoch:  strconv.FormatUint(evidence.Ownership.OwnershipEpoch, 10),
		},
	}
	matches := make([]bool, 0, 2)
	for _, candidate := range []bool{false, true} {
		command := base
		command.IsUpgrade = candidate
		first, renderErr := (lifecycle.HelmRenderer{}).Render(ctx, command)
		if renderErr != nil {
			return false, fmt.Errorf("%w: reconstruct immutable uninstall manifest", ErrCapabilityPreflightResolutionUnavailable)
		}
		second, renderErr := (lifecycle.HelmRenderer{}).Render(ctx, command)
		if renderErr != nil || first.Digest() != second.Digest() {
			return false, fmt.Errorf("%w: uninstall chart is not deterministic", ErrCapabilityPreflightResolutionUnavailable)
		}
		display, displayErr := lifecycle.CombinedDisplayBundle(first, secretTargets)
		if displayErr != nil {
			return false, fmt.Errorf("%w: reconstruct immutable uninstall display manifest", ErrCapabilityPreflightResolutionUnavailable)
		}
		if subtle.ConstantTimeCompare([]byte(display.Digest()), []byte(evidence.ExecutionRevision.DisplayManifestDigest)) == 1 {
			matches = append(matches, candidate)
		}
	}
	if len(matches) == 0 {
		return false, fmt.Errorf("%w: deployed revision cannot be reconstructed from immutable evidence", ErrCapabilityPreflightResolutionUnavailable)
	}
	if len(matches) == 2 {
		return evidence.ExecutionRevision.RevisionNumber > 1, nil
	}
	return matches[0], nil
}

func decodeCapabilityPreflightTargetDocument(raw json.RawMessage) (capabilityPreflightTargetDocument, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var target capabilityPreflightTargetDocument
	if err := decoder.Decode(&target); err != nil {
		return capabilityPreflightTargetDocument{}, ErrCapabilityPreflightInvalid
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return capabilityPreflightTargetDocument{}, ErrCapabilityPreflightInvalid
	}
	target.Namespace = strings.TrimSpace(target.Namespace)
	target.ReleaseName = strings.TrimSpace(target.ReleaseName)
	target.InstallationID = strings.ToUpper(strings.TrimSpace(target.InstallationID))
	if !safeCapabilityOperationKubernetesName(target.Namespace) || !safeCapabilityOperationKubernetesName(target.ReleaseName) ||
		(target.InstallationID != "" && !capabilityPreflightUIDPattern.MatchString(target.InstallationID)) {
		return capabilityPreflightTargetDocument{}, ErrCapabilityPreflightInvalid
	}
	return target, nil
}

func decodeCapabilityPreflightActionSpec(action capability.ActionName, raw json.RawMessage) (map[string]any, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = json.RawMessage(`{}`)
	}
	_, spec, err := canonicalCapabilityPreflightJSONObject(raw)
	if err != nil || validateCapabilityOperationActionSpec(action, spec) != nil || capabilityOperationSubmissionContainsSensitiveKey(spec) {
		return nil, ErrCapabilityPreflightInvalid
	}
	return spec, nil
}

func (resolver *GormCapabilityPreflightResolver) loadLifecycleEvidence(
	ctx context.Context,
	request CapabilityPreflightResolveRequest,
	target capabilityPreflightTargetDocument,
	actionSpec map[string]any,
	catalog capabilityPreflightCatalogEvidence,
) (capabilityPreflightLifecycleEvidence, error) {
	var evidence capabilityPreflightLifecycleEvidence
	err := resolver.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("cluster_id = ? AND uid = ?", request.ClusterID, target.InstallationID).
			Take(&evidence.Installation).Error; err != nil {
			return fmt.Errorf("load installation %s: %w", target.InstallationID, err)
		}
		if evidence.Installation.PackageID != catalog.Package.ID || evidence.Installation.Namespace != target.Namespace ||
			evidence.Installation.ReleaseName != target.ReleaseName || evidence.Installation.ManagementMode != model.InstallationManagementModeManaged ||
			evidence.Installation.LifecycleStatus != model.InstallationLifecycleStatusInstalled ||
			evidence.Installation.CurrentRevisionID == nil || evidence.Installation.Generation == 0 ||
			evidence.Installation.ObservedGeneration != evidence.Installation.Generation || evidence.Installation.NextRevisionNumber == 0 {
			return fmt.Errorf("%w: installation lifecycle evidence is not current and managed", ErrCapabilityPreflightResolutionUnavailable)
		}
		if err := tx.Where("scope_key = ?", evidence.Installation.OwnershipKey).Take(&evidence.Ownership).Error; err != nil {
			return fmt.Errorf("load installation ownership: %w", err)
		}
		if evidence.Ownership.Owner != model.EngineOwnerNew || evidence.Ownership.OwnershipEpoch == 0 {
			return fmt.Errorf("%w: installation ownership is not assigned to the managed engine", ErrCapabilityPreflightResolutionUnavailable)
		}
		if err := tx.Where("id = ? AND installation_id = ?", *evidence.Installation.CurrentRevisionID, evidence.Installation.ID).
			Take(&evidence.BaseRevision).Error; err != nil {
			return fmt.Errorf("load current revision: %w", err)
		}
		if err := loadCapabilityPreflightRevisionRenderEvidence(
			tx, evidence.BaseRevision, &evidence.BaseVersion, &evidence.BaseArtifact, &evidence.BasePreflight,
		); err != nil {
			return fmt.Errorf("load current immutable render evidence: %w", err)
		}
		var activeHolds int64
		if err := tx.Model(&model.RecoveryHold{}).
			Where("scope_key = ? AND status = ?", evidence.Installation.OwnershipKey, model.RecoveryHoldStatusActive).
			Count(&activeHolds).Error; err != nil {
			return err
		}
		if activeHolds != 0 {
			return fmt.Errorf("%w: recovery hold is active", ErrCapabilityPreflightResolutionUnavailable)
		}

		evidence.ExecutionRevision = evidence.BaseRevision
		evidence.ExecutionVersion = evidence.BaseVersion
		evidence.ExecutionArtifact = evidence.BaseArtifact
		evidence.ExecutionPreflight = evidence.BasePreflight
		switch request.Intent.Action {
		case capability.ActionInstallationUpgrade:
			targetVersionUID, _ := actionSpec["targetPackageVersionId"].(string)
			if targetVersionUID != catalog.Version.UID || evidence.BaseRevision.PackageVersionID == catalog.Version.ID {
				return ErrCapabilityPreflightInvalid
			}
		case capability.ActionInstallationRollback:
			targetRevisionUID, _ := actionSpec["targetRevisionId"].(string)
			// Do not reuse BaseRevision as a GORM destination: its non-zero primary
			// key would be appended to the UID predicate and reject a valid older
			// revision as not found. The associated version, artifact and source
			// preflight destinations must be cleared for the same reason: GORM also
			// merges their existing primary keys into the explicit target predicates.
			evidence.ExecutionRevision = model.Revision{}
			evidence.ExecutionVersion = model.PackageVersion{}
			evidence.ExecutionArtifact = model.Artifact{}
			evidence.ExecutionPreflight = model.Preflight{}
			if err := tx.Where("installation_id = ? AND uid = ?", evidence.Installation.ID, targetRevisionUID).
				Take(&evidence.ExecutionRevision).Error; err != nil {
				return fmt.Errorf("load rollback revision %s: %w", targetRevisionUID, err)
			}
			if evidence.ExecutionRevision.ID == evidence.BaseRevision.ID || evidence.ExecutionRevision.PackageVersionID != catalog.Version.ID ||
				evidence.ExecutionRevision.ArtifactID == nil || *evidence.ExecutionRevision.ArtifactID != catalog.Artifact.ID ||
				evidence.ExecutionRevision.ArtifactDigest != catalog.Artifact.Digest || evidence.ExecutionRevision.HelmRevision == nil ||
				*evidence.ExecutionRevision.HelmRevision == 0 {
				return fmt.Errorf("%w: rollback revision is not the selected immutable package artifact", ErrCapabilityPreflightResolutionUnavailable)
			}
			if err := loadCapabilityPreflightRevisionRenderEvidence(
				tx, evidence.ExecutionRevision, &evidence.ExecutionVersion, &evidence.ExecutionArtifact, &evidence.ExecutionPreflight,
			); err != nil {
				return fmt.Errorf("load rollback immutable render evidence: %w", err)
			}
		case capability.ActionInstallationReconcile:
			expectedDigest, _ := actionSpec["expectedDisplayManifestDigest"].(string)
			if expectedDigest != evidence.BaseRevision.DisplayManifestDigest || evidence.BaseRevision.PackageVersionID != catalog.Version.ID ||
				evidence.BaseRevision.ArtifactID == nil || *evidence.BaseRevision.ArtifactID != catalog.Artifact.ID ||
				evidence.BaseRevision.ArtifactDigest != catalog.Artifact.Digest {
				return fmt.Errorf("%w: reconcile digest or current immutable artifact changed", ErrCapabilityPreflightResolutionUnavailable)
			}
		case capability.ActionInstallationUninstall:
			confirmedRelease, _ := actionSpec["confirmedReleaseName"].(string)
			if confirmedRelease != evidence.Installation.ReleaseName || evidence.BaseRevision.PackageVersionID != catalog.Version.ID ||
				evidence.BaseRevision.ArtifactID == nil || *evidence.BaseRevision.ArtifactID != catalog.Artifact.ID ||
				evidence.BaseRevision.ArtifactDigest != catalog.Artifact.Digest {
				return fmt.Errorf("%w: uninstall confirmation or current immutable artifact changed", ErrCapabilityPreflightResolutionUnavailable)
			}
			sourceAction := capability.ActionName(evidence.ExecutionPreflight.Action)
			sourceInstallationMatches := sourceAction == capability.ActionInstallationInstall && evidence.ExecutionPreflight.InstallationID == nil
			if evidence.ExecutionPreflight.InstallationID != nil {
				sourceInstallationMatches = *evidence.ExecutionPreflight.InstallationID == evidence.Installation.ID
			}
			if !capabilityPreflightManagedHelmAction(sourceAction) || sourceAction == capability.ActionInstallationUninstall || !sourceInstallationMatches ||
				evidence.ExecutionPreflight.PackageVersionID != evidence.ExecutionRevision.PackageVersionID ||
				evidence.ExecutionPreflight.ArtifactDigest != evidence.ExecutionRevision.ArtifactDigest ||
				evidence.ExecutionPreflight.DisplayManifestDigest != evidence.ExecutionRevision.DisplayManifestDigest ||
				!equalCapabilityPreflightStoredJSON(evidence.ExecutionPreflight.EffectiveValuesRedactedJSON, evidence.ExecutionRevision.EffectiveValuesRedactedJSON) ||
				!equalCapabilityPreflightStoredJSON(evidence.ExecutionPreflight.SecretRefVersionsJSON, evidence.ExecutionRevision.SecretRefsJSON) {
				return fmt.Errorf("%w: uninstall revision source evidence changed", ErrCapabilityPreflightResolutionUnavailable)
			}
		default:
			return ErrCapabilityPreflightResolutionUnavailable
		}
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return capabilityPreflightLifecycleEvidence{}, fmt.Errorf("%w: %v", ErrCapabilityPreflightResolutionUnavailable, err)
		}
		return capabilityPreflightLifecycleEvidence{}, err
	}
	return evidence, nil
}

func loadCapabilityPreflightRevisionRenderEvidence(
	tx *gorm.DB,
	revision model.Revision,
	version *model.PackageVersion,
	artifact *model.Artifact,
	preflight *model.Preflight,
) error {
	if tx == nil || revision.ID == 0 || revision.ArtifactID == nil || *revision.ArtifactID == 0 ||
		revision.SourceOperationID == 0 || version == nil || artifact == nil || preflight == nil {
		return ErrCapabilityPreflightResolutionUnavailable
	}
	if err := tx.Where("id = ?", revision.PackageVersionID).Take(version).Error; err != nil {
		return err
	}
	if err := tx.Where("id = ?", *revision.ArtifactID).Take(artifact).Error; err != nil {
		return err
	}
	if err := tx.Where("consumed_operation_id = ?", revision.SourceOperationID).Take(preflight).Error; err != nil {
		return err
	}
	if version.ID != revision.PackageVersionID || version.ArtifactID == nil || *version.ArtifactID != artifact.ID ||
		*revision.ArtifactID != artifact.ID || version.ArtifactDigest != revision.ArtifactDigest ||
		artifact.Digest != revision.ArtifactDigest || version.ArtifactRef != artifact.StorageRef || artifact.VerifiedAt == nil ||
		preflight.PackageVersionID != revision.PackageVersionID || preflight.ArtifactDigest != revision.ArtifactDigest ||
		preflight.DisplayManifestDigest != revision.DisplayManifestDigest ||
		!equalCapabilityPreflightStoredJSON(preflight.EffectiveValuesRedactedJSON, revision.EffectiveValuesRedactedJSON) ||
		!equalCapabilityPreflightStoredJSON(preflight.SecretRefVersionsJSON, revision.SecretRefsJSON) {
		return ErrCapabilityPreflightResolutionUnavailable
	}
	return nil
}

func (resolver *GormCapabilityPreflightResolver) loadCapabilityPreflightRevisionSource(
	ctx context.Context,
	revision model.Revision,
) (model.Preflight, error) {
	if resolver == nil || resolver.db == nil || ctx == nil || revision.ID == 0 {
		return model.Preflight{}, ErrCapabilityPreflightResolutionUnavailable
	}
	var version model.PackageVersion
	var artifact model.Artifact
	var preflight model.Preflight
	err := resolver.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return loadCapabilityPreflightRevisionRenderEvidence(tx, revision, &version, &artifact, &preflight)
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return model.Preflight{}, ErrCapabilityPreflightResolutionUnavailable
	}
	return preflight, nil
}

type capabilityStoredRevisionRenderCommand struct {
	Action               capability.ActionName `json:"action"`
	ReleaseName          string                `json:"releaseName"`
	Namespace            string                `json:"namespace"`
	Revision             int                   `json:"revision"`
	IsUpgrade            bool                  `json:"isUpgrade"`
	KubeVersion          string                `json:"kubeVersion"`
	APIVersions          []string              `json:"apiVersions"`
	OwnershipAnnotations map[string]string     `json:"ownershipAnnotations"`
	Executor             struct {
		Ref               string `json:"ref"`
		CredentialVersion string `json:"credentialVersion"`
	} `json:"executor"`
}

func (resolver *GormCapabilityPreflightResolver) reconstructCurrentHelmReleaseEvidence(
	ctx context.Context,
	installation model.Installation,
	ownershipEpoch uint64,
	revision model.Revision,
	artifact model.Artifact,
	preflight model.Preflight,
	security CapabilityPreflightSecurityContext,
	uninstall bool,
) (lifecycle.CurrentHelmReleaseEvidence, error) {
	bundle, display, err := resolver.reconstructRevisionHelmBundlesWithEpochPolicy(
		ctx, installation, &ownershipEpoch, revision, artifact, preflight, security,
	)
	if err != nil {
		return lifecycle.CurrentHelmReleaseEvidence{}, err
	}
	return lifecycle.CurrentHelmReleaseEvidence{
		Revision: *revision.HelmRevision, Bundle: bundle, DisplayBundle: display, Uninstall: uninstall,
	}, nil
}

func (resolver *GormCapabilityPreflightResolver) reconstructHistoricalHelmReleaseEvidence(
	ctx context.Context,
	installation model.Installation,
	ownershipEpoch uint64,
	revision model.Revision,
	artifact model.Artifact,
	preflight model.Preflight,
	security CapabilityPreflightSecurityContext,
) (lifecycle.HistoricalHelmReleaseEvidence, error) {
	bundle, display, err := resolver.reconstructRevisionHelmBundlesWithEpochPolicy(
		ctx, installation, &ownershipEpoch, revision, artifact, preflight, security,
	)
	if err != nil {
		return lifecycle.HistoricalHelmReleaseEvidence{}, err
	}
	return lifecycle.HistoricalHelmReleaseEvidence{Revision: *revision.HelmRevision, Bundle: bundle, DisplayBundle: display}, nil
}

func (resolver *GormCapabilityPreflightResolver) reconstructRevisionHelmBundles(
	ctx context.Context,
	installation model.Installation,
	ownershipEpoch uint64,
	revision model.Revision,
	artifact model.Artifact,
	preflight model.Preflight,
	security CapabilityPreflightSecurityContext,
) (lifecycle.RenderedBundle, lifecycle.RenderedBundle, error) {
	return resolver.reconstructRevisionHelmBundlesWithEpochPolicy(
		ctx, installation, &ownershipEpoch, revision, artifact, preflight, security,
	)
}

// reconstructLegacyCurrentHelmReleaseEvidence rebuilds a shadow-imported
// release with the ownership epoch signed by the original consumed preflight,
// rather than substituting either the durable legacy epoch or the proposed new
// epoch. The stored Helm manifest comparison removes only those two OpsHub
// annotations and remains exact for every other byte-equivalent object field.
func (resolver *GormCapabilityPreflightResolver) reconstructLegacyCurrentHelmReleaseEvidence(
	ctx context.Context,
	installation model.Installation,
	revision model.Revision,
	security CapabilityPreflightSecurityContext,
) (lifecycle.CurrentHelmReleaseEvidence, error) {
	if resolver == nil || resolver.db == nil || ctx == nil || installation.ID == 0 || revision.ID == 0 ||
		revision.InstallationID != installation.ID {
		return lifecycle.CurrentHelmReleaseEvidence{}, ErrCapabilityPreflightResolutionUnavailable
	}
	var version model.PackageVersion
	var artifact model.Artifact
	var preflight model.Preflight
	err := resolver.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return loadCapabilityPreflightRevisionRenderEvidence(tx, revision, &version, &artifact, &preflight)
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return lifecycle.CurrentHelmReleaseEvidence{}, ErrCapabilityPreflightResolutionUnavailable
	}
	bundle, display, err := resolver.reconstructRevisionHelmBundlesWithEpochPolicy(
		ctx, installation, nil, revision, artifact, preflight, security,
	)
	if err != nil {
		return lifecycle.CurrentHelmReleaseEvidence{}, err
	}
	return lifecycle.CurrentHelmReleaseEvidence{
		Revision: *revision.HelmRevision, Bundle: bundle, DisplayBundle: display, LegacyOwnership: true,
	}, nil
}

func (resolver *GormCapabilityPreflightResolver) reconstructRevisionHelmBundlesWithEpochPolicy(
	ctx context.Context,
	installation model.Installation,
	expectedOwnershipEpoch *uint64,
	revision model.Revision,
	artifact model.Artifact,
	preflight model.Preflight,
	security CapabilityPreflightSecurityContext,
) (lifecycle.RenderedBundle, lifecycle.RenderedBundle, error) {
	if ctx == nil || installation.ID == 0 || revision.ID == 0 || revision.HelmRevision == nil ||
		*revision.HelmRevision == 0 || preflight.ID == 0 || preflight.RendererVersion != lifecycle.RendererVersion ||
		preflight.ConsumedOperationID == nil || *preflight.ConsumedOperationID != revision.SourceOperationID {
		return lifecycle.RenderedBundle{}, lifecycle.RenderedBundle{}, ErrCapabilityPreflightResolutionUnavailable
	}
	var command capabilityStoredRevisionRenderCommand
	decoder := json.NewDecoder(strings.NewReader(preflight.CanonicalCommandJSONRedacted))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&command) != nil {
		return lifecycle.RenderedBundle{}, lifecycle.RenderedBundle{}, ErrCapabilityPreflightResolutionUnavailable
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return lifecycle.RenderedBundle{}, lifecycle.RenderedBundle{}, ErrCapabilityPreflightResolutionUnavailable
	}
	commandEpoch, epochErr := strconv.ParseUint(command.OwnershipAnnotations[lifecycle.AnnotationOwnershipEpoch], 10, 64)
	expectedOwnership := map[string]string{
		lifecycle.AnnotationInstallationUID: installation.UID,
		lifecycle.AnnotationOwnershipEpoch:  strconv.FormatUint(commandEpoch, 10),
	}
	if command.ReleaseName != installation.ReleaseName || command.Namespace != installation.Namespace ||
		command.Revision != int(*revision.HelmRevision) || command.Executor.Ref == "" || command.Executor.CredentialVersion == "" ||
		epochErr != nil || commandEpoch == 0 || (expectedOwnershipEpoch != nil && commandEpoch != *expectedOwnershipEpoch) ||
		len(command.OwnershipAnnotations) != len(expectedOwnership) ||
		command.OwnershipAnnotations[lifecycle.AnnotationInstallationUID] != expectedOwnership[lifecycle.AnnotationInstallationUID] ||
		command.OwnershipAnnotations[lifecycle.AnnotationOwnershipEpoch] != expectedOwnership[lifecycle.AnnotationOwnershipEpoch] {
		return lifecycle.RenderedBundle{}, lifecycle.RenderedBundle{}, ErrCapabilityPreflightResolutionUnavailable
	}
	values, err := decodeCapabilityPreflightValues(json.RawMessage(revision.EffectiveValuesRedactedJSON))
	if err != nil {
		return lifecycle.RenderedBundle{}, lifecycle.RenderedBundle{}, ErrCapabilityPreflightResolutionUnavailable
	}
	archive, err := resolver.readVerifiedArtifact(ctx, artifact)
	if err != nil {
		return lifecycle.RenderedBundle{}, lifecycle.RenderedBundle{}, err
	}
	bundle, err := (lifecycle.HelmRenderer{}).Render(ctx, lifecycle.RenderCommand{
		ChartArchive: archive, ReleaseName: command.ReleaseName, Namespace: command.Namespace,
		Revision: command.Revision, IsUpgrade: command.IsUpgrade, Values: values,
		KubeVersion: command.KubeVersion, APIVersions: append([]string(nil), command.APIVersions...),
		OwnershipAnnotations: expectedOwnership,
	})
	if err != nil || bundle.RendererVersion != preflight.RendererVersion || len(bundle.Hooks) != 0 {
		return lifecycle.RenderedBundle{}, lifecycle.RenderedBundle{}, ErrCapabilityPreflightResolutionUnavailable
	}
	refs, err := decodeCapabilityPreflightRevisionSecretRefs(revision.SecretRefsJSON)
	if err != nil {
		return lifecycle.RenderedBundle{}, lifecycle.RenderedBundle{}, ErrCapabilityPreflightResolutionUnavailable
	}
	sourceTarget, err := decodeCapabilityPreflightTargetDocument(json.RawMessage(preflight.TargetJSON))
	if err != nil || sourceTarget.ReleaseName != installation.ReleaseName || sourceTarget.Namespace != installation.Namespace ||
		(sourceTarget.InstallationID != "" && sourceTarget.InstallationID != installation.UID) {
		return lifecycle.RenderedBundle{}, lifecycle.RenderedBundle{}, ErrCapabilityPreflightResolutionUnavailable
	}
	materializations, err := lifecycle.BuildSecretMaterializationSpecs(
		capability.SecretScope{TenantUID: security.Actor.TenantUID, ClusterUID: security.ClusterUID, Namespace: installation.Namespace},
		installation.UID, commandEpoch, refs, sourceTarget.SecretRefBindings,
	)
	if err != nil {
		return lifecycle.RenderedBundle{}, lifecycle.RenderedBundle{}, ErrCapabilityPreflightResolutionUnavailable
	}
	display, err := lifecycle.CombinedDisplayBundle(bundle, materializations)
	if err != nil || subtle.ConstantTimeCompare([]byte(display.Digest()), []byte(revision.DisplayManifestDigest)) != 1 ||
		validateCapabilityPreflightResourceInventory(revision.ResourceInventoryJSON, bundle) != nil {
		return lifecycle.RenderedBundle{}, lifecycle.RenderedBundle{}, ErrCapabilityPreflightResolutionUnavailable
	}
	return bundle, display, nil
}

func resolveCapabilityPreflightRevisionInputs(
	revision model.Revision,
	requestedRefs []string,
) (map[string]interface{}, []capability.CanonicalSecretRef, error) {
	values, err := decodeCapabilityPreflightValues(json.RawMessage(revision.EffectiveValuesRedactedJSON))
	if err != nil {
		return nil, nil, ErrCapabilityPreflightResolutionUnavailable
	}
	refs, err := decodeCapabilityPreflightRevisionSecretRefs(revision.SecretRefsJSON)
	if err != nil {
		return nil, nil, ErrCapabilityPreflightInvalid
	}
	// Rollback and reconcile are reconstructed from an immutable Revision.
	// The public Revision DTO deliberately withholds canonical SecretRef names,
	// so a safe client cannot echo them. An empty list therefore means
	// "derive the exact stored references"; a non-empty compatibility request
	// must still match every reference byte-for-byte and cannot substitute,
	// omit, reorder or add a SecretRef.
	if len(requestedRefs) != 0 {
		if len(refs) != len(requestedRefs) {
			return nil, nil, ErrCapabilityPreflightInvalid
		}
		for index, ref := range refs {
			if ref.String() != requestedRefs[index] {
				return nil, nil, ErrCapabilityPreflightInvalid
			}
		}
	}
	return values, refs, nil
}

// resolveCapabilityPreflightRevisionSecretBindings reconstructs the binding
// side of immutable SecretRef evidence from the Revision's consumed preflight.
// Public Revision DTOs intentionally omit canonical SecretRef names, so a safe
// client sends neither refs nor bindings for rollback/reconcile/recovery. A
// compatibility client may still echo bindings, but only an exact byte-for-byte
// match with the immutable source is accepted.
func resolveCapabilityPreflightRevisionSecretBindings(
	preflight model.Preflight,
	installation model.Installation,
	refs []capability.CanonicalSecretRef,
	requested []lifecycle.SecretRefBinding,
) ([]lifecycle.SecretRefBinding, error) {
	if preflight.ID == 0 || installation.ID == 0 || installation.UID == "" ||
		preflight.ConsumedOperationID == nil || *preflight.ConsumedOperationID == 0 {
		return nil, ErrCapabilityPreflightResolutionUnavailable
	}
	sourceTarget, err := decodeCapabilityPreflightTargetDocument(json.RawMessage(preflight.TargetJSON))
	if err != nil || sourceTarget.Namespace != installation.Namespace || sourceTarget.ReleaseName != installation.ReleaseName ||
		(sourceTarget.InstallationID != "" && sourceTarget.InstallationID != installation.UID) ||
		len(sourceTarget.SecretRefBindings) != len(refs) {
		return nil, ErrCapabilityPreflightResolutionUnavailable
	}
	if len(requested) != 0 && !equalCapabilityPreflightSecretRefBindings(requested, sourceTarget.SecretRefBindings) {
		return nil, ErrCapabilityPreflightInvalid
	}
	bindings := make([]lifecycle.SecretRefBinding, len(sourceTarget.SecretRefBindings))
	for index, binding := range sourceTarget.SecretRefBindings {
		bindings[index] = lifecycle.SecretRefBinding{
			BindingKey:   binding.BindingKey,
			SecretRef:    binding.SecretRef,
			RequiredKeys: append([]string(nil), binding.RequiredKeys...),
		}
	}
	return bindings, nil
}

func equalCapabilityPreflightSecretRefBindings(left, right []lifecycle.SecretRefBinding) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index].BindingKey != right[index].BindingKey || left[index].SecretRef != right[index].SecretRef ||
			len(left[index].RequiredKeys) != len(right[index].RequiredKeys) {
			return false
		}
		for keyIndex := range left[index].RequiredKeys {
			if left[index].RequiredKeys[keyIndex] != right[index].RequiredKeys[keyIndex] {
				return false
			}
		}
	}
	return true
}

func encodeCapabilityPreflightTargetBindings(
	raw json.RawMessage,
	bindings []lifecycle.SecretRefBinding,
) (json.RawMessage, error) {
	_, target, err := canonicalCapabilityPreflightJSONObject(raw)
	if err != nil {
		return nil, ErrCapabilityPreflightInvalid
	}
	if len(bindings) == 0 {
		delete(target, "secretRefBindings")
	} else {
		target["secretRefBindings"] = bindings
	}
	encoded, err := json.Marshal(target)
	if err != nil {
		return nil, err
	}
	canonical, _, err := canonicalCapabilityPreflightJSONObject(encoded)
	return canonical, err
}

func decodeCapabilityPreflightRevisionSecretRefs(raw string) ([]capability.CanonicalSecretRef, error) {
	var records []struct {
		Provider        string `json:"provider"`
		TenantUID       string `json:"tenantUid,omitempty"`
		SecretUID       string `json:"secretUid,omitempty"`
		Version         string `json:"version,omitempty"`
		ClusterUID      string `json:"clusterUid,omitempty"`
		Namespace       string `json:"namespace,omitempty"`
		Name            string `json:"name,omitempty"`
		ResourceVersion string `json:"resourceVersion,omitempty"`
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&records); err != nil {
		return nil, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, errors.New("revision SecretRefs contain trailing data")
	}
	refs := make([]capability.CanonicalSecretRef, 0, len(records))
	canonical := make([]string, 0, len(records))
	for _, record := range records {
		ref := capability.CanonicalSecretRef{
			Provider: capability.SecretRefProvider(record.Provider), TenantUID: record.TenantUID,
			SecretUID: record.SecretUID, Version: record.Version, ClusterUID: record.ClusterUID,
			Namespace: record.Namespace, Name: record.Name, ResourceVersion: record.ResourceVersion,
		}
		parsed, err := capability.ParseSecretRef(ref.String())
		if err != nil || parsed != ref {
			return nil, errors.New("revision SecretRef is not canonical")
		}
		refs = append(refs, ref)
		canonical = append(canonical, ref.String())
	}
	if !sort.StringsAreSorted(canonical) {
		return nil, errors.New("revision SecretRefs are not sorted")
	}
	for index := 1; index < len(canonical); index++ {
		if canonical[index-1] == canonical[index] {
			return nil, errors.New("revision SecretRefs contain duplicates")
		}
	}
	return refs, nil
}

func removeCapabilityPreflightRevisionSecretNames(
	values map[string]interface{},
	schema lifecycle.UISchema,
	bindings []lifecycle.SecretRefBinding,
	scope capability.SecretScope,
	installationUID string,
	ownershipEpoch uint64,
) (map[string]interface{}, error) {
	if len(bindings) == 0 {
		return nil, ErrCapabilityPreflightInvalid
	}
	names := make(map[string]string, len(bindings))
	for _, binding := range bindings {
		if binding.BindingKey == "" || binding.SecretRef == "" {
			return nil, ErrCapabilityPreflightInvalid
		}
		if _, duplicate := names[binding.BindingKey]; duplicate {
			return nil, ErrCapabilityPreflightInvalid
		}
		names[binding.BindingKey] = lifecycle.MaterializedSecretName(scope.ClusterUID, scope.Namespace, installationUID, binding.BindingKey)
	}
	cleaned, err := lifecycle.RemoveInjectedSecretBindingNames(values, schema, names)
	if err != nil || ownershipEpoch == 0 {
		return nil, ErrCapabilityPreflightInvalid
	}
	return cleaned, nil
}

func equalCapabilityPreflightValues(left, right map[string]interface{}) bool {
	leftJSON, leftErr := json.Marshal(left)
	rightJSON, rightErr := json.Marshal(right)
	return leftErr == nil && rightErr == nil && bytes.Equal(leftJSON, rightJSON)
}

func equalCapabilityPreflightStoredJSON(left, right string) bool {
	leftCanonical, leftErr := capability.CanonicalizeStoredJSON(left, 2<<20)
	rightCanonical, rightErr := capability.CanonicalizeStoredJSON(right, 2<<20)
	return leftErr == nil && rightErr == nil && subtle.ConstantTimeCompare([]byte(leftCanonical), []byte(rightCanonical)) == 1
}

func decodeCapabilityPreflightValues(raw json.RawMessage) (map[string]interface{}, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var values map[string]interface{}
	if err := decoder.Decode(&values); err != nil || values == nil {
		return nil, ErrCapabilityPreflightInvalid
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, ErrCapabilityPreflightInvalid
	}
	if capabilityPreflightContainsInlineSecret(values) {
		return nil, ErrCapabilityPreflightInlineSecret
	}
	return values, nil
}

func parseCapabilityPreflightSecretReferences(values []string) ([]capability.CanonicalSecretRef, error) {
	result := make([]capability.CanonicalSecretRef, 0, len(values))
	for _, value := range values {
		ref, err := capability.ParseSecretRef(value)
		if err != nil || ref.String() != value {
			return nil, ErrCapabilityPreflightInvalid
		}
		result = append(result, ref)
	}
	return result, nil
}

func (resolver *GormCapabilityPreflightResolver) loadCatalogEvidence(
	ctx context.Context,
	packageKey, versionUID string,
) (capabilityPreflightCatalogEvidence, error) {
	var evidence capabilityPreflightCatalogEvidence
	err := resolver.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("uid = ?", strings.ToUpper(strings.TrimSpace(versionUID))).Take(&evidence.Version).Error; err != nil {
			return err
		}
		if err := tx.Where("id = ? AND package_key = ?", evidence.Version.PackageID, normalizeCapabilityPreflightPackageKey(packageKey)).Take(&evidence.Package).Error; err != nil {
			return err
		}
		var repository model.Repository
		if err := tx.Where("id = ?", evidence.Package.RepositoryID).Take(&repository).Error; err != nil {
			return err
		}
		if repository.ActiveSyncSnapshotID == nil || !repository.Enabled || repository.SyncStatus != model.RepositorySyncStatusReady {
			return ErrCapabilityPreflightResolutionUnavailable
		}
		var snapshot model.RepositorySyncSnapshot
		if err := tx.Where("id = ? AND repository_id = ? AND status = ?", *repository.ActiveSyncSnapshotID, repository.ID, "Active").Take(&snapshot).Error; err != nil {
			return err
		}
		var membership int64
		if err := tx.Model(&model.RepositorySnapshotVersion{}).
			Where("snapshot_id = ? AND package_version_id = ?", snapshot.ID, evidence.Version.ID).Count(&membership).Error; err != nil {
			return err
		}
		if membership != 1 || evidence.Version.ArtifactID == nil {
			return ErrCapabilityPreflightResolutionUnavailable
		}
		if err := tx.Where("id = ?", *evidence.Version.ArtifactID).Take(&evidence.Artifact).Error; err != nil {
			return err
		}
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return capabilityPreflightCatalogEvidence{}, ErrCapabilityPreflightResolutionUnavailable
		}
		return capabilityPreflightCatalogEvidence{}, err
	}
	if evidence.Package.LifecycleStatus != model.PackageLifecycleStatusActive ||
		evidence.Version.Status != model.PackageLifecycleStatusActive || evidence.Version.SignatureStatus != "Verified" ||
		evidence.Artifact.VerifiedAt == nil || evidence.Artifact.Size == 0 || evidence.Artifact.Size > uint64(resolver.maximumArtifactBytes) ||
		evidence.Version.ArtifactDigest != evidence.Artifact.Digest || evidence.Version.ArtifactRef != evidence.Artifact.StorageRef ||
		!capabilityPreflightDigestPattern.MatchString(evidence.Artifact.Digest) {
		return capabilityPreflightCatalogEvidence{}, ErrCapabilityPreflightResolutionUnavailable
	}
	return evidence, nil
}

func (resolver *GormCapabilityPreflightResolver) readVerifiedArtifact(ctx context.Context, artifact model.Artifact) ([]byte, error) {
	stream, err := resolver.artifacts.Open(ctx, artifact.Digest)
	if err != nil {
		return nil, fmt.Errorf("%w: open immutable artifact", ErrCapabilityPreflightResolutionUnavailable)
	}
	defer stream.Close()
	content, err := io.ReadAll(io.LimitReader(stream, resolver.maximumArtifactBytes+1))
	if err != nil || int64(len(content)) > resolver.maximumArtifactBytes || uint64(len(content)) != artifact.Size {
		return nil, fmt.Errorf("%w: immutable artifact size changed", ErrCapabilityPreflightResolutionUnavailable)
	}
	digest := sha256.Sum256(content)
	actual := hex.EncodeToString(digest[:])
	if subtle.ConstantTimeCompare([]byte(actual), []byte(artifact.Digest)) != 1 {
		return nil, fmt.Errorf("%w: immutable artifact digest changed", ErrCapabilityPreflightResolutionUnavailable)
	}
	return content, nil
}

// KubernetesCapabilityPreflightChangeSummarizer projects conservative change
// classes from the same live runtime used for ownership and baseline checks.
type KubernetesCapabilityPreflightChangeSummarizer struct {
	Runtime *lifecycle.KubernetesPreflightRuntime
}

func (summarizer KubernetesCapabilityPreflightChangeSummarizer) Summarize(
	context.Context,
	[]lifecycle.RenderedObject,
) ([]CapabilityPreflightChangeDecision, error) {
	return nil, ErrCapabilityPreflightResolutionUnavailable
}

func (summarizer KubernetesCapabilityPreflightChangeSummarizer) SummarizeScoped(
	ctx context.Context,
	scope capability.AuthorizationScope,
	objects []lifecycle.RenderedObject,
) ([]CapabilityPreflightChangeDecision, error) {
	if summarizer.Runtime == nil || ctx == nil || strings.TrimSpace(scope.Namespace) == "" {
		return nil, ErrCapabilityPreflightResolutionUnavailable
	}
	result := make([]CapabilityPreflightChangeDecision, 0, len(objects))
	for _, object := range objects {
		observation, err := summarizer.Runtime.ObserveInNamespace(ctx, scope.Namespace, object)
		if err != nil {
			return nil, err
		}
		decision := CapabilityPreflightChangeDecision{ResourceIdentity: object.Identity()}
		switch {
		case !observation.Exists:
			decision.ChangeType, decision.Summary = CapabilityPreflightChangeCreate, "RESOURCE_WILL_BE_CREATED"
		case !observation.Owned:
			decision.ChangeType, decision.Summary = CapabilityPreflightChangeConflict, "RESOURCE_OWNERSHIP_CONFLICT"
		case observation.DesiredSubset:
			decision.ChangeType, decision.Summary = CapabilityPreflightChangeUnchanged, "RESOURCE_MATCHES_DESIRED_STATE"
		default:
			decision.ChangeType, decision.Summary = CapabilityPreflightChangeUpdate, "OWNED_RESOURCE_WILL_BE_UPDATED"
		}
		result = append(result, decision)
	}
	return result, nil
}
