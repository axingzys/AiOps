// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package operation

import (
	"context"
	"database/sql/driver"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestMySQLClaimQueriesUseSkipLockedAndBoundedCandidateSelection(t *testing.T) {
	for name, query := range map[string]string{
		"pending": pendingCandidateSQL,
		"expired": expiredCandidateSQL,
	} {
		t.Run(name, func(t *testing.T) {
			normalized := strings.ToUpper(strings.Join(strings.Fields(query), " "))
			if !strings.Contains(normalized, "FOR UPDATE SKIP LOCKED") {
				t.Fatalf("claim query does not use MySQL 8 SKIP LOCKED: %s", normalized)
			}
			if !strings.Contains(normalized, "LIMIT 1") {
				t.Fatalf("claim query is not individually bounded: %s", normalized)
			}
			if !strings.Contains(normalized, "NOW(3)") {
				t.Fatalf("claim query does not use database time: %s", normalized)
			}
		})
	}
}

func TestLeaseCheckRequiresDBLeaseAndFencingToken(t *testing.T) {
	normalized := strings.ToLower(strings.Join(strings.Fields(leaseCheckSQL), " "))
	for _, required := range []string{
		"operation_row.lease_owner = ?",
		"operation_row.lease_token = ?",
		"operation_row.lease_expires_at > now(3)",
		"lock_row.operation_id = operation_row.id",
		"lock_row.lease_owner = ?",
		"lock_row.lease_token = ?",
		"lock_row.fencing_token = ?",
		"lock_row.lease_expires_at > now(3)",
	} {
		if !strings.Contains(normalized, required) {
			t.Errorf("lease CAS query missing %q: %s", required, normalized)
		}
	}
}

func TestCancellationCheckIsBoundToCompleteLeaseIdentity(t *testing.T) {
	normalized := strings.ToLower(strings.Join(strings.Fields(cancellationCheckSQL), " "))
	for _, required := range []string{
		"operation_row.cancel_requested_at is not null",
		"operation_row.status = 'running'",
		"operation_row.lease_owner = ?",
		"operation_row.lease_token = ?",
		"operation_row.lease_expires_at > now(3)",
		"lock_row.operation_id = operation_row.id",
		"lock_row.lease_owner = ?",
		"lock_row.lease_token = ?",
		"lock_row.fencing_token = ?",
		"lock_row.lease_expires_at > now(3)",
	} {
		if !strings.Contains(normalized, required) {
			t.Errorf("cancellation query missing %q: %s", required, normalized)
		}
	}
}

func TestGormStoreCancellationReadFailsClosedWhenLeaseIsStale(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewGormStore(db)
	if err != nil {
		t.Fatal(err)
	}
	claim := testClaim(41, "install", false)
	query := regexp.QuoteMeta(cancellationCheckSQL)
	args := []driver.Value{
		claim.Operation.ID, claim.Lease.WorkerID, claim.Lease.LeaseToken,
		claim.Lease.WorkerID, claim.Lease.LeaseToken, claim.Lease.FencingToken,
	}
	mock.ExpectQuery(query).WithArgs(args...).WillReturnRows(sqlmock.NewRows([]string{"requested"}).AddRow(true))
	requested, err := store.CancellationRequested(context.Background(), claim)
	if err != nil || !requested {
		t.Fatalf("CancellationRequested() requested=%v err=%v", requested, err)
	}

	mock.ExpectQuery(query).WithArgs(args...).WillReturnRows(sqlmock.NewRows([]string{"requested"}))
	requested, err = store.CancellationRequested(context.Background(), claim)
	if requested || !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("stale CancellationRequested() requested=%v err=%v, want ErrLeaseLost", requested, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestGormStoreIsolatedKindSealReplayLedgerIsAtomicAndFailClosed(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewGormStore(db)
	if err != nil {
		t.Fatal(err)
	}
	claim := isolatedKindSealReplayClaim{
		SealID: strings.Repeat("a", 64), SealDigest: strings.Repeat("b", 64), WorkerID: "kind-worker-01",
		ClusterID: 20, ClusterUID: "kind-cluster-uid", CredentialIdentity: "capability-writer",
		CredentialVersion: "kind-writer-v1", CredentialSHA256: strings.Repeat("c", 64),
		KubeconfigSHA256: strings.Repeat("d", 64), ClaimedAt: time.Date(2026, 9, 5, 12, 0, 0, 0, time.UTC),
		ExpiresAt: time.Date(2026, 9, 5, 12, 10, 0, 0, time.UTC),
	}
	insert := "INSERT INTO k8s_addon_isolated_kind_seal_claims"
	insertArgs := []driver.Value{
		claim.SealID, claim.SealDigest, claim.WorkerID, claim.ClusterID, claim.ClusterUID,
		claim.CredentialIdentity, claim.CredentialVersion, claim.CredentialSHA256, claim.KubeconfigSHA256, claim.ExpiresAt,
	}
	mock.ExpectExec(insert).WithArgs(insertArgs...).WillReturnResult(sqlmock.NewResult(0, 1))
	if err := store.claimIsolatedKindSeal(context.Background(), claim); err != nil {
		t.Fatalf("first durable claim error = %v", err)
	}

	// The primary-key INSERT is the one atomic replay decision across every
	// process and Pod; no process-local preflight read is allowed.
	mock.ExpectExec(insert).WithArgs(insertArgs...).WillReturnError(errors.New("duplicate primary key"))
	if err := store.claimIsolatedKindSeal(context.Background(), claim); !errors.Is(err, ErrIsolatedKindTargetNotTrusted) {
		t.Fatalf("duplicate durable claim error = %v, want ErrIsolatedKindTargetNotTrusted", err)
	}

	selectClaim := "SELECT seal_id, seal_digest, worker_id, cluster_id, cluster_uid"
	rows := func() *sqlmock.Rows {
		return sqlmock.NewRows([]string{
			"seal_id", "seal_digest", "worker_id", "cluster_id", "cluster_uid", "credential_identity",
			"credential_version", "credential_sha256", "kubeconfig_sha256", "claimed_at", "expires_at",
		}).AddRow(
			claim.SealID, claim.SealDigest, claim.WorkerID, claim.ClusterID, claim.ClusterUID, claim.CredentialIdentity,
			claim.CredentialVersion, claim.CredentialSHA256, claim.KubeconfigSHA256, claim.ClaimedAt, claim.ExpiresAt,
		)
	}
	mock.ExpectQuery(selectClaim).WithArgs(claim.SealID).WillReturnRows(rows())
	verification := claim
	verification.ClaimedAt = time.Time{}
	if err := store.verifyIsolatedKindSealClaim(context.Background(), verification); err != nil {
		t.Fatalf("durable verification error = %v", err)
	}

	mock.ExpectQuery(selectClaim).WithArgs(claim.SealID).WillReturnRows(rows())
	verification.CredentialIdentity = "different-writer"
	if err := store.verifyIsolatedKindSealClaim(context.Background(), verification); !errors.Is(err, ErrIsolatedKindTargetNotTrusted) {
		t.Fatalf("changed durable binding error = %v, want ErrIsolatedKindTargetNotTrusted", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestGormStoreTerminalTargetEventAndOutboxShareOneTransaction(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewGormStore(db)
	if err != nil {
		t.Fatal(err)
	}
	claim := testClaim(42, "install", false)
	now := time.Date(2026, 9, 5, 12, 0, 0, 0, time.UTC)

	mock.ExpectBegin()
	mock.ExpectQuery("SELECT NOW\\(3\\)").WillReturnRows(sqlmock.NewRows([]string{"now"}).AddRow(now))
	mock.ExpectQuery("SELECT \\* FROM `k8s_addon_engine_ownership`.*FOR UPDATE").
		WillReturnRows(sqlmock.NewRows([]string{"scope_key", "owner", "ownership_epoch"}).
			AddRow(claim.Lease.ScopeKey, model.EngineOwnerNew, 1))
	mock.ExpectQuery("SELECT \\* FROM `k8s_addon_operations`.*FOR UPDATE").
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "uid", "target_type", "target_uid", "scope_key", "status", "lease_owner", "lease_token",
			"lease_expires_at", "request_id", "operator_id", "operator_name",
		}).AddRow(
			claim.Operation.ID, claim.Operation.UID, claim.Operation.TargetType, claim.Operation.TargetUID, claim.Operation.ScopeKey,
			model.OperationStatusRunning, claim.Lease.WorkerID, claim.Lease.LeaseToken, now.Add(time.Minute),
			claim.Operation.RequestID, claim.Operation.OperatorID, claim.Operation.OperatorName,
		))
	mock.ExpectQuery("SELECT \\* FROM `k8s_addon_operation_locks`.*FOR UPDATE").
		WillReturnRows(sqlmock.NewRows([]string{"scope_key", "operation_id", "lease_owner", "lease_token", "fencing_token", "lease_expires_at"}).
			AddRow(claim.Lease.ScopeKey, claim.Operation.ID, claim.Lease.WorkerID, claim.Lease.LeaseToken, claim.Lease.FencingToken, now.Add(time.Minute)))
	mock.ExpectExec("UPDATE k8s_test_target SET state = .*WHERE id =").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("UPDATE `k8s_addon_operations` SET").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("SELECT COALESCE\\(MAX\\(sequence\\), 0\\) FROM `k8s_addon_operation_events`").
		WillReturnRows(sqlmock.NewRows([]string{"sequence"}).AddRow(2))
	mock.ExpectExec("INSERT INTO `k8s_addon_operation_events`").WillReturnResult(sqlmock.NewResult(3, 1))
	mock.ExpectExec("INSERT INTO `k8s_addon_audit_outbox`").WillReturnError(errors.New("outbox unavailable"))
	mock.ExpectRollback()

	err = store.Finalize(context.Background(), claim, TerminalState{
		Status: model.OperationStatusSucceeded, Phase: "Completed",
		EventCode: "OPERATION_SUCCEEDED", EventMessage: "Operation completed successfully.",
	}, func(_ context.Context, tx DBTX, _ model.Operation) error {
		return tx.GormDB().Exec("UPDATE k8s_test_target SET state = ? WHERE id = ?", "Installed", 1).Error
	})
	if err == nil || !strings.Contains(err.Error(), "outbox unavailable") {
		t.Fatalf("Finalize() error = %v, want outbox rollback", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestGormStoreTerminalTransactionRejectsLateOwnershipEpoch(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewGormStore(db)
	if err != nil {
		t.Fatal(err)
	}
	claim := testClaim(43, "installation.resolveRecovery", false)
	claim.Operation.OwnershipEpoch = 7
	now := time.Date(2026, 9, 5, 12, 30, 0, 0, time.UTC)

	mock.ExpectBegin()
	mock.ExpectQuery("SELECT NOW\\(3\\)").WillReturnRows(sqlmock.NewRows([]string{"now"}).AddRow(now))
	mock.ExpectQuery("SELECT \\* FROM `k8s_addon_engine_ownership`.*FOR UPDATE").
		WithArgs(claim.Lease.ScopeKey, 1).
		WillReturnRows(sqlmock.NewRows([]string{"scope_key", "owner", "ownership_epoch"}).
			AddRow(claim.Lease.ScopeKey, model.EngineOwnerNew, 8))
	mock.ExpectRollback()

	err = store.Finalize(context.Background(), claim, TerminalState{
		Status: model.OperationStatusFailed, Phase: "RecoveryRequired",
		EventCode: "RECOVERY_REQUIRED", EventMessage: "Recovery is required.",
		Failure: SanitizedFailure{Code: "RECOVERY_REQUIRED", OutcomeUncertain: true}, RecoveryHold: true,
	}, nil)
	if !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("Finalize() error = %v, want ErrLeaseLost", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestGormStoreClaimsCancellationWithoutConsumingAttempt(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewGormStore(db)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 9, 5, 12, 0, 0, 0, time.UTC)
	cancelledAt := now.Add(-time.Second)
	operationID := uint64(43)
	scope := "cluster:20/release:loki"
	token := "00000000-0000-4000-8000-000000000043"

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(pendingCandidateSQL)).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(operationID))
	mock.ExpectQuery("SELECT \\* FROM `k8s_addon_operations`.*status = .*LIMIT").
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "uid", "target_type", "target_uid", "scope_key", "status", "attempt", "max_attempts",
			"cancel_requested_at", "not_before", "request_id", "operator_id", "operator_name",
		}).AddRow(
			operationID, "01K4D7S3NS2AW9E5D0Y4H3V1Q8", "installation", "01K4D7S3NS2AW9E5D0Y4H3V1Q9", scope,
			model.OperationStatusPending, 2, 3, cancelledAt, now.Add(-time.Minute), "request-43", 42, "operator",
		))
	mock.ExpectQuery("SELECT NOW\\(3\\)").WillReturnRows(sqlmock.NewRows([]string{"now"}).AddRow(now))
	mock.ExpectQuery("SELECT \\* FROM `k8s_addon_operation_locks`.*FOR UPDATE NOWAIT").
		WillReturnRows(sqlmock.NewRows([]string{"scope_key", "operation_id", "lease_owner", "lease_token", "fencing_token", "lease_expires_at", "heartbeat_at", "updated_at"}).
			AddRow(scope, 1, "old-worker", "old-token", 8, now.Add(-time.Minute), now.Add(-time.Minute), now.Add(-time.Minute)))
	mock.ExpectExec("UPDATE `k8s_addon_operation_locks` SET").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("UPDATE `k8s_addon_operations` SET").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	claims, err := store.ClaimPending(context.Background(), ClaimRequest{
		WorkerID: "worker-cancel", Limit: 1, LeaseTTL: DefaultLeaseTTL,
		NewLeaseToken: func() (string, error) { return token, nil },
	})
	if err != nil {
		t.Fatalf("ClaimPending() error = %v", err)
	}
	if len(claims) != 1 {
		t.Fatalf("claims = %d, want 1", len(claims))
	}
	claim := claims[0]
	if claim.Operation.Attempt != 2 || claim.Operation.ExecutionPhase != "Cancelling" || claim.Operation.StartedAt != nil {
		t.Fatalf("cancel claim attempt=%d phase=%q started=%v", claim.Operation.Attempt, claim.Operation.ExecutionPhase, claim.Operation.StartedAt)
	}
	if claim.Lease.FencingToken != 9 || claim.Lease.LeaseToken != token {
		t.Fatalf("cancel claim fencing = %#v", claim.Lease)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestNormalizeClaimRequestCapsBatchAndUsesProtocolDefaults(t *testing.T) {
	request, err := normalizeClaimRequest(ClaimRequest{WorkerID: "worker-a", Limit: 500})
	if err != nil {
		t.Fatalf("normalizeClaimRequest() error = %v", err)
	}
	if request.Limit != MaximumBatchSize {
		t.Fatalf("limit = %d, want %d", request.Limit, MaximumBatchSize)
	}
	if request.LeaseTTL != DefaultLeaseTTL {
		t.Fatalf("lease ttl = %s, want %s", request.LeaseTTL, DefaultLeaseTTL)
	}
	if request.DefaultMaxAttempts != DefaultMaxAttempts {
		t.Fatalf("max attempts = %d, want %d", request.DefaultMaxAttempts, DefaultMaxAttempts)
	}
	if token, err := request.NewLeaseToken(); err != nil || token == "" {
		t.Fatalf("default token source returned token=%q err=%v", token, err)
	}
	if delay := request.BusyDelay(); delay != DefaultBusyDelayMin {
		t.Fatalf("default busy delay = %s, want %s", delay, DefaultBusyDelayMin)
	}
}

func TestNormalizeClaimRequestRejectsMissingWorker(t *testing.T) {
	if _, err := normalizeClaimRequest(ClaimRequest{}); err == nil {
		t.Fatal("normalizeClaimRequest() accepted an empty worker id")
	}
	zero := uint64(0)
	if _, err := normalizeClaimRequest(ClaimRequest{WorkerID: "worker-a", ClusterID: &zero}); err == nil {
		t.Fatal("normalizeClaimRequest() accepted a zero cluster id")
	}
}

func TestScopedCandidateSQLBindsSealedCluster(t *testing.T) {
	clusterID := uint64(20)
	query, args := scopedCandidateSQL(pendingCandidateSQL, pendingCandidateForClusterSQL, &clusterID)
	if query != pendingCandidateForClusterSQL || len(args) != 1 || args[0] != clusterID {
		t.Fatalf("scoped candidate query=%q args=%v", query, args)
	}
	query, args = scopedCandidateSQL(pendingCandidateSQL, pendingCandidateForClusterSQL, nil)
	if query != pendingCandidateSQL || len(args) != 0 {
		t.Fatalf("unscoped candidate query=%q args=%v", query, args)
	}
}

func TestBusyDelayAlwaysStaysWithinOneToThirtySeconds(t *testing.T) {
	for _, input := range []time.Duration{-time.Second, 0, time.Second, 14 * time.Second, 30 * time.Second, time.Minute} {
		got := boundedDelay(input, DefaultBusyDelayMin, DefaultBusyDelayMax)
		if got < DefaultBusyDelayMin || got > DefaultBusyDelayMax {
			t.Fatalf("boundedDelay(%s) = %s", input, got)
		}
	}
	for index := 0; index < 100; index++ {
		got := (cryptoBusyDelay{}).Delay(DefaultBusyDelayMin, DefaultBusyDelayMax)
		if got < DefaultBusyDelayMin || got > DefaultBusyDelayMax {
			t.Fatalf("crypto jitter = %s, want [%s,%s]", got, DefaultBusyDelayMin, DefaultBusyDelayMax)
		}
	}
}

func TestRecoveryHoldCanOnlyAccompanyFailedRecoveryRequired(t *testing.T) {
	valid := TerminalState{
		Status:       model.OperationStatusFailed,
		Phase:        "RecoveryRequired",
		EventCode:    "RECOVERY_REQUIRED",
		EventMessage: "Recovery is required.",
		Failure:      SanitizedFailure{Code: "RECOVERY_REQUIRED"},
		RecoveryHold: true,
	}
	if err := validateTerminalState(valid); err != nil {
		t.Fatalf("validateTerminalState(valid) error = %v", err)
	}

	invalid := valid
	invalid.Status = model.OperationStatusSucceeded
	if err := validateTerminalState(invalid); err == nil {
		t.Fatal("validateTerminalState() allowed a hold on success")
	}
	invalid = valid
	invalid.Failure.Code = "API_TIMEOUT"
	if err := validateTerminalState(invalid); err == nil {
		t.Fatal("validateTerminalState() allowed a non-recovery failure hold")
	}
}

func TestOnlyJSONObjectPayloadsReachPersistentJSONColumns(t *testing.T) {
	tests := map[string]string{
		"":              "{}",
		"not json":      "{}",
		`["array"]`:     "{}",
		`{"safe":true}`: `{"safe":true}`,
	}
	for input, want := range tests {
		if got := validJSONObject(input); got != want {
			t.Errorf("validJSONObject(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestGormStoreImplementsPersistentStoreContract(t *testing.T) {
	var _ Store = (*GormStore)(nil)
	if _, err := NewGormStore(nil); err == nil {
		t.Fatal("NewGormStore(nil) unexpectedly succeeded")
	}
	if _, err := NewGormStore(&gorm.DB{}); err == nil {
		t.Fatal("NewGormStore(non-MySQL) unexpectedly succeeded")
	}
}
