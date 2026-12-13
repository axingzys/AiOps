// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy of
// this software and associated documentation files (the "Software"), to deal in
// the Software without restriction, including without limitation the rights to
// use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of
// the Software, and to permit persons to whom the Software is furnished to do so,
// subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
// SOFTWARE.

package server

import (
	"reflect"
	"testing"
	"time"
)

var p0LegacyWriteActions = []string{
	"adopt",
	"install",
	"migrate",
	"repair",
	"rollback",
	"uninstall",
	"upgrade",
}

func TestAddonV1SchemaAndLegacyStatusWhitelist(t *testing.T) {
	if addonCatalogSchemaVersion != "addon-v1" {
		t.Fatalf("unexpected add-on catalog schema version: %q", addonCatalogSchemaVersion)
	}

	tests := []struct {
		status     string
		configured bool
		health     string
	}{
		{status: "Ready", configured: true, health: "Healthy"},
		{status: "Installed", configured: true, health: "Healthy"},
		{status: "ExternalBound", configured: true, health: "Healthy"},
		{status: "RealtimeOnly", configured: true, health: "Healthy"},
		{status: "Bound", configured: true, health: "Healthy"},
		{status: "OpsHubManagedReady", configured: true, health: "Healthy"},
		{status: "ExternalHealthy", configured: true, health: "Healthy"},
		{status: "Pending", configured: true, health: "Progressing"},
		{status: "Installing", configured: true, health: "Progressing"},
		{status: "Upgrading", configured: true, health: "Progressing"},
		{status: "Uninstalling", configured: true, health: "Progressing"},
		{status: "Degraded", configured: true, health: "Degraded"},
		{status: "Failed", configured: true, health: "Degraded"},
		{status: "Error", configured: true, health: "Degraded"},
		{status: "ExternalUnhealthy", configured: true, health: "Degraded"},
		{status: "ExternalBroken", configured: true, health: "Degraded"},
		{status: "OpsHubManagedDegraded", configured: true, health: "Degraded"},
		{status: "Disabled", configured: true, health: "Suspended"},
		{status: "NotConfigured", configured: false, health: "Unknown"},
		{status: "Unbound", configured: false, health: "Unknown"},
	}

	for _, tt := range tests {
		t.Run(tt.status, func(t *testing.T) {
			configured, health := normalizeLegacyAddonStatus(tt.status)
			if configured != tt.configured || health != tt.health {
				t.Fatalf("normalizeLegacyAddonStatus(%q) = (%t, %q), want (%t, %q)",
					tt.status, configured, health, tt.configured, tt.health)
			}
			if !isKnownLegacyAddonStatus(tt.status) {
				t.Fatalf("whitelisted status %q was not recognized", tt.status)
			}
		})
	}

	configured, health := normalizeLegacyAddonStatus("  rEaDy  ")
	if !configured || health != "Healthy" || !isKnownLegacyAddonStatus("  rEaDy  ") {
		t.Fatalf("status normalization must remain case-insensitive and trim whitespace")
	}
}

func TestEnrichAddonCatalogItemUnknownStatusFailsClosed(t *testing.T) {
	t.Setenv(envKubernetesLegacyAddonMaintenanceEnabled, "true")
	now := time.Date(2026, time.September, 4, 8, 0, 0, 0, time.UTC)

	got := enrichAddonCatalogItem(addonItem{
		Key:            addonKeyMonitoring,
		Status:         "FutureReady",
		LastDetectedAt: now.Format(time.RFC3339),
		Actions:        p0AllAddonActions(),
	}, now)

	if got.Configured || got.Health != "Unknown" {
		t.Fatalf("unknown status must not be treated as configured or healthy: %#v", got)
	}
	if got.Freshness != "Fresh" {
		t.Fatalf("freshness should be evaluated independently, got %q", got.Freshness)
	}
	p0AssertLegacyWritesDisabled(t, got.Actions)
	if want := []string{"detect", "open"}; !reflect.DeepEqual(got.AllowedActions, want) {
		t.Fatalf("allowed actions = %#v, want %#v", got.AllowedActions, want)
	}
	if len(got.Conditions) != 1 {
		t.Fatalf("unknown status should produce one condition, got %#v", got.Conditions)
	}
	condition := got.Conditions[0]
	if condition.Type != "LegacyStatusParsed" || condition.Status != "Unknown" || condition.Reason != "UNKNOWN_LEGACY_STATUS" {
		t.Fatalf("unexpected unknown-status condition: %#v", condition)
	}
}

func TestEnrichAddonCatalogItemStaleObservationFailsClosed(t *testing.T) {
	t.Setenv(envKubernetesLegacyAddonMaintenanceEnabled, "true")
	now := time.Date(2026, time.September, 4, 8, 0, 0, 0, time.UTC)

	got := enrichAddonCatalogItem(addonItem{
		Key:            addonKeyMonitoring,
		Status:         "Ready",
		LastDetectedAt: now.Add(-addonFreshnessWindow - time.Second).Format(time.RFC3339),
		Actions:        p0AllAddonActions(),
	}, now)

	if !got.Configured {
		t.Fatalf("a known configured status should remain configured, got %#v", got)
	}
	if got.Freshness != "Stale" || got.Health != "Unknown" {
		t.Fatalf("stale observation must force unknown health, got freshness=%q health=%q", got.Freshness, got.Health)
	}
	p0AssertLegacyWritesDisabled(t, got.Actions)
	if want := []string{"detect", "open"}; !reflect.DeepEqual(got.AllowedActions, want) {
		t.Fatalf("allowed actions = %#v, want %#v", got.AllowedActions, want)
	}
}

func TestUnknownObservationFreshnessFailsClosed(t *testing.T) {
	t.Setenv(envKubernetesLegacyAddonMaintenanceEnabled, "true")
	now := time.Date(2026, time.September, 4, 8, 0, 0, 0, time.UTC)
	tests := []struct {
		name           string
		lastDetectedAt string
	}{
		{name: "missing", lastDetectedAt: ""},
		{name: "malformed", lastDetectedAt: "not-a-timestamp"},
		{name: "implausibly future", lastDetectedAt: now.Add(time.Minute + time.Second).Format(time.RFC3339)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := enrichAddonCatalogItem(addonItem{
				Key:            addonKeyMonitoring,
				Status:         "Ready",
				LastDetectedAt: tt.lastDetectedAt,
				Actions:        p0AllAddonActions(),
			}, now)

			if got.Freshness != "Unknown" || got.Health != "Unknown" {
				t.Fatalf("unknown freshness must force unknown health, got freshness=%q health=%q", got.Freshness, got.Health)
			}
			p0AssertLegacyWritesDisabled(t, got.Actions)
		})
	}
}

func TestP0AddonActionsAreSortedAndLegacyWritesStayClosed(t *testing.T) {
	tests := []struct {
		name                  string
		legacyMaintenanceGate string
	}{
		{name: "maintenance disabled", legacyMaintenanceGate: "false"},
		{name: "maintenance enabled", legacyMaintenanceGate: "true"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(envKubernetesLegacyAddonMaintenanceEnabled, tt.legacyMaintenanceGate)
			t.Setenv(envKubernetesNewInstallationEngineEnabled, "true")
			t.Setenv(envKubernetesManagedMonitoringNewInstallEnabled, "true")
			t.Setenv(envKubernetesManagedLoggingNewInstallEnabled, "true")
			t.Setenv(envKubernetesTrafficGatewayNewInstallEnabled, "true")

			input := p0AllAddonActions()
			got := applyP0AddonActionGates(addonKeyMonitoring, input)

			for _, action := range p0LegacyWriteActions {
				if got[action] {
					t.Fatalf("legacy write action %q must remain closed in P0: %#v", action, got)
				}
				if !input[action] {
					t.Fatalf("applyP0AddonActionGates mutated its input for action %q", action)
				}
			}
			if !got["detect"] || !got["open"] {
				t.Fatalf("read-only actions must remain available: %#v", got)
			}

			wantActions := []string{"detect", "open"}
			if allowed := enabledAddonActions(got); !reflect.DeepEqual(allowed, wantActions) {
				t.Fatalf("enabledAddonActions() = %#v, want sorted %#v", allowed, wantActions)
			}
		})
	}
}

func TestMarkAddonObservationErrorFailsClosed(t *testing.T) {
	now := time.Date(2026, time.September, 4, 8, 0, 0, 0, time.UTC)
	got := markAddonObservationError(addonItem{
		Status:         "Ready",
		Configured:     true,
		Health:         "Healthy",
		Freshness:      "Fresh",
		LastDetectedAt: now.Format(time.RFC3339),
		Actions: map[string]bool{
			"detect":        true,
			"open":          true,
			"bind":          true,
			"unbind":        true,
			"configureDeps": true,
			"futureWrite":   true,
		},
	}, "DETECTION_FAILED", "detector unavailable", now)

	if got.Status != "Unknown" || got.Configured || got.Health != "Unknown" || got.Freshness != "Unknown" {
		t.Fatalf("observation error must fail closed: %#v", got)
	}
	p0AssertLegacyWritesDisabled(t, got.Actions)
	if want := []string{"detect", "open"}; !reflect.DeepEqual(got.AllowedActions, want) {
		t.Fatalf("allowed actions = %#v, want %#v", got.AllowedActions, want)
	}
	for _, action := range []string{"bind", "unbind", "configureDeps", "futureWrite"} {
		if got.Actions[action] {
			t.Fatalf("observation error must disable mutation %q: %#v", action, got.Actions)
		}
	}
	if len(got.Conditions) != 1 || got.Conditions[0].Type != "ObservationSucceeded" || got.Conditions[0].Status != "False" || got.Conditions[0].Reason != "DETECTION_FAILED" {
		t.Fatalf("unexpected observation-error condition: %#v", got.Conditions)
	}
}

func TestP0ActionGateUsesAllowlist(t *testing.T) {
	got := applyP0AddonActionGates(addonKeyGrafana, map[string]bool{
		"detect":        true,
		"bind":          true,
		"unbind":        true,
		"configureDeps": true,
		"futureWrite":   true,
	})
	if !got["detect"] || !got["bind"] || !got["unbind"] {
		t.Fatalf("expected explicit P0 actions to remain enabled: %#v", got)
	}
	if got["configureDeps"] || got["futureWrite"] {
		t.Fatalf("unknown or unapproved mutations must fail closed: %#v", got)
	}

	unknownKey := applyP0AddonActionGates("future-addon", map[string]bool{"detect": true, "bind": true})
	if !unknownKey["detect"] || unknownKey["bind"] {
		t.Fatalf("unknown addon keys may expose read-only actions only: %#v", unknownKey)
	}
}

func TestP1CatalogNormalizesMetricsMissingWithoutInventingUnknownStatus(t *testing.T) {
	now := time.Date(2026, time.September, 4, 8, 0, 0, 0, time.UTC)
	handler := &AddonHandler{}
	item := handler.metricsAPIAddonItem(metricsAPIAddonStatusData{Status: "Missing"}, now)
	got := enrichAddonCatalogItem(item, now)

	if got.Status != addonStatusNotConfigured || got.Configured || got.Health != "Unknown" || got.Freshness != "Fresh" {
		t.Fatalf("missing Metrics API must be a known unconfigured observation: %#v", got)
	}
	for _, condition := range got.Conditions {
		if condition.Reason == "UNKNOWN_LEGACY_STATUS" {
			t.Fatalf("server-generated detector state must not leak as an unknown addon-v1 status: %#v", got.Conditions)
		}
	}
}

func TestP1ConfiguredIntegrationsDoNotInventFreshObservations(t *testing.T) {
	now := time.Date(2026, time.September, 4, 8, 0, 0, 0, time.UTC)
	handler := &AddonHandler{}

	t.Run("Prometheus binding without successful probe", func(t *testing.T) {
		item := handler.prometheusDatasourceAddonItem(&prometheusBindingConfig{Bound: true}, now)
		got := enrichAddonCatalogItem(item, now)
		if !got.Configured || got.Freshness != "Unknown" || got.Health != "Unknown" || got.LastDetectedAt != "" {
			t.Fatalf("untested Prometheus binding must remain configured but unknown: %#v", got)
		}
	})

	t.Run("Grafana binding with stale probe", func(t *testing.T) {
		observedAt := now.Add(-addonFreshnessWindow - time.Second).Format(time.RFC3339)
		item := handler.grafanaAddonItem(grafanaAddonConfig{
			Bound:        true,
			LastTestedAt: observedAt,
			Health:       grafanaHealthStatus{Reachable: true},
		}, now)
		got := enrichAddonCatalogItem(item, now)
		if !got.Configured || got.Freshness != "Stale" || got.Health != "Unknown" || got.LastDetectedAt != observedAt {
			t.Fatalf("stale Grafana probe must not be refreshed by a catalog request: %#v", got)
		}
	})
}

func p0AllAddonActions() map[string]bool {
	actions := map[string]bool{
		"detect": true,
		"open":   true,
	}
	for _, action := range p0LegacyWriteActions {
		actions[action] = true
	}
	return actions
}

func p0AssertLegacyWritesDisabled(t *testing.T, actions map[string]bool) {
	t.Helper()
	for _, action := range p0LegacyWriteActions {
		if actions[action] {
			t.Errorf("legacy write action %q must be disabled: %#v", action, actions)
		}
	}
}
