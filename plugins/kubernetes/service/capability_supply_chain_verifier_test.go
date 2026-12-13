package service

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

const testSupplyChainImage = "docker.io/example/fixture@sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

const (
	testEnterpriseTrustRootDigest  = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	testEnterpriseTrustRootVersion = "trust-bundle-2026-09"
)

func TestLockedRepositorySupplyChainVerifierPromotesOnlyCompleteBoundEvidence(t *testing.T) {
	fixture := newSupplyChainVerifierFixture(t)
	verification, err := fixture.verifier.Verify(context.Background(), fixture.input)
	if err != nil {
		t.Fatal(err)
	}
	if !verification.Verified || verification.ObservedDigest != fixture.digest || verification.SignatureStatus != "Verified" ||
		!strings.HasPrefix(verification.ArtifactStorageRef, "oci://registry.local.test/opshub/fixture@sha256:") {
		t.Fatalf("unexpected verification: %#v", verification)
	}
	var evidence struct {
		SchemaVersion       string                          `json:"schemaVersion"`
		AssuranceLevel      string                          `json:"assuranceLevel"`
		SourceDigest        string                          `json:"sourceDigest"`
		ToolLockFingerprint string                          `json:"toolLockFingerprint"`
		Tools               []capability.LockedToolEvidence `json:"tools"`
		Promotion           struct {
			Reference             string `json:"reference"`
			SignatureBundleDigest string `json:"signatureBundleDigest"`
		} `json:"promotion"`
	}
	if err := json.Unmarshal(verification.EvidenceRedactedJSON, &evidence); err != nil {
		t.Fatal(err)
	}
	if evidence.SchemaVersion != supplyChainEvidenceSchema || evidence.AssuranceLevel != SupplyChainAssuranceLocalCI ||
		evidence.SourceDigest != "sha256:"+fixture.digest || evidence.ToolLockFingerprint != fixture.lock.Fingerprint() ||
		len(evidence.Tools) != 4 || evidence.Promotion.Reference != verification.ArtifactStorageRef ||
		normalizeEvidenceDigest(evidence.Promotion.SignatureBundleDigest) == "" {
		t.Fatalf("invalid redacted evidence: %#v", evidence)
	}
	if bytes.Contains(verification.EvidenceRedactedJSON, fixture.archive) || bytes.Contains(verification.SecuritySummaryJSON, fixture.archive) {
		t.Fatal("raw artifact leaked into persistent evidence")
	}
	var security struct {
		SchemaVersion string                      `json:"schemaVersion"`
		Subjects      []supplyChainSubjectSummary `json:"subjects"`
	}
	if err := json.Unmarshal(verification.SecuritySummaryJSON, &security); err != nil || security.SchemaVersion != "opshub-security-summary/v1" || len(security.Subjects) != 2 {
		t.Fatalf("invalid security summary: %#v, %v", security, err)
	}
}

func TestLockedRepositorySupplyChainVerifierFailsClosed(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*supplyChainVerifierFixture)
		code   string
	}{
		{
			name: "digest mismatch",
			mutate: func(fixture *supplyChainVerifierFixture) {
				fixture.input.Candidate.Version.ArtifactDigest = strings.Repeat("a", 64)
			},
			code: "ARTIFACT_DIGEST_MISMATCH",
		},
		{
			name:   "missing provenance",
			mutate: func(fixture *supplyChainVerifierFixture) { fixture.fetcher.result.Provenance = nil },
			code:   "HELM_PROVENANCE_REQUIRED",
		},
		{
			name: "scanner misses image",
			mutate: func(fixture *supplyChainVerifierFixture) {
				fixture.scanner.result.Subjects = fixture.scanner.result.Subjects[:1]
			},
			code: "SECURITY_SCAN_INCOMPLETE",
		},
		{
			name: "CVE exceeds policy",
			mutate: func(fixture *supplyChainVerifierFixture) {
				fixture.scanner.result.Subjects[0].VulnerabilityReport = testCVEReport(t, fixture.scanner.result.Subjects[0].Subject, 9.8, 1)
			},
			code: "MAXIMUM_CVSS_EXCEEDED",
		},
		{
			name: "scanner tool identity differs",
			mutate: func(fixture *supplyChainVerifierFixture) {
				fixture.scanner.result.ToolEvidence[0].SHA256 = strings.Repeat("0", 64)
			},
			code: "VERIFICATION_TOOL_NOT_LOCKED",
		},
		{
			name: "promotion assurance differs",
			mutate: func(fixture *supplyChainVerifierFixture) {
				fixture.promoter.assurance = SupplyChainAssuranceSharedProduction
			},
			code: "OCI_PROMOTION_RECEIPT_INVALID",
		},
		{
			name:   "signature subject differs",
			mutate: func(fixture *supplyChainVerifierFixture) { fixture.signature.subjectOverride = strings.Repeat("c", 64) },
			code:   "OCI_SIGNATURE_REJECTED",
		},
		{
			name:   "signer is not allowed",
			mutate: func(fixture *supplyChainVerifierFixture) { fixture.signature.identity = "attacker@invalid" },
			code:   "OCI_SIGNATURE_REJECTED",
		},
		{
			name: "signature assurance differs",
			mutate: func(fixture *supplyChainVerifierFixture) {
				fixture.signature.assurance = SupplyChainAssuranceSharedProduction
			},
			code: "OCI_SIGNATURE_REJECTED",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fixture := newSupplyChainVerifierFixture(t)
			test.mutate(fixture)
			_, err := fixture.verifier.Verify(context.Background(), fixture.input)
			var failure *SupplyChainVerificationError
			if !errors.As(err, &failure) || failure.Code != test.code || !errors.Is(err, ErrSupplyChainRejected) {
				t.Fatalf("error = %v (%#v), want %s", err, failure, test.code)
			}
		})
	}
}

func TestLockedRepositorySupplyChainVerifierRejectsUnpinnedImageAndWeakPolicy(t *testing.T) {
	fixture := newSupplyChainVerifierFixture(t)
	fixture.input.Candidate.Version.ImagesJSON = json.RawMessage(`{"schemaVersion":"opshub-image-inventory/v1","items":[{"reference":"docker.io/example/fixture:latest"}]}`)
	if _, err := fixture.verifier.Verify(context.Background(), fixture.input); supplyChainErrorCode(err) != "IMAGE_DIGEST_REQUIRED" {
		t.Fatalf("unpinned image error = %v", err)
	}

	fixture = newSupplyChainVerifierFixture(t)
	var policy CapabilityRepositoryTrustPolicy
	if err := json.Unmarshal(fixture.input.TrustPolicyJSON, &policy); err != nil {
		t.Fatal(err)
	}
	policy.RequireSBOM = false
	fixture.input.TrustPolicyJSON, _ = json.Marshal(policy)
	if _, err := fixture.verifier.Verify(context.Background(), fixture.input); supplyChainErrorCode(err) != "REPOSITORY_TRUST_POLICY_INCOMPLETE" {
		t.Fatalf("weak policy error = %v", err)
	}
}

func TestLockedRepositorySupplyChainVerifierProductionRequiresSharedAssurance(t *testing.T) {
	fixture := newSupplyChainVerifierFixture(t)
	config := fixture.config
	config.Environment = "production"
	config.RequiredAssurance = SupplyChainAssuranceLocalCI
	if _, err := NewLockedRepositorySupplyChainVerifier(config); !errors.Is(err, ErrSupplyChainConfiguration) {
		t.Fatalf("production/local config error = %v", err)
	}
	config.RequiredAssurance = SupplyChainAssuranceSharedProduction
	if _, err := NewLockedRepositorySupplyChainVerifier(config); !errors.Is(err, ErrSupplyChainConfiguration) {
		t.Fatalf("production without trust root error = %v", err)
	}
	config.SignatureTrustRootDigest = testEnterpriseTrustRootDigest
	config.SignatureTrustRootVersion = testEnterpriseTrustRootVersion
	if _, err := NewLockedRepositorySupplyChainVerifier(config); !errors.Is(err, ErrSupplyChainConfiguration) {
		t.Fatalf("production without shared artifact store error = %v", err)
	}
	permit, artifactFingerprint := newProductionReadinessPermitForVerifier(t)
	config.ArtifactStore = &testSharedArtifactStore{fingerprint: artifactFingerprint}
	if _, err := NewLockedRepositorySupplyChainVerifier(config); !errors.Is(err, ErrSupplyChainConfiguration) {
		t.Fatalf("production without readiness permit error = %v", err)
	}
	config.ProductionReadiness = permit
	verifier, err := NewLockedRepositorySupplyChainVerifier(config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := verifier.Verify(context.Background(), fixture.input); supplyChainErrorCode(err) != "OCI_PROMOTION_RECEIPT_INVALID" {
		t.Fatalf("local receipt in production error = %v", err)
	}
}

func TestLockedRepositorySupplyChainVerifierBindsSharedSignatureTrustRoot(t *testing.T) {
	fixture := newSupplyChainVerifierFixture(t)
	fixture.config.Environment = "production"
	fixture.config.RequiredAssurance = SupplyChainAssuranceSharedProduction
	fixture.config.SignatureTrustRootDigest = testEnterpriseTrustRootDigest
	fixture.config.SignatureTrustRootVersion = testEnterpriseTrustRootVersion
	permit, artifactFingerprint := newProductionReadinessPermitForVerifier(t)
	fixture.config.ArtifactStore = &testSharedArtifactStore{fingerprint: artifactFingerprint}
	fixture.config.ProductionReadiness = permit
	fixture.promoter.assurance = SupplyChainAssuranceSharedProduction
	fixture.signature.assurance = SupplyChainAssuranceSharedProduction
	fixture.signature.trustRootDigest = testEnterpriseTrustRootDigest
	fixture.signature.trustRootVersion = testEnterpriseTrustRootVersion
	verifier, err := NewLockedRepositorySupplyChainVerifier(fixture.config)
	if err != nil {
		t.Fatal(err)
	}
	verification, err := verifier.Verify(context.Background(), fixture.input)
	if err != nil {
		t.Fatalf("shared-production verification: %v", err)
	}
	if !strings.HasPrefix(verification.ArtifactStorageRef, "s3://opshub-capability-artifacts/") {
		t.Fatalf("production artifact was not archived in shared storage: %#v", verification)
	}
	fixture.signature.trustRootDigest = strings.Repeat("d", 64)
	if _, err := verifier.Verify(context.Background(), fixture.input); supplyChainErrorCode(err) != "OCI_SIGNATURE_TRUST_ROOT_REJECTED" {
		t.Fatalf("wrong trust root error = %v", err)
	}
	fixture.signature.trustRootDigest = testEnterpriseTrustRootDigest
	permit.expiresAt = time.Now().UTC().Add(-time.Second)
	if _, err := verifier.Verify(context.Background(), fixture.input); supplyChainErrorCode(err) != "PRODUCTION_READINESS_REQUIRED" {
		t.Fatalf("expired readiness permit error = %v", err)
	}
}

func TestCachedRepositoryArtifactFetcherRejectsSymlink(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real.tgz")
	if err := os.WriteFile(real, []byte("content"), 0o440); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(root, "fixture.tgz")); err != nil {
		t.Fatal(err)
	}
	fetcher, err := NewCachedRepositoryArtifactFetcher(root, "ci")
	if err != nil {
		t.Fatal(err)
	}
	_, err = fetcher.Fetch(context.Background(), RepositorySupplyChainInput{
		Candidate: RepositorySyncCandidate{Version: RepositorySyncVersionCandidate{ArtifactRef: "https://artifacts.example.test/fixture.tgz"}},
	}, 1024)
	if !errors.Is(err, ErrSupplyChainRejected) {
		t.Fatalf("symlink cache error = %v", err)
	}
}

func TestLockedHelmCLIProvenanceVerifierPinsBinaryKeyringAndFingerprint(t *testing.T) {
	tools, workspace := t.TempDir(), t.TempDir()
	fingerprint := "0123456789ABCDEF0123456789ABCDEF01234567"
	helm := []byte("#!/bin/sh\nprintf 'Signed by: CI\\nUsing Key With Fingerprint: " + fingerprint + "\\nChart Hash Verified: sha256:fixture\\n'\n")
	lock := testToolLockForFiles(t, tools, map[string][]byte{"helm": helm})
	toolchain, err := capability.NewLockedToolchain(tools, workspace, lock, 4096)
	if err != nil {
		t.Fatal(err)
	}
	keyring := filepath.Join(workspace, "pubring.gpg")
	keyringContents := []byte("test public keyring")
	if err := os.WriteFile(keyring, keyringContents, 0o440); err != nil {
		t.Fatal(err)
	}
	verifier, err := NewLockedHelmCLIProvenanceVerifier(toolchain, workspace, keyring, digestBytes(keyringContents), []string{fingerprint})
	if err != nil {
		t.Fatal(err)
	}
	artifact := testSupplyChainChartArchive(t, false)
	result, err := verifier.VerifyHelmProvenance(context.Background(), HelmProvenanceVerificationRequest{
		Artifact: artifact, ArtifactDigest: digestBytes(artifact), ArtifactName: "fixture-0.1.0.tgz", Provenance: []byte("signed provenance"),
	})
	if err != nil || !result.Verified || result.SignerIdentity != "pgp:"+fingerprint || len(result.ToolEvidence) != 1 {
		t.Fatalf("provenance result/error = %#v/%v", result, err)
	}
	if err := os.WriteFile(keyring, []byte("tampered"), 0o440); err != nil {
		t.Fatal(err)
	}
	if _, err := verifier.VerifyHelmProvenance(context.Background(), HelmProvenanceVerificationRequest{
		Artifact: artifact, ArtifactDigest: digestBytes(artifact), ArtifactName: "fixture-0.1.0.tgz", Provenance: []byte("signed provenance"),
	}); !errors.Is(err, ErrSupplyChainRejected) {
		t.Fatalf("tampered keyring error = %v", err)
	}
}

func TestLockedSyftTrivyScannerBuildsSubjectBoundReports(t *testing.T) {
	tools, workspace := t.TempDir(), t.TempDir()
	syft := []byte("#!/bin/sh\nprintf '{\"bomFormat\":\"CycloneDX\",\"specVersion\":\"1.6\",\"components\":[]}'\n")
	trivy := []byte("#!/bin/sh\nprintf '{\"Results\":[{\"Vulnerabilities\":[{\"Severity\":\"HIGH\",\"CVSS\":{\"nvd\":{\"V3Score\":7.2}}}]}]}'\n")
	lock := testToolLockForFiles(t, tools, map[string][]byte{"syft": syft, "trivy": trivy})
	toolchain, err := capability.NewLockedToolchain(tools, workspace, lock, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	scanner, err := NewLockedSyftTrivyScanner(toolchain, workspace)
	if err != nil {
		t.Fatal(err)
	}
	artifact := testSupplyChainChartArchive(t, false)
	digest := digestBytes(artifact)
	result, err := scanner.Scan(context.Background(), RepositorySupplyChainScanRequest{
		Artifact: artifact, ArtifactDigest: digest, ImageSubjects: []string{testSupplyChainImage},
	})
	if err != nil || len(result.Subjects) != 2 || len(result.ToolEvidence) != 2 {
		t.Fatalf("scan result/error = %#v/%v", result, err)
	}
	threshold := 7.2
	summaries, err := validateSubjectScans(CapabilityRepositoryTrustPolicy{RequireSBOM: true, MaximumCVSS: &threshold}, digest, []string{testSupplyChainImage}, result.Subjects)
	if err != nil || len(summaries) != 2 || summaries[0].High != 1 || summaries[0].MaximumCVSS != 7.2 {
		t.Fatalf("scan summaries/error = %#v/%v", summaries, err)
	}
}

func TestLockedCosignLocalCISignerBindsManifestAndIdentity(t *testing.T) {
	tools, workspace := t.TempDir(), t.TempDir()
	cosign := []byte("#!/bin/sh\nprintf '{\"gitVersion\":\"v1.2.3\"}'\n")
	lock := testToolLockForFiles(t, tools, map[string][]byte{"cosign": cosign})
	toolchain, err := capability.NewLockedToolchain(tools, workspace, lock, 4096)
	if err != nil {
		t.Fatal(err)
	}
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := NewLockedCosignLocalCISigner(toolchain, workspace, "ci", "release@opshub.test", privateKey)
	if err != nil {
		t.Fatal(err)
	}
	manifest := strings.Repeat("a", 64)
	result, err := signer.SignAndVerify(context.Background(), RepositoryOCISignatureRequest{
		Reference:      "oci://registry.local.test/opshub/fixture@sha256:" + manifest,
		ManifestDigest: manifest, AllowedIdentities: []string{"release@opshub.test"},
	})
	if err != nil || !result.Verified || result.SignerIdentity != "release@opshub.test" {
		t.Fatalf("signature result/error = %#v/%v", result, err)
	}
	var bundle struct {
		Subject   string `json:"subject"`
		Signature string `json:"signature"`
	}
	if err := json.Unmarshal(result.Bundle, &bundle); err != nil {
		t.Fatal(err)
	}
	signature, err := base64.StdEncoding.DecodeString(bundle.Signature)
	if err != nil || bundle.Subject != "sha256:"+manifest || !ed25519.Verify(publicKey, []byte(bundle.Subject), signature) {
		t.Fatal("local CI signature is not cryptographically bound to the manifest digest")
	}
	if _, err := NewLockedCosignLocalCISigner(toolchain, workspace, "production", "release@opshub.test", privateKey); !errors.Is(err, ErrSupplyChainConfiguration) {
		t.Fatalf("production local signer error = %v", err)
	}
}

type supplyChainVerifierFixture struct {
	archive    []byte
	digest     string
	lock       capability.VerificationToolLock
	input      RepositorySupplyChainInput
	fetcher    *testSupplyChainFetcher
	provenance *testSupplyChainProvenance
	scanner    *testSupplyChainScanner
	promoter   *testSupplyChainPromoter
	signature  *testSupplyChainSignature
	config     LockedRepositorySupplyChainVerifierConfig
	verifier   *LockedRepositorySupplyChainVerifier
}

func newSupplyChainVerifierFixture(t *testing.T) *supplyChainVerifierFixture {
	t.Helper()
	archive := testSupplyChainChartArchive(t, false)
	digest := digestBytes(archive)
	lock, err := capability.LoadVerificationToolLock()
	if err != nil {
		t.Fatal(err)
	}
	tool := func(name string) capability.LockedToolEvidence {
		for _, locked := range lock.Tools {
			if locked.Name == name {
				return capability.LockedToolEvidence{Name: locked.Name, Version: locked.Version, SHA256: locked.ExecutableSHA256}
			}
		}
		t.Fatalf("tool %s missing", name)
		return capability.LockedToolEvidence{}
	}
	maxCVSS := 7.5
	policy, _ := json.Marshal(CapabilityRepositoryTrustPolicy{
		RequireDigest: true, RequireProvenance: true, RequireOCISignature: true, RequireSBOM: true,
		BlockUnknownSeverity: true, MaximumCVSS: &maxCVSS, AllowedSignerIdentities: []string{"release@opshub.test"},
	})
	images := json.RawMessage(`{"schemaVersion":"opshub-image-inventory/v1","items":[{"reference":"` + testSupplyChainImage + `"}]}`)
	input := RepositorySupplyChainInput{
		RepositoryUID: "01ARZ3NDEKTSV4RRFFQ69G5FAV", RepositoryKey: "fixture", RepositoryType: model.RepositoryTypeHelmHTTP,
		RepositoryURL: "https://artifacts.example.test/", TrustPolicyJSON: policy,
		Candidate: RepositorySyncCandidate{
			Package: RepositorySyncPackageCandidate{PackageKey: "fixture"},
			Version: RepositorySyncVersionCandidate{
				Version: "0.1.0", ArtifactRef: "https://artifacts.example.test/fixture-0.1.0.tgz",
				ArtifactDigest: digest, ImagesJSON: images,
			},
		},
	}
	fetcher := &testSupplyChainFetcher{result: RepositoryFetchedArtifact{SourceRef: input.Candidate.Version.ArtifactRef, Content: archive, Provenance: []byte("signed provenance")}}
	provenance := &testSupplyChainProvenance{result: HelmProvenanceVerificationResult{
		Verified: true, SubjectDigest: digest, SignerIdentity: "pgp:0123456789ABCDEF0123456789ABCDEF01234567",
		ToolEvidence: []capability.LockedToolEvidence{tool("helm")},
	}}
	scanner := &testSupplyChainScanner{result: RepositorySupplyChainScanResult{
		Subjects: []RepositorySupplyChainSubjectScan{
			testSubjectScan(t, "sha256:"+digest, 0, 0), testSubjectScan(t, testSupplyChainImage, 0, 0),
		},
		ToolEvidence: []capability.LockedToolEvidence{tool("syft"), tool("trivy")},
	}}
	promoter := &testSupplyChainPromoter{assurance: SupplyChainAssuranceLocalCI}
	signature := &testSupplyChainSignature{identity: "release@opshub.test", assurance: SupplyChainAssuranceLocalCI, tool: tool("cosign")}
	config := LockedRepositorySupplyChainVerifierConfig{
		Environment: "ci", RequiredAssurance: SupplyChainAssuranceLocalCI, MaxArtifactBytes: 1 << 20,
		ArchiveLimits: capability.ArchiveLimits{MaxCompressedBytes: 1 << 20, MaxUncompressedBytes: 1 << 20, MaxFileBytes: 1 << 20, MaxFiles: 100},
		ToolLock:      lock, Fetcher: fetcher, Provenance: provenance, Scanner: scanner, Promoter: promoter, Signature: signature,
	}
	verifier, err := NewLockedRepositorySupplyChainVerifier(config)
	if err != nil {
		t.Fatal(err)
	}
	verifier.now = func() time.Time { return time.Date(2026, 9, 5, 12, 0, 0, 0, time.UTC) }
	return &supplyChainVerifierFixture{
		archive: archive, digest: digest, lock: lock, input: input, fetcher: fetcher, provenance: provenance,
		scanner: scanner, promoter: promoter, signature: signature, config: config, verifier: verifier,
	}
}

type testSupplyChainFetcher struct {
	result RepositoryFetchedArtifact
	err    error
}

func (fetcher *testSupplyChainFetcher) Fetch(context.Context, RepositorySupplyChainInput, int64) (RepositoryFetchedArtifact, error) {
	return fetcher.result, fetcher.err
}

type testSupplyChainProvenance struct {
	result HelmProvenanceVerificationResult
	err    error
}

func (verifier *testSupplyChainProvenance) VerifyHelmProvenance(context.Context, HelmProvenanceVerificationRequest) (HelmProvenanceVerificationResult, error) {
	return verifier.result, verifier.err
}

type testSupplyChainScanner struct {
	result RepositorySupplyChainScanResult
	err    error
}

func (scanner *testSupplyChainScanner) Scan(context.Context, RepositorySupplyChainScanRequest) (RepositorySupplyChainScanResult, error) {
	return scanner.result, scanner.err
}

type testSupplyChainPromoter struct {
	assurance string
}

func (promoter *testSupplyChainPromoter) Promote(_ context.Context, request RepositoryOCIPromotionRequest) (RepositoryOCIPromotionResult, error) {
	manifest := digestBytes(append([]byte("manifest:"), request.Artifact...))
	return RepositoryOCIPromotionResult{
		Reference:      "oci://registry.local.test/opshub/fixture@sha256:" + manifest,
		ArtifactDigest: request.ArtifactDigest, ManifestDigest: manifest, ArtifactSize: int64(len(request.Artifact)),
		ManifestSize: 512, AssuranceLevel: promoter.assurance,
	}, nil
}

type testSupplyChainSignature struct {
	identity         string
	subjectOverride  string
	assurance        string
	trustRootDigest  string
	trustRootVersion string
	tool             capability.LockedToolEvidence
}

func newProductionReadinessPermitForVerifier(t *testing.T) (*ProductionSupplyChainReadinessPermit, string) {
	t.Helper()
	now := time.Now().UTC()
	config, evidence := readyProductionSupplyChainFixture(t, now)
	report := EvaluateProductionSupplyChainReadiness(config, evidence, now)
	if !report.Ready {
		t.Fatalf("isolated verifier fixture is not ready: %#v", report)
	}
	fingerprint, err := config.ArtifactStore.ConfigurationFingerprint()
	if err != nil {
		t.Fatal(err)
	}
	// Test-only package-local fixture. Production code has no constructor path
	// around the externally attested readiness gate.
	permit := &ProductionSupplyChainReadinessPermit{
		configurationDigest:   report.ConfigurationDigest,
		artifactConfiguration: fingerprint,
		trustRootDigest:       normalizeEvidenceDigest(config.SigningTrust.TrustRootDigest),
		trustRootVersion:      config.SigningTrust.TrustRootVersion,
		issuedAt:              now,
		expiresAt:             now.Add(productionReadinessPermitLifetime),
	}
	return permit, fingerprint
}

type testSharedArtifactStore struct {
	fingerprint    string
	digestOverride string
}

func (store *testSharedArtifactStore) ConfigurationFingerprint() (string, error) {
	return store.fingerprint, nil
}

func (store *testSharedArtifactStore) Put(_ context.Context, expectedDigest string, source io.Reader) (capability.ArtifactLocation, error) {
	contents, err := io.ReadAll(source)
	if err != nil {
		return capability.ArtifactLocation{}, err
	}
	digest := normalizeEvidenceDigest(expectedDigest)
	if store.digestOverride != "" {
		digest = store.digestOverride
	}
	return capability.ArtifactLocation{
		Digest: digest, Size: int64(len(contents)),
		StorageRef: "s3://opshub-capability-artifacts/production/sha256/" + digest[:2] + "/" + digest,
	}, nil
}

func (store *testSharedArtifactStore) Open(context.Context, string) (io.ReadCloser, error) {
	return nil, errors.New("not implemented by verifier fixture")
}

func (signature *testSupplyChainSignature) SignAndVerify(_ context.Context, request RepositoryOCISignatureRequest) (RepositoryOCISignatureResult, error) {
	subject := request.ManifestDigest
	if signature.subjectOverride != "" {
		subject = signature.subjectOverride
	}
	bundle, _ := json.Marshal(map[string]string{
		"schemaVersion": "test-signature/v1", "subject": "sha256:" + subject,
		"signerIdentity": signature.identity, "assuranceLevel": signature.assurance,
		"trustRootDigest": prefixedOptionalDigest(signature.trustRootDigest), "trustRootVersion": signature.trustRootVersion,
	})
	return RepositoryOCISignatureResult{
		Verified: true, SubjectDigest: subject, SignerIdentity: signature.identity,
		AssuranceLevel: signature.assurance, TrustRootDigest: signature.trustRootDigest,
		TrustRootVersion: signature.trustRootVersion, Bundle: bundle,
		ToolEvidence: []capability.LockedToolEvidence{signature.tool},
	}, nil
}

func testSubjectScan(t *testing.T, subject string, maximumCVSS float64, high int) RepositorySupplyChainSubjectScan {
	t.Helper()
	sbom, err := json.Marshal(supplyChainSBOMAttestation{
		SchemaVersion: supplyChainSBOMSchema, Subject: subject, Format: "cyclonedx-json",
		Document: json.RawMessage(`{"bomFormat":"CycloneDX","specVersion":"1.6","components":[]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	return RepositorySupplyChainSubjectScan{Subject: subject, SBOMAttestation: sbom, VulnerabilityReport: testCVEReport(t, subject, maximumCVSS, high)}
}

func testCVEReport(t *testing.T, subject string, maximumCVSS float64, high int) json.RawMessage {
	t.Helper()
	document := json.RawMessage(`{"Results":[]}`)
	if high > 0 {
		vulnerabilities := make([]map[string]any, 0, high)
		for index := 0; index < high; index++ {
			vulnerabilities = append(vulnerabilities, map[string]any{
				"Severity": "HIGH", "CVSS": map[string]any{"test": map[string]any{"V3Score": maximumCVSS}},
			})
		}
		document, _ = json.Marshal(map[string]any{"Results": []any{map[string]any{"Vulnerabilities": vulnerabilities}}})
	}
	report, err := json.Marshal(supplyChainCVEReport{
		SchemaVersion: supplyChainCVESchema, Subject: subject, High: high, MaximumCVSS: maximumCVSS,
		ScannerDigest: "sha256:" + canonicalJSONDigest(document), ScannerDocument: document,
	})
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func testSupplyChainChartArchive(t *testing.T, unsafe bool) []byte {
	t.Helper()
	var output bytes.Buffer
	gzipWriter := gzip.NewWriter(&output)
	tarWriter := tar.NewWriter(gzipWriter)
	name := "fixture/Chart.yaml"
	if unsafe {
		name = "../escape"
	}
	contents := []byte("apiVersion: v2\nname: fixture\nversion: 0.1.0\n")
	if err := tarWriter.WriteHeader(&tar.Header{Name: name, Mode: 0o440, Size: int64(len(contents))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tarWriter.Write(contents); err != nil {
		t.Fatal(err)
	}
	if err := tarWriter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

func testToolLockForFiles(t *testing.T, root string, files map[string][]byte) capability.VerificationToolLock {
	t.Helper()
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	lock := capability.VerificationToolLock{SchemaVersion: capability.SupplyChainToolLockSchema, Target: runtime.GOOS + "-" + runtime.GOARCH}
	for _, name := range names {
		contents := files[name]
		if err := os.WriteFile(filepath.Join(root, name), contents, 0o750); err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256(contents)
		lock.Tools = append(lock.Tools, capability.VerificationTool{
			Name: name, Version: "1.2.3", URL: "https://github.com/example/" + name + "/releases/download/v1.2.3/" + name,
			SHA256: hex.EncodeToString(digest[:]), ExecutableSHA256: hex.EncodeToString(digest[:]),
		})
	}
	return lock
}

func supplyChainErrorCode(err error) string {
	var failure *SupplyChainVerificationError
	if errors.As(err, &failure) {
		return failure.Code
	}
	return ""
}
