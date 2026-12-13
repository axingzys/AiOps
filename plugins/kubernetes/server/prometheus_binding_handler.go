package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	k8smodel "github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

const (
	errorCodePrometheusNotBound            = "CAPABILITY_MISSING"
	errorCodePrometheusBindInvalid         = "PROMETHEUS_BIND_INVALID"
	errorCodePrometheusUnreachable         = "PROMETHEUS_UNREACHABLE"
	errorCodePrometheusLabelMappingInvalid = "PROMETHEUS_LABEL_MAPPING_INVALID"
	errorCodePrometheusQueryTimeout        = "PROMETHEUS_QUERY_TIMEOUT"
	errorCodePrometheusRangeInvalid        = "PROMETHEUS_RANGE_INVALID"
)

type monitoringAddonConfig struct {
	Prometheus       *prometheusBindingConfig      `json:"prometheus,omitempty"`
	KubeStateMetrics *kubeStateMetricsAddonConfig  `json:"kubeStateMetrics,omitempty"`
	Managed          *managedMonitoringAddonConfig `json:"managed,omitempty"`
}

type prometheusBindingConfig struct {
	Bound                  bool              `json:"bound"`
	Scope                  string            `json:"scope,omitempty"`
	ClusterLabel           string            `json:"clusterLabel,omitempty"`
	ClusterValue           string            `json:"clusterValue,omitempty"`
	AccessMode             string            `json:"accessMode"`
	Namespace              string            `json:"namespace"`
	ServiceName            string            `json:"serviceName"`
	ServicePort            int32             `json:"servicePort"`
	PortName               string            `json:"portName,omitempty"`
	LogicalURL             string            `json:"logicalUrl"`
	ExternalURL            string            `json:"externalUrl,omitempty"`
	HostHeader             string            `json:"hostHeader,omitempty"`
	InsecureSkipTLS        bool              `json:"insecureSkipTls,omitempty"`
	Type                   string            `json:"type,omitempty"`
	Source                 string            `json:"source,omitempty"`
	LabelMapping           map[string]string `json:"labelMapping,omitempty"`
	LastResolvedNodeFilter string            `json:"lastResolvedNodeFilter,omitempty"`
	BoundBy                uint              `json:"boundBy"`
	BoundAt                string            `json:"boundAt"`
	LastTestedAt           string            `json:"lastTestedAt,omitempty"`
}

type prometheusBindRequest struct {
	Scope           string                     `json:"scope"`
	ClusterLabel    string                     `json:"clusterLabel"`
	ClusterValue    string                     `json:"clusterValue"`
	AccessMode      string                     `json:"accessMode"`
	Namespace       string                     `json:"namespace"`
	ServiceName     string                     `json:"serviceName"`
	ServicePort     int32                      `json:"servicePort"`
	PortName        string                     `json:"portName"`
	LogicalURL      string                     `json:"logicalUrl"`
	ExternalURL     string                     `json:"externalUrl"`
	HostHeader      string                     `json:"hostHeader"`
	InsecureSkipTLS bool                       `json:"insecureSkipTls"`
	Type            string                     `json:"type"`
	Source          string                     `json:"source"`
	LabelMapping    map[string]string          `json:"labelMapping"`
	Candidate       *prometheusCandidateStatus `json:"candidate"`
}

type prometheusBindingResponse struct {
	Bound        bool                       `json:"bound"`
	Status       string                     `json:"status"`
	Binding      *prometheusBindingConfig   `json:"binding,omitempty"`
	Probe        *prometheusCandidateStatus `json:"probe,omitempty"`
	Capabilities addonCapabilities          `json:"capabilities"`
	Message      string                     `json:"message,omitempty"`
	UpdatedAt    string                     `json:"updatedAt"`
}

type nodeMonitorHistoryPoint struct {
	Time        string   `json:"time"`
	CpuUsage    *float64 `json:"cpuUsage,omitempty"`
	MemoryUsage *float64 `json:"memoryUsage,omitempty"`
}

type nodeMonitorHistoryResponse struct {
	Supported    bool                           `json:"supported"`
	Configured   bool                           `json:"configured"`
	Status       string                         `json:"status"`
	Metrics      map[string]historyMetricStatus `json:"metrics"`
	NodeName     string                         `json:"nodeName"`
	Range        string                         `json:"range"`
	StepSeconds  int                            `json:"stepSeconds"`
	Start        string                         `json:"start"`
	End          string                         `json:"end"`
	Source       gin.H                          `json:"source"`
	LabelMapping map[string]string              `json:"labelMapping"`
	LabelFilter  string                         `json:"labelFilter"`
	Points       []nodeMonitorHistoryPoint      `json:"points"`
}

type prometheusRangeAPIData struct {
	ResultType string `json:"resultType"`
	Result     []struct {
		Metric map[string]string `json:"metric"`
		Values [][]any           `json:"values"`
	} `json:"result"`
}

type monitorRangeSpec struct {
	Key         string
	Duration    time.Duration
	StepSeconds int
}

func (h *AddonHandler) GetPrometheusBindingStatus(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	binding, err := h.loadPrometheusBinding(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取 Prometheus 绑定配置失败: " + err.Error()})
		return
	}
	if binding == nil || !binding.Bound {
		c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": prometheusBindingResponse{
			Bound:        false,
			Status:       "Unbound",
			Capabilities: addonCapabilities{},
			Message:      "当前集群尚未绑定 Prometheus",
			UpdatedAt:    time.Now().Format(time.RFC3339),
		}})
		return
	}
	resp, err := h.prometheusBindingStatus(c.Request.Context(), clusterID, userID, binding)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "探测 Prometheus 绑定失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": resp})
}

func (h *AddonHandler) GetPrometheusDatasourceStatus(c *gin.Context) {
	h.GetPrometheusBindingStatus(c)
}

func (h *AddonHandler) DetectPrometheusDatasource(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	promStatus := h.detectPrometheusReadOnly(c, clusterID, userID)
	if c.IsAborted() {
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"message": "success",
		"data": gin.H{
			"clusterId":  clusterID,
			"prometheus": promStatus,
			"mode":       addonModeNotConfigured,
			"capabilities": addonCapabilities{
				Realtime: false,
				History:  false,
				Targets:  promStatus.Available && promStatus.Best != nil && promStatus.Best.Capabilities.Targets,
				Grafana:  false,
			},
			"checks": []gin.H{
				{
					"key":     "prometheus",
					"name":    "Prometheus",
					"status":  checkStatus(promStatus.Available),
					"message": firstNonEmpty(promStatus.Message, promStatus.Reason),
				},
			},
			"recommendation": gin.H{
				"mode":   monitoringRecommendationMode(false, promStatus),
				"reason": monitoringRecommendationWithPrometheus(false, promStatus),
			},
		},
	})
}

func (h *AddonHandler) TestPrometheusBinding(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	var req prometheusBindRequest
	if err := c.ShouldBindJSON(&req); err != nil && err.Error() != "EOF" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "请求参数错误: " + err.Error()})
		return
	}
	binding := bindingFromRequest(req, userID)
	if shouldLoadCurrentPrometheusBinding(binding) {
		current, err := h.loadPrometheusBinding(c.Request.Context(), clusterID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取 Prometheus 绑定配置失败: " + err.Error()})
			return
		}
		binding = current
	}
	if binding == nil || !binding.Bound {
		c.JSON(http.StatusConflict, gin.H{"code": http.StatusConflict, "errorCode": errorCodePrometheusNotBound, "message": "当前集群尚未绑定 Prometheus，也未提供待测试候选"})
		return
	}
	resp, err := h.prometheusBindingStatus(c.Request.Context(), clusterID, userID, binding)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "测试 Prometheus 失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": resp})
}

func (h *AddonHandler) TestPrometheusDatasource(c *gin.Context) {
	h.TestPrometheusBinding(c)
}

func (h *AddonHandler) BindPrometheus(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	var req prometheusBindRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "请求参数错误: " + err.Error()})
		return
	}
	binding := bindingFromRequest(req, userID)
	if binding == nil || !binding.Bound {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "errorCode": errorCodePrometheusBindInvalid, "message": "请选择有效的 Prometheus Service 候选"})
		return
	}
	resp, err := h.prometheusBindingStatus(c.Request.Context(), clusterID, userID, binding)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "测试 Prometheus 失败: " + err.Error()})
		return
	}
	if resp.Probe == nil || !resp.Probe.Available {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"code": http.StatusUnprocessableEntity, "errorCode": errorCodePrometheusUnreachable, "message": "Prometheus 候选未通过 ready/buildinfo 检查", "data": resp})
		return
	}
	binding.LastTestedAt = time.Now().Format(time.RFC3339)
	if err := h.persistPrometheusBinding(c.Request.Context(), clusterID, userID, binding, resp.Probe); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "保存 Prometheus 绑定失败: " + err.Error()})
		return
	}
	resp.Binding = binding
	resp.Bound = true
	resp.Status = addonStatusReady
	resp.Message = "Prometheus 已绑定"
	resp.UpdatedAt = time.Now().Format(time.RFC3339)
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": resp})
}

func (h *AddonHandler) BindPrometheusDatasource(c *gin.Context) {
	h.BindPrometheus(c)
}

func (h *AddonHandler) UnbindPrometheus(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	if err := h.persistPrometheusUnbound(c.Request.Context(), clusterID, userID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "解除 Prometheus 绑定失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": prometheusBindingResponse{
		Bound:        false,
		Status:       "Unbound",
		Capabilities: addonCapabilities{},
		Message:      "已解除 Prometheus 绑定，未删除集群内任何资源",
		UpdatedAt:    time.Now().Format(time.RFC3339),
	}})
}

func (h *AddonHandler) UnbindPrometheusDatasource(c *gin.Context) {
	h.UnbindPrometheus(c)
}

func (h *AddonHandler) getNodeMonitorHistoryFromPrometheus(c *gin.Context, clusterID, userID uint, nodeName string) (bool, error) {
	rangeSpec, ok := validateMonitorRange(c)
	if !ok {
		return true, nil
	}
	clientset, err := h.clusterService.GetClientsetForUser(c.Request.Context(), clusterID, userID)
	if err != nil {
		if (&ResourceHandler{clusterService: h.clusterService}).handleGetClientsetError(c, err) {
			return true, nil
		}
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取集群连接失败: " + err.Error()})
		return true, nil
	}
	node, err := clientset.CoreV1().Nodes().Get(c.Request.Context(), nodeName, metav1.GetOptions{})
	if err != nil {
		HandleK8sError(c, err, "节点")
		return true, nil
	}
	binding, candidate, bound, err := h.loadBoundPrometheusCandidate(c.Request.Context(), clusterID)
	if err != nil {
		return true, err
	}
	if !bound {
		writeMonitorCapabilityMissing(c, gin.H{"nodeName": nodeName, "requiredCapability": "prometheus"})
		return true, nil
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 12*time.Second)
	defer cancel()
	labelFilter, labelMapping, err := resolveNodePrometheusLabelFilter(ctx, clientset, candidate, node, binding.LabelMapping)
	if err != nil {
		metricStatus := historyErrorStatus(err)
		if strings.Contains(err.Error(), "匹配 Prometheus") {
			metricStatus.ReasonCode, metricStatus.Message = errorCodePrometheusLabelMappingInvalid, err.Error()
		}
		start, end := monitorQueryWindow(rangeSpec)
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": nodeMonitorHistoryResponse{
			Supported: true, Configured: true, Status: "error", NodeName: nodeName, Range: rangeSpec.Key,
			StepSeconds: rangeSpec.StepSeconds, Start: start.Format(time.RFC3339), End: end.Format(time.RFC3339),
			Metrics: map[string]historyMetricStatus{"cpu": metricStatus, "memory": metricStatus}, Points: []nodeMonitorHistoryPoint{},
		}})
		return true, nil
	}

	start, end := monitorQueryWindow(rangeSpec)
	results := queryHistoryMetrics(ctx, clientset, candidate, map[string]string{
		"cpu":    fmt.Sprintf(`100 * (1 - avg(max by (cpu) (rate(node_cpu_seconds_total{%s,mode="idle"}[5m]))))`, labelFilter),
		"memory": fmt.Sprintf(`100 * (1 - (max(node_memory_MemAvailable_bytes{%s}) / max(node_memory_MemTotal_bytes{%s})))`, labelFilter, labelFilter),
	}, start, end, rangeSpec.StepSeconds)
	status, metricStatuses := historyResultStatus(results)
	points := mergeHistoryPoints(results["cpu"].Values, results["memory"].Values)
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": nodeMonitorHistoryResponse{
		Supported:   true,
		Configured:  true,
		Status:      status,
		Metrics:     metricStatuses,
		NodeName:    nodeName,
		Range:       rangeSpec.Key,
		StepSeconds: rangeSpec.StepSeconds,
		Start:       start.Format(time.RFC3339),
		End:         end.Format(time.RFC3339),
		Source: gin.H{
			"mode":       "prometheus",
			"accessMode": binding.AccessMode,
		},
		LabelMapping: labelMapping,
		LabelFilter:  labelFilter,
		Points:       points,
	}})
	return true, nil
}

func bindingFromRequest(req prometheusBindRequest, userID uint) *prometheusBindingConfig {
	if req.Candidate != nil {
		req.Namespace = firstNonEmpty(req.Namespace, req.Candidate.Namespace)
		req.ServiceName = firstNonEmpty(req.ServiceName, req.Candidate.Service)
		req.ServicePort = req.Candidate.Port
		req.PortName = firstNonEmpty(req.PortName, req.Candidate.PortName)
		req.LogicalURL = firstNonEmpty(req.LogicalURL, req.Candidate.LogicalURL)
		req.ExternalURL = firstNonEmpty(req.ExternalURL, req.Candidate.ExternalURL)
		req.HostHeader = firstNonEmpty(req.HostHeader, req.Candidate.HostHeader)
		req.InsecureSkipTLS = req.InsecureSkipTLS || req.Candidate.InsecureSkipTLS
		req.Type = firstNonEmpty(req.Type, req.Candidate.Type)
		req.Source = firstNonEmpty(req.Source, req.Candidate.Source)
	}
	req.AccessMode = firstNonEmpty(strings.TrimSpace(req.AccessMode), prometheusAccessModeKubeAPI)
	req.Namespace = strings.TrimSpace(req.Namespace)
	req.ServiceName = strings.TrimSpace(req.ServiceName)
	req.ExternalURL = strings.TrimRight(strings.TrimSpace(firstNonEmpty(req.ExternalURL, req.LogicalURL)), "/")
	req.LogicalURL = strings.TrimRight(strings.TrimSpace(req.LogicalURL), "/")
	hostHeader, err := sanitizePrometheusHostHeader(req.HostHeader)
	if err != nil {
		return nil
	}
	logicalURL := strings.TrimSpace(req.LogicalURL)
	switch req.AccessMode {
	case prometheusAccessModeKubeAPI:
		if req.Namespace == "" || req.ServiceName == "" || req.ServicePort <= 0 {
			return nil
		}
	case prometheusAccessModeDirect, prometheusAccessModeIngress:
		if _, err := normalizePrometheusExternalURL(req.ExternalURL); err != nil {
			return nil
		}
		logicalURL = req.ExternalURL
	default:
		return nil
	}
	if logicalURL == "" && req.AccessMode == prometheusAccessModeKubeAPI {
		logicalURL = fmt.Sprintf("http://%s.%s.svc:%d", req.ServiceName, req.Namespace, req.ServicePort)
	}
	return &prometheusBindingConfig{
		Bound:           true,
		Scope:           strings.TrimSpace(req.Scope),
		ClusterLabel:    strings.TrimSpace(req.ClusterLabel),
		ClusterValue:    strings.TrimSpace(req.ClusterValue),
		AccessMode:      req.AccessMode,
		Namespace:       req.Namespace,
		ServiceName:     req.ServiceName,
		ServicePort:     req.ServicePort,
		PortName:        strings.TrimSpace(req.PortName),
		LogicalURL:      logicalURL,
		ExternalURL:     req.ExternalURL,
		HostHeader:      hostHeader,
		InsecureSkipTLS: req.InsecureSkipTLS,
		Type:            strings.TrimSpace(req.Type),
		Source:          strings.TrimSpace(req.Source),
		LabelMapping:    sanitizeLabelMapping(req.LabelMapping),
		BoundBy:         userID,
		BoundAt:         time.Now().Format(time.RFC3339),
		LastTestedAt:    time.Now().Format(time.RFC3339),
	}
}

func shouldLoadCurrentPrometheusBinding(binding *prometheusBindingConfig) bool {
	return binding == nil || !binding.Bound
}

func sanitizeLabelMapping(in map[string]string) map[string]string {
	out := map[string]string{}
	for key, value := range in {
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if key != "" && value != "" && len(key) <= 80 && len(value) <= 120 {
			out[key] = value
		}
	}
	return out
}

func (cfg prometheusBindingConfig) prometheusServiceCandidate() prometheusServiceCandidate {
	return prometheusServiceCandidate{
		Scope:           cfg.Scope,
		ClusterLabel:    cfg.ClusterLabel,
		ClusterValue:    cfg.ClusterValue,
		Namespace:       cfg.Namespace,
		Service:         cfg.ServiceName,
		Port:            cfg.ServicePort,
		PortName:        cfg.PortName,
		AccessMode:      cfg.AccessMode,
		LogicalURL:      cfg.LogicalURL,
		ExternalURL:     cfg.ExternalURL,
		HostHeader:      cfg.HostHeader,
		InsecureSkipTLS: cfg.InsecureSkipTLS,
		Type:            cfg.Type,
		Source:          cfg.Source,
		BaseScore:       50,
	}
}

func (h *AddonHandler) prometheusBindingStatus(ctx context.Context, clusterID, _ uint, binding *prometheusBindingConfig) (prometheusBindingResponse, error) {
	executor, err := h.resolveCapabilityReadOnlyExecutor(ctx, clusterID)
	if err != nil {
		return prometheusBindingResponse{}, err
	}
	clientset := executor.Kubernetes
	if clientset == nil {
		return prometheusBindingResponse{}, errors.New("Prometheus read-only executor Kubernetes client is unavailable")
	}
	return h.probePrometheusBinding(ctx, clientset, binding)
}

func (h *AddonHandler) probePrometheusBinding(ctx context.Context, clientset *kubernetes.Clientset, binding *prometheusBindingConfig) (prometheusBindingResponse, error) {
	candidate := binding.prometheusServiceCandidate()
	if firstNonEmpty(binding.AccessMode, prometheusAccessModeKubeAPI) == prometheusAccessModeKubeAPI {
		if svc, err := clientset.CoreV1().Services(binding.Namespace).Get(ctx, binding.ServiceName, metav1.GetOptions{}); err == nil {
			candidate.EndpointCount = endpointCountForService(ctx, clientset, svc.Namespace, svc.Name)
			candidate.BaseScore = prometheusServiceBaseScore(*svc, candidate.EndpointCount)
			candidate.Type = firstNonEmpty(candidate.Type, prometheusServiceType(*svc))
			candidate.Source = firstNonEmpty(candidate.Source, prometheusServiceSource(*svc))
		} else if k8serrors.IsNotFound(err) {
			return prometheusBindingResponse{
				Bound:        true,
				Status:       addonStatusDegraded,
				Binding:      binding,
				Capabilities: addonCapabilities{},
				Message:      "已绑定的 Prometheus Service 不存在",
				UpdatedAt:    time.Now().Format(time.RFC3339),
			}, nil
		} else {
			return prometheusBindingResponse{}, err
		}
	} else if _, err := normalizePrometheusExternalURL(prometheusCandidateLogicalURL(candidate)); err != nil {
		return prometheusBindingResponse{
			Bound:        true,
			Status:       addonStatusDegraded,
			Binding:      binding,
			Capabilities: addonCapabilities{},
			Message:      err.Error(),
			UpdatedAt:    time.Now().Format(time.RFC3339),
		}, nil
	}
	probe := h.probePrometheusCandidate(ctx, clientset, candidate)
	status := addonStatusDegraded
	if probe.Available {
		status = addonStatusReady
	}
	return prometheusBindingResponse{
		Bound:   true,
		Status:  status,
		Binding: binding,
		Probe:   &probe,
		Capabilities: addonCapabilities{
			Realtime: false,
			History:  probe.Available && (probe.Capabilities.PodCPU || probe.Capabilities.PodMemory || probe.Capabilities.NodeCPU || probe.Capabilities.NodeMemory || probe.Capabilities.ReplicaHistory),
			Targets:  probe.Capabilities.Targets,
			Grafana:  false,
		},
		Message:   firstNonEmpty(probe.Message, "Prometheus 已绑定"),
		UpdatedAt: time.Now().Format(time.RFC3339),
	}, nil
}

func endpointCountForService(ctx context.Context, clientset *kubernetes.Clientset, namespace, serviceName string) int {
	endpoints, err := clientset.CoreV1().Endpoints(namespace).Get(ctx, serviceName, metav1.GetOptions{})
	if err != nil {
		return 0
	}
	count := 0
	for _, subset := range endpoints.Subsets {
		count += len(subset.Addresses)
	}
	return count
}

func (h *AddonHandler) loadPrometheusBinding(ctx context.Context, clusterID uint) (*prometheusBindingConfig, error) {
	cfg, addon, err := h.loadPrometheusDatasourceAddonConfig(ctx, clusterID)
	if err != nil {
		return nil, err
	}
	if addon != nil {
		if cfg.Prometheus == nil || !cfg.Prometheus.Bound {
			return nil, nil
		}
		return cfg.Prometheus, nil
	}
	cfg, _, err = h.loadMonitoringAddonConfig(ctx, clusterID)
	if err != nil {
		return nil, err
	}
	if cfg.Prometheus == nil || !cfg.Prometheus.Bound {
		return nil, nil
	}
	return cfg.Prometheus, nil
}

func (h *AddonHandler) loadPrometheusDatasourceAddonConfig(ctx context.Context, clusterID uint) (monitoringAddonConfig, *k8smodel.ClusterAddon, error) {
	var addon k8smodel.ClusterAddon
	err := h.db.WithContext(ctx).
		Where("cluster_id = ? AND addon_key = ? AND deleted_at IS NULL", clusterID, addonKeyPrometheusDatasource).
		First(&addon).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return monitoringAddonConfig{}, nil, nil
		}
		return monitoringAddonConfig{}, nil, err
	}
	var cfg monitoringAddonConfig
	if strings.TrimSpace(addon.ConfigJSON) != "" {
		if err := json.Unmarshal([]byte(addon.ConfigJSON), &cfg); err != nil {
			return monitoringAddonConfig{}, nil, err
		}
	}
	return cfg, &addon, nil
}

func (h *AddonHandler) loadMonitoringAddonConfig(ctx context.Context, clusterID uint) (monitoringAddonConfig, *k8smodel.ClusterAddon, error) {
	var addon k8smodel.ClusterAddon
	err := h.db.WithContext(ctx).
		Where("cluster_id = ? AND addon_key = ? AND deleted_at IS NULL", clusterID, addonKeyMonitoring).
		First(&addon).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return monitoringAddonConfig{}, nil, nil
		}
		return monitoringAddonConfig{}, nil, err
	}
	var cfg monitoringAddonConfig
	if strings.TrimSpace(addon.ConfigJSON) != "" {
		if err := json.Unmarshal([]byte(addon.ConfigJSON), &cfg); err != nil {
			return monitoringAddonConfig{}, nil, err
		}
	}
	return cfg, &addon, nil
}

func (h *AddonHandler) persistPrometheusBinding(ctx context.Context, clusterID uint, userID uint, binding *prometheusBindingConfig, probe *prometheusCandidateStatus) error {
	cfg, _, err := h.loadPrometheusDatasourceAddonConfig(ctx, clusterID)
	if err != nil {
		return err
	}
	cfg.Prometheus = binding
	configJSON, _ := json.Marshal(cfg)
	summary := addonSummary{
		Prometheus: "bound",
		LogicalURL: binding.LogicalURL,
		Provider:   prometheusBindingProviderSummary(binding),
	}
	if probe != nil {
		summary.TargetsUp = probe.Targets.Up
		summary.TargetsTotal = probe.Targets.Total
	}
	summaryJSON, _ := json.Marshal(summary)
	componentJSON, _ := json.Marshal(map[string]string{"prometheus": "external"})
	resourcesJSON, _ := json.Marshal([]any{})
	now := time.Now()
	namespace := binding.Namespace
	version := "prometheus-binding"
	var existing k8smodel.ClusterAddon
	err = h.db.WithContext(ctx).Where("cluster_id = ? AND addon_key = ?", clusterID, addonKeyPrometheusDatasource).First(&existing).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return h.db.WithContext(ctx).Create(&k8smodel.ClusterAddon{
				ClusterID:             uint64(clusterID),
				AddonKey:              addonKeyPrometheusDatasource,
				DisplayName:           addonNamePrometheusDatasource,
				Mode:                  addonModeBound,
				Status:                addonStatusBound,
				Namespace:             &namespace,
				Version:               &version,
				ComponentVersionsJSON: string(componentJSON),
				ConfigJSON:            string(configJSON),
				SummaryJSON:           string(summaryJSON),
				AppliedResourcesJSON:  string(resourcesJSON),
				LastDetectedAt:        &now,
				InstalledBy:           uint64(userID),
			}).Error
		}
		return err
	}
	return h.db.WithContext(ctx).Model(&existing).Updates(map[string]any{
		"display_name":     addonNamePrometheusDatasource,
		"mode":             addonModeBound,
		"status":           addonStatusBound,
		"namespace":        &namespace,
		"version":          &version,
		"config_json":      string(configJSON),
		"summary_json":     string(summaryJSON),
		"last_detected_at": &now,
		"installed_by":     uint64(userID),
		"updated_at":       now,
	}).Error
}

func prometheusBindingProviderSummary(binding *prometheusBindingConfig) string {
	if binding == nil {
		return ""
	}
	switch firstNonEmpty(binding.AccessMode, prometheusAccessModeKubeAPI) {
	case prometheusAccessModeDirect, prometheusAccessModeIngress:
		return firstNonEmpty(binding.HostHeader, binding.ExternalURL, binding.LogicalURL)
	default:
		return fmt.Sprintf("%s/%s:%d", binding.Namespace, binding.ServiceName, binding.ServicePort)
	}
}

func (h *AddonHandler) persistPrometheusUnbound(ctx context.Context, clusterID uint, userID uint) error {
	cfg, _, err := h.loadPrometheusDatasourceAddonConfig(ctx, clusterID)
	if err != nil {
		return err
	}
	cfg.Prometheus = &prometheusBindingConfig{Bound: false}
	configJSON, _ := json.Marshal(cfg)
	summaryJSON, _ := json.Marshal(addonSummary{Prometheus: "unbound"})
	resourcesJSON, _ := json.Marshal([]any{})
	now := time.Now()
	var existing k8smodel.ClusterAddon
	err = h.db.WithContext(ctx).Where("cluster_id = ? AND addon_key = ?", clusterID, addonKeyPrometheusDatasource).First(&existing).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return h.db.WithContext(ctx).Create(&k8smodel.ClusterAddon{
				ClusterID:             uint64(clusterID),
				AddonKey:              addonKeyPrometheusDatasource,
				DisplayName:           addonNamePrometheusDatasource,
				Mode:                  addonModeNotConfigured,
				Status:                addonStatusUnbound,
				ComponentVersionsJSON: "{}",
				ConfigJSON:            string(configJSON),
				SummaryJSON:           string(summaryJSON),
				AppliedResourcesJSON:  string(resourcesJSON),
				LastDetectedAt:        &now,
				InstalledBy:           uint64(userID),
			}).Error
		}
		return err
	}
	return h.db.WithContext(ctx).Model(&existing).Updates(map[string]any{
		"display_name":     addonNamePrometheusDatasource,
		"mode":             addonModeNotConfigured,
		"status":           addonStatusUnbound,
		"config_json":      string(configJSON),
		"summary_json":     string(summaryJSON),
		"last_detected_at": &now,
		"updated_at":       now,
	}).Error
}

func prometheusRangeSpec(key string) (monitorRangeSpec, bool) {
	switch key {
	case "1h":
		return monitorRangeSpec{Key: "1h", Duration: time.Hour, StepSeconds: 60}, true
	case "24h":
		return monitorRangeSpec{Key: "24h", Duration: 24 * time.Hour, StepSeconds: 300}, true
	case "7d":
		return monitorRangeSpec{Key: "7d", Duration: 7 * 24 * time.Hour, StepSeconds: 1800}, true
	case "15d":
		return monitorRangeSpec{Key: "15d", Duration: 15 * 24 * time.Hour, StepSeconds: 3600}, true
	default:
		return monitorRangeSpec{}, false
	}
}

func resolveNodePrometheusLabelFilter(ctx context.Context, clientset *kubernetes.Clientset, candidate prometheusServiceCandidate, node *corev1.Node, mapping map[string]string) (string, map[string]string, error) {
	internalIP := nodeAddress(node, corev1.NodeInternalIP)
	externalIP := nodeAddress(node, corev1.NodeExternalIP)
	candidates := []struct {
		label string
		op    string
		value string
	}{
		{label: "node", op: "=", value: node.Name},
		{label: "kubernetes_node", op: "=", value: node.Name},
		{label: "nodename", op: "=", value: node.Name},
		{label: "instance", op: "=~", value: regexNodeEndpoint(node.Name)},
	}
	if internalIP != "" {
		candidates = append([]struct {
			label string
			op    string
			value string
		}{{label: "instance", op: "=~", value: regexNodeEndpoint(internalIP)}}, candidates...)
	}
	if externalIP != "" {
		candidates = append(candidates, struct {
			label string
			op    string
			value string
		}{label: "instance", op: "=~", value: regexNodeEndpoint(externalIP)})
	}
	if label := strings.TrimSpace(mapping["nodeCpuLabel"]); label != "" {
		value := node.Name
		if strings.TrimSpace(mapping["nodeCpuValue"]) != "" {
			value = mapping["nodeCpuValue"]
		}
		candidates = append([]struct {
			label string
			op    string
			value string
		}{{label: label, op: "=", value: value}}, candidates...)
	}
	for _, item := range candidates {
		filter := labelMatcher(item.label, item.op, item.value)
		query := fmt.Sprintf(`count({__name__=~"node_cpu_seconds_total|node_memory_MemAvailable_bytes|node_memory_MemTotal_bytes|node_uname_info",%s})`, filter)
		ok, err := prometheusQueryHasData(ctx, clientset, candidate, query)
		if err != nil {
			return "", nil, err
		}
		if ok {
			return filter, map[string]string{
				"nodeCpuLabel": item.label,
				"nodeCpuOp":    item.op,
				"nodeCpuValue": item.value,
			}, nil
		}
	}
	return "", nil, fmt.Errorf("未能根据节点 %s 匹配 Prometheus node-exporter 指标标签", node.Name)
}

func prometheusRangeQuery(ctx context.Context, clientset *kubernetes.Clientset, candidate prometheusServiceCandidate, query string, start, end time.Time, stepSeconds int) (map[int64]float64, error) {
	var data prometheusRangeAPIData
	params := map[string]string{
		"query": query,
		"start": strconv.FormatInt(start.Unix(), 10),
		"end":   strconv.FormatInt(end.Unix(), 10),
		"step":  strconv.Itoa(stepSeconds),
	}
	if err := prometheusProxyAPI(ctx, clientset, candidate, "/api/v1/query_range", params, &data); err != nil {
		return nil, err
	}
	if len(data.Result) > 1 {
		return nil, &prometheusMultipleSeriesError{}
	}
	out := map[int64]float64{}
	for _, series := range data.Result {
		for _, point := range series.Values {
			if len(point) < 2 {
				continue
			}
			ts, ok := prometheusTimestamp(point[0])
			if !ok {
				continue
			}
			value, ok := point[1].(string)
			if !ok {
				continue
			}
			parsed, err := strconv.ParseFloat(value, 64)
			if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) {
				continue
			}
			out[ts] = parsed
		}
	}
	return out, nil
}

func prometheusTimestamp(raw any) (int64, bool) {
	switch value := raw.(type) {
	case float64:
		return int64(value), true
	case int64:
		return value, true
	case json.Number:
		parsed, err := value.Int64()
		return parsed, err == nil
	default:
		return 0, false
	}
}

func mergeHistoryPoints(cpuValues, memoryValues map[int64]float64) []nodeMonitorHistoryPoint {
	keys := map[int64]bool{}
	for ts := range cpuValues {
		keys[ts] = true
	}
	for ts := range memoryValues {
		keys[ts] = true
	}
	timestamps := make([]int64, 0, len(keys))
	for ts := range keys {
		timestamps = append(timestamps, ts)
	}
	sort.Slice(timestamps, func(i, j int) bool { return timestamps[i] < timestamps[j] })
	points := make([]nodeMonitorHistoryPoint, 0, len(timestamps))
	for _, ts := range timestamps {
		point := nodeMonitorHistoryPoint{Time: time.Unix(ts, 0).Format(time.RFC3339)}
		if value, ok := cpuValues[ts]; ok {
			v := roundMetric(value)
			point.CpuUsage = &v
		}
		if value, ok := memoryValues[ts]; ok {
			v := roundMetric(value)
			point.MemoryUsage = &v
		}
		points = append(points, point)
	}
	return points
}

func writePrometheusQueryError(c *gin.Context, err error) {
	status := http.StatusBadGateway
	errorCode := errorCodePrometheusUnreachable
	if errors.Is(err, context.DeadlineExceeded) {
		status = http.StatusGatewayTimeout
		errorCode = errorCodePrometheusQueryTimeout
	}
	c.JSON(status, gin.H{"code": status, "errorCode": errorCode, "message": "Prometheus 查询失败: " + err.Error()})
}

func labelMatcher(label, op, value string) string {
	if op == "=~" {
		return fmt.Sprintf(`%s=~"%s"`, sanitizePrometheusLabelName(label), escapePrometheusLabelValue(value))
	}
	return fmt.Sprintf(`%s="%s"`, sanitizePrometheusLabelName(label), escapePrometheusLabelValue(value))
}

func sanitizePrometheusLabelName(label string) string {
	label = strings.TrimSpace(label)
	valid := regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
	if valid.MatchString(label) {
		return label
	}
	return "instance"
}

func escapePrometheusLabelValue(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, `"`, `\"`)
	value = strings.ReplaceAll(value, "\n", `\n`)
	return value
}

func regexNodeEndpoint(value string) string {
	return regexp.QuoteMeta(value) + `(:[0-9]+)?`
}

func roundMetric(value float64) float64 {
	return math.Round(value*100) / 100
}
