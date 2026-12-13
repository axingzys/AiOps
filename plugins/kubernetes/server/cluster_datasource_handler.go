package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

// Datasources are cluster configuration, independent of the retired capability
// center and its isolated observer. Like cluster credentials, they are admin-only.
func registerClusterDatasourceRoutes(router *gin.RouterGroup, handler *AddonHandler) {
	datasource := router.Group("/clusters/:id/datasources/prometheus")
	datasource.Use(handler.requireClusterDatasourceAdmin)
	datasource.GET("", handler.getClusterPrometheusDatasource)
	datasource.POST("/test", func(c *gin.Context) { handler.configureClusterPrometheusDatasource(c, false) })
	datasource.PUT("", func(c *gin.Context) { handler.configureClusterPrometheusDatasource(c, true) })
	datasource.DELETE("", handler.deleteClusterPrometheusDatasource)
}

func (h *AddonHandler) requireClusterDatasourceAdmin(c *gin.Context) {
	userID, ok := GetCurrentUserID(c)
	if !ok {
		c.Abort()
		return
	}
	if h.db == nil {
		c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"code": 503, "message": "数据源配置暂不可用"})
		return
	}
	principal, err := resolveCapabilityV2ProductPrincipal(c.Request.Context(), h.db, userID)
	if err != nil || !principal.platformAdmin {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"code": 403, "message": "数据源配置仅限有效的平台管理员账号"})
		return
	}
	clusterID, ok := parseClusterIDParam(c, "id")
	if !ok || !h.authorizeCapabilityWorkbenchRequest(c, clusterID) {
		c.Abort()
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Next()
}

func (h *AddonHandler) getClusterPrometheusDatasource(c *gin.Context) {
	clusterID, _ := parseClusterIDParam(c, "id")
	binding, err := h.loadPrometheusBinding(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(500, gin.H{"code": 500, "message": "读取 Prometheus 配置失败"})
		return
	}
	status, message := "Unbound", "当前集群尚未配置 Prometheus"
	if binding != nil && binding.Bound {
		status, message = "Configured", "已保存连接配置，可测试当前连接"
	}
	c.JSON(200, gin.H{"code": 0, "data": prometheusBindingResponse{
		Bound: binding != nil && binding.Bound, Binding: binding, Status: status,
		Message: message, UpdatedAt: time.Now().Format(time.RFC3339),
	}})
}

func (h *AddonHandler) configureClusterPrometheusDatasource(c *gin.Context, save bool) {
	clusterID, _ := parseClusterIDParam(c, "id")
	userID, _ := GetCurrentUserID(c)
	var req prometheusBindRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(400, gin.H{"code": 400, "message": "请提供有效的数据源配置"})
		return
	}
	binding := bindingFromRequest(req, userID)
	if binding == nil {
		c.JSON(400, gin.H{"code": 400, "message": "请填写有效的 Prometheus 地址或 Service 信息"})
		return
	}
	if err := validatePrometheusScope(binding.Scope, binding.ClusterLabel, binding.ClusterValue); err != nil {
		var scopeErr *prometheusScopeError
		errors.As(err, &scopeErr)
		c.JSON(400, gin.H{"code": 400, "errorCode": scopeErr.Code, "message": err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	clientset, err := h.clusterService.GetClientsetForUser(ctx, clusterID, userID)
	if err != nil {
		c.JSON(502, gin.H{"code": 502, "message": "无法连接集群，请检查集群连接配置"})
		return
	}
	result, err := h.probePrometheusBinding(ctx, clientset, binding)
	if err != nil {
		c.JSON(502, gin.H{"code": 502, "message": "Prometheus 连接测试失败，请检查地址、网络和读取权限"})
		return
	}
	if result.Probe == nil || !result.Probe.Available {
		c.JSON(422, gin.H{"code": 422, "message": firstNonEmpty(result.Message, "Prometheus 连接检查未通过"), "data": result})
		return
	}
	result.Message = "连接测试通过；各类指标采集情况请查看分项检测结果"
	if save {
		if err := h.persistPrometheusBinding(ctx, clusterID, userID, binding, result.Probe); err != nil {
			c.JSON(500, gin.H{"code": 500, "message": "保存 Prometheus 配置失败"})
			return
		}
		result.Message = "Prometheus 数据源已保存"
		invalidatePrometheusConsumerCaches()
	}
	c.JSON(200, gin.H{"code": 0, "data": result})
}

func (h *AddonHandler) deleteClusterPrometheusDatasource(c *gin.Context) {
	clusterID, _ := parseClusterIDParam(c, "id")
	userID, _ := GetCurrentUserID(c)
	if err := h.persistPrometheusUnbound(c.Request.Context(), clusterID, userID); err != nil {
		c.JSON(500, gin.H{"code": 500, "message": "解除 Prometheus 绑定失败"})
		return
	}
	invalidatePrometheusConsumerCaches()
	c.JSON(200, gin.H{"code": 0, "data": gin.H{"bound": false, "status": "Unbound", "message": "已解除 OpsHub 数据源关联，Prometheus 本身未被修改"}})
}

func invalidatePrometheusConsumerCaches() {
	// Existing storage entries include the endpoint but predate cluster-scope
	// configuration. Never reuse them after a binding or its scope changes.
	storagePVCUsageCache.Range(func(key, _ any) bool { storagePVCUsageCache.Delete(key); return true })
}
