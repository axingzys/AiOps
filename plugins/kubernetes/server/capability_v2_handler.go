package server

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ydcloud-dy/opshub/pkg/response"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
)

// ListCapabilitiesV2 exposes the server-owned capability projection. It is
// deliberately read-only: eligibility is descriptive and never authorizes a
// mutation.
func (h *AddonHandler) ListCapabilitiesV2(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	clusterID, ok := parseCapabilityV2ClusterIDParam(c, "id")
	if !ok {
		return
	}
	query, err := capability.ParseListQuery(c.Request.URL.Query(), capability.CapabilityQuerySpec)
	if err != nil {
		writeCapabilityV2QueryError(c, err)
		return
	}
	if !h.authorizeCapabilityCatalogRequest(c, clusterID) {
		return
	}
	projection, err := h.buildCapabilityCatalogProjection(c.Request.Context(), clusterID)
	if err != nil {
		writeCapabilityV2ProjectionError(c, err)
		return
	}
	items := filterCapabilityItems(projection.items, query)
	response.Success(c, paginateCapabilities(clusterID, projection.snapshot.ObservedAt, items, query))
}

// GetCapabilityV2 returns a single catalog capability and its stable
// composition definition. Unknown keys stay unknown; the API never invents a
// placeholder capability.
func (h *AddonHandler) GetCapabilityV2(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	clusterID, ok := parseCapabilityV2ClusterIDParam(c, "id")
	if !ok {
		return
	}
	definition, found := capability.DefinitionByKey(c.Param("capabilityKey"))
	if !found {
		writeCapabilityV2Error(c, http.StatusNotFound, "CAPABILITY_NOT_FOUND", "未找到该集群能力", nil)
		return
	}
	if !h.authorizeCapabilityCatalogRequest(c, clusterID) {
		return
	}
	projection, err := h.buildCapabilityCatalogProjection(c.Request.Context(), clusterID)
	if err != nil {
		writeCapabilityV2ProjectionError(c, err)
		return
	}
	for _, item := range projection.items {
		if item.Key != definition.Key {
			continue
		}
		response.Success(c, capability.DetailPayload{
			SchemaVersion:     capability.SchemaVersion,
			ClusterID:         strconv.FormatUint(uint64(clusterID), 10),
			Capability:        item,
			Composition:       capability.CompositionDTO(definition),
			AvailablePackages: projection.packagesByCapability[item.Key],
		})
		return
	}
	writeCapabilityV2Error(c, http.StatusNotFound, "CAPABILITY_NOT_FOUND", "未找到该集群能力", nil)
}

func (h *AddonHandler) authorizeCapabilityCatalogRequest(c *gin.Context, clusterID uint) bool {
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return false
	}
	if h.checkCapabilityAccess == nil {
		writeCapabilityV2Error(c, http.StatusServiceUnavailable, "CLUSTER_ACCESS_UNAVAILABLE", "暂时无法验证集群读取权限", nil)
		return false
	}
	if err := h.checkCapabilityAccess(c.Request.Context(), clusterID, userID); err != nil {
		writeCapabilityV2ClusterAccessError(c, err)
		return false
	}
	return true
}

func writeCapabilityV2ProjectionError(c *gin.Context, err error) {
	if errors.Is(err, errCapabilityV2ClusterReadDenied) || k8serrors.IsForbidden(err) || k8serrors.IsUnauthorized(err) {
		writeCapabilityV2Error(c, http.StatusForbidden, "CLUSTER_ACCESS_DENIED", "当前用户无权读取该集群的能力数据", nil)
		return
	}
	writeCapabilityV2Error(c, http.StatusServiceUnavailable, "CAPABILITY_READ_UNAVAILABLE", "集群能力数据暂时无法读取", nil)
}

func writeCapabilityV2QueryError(c *gin.Context, err error) {
	details := gin.H{}
	if queryError, ok := err.(*capability.QueryError); ok {
		details["field"] = queryError.Field
		details["value"] = queryError.Value
	}
	writeCapabilityV2Error(c, http.StatusBadRequest, "INVALID_QUERY_FILTER", "查询条件无效", details)
}

func writeCapabilityV2Error(c *gin.Context, status int, code, message string, details any) {
	errorPayload := gin.H{"code": code, "message": message}
	if details != nil {
		errorPayload["details"] = details
	}
	c.JSON(status, response.Response{
		Code:      status,
		Message:   message,
		Timestamp: time.Now().Unix(),
		Data: gin.H{
			"schemaVersion": capability.SchemaVersion,
			"error":         errorPayload,
		},
	})
}
