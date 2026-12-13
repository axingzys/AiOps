// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrCapabilityCatalogAdminDisabled             = errors.New("capability catalog administration is disabled")
	ErrCapabilityCatalogAdminInvalid              = errors.New("capability catalog administration request is invalid")
	ErrCapabilityCatalogAdminInlineSecret         = errors.New("inline secret material is forbidden")
	ErrCapabilityCatalogAdminETagRequired         = errors.New("catalog resource etag precondition is required")
	ErrCapabilityCatalogAdminInvalidETag          = errors.New("catalog resource etag is invalid")
	ErrCapabilityCatalogAdminETagMismatch         = errors.New("catalog resource etag does not match")
	ErrCapabilityCatalogAdminAlreadyExists        = errors.New("catalog resource already exists")
	ErrCapabilityCatalogAdminStateConflict        = errors.New("catalog resource state conflicts with the requested mutation")
	ErrCapabilityCatalogAdminRepositorySyncActive = errors.New("repository synchronization is active")
)

var (
	capabilityCatalogAdminKeyPattern      = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,158}[a-z0-9]$|^[a-z0-9]$`)
	capabilityCatalogAdminUIDPattern      = regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{26}$`)
	capabilityCatalogAdminIdentityPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9@._:/+=-]{0,254}$`)
	capabilityCatalogAdminRequestPattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,119}$`)
)

// CapabilityRepositoryTrustPolicy is intentionally bounded. Arbitrary JSON is
// not accepted because repository policy is later consumed by download and
// signature-verification code at a high-trust boundary.
type CapabilityRepositoryTrustPolicy struct {
	RequireDigest           bool     `json:"requireDigest"`
	RequireProvenance       bool     `json:"requireProvenance"`
	RequireOCISignature     bool     `json:"requireOciSignature"`
	RequireSBOM             bool     `json:"requireSbom"`
	BlockUnknownSeverity    bool     `json:"blockUnknownSeverity"`
	MaximumCVSS             *float64 `json:"maximumCvss,omitempty"`
	AllowedSignerIdentities []string `json:"allowedSignerIdentities"`
}

type CapabilityRepositoryCreateInput struct {
	RepositoryKey  string                           `json:"repositoryKey"`
	DisplayName    string                           `json:"displayName"`
	RepositoryType model.RepositoryType             `json:"repositoryType"`
	URL            string                           `json:"url"`
	AuthSecretRef  *string                          `json:"authSecretRef,omitempty"`
	CASecretRef    *string                          `json:"caSecretRef,omitempty"`
	TrustPolicy    *CapabilityRepositoryTrustPolicy `json:"trustPolicy"`
	Enabled        *bool                            `json:"enabled,omitempty"`
}

// Clearing a SecretRef is explicit so omitted fields can never erase a
// credential binding during PATCH decoding.
type CapabilityRepositoryPatchInput struct {
	DisplayName        *string                          `json:"displayName,omitempty"`
	URL                *string                          `json:"url,omitempty"`
	AuthSecretRef      *string                          `json:"authSecretRef,omitempty"`
	ClearAuthSecretRef bool                             `json:"clearAuthSecretRef,omitempty"`
	CASecretRef        *string                          `json:"caSecretRef,omitempty"`
	ClearCASecretRef   bool                             `json:"clearCaSecretRef,omitempty"`
	TrustPolicy        *CapabilityRepositoryTrustPolicy `json:"trustPolicy,omitempty"`
	Enabled            *bool                            `json:"enabled,omitempty"`
}

type CapabilityCatalogAdminMutationRequest struct {
	ClusterID uint64
	ActorID   uint64
	ActorName string
	RequestID string
	TraceID   *string
	IfMatch   string
}

type CapabilityRepositoryCreateRequest struct {
	CapabilityCatalogAdminMutationRequest
	IfNoneMatch bool
	Input       CapabilityRepositoryCreateInput
}

type CapabilityRepositoryUpdateRequest struct {
	CapabilityCatalogAdminMutationRequest
	RepositoryUID string
	Input         CapabilityRepositoryPatchInput
}

type CapabilityPackageVersionStatusRequest struct {
	CapabilityCatalogAdminMutationRequest
	VersionUID string
}

type CapabilityCatalogAdminSecurityContext struct {
	Actor      capability.ActorIdentity
	Executor   capability.ExecutorIdentity
	ClusterUID string
}

type CapabilityCatalogAdminSecurityResolver interface {
	ResolveCatalogAdminSecurity(context.Context, uint64, uint64) (CapabilityCatalogAdminSecurityContext, error)
}

type CapabilityCatalogAdminAuthorizer interface {
	Authorize(context.Context, capability.ActorIdentity, capability.ExecutorIdentity, capability.ActionName, capability.AuthorizationScope, []capability.KubernetesAccess) error
}

type CapabilityCatalogAdminTarget struct {
	ClusterID       uint64
	RepositoryKey   string
	RepositoryURL   string
	PackageKey      string
	SecretNamespace string
	SecretPurpose   string
}

// CapabilityCatalogAdminGate must be injected by the isolated kind overlay.
// Nil, empty, partial and wildcard targets all deny. Repository URLs are part
// of the identity so an allowed key cannot be repointed to an arbitrary host.
type CapabilityCatalogAdminGate interface {
	AllowsRepository(context.Context, uint64, string, string) (bool, error)
	AllowsPackageVersion(context.Context, uint64, string, string, string) (bool, error)
	AllowsSecretOptions(context.Context, uint64, string, string, string, string) (bool, error)
}

type StaticKindCapabilityCatalogAdminGate struct {
	repositories map[string]struct{}
	versions     map[string]struct{}
	secrets      map[string]struct{}
}

func NewStaticKindCapabilityCatalogAdminGate(targets ...CapabilityCatalogAdminTarget) *StaticKindCapabilityCatalogAdminGate {
	gate := &StaticKindCapabilityCatalogAdminGate{
		repositories: make(map[string]struct{}, len(targets)),
		versions:     make(map[string]struct{}, len(targets)),
		secrets:      make(map[string]struct{}, len(targets)),
	}
	for _, target := range targets {
		repositoryKey := normalizeCapabilityCatalogAdminKey(target.RepositoryKey)
		packageKey := normalizeCapabilityCatalogAdminKey(target.PackageKey)
		repositoryURL := strings.TrimSpace(target.RepositoryURL)
		if target.ClusterID == 0 || !capabilityCatalogAdminKeyPattern.MatchString(repositoryKey) || repositoryURL == "" {
			continue
		}
		gate.repositories[catalogRepositoryGateKey(target.ClusterID, repositoryKey, repositoryURL)] = struct{}{}
		if capabilityCatalogAdminKeyPattern.MatchString(packageKey) {
			gate.versions[catalogVersionGateKey(target.ClusterID, repositoryKey, repositoryURL, packageKey)] = struct{}{}
		}
		purpose := normalizeCapabilitySecretPurpose(target.SecretPurpose)
		namespace := strings.TrimSpace(target.SecretNamespace)
		if isCapabilitySecretPurpose(purpose) && validCapabilitySecretNamespace(namespace) {
			gate.secrets[catalogSecretGateKey(target.ClusterID, repositoryKey, packageKey, namespace, purpose)] = struct{}{}
		}
	}
	return gate
}

func (gate *StaticKindCapabilityCatalogAdminGate) AllowsRepository(_ context.Context, clusterID uint64, repositoryKey, repositoryURL string) (bool, error) {
	if gate == nil {
		return false, nil
	}
	_, allowed := gate.repositories[catalogRepositoryGateKey(clusterID, normalizeCapabilityCatalogAdminKey(repositoryKey), strings.TrimSpace(repositoryURL))]
	return allowed, nil
}

func (gate *StaticKindCapabilityCatalogAdminGate) AllowsPackageVersion(_ context.Context, clusterID uint64, repositoryKey, repositoryURL, packageKey string) (bool, error) {
	if gate == nil {
		return false, nil
	}
	_, allowed := gate.versions[catalogVersionGateKey(clusterID, normalizeCapabilityCatalogAdminKey(repositoryKey), strings.TrimSpace(repositoryURL), normalizeCapabilityCatalogAdminKey(packageKey))]
	return allowed, nil
}

func (gate *StaticKindCapabilityCatalogAdminGate) AllowsSecretOptions(_ context.Context, clusterID uint64, repositoryKey, packageKey, namespace, purpose string) (bool, error) {
	if gate == nil {
		return false, nil
	}
	_, allowed := gate.secrets[catalogSecretGateKey(clusterID, normalizeCapabilityCatalogAdminKey(repositoryKey), normalizeCapabilityCatalogAdminKey(packageKey), strings.TrimSpace(namespace), normalizeCapabilitySecretPurpose(purpose))]
	return allowed, nil
}

func catalogRepositoryGateKey(clusterID uint64, repositoryKey, repositoryURL string) string {
	return strings.Join([]string{strconv.FormatUint(clusterID, 10), repositoryKey, repositoryURL}, "\x00")
}

func catalogVersionGateKey(clusterID uint64, repositoryKey, repositoryURL, packageKey string) string {
	return strings.Join([]string{strconv.FormatUint(clusterID, 10), repositoryKey, repositoryURL, packageKey}, "\x00")
}

func catalogSecretGateKey(clusterID uint64, repositoryKey, packageKey, namespace, purpose string) string {
	return strings.Join([]string{strconv.FormatUint(clusterID, 10), repositoryKey, packageKey, namespace, purpose}, "\x00")
}

type CapabilityCatalogRepositoryView struct {
	ID             string                          `json:"id"`
	Key            string                          `json:"key"`
	DisplayName    string                          `json:"displayName"`
	Type           model.RepositoryType            `json:"type"`
	URL            string                          `json:"url"`
	AuthConfigured bool                            `json:"authConfigured"`
	CAConfigured   bool                            `json:"caConfigured"`
	TrustPolicy    CapabilityRepositoryTrustPolicy `json:"trustPolicy"`
	Enabled        bool                            `json:"enabled"`
	SyncStatus     model.RepositorySyncStatus      `json:"syncStatus"`
	SyncGeneration uint64                          `json:"syncGeneration"`
	ETag           string                          `json:"etag"`
	UpdatedAt      string                          `json:"updatedAt"`
}

type CapabilityCatalogRepositoryPayload struct {
	SchemaVersion string                          `json:"schemaVersion"`
	Repository    CapabilityCatalogRepositoryView `json:"repository"`
}

type CapabilityCatalogPackageVersionStatus struct {
	ID             string                       `json:"id"`
	PackageKey     string                       `json:"packageKey"`
	RepositoryKey  string                       `json:"repositoryKey"`
	Version        string                       `json:"version"`
	ArtifactDigest string                       `json:"artifactDigest"`
	Status         model.PackageLifecycleStatus `json:"status"`
	ETag           string                       `json:"etag"`
	UpdatedAt      string                       `json:"updatedAt"`
}

type CapabilityCatalogPackageVersionStatusPayload struct {
	SchemaVersion string                                `json:"schemaVersion"`
	Version       CapabilityCatalogPackageVersionStatus `json:"version"`
}

type capabilityPackageVersionTarget struct {
	Version    model.PackageVersion
	Package    model.Package
	Repository model.Repository
}

type capabilityCatalogAdminStore interface {
	GetRepository(context.Context, string) (model.Repository, error)
	CreateRepository(context.Context, capabilityCatalogRepositoryCreateCommand) (model.Repository, error)
	UpdateRepository(context.Context, capabilityCatalogRepositoryUpdateCommand) (model.Repository, error)
	GetPackageVersionTarget(context.Context, string) (capabilityPackageVersionTarget, error)
	UpdatePackageVersionStatus(context.Context, capabilityCatalogVersionStatusCommand) (capabilityPackageVersionTarget, error)
}

type capabilityCatalogRepositoryCreateCommand struct {
	Repository model.Repository
	Outbox     model.AuditOutbox
}

type capabilityCatalogRepositoryUpdateCommand struct {
	RepositoryUID         string
	ExpectedETag          string
	ExpectedRepositoryKey string
	ExpectedRepositoryURL string
	Updates               map[string]any
	UpdatedAt             time.Time
	Outbox                model.AuditOutbox
}

type capabilityCatalogVersionStatusCommand struct {
	VersionUID            string
	ExpectedETag          string
	ExpectedRepositoryKey string
	ExpectedRepositoryURL string
	ExpectedPackageKey    string
	TargetStatus          model.PackageLifecycleStatus
	UpdatedAt             time.Time
	Outbox                model.AuditOutbox
}

type CapabilityCatalogAdminService struct {
	store      capabilityCatalogAdminStore
	security   CapabilityCatalogAdminSecurityResolver
	authorizer CapabilityCatalogAdminAuthorizer
	gate       CapabilityCatalogAdminGate
	now        func() time.Time
	newUID     func() (string, error)
}

func NewCapabilityCatalogAdminService(db *gorm.DB, security CapabilityCatalogAdminSecurityResolver, authorizer CapabilityCatalogAdminAuthorizer, gate CapabilityCatalogAdminGate) (*CapabilityCatalogAdminService, error) {
	if db == nil {
		return nil, errors.New("catalog administration database is not configured")
	}
	return NewCapabilityCatalogAdminServiceWithStore(&gormCapabilityCatalogAdminStore{db: db}, security, authorizer, gate)
}

func NewCapabilityCatalogAdminServiceWithStore(store capabilityCatalogAdminStore, security CapabilityCatalogAdminSecurityResolver, authorizer CapabilityCatalogAdminAuthorizer, gate CapabilityCatalogAdminGate) (*CapabilityCatalogAdminService, error) {
	if store == nil || security == nil || authorizer == nil {
		return nil, errors.New("catalog administration dependencies are incomplete")
	}
	return &CapabilityCatalogAdminService{store: store, security: security, authorizer: authorizer, gate: gate, now: func() time.Time { return time.Now().UTC() }, newUID: capability.NewUID}, nil
}

func (service *CapabilityCatalogAdminService) CreateRepository(ctx context.Context, request CapabilityRepositoryCreateRequest) (CapabilityCatalogRepositoryPayload, error) {
	if service == nil || service.store == nil || service.security == nil || service.authorizer == nil || service.gate == nil {
		return CapabilityCatalogRepositoryPayload{}, ErrCapabilityCatalogAdminDisabled
	}
	if !request.IfNoneMatch {
		return CapabilityCatalogRepositoryPayload{}, ErrCapabilityCatalogAdminETagRequired
	}
	if request.ClusterID == 0 || request.ActorID == 0 {
		return CapabilityCatalogRepositoryPayload{}, ErrCapabilityCatalogAdminInvalid
	}
	security, err := service.resolveSecurity(ctx, request.ClusterID, request.ActorID)
	if err != nil {
		return CapabilityCatalogRepositoryPayload{}, err
	}
	input, authRef, caRef, trustPolicyJSON, err := normalizeCapabilityRepositoryCreateInput(request.Input, security)
	if err != nil {
		return CapabilityCatalogRepositoryPayload{}, err
	}
	if err := service.requireRepositoryGate(ctx, request.ClusterID, input.RepositoryKey, input.URL); err != nil {
		return CapabilityCatalogRepositoryPayload{}, err
	}
	if err := service.authorizeRepository(ctx, security, authRef, caRef); err != nil {
		return CapabilityCatalogRepositoryPayload{}, err
	}
	now := service.now().UTC().Truncate(time.Millisecond)
	repositoryUID, err := service.newUID()
	if err != nil {
		return CapabilityCatalogRepositoryPayload{}, err
	}
	outbox, err := service.newCatalogOutbox(repositoryUID, "RepositoryCreated", request.CapabilityCatalogAdminMutationRequest, map[string]any{"repositoryKey": input.RepositoryKey, "repositoryType": input.RepositoryType, "enabled": *input.Enabled}, now)
	if err != nil {
		return CapabilityCatalogRepositoryPayload{}, err
	}
	repository, err := service.store.CreateRepository(ctx, capabilityCatalogRepositoryCreateCommand{Repository: model.Repository{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: repositoryUID}, RepositoryKey: input.RepositoryKey,
		DisplayName: input.DisplayName, RepositoryType: input.RepositoryType, URL: input.URL,
		AuthSecretRef: canonicalSecretRefString(authRef), CASecretRef: canonicalSecretRefString(caRef), TrustPolicyJSON: trustPolicyJSON,
		Enabled: *input.Enabled, SyncStatus: model.RepositorySyncStatusNeverSynced, CreatedBy: request.ActorID, UpdatedBy: request.ActorID,
		CapabilityV2Timestamps: model.CapabilityV2Timestamps{CreatedAt: now, UpdatedAt: now},
	}, Outbox: outbox})
	if err != nil {
		return CapabilityCatalogRepositoryPayload{}, err
	}
	return projectCapabilityCatalogRepository(repository)
}

func (service *CapabilityCatalogAdminService) UpdateRepository(ctx context.Context, request CapabilityRepositoryUpdateRequest) (CapabilityCatalogRepositoryPayload, error) {
	if service == nil || service.store == nil || service.security == nil || service.authorizer == nil || service.gate == nil {
		return CapabilityCatalogRepositoryPayload{}, ErrCapabilityCatalogAdminDisabled
	}
	request.RepositoryUID = strings.ToUpper(strings.TrimSpace(request.RepositoryUID))
	if request.ClusterID == 0 || request.ActorID == 0 || !capabilityCatalogAdminUIDPattern.MatchString(request.RepositoryUID) {
		return CapabilityCatalogRepositoryPayload{}, ErrCapabilityCatalogAdminInvalid
	}
	if strings.TrimSpace(request.IfMatch) == "" {
		return CapabilityCatalogRepositoryPayload{}, ErrCapabilityCatalogAdminETagRequired
	}
	if _, err := capability.QuoteETag(request.IfMatch); err != nil {
		return CapabilityCatalogRepositoryPayload{}, ErrCapabilityCatalogAdminInvalidETag
	}
	current, err := service.store.GetRepository(ctx, request.RepositoryUID)
	if err != nil {
		return CapabilityCatalogRepositoryPayload{}, err
	}
	security, err := service.resolveSecurity(ctx, request.ClusterID, request.ActorID)
	if err != nil {
		return CapabilityCatalogRepositoryPayload{}, err
	}
	updates, prospectiveURL, authRef, caRef, err := normalizeCapabilityRepositoryPatchInput(request.Input, current, security)
	if err != nil {
		return CapabilityCatalogRepositoryPayload{}, err
	}
	if err := service.requireRepositoryGate(ctx, request.ClusterID, current.RepositoryKey, prospectiveURL); err != nil {
		return CapabilityCatalogRepositoryPayload{}, err
	}
	if err := service.authorizeRepository(ctx, security, authRef, caRef); err != nil {
		return CapabilityCatalogRepositoryPayload{}, err
	}
	now := service.now().UTC().Truncate(time.Millisecond)
	updates["updated_by"], updates["updated_at"] = request.ActorID, now
	outbox, err := service.newCatalogOutbox(current.UID, "RepositoryUpdated", request.CapabilityCatalogAdminMutationRequest, map[string]any{"repositoryKey": current.RepositoryKey, "changedFields": sortedMapKeys(updates)}, now)
	if err != nil {
		return CapabilityCatalogRepositoryPayload{}, err
	}
	repository, err := service.store.UpdateRepository(ctx, capabilityCatalogRepositoryUpdateCommand{
		RepositoryUID: request.RepositoryUID, ExpectedETag: request.IfMatch,
		ExpectedRepositoryKey: current.RepositoryKey, ExpectedRepositoryURL: current.URL,
		Updates: updates, UpdatedAt: now, Outbox: outbox,
	})
	if err != nil {
		return CapabilityCatalogRepositoryPayload{}, err
	}
	return projectCapabilityCatalogRepository(repository)
}

func (service *CapabilityCatalogAdminService) BlockPackageVersion(ctx context.Context, request CapabilityPackageVersionStatusRequest) (CapabilityCatalogPackageVersionStatusPayload, error) {
	return service.updatePackageVersionStatus(ctx, request, model.PackageLifecycleStatusBlocked, capability.ActionPackageVersionBlock)
}

func (service *CapabilityCatalogAdminService) UnblockPackageVersion(ctx context.Context, request CapabilityPackageVersionStatusRequest) (CapabilityCatalogPackageVersionStatusPayload, error) {
	return service.updatePackageVersionStatus(ctx, request, model.PackageLifecycleStatusActive, capability.ActionPackageVersionUnblock)
}

func (service *CapabilityCatalogAdminService) updatePackageVersionStatus(ctx context.Context, request CapabilityPackageVersionStatusRequest, target model.PackageLifecycleStatus, action capability.ActionName) (CapabilityCatalogPackageVersionStatusPayload, error) {
	if service == nil || service.store == nil || service.security == nil || service.authorizer == nil || service.gate == nil {
		return CapabilityCatalogPackageVersionStatusPayload{}, ErrCapabilityCatalogAdminDisabled
	}
	request.VersionUID = strings.ToUpper(strings.TrimSpace(request.VersionUID))
	if request.ClusterID == 0 || request.ActorID == 0 || !capabilityCatalogAdminUIDPattern.MatchString(request.VersionUID) {
		return CapabilityCatalogPackageVersionStatusPayload{}, ErrCapabilityCatalogAdminInvalid
	}
	if strings.TrimSpace(request.IfMatch) == "" {
		return CapabilityCatalogPackageVersionStatusPayload{}, ErrCapabilityCatalogAdminETagRequired
	}
	if _, err := capability.QuoteETag(request.IfMatch); err != nil {
		return CapabilityCatalogPackageVersionStatusPayload{}, ErrCapabilityCatalogAdminInvalidETag
	}
	resolved, err := service.store.GetPackageVersionTarget(ctx, request.VersionUID)
	if err != nil {
		return CapabilityCatalogPackageVersionStatusPayload{}, err
	}
	allowed, gateErr := service.gate.AllowsPackageVersion(ctx, request.ClusterID, resolved.Repository.RepositoryKey, resolved.Repository.URL, resolved.Package.PackageKey)
	if gateErr != nil {
		return CapabilityCatalogPackageVersionStatusPayload{}, fmt.Errorf("evaluate catalog version kind allowlist: %w", gateErr)
	}
	if !allowed {
		return CapabilityCatalogPackageVersionStatusPayload{}, ErrCapabilityCatalogAdminDisabled
	}
	security, err := service.resolveSecurity(ctx, request.ClusterID, request.ActorID)
	if err != nil {
		return CapabilityCatalogPackageVersionStatusPayload{}, err
	}
	if err := service.authorizer.Authorize(ctx, security.Actor, security.Executor, action, capability.AuthorizationScope{ClusterUID: security.ClusterUID}, nil); err != nil {
		return CapabilityCatalogPackageVersionStatusPayload{}, err
	}
	now := service.now().UTC().Truncate(time.Millisecond)
	eventType := "PackageVersionBlocked"
	if target == model.PackageLifecycleStatusActive {
		eventType = "PackageVersionUnblocked"
	}
	outbox, err := service.newCatalogOutbox(resolved.Version.UID, eventType, request.CapabilityCatalogAdminMutationRequest, map[string]any{"packageKey": resolved.Package.PackageKey, "repositoryKey": resolved.Repository.RepositoryKey, "version": resolved.Version.Version, "targetStatus": target}, now)
	if err != nil {
		return CapabilityCatalogPackageVersionStatusPayload{}, err
	}
	updated, err := service.store.UpdatePackageVersionStatus(ctx, capabilityCatalogVersionStatusCommand{
		VersionUID: request.VersionUID, ExpectedETag: request.IfMatch,
		ExpectedRepositoryKey: resolved.Repository.RepositoryKey, ExpectedRepositoryURL: resolved.Repository.URL,
		ExpectedPackageKey: resolved.Package.PackageKey, TargetStatus: target, UpdatedAt: now, Outbox: outbox,
	})
	if err != nil {
		return CapabilityCatalogPackageVersionStatusPayload{}, err
	}
	return projectCapabilityCatalogPackageVersionStatus(updated), nil
}

func (service *CapabilityCatalogAdminService) requireRepositoryGate(ctx context.Context, clusterID uint64, repositoryKey, repositoryURL string) error {
	allowed, err := service.gate.AllowsRepository(ctx, clusterID, repositoryKey, repositoryURL)
	if err != nil {
		return fmt.Errorf("evaluate catalog repository kind allowlist: %w", err)
	}
	if !allowed {
		return ErrCapabilityCatalogAdminDisabled
	}
	return nil
}

func (service *CapabilityCatalogAdminService) resolveSecurity(ctx context.Context, clusterID, actorID uint64) (CapabilityCatalogAdminSecurityContext, error) {
	security, err := service.security.ResolveCatalogAdminSecurity(ctx, clusterID, actorID)
	if err != nil {
		return CapabilityCatalogAdminSecurityContext{}, err
	}
	if strings.TrimSpace(security.Actor.UID) == "" || strings.TrimSpace(security.Actor.TenantUID) == "" || strings.TrimSpace(security.Executor.Ref) == "" || strings.TrimSpace(security.Executor.CredentialVersion) == "" || strings.TrimSpace(security.ClusterUID) == "" {
		return CapabilityCatalogAdminSecurityContext{}, errors.New("catalog administration security context is incomplete")
	}
	return security, nil
}

func (service *CapabilityCatalogAdminService) authorizeRepository(ctx context.Context, security CapabilityCatalogAdminSecurityContext, refs ...*capability.CanonicalSecretRef) error {
	accesses := make([]capability.KubernetesAccess, 0, len(refs))
	for _, ref := range refs {
		if ref != nil && ref.Provider == capability.SecretProviderKubernetes {
			accesses = append(accesses, capability.KubernetesAccess{Group: "", Resource: "secrets", Verb: "get", Namespace: ref.Namespace, Name: ref.Name})
		}
	}
	return service.authorizer.Authorize(ctx, security.Actor, security.Executor, capability.ActionRepositorySync, capability.AuthorizationScope{ClusterUID: security.ClusterUID}, accesses)
}

func (service *CapabilityCatalogAdminService) newCatalogOutbox(aggregateUID, eventType string, request CapabilityCatalogAdminMutationRequest, payload map[string]any, now time.Time) (model.AuditOutbox, error) {
	uid, err := service.newUID()
	if err != nil {
		return model.AuditOutbox{}, err
	}
	requestID := strings.TrimSpace(request.RequestID)
	if !capabilityCatalogAdminRequestPattern.MatchString(requestID) {
		requestID = "catalog-" + uid
	}
	actorName := strings.TrimSpace(request.ActorName)
	if actorName == "" {
		actorName = strconv.FormatUint(request.ActorID, 10)
	}
	if len(actorName) > 160 {
		actorName = actorName[:160]
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return model.AuditOutbox{}, err
	}
	traceID := normalizeCapabilityCatalogTraceID(request.TraceID)
	return model.AuditOutbox{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: uid}, AggregateType: "catalog", AggregateUID: aggregateUID,
		EventType: eventType, PayloadRedactedJSON: string(encoded), RequestID: requestID, TraceID: traceID,
		ActorID: request.ActorID, ActorName: actorName, DedupeKey: "catalog:" + aggregateUID + ":" + eventType + ":" + uid,
		DeliveryStatus: "Pending", AvailableAt: now,
		CapabilityV2Timestamps: model.CapabilityV2Timestamps{CreatedAt: now, UpdatedAt: now},
	}, nil
}

func normalizeCapabilityRepositoryCreateInput(input CapabilityRepositoryCreateInput, security CapabilityCatalogAdminSecurityContext) (CapabilityRepositoryCreateInput, *capability.CanonicalSecretRef, *capability.CanonicalSecretRef, string, error) {
	input.RepositoryKey = normalizeCapabilityCatalogAdminKey(input.RepositoryKey)
	input.DisplayName = strings.TrimSpace(input.DisplayName)
	if !capabilityCatalogAdminKeyPattern.MatchString(input.RepositoryKey) || input.DisplayName == "" || len(input.DisplayName) > 160 {
		return input, nil, nil, "", ErrCapabilityCatalogAdminInvalid
	}
	normalizedURL, err := normalizeCapabilityRepositoryURL(input.RepositoryType, input.URL)
	if err != nil {
		return input, nil, nil, "", err
	}
	input.URL = normalizedURL
	authRef, err := parseCapabilityCatalogSecretRef(input.AuthSecretRef, security)
	if err != nil {
		return input, nil, nil, "", err
	}
	caRef, err := parseCapabilityCatalogSecretRef(input.CASecretRef, security)
	if err != nil {
		return input, nil, nil, "", err
	}
	policy, policyJSON, err := normalizeCapabilityRepositoryTrustPolicy(input.RepositoryType, input.TrustPolicy)
	if err != nil {
		return input, nil, nil, "", err
	}
	input.TrustPolicy = &policy
	if input.Enabled == nil {
		enabled := true
		input.Enabled = &enabled
	}
	return input, authRef, caRef, policyJSON, nil
}

func normalizeCapabilityRepositoryPatchInput(input CapabilityRepositoryPatchInput, current model.Repository, security CapabilityCatalogAdminSecurityContext) (map[string]any, string, *capability.CanonicalSecretRef, *capability.CanonicalSecretRef, error) {
	if input.AuthSecretRef != nil && input.ClearAuthSecretRef || input.CASecretRef != nil && input.ClearCASecretRef {
		return nil, "", nil, nil, ErrCapabilityCatalogAdminInvalid
	}
	updates := map[string]any{}
	prospectiveURL := current.URL
	if input.DisplayName != nil {
		value := strings.TrimSpace(*input.DisplayName)
		if value == "" || len(value) > 160 {
			return nil, "", nil, nil, ErrCapabilityCatalogAdminInvalid
		}
		updates["display_name"] = value
	}
	if input.URL != nil {
		value, err := normalizeCapabilityRepositoryURL(current.RepositoryType, *input.URL)
		if err != nil {
			return nil, "", nil, nil, err
		}
		updates["url"], prospectiveURL = value, value
	}
	var authRef, caRef *capability.CanonicalSecretRef
	var err error
	if input.AuthSecretRef != nil {
		authRef, err = parseCapabilityCatalogSecretRef(input.AuthSecretRef, security)
		if err != nil {
			return nil, "", nil, nil, err
		}
		updates["auth_secret_ref"] = authRef.String()
	} else if input.ClearAuthSecretRef {
		updates["auth_secret_ref"] = nil
	}
	if input.CASecretRef != nil {
		caRef, err = parseCapabilityCatalogSecretRef(input.CASecretRef, security)
		if err != nil {
			return nil, "", nil, nil, err
		}
		updates["ca_secret_ref"] = caRef.String()
	} else if input.ClearCASecretRef {
		updates["ca_secret_ref"] = nil
	}
	if input.TrustPolicy != nil {
		_, encoded, err := normalizeCapabilityRepositoryTrustPolicy(current.RepositoryType, input.TrustPolicy)
		if err != nil {
			return nil, "", nil, nil, err
		}
		updates["trust_policy_json"] = encoded
	}
	if input.Enabled != nil {
		updates["enabled"] = *input.Enabled
	}
	if len(updates) == 0 {
		return nil, "", nil, nil, ErrCapabilityCatalogAdminInvalid
	}
	return updates, prospectiveURL, authRef, caRef, nil
}

func normalizeCapabilityRepositoryURL(repositoryType model.RepositoryType, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 1000 {
		return "", ErrCapabilityCatalogAdminInvalid
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.User != nil || parsed.Fragment != "" || parsed.RawQuery != "" || parsed.Host == "" || parsed.Path == "" && repositoryType == model.RepositoryTypeHelmOCI {
		return "", ErrCapabilityCatalogAdminInvalid
	}
	switch repositoryType {
	case model.RepositoryTypeHelmHTTP:
		if parsed.Scheme != "https" {
			return "", ErrCapabilityCatalogAdminInvalid
		}
	case model.RepositoryTypeHelmOCI:
		if parsed.Scheme != "oci" {
			return "", ErrCapabilityCatalogAdminInvalid
		}
	default:
		return "", ErrCapabilityCatalogAdminInvalid
	}
	host := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
	if host == "" || strings.Contains(host, "..") {
		return "", ErrCapabilityCatalogAdminInvalid
	}
	if ip := net.ParseIP(host); ip != nil && (ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified()) {
		return "", ErrCapabilityCatalogAdminInvalid
	}
	parsed.Host = strings.ToLower(parsed.Host)
	parsed.Path = strings.TrimSuffix(parsed.Path, "/")
	if parsed.Path == "" && repositoryType == model.RepositoryTypeHelmHTTP {
		parsed.Path = "/"
	}
	return parsed.String(), nil
}

func normalizeCapabilityRepositoryTrustPolicy(repositoryType model.RepositoryType, input *CapabilityRepositoryTrustPolicy) (CapabilityRepositoryTrustPolicy, string, error) {
	if input == nil {
		return CapabilityRepositoryTrustPolicy{}, "", ErrCapabilityCatalogAdminInvalid
	}
	policy := *input
	policy.RequireDigest = true
	if repositoryType == model.RepositoryTypeHelmHTTP {
		policy.RequireProvenance = true
	} else if repositoryType == model.RepositoryTypeHelmOCI {
		policy.RequireOCISignature = true
	}
	if policy.MaximumCVSS != nil && (*policy.MaximumCVSS < 0 || *policy.MaximumCVSS > 10) {
		return CapabilityRepositoryTrustPolicy{}, "", ErrCapabilityCatalogAdminInvalid
	}
	identities := make([]string, 0, len(policy.AllowedSignerIdentities))
	seen := map[string]struct{}{}
	if len(policy.AllowedSignerIdentities) > 32 {
		return CapabilityRepositoryTrustPolicy{}, "", ErrCapabilityCatalogAdminInvalid
	}
	for _, identity := range policy.AllowedSignerIdentities {
		identity = strings.TrimSpace(identity)
		if !capabilityCatalogAdminIdentityPattern.MatchString(identity) || containsCapabilityCatalogSecretMaterial(identity) {
			return CapabilityRepositoryTrustPolicy{}, "", ErrCapabilityCatalogAdminInvalid
		}
		if _, duplicate := seen[identity]; duplicate {
			continue
		}
		seen[identity], identities = struct{}{}, append(identities, identity)
	}
	sort.Strings(identities)
	policy.AllowedSignerIdentities = identities
	encoded, err := json.Marshal(policy)
	if err != nil {
		return CapabilityRepositoryTrustPolicy{}, "", err
	}
	return policy, string(encoded), nil
}

func parseCapabilityCatalogSecretRef(raw *string, security CapabilityCatalogAdminSecurityContext) (*capability.CanonicalSecretRef, error) {
	if raw == nil {
		return nil, nil
	}
	value := strings.TrimSpace(*raw)
	if value == "" || value != *raw {
		return nil, ErrCapabilityCatalogAdminInvalid
	}
	ref, err := capability.ParseSecretRef(value)
	if err != nil || ref.String() != value {
		if containsCapabilityCatalogSecretMaterial(value) {
			return nil, ErrCapabilityCatalogAdminInlineSecret
		}
		return nil, ErrCapabilityCatalogAdminInvalid
	}
	scope := capability.SecretScope{TenantUID: security.Actor.TenantUID, ClusterUID: security.ClusterUID, Namespace: ref.Namespace}
	if err := ref.ValidateScope(scope); err != nil {
		return nil, ErrCapabilityCatalogAdminInvalid
	}
	return &ref, nil
}

func canonicalSecretRefString(ref *capability.CanonicalSecretRef) *string {
	if ref == nil {
		return nil
	}
	value := ref.String()
	return &value
}

func projectCapabilityCatalogRepository(repository model.Repository) (CapabilityCatalogRepositoryPayload, error) {
	var policy CapabilityRepositoryTrustPolicy
	decoder := json.NewDecoder(strings.NewReader(repository.TrustPolicyJSON))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&policy); err != nil {
		return CapabilityCatalogRepositoryPayload{}, ErrCapabilityV2ProjectionInvalid
	}
	return CapabilityCatalogRepositoryPayload{SchemaVersion: capability.SchemaVersion, Repository: CapabilityCatalogRepositoryView{
		ID: repository.UID, Key: repository.RepositoryKey, DisplayName: repository.DisplayName, Type: repository.RepositoryType,
		URL: repository.URL, AuthConfigured: repository.AuthSecretRef != nil, CAConfigured: repository.CASecretRef != nil,
		TrustPolicy: policy, Enabled: repository.Enabled, SyncStatus: repository.SyncStatus, SyncGeneration: repository.SyncGeneration,
		ETag: capability.ETag(repository.UID, repository.SyncGeneration, repository.UpdatedAt), UpdatedAt: capability.RFC3339(repository.UpdatedAt),
	}}, nil
}

func projectCapabilityCatalogPackageVersionStatus(target capabilityPackageVersionTarget) CapabilityCatalogPackageVersionStatusPayload {
	return CapabilityCatalogPackageVersionStatusPayload{SchemaVersion: capability.SchemaVersion, Version: CapabilityCatalogPackageVersionStatus{
		ID: target.Version.UID, PackageKey: target.Package.PackageKey, RepositoryKey: target.Repository.RepositoryKey,
		Version: target.Version.Version, ArtifactDigest: target.Version.ArtifactDigest, Status: target.Version.Status,
		ETag: capability.ETag(target.Version.UID, 0, target.Version.UpdatedAt), UpdatedAt: capability.RFC3339(target.Version.UpdatedAt),
	}}
}

func normalizeCapabilityCatalogAdminKey(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func normalizeCapabilitySecretPurpose(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func isCapabilitySecretPurpose(value string) bool {
	switch normalizeCapabilitySecretPurpose(value) {
	case "repository.auth", "repository.ca", "installation.object-storage", "integration.auth", "integration.ca":
		return true
	default:
		return false
	}
}

func validCapabilitySecretNamespace(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 63 || value[0] == '-' || value[len(value)-1] == '-' {
		return false
	}
	for _, character := range value {
		if (character >= 'a' && character <= 'z') || (character >= '0' && character <= '9') || character == '-' {
			continue
		}
		return false
	}
	return true
}

func containsCapabilityCatalogSecretMaterial(value string) bool {
	lower := strings.ToLower(value)
	for _, marker := range []string{"password", "passwd", "authorization", "bearer ", "privatekey", "private_key", "clientsecret", "client_secret", "token=", "secret="} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func normalizeCapabilityCatalogTraceID(value *string) *string {
	if value == nil {
		return nil
	}
	normalized := strings.TrimSpace(*value)
	if !capabilityCatalogAdminRequestPattern.MatchString(normalized) {
		return nil
	}
	return &normalized
}

func sortedMapKeys(values map[string]any) []string {
	result := make([]string, 0, len(values))
	for key := range values {
		if key != "updated_at" && key != "updated_by" {
			result = append(result, key)
		}
	}
	sort.Strings(result)
	return result
}

type gormCapabilityCatalogAdminStore struct{ db *gorm.DB }

func (store *gormCapabilityCatalogAdminStore) GetRepository(ctx context.Context, uid string) (model.Repository, error) {
	var repository model.Repository
	err := store.db.WithContext(ctx).Where("uid = ?", uid).First(&repository).Error
	return repository, err
}

func (store *gormCapabilityCatalogAdminStore) CreateRepository(ctx context.Context, command capabilityCatalogRepositoryCreateCommand) (model.Repository, error) {
	err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&command.Repository).Error; err != nil {
			if isCapabilityCatalogDuplicate(err) {
				return ErrCapabilityCatalogAdminAlreadyExists
			}
			return err
		}
		command.Outbox.AggregateUID = command.Repository.UID
		return tx.Create(&command.Outbox).Error
	})
	return command.Repository, err
}

func (store *gormCapabilityCatalogAdminStore) UpdateRepository(ctx context.Context, command capabilityCatalogRepositoryUpdateCommand) (model.Repository, error) {
	var result model.Repository
	err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("uid = ?", command.RepositoryUID).First(&result).Error; err != nil {
			return err
		}
		if result.RepositoryKey != command.ExpectedRepositoryKey || result.URL != command.ExpectedRepositoryURL || capability.ETag(result.UID, result.SyncGeneration, result.UpdatedAt) != command.ExpectedETag {
			return ErrCapabilityCatalogAdminETagMismatch
		}
		if result.SyncStatus == model.RepositorySyncStatusSyncing {
			return ErrCapabilityCatalogAdminRepositorySyncActive
		}
		if err := tx.Model(&model.Repository{}).Where("id = ?", result.ID).Updates(command.Updates).Error; err != nil {
			if isCapabilityCatalogDuplicate(err) {
				return ErrCapabilityCatalogAdminAlreadyExists
			}
			return err
		}
		if err := tx.Where("id = ?", result.ID).First(&result).Error; err != nil {
			return err
		}
		command.Outbox.AggregateUID = result.UID
		return tx.Create(&command.Outbox).Error
	})
	return result, err
}

func (store *gormCapabilityCatalogAdminStore) GetPackageVersionTarget(ctx context.Context, uid string) (capabilityPackageVersionTarget, error) {
	return getCapabilityPackageVersionTarget(store.db.WithContext(ctx), uid, false)
}

func (store *gormCapabilityCatalogAdminStore) UpdatePackageVersionStatus(ctx context.Context, command capabilityCatalogVersionStatusCommand) (capabilityPackageVersionTarget, error) {
	var result capabilityPackageVersionTarget
	err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		resolved, err := getCapabilityPackageVersionTarget(tx, command.VersionUID, true)
		if err != nil {
			return err
		}
		if resolved.Repository.RepositoryKey != command.ExpectedRepositoryKey || resolved.Repository.URL != command.ExpectedRepositoryURL || resolved.Package.PackageKey != command.ExpectedPackageKey || capability.ETag(resolved.Version.UID, 0, resolved.Version.UpdatedAt) != command.ExpectedETag {
			return ErrCapabilityCatalogAdminETagMismatch
		}
		if resolved.Version.Status == command.TargetStatus || command.TargetStatus == model.PackageLifecycleStatusActive && resolved.Version.Status != model.PackageLifecycleStatusBlocked {
			return ErrCapabilityCatalogAdminStateConflict
		}
		if err := tx.Model(&model.PackageVersion{}).Where("id = ?", resolved.Version.ID).Updates(map[string]any{"status": command.TargetStatus, "updated_at": command.UpdatedAt}).Error; err != nil {
			return err
		}
		resolved.Version.Status, resolved.Version.UpdatedAt = command.TargetStatus, command.UpdatedAt
		command.Outbox.AggregateUID = resolved.Version.UID
		if err := tx.Create(&command.Outbox).Error; err != nil {
			return err
		}
		result = resolved
		return nil
	})
	return result, err
}

func getCapabilityPackageVersionTarget(db *gorm.DB, uid string, lock bool) (capabilityPackageVersionTarget, error) {
	var result capabilityPackageVersionTarget
	query := db
	if lock {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	if err := query.Where("uid = ?", uid).First(&result.Version).Error; err != nil {
		return result, err
	}
	if err := query.Where("id = ?", result.Version.PackageID).First(&result.Package).Error; err != nil {
		return result, err
	}
	if err := query.Where("id = ?", result.Package.RepositoryID).First(&result.Repository).Error; err != nil {
		return result, err
	}
	return result, nil
}

func isCapabilityCatalogDuplicate(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "duplicate entry") || strings.Contains(lower, "unique constraint") || strings.Contains(lower, "unique violation")
}
