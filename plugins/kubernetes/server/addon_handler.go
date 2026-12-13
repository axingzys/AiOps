// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy of
// this software and associated documentation files (the "Software"), to deal in
// the Software without restriction, including without limitation the rights to
// use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of
// the Software, and to permit persons to whom the Software is furnished to do so,
// subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
// SOFTWARE.

package server

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/client-go/kubernetes"

	"github.com/ydcloud-dy/opshub/pkg/response"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

const (
	addonKeyMonitoring            = "monitoring"
	addonKeyMetricsAPI            = "metrics-api"
	addonKeyPrometheusDatasource  = "prometheus-datasource"
	addonKeyGrafana               = "grafana"
	addonKeyLogging               = "logging"
	addonKeyTrafficGateway        = "traffic-gateway"
	addonNameMonitoring           = "资源监控套件"
	addonNameMetricsAPI           = "Metrics API 套件"
	addonNamePrometheusDatasource = "Prometheus 数据源"
	addonNameGrafana              = "Grafana 看板入口"
	addonNameLogging              = "日志聚合套件 Loki"
	addonNameTrafficGateway       = "入口流量治理"
	addonModeRealtime             = "realtime"
	addonModeExternal             = "external"
	addonModeExternalLink         = "external_link"
	addonModeBound                = "bound"
	addonModeNotConfigured        = "not_configured"
	addonModeComposed             = "composed"
	addonModeDisabled             = "disabled"
	addonStatusRealtimeOnly       = "RealtimeOnly"
	addonStatusExternalBound      = "ExternalBound"
	addonStatusReady              = "Ready"
	addonStatusNotConfigured      = "NotConfigured"
	addonStatusDegraded           = "Degraded"
	addonStatusBound              = "Bound"
	addonStatusUnbound            = "Unbound"
	addonStatusDisabled           = "Disabled"

	errorCodeCapabilityMissing = "CAPABILITY_MISSING"
)

// AddonHandler handles the first-phase Kubernetes add-on center APIs.
type AddonHandler struct {
	clusterService         *service.ClusterService
	db                     *gorm.DB
	featureGates           addonFeatureGates
	capabilityData         capabilityDomainReader
	capabilityObserver     service.CapabilityReadOnlyExecutorResolver
	tracingExternalSources *service.ExternalTraceSources
	checkCapabilityAccess  func(context.Context, uint, uint) error
	checkWorkbenchAccess   func(context.Context, uint, uint) error
	// trafficGovernanceScanAccess is deliberately nil in the production
	// composition. A trusted isolated overlay must inject this second gate before
	// a scan may read Kubernetes and persist a new immutable snapshot.
	trafficGovernanceScanAccess func(context.Context, uint, uint) error
	tempoCompatCache            sync.Map
}

func NewAddonHandler(clusterService *service.ClusterService, db *gorm.DB) *AddonHandler {
	handler := &AddonHandler{
		clusterService:         clusterService,
		db:                     db,
		featureGates:           loadAddonFeatureGates(),
		capabilityData:         newCapabilityDomainReader(db),
		capabilityObserver:     service.NewEnvironmentCapabilityReadOnlyExecutorResolver(),
		tracingExternalSources: service.NewEnvironmentExternalTraceSources(),
		checkCapabilityAccess: func(ctx context.Context, clusterID, userID uint) error {
			return checkCapabilityV2ClusterReadAccess(ctx, db, clusterID, userID)
		},
	}
	handler.checkWorkbenchAccess = handler.checkCurrentWorkbenchAccess
	return handler
}

type addonCapabilities struct {
	Realtime             bool `json:"realtime"`
	History              bool `json:"history"`
	Targets              bool `json:"targets"`
	Grafana              bool `json:"grafana"`
	Logging              bool `json:"logging,omitempty"`
	Query                bool `json:"query,omitempty"`
	ContextQuery         bool `json:"contextQuery,omitempty"`
	Tail                 bool `json:"tail,omitempty"`
	RawLogQL             bool `json:"rawLogQL,omitempty"`
	WorkloadFallback     bool `json:"workloadFallback,omitempty"`
	HasNamespaceLabel    bool `json:"hasNamespaceLabel,omitempty"`
	HasPodLabel          bool `json:"hasPodLabel,omitempty"`
	HasContainerLabel    bool `json:"hasContainerLabel,omitempty"`
	HasWorkloadLabel     bool `json:"hasWorkloadLabel,omitempty"`
	HasWorkloadKindLabel bool `json:"hasWorkloadKindLabel,omitempty"`
	HasLevelLabel        bool `json:"hasLevelLabel,omitempty"`
}

type addonFeatureFlags struct {
	Addons                bool   `json:"addons"`
	MetricsAPI            bool   `json:"metricsApi"`
	MetricsServerInstall  bool   `json:"metricsServerInstall"`
	Prometheus            string `json:"prometheus"`
	ManagedInstall        bool   `json:"managedInstall"`
	Grafana               bool   `json:"grafana"`
	GrafanaBackendProxy   bool   `json:"grafanaBackendProxy"`
	TrafficGatewayManaged bool   `json:"trafficGatewayManaged"`
}

type metricsAPIStatus struct {
	Available bool   `json:"available"`
	Message   string `json:"message,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

type prometheusStatus struct {
	Available  bool                        `json:"available"`
	Status     string                      `json:"status,omitempty"`
	Reason     string                      `json:"reason,omitempty"`
	Message    string                      `json:"message,omitempty"`
	Operator   prometheusOperatorStatus    `json:"operator,omitempty"`
	Candidates []prometheusCandidateStatus `json:"candidates,omitempty"`
	Best       *prometheusCandidateStatus  `json:"best,omitempty"`
}

type addonSummary struct {
	MetricsAPI       string `json:"metricsApi,omitempty"`
	Prometheus       string `json:"prometheus,omitempty"`
	Grafana          string `json:"grafana,omitempty"`
	KubeStateMetrics string `json:"kubeStateMetrics,omitempty"`
	Alerts           string `json:"alerts,omitempty"`
	Provider         string `json:"provider,omitempty"`
	LogicalURL       string `json:"logicalUrl,omitempty"`
	Loki             string `json:"loki,omitempty"`
	Collector        string `json:"collector,omitempty"`
	Retention        string `json:"retention,omitempty"`
	LastError        string `json:"lastError,omitempty"`
	QueryMode        string `json:"queryMode,omitempty"`
	ManagedByOpsHub  bool   `json:"managedByOpsHub,omitempty"`
	TargetsUp        int    `json:"targetsUp,omitempty"`
	TargetsTotal     int    `json:"targetsTotal,omitempty"`
}

type addonItem struct {
	Key            string            `json:"key"`
	Name           string            `json:"name"`
	Category       string            `json:"category,omitempty"`
	Kind           string            `json:"kind"`
	Stability      string            `json:"stability"`
	Configured     bool              `json:"configured"`
	Health         string            `json:"health"`
	Freshness      string            `json:"freshness"`
	Route          string            `json:"route,omitempty"`
	Status         string            `json:"status"`
	Mode           string            `json:"mode"`
	Namespace      string            `json:"namespace"`
	Version        string            `json:"version"`
	LastDetectedAt string            `json:"lastDetectedAt"`
	Summary        addonSummary      `json:"summary"`
	Capabilities   addonCapabilities `json:"capabilities"`
	FeatureFlags   addonFeatureFlags `json:"featureFlags"`
	DependsOn      []string          `json:"dependsOn,omitempty"`
	Actions        map[string]bool   `json:"actions,omitempty"`
	AllowedActions []string          `json:"allowedActions"`
	Conditions     []addonCondition  `json:"conditions"`
}

func phaseOneFeatureFlags() addonFeatureFlags {
	return addonFeatureFlags{
		Addons:                true,
		MetricsAPI:            true,
		MetricsServerInstall:  false,
		Prometheus:            "enabled",
		ManagedInstall:        false,
		Grafana:               true,
		GrafanaBackendProxy:   false,
		TrafficGatewayManaged: false,
	}
}

// ListAddons returns the add-ons available for a cluster.
func (h *AddonHandler) ListAddons(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	if !h.authorizeLegacyAddonCatalogRequest(c, clusterID) {
		return
	}

	projection, err := h.buildCapabilityCatalogProjection(c.Request.Context(), clusterID)
	if err != nil {
		writeAddonCatalogRequestError(c, err)
		return
	}
	addons, err := adaptCapabilityProjectionToLegacyAddons(projection)
	if err != nil {
		writeAddonCatalogRequestError(c, err)
		return
	}

	response.Success(c, gin.H{
		"schemaVersion": addonCatalogSchemaVersion,
		"addons":        addons,
		"featureFlags": gin.H{
			"kubernetes": gin.H{
				"addons": gin.H{"enabled": true},
				"monitoring": gin.H{
					"metricsApi":           gin.H{"enabled": true},
					"metricsServerInstall": gin.H{"enabled": false},
					"prometheus":           gin.H{"enabled": true, "mode": "bind-history"},
					"managedInstall":       gin.H{"enabled": false},
					"grafana":              gin.H{"enabled": true, "mode": "external-link"},
				},
			},
		},
	})
}

// GetMonitoringStatus returns the monitoring add-on status for a cluster.
func (h *AddonHandler) GetMonitoringStatus(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}

	metricsStatus := h.detectMetricsAPI(c, clusterID, userID)
	if c.IsAborted() {
		return
	}
	binding, _ := h.loadPrometheusBinding(c.Request.Context(), clusterID)
	grafanaCfg, _, _ := h.loadGrafanaAddonConfig(c.Request.Context(), clusterID)

	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"message": "success",
		"data":    h.monitoringAddonItem(metricsStatus, time.Now(), binding, grafanaCfg),
	})
}

// DetectMonitoring checks the monitoring add-on capabilities. Phase three keeps probing read-only before binding.
func (h *AddonHandler) DetectMonitoring(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}

	metricsStatus := h.detectMetricsAPI(c, clusterID, userID)
	if c.IsAborted() {
		return
	}
	promStatus := h.detectPrometheusReadOnly(c, clusterID, userID)
	if c.IsAborted() {
		return
	}

	mode := addonModeNotConfigured
	if metricsStatus.Available {
		mode = addonModeRealtime
	}

	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"message": "success",
		"data": gin.H{
			"clusterId":  clusterID,
			"metricsApi": metricsStatus,
			"prometheus": promStatus,
			"mode":       mode,
			"capabilities": addonCapabilities{
				Realtime: metricsStatus.Available,
				History:  false,
				Targets:  promStatus.Available && promStatus.Best != nil && promStatus.Best.Capabilities.Targets,
				Grafana:  false,
			},
			"checks": []gin.H{
				{
					"key":     "metrics_api",
					"name":    "Metrics API",
					"status":  checkStatus(metricsStatus.Available),
					"message": firstNonEmpty(metricsStatus.Message, metricsStatus.Reason),
				},
				{
					"key":     "prometheus",
					"name":    "Prometheus",
					"status":  checkStatus(promStatus.Available),
					"message": firstNonEmpty(promStatus.Message, promStatus.Reason),
				},
			},
			"recommendation": gin.H{
				"mode":   monitoringRecommendationMode(metricsStatus.Available, promStatus),
				"reason": monitoringRecommendationWithPrometheus(metricsStatus.Available, promStatus),
			},
		},
	})
}

// GetNodeMonitorOverview returns realtime node monitoring data based on the Kubernetes Metrics API.
func (h *AddonHandler) GetNodeMonitorOverview(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	nodeName := c.Param("nodeName")
	if nodeName == "" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "节点名称不能为空"})
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}

	clientset, err := h.clusterService.GetClientsetForUser(c.Request.Context(), clusterID, userID)
	if err != nil {
		if stringsHandled := (&ResourceHandler{clusterService: h.clusterService}).handleGetClientsetError(c, err); stringsHandled {
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取集群连接失败: " + err.Error()})
		return
	}

	node, err := clientset.CoreV1().Nodes().Get(c.Request.Context(), nodeName, metav1.GetOptions{})
	if err != nil {
		HandleK8sError(c, err, "节点")
		return
	}

	pods, _ := clientset.CoreV1().Pods("").List(c.Request.Context(), metav1.ListOptions{
		FieldSelector: fields.OneTermEqualSelector("spec.nodeName", nodeName).String(),
	})

	now := time.Now()
	metricsStatus := newMonitorMetricsStatus("no_sample", "METRICS_SAMPLE_MISSING", "等待资源指标采集", now)
	var cpuUsedMilli, memoryUsedBytes *int64
	metricsCtx, cancelMetrics := context.WithTimeout(c.Request.Context(), 8*time.Second)
	defer cancelMetrics()
	metricsClient, metricsErr := h.clusterService.GetMetricsClientsetForUser(metricsCtx, clusterID, userID)
	if metricsErr == nil {
		nodeMetrics, queryErr := metricsClient.MetricsV1beta1().NodeMetricses().Get(metricsCtx, nodeName, metav1.GetOptions{})
		metricsErr = queryErr
		if queryErr == nil {
			previousNode := (nodeMetrics.UID != "" && nodeMetrics.UID != node.UID) || (!nodeMetrics.Timestamp.IsZero() && nodeMetrics.Timestamp.Before(&node.CreationTimestamp))
			if !previousNode {
				cpuUsedMilli, memoryUsedBytes = monitorMetricsUsage(nodeMetrics.Usage)
				metricsStatus = monitorSampleMetricsStatus(now, nodeMetrics.Timestamp, nodeMetrics.Window, cpuUsedMilli, memoryUsedBytes)
			}
		}
	}
	now = time.Now()
	metricsStatus.FetchedAt = now.Format(time.RFC3339)
	if metricsErr != nil {
		metricsStatus = monitorMetricsQueryError(metricsCtx, metricsClient, metricsErr, now)
	}
	if metricsStatus.Coverage == nil {
		metricsStatus.Coverage = &monitorMetricsCoverage{Expected: 1}
	}
	binding, _ := h.loadPrometheusBinding(c.Request.Context(), clusterID)
	prometheusConfigured := binding != nil && binding.Bound

	capacityMilli := node.Status.Capacity.Cpu().MilliValue()
	allocatableMilli := node.Status.Allocatable.Cpu().MilliValue()
	memoryCapacity := node.Status.Capacity.Memory().Value()
	memoryAllocatable := node.Status.Allocatable.Memory().Value()

	data := gin.H{
		"monitoring": h.monitoringConfigurationSummary(c.Request.Context(), clusterID, userID, "node"),
		"node": gin.H{
			"name":        node.Name,
			"uid":         string(node.UID),
			"status":      nodeReadyStatus(node),
			"schedulable": !node.Spec.Unschedulable,
			"internalIP":  nodeAddress(node, corev1.NodeInternalIP),
			"externalIP":  nodeAddress(node, corev1.NodeExternalIP),
			"roles":       nodeRoles(node),
			"version":     node.Status.NodeInfo.KubeletVersion,
		},
		"source": gin.H{
			"mode":                 addonModeRealtime,
			"metricsApiAvailable":  monitorMetricsReadable(metricsStatus),
			"metricsStatus":        metricsStatus,
			"prometheusAvailable":  prometheusConfigured,
			"prometheusConfigured": prometheusConfigured,
			"collectedAt":          metricsStatus.SampledAt,
		},
		"capabilities": addonCapabilities{
			Realtime: monitorMetricsReadable(metricsStatus),
			History:  prometheusConfigured,
			Targets:  false,
			Grafana:  false,
		},
		"cpu": gin.H{
			"usedMilli":        cpuUsedMilli,
			"allocatableMilli": allocatableMilli,
			"capacityMilli":    capacityMilli,
			"usagePercent":     monitorNullablePercent(cpuUsedMilli, allocatableMilli),
		},
		"memory": gin.H{
			"usedBytes":        memoryUsedBytes,
			"allocatableBytes": memoryAllocatable,
			"capacityBytes":    memoryCapacity,
			"usagePercent":     monitorNullablePercent(memoryUsedBytes, memoryAllocatable),
		},
		"pods":       podOverview(node, pods),
		"conditions": nodeConditions(node),
	}
	if includeMonitorDetails(c) {
		data["events"] = h.listNodeEvents(c, clientset, nodeName)
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": data})
}

func (h *AddonHandler) GetNodeMonitorHistory(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	nodeName := c.Param("nodeName")
	if nodeName == "" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "节点名称不能为空"})
		return
	}
	if handled, err := h.getNodeMonitorHistoryFromPrometheus(c, clusterID, userID, nodeName); handled {
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取节点历史趋势失败: " + err.Error()})
		}
		return
	}
	if _, err := h.clusterService.GetClientsetForUser(c.Request.Context(), clusterID, userID); err != nil {
		if (&ResourceHandler{clusterService: h.clusterService}).handleGetClientsetError(c, err) {
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取集群连接失败: " + err.Error()})
		return
	}

	c.JSON(http.StatusConflict, gin.H{
		"code":      http.StatusConflict,
		"supported": false,
		"errorCode": errorCodeCapabilityMissing,
		"message":   "当前集群未绑定 Prometheus，暂不支持历史趋势",
		"details": gin.H{
			"nodeName":           nodeName,
			"requiredCapability": "prometheus",
			"currentMode":        addonModeRealtime,
		},
	})
}

func (h *AddonHandler) detectMetricsAPI(c *gin.Context, clusterID, _ uint) metricsAPIStatus {
	executor, err := h.resolveCapabilityReadOnlyExecutor(c.Request.Context(), clusterID)
	if err != nil || executor.Metrics == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"code":      http.StatusServiceUnavailable,
			"errorCode": "READONLY_EXECUTOR_UNAVAILABLE",
			"message":   "只读观察身份不可用，无法确认 Metrics API 状态",
		})
		c.Abort()
		return metricsAPIStatus{}
	}
	if _, err := executor.Metrics.MetricsV1beta1().NodeMetricses().List(c.Request.Context(), metav1.ListOptions{Limit: 1}); err != nil {
		return metricsAPIStatus{Available: false, Reason: "metrics_api_unavailable", Message: "metrics.k8s.io 不可用: " + err.Error()}
	}
	return metricsAPIStatus{Available: true, Message: "metrics.k8s.io 可用"}
}

func (h *AddonHandler) monitoringAddonItem(metricsStatus metricsAPIStatus, detectedAt time.Time, binding *prometheusBindingConfig, grafanaCfg grafanaAddonConfig) addonItem {
	status := addonStatusNotConfigured
	mode := addonModeComposed
	if metricsStatus.Available {
		status = addonStatusReady
	} else if metricsStatus.Reason != "" {
		status = addonStatusDegraded
	}
	metricsText := "unavailable"
	if metricsStatus.Available {
		metricsText = "available"
	}
	prometheusText := "unbound"
	grafanaText := "unbound"
	targetsUp := 0
	targetsTotal := 0
	capabilities := addonCapabilities{
		Realtime: metricsStatus.Available,
		History:  false,
		Targets:  false,
		Grafana:  grafanaCfg.Bound,
	}
	if binding != nil && binding.Bound {
		prometheusText = "bound"
		capabilities.History = true
		capabilities.Targets = true
	}
	if grafanaCfg.Bound {
		grafanaText = firstNonEmpty(grafanaCfg.Health.Status, "bound")
	}
	if !metricsStatus.Available && binding == nil {
		mode = addonModeNotConfigured
	}

	return addonItem{
		Key:            addonKeyMonitoring,
		Name:           addonNameMonitoring,
		Category:       "monitoring",
		Route:          "/kubernetes/addons/monitoring",
		Status:         status,
		Mode:           mode,
		Namespace:      "",
		Version:        "",
		LastDetectedAt: detectedAt.Format(time.RFC3339),
		Summary: addonSummary{
			MetricsAPI:   metricsText,
			Prometheus:   prometheusText,
			Grafana:      grafanaText,
			TargetsUp:    targetsUp,
			TargetsTotal: targetsTotal,
		},
		Capabilities: capabilities,
		FeatureFlags: phaseOneFeatureFlags(),
		DependsOn:    []string{addonKeyMetricsAPI, addonKeyPrometheusDatasource, addonKeyGrafana},
		Actions: map[string]bool{
			"open":          true,
			"configureDeps": true,
		},
	}
}

func (h *AddonHandler) grafanaAddonItem(cfg grafanaAddonConfig, detectedAt time.Time) addonItem {
	status := addonStatusUnbound
	mode := addonModeNotConfigured
	namespace := cfg.Namespace
	version := cfg.Version
	grafanaText := "unbound"
	capabilities := addonCapabilities{}
	actions := map[string]bool{
		"detect": true,
		"bind":   true,
		"open":   cfg.Bound,
	}
	if cfg.Bound {
		status = addonStatusBound
		mode = firstNonEmpty(cfg.OpenMode, addonModeExternalLink)
		grafanaText = firstNonEmpty(cfg.Health.Status, "bound")
		capabilities.Grafana = true
		actions["unbind"] = true
		if cfg.Health.Reachable || cfg.Health.AuthRequired {
			status = addonStatusReady
		}
		if cfg.Health.Status == "unreachable" || cfg.Health.Status == "error" {
			status = addonStatusDegraded
		}
	}
	lastDetectedAt := detectedAt.Format(time.RFC3339)
	if cfg.Bound {
		// A persisted binding is not a live health observation. Do not make an
		// untested/stale integration look Fresh by substituting request time.
		lastDetectedAt = strings.TrimSpace(cfg.LastTestedAt)
	}
	summary := addonSummary{
		Grafana:    grafanaText,
		LogicalURL: cfg.ExternalURL,
		Provider:   grafanaProviderText(cfg),
	}
	return addonItem{
		Key:            addonKeyGrafana,
		Name:           addonNameGrafana,
		Category:       "dependency",
		Route:          "/kubernetes/addons/grafana",
		Status:         status,
		Mode:           mode,
		Namespace:      namespace,
		Version:        version,
		LastDetectedAt: lastDetectedAt,
		Summary:        summary,
		Capabilities:   capabilities,
		FeatureFlags:   phaseOneFeatureFlags(),
		Actions:        actions,
	}
}

func (h *AddonHandler) metricsAPIAddonItem(status metricsAPIAddonStatusData, detectedAt time.Time) addonItem {
	lifecycle := status.Status
	if lifecycle == "" || strings.EqualFold(strings.TrimSpace(lifecycle), "missing") {
		// "Missing" is an internal detector state, not part of the public
		// addon-v1 status whitelist. Expose a known, unconfigured state so the
		// adapter does not report its own server output as an unknown enum.
		lifecycle = addonStatusNotConfigured
	}
	metricsText := "unavailable"
	if status.Available {
		metricsText = "available"
	}
	namespace := status.Provider.Namespace
	version := "metrics-server"
	if status.Deployment.Image != "" {
		version = status.Deployment.Image
	}
	lastDetectedAt := firstNonEmpty(status.LastDetectedAt, detectedAt.Format(time.RFC3339))
	return addonItem{
		Key:            addonKeyMetricsAPI,
		Name:           addonNameMetricsAPI,
		Category:       "dependency",
		Route:          "/kubernetes/addons/metrics-api",
		Status:         lifecycle,
		Mode:           addonModeRealtime,
		Namespace:      namespace,
		Version:        version,
		LastDetectedAt: lastDetectedAt,
		Summary: addonSummary{
			MetricsAPI:      metricsText,
			Provider:        status.Provider.Logical,
			ManagedByOpsHub: status.ManagedByOpsHub,
		},
		Capabilities: status.Capabilities,
		FeatureFlags: phaseOneFeatureFlags(),
		Actions: map[string]bool{
			"install":   status.Actions.Install,
			"repair":    status.Actions.Repair,
			"adopt":     status.Actions.Adopt,
			"uninstall": status.Actions.Uninstall,
			"open":      true,
		},
	}
}

func (h *AddonHandler) prometheusDatasourceAddonItem(binding *prometheusBindingConfig, detectedAt time.Time) addonItem {
	status := addonStatusUnbound
	mode := addonModeNotConfigured
	namespace := ""
	version := ""
	prometheusText := "unbound"
	capabilities := addonCapabilities{}
	actions := map[string]bool{
		"detect": true,
		"bind":   true,
		"open":   true,
	}
	summary := addonSummary{Prometheus: prometheusText}
	if binding != nil && binding.Bound {
		status = addonStatusBound
		mode = addonModeBound
		namespace = binding.Namespace
		version = "prometheus-binding"
		prometheusText = "bound"
		capabilities.History = true
		capabilities.Targets = true
		actions["unbind"] = true
		summary = addonSummary{
			Prometheus: prometheusText,
			LogicalURL: binding.LogicalURL,
			Provider:   fmt.Sprintf("%s/%s:%d", binding.Namespace, binding.ServiceName, binding.ServicePort),
		}
	}
	lastDetectedAt := detectedAt.Format(time.RFC3339)
	if binding != nil && binding.Bound {
		// The configuration read confirms only that a binding exists. Freshness
		// must be based on the last successful probe, never on this list request.
		lastDetectedAt = strings.TrimSpace(binding.LastTestedAt)
	}
	return addonItem{
		Key:            addonKeyPrometheusDatasource,
		Name:           addonNamePrometheusDatasource,
		Category:       "dependency",
		Route:          "/kubernetes/addons/prometheus-datasource",
		Status:         status,
		Mode:           mode,
		Namespace:      namespace,
		Version:        version,
		LastDetectedAt: lastDetectedAt,
		Summary:        summary,
		Capabilities:   capabilities,
		FeatureFlags:   phaseOneFeatureFlags(),
		Actions:        actions,
	}
}

func (h *AddonHandler) listNodeEvents(c *gin.Context, clientset *kubernetes.Clientset, nodeName string) []EventInfo {
	selector := fields.AndSelectors(
		fields.OneTermEqualSelector("involvedObject.kind", "Node"),
		fields.OneTermEqualSelector("involvedObject.name", nodeName),
	).String()
	events, err := clientset.CoreV1().Events("").List(c.Request.Context(), metav1.ListOptions{
		FieldSelector: selector,
		Limit:         20,
	})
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

func parseClusterIDParam(c *gin.Context, paramName string) (uint, bool) {
	value := c.Param(paramName)
	if value == "" && paramName != "id" {
		value = c.Param("id")
	}
	if value == "" {
		value = c.Query("clusterId")
	}
	clusterID, err := strconv.ParseUint(value, 10, 32)
	if err != nil || clusterID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "无效的集群ID"})
		return 0, false
	}
	return uint(clusterID), true
}

func checkStatus(ok bool) string {
	if ok {
		return "success"
	}
	return "warning"
}

func monitoringRecommendation(metricsAvailable bool) string {
	if metricsAvailable {
		return "已启用 Metrics API 实时指标；Prometheus 绑定和历史趋势将在后续阶段启用"
	}
	return "未检测到可用 Metrics API；第一阶段仅展示空态和后续配置入口"
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func nodeReadyStatus(node *corev1.Node) string {
	for _, condition := range node.Status.Conditions {
		if condition.Type == corev1.NodeReady {
			if condition.Status == corev1.ConditionTrue {
				return "Ready"
			}
			return "NotReady"
		}
	}
	return "Unknown"
}

func nodeAddress(node *corev1.Node, addressType corev1.NodeAddressType) string {
	for _, address := range node.Status.Addresses {
		if address.Type == addressType {
			return address.Address
		}
	}
	return ""
}

func nodeRoles(node *corev1.Node) string {
	if _, ok := node.Labels["node-role.kubernetes.io/master"]; ok {
		return "master"
	}
	if _, ok := node.Labels["node-role.kubernetes.io/control-plane"]; ok {
		return "control-plane"
	}
	return "worker"
}

func percentOf(used, total int64) float64 {
	if total <= 0 {
		return 0
	}
	return float64(used) * 100 / float64(total)
}

func podOverview(node *corev1.Node, pods *corev1.PodList) gin.H {
	capacity := int(node.Status.Allocatable.Pods().Value())
	if capacity == 0 {
		capacity = int(node.Status.Capacity.Pods().Value())
	}
	if capacity == 0 {
		capacity = 110
	}

	byNamespace := map[string]int{}
	byPhase := map[string]int{}
	used := 0
	if pods != nil {
		used = len(pods.Items)
		for _, pod := range pods.Items {
			byNamespace[pod.Namespace]++
			byPhase[string(pod.Status.Phase)]++
		}
	}

	return gin.H{
		"used":                  used,
		"capacity":              capacity,
		"usagePercent":          percentOf(int64(used), int64(capacity)),
		"namespaceDistribution": byNamespace,
		"phaseDistribution":     byPhase,
	}
}

func nodeConditions(node *corev1.Node) []NodeCondition {
	conditions := make([]NodeCondition, 0, len(node.Status.Conditions))
	for _, condition := range node.Status.Conditions {
		conditions = append(conditions, NodeCondition{
			Type:               string(condition.Type),
			Status:             string(condition.Status),
			LastHeartbeatTime:  condition.LastHeartbeatTime.Format(time.RFC3339),
			LastTransitionTime: condition.LastTransitionTime.Format(time.RFC3339),
			Reason:             condition.Reason,
			Message:            condition.Message,
		})
	}
	return conditions
}

func eventInfoFromCoreEvent(event corev1.Event) EventInfo {
	source := event.Source.Component
	if event.Source.Host != "" {
		source = fmt.Sprintf("%s (%s)", source, event.Source.Host)
	}
	if source == "" {
		source = event.ReportingController
	}

	item := EventInfo{
		Type:    event.Type,
		Reason:  event.Reason,
		Message: event.Message,
		Source:  source,
		Count:   event.Count,
		InvolvedObject: InvolvedObjectInfo{
			Kind:      event.InvolvedObject.Kind,
			Name:      event.InvolvedObject.Name,
			Namespace: event.InvolvedObject.Namespace,
		},
	}
	if !event.FirstTimestamp.IsZero() {
		item.FirstTimestamp = event.FirstTimestamp.Format(time.RFC3339)
	}
	if !event.LastTimestamp.IsZero() {
		item.LastTimestamp = event.LastTimestamp.Format(time.RFC3339)
	} else if event.EventTime.Time.IsZero() {
		item.LastTimestamp = event.CreationTimestamp.Format(time.RFC3339)
	} else {
		item.LastTimestamp = event.EventTime.Format(time.RFC3339)
	}
	return item
}

func eventTime(event corev1.Event) time.Time {
	if !event.LastTimestamp.IsZero() {
		return event.LastTimestamp.Time
	}
	if !event.EventTime.Time.IsZero() {
		return event.EventTime.Time
	}
	return event.CreationTimestamp.Time
}
