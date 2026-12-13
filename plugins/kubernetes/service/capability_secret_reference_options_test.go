// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
)

type capabilitySecretReferenceSourceStub struct {
	records []CapabilitySecretReferenceSourceRecord
	request CapabilitySecretReferenceSourceRequest
	calls   int
	err     error
}

func (stub *capabilitySecretReferenceSourceStub) ListSecretReferenceMetadata(_ context.Context, request CapabilitySecretReferenceSourceRequest) ([]CapabilitySecretReferenceSourceRecord, error) {
	stub.calls++
	stub.request = request
	return append([]CapabilitySecretReferenceSourceRecord(nil), stub.records...), stub.err
}

func TestCapabilitySecretReferenceOptionsAreScopedAuthorizedAndMetadataOnly(t *testing.T) {
	source := &capabilitySecretReferenceSourceStub{records: []CapabilitySecretReferenceSourceRecord{
		{Reference: capability.CanonicalSecretRef{Provider: capability.SecretProviderKubernetes, ClusterUID: "cluster-kind", Namespace: "observability", Name: "loki-storage", ResourceVersion: "44"}, Purposes: []string{"installation.object-storage"}, HistoricalVersionResolvable: true},
		{Reference: capability.CanonicalSecretRef{Provider: capability.SecretProviderOpsHub, TenantUID: "tenant-a", SecretUID: "loki-s3", Version: "7"}, Purposes: []string{"installation.object-storage"}, HistoricalVersionResolvable: true},
	}}
	authorizer := &capabilityCatalogAdminAuthorizerStub{}
	service := newSecretReferenceOptionsTestService(t, source, authorizer)
	query := capabilitySecretOptionsTestQuery()
	payload, err := service.List(context.Background(), query)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if payload.SchemaVersion != capability.SchemaVersion || len(payload.Items) != 2 || payload.NextCursor != nil {
		t.Fatalf("payload=%+v", payload)
	}
	if len(authorizer.calls) != 1 || authorizer.calls[0].action != capability.ActionInstallationInstall || authorizer.calls[0].executor.CredentialVersion != "cred-v7" || len(authorizer.calls[0].accesses) != 1 || authorizer.calls[0].accesses[0].Verb != "list" || authorizer.calls[0].accesses[0].Namespace != "observability" {
		t.Fatalf("authorization=%+v", authorizer.calls)
	}
	if source.request.ClusterUID != "cluster-kind" || source.request.Actor.TenantUID != "tenant-a" || source.request.Executor.Ref == "" {
		t.Fatalf("source request lost actor/executor scope: %+v", source.request)
	}
	var kubernetesOption, opshubOption CapabilitySecretReferenceOption
	for _, item := range payload.Items {
		switch item.Provider {
		case capability.SecretProviderKubernetes:
			kubernetesOption = item
		case capability.SecretProviderOpsHub:
			opshubOption = item
		}
	}
	if kubernetesOption.VersionMetadata.ResourceVersion == nil || *kubernetesOption.VersionMetadata.ResourceVersion != "44" || kubernetesOption.HistoricalVersionResolvable || kubernetesOption.Scope.Type != "clusterNamespace" {
		t.Fatalf("unexpected Kubernetes option: %+v", kubernetesOption)
	}
	if opshubOption.VersionMetadata.Version == nil || *opshubOption.VersionMetadata.Version != "7" || !opshubOption.HistoricalVersionResolvable || opshubOption.Scope.Type != "tenant" {
		t.Fatalf("unexpected OpsHub option: %+v", opshubOption)
	}
	encoded, _ := json.Marshal(payload)
	for _, forbidden := range []string{`"data":`, `"stringdata":`, "password", `"token":`, "cred-v7"} {
		if strings.Contains(strings.ToLower(string(encoded)), strings.ToLower(forbidden)) {
			t.Fatalf("metadata response contains forbidden marker %q: %s", forbidden, encoded)
		}
	}
}

func TestCapabilitySecretReferenceOptionsCursorIsQueryBound(t *testing.T) {
	source := &capabilitySecretReferenceSourceStub{records: []CapabilitySecretReferenceSourceRecord{
		{Reference: capability.CanonicalSecretRef{Provider: capability.SecretProviderOpsHub, TenantUID: "tenant-a", SecretUID: "alpha", Version: "1"}, Purposes: []string{"installation.object-storage"}},
		{Reference: capability.CanonicalSecretRef{Provider: capability.SecretProviderOpsHub, TenantUID: "tenant-a", SecretUID: "beta", Version: "2"}, Purposes: []string{"installation.object-storage"}},
	}}
	service := newSecretReferenceOptionsTestService(t, source, &capabilityCatalogAdminAuthorizerStub{})
	query := capabilitySecretOptionsTestQuery()
	query.Providers = []capability.SecretRefProvider{capability.SecretProviderOpsHub}
	query.PageSize = 1
	first, err := service.List(context.Background(), query)
	if err != nil || len(first.Items) != 1 || first.NextCursor == nil {
		t.Fatalf("first page=%+v error=%v", first, err)
	}
	query.Cursor = *first.NextCursor
	second, err := service.List(context.Background(), query)
	if err != nil || len(second.Items) != 1 || second.NextCursor != nil || first.Items[0].Reference == second.Items[0].Reference {
		t.Fatalf("second page=%+v error=%v", second, err)
	}
	query.Purpose = "integration.auth"
	_, err = service.List(context.Background(), query)
	if !errors.Is(err, ErrCapabilitySecretReferenceOptionsDisabled) {
		// A changed exact gate scope is denied before cursor parsing. This is
		// intentionally stronger than treating the cursor as a fresh query.
		t.Fatalf("changed scope error=%v", err)
	}
}

func TestCapabilitySecretReferenceOptionsRejectCrossScopeSourceAndUnknownProvider(t *testing.T) {
	source := &capabilitySecretReferenceSourceStub{records: []CapabilitySecretReferenceSourceRecord{{
		Reference: capability.CanonicalSecretRef{Provider: capability.SecretProviderKubernetes, ClusterUID: "real-cluster", Namespace: "observability", Name: "loki", ResourceVersion: "9"},
		Purposes:  []string{"installation.object-storage"},
	}}}
	service := newSecretReferenceOptionsTestService(t, source, &capabilityCatalogAdminAuthorizerStub{})
	_, err := service.List(context.Background(), capabilitySecretOptionsTestQuery())
	if !errors.Is(err, ErrCapabilitySecretReferenceOptionsUnavailable) {
		t.Fatalf("cross-scope source error=%v", err)
	}
	query := capabilitySecretOptionsTestQuery()
	query.Providers = []capability.SecretRefProvider{"vault"}
	_, err = service.List(context.Background(), query)
	if !errors.Is(err, ErrCapabilitySecretReferenceOptionsInvalid) {
		t.Fatalf("unknown provider error=%v", err)
	}
}

func TestCapabilitySecretReferenceOptionsFailClosedBeforeSource(t *testing.T) {
	source := &capabilitySecretReferenceSourceStub{}
	service, err := NewCapabilitySecretReferenceOptionsService(catalogAdminTestSecurityResolver(), &capabilityCatalogAdminAuthorizerStub{}, nil, source)
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.List(context.Background(), capabilitySecretOptionsTestQuery())
	if !errors.Is(err, ErrCapabilitySecretReferenceOptionsDisabled) || source.calls != 0 {
		t.Fatalf("nil gate error=%v source calls=%d", err, source.calls)
	}
}

func newSecretReferenceOptionsTestService(t *testing.T, source CapabilitySecretReferenceSource, authorizer CapabilityCatalogAdminAuthorizer) *CapabilitySecretReferenceOptionsService {
	t.Helper()
	gate := NewStaticKindCapabilityCatalogAdminGate(CapabilityCatalogAdminTarget{
		ClusterID: 20, RepositoryKey: "internal-loki", RepositoryURL: catalogAdminTestRepositoryURL, PackageKey: "opshub-logging",
		SecretNamespace: "observability", SecretPurpose: "installation.object-storage",
	})
	service, err := NewCapabilitySecretReferenceOptionsService(catalogAdminTestSecurityResolver(), authorizer, gate, source)
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func capabilitySecretOptionsTestQuery() CapabilitySecretReferenceOptionsQuery {
	return CapabilitySecretReferenceOptionsQuery{
		ClusterID: 20, ActorID: 7, RepositoryKey: "internal-loki", PackageKey: "opshub-logging", Namespace: "observability", Purpose: "installation.object-storage",
	}
}
