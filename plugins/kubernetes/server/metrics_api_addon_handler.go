package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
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
	apiregv1 "k8s.io/kube-aggregator/pkg/apis/apiregistration/v1"
	kubeaggregator "k8s.io/kube-aggregator/pkg/client/clientset_generated/clientset"
	metricsv "k8s.io/metrics/pkg/client/clientset/versioned"
	"sigs.k8s.io/yaml"

	k8smodel "github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	k8sservice "github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

const (
	metricsAPIServiceName        = "v1beta1.metrics.k8s.io"
	metricsServerNamespace       = "kube-system"
	metricsServerName            = "metrics-server"
	metricsServerVersionDefault  = "v0.8.0"
	metricsServerOfficialImage   = "registry.k8s.io/metrics-server/metrics-server:v0.8.0"
	metricsServerChinaImage      = "registry.cn-guangzhou.aliyuncs.com/xingcangku/metrics-server:v0.8.0"
	metricsServerFieldManager    = "opshub-addon-controller"
	metricsServerManifestVersion = "metrics-server-v0.8.0-opshub-p1.1"

	errorCodeExternalAddonNotManaged = "EXTERNAL_ADDON_NOT_MANAGED"
)

var errMetricsAPIConflictTaken = errors.New("metrics api takeover is not confirmed")

type metricsAPIAddonStatusData struct {
	Status            string                      `json:"status"`
	Available         bool                        `json:"available"`
	ManagedByOpsHub   bool                        `json:"managedByOpsHub"`
	Provider          metricsAPIProvider          `json:"provider"`
	APIService        metricsAPIAPIServiceStatus  `json:"apiService"`
	Service           metricsAPIServiceStatus     `json:"service"`
	Deployment        metricsAPIDeploymentStatus  `json:"deployment"`
	Pods              []metricsAPIPodStatus       `json:"pods"`
	MetricsQuery      metricsAPIQueryStatus       `json:"metricsQuery"`
	Conflict          metricsAPIConflictStatus    `json:"conflict"`
	Actions           metricsAPIActions           `json:"actions"`
	Capabilities      addonCapabilities           `json:"capabilities"`
	RecommendedAction string                      `json:"recommendedAction"`
	RecommendedImage  string                      `json:"recommendedImage"`
	ImageSources      []metricsServerImageSource  `json:"imageSources"`
	FeatureFlags      addonFeatureFlags           `json:"featureFlags"`
	LastDetectedAt    string                      `json:"lastDetectedAt"`
	Diagnostics       []metricsAPIDiagnosticCheck `json:"diagnostics"`
}

type metricsAPIProvider struct {
	Namespace string `json:"namespace,omitempty"`
	Service   string `json:"service,omitempty"`
	Port      int32  `json:"port,omitempty"`
	Logical   string `json:"logical,omitempty"`
}

type metricsAPIAPIServiceStatus struct {
	Exists    bool   `json:"exists"`
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
	Message   string `json:"message,omitempty"`
	CreatedAt string `json:"createdAt,omitempty"`
}

type metricsAPIServiceStatus struct {
	Exists        bool   `json:"exists"`
	EndpointCount int    `json:"endpointCount"`
	Reason        string `json:"reason,omitempty"`
}

type metricsAPIDeploymentStatus struct {
	Exists            bool   `json:"exists"`
	ReadyReplicas     int32  `json:"readyReplicas"`
	AvailableReplicas int32  `json:"availableReplicas"`
	Replicas          int32  `json:"replicas"`
	Image             string `json:"image,omitempty"`
}

type metricsAPIPodStatus struct {
	Name      string `json:"name"`
	Phase     string `json:"phase"`
	Ready     bool   `json:"ready"`
	NodeName  string `json:"nodeName,omitempty"`
	CreatedAt string `json:"createdAt,omitempty"`
}

type metricsAPIQueryStatus struct {
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
	Message   string `json:"message,omitempty"`
}

type metricsAPIConflictStatus struct {
	Exists           bool   `json:"exists"`
	RequiresTakeover bool   `json:"requiresTakeover"`
	Message          string `json:"message,omitempty"`
}

type metricsAPIActions struct {
	Install   bool `json:"install"`
	Repair    bool `json:"repair"`
	Adopt     bool `json:"adopt"`
	Uninstall bool `json:"uninstall"`
}

type metricsAPIDiagnosticCheck struct {
	Key     string `json:"key"`
	Name    string `json:"name"`
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
}

type metricsServerImageSource struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Image       string `json:"image"`
	Recommended bool   `json:"recommended,omitempty"`
}

type metricsServerInstallRequest struct {
	ImageSource                string `json:"imageSource"`
	Image                      string `json:"image"`
	Version                    string `json:"version"`
	Namespace                  string `json:"namespace"`
	KubeletInsecureTLS         *bool  `json:"kubeletInsecureTls"`
	MetricResolution           string `json:"metricResolution"`
	KubeletPreferredAddress    string `json:"kubeletPreferredAddressTypes"`
	TakeoverExistingAPIService bool   `json:"takeoverExistingApiService"`
	TakeoverConfirmed          bool   `json:"takeoverConfirmed"`
	IdempotencyKey             string `json:"idempotencyKey"`
}

type metricsServerUninstallRequest struct {
	ConfirmText    string `json:"confirmText"`
	IdempotencyKey string `json:"idempotencyKey"`
}

type metricsServerAdoptRequest struct {
	ConfirmText    string `json:"confirmText"`
	IdempotencyKey string `json:"idempotencyKey"`
}

type metricsServerManifest struct {
	ServiceAccount       *corev1.ServiceAccount
	AggregatedReaderRole *rbacv1.ClusterRole
	MetricsServerRole    *rbacv1.ClusterRole
	AuthReaderBinding    *rbacv1.RoleBinding
	AuthDelegatorBinding *rbacv1.ClusterRoleBinding
	MetricsServerBinding *rbacv1.ClusterRoleBinding
	Service              *corev1.Service
	Deployment           *appsv1.Deployment
	APIService           *apiregv1.APIService
}

type metricsServerPreviewResponse struct {
	Image       string                      `json:"image"`
	ImageSource string                      `json:"imageSource"`
	Version     string                      `json:"version"`
	Namespace   string                      `json:"namespace"`
	YAML        string                      `json:"yaml"`
	Resources   []metricsServerResourcePlan `json:"resources"`
	Warnings    []string                    `json:"warnings"`
	Status      metricsAPIAddonStatusData   `json:"status"`
	GeneratedAt string                      `json:"generatedAt"`
}

type metricsServerResourcePlan struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name"`
	Action    string `json:"action"`
}

type addonTaskStep struct {
	Key        string `json:"key"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Message    string `json:"message,omitempty"`
	StartedAt  string `json:"startedAt,omitempty"`
	FinishedAt string `json:"finishedAt,omitempty"`
}

type addonTaskResponse struct {
	TaskID       string          `json:"taskId"`
	ClusterID    uint64          `json:"clusterId"`
	AddonKey     string          `json:"addonKey"`
	Action       string          `json:"action"`
	Status       string          `json:"status"`
	Percent      int             `json:"percent"`
	CurrentStep  string          `json:"currentStep,omitempty"`
	Steps        []addonTaskStep `json:"steps"`
	Logs         []string        `json:"logs"`
	ErrorMessage string          `json:"errorMessage,omitempty"`
	StartedAt    string          `json:"startedAt,omitempty"`
	FinishedAt   string          `json:"finishedAt,omitempty"`
	CreatedAt    string          `json:"createdAt"`
	UpdatedAt    string          `json:"updatedAt"`
}

type metricsServerAddonConfig struct {
	ImageSource        string                    `json:"imageSource"`
	Image              string                    `json:"image"`
	Version            string                    `json:"version"`
	Namespace          string                    `json:"namespace"`
	Imported           bool                      `json:"imported,omitempty"`
	AdoptedBy          uint                      `json:"adoptedBy,omitempty"`
	AdoptedAt          string                    `json:"adoptedAt,omitempty"`
	PreviousAPIService *previousAPIServiceConfig `json:"previousApiService,omitempty"`
}

type previousAPIServiceConfig struct {
	Exists      bool                    `json:"exists"`
	Labels      map[string]string       `json:"labels,omitempty"`
	Annotations map[string]string       `json:"annotations,omitempty"`
	Spec        apiregv1.APIServiceSpec `json:"spec"`
}

// GetMetricsAPIAddonStatus returns installation diagnostics for the Metrics API suite.
func (h *AddonHandler) GetMetricsAPIAddonStatus(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	status, err := h.collectMetricsAPIAddonStatus(c.Request.Context(), clusterID, userID)
	if err != nil {
		if (&ResourceHandler{clusterService: h.clusterService}).handleGetClientsetError(c, err) {
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取 Metrics API 状态失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": status})
}

// PreviewMetricsAPIInstall generates the metrics-server manifest without modifying the cluster.
func (h *AddonHandler) PreviewMetricsAPIInstall(c *gin.Context) {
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
	req, ok := h.bindMetricsServerInstallRequest(c)
	if !ok {
		return
	}

	status, err := h.collectMetricsAPIAddonStatus(c.Request.Context(), clusterID, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取 Metrics API 状态失败: " + err.Error()})
		return
	}
	manifest := buildMetricsServerManifest(req)
	manifestYAML, err := metricsServerManifestYAML(manifest)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "生成 YAML 失败: " + err.Error()})
		return
	}

	resp := metricsServerPreviewResponse{
		Image:       req.Image,
		ImageSource: req.ImageSource,
		Version:     req.Version,
		Namespace:   req.Namespace,
		YAML:        manifestYAML,
		Resources:   metricsServerResourcePlans(status),
		Warnings:    metricsServerPreviewWarnings(req, status),
		Status:      status,
		GeneratedAt: time.Now().Format(time.RFC3339),
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": resp})
}

// InstallMetricsAPI creates or updates metrics-server resources and APIService.
func (h *AddonHandler) InstallMetricsAPI(c *gin.Context) {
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
	req, ok := h.bindMetricsServerInstallRequest(c)
	if !ok {
		return
	}

	status, err := h.collectMetricsAPIAddonStatus(c.Request.Context(), clusterID, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取 Metrics API 状态失败: " + err.Error()})
		return
	}
	if err := validateMetricsAPIInstallStatus(status, req); err != nil {
		statusCode := http.StatusConflict
		if errors.Is(err, errMetricsAPIConflictTaken) {
			statusCode = http.StatusBadRequest
		}
		c.JSON(statusCode, gin.H{
			"code":      statusCode,
			"errorCode": "METRICS_API_CONFLICT",
			"message":   err.Error(),
			"data":      status,
		})
		return
	}

	clientset, aggregatorClient, metricsClient, err := h.metricsAPIClients(c.Request.Context(), clusterID, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取集群连接失败: " + err.Error()})
		return
	}
	task, reused, err := h.createAddonTask(c.Request.Context(), clusterID, userID, addonKeyMetricsAPI, "install", req.IdempotencyKey, installTaskSteps())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "创建任务失败: " + err.Error()})
		return
	}
	if !reused && task.Status == "Pending" {
		go h.runMetricsAPIInstallTask(uint(clusterID), userID, task.ID, req, status, clientset, aggregatorClient, metricsClient)
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": h.addonTaskResponse(task)})
}

// AdoptMetricsAPI marks an existing kube-system/metrics-server as OpsHub-managed without recreating it.
func (h *AddonHandler) AdoptMetricsAPI(c *gin.Context) {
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
	var req metricsServerAdoptRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "请求参数错误: " + err.Error()})
		return
	}
	if strings.TrimSpace(req.ConfirmText) != metricsServerName {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "errorCode": "CONFIRM_TEXT_REQUIRED", "message": "请输入 metrics-server 确认接管"})
		return
	}

	status, err := h.collectMetricsAPIAddonStatus(c.Request.Context(), clusterID, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取 Metrics API 状态失败: " + err.Error()})
		return
	}
	if !isKubeSystemMetricsServerProvider(status) {
		c.JSON(http.StatusConflict, gin.H{
			"code":      http.StatusConflict,
			"errorCode": "METRICS_API_ADOPT_UNSUPPORTED",
			"message":   "只支持接管 provider 为 kube-system/metrics-server 的 Metrics API",
			"data":      status,
		})
		return
	}
	if status.ManagedByOpsHub {
		c.JSON(http.StatusConflict, gin.H{
			"code":      http.StatusConflict,
			"errorCode": "METRICS_API_ALREADY_MANAGED",
			"message":   "当前 Metrics API 已由 OpsHub 管理",
			"data":      status,
		})
		return
	}

	clientset, aggregatorClient, _, err := h.metricsAPIClients(c.Request.Context(), clusterID, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取集群连接失败: " + err.Error()})
		return
	}
	task, reused, err := h.createAddonTask(c.Request.Context(), clusterID, userID, addonKeyMetricsAPI, "adopt", req.IdempotencyKey, adoptTaskSteps())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "创建任务失败: " + err.Error()})
		return
	}
	if !reused && task.Status == "Pending" {
		go h.runMetricsAPIAdoptTask(uint(clusterID), userID, task.ID, status, clientset, aggregatorClient)
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": h.addonTaskResponse(task)})
}

// UninstallMetricsAPI removes OpsHub-managed metrics-server resources and restores a previous APIService when available.
func (h *AddonHandler) UninstallMetricsAPI(c *gin.Context) {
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
	var req metricsServerUninstallRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "请求参数错误: " + err.Error()})
		return
	}
	if strings.TrimSpace(req.ConfirmText) != metricsServerName {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "errorCode": "CONFIRM_TEXT_REQUIRED", "message": "请输入 metrics-server 确认卸载"})
		return
	}

	status, err := h.collectMetricsAPIAddonStatus(c.Request.Context(), clusterID, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取 Metrics API 状态失败: " + err.Error()})
		return
	}
	if !status.ManagedByOpsHub {
		c.JSON(http.StatusConflict, gin.H{
			"code":      http.StatusConflict,
			"errorCode": errorCodeExternalAddonNotManaged,
			"message":   "当前 Metrics API 由外部资源提供，OpsHub 不会直接删除。请先接管现有 metrics-server，或只查看该资源。",
			"data":      status,
		})
		return
	}

	clientset, aggregatorClient, _, err := h.metricsAPIClients(c.Request.Context(), clusterID, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取集群连接失败: " + err.Error()})
		return
	}
	task, reused, err := h.createAddonTask(c.Request.Context(), clusterID, userID, addonKeyMetricsAPI, "uninstall", req.IdempotencyKey, uninstallTaskSteps())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "创建任务失败: " + err.Error()})
		return
	}
	if !reused && task.Status == "Pending" {
		go h.runMetricsAPIUninstallTask(uint(clusterID), userID, task.ID, clientset, aggregatorClient)
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": h.addonTaskResponse(task)})
}

// GetAddonTask returns add-on task progress.
func (h *AddonHandler) GetAddonTask(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	taskID := c.Param("taskId")
	if taskID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "任务ID不能为空"})
		return
	}
	var task k8smodel.ClusterAddonTask
	err := h.db.WithContext(c.Request.Context()).
		Where("cluster_id = ? AND task_id = ?", clusterID, taskID).
		First(&task).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"code": 404, "message": "任务不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "查询任务失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": h.addonTaskResponse(&task)})
}

func (h *AddonHandler) bindMetricsServerInstallRequest(c *gin.Context) (metricsServerInstallRequest, bool) {
	var req metricsServerInstallRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "请求参数错误: " + err.Error()})
		return req, false
	}
	req = normalizeMetricsServerInstallRequest(req)
	if req.Image == "" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "errorCode": "IMAGE_REQUIRED", "message": "请选择镜像源或填写自定义镜像"})
		return req, false
	}
	if req.Namespace != metricsServerNamespace {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "errorCode": "UNSUPPORTED_NAMESPACE", "message": "P1.1 仅支持安装到 kube-system 命名空间"})
		return req, false
	}
	return req, true
}

func normalizeMetricsServerInstallRequest(req metricsServerInstallRequest) metricsServerInstallRequest {
	req.ImageSource = strings.TrimSpace(req.ImageSource)
	if req.ImageSource == "" {
		req.ImageSource = "official"
	}
	req.Version = strings.TrimSpace(req.Version)
	if req.Version == "" {
		req.Version = metricsServerVersionDefault
	}
	req.Namespace = strings.TrimSpace(req.Namespace)
	if req.Namespace == "" {
		req.Namespace = metricsServerNamespace
	}
	req.MetricResolution = strings.TrimSpace(req.MetricResolution)
	if req.MetricResolution == "" {
		req.MetricResolution = "15s"
	}
	req.KubeletPreferredAddress = strings.TrimSpace(req.KubeletPreferredAddress)
	if req.KubeletPreferredAddress == "" {
		req.KubeletPreferredAddress = "InternalIP,ExternalIP,Hostname"
	}
	if req.KubeletInsecureTLS == nil {
		req.KubeletInsecureTLS = boolPtr(true)
	}
	switch req.ImageSource {
	case "official":
		req.Image = metricsServerOfficialImage
	case "china":
		req.Image = metricsServerChinaImage
	case "custom":
		req.Image = strings.TrimSpace(req.Image)
	default:
		req.ImageSource = "official"
		req.Image = metricsServerOfficialImage
	}
	return req
}

func (h *AddonHandler) metricsAPIClients(ctx context.Context, clusterID uint, _ uint) (*kubernetes.Clientset, *kubeaggregator.Clientset, *metricsv.Clientset, error) {
	executor, err := h.resolveCapabilityReadOnlyExecutor(ctx, clusterID)
	if err != nil {
		return nil, nil, nil, err
	}
	if executor.Kubernetes == nil || executor.APIRegistration == nil || executor.Metrics == nil {
		return nil, nil, nil, errors.New("metrics API read-only executor clients are unavailable")
	}
	return executor.Kubernetes, executor.APIRegistration, executor.Metrics, nil
}

func (h *AddonHandler) collectMetricsAPIAddonStatus(ctx context.Context, clusterID uint, userID uint) (metricsAPIAddonStatusData, error) {
	clientset, aggregatorClient, metricsClient, err := h.metricsAPIClients(ctx, clusterID, userID)
	if err != nil {
		return metricsAPIAddonStatusData{}, err
	}
	return h.collectMetricsAPIAddonStatusWithClients(ctx, clientset, aggregatorClient, metricsClient)
}

// collectMetricsAPIAddonStatusWithClients performs only Kubernetes GET/LIST
// calls. Both capability-v2 and deprecated add-on adapters pass clients from
// the immutable read-only executor; actor credentials are never resolved here.
func (h *AddonHandler) collectMetricsAPIAddonStatusWithClients(
	ctx context.Context,
	clientset *kubernetes.Clientset,
	aggregatorClient *kubeaggregator.Clientset,
	metricsClient *metricsv.Clientset,
) (metricsAPIAddonStatusData, error) {
	if clientset == nil || aggregatorClient == nil || metricsClient == nil {
		return metricsAPIAddonStatusData{}, k8sservice.ErrCapabilityReadOnlyExecutorUnavailable
	}
	now := time.Now()
	data := metricsAPIAddonStatusData{
		Status:           "Missing",
		RecommendedImage: metricsServerOfficialImage,
		ImageSources:     metricsServerImageSources(),
		FeatureFlags:     phaseOneFeatureFlags(),
		LastDetectedAt:   now.Format(time.RFC3339),
		Capabilities: addonCapabilities{
			Realtime: false,
			History:  false,
			Targets:  false,
			Grafana:  false,
		},
	}

	apiSvc, err := aggregatorClient.ApiregistrationV1().APIServices().Get(ctx, metricsAPIServiceName, metav1.GetOptions{})
	if err != nil {
		if !k8serrors.IsNotFound(err) {
			return data, err
		}
		data.APIService = metricsAPIAPIServiceStatus{Exists: false, Reason: "NotFound", Message: "未注册 metrics.k8s.io APIService"}
		data.RecommendedAction = "install"
		data.Actions.Install = true
		data.Diagnostics = append(data.Diagnostics, metricsAPIDiagnosticCheck{Key: "apiservice", Name: "APIService", Status: "warning", Message: data.APIService.Message})
		return data, nil
	}

	data.APIService.Exists = true
	data.APIService.CreatedAt = apiSvc.CreationTimestamp.Format(time.RFC3339)
	data.ManagedByOpsHub = isOpsHubManaged(apiSvc.Labels, apiSvc.Annotations)
	if apiSvc.Spec.Service != nil {
		data.Provider.Namespace = apiSvc.Spec.Service.Namespace
		data.Provider.Service = apiSvc.Spec.Service.Name
		if apiSvc.Spec.Service.Port != nil {
			data.Provider.Port = *apiSvc.Spec.Service.Port
		} else {
			data.Provider.Port = 443
		}
		data.Provider.Logical = fmt.Sprintf("%s/%s:%d", data.Provider.Namespace, data.Provider.Service, data.Provider.Port)
	}
	for _, cond := range apiSvc.Status.Conditions {
		if cond.Type == apiregv1.Available {
			data.APIService.Available = cond.Status == apiregv1.ConditionTrue
			data.APIService.Reason = cond.Reason
			data.APIService.Message = cond.Message
			break
		}
	}
	if data.APIService.Message == "" && data.APIService.Available {
		data.APIService.Message = "metrics.k8s.io APIService 已就绪"
	}
	data.Diagnostics = append(data.Diagnostics, metricsAPIDiagnosticCheck{
		Key:     "apiservice",
		Name:    "APIService",
		Status:  checkStatus(data.APIService.Available),
		Message: firstNonEmpty(data.APIService.Message, data.APIService.Reason),
	})

	if data.Provider.Namespace != "" && data.Provider.Service != "" {
		serviceInfo, endpointCount := h.collectMetricsProviderService(ctx, clientset, data.Provider.Namespace, data.Provider.Service)
		data.Service = serviceInfo
		data.Service.EndpointCount = endpointCount
		data.Diagnostics = append(data.Diagnostics, metricsAPIDiagnosticCheck{
			Key:     "service",
			Name:    "Service / Endpoints",
			Status:  checkStatus(data.Service.Exists && endpointCount > 0),
			Message: serviceInfoMessage(data.Service),
		})
	}

	deploy, pods := h.collectMetricsServerWorkload(ctx, clientset, data.Provider.Namespace, data.Provider.Service)
	data.Deployment = deploy
	data.Pods = pods
	data.Diagnostics = append(data.Diagnostics, metricsAPIDiagnosticCheck{
		Key:     "deployment",
		Name:    "metrics-server Deployment",
		Status:  checkStatus(deploy.Exists && deploy.AvailableReplicas > 0),
		Message: deploymentInfoMessage(deploy),
	})

	data.MetricsQuery = queryMetricsAPI(ctx, metricsClient)
	data.Diagnostics = append(data.Diagnostics, metricsAPIDiagnosticCheck{
		Key:     "metrics_query",
		Name:    "Metrics API 查询",
		Status:  checkStatus(data.MetricsQuery.Available),
		Message: firstNonEmpty(data.MetricsQuery.Message, data.MetricsQuery.Reason),
	})

	data.Available = data.APIService.Available && data.MetricsQuery.Available
	data.Capabilities.Realtime = data.Available

	providerIsMetricsServer := data.Provider.Namespace == metricsServerNamespace && data.Provider.Service == metricsServerName
	switch {
	case data.Available && data.ManagedByOpsHub:
		data.Status = "OpsHubManagedReady"
		data.RecommendedAction = "none"
		data.Actions.Uninstall = true
	case data.Available:
		data.Status = "ExternalHealthy"
		data.RecommendedAction = "none"
		data.Actions.Adopt = providerIsMetricsServer
		data.Conflict = metricsAPIConflictStatus{
			Exists:           true,
			RequiresTakeover: true,
			Message:          fmt.Sprintf("当前 metrics.k8s.io 已由 %s 正常提供；默认不覆盖。若需要由 OpsHub 卸载，请先接管现有 metrics-server。", data.Provider.Logical),
		}
	case providerIsMetricsServer && data.ManagedByOpsHub:
		data.Status = "OpsHubManagedDegraded"
		data.RecommendedAction = "repair"
		data.Actions.Repair = true
		data.Actions.Uninstall = true
	case apiSvc.Spec.Service != nil && !providerIsMetricsServer:
		data.Status = "ExternalBroken"
		data.RecommendedAction = "takeover_install"
		data.Actions.Install = true
		data.Conflict = metricsAPIConflictStatus{
			Exists:           true,
			RequiresTakeover: true,
			Message:          fmt.Sprintf("当前 APIService 指向 %s；如需安装 metrics-server，需要确认由 OpsHub 接管 metrics.k8s.io", data.Provider.Logical),
		}
	default:
		data.Status = "Degraded"
		data.RecommendedAction = "repair"
		data.Actions.Repair = true
	}
	if !data.Service.Exists && strings.EqualFold(data.APIService.Reason, "MissingEndpoints") {
		data.Conflict.Message = "APIService 已注册但后端 Service 或 Endpoints 不可用"
	}
	return data, nil
}

func isKubeSystemMetricsServerProvider(status metricsAPIAddonStatusData) bool {
	return status.Provider.Namespace == metricsServerNamespace && status.Provider.Service == metricsServerName
}

func (h *AddonHandler) collectMetricsProviderService(ctx context.Context, clientset *kubernetes.Clientset, namespace, serviceName string) (metricsAPIServiceStatus, int) {
	status := metricsAPIServiceStatus{}
	if _, err := clientset.CoreV1().Services(namespace).Get(ctx, serviceName, metav1.GetOptions{}); err != nil {
		if k8serrors.IsNotFound(err) {
			status.Reason = "ServiceNotFound"
			return status, 0
		}
		status.Reason = err.Error()
		return status, 0
	}
	status.Exists = true
	endpoints, err := clientset.CoreV1().Endpoints(namespace).Get(ctx, serviceName, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			status.Reason = "EndpointsNotFound"
			return status, 0
		}
		status.Reason = err.Error()
		return status, 0
	}
	count := 0
	for _, subset := range endpoints.Subsets {
		count += len(subset.Addresses)
	}
	if count == 0 {
		status.Reason = "MissingEndpoints"
	}
	return status, count
}

func (h *AddonHandler) collectMetricsServerWorkload(ctx context.Context, clientset *kubernetes.Clientset, providerNamespace, providerService string) (metricsAPIDeploymentStatus, []metricsAPIPodStatus) {
	namespace := metricsServerNamespace
	if providerNamespace != "" && providerService == metricsServerName {
		namespace = providerNamespace
	}
	deployStatus := metricsAPIDeploymentStatus{}
	deploy, err := clientset.AppsV1().Deployments(namespace).Get(ctx, metricsServerName, metav1.GetOptions{})
	if err == nil {
		deployStatus.Exists = true
		deployStatus.ReadyReplicas = deploy.Status.ReadyReplicas
		deployStatus.AvailableReplicas = deploy.Status.AvailableReplicas
		deployStatus.Replicas = deploy.Status.Replicas
		if len(deploy.Spec.Template.Spec.Containers) > 0 {
			deployStatus.Image = deploy.Spec.Template.Spec.Containers[0].Image
		}
	}

	podList, err := clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: "k8s-app=metrics-server"})
	if err != nil {
		return deployStatus, []metricsAPIPodStatus{}
	}
	pods := make([]metricsAPIPodStatus, 0, len(podList.Items))
	for _, pod := range podList.Items {
		item := metricsAPIPodStatus{
			Name:      pod.Name,
			Phase:     string(pod.Status.Phase),
			Ready:     podReady(pod),
			NodeName:  pod.Spec.NodeName,
			CreatedAt: pod.CreationTimestamp.Format(time.RFC3339),
		}
		pods = append(pods, item)
	}
	sort.Slice(pods, func(i, j int) bool {
		return pods[i].Name < pods[j].Name
	})
	return deployStatus, pods
}

func queryMetricsAPI(ctx context.Context, metricsClient *metricsv.Clientset) metricsAPIQueryStatus {
	if metricsClient == nil {
		return metricsAPIQueryStatus{Available: false, Reason: "ClientUnavailable", Message: "Metrics API 客户端不可用"}
	}
	if _, err := metricsClient.MetricsV1beta1().NodeMetricses().List(ctx, metav1.ListOptions{Limit: 1}); err != nil {
		return metricsAPIQueryStatus{Available: false, Reason: "QueryFailed", Message: err.Error()}
	}
	return metricsAPIQueryStatus{Available: true, Message: "metrics.k8s.io 可查询"}
}

func validateMetricsAPIInstallStatus(status metricsAPIAddonStatusData, req metricsServerInstallRequest) error {
	if !status.Conflict.RequiresTakeover {
		return nil
	}
	if !req.TakeoverExistingAPIService || !req.TakeoverConfirmed {
		return fmt.Errorf("%w: %s", errMetricsAPIConflictTaken, status.Conflict.Message)
	}
	return nil
}

func buildMetricsServerManifest(req metricsServerInstallRequest) metricsServerManifest {
	labels := managedMetricsServerLabels()
	replicas := int32(1)
	zeroUnavailable := intstr.FromInt32(0)
	containerPort := int32(10250)
	servicePort := int32(443)
	runAsUser := int64(1000)
	args := []string{
		"--cert-dir=/tmp",
		"--secure-port=10250",
		"--kubelet-preferred-address-types=" + req.KubeletPreferredAddress,
		"--kubelet-use-node-status-port",
		"--metric-resolution=" + req.MetricResolution,
	}
	if req.KubeletInsecureTLS != nil && *req.KubeletInsecureTLS {
		args = append(args, "--kubelet-insecure-tls")
	}

	return metricsServerManifest{
		ServiceAccount: &corev1.ServiceAccount{
			TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "ServiceAccount"},
			ObjectMeta: metav1.ObjectMeta{Name: metricsServerName, Namespace: req.Namespace, Labels: labels, Annotations: managedMetricsServerAnnotations()},
		},
		AggregatedReaderRole: &rbacv1.ClusterRole{
			TypeMeta: metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "ClusterRole"},
			ObjectMeta: metav1.ObjectMeta{
				Name:        "system:aggregated-metrics-reader",
				Labels:      mergeStringMap(labels, map[string]string{"rbac.authorization.k8s.io/aggregate-to-admin": "true", "rbac.authorization.k8s.io/aggregate-to-edit": "true", "rbac.authorization.k8s.io/aggregate-to-view": "true"}),
				Annotations: managedMetricsServerAnnotations(),
			},
			Rules: []rbacv1.PolicyRule{{APIGroups: []string{"metrics.k8s.io"}, Resources: []string{"pods", "nodes"}, Verbs: []string{"get", "list", "watch"}}},
		},
		MetricsServerRole: &rbacv1.ClusterRole{
			TypeMeta:   metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "ClusterRole"},
			ObjectMeta: metav1.ObjectMeta{Name: "system:metrics-server", Labels: labels, Annotations: managedMetricsServerAnnotations()},
			Rules: []rbacv1.PolicyRule{
				{APIGroups: []string{""}, Resources: []string{"nodes/metrics"}, Verbs: []string{"get"}},
				{APIGroups: []string{""}, Resources: []string{"pods", "nodes"}, Verbs: []string{"get", "list", "watch"}},
			},
		},
		AuthReaderBinding: &rbacv1.RoleBinding{
			TypeMeta:   metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "RoleBinding"},
			ObjectMeta: metav1.ObjectMeta{Name: "metrics-server-auth-reader", Namespace: req.Namespace, Labels: labels, Annotations: managedMetricsServerAnnotations()},
			RoleRef:    rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "Role", Name: "extension-apiserver-authentication-reader"},
			Subjects:   []rbacv1.Subject{{Kind: "ServiceAccount", Name: metricsServerName, Namespace: req.Namespace}},
		},
		AuthDelegatorBinding: &rbacv1.ClusterRoleBinding{
			TypeMeta:   metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "ClusterRoleBinding"},
			ObjectMeta: metav1.ObjectMeta{Name: "metrics-server:system:auth-delegator", Labels: labels, Annotations: managedMetricsServerAnnotations()},
			RoleRef:    rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "ClusterRole", Name: "system:auth-delegator"},
			Subjects:   []rbacv1.Subject{{Kind: "ServiceAccount", Name: metricsServerName, Namespace: req.Namespace}},
		},
		MetricsServerBinding: &rbacv1.ClusterRoleBinding{
			TypeMeta:   metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "ClusterRoleBinding"},
			ObjectMeta: metav1.ObjectMeta{Name: "system:metrics-server", Labels: labels, Annotations: managedMetricsServerAnnotations()},
			RoleRef:    rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "ClusterRole", Name: "system:metrics-server"},
			Subjects:   []rbacv1.Subject{{Kind: "ServiceAccount", Name: metricsServerName, Namespace: req.Namespace}},
		},
		Service: &corev1.Service{
			TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "Service"},
			ObjectMeta: metav1.ObjectMeta{Name: metricsServerName, Namespace: req.Namespace, Labels: labels, Annotations: managedMetricsServerAnnotations()},
			Spec: corev1.ServiceSpec{
				Ports:    []corev1.ServicePort{{Name: "https", Protocol: corev1.ProtocolTCP, AppProtocol: stringPtr("https"), Port: 443, TargetPort: intstr.FromString("https")}},
				Selector: map[string]string{"k8s-app": metricsServerName},
			},
		},
		Deployment: &appsv1.Deployment{
			TypeMeta:   metav1.TypeMeta{APIVersion: "apps/v1", Kind: "Deployment"},
			ObjectMeta: metav1.ObjectMeta{Name: metricsServerName, Namespace: req.Namespace, Labels: labels, Annotations: managedMetricsServerAnnotations()},
			Spec: appsv1.DeploymentSpec{
				Replicas: &replicas,
				Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"k8s-app": metricsServerName}},
				Strategy: appsv1.DeploymentStrategy{Type: appsv1.RollingUpdateDeploymentStrategyType, RollingUpdate: &appsv1.RollingUpdateDeployment{MaxUnavailable: &zeroUnavailable}},
				Template: corev1.PodTemplateSpec{
					ObjectMeta: metav1.ObjectMeta{Labels: labels, Annotations: managedMetricsServerAnnotations()},
					Spec: corev1.PodSpec{
						ServiceAccountName: metricsServerName,
						NodeSelector:       map[string]string{"kubernetes.io/os": "linux"},
						PriorityClassName:  "system-cluster-critical",
						Containers: []corev1.Container{{
							Name:            metricsServerName,
							Image:           req.Image,
							ImagePullPolicy: corev1.PullIfNotPresent,
							Args:            args,
							Ports:           []corev1.ContainerPort{{Name: "https", ContainerPort: containerPort, Protocol: corev1.ProtocolTCP}},
							LivenessProbe:   probe("/livez"),
							ReadinessProbe:  readinessProbe("/readyz"),
							Resources: corev1.ResourceRequirements{Requests: corev1.ResourceList{
								corev1.ResourceCPU:    resource.MustParse("100m"),
								corev1.ResourceMemory: resource.MustParse("200Mi"),
							}},
							SecurityContext: &corev1.SecurityContext{
								AllowPrivilegeEscalation: boolPtr(false),
								Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
								ReadOnlyRootFilesystem:   boolPtr(true),
								RunAsNonRoot:             boolPtr(true),
								RunAsUser:                &runAsUser,
								SeccompProfile:           &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
							},
							VolumeMounts: []corev1.VolumeMount{{Name: "tmp-dir", MountPath: "/tmp"}},
						}},
						Volumes: []corev1.Volume{{Name: "tmp-dir", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}}},
					},
				},
			},
		},
		APIService: &apiregv1.APIService{
			TypeMeta:   metav1.TypeMeta{APIVersion: "apiregistration.k8s.io/v1", Kind: "APIService"},
			ObjectMeta: metav1.ObjectMeta{Name: metricsAPIServiceName, Labels: labels, Annotations: managedMetricsServerAnnotations()},
			Spec: apiregv1.APIServiceSpec{
				Group:                 "metrics.k8s.io",
				Version:               "v1beta1",
				GroupPriorityMinimum:  100,
				VersionPriority:       100,
				InsecureSkipTLSVerify: true,
				Service:               &apiregv1.ServiceReference{Namespace: req.Namespace, Name: metricsServerName, Port: &servicePort},
			},
		},
	}
}

func metricsServerManifestYAML(manifest metricsServerManifest) (string, error) {
	objects := []any{
		manifest.ServiceAccount,
		manifest.AggregatedReaderRole,
		manifest.MetricsServerRole,
		manifest.AuthReaderBinding,
		manifest.AuthDelegatorBinding,
		manifest.MetricsServerBinding,
		manifest.Service,
		manifest.Deployment,
		manifest.APIService,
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

func metricsServerResourcePlans(status metricsAPIAddonStatusData) []metricsServerResourcePlan {
	apiServiceAction := "apply"
	if status.Conflict.RequiresTakeover {
		apiServiceAction = "takeover"
	}
	return []metricsServerResourcePlan{
		{Kind: "ServiceAccount", Namespace: metricsServerNamespace, Name: metricsServerName, Action: "apply"},
		{Kind: "ClusterRole", Name: "system:aggregated-metrics-reader", Action: "apply"},
		{Kind: "ClusterRole", Name: "system:metrics-server", Action: "apply"},
		{Kind: "RoleBinding", Namespace: metricsServerNamespace, Name: "metrics-server-auth-reader", Action: "apply"},
		{Kind: "ClusterRoleBinding", Name: "metrics-server:system:auth-delegator", Action: "apply"},
		{Kind: "ClusterRoleBinding", Name: "system:metrics-server", Action: "apply"},
		{Kind: "Service", Namespace: metricsServerNamespace, Name: metricsServerName, Action: "apply"},
		{Kind: "Deployment", Namespace: metricsServerNamespace, Name: metricsServerName, Action: "apply"},
		{Kind: "APIService", Name: metricsAPIServiceName, Action: apiServiceAction},
	}
}

func metricsServerPreviewWarnings(req metricsServerInstallRequest, status metricsAPIAddonStatusData) []string {
	warnings := []string{}
	if req.KubeletInsecureTLS != nil && *req.KubeletInsecureTLS {
		warnings = append(warnings, "已启用 --kubelet-insecure-tls，适合 kubelet 证书未按节点地址签发的集群；生产环境建议修复 kubelet 证书后关闭。")
	}
	if req.ImageSource == "china" {
		warnings = append(warnings, "当前选择国内镜像源，请确认镜像同步可信并与官方版本一致。")
	}
	if status.Conflict.RequiresTakeover {
		warnings = append(warnings, status.Conflict.Message)
	}
	return warnings
}

func (h *AddonHandler) runMetricsAPIInstallTask(clusterID uint, userID uint, taskPK uint64, req metricsServerInstallRequest, status metricsAPIAddonStatusData, clientset *kubernetes.Clientset, aggregatorClient *kubeaggregator.Clientset, metricsClient *metricsv.Clientset) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	task := h.loadAddonTask(ctx, taskPK)
	if task == nil {
		return
	}
	h.markTaskRunning(ctx, task, "validate", 5, "校验安装参数")

	var previous *previousAPIServiceConfig
	if status.Conflict.RequiresTakeover && !isKubeSystemMetricsServerProvider(status) {
		apiSvc, err := aggregatorClient.ApiregistrationV1().APIServices().Get(ctx, metricsAPIServiceName, metav1.GetOptions{})
		if err == nil {
			previous = &previousAPIServiceConfig{Exists: true, Labels: apiSvc.Labels, Annotations: apiSvc.Annotations, Spec: apiSvc.Spec}
		} else if err != nil && !k8serrors.IsNotFound(err) {
			h.failAddonTask(ctx, task, "读取现有 APIService 失败: "+err.Error())
			return
		}
	}
	h.updateAddonTaskStep(ctx, task, "validate", "succeeded", "安装参数已校验", 10)

	manifest := buildMetricsServerManifest(req)
	if err := h.applyMetricsServerRBAC(ctx, clientset, manifest); err != nil {
		h.failAddonTask(ctx, task, "应用 RBAC 失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "apply_rbac", "succeeded", "RBAC 已应用", 30)

	if err := h.applyMetricsServerWorkload(ctx, clientset, manifest); err != nil {
		h.failAddonTask(ctx, task, "应用工作负载失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "apply_workload", "succeeded", "Service / Deployment 已应用", 55)

	if err := h.applyMetricsAPIService(ctx, aggregatorClient, manifest.APIService); err != nil {
		h.failAddonTask(ctx, task, "应用 APIService 失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "apply_apiservice", "succeeded", "APIService 已应用", 70)

	if err := h.waitMetricsServerReady(ctx, clientset, aggregatorClient, metricsClient); err != nil {
		h.updateAddonTaskStep(ctx, task, "wait_ready", "failed", err.Error(), 85)
		_ = h.persistMetricsAPIAddon(ctx, clusterID, userID, req, previous, "OpsHubManagedDegraded")
		h.failAddonTask(ctx, task, "等待 metrics-server 就绪超时: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "wait_ready", "succeeded", "Metrics API 已就绪", 90)

	if err := h.persistMetricsAPIAddon(ctx, clusterID, userID, req, previous, addonStatusRealtimeOnly); err != nil {
		h.failAddonTask(ctx, task, "保存套件状态失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "persist", "succeeded", "套件状态已保存", 100)
	h.finishAddonTask(ctx, task, "Succeeded", "")
}

func (h *AddonHandler) runMetricsAPIAdoptTask(clusterID uint, userID uint, taskPK uint64, status metricsAPIAddonStatusData, clientset *kubernetes.Clientset, aggregatorClient *kubeaggregator.Clientset) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	task := h.loadAddonTask(ctx, taskPK)
	if task == nil {
		return
	}
	h.markTaskRunning(ctx, task, "validate", 5, "校验接管范围")
	if !isKubeSystemMetricsServerProvider(status) {
		h.failAddonTask(ctx, task, "只支持接管 kube-system/metrics-server")
		return
	}
	h.updateAddonTaskStep(ctx, task, "validate", "succeeded", "接管范围已校验", 20)

	if err := h.labelMetricsServerWorkload(ctx, clientset); err != nil {
		h.failAddonTask(ctx, task, "标记工作负载失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "label_workload", "succeeded", "Deployment / Service / ServiceAccount 已标记为 OpsHub 管理", 45)

	if err := h.labelMetricsServerRBAC(ctx, clientset); err != nil {
		h.failAddonTask(ctx, task, "标记 RBAC 失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "label_rbac", "succeeded", "已存在的 RBAC 已标记为 OpsHub 管理", 65)

	if err := h.labelMetricsAPIService(ctx, aggregatorClient); err != nil {
		h.failAddonTask(ctx, task, "标记 APIService 失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "label_apiservice", "succeeded", "APIService 已标记为 OpsHub 管理", 80)

	if err := h.persistMetricsAPIAdoption(ctx, clusterID, userID, status); err != nil {
		h.failAddonTask(ctx, task, "保存接管状态失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "persist", "succeeded", "接管状态已保存", 100)
	h.finishAddonTask(ctx, task, "Succeeded", "")
}

func (h *AddonHandler) runMetricsAPIUninstallTask(clusterID uint, userID uint, taskPK uint64, clientset *kubernetes.Clientset, aggregatorClient *kubeaggregator.Clientset) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	task := h.loadAddonTask(ctx, taskPK)
	if task == nil {
		return
	}
	h.markTaskRunning(ctx, task, "validate", 5, "校验卸载范围")

	var addon k8smodel.ClusterAddon
	err := h.db.WithContext(ctx).Where("cluster_id = ? AND addon_key = ?", clusterID, addonKeyMetricsAPI).First(&addon).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		h.failAddonTask(ctx, task, "读取套件配置失败: "+err.Error())
		return
	}
	var cfg metricsServerAddonConfig
	if addon.ConfigJSON != "" {
		_ = json.Unmarshal([]byte(addon.ConfigJSON), &cfg)
	}
	h.updateAddonTaskStep(ctx, task, "validate", "succeeded", "卸载范围已校验，仅删除 OpsHub 管理资源", 20)

	if err := h.deleteMetricsServerWorkload(ctx, clientset); err != nil {
		h.failAddonTask(ctx, task, "删除工作负载失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "delete_workload", "succeeded", "Service / Deployment 已删除", 45)

	if err := h.restoreOrDeleteMetricsAPIService(ctx, aggregatorClient, cfg.PreviousAPIService); err != nil {
		h.failAddonTask(ctx, task, "恢复 APIService 失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "restore_apiservice", "succeeded", "APIService 已处理", 65)

	if err := h.deleteMetricsServerRBAC(ctx, clientset); err != nil {
		h.failAddonTask(ctx, task, "删除 RBAC 失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "delete_rbac", "succeeded", "RBAC 已删除", 85)

	if err := h.markMetricsAPIAddonUninstalled(ctx, clusterID, userID); err != nil {
		h.failAddonTask(ctx, task, "保存卸载状态失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "persist", "succeeded", "套件状态已保存", 100)
	h.finishAddonTask(ctx, task, "Succeeded", "")
}

func (h *AddonHandler) applyMetricsServerRBAC(ctx context.Context, clientset *kubernetes.Clientset, manifest metricsServerManifest) error {
	if err := upsertServiceAccount(ctx, clientset, manifest.ServiceAccount); err != nil {
		return err
	}
	if err := upsertClusterRole(ctx, clientset, manifest.AggregatedReaderRole); err != nil {
		return err
	}
	if err := upsertClusterRole(ctx, clientset, manifest.MetricsServerRole); err != nil {
		return err
	}
	if err := upsertRoleBinding(ctx, clientset, manifest.AuthReaderBinding); err != nil {
		return err
	}
	if err := upsertClusterRoleBinding(ctx, clientset, manifest.AuthDelegatorBinding); err != nil {
		return err
	}
	return upsertClusterRoleBinding(ctx, clientset, manifest.MetricsServerBinding)
}

func (h *AddonHandler) applyMetricsServerWorkload(ctx context.Context, clientset *kubernetes.Clientset, manifest metricsServerManifest) error {
	if err := upsertService(ctx, clientset, manifest.Service); err != nil {
		return err
	}
	return upsertDeployment(ctx, clientset, manifest.Deployment)
}

func (h *AddonHandler) applyMetricsAPIService(ctx context.Context, aggregatorClient *kubeaggregator.Clientset, desired *apiregv1.APIService) error {
	existing, err := aggregatorClient.ApiregistrationV1().APIServices().Get(ctx, desired.Name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			_, err = aggregatorClient.ApiregistrationV1().APIServices().Create(ctx, desired, metav1.CreateOptions{})
			return err
		}
		return err
	}
	existing.Labels = mergeStringMap(existing.Labels, desired.Labels)
	existing.Annotations = mergeStringMap(existing.Annotations, desired.Annotations)
	existing.Spec = desired.Spec
	_, err = aggregatorClient.ApiregistrationV1().APIServices().Update(ctx, existing, metav1.UpdateOptions{})
	return err
}

func (h *AddonHandler) labelMetricsServerWorkload(ctx context.Context, clientset *kubernetes.Clientset) error {
	if err := labelDeploymentIfExists(ctx, clientset, metricsServerNamespace, metricsServerName); err != nil {
		return err
	}
	if err := labelServiceIfExists(ctx, clientset, metricsServerNamespace, metricsServerName); err != nil {
		return err
	}
	return labelServiceAccountIfExists(ctx, clientset, metricsServerNamespace, metricsServerName)
}

func (h *AddonHandler) labelMetricsServerRBAC(ctx context.Context, clientset *kubernetes.Clientset) error {
	if err := labelRoleBindingIfExists(ctx, clientset, metricsServerNamespace, "metrics-server-auth-reader"); err != nil {
		return err
	}
	if err := labelClusterRoleBindingIfExists(ctx, clientset, "metrics-server:system:auth-delegator"); err != nil {
		return err
	}
	if err := labelClusterRoleBindingIfExists(ctx, clientset, "system:metrics-server"); err != nil {
		return err
	}
	if err := labelClusterRoleIfExists(ctx, clientset, "system:metrics-server"); err != nil {
		return err
	}
	return labelClusterRoleIfExists(ctx, clientset, "system:aggregated-metrics-reader")
}

func (h *AddonHandler) labelMetricsAPIService(ctx context.Context, aggregatorClient *kubeaggregator.Clientset) error {
	apiSvc, err := aggregatorClient.ApiregistrationV1().APIServices().Get(ctx, metricsAPIServiceName, metav1.GetOptions{})
	if err != nil {
		return err
	}
	apiSvc.Labels = mergeStringMap(apiSvc.Labels, managedMetricsServerLabels())
	apiSvc.Annotations = mergeStringMap(apiSvc.Annotations, managedMetricsServerAnnotations())
	_, err = aggregatorClient.ApiregistrationV1().APIServices().Update(ctx, apiSvc, metav1.UpdateOptions{})
	return err
}

func (h *AddonHandler) waitMetricsServerReady(ctx context.Context, clientset *kubernetes.Clientset, aggregatorClient *kubeaggregator.Clientset, metricsClient *metricsv.Clientset) error {
	if err := wait.PollUntilContextTimeout(ctx, 3*time.Second, 90*time.Second, true, func(ctx context.Context) (bool, error) {
		deploy, err := clientset.AppsV1().Deployments(metricsServerNamespace).Get(ctx, metricsServerName, metav1.GetOptions{})
		if err != nil {
			return false, nil
		}
		return deploy.Status.AvailableReplicas > 0, nil
	}); err != nil {
		return fmt.Errorf("Deployment 未就绪: %w", err)
	}
	if err := wait.PollUntilContextTimeout(ctx, 3*time.Second, 90*time.Second, true, func(ctx context.Context) (bool, error) {
		apiSvc, err := aggregatorClient.ApiregistrationV1().APIServices().Get(ctx, metricsAPIServiceName, metav1.GetOptions{})
		if err != nil {
			return false, nil
		}
		for _, condition := range apiSvc.Status.Conditions {
			if condition.Type == apiregv1.Available {
				return condition.Status == apiregv1.ConditionTrue, nil
			}
		}
		return false, nil
	}); err != nil {
		return fmt.Errorf("APIService 未就绪: %w", err)
	}
	if err := wait.PollUntilContextTimeout(ctx, 3*time.Second, 60*time.Second, true, func(ctx context.Context) (bool, error) {
		return queryMetricsAPI(ctx, metricsClient).Available, nil
	}); err != nil {
		return fmt.Errorf("Metrics 查询未就绪: %w", err)
	}
	return nil
}

func (h *AddonHandler) persistMetricsAPIAddon(ctx context.Context, clusterID uint, userID uint, req metricsServerInstallRequest, previous *previousAPIServiceConfig, status string) error {
	configJSON, err := json.Marshal(metricsServerAddonConfig{
		ImageSource:        req.ImageSource,
		Image:              req.Image,
		Version:            req.Version,
		Namespace:          req.Namespace,
		PreviousAPIService: previous,
	})
	if err != nil {
		return err
	}
	componentJSON, _ := json.Marshal(map[string]string{"metrics-server": req.Version})
	summaryJSON, _ := json.Marshal(map[string]any{
		"metricsApi": "available",
		"provider":   fmt.Sprintf("%s/%s", req.Namespace, metricsServerName),
		"image":      req.Image,
	})
	resourcesJSON, _ := json.Marshal(metricsServerResourcePlans(metricsAPIAddonStatusData{}))
	namespace := req.Namespace
	version := req.Version
	addonVersion := metricsServerManifestVersion
	manifestRevision := metricsServerManifestVersion
	now := time.Now()

	values := map[string]any{
		"display_name":            addonNameMetricsAPI,
		"mode":                    addonModeRealtime,
		"status":                  status,
		"namespace":               namespace,
		"version":                 version,
		"addon_version":           addonVersion,
		"manifest_revision":       manifestRevision,
		"component_versions_json": string(componentJSON),
		"config_json":             string(configJSON),
		"summary_json":            string(summaryJSON),
		"applied_resources_json":  string(resourcesJSON),
		"field_manager":           metricsServerFieldManager,
		"last_detected_at":        now,
		"installed_by":            userID,
	}

	var existing k8smodel.ClusterAddon
	err = h.db.WithContext(ctx).Where("cluster_id = ? AND addon_key = ?", clusterID, addonKeyMetricsAPI).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return h.db.WithContext(ctx).Create(&k8smodel.ClusterAddon{
			ClusterID:             uint64(clusterID),
			AddonKey:              addonKeyMetricsAPI,
			DisplayName:           addonNameMetricsAPI,
			Mode:                  addonModeRealtime,
			Status:                status,
			Namespace:             &namespace,
			Version:               &version,
			AddonVersion:          &addonVersion,
			ManifestRevision:      &manifestRevision,
			ComponentVersionsJSON: string(componentJSON),
			ConfigJSON:            string(configJSON),
			SummaryJSON:           string(summaryJSON),
			AppliedResourcesJSON:  string(resourcesJSON),
			FieldManager:          metricsServerFieldManager,
			LastDetectedAt:        &now,
			InstalledBy:           uint64(userID),
		}).Error
	}
	if err != nil {
		return err
	}
	return h.db.WithContext(ctx).Model(&existing).Updates(values).Error
}

func (h *AddonHandler) persistMetricsAPIAdoption(ctx context.Context, clusterID uint, userID uint, status metricsAPIAddonStatusData) error {
	image := firstNonEmpty(status.Deployment.Image, metricsServerOfficialImage)
	version := metricsServerVersionFromImage(image)
	now := time.Now()
	configJSON, err := json.Marshal(metricsServerAddonConfig{
		ImageSource: "external",
		Image:       image,
		Version:     version,
		Namespace:   metricsServerNamespace,
		Imported:    true,
		AdoptedBy:   userID,
		AdoptedAt:   now.Format(time.RFC3339),
	})
	if err != nil {
		return err
	}
	componentJSON, _ := json.Marshal(map[string]string{"metrics-server": version})
	summaryJSON, _ := json.Marshal(map[string]any{
		"metricsApi": "available",
		"provider":   fmt.Sprintf("%s/%s", metricsServerNamespace, metricsServerName),
		"image":      image,
		"imported":   true,
	})
	resourcesJSON, _ := json.Marshal(metricsServerResourcePlans(metricsAPIAddonStatusData{}))
	addonVersion := metricsServerManifestVersion
	manifestRevision := metricsServerManifestVersion
	namespace := metricsServerNamespace
	values := map[string]any{
		"display_name":            addonNameMetricsAPI,
		"mode":                    addonModeRealtime,
		"status":                  "OpsHubManagedReady",
		"namespace":               namespace,
		"version":                 version,
		"addon_version":           addonVersion,
		"manifest_revision":       manifestRevision,
		"component_versions_json": string(componentJSON),
		"config_json":             string(configJSON),
		"summary_json":            string(summaryJSON),
		"applied_resources_json":  string(resourcesJSON),
		"field_manager":           metricsServerFieldManager,
		"last_detected_at":        now,
		"installed_by":            userID,
	}

	var existing k8smodel.ClusterAddon
	err = h.db.WithContext(ctx).Where("cluster_id = ? AND addon_key = ?", clusterID, addonKeyMetricsAPI).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return h.db.WithContext(ctx).Create(&k8smodel.ClusterAddon{
			ClusterID:             uint64(clusterID),
			AddonKey:              addonKeyMetricsAPI,
			DisplayName:           addonNameMetricsAPI,
			Mode:                  addonModeRealtime,
			Status:                "OpsHubManagedReady",
			Namespace:             &namespace,
			Version:               &version,
			AddonVersion:          &addonVersion,
			ManifestRevision:      &manifestRevision,
			ComponentVersionsJSON: string(componentJSON),
			ConfigJSON:            string(configJSON),
			SummaryJSON:           string(summaryJSON),
			AppliedResourcesJSON:  string(resourcesJSON),
			FieldManager:          metricsServerFieldManager,
			LastDetectedAt:        &now,
			InstalledBy:           uint64(userID),
		}).Error
	}
	if err != nil {
		return err
	}
	return h.db.WithContext(ctx).Model(&existing).Updates(values).Error
}

func (h *AddonHandler) markMetricsAPIAddonUninstalled(ctx context.Context, clusterID uint, userID uint) error {
	now := time.Now()
	summaryJSON, _ := json.Marshal(map[string]any{"metricsApi": "uninstalled"})
	configJSON, _ := json.Marshal(map[string]any{})
	resourcesJSON, _ := json.Marshal([]any{})
	values := map[string]any{
		"display_name":           addonNameMetricsAPI,
		"mode":                   addonModeNotConfigured,
		"status":                 addonStatusNotConfigured,
		"summary_json":           string(summaryJSON),
		"config_json":            string(configJSON),
		"applied_resources_json": string(resourcesJSON),
		"last_detected_at":       now,
		"installed_by":           userID,
	}
	var existing k8smodel.ClusterAddon
	err := h.db.WithContext(ctx).Where("cluster_id = ? AND addon_key = ?", clusterID, addonKeyMetricsAPI).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return h.db.WithContext(ctx).Create(&k8smodel.ClusterAddon{
			ClusterID:             uint64(clusterID),
			AddonKey:              addonKeyMetricsAPI,
			DisplayName:           addonNameMetricsAPI,
			Mode:                  addonModeNotConfigured,
			Status:                addonStatusNotConfigured,
			ComponentVersionsJSON: "{}",
			ConfigJSON:            string(configJSON),
			SummaryJSON:           string(summaryJSON),
			AppliedResourcesJSON:  string(resourcesJSON),
			FieldManager:          metricsServerFieldManager,
			LastDetectedAt:        &now,
			InstalledBy:           uint64(userID),
		}).Error
	}
	if err != nil {
		return err
	}
	return h.db.WithContext(ctx).Model(&existing).Updates(values).Error
}

func (h *AddonHandler) deleteMetricsServerWorkload(ctx context.Context, clientset *kubernetes.Clientset) error {
	if err := deleteDeploymentIfManaged(ctx, clientset, metricsServerNamespace, metricsServerName); err != nil {
		return err
	}
	return deleteServiceIfManaged(ctx, clientset, metricsServerNamespace, metricsServerName)
}

func (h *AddonHandler) restoreOrDeleteMetricsAPIService(ctx context.Context, aggregatorClient *kubeaggregator.Clientset, previous *previousAPIServiceConfig) error {
	if previous != nil && previous.Exists {
		existing, err := aggregatorClient.ApiregistrationV1().APIServices().Get(ctx, metricsAPIServiceName, metav1.GetOptions{})
		if err != nil && !k8serrors.IsNotFound(err) {
			return err
		}
		restore := &apiregv1.APIService{
			ObjectMeta: metav1.ObjectMeta{Name: metricsAPIServiceName, Labels: previous.Labels, Annotations: previous.Annotations},
			Spec:       previous.Spec,
		}
		if k8serrors.IsNotFound(err) {
			_, err = aggregatorClient.ApiregistrationV1().APIServices().Create(ctx, restore, metav1.CreateOptions{})
			return err
		}
		existing.Labels = previous.Labels
		existing.Annotations = previous.Annotations
		existing.Spec = previous.Spec
		_, err = aggregatorClient.ApiregistrationV1().APIServices().Update(ctx, existing, metav1.UpdateOptions{})
		return err
	}
	apiSvc, err := aggregatorClient.ApiregistrationV1().APIServices().Get(ctx, metricsAPIServiceName, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if !isOpsHubManaged(apiSvc.Labels, apiSvc.Annotations) {
		return nil
	}
	return aggregatorClient.ApiregistrationV1().APIServices().Delete(ctx, metricsAPIServiceName, metav1.DeleteOptions{})
}

func (h *AddonHandler) deleteMetricsServerRBAC(ctx context.Context, clientset *kubernetes.Clientset) error {
	if err := deleteServiceAccountIfManaged(ctx, clientset, metricsServerNamespace, metricsServerName); err != nil {
		return err
	}
	if err := deleteRoleBindingIfManaged(ctx, clientset, metricsServerNamespace, "metrics-server-auth-reader"); err != nil {
		return err
	}
	if err := deleteClusterRoleBindingIfManaged(ctx, clientset, "metrics-server:system:auth-delegator"); err != nil {
		return err
	}
	if err := deleteClusterRoleBindingIfManaged(ctx, clientset, "system:metrics-server"); err != nil {
		return err
	}
	if err := deleteClusterRoleIfManaged(ctx, clientset, "system:metrics-server"); err != nil {
		return err
	}
	return deleteClusterRoleIfManaged(ctx, clientset, "system:aggregated-metrics-reader")
}

func (h *AddonHandler) createAddonTask(ctx context.Context, clusterID uint, userID uint, addonKey, action, idempotencyKey string, steps []addonTaskStep) (*k8smodel.ClusterAddonTask, bool, error) {
	if strings.TrimSpace(idempotencyKey) != "" {
		var existing k8smodel.ClusterAddonTask
		err := h.db.WithContext(ctx).
			Where("cluster_id = ? AND addon_key = ? AND idempotency_key = ?", clusterID, addonKey, strings.TrimSpace(idempotencyKey)).
			First(&existing).Error
		if err == nil {
			return &existing, true, nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, false, err
		}
	}
	stepsJSON, _ := json.Marshal(steps)
	logsJSON, _ := json.Marshal([]string{})
	var keyPtr *string
	if strings.TrimSpace(idempotencyKey) != "" {
		key := strings.TrimSpace(idempotencyKey)
		keyPtr = &key
	}
	task := &k8smodel.ClusterAddonTask{
		TaskID:          fmt.Sprintf("k8s-addon-%s-%d-%d", action, clusterID, time.Now().UnixNano()),
		ClusterID:       uint64(clusterID),
		AddonKey:        addonKey,
		Action:          action,
		IdempotencyKey:  keyPtr,
		Status:          "Pending",
		Percent:         0,
		StepsJSON:       string(stepsJSON),
		LogsSummaryJSON: string(logsJSON),
		OperatorID:      uint64(userID),
	}
	return task, false, h.db.WithContext(ctx).Create(task).Error
}

func (h *AddonHandler) loadAddonTask(ctx context.Context, taskPK uint64) *k8smodel.ClusterAddonTask {
	var task k8smodel.ClusterAddonTask
	if err := h.db.WithContext(ctx).First(&task, taskPK).Error; err != nil {
		return nil
	}
	return &task
}

func (h *AddonHandler) markTaskRunning(ctx context.Context, task *k8smodel.ClusterAddonTask, stepKey string, percent int, message string) {
	now := time.Now()
	if task.StartedAt == nil {
		task.StartedAt = &now
	}
	task.Status = "Running"
	task.CurrentStep = &stepKey
	task.Percent = percent
	h.updateAddonTaskStep(ctx, task, stepKey, "running", message, percent)
}

func (h *AddonHandler) updateAddonTaskStep(ctx context.Context, task *k8smodel.ClusterAddonTask, stepKey, status, message string, percent int) {
	steps := decodeTaskSteps(task.StepsJSON)
	now := time.Now().Format(time.RFC3339)
	found := false
	for i := range steps {
		if steps[i].Key == stepKey {
			found = true
			steps[i].Status = status
			steps[i].Message = message
			if steps[i].StartedAt == "" {
				steps[i].StartedAt = now
			}
			if status == "succeeded" || status == "failed" {
				steps[i].FinishedAt = now
			}
			break
		}
	}
	if !found {
		steps = append(steps, addonTaskStep{Key: stepKey, Name: stepKey, Status: status, Message: message, StartedAt: now})
	}
	stepsJSON, _ := json.Marshal(steps)
	logs := decodeTaskLogs(task.LogsSummaryJSON)
	if message != "" {
		logs = append(logs, fmt.Sprintf("%s %s", time.Now().Format(time.RFC3339), message))
		if len(logs) > 20 {
			logs = logs[len(logs)-20:]
		}
	}
	logsJSON, _ := json.Marshal(logs)
	task.StepsJSON = string(stepsJSON)
	task.LogsSummaryJSON = string(logsJSON)
	task.Percent = percent
	task.Status = "Running"
	task.CurrentStep = &stepKey
	_ = h.db.WithContext(ctx).Model(task).Updates(map[string]any{
		"status":            task.Status,
		"percent":           task.Percent,
		"current_step":      task.CurrentStep,
		"steps_json":        task.StepsJSON,
		"logs_summary_json": task.LogsSummaryJSON,
		"started_at":        task.StartedAt,
	}).Error
}

func (h *AddonHandler) finishAddonTask(ctx context.Context, task *k8smodel.ClusterAddonTask, status, errorMessage string) {
	now := time.Now()
	task.Status = status
	task.Percent = 100
	task.FinishedAt = &now
	if errorMessage != "" {
		task.ErrorMessage = &errorMessage
	}
	_ = h.db.WithContext(ctx).Model(task).Updates(map[string]any{
		"status":        task.Status,
		"percent":       task.Percent,
		"finished_at":   task.FinishedAt,
		"error_message": task.ErrorMessage,
	}).Error
}

func (h *AddonHandler) failAddonTask(ctx context.Context, task *k8smodel.ClusterAddonTask, message string) {
	if task.CurrentStep != nil {
		h.updateAddonTaskStep(ctx, task, *task.CurrentStep, "failed", message, task.Percent)
	}
	h.finishAddonTask(ctx, task, "Failed", message)
}

func (h *AddonHandler) addonTaskResponse(task *k8smodel.ClusterAddonTask) addonTaskResponse {
	resp := addonTaskResponse{
		TaskID:    task.TaskID,
		ClusterID: task.ClusterID,
		AddonKey:  task.AddonKey,
		Action:    task.Action,
		Status:    task.Status,
		Percent:   task.Percent,
		Steps:     decodeTaskSteps(task.StepsJSON),
		Logs:      decodeTaskLogs(task.LogsSummaryJSON),
		CreatedAt: task.CreatedAt.Format(time.RFC3339),
		UpdatedAt: task.UpdatedAt.Format(time.RFC3339),
	}
	if task.CurrentStep != nil {
		resp.CurrentStep = *task.CurrentStep
	}
	if task.ErrorMessage != nil {
		resp.ErrorMessage = *task.ErrorMessage
	}
	if task.StartedAt != nil {
		resp.StartedAt = task.StartedAt.Format(time.RFC3339)
	}
	if task.FinishedAt != nil {
		resp.FinishedAt = task.FinishedAt.Format(time.RFC3339)
	}
	return resp
}

func installTaskSteps() []addonTaskStep {
	return []addonTaskStep{
		{Key: "validate", Name: "校验参数", Status: "pending"},
		{Key: "apply_rbac", Name: "应用 RBAC", Status: "pending"},
		{Key: "apply_workload", Name: "应用 Service / Deployment", Status: "pending"},
		{Key: "apply_apiservice", Name: "接管 metrics.k8s.io", Status: "pending"},
		{Key: "wait_ready", Name: "等待 Metrics API 就绪", Status: "pending"},
		{Key: "persist", Name: "保存套件状态", Status: "pending"},
	}
}

func adoptTaskSteps() []addonTaskStep {
	return []addonTaskStep{
		{Key: "validate", Name: "校验接管范围", Status: "pending"},
		{Key: "label_workload", Name: "标记工作负载", Status: "pending"},
		{Key: "label_rbac", Name: "标记 RBAC", Status: "pending"},
		{Key: "label_apiservice", Name: "标记 APIService", Status: "pending"},
		{Key: "persist", Name: "保存接管状态", Status: "pending"},
	}
}

func uninstallTaskSteps() []addonTaskStep {
	return []addonTaskStep{
		{Key: "validate", Name: "校验卸载范围", Status: "pending"},
		{Key: "delete_workload", Name: "删除 Service / Deployment", Status: "pending"},
		{Key: "restore_apiservice", Name: "恢复或删除 APIService", Status: "pending"},
		{Key: "delete_rbac", Name: "删除 OpsHub 管理的 RBAC", Status: "pending"},
		{Key: "persist", Name: "保存套件状态", Status: "pending"},
	}
}

func decodeTaskSteps(raw string) []addonTaskStep {
	var steps []addonTaskStep
	if raw == "" {
		return steps
	}
	_ = json.Unmarshal([]byte(raw), &steps)
	return steps
}

func decodeTaskLogs(raw string) []string {
	var logs []string
	if raw == "" {
		return logs
	}
	_ = json.Unmarshal([]byte(raw), &logs)
	return logs
}

func upsertServiceAccount(ctx context.Context, clientset *kubernetes.Clientset, desired *corev1.ServiceAccount) error {
	existing, err := clientset.CoreV1().ServiceAccounts(desired.Namespace).Get(ctx, desired.Name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			_, err = clientset.CoreV1().ServiceAccounts(desired.Namespace).Create(ctx, desired, metav1.CreateOptions{})
			return err
		}
		return err
	}
	existing.Labels = mergeStringMap(existing.Labels, desired.Labels)
	existing.Annotations = mergeStringMap(existing.Annotations, desired.Annotations)
	_, err = clientset.CoreV1().ServiceAccounts(desired.Namespace).Update(ctx, existing, metav1.UpdateOptions{})
	return err
}

func upsertClusterRole(ctx context.Context, clientset *kubernetes.Clientset, desired *rbacv1.ClusterRole) error {
	existing, err := clientset.RbacV1().ClusterRoles().Get(ctx, desired.Name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			_, err = clientset.RbacV1().ClusterRoles().Create(ctx, desired, metav1.CreateOptions{})
			return err
		}
		return err
	}
	existing.Labels = mergeStringMap(existing.Labels, desired.Labels)
	existing.Annotations = mergeStringMap(existing.Annotations, desired.Annotations)
	existing.Rules = desired.Rules
	_, err = clientset.RbacV1().ClusterRoles().Update(ctx, existing, metav1.UpdateOptions{})
	return err
}

func upsertRoleBinding(ctx context.Context, clientset *kubernetes.Clientset, desired *rbacv1.RoleBinding) error {
	existing, err := clientset.RbacV1().RoleBindings(desired.Namespace).Get(ctx, desired.Name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			_, err = clientset.RbacV1().RoleBindings(desired.Namespace).Create(ctx, desired, metav1.CreateOptions{})
			return err
		}
		return err
	}
	existing.Labels = mergeStringMap(existing.Labels, desired.Labels)
	existing.Annotations = mergeStringMap(existing.Annotations, desired.Annotations)
	existing.RoleRef = desired.RoleRef
	existing.Subjects = desired.Subjects
	_, err = clientset.RbacV1().RoleBindings(desired.Namespace).Update(ctx, existing, metav1.UpdateOptions{})
	return err
}

func upsertClusterRoleBinding(ctx context.Context, clientset *kubernetes.Clientset, desired *rbacv1.ClusterRoleBinding) error {
	existing, err := clientset.RbacV1().ClusterRoleBindings().Get(ctx, desired.Name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			_, err = clientset.RbacV1().ClusterRoleBindings().Create(ctx, desired, metav1.CreateOptions{})
			return err
		}
		return err
	}
	existing.Labels = mergeStringMap(existing.Labels, desired.Labels)
	existing.Annotations = mergeStringMap(existing.Annotations, desired.Annotations)
	existing.RoleRef = desired.RoleRef
	existing.Subjects = desired.Subjects
	_, err = clientset.RbacV1().ClusterRoleBindings().Update(ctx, existing, metav1.UpdateOptions{})
	return err
}

func upsertService(ctx context.Context, clientset *kubernetes.Clientset, desired *corev1.Service) error {
	existing, err := clientset.CoreV1().Services(desired.Namespace).Get(ctx, desired.Name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			_, err = clientset.CoreV1().Services(desired.Namespace).Create(ctx, desired, metav1.CreateOptions{})
			return err
		}
		return err
	}
	existing.Labels = mergeStringMap(existing.Labels, desired.Labels)
	existing.Annotations = mergeStringMap(existing.Annotations, desired.Annotations)
	existing.Spec.Ports = desired.Spec.Ports
	existing.Spec.Selector = desired.Spec.Selector
	_, err = clientset.CoreV1().Services(desired.Namespace).Update(ctx, existing, metav1.UpdateOptions{})
	return err
}

func upsertDeployment(ctx context.Context, clientset *kubernetes.Clientset, desired *appsv1.Deployment) error {
	existing, err := clientset.AppsV1().Deployments(desired.Namespace).Get(ctx, desired.Name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			_, err = clientset.AppsV1().Deployments(desired.Namespace).Create(ctx, desired, metav1.CreateOptions{})
			return err
		}
		return err
	}
	existing.Labels = mergeStringMap(existing.Labels, desired.Labels)
	existing.Annotations = mergeStringMap(existing.Annotations, desired.Annotations)
	existing.Spec = desired.Spec
	_, err = clientset.AppsV1().Deployments(desired.Namespace).Update(ctx, existing, metav1.UpdateOptions{})
	return err
}

func labelDeploymentIfExists(ctx context.Context, clientset *kubernetes.Clientset, namespace, name string) error {
	obj, err := clientset.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	obj.Labels = mergeStringMap(obj.Labels, managedMetricsServerLabels())
	obj.Annotations = mergeStringMap(obj.Annotations, managedMetricsServerAnnotations())
	_, err = clientset.AppsV1().Deployments(namespace).Update(ctx, obj, metav1.UpdateOptions{})
	return err
}

func labelServiceIfExists(ctx context.Context, clientset *kubernetes.Clientset, namespace, name string) error {
	obj, err := clientset.CoreV1().Services(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	obj.Labels = mergeStringMap(obj.Labels, managedMetricsServerLabels())
	obj.Annotations = mergeStringMap(obj.Annotations, managedMetricsServerAnnotations())
	_, err = clientset.CoreV1().Services(namespace).Update(ctx, obj, metav1.UpdateOptions{})
	return err
}

func labelServiceAccountIfExists(ctx context.Context, clientset *kubernetes.Clientset, namespace, name string) error {
	obj, err := clientset.CoreV1().ServiceAccounts(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	obj.Labels = mergeStringMap(obj.Labels, managedMetricsServerLabels())
	obj.Annotations = mergeStringMap(obj.Annotations, managedMetricsServerAnnotations())
	_, err = clientset.CoreV1().ServiceAccounts(namespace).Update(ctx, obj, metav1.UpdateOptions{})
	return err
}

func labelRoleBindingIfExists(ctx context.Context, clientset *kubernetes.Clientset, namespace, name string) error {
	obj, err := clientset.RbacV1().RoleBindings(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	obj.Labels = mergeStringMap(obj.Labels, managedMetricsServerLabels())
	obj.Annotations = mergeStringMap(obj.Annotations, managedMetricsServerAnnotations())
	_, err = clientset.RbacV1().RoleBindings(namespace).Update(ctx, obj, metav1.UpdateOptions{})
	return err
}

func labelClusterRoleBindingIfExists(ctx context.Context, clientset *kubernetes.Clientset, name string) error {
	obj, err := clientset.RbacV1().ClusterRoleBindings().Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	obj.Labels = mergeStringMap(obj.Labels, managedMetricsServerLabels())
	obj.Annotations = mergeStringMap(obj.Annotations, managedMetricsServerAnnotations())
	_, err = clientset.RbacV1().ClusterRoleBindings().Update(ctx, obj, metav1.UpdateOptions{})
	return err
}

func labelClusterRoleIfExists(ctx context.Context, clientset *kubernetes.Clientset, name string) error {
	obj, err := clientset.RbacV1().ClusterRoles().Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	obj.Labels = mergeStringMap(obj.Labels, managedMetricsServerLabels())
	obj.Annotations = mergeStringMap(obj.Annotations, managedMetricsServerAnnotations())
	_, err = clientset.RbacV1().ClusterRoles().Update(ctx, obj, metav1.UpdateOptions{})
	return err
}

func deleteDeploymentIfManaged(ctx context.Context, clientset *kubernetes.Clientset, namespace, name string) error {
	obj, err := clientset.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if !isOpsHubManaged(obj.Labels, obj.Annotations) {
		return nil
	}
	return clientset.AppsV1().Deployments(namespace).Delete(ctx, name, metav1.DeleteOptions{})
}

func deleteServiceIfManaged(ctx context.Context, clientset *kubernetes.Clientset, namespace, name string) error {
	obj, err := clientset.CoreV1().Services(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if !isOpsHubManaged(obj.Labels, obj.Annotations) {
		return nil
	}
	return clientset.CoreV1().Services(namespace).Delete(ctx, name, metav1.DeleteOptions{})
}

func deleteServiceAccountIfManaged(ctx context.Context, clientset *kubernetes.Clientset, namespace, name string) error {
	obj, err := clientset.CoreV1().ServiceAccounts(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if !isOpsHubManaged(obj.Labels, obj.Annotations) {
		return nil
	}
	return clientset.CoreV1().ServiceAccounts(namespace).Delete(ctx, name, metav1.DeleteOptions{})
}

func deleteRoleBindingIfManaged(ctx context.Context, clientset *kubernetes.Clientset, namespace, name string) error {
	obj, err := clientset.RbacV1().RoleBindings(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if !isOpsHubManaged(obj.Labels, obj.Annotations) {
		return nil
	}
	return clientset.RbacV1().RoleBindings(namespace).Delete(ctx, name, metav1.DeleteOptions{})
}

func deleteClusterRoleBindingIfManaged(ctx context.Context, clientset *kubernetes.Clientset, name string) error {
	obj, err := clientset.RbacV1().ClusterRoleBindings().Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if !isOpsHubManaged(obj.Labels, obj.Annotations) {
		return nil
	}
	return clientset.RbacV1().ClusterRoleBindings().Delete(ctx, name, metav1.DeleteOptions{})
}

func deleteClusterRoleIfManaged(ctx context.Context, clientset *kubernetes.Clientset, name string) error {
	obj, err := clientset.RbacV1().ClusterRoles().Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if !isOpsHubManaged(obj.Labels, obj.Annotations) {
		return nil
	}
	return clientset.RbacV1().ClusterRoles().Delete(ctx, name, metav1.DeleteOptions{})
}

func managedMetricsServerLabels() map[string]string {
	return map[string]string{
		"k8s-app":                      metricsServerName,
		"app.kubernetes.io/name":       metricsServerName,
		"app.kubernetes.io/part-of":    "opshub",
		"app.kubernetes.io/managed-by": "opshub",
		"opshub.io/addon":              addonKeyMetricsAPI,
		"opshub.io/managed":            "true",
	}
}

func managedMetricsServerAnnotations() map[string]string {
	return map[string]string{
		"opshub.io/field-manager": metricsServerFieldManager,
		"opshub.io/manifest":      metricsServerManifestVersion,
	}
}

func metricsServerImageSources() []metricsServerImageSource {
	return []metricsServerImageSource{
		{Key: "official", Name: "官方镜像源", Image: metricsServerOfficialImage, Recommended: true},
		{Key: "china", Name: "国内镜像源", Image: metricsServerChinaImage},
	}
}

func metricsServerVersionFromImage(image string) string {
	parts := strings.Split(image, ":")
	if len(parts) == 0 {
		return metricsServerVersionDefault
	}
	version := strings.TrimSpace(parts[len(parts)-1])
	if version == "" || strings.Contains(version, "/") {
		return metricsServerVersionDefault
	}
	return version
}

func mergeStringMap(base map[string]string, updates map[string]string) map[string]string {
	out := map[string]string{}
	for key, value := range base {
		out[key] = value
	}
	for key, value := range updates {
		out[key] = value
	}
	return out
}

func isOpsHubManaged(labels map[string]string, annotations map[string]string) bool {
	if labels["opshub.io/addon"] == addonKeyMetricsAPI || labels["app.kubernetes.io/managed-by"] == "opshub" {
		return true
	}
	return annotations["opshub.io/field-manager"] == metricsServerFieldManager
}

func serviceInfoMessage(status metricsAPIServiceStatus) string {
	if !status.Exists {
		return firstNonEmpty(status.Reason, "Service 不存在")
	}
	if status.EndpointCount == 0 {
		return firstNonEmpty(status.Reason, "Endpoints 为空")
	}
	return fmt.Sprintf("Service 存在，Endpoints: %d", status.EndpointCount)
}

func deploymentInfoMessage(status metricsAPIDeploymentStatus) string {
	if !status.Exists {
		return "Deployment 不存在"
	}
	return fmt.Sprintf("Ready %d/%d，镜像 %s", status.ReadyReplicas, status.Replicas, status.Image)
}

func podReady(pod corev1.Pod) bool {
	for _, condition := range pod.Status.Conditions {
		if condition.Type == corev1.PodReady {
			return condition.Status == corev1.ConditionTrue
		}
	}
	return false
}

func probe(path string) *corev1.Probe {
	return &corev1.Probe{
		ProbeHandler:     corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: path, Port: intstr.FromString("https"), Scheme: corev1.URISchemeHTTPS}},
		PeriodSeconds:    10,
		FailureThreshold: 3,
	}
}

func readinessProbe(path string) *corev1.Probe {
	probe := probe(path)
	probe.InitialDelaySeconds = 20
	return probe
}

func boolPtr(value bool) *bool {
	return &value
}

func stringPtr(value string) *string {
	return &value
}
