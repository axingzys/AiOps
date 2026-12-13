package service

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

func (s *CapabilityV2ReadService) ListInstallationRevisions(
	ctx context.Context,
	clusterID uint64,
	installationUID string,
	query capability.ListQuery,
) (capability.PagedRevisionPayload, error) {
	installation, err := s.store.GetInstallation(ctx, clusterID, installationUID)
	if err != nil {
		return capability.PagedRevisionPayload{}, err
	}
	rows, total, err := s.store.ListInstallationRevisionsPage(ctx, installation.ID, query)
	if err != nil {
		return capability.PagedRevisionPayload{}, err
	}
	items, err := s.projectRevisions(ctx, installation, rows)
	if err != nil {
		return capability.PagedRevisionPayload{}, err
	}
	return capability.PagedRevisionPayload{
		SchemaVersion: capability.SchemaVersion,
		Items:         items,
		Page:          query.Page,
		PageSize:      query.PageSize,
		Total:         total,
	}, nil
}

func (s *CapabilityV2ReadService) GetInstallationRevision(
	ctx context.Context,
	clusterID uint64,
	installationUID string,
	revisionUID string,
) (capability.RevisionDetailPayload, error) {
	installation, err := s.store.GetInstallation(ctx, clusterID, installationUID)
	if err != nil {
		return capability.RevisionDetailPayload{}, err
	}
	revision, err := s.store.GetInstallationRevision(ctx, installation.ID, revisionUID)
	if err != nil {
		return capability.RevisionDetailPayload{}, err
	}
	summaries, err := s.projectRevisions(ctx, installation, []model.Revision{revision})
	if err != nil {
		return capability.RevisionDetailPayload{}, err
	}
	values, err := projectEffectiveValues(&revision)
	if err != nil {
		return capability.RevisionDetailPayload{}, err
	}
	secretRefs, err := projectRevisionSecretRefs(revision.SecretRefsJSON)
	if err != nil {
		return capability.RevisionDetailPayload{}, err
	}
	resources, err := projectResourceInventory(&revision)
	if err != nil {
		return capability.RevisionDetailPayload{}, err
	}
	artifactDigest := normalizedDigest(revision.ArtifactDigest)
	if !validSHA256Digest(revision.ArtifactDigest) {
		return capability.RevisionDetailPayload{}, projectionError("revision %s has an invalid artifact digest", revision.UID)
	}
	if artifactDigest != summaries[0].PackageVersion.ArtifactDigest {
		return capability.RevisionDetailPayload{}, projectionError("revision %s artifact digest does not match its package version", revision.UID)
	}
	return capability.RevisionDetailPayload{
		SchemaVersion: capability.SchemaVersion,
		Revision: capability.RevisionDetail{
			RevisionSummary:         summaries[0],
			ArtifactDigest:          artifactDigest,
			EffectiveValuesRedacted: values,
			SecretRefs:              secretRefs,
			Resources:               resources,
		},
	}, nil
}

func (s *CapabilityV2ReadService) GetInstallationRecoveryHold(
	ctx context.Context,
	clusterID uint64,
	installationUID string,
) (capability.RecoveryHoldPayload, error) {
	installation, err := s.store.GetInstallation(ctx, clusterID, installationUID)
	if err != nil {
		return capability.RecoveryHoldPayload{}, err
	}
	payload := capability.RecoveryHoldPayload{
		SchemaVersion:  capability.SchemaVersion,
		InstallationID: installation.UID,
	}
	if strings.TrimSpace(installation.OwnershipKey) == "" {
		return payload, nil
	}
	hold, err := s.store.GetRecoveryHold(ctx, installation.OwnershipKey)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return payload, nil
	}
	if err != nil {
		return capability.RecoveryHoldPayload{}, err
	}
	source, err := s.store.GetInstallationSourceOperation(ctx, clusterID, installation.UID, hold.SourceOperationID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return capability.RecoveryHoldPayload{}, projectionError(
			"recovery hold %s references an operation outside installation scope",
			installation.OwnershipKey,
		)
	}
	if err != nil {
		return capability.RecoveryHoldPayload{}, err
	}
	evidence, err := safeRedactedJSON(hold.EvidenceJSONRedacted, map[string]any{})
	if err != nil {
		return capability.RecoveryHoldPayload{}, err
	}
	payload.RecoveryHold = &capability.RecoveryHoldDetail{
		RecoveryHoldSummary: capability.RecoveryHoldSummary{
			Generation:        hold.Generation,
			ReasonCode:        sanitizeStableCode(hold.ReasonCode, "RECOVERY_REQUIRED"),
			SourceOperationID: source.UID,
			HeldAt:            capability.RFC3339(hold.HeldAt),
		},
		EvidenceRedacted: evidence,
	}
	return payload, nil
}

func (s *CapabilityV2ReadService) GetInstallationDiff(
	ctx context.Context,
	clusterID uint64,
	installationUID string,
) (capability.InstallationDiffPayload, error) {
	installation, err := s.store.GetInstallation(ctx, clusterID, installationUID)
	if err != nil {
		return capability.InstallationDiffPayload{}, err
	}
	payload := capability.InstallationDiffPayload{
		SchemaVersion:     capability.SchemaVersion,
		InstallationID:    installation.UID,
		State:             capability.DriftUnknown,
		ReasonCode:        "PERSISTED_OBSERVATION_UNAVAILABLE",
		LiveReadPerformed: false,
		DetailAvailable:   false,
		DesiredResources:  []capability.ResourceSummary{},
	}
	if installation.CurrentRevisionID == nil {
		payload.ReasonCode = "CURRENT_REVISION_UNAVAILABLE"
		return payload, nil
	}
	revision, err := s.store.GetInstallationRevisionByID(ctx, installation.ID, *installation.CurrentRevisionID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return capability.InstallationDiffPayload{}, projectionError(
			"installation %s references a revision outside installation scope",
			installation.UID,
		)
	}
	if err != nil {
		return capability.InstallationDiffPayload{}, err
	}
	payload.RevisionID = stringPointer(revision.UID)
	payload.DesiredResources, err = projectResourceInventory(&revision)
	if err != nil {
		return capability.InstallationDiffPayload{}, err
	}

	if installation.LastReconciledAt == nil || installation.LastReconciledAt.IsZero() {
		return payload, nil
	}
	observedAt := capability.RFC3339(*installation.LastReconciledAt)
	payload.ObservedAt = &observedAt
	now := s.now()
	if installation.LastReconciledAt.After(now) {
		payload.State = capability.DriftUnknown
		payload.ReasonCode = "PERSISTED_OBSERVATION_INVALID"
		return payload, nil
	}
	if now.Sub(*installation.LastReconciledAt) > 10*time.Minute {
		payload.State = capability.DriftUnknown
		payload.ReasonCode = "PERSISTED_OBSERVATION_STALE"
		return payload, nil
	}
	if installation.LifecycleStatus != model.InstallationLifecycleStatusInstalled {
		payload.State = capability.DriftUnknown
		payload.ReasonCode = "INSTALLATION_NOT_ACTIVE"
		return payload, nil
	}
	switch normalizeSync(installation.SyncStatus) {
	case capability.SyncSynced:
		payload.State = capability.DriftClean
		payload.ReasonCode = "PERSISTED_OBSERVATION_CLEAN"
	case capability.SyncOutOfSync:
		payload.State = capability.DriftModified
		payload.ReasonCode = "PERSISTED_OBSERVATION_OUT_OF_SYNC"
	default:
		payload.State = capability.DriftUnknown
		payload.ReasonCode = "PERSISTED_OBSERVATION_UNKNOWN"
	}
	return payload, nil
}

func projectRevisionSecretRefs(raw string) ([]capability.RevisionSecretRefMetadata, error) {
	result := []capability.RevisionSecretRefMetadata{}
	if strings.TrimSpace(raw) == "" {
		return result, nil
	}
	var value any
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		return nil, projectionError("revision secret references are not valid JSON")
	}
	refs, err := collectCanonicalRevisionSecretRefs(value)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]struct{}, len(refs))
	for _, ref := range refs {
		metadata := capability.RevisionSecretRefMetadata{Provider: string(ref.Provider)}
		switch ref.Provider {
		case capability.SecretProviderOpsHub:
			metadata.Version, metadata.Scope = ref.Version, "tenant"
		case capability.SecretProviderKubernetes:
			metadata.Version, metadata.Scope = ref.ResourceVersion, "clusterNamespace"
		default:
			return nil, projectionError("revision secret reference provider is unknown")
		}
		if metadata.Version == "" || len(metadata.Version) > 512 || strings.ContainsAny(metadata.Version, "\x00\r\n") {
			return nil, projectionError("revision secret reference version is invalid")
		}
		key := metadata.Provider + "\x00" + metadata.Scope + "\x00" + metadata.Version
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		result = append(result, metadata)
	}
	sort.Slice(result, func(i, j int) bool {
		left := result[i].Provider + "\x00" + result[i].Scope + "\x00" + result[i].Version
		right := result[j].Provider + "\x00" + result[j].Scope + "\x00" + result[j].Version
		return left < right
	})
	return result, nil
}

func collectCanonicalRevisionSecretRefs(value any) ([]capability.CanonicalSecretRef, error) {
	switch typed := value.(type) {
	case []any:
		result := make([]capability.CanonicalSecretRef, 0, len(typed))
		for _, item := range typed {
			refs, err := collectCanonicalRevisionSecretRefs(item)
			if err != nil {
				return nil, err
			}
			if len(refs) == 0 {
				return nil, projectionError("revision secret reference metadata has an empty item")
			}
			result = append(result, refs...)
		}
		return result, nil
	case map[string]any:
		if provider, ok := typed["provider"].(string); ok {
			ref, err := canonicalRevisionSecretRefFromRecord(provider, typed)
			if err != nil {
				return nil, err
			}
			return []capability.CanonicalSecretRef{ref}, nil
		}
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		result := make([]capability.CanonicalSecretRef, 0, len(keys))
		for _, key := range keys {
			refs, err := collectCanonicalRevisionSecretRefs(typed[key])
			if err != nil {
				return nil, err
			}
			if len(refs) == 0 {
				return nil, projectionError("revision secret reference metadata has an empty item")
			}
			result = append(result, refs...)
		}
		return result, nil
	case string:
		ref, err := capability.ParseSecretRef(typed)
		if err != nil {
			return nil, projectionError("revision secret reference is not canonical")
		}
		return []capability.CanonicalSecretRef{ref}, nil
	case nil:
		return nil, projectionError("revision secret reference metadata is null")
	default:
		return nil, projectionError("revision secret reference metadata has an invalid shape")
	}
}

func canonicalRevisionSecretRefFromRecord(provider string, record map[string]any) (capability.CanonicalSecretRef, error) {
	get := func(key string) string {
		value, _ := record[key].(string)
		return strings.TrimSpace(value)
	}
	var ref capability.CanonicalSecretRef
	switch capability.SecretRefProvider(strings.TrimSpace(provider)) {
	case capability.SecretProviderOpsHub:
		ref = capability.CanonicalSecretRef{
			Provider:  capability.SecretProviderOpsHub,
			TenantUID: get("tenantUid"),
			SecretUID: get("secretUid"),
			Version:   get("version"),
		}
	case capability.SecretProviderKubernetes:
		ref = capability.CanonicalSecretRef{
			Provider:        capability.SecretProviderKubernetes,
			ClusterUID:      get("clusterUid"),
			Namespace:       get("namespace"),
			Name:            get("name"),
			ResourceVersion: get("resourceVersion"),
		}
	default:
		return capability.CanonicalSecretRef{}, projectionError("revision secret reference provider is unknown")
	}
	canonical := ref.String()
	parsed, err := capability.ParseSecretRef(canonical)
	if err != nil {
		return capability.CanonicalSecretRef{}, projectionError("revision secret reference metadata is incomplete")
	}
	return parsed, nil
}

func sanitizeStableCode(value, fallback string) string {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 96 {
		return fallback
	}
	for _, character := range value {
		if (character >= 'A' && character <= 'Z') || (character >= '0' && character <= '9') || character == '_' {
			continue
		}
		return fallback
	}
	return value
}

func validSHA256Digest(value string) bool {
	value = strings.TrimSpace(strings.ToLower(value))
	value = strings.TrimPrefix(value, "sha256:")
	if len(value) != 64 {
		return false
	}
	for _, character := range value {
		if (character >= '0' && character <= '9') || (character >= 'a' && character <= 'f') {
			continue
		}
		return false
	}
	return true
}
