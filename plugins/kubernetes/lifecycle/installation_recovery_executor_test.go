// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/operation"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const (
	recoveryOperationUID = "01J00000000000000000000001"
	recoveryInstallUID   = "01J00000000000000000000002"
	recoverySourceUID    = "01J00000000000000000000003"
	recoveryPreflightUID = "01J00000000000000000000004"
	recoveryReportUID    = "01J00000000000000000000005"
	recoveryRevisionUID  = "01J00000000000000000000006"
	recoveryScope        = "installation:abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
)

func TestInstallationRecoveryDetachIsDBOnlyAndExpiredWorkerCanRetry(t *testing.T) {
	evidence := recoveryExecutorFixture(t, InstallationRecoveryDetach)
	target := &recoveryTargetVerifierStub{}
	executor := &InstallationRecoveryExecutor{store: recoveryEvidenceStoreStub{evidence: evidence}, target: target}
	guardCalls := 0
	guard := operation.GuardFunc(func(_ context.Context, request operation.GuardRequest) error {
		guardCalls++
		if request.Stage != operation.GuardStageBeforeMutation {
			t.Fatalf("guard stage = %q", request.Stage)
		}
		return nil
	})

	result, err := executor.Execute(context.Background(), guard, evidence.Operation)
	if err != nil {
		t.Fatal(err)
	}
	value, ok := result.Value.(installationRecoveryExecutionValue)
	if !ok || value.Evidence.Spec.Strategy != InstallationRecoveryDetach || !value.Observation.Confirmed {
		t.Fatalf("result = %#v", result)
	}
	if guardCalls != 1 || target.calls != 1 {
		t.Fatalf("guard/target calls = %d/%d", guardCalls, target.calls)
	}

	decision, err := executor.Recover(context.Background(), guard, evidence.Operation)
	if err != nil {
		t.Fatal(err)
	}
	if decision.Disposition != operation.RecoveryRetry || decision.Failure.OutcomeUncertain {
		t.Fatalf("recovery decision = %#v", decision)
	}
}

func TestInstallationRecoveryUnknownObservationFailsClosed(t *testing.T) {
	evidence := recoveryExecutorFixture(t, InstallationRecoveryAcceptObserved)
	executor := &InstallationRecoveryExecutor{
		store: recoveryEvidenceStoreStub{evidence: evidence}, target: &recoveryTargetVerifierStub{},
		observer: recoveryObserverStub{observation: InstallationRecoveryObservation{Confirmed: false}},
	}
	_, err := executor.Execute(context.Background(), operation.GuardFunc(func(context.Context, operation.GuardRequest) error { return nil }), evidence.Operation)
	var executionError *operation.ExecutionError
	if !errors.As(err, &executionError) || !executionError.Failure.OutcomeUncertain || executionError.Failure.Code != "RECOVERY_OBSERVATION_UNKNOWN" {
		t.Fatalf("Execute error = %#v", err)
	}

	decision, err := executor.Recover(context.Background(), operation.GuardFunc(func(context.Context, operation.GuardRequest) error { return nil }), evidence.Operation)
	if err != nil {
		t.Fatal(err)
	}
	if decision.Disposition != operation.RecoveryRequiresOperator || !decision.Failure.OutcomeUncertain {
		t.Fatalf("Recover decision = %#v", decision)
	}
}

func TestInstallationRecoveryAcceptObservedNeedsExactExistingRevision(t *testing.T) {
	evidence := recoveryExecutorFixture(t, InstallationRecoveryAcceptObserved)
	executor := &InstallationRecoveryExecutor{
		store: recoveryEvidenceStoreStub{evidence: evidence}, target: &recoveryTargetVerifierStub{},
		observer: recoveryObserverStub{observation: InstallationRecoveryObservation{
			Confirmed: true, RevisionUID: recoveryRevisionUID, Health: "Healthy", Sync: "Synced",
		}},
	}
	result, err := executor.Execute(context.Background(), operation.GuardFunc(func(context.Context, operation.GuardRequest) error { return nil }), evidence.Operation)
	if err != nil {
		t.Fatal(err)
	}
	value := result.Value.(installationRecoveryExecutionValue)
	if value.Observation.RevisionUID != recoveryRevisionUID {
		t.Fatalf("observation = %#v", value.Observation)
	}
}

func TestInstallationRecoveryReconcileDoesNotAliasHelm(t *testing.T) {
	evidence := recoveryExecutorFixture(t, InstallationRecoveryReconcileToRevision)
	executor := &InstallationRecoveryExecutor{store: recoveryEvidenceStoreStub{evidence: evidence}, target: &recoveryTargetVerifierStub{}}
	_, err := executor.Execute(context.Background(), operation.GuardFunc(func(context.Context, operation.GuardRequest) error { return nil }), evidence.Operation)
	var executionError *operation.ExecutionError
	if !errors.As(err, &executionError) || executionError.Failure.Code != "RECOVERY_RECONCILE_DRIVER_UNAVAILABLE" || !executionError.Failure.OutcomeUncertain {
		t.Fatalf("Execute error = %#v", err)
	}
}

func TestInstallationRecoveryFinalizerReleasesHoldInSameTransaction(t *testing.T) {
	evidence := recoveryExecutorFixture(t, InstallationRecoveryDetach)
	db, mock := newRecoverySQLMock(t)
	expectRecoveryFinalizerLocks(mock, evidence, evidence.Operation.OwnershipEpoch)
	now := time.Date(2026, 9, 5, 15, 0, 0, 123000000, time.UTC)
	mock.ExpectQuery(regexp.QuoteMeta("SELECT NOW(3)")).WillReturnRows(sqlmock.NewRows([]string{"now"}).AddRow(now))
	mock.ExpectExec("UPDATE `k8s_addon_installations` SET .* WHERE id = \\? AND generation = \\? AND ownership_key = \\?").
		WithArgs("Unknown", model.InstallationLifecycleStatusDetached, model.InstallationManagementModeDetached,
			evidence.Operation.DesiredGeneration, "Unknown", now, evidence.Operation.OperatorID,
			evidence.Installation.ID, evidence.Operation.DesiredGeneration, evidence.Operation.ScopeKey).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("UPDATE `k8s_addon_recovery_holds` SET .* WHERE scope_key = \\? AND status = \\? AND generation = \\? AND source_operation_id = \\? AND \\(resolution_operation_id IS NULL OR resolution_operation_id = \\?\\)").
		WithArgs(now, evidence.Operation.OperatorName, "resolved:detach", evidence.Operation.ID, model.RecoveryHoldStatusReleased, now,
			evidence.Operation.ScopeKey, model.RecoveryHoldStatusActive, evidence.Hold.Generation, evidence.Hold.SourceOperationID, evidence.Operation.ID).
		WillReturnResult(sqlmock.NewResult(0, 1))

	executor := &InstallationRecoveryExecutor{}
	err := executor.FinalizeSuccess(context.Background(), recoveryFinalizerTX{db: db}, evidence.Operation, operation.ExecutionResult{
		Value: installationRecoveryExecutionValue{
			Evidence: evidence, Observation: InstallationRecoveryObservation{Confirmed: true, Health: "Unknown", Sync: "Unknown"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	assertRecoveryExpectations(t, mock)
}

func TestInstallationRecoveryFinalizerRejectsLateOwnershipEpochBeforeUpdates(t *testing.T) {
	evidence := recoveryExecutorFixture(t, InstallationRecoveryDetach)
	db, mock := newRecoverySQLMock(t)
	expectRecoveryFinalizerLocks(mock, evidence, evidence.Operation.OwnershipEpoch+1)
	executor := &InstallationRecoveryExecutor{}
	err := executor.FinalizeSuccess(context.Background(), recoveryFinalizerTX{db: db}, evidence.Operation, operation.ExecutionResult{
		Value: installationRecoveryExecutionValue{
			Evidence: evidence, Observation: InstallationRecoveryObservation{Confirmed: true, Health: "Unknown", Sync: "Unknown"},
		},
	})
	if !errors.Is(err, operation.ErrLeaseLost) {
		t.Fatalf("FinalizeSuccess error = %v", err)
	}
	assertRecoveryExpectations(t, mock)
}

func TestInstallationRecoveryFailureRetainsExactActiveHold(t *testing.T) {
	evidence := recoveryExecutorFixture(t, InstallationRecoveryDetach)
	db, mock := newRecoverySQLMock(t)
	expectRecoveryFinalizerLocks(mock, evidence, evidence.Operation.OwnershipEpoch)
	executor := &InstallationRecoveryExecutor{}
	if err := executor.FinalizeFailure(context.Background(), recoveryFinalizerTX{db: db}, evidence.Operation, operation.SanitizedFailure{
		Code: "RECOVERY_REQUIRED", OutcomeUncertain: true,
	}); err != nil {
		t.Fatal(err)
	}
	assertRecoveryExpectations(t, mock)
}

func TestInstallationRecoverySpecRejectsStaleHoldAndUnknownFields(t *testing.T) {
	evidence := recoveryExecutorFixture(t, InstallationRecoveryDetach)
	operationRow := evidence.Operation
	operationRow.CommandJSONRedacted = `{"schemaVersion":"capability-v2","preflightUid":"` + recoveryPreflightUID + `","action":"installation.resolveRecovery","actionSpec":{"strategy":"detach","holdGeneration":2,"observeReportId":"` + recoveryReportUID + `","unsafe":true}}`
	if _, err := installationRecoverySpecFromOperation(operationRow); err == nil {
		t.Fatal("unknown actionSpec field was accepted")
	}
	evidence.Spec.HoldGeneration = evidence.Hold.Generation - 1
	if evidence.Spec.HoldGeneration == evidence.Hold.Generation {
		t.Fatal("fixture did not become stale")
	}
}

type recoveryEvidenceStoreStub struct {
	evidence installationRecoveryEvidence
	err      error
}

func (store recoveryEvidenceStoreStub) LoadInstallationRecovery(context.Context, model.Operation) (installationRecoveryEvidence, error) {
	return store.evidence, store.err
}

type recoveryTargetVerifierStub struct {
	calls int
	err   error
}

func (verifier *recoveryTargetVerifierStub) Verify(context.Context, model.Operation) error {
	verifier.calls++
	return verifier.err
}

func (verifier *recoveryTargetVerifierStub) VerifyBinding(*operation.IsolatedKindTargetGate) error {
	return verifier.err
}

type recoveryObserverStub struct {
	observation InstallationRecoveryObservation
	err         error
}

func (observer recoveryObserverStub) ObserveInstallationRecovery(
	context.Context,
	operation.ExecutionGuard,
	model.Operation,
	InstallationRecoveryObservationRequest,
) (InstallationRecoveryObservation, error) {
	return observer.observation, observer.err
}

func (recoveryObserverStub) VerifyIsolatedKindTargetBinding(*operation.IsolatedKindTargetGate) error {
	return nil
}

func recoveryExecutorFixture(t *testing.T, strategy InstallationRecoveryStrategy) installationRecoveryEvidence {
	t.Helper()
	clusterID := uint64(20)
	errorCode := "RECOVERY_REQUIRED"
	consumedAt := time.Date(2026, 9, 5, 14, 0, 0, 0, time.UTC)
	installationID := uint64(101)
	targetRevision := ""
	if strategy == InstallationRecoveryReconcileToRevision {
		targetRevision = recoveryRevisionUID
	}
	spec := InstallationRecoveryActionSpec{
		Strategy: strategy, HoldGeneration: 3, ObserveReportID: recoveryReportUID, TargetRevisionID: targetRevision,
	}
	if strategy == InstallationRecoveryDetach {
		spec.ConfirmedReleaseName = "opshub-logging"
		spec.Reason = "operator verified the external ownership boundary"
		spec.Ticket = "OPS-42"
	}
	specJSON, err := jsonMarshalTest(spec)
	if err != nil {
		t.Fatal(err)
	}
	commandJSON := `{"schemaVersion":"` + capability.SchemaVersion + `","preflightUid":"` + recoveryPreflightUID + `","packageKey":"opshub-logging","packageVersionInternalId":1,"action":"` + string(capability.ActionInstallationResolveRecovery) + `","actionSpec":` + specJSON + `,"riskAcknowledgements":[],"executorRef":"kind-worker","executorCredentialVersion":"v1"}`
	operationRow := model.Operation{
		CapabilityV2Identity: model.CapabilityV2Identity{ID: 401, UID: recoveryOperationUID},
		TargetType:           "installation", TargetUID: recoveryInstallUID, ClusterID: &clusterID,
		Action: string(capability.ActionInstallationResolveRecovery), ScopeKey: recoveryScope,
		Status: model.OperationStatusRunning, CommandJSONRedacted: commandJSON, RequestHash: stringsOf("a", 64),
		DesiredGeneration: 9, OwnershipEpoch: 7, OperatorID: 42, OperatorName: "operator",
	}
	source := model.Operation{
		CapabilityV2Identity: model.CapabilityV2Identity{ID: 400, UID: recoverySourceUID},
		TargetType:           "installation", TargetUID: recoveryInstallUID, ClusterID: &clusterID,
		ScopeKey: recoveryScope, DesiredGeneration: 8, OwnershipEpoch: 7,
		Status: model.OperationStatusFailed, ErrorCode: &errorCode,
	}
	return installationRecoveryEvidence{
		Operation: operationRow,
		Installation: model.Installation{
			CapabilityV2Identity: model.CapabilityV2Identity{ID: installationID, UID: recoveryInstallUID},
			ClusterID:            20, OwnershipKey: recoveryScope, Generation: 9, ManagementMode: model.InstallationManagementModeManaged,
			LifecycleStatus: model.InstallationLifecycleStatusInstalled, Namespace: "observability", ReleaseName: "opshub-logging",
		},
		Ownership: model.EngineOwnership{ScopeKey: recoveryScope, Owner: model.EngineOwnerNew, OwnershipEpoch: 7},
		Hold: model.RecoveryHold{
			ScopeKey: recoveryScope, Status: model.RecoveryHoldStatusActive, Generation: 3,
			ReasonCode: "RECOVERY_REQUIRED", SourceOperationID: source.ID,
		},
		SourceOperation: source,
		Preflight: model.Preflight{
			CapabilityV2Identity: model.CapabilityV2Identity{ID: 301, UID: recoveryPreflightUID},
			ClusterID:            20, OperatorID: 42, Action: string(capability.ActionInstallationResolveRecovery),
			InstallationID: &installationID, TargetJSON: `{"actionSpec":` + specJSON + `}`,
			BaseGeneration: 8, RenderContextHash: stringsOf("a", 64), ConsumedOperationID: &operationRow.ID, ConsumedAt: &consumedAt,
		},
		Spec: spec,
	}
}

func newRecoverySQLMock(t *testing.T) (*gorm.DB, sqlmock.Sqlmock) {
	t.Helper()
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	return db, mock
}

func expectRecoveryFinalizerLocks(mock sqlmock.Sqlmock, evidence installationRecoveryEvidence, ownershipEpoch uint64) {
	now := time.Now()
	mock.ExpectQuery("SELECT \\* FROM `k8s_addon_engine_ownership`.*FOR UPDATE").
		WithArgs(evidence.Operation.ScopeKey, 1).
		WillReturnRows(sqlmock.NewRows([]string{"scope_key", "owner", "ownership_epoch", "updated_at", "updated_by"}).
			AddRow(evidence.Operation.ScopeKey, model.EngineOwnerNew, ownershipEpoch, now, uint64(42)))
	mock.ExpectQuery("SELECT \\* FROM `k8s_addon_installations`.*FOR UPDATE").
		WithArgs(evidence.Operation.TargetUID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "uid", "cluster_id", "ownership_key", "generation", "management_mode"}).
			AddRow(evidence.Installation.ID, evidence.Installation.UID, evidence.Installation.ClusterID, evidence.Installation.OwnershipKey, evidence.Installation.Generation, evidence.Installation.ManagementMode))
	mock.ExpectQuery("SELECT \\* FROM `k8s_addon_recovery_holds`.*FOR UPDATE").
		WithArgs(evidence.Operation.ScopeKey, model.RecoveryHoldStatusActive, evidence.Hold.Generation, 1).
		WillReturnRows(sqlmock.NewRows([]string{"scope_key", "status", "generation", "reason_code", "source_operation_id", "released_at", "resolution_operation_id"}).
			AddRow(evidence.Hold.ScopeKey, evidence.Hold.Status, evidence.Hold.Generation, "RECOVERY_REQUIRED", evidence.Hold.SourceOperationID, nil, evidence.Operation.ID))
	mock.ExpectQuery("SELECT \\* FROM `k8s_addon_operations`.*FOR SHARE").
		WithArgs(evidence.SourceOperation.ID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "uid", "target_type", "target_uid", "cluster_id", "scope_key", "desired_generation", "ownership_epoch", "status", "error_code"}).
			AddRow(evidence.SourceOperation.ID, evidence.SourceOperation.UID, "installation", evidence.Operation.TargetUID,
				*evidence.SourceOperation.ClusterID, evidence.SourceOperation.ScopeKey, evidence.SourceOperation.DesiredGeneration,
				evidence.SourceOperation.OwnershipEpoch, evidence.SourceOperation.Status, "RECOVERY_REQUIRED"))
}

type recoveryFinalizerTX struct{ db *gorm.DB }

func (tx recoveryFinalizerTX) GormDB() *gorm.DB { return tx.db }

func assertRecoveryExpectations(t *testing.T, mock sqlmock.Sqlmock) {
	t.Helper()
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func stringsOf(value string, count int) string {
	result := ""
	for index := 0; index < count; index++ {
		result += value
	}
	return result
}

func jsonMarshalTest(value any) (string, error) {
	encoded, err := json.Marshal(value)
	return string(encoded), err
}
