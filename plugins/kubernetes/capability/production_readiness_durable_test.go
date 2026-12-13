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
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

const productionReadinessQueryPattern = `SELECT[\s\S]+FROM k8s_addon_production_readiness_evidence[\s\S]+LIMIT 1`

// Test-only compatibility constructor. It is compiled only into capability
// package tests; production binaries contain no path around the hard block.
func newVerifiedProductionReadinessGate(
	ctx context.Context,
	db *gorm.DB,
	verification ProductionReadinessVerificationConfig,
) (*ProductionReadinessGate, error) {
	if ctx == nil || db == nil {
		return nil, ErrProductionSupplyChainNotReady
	}
	validated, err := validateProductionReadinessVerificationConfig(verification)
	if err != nil {
		return nil, err
	}
	gate := &ProductionReadinessGate{
		source: &gormProductionReadinessDurableSource{db: db, verification: validated},
		now:    func() time.Time { return time.Now().UTC() },
	}
	if err := gate.Revalidate(ctx); err != nil {
		return nil, err
	}
	return gate, nil
}

func TestProductionReadinessGateProductionConstructorIsFailClosed(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	fixture := newDurableProductionReadinessFixture(t, now)
	gate, err := NewProductionReadinessGate(context.Background(), fixture.db, fixture.verification)
	if gate != nil || !errors.Is(err, ErrProductionSupplyChainNotReady) ||
		!errors.Is(err, ErrProductionRuntimeAttestationUnavailable) {
		t.Fatalf("production constructor gate=%#v error=%v", gate, err)
	}
	// A hard block must happen before any application-owned evidence query; a
	// signed DB row cannot replace external target/anti-rollback attestation.
	if err := fixture.mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestProductionReadinessGateLoadsOnlySignedDurableBoundEvidence(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	fixture := newDurableProductionReadinessFixture(t, now)
	bundle := fixture.bundle(t, 1, now)
	fixture.expectRow(t, signedProductionReadinessRow(t, bundle, fixture.privateKey))
	gate, err := newVerifiedProductionReadinessGate(context.Background(), fixture.db, fixture.verification)
	if err != nil {
		t.Fatalf("create signed gate: %v", err)
	}
	gate.now = func() time.Time { return now }
	fixture.expectRow(t, signedProductionReadinessRow(t, bundle, fixture.privateKey))
	config, report, validUntil, err := gate.Verify(context.Background())
	if err != nil || !report.Ready || config.Environment != "production" {
		t.Fatalf("verify signed evidence config=%#v report=%#v err=%v", config, report, err)
	}
	if !validUntil.Equal(bundle.ExpiresAt) {
		t.Fatalf("verified validity = %s, want %s", validUntil, bundle.ExpiresAt)
	}
	if err := fixture.mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestProductionReadinessGateRejectsTamperAndBindingReplay(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	tests := []struct {
		name   string
		row    func(*testing.T, durableProductionReadinessFixture) productionReadinessLedgerRow
		mutate func(*productionReadinessLedgerRow, durableProductionReadinessFixture)
	}{
		{
			name: "payload tamper after signature",
			row: func(t *testing.T, fixture durableProductionReadinessFixture) productionReadinessLedgerRow {
				bundle := fixture.bundle(t, 1, now)
				row := signedProductionReadinessRow(t, bundle, fixture.privateKey)
				bundle.Evidence.OCI.Authenticated = false
				encoded, err := json.Marshal(bundle)
				if err != nil {
					t.Fatal(err)
				}
				row.EvidenceJSON = string(encoded)
				return row
			},
		},
		{
			name: "signature tamper",
			row: func(t *testing.T, fixture durableProductionReadinessFixture) productionReadinessLedgerRow {
				row := signedProductionReadinessRow(t, fixture.bundle(t, 1, now), fixture.privateKey)
				row.Signature[0] ^= 0xff
				return row
			},
		},
		{
			name: "receipt replayed into another deployment",
			row: func(t *testing.T, fixture durableProductionReadinessFixture) productionReadinessLedgerRow {
				bundle := fixture.bundle(t, 1, now)
				bundle.DeploymentUID = "deployment-old"
				return signedProductionReadinessRow(t, bundle, fixture.privateKey)
			},
			mutate: func(row *productionReadinessLedgerRow, fixture durableProductionReadinessFixture) {
				row.DeploymentUID = fixture.verification.DeploymentUID
			},
		},
		{
			name: "receipt replayed against another database",
			row: func(t *testing.T, fixture durableProductionReadinessFixture) productionReadinessLedgerRow {
				bundle := fixture.bundle(t, 1, now)
				bundle.DatabaseIdentityDigest = "sha256:" + strings.Repeat("6", 64)
				return signedProductionReadinessRow(t, bundle, fixture.privateKey)
			},
			mutate: func(row *productionReadinessLedgerRow, fixture durableProductionReadinessFixture) {
				row.DatabaseIdentityDigest = fixture.verification.DatabaseIdentityDigest
			},
		},
		{
			name: "receipt replayed onto another execution target",
			row: func(t *testing.T, fixture durableProductionReadinessFixture) productionReadinessLedgerRow {
				bundle := fixture.bundle(t, 1, now)
				bundle.ExecutionTargetIdentityDigest = "sha256:" + strings.Repeat("9", 64)
				return signedProductionReadinessRow(t, bundle, fixture.privateKey)
			},
			mutate: func(row *productionReadinessLedgerRow, fixture durableProductionReadinessFixture) {
				row.ExecutionTargetIdentityDigest = fixture.verification.ExecutionTargetIdentityDigest
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fixture := newDurableProductionReadinessFixture(t, now)
			row := test.row(t, fixture)
			if test.mutate != nil {
				test.mutate(&row, fixture)
			}
			fixture.expectRow(t, row)
			if _, err := newVerifiedProductionReadinessGate(context.Background(), fixture.db, fixture.verification); !errors.Is(err, ErrProductionSupplyChainNotReady) {
				t.Fatalf("tampered/replayed evidence error = %v", err)
			}
			if err := fixture.mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestProductionReadinessGateRejectsSequenceRollbackAndExpiredReplay(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	fixture := newDurableProductionReadinessFixture(t, now)
	newest := fixture.bundle(t, 2, now)
	fixture.expectRow(t, signedProductionReadinessRow(t, newest, fixture.privateKey))
	gate, err := newVerifiedProductionReadinessGate(context.Background(), fixture.db, fixture.verification)
	if err != nil {
		t.Fatal(err)
	}
	gate.now = func() time.Time { return now }
	older := fixture.bundle(t, 1, now)
	fixture.expectRow(t, signedProductionReadinessRow(t, older, fixture.privateKey))
	if err := gate.Revalidate(context.Background()); !errors.Is(err, ErrProductionSupplyChainNotReady) {
		t.Fatalf("sequence rollback error = %v", err)
	}

	expiredFixture := newDurableProductionReadinessFixture(t, now.Add(-25*time.Hour))
	expired := expiredFixture.bundle(t, 1, now.Add(-25*time.Hour))
	expired.ExpiresAt = now.Add(-time.Hour)
	expiredFixture.expectRow(t, signedProductionReadinessRow(t, expired, expiredFixture.privateKey))
	if _, err := newVerifiedProductionReadinessGate(context.Background(), expiredFixture.db, expiredFixture.verification); !errors.Is(err, ErrProductionSupplyChainNotReady) {
		t.Fatalf("expired replay error = %v", err)
	}
	if err := fixture.mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
	if err := expiredFixture.mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestProductionReadinessGateFailsClosedWithoutValidVerifierOrDurableRow(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	fixture := newDurableProductionReadinessFixture(t, now)
	invalid := fixture.verification
	invalid.PublicKey = nil
	if _, err := newVerifiedProductionReadinessGate(context.Background(), fixture.db, invalid); !errors.Is(err, ErrProductionSupplyChainNotReady) {
		t.Fatalf("invalid verifier error = %v", err)
	}
	if _, err := newVerifiedProductionReadinessGate(context.Background(), nil, fixture.verification); !errors.Is(err, ErrProductionSupplyChainNotReady) {
		t.Fatalf("nil durable store error = %v", err)
	}
	fixture.expectIdentity("opshub_test")
	fixture.mock.ExpectQuery(productionReadinessQueryPattern).
		WithArgs(fixture.verification.Environment, fixture.verification.DeploymentUID,
			fixture.verification.DatabaseIdentityDigest, fixture.verification.ExecutionTargetIdentityDigest).
		WillReturnRows(sqlmock.NewRows(productionReadinessLedgerColumns()))
	if _, err := newVerifiedProductionReadinessGate(context.Background(), fixture.db, fixture.verification); !errors.Is(err, ErrProductionSupplyChainNotReady) {
		t.Fatalf("missing durable row error = %v", err)
	}
}

func TestProductionReadinessGateRejectsLedgerCopiedToAnotherLiveDatabase(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	fixture := newDurableProductionReadinessFixture(t, now)
	fixture.expectIdentity("copied_opshub_test")
	if _, err := newVerifiedProductionReadinessGate(context.Background(), fixture.db, fixture.verification); !errors.Is(err, ErrProductionSupplyChainNotReady) {
		t.Fatalf("cross-database replay error = %v", err)
	}
	if err := fixture.mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

type durableProductionReadinessFixture struct {
	db           *gorm.DB
	mock         sqlmock.Sqlmock
	privateKey   ed25519.PrivateKey
	verification ProductionReadinessVerificationConfig
	config       ProductionSupplyChainReadinessConfig
	evidence     ProductionSupplyChainReadinessEvidence
}

func newDurableProductionReadinessFixture(t *testing.T, now time.Time) durableProductionReadinessFixture {
	t.Helper()
	sqlDB, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherRegexp))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	config, evidence := durableReadyProductionSupplyChainFixture(t, now)
	databaseIdentityDigest, err := ProductionDatabaseIdentityDigest("aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee", "opshub_test")
	if err != nil {
		t.Fatal(err)
	}
	return durableProductionReadinessFixture{
		db: db, mock: mock, privateKey: privateKey, config: config, evidence: evidence,
		verification: ProductionReadinessVerificationConfig{
			KeyID: "release-readiness-2026-09", PublicKey: publicKey, Environment: "production",
			DeploymentUID: "opshub-api-20260905-a", DatabaseIdentityDigest: databaseIdentityDigest,
			ExecutionTargetIdentityDigest: "sha256:" + strings.Repeat("8", 64),
			DeploymentStartedAt:           now.Add(-2 * time.Hour), MinimumEvidenceSequence: 1,
		},
	}
}

func (fixture durableProductionReadinessFixture) bundle(
	t *testing.T,
	sequence uint64,
	generatedAt time.Time,
) ProductionReadinessSignedBundle {
	t.Helper()
	report := EvaluateProductionSupplyChainReadiness(fixture.config, fixture.evidence, generatedAt)
	if !report.Ready {
		t.Fatalf("fixture is not ready: %#v", report)
	}
	return ProductionReadinessSignedBundle{
		SchemaVersion: ProductionReadinessBundleSchema, EvidenceUID: fmt.Sprintf("%026d", sequence),
		Sequence: sequence, KeyID: fixture.verification.KeyID, Environment: fixture.verification.Environment,
		DeploymentUID: fixture.verification.DeploymentUID, DatabaseIdentityDigest: fixture.verification.DatabaseIdentityDigest,
		ExecutionTargetIdentityDigest: fixture.verification.ExecutionTargetIdentityDigest,
		ConfigurationDigest:           report.ConfigurationDigest, Configuration: fixture.config, Evidence: fixture.evidence,
		GeneratedAt: generatedAt, SignedAt: generatedAt, ExpiresAt: generatedAt.Add(12 * time.Hour),
	}
}

func (fixture durableProductionReadinessFixture) expectRow(t *testing.T, row productionReadinessLedgerRow) {
	t.Helper()
	fixture.expectIdentity("opshub_test")
	fixture.mock.ExpectQuery(productionReadinessQueryPattern).
		WithArgs(fixture.verification.Environment, fixture.verification.DeploymentUID,
			fixture.verification.DatabaseIdentityDigest, fixture.verification.ExecutionTargetIdentityDigest).
		WillReturnRows(sqlmock.NewRows(productionReadinessLedgerColumns()).AddRow(
			row.ID, row.EvidenceUID, row.SchemaVersion, row.KeyID, row.Environment, row.DeploymentUID,
			row.DatabaseIdentityDigest, row.ExecutionTargetIdentityDigest, row.EvidenceSequence,
			row.EvidenceJSON, row.EvidenceDigest, row.Signature,
		))
}

func (fixture durableProductionReadinessFixture) expectIdentity(databaseName string) {
	fixture.mock.ExpectQuery(`SELECT LOWER\(@@server_uuid\) AS server_uuid, DATABASE\(\) AS database_name`).
		WillReturnRows(sqlmock.NewRows([]string{"server_uuid", "database_name"}).
			AddRow("aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee", databaseName))
}

func productionReadinessLedgerColumns() []string {
	return []string{
		"id", "evidence_uid", "schema_version", "key_id", "environment", "deployment_uid",
		"database_identity_digest", "execution_target_identity_digest", "evidence_sequence",
		"evidence_json", "evidence_digest", "signature",
	}
}

func signedProductionReadinessRow(
	t *testing.T,
	bundle ProductionReadinessSignedBundle,
	privateKey ed25519.PrivateKey,
) productionReadinessLedgerRow {
	t.Helper()
	encoded, err := json.Marshal(bundle)
	if err != nil {
		t.Fatal(err)
	}
	digest := ProductionReadinessBundleDigest(bundle)
	return productionReadinessLedgerRow{
		ID: 1, EvidenceUID: bundle.EvidenceUID, SchemaVersion: bundle.SchemaVersion, KeyID: bundle.KeyID,
		Environment: bundle.Environment, DeploymentUID: bundle.DeploymentUID,
		DatabaseIdentityDigest:        bundle.DatabaseIdentityDigest,
		ExecutionTargetIdentityDigest: bundle.ExecutionTargetIdentityDigest,
		EvidenceSequence:              bundle.Sequence, EvidenceJSON: string(encoded), EvidenceDigest: digest,
		Signature: ed25519.Sign(privateKey, ProductionReadinessSignatureMessage(bundle.KeyID, digest)),
	}
}

func durableReadyProductionSupplyChainFixture(
	t *testing.T,
	now time.Time,
) (ProductionSupplyChainReadinessConfig, ProductionSupplyChainReadinessEvidence) {
	t.Helper()
	config := ProductionSupplyChainReadinessConfig{
		Environment: "production", TenantUID: "platform",
		InternalOCI: ProductionOCIConfiguration{
			RepositoryPrefix: "oci://registry.internal.example/opshub/capability",
			AuthSecretRef:    "opshub-secret://tenants/platform/secrets/registry?version=11",
			CASecretRef:      "opshub-secret://tenants/platform/secrets/registry-ca?version=4",
		},
		SigningTrust: ProductionSigningTrustConfiguration{
			TrustRootDigest: strings.Repeat("a", 64), TrustRootVersion: "enterprise-trust-2026-09",
			AllowedSignerIdentities: []string{"release@opshub.example"}, ToolLockFingerprint: strings.Repeat("b", 64),
			VerificationMode: "key-pinned",
		},
		ArtifactStore: S3ArtifactStoreConfig{
			Environment: "production", Backend: ArtifactBackendAWSS3, Region: "cn-north-1",
			Bucket: "opshub-capability-artifacts", Prefix: "capability/production",
			CredentialRef:        "opshub-secret://tenants/platform/secrets/artifact-store?version=17",
			ServerSideEncryption: "AES256", MaximumArtifactBytes: 64 << 20,
			RetentionDays: 180, RevisionRetentionDays: 180, Shared: true,
		},
	}
	ociDigest, err := ProductionOCIConfigurationDigest(config.Environment, config.TenantUID, config.InternalOCI)
	if err != nil {
		t.Fatal(err)
	}
	signingDigest, err := ProductionSigningConfigurationDigest(config.Environment, config.SigningTrust)
	if err != nil {
		t.Fatal(err)
	}
	artifactDigest, err := config.ArtifactStore.ConfigurationFingerprint()
	if err != nil {
		t.Fatal(err)
	}
	restore := ArtifactRestoreDrillReceipt{
		SchemaVersion: ArtifactRestoreReceiptSchema, Digest: strings.Repeat("d", 64), Size: 4096,
		SourceConfiguration: artifactDigest, RecoveryConfiguration: strings.Repeat("e", 64),
		SourceStorageRef:    "s3://opshub-capability-artifacts/capability/production/sha256/dd/" + strings.Repeat("d", 64),
		RecoveredStorageRef: "s3://opshub-capability-recovery/drill/sha256/dd/" + strings.Repeat("d", 64),
		CompletedAt:         now.Add(-time.Hour),
	}
	restore.EvidenceDigest = ProductionCanonicalJSONDigest(restore)
	evidence := ProductionSupplyChainReadinessEvidence{
		OCI: ProductionOCIReadinessEvidence{
			SchemaVersion: ProductionOCIReadinessEvidenceSchema, ConfigurationDigest: ociDigest,
			Authenticated: true, TLSVerified: true, DigestPushVerified: true, DigestPullVerified: true,
			AnonymousPullRejected: true, ObservedAt: now.Add(-2 * time.Minute),
		},
		Signing: ProductionSigningReadinessEvidence{
			SchemaVersion: ProductionSigningReadinessEvidenceSchema, ConfigurationDigest: signingDigest,
			TrustRootDigest: config.SigningTrust.TrustRootDigest, TrustRootVersion: config.SigningTrust.TrustRootVersion,
			SignerIdentity: config.SigningTrust.AllowedSignerIdentities[0], ToolLockFingerprint: config.SigningTrust.ToolLockFingerprint,
			BundleVerified: true, DigestSubjectBound: true, ObservedAt: now.Add(-2 * time.Minute),
		},
		Artifact: ProductionArtifactReadinessEvidence{
			SchemaVersion: ProductionArtifactReadinessEvidenceSchema, ConfigurationDigest: artifactDigest,
			VersioningEnabled: true, ImmutabilityEnabled: true, EncryptionVerified: true, PrivateAccessVerified: true,
			DigestRoundTrip: true, ObservedRetentionDays: 180, RestoreDrill: restore, ObservedAt: now.Add(-2 * time.Minute),
		},
	}
	evidence.OCI.EvidenceDigest = ProductionReadinessEvidenceDigest(evidence.OCI)
	evidence.Signing.EvidenceDigest = ProductionReadinessEvidenceDigest(evidence.Signing)
	evidence.Artifact.EvidenceDigest = ProductionReadinessEvidenceDigest(evidence.Artifact)
	return config, evidence
}

func TestProductionReadinessQueryPatternMatches(t *testing.T) {
	if _, err := regexp.Compile(productionReadinessQueryPattern); err != nil {
		t.Fatal(err)
	}
}
