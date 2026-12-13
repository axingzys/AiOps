// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

const (
	SupplyChainAssuranceLocalCI          = "local-ci-only"
	SupplyChainAssuranceSharedProduction = "shared-production"

	supplyChainEvidenceSchema = "opshub-supply-chain-evidence/v1"
	supplyChainSBOMSchema     = "opshub-sbom-attestation/v1"
	supplyChainCVESchema      = "opshub-cve-report/v1"
)

var (
	ErrSupplyChainConfiguration = errors.New("supply-chain verifier configuration is invalid")
	ErrSupplyChainRejected      = errors.New("supply-chain evidence rejected")

	digestPinnedOCIReferencePattern = regexp.MustCompile(`^oci://[^/@:?#]+(?::[0-9]+)?/[a-z0-9][a-z0-9._/-]*@sha256:([a-f0-9]{64})$`)
	pinnedImageReferencePattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]*@sha256:[a-f0-9]{64}$`)
)

type SupplyChainVerificationError struct {
	Code  string
	Cause error
}

func (failure *SupplyChainVerificationError) Error() string {
	if failure == nil {
		return "supply-chain verification failed"
	}
	return failure.Code
}

func (failure *SupplyChainVerificationError) Unwrap() error {
	if failure == nil {
		return nil
	}
	return failure.Cause
}

type RepositoryFetchedArtifact struct {
	SourceRef  string
	Content    []byte
	Provenance []byte
}

type RepositoryArtifactFetcher interface {
	Fetch(context.Context, RepositorySupplyChainInput, int64) (RepositoryFetchedArtifact, error)
}

type HelmProvenanceVerificationRequest struct {
	Artifact       []byte
	ArtifactDigest string
	ArtifactName   string
	Provenance     []byte
}

type HelmProvenanceVerificationResult struct {
	Verified       bool
	SubjectDigest  string
	SignerIdentity string
	ToolEvidence   []capability.LockedToolEvidence
}

type HelmProvenanceVerifier interface {
	VerifyHelmProvenance(context.Context, HelmProvenanceVerificationRequest) (HelmProvenanceVerificationResult, error)
}

type RepositorySupplyChainScanRequest struct {
	Artifact       []byte
	ArtifactDigest string
	ImageSubjects  []string
}

type RepositorySupplyChainSubjectScan struct {
	Subject             string
	SBOMAttestation     json.RawMessage
	VulnerabilityReport json.RawMessage
}

type RepositorySupplyChainScanResult struct {
	Subjects     []RepositorySupplyChainSubjectScan
	ToolEvidence []capability.LockedToolEvidence
}

type RepositorySupplyChainScanner interface {
	Scan(context.Context, RepositorySupplyChainScanRequest) (RepositorySupplyChainScanResult, error)
}

type RepositoryOCIPromotionRequest struct {
	PackageKey     string
	PackageVersion string
	Artifact       []byte
	ArtifactDigest string
	MediaType      string
}

type RepositoryOCIPromotionResult struct {
	Reference      string
	ArtifactDigest string
	ManifestDigest string
	ArtifactSize   int64
	ManifestSize   int64
	AssuranceLevel string
}

type RepositoryOCIPromoter interface {
	Promote(context.Context, RepositoryOCIPromotionRequest) (RepositoryOCIPromotionResult, error)
}

type RepositoryOCISignatureRequest struct {
	Reference         string
	ManifestDigest    string
	AllowedIdentities []string
}

type RepositoryOCISignatureResult struct {
	Verified         bool
	SubjectDigest    string
	SignerIdentity   string
	AssuranceLevel   string
	TrustRootDigest  string
	TrustRootVersion string
	Bundle           json.RawMessage
	ToolEvidence     []capability.LockedToolEvidence
}

type RepositoryOCISignatureVerifier interface {
	SignAndVerify(context.Context, RepositoryOCISignatureRequest) (RepositoryOCISignatureResult, error)
}

// RepositorySharedArtifactStore is the durable shared copy used by lifecycle
// execution. The signed OCI digest remains supply-chain evidence, while this
// store preserves the exact chart bytes for the full Revision retention period.
type RepositorySharedArtifactStore interface {
	capability.ArtifactStore
	ConfigurationFingerprint() (string, error)
}

type LockedRepositorySupplyChainVerifierConfig struct {
	Environment               string
	RequiredAssurance         string
	MaxArtifactBytes          int64
	ArchiveLimits             capability.ArchiveLimits
	ToolLock                  capability.VerificationToolLock
	Fetcher                   RepositoryArtifactFetcher
	Provenance                HelmProvenanceVerifier
	Scanner                   RepositorySupplyChainScanner
	Promoter                  RepositoryOCIPromoter
	Signature                 RepositoryOCISignatureVerifier
	ArtifactStore             RepositorySharedArtifactStore
	SignatureTrustRootDigest  string
	SignatureTrustRootVersion string
	ProductionReadiness       *ProductionSupplyChainReadinessPermit
}

// LockedRepositorySupplyChainVerifier is the concrete repository verifier. It
// treats every adapter result as untrusted and independently checks subject
// bindings, locked verifier identities, policy, digests and immutable OCI refs.
type LockedRepositorySupplyChainVerifier struct {
	config LockedRepositorySupplyChainVerifierConfig
	now    func() time.Time
}

func NewLockedRepositorySupplyChainVerifier(config LockedRepositorySupplyChainVerifierConfig) (*LockedRepositorySupplyChainVerifier, error) {
	if config.Fetcher == nil || config.Provenance == nil || config.Scanner == nil || config.Promoter == nil || config.Signature == nil ||
		config.MaxArtifactBytes <= 0 || config.ArchiveLimits.MaxCompressedBytes <= 0 || config.ArchiveLimits.MaxUncompressedBytes <= 0 ||
		config.ArchiveLimits.MaxFileBytes <= 0 || config.ArchiveLimits.MaxFiles <= 0 {
		return nil, ErrSupplyChainConfiguration
	}
	if err := config.ToolLock.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSupplyChainConfiguration, err)
	}
	if err := requireLockedTools(config.ToolLock, []string{"helm", "syft", "trivy", "cosign"}); err != nil {
		return nil, err
	}
	environment := strings.ToLower(strings.TrimSpace(config.Environment))
	switch environment {
	case "development", "dev", "test", "ci", "kind":
		if config.RequiredAssurance != SupplyChainAssuranceLocalCI && config.RequiredAssurance != SupplyChainAssuranceSharedProduction {
			return nil, ErrSupplyChainConfiguration
		}
	case "production":
		if config.RequiredAssurance != SupplyChainAssuranceSharedProduction {
			return nil, ErrSupplyChainConfiguration
		}
		if config.ProductionReadiness == nil {
			return nil, ErrSupplyChainConfiguration
		}
	default:
		return nil, ErrSupplyChainConfiguration
	}
	if config.RequiredAssurance == SupplyChainAssuranceSharedProduction {
		trustRootDigest, err := capability.NormalizeSHA256(config.SignatureTrustRootDigest)
		if err != nil || !validSupplyChainTrustRootVersion(config.SignatureTrustRootVersion) || config.ArtifactStore == nil {
			return nil, ErrSupplyChainConfiguration
		}
		fingerprint, fingerprintErr := config.ArtifactStore.ConfigurationFingerprint()
		if fingerprintErr != nil || normalizeEvidenceDigest(fingerprint) == "" {
			return nil, ErrSupplyChainConfiguration
		}
		config.SignatureTrustRootDigest = trustRootDigest
	} else if config.SignatureTrustRootDigest != "" || config.SignatureTrustRootVersion != "" {
		return nil, ErrSupplyChainConfiguration
	}
	if environment == "production" && config.ProductionReadiness.validateVerifier(config, time.Now().UTC()) != nil {
		return nil, ErrSupplyChainConfiguration
	}
	config.Environment = environment
	return &LockedRepositorySupplyChainVerifier{config: config, now: func() time.Time { return time.Now().UTC() }}, nil
}

func NewEmbeddedRepositorySupplyChainVerifier(config LockedRepositorySupplyChainVerifierConfig) (*LockedRepositorySupplyChainVerifier, error) {
	lock, err := capability.LoadVerificationToolLock()
	if err != nil {
		return nil, err
	}
	config.ToolLock = lock
	return NewLockedRepositorySupplyChainVerifier(config)
}

func (verifier *LockedRepositorySupplyChainVerifier) Verify(ctx context.Context, input RepositorySupplyChainInput) (RepositorySupplyChainVerification, error) {
	if verifier == nil || ctx == nil {
		return RepositorySupplyChainVerification{}, supplyChainFailure("SUPPLY_CHAIN_VERIFIER_UNAVAILABLE", ErrSupplyChainConfiguration)
	}
	if verifier.config.Environment == "production" &&
		verifier.config.ProductionReadiness.validateVerifier(verifier.config, time.Now().UTC()) != nil {
		return RepositorySupplyChainVerification{}, supplyChainFailure("PRODUCTION_READINESS_REQUIRED", ErrSupplyChainConfiguration)
	}
	if err := ctx.Err(); err != nil {
		return RepositorySupplyChainVerification{}, err
	}
	policy, err := decodeSupplyChainTrustPolicy(input.RepositoryType, input.TrustPolicyJSON)
	if err != nil {
		return RepositorySupplyChainVerification{}, err
	}
	imageSubjects, err := decodePinnedImageInventory(input.Candidate.Version.ImagesJSON)
	if err != nil {
		return RepositorySupplyChainVerification{}, err
	}
	fetched, err := verifier.config.Fetcher.Fetch(ctx, input, verifier.config.MaxArtifactBytes)
	if err != nil {
		return RepositorySupplyChainVerification{}, supplyChainFailure("ARTIFACT_FETCH_FAILED", err)
	}
	if fetched.SourceRef != input.Candidate.Version.ArtifactRef || len(fetched.Content) == 0 || int64(len(fetched.Content)) > verifier.config.MaxArtifactBytes {
		return RepositorySupplyChainVerification{}, supplyChainFailure("ARTIFACT_SOURCE_MISMATCH", ErrSupplyChainRejected)
	}
	artifactDigest := digestBytes(fetched.Content)
	expectedDigest, err := capability.NormalizeSHA256(input.Candidate.Version.ArtifactDigest)
	if err != nil || artifactDigest != expectedDigest {
		return RepositorySupplyChainVerification{}, supplyChainFailure("ARTIFACT_DIGEST_MISMATCH", ErrSupplyChainRejected)
	}
	inspection, err := capability.InspectHelmArchive(bytes.NewReader(fetched.Content), verifier.config.ArchiveLimits)
	if err != nil {
		return RepositorySupplyChainVerification{}, supplyChainFailure("ARTIFACT_ARCHIVE_REJECTED", err)
	}

	provenanceEvidence := HelmProvenanceVerificationResult{SubjectDigest: artifactDigest}
	if policy.RequireProvenance {
		if len(fetched.Provenance) == 0 {
			return RepositorySupplyChainVerification{}, supplyChainFailure("HELM_PROVENANCE_REQUIRED", ErrSupplyChainRejected)
		}
		provenanceEvidence, err = verifier.config.Provenance.VerifyHelmProvenance(ctx, HelmProvenanceVerificationRequest{
			Artifact: fetched.Content, ArtifactDigest: artifactDigest, ArtifactName: supplyChainArtifactName(fetched.SourceRef), Provenance: fetched.Provenance,
		})
		if err != nil || !provenanceEvidence.Verified || normalizeEvidenceDigest(provenanceEvidence.SubjectDigest) != artifactDigest {
			return RepositorySupplyChainVerification{}, supplyChainFailure("HELM_PROVENANCE_REJECTED", errors.Join(ErrSupplyChainRejected, err))
		}
		if strings.TrimSpace(provenanceEvidence.SignerIdentity) == "" {
			return RepositorySupplyChainVerification{}, supplyChainFailure("HELM_PROVENANCE_SIGNER_INVALID", ErrSupplyChainRejected)
		}
		if err := validateToolEvidence(verifier.config.ToolLock, []string{"helm"}, provenanceEvidence.ToolEvidence); err != nil {
			return RepositorySupplyChainVerification{}, err
		}
	}

	scans, err := verifier.config.Scanner.Scan(ctx, RepositorySupplyChainScanRequest{
		Artifact: fetched.Content, ArtifactDigest: artifactDigest, ImageSubjects: imageSubjects,
	})
	if err != nil {
		return RepositorySupplyChainVerification{}, supplyChainFailure("SECURITY_SCAN_FAILED", err)
	}
	if err := validateToolEvidence(verifier.config.ToolLock, []string{"syft", "trivy"}, scans.ToolEvidence); err != nil {
		return RepositorySupplyChainVerification{}, err
	}
	scanSummaries, err := validateSubjectScans(policy, artifactDigest, imageSubjects, scans.Subjects)
	if err != nil {
		return RepositorySupplyChainVerification{}, err
	}

	promotion, err := verifier.config.Promoter.Promote(ctx, RepositoryOCIPromotionRequest{
		PackageKey: input.Candidate.Package.PackageKey, PackageVersion: input.Candidate.Version.Version,
		Artifact: fetched.Content, ArtifactDigest: artifactDigest, MediaType: capability.HelmChartLayerMediaType,
	})
	if err != nil {
		return RepositorySupplyChainVerification{}, supplyChainFailure("OCI_PROMOTION_FAILED", err)
	}
	if err := validatePromotionResult(verifier.config.RequiredAssurance, artifactDigest, int64(len(fetched.Content)), promotion); err != nil {
		return RepositorySupplyChainVerification{}, err
	}
	signature, err := verifier.config.Signature.SignAndVerify(ctx, RepositoryOCISignatureRequest{
		Reference: promotion.Reference, ManifestDigest: promotion.ManifestDigest,
		AllowedIdentities: append([]string(nil), policy.AllowedSignerIdentities...),
	})
	if err != nil || !signature.Verified || normalizeEvidenceDigest(signature.SubjectDigest) != promotion.ManifestDigest ||
		signature.AssuranceLevel != verifier.config.RequiredAssurance ||
		!containsExact(policy.AllowedSignerIdentities, signature.SignerIdentity) {
		return RepositorySupplyChainVerification{}, supplyChainFailure("OCI_SIGNATURE_REJECTED", errors.Join(ErrSupplyChainRejected, err))
	}
	if verifier.config.RequiredAssurance == SupplyChainAssuranceSharedProduction &&
		(normalizeEvidenceDigest(signature.TrustRootDigest) != verifier.config.SignatureTrustRootDigest ||
			signature.TrustRootVersion != verifier.config.SignatureTrustRootVersion) {
		return RepositorySupplyChainVerification{}, supplyChainFailure("OCI_SIGNATURE_TRUST_ROOT_REJECTED", ErrSupplyChainRejected)
	}
	if err := validateToolEvidence(verifier.config.ToolLock, []string{"cosign"}, signature.ToolEvidence); err != nil {
		return RepositorySupplyChainVerification{}, err
	}
	var signatureBundle struct {
		SchemaVersion    string `json:"schemaVersion"`
		Subject          string `json:"subject"`
		SignerIdentity   string `json:"signerIdentity"`
		AssuranceLevel   string `json:"assuranceLevel"`
		TrustRootDigest  string `json:"trustRootDigest"`
		TrustRootVersion string `json:"trustRootVersion"`
	}
	if !validJSONObject(signature.Bundle) || json.Unmarshal(signature.Bundle, &signatureBundle) != nil || signatureBundle.SchemaVersion == "" ||
		normalizeEvidenceDigest(signatureBundle.Subject) != promotion.ManifestDigest || signatureBundle.SignerIdentity != signature.SignerIdentity ||
		signatureBundle.AssuranceLevel != signature.AssuranceLevel {
		return RepositorySupplyChainVerification{}, supplyChainFailure("OCI_SIGNATURE_BUNDLE_INVALID", ErrSupplyChainRejected)
	}
	if verifier.config.RequiredAssurance == SupplyChainAssuranceSharedProduction &&
		(normalizeEvidenceDigest(signatureBundle.TrustRootDigest) != verifier.config.SignatureTrustRootDigest ||
			signatureBundle.TrustRootVersion != verifier.config.SignatureTrustRootVersion) {
		return RepositorySupplyChainVerification{}, supplyChainFailure("OCI_SIGNATURE_BUNDLE_INVALID", ErrSupplyChainRejected)
	}

	artifactStorageRef := promotion.Reference
	artifactStoreSummary := supplyChainArtifactStoreSummary{Required: verifier.config.Environment == "production"}
	if verifier.config.ArtifactStore != nil {
		location, storeErr := verifier.config.ArtifactStore.Put(ctx, artifactDigest, bytes.NewReader(fetched.Content))
		if storeErr != nil {
			return RepositorySupplyChainVerification{}, supplyChainFailure("SHARED_ARTIFACT_STORE_FAILED", storeErr)
		}
		fingerprint, fingerprintErr := verifier.config.ArtifactStore.ConfigurationFingerprint()
		if fingerprintErr != nil || normalizeEvidenceDigest(fingerprint) == "" ||
			validateSharedArtifactLocation(location, artifactDigest, int64(len(fetched.Content))) != nil {
			return RepositorySupplyChainVerification{}, supplyChainFailure("SHARED_ARTIFACT_RECEIPT_INVALID", ErrSupplyChainRejected)
		}
		artifactStorageRef = location.StorageRef
		artifactStoreSummary = supplyChainArtifactStoreSummary{
			Required: verifier.config.Environment == "production", Archived: true, Reference: location.StorageRef,
			ConfigurationDigest: "sha256:" + normalizeEvidenceDigest(fingerprint),
		}
	}

	securityJSON, err := json.Marshal(struct {
		SchemaVersion string                      `json:"schemaVersion"`
		Subjects      []supplyChainSubjectSummary `json:"subjects"`
	}{SchemaVersion: "opshub-security-summary/v1", Subjects: scanSummaries})
	if err != nil {
		return RepositorySupplyChainVerification{}, err
	}
	toolEvidence := mergeToolEvidence(provenanceEvidence.ToolEvidence, scans.ToolEvidence, signature.ToolEvidence)
	evidenceJSON, err := json.Marshal(struct {
		SchemaVersion       string                          `json:"schemaVersion"`
		AssuranceLevel      string                          `json:"assuranceLevel"`
		SourceRef           string                          `json:"sourceRef"`
		SourceDigest        string                          `json:"sourceDigest"`
		Archive             capability.ArchiveInspection    `json:"archive"`
		Provenance          supplyChainProvenanceSummary    `json:"provenance"`
		Promotion           supplyChainPromotionSummary     `json:"promotion"`
		ArtifactStore       supplyChainArtifactStoreSummary `json:"artifactStore"`
		ToolLockFingerprint string                          `json:"toolLockFingerprint"`
		Tools               []capability.LockedToolEvidence `json:"tools"`
	}{
		SchemaVersion: supplyChainEvidenceSchema, AssuranceLevel: promotion.AssuranceLevel,
		SourceRef: fetched.SourceRef, SourceDigest: "sha256:" + artifactDigest, Archive: inspection,
		Provenance: supplyChainProvenanceSummary{
			Required: policy.RequireProvenance, Verified: !policy.RequireProvenance || provenanceEvidence.Verified,
			SignerIdentity: provenanceEvidence.SignerIdentity,
		},
		Promotion: supplyChainPromotionSummary{
			Reference: promotion.Reference, ArtifactDigest: "sha256:" + promotion.ArtifactDigest,
			ManifestDigest: "sha256:" + promotion.ManifestDigest, SignerIdentity: signature.SignerIdentity,
			SignatureBundleDigest: "sha256:" + digestBytes(signature.Bundle), AssuranceLevel: signature.AssuranceLevel,
			TrustRootDigest: prefixedOptionalDigest(signature.TrustRootDigest), TrustRootVersion: signature.TrustRootVersion,
		},
		ArtifactStore:       artifactStoreSummary,
		ToolLockFingerprint: verifier.config.ToolLock.Fingerprint(), Tools: toolEvidence,
	})
	if err != nil {
		return RepositorySupplyChainVerification{}, err
	}
	return RepositorySupplyChainVerification{
		Verified: true, ObservedDigest: artifactDigest, ArtifactMediaType: capability.HelmChartLayerMediaType,
		ArtifactSize: uint64(len(fetched.Content)), ArtifactStorageRef: artifactStorageRef,
		VerifiedAt: verifier.now().UTC(), SignatureStatus: "Verified",
		SecuritySummaryJSON: securityJSON, EvidenceRedactedJSON: evidenceJSON,
	}, nil
}

type supplyChainImageInventory struct {
	SchemaVersion string `json:"schemaVersion"`
	Items         []struct {
		Reference string `json:"reference"`
	} `json:"items"`
}

func decodePinnedImageInventory(raw json.RawMessage) ([]string, error) {
	var inventory supplyChainImageInventory
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&inventory); err != nil || inventory.SchemaVersion != "opshub-image-inventory/v1" {
		return nil, supplyChainFailure("IMAGE_INVENTORY_INVALID", ErrSupplyChainRejected)
	}
	if err := requireJSONEOF(decoder); err != nil {
		return nil, supplyChainFailure("IMAGE_INVENTORY_INVALID", err)
	}
	seen := make(map[string]struct{}, len(inventory.Items))
	result := make([]string, 0, len(inventory.Items))
	for _, item := range inventory.Items {
		if !pinnedImageReferencePattern.MatchString(item.Reference) {
			return nil, supplyChainFailure("IMAGE_DIGEST_REQUIRED", ErrSupplyChainRejected)
		}
		if _, duplicate := seen[item.Reference]; duplicate {
			return nil, supplyChainFailure("IMAGE_INVENTORY_DUPLICATE", ErrSupplyChainRejected)
		}
		seen[item.Reference] = struct{}{}
		result = append(result, item.Reference)
	}
	sort.Strings(result)
	return result, nil
}

func decodeSupplyChainTrustPolicy(repositoryType model.RepositoryType, raw json.RawMessage) (CapabilityRepositoryTrustPolicy, error) {
	var policy CapabilityRepositoryTrustPolicy
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&policy); err != nil || requireJSONEOF(decoder) != nil {
		return CapabilityRepositoryTrustPolicy{}, supplyChainFailure("REPOSITORY_TRUST_POLICY_INVALID", ErrSupplyChainRejected)
	}
	if !policy.RequireDigest || !policy.RequireOCISignature || !policy.RequireSBOM || len(policy.AllowedSignerIdentities) == 0 {
		return CapabilityRepositoryTrustPolicy{}, supplyChainFailure("REPOSITORY_TRUST_POLICY_INCOMPLETE", ErrSupplyChainRejected)
	}
	if repositoryType == model.RepositoryTypeHelmHTTP && !policy.RequireProvenance {
		return CapabilityRepositoryTrustPolicy{}, supplyChainFailure("HELM_PROVENANCE_REQUIRED", ErrSupplyChainRejected)
	}
	if repositoryType != model.RepositoryTypeHelmHTTP && repositoryType != model.RepositoryTypeHelmOCI {
		return CapabilityRepositoryTrustPolicy{}, supplyChainFailure("REPOSITORY_TYPE_UNSUPPORTED", ErrSupplyChainRejected)
	}
	if policy.MaximumCVSS != nil && (*policy.MaximumCVSS < 0 || *policy.MaximumCVSS > 10) {
		return CapabilityRepositoryTrustPolicy{}, supplyChainFailure("REPOSITORY_TRUST_POLICY_INVALID", ErrSupplyChainRejected)
	}
	seen := map[string]struct{}{}
	for _, identity := range policy.AllowedSignerIdentities {
		if strings.TrimSpace(identity) != identity || identity == "" {
			return CapabilityRepositoryTrustPolicy{}, supplyChainFailure("REPOSITORY_SIGNER_IDENTITY_INVALID", ErrSupplyChainRejected)
		}
		if _, duplicate := seen[identity]; duplicate {
			return CapabilityRepositoryTrustPolicy{}, supplyChainFailure("REPOSITORY_SIGNER_IDENTITY_INVALID", ErrSupplyChainRejected)
		}
		seen[identity] = struct{}{}
	}
	return policy, nil
}

type supplyChainSBOMAttestation struct {
	SchemaVersion string          `json:"schemaVersion"`
	Subject       string          `json:"subject"`
	Format        string          `json:"format"`
	Document      json.RawMessage `json:"document"`
}

type supplyChainCVEReport struct {
	SchemaVersion   string          `json:"schemaVersion"`
	Subject         string          `json:"subject"`
	Critical        int             `json:"critical"`
	High            int             `json:"high"`
	Unknown         int             `json:"unknown"`
	MaximumCVSS     float64         `json:"maximumCvss"`
	ScannerDigest   string          `json:"scannerDocumentDigest"`
	ScannerDocument json.RawMessage `json:"scannerDocument"`
}

type supplyChainSubjectSummary struct {
	Subject         string  `json:"subject"`
	SBOMDigest      string  `json:"sbomDigest"`
	CVEReportDigest string  `json:"cveReportDigest"`
	Critical        int     `json:"critical"`
	High            int     `json:"high"`
	Unknown         int     `json:"unknown"`
	MaximumCVSS     float64 `json:"maximumCvss"`
}

func validateSubjectScans(
	policy CapabilityRepositoryTrustPolicy,
	artifactDigest string,
	images []string,
	scans []RepositorySupplyChainSubjectScan,
) ([]supplyChainSubjectSummary, error) {
	expected := make(map[string]struct{}, len(images)+1)
	expected["sha256:"+artifactDigest] = struct{}{}
	for _, image := range images {
		expected[image] = struct{}{}
	}
	if len(scans) != len(expected) {
		return nil, supplyChainFailure("SECURITY_SCAN_INCOMPLETE", ErrSupplyChainRejected)
	}
	summaries := make([]supplyChainSubjectSummary, 0, len(scans))
	for _, scan := range scans {
		if _, found := expected[scan.Subject]; !found {
			return nil, supplyChainFailure("SECURITY_SCAN_SUBJECT_MISMATCH", ErrSupplyChainRejected)
		}
		delete(expected, scan.Subject)
		var sbom supplyChainSBOMAttestation
		if !decodeStrictJSONObject(scan.SBOMAttestation, &sbom) || sbom.SchemaVersion != supplyChainSBOMSchema ||
			sbom.Subject != scan.Subject || sbom.Format != "cyclonedx-json" || !validJSONObject(sbom.Document) {
			return nil, supplyChainFailure("SBOM_INVALID", ErrSupplyChainRejected)
		}
		var documentHeader struct {
			BomFormat   string `json:"bomFormat"`
			SpecVersion string `json:"specVersion"`
		}
		if err := json.Unmarshal(sbom.Document, &documentHeader); err != nil || documentHeader.BomFormat != "CycloneDX" || documentHeader.SpecVersion == "" {
			return nil, supplyChainFailure("SBOM_FORMAT_UNSUPPORTED", ErrSupplyChainRejected)
		}
		var report supplyChainCVEReport
		if !decodeStrictJSONObject(scan.VulnerabilityReport, &report) {
			return nil, supplyChainFailure("CVE_REPORT_INVALID", ErrSupplyChainRejected)
		}
		if report.SchemaVersion != supplyChainCVESchema || report.Subject != scan.Subject {
			return nil, supplyChainFailure("CVE_REPORT_SUBJECT_MISMATCH", ErrSupplyChainRejected)
		}
		if report.Critical < 0 || report.High < 0 || report.Unknown < 0 || report.MaximumCVSS < 0 || report.MaximumCVSS > 10 {
			return nil, supplyChainFailure("CVE_REPORT_COUNTS_INVALID", ErrSupplyChainRejected)
		}
		scannerDocumentDigest := canonicalJSONDigest(report.ScannerDocument)
		if normalizeEvidenceDigest(report.ScannerDigest) == "" || scannerDocumentDigest == "" ||
			normalizeEvidenceDigest(report.ScannerDigest) != scannerDocumentDigest {
			return nil, supplyChainFailure("CVE_REPORT_DOCUMENT_MISMATCH", ErrSupplyChainRejected)
		}
		critical, high, unknown, maximumCVSS, parseErr := summarizeTrivyDocument(report.ScannerDocument)
		if parseErr != nil || critical != report.Critical || high != report.High || unknown != report.Unknown || maximumCVSS != report.MaximumCVSS {
			return nil, supplyChainFailure("CVE_REPORT_INCONSISTENT", ErrSupplyChainRejected)
		}
		if policy.BlockUnknownSeverity && report.Unknown > 0 {
			return nil, supplyChainFailure("UNKNOWN_CVE_SEVERITY_BLOCKED", ErrSupplyChainRejected)
		}
		threshold := 0.0
		if policy.MaximumCVSS != nil {
			threshold = *policy.MaximumCVSS
		}
		if report.MaximumCVSS > threshold {
			return nil, supplyChainFailure("MAXIMUM_CVSS_EXCEEDED", ErrSupplyChainRejected)
		}
		summaries = append(summaries, supplyChainSubjectSummary{
			Subject: scan.Subject, SBOMDigest: "sha256:" + digestBytes(scan.SBOMAttestation),
			CVEReportDigest: "sha256:" + digestBytes(scan.VulnerabilityReport), Critical: report.Critical,
			High: report.High, Unknown: report.Unknown, MaximumCVSS: report.MaximumCVSS,
		})
	}
	if len(expected) != 0 {
		return nil, supplyChainFailure("SECURITY_SCAN_INCOMPLETE", ErrSupplyChainRejected)
	}
	sort.Slice(summaries, func(left, right int) bool { return summaries[left].Subject < summaries[right].Subject })
	return summaries, nil
}

func validatePromotionResult(requiredAssurance, artifactDigest string, artifactSize int64, promotion RepositoryOCIPromotionResult) error {
	if promotion.AssuranceLevel != requiredAssurance || promotion.ArtifactDigest != artifactDigest || promotion.ArtifactSize != artifactSize || promotion.ManifestSize <= 0 {
		return supplyChainFailure("OCI_PROMOTION_RECEIPT_INVALID", ErrSupplyChainRejected)
	}
	match := digestPinnedOCIReferencePattern.FindStringSubmatch(promotion.Reference)
	manifestDigest := normalizeEvidenceDigest(promotion.ManifestDigest)
	if len(match) != 2 || manifestDigest == "" || match[1] != manifestDigest {
		return supplyChainFailure("OCI_REFERENCE_NOT_IMMUTABLE", ErrSupplyChainRejected)
	}
	return nil
}

func validateToolEvidence(lock capability.VerificationToolLock, required []string, evidence []capability.LockedToolEvidence) error {
	locked := make(map[string]capability.VerificationTool, len(lock.Tools))
	for _, tool := range lock.Tools {
		locked[tool.Name] = tool
	}
	allowed := make(map[string]struct{}, len(required))
	for _, name := range required {
		allowed[name] = struct{}{}
	}
	seen := map[string]struct{}{}
	for _, item := range evidence {
		tool, exists := locked[item.Name]
		_, expected := allowed[item.Name]
		if !exists || !expected || item.Version != tool.Version || item.SHA256 != tool.ExecutableSHA256 {
			return supplyChainFailure("VERIFICATION_TOOL_NOT_LOCKED", ErrSupplyChainRejected)
		}
		if _, duplicate := seen[item.Name]; duplicate {
			return supplyChainFailure("VERIFICATION_TOOL_EVIDENCE_DUPLICATE", ErrSupplyChainRejected)
		}
		seen[item.Name] = struct{}{}
	}
	for _, name := range required {
		if _, found := seen[name]; !found {
			return supplyChainFailure("VERIFICATION_TOOL_EVIDENCE_MISSING", ErrSupplyChainRejected)
		}
	}
	return nil
}

func requireLockedTools(lock capability.VerificationToolLock, required []string) error {
	found := map[string]struct{}{}
	for _, tool := range lock.Tools {
		found[tool.Name] = struct{}{}
	}
	for _, name := range required {
		if _, exists := found[name]; !exists {
			return fmt.Errorf("%w: required tool %s is not locked", ErrSupplyChainConfiguration, name)
		}
	}
	return nil
}

type supplyChainProvenanceSummary struct {
	Required       bool   `json:"required"`
	Verified       bool   `json:"verified"`
	SignerIdentity string `json:"signerIdentity,omitempty"`
}

type supplyChainPromotionSummary struct {
	Reference             string `json:"reference"`
	ArtifactDigest        string `json:"artifactDigest"`
	ManifestDigest        string `json:"manifestDigest"`
	SignerIdentity        string `json:"signerIdentity"`
	SignatureBundleDigest string `json:"signatureBundleDigest"`
	AssuranceLevel        string `json:"assuranceLevel"`
	TrustRootDigest       string `json:"trustRootDigest,omitempty"`
	TrustRootVersion      string `json:"trustRootVersion,omitempty"`
}

type supplyChainArtifactStoreSummary struct {
	Required            bool   `json:"required"`
	Archived            bool   `json:"archived"`
	Reference           string `json:"reference,omitempty"`
	ConfigurationDigest string `json:"configurationDigest,omitempty"`
}

func validateSharedArtifactLocation(location capability.ArtifactLocation, digest string, size int64) error {
	if location.Digest != digest || location.Size != size || strings.TrimSpace(location.StorageRef) != location.StorageRef {
		return ErrSupplyChainRejected
	}
	parsed, err := url.Parse(location.StorageRef)
	if err != nil || parsed.Scheme != "s3" || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return ErrSupplyChainRejected
	}
	segments := strings.Split(strings.TrimPrefix(parsed.Path, "/"), "/")
	if len(segments) < 4 || segments[len(segments)-3] != "sha256" || segments[len(segments)-2] != digest[:2] || segments[len(segments)-1] != digest {
		return ErrSupplyChainRejected
	}
	return nil
}

func validSupplyChainTrustRootVersion(value string) bool {
	if strings.TrimSpace(value) != value || value == "" || len(value) > 128 {
		return false
	}
	for _, character := range value {
		if character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' || character >= '0' && character <= '9' ||
			strings.ContainsRune("._:/-", character) {
			continue
		}
		return false
	}
	return true
}

func prefixedOptionalDigest(value string) string {
	normalized := normalizeEvidenceDigest(value)
	if normalized == "" {
		return ""
	}
	return "sha256:" + normalized
}

func mergeToolEvidence(groups ...[]capability.LockedToolEvidence) []capability.LockedToolEvidence {
	byName := map[string]capability.LockedToolEvidence{}
	for _, group := range groups {
		for _, item := range group {
			byName[item.Name] = item
		}
	}
	names := make([]string, 0, len(byName))
	for name := range byName {
		names = append(names, name)
	}
	sort.Strings(names)
	result := make([]capability.LockedToolEvidence, 0, len(names))
	for _, name := range names {
		result = append(result, byName[name])
	}
	return result
}

func decodeStrictJSONObject(raw json.RawMessage, target any) bool {
	if len(raw) == 0 || raw[0] != '{' {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target) == nil && requireJSONEOF(decoder) == nil
}

func requireJSONEOF(decoder *json.Decoder) error {
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return ErrSupplyChainRejected
	}
	return nil
}

func validJSONObject(raw json.RawMessage) bool {
	var object map[string]any
	if len(raw) == 0 || raw[0] != '{' || json.Unmarshal(raw, &object) != nil || len(object) == 0 {
		return false
	}
	return true
}

func normalizeEvidenceDigest(raw string) string {
	digest, err := capability.NormalizeSHA256(raw)
	if err != nil {
		return ""
	}
	return digest
}

func supplyChainArtifactName(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Path == "" {
		return ""
	}
	name := path.Base(parsed.Path)
	if name == "." || name == "/" || strings.ContainsAny(name, `/\\`) {
		return ""
	}
	return name
}

func digestBytes(contents []byte) string {
	digest := sha256.Sum256(contents)
	return hex.EncodeToString(digest[:])
}

func canonicalJSONDigest(raw json.RawMessage) string {
	var value any
	if len(raw) == 0 || json.Unmarshal(raw, &value) != nil {
		return ""
	}
	canonical, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	return digestBytes(canonical)
}

func containsExact(values []string, expected string) bool {
	for _, value := range values {
		if value == expected {
			return true
		}
	}
	return false
}

func supplyChainFailure(code string, cause error) error {
	return &SupplyChainVerificationError{Code: code, Cause: cause}
}
