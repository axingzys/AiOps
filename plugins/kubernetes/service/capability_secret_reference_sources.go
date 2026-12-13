// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"sort"
	"strings"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/metadata"
)

const (
	CapabilitySecretReferenceEnabledLabel       = "capability.opshub.io/secret-reference"
	CapabilitySecretReferencePurposesAnnotation = "capability.opshub.io/secret-reference-purposes"
)

var capabilitySecretMetadataResource = schema.GroupVersionResource{Group: "", Version: "v1", Resource: "secrets"}

// CompositeCapabilitySecretReferenceSource fails closed if any configured
// source fails. A partial list could make an operator select an unintended
// provider, so partial success is deliberately not returned.
type CompositeCapabilitySecretReferenceSource []CapabilitySecretReferenceSource

func (sources CompositeCapabilitySecretReferenceSource) ListSecretReferenceMetadata(ctx context.Context, request CapabilitySecretReferenceSourceRequest) ([]CapabilitySecretReferenceSourceRecord, error) {
	result := []CapabilitySecretReferenceSourceRecord{}
	for _, source := range sources {
		if source == nil {
			return nil, ErrCapabilitySecretReferenceOptionsUnavailable
		}
		items, err := source.ListSecretReferenceMetadata(ctx, request)
		if err != nil {
			return nil, err
		}
		if len(result)+len(items) > maximumCapabilitySecretReferenceRecords {
			return nil, ErrCapabilitySecretReferenceOptionsUnavailable
		}
		result = append(result, items...)
	}
	return result, nil
}

type CapabilityKubernetesSecretMetadataResolver interface {
	ResolveKubernetesSecretMetadata(context.Context, uint64, capability.ExecutorIdentity) (metadata.Interface, error)
}

// KubernetesCapabilitySecretReferenceSource uses the metadata client, not the
// typed Secret client. The API server therefore never returns data/stringData
// to this process while options are being listed.
type KubernetesCapabilitySecretReferenceSource struct {
	Resolver CapabilityKubernetesSecretMetadataResolver
}

func (source KubernetesCapabilitySecretReferenceSource) ListSecretReferenceMetadata(ctx context.Context, request CapabilitySecretReferenceSourceRequest) ([]CapabilitySecretReferenceSourceRecord, error) {
	if !capabilitySecretProvidersContain(request.Providers, capability.SecretProviderKubernetes) {
		return []CapabilitySecretReferenceSourceRecord{}, nil
	}
	if source.Resolver == nil || request.ClusterID == 0 || strings.TrimSpace(request.ClusterUID) == "" || !validCapabilitySecretNamespace(request.Namespace) || !isCapabilitySecretPurpose(request.Purpose) {
		return nil, ErrCapabilitySecretReferenceOptionsUnavailable
	}
	client, err := source.Resolver.ResolveKubernetesSecretMetadata(ctx, request.ClusterID, request.Executor)
	if err != nil || client == nil {
		return nil, ErrCapabilitySecretReferenceOptionsUnavailable
	}
	resource := client.Resource(capabilitySecretMetadataResource).Namespace(request.Namespace)
	result := []CapabilitySecretReferenceSourceRecord{}
	continuation := ""
	for page := 0; page < 20; page++ {
		items, err := resource.List(ctx, metav1.ListOptions{
			LabelSelector: CapabilitySecretReferenceEnabledLabel + "=true", Limit: 100, Continue: continuation,
		})
		if err != nil || items == nil {
			return nil, ErrCapabilitySecretReferenceOptionsUnavailable
		}
		for _, item := range items.Items {
			if item.Name == "" || item.Namespace != request.Namespace || item.ResourceVersion == "" {
				return nil, ErrCapabilitySecretReferenceOptionsUnavailable
			}
			purposes := parseCapabilitySecretPurposes(item.Annotations[CapabilitySecretReferencePurposesAnnotation])
			if !capabilitySecretPurposesContain(purposes, request.Purpose) {
				continue
			}
			result = append(result, CapabilitySecretReferenceSourceRecord{
				Reference: capability.CanonicalSecretRef{Provider: capability.SecretProviderKubernetes, ClusterUID: request.ClusterUID, Namespace: request.Namespace, Name: item.Name, ResourceVersion: item.ResourceVersion},
				Purposes:  purposes, HistoricalVersionResolvable: false,
			})
			if len(result) > maximumCapabilitySecretReferenceRecords {
				return nil, ErrCapabilitySecretReferenceOptionsUnavailable
			}
		}
		continuation = items.Continue
		if continuation == "" {
			return result, nil
		}
	}
	return nil, ErrCapabilitySecretReferenceOptionsUnavailable
}

type CapabilityOpsHubSecretVersionMetadata struct {
	TenantUID                   string
	SecretUID                   string
	Version                     string
	Purposes                    []string
	HistoricalVersionResolvable bool
}

type CapabilityOpsHubSecretMetadataLister interface {
	ListOpsHubSecretVersionMetadata(context.Context, capability.ActorIdentity, string, int) ([]CapabilityOpsHubSecretVersionMetadata, error)
}

type OpsHubCapabilitySecretReferenceSource struct {
	Lister CapabilityOpsHubSecretMetadataLister
}

func (source OpsHubCapabilitySecretReferenceSource) ListSecretReferenceMetadata(ctx context.Context, request CapabilitySecretReferenceSourceRequest) ([]CapabilitySecretReferenceSourceRecord, error) {
	if !capabilitySecretProvidersContain(request.Providers, capability.SecretProviderOpsHub) {
		return []CapabilitySecretReferenceSourceRecord{}, nil
	}
	if source.Lister == nil || request.Actor.UID == "" || request.Actor.TenantUID == "" || !isCapabilitySecretPurpose(request.Purpose) {
		return nil, ErrCapabilitySecretReferenceOptionsUnavailable
	}
	items, err := source.Lister.ListOpsHubSecretVersionMetadata(ctx, request.Actor, request.Purpose, maximumCapabilitySecretReferenceRecords+1)
	if err != nil || len(items) > maximumCapabilitySecretReferenceRecords {
		return nil, ErrCapabilitySecretReferenceOptionsUnavailable
	}
	result := make([]CapabilitySecretReferenceSourceRecord, 0, len(items))
	for _, item := range items {
		if item.TenantUID != request.Actor.TenantUID || item.SecretUID == "" || item.Version == "" {
			return nil, ErrCapabilitySecretReferenceOptionsUnavailable
		}
		purposes := normalizeCapabilitySecretPurposes(item.Purposes)
		if !capabilitySecretPurposesContain(purposes, request.Purpose) {
			continue
		}
		result = append(result, CapabilitySecretReferenceSourceRecord{
			Reference: capability.CanonicalSecretRef{Provider: capability.SecretProviderOpsHub, TenantUID: item.TenantUID, SecretUID: item.SecretUID, Version: item.Version},
			Purposes:  purposes, HistoricalVersionResolvable: item.HistoricalVersionResolvable,
		})
	}
	return result, nil
}

func parseCapabilitySecretPurposes(raw string) []string {
	if strings.TrimSpace(raw) == "" || len(raw) > 512 {
		return []string{}
	}
	return normalizeCapabilitySecretPurposes(strings.Split(raw, ","))
}

func normalizeCapabilitySecretPurposes(values []string) []string {
	set := map[string]struct{}{}
	for _, value := range values {
		value = normalizeCapabilitySecretPurpose(value)
		if isCapabilitySecretPurpose(value) {
			set[value] = struct{}{}
		}
	}
	result := make([]string, 0, len(set))
	for value := range set {
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}

var _ CapabilitySecretReferenceSource = CompositeCapabilitySecretReferenceSource{}
var _ CapabilitySecretReferenceSource = KubernetesCapabilitySecretReferenceSource{}
var _ CapabilitySecretReferenceSource = OpsHubCapabilitySecretReferenceSource{}
