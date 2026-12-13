// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	authorizationclient "k8s.io/client-go/kubernetes/typed/authorization/v1"
	"k8s.io/client-go/rest"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/operation"
)

var ErrIsolatedCapabilityRuntimeDisabled = errors.New("isolated capability runtime is disabled")

// SealedIsolatedKindCapabilityGate is one target-bound implementation shared
// by preflight, operation submission, cancellation and SSE authorization. Each
// decision revalidates the signed seal and its live cluster UID; an allowlist
// entry alone is never sufficient.
type SealedIsolatedKindCapabilityGate struct {
	target    *operation.IsolatedKindTargetGate
	clusterID uint64
	packages  map[string]struct{}
}

func NewSealedIsolatedKindCapabilityGate(
	ctx context.Context,
	target *operation.IsolatedKindTargetGate,
	clusterID uint64,
	packageKeys []string,
) (*SealedIsolatedKindCapabilityGate, error) {
	if ctx == nil || target == nil || clusterID == 0 || len(packageKeys) == 0 {
		return nil, ErrIsolatedCapabilityRuntimeDisabled
	}
	claims, err := target.VerifiedClaims(ctx)
	if err != nil || claims.ClusterID != clusterID || claims.TargetProvider != operation.IsolatedKindTargetProvider {
		if err == nil {
			err = operation.ErrIsolatedKindTargetNotTrusted
		}
		return nil, err
	}
	packages := make(map[string]struct{}, len(packageKeys))
	for _, packageKey := range packageKeys {
		packageKey = normalizeCapabilityPreflightPackageKey(packageKey)
		if !capabilityPreflightKeyPattern.MatchString(packageKey) {
			return nil, ErrIsolatedCapabilityRuntimeDisabled
		}
		packages[packageKey] = struct{}{}
	}
	if len(packages) == 0 {
		return nil, ErrIsolatedCapabilityRuntimeDisabled
	}
	return &SealedIsolatedKindCapabilityGate{target: target, clusterID: clusterID, packages: packages}, nil
}

func (gate *SealedIsolatedKindCapabilityGate) AllowsPreflight(ctx context.Context, clusterID uint64, packageKey string) (bool, error) {
	return gate.allows(ctx, clusterID, packageKey)
}

func (gate *SealedIsolatedKindCapabilityGate) AllowsOperationSubmission(ctx context.Context, clusterID uint64, packageKey string) (bool, error) {
	return gate.allows(ctx, clusterID, packageKey)
}

func (gate *SealedIsolatedKindCapabilityGate) AllowsCancellation(ctx context.Context, clusterID uint64, packageKey string) (bool, error) {
	return gate.allows(ctx, clusterID, packageKey)
}

func (gate *SealedIsolatedKindCapabilityGate) allows(ctx context.Context, clusterID uint64, packageKey string) (bool, error) {
	if gate == nil || gate.target == nil || ctx == nil || clusterID == 0 || clusterID != gate.clusterID {
		return false, nil
	}
	if _, ok := gate.packages[normalizeCapabilityPreflightPackageKey(packageKey)]; !ok {
		return false, nil
	}
	claims, err := gate.target.VerifiedClaims(ctx)
	if err != nil {
		return false, err
	}
	if claims.ClusterID != gate.clusterID || claims.TargetProvider != operation.IsolatedKindTargetProvider {
		return false, operation.ErrIsolatedKindTargetNotTrusted
	}
	return true, nil
}

func (gate *SealedIsolatedKindCapabilityGate) AllowedPackages() []string {
	if gate == nil {
		return nil
	}
	result := make([]string, 0, len(gate.packages))
	for packageKey := range gate.packages {
		result = append(result, packageKey)
	}
	sort.Strings(result)
	return result
}

// SealedIsolatedKindExecutorProvider resolves both identity metadata and the
// actual SAR client from the same target gate. It never consults an Actor's
// kubeconfig and never exposes bearer material through an API DTO.
type SealedIsolatedKindExecutorProvider struct {
	target    *operation.IsolatedKindTargetGate
	clusterID uint64
}

func NewSealedIsolatedKindExecutorProvider(
	ctx context.Context,
	target *operation.IsolatedKindTargetGate,
	clusterID uint64,
) (*SealedIsolatedKindExecutorProvider, error) {
	if ctx == nil || target == nil || clusterID == 0 {
		return nil, ErrCapabilityRuntimeSecurityUnavailable
	}
	claims, err := target.VerifiedClaims(ctx)
	if err != nil || claims.ClusterID != clusterID {
		if err == nil {
			err = operation.ErrIsolatedKindTargetNotTrusted
		}
		return nil, err
	}
	return &SealedIsolatedKindExecutorProvider{target: target, clusterID: clusterID}, nil
}

func (provider *SealedIsolatedKindExecutorProvider) ResolveCapabilityExecutor(
	ctx context.Context,
	clusterID uint64,
) (string, capability.ExecutorIdentity, error) {
	if provider == nil || provider.target == nil || clusterID != provider.clusterID {
		return "", capability.ExecutorIdentity{}, ErrCapabilityRuntimeSecurityUnavailable
	}
	claims, err := provider.target.VerifiedClaims(ctx)
	if err != nil || claims.ClusterID != clusterID {
		if err == nil {
			err = operation.ErrIsolatedKindTargetNotTrusted
		}
		return "", capability.ExecutorIdentity{}, err
	}
	return claims.ClusterUID, capability.ExecutorIdentity{
		Ref: claims.CredentialIdentity, CredentialVersion: claims.CredentialVersion,
	}, nil
}

func (provider *SealedIsolatedKindExecutorProvider) ResolveExecutorAuthorization(
	ctx context.Context,
	executor capability.ExecutorIdentity,
	clusterUID string,
) (authorizationclient.AuthorizationV1Interface, error) {
	if provider == nil || provider.target == nil || strings.TrimSpace(clusterUID) == "" {
		return nil, ErrCapabilityRuntimeSecurityUnavailable
	}
	claims, err := provider.target.VerifiedClaims(ctx)
	if err != nil || claims.ClusterID != provider.clusterID || clusterUID != claims.ClusterUID ||
		executor.Ref != claims.CredentialIdentity || executor.CredentialVersion != claims.CredentialVersion {
		if err == nil {
			err = operation.ErrIsolatedKindTargetNotTrusted
		}
		return nil, err
	}
	configuration, _, err := provider.target.ResolveExecutorRESTConfig(ctx, clusterUID, executor.Ref, executor.CredentialVersion)
	if err != nil {
		return nil, err
	}
	client, err := authorizationclient.NewForConfig(configuration)
	if err != nil {
		return nil, fmt.Errorf("build sealed executor SAR client for cluster %s: %w", strconv.FormatUint(provider.clusterID, 10), err)
	}
	return client, nil
}

// ResolveRESTConfig returns the static client configuration and canonical
// kubeconfig digest from the same signed target used by RBAC and lifecycle
// gates. Callers must not serialize either value into an API response.
func (provider *SealedIsolatedKindExecutorProvider) ResolveRESTConfig(ctx context.Context) (*rest.Config, string, error) {
	if provider == nil || provider.target == nil {
		return nil, "", ErrCapabilityRuntimeSecurityUnavailable
	}
	claims, err := provider.target.VerifiedClaims(ctx)
	if err != nil || claims.ClusterID != provider.clusterID {
		if err == nil {
			err = operation.ErrIsolatedKindTargetNotTrusted
		}
		return nil, "", err
	}
	configuration, digest, err := provider.target.ResolveExecutorRESTConfig(ctx, claims.ClusterUID, claims.CredentialIdentity, claims.CredentialVersion)
	if err != nil {
		return nil, "", err
	}
	return configuration, digest, nil
}
