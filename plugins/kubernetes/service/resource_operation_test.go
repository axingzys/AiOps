package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
)

type operationTestExecutor struct{}

func (operationTestExecutor) Validate(context.Context, ResourceOperationRequest) error { return nil }
func (operationTestExecutor) Execute(context.Context, *ResourceOperationExecution) (json.RawMessage, error) {
	return json.RawMessage(`{"ok":true}`), nil
}

func operationFixture() *model.ResourceOperation {
	return &model.ResourceOperation{ID: "626a7c7e-eed6-41d9-baa5-bcde4483a7b6", ActorID: 77, IdempotencyKey: "request-one", Kind: "test.write", Target: model.ResourceRef{ClusterID: 20, APIGroup: "apps", Resource: "deployments", Kind: "Deployment", Namespace: "production", Name: "web", UID: "uid-one", ResourceVersion: "20"}, TargetKey: "target-hash", Payload: json.RawMessage(`{"planId":"plan-one"}`), Status: model.ResourceOperationRunning, WorkerToken: "worker-one", EventSequence: 2}
}

func operationRows(op *model.ResourceOperation) *sqlmock.Rows {
	target, _ := json.Marshal(op.Target)
	return sqlmock.NewRows([]string{"id", "actor_id", "idempotency_key", "request_hash", "kind", "target", "target_key", "payload", "status", "worker_token", "event_sequence", "cancel_requested"}).AddRow(op.ID, op.ActorID, op.IdempotencyKey, op.RequestHash, op.Kind, string(target), op.TargetKey, []byte(op.Payload), op.Status, op.WorkerToken, op.EventSequence, op.CancelRequested)
}

func expectOperationAdminAccess(mock sqlmock.Sqlmock, actor uint, cluster uint) {
	expectGovernancePrincipal(mock, actor, true)
	mock.ExpectQuery("SELECT count.*FROM k8s_clusters AS clusters WHERE clusters.is_deleted = 0 AND clusters.id = ").WithArgs(cluster).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
}

func expectOperationEvent(mock sqlmock.Sqlmock, op *model.ResourceOperation, sequence uint64, eventType string) {
	mock.ExpectExec("UPDATE `k8s_resource_operations` SET `event_sequence`=.*,`updated_at`=.* WHERE id = ").WithArgs(sequence, sqlmock.AnyArg(), op.ID).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO `k8s_resource_operation_events`").WithArgs(op.ID, sequence, eventType, sqlmock.AnyArg(), sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(0, 1))
}

func TestResourceOperationCanonicalIdempotencyAndLogicalTarget(t *testing.T) {
	req := operationRequest(operationFixture())
	req.Payload = json.RawMessage(`{"revision":9007199254740993,"planId":"same"}`)
	first, hash, err := normalizeOperationRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	req.Payload = json.RawMessage(`{ "planId": "same", "revision": 9007199254740993 }`)
	_, reordered, err := normalizeOperationRequest(req)
	if err != nil || hash != reordered {
		t.Fatal("JSON key order changed idempotency identity", err)
	}
	req.Payload = json.RawMessage(`{"planId":"same","revision":9007199254740992}`)
	_, changed, _ := normalizeOperationRequest(req)
	if hash == changed {
		t.Fatal("large integer revision collapsed")
	}
	target := first.Target
	target.UID = "replacement"
	target.ResourceVersion = "99"
	if operationTargetKey(first.Target) != operationTargetKey(target) {
		t.Fatal("recreated target escaped reservation")
	}
	target.Namespace = "another"
	if operationTargetKey(first.Target) == operationTargetKey(target) {
		t.Fatal("namespace lost from reservation identity")
	}
}

func TestResourceOperationScopedExecutorMustAuthorize(t *testing.T) {
	s := NewResourceOperationService(nil, nil)
	if err := s.Register("test.write", ClusterGovernanceExecute, operationTestExecutor{}); err == nil {
		t.Fatal("namespace-scoped executor accepted without current authorization")
	}
}

func TestResourceOperationActorIsolationBeforeAuthorization(t *testing.T) {
	db, mock := governanceAccessDB(t)
	s := NewResourceOperationService(db, nil)
	op := operationFixture()
	mock.ExpectQuery("SELECT .* FROM `k8s_resource_operations` WHERE id = \\? AND actor_id = \\?").WithArgs(op.ID, uint(88), 1).WillReturnRows(sqlmock.NewRows([]string{"id"}))
	if _, err := s.Get(context.Background(), 88, op.ID); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("another actor could look up task: %v", err)
	}
}

func TestResourceOperationStoredResultRequiresCurrentAccess(t *testing.T) {
	db, mock := governanceAccessDB(t)
	s := NewResourceOperationService(db, nil)
	op := operationFixture()
	_ = s.Register(op.Kind, ClusterGovernanceManage, operationTestExecutor{})
	mock.ExpectQuery("SELECT .* FROM `k8s_resource_operations` WHERE id = \\? AND actor_id = \\?").WithArgs(op.ID, op.ActorID, 1).WillReturnRows(operationRows(op))
	expectGovernanceDenied(mock, op.ActorID, uint64(op.Target.ClusterID), true)
	if _, err := s.Get(context.Background(), op.ActorID, op.ID); !errors.Is(err, ErrClusterAccessDenied) {
		t.Fatalf("revoked actor read stored result: %v", err)
	}
}

func TestResourceOperationIdempotencyConflictsBeforeValidationOrWrites(t *testing.T) {
	db, mock := governanceAccessDB(t)
	s := NewResourceOperationService(db, nil)
	op := operationFixture()
	_ = s.Register(op.Kind, ClusterGovernanceManage, operationTestExecutor{})
	op.RequestHash = "different-request"
	expectOperationAdminAccess(mock, op.ActorID, op.Target.ClusterID)
	mock.ExpectQuery("SELECT .* FROM `k8s_resource_operations` WHERE actor_id = \\? AND idempotency_key = \\?").WithArgs(op.ActorID, op.IdempotencyKey, 1).WillReturnRows(operationRows(op))
	if _, err := s.Submit(context.Background(), operationRequest(op)); !errors.Is(err, ErrResourceOperationConflict) {
		t.Fatalf("same key changed request: %v", err)
	}
}

func TestResourceOperationTargetReservationVerifiesDatabaseOwner(t *testing.T) {
	db, mock := governanceAccessDB(t)
	op := operationFixture()
	mock.ExpectBegin()
	// MySQL CLIENT_FOUND_ROWS may report one on an unchanged duplicate row.
	mock.ExpectExec("INSERT INTO `k8s_resource_operation_locks`.*ON DUPLICATE KEY UPDATE").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("SELECT .* FROM `k8s_resource_operation_locks` WHERE target_key = ").WithArgs(op.TargetKey, 1).WillReturnRows(sqlmock.NewRows([]string{"target_key", "operation_id"}).AddRow(op.TargetKey, "another-operation"))
	mock.ExpectRollback()
	err := db.Transaction(func(tx *gorm.DB) error { return insertResourceOperation(tx, op) })
	if !errors.Is(err, ErrResourceOperationTargetBusy) {
		t.Fatalf("foreign reservation bypassed: %v", err)
	}
}

func TestResourceOperationUncertainFailureRetainsTargetAndRedactsError(t *testing.T) {
	db, mock := governanceAccessDB(t)
	s := NewResourceOperationService(db, nil)
	op := operationFixture()
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT .* FROM `k8s_resource_operations` WHERE id = \\? AND status = \\? AND worker_token = \\? AND lease_until > UTC_TIMESTAMP\\(3\\).*FOR UPDATE").WithArgs(op.ID, model.ResourceOperationRunning, op.WorkerToken, 1).WillReturnRows(operationRows(op))
	mock.ExpectExec("UPDATE `k8s_resource_operations` SET `error_code`=.*,`error_message`=.*,`finished_at`=UTC_TIMESTAMP\\(3\\),`lease_until`=.*,`status`=.*,`worker_token`=.*,`updated_at`=.* WHERE `id` = ").WithArgs("OutcomeUncertain", "执行已中断或结果无法确认；需核实实际资源状态，目标仍被保留", nil, model.ResourceOperationNeedsAttention, "", sqlmock.AnyArg(), op.ID).WillReturnResult(sqlmock.NewResult(0, 1))
	expectOperationEvent(mock, op, 3, "finished")
	mock.ExpectCommit()
	if err := s.finish(context.Background(), op, nil, errors.New("token=do-not-persist"), false); err != nil {
		t.Fatal(err)
	}
	// No lock deletion is expected, so any release makes this test fail.
}

func TestResourceOperationExpiredLeaseCannotPublishSuccess(t *testing.T) {
	db, mock := governanceAccessDB(t)
	s := NewResourceOperationService(db, nil)
	op := operationFixture()
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT .*worker_token = .*lease_until > UTC_TIMESTAMP\\(3\\).*FOR UPDATE").WithArgs(op.ID, model.ResourceOperationRunning, op.WorkerToken, 1).WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectRollback()
	if err := s.finish(context.Background(), op, json.RawMessage(`{"ok":true}`), nil, false); !errors.Is(err, ErrResourceOperationLeaseLost) {
		t.Fatalf("stale worker published success: %v", err)
	}
}

func TestResourceOperationFailedDrainPersistsRedactedPartialResult(t *testing.T) {
	db, mock := governanceAccessDB(t)
	s := NewResourceOperationService(db, nil)
	op := operationFixture()
	result := json.RawMessage(`{"pods":[{"name":"web-1","status":"Evicted"},{"name":"web-2","status":"PDBBlocked"}]}`)
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT .*worker_token = .*lease_until > UTC_TIMESTAMP\\(3\\).*FOR UPDATE").WithArgs(op.ID, model.ResourceOperationRunning, op.WorkerToken, 1).WillReturnRows(operationRows(op))
	mock.ExpectExec("UPDATE `k8s_resource_operations` SET `error_code`=.*,`error_message`=.*,`finished_at`=UTC_TIMESTAMP\\(3\\),`lease_until`=.*,`result`=.*,`status`=.*,`worker_token`=.*,`updated_at`=.* WHERE `id` = ").WithArgs("OutcomeUncertain", "执行已中断或结果无法确认；需核实实际资源状态，目标仍被保留", nil, []byte(result), model.ResourceOperationNeedsAttention, "", sqlmock.AnyArg(), op.ID).WillReturnResult(sqlmock.NewResult(0, 1))
	expectOperationEvent(mock, op, 3, "finished")
	mock.ExpectCommit()
	if err := s.finish(context.Background(), op, result, errors.New("partial eviction failed"), false); err != nil {
		t.Fatal(err)
	}
}

func TestResourceOperationInvalidResultIsDroppedAndUncertain(t *testing.T) {
	db, mock := governanceAccessDB(t)
	s := NewResourceOperationService(db, nil)
	op := operationFixture()
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT .*worker_token = .*lease_until > UTC_TIMESTAMP\\(3\\).*FOR UPDATE").WithArgs(op.ID, model.ResourceOperationRunning, op.WorkerToken, 1).WillReturnRows(operationRows(op))
	mock.ExpectExec("UPDATE `k8s_resource_operations` SET `error_code`=.*,`error_message`=.*,`finished_at`=UTC_TIMESTAMP\\(3\\),`lease_until`=.*,`status`=.*,`worker_token`=.*,`updated_at`=.* WHERE `id` = ").WithArgs("InvalidExecutorResult", "执行结果无法安全保存，需要核实实际资源状态", nil, model.ResourceOperationNeedsAttention, "", sqlmock.AnyArg(), op.ID).WillReturnResult(sqlmock.NewResult(0, 1))
	expectOperationEvent(mock, op, 3, "finished")
	mock.ExpectCommit()
	if err := s.finish(context.Background(), op, json.RawMessage("invalid token=private-data"), ResourceOperationSafeFailure("rejected", "无变更"), true); err != nil {
		t.Fatal(err)
	}
}

func TestResourceOperationRecoveryNeverReplaysOrUnlocks(t *testing.T) {
	db, mock := governanceAccessDB(t)
	s := NewResourceOperationService(db, nil)
	op := operationFixture()
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT .* FROM `k8s_resource_operations` WHERE status = \\? AND \\(lease_until IS NULL OR lease_until <= UTC_TIMESTAMP\\(3\\)\\).*FOR UPDATE SKIP LOCKED").WithArgs(model.ResourceOperationRunning, 1).WillReturnRows(operationRows(op))
	mock.ExpectExec("UPDATE `k8s_resource_operations` SET `error_code`=.*,`error_message`=.*,`finished_at`=UTC_TIMESTAMP\\(3\\),`lease_until`=.*,`status`=.*,`worker_token`=.*,`updated_at`=.* WHERE `id` = ").WithArgs("WorkerInterrupted", "执行租约已失效，结果需要核实；系统不会自动重放任务", nil, model.ResourceOperationNeedsAttention, "", sqlmock.AnyArg(), op.ID).WillReturnResult(sqlmock.NewResult(0, 1))
	expectOperationEvent(mock, op, 3, "interrupted")
	mock.ExpectCommit()
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT .*lease_until <= UTC_TIMESTAMP\\(3\\).*FOR UPDATE SKIP LOCKED").WithArgs(model.ResourceOperationRunning, 1).WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectRollback()
	if err := s.RecoverExpired(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestResourceOperationCancellationDoesNotMeanRollback(t *testing.T) {
	status, _, message := resourceOperationOutcome(context.Canceled, false)
	if status != model.ResourceOperationNeedsAttention || strings.Contains(message, "已回滚") {
		t.Fatal("cancelled write reported as safely rolled back")
	}
	status, _, _ = resourceOperationOutcome(context.Canceled, true)
	if status != model.ResourceOperationCancelled {
		t.Fatal("read-only cancellation should be terminal")
	}
	status, _, _ = resourceOperationOutcome(ResourceOperationSafeFailure("DryRunRejected", "未执行变更"), false)
	if status != model.ResourceOperationFailed {
		t.Fatal("known no-effect rejection became uncertain")
	}
}

func TestResourceOperationResolutionRequiresExplicitObservation(t *testing.T) {
	op := operationFixture()
	req := ResourceOperationResolutionRequest{Acknowledgement: "I_VERIFIED_EXTERNAL_STATE", ExecutionStopped: true, ExpectedTargetUID: op.Target.UID, ObservedUID: "actual-uid", ObservedResourceVersion: "12345"}
	if err := validateResourceResolution(op, req); err != nil {
		t.Fatal(err)
	}
	req.ExpectedTargetUID = "replacement"
	if validateResourceResolution(op, req) == nil {
		t.Fatal("wrong target incarnation acknowledged")
	}
	req.ExpectedTargetUID = op.Target.UID
	req.ObservedResourceVersion = ""
	if validateResourceResolution(op, req) == nil {
		t.Fatal("missing live observation accepted")
	}
	req.ResourceAbsent = true
	req.ObservedUID = ""
	if err := validateResourceResolution(op, req); err != nil {
		t.Fatal(err)
	}
	req.Acknowledgement = "yes"
	if validateResourceResolution(op, req) == nil {
		t.Fatal("implicit acknowledgement accepted")
	}
}

func TestResourceOperationBatchRejectedClustersArePersisted(t *testing.T) {
	db, mock := governanceAccessDB(t)
	operations := NewResourceOperationService(db, nil)
	inspections := NewInspectionService(db, nil)
	if err := RegisterInspectionOperationExecutor(operations, inspections); err != nil {
		t.Fatal(err)
	}
	expectGovernancePrincipal(mock, 77, false)
	mock.ExpectQuery("SELECT .* FROM `k8s_resource_inspection_batches` WHERE actor_id = \\? AND idempotency_key = \\?").WithArgs(uint(77), "batch-request", 1).WillReturnRows(sqlmock.NewRows([]string{"id"}))
	expectGovernanceDenied(mock, 77, 20, false)
	expectGovernanceDenied(mock, 77, 21, false)
	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO `k8s_resource_inspection_batches`").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO `k8s_resource_inspection_children`").WithArgs(sqlmock.AnyArg(), uint64(20), "", model.ResourceOperationFailed, "AccessDenied", "该集群未通过当前授权验证").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO `k8s_resource_inspection_children`").WithArgs(sqlmock.AnyArg(), uint64(21), "", model.ResourceOperationFailed, "AccessDenied", "该集群未通过当前授权验证").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	batch, err := inspections.StartInspectionBatch(context.Background(), operations, 77, InspectionBatchRequest{ClusterIDs: []uint64{21, 20}, IdempotencyKey: "batch-request"})
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.Children) != 2 || batch.Status != model.ResourceOperationFailed {
		t.Fatalf("denied targets disappeared or succeeded: %+v", batch)
	}
}

func TestResourceOperationBatchAggregationNeverHidesFailure(t *testing.T) {
	for _, tc := range []struct {
		statuses []string
		want     string
	}{
		{[]string{"Succeeded", "Failed"}, "PartialFailed"},
		{[]string{"Failed", "Failed"}, "Failed"},
		{[]string{"Succeeded", "NeedsAttention"}, "NeedsAttention"},
		{[]string{"Succeeded", "Cancelled"}, "PartialFailed"},
		{[]string{"Succeeded", "Succeeded"}, "Succeeded"},
	} {
		children := []model.ResourceOperationInspectionChild{}
		for _, status := range tc.statuses {
			children = append(children, model.ResourceOperationInspectionChild{Status: status})
		}
		if got := inspectionBatchStatus(children); got != tc.want {
			t.Fatalf("%v: got %s want %s", tc.statuses, got, tc.want)
		}
	}
	if _, _, err := normalizeInspectionBatch(InspectionBatchRequest{ClusterIDs: []uint64{20, 20}, IdempotencyKey: "one"}); err == nil {
		t.Fatal("duplicate clusters silently dropped")
	}
}

func TestResourceOperationPublicJSONOmitsPrivateExecutionMaterial(t *testing.T) {
	op := operationFixture()
	op.Result = json.RawMessage(`{"revision":2}`)
	b, err := json.Marshal(op)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"plan-one", "worker-one", "request-one", "target-hash", "payload", "workerToken"} {
		if strings.Contains(string(b), private) {
			t.Fatalf("private field %q leaked in public operation", private)
		}
	}
}
