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
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
)

type capabilityWorkbenchReadContextKey struct{}

const (
	addonCatalogSchemaVersion = "addon-v1"
	addonMetaSchemaVersion    = "capability-center-meta/v1"
	addonFreshnessWindow      = 10 * time.Minute
)

type addonCatalogMetadata struct {
	Category  string
	Kind      string
	Stability string
}

type addonCondition struct {
	Type             string `json:"type"`
	Status           string `json:"status"`
	Reason           string `json:"reason"`
	Message          string `json:"message"`
	LastTransitionAt string `json:"lastTransitionAt"`
}

var addonCatalogMetadataByKey = map[string]addonCatalogMetadata{
	addonKeyMonitoring:           {Category: "observability", Kind: "suite", Stability: "beta"},
	addonKeyMetricsAPI:           {Category: "observability", Kind: "component", Stability: "beta"},
	addonKeyPrometheusDatasource: {Category: "observability", Kind: "integration", Stability: "beta"},
	addonKeyGrafana:              {Category: "observability", Kind: "integration", Stability: "beta"},
	addonKeyLogging:              {Category: "logging", Kind: "suite", Stability: "beta"},
	addonKeyTrafficGateway:       {Category: "networking", Kind: "suite", Stability: "beta"},
}

var p0ReadOnlyAddonActions = map[string]struct{}{
	"detect":      {},
	"diagnostics": {},
	"export":      {},
	"history":     {},
	"inventory":   {},
	"open":        {},
	"query":       {},
	"status":      {},
	"test":        {},
}

var p0RetainedBindingAddonKeys = map[string]struct{}{
	addonKeyPrometheusDatasource: {},
	addonKeyGrafana:              {},
	addonKeyLogging:              {},
}

func enrichAddonCatalogItem(item addonItem, now time.Time) addonItem {
	metadata, ok := addonCatalogMetadataByKey[item.Key]
	if !ok {
		metadata = addonCatalogMetadata{Category: "other", Kind: "unknown", Stability: "experimental"}
	}
	item.Category = metadata.Category
	item.Kind = metadata.Kind
	item.Stability = metadata.Stability
	item.Configured, item.Health = normalizeLegacyAddonStatus(item.Status)
	item.Freshness = addonFreshness(item.LastDetectedAt, now)
	item.Actions = applyP0AddonActionGates(item.Key, item.Actions)

	if item.Health == "Unknown" && !isKnownLegacyAddonStatus(item.Status) {
		item.Conditions = append(item.Conditions, addonCondition{
			Type:             "LegacyStatusParsed",
			Status:           "Unknown",
			Reason:           "UNKNOWN_LEGACY_STATUS",
			Message:          "套件返回了当前版本无法识别的状态，写操作已禁用",
			LastTransitionAt: now.UTC().Format(time.RFC3339),
		})
		disableAddonMutationActions(item.Actions)
	}
	if item.Freshness != "Fresh" {
		item.Health = "Unknown"
		disableAddonMutationActions(item.Actions)
	}
	item.AllowedActions = enabledAddonActions(item.Actions)
	return item
}

func normalizeLegacyAddonStatus(status string) (bool, string) {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "ready", "installed", "externalbound", "realtimeonly", "bound", "opshubmanagedready", "externalhealthy":
		return true, "Healthy"
	case "pending", "installing", "upgrading", "uninstalling":
		return true, "Progressing"
	case "degraded", "failed", "error", "externalunhealthy", "externalbroken", "opshubmanageddegraded":
		return true, "Degraded"
	case "disabled":
		return true, "Suspended"
	case "notconfigured", "unbound":
		return false, "Unknown"
	default:
		return false, "Unknown"
	}
}

func isKnownLegacyAddonStatus(status string) bool {
	value := strings.ToLower(strings.TrimSpace(status))
	if value == "" {
		return false
	}
	known := map[string]struct{}{
		"ready": {}, "installed": {}, "externalbound": {}, "realtimeonly": {}, "bound": {},
		"opshubmanagedready": {}, "externalhealthy": {}, "pending": {}, "installing": {},
		"upgrading": {}, "uninstalling": {}, "degraded": {}, "failed": {}, "error": {},
		"externalunhealthy": {}, "externalbroken": {}, "opshubmanageddegraded": {}, "disabled": {},
		"notconfigured": {}, "unbound": {},
	}
	_, ok := known[value]
	return ok
}

func addonFreshness(lastDetectedAt string, now time.Time) string {
	if strings.TrimSpace(lastDetectedAt) == "" {
		return "Unknown"
	}
	detectedAt, err := time.Parse(time.RFC3339, lastDetectedAt)
	if err != nil {
		return "Unknown"
	}
	if now.IsZero() {
		now = time.Now()
	}
	if detectedAt.After(now.Add(time.Minute)) {
		return "Unknown"
	}
	if now.Sub(detectedAt) > addonFreshnessWindow {
		return "Stale"
	}
	return "Fresh"
}

func applyP0AddonActionGates(key string, actions map[string]bool) map[string]bool {
	result := make(map[string]bool, len(actions))
	for action, allowed := range actions {
		if !allowed {
			result[action] = false
			continue
		}
		if _, readOnly := p0ReadOnlyAddonActions[action]; readOnly {
			result[action] = true
			continue
		}
		_, retainedBinding := p0RetainedBindingAddonKeys[key]
		result[action] = retainedBinding && (action == "bind" || action == "unbind")
	}
	return result
}

func disableAddonMutationActions(actions map[string]bool) {
	if actions == nil {
		return
	}
	for action := range actions {
		if _, readOnly := p0ReadOnlyAddonActions[action]; !readOnly {
			actions[action] = false
		}
	}
}

func enabledAddonActions(actions map[string]bool) []string {
	result := make([]string, 0, len(actions))
	for action, allowed := range actions {
		if allowed {
			result = append(result, action)
		}
	}
	sort.Strings(result)
	return result
}

func markAddonObservationError(item addonItem, reason, message string, now time.Time) addonItem {
	item.Status = "Unknown"
	item.Configured = false
	item.Health = "Unknown"
	item.Freshness = "Unknown"
	disableAddonMutationActions(item.Actions)
	item.Conditions = append(item.Conditions, addonCondition{
		Type:             "ObservationSucceeded",
		Status:           "False",
		Reason:           reason,
		Message:          message,
		LastTransitionAt: now.UTC().Format(time.RFC3339),
	})
	item.AllowedActions = enabledAddonActions(item.Actions)
	return item
}

func writeAddonCatalogRequestError(c *gin.Context, err error) {
	httpStatus := http.StatusServiceUnavailable
	code := "ADDON_CATALOG_UNAVAILABLE"
	message := "集群能力目录暂时不可用，请稍后重试"
	if err != nil {
		lower := strings.ToLower(err.Error())
		if errors.Is(err, errCapabilityV2ClusterReadDenied) || k8serrors.IsForbidden(err) || k8serrors.IsUnauthorized(err) || strings.Contains(lower, "尚未申请") {
			httpStatus = http.StatusForbidden
			code = "CLUSTER_ACCESS_DENIED"
			message = "当前用户无权读取该集群的能力目录"
		}
	}
	c.JSON(httpStatus, response.Response{
		Code:      httpStatus,
		Message:   message,
		Timestamp: time.Now().Unix(),
		Data: gin.H{"error": gin.H{
			"code":    code,
			"message": message,
		}},
	})
}

func (h *AddonHandler) authorizeLegacyAddonCatalogRequest(c *gin.Context, clusterID uint) bool {
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return false
	}
	if h.checkCapabilityAccess == nil {
		writeAddonCatalogRequestError(c, errors.New("capability catalog access checker is unavailable"))
		return false
	}
	if err := h.checkCapabilityAccess(c.Request.Context(), clusterID, userID); err != nil {
		writeAddonCatalogRequestError(c, err)
		return false
	}
	return true
}

func (h *AddonHandler) authorizeCapabilityWorkbenchRequest(c *gin.Context, clusterID uint) bool {
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return false
	}
	if h.checkWorkbenchAccess == nil {
		writeAddonCatalogRequestError(c, errors.New("capability workbench access checker is unavailable"))
		return false
	}
	if err := h.checkWorkbenchAccess(c.Request.Context(), clusterID, userID); err != nil {
		writeAddonCatalogRequestError(c, err)
		return false
	}
	return true
}

func (h *AddonHandler) requireCapabilityWorkbenchReadAccess(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "id")
	if !ok || !h.authorizeCapabilityWorkbenchRequest(c, clusterID) {
		c.Abort()
		return
	}
	c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), capabilityWorkbenchReadContextKey{}, true))
	c.Next()
}

// requireLegacyAddonCatalogAccess protects legacy endpoints that are rejected
// before any cluster observation. It intentionally uses only the product-role
// and cluster-grant database projection and does not install an observer
// context: authorized callers retain the historical FEATURE_DISABLED,
// ownership-bridge, or gone response without resolving Kubernetes credentials.
func (h *AddonHandler) requireLegacyAddonCatalogAccess(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "id")
	if !ok || !h.authorizeLegacyAddonCatalogRequest(c, clusterID) {
		c.Abort()
		return
	}
	c.Next()
}

func isCapabilityWorkbenchReadContext(ctx context.Context) bool {
	value, _ := ctx.Value(capabilityWorkbenchReadContextKey{}).(bool)
	return value
}

func (h *AddonHandler) GetCapabilityCenterMeta(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	variant := "legacy-safe"
	reasonCode := "UI_GATE_DISABLED"
	if h.featureGates.CapabilityCenterUI {
		variant = "capability-center"
		reasonCode = ""
	}
	response.Success(c, gin.H{
		"metaVersion":      addonMetaSchemaVersion,
		"supportedSchemas": []string{capability.SchemaVersion, addonCatalogSchemaVersion},
		"preferredSchema":  capability.SchemaVersion,
		"ui": gin.H{
			"variant":    variant,
			"reasonCode": nullableString(reasonCode),
		},
		"features": gin.H{
			"catalog":            true,
			"installations":      true,
			"operations":         true,
			"managedWrites":      false,
			"legacyMaintenance":  h.featureGates.LegacyMaintenance,
			"operationEventsSSE": false,
		},
		"deprecations": gin.H{"addonV1SunsetAt": nil},
	})
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}
