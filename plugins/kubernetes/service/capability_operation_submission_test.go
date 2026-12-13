// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/lifecycle"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

const (
	capabilityOperationSubmissionTestUID        = "01ARZ3NDEKTSV4RRFFQ69G5FAV"
	capabilityOperationSubmissionPlannedTestUID = "01ARZ3NDEKTSV4RRFFQ69G5FAW"
	capabilityOperationSubmissionRevisionUID    = "01ARZ3NDEKTSV4RRFFQ69G5FAX"
	capabilityOperationSubmissionRollbackUID    = "01ARZ3NDEKTSV4RRFFQ69G5FAY"
)

func TestCapabilityOperationSubmissionFailsClosedForMissingAndUnlistedKindGate(t *testing.T) {
	for name, gate := range map[string]CapabilityOperationSubmissionGate{
		"missing":  nil,
		"unlisted": NewStaticKindCapabilityOperationSubmissionGate(CapabilityOperationSubmissionTarget{ClusterID: 999, PackageKey: "opshub-logging"}),
	} {
		t.Run(name, func(t *testing.T) {
			store := newCapabilityOperationSubmissionMemoryStore()
			service := newCapabilityOperationSubmissionServiceForTest(
				&capabilityOperationSubmissionBindingStub{binding: capabilityOperationSubmissionTestBinding()}, store, gate,
			)
			_, err := service.Submit(context.Background(), capabilityOperationSubmissionTestInstallRequest())
			if !errors.Is(err, ErrCapabilityOperationSubmissionDisabled) {
				t.Fatalf("Submit error = %v, want disabled", err)
			}
			if store.transactions != 0 {
				t.Fatalf("denied real/unlisted target opened %d write transactions", store.transactions)
			}
		})
	}
}

func TestCapabilityOperationSubmissionDerivesExecutorAndAtomicallyQueuesInstall(t *testing.T) {
	store := newCapabilityOperationSubmissionMemoryStore()
	service := capabilityOperationSubmissionTestService(store)
	request := capabilityOperationSubmissionTestInstallRequest()

	result, err := service.Submit(context.Background(), request)
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if result.SchemaVersion != capability.SchemaVersion || result.OperationID == "" || result.InstallationID == "" || result.Replayed {
		t.Fatalf("unexpected result: %+v", result)
	}
	if result.InstallationID != capabilityOperationSubmissionPlannedTestUID ||
		store.tx.installations[0].UID != capabilityOperationSubmissionPlannedTestUID ||
		store.tx.operations[0].TargetUID != capabilityOperationSubmissionPlannedTestUID {
		t.Fatalf("server-planned installation UID was not preserved: result=%+v installation=%+v operation=%+v", result, store.tx.installations[0], store.tx.operations[0])
	}
	if len(store.tx.operations) != 1 || len(store.tx.installations) != 1 || len(store.tx.events) != 1 || len(store.tx.outboxes) != 1 {
		t.Fatalf("atomic records missing: installations=%d operations=%d events=%d outboxes=%d", len(store.tx.installations), len(store.tx.operations), len(store.tx.events), len(store.tx.outboxes))
	}
	operation := store.tx.operations[0]
	if operation.Status != model.OperationStatusPending || operation.MaxAttempts != 3 || operation.Attempt != 0 || operation.OwnershipEpoch != 1 {
		t.Fatalf("unexpected operation defaults: %+v", operation)
	}
	if operation.ExecutorCredentialVersion == nil || *operation.ExecutorCredentialVersion != "kind-credential-v7" {
		t.Fatalf("executor credential version was not derived from receipt: %+v", operation.ExecutorCredentialVersion)
	}
	if !strings.Contains(operation.CommandJSONRedacted, `"executorRef":"kind-executor"`) || strings.Contains(operation.CommandJSONRedacted, "bearer") {
		t.Fatalf("unexpected redacted command: %s", operation.CommandJSONRedacted)
	}
	if store.tx.preflight.ConsumedOperationID == nil || *store.tx.preflight.ConsumedOperationID != operation.ID || store.tx.preflight.ConsumedAt == nil {
		t.Fatalf("preflight was not consumed by operation: %+v", store.tx.preflight)
	}
	if store.tx.events[0].Code != "OPERATION_QUEUED" || store.tx.events[0].Sequence != 1 || store.tx.outboxes[0].EventType != "OperationSubmitted" {
		t.Fatalf("initial event/outbox mismatch: event=%+v outbox=%+v", store.tx.events[0], store.tx.outboxes[0])
	}

	encoded, err := json.Marshal(request.Body)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"executor", "credential", "actor", "clusterId", "installationId", "idempotency"} {
		if strings.Contains(strings.ToLower(string(encoded)), strings.ToLower(forbidden)) {
			t.Fatalf("public body accepted server-owned field %q: %s", forbidden, encoded)
		}
	}
}

func TestCapabilityOperationSubmissionUsesGlobalDomainLockOrder(t *testing.T) {
	store := newCapabilityOperationSubmissionMemoryStore()
	_, err := capabilityOperationSubmissionTestService(store).Submit(context.Background(), capabilityOperationSubmissionTestInstallRequest())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"ownership", "idempotent-operation", "active-operation", "installation", "preflight", "package-version", "recovery-hold"}
	if !reflect.DeepEqual(store.tx.lockTrace, want) {
		t.Fatalf("lock order = %v, want %v", store.tx.lockTrace, want)
	}
}

func TestCapabilityOperationSubmissionIdempotentReplayAndConflicts(t *testing.T) {
	store := newCapabilityOperationSubmissionMemoryStore()
	service := capabilityOperationSubmissionTestService(store)
	request := capabilityOperationSubmissionTestInstallRequest()
	first, err := service.Submit(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.Submit(context.Background(), request)
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if !second.Replayed || second.OperationID != first.OperationID || second.InstallationID != capabilityOperationSubmissionPlannedTestUID || len(store.tx.operations) != 1 || len(store.tx.installations) != 1 {
		t.Fatalf("replay created another operation: first=%+v second=%+v operations=%d", first, second, len(store.tx.operations))
	}

	// Once another mutation has advanced the target, replaying an older key
	// must not combine the old Operation identity with a newer Installation
	// ETag. Callers must treat that key as stale and refresh current state.
	store.tx.installations[0].Generation++
	_, err = service.Submit(context.Background(), request)
	if !errors.Is(err, ErrCapabilityOperationSubmissionIdempotencyConflict) {
		t.Fatalf("replay after a later generation error = %v, want idempotency conflict", err)
	}
	store.tx.installations[0].Generation--

	conflict := request
	conflict.Body.RequestHash = strings.Repeat("2", 64)
	_, err = service.Submit(context.Background(), conflict)
	if !errors.Is(err, ErrCapabilityOperationSubmissionIdempotencyConflict) {
		t.Fatalf("different request under same actor/scope/key error = %v", err)
	}

	consumed := request
	consumed.IdempotencyKey = "install-request-0002"
	_, err = service.Submit(context.Background(), consumed)
	if !errors.Is(err, ErrCapabilityOperationSubmissionPreflightConsumed) {
		t.Fatalf("reuse consumed receipt error = %v", err)
	}
}

func TestCapabilityOperationSubmissionRejectsTamperedPlannedOwnershipBinding(t *testing.T) {
	tests := []struct {
		name    string
		command string
	}{
		{
			name:    "different valid installation UID",
			command: `{"action":"installation.install","releaseName":"loki","namespace":"logging","ownershipAnnotations":{"opshub.io/installation-uid":"01ARZ3NDEKTSV4RRFFQ69G5FAX","opshub.io/ownership-epoch":"1"},"executor":{"ref":"kind-executor","credentialVersion":"kind-credential-v7"}}`,
		},
		{
			name:    "different ownership epoch",
			command: `{"action":"installation.install","releaseName":"loki","namespace":"logging","ownershipAnnotations":{"opshub.io/installation-uid":"` + capabilityOperationSubmissionPlannedTestUID + `","opshub.io/ownership-epoch":"2"},"executor":{"ref":"kind-executor","credentialVersion":"kind-credential-v7"}}`,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := newCapabilityOperationSubmissionMemoryStore()
			store.tx.preflight.CanonicalCommandJSONRedacted = test.command
			_, err := capabilityOperationSubmissionTestService(store).Submit(context.Background(), capabilityOperationSubmissionTestInstallRequest())
			if !errors.Is(err, ErrCapabilityOperationSubmissionPreflightMismatch) {
				t.Fatalf("Submit error = %v", err)
			}
			if len(store.tx.installations) != 0 || len(store.tx.operations) != 0 || len(store.tx.ownership) != 0 {
				t.Fatalf("tampered binding leaked state: %+v", store.tx)
			}
		})
	}
}

func TestCapabilityOperationSubmissionRequiresRiskAcknowledgement(t *testing.T) {
	store := newCapabilityOperationSubmissionMemoryStore()
	service := capabilityOperationSubmissionTestService(store)
	request := capabilityOperationSubmissionTestInstallRequest()
	request.Body.RiskAcknowledgements = nil
	_, err := service.Submit(context.Background(), request)
	if !errors.Is(err, ErrCapabilityOperationSubmissionRiskApproval) {
		t.Fatalf("missing risk acknowledgement error = %v", err)
	}
	if len(store.tx.operations) != 0 {
		t.Fatal("risk rejection persisted an operation")
	}
}

func TestCapabilityOperationSubmissionCASOwnershipHoldAndSingleFlight(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*capabilityOperationSubmissionMemoryTx, *CapabilityOperationSubmissionRequest, *CapabilityPreflightExecutionBinding)
		want   error
	}{
		{
			name: "wrong etag",
			mutate: func(_ *capabilityOperationSubmissionMemoryTx, request *CapabilityOperationSubmissionRequest, _ *CapabilityPreflightExecutionBinding) {
				request.IfMatch = `"aaaaaaaaaaaaaaaa"`
			},
			want: ErrCapabilityOperationSubmissionPreconditionFailed,
		},
		{
			name: "generation changed",
			mutate: func(tx *capabilityOperationSubmissionMemoryTx, _ *CapabilityOperationSubmissionRequest, _ *CapabilityPreflightExecutionBinding) {
				tx.installations[0].Generation++
			},
			want: ErrCapabilityOperationSubmissionPreconditionFailed,
		},
		{
			name: "legacy owner",
			mutate: func(tx *capabilityOperationSubmissionMemoryTx, _ *CapabilityOperationSubmissionRequest, _ *CapabilityPreflightExecutionBinding) {
				for key, owner := range tx.ownership {
					owner.Owner = model.EngineOwnerLegacy
					tx.ownership[key] = owner
				}
			},
			want: ErrCapabilityOperationSubmissionOwnershipConflict,
		},
		{
			name: "recovery hold",
			mutate: func(tx *capabilityOperationSubmissionMemoryTx, _ *CapabilityOperationSubmissionRequest, _ *CapabilityPreflightExecutionBinding) {
				tx.holds[tx.installations[0].OwnershipKey] = model.RecoveryHold{ScopeKey: tx.installations[0].OwnershipKey, Status: model.RecoveryHoldStatusActive}
			},
			want: ErrCapabilityOperationSubmissionRecoveryHold,
		},
		{
			name: "active operation",
			mutate: func(tx *capabilityOperationSubmissionMemoryTx, _ *CapabilityOperationSubmissionRequest, _ *CapabilityPreflightExecutionBinding) {
				tx.operations = append(tx.operations, model.Operation{ScopeKey: tx.installations[0].OwnershipKey, Status: model.OperationStatusRunning})
			},
			want: ErrCapabilityOperationSubmissionInProgress,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store, request, binding := capabilityOperationSubmissionMutationFixture()
			test.mutate(store.tx, &request, &binding)
			service := newCapabilityOperationSubmissionServiceForTest(
				&capabilityOperationSubmissionBindingStub{binding: binding}, store,
				NewStaticKindCapabilityOperationSubmissionGate(CapabilityOperationSubmissionTarget{ClusterID: 20, PackageKey: "opshub-logging"}),
			)
			_, err := service.Submit(context.Background(), request)
			if !errors.Is(err, test.want) {
				t.Fatalf("Submit error = %v, want %v", err, test.want)
			}
			if len(store.tx.events) != 0 || len(store.tx.outboxes) != 0 {
				t.Fatal("rejected mutation persisted event/outbox")
			}
		})
	}
}

func TestCapabilityOperationSubmissionQueuesMutationAtNextGeneration(t *testing.T) {
	store, request, binding := capabilityOperationSubmissionMutationFixture()
	service := newCapabilityOperationSubmissionServiceForTest(
		&capabilityOperationSubmissionBindingStub{binding: binding}, store,
		NewStaticKindCapabilityOperationSubmissionGate(CapabilityOperationSubmissionTarget{ClusterID: 20, PackageKey: "opshub-logging"}),
	)
	result, err := service.Submit(context.Background(), request)
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if result.Status != model.OperationStatusPending || store.tx.installations[0].Generation != 5 || store.tx.operations[0].DesiredGeneration != 5 {
		t.Fatalf("mutation did not advance desired generation atomically: result=%+v installation=%+v operation=%+v", result, store.tx.installations[0], store.tx.operations[0])
	}
	if store.tx.operations[0].OwnershipEpoch != 5 {
		t.Fatalf("operation ownership epoch = %d, want 5", store.tx.operations[0].OwnershipEpoch)
	}
}

func TestCapabilityOperationSubmissionRejectsActorBindingAndSensitiveActionSpec(t *testing.T) {
	store := newCapabilityOperationSubmissionMemoryStore()
	binding := capabilityOperationSubmissionTestBinding()
	binding.ActorID = 8
	service := newCapabilityOperationSubmissionServiceForTest(
		&capabilityOperationSubmissionBindingStub{binding: binding}, store,
		NewStaticKindCapabilityOperationSubmissionGate(CapabilityOperationSubmissionTarget{ClusterID: 20, PackageKey: "opshub-logging"}),
	)
	_, err := service.Submit(context.Background(), capabilityOperationSubmissionTestInstallRequest())
	if !errors.Is(err, ErrCapabilityOperationSubmissionPreflightMismatch) || store.transactions != 0 {
		t.Fatalf("actor/preflight mismatch error=%v transactions=%d", err, store.transactions)
	}

	request := capabilityOperationSubmissionTestInstallRequest()
	request.Body.ActionSpec = json.RawMessage(`{"executorCredentialVersion":"attacker"}`)
	_, err = capabilityOperationSubmissionTestService(store).Submit(context.Background(), request)
	if !errors.Is(err, ErrCapabilityOperationSubmissionInvalid) || store.transactions != 0 {
		t.Fatalf("sensitive actionSpec error=%v transactions=%d", err, store.transactions)
	}
}

func TestCapabilityOperationResolveRecoveryRequiresActiveHold(t *testing.T) {
	store, request, binding := capabilityOperationSubmissionMutationFixture()
	request.Body.Action = capability.ActionInstallationResolveRecovery
	binding.Action = capability.ActionInstallationResolveRecovery
	store.tx.preflight.Action = string(binding.Action)
	service := newCapabilityOperationSubmissionServiceForTest(
		&capabilityOperationSubmissionBindingStub{binding: binding}, store,
		NewStaticKindCapabilityOperationSubmissionGate(CapabilityOperationSubmissionTarget{ClusterID: 20, PackageKey: "opshub-logging"}),
	)
	_, err := service.Submit(context.Background(), request)
	if !errors.Is(err, ErrCapabilityOperationSubmissionRecoveryRequired) {
		t.Fatalf("resolve without hold error = %v", err)
	}

	store.tx.holds[store.tx.installations[0].OwnershipKey] = model.RecoveryHold{ScopeKey: store.tx.installations[0].OwnershipKey, Status: model.RecoveryHoldStatusActive}
	result, err := service.Submit(context.Background(), request)
	if err != nil || result.Status != model.OperationStatusPending {
		t.Fatalf("resolve with hold result=%+v error=%v", result, err)
	}
}

func TestCapabilityOperationSubmissionRollsBackAllRowsWhenAtomicWriteFails(t *testing.T) {
	store := newCapabilityOperationSubmissionMemoryStore()
	store.tx.failAt = "outbox"
	service := capabilityOperationSubmissionTestService(store)
	_, err := service.Submit(context.Background(), capabilityOperationSubmissionTestInstallRequest())
	if err == nil {
		t.Fatal("Submit unexpectedly succeeded")
	}
	if len(store.tx.installations) != 0 || len(store.tx.operations) != 0 || len(store.tx.events) != 0 || len(store.tx.outboxes) != 0 || store.tx.preflight.ConsumedAt != nil {
		t.Fatalf("transaction leaked partial state: %+v", store.tx)
	}
}

func TestCapabilityOperationSubmissionBodyHasOnlyApprovedJSONFields(t *testing.T) {
	typeOfBody := reflect.TypeOf(CapabilityOperationSubmissionBody{})
	got := make([]string, 0, typeOfBody.NumField())
	for index := 0; index < typeOfBody.NumField(); index++ {
		got = append(got, strings.Split(typeOfBody.Field(index).Tag.Get("json"), ",")[0])
	}
	want := []string{"action", "preflightToken", "requestHash", "riskSetHash", "expectedGeneration", "riskAcknowledgements", "actionSpec"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("public JSON fields = %v, want %v", got, want)
	}
}

func TestCapabilityOperationSubmissionErrorCodesAreStable(t *testing.T) {
	tests := map[error]string{
		ErrCapabilityOperationSubmissionDisabled:             "MANAGED_WRITES_DISABLED",
		ErrCapabilityOperationSubmissionIdempotencyConflict:  "IDEMPOTENCY_KEY_REUSED",
		ErrCapabilityOperationSubmissionPreconditionRequired: "PRECONDITION_REQUIRED",
		ErrCapabilityOperationSubmissionPreconditionFailed:   "PRECONDITION_FAILED",
		ErrCapabilityOperationSubmissionOwnershipConflict:    "INSTALLATION_MANAGED_BY_OTHER_ENGINE",
		ErrCapabilityOperationSubmissionRecoveryHold:         "RECOVERY_HOLD_ACTIVE",
		ErrCapabilityPreflightExpired:                        "PREFLIGHT_EXPIRED",
	}
	for err, want := range tests {
		if got := CapabilityOperationSubmissionErrorCode(err); got != want {
			t.Errorf("error %v code=%q want=%q", err, got, want)
		}
	}
}

func TestCapabilityOperationSubmissionCriticalReadsUseMySQLForUpdate(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	tx := &gormCapabilityOperationSubmissionTx{db: db}
	scope := capabilityOperationOwnershipKey(20, "logging", "loki")

	mock.ExpectQuery("SELECT \\* FROM `k8s_addon_preflights`.*FOR UPDATE").
		WithArgs(capabilityOperationSubmissionTestUID, uint64(20), uint64(7), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "uid", "cluster_id", "operator_id"}).AddRow(1, capabilityOperationSubmissionTestUID, 20, 7))
	if _, err := tx.LockPreflight(capabilityOperationSubmissionTestUID, 20, 7); err != nil {
		t.Fatalf("LockPreflight: %v", err)
	}

	mock.ExpectQuery("SELECT \\* FROM `k8s_addon_installations`.*FOR UPDATE").
		WithArgs(uint64(20), capabilityOperationSubmissionTestUID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "uid", "cluster_id"}).AddRow(30, capabilityOperationSubmissionTestUID, 20))
	if _, err := tx.LockInstallationByUID(20, capabilityOperationSubmissionTestUID); err != nil {
		t.Fatalf("LockInstallationByUID: %v", err)
	}

	mock.ExpectQuery("SELECT \\* FROM `k8s_addon_revisions`.*FOR SHARE").
		WithArgs(uint64(30), uint64(91), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "uid", "installation_id"}).AddRow(91, capabilityOperationSubmissionRevisionUID, 30))
	if _, err := tx.LockInstallationRevision(30, 91); err != nil {
		t.Fatalf("LockInstallationRevision: %v", err)
	}

	mock.ExpectQuery("SELECT \\* FROM `k8s_addon_revisions`.*FOR SHARE").
		WithArgs(uint64(30), capabilityOperationSubmissionRollbackUID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "uid", "installation_id"}).AddRow(90, capabilityOperationSubmissionRollbackUID, 30))
	if _, err := tx.LockInstallationRevisionByUID(30, capabilityOperationSubmissionRollbackUID); err != nil {
		t.Fatalf("LockInstallationRevisionByUID: %v", err)
	}

	mock.ExpectQuery("SELECT \\* FROM `k8s_addon_engine_ownership`.*FOR UPDATE").
		WithArgs(scope, 1).
		WillReturnRows(sqlmock.NewRows([]string{"scope_key", "owner", "ownership_epoch"}).AddRow(scope, model.EngineOwnerNew, 1))
	if _, err := tx.LockOwnership(scope); err != nil {
		t.Fatalf("LockOwnership: %v", err)
	}

	mock.ExpectQuery("SELECT \\* FROM `k8s_addon_recovery_holds`.*FOR UPDATE").
		WithArgs(scope, 1).
		WillReturnRows(sqlmock.NewRows([]string{"scope_key", "status"}).AddRow(scope, model.RecoveryHoldStatusActive))
	if _, err := tx.LockRecoveryHold(scope); err != nil {
		t.Fatalf("LockRecoveryHold: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func capabilityOperationSubmissionTestService(store *capabilityOperationSubmissionMemoryStore) *CapabilityOperationSubmissionService {
	return newCapabilityOperationSubmissionServiceForTest(
		&capabilityOperationSubmissionBindingStub{binding: capabilityOperationSubmissionTestBinding()}, store,
		NewStaticKindCapabilityOperationSubmissionGate(CapabilityOperationSubmissionTarget{ClusterID: 20, PackageKey: "opshub-logging"}),
	)
}

func capabilityOperationSubmissionTestInstallRequest() CapabilityOperationSubmissionRequest {
	generation := uint64(0)
	riskHash := capabilityOperationSubmissionTestRiskHash()
	return CapabilityOperationSubmissionRequest{
		ClusterID: 20, ActorID: 7, ActorName: "operator", IdempotencyKey: "install-request-0001",
		IfNoneMatch: "*", RequestID: "request-0001", TraceID: "trace-0001",
		Body: CapabilityOperationSubmissionBody{
			Action: capability.ActionInstallationInstall, PreflightToken: "signed-preflight-token",
			RequestHash: strings.Repeat("1", 64), RiskSetHash: riskHash, ExpectedGeneration: &generation,
			RiskAcknowledgements: []string{"CLUSTER_SCOPED_RESOURCE"}, ActionSpec: json.RawMessage(`{}`),
		},
	}
}

func capabilityOperationSubmissionTestBinding() CapabilityPreflightExecutionBinding {
	return CapabilityPreflightExecutionBinding{
		PreflightUID: capabilityOperationSubmissionTestUID, ClusterID: 20, ClusterUID: "kind-cluster-uid",
		ActorID: 7, ActorUID: "user-7", ActorTenantUID: "tenant-1", PackageKey: "opshub-logging",
		PackageVersionID: 11, Action: capability.ActionInstallationInstall, ArtifactDigest: strings.Repeat("a", 64),
		DisplayManifestDigest: strings.Repeat("d", 64), ResourceBaselineHash: strings.Repeat("b", 64),
		RiskSetHash: capabilityOperationSubmissionTestRiskHash(), ExecutionBundleMAC: strings.Repeat("e", 64),
		ExecutionMACKeyVersion: "render-key-v1", ExecutorRef: "kind-executor",
		ExecutorCredentialVersion: "kind-credential-v7", Namespace: "logging", ReleaseName: "loki",
		InstallationUID: capabilityOperationSubmissionPlannedTestUID, OwnershipEpoch: 1,
		ExpiresAt: time.Date(2026, 9, 5, 10, 10, 0, 0, time.UTC),
	}
}

func capabilityOperationSubmissionTestRiskHash() string {
	return lifecycle.RiskSetHash([]lifecycle.Risk{{Code: "CLUSTER_SCOPED_RESOURCE", Severity: "High", RequiresApproval: true}})
}

func capabilityOperationSubmissionMutationFixture() (*capabilityOperationSubmissionMemoryStore, CapabilityOperationSubmissionRequest, CapabilityPreflightExecutionBinding) {
	store := newCapabilityOperationSubmissionMemoryStore()
	currentRevisionID := uint64(91)
	installation := model.Installation{
		CapabilityV2Identity: model.CapabilityV2Identity{ID: 30, UID: capabilityOperationSubmissionTestUID},
		ClusterID:            20, PackageID: 10, ReleaseName: "loki", Namespace: "logging",
		ManagementMode: model.InstallationManagementModeManaged, LifecycleStatus: model.InstallationLifecycleStatusInstalled,
		CurrentRevisionID: &currentRevisionID, NextRevisionNumber: 2, Generation: 4, ObservedGeneration: 4,
		OwnershipKey:           capabilityOperationOwnershipKey(20, "logging", "loki"),
		CapabilityV2Timestamps: model.CapabilityV2Timestamps{UpdatedAt: store.tx.now},
	}
	store.tx.installations = []model.Installation{installation}
	helmRevision := uint32(2)
	store.tx.revisions = []model.Revision{{
		CapabilityV2Identity: model.CapabilityV2Identity{ID: currentRevisionID, UID: capabilityOperationSubmissionRevisionUID},
		InstallationID:       installation.ID, RevisionNumber: 1, HelmRevision: &helmRevision,
		PackageVersionID: store.tx.version.ID, ArtifactDigest: store.tx.version.ArtifactDigest,
		DisplayManifestDigest: strings.Repeat("d", 64),
	}}
	store.tx.ownership[installation.OwnershipKey] = model.EngineOwnership{ScopeKey: installation.OwnershipKey, Owner: model.EngineOwnerNew, OwnershipEpoch: 5}
	installationID := installation.ID
	store.tx.preflight.InstallationID = &installationID
	store.tx.preflight.BaseRevisionID = &currentRevisionID
	store.tx.preflight.BaseGeneration = 4
	store.tx.preflight.Action = string(capability.ActionInstallationUpgrade)
	store.tx.preflight.TargetJSON = `{"namespace":"logging","releaseName":"loki","installationId":"` + installation.UID + `","actionSpec":{"targetPackageVersionId":"` + store.tx.version.UID + `"}}`
	store.tx.preflight.CanonicalCommandJSONRedacted = `{"action":"installation.upgrade","releaseName":"loki","namespace":"logging","ownershipAnnotations":{"opshub.io/installation-uid":"` + capabilityOperationSubmissionTestUID + `","opshub.io/ownership-epoch":"5"},"executor":{"ref":"kind-executor","credentialVersion":"kind-credential-v7"}}`
	binding := capabilityOperationSubmissionTestBinding()
	binding.Action = capability.ActionInstallationUpgrade
	binding.InstallationUID = installation.UID
	binding.OwnershipEpoch = 5
	request := capabilityOperationSubmissionTestInstallRequest()
	request.InstallationUID = installation.UID
	request.IfNoneMatch = ""
	request.IfMatch, _ = capability.QuoteETag(capability.ETag(installation.UID, installation.Generation, installation.UpdatedAt))
	request.Body.Action = capability.ActionInstallationUpgrade
	request.Body.ExpectedGeneration = uint64Pointer(4)
	request.Body.ActionSpec = json.RawMessage(`{"targetPackageVersionId":"` + store.tx.version.UID + `"}`)
	return store, request, binding
}

func uint64Pointer(value uint64) *uint64 { return &value }

type capabilityOperationSubmissionBindingStub struct {
	binding CapabilityPreflightExecutionBinding
	err     error
}

func (stub *capabilityOperationSubmissionBindingStub) GetExecutionBindingForOperationSubmission(_ context.Context, clusterID, actorID uint64, _ string) (CapabilityPreflightExecutionBinding, error) {
	if stub.err != nil {
		return CapabilityPreflightExecutionBinding{}, stub.err
	}
	binding := stub.binding
	if binding.ClusterID == 0 {
		binding.ClusterID = clusterID
	}
	if binding.ActorID == 0 {
		binding.ActorID = actorID
	}
	return binding, nil
}

type capabilityOperationSubmissionMemoryStore struct {
	tx           *capabilityOperationSubmissionMemoryTx
	transactions int
}

func newCapabilityOperationSubmissionMemoryStore() *capabilityOperationSubmissionMemoryStore {
	now := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	risks, _ := json.Marshal(map[string]any{"risks": []lifecycle.Risk{{Code: "CLUSTER_SCOPED_RESOURCE", Severity: "High", RequiresApproval: true}}})
	return &capabilityOperationSubmissionMemoryStore{tx: &capabilityOperationSubmissionMemoryTx{
		now: now,
		preflight: model.Preflight{
			CapabilityV2Identity: model.CapabilityV2Identity{ID: 1, UID: capabilityOperationSubmissionTestUID},
			ClusterID:            20, OperatorID: 7, Action: string(capability.ActionInstallationInstall), PackageVersionID: 11,
			ArtifactDigest: strings.Repeat("a", 64), TargetJSON: `{"namespace":"logging","releaseName":"loki","mode":"safe"}`,
			DisplayManifestDigest: strings.Repeat("d", 64), ExecutionBundleMAC: strings.Repeat("e", 64), MACKeyVersion: "render-key-v1",
			RenderContextHash: strings.Repeat("1", 64), ResourceBaselineHash: strings.Repeat("b", 64),
			CanonicalCommandJSONRedacted: `{"action":"installation.install","releaseName":"loki","namespace":"logging","ownershipAnnotations":{"opshub.io/installation-uid":"` + capabilityOperationSubmissionPlannedTestUID + `","opshub.io/ownership-epoch":"1"},"executor":{"ref":"kind-executor","credentialVersion":"kind-credential-v7"}}`,
			BaseGeneration:               0, RiskSetHash: capabilityOperationSubmissionTestRiskHash(), ResultJSON: string(risks),
			ExpiresAt: now.Add(10 * time.Minute),
		},
		version:   model.PackageVersion{CapabilityV2Identity: model.CapabilityV2Identity{ID: 11, UID: capabilityOperationSubmissionTestUID}, PackageID: 10, ArtifactDigest: strings.Repeat("a", 64), Status: model.PackageLifecycleStatusActive},
		pkg:       model.Package{CapabilityV2Identity: model.CapabilityV2Identity{ID: 10, UID: capabilityOperationSubmissionTestUID}, PackageKey: "opshub-logging", LifecycleStatus: model.PackageLifecycleStatusActive},
		ownership: map[string]model.EngineOwnership{}, holds: map[string]model.RecoveryHold{},
	}}
}

func (store *capabilityOperationSubmissionMemoryStore) WithinTransaction(_ context.Context, run func(capabilityOperationSubmissionTx) error) error {
	store.transactions++
	working := store.tx.clone()
	if err := run(working); err != nil {
		return err
	}
	store.tx = working
	return nil
}

type capabilityOperationSubmissionMemoryTx struct {
	now           time.Time
	preflight     model.Preflight
	version       model.PackageVersion
	pkg           model.Package
	installations []model.Installation
	revisions     []model.Revision
	ownership     map[string]model.EngineOwnership
	holds         map[string]model.RecoveryHold
	operations    []model.Operation
	events        []model.OperationEvent
	outboxes      []model.AuditOutbox
	failAt        string
	lockTrace     []string
}

func (tx *capabilityOperationSubmissionMemoryTx) clone() *capabilityOperationSubmissionMemoryTx {
	copyTx := *tx
	copyTx.installations = append([]model.Installation(nil), tx.installations...)
	copyTx.revisions = append([]model.Revision(nil), tx.revisions...)
	copyTx.operations = append([]model.Operation(nil), tx.operations...)
	copyTx.events = append([]model.OperationEvent(nil), tx.events...)
	copyTx.outboxes = append([]model.AuditOutbox(nil), tx.outboxes...)
	copyTx.lockTrace = append([]string(nil), tx.lockTrace...)
	copyTx.ownership = make(map[string]model.EngineOwnership, len(tx.ownership))
	for key, value := range tx.ownership {
		copyTx.ownership[key] = value
	}
	copyTx.holds = make(map[string]model.RecoveryHold, len(tx.holds))
	for key, value := range tx.holds {
		copyTx.holds[key] = value
	}
	return &copyTx
}

func (tx *capabilityOperationSubmissionMemoryTx) DatabaseTime() (time.Time, error) {
	return tx.now, nil
}
func (tx *capabilityOperationSubmissionMemoryTx) LockPreflight(uid string, clusterID, actorID uint64) (model.Preflight, error) {
	tx.lockTrace = append(tx.lockTrace, "preflight")
	if tx.preflight.UID != uid || tx.preflight.ClusterID != clusterID || tx.preflight.OperatorID != actorID {
		return model.Preflight{}, gorm.ErrRecordNotFound
	}
	return tx.preflight, nil
}
func (tx *capabilityOperationSubmissionMemoryTx) LockPackageVersion(id uint64) (model.PackageVersion, model.Package, error) {
	tx.lockTrace = append(tx.lockTrace, "package-version")
	if tx.version.ID != id {
		return model.PackageVersion{}, model.Package{}, gorm.ErrRecordNotFound
	}
	return tx.version, tx.pkg, nil
}
func (tx *capabilityOperationSubmissionMemoryTx) LockInstallationByUID(clusterID uint64, uid string) (model.Installation, error) {
	tx.lockTrace = append(tx.lockTrace, "installation")
	for _, installation := range tx.installations {
		if installation.ClusterID == clusterID && installation.UID == uid {
			return installation, nil
		}
	}
	return model.Installation{}, gorm.ErrRecordNotFound
}
func (tx *capabilityOperationSubmissionMemoryTx) LockInstallationByTarget(clusterID uint64, namespace, releaseName string) (model.Installation, error) {
	tx.lockTrace = append(tx.lockTrace, "installation")
	for _, installation := range tx.installations {
		if installation.ClusterID == clusterID && installation.Namespace == namespace && installation.ReleaseName == releaseName {
			return installation, nil
		}
	}
	return model.Installation{}, gorm.ErrRecordNotFound
}
func (tx *capabilityOperationSubmissionMemoryTx) LockInstallationRevision(installationID, revisionID uint64) (model.Revision, error) {
	tx.lockTrace = append(tx.lockTrace, "revision")
	for _, revision := range tx.revisions {
		if revision.InstallationID == installationID && revision.ID == revisionID {
			return revision, nil
		}
	}
	return model.Revision{}, gorm.ErrRecordNotFound
}
func (tx *capabilityOperationSubmissionMemoryTx) LockInstallationRevisionByUID(installationID uint64, revisionUID string) (model.Revision, error) {
	tx.lockTrace = append(tx.lockTrace, "revision")
	for _, revision := range tx.revisions {
		if revision.InstallationID == installationID && revision.UID == revisionUID {
			return revision, nil
		}
	}
	return model.Revision{}, gorm.ErrRecordNotFound
}
func (tx *capabilityOperationSubmissionMemoryTx) LockOwnership(scopeKey string) (model.EngineOwnership, error) {
	tx.lockTrace = append(tx.lockTrace, "ownership")
	row, ok := tx.ownership[scopeKey]
	if !ok {
		return model.EngineOwnership{}, gorm.ErrRecordNotFound
	}
	return row, nil
}
func (tx *capabilityOperationSubmissionMemoryTx) LockOrCreateOwnership(candidate model.EngineOwnership) (model.EngineOwnership, error) {
	tx.lockTrace = append(tx.lockTrace, "ownership")
	if row, ok := tx.ownership[candidate.ScopeKey]; ok {
		return row, nil
	}
	tx.ownership[candidate.ScopeKey] = candidate
	return candidate, nil
}
func (tx *capabilityOperationSubmissionMemoryTx) LockRecoveryHold(scopeKey string) (model.RecoveryHold, error) {
	tx.lockTrace = append(tx.lockTrace, "recovery-hold")
	row, ok := tx.holds[scopeKey]
	if !ok {
		return model.RecoveryHold{}, gorm.ErrRecordNotFound
	}
	return row, nil
}
func (tx *capabilityOperationSubmissionMemoryTx) LockIdempotentOperation(actorID uint64, scopeKey, key string) (model.Operation, error) {
	tx.lockTrace = append(tx.lockTrace, "idempotent-operation")
	for _, operation := range tx.operations {
		if operation.OperatorID == actorID && operation.ScopeKey == scopeKey && operation.IdempotencyKey == key {
			return operation, nil
		}
	}
	return model.Operation{}, gorm.ErrRecordNotFound
}
func (tx *capabilityOperationSubmissionMemoryTx) LockActiveOperation(scopeKey string) (model.Operation, error) {
	tx.lockTrace = append(tx.lockTrace, "active-operation")
	for _, operation := range tx.operations {
		if operation.ScopeKey == scopeKey && (operation.Status == model.OperationStatusPending || operation.Status == model.OperationStatusRunning) {
			return operation, nil
		}
	}
	return model.Operation{}, gorm.ErrRecordNotFound
}
func (tx *capabilityOperationSubmissionMemoryTx) CreateInstallation(row *model.Installation) error {
	if tx.failAt == "installation" {
		return errors.New("injected installation failure")
	}
	row.ID = 100
	tx.installations = append(tx.installations, *row)
	return nil
}
func (tx *capabilityOperationSubmissionMemoryTx) UpdateInstallation(row *model.Installation, base uint64) error {
	for index := range tx.installations {
		if tx.installations[index].ID == row.ID && tx.installations[index].Generation == base {
			tx.installations[index] = *row
			return nil
		}
	}
	return ErrCapabilityOperationSubmissionPreconditionFailed
}
func (tx *capabilityOperationSubmissionMemoryTx) CreateOperation(row *model.Operation) error {
	row.ID = uint64(200 + len(tx.operations))
	tx.operations = append(tx.operations, *row)
	return nil
}
func (tx *capabilityOperationSubmissionMemoryTx) CreateOperationEvent(row *model.OperationEvent) error {
	if tx.failAt == "event" {
		return errors.New("injected event failure")
	}
	row.ID = uint64(300 + len(tx.events))
	tx.events = append(tx.events, *row)
	return nil
}
func (tx *capabilityOperationSubmissionMemoryTx) CreateAuditOutbox(row *model.AuditOutbox) error {
	if tx.failAt == "outbox" {
		return errors.New("injected outbox failure")
	}
	row.ID = uint64(400 + len(tx.outboxes))
	tx.outboxes = append(tx.outboxes, *row)
	return nil
}
func (tx *capabilityOperationSubmissionMemoryTx) ConsumePreflight(preflightID, operationID uint64, now time.Time) error {
	if tx.preflight.ID != preflightID || tx.preflight.ConsumedAt != nil {
		return ErrCapabilityOperationSubmissionPreflightConsumed
	}
	tx.preflight.ConsumedOperationID = &operationID
	tx.preflight.ConsumedAt = &now
	return nil
}
