package server

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/kubernetes"
	metricsv1beta1 "k8s.io/metrics/pkg/apis/metrics/v1beta1"
)

const (
	errorCodePrometheusMetricMissing = "PROMETHEUS_METRIC_MISSING"
	errorCodeWorkloadKindUnsupported = "WORKLOAD_KIND_UNSUPPORTED"
	errorCodeWorkloadPodSetTooLarge  = "WORKLOAD_POD_SET_TOO_LARGE"
	workloadMonitorPodLimit          = 200
)

type podContainerMonitorItem struct {
	Name               string               `json:"name"`
	Type               string               `json:"type"`
	Image              string               `json:"image"`
	Ready              bool                 `json:"ready"`
	RestartCount       int32                `json:"restartCount"`
	CPUUsedMilli       *int64               `json:"cpuUsedMilli"`
	MemoryUsedBytes    *int64               `json:"memoryUsedBytes"`
	CPURequestMilli    int64                `json:"cpuRequestMilli"`
	MemoryRequestBytes int64                `json:"memoryRequestBytes"`
	CPULimitMilli      int64                `json:"cpuLimitMilli"`
	MemoryLimitBytes   int64                `json:"memoryLimitBytes"`
	MetricsStatus      monitorMetricsStatus `json:"metricsStatus"`
}

type monitorHistoryPoint struct {
	Time              string   `json:"time"`
	CPUUsedMilli      *float64 `json:"cpuUsedMilli,omitempty"`
	MemoryUsedBytes   *float64 `json:"memoryUsedBytes,omitempty"`
	ReadyReplicas     *float64 `json:"readyReplicas,omitempty"`
	AvailableReplicas *float64 `json:"availableReplicas,omitempty"`
	DesiredReplicas   *float64 `json:"desiredReplicas,omitempty"`
}

func (h *AddonHandler) GetPodMonitorOverview(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	namespace := strings.TrimSpace(c.Param("namespace"))
	podName := strings.TrimSpace(c.Param("podName"))
	if namespace == "" || podName == "" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "命名空间和 Pod 名称不能为空"})
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}

	clientset, err := h.clusterService.GetClientsetForUser(c.Request.Context(), clusterID, userID)
	if err != nil {
		if (&ResourceHandler{clusterService: h.clusterService}).handleGetClientsetError(c, err) {
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取集群连接失败: " + err.Error()})
		return
	}
	pod, err := clientset.CoreV1().Pods(namespace).Get(c.Request.Context(), podName, metav1.GetOptions{})
	if err != nil {
		HandleK8sError(c, err, "Pod")
		return
	}

	now := time.Now()
	var podMetrics *metricsv1beta1.PodMetrics
	metricsStatus := newMonitorMetricsStatus("no_sample", "METRICS_SAMPLE_MISSING", "等待资源指标采集", now)
	metricsCtx, cancelMetrics := context.WithTimeout(c.Request.Context(), 8*time.Second)
	defer cancelMetrics()
	metricsClient, metricsErr := h.clusterService.GetMetricsClientsetForUser(metricsCtx, clusterID, userID)
	if metricsErr == nil {
		podMetrics, metricsErr = metricsClient.MetricsV1beta1().PodMetricses(namespace).Get(metricsCtx, podName, metav1.GetOptions{})
	}
	now = time.Now()
	metricsStatus.FetchedAt = now.Format(time.RFC3339)
	if metricsErr != nil {
		metricsStatus = monitorMetricsQueryError(metricsCtx, metricsClient, metricsErr, now)
	}
	binding, _ := h.loadPrometheusBinding(c.Request.Context(), clusterID)
	prometheusAvailable := binding != nil && binding.Bound

	containers, metricsStatus := podMonitorContainers(pod, podMetrics, metricsStatus, now)
	cpuUsedMilli, memoryUsedBytes, cpuRequestMilli, memoryRequestBytes, cpuLimitMilli, memoryLimitBytes := podMonitorResourceTotals(containers)
	cpuRequestPercent, cpuLimitPercent := podMonitorPercentages(containers, true, cpuUsedMilli, cpuRequestMilli, cpuLimitMilli)
	memoryRequestPercent, memoryLimitPercent := podMonitorPercentages(containers, false, memoryUsedBytes, memoryRequestBytes, memoryLimitBytes)

	data := gin.H{
		"monitoring": h.monitoringConfigurationSummary(c.Request.Context(), clusterID, userID, "pod"),
		"pod": gin.H{
			"namespace": namespace,
			"name":      pod.Name,
			"uid":       string(pod.UID),
			"phase":     string(pod.Status.Phase),
			"ready":     podReady(*pod),
			"nodeName":  pod.Spec.NodeName,
			"podIP":     pod.Status.PodIP,
			"hostIP":    pod.Status.HostIP,
			"qosClass":  string(pod.Status.QOSClass),
			"ownerKind": podOwnerKind(pod),
			"ownerName": podOwnerName(pod),
			"createdAt": pod.CreationTimestamp.Format(time.RFC3339),
		},
		"source": gin.H{
			"mode":                 addonModeRealtime,
			"metricsApiAvailable":  monitorMetricsReadable(metricsStatus),
			"metricsStatus":        metricsStatus,
			"prometheusAvailable":  prometheusAvailable,
			"prometheusConfigured": prometheusAvailable,
			"collectedAt":          metricsStatus.SampledAt,
			"containerScope":       "regular_containers",
		},
		"capabilities": gin.H{
			"realtime":         monitorMetricsReadable(metricsStatus),
			"history":          prometheusAvailable,
			"containerHistory": prometheusAvailable,
			"events":           true,
		},
		"cpu": gin.H{
			"usedMilli":      cpuUsedMilli,
			"requestMilli":   cpuRequestMilli,
			"limitMilli":     cpuLimitMilli,
			"requestPercent": cpuRequestPercent,
			"limitPercent":   cpuLimitPercent,
			"usagePercent":   firstMonitorPercent(cpuRequestPercent, cpuLimitPercent),
		},
		"memory": gin.H{
			"usedBytes":      memoryUsedBytes,
			"requestBytes":   memoryRequestBytes,
			"limitBytes":     memoryLimitBytes,
			"requestPercent": memoryRequestPercent,
			"limitPercent":   memoryLimitPercent,
			"usagePercent":   firstMonitorPercent(memoryRequestPercent, memoryLimitPercent),
		},
		"restarts":   podRestartCount(pod),
		"containers": containers,
		"conditions": podConditions(pod),
	}
	if includeMonitorDetails(c) {
		data["events"] = h.listObjectEvents(c.Request.Context(), clientset, namespace, "Pod", podName)
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": data})
}

func (h *AddonHandler) GetPodMonitorHistory(c *gin.Context) {
	h.getPodMonitorHistory(c, "")
}

func (h *AddonHandler) GetPodContainerMonitorHistory(c *gin.Context) {
	h.getPodMonitorHistory(c, strings.TrimSpace(c.Param("containerName")))
}

func (h *AddonHandler) getPodMonitorHistory(c *gin.Context, containerName string) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	namespace := strings.TrimSpace(c.Param("namespace"))
	podName := strings.TrimSpace(c.Param("podName"))
	if namespace == "" || podName == "" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "命名空间和 Pod 名称不能为空"})
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}

	rangeSpec, ok := validateMonitorRange(c)
	if !ok {
		return
	}
	clientset, err := h.clusterService.GetClientsetForUser(c.Request.Context(), clusterID, userID)
	if err != nil {
		if (&ResourceHandler{clusterService: h.clusterService}).handleGetClientsetError(c, err) {
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取集群连接失败: " + err.Error()})
		return
	}
	pod, err := clientset.CoreV1().Pods(namespace).Get(c.Request.Context(), podName, metav1.GetOptions{})
	if err != nil {
		HandleK8sError(c, err, "Pod")
		return
	}
	if containerName != "" && !podHasContainer(pod, containerName) {
		c.JSON(http.StatusNotFound, gin.H{"code": http.StatusNotFound, "message": "容器不存在"})
		return
	}

	binding, candidate, bound, err := h.loadBoundPrometheusCandidate(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取 Prometheus 绑定配置失败: " + err.Error()})
		return
	}
	if !bound {
		writeMonitorCapabilityMissing(c, gin.H{"namespace": namespace, "podName": podName, "requiredCapability": "prometheus", "currentMode": addonModeRealtime})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 12*time.Second)
	defer cancel()
	filter := fmt.Sprintf(`namespace="%s",pod="%s",container!="",container!="POD"`, escapePrometheusLabelValue(namespace), escapePrometheusLabelValue(podName))
	if containerName != "" {
		filter = fmt.Sprintf(`namespace="%s",pod="%s",container="%s"`, escapePrometheusLabelValue(namespace), escapePrometheusLabelValue(podName), escapePrometheusLabelValue(containerName))
	}
	start, end := monitorQueryWindow(rangeSpec)
	if pod.CreationTimestamp.Time.After(start) {
		start = pod.CreationTimestamp.Time
	}
	results := queryHistoryMetrics(ctx, clientset, candidate, map[string]string{
		"cpu":    fmt.Sprintf(`sum(max by (namespace,pod,container) (rate(container_cpu_usage_seconds_total{%s}[5m]))) * 1000`, filter),
		"memory": fmt.Sprintf(`sum(max by (namespace,pod,container) (container_memory_working_set_bytes{%s}))`, filter),
	}, start, end, rangeSpec.StepSeconds)
	status, metricStatuses := historyResultStatus(results)
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": gin.H{
		"supported":     true,
		"configured":    true,
		"status":        status,
		"metrics":       metricStatuses,
		"uid":           string(pod.UID),
		"identityMode":  "name_time_bounded",
		"namespace":     namespace,
		"podName":       podName,
		"containerName": containerName,
		"range":         rangeSpec.Key,
		"stepSeconds":   rangeSpec.StepSeconds,
		"start":         start.Format(time.RFC3339),
		"end":           end.Format(time.RFC3339),
		"source": gin.H{
			"mode":       "prometheus",
			"accessMode": binding.AccessMode,
		},
		"points": mergeMonitorHistoryPoints(results["cpu"].Values, results["memory"].Values, nil, nil, nil),
	}})
}

func (h *AddonHandler) GetWorkloadMonitorOverview(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	namespace := strings.TrimSpace(c.Param("namespace"))
	kind := normalizeWorkloadKind(c.Param("kind"))
	name := strings.TrimSpace(c.Param("name"))
	if namespace == "" || kind == "" || name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "命名空间、工作负载类型和名称不能为空"})
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	clientset, err := h.clusterService.GetClientsetForUser(c.Request.Context(), clusterID, userID)
	if err != nil {
		if (&ResourceHandler{clusterService: h.clusterService}).handleGetClientsetError(c, err) {
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取集群连接失败: " + err.Error()})
		return
	}
	snapshot, selector, err := h.workloadMonitorSnapshot(c.Request.Context(), clientset, namespace, kind, name)
	if err != nil {
		writeWorkloadMonitorError(c, err, kind)
		return
	}
	pods, err := clientset.CoreV1().Pods(namespace).List(c.Request.Context(), metav1.ListOptions{LabelSelector: selector.String()})
	if err != nil {
		HandleK8sError(c, err, "Pod")
		return
	}

	podMetrics := map[string]metricsv1beta1.PodMetrics{}
	now := time.Now()
	metricsStatus := newMonitorMetricsStatus("no_sample", "METRICS_SAMPLE_MISSING", "等待资源指标采集", now)
	metricsCtx, cancelMetrics := context.WithTimeout(c.Request.Context(), 8*time.Second)
	defer cancelMetrics()
	metricsClient, metricsErr := h.clusterService.GetMetricsClientsetForUser(metricsCtx, clusterID, userID)
	if metricsErr == nil {
		var metricsList *metricsv1beta1.PodMetricsList
		metricsList, metricsErr = metricsClient.MetricsV1beta1().PodMetricses(namespace).List(metricsCtx, metav1.ListOptions{LabelSelector: selector.String()})
		if metricsErr == nil {
			for _, item := range metricsList.Items {
				podMetrics[item.Name] = item
			}
		}
	}
	now = time.Now()
	metricsStatus.FetchedAt = now.Format(time.RFC3339)
	if metricsErr != nil {
		metricsStatus = monitorMetricsQueryError(metricsCtx, metricsClient, metricsErr, now)
	}
	podOverview, metricsStatus := workloadPodOverview(pods, podMetrics, metricsStatus, now)
	binding, _ := h.loadPrometheusBinding(c.Request.Context(), clusterID)
	prometheusAvailable := binding != nil && binding.Bound

	data := gin.H{
		"workload":   snapshot,
		"monitoring": h.monitoringConfigurationSummary(c.Request.Context(), clusterID, userID, "workload"),
		"source": gin.H{
			"mode":                 addonModeRealtime,
			"metricsApiAvailable":  monitorMetricsReadable(metricsStatus),
			"metricsStatus":        metricsStatus,
			"prometheusAvailable":  prometheusAvailable,
			"prometheusConfigured": prometheusAvailable,
			"collectedAt":          metricsStatus.SampledAt,
			"containerScope":       "regular_containers",
		},
		"capabilities": gin.H{
			"realtime":       monitorMetricsReadable(metricsStatus),
			"history":        prometheusAvailable,
			"replicaHistory": prometheusAvailable,
			"events":         true,
		},
		"pods": podOverview,
	}
	if includeMonitorDetails(c) {
		data["events"] = h.listObjectEvents(c.Request.Context(), clientset, namespace, kind, name)
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": data})
}

func (h *AddonHandler) GetWorkloadMonitorHistory(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	namespace := strings.TrimSpace(c.Param("namespace"))
	kind := normalizeWorkloadKind(c.Param("kind"))
	name := strings.TrimSpace(c.Param("name"))
	if namespace == "" || kind == "" || name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "命名空间、工作负载类型和名称不能为空"})
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}

	rangeSpec, ok := validateMonitorRange(c)
	if !ok {
		return
	}
	clientset, err := h.clusterService.GetClientsetForUser(c.Request.Context(), clusterID, userID)
	if err != nil {
		if (&ResourceHandler{clusterService: h.clusterService}).handleGetClientsetError(c, err) {
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取集群连接失败: " + err.Error()})
		return
	}
	snapshot, selector, err := h.workloadMonitorSnapshot(c.Request.Context(), clientset, namespace, kind, name)
	if err != nil {
		writeWorkloadMonitorError(c, err, kind)
		return
	}
	pods, err := clientset.CoreV1().Pods(namespace).List(c.Request.Context(), metav1.ListOptions{LabelSelector: selector.String()})
	if err != nil {
		HandleK8sError(c, err, "Pod")
		return
	}
	if len(pods.Items) > workloadMonitorPodLimit {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"code": http.StatusUnprocessableEntity, "errorCode": errorCodeWorkloadPodSetTooLarge, "message": fmt.Sprintf("工作负载 Pod 数量 %d 超过查询保护上限 %d", len(pods.Items), workloadMonitorPodLimit)})
		return
	}

	binding, candidate, bound, err := h.loadBoundPrometheusCandidate(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取 Prometheus 绑定配置失败: " + err.Error()})
		return
	}
	if !bound {
		writeMonitorCapabilityMissing(c, gin.H{"namespace": namespace, "kind": kind, "name": name, "requiredCapability": "prometheus", "currentMode": addonModeRealtime})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 12*time.Second)
	defer cancel()
	start, end := monitorQueryWindow(rangeSpec)
	if created, ok := snapshot["createdAt"].(string); ok {
		if createdAt, parseErr := time.Parse(time.RFC3339, created); parseErr == nil && createdAt.After(start) {
			start = createdAt
		}
	}
	podRegex := podNameRegex(pods.Items)
	queries := workloadReplicaHistoryQueries(namespace, kind, name)
	queries["cpu"], queries["memory"] = "", ""
	if podRegex != "" {
		filter := fmt.Sprintf(`namespace="%s",pod=~"%s",container!="",container!="POD"`, escapePrometheusLabelValue(namespace), escapePrometheusLabelValue(podRegex))
		queries["cpu"] = fmt.Sprintf(`sum(max by (namespace,pod,container) (rate(container_cpu_usage_seconds_total{%s}[5m]))) * 1000`, filter)
		queries["memory"] = fmt.Sprintf(`sum(max by (namespace,pod,container) (container_memory_working_set_bytes{%s}))`, filter)
	}
	results := queryHistoryMetrics(ctx, clientset, candidate, queries, start, end, rangeSpec.StepSeconds)
	status, metricStatuses := historyResultStatus(results)
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": gin.H{
		"supported":        true,
		"configured":       true,
		"status":           status,
		"metrics":          metricStatuses,
		"aggregationScope": "current_pods",
		"identityMode":     "name_time_bounded",
		"message":          "CPU、内存仅为当前 Pod 集合的历史合计，不包含已删除的 Pod；同名重建的完整身份关联尚不支持",
		"namespace":        namespace,
		"kind":             kind,
		"name":             name,
		"range":            rangeSpec.Key,
		"stepSeconds":      rangeSpec.StepSeconds,
		"start":            start.Format(time.RFC3339),
		"end":              end.Format(time.RFC3339),
		"source": gin.H{
			"mode":       "prometheus",
			"accessMode": binding.AccessMode,
		},
		"podCount": len(pods.Items),
		"points":   mergeMonitorHistoryPoints(results["cpu"].Values, results["memory"].Values, results["readyReplicas"].Values, results["availableReplicas"].Values, results["desiredReplicas"].Values),
	}})
}

func workloadReplicaHistoryQueries(namespace, kind, name string) map[string]string {
	ns := escapePrometheusLabelValue(namespace)
	resourceName := escapePrometheusLabelValue(name)
	queries := map[string]string{}
	switch kind {
	case "Deployment":
		queries["readyReplicas"] = fmt.Sprintf(`max(kube_deployment_status_replicas_ready{namespace="%s",deployment="%s"})`, ns, resourceName)
		queries["availableReplicas"] = fmt.Sprintf(`max(kube_deployment_status_replicas_available{namespace="%s",deployment="%s"})`, ns, resourceName)
		queries["desiredReplicas"] = fmt.Sprintf(`max(kube_deployment_spec_replicas{namespace="%s",deployment="%s"})`, ns, resourceName)
	case "StatefulSet":
		queries["readyReplicas"] = fmt.Sprintf(`max(kube_statefulset_status_replicas_ready{namespace="%s",statefulset="%s"})`, ns, resourceName)
		queries["availableReplicas"] = fmt.Sprintf(`max(kube_statefulset_status_replicas_ready{namespace="%s",statefulset="%s"})`, ns, resourceName)
		queries["desiredReplicas"] = fmt.Sprintf(`max(kube_statefulset_replicas{namespace="%s",statefulset="%s"})`, ns, resourceName)
	case "DaemonSet":
		queries["readyReplicas"] = fmt.Sprintf(`max(kube_daemonset_status_number_ready{namespace="%s",daemonset="%s"})`, ns, resourceName)
		queries["availableReplicas"] = fmt.Sprintf(`max(kube_daemonset_status_number_available{namespace="%s",daemonset="%s"})`, ns, resourceName)
		queries["desiredReplicas"] = fmt.Sprintf(`max(kube_daemonset_status_desired_number_scheduled{namespace="%s",daemonset="%s"})`, ns, resourceName)
	default:
		return queries
	}
	return queries
}

func (h *AddonHandler) workloadMonitorSnapshot(ctx context.Context, clientset *kubernetes.Clientset, namespace, kind, name string) (gin.H, labels.Selector, error) {
	switch kind {
	case "Deployment":
		obj, err := clientset.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return nil, nil, err
		}
		replicas := int32(0)
		if obj.Spec.Replicas != nil {
			replicas = *obj.Spec.Replicas
		}
		return gin.H{
			"namespace":         namespace,
			"kind":              kind,
			"name":              name,
			"desiredReplicas":   replicas,
			"uid":               string(obj.UID),
			"readyReplicas":     obj.Status.ReadyReplicas,
			"availableReplicas": obj.Status.AvailableReplicas,
			"updatedReplicas":   obj.Status.UpdatedReplicas,
			"createdAt":         obj.CreationTimestamp.Format(time.RFC3339),
		}, labelsSelector(obj.Spec.Selector), nil
	case "StatefulSet":
		obj, err := clientset.AppsV1().StatefulSets(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return nil, nil, err
		}
		replicas := int32(0)
		if obj.Spec.Replicas != nil {
			replicas = *obj.Spec.Replicas
		}
		return gin.H{
			"namespace":         namespace,
			"kind":              kind,
			"name":              name,
			"desiredReplicas":   replicas,
			"uid":               string(obj.UID),
			"readyReplicas":     obj.Status.ReadyReplicas,
			"availableReplicas": obj.Status.AvailableReplicas,
			"updatedReplicas":   obj.Status.UpdatedReplicas,
			"createdAt":         obj.CreationTimestamp.Format(time.RFC3339),
		}, labelsSelector(obj.Spec.Selector), nil
	case "DaemonSet":
		obj, err := clientset.AppsV1().DaemonSets(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return nil, nil, err
		}
		return gin.H{
			"namespace":         namespace,
			"kind":              kind,
			"name":              name,
			"desiredReplicas":   obj.Status.DesiredNumberScheduled,
			"uid":               string(obj.UID),
			"readyReplicas":     obj.Status.NumberReady,
			"availableReplicas": obj.Status.NumberAvailable,
			"updatedReplicas":   obj.Status.UpdatedNumberScheduled,
			"createdAt":         obj.CreationTimestamp.Format(time.RFC3339),
		}, labelsSelector(obj.Spec.Selector), nil
	default:
		return nil, nil, fmt.Errorf("%w: %s", errUnsupportedWorkloadKind, kind)
	}
}

var errUnsupportedWorkloadKind = fmt.Errorf("unsupported workload kind")

func labelsSelector(selector *metav1.LabelSelector) labels.Selector {
	out, err := metav1.LabelSelectorAsSelector(selector)
	if err != nil {
		return labels.Nothing()
	}
	return out
}

func writeWorkloadMonitorError(c *gin.Context, err error, kind string) {
	if strings.Contains(err.Error(), errUnsupportedWorkloadKind.Error()) {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"code": http.StatusUnprocessableEntity, "errorCode": errorCodeWorkloadKindUnsupported, "message": "暂不支持该工作负载类型: " + kind})
		return
	}
	if apierrors.IsNotFound(err) {
		HandleK8sError(c, err, "工作负载")
		return
	}
	c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取工作负载失败: " + err.Error()})
}

func writeMonitorCapabilityMissing(c *gin.Context, details gin.H) {
	c.JSON(http.StatusConflict, gin.H{
		"code":      http.StatusConflict,
		"supported": false,
		"errorCode": errorCodeCapabilityMissing,
		"message":   "当前集群未绑定 Prometheus，暂不支持历史趋势",
		"details":   details,
	})
}

func podMonitorContainers(pod *corev1.Pod, metrics *metricsv1beta1.PodMetrics, queryStatus monitorMetricsStatus, now time.Time) ([]podContainerMonitorItem, monitorMetricsStatus) {
	statuses := map[string]corev1.ContainerStatus{}
	for _, status := range pod.Status.ContainerStatuses {
		statuses[status.Name] = status
	}
	metricMap := map[string]metricsv1beta1.ContainerMetrics{}
	var sampledAt metav1.Time
	var window metav1.Duration
	if metrics != nil {
		// Metrics from a previous incarnation must not be attributed to a
		// same-named Pod that was just recreated.
		previousPod := (metrics.UID != "" && metrics.UID != pod.UID) || (!metrics.Timestamp.IsZero() && metrics.Timestamp.Before(&pod.CreationTimestamp))
		if !previousPod {
			sampledAt, window = metrics.Timestamp, metrics.Window
			for _, item := range metrics.Containers {
				metricMap[item.Name] = item
			}
		}
	}
	items := make([]podContainerMonitorItem, 0, len(pod.Spec.Containers))
	containerStatuses := make([]monitorMetricsStatus, 0, len(pod.Spec.Containers))
	for _, container := range pod.Spec.Containers {
		status := statuses[container.Name]
		metric := metricMap[container.Name]
		cpu, memory := monitorMetricsUsage(metric.Usage)
		metricStatus := monitorSampleMetricsStatus(now, sampledAt, window, cpu, memory)
		if !monitorMetricsReadable(queryStatus) {
			cpu, memory = nil, nil
			metricStatus = queryStatus
			metricStatus.Coverage = &monitorMetricsCoverage{Expected: 1}
		}
		containerStatuses = append(containerStatuses, metricStatus)
		items = append(items, podContainerMonitorItem{
			Name:               container.Name,
			Type:               "container",
			Image:              container.Image,
			Ready:              status.Ready,
			RestartCount:       status.RestartCount,
			CPUUsedMilli:       cpu,
			MemoryUsedBytes:    memory,
			CPURequestMilli:    container.Resources.Requests.Cpu().MilliValue(),
			MemoryRequestBytes: container.Resources.Requests.Memory().Value(),
			CPULimitMilli:      container.Resources.Limits.Cpu().MilliValue(),
			MemoryLimitBytes:   container.Resources.Limits.Memory().Value(),
			MetricsStatus:      metricStatus,
		})
	}
	return items, monitorAggregateMetricsStatus(containerStatuses, queryStatus, now)
}

func podMonitorResourceTotals(containers []podContainerMonitorItem) (*int64, *int64, int64, int64, int64, int64) {
	var cpuUsed, memoryUsed *int64
	var cpuRequest, memoryRequest, cpuLimit, memoryLimit int64
	for _, item := range containers {
		addMonitorMetric(&cpuUsed, item.CPUUsedMilli)
		addMonitorMetric(&memoryUsed, item.MemoryUsedBytes)
		cpuRequest += item.CPURequestMilli
		memoryRequest += item.MemoryRequestBytes
		cpuLimit += item.CPULimitMilli
		memoryLimit += item.MemoryLimitBytes
	}
	return cpuUsed, memoryUsed, cpuRequest, memoryRequest, cpuLimit, memoryLimit
}

func podMonitorPercentages(containers []podContainerMonitorItem, cpu bool, used *int64, request, limit int64) (*float64, *float64) {
	allSampled, allLimited := len(containers) > 0, len(containers) > 0
	for _, item := range containers {
		value, configuredLimit := item.MemoryUsedBytes, item.MemoryLimitBytes
		if cpu {
			value, configuredLimit = item.CPUUsedMilli, item.CPULimitMilli
		}
		allSampled = allSampled && value != nil
		allLimited = allLimited && configuredLimit > 0
	}
	if !allSampled {
		// A partial numerator and complete request/limit would produce a
		// plausible but misleading percentage of the whole Pod.
		return nil, nil
	}
	requestPercent := monitorNullablePercent(used, request)
	if !allLimited {
		return requestPercent, nil
	}
	return requestPercent, monitorNullablePercent(used, limit)
}

func podRestartCount(pod *corev1.Pod) int32 {
	var count int32
	for _, status := range pod.Status.ContainerStatuses {
		count += status.RestartCount
	}
	return count
}

func podOwnerKind(pod *corev1.Pod) string {
	ref := podOwnerRef(pod)
	if ref == nil {
		return ""
	}
	return ref.Kind
}

func podOwnerName(pod *corev1.Pod) string {
	ref := podOwnerRef(pod)
	if ref == nil {
		return ""
	}
	return ref.Name
}

func podOwnerRef(pod *corev1.Pod) *metav1.OwnerReference {
	for i := range pod.OwnerReferences {
		if pod.OwnerReferences[i].Controller != nil && *pod.OwnerReferences[i].Controller {
			return &pod.OwnerReferences[i]
		}
	}
	if len(pod.OwnerReferences) > 0 {
		return &pod.OwnerReferences[0]
	}
	return nil
}

func podConditions(pod *corev1.Pod) []gin.H {
	conditions := make([]gin.H, 0, len(pod.Status.Conditions))
	for _, condition := range pod.Status.Conditions {
		conditions = append(conditions, gin.H{
			"type":               string(condition.Type),
			"status":             string(condition.Status),
			"lastProbeTime":      condition.LastProbeTime.Format(time.RFC3339),
			"lastTransitionTime": condition.LastTransitionTime.Format(time.RFC3339),
			"reason":             condition.Reason,
			"message":            condition.Message,
		})
	}
	return conditions
}

func podHasContainer(pod *corev1.Pod, containerName string) bool {
	for _, container := range pod.Spec.Containers {
		if container.Name == containerName {
			return true
		}
	}
	return false
}

func (h *AddonHandler) listObjectEvents(ctx context.Context, clientset *kubernetes.Clientset, namespace, kind, name string) []EventInfo {
	selector := fields.AndSelectors(
		fields.OneTermEqualSelector("involvedObject.kind", kind),
		fields.OneTermEqualSelector("involvedObject.name", name),
	).String()
	events, err := clientset.CoreV1().Events(namespace).List(ctx, metav1.ListOptions{FieldSelector: selector, Limit: 20})
	if err != nil {
		return []EventInfo{}
	}
	sort.Slice(events.Items, func(i, j int) bool {
		return eventTime(events.Items[i]).After(eventTime(events.Items[j]))
	})
	items := make([]EventInfo, 0, len(events.Items))
	for _, event := range events.Items {
		items = append(items, eventInfoFromCoreEvent(event))
	}
	return items
}

func workloadPodOverview(pods *corev1.PodList, metrics map[string]metricsv1beta1.PodMetrics, queryStatus monitorMetricsStatus, now time.Time) (gin.H, monitorMetricsStatus) {
	phaseDistribution := map[string]int{}
	items := make([]gin.H, 0, len(pods.Items))
	metricStatuses := make([]monitorMetricsStatus, 0, len(pods.Items))
	readyCount := 0
	for _, pod := range pods.Items {
		if podReady(pod) {
			readyCount++
		}
		phaseDistribution[string(pod.Status.Phase)]++
		var metric *metricsv1beta1.PodMetrics
		if value, exists := metrics[pod.Name]; exists {
			metric = &value
		}
		containers, metricStatus := podMonitorContainers(&pod, metric, queryStatus, now)
		cpuMilli, memoryBytes, _, _, _, _ := podMonitorResourceTotals(containers)
		metricStatuses = append(metricStatuses, metricStatus)
		items = append(items, gin.H{
			"name":            pod.Name,
			"namespace":       pod.Namespace,
			"uid":             string(pod.UID),
			"phase":           string(pod.Status.Phase),
			"ready":           podReady(pod),
			"restartCount":    podRestartCount(&pod),
			"nodeName":        pod.Spec.NodeName,
			"podIP":           pod.Status.PodIP,
			"cpuUsedMilli":    cpuMilli,
			"memoryUsedBytes": memoryBytes,
			"metricsStatus":   metricStatus,
			"createdAt":       pod.CreationTimestamp.Format(time.RFC3339),
		})
	}
	sort.Slice(items, func(i, j int) bool {
		leftCPU, _ := items[i]["cpuUsedMilli"].(*int64)
		rightCPU, _ := items[j]["cpuUsedMilli"].(*int64)
		if leftCPU == nil || rightCPU == nil {
			return leftCPU != nil && rightCPU == nil
		}
		return *leftCPU > *rightCPU
	})
	return gin.H{
		"total":             len(pods.Items),
		"ready":             readyCount,
		"phaseDistribution": phaseDistribution,
		"items":             items,
	}, monitorAggregateMetricsStatus(metricStatuses, queryStatus, now)
}

func normalizeWorkloadKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "deployment", "deployments":
		return "Deployment"
	case "statefulset", "statefulsets":
		return "StatefulSet"
	case "daemonset", "daemonsets":
		return "DaemonSet"
	default:
		return strings.TrimSpace(kind)
	}
}

func podNameRegex(pods []corev1.Pod) string {
	parts := make([]string, 0, len(pods))
	for _, pod := range pods {
		parts = append(parts, regexp.QuoteMeta(pod.Name))
	}
	sort.Strings(parts)
	return strings.Join(parts, "|")
}

func firstPositiveInt64(values ...int64) int64 {
	for _, value := range values {
		if value > 0 {
			return value
		}
	}
	return 0
}

func mergeMonitorHistoryPoints(cpuValues, memoryValues, readyValues, availableValues, desiredValues map[int64]float64) []monitorHistoryPoint {
	keys := map[int64]bool{}
	for _, values := range []map[int64]float64{cpuValues, memoryValues, readyValues, availableValues, desiredValues} {
		for ts := range values {
			keys[ts] = true
		}
	}
	timestamps := make([]int64, 0, len(keys))
	for ts := range keys {
		timestamps = append(timestamps, ts)
	}
	sort.Slice(timestamps, func(i, j int) bool { return timestamps[i] < timestamps[j] })
	points := make([]monitorHistoryPoint, 0, len(timestamps))
	for _, ts := range timestamps {
		point := monitorHistoryPoint{Time: time.Unix(ts, 0).Format(time.RFC3339)}
		if value, ok := cpuValues[ts]; ok {
			v := roundMetric(value)
			point.CPUUsedMilli = &v
		}
		if value, ok := memoryValues[ts]; ok {
			v := roundMetric(value)
			point.MemoryUsedBytes = &v
		}
		if value, ok := readyValues[ts]; ok {
			v := roundMetric(value)
			point.ReadyReplicas = &v
		}
		if value, ok := availableValues[ts]; ok {
			v := roundMetric(value)
			point.AvailableReplicas = &v
		}
		if value, ok := desiredValues[ts]; ok {
			v := roundMetric(value)
			point.DesiredReplicas = &v
		}
		points = append(points, point)
	}
	return points
}
