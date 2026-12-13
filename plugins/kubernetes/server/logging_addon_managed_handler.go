package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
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
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/yaml"

	k8smodel "github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

const (
	managedLoggingNamespaceDefault        = "opshub-logging"
	managedLoggingLokiName                = "loki"
	managedLoggingAlloyName               = "alloy"
	managedLoggingVersionDefault          = "v0.1.0"
	managedLoggingManifestRevision        = "managed-logging-loki-alloy-v0.1.0-opshub-p1"
	managedLoggingFieldManager            = "opshub-addon-controller"
	managedLoggingLokiVersionDefault      = "3.4.0"
	managedLoggingAlloyVersionDefault     = "v1.8.0"
	managedLoggingLokiOfficialImage       = "grafana/loki:3.4.0"
	managedLoggingAlloyOfficialImage      = "grafana/alloy:v1.8.0"
	managedLoggingDefaultRetention        = "30d"
	managedLoggingDefaultStorageSize      = "20Gi"
	managedLoggingDefaultImagePullPolicy  = "IfNotPresent"
	managedLoggingConfirmText             = "managed-logging"
	managedLoggingStorageClaimName        = "storage"
	managedLoggingStatefulSetPVCName      = "storage-" + managedLoggingLokiName + "-0"
	managedLoggingDefaultMaxRangeSeconds  = 6 * 60 * 60
	managedLoggingDefaultTimeoutSeconds   = 20
	managedLoggingDefaultMaxLines         = 1000
	managedLoggingDefaultMaxPods          = 50
	errorCodeManagedLoggingUnmanaged      = "MANAGED_LOGGING_UNMANAGED_RESOURCE"
	errorCodeManagedLoggingAlreadyRunning = "MANAGED_LOGGING_TASK_RUNNING"
)

type loggingManagedConfig struct {
	Namespace            string                   `json:"namespace"`
	StorageClassName     string                   `json:"storageClassName,omitempty"`
	StorageSize          string                   `json:"storageSize"`
	Retention            string                   `json:"retention"`
	LokiImage            string                   `json:"lokiImage"`
	AlloyImage           string                   `json:"alloyImage"`
	LokiVersion          string                   `json:"lokiVersion"`
	AlloyVersion         string                   `json:"alloyVersion"`
	ImagePullPolicy      string                   `json:"imagePullPolicy"`
	CollectEvents        bool                     `json:"collectEvents"`
	InstalledBy          uint                     `json:"installedBy,omitempty"`
	InstalledAt          string                   `json:"installedAt,omitempty"`
	LastWriteProbeAt     string                   `json:"lastWriteProbeAt,omitempty"`
	LastWriteProbeStatus string                   `json:"lastWriteProbeStatus,omitempty"`
	Production           *loggingProductionPolicy `json:"production,omitempty"`
}

type managedLoggingInstallRequest struct {
	Namespace        string                   `json:"namespace"`
	StorageClassName string                   `json:"storageClassName"`
	StorageSize      string                   `json:"storageSize"`
	Retention        string                   `json:"retention"`
	LokiImage        string                   `json:"lokiImage"`
	AlloyImage       string                   `json:"alloyImage"`
	LokiVersion      string                   `json:"lokiVersion"`
	AlloyVersion     string                   `json:"alloyVersion"`
	ImagePullPolicy  string                   `json:"imagePullPolicy"`
	CollectEvents    bool                     `json:"collectEvents"`
	IdempotencyKey   string                   `json:"idempotencyKey"`
	Production       *loggingProductionPolicy `json:"production,omitempty"`
}

type managedLoggingManifest struct {
	Namespace               *corev1.Namespace
	LokiServiceAccount      *corev1.ServiceAccount
	AlloyServiceAccount     *corev1.ServiceAccount
	LokiConfigMap           *corev1.ConfigMap
	AlloyConfigMap          *corev1.ConfigMap
	LokiService             *corev1.Service
	LokiStatefulSet         *appsv1.StatefulSet
	AlloyClusterRole        *rbacv1.ClusterRole
	AlloyClusterRoleBinding *rbacv1.ClusterRoleBinding
	AlloyDaemonSet          *appsv1.DaemonSet
}

type managedLoggingStatusData struct {
	Status          string                       `json:"status"`
	Available       bool                         `json:"available"`
	ManagedByOpsHub bool                         `json:"managedByOpsHub"`
	Namespace       string                       `json:"namespace"`
	Loki            managedLoggingLokiStatus     `json:"loki"`
	Alloy           managedLoggingAlloyStatus    `json:"alloy"`
	Retention       managedLoggingRetentionState `json:"retention"`
	Actions         managedLoggingActions        `json:"actions"`
	Diagnostics     []loggingDiagnostic          `json:"diagnostics"`
	Warnings        []string                     `json:"warnings"`
	LastDetectedAt  string                       `json:"lastDetectedAt"`
}

type managedLoggingLokiStatus struct {
	Exists          bool   `json:"exists"`
	ReadyReplicas   int32  `json:"readyReplicas"`
	Replicas        int32  `json:"replicas"`
	Image           string `json:"image,omitempty"`
	ServiceExists   bool   `json:"serviceExists"`
	EndpointCount   int    `json:"endpointCount"`
	ConfigMapExists bool   `json:"configMapExists"`
	PVCExists       bool   `json:"pvcExists"`
	ManagedByOpsHub bool   `json:"managedByOpsHub"`
}

type managedLoggingAlloyStatus struct {
	Exists          bool   `json:"exists"`
	DesiredNumber   int32  `json:"desiredNumber"`
	ReadyNumber     int32  `json:"readyNumber"`
	AvailableNumber int32  `json:"availableNumber"`
	Image           string `json:"image,omitempty"`
	ConfigMapExists bool   `json:"configMapExists"`
	ManagedByOpsHub bool   `json:"managedByOpsHub"`
}

type managedLoggingRetentionState struct {
	Enabled bool   `json:"enabled"`
	Period  string `json:"period"`
	Message string `json:"message,omitempty"`
}

type managedLoggingActions struct {
	Install   bool `json:"install"`
	Repair    bool `json:"repair"`
	Uninstall bool `json:"uninstall"`
}

type managedLoggingPreviewResponse struct {
	Namespace   string                      `json:"namespace"`
	YAML        string                      `json:"yaml"`
	Resources   []metricsServerResourcePlan `json:"resources"`
	Warnings    []string                    `json:"warnings"`
	Status      managedLoggingStatusData    `json:"status"`
	GeneratedAt string                      `json:"generatedAt"`
}

type managedLoggingLifecycleResource struct {
	Kind              string `json:"kind"`
	Namespace         string `json:"namespace,omitempty"`
	Name              string `json:"name"`
	Component         string `json:"component"`
	Expected          bool   `json:"expected"`
	Exists            bool   `json:"exists"`
	ManagedByOpsHub   bool   `json:"managedByOpsHub"`
	UID               string `json:"uid,omitempty"`
	Message           string `json:"message,omitempty"`
	ActionOnUninstall string `json:"actionOnUninstall"`
}

type managedLoggingUninstallPreviewRequest struct {
	DeletePVC bool `json:"deletePvc"`
}

type managedLoggingUninstallRequest struct {
	ConfirmText    string `json:"confirmText"`
	DeletePVC      bool   `json:"deletePvc"`
	IdempotencyKey string `json:"idempotencyKey"`
}

func (h *AddonHandler) PreflightManagedLogging(c *gin.Context) {
	if rejectP0ManagedAddonMutation(c) {
		return
	}
	if !RequireAdmin(c, h.db) {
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
	req, ok := h.bindManagedLoggingInstallRequest(c)
	if !ok {
		return
	}
	if cfg, _, err := h.loadLoggingAddonConfig(c.Request.Context(), clusterID); err == nil {
		req = managedLoggingInstallRequestWithProduction(req, cfg)
	}
	status, err := h.collectManagedLoggingStatus(c.Request.Context(), clusterID, userID, req.Namespace)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "预检失败: " + err.Error()})
		return
	}
	status.Warnings = append(status.Warnings, managedLoggingWarnings(req, status)...)
	status.Diagnostics = append(status.Diagnostics, h.managedLoggingPreflightDiagnostics(c.Request.Context(), clusterID, userID, req)...)
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": status})
}

func (h *AddonHandler) PreviewManagedLoggingInstall(c *gin.Context) {
	if rejectP0ManagedAddonMutation(c) {
		return
	}
	if !RequireAdmin(c, h.db) {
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
	req, ok := h.bindManagedLoggingInstallRequest(c)
	if !ok {
		return
	}
	if cfg, _, err := h.loadLoggingAddonConfig(c.Request.Context(), clusterID); err == nil {
		req = managedLoggingInstallRequestWithProduction(req, cfg)
	}
	status, err := h.collectManagedLoggingStatus(c.Request.Context(), clusterID, userID, req.Namespace)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取托管日志套件状态失败: " + err.Error()})
		return
	}
	manifest := buildManagedLoggingManifest(req, clusterID)
	manifestYAML, err := managedLoggingManifestYAML(manifest)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "生成 YAML 失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": managedLoggingPreviewResponse{
		Namespace:   req.Namespace,
		YAML:        manifestYAML,
		Resources:   managedLoggingResourcePlans(req),
		Warnings:    managedLoggingWarnings(req, status),
		Status:      status,
		GeneratedAt: time.Now().Format(time.RFC3339),
	}})
}

func (h *AddonHandler) InstallManagedLogging(c *gin.Context) {
	if rejectP0ManagedAddonMutation(c) {
		return
	}
	if !RequireAdmin(c, h.db) {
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
	req, ok := h.bindManagedLoggingInstallRequest(c)
	if !ok {
		return
	}
	if cfg, _, err := h.loadLoggingAddonConfig(c.Request.Context(), clusterID); err == nil {
		req = managedLoggingInstallRequestWithProduction(req, cfg)
	}
	if strings.TrimSpace(req.IdempotencyKey) == "" {
		active, err := h.findActiveAddonTask(c.Request.Context(), clusterID, addonKeyLogging)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "检查运行中任务失败: " + err.Error()})
			return
		}
		if active != nil {
			c.JSON(http.StatusConflict, gin.H{"code": http.StatusConflict, "errorCode": errorCodeManagedLoggingAlreadyRunning, "message": "日志套件已有安装或卸载任务正在运行", "data": h.addonTaskResponse(active)})
			return
		}
	}
	status, err := h.collectManagedLoggingStatus(c.Request.Context(), clusterID, userID, req.Namespace)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取托管日志套件状态失败: " + err.Error()})
		return
	}
	if unmanaged := managedLoggingUnmanagedResourceMessages(c.Request.Context(), h, clusterID, userID, req); len(unmanaged) > 0 {
		c.JSON(http.StatusConflict, gin.H{"code": http.StatusConflict, "errorCode": errorCodeManagedLoggingUnmanaged, "message": "检测到同名但非 OpsHub 管理的日志资源，已阻止覆盖。", "data": gin.H{"resources": unmanaged}})
		return
	}
	clientset, err := h.loggingReadClientset(c.Request.Context(), clusterID, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取集群连接失败: " + err.Error()})
		return
	}
	task, reused, err := h.createAddonTask(c.Request.Context(), clusterID, userID, addonKeyLogging, "install_managed_logging", req.IdempotencyKey, managedLoggingInstallTaskSteps())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "创建任务失败: " + err.Error()})
		return
	}
	if !reused && task.Status == "Pending" {
		go h.runManagedLoggingInstallTask(uint(clusterID), userID, task.ID, req, status, clientset)
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": h.addonTaskResponse(task)})
}

func (h *AddonHandler) PreviewManagedLoggingUninstall(c *gin.Context) {
	if rejectP0ManagedAddonMutation(c) {
		return
	}
	if !RequireAdmin(c, h.db) {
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
	var req managedLoggingUninstallPreviewRequest
	if err := c.ShouldBindJSON(&req); err != nil && err.Error() != "EOF" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "请求参数错误: " + err.Error()})
		return
	}
	installReq, err := h.savedManagedLoggingInstallRequest(c.Request.Context(), clusterID)
	if err != nil {
		cfg, _, cfgErr := h.loadLoggingAddonConfig(c.Request.Context(), clusterID)
		if cfgErr != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取日志套件配置失败: " + cfgErr.Error()})
			return
		}
		namespace := managedLoggingNamespaceDefault
		if cfg.Managed != nil && cfg.Managed.Namespace != "" {
			namespace = cfg.Managed.Namespace
		}
		installReq = normalizeManagedLoggingInstallRequest(managedLoggingInstallRequest{Namespace: namespace})
	}
	resources, err := h.collectManagedLoggingLifecycleResources(c.Request.Context(), clusterID, userID, installReq)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "生成卸载预览失败: " + err.Error()})
		return
	}
	deleteResources := []managedLoggingLifecycleResource{}
	keepResources := []managedLoggingLifecycleResource{}
	for _, item := range resources {
		switch {
		case item.Kind == "PersistentVolumeClaim" && !req.DeletePVC:
			keepResources = append(keepResources, item)
		case item.Exists && item.ManagedByOpsHub && item.ActionOnUninstall != "keep":
			deleteResources = append(deleteResources, item)
		case item.Exists:
			keepResources = append(keepResources, item)
		}
	}
	warnings := []string{
		"卸载只删除 OpsHub 管理标记匹配的 Loki / Alloy 资源，不会删除 namespace。",
		"卸载会解除 OpsHub 托管 Loki 绑定，聚合日志查询会回到未配置状态。",
	}
	if !req.DeletePVC {
		warnings = append(warnings, "Loki PVC 默认保留；需要清理历史日志数据时请勾选删除 PVC。")
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": gin.H{
		"namespace":       installReq.Namespace,
		"deleteResources": deleteResources,
		"keepResources":   keepResources,
		"warnings":        warnings,
		"confirmText":     managedLoggingConfirmText,
		"generatedAt":     time.Now().Format(time.RFC3339),
	}})
}

func (h *AddonHandler) UninstallManagedLogging(c *gin.Context) {
	if rejectP0ManagedAddonMutation(c) {
		return
	}
	if !RequireAdmin(c, h.db) {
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
	var req managedLoggingUninstallRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "请求参数错误: " + err.Error()})
		return
	}
	if strings.TrimSpace(req.ConfirmText) != managedLoggingConfirmText {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "errorCode": "CONFIRM_TEXT_REQUIRED", "message": "请输入 managed-logging 确认卸载"})
		return
	}
	if strings.TrimSpace(req.IdempotencyKey) == "" {
		active, err := h.findActiveAddonTask(c.Request.Context(), clusterID, addonKeyLogging)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "检查运行中任务失败: " + err.Error()})
			return
		}
		if active != nil {
			c.JSON(http.StatusConflict, gin.H{"code": http.StatusConflict, "errorCode": errorCodeManagedLoggingAlreadyRunning, "message": "日志套件已有安装或卸载任务正在运行", "data": h.addonTaskResponse(active)})
			return
		}
	}
	cfg, _, err := h.loadLoggingAddonConfig(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取日志套件配置失败: " + err.Error()})
		return
	}
	if cfg.Mode != loggingModeManaged || cfg.Managed == nil {
		c.JSON(http.StatusConflict, gin.H{"code": http.StatusConflict, "errorCode": errorCodeExternalAddonNotManaged, "message": "当前日志套件不是 OpsHub 托管模式，OpsHub 不会直接删除外部 Loki。"})
		return
	}
	clientset, err := h.loggingReadClientset(c.Request.Context(), clusterID, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取集群连接失败: " + err.Error()})
		return
	}
	task, reused, err := h.createAddonTask(c.Request.Context(), clusterID, userID, addonKeyLogging, "uninstall_managed_logging", req.IdempotencyKey, managedLoggingUninstallTaskSteps(req.DeletePVC))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "创建任务失败: " + err.Error()})
		return
	}
	if !reused && task.Status == "Pending" {
		go h.runManagedLoggingUninstallTask(uint(clusterID), userID, task.ID, cfg.Managed.Namespace, req.DeletePVC, clientset)
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": h.addonTaskResponse(task)})
}

func (h *AddonHandler) bindManagedLoggingInstallRequest(c *gin.Context) (managedLoggingInstallRequest, bool) {
	var req managedLoggingInstallRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "请求参数错误: " + err.Error()})
		return req, false
	}
	req = normalizeManagedLoggingInstallRequest(req)
	if !validKubernetesName(req.Namespace) {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "errorCode": "NAMESPACE_INVALID", "message": "namespace 名称不合法"})
		return req, false
	}
	if _, err := resource.ParseQuantity(req.StorageSize); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "errorCode": "STORAGE_SIZE_INVALID", "message": "PVC 容量格式不正确"})
		return req, false
	}
	if _, err := managedLoggingRetentionHours(req.Retention); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "errorCode": "RETENTION_INVALID", "message": err.Error()})
		return req, false
	}
	if imageUsesLatestTag(req.LokiImage) || imageUsesLatestTag(req.AlloyImage) {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "errorCode": "IMAGE_TAG_INVALID", "message": "托管安装不允许使用 latest 镜像标签"})
		return req, false
	}
	if req.Production != nil {
		if err := validateLoggingProductionPolicy(*req.Production); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"code": 400, "errorCode": errorCodeLoggingInvalid, "message": err.Error()})
			return req, false
		}
	}
	return req, true
}

func normalizeManagedLoggingInstallRequest(req managedLoggingInstallRequest) managedLoggingInstallRequest {
	req.Namespace = firstNonEmpty(strings.TrimSpace(req.Namespace), managedLoggingNamespaceDefault)
	req.StorageClassName = strings.TrimSpace(req.StorageClassName)
	req.StorageSize = firstNonEmpty(strings.TrimSpace(req.StorageSize), managedLoggingDefaultStorageSize)
	req.Retention = firstNonEmpty(strings.TrimSpace(req.Retention), managedLoggingDefaultRetention)
	req.LokiVersion = firstNonEmpty(strings.TrimSpace(req.LokiVersion), managedLoggingLokiVersionDefault)
	req.AlloyVersion = firstNonEmpty(strings.TrimSpace(req.AlloyVersion), managedLoggingAlloyVersionDefault)
	req.LokiImage = firstNonEmpty(strings.TrimSpace(req.LokiImage), managedLoggingLokiOfficialImage)
	req.AlloyImage = firstNonEmpty(strings.TrimSpace(req.AlloyImage), managedLoggingAlloyOfficialImage)
	req.ImagePullPolicy = firstNonEmpty(strings.TrimSpace(req.ImagePullPolicy), managedLoggingDefaultImagePullPolicy)
	switch req.ImagePullPolicy {
	case "Always", "IfNotPresent", "Never":
	default:
		req.ImagePullPolicy = managedLoggingDefaultImagePullPolicy
	}
	if req.Production != nil {
		policy := normalizeLoggingProductionPolicy(*req.Production)
		policy.Retention.Period = req.Retention
		req.Production = &policy
	}
	return req
}

func (h *AddonHandler) savedManagedLoggingInstallRequest(ctx context.Context, clusterID uint) (managedLoggingInstallRequest, error) {
	cfg, _, err := h.loadLoggingAddonConfig(ctx, clusterID)
	if err != nil {
		return managedLoggingInstallRequest{}, err
	}
	if cfg.Managed == nil || strings.TrimSpace(cfg.Managed.Namespace) == "" {
		return managedLoggingInstallRequest{}, fmt.Errorf("未找到 OpsHub 托管日志套件的保存配置")
	}
	return normalizeManagedLoggingInstallRequest(managedLoggingInstallRequest{
		Namespace:        cfg.Managed.Namespace,
		StorageClassName: cfg.Managed.StorageClassName,
		StorageSize:      cfg.Managed.StorageSize,
		Retention:        cfg.Managed.Retention,
		LokiImage:        cfg.Managed.LokiImage,
		AlloyImage:       cfg.Managed.AlloyImage,
		LokiVersion:      cfg.Managed.LokiVersion,
		AlloyVersion:     cfg.Managed.AlloyVersion,
		ImagePullPolicy:  cfg.Managed.ImagePullPolicy,
		CollectEvents:    cfg.Managed.CollectEvents,
		Production:       cfg.Managed.Production,
	}), nil
}

func (h *AddonHandler) collectManagedLoggingStatus(ctx context.Context, clusterID uint, userID uint, namespace string) (managedLoggingStatusData, error) {
	clientset, err := h.loggingReadClientset(ctx, clusterID, userID)
	if err != nil {
		return managedLoggingStatusData{}, err
	}
	if strings.TrimSpace(namespace) == "" {
		cfg, _, _ := h.loadLoggingAddonConfig(ctx, clusterID)
		namespace = managedLoggingNamespaceDefault
		if cfg.Managed != nil && cfg.Managed.Namespace != "" {
			namespace = cfg.Managed.Namespace
		}
	}
	data := managedLoggingStatusData{
		Status:         "Missing",
		Namespace:      namespace,
		LastDetectedAt: time.Now().Format(time.RFC3339),
		Retention: managedLoggingRetentionState{
			Enabled: false,
			Period:  managedLoggingDefaultRetention,
			Message: "未检测到托管 Loki retention 配置",
		},
	}
	data.Loki = collectManagedLoggingLokiStatus(ctx, clientset, namespace)
	data.Alloy = collectManagedLoggingAlloyStatus(ctx, clientset, namespace)
	data.ManagedByOpsHub = data.Loki.ManagedByOpsHub || data.Alloy.ManagedByOpsHub
	data.Retention.Enabled = data.Loki.ConfigMapExists && data.Loki.ManagedByOpsHub
	if data.Retention.Enabled {
		data.Retention.Message = "托管 Loki ConfigMap 已包含 compactor retention 配置"
	}
	data.Available = data.Loki.Exists && data.Loki.ReadyReplicas > 0 && data.Loki.EndpointCount > 0 && data.Alloy.Exists && data.Alloy.DesiredNumber > 0 && data.Alloy.ReadyNumber == data.Alloy.DesiredNumber
	data.Diagnostics = append(data.Diagnostics,
		loggingDiagnostic{Key: "managed_loki", Name: "Loki StatefulSet", Status: checkStatus(data.Loki.Exists && data.Loki.ReadyReplicas > 0 && data.Loki.EndpointCount > 0), Message: managedLoggingLokiMessage(data.Loki)},
		loggingDiagnostic{Key: "managed_alloy", Name: "Alloy DaemonSet", Status: checkStatus(data.Alloy.Exists && data.Alloy.DesiredNumber > 0 && data.Alloy.ReadyNumber == data.Alloy.DesiredNumber), Message: managedLoggingAlloyMessage(data.Alloy)},
		loggingDiagnostic{Key: "managed_retention", Name: "Retention", Status: checkStatus(data.Retention.Enabled), Message: data.Retention.Message},
	)
	switch {
	case data.Available && data.ManagedByOpsHub:
		data.Status = "OpsHubManagedReady"
		data.Actions.Uninstall = true
	case data.ManagedByOpsHub:
		data.Status = "OpsHubManagedDegraded"
		data.Actions.Repair = true
		data.Actions.Uninstall = true
	case data.Loki.Exists || data.Alloy.Exists:
		data.Status = "ExternalConflict"
		data.Actions.Install = true
	default:
		data.Status = "Missing"
		data.Actions.Install = true
	}
	return data, nil
}

func collectManagedLoggingLokiStatus(ctx context.Context, clientset *kubernetes.Clientset, namespace string) managedLoggingLokiStatus {
	status := managedLoggingLokiStatus{}
	if cm, err := clientset.CoreV1().ConfigMaps(namespace).Get(ctx, "loki-config", metav1.GetOptions{}); err == nil {
		status.ConfigMapExists = true
		status.ManagedByOpsHub = isOpsHubManagedLogging(cm.Labels, cm.Annotations)
	}
	if pvc, err := clientset.CoreV1().PersistentVolumeClaims(namespace).Get(ctx, managedLoggingStatefulSetPVCName, metav1.GetOptions{}); err == nil {
		status.PVCExists = true
		status.ManagedByOpsHub = status.ManagedByOpsHub || isOpsHubManagedLogging(pvc.Labels, pvc.Annotations)
	}
	if svc, err := clientset.CoreV1().Services(namespace).Get(ctx, managedLoggingLokiName, metav1.GetOptions{}); err == nil {
		status.ServiceExists = true
		status.EndpointCount = endpointCountForService(ctx, clientset, svc.Namespace, svc.Name)
		status.ManagedByOpsHub = status.ManagedByOpsHub || isOpsHubManagedLogging(svc.Labels, svc.Annotations)
	}
	ss, err := clientset.AppsV1().StatefulSets(namespace).Get(ctx, managedLoggingLokiName, metav1.GetOptions{})
	if err != nil {
		return status
	}
	status.Exists = true
	status.ReadyReplicas = ss.Status.ReadyReplicas
	status.Replicas = ss.Status.Replicas
	status.ManagedByOpsHub = status.ManagedByOpsHub || isOpsHubManagedLogging(ss.Labels, ss.Annotations)
	if len(ss.Spec.Template.Spec.Containers) > 0 {
		status.Image = ss.Spec.Template.Spec.Containers[0].Image
	}
	return status
}

func collectManagedLoggingAlloyStatus(ctx context.Context, clientset *kubernetes.Clientset, namespace string) managedLoggingAlloyStatus {
	status := managedLoggingAlloyStatus{}
	if cm, err := clientset.CoreV1().ConfigMaps(namespace).Get(ctx, "alloy-config", metav1.GetOptions{}); err == nil {
		status.ConfigMapExists = true
		status.ManagedByOpsHub = isOpsHubManagedLogging(cm.Labels, cm.Annotations)
	}
	ds, err := clientset.AppsV1().DaemonSets(namespace).Get(ctx, managedLoggingAlloyName, metav1.GetOptions{})
	if err != nil {
		return status
	}
	status.Exists = true
	status.DesiredNumber = ds.Status.DesiredNumberScheduled
	status.ReadyNumber = ds.Status.NumberReady
	status.AvailableNumber = ds.Status.NumberAvailable
	status.ManagedByOpsHub = status.ManagedByOpsHub || isOpsHubManagedLogging(ds.Labels, ds.Annotations)
	if len(ds.Spec.Template.Spec.Containers) > 0 {
		status.Image = ds.Spec.Template.Spec.Containers[0].Image
	}
	return status
}

func (h *AddonHandler) managedLoggingPreflightDiagnostics(ctx context.Context, clusterID uint, userID uint, req managedLoggingInstallRequest) []loggingDiagnostic {
	checks := []loggingDiagnostic{}
	clientset, err := h.loggingReadClientset(ctx, clusterID, userID)
	if err != nil {
		return []loggingDiagnostic{{Key: "cluster_client", Name: "集群连接", Status: "error", Message: err.Error()}}
	}
	if req.StorageClassName != "" {
		if _, err := clientset.StorageV1().StorageClasses().Get(ctx, req.StorageClassName, metav1.GetOptions{}); err != nil {
			checks = append(checks, loggingDiagnostic{Key: "storage_class", Name: "StorageClass", Status: "error", Message: err.Error()})
		} else {
			checks = append(checks, loggingDiagnostic{Key: "storage_class", Name: "StorageClass", Status: "success", Message: req.StorageClassName})
		}
	} else {
		checks = append(checks, loggingDiagnostic{Key: "storage_class", Name: "StorageClass", Status: "warning", Message: "未指定 StorageClass，将使用集群默认存储类"})
	}
	return checks
}

func buildManagedLoggingManifest(req managedLoggingInstallRequest, clusterID uint) managedLoggingManifest {
	stackLabels := managedLoggingLabels("stack")
	lokiLabels := managedLoggingLabels("loki")
	alloyLabels := managedLoggingLabels("alloy")
	lokiSelector := managedLoggingSelectorLabels("loki", managedLoggingLokiName)
	alloySelector := managedLoggingSelectorLabels("alloy", managedLoggingAlloyName)
	lokiConfig := managedLokiConfig(req, managedLoggingProductionPolicyForRequest(req))
	alloyConfig := managedAlloyConfig(req, clusterID)
	return managedLoggingManifest{
		Namespace: &corev1.Namespace{
			TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Namespace"},
			ObjectMeta: metav1.ObjectMeta{
				Name:        req.Namespace,
				Labels:      mergeStringMap(map[string]string{"app.kubernetes.io/part-of": "opshub"}, stackLabels),
				Annotations: managedLoggingAnnotations(),
			},
		},
		LokiServiceAccount: &corev1.ServiceAccount{
			TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "ServiceAccount"},
			ObjectMeta: metav1.ObjectMeta{Name: managedLoggingLokiName, Namespace: req.Namespace, Labels: lokiLabels, Annotations: managedLoggingAnnotations()},
		},
		AlloyServiceAccount: &corev1.ServiceAccount{
			TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "ServiceAccount"},
			ObjectMeta: metav1.ObjectMeta{Name: managedLoggingAlloyName, Namespace: req.Namespace, Labels: alloyLabels, Annotations: managedLoggingAnnotations()},
		},
		LokiConfigMap: &corev1.ConfigMap{
			TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "ConfigMap"},
			ObjectMeta: metav1.ObjectMeta{Name: "loki-config", Namespace: req.Namespace, Labels: lokiLabels, Annotations: managedLoggingAnnotations()},
			Data:       map[string]string{"config.yaml": lokiConfig},
		},
		AlloyConfigMap: &corev1.ConfigMap{
			TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "ConfigMap"},
			ObjectMeta: metav1.ObjectMeta{Name: "alloy-config", Namespace: req.Namespace, Labels: alloyLabels, Annotations: managedLoggingAnnotations()},
			Data:       map[string]string{"config.alloy": alloyConfig},
		},
		LokiService: &corev1.Service{
			TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Service"},
			ObjectMeta: metav1.ObjectMeta{
				Name:        managedLoggingLokiName,
				Namespace:   req.Namespace,
				Labels:      lokiLabels,
				Annotations: managedLoggingAnnotations(),
			},
			Spec: corev1.ServiceSpec{Selector: lokiSelector, Ports: []corev1.ServicePort{{Name: "http", Protocol: corev1.ProtocolTCP, Port: 3100, TargetPort: intstr.FromString("http")}}},
		},
		LokiStatefulSet:         buildManagedLoggingLokiStatefulSet(req, lokiLabels, lokiSelector, lokiConfig),
		AlloyClusterRole:        buildManagedLoggingAlloyClusterRole(alloyLabels),
		AlloyClusterRoleBinding: buildManagedLoggingAlloyClusterRoleBinding(req.Namespace, alloyLabels),
		AlloyDaemonSet:          buildManagedLoggingAlloyDaemonSet(req, alloyLabels, alloySelector, alloyConfig),
	}
}

func buildManagedLoggingLokiStatefulSet(req managedLoggingInstallRequest, labels map[string]string, selector map[string]string, config string) *appsv1.StatefulSet {
	runAsUser := int64(10001)
	fsGroup := int64(10001)
	policy := managedLoggingProductionPolicyForRequest(req)
	storage := corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: managedLoggingStorageClaimName, Labels: labels, Annotations: managedLoggingAnnotations()},
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
			Resources:   corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse(req.StorageSize)}},
		},
	}
	if req.StorageClassName != "" {
		storage.Spec.StorageClassName = &req.StorageClassName
	}
	replicas := int32(1)
	return &appsv1.StatefulSet{
		TypeMeta:   metav1.TypeMeta{APIVersion: "apps/v1", Kind: "StatefulSet"},
		ObjectMeta: metav1.ObjectMeta{Name: managedLoggingLokiName, Namespace: req.Namespace, Labels: labels, Annotations: managedLoggingAnnotations()},
		Spec: appsv1.StatefulSetSpec{
			ServiceName: managedLoggingLokiName,
			Replicas:    &replicas,
			Selector:    &metav1.LabelSelector{MatchLabels: selector},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: mergeStringMap(labels, selector), Annotations: mergeStringMap(managedLoggingAnnotations(), map[string]string{"opshub.io/config-hash": manifestHash(config)})},
				Spec: corev1.PodSpec{
					ServiceAccountName: managedLoggingLokiName,
					SecurityContext:    &corev1.PodSecurityContext{RunAsNonRoot: boolPtr(true), RunAsUser: &runAsUser, FSGroup: &fsGroup},
					Containers: []corev1.Container{{
						Name:            "loki",
						Image:           req.LokiImage,
						ImagePullPolicy: managedLoggingPullPolicy(req.ImagePullPolicy),
						Args:            []string{"-config.file=/etc/loki/config/config.yaml", "-config.expand-env=true"},
						Env:             managedLokiObjectStorageEnv(policy),
						Ports:           []corev1.ContainerPort{{Name: "http", ContainerPort: 3100, Protocol: corev1.ProtocolTCP}, {Name: "grpc", ContainerPort: 9095, Protocol: corev1.ProtocolTCP}},
						ReadinessProbe:  httpProbe("/ready", "http"),
						LivenessProbe:   httpProbe("/ready", "http"),
						Resources: corev1.ResourceRequirements{
							Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("200m"), corev1.ResourceMemory: resource.MustParse("512Mi")},
							Limits:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1000m"), corev1.ResourceMemory: resource.MustParse("2Gi")},
						},
						VolumeMounts: []corev1.VolumeMount{
							{Name: "config", MountPath: "/etc/loki/config"},
							{Name: managedLoggingStorageClaimName, MountPath: "/var/loki"},
						},
					}},
					Volumes: []corev1.Volume{{Name: "config", VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: "loki-config"}}}}},
				},
			},
			VolumeClaimTemplates: []corev1.PersistentVolumeClaim{storage},
		},
	}
}

func buildManagedLoggingAlloyClusterRole(labels map[string]string) *rbacv1.ClusterRole {
	return &rbacv1.ClusterRole{
		TypeMeta:   metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "ClusterRole"},
		ObjectMeta: metav1.ObjectMeta{Name: managedLoggingAlloyName, Labels: labels, Annotations: managedLoggingAnnotations()},
		Rules: []rbacv1.PolicyRule{
			{APIGroups: []string{""}, Resources: []string{"pods", "pods/log", "namespaces", "nodes", "events"}, Verbs: []string{"get", "list", "watch"}},
			{APIGroups: []string{"events.k8s.io"}, Resources: []string{"events"}, Verbs: []string{"get", "list", "watch"}},
		},
	}
}

func buildManagedLoggingAlloyClusterRoleBinding(namespace string, labels map[string]string) *rbacv1.ClusterRoleBinding {
	return &rbacv1.ClusterRoleBinding{
		TypeMeta:   metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "ClusterRoleBinding"},
		ObjectMeta: metav1.ObjectMeta{Name: managedLoggingAlloyName, Labels: labels, Annotations: managedLoggingAnnotations()},
		RoleRef:    rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "ClusterRole", Name: managedLoggingAlloyName},
		Subjects:   []rbacv1.Subject{{Kind: "ServiceAccount", Name: managedLoggingAlloyName, Namespace: namespace}},
	}
}

func buildManagedLoggingAlloyDaemonSet(req managedLoggingInstallRequest, labels map[string]string, selector map[string]string, config string) *appsv1.DaemonSet {
	runAsUser := int64(473)
	return &appsv1.DaemonSet{
		TypeMeta:   metav1.TypeMeta{APIVersion: "apps/v1", Kind: "DaemonSet"},
		ObjectMeta: metav1.ObjectMeta{Name: managedLoggingAlloyName, Namespace: req.Namespace, Labels: labels, Annotations: managedLoggingAnnotations()},
		Spec: appsv1.DaemonSetSpec{
			Selector: &metav1.LabelSelector{MatchLabels: selector},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: mergeStringMap(labels, selector), Annotations: mergeStringMap(managedLoggingAnnotations(), map[string]string{"opshub.io/config-hash": manifestHash(config)})},
				Spec: corev1.PodSpec{
					ServiceAccountName: managedLoggingAlloyName,
					NodeSelector:       map[string]string{"kubernetes.io/os": "linux"},
					Tolerations:        []corev1.Toleration{{Operator: corev1.TolerationOpExists}},
					SecurityContext:    &corev1.PodSecurityContext{RunAsNonRoot: boolPtr(true), RunAsUser: &runAsUser},
					Containers: []corev1.Container{{
						Name:            "alloy",
						Image:           req.AlloyImage,
						ImagePullPolicy: managedLoggingPullPolicy(req.ImagePullPolicy),
						Args:            []string{"run", "/etc/alloy/config.alloy", "--storage.path=/var/lib/alloy/data"},
						Env: []corev1.EnvVar{{
							Name: "HOSTNAME",
							ValueFrom: &corev1.EnvVarSource{FieldRef: &corev1.ObjectFieldSelector{
								FieldPath: "spec.nodeName",
							}},
						}},
						Ports: []corev1.ContainerPort{{Name: "http", ContainerPort: 12345, Protocol: corev1.ProtocolTCP}},
						Resources: corev1.ResourceRequirements{
							Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("100m"), corev1.ResourceMemory: resource.MustParse("128Mi")},
							Limits:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("500m"), corev1.ResourceMemory: resource.MustParse("512Mi")},
						},
						VolumeMounts: []corev1.VolumeMount{
							{Name: "config", MountPath: "/etc/alloy"},
							{Name: "data", MountPath: "/var/lib/alloy/data"},
						},
					}},
					Volumes: []corev1.Volume{
						{Name: "config", VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: "alloy-config"}}}},
						{Name: "data", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
					},
				},
			},
		},
	}
}

func managedLokiConfig(req managedLoggingInstallRequest, policy loggingProductionPolicy) string {
	retentionHours, _ := managedLoggingRetentionHours(req.Retention)
	storageConfig := managedLokiStorageConfig(policy)
	objectStore := managedLokiObjectStore(policy)
	return fmt.Sprintf(`auth_enabled: false

server:
  http_listen_port: 3100
  grpc_listen_port: 9095

common:
  path_prefix: /var/loki
  replication_factor: 1
  ring:
    kvstore:
      store: inmemory
  storage:
%s

schema_config:
  configs:
    - from: 2024-01-01
      store: tsdb
      object_store: %s
      schema: v13
      index:
        prefix: index_
        period: 24h

compactor:
  working_directory: /var/loki/compactor
  retention_enabled: true
  retention_delete_delay: 2h
  delete_request_store: %s

limits_config:
  retention_period: %dh
  allow_structured_metadata: true

query_range:
  results_cache:
    cache:
      embedded_cache:
        enabled: true
        max_size_mb: 100
`, storageConfig, objectStore, objectStore, retentionHours)
}

func managedLoggingInstallRequestWithProduction(req managedLoggingInstallRequest, cfg loggingAddonConfig) managedLoggingInstallRequest {
	policy := loggingProductionPolicyFromConfig(cfg)
	policy.Retention.Period = firstNonEmpty(req.Retention, policy.Retention.Period)
	req.Production = &policy
	return normalizeManagedLoggingInstallRequest(req)
}

func managedLoggingProductionPolicyForRequest(req managedLoggingInstallRequest) loggingProductionPolicy {
	policy := defaultLoggingProductionPolicy()
	if req.Production != nil {
		policy = normalizeLoggingProductionPolicy(*req.Production)
	}
	policy.Retention.Period = firstNonEmpty(req.Retention, policy.Retention.Period)
	return normalizeLoggingProductionPolicy(policy)
}

func managedLokiObjectStore(policy loggingProductionPolicy) string {
	if policy.ObjectStorage.Enabled {
		return "s3"
	}
	return "filesystem"
}

func managedLokiStorageConfig(policy loggingProductionPolicy) string {
	if !policy.ObjectStorage.Enabled {
		return `    filesystem:
      chunks_directory: /var/loki/chunks
      rules_directory: /var/loki/rules`
	}
	lines := []string{
		"    s3:",
		fmt.Sprintf("      bucketnames: %q", policy.ObjectStorage.BucketName),
		`      access_key_id: "${LOKI_OBJECT_STORAGE_ACCESS_KEY_ID}"`,
		`      secret_access_key: "${LOKI_OBJECT_STORAGE_SECRET_ACCESS_KEY}"`,
		fmt.Sprintf("      s3forcepathstyle: %t", policy.ObjectStorage.ForcePathStyle),
		fmt.Sprintf("      insecure: %t", policy.ObjectStorage.Insecure),
	}
	if policy.ObjectStorage.Endpoint != "" {
		lines = append(lines, fmt.Sprintf("      endpoint: %q", policy.ObjectStorage.Endpoint))
	}
	if policy.ObjectStorage.Region != "" {
		lines = append(lines, fmt.Sprintf("      region: %q", policy.ObjectStorage.Region))
	}
	return strings.Join(lines, "\n")
}

func managedLokiObjectStorageEnv(policy loggingProductionPolicy) []corev1.EnvVar {
	if !policy.ObjectStorage.Enabled {
		return nil
	}
	secretName := managedLokiObjectStorageSecretName(policy.ObjectStorage.SecretRef)
	return []corev1.EnvVar{
		{
			Name: "LOKI_OBJECT_STORAGE_ACCESS_KEY_ID",
			ValueFrom: &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{
				LocalObjectReference: corev1.LocalObjectReference{Name: secretName},
				Key:                  policy.ObjectStorage.AccessKeyField,
			}},
		},
		{
			Name: "LOKI_OBJECT_STORAGE_SECRET_ACCESS_KEY",
			ValueFrom: &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{
				LocalObjectReference: corev1.LocalObjectReference{Name: secretName},
				Key:                  policy.ObjectStorage.SecretKeyField,
			}},
		},
	}
}

func managedLokiObjectStorageSecretName(secretRef string) string {
	secretRef = strings.TrimSpace(secretRef)
	if parts := strings.Split(secretRef, "/"); len(parts) == 2 && strings.TrimSpace(parts[1]) != "" {
		return strings.TrimSpace(parts[1])
	}
	return secretRef
}

func managedAlloyConfig(req managedLoggingInstallRequest, clusterID uint) string {
	events := ""
	if req.CollectEvents {
		events = `
loki.source.kubernetes_events "cluster_events" {
  log_format = "logfmt"
  forward_to = [loki.write.default.receiver]
}
`
	}
	return fmt.Sprintf(`discovery.kubernetes "pods" {
  role = "pod"
}

discovery.relabel "pod_logs" {
  targets = discovery.kubernetes.pods.targets

  rule {
    source_labels = ["__meta_kubernetes_pod_node_name"]
    target_label  = "__host__"
  }

  rule {
    source_labels = ["__meta_kubernetes_namespace"]
    target_label  = "namespace"
  }

  rule {
    source_labels = ["__meta_kubernetes_pod_name"]
    target_label  = "pod"
  }

  rule {
    source_labels = ["__meta_kubernetes_pod_container_name"]
    target_label  = "container"
  }

  rule {
    source_labels = ["__meta_kubernetes_pod_controller_name"]
    target_label  = "workload"
  }

  rule {
    source_labels = ["__meta_kubernetes_pod_controller_kind"]
    target_label  = "workload_kind"
  }

  rule {
    source_labels = ["__meta_kubernetes_pod_label_app_kubernetes_io_name"]
    target_label  = "app"
  }

  rule {
    action = "labeldrop"
    regex  = "pod_template_hash|controller_revision_hash|pod_uid|container_id|image_id"
  }
}

loki.source.kubernetes "pod_logs" {
  targets    = discovery.relabel.pod_logs.output
  forward_to = [loki.process.pod_logs.receiver]
}

loki.process "pod_logs" {
  stage.static_labels {
    values = {
      cluster = "opshub-%d",
    }
  }

  stage.regex {
    expression = "(?i)(?P<level>error|err|warn|warning|info|debug|fatal|panic|exception)"
  }

  stage.labels {
    values = {
      level = "level",
    }
  }

  forward_to = [loki.write.default.receiver]
}
%s
loki.write "default" {
  endpoint {
    url = "http://%s.%s.svc:3100/loki/api/v1/push"
  }
}
`, clusterID, events, managedLoggingLokiName, req.Namespace)
}

func managedLoggingManifestYAML(manifest managedLoggingManifest) (string, error) {
	objects := []any{
		manifest.Namespace,
		manifest.LokiServiceAccount,
		manifest.AlloyServiceAccount,
		manifest.LokiConfigMap,
		manifest.AlloyConfigMap,
		manifest.LokiService,
		manifest.LokiStatefulSet,
		manifest.AlloyClusterRole,
		manifest.AlloyClusterRoleBinding,
		manifest.AlloyDaemonSet,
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

func (h *AddonHandler) runManagedLoggingInstallTask(clusterID uint, userID uint, taskPK uint64, req managedLoggingInstallRequest, status managedLoggingStatusData, clientset *kubernetes.Clientset) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	task := h.loadAddonTask(ctx, taskPK)
	if task == nil {
		return
	}
	h.markTaskRunning(ctx, task, "validate", 5, "校验托管 Loki / Alloy 安装参数")
	if status.Loki.Exists && !status.Loki.ManagedByOpsHub {
		h.failAddonTask(ctx, task, "已存在同名 Loki 资源但不属于 OpsHub 管理")
		return
	}
	if status.Alloy.Exists && !status.Alloy.ManagedByOpsHub {
		h.failAddonTask(ctx, task, "已存在同名 Alloy 资源但不属于 OpsHub 管理")
		return
	}
	h.updateAddonTaskStep(ctx, task, "validate", "succeeded", "安装参数已校验", 10)

	manifest := buildManagedLoggingManifest(req, clusterID)
	if err := h.applyManagedLoggingLoki(ctx, clientset, manifest); err != nil {
		h.failAddonTask(ctx, task, "应用 Loki 资源失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "apply_loki", "succeeded", "Loki Namespace / ConfigMap / Service / StatefulSet 已应用", 40)

	if err := h.applyManagedLoggingAlloy(ctx, clientset, manifest); err != nil {
		h.failAddonTask(ctx, task, "应用 Alloy 资源失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "apply_alloy", "succeeded", "Alloy RBAC / ConfigMap / DaemonSet 已应用", 65)

	h.updateAddonTaskStep(ctx, task, "wait_ready", "running", "等待 Loki ready 和 Alloy DaemonSet 就绪", 70)
	if err := h.waitManagedLoggingReady(ctx, clientset, req.Namespace); err != nil {
		h.updateAddonTaskStep(ctx, task, "wait_ready", "failed", err.Error(), 88)
		_ = h.persistManagedLoggingAddon(ctx, clusterID, userID, req, "degraded", "", "warning", err.Error())
		h.failAddonTask(ctx, task, "等待托管日志套件就绪超时: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "wait_ready", "succeeded", "Loki 和 Alloy 已就绪", 88)

	managedCfg := managedLoggingRuntimeConfig(req, userID, "pending", "")
	probeStatus, probeMessage := h.runManagedLoggingWriteProbe(ctx, clusterID, userID, managedCfg)
	h.updateAddonTaskStep(ctx, task, "write_probe", "succeeded", firstNonEmpty(probeMessage, "写入探测已完成"), 94)

	manifestYAML, _ := managedLoggingManifestYAML(manifest)
	hash := manifestHash(manifestYAML)
	if err := h.persistManagedLoggingAddon(ctx, clusterID, userID, req, "ready", hash, probeStatus, probeMessage); err != nil {
		h.failAddonTask(ctx, task, "保存套件状态失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "persist", "succeeded", "套件状态和托管 Loki 绑定已保存", 100)
	h.finishAddonTask(ctx, task, "Succeeded", "")
}

func (h *AddonHandler) runManagedLoggingUninstallTask(clusterID uint, userID uint, taskPK uint64, namespace string, deletePVC bool, clientset *kubernetes.Clientset) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	task := h.loadAddonTask(ctx, taskPK)
	if task == nil {
		return
	}
	h.markTaskRunning(ctx, task, "validate", 5, "校验托管日志套件卸载范围")
	h.updateAddonTaskStep(ctx, task, "validate", "succeeded", "仅删除 OpsHub 管理标记匹配的 Loki / Alloy 资源，命名空间默认保留", 15)

	if err := h.deleteManagedLoggingWorkloads(ctx, clientset, namespace); err != nil {
		h.failAddonTask(ctx, task, "删除 Loki / Alloy 工作负载失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "delete_workloads", "succeeded", "Loki StatefulSet / Alloy DaemonSet 已处理", 45)

	if err := h.deleteManagedLoggingServicesAndConfig(ctx, clientset, namespace); err != nil {
		h.failAddonTask(ctx, task, "删除 Service / ConfigMap 失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "delete_services", "succeeded", "Service / ConfigMap 已处理", 62)

	if err := h.deleteManagedLoggingRBAC(ctx, clientset, namespace); err != nil {
		h.failAddonTask(ctx, task, "删除 RBAC 失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "delete_rbac", "succeeded", "RBAC 和 ServiceAccount 已处理", 78)

	if deletePVC {
		if err := deletePersistentVolumeClaimIfManagedLogging(ctx, clientset, namespace, managedLoggingStatefulSetPVCName); err != nil {
			h.failAddonTask(ctx, task, "删除 Loki PVC 失败: "+err.Error())
			return
		}
		h.updateAddonTaskStep(ctx, task, "delete_pvc", "succeeded", "Loki PVC 已处理", 90)
	} else {
		h.updateAddonTaskStep(ctx, task, "delete_pvc", "succeeded", "Loki PVC 保留", 90)
	}

	if err := h.markManagedLoggingAddonUninstalled(ctx, clusterID, userID); err != nil {
		h.failAddonTask(ctx, task, "保存卸载状态失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "persist", "succeeded", "套件状态已保存并解除托管 Loki 绑定", 100)
	h.finishAddonTask(ctx, task, "Succeeded", "")
}

func (h *AddonHandler) applyManagedLoggingLoki(ctx context.Context, clientset *kubernetes.Clientset, manifest managedLoggingManifest) error {
	if err := upsertNamespace(ctx, clientset, manifest.Namespace); err != nil {
		return err
	}
	if err := upsertServiceAccount(ctx, clientset, manifest.LokiServiceAccount); err != nil {
		return err
	}
	if err := upsertConfigMap(ctx, clientset, manifest.LokiConfigMap); err != nil {
		return err
	}
	if err := upsertService(ctx, clientset, manifest.LokiService); err != nil {
		return err
	}
	return upsertStatefulSet(ctx, clientset, manifest.LokiStatefulSet)
}

func (h *AddonHandler) applyManagedLoggingAlloy(ctx context.Context, clientset *kubernetes.Clientset, manifest managedLoggingManifest) error {
	if err := upsertServiceAccount(ctx, clientset, manifest.AlloyServiceAccount); err != nil {
		return err
	}
	if err := upsertClusterRole(ctx, clientset, manifest.AlloyClusterRole); err != nil {
		return err
	}
	if err := upsertClusterRoleBinding(ctx, clientset, manifest.AlloyClusterRoleBinding); err != nil {
		return err
	}
	if err := upsertConfigMap(ctx, clientset, manifest.AlloyConfigMap); err != nil {
		return err
	}
	return upsertDaemonSet(ctx, clientset, manifest.AlloyDaemonSet)
}

func (h *AddonHandler) waitManagedLoggingReady(ctx context.Context, clientset *kubernetes.Clientset, namespace string) error {
	if err := wait.PollUntilContextTimeout(ctx, 3*time.Second, 180*time.Second, true, func(ctx context.Context) (bool, error) {
		ss, err := clientset.AppsV1().StatefulSets(namespace).Get(ctx, managedLoggingLokiName, metav1.GetOptions{})
		if err != nil {
			return false, nil
		}
		return ss.Status.ReadyReplicas > 0 && endpointCountForService(ctx, clientset, namespace, managedLoggingLokiName) > 0, nil
	}); err != nil {
		return fmt.Errorf("Loki 未就绪: %w", err)
	}
	return wait.PollUntilContextTimeout(ctx, 3*time.Second, 180*time.Second, true, func(ctx context.Context) (bool, error) {
		ds, err := clientset.AppsV1().DaemonSets(namespace).Get(ctx, managedLoggingAlloyName, metav1.GetOptions{})
		if err != nil {
			return false, nil
		}
		return ds.Status.DesiredNumberScheduled > 0 && ds.Status.NumberReady == ds.Status.DesiredNumberScheduled, nil
	})
}

func (h *AddonHandler) runManagedLoggingWriteProbe(ctx context.Context, clusterID uint, userID uint, cfg loggingAddonConfig) (string, string) {
	end := time.Now().UTC()
	start := end.Add(-10 * time.Minute)
	query := fmt.Sprintf(`{namespace="%s"}`, escapeLogQLString(cfg.Managed.Namespace))
	resp, err := h.executeLoggingRangeQuery(ctx, clusterID, h.loggingAccessUserID(cfg, userID), cfg, query, start, end, 5, "backward", false, nil)
	if err != nil {
		return "warning", "Loki 已就绪，但最近日志探测未成功: " + err.Error()
	}
	if len(resp.Lines) == 0 {
		return "warning", "Loki 已就绪，但最近 10 分钟未查询到托管命名空间日志；应用日志进入后可再次诊断"
	}
	return "success", fmt.Sprintf("最近 10 分钟查询到 %d 行托管命名空间日志", len(resp.Lines))
}

func (h *AddonHandler) persistManagedLoggingAddon(ctx context.Context, clusterID uint, userID uint, req managedLoggingInstallRequest, healthStatus string, hash string, probeStatus string, probeMessage string) error {
	now := time.Now()
	cfg := managedLoggingRuntimeConfig(req, userID, probeStatus, probeMessage)
	if existingCfg, _, err := h.loadLoggingAddonConfig(ctx, clusterID); err == nil && existingCfg.Managed != nil && existingCfg.Managed.Production != nil && cfg.Managed != nil && cfg.Managed.Production == nil {
		cfg.Managed.Production = existingCfg.Managed.Production
		cfg.Tenant = existingCfg.Tenant
	}
	if healthStatus == "degraded" {
		cfg.Health = loggingHealthStatus{Status: "degraded", Ready: false, Message: firstNonEmpty(probeMessage, "托管 Loki / Alloy 未完全就绪"), LastCheckedAt: now.Format(time.RFC3339)}
		cfg.Collector = loggingComponentStatus{Mode: "managed", Status: "warning", Message: probeMessage}
	} else {
		cfg.Health = loggingHealthStatus{Status: "ready", Ready: true, Message: "托管 Loki 和 Alloy 已就绪", LastCheckedAt: now.Format(time.RFC3339)}
		cfg.Collector = loggingComponentStatus{Mode: "managed", Status: "ready", Message: "Alloy DaemonSet 已就绪"}
	}
	configJSON, _ := json.Marshal(cfg)
	summaryJSON, _ := json.Marshal(addonSummary{
		Loki:       cfg.Health.Status,
		Collector:  cfg.Collector.Status,
		Retention:  cfg.Retention.Status,
		Provider:   cfg.Provider,
		LogicalURL: cfg.Endpoint.LogicalURL,
		QueryMode:  cfg.QueryMode,
	})
	componentJSON, _ := json.Marshal(map[string]string{
		"loki":  req.LokiVersion,
		"alloy": req.AlloyVersion,
	})
	resourcesJSON, _ := json.Marshal(managedLoggingResourcePlans(req))
	namespace := req.Namespace
	version := req.LokiVersion
	addonVersion := managedLoggingVersionDefault
	manifestRevision := managedLoggingManifestRevision
	status := loggingAddonStatus(cfg)
	values := map[string]any{
		"display_name":            addonNameLogging,
		"mode":                    loggingModeManaged,
		"status":                  status,
		"namespace":               namespace,
		"version":                 version,
		"addon_version":           addonVersion,
		"manifest_revision":       manifestRevision,
		"component_versions_json": string(componentJSON),
		"config_json":             string(configJSON),
		"summary_json":            string(summaryJSON),
		"applied_resources_json":  string(resourcesJSON),
		"field_manager":           managedLoggingFieldManager,
		"last_detected_at":        now,
		"installed_by":            userID,
		"updated_at":              now,
	}
	if hash != "" {
		values["last_applied_hash"] = hash
	}
	var existing k8smodel.ClusterAddon
	err := h.db.WithContext(ctx).Where("cluster_id = ? AND addon_key = ?", clusterID, addonKeyLogging).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		addon := k8smodel.ClusterAddon{
			ClusterID:             uint64(clusterID),
			AddonKey:              addonKeyLogging,
			DisplayName:           addonNameLogging,
			Mode:                  loggingModeManaged,
			Status:                status,
			Namespace:             &namespace,
			Version:               &version,
			AddonVersion:          &addonVersion,
			ManifestRevision:      &manifestRevision,
			ComponentVersionsJSON: string(componentJSON),
			ConfigJSON:            string(configJSON),
			SummaryJSON:           string(summaryJSON),
			AppliedResourcesJSON:  string(resourcesJSON),
			FieldManager:          managedLoggingFieldManager,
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

func managedLoggingRuntimeConfig(req managedLoggingInstallRequest, userID uint, probeStatus string, probeMessage string) loggingAddonConfig {
	now := time.Now().Format(time.RFC3339)
	compat := map[string]bool{
		"cluster":       true,
		"namespace":     true,
		"pod":           true,
		"container":     true,
		"workload":      true,
		"workload_kind": true,
		"level":         true,
	}
	cfg := defaultLoggingConfig()
	cfg.Bound = true
	cfg.Provider = loggingProviderLoki
	cfg.Mode = loggingModeManaged
	cfg.Endpoint = loggingEndpointConfig{
		Type:        loggingEndpointClusterService,
		Namespace:   req.Namespace,
		ServiceName: managedLoggingLokiName,
		ServicePort: 3100,
		PortName:    "http",
		Scheme:      "http",
		LogicalURL:  fmt.Sprintf("http://%s.%s.svc:3100", managedLoggingLokiName, req.Namespace),
	}
	cfg.QueryLimits = loggingQueryLimits{
		MaxRangeSeconds: managedLoggingDefaultMaxRangeSeconds,
		MaxLines:        managedLoggingDefaultMaxLines,
		TimeoutSeconds:  managedLoggingDefaultTimeoutSeconds,
		MaxPods:         managedLoggingDefaultMaxPods,
	}
	cfg.LabelCompatibility = compat
	cfg.QueryMode = loggingQueryMode(compat)
	cfg.Capabilities = loggingCapabilitiesFromCompatibility(compat)
	cfg.Collector = loggingComponentStatus{Mode: "managed", Status: "ready", Message: "Alloy DaemonSet 已就绪"}
	cfg.Retention = loggingComponentStatus{Mode: "managed", Status: "enabled", Message: "Compactor retention 已启用，保留周期 " + req.Retention}
	cfg.GrafanaDatasource = loggingComponentStatus{Status: "skipped"}
	cfg.Health = loggingHealthStatus{Status: "ready", Ready: true, Message: "托管 Loki 和 Alloy 已就绪", LastCheckedAt: now}
	cfg.BoundBy = userID
	cfg.BoundAt = now
	cfg.LastTestedAt = now
	cfg.UpdatedBy = userID
	cfg.UpdatedAt = now
	cfg.Managed = &loggingManagedConfig{
		Namespace:            req.Namespace,
		StorageClassName:     req.StorageClassName,
		StorageSize:          req.StorageSize,
		Retention:            req.Retention,
		LokiImage:            req.LokiImage,
		AlloyImage:           req.AlloyImage,
		LokiVersion:          req.LokiVersion,
		AlloyVersion:         req.AlloyVersion,
		ImagePullPolicy:      req.ImagePullPolicy,
		CollectEvents:        req.CollectEvents,
		InstalledBy:          userID,
		InstalledAt:          now,
		LastWriteProbeAt:     now,
		LastWriteProbeStatus: probeStatus,
	}
	if req.Production != nil {
		policy := normalizeLoggingProductionPolicy(*req.Production)
		policy.Retention.Period = req.Retention
		cfg.Managed.Production = &policy
		cfg.Tenant.Mode = policy.Tenant.Mode
		cfg.Tenant.HeaderName = policy.Tenant.HeaderName
		cfg.Tenant.DefaultTenant = policy.Tenant.DefaultTenant
	}
	if probeMessage != "" {
		cfg.Managed.LastWriteProbeStatus = firstNonEmpty(probeStatus, "warning")
	}
	return cfg
}

func managedLoggingInstallTaskSteps() []addonTaskStep {
	return []addonTaskStep{
		{Key: "validate", Name: "校验参数", Status: "pending"},
		{Key: "apply_loki", Name: "应用 Loki", Status: "pending"},
		{Key: "apply_alloy", Name: "应用 Alloy", Status: "pending"},
		{Key: "wait_ready", Name: "等待就绪", Status: "pending"},
		{Key: "write_probe", Name: "写入探测", Status: "pending"},
		{Key: "persist", Name: "保存套件状态", Status: "pending"},
	}
}

func managedLoggingUninstallTaskSteps(deletePVC bool) []addonTaskStep {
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

func (h *AddonHandler) markManagedLoggingAddonUninstalled(ctx context.Context, clusterID uint, userID uint) error {
	cfg := defaultLoggingConfig()
	cfg.UpdatedBy = userID
	cfg.UpdatedAt = time.Now().Format(time.RFC3339)
	configJSON, _ := json.Marshal(cfg)
	summaryJSON, _ := json.Marshal(addonSummary{Loki: cfg.Health.Status, Collector: cfg.Collector.Status, Retention: cfg.Retention.Status, Provider: loggingProviderLoki})
	now := time.Now()
	var existing k8smodel.ClusterAddon
	err := h.db.WithContext(ctx).Where("cluster_id = ? AND addon_key = ?", clusterID, addonKeyLogging).First(&existing).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	return h.db.WithContext(ctx).Model(&existing).Updates(map[string]any{
		"mode":                    addonModeNotConfigured,
		"status":                  addonStatusNotConfigured,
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

func managedLoggingResourcePlans(req managedLoggingInstallRequest) []metricsServerResourcePlan {
	return []metricsServerResourcePlan{
		{Kind: "Namespace", Name: req.Namespace, Action: "apply"},
		{Kind: "ServiceAccount", Namespace: req.Namespace, Name: managedLoggingLokiName, Action: "apply"},
		{Kind: "ServiceAccount", Namespace: req.Namespace, Name: managedLoggingAlloyName, Action: "apply"},
		{Kind: "ConfigMap", Namespace: req.Namespace, Name: "loki-config", Action: "apply"},
		{Kind: "ConfigMap", Namespace: req.Namespace, Name: "alloy-config", Action: "apply"},
		{Kind: "Service", Namespace: req.Namespace, Name: managedLoggingLokiName, Action: "apply"},
		{Kind: "StatefulSet", Namespace: req.Namespace, Name: managedLoggingLokiName, Action: "apply"},
		{Kind: "ClusterRole", Name: managedLoggingAlloyName, Action: "apply"},
		{Kind: "ClusterRoleBinding", Name: managedLoggingAlloyName, Action: "apply"},
		{Kind: "DaemonSet", Namespace: req.Namespace, Name: managedLoggingAlloyName, Action: "apply"},
		{Kind: "PersistentVolumeClaim", Namespace: req.Namespace, Name: managedLoggingStatefulSetPVCName, Action: "keep_on_uninstall"},
	}
}

func managedLoggingWarnings(req managedLoggingInstallRequest, status managedLoggingStatusData) []string {
	warnings := []string{}
	if req.StorageClassName == "" {
		warnings = append(warnings, "未指定 StorageClass，将使用集群默认存储类；生产环境建议明确选择存储类。")
	}
	if status.ManagedByOpsHub && !status.Available {
		warnings = append(warnings, "检测到已有 OpsHub 托管日志资源但未完全就绪，本次安装会按相同名称修复。")
	}
	if (status.Loki.Exists && !status.Loki.ManagedByOpsHub) || (status.Alloy.Exists && !status.Alloy.ManagedByOpsHub) {
		warnings = append(warnings, "检测到同名但非 OpsHub 管理的 Loki / Alloy 资源，安装会被阻止。")
	}
	if policy := managedLoggingProductionPolicyForRequest(req); policy.ObjectStorage.Enabled {
		warnings = append(warnings, "对象存储配置会改写 Loki storage_config；切换前请确认 Secret 已存在且历史 PVC 数据迁移已完成。")
	}
	return warnings
}

func (h *AddonHandler) collectManagedLoggingLifecycleResources(ctx context.Context, clusterID uint, userID uint, req managedLoggingInstallRequest) ([]managedLoggingLifecycleResource, error) {
	clientset, err := h.loggingReadClientset(ctx, clusterID, userID)
	if err != nil {
		return nil, err
	}
	resources := managedLoggingExpectedLifecycleResources(req)
	for i := range resources {
		h.fillManagedLoggingLifecycleResource(ctx, clientset, &resources[i])
	}
	return resources, nil
}

func managedLoggingExpectedLifecycleResources(req managedLoggingInstallRequest) []managedLoggingLifecycleResource {
	return []managedLoggingLifecycleResource{
		managedLoggingLifecycleSpec("Namespace", "", req.Namespace, "stack", true, "keep"),
		managedLoggingLifecycleSpec("ServiceAccount", req.Namespace, managedLoggingLokiName, "loki", true, "delete"),
		managedLoggingLifecycleSpec("ServiceAccount", req.Namespace, managedLoggingAlloyName, "alloy", true, "delete"),
		managedLoggingLifecycleSpec("ConfigMap", req.Namespace, "loki-config", "loki", true, "delete"),
		managedLoggingLifecycleSpec("ConfigMap", req.Namespace, "alloy-config", "alloy", true, "delete"),
		managedLoggingLifecycleSpec("Service", req.Namespace, managedLoggingLokiName, "loki", true, "delete"),
		managedLoggingLifecycleSpec("StatefulSet", req.Namespace, managedLoggingLokiName, "loki", true, "delete"),
		managedLoggingLifecycleSpec("ClusterRole", "", managedLoggingAlloyName, "alloy", true, "delete"),
		managedLoggingLifecycleSpec("ClusterRoleBinding", "", managedLoggingAlloyName, "alloy", true, "delete"),
		managedLoggingLifecycleSpec("DaemonSet", req.Namespace, managedLoggingAlloyName, "alloy", true, "delete"),
		managedLoggingLifecycleSpec("PersistentVolumeClaim", req.Namespace, managedLoggingStatefulSetPVCName, "loki", true, "keep"),
	}
}

func managedLoggingLifecycleSpec(kind, namespace, name, component string, expected bool, action string) managedLoggingLifecycleResource {
	return managedLoggingLifecycleResource{Kind: kind, Namespace: namespace, Name: name, Component: component, Expected: expected, ActionOnUninstall: action}
}

func (h *AddonHandler) fillManagedLoggingLifecycleResource(ctx context.Context, clientset *kubernetes.Clientset, resource *managedLoggingLifecycleResource) {
	var obj metav1.Object
	var err error
	switch resource.Kind {
	case "Namespace":
		obj, err = clientset.CoreV1().Namespaces().Get(ctx, resource.Name, metav1.GetOptions{})
	case "ServiceAccount":
		obj, err = clientset.CoreV1().ServiceAccounts(resource.Namespace).Get(ctx, resource.Name, metav1.GetOptions{})
	case "ConfigMap":
		obj, err = clientset.CoreV1().ConfigMaps(resource.Namespace).Get(ctx, resource.Name, metav1.GetOptions{})
	case "Service":
		obj, err = clientset.CoreV1().Services(resource.Namespace).Get(ctx, resource.Name, metav1.GetOptions{})
	case "StatefulSet":
		obj, err = clientset.AppsV1().StatefulSets(resource.Namespace).Get(ctx, resource.Name, metav1.GetOptions{})
	case "DaemonSet":
		obj, err = clientset.AppsV1().DaemonSets(resource.Namespace).Get(ctx, resource.Name, metav1.GetOptions{})
	case "ClusterRole":
		obj, err = clientset.RbacV1().ClusterRoles().Get(ctx, resource.Name, metav1.GetOptions{})
	case "ClusterRoleBinding":
		obj, err = clientset.RbacV1().ClusterRoleBindings().Get(ctx, resource.Name, metav1.GetOptions{})
	case "PersistentVolumeClaim":
		obj, err = clientset.CoreV1().PersistentVolumeClaims(resource.Namespace).Get(ctx, resource.Name, metav1.GetOptions{})
	}
	if err != nil {
		if k8serrors.IsNotFound(err) {
			resource.Exists = false
			resource.Message = "资源不存在"
			return
		}
		resource.Message = err.Error()
		return
	}
	resource.Exists = true
	resource.UID = string(obj.GetUID())
	resource.ManagedByOpsHub = resource.Kind == "Namespace" || isOpsHubManagedLogging(obj.GetLabels(), obj.GetAnnotations())
	if resource.ManagedByOpsHub {
		resource.Message = "与 OpsHub 管理范围匹配"
	} else {
		resource.Message = "资源存在，但不带 OpsHub 管理标记"
	}
}

func managedLoggingUnmanagedResourceMessages(ctx context.Context, h *AddonHandler, clusterID uint, userID uint, req managedLoggingInstallRequest) []managedLoggingLifecycleResource {
	resources, err := h.collectManagedLoggingLifecycleResources(ctx, clusterID, userID, req)
	if err != nil {
		return nil
	}
	out := []managedLoggingLifecycleResource{}
	for _, item := range resources {
		if item.Kind == "Namespace" || item.Kind == "PersistentVolumeClaim" {
			continue
		}
		if item.Exists && !item.ManagedByOpsHub {
			out = append(out, item)
		}
	}
	return out
}

func (h *AddonHandler) deleteManagedLoggingWorkloads(ctx context.Context, clientset *kubernetes.Clientset, namespace string) error {
	if err := deleteStatefulSetIfManagedLogging(ctx, clientset, namespace, managedLoggingLokiName); err != nil {
		return err
	}
	return deleteDaemonSetIfManagedLogging(ctx, clientset, namespace, managedLoggingAlloyName)
}

func (h *AddonHandler) deleteManagedLoggingServicesAndConfig(ctx context.Context, clientset *kubernetes.Clientset, namespace string) error {
	if err := deleteServiceIfManagedLogging(ctx, clientset, namespace, managedLoggingLokiName); err != nil {
		return err
	}
	if err := deleteConfigMapIfManagedLogging(ctx, clientset, namespace, "loki-config"); err != nil {
		return err
	}
	return deleteConfigMapIfManagedLogging(ctx, clientset, namespace, "alloy-config")
}

func (h *AddonHandler) deleteManagedLoggingRBAC(ctx context.Context, clientset *kubernetes.Clientset, namespace string) error {
	if err := deleteServiceAccountIfManagedLogging(ctx, clientset, namespace, managedLoggingLokiName); err != nil {
		return err
	}
	if err := deleteServiceAccountIfManagedLogging(ctx, clientset, namespace, managedLoggingAlloyName); err != nil {
		return err
	}
	if err := deleteClusterRoleBindingIfManagedLogging(ctx, clientset, managedLoggingAlloyName); err != nil {
		return err
	}
	return deleteClusterRoleIfManagedLogging(ctx, clientset, managedLoggingAlloyName)
}

func managedLoggingLabels(component string) map[string]string {
	return map[string]string{
		"app.kubernetes.io/name":       component,
		"app.kubernetes.io/part-of":    "opshub",
		"app.kubernetes.io/component":  component,
		"app.kubernetes.io/managed-by": "opshub",
		"opshub.io/addon":              addonKeyLogging,
		"opshub.io/component":          component,
		"opshub.io/managed":            "true",
	}
}

func managedLoggingSelectorLabels(component string, instance string) map[string]string {
	return map[string]string{
		"app.kubernetes.io/name":     component,
		"app.kubernetes.io/instance": instance,
	}
}

func managedLoggingAnnotations() map[string]string {
	return map[string]string{
		"opshub.io/field-manager": managedLoggingFieldManager,
		"opshub.io/manifest":      managedLoggingManifestRevision,
	}
}

func isOpsHubManagedLogging(labels map[string]string, annotations map[string]string) bool {
	return labels["opshub.io/addon"] == addonKeyLogging &&
		(labels["opshub.io/managed"] == "true" || annotations["opshub.io/field-manager"] == managedLoggingFieldManager)
}

func managedLoggingLokiMessage(status managedLoggingLokiStatus) string {
	if !status.Exists {
		return "StatefulSet 不存在"
	}
	return fmt.Sprintf("Ready %d/%d，Endpoints: %d，PVC: %t，镜像 %s", status.ReadyReplicas, status.Replicas, status.EndpointCount, status.PVCExists, status.Image)
}

func managedLoggingAlloyMessage(status managedLoggingAlloyStatus) string {
	if !status.Exists {
		return "DaemonSet 不存在"
	}
	return fmt.Sprintf("Ready %d/%d，镜像 %s", status.ReadyNumber, status.DesiredNumber, status.Image)
}

func managedLoggingPullPolicy(value string) corev1.PullPolicy {
	switch value {
	case "Always":
		return corev1.PullAlways
	case "Never":
		return corev1.PullNever
	default:
		return corev1.PullIfNotPresent
	}
}

func managedLoggingRetentionHours(value string) (int, error) {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		value = managedLoggingDefaultRetention
	}
	if strings.HasSuffix(value, "d") {
		days, err := strconv.Atoi(strings.TrimSuffix(value, "d"))
		if err != nil || days <= 0 {
			return 0, fmt.Errorf("retention 必须是正整数天数或小时数，例如 30d / 720h")
		}
		return days * 24, nil
	}
	if strings.HasSuffix(value, "h") {
		hours, err := strconv.Atoi(strings.TrimSuffix(value, "h"))
		if err != nil || hours <= 0 {
			return 0, fmt.Errorf("retention 必须是正整数天数或小时数，例如 30d / 720h")
		}
		return hours, nil
	}
	return 0, fmt.Errorf("retention 必须以 d 或 h 结尾，例如 30d / 720h")
}

var kubernetesDNS1123Name = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

func validKubernetesName(value string) bool {
	return len(value) > 0 && len(value) <= 63 && kubernetesDNS1123Name.MatchString(value)
}

func imageUsesLatestTag(image string) bool {
	image = strings.TrimSpace(image)
	if image == "" {
		return false
	}
	lastSlash := strings.LastIndex(image, "/")
	lastColon := strings.LastIndex(image, ":")
	if lastColon <= lastSlash {
		return true
	}
	return strings.TrimSpace(image[lastColon+1:]) == "latest"
}

func (h *AddonHandler) findActiveAddonTask(ctx context.Context, clusterID uint, addonKey string) (*k8smodel.ClusterAddonTask, error) {
	var task k8smodel.ClusterAddonTask
	err := h.db.WithContext(ctx).
		Where("cluster_id = ? AND addon_key = ? AND status IN ?", clusterID, addonKey, []string{"Pending", "Running"}).
		Order("created_at DESC").
		First(&task).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &task, nil
}

func deleteStatefulSetIfManagedLogging(ctx context.Context, clientset *kubernetes.Clientset, namespace, name string) error {
	obj, err := clientset.AppsV1().StatefulSets(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if !isOpsHubManagedLogging(obj.Labels, obj.Annotations) {
		return nil
	}
	return clientset.AppsV1().StatefulSets(namespace).Delete(ctx, name, metav1.DeleteOptions{})
}

func deleteDaemonSetIfManagedLogging(ctx context.Context, clientset *kubernetes.Clientset, namespace, name string) error {
	obj, err := clientset.AppsV1().DaemonSets(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if !isOpsHubManagedLogging(obj.Labels, obj.Annotations) {
		return nil
	}
	return clientset.AppsV1().DaemonSets(namespace).Delete(ctx, name, metav1.DeleteOptions{})
}

func deleteConfigMapIfManagedLogging(ctx context.Context, clientset *kubernetes.Clientset, namespace, name string) error {
	obj, err := clientset.CoreV1().ConfigMaps(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if !isOpsHubManagedLogging(obj.Labels, obj.Annotations) {
		return nil
	}
	return clientset.CoreV1().ConfigMaps(namespace).Delete(ctx, name, metav1.DeleteOptions{})
}

func deleteServiceIfManagedLogging(ctx context.Context, clientset *kubernetes.Clientset, namespace, name string) error {
	obj, err := clientset.CoreV1().Services(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if !isOpsHubManagedLogging(obj.Labels, obj.Annotations) {
		return nil
	}
	return clientset.CoreV1().Services(namespace).Delete(ctx, name, metav1.DeleteOptions{})
}

func deleteServiceAccountIfManagedLogging(ctx context.Context, clientset *kubernetes.Clientset, namespace, name string) error {
	obj, err := clientset.CoreV1().ServiceAccounts(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if !isOpsHubManagedLogging(obj.Labels, obj.Annotations) {
		return nil
	}
	return clientset.CoreV1().ServiceAccounts(namespace).Delete(ctx, name, metav1.DeleteOptions{})
}

func deleteClusterRoleBindingIfManagedLogging(ctx context.Context, clientset *kubernetes.Clientset, name string) error {
	obj, err := clientset.RbacV1().ClusterRoleBindings().Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if !isOpsHubManagedLogging(obj.Labels, obj.Annotations) {
		return nil
	}
	return clientset.RbacV1().ClusterRoleBindings().Delete(ctx, name, metav1.DeleteOptions{})
}

func deleteClusterRoleIfManagedLogging(ctx context.Context, clientset *kubernetes.Clientset, name string) error {
	obj, err := clientset.RbacV1().ClusterRoles().Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if !isOpsHubManagedLogging(obj.Labels, obj.Annotations) {
		return nil
	}
	return clientset.RbacV1().ClusterRoles().Delete(ctx, name, metav1.DeleteOptions{})
}

func deletePersistentVolumeClaimIfManagedLogging(ctx context.Context, clientset *kubernetes.Clientset, namespace, name string) error {
	obj, err := clientset.CoreV1().PersistentVolumeClaims(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if !isOpsHubManagedLogging(obj.Labels, obj.Annotations) {
		return nil
	}
	return clientset.CoreV1().PersistentVolumeClaims(namespace).Delete(ctx, name, metav1.DeleteOptions{})
}
