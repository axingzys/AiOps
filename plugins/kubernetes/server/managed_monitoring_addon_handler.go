package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/yaml"

	k8smodel "github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

const (
	managedMonitoringNamespace          = "monitoring"
	managedMonitoringPrometheusName     = "opshub-prometheus"
	managedMonitoringNodeExporterName   = "opshub-node-exporter"
	managedMonitoringVersionDefault     = "v0.1.0"
	managedMonitoringManifestRevision   = "managed-monitoring-light-v0.1.0-opshub-p4.2"
	managedMonitoringFieldManager       = "opshub-addon-controller"
	managedPrometheusVersionDefault     = "v2.55.1"
	managedPrometheusOfficialImage      = "quay.io/prometheus/prometheus:v2.55.1"
	managedPrometheusChinaImage         = "registry.cn-guangzhou.aliyuncs.com/xingcangku/prometheus:v2.55.1"
	managedNodeExporterVersionDefault   = "v1.8.2"
	managedNodeExporterOfficialImage    = "quay.io/prometheus/node-exporter:v1.8.2"
	managedNodeExporterChinaImage       = "registry.cn-guangzhou.aliyuncs.com/xingcangku/node-exporter:v1.8.2"
	managedMonitoringDefaultRetention   = "15d"
	managedMonitoringDefaultScrape      = "30s"
	managedMonitoringDefaultStorageSize = "20Gi"
	managedMonitoringConfirmText        = "managed-monitoring"
)

type managedMonitoringAddonConfig struct {
	ImageSource        string `json:"imageSource"`
	PrometheusImage    string `json:"prometheusImage"`
	NodeExporterImage  string `json:"nodeExporterImage"`
	KubeStateImage     string `json:"kubeStateMetricsImage"`
	Namespace          string `json:"namespace"`
	PrometheusReplicas int32  `json:"prometheusReplicas"`
	Retention          string `json:"retention"`
	ScrapeInterval     string `json:"scrapeInterval"`
	StorageType        string `json:"storageType"`
	StorageSize        string `json:"storageSize"`
	SwitchBinding      bool   `json:"switchBinding"`
	InstalledBy        uint   `json:"installedBy,omitempty"`
	InstalledAt        string `json:"installedAt,omitempty"`
	LastTestedAt       string `json:"lastTestedAt,omitempty"`
}

type managedMonitoringInstallRequest struct {
	ImageSource         string `json:"imageSource"`
	PrometheusImage     string `json:"prometheusImage"`
	PrometheusVersion   string `json:"prometheusVersion"`
	NodeExporterImage   string `json:"nodeExporterImage"`
	NodeExporterVersion string `json:"nodeExporterVersion"`
	KubeStateImage      string `json:"kubeStateMetricsImage"`
	KubeStateVersion    string `json:"kubeStateMetricsVersion"`
	Namespace           string `json:"namespace"`
	PrometheusReplicas  int32  `json:"prometheusReplicas"`
	Retention           string `json:"retention"`
	ScrapeInterval      string `json:"scrapeInterval"`
	StorageType         string `json:"storageType"`
	StorageSize         string `json:"storageSize"`
	SwitchBinding       *bool  `json:"switchBinding"`
	IdempotencyKey      string `json:"idempotencyKey"`
}

type managedMonitoringStatusData struct {
	Status            string                        `json:"status"`
	Available         bool                          `json:"available"`
	ManagedByOpsHub   bool                          `json:"managedByOpsHub"`
	Namespace         string                        `json:"namespace"`
	Prometheus        managedPrometheusStatus       `json:"prometheus"`
	NodeExporter      managedNodeExporterStatus     `json:"nodeExporter"`
	KubeStateMetrics  kubeStateMetricsStatusData    `json:"kubeStateMetrics"`
	Metrics           managedMonitoringMetricStatus `json:"metrics"`
	Actions           managedMonitoringActions      `json:"actions"`
	RecommendedAction string                        `json:"recommendedAction"`
	ImageSources      managedMonitoringImageSources `json:"imageSources"`
	Diagnostics       []metricsAPIDiagnosticCheck   `json:"diagnostics"`
	Warnings          []string                      `json:"warnings"`
	LastDetectedAt    string                        `json:"lastDetectedAt"`
}

type managedPrometheusStatus struct {
	Exists          bool   `json:"exists"`
	ReadyReplicas   int32  `json:"readyReplicas"`
	Replicas        int32  `json:"replicas"`
	Image           string `json:"image,omitempty"`
	ServiceExists   bool   `json:"serviceExists"`
	EndpointCount   int    `json:"endpointCount"`
	ConfigMapExists bool   `json:"configMapExists"`
	StorageType     string `json:"storageType,omitempty"`
	ManagedByOpsHub bool   `json:"managedByOpsHub"`
}

type managedNodeExporterStatus struct {
	Exists          bool   `json:"exists"`
	DesiredNumber   int32  `json:"desiredNumber"`
	ReadyNumber     int32  `json:"readyNumber"`
	AvailableNumber int32  `json:"availableNumber"`
	Image           string `json:"image,omitempty"`
	ServiceExists   bool   `json:"serviceExists"`
	EndpointCount   int    `json:"endpointCount"`
	ManagedByOpsHub bool   `json:"managedByOpsHub"`
}

type managedMonitoringMetricStatus struct {
	PrometheusReady    bool   `json:"prometheusReady"`
	NodeExporterCPU    bool   `json:"nodeExporterCpu"`
	NodeExporterMemory bool   `json:"nodeExporterMemory"`
	KubeNodeInfo       bool   `json:"kubeNodeInfo"`
	KubePodInfo        bool   `json:"kubePodInfo"`
	ContainerCPU       bool   `json:"containerCpu"`
	Message            string `json:"message,omitempty"`
}

type managedMonitoringActions struct {
	Install bool `json:"install"`
	Repair  bool `json:"repair"`
}

type managedMonitoringImageSources struct {
	Prometheus       []metricsServerImageSource `json:"prometheus"`
	NodeExporter     []metricsServerImageSource `json:"nodeExporter"`
	KubeStateMetrics []metricsServerImageSource `json:"kubeStateMetrics"`
}

type managedMonitoringManifest struct {
	Namespace                      *corev1.Namespace
	PrometheusServiceAccount       *corev1.ServiceAccount
	PrometheusClusterRole          *rbacv1.ClusterRole
	PrometheusClusterRoleBinding   *rbacv1.ClusterRoleBinding
	PrometheusConfigMap            *corev1.ConfigMap
	PrometheusService              *corev1.Service
	PrometheusStatefulSet          *appsv1.StatefulSet
	NodeExporterServiceAccount     *corev1.ServiceAccount
	NodeExporterClusterRole        *rbacv1.ClusterRole
	NodeExporterClusterRoleBinding *rbacv1.ClusterRoleBinding
	NodeExporterService            *corev1.Service
	NodeExporterDaemonSet          *appsv1.DaemonSet
	KubeStateMetrics               kubeStateMetricsManifest
}

type managedMonitoringPreviewResponse struct {
	Namespace   string                      `json:"namespace"`
	YAML        string                      `json:"yaml"`
	Resources   []metricsServerResourcePlan `json:"resources"`
	Warnings    []string                    `json:"warnings"`
	Status      managedMonitoringStatusData `json:"status"`
	GeneratedAt string                      `json:"generatedAt"`
}

type managedMonitoringLifecycleResource struct {
	Kind              string `json:"kind"`
	Namespace         string `json:"namespace,omitempty"`
	Name              string `json:"name"`
	Component         string `json:"component"`
	Expected          bool   `json:"expected"`
	Exists            bool   `json:"exists"`
	ManagedByOpsHub   bool   `json:"managedByOpsHub"`
	UID               string `json:"uid,omitempty"`
	DriftStatus       string `json:"driftStatus"`
	Message           string `json:"message,omitempty"`
	ActionOnUninstall string `json:"actionOnUninstall"`
}

type managedMonitoringDriftSummary struct {
	Clean     int `json:"clean"`
	Modified  int `json:"modified"`
	Missing   int `json:"missing"`
	Unmanaged int `json:"unmanaged"`
	Unknown   int `json:"unknown"`
}

type managedMonitoringLifecycleResponse struct {
	Namespace   string                               `json:"namespace"`
	Status      string                               `json:"status"`
	Summary     managedMonitoringDriftSummary        `json:"summary"`
	Resources   []managedMonitoringLifecycleResource `json:"resources"`
	Message     string                               `json:"message,omitempty"`
	GeneratedAt string                               `json:"generatedAt"`
}

type managedMonitoringUninstallPreviewRequest struct {
	DeletePVC bool `json:"deletePvc"`
}

type managedMonitoringUninstallRequest struct {
	ConfirmText    string `json:"confirmText"`
	DeletePVC      bool   `json:"deletePvc"`
	IdempotencyKey string `json:"idempotencyKey"`
}

type managedMonitoringRollbackRequest struct {
	IdempotencyKey string `json:"idempotencyKey"`
}

func (h *AddonHandler) GetManagedMonitoringStatus(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	status, err := h.collectManagedMonitoringStatus(c.Request.Context(), clusterID, userID)
	if err != nil {
		if (&ResourceHandler{clusterService: h.clusterService}).handleGetClientsetError(c, err) {
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取托管监控栈状态失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": status})
}

func (h *AddonHandler) PreflightManagedMonitoring(c *gin.Context) {
	if rejectP0ManagedAddonMutation(c) {
		return
	}
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	req, ok := h.bindManagedMonitoringInstallRequest(c)
	if !ok {
		return
	}
	status, err := h.collectManagedMonitoringStatus(c.Request.Context(), clusterID, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "预检失败: " + err.Error()})
		return
	}
	status.Warnings = append(status.Warnings, managedMonitoringWarnings(req, status)...)
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": status})
}

func (h *AddonHandler) PreviewManagedMonitoringInstall(c *gin.Context) {
	if rejectP0ManagedAddonMutation(c) {
		return
	}
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	req, ok := h.bindManagedMonitoringInstallRequest(c)
	if !ok {
		return
	}
	status, err := h.collectManagedMonitoringStatus(c.Request.Context(), clusterID, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取托管监控栈状态失败: " + err.Error()})
		return
	}
	manifest := buildManagedMonitoringManifest(req)
	manifestYAML, err := managedMonitoringManifestYAML(manifest)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "生成 YAML 失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": managedMonitoringPreviewResponse{
		Namespace:   req.Namespace,
		YAML:        manifestYAML,
		Resources:   managedMonitoringResourcePlans(req),
		Warnings:    managedMonitoringWarnings(req, status),
		Status:      status,
		GeneratedAt: time.Now().Format(time.RFC3339),
	}})
}

func (h *AddonHandler) InstallManagedMonitoring(c *gin.Context) {
	if rejectP0ManagedAddonMutation(c) {
		return
	}
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	req, ok := h.bindManagedMonitoringInstallRequest(c)
	if !ok {
		return
	}
	status, err := h.collectManagedMonitoringStatus(c.Request.Context(), clusterID, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取托管监控栈状态失败: " + err.Error()})
		return
	}
	clientset, err := h.clusterService.GetClientsetForUser(c.Request.Context(), clusterID, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取集群连接失败: " + err.Error()})
		return
	}
	task, reused, err := h.createAddonTask(c.Request.Context(), clusterID, userID, addonKeyMonitoring, "install_managed_monitoring", req.IdempotencyKey, managedMonitoringInstallTaskSteps())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "创建任务失败: " + err.Error()})
		return
	}
	if !reused && task.Status == "Pending" {
		go h.runManagedMonitoringInstallTask(uint(clusterID), userID, task.ID, req, status, clientset)
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": h.addonTaskResponse(task)})
}

func (h *AddonHandler) ListManagedMonitoringResources(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	resp, err := h.collectManagedMonitoringLifecycle(c.Request.Context(), clusterID, userID, false)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取托管监控栈资源清单失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": resp})
}

func (h *AddonHandler) DetectManagedMonitoringDrift(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	resp, err := h.collectManagedMonitoringLifecycle(c.Request.Context(), clusterID, userID, true)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "检测托管监控栈漂移失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": resp})
}

func (h *AddonHandler) RollbackManagedMonitoring(c *gin.Context) {
	if rejectP0ManagedAddonMutation(c) {
		return
	}
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	var req managedMonitoringRollbackRequest
	if err := c.ShouldBindJSON(&req); err != nil && err.Error() != "EOF" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "请求参数错误: " + err.Error()})
		return
	}
	installReq, err := h.savedManagedMonitoringInstallRequest(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"code": http.StatusConflict, "errorCode": "MANAGED_MONITORING_CONFIG_MISSING", "message": err.Error()})
		return
	}
	lifecycle, err := h.collectManagedMonitoringLifecycle(c.Request.Context(), clusterID, userID, true)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "回滚前检测资源漂移失败: " + err.Error()})
		return
	}
	if lifecycle.Summary.Unmanaged > 0 {
		c.JSON(http.StatusConflict, gin.H{"code": http.StatusConflict, "errorCode": "ADDON_UNMANAGED_RESOURCE", "message": "检测到同名但非 OpsHub 管理的资源，已阻止回滚覆盖。请先处理 Unmanaged 资源。", "data": lifecycle})
		return
	}
	clientset, err := h.clusterService.GetClientsetForUser(c.Request.Context(), clusterID, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取集群连接失败: " + err.Error()})
		return
	}
	task, reused, err := h.createAddonTask(c.Request.Context(), clusterID, userID, addonKeyMonitoring, "rollback_managed_monitoring", req.IdempotencyKey, managedMonitoringRollbackTaskSteps())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "创建任务失败: " + err.Error()})
		return
	}
	if !reused && task.Status == "Pending" {
		go h.runManagedMonitoringRollbackTask(uint(clusterID), userID, task.ID, installReq, clientset)
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": h.addonTaskResponse(task)})
}

func (h *AddonHandler) PreviewManagedMonitoringUninstall(c *gin.Context) {
	if rejectP0ManagedAddonMutation(c) {
		return
	}
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	var req managedMonitoringUninstallPreviewRequest
	if err := c.ShouldBindJSON(&req); err != nil && err.Error() != "EOF" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "请求参数错误: " + err.Error()})
		return
	}
	resp, err := h.collectManagedMonitoringLifecycle(c.Request.Context(), clusterID, userID, false)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "生成卸载预览失败: " + err.Error()})
		return
	}
	deleteResources := []managedMonitoringLifecycleResource{}
	keepResources := []managedMonitoringLifecycleResource{}
	for _, resource := range resp.Resources {
		switch {
		case resource.Kind == "PersistentVolumeClaim" && !req.DeletePVC:
			keepResources = append(keepResources, resource)
		case resource.Exists && resource.ManagedByOpsHub && resource.ActionOnUninstall != "keep":
			deleteResources = append(deleteResources, resource)
		case resource.Exists:
			keepResources = append(keepResources, resource)
		}
	}
	warnings := []string{
		"卸载只删除 OpsHub 管理标记匹配的托管监控栈资源，不会删除 namespace。",
		"卸载会解除 OpsHub 托管 Prometheus 绑定，节点历史趋势会回退到未绑定状态。",
	}
	if !req.DeletePVC {
		warnings = append(warnings, "Prometheus PVC 默认保留；需要清理历史数据时请勾选删除 PVC。")
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": gin.H{
		"namespace":       resp.Namespace,
		"deleteResources": deleteResources,
		"keepResources":   keepResources,
		"warnings":        warnings,
		"confirmText":     managedMonitoringConfirmText,
		"generatedAt":     time.Now().Format(time.RFC3339),
	}})
}

func (h *AddonHandler) UninstallManagedMonitoring(c *gin.Context) {
	if rejectP0ManagedAddonMutation(c) {
		return
	}
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	var req managedMonitoringUninstallRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "请求参数错误: " + err.Error()})
		return
	}
	if strings.TrimSpace(req.ConfirmText) != managedMonitoringConfirmText {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "errorCode": "CONFIRM_TEXT_REQUIRED", "message": "请输入 managed-monitoring 确认卸载"})
		return
	}
	status, err := h.collectManagedMonitoringStatus(c.Request.Context(), clusterID, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取托管监控栈状态失败: " + err.Error()})
		return
	}
	if !status.ManagedByOpsHub {
		c.JSON(http.StatusConflict, gin.H{"code": http.StatusConflict, "errorCode": errorCodeExternalAddonNotManaged, "message": "当前托管监控栈不是 OpsHub 管理资源，OpsHub 不会直接删除。", "data": status})
		return
	}
	clientset, dyn, err := h.kubeStateMetricsClients(c.Request.Context(), clusterID, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取集群连接失败: " + err.Error()})
		return
	}
	namespace := status.Namespace
	if reqCfg, cfgErr := h.savedManagedMonitoringInstallRequest(c.Request.Context(), clusterID); cfgErr == nil {
		namespace = reqCfg.Namespace
	}
	task, reused, err := h.createAddonTask(c.Request.Context(), clusterID, userID, addonKeyMonitoring, "uninstall_managed_monitoring", req.IdempotencyKey, managedMonitoringUninstallTaskSteps(req.DeletePVC))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "创建任务失败: " + err.Error()})
		return
	}
	if !reused && task.Status == "Pending" {
		go h.runManagedMonitoringUninstallTask(uint(clusterID), userID, task.ID, namespace, req.DeletePVC, clientset, dyn)
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": h.addonTaskResponse(task)})
}

func (h *AddonHandler) bindManagedMonitoringInstallRequest(c *gin.Context) (managedMonitoringInstallRequest, bool) {
	var req managedMonitoringInstallRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "请求参数错误: " + err.Error()})
		return req, false
	}
	req = normalizeManagedMonitoringInstallRequest(req)
	if req.PrometheusImage == "" || req.NodeExporterImage == "" || req.KubeStateImage == "" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "errorCode": "IMAGE_REQUIRED", "message": "请选择镜像源或填写完整自定义镜像"})
		return req, false
	}
	if req.StorageType == "pvc" {
		if _, err := resource.ParseQuantity(req.StorageSize); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"code": 400, "errorCode": "STORAGE_SIZE_INVALID", "message": "PVC 容量格式不正确"})
			return req, false
		}
	}
	return req, true
}

func normalizeManagedMonitoringInstallRequest(req managedMonitoringInstallRequest) managedMonitoringInstallRequest {
	req.ImageSource = strings.TrimSpace(req.ImageSource)
	if req.ImageSource == "" {
		req.ImageSource = "official"
	}
	req.PrometheusVersion = firstNonEmpty(strings.TrimSpace(req.PrometheusVersion), managedPrometheusVersionDefault)
	req.NodeExporterVersion = firstNonEmpty(strings.TrimSpace(req.NodeExporterVersion), managedNodeExporterVersionDefault)
	req.KubeStateVersion = firstNonEmpty(strings.TrimSpace(req.KubeStateVersion), kubeStateMetricsVersionDefault)
	req.Namespace = firstNonEmpty(strings.TrimSpace(req.Namespace), managedMonitoringNamespace)
	if req.PrometheusReplicas <= 0 {
		req.PrometheusReplicas = 1
	}
	req.Retention = firstNonEmpty(strings.TrimSpace(req.Retention), managedMonitoringDefaultRetention)
	req.ScrapeInterval = firstNonEmpty(strings.TrimSpace(req.ScrapeInterval), managedMonitoringDefaultScrape)
	req.StorageType = strings.ToLower(strings.TrimSpace(req.StorageType))
	if req.StorageType != "pvc" && req.StorageType != "emptyDir" {
		req.StorageType = "emptyDir"
	}
	req.StorageSize = firstNonEmpty(strings.TrimSpace(req.StorageSize), managedMonitoringDefaultStorageSize)
	if req.SwitchBinding == nil {
		req.SwitchBinding = boolPtr(true)
	}
	switch req.ImageSource {
	case "official":
		req.PrometheusImage = managedPrometheusOfficialImage
		req.NodeExporterImage = managedNodeExporterOfficialImage
		req.KubeStateImage = kubeStateMetricsOfficialImage
	case "china":
		req.PrometheusImage = managedPrometheusChinaImage
		req.NodeExporterImage = managedNodeExporterChinaImage
		req.KubeStateImage = kubeStateMetricsChinaImage
	case "custom":
		req.PrometheusImage = strings.TrimSpace(req.PrometheusImage)
		req.NodeExporterImage = strings.TrimSpace(req.NodeExporterImage)
		req.KubeStateImage = strings.TrimSpace(req.KubeStateImage)
	default:
		req.ImageSource = "official"
		req.PrometheusImage = managedPrometheusOfficialImage
		req.NodeExporterImage = managedNodeExporterOfficialImage
		req.KubeStateImage = kubeStateMetricsOfficialImage
	}
	return req
}

func (h *AddonHandler) savedManagedMonitoringInstallRequest(ctx context.Context, clusterID uint) (managedMonitoringInstallRequest, error) {
	cfg, _, err := h.loadMonitoringAddonConfig(ctx, clusterID)
	if err != nil {
		return managedMonitoringInstallRequest{}, err
	}
	if cfg.Managed == nil || strings.TrimSpace(cfg.Managed.Namespace) == "" {
		return managedMonitoringInstallRequest{}, fmt.Errorf("未找到 OpsHub 托管监控栈的保存配置，无法执行回滚")
	}
	switchBinding := cfg.Managed.SwitchBinding
	req := normalizeManagedMonitoringInstallRequest(managedMonitoringInstallRequest{
		ImageSource:         firstNonEmpty(cfg.Managed.ImageSource, "custom"),
		PrometheusImage:     cfg.Managed.PrometheusImage,
		PrometheusVersion:   managedPrometheusVersionDefault,
		NodeExporterImage:   cfg.Managed.NodeExporterImage,
		NodeExporterVersion: managedNodeExporterVersionDefault,
		KubeStateImage:      cfg.Managed.KubeStateImage,
		KubeStateVersion:    kubeStateMetricsVersionDefault,
		Namespace:           cfg.Managed.Namespace,
		PrometheusReplicas:  cfg.Managed.PrometheusReplicas,
		Retention:           cfg.Managed.Retention,
		ScrapeInterval:      cfg.Managed.ScrapeInterval,
		StorageType:         cfg.Managed.StorageType,
		StorageSize:         cfg.Managed.StorageSize,
		SwitchBinding:       &switchBinding,
	})
	if strings.TrimSpace(cfg.Managed.PrometheusImage) != "" {
		req.PrometheusImage = strings.TrimSpace(cfg.Managed.PrometheusImage)
	}
	if strings.TrimSpace(cfg.Managed.NodeExporterImage) != "" {
		req.NodeExporterImage = strings.TrimSpace(cfg.Managed.NodeExporterImage)
	}
	if strings.TrimSpace(cfg.Managed.KubeStateImage) != "" {
		req.KubeStateImage = strings.TrimSpace(cfg.Managed.KubeStateImage)
	}
	if req.PrometheusImage == "" || req.NodeExporterImage == "" || req.KubeStateImage == "" {
		return managedMonitoringInstallRequest{}, fmt.Errorf("托管监控栈保存配置缺少镜像地址，无法执行回滚")
	}
	return req, nil
}

func (h *AddonHandler) collectManagedMonitoringLifecycle(ctx context.Context, clusterID uint, userID uint, detectDrift bool) (managedMonitoringLifecycleResponse, error) {
	clientset, dyn, err := h.kubeStateMetricsClients(ctx, clusterID, userID)
	if err != nil {
		return managedMonitoringLifecycleResponse{}, err
	}
	req, err := h.savedManagedMonitoringInstallRequest(ctx, clusterID)
	message := ""
	if err != nil {
		cfg, _, cfgErr := h.loadMonitoringAddonConfig(ctx, clusterID)
		if cfgErr != nil {
			return managedMonitoringLifecycleResponse{}, cfgErr
		}
		namespace := managedMonitoringNamespace
		if cfg.Managed != nil && strings.TrimSpace(cfg.Managed.Namespace) != "" {
			namespace = strings.TrimSpace(cfg.Managed.Namespace)
		}
		req = normalizeManagedMonitoringInstallRequest(managedMonitoringInstallRequest{Namespace: namespace})
		message = "未找到完整保存配置；资源清单按当前默认模板做只读检测，回滚不可用。"
	}
	manifest := buildManagedMonitoringManifest(req)
	resources := h.collectManagedMonitoringLifecycleResources(ctx, clientset, dyn, manifest)
	summary := summarizeManagedMonitoringDrift(resources)
	status := managedMonitoringLifecycleStatus(summary)
	if !detectDrift && status == "Clean" {
		status = "Listed"
	}
	return managedMonitoringLifecycleResponse{
		Namespace:   req.Namespace,
		Status:      status,
		Summary:     summary,
		Resources:   resources,
		Message:     message,
		GeneratedAt: time.Now().Format(time.RFC3339),
	}, nil
}

func (h *AddonHandler) collectManagedMonitoringLifecycleResources(ctx context.Context, clientset *kubernetes.Clientset, dyn dynamic.Interface, manifest managedMonitoringManifest) []managedMonitoringLifecycleResource {
	resources := managedMonitoringExpectedLifecycleResources(manifest)
	out := make([]managedMonitoringLifecycleResource, 0, len(resources)+1)
	for _, resource := range resources {
		h.fillManagedMonitoringLifecycleResource(ctx, clientset, dyn, manifest, &resource)
		if !resource.Expected && !resource.Exists {
			continue
		}
		out = append(out, resource)
	}
	return out
}

func managedMonitoringExpectedLifecycleResources(manifest managedMonitoringManifest) []managedMonitoringLifecycleResource {
	namespace := manifest.PrometheusStatefulSet.Namespace
	resources := []managedMonitoringLifecycleResource{
		managedMonitoringLifecycleSpec("Namespace", "", namespace, "stack", false, "keep"),
		managedMonitoringLifecycleSpec("ServiceAccount", namespace, managedMonitoringPrometheusName, "prometheus", true, "delete"),
		managedMonitoringLifecycleSpec("ClusterRole", "", managedMonitoringPrometheusName, "prometheus", true, "delete"),
		managedMonitoringLifecycleSpec("ClusterRoleBinding", "", managedMonitoringPrometheusName, "prometheus", true, "delete"),
		managedMonitoringLifecycleSpec("ConfigMap", namespace, managedMonitoringPrometheusName, "prometheus", true, "delete"),
		managedMonitoringLifecycleSpec("Service", namespace, managedMonitoringPrometheusName, "prometheus", true, "delete"),
		managedMonitoringLifecycleSpec("StatefulSet", namespace, managedMonitoringPrometheusName, "prometheus", true, "delete"),
		managedMonitoringLifecycleSpec("ServiceAccount", namespace, managedMonitoringNodeExporterName, "node-exporter", true, "delete"),
		managedMonitoringLifecycleSpec("ClusterRole", "", managedMonitoringNodeExporterName, "node-exporter", true, "delete"),
		managedMonitoringLifecycleSpec("ClusterRoleBinding", "", managedMonitoringNodeExporterName, "node-exporter", true, "delete"),
		managedMonitoringLifecycleSpec("Service", namespace, managedMonitoringNodeExporterName, "node-exporter", true, "delete"),
		managedMonitoringLifecycleSpec("DaemonSet", namespace, managedMonitoringNodeExporterName, "node-exporter", true, "delete"),
		managedMonitoringLifecycleSpec("ServiceAccount", namespace, kubeStateMetricsName, kubeStateMetricsAppName, true, "delete"),
		managedMonitoringLifecycleSpec("ClusterRole", "", kubeStateMetricsName, kubeStateMetricsAppName, true, "delete"),
		managedMonitoringLifecycleSpec("ClusterRoleBinding", "", kubeStateMetricsName, kubeStateMetricsAppName, true, "delete"),
		managedMonitoringLifecycleSpec("Service", namespace, kubeStateMetricsName, kubeStateMetricsAppName, true, "delete"),
		managedMonitoringLifecycleSpec("Deployment", namespace, kubeStateMetricsName, kubeStateMetricsAppName, true, "delete"),
		managedMonitoringLifecycleSpec("ServiceMonitor", namespace, kubeStateMetricsName, kubeStateMetricsAppName, false, "delete_if_managed"),
	}
	if len(manifest.PrometheusStatefulSet.Spec.VolumeClaimTemplates) > 0 {
		resources = append(resources, managedMonitoringLifecycleSpec("PersistentVolumeClaim", namespace, "data-"+managedMonitoringPrometheusName+"-0", "prometheus", true, "keep"))
	}
	return resources
}

func managedMonitoringLifecycleSpec(kind, namespace, name, component string, expected bool, action string) managedMonitoringLifecycleResource {
	return managedMonitoringLifecycleResource{
		Kind:              kind,
		Namespace:         namespace,
		Name:              name,
		Component:         component,
		Expected:          expected,
		DriftStatus:       "Unknown",
		ActionOnUninstall: action,
	}
}

func (h *AddonHandler) fillManagedMonitoringLifecycleResource(ctx context.Context, clientset *kubernetes.Clientset, dyn dynamic.Interface, manifest managedMonitoringManifest, resource *managedMonitoringLifecycleResource) {
	switch resource.Kind {
	case "Namespace":
		obj, err := clientset.CoreV1().Namespaces().Get(ctx, resource.Name, metav1.GetOptions{})
		h.markManagedMonitoringObject(resource, obj, err, isOpsHubManagedMonitoring)
	case "ServiceAccount":
		obj, err := clientset.CoreV1().ServiceAccounts(resource.Namespace).Get(ctx, resource.Name, metav1.GetOptions{})
		h.markManagedMonitoringObject(resource, obj, err, isOpsHubManagedMonitoring)
	case "ClusterRole":
		obj, err := clientset.RbacV1().ClusterRoles().Get(ctx, resource.Name, metav1.GetOptions{})
		h.markManagedMonitoringObject(resource, obj, err, isOpsHubManagedMonitoring)
		if resource.Exists && resource.ManagedByOpsHub {
			desired := manifest.PrometheusClusterRole
			if resource.Name == managedMonitoringNodeExporterName {
				desired = manifest.NodeExporterClusterRole
			}
			if resource.Name == kubeStateMetricsName {
				desired = manifest.KubeStateMetrics.ClusterRole
			}
			if !reflect.DeepEqual(obj.Rules, desired.Rules) {
				markManagedMonitoringModified(resource, "RBAC rules 与保存模板不一致")
			}
		}
	case "ClusterRoleBinding":
		obj, err := clientset.RbacV1().ClusterRoleBindings().Get(ctx, resource.Name, metav1.GetOptions{})
		h.markManagedMonitoringObject(resource, obj, err, isOpsHubManagedMonitoring)
		if resource.Exists && resource.ManagedByOpsHub {
			desired := manifest.PrometheusClusterRoleBinding
			if resource.Name == managedMonitoringNodeExporterName {
				desired = manifest.NodeExporterClusterRoleBinding
			}
			if resource.Name == kubeStateMetricsName {
				desired = manifest.KubeStateMetrics.ClusterRoleBinding
			}
			if !reflect.DeepEqual(obj.RoleRef, desired.RoleRef) || !reflect.DeepEqual(obj.Subjects, desired.Subjects) {
				markManagedMonitoringModified(resource, "RoleRef 或 Subjects 与保存模板不一致")
			}
		}
	case "ConfigMap":
		obj, err := clientset.CoreV1().ConfigMaps(resource.Namespace).Get(ctx, resource.Name, metav1.GetOptions{})
		h.markManagedMonitoringObject(resource, obj, err, isOpsHubManagedMonitoring)
		if resource.Exists && resource.ManagedByOpsHub && !reflect.DeepEqual(obj.Data, manifest.PrometheusConfigMap.Data) {
			markManagedMonitoringModified(resource, "prometheus.yml 与保存模板不一致")
		}
	case "Service":
		obj, err := clientset.CoreV1().Services(resource.Namespace).Get(ctx, resource.Name, metav1.GetOptions{})
		h.markManagedMonitoringObject(resource, obj, err, isOpsHubManagedMonitoring)
		if resource.Exists && resource.ManagedByOpsHub {
			desired := manifest.PrometheusService
			if resource.Name == managedMonitoringNodeExporterName {
				desired = manifest.NodeExporterService
			}
			if resource.Name == kubeStateMetricsName {
				desired = manifest.KubeStateMetrics.Service
			}
			if !reflect.DeepEqual(obj.Spec.Selector, desired.Spec.Selector) || !servicePortsEquivalent(obj.Spec.Ports, desired.Spec.Ports) {
				markManagedMonitoringModified(resource, "Service selector 或 ports 与保存模板不一致")
			}
		}
	case "StatefulSet":
		obj, err := clientset.AppsV1().StatefulSets(resource.Namespace).Get(ctx, resource.Name, metav1.GetOptions{})
		h.markManagedMonitoringObject(resource, obj, err, isOpsHubManagedMonitoring)
		if resource.Exists && resource.ManagedByOpsHub {
			desired := manifest.PrometheusStatefulSet
			if !int32PtrEqual(obj.Spec.Replicas, desired.Spec.Replicas) {
				markManagedMonitoringModified(resource, "Prometheus 副本数与保存模板不一致")
			} else if containerImage(obj.Spec.Template.Spec.Containers, "prometheus") != containerImage(desired.Spec.Template.Spec.Containers, "prometheus") {
				markManagedMonitoringModified(resource, "Prometheus 镜像与保存模板不一致")
			} else if len(obj.Spec.VolumeClaimTemplates) != len(desired.Spec.VolumeClaimTemplates) {
				markManagedMonitoringModified(resource, "Prometheus 存储类型与保存模板不一致")
			}
		}
	case "DaemonSet":
		obj, err := clientset.AppsV1().DaemonSets(resource.Namespace).Get(ctx, resource.Name, metav1.GetOptions{})
		h.markManagedMonitoringObject(resource, obj, err, isOpsHubManagedMonitoring)
		if resource.Exists && resource.ManagedByOpsHub && containerImage(obj.Spec.Template.Spec.Containers, "node-exporter") != containerImage(manifest.NodeExporterDaemonSet.Spec.Template.Spec.Containers, "node-exporter") {
			markManagedMonitoringModified(resource, "node-exporter 镜像与保存模板不一致")
		}
	case "Deployment":
		obj, err := clientset.AppsV1().Deployments(resource.Namespace).Get(ctx, resource.Name, metav1.GetOptions{})
		h.markManagedMonitoringObject(resource, obj, err, isOpsHubManagedMonitoring)
		if resource.Exists && resource.ManagedByOpsHub {
			if !int32PtrEqual(obj.Spec.Replicas, manifest.KubeStateMetrics.Deployment.Spec.Replicas) {
				markManagedMonitoringModified(resource, "kube-state-metrics 副本数与保存模板不一致")
			} else if containerImage(obj.Spec.Template.Spec.Containers, kubeStateMetricsAppName) != containerImage(manifest.KubeStateMetrics.Deployment.Spec.Template.Spec.Containers, kubeStateMetricsAppName) {
				markManagedMonitoringModified(resource, "kube-state-metrics 镜像与保存模板不一致")
			}
		}
	case "PersistentVolumeClaim":
		obj, err := clientset.CoreV1().PersistentVolumeClaims(resource.Namespace).Get(ctx, resource.Name, metav1.GetOptions{})
		h.markManagedMonitoringObject(resource, obj, err, isOpsHubManagedMonitoring)
	case "ServiceMonitor":
		obj, err := dyn.Resource(serviceMonitorGVR()).Namespace(resource.Namespace).Get(ctx, resource.Name, metav1.GetOptions{})
		h.markManagedMonitoringObject(resource, obj, err, isOpsHubManagedMonitoring)
	}
}

func (h *AddonHandler) markManagedMonitoringObject(resource *managedMonitoringLifecycleResource, obj metav1.Object, err error, managed func(map[string]string, map[string]string) bool) {
	if err != nil {
		if k8serrors.IsNotFound(err) {
			resource.Exists = false
			if resource.Expected {
				resource.DriftStatus = "Missing"
				resource.Message = "资源不存在"
			} else {
				resource.DriftStatus = "Unknown"
				resource.Message = "可选资源不存在"
			}
			return
		}
		resource.DriftStatus = "Unknown"
		resource.Message = err.Error()
		return
	}
	resource.Exists = true
	resource.UID = string(obj.GetUID())
	resource.ManagedByOpsHub = managed(obj.GetLabels(), obj.GetAnnotations())
	if !resource.ManagedByOpsHub {
		resource.DriftStatus = "Unmanaged"
		resource.Message = "资源存在，但不带 OpsHub 管理标记"
		return
	}
	resource.DriftStatus = "Clean"
	resource.Message = "与 OpsHub 管理范围匹配"
}

func markManagedMonitoringModified(resource *managedMonitoringLifecycleResource, message string) {
	resource.DriftStatus = "Modified"
	resource.Message = message
}

func summarizeManagedMonitoringDrift(resources []managedMonitoringLifecycleResource) managedMonitoringDriftSummary {
	summary := managedMonitoringDriftSummary{}
	for _, resource := range resources {
		switch resource.DriftStatus {
		case "Clean":
			summary.Clean++
		case "Modified":
			summary.Modified++
		case "Missing":
			summary.Missing++
		case "Unmanaged":
			summary.Unmanaged++
		default:
			summary.Unknown++
		}
	}
	return summary
}

func managedMonitoringLifecycleStatus(summary managedMonitoringDriftSummary) string {
	switch {
	case summary.Modified > 0:
		return "Modified"
	case summary.Missing > 0:
		return "Missing"
	case summary.Unmanaged > 0:
		return "Unmanaged"
	case summary.Unknown > 0:
		return "Unknown"
	default:
		return "Clean"
	}
}

func servicePortsEquivalent(actual []corev1.ServicePort, desired []corev1.ServicePort) bool {
	if len(actual) != len(desired) {
		return false
	}
	for i := range actual {
		if actual[i].Name != desired[i].Name || actual[i].Port != desired[i].Port || actual[i].Protocol != desired[i].Protocol || actual[i].TargetPort != desired[i].TargetPort {
			return false
		}
	}
	return true
}

func int32PtrEqual(left *int32, right *int32) bool {
	if left == nil || right == nil {
		return left == right
	}
	return *left == *right
}

func containerImage(containers []corev1.Container, name string) string {
	for _, container := range containers {
		if container.Name == name {
			return container.Image
		}
	}
	if len(containers) > 0 {
		return containers[0].Image
	}
	return ""
}

func (h *AddonHandler) collectManagedMonitoringStatus(ctx context.Context, clusterID uint, userID uint) (managedMonitoringStatusData, error) {
	clientset, _, err := h.kubeStateMetricsClients(ctx, clusterID, userID)
	if err != nil {
		return managedMonitoringStatusData{}, err
	}
	cfg, _, _ := h.loadMonitoringAddonConfig(ctx, clusterID)
	namespace := managedMonitoringNamespace
	if cfg.Managed != nil && strings.TrimSpace(cfg.Managed.Namespace) != "" {
		namespace = strings.TrimSpace(cfg.Managed.Namespace)
	}
	now := time.Now()
	data := managedMonitoringStatusData{
		Status:         "Missing",
		Namespace:      namespace,
		ImageSources:   managedMonitoringImageSourceOptions(),
		LastDetectedAt: now.Format(time.RFC3339),
	}
	data.Prometheus = collectManagedPrometheusStatus(ctx, clientset, namespace)
	data.NodeExporter = collectManagedNodeExporterStatus(ctx, clientset, namespace)
	ksm, _ := h.collectKubeStateMetricsStatus(ctx, clusterID, userID)
	data.KubeStateMetrics = ksm
	data.ManagedByOpsHub = data.Prometheus.ManagedByOpsHub || data.NodeExporter.ManagedByOpsHub
	data.Metrics = queryManagedMonitoringMetrics(ctx, clientset, namespace)

	data.Diagnostics = append(data.Diagnostics,
		metricsAPIDiagnosticCheck{Key: "prometheus", Name: "Prometheus", Status: checkStatus(data.Prometheus.Exists && data.Prometheus.ReadyReplicas > 0 && data.Prometheus.EndpointCount > 0), Message: managedPrometheusMessage(data.Prometheus)},
		metricsAPIDiagnosticCheck{Key: "node_exporter", Name: "node-exporter", Status: checkStatus(data.NodeExporter.Exists && data.NodeExporter.ReadyNumber > 0 && data.NodeExporter.EndpointCount > 0), Message: managedNodeExporterMessage(data.NodeExporter)},
		metricsAPIDiagnosticCheck{Key: "kube_state_metrics", Name: "kube-state-metrics", Status: checkStatus(data.KubeStateMetrics.ManagedByOpsHub || data.KubeStateMetrics.Available), Message: kubeStateMetricsDeploymentMessage(data.KubeStateMetrics.Deployment)},
		metricsAPIDiagnosticCheck{Key: "prometheus_ready", Name: "Prometheus Ready", Status: checkStatus(data.Metrics.PrometheusReady), Message: boolQueryMessage(data.Metrics.PrometheusReady)},
		metricsAPIDiagnosticCheck{Key: "node_cpu", Name: "node-exporter CPU", Status: checkStatus(data.Metrics.NodeExporterCPU), Message: boolQueryMessage(data.Metrics.NodeExporterCPU)},
		metricsAPIDiagnosticCheck{Key: "kube_node_info", Name: "kube-state-metrics Node", Status: checkStatus(data.Metrics.KubeNodeInfo), Message: boolQueryMessage(data.Metrics.KubeNodeInfo)},
		metricsAPIDiagnosticCheck{Key: "container_cpu", Name: "cAdvisor 容器 CPU", Status: checkStatus(data.Metrics.ContainerCPU), Message: boolQueryMessage(data.Metrics.ContainerCPU)},
	)

	data.Available = data.Metrics.PrometheusReady && data.Metrics.NodeExporterCPU && data.Metrics.KubeNodeInfo
	switch {
	case data.Available && data.ManagedByOpsHub:
		data.Status = "OpsHubManagedReady"
		data.RecommendedAction = "none"
	case data.ManagedByOpsHub:
		data.Status = "OpsHubManagedDegraded"
		data.RecommendedAction = "repair"
		data.Actions.Repair = true
	case data.Prometheus.Exists || data.NodeExporter.Exists:
		data.Status = "ExternalBroken"
		data.RecommendedAction = "install"
		data.Actions.Install = true
	default:
		data.Status = "Missing"
		data.RecommendedAction = "install"
		data.Actions.Install = true
	}
	return data, nil
}

func collectManagedPrometheusStatus(ctx context.Context, clientset *kubernetes.Clientset, namespace string) managedPrometheusStatus {
	status := managedPrometheusStatus{}
	if cm, err := clientset.CoreV1().ConfigMaps(namespace).Get(ctx, managedMonitoringPrometheusName, metav1.GetOptions{}); err == nil {
		status.ConfigMapExists = true
		status.ManagedByOpsHub = isOpsHubManagedMonitoring(cm.Labels, cm.Annotations)
	}
	if svc, err := clientset.CoreV1().Services(namespace).Get(ctx, managedMonitoringPrometheusName, metav1.GetOptions{}); err == nil {
		status.ServiceExists = true
		status.EndpointCount = endpointCountForService(ctx, clientset, svc.Namespace, svc.Name)
		status.ManagedByOpsHub = status.ManagedByOpsHub || isOpsHubManagedMonitoring(svc.Labels, svc.Annotations)
	}
	ss, err := clientset.AppsV1().StatefulSets(namespace).Get(ctx, managedMonitoringPrometheusName, metav1.GetOptions{})
	if err != nil {
		return status
	}
	status.Exists = true
	status.ReadyReplicas = ss.Status.ReadyReplicas
	status.Replicas = ss.Status.Replicas
	status.ManagedByOpsHub = status.ManagedByOpsHub || isOpsHubManagedMonitoring(ss.Labels, ss.Annotations)
	if len(ss.Spec.Template.Spec.Containers) > 0 {
		status.Image = ss.Spec.Template.Spec.Containers[0].Image
	}
	if len(ss.Spec.VolumeClaimTemplates) > 0 {
		status.StorageType = "pvc"
	} else {
		status.StorageType = "emptyDir"
	}
	return status
}

func collectManagedNodeExporterStatus(ctx context.Context, clientset *kubernetes.Clientset, namespace string) managedNodeExporterStatus {
	status := managedNodeExporterStatus{}
	if svc, err := clientset.CoreV1().Services(namespace).Get(ctx, managedMonitoringNodeExporterName, metav1.GetOptions{}); err == nil {
		status.ServiceExists = true
		status.EndpointCount = endpointCountForService(ctx, clientset, svc.Namespace, svc.Name)
		status.ManagedByOpsHub = isOpsHubManagedMonitoring(svc.Labels, svc.Annotations)
	}
	ds, err := clientset.AppsV1().DaemonSets(namespace).Get(ctx, managedMonitoringNodeExporterName, metav1.GetOptions{})
	if err != nil {
		return status
	}
	status.Exists = true
	status.DesiredNumber = ds.Status.DesiredNumberScheduled
	status.ReadyNumber = ds.Status.NumberReady
	status.AvailableNumber = ds.Status.NumberAvailable
	status.ManagedByOpsHub = status.ManagedByOpsHub || isOpsHubManagedMonitoring(ds.Labels, ds.Annotations)
	if len(ds.Spec.Template.Spec.Containers) > 0 {
		status.Image = ds.Spec.Template.Spec.Containers[0].Image
	}
	return status
}

func queryManagedMonitoringMetrics(ctx context.Context, clientset *kubernetes.Clientset, namespace string) managedMonitoringMetricStatus {
	candidate := managedPrometheusCandidate(namespace)
	ready, _ := prometheusQueryHasData(ctx, clientset, candidate, `up{job="prometheus"}`)
	nodeCPU, _ := prometheusQueryHasData(ctx, clientset, candidate, `count(node_cpu_seconds_total)`)
	nodeMemory, _ := prometheusQueryHasData(ctx, clientset, candidate, `count(node_memory_MemAvailable_bytes)`)
	kubeNode, _ := prometheusQueryHasData(ctx, clientset, candidate, `count(kube_node_info)`)
	kubePod, _ := prometheusQueryHasData(ctx, clientset, candidate, `count(kube_pod_info)`)
	containerCPU, _ := prometheusQueryHasData(ctx, clientset, candidate, `count(container_cpu_usage_seconds_total)`)
	msg := "托管 Prometheus 指标未完全就绪"
	if ready && nodeCPU && kubeNode {
		msg = "托管 Prometheus 核心指标可查询"
	}
	return managedMonitoringMetricStatus{
		PrometheusReady:    ready,
		NodeExporterCPU:    nodeCPU,
		NodeExporterMemory: nodeMemory,
		KubeNodeInfo:       kubeNode,
		KubePodInfo:        kubePod,
		ContainerCPU:       containerCPU,
		Message:            msg,
	}
}

func buildManagedMonitoringManifest(req managedMonitoringInstallRequest) managedMonitoringManifest {
	labels := managedMonitoringLabels("stack")
	promLabels := managedMonitoringLabels("prometheus")
	promSelector := managedMonitoringSelectorLabels("prometheus", managedMonitoringPrometheusName)
	nodeLabels := managedMonitoringLabels("node-exporter")
	nodeSelector := managedMonitoringSelectorLabels("node-exporter", managedMonitoringNodeExporterName)
	prometheusConfig := managedPrometheusConfig(req)
	ksmReq := kubeStateMetricsInstallRequest{
		ImageSource:          req.ImageSource,
		Image:                req.KubeStateImage,
		Version:              req.KubeStateVersion,
		Namespace:            req.Namespace,
		Replicas:             1,
		ScrapeInterval:       req.ScrapeInterval,
		CreateServiceMonitor: boolPtr(false),
	}
	manifest := managedMonitoringManifest{
		Namespace: &corev1.Namespace{
			TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Namespace"},
			ObjectMeta: metav1.ObjectMeta{
				Name:        req.Namespace,
				Labels:      map[string]string{"app.kubernetes.io/part-of": "opshub"},
				Annotations: managedMonitoringAnnotations(),
			},
		},
		PrometheusServiceAccount: &corev1.ServiceAccount{
			TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "ServiceAccount"},
			ObjectMeta: metav1.ObjectMeta{Name: managedMonitoringPrometheusName, Namespace: req.Namespace, Labels: promLabels, Annotations: managedMonitoringAnnotations()},
		},
		PrometheusClusterRole: &rbacv1.ClusterRole{
			TypeMeta:   metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "ClusterRole"},
			ObjectMeta: metav1.ObjectMeta{Name: managedMonitoringPrometheusName, Labels: promLabels, Annotations: managedMonitoringAnnotations()},
			Rules: []rbacv1.PolicyRule{
				{APIGroups: []string{""}, Resources: []string{"nodes", "nodes/proxy", "nodes/metrics", "services", "endpoints", "pods", "namespaces"}, Verbs: []string{"get", "list", "watch"}},
				{APIGroups: []string{"discovery.k8s.io"}, Resources: []string{"endpointslices"}, Verbs: []string{"get", "list", "watch"}},
				{NonResourceURLs: []string{"/metrics"}, Verbs: []string{"get"}},
			},
		},
		PrometheusClusterRoleBinding: &rbacv1.ClusterRoleBinding{
			TypeMeta:   metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "ClusterRoleBinding"},
			ObjectMeta: metav1.ObjectMeta{Name: managedMonitoringPrometheusName, Labels: promLabels, Annotations: managedMonitoringAnnotations()},
			RoleRef:    rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "ClusterRole", Name: managedMonitoringPrometheusName},
			Subjects:   []rbacv1.Subject{{Kind: "ServiceAccount", Name: managedMonitoringPrometheusName, Namespace: req.Namespace}},
		},
		PrometheusConfigMap: &corev1.ConfigMap{
			TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "ConfigMap"},
			ObjectMeta: metav1.ObjectMeta{
				Name:        managedMonitoringPrometheusName,
				Namespace:   req.Namespace,
				Labels:      promLabels,
				Annotations: managedMonitoringAnnotations(),
			},
			Data: map[string]string{"prometheus.yml": prometheusConfig},
		},
		PrometheusService: &corev1.Service{
			TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Service"},
			ObjectMeta: metav1.ObjectMeta{
				Name:        managedMonitoringPrometheusName,
				Namespace:   req.Namespace,
				Labels:      promLabels,
				Annotations: managedMonitoringAnnotations(),
			},
			Spec: corev1.ServiceSpec{Selector: promSelector, Ports: []corev1.ServicePort{{Name: "web", Protocol: corev1.ProtocolTCP, Port: 9090, TargetPort: intstr.FromString("web")}}},
		},
		PrometheusStatefulSet: buildManagedPrometheusStatefulSet(req, promLabels, promSelector, prometheusConfig),
		NodeExporterServiceAccount: &corev1.ServiceAccount{
			TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "ServiceAccount"},
			ObjectMeta: metav1.ObjectMeta{Name: managedMonitoringNodeExporterName, Namespace: req.Namespace, Labels: nodeLabels, Annotations: managedMonitoringAnnotations()},
		},
		NodeExporterClusterRole: &rbacv1.ClusterRole{
			TypeMeta:   metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "ClusterRole"},
			ObjectMeta: metav1.ObjectMeta{Name: managedMonitoringNodeExporterName, Labels: nodeLabels, Annotations: managedMonitoringAnnotations()},
			Rules: []rbacv1.PolicyRule{
				{APIGroups: []string{""}, Resources: []string{"nodes"}, Verbs: []string{"get", "list", "watch"}},
			},
		},
		NodeExporterClusterRoleBinding: &rbacv1.ClusterRoleBinding{
			TypeMeta:   metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "ClusterRoleBinding"},
			ObjectMeta: metav1.ObjectMeta{Name: managedMonitoringNodeExporterName, Labels: nodeLabels, Annotations: managedMonitoringAnnotations()},
			RoleRef:    rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "ClusterRole", Name: managedMonitoringNodeExporterName},
			Subjects:   []rbacv1.Subject{{Kind: "ServiceAccount", Name: managedMonitoringNodeExporterName, Namespace: req.Namespace}},
		},
		NodeExporterService: &corev1.Service{
			TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Service"},
			ObjectMeta: metav1.ObjectMeta{
				Name:        managedMonitoringNodeExporterName,
				Namespace:   req.Namespace,
				Labels:      nodeLabels,
				Annotations: mergeStringMap(managedMonitoringAnnotations(), map[string]string{"prometheus.io/scrape": "true", "prometheus.io/port": "9100", "prometheus.io/path": "/metrics"}),
			},
			Spec: corev1.ServiceSpec{Selector: nodeSelector, Ports: []corev1.ServicePort{{Name: "metrics", Protocol: corev1.ProtocolTCP, Port: 9100, TargetPort: intstr.FromString("metrics")}}},
		},
		NodeExporterDaemonSet: buildManagedNodeExporterDaemonSet(req, nodeLabels, nodeSelector),
		KubeStateMetrics:      buildKubeStateMetricsManifest(ksmReq, false, map[string]string{}),
	}
	manifest.Namespace.Labels = mergeStringMap(manifest.Namespace.Labels, labels)
	return manifest
}

func buildManagedPrometheusStatefulSet(req managedMonitoringInstallRequest, labels, selector map[string]string, prometheusConfig string) *appsv1.StatefulSet {
	runAsUser := int64(65534)
	fsGroup := int64(65534)
	volumes := []corev1.Volume{
		{Name: "config", VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: managedMonitoringPrometheusName}}}},
	}
	volumeMounts := []corev1.VolumeMount{
		{Name: "config", MountPath: "/etc/prometheus"},
		{Name: "data", MountPath: "/prometheus"},
	}
	claimTemplates := []corev1.PersistentVolumeClaim{}
	if req.StorageType == "pvc" {
		claimTemplates = append(claimTemplates, corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: "data", Labels: labels, Annotations: managedMonitoringAnnotations()},
			Spec: corev1.PersistentVolumeClaimSpec{
				AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
				Resources:   corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse(req.StorageSize)}},
			},
		})
	} else {
		volumes = append(volumes, corev1.Volume{Name: "data", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}})
	}
	return &appsv1.StatefulSet{
		TypeMeta:   metav1.TypeMeta{APIVersion: "apps/v1", Kind: "StatefulSet"},
		ObjectMeta: metav1.ObjectMeta{Name: managedMonitoringPrometheusName, Namespace: req.Namespace, Labels: labels, Annotations: managedMonitoringAnnotations()},
		Spec: appsv1.StatefulSetSpec{
			ServiceName: managedMonitoringPrometheusName,
			Replicas:    &req.PrometheusReplicas,
			Selector:    &metav1.LabelSelector{MatchLabels: selector},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: mergeStringMap(labels, selector), Annotations: mergeStringMap(managedMonitoringAnnotations(), map[string]string{"opshub.io/config-hash": manifestHash(prometheusConfig)})},
				Spec: corev1.PodSpec{
					ServiceAccountName: managedMonitoringPrometheusName,
					SecurityContext:    &corev1.PodSecurityContext{RunAsNonRoot: boolPtr(true), RunAsUser: &runAsUser, FSGroup: &fsGroup},
					Containers: []corev1.Container{{
						Name:            "prometheus",
						Image:           req.PrometheusImage,
						ImagePullPolicy: corev1.PullIfNotPresent,
						Args: []string{
							"--config.file=/etc/prometheus/prometheus.yml",
							"--storage.tsdb.path=/prometheus",
							"--storage.tsdb.retention.time=" + req.Retention,
							"--web.enable-lifecycle",
						},
						Ports:          []corev1.ContainerPort{{Name: "web", ContainerPort: 9090, Protocol: corev1.ProtocolTCP}},
						ReadinessProbe: httpProbe("/-/ready", "web"),
						LivenessProbe:  httpProbe("/-/healthy", "web"),
						Resources: corev1.ResourceRequirements{
							Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("200m"), corev1.ResourceMemory: resource.MustParse("512Mi")},
							Limits:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1000m"), corev1.ResourceMemory: resource.MustParse("2Gi")},
						},
						VolumeMounts: volumeMounts,
					}},
					Volumes: volumes,
				},
			},
			VolumeClaimTemplates: claimTemplates,
		},
	}
}

func buildManagedNodeExporterDaemonSet(req managedMonitoringInstallRequest, labels, selector map[string]string) *appsv1.DaemonSet {
	runAsUser := int64(65534)
	return &appsv1.DaemonSet{
		TypeMeta:   metav1.TypeMeta{APIVersion: "apps/v1", Kind: "DaemonSet"},
		ObjectMeta: metav1.ObjectMeta{Name: managedMonitoringNodeExporterName, Namespace: req.Namespace, Labels: labels, Annotations: managedMonitoringAnnotations()},
		Spec: appsv1.DaemonSetSpec{
			Selector: &metav1.LabelSelector{MatchLabels: selector},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: mergeStringMap(labels, selector), Annotations: managedMonitoringAnnotations()},
				Spec: corev1.PodSpec{
					ServiceAccountName: managedMonitoringNodeExporterName,
					HostPID:            true,
					NodeSelector:       map[string]string{"kubernetes.io/os": "linux"},
					Tolerations:        []corev1.Toleration{{Operator: corev1.TolerationOpExists}},
					Containers: []corev1.Container{{
						Name:            "node-exporter",
						Image:           req.NodeExporterImage,
						ImagePullPolicy: corev1.PullIfNotPresent,
						Args: []string{
							"--path.procfs=/host/proc",
							"--path.sysfs=/host/sys",
							"--path.rootfs=/host/root",
							"--collector.filesystem.mount-points-exclude=^/(dev|proc|sys|var/lib/docker/.+|var/lib/kubelet/.+)($|/)",
							"--collector.filesystem.fs-types-exclude=^(autofs|binfmt_misc|bpf|cgroup2?|configfs|debugfs|devpts|devtmpfs|fusectl|hugetlbfs|iso9660|mqueue|nsfs|overlay|proc|procfs|pstore|rpc_pipefs|securityfs|selinuxfs|squashfs|sysfs|tracefs)$",
						},
						Ports: []corev1.ContainerPort{{Name: "metrics", ContainerPort: 9100, Protocol: corev1.ProtocolTCP}},
						Resources: corev1.ResourceRequirements{
							Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("50m"), corev1.ResourceMemory: resource.MustParse("64Mi")},
							Limits:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("200m"), corev1.ResourceMemory: resource.MustParse("128Mi")},
						},
						SecurityContext: &corev1.SecurityContext{
							AllowPrivilegeEscalation: boolPtr(false),
							ReadOnlyRootFilesystem:   boolPtr(true),
							RunAsNonRoot:             boolPtr(true),
							RunAsUser:                &runAsUser,
						},
						VolumeMounts: []corev1.VolumeMount{
							{Name: "proc", MountPath: "/host/proc", ReadOnly: true},
							{Name: "sys", MountPath: "/host/sys", ReadOnly: true},
							{Name: "root", MountPath: "/host/root", ReadOnly: true, MountPropagation: mountPropagationPtr(corev1.MountPropagationHostToContainer)},
						},
					}},
					Volumes: []corev1.Volume{
						{Name: "proc", VolumeSource: corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: "/proc"}}},
						{Name: "sys", VolumeSource: corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: "/sys"}}},
						{Name: "root", VolumeSource: corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: "/"}}},
					},
				},
			},
		},
	}
}

func managedPrometheusConfig(req managedMonitoringInstallRequest) string {
	return fmt.Sprintf(`global:
  scrape_interval: %s
  evaluation_interval: %s
scrape_configs:
  - job_name: prometheus
    static_configs:
      - targets: ["localhost:9090"]
  - job_name: node-exporter
    kubernetes_sd_configs:
      - role: endpoints
        namespaces:
          names: ["%s"]
    relabel_configs:
      - source_labels: [__meta_kubernetes_service_label_opshub_io_component]
        regex: node-exporter
        action: keep
      - source_labels: [__meta_kubernetes_endpoint_port_name]
        regex: metrics
        action: keep
      - source_labels: [__meta_kubernetes_endpoint_node_name]
        target_label: node
      - source_labels: [__meta_kubernetes_endpoint_node_name]
        target_label: instance
  - job_name: kube-state-metrics
    kubernetes_sd_configs:
      - role: endpoints
        namespaces:
          names: ["%s"]
    relabel_configs:
      - source_labels: [__meta_kubernetes_service_label_opshub_io_component]
        regex: kube-state-metrics
        action: keep
      - source_labels: [__meta_kubernetes_endpoint_port_name]
        regex: http-metrics
        action: keep
  - job_name: kubernetes-cadvisor
    scheme: https
    bearer_token_file: /var/run/secrets/kubernetes.io/serviceaccount/token
    tls_config:
      insecure_skip_verify: true
    kubernetes_sd_configs:
      - role: node
    relabel_configs:
      - target_label: __address__
        replacement: kubernetes.default.svc:443
      - source_labels: [__meta_kubernetes_node_name]
        regex: (.+)
        target_label: __metrics_path__
        replacement: /api/v1/nodes/${1}/proxy/metrics/cadvisor
      - source_labels: [__meta_kubernetes_node_name]
        target_label: node
`, req.ScrapeInterval, req.ScrapeInterval, req.Namespace, req.Namespace)
}

func managedMonitoringManifestYAML(manifest managedMonitoringManifest) (string, error) {
	objects := []any{
		manifest.Namespace,
		manifest.PrometheusServiceAccount,
		manifest.PrometheusClusterRole,
		manifest.PrometheusClusterRoleBinding,
		manifest.PrometheusConfigMap,
		manifest.PrometheusService,
		manifest.PrometheusStatefulSet,
		manifest.NodeExporterServiceAccount,
		manifest.NodeExporterClusterRole,
		manifest.NodeExporterClusterRoleBinding,
		manifest.NodeExporterService,
		manifest.NodeExporterDaemonSet,
		manifest.KubeStateMetrics.ServiceAccount,
		manifest.KubeStateMetrics.ClusterRole,
		manifest.KubeStateMetrics.ClusterRoleBinding,
		manifest.KubeStateMetrics.Service,
		manifest.KubeStateMetrics.Deployment,
	}
	parts := make([]string, 0, len(objects))
	for _, object := range objects {
		out, err := yaml.Marshal(object)
		if err != nil {
			return "", err
		}
		parts = append(parts, strings.TrimSpace(string(out)))
	}
	return strings.Join(parts, "\n---\n") + "\n", nil
}

func (h *AddonHandler) runManagedMonitoringInstallTask(clusterID uint, userID uint, taskPK uint64, req managedMonitoringInstallRequest, status managedMonitoringStatusData, clientset *kubernetes.Clientset) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	task := h.loadAddonTask(ctx, taskPK)
	if task == nil {
		return
	}
	h.markTaskRunning(ctx, task, "validate", 5, "校验托管监控栈安装参数")
	if !(*req.SwitchBinding) && status.Prometheus.Exists {
		h.failAddonTask(ctx, task, "已存在托管 Prometheus，但未确认切换绑定")
		return
	}
	h.updateAddonTaskStep(ctx, task, "validate", "succeeded", "安装参数已校验", 10)

	manifest := buildManagedMonitoringManifest(req)
	if err := h.applyManagedMonitoringPrometheus(ctx, clientset, manifest); err != nil {
		h.failAddonTask(ctx, task, "应用 Prometheus 资源失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "apply_prometheus", "succeeded", "Prometheus RBAC / ConfigMap / StatefulSet 已应用", 35)

	if err := h.applyManagedMonitoringNodeExporter(ctx, clientset, manifest); err != nil {
		h.failAddonTask(ctx, task, "应用 node-exporter 资源失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "apply_node_exporter", "succeeded", "node-exporter DaemonSet 已应用", 55)

	if err := h.applyKubeStateMetricsRBAC(ctx, clientset, manifest.KubeStateMetrics); err != nil {
		h.failAddonTask(ctx, task, "应用 kube-state-metrics RBAC 失败: "+err.Error())
		return
	}
	if err := h.applyKubeStateMetricsWorkload(ctx, clientset, manifest.KubeStateMetrics); err != nil {
		h.failAddonTask(ctx, task, "应用 kube-state-metrics 工作负载失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "apply_kube_state_metrics", "succeeded", "kube-state-metrics 已应用", 70)

	h.updateAddonTaskStep(ctx, task, "wait_ready", "running", "等待 Prometheus、node-exporter 和 kube-state-metrics 指标就绪", 75)
	if err := h.waitManagedMonitoringReady(ctx, clientset, req.Namespace); err != nil {
		h.updateAddonTaskStep(ctx, task, "wait_ready", "failed", err.Error(), 90)
		_ = h.persistManagedMonitoringAddon(ctx, clusterID, userID, req, "OpsHubManagedDegraded", "")
		h.failAddonTask(ctx, task, "等待托管监控栈就绪超时: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "wait_ready", "succeeded", "托管 Prometheus 核心指标已就绪", 92)

	manifestYAML, _ := managedMonitoringManifestYAML(manifest)
	hash := manifestHash(manifestYAML)
	if err := h.persistManagedMonitoringAddon(ctx, clusterID, userID, req, "OpsHubManagedReady", hash); err != nil {
		h.failAddonTask(ctx, task, "保存套件状态失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "persist", "succeeded", "套件状态和托管 Prometheus 绑定已保存", 100)
	h.finishAddonTask(ctx, task, "Succeeded", "")
}

func (h *AddonHandler) runManagedMonitoringRollbackTask(clusterID uint, userID uint, taskPK uint64, req managedMonitoringInstallRequest, clientset *kubernetes.Clientset) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	task := h.loadAddonTask(ctx, taskPK)
	if task == nil {
		return
	}
	h.markTaskRunning(ctx, task, "validate", 5, "读取最近一次保存的托管监控栈配置")
	h.updateAddonTaskStep(ctx, task, "validate", "succeeded", "将按保存配置重新应用 Prometheus、node-exporter 和 kube-state-metrics", 10)

	manifest := buildManagedMonitoringManifest(req)
	if err := h.applyManagedMonitoringPrometheus(ctx, clientset, manifest); err != nil {
		h.failAddonTask(ctx, task, "回滚 Prometheus 资源失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "apply_prometheus", "succeeded", "Prometheus 已恢复到保存配置", 35)

	if err := h.applyManagedMonitoringNodeExporter(ctx, clientset, manifest); err != nil {
		h.failAddonTask(ctx, task, "回滚 node-exporter 资源失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "apply_node_exporter", "succeeded", "node-exporter 已恢复到保存配置", 55)

	if err := h.applyKubeStateMetricsRBAC(ctx, clientset, manifest.KubeStateMetrics); err != nil {
		h.failAddonTask(ctx, task, "回滚 kube-state-metrics RBAC 失败: "+err.Error())
		return
	}
	if err := h.applyKubeStateMetricsWorkload(ctx, clientset, manifest.KubeStateMetrics); err != nil {
		h.failAddonTask(ctx, task, "回滚 kube-state-metrics 工作负载失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "apply_kube_state_metrics", "succeeded", "kube-state-metrics 已恢复到保存配置", 70)

	h.updateAddonTaskStep(ctx, task, "wait_ready", "running", "等待回滚后的核心指标就绪", 75)
	if err := h.waitManagedMonitoringReady(ctx, clientset, req.Namespace); err != nil {
		h.updateAddonTaskStep(ctx, task, "wait_ready", "failed", err.Error(), 90)
		_ = h.persistManagedMonitoringAddon(ctx, clusterID, userID, req, "OpsHubManagedDegraded", "")
		h.failAddonTask(ctx, task, "等待回滚后托管监控栈就绪超时: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "wait_ready", "succeeded", "回滚后的核心指标已就绪", 92)

	manifestYAML, _ := managedMonitoringManifestYAML(manifest)
	hash := manifestHash(manifestYAML)
	if err := h.persistManagedMonitoringAddon(ctx, clusterID, userID, req, "OpsHubManagedReady", hash); err != nil {
		h.failAddonTask(ctx, task, "保存回滚状态失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "persist", "succeeded", "套件状态已保存", 100)
	h.finishAddonTask(ctx, task, "Succeeded", "")
}

func (h *AddonHandler) runManagedMonitoringUninstallTask(clusterID uint, userID uint, taskPK uint64, namespace string, deletePVC bool, clientset *kubernetes.Clientset, dyn dynamic.Interface) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	task := h.loadAddonTask(ctx, taskPK)
	if task == nil {
		return
	}
	h.markTaskRunning(ctx, task, "validate", 5, "校验托管监控栈卸载范围")
	h.updateAddonTaskStep(ctx, task, "validate", "succeeded", "仅删除 OpsHub 管理标记匹配的托管监控栈资源，命名空间默认保留", 15)

	if err := deleteServiceMonitorIfManaged(ctx, dyn, namespace, kubeStateMetricsName); err != nil {
		h.failAddonTask(ctx, task, "删除 kube-state-metrics ServiceMonitor 失败: "+err.Error())
		return
	}
	if err := h.deleteManagedMonitoringWorkloads(ctx, clientset, namespace); err != nil {
		h.failAddonTask(ctx, task, "删除托管监控工作负载失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "delete_workloads", "succeeded", "Prometheus / node-exporter / kube-state-metrics 工作负载已处理", 45)

	if err := h.deleteManagedMonitoringServicesAndConfig(ctx, clientset, namespace); err != nil {
		h.failAddonTask(ctx, task, "删除 Service / ConfigMap 失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "delete_services", "succeeded", "Service / ConfigMap 已处理", 60)

	if err := h.deleteManagedMonitoringRBAC(ctx, clientset, namespace); err != nil {
		h.failAddonTask(ctx, task, "删除 RBAC 失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "delete_rbac", "succeeded", "RBAC 和 ServiceAccount 已处理", 75)

	if deletePVC {
		if err := deletePersistentVolumeClaimIfManagedMonitoring(ctx, clientset, namespace, "data-"+managedMonitoringPrometheusName+"-0"); err != nil {
			h.failAddonTask(ctx, task, "删除 Prometheus PVC 失败: "+err.Error())
			return
		}
		h.updateAddonTaskStep(ctx, task, "delete_pvc", "succeeded", "Prometheus PVC 已处理", 88)
	} else {
		h.updateAddonTaskStep(ctx, task, "delete_pvc", "succeeded", "Prometheus PVC 保留", 88)
	}

	if err := h.markManagedMonitoringAddonUninstalled(ctx, clusterID, userID); err != nil {
		h.failAddonTask(ctx, task, "保存卸载状态失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "persist", "succeeded", "套件状态已保存并解除托管 Prometheus 绑定", 100)
	h.finishAddonTask(ctx, task, "Succeeded", "")
}

func (h *AddonHandler) applyManagedMonitoringPrometheus(ctx context.Context, clientset *kubernetes.Clientset, manifest managedMonitoringManifest) error {
	if err := upsertNamespace(ctx, clientset, manifest.Namespace); err != nil {
		return err
	}
	if err := upsertServiceAccount(ctx, clientset, manifest.PrometheusServiceAccount); err != nil {
		return err
	}
	if err := upsertClusterRole(ctx, clientset, manifest.PrometheusClusterRole); err != nil {
		return err
	}
	if err := upsertClusterRoleBinding(ctx, clientset, manifest.PrometheusClusterRoleBinding); err != nil {
		return err
	}
	if err := upsertConfigMap(ctx, clientset, manifest.PrometheusConfigMap); err != nil {
		return err
	}
	if err := upsertService(ctx, clientset, manifest.PrometheusService); err != nil {
		return err
	}
	return upsertStatefulSet(ctx, clientset, manifest.PrometheusStatefulSet)
}

func (h *AddonHandler) applyManagedMonitoringNodeExporter(ctx context.Context, clientset *kubernetes.Clientset, manifest managedMonitoringManifest) error {
	if err := upsertServiceAccount(ctx, clientset, manifest.NodeExporterServiceAccount); err != nil {
		return err
	}
	if err := upsertClusterRole(ctx, clientset, manifest.NodeExporterClusterRole); err != nil {
		return err
	}
	if err := upsertClusterRoleBinding(ctx, clientset, manifest.NodeExporterClusterRoleBinding); err != nil {
		return err
	}
	if err := upsertService(ctx, clientset, manifest.NodeExporterService); err != nil {
		return err
	}
	return upsertDaemonSet(ctx, clientset, manifest.NodeExporterDaemonSet)
}

func (h *AddonHandler) deleteManagedMonitoringWorkloads(ctx context.Context, clientset *kubernetes.Clientset, namespace string) error {
	if err := deleteStatefulSetIfManagedMonitoring(ctx, clientset, namespace, managedMonitoringPrometheusName); err != nil {
		return err
	}
	if err := deleteDaemonSetIfManagedMonitoring(ctx, clientset, namespace, managedMonitoringNodeExporterName); err != nil {
		return err
	}
	return deleteDeploymentIfManagedMonitoring(ctx, clientset, namespace, kubeStateMetricsName)
}

func (h *AddonHandler) deleteManagedMonitoringServicesAndConfig(ctx context.Context, clientset *kubernetes.Clientset, namespace string) error {
	if err := deleteServiceIfManagedMonitoring(ctx, clientset, namespace, managedMonitoringPrometheusName); err != nil {
		return err
	}
	if err := deleteServiceIfManagedMonitoring(ctx, clientset, namespace, managedMonitoringNodeExporterName); err != nil {
		return err
	}
	if err := deleteServiceIfManagedMonitoring(ctx, clientset, namespace, kubeStateMetricsName); err != nil {
		return err
	}
	return deleteConfigMapIfManagedMonitoring(ctx, clientset, namespace, managedMonitoringPrometheusName)
}

func (h *AddonHandler) deleteManagedMonitoringRBAC(ctx context.Context, clientset *kubernetes.Clientset, namespace string) error {
	names := []string{managedMonitoringPrometheusName, managedMonitoringNodeExporterName, kubeStateMetricsName}
	for _, name := range names {
		if err := deleteServiceAccountIfManagedMonitoring(ctx, clientset, namespace, name); err != nil {
			return err
		}
		if err := deleteClusterRoleBindingIfManagedMonitoring(ctx, clientset, name); err != nil {
			return err
		}
		if err := deleteClusterRoleIfManagedMonitoring(ctx, clientset, name); err != nil {
			return err
		}
	}
	return nil
}

func (h *AddonHandler) waitManagedMonitoringReady(ctx context.Context, clientset *kubernetes.Clientset, namespace string) error {
	if err := wait.PollUntilContextTimeout(ctx, 3*time.Second, 120*time.Second, true, func(ctx context.Context) (bool, error) {
		ss, err := clientset.AppsV1().StatefulSets(namespace).Get(ctx, managedMonitoringPrometheusName, metav1.GetOptions{})
		if err != nil {
			return false, nil
		}
		return ss.Status.ReadyReplicas > 0 && endpointCountForService(ctx, clientset, namespace, managedMonitoringPrometheusName) > 0, nil
	}); err != nil {
		return fmt.Errorf("Prometheus 未就绪: %w", err)
	}
	if err := wait.PollUntilContextTimeout(ctx, 3*time.Second, 120*time.Second, true, func(ctx context.Context) (bool, error) {
		ds, err := clientset.AppsV1().DaemonSets(namespace).Get(ctx, managedMonitoringNodeExporterName, metav1.GetOptions{})
		if err != nil {
			return false, nil
		}
		return ds.Status.DesiredNumberScheduled > 0 && ds.Status.NumberReady > 0 && endpointCountForService(ctx, clientset, namespace, managedMonitoringNodeExporterName) > 0, nil
	}); err != nil {
		return fmt.Errorf("node-exporter 未就绪: %w", err)
	}
	if err := wait.PollUntilContextTimeout(ctx, 3*time.Second, 120*time.Second, true, func(ctx context.Context) (bool, error) {
		status := h.collectKubeStateMetricsService(ctx, clientset, namespace)
		return status.Exists && status.EndpointCount > 0, nil
	}); err != nil {
		return fmt.Errorf("kube-state-metrics 未就绪: %w", err)
	}
	return wait.PollUntilContextTimeout(ctx, 5*time.Second, 180*time.Second, true, func(ctx context.Context) (bool, error) {
		metrics := queryManagedMonitoringMetrics(ctx, clientset, namespace)
		return metrics.PrometheusReady && metrics.NodeExporterCPU && metrics.KubeNodeInfo, nil
	})
}

func (h *AddonHandler) persistManagedMonitoringAddon(ctx context.Context, clusterID uint, userID uint, req managedMonitoringInstallRequest, status string, hash string) error {
	cfg, _, err := h.loadMonitoringAddonConfig(ctx, clusterID)
	if err != nil {
		return err
	}
	cfg.Managed = &managedMonitoringAddonConfig{
		ImageSource:        req.ImageSource,
		PrometheusImage:    req.PrometheusImage,
		NodeExporterImage:  req.NodeExporterImage,
		KubeStateImage:     req.KubeStateImage,
		Namespace:          req.Namespace,
		PrometheusReplicas: req.PrometheusReplicas,
		Retention:          req.Retention,
		ScrapeInterval:     req.ScrapeInterval,
		StorageType:        req.StorageType,
		StorageSize:        req.StorageSize,
		SwitchBinding:      req.SwitchBinding != nil && *req.SwitchBinding,
		InstalledBy:        userID,
		InstalledAt:        time.Now().Format(time.RFC3339),
		LastTestedAt:       time.Now().Format(time.RFC3339),
	}
	cfg.KubeStateMetrics = &kubeStateMetricsAddonConfig{
		ImageSource:          req.ImageSource,
		Image:                req.KubeStateImage,
		Version:              req.KubeStateVersion,
		Namespace:            req.Namespace,
		Replicas:             1,
		ScrapeInterval:       req.ScrapeInterval,
		CreateServiceMonitor: false,
		InstalledBy:          userID,
		InstalledAt:          time.Now().Format(time.RFC3339),
		LastTestedAt:         time.Now().Format(time.RFC3339),
	}
	if req.SwitchBinding != nil && *req.SwitchBinding {
		cfg.Prometheus = &prometheusBindingConfig{
			Bound:        true,
			AccessMode:   "kube_api_proxy",
			Namespace:    req.Namespace,
			ServiceName:  managedMonitoringPrometheusName,
			ServicePort:  9090,
			PortName:     "web",
			LogicalURL:   fmt.Sprintf("http://%s.%s.svc:9090", managedMonitoringPrometheusName, req.Namespace),
			Type:         "opshub-managed",
			Source:       "managed_internal",
			LabelMapping: map[string]string{"nodeCpuLabel": "node"},
			BoundBy:      userID,
			BoundAt:      time.Now().Format(time.RFC3339),
			LastTestedAt: time.Now().Format(time.RFC3339),
		}
	}
	configJSON, _ := json.Marshal(cfg)
	summaryJSON, _ := json.Marshal(addonSummary{MetricsAPI: "available", Prometheus: "bound", Grafana: "disabled"})
	componentJSON, _ := json.Marshal(map[string]string{
		"prometheus":         req.PrometheusVersion,
		"node-exporter":      req.NodeExporterVersion,
		"kube-state-metrics": req.KubeStateVersion,
	})
	resourcesJSON, _ := json.Marshal(managedMonitoringResourcePlans(req))
	now := time.Now()
	namespace := req.Namespace
	version := managedMonitoringVersionDefault
	addonVersion := managedMonitoringVersionDefault
	manifestRevision := managedMonitoringManifestRevision
	values := map[string]any{
		"display_name":            addonNameMonitoring,
		"mode":                    "managed",
		"status":                  status,
		"namespace":               namespace,
		"version":                 version,
		"addon_version":           addonVersion,
		"manifest_revision":       manifestRevision,
		"component_versions_json": string(componentJSON),
		"config_json":             string(configJSON),
		"summary_json":            string(summaryJSON),
		"applied_resources_json":  string(resourcesJSON),
		"field_manager":           managedMonitoringFieldManager,
		"last_detected_at":        now,
		"installed_by":            userID,
		"updated_at":              now,
	}
	if hash != "" {
		values["last_applied_hash"] = hash
	}
	var existing k8smodel.ClusterAddon
	err = h.db.WithContext(ctx).Where("cluster_id = ? AND addon_key = ?", clusterID, addonKeyMonitoring).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		addon := k8smodel.ClusterAddon{
			ClusterID:             uint64(clusterID),
			AddonKey:              addonKeyMonitoring,
			DisplayName:           addonNameMonitoring,
			Mode:                  "managed",
			Status:                status,
			Namespace:             &namespace,
			Version:               &version,
			AddonVersion:          &addonVersion,
			ManifestRevision:      &manifestRevision,
			ComponentVersionsJSON: string(componentJSON),
			ConfigJSON:            string(configJSON),
			SummaryJSON:           string(summaryJSON),
			AppliedResourcesJSON:  string(resourcesJSON),
			FieldManager:          managedMonitoringFieldManager,
			LastDetectedAt:        &now,
			InstalledBy:           uint64(userID),
		}
		if hash != "" {
			addon.LastAppliedHash = &hash
		}
		return h.db.WithContext(ctx).Create(&addon).Error
	}
	if err != nil {
		return err
	}
	return h.db.WithContext(ctx).Model(&existing).Updates(values).Error
}

func managedMonitoringInstallTaskSteps() []addonTaskStep {
	return []addonTaskStep{
		{Key: "validate", Name: "校验参数", Status: "pending"},
		{Key: "apply_prometheus", Name: "应用 Prometheus", Status: "pending"},
		{Key: "apply_node_exporter", Name: "应用 node-exporter", Status: "pending"},
		{Key: "apply_kube_state_metrics", Name: "应用 kube-state-metrics", Status: "pending"},
		{Key: "wait_ready", Name: "等待核心指标", Status: "pending"},
		{Key: "persist", Name: "保存套件状态", Status: "pending"},
	}
}

func managedMonitoringRollbackTaskSteps() []addonTaskStep {
	return []addonTaskStep{
		{Key: "validate", Name: "读取保存配置", Status: "pending"},
		{Key: "apply_prometheus", Name: "回滚 Prometheus", Status: "pending"},
		{Key: "apply_node_exporter", Name: "回滚 node-exporter", Status: "pending"},
		{Key: "apply_kube_state_metrics", Name: "回滚 kube-state-metrics", Status: "pending"},
		{Key: "wait_ready", Name: "等待核心指标", Status: "pending"},
		{Key: "persist", Name: "保存套件状态", Status: "pending"},
	}
}

func managedMonitoringUninstallTaskSteps(deletePVC bool) []addonTaskStep {
	deletePVCName := "保留 PVC"
	if deletePVC {
		deletePVCName = "删除 PVC"
	}
	return []addonTaskStep{
		{Key: "validate", Name: "校验卸载范围", Status: "pending"},
		{Key: "delete_workloads", Name: "删除工作负载", Status: "pending"},
		{Key: "delete_services", Name: "删除 Service / ConfigMap", Status: "pending"},
		{Key: "delete_rbac", Name: "删除 RBAC", Status: "pending"},
		{Key: "delete_pvc", Name: deletePVCName, Status: "pending"},
		{Key: "persist", Name: "保存套件状态", Status: "pending"},
	}
}

func (h *AddonHandler) markManagedMonitoringAddonUninstalled(ctx context.Context, clusterID uint, userID uint) error {
	cfg, _, err := h.loadMonitoringAddonConfig(ctx, clusterID)
	if err != nil {
		return err
	}
	cfg.Managed = nil
	cfg.KubeStateMetrics = nil
	if cfg.Prometheus != nil && cfg.Prometheus.Source == "managed_internal" {
		cfg.Prometheus = &prometheusBindingConfig{Bound: false}
	}
	configJSON, _ := json.Marshal(cfg)
	prometheusText := "unbound"
	mode := addonModeRealtime
	status := addonStatusRealtimeOnly
	if cfg.Prometheus != nil && cfg.Prometheus.Bound {
		prometheusText = "bound"
		mode = addonModeExternal
		status = addonStatusReady
	}
	summaryJSON, _ := json.Marshal(addonSummary{MetricsAPI: "available", Prometheus: prometheusText, Grafana: "disabled"})
	now := time.Now()
	var existing k8smodel.ClusterAddon
	err = h.db.WithContext(ctx).Where("cluster_id = ? AND addon_key = ?", clusterID, addonKeyMonitoring).First(&existing).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	return h.db.WithContext(ctx).Model(&existing).Updates(map[string]any{
		"mode":                    mode,
		"status":                  status,
		"component_versions_json": "{}",
		"config_json":             string(configJSON),
		"summary_json":            string(summaryJSON),
		"applied_resources_json":  "[]",
		"last_applied_hash":       nil,
		"last_detected_at":        now,
		"installed_by":            userID,
		"updated_at":              now,
	}).Error
}

func managedMonitoringResourcePlans(req managedMonitoringInstallRequest) []metricsServerResourcePlan {
	return []metricsServerResourcePlan{
		{Kind: "Namespace", Name: req.Namespace, Action: "apply"},
		{Kind: "ServiceAccount", Namespace: req.Namespace, Name: managedMonitoringPrometheusName, Action: "apply"},
		{Kind: "ClusterRole", Name: managedMonitoringPrometheusName, Action: "apply"},
		{Kind: "ClusterRoleBinding", Name: managedMonitoringPrometheusName, Action: "apply"},
		{Kind: "ConfigMap", Namespace: req.Namespace, Name: managedMonitoringPrometheusName, Action: "apply"},
		{Kind: "Service", Namespace: req.Namespace, Name: managedMonitoringPrometheusName, Action: "apply"},
		{Kind: "StatefulSet", Namespace: req.Namespace, Name: managedMonitoringPrometheusName, Action: "apply"},
		{Kind: "ServiceAccount", Namespace: req.Namespace, Name: managedMonitoringNodeExporterName, Action: "apply"},
		{Kind: "ClusterRole", Name: managedMonitoringNodeExporterName, Action: "apply"},
		{Kind: "ClusterRoleBinding", Name: managedMonitoringNodeExporterName, Action: "apply"},
		{Kind: "Service", Namespace: req.Namespace, Name: managedMonitoringNodeExporterName, Action: "apply"},
		{Kind: "DaemonSet", Namespace: req.Namespace, Name: managedMonitoringNodeExporterName, Action: "apply"},
		{Kind: "ServiceAccount", Namespace: req.Namespace, Name: kubeStateMetricsName, Action: "apply"},
		{Kind: "ClusterRole", Name: kubeStateMetricsName, Action: "apply"},
		{Kind: "ClusterRoleBinding", Name: kubeStateMetricsName, Action: "apply"},
		{Kind: "Service", Namespace: req.Namespace, Name: kubeStateMetricsName, Action: "apply"},
		{Kind: "Deployment", Namespace: req.Namespace, Name: kubeStateMetricsName, Action: "apply"},
	}
}

func managedMonitoringWarnings(req managedMonitoringInstallRequest, status managedMonitoringStatusData) []string {
	warnings := []string{}
	if req.ImageSource == "china" {
		warnings = append(warnings, "当前选择国内镜像源，请确认 Prometheus、node-exporter 和 kube-state-metrics 镜像均已同步。")
	}
	if req.StorageType == "emptyDir" {
		warnings = append(warnings, "当前使用 emptyDir 存储，Prometheus Pod 重建后历史数据会丢失；生产环境建议使用 PVC。")
	}
	if status.ManagedByOpsHub && !status.Available {
		warnings = append(warnings, "检测到已有 OpsHub 托管监控资源但未完全就绪，本次安装会按相同名称修复。")
	}
	return warnings
}

func managedMonitoringImageSourceOptions() managedMonitoringImageSources {
	return managedMonitoringImageSources{
		Prometheus: []metricsServerImageSource{
			{Key: "official", Name: "官方镜像源", Image: managedPrometheusOfficialImage, Recommended: true},
			{Key: "china", Name: "国内镜像源", Image: managedPrometheusChinaImage},
		},
		NodeExporter: []metricsServerImageSource{
			{Key: "official", Name: "官方镜像源", Image: managedNodeExporterOfficialImage, Recommended: true},
			{Key: "china", Name: "国内镜像源", Image: managedNodeExporterChinaImage},
		},
		KubeStateMetrics: kubeStateMetricsImageSources(),
	}
}

func managedPrometheusCandidate(namespace string) prometheusServiceCandidate {
	return prometheusServiceCandidate{
		Namespace: namespace,
		Service:   managedMonitoringPrometheusName,
		Port:      9090,
		PortName:  "web",
		Type:      "opshub-managed",
		Source:    "managed_internal",
		BaseScore: 100,
	}
}

func managedMonitoringLabels(component string) map[string]string {
	return map[string]string{
		"app.kubernetes.io/name":       component,
		"app.kubernetes.io/part-of":    "opshub",
		"app.kubernetes.io/component":  component,
		"app.kubernetes.io/managed-by": "opshub",
		"opshub.io/addon":              addonKeyMonitoring,
		"opshub.io/component":          component,
		"opshub.io/managed":            "true",
	}
}

func managedMonitoringSelectorLabels(component string, instance string) map[string]string {
	return map[string]string{
		"app.kubernetes.io/name":     component,
		"app.kubernetes.io/instance": instance,
	}
}

func managedMonitoringAnnotations() map[string]string {
	return map[string]string{
		"opshub.io/field-manager": managedMonitoringFieldManager,
		"opshub.io/manifest":      managedMonitoringManifestRevision,
	}
}

func isOpsHubManagedMonitoring(labels map[string]string, annotations map[string]string) bool {
	return labels["opshub.io/addon"] == addonKeyMonitoring &&
		(labels["opshub.io/managed"] == "true" || annotations["opshub.io/field-manager"] == managedMonitoringFieldManager)
}

func managedPrometheusMessage(status managedPrometheusStatus) string {
	if !status.Exists {
		return "StatefulSet 不存在"
	}
	return fmt.Sprintf("Ready %d/%d，Endpoints: %d，镜像 %s", status.ReadyReplicas, status.Replicas, status.EndpointCount, status.Image)
}

func managedNodeExporterMessage(status managedNodeExporterStatus) string {
	if !status.Exists {
		return "DaemonSet 不存在"
	}
	return fmt.Sprintf("Ready %d/%d，Endpoints: %d，镜像 %s", status.ReadyNumber, status.DesiredNumber, status.EndpointCount, status.Image)
}

func upsertConfigMap(ctx context.Context, clientset *kubernetes.Clientset, desired *corev1.ConfigMap) error {
	existing, err := clientset.CoreV1().ConfigMaps(desired.Namespace).Get(ctx, desired.Name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			_, err = clientset.CoreV1().ConfigMaps(desired.Namespace).Create(ctx, desired, metav1.CreateOptions{})
			return err
		}
		return err
	}
	existing.Labels = mergeStringMap(existing.Labels, desired.Labels)
	existing.Annotations = mergeStringMap(existing.Annotations, desired.Annotations)
	existing.Data = desired.Data
	_, err = clientset.CoreV1().ConfigMaps(desired.Namespace).Update(ctx, existing, metav1.UpdateOptions{})
	return err
}

func upsertStatefulSet(ctx context.Context, clientset *kubernetes.Clientset, desired *appsv1.StatefulSet) error {
	existing, err := clientset.AppsV1().StatefulSets(desired.Namespace).Get(ctx, desired.Name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			_, err = clientset.AppsV1().StatefulSets(desired.Namespace).Create(ctx, desired, metav1.CreateOptions{})
			return err
		}
		return err
	}
	existing.Labels = mergeStringMap(existing.Labels, desired.Labels)
	existing.Annotations = mergeStringMap(existing.Annotations, desired.Annotations)
	existing.Spec.Replicas = desired.Spec.Replicas
	existing.Spec.Template = desired.Spec.Template
	existing.Spec.UpdateStrategy = desired.Spec.UpdateStrategy
	_, err = clientset.AppsV1().StatefulSets(desired.Namespace).Update(ctx, existing, metav1.UpdateOptions{})
	return err
}

func upsertDaemonSet(ctx context.Context, clientset *kubernetes.Clientset, desired *appsv1.DaemonSet) error {
	existing, err := clientset.AppsV1().DaemonSets(desired.Namespace).Get(ctx, desired.Name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			_, err = clientset.AppsV1().DaemonSets(desired.Namespace).Create(ctx, desired, metav1.CreateOptions{})
			return err
		}
		return err
	}
	existing.Labels = mergeStringMap(existing.Labels, desired.Labels)
	existing.Annotations = mergeStringMap(existing.Annotations, desired.Annotations)
	existing.Spec = desired.Spec
	_, err = clientset.AppsV1().DaemonSets(desired.Namespace).Update(ctx, existing, metav1.UpdateOptions{})
	return err
}

func deleteStatefulSetIfManagedMonitoring(ctx context.Context, clientset *kubernetes.Clientset, namespace, name string) error {
	obj, err := clientset.AppsV1().StatefulSets(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if !isOpsHubManagedMonitoring(obj.Labels, obj.Annotations) {
		return nil
	}
	return clientset.AppsV1().StatefulSets(namespace).Delete(ctx, name, metav1.DeleteOptions{})
}

func deleteDaemonSetIfManagedMonitoring(ctx context.Context, clientset *kubernetes.Clientset, namespace, name string) error {
	obj, err := clientset.AppsV1().DaemonSets(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if !isOpsHubManagedMonitoring(obj.Labels, obj.Annotations) {
		return nil
	}
	return clientset.AppsV1().DaemonSets(namespace).Delete(ctx, name, metav1.DeleteOptions{})
}

func deleteDeploymentIfManagedMonitoring(ctx context.Context, clientset *kubernetes.Clientset, namespace, name string) error {
	obj, err := clientset.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if !isOpsHubManagedMonitoring(obj.Labels, obj.Annotations) {
		return nil
	}
	return clientset.AppsV1().Deployments(namespace).Delete(ctx, name, metav1.DeleteOptions{})
}

func deleteConfigMapIfManagedMonitoring(ctx context.Context, clientset *kubernetes.Clientset, namespace, name string) error {
	obj, err := clientset.CoreV1().ConfigMaps(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if !isOpsHubManagedMonitoring(obj.Labels, obj.Annotations) {
		return nil
	}
	return clientset.CoreV1().ConfigMaps(namespace).Delete(ctx, name, metav1.DeleteOptions{})
}

func deleteServiceIfManagedMonitoring(ctx context.Context, clientset *kubernetes.Clientset, namespace, name string) error {
	obj, err := clientset.CoreV1().Services(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if !isOpsHubManagedMonitoring(obj.Labels, obj.Annotations) {
		return nil
	}
	return clientset.CoreV1().Services(namespace).Delete(ctx, name, metav1.DeleteOptions{})
}

func deleteServiceAccountIfManagedMonitoring(ctx context.Context, clientset *kubernetes.Clientset, namespace, name string) error {
	obj, err := clientset.CoreV1().ServiceAccounts(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if !isOpsHubManagedMonitoring(obj.Labels, obj.Annotations) {
		return nil
	}
	return clientset.CoreV1().ServiceAccounts(namespace).Delete(ctx, name, metav1.DeleteOptions{})
}

func deleteClusterRoleBindingIfManagedMonitoring(ctx context.Context, clientset *kubernetes.Clientset, name string) error {
	obj, err := clientset.RbacV1().ClusterRoleBindings().Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if !isOpsHubManagedMonitoring(obj.Labels, obj.Annotations) {
		return nil
	}
	return clientset.RbacV1().ClusterRoleBindings().Delete(ctx, name, metav1.DeleteOptions{})
}

func deleteClusterRoleIfManagedMonitoring(ctx context.Context, clientset *kubernetes.Clientset, name string) error {
	obj, err := clientset.RbacV1().ClusterRoles().Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if !isOpsHubManagedMonitoring(obj.Labels, obj.Annotations) {
		return nil
	}
	return clientset.RbacV1().ClusterRoles().Delete(ctx, name, metav1.DeleteOptions{})
}

func deletePersistentVolumeClaimIfManagedMonitoring(ctx context.Context, clientset *kubernetes.Clientset, namespace, name string) error {
	obj, err := clientset.CoreV1().PersistentVolumeClaims(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if !isOpsHubManagedMonitoring(obj.Labels, obj.Annotations) {
		return nil
	}
	return clientset.CoreV1().PersistentVolumeClaims(namespace).Delete(ctx, name, metav1.DeleteOptions{})
}

func mountPropagationPtr(value corev1.MountPropagationMode) *corev1.MountPropagationMode {
	return &value
}

func manifestHash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}
