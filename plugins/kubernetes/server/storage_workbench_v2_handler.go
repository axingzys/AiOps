package server

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"k8s.io/client-go/kubernetes"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

// StorageWorkbenchV2Handler exposes the small, read-only v2 storage surface.
// Route registration intentionally lives outside this file so callers can
// migrate from the legacy workbench without changing both contracts at once.
type StorageWorkbenchV2Handler struct {
	base    *StorageOverviewHandler
	service *service.StorageWorkbenchV2Service
}

func NewStorageWorkbenchV2Handler(clusterService *service.ClusterService, db *gorm.DB) *StorageWorkbenchV2Handler {
	return &StorageWorkbenchV2Handler{
		base:    NewStorageOverviewHandler(clusterService, db),
		service: service.NewStorageWorkbenchV2Service(),
	}
}

func (h *StorageWorkbenchV2Handler) GetVolumes(c *gin.Context) {
	query, ok := parseStorageWorkbenchV2VolumeQuery(c)
	if !ok {
		return
	}
	clusterID, userID, clientset, ok := h.base.clientsetForRequest(c)
	if !ok {
		return
	}

	query.ClusterID = clusterID
	loader := h.usageLoader(clusterID, userID, clientset)
	data, err := h.service.ListVolumes(c.Request.Context(), clientset, query, loader)
	if err != nil {
		HandleK8sError(c, err, "存储资源")
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "获取成功", "data": data})
}

func (h *StorageWorkbenchV2Handler) GetPolicies(c *gin.Context) {
	query, ok := parseStorageWorkbenchV2PolicyQuery(c)
	if !ok {
		return
	}
	clusterID, userID, clientset, ok := h.base.clientsetForRequest(c)
	if !ok {
		return
	}
	query.ClusterID = clusterID
	data, err := h.service.ListPolicies(c.Request.Context(), clientset, query, h.usageLoader(clusterID, userID, clientset))
	if err != nil {
		HandleK8sError(c, err, "StorageClass")
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "获取成功", "data": data})
}

func (h *StorageWorkbenchV2Handler) usageLoader(clusterID, userID uint, clientset *kubernetes.Clientset) service.StorageWorkbenchV2UsageLoader {
	if h == nil || h.base == nil || h.base.db == nil {
		return nil
	}
	return func(ctx context.Context, targets []service.StorageWorkbenchV2UsageTarget) (map[string]service.StorageRuntimeUsage, service.StorageWorkbenchV2MetricsStatus) {
		if len(targets) == 0 {
			return map[string]service.StorageRuntimeUsage{}, service.StorageWorkbenchV2MetricsStatus{Prometheus: "unknown", Metrics: "not_collected"}
		}
		metricTargets := make([]storagePVCMetricTarget, 0, len(targets))
		targetsByKey := make(map[string]service.StorageWorkbenchV2UsageTarget, len(targets))
		for _, target := range targets {
			targetsByKey[storagePVCMetricKey(target.Namespace, target.Name)] = target
			metricTargets = append(metricTargets, storagePVCMetricTarget{
				NFS: target.NFS, Scope: target.Scope, SharedBackend: target.SharedBackend,
				UID: target.UID, CreatedAt: target.CreatedAt, Namespace: target.Namespace, Name: target.Name, Phase: target.Phase,
				VolumeMode: target.VolumeMode, CapacityBytes: target.CapacityBytes,
			})
		}
		usage, status := h.base.collectPVCVolumeStats(ctx, clusterID, userID, clientset, metricTargets)
		for key, value := range usage {
			if target, exists := targetsByKey[key]; exists && value.Measurement != "directory_allocated_bytes" {
				value.Scope = firstNonEmpty(value.Scope, target.Scope)
				value.SharedBackend = value.SharedBackend || target.SharedBackend
				usage[key] = value
			}
		}
		if status.err != nil {
			return usage, service.StorageWorkbenchV2MetricsStatus{
				Prometheus: firstNonEmpty(status.prometheus, "error"), Metrics: "error",
			}
		}
		return usage, service.StorageWorkbenchV2MetricsStatus{
			Prometheus: firstNonEmpty(status.prometheus, "unknown"),
			Metrics:    firstNonEmpty(status.metrics, "not_collected"),
		}
	}
}

func parseStorageWorkbenchV2VolumeQuery(c *gin.Context) (service.StorageWorkbenchV2VolumeQuery, bool) {
	if rejectStorageWorkbenchV2Thresholds(c) {
		return service.StorageWorkbenchV2VolumeQuery{}, false
	}
	usage := strings.TrimSpace(c.Query("usage"))
	if usage != "" && usage != "missing" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "usage 仅支持 missing（用量缺失）"})
		return service.StorageWorkbenchV2VolumeQuery{}, false
	}
	page, ok := parseStorageWorkbenchV2PositiveInt(c, "page")
	if !ok {
		return service.StorageWorkbenchV2VolumeQuery{}, false
	}
	pageSize, ok := parseStorageWorkbenchV2PositiveInt(c, "pageSize")
	if !ok {
		return service.StorageWorkbenchV2VolumeQuery{}, false
	}
	attention, ok := parseStorageWorkbenchV2OptionalBool(c, "attention")
	if !ok {
		return service.StorageWorkbenchV2VolumeQuery{}, false
	}
	return service.StorageWorkbenchV2VolumeQuery{
		Usage: usage,
		Q:     strings.TrimSpace(c.Query("q")), Namespace: strings.TrimSpace(c.Query("namespace")),
		Status: strings.TrimSpace(c.Query("status")), Attention: attention,
		StorageClass: strings.TrimSpace(c.Query("storageClass")), Page: page, PageSize: pageSize,
	}, true
}

func parseStorageWorkbenchV2PolicyQuery(c *gin.Context) (service.StorageWorkbenchV2PolicyQuery, bool) {
	if rejectStorageWorkbenchV2Thresholds(c) {
		return service.StorageWorkbenchV2PolicyQuery{}, false
	}
	attention, ok := parseStorageWorkbenchV2OptionalBool(c, "attention")
	if !ok {
		return service.StorageWorkbenchV2PolicyQuery{}, false
	}
	return service.StorageWorkbenchV2PolicyQuery{Q: strings.TrimSpace(c.Query("q")), Attention: attention}, true
}

func rejectStorageWorkbenchV2Thresholds(c *gin.Context) bool {
	for _, key := range []string{"warningUsagePercent", "criticalUsagePercent"} {
		if _, exists := c.GetQuery(key); exists {
			c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "v2 存储工作台不接受请求级风险阈值"})
			return true
		}
	}
	return false
}

func parseStorageWorkbenchV2PositiveInt(c *gin.Context, key string) (int, bool) {
	raw := strings.TrimSpace(c.Query(key))
	if raw == "" {
		return 0, true
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": fmt.Sprintf("%s 必须为正整数", key)})
		return 0, false
	}
	return value, true
}

func parseStorageWorkbenchV2OptionalBool(c *gin.Context, key string) (*bool, bool) {
	raw := strings.TrimSpace(c.Query(key))
	if raw == "" {
		return nil, true
	}
	value, err := strconv.ParseBool(raw)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": fmt.Sprintf("%s 必须为布尔值", key)})
		return nil, false
	}
	return &value, true
}
