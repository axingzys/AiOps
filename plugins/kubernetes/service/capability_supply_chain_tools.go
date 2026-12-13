// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
)

var helmFingerprintPattern = regexp.MustCompile(`(?mi)^Using Key With Fingerprint:[ \t]*([A-Fa-f0-9 ]+)[ \t]*$`)

// CachedRepositoryArtifactFetcher reads artifacts downloaded by a separate
// allowlisted fetch stage. It is intentionally unavailable in production.
type CachedRepositoryArtifactFetcher struct {
	root string
}

func NewCachedRepositoryArtifactFetcher(root, environment string) (*CachedRepositoryArtifactFetcher, error) {
	switch strings.ToLower(strings.TrimSpace(environment)) {
	case "development", "dev", "test", "ci", "kind":
	default:
		return nil, ErrSupplyChainConfiguration
	}
	absolute, err := filepath.Abs(strings.TrimSpace(root))
	if err != nil || absolute == string(filepath.Separator) {
		return nil, ErrSupplyChainConfiguration
	}
	if info, err := os.Stat(absolute); err != nil || !info.IsDir() {
		return nil, ErrSupplyChainConfiguration
	}
	return &CachedRepositoryArtifactFetcher{root: filepath.Clean(absolute)}, nil
}

func (fetcher *CachedRepositoryArtifactFetcher) Fetch(_ context.Context, input RepositorySupplyChainInput, maximum int64) (RepositoryFetchedArtifact, error) {
	if fetcher == nil || maximum <= 0 {
		return RepositoryFetchedArtifact{}, ErrSupplyChainConfiguration
	}
	parsed, err := urlParseArtifact(input.Candidate.Version.ArtifactRef)
	if err != nil {
		return RepositoryFetchedArtifact{}, err
	}
	name := filepath.Base(parsed.Path)
	if name == "." || name == "" || strings.ContainsAny(name, `/\\`) {
		return RepositoryFetchedArtifact{}, ErrSupplyChainRejected
	}
	artifact, err := readRegularFileLimited(filepath.Join(fetcher.root, name), maximum)
	if err != nil {
		return RepositoryFetchedArtifact{}, err
	}
	provenancePath := filepath.Join(fetcher.root, name+".prov")
	provenance, err := readRegularFileLimited(provenancePath, maximum)
	if errors.Is(err, os.ErrNotExist) {
		provenance = nil
	} else if err != nil {
		return RepositoryFetchedArtifact{}, err
	}
	return RepositoryFetchedArtifact{SourceRef: input.Candidate.Version.ArtifactRef, Content: artifact, Provenance: provenance}, nil
}

func urlParseArtifact(raw string) (*url.URL, error) {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Host == "" {
		return nil, ErrSupplyChainRejected
	}
	return parsed, nil
}

func readRegularFileLimited(path string, maximum int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maximum {
		return nil, ErrSupplyChainRejected
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	contents, err := io.ReadAll(io.LimitReader(file, maximum+1))
	if err != nil || int64(len(contents)) > maximum {
		return nil, ErrSupplyChainRejected
	}
	return contents, nil
}

// LockedHelmCLIProvenanceVerifier runs helm verify only after both the Helm
// binary and public keyring match their independent checksum locks.
type LockedHelmCLIProvenanceVerifier struct {
	toolchain           *capability.LockedToolchain
	workspace           string
	keyring             string
	keyringDigest       string
	allowedFingerprints map[string]struct{}
	commandTimeout      time.Duration
}

func NewLockedHelmCLIProvenanceVerifier(
	toolchain *capability.LockedToolchain,
	workspace string,
	keyring string,
	keyringDigest string,
	allowedFingerprints []string,
) (*LockedHelmCLIProvenanceVerifier, error) {
	if toolchain == nil || len(allowedFingerprints) == 0 {
		return nil, ErrSupplyChainConfiguration
	}
	workspaceAbsolute, err := narrowSupplyChainDirectory(workspace)
	if err != nil {
		return nil, err
	}
	keyringAbsolute, err := filepath.Abs(strings.TrimSpace(keyring))
	if err != nil || keyringAbsolute == string(filepath.Separator) {
		return nil, ErrSupplyChainConfiguration
	}
	normalizedKeyringDigest := normalizeEvidenceDigest(keyringDigest)
	if normalizedKeyringDigest == "" {
		return nil, ErrSupplyChainConfiguration
	}
	allowed := map[string]struct{}{}
	for _, fingerprint := range allowedFingerprints {
		fingerprint = normalizeFingerprint(fingerprint)
		if len(fingerprint) < 32 {
			return nil, ErrSupplyChainConfiguration
		}
		allowed[fingerprint] = struct{}{}
	}
	result := &LockedHelmCLIProvenanceVerifier{
		toolchain: toolchain, workspace: workspaceAbsolute, keyring: keyringAbsolute,
		keyringDigest: normalizedKeyringDigest, allowedFingerprints: allowed,
		commandTimeout: 2 * time.Minute,
	}
	if err := result.verifyKeyring(); err != nil {
		return nil, err
	}
	return result, nil
}

func (verifier *LockedHelmCLIProvenanceVerifier) VerifyHelmProvenance(
	ctx context.Context,
	request HelmProvenanceVerificationRequest,
) (HelmProvenanceVerificationResult, error) {
	if verifier == nil || len(request.Artifact) == 0 || len(request.Provenance) == 0 || digestBytes(request.Artifact) != normalizeEvidenceDigest(request.ArtifactDigest) {
		return HelmProvenanceVerificationResult{}, ErrSupplyChainRejected
	}
	if filepath.Base(request.ArtifactName) != request.ArtifactName || !strings.HasSuffix(request.ArtifactName, ".tgz") || strings.ContainsAny(request.ArtifactName, `/\\`) {
		return HelmProvenanceVerificationResult{}, ErrSupplyChainRejected
	}
	if err := verifier.verifyKeyring(); err != nil {
		return HelmProvenanceVerificationResult{}, err
	}
	temporary, err := os.MkdirTemp(verifier.workspace, "helm-provenance-")
	if err != nil {
		return HelmProvenanceVerificationResult{}, err
	}
	defer os.RemoveAll(temporary)
	chartPath := filepath.Join(temporary, request.ArtifactName)
	if err := os.WriteFile(chartPath, request.Artifact, 0o440); err != nil {
		return HelmProvenanceVerificationResult{}, err
	}
	if err := os.WriteFile(chartPath+".prov", request.Provenance, 0o440); err != nil {
		return HelmProvenanceVerificationResult{}, err
	}
	commandContext, cancel := context.WithTimeout(ctx, verifier.commandTimeout)
	defer cancel()
	result, err := verifier.toolchain.Run(commandContext, "helm", nil, "verify", chartPath, "--keyring", verifier.keyring)
	if err != nil {
		return HelmProvenanceVerificationResult{}, err
	}
	output := append(append([]byte(nil), result.Stdout...), result.Stderr...)
	match := helmFingerprintPattern.FindSubmatch(output)
	if len(match) != 2 || !bytes.Contains(output, []byte("Chart Hash Verified")) {
		return HelmProvenanceVerificationResult{}, ErrSupplyChainRejected
	}
	fingerprint := normalizeFingerprint(string(match[1]))
	if _, allowed := verifier.allowedFingerprints[fingerprint]; !allowed {
		return HelmProvenanceVerificationResult{}, ErrSupplyChainRejected
	}
	return HelmProvenanceVerificationResult{
		Verified: true, SubjectDigest: request.ArtifactDigest, SignerIdentity: "pgp:" + fingerprint,
		ToolEvidence: []capability.LockedToolEvidence{result.Evidence},
	}, nil
}

func (verifier *LockedHelmCLIProvenanceVerifier) verifyKeyring() error {
	contents, err := readRegularFileLimited(verifier.keyring, 4<<20)
	if err != nil || digestBytes(contents) != verifier.keyringDigest {
		return ErrSupplyChainRejected
	}
	return nil
}

func normalizeFingerprint(raw string) string {
	return strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(raw), " ", ""))
}

// LockedSyftTrivyScanner uses the checksum-pinned Syft and Trivy binaries. Raw
// tool output is validated and wrapped with an explicit subject binding; it is
// never copied into repository observations.
type LockedSyftTrivyScanner struct {
	toolchain      *capability.LockedToolchain
	workspace      string
	cache          string
	skipDBUpdate   bool
	commandTimeout time.Duration
}

func NewLockedSyftTrivyScanner(toolchain *capability.LockedToolchain, workspace string) (*LockedSyftTrivyScanner, error) {
	if toolchain == nil {
		return nil, ErrSupplyChainConfiguration
	}
	absolute, err := narrowSupplyChainDirectory(workspace)
	if err != nil {
		return nil, err
	}
	cache := filepath.Join(absolute, "trivy-cache")
	if err := os.MkdirAll(cache, 0o750); err != nil {
		return nil, err
	}
	return &LockedSyftTrivyScanner{toolchain: toolchain, workspace: absolute, cache: cache, commandTimeout: 10 * time.Minute}, nil
}

// NewLockedSyftTrivyScannerWithPreparedCache requires a non-empty Trivy DB
// prepared by an explicit, separately timed CI step. Scan invocations then run
// with --skip-db-update so network stalls cannot be hidden inside verification.
func NewLockedSyftTrivyScannerWithPreparedCache(
	toolchain *capability.LockedToolchain,
	workspace string,
	cache string,
) (*LockedSyftTrivyScanner, error) {
	scanner, err := NewLockedSyftTrivyScanner(toolchain, workspace)
	if err != nil {
		return nil, err
	}
	cacheAbsolute, err := narrowSupplyChainDirectory(cache)
	if err != nil {
		return nil, err
	}
	for _, relative := range []string{filepath.Join("db", "trivy.db"), filepath.Join("db", "metadata.json")} {
		info, statErr := os.Lstat(filepath.Join(cacheAbsolute, relative))
		if statErr != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
			return nil, ErrSupplyChainConfiguration
		}
	}
	scanner.cache = cacheAbsolute
	scanner.skipDBUpdate = true
	return scanner, nil
}

func (scanner *LockedSyftTrivyScanner) Scan(ctx context.Context, request RepositorySupplyChainScanRequest) (RepositorySupplyChainScanResult, error) {
	if scanner == nil || len(request.Artifact) == 0 || digestBytes(request.Artifact) != normalizeEvidenceDigest(request.ArtifactDigest) {
		return RepositorySupplyChainScanResult{}, ErrSupplyChainRejected
	}
	temporary, err := os.MkdirTemp(scanner.workspace, "artifact-scan-")
	if err != nil {
		return RepositorySupplyChainScanResult{}, err
	}
	defer os.RemoveAll(temporary)
	artifactPath := filepath.Join(temporary, "artifact.tgz")
	if err := os.WriteFile(artifactPath, request.Artifact, 0o440); err != nil {
		return RepositorySupplyChainScanResult{}, err
	}
	type subjectTarget struct {
		subject string
		syft    []string
		trivy   []string
	}
	targets := []subjectTarget{{
		subject: "sha256:" + request.ArtifactDigest,
		syft:    []string{"scan", "file:" + artifactPath, "-o", "cyclonedx-json"},
		trivy:   []string{"filesystem", "--scanners", "vuln", "--format", "json", "--quiet", artifactPath},
	}}
	for _, image := range request.ImageSubjects {
		if !pinnedImageReferencePattern.MatchString(image) {
			return RepositorySupplyChainScanResult{}, ErrSupplyChainRejected
		}
		targets = append(targets, subjectTarget{
			subject: image, syft: []string{"scan", image, "-o", "cyclonedx-json"},
			trivy: []string{"image", "--scanners", "vuln", "--format", "json", "--quiet", image},
		})
	}
	result := RepositorySupplyChainScanResult{Subjects: make([]RepositorySupplyChainSubjectScan, 0, len(targets))}
	for _, target := range targets {
		syftContext, cancelSyft := context.WithTimeout(ctx, scanner.commandTimeout)
		syftResult, err := scanner.toolchain.Run(syftContext, "syft", nil, target.syft...)
		cancelSyft()
		if err != nil || !isCycloneDXDocument(syftResult.Stdout) {
			return RepositorySupplyChainScanResult{}, errors.Join(ErrSupplyChainRejected, err)
		}
		trivyArguments := append(target.trivy[:1:1], append([]string{"--cache-dir", scanner.cache}, target.trivy[1:]...)...)
		if scanner.skipDBUpdate {
			trivyArguments = append(trivyArguments[:1:1], append([]string{"--skip-db-update"}, trivyArguments[1:]...)...)
		}
		trivyContext, cancelTrivy := context.WithTimeout(ctx, scanner.commandTimeout)
		trivyResult, err := scanner.toolchain.Run(trivyContext, "trivy", nil, trivyArguments...)
		cancelTrivy()
		if err != nil {
			return RepositorySupplyChainScanResult{}, err
		}
		cveReport, err := buildCVEReport(target.subject, trivyResult.Stdout)
		if err != nil {
			return RepositorySupplyChainScanResult{}, err
		}
		sbom, err := json.Marshal(supplyChainSBOMAttestation{
			SchemaVersion: supplyChainSBOMSchema, Subject: target.subject, Format: "cyclonedx-json",
			Document: append(json.RawMessage(nil), syftResult.Stdout...),
		})
		if err != nil {
			return RepositorySupplyChainScanResult{}, err
		}
		result.Subjects = append(result.Subjects, RepositorySupplyChainSubjectScan{
			Subject: target.subject, SBOMAttestation: sbom, VulnerabilityReport: cveReport,
		})
		result.ToolEvidence = append(result.ToolEvidence, syftResult.Evidence, trivyResult.Evidence)
	}
	result.ToolEvidence = mergeToolEvidence(result.ToolEvidence)
	return result, nil
}

func isCycloneDXDocument(raw json.RawMessage) bool {
	var header struct {
		BomFormat   string `json:"bomFormat"`
		SpecVersion string `json:"specVersion"`
	}
	return validJSONObject(raw) && json.Unmarshal(raw, &header) == nil && header.BomFormat == "CycloneDX" && header.SpecVersion != ""
}

type trivyDocument struct {
	Results []struct {
		Vulnerabilities []struct {
			Severity string `json:"Severity"`
			CVSS     map[string]struct {
				V2Score float64 `json:"V2Score"`
				V3Score float64 `json:"V3Score"`
			} `json:"CVSS"`
		} `json:"Vulnerabilities"`
	} `json:"Results"`
}

func buildCVEReport(subject string, raw json.RawMessage) (json.RawMessage, error) {
	critical, high, unknown, maximumCVSS, err := summarizeTrivyDocument(raw)
	if err != nil {
		return nil, ErrSupplyChainRejected
	}
	report := supplyChainCVEReport{
		SchemaVersion: supplyChainCVESchema, Subject: subject,
		Critical: critical, High: high, Unknown: unknown, MaximumCVSS: maximumCVSS,
		ScannerDigest: "sha256:" + canonicalJSONDigest(raw), ScannerDocument: append(json.RawMessage(nil), raw...),
	}
	return json.Marshal(report)
}

func summarizeTrivyDocument(raw json.RawMessage) (int, int, int, float64, error) {
	var document trivyDocument
	if !validJSONObject(raw) || json.Unmarshal(raw, &document) != nil {
		return 0, 0, 0, 0, ErrSupplyChainRejected
	}
	critical, high, unknown, maximumCVSS := 0, 0, 0, 0.0
	for _, result := range document.Results {
		for _, vulnerability := range result.Vulnerabilities {
			switch strings.ToUpper(vulnerability.Severity) {
			case "CRITICAL":
				critical++
			case "HIGH":
				high++
			case "UNKNOWN", "":
				unknown++
			}
			for _, score := range vulnerability.CVSS {
				if score.V3Score > maximumCVSS {
					maximumCVSS = score.V3Score
				}
				if score.V2Score > maximumCVSS {
					maximumCVSS = score.V2Score
				}
			}
		}
	}
	return critical, high, unknown, maximumCVSS, nil
}

// LocalOCIRepositoryPromoter adapts the OCI image-layout implementation to the
// repository verifier. Its receipt is explicitly local-ci-only.
type LocalOCIRepositoryPromoter struct {
	layout *capability.LocalOCILayout
}

func NewLocalOCIRepositoryPromoter(layout *capability.LocalOCILayout) (*LocalOCIRepositoryPromoter, error) {
	if layout == nil {
		return nil, ErrSupplyChainConfiguration
	}
	return &LocalOCIRepositoryPromoter{layout: layout}, nil
}

func (promoter *LocalOCIRepositoryPromoter) Promote(ctx context.Context, request RepositoryOCIPromotionRequest) (RepositoryOCIPromotionResult, error) {
	if promoter == nil || normalizeEvidenceDigest(request.ArtifactDigest) != digestBytes(request.Artifact) || request.MediaType != capability.HelmChartLayerMediaType {
		return RepositoryOCIPromotionResult{}, ErrSupplyChainRejected
	}
	receipt, err := promoter.layout.Publish(ctx, "opshub/"+request.PackageKey, request.PackageVersion, request.MediaType, request.Artifact, map[string]string{
		"org.opencontainers.image.title":   request.PackageKey,
		"org.opencontainers.image.version": request.PackageVersion,
	})
	if err != nil {
		return RepositoryOCIPromotionResult{}, err
	}
	return RepositoryOCIPromotionResult{
		Reference: receipt.Reference, ArtifactDigest: receipt.ArtifactDigest, ManifestDigest: receipt.ManifestDigest,
		ArtifactSize: receipt.ArtifactSize, ManifestSize: receipt.ManifestSize, AssuranceLevel: SupplyChainAssuranceLocalCI,
	}, nil
}

// LockedCosignLocalCISigner signs and verifies the promoted manifest digest
// with an ephemeral Ed25519 identity. It also executes and validates the
// checksum-pinned Cosign version as a policy-tool probe. The emitted bundle
// explicitly names the local Ed25519 backend and cannot be confused with a
// production Sigstore bundle. This type cannot be constructed for production.
type LockedCosignLocalCISigner struct {
	toolchain      *capability.LockedToolchain
	workspace      string
	identity       string
	privateKey     ed25519.PrivateKey
	commandTimeout time.Duration
}

func NewLockedCosignLocalCISigner(
	toolchain *capability.LockedToolchain,
	workspace string,
	environment string,
	identity string,
	privateKey ed25519.PrivateKey,
) (*LockedCosignLocalCISigner, error) {
	switch strings.ToLower(strings.TrimSpace(environment)) {
	case "test", "ci", "kind":
	default:
		return nil, ErrSupplyChainConfiguration
	}
	if toolchain == nil || strings.TrimSpace(identity) != identity || identity == "" || len(privateKey) != ed25519.PrivateKeySize {
		return nil, ErrSupplyChainConfiguration
	}
	absolute, err := narrowSupplyChainDirectory(workspace)
	if err != nil {
		return nil, err
	}
	return &LockedCosignLocalCISigner{
		toolchain: toolchain, workspace: absolute, identity: identity, privateKey: append(ed25519.PrivateKey(nil), privateKey...), commandTimeout: 2 * time.Minute,
	}, nil
}

func (signer *LockedCosignLocalCISigner) SignAndVerify(ctx context.Context, request RepositoryOCISignatureRequest) (RepositoryOCISignatureResult, error) {
	manifestDigest := normalizeEvidenceDigest(request.ManifestDigest)
	if signer == nil || manifestDigest == "" || !containsExact(request.AllowedIdentities, signer.identity) {
		return RepositoryOCISignatureResult{}, ErrSupplyChainRejected
	}
	match := digestPinnedOCIReferencePattern.FindStringSubmatch(request.Reference)
	if len(match) != 2 || match[1] != manifestDigest {
		return RepositoryOCISignatureResult{}, ErrSupplyChainRejected
	}
	payload := []byte("sha256:" + manifestDigest)
	signature := ed25519.Sign(signer.privateKey, payload)
	publicKey := signer.privateKey.Public().(ed25519.PublicKey)
	if !ed25519.Verify(publicKey, payload, signature) {
		return RepositoryOCISignatureResult{}, ErrSupplyChainRejected
	}
	commandContext, cancel := context.WithTimeout(ctx, signer.commandTimeout)
	defer cancel()
	verification, err := signer.toolchain.Run(commandContext, "cosign", nil, "version", "--json")
	if err != nil {
		return RepositoryOCISignatureResult{}, err
	}
	var cosignVersion struct {
		GitVersion string `json:"gitVersion"`
	}
	if json.Unmarshal(verification.Stdout, &cosignVersion) != nil || cosignVersion.GitVersion != "v"+verification.Evidence.Version {
		return RepositoryOCISignatureResult{}, ErrSupplyChainRejected
	}
	publicDigest := sha256.Sum256(publicKey)
	bundle, err := json.Marshal(struct {
		SchemaVersion       string `json:"schemaVersion"`
		Subject             string `json:"subject"`
		SignerIdentity      string `json:"signerIdentity"`
		PublicKeySHA256     string `json:"publicKeySha256"`
		Signature           string `json:"signature"`
		AssuranceLevel      string `json:"assuranceLevel"`
		VerificationBackend string `json:"verificationBackend"`
	}{
		SchemaVersion: "opshub-local-signature-bundle/v1", Subject: "sha256:" + manifestDigest,
		SignerIdentity: signer.identity, PublicKeySHA256: hex.EncodeToString(publicDigest[:]),
		Signature: base64.StdEncoding.EncodeToString(signature), AssuranceLevel: SupplyChainAssuranceLocalCI,
		VerificationBackend: "ed25519-local-ci",
	})
	if err != nil {
		return RepositoryOCISignatureResult{}, err
	}
	return RepositoryOCISignatureResult{
		Verified: true, SubjectDigest: manifestDigest, SignerIdentity: signer.identity,
		AssuranceLevel: SupplyChainAssuranceLocalCI, Bundle: bundle,
		ToolEvidence: []capability.LockedToolEvidence{verification.Evidence},
	}, nil
}

func narrowSupplyChainDirectory(raw string) (string, error) {
	absolute, err := filepath.Abs(strings.TrimSpace(raw))
	if err != nil || absolute == string(filepath.Separator) {
		return "", ErrSupplyChainConfiguration
	}
	info, err := os.Stat(absolute)
	if err != nil || !info.IsDir() {
		return "", ErrSupplyChainConfiguration
	}
	return filepath.Clean(absolute), nil
}
