// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/operation"
	"gorm.io/gorm"
)

const (
	ProductionOCIReadinessEvidenceSchema      = capability.ProductionOCIReadinessEvidenceSchema
	ProductionSigningReadinessEvidenceSchema  = capability.ProductionSigningReadinessEvidenceSchema
	ProductionArtifactReadinessEvidenceSchema = capability.ProductionArtifactReadinessEvidenceSchema

	DefaultProductionEvidenceMaximumAge = capability.DefaultProductionEvidenceMaximumAge
	DefaultArtifactRestoreMaximumAge    = capability.DefaultArtifactRestoreMaximumAge
	productionReadinessPermitLifetime   = 5 * time.Minute
)

var ErrProductionSupplyChainNotReady = capability.ErrProductionSupplyChainNotReady

type ProductionOCIConfiguration = capability.ProductionOCIConfiguration
type ProductionSigningTrustConfiguration = capability.ProductionSigningTrustConfiguration
type ProductionSupplyChainReadinessConfig = capability.ProductionSupplyChainReadinessConfig
type ProductionOCIReadinessEvidence = capability.ProductionOCIReadinessEvidence
type ProductionSigningReadinessEvidence = capability.ProductionSigningReadinessEvidence
type ProductionArtifactReadinessEvidence = capability.ProductionArtifactReadinessEvidence
type ProductionSupplyChainReadinessEvidence = capability.ProductionSupplyChainReadinessEvidence
type ProductionReadinessFailure = capability.ProductionReadinessFailure
type ProductionSupplyChainReadinessReport = capability.ProductionSupplyChainReadinessReport
type ProductionSupplyChainReadinessError = capability.ProductionSupplyChainReadinessError
type ProductionReadinessVerificationConfig = capability.ProductionReadinessVerificationConfig

func EvaluateProductionSupplyChainReadiness(
	config ProductionSupplyChainReadinessConfig,
	evidence ProductionSupplyChainReadinessEvidence,
	now time.Time,
) ProductionSupplyChainReadinessReport {
	return capability.EvaluateProductionSupplyChainReadiness(config, evidence, now)
}

func RequireProductionSupplyChainReadiness(
	config ProductionSupplyChainReadinessConfig,
	evidence ProductionSupplyChainReadinessEvidence,
	now time.Time,
) error {
	return capability.RequireProductionSupplyChainReadiness(config, evidence, now)
}

// ProductionSupplyChainReadinessPermit has no exported fields and can only be
// created after all readiness evidence passes. Production repository
// constructors accept this permit rather than a boolean feature flag.
type ProductionSupplyChainReadinessPermit struct {
	configurationDigest   string
	artifactConfiguration string
	trustRootDigest       string
	trustRootVersion      string
	issuedAt              time.Time
	expiresAt             time.Time
}

func NewProductionSupplyChainReadinessPermit(
	ctx context.Context,
	gate *capability.ProductionReadinessGate,
) (*ProductionSupplyChainReadinessPermit, error) {
	if ctx == nil || gate == nil {
		return nil, ErrProductionSupplyChainNotReady
	}
	config, report, validUntil, err := gate.Verify(ctx)
	if err != nil || !report.Ready {
		return nil, ErrProductionSupplyChainNotReady
	}
	now := report.CheckedAt.UTC()
	expiresAt := now.Add(productionReadinessPermitLifetime)
	if validUntil.Before(expiresAt) {
		expiresAt = validUntil
	}
	if !expiresAt.After(now) {
		return nil, ErrProductionSupplyChainNotReady
	}
	artifactConfiguration, err := config.ArtifactStore.ConfigurationFingerprint()
	if err != nil {
		return nil, ErrProductionSupplyChainNotReady
	}
	return &ProductionSupplyChainReadinessPermit{
		configurationDigest: report.ConfigurationDigest, artifactConfiguration: artifactConfiguration,
		trustRootDigest:  normalizeEvidenceDigest(config.SigningTrust.TrustRootDigest),
		trustRootVersion: config.SigningTrust.TrustRootVersion,
		issuedAt:         now, expiresAt: expiresAt,
	}, nil
}

func (permit *ProductionSupplyChainReadinessPermit) validateVerifier(
	config LockedRepositorySupplyChainVerifierConfig,
	now time.Time,
) error {
	if permit == nil || permit.configurationDigest == "" || now.Before(permit.issuedAt.Add(-time.Minute)) || now.After(permit.expiresAt) ||
		config.RequiredAssurance != SupplyChainAssuranceSharedProduction ||
		normalizeEvidenceDigest(config.SignatureTrustRootDigest) != permit.trustRootDigest ||
		config.SignatureTrustRootVersion != permit.trustRootVersion || config.ArtifactStore == nil {
		return ErrProductionSupplyChainNotReady
	}
	fingerprint, err := config.ArtifactStore.ConfigurationFingerprint()
	if err != nil || fingerprint != permit.artifactConfiguration {
		return ErrProductionSupplyChainNotReady
	}
	return nil
}

// ProductionLifecycleReadinessGate is sealed by an unexported method. It owns
// the only concrete capability gate that a production Worker may consume.
type ProductionLifecycleReadinessGate interface {
	operation.OperationInvariant
	WorkerReadinessGate() *capability.ProductionReadinessGate
	productionLifecycleReadinessGate()
}

type productionLifecycleReadinessGate struct {
	gate *capability.ProductionReadinessGate
}

func NewProductionLifecycleReadinessGate(
	ctx context.Context,
	db *gorm.DB,
	verification ProductionReadinessVerificationConfig,
) (ProductionLifecycleReadinessGate, error) {
	gate, err := capability.NewProductionReadinessGate(ctx, db, verification)
	if err != nil {
		return nil, err
	}
	return &productionLifecycleReadinessGate{gate: gate}, nil
}

func (*productionLifecycleReadinessGate) productionLifecycleReadinessGate() {}

func (gate *productionLifecycleReadinessGate) CheckOperation(ctx context.Context, _ operation.GuardRequest) error {
	if gate == nil || gate.gate == nil {
		return ErrProductionSupplyChainNotReady
	}
	return gate.gate.Revalidate(ctx)
}

func (gate *productionLifecycleReadinessGate) WorkerReadinessGate() *capability.ProductionReadinessGate {
	if gate == nil {
		return nil
	}
	return gate.gate
}

// Private compatibility helpers keep existing evidence fixtures and collectors
// on the same implementation as the production gate.
func productionOCIConfigurationDigest(environment, tenantUID string, config ProductionOCIConfiguration) (string, error) {
	return capability.ProductionOCIConfigurationDigest(environment, tenantUID, config)
}

func productionSigningConfigurationDigest(environment string, config ProductionSigningTrustConfiguration) (string, error) {
	return capability.ProductionSigningConfigurationDigest(environment, config)
}

func evidenceDigest(value any) string {
	return capability.ProductionReadinessEvidenceDigest(value)
}

func digestCanonicalJSON(value any) string {
	return capability.ProductionCanonicalJSONDigest(value)
}
