package server

import (
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
)

func TestProjectCapabilityCatalogDoesNotReturnTraffic(t *testing.T) {
	now := time.Now().UTC()
	items := projectCapabilityCatalog(addonCatalogSnapshot{ObservedAt: now, Addons: []addonItem{
		{Key: addonKeyMetricsAPI, Name: "Metrics API", Configured: true, Health: "Healthy", Freshness: "Fresh", LastDetectedAt: now.Format(time.RFC3339)},
		{Key: addonKeyTrafficGateway, Name: "Traffic", Configured: true, Health: "Healthy", Freshness: "Fresh", LastDetectedAt: now.Format(time.RFC3339)},
	}})
	if len(items) != 2 || items[0].Key != "observability" || items[1].Key != "logging" {
		t.Fatalf("unexpected capability catalog: %#v", items)
	}
}

func TestProjectCapabilityCatalogStaleHealthyIsUnknown(t *testing.T) {
	now := time.Now().UTC().Add(-time.Hour)
	items := projectCapabilityCatalog(addonCatalogSnapshot{ObservedAt: time.Now(), Addons: []addonItem{
		{Key: addonKeyMetricsAPI, Name: "Metrics API", Configured: true, Health: "Healthy", Freshness: "Stale", LastDetectedAt: now.Format(time.RFC3339)},
	}})
	if items[0].Health != capability.HealthUnknown || items[0].Freshness != capability.FreshnessStale {
		t.Fatalf("stale health must fail closed: %#v", items[0])
	}
}

func TestProjectCapabilityCatalogNeverGrantsManagedWrite(t *testing.T) {
	items := projectCapabilityCatalog(addonCatalogSnapshot{ObservedAt: time.Now()})
	for _, item := range items {
		for _, action := range item.ActionEligibility {
			if action.Name != capability.ActionCapabilityOpen && action.State == capability.EligibilityAllowed {
				t.Fatalf("unexpected allowed write action: %#v", action)
			}
		}
	}
}
