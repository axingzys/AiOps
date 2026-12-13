package server

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

const (
	prometheusProbeTimeout       = 8 * time.Second
	prometheusMaxServiceProbe    = 8
	prometheusOperatorGroup      = "monitoring.coreos.com"
	prometheusOperatorVersion    = "v1"
	prometheusAccessModeKubeAPI  = "kube_api_proxy"
	prometheusAccessModeDirect   = "direct_external"
	prometheusAccessModeIngress  = "ingress_http"
	prometheusCandidateKubeStack = "kube-prometheus-stack"
	prometheusCandidateOperator  = "prometheus-operator"
	prometheusCandidatePlain     = "prometheus"
)

var prometheusMetricChecks = []prometheusMetricCheck{
	{Key: "node_cpu", Name: "node-exporter CPU", Query: `count(node_cpu_seconds_total)`, Capability: "node"},
	{Key: "node_memory_available", Name: "node-exporter MemoryAvailable", Query: `count(node_memory_MemAvailable_bytes)`, Capability: "node"},
	{Key: "node_memory_total", Name: "node-exporter MemoryTotal", Query: `count(node_memory_MemTotal_bytes)`, Capability: "node"},
	{Key: "container_cpu", Name: "容器 CPU", Query: `count(container_cpu_usage_seconds_total)`, Capability: "pod"},
	{Key: "container_memory", Name: "容器内存", Query: `count(container_memory_working_set_bytes)`, Capability: "pod"},
	{Key: "kube_node_info", Name: "kube-state-metrics Node", Query: `count(kube_node_info)`, Capability: "kube_state"},
	{Key: "kube_pod_info", Name: "kube-state-metrics Pod", Query: `count(kube_pod_info)`, Capability: "kube_state"},
	{Key: "volume_stats_used", Name: "存储卷 Used", Query: `count(kubelet_volume_stats_used_bytes)`, Capability: "storage"},
	{Key: "volume_stats_capacity", Name: "存储卷 Capacity", Query: `count(kubelet_volume_stats_capacity_bytes)`, Capability: "storage"},
	{Key: "deployment_ready", Name: "Deployment Ready 副本", Query: `count(kube_deployment_status_replicas_ready)`, Capability: "replica"},
	{Key: "deployment_available", Name: "Deployment Available 副本", Query: `count(kube_deployment_status_replicas_available)`, Capability: "replica"},
	{Key: "deployment_desired", Name: "Deployment 期望副本", Query: `count(kube_deployment_spec_replicas)`, Capability: "replica"},
	{Key: "statefulset_ready", Name: "StatefulSet Ready 副本", Query: `count(kube_statefulset_status_replicas_ready)`, Capability: "replica"},
	{Key: "statefulset_desired", Name: "StatefulSet 期望副本", Query: `count(kube_statefulset_replicas)`, Capability: "replica"},
	{Key: "daemonset_ready", Name: "DaemonSet Ready 副本", Query: `count(kube_daemonset_status_number_ready)`, Capability: "replica"},
	{Key: "daemonset_available", Name: "DaemonSet Available 副本", Query: `count(kube_daemonset_status_number_available)`, Capability: "replica"},
	{Key: "daemonset_desired", Name: "DaemonSet 期望副本", Query: `count(kube_daemonset_status_desired_number_scheduled)`, Capability: "replica"},
}

type prometheusOperatorStatus struct {
	Available          bool     `json:"available"`
	CRDExists          bool     `json:"crdExists"`
	PrometheusCRs      int      `json:"prometheusCRs"`
	ServiceMonitors    int      `json:"serviceMonitors"`
	PodMonitors        int      `json:"podMonitors"`
	PrometheusRules    int      `json:"prometheusRules"`
	Alertmanagers      int      `json:"alertmanagers"`
	Unsupported        bool     `json:"unsupported,omitempty"`
	ForbiddenResources []string `json:"forbiddenResources,omitempty"`
	Message            string   `json:"message,omitempty"`
}

type prometheusCandidateStatus struct {
	Name                  string                          `json:"name"`
	Namespace             string                          `json:"namespace"`
	Service               string                          `json:"service"`
	Port                  int32                           `json:"port"`
	PortName              string                          `json:"portName,omitempty"`
	LogicalURL            string                          `json:"logicalUrl"`
	ExternalURL           string                          `json:"externalUrl,omitempty"`
	HostHeader            string                          `json:"hostHeader,omitempty"`
	InsecureSkipTLS       bool                            `json:"insecureSkipTls,omitempty"`
	Type                  string                          `json:"type"`
	Source                string                          `json:"source"`
	RecommendedAccessMode string                          `json:"recommendedAccessMode"`
	AvailableAccessModes  []string                        `json:"availableAccessModes"`
	Available             bool                            `json:"available"`
	Status                string                          `json:"status"`
	Score                 int                             `json:"score"`
	EndpointCount         int                             `json:"endpointCount"`
	Capabilities          prometheusCandidateCapabilities `json:"capabilities"`
	Targets               prometheusTargetsStatus         `json:"targets"`
	Checks                []prometheusProbeCheck          `json:"checks"`
	MissingMetrics        []string                        `json:"missingMetrics,omitempty"`
	ErrorCode             string                          `json:"errorCode,omitempty"`
	FailureCategory       string                          `json:"failureCategory,omitempty"`
	RecommendedActions    []string                        `json:"recommendedActions,omitempty"`
	Message               string                          `json:"message,omitempty"`
	DetectedAt            string                          `json:"detectedAt"`
}

type prometheusCandidateCapabilities struct {
	Ready            bool `json:"ready"`
	BuildInfo        bool `json:"buildInfo"`
	Query            bool `json:"query"`
	PodCPU           bool `json:"podCPU"`
	PodMemory        bool `json:"podMemory"`
	NodeCPU          bool `json:"nodeCPU"`
	NodeMemory       bool `json:"nodeMemory"`
	ReplicaHistory   bool `json:"replicaHistory"`
	StorageUsed      bool `json:"storageUsed"`
	StorageCapacity  bool `json:"storageCapacity"`
	Targets          bool `json:"targets"`
	NodeMetrics      bool `json:"nodeMetrics"`
	PodMetrics       bool `json:"podMetrics"`
	WorkloadMetrics  bool `json:"workloadMetrics"`
	KubeStateMetrics bool `json:"kubeStateMetrics"`
	StorageMetrics   bool `json:"storageMetrics"`
}

type prometheusTargetsStatus struct {
	Available bool `json:"available"`
	Total     int  `json:"total"`
	Up        int  `json:"up"`
	Down      int  `json:"down"`
}

type prometheusProbeCheck struct {
	Key                string   `json:"key"`
	Name               string   `json:"name"`
	Status             string   `json:"status"`
	Message            string   `json:"message,omitempty"`
	ErrorCode          string   `json:"errorCode,omitempty"`
	FailureCategory    string   `json:"failureCategory,omitempty"`
	RecommendedActions []string `json:"recommendedActions,omitempty"`
}

type prometheusServiceCandidate struct {
	Scope           string
	ClusterLabel    string
	ClusterValue    string
	Namespace       string
	Service         string
	Port            int32
	PortName        string
	AccessMode      string
	LogicalURL      string
	ExternalURL     string
	HostHeader      string
	InsecureSkipTLS bool
	Type            string
	Source          string
	EndpointCount   int
	BaseScore       int
}

type prometheusMetricCheck struct {
	Key        string
	Name       string
	Query      string
	Capability string
}

type prometheusAPIResponse struct {
	Status    string          `json:"status"`
	Data      json.RawMessage `json:"data"`
	ErrorType string          `json:"errorType"`
	Error     string          `json:"error"`
}

type prometheusTargetsAPIData struct {
	ActiveTargets []struct {
		Health string `json:"health"`
	} `json:"activeTargets"`
}

type prometheusQueryAPIData struct {
	ResultType string `json:"resultType"`
	Result     []struct {
		Value []any `json:"value"`
	} `json:"result"`
}

func (h *AddonHandler) detectPrometheusReadOnly(c *gin.Context, clusterID, _ uint) prometheusStatus {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()

	executor, err := h.resolveCapabilityReadOnlyExecutor(ctx, clusterID)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"code": http.StatusServiceUnavailable, "errorCode": "READONLY_EXECUTOR_UNAVAILABLE", "message": "只读观察身份不可用，无法探测 Prometheus"})
		c.Abort()
		return prometheusStatus{}
	}
	clientset := executor.Kubernetes
	if clientset == nil || executor.Dynamic == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"code": http.StatusServiceUnavailable, "errorCode": "READONLY_EXECUTOR_UNAVAILABLE", "message": "只读观察身份客户端不完整，无法探测 Prometheus"})
		c.Abort()
		return prometheusStatus{}
	}

	operator := h.detectPrometheusOperator(ctx, clientset, executor.Dynamic)
	serviceCandidates := h.discoverPrometheusServices(ctx, clientset)
	if len(serviceCandidates) == 0 {
		return prometheusStatus{
			Available: false,
			Status:    "NotFound",
			Reason:    "PROMETHEUS_NOT_FOUND",
			Message:   "未发现可探测的 Prometheus Service",
			Operator:  operator,
		}
	}
	if len(serviceCandidates) > prometheusMaxServiceProbe {
		serviceCandidates = serviceCandidates[:prometheusMaxServiceProbe]
	}

	candidates := make([]prometheusCandidateStatus, 0, len(serviceCandidates))
	for _, candidate := range serviceCandidates {
		candidates = append(candidates, h.probePrometheusCandidate(ctx, clientset, candidate))
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].Score == candidates[j].Score {
			return candidates[i].LogicalURL < candidates[j].LogicalURL
		}
		return candidates[i].Score > candidates[j].Score
	})

	best := candidates[0]
	status := "Degraded"
	available := false
	reason := "PROMETHEUS_NOT_READY"
	message := "已发现 Prometheus 候选，但尚未通过 ready 和核心指标检查"
	if best.Available {
		status = "Ready"
		available = true
		reason = ""
		message = fmt.Sprintf("已发现可复用 Prometheus：%s", best.LogicalURL)
	} else if best.ErrorCode != "" {
		reason = best.ErrorCode
		message = firstNonEmpty(best.Message, message)
	}

	return prometheusStatus{
		Available:  available,
		Status:     status,
		Reason:     reason,
		Message:    message,
		Operator:   operator,
		Candidates: candidates,
		Best:       &best,
	}
}

func (h *AddonHandler) detectPrometheusOperator(ctx context.Context, clientset *kubernetes.Clientset, dyn dynamic.Interface) prometheusOperatorStatus {
	status := prometheusOperatorStatus{Unsupported: true, Message: "未发现 Prometheus Operator API"}
	resources, err := clientset.Discovery().ServerResourcesForGroupVersion(prometheusOperatorGroup + "/" + prometheusOperatorVersion)
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return status
		}
		status.Message = "读取 Prometheus Operator API 失败: " + err.Error()
		return status
	}

	status.Unsupported = false
	status.CRDExists = true
	status.Available = true
	status.Message = "已发现 Prometheus Operator API"
	resourceSet := map[string]bool{}
	for _, resource := range resources.APIResources {
		resourceSet[resource.Name] = true
	}

	if dyn == nil {
		status.Message = "只读观察身份动态客户端不可用"
		return status
	}

	status.PrometheusCRs = countMonitoringResource(ctx, dyn, resourceSet, "prometheuses", &status)
	status.ServiceMonitors = countMonitoringResource(ctx, dyn, resourceSet, "servicemonitors", &status)
	status.PodMonitors = countMonitoringResource(ctx, dyn, resourceSet, "podmonitors", &status)
	status.PrometheusRules = countMonitoringResource(ctx, dyn, resourceSet, "prometheusrules", &status)
	status.Alertmanagers = countMonitoringResource(ctx, dyn, resourceSet, "alertmanagers", &status)
	return status
}

func countMonitoringResource(ctx context.Context, dyn dynamic.Interface, resourceSet map[string]bool, resource string, status *prometheusOperatorStatus) int {
	if !resourceSet[resource] {
		return 0
	}
	list, err := dyn.Resource(schema.GroupVersionResource{
		Group:    prometheusOperatorGroup,
		Version:  prometheusOperatorVersion,
		Resource: resource,
	}).Namespace("").List(ctx, metav1.ListOptions{Limit: 500})
	if err != nil {
		if k8serrors.IsForbidden(err) {
			status.ForbiddenResources = append(status.ForbiddenResources, resource)
			return 0
		}
		return 0
	}
	return len(list.Items)
}

func (h *AddonHandler) discoverPrometheusServices(ctx context.Context, clientset *kubernetes.Clientset) []prometheusServiceCandidate {
	services, err := clientset.CoreV1().Services("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil
	}
	endpointCounts := map[string]int{}
	endpoints, _ := clientset.CoreV1().Endpoints("").List(ctx, metav1.ListOptions{})
	if endpoints != nil {
		for _, endpoint := range endpoints.Items {
			count := 0
			for _, subset := range endpoint.Subsets {
				count += len(subset.Addresses)
			}
			endpointCounts[endpoint.Namespace+"/"+endpoint.Name] = count
		}
	}

	candidates := []prometheusServiceCandidate{}
	seen := map[string]bool{}
	for _, svc := range services.Items {
		if !serviceLooksLikePrometheus(svc) {
			continue
		}
		port, portName, ok := prometheusServicePort(svc)
		if !ok {
			continue
		}
		key := fmt.Sprintf("%s/%s:%d", svc.Namespace, svc.Name, port)
		if seen[key] {
			continue
		}
		seen[key] = true
		candidates = append(candidates, prometheusServiceCandidate{
			Namespace:     svc.Namespace,
			Service:       svc.Name,
			Port:          port,
			PortName:      portName,
			AccessMode:    prometheusAccessModeKubeAPI,
			Type:          prometheusServiceType(svc),
			Source:        prometheusServiceSource(svc),
			EndpointCount: endpointCounts[svc.Namespace+"/"+svc.Name],
			BaseScore:     prometheusServiceBaseScore(svc, endpointCounts[svc.Namespace+"/"+svc.Name]),
		})
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].BaseScore == candidates[j].BaseScore {
			return candidates[i].Namespace+"/"+candidates[i].Service < candidates[j].Namespace+"/"+candidates[j].Service
		}
		return candidates[i].BaseScore > candidates[j].BaseScore
	})
	return candidates
}

func serviceLooksLikePrometheus(svc corev1.Service) bool {
	serviceName := strings.ToLower(svc.Name)
	component := strings.ToLower(svc.Labels["app.kubernetes.io/component"])
	if strings.Contains(serviceName, "operator") || strings.Contains(component, "operator") {
		return false
	}
	text := strings.ToLower(strings.Join([]string{
		svc.Name,
		svc.Namespace,
		svc.Labels["app"],
		svc.Labels["app.kubernetes.io/name"],
		svc.Labels["app.kubernetes.io/instance"],
		svc.Labels["app.kubernetes.io/component"],
		svc.Labels["operator.prometheus.io/name"],
	}, " "))
	if strings.Contains(text, "alertmanager") || strings.Contains(text, "grafana") || strings.Contains(text, "adapter") {
		return false
	}
	return strings.Contains(text, "prometheus")
}

func prometheusServicePort(svc corev1.Service) (int32, string, bool) {
	if len(svc.Spec.Ports) == 0 {
		return 0, "", false
	}
	for _, port := range svc.Spec.Ports {
		if port.Port == 9090 {
			return port.Port, port.Name, true
		}
	}
	for _, port := range svc.Spec.Ports {
		name := strings.ToLower(port.Name)
		if strings.Contains(name, "web") || strings.Contains(name, "http") || strings.Contains(name, "prometheus") {
			return port.Port, port.Name, true
		}
	}
	port := svc.Spec.Ports[0]
	return port.Port, port.Name, true
}

func prometheusServiceType(svc corev1.Service) string {
	text := strings.ToLower(strings.Join([]string{
		svc.Name,
		svc.Labels["app.kubernetes.io/managed-by"],
		svc.Labels["release"],
		svc.Labels["app.kubernetes.io/instance"],
	}, " "))
	if strings.Contains(text, "kube-prometheus") || strings.Contains(text, "prometheus-operator") || strings.Contains(text, "helm") {
		return prometheusCandidateKubeStack
	}
	if svc.Labels["operator.prometheus.io/name"] != "" {
		return prometheusCandidateOperator
	}
	return prometheusCandidatePlain
}

func prometheusServiceSource(svc corev1.Service) string {
	if svc.Labels["app.kubernetes.io/managed-by"] != "" {
		return svc.Labels["app.kubernetes.io/managed-by"]
	}
	if svc.Labels["heritage"] != "" {
		return svc.Labels["heritage"]
	}
	return "service"
}

func prometheusServiceBaseScore(svc corev1.Service, endpointCount int) int {
	score := 10
	if svc.Namespace == "monitoring" {
		score += 8
	}
	if endpointCount > 0 {
		score += 12
	}
	if prometheusServiceType(svc) == prometheusCandidateKubeStack {
		score += 8
	}
	if strings.Contains(strings.ToLower(svc.Name), "operated") {
		score -= 8
	}
	return score
}

func (h *AddonHandler) probePrometheusCandidate(ctx context.Context, clientset *kubernetes.Clientset, candidate prometheusServiceCandidate) prometheusCandidateStatus {
	accessMode := firstNonEmpty(candidate.AccessMode, prometheusAccessModeKubeAPI)
	logicalURL := prometheusCandidateLogicalURL(candidate)
	item := prometheusCandidateStatus{
		Name:                  candidate.Service,
		Namespace:             candidate.Namespace,
		Service:               candidate.Service,
		Port:                  candidate.Port,
		PortName:              candidate.PortName,
		LogicalURL:            logicalURL,
		ExternalURL:           candidate.ExternalURL,
		HostHeader:            candidate.HostHeader,
		InsecureSkipTLS:       candidate.InsecureSkipTLS,
		Type:                  candidate.Type,
		Source:                candidate.Source,
		RecommendedAccessMode: accessMode,
		AvailableAccessModes:  []string{accessMode},
		Status:                "Unknown",
		Score:                 candidate.BaseScore,
		EndpointCount:         candidate.EndpointCount,
		DetectedAt:            time.Now().Format(time.RFC3339),
	}
	if accessMode == prometheusAccessModeKubeAPI && candidate.EndpointCount == 0 {
		item.Status = "Unavailable"
		item.ErrorCode = "PROMETHEUS_MISSING_ENDPOINTS"
		item.FailureCategory = "missing_endpoints"
		item.RecommendedActions = []string{"确认 Prometheus Service selector 是否匹配 Ready Pod", "检查 monitoring 命名空间 Endpoints"}
		item.Message = "Prometheus Service 没有可用 Endpoints"
		item.Checks = append(item.Checks, prometheusProbeCheck{Key: "endpoints", Name: "Endpoints", Status: "warning", Message: item.Message, ErrorCode: item.ErrorCode, FailureCategory: item.FailureCategory, RecommendedActions: item.RecommendedActions})
		return item
	}
	if accessMode == prometheusAccessModeKubeAPI {
		item.Checks = append(item.Checks, prometheusProbeCheck{Key: "endpoints", Name: "Endpoints", Status: "success", Message: fmt.Sprintf("%d 个 Endpoint", candidate.EndpointCount)})
	} else {
		item.Checks = append(item.Checks, prometheusProbeCheck{Key: "endpoint_url", Name: "访问地址", Status: "success", Message: logicalURL})
	}

	if _, err := prometheusProxyRaw(ctx, clientset, candidate, "/-/ready", nil); err != nil {
		code, category, actions := classifyPrometheusProbeError(accessMode, err)
		item.Checks = append(item.Checks, prometheusProbeCheck{Key: "ready", Name: "Prometheus Ready", Status: "warning", Message: err.Error(), ErrorCode: code, FailureCategory: category, RecommendedActions: actions})
		item.ErrorCode = code
		item.FailureCategory = category
		item.RecommendedActions = actions
		item.Message = "Prometheus ready 检查失败: " + err.Error()
	} else {
		item.Capabilities.Ready = true
		item.Score += 20
		item.Checks = append(item.Checks, prometheusProbeCheck{Key: "ready", Name: "Prometheus Ready", Status: "success", Message: "ready"})
	}

	if err := prometheusProxyAPI(ctx, clientset, candidate, "/api/v1/status/buildinfo", nil, nil); err != nil {
		code, category, actions := classifyPrometheusProbeError(accessMode, err)
		item.Checks = append(item.Checks, prometheusProbeCheck{Key: "buildinfo", Name: "BuildInfo", Status: "warning", Message: err.Error(), ErrorCode: code, FailureCategory: category, RecommendedActions: actions})
		if item.ErrorCode == "" {
			item.ErrorCode = code
			item.FailureCategory = category
			item.RecommendedActions = actions
			item.Message = "Prometheus buildinfo 检查失败: " + err.Error()
		}
	} else {
		item.Capabilities.BuildInfo = true
		item.Score += 10
		item.Checks = append(item.Checks, prometheusProbeCheck{Key: "buildinfo", Name: "BuildInfo", Status: "success", Message: "可访问"})
	}

	if targets, err := prometheusTargets(ctx, clientset, candidate); err != nil {
		code, category, actions := classifyPrometheusProbeError(accessMode, err)
		item.Checks = append(item.Checks, prometheusProbeCheck{Key: "targets", Name: "Targets", Status: "warning", Message: err.Error(), ErrorCode: code, FailureCategory: category, RecommendedActions: actions})
	} else {
		item.Targets = targets
		item.Capabilities.Targets = targets.Available
		if targets.Available {
			item.Score += 10
		}
		if targets.Down > 0 {
			item.Score -= minInt(targets.Down, 10)
		}
		item.Checks = append(item.Checks, prometheusProbeCheck{
			Key:     "targets",
			Name:    "Targets",
			Status:  checkStatus(targets.Available),
			Message: fmt.Sprintf("UP %d / TOTAL %d", targets.Up, targets.Total),
		})
	}

	if ok, err := prometheusQueryHasData(ctx, clientset, candidate, "vector(1)"); err != nil || !ok {
		message := "Prometheus 查询接口未返回有效结果"
		if err != nil {
			message = err.Error()
		}
		item.Checks = append(item.Checks, prometheusProbeCheck{Key: "query", Name: "查询接口", Status: "error", Message: message})
		item.Message = message
	} else {
		item.Capabilities.Query = true
		item.Checks = append(item.Checks, prometheusProbeCheck{Key: "query", Name: "查询接口", Status: "success", Message: "可访问"})
	}
	item.probeCoreMetrics(ctx, clientset, candidate)
	item.Available = item.Capabilities.Query
	if item.Available {
		item.Status = "Ready"
		item.Score += 10
		item.Message = "Prometheus 可访问"
		if !item.Capabilities.NodeMetrics || !item.Capabilities.PodMetrics {
			item.Status = "Degraded"
			item.Message = "Prometheus 可访问，部分资源指标在当前集群范围内暂无数据"
		}
	} else if item.Capabilities.BuildInfo {
		item.Status = "Degraded"
	} else {
		item.Status = "Unavailable"
	}
	if item.Score < 0 {
		item.Score = 0
	}
	if item.Score > 100 {
		item.Score = 100
	}
	return item
}

func (item *prometheusCandidateStatus) probeCoreMetrics(ctx context.Context, clientset *kubernetes.Clientset, candidate prometheusServiceCandidate) {
	type result struct {
		ok  bool
		err error
	}
	results := make([]result, len(prometheusMetricChecks))
	var workers sync.WaitGroup
	limit := make(chan struct{}, 4)
	for index, metric := range prometheusMetricChecks {
		workers.Add(1)
		go func(index int, metric prometheusMetricCheck) {
			defer workers.Done()
			select {
			case limit <- struct{}{}:
			case <-ctx.Done():
				results[index].err = ctx.Err()
				return
			}
			defer func() { <-limit }()
			results[index].ok, results[index].err = prometheusQueryHasData(ctx, clientset, candidate, metric.Query)
		}(index, metric)
	}
	workers.Wait()
	hits := map[string]bool{}
	accessMode := firstNonEmpty(candidate.AccessMode, prometheusAccessModeKubeAPI)
	for index, metric := range prometheusMetricChecks {
		ok, err := results[index].ok, results[index].err
		if err != nil {
			code, category, actions := classifyPrometheusProbeError(accessMode, err)
			item.Checks = append(item.Checks, prometheusProbeCheck{Key: metric.Key, Name: metric.Name, Status: "error", Message: err.Error(), ErrorCode: code, FailureCategory: category, RecommendedActions: actions})
			item.MissingMetrics = append(item.MissingMetrics, metric.Key)
			continue
		}
		if !ok {
			item.Checks = append(item.Checks, prometheusProbeCheck{Key: metric.Key, Name: metric.Name, Status: "warning", Message: "当前集群范围内暂无数据", ErrorCode: "PROMETHEUS_METRIC_NO_DATA"})
			item.MissingMetrics = append(item.MissingMetrics, metric.Key)
			continue
		}
		item.Checks = append(item.Checks, prometheusProbeCheck{Key: metric.Key, Name: metric.Name, Status: "success", Message: "可查询"})
		hits[metric.Key] = true
	}
	item.Capabilities.PodCPU = hits["container_cpu"]
	item.Capabilities.PodMemory = hits["container_memory"]
	item.Capabilities.NodeCPU = hits["node_cpu"]
	item.Capabilities.NodeMemory = hits["node_memory_available"] && hits["node_memory_total"]
	item.Capabilities.ReplicaHistory = hits["deployment_ready"] && hits["deployment_available"] && hits["deployment_desired"] || hits["statefulset_ready"] && hits["statefulset_desired"] || hits["daemonset_ready"] && hits["daemonset_available"] && hits["daemonset_desired"]
	item.Capabilities.StorageUsed = hits["volume_stats_used"]
	item.Capabilities.StorageCapacity = hits["volume_stats_capacity"]
	item.Capabilities.NodeMetrics = item.Capabilities.NodeCPU && item.Capabilities.NodeMemory
	item.Capabilities.PodMetrics = item.Capabilities.PodCPU && item.Capabilities.PodMemory
	item.Capabilities.WorkloadMetrics = item.Capabilities.PodMetrics && item.Capabilities.ReplicaHistory
	item.Capabilities.KubeStateMetrics = hits["kube_node_info"] || hits["kube_pod_info"]
	item.Capabilities.StorageMetrics = item.Capabilities.StorageUsed && item.Capabilities.StorageCapacity
	if item.Capabilities.NodeMetrics {
		item.Score += 15
	}
	if item.Capabilities.PodMetrics {
		item.Score += 10
	}
	if item.Capabilities.KubeStateMetrics {
		item.Score += 10
	}
	if item.Capabilities.StorageMetrics {
		item.Score += 10
	}
}

func prometheusTargets(ctx context.Context, clientset *kubernetes.Clientset, candidate prometheusServiceCandidate) (prometheusTargetsStatus, error) {
	var data prometheusTargetsAPIData
	if err := prometheusProxyAPI(ctx, clientset, candidate, "/api/v1/targets", map[string]string{"state": "active"}, &data); err != nil {
		return prometheusTargetsStatus{}, err
	}
	status := prometheusTargetsStatus{Available: true, Total: len(data.ActiveTargets)}
	for _, target := range data.ActiveTargets {
		if strings.EqualFold(target.Health, "up") {
			status.Up++
		} else {
			status.Down++
		}
	}
	if status.Total == 0 {
		status.Available = false
	}
	return status, nil
}

func prometheusQueryHasData(ctx context.Context, clientset *kubernetes.Clientset, candidate prometheusServiceCandidate, query string) (bool, error) {
	var data prometheusQueryAPIData
	if err := prometheusProxyAPI(ctx, clientset, candidate, "/api/v1/query", map[string]string{"query": query}, &data); err != nil {
		return false, err
	}
	if len(data.Result) == 0 || len(data.Result[0].Value) < 2 {
		return false, nil
	}
	value, ok := data.Result[0].Value[1].(string)
	if !ok {
		return false, nil
	}
	floatValue, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return false, nil
	}
	return floatValue > 0, nil
}

func prometheusProxyAPI(ctx context.Context, clientset *kubernetes.Clientset, candidate prometheusServiceCandidate, path string, params map[string]string, out any) error {
	raw, err := prometheusProxyRaw(ctx, clientset, candidate, path, params)
	if err != nil {
		return err
	}
	var resp prometheusAPIResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return fmt.Errorf("解析 Prometheus 响应失败: %w", err)
	}
	if resp.Status != "success" {
		return fmt.Errorf("Prometheus API 返回 %s: %s", firstNonEmpty(resp.ErrorType, "error"), resp.Error)
	}
	if out == nil || len(resp.Data) == 0 {
		return nil
	}
	if err := json.Unmarshal(resp.Data, out); err != nil {
		return fmt.Errorf("解析 Prometheus data 失败: %w", err)
	}
	return nil
}

func prometheusProxyRaw(ctx context.Context, clientset *kubernetes.Clientset, candidate prometheusServiceCandidate, path string, params map[string]string) ([]byte, error) {
	if query, ok := params["query"]; ok {
		scoped, err := scopePrometheusQuery(candidate, query)
		if err != nil {
			return nil, err
		}
		copyParams := make(map[string]string, len(params))
		for key, value := range params {
			copyParams[key] = value
		}
		copyParams["query"] = scoped
		params = copyParams
	}
	if mode := firstNonEmpty(candidate.AccessMode, prometheusAccessModeKubeAPI); mode != prometheusAccessModeKubeAPI {
		return prometheusDirectRaw(ctx, candidate, path, params)
	}
	name := candidate.Service
	if candidate.PortName != "" {
		name += ":" + candidate.PortName
	} else if candidate.Port > 0 {
		name += ":" + strconv.Itoa(int(candidate.Port))
	}
	req := clientset.CoreV1().RESTClient().Get().
		Namespace(candidate.Namespace).
		Resource("services").
		Name(name).
		SubResource("proxy").
		Timeout(prometheusProbeTimeout)
	for _, segment := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		if segment != "" {
			req = req.Suffix(segment)
		}
	}
	for key, value := range params {
		req = req.Param(key, value)
	}
	return req.Do(ctx).Raw()
}

func prometheusDirectRaw(ctx context.Context, candidate prometheusServiceCandidate, path string, params map[string]string) ([]byte, error) {
	base, err := normalizePrometheusExternalURL(prometheusCandidateLogicalURL(candidate))
	if err != nil {
		return nil, err
	}
	relative := strings.TrimLeft(path, "/")
	target := strings.TrimRight(base.String(), "/")
	if relative != "" {
		target += "/" + relative
	}
	parsed, err := url.Parse(target)
	if err != nil {
		return nil, fmt.Errorf("Prometheus URL 解析失败: %w", err)
	}
	query := parsed.Query()
	for key, value := range params {
		query.Set(key, value)
	}
	parsed.RawQuery = query.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, err
	}
	if candidate.HostHeader != "" {
		req.Host = candidate.HostHeader
	}
	req.Header.Set("User-Agent", "OpsHub-Prometheus-Probe/1.0")
	client := &http.Client{
		Timeout: prometheusProbeTimeout,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: candidate.InsecureSkipTLS}, //nolint:gosec -- user-controlled troubleshooting option, disabled by default.
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return http.ErrUseLastResponse
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if readErr != nil {
		return nil, readErr
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(body))
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return nil, fmt.Errorf("Prometheus HTTP %d: %s", resp.StatusCode, msg)
	}
	return body, nil
}

func prometheusCandidateLogicalURL(candidate prometheusServiceCandidate) string {
	if candidate.ExternalURL != "" {
		return strings.TrimRight(candidate.ExternalURL, "/")
	}
	if candidate.LogicalURL != "" {
		return strings.TrimRight(candidate.LogicalURL, "/")
	}
	if candidate.Service != "" && candidate.Namespace != "" && candidate.Port > 0 {
		return fmt.Sprintf("http://%s.%s.svc:%d", candidate.Service, candidate.Namespace, candidate.Port)
	}
	return ""
}

func normalizePrometheusExternalURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, fmt.Errorf("Prometheus URL 不能为空")
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return nil, fmt.Errorf("Prometheus URL 格式不正确")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, fmt.Errorf("Prometheus URL 仅支持 http / https")
	}
	if parsed.User != nil {
		return nil, fmt.Errorf("Prometheus URL 不允许携带用户名、密码或 token")
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return nil, fmt.Errorf("Prometheus URL 不允许使用 localhost")
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
			return nil, fmt.Errorf("Prometheus URL 不允许使用本机、链路本地或未指定地址")
		}
		if ip4 := ip.To4(); ip4 != nil && ip4[0] == 169 && ip4[1] == 254 {
			return nil, fmt.Errorf("Prometheus URL 不允许访问云元数据地址")
		}
	}
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed, nil
}

func sanitizePrometheusHostHeader(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", nil
	}
	if len(value) > 255 || strings.ContainsAny(value, "\r\n/\\") {
		return "", fmt.Errorf("Host Header 格式不正确")
	}
	return value, nil
}

func classifyPrometheusProbeError(accessMode string, err error) (string, string, []string) {
	var scopeErr *prometheusScopeError
	if errors.As(err, &scopeErr) {
		return scopeErr.Code, "scope", []string{scopeErr.Message}
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "context deadline exceeded") || strings.Contains(msg, "client.timeout") || strings.Contains(msg, "timeout") {
		if accessMode == prometheusAccessModeKubeAPI {
			return "PROMETHEUS_API_PROXY_TIMEOUT", "api_proxy_timeout", []string{
				"Service 有 Endpoints 但 API Server Proxy 超时，优先检查 monitoring 命名空间 NetworkPolicy。",
				"允许控制面、节点、Pod/Service CIDR 访问 Prometheus 9090，或改用外部 URL / Ingress 绑定。",
			}
		}
		return "PROMETHEUS_DIRECT_TIMEOUT", "direct_url_timeout", []string{"确认 OpsHub 后端所在网络可以访问该 Prometheus URL。"}
	}
	if strings.Contains(msg, "connection refused") {
		return "PROMETHEUS_CONNECTION_REFUSED", "connection_refused", []string{"确认 Prometheus URL、端口和 Ingress 后端配置。"}
	}
	if strings.Contains(msg, "no such host") || strings.Contains(msg, "server misbehaving") {
		return "PROMETHEUS_DNS_FAILED", "dns_failed", []string{"确认域名可由 OpsHub 后端解析；集群内 *.svc 地址不能直接用于外部 URL 模式。"}
	}
	if strings.Contains(msg, "tls") || strings.Contains(msg, "certificate") {
		return "PROMETHEUS_TLS_FAILED", "tls_failed", []string{"确认证书链和域名匹配；临时排障可开启跳过 TLS 校验。"}
	}
	if strings.Contains(msg, "403") || strings.Contains(msg, "401") {
		return "PROMETHEUS_AUTH_REQUIRED", "auth_required", []string{"当前版本不保存 Prometheus 凭据，请使用无认证内网地址或后续接入凭据托管。"}
	}
	return "PROMETHEUS_PROBE_FAILED", "probe_failed", []string{"查看具体错误后修复 Prometheus 访问路径。"}
}

func monitoringRecommendationMode(metricsAvailable bool, promStatus prometheusStatus) string {
	if promStatus.Available {
		return "reuse_prometheus_detected"
	}
	if metricsAvailable {
		return addonModeRealtime
	}
	return addonModeNotConfigured
}

func monitoringRecommendationWithPrometheus(metricsAvailable bool, promStatus prometheusStatus) string {
	if promStatus.Available && promStatus.Best != nil {
		return fmt.Sprintf("已发现可复用 Prometheus：%s；可直接绑定为历史趋势和存储用量数据源", promStatus.Best.LogicalURL)
	}
	if len(promStatus.Candidates) > 0 {
		return "已发现 Prometheus 候选，但 readiness 或核心指标不完整；请查看探测详情，必要时修复 NetworkPolicy 或改用外部 URL 绑定"
	}
	if metricsAvailable {
		return "已启用 Metrics API 实时指标；未发现可复用 Prometheus"
	}
	return "未检测到可用 Metrics API 和 Prometheus；可先安装 metrics-server 启用实时指标"
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
