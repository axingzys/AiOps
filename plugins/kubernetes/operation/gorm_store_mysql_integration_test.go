//go:build mysqlintegration

// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package operation

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const (
	mysqlIntegrationDSNEnvironment = "OPSHUB_CAPABILITY_MYSQL_DSN"
	mysqlIntegrationDatabase       = "opshub_capability_ci"
)

type mysqlClaimResult struct {
	store  *GormStore
	claims []Claim
	err    error
}

// TestMySQLIntegrationGormStoreFencingAndAtomicRecovery exercises behavior that
// SQLite and SQL mocks cannot prove: MySQL 8 SKIP LOCKED, concurrent scope
// fencing, expired-lease takeover, and the all-or-nothing terminal bundle.
//
// The test refuses to connect unless the literal database component of the DSN
// is opshub_capability_ci. It then verifies SELECT DATABASE() before applying
// the forward-only production operation migration. This makes an accidentally
// supplied development or production DSN fail closed before any DDL runs.
func TestMySQLIntegrationGormStoreFencingAndAtomicRecovery(t *testing.T) {
	db, sqlDB := openMySQLIntegrationDatabase(t)
	t.Cleanup(func() {
		if err := sqlDB.Close(); err != nil {
			t.Errorf("close MySQL integration connection: %v", err)
		}
	})

	var activeOperations int64
	if err := db.Model(&model.Operation{}).
		Where("status IN ?", []model.OperationStatus{model.OperationStatusPending, model.OperationStatusRunning}).
		Count(&activeOperations).Error; err != nil {
		t.Fatalf("count pre-existing active operations: %v", err)
	}
	if activeOperations != 0 {
		t.Fatalf("dedicated MySQL integration database is not isolated: found %d active operations", activeOperations)
	}

	operationUIDA := mustMySQLIntegrationUID(t)
	operationUIDB := mustMySQLIntegrationUID(t)
	targetUID := mustMySQLIntegrationUID(t)
	scopeKey := "mysqlintegration:" + targetUID
	requestPrefix := "mysqlintegration-" + operationUIDA
	now := time.Now().UTC().Truncate(time.Millisecond)

	operations := []model.Operation{
		newMySQLIntegrationOperation(operationUIDA, targetUID, scopeKey, requestPrefix+"-a", "idempotency-a", 101, now),
		newMySQLIntegrationOperation(operationUIDB, targetUID, scopeKey, requestPrefix+"-b", "idempotency-b", 102, now),
	}
	for index := range operations {
		if err := db.Create(&operations[index]).Error; err != nil {
			t.Fatalf("insert pending operation %d: %v", index, err)
		}
	}
	if err := db.Exec(
		"INSERT INTO k8s_operation_integration_targets (scope_key, state) VALUES (?, ?)",
		scopeKey,
		"Pending",
	).Error; err != nil {
		t.Fatalf("insert integration target: %v", err)
	}
	t.Cleanup(func() {
		cleanupMySQLIntegrationRows(t, db, scopeKey, []uint64{operations[0].ID, operations[1].ID})
	})

	storeA, err := NewGormStore(db.Session(&gorm.Session{NewDB: true}))
	if err != nil {
		t.Fatalf("create first GormStore: %v", err)
	}
	storeB, err := NewGormStore(db.Session(&gorm.Session{NewDB: true}))
	if err != nil {
		t.Fatalf("create second GormStore: %v", err)
	}

	claimRequest := func(workerID, leaseToken string) ClaimRequest {
		return ClaimRequest{
			WorkerID:           workerID,
			Limit:              1,
			LeaseTTL:           DefaultLeaseTTL,
			DefaultMaxAttempts: DefaultMaxAttempts,
			NewLeaseToken: func() (string, error) {
				return leaseToken, nil
			},
			BusyDelay: func() time.Duration { return DefaultBusyDelayMin },
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Force two independent store instances to race over two pending rows in
	// the same scope. SKIP LOCKED can expose a different candidate to each
	// transaction, but the stable scope lock must let exactly one proceed.
	start := make(chan struct{})
	var ready sync.WaitGroup
	ready.Add(2)
	results := make(chan mysqlClaimResult, 2)
	claimConcurrently := func(store *GormStore, request ClaimRequest) {
		defer func() {
			if recovered := recover(); recovered != nil {
				results <- mysqlClaimResult{store: store, err: fmt.Errorf("claim panic: %v", recovered)}
			}
		}()
		ready.Done()
		<-start
		claims, claimErr := store.ClaimPending(ctx, request)
		results <- mysqlClaimResult{store: store, claims: claims, err: claimErr}
	}
	go claimConcurrently(storeA, claimRequest("mysql-worker-a", "00000000-0000-4000-8000-00000000000a"))
	go claimConcurrently(storeB, claimRequest("mysql-worker-b", "00000000-0000-4000-8000-00000000000b"))
	ready.Wait()
	close(start)

	claimResults := []mysqlClaimResult{<-results, <-results}
	var winningResult *mysqlClaimResult
	claimedCount := 0
	for index := range claimResults {
		result := &claimResults[index]
		if result.err != nil {
			t.Fatalf("concurrent ClaimPending failed: %v", result.err)
		}
		claimedCount += len(result.claims)
		if len(result.claims) == 1 {
			winningResult = result
		}
	}
	if claimedCount != 1 || winningResult == nil {
		t.Fatalf("same-scope claims = %d, want exactly one", claimedCount)
	}
	originalClaim := winningResult.claims[0]
	if originalClaim.Lease.FencingToken != 1 {
		t.Fatalf("initial fencing token = %d, want 1", originalClaim.Lease.FencingToken)
	}

	var persistedOperations []model.Operation
	if err := db.Where("id IN ?", []uint64{operations[0].ID, operations[1].ID}).Find(&persistedOperations).Error; err != nil {
		t.Fatalf("reload claimed operations: %v", err)
	}
	runningCount := 0
	pendingCount := 0
	for _, operation := range persistedOperations {
		switch operation.Status {
		case model.OperationStatusRunning:
			runningCount++
		case model.OperationStatusPending:
			pendingCount++
		}
	}
	if runningCount != 1 || pendingCount != 1 {
		t.Fatalf("same-scope persisted states: running=%d pending=%d, want 1/1", runningCount, pendingCount)
	}

	var originalLock model.OperationLock
	if err := db.Where("scope_key = ?", scopeKey).Take(&originalLock).Error; err != nil {
		t.Fatalf("load initial scope lock: %v", err)
	}
	if originalLock.OperationID != originalClaim.Operation.ID || originalLock.LeaseToken != originalClaim.Lease.LeaseToken {
		t.Fatalf("initial scope lock does not fence the winning operation")
	}

	// Expire both halves of the DB lease using the database clock, then recover
	// through the other store. The old complete identity must be fenced out.
	if err := db.Transaction(func(tx *gorm.DB) error {
		if result := tx.Model(&model.Operation{}).
			Where("id = ?", originalClaim.Operation.ID).
			Updates(map[string]any{
				"lease_expires_at": gorm.Expr("DATE_SUB(NOW(3), INTERVAL 5 SECOND)"),
				"updated_at":       gorm.Expr("NOW(3)"),
			}); result.Error != nil || result.RowsAffected != 1 {
			if result.Error != nil {
				return result.Error
			}
			return fmt.Errorf("expire operation lease: rows=%d", result.RowsAffected)
		}
		result := tx.Model(&model.OperationLock{}).
			Where("scope_key = ?", scopeKey).
			Updates(map[string]any{
				"lease_expires_at": gorm.Expr("DATE_SUB(NOW(3), INTERVAL 5 SECOND)"),
				"updated_at":       gorm.Expr("NOW(3)"),
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return fmt.Errorf("expire scope lock: rows=%d", result.RowsAffected)
		}
		return nil
	}); err != nil {
		t.Fatalf("expire claimed lease: %v", err)
	}

	recoveryStore := storeB
	if winningResult.store == storeB {
		recoveryStore = storeA
	}
	recoveredClaims, err := recoveryStore.ClaimExpired(ctx, claimRequest(
		"mysql-recovery-worker",
		"00000000-0000-4000-8000-00000000000c",
	))
	if err != nil {
		t.Fatalf("ClaimExpired: %v", err)
	}
	if len(recoveredClaims) != 1 {
		t.Fatalf("recovered claims = %d, want 1", len(recoveredClaims))
	}
	recoveredClaim := recoveredClaims[0]
	if !recoveredClaim.Recovery {
		t.Fatal("expired claim is not marked as recovery")
	}
	if recoveredClaim.Operation.ID != originalClaim.Operation.ID {
		t.Fatalf("recovered operation id = %d, want %d", recoveredClaim.Operation.ID, originalClaim.Operation.ID)
	}
	if recoveredClaim.Lease.FencingToken != originalClaim.Lease.FencingToken+1 {
		t.Fatalf("recovery fencing token = %d, want %d", recoveredClaim.Lease.FencingToken, originalClaim.Lease.FencingToken+1)
	}
	if err := winningResult.store.CheckLease(ctx, originalClaim); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("old lease CheckLease error = %v, want ErrLeaseLost", err)
	}

	staleFinalizeState := TerminalState{
		Status:       model.OperationStatusSucceeded,
		Phase:        "Succeeded",
		EventCode:    "OPERATION_SUCCEEDED",
		EventMessage: "stale worker must not commit",
		Result:       ExecutionResult{SummaryJSONRedacted: `{}`},
	}
	err = winningResult.store.Finalize(ctx, originalClaim, staleFinalizeState, func(_ context.Context, tx DBTX, _ model.Operation) error {
		return tx.GormDB().Exec(
			"UPDATE k8s_operation_integration_targets SET state = ? WHERE scope_key = ?",
			"StaleCommitted",
			scopeKey,
		).Error
	})
	if !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("stale Finalize error = %v, want ErrLeaseLost", err)
	}
	assertMySQLIntegrationTargetState(t, db, scopeKey, "Pending")

	recoveryFailure := SanitizedFailure{
		Code:                "RECOVERY_REQUIRED",
		Message:             "external outcome is indeterminate",
		DetailsJSONRedacted: `{"reason":"mysql-integration"}`,
		OutcomeUncertain:    true,
	}
	recoveryState := TerminalState{
		Status:       model.OperationStatusFailed,
		Phase:        "RecoveryRequired",
		EventCode:    "RECOVERY_REQUIRED",
		EventMessage: "manual recovery is required",
		Failure:      recoveryFailure,
		RecoveryHold: true,
	}

	// First prove rollback: a target mutation followed by a finalizer error may
	// not leak the target update, terminal operation, Event, Hold, or outbox.
	forcedRollback := errors.New("forced integration finalizer rollback")
	err = recoveryStore.Finalize(ctx, recoveredClaim, recoveryState, func(_ context.Context, tx DBTX, _ model.Operation) error {
		if updateErr := tx.GormDB().Exec(
			"UPDATE k8s_operation_integration_targets SET state = ? WHERE scope_key = ?",
			"ShouldRollback",
			scopeKey,
		).Error; updateErr != nil {
			return updateErr
		}
		return forcedRollback
	})
	if !errors.Is(err, forcedRollback) {
		t.Fatalf("forced rollback Finalize error = %v, want sentinel", err)
	}
	assertMySQLIntegrationTargetState(t, db, scopeKey, "Pending")
	assertMySQLIntegrationRunningBundle(t, db, recoveredClaim.Operation.ID, scopeKey)

	// Now commit the exact same target update and terminal bookkeeping. All
	// records must become visible together and releasing the lease must not
	// release the persistent recovery hold.
	err = recoveryStore.Finalize(ctx, recoveredClaim, recoveryState, func(_ context.Context, tx DBTX, _ model.Operation) error {
		result := tx.GormDB().Exec(
			"UPDATE k8s_operation_integration_targets SET state = ? WHERE scope_key = ?",
			"RecoveryHeld",
			scopeKey,
		)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return fmt.Errorf("finalize integration target: rows=%d", result.RowsAffected)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("commit recovery-required terminal bundle: %v", err)
	}
	assertMySQLIntegrationTerminalBundle(t, db, recoveredClaim.Operation.ID, scopeKey)
	if err := recoveryStore.CheckLease(ctx, recoveredClaim); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("released recovery lease CheckLease error = %v, want ErrLeaseLost", err)
	}

	var holdAfterRelease model.RecoveryHold
	if err := db.Where("scope_key = ?", scopeKey).Take(&holdAfterRelease).Error; err != nil {
		t.Fatalf("reload hold after lease release: %v", err)
	}
	if holdAfterRelease.Status != model.RecoveryHoldStatusActive || holdAfterRelease.SourceOperationID != recoveredClaim.Operation.ID {
		t.Fatalf("lease release altered recovery hold: status=%q source=%d", holdAfterRelease.Status, holdAfterRelease.SourceOperationID)
	}
}

func TestMySQLIntegrationDSNGuard(t *testing.T) {
	t.Parallel()

	unsafeDSNs := []string{
		"root:test@tcp(127.0.0.1:3306)/opshub",
		"root:test@tcp(127.0.0.1:3306)/",
		"root:test@tcp(127.0.0.1:3306)",
	}
	for _, unsafeDSN := range unsafeDSNs {
		if _, err := validatedMySQLIntegrationDSN(unsafeDSN); err == nil {
			t.Fatalf("unsafe DSN %q was accepted", unsafeDSN)
		}
	}

	safeDSN, err := validatedMySQLIntegrationDSN(
		"root:test@tcp(127.0.0.1:3306)/opshub_capability_ci?charset=utf8mb4",
	)
	if err != nil {
		t.Fatalf("dedicated CI DSN was rejected: %v", err)
	}
	for _, requiredOption := range []string{"loc=UTC", "multiStatements=true", "parseTime=true"} {
		if !strings.Contains(safeDSN, requiredOption) {
			t.Fatalf("validated DSN is missing %q", requiredOption)
		}
	}
}

func openMySQLIntegrationDatabase(t *testing.T) (*gorm.DB, *sql.DB) {
	t.Helper()

	rawDSN := strings.TrimSpace(os.Getenv(mysqlIntegrationDSNEnvironment))
	if rawDSN == "" {
		t.Skipf("%s is not configured", mysqlIntegrationDSNEnvironment)
	}
	safeDSN, err := validatedMySQLIntegrationDSN(rawDSN)
	if err != nil {
		t.Fatalf("refuse unsafe MySQL integration DSN: %v", err)
	}

	sqlDB, err := sql.Open("mysql", safeDSN)
	if err != nil {
		t.Fatalf("open MySQL integration database: %v", err)
	}
	sqlDB.SetMaxOpenConns(8)
	sqlDB.SetMaxIdleConns(8)
	sqlDB.SetConnMaxLifetime(2 * time.Minute)

	connected := false
	t.Cleanup(func() {
		if !connected {
			_ = sqlDB.Close()
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := sqlDB.PingContext(ctx); err != nil {
		t.Fatalf("ping MySQL integration database: %v", err)
	}

	var selectedDatabase string
	if err := sqlDB.QueryRowContext(ctx, "SELECT DATABASE()").Scan(&selectedDatabase); err != nil {
		t.Fatalf("verify selected MySQL database: %v", err)
	}
	if selectedDatabase != mysqlIntegrationDatabase {
		t.Fatalf("refuse selected database %q; require %q", selectedDatabase, mysqlIntegrationDatabase)
	}
	var serverVersion string
	if err := sqlDB.QueryRowContext(ctx, "SELECT VERSION()").Scan(&serverVersion); err != nil {
		t.Fatalf("read MySQL server version: %v", err)
	}
	serverVersionLower := strings.ToLower(serverVersion)
	if !strings.HasPrefix(serverVersionLower, "8.") || strings.Contains(serverVersionLower, "mariadb") {
		t.Fatalf("MySQL 8 is required, server reported %q", serverVersion)
	}

	if err := applyMySQLIntegrationDDL(ctx, sqlDB); err != nil {
		t.Fatalf("apply capability-v2 operation migration: %v", err)
	}

	db, err := gorm.Open(mysql.New(mysql.Config{
		Conn:                      sqlDB,
		SkipInitializeWithVersion: true,
	}), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("initialize GORM MySQL integration database: %v", err)
	}
	connected = true
	return db, sqlDB
}

func validatedMySQLIntegrationDSN(rawDSN string) (string, error) {
	// A go-sql-driver/mysql DSN ends its transport/account component at the
	// final slash. Looking for the query only after that slash also permits '?'
	// in a password without weakening the literal database-name check.
	databaseSeparator := strings.LastIndex(rawDSN, "/")
	if databaseSeparator < 0 || databaseSeparator == len(rawDSN)-1 {
		return "", errors.New("DSN must include an explicit database")
	}
	databaseAndQuery := rawDSN[databaseSeparator+1:]
	queryOffset := strings.Index(databaseAndQuery, "?")
	databaseName := databaseAndQuery
	rawQuery := ""
	if queryOffset >= 0 {
		databaseName = databaseAndQuery[:queryOffset]
		rawQuery = databaseAndQuery[queryOffset+1:]
	}
	if databaseName != mysqlIntegrationDatabase {
		return "", fmt.Errorf("database is %q; require %q", databaseName, mysqlIntegrationDatabase)
	}
	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		return "", fmt.Errorf("parse DSN query: %w", err)
	}
	query.Set("parseTime", "true")
	query.Set("multiStatements", "true")
	query.Set("loc", "UTC")
	return rawDSN[:databaseSeparator+1] + databaseName + "?" + query.Encode(), nil
}

func applyMySQLIntegrationDDL(ctx context.Context, sqlDB *sql.DB) error {
	// Migration M1 correctly references the pre-existing cluster inventory. A
	// fresh CI database only needs its key definition because these tests keep
	// cluster_id NULL and never model a real cluster.
	if _, err := sqlDB.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS k8s_clusters (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  PRIMARY KEY (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`); err != nil {
		return fmt.Errorf("create cluster prerequisite: %w", err)
	}

	_, currentFile, _, ok := runtime.Caller(0)
	if !ok {
		return errors.New("resolve integration test source path")
	}
	for _, migrationName := range []string{
		"20260905_01_create_capability_v2_operation_tables.sql",
		"20260905_11_create_capability_v2_isolated_seal_ledger.sql",
	} {
		migrationPath := filepath.Join(filepath.Dir(currentFile), "..", "migrations", migrationName)
		migration, err := os.ReadFile(migrationPath)
		if err != nil {
			return fmt.Errorf("read production migration %s: %w", migrationName, err)
		}
		if _, err := sqlDB.ExecContext(ctx, string(migration)); err != nil {
			return fmt.Errorf("execute production migration %s: %w", migrationName, err)
		}
	}

	if _, err := sqlDB.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS k8s_operation_integration_targets (
  scope_key VARCHAR(512) NOT NULL,
  state VARCHAR(32) NOT NULL,
  PRIMARY KEY (scope_key)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`); err != nil {
		return fmt.Errorf("create integration target fixture: %w", err)
	}
	return nil
}

func newMySQLIntegrationOperation(
	uid string,
	targetUID string,
	scopeKey string,
	requestID string,
	idempotencyKey string,
	operatorID uint64,
	now time.Time,
) model.Operation {
	return model.Operation{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: uid},
		TargetType:           "integration-target",
		TargetUID:            targetUID,
		Action:               "integration.test",
		ScopeKey:             scopeKey,
		Status:               model.OperationStatusPending,
		ExecutionPhase:       "Pending",
		RequestID:            requestID,
		IdempotencyKey:       idempotencyKey,
		RequestHash:          strings.Repeat("a", 64),
		CommandJSONRedacted:  `{}`,
		DesiredGeneration:    1,
		OwnershipEpoch:       1,
		MaxAttempts:          DefaultMaxAttempts,
		NotBefore:            now.Add(-time.Second),
		ErrorDetailsJSON:     `{}`,
		OperatorID:           operatorID,
		OperatorName:         "mysql-integration-operator",
		CapabilityV2Timestamps: model.CapabilityV2Timestamps{
			CreatedAt: now,
			UpdatedAt: now,
		},
	}
}

func mustMySQLIntegrationUID(t *testing.T) string {
	t.Helper()
	uid, err := capability.NewUID()
	if err != nil {
		t.Fatalf("generate capability UID: %v", err)
	}
	return uid
}

func assertMySQLIntegrationTargetState(t *testing.T, db *gorm.DB, scopeKey, expected string) {
	t.Helper()
	var state string
	if err := db.Raw(
		"SELECT state FROM k8s_operation_integration_targets WHERE scope_key = ?",
		scopeKey,
	).Scan(&state).Error; err != nil {
		t.Fatalf("read integration target: %v", err)
	}
	if state != expected {
		t.Fatalf("integration target state = %q, want %q", state, expected)
	}
}

func assertMySQLIntegrationRunningBundle(t *testing.T, db *gorm.DB, operationID uint64, scopeKey string) {
	t.Helper()
	if err := db.Transaction(func(tx *gorm.DB) error {
		var operation model.Operation
		if err := tx.Where("id = ?", operationID).Take(&operation).Error; err != nil {
			return err
		}
		if operation.Status != model.OperationStatusRunning || operation.ExecutionPhase != "Recovering" {
			return fmt.Errorf("operation after rollback = %s/%s, want Running/Recovering", operation.Status, operation.ExecutionPhase)
		}
		var holdCount, eventCount, outboxCount int64
		if err := tx.Model(&model.RecoveryHold{}).Where("scope_key = ?", scopeKey).Count(&holdCount).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.OperationEvent{}).Where("operation_id = ?", operationID).Count(&eventCount).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.AuditOutbox{}).Where("operation_id = ?", operationID).Count(&outboxCount).Error; err != nil {
			return err
		}
		if holdCount != 0 || eventCount != 0 || outboxCount != 0 {
			return fmt.Errorf("rolled-back bundle leaked rows: holds=%d events=%d outbox=%d", holdCount, eventCount, outboxCount)
		}
		return nil
	}); err != nil {
		t.Fatalf("verify rolled-back terminal bundle: %v", err)
	}
}

func assertMySQLIntegrationTerminalBundle(t *testing.T, db *gorm.DB, operationID uint64, scopeKey string) {
	t.Helper()
	if err := db.Transaction(func(tx *gorm.DB) error {
		var operation model.Operation
		if err := tx.Where("id = ?", operationID).Take(&operation).Error; err != nil {
			return err
		}
		if operation.Status != model.OperationStatusFailed || operation.ExecutionPhase != "RecoveryRequired" || operation.ErrorCode == nil || *operation.ErrorCode != "RECOVERY_REQUIRED" || operation.FinishedAt == nil {
			return fmt.Errorf("invalid terminal operation: status=%s phase=%s code=%v finished=%v", operation.Status, operation.ExecutionPhase, operation.ErrorCode, operation.FinishedAt)
		}

		var hold model.RecoveryHold
		if err := tx.Where("scope_key = ?", scopeKey).Take(&hold).Error; err != nil {
			return err
		}
		if hold.Status != model.RecoveryHoldStatusActive || hold.ReasonCode != "RECOVERY_REQUIRED" || hold.SourceOperationID != operationID || hold.ReleasedAt != nil {
			return fmt.Errorf("invalid recovery hold: status=%s reason=%s source=%d released=%v", hold.Status, hold.ReasonCode, hold.SourceOperationID, hold.ReleasedAt)
		}

		var events []model.OperationEvent
		if err := tx.Where("operation_id = ?", operationID).Find(&events).Error; err != nil {
			return err
		}
		if len(events) != 1 || events[0].Code != "RECOVERY_REQUIRED" || events[0].Level != "error" {
			return fmt.Errorf("invalid terminal events: %#v", events)
		}

		var outboxes []model.AuditOutbox
		if err := tx.Where("operation_id = ?", operationID).Find(&outboxes).Error; err != nil {
			return err
		}
		if len(outboxes) != 1 || outboxes[0].EventType != "OperationFailed" || outboxes[0].DeliveryStatus != "Pending" {
			return fmt.Errorf("invalid terminal outbox rows: %#v", outboxes)
		}

		var lock model.OperationLock
		if err := tx.Where("scope_key = ?", scopeKey).Take(&lock).Error; err != nil {
			return err
		}
		if lock.LeaseOwner != "" || lock.LeaseToken != "" {
			return fmt.Errorf("terminal scope lease was not released: owner=%q token=%q", lock.LeaseOwner, lock.LeaseToken)
		}

		var targetState string
		if err := tx.Raw(
			"SELECT state FROM k8s_operation_integration_targets WHERE scope_key = ?",
			scopeKey,
		).Scan(&targetState).Error; err != nil {
			return err
		}
		if targetState != "RecoveryHeld" {
			return fmt.Errorf("terminal target state = %q, want RecoveryHeld", targetState)
		}
		return nil
	}); err != nil {
		t.Fatalf("verify committed terminal bundle: %v", err)
	}
}

func cleanupMySQLIntegrationRows(t *testing.T, db *gorm.DB, scopeKey string, operationIDs []uint64) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("operation_id IN ?", operationIDs).Delete(&model.AuditOutbox{}).Error; err != nil {
			return err
		}
		if err := tx.Where("scope_key = ?", scopeKey).Delete(&model.RecoveryHold{}).Error; err != nil {
			return err
		}
		if err := tx.Where("operation_id IN ?", operationIDs).Delete(&model.OperationEvent{}).Error; err != nil {
			return err
		}
		if err := tx.Where("scope_key = ?", scopeKey).Delete(&model.OperationLock{}).Error; err != nil {
			return err
		}
		if err := tx.Where("id IN ?", operationIDs).Delete(&model.Operation{}).Error; err != nil {
			return err
		}
		return tx.Exec(
			"DELETE FROM k8s_operation_integration_targets WHERE scope_key = ?",
			scopeKey,
		).Error
	})
	if err != nil {
		t.Errorf("clean MySQL integration rows: %v", err)
	}
}
