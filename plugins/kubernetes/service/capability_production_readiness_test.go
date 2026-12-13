package service

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestProductionSupplyChainReadinessAcceptsOnlyBoundFreshEvidence(t *testing.T) {
	now := time.Date(2026, 9, 5, 8, 0, 0, 0, time.UTC)
	config, evidence := readyProductionSupplyChainFixture(t, now)
	report := EvaluateProductionSupplyChainReadiness(config, evidence, now)
	if !report.Ready || len(report.Failures) != 0 || normalizeEvidenceDigest(report.ConfigurationDigest) == "" {
		t.Fatalf("ready report = %#v", report)
	}
	if err := RequireProductionSupplyChainReadiness(config, evidence, now); err != nil {
		t.Fatalf("RequireProductionSupplyChainReadiness: %v", err)
	}

	tampered := evidence
	tampered.OCI.Authenticated = false
	report = EvaluateProductionSupplyChainReadiness(config, tampered, now)
	assertReadinessFailures(t, report, "OCI_AUTHENTICATION_UNVERIFIED", "OCI_EVIDENCE_INVALID")
	if err := RequireProductionSupplyChainReadiness(config, tampered, now); !errors.Is(err, ErrProductionSupplyChainNotReady) {
		t.Fatalf("tampered readiness error = %v", err)
	}
}

func TestProductionSupplyChainReadinessFailsClosedForEveryExternalBoundary(t *testing.T) {
	now := time.Date(2026, 9, 5, 8, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		mutate func(*ProductionSupplyChainReadinessConfig, *ProductionSupplyChainReadinessEvidence)
		codes  []string
	}{
		{
			name: "anonymous registry pull remains open",
			mutate: func(_ *ProductionSupplyChainReadinessConfig, evidence *ProductionSupplyChainReadinessEvidence) {
				evidence.OCI.AnonymousPullRejected = false
				sealProductionReadinessEvidence(evidence)
			},
			codes: []string{"OCI_AUTHENTICATION_UNVERIFIED"},
		},
		{
			name: "OCI digest round trip missing",
			mutate: func(_ *ProductionSupplyChainReadinessConfig, evidence *ProductionSupplyChainReadinessEvidence) {
				evidence.OCI.DigestPullVerified = false
				sealProductionReadinessEvidence(evidence)
			},
			codes: []string{"OCI_DIGEST_ROUNDTRIP_UNVERIFIED"},
		},
		{
			name: "enterprise trust root differs",
			mutate: func(_ *ProductionSupplyChainReadinessConfig, evidence *ProductionSupplyChainReadinessEvidence) {
				evidence.Signing.TrustRootDigest = strings.Repeat("f", 64)
				sealProductionReadinessEvidence(evidence)
			},
			codes: []string{"ENTERPRISE_TRUST_ROOT_UNVERIFIED"},
		},
		{
			name: "signature subject is not bound",
			mutate: func(_ *ProductionSupplyChainReadinessConfig, evidence *ProductionSupplyChainReadinessEvidence) {
				evidence.Signing.DigestSubjectBound = false
				sealProductionReadinessEvidence(evidence)
			},
			codes: []string{"ENTERPRISE_SIGNER_UNVERIFIED"},
		},
		{
			name: "artifact versioning missing",
			mutate: func(_ *ProductionSupplyChainReadinessConfig, evidence *ProductionSupplyChainReadinessEvidence) {
				evidence.Artifact.VersioningEnabled = false
				sealProductionReadinessEvidence(evidence)
			},
			codes: []string{"ARTIFACT_VERSIONING_UNVERIFIED"},
		},
		{
			name: "artifact retention shorter than revision",
			mutate: func(_ *ProductionSupplyChainReadinessConfig, evidence *ProductionSupplyChainReadinessEvidence) {
				evidence.Artifact.ObservedRetentionDays = 30
				sealProductionReadinessEvidence(evidence)
			},
			codes: []string{"ARTIFACT_RETENTION_UNVERIFIED"},
		},
		{
			name: "restore drill stale",
			mutate: func(_ *ProductionSupplyChainReadinessConfig, evidence *ProductionSupplyChainReadinessEvidence) {
				evidence.Artifact.RestoreDrill.CompletedAt = now.Add(-DefaultArtifactRestoreMaximumAge - time.Hour)
				evidence.Artifact.RestoreDrill.EvidenceDigest = ""
				evidence.Artifact.RestoreDrill.EvidenceDigest = digestCanonicalJSON(evidence.Artifact.RestoreDrill)
				sealProductionReadinessEvidence(evidence)
			},
			codes: []string{"ARTIFACT_RESTORE_DRILL_INVALID"},
		},
		{
			name: "all observations stale",
			mutate: func(_ *ProductionSupplyChainReadinessConfig, evidence *ProductionSupplyChainReadinessEvidence) {
				evidence.OCI.ObservedAt = now.Add(-DefaultProductionEvidenceMaximumAge - time.Hour)
				evidence.Signing.ObservedAt = evidence.OCI.ObservedAt
				evidence.Artifact.ObservedAt = evidence.OCI.ObservedAt
				sealProductionReadinessEvidence(evidence)
			},
			codes: []string{"OCI_EVIDENCE_STALE", "SIGNING_EVIDENCE_STALE", "ARTIFACT_EVIDENCE_STALE"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			config, evidence := readyProductionSupplyChainFixture(t, now)
			test.mutate(&config, &evidence)
			report := EvaluateProductionSupplyChainReadiness(config, evidence, now)
			assertReadinessFailures(t, report, test.codes...)
		})
	}
}

func TestProductionSupplyChainReadinessRejectsUnsafeConfiguration(t *testing.T) {
	now := time.Date(2026, 9, 5, 8, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		mutate func(*ProductionSupplyChainReadinessConfig)
		code   string
	}{
		{"non-production environment", func(config *ProductionSupplyChainReadinessConfig) { config.Environment = "kind" }, "PRODUCTION_ENVIRONMENT_REQUIRED"},
		{"OCI credential in URL", func(config *ProductionSupplyChainReadinessConfig) {
			config.InternalOCI.RepositoryPrefix = "oci://user:password@registry.internal.example/opshub/capability"
		}, "OCI_CONFIGURATION_INVALID"},
		{"OCI inline auth", func(config *ProductionSupplyChainReadinessConfig) { config.InternalOCI.AuthSecretRef = "password" }, "OCI_CONFIGURATION_INVALID"},
		{"cross-tenant auth", func(config *ProductionSupplyChainReadinessConfig) {
			config.InternalOCI.AuthSecretRef = "opshub-secret://tenants/other/secrets/registry?version=1"
		}, "OCI_CONFIGURATION_INVALID"},
		{"unversioned signing root", func(config *ProductionSupplyChainReadinessConfig) { config.SigningTrust.TrustRootVersion = "" }, "SIGNING_TRUST_CONFIGURATION_INVALID"},
		{"duplicate signer", func(config *ProductionSupplyChainReadinessConfig) {
			config.SigningTrust.AllowedSignerIdentities = []string{"release@opshub.example", "release@opshub.example"}
		}, "SIGNING_TRUST_CONFIGURATION_INVALID"},
		{"local artifact backend", func(config *ProductionSupplyChainReadinessConfig) { config.ArtifactStore.Shared = false }, "ARTIFACT_STORE_CONFIGURATION_INVALID"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			config, evidence := readyProductionSupplyChainFixture(t, now)
			test.mutate(&config)
			report := EvaluateProductionSupplyChainReadiness(config, evidence, now)
			assertReadinessFailures(t, report, test.code)
		})
	}
}

func TestProductionLifecycleReadinessGateRemainsFailClosedWithoutExternalAttestation(t *testing.T) {
	now := time.Now().UTC()
	fixture := newServiceProductionReadinessDBFixture(t, now)
	sealed, err := NewProductionLifecycleReadinessGate(context.Background(), fixture.db, fixture.verification)
	if sealed != nil || !errors.Is(err, capability.ErrProductionRuntimeAttestationUnavailable) {
		t.Fatalf("production lifecycle gate=%#v error=%v", sealed, err)
	}
	if _, err := NewProductionLifecycleReadinessGate(context.Background(), nil, fixture.verification); !errors.Is(err, ErrProductionSupplyChainNotReady) {
		t.Fatalf("nil durable store error = %v", err)
	}
	if err := fixture.mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestProductionReadinessPermitCannotBeConstructedWithoutAttestedGate(t *testing.T) {
	if permit, err := NewProductionSupplyChainReadinessPermit(context.Background(), nil); permit != nil ||
		!errors.Is(err, ErrProductionSupplyChainNotReady) {
		t.Fatalf("permit=%#v error=%v", permit, err)
	}
}

func TestRepositoryArtifactReferenceAcceptsImmutableS3StorageOnly(t *testing.T) {
	digest := strings.Repeat("a", 64)
	valid := "s3://opshub-capability-artifacts/capability/sha256/aa/" + digest
	if err := validateSafeRepositoryReference(valid); err != nil {
		t.Fatalf("immutable S3 reference: %v", err)
	}
	if err := validateImmutableArtifactStorageReference(valid, digest); err != nil {
		t.Fatalf("immutable S3 digest binding: %v", err)
	}
	for _, unsafe := range []string{
		"s3:///capability/sha256/aa/" + digest,
		"s3://user:password@opshub-capability-artifacts/capability/sha256/aa/" + digest,
		valid + "?version=latest",
		valid + "#fragment",
	} {
		if err := validateSafeRepositoryReference(unsafe); err == nil {
			t.Fatalf("unsafe S3 reference accepted: %s", unsafe)
		}
	}
	if err := validateImmutableArtifactStorageReference("s3://opshub-capability-artifacts/capability/latest", digest); err == nil {
		t.Fatal("mutable S3 key was accepted as artifact storage")
	}
	if err := validateImmutableArtifactStorageReference("oci://registry.internal.example/opshub/chart:latest", digest); err == nil {
		t.Fatal("mutable OCI tag was accepted as artifact storage")
	}
}

func readyProductionSupplyChainFixture(t *testing.T, now time.Time) (ProductionSupplyChainReadinessConfig, ProductionSupplyChainReadinessEvidence) {
	t.Helper()
	config := ProductionSupplyChainReadinessConfig{
		Environment: "production", TenantUID: "platform",
		InternalOCI: ProductionOCIConfiguration{
			RepositoryPrefix: "oci://registry.internal.example/opshub/capability",
			AuthSecretRef:    "opshub-secret://tenants/platform/secrets/registry?version=11",
			CASecretRef:      "opshub-secret://tenants/platform/secrets/registry-ca?version=4",
		},
		SigningTrust: ProductionSigningTrustConfiguration{
			TrustRootDigest: testEnterpriseTrustRootDigest, TrustRootVersion: testEnterpriseTrustRootVersion,
			AllowedSignerIdentities: []string{"release@opshub.example"}, ToolLockFingerprint: strings.Repeat("b", 64),
			VerificationMode: "key-pinned",
		},
		ArtifactStore: capability.S3ArtifactStoreConfig{
			Environment: "production", Backend: capability.ArtifactBackendAWSS3, Region: "cn-north-1",
			Bucket: "opshub-capability-artifacts", Prefix: "capability/production",
			CredentialRef:        "opshub-secret://tenants/platform/secrets/artifact-store?version=17",
			ServerSideEncryption: "AES256", MaximumArtifactBytes: 64 << 20,
			RetentionDays: 180, RevisionRetentionDays: 180, Shared: true,
		},
	}
	ociDigest, err := productionOCIConfigurationDigest(config.Environment, config.TenantUID, config.InternalOCI)
	if err != nil {
		t.Fatal(err)
	}
	signingDigest, err := productionSigningConfigurationDigest(config.Environment, config.SigningTrust)
	if err != nil {
		t.Fatal(err)
	}
	artifactDigest, err := config.ArtifactStore.ConfigurationFingerprint()
	if err != nil {
		t.Fatal(err)
	}
	restore := capability.ArtifactRestoreDrillReceipt{
		SchemaVersion: capability.ArtifactRestoreReceiptSchema, Digest: strings.Repeat("d", 64), Size: 4096,
		SourceConfiguration: artifactDigest, RecoveryConfiguration: strings.Repeat("e", 64),
		SourceStorageRef:    "s3://opshub-capability-artifacts/capability/production/sha256/dd/" + strings.Repeat("d", 64),
		RecoveredStorageRef: "s3://opshub-capability-recovery/drill/sha256/dd/" + strings.Repeat("d", 64),
		CompletedAt:         now.Add(-time.Hour),
	}
	restore.EvidenceDigest = digestCanonicalJSON(restore)
	evidence := ProductionSupplyChainReadinessEvidence{
		OCI: ProductionOCIReadinessEvidence{
			SchemaVersion: ProductionOCIReadinessEvidenceSchema, ConfigurationDigest: ociDigest,
			Authenticated: true, TLSVerified: true, DigestPushVerified: true, DigestPullVerified: true,
			AnonymousPullRejected: true, ObservedAt: now.Add(-time.Minute),
		},
		Signing: ProductionSigningReadinessEvidence{
			SchemaVersion: ProductionSigningReadinessEvidenceSchema, ConfigurationDigest: signingDigest,
			TrustRootDigest: config.SigningTrust.TrustRootDigest, TrustRootVersion: config.SigningTrust.TrustRootVersion,
			SignerIdentity: config.SigningTrust.AllowedSignerIdentities[0], ToolLockFingerprint: config.SigningTrust.ToolLockFingerprint,
			BundleVerified: true, DigestSubjectBound: true, ObservedAt: now.Add(-time.Minute),
		},
		Artifact: ProductionArtifactReadinessEvidence{
			SchemaVersion: ProductionArtifactReadinessEvidenceSchema, ConfigurationDigest: artifactDigest,
			VersioningEnabled: true, ImmutabilityEnabled: true, EncryptionVerified: true, PrivateAccessVerified: true,
			DigestRoundTrip: true, ObservedRetentionDays: 180, RestoreDrill: restore, ObservedAt: now.Add(-time.Minute),
		},
	}
	sealProductionReadinessEvidence(&evidence)
	return config, evidence
}

func sealProductionReadinessEvidence(evidence *ProductionSupplyChainReadinessEvidence) {
	evidence.OCI.EvidenceDigest = ""
	evidence.OCI.EvidenceDigest = evidenceDigest(evidence.OCI)
	evidence.Signing.EvidenceDigest = ""
	evidence.Signing.EvidenceDigest = evidenceDigest(evidence.Signing)
	evidence.Artifact.EvidenceDigest = ""
	evidence.Artifact.EvidenceDigest = evidenceDigest(evidence.Artifact)
}

func assertReadinessFailures(t *testing.T, report ProductionSupplyChainReadinessReport, expected ...string) {
	t.Helper()
	if report.Ready {
		t.Fatalf("report unexpectedly ready: %#v", report)
	}
	actual := map[string]struct{}{}
	for _, failure := range report.Failures {
		actual[failure.Code] = struct{}{}
	}
	for _, code := range expected {
		if _, found := actual[code]; !found {
			t.Fatalf("missing failure %s in %#v", code, report.Failures)
		}
	}
}

const serviceProductionReadinessQueryPattern = `SELECT[\s\S]+FROM k8s_addon_production_readiness_evidence[\s\S]+LIMIT 1`

type serviceProductionReadinessDBFixture struct {
	db           *gorm.DB
	mock         sqlmock.Sqlmock
	privateKey   ed25519.PrivateKey
	verification ProductionReadinessVerificationConfig
}

func newServiceProductionReadinessDBFixture(t *testing.T, now time.Time) *serviceProductionReadinessDBFixture {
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
	databaseIdentityDigest, err := capability.ProductionDatabaseIdentityDigest(
		"aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee", "opshub_test",
	)
	if err != nil {
		t.Fatal(err)
	}
	return &serviceProductionReadinessDBFixture{
		db: db, mock: mock, privateKey: privateKey,
		verification: ProductionReadinessVerificationConfig{
			KeyID: "release-readiness-2026-09", PublicKey: publicKey, Environment: "production",
			DeploymentUID: "opshub-api-20260905-test", DatabaseIdentityDigest: databaseIdentityDigest,
			ExecutionTargetIdentityDigest: "sha256:" + strings.Repeat("8", 64),
			DeploymentStartedAt:           now.Add(-2 * time.Hour), MinimumEvidenceSequence: 1,
		},
	}
}

func (fixture *serviceProductionReadinessDBFixture) expectSignedBundle(
	t *testing.T,
	config ProductionSupplyChainReadinessConfig,
	evidence ProductionSupplyChainReadinessEvidence,
	sequence uint64,
	generatedAt time.Time,
) {
	fixture.expectSignedBundleUntil(t, config, evidence, sequence, generatedAt, generatedAt.Add(12*time.Hour))
}

func (fixture *serviceProductionReadinessDBFixture) expectSignedBundleUntil(
	t *testing.T,
	config ProductionSupplyChainReadinessConfig,
	evidence ProductionSupplyChainReadinessEvidence,
	sequence uint64,
	generatedAt time.Time,
	expiresAt time.Time,
) {
	t.Helper()
	report := EvaluateProductionSupplyChainReadiness(config, evidence, generatedAt)
	bundle := capability.ProductionReadinessSignedBundle{
		SchemaVersion: capability.ProductionReadinessBundleSchema, EvidenceUID: fmt.Sprintf("%026d", sequence),
		Sequence: sequence, KeyID: fixture.verification.KeyID, Environment: fixture.verification.Environment,
		DeploymentUID: fixture.verification.DeploymentUID, DatabaseIdentityDigest: fixture.verification.DatabaseIdentityDigest,
		ExecutionTargetIdentityDigest: fixture.verification.ExecutionTargetIdentityDigest,
		ConfigurationDigest:           report.ConfigurationDigest, Configuration: config, Evidence: evidence,
		GeneratedAt: generatedAt, SignedAt: generatedAt, ExpiresAt: expiresAt,
	}
	encoded, err := json.Marshal(bundle)
	if err != nil {
		t.Fatal(err)
	}
	digest := capability.ProductionReadinessBundleDigest(bundle)
	signature := ed25519.Sign(fixture.privateKey, capability.ProductionReadinessSignatureMessage(bundle.KeyID, digest))
	fixture.expectDatabaseIdentity()
	fixture.mock.ExpectQuery(serviceProductionReadinessQueryPattern).
		WithArgs(fixture.verification.Environment, fixture.verification.DeploymentUID,
			fixture.verification.DatabaseIdentityDigest, fixture.verification.ExecutionTargetIdentityDigest).
		WillReturnRows(sqlmock.NewRows(serviceProductionReadinessLedgerColumns()).AddRow(
			sequence, bundle.EvidenceUID, bundle.SchemaVersion, bundle.KeyID, bundle.Environment, bundle.DeploymentUID,
			bundle.DatabaseIdentityDigest, bundle.ExecutionTargetIdentityDigest, sequence, string(encoded), digest, signature,
		))
}

func (fixture *serviceProductionReadinessDBFixture) expectQueryError(err error) {
	fixture.expectDatabaseIdentity()
	fixture.mock.ExpectQuery(serviceProductionReadinessQueryPattern).
		WithArgs(fixture.verification.Environment, fixture.verification.DeploymentUID,
			fixture.verification.DatabaseIdentityDigest, fixture.verification.ExecutionTargetIdentityDigest).
		WillReturnError(err)
}

func (fixture *serviceProductionReadinessDBFixture) expectDatabaseIdentity() {
	fixture.mock.ExpectQuery(`SELECT LOWER\(@@server_uuid\) AS server_uuid, DATABASE\(\) AS database_name`).
		WillReturnRows(sqlmock.NewRows([]string{"server_uuid", "database_name"}).
			AddRow("aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee", "opshub_test"))
}

func serviceProductionReadinessLedgerColumns() []string {
	return []string{
		"id", "evidence_uid", "schema_version", "key_id", "environment", "deployment_uid",
		"database_identity_digest", "execution_target_identity_digest", "evidence_sequence",
		"evidence_json", "evidence_digest", "signature",
	}
}

func newSignedProductionReadinessGateForTest(
	t *testing.T,
	config ProductionSupplyChainReadinessConfig,
	evidence ProductionSupplyChainReadinessEvidence,
	now time.Time,
	expectedLoads int,
) (*capability.ProductionReadinessGate, *serviceProductionReadinessDBFixture) {
	t.Helper()
	fixture := newServiceProductionReadinessDBFixture(t, now)
	for index := 0; index < expectedLoads; index++ {
		fixture.expectSignedBundle(t, config, evidence, 1, now)
	}
	gate, err := capability.NewProductionReadinessGate(context.Background(), fixture.db, fixture.verification)
	if err != nil {
		t.Fatal(err)
	}
	return gate, fixture
}
