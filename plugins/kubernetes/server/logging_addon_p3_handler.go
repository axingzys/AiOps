package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

const (
	errorCodeLoggingManagedOnly    = "LOGGING_MANAGED_ONLY"
	errorCodeLoggingConfigMissing  = "LOGGING_CONFIG_MISSING"
	errorCodeLoggingDriftUnmanaged = "LOGGING_DRIFT_UNMANAGED_RESOURCE"
)

type loggingProductionPolicy struct {
	Retention     loggingRetentionPolicy        `json:"retention"`
	ObjectStorage loggingObjectStoragePolicy    `json:"objectStorage"`
	Tenant        loggingProductionTenantPolicy `json:"tenant"`
	Capacity      loggingCapacityPlan           `json:"capacity"`
}

type loggingRetentionPolicy struct {
	Period string `json:"period"`
	Mode   string `json:"mode"`
}

type loggingObjectStoragePolicy struct {
	Enabled           bool   `json:"enabled"`
	Provider          string `json:"provider"`
	Endpoint          string `json:"endpoint,omitempty"`
	Region            string `json:"region,omitempty"`
	BucketName        string `json:"bucketName,omitempty"`
	SecretRef         string `json:"secretRef,omitempty"`
	AccessKeyField    string `json:"accessKeyField,omitempty"`
	SecretKeyField    string `json:"secretKeyField,omitempty"`
	Insecure          bool   `json:"insecure,omitempty"`
	ForcePathStyle    bool   `json:"forcePathStyle,omitempty"`
	MigrationRequired bool   `json:"migrationRequired,omitempty"`
}

type loggingProductionTenantPolicy struct {
	Mode          string `json:"mode"`
	HeaderName    string `json:"headerName,omitempty"`
	DefaultTenant string `json:"defaultTenant,omitempty"`
}

type loggingCapacityPlan struct {
	DailyIngestGB        float64 `json:"dailyIngestGb"`
	CompressionRatio     float64 `json:"compressionRatio"`
	ReplicationFactor    int     `json:"replicationFactor"`
	IndexOverheadPercent float64 `json:"indexOverheadPercent"`
	SafetyFactor         float64 `json:"safetyFactor"`
}

type loggingCapacityEstimateRequest struct {
	Retention            string  `json:"retention"`
	StorageSize          string  `json:"storageSize"`
	DailyIngestGB        float64 `json:"dailyIngestGb"`
	CompressionRatio     float64 `json:"compressionRatio"`
	ReplicationFactor    int     `json:"replicationFactor"`
	IndexOverheadPercent float64 `json:"indexOverheadPercent"`
	SafetyFactor         float64 `json:"safetyFactor"`
}

type loggingCapacityEstimateResponse struct {
	RetentionHours      int      `json:"retentionHours"`
	RetentionDays       float64  `json:"retentionDays"`
	DailyIngestGB       float64  `json:"dailyIngestGb"`
	EstimatedStorageGB  float64  `json:"estimatedStorageGb"`
	ConfiguredStorageGB float64  `json:"configuredStorageGb"`
	HeadroomGB          float64  `json:"headroomGb"`
	Status              string   `json:"status"`
	Message             string   `json:"message"`
	Warnings            []string `json:"warnings,omitempty"`
	GeneratedAt         string   `json:"generatedAt"`
}

type loggingProductionStatusResponse struct {
	Policy      loggingProductionPolicy         `json:"policy"`
	Estimate    loggingCapacityEstimateResponse `json:"estimate"`
	Alerts      []loggingAlertTemplate          `json:"alerts"`
	Drift       *loggingManagedDriftResponse    `json:"drift,omitempty"`
	GeneratedAt string                          `json:"generatedAt"`
}

type loggingAlertTemplate struct {
	Key         string            `json:"key"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Scope       string            `json:"scope"`
	Severity    string            `json:"severity"`
	LogQL       string            `json:"logql"`
	Duration    string            `json:"duration"`
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
}

type loggingManagedDriftResource struct {
	Kind            string `json:"kind"`
	Namespace       string `json:"namespace,omitempty"`
	Name            string `json:"name"`
	Component       string `json:"component"`
	Exists          bool   `json:"exists"`
	ManagedByOpsHub bool   `json:"managedByOpsHub"`
	ExpectedHash    string `json:"expectedHash,omitempty"`
	ActualHash      string `json:"actualHash,omitempty"`
	Drifted         bool   `json:"drifted"`
	Message         string `json:"message,omitempty"`
}

type loggingManagedDriftSummary struct {
	Expected  int `json:"expected"`
	Existing  int `json:"existing"`
	Missing   int `json:"missing"`
	Unmanaged int `json:"unmanaged"`
	Drifted   int `json:"drifted"`
}

type loggingManagedDriftResponse struct {
	Status     string                        `json:"status"`
	Summary    loggingManagedDriftSummary    `json:"summary"`
	Resources  []loggingManagedDriftResource `json:"resources"`
	Warnings   []string                      `json:"warnings,omitempty"`
	DetectedAt string                        `json:"detectedAt"`
}

type loggingUpgradePreviewResponse struct {
	Preview  managedLoggingPreviewResponse   `json:"preview"`
	Estimate loggingCapacityEstimateResponse `json:"estimate"`
	Drift    loggingManagedDriftResponse     `json:"drift"`
}

type loggingRollbackRequest struct {
	IdempotencyKey string `json:"idempotencyKey"`
}

func (h *AddonHandler) GetLoggingProductionStatus(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	cfg, _, err := h.loadLoggingAddonConfig(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取日志套件配置失败: " + err.Error()})
		return
	}
	policy := loggingProductionPolicyFromConfig(cfg)
	estimate := loggingCapacityEstimate(loggingCapacityEstimateRequest{
		Retention:            policy.Retention.Period,
		StorageSize:          managedStorageSizeFromConfig(cfg),
		DailyIngestGB:        policy.Capacity.DailyIngestGB,
		CompressionRatio:     policy.Capacity.CompressionRatio,
		ReplicationFactor:    policy.Capacity.ReplicationFactor,
		IndexOverheadPercent: policy.Capacity.IndexOverheadPercent,
		SafetyFactor:         policy.Capacity.SafetyFactor,
	})
	var drift *loggingManagedDriftResponse
	if cfg.Mode == loggingModeManaged && cfg.Managed != nil {
		if resp, err := h.detectManagedLoggingDrift(c.Request.Context(), clusterID, userID); err == nil {
			drift = &resp
		}
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": loggingProductionStatusResponse{
		Policy:      policy,
		Estimate:    estimate,
		Alerts:      loggingAlertTemplates(),
		Drift:       drift,
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
	}})
}

func (h *AddonHandler) SaveLoggingProductionPolicy(c *gin.Context) {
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
	var policy loggingProductionPolicy
	if err := c.ShouldBindJSON(&policy); err != nil {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "请求参数错误: "+err.Error())
		return
	}
	policy = normalizeLoggingProductionPolicy(policy)
	if err := validateLoggingProductionPolicy(policy); err != nil {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, err.Error())
		return
	}
	cfg, _, err := h.loadLoggingAddonConfig(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取日志套件配置失败: " + err.Error()})
		return
	}
	cfg.Tenant.Mode = policy.Tenant.Mode
	cfg.Tenant.HeaderName = policy.Tenant.HeaderName
	cfg.Tenant.DefaultTenant = policy.Tenant.DefaultTenant
	cfg.UpdatedBy = userID
	cfg.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if cfg.Managed != nil {
		cfg.Managed.Production = &policy
		cfg.Managed.Retention = policy.Retention.Period
		cfg.Retention = loggingComponentStatus{Mode: "managed", Status: "enabled", Message: "Compactor retention 已配置，保留周期 " + policy.Retention.Period}
	}
	if err := h.persistLoggingAddonConfig(c.Request.Context(), clusterID, userID, cfg); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "保存生产策略失败: " + err.Error()})
		return
	}
	estimate := loggingCapacityEstimate(loggingCapacityEstimateRequest{
		Retention:            policy.Retention.Period,
		StorageSize:          managedStorageSizeFromConfig(cfg),
		DailyIngestGB:        policy.Capacity.DailyIngestGB,
		CompressionRatio:     policy.Capacity.CompressionRatio,
		ReplicationFactor:    policy.Capacity.ReplicationFactor,
		IndexOverheadPercent: policy.Capacity.IndexOverheadPercent,
		SafetyFactor:         policy.Capacity.SafetyFactor,
	})
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": gin.H{"policy": policy, "estimate": estimate}})
}

func (h *AddonHandler) EstimateLoggingCapacity(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	var req loggingCapacityEstimateRequest
	if err := c.ShouldBindJSON(&req); err != nil && err.Error() != "EOF" {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "请求参数错误: "+err.Error())
		return
	}
	if strings.TrimSpace(req.StorageSize) == "" {
		if cfg, _, err := h.loadLoggingAddonConfig(c.Request.Context(), clusterID); err == nil {
			req.StorageSize = managedStorageSizeFromConfig(cfg)
			if strings.TrimSpace(req.Retention) == "" && cfg.Managed != nil {
				req.Retention = cfg.Managed.Retention
			}
		}
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": loggingCapacityEstimate(req)})
}

func (h *AddonHandler) GetLoggingAlertTemplates(c *gin.Context) {
	if _, ok := parseClusterIDParam(c, "clusterId"); !ok {
		return
	}
	if _, ok := GetCurrentUserID(c); !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": gin.H{"items": loggingAlertTemplates()}})
}

func (h *AddonHandler) DetectManagedLoggingDrift(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	resp, err := h.detectManagedLoggingDrift(c.Request.Context(), clusterID, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "检测托管日志套件漂移失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": resp})
}

func (h *AddonHandler) PreviewManagedLoggingUpgrade(c *gin.Context) {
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
	cfg, _, err := h.loadLoggingAddonConfig(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取日志套件配置失败: " + err.Error()})
		return
	}
	if cfg.Mode != loggingModeManaged || cfg.Managed == nil {
		writeLoggingError(c, http.StatusConflict, errorCodeLoggingManagedOnly, "只有 OpsHub 托管日志套件支持升级预览")
		return
	}
	status, err := h.collectManagedLoggingStatus(c.Request.Context(), clusterID, userID, req.Namespace)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取托管日志套件状态失败: " + err.Error()})
		return
	}
	req = managedLoggingInstallRequestWithProduction(req, cfg)
	manifest := buildManagedLoggingManifest(req, clusterID)
	manifestYAML, err := managedLoggingManifestYAML(manifest)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "生成 YAML 失败: " + err.Error()})
		return
	}
	drift, _ := h.detectManagedLoggingDrift(c.Request.Context(), clusterID, userID)
	policy := managedLoggingProductionPolicyForRequest(req)
	estimate := loggingCapacityEstimate(loggingCapacityEstimateRequest{
		Retention:            req.Retention,
		StorageSize:          req.StorageSize,
		DailyIngestGB:        policy.Capacity.DailyIngestGB,
		CompressionRatio:     policy.Capacity.CompressionRatio,
		ReplicationFactor:    policy.Capacity.ReplicationFactor,
		IndexOverheadPercent: policy.Capacity.IndexOverheadPercent,
		SafetyFactor:         policy.Capacity.SafetyFactor,
	})
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": loggingUpgradePreviewResponse{
		Preview: managedLoggingPreviewResponse{
			Namespace:   req.Namespace,
			YAML:        manifestYAML,
			Resources:   managedLoggingResourcePlans(req),
			Warnings:    managedLoggingUpgradeWarnings(req, cfg, status),
			Status:      status,
			GeneratedAt: time.Now().Format(time.RFC3339),
		},
		Estimate: estimate,
		Drift:    drift,
	}})
}

func (h *AddonHandler) UpgradeManagedLogging(c *gin.Context) {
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
	cfg, _, err := h.loadLoggingAddonConfig(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取日志套件配置失败: " + err.Error()})
		return
	}
	if cfg.Mode != loggingModeManaged || cfg.Managed == nil {
		writeLoggingError(c, http.StatusConflict, errorCodeLoggingManagedOnly, "只有 OpsHub 托管日志套件支持升级")
		return
	}
	req = managedLoggingInstallRequestWithProduction(req, cfg)
	active, err := h.findActiveAddonTask(c.Request.Context(), clusterID, addonKeyLogging)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "检查运行中任务失败: " + err.Error()})
		return
	}
	if active != nil && strings.TrimSpace(req.IdempotencyKey) == "" {
		c.JSON(http.StatusConflict, gin.H{"code": http.StatusConflict, "errorCode": errorCodeManagedLoggingAlreadyRunning, "message": "日志套件已有安装、升级或卸载任务正在运行", "data": h.addonTaskResponse(active)})
		return
	}
	if unmanaged := managedLoggingUnmanagedResourceMessages(c.Request.Context(), h, clusterID, userID, req); len(unmanaged) > 0 {
		c.JSON(http.StatusConflict, gin.H{"code": http.StatusConflict, "errorCode": errorCodeManagedLoggingUnmanaged, "message": "检测到同名但非 OpsHub 管理的日志资源，已阻止升级覆盖。", "data": gin.H{"resources": unmanaged}})
		return
	}
	clientset, err := h.loggingReadClientset(c.Request.Context(), clusterID, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取集群连接失败: " + err.Error()})
		return
	}
	task, reused, err := h.createAddonTask(c.Request.Context(), clusterID, userID, addonKeyLogging, "upgrade_managed_logging", req.IdempotencyKey, managedLoggingUpgradeTaskSteps())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "创建任务失败: " + err.Error()})
		return
	}
	if !reused && task.Status == "Pending" {
		go h.runManagedLoggingInstallTask(uint(clusterID), userID, task.ID, req, managedLoggingStatusData{}, clientset)
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": h.addonTaskResponse(task)})
}

func (h *AddonHandler) RollbackManagedLogging(c *gin.Context) {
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
	var req loggingRollbackRequest
	if err := c.ShouldBindJSON(&req); err != nil && err.Error() != "EOF" {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "请求参数错误: "+err.Error())
		return
	}
	installReq, err := h.savedManagedLoggingInstallRequest(c.Request.Context(), clusterID)
	if err != nil {
		writeLoggingError(c, http.StatusConflict, errorCodeLoggingConfigMissing, err.Error())
		return
	}
	drift, err := h.detectManagedLoggingDrift(c.Request.Context(), clusterID, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "回滚前检测资源漂移失败: " + err.Error()})
		return
	}
	if drift.Summary.Unmanaged > 0 {
		c.JSON(http.StatusConflict, gin.H{"code": http.StatusConflict, "errorCode": errorCodeLoggingDriftUnmanaged, "message": "检测到同名但非 OpsHub 管理的资源，已阻止回滚覆盖。", "data": drift})
		return
	}
	clientset, err := h.loggingReadClientset(c.Request.Context(), clusterID, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取集群连接失败: " + err.Error()})
		return
	}
	task, reused, err := h.createAddonTask(c.Request.Context(), clusterID, userID, addonKeyLogging, "rollback_managed_logging", req.IdempotencyKey, managedLoggingRollbackTaskSteps())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "创建任务失败: " + err.Error()})
		return
	}
	if !reused && task.Status == "Pending" {
		go h.runManagedLoggingInstallTask(uint(clusterID), userID, task.ID, installReq, managedLoggingStatusData{}, clientset)
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": h.addonTaskResponse(task)})
}

func (h *AddonHandler) detectManagedLoggingDrift(ctx context.Context, clusterID uint, userID uint) (loggingManagedDriftResponse, error) {
	req, err := h.savedManagedLoggingInstallRequest(ctx, clusterID)
	if err != nil {
		return loggingManagedDriftResponse{}, err
	}
	clientset, err := h.loggingReadClientset(ctx, clusterID, userID)
	if err != nil {
		return loggingManagedDriftResponse{}, err
	}
	resources, err := h.collectManagedLoggingLifecycleResources(ctx, clusterID, userID, req)
	if err != nil {
		return loggingManagedDriftResponse{}, err
	}
	expectedHashes := managedLoggingExpectedHashes(req, clusterID)
	items := make([]loggingManagedDriftResource, 0, len(resources))
	summary := loggingManagedDriftSummary{Expected: len(resources)}
	for _, resource := range resources {
		item := loggingManagedDriftResource{
			Kind:            resource.Kind,
			Namespace:       resource.Namespace,
			Name:            resource.Name,
			Component:       resource.Component,
			Exists:          resource.Exists,
			ManagedByOpsHub: resource.ManagedByOpsHub,
			Message:         resource.Message,
		}
		if resource.Exists {
			summary.Existing++
		} else {
			summary.Missing++
			item.Drifted = true
		}
		if resource.Exists && !resource.ManagedByOpsHub && resource.Kind != "Namespace" && resource.Kind != "PersistentVolumeClaim" {
			summary.Unmanaged++
			item.Drifted = true
		}
		if expected := expectedHashes[managedLoggingDriftKey(resource.Kind, resource.Namespace, resource.Name)]; expected != "" && resource.Exists && resource.ManagedByOpsHub {
			item.ExpectedHash = expected
			item.ActualHash = actualManagedLoggingResourceHash(ctx, clientset, resource)
			if item.ActualHash != "" && item.ActualHash != expected {
				item.Drifted = true
			}
		}
		if item.Drifted {
			summary.Drifted++
			if item.Message == "" {
				item.Message = "资源与 OpsHub 保存配置不一致"
			}
		}
		items = append(items, item)
	}
	status := "in_sync"
	warnings := []string{}
	if summary.Unmanaged > 0 {
		status = "blocked"
		warnings = append(warnings, "存在同名但非 OpsHub 管理的资源，升级/回滚会被阻止。")
	} else if summary.Drifted > 0 || summary.Missing > 0 {
		status = "drifted"
		warnings = append(warnings, "检测到资源缺失或配置漂移，可使用回滚重新应用 OpsHub 保存配置。")
	}
	return loggingManagedDriftResponse{Status: status, Summary: summary, Resources: items, Warnings: warnings, DetectedAt: time.Now().UTC().Format(time.RFC3339)}, nil
}

func loggingProductionPolicyFromConfig(cfg loggingAddonConfig) loggingProductionPolicy {
	policy := defaultLoggingProductionPolicy()
	if cfg.Managed != nil {
		policy.Retention.Period = firstNonEmpty(cfg.Managed.Retention, policy.Retention.Period)
		if cfg.Managed.Production != nil {
			policy = normalizeLoggingProductionPolicy(*cfg.Managed.Production)
			policy.Retention.Period = firstNonEmpty(policy.Retention.Period, cfg.Managed.Retention, managedLoggingDefaultRetention)
		}
	}
	policy.Tenant.Mode = firstNonEmpty(cfg.Tenant.Mode, policy.Tenant.Mode)
	policy.Tenant.HeaderName = firstNonEmpty(cfg.Tenant.HeaderName, policy.Tenant.HeaderName)
	policy.Tenant.DefaultTenant = firstNonEmpty(cfg.Tenant.DefaultTenant, policy.Tenant.DefaultTenant)
	return normalizeLoggingProductionPolicy(policy)
}

func defaultLoggingProductionPolicy() loggingProductionPolicy {
	return loggingProductionPolicy{
		Retention: loggingRetentionPolicy{Period: managedLoggingDefaultRetention, Mode: "global"},
		ObjectStorage: loggingObjectStoragePolicy{
			Enabled:        false,
			Provider:       "filesystem",
			AccessKeyField: "access_key_id",
			SecretKeyField: "secret_access_key",
		},
		Tenant: loggingProductionTenantPolicy{Mode: "disabled", HeaderName: "X-Scope-OrgID"},
		Capacity: loggingCapacityPlan{
			DailyIngestGB:        5,
			CompressionRatio:     0.5,
			ReplicationFactor:    1,
			IndexOverheadPercent: 15,
			SafetyFactor:         1.3,
		},
	}
}

func normalizeLoggingProductionPolicy(policy loggingProductionPolicy) loggingProductionPolicy {
	defaults := defaultLoggingProductionPolicy()
	policy.Retention.Period = firstNonEmpty(strings.TrimSpace(policy.Retention.Period), defaults.Retention.Period)
	policy.Retention.Mode = firstNonEmpty(strings.TrimSpace(policy.Retention.Mode), defaults.Retention.Mode)
	policy.ObjectStorage.Provider = firstNonEmpty(strings.TrimSpace(policy.ObjectStorage.Provider), defaults.ObjectStorage.Provider)
	policy.ObjectStorage.Endpoint = strings.TrimSpace(policy.ObjectStorage.Endpoint)
	policy.ObjectStorage.Region = strings.TrimSpace(policy.ObjectStorage.Region)
	policy.ObjectStorage.BucketName = strings.TrimSpace(policy.ObjectStorage.BucketName)
	policy.ObjectStorage.SecretRef = strings.TrimSpace(policy.ObjectStorage.SecretRef)
	policy.ObjectStorage.AccessKeyField = firstNonEmpty(strings.TrimSpace(policy.ObjectStorage.AccessKeyField), defaults.ObjectStorage.AccessKeyField)
	policy.ObjectStorage.SecretKeyField = firstNonEmpty(strings.TrimSpace(policy.ObjectStorage.SecretKeyField), defaults.ObjectStorage.SecretKeyField)
	policy.ObjectStorage.MigrationRequired = policy.ObjectStorage.Enabled
	policy.Tenant.Mode = firstNonEmpty(strings.TrimSpace(policy.Tenant.Mode), defaults.Tenant.Mode)
	policy.Tenant.HeaderName = firstNonEmpty(strings.TrimSpace(policy.Tenant.HeaderName), defaults.Tenant.HeaderName)
	policy.Tenant.DefaultTenant = strings.TrimSpace(policy.Tenant.DefaultTenant)
	if policy.Capacity.DailyIngestGB <= 0 {
		policy.Capacity.DailyIngestGB = defaults.Capacity.DailyIngestGB
	}
	if policy.Capacity.CompressionRatio <= 0 || policy.Capacity.CompressionRatio > 1 {
		policy.Capacity.CompressionRatio = defaults.Capacity.CompressionRatio
	}
	if policy.Capacity.ReplicationFactor <= 0 {
		policy.Capacity.ReplicationFactor = defaults.Capacity.ReplicationFactor
	}
	if policy.Capacity.IndexOverheadPercent < 0 {
		policy.Capacity.IndexOverheadPercent = defaults.Capacity.IndexOverheadPercent
	}
	if policy.Capacity.SafetyFactor <= 0 {
		policy.Capacity.SafetyFactor = defaults.Capacity.SafetyFactor
	}
	return policy
}

func validateLoggingProductionPolicy(policy loggingProductionPolicy) error {
	if _, err := managedLoggingRetentionHours(policy.Retention.Period); err != nil {
		return err
	}
	if policy.ObjectStorage.Enabled {
		if policy.ObjectStorage.Provider == "filesystem" {
			return fmt.Errorf("启用对象存储时 provider 不能是 filesystem")
		}
		if policy.ObjectStorage.BucketName == "" {
			return fmt.Errorf("启用对象存储必须填写 bucketName")
		}
		if policy.ObjectStorage.SecretRef == "" {
			return fmt.Errorf("启用对象存储必须填写 SecretRef，凭据不能进入 config_json")
		}
	}
	switch policy.Tenant.Mode {
	case "disabled", "single", "header":
	default:
		return fmt.Errorf("tenant.mode 仅支持 disabled / single / header")
	}
	return nil
}

func managedStorageSizeFromConfig(cfg loggingAddonConfig) string {
	if cfg.Managed != nil && strings.TrimSpace(cfg.Managed.StorageSize) != "" {
		return cfg.Managed.StorageSize
	}
	return managedLoggingDefaultStorageSize
}

func loggingCapacityEstimate(req loggingCapacityEstimateRequest) loggingCapacityEstimateResponse {
	policy := defaultLoggingProductionPolicy()
	retention := firstNonEmpty(strings.TrimSpace(req.Retention), managedLoggingDefaultRetention)
	hours, err := managedLoggingRetentionHours(retention)
	if err != nil {
		hours, _ = managedLoggingRetentionHours(managedLoggingDefaultRetention)
	}
	daily := req.DailyIngestGB
	if daily <= 0 {
		daily = policy.Capacity.DailyIngestGB
	}
	compression := req.CompressionRatio
	if compression <= 0 || compression > 1 {
		compression = policy.Capacity.CompressionRatio
	}
	replicas := req.ReplicationFactor
	if replicas <= 0 {
		replicas = policy.Capacity.ReplicationFactor
	}
	indexOverhead := req.IndexOverheadPercent
	if indexOverhead < 0 {
		indexOverhead = policy.Capacity.IndexOverheadPercent
	}
	safety := req.SafetyFactor
	if safety <= 0 {
		safety = policy.Capacity.SafetyFactor
	}
	days := float64(hours) / 24
	estimated := daily * days * compression * float64(replicas)
	estimated = estimated * (1 + indexOverhead/100) * safety
	configured := quantityToGiB(req.StorageSize)
	headroom := configured - estimated
	status := "unknown"
	message := "未配置 PVC 容量或对象存储容量，无法判断余量。"
	warnings := []string{}
	if configured > 0 {
		switch {
		case headroom < 0:
			status = "insufficient"
			message = "估算容量超过当前 PVC 容量，建议缩短 retention、扩容或切换对象存储。"
			warnings = append(warnings, "当前配置存在磁盘写满风险。")
		case configured > 0 && estimated/configured > 0.8:
			status = "warning"
			message = "估算使用量超过 80%，建议预留更多空间。"
			warnings = append(warnings, "当前容量余量偏低。")
		default:
			status = "ok"
			message = "估算容量在当前 PVC 容量范围内。"
		}
	}
	return loggingCapacityEstimateResponse{
		RetentionHours:      hours,
		RetentionDays:       roundFloat(days, 2),
		DailyIngestGB:       roundFloat(daily, 2),
		EstimatedStorageGB:  roundFloat(estimated, 2),
		ConfiguredStorageGB: roundFloat(configured, 2),
		HeadroomGB:          roundFloat(headroom, 2),
		Status:              status,
		Message:             message,
		Warnings:            warnings,
		GeneratedAt:         time.Now().UTC().Format(time.RFC3339),
	}
}

func quantityToGiB(value string) float64 {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	q, err := resource.ParseQuantity(value)
	if err != nil {
		return 0
	}
	return float64(q.Value()) / (1024 * 1024 * 1024)
}

func roundFloat(value float64, places int) float64 {
	pow := math.Pow(10, float64(places))
	return math.Round(value*pow) / pow
}

func loggingAlertTemplates() []loggingAlertTemplate {
	return []loggingAlertTemplate{
		{
			Key:         "workload_error_rate",
			Name:        "工作负载 error 日志过多",
			Description: "5 分钟内指定工作负载 error/fatal/panic 日志超过阈值。",
			Scope:       "workload",
			Severity:    "warning",
			Duration:    "5m",
			LogQL:       `sum by (namespace, workload) (count_over_time({namespace="$namespace", workload="$workload"} |~ "(?i)(error|fatal|panic)" [5m])) > $threshold`,
			Labels:      map[string]string{"source": "opshub", "addon": "logging", "severity": "warning"},
			Annotations: map[string]string{"summary": "工作负载日志错误数过高", "description": "最近 5 分钟 error/fatal/panic 日志超过阈值。"},
		},
		{
			Key:         "pod_crashloop_or_oom",
			Name:        "Pod CrashLoop/OOM 事件",
			Description: "捕获 CrashLoopBackOff、BackOff、OOMKilled 等事件日志。",
			Scope:       "pod",
			Severity:    "critical",
			Duration:    "5m",
			LogQL:       `sum by (namespace, pod) (count_over_time({namespace="$namespace"} |~ "(CrashLoopBackOff|OOMKilled|Back-off|BackOff)" [5m])) > 0`,
			Labels:      map[string]string{"source": "opshub", "addon": "logging", "severity": "critical"},
			Annotations: map[string]string{"summary": "Pod 发生 CrashLoop/OOM 事件", "description": "检查 Pod 事件和容器日志上下文。"},
		},
		{
			Key:         "namespace_log_drop",
			Name:        "Namespace 日志写入下降",
			Description: "用于观察 namespace 日志量突然下降，识别采集器或应用写日志异常。",
			Scope:       "namespace",
			Severity:    "warning",
			Duration:    "10m",
			LogQL:       `sum(count_over_time({namespace="$namespace"} [10m])) < $min_lines`,
			Labels:      map[string]string{"source": "opshub", "addon": "logging", "severity": "warning"},
			Annotations: map[string]string{"summary": "Namespace 日志写入下降", "description": "日志量低于阈值，可能是应用无输出或采集链路异常。"},
		},
		{
			Key:         "app_exception",
			Name:        "应用异常关键字",
			Description: "匹配 exception、panic、fatal 等通用异常关键字。",
			Scope:       "workload",
			Severity:    "warning",
			Duration:    "5m",
			LogQL:       `sum by (namespace, workload, pod) (count_over_time({namespace="$namespace"} |~ "(?i)(exception|panic|fatal)" [5m])) > $threshold`,
			Labels:      map[string]string{"source": "opshub", "addon": "logging", "severity": "warning"},
			Annotations: map[string]string{"summary": "应用日志出现异常关键字", "description": "检查聚合日志上下文并定位异常请求。"},
		},
	}
}

func managedLoggingUpgradeWarnings(req managedLoggingInstallRequest, cfg loggingAddonConfig, status managedLoggingStatusData) []string {
	warnings := managedLoggingWarnings(req, status)
	if cfg.Managed != nil {
		if cfg.Managed.LokiImage != "" && cfg.Managed.LokiImage != req.LokiImage {
			warnings = append(warnings, "Loki 镜像将变化，升级前建议确认版本兼容性。")
		}
		if cfg.Managed.StorageSize != "" && cfg.Managed.StorageSize != req.StorageSize {
			warnings = append(warnings, "StatefulSet volumeClaimTemplates 的容量变更不会自动扩容已存在 PVC，请结合存储类能力单独确认。")
		}
		if cfg.Managed.Retention != "" && cfg.Managed.Retention != req.Retention {
			warnings = append(warnings, "Retention 变更会影响后续 compactor 清理行为，不会立即同步删除历史块。")
		}
	}
	return warnings
}

func managedLoggingUpgradeTaskSteps() []addonTaskStep {
	steps := managedLoggingInstallTaskSteps()
	for i := range steps {
		steps[i].Name = strings.ReplaceAll(steps[i].Name, "应用", "升级")
	}
	return steps
}

func managedLoggingRollbackTaskSteps() []addonTaskStep {
	steps := managedLoggingInstallTaskSteps()
	for i := range steps {
		steps[i].Name = strings.ReplaceAll(steps[i].Name, "应用", "回滚")
	}
	return steps
}

func managedLoggingExpectedHashes(req managedLoggingInstallRequest, clusterID uint) map[string]string {
	manifest := buildManagedLoggingManifest(req, clusterID)
	return map[string]string{
		managedLoggingDriftKey("ConfigMap", req.Namespace, "loki-config"):            hashString(manifest.LokiConfigMap.Data["config.yaml"]),
		managedLoggingDriftKey("ConfigMap", req.Namespace, "alloy-config"):           hashString(manifest.AlloyConfigMap.Data["config.alloy"]),
		managedLoggingDriftKey("StatefulSet", req.Namespace, managedLoggingLokiName): hashString(req.LokiImage + "|" + manifest.LokiStatefulSet.Spec.Template.Annotations["opshub.io/config-hash"]),
		managedLoggingDriftKey("DaemonSet", req.Namespace, managedLoggingAlloyName):  hashString(req.AlloyImage + "|" + manifest.AlloyDaemonSet.Spec.Template.Annotations["opshub.io/config-hash"]),
	}
}

func actualManagedLoggingResourceHash(ctx context.Context, clientset *kubernetes.Clientset, resource managedLoggingLifecycleResource) string {
	switch resource.Kind {
	case "ConfigMap":
		cm, err := clientset.CoreV1().ConfigMaps(resource.Namespace).Get(ctx, resource.Name, metav1.GetOptions{})
		if err != nil {
			return ""
		}
		if resource.Name == "loki-config" {
			return hashString(cm.Data["config.yaml"])
		}
		return hashString(cm.Data["config.alloy"])
	case "StatefulSet":
		ss, err := clientset.AppsV1().StatefulSets(resource.Namespace).Get(ctx, resource.Name, metav1.GetOptions{})
		if err != nil || len(ss.Spec.Template.Spec.Containers) == 0 {
			return ""
		}
		configHash := ss.Spec.Template.Annotations["opshub.io/config-hash"]
		return hashString(ss.Spec.Template.Spec.Containers[0].Image + "|" + configHash)
	case "DaemonSet":
		ds, err := clientset.AppsV1().DaemonSets(resource.Namespace).Get(ctx, resource.Name, metav1.GetOptions{})
		if err != nil || len(ds.Spec.Template.Spec.Containers) == 0 {
			return ""
		}
		configHash := ds.Spec.Template.Annotations["opshub.io/config-hash"]
		return hashString(ds.Spec.Template.Spec.Containers[0].Image + "|" + configHash)
	default:
		return ""
	}
}

func managedLoggingDriftKey(kind string, namespace string, name string) string {
	return kind + "/" + namespace + "/" + name
}

func hashString(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}
