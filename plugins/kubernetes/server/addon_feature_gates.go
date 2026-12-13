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
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/pkg/response"
)

const (
	envKubernetesCapabilityCenterUIEnabled          = "OPSHUB_K8S_CAPABILITY_CENTER_UI_ENABLED"
	envKubernetesGrafanaBackendProxyEnabled         = "OPSHUB_K8S_GRAFANA_BACKEND_PROXY_ENABLED"
	envKubernetesNewInstallationEngineEnabled       = "OPSHUB_K8S_NEW_INSTALLATION_ENGINE_ENABLED"
	envKubernetesManagedMonitoringNewInstallEnabled = "OPSHUB_K8S_MANAGED_MONITORING_NEW_INSTALL_ENABLED"
	envKubernetesManagedLoggingNewInstallEnabled    = "OPSHUB_K8S_MANAGED_LOGGING_NEW_INSTALL_ENABLED"
	envKubernetesTrafficGatewayNewInstallEnabled    = "OPSHUB_K8S_TRAFFIC_GATEWAY_MANAGED_NEW_INSTALL_ENABLED"
	envKubernetesLegacyAddonMaintenanceEnabled      = "OPSHUB_K8S_LEGACY_ADDON_MAINTENANCE_ENABLED"
)

type addonFeatureGates struct {
	CapabilityCenterUI bool
	GrafanaProxy       bool
	LegacyMaintenance  bool
}

func loadAddonFeatureGates() addonFeatureGates {
	legacyMaintenanceRequested := parseAddonGateAtStartup(envKubernetesLegacyAddonMaintenanceEnabled)
	if legacyMaintenanceRequested {
		log.Printf("kubernetes addon feature gate %s requested, but P0 emergency uninstall hardening is incomplete; forcing disabled", envKubernetesLegacyAddonMaintenanceEnabled)
	}
	proxyRequested := parseAddonGateAtStartup(envKubernetesGrafanaBackendProxyEnabled)
	if proxyRequested {
		log.Printf("kubernetes addon feature gate %s requested, but the legacy proxy is not safe to expose; forcing disabled", envKubernetesGrafanaBackendProxyEnabled)
	}
	return addonFeatureGates{
		// P1 is a read-only replacement for the legacy catalog and is safe to
		// enable by default. Operators can still explicitly set the gate to false
		// as an emergency UI rollback; malformed values never enable it.
		CapabilityCenterUI: parseAddonGateAtStartupWithDefault(envKubernetesCapabilityCenterUIEnabled, true),
		GrafanaProxy:       false,
		LegacyMaintenance:  false,
	}
}

func parseAddonGateAtStartupWithDefault(key string, defaultEnabled bool) bool {
	value, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(value) == "" {
		return defaultEnabled
	}
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes", "y", "on", "enabled":
		return true
	case "0", "false", "no", "n", "off", "disabled":
		return false
	default:
		log.Printf("kubernetes addon feature gate %s has invalid value; forcing disabled", key)
		return false
	}
}

func parseAddonGateAtStartup(key string) bool {
	return parseAddonGateAtStartupWithDefault(key, false)
}

// addonGateEnabled is intentionally fail-closed. A missing, empty, or malformed
// value never enables a Kubernetes mutation or proxy endpoint.
func addonGateEnabled(key string) bool {
	value, ok := os.LookupEnv(key)
	if !ok {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes", "y", "on", "enabled":
		return true
	default:
		return false
	}
}

func capabilityCenterUIEnabled() bool {
	return parseAddonGateAtStartupWithDefault(envKubernetesCapabilityCenterUIEnabled, true)
}

func grafanaBackendProxyEnabled() bool {
	return false
}

func newInstallationEngineEnabled() bool {
	return false
}

func managedMonitoringNewInstallEnabled() bool {
	// P0 never connects an environment switch to a legacy installer. These
	// variables are reserved for the persistent operation engine introduced later.
	return false
}

func managedLoggingNewInstallEnabled() bool {
	return false
}

func trafficGatewayManagedNewInstallEnabled() bool {
	return false
}

func legacyAddonMaintenanceEnabled() bool {
	return false
}

func addonFeatureDisabled(reason string) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.JSON(http.StatusNotFound, response.Response{
			Code:      http.StatusNotFound,
			Message:   reason,
			Timestamp: time.Now().Unix(),
			Data: gin.H{"error": gin.H{
				"code":    "FEATURE_DISABLED",
				"message": reason,
			}},
		})
	}
}

func rejectP0ManagedAddonMutation(c *gin.Context) bool {
	addonFeatureDisabled("旧套件托管写入口已关闭，请使用只读状态与导出能力")(c)
	c.Abort()
	return true
}
