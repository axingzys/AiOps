package service

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

type repositorySupplyChainVerifierFunc func(
	context.Context,
	RepositorySupplyChainInput,
) (RepositorySupplyChainVerification, error)

func (f repositorySupplyChainVerifierFunc) Verify(
	ctx context.Context,
	input RepositorySupplyChainInput,
) (RepositorySupplyChainVerification, error) {
	return f(ctx, input)
}

type repositorySyncStoreStub struct {
	stageFn            func(RepositorySyncStageInput) (RepositorySyncStageState, error)
	activateFn         func(RepositorySyncActivationInput) (RepositorySyncActivationState, error)
	stageInputs        []RepositorySyncStageInput
	verifiedItemIDs    []uint64
	verifiedCandidates map[uint64]string
	rejectedItemIDs    []uint64
	rejectedFailures   []RepositorySyncFailure
	failedSnapshotIDs  []uint64
	failureGenerations []uint64
	snapshotFailures   []RepositorySyncFailure
	activateInputs     []RepositorySyncActivationInput
}

func (s *repositorySyncStoreStub) Stage(
	_ context.Context,
	input RepositorySyncStageInput,
) (RepositorySyncStageState, error) {
	s.stageInputs = append(s.stageInputs, input)
	if s.stageFn == nil {
		return RepositorySyncStageState{}, errors.New("unexpected Stage call")
	}
	return s.stageFn(input)
}

func (s *repositorySyncStoreStub) MarkItemVerified(
	_ context.Context,
	_ uint64,
	itemID uint64,
	candidateJSON string,
) error {
	s.verifiedItemIDs = append(s.verifiedItemIDs, itemID)
	if s.verifiedCandidates == nil {
		s.verifiedCandidates = make(map[uint64]string)
	}
	s.verifiedCandidates[itemID] = candidateJSON
	return nil
}

func (s *repositorySyncStoreStub) MarkItemRejected(
	_ context.Context,
	_ uint64,
	itemID uint64,
	failure RepositorySyncFailure,
) error {
	s.rejectedItemIDs = append(s.rejectedItemIDs, itemID)
	s.rejectedFailures = append(s.rejectedFailures, failure)
	return nil
}

func (s *repositorySyncStoreStub) FailSnapshot(
	_ context.Context,
	snapshotID uint64,
	expectedGeneration uint64,
	failure RepositorySyncFailure,
	_ time.Time,
) error {
	s.failedSnapshotIDs = append(s.failedSnapshotIDs, snapshotID)
	s.failureGenerations = append(s.failureGenerations, expectedGeneration)
	s.snapshotFailures = append(s.snapshotFailures, failure)
	return nil
}

func (s *repositorySyncStoreStub) Activate(
	_ context.Context,
	input RepositorySyncActivationInput,
) (RepositorySyncActivationState, error) {
	s.activateInputs = append(s.activateInputs, input)
	if s.activateFn == nil {
		return RepositorySyncActivationState{}, errors.New("unexpected Activate call")
	}
	return s.activateFn(input)
}

func TestCapabilityRepositorySyncFailsClosedWithoutVerifier(t *testing.T) {
	store := &repositorySyncStoreStub{}
	service := NewCapabilityRepositorySyncService(store, nil)

	_, err := service.Sync(context.Background(), validRepositorySyncRequest(validRepositorySyncCandidate("1.0.0", 'a')))
	if !errors.Is(err, ErrRepositoryVerifierUnavailable) {
		t.Fatalf("Sync error = %v, want verifier unavailable", err)
	}
	if len(store.stageInputs) != 0 {
		t.Fatal("fail-closed verifier gate must run before creating staging data")
	}
}

func TestCapabilityRepositorySyncVerifiesCompleteSetBeforeActivation(t *testing.T) {
	request := validRepositorySyncRequest(
		validRepositorySyncCandidate("2.0.0", 'b'),
		validRepositorySyncCandidate("1.0.0", 'a'),
	)
	oldActive := uint64(41)
	verifiedOrder := make([]string, 0, 2)
	store := &repositorySyncStoreStub{}
	store.stageFn = func(input RepositorySyncStageInput) (RepositorySyncStageState, error) {
		return stagedRepositorySyncState(input, &oldActive, RepositorySyncSnapshotStaging, true), nil
	}
	store.activateFn = func(input RepositorySyncActivationInput) (RepositorySyncActivationState, error) {
		if len(store.verifiedItemIDs) != len(request.Candidates) {
			t.Fatalf("activation happened after %d verified items, want %d", len(store.verifiedItemIDs), len(request.Candidates))
		}
		if oldActive != 41 {
			t.Fatalf("old active pointer changed before activation transaction: %d", oldActive)
		}
		oldActive = input.SnapshotID
		return RepositorySyncActivationState{
			Snapshot: model.RepositorySyncSnapshot{
				CapabilityV2Identity: model.CapabilityV2Identity{ID: input.SnapshotID, UID: store.stageInputs[0].SnapshotUID},
				Generation:           request.ExpectedGeneration + 1,
				Status:               RepositorySyncSnapshotActive,
			},
			Active: true,
		}, nil
	}
	verifier := repositorySupplyChainVerifierFunc(func(
		_ context.Context,
		input RepositorySupplyChainInput,
	) (RepositorySupplyChainVerification, error) {
		verifiedOrder = append(verifiedOrder, input.Candidate.Version.Version)
		return validSupplyChainVerification(input.Candidate), nil
	})
	service := newDeterministicRepositorySyncService(store, verifier)

	result, err := service.Sync(context.Background(), request)
	if err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if !result.Active || result.Status != RepositorySyncSnapshotActive || result.Idempotent {
		t.Fatalf("unexpected result: %#v", result)
	}
	if len(store.stageInputs) != 1 || len(store.activateInputs) != 1 || len(store.failedSnapshotIDs) != 0 {
		t.Fatalf("unexpected store calls: stage=%d activate=%d fail=%d", len(store.stageInputs), len(store.activateInputs), len(store.failedSnapshotIDs))
	}
	for _, staged := range store.stageInputs[0].Items {
		var candidate RepositorySyncCandidate
		if err := json.Unmarshal([]byte(staged.CandidateJSON), &candidate); err != nil {
			t.Fatalf("decode staged candidate metadata: %v", err)
		}
		if staged.PackageSourceName != candidate.Package.SourceName ||
			staged.Version != candidate.Version.Version ||
			staged.ArtifactRef != candidate.Version.ArtifactRef ||
			staged.ArtifactDigest != candidate.Version.ArtifactDigest {
			t.Fatalf("staged search identity does not match immutable candidate: staged=%#v candidate=%#v", staged, candidate)
		}
	}
	if got := strings.Join(verifiedOrder, ","); got != "1.0.0,2.0.0" {
		t.Fatalf("verification order = %q, want deterministic candidate order", got)
	}
	if len(store.verifiedCandidates) != 2 {
		t.Fatalf("persisted verified items = %d, want 2", len(store.verifiedCandidates))
	}
	for itemID, raw := range store.verifiedCandidates {
		if _, err := DecodeVerifiedRepositorySyncCandidate(raw); err != nil {
			t.Fatalf("verified item %d is not independently valid: %v", itemID, err)
		}
	}
}

func TestCapabilityRepositorySyncVerificationFailureKeepsOldActivePointer(t *testing.T) {
	request := validRepositorySyncRequest(validRepositorySyncCandidate("1.0.0", 'a'))
	oldActive := uint64(77)
	store := &repositorySyncStoreStub{}
	store.stageFn = func(input RepositorySyncStageInput) (RepositorySyncStageState, error) {
		return stagedRepositorySyncState(input, &oldActive, RepositorySyncSnapshotStaging, true), nil
	}
	verifier := repositorySupplyChainVerifierFunc(func(
		context.Context,
		RepositorySupplyChainInput,
	) (RepositorySupplyChainVerification, error) {
		return RepositorySupplyChainVerification{}, errors.New("registry token=do-not-persist")
	})
	service := newDeterministicRepositorySyncService(store, verifier)

	_, err := service.Sync(context.Background(), request)
	if !errors.Is(err, ErrRepositorySupplyChainRejected) {
		t.Fatalf("Sync error = %v, want supply-chain rejection", err)
	}
	if oldActive != 77 || len(store.activateInputs) != 0 {
		t.Fatalf("failed verification moved or attempted active pointer: active=%d activate=%d", oldActive, len(store.activateInputs))
	}
	if len(store.rejectedFailures) != 1 || len(store.snapshotFailures) != 1 {
		t.Fatalf("rejected/failure calls = %d/%d, want 1/1", len(store.rejectedFailures), len(store.snapshotFailures))
	}
	for _, failure := range append(store.rejectedFailures, store.snapshotFailures...) {
		if strings.Contains(failure.Message, "token=") || failure.Message != "供应链验证未通过" {
			t.Fatalf("unsafe failure persisted: %#v", failure)
		}
	}
	if strings.Contains(err.Error(), "do-not-persist") {
		t.Fatalf("verifier detail leaked through public error: %v", err)
	}
}

func TestCapabilityRepositorySyncRejectsObservedDigestMismatch(t *testing.T) {
	request := validRepositorySyncRequest(validRepositorySyncCandidate("1.0.0", 'a'))
	oldActive := uint64(12)
	store := &repositorySyncStoreStub{}
	store.stageFn = func(input RepositorySyncStageInput) (RepositorySyncStageState, error) {
		return stagedRepositorySyncState(input, &oldActive, RepositorySyncSnapshotStaging, true), nil
	}
	verifier := repositorySupplyChainVerifierFunc(func(
		_ context.Context,
		input RepositorySupplyChainInput,
	) (RepositorySupplyChainVerification, error) {
		result := validSupplyChainVerification(input.Candidate)
		result.ObservedDigest = strings.Repeat("f", 64)
		return result, nil
	})
	service := newDeterministicRepositorySyncService(store, verifier)

	_, err := service.Sync(context.Background(), request)
	if !errors.Is(err, ErrRepositoryDigestConflict) {
		t.Fatalf("Sync error = %v, want digest conflict", err)
	}
	var syncErr *CapabilityRepositorySyncError
	if !errors.As(err, &syncErr) || syncErr.Code != "ARTIFACT_DIGEST_MISMATCH" {
		t.Fatalf("digest mismatch code = %#v", syncErr)
	}
	if oldActive != 12 || len(store.activateInputs) != 0 || len(store.rejectedFailures) != 1 {
		t.Fatalf("digest mismatch was not rejected before activation")
	}
}

func TestCapabilityRepositorySyncActivationFailureKeepsOldActivePointer(t *testing.T) {
	request := validRepositorySyncRequest(validRepositorySyncCandidate("1.0.0", 'a'))
	oldActive := uint64(55)
	store := &repositorySyncStoreStub{}
	store.stageFn = func(input RepositorySyncStageInput) (RepositorySyncStageState, error) {
		return stagedRepositorySyncState(input, &oldActive, RepositorySyncSnapshotStaging, true), nil
	}
	store.activateFn = func(RepositorySyncActivationInput) (RepositorySyncActivationState, error) {
		// A real GORM transaction rolls materialization back with this error. The
		// pointer deliberately remains the pre-transaction value here.
		return RepositorySyncActivationState{}, errors.New("commit failed")
	}
	verifier := repositorySupplyChainVerifierFunc(func(
		_ context.Context,
		input RepositorySupplyChainInput,
	) (RepositorySupplyChainVerification, error) {
		return validSupplyChainVerification(input.Candidate), nil
	})
	service := newDeterministicRepositorySyncService(store, verifier)

	_, err := service.Sync(context.Background(), request)
	if err == nil || oldActive != 55 {
		t.Fatalf("activation failure = %v, active pointer = %d", err, oldActive)
	}
	if len(store.snapshotFailures) != 1 || store.snapshotFailures[0].Code != "REPOSITORY_SYNC_ACTIVATION_FAILED" {
		t.Fatalf("activation failure was not persisted generically: %#v", store.snapshotFailures)
	}
}

func TestCapabilityRepositorySyncActiveSourceOperationIsIdempotent(t *testing.T) {
	request := validRepositorySyncRequest(validRepositorySyncCandidate("1.0.0", 'a'))
	verifyCalls := 0
	store := &repositorySyncStoreStub{}
	store.stageFn = func(input RepositorySyncStageInput) (RepositorySyncStageState, error) {
		activeID := uint64(200)
		state := stagedRepositorySyncState(input, &activeID, RepositorySyncSnapshotActive, false)
		state.Snapshot.ID = activeID
		state.Repository.ActiveSyncSnapshotID = &activeID
		state.Repository.SyncGeneration = state.Snapshot.Generation
		return state, nil
	}
	verifier := repositorySupplyChainVerifierFunc(func(
		context.Context,
		RepositorySupplyChainInput,
	) (RepositorySupplyChainVerification, error) {
		verifyCalls++
		return RepositorySupplyChainVerification{}, nil
	})
	service := newDeterministicRepositorySyncService(store, verifier)

	result, err := service.Sync(context.Background(), request)
	if err != nil {
		t.Fatalf("idempotent Sync: %v", err)
	}
	if !result.Active || !result.Idempotent || verifyCalls != 0 || len(store.activateInputs) != 0 {
		t.Fatalf("active source operation was replayed: result=%#v verify=%d activate=%d", result, verifyCalls, len(store.activateInputs))
	}
}

func TestCapabilityRepositorySyncGenerationConflictStopsBeforeVerification(t *testing.T) {
	request := validRepositorySyncRequest(validRepositorySyncCandidate("1.0.0", 'a'))
	verifyCalls := 0
	store := &repositorySyncStoreStub{stageFn: func(RepositorySyncStageInput) (RepositorySyncStageState, error) {
		return RepositorySyncStageState{}, repositorySyncError(
			"REPOSITORY_SYNC_GENERATION_CONFLICT", "", ErrRepositorySyncGenerationConflict,
		)
	}}
	verifier := repositorySupplyChainVerifierFunc(func(
		context.Context,
		RepositorySupplyChainInput,
	) (RepositorySupplyChainVerification, error) {
		verifyCalls++
		return RepositorySupplyChainVerification{}, nil
	})
	service := newDeterministicRepositorySyncService(store, verifier)

	_, err := service.Sync(context.Background(), request)
	if !errors.Is(err, ErrRepositorySyncGenerationConflict) || verifyCalls != 0 {
		t.Fatalf("generation conflict = %v, verifier calls = %d", err, verifyCalls)
	}
}

func TestCapabilityRepositorySyncRejectedStageHealsSnapshotState(t *testing.T) {
	request := validRepositorySyncRequest(validRepositorySyncCandidate("1.0.0", 'a'))
	store := &repositorySyncStoreStub{}
	store.stageFn = func(input RepositorySyncStageInput) (RepositorySyncStageState, error) {
		state := stagedRepositorySyncState(input, nil, RepositorySyncSnapshotStaging, false)
		state.Items[0].ValidationStatus = RepositorySyncItemRejected
		reason := "SIGNATURE_REJECTED"
		state.Items[0].ReasonCode = &reason
		return state, nil
	}
	service := newDeterministicRepositorySyncService(store, repositorySupplyChainVerifierFunc(func(
		context.Context,
		RepositorySupplyChainInput,
	) (RepositorySupplyChainVerification, error) {
		t.Fatal("rejected staging item must not be verified again")
		return RepositorySupplyChainVerification{}, nil
	}))

	_, err := service.Sync(context.Background(), request)
	if !errors.Is(err, ErrRepositorySupplyChainRejected) || len(store.snapshotFailures) != 1 {
		t.Fatalf("rejected stage was not finalized: err=%v failures=%#v", err, store.snapshotFailures)
	}
	if store.snapshotFailures[0].Code != "SIGNATURE_REJECTED" {
		t.Fatalf("failure code = %q", store.snapshotFailures[0].Code)
	}
}

func TestDecodeVerifiedRepositorySyncCandidateRejectsTrailingOrFutureData(t *testing.T) {
	candidate := validRepositorySyncCandidate("1.0.0", 'a')
	normalized, err := normalizeRepositorySyncCandidate(candidate)
	if err != nil {
		t.Fatal(err)
	}
	verified := VerifiedRepositorySyncCandidate{
		Candidate:    normalized,
		Verification: validSupplyChainVerification(normalized),
		Materialization: RepositorySyncMaterializationUIDs{
			PackageUID: "01ARZ3NDEKTSV4RRFFQ69G5FA1", VersionUID: "01ARZ3NDEKTSV4RRFFQ69G5FA2",
			ArtifactUID: "01ARZ3NDEKTSV4RRFFQ69G5FA3", ObservationUID: "01ARZ3NDEKTSV4RRFFQ69G5FA4",
		},
	}
	raw, err := json.Marshal(verified)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeVerifiedRepositorySyncCandidate(string(raw)); err != nil {
		t.Fatalf("valid persisted candidate: %v", err)
	}
	if _, err := DecodeVerifiedRepositorySyncCandidate(string(raw) + `{}`); err == nil {
		t.Fatal("trailing JSON was accepted")
	}
	withFutureField := strings.TrimSuffix(string(raw), "}") + `,"future":true}`
	if _, err := DecodeVerifiedRepositorySyncCandidate(withFutureField); err == nil {
		t.Fatal("unknown persisted field was accepted")
	}
}

func TestValidateIdempotentRepositoryStageComparesSemanticCandidate(t *testing.T) {
	request := validRepositorySyncRequest(validRepositorySyncCandidate("1.0.0", 'a'))
	normalized, err := normalizeRepositorySyncRequest(request)
	if err != nil {
		t.Fatal(err)
	}
	candidateJSON, _ := json.Marshal(normalized.Candidates[0])
	input := RepositorySyncStageInput{
		RepositoryUID: normalized.RepositoryUID, SourceOperationUID: normalized.SourceOperationUID,
		ExpectedGeneration: normalized.ExpectedGeneration, IndexDigest: normalized.IndexDigest,
		Items: []RepositorySyncStagedItem{{ItemKey: normalized.Candidates[0].ItemKey, CandidateJSON: string(candidateJSON)}},
	}
	verified := VerifiedRepositorySyncCandidate{
		Candidate:    normalized.Candidates[0],
		Verification: validSupplyChainVerification(normalized.Candidates[0]),
		Materialization: RepositorySyncMaterializationUIDs{
			PackageUID: "01ARZ3NDEKTSV4RRFFQ69G5FB1", VersionUID: "01ARZ3NDEKTSV4RRFFQ69G5FB2",
			ArtifactUID: "01ARZ3NDEKTSV4RRFFQ69G5FB3", ObservationUID: "01ARZ3NDEKTSV4RRFFQ69G5FB4",
		},
	}
	verifiedJSON, _ := json.Marshal(verified)
	snapshotID := uint64(80)
	snapshotGeneration := normalized.ExpectedGeneration + 3
	repository := model.Repository{
		CapabilityV2Identity: model.CapabilityV2Identity{ID: 10, UID: normalized.RepositoryUID},
		SyncGeneration:       snapshotGeneration, ActiveSyncSnapshotID: &snapshotID,
	}
	indexDigest := normalized.IndexDigest
	snapshot := model.RepositorySyncSnapshot{
		CapabilityV2Identity: model.CapabilityV2Identity{ID: snapshotID},
		RepositoryID:         10, Generation: snapshotGeneration, Status: RepositorySyncSnapshotActive,
		IndexDigest: &indexDigest,
	}
	items := []model.RepositorySyncItem{{
		CapabilityV2Identity: model.CapabilityV2Identity{ID: 91}, SnapshotID: snapshotID,
		ItemKey: normalized.Candidates[0].ItemKey, ItemType: "packageVersion",
		CandidateJSON: string(verifiedJSON), ValidationStatus: RepositorySyncItemVerified,
	}}
	if err := validateIdempotentRepositoryStage(repository, snapshot, items, input); err != nil {
		t.Fatalf("semantic idempotent retry rejected: %v", err)
	}
	input.Items[0].CandidateJSON = strings.Replace(input.Items[0].CandidateJSON, "Loki", "Different", 1)
	if err := validateIdempotentRepositoryStage(repository, snapshot, items, input); !errors.Is(err, ErrRepositorySyncIdempotencyConflict) {
		t.Fatalf("changed source operation payload error = %v", err)
	}
}

func validRepositorySyncRequest(candidates ...RepositorySyncCandidate) RepositorySyncRequest {
	return RepositorySyncRequest{
		RepositoryUID:      "01ARZ3NDEKTSV4RRFFQ69G5FAV",
		SourceOperationUID: "01ARZ3NDEKTSV4RRFFQ69G5FAW",
		ExpectedGeneration: 7,
		IndexDigest:        strings.Repeat("d", 64),
		Candidates:         candidates,
	}
}

func validRepositorySyncCandidate(version string, digestCharacter byte) RepositorySyncCandidate {
	valuesSchema := json.RawMessage(`{"type":"object"}`)
	uiSchema := json.RawMessage(`{"order":[]}`)
	return RepositorySyncCandidate{
		ItemKey: "loki@" + version,
		Package: RepositorySyncPackageCandidate{
			PackageKey: "logging-loki", SourceName: "loki", DisplayName: "Loki",
			Description: "集中式日志套件", Category: "logging",
			PackageKind: model.CapabilityCatalogKindSuite, DeliveryType: "helm",
			MaintainersJSON: json.RawMessage(`[]`), LifecycleStatus: model.PackageLifecycleStatusActive,
			RiskLevel: "Medium",
		},
		Version: RepositorySyncVersionCandidate{
			Version: version, ArtifactRef: "oci://registry.example.test/loki/" + version,
			ArtifactDigest:    strings.Repeat(string(digestCharacter), 64),
			ChartMetadataJSON: json.RawMessage(`{}`), ValuesSchemaJSON: valuesSchema,
			ValuesSchemaDigest: digestJSON(valuesSchema), UISchemaJSON: uiSchema,
			UISchemaDigest: digestJSON(uiSchema), DependenciesJSON: json.RawMessage(`[]`),
			ImagesJSON: json.RawMessage(`[]`), CRDsJSON: json.RawMessage(`[]`),
			Status: model.PackageLifecycleStatusActive,
		},
	}
}

func validSupplyChainVerification(candidate RepositorySyncCandidate) RepositorySupplyChainVerification {
	return RepositorySupplyChainVerification{
		Verified: true, ObservedDigest: candidate.Version.ArtifactDigest,
		ArtifactMediaType: "application/vnd.cncf.helm.chart.content.v1.tar+gzip",
		ArtifactSize:      2048, ArtifactStorageRef: "oci://registry.internal.test/opshub/loki@sha256:" + candidate.Version.ArtifactDigest,
		VerifiedAt: time.Date(2026, 9, 5, 12, 0, 0, 0, time.UTC), SignatureStatus: "Verified",
		SecuritySummaryJSON:  json.RawMessage(`{"critical":0}`),
		EvidenceRedactedJSON: json.RawMessage(`{"provenance":"verified"}`),
	}
}

func stagedRepositorySyncState(
	input RepositorySyncStageInput,
	activeSnapshotID *uint64,
	status string,
	created bool,
) RepositorySyncStageState {
	indexDigest := input.IndexDigest
	snapshot := model.RepositorySyncSnapshot{
		CapabilityV2Identity: model.CapabilityV2Identity{ID: 100, UID: input.SnapshotUID},
		RepositoryID:         10, Generation: input.ExpectedGeneration + 1, Status: status,
		IndexDigest: &indexDigest, CreatedAt: input.CreatedAt,
	}
	repository := model.Repository{
		CapabilityV2Identity: model.CapabilityV2Identity{ID: 10, UID: input.RepositoryUID},
		RepositoryKey:        "official", RepositoryType: model.RepositoryTypeHelmOCI,
		URL: "oci://registry.example.test/catalog", TrustPolicyJSON: `{}`, Enabled: true,
		SyncGeneration: input.ExpectedGeneration, ActiveSyncSnapshotID: activeSnapshotID,
	}
	items := make([]model.RepositorySyncItem, 0, len(input.Items))
	for index, candidate := range input.Items {
		items = append(items, model.RepositorySyncItem{
			CapabilityV2Identity: model.CapabilityV2Identity{ID: uint64(1000 + index), UID: candidate.UID},
			SnapshotID:           snapshot.ID, ItemKey: candidate.ItemKey, ItemType: "packageVersion",
			CandidateJSON: candidate.CandidateJSON, ValidationStatus: RepositorySyncItemPending,
			CreatedAt: input.CreatedAt,
		})
	}
	return RepositorySyncStageState{Repository: repository, Snapshot: snapshot, Items: items, Created: created}
}

func newDeterministicRepositorySyncService(
	store CapabilityRepositorySyncStore,
	verifier RepositorySupplyChainVerifier,
) *CapabilityRepositorySyncService {
	service := NewCapabilityRepositorySyncService(store, verifier)
	now := time.Date(2026, 9, 5, 12, 0, 0, 0, time.UTC)
	service.now = func() time.Time { return now }
	sequence := 0
	service.newUID = func() (string, error) {
		sequence++
		return capability.DeterministicUID(now.Add(time.Duration(sequence)*time.Millisecond), "repository-sync-test", strconv.Itoa(sequence)), nil
	}
	return service
}
