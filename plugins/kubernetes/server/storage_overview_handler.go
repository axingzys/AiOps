package server

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"k8s.io/client-go/kubernetes"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

type StorageOverviewHandler struct {
	clusterService  *service.ClusterService
	overviewService *service.StorageOverviewService
	db              *gorm.DB
}

func NewStorageOverviewHandler(clusterService *service.ClusterService, db *gorm.DB) *StorageOverviewHandler {
	return &StorageOverviewHandler{
		clusterService:  clusterService,
		overviewService: service.NewStorageOverviewService(),
		db:              db,
	}
}

func (h *StorageOverviewHandler) GetOverview(c *gin.Context) {
	clusterID, userID, clientset, ok := h.clientsetForRequest(c)
	if !ok {
		return
	}

	query := parseStorageOverviewQuery(c)
	data, err := h.overviewService.BuildOverview(c.Request.Context(), clientset, query)
	if err != nil {
		HandleK8sError(c, err, "存储资源")
		return
	}
	h.enrichOverviewWithPrometheusUsage(c.Request.Context(), clusterID, userID, clientset, data, query)
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "获取成功", "data": data})
}

func storageOverviewSummaryPayload(data *service.StorageOverviewResponse) gin.H {
	if data == nil {
		return gin.H{}
	}
	return gin.H{
		"generatedAt":             data.GeneratedAt,
		"scope":                   data.Scope,
		"degraded":                data.Degraded,
		"degradedReasons":         data.DegradedReasons,
		"dataSources":             data.DataSources,
		"permissions":             data.Permissions,
		"defaultClassDiagnostics": data.DefaultClasses,
		"summary":                 data.Summary,
		"riskSummary":             data.RiskSummary,
		"findingSummary":          data.FindingSummary,
		"usageSummary":            data.UsageSummary,
	}
}

func (h *StorageOverviewHandler) GetSummary(c *gin.Context) {
	clusterID, userID, clientset, ok := h.clientsetForRequest(c)
	if !ok {
		return
	}

	query := parseStorageOverviewQuery(c)
	query.SummaryOnly = true
	data, err := h.overviewService.BuildOverview(c.Request.Context(), clientset, query)
	if err != nil {
		HandleK8sError(c, err, "存储资源")
		return
	}
	h.enrichOverviewWithPrometheusUsage(c.Request.Context(), clusterID, userID, clientset, data, query)
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "获取成功", "data": storageOverviewSummaryPayload(data)})
}

func (h *StorageOverviewHandler) GetClasses(c *gin.Context) {
	_, _, clientset, ok := h.clientsetForRequest(c)
	if !ok {
		return
	}

	groups, _, err := h.overviewService.BuildStorageClassGroups(c.Request.Context(), clientset, parseStorageOverviewQuery(c))
	if err != nil {
		HandleK8sError(c, err, "存储资源")
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "获取成功", "data": groups})
}

func (h *StorageOverviewHandler) GetStorageClasses(c *gin.Context) {
	_, _, clientset, ok := h.clientsetForRequest(c)
	if !ok {
		return
	}

	groups, diagnostics, err := h.overviewService.BuildStorageClassGroups(c.Request.Context(), clientset, parseStorageOverviewQuery(c))
	if err != nil {
		HandleK8sError(c, err, "StorageClass")
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "获取成功", "data": gin.H{
		"items":                   groups,
		"defaultClassDiagnostics": diagnostics,
	}})
}

func (h *StorageOverviewHandler) GetNamespaceSummaries(c *gin.Context) {
	_, _, clientset, ok := h.clientsetForRequest(c)
	if !ok {
		return
	}

	data, err := h.overviewService.BuildNamespaceSummaries(c.Request.Context(), clientset, parseStorageOverviewQuery(c))
	if err != nil {
		HandleK8sError(c, err, "Namespace 容量治理")
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "获取成功", "data": data})
}

func (h *StorageOverviewHandler) GetStorageClassDetail(c *gin.Context) {
	_, _, clientset, ok := h.clientsetForRequest(c)
	if !ok {
		return
	}
	name := strings.TrimSpace(c.Param("name"))
	if name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "StorageClass 名称不能为空"})
		return
	}
	data, err := h.overviewService.BuildStorageClassDetail(c.Request.Context(), clientset, name)
	if err != nil {
		HandleK8sError(c, err, "StorageClass")
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "获取成功", "data": data})
}

func (h *StorageOverviewHandler) GetVolumes(c *gin.Context) {
	clusterID, userID, clientset, ok := h.clientsetForRequest(c)
	if !ok {
		return
	}

	query := parseStorageOverviewQuery(c)
	data, err := h.overviewService.BuildOverview(c.Request.Context(), clientset, query)
	if err != nil {
		HandleK8sError(c, err, "存储资源")
		return
	}
	h.enrichOverviewWithPrometheusUsage(c.Request.Context(), clusterID, userID, clientset, data, query)
	page := data.Preview.PersistentVolumeClaims
	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"message": "获取成功",
		"data": gin.H{
			"items":          page.Items,
			"limit":          page.Limit,
			"continue":       page.Continue,
			"totalEstimated": page.TotalEstimated,
			"page":           data.Page,
			"pageSize":       data.PageSize,
			"total":          data.Total,
		},
	})
}

func (h *StorageOverviewHandler) GetPVCs(c *gin.Context) {
	clusterID, userID, clientset, ok := h.clientsetForRequest(c)
	if !ok {
		return
	}

	query := parseStorageOverviewQuery(c)
	page, err := h.overviewService.BuildPVCPage(c.Request.Context(), clientset, query)
	if err != nil {
		HandleK8sError(c, err, "PersistentVolumeClaim")
		return
	}
	h.enrichPVCPageWithPrometheusUsage(c.Request.Context(), clusterID, userID, clientset, page, query)
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "获取成功", "data": page})
}

func (h *StorageOverviewHandler) GetPVs(c *gin.Context) {
	_, _, clientset, ok := h.clientsetForRequest(c)
	if !ok {
		return
	}

	page, err := h.overviewService.BuildPVPage(c.Request.Context(), clientset, parseStorageOverviewQuery(c))
	if err != nil {
		HandleK8sError(c, err, "PersistentVolume")
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "获取成功", "data": page})
}

func (h *StorageOverviewHandler) GetVolumeDetail(c *gin.Context) {
	clusterID, userID, clientset, ok := h.clientsetForRequest(c)
	if !ok {
		return
	}
	namespace := strings.TrimSpace(c.Param("namespace"))
	pvcName := strings.TrimSpace(c.Param("pvcName"))
	if namespace == "" || pvcName == "" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "命名空间和 PVC 名称不能为空"})
		return
	}

	data, err := h.overviewService.BuildVolumeDetail(c.Request.Context(), clientset, namespace, pvcName)
	if err != nil {
		HandleK8sError(c, err, "PVC")
		return
	}
	h.enrichPVCDetailWithPrometheusUsage(c.Request.Context(), clusterID, userID, clientset, data, parseStorageOverviewQuery(c))
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "获取成功", "data": data})
}

func (h *StorageOverviewHandler) GetPVCDetail(c *gin.Context) {
	h.GetVolumeDetail(c)
}

func (h *StorageOverviewHandler) GetPVDetail(c *gin.Context) {
	_, _, clientset, ok := h.clientsetForRequest(c)
	if !ok {
		return
	}
	name := strings.TrimSpace(c.Param("name"))
	if name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "PV 名称不能为空"})
		return
	}
	data, err := h.overviewService.BuildPVDetail(c.Request.Context(), clientset, name)
	if err != nil {
		HandleK8sError(c, err, "PV")
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "获取成功", "data": data})
}

func (h *StorageOverviewHandler) GetDiagnostics(c *gin.Context) {
	_, _, clientset, ok := h.clientsetForRequest(c)
	if !ok {
		return
	}

	data, err := h.overviewService.BuildDiagnostics(c.Request.Context(), clientset, parseStorageOverviewQuery(c))
	if err != nil {
		HandleK8sError(c, err, "存储诊断")
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "获取成功", "data": data})
}

func (h *StorageOverviewHandler) clientsetForRequest(c *gin.Context) (uint, uint, *kubernetes.Clientset, bool) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return 0, 0, nil, false
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return 0, 0, nil, false
	}
	config, err := h.clusterService.GetRESTConfigForUser(c.Request.Context(), clusterID, userID)
	if err != nil {
		if (&ResourceHandler{clusterService: h.clusterService}).handleGetClientsetError(c, err) {
			return 0, 0, nil, false
		}
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取集群连接失败: " + err.Error()})
		return 0, 0, nil, false
	}
	clientset, err := kubernetes.NewForConfig(service.StorageReadConfig(c.Request.Context(), config))
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"code": 503, "message": "无法建立存储只读连接"})
		return 0, 0, nil, false
	}
	return clusterID, userID, clientset, true
}

func parseStorageOverviewQuery(c *gin.Context) service.StorageOverviewQuery {
	return service.StorageOverviewQuery{
		Namespace:            c.Query("namespace"),
		StorageClass:         c.Query("storageClass"),
		Phase:                c.Query("phase"),
		Provisioner:          c.Query("provisioner"),
		AccessMode:           c.Query("accessMode"),
		VolumeMode:           c.Query("volumeMode"),
		UsageStatus:          c.Query("usageStatus"),
		RiskType:             c.Query("riskType"),
		RiskLevel:            c.Query("riskLevel"),
		RiskSeverity:         c.Query("riskSeverity"),
		RiskCode:             c.Query("riskCode"),
		Keyword:              c.Query("keyword"),
		Page:                 parsePositiveInt(c.Query("page")),
		PageSize:             parsePositiveInt(c.Query("pageSize")),
		Limit:                parsePositiveInt(c.Query("limit")),
		Continue:             c.Query("continue"),
		SortBy:               c.Query("sortBy"),
		SortOrder:            c.Query("sortOrder"),
		SummaryOnly:          parseBoolDefault(c.Query("summaryOnly"), false),
		WarningUsagePercent:  parsePositiveFloat(c.Query("warningUsagePercent")),
		CriticalUsagePercent: parsePositiveFloat(c.Query("criticalUsagePercent")),
		PendingAgeHours:      parsePositiveInt(c.Query("pendingAgeHours")),
		RetainRiskEnabled:    parseBoolDefault(c.Query("retainRisk"), true),
		UnmountedRiskEnabled: parseBoolDefault(c.Query("unmountedRisk"), true),
		RiskRulesConfigured:  true,
	}
}

func parsePositiveInt(value string) int {
	if value == "" {
		return 0
	}
	result, err := strconv.Atoi(value)
	if err != nil || result <= 0 {
		return 0
	}
	return result
}

func parsePositiveFloat(value string) float64 {
	if value == "" {
		return 0
	}
	result, err := strconv.ParseFloat(value, 64)
	if err != nil || result <= 0 {
		return 0
	}
	return result
}

func parseBoolDefault(value string, defaultValue bool) bool {
	if value == "" {
		return defaultValue
	}
	result, err := strconv.ParseBool(value)
	if err != nil {
		return defaultValue
	}
	return result
}
