// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	k8sservice "github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

func TestCapabilityCatalogProjectionFeedsV2AndAddonV1FromOneDomainRead(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	observedAt := capability.RFC3339(now.Add(-time.Minute))
	expiresAt := now.Add(5 * time.Minute)
	version := "1.0.0"
	reader := &sharedCapabilityDomainReaderStub{
		installations: []capability.InstallationSummary{{
			ID: "01KSHAREDINSTALLATION000001", PackageKey: "opshub-logging",
			Namespace: "observability", ReleaseName: "opshub-logging",
			LifecycleStatus: capability.LifecycleInstalled, Health: capability.HealthHealthy,
			Sync: capability.SyncSynced, Freshness: capability.FreshnessFresh, LastObservedAt: &observedAt,
			CurrentRevision: &capability.RevisionSummary{PackageVersion: capability.PackageVersionSummary{Version: version}},
			UpdatedAt:       observedAt,
		}},
		integrations: []capability.IntegrationBinding{
			{IntegrationKey: "prometheus", DisplayName: "Prometheus", BindingStatus: "Bound", Health: capability.HealthHealthy, Freshness: capability.FreshnessFresh, LastObservedAt: &observedAt},
			{IntegrationKey: "loki", DisplayName: "Loki", BindingStatus: "Bound", Health: capability.HealthHealthy, Freshness: capability.FreshnessFresh, LastObservedAt: &observedAt},
		},
		packages: []k8sservice.PackageSummary{{
			PackageKey: "opshub-logging", DisplayName: "OpsHub 日志套件",
			Status: capability.CatalogActive, Compatibility: capability.CompatibilityCompatible,
		}},
		components: []model.ComponentObservation{
			{
				ClusterID: 20, ComponentKey: "metrics-api", Source: "Detector", PresenceStatus: "Present",
				HealthStatus: string(capability.HealthHealthy), ObservedAt: &now, ExpiresAt: &expiresAt,
				CapabilityV2Timestamps: model.CapabilityV2Timestamps{UpdatedAt: now},
			},
			{
				ClusterID: 20, ComponentKey: "alloy", Source: "Managed", PresenceStatus: "Present",
				HealthStatus: string(capability.HealthHealthy), Version: &version, ObservedAt: &now, ExpiresAt: &expiresAt,
				CapabilityV2Timestamps: model.CapabilityV2Timestamps{UpdatedAt: now},
			},
		},
	}
	handler := &AddonHandler{capabilityData: reader}
	snapshot := sharedCapabilityBaseSnapshot(now)

	projection, err := handler.projectCapabilityCatalogSnapshot(context.Background(), 20, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if reader.componentCalls != 1 || reader.installationCalls != 1 || reader.integrationCalls != 1 || reader.packageCalls != 1 {
		t.Fatalf("domain projection was not batched once: components=%d installations=%d integrations=%d packages=%d",
			reader.componentCalls, reader.installationCalls, reader.integrationCalls, reader.packageCalls)
	}

	logging, ok := projectedCapabilityByKey(projection.items, "logging")
	if !ok || logging.InstallationCount != 1 || logging.ManagementMode != "Mixed" ||
		logging.Health != capability.HealthHealthy || logging.Freshness != capability.FreshnessFresh {
		t.Fatalf("capability-v2 logging projection = %#v", logging)
	}
	if len(projection.packagesByCapability["logging"]) != 1 {
		t.Fatalf("capability-v2 package projection = %#v", projection.packagesByCapability)
	}

	legacy, err := adaptCapabilityProjectionToLegacyAddons(projection)
	if err != nil {
		t.Fatal(err)
	}
	loggingAddon := projectedLegacyAddonByKey(t, legacy, addonKeyLogging)
	if !loggingAddon.Configured || loggingAddon.Status != "OpsHubManagedReady" ||
		loggingAddon.Mode != addonModeComposed || loggingAddon.Namespace != "observability" ||
		loggingAddon.Version != version || !loggingAddon.Summary.ManagedByOpsHub ||
		loggingAddon.Health != "Healthy" || loggingAddon.Freshness != "Fresh" {
		t.Fatalf("addon-v1 logging adapter = %#v", loggingAddon)
	}
	metricsAddon := projectedLegacyAddonByKey(t, legacy, addonKeyMetricsAPI)
	if !metricsAddon.Configured || metricsAddon.Status != addonStatusReady || metricsAddon.Health != "Healthy" {
		t.Fatalf("addon-v1 component adapter = %#v", metricsAddon)
	}
	monitoringAddon := projectedLegacyAddonByKey(t, legacy, addonKeyMonitoring)
	if !monitoringAddon.Configured || monitoringAddon.Status != addonStatusReady || monitoringAddon.Health != "Healthy" {
		t.Fatalf("addon-v1 aggregate did not reflect persisted component state = %#v", monitoringAddon)
	}
	prometheusAddon := projectedLegacyAddonByKey(t, legacy, addonKeyPrometheusDatasource)
	if !prometheusAddon.Configured || prometheusAddon.Status != addonStatusBound || prometheusAddon.Health != "Healthy" {
		t.Fatalf("addon-v1 integration adapter = %#v", prometheusAddon)
	}
	for _, item := range legacy {
		for _, action := range p0LegacyWriteActions {
			if item.Actions[action] {
				t.Fatalf("addon-v1 adapter opened write action %s on %s: %#v", action, item.Key, item.Actions)
			}
		}
		if !reflect.DeepEqual(item.AllowedActions, enabledAddonActions(item.Actions)) {
			t.Fatalf("addon-v1 allowedActions diverged for %s: %#v / %#v", item.Key, item.AllowedActions, item.Actions)
		}
	}
	if snapshot.Addons[4].Status != addonStatusNotConfigured || snapshot.Addons[4].Summary.ManagedByOpsHub {
		t.Fatal("legacy adapter mutated the shared base snapshot")
	}
}

func TestCapabilityCatalogProjectionFailsClosedWhenDomainCannotBeRead(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	snapshot := sharedCapabilityBaseSnapshot(now)
	tests := []struct {
		name   string
		reader capabilityDomainReader
	}{
		{name: "missing reader", reader: nil},
		{name: "component read", reader: &sharedCapabilityDomainReaderStub{failAt: "components"}},
		{name: "installation read", reader: &sharedCapabilityDomainReaderStub{failAt: "installations"}},
		{name: "integration read", reader: &sharedCapabilityDomainReaderStub{failAt: "integrations"}},
		{name: "package read", reader: &sharedCapabilityDomainReaderStub{failAt: "packages"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handler := &AddonHandler{capabilityData: test.reader}
			projection, err := handler.projectCapabilityCatalogSnapshot(context.Background(), 20, snapshot)
			if err == nil {
				t.Fatalf("domain failure was returned as an unconfigured projection: %#v", projection.items)
			}
			if test.reader == nil && !errors.Is(err, errCapabilityDomainProjectionUnavailable) {
				t.Fatalf("missing reader error = %v", err)
			}
		})
	}
}

func TestAddonV1AdapterRejectsIncompleteSharedProjection(t *testing.T) {
	projection := capabilityCatalogProjection{snapshot: sharedCapabilityBaseSnapshot(time.Now().UTC())}
	if _, err := adaptCapabilityProjectionToLegacyAddons(projection); !errors.Is(err, errCapabilityLegacyProjectionInvalid) {
		t.Fatalf("incomplete projection was adapted as not configured: %v", err)
	}
}

func sharedCapabilityBaseSnapshot(now time.Time) addonCatalogSnapshot {
	actions := func() map[string]bool {
		return map[string]bool{"detect": true, "open": true, "install": true, "upgrade": true, "uninstall": true}
	}
	items := []addonItem{
		{Key: addonKeyMonitoring, Name: addonNameMonitoring, Status: addonStatusNotConfigured, Health: "Unknown", Freshness: "Unknown", Actions: actions()},
		{Key: addonKeyMetricsAPI, Name: addonNameMetricsAPI, Status: addonStatusNotConfigured, Health: "Unknown", Freshness: "Unknown", Actions: actions()},
		{Key: addonKeyPrometheusDatasource, Name: addonNamePrometheusDatasource, Status: addonStatusUnbound, Health: "Unknown", Freshness: "Unknown", Actions: actions()},
		{Key: addonKeyGrafana, Name: addonNameGrafana, Status: addonStatusUnbound, Health: "Unknown", Freshness: "Unknown", Actions: actions()},
		{Key: addonKeyLogging, Name: addonNameLogging, Status: addonStatusNotConfigured, Health: "Unknown", Freshness: "Unknown", Actions: actions()},
		{Key: addonKeyTrafficGateway, Name: addonNameTrafficGateway, Status: addonStatusNotConfigured, Health: "Unknown", Freshness: "Unknown", Actions: actions()},
	}
	for index := range items {
		items[index] = enrichAddonCatalogItem(items[index], now)
	}
	return addonCatalogSnapshot{Addons: items, ObservedAt: now}
}

func projectedCapabilityByKey(items []capability.CatalogItem, key string) (capability.CatalogItem, bool) {
	for _, item := range items {
		if item.Key == key {
			return item, true
		}
	}
	return capability.CatalogItem{}, false
}

func projectedLegacyAddonByKey(t *testing.T, items []addonItem, key string) addonItem {
	t.Helper()
	for _, item := range items {
		if item.Key == key {
			return item
		}
	}
	t.Fatalf("legacy addon %s is missing", key)
	return addonItem{}
}

type sharedCapabilityDomainReaderStub struct {
	failAt        string
	installations []capability.InstallationSummary
	integrations  []capability.IntegrationBinding
	packages      []k8sservice.PackageSummary
	components    []model.ComponentObservation

	installationCalls int
	integrationCalls  int
	packageCalls      int
	componentCalls    int
}

func (reader *sharedCapabilityDomainReaderStub) ListInstallations(
	_ context.Context,
	_ uint64,
	query capability.ListQuery,
) (capability.PagedInstallationPayload, error) {
	reader.installationCalls++
	if reader.failAt == "installations" {
		return capability.PagedInstallationPayload{}, errors.New("installation domain unavailable")
	}
	return capability.PagedInstallationPayload{Items: reader.installations, Page: query.Page, PageSize: query.PageSize, Total: int64(len(reader.installations))}, nil
}

func (reader *sharedCapabilityDomainReaderStub) ListIntegrations(
	_ context.Context,
	_ uint64,
	query capability.ListQuery,
) (capability.PagedIntegrationPayload, error) {
	reader.integrationCalls++
	if reader.failAt == "integrations" {
		return capability.PagedIntegrationPayload{}, errors.New("integration domain unavailable")
	}
	return capability.PagedIntegrationPayload{Items: reader.integrations, Page: query.Page, PageSize: query.PageSize, Total: int64(len(reader.integrations))}, nil
}

func (reader *sharedCapabilityDomainReaderStub) ListPackages(
	_ context.Context,
	query capability.ListQuery,
) (k8sservice.PagedPackagePayload, error) {
	reader.packageCalls++
	if reader.failAt == "packages" {
		return k8sservice.PagedPackagePayload{}, errors.New("package domain unavailable")
	}
	return k8sservice.PagedPackagePayload{Items: reader.packages, Page: query.Page, PageSize: query.PageSize, Total: int64(len(reader.packages))}, nil
}

func (reader *sharedCapabilityDomainReaderStub) ListComponentObservations(
	context.Context,
	uint64,
) ([]model.ComponentObservation, error) {
	reader.componentCalls++
	if reader.failAt == "components" {
		return nil, errors.New("component domain unavailable")
	}
	return reader.components, nil
}
