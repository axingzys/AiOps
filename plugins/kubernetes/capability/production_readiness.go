// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package capability

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	ProductionOCIReadinessEvidenceSchema      = "opshub-production-oci-readiness/v1"
	ProductionSigningReadinessEvidenceSchema  = "opshub-production-signing-readiness/v1"
	ProductionArtifactReadinessEvidenceSchema = "opshub-production-artifact-readiness/v1"

	DefaultProductionEvidenceMaximumAge = 24 * time.Hour
	DefaultArtifactRestoreMaximumAge    = 90 * 24 * time.Hour
)

var (
	ErrProductionSupplyChainNotReady = errors.New("production supply chain is not ready")
	// ErrProductionRuntimeAttestationUnavailable is intentionally returned while
	// OpsHub has no independently rooted live-target attestor, cross-restart
	// monotonic receipt source, and SELECT-only evidence-ledger identity. No
	// caller-provided digest may stand in for those production controls.
	ErrProductionRuntimeAttestationUnavailable = errors.New("production runtime attestation is unavailable")
	productionSignerIdentityPattern            = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9@._:/+=-]{0,254}$`)
)

type ProductionOCIConfiguration struct {
	RepositoryPrefix string `json:"repositoryPrefix"`
	AuthSecretRef    string `json:"authSecretRef"`
	CASecretRef      string `json:"caSecretRef,omitempty"`
}

type ProductionSigningTrustConfiguration struct {
	TrustRootDigest         string   `json:"trustRootDigest"`
	TrustRootVersion        string   `json:"trustRootVersion"`
	AllowedSignerIdentities []string `json:"allowedSignerIdentities"`
	ToolLockFingerprint     string   `json:"toolLockFingerprint"`
	VerificationMode        string   `json:"verificationMode"`
}

// ProductionSupplyChainReadinessConfig contains references and immutable
// identities only. It must never contain a registry password, private key or
// object-store credential.
type ProductionSupplyChainReadinessConfig struct {
	Environment   string                              `json:"environment"`
	TenantUID     string                              `json:"tenantUid"`
	InternalOCI   ProductionOCIConfiguration          `json:"internalOci"`
	SigningTrust  ProductionSigningTrustConfiguration `json:"signingTrust"`
	ArtifactStore S3ArtifactStoreConfig               `json:"artifactStore"`
}

type ProductionOCIReadinessEvidence struct {
	SchemaVersion         string    `json:"schemaVersion"`
	ConfigurationDigest   string    `json:"configurationDigest"`
	Authenticated         bool      `json:"authenticated"`
	TLSVerified           bool      `json:"tlsVerified"`
	DigestPushVerified    bool      `json:"digestPushVerified"`
	DigestPullVerified    bool      `json:"digestPullVerified"`
	AnonymousPullRejected bool      `json:"anonymousPullRejected"`
	ObservedAt            time.Time `json:"observedAt"`
	EvidenceDigest        string    `json:"evidenceDigest"`
}

type ProductionSigningReadinessEvidence struct {
	SchemaVersion       string    `json:"schemaVersion"`
	ConfigurationDigest string    `json:"configurationDigest"`
	TrustRootDigest     string    `json:"trustRootDigest"`
	TrustRootVersion    string    `json:"trustRootVersion"`
	SignerIdentity      string    `json:"signerIdentity"`
	ToolLockFingerprint string    `json:"toolLockFingerprint"`
	BundleVerified      bool      `json:"bundleVerified"`
	DigestSubjectBound  bool      `json:"digestSubjectBound"`
	ObservedAt          time.Time `json:"observedAt"`
	EvidenceDigest      string    `json:"evidenceDigest"`
}

type ProductionArtifactReadinessEvidence struct {
	SchemaVersion         string                      `json:"schemaVersion"`
	ConfigurationDigest   string                      `json:"configurationDigest"`
	VersioningEnabled     bool                        `json:"versioningEnabled"`
	ImmutabilityEnabled   bool                        `json:"immutabilityEnabled"`
	EncryptionVerified    bool                        `json:"encryptionVerified"`
	PrivateAccessVerified bool                        `json:"privateAccessVerified"`
	DigestRoundTrip       bool                        `json:"digestRoundTrip"`
	ObservedRetentionDays int                         `json:"observedRetentionDays"`
	RestoreDrill          ArtifactRestoreDrillReceipt `json:"restoreDrill"`
	ObservedAt            time.Time                   `json:"observedAt"`
	EvidenceDigest        string                      `json:"evidenceDigest"`
}

type ProductionSupplyChainReadinessEvidence struct {
	OCI      ProductionOCIReadinessEvidence      `json:"oci"`
	Signing  ProductionSigningReadinessEvidence  `json:"signing"`
	Artifact ProductionArtifactReadinessEvidence `json:"artifact"`
}

type ProductionReadinessFailure struct {
	Code string `json:"code"`
}

type ProductionSupplyChainReadinessReport struct {
	Ready               bool                         `json:"ready"`
	ConfigurationDigest string                       `json:"configurationDigest,omitempty"`
	CheckedAt           time.Time                    `json:"checkedAt"`
	Failures            []ProductionReadinessFailure `json:"failures"`
}

type ProductionSupplyChainReadinessError struct {
	Codes []string
}

func (failure *ProductionSupplyChainReadinessError) Error() string {
	if failure == nil || len(failure.Codes) == 0 {
		return ErrProductionSupplyChainNotReady.Error()
	}
	return ErrProductionSupplyChainNotReady.Error() + ": " + strings.Join(failure.Codes, ",")
}

func (failure *ProductionSupplyChainReadinessError) Unwrap() error {
	return ErrProductionSupplyChainNotReady
}

// EvaluateProductionSupplyChainReadiness is the single pure, fail-closed
// production validator shared by repository composition and operation workers.
func EvaluateProductionSupplyChainReadiness(
	config ProductionSupplyChainReadinessConfig,
	evidence ProductionSupplyChainReadinessEvidence,
	now time.Time,
) ProductionSupplyChainReadinessReport {
	failures := map[string]struct{}{}
	add := func(code string) { failures[code] = struct{}{} }
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}

	ociDigest, ociErr := productionOCIConfigurationDigest(config.Environment, config.TenantUID, config.InternalOCI)
	if ociErr != nil {
		add("OCI_CONFIGURATION_INVALID")
	}
	signingDigest, signingErr := productionSigningConfigurationDigest(config.Environment, config.SigningTrust)
	if signingErr != nil {
		add("SIGNING_TRUST_CONFIGURATION_INVALID")
	}
	artifactDigest, artifactErr := config.ArtifactStore.ConfigurationFingerprint()
	if strings.ToLower(strings.TrimSpace(config.Environment)) != "production" || config.ArtifactStore.Environment != "production" {
		add("PRODUCTION_ENVIRONMENT_REQUIRED")
	}
	if artifactErr != nil || config.ArtifactStore.ValidateProduction() != nil {
		add("ARTIFACT_STORE_CONFIGURATION_INVALID")
	}

	if ociErr == nil {
		if evidence.OCI.SchemaVersion != ProductionOCIReadinessEvidenceSchema || evidence.OCI.ConfigurationDigest != ociDigest ||
			productionEvidenceDigest(evidence.OCI) != evidence.OCI.EvidenceDigest {
			add("OCI_EVIDENCE_INVALID")
		}
		if !freshProductionEvidence(evidence.OCI.ObservedAt, now, DefaultProductionEvidenceMaximumAge) {
			add("OCI_EVIDENCE_STALE")
		}
		if !evidence.OCI.Authenticated || !evidence.OCI.AnonymousPullRejected {
			add("OCI_AUTHENTICATION_UNVERIFIED")
		}
		if !evidence.OCI.TLSVerified {
			add("OCI_TLS_UNVERIFIED")
		}
		if !evidence.OCI.DigestPushVerified || !evidence.OCI.DigestPullVerified {
			add("OCI_DIGEST_ROUNDTRIP_UNVERIFIED")
		}
	}

	if signingErr == nil {
		trustRootDigest, _ := NormalizeSHA256(config.SigningTrust.TrustRootDigest)
		if evidence.Signing.SchemaVersion != ProductionSigningReadinessEvidenceSchema ||
			evidence.Signing.ConfigurationDigest != signingDigest || productionEvidenceDigest(evidence.Signing) != evidence.Signing.EvidenceDigest {
			add("SIGNING_EVIDENCE_INVALID")
		}
		if !freshProductionEvidence(evidence.Signing.ObservedAt, now, DefaultProductionEvidenceMaximumAge) {
			add("SIGNING_EVIDENCE_STALE")
		}
		if normalizeProductionDigest(evidence.Signing.TrustRootDigest) != trustRootDigest ||
			evidence.Signing.TrustRootVersion != config.SigningTrust.TrustRootVersion {
			add("ENTERPRISE_TRUST_ROOT_UNVERIFIED")
		}
		if evidence.Signing.ToolLockFingerprint != config.SigningTrust.ToolLockFingerprint ||
			!containsProductionIdentity(config.SigningTrust.AllowedSignerIdentities, evidence.Signing.SignerIdentity) ||
			!evidence.Signing.BundleVerified || !evidence.Signing.DigestSubjectBound {
			add("ENTERPRISE_SIGNER_UNVERIFIED")
		}
	}

	if artifactErr == nil {
		if evidence.Artifact.SchemaVersion != ProductionArtifactReadinessEvidenceSchema ||
			evidence.Artifact.ConfigurationDigest != artifactDigest || productionEvidenceDigest(evidence.Artifact) != evidence.Artifact.EvidenceDigest {
			add("ARTIFACT_EVIDENCE_INVALID")
		}
		if !freshProductionEvidence(evidence.Artifact.ObservedAt, now, DefaultProductionEvidenceMaximumAge) {
			add("ARTIFACT_EVIDENCE_STALE")
		}
		if !evidence.Artifact.VersioningEnabled {
			add("ARTIFACT_VERSIONING_UNVERIFIED")
		}
		if !evidence.Artifact.ImmutabilityEnabled {
			add("ARTIFACT_IMMUTABILITY_UNVERIFIED")
		}
		if !evidence.Artifact.EncryptionVerified {
			add("ARTIFACT_ENCRYPTION_UNVERIFIED")
		}
		if !evidence.Artifact.PrivateAccessVerified {
			add("ARTIFACT_PRIVATE_ACCESS_UNVERIFIED")
		}
		if !evidence.Artifact.DigestRoundTrip {
			add("ARTIFACT_DIGEST_ROUNDTRIP_UNVERIFIED")
		}
		if evidence.Artifact.ObservedRetentionDays < config.ArtifactStore.RevisionRetentionDays ||
			evidence.Artifact.ObservedRetentionDays < config.ArtifactStore.RetentionDays {
			add("ARTIFACT_RETENTION_UNVERIFIED")
		}
		if ValidateArtifactRestoreDrillReceipt(
			evidence.Artifact.RestoreDrill, artifactDigest, now, DefaultArtifactRestoreMaximumAge,
		) != nil {
			add("ARTIFACT_RESTORE_DRILL_INVALID")
		}
	}

	configurationDigest := ""
	if ociErr == nil && signingErr == nil && artifactErr == nil {
		configurationDigest = productionCanonicalJSONDigest(struct {
			OCI      string `json:"oci"`
			Signing  string `json:"signing"`
			Artifact string `json:"artifact"`
		}{OCI: ociDigest, Signing: signingDigest, Artifact: artifactDigest})
	}
	codes := make([]string, 0, len(failures))
	for code := range failures {
		codes = append(codes, code)
	}
	sort.Strings(codes)
	report := ProductionSupplyChainReadinessReport{
		Ready: len(codes) == 0, ConfigurationDigest: configurationDigest, CheckedAt: now,
		Failures: make([]ProductionReadinessFailure, 0, len(codes)),
	}
	for _, code := range codes {
		report.Failures = append(report.Failures, ProductionReadinessFailure{Code: code})
	}
	return report
}

func RequireProductionSupplyChainReadiness(
	config ProductionSupplyChainReadinessConfig,
	evidence ProductionSupplyChainReadinessEvidence,
	now time.Time,
) error {
	report := EvaluateProductionSupplyChainReadiness(config, evidence, now)
	if report.Ready {
		return nil
	}
	codes := make([]string, 0, len(report.Failures))
	for _, failure := range report.Failures {
		codes = append(codes, failure.Code)
	}
	return &ProductionSupplyChainReadinessError{Codes: codes}
}

// ProductionOCIConfigurationDigest and ProductionSigningConfigurationDigest
// are shared by evidence collectors. They validate the complete configuration
// before returning the digest to bind into a receipt.
func ProductionOCIConfigurationDigest(environment, tenantUID string, config ProductionOCIConfiguration) (string, error) {
	return productionOCIConfigurationDigest(environment, tenantUID, config)
}

func ProductionSigningConfigurationDigest(environment string, config ProductionSigningTrustConfiguration) (string, error) {
	return productionSigningConfigurationDigest(environment, config)
}

// ProductionReadinessEvidenceDigest canonicalizes a supported readiness
// receipt with EvidenceDigest cleared. It does not approve or sign evidence.
func ProductionReadinessEvidenceDigest(value any) string {
	return productionEvidenceDigest(value)
}

// ProductionCanonicalJSONDigest is exposed for the restore-drill receipt
// collector, whose canonical digest is separately validated by the gate.
func ProductionCanonicalJSONDigest(value any) string {
	return productionCanonicalJSONDigest(value)
}

func productionOCIConfigurationDigest(environment, tenantUID string, config ProductionOCIConfiguration) (string, error) {
	if strings.ToLower(strings.TrimSpace(environment)) != "production" || strings.TrimSpace(tenantUID) != tenantUID || tenantUID == "" {
		return "", ErrProductionSupplyChainNotReady
	}
	parsed, err := url.Parse(config.RepositoryPrefix)
	if err != nil || parsed.Scheme != "oci" || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" ||
		parsed.Path == "" || parsed.Path == "/" || strings.Contains(parsed.Path, "@") || strings.Contains(parsed.Path, ":") || strings.HasSuffix(parsed.Path, "/") {
		return "", ErrProductionSupplyChainNotReady
	}
	if parsed.Host != strings.ToLower(parsed.Host) || strings.Contains(parsed.Host, "..") || strings.Contains(parsed.Path, "//") || strings.Contains(parsed.Path, "../") {
		return "", ErrProductionSupplyChainNotReady
	}
	if err := validateProductionReadinessSecretRef(config.AuthSecretRef, tenantUID); err != nil {
		return "", err
	}
	if config.CASecretRef != "" {
		if err := validateProductionReadinessSecretRef(config.CASecretRef, tenantUID); err != nil {
			return "", err
		}
	}
	return productionCanonicalJSONDigest(config), nil
}

func productionSigningConfigurationDigest(environment string, config ProductionSigningTrustConfiguration) (string, error) {
	if strings.ToLower(strings.TrimSpace(environment)) != "production" || normalizeProductionDigest(config.TrustRootDigest) == "" ||
		!validProductionTrustRootVersion(config.TrustRootVersion) || normalizeProductionDigest(config.ToolLockFingerprint) == "" ||
		(config.VerificationMode != "key-pinned" && config.VerificationMode != "keyless-identity") || len(config.AllowedSignerIdentities) == 0 {
		return "", ErrProductionSupplyChainNotReady
	}
	identities := append([]string(nil), config.AllowedSignerIdentities...)
	sort.Strings(identities)
	for index, identity := range identities {
		if !productionSignerIdentityPattern.MatchString(identity) ||
			(index > 0 && identities[index-1] == identity) || containsProductionSecretMaterial(identity) {
			return "", ErrProductionSupplyChainNotReady
		}
	}
	normalized := config
	normalized.TrustRootDigest = normalizeProductionDigest(config.TrustRootDigest)
	normalized.ToolLockFingerprint = normalizeProductionDigest(config.ToolLockFingerprint)
	normalized.AllowedSignerIdentities = identities
	return productionCanonicalJSONDigest(normalized), nil
}

func validateProductionReadinessSecretRef(raw, tenantUID string) error {
	ref, err := ParseSecretRef(raw)
	if err != nil || ref.Provider != SecretProviderOpsHub || ref.TenantUID != tenantUID || ref.String() != raw {
		return ErrProductionSupplyChainNotReady
	}
	return nil
}

func freshProductionEvidence(observedAt, now time.Time, maximumAge time.Duration) bool {
	if observedAt.IsZero() || maximumAge <= 0 {
		return false
	}
	observedAt = observedAt.UTC()
	return !observedAt.After(now.Add(time.Minute)) && now.Sub(observedAt) <= maximumAge
}

func productionEvidenceDigest(value any) string {
	switch evidence := value.(type) {
	case ProductionOCIReadinessEvidence:
		evidence.EvidenceDigest = ""
		return productionCanonicalJSONDigest(evidence)
	case ProductionSigningReadinessEvidence:
		evidence.EvidenceDigest = ""
		return productionCanonicalJSONDigest(evidence)
	case ProductionArtifactReadinessEvidence:
		evidence.EvidenceDigest = ""
		return productionCanonicalJSONDigest(evidence)
	default:
		return ""
	}
}

func productionCanonicalJSONDigest(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:])
}

func normalizeProductionDigest(raw string) string {
	digest, err := NormalizeSHA256(raw)
	if err != nil {
		return ""
	}
	return digest
}

func validProductionTrustRootVersion(value string) bool {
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

func containsProductionIdentity(values []string, expected string) bool {
	for _, value := range values {
		if value == expected {
			return true
		}
	}
	return false
}

func containsProductionSecretMaterial(value string) bool {
	lower := strings.ToLower(value)
	for _, marker := range []string{"password", "passwd", "authorization", "bearer ", "privatekey", "private_key", "clientsecret", "client_secret", "token=", "secret="} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}
