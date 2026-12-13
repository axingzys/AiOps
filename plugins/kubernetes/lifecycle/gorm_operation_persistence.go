// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package lifecycle

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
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
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/operation"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	DefaultMaximumHelmArtifactBytes = uint64(64 << 20)
	DefaultHelmMutationTimeout      = 10 * time.Minute
	MaximumHelmMutationTimeout      = 30 * time.Minute

	HMACPurposeExecutionBundle  = "execution-bundle"
	HMACPurposePreflightReceipt = "preflight-receipt"
)

var (
	errPersistentHelmBundleInvalid = errors.New("persistent Helm operation bundle is invalid")
	durableDigestPattern           = regexp.MustCompile(`^[a-f0-9]{64}$`)
	durableUIDPattern              = regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{26}$`)
	durableCodePattern             = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)
)

// ImmutableHelmArtifactReader reads from the content-addressed artifact store.
// Implementations must not resolve mutable repository tags. The adapter still
// verifies the returned byte count and SHA-256 digest before rendering.
type ImmutableHelmArtifactReader interface {
	ReadImmutableArtifact(ctx context.Context, storageRef string, maximumBytes uint64) ([]byte, error)
}

// VersionedHMACKeyResolver resolves server-side verification keys. Key bytes
// are copied and zeroed by the adapter and must never be included in an error.
type VersionedHMACKeyResolver interface {
	ResolveHMACKey(ctx context.Context, purpose, keyVersion string) ([]byte, error)
}

// SecretReferenceExecutionVerifier re-resolves only metadata for the exact
// immutable SecretRef versions. It must fail when an OpsHub version cannot be
// read anymore or a Kubernetes Secret resourceVersion changed. It never
// returns secret material to this generic persistence adapter.
type SecretReferenceExecutionVerifier interface {
	VerifySecretReferences(
		ctx context.Context,
		refs []capability.CanonicalSecretRef,
		scope capability.SecretScope,
		executor capability.ExecutorIdentity,
	) error
}

type persistentHelmEvidenceStore interface {
	LoadPersistentHelmEvidence(context.Context, model.Operation) (persistentHelmEvidence, error)
}

// GormHelmOperationPersistence is the production persistence boundary used by
// HelmOperationExecutor. Construction requires MySQL because the surrounding
// worker coordination and terminal transaction rely on MySQL 8 row locking.
// Constructing this adapter does not start a worker or enable a write gate.
type GormHelmOperationPersistence struct {
	store            persistentHelmEvidenceStore
	artifacts        ImmutableHelmArtifactReader
	keys             VersionedHMACKeyResolver
	secretReferences SecretReferenceExecutionVerifier
	renderer         Renderer
	maximumBytes     uint64
	now              func() time.Time
}

var (
	_ HelmOperationRequestLoader = (*GormHelmOperationPersistence)(nil)
	_ HelmOperationFinalizer     = (*GormHelmOperationPersistence)(nil)
)

func NewGormHelmOperationPersistence(
	db *gorm.DB,
	artifacts ImmutableHelmArtifactReader,
	keys VersionedHMACKeyResolver,
	secretReferences SecretReferenceExecutionVerifier,
) (*GormHelmOperationPersistence, error) {
	if db == nil || artifacts == nil || keys == nil || secretReferences == nil {
		return nil, errors.New("persistent Helm operation dependencies are incomplete")
	}
	if db.Config == nil || db.Dialector == nil || db.Dialector.Name() != "mysql" {
		return nil, errors.New("persistent Helm operation storage requires MySQL 8")
	}
	return newHelmOperationPersistence(
		&gormPersistentHelmEvidenceStore{db: db}, artifacts, keys, secretReferences,
	), nil
}

func newHelmOperationPersistence(
	store persistentHelmEvidenceStore,
	artifacts ImmutableHelmArtifactReader,
	keys VersionedHMACKeyResolver,
	secretReferences SecretReferenceExecutionVerifier,
) *GormHelmOperationPersistence {
	return &GormHelmOperationPersistence{
		store: store, artifacts: artifacts, keys: keys, secretReferences: secretReferences,
		renderer: HelmRenderer{}, maximumBytes: DefaultMaximumHelmArtifactBytes,
		now: func() time.Time { return time.Now().UTC() },
	}
}

type persistentHelmEvidence struct {
	Operation              model.Operation
	Preflight              model.Preflight
	Installation           model.Installation
	Ownership              model.EngineOwnership
	Package                model.Package
	PackageVersion         model.PackageVersion
	Artifact               model.Artifact
	RecoveryHold           *model.RecoveryHold
	TargetRevision         *model.Revision
	CurrentRevision        *model.Revision
	CurrentArtifact        *model.Artifact
	CurrentSourcePreflight *model.Preflight
	TargetSourcePreflight  *model.Preflight
}

type gormPersistentHelmEvidenceStore struct{ db *gorm.DB }

func (store *gormPersistentHelmEvidenceStore) LoadPersistentHelmEvidence(ctx context.Context, claimed model.Operation) (persistentHelmEvidence, error) {
	if store == nil || store.db == nil || store.db.Config == nil || store.db.Dialector == nil || store.db.Dialector.Name() != "mysql" {
		return persistentHelmEvidence{}, errors.New("persistent Helm evidence store requires MySQL 8")
	}
	var evidence persistentHelmEvidence
	err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("id = ? AND status = ?", claimed.ID, model.OperationStatusRunning).Take(&evidence.Operation).Error; err != nil {
			return err
		}
		if err := tx.Where("consumed_operation_id = ? AND consumed_at IS NOT NULL", claimed.ID).Take(&evidence.Preflight).Error; err != nil {
			return err
		}
		if claimed.ClusterID == nil {
			return fmt.Errorf("%w: operation cluster is missing", errPersistentHelmBundleInvalid)
		}
		if err := tx.Where("uid = ? AND cluster_id = ?", claimed.TargetUID, *claimed.ClusterID).Take(&evidence.Installation).Error; err != nil {
			return err
		}
		if err := tx.Where("scope_key = ?", claimed.ScopeKey).Take(&evidence.Ownership).Error; err != nil {
			return err
		}
		if err := tx.Where("id = ?", evidence.Preflight.PackageVersionID).Take(&evidence.PackageVersion).Error; err != nil {
			return err
		}
		if err := tx.Where("id = ?", evidence.PackageVersion.PackageID).Take(&evidence.Package).Error; err != nil {
			return err
		}
		if evidence.PackageVersion.ArtifactID == nil {
			return fmt.Errorf("%w: package version has no immutable artifact", errPersistentHelmBundleInvalid)
		}
		if err := tx.Where("id = ?", *evidence.PackageVersion.ArtifactID).Take(&evidence.Artifact).Error; err != nil {
			return err
		}

		var hold model.RecoveryHold
		holdErr := tx.Where("scope_key = ? AND status = ?", claimed.ScopeKey, model.RecoveryHoldStatusActive).Take(&hold).Error
		switch {
		case holdErr == nil:
			evidence.RecoveryHold = &hold
		case errors.Is(holdErr, gorm.ErrRecordNotFound):
		default:
			return holdErr
		}

		targetRevisionUID, err := targetRevisionUIDFromOperation(evidence.Operation)
		if err != nil {
			return err
		}
		if targetRevisionUID != "" {
			var revision model.Revision
			if err := tx.Where("installation_id = ? AND uid = ?", evidence.Installation.ID, targetRevisionUID).Take(&revision).Error; err != nil {
				return err
			}
			evidence.TargetRevision = &revision
		}
		if evidence.Preflight.BaseRevisionID != nil {
			var current model.Revision
			if err := tx.Where("id = ? AND installation_id = ?", *evidence.Preflight.BaseRevisionID, evidence.Installation.ID).
				Take(&current).Error; err != nil {
				return err
			}
			if current.ArtifactID == nil || current.SourceOperationID == 0 {
				return fmt.Errorf("%w: current revision render evidence is incomplete", errPersistentHelmBundleInvalid)
			}
			var currentArtifact model.Artifact
			if err := tx.Where("id = ?", *current.ArtifactID).Take(&currentArtifact).Error; err != nil {
				return err
			}
			var source model.Preflight
			if err := tx.Where("consumed_operation_id = ?", current.SourceOperationID).Take(&source).Error; err != nil {
				return err
			}
			evidence.CurrentRevision, evidence.CurrentArtifact, evidence.CurrentSourcePreflight = &current, &currentArtifact, &source
		}
		if evidence.TargetRevision != nil {
			if evidence.TargetRevision.SourceOperationID == 0 {
				return fmt.Errorf("%w: rollback target source evidence is incomplete", errPersistentHelmBundleInvalid)
			}
			var source model.Preflight
			if err := tx.Where("consumed_operation_id = ?", evidence.TargetRevision.SourceOperationID).Take(&source).Error; err != nil {
				return err
			}
			evidence.TargetSourcePreflight = &source
		}
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return persistentHelmEvidence{}, fmt.Errorf("load persistent Helm evidence: %w", err)
	}
	return evidence, nil
}

func (persistence *GormHelmOperationPersistence) LoadHelmMutation(ctx context.Context, claimed model.Operation) (HelmMutationRequest, error) {
	if persistence == nil || persistence.store == nil || persistence.artifacts == nil || persistence.keys == nil || persistence.secretReferences == nil || persistence.renderer == nil {
		return HelmMutationRequest{}, errors.New("persistent Helm operation adapter is unavailable")
	}
	if err := ctx.Err(); err != nil {
		return HelmMutationRequest{}, err
	}
	evidence, err := persistence.store.LoadPersistentHelmEvidence(ctx, claimed)
	if err != nil {
		return HelmMutationRequest{}, err
	}
	decoded, err := validateAndDecodePersistentHelmEvidence(evidence, claimed, persistence.now().UTC())
	if err != nil {
		return HelmMutationRequest{}, err
	}

	if err := verifyPersistentPreflightReceipt(ctx, persistence.keys, evidence.Preflight, decoded.result); err != nil {
		return HelmMutationRequest{}, err
	}
	secretScope := capability.SecretScope{
		TenantUID: decoded.result.ActorTenantUID, ClusterUID: decoded.result.ClusterUID, Namespace: decoded.preflightCommand.Namespace,
	}
	for _, ref := range decoded.secretRefs {
		if err := ref.ValidateScope(secretScope); err != nil {
			return HelmMutationRequest{}, fmt.Errorf("%w: SecretRef is outside the durable execution scope", errPersistentHelmBundleInvalid)
		}
	}
	if err := persistence.secretReferences.VerifySecretReferences(ctx, decoded.secretRefs, secretScope, capability.ExecutorIdentity{
		Ref: decoded.preflightCommand.Executor.Ref, CredentialVersion: decoded.preflightCommand.Executor.CredentialVersion,
	}); err != nil {
		return HelmMutationRequest{}, fmt.Errorf("%w: SecretRef version verification failed", errPersistentHelmBundleInvalid)
	}

	maximumBytes := persistence.maximumBytes
	if maximumBytes == 0 || maximumBytes > DefaultMaximumHelmArtifactBytes {
		maximumBytes = DefaultMaximumHelmArtifactBytes
	}
	archive, err := persistence.artifacts.ReadImmutableArtifact(ctx, evidence.Artifact.StorageRef, maximumBytes)
	if err != nil {
		return HelmMutationRequest{}, errors.New("read immutable Helm artifact failed")
	}
	if uint64(len(archive)) != evidence.Artifact.Size || uint64(len(archive)) > maximumBytes {
		return HelmMutationRequest{}, fmt.Errorf("%w: artifact size mismatch", errPersistentHelmBundleInvalid)
	}
	digest := sha256.Sum256(archive)
	if !hmac.Equal([]byte(hex.EncodeToString(digest[:])), []byte(evidence.Artifact.Digest)) {
		return HelmMutationRequest{}, fmt.Errorf("%w: artifact digest mismatch", errPersistentHelmBundleInvalid)
	}

	bundle, err := persistence.renderer.Render(ctx, RenderCommand{
		ChartArchive: archive, ReleaseName: decoded.preflightCommand.ReleaseName,
		Namespace: decoded.preflightCommand.Namespace, Revision: decoded.preflightCommand.Revision,
		IsUpgrade: decoded.preflightCommand.IsUpgrade, Values: decoded.values,
		KubeVersion:          decoded.preflightCommand.KubeVersion,
		APIVersions:          append([]string(nil), decoded.preflightCommand.APIVersions...),
		OwnershipAnnotations: cloneStringMap(decoded.preflightCommand.OwnershipAnnotations),
	})
	if err != nil {
		return HelmMutationRequest{}, fmt.Errorf("render persistent Helm operation: %w", err)
	}
	displayBundle, err := CombinedDisplayBundle(bundle, decoded.secretMaterializations)
	if err != nil || bundle.RendererVersion != evidence.Preflight.RendererVersion ||
		displayBundle.Digest() != evidence.Preflight.DisplayManifestDigest || len(bundle.Hooks) != 0 {
		return HelmMutationRequest{}, fmt.Errorf("%w: PREFLIGHT_MANIFEST_CHANGED", errPersistentHelmBundleInvalid)
	}
	crdApproval, err := CRDPhaseApprovalFromServerPrivateEvidence(decoded.result.ServerPrivatePhaseEvidence, bundle.CRDs)
	if err != nil {
		return HelmMutationRequest{}, fmt.Errorf("%w: %v", errPersistentHelmBundleInvalid, err)
	}
	secretApproval, err := SecretMaterializationApprovalFromServerPrivateEvidence(
		decoded.result.ServerPrivatePhaseEvidence, decoded.secretMaterializations,
	)
	if err != nil {
		return HelmMutationRequest{}, fmt.Errorf("%w: %v", errPersistentHelmBundleInvalid, err)
	}
	actualRiskHash := RiskSetHash(preflightRiskSet(bundle, decoded.result.HelmMutationPlan, false))
	if actualRiskHash != evidence.Preflight.RiskSetHash || RiskSetHash(decoded.result.Risks) != evidence.Preflight.RiskSetHash {
		return HelmMutationRequest{}, fmt.Errorf("%w: preflight risk set changed", errPersistentHelmBundleInvalid)
	}
	if !riskApprovalsCover(decoded.result.Risks, decoded.operationCommand.RiskAcknowledgements) {
		return HelmMutationRequest{}, fmt.Errorf("%w: required risk acknowledgement is missing", errPersistentHelmBundleInvalid)
	}
	executionPayload, err := executionBundlePayload(bundle, decoded.secretRefs, evidence.Preflight.ResourceBaselineHash, evidence.Preflight.RiskSetHash, decoded.result.HelmMutationPlan)
	if err != nil {
		return HelmMutationRequest{}, fmt.Errorf("build execution bundle verification payload: %w", err)
	}
	if err := verifyVersionedHMAC(ctx, persistence.keys, HMACPurposeExecutionBundle, evidence.Preflight.MACKeyVersion, executionPayload, evidence.Preflight.ExecutionBundleMAC, false); err != nil {
		return HelmMutationRequest{}, fmt.Errorf("%w: execution bundle HMAC mismatch", errPersistentHelmBundleInvalid)
	}

	targetRevision := 0
	if decoded.command == HelmRollback {
		if evidence.TargetRevision == nil || evidence.TargetRevision.HelmRevision == nil || *evidence.TargetRevision.HelmRevision == 0 {
			return HelmMutationRequest{}, fmt.Errorf("%w: rollback target has no Helm revision", errPersistentHelmBundleInvalid)
		}
		targetRevision = int(*evidence.TargetRevision.HelmRevision)
	}
	var currentRelease *CurrentHelmReleaseEvidence
	if actionRequiresCurrentHelmRelease(capability.ActionName(evidence.Operation.Action)) {
		if decoded.result.HelmMutationPlan == nil || evidence.CurrentRevision == nil || evidence.CurrentArtifact == nil ||
			evidence.CurrentSourcePreflight == nil {
			return HelmMutationRequest{}, fmt.Errorf("%w: signed current Helm mutation evidence is missing", errPersistentHelmBundleInvalid)
		}
		if err := ValidateHelmMutationPlan(*decoded.result.HelmMutationPlan); err != nil ||
			decoded.result.HelmMutationPlan.Action != capability.ActionName(evidence.Operation.Action) {
			return HelmMutationRequest{}, fmt.Errorf("%w: signed Helm mutation plan is invalid", errPersistentHelmBundleInvalid)
		}
		current, currentErr := persistence.reconstructPersistentCurrentRelease(
			ctx, evidence.Installation, evidence.Ownership.OwnershipEpoch, *evidence.CurrentRevision,
			*evidence.CurrentArtifact, *evidence.CurrentSourcePreflight, decoded.result,
			capability.ActionName(evidence.Operation.Action) == capability.ActionInstallationMigrate,
			capability.ActionName(evidence.Operation.Action) == capability.ActionInstallationUninstall,
		)
		if currentErr != nil {
			return HelmMutationRequest{}, currentErr
		}
		if err := validateUninstallCurrentReleaseBinding(
			capability.ActionName(evidence.Operation.Action), decoded.preflightCommand.Revision,
			bundle, current, decoded.result.HelmMutationPlan,
		); err != nil {
			return HelmMutationRequest{}, err
		}
		if decoded.command == HelmRollback {
			if evidence.TargetRevision == nil || evidence.TargetSourcePreflight == nil {
				return HelmMutationRequest{}, fmt.Errorf("%w: rollback historical target evidence is missing", errPersistentHelmBundleInvalid)
			}
			historical, historicalErr := persistence.reconstructPersistentHistoricalRelease(
				ctx, evidence.Installation, evidence.Ownership.OwnershipEpoch, *evidence.TargetRevision,
				evidence.Artifact, *evidence.TargetSourcePreflight, decoded.result,
			)
			if historicalErr != nil {
				return HelmMutationRequest{}, historicalErr
			}
			current.NativeRollbackTarget = &historical
		}
		currentRelease = &current
	}
	if !actionRequiresCurrentHelmRelease(capability.ActionName(evidence.Operation.Action)) {
		if decoded.result.HelmMutationPlan == nil || ValidateHelmMutationPlan(*decoded.result.HelmMutationPlan) != nil ||
			decoded.result.HelmMutationPlan.Action != capability.ActionName(evidence.Operation.Action) {
			return HelmMutationRequest{}, fmt.Errorf("%w: signed Helm mutation plan is invalid", errPersistentHelmBundleInvalid)
		}
	}
	return HelmMutationRequest{
		Command: decoded.command, Action: capability.ActionName(evidence.Operation.Action), PackageKey: evidence.Package.PackageKey,
		ClusterUID: decoded.result.ClusterUID, ActorUID: decoded.result.ActorUID, ActorTenantUID: decoded.result.ActorTenantUID,
		InstallationUID: evidence.Installation.UID,
		OperationUID:    evidence.Operation.UID, ExecutorCredentialIdentity: decoded.preflightCommand.Executor.Ref,
		ExecutorCredentialVersion: decoded.preflightCommand.Executor.CredentialVersion,
		OwnershipEpoch:            int64(evidence.Operation.OwnershipEpoch), ReleaseName: decoded.preflightCommand.ReleaseName,
		Namespace: decoded.preflightCommand.Namespace, ChartArchive: archive, Values: decoded.values,
		KubeVersion:    decoded.preflightCommand.KubeVersion,
		APIVersions:    append([]string(nil), decoded.preflightCommand.APIVersions...),
		ApprovedBundle: bundle, CurrentRelease: currentRelease, HelmMutationPlan: decoded.result.HelmMutationPlan,
		CRDPhaseApproval:           crdApproval,
		SecretMaterializationSpecs: decoded.secretMaterializations, SecretMaterializationApproval: secretApproval,
		RequiredAccesses:     append([]capability.KubernetesAccess(nil), decoded.result.Permissions...),
		ResourceBaselineHash: evidence.Preflight.ResourceBaselineHash,
		CRDBaselineHash:      decoded.result.CRDBaselineHash,
		RegularBaselineHash:  decoded.result.RegularBaselineHash,
		SecretBaselineHash:   decoded.result.SecretBaselineHash,
		TargetRevision:       targetRevision, Timeout: decoded.timeout,
	}, nil
}

func (persistence *GormHelmOperationPersistence) reconstructPersistentCurrentRelease(
	ctx context.Context,
	installation model.Installation,
	currentEpoch uint64,
	revision model.Revision,
	artifact model.Artifact,
	source model.Preflight,
	operationResult persistentPreflightResult,
	legacy bool,
	uninstall bool,
) (CurrentHelmReleaseEvidence, error) {
	bundle, display, err := persistence.reconstructPersistentRevisionBundles(
		ctx, installation, currentEpoch, revision, artifact, source, operationResult, legacy,
	)
	if err != nil {
		return CurrentHelmReleaseEvidence{}, err
	}
	return CurrentHelmReleaseEvidence{
		Revision: *revision.HelmRevision, Bundle: bundle, DisplayBundle: display,
		LegacyOwnership: legacy, Uninstall: uninstall,
	}, nil
}

func (persistence *GormHelmOperationPersistence) reconstructPersistentHistoricalRelease(
	ctx context.Context,
	installation model.Installation,
	currentEpoch uint64,
	revision model.Revision,
	artifact model.Artifact,
	source model.Preflight,
	operationResult persistentPreflightResult,
) (HistoricalHelmReleaseEvidence, error) {
	bundle, display, err := persistence.reconstructPersistentRevisionBundles(
		ctx, installation, currentEpoch, revision, artifact, source, operationResult, false,
	)
	if err != nil {
		return HistoricalHelmReleaseEvidence{}, err
	}
	return HistoricalHelmReleaseEvidence{Revision: *revision.HelmRevision, Bundle: bundle, DisplayBundle: display}, nil
}

func (persistence *GormHelmOperationPersistence) reconstructPersistentRevisionBundles(
	ctx context.Context,
	installation model.Installation,
	currentEpoch uint64,
	revision model.Revision,
	artifact model.Artifact,
	source model.Preflight,
	operationResult persistentPreflightResult,
	allowHistoricalEpoch bool,
) (RenderedBundle, RenderedBundle, error) {
	if revision.ID == 0 || revision.HelmRevision == nil || *revision.HelmRevision == 0 || revision.ArtifactID == nil ||
		*revision.ArtifactID != artifact.ID || revision.ArtifactDigest != artifact.Digest || source.ID == 0 ||
		source.ConsumedOperationID == nil || *source.ConsumedOperationID != revision.SourceOperationID ||
		source.PackageVersionID != revision.PackageVersionID || source.ArtifactDigest != revision.ArtifactDigest ||
		source.DisplayManifestDigest != revision.DisplayManifestDigest || source.RendererVersion != RendererVersion ||
		!canonicalJSONEqual(source.EffectiveValuesRedactedJSON, revision.EffectiveValuesRedactedJSON) ||
		!canonicalJSONEqual(source.SecretRefVersionsJSON, revision.SecretRefsJSON) {
		return RenderedBundle{}, RenderedBundle{}, fmt.Errorf("%w: immutable current revision evidence changed", errPersistentHelmBundleInvalid)
	}
	var command persistentPreflightCommand
	if decodeStrictJSONObject(source.CanonicalCommandJSONRedacted, 128<<10, &command) != nil ||
		command.ReleaseName != installation.ReleaseName || command.Namespace != installation.Namespace ||
		command.Revision != int(*revision.HelmRevision) || command.Executor.Ref == "" || command.Executor.CredentialVersion == "" {
		return RenderedBundle{}, RenderedBundle{}, fmt.Errorf("%w: immutable current render command changed", errPersistentHelmBundleInvalid)
	}
	renderEpoch, epochErr := strconv.ParseUint(command.OwnershipAnnotations[AnnotationOwnershipEpoch], 10, 64)
	if epochErr != nil || renderEpoch == 0 || command.OwnershipAnnotations[AnnotationInstallationUID] != installation.UID ||
		len(command.OwnershipAnnotations) != 2 || (!allowHistoricalEpoch && renderEpoch != currentEpoch) {
		return RenderedBundle{}, RenderedBundle{}, fmt.Errorf("%w: immutable current ownership evidence changed", errPersistentHelmBundleInvalid)
	}
	values := map[string]interface{}{}
	if decodeStrictJSONObject(revision.EffectiveValuesRedactedJSON, 2<<20, &values) != nil || containsRedactionSentinel(values) {
		return RenderedBundle{}, RenderedBundle{}, fmt.Errorf("%w: immutable current values changed", errPersistentHelmBundleInvalid)
	}
	archive, err := persistence.readAndVerifyPersistentArtifact(ctx, artifact)
	if err != nil {
		return RenderedBundle{}, RenderedBundle{}, err
	}
	bundle, err := persistence.renderer.Render(ctx, RenderCommand{
		ChartArchive: archive, ReleaseName: command.ReleaseName, Namespace: command.Namespace,
		Revision: command.Revision, IsUpgrade: command.IsUpgrade, Values: values,
		KubeVersion: command.KubeVersion, APIVersions: append([]string(nil), command.APIVersions...),
		OwnershipAnnotations: cloneStringMap(command.OwnershipAnnotations),
	})
	zeroBytes(archive)
	if err != nil || bundle.RendererVersion != source.RendererVersion || len(bundle.Hooks) != 0 {
		return RenderedBundle{}, RenderedBundle{}, fmt.Errorf("%w: immutable current render changed", errPersistentHelmBundleInvalid)
	}
	refs, err := decodePersistentSecretRefs(revision.SecretRefsJSON)
	if err != nil {
		return RenderedBundle{}, RenderedBundle{}, fmt.Errorf("%w: immutable current SecretRefs changed", errPersistentHelmBundleInvalid)
	}
	var target persistentPreflightTarget
	if decodeStrictJSONObject(source.TargetJSON, 2<<20, &target) != nil || target.Namespace != installation.Namespace ||
		target.ReleaseName != installation.ReleaseName || (target.InstallationID != "" && target.InstallationID != installation.UID) {
		return RenderedBundle{}, RenderedBundle{}, fmt.Errorf("%w: immutable current target changed", errPersistentHelmBundleInvalid)
	}
	var sourceResult persistentPreflightResult
	if decodeStrictJSONObject(source.ResultJSON, 4<<20, &sourceResult) != nil || sourceResult.ClusterUID != operationResult.ClusterUID ||
		sourceResult.ActorTenantUID != operationResult.ActorTenantUID {
		return RenderedBundle{}, RenderedBundle{}, fmt.Errorf("%w: immutable current execution scope changed", errPersistentHelmBundleInvalid)
	}
	materializations, err := BuildSecretMaterializationSpecs(
		capability.SecretScope{TenantUID: sourceResult.ActorTenantUID, ClusterUID: sourceResult.ClusterUID, Namespace: installation.Namespace},
		installation.UID, renderEpoch, refs, target.SecretRefBindings,
	)
	if err != nil {
		return RenderedBundle{}, RenderedBundle{}, fmt.Errorf("%w: immutable current Secret targets changed", errPersistentHelmBundleInvalid)
	}
	display, err := CombinedDisplayBundle(bundle, materializations)
	inventory, inventoryErr := helmResourceInventory(bundle)
	if err != nil || inventoryErr != nil || display.Digest() != revision.DisplayManifestDigest ||
		!canonicalJSONEqual(inventory, revision.ResourceInventoryJSON) {
		return RenderedBundle{}, RenderedBundle{}, fmt.Errorf("%w: immutable current bundle changed", errPersistentHelmBundleInvalid)
	}
	return bundle, display, nil
}

func (persistence *GormHelmOperationPersistence) readAndVerifyPersistentArtifact(
	ctx context.Context,
	artifact model.Artifact,
) ([]byte, error) {
	maximumBytes := persistence.maximumBytes
	if maximumBytes == 0 || maximumBytes > DefaultMaximumHelmArtifactBytes {
		maximumBytes = DefaultMaximumHelmArtifactBytes
	}
	archive, err := persistence.artifacts.ReadImmutableArtifact(ctx, artifact.StorageRef, maximumBytes)
	if err != nil || uint64(len(archive)) != artifact.Size || uint64(len(archive)) > maximumBytes {
		zeroBytes(archive)
		return nil, fmt.Errorf("%w: immutable historical artifact changed", errPersistentHelmBundleInvalid)
	}
	digest := sha256.Sum256(archive)
	if subtle.ConstantTimeCompare([]byte(hex.EncodeToString(digest[:])), []byte(artifact.Digest)) != 1 {
		zeroBytes(archive)
		return nil, fmt.Errorf("%w: immutable historical artifact changed", errPersistentHelmBundleInvalid)
	}
	return archive, nil
}

type decodedPersistentHelmEvidence struct {
	command                HelmCommand
	timeout                time.Duration
	values                 map[string]interface{}
	secretRefs             []capability.CanonicalSecretRef
	secretMaterializations []SecretMaterializationSpec
	preflightCommand       persistentPreflightCommand
	operationCommand       persistentOperationCommand
	result                 persistentPreflightResult
}

type persistentPreflightTarget struct {
	Namespace         string             `json:"namespace"`
	ReleaseName       string             `json:"releaseName"`
	InstallationID    string             `json:"installationId,omitempty"`
	ActionSpec        json.RawMessage    `json:"actionSpec,omitempty"`
	SecretRefBindings []SecretRefBinding `json:"secretRefBindings,omitempty"`
}

func verifiedPersistentLifecycleUISchema(version model.PackageVersion) (UISchema, error) {
	valuesSchema, err := canonicalPersistentPackageJSONObject(version.ValuesSchemaJSON)
	if err != nil || !persistentPackageJSONDigestMatches(valuesSchema, version.ValuesSchemaDigest) {
		return UISchema{}, errors.New("verified values schema digest changed")
	}
	uiSchema, err := canonicalPersistentPackageJSONObject(version.UISchemaJSON)
	if err != nil || !persistentPackageJSONDigestMatches(uiSchema, version.UISchemaDigest) {
		return UISchema{}, errors.New("verified UI schema digest changed")
	}
	return ParseAndValidateUISchema(uiSchema, valuesSchema, ManagedLifecycleUISchemaPolicy())
}

func canonicalPersistentPackageJSONObject(raw string) ([]byte, error) {
	canonical, err := capability.CanonicalizeStoredJSON(raw, 2<<20)
	if err != nil || len(canonical) == 0 || canonical[0] != '{' {
		return nil, errors.New("package schema is invalid")
	}
	return []byte(canonical), nil
}

func persistentPackageJSONDigestMatches(canonical []byte, expected string) bool {
	expectedBytes, err := hex.DecodeString(strings.ToLower(strings.TrimSpace(expected)))
	if err != nil || len(expectedBytes) != sha256.Size {
		return false
	}
	digest := sha256.Sum256(canonical)
	return subtle.ConstantTimeCompare(digest[:], expectedBytes) == 1
}

func equalPersistentSecretRefBindings(left, right []SecretRefBinding) bool {
	leftJSON, leftErr := json.Marshal(left)
	rightJSON, rightErr := json.Marshal(right)
	return leftErr == nil && rightErr == nil && bytes.Equal(leftJSON, rightJSON)
}

type persistentPreflightCommand struct {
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

type persistentOperationCommand struct {
	SchemaVersion            string                `json:"schemaVersion"`
	PreflightUID             string                `json:"preflightUid"`
	PackageKey               string                `json:"packageKey"`
	PackageVersionInternalID uint64                `json:"packageVersionInternalId"`
	Action                   capability.ActionName `json:"action"`
	ActionSpec               json.RawMessage       `json:"actionSpec"`
	RiskAcknowledgements     []string              `json:"riskAcknowledgements"`
	ExecutorRef              string                `json:"executorRef"`
	ExecutorCredential       string                `json:"executorCredentialVersion"`
}

type persistentPreflightResult struct {
	PackageKey                 string                              `json:"packageKey"`
	PackageVersionID           string                              `json:"packageVersionId"`
	Risks                      []Risk                              `json:"risks"`
	Permissions                []capability.KubernetesAccess       `json:"permissions"`
	RiskSummary                persistentPreflightRiskSummary      `json:"riskSummary"`
	DiffSummary                persistentPreflightDiffSummary      `json:"diffSummary"`
	ResourceChanges            []persistentPreflightResourceChange `json:"resourceChanges"`
	RenderedManifest           string                              `json:"renderedManifest"`
	Redacted                   bool                                `json:"redacted"`
	ExecutorRef                string                              `json:"executorRef"`
	ExecutorCredentialVersion  string                              `json:"executorCredentialVersion"`
	ReceiptBindingMAC          string                              `json:"receiptBindingMac"`
	ReceiptBindingKeyVersion   string                              `json:"receiptBindingKeyVersion"`
	EvidenceDigest             string                              `json:"evidenceDigest"`
	ClusterUID                 string                              `json:"clusterUid"`
	Namespace                  string                              `json:"namespace"`
	ReleaseName                string                              `json:"releaseName"`
	ActorUID                   string                              `json:"actorUid"`
	ActorTenantUID             string                              `json:"actorTenantUid"`
	CRDBaselineHash            string                              `json:"crdBaselineHash"`
	RegularBaselineHash        string                              `json:"regularBaselineHash"`
	SecretBaselineHash         string                              `json:"secretBaselineHash"`
	ServerPrivatePhaseEvidence *ServerPrivatePhaseEvidence         `json:"serverPrivatePhaseEvidence,omitempty"`
	HelmMutationPlan           *HelmMutationPlan                   `json:"helmMutationPlan,omitempty"`
}

type persistentPreflightRiskSummary struct {
	Critical         int `json:"critical"`
	High             int `json:"high"`
	Medium           int `json:"medium"`
	Low              int `json:"low"`
	RequiresApproval int `json:"requiresApproval"`
	Total            int `json:"total"`
}

type persistentPreflightDiffSummary struct {
	Create int `json:"create"`
	Update int `json:"update"`
	// Delete and Retain were added after the first capability-v2 receipts had
	// already been signed. Keep them omitted at zero so decoding and
	// re-marshalling an older receipt preserves its evidence digest. Their
	// declaration order must also match the service's signed DTO because the
	// evidence digest uses encoding/json's deterministic struct field order.
	Delete    int `json:"delete,omitempty"`
	Retain    int `json:"retain,omitempty"`
	Unchanged int `json:"unchanged"`
	Conflict  int `json:"conflict"`
	Unknown   int `json:"unknown"`
	Total     int `json:"total"`
}

type persistentPreflightResourceChange struct {
	ResourceIdentity string `json:"resourceIdentity"`
	APIVersion       string `json:"apiVersion"`
	Kind             string `json:"kind"`
	Namespace        string `json:"namespace,omitempty"`
	Name             string `json:"name"`
	Phase            string `json:"phase"`
	ChangeType       string `json:"changeType"`
	Summary          string `json:"summary,omitempty"`
}

type persistentSecretRef struct {
	Provider        string `json:"provider"`
	TenantUID       string `json:"tenantUid,omitempty"`
	SecretUID       string `json:"secretUid,omitempty"`
	Version         string `json:"version,omitempty"`
	ClusterUID      string `json:"clusterUid,omitempty"`
	Namespace       string `json:"namespace,omitempty"`
	Name            string `json:"name,omitempty"`
	ResourceVersion string `json:"resourceVersion,omitempty"`
}

func validateAndDecodePersistentHelmEvidence(evidence persistentHelmEvidence, claimed model.Operation, now time.Time) (decodedPersistentHelmEvidence, error) {
	op := evidence.Operation
	if claimed.ID == 0 || op.ID != claimed.ID || op.UID != claimed.UID || op.TargetType != "installation" || op.TargetUID != claimed.TargetUID ||
		op.ScopeKey != claimed.ScopeKey || op.Action != claimed.Action || op.Status != model.OperationStatusRunning ||
		op.ClusterID == nil || claimed.ClusterID == nil || *op.ClusterID == 0 || *op.ClusterID != *claimed.ClusterID ||
		op.OperatorID == 0 || op.OperatorID != claimed.OperatorID || op.OwnershipEpoch == 0 || op.OwnershipEpoch != claimed.OwnershipEpoch ||
		op.DesiredGeneration == 0 || op.DesiredGeneration != claimed.DesiredGeneration || op.RequestHash != claimed.RequestHash ||
		op.CommandJSONRedacted != claimed.CommandJSONRedacted || op.ExecutorCredentialVersion == nil || claimed.ExecutorCredentialVersion == nil ||
		*op.ExecutorCredentialVersion != *claimed.ExecutorCredentialVersion || op.MaxAttempts != operation.DefaultMaxAttempts {
		return decodedPersistentHelmEvidence{}, fmt.Errorf("%w: durable operation identity is incomplete or changed", errPersistentHelmBundleInvalid)
	}
	if evidence.Installation.ID == 0 || evidence.Installation.UID != op.TargetUID || evidence.Installation.ClusterID != *op.ClusterID ||
		evidence.Installation.OwnershipKey != op.ScopeKey || evidence.Installation.Generation != op.DesiredGeneration ||
		evidence.Installation.NextRevisionNumber == 0 {
		return decodedPersistentHelmEvidence{}, fmt.Errorf("%w: installation generation or scope changed", errPersistentHelmBundleInvalid)
	}
	if evidence.Ownership.ScopeKey != op.ScopeKey || evidence.Ownership.Owner != model.EngineOwnerNew || evidence.Ownership.OwnershipEpoch != op.OwnershipEpoch {
		return decodedPersistentHelmEvidence{}, fmt.Errorf("%w: ownership epoch changed", errPersistentHelmBundleInvalid)
	}
	if evidence.RecoveryHold != nil && capability.ActionName(op.Action) != capability.ActionInstallationResolveRecovery {
		return decodedPersistentHelmEvidence{}, fmt.Errorf("%w: RECOVERY_HOLD_ACTIVE", errPersistentHelmBundleInvalid)
	}

	preflight := evidence.Preflight
	if preflight.ID == 0 || preflight.ConsumedOperationID == nil || *preflight.ConsumedOperationID != op.ID || preflight.ConsumedAt == nil ||
		preflight.ClusterID != *op.ClusterID || preflight.OperatorID != op.OperatorID || preflight.Action != op.Action ||
		preflight.BaseGeneration+1 != op.DesiredGeneration || preflight.RenderContextHash != op.RequestHash || !now.Before(preflight.ExpiresAt.UTC()) ||
		!durableDigestPattern.MatchString(preflight.ArtifactDigest) || !durableDigestPattern.MatchString(preflight.DisplayManifestDigest) ||
		!durableDigestPattern.MatchString(preflight.ResourceBaselineHash) || !durableDigestPattern.MatchString(preflight.RiskSetHash) ||
		!durableDigestPattern.MatchString(preflight.ExecutionBundleMAC) || !durableCodePattern.MatchString(preflight.MACKeyVersion) ||
		strings.TrimSpace(preflight.RendererVersion) == "" {
		return decodedPersistentHelmEvidence{}, fmt.Errorf("%w: consumed preflight is incomplete, expired, or changed", errPersistentHelmBundleInvalid)
	}
	if preflight.InstallationID == nil && capability.ActionName(op.Action) != capability.ActionInstallationInstall {
		return decodedPersistentHelmEvidence{}, fmt.Errorf("%w: lifecycle preflight installation is missing", errPersistentHelmBundleInvalid)
	}
	if preflight.InstallationID != nil && *preflight.InstallationID != evidence.Installation.ID {
		return decodedPersistentHelmEvidence{}, fmt.Errorf("%w: preflight installation changed", errPersistentHelmBundleInvalid)
	}
	if capability.ActionName(op.Action) == capability.ActionInstallationInstall && preflight.InstallationID != nil {
		return decodedPersistentHelmEvidence{}, fmt.Errorf("%w: install preflight unexpectedly names an existing installation", errPersistentHelmBundleInvalid)
	}
	if preflight.BaseRevisionID == nil {
		if capability.ActionName(op.Action) != capability.ActionInstallationInstall || evidence.Installation.CurrentRevisionID != nil {
			return decodedPersistentHelmEvidence{}, fmt.Errorf("%w: base revision is missing", errPersistentHelmBundleInvalid)
		}
	} else if evidence.Installation.CurrentRevisionID == nil || *preflight.BaseRevisionID != *evidence.Installation.CurrentRevisionID {
		return decodedPersistentHelmEvidence{}, fmt.Errorf("%w: current revision changed", errPersistentHelmBundleInvalid)
	}

	if evidence.PackageVersion.ID == 0 || evidence.PackageVersion.ID != preflight.PackageVersionID || evidence.PackageVersion.PackageID != evidence.Package.ID ||
		evidence.PackageVersion.ArtifactID == nil || *evidence.PackageVersion.ArtifactID != evidence.Artifact.ID ||
		evidence.PackageVersion.ArtifactDigest != preflight.ArtifactDigest || evidence.PackageVersion.ArtifactDigest != evidence.Artifact.Digest ||
		evidence.PackageVersion.ArtifactRef != evidence.Artifact.StorageRef || evidence.Artifact.VerifiedAt == nil || evidence.Artifact.Size == 0 ||
		evidence.PackageVersion.Status != model.PackageLifecycleStatusActive || evidence.Package.LifecycleStatus != model.PackageLifecycleStatusActive ||
		evidence.PackageVersion.SignatureStatus != "Verified" || evidence.Installation.PackageID != evidence.Package.ID {
		return decodedPersistentHelmEvidence{}, fmt.Errorf("%w: package artifact is not an active verified immutable version", errPersistentHelmBundleInvalid)
	}

	var preflightCommand persistentPreflightCommand
	if err := decodeStrictJSONObject(preflight.CanonicalCommandJSONRedacted, 128<<10, &preflightCommand); err != nil {
		return decodedPersistentHelmEvidence{}, fmt.Errorf("%w: canonical preflight command: %v", errPersistentHelmBundleInvalid, err)
	}
	var operationCommand persistentOperationCommand
	if err := decodeStrictJSONObject(op.CommandJSONRedacted, 128<<10, &operationCommand); err != nil {
		return decodedPersistentHelmEvidence{}, fmt.Errorf("%w: durable operation command: %v", errPersistentHelmBundleInvalid, err)
	}
	var result persistentPreflightResult
	if err := decodeStrictJSONObject(preflight.ResultJSON, 4<<20, &result); err != nil {
		return decodedPersistentHelmEvidence{}, fmt.Errorf("%w: preflight result: %v", errPersistentHelmBundleInvalid, err)
	}
	if err := ValidateServerPrivatePhaseEvidence(result.ServerPrivatePhaseEvidence); err != nil {
		return decodedPersistentHelmEvidence{}, fmt.Errorf("%w: server-private phase evidence: %v", errPersistentHelmBundleInvalid, err)
	}
	action := capability.ActionName(op.Action)
	if actionRequiresHelmMutationPlan(action) {
		if result.HelmMutationPlan == nil || ValidateHelmMutationPlan(*result.HelmMutationPlan) != nil || result.HelmMutationPlan.Action != action {
			return decodedPersistentHelmEvidence{}, fmt.Errorf("%w: signed Helm mutation plan is missing or invalid", errPersistentHelmBundleInvalid)
		}
	} else if result.HelmMutationPlan != nil {
		return decodedPersistentHelmEvidence{}, fmt.Errorf("%w: unexpected Helm mutation plan", errPersistentHelmBundleInvalid)
	}
	if result.ServerPrivatePhaseEvidence != nil && (!durableDigestPattern.MatchString(result.CRDBaselineHash) ||
		!durableDigestPattern.MatchString(result.RegularBaselineHash) ||
		!durableDigestPattern.MatchString(result.SecretBaselineHash)) {
		return decodedPersistentHelmEvidence{}, fmt.Errorf("%w: phase baseline evidence is invalid", errPersistentHelmBundleInvalid)
	}
	var values map[string]interface{}
	if err := decodeStrictJSONObject(preflight.EffectiveValuesRedactedJSON, 2<<20, &values); err != nil || containsRedactionSentinel(values) {
		return decodedPersistentHelmEvidence{}, fmt.Errorf("%w: effective values are invalid or contain redacted material", errPersistentHelmBundleInvalid)
	}
	secretRefs, err := decodePersistentSecretRefs(preflight.SecretRefVersionsJSON)
	if err != nil {
		return decodedPersistentHelmEvidence{}, fmt.Errorf("%w: %v", errPersistentHelmBundleInvalid, err)
	}
	var target persistentPreflightTarget
	if err := decodeStrictJSONObject(preflight.TargetJSON, 2<<20, &target); err != nil ||
		target.Namespace != result.Namespace || target.ReleaseName != result.ReleaseName {
		return decodedPersistentHelmEvidence{}, fmt.Errorf("%w: preflight target or SecretRef bindings are invalid", errPersistentHelmBundleInvalid)
	}
	target.InstallationID = strings.ToUpper(strings.TrimSpace(target.InstallationID))
	if capability.ActionName(op.Action) == capability.ActionInstallationInstall {
		if target.InstallationID != "" {
			return decodedPersistentHelmEvidence{}, fmt.Errorf("%w: install target unexpectedly names an installation", errPersistentHelmBundleInvalid)
		}
	} else if target.InstallationID != evidence.Installation.UID || !durableUIDPattern.MatchString(target.InstallationID) {
		return decodedPersistentHelmEvidence{}, fmt.Errorf("%w: lifecycle target installation changed", errPersistentHelmBundleInvalid)
	}
	secretScope := capability.SecretScope{
		TenantUID: result.ActorTenantUID, ClusterUID: result.ClusterUID, Namespace: preflightCommand.Namespace,
	}
	secretMaterializations, err := BuildSecretMaterializationSpecs(
		secretScope, evidence.Installation.UID, op.OwnershipEpoch, secretRefs, target.SecretRefBindings,
	)
	if err != nil {
		return decodedPersistentHelmEvidence{}, fmt.Errorf("%w: SecretRef binding reconstruction failed", errPersistentHelmBundleInvalid)
	}
	if len(secretRefs) != 0 || len(target.SecretRefBindings) != 0 {
		uiSchema, schemaErr := verifiedPersistentLifecycleUISchema(evidence.PackageVersion)
		if schemaErr != nil {
			return decodedPersistentHelmEvidence{}, fmt.Errorf("%w: verified package schemas are unavailable", errPersistentHelmBundleInvalid)
		}
		secretNames := make(map[string]string, len(secretMaterializations))
		for _, spec := range secretMaterializations {
			secretNames[spec.BindingKey] = spec.Target.Name
		}
		userValues, removeErr := RemoveInjectedSecretBindingNames(values, uiSchema, secretNames)
		if removeErr != nil {
			return decodedPersistentHelmEvidence{}, fmt.Errorf("%w: deterministic Secret name binding changed", errPersistentHelmBundleInvalid)
		}
		normalizedBindings, normalizeErr := NormalizeSecretRefBindingsAgainstSchema(
			uiSchema, target.SecretRefBindings, secretRefs, userValues, secretScope,
		)
		if normalizeErr != nil || !equalPersistentSecretRefBindings(normalizedBindings, target.SecretRefBindings) {
			return decodedPersistentHelmEvidence{}, fmt.Errorf("%w: SecretRef bindings differ from verified package schema", errPersistentHelmBundleInvalid)
		}
	}

	command, err := helmCommandForAction(capability.ActionName(op.Action), operationCommand.ActionSpec)
	if err != nil {
		return decodedPersistentHelmEvidence{}, err
	}
	if operationCommand.SchemaVersion != capability.SchemaVersion || operationCommand.PreflightUID != preflight.UID ||
		operationCommand.PackageKey != evidence.Package.PackageKey || operationCommand.PackageVersionInternalID != preflight.PackageVersionID ||
		operationCommand.Action != capability.ActionName(op.Action) || operationCommand.ExecutorRef != preflightCommand.Executor.Ref ||
		operationCommand.ExecutorCredential != preflightCommand.Executor.CredentialVersion || *op.ExecutorCredentialVersion != preflightCommand.Executor.CredentialVersion ||
		result.PackageKey != evidence.Package.PackageKey || result.PackageVersionID != evidence.PackageVersion.UID ||
		result.ExecutorRef != preflightCommand.Executor.Ref || result.ExecutorCredentialVersion != preflightCommand.Executor.CredentialVersion ||
		result.Namespace != preflightCommand.Namespace || result.ReleaseName != preflightCommand.ReleaseName || !result.Redacted || strings.TrimSpace(result.ClusterUID) == "" ||
		strings.TrimSpace(result.ActorUID) == "" || strings.TrimSpace(result.ActorTenantUID) == "" {
		return decodedPersistentHelmEvidence{}, fmt.Errorf("%w: command, executor, or package binding changed", errPersistentHelmBundleInvalid)
	}
	if !persistentOperationActionSpecBound(operationCommand.ActionSpec, preflight.TargetJSON) {
		return decodedPersistentHelmEvidence{}, fmt.Errorf("%w: action specification is not bound to the preflight target", errPersistentHelmBundleInvalid)
	}
	if preflightCommand.Action != capability.ActionName(op.Action) || preflightCommand.ReleaseName != evidence.Installation.ReleaseName ||
		preflightCommand.Namespace != evidence.Installation.Namespace || preflightCommand.Revision <= 0 ||
		!safeDNSSubdomain(preflightCommand.ReleaseName) || !safeDNSSubdomain(preflightCommand.Namespace) {
		return decodedPersistentHelmEvidence{}, fmt.Errorf("%w: Helm target changed", errPersistentHelmBundleInvalid)
	}
	expectedAnnotations := map[string]string{
		AnnotationInstallationUID: evidence.Installation.UID,
		AnnotationOwnershipEpoch:  strconv.FormatUint(op.OwnershipEpoch, 10),
	}
	if !equalStringMap(preflightCommand.OwnershipAnnotations, expectedAnnotations) {
		return decodedPersistentHelmEvidence{}, fmt.Errorf("%w: ownership annotations changed", errPersistentHelmBundleInvalid)
	}
	if err := validateActionRenderMode(capability.ActionName(op.Action), preflightCommand.IsUpgrade); err != nil {
		return decodedPersistentHelmEvidence{}, err
	}
	if command == HelmRollback {
		if !persistentRollbackRevisionMatches(evidence.TargetRevision, evidence.Installation.ID, preflight) {
			return decodedPersistentHelmEvidence{}, fmt.Errorf("%w: rollback target does not match preflight", errPersistentHelmBundleInvalid)
		}
	}
	timeout, err := mutationTimeout(operationCommand.ActionSpec)
	if err != nil {
		return decodedPersistentHelmEvidence{}, err
	}
	return decodedPersistentHelmEvidence{
		command: command, timeout: timeout, values: values, secretRefs: secretRefs,
		secretMaterializations: secretMaterializations,
		preflightCommand:       preflightCommand, operationCommand: operationCommand, result: result,
	}, nil
}

func persistentRollbackRevisionMatches(target *model.Revision, installationID uint64, preflight model.Preflight) bool {
	return target != nil && target.InstallationID == installationID &&
		target.PackageVersionID == preflight.PackageVersionID && target.ArtifactDigest == preflight.ArtifactDigest &&
		canonicalJSONEqual(target.EffectiveValuesRedactedJSON, preflight.EffectiveValuesRedactedJSON) &&
		canonicalJSONEqual(target.SecretRefsJSON, preflight.SecretRefVersionsJSON)
}

func helmCommandForAction(action capability.ActionName, actionSpec json.RawMessage) (HelmCommand, error) {
	switch action {
	case capability.ActionInstallationInstall:
		return HelmInstall, nil
	case capability.ActionInstallationUpgrade, capability.ActionInstallationMigrate:
		return HelmUpgrade, nil
	case capability.ActionInstallationRollback:
		if target, err := targetRevisionUIDFromActionSpec(actionSpec); err != nil || target == "" {
			return "", fmt.Errorf("%w: rollback target revision is missing", errPersistentHelmBundleInvalid)
		}
		return HelmRollback, nil
	case capability.ActionInstallationUninstall:
		return HelmUninstall, nil
	case capability.ActionInstallationReconcile:
		return HelmReconcile, nil
	default:
		return "", fmt.Errorf("%w: action %q is not a Helm mutation", errPersistentHelmBundleInvalid, action)
	}
}

func validateActionRenderMode(action capability.ActionName, isUpgrade bool) error {
	if action == capability.ActionInstallationInstall && isUpgrade {
		return fmt.Errorf("%w: install preflight was rendered as upgrade", errPersistentHelmBundleInvalid)
	}
	// Uninstall must reproduce the immutable current Revision's original Helm
	// render mode. Revision one is commonly an install render (false), while a
	// later current Revision is commonly an upgrade render (true). The binding to
	// that exact Revision, plan and canonical bundle is checked after the current
	// release has been reconstructed below; accepting both values here does not
	// grant a caller freedom to choose a different manifest.
	if action != capability.ActionInstallationInstall && action != capability.ActionInstallationUninstall && !isUpgrade {
		return fmt.Errorf("%w: lifecycle preflight was not rendered as upgrade", errPersistentHelmBundleInvalid)
	}
	return nil
}

func validateUninstallCurrentReleaseBinding(
	action capability.ActionName,
	preflightRevision int,
	approved RenderedBundle,
	current CurrentHelmReleaseEvidence,
	plan *HelmMutationPlan,
) error {
	if action != capability.ActionInstallationUninstall {
		return nil
	}
	if preflightRevision <= 0 || uint64(preflightRevision) > uint64(^uint32(0)) ||
		uint32(preflightRevision) != current.Revision || !current.Uninstall || plan == nil || plan.ReleaseRevision != current.Revision ||
		approved.RendererVersion == "" || approved.RendererVersion != current.Bundle.RendererVersion ||
		approved.Digest() != current.Bundle.Digest() ||
		!bytes.Equal(approved.CanonicalBytes(), current.Bundle.CanonicalBytes()) {
		return fmt.Errorf("%w: uninstall render is not bound to the immutable current release", errPersistentHelmBundleInvalid)
	}
	return nil
}

func targetRevisionUIDFromOperation(operation model.Operation) (string, error) {
	var command persistentOperationCommand
	if err := decodeStrictJSONObject(operation.CommandJSONRedacted, 128<<10, &command); err != nil {
		return "", fmt.Errorf("%w: durable operation command: %v", errPersistentHelmBundleInvalid, err)
	}
	if capability.ActionName(operation.Action) != capability.ActionInstallationRollback {
		return "", nil
	}
	return targetRevisionUIDFromActionSpec(command.ActionSpec)
}

func targetRevisionUIDFromActionSpec(raw json.RawMessage) (string, error) {
	var spec map[string]interface{}
	if err := decodeStrictJSONObject(string(raw), 64<<10, &spec); err != nil {
		return "", err
	}
	value, _ := spec["targetRevisionId"].(string)
	uid := strings.ToUpper(strings.TrimSpace(value))
	if uid != "" && !durableUIDPattern.MatchString(uid) {
		return "", errors.New("invalid target revision UID")
	}
	return uid, nil
}

func mutationTimeout(raw json.RawMessage) (time.Duration, error) {
	var spec map[string]interface{}
	if err := decodeStrictJSONObject(string(raw), 64<<10, &spec); err != nil {
		return 0, fmt.Errorf("%w: invalid action specification", errPersistentHelmBundleInvalid)
	}
	policy, present := spec["failurePolicy"].(map[string]interface{})
	if !present {
		return DefaultHelmMutationTimeout, nil
	}
	rawSeconds, present := policy["timeoutSeconds"]
	if !present {
		return DefaultHelmMutationTimeout, nil
	}
	seconds, ok := rawSeconds.(float64)
	if !ok || seconds != float64(int64(seconds)) || seconds < 1 || seconds > MaximumHelmMutationTimeout.Seconds() {
		return 0, fmt.Errorf("%w: mutation timeout is outside the safe range", errPersistentHelmBundleInvalid)
	}
	return time.Duration(seconds) * time.Second, nil
}

func persistentOperationActionSpecBound(actionSpec json.RawMessage, targetJSON string) bool {
	var spec, target map[string]interface{}
	if decodeStrictJSONObject(string(actionSpec), 64<<10, &spec) != nil || decodeStrictJSONObject(targetJSON, 2<<20, &target) != nil {
		return false
	}
	nested, exists := target["actionSpec"]
	if !exists {
		return len(spec) == 0
	}
	left, leftErr := json.Marshal(spec)
	right, rightErr := json.Marshal(nested)
	return leftErr == nil && rightErr == nil && bytes.Equal(left, right)
}

func decodePersistentSecretRefs(raw string) ([]capability.CanonicalSecretRef, error) {
	var records []persistentSecretRef
	if err := decodeStrictJSON(raw, 256<<10, &records); err != nil {
		return nil, fmt.Errorf("invalid persisted SecretRefs: %w", err)
	}
	refs := make([]capability.CanonicalSecretRef, 0, len(records))
	canonical := make([]string, 0, len(records))
	for _, record := range records {
		ref := capability.CanonicalSecretRef{
			Provider: capability.SecretRefProvider(record.Provider), TenantUID: record.TenantUID,
			SecretUID: record.SecretUID, Version: record.Version, ClusterUID: record.ClusterUID,
			Namespace: record.Namespace, Name: record.Name, ResourceVersion: record.ResourceVersion,
		}
		rawRef := ref.String()
		parsed, err := capability.ParseSecretRef(rawRef)
		if err != nil || parsed != ref {
			return nil, errors.New("persisted SecretRef is not canonical")
		}
		refs = append(refs, ref)
		canonical = append(canonical, rawRef)
	}
	if !sort.StringsAreSorted(canonical) {
		return nil, errors.New("persisted SecretRefs are not sorted")
	}
	for index := 1; index < len(canonical); index++ {
		if canonical[index-1] == canonical[index] {
			return nil, errors.New("persisted SecretRefs contain duplicates")
		}
	}
	return refs, nil
}

func verifyPersistentPreflightReceipt(ctx context.Context, keys VersionedHMACKeyResolver, receipt model.Preflight, result persistentPreflightResult) error {
	if !durableDigestPattern.MatchString(result.ReceiptBindingMAC) || !durableCodePattern.MatchString(result.ReceiptBindingKeyVersion) ||
		!durableDigestPattern.MatchString(result.EvidenceDigest) {
		return fmt.Errorf("%w: preflight receipt attestation is incomplete", errPersistentHelmBundleInvalid)
	}
	evidenceDigest, err := persistentPreflightEvidenceDigest(result)
	if err != nil || !hmac.Equal([]byte(evidenceDigest), []byte(result.EvidenceDigest)) {
		return fmt.Errorf("%w: preflight evidence digest mismatch", errPersistentHelmBundleInvalid)
	}
	payload, err := persistentPreflightReceiptBindingPayload(receipt, result)
	if err != nil {
		return err
	}
	if err := verifyVersionedHMAC(ctx, keys, HMACPurposePreflightReceipt, result.ReceiptBindingKeyVersion, payload, result.ReceiptBindingMAC, true); err != nil {
		return fmt.Errorf("%w: preflight receipt binding mismatch", errPersistentHelmBundleInvalid)
	}
	return nil
}

func persistentPreflightEvidenceDigest(result persistentPreflightResult) (string, error) {
	result.ReceiptBindingMAC = ""
	result.ReceiptBindingKeyVersion = ""
	result.EvidenceDigest = ""
	encoded, err := json.Marshal(result)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:]), nil
}

func persistentPreflightReceiptBindingPayload(receipt model.Preflight, result persistentPreflightResult) ([]byte, error) {
	targetJSON, err := capability.CanonicalizeStoredJSON(receipt.TargetJSON, 2<<20)
	if err != nil {
		return nil, fmt.Errorf("%w: preflight target JSON is invalid", errPersistentHelmBundleInvalid)
	}
	commandJSON, err := capability.CanonicalizeStoredJSON(receipt.CanonicalCommandJSONRedacted, 128<<10)
	if err != nil {
		return nil, fmt.Errorf("%w: canonical preflight command JSON is invalid", errPersistentHelmBundleInvalid)
	}
	valuesJSON, err := capability.CanonicalizeStoredJSON(receipt.EffectiveValuesRedactedJSON, 2<<20)
	if err != nil {
		return nil, fmt.Errorf("%w: effective values JSON is invalid", errPersistentHelmBundleInvalid)
	}
	secretRefsJSON, err := capability.CanonicalizeStoredJSON(receipt.SecretRefVersionsJSON, 256<<10)
	if err != nil {
		return nil, fmt.Errorf("%w: SecretRef versions JSON is invalid", errPersistentHelmBundleInvalid)
	}
	payload := struct {
		PreflightUID              string                `json:"preflightUid"`
		ClusterID                 uint64                `json:"clusterId"`
		ActorID                   uint64                `json:"actorId"`
		PackageKey                string                `json:"packageKey"`
		PackageVersionID          uint64                `json:"packageVersionInternalId"`
		PackageVersionUID         string                `json:"packageVersionId"`
		Action                    capability.ActionName `json:"action"`
		InstallationID            *uint64               `json:"installationId"`
		BaseRevisionID            *uint64               `json:"baseRevisionId"`
		BaseGeneration            uint64                `json:"baseGeneration"`
		ArtifactDigest            string                `json:"artifactDigest"`
		RequestHash               string                `json:"requestHash"`
		RenderContextHash         string                `json:"renderContextHash"`
		TargetJSON                string                `json:"targetJson"`
		CanonicalCommandJSON      string                `json:"canonicalCommandJsonRedacted"`
		EffectiveValuesJSON       string                `json:"effectiveValuesJsonRedacted"`
		SecretRefVersionsJSON     string                `json:"secretRefVersionsJson"`
		DisplayManifestDigest     string                `json:"displayManifestDigest"`
		ResourceBaselineHash      string                `json:"resourceBaselineHash"`
		RiskSetHash               string                `json:"riskSetHash"`
		ExecutionBundleMAC        string                `json:"executionBundleMac"`
		ExecutionMACKeyVersion    string                `json:"executionMacKeyVersion"`
		ExecutorRef               string                `json:"executorRef"`
		ExecutorCredentialVersion string                `json:"executorCredentialVersion"`
		Namespace                 string                `json:"namespace"`
		ReleaseName               string                `json:"releaseName"`
		EvidenceDigest            string                `json:"evidenceDigest"`
		ExpiresAt                 string                `json:"expiresAt"`
	}{
		PreflightUID: receipt.UID, ClusterID: receipt.ClusterID, ActorID: receipt.OperatorID,
		PackageKey: result.PackageKey, PackageVersionID: receipt.PackageVersionID,
		PackageVersionUID: result.PackageVersionID, Action: capability.ActionName(receipt.Action),
		InstallationID: receipt.InstallationID, BaseRevisionID: receipt.BaseRevisionID, BaseGeneration: receipt.BaseGeneration,
		ArtifactDigest: receipt.ArtifactDigest, RequestHash: receipt.RequestHash, RenderContextHash: receipt.RenderContextHash,
		TargetJSON: targetJSON, CanonicalCommandJSON: commandJSON,
		EffectiveValuesJSON: valuesJSON, SecretRefVersionsJSON: secretRefsJSON,
		DisplayManifestDigest: receipt.DisplayManifestDigest, ResourceBaselineHash: receipt.ResourceBaselineHash,
		RiskSetHash: receipt.RiskSetHash, ExecutionBundleMAC: receipt.ExecutionBundleMAC,
		ExecutionMACKeyVersion: receipt.MACKeyVersion, ExecutorRef: result.ExecutorRef,
		ExecutorCredentialVersion: result.ExecutorCredentialVersion,
		Namespace:                 result.Namespace,
		ReleaseName:               result.ReleaseName,
		EvidenceDigest:            result.EvidenceDigest,
		ExpiresAt:                 receipt.ExpiresAt.UTC().Format(time.RFC3339Nano),
	}
	return json.Marshal(payload)
}

func verifyVersionedHMAC(ctx context.Context, keys VersionedHMACKeyResolver, purpose, keyVersion string, payload []byte, expected string, prefixVersion bool) error {
	resolved, err := keys.ResolveHMACKey(ctx, purpose, keyVersion)
	if err != nil {
		return err
	}
	key := append([]byte(nil), resolved...)
	defer zeroBytes(key)
	if len(key) < 32 {
		return errors.New("HMAC verification key is unavailable")
	}
	decoded, err := hex.DecodeString(expected)
	if err != nil || len(decoded) != sha256.Size {
		return errors.New("invalid HMAC encoding")
	}
	mac := hmac.New(sha256.New, key)
	if prefixVersion {
		_, _ = mac.Write([]byte(keyVersion + "\x00"))
	}
	_, _ = mac.Write(payload)
	if !hmac.Equal(decoded, mac.Sum(nil)) {
		return errors.New("HMAC verification failed")
	}
	return nil
}

func zeroBytes(value []byte) {
	for index := range value {
		value[index] = 0
	}
}

func riskApprovalsCover(risks []Risk, approvals []string) bool {
	known := make(map[string]struct{}, len(risks))
	required := make(map[string]struct{})
	for _, risk := range risks {
		if !durableCodePattern.MatchString(risk.Code) {
			return false
		}
		known[risk.Code] = struct{}{}
		if risk.RequiresApproval {
			required[risk.Code] = struct{}{}
		}
	}
	if !sort.StringsAreSorted(approvals) {
		return false
	}
	for index, approval := range approvals {
		if index > 0 && approvals[index-1] == approval {
			return false
		}
		if _, exists := known[approval]; !exists {
			return false
		}
		delete(required, approval)
	}
	return len(required) == 0
}

func decodeStrictJSONObject(raw string, maximumBytes int, target any) error {
	if strings.TrimSpace(raw) == "" || strings.TrimSpace(raw)[0] != '{' {
		return errors.New("JSON object is required")
	}
	return decodeStrictJSON(raw, maximumBytes, target)
}

func decodeStrictJSON(raw string, maximumBytes int, target any) error {
	if len(raw) == 0 || len(raw) > maximumBytes {
		return errors.New("JSON evidence is empty or too large")
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return errors.New("JSON evidence contains trailing data")
	}
	return nil
}

func containsRedactionSentinel(value any) bool {
	switch typed := value.(type) {
	case map[string]interface{}:
		for _, child := range typed {
			if containsRedactionSentinel(child) {
				return true
			}
		}
	case []interface{}:
		for _, child := range typed {
			if containsRedactionSentinel(child) {
				return true
			}
		}
	case string:
		return typed == "[REDACTED]"
	}
	return false
}

func safeDNSSubdomain(value string) bool {
	if value == "" || len(value) > 253 || strings.TrimSpace(value) != value {
		return false
	}
	for _, part := range strings.Split(value, ".") {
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

func equalStringMap(left, right map[string]string) bool {
	if len(left) != len(right) {
		return false
	}
	for key, value := range left {
		if right[key] != value {
			return false
		}
	}
	return true
}

func cloneStringMap(source map[string]string) map[string]string {
	result := make(map[string]string, len(source))
	for key, value := range source {
		result[key] = value
	}
	return result
}

// FinalizeHelmSuccess is called inside GormStore.Finalize's transaction. It
// locks Installation and ownership, idempotently creates exactly one Revision
// per source Operation, then advances the current pointer. No network call is
// performed while the transaction is open.
func (persistence *GormHelmOperationPersistence) FinalizeHelmSuccess(
	ctx context.Context,
	tx operation.DBTX,
	durable model.Operation,
	request HelmMutationRequest,
	result HelmMutationResult,
) error {
	db, err := helmFinalizerDB(tx)
	if err != nil {
		return err
	}
	if request.OperationUID != durable.UID || request.InstallationUID != durable.TargetUID || request.OwnershipEpoch <= 0 ||
		uint64(request.OwnershipEpoch) != durable.OwnershipEpoch || request.ReleaseName == "" || request.Namespace == "" {
		return fmt.Errorf("%w: finalizer request does not match operation", errPersistentHelmBundleInvalid)
	}
	installation, ownership, preflight, err := lockHelmFinalizerRows(db, durable)
	if err != nil {
		return err
	}
	if err := validateHelmFinalizerRows(installation, ownership, preflight, durable, request); err != nil {
		return err
	}
	now, err := helmFinalizerDatabaseTime(db)
	if err != nil {
		return err
	}

	if request.Command == HelmUninstall {
		if result.ReleaseName != request.ReleaseName || (result.Status != "uninstalled" && result.Status != "uninstalling") {
			return fmt.Errorf("%w: Helm uninstall result is incomplete", errPersistentHelmBundleInvalid)
		}
		return updateFinalizedInstallation(db, installation, durable, map[string]any{
			"current_revision_id": nil, "desired_package_version_id": nil,
			"lifecycle_status":    model.InstallationLifecycleStatusUninstalled,
			"observed_generation": durable.DesiredGeneration, "sync_status": "Synced", "health_status": "Unknown",
			"last_reconciled_at": now, "updated_by": durable.OperatorID, "updated_at": now,
		})
	}
	if result.ReleaseName != request.ReleaseName || result.Revision <= 0 || strings.TrimSpace(result.Status) == "" {
		return fmt.Errorf("%w: Helm success result is incomplete", errPersistentHelmBundleInvalid)
	}
	revision, created, err := createOrVerifyHelmRevision(db, durable, installation, preflight, request, result, now)
	if err != nil {
		return err
	}
	updates := map[string]any{
		"current_revision_id": revision.ID, "desired_package_version_id": preflight.PackageVersionID,
		"lifecycle_status":    model.InstallationLifecycleStatusInstalled,
		"observed_generation": durable.DesiredGeneration, "sync_status": "Synced", "health_status": "Unknown",
		"last_reconciled_at": now, "updated_by": durable.OperatorID, "updated_at": now,
	}
	if capability.ActionName(durable.Action) == capability.ActionInstallationMigrate {
		updates["management_mode"] = model.InstallationManagementModeManaged
	}
	if created {
		if installation.NextRevisionNumber == ^uint64(0) {
			return errors.New("installation revision number exhausted")
		}
		updates["next_revision_number"] = installation.NextRevisionNumber + 1
	}
	return updateFinalizedInstallation(db, installation, durable, updates)
}

func (persistence *GormHelmOperationPersistence) FinalizeHelmFailure(
	ctx context.Context,
	tx operation.DBTX,
	durable model.Operation,
	failure operation.SanitizedFailure,
) error {
	_ = ctx
	db, err := helmFinalizerDB(tx)
	if err != nil {
		return err
	}
	installation, ownership, err := lockHelmFailureFinalizerRows(db, durable)
	if err != nil {
		// A missing/corrupted target must not leave the durable Operation in
		// Running forever. The generic worker can still commit its final Event
		// and, for uncertain outcomes, the scope Recovery Hold.
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	if ownership.Owner != model.EngineOwnerNew || ownership.OwnershipEpoch != durable.OwnershipEpoch ||
		installation.Generation != durable.DesiredGeneration || installation.OwnershipKey != durable.ScopeKey {
		// Failure/hold bookkeeping must still close the Operation when the
		// target changed underneath an uncertain recovery, and cancellation
		// must never overwrite the newer target intent. Returning nil skips the
		// target update while keeping the generic terminal transaction intact.
		if failure.OutcomeUncertain || failure.Code == "RECOVERY_REQUIRED" || failure.Code == "OPERATION_CANCELLED" {
			return nil
		}
		return fmt.Errorf("%w: target changed before failure finalization", errPersistentHelmBundleInvalid)
	}
	now, err := helmFinalizerDatabaseTime(db)
	if err != nil {
		return err
	}
	if failure.Code == "OPERATION_CANCELLED" && !failure.OutcomeUncertain {
		updates := map[string]any{
			"observed_generation": durable.DesiredGeneration,
			"health_status":       "Unknown",
			"updated_by":          durable.OperatorID,
			"updated_at":          now,
		}
		if installation.CurrentRevisionID == nil {
			updates["desired_package_version_id"] = nil
			updates["lifecycle_status"] = model.InstallationLifecycleStatusUninstalled
			updates["sync_status"] = "Unknown"
		} else {
			var current model.Revision
			if err := db.Clauses(clause.Locking{Strength: "SHARE"}).
				Where("id = ? AND installation_id = ?", *installation.CurrentRevisionID, installation.ID).
				Take(&current).Error; err != nil {
				return fmt.Errorf("restore cancelled operation target: %w", err)
			}
			updates["desired_package_version_id"] = current.PackageVersionID
			updates["lifecycle_status"] = model.InstallationLifecycleStatusInstalled
			updates["sync_status"] = "Synced"
		}
		return updateFinalizedInstallation(db, installation, durable, updates)
	}
	lifecycleStatus := model.InstallationLifecycleStatusPending
	if installation.CurrentRevisionID != nil {
		lifecycleStatus = model.InstallationLifecycleStatusInstalled
	}
	syncStatus, healthStatus := "OutOfSync", "Degraded"
	if failure.OutcomeUncertain || failure.Code == "RECOVERY_REQUIRED" {
		syncStatus, healthStatus = "Unknown", "Unknown"
	}
	return updateFinalizedInstallation(db, installation, durable, map[string]any{
		"lifecycle_status": lifecycleStatus, "sync_status": syncStatus, "health_status": healthStatus,
		"updated_by": durable.OperatorID, "updated_at": now,
	})
}

func helmFinalizerDB(tx operation.DBTX) (*gorm.DB, error) {
	if tx == nil || tx.GormDB() == nil {
		return nil, errors.New("Helm finalizer requires the worker terminal transaction")
	}
	db := tx.GormDB()
	if db.Config == nil || db.Dialector == nil || db.Dialector.Name() != "mysql" {
		return nil, errors.New("Helm finalizer requires MySQL 8")
	}
	return db, nil
}

func lockHelmFinalizerRows(db *gorm.DB, durable model.Operation) (model.Installation, model.EngineOwnership, model.Preflight, error) {
	var ownership model.EngineOwnership
	if err := db.Clauses(clause.Locking{Strength: "UPDATE"}).Where("scope_key = ?", durable.ScopeKey).Take(&ownership).Error; err != nil {
		return model.Installation{}, ownership, model.Preflight{}, err
	}
	var installation model.Installation
	if err := db.Clauses(clause.Locking{Strength: "UPDATE"}).Where("uid = ?", durable.TargetUID).Take(&installation).Error; err != nil {
		return installation, ownership, model.Preflight{}, err
	}
	var preflight model.Preflight
	if err := db.Clauses(clause.Locking{Strength: "SHARE"}).Where("consumed_operation_id = ?", durable.ID).Take(&preflight).Error; err != nil {
		return installation, ownership, preflight, err
	}
	return installation, ownership, preflight, nil
}

func lockHelmFailureFinalizerRows(db *gorm.DB, durable model.Operation) (model.Installation, model.EngineOwnership, error) {
	var ownership model.EngineOwnership
	if err := db.Clauses(clause.Locking{Strength: "UPDATE"}).Where("scope_key = ?", durable.ScopeKey).Take(&ownership).Error; err != nil {
		return model.Installation{}, ownership, err
	}
	var installation model.Installation
	if err := db.Clauses(clause.Locking{Strength: "UPDATE"}).Where("uid = ?", durable.TargetUID).Take(&installation).Error; err != nil {
		return installation, ownership, err
	}
	return installation, ownership, nil
}

func validateHelmFinalizerRows(installation model.Installation, ownership model.EngineOwnership, preflight model.Preflight, durable model.Operation, request HelmMutationRequest) error {
	if durable.ClusterID == nil || installation.UID != durable.TargetUID || installation.ClusterID != *durable.ClusterID ||
		installation.OwnershipKey != durable.ScopeKey || installation.Generation != durable.DesiredGeneration ||
		installation.ReleaseName != request.ReleaseName || installation.Namespace != request.Namespace ||
		ownership.ScopeKey != durable.ScopeKey || ownership.Owner != model.EngineOwnerNew || ownership.OwnershipEpoch != durable.OwnershipEpoch ||
		preflight.ConsumedOperationID == nil || *preflight.ConsumedOperationID != durable.ID || preflight.Action != durable.Action ||
		preflight.ClusterID != *durable.ClusterID || preflight.OperatorID != durable.OperatorID || preflight.PackageVersionID == 0 ||
		!helmMutationDisplayDigestMatches(preflight.DisplayManifestDigest, request) {
		return fmt.Errorf("%w: terminal target, ownership, or preflight changed", errPersistentHelmBundleInvalid)
	}
	return nil
}

func helmMutationDisplayDigestMatches(expected string, request HelmMutationRequest) bool {
	bundle, err := CombinedDisplayBundle(request.ApprovedBundle, request.SecretMaterializationSpecs)
	return err == nil && bundle.Digest() == expected
}

func createOrVerifyHelmRevision(db *gorm.DB, durable model.Operation, installation model.Installation, preflight model.Preflight, request HelmMutationRequest, result HelmMutationResult, now time.Time) (model.Revision, bool, error) {
	resourceInventory, err := helmResourceInventory(request.ApprovedBundle)
	if err != nil {
		return model.Revision{}, false, err
	}
	var packageVersion model.PackageVersion
	if err := db.Clauses(clause.Locking{Strength: "SHARE"}).Where("id = ?", preflight.PackageVersionID).Take(&packageVersion).Error; err != nil {
		return model.Revision{}, false, err
	}
	if packageVersion.ArtifactID == nil || packageVersion.ArtifactDigest != preflight.ArtifactDigest {
		return model.Revision{}, false, errors.New("revision package artifact changed")
	}
	var rollbackFromID *uint64
	if request.Command == HelmRollback {
		targetUID, targetErr := targetRevisionUIDFromOperation(durable)
		if targetErr != nil || targetUID == "" {
			return model.Revision{}, false, errors.New("rollback revision target is invalid")
		}
		if installation.CurrentRevisionID == nil {
			return model.Revision{}, false, errors.New("rollback source revision is missing")
		}
		var target model.Revision
		if err := db.Clauses(clause.Locking{Strength: "SHARE"}).Where("installation_id = ? AND uid = ?", installation.ID, targetUID).Take(&target).Error; err != nil {
			return model.Revision{}, false, err
		}
		if target.ID == *installation.CurrentRevisionID {
			return model.Revision{}, false, errors.New("rollback target is already current")
		}
		// The new immutable Revision describes the post-rollback state; its
		// lineage points to the revision we rolled back from, not the selected
		// historical target whose artifact/values it now carries.
		sourceRevisionID := *installation.CurrentRevisionID
		rollbackFromID = &sourceRevisionID
	}
	helmRevision := uint32(result.Revision)
	if uint64(result.Revision) > uint64(^uint32(0)) {
		return model.Revision{}, false, errors.New("Helm revision exceeds persistent range")
	}
	wanted := model.Revision{
		InstallationID: installation.ID, RevisionNumber: installation.NextRevisionNumber,
		HelmRevision: &helmRevision, PackageVersionID: preflight.PackageVersionID, ArtifactID: packageVersion.ArtifactID,
		ArtifactDigest: preflight.ArtifactDigest, EffectiveValuesRedactedJSON: preflight.EffectiveValuesRedactedJSON,
		SecretRefsJSON: preflight.SecretRefVersionsJSON, DisplayManifestDigest: preflight.DisplayManifestDigest,
		ExecutionBundleMAC: preflight.ExecutionBundleMAC, MACKeyVersion: preflight.MACKeyVersion,
		ResourceInventoryJSON: resourceInventory, SourceOperationID: durable.ID,
		RollbackFromRevisionID: rollbackFromID, CreatedAt: now,
	}
	var existing model.Revision
	err = db.Clauses(clause.Locking{Strength: "UPDATE"}).Where("source_operation_id = ?", durable.ID).Take(&existing).Error
	if err == nil {
		if !samePersistentRevision(existing, wanted) {
			return model.Revision{}, false, errors.New("REVISION_SOURCE_OPERATION_CONFLICT")
		}
		return existing, false, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return model.Revision{}, false, err
	}
	uid, err := capability.NewUID()
	if err != nil {
		return model.Revision{}, false, err
	}
	wanted.CapabilityV2Identity.UID = uid
	// The worker already owns the terminal transaction. Suppress GORM's
	// per-create transaction so Revision, target state, Operation, Event and
	// audit outbox are committed by that one outer transaction only.
	if err := db.Session(&gorm.Session{SkipDefaultTransaction: true}).Create(&wanted).Error; err != nil {
		return model.Revision{}, false, err
	}
	artifactUpdate := db.Session(&gorm.Session{SkipDefaultTransaction: true}).Model(&model.Artifact{}).
		Where("id = ? AND digest = ?", *packageVersion.ArtifactID, preflight.ArtifactDigest).
		UpdateColumn("ref_count", gorm.Expr("ref_count + 1"))
	if artifactUpdate.Error != nil {
		return model.Revision{}, false, artifactUpdate.Error
	}
	if artifactUpdate.RowsAffected != 1 {
		return model.Revision{}, false, errors.New("revision artifact disappeared during finalization")
	}
	return wanted, true, nil
}

func samePersistentRevision(existing, wanted model.Revision) bool {
	return existing.InstallationID == wanted.InstallationID && existing.RevisionNumber == wanted.RevisionNumber &&
		existing.PackageVersionID == wanted.PackageVersionID &&
		equalOptionalUint64(existing.ArtifactID, wanted.ArtifactID) &&
		existing.HelmRevision != nil && wanted.HelmRevision != nil && *existing.HelmRevision == *wanted.HelmRevision &&
		existing.ArtifactDigest == wanted.ArtifactDigest &&
		canonicalJSONEqual(existing.EffectiveValuesRedactedJSON, wanted.EffectiveValuesRedactedJSON) &&
		canonicalJSONEqual(existing.SecretRefsJSON, wanted.SecretRefsJSON) && existing.DisplayManifestDigest == wanted.DisplayManifestDigest &&
		existing.ExecutionBundleMAC == wanted.ExecutionBundleMAC && existing.MACKeyVersion == wanted.MACKeyVersion &&
		canonicalJSONEqual(existing.ResourceInventoryJSON, wanted.ResourceInventoryJSON) && existing.SourceOperationID == wanted.SourceOperationID &&
		equalOptionalUint64(existing.RollbackFromRevisionID, wanted.RollbackFromRevisionID)
}

func equalOptionalUint64(left, right *uint64) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}

type persistentResourceIdentity struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Namespace  string `json:"namespace,omitempty"`
	Name       string `json:"name"`
	Phase      string `json:"phase"`
}

func helmResourceInventory(bundle RenderedBundle) (string, error) {
	items := make([]persistentResourceIdentity, 0, len(bundle.CRDs)+len(bundle.Regular))
	for _, phase := range []struct {
		name    string
		objects []RenderedObject
	}{{"crd", bundle.CRDs}, {"regular", bundle.Regular}} {
		for _, object := range phase.objects {
			if object.APIVersion == "" || object.Kind == "" || object.Name == "" {
				return "", errors.New("resource inventory contains an incomplete identity")
			}
			items = append(items, persistentResourceIdentity{
				APIVersion: object.APIVersion, Kind: object.Kind, Namespace: object.Namespace, Name: object.Name, Phase: phase.name,
			})
		}
	}
	sort.Slice(items, func(i, j int) bool {
		left := strings.Join([]string{items[i].Phase, items[i].APIVersion, items[i].Kind, items[i].Namespace, items[i].Name}, "\x00")
		right := strings.Join([]string{items[j].Phase, items[j].APIVersion, items[j].Kind, items[j].Namespace, items[j].Name}, "\x00")
		return left < right
	})
	encoded, err := json.Marshal(items)
	return string(encoded), err
}

func helmFinalizerDatabaseTime(db *gorm.DB) (time.Time, error) {
	var now time.Time
	if err := db.Raw("SELECT NOW(3)").Scan(&now).Error; err != nil {
		return time.Time{}, err
	}
	if now.IsZero() {
		return time.Time{}, errors.New("Helm finalizer received an empty database timestamp")
	}
	return now.UTC(), nil
}

func updateFinalizedInstallation(db *gorm.DB, installation model.Installation, durable model.Operation, updates map[string]any) error {
	result := db.Session(&gorm.Session{SkipDefaultTransaction: true}).Model(&model.Installation{}).
		Where("id = ? AND generation = ? AND ownership_key = ?", installation.ID, durable.DesiredGeneration, durable.ScopeKey).
		Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return operation.ErrLeaseLost
	}
	return nil
}

// BytesArtifactReader is a bounded adapter useful for an already-authenticated
// object-store client. It centralizes the io.LimitReader rule without deciding
// whether the backend is S3, MinIO or the isolated kind filesystem overlay.
type ImmutableArtifactOpener interface {
	OpenImmutableArtifact(context.Context, string) (io.ReadCloser, error)
}

type BoundedImmutableArtifactReader struct{ Opener ImmutableArtifactOpener }

func (reader BoundedImmutableArtifactReader) ReadImmutableArtifact(ctx context.Context, storageRef string, maximumBytes uint64) ([]byte, error) {
	if reader.Opener == nil || strings.TrimSpace(storageRef) == "" || maximumBytes == 0 || maximumBytes > DefaultMaximumHelmArtifactBytes {
		return nil, errors.New("immutable artifact reader request is invalid")
	}
	stream, err := reader.Opener.OpenImmutableArtifact(ctx, storageRef)
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	limited := io.LimitReader(stream, int64(maximumBytes)+1)
	content, err := io.ReadAll(limited)
	if err != nil {
		return nil, err
	}
	if uint64(len(content)) > maximumBytes {
		return nil, errors.New("immutable artifact exceeds the configured limit")
	}
	return content, nil
}

func canonicalJSONEqual(left, right string) bool {
	var leftValue, rightValue any
	if decodeStrictJSON(left, 4<<20, &leftValue) != nil || decodeStrictJSON(right, 4<<20, &rightValue) != nil {
		return false
	}
	leftBytes, _ := json.Marshal(leftValue)
	rightBytes, _ := json.Marshal(rightValue)
	return bytes.Equal(leftBytes, rightBytes)
}
