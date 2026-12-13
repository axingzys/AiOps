//go:build supplychainci

package opshublogging_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	"helm.sh/helm/v3/pkg/chart/loader"
)

// TestLocalCIPromotionEvidence is deliberately isolated from the default test
// suite. It invokes checksum-pinned external tools, can pull pinned images, and
// emits local-only evidence; it never contacts Kubernetes or a production OCI
// registry.
func TestLocalCIPromotionEvidence(t *testing.T) {
	toolDirectory := requirePromotionCIEnvironment(t, "OPSHUB_SUPPLY_CHAIN_TOOL_DIR")
	upstreamCache := requirePromotionCIEnvironment(t, "OPSHUB_LOGGING_UPSTREAM_CACHE")
	evidenceDirectory := requirePromotionCIEnvironment(t, "OPSHUB_SUPPLY_CHAIN_EVIDENCE_DIR")
	publicKeyring := requirePromotionCIEnvironment(t, "OPSHUB_LOGGING_PROVENANCE_KEYRING")
	trivyCache := requirePromotionCIEnvironment(t, "OPSHUB_TRIVY_CACHE_DIR")
	if err := os.MkdirAll(evidenceDirectory, 0o750); err != nil {
		t.Fatal(err)
	}

	root := packageRoot(t)
	pack := readYAML[packageSource](t, filepath.Join(root, "package.yaml"))
	upstream := readJSON[upstreamLock](t, filepath.Join(root, "upstream.lock.json"))
	validateUpstreamLock(t, root, upstream)
	toolLock, err := capability.LoadVerificationToolLock()
	if err != nil {
		t.Fatal(err)
	}
	workspace := t.TempDir()
	toolchain, err := capability.NewLockedToolchain(toolDirectory, workspace, toolLock, 96<<20)
	if err != nil {
		t.Fatal(err)
	}
	provenanceVerifier, err := service.NewLockedHelmCLIProvenanceVerifier(
		toolchain, workspace, publicKeyring, upstream.ProvenanceTrust.HelmKeyringSHA256,
		upstream.ProvenanceTrust.AllowedFingerprints,
	)
	if err != nil {
		t.Fatal(err)
	}
	upstreamProvenance := verifyLockedLokiProvenance(t, upstreamCache, upstream, provenanceVerifier)
	verifyAllUpstreamArchives(t, upstreamCache, upstream)

	scanner, err := service.NewLockedSyftTrivyScannerWithPreparedCache(toolchain, workspace, trivyCache)
	if err != nil {
		t.Fatal(err)
	}
	layout, err := capability.NewLocalOCILayout(filepath.Join(workspace, "oci-layout"), "ci", "registry.local.test")
	if err != nil {
		t.Fatal(err)
	}
	promoter, err := service.NewLocalOCIRepositoryPromoter(layout)
	if err != nil {
		t.Fatal(err)
	}
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signatureVerifier, err := service.NewLockedCosignLocalCISigner(
		toolchain, workspace, "ci", "local-ci@opshub.invalid", privateKey,
	)
	if err != nil {
		t.Fatal(err)
	}

	imageSubjects := lockedImageSubjects(t, upstream)
	imageInventory, err := json.Marshal(struct {
		SchemaVersion string `json:"schemaVersion"`
		Items         []struct {
			Reference string `json:"reference"`
		} `json:"items"`
	}{
		SchemaVersion: "opshub-image-inventory/v1",
		Items: func() []struct {
			Reference string `json:"reference"`
		} {
			items := make([]struct {
				Reference string `json:"reference"`
			}, 0, len(imageSubjects))
			for _, subject := range imageSubjects {
				items = append(items, struct {
					Reference string `json:"reference"`
				}{Reference: subject})
			}
			return items
		}(),
	})
	if err != nil {
		t.Fatal(err)
	}
	maximumCVSS := 10.0
	trustPolicy, err := json.Marshal(service.CapabilityRepositoryTrustPolicy{
		RequireDigest: true, RequireOCISignature: true, RequireSBOM: true,
		BlockUnknownSeverity: false, MaximumCVSS: &maximumCVSS,
		AllowedSignerIdentities: []string{"local-ci@opshub.invalid"},
	})
	if err != nil {
		t.Fatal(err)
	}

	evidence := localPromotionEvidence{
		SchemaVersion: "opshub-local-promotion-evidence/v1", GeneratedAt: time.Now().UTC(),
		PackageKey: "opshub-logging", AssuranceLevel: service.SupplyChainAssuranceLocalCI,
		ProductionEligible: false, ToolLockFingerprint: toolLock.Fingerprint(),
		UpstreamProvenance: upstreamProvenance,
		ExternalBlockers: []string{
			"shared authenticated OCI registry is not configured",
			"enterprise signing identity and trust root are not configured",
			"shared S3/MinIO artifact retention and restore drill are not complete",
		},
	}
	var cachedImageScans []service.RepositorySupplyChainSubjectScan
	for versionIndex, version := range pack.Spec.Versions {
		archive := buildVendoredWrapperArchive(t, root, upstreamCache, upstream, version.ChartPath, workspace)
		digest := sha256.Sum256(archive)
		artifactDigest := hex.EncodeToString(digest[:])
		lockedArtifact := readJSON[artifactLock](t, filepath.Join(root, version.ArtifactLock))
		if lockedArtifact.Promotion.PromotionInputDigest != "sha256:"+artifactDigest {
			t.Fatalf("wrapper %s promotion input digest = %s, want sha256:%s", version.Version, lockedArtifact.Promotion.PromotionInputDigest, artifactDigest)
		}
		versionScanner := service.RepositorySupplyChainScanner(scanner)
		var captured *capturePromotionScans
		if versionIndex == 0 {
			captured = &capturePromotionScans{inner: scanner}
			versionScanner = captured
		}
		if versionIndex > 0 {
			versionScanner = &reusePromotionImageScans{inner: scanner, images: cachedImageScans}
		}
		fetcher := &promotionMemoryFetcher{sourceRef: "oci://staging.local.test/opshub/opshub-logging@sha256:" + artifactDigest, artifact: archive}
		verifier, err := service.NewLockedRepositorySupplyChainVerifier(service.LockedRepositorySupplyChainVerifierConfig{
			Environment: "ci", RequiredAssurance: service.SupplyChainAssuranceLocalCI,
			MaxArtifactBytes: 256 << 20,
			ArchiveLimits: capability.ArchiveLimits{
				MaxCompressedBytes: 256 << 20, MaxUncompressedBytes: 768 << 20,
				MaxFileBytes: 128 << 20, MaxFiles: 20000,
			},
			ToolLock: toolLock, Fetcher: fetcher, Provenance: provenanceVerifier,
			Scanner: versionScanner, Promoter: promoter, Signature: signatureVerifier,
		})
		if err != nil {
			t.Fatal(err)
		}
		verification, err := verifier.Verify(context.Background(), service.RepositorySupplyChainInput{
			RepositoryUID: "01ARZ3NDEKTSV4RRFFQ69G5FAV", RepositoryKey: "local-ci-staging",
			RepositoryType: model.RepositoryTypeHelmOCI, RepositoryURL: "oci://staging.local.test/opshub",
			TrustPolicyJSON: trustPolicy,
			Candidate: service.RepositorySyncCandidate{
				Package: service.RepositorySyncPackageCandidate{PackageKey: "opshub-logging"},
				Version: service.RepositorySyncVersionCandidate{
					Version: version.Version, ArtifactRef: fetcher.sourceRef, ArtifactDigest: artifactDigest,
					ImagesJSON: imageInventory,
				},
			},
		})
		if err != nil {
			t.Fatalf("verify wrapper %s: %v", version.Version, err)
		}
		if verification.SignatureStatus != "Verified" || !strings.Contains(verification.ArtifactStorageRef, "@sha256:") {
			t.Fatalf("wrapper %s produced unsafe receipt: %#v", version.Version, verification)
		}
		if versionIndex == 0 {
			for _, scan := range captured.result.Subjects {
				if scan.Subject != "sha256:"+artifactDigest {
					cachedImageScans = append(cachedImageScans, scan)
				}
			}
		}
		evidence.Versions = append(evidence.Versions, localPromotionVersionEvidence{
			Version: version.Version, WrapperDigest: "sha256:" + artifactDigest,
			OCIReference:    verification.ArtifactStorageRef,
			SecuritySummary: append(json.RawMessage(nil), verification.SecuritySummaryJSON...),
			Verification:    append(json.RawMessage(nil), verification.EvidenceRedactedJSON...),
		})
	}
	if len(evidence.Versions) != 2 || evidence.Versions[0].WrapperDigest == evidence.Versions[1].WrapperDigest {
		t.Fatalf("promotion evidence does not contain two immutable wrappers: %#v", evidence.Versions)
	}
	encoded, err := json.MarshalIndent(evidence, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(evidenceDirectory, "opshub-logging-local-promotion-evidence.json")
	if err := os.WriteFile(target, append(encoded, '\n'), 0o440); err != nil {
		t.Fatal(err)
	}
	t.Logf("local-only promotion evidence: %s", target)
}

type localPromotionEvidence struct {
	SchemaVersion       string                          `json:"schemaVersion"`
	GeneratedAt         time.Time                       `json:"generatedAt"`
	PackageKey          string                          `json:"packageKey"`
	AssuranceLevel      string                          `json:"assuranceLevel"`
	ProductionEligible  bool                            `json:"productionEligible"`
	ToolLockFingerprint string                          `json:"toolLockFingerprint"`
	UpstreamProvenance  localUpstreamProvenanceEvidence `json:"upstreamProvenance"`
	Versions            []localPromotionVersionEvidence `json:"versions"`
	ExternalBlockers    []string                        `json:"externalBlockers"`
}

type localUpstreamProvenanceEvidence struct {
	ArtifactDigest   string                          `json:"artifactDigest"`
	ProvenanceDigest string                          `json:"provenanceDigest"`
	PublicKeyDigest  string                          `json:"publicKeyDigest"`
	SignerIdentity   string                          `json:"signerIdentity"`
	Tools            []capability.LockedToolEvidence `json:"tools"`
}

type localPromotionVersionEvidence struct {
	Version         string          `json:"version"`
	WrapperDigest   string          `json:"wrapperDigest"`
	OCIReference    string          `json:"ociReference"`
	SecuritySummary json.RawMessage `json:"securitySummary"`
	Verification    json.RawMessage `json:"verification"`
}

type promotionMemoryFetcher struct {
	sourceRef string
	artifact  []byte
}

func (fetcher *promotionMemoryFetcher) Fetch(_ context.Context, _ service.RepositorySupplyChainInput, _ int64) (service.RepositoryFetchedArtifact, error) {
	return service.RepositoryFetchedArtifact{SourceRef: fetcher.sourceRef, Content: append([]byte(nil), fetcher.artifact...)}, nil
}

type reusePromotionImageScans struct {
	inner  service.RepositorySupplyChainScanner
	images []service.RepositorySupplyChainSubjectScan
}

type capturePromotionScans struct {
	inner  service.RepositorySupplyChainScanner
	result service.RepositorySupplyChainScanResult
}

func (scanner *capturePromotionScans) Scan(ctx context.Context, request service.RepositorySupplyChainScanRequest) (service.RepositorySupplyChainScanResult, error) {
	result, err := scanner.inner.Scan(ctx, request)
	if err == nil {
		scanner.result = result
	}
	return result, err
}

func (scanner *reusePromotionImageScans) Scan(ctx context.Context, request service.RepositorySupplyChainScanRequest) (service.RepositorySupplyChainScanResult, error) {
	artifactOnly := request
	artifactOnly.ImageSubjects = nil
	result, err := scanner.inner.Scan(ctx, artifactOnly)
	if err != nil {
		return service.RepositorySupplyChainScanResult{}, err
	}
	result.Subjects = append(result.Subjects, scanner.images...)
	return result, nil
}

func verifyLockedLokiProvenance(
	t *testing.T,
	cache string,
	upstream upstreamLock,
	verifier service.HelmProvenanceVerifier,
) localUpstreamProvenanceEvidence {
	t.Helper()
	for _, source := range upstream.Charts {
		if source.Name != "loki" {
			continue
		}
		artifact := readFile(t, filepath.Join(cache, source.Name+"-"+source.Version+".tgz"))
		provenance := readFile(t, filepath.Join(cache, source.Name+"-"+source.Version+".tgz.prov"))
		if digestHex(artifact) != source.SHA256 || digestHex(provenance) != source.ProvenanceSHA256 {
			t.Fatal("Loki artifact or provenance differs from upstream lock")
		}
		result, err := verifier.VerifyHelmProvenance(context.Background(), service.HelmProvenanceVerificationRequest{
			Artifact: artifact, ArtifactDigest: source.SHA256, ArtifactName: source.Name + "-" + source.Version + ".tgz", Provenance: provenance,
		})
		if err != nil || !result.Verified {
			t.Fatalf("verify Loki provenance: %#v, %v", result, err)
		}
		return localUpstreamProvenanceEvidence{
			ArtifactDigest: "sha256:" + source.SHA256, ProvenanceDigest: "sha256:" + source.ProvenanceSHA256,
			PublicKeyDigest: "sha256:" + upstream.ProvenanceTrust.PublicKeySHA256,
			SignerIdentity:  result.SignerIdentity, Tools: result.ToolEvidence,
		}
	}
	t.Fatal("locked Loki chart not found")
	return localUpstreamProvenanceEvidence{}
}

func verifyAllUpstreamArchives(t *testing.T, cache string, upstream upstreamLock) {
	t.Helper()
	for _, source := range upstream.Charts {
		archive := readFile(t, filepath.Join(cache, source.Name+"-"+source.Version+".tgz"))
		if digestHex(archive) != source.SHA256 {
			t.Fatalf("%s differs from upstream lock", source.Name)
		}
		if _, err := capability.InspectHelmArchive(bytes.NewReader(archive), capability.ArchiveLimits{
			MaxCompressedBytes: 256 << 20, MaxUncompressedBytes: 768 << 20, MaxFileBytes: 128 << 20, MaxFiles: 20000,
		}); err != nil {
			t.Fatalf("inspect %s archive: %v", source.Name, err)
		}
	}
}

func buildVendoredWrapperArchive(
	t *testing.T,
	root string,
	cache string,
	upstream upstreamLock,
	chartPath string,
	_ string,
) []byte {
	t.Helper()
	chartRoot := filepath.Join(root, chartPath)
	type entry struct {
		name     string
		contents []byte
	}
	entries := []entry{}
	err := filepath.WalkDir(chartRoot, func(path string, item fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if item.IsDir() {
			return nil
		}
		if item.Type()&os.ModeSymlink != 0 || !item.Type().IsRegular() {
			return fmt.Errorf("unsupported chart entry %s", path)
		}
		relative, err := filepath.Rel(chartRoot, path)
		if err != nil || relative == "." || strings.HasPrefix(relative, "..") {
			return fmt.Errorf("unsafe chart entry %s", path)
		}
		contents, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		entries = append(entries, entry{name: filepath.ToSlash(filepath.Join("opshub-logging", relative)), contents: contents})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, source := range upstream.Charts {
		name := source.Name + "-" + source.Version + ".tgz"
		entries = append(entries, entry{name: "opshub-logging/charts/" + name, contents: readFile(t, filepath.Join(cache, name))})
	}
	sort.Slice(entries, func(left, right int) bool { return entries[left].name < entries[right].name })
	var output bytes.Buffer
	gzipWriter, err := gzip.NewWriterLevel(&output, gzip.BestCompression)
	if err != nil {
		t.Fatal(err)
	}
	gzipWriter.Header.ModTime = time.Unix(0, 0).UTC()
	gzipWriter.Header.OS = 255
	tarWriter := tar.NewWriter(gzipWriter)
	for _, item := range entries {
		header := &tar.Header{
			Name: item.name, Mode: 0o644, Size: int64(len(item.contents)), ModTime: time.Unix(0, 0).UTC(),
			Uid: 0, Gid: 0, Format: tar.FormatPAX,
		}
		if err := tarWriter.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if _, err := tarWriter.Write(item.contents); err != nil {
			t.Fatal(err)
		}
	}
	if err := tarWriter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	archive := output.Bytes()
	if _, err := loader.LoadArchive(bytes.NewReader(archive)); err != nil {
		t.Fatalf("load deterministic wrapper archive: %v", err)
	}
	return archive
}

func lockedImageSubjects(t *testing.T, upstream upstreamLock) []string {
	t.Helper()
	result := make([]string, 0, len(upstream.Images))
	for _, image := range upstream.Images {
		digest := strings.TrimPrefix(image.PlatformIndexDigest, "sha256:")
		if len(digest) != 64 {
			t.Fatalf("invalid image digest for %s", image.Name)
		}
		result = append(result, image.Reference+"@sha256:"+digest)
	}
	sort.Strings(result)
	return result
}

func requirePromotionCIEnvironment(t *testing.T, key string) string {
	t.Helper()
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		t.Skipf("%s is required for the isolated supply-chain CI test", key)
	}
	absolute, err := filepath.Abs(value)
	if err != nil || absolute == string(filepath.Separator) {
		t.Fatalf("%s is unsafe", key)
	}
	return filepath.Clean(absolute)
}

func digestHex(contents []byte) string {
	digest := sha256.Sum256(contents)
	return hex.EncodeToString(digest[:])
}
