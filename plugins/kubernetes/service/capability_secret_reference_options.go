// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
)

const (
	DefaultCapabilitySecretReferencePageSize = 50
	MaximumCapabilitySecretReferencePageSize = 100
	maximumCapabilitySecretReferenceRecords  = 1000
)

var (
	ErrCapabilitySecretReferenceOptionsDisabled    = errors.New("secret reference options are disabled")
	ErrCapabilitySecretReferenceOptionsInvalid     = errors.New("secret reference options query is invalid")
	ErrCapabilitySecretReferenceOptionsUnavailable = errors.New("secret reference options are unavailable")
)

type CapabilitySecretReferenceOptionsQuery struct {
	ClusterID     uint64
	ActorID       uint64
	RepositoryKey string
	PackageKey    string
	Namespace     string
	Purpose       string
	Providers     []capability.SecretRefProvider
	Cursor        string
	PageSize      int
}

type CapabilitySecretReferenceSourceRequest struct {
	ClusterID  uint64
	ClusterUID string
	Actor      capability.ActorIdentity
	Executor   capability.ExecutorIdentity
	Namespace  string
	Purpose    string
	Providers  []capability.SecretRefProvider
}

// CapabilitySecretReferenceSourceRecord cannot carry Secret data. Sources
// return identity/version metadata only; the service canonicalizes and scopes
// every record again before it reaches an API response.
type CapabilitySecretReferenceSourceRecord struct {
	Reference                   capability.CanonicalSecretRef
	Purposes                    []string
	HistoricalVersionResolvable bool
}

type CapabilitySecretReferenceSource interface {
	ListSecretReferenceMetadata(context.Context, CapabilitySecretReferenceSourceRequest) ([]CapabilitySecretReferenceSourceRecord, error)
}

type CapabilitySecretReferenceScope struct {
	Type      string  `json:"type"`
	Namespace *string `json:"namespace,omitempty"`
}

type CapabilitySecretReferenceVersionMetadata struct {
	Version         *string `json:"version,omitempty"`
	ResourceVersion *string `json:"resourceVersion,omitempty"`
}

type CapabilitySecretReferenceOption struct {
	Reference                   string                                   `json:"reference"`
	DisplayName                 string                                   `json:"displayName"`
	Provider                    capability.SecretRefProvider             `json:"provider"`
	Purpose                     string                                   `json:"purpose"`
	Scope                       CapabilitySecretReferenceScope           `json:"scope"`
	VersionMetadata             CapabilitySecretReferenceVersionMetadata `json:"versionMetadata"`
	HistoricalVersionResolvable bool                                     `json:"historicalVersionResolvable"`
}

type CapabilitySecretReferenceOptionsPayload struct {
	SchemaVersion string                            `json:"schemaVersion"`
	Items         []CapabilitySecretReferenceOption `json:"items"`
	NextCursor    *string                           `json:"nextCursor"`
}

type CapabilitySecretReferenceOptionsService struct {
	security   CapabilityCatalogAdminSecurityResolver
	authorizer CapabilityCatalogAdminAuthorizer
	gate       CapabilityCatalogAdminGate
	source     CapabilitySecretReferenceSource
}

func NewCapabilitySecretReferenceOptionsService(security CapabilityCatalogAdminSecurityResolver, authorizer CapabilityCatalogAdminAuthorizer, gate CapabilityCatalogAdminGate, source CapabilitySecretReferenceSource) (*CapabilitySecretReferenceOptionsService, error) {
	if security == nil || authorizer == nil || source == nil {
		return nil, errors.New("secret reference option dependencies are incomplete")
	}
	return &CapabilitySecretReferenceOptionsService{security: security, authorizer: authorizer, gate: gate, source: source}, nil
}

func (service *CapabilitySecretReferenceOptionsService) List(ctx context.Context, query CapabilitySecretReferenceOptionsQuery) (CapabilitySecretReferenceOptionsPayload, error) {
	if service == nil || service.security == nil || service.authorizer == nil || service.gate == nil || service.source == nil {
		return CapabilitySecretReferenceOptionsPayload{}, ErrCapabilitySecretReferenceOptionsDisabled
	}
	normalized, err := normalizeCapabilitySecretReferenceOptionsQuery(query)
	if err != nil {
		return CapabilitySecretReferenceOptionsPayload{}, err
	}
	allowed, err := service.gate.AllowsSecretOptions(ctx, normalized.ClusterID, normalized.RepositoryKey, normalized.PackageKey, normalized.Namespace, normalized.Purpose)
	if err != nil {
		return CapabilitySecretReferenceOptionsPayload{}, fmt.Errorf("evaluate secret option kind allowlist: %w", err)
	}
	if !allowed {
		return CapabilitySecretReferenceOptionsPayload{}, ErrCapabilitySecretReferenceOptionsDisabled
	}
	security, err := service.security.ResolveCatalogAdminSecurity(ctx, normalized.ClusterID, normalized.ActorID)
	if err != nil {
		return CapabilitySecretReferenceOptionsPayload{}, err
	}
	if strings.TrimSpace(security.Actor.UID) == "" || strings.TrimSpace(security.Actor.TenantUID) == "" || strings.TrimSpace(security.Executor.Ref) == "" || strings.TrimSpace(security.Executor.CredentialVersion) == "" || strings.TrimSpace(security.ClusterUID) == "" {
		return CapabilitySecretReferenceOptionsPayload{}, ErrCapabilitySecretReferenceOptionsUnavailable
	}
	action := capabilitySecretPurposeAction(normalized.Purpose)
	accesses := []capability.KubernetesAccess{}
	if capabilitySecretProvidersContain(normalized.Providers, capability.SecretProviderKubernetes) {
		accesses = append(accesses, capability.KubernetesAccess{Group: "", Resource: "secrets", Verb: "list", Namespace: normalized.Namespace})
	}
	if err := service.authorizer.Authorize(ctx, security.Actor, security.Executor, action, capability.AuthorizationScope{ClusterUID: security.ClusterUID, Namespace: normalized.Namespace}, accesses); err != nil {
		return CapabilitySecretReferenceOptionsPayload{}, err
	}
	records, err := service.source.ListSecretReferenceMetadata(ctx, CapabilitySecretReferenceSourceRequest{
		ClusterID: normalized.ClusterID, ClusterUID: security.ClusterUID, Actor: security.Actor, Executor: security.Executor,
		Namespace: normalized.Namespace, Purpose: normalized.Purpose, Providers: append([]capability.SecretRefProvider(nil), normalized.Providers...),
	})
	if err != nil {
		return CapabilitySecretReferenceOptionsPayload{}, err
	}
	if len(records) > maximumCapabilitySecretReferenceRecords {
		return CapabilitySecretReferenceOptionsPayload{}, ErrCapabilitySecretReferenceOptionsUnavailable
	}
	items := make([]CapabilitySecretReferenceOption, 0, len(records))
	seen := map[string]struct{}{}
	for _, record := range records {
		option, keep, err := projectCapabilitySecretReferenceOption(record, normalized, security)
		if err != nil {
			return CapabilitySecretReferenceOptionsPayload{}, err
		}
		if !keep {
			continue
		}
		if _, duplicate := seen[option.Reference]; duplicate {
			continue
		}
		seen[option.Reference] = struct{}{}
		items = append(items, option)
	}
	sort.Slice(items, func(left, right int) bool { return items[left].Reference < items[right].Reference })
	offset, err := decodeCapabilitySecretCursor(normalized.Cursor, capabilitySecretQueryFingerprint(normalized))
	if err != nil || offset > len(items) {
		return CapabilitySecretReferenceOptionsPayload{}, ErrCapabilitySecretReferenceOptionsInvalid
	}
	end := offset + normalized.PageSize
	if end > len(items) {
		end = len(items)
	}
	page := append([]CapabilitySecretReferenceOption(nil), items[offset:end]...)
	var next *string
	if end < len(items) {
		value := encodeCapabilitySecretCursor(end, capabilitySecretQueryFingerprint(normalized))
		next = &value
	}
	return CapabilitySecretReferenceOptionsPayload{SchemaVersion: capability.SchemaVersion, Items: page, NextCursor: next}, nil
}

func normalizeCapabilitySecretReferenceOptionsQuery(query CapabilitySecretReferenceOptionsQuery) (CapabilitySecretReferenceOptionsQuery, error) {
	query.RepositoryKey = normalizeCapabilityCatalogAdminKey(query.RepositoryKey)
	query.PackageKey = normalizeCapabilityCatalogAdminKey(query.PackageKey)
	query.Namespace = strings.TrimSpace(query.Namespace)
	query.Purpose = normalizeCapabilitySecretPurpose(query.Purpose)
	query.Cursor = strings.TrimSpace(query.Cursor)
	if query.ClusterID == 0 || query.ActorID == 0 || !capabilityCatalogAdminKeyPattern.MatchString(query.RepositoryKey) || !validCapabilitySecretNamespace(query.Namespace) || !isCapabilitySecretPurpose(query.Purpose) {
		return query, ErrCapabilitySecretReferenceOptionsInvalid
	}
	if strings.HasPrefix(query.Purpose, "installation.") && !capabilityCatalogAdminKeyPattern.MatchString(query.PackageKey) {
		return query, ErrCapabilitySecretReferenceOptionsInvalid
	}
	if query.PackageKey != "" && !capabilityCatalogAdminKeyPattern.MatchString(query.PackageKey) {
		return query, ErrCapabilitySecretReferenceOptionsInvalid
	}
	if query.PageSize == 0 {
		query.PageSize = DefaultCapabilitySecretReferencePageSize
	}
	if query.PageSize < 1 || query.PageSize > MaximumCapabilitySecretReferencePageSize {
		return query, ErrCapabilitySecretReferenceOptionsInvalid
	}
	if len(query.Providers) == 0 {
		query.Providers = []capability.SecretRefProvider{capability.SecretProviderKubernetes, capability.SecretProviderOpsHub}
	}
	providerSet := map[capability.SecretRefProvider]struct{}{}
	for _, provider := range query.Providers {
		if provider != capability.SecretProviderKubernetes && provider != capability.SecretProviderOpsHub {
			return query, ErrCapabilitySecretReferenceOptionsInvalid
		}
		providerSet[provider] = struct{}{}
	}
	query.Providers = query.Providers[:0]
	for provider := range providerSet {
		query.Providers = append(query.Providers, provider)
	}
	sort.Slice(query.Providers, func(i, j int) bool { return query.Providers[i] < query.Providers[j] })
	return query, nil
}

func projectCapabilitySecretReferenceOption(record CapabilitySecretReferenceSourceRecord, query CapabilitySecretReferenceOptionsQuery, security CapabilityCatalogAdminSecurityContext) (CapabilitySecretReferenceOption, bool, error) {
	ref := record.Reference
	canonical := ref.String()
	if canonical == "" {
		return CapabilitySecretReferenceOption{}, false, ErrCapabilitySecretReferenceOptionsUnavailable
	}
	parsed, err := capability.ParseSecretRef(canonical)
	if err != nil || parsed != ref {
		return CapabilitySecretReferenceOption{}, false, ErrCapabilitySecretReferenceOptionsUnavailable
	}
	if !capabilitySecretProvidersContain(query.Providers, ref.Provider) {
		return CapabilitySecretReferenceOption{}, false, nil
	}
	if !capabilitySecretPurposesContain(record.Purposes, query.Purpose) {
		return CapabilitySecretReferenceOption{}, false, nil
	}
	scope := capability.SecretScope{TenantUID: security.Actor.TenantUID, ClusterUID: security.ClusterUID, Namespace: ref.Namespace}
	if err := ref.ValidateScope(scope); err != nil {
		return CapabilitySecretReferenceOption{}, false, ErrCapabilitySecretReferenceOptionsUnavailable
	}
	option := CapabilitySecretReferenceOption{Reference: canonical, Provider: ref.Provider, Purpose: query.Purpose, HistoricalVersionResolvable: record.HistoricalVersionResolvable}
	switch ref.Provider {
	case capability.SecretProviderOpsHub:
		option.DisplayName = maskCapabilitySecretDisplayName(ref.SecretUID)
		option.Scope = CapabilitySecretReferenceScope{Type: "tenant"}
		option.VersionMetadata.Version = &ref.Version
	case capability.SecretProviderKubernetes:
		if ref.Namespace != query.Namespace {
			return CapabilitySecretReferenceOption{}, false, ErrCapabilitySecretReferenceOptionsUnavailable
		}
		option.DisplayName = maskCapabilitySecretDisplayName(ref.Name)
		namespace := ref.Namespace
		option.Scope = CapabilitySecretReferenceScope{Type: "clusterNamespace", Namespace: &namespace}
		option.VersionMetadata.ResourceVersion = &ref.ResourceVersion
		// Kubernetes only promises the current resourceVersion. Historical
		// versions are never advertised as resolvable.
		option.HistoricalVersionResolvable = false
	default:
		return CapabilitySecretReferenceOption{}, false, ErrCapabilitySecretReferenceOptionsUnavailable
	}
	return option, true, nil
}

func capabilitySecretPurposeAction(purpose string) capability.ActionName {
	switch {
	case strings.HasPrefix(purpose, "repository."):
		return capability.ActionRepositorySync
	case strings.HasPrefix(purpose, "integration."):
		return capability.ActionIntegrationBind
	default:
		return capability.ActionInstallationInstall
	}
}

func capabilitySecretProvidersContain(values []capability.SecretRefProvider, expected capability.SecretRefProvider) bool {
	for _, value := range values {
		if value == expected {
			return true
		}
	}
	return false
}

func capabilitySecretPurposesContain(values []string, expected string) bool {
	for _, value := range values {
		if normalizeCapabilitySecretPurpose(value) == expected {
			return true
		}
	}
	return false
}

func maskCapabilitySecretDisplayName(value string) string {
	runes := []rune(strings.TrimSpace(value))
	switch len(runes) {
	case 0:
		return "••••"
	case 1, 2:
		return string(runes[0]) + "••"
	case 3, 4:
		return string(runes[0]) + "••" + string(runes[len(runes)-1])
	default:
		return string(runes[:2]) + "••••" + string(runes[len(runes)-2:])
	}
}

func capabilitySecretQueryFingerprint(query CapabilitySecretReferenceOptionsQuery) string {
	providers := make([]string, 0, len(query.Providers))
	for _, provider := range query.Providers {
		providers = append(providers, string(provider))
	}
	digest := sha256.Sum256([]byte(strings.Join([]string{strconv.FormatUint(query.ClusterID, 10), strconv.FormatUint(query.ActorID, 10), query.RepositoryKey, query.PackageKey, query.Namespace, query.Purpose, strings.Join(providers, ","), strconv.Itoa(query.PageSize)}, "\x00")))
	return hex.EncodeToString(digest[:8])
}

func encodeCapabilitySecretCursor(offset int, fingerprint string) string {
	return base64.RawURLEncoding.EncodeToString([]byte("v1:" + strconv.Itoa(offset) + ":" + fingerprint))
}

func decodeCapabilitySecretCursor(cursor, fingerprint string) (int, error) {
	if cursor == "" {
		return 0, nil
	}
	if len(cursor) > 128 {
		return 0, ErrCapabilitySecretReferenceOptionsInvalid
	}
	decoded, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return 0, ErrCapabilitySecretReferenceOptionsInvalid
	}
	parts := strings.Split(string(decoded), ":")
	if len(parts) != 3 || parts[0] != "v1" || parts[2] != fingerprint {
		return 0, ErrCapabilitySecretReferenceOptionsInvalid
	}
	offset, err := strconv.Atoi(parts[1])
	if err != nil || offset < 0 {
		return 0, ErrCapabilitySecretReferenceOptionsInvalid
	}
	return offset, nil
}
