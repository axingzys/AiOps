package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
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
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/yaml"

	k8smodel "github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

const (
	kubeStateMetricsName            = "opshub-kube-state-metrics"
	kubeStateMetricsAppName         = "kube-state-metrics"
	kubeStateMetricsNamespace       = "monitoring"
	kubeStateMetricsVersionDefault  = "v2.15.0"
	kubeStateMetricsOfficialImage   = "registry.k8s.io/kube-state-metrics/kube-state-metrics:v2.15.0"
	kubeStateMetricsChinaImage      = "registry.cn-guangzhou.aliyuncs.com/xingcangku/kube-state-metrics:v2.15.0"
	kubeStateMetricsFieldManager    = "opshub-addon-controller"
	kubeStateMetricsManifestVersion = "kube-state-metrics-v2.15.0-opshub-p4.1"
)

type kubeStateMetricsAddonConfig struct {
	ImageSource          string            `json:"imageSource"`
	Image                string            `json:"image"`
	Version              string            `json:"version"`
	Namespace            string            `json:"namespace"`
	Replicas             int32             `json:"replicas"`
	ScrapeInterval       string            `json:"scrapeInterval"`
	CreateServiceMonitor bool              `json:"createServiceMonitor"`
	ServiceMonitorLabels map[string]string `json:"serviceMonitorLabels,omitempty"`
	InstalledBy          uint              `json:"installedBy,omitempty"`
	InstalledAt          string            `json:"installedAt,omitempty"`
	LastTestedAt         string            `json:"lastTestedAt,omitempty"`
}

type kubeStateMetricsInstallRequest struct {
	ImageSource          string `json:"imageSource"`
	Image                string `json:"image"`
	Version              string `json:"version"`
	Namespace            string `json:"namespace"`
	Replicas             int32  `json:"replicas"`
	ScrapeInterval       string `json:"scrapeInterval"`
	CreateServiceMonitor *bool  `json:"createServiceMonitor"`
	IdempotencyKey       string `json:"idempotencyKey"`
}

type kubeStateMetricsUninstallRequest struct {
	ConfirmText    string `json:"confirmText"`
	IdempotencyKey string `json:"idempotencyKey"`
}

type kubeStateMetricsStatusData struct {
	Status            string                         `json:"status"`
	Available         bool                           `json:"available"`
	ManagedByOpsHub   bool                           `json:"managedByOpsHub"`
	Namespace         string                         `json:"namespace"`
	Deployment        kubeStateMetricsDeploymentInfo `json:"deployment"`
	Service           kubeStateMetricsServiceInfo    `json:"service"`
	ServiceMonitor    kubeStateMetricsSMInfo         `json:"serviceMonitor"`
	Pods              []metricsAPIPodStatus          `json:"pods"`
	Metrics           kubeStateMetricsQueryStatus    `json:"metrics"`
	Actions           kubeStateMetricsActions        `json:"actions"`
	RecommendedAction string                         `json:"recommendedAction"`
	RecommendedImage  string                         `json:"recommendedImage"`
	ImageSources      []metricsServerImageSource     `json:"imageSources"`
	Diagnostics       []metricsAPIDiagnosticCheck    `json:"diagnostics"`
	LastDetectedAt    string                         `json:"lastDetectedAt"`
}

type kubeStateMetricsDeploymentInfo struct {
	Exists            bool   `json:"exists"`
	ReadyReplicas     int32  `json:"readyReplicas"`
	AvailableReplicas int32  `json:"availableReplicas"`
	Replicas          int32  `json:"replicas"`
	Image             string `json:"image,omitempty"`
}

type kubeStateMetricsServiceInfo struct {
	Exists        bool   `json:"exists"`
	EndpointCount int    `json:"endpointCount"`
	Reason        string `json:"reason,omitempty"`
}

type kubeStateMetricsSMInfo struct {
	Supported       bool              `json:"supported"`
	Exists          bool              `json:"exists"`
	ManagedByOpsHub bool              `json:"managedByOpsHub"`
	SelectorLabels  map[string]string `json:"selectorLabels,omitempty"`
	Message         string            `json:"message,omitempty"`
}

type kubeStateMetricsQueryStatus struct {
	NodeInfoAvailable bool   `json:"nodeInfoAvailable"`
	PodInfoAvailable  bool   `json:"podInfoAvailable"`
	Message           string `json:"message,omitempty"`
}

type kubeStateMetricsActions struct {
	Install   bool `json:"install"`
	Repair    bool `json:"repair"`
	Uninstall bool `json:"uninstall"`
}

type kubeStateMetricsManifest struct {
	Namespace          *corev1.Namespace
	ServiceAccount     *corev1.ServiceAccount
	ClusterRole        *rbacv1.ClusterRole
	ClusterRoleBinding *rbacv1.ClusterRoleBinding
	Service            *corev1.Service
	Deployment         *appsv1.Deployment
	ServiceMonitor     *unstructured.Unstructured
}

type kubeStateMetricsPreviewResponse struct {
	Image       string                      `json:"image"`
	ImageSource string                      `json:"imageSource"`
	Version     string                      `json:"version"`
	Namespace   string                      `json:"namespace"`
	YAML        string                      `json:"yaml"`
	Resources   []metricsServerResourcePlan `json:"resources"`
	Warnings    []string                    `json:"warnings"`
	Status      kubeStateMetricsStatusData  `json:"status"`
	GeneratedAt string                      `json:"generatedAt"`
}

func (h *AddonHandler) GetKubeStateMetricsStatus(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	status, err := h.collectKubeStateMetricsStatus(c.Request.Context(), clusterID, userID)
	if err != nil {
		if (&ResourceHandler{clusterService: h.clusterService}).handleGetClientsetError(c, err) {
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取 kube-state-metrics 状态失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": status})
}

func (h *AddonHandler) PreviewKubeStateMetricsInstall(c *gin.Context) {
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
	req, ok := h.bindKubeStateMetricsInstallRequest(c)
	if !ok {
		return
	}
	status, err := h.collectKubeStateMetricsStatus(c.Request.Context(), clusterID, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取 kube-state-metrics 状态失败: " + err.Error()})
		return
	}
	manifest := buildKubeStateMetricsManifest(req, status.ServiceMonitor.Supported, status.ServiceMonitor.SelectorLabels)
	manifestYAML, err := kubeStateMetricsManifestYAML(manifest)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "生成 YAML 失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": kubeStateMetricsPreviewResponse{
		Image:       req.Image,
		ImageSource: req.ImageSource,
		Version:     req.Version,
		Namespace:   req.Namespace,
		YAML:        manifestYAML,
		Resources:   kubeStateMetricsResourcePlans(req, status),
		Warnings:    kubeStateMetricsPreviewWarnings(req, status),
		Status:      status,
		GeneratedAt: time.Now().Format(time.RFC3339),
	}})
}

func (h *AddonHandler) InstallKubeStateMetrics(c *gin.Context) {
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
	req, ok := h.bindKubeStateMetricsInstallRequest(c)
	if !ok {
		return
	}
	status, err := h.collectKubeStateMetricsStatus(c.Request.Context(), clusterID, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取 kube-state-metrics 状态失败: " + err.Error()})
		return
	}
	clientset, dyn, err := h.kubeStateMetricsClients(c.Request.Context(), clusterID, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取集群连接失败: " + err.Error()})
		return
	}
	task, reused, err := h.createAddonTask(c.Request.Context(), clusterID, userID, addonKeyMonitoring, "install_kube_state_metrics", req.IdempotencyKey, kubeStateMetricsInstallTaskSteps())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "创建任务失败: " + err.Error()})
		return
	}
	if !reused && task.Status == "Pending" {
		go h.runKubeStateMetricsInstallTask(uint(clusterID), userID, task.ID, req, status, clientset, dyn)
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": h.addonTaskResponse(task)})
}

func (h *AddonHandler) UninstallKubeStateMetrics(c *gin.Context) {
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
	var req kubeStateMetricsUninstallRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "请求参数错误: " + err.Error()})
		return
	}
	if strings.TrimSpace(req.ConfirmText) != kubeStateMetricsAppName {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "errorCode": "CONFIRM_TEXT_REQUIRED", "message": "请输入 kube-state-metrics 确认卸载"})
		return
	}
	status, err := h.collectKubeStateMetricsStatus(c.Request.Context(), clusterID, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取 kube-state-metrics 状态失败: " + err.Error()})
		return
	}
	if !status.ManagedByOpsHub {
		c.JSON(http.StatusConflict, gin.H{"code": http.StatusConflict, "errorCode": errorCodeExternalAddonNotManaged, "message": "当前 kube-state-metrics 不是 OpsHub 管理资源，OpsHub 不会直接删除。", "data": status})
		return
	}
	clientset, dyn, err := h.kubeStateMetricsClients(c.Request.Context(), clusterID, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取集群连接失败: " + err.Error()})
		return
	}
	task, reused, err := h.createAddonTask(c.Request.Context(), clusterID, userID, addonKeyMonitoring, "uninstall_kube_state_metrics", req.IdempotencyKey, kubeStateMetricsUninstallTaskSteps())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "创建任务失败: " + err.Error()})
		return
	}
	if !reused && task.Status == "Pending" {
		go h.runKubeStateMetricsUninstallTask(uint(clusterID), userID, task.ID, clientset, dyn)
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": h.addonTaskResponse(task)})
}

func (h *AddonHandler) bindKubeStateMetricsInstallRequest(c *gin.Context) (kubeStateMetricsInstallRequest, bool) {
	var req kubeStateMetricsInstallRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "请求参数错误: " + err.Error()})
		return req, false
	}
	req = normalizeKubeStateMetricsInstallRequest(req)
	if req.Image == "" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "errorCode": "IMAGE_REQUIRED", "message": "请选择镜像源或填写自定义镜像"})
		return req, false
	}
	return req, true
}

func normalizeKubeStateMetricsInstallRequest(req kubeStateMetricsInstallRequest) kubeStateMetricsInstallRequest {
	req.ImageSource = strings.TrimSpace(req.ImageSource)
	if req.ImageSource == "" {
		req.ImageSource = "official"
	}
	req.Version = strings.TrimSpace(req.Version)
	if req.Version == "" {
		req.Version = kubeStateMetricsVersionDefault
	}
	req.Namespace = strings.TrimSpace(req.Namespace)
	if req.Namespace == "" {
		req.Namespace = kubeStateMetricsNamespace
	}
	if req.Replicas <= 0 {
		req.Replicas = 1
	}
	req.ScrapeInterval = strings.TrimSpace(req.ScrapeInterval)
	if req.ScrapeInterval == "" {
		req.ScrapeInterval = "30s"
	}
	if req.CreateServiceMonitor == nil {
		req.CreateServiceMonitor = boolPtr(true)
	}
	switch req.ImageSource {
	case "official":
		req.Image = kubeStateMetricsOfficialImage
	case "china":
		req.Image = kubeStateMetricsChinaImage
	case "custom":
		req.Image = strings.TrimSpace(req.Image)
	default:
		req.ImageSource = "official"
		req.Image = kubeStateMetricsOfficialImage
	}
	return req
}

func (h *AddonHandler) kubeStateMetricsClients(ctx context.Context, clusterID uint, _ uint) (*kubernetes.Clientset, dynamic.Interface, error) {
	executor, err := h.resolveCapabilityReadOnlyExecutor(ctx, clusterID)
	if err != nil {
		return nil, nil, err
	}
	if executor.Kubernetes == nil || executor.Dynamic == nil {
		return nil, nil, errors.New("kube-state-metrics read-only executor clients are unavailable")
	}
	return executor.Kubernetes, executor.Dynamic, nil
}

func (h *AddonHandler) collectKubeStateMetricsStatus(ctx context.Context, clusterID uint, userID uint) (kubeStateMetricsStatusData, error) {
	clientset, dyn, err := h.kubeStateMetricsClients(ctx, clusterID, userID)
	if err != nil {
		return kubeStateMetricsStatusData{}, err
	}
	now := time.Now()
	data := kubeStateMetricsStatusData{
		Status:           "Missing",
		Namespace:        kubeStateMetricsNamespace,
		RecommendedImage: kubeStateMetricsOfficialImage,
		ImageSources:     kubeStateMetricsImageSources(),
		LastDetectedAt:   now.Format(time.RFC3339),
	}

	data.ServiceMonitor = h.collectKubeStateMetricsServiceMonitor(ctx, dyn, clientset.Discovery(), kubeStateMetricsNamespace)
	data.Deployment, data.Pods = h.collectKubeStateMetricsWorkload(ctx, clientset, kubeStateMetricsNamespace)
	data.Service = h.collectKubeStateMetricsService(ctx, clientset, kubeStateMetricsNamespace)
	data.ManagedByOpsHub = data.Deployment.Exists && data.Deployment.Image != "" && data.Service.Exists && data.ServiceMonitor.ManagedByOpsHub
	if data.Deployment.Exists && isOpsHubManagedKubeStateMetricsDeployment(ctx, clientset, kubeStateMetricsNamespace) {
		data.ManagedByOpsHub = true
	}

	data.Diagnostics = append(data.Diagnostics,
		metricsAPIDiagnosticCheck{Key: "deployment", Name: "Deployment", Status: checkStatus(data.Deployment.Exists && data.Deployment.AvailableReplicas > 0), Message: kubeStateMetricsDeploymentMessage(data.Deployment)},
		metricsAPIDiagnosticCheck{Key: "service", Name: "Service / Endpoints", Status: checkStatus(data.Service.Exists && data.Service.EndpointCount > 0), Message: serviceInfoMessage(metricsAPIServiceStatus{Exists: data.Service.Exists, EndpointCount: data.Service.EndpointCount, Reason: data.Service.Reason})},
		metricsAPIDiagnosticCheck{Key: "servicemonitor", Name: "ServiceMonitor", Status: checkStatus(!data.ServiceMonitor.Supported || data.ServiceMonitor.Exists), Message: data.ServiceMonitor.Message},
	)

	data.Metrics = h.queryKubeStateMetricsPrometheus(ctx, clusterID)
	data.Diagnostics = append(data.Diagnostics,
		metricsAPIDiagnosticCheck{Key: "kube_node_info", Name: "kube-state-metrics Node", Status: checkStatus(data.Metrics.NodeInfoAvailable), Message: boolQueryMessage(data.Metrics.NodeInfoAvailable)},
		metricsAPIDiagnosticCheck{Key: "kube_pod_info", Name: "kube-state-metrics Pod", Status: checkStatus(data.Metrics.PodInfoAvailable), Message: boolQueryMessage(data.Metrics.PodInfoAvailable)},
	)

	data.Available = data.Metrics.NodeInfoAvailable && data.Metrics.PodInfoAvailable
	switch {
	case data.Available && data.ManagedByOpsHub:
		data.Status = "OpsHubManagedReady"
		data.RecommendedAction = "none"
		data.Actions.Uninstall = true
	case data.Available:
		data.Status = "ExternalHealthy"
		data.RecommendedAction = "none"
	case data.ManagedByOpsHub:
		data.Status = "OpsHubManagedDegraded"
		data.RecommendedAction = "repair"
		data.Actions.Repair = true
		data.Actions.Uninstall = true
	case data.Deployment.Exists || data.Service.Exists:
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

func (h *AddonHandler) collectKubeStateMetricsWorkload(ctx context.Context, clientset *kubernetes.Clientset, namespace string) (kubeStateMetricsDeploymentInfo, []metricsAPIPodStatus) {
	deployStatus := kubeStateMetricsDeploymentInfo{}
	deploy, err := clientset.AppsV1().Deployments(namespace).Get(ctx, kubeStateMetricsName, metav1.GetOptions{})
	if err == nil {
		deployStatus.Exists = true
		deployStatus.ReadyReplicas = deploy.Status.ReadyReplicas
		deployStatus.AvailableReplicas = deploy.Status.AvailableReplicas
		deployStatus.Replicas = deploy.Status.Replicas
		if len(deploy.Spec.Template.Spec.Containers) > 0 {
			deployStatus.Image = deploy.Spec.Template.Spec.Containers[0].Image
		}
	}
	podList, err := clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: "app.kubernetes.io/instance=" + kubeStateMetricsName})
	if err != nil {
		return deployStatus, []metricsAPIPodStatus{}
	}
	pods := make([]metricsAPIPodStatus, 0, len(podList.Items))
	for _, pod := range podList.Items {
		pods = append(pods, metricsAPIPodStatus{
			Name:      pod.Name,
			Phase:     string(pod.Status.Phase),
			Ready:     podReady(pod),
			NodeName:  pod.Spec.NodeName,
			CreatedAt: pod.CreationTimestamp.Format(time.RFC3339),
		})
	}
	sort.Slice(pods, func(i, j int) bool { return pods[i].Name < pods[j].Name })
	return deployStatus, pods
}

func (h *AddonHandler) collectKubeStateMetricsService(ctx context.Context, clientset *kubernetes.Clientset, namespace string) kubeStateMetricsServiceInfo {
	status := kubeStateMetricsServiceInfo{}
	if _, err := clientset.CoreV1().Services(namespace).Get(ctx, kubeStateMetricsName, metav1.GetOptions{}); err != nil {
		if k8serrors.IsNotFound(err) {
			status.Reason = "ServiceNotFound"
			return status
		}
		status.Reason = err.Error()
		return status
	}
	status.Exists = true
	endpoints, err := clientset.CoreV1().Endpoints(namespace).Get(ctx, kubeStateMetricsName, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			status.Reason = "EndpointsNotFound"
			return status
		}
		status.Reason = err.Error()
		return status
	}
	for _, subset := range endpoints.Subsets {
		status.EndpointCount += len(subset.Addresses)
	}
	if status.EndpointCount == 0 {
		status.Reason = "MissingEndpoints"
	}
	return status
}

func (h *AddonHandler) collectKubeStateMetricsServiceMonitor(ctx context.Context, dyn dynamic.Interface, discoveryClient discovery.DiscoveryInterface, namespace string) kubeStateMetricsSMInfo {
	info := kubeStateMetricsSMInfo{Supported: serviceMonitorSupported(ctx, discoveryClient), SelectorLabels: discoverServiceMonitorSelectorLabels(ctx, dyn)}
	if !info.Supported {
		info.Message = "当前集群未发现 ServiceMonitor CRD，将仅创建 Service 注解"
		return info
	}
	obj, err := dyn.Resource(serviceMonitorGVR()).Namespace(namespace).Get(ctx, kubeStateMetricsName, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			info.Message = "ServiceMonitor 不存在"
			return info
		}
		info.Message = err.Error()
		return info
	}
	info.Exists = true
	info.ManagedByOpsHub = isOpsHubManagedKubeStateMetrics(obj.GetLabels(), obj.GetAnnotations())
	info.Message = "ServiceMonitor 已存在"
	return info
}

func (h *AddonHandler) queryKubeStateMetricsPrometheus(ctx context.Context, clusterID uint) kubeStateMetricsQueryStatus {
	binding, err := h.loadPrometheusBinding(ctx, clusterID)
	if err != nil {
		return kubeStateMetricsQueryStatus{Message: err.Error()}
	}
	if binding == nil || !binding.Bound {
		return kubeStateMetricsQueryStatus{Message: "未绑定 Prometheus，跳过 kube-state-metrics 指标查询"}
	}
	clientset, _, err := h.kubeStateMetricsClients(ctx, clusterID, 0)
	if err != nil {
		return kubeStateMetricsQueryStatus{Message: "获取 Prometheus 查询客户端失败: " + err.Error()}
	}
	candidate := binding.prometheusServiceCandidate()
	nodeOK, _ := prometheusQueryHasData(ctx, clientset, candidate, `count(kube_node_info)`)
	podOK, _ := prometheusQueryHasData(ctx, clientset, candidate, `count(kube_pod_info)`)
	msg := "kube-state-metrics 指标未查询到数据"
	if nodeOK && podOK {
		msg = "kube_node_info / kube_pod_info 可查询"
	}
	return kubeStateMetricsQueryStatus{NodeInfoAvailable: nodeOK, PodInfoAvailable: podOK, Message: msg}
}

func buildKubeStateMetricsManifest(req kubeStateMetricsInstallRequest, serviceMonitorSupported bool, serviceMonitorLabels map[string]string) kubeStateMetricsManifest {
	labels := managedKubeStateMetricsLabels()
	selectorLabels := kubeStateMetricsSelectorLabels()
	runAsUser := int64(65534)
	runAsGroup := int64(65534)
	httpPort := int32(8080)
	telemetryPort := int32(8081)
	serviceMonitor := (*unstructured.Unstructured)(nil)
	if req.CreateServiceMonitor != nil && *req.CreateServiceMonitor && serviceMonitorSupported {
		serviceMonitor = buildKubeStateMetricsServiceMonitor(req, mergeStringMap(managedKubeStateMetricsLabels(), serviceMonitorLabels))
	}
	return kubeStateMetricsManifest{
		Namespace: &corev1.Namespace{
			TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Namespace"},
			ObjectMeta: metav1.ObjectMeta{
				Name:        req.Namespace,
				Labels:      map[string]string{"app.kubernetes.io/part-of": "opshub"},
				Annotations: managedKubeStateMetricsAnnotations(),
			},
		},
		ServiceAccount: &corev1.ServiceAccount{
			TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "ServiceAccount"},
			ObjectMeta: metav1.ObjectMeta{Name: kubeStateMetricsName, Namespace: req.Namespace, Labels: labels, Annotations: managedKubeStateMetricsAnnotations()},
		},
		ClusterRole: &rbacv1.ClusterRole{
			TypeMeta:   metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "ClusterRole"},
			ObjectMeta: metav1.ObjectMeta{Name: kubeStateMetricsName, Labels: labels, Annotations: managedKubeStateMetricsAnnotations()},
			Rules: []rbacv1.PolicyRule{
				{APIGroups: []string{""}, Resources: []string{"configmaps", "secrets", "nodes", "pods", "services", "serviceaccounts", "resourcequotas", "replicationcontrollers", "limitranges", "persistentvolumeclaims", "persistentvolumes", "namespaces", "endpoints"}, Verbs: []string{"list", "watch"}},
				{APIGroups: []string{"apps"}, Resources: []string{"daemonsets", "deployments", "replicasets", "statefulsets"}, Verbs: []string{"list", "watch"}},
				{APIGroups: []string{"batch"}, Resources: []string{"cronjobs", "jobs"}, Verbs: []string{"list", "watch"}},
				{APIGroups: []string{"autoscaling"}, Resources: []string{"horizontalpodautoscalers"}, Verbs: []string{"list", "watch"}},
				{APIGroups: []string{"policy"}, Resources: []string{"poddisruptionbudgets"}, Verbs: []string{"list", "watch"}},
				{APIGroups: []string{"networking.k8s.io"}, Resources: []string{"ingresses", "networkpolicies"}, Verbs: []string{"list", "watch"}},
				{APIGroups: []string{"discovery.k8s.io"}, Resources: []string{"endpointslices"}, Verbs: []string{"list", "watch"}},
				{APIGroups: []string{"storage.k8s.io"}, Resources: []string{"storageclasses", "volumeattachments"}, Verbs: []string{"list", "watch"}},
				{APIGroups: []string{"admissionregistration.k8s.io"}, Resources: []string{"mutatingwebhookconfigurations", "validatingwebhookconfigurations"}, Verbs: []string{"list", "watch"}},
				{APIGroups: []string{"coordination.k8s.io"}, Resources: []string{"leases"}, Verbs: []string{"list", "watch"}},
				{APIGroups: []string{"certificates.k8s.io"}, Resources: []string{"certificatesigningrequests"}, Verbs: []string{"list", "watch"}},
			},
		},
		ClusterRoleBinding: &rbacv1.ClusterRoleBinding{
			TypeMeta:   metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "ClusterRoleBinding"},
			ObjectMeta: metav1.ObjectMeta{Name: kubeStateMetricsName, Labels: labels, Annotations: managedKubeStateMetricsAnnotations()},
			RoleRef:    rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "ClusterRole", Name: kubeStateMetricsName},
			Subjects:   []rbacv1.Subject{{Kind: "ServiceAccount", Name: kubeStateMetricsName, Namespace: req.Namespace}},
		},
		Service: &corev1.Service{
			TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Service"},
			ObjectMeta: metav1.ObjectMeta{
				Name:        kubeStateMetricsName,
				Namespace:   req.Namespace,
				Labels:      labels,
				Annotations: mergeStringMap(managedKubeStateMetricsAnnotations(), map[string]string{"prometheus.io/scrape": "true", "prometheus.io/port": "8080", "prometheus.io/path": "/metrics"}),
			},
			Spec: corev1.ServiceSpec{
				Selector: selectorLabels,
				Ports: []corev1.ServicePort{
					{Name: "http-metrics", Protocol: corev1.ProtocolTCP, Port: 8080, TargetPort: intstr.FromString("http-metrics")},
					{Name: "telemetry", Protocol: corev1.ProtocolTCP, Port: 8081, TargetPort: intstr.FromString("telemetry")},
				},
			},
		},
		Deployment: &appsv1.Deployment{
			TypeMeta:   metav1.TypeMeta{APIVersion: "apps/v1", Kind: "Deployment"},
			ObjectMeta: metav1.ObjectMeta{Name: kubeStateMetricsName, Namespace: req.Namespace, Labels: labels, Annotations: managedKubeStateMetricsAnnotations()},
			Spec: appsv1.DeploymentSpec{
				Replicas: &req.Replicas,
				Selector: &metav1.LabelSelector{MatchLabels: selectorLabels},
				Template: corev1.PodTemplateSpec{
					ObjectMeta: metav1.ObjectMeta{Labels: mergeStringMap(labels, selectorLabels), Annotations: managedKubeStateMetricsAnnotations()},
					Spec: corev1.PodSpec{
						ServiceAccountName: kubeStateMetricsName,
						NodeSelector:       map[string]string{"kubernetes.io/os": "linux"},
						Containers: []corev1.Container{{
							Name:            kubeStateMetricsAppName,
							Image:           req.Image,
							ImagePullPolicy: corev1.PullIfNotPresent,
							Args:            []string{"--port=8080", "--telemetry-port=8081"},
							Ports: []corev1.ContainerPort{
								{Name: "http-metrics", ContainerPort: httpPort, Protocol: corev1.ProtocolTCP},
								{Name: "telemetry", ContainerPort: telemetryPort, Protocol: corev1.ProtocolTCP},
							},
							LivenessProbe:  tcpProbe("telemetry"),
							ReadinessProbe: tcpProbe("telemetry"),
							Resources: corev1.ResourceRequirements{
								Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("50m"), corev1.ResourceMemory: resource.MustParse("128Mi")},
								Limits:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("200m"), corev1.ResourceMemory: resource.MustParse("256Mi")},
							},
							SecurityContext: &corev1.SecurityContext{
								AllowPrivilegeEscalation: boolPtr(false),
								Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
								ReadOnlyRootFilesystem:   boolPtr(true),
								RunAsNonRoot:             boolPtr(true),
								RunAsUser:                &runAsUser,
								RunAsGroup:               &runAsGroup,
								SeccompProfile:           &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
							},
						}},
					},
				},
			},
		},
		ServiceMonitor: serviceMonitor,
	}
}

func kubeStateMetricsManifestYAML(manifest kubeStateMetricsManifest) (string, error) {
	objects := []any{
		manifest.Namespace,
		manifest.ServiceAccount,
		manifest.ClusterRole,
		manifest.ClusterRoleBinding,
		manifest.Service,
		manifest.Deployment,
	}
	if manifest.ServiceMonitor != nil {
		objects = append(objects, manifest.ServiceMonitor.Object)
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

func (h *AddonHandler) runKubeStateMetricsInstallTask(clusterID uint, userID uint, taskPK uint64, req kubeStateMetricsInstallRequest, status kubeStateMetricsStatusData, clientset *kubernetes.Clientset, dyn dynamic.Interface) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	task := h.loadAddonTask(ctx, taskPK)
	if task == nil {
		return
	}
	h.markTaskRunning(ctx, task, "validate", 5, "校验 kube-state-metrics 安装参数")
	h.updateAddonTaskStep(ctx, task, "validate", "succeeded", "安装参数已校验", 10)

	manifest := buildKubeStateMetricsManifest(req, status.ServiceMonitor.Supported, status.ServiceMonitor.SelectorLabels)
	if err := h.applyKubeStateMetricsRBAC(ctx, clientset, manifest); err != nil {
		h.failAddonTask(ctx, task, "应用 RBAC 失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "apply_rbac", "succeeded", "RBAC 已应用", 30)

	if err := h.applyKubeStateMetricsWorkload(ctx, clientset, manifest); err != nil {
		h.failAddonTask(ctx, task, "应用工作负载失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "apply_workload", "succeeded", "Service / Deployment 已应用", 55)

	if manifest.ServiceMonitor != nil {
		if err := upsertServiceMonitor(ctx, dyn, manifest.ServiceMonitor); err != nil {
			h.failAddonTask(ctx, task, "应用 ServiceMonitor 失败: "+err.Error())
			return
		}
		h.updateAddonTaskStep(ctx, task, "apply_servicemonitor", "succeeded", "ServiceMonitor 已应用", 70)
	} else {
		h.updateAddonTaskStep(ctx, task, "apply_servicemonitor", "succeeded", "未启用 ServiceMonitor，保留 Service 注解", 70)
	}

	if err := h.waitKubeStateMetricsReady(ctx, clusterID, clientset, req.Namespace); err != nil {
		h.updateAddonTaskStep(ctx, task, "wait_ready", "failed", err.Error(), 85)
		_ = h.persistKubeStateMetricsAddon(ctx, clusterID, userID, req, status.ServiceMonitor.SelectorLabels, "OpsHubManagedDegraded")
		h.failAddonTask(ctx, task, "等待 kube-state-metrics 就绪超时: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "wait_ready", "succeeded", "kube-state-metrics 已就绪并可被 Prometheus 查询", 90)

	if err := h.persistKubeStateMetricsAddon(ctx, clusterID, userID, req, status.ServiceMonitor.SelectorLabels, "OpsHubManagedReady"); err != nil {
		h.failAddonTask(ctx, task, "保存套件状态失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "persist", "succeeded", "套件状态已保存", 100)
	h.finishAddonTask(ctx, task, "Succeeded", "")
}

func (h *AddonHandler) runKubeStateMetricsUninstallTask(clusterID uint, userID uint, taskPK uint64, clientset *kubernetes.Clientset, dyn dynamic.Interface) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	task := h.loadAddonTask(ctx, taskPK)
	if task == nil {
		return
	}
	h.markTaskRunning(ctx, task, "validate", 5, "校验卸载范围")
	h.updateAddonTaskStep(ctx, task, "validate", "succeeded", "仅删除 OpsHub 管理的 kube-state-metrics 资源", 20)

	if err := deleteServiceMonitorIfManaged(ctx, dyn, kubeStateMetricsNamespace, kubeStateMetricsName); err != nil {
		h.failAddonTask(ctx, task, "删除 ServiceMonitor 失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "delete_servicemonitor", "succeeded", "ServiceMonitor 已处理", 35)

	if err := h.deleteKubeStateMetricsWorkload(ctx, clientset); err != nil {
		h.failAddonTask(ctx, task, "删除工作负载失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "delete_workload", "succeeded", "Service / Deployment 已删除", 60)

	if err := h.deleteKubeStateMetricsRBAC(ctx, clientset); err != nil {
		h.failAddonTask(ctx, task, "删除 RBAC 失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "delete_rbac", "succeeded", "RBAC 已删除", 80)

	if err := h.markKubeStateMetricsAddonUninstalled(ctx, clusterID, userID); err != nil {
		h.failAddonTask(ctx, task, "保存卸载状态失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "persist", "succeeded", "套件状态已保存", 100)
	h.finishAddonTask(ctx, task, "Succeeded", "")
}

func (h *AddonHandler) applyKubeStateMetricsRBAC(ctx context.Context, clientset *kubernetes.Clientset, manifest kubeStateMetricsManifest) error {
	if err := upsertNamespace(ctx, clientset, manifest.Namespace); err != nil {
		return err
	}
	if err := upsertServiceAccount(ctx, clientset, manifest.ServiceAccount); err != nil {
		return err
	}
	if err := upsertClusterRole(ctx, clientset, manifest.ClusterRole); err != nil {
		return err
	}
	return upsertClusterRoleBinding(ctx, clientset, manifest.ClusterRoleBinding)
}

func (h *AddonHandler) applyKubeStateMetricsWorkload(ctx context.Context, clientset *kubernetes.Clientset, manifest kubeStateMetricsManifest) error {
	if err := upsertService(ctx, clientset, manifest.Service); err != nil {
		return err
	}
	return upsertDeployment(ctx, clientset, manifest.Deployment)
}

func (h *AddonHandler) waitKubeStateMetricsReady(ctx context.Context, clusterID uint, clientset *kubernetes.Clientset, namespace string) error {
	if err := wait.PollUntilContextTimeout(ctx, 3*time.Second, 90*time.Second, true, func(ctx context.Context) (bool, error) {
		deploy, err := clientset.AppsV1().Deployments(namespace).Get(ctx, kubeStateMetricsName, metav1.GetOptions{})
		if err != nil {
			return false, nil
		}
		return deploy.Status.AvailableReplicas > 0, nil
	}); err != nil {
		return fmt.Errorf("Deployment 未就绪: %w", err)
	}
	if err := wait.PollUntilContextTimeout(ctx, 3*time.Second, 60*time.Second, true, func(ctx context.Context) (bool, error) {
		status := h.collectKubeStateMetricsService(ctx, clientset, namespace)
		return status.Exists && status.EndpointCount > 0, nil
	}); err != nil {
		return fmt.Errorf("Service Endpoints 未就绪: %w", err)
	}
	binding, err := h.loadPrometheusBinding(ctx, clusterID)
	if err != nil || binding == nil || !binding.Bound {
		return nil
	}
	return wait.PollUntilContextTimeout(ctx, 5*time.Second, 150*time.Second, true, func(ctx context.Context) (bool, error) {
		status := h.queryKubeStateMetricsPrometheus(ctx, clusterID)
		return status.NodeInfoAvailable && status.PodInfoAvailable, nil
	})
}

func (h *AddonHandler) persistKubeStateMetricsAddon(ctx context.Context, clusterID uint, userID uint, req kubeStateMetricsInstallRequest, serviceMonitorLabels map[string]string, status string) error {
	cfg, _, err := h.loadMonitoringAddonConfig(ctx, clusterID)
	if err != nil {
		return err
	}
	cfg.KubeStateMetrics = &kubeStateMetricsAddonConfig{
		ImageSource:          req.ImageSource,
		Image:                req.Image,
		Version:              req.Version,
		Namespace:            req.Namespace,
		Replicas:             req.Replicas,
		ScrapeInterval:       req.ScrapeInterval,
		CreateServiceMonitor: req.CreateServiceMonitor != nil && *req.CreateServiceMonitor,
		ServiceMonitorLabels: serviceMonitorLabels,
		InstalledBy:          userID,
		InstalledAt:          time.Now().Format(time.RFC3339),
		LastTestedAt:         time.Now().Format(time.RFC3339),
	}
	configJSON, _ := json.Marshal(cfg)
	prometheusText := "unbound"
	if cfg.Prometheus != nil && cfg.Prometheus.Bound {
		prometheusText = "bound"
	}
	summaryJSON, _ := json.Marshal(addonSummary{MetricsAPI: "available", Prometheus: prometheusText, Grafana: "disabled"})
	componentJSON, _ := json.Marshal(map[string]string{kubeStateMetricsAppName: req.Version})
	resourcesJSON, _ := json.Marshal(kubeStateMetricsResourcePlans(req, kubeStateMetricsStatusData{ServiceMonitor: kubeStateMetricsSMInfo{Supported: req.CreateServiceMonitor != nil && *req.CreateServiceMonitor}}))
	now := time.Now()
	mode := addonModeExternal
	if cfg.Prometheus == nil || !cfg.Prometheus.Bound {
		mode = "managed"
	}
	namespace := req.Namespace
	version := req.Version
	var existing k8smodel.ClusterAddon
	err = h.db.WithContext(ctx).Where("cluster_id = ? AND addon_key = ?", clusterID, addonKeyMonitoring).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return h.db.WithContext(ctx).Create(&k8smodel.ClusterAddon{
			ClusterID:             uint64(clusterID),
			AddonKey:              addonKeyMonitoring,
			DisplayName:           addonNameMonitoring,
			Mode:                  mode,
			Status:                status,
			Namespace:             &namespace,
			Version:               &version,
			ComponentVersionsJSON: string(componentJSON),
			ConfigJSON:            string(configJSON),
			SummaryJSON:           string(summaryJSON),
			AppliedResourcesJSON:  string(resourcesJSON),
			FieldManager:          kubeStateMetricsFieldManager,
			LastDetectedAt:        &now,
			InstalledBy:           uint64(userID),
		}).Error
	}
	if err != nil {
		return err
	}
	return h.db.WithContext(ctx).Model(&existing).Updates(map[string]any{
		"display_name":            addonNameMonitoring,
		"mode":                    mode,
		"status":                  status,
		"namespace":               namespace,
		"version":                 version,
		"component_versions_json": string(componentJSON),
		"config_json":             string(configJSON),
		"summary_json":            string(summaryJSON),
		"applied_resources_json":  string(resourcesJSON),
		"field_manager":           kubeStateMetricsFieldManager,
		"last_detected_at":        now,
		"installed_by":            userID,
		"updated_at":              now,
	}).Error
}

func (h *AddonHandler) markKubeStateMetricsAddonUninstalled(ctx context.Context, clusterID uint, userID uint) error {
	cfg, _, err := h.loadMonitoringAddonConfig(ctx, clusterID)
	if err != nil {
		return err
	}
	cfg.KubeStateMetrics = &kubeStateMetricsAddonConfig{}
	configJSON, _ := json.Marshal(cfg)
	prometheusText := "unbound"
	if cfg.Prometheus != nil && cfg.Prometheus.Bound {
		prometheusText = "bound"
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
		"config_json":      string(configJSON),
		"summary_json":     string(summaryJSON),
		"last_detected_at": now,
		"installed_by":     userID,
		"updated_at":       now,
	}).Error
}

func (h *AddonHandler) deleteKubeStateMetricsWorkload(ctx context.Context, clientset *kubernetes.Clientset) error {
	if err := deleteDeploymentIfManaged(ctx, clientset, kubeStateMetricsNamespace, kubeStateMetricsName); err != nil {
		return err
	}
	return deleteServiceIfManaged(ctx, clientset, kubeStateMetricsNamespace, kubeStateMetricsName)
}

func (h *AddonHandler) deleteKubeStateMetricsRBAC(ctx context.Context, clientset *kubernetes.Clientset) error {
	if err := deleteServiceAccountIfManaged(ctx, clientset, kubeStateMetricsNamespace, kubeStateMetricsName); err != nil {
		return err
	}
	if err := deleteClusterRoleBindingIfManaged(ctx, clientset, kubeStateMetricsName); err != nil {
		return err
	}
	return deleteClusterRoleIfManaged(ctx, clientset, kubeStateMetricsName)
}

func kubeStateMetricsInstallTaskSteps() []addonTaskStep {
	return []addonTaskStep{
		{Key: "validate", Name: "校验参数", Status: "pending"},
		{Key: "apply_rbac", Name: "应用 RBAC", Status: "pending"},
		{Key: "apply_workload", Name: "应用 Service / Deployment", Status: "pending"},
		{Key: "apply_servicemonitor", Name: "应用 ServiceMonitor", Status: "pending"},
		{Key: "wait_ready", Name: "等待指标可查询", Status: "pending"},
		{Key: "persist", Name: "保存套件状态", Status: "pending"},
	}
}

func kubeStateMetricsUninstallTaskSteps() []addonTaskStep {
	return []addonTaskStep{
		{Key: "validate", Name: "校验卸载范围", Status: "pending"},
		{Key: "delete_servicemonitor", Name: "删除 ServiceMonitor", Status: "pending"},
		{Key: "delete_workload", Name: "删除 Service / Deployment", Status: "pending"},
		{Key: "delete_rbac", Name: "删除 RBAC", Status: "pending"},
		{Key: "persist", Name: "保存套件状态", Status: "pending"},
	}
}

func kubeStateMetricsResourcePlans(req kubeStateMetricsInstallRequest, status kubeStateMetricsStatusData) []metricsServerResourcePlan {
	plans := []metricsServerResourcePlan{
		{Kind: "Namespace", Name: req.Namespace, Action: "apply"},
		{Kind: "ServiceAccount", Namespace: req.Namespace, Name: kubeStateMetricsName, Action: "apply"},
		{Kind: "ClusterRole", Name: kubeStateMetricsName, Action: "apply"},
		{Kind: "ClusterRoleBinding", Name: kubeStateMetricsName, Action: "apply"},
		{Kind: "Service", Namespace: req.Namespace, Name: kubeStateMetricsName, Action: "apply"},
		{Kind: "Deployment", Namespace: req.Namespace, Name: kubeStateMetricsName, Action: "apply"},
	}
	if req.CreateServiceMonitor != nil && *req.CreateServiceMonitor && status.ServiceMonitor.Supported {
		plans = append(plans, metricsServerResourcePlan{Kind: "ServiceMonitor", Namespace: req.Namespace, Name: kubeStateMetricsName, Action: "apply"})
	}
	return plans
}

func kubeStateMetricsPreviewWarnings(req kubeStateMetricsInstallRequest, status kubeStateMetricsStatusData) []string {
	warnings := []string{}
	if req.ImageSource == "china" {
		warnings = append(warnings, "当前选择国内镜像源，请确认镜像已同步并与官方版本一致。")
	}
	if req.CreateServiceMonitor != nil && *req.CreateServiceMonitor && !status.ServiceMonitor.Supported {
		warnings = append(warnings, "当前集群未发现 ServiceMonitor CRD，将只创建 Service 注解；如果 Prometheus 不采集注解，kube-state-metrics 指标仍可能不可见。")
	}
	if status.Available {
		warnings = append(warnings, "当前 Prometheus 已能查询 kube-state-metrics 指标，通常不需要重复安装。")
	}
	return warnings
}

func kubeStateMetricsImageSources() []metricsServerImageSource {
	return []metricsServerImageSource{
		{Key: "official", Name: "官方镜像源", Image: kubeStateMetricsOfficialImage, Recommended: true},
		{Key: "china", Name: "国内镜像源", Image: kubeStateMetricsChinaImage},
	}
}

func managedKubeStateMetricsLabels() map[string]string {
	return map[string]string{
		"app.kubernetes.io/name":       kubeStateMetricsAppName,
		"app.kubernetes.io/instance":   kubeStateMetricsName,
		"app.kubernetes.io/part-of":    "opshub",
		"app.kubernetes.io/component":  "metrics",
		"app.kubernetes.io/managed-by": "opshub",
		"opshub.io/addon":              addonKeyMonitoring,
		"opshub.io/component":          kubeStateMetricsAppName,
		"opshub.io/managed":            "true",
	}
}

func kubeStateMetricsSelectorLabels() map[string]string {
	return map[string]string{
		"app.kubernetes.io/name":     kubeStateMetricsAppName,
		"app.kubernetes.io/instance": kubeStateMetricsName,
	}
}

func managedKubeStateMetricsAnnotations() map[string]string {
	return map[string]string{
		"opshub.io/field-manager": kubeStateMetricsFieldManager,
		"opshub.io/manifest":      kubeStateMetricsManifestVersion,
	}
}

func isOpsHubManagedKubeStateMetrics(labels map[string]string, annotations map[string]string) bool {
	return labels["opshub.io/addon"] == addonKeyMonitoring &&
		labels["opshub.io/component"] == kubeStateMetricsAppName &&
		(labels["opshub.io/managed"] == "true" || annotations["opshub.io/field-manager"] == kubeStateMetricsFieldManager)
}

func isOpsHubManagedKubeStateMetricsDeployment(ctx context.Context, clientset *kubernetes.Clientset, namespace string) bool {
	deploy, err := clientset.AppsV1().Deployments(namespace).Get(ctx, kubeStateMetricsName, metav1.GetOptions{})
	if err != nil {
		return false
	}
	return isOpsHubManagedKubeStateMetrics(deploy.Labels, deploy.Annotations)
}

func serviceMonitorGVR() schema.GroupVersionResource {
	return schema.GroupVersionResource{Group: prometheusOperatorGroup, Version: prometheusOperatorVersion, Resource: "servicemonitors"}
}

func serviceMonitorSupported(ctx context.Context, discoveryClient discovery.DiscoveryInterface) bool {
	if discoveryClient == nil {
		return false
	}
	resources, err := discoveryClient.ServerResourcesForGroupVersion(prometheusOperatorGroup + "/" + prometheusOperatorVersion)
	if err != nil {
		return false
	}
	for _, resource := range resources.APIResources {
		if resource.Name == "servicemonitors" {
			return true
		}
	}
	return false
}

func discoverServiceMonitorSelectorLabels(ctx context.Context, dyn dynamic.Interface) map[string]string {
	list, err := dyn.Resource(schema.GroupVersionResource{Group: prometheusOperatorGroup, Version: prometheusOperatorVersion, Resource: "prometheuses"}).Namespace("").List(ctx, metav1.ListOptions{Limit: 20})
	if err != nil {
		return map[string]string{}
	}
	for _, item := range list.Items {
		labels, found, _ := unstructured.NestedStringMap(item.Object, "spec", "serviceMonitorSelector", "matchLabels")
		if found && len(labels) > 0 {
			return labels
		}
	}
	return map[string]string{}
}

func buildKubeStateMetricsServiceMonitor(req kubeStateMetricsInstallRequest, labels map[string]string) *unstructured.Unstructured {
	obj := map[string]any{
		"apiVersion": prometheusOperatorGroup + "/" + prometheusOperatorVersion,
		"kind":       "ServiceMonitor",
		"metadata": map[string]any{
			"name":        kubeStateMetricsName,
			"namespace":   req.Namespace,
			"labels":      labels,
			"annotations": managedKubeStateMetricsAnnotations(),
		},
		"spec": map[string]any{
			"selector": map[string]any{"matchLabels": kubeStateMetricsSelectorLabels()},
			"namespaceSelector": map[string]any{
				"matchNames": []any{req.Namespace},
			},
			"endpoints": []any{map[string]any{
				"port":        "http-metrics",
				"path":        "/metrics",
				"interval":    req.ScrapeInterval,
				"honorLabels": true,
			}},
		},
	}
	return &unstructured.Unstructured{Object: obj}
}

func upsertNamespace(ctx context.Context, clientset *kubernetes.Clientset, desired *corev1.Namespace) error {
	existing, err := clientset.CoreV1().Namespaces().Get(ctx, desired.Name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			_, err = clientset.CoreV1().Namespaces().Create(ctx, desired, metav1.CreateOptions{})
			return err
		}
		return err
	}
	existing.Labels = mergeStringMap(existing.Labels, desired.Labels)
	existing.Annotations = mergeStringMap(existing.Annotations, desired.Annotations)
	_, err = clientset.CoreV1().Namespaces().Update(ctx, existing, metav1.UpdateOptions{})
	return err
}

func upsertServiceMonitor(ctx context.Context, dyn dynamic.Interface, desired *unstructured.Unstructured) error {
	existing, err := dyn.Resource(serviceMonitorGVR()).Namespace(desired.GetNamespace()).Get(ctx, desired.GetName(), metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			_, err = dyn.Resource(serviceMonitorGVR()).Namespace(desired.GetNamespace()).Create(ctx, desired, metav1.CreateOptions{})
			return err
		}
		return err
	}
	desired.SetResourceVersion(existing.GetResourceVersion())
	_, err = dyn.Resource(serviceMonitorGVR()).Namespace(desired.GetNamespace()).Update(ctx, desired, metav1.UpdateOptions{})
	return err
}

func deleteServiceMonitorIfManaged(ctx context.Context, dyn dynamic.Interface, namespace, name string) error {
	obj, err := dyn.Resource(serviceMonitorGVR()).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if !isOpsHubManagedKubeStateMetrics(obj.GetLabels(), obj.GetAnnotations()) {
		return nil
	}
	return dyn.Resource(serviceMonitorGVR()).Namespace(namespace).Delete(ctx, name, metav1.DeleteOptions{})
}

func httpProbe(path, port string) *corev1.Probe {
	return &corev1.Probe{
		ProbeHandler:     corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: path, Port: intstr.FromString(port), Scheme: corev1.URISchemeHTTP}},
		PeriodSeconds:    10,
		FailureThreshold: 3,
	}
}

func tcpProbe(port string) *corev1.Probe {
	return &corev1.Probe{
		ProbeHandler:     corev1.ProbeHandler{TCPSocket: &corev1.TCPSocketAction{Port: intstr.FromString(port)}},
		PeriodSeconds:    10,
		FailureThreshold: 3,
	}
}

func kubeStateMetricsDeploymentMessage(status kubeStateMetricsDeploymentInfo) string {
	if !status.Exists {
		return "Deployment 不存在"
	}
	return fmt.Sprintf("Ready %d/%d，镜像 %s", status.ReadyReplicas, status.Replicas, status.Image)
}

func boolQueryMessage(ok bool) string {
	if ok {
		return "可查询"
	}
	return "未查询到数据"
}

func kubeStateMetricsVersionFromImage(image string) string {
	parts := strings.Split(image, ":")
	if len(parts) == 0 {
		return kubeStateMetricsVersionDefault
	}
	version := strings.TrimSpace(parts[len(parts)-1])
	if version == "" || strings.Contains(version, "/") {
		return kubeStateMetricsVersionDefault
	}
	return version
}

func atoi32(value string, fallback int32) int32 {
	parsed, err := strconv.ParseInt(value, 10, 32)
	if err != nil || parsed <= 0 {
		return fallback
	}
	return int32(parsed)
}
