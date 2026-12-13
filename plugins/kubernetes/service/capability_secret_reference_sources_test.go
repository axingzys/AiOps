// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/metadata"
	metadatafake "k8s.io/client-go/metadata/fake"
)

type capabilityKubernetesMetadataResolverStub struct {
	client   metadata.Interface
	executor capability.ExecutorIdentity
}

func (stub *capabilityKubernetesMetadataResolverStub) ResolveKubernetesSecretMetadata(_ context.Context, clusterID uint64, executor capability.ExecutorIdentity) (metadata.Interface, error) {
	if clusterID != 20 {
		return nil, ErrCapabilitySecretReferenceOptionsUnavailable
	}
	stub.executor = executor
	return stub.client, nil
}

type capabilityOpsHubMetadataListerStub struct {
	items []CapabilityOpsHubSecretVersionMetadata
	actor capability.ActorIdentity
}

func (stub *capabilityOpsHubMetadataListerStub) ListOpsHubSecretVersionMetadata(_ context.Context, actor capability.ActorIdentity, purpose string, limit int) ([]CapabilityOpsHubSecretVersionMetadata, error) {
	if purpose != "installation.object-storage" || limit != maximumCapabilitySecretReferenceRecords+1 {
		return nil, ErrCapabilitySecretReferenceOptionsUnavailable
	}
	stub.actor = actor
	return append([]CapabilityOpsHubSecretVersionMetadata(nil), stub.items...), nil
}

func TestKubernetesCapabilitySecretReferenceSourceUsesOptInMetadataOnly(t *testing.T) {
	scheme := runtime.NewScheme()
	metav1.AddMetaToScheme(scheme)
	eligible := &metav1.PartialObjectMetadata{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Secret"}, ObjectMeta: metav1.ObjectMeta{
		Namespace: "observability", Name: "loki-storage", ResourceVersion: "44",
		Labels:      map[string]string{CapabilitySecretReferenceEnabledLabel: "true"},
		Annotations: map[string]string{CapabilitySecretReferencePurposesAnnotation: "installation.object-storage, integration.auth"},
	}}
	notOptedIn := eligible.DeepCopy()
	notOptedIn.Name = "do-not-list"
	notOptedIn.Labels = nil
	client := metadatafake.NewSimpleMetadataClient(scheme, eligible, notOptedIn)
	resolver := &capabilityKubernetesMetadataResolverStub{client: client}
	source := KubernetesCapabilitySecretReferenceSource{Resolver: resolver}
	records, err := source.ListSecretReferenceMetadata(context.Background(), CapabilitySecretReferenceSourceRequest{
		ClusterID: 20, ClusterUID: "cluster-kind", Actor: capability.ActorIdentity{UID: "actor-7", TenantUID: "tenant-a"},
		Executor:  capability.ExecutorIdentity{Ref: "serviceaccount:opshub-system:catalog-worker", CredentialVersion: "cred-v7"},
		Namespace: "observability", Purpose: "installation.object-storage", Providers: []capability.SecretRefProvider{capability.SecretProviderKubernetes},
	})
	if err != nil {
		t.Fatalf("ListSecretReferenceMetadata: %v", err)
	}
	if len(records) != 1 || records[0].Reference.Name != "loki-storage" || records[0].Reference.ResourceVersion != "44" || records[0].HistoricalVersionResolvable {
		t.Fatalf("records=%+v", records)
	}
	if resolver.executor.CredentialVersion != "cred-v7" {
		t.Fatalf("executor identity was not pinned: %+v", resolver.executor)
	}
	actions := client.Actions()
	if len(actions) != 1 || actions[0].GetVerb() != "list" || actions[0].GetResource().Resource != "secrets" || actions[0].GetNamespace() != "observability" {
		t.Fatalf("metadata client actions=%+v", actions)
	}
}

func TestOpsHubCapabilitySecretReferenceSourceRejectsOtherTenant(t *testing.T) {
	lister := &capabilityOpsHubMetadataListerStub{items: []CapabilityOpsHubSecretVersionMetadata{{
		TenantUID: "other", SecretUID: "loki", Version: "7", Purposes: []string{"installation.object-storage"}, HistoricalVersionResolvable: true,
	}}}
	source := OpsHubCapabilitySecretReferenceSource{Lister: lister}
	_, err := source.ListSecretReferenceMetadata(context.Background(), CapabilitySecretReferenceSourceRequest{
		Actor: capability.ActorIdentity{UID: "actor-7", TenantUID: "tenant-a"}, Purpose: "installation.object-storage", Providers: []capability.SecretRefProvider{capability.SecretProviderOpsHub},
	})
	if err == nil {
		t.Fatal("cross-tenant source record must fail closed")
	}
}

func TestCompositeCapabilitySecretReferenceSourceDoesNotReturnPartialResults(t *testing.T) {
	good := &capabilitySecretReferenceSourceStub{records: []CapabilitySecretReferenceSourceRecord{{Reference: capability.CanonicalSecretRef{Provider: capability.SecretProviderOpsHub, TenantUID: "tenant-a", SecretUID: "loki", Version: "7"}}}}
	failed := &capabilitySecretReferenceSourceStub{err: ErrCapabilitySecretReferenceOptionsUnavailable}
	_, err := (CompositeCapabilitySecretReferenceSource{good, failed}).ListSecretReferenceMetadata(context.Background(), CapabilitySecretReferenceSourceRequest{})
	if err == nil {
		t.Fatal("composite source must reject partial metadata")
	}
}
