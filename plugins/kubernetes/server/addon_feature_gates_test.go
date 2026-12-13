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
	"os"
	"testing"
)

func TestParseAddonGateAtStartupFailClosed(t *testing.T) {
	const key = "OPSHUB_K8S_TEST_STARTUP_FEATURE_GATE"

	for _, value := range []string{"1", "true", "TRUE", " yes ", "y", "on", "enabled"} {
		t.Run("enabled_"+value, func(t *testing.T) {
			t.Setenv(key, value)
			if !parseAddonGateAtStartup(key) {
				t.Fatalf("valid truthy feature-gate value %q was disabled", value)
			}
		})
	}

	for _, value := range []string{"0", "false", "FALSE", " no ", "n", "off", "disabled", "", "definitely", "2", "true-ish"} {
		t.Run("disabled_"+value, func(t *testing.T) {
			t.Setenv(key, value)
			if parseAddonGateAtStartup(key) {
				t.Fatalf("false or invalid feature-gate value %q must fail closed", value)
			}
		})
	}

	p0UnsetEnvForTest(t, key)
	if parseAddonGateAtStartup(key) {
		t.Fatal("missing startup feature gate must fail closed")
	}
}

func TestAddonGateEnabledInvalidValuesFailClosed(t *testing.T) {
	const key = "OPSHUB_K8S_TEST_DYNAMIC_FEATURE_GATE"

	for _, value := range []string{"", " ", "definitely", "2", "null", "true-ish", "enabled=false"} {
		t.Run(value, func(t *testing.T) {
			t.Setenv(key, value)
			if addonGateEnabled(key) {
				t.Fatalf("invalid dynamic feature-gate value %q must fail closed", value)
			}
		})
	}

	p0UnsetEnvForTest(t, key)
	if addonGateEnabled(key) {
		t.Fatal("missing dynamic feature gate must fail closed")
	}
}

func TestLoadAddonFeatureGatesRejectsInvalidValues(t *testing.T) {
	t.Setenv(envKubernetesCapabilityCenterUIEnabled, "typo")
	t.Setenv(envKubernetesGrafanaBackendProxyEnabled, "2")
	t.Setenv(envKubernetesLegacyAddonMaintenanceEnabled, "enabled=false")

	gates := loadAddonFeatureGates()
	if gates.CapabilityCenterUI || gates.GrafanaProxy || gates.LegacyMaintenance {
		t.Fatalf("invalid startup gate values must all fail closed: %#v", gates)
	}
}

func TestCapabilityCenterReadOnlyUIGateDefaultsOnAndCanRollBack(t *testing.T) {
	p0UnsetEnvForTest(t, envKubernetesCapabilityCenterUIEnabled)
	if !loadAddonFeatureGates().CapabilityCenterUI {
		t.Fatal("P1 read-only capability center must be enabled when the gate is unset")
	}

	t.Setenv(envKubernetesCapabilityCenterUIEnabled, "false")
	if loadAddonFeatureGates().CapabilityCenterUI {
		t.Fatal("an explicit false must roll the P1 UI back to the legacy-safe shell")
	}

	t.Setenv(envKubernetesCapabilityCenterUIEnabled, "not-a-boolean")
	if loadAddonFeatureGates().CapabilityCenterUI {
		t.Fatal("a malformed P1 UI gate must not enable the capability-center shell")
	}
}

func TestP0ManagedInstallGatesCannotBeEnabledByEnvironment(t *testing.T) {
	t.Setenv(envKubernetesNewInstallationEngineEnabled, "true")
	t.Setenv(envKubernetesManagedMonitoringNewInstallEnabled, "true")
	t.Setenv(envKubernetesManagedLoggingNewInstallEnabled, "true")
	t.Setenv(envKubernetesTrafficGatewayNewInstallEnabled, "true")
	t.Setenv(envKubernetesGrafanaBackendProxyEnabled, "true")
	t.Setenv(envKubernetesLegacyAddonMaintenanceEnabled, "true")

	if newInstallationEngineEnabled() {
		t.Fatal("P0 installation engine must remain disabled")
	}
	if managedMonitoringNewInstallEnabled() {
		t.Fatal("P0 monitoring installer must remain disabled")
	}
	if managedLoggingNewInstallEnabled() {
		t.Fatal("P0 logging installer must remain disabled")
	}
	if trafficGatewayManagedNewInstallEnabled() {
		t.Fatal("P0 traffic-gateway installer must remain disabled")
	}
	if grafanaBackendProxyEnabled() {
		t.Fatal("P0 Grafana backend proxy must remain disabled")
	}
	if legacyAddonMaintenanceEnabled() {
		t.Fatal("P0 emergency maintenance must remain disabled until hardening is complete")
	}
}

func p0UnsetEnvForTest(t *testing.T, key string) {
	t.Helper()
	previous, existed := os.LookupEnv(key)
	if err := os.Unsetenv(key); err != nil {
		t.Fatalf("unset %s: %v", key, err)
	}
	t.Cleanup(func() {
		if existed {
			if err := os.Setenv(key, previous); err != nil {
				t.Errorf("restore %s: %v", key, err)
			}
			return
		}
		if err := os.Unsetenv(key); err != nil {
			t.Errorf("clear %s: %v", key, err)
		}
	})
}
