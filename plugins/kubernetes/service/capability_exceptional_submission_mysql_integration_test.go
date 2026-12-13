//go:build mysqlintegration

// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/lifecycle"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/operation"
	gormmysql "gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type exceptionalMySQLBindingProvider struct {
	bindings map[string]CapabilityPreflightExecutionBinding
}

func (provider exceptionalMySQLBindingProvider) GetExecutionBindingForOperationSubmission(
	_ context.Context,
	clusterID, actorID uint64,
	token string,
) (CapabilityPreflightExecutionBinding, error) {
	binding, ok := provider.bindings[token]
	if !ok || binding.ClusterID != clusterID || binding.ActorID != actorID {
		return CapabilityPreflightExecutionBinding{}, ErrCapabilityPreflightNotFound
	}
	return binding, nil
}

type exceptionalMySQLFixture struct {
	db            *gorm.DB
	clusterID     uint64
	repository    model.Repository
	artifact      model.Artifact
	packageRow    model.Package
	version       model.PackageVersion
	installation  model.Installation
	ownership     model.EngineOwnership
	baseOperation model.Operation
	baseRevision  model.Revision
	legacyAddon   model.ClusterAddon
	mapping       model.MigrationMapping
	packageKey    string
	scopeKey      string
	now           time.Time
}

// TestMySQLExceptionalOperationTransactions proves the properties SQL mocks
// cannot: the ownership CAS rolls back with every dependent row, an uncertain
// migration failure leaves New ownership in place and creates a durable Hold,
// and recovery submission reserves that Hold without manually seeding either
// the migration Operation or its recovery evidence.
func TestMySQLExceptionalOperationTransactions(t *testing.T) {
	db := openExceptionalMySQL(t)
	applyExceptionalMySQLDDL(t, db)
	fixture := seedExceptionalMySQLFixture(t, db)
	t.Cleanup(func() { cleanupExceptionalMySQLFixture(t, fixture) })

	migrationToken := "ownership-migration-token"
	migrationRequest, migrationBinding, migrationSpec, migrationReceipt := buildExceptionalMigrationRequest(t, fixture, migrationToken)
	provider := exceptionalMySQLBindingProvider{bindings: map[string]CapabilityPreflightExecutionBinding{
		migrationToken: migrationBinding,
	}}
	gate := NewStaticKindCapabilityOperationSubmissionGate(CapabilityOperationSubmissionTarget{
		ClusterID: fixture.clusterID, PackageKey: fixture.packageKey,
	})
	migrationService, err := newCapabilityOwnershipMigrationSubmissionServiceForTest(db, provider, gate)
	if err != nil {
		t.Fatal(err)
	}

	// A bridge-aware legacy task blocks the handoff and leaves every row intact.
	legacyTask := model.ClusterAddonTask{
		TaskID: mustExceptionalMySQLUID(t), ClusterID: fixture.clusterID, AddonKey: migrationSpec.LegacyAddonKey,
		Action: "upgrade", Status: "Running", OperatorID: 7, CreatedAt: fixture.now, UpdatedAt: fixture.now,
	}
	if err := db.Create(&legacyTask).Error; err != nil {
		t.Fatalf("create active legacy task: %v", err)
	}
	fakeSpec := migrationSpec
	fakeSpec.LegacyAddonKey = "fake-key"
	fakeRequest, fakeBinding, _, fakeReceipt := buildExceptionalRequest(
		t, fixture, "fake-legacy-key-token", capability.ActionInstallationMigrate, 8, fakeSpec,
	)
	provider.bindings["fake-legacy-key-token"] = fakeBinding
	if _, err := migrationService.Submit(context.Background(), fakeRequest); !errors.Is(err, ErrCapabilityOwnershipMigrationLineage) {
		t.Fatalf("migration with client-selected fake legacy key error = %v", err)
	}
	assertExceptionalSubmissionAbsent(t, db, fixture.scopeKey, fakeRequest.IdempotencyKey, fakeReceipt.ID)
	assertExceptionalOwnershipState(t, db, fixture.scopeKey, model.EngineOwnerLegacy, 7, 1)
	if _, err := migrationService.Submit(context.Background(), migrationRequest); !errors.Is(err, ErrCapabilityOwnershipMigrationBusy) {
		t.Fatalf("migration with active legacy task error = %v", err)
	}
	if err := db.Unscoped().Delete(&legacyTask).Error; err != nil {
		t.Fatalf("delete active legacy task: %v", err)
	}
	assertExceptionalOwnershipState(t, db, fixture.scopeKey, model.EngineOwnerLegacy, 7, 1)

	issue := model.MigrationIssue{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: mustExceptionalMySQLUID(t)},
		SourceTable:          fixture.mapping.SourceTable, SourcePK: fixture.mapping.SourcePK, SourceFragment: "record",
		ClusterID: &fixture.clusterID, ReasonCode: "LEGACY_MANAGED_INSTALLATION_REQUIRES_REVIEW",
		EvidenceJSONRedacted: `{}`, Severity: "Warning", ResolutionStatus: "Unresolved",
		CapabilityV2Timestamps: model.CapabilityV2Timestamps{CreatedAt: fixture.now, UpdatedAt: fixture.now},
	}
	if err := db.Create(&issue).Error; err != nil {
		t.Fatalf("create unresolved migration issue: %v", err)
	}
	if _, err := migrationService.Submit(context.Background(), migrationRequest); !errors.Is(err, ErrCapabilityOwnershipMigrationLineage) {
		t.Fatalf("migration with unresolved mapping issue error = %v", err)
	}
	assertExceptionalOwnershipState(t, db, fixture.scopeKey, model.EngineOwnerLegacy, 7, 1)
	if err := db.Model(&issue).Updates(map[string]any{
		"resolution_status": "Resolved", "resolved_by": uint64(42), "resolved_at": fixture.now,
		"resolution_note": "live Helm inventory reviewed and matched",
	}).Error; err != nil {
		t.Fatalf("resolve migration issue: %v", err)
	}

	if err := db.Model(&model.ClusterAddon{}).Where("id = ?", fixture.legacyAddon.ID).Update("status", "InventoryChanged").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := migrationService.Submit(context.Background(), migrationRequest); !errors.Is(err, ErrCapabilityOwnershipMigrationLineage) {
		t.Fatalf("migration with changed legacy inventory error = %v", err)
	}
	assertExceptionalOwnershipState(t, db, fixture.scopeKey, model.EngineOwnerLegacy, 7, 1)
	if err := db.Model(&model.ClusterAddon{}).Where("id = ?", fixture.legacyAddon.ID).Update("status", fixture.legacyAddon.Status).Error; err != nil {
		t.Fatal(err)
	}

	// Force a failure after all records were written. Returning an error from the
	// caller transaction must undo owner, generation, Operation/Event/outbox and
	// receipt consumption together.
	mutation, err := normalizeCapabilityOperationSubmission(migrationRequest)
	if err != nil {
		t.Fatal(err)
	}
	mutation.Binding = migrationBinding
	forcedRollback := errors.New("forced post-outbox rollback")
	err = db.Transaction(func(tx *gorm.DB) error {
		if _, _, _, submitErr := submitCapabilityOwnershipMigrationTransaction(
			context.Background(), tx, mutation, migrationBinding, migrationSpec,
		); submitErr != nil {
			return submitErr
		}
		return forcedRollback
	})
	if !errors.Is(err, forcedRollback) {
		t.Fatalf("forced migration rollback error = %v", err)
	}
	assertExceptionalOwnershipState(t, db, fixture.scopeKey, model.EngineOwnerLegacy, 7, 1)
	assertExceptionalSubmissionAbsent(t, db, fixture.scopeKey, migrationRequest.IdempotencyKey, migrationReceipt.ID)

	migrationResult, err := migrationService.Submit(context.Background(), migrationRequest)
	if err != nil {
		t.Fatalf("submit ownership migration: %v", err)
	}
	if migrationResult.Replayed || migrationResult.Status != model.OperationStatusPending {
		t.Fatalf("migration result = %#v", migrationResult)
	}
	assertExceptionalOwnershipState(t, db, fixture.scopeKey, model.EngineOwnerNew, 8, 2)
	assertExceptionalSubmissionBundle(t, db, fixture.scopeKey, migrationRequest.IdempotencyKey, migrationReceipt.ID)
	replay, err := migrationService.Submit(context.Background(), migrationRequest)
	if err != nil || !replay.Replayed || replay.OperationID != migrationResult.OperationID {
		t.Fatalf("migration replay = %#v, error = %v", replay, err)
	}

	// Claim and fail the real migration Operation through the durable store. Its
	// uncertain terminal transaction creates the Hold while a DB finalizer proves
	// ownership is still New/8. There is no path which changes it back to Legacy.
	store, err := operation.NewGormStore(db)
	if err != nil {
		t.Fatal(err)
	}
	claims, err := store.ClaimPending(context.Background(), operation.ClaimRequest{
		WorkerID: "ownership-mysql-worker", ClusterID: &fixture.clusterID, Limit: 1,
		Now: time.Now().UTC(), LeaseTTL: operation.DefaultLeaseTTL,
		DefaultMaxAttempts: operation.DefaultMaxAttempts,
		NewLeaseToken:      func() (string, error) { return "11111111-1111-4111-8111-111111111111", nil },
		BusyDelay:          func() time.Duration { return time.Second },
	})
	if err != nil || len(claims) != 1 || claims[0].Operation.UID != migrationResult.OperationID {
		t.Fatalf("claim migration = %#v, error = %v", claims, err)
	}
	failure := operation.SanitizedFailure{
		Code: "RECOVERY_REQUIRED", Message: "Migration outcome is intentionally uncertain in the integration test.",
		DetailsJSONRedacted: `{}`, OutcomeUncertain: true,
	}
	err = store.Finalize(context.Background(), claims[0], operation.TerminalState{
		Status: model.OperationStatusFailed, Phase: "RecoveryRequired", EventCode: "OPERATION_RECOVERY_REQUIRED",
		EventMessage: "Migration requires recovery.", Failure: failure, RecoveryHold: true,
	}, func(_ context.Context, tx operation.DBTX, durable model.Operation) error {
		var current model.EngineOwnership
		if err := tx.GormDB().Where("scope_key = ?", durable.ScopeKey).Take(&current).Error; err != nil {
			return err
		}
		if current.Owner != model.EngineOwnerNew || current.OwnershipEpoch != 8 {
			return fmt.Errorf("migration failure attempted ownership rollback: %#v", current)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("finalize uncertain migration: %v", err)
	}
	assertExceptionalOwnershipState(t, db, fixture.scopeKey, model.EngineOwnerNew, 8, 2)

	recoveryToken := "recovery-submission-token"
	recoveryRequest, recoveryBinding, recoveryReceipt := buildExceptionalRecoveryRequest(t, fixture, recoveryToken)
	provider.bindings[recoveryToken] = recoveryBinding
	recoveryService, err := newCapabilityRecoverySubmissionServiceForTest(db, provider, gate)
	if err != nil {
		t.Fatal(err)
	}
	recoveryMutation, err := normalizeCapabilityOperationSubmission(recoveryRequest)
	if err != nil {
		t.Fatal(err)
	}
	recoveryMutation.Binding = recoveryBinding
	recoverySpec, err := decodeCapabilityRecoverySubmissionSpec(recoveryMutation.ActionSpecJSON, fixture.installation.ReleaseName)
	if err != nil {
		t.Fatal(err)
	}
	err = db.Transaction(func(tx *gorm.DB) error {
		if _, _, _, submitErr := submitCapabilityRecoveryTransaction(tx, recoveryMutation, recoveryBinding, recoverySpec); submitErr != nil {
			return submitErr
		}
		return forcedRollback
	})
	if !errors.Is(err, forcedRollback) {
		t.Fatalf("forced recovery rollback error = %v", err)
	}
	assertExceptionalOwnershipState(t, db, fixture.scopeKey, model.EngineOwnerNew, 8, 2)
	assertExceptionalSubmissionAbsent(t, db, fixture.scopeKey, recoveryRequest.IdempotencyKey, recoveryReceipt.ID)
	var holdBefore model.RecoveryHold
	if err := db.Where("scope_key = ?", fixture.scopeKey).Take(&holdBefore).Error; err != nil || holdBefore.ResolutionOperationID != nil {
		t.Fatalf("hold after recovery rollback = %#v, error = %v", holdBefore, err)
	}

	recoveryResult, err := recoveryService.Submit(context.Background(), recoveryRequest)
	if err != nil {
		t.Fatalf("submit recovery resolution: %v", err)
	}
	if recoveryResult.Replayed || recoveryResult.Status != model.OperationStatusPending {
		t.Fatalf("recovery result = %#v", recoveryResult)
	}
	assertExceptionalOwnershipState(t, db, fixture.scopeKey, model.EngineOwnerNew, 8, 3)
	assertExceptionalSubmissionBundle(t, db, fixture.scopeKey, recoveryRequest.IdempotencyKey, recoveryReceipt.ID)
	var holdAfter model.RecoveryHold
	if err := db.Where("scope_key = ?", fixture.scopeKey).Take(&holdAfter).Error; err != nil || holdAfter.ResolutionOperationID == nil {
		t.Fatalf("reserved recovery hold = %#v, error = %v", holdAfter, err)
	}
	recoveryReplay, err := recoveryService.Submit(context.Background(), recoveryRequest)
	if err != nil || !recoveryReplay.Replayed || recoveryReplay.OperationID != recoveryResult.OperationID {
		t.Fatalf("recovery replay = %#v, error = %v", recoveryReplay, err)
	}

	// A failed recovery resolution is itself finalized by the real durable
	// store. The Worker policy forces Failed(RECOVERY_REQUIRED); its atomic Hold
	// upsert rotates source->this operation, increments generation and clears the
	// reservation. A fresh signed preflight can therefore submit one explicit
	// retry, while the original idempotency key still resolves to its old result.
	recoveryClaims, err := store.ClaimPending(context.Background(), operation.ClaimRequest{
		WorkerID: "recovery-mysql-worker", ClusterID: &fixture.clusterID, Limit: 1,
		Now: time.Now().UTC(), LeaseTTL: operation.DefaultLeaseTTL,
		DefaultMaxAttempts: operation.DefaultMaxAttempts,
		NewLeaseToken:      func() (string, error) { return "22222222-2222-4222-8222-222222222222", nil },
		BusyDelay:          func() time.Duration { return time.Second },
	})
	if err != nil || len(recoveryClaims) != 1 || recoveryClaims[0].Operation.UID != recoveryResult.OperationID {
		t.Fatalf("claim recovery resolution = %#v, error = %v", recoveryClaims, err)
	}
	recoveryFailure := operation.SanitizedFailure{
		Code: "RECOVERY_REQUIRED", Message: "Recovery observation remained uncertain.",
		DetailsJSONRedacted: `{}`, OutcomeUncertain: true,
	}
	err = store.Finalize(context.Background(), recoveryClaims[0], operation.TerminalState{
		Status: model.OperationStatusFailed, Phase: "RecoveryRequired", EventCode: "RECOVERY_REQUIRED",
		EventMessage: "Recovery observation remained uncertain.", Failure: recoveryFailure, RecoveryHold: true,
	}, func(finalizeCtx context.Context, tx operation.DBTX, durable model.Operation) error {
		return (&lifecycle.InstallationRecoveryExecutor{}).FinalizeFailure(finalizeCtx, tx, durable, recoveryFailure)
	})
	if err != nil {
		t.Fatalf("finalize failed recovery resolution: %v", err)
	}
	var rotatedHold model.RecoveryHold
	if err := db.Where("scope_key = ?", fixture.scopeKey).Take(&rotatedHold).Error; err != nil {
		t.Fatal(err)
	}
	var failedRecovery model.Operation
	if err := db.Where("uid = ?", recoveryResult.OperationID).Take(&failedRecovery).Error; err != nil {
		t.Fatal(err)
	}
	if rotatedHold.Status != model.RecoveryHoldStatusActive || rotatedHold.Generation != holdAfter.Generation+1 ||
		rotatedHold.SourceOperationID != failedRecovery.ID || rotatedHold.ResolutionOperationID != nil ||
		failedRecovery.Status != model.OperationStatusFailed || failedRecovery.ErrorCode == nil || *failedRecovery.ErrorCode != "RECOVERY_REQUIRED" {
		t.Fatalf("failed recovery did not expose a retryable Hold: hold=%#v operation=%#v", rotatedHold, failedRecovery)
	}

	retryToken := "recovery-retry-token"
	retryRequest, retryBinding, retryReceipt := buildExceptionalRecoveryRequest(t, fixture, retryToken)
	provider.bindings[retryToken] = retryBinding
	retryResult, err := recoveryService.Submit(context.Background(), retryRequest)
	if err != nil || retryResult.Replayed || retryResult.Status != model.OperationStatusPending {
		t.Fatalf("submit explicit recovery retry = %#v, error = %v", retryResult, err)
	}
	assertExceptionalOwnershipState(t, db, fixture.scopeKey, model.EngineOwnerNew, 8, 4)
	assertExceptionalSubmissionBundle(t, db, fixture.scopeKey, retryRequest.IdempotencyKey, retryReceipt.ID)
	var retriedHold model.RecoveryHold
	if err := db.Where("scope_key = ?", fixture.scopeKey).Take(&retriedHold).Error; err != nil ||
		retriedHold.Generation != rotatedHold.Generation || retriedHold.ResolutionOperationID == nil {
		t.Fatalf("retry did not reserve current Hold: hold=%#v error=%v", retriedHold, err)
	}
	retryReplay, err := recoveryService.Submit(context.Background(), retryRequest)
	if err != nil || !retryReplay.Replayed || retryReplay.OperationID != retryResult.OperationID {
		t.Fatalf("recovery retry replay = %#v, error = %v", retryReplay, err)
	}
}

func openExceptionalMySQL(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("OPSHUB_CAPABILITY_MYSQL_DSN"))
	if dsn == "" {
		t.Skip("OPSHUB_CAPABILITY_MYSQL_DSN is not configured")
	}
	parsed, err := mysqldriver.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("parse MySQL DSN: %v", err)
	}
	database := strings.ToLower(strings.TrimSpace(parsed.DBName))
	if !strings.HasSuffix(database, "_ci") && !strings.HasSuffix(database, "_test") {
		t.Fatalf("refuse exceptional operation test outside *_ci/*_test database: %q", parsed.DBName)
	}
	parsed.ParseTime = true
	parsed.Loc = time.UTC
	parsed.MultiStatements = true
	db, err := gorm.Open(gormmysql.Open(parsed.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open isolated MySQL: %v", err)
	}
	return db
}

func applyExceptionalMySQLDDL(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.Exec("CREATE TABLE IF NOT EXISTS k8s_clusters (id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY) ENGINE=InnoDB").Error; err != nil {
		t.Fatalf("create isolated cluster fixture table: %v", err)
	}
	_, currentFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve exceptional integration source path")
	}
	for _, name := range []string{
		"20260905_01_create_capability_v2_operation_tables.sql",
		"20260905_02_create_capability_v2_catalog_tables.sql",
		"20260905_03_create_capability_v2_runtime_tables.sql",
		"20260905_04_create_capability_v2_migration_support.sql",
		"20260905_05_add_capability_v2_cyclic_foreign_keys.sql",
	} {
		raw, err := os.ReadFile(filepath.Join(filepath.Dir(currentFile), "..", "migrations", name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if err := db.Exec(string(raw)).Error; err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}
	if err := db.AutoMigrate(&model.ClusterAddon{}, &model.ClusterAddonTask{}); err != nil {
		t.Fatalf("create legacy addon fixture tables: %v", err)
	}
}

func seedExceptionalMySQLFixture(t *testing.T, db *gorm.DB) exceptionalMySQLFixture {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Millisecond)
	cluster := struct{ ID uint64 }{}
	result := db.Exec("INSERT INTO k8s_clusters () VALUES ()")
	if result.Error != nil {
		t.Fatalf("create fixture cluster: %v", result.Error)
	}
	cluster.ID = uint64(result.Statement.RowsAffected)
	var clusterID uint64
	if err := db.Raw("SELECT LAST_INSERT_ID()").Scan(&clusterID).Error; err != nil || clusterID == 0 {
		t.Fatalf("read fixture cluster ID: %d/%v", clusterID, err)
	}
	uidSuffix := strings.ToLower(mustExceptionalMySQLUID(t)[16:])
	repository := model.Repository{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: mustExceptionalMySQLUID(t)},
		RepositoryKey:        "exceptional-" + uidSuffix, DisplayName: "Exceptional integration", RepositoryType: model.RepositoryTypeHelmOCI,
		URL: "oci://invalid.example.test/exceptional", TrustPolicyJSON: `{}`, Enabled: true,
		SyncStatus:             model.RepositorySyncStatusNeverSynced,
		CapabilityV2Timestamps: model.CapabilityV2Timestamps{CreatedAt: now, UpdatedAt: now},
	}
	if err := db.Create(&repository).Error; err != nil {
		t.Fatalf("create repository: %v", err)
	}
	digest := strings.Repeat("a", 64)
	artifact := model.Artifact{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: mustExceptionalMySQLUID(t)}, Digest: digest,
		MediaType: "application/vnd.cncf.helm.chart.content.v1.tar+gzip", Size: 1,
		StorageRef: "file:///invalid/exceptional.tgz", VerifiedAt: &now,
		CapabilityV2Timestamps: model.CapabilityV2Timestamps{CreatedAt: now, UpdatedAt: now},
	}
	if err := db.Create(&artifact).Error; err != nil {
		t.Fatalf("create artifact: %v", err)
	}
	packageKey := "exceptional-" + uidSuffix
	packageRow := model.Package{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: mustExceptionalMySQLUID(t)}, PackageKey: packageKey,
		RepositoryID: repository.ID, SourceName: packageKey, DisplayName: "Exceptional suite", Description: "test",
		Category: "test", PackageKind: model.CapabilityCatalogKindSuite, DeliveryType: "helm", MaintainersJSON: `[]`,
		LifecycleStatus: model.PackageLifecycleStatusActive, RiskLevel: "Low",
		CapabilityV2Timestamps: model.CapabilityV2Timestamps{CreatedAt: now, UpdatedAt: now},
	}
	if err := db.Create(&packageRow).Error; err != nil {
		t.Fatalf("create package: %v", err)
	}
	version := model.PackageVersion{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: mustExceptionalMySQLUID(t)}, PackageID: packageRow.ID,
		Version: "1.0.0", ArtifactID: &artifact.ID, ArtifactRef: artifact.StorageRef, ArtifactDigest: digest,
		ChartMetadataJSON: `{}`, ValuesSchemaJSON: `{}`, ValuesSchemaDigest: strings.Repeat("b", 64),
		UISchemaJSON: `{}`, UISchemaDigest: strings.Repeat("c", 64), DependenciesJSON: `[]`, ImagesJSON: `[]`, CRDsJSON: `[]`,
		SignatureStatus: "Verified", SecuritySummaryJSON: `{}`, Status: model.PackageLifecycleStatusActive,
		SyncedAt: now, CapabilityV2Timestamps: model.CapabilityV2Timestamps{CreatedAt: now, UpdatedAt: now},
	}
	if err := db.Create(&version).Error; err != nil {
		t.Fatalf("create package version: %v", err)
	}
	installationUID := mustExceptionalMySQLUID(t)
	scopeKey := capabilityOperationOwnershipKey(clusterID, "observability", "opshub-logging")
	installation := model.Installation{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: installationUID}, ClusterID: clusterID, PackageID: packageRow.ID,
		ReleaseName: "opshub-logging", Namespace: "observability", ManagementMode: model.InstallationManagementModeLegacyManaged,
		LifecycleStatus: model.InstallationLifecycleStatusInstalled, DesiredPackageVersionID: &version.ID,
		NextRevisionNumber: 2, Generation: 1, ObservedGeneration: 1, SyncStatus: "Synced", HealthStatus: "Healthy",
		OwnershipKey: scopeKey, CreatedBy: 7, UpdatedBy: 7,
		CapabilityV2Timestamps: model.CapabilityV2Timestamps{CreatedAt: now, UpdatedAt: now},
	}
	if err := db.Create(&installation).Error; err != nil {
		t.Fatalf("create installation: %v", err)
	}
	clusterIDPointer := clusterID
	baseOperation := model.Operation{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: mustExceptionalMySQLUID(t)}, TargetType: "installation", TargetUID: installationUID,
		ClusterID: &clusterIDPointer, Action: string(capability.ActionInstallationInstall), ScopeKey: scopeKey,
		Status: model.OperationStatusSucceeded, ExecutionPhase: "Succeeded", RequestID: "exceptional-base-request",
		IdempotencyKey: "exceptional-base-idempotency", RequestHash: strings.Repeat("d", 64), CommandJSONRedacted: `{}`,
		DesiredGeneration: 1, OwnershipEpoch: 7, MaxAttempts: 3, NotBefore: now, ErrorDetailsJSON: `{}`,
		OperatorID: 7, OperatorName: "fixture", StartedAt: &now, FinishedAt: &now,
		CapabilityV2Timestamps: model.CapabilityV2Timestamps{CreatedAt: now, UpdatedAt: now},
	}
	if err := db.Create(&baseOperation).Error; err != nil {
		t.Fatalf("create base operation: %v", err)
	}
	helmRevision := uint32(1)
	baseRevision := model.Revision{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: mustExceptionalMySQLUID(t)}, InstallationID: installation.ID,
		RevisionNumber: 1, HelmRevision: &helmRevision, PackageVersionID: version.ID, ArtifactID: &artifact.ID,
		ArtifactDigest: digest, EffectiveValuesRedactedJSON: `{}`, SecretRefsJSON: `[]`,
		DisplayManifestDigest: strings.Repeat("e", 64), ExecutionBundleMAC: strings.Repeat("f", 64),
		MACKeyVersion: "execution-v1", ResourceInventoryJSON: `[]`, SourceOperationID: baseOperation.ID, CreatedAt: now,
	}
	if err := db.Create(&baseRevision).Error; err != nil {
		t.Fatalf("create base revision: %v", err)
	}
	if err := db.Model(&model.Installation{}).Where("id = ?", installation.ID).Update("current_revision_id", baseRevision.ID).Error; err != nil {
		t.Fatalf("set current revision: %v", err)
	}
	installation.CurrentRevisionID = &baseRevision.ID
	ownership := model.EngineOwnership{ScopeKey: scopeKey, Owner: model.EngineOwnerLegacy, OwnershipEpoch: 7, UpdatedAt: now, UpdatedBy: 7}
	if err := db.Create(&ownership).Error; err != nil {
		t.Fatalf("create ownership: %v", err)
	}
	namespace := installation.Namespace
	legacyAddon := model.ClusterAddon{
		ClusterID: clusterID, AddonKey: "logging", DisplayName: "Logging", Mode: "managed", Status: "Installed",
		Namespace: &namespace, ComponentVersionsJSON: `{}`, ConfigJSON: `{}`, SummaryJSON: `{}`, AppliedResourcesJSON: `[]`,
		InstalledBy: 7, CreatedAt: now, UpdatedAt: now,
	}
	if err := db.Create(&legacyAddon).Error; err != nil {
		t.Fatalf("create authoritative legacy addon: %v", err)
	}
	legacyChecksum, err := legacyAddonSourceChecksum(&legacyAddon)
	if err != nil {
		t.Fatal(err)
	}
	mapping := model.MigrationMapping{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: mustExceptionalMySQLUID(t)},
		SourceTable:          legacyAddon.TableName(), SourcePK: strconv.FormatUint(legacyAddon.ID, 10), SourceFragment: "record",
		SourceChecksum: legacyChecksum, TargetType: "installation", TargetUID: installation.UID,
		MigrationVersion: "capability-v2-ownership-handoff-v1", MigratedAt: now, CreatedAt: now,
	}
	if err := db.Create(&mapping).Error; err != nil {
		t.Fatalf("create authoritative migration mapping: %v", err)
	}
	return exceptionalMySQLFixture{
		db: db, clusterID: clusterID, repository: repository, artifact: artifact, packageRow: packageRow, version: version,
		installation: installation, ownership: ownership, baseOperation: baseOperation, baseRevision: baseRevision,
		legacyAddon: legacyAddon, mapping: mapping, packageKey: packageKey, scopeKey: scopeKey, now: now,
	}
}

func buildExceptionalMigrationRequest(
	t *testing.T,
	fixture exceptionalMySQLFixture,
	token string,
) (CapabilityOperationSubmissionRequest, CapabilityPreflightExecutionBinding, CapabilityOwnershipMigrationActionSpec, model.Preflight) {
	t.Helper()
	spec := CapabilityOwnershipMigrationActionSpec{
		LegacyAddonKey: "logging", TargetPackageVersionID: fixture.version.UID, ExpectedLegacyOwnershipEpoch: 7,
		ExpectedHelmReleaseBaseline: strings.Repeat("9", 64),
		AdoptionPlan: CapabilityOwnershipMigrationAdoptionPlan{
			Strategy: capabilityOwnershipMigrationAdoptionStrategy, ExpectedNamespace: fixture.installation.Namespace,
			ExpectedReleaseName: fixture.installation.ReleaseName, RequireOwnershipAnnotations: true,
		},
	}
	return buildExceptionalRequest(t, fixture, token, capability.ActionInstallationMigrate, 8, spec)
}

func buildExceptionalRecoveryRequest(
	t *testing.T,
	fixture exceptionalMySQLFixture,
	token string,
) (CapabilityOperationSubmissionRequest, CapabilityPreflightExecutionBinding, model.Preflight) {
	t.Helper()
	var installation model.Installation
	if err := fixture.db.Where("id = ?", fixture.installation.ID).Take(&installation).Error; err != nil {
		t.Fatal(err)
	}
	fixture.installation = installation
	var hold model.RecoveryHold
	if err := fixture.db.Where("scope_key = ? AND status = ?", fixture.scopeKey, model.RecoveryHoldStatusActive).Take(&hold).Error; err != nil {
		t.Fatalf("load worker-created hold: %v", err)
	}
	spec := lifecycle.InstallationRecoveryActionSpec{
		Strategy: lifecycle.InstallationRecoveryDetach, HoldGeneration: hold.Generation,
		ObserveReportID: mustExceptionalMySQLUID(t), ConfirmedReleaseName: installation.ReleaseName,
		Reason: "operator verified that external ownership must be retained", Ticket: "OPS-42",
	}
	request, binding, _, receipt := buildExceptionalRequest(
		t, fixture, token, capability.ActionInstallationResolveRecovery, 8, spec,
	)
	return request, binding, receipt
}

func buildExceptionalRequest[T any](
	t *testing.T,
	fixture exceptionalMySQLFixture,
	token string,
	action capability.ActionName,
	ownershipEpoch uint64,
	spec T,
) (CapabilityOperationSubmissionRequest, CapabilityPreflightExecutionBinding, T, model.Preflight) {
	t.Helper()
	var installation model.Installation
	if err := fixture.db.Where("id = ?", fixture.installation.ID).Take(&installation).Error; err != nil {
		t.Fatal(err)
	}
	specJSON, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	targetJSON, err := json.Marshal(map[string]any{
		"releaseName": installation.ReleaseName, "namespace": installation.Namespace,
		"installationId": installation.UID, "actionSpec": json.RawMessage(specJSON),
	})
	if err != nil {
		t.Fatal(err)
	}
	commandJSON, err := json.Marshal(map[string]any{
		"releaseName": installation.ReleaseName, "namespace": installation.Namespace,
		"ownershipAnnotations": map[string]string{
			lifecycle.AnnotationInstallationUID: installation.UID,
			lifecycle.AnnotationOwnershipEpoch:  fmt.Sprintf("%d", ownershipEpoch),
		},
		"executor": map[string]string{"ref": "kind-worker", "credentialVersion": "v1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	expires := now.Add(10 * time.Minute).Truncate(time.Second)
	riskHash := lifecycle.RiskSetHash([]lifecycle.Risk{})
	requestHash := strings.Repeat("1", 64)
	receipt := model.Preflight{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: mustExceptionalMySQLUID(t)},
		ClusterID:            fixture.clusterID, OperatorID: 42, Action: string(action), InstallationID: &installation.ID,
		PackageVersionID: fixture.version.ID, ArtifactDigest: fixture.version.ArtifactDigest,
		TargetJSON: string(targetJSON), RequestHash: requestHash, DisplayManifestDigest: strings.Repeat("2", 64),
		ExecutionBundleMAC: strings.Repeat("3", 64), MACKeyVersion: "execution-v1", RendererVersion: "helm-v1",
		RenderContextHash: requestHash, ResourceBaselineHash: strings.Repeat("4", 64),
		CanonicalCommandJSONRedacted: string(commandJSON), EffectiveValuesRedactedJSON: `{}`, SecretRefVersionsJSON: `[]`,
		BaseRevisionID: installation.CurrentRevisionID, BaseGeneration: installation.Generation, RiskSetHash: riskHash,
		ResultJSON: `{"risks":[]}`, ExpiresAt: expires,
		CapabilityV2Timestamps: model.CapabilityV2Timestamps{CreatedAt: now, UpdatedAt: now},
	}
	if err := fixture.db.Create(&receipt).Error; err != nil {
		t.Fatalf("create %s preflight: %v", action, err)
	}
	binding := CapabilityPreflightExecutionBinding{
		PreflightUID: receipt.UID, ClusterID: fixture.clusterID, ClusterUID: "kind:exceptional", ActorID: 42,
		ActorUID: "actor:42", ActorTenantUID: "tenant:test", PackageKey: fixture.packageKey,
		PackageVersionID: fixture.version.ID, Action: action, ArtifactDigest: receipt.ArtifactDigest,
		DisplayManifestDigest: receipt.DisplayManifestDigest, ResourceBaselineHash: receipt.ResourceBaselineHash,
		RiskSetHash: receipt.RiskSetHash, ExecutionBundleMAC: receipt.ExecutionBundleMAC,
		ExecutionMACKeyVersion: receipt.MACKeyVersion, ExecutorRef: "kind-worker", ExecutorCredentialVersion: "v1",
		Namespace: installation.Namespace, ReleaseName: installation.ReleaseName, InstallationUID: installation.UID,
		OwnershipEpoch: ownershipEpoch, ExpiresAt: expires,
	}
	etag, err := capability.QuoteETag(capability.ETag(installation.UID, installation.Generation, installation.UpdatedAt))
	if err != nil {
		t.Fatal(err)
	}
	expected := installation.Generation
	request := CapabilityOperationSubmissionRequest{
		ClusterID: fixture.clusterID, InstallationUID: installation.UID, ActorID: 42, ActorName: "operator",
		IdempotencyKey: "exceptional-" + strings.ReplaceAll(string(action), ".", "-") + "-" + token, IfMatch: etag,
		RequestID: "exceptional-request-" + strings.ReplaceAll(string(action), ".", "-"), TraceID: "exceptional-trace",
		Body: CapabilityOperationSubmissionBody{
			Action: action, PreflightToken: token, RequestHash: requestHash, RiskSetHash: riskHash,
			ExpectedGeneration: &expected, RiskAcknowledgements: []string{}, ActionSpec: specJSON,
		},
	}
	return request, binding, spec, receipt
}

func assertExceptionalOwnershipState(
	t *testing.T,
	db *gorm.DB,
	scope string,
	owner model.EngineOwner,
	epoch, generation uint64,
) {
	t.Helper()
	var ownership model.EngineOwnership
	if err := db.Where("scope_key = ?", scope).Take(&ownership).Error; err != nil {
		t.Fatal(err)
	}
	var installation model.Installation
	if err := db.Where("ownership_key = ?", scope).Take(&installation).Error; err != nil {
		t.Fatal(err)
	}
	if ownership.Owner != owner || ownership.OwnershipEpoch != epoch || installation.Generation != generation {
		t.Fatalf("ownership/installation = %s/%d generation=%d, want %s/%d generation=%d",
			ownership.Owner, ownership.OwnershipEpoch, installation.Generation, owner, epoch, generation)
	}
}

func assertExceptionalSubmissionAbsent(t *testing.T, db *gorm.DB, scope, idempotencyKey string, preflightID uint64) {
	t.Helper()
	var count int64
	if err := db.Model(&model.Operation{}).Where("scope_key = ? AND idempotency_key = ?", scope, idempotencyKey).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	var receipt model.Preflight
	if err := db.Where("id = ?", preflightID).Take(&receipt).Error; err != nil {
		t.Fatal(err)
	}
	if count != 0 || receipt.ConsumedOperationID != nil || receipt.ConsumedAt != nil {
		t.Fatalf("rolled-back submission remains: operations=%d receipt=%#v", count, receipt)
	}
}

func assertExceptionalSubmissionBundle(t *testing.T, db *gorm.DB, scope, idempotencyKey string, preflightID uint64) {
	t.Helper()
	var operationRow model.Operation
	if err := db.Where("scope_key = ? AND idempotency_key = ?", scope, idempotencyKey).Take(&operationRow).Error; err != nil {
		t.Fatal(err)
	}
	var eventCount, outboxCount int64
	if err := db.Model(&model.OperationEvent{}).Where("operation_id = ?", operationRow.ID).Count(&eventCount).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.AuditOutbox{}).Where("operation_id = ?", operationRow.ID).Count(&outboxCount).Error; err != nil {
		t.Fatal(err)
	}
	var receipt model.Preflight
	if err := db.Where("id = ?", preflightID).Take(&receipt).Error; err != nil {
		t.Fatal(err)
	}
	if eventCount != 1 || outboxCount != 1 || receipt.ConsumedOperationID == nil ||
		*receipt.ConsumedOperationID != operationRow.ID || receipt.ConsumedAt == nil {
		t.Fatalf("submission bundle = events=%d outbox=%d receipt=%#v", eventCount, outboxCount, receipt)
	}
}

func cleanupExceptionalMySQLFixture(t *testing.T, fixture exceptionalMySQLFixture) {
	t.Helper()
	db := fixture.db
	statements := []struct {
		query string
		args  []any
	}{
		{"UPDATE k8s_addon_installations SET current_revision_id = NULL, desired_package_version_id = NULL WHERE id = ?", []any{fixture.installation.ID}},
		{"DELETE FROM k8s_addon_preflights WHERE installation_id = ?", []any{fixture.installation.ID}},
		{"DELETE event_record FROM k8s_addon_operation_events event_record INNER JOIN k8s_addon_operations operation_record ON operation_record.id = event_record.operation_id WHERE operation_record.scope_key = ?", []any{fixture.scopeKey}},
		{"DELETE outbox FROM k8s_addon_audit_outbox outbox INNER JOIN k8s_addon_operations operation_record ON operation_record.id = outbox.operation_id WHERE operation_record.scope_key = ?", []any{fixture.scopeKey}},
		{"DELETE FROM k8s_addon_recovery_holds WHERE scope_key = ?", []any{fixture.scopeKey}},
		{"DELETE FROM k8s_addon_operation_locks WHERE scope_key = ?", []any{fixture.scopeKey}},
		{"DELETE FROM k8s_addon_revisions WHERE installation_id = ?", []any{fixture.installation.ID}},
		{"DELETE FROM k8s_addon_operations WHERE scope_key = ?", []any{fixture.scopeKey}},
		{"DELETE FROM k8s_addon_engine_ownership WHERE scope_key = ?", []any{fixture.scopeKey}},
		{"DELETE FROM k8s_addon_migration_issues WHERE source_table = ? AND source_pk = ?", []any{fixture.mapping.SourceTable, fixture.mapping.SourcePK}},
		{"DELETE FROM k8s_addon_migration_mappings WHERE id = ?", []any{fixture.mapping.ID}},
		{"DELETE FROM k8s_addon_installations WHERE id = ?", []any{fixture.installation.ID}},
		{"DELETE FROM k8s_cluster_addon_tasks WHERE cluster_id = ?", []any{fixture.clusterID}},
		{"DELETE FROM k8s_cluster_addons WHERE id = ?", []any{fixture.legacyAddon.ID}},
		{"DELETE FROM k8s_addon_package_versions WHERE id = ?", []any{fixture.version.ID}},
		{"DELETE FROM k8s_addon_packages WHERE id = ?", []any{fixture.packageRow.ID}},
		{"DELETE FROM k8s_addon_artifacts WHERE id = ?", []any{fixture.artifact.ID}},
		{"DELETE FROM k8s_addon_repositories WHERE id = ?", []any{fixture.repository.ID}},
		{"DELETE FROM k8s_clusters WHERE id = ?", []any{fixture.clusterID}},
	}
	for _, statement := range statements {
		if err := db.Exec(statement.query, statement.args...).Error; err != nil {
			t.Errorf("cleanup exceptional fixture with %q: %v", statement.query, err)
		}
	}
}

func mustExceptionalMySQLUID(t *testing.T) string {
	t.Helper()
	uid, err := capability.NewUID()
	if err != nil {
		t.Fatal(err)
	}
	return uid
}
