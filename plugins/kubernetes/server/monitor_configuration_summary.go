package server

import (
	"context"
	"errors"
	"strings"

	"github.com/gin-gonic/gin"
)

// Called only after the overview handler has authorized the target resource.
// This summary exposes no management URL, credentials or connection settings.
func (h *AddonHandler) monitoringConfigurationSummary(ctx context.Context, clusterID, userID uint, resourceType string) gin.H {
	result := gin.H{"configured": false, "scopeStatus": "unconfigured", "grafanaSupported": false}
	binding, err := h.loadPrometheusBinding(ctx, clusterID)
	if err != nil {
		result["scopeStatus"], result["reasonCode"], result["message"] = "error", "PROMETHEUS_CONFIG_READ_FAILED", "暂时无法读取历史数据源状态"
	} else if binding != nil && binding.Bound {
		result["configured"] = true
		result["scopeStatus"] = "ready"
		if err := validatePrometheusScope(binding.Scope, binding.ClusterLabel, binding.ClusterValue); err != nil {
			var scopeErr *prometheusScopeError
			errors.As(err, &scopeErr)
			result["scopeStatus"] = "scope_invalid"
			if scopeErr.Code == "PROMETHEUS_SCOPE_UNCONFIRMED" {
				result["scopeStatus"] = "scope_unconfirmed"
			}
			result["reasonCode"], result["message"] = scopeErr.Code, scopeErr.Message
		}
	}
	// The external-link endpoint has a cluster-wide product permission gate.
	if h.checkWorkbenchAccess != nil && h.checkWorkbenchAccess(ctx, clusterID, userID) == nil {
		cfg, _, err := h.loadGrafanaAddonConfig(ctx, clusterID)
		if err == nil && cfg.Bound && cfg.OpenMode == grafanaOpenModeExternalLink {
			mapping := cfg.DashboardMappings[resourceType]
			_, urlErr := normalizeGrafanaExternalURL(cfg.ExternalURL)
			result["grafanaSupported"] = urlErr == nil && strings.TrimSpace(mapping.UID) != "" && strings.TrimSpace(mapping.Slug) != ""
		}
	}
	return result
}
