// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package server

import (
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	k8sservice "github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

func TestMergeCapabilityDomainProjectionAddsRuntimeAndCatalogData(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	observedAt := capability.RFC3339(now.Add(-time.Minute))
	version := "0.2.0"
	active := capability.OperationSummary{ID: "01JZZZZZZZZZZZZZZZZZZZZZZZ", Status: capability.OperationRunning}
	items := []capability.CatalogItem{{
		Key: "logging", ManagementMode: "None", Health: capability.HealthUnknown,
		Freshness: capability.FreshnessUnknown, Sync: capability.SyncUnknown,
		InstallationsPreview: []capability.InstallationPreview{}, ActiveOperationsPreview: []capability.OperationSummary{},
		ComponentSummaries: []capability.ComponentSummary{}, IntegrationSummaries: []capability.IntegrationSummary{},
	}}
	domain := capabilityDomainProjection{
		installations: []capability.InstallationSummary{{
			ID: "01JYYYYYYYYYYYYYYYYYYYYYYY", PackageKey: "opshub-logging", Namespace: "observability",
			ReleaseName: "opshub-logging", LifecycleStatus: capability.LifecycleInstalled,
			Health: capability.HealthHealthy, Sync: capability.SyncSynced,
			Freshness: capability.FreshnessFresh, LastObservedAt: &observedAt,
			CurrentRevision: &capability.RevisionSummary{PackageVersion: capability.PackageVersionSummary{Version: version}},
			ActiveOperation: &active, UpdatedAt: capability.RFC3339(now),
		}},
		integrations: []capability.IntegrationBinding{{
			IntegrationKey: "loki", DisplayName: "Loki", BindingStatus: "Bound",
			Health: capability.HealthHealthy, Freshness: capability.FreshnessFresh, LastObservedAt: &observedAt,
		}},
		packages: []k8sservice.PackageSummary{{
			PackageKey: "opshub-logging", DisplayName: "OpsHub 日志套件",
			Status: capability.CatalogActive, Compatibility: capability.CompatibilityCompatible,
		}},
	}

	got, available, err := mergeCapabilityDomainProjection(items, domain)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].InstallationCount != 1 || got[0].LifecycleSummary.Installed != 1 {
		t.Fatalf("installation projection = %#v", got)
	}
	if got[0].ActiveOperationCount != 1 || len(got[0].ActiveOperationsPreview) != 1 {
		t.Fatalf("operation preview = %#v", got[0].ActiveOperationsPreview)
	}
	if got[0].ManagementMode != "Mixed" || got[0].Health != capability.HealthHealthy || got[0].Sync != capability.SyncSynced {
		t.Fatalf("aggregate = mode:%s health:%s sync:%s", got[0].ManagementMode, got[0].Health, got[0].Sync)
	}
	if got[0].VersionSummary.Mode != "single" || len(got[0].VersionSummary.Versions) != 1 || got[0].VersionSummary.Versions[0] != version {
		t.Fatalf("version summary = %#v", got[0].VersionSummary)
	}
	if len(available["logging"]) != 1 || available["logging"][0].PackageKey != "opshub-logging" {
		t.Fatalf("available packages = %#v", available)
	}
}

func TestMergeCapabilityDomainProjectionReturnsEmptyPackageArrays(t *testing.T) {
	items := []capability.CatalogItem{
		{Key: "observability"},
		{Key: "logging"},
	}

	_, available, err := mergeCapabilityDomainProjection(items, capabilityDomainProjection{})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		packages, exists := available[item.Key]
		if !exists || packages == nil || len(packages) != 0 {
			t.Fatalf("available packages for %s must be a non-nil empty array: %#v", item.Key, packages)
		}
	}
}

func TestMergeCapabilityComponentsUsesPersistedFreshness(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	expires := now.Add(5 * time.Minute)
	errorCode := "OBSERVATION_FAILED"
	item := capability.CatalogItem{ComponentSummaries: []capability.ComponentSummary{{Key: "metrics-api", DisplayName: "Metrics API"}}}
	mergeCapabilityComponents(&item, []model.ComponentObservation{{
		ComponentKey: "metrics-api", Source: "LegacyImport", PresenceStatus: "Present",
		HealthStatus: string(capability.HealthHealthy), ObservedAt: &now, ExpiresAt: &expires,
		LastErrorCode: &errorCode, CapabilityV2Timestamps: model.CapabilityV2Timestamps{UpdatedAt: now},
	}})
	if len(item.ComponentSummaries) != 1 || item.ComponentSummaries[0].Health != capability.HealthHealthy || item.ComponentSummaries[0].Freshness != capability.FreshnessFresh {
		t.Fatalf("component projection = %#v", item.ComponentSummaries)
	}
	if len(item.Conditions) != 1 || item.Conditions[0].Reason != errorCode {
		t.Fatalf("conditions = %#v", item.Conditions)
	}
}
