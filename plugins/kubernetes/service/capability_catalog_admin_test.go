// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
)

const (
	catalogAdminTestRepositoryUID = "01ARZ3NDEKTSV4RRFFQ69G5FAV"
	catalogAdminTestVersionUID    = "01ARZ3NDEKTSV4RRFFQ69G5FAW"
	catalogAdminTestOutboxUID     = "01ARZ3NDEKTSV4RRFFQ69G5FAX"
	catalogAdminTestRepositoryURL = "oci://registry.kind.test/opshub"
)

type capabilityCatalogAdminStoreStub struct {
	repository     model.Repository
	target         capabilityPackageVersionTarget
	createCommand  *capabilityCatalogRepositoryCreateCommand
	updateCommand  *capabilityCatalogRepositoryUpdateCommand
	statusCommands []capabilityCatalogVersionStatusCommand
}

func (stub *capabilityCatalogAdminStoreStub) GetRepository(_ context.Context, uid string) (model.Repository, error) {
	if stub.repository.UID != uid {
		return model.Repository{}, gorm.ErrRecordNotFound
	}
	return cloneCatalogRepository(stub.repository), nil
}

func (stub *capabilityCatalogAdminStoreStub) CreateRepository(_ context.Context, command capabilityCatalogRepositoryCreateCommand) (model.Repository, error) {
	copy := command
	stub.createCommand = &copy
	if stub.repository.UID != "" {
		return model.Repository{}, ErrCapabilityCatalogAdminAlreadyExists
	}
	command.Repository.ID = 1
	stub.repository = cloneCatalogRepository(command.Repository)
	return cloneCatalogRepository(stub.repository), nil
}

func (stub *capabilityCatalogAdminStoreStub) UpdateRepository(_ context.Context, command capabilityCatalogRepositoryUpdateCommand) (model.Repository, error) {
	copy := command
	copy.Updates = cloneCatalogUpdateMap(command.Updates)
	stub.updateCommand = &copy
	if stub.repository.UID != command.RepositoryUID {
		return model.Repository{}, gorm.ErrRecordNotFound
	}
	if capability.ETag(stub.repository.UID, stub.repository.SyncGeneration, stub.repository.UpdatedAt) != command.ExpectedETag {
		return model.Repository{}, ErrCapabilityCatalogAdminETagMismatch
	}
	if value, exists := command.Updates["display_name"]; exists {
		stub.repository.DisplayName = value.(string)
	}
	if value, exists := command.Updates["url"]; exists {
		stub.repository.URL = value.(string)
	}
	if value, exists := command.Updates["auth_secret_ref"]; exists {
		if value == nil {
			stub.repository.AuthSecretRef = nil
		} else {
			text := value.(string)
			stub.repository.AuthSecretRef = &text
		}
	}
	if value, exists := command.Updates["ca_secret_ref"]; exists {
		if value == nil {
			stub.repository.CASecretRef = nil
		} else {
			text := value.(string)
			stub.repository.CASecretRef = &text
		}
	}
	if value, exists := command.Updates["trust_policy_json"]; exists {
		stub.repository.TrustPolicyJSON = value.(string)
	}
	if value, exists := command.Updates["enabled"]; exists {
		stub.repository.Enabled = value.(bool)
	}
	stub.repository.UpdatedBy = command.Updates["updated_by"].(uint64)
	stub.repository.UpdatedAt = command.UpdatedAt
	return cloneCatalogRepository(stub.repository), nil
}

func (stub *capabilityCatalogAdminStoreStub) GetPackageVersionTarget(_ context.Context, uid string) (capabilityPackageVersionTarget, error) {
	if stub.target.Version.UID != uid {
		return capabilityPackageVersionTarget{}, gorm.ErrRecordNotFound
	}
	return stub.target, nil
}

func (stub *capabilityCatalogAdminStoreStub) UpdatePackageVersionStatus(_ context.Context, command capabilityCatalogVersionStatusCommand) (capabilityPackageVersionTarget, error) {
	stub.statusCommands = append(stub.statusCommands, command)
	if stub.target.Version.UID != command.VersionUID {
		return capabilityPackageVersionTarget{}, gorm.ErrRecordNotFound
	}
	if capability.ETag(stub.target.Version.UID, 0, stub.target.Version.UpdatedAt) != command.ExpectedETag {
		return capabilityPackageVersionTarget{}, ErrCapabilityCatalogAdminETagMismatch
	}
	if stub.target.Version.Status == command.TargetStatus || command.TargetStatus == model.PackageLifecycleStatusActive && stub.target.Version.Status != model.PackageLifecycleStatusBlocked {
		return capabilityPackageVersionTarget{}, ErrCapabilityCatalogAdminStateConflict
	}
	stub.target.Version.Status = command.TargetStatus
	stub.target.Version.UpdatedAt = command.UpdatedAt
	return stub.target, nil
}

type capabilityCatalogAdminSecurityResolverStub struct {
	result CapabilityCatalogAdminSecurityContext
	calls  int
}

func (stub *capabilityCatalogAdminSecurityResolverStub) ResolveCatalogAdminSecurity(_ context.Context, clusterID, actorID uint64) (CapabilityCatalogAdminSecurityContext, error) {
	stub.calls++
	if clusterID != 20 || actorID != 7 {
		return CapabilityCatalogAdminSecurityContext{}, errors.New("unexpected security scope")
	}
	return stub.result, nil
}

type capabilityCatalogAdminAuthorizationCall struct {
	action   capability.ActionName
	actor    capability.ActorIdentity
	executor capability.ExecutorIdentity
	scope    capability.AuthorizationScope
	accesses []capability.KubernetesAccess
}

type capabilityCatalogAdminAuthorizerStub struct {
	calls []capabilityCatalogAdminAuthorizationCall
	err   error
}

func (stub *capabilityCatalogAdminAuthorizerStub) Authorize(_ context.Context, actor capability.ActorIdentity, executor capability.ExecutorIdentity, action capability.ActionName, scope capability.AuthorizationScope, accesses []capability.KubernetesAccess) error {
	stub.calls = append(stub.calls, capabilityCatalogAdminAuthorizationCall{action: action, actor: actor, executor: executor, scope: scope, accesses: append([]capability.KubernetesAccess(nil), accesses...)})
	return stub.err
}

func TestCapabilityCatalogAdminFailsClosedForNilAndNonExactKindTargets(t *testing.T) {
	store := &capabilityCatalogAdminStoreStub{}
	security := catalogAdminTestSecurityResolver()
	authorizer := &capabilityCatalogAdminAuthorizerStub{}
	service, err := NewCapabilityCatalogAdminServiceWithStore(store, security, authorizer, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.CreateRepository(context.Background(), catalogAdminCreateRequest())
	if !errors.Is(err, ErrCapabilityCatalogAdminDisabled) || security.calls != 0 {
		t.Fatalf("nil gate error=%v security calls=%d", err, security.calls)
	}

	service.gate = NewStaticKindCapabilityCatalogAdminGate(CapabilityCatalogAdminTarget{ClusterID: 21, RepositoryKey: "internal-loki", RepositoryURL: catalogAdminTestRepositoryURL})
	_, err = service.CreateRepository(context.Background(), catalogAdminCreateRequest())
	if !errors.Is(err, ErrCapabilityCatalogAdminDisabled) || store.createCommand != nil {
		t.Fatalf("non-exact target reached store: error=%v command=%+v", err, store.createCommand)
	}
}

func TestCapabilityCatalogAdminCreatesRedactedRepositoryWithDualAuthorization(t *testing.T) {
	store := &capabilityCatalogAdminStoreStub{}
	security := catalogAdminTestSecurityResolver()
	authorizer := &capabilityCatalogAdminAuthorizerStub{}
	service := newCatalogAdminTestService(t, store, security, authorizer)
	secretRef := "k8s-secret://clusters/cluster-kind/namespaces/observability/secrets/repository-auth?resourceVersion=44"
	request := catalogAdminCreateRequest()
	request.Input.AuthSecretRef = &secretRef

	payload, err := service.CreateRepository(context.Background(), request)
	if err != nil {
		t.Fatalf("CreateRepository: %v", err)
	}
	if payload.SchemaVersion != capability.SchemaVersion || payload.Repository.ID != catalogAdminTestRepositoryUID || payload.Repository.ETag == "" || !payload.Repository.AuthConfigured {
		t.Fatalf("unexpected payload: %+v", payload)
	}
	if store.createCommand == nil || store.createCommand.Repository.AuthSecretRef == nil || *store.createCommand.Repository.AuthSecretRef != secretRef {
		t.Fatalf("canonical SecretRef not persisted: %+v", store.createCommand)
	}
	if !payload.Repository.TrustPolicy.RequireDigest || !payload.Repository.TrustPolicy.RequireOCISignature {
		t.Fatalf("secure OCI trust defaults not enforced: %+v", payload.Repository.TrustPolicy)
	}
	if len(authorizer.calls) != 1 || authorizer.calls[0].action != capability.ActionRepositorySync || authorizer.calls[0].executor.CredentialVersion != "cred-v7" || len(authorizer.calls[0].accesses) != 1 || authorizer.calls[0].accesses[0].Verb != "get" || authorizer.calls[0].accesses[0].Name != "repository-auth" {
		t.Fatalf("dual authorization did not bind executor SAR: %+v", authorizer.calls)
	}
	encoded, _ := json.Marshal(payload)
	for _, forbidden := range []string{secretRef, "repository-auth", "resourceVersion=44", "cred-v7"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("response leaked %q: %s", forbidden, encoded)
		}
	}
	if strings.Contains(store.createCommand.Outbox.PayloadRedactedJSON, "repository-auth") || strings.Contains(store.createCommand.Outbox.PayloadRedactedJSON, "resourceVersion") {
		t.Fatalf("outbox leaked SecretRef: %s", store.createCommand.Outbox.PayloadRedactedJSON)
	}
}

func TestCapabilityCatalogAdminUpdateUsesOpaqueCASAndExplicitSecretClear(t *testing.T) {
	now := catalogAdminTestNow().Add(-time.Minute)
	secret := "opshub-secret://tenants/tenant-a/secrets/repo-auth?version=7"
	store := &capabilityCatalogAdminStoreStub{repository: catalogAdminRepository(now, &secret)}
	service := newCatalogAdminTestService(t, store, catalogAdminTestSecurityResolver(), &capabilityCatalogAdminAuthorizerStub{})
	request := CapabilityRepositoryUpdateRequest{
		CapabilityCatalogAdminMutationRequest: catalogAdminMutationRequest(), RepositoryUID: catalogAdminTestRepositoryUID,
		Input: CapabilityRepositoryPatchInput{ClearAuthSecretRef: true},
	}
	request.IfMatch = capability.ETag(store.repository.UID, store.repository.SyncGeneration, store.repository.UpdatedAt)
	payload, err := service.UpdateRepository(context.Background(), request)
	if err != nil {
		t.Fatalf("UpdateRepository: %v", err)
	}
	if payload.Repository.AuthConfigured || store.updateCommand == nil || store.updateCommand.Updates["auth_secret_ref"] != nil || payload.Repository.ETag == request.IfMatch {
		t.Fatalf("clear/CAS result mismatch: payload=%+v command=%+v", payload, store.updateCommand)
	}

	request.IfMatch = "too-short"
	_, err = service.UpdateRepository(context.Background(), request)
	if !errors.Is(err, ErrCapabilityCatalogAdminInvalidETag) {
		t.Fatalf("invalid opaque token error=%v", err)
	}
	newURL := "oci://other.example.test/opshub"
	request.IfMatch = payload.Repository.ETag
	request.Input = CapabilityRepositoryPatchInput{URL: &newURL}
	_, err = service.UpdateRepository(context.Background(), request)
	if !errors.Is(err, ErrCapabilityCatalogAdminDisabled) {
		t.Fatalf("repoint outside exact URL allowlist error=%v", err)
	}
}

func TestCapabilityCatalogAdminBlockAndUnblockAreSeparateAuthorizedTransitions(t *testing.T) {
	now := catalogAdminTestNow().Add(-time.Minute)
	store := &capabilityCatalogAdminStoreStub{target: capabilityPackageVersionTarget{
		Version:    model.PackageVersion{CapabilityV2Identity: model.CapabilityV2Identity{ID: 3, UID: catalogAdminTestVersionUID}, PackageID: 2, Version: "0.2.0", ArtifactDigest: strings.Repeat("a", 64), Status: model.PackageLifecycleStatusActive, CapabilityV2Timestamps: model.CapabilityV2Timestamps{UpdatedAt: now}},
		Package:    model.Package{CapabilityV2Identity: model.CapabilityV2Identity{ID: 2}, RepositoryID: 1, PackageKey: "opshub-logging"},
		Repository: catalogAdminRepository(now, nil),
	}}
	authorizer := &capabilityCatalogAdminAuthorizerStub{}
	service := newCatalogAdminTestService(t, store, catalogAdminTestSecurityResolver(), authorizer)
	request := CapabilityPackageVersionStatusRequest{CapabilityCatalogAdminMutationRequest: catalogAdminMutationRequest(), VersionUID: catalogAdminTestVersionUID}
	request.IfMatch = capability.ETag(store.target.Version.UID, 0, store.target.Version.UpdatedAt)
	blocked, err := service.BlockPackageVersion(context.Background(), request)
	if err != nil || blocked.Version.Status != model.PackageLifecycleStatusBlocked {
		t.Fatalf("BlockPackageVersion payload=%+v error=%v", blocked, err)
	}
	request.IfMatch = blocked.Version.ETag
	unblocked, err := service.UnblockPackageVersion(context.Background(), request)
	if err != nil || unblocked.Version.Status != model.PackageLifecycleStatusActive {
		t.Fatalf("UnblockPackageVersion payload=%+v error=%v", unblocked, err)
	}
	if len(authorizer.calls) != 2 || authorizer.calls[0].action != capability.ActionPackageVersionBlock || authorizer.calls[1].action != capability.ActionPackageVersionUnblock {
		t.Fatalf("actions=%+v", authorizer.calls)
	}
	if len(store.statusCommands) != 2 || store.statusCommands[0].Outbox.EventType != "PackageVersionBlocked" || store.statusCommands[1].Outbox.EventType != "PackageVersionUnblocked" {
		t.Fatalf("status commands=%+v", store.statusCommands)
	}
}

func TestCapabilityCatalogAdminRejectsCrossScopeAndInlineSecretReferences(t *testing.T) {
	store := &capabilityCatalogAdminStoreStub{}
	authorizer := &capabilityCatalogAdminAuthorizerStub{}
	service := newCatalogAdminTestService(t, store, catalogAdminTestSecurityResolver(), authorizer)
	request := catalogAdminCreateRequest()
	value := "opshub-secret://tenants/other/secrets/repo?version=1"
	request.Input.AuthSecretRef = &value
	_, err := service.CreateRepository(context.Background(), request)
	if !errors.Is(err, ErrCapabilityCatalogAdminInvalid) || len(authorizer.calls) != 0 {
		t.Fatalf("cross-scope ref error=%v calls=%d", err, len(authorizer.calls))
	}
	value = "password=hunter2"
	request.Input.AuthSecretRef = &value
	_, err = service.CreateRepository(context.Background(), request)
	if !errors.Is(err, ErrCapabilityCatalogAdminInlineSecret) {
		t.Fatalf("inline secret error=%v", err)
	}
}

func newCatalogAdminTestService(t *testing.T, store capabilityCatalogAdminStore, security CapabilityCatalogAdminSecurityResolver, authorizer CapabilityCatalogAdminAuthorizer) *CapabilityCatalogAdminService {
	t.Helper()
	gate := NewStaticKindCapabilityCatalogAdminGate(
		CapabilityCatalogAdminTarget{ClusterID: 20, RepositoryKey: "internal-loki", RepositoryURL: catalogAdminTestRepositoryURL, PackageKey: "opshub-logging", SecretNamespace: "observability", SecretPurpose: "installation.object-storage"},
		CapabilityCatalogAdminTarget{ClusterID: 20, RepositoryKey: "internal-loki", RepositoryURL: catalogAdminTestRepositoryURL, SecretNamespace: "observability", SecretPurpose: "repository.auth"},
	)
	service, err := NewCapabilityCatalogAdminServiceWithStore(store, security, authorizer, gate)
	if err != nil {
		t.Fatal(err)
	}
	service.now = catalogAdminTestNow
	uids := []string{catalogAdminTestRepositoryUID, catalogAdminTestOutboxUID, "01ARZ3NDEKTSV4RRFFQ69G5FAY", "01ARZ3NDEKTSV4RRFFQ69G5FAZ"}
	index := 0
	service.newUID = func() (string, error) {
		value := uids[index%len(uids)]
		index++
		return value, nil
	}
	return service
}

func catalogAdminCreateRequest() CapabilityRepositoryCreateRequest {
	return CapabilityRepositoryCreateRequest{
		CapabilityCatalogAdminMutationRequest: catalogAdminMutationRequest(), IfNoneMatch: true,
		Input: CapabilityRepositoryCreateInput{RepositoryKey: "internal-loki", DisplayName: "Internal Loki", RepositoryType: model.RepositoryTypeHelmOCI, URL: catalogAdminTestRepositoryURL, TrustPolicy: &CapabilityRepositoryTrustPolicy{RequireSBOM: true, AllowedSignerIdentities: []string{"release@opshub.test"}}},
	}
}

func catalogAdminMutationRequest() CapabilityCatalogAdminMutationRequest {
	return CapabilityCatalogAdminMutationRequest{ClusterID: 20, ActorID: 7, ActorName: "catalog-admin", RequestID: "catalog-request-001"}
}

func catalogAdminTestSecurityResolver() *capabilityCatalogAdminSecurityResolverStub {
	return &capabilityCatalogAdminSecurityResolverStub{result: CapabilityCatalogAdminSecurityContext{
		Actor:    capability.ActorIdentity{UID: "actor-7", TenantUID: "tenant-a", Roles: []capability.ProductRole{capability.RoleCatalogAdmin}},
		Executor: capability.ExecutorIdentity{Ref: "serviceaccount:opshub-system:catalog-worker", CredentialVersion: "cred-v7"}, ClusterUID: "cluster-kind",
	}}
}

func catalogAdminTestNow() time.Time { return time.Date(2026, 9, 5, 11, 0, 0, 0, time.UTC) }

func catalogAdminRepository(updatedAt time.Time, secret *string) model.Repository {
	return model.Repository{
		CapabilityV2Identity: model.CapabilityV2Identity{ID: 1, UID: catalogAdminTestRepositoryUID}, RepositoryKey: "internal-loki", DisplayName: "Internal Loki",
		RepositoryType: model.RepositoryTypeHelmOCI, URL: catalogAdminTestRepositoryURL, AuthSecretRef: secret,
		TrustPolicyJSON: `{"requireDigest":true,"requireProvenance":false,"requireOciSignature":true,"requireSbom":true,"blockUnknownSeverity":true,"allowedSignerIdentities":["release@opshub.test"]}`,
		Enabled:         true, SyncStatus: model.RepositorySyncStatusReady, SyncGeneration: 3, CapabilityV2Timestamps: model.CapabilityV2Timestamps{CreatedAt: updatedAt.Add(-time.Hour), UpdatedAt: updatedAt},
	}
}

func cloneCatalogRepository(value model.Repository) model.Repository {
	copy := value
	if value.AuthSecretRef != nil {
		text := *value.AuthSecretRef
		copy.AuthSecretRef = &text
	}
	if value.CASecretRef != nil {
		text := *value.CASecretRef
		copy.CASecretRef = &text
	}
	return copy
}

func cloneCatalogUpdateMap(values map[string]any) map[string]any {
	result := make(map[string]any, len(values))
	for key, value := range values {
		result[key] = value
	}
	return result
}
