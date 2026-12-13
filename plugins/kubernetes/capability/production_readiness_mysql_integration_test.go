//go:build mysqlintegration

// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package capability

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestMySQLIntegrationProductionReadinessRejectsCrossDatabaseLedgerReplay(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("OPSHUB_CAPABILITY_MYSQL_DSN"))
	if dsn == "" {
		t.Skip("OPSHUB_CAPABILITY_MYSQL_DSN is not configured")
	}
	parsed, err := mysqldriver.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(strings.ToLower(parsed.DBName), "_ci") && !strings.HasSuffix(strings.ToLower(parsed.DBName), "_test") {
		t.Fatalf("refuse cross-database replay test outside isolated *_ci/*_test database: %q", parsed.DBName)
	}
	targetDatabase := parsed.DBName + "_readiness_replay_ci"
	if !productionMySQLDatabasePattern.MatchString(targetDatabase) {
		t.Fatalf("unsafe replay database name %q", targetDatabase)
	}

	adminConfig := *parsed
	adminConfig.DBName = ""
	adminDB, err := gorm.Open(mysql.Open(adminConfig.FormatDSN()), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := adminDB.Exec("CREATE DATABASE IF NOT EXISTS `" + targetDatabase + "`").Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = adminDB.Exec("DROP DATABASE IF EXISTS `" + targetDatabase + "`").Error
	})

	sourceDB, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	targetConfig := *parsed
	targetConfig.DBName = targetDatabase
	targetDB, err := gorm.Open(mysql.Open(targetConfig.FormatDSN()), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	for _, db := range []*gorm.DB{sourceDB, targetDB} {
		if err := ensureProductionReadinessIntegrationTable(db); err != nil {
			t.Fatal(err)
		}
	}

	type identity struct {
		ServerUUID   string `gorm:"column:server_uuid"`
		DatabaseName string `gorm:"column:database_name"`
	}
	var sourceIdentity identity
	if err := sourceDB.Raw(`SELECT LOWER(@@server_uuid) AS server_uuid, DATABASE() AS database_name`).Scan(&sourceIdentity).Error; err != nil {
		t.Fatal(err)
	}
	sourceDigest, err := ProductionDatabaseIdentityDigest(sourceIdentity.ServerUUID, sourceIdentity.DatabaseName)
	if err != nil {
		t.Fatal(err)
	}
	var targetIdentity identity
	if err := targetDB.Raw(`SELECT LOWER(@@server_uuid) AS server_uuid, DATABASE() AS database_name`).Scan(&targetIdentity).Error; err != nil {
		t.Fatal(err)
	}
	targetDigest, err := ProductionDatabaseIdentityDigest(targetIdentity.ServerUUID, targetIdentity.DatabaseName)
	if err != nil {
		t.Fatal(err)
	}
	if sourceDigest == targetDigest {
		t.Fatal("database identity digest did not bind DATABASE()")
	}

	now := time.Now().UTC().Truncate(time.Millisecond)
	config, evidence := durableReadyProductionSupplyChainFixture(t, now)
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	verification := ProductionReadinessVerificationConfig{
		KeyID: "mysql-cross-database-test", PublicKey: publicKey, Environment: "production",
		DeploymentUID: fmt.Sprintf("mysql-replay-%d", now.UnixNano()), DatabaseIdentityDigest: sourceDigest,
		ExecutionTargetIdentityDigest: "sha256:" + strings.Repeat("8", 64),
		DeploymentStartedAt:           now.Add(-time.Hour), MinimumEvidenceSequence: 1,
	}
	report := EvaluateProductionSupplyChainReadiness(config, evidence, now)
	bundle := ProductionReadinessSignedBundle{
		SchemaVersion: ProductionReadinessBundleSchema, EvidenceUID: fmt.Sprintf("%026d", now.UnixNano()),
		Sequence: 1, KeyID: verification.KeyID, Environment: verification.Environment,
		DeploymentUID: verification.DeploymentUID, DatabaseIdentityDigest: verification.DatabaseIdentityDigest,
		ExecutionTargetIdentityDigest: verification.ExecutionTargetIdentityDigest,
		ConfigurationDigest:           report.ConfigurationDigest, Configuration: config, Evidence: evidence,
		GeneratedAt: now, SignedAt: now, ExpiresAt: now.Add(time.Hour),
	}
	encoded, err := json.Marshal(bundle)
	if err != nil {
		t.Fatal(err)
	}
	digest := ProductionReadinessBundleDigest(bundle)
	signature := ed25519.Sign(privateKey, ProductionReadinessSignatureMessage(bundle.KeyID, digest))
	insert := func(db *gorm.DB) error {
		return db.Exec(`INSERT INTO k8s_addon_production_readiness_evidence
(evidence_uid, schema_version, key_id, environment, deployment_uid,
 database_identity_digest, execution_target_identity_digest, evidence_sequence,
 evidence_json, evidence_digest, signature, signed_at, expires_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			bundle.EvidenceUID, bundle.SchemaVersion, bundle.KeyID, bundle.Environment, bundle.DeploymentUID,
			bundle.DatabaseIdentityDigest, bundle.ExecutionTargetIdentityDigest, bundle.Sequence,
			string(encoded), digest, signature, bundle.SignedAt, bundle.ExpiresAt).Error
	}
	if err := insert(sourceDB); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = sourceDB.Exec(`DELETE FROM k8s_addon_production_readiness_evidence WHERE evidence_uid = ?`, bundle.EvidenceUID).Error
	})
	if _, err := newVerifiedProductionReadinessGate(context.Background(), sourceDB, verification); err != nil {
		t.Fatalf("source database signed evidence: %v", err)
	}
	if err := insert(targetDB); err != nil {
		t.Fatal(err)
	}
	if _, err := newVerifiedProductionReadinessGate(context.Background(), targetDB, verification); !errors.Is(err, ErrProductionSupplyChainNotReady) {
		t.Fatalf("copied ledger accepted by another live database: %v", err)
	}
}

func ensureProductionReadinessIntegrationTable(db *gorm.DB) error {
	return db.Exec(`CREATE TABLE IF NOT EXISTS k8s_addon_production_readiness_evidence (
id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
evidence_uid CHAR(26) NOT NULL UNIQUE,
schema_version VARCHAR(64) NOT NULL,
key_id VARCHAR(128) NOT NULL,
environment VARCHAR(64) NOT NULL,
deployment_uid VARCHAR(128) NOT NULL,
database_identity_digest CHAR(71) NOT NULL,
execution_target_identity_digest CHAR(71) NOT NULL,
evidence_sequence BIGINT UNSIGNED NOT NULL,
evidence_json MEDIUMTEXT NOT NULL,
evidence_digest CHAR(64) NOT NULL,
signature BINARY(64) NOT NULL,
signed_at DATETIME(3) NOT NULL,
expires_at DATETIME(3) NOT NULL,
created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
KEY idx_addon_production_readiness_latest
(environment, deployment_uid, database_identity_digest, execution_target_identity_digest, evidence_sequence, id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`).Error
}
