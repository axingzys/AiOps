//go:build mysqlintegration

// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package operation

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const (
	mysqlFaultHelperEnvironment = "OPSHUB_OPERATION_MYSQL_PROCESS_HELPER"
	mysqlFaultWorkerEnvironment = "OPSHUB_OPERATION_MYSQL_PROCESS_WORKER_ID"
	mysqlFaultAction            = "integration.fault-recovery"
	mysqlFaultClusterID         = uint64(20)
	mysqlFaultLeaseTTL          = 1200 * time.Millisecond
	mysqlFaultHeartbeat         = 150 * time.Millisecond
)

// TestMySQLIntegrationWorkerProcessKillRecovery proves a process boundary that
// an in-memory Worker test cannot model. A child copy of the test binary claims
// and heartbeats an operation through MySQL, is killed with SIGKILL, and leaves
// no defer/cleanup path that could release its leases. After the database-clock
// lease expires, a second Worker takes the operation over and atomically writes
// Failed(RECOVERY_REQUIRED), its Event, audit outbox row, and persistent Hold.
func TestMySQLIntegrationWorkerProcessKillRecovery(t *testing.T) {
	db, sqlDB := openMySQLIntegrationDatabase(t)
	t.Cleanup(func() { _ = sqlDB.Close() })
	assertMySQLFaultDatabaseHasNoActiveOperations(t, db)

	fixture := insertMySQLFaultOperation(t, db, "process-kill")
	childWorkerID := "mysql-killed-worker-" + strings.ToLower(fixture.operation.UID[:8])
	recoveryWorkerID := "mysql-takeover-worker-" + strings.ToLower(fixture.operation.UID[:8])
	registerMySQLFaultCleanup(t, db, fixture, childWorkerID, recoveryWorkerID)

	var output bytes.Buffer
	command := exec.Command(os.Args[0], "-test.run=^TestMySQLIntegrationWorkerProcessKillHelper$", "-test.v", "-test.timeout=30s")
	command.Env = append(os.Environ(),
		mysqlFaultHelperEnvironment+"=1",
		mysqlFaultWorkerEnvironment+"="+childWorkerID,
	)
	command.Stdout = &output
	command.Stderr = &output
	if err := command.Start(); err != nil {
		t.Fatalf("start child Worker process: %v", err)
	}
	waitResult := make(chan error, 1)
	go func() { waitResult <- command.Wait() }()
	childWaited := false
	t.Cleanup(func() {
		if childWaited {
			return
		}
		_ = command.Process.Kill()
		<-waitResult
	})

	waitForMySQLFaultHeartbeat(t, db, fixture.operation.ID, childWorkerID)
	if err := command.Process.Kill(); err != nil {
		t.Fatalf("kill child Worker after durable heartbeat: %v", err)
	}
	if err := <-waitResult; err == nil {
		t.Fatalf("child Worker exited cleanly instead of being killed; output:\n%s", output.String())
	}
	childWaited = true

	assertMySQLFaultStillRunningWithoutTerminalBundle(t, db, fixture.operation.ID, fixture.scopeKey)
	waitForMySQLFaultLeaseExpiry(t, db, fixture.operation.ID)
	recoverMySQLFaultOperation(t, db, fixture, recoveryWorkerID)
	assertMySQLIntegrationTerminalBundle(t, db, fixture.operation.ID, fixture.scopeKey)
}

// TestMySQLIntegrationWorkerDatabaseDisconnectRecovery cuts every live TCP
// connection between a claimed Worker and MySQL and rejects reconnects. This
// exercises a real transport failure rather than returning a synthetic store
// error. Once the proxy is restored, the same sql.DB establishes a fresh MySQL
// connection, and another Worker recovers the still-durable Running row.
func TestMySQLIntegrationWorkerDatabaseDisconnectRecovery(t *testing.T) {
	db, directSQL := openMySQLIntegrationDatabase(t)
	t.Cleanup(func() { _ = directSQL.Close() })
	assertMySQLFaultDatabaseHasNoActiveOperations(t, db)

	fixture := insertMySQLFaultOperation(t, db, "database-disconnect")
	workerID := "mysql-disconnected-worker-" + strings.ToLower(fixture.operation.UID[:8])
	recoveryWorkerID := "mysql-reconnected-worker-" + strings.ToLower(fixture.operation.UID[:8])
	registerMySQLFaultCleanup(t, db, fixture, workerID, recoveryWorkerID)

	proxy, proxyDSN := newMySQLCutProxy(t, os.Getenv(mysqlIntegrationDSNEnvironment))
	proxyDB, proxySQL := openMySQLFaultProxyDatabase(t, proxyDSN)
	t.Cleanup(func() { _ = proxySQL.Close() })
	store, err := NewGormStore(proxyDB)
	if err != nil {
		t.Fatalf("create proxy-backed operation store: %v", err)
	}

	started := make(chan struct{})
	executor := &mysqlFaultExecutor{started: started, blockUntilCancelled: true}
	worker := newMySQLFaultWorker(t, store, executor, workerID)
	workerResult := make(chan error, 1)
	go func() { workerResult <- worker.PendingCycle(context.Background()) }()

	select {
	case <-started:
	case err := <-workerResult:
		t.Fatalf("Worker stopped before reaching mutation boundary: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("Worker did not reach mutation boundary")
	}
	waitForMySQLFaultHeartbeat(t, db, fixture.operation.ID, workerID)
	proxy.Cut()

	select {
	case err := <-workerResult:
		if err == nil {
			t.Fatal("Worker returned nil while MySQL transport was disconnected")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Worker did not stop after its MySQL heartbeat connection was cut")
	}
	assertMySQLFaultStillRunningWithoutTerminalBundle(t, db, fixture.operation.ID, fixture.scopeKey)

	proxy.Restore()
	pingCtx, pingCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer pingCancel()
	if err := proxySQL.PingContext(pingCtx); err != nil {
		t.Fatalf("re-establish MySQL connection through restored transport: %v", err)
	}
	waitForMySQLFaultLeaseExpiry(t, db, fixture.operation.ID)
	recoverMySQLFaultOperation(t, db, fixture, recoveryWorkerID)
	assertMySQLIntegrationTerminalBundle(t, db, fixture.operation.ID, fixture.scopeKey)
}

// TestMySQLIntegrationWorkerProcessKillHelper is executed only as a child test
// binary. The parent deliberately kills it while Execute is blocked, so no Go
// cleanup or cooperative Worker shutdown can alter the durable Running row.
func TestMySQLIntegrationWorkerProcessKillHelper(t *testing.T) {
	if os.Getenv(mysqlFaultHelperEnvironment) != "1" {
		t.Skip("subprocess helper")
	}
	workerID := strings.TrimSpace(os.Getenv(mysqlFaultWorkerEnvironment))
	if workerID == "" {
		t.Fatal("child Worker ID is required")
	}
	db, sqlDB := openMySQLIntegrationDatabase(t)
	defer sqlDB.Close()
	store, err := NewGormStore(db)
	if err != nil {
		t.Fatalf("create child operation store: %v", err)
	}
	executor := &mysqlFaultExecutor{blockUntilCancelled: true}
	worker := newMySQLFaultWorker(t, store, executor, workerID)
	if err := worker.PendingCycle(context.Background()); err != nil {
		t.Fatalf("child Worker cycle ended before parent kill: %v", err)
	}
	t.Fatal("child Worker unexpectedly completed its blocked executor")
}

type mysqlFaultFixture struct {
	operation model.Operation
	scopeKey  string
}

func insertMySQLFaultOperation(t *testing.T, db *gorm.DB, scenario string) mysqlFaultFixture {
	t.Helper()
	if err := db.Exec("INSERT IGNORE INTO k8s_clusters (id) VALUES (?)", mysqlFaultClusterID).Error; err != nil {
		t.Fatalf("insert isolated cluster prerequisite: %v", err)
	}
	operationUID := mustMySQLIntegrationUID(t)
	targetUID := mustMySQLIntegrationUID(t)
	scopeKey := "mysql-fault:" + scenario + ":" + targetUID
	now := time.Now().UTC().Truncate(time.Millisecond)
	operation := newMySQLIntegrationOperation(
		operationUID,
		targetUID,
		scopeKey,
		"mysql-fault-"+scenario+"-"+operationUID,
		"mysql-fault-"+scenario,
		901,
		now,
	)
	operation.Action = mysqlFaultAction
	clusterID := mysqlFaultClusterID
	operation.ClusterID = &clusterID
	if err := db.Create(&operation).Error; err != nil {
		t.Fatalf("insert %s fault operation: %v", scenario, err)
	}
	if err := db.Exec(
		"INSERT INTO k8s_operation_integration_targets (scope_key, state) VALUES (?, ?)",
		scopeKey,
		"Pending",
	).Error; err != nil {
		t.Fatalf("insert %s target fixture: %v", scenario, err)
	}
	return mysqlFaultFixture{operation: operation, scopeKey: scopeKey}
}

func registerMySQLFaultCleanup(t *testing.T, db *gorm.DB, fixture mysqlFaultFixture, workerIDs ...string) {
	t.Helper()
	t.Cleanup(func() {
		cleanupMySQLIntegrationRows(t, db, fixture.scopeKey, []uint64{fixture.operation.ID})
		if err := db.Where("worker_id IN ?", workerIDs).Delete(&gormIsolatedKindSealClaim{}).Error; err != nil {
			t.Errorf("clean isolated Worker seal claims: %v", err)
		}
	})
}

func assertMySQLFaultDatabaseHasNoActiveOperations(t *testing.T, db *gorm.DB) {
	t.Helper()
	var count int64
	if err := db.Model(&model.Operation{}).
		Where("status IN ?", []model.OperationStatus{model.OperationStatusPending, model.OperationStatusRunning}).
		Count(&count).Error; err != nil {
		t.Fatalf("count active operations: %v", err)
	}
	if count != 0 {
		t.Fatalf("dedicated MySQL fault database is not isolated: found %d active operations", count)
	}
}

func waitForMySQLFaultHeartbeat(
	t *testing.T,
	db *gorm.DB,
	operationID uint64,
	workerID string,
) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var operation model.Operation
		if err := db.Where("id = ?", operationID).Take(&operation).Error; err != nil {
			t.Fatalf("read operation while waiting for heartbeat: %v", err)
		}
		if operation.Status == model.OperationStatusRunning && operation.LeaseOwner != nil &&
			*operation.LeaseOwner == workerID && operation.StartedAt != nil && operation.HeartbeatAt != nil &&
			operation.HeartbeatAt.After(*operation.StartedAt) {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("operation %d did not persist a post-claim heartbeat for Worker %q", operationID, workerID)
}

func waitForMySQLFaultLeaseExpiry(t *testing.T, db *gorm.DB, operationID uint64) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var expired int
		if err := db.Raw(`SELECT CASE
  WHEN lease_expires_at IS NOT NULL AND lease_expires_at <= NOW(3) THEN 1
  ELSE 0
END AS expired
FROM k8s_addon_operations WHERE id = ?`, operationID).Scan(&expired).Error; err != nil {
			t.Fatalf("check operation lease expiry: %v", err)
		}
		if expired == 1 {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("operation %d lease did not expire on the MySQL clock", operationID)
}

func assertMySQLFaultStillRunningWithoutTerminalBundle(t *testing.T, db *gorm.DB, operationID uint64, scopeKey string) {
	t.Helper()
	var operation model.Operation
	if err := db.Where("id = ?", operationID).Take(&operation).Error; err != nil {
		t.Fatalf("load interrupted operation: %v", err)
	}
	if operation.Status != model.OperationStatusRunning || operation.FinishedAt != nil || operation.LeaseOwner == nil {
		t.Fatalf("interrupted operation = %s finished=%v owner=%v, want durable Running lease", operation.Status, operation.FinishedAt, operation.LeaseOwner)
	}
	var holdCount, eventCount, outboxCount int64
	if err := db.Model(&model.RecoveryHold{}).Where("scope_key = ?", scopeKey).Count(&holdCount).Error; err != nil {
		t.Fatalf("count premature recovery holds: %v", err)
	}
	if err := db.Model(&model.OperationEvent{}).Where("operation_id = ?", operationID).Count(&eventCount).Error; err != nil {
		t.Fatalf("count premature terminal events: %v", err)
	}
	if err := db.Model(&model.AuditOutbox{}).Where("operation_id = ?", operationID).Count(&outboxCount).Error; err != nil {
		t.Fatalf("count premature audit outboxes: %v", err)
	}
	if holdCount != 0 || eventCount != 0 || outboxCount != 0 {
		t.Fatalf("interruption leaked partial terminal bundle: holds=%d events=%d outbox=%d", holdCount, eventCount, outboxCount)
	}
}

func recoverMySQLFaultOperation(t *testing.T, db *gorm.DB, fixture mysqlFaultFixture, workerID string) {
	t.Helper()
	store, err := NewGormStore(db.Session(&gorm.Session{NewDB: true}))
	if err != nil {
		t.Fatalf("create recovery operation store: %v", err)
	}
	executor := &mysqlFaultExecutor{finalizeFailureState: "RecoveryHeld"}
	worker := newMySQLFaultWorker(t, store, executor, workerID)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := worker.RecoverCycle(ctx); err != nil {
		t.Fatalf("recover interrupted operation: %v", err)
	}
	var operation model.Operation
	if err := db.Where("id = ?", fixture.operation.ID).Take(&operation).Error; err != nil {
		t.Fatalf("reload recovered operation: %v", err)
	}
	if operation.Status == model.OperationStatusRunning {
		t.Fatalf("recovery left operation %d permanently Running", operation.ID)
	}
}

type mysqlFaultExecutor struct {
	isolateTarget        *IsolatedKindTargetGate
	started              chan struct{}
	startedOnce          sync.Once
	blockUntilCancelled  bool
	finalizeFailureState string
}

func (executor *mysqlFaultExecutor) VerifyIsolatedKindTargetBinding(target *IsolatedKindTargetGate) error {
	if executor == nil || target == nil || executor.isolateTarget != target {
		return ErrIsolatedKindTargetNotTrusted
	}
	return nil
}

func (executor *mysqlFaultExecutor) Execute(ctx context.Context, guard ExecutionGuard, _ model.Operation) (ExecutionResult, error) {
	if err := guard.Check(ctx, GuardRequest{Stage: GuardStageBeforeMutation}); err != nil {
		return ExecutionResult{}, err
	}
	if executor.started != nil {
		executor.startedOnce.Do(func() { close(executor.started) })
	}
	if executor.blockUntilCancelled {
		<-ctx.Done()
		return ExecutionResult{}, ctx.Err()
	}
	return ExecutionResult{}, errors.New("fault executor must not report a synthetic success")
}

func (*mysqlFaultExecutor) Recover(context.Context, ExecutionGuard, model.Operation) (RecoveryDecision, error) {
	return RecoveryDecision{
		Disposition: RecoveryRequiresOperator,
		Failure: SanitizedFailure{
			Code:             "INTERRUPTED_PROCESS_OUTCOME_UNKNOWN",
			Message:          "The interrupted external operation requires operator recovery.",
			OutcomeUncertain: true,
		},
	}, nil
}

func (*mysqlFaultExecutor) FinalizeSuccess(context.Context, DBTX, model.Operation, ExecutionResult) error {
	return errors.New("fault executor must not finalize a synthetic success")
}

func (executor *mysqlFaultExecutor) FinalizeFailure(ctx context.Context, tx DBTX, operation model.Operation, _ SanitizedFailure) error {
	if executor.finalizeFailureState == "" {
		return nil
	}
	result := tx.GormDB().WithContext(ctx).Exec(
		"UPDATE k8s_operation_integration_targets SET state = ? WHERE scope_key = ?",
		executor.finalizeFailureState,
		operation.ScopeKey,
	)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("finalize fault target state: rows=%d", result.RowsAffected)
	}
	return nil
}

func newMySQLFaultWorker(t *testing.T, store Store, executor *mysqlFaultExecutor, workerID string) *Worker {
	t.Helper()
	target := newMySQLFaultTargetGate(t, workerID)
	executor.isolateTarget = target
	registry := NewExecutorRegistry()
	if err := registry.Register(mysqlFaultAction, executor); err != nil {
		t.Fatalf("register fault executor: %v", err)
	}
	manager := &fakeLeaseManager{lease: &fakeExecutionLease{}, isolatedTarget: target}
	worker, err := NewWorker(WorkerConfig{
		Environment:        WorkerEnvironmentIsolated,
		WorkerID:           workerID,
		IsolatedKindTarget: target,
		BatchSize:          1,
		LeaseTTL:           mysqlFaultLeaseTTL,
		HeartbeatInterval:  mysqlFaultHeartbeat,
		CleanupTimeout:     time.Second,
	}, store, registry, manager, newTestSealedExecutionGuard(t, nil))
	if err != nil {
		t.Fatalf("construct MySQL fault Worker: %v", err)
	}
	return worker
}

func newMySQLFaultTargetGate(t *testing.T, workerID string) *IsolatedKindTargetGate {
	t.Helper()
	// The durable seal ledger stores DATETIME(3). Bind the signed expiry to the
	// same precision so a read-back cannot differ only in sub-millisecond data.
	now := time.Now().UTC().Truncate(time.Millisecond)
	seed := sha256.Sum256([]byte("mysql-fault-target:" + workerID))
	privateKey := ed25519.NewKeyFromSeed(seed[:])
	publicKey := privateKey.Public().(ed25519.PublicKey)
	sealID := sha256.Sum256([]byte("mysql-fault-seal:" + workerID))
	claims := IsolatedKindTargetSealClaims{
		SchemaVersion:      IsolatedKindTargetSealSchema,
		Issuer:             IsolatedKindTargetSealIssuer,
		Audience:           IsolatedKindTargetSealAudience,
		TargetProvider:     IsolatedKindTargetProvider,
		SealID:             hex.EncodeToString(sealID[:]),
		TrustedKeyID:       IsolatedKindTargetTrustedKeyID(publicKey),
		WorkerID:           workerID,
		ClusterID:          mysqlFaultClusterID,
		ClusterUID:         "kind-mysql-fault-cluster",
		APIServer:          "https://127.0.0.1:6443",
		CASHA256:           strings.Repeat("a", 64),
		Context:            "kind-opshub-mysql-fault-ci",
		CredentialIdentity: "mysql-fault-writer",
		CredentialVersion:  "mysql-fault-writer-v1",
		CredentialSHA256:   strings.Repeat("c", 64),
		KubeconfigSHA256:   strings.Repeat("b", 64),
		IssuedAt:           now.Add(-time.Minute),
		ExpiresAt:          now.Add(5 * time.Minute),
	}
	payload, err := IsolatedKindTargetSealPayload(claims)
	if err != nil {
		t.Fatalf("encode fault target seal: %v", err)
	}
	seal := SignedIsolatedKindTargetSeal{
		Claims:    claims,
		Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(privateKey, payload)),
	}
	content, err := json.Marshal(seal)
	if err != nil {
		t.Fatalf("marshal fault target seal: %v", err)
	}
	digest := sha256.Sum256(content)
	source := &memoryIsolatedKindTargetSource{
		seal:   seal,
		digest: hex.EncodeToString(digest[:]),
		observation: isolatedKindTargetObservation{
			ClusterUID:         claims.ClusterUID,
			APIServer:          claims.APIServer,
			CASHA256:           claims.CASHA256,
			Context:            claims.Context,
			CredentialIdentity: claims.CredentialIdentity,
			CredentialVersion:  claims.CredentialVersion,
			CredentialSHA256:   claims.CredentialSHA256,
			KubeconfigSHA256:   claims.KubeconfigSHA256,
		},
	}
	return &IsolatedKindTargetGate{
		source:       source,
		trustedKey:   publicKey,
		trustedKeyID: IsolatedKindTargetTrustedKeyID(publicKey),
		now:          func() time.Time { return time.Now().UTC() },
	}
}

type mysqlCutProxy struct {
	listener net.Listener
	network  string
	address  string

	mu      sync.Mutex
	enabled bool
	closed  bool
	conns   map[net.Conn]struct{}
}

func newMySQLCutProxy(t *testing.T, rawDSN string) (*mysqlCutProxy, string) {
	t.Helper()
	safeDSN, err := validatedMySQLIntegrationDSN(strings.TrimSpace(rawDSN))
	if err != nil {
		t.Fatalf("refuse unsafe MySQL proxy DSN: %v", err)
	}
	configuration, err := mysqldriver.ParseDSN(safeDSN)
	if err != nil {
		t.Fatalf("parse MySQL proxy DSN: %v", err)
	}
	if configuration.Net != "tcp" || !isLoopbackMySQLAddress(configuration.Addr) {
		t.Fatalf("MySQL fault proxy requires an explicit loopback TCP target, got %s(%s)", configuration.Net, configuration.Addr)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for MySQL fault proxy: %v", err)
	}
	proxy := &mysqlCutProxy{
		listener: listener,
		network:  configuration.Net,
		address:  configuration.Addr,
		enabled:  true,
		conns:    make(map[net.Conn]struct{}),
	}
	go proxy.serve()
	t.Cleanup(proxy.Close)

	configuration.Net = "tcp"
	configuration.Addr = listener.Addr().String()
	configuration.Timeout = time.Second
	configuration.ReadTimeout = time.Second
	configuration.WriteTimeout = time.Second
	return proxy, configuration.FormatDSN()
}

func isLoopbackMySQLAddress(address string) bool {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return strings.EqualFold(host, "localhost") || (ip != nil && ip.IsLoopback())
}

func (proxy *mysqlCutProxy) serve() {
	for {
		client, err := proxy.listener.Accept()
		if err != nil {
			return
		}
		proxy.mu.Lock()
		enabled := proxy.enabled && !proxy.closed
		proxy.mu.Unlock()
		if !enabled {
			_ = client.Close()
			continue
		}
		upstream, err := net.DialTimeout(proxy.network, proxy.address, time.Second)
		if err != nil {
			_ = client.Close()
			continue
		}
		proxy.mu.Lock()
		if !proxy.enabled || proxy.closed {
			proxy.mu.Unlock()
			_ = client.Close()
			_ = upstream.Close()
			continue
		}
		proxy.conns[client] = struct{}{}
		proxy.conns[upstream] = struct{}{}
		proxy.mu.Unlock()
		proxy.bridge(client, upstream)
	}
}

func (proxy *mysqlCutProxy) bridge(client, upstream net.Conn) {
	var closeOnce sync.Once
	closeBoth := func() {
		closeOnce.Do(func() {
			_ = client.Close()
			_ = upstream.Close()
			proxy.mu.Lock()
			delete(proxy.conns, client)
			delete(proxy.conns, upstream)
			proxy.mu.Unlock()
		})
	}
	go func() {
		_, _ = io.Copy(upstream, client)
		closeBoth()
	}()
	go func() {
		_, _ = io.Copy(client, upstream)
		closeBoth()
	}()
}

func (proxy *mysqlCutProxy) Cut() {
	proxy.mu.Lock()
	proxy.enabled = false
	connections := make([]net.Conn, 0, len(proxy.conns))
	for connection := range proxy.conns {
		connections = append(connections, connection)
	}
	proxy.mu.Unlock()
	for _, connection := range connections {
		_ = connection.Close()
	}
}

func (proxy *mysqlCutProxy) Restore() {
	proxy.mu.Lock()
	if !proxy.closed {
		proxy.enabled = true
	}
	proxy.mu.Unlock()
}

func (proxy *mysqlCutProxy) Close() {
	proxy.mu.Lock()
	if proxy.closed {
		proxy.mu.Unlock()
		return
	}
	proxy.closed = true
	proxy.enabled = false
	connections := make([]net.Conn, 0, len(proxy.conns))
	for connection := range proxy.conns {
		connections = append(connections, connection)
	}
	proxy.mu.Unlock()
	_ = proxy.listener.Close()
	for _, connection := range connections {
		_ = connection.Close()
	}
}

func openMySQLFaultProxyDatabase(t *testing.T, dsn string) (*gorm.DB, *sql.DB) {
	t.Helper()
	sqlDB, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatalf("open proxy MySQL connection: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)
	pingCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := sqlDB.PingContext(pingCtx); err != nil {
		_ = sqlDB.Close()
		t.Fatalf("ping proxy MySQL connection: %v", err)
	}
	db, err := gorm.Open(mysql.New(mysql.Config{
		Conn:                      sqlDB,
		SkipInitializeWithVersion: true,
	}), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		_ = sqlDB.Close()
		t.Fatalf("initialize proxy GORM connection: %v", err)
	}
	return db, sqlDB
}
