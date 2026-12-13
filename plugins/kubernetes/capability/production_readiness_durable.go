// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package capability

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
)

const (
	ProductionReadinessBundleSchema = "opshub-production-readiness-bundle/v1"

	productionReadinessSignatureDomain = "opshub:kubernetes:production-readiness:v1"
	productionDatabaseIdentityDomain   = "opshub:mysql-database-identity:v1"
	productionReadinessMaximumBytes    = 256 * 1024
	productionReadinessMaximumLifetime = 24 * time.Hour
)

var (
	productionReadinessKeyIDPattern       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)
	productionReadinessEvidenceUIDPattern = regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{26}$`)
	productionReadinessBindingPattern     = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	productionReadinessDeploymentPattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)
	productionMySQLServerUUIDPattern      = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	productionMySQLDatabasePattern        = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_$.-]{0,63}$`)
)

// ProductionReadinessVerificationConfig contains verification-only material.
// The signing key must remain in an independently controlled evidence
// collector. DeploymentStartedAt and MinimumEvidenceSequence make a receipt
// from an older deployment or evidence generation fail closed.
type ProductionReadinessVerificationConfig struct {
	KeyID                         string
	PublicKey                     ed25519.PublicKey
	Environment                   string
	DeploymentUID                 string
	DatabaseIdentityDigest        string
	ExecutionTargetIdentityDigest string
	DeploymentStartedAt           time.Time
	MinimumEvidenceSequence       uint64
}

// ProductionReadinessSignedBundle is the canonical payload signed by the
// external evidence collector. It intentionally contains no signature: the
// signature, key ID and digest live in the append-only durable ledger row.
type ProductionReadinessSignedBundle struct {
	SchemaVersion                 string                                 `json:"schemaVersion"`
	EvidenceUID                   string                                 `json:"evidenceUid"`
	Sequence                      uint64                                 `json:"sequence"`
	KeyID                         string                                 `json:"keyId"`
	Environment                   string                                 `json:"environment"`
	DeploymentUID                 string                                 `json:"deploymentUid"`
	DatabaseIdentityDigest        string                                 `json:"databaseIdentityDigest"`
	ExecutionTargetIdentityDigest string                                 `json:"executionTargetIdentityDigest"`
	ConfigurationDigest           string                                 `json:"configurationDigest"`
	Configuration                 ProductionSupplyChainReadinessConfig   `json:"configuration"`
	Evidence                      ProductionSupplyChainReadinessEvidence `json:"evidence"`
	GeneratedAt                   time.Time                              `json:"generatedAt"`
	SignedAt                      time.Time                              `json:"signedAt"`
	ExpiresAt                     time.Time                              `json:"expiresAt"`
}

// ProductionReadinessBundleDigest is shared with the independently controlled
// collector. A digest alone is never trusted by the production gate.
func ProductionReadinessBundleDigest(bundle ProductionReadinessSignedBundle) string {
	encoded, err := json.Marshal(bundle)
	if err != nil {
		return ""
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:])
}

// ProductionReadinessSignatureMessage returns the domain-separated message
// that the external evidence process signs. It contains no secret material.
func ProductionReadinessSignatureMessage(keyID, digest string) []byte {
	return []byte(productionReadinessSignatureDomain + "\x00" + keyID + "\x00" + digest)
}

// ProductionDatabaseIdentityDigest binds readiness evidence to one concrete
// MySQL server UUID and selected database name. The gate recomputes this value
// from its pinned SQL connection; a configured digest is never trusted alone.
func ProductionDatabaseIdentityDigest(serverUUID, databaseName string) (string, error) {
	serverUUID = strings.ToLower(strings.TrimSpace(serverUUID))
	if strings.TrimSpace(databaseName) != databaseName ||
		!productionMySQLServerUUIDPattern.MatchString(serverUUID) ||
		!productionMySQLDatabasePattern.MatchString(databaseName) {
		return "", ErrProductionSupplyChainNotReady
	}
	digest := sha256.Sum256([]byte(productionDatabaseIdentityDomain + "\x00" + serverUUID + "\x00" + databaseName))
	return "sha256:" + hex.EncodeToString(digest[:]), nil
}

// ProductionReadinessGate is concrete, has no exported fields, and can only be
// constructed with a GORM-backed, signature-verifying durable source. A
// production Worker cannot supply an arbitrary interface or callback.
type ProductionReadinessGate struct {
	source productionReadinessDurableSource
	now    func() time.Time

	mu                 sync.Mutex
	lastSequence       uint64
	lastEvidenceDigest string
}

type productionReadinessDurableSource interface {
	collectProductionReadiness(context.Context, time.Time) (productionReadinessSnapshot, error)
}

type productionReadinessSnapshot struct {
	configuration ProductionSupplyChainReadinessConfig
	evidence      ProductionSupplyChainReadinessEvidence
	sequence      uint64
	digest        string
	validUntil    time.Time
}

type gormProductionReadinessDurableSource struct {
	db           *gorm.DB
	verification ProductionReadinessVerificationConfig
}

type productionReadinessLedgerRow struct {
	ID                            uint64 `gorm:"column:id"`
	EvidenceUID                   string `gorm:"column:evidence_uid"`
	SchemaVersion                 string `gorm:"column:schema_version"`
	KeyID                         string `gorm:"column:key_id"`
	Environment                   string `gorm:"column:environment"`
	DeploymentUID                 string `gorm:"column:deployment_uid"`
	DatabaseIdentityDigest        string `gorm:"column:database_identity_digest"`
	ExecutionTargetIdentityDigest string `gorm:"column:execution_target_identity_digest"`
	EvidenceSequence              uint64 `gorm:"column:evidence_sequence"`
	EvidenceJSON                  string `gorm:"column:evidence_json"`
	EvidenceDigest                string `gorm:"column:evidence_digest"`
	Signature                     []byte `gorm:"column:signature"`
}

type productionDatabaseIdentityRow struct {
	ServerUUID   string `gorm:"column:server_uuid"`
	DatabaseName string `gorm:"column:database_name"`
}

// NewProductionReadinessGate creates a read-only gate over append-only signed
// evidence. It exposes no writer and performs one complete verification before
// returning, so an empty ledger or unavailable database cannot enable writes.
func NewProductionReadinessGate(
	ctx context.Context,
	db *gorm.DB,
	verification ProductionReadinessVerificationConfig,
) (*ProductionReadinessGate, error) {
	// Deliberately fail closed. The repository can verify signed supply-chain
	// receipts, but it cannot currently prove that ExecutionTargetIdentityDigest
	// came from the live Worker registry/transport (cluster UID, API origin, CA
	// and credential), cannot revalidate that identity at every mutation, and
	// has no DB-external monotonic/KMS receipt protecting sequence state across a
	// database rollback. The application DB also owns migrations, so this process
	// cannot prove that its evidence-ledger connection is SELECT-only.
	return nil, errors.Join(ErrProductionSupplyChainNotReady, ErrProductionRuntimeAttestationUnavailable)
}

func validateProductionReadinessVerificationConfig(
	verification ProductionReadinessVerificationConfig,
) (ProductionReadinessVerificationConfig, error) {
	verification.KeyID = strings.TrimSpace(verification.KeyID)
	verification.Environment = strings.TrimSpace(verification.Environment)
	verification.DeploymentUID = strings.TrimSpace(verification.DeploymentUID)
	verification.DatabaseIdentityDigest = strings.TrimSpace(verification.DatabaseIdentityDigest)
	verification.ExecutionTargetIdentityDigest = strings.TrimSpace(verification.ExecutionTargetIdentityDigest)
	if !productionReadinessKeyIDPattern.MatchString(verification.KeyID) ||
		len(verification.PublicKey) != ed25519.PublicKeySize ||
		verification.Environment != "production" ||
		!productionReadinessDeploymentPattern.MatchString(verification.DeploymentUID) ||
		!productionReadinessBindingPattern.MatchString(verification.DatabaseIdentityDigest) ||
		!productionReadinessBindingPattern.MatchString(verification.ExecutionTargetIdentityDigest) ||
		verification.DeploymentStartedAt.IsZero() || verification.MinimumEvidenceSequence == 0 {
		return ProductionReadinessVerificationConfig{}, ErrProductionSupplyChainNotReady
	}
	verification.PublicKey = append(ed25519.PublicKey(nil), verification.PublicKey...)
	verification.DeploymentStartedAt = verification.DeploymentStartedAt.UTC()
	return verification, nil
}

// Verify reloads and validates the newest durable receipt and returns only the
// already-verified configuration/report. It rejects a sequence rollback or a
// different payload reusing the same sequence for the lifetime of the process.
func (gate *ProductionReadinessGate) Verify(
	ctx context.Context,
) (ProductionSupplyChainReadinessConfig, ProductionSupplyChainReadinessReport, time.Time, error) {
	if gate == nil || gate.source == nil || gate.now == nil || ctx == nil {
		return ProductionSupplyChainReadinessConfig{}, ProductionSupplyChainReadinessReport{}, time.Time{}, ErrProductionSupplyChainNotReady
	}
	verificationNow := gate.now().UTC()
	if verificationNow.IsZero() {
		return ProductionSupplyChainReadinessConfig{}, ProductionSupplyChainReadinessReport{}, time.Time{}, ErrProductionSupplyChainNotReady
	}
	snapshot, err := gate.source.collectProductionReadiness(ctx, verificationNow)
	if err != nil {
		return ProductionSupplyChainReadinessConfig{}, ProductionSupplyChainReadinessReport{}, time.Time{}, productionReadinessUnavailable(err)
	}
	evaluationNow := gate.now().UTC()
	if evaluationNow.IsZero() || evaluationNow.Before(verificationNow) {
		return ProductionSupplyChainReadinessConfig{}, ProductionSupplyChainReadinessReport{}, time.Time{}, ErrProductionSupplyChainNotReady
	}
	report := EvaluateProductionSupplyChainReadiness(snapshot.configuration, snapshot.evidence, evaluationNow)
	if !report.Ready {
		codes := make([]string, 0, len(report.Failures))
		for _, failure := range report.Failures {
			codes = append(codes, failure.Code)
		}
		return ProductionSupplyChainReadinessConfig{}, report, time.Time{}, &ProductionSupplyChainReadinessError{Codes: codes}
	}

	gate.mu.Lock()
	defer gate.mu.Unlock()
	if snapshot.sequence < gate.lastSequence ||
		(snapshot.sequence == gate.lastSequence && gate.lastEvidenceDigest != "" && snapshot.digest != gate.lastEvidenceDigest) {
		return ProductionSupplyChainReadinessConfig{}, ProductionSupplyChainReadinessReport{}, time.Time{}, productionReadinessUnavailable(errors.New("evidence sequence replay detected"))
	}
	gate.lastSequence = snapshot.sequence
	gate.lastEvidenceDigest = snapshot.digest
	return snapshot.configuration, report, snapshot.validUntil, nil
}

// Revalidate always reloads the durable row and reruns signature, binding,
// freshness and supply-chain validation. There is no cached green fast path.
func (gate *ProductionReadinessGate) Revalidate(ctx context.Context) error {
	_, _, _, err := gate.Verify(ctx)
	return err
}

func (source *gormProductionReadinessDurableSource) collectProductionReadiness(
	ctx context.Context,
	now time.Time,
) (productionReadinessSnapshot, error) {
	if source == nil || source.db == nil || ctx == nil || now.IsZero() {
		return productionReadinessSnapshot{}, ErrProductionSupplyChainNotReady
	}
	verification := source.verification
	var snapshot productionReadinessSnapshot
	err := source.db.WithContext(ctx).Connection(func(connection *gorm.DB) error {
		var identity productionDatabaseIdentityRow
		identityResult := connection.Raw(`SELECT LOWER(@@server_uuid) AS server_uuid, DATABASE() AS database_name`).Scan(&identity)
		if identityResult.Error != nil {
			return identityResult.Error
		}
		if identityResult.RowsAffected != 1 {
			return errors.New("current production database identity is unavailable")
		}
		actualIdentityDigest, digestErr := ProductionDatabaseIdentityDigest(identity.ServerUUID, identity.DatabaseName)
		if digestErr != nil || subtle.ConstantTimeCompare(
			[]byte(actualIdentityDigest), []byte(verification.DatabaseIdentityDigest),
		) != 1 {
			return errors.New("current production database identity does not match signed evidence scope")
		}

		var row productionReadinessLedgerRow
		result := connection.Raw(`SELECT
id, evidence_uid, schema_version, key_id, environment, deployment_uid,
database_identity_digest, execution_target_identity_digest,
evidence_sequence, evidence_json, evidence_digest, signature
FROM k8s_addon_production_readiness_evidence
WHERE environment = ?
  AND deployment_uid = ?
  AND database_identity_digest = ?
  AND execution_target_identity_digest = ?
ORDER BY evidence_sequence DESC, id DESC
LIMIT 1`, verification.Environment, verification.DeploymentUID, verification.DatabaseIdentityDigest,
			verification.ExecutionTargetIdentityDigest).Scan(&row)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("signed production readiness evidence is unavailable")
		}
		verified, verifyErr := verifyProductionReadinessLedgerRow(row, verification, now.UTC())
		if verifyErr != nil {
			return verifyErr
		}
		snapshot = verified
		return nil
	})
	if err != nil {
		return productionReadinessSnapshot{}, err
	}
	return snapshot, nil
}

func verifyProductionReadinessLedgerRow(
	row productionReadinessLedgerRow,
	verification ProductionReadinessVerificationConfig,
	now time.Time,
) (productionReadinessSnapshot, error) {
	if row.ID == 0 || !productionReadinessEvidenceUIDPattern.MatchString(row.EvidenceUID) ||
		row.SchemaVersion != ProductionReadinessBundleSchema || row.KeyID != verification.KeyID ||
		row.Environment != verification.Environment || row.DeploymentUID != verification.DeploymentUID ||
		row.DatabaseIdentityDigest != verification.DatabaseIdentityDigest ||
		row.ExecutionTargetIdentityDigest != verification.ExecutionTargetIdentityDigest ||
		row.EvidenceSequence < verification.MinimumEvidenceSequence ||
		len(row.EvidenceJSON) == 0 || len(row.EvidenceJSON) > productionReadinessMaximumBytes ||
		len(row.EvidenceDigest) != sha256.Size*2 || len(row.Signature) != ed25519.SignatureSize {
		return productionReadinessSnapshot{}, errors.New("signed production readiness ledger row is malformed")
	}

	decoder := json.NewDecoder(bytes.NewBufferString(row.EvidenceJSON))
	decoder.DisallowUnknownFields()
	var bundle ProductionReadinessSignedBundle
	if err := decoder.Decode(&bundle); err != nil {
		return productionReadinessSnapshot{}, fmt.Errorf("decode signed production readiness bundle: %w", err)
	}
	if err := ensureProductionReadinessJSONEOF(decoder); err != nil {
		return productionReadinessSnapshot{}, err
	}
	if bundle.SchemaVersion != row.SchemaVersion || bundle.EvidenceUID != row.EvidenceUID ||
		bundle.Sequence != row.EvidenceSequence || bundle.KeyID != row.KeyID ||
		bundle.Environment != row.Environment || bundle.DeploymentUID != row.DeploymentUID ||
		bundle.DatabaseIdentityDigest != row.DatabaseIdentityDigest ||
		bundle.ExecutionTargetIdentityDigest != row.ExecutionTargetIdentityDigest {
		return productionReadinessSnapshot{}, errors.New("signed production readiness bundle binding mismatch")
	}
	digest := ProductionReadinessBundleDigest(bundle)
	if digest == "" || subtle.ConstantTimeCompare([]byte(digest), []byte(row.EvidenceDigest)) != 1 ||
		!ed25519.Verify(verification.PublicKey, ProductionReadinessSignatureMessage(row.KeyID, digest), row.Signature) {
		return productionReadinessSnapshot{}, errors.New("signed production readiness bundle verification failed")
	}

	if bundle.GeneratedAt.IsZero() || bundle.SignedAt.IsZero() || bundle.ExpiresAt.IsZero() ||
		bundle.GeneratedAt.After(bundle.SignedAt) || bundle.SignedAt.After(now.Add(time.Minute)) ||
		bundle.GeneratedAt.Before(verification.DeploymentStartedAt) ||
		!bundle.ExpiresAt.After(bundle.SignedAt) || bundle.ExpiresAt.Sub(bundle.SignedAt) > productionReadinessMaximumLifetime ||
		now.After(bundle.ExpiresAt) || now.Sub(bundle.GeneratedAt) > productionReadinessMaximumLifetime ||
		bundle.Evidence.OCI.ObservedAt.After(bundle.GeneratedAt) ||
		bundle.Evidence.Signing.ObservedAt.After(bundle.GeneratedAt) ||
		bundle.Evidence.Artifact.ObservedAt.After(bundle.GeneratedAt) ||
		bundle.Evidence.Artifact.RestoreDrill.CompletedAt.After(bundle.GeneratedAt) {
		return productionReadinessSnapshot{}, errors.New("signed production readiness bundle time bounds are invalid")
	}
	report := EvaluateProductionSupplyChainReadiness(bundle.Configuration, bundle.Evidence, now)
	if !report.Ready || report.ConfigurationDigest == "" || bundle.ConfigurationDigest != report.ConfigurationDigest {
		return productionReadinessSnapshot{}, errors.New("signed production readiness bundle is not ready or configuration-bound")
	}
	validUntil := minimumProductionReadinessValidity(bundle)
	if !validUntil.After(now) {
		return productionReadinessSnapshot{}, errors.New("signed production readiness bundle has no remaining validity")
	}
	return productionReadinessSnapshot{
		configuration: bundle.Configuration,
		evidence:      bundle.Evidence,
		sequence:      bundle.Sequence,
		digest:        digest,
		validUntil:    validUntil,
	}, nil
}

func minimumProductionReadinessValidity(bundle ProductionReadinessSignedBundle) time.Time {
	candidates := []time.Time{
		bundle.ExpiresAt.UTC(),
		bundle.Evidence.OCI.ObservedAt.UTC().Add(DefaultProductionEvidenceMaximumAge),
		bundle.Evidence.Signing.ObservedAt.UTC().Add(DefaultProductionEvidenceMaximumAge),
		bundle.Evidence.Artifact.ObservedAt.UTC().Add(DefaultProductionEvidenceMaximumAge),
		bundle.Evidence.Artifact.RestoreDrill.CompletedAt.UTC().Add(DefaultArtifactRestoreMaximumAge),
	}
	minimum := candidates[0]
	for _, candidate := range candidates[1:] {
		if candidate.Before(minimum) {
			minimum = candidate
		}
	}
	return minimum
}

func ensureProductionReadinessJSONEOF(decoder *json.Decoder) error {
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("signed production readiness bundle contains trailing JSON")
		}
		return fmt.Errorf("decode signed production readiness trailing data: %w", err)
	}
	return nil
}

func productionReadinessUnavailable(cause error) error {
	if cause == nil {
		return ErrProductionSupplyChainNotReady
	}
	return fmt.Errorf("%w: %v", ErrProductionSupplyChainNotReady, cause)
}
