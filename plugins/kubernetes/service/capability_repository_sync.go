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
	"math"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	RepositorySyncSnapshotStaging = "Staging"
	RepositorySyncSnapshotActive  = "Active"
	RepositorySyncSnapshotFailed  = "Failed"

	RepositorySyncItemPending  = "Pending"
	RepositorySyncItemVerified = "Verified"
	RepositorySyncItemRejected = "Rejected"
)

var (
	ErrRepositorySyncStoreUnavailable    = errors.New("repository sync store unavailable")
	ErrRepositoryVerifierUnavailable     = errors.New("repository supply-chain verifier unavailable")
	ErrRepositorySyncInvalidRequest      = errors.New("invalid repository sync request")
	ErrRepositorySyncGenerationConflict  = errors.New("repository sync generation conflict")
	ErrRepositorySyncIdempotencyConflict = errors.New("repository sync idempotency conflict")
	ErrRepositorySyncIncomplete          = errors.New("repository sync staging is incomplete")
	ErrRepositorySupplyChainRejected     = errors.New("repository supply-chain verification rejected")
	ErrRepositoryDigestConflict          = errors.New("repository package version digest conflict")
)

type CapabilityRepositorySyncError struct {
	Code    string
	ItemKey string
	Cause   error
}

func (e *CapabilityRepositorySyncError) Error() string {
	if e == nil {
		return "repository sync failed"
	}
	if e.ItemKey != "" {
		return fmt.Sprintf("%s: item %s", e.Code, e.ItemKey)
	}
	return e.Code
}

func (e *CapabilityRepositorySyncError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

type RepositorySyncPackageCandidate struct {
	PackageKey      string                       `json:"packageKey"`
	SourceName      string                       `json:"sourceName"`
	DisplayName     string                       `json:"displayName"`
	Description     string                       `json:"description"`
	Category        string                       `json:"category"`
	PackageKind     model.CapabilityCatalogKind  `json:"packageKind"`
	DeliveryType    string                       `json:"deliveryType"`
	IconKey         *string                      `json:"iconKey,omitempty"`
	Homepage        *string                      `json:"homepage,omitempty"`
	SourceURL       *string                      `json:"sourceUrl,omitempty"`
	License         *string                      `json:"license,omitempty"`
	MaintainersJSON json.RawMessage              `json:"maintainers"`
	LifecycleStatus model.PackageLifecycleStatus `json:"lifecycleStatus"`
	RiskLevel       string                       `json:"riskLevel"`
}

type RepositorySyncVersionCandidate struct {
	Version               string                       `json:"version"`
	AppVersion            *string                      `json:"appVersion,omitempty"`
	ArtifactRef           string                       `json:"artifactRef"`
	ArtifactDigest        string                       `json:"artifactDigest"`
	KubeVersionConstraint *string                      `json:"kubeVersionConstraint,omitempty"`
	ChartMetadataJSON     json.RawMessage              `json:"chartMetadata"`
	ValuesSchemaJSON      json.RawMessage              `json:"valuesSchema"`
	ValuesSchemaDigest    string                       `json:"valuesSchemaDigest"`
	UISchemaJSON          json.RawMessage              `json:"uiSchema"`
	UISchemaDigest        string                       `json:"uiSchemaDigest"`
	DependenciesJSON      json.RawMessage              `json:"dependencies"`
	ImagesJSON            json.RawMessage              `json:"images"`
	CRDsJSON              json.RawMessage              `json:"crds"`
	Changelog             *string                      `json:"changelog,omitempty"`
	PublishedAt           *time.Time                   `json:"publishedAt,omitempty"`
	Status                model.PackageLifecycleStatus `json:"status"`
}

type RepositorySyncCandidate struct {
	ItemKey string                         `json:"itemKey"`
	Package RepositorySyncPackageCandidate `json:"package"`
	Version RepositorySyncVersionCandidate `json:"version"`
}

type RepositorySyncRequest struct {
	RepositoryUID      string
	SourceOperationUID string
	ExpectedGeneration uint64
	IndexDigest        string
	Candidates         []RepositorySyncCandidate
}

type RepositorySupplyChainInput struct {
	RepositoryUID   string
	RepositoryKey   string
	RepositoryType  model.RepositoryType
	RepositoryURL   string
	TrustPolicyJSON json.RawMessage
	Candidate       RepositorySyncCandidate
}

// RepositorySupplyChainVerification is returned only after the verifier has
// checked the fetched bytes, provenance/signature, archive limits and security
// policy. The service still validates every result and the observed digest.
type RepositorySupplyChainVerification struct {
	Verified             bool            `json:"verified"`
	ObservedDigest       string          `json:"observedDigest"`
	ArtifactMediaType    string          `json:"artifactMediaType"`
	ArtifactSize         uint64          `json:"artifactSize"`
	ArtifactStorageRef   string          `json:"artifactStorageRef"`
	VerifiedAt           time.Time       `json:"verifiedAt"`
	SignatureStatus      string          `json:"signatureStatus"`
	SecuritySummaryJSON  json.RawMessage `json:"securitySummary"`
	EvidenceRedactedJSON json.RawMessage `json:"evidenceRedacted"`
}

type RepositorySupplyChainVerifier interface {
	Verify(context.Context, RepositorySupplyChainInput) (RepositorySupplyChainVerification, error)
}

type RepositorySyncMaterializationUIDs struct {
	PackageUID     string `json:"packageUid"`
	VersionUID     string `json:"versionUid"`
	ArtifactUID    string `json:"artifactUid"`
	ObservationUID string `json:"observationUid"`
}

// VerifiedRepositorySyncCandidate is persisted in a staging item only after
// verification succeeds. It contains no credential or secret material.
type VerifiedRepositorySyncCandidate struct {
	Candidate       RepositorySyncCandidate           `json:"candidate"`
	Verification    RepositorySupplyChainVerification `json:"verification"`
	Materialization RepositorySyncMaterializationUIDs `json:"materialization"`
}

type RepositorySyncStagedItem struct {
	UID               string
	ItemKey           string
	PackageSourceName string
	Version           string
	ArtifactRef       string
	ArtifactDigest    string
	CandidateJSON     string
}

type RepositorySyncStageInput struct {
	RepositoryUID      string
	SourceOperationUID string
	ExpectedGeneration uint64
	IndexDigest        string
	SnapshotUID        string
	Items              []RepositorySyncStagedItem
	CreatedAt          time.Time
}

type RepositorySyncStageState struct {
	Repository model.Repository
	Snapshot   model.RepositorySyncSnapshot
	Items      []model.RepositorySyncItem
	Created    bool
}

type RepositorySyncActivationInput struct {
	SnapshotID         uint64
	ExpectedGeneration uint64
	ActivatedAt        time.Time
}

type RepositorySyncActivationState struct {
	Snapshot model.RepositorySyncSnapshot
	Active   bool
}

type RepositorySyncFailure struct {
	Code    string
	Message string
}

type CapabilityRepositorySyncStore interface {
	Stage(context.Context, RepositorySyncStageInput) (RepositorySyncStageState, error)
	MarkItemVerified(context.Context, uint64, uint64, string) error
	MarkItemRejected(context.Context, uint64, uint64, RepositorySyncFailure) error
	FailSnapshot(context.Context, uint64, uint64, RepositorySyncFailure, time.Time) error
	Activate(context.Context, RepositorySyncActivationInput) (RepositorySyncActivationState, error)
}

type CapabilityRepositorySyncService struct {
	store    CapabilityRepositorySyncStore
	verifier RepositorySupplyChainVerifier
	now      func() time.Time
	newUID   func() (string, error)
}

func NewCapabilityRepositorySyncService(
	store CapabilityRepositorySyncStore,
	verifier RepositorySupplyChainVerifier,
) *CapabilityRepositorySyncService {
	return &CapabilityRepositorySyncService{
		store: store, verifier: verifier,
		now:    func() time.Time { return time.Now().UTC() },
		newUID: capability.NewUID,
	}
}

type RepositorySyncResult struct {
	RepositoryUID string
	SnapshotUID   string
	Generation    uint64
	Status        string
	Active        bool
	Idempotent    bool
}

// Sync stages a complete immutable candidate set, verifies every item, then
// asks the store to materialize the set and move the active pointer atomically.
func (s *CapabilityRepositorySyncService) Sync(
	ctx context.Context,
	request RepositorySyncRequest,
) (RepositorySyncResult, error) {
	if s == nil || s.store == nil {
		return RepositorySyncResult{}, repositorySyncError("REPOSITORY_SYNC_STORE_UNAVAILABLE", "", ErrRepositorySyncStoreUnavailable)
	}
	if s.verifier == nil {
		return RepositorySyncResult{}, repositorySyncError("SUPPLY_CHAIN_VERIFIER_UNAVAILABLE", "", ErrRepositoryVerifierUnavailable)
	}
	normalized, err := normalizeRepositorySyncRequest(request)
	if err != nil {
		return RepositorySyncResult{}, err
	}
	stageInput, err := s.newStageInput(normalized)
	if err != nil {
		return RepositorySyncResult{}, err
	}
	stage, err := s.store.Stage(ctx, stageInput)
	if err != nil {
		return RepositorySyncResult{}, err
	}
	if err := validateStageIdentity(stage, normalized); err != nil {
		return RepositorySyncResult{}, err
	}
	result := resultFromStage(stage, !stage.Created)
	switch stage.Snapshot.Status {
	case RepositorySyncSnapshotActive:
		result.Active = true
		return result, nil
	case RepositorySyncSnapshotFailed:
		return result, repositorySyncError(
			firstNonEmptySync(stage.Snapshot.FailureCode, "REPOSITORY_SYNC_PREVIOUSLY_FAILED"),
			"", ErrRepositorySupplyChainRejected,
		)
	case RepositorySyncSnapshotStaging:
	default:
		return result, repositorySyncError("REPOSITORY_SYNC_INVALID_SNAPSHOT_STATE", "", ErrRepositorySyncIncomplete)
	}

	candidates := make(map[string]RepositorySyncCandidate, len(normalized.Candidates))
	for _, candidate := range normalized.Candidates {
		candidates[candidate.ItemKey] = candidate
	}
	if len(stage.Items) != len(candidates) {
		return s.fail(ctx, stage, result, RepositorySyncFailure{
			Code: "REPOSITORY_SYNC_INCOMPLETE", Message: "仓库同步暂存项不完整",
		}, ErrRepositorySyncIncomplete)
	}
	for _, item := range stage.Items {
		candidate, found := candidates[item.ItemKey]
		if !found {
			return s.fail(ctx, stage, result, RepositorySyncFailure{
				Code: "REPOSITORY_SYNC_IDEMPOTENCY_CONFLICT", Message: "同一操作的暂存内容不一致",
			}, ErrRepositorySyncIdempotencyConflict)
		}
		switch item.ValidationStatus {
		case RepositorySyncItemVerified:
			if err := validatePersistedVerifiedCandidate(item.CandidateJSON, candidate); err != nil {
				return s.fail(ctx, stage, result, RepositorySyncFailure{
					Code: "REPOSITORY_SYNC_STAGING_INVALID", Message: "已验证的暂存项不可安全读取",
				}, err)
			}
			continue
		case RepositorySyncItemRejected:
			return s.fail(ctx, stage, result, RepositorySyncFailure{
				Code:    firstNonEmptySync(item.ReasonCode, "SUPPLY_CHAIN_REJECTED"),
				Message: "供应链验证未通过",
			}, ErrRepositorySupplyChainRejected)
		case RepositorySyncItemPending:
		default:
			return s.fail(ctx, stage, result, RepositorySyncFailure{
				Code: "REPOSITORY_SYNC_STAGING_INVALID", Message: "暂存项验证状态未知",
			}, ErrRepositorySyncIncomplete)
		}
		if err := s.verifyAndPersist(ctx, stage, item, candidate); err != nil {
			return result, err
		}
	}

	activated, err := s.store.Activate(ctx, RepositorySyncActivationInput{
		SnapshotID: stage.Snapshot.ID, ExpectedGeneration: normalized.ExpectedGeneration,
		ActivatedAt: s.now().UTC(),
	})
	if err != nil {
		failure := failureForRepositorySyncError(err)
		if failErr := s.store.FailSnapshot(ctx, stage.Snapshot.ID, normalized.ExpectedGeneration, failure, s.now().UTC()); failErr != nil {
			return result, repositorySyncError("REPOSITORY_SYNC_FAILURE_RECORD_FAILED", "", errors.Join(err, failErr))
		}
		return result, err
	}
	result.SnapshotUID = activated.Snapshot.UID
	result.Generation = activated.Snapshot.Generation
	result.Status = activated.Snapshot.Status
	result.Active = activated.Active
	return result, nil
}

func (s *CapabilityRepositorySyncService) newStageInput(request RepositorySyncRequest) (RepositorySyncStageInput, error) {
	snapshotUID, err := s.newUID()
	if err != nil {
		return RepositorySyncStageInput{}, repositorySyncError("REPOSITORY_SYNC_UID_GENERATION_FAILED", "", err)
	}
	items := make([]RepositorySyncStagedItem, 0, len(request.Candidates))
	for _, candidate := range request.Candidates {
		uid, uidErr := s.newUID()
		if uidErr != nil {
			return RepositorySyncStageInput{}, repositorySyncError("REPOSITORY_SYNC_UID_GENERATION_FAILED", candidate.ItemKey, uidErr)
		}
		encoded, encodeErr := json.Marshal(candidate)
		if encodeErr != nil {
			return RepositorySyncStageInput{}, repositorySyncError("REPOSITORY_SYNC_CANDIDATE_INVALID", candidate.ItemKey, ErrRepositorySyncInvalidRequest)
		}
		items = append(items, RepositorySyncStagedItem{
			UID: uid, ItemKey: candidate.ItemKey,
			PackageSourceName: candidate.Package.SourceName, Version: candidate.Version.Version,
			ArtifactRef: candidate.Version.ArtifactRef, ArtifactDigest: candidate.Version.ArtifactDigest,
			CandidateJSON: string(encoded),
		})
	}
	return RepositorySyncStageInput{
		RepositoryUID: request.RepositoryUID, SourceOperationUID: request.SourceOperationUID,
		ExpectedGeneration: request.ExpectedGeneration, IndexDigest: request.IndexDigest,
		SnapshotUID: snapshotUID, Items: items, CreatedAt: s.now().UTC(),
	}, nil
}

func (s *CapabilityRepositorySyncService) verifyAndPersist(
	ctx context.Context,
	stage RepositorySyncStageState,
	item model.RepositorySyncItem,
	candidate RepositorySyncCandidate,
) error {
	trustPolicy, err := normalizeJSONObject(json.RawMessage(stage.Repository.TrustPolicyJSON))
	if err != nil {
		return s.reject(ctx, stage, item, "REPOSITORY_TRUST_POLICY_INVALID", ErrRepositorySupplyChainRejected)
	}
	verification, verifyErr := s.verifier.Verify(ctx, RepositorySupplyChainInput{
		RepositoryUID: stage.Repository.UID, RepositoryKey: stage.Repository.RepositoryKey,
		RepositoryType: stage.Repository.RepositoryType, RepositoryURL: stage.Repository.URL,
		TrustPolicyJSON: trustPolicy, Candidate: candidate,
	})
	if verifyErr != nil {
		return s.reject(ctx, stage, item, "SUPPLY_CHAIN_VERIFICATION_FAILED", ErrRepositorySupplyChainRejected)
	}
	verification, err = normalizeSupplyChainVerification(candidate, verification)
	if err != nil {
		code := "SUPPLY_CHAIN_VERIFICATION_REJECTED"
		if errors.Is(err, ErrRepositoryDigestConflict) {
			code = "ARTIFACT_DIGEST_MISMATCH"
		}
		return s.reject(ctx, stage, item, code, err)
	}
	uids, err := s.newMaterializationUIDs()
	if err != nil {
		return s.reject(ctx, stage, item, "REPOSITORY_SYNC_UID_GENERATION_FAILED", err)
	}
	verified := VerifiedRepositorySyncCandidate{Candidate: candidate, Verification: verification, Materialization: uids}
	encoded, err := json.Marshal(verified)
	if err != nil {
		return s.reject(ctx, stage, item, "REPOSITORY_SYNC_CANDIDATE_INVALID", ErrRepositorySyncInvalidRequest)
	}
	if err := s.store.MarkItemVerified(ctx, stage.Snapshot.ID, item.ID, string(encoded)); err != nil {
		return repositorySyncError("REPOSITORY_SYNC_STAGE_UPDATE_FAILED", item.ItemKey, err)
	}
	return nil
}

func (s *CapabilityRepositorySyncService) newMaterializationUIDs() (RepositorySyncMaterializationUIDs, error) {
	values := make([]string, 4)
	for index := range values {
		uid, err := s.newUID()
		if err != nil {
			return RepositorySyncMaterializationUIDs{}, err
		}
		values[index] = uid
	}
	return RepositorySyncMaterializationUIDs{
		PackageUID: values[0], VersionUID: values[1], ArtifactUID: values[2], ObservationUID: values[3],
	}, nil
}

func (s *CapabilityRepositorySyncService) reject(
	ctx context.Context,
	stage RepositorySyncStageState,
	item model.RepositorySyncItem,
	code string,
	cause error,
) error {
	failure := RepositorySyncFailure{Code: code, Message: "供应链验证未通过"}
	if err := s.store.MarkItemRejected(ctx, stage.Snapshot.ID, item.ID, failure); err != nil {
		return repositorySyncError("REPOSITORY_SYNC_FAILURE_RECORD_FAILED", item.ItemKey, errors.Join(cause, err))
	}
	if err := s.store.FailSnapshot(ctx, stage.Snapshot.ID, stage.Repository.SyncGeneration, failure, s.now().UTC()); err != nil {
		return repositorySyncError("REPOSITORY_SYNC_FAILURE_RECORD_FAILED", item.ItemKey, errors.Join(cause, err))
	}
	return repositorySyncError(code, item.ItemKey, cause)
}

func (s *CapabilityRepositorySyncService) fail(
	ctx context.Context,
	stage RepositorySyncStageState,
	result RepositorySyncResult,
	failure RepositorySyncFailure,
	cause error,
) (RepositorySyncResult, error) {
	if err := s.store.FailSnapshot(ctx, stage.Snapshot.ID, stage.Repository.SyncGeneration, failure, s.now().UTC()); err != nil {
		return result, repositorySyncError("REPOSITORY_SYNC_FAILURE_RECORD_FAILED", "", errors.Join(cause, err))
	}
	return result, repositorySyncError(failure.Code, "", cause)
}

func normalizeRepositorySyncRequest(request RepositorySyncRequest) (RepositorySyncRequest, error) {
	request.RepositoryUID = strings.ToUpper(strings.TrimSpace(request.RepositoryUID))
	request.SourceOperationUID = strings.ToUpper(strings.TrimSpace(request.SourceOperationUID))
	if !repositorySyncUIDPattern.MatchString(request.RepositoryUID) || !repositorySyncUIDPattern.MatchString(request.SourceOperationUID) {
		return RepositorySyncRequest{}, repositorySyncError("REPOSITORY_SYNC_IDENTITY_INVALID", "", ErrRepositorySyncInvalidRequest)
	}
	digest, err := normalizeRepositorySyncDigest(request.IndexDigest)
	if err != nil {
		return RepositorySyncRequest{}, repositorySyncError("REPOSITORY_INDEX_DIGEST_INVALID", "", err)
	}
	request.IndexDigest = digest
	if len(request.Candidates) == 0 {
		return RepositorySyncRequest{}, repositorySyncError("REPOSITORY_SYNC_EMPTY", "", ErrRepositorySyncInvalidRequest)
	}
	seen := make(map[string]struct{}, len(request.Candidates))
	for index := range request.Candidates {
		candidate, candidateErr := normalizeRepositorySyncCandidate(request.Candidates[index])
		if candidateErr != nil {
			return RepositorySyncRequest{}, candidateErr
		}
		if _, duplicate := seen[candidate.ItemKey]; duplicate {
			return RepositorySyncRequest{}, repositorySyncError("REPOSITORY_SYNC_DUPLICATE_ITEM", candidate.ItemKey, ErrRepositorySyncInvalidRequest)
		}
		seen[candidate.ItemKey] = struct{}{}
		request.Candidates[index] = candidate
	}
	sort.Slice(request.Candidates, func(left, right int) bool {
		return request.Candidates[left].ItemKey < request.Candidates[right].ItemKey
	})
	return request, nil
}

func normalizeRepositorySyncCandidate(candidate RepositorySyncCandidate) (RepositorySyncCandidate, error) {
	candidate.ItemKey = strings.TrimSpace(candidate.ItemKey)
	candidate.Package.PackageKey = strings.ToLower(strings.TrimSpace(candidate.Package.PackageKey))
	candidate.Package.SourceName = strings.TrimSpace(candidate.Package.SourceName)
	candidate.Package.DisplayName = strings.TrimSpace(candidate.Package.DisplayName)
	candidate.Package.Description = strings.TrimSpace(candidate.Package.Description)
	candidate.Package.Category = strings.ToLower(strings.TrimSpace(candidate.Package.Category))
	candidate.Package.DeliveryType = strings.ToLower(strings.TrimSpace(candidate.Package.DeliveryType))
	candidate.Package.RiskLevel = strings.TrimSpace(candidate.Package.RiskLevel)
	candidate.Version.Version = strings.TrimSpace(candidate.Version.Version)
	candidate.Version.ArtifactRef = strings.TrimSpace(candidate.Version.ArtifactRef)
	if candidate.ItemKey == "" || len(candidate.ItemKey) > 255 || containsControl(candidate.ItemKey) ||
		!repositorySyncKeyPattern.MatchString(candidate.Package.PackageKey) || candidate.Package.SourceName == "" ||
		candidate.Package.DisplayName == "" || candidate.Package.Category == "" || candidate.Version.Version == "" {
		return RepositorySyncCandidate{}, repositorySyncError("REPOSITORY_SYNC_CANDIDATE_INVALID", candidate.ItemKey, ErrRepositorySyncInvalidRequest)
	}
	if candidate.Package.DeliveryType != "helm" {
		return RepositorySyncCandidate{}, repositorySyncError("REPOSITORY_DELIVERY_TYPE_UNSUPPORTED", candidate.ItemKey, ErrRepositorySyncInvalidRequest)
	}
	switch candidate.Package.PackageKind {
	case model.CapabilityCatalogKindSuite, model.CapabilityCatalogKindComponent:
	default:
		return RepositorySyncCandidate{}, repositorySyncError("REPOSITORY_PACKAGE_KIND_INVALID", candidate.ItemKey, ErrRepositorySyncInvalidRequest)
	}
	if !validPackageLifecycle(candidate.Package.LifecycleStatus) || !validPackageLifecycle(candidate.Version.Status) ||
		!validRiskLevel(candidate.Package.RiskLevel) {
		return RepositorySyncCandidate{}, repositorySyncError("REPOSITORY_PACKAGE_POLICY_INVALID", candidate.ItemKey, ErrRepositorySyncInvalidRequest)
	}
	if err := validateSafeRepositoryReference(candidate.Version.ArtifactRef); err != nil {
		return RepositorySyncCandidate{}, repositorySyncError("REPOSITORY_ARTIFACT_REFERENCE_INVALID", candidate.ItemKey, err)
	}
	digest, err := normalizeRepositorySyncDigest(candidate.Version.ArtifactDigest)
	if err != nil {
		return RepositorySyncCandidate{}, repositorySyncError("REPOSITORY_ARTIFACT_DIGEST_INVALID", candidate.ItemKey, err)
	}
	candidate.Version.ArtifactDigest = digest
	jsonFields := []*json.RawMessage{
		&candidate.Package.MaintainersJSON, &candidate.Version.ChartMetadataJSON,
		&candidate.Version.ValuesSchemaJSON, &candidate.Version.UISchemaJSON,
		&candidate.Version.DependenciesJSON, &candidate.Version.ImagesJSON, &candidate.Version.CRDsJSON,
	}
	for _, field := range jsonFields {
		normalized, normalizeErr := normalizeJSON(*field)
		if normalizeErr != nil {
			return RepositorySyncCandidate{}, repositorySyncError("REPOSITORY_METADATA_INVALID", candidate.ItemKey, normalizeErr)
		}
		*field = normalized
	}
	valuesDigest, err := normalizeRepositorySyncDigest(candidate.Version.ValuesSchemaDigest)
	if err != nil || valuesDigest != digestJSON(candidate.Version.ValuesSchemaJSON) {
		return RepositorySyncCandidate{}, repositorySyncError("VALUES_SCHEMA_DIGEST_MISMATCH", candidate.ItemKey, ErrRepositorySyncInvalidRequest)
	}
	uiDigest, err := normalizeRepositorySyncDigest(candidate.Version.UISchemaDigest)
	if err != nil || uiDigest != digestJSON(candidate.Version.UISchemaJSON) {
		return RepositorySyncCandidate{}, repositorySyncError("UI_SCHEMA_DIGEST_MISMATCH", candidate.ItemKey, ErrRepositorySyncInvalidRequest)
	}
	candidate.Version.ValuesSchemaDigest = valuesDigest
	candidate.Version.UISchemaDigest = uiDigest
	if candidate.Version.PublishedAt != nil {
		published := candidate.Version.PublishedAt.UTC()
		candidate.Version.PublishedAt = &published
	}
	return candidate, nil
}

func normalizeSupplyChainVerification(
	candidate RepositorySyncCandidate,
	verification RepositorySupplyChainVerification,
) (RepositorySupplyChainVerification, error) {
	if !verification.Verified {
		return RepositorySupplyChainVerification{}, ErrRepositorySupplyChainRejected
	}
	digest, err := normalizeRepositorySyncDigest(verification.ObservedDigest)
	if err != nil || digest != candidate.Version.ArtifactDigest {
		return RepositorySupplyChainVerification{}, ErrRepositoryDigestConflict
	}
	verification.ObservedDigest = digest
	verification.ArtifactMediaType = strings.TrimSpace(verification.ArtifactMediaType)
	verification.ArtifactStorageRef = strings.TrimSpace(verification.ArtifactStorageRef)
	if verification.ArtifactMediaType == "" || verification.ArtifactSize == 0 || verification.VerifiedAt.IsZero() ||
		verification.SignatureStatus != "Verified" {
		return RepositorySupplyChainVerification{}, ErrRepositorySupplyChainRejected
	}
	if err := validateSafeRepositoryReference(verification.ArtifactStorageRef); err != nil {
		return RepositorySupplyChainVerification{}, ErrRepositorySupplyChainRejected
	}
	if err := validateImmutableArtifactStorageReference(verification.ArtifactStorageRef, digest); err != nil {
		return RepositorySupplyChainVerification{}, ErrRepositorySupplyChainRejected
	}
	security, err := normalizeJSONObject(verification.SecuritySummaryJSON)
	if err != nil {
		return RepositorySupplyChainVerification{}, ErrRepositorySupplyChainRejected
	}
	evidence, err := normalizeJSONObject(verification.EvidenceRedactedJSON)
	if err != nil {
		return RepositorySupplyChainVerification{}, ErrRepositorySupplyChainRejected
	}
	verification.SecuritySummaryJSON = security
	verification.EvidenceRedactedJSON = evidence
	verification.VerifiedAt = verification.VerifiedAt.UTC()
	return verification, nil
}

func validatePersistedVerifiedCandidate(raw string, expected RepositorySyncCandidate) error {
	persisted, err := DecodeVerifiedRepositorySyncCandidate(raw)
	if err != nil {
		return err
	}
	normalized := persisted.Candidate
	left, _ := json.Marshal(normalized)
	right, _ := json.Marshal(expected)
	if !bytes.Equal(left, right) {
		return ErrRepositorySyncIdempotencyConflict
	}
	return nil
}

// DecodeVerifiedRepositorySyncCandidate revalidates persisted staging data at
// the transaction boundary. Callers must not trust CandidateJSON merely because
// its item status says Verified.
func DecodeVerifiedRepositorySyncCandidate(raw string) (VerifiedRepositorySyncCandidate, error) {
	var persisted VerifiedRepositorySyncCandidate
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&persisted); err != nil {
		return VerifiedRepositorySyncCandidate{}, ErrRepositorySyncIncomplete
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return VerifiedRepositorySyncCandidate{}, ErrRepositorySyncIncomplete
	}
	normalized, err := normalizeRepositorySyncCandidate(persisted.Candidate)
	if err != nil {
		return VerifiedRepositorySyncCandidate{}, err
	}
	persisted.Candidate = normalized
	verification, err := normalizeSupplyChainVerification(normalized, persisted.Verification)
	if err != nil {
		return VerifiedRepositorySyncCandidate{}, err
	}
	persisted.Verification = verification
	for _, uid := range []string{
		persisted.Materialization.PackageUID, persisted.Materialization.VersionUID,
		persisted.Materialization.ArtifactUID, persisted.Materialization.ObservationUID,
	} {
		if !repositorySyncUIDPattern.MatchString(uid) {
			return VerifiedRepositorySyncCandidate{}, ErrRepositorySyncIncomplete
		}
	}
	return persisted, nil
}

func validateStageIdentity(stage RepositorySyncStageState, request RepositorySyncRequest) error {
	if stage.Repository.UID != request.RepositoryUID || stage.Snapshot.RepositoryID != stage.Repository.ID ||
		stage.Snapshot.UID == "" || stage.Snapshot.IndexDigest == nil || *stage.Snapshot.IndexDigest != request.IndexDigest {
		return repositorySyncError("REPOSITORY_SYNC_IDEMPOTENCY_CONFLICT", "", ErrRepositorySyncIdempotencyConflict)
	}
	return nil
}

func resultFromStage(stage RepositorySyncStageState, idempotent bool) RepositorySyncResult {
	return RepositorySyncResult{
		RepositoryUID: stage.Repository.UID, SnapshotUID: stage.Snapshot.UID,
		Generation: stage.Snapshot.Generation, Status: stage.Snapshot.Status,
		Active: stage.Snapshot.Status == RepositorySyncSnapshotActive, Idempotent: idempotent,
	}
}

func failureForRepositorySyncError(err error) RepositorySyncFailure {
	switch {
	case errors.Is(err, ErrRepositorySyncGenerationConflict):
		return RepositorySyncFailure{Code: "REPOSITORY_SYNC_GENERATION_CONFLICT", Message: "仓库同步代次已经变化"}
	case errors.Is(err, ErrRepositoryDigestConflict):
		return RepositorySyncFailure{Code: "CHART_DIGEST_MISMATCH", Message: "同一套件版本出现不同制品摘要"}
	case errors.Is(err, ErrRepositorySyncIdempotencyConflict):
		return RepositorySyncFailure{Code: "REPOSITORY_SYNC_IDEMPOTENCY_CONFLICT", Message: "同一操作的同步内容不一致"}
	default:
		return RepositorySyncFailure{Code: "REPOSITORY_SYNC_ACTIVATION_FAILED", Message: "仓库同步无法安全激活"}
	}
}

func repositorySyncError(code, itemKey string, cause error) error {
	return &CapabilityRepositorySyncError{Code: code, ItemKey: itemKey, Cause: cause}
}

func firstNonEmptySync(value *string, fallback string) string {
	if value != nil && strings.TrimSpace(*value) != "" {
		return strings.TrimSpace(*value)
	}
	return fallback
}

func normalizeRepositorySyncDigest(value string) (string, error) {
	value = strings.ToLower(strings.TrimSpace(value))
	value = strings.TrimPrefix(value, "sha256:")
	decoded, err := hex.DecodeString(value)
	if err != nil || len(decoded) != sha256.Size {
		return "", ErrRepositorySyncInvalidRequest
	}
	return value, nil
}

func digestJSON(value json.RawMessage) string {
	digest := sha256.Sum256(value)
	return hex.EncodeToString(digest[:])
}

func normalizeJSON(raw json.RawMessage) (json.RawMessage, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, ErrRepositorySyncInvalidRequest
	}
	canonical, err := capability.CanonicalizeStoredJSON(string(raw), 16<<20)
	if err != nil {
		return nil, ErrRepositorySyncInvalidRequest
	}
	return json.RawMessage(canonical), nil
}

func normalizeJSONObject(raw json.RawMessage) (json.RawMessage, error) {
	normalized, err := normalizeJSON(raw)
	if err != nil || len(normalized) == 0 || normalized[0] != '{' {
		return nil, ErrRepositorySyncInvalidRequest
	}
	return normalized, nil
}

func validateSafeRepositoryReference(raw string) error {
	if strings.TrimSpace(raw) != raw || raw == "" || containsControl(raw) {
		return ErrRepositorySyncInvalidRequest
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return ErrRepositorySyncInvalidRequest
	}
	switch strings.ToLower(parsed.Scheme) {
	case "https", "oci", "file":
	case "s3":
		if parsed.Host == "" || parsed.Path == "" || parsed.Path == "/" {
			return ErrRepositorySyncInvalidRequest
		}
	default:
		return ErrRepositorySyncInvalidRequest
	}
	return nil
}

func validateImmutableArtifactStorageReference(raw, digest string) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return ErrRepositorySyncInvalidRequest
	}
	switch strings.ToLower(parsed.Scheme) {
	case "oci":
		if !strings.HasSuffix(raw, "@sha256:"+digest) {
			return ErrRepositorySyncInvalidRequest
		}
	case "s3":
		segments := strings.Split(strings.TrimPrefix(parsed.Path, "/"), "/")
		if len(segments) < 4 || segments[len(segments)-3] != "sha256" || segments[len(segments)-2] != digest[:2] || segments[len(segments)-1] != digest {
			return ErrRepositorySyncInvalidRequest
		}
	case "file":
		// The filesystem scheme remains available only to isolated test stores;
		// production verifier construction requires a shared store and emits s3.
	default:
		return ErrRepositorySyncInvalidRequest
	}
	return nil
}

func containsControl(value string) bool {
	for _, character := range value {
		if character < 0x20 || character == 0x7f {
			return true
		}
	}
	return false
}

func validPackageLifecycle(value model.PackageLifecycleStatus) bool {
	switch value {
	case model.PackageLifecycleStatusActive, model.PackageLifecycleStatusDeprecated, model.PackageLifecycleStatusBlocked:
		return true
	default:
		return false
	}
}

func validRiskLevel(value string) bool {
	switch value {
	case "Low", "Medium", "High", "Critical":
		return true
	default:
		return false
	}
}

var repositorySyncUIDPattern = regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{26}$`)
var repositorySyncKeyPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9.-]{0,158}[a-z0-9])?$`)

// GormCapabilityRepositorySyncStore owns the transactional boundary that makes
// package materialization and the Repository active pointer one atomic commit.
type GormCapabilityRepositorySyncStore struct {
	db *gorm.DB
}

func NewGormCapabilityRepositorySyncStore(db *gorm.DB) (*GormCapabilityRepositorySyncStore, error) {
	if db == nil {
		return nil, errors.New("capability repository sync: database is required")
	}
	return &GormCapabilityRepositorySyncStore{db: db}, nil
}

func (r *GormCapabilityRepositorySyncStore) Stage(
	ctx context.Context,
	input RepositorySyncStageInput,
) (RepositorySyncStageState, error) {
	var state RepositorySyncStageState
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var repository model.Repository
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("uid = ?", input.RepositoryUID).Take(&repository).Error; err != nil {
			return err
		}
		var operation model.Operation
		if err := tx.Where("uid = ?", input.SourceOperationUID).Take(&operation).Error; err != nil {
			return err
		}
		if operation.TargetType != "repository" || operation.TargetUID != repository.UID ||
			operation.Action != string(capability.ActionRepositorySync) {
			return repositorySyncError("REPOSITORY_SYNC_SOURCE_OPERATION_INVALID", "", ErrRepositorySyncIdempotencyConflict)
		}

		var existing model.RepositorySyncSnapshot
		existingErr := tx.Where("source_operation_id = ?", operation.ID).Take(&existing).Error
		switch {
		case existingErr == nil:
			items, err := loadRepositorySyncItems(tx, existing.ID, false)
			if err != nil {
				return err
			}
			if err := validateIdempotentRepositoryStage(repository, existing, items, input); err != nil {
				return err
			}
			if existing.Status == RepositorySyncSnapshotActive {
				if err := validateRepositorySnapshotMembership(tx, repository.ID, existing.ID, items); err != nil {
					return err
				}
			}
			state = RepositorySyncStageState{Repository: repository, Snapshot: existing, Items: items, Created: false}
			return nil
		case !errors.Is(existingErr, gorm.ErrRecordNotFound):
			return existingErr
		}
		if !repository.Enabled {
			return repositorySyncError("REPOSITORY_DISABLED", "", ErrRepositorySyncInvalidRequest)
		}

		if repository.SyncGeneration != input.ExpectedGeneration || repository.SyncGeneration == math.MaxUint64 {
			return repositorySyncError("REPOSITORY_SYNC_GENERATION_CONFLICT", "", ErrRepositorySyncGenerationConflict)
		}
		var maximumGeneration uint64
		if err := tx.Model(&model.RepositorySyncSnapshot{}).
			Where("repository_id = ?", repository.ID).
			Select("COALESCE(MAX(generation), 0)").Scan(&maximumGeneration).Error; err != nil {
			return err
		}
		if maximumGeneration == math.MaxUint64 {
			return repositorySyncError("REPOSITORY_SYNC_GENERATION_EXHAUSTED", "", ErrRepositorySyncGenerationConflict)
		}
		nextGeneration := maximumGeneration + 1
		if nextGeneration <= repository.SyncGeneration {
			nextGeneration = repository.SyncGeneration + 1
		}
		indexDigest := input.IndexDigest
		sourceOperationID := operation.ID
		snapshot := model.RepositorySyncSnapshot{
			CapabilityV2Identity: model.CapabilityV2Identity{UID: input.SnapshotUID},
			RepositoryID:         repository.ID, SourceOperationID: &sourceOperationID,
			Generation: nextGeneration, Status: RepositorySyncSnapshotStaging,
			IndexDigest: &indexDigest, CreatedAt: input.CreatedAt,
		}
		if err := tx.Create(&snapshot).Error; err != nil {
			return err
		}
		items := make([]model.RepositorySyncItem, 0, len(input.Items))
		for _, candidate := range input.Items {
			packageSourceName := candidate.PackageSourceName
			version := candidate.Version
			artifactRef := candidate.ArtifactRef
			artifactDigest := candidate.ArtifactDigest
			items = append(items, model.RepositorySyncItem{
				CapabilityV2Identity: model.CapabilityV2Identity{UID: candidate.UID},
				SnapshotID:           snapshot.ID, ItemKey: candidate.ItemKey, ItemType: "packageVersion",
				PackageSourceName: &packageSourceName, Version: &version,
				ArtifactRef: &artifactRef, ArtifactDigest: &artifactDigest,
				CandidateJSON: candidate.CandidateJSON, ValidationStatus: RepositorySyncItemPending,
				CreatedAt: input.CreatedAt,
			})
		}
		if err := tx.Create(&items).Error; err != nil {
			return err
		}
		state = RepositorySyncStageState{Repository: repository, Snapshot: snapshot, Items: items, Created: true}
		return nil
	})
	return state, err
}

func (r *GormCapabilityRepositorySyncStore) MarkItemVerified(
	ctx context.Context,
	snapshotID uint64,
	itemID uint64,
	candidateJSON string,
) error {
	incoming, err := DecodeVerifiedRepositorySyncCandidate(candidateJSON)
	if err != nil {
		return repositorySyncError("REPOSITORY_SYNC_STAGING_INVALID", "", err)
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		snapshot, item, err := lockRepositorySyncItem(tx, snapshotID, itemID)
		if err != nil {
			return err
		}
		if item.ValidationStatus == RepositorySyncItemVerified {
			existing, decodeErr := DecodeVerifiedRepositorySyncCandidate(item.CandidateJSON)
			if decodeErr != nil || !sameRepositorySyncCandidate(existing.Candidate, incoming.Candidate) {
				return repositorySyncError("REPOSITORY_SYNC_IDEMPOTENCY_CONFLICT", item.ItemKey, ErrRepositorySyncIdempotencyConflict)
			}
			if snapshot.Status == RepositorySyncSnapshotStaging || snapshot.Status == RepositorySyncSnapshotActive {
				return nil
			}
		}
		if snapshot.Status != RepositorySyncSnapshotStaging || item.ValidationStatus != RepositorySyncItemPending {
			return repositorySyncError("REPOSITORY_SYNC_SNAPSHOT_NOT_STAGING", item.ItemKey, ErrRepositorySyncIncomplete)
		}
		result := tx.Model(&model.RepositorySyncItem{}).
			Where("id = ? AND snapshot_id = ? AND validation_status = ?", item.ID, snapshot.ID, RepositorySyncItemPending).
			Updates(map[string]any{
				"candidate_json": candidateJSON, "validation_status": RepositorySyncItemVerified,
				"reason_code": nil, "reason_message": nil,
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return repositorySyncError("REPOSITORY_SYNC_IDEMPOTENCY_CONFLICT", item.ItemKey, ErrRepositorySyncIdempotencyConflict)
		}
		return nil
	})
}

func (r *GormCapabilityRepositorySyncStore) MarkItemRejected(
	ctx context.Context,
	snapshotID uint64,
	itemID uint64,
	failure RepositorySyncFailure,
) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		snapshot, item, err := lockRepositorySyncItem(tx, snapshotID, itemID)
		if err != nil {
			return err
		}
		if snapshot.Status == RepositorySyncSnapshotFailed && item.ValidationStatus == RepositorySyncItemRejected {
			return nil
		}
		if snapshot.Status != RepositorySyncSnapshotStaging || item.ValidationStatus != RepositorySyncItemPending {
			return repositorySyncError("REPOSITORY_SYNC_IDEMPOTENCY_CONFLICT", item.ItemKey, ErrRepositorySyncIdempotencyConflict)
		}
		result := tx.Model(&model.RepositorySyncItem{}).
			Where("id = ? AND snapshot_id = ? AND validation_status = ?", item.ID, snapshot.ID, RepositorySyncItemPending).
			Updates(map[string]any{
				"validation_status": RepositorySyncItemRejected,
				"reason_code":       failure.Code, "reason_message": failure.Message,
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return repositorySyncError("REPOSITORY_SYNC_IDEMPOTENCY_CONFLICT", item.ItemKey, ErrRepositorySyncIdempotencyConflict)
		}
		return nil
	})
}

func (r *GormCapabilityRepositorySyncStore) FailSnapshot(
	ctx context.Context,
	snapshotID uint64,
	expectedGeneration uint64,
	failure RepositorySyncFailure,
	now time.Time,
) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var snapshot model.RepositorySyncSnapshot
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", snapshotID).Take(&snapshot).Error; err != nil {
			return err
		}
		if snapshot.Status == RepositorySyncSnapshotActive {
			return repositorySyncError("REPOSITORY_SYNC_ALREADY_ACTIVE", "", ErrRepositorySyncGenerationConflict)
		}
		if snapshot.Status == RepositorySyncSnapshotFailed {
			return nil
		}
		if snapshot.Status != RepositorySyncSnapshotStaging {
			return repositorySyncError("REPOSITORY_SYNC_SNAPSHOT_NOT_STAGING", "", ErrRepositorySyncIncomplete)
		}
		if err := tx.Model(&model.RepositorySyncSnapshot{}).Where("id = ?", snapshot.ID).Updates(map[string]any{
			"status": RepositorySyncSnapshotFailed, "failure_code": failure.Code,
			"failure_message": failure.Message,
		}).Error; err != nil {
			return err
		}
		var repository model.Repository
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", snapshot.RepositoryID).Take(&repository).Error; err != nil {
			return err
		}
		if repository.SyncGeneration != expectedGeneration ||
			(repository.ActiveSyncSnapshotID != nil && *repository.ActiveSyncSnapshotID == snapshot.ID) {
			return nil
		}
		return tx.Model(&model.Repository{}).Where("id = ? AND sync_generation = ?", repository.ID, expectedGeneration).
			Updates(map[string]any{
				"sync_status": model.RepositorySyncStatusFailed, "last_error_code": failure.Code,
				"last_error_message": failure.Message, "updated_at": now,
			}).Error
	})
}

func (r *GormCapabilityRepositorySyncStore) Activate(
	ctx context.Context,
	input RepositorySyncActivationInput,
) (RepositorySyncActivationState, error) {
	var state RepositorySyncActivationState
	var committedFailure error
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var snapshot model.RepositorySyncSnapshot
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", input.SnapshotID).Take(&snapshot).Error; err != nil {
			return err
		}
		if snapshot.Status != RepositorySyncSnapshotStaging && snapshot.Status != RepositorySyncSnapshotActive {
			return repositorySyncError("REPOSITORY_SYNC_SNAPSHOT_NOT_STAGING", "", ErrRepositorySyncIncomplete)
		}
		var repository model.Repository
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", snapshot.RepositoryID).Take(&repository).Error; err != nil {
			return err
		}
		if snapshot.Status == RepositorySyncSnapshotActive {
			if repository.ActiveSyncSnapshotID == nil || *repository.ActiveSyncSnapshotID != snapshot.ID ||
				repository.SyncGeneration != snapshot.Generation {
				return repositorySyncError("REPOSITORY_SYNC_ACTIVE_POINTER_INVALID", "", ErrRepositorySyncGenerationConflict)
			}
			items, err := loadRepositorySyncItems(tx, snapshot.ID, false)
			if err != nil {
				return err
			}
			if err := validateRepositorySnapshotMembership(tx, repository.ID, snapshot.ID, items); err != nil {
				return err
			}
			state = RepositorySyncActivationState{Snapshot: snapshot, Active: true}
			return nil
		}
		if repository.SyncGeneration != input.ExpectedGeneration {
			return repositorySyncError("REPOSITORY_SYNC_GENERATION_CONFLICT", "", ErrRepositorySyncGenerationConflict)
		}
		items, err := loadRepositorySyncItems(tx, snapshot.ID, true)
		if err != nil {
			return err
		}
		if len(items) == 0 {
			return repositorySyncError("REPOSITORY_SYNC_INCOMPLETE", "", ErrRepositorySyncIncomplete)
		}
		verified := make([]VerifiedRepositorySyncCandidate, 0, len(items))
		for _, item := range items {
			if item.ValidationStatus != RepositorySyncItemVerified {
				return repositorySyncError("REPOSITORY_SYNC_INCOMPLETE", item.ItemKey, ErrRepositorySyncIncomplete)
			}
			candidate, decodeErr := DecodeVerifiedRepositorySyncCandidate(item.CandidateJSON)
			if decodeErr != nil {
				return repositorySyncError("REPOSITORY_SYNC_STAGING_INVALID", item.ItemKey, decodeErr)
			}
			verified = append(verified, candidate)
		}
		plan, err := buildRepositoryMaterializationPlan(tx, repository, verified)
		if err != nil {
			return err
		}
		if len(plan.digestConflicts) > 0 {
			if err := persistRepositoryDigestConflicts(tx, repository, snapshot, plan.digestConflicts, input.ActivatedAt); err != nil {
				return err
			}
			failure := RepositorySyncFailure{Code: "CHART_DIGEST_MISMATCH", Message: "同一套件版本出现不同制品摘要"}
			if err := markDigestConflictSnapshot(tx, repository, snapshot, input.ExpectedGeneration, failure, input.ActivatedAt); err != nil {
				return err
			}
			committedFailure = repositorySyncError(failure.Code, "", ErrRepositoryDigestConflict)
			return nil
		}
		if err := materializeRepositoryPlan(tx, repository, snapshot, plan, input.ActivatedAt); err != nil {
			return err
		}
		if err := validateRepositorySnapshotMembership(tx, repository.ID, snapshot.ID, items); err != nil {
			return err
		}
		activation := input.ActivatedAt
		snapshotUpdate := tx.Model(&model.RepositorySyncSnapshot{}).
			Where("id = ? AND status = ?", snapshot.ID, RepositorySyncSnapshotStaging).
			Updates(map[string]any{
				"status": RepositorySyncSnapshotActive, "activated_at": activation,
				"failure_code": nil, "failure_message": nil,
			})
		if snapshotUpdate.Error != nil {
			return snapshotUpdate.Error
		}
		if snapshotUpdate.RowsAffected != 1 {
			return repositorySyncError("REPOSITORY_SYNC_GENERATION_CONFLICT", "", ErrRepositorySyncGenerationConflict)
		}
		result := tx.Model(&model.Repository{}).
			Where("id = ? AND sync_generation = ?", repository.ID, input.ExpectedGeneration).
			Updates(map[string]any{
				"active_sync_snapshot_id": snapshot.ID, "sync_generation": snapshot.Generation,
				"sync_status": model.RepositorySyncStatusReady, "index_digest": snapshot.IndexDigest,
				"last_synced_at": activation, "last_error_code": nil, "last_error_message": nil,
				"updated_at": activation,
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return repositorySyncError("REPOSITORY_SYNC_GENERATION_CONFLICT", "", ErrRepositorySyncGenerationConflict)
		}
		snapshot.Status = RepositorySyncSnapshotActive
		snapshot.ActivatedAt = &activation
		state = RepositorySyncActivationState{Snapshot: snapshot, Active: true}
		return nil
	})
	if err != nil {
		return state, err
	}
	if committedFailure != nil {
		return state, committedFailure
	}
	return state, nil
}

var _ CapabilityRepositorySyncStore = (*GormCapabilityRepositorySyncStore)(nil)

type repositoryPackagePlan struct {
	candidate RepositorySyncPackageCandidate
	existing  *model.Package
	versions  []repositoryVersionPlan
}

type repositoryVersionPlan struct {
	verified         VerifiedRepositorySyncCandidate
	existingVersion  *model.PackageVersion
	existingArtifact *model.Artifact
	attachArtifact   bool
}

type repositoryDigestConflict struct {
	verified VerifiedRepositorySyncCandidate
	pack     model.Package
	version  model.PackageVersion
}

type repositoryMaterializationPlan struct {
	packages        []*repositoryPackagePlan
	digestConflicts []repositoryDigestConflict
}

func buildRepositoryMaterializationPlan(
	tx *gorm.DB,
	repository model.Repository,
	verified []VerifiedRepositorySyncCandidate,
) (repositoryMaterializationPlan, error) {
	groups := make(map[string][]VerifiedRepositorySyncCandidate)
	identities := make(map[string]struct{}, len(verified))
	for _, item := range verified {
		identity := item.Candidate.Package.SourceName + "\x00" + item.Candidate.Version.Version
		if _, duplicate := identities[identity]; duplicate {
			return repositoryMaterializationPlan{}, repositorySyncError("REPOSITORY_SYNC_DUPLICATE_VERSION", item.Candidate.ItemKey, ErrRepositorySyncInvalidRequest)
		}
		identities[identity] = struct{}{}
		groups[item.Candidate.Package.SourceName] = append(groups[item.Candidate.Package.SourceName], item)
	}
	sources := make([]string, 0, len(groups))
	for source := range groups {
		sources = append(sources, source)
	}
	sort.Strings(sources)
	plan := repositoryMaterializationPlan{packages: make([]*repositoryPackagePlan, 0, len(sources))}
	for _, source := range sources {
		items := groups[source]
		sort.Slice(items, func(left, right int) bool {
			return items[left].Candidate.Version.Version < items[right].Candidate.Version.Version
		})
		if err := ensureConsistentRepositoryPackageMetadata(items); err != nil {
			return repositoryMaterializationPlan{}, err
		}
		packagePlan := &repositoryPackagePlan{candidate: items[0].Candidate.Package}
		var existingPackage model.Package
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("repository_id = ? AND source_name = ?", repository.ID, source).
			Take(&existingPackage).Error
		switch {
		case err == nil:
			if existingPackage.PackageKey != packagePlan.candidate.PackageKey {
				return repositoryMaterializationPlan{}, repositorySyncError("REPOSITORY_PACKAGE_IDENTITY_CONFLICT", "", ErrRepositorySyncIdempotencyConflict)
			}
			packagePlan.existing = &existingPackage
		case errors.Is(err, gorm.ErrRecordNotFound):
			var keyOwner model.Package
			keyErr := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("package_key = ?", packagePlan.candidate.PackageKey).Take(&keyOwner).Error
			if keyErr == nil {
				return repositoryMaterializationPlan{}, repositorySyncError("REPOSITORY_PACKAGE_SOURCE_CONFLICT", "", ErrRepositorySyncIdempotencyConflict)
			}
			if !errors.Is(keyErr, gorm.ErrRecordNotFound) {
				return repositoryMaterializationPlan{}, keyErr
			}
		default:
			return repositoryMaterializationPlan{}, err
		}

		for _, item := range items {
			versionPlan := repositoryVersionPlan{verified: item}
			if packagePlan.existing != nil {
				var existingVersion model.PackageVersion
				versionErr := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
					Where("package_id = ? AND version = ?", packagePlan.existing.ID, item.Candidate.Version.Version).
					Take(&existingVersion).Error
				if versionErr == nil {
					versionPlan.existingVersion = &existingVersion
					if existingVersion.ArtifactDigest != item.Candidate.Version.ArtifactDigest {
						plan.digestConflicts = append(plan.digestConflicts, repositoryDigestConflict{
							verified: item, pack: *packagePlan.existing, version: existingVersion,
						})
					}
				} else if !errors.Is(versionErr, gorm.ErrRecordNotFound) {
					return repositoryMaterializationPlan{}, versionErr
				}
			}
			var artifact model.Artifact
			artifactErr := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("digest = ?", item.Candidate.Version.ArtifactDigest).Take(&artifact).Error
			if artifactErr == nil {
				if artifact.MediaType != item.Verification.ArtifactMediaType || artifact.Size != item.Verification.ArtifactSize ||
					artifact.StorageRef != item.Verification.ArtifactStorageRef {
					return repositoryMaterializationPlan{}, repositorySyncError("ARTIFACT_METADATA_CONFLICT", item.Candidate.ItemKey, ErrRepositorySupplyChainRejected)
				}
				versionPlan.existingArtifact = &artifact
			} else if !errors.Is(artifactErr, gorm.ErrRecordNotFound) {
				return repositoryMaterializationPlan{}, artifactErr
			}
			if versionPlan.existingVersion != nil {
				switch {
				case versionPlan.existingVersion.ArtifactID == nil:
					versionPlan.attachArtifact = true
				case versionPlan.existingArtifact == nil || *versionPlan.existingVersion.ArtifactID != versionPlan.existingArtifact.ID:
					return repositoryMaterializationPlan{}, repositorySyncError("PACKAGE_VERSION_ARTIFACT_INCONSISTENT", item.Candidate.ItemKey, ErrRepositorySupplyChainRejected)
				}
			}
			packagePlan.versions = append(packagePlan.versions, versionPlan)
		}
		plan.packages = append(plan.packages, packagePlan)
	}
	return plan, nil
}

func materializeRepositoryPlan(
	tx *gorm.DB,
	repository model.Repository,
	snapshot model.RepositorySyncSnapshot,
	plan repositoryMaterializationPlan,
	now time.Time,
) error {
	for _, packagePlan := range plan.packages {
		pack := packagePlan.existing
		if pack == nil {
			candidate := packagePlan.candidate
			created := model.Package{
				CapabilityV2Identity: model.CapabilityV2Identity{UID: packagePlan.versions[0].verified.Materialization.PackageUID},
				PackageKey:           candidate.PackageKey, RepositoryID: repository.ID, SourceName: candidate.SourceName,
				DisplayName: candidate.DisplayName, Description: candidate.Description, Category: candidate.Category,
				PackageKind: candidate.PackageKind, DeliveryType: candidate.DeliveryType,
				IconKey: candidate.IconKey, Homepage: candidate.Homepage, SourceURL: candidate.SourceURL,
				License: candidate.License, MaintainersJSON: string(candidate.MaintainersJSON),
				LifecycleStatus: candidate.LifecycleStatus, RiskLevel: candidate.RiskLevel,
				CapabilityV2Timestamps: model.CapabilityV2Timestamps{CreatedAt: now, UpdatedAt: now},
			}
			if err := tx.Create(&created).Error; err != nil {
				return err
			}
			pack = &created
		} else {
			candidate := packagePlan.candidate
			lifecycleStatus := candidate.LifecycleStatus
			if pack.LifecycleStatus == model.PackageLifecycleStatusBlocked {
				lifecycleStatus = model.PackageLifecycleStatusBlocked
			}
			if err := tx.Model(&model.Package{}).Where("id = ?", pack.ID).Updates(map[string]any{
				"display_name": candidate.DisplayName, "description": candidate.Description,
				"category": candidate.Category, "package_kind": candidate.PackageKind,
				"delivery_type": candidate.DeliveryType, "icon_key": candidate.IconKey,
				"homepage": candidate.Homepage, "source_url": candidate.SourceURL, "license": candidate.License,
				"maintainers_json": string(candidate.MaintainersJSON), "lifecycle_status": lifecycleStatus,
				"risk_level": candidate.RiskLevel, "updated_at": now,
			}).Error; err != nil {
				return err
			}
		}

		for _, versionPlan := range packagePlan.versions {
			item := versionPlan.verified
			artifact := versionPlan.existingArtifact
			if artifact == nil {
				verifiedAt := item.Verification.VerifiedAt
				created := model.Artifact{
					CapabilityV2Identity: model.CapabilityV2Identity{UID: item.Materialization.ArtifactUID},
					Digest:               item.Candidate.Version.ArtifactDigest, MediaType: item.Verification.ArtifactMediaType,
					Size: item.Verification.ArtifactSize, StorageRef: item.Verification.ArtifactStorageRef,
					VerifiedAt: &verifiedAt, RefCount: 0,
					CapabilityV2Timestamps: model.CapabilityV2Timestamps{CreatedAt: now, UpdatedAt: now},
				}
				if err := tx.Create(&created).Error; err != nil {
					return err
				}
				artifact = &created
			}
			newArtifactReference := versionPlan.existingVersion == nil || versionPlan.attachArtifact
			result := "Duplicate"
			version := versionPlan.existingVersion
			if versionPlan.existingVersion == nil {
				candidate := item.Candidate.Version
				artifactID := artifact.ID
				created := model.PackageVersion{
					CapabilityV2Identity: model.CapabilityV2Identity{UID: item.Materialization.VersionUID},
					PackageID:            pack.ID, Version: candidate.Version, AppVersion: candidate.AppVersion,
					ArtifactID: &artifactID, ArtifactRef: item.Verification.ArtifactStorageRef,
					ArtifactDigest: candidate.ArtifactDigest, KubeVersionConstraint: candidate.KubeVersionConstraint,
					ChartMetadataJSON: string(candidate.ChartMetadataJSON), ValuesSchemaJSON: string(candidate.ValuesSchemaJSON),
					ValuesSchemaDigest: candidate.ValuesSchemaDigest, UISchemaJSON: string(candidate.UISchemaJSON),
					UISchemaDigest: candidate.UISchemaDigest, DependenciesJSON: string(candidate.DependenciesJSON),
					ImagesJSON: string(candidate.ImagesJSON), CRDsJSON: string(candidate.CRDsJSON),
					Changelog: candidate.Changelog, SignatureStatus: item.Verification.SignatureStatus,
					SecuritySummaryJSON: string(item.Verification.SecuritySummaryJSON), Status: candidate.Status,
					PublishedAt: candidate.PublishedAt, SyncedAt: now,
					CapabilityV2Timestamps: model.CapabilityV2Timestamps{CreatedAt: now, UpdatedAt: now},
				}
				if err := tx.Create(&created).Error; err != nil {
					return err
				}
				version = &created
				result = "Accepted"
			} else {
				status := item.Candidate.Version.Status
				if versionPlan.existingVersion.Status == model.PackageLifecycleStatusBlocked {
					status = model.PackageLifecycleStatusBlocked
				}
				updates := map[string]any{
					"signature_status":      item.Verification.SignatureStatus,
					"security_summary_json": string(item.Verification.SecuritySummaryJSON),
					"status":                status, "synced_at": now, "updated_at": now,
				}
				if versionPlan.attachArtifact {
					updates["artifact_id"] = artifact.ID
				}
				if err := tx.Model(&model.PackageVersion{}).Where("id = ?", versionPlan.existingVersion.ID).
					Updates(updates).Error; err != nil {
					return err
				}
			}
			if version == nil || version.ID == 0 {
				return repositorySyncError("REPOSITORY_SNAPSHOT_MEMBERSHIP_INVALID", item.Candidate.ItemKey, ErrRepositorySyncIncomplete)
			}
			membership := model.RepositorySnapshotVersion{
				SnapshotID: snapshot.ID, PackageVersionID: version.ID, CreatedAt: now,
			}
			if err := tx.Create(&membership).Error; err != nil {
				return err
			}
			if newArtifactReference {
				if err := tx.Model(&model.Artifact{}).Where("id = ?", artifact.ID).
					Updates(map[string]any{"ref_count": gorm.Expr("ref_count + 1"), "updated_at": now}).Error; err != nil {
					return err
				}
			}
			packageID, snapshotID := pack.ID, snapshot.ID
			expectedDigest := item.Candidate.Version.ArtifactDigest
			observation := model.ArtifactObservation{
				CapabilityV2Identity: model.CapabilityV2Identity{UID: item.Materialization.ObservationUID},
				RepositoryID:         repository.ID, PackageID: &packageID, SnapshotID: &snapshotID,
				Version: item.Candidate.Version.Version, ObservedDigest: expectedDigest,
				ExpectedDigest: &expectedDigest, ArtifactRef: item.Candidate.Version.ArtifactRef,
				ObservedAt: item.Verification.VerifiedAt, Result: result,
				DetailsJSON: string(item.Verification.EvidenceRedactedJSON), CreatedAt: now,
			}
			if err := tx.Create(&observation).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

func persistRepositoryDigestConflicts(
	tx *gorm.DB,
	repository model.Repository,
	snapshot model.RepositorySyncSnapshot,
	conflicts []repositoryDigestConflict,
	now time.Time,
) error {
	reason := "CHART_DIGEST_MISMATCH"
	for _, conflict := range conflicts {
		if err := tx.Model(&model.PackageVersion{}).Where("id = ?", conflict.version.ID).
			Updates(map[string]any{"status": model.PackageLifecycleStatusBlocked, "updated_at": now}).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.Package{}).Where("id = ?", conflict.pack.ID).
			Updates(map[string]any{"lifecycle_status": model.PackageLifecycleStatusBlocked, "updated_at": now}).Error; err != nil {
			return err
		}
		packageID, snapshotID := conflict.pack.ID, snapshot.ID
		expected := conflict.version.ArtifactDigest
		details, _ := json.Marshal(map[string]string{"reasonCode": reason})
		observation := model.ArtifactObservation{
			CapabilityV2Identity: model.CapabilityV2Identity{UID: conflict.verified.Materialization.ObservationUID},
			RepositoryID:         repository.ID, PackageID: &packageID, SnapshotID: &snapshotID,
			Version:        conflict.verified.Candidate.Version.Version,
			ObservedDigest: conflict.verified.Candidate.Version.ArtifactDigest, ExpectedDigest: &expected,
			ArtifactRef: conflict.verified.Candidate.Version.ArtifactRef,
			ObservedAt:  conflict.verified.Verification.VerifiedAt, Result: "DigestConflict",
			ReasonCode: &reason, DetailsJSON: string(details), CreatedAt: now,
		}
		if err := tx.Create(&observation).Error; err != nil {
			return err
		}
	}
	return nil
}

func markDigestConflictSnapshot(
	tx *gorm.DB,
	repository model.Repository,
	snapshot model.RepositorySyncSnapshot,
	expectedGeneration uint64,
	failure RepositorySyncFailure,
	now time.Time,
) error {
	snapshotUpdate := tx.Model(&model.RepositorySyncSnapshot{}).
		Where("id = ? AND status = ?", snapshot.ID, RepositorySyncSnapshotStaging).
		Updates(map[string]any{
			"status":       RepositorySyncSnapshotFailed,
			"failure_code": failure.Code, "failure_message": failure.Message,
		})
	if snapshotUpdate.Error != nil {
		return snapshotUpdate.Error
	}
	if snapshotUpdate.RowsAffected != 1 {
		return repositorySyncError("REPOSITORY_SYNC_GENERATION_CONFLICT", "", ErrRepositorySyncGenerationConflict)
	}
	repositoryUpdate := tx.Model(&model.Repository{}).
		Where("id = ? AND sync_generation = ?", repository.ID, expectedGeneration).
		Updates(map[string]any{
			"sync_status":     model.RepositorySyncStatusFailed,
			"last_error_code": failure.Code, "last_error_message": failure.Message,
			"updated_at": now,
		})
	if repositoryUpdate.Error != nil {
		return repositoryUpdate.Error
	}
	if repositoryUpdate.RowsAffected != 1 {
		return repositorySyncError("REPOSITORY_SYNC_GENERATION_CONFLICT", "", ErrRepositorySyncGenerationConflict)
	}
	return nil
}

func loadRepositorySyncItems(
	tx *gorm.DB,
	snapshotID uint64,
	forUpdate bool,
) ([]model.RepositorySyncItem, error) {
	query := tx.Where("snapshot_id = ?", snapshotID).Order("item_key ASC")
	if forUpdate {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	var items []model.RepositorySyncItem
	if err := query.Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

type repositorySnapshotMemberIdentity struct {
	PackageVersionID uint64 `gorm:"column:package_version_id"`
	RepositoryID     uint64 `gorm:"column:repository_id"`
	PackageKey       string `gorm:"column:package_key"`
	SourceName       string `gorm:"column:source_name"`
	Version          string `gorm:"column:version"`
	ArtifactDigest   string `gorm:"column:artifact_digest"`
}

func validateRepositorySnapshotMembership(
	tx *gorm.DB,
	repositoryID uint64,
	snapshotID uint64,
	items []model.RepositorySyncItem,
) error {
	expected := make(map[string]struct{}, len(items))
	for _, item := range items {
		if item.ItemType != "packageVersion" || item.ValidationStatus != RepositorySyncItemVerified {
			return repositorySyncError("REPOSITORY_SNAPSHOT_MEMBERSHIP_INVALID", item.ItemKey, ErrRepositorySyncIncomplete)
		}
		verified, err := DecodeVerifiedRepositorySyncCandidate(item.CandidateJSON)
		if err != nil {
			return repositorySyncError("REPOSITORY_SNAPSHOT_MEMBERSHIP_INVALID", item.ItemKey, err)
		}
		identity := repositorySnapshotIdentity(
			repositoryID,
			verified.Candidate.Package.PackageKey,
			verified.Candidate.Package.SourceName,
			verified.Candidate.Version.Version,
			verified.Candidate.Version.ArtifactDigest,
		)
		if _, duplicate := expected[identity]; duplicate {
			return repositorySyncError("REPOSITORY_SNAPSHOT_MEMBERSHIP_INVALID", item.ItemKey, ErrRepositorySyncIncomplete)
		}
		expected[identity] = struct{}{}
	}

	var members []repositorySnapshotMemberIdentity
	if err := tx.Table("k8s_addon_repository_snapshot_versions AS membership").
		Select("membership.package_version_id, p.repository_id, p.package_key, p.source_name, pv.version, pv.artifact_digest").
		Joins("JOIN k8s_addon_package_versions AS pv ON pv.id = membership.package_version_id").
		Joins("JOIN k8s_addon_packages AS p ON p.id = pv.package_id").
		Where("membership.snapshot_id = ?", snapshotID).
		Scan(&members).Error; err != nil {
		return err
	}
	if len(members) != len(expected) {
		return repositorySyncError("REPOSITORY_SNAPSHOT_MEMBERSHIP_INVALID", "", ErrRepositorySyncIncomplete)
	}
	seenVersionIDs := make(map[uint64]struct{}, len(members))
	for _, member := range members {
		if member.PackageVersionID == 0 {
			return repositorySyncError("REPOSITORY_SNAPSHOT_MEMBERSHIP_INVALID", "", ErrRepositorySyncIncomplete)
		}
		if _, duplicate := seenVersionIDs[member.PackageVersionID]; duplicate {
			return repositorySyncError("REPOSITORY_SNAPSHOT_MEMBERSHIP_INVALID", "", ErrRepositorySyncIncomplete)
		}
		seenVersionIDs[member.PackageVersionID] = struct{}{}
		identity := repositorySnapshotIdentity(
			member.RepositoryID,
			member.PackageKey,
			member.SourceName,
			member.Version,
			member.ArtifactDigest,
		)
		if _, found := expected[identity]; !found {
			return repositorySyncError("REPOSITORY_SNAPSHOT_MEMBERSHIP_INVALID", "", ErrRepositorySyncIncomplete)
		}
	}
	return nil
}

func repositorySnapshotIdentity(repositoryID uint64, packageKey, sourceName, version, artifactDigest string) string {
	return strconv.FormatUint(repositoryID, 10) + "\x00" + packageKey + "\x00" + sourceName + "\x00" + version + "\x00" + artifactDigest
}

func lockRepositorySyncItem(
	tx *gorm.DB,
	snapshotID uint64,
	itemID uint64,
) (model.RepositorySyncSnapshot, model.RepositorySyncItem, error) {
	var snapshot model.RepositorySyncSnapshot
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ?", snapshotID).Take(&snapshot).Error; err != nil {
		return model.RepositorySyncSnapshot{}, model.RepositorySyncItem{}, err
	}
	var item model.RepositorySyncItem
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ? AND snapshot_id = ?", itemID, snapshotID).Take(&item).Error; err != nil {
		return model.RepositorySyncSnapshot{}, model.RepositorySyncItem{}, err
	}
	return snapshot, item, nil
}

func validateIdempotentRepositoryStage(
	repository model.Repository,
	snapshot model.RepositorySyncSnapshot,
	items []model.RepositorySyncItem,
	input RepositorySyncStageInput,
) error {
	if snapshot.RepositoryID != repository.ID || snapshot.IndexDigest == nil ||
		*snapshot.IndexDigest != input.IndexDigest || snapshot.Generation <= input.ExpectedGeneration {
		return repositorySyncError("REPOSITORY_SYNC_IDEMPOTENCY_CONFLICT", "", ErrRepositorySyncIdempotencyConflict)
	}
	switch snapshot.Status {
	case RepositorySyncSnapshotActive:
		if repository.ActiveSyncSnapshotID == nil || *repository.ActiveSyncSnapshotID != snapshot.ID ||
			repository.SyncGeneration != snapshot.Generation {
			return repositorySyncError("REPOSITORY_SYNC_ACTIVE_POINTER_INVALID", "", ErrRepositorySyncGenerationConflict)
		}
	case RepositorySyncSnapshotStaging:
		if repository.SyncGeneration != input.ExpectedGeneration {
			return repositorySyncError("REPOSITORY_SYNC_GENERATION_CONFLICT", "", ErrRepositorySyncGenerationConflict)
		}
	case RepositorySyncSnapshotFailed:
		if repository.ActiveSyncSnapshotID != nil && *repository.ActiveSyncSnapshotID == snapshot.ID {
			return repositorySyncError("REPOSITORY_SYNC_ACTIVE_POINTER_INVALID", "", ErrRepositorySyncGenerationConflict)
		}
	default:
		return repositorySyncError("REPOSITORY_SYNC_INVALID_SNAPSHOT_STATE", "", ErrRepositorySyncIncomplete)
	}

	if len(items) != len(input.Items) {
		return repositorySyncError("REPOSITORY_SYNC_IDEMPOTENCY_CONFLICT", "", ErrRepositorySyncIdempotencyConflict)
	}
	expected := make(map[string]RepositorySyncCandidate, len(input.Items))
	for _, staged := range input.Items {
		candidate, err := decodeRepositorySyncCandidate(staged.CandidateJSON)
		if err != nil {
			return repositorySyncError("REPOSITORY_SYNC_STAGING_INVALID", staged.ItemKey, err)
		}
		if staged.ItemKey != candidate.ItemKey {
			return repositorySyncError("REPOSITORY_SYNC_IDEMPOTENCY_CONFLICT", staged.ItemKey, ErrRepositorySyncIdempotencyConflict)
		}
		if _, duplicate := expected[staged.ItemKey]; duplicate {
			return repositorySyncError("REPOSITORY_SYNC_IDEMPOTENCY_CONFLICT", staged.ItemKey, ErrRepositorySyncIdempotencyConflict)
		}
		expected[staged.ItemKey] = candidate
	}
	for _, item := range items {
		candidate, found := expected[item.ItemKey]
		if !found || item.ItemType != "packageVersion" {
			return repositorySyncError("REPOSITORY_SYNC_IDEMPOTENCY_CONFLICT", item.ItemKey, ErrRepositorySyncIdempotencyConflict)
		}
		var persisted RepositorySyncCandidate
		var err error
		switch item.ValidationStatus {
		case RepositorySyncItemPending, RepositorySyncItemRejected:
			persisted, err = decodeRepositorySyncCandidate(item.CandidateJSON)
		case RepositorySyncItemVerified:
			var verified VerifiedRepositorySyncCandidate
			verified, err = DecodeVerifiedRepositorySyncCandidate(item.CandidateJSON)
			persisted = verified.Candidate
		default:
			err = ErrRepositorySyncIncomplete
		}
		if err != nil || !sameRepositorySyncCandidate(persisted, candidate) {
			return repositorySyncError("REPOSITORY_SYNC_IDEMPOTENCY_CONFLICT", item.ItemKey, ErrRepositorySyncIdempotencyConflict)
		}
	}
	return nil
}

func decodeRepositorySyncCandidate(raw string) (RepositorySyncCandidate, error) {
	var candidate RepositorySyncCandidate
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&candidate); err != nil {
		return RepositorySyncCandidate{}, ErrRepositorySyncIncomplete
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return RepositorySyncCandidate{}, ErrRepositorySyncIncomplete
	}
	return normalizeRepositorySyncCandidate(candidate)
}

func sameRepositorySyncCandidate(left, right RepositorySyncCandidate) bool {
	leftJSON, leftErr := json.Marshal(left)
	rightJSON, rightErr := json.Marshal(right)
	return leftErr == nil && rightErr == nil && bytes.Equal(leftJSON, rightJSON)
}

func ensureConsistentRepositoryPackageMetadata(items []VerifiedRepositorySyncCandidate) error {
	if len(items) == 0 {
		return repositorySyncError("REPOSITORY_SYNC_INCOMPLETE", "", ErrRepositorySyncIncomplete)
	}
	expected := items[0].Candidate.Package
	for _, item := range items[1:] {
		left, leftErr := json.Marshal(expected)
		right, rightErr := json.Marshal(item.Candidate.Package)
		if leftErr != nil || rightErr != nil || !bytes.Equal(left, right) {
			return repositorySyncError(
				"REPOSITORY_PACKAGE_METADATA_CONFLICT",
				item.Candidate.ItemKey,
				ErrRepositorySyncIdempotencyConflict,
			)
		}
	}
	return nil
}
