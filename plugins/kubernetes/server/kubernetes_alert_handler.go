package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	datamodel "github.com/ydcloud-dy/opshub/plugins/kubernetes/data/models"
	k8smodel "github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	k8sservice "github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	monitormodel "github.com/ydcloud-dy/opshub/plugins/monitor/model"
	monitorservice "github.com/ydcloud-dy/opshub/plugins/monitor/service"
)

type KubernetesAlertHandler struct {
	alertService *KubernetesAlertService
}

func NewKubernetesAlertHandler(clusterService *k8sservice.ClusterService, db *gorm.DB) *KubernetesAlertHandler {
	return &KubernetesAlertHandler{
		alertService: NewKubernetesAlertService(clusterService, db),
	}
}

func (h *KubernetesAlertHandler) ListRules(c *gin.Context) {
	clusterID, ok := parseKubernetesAlertClusterIDParam(c)
	if !ok {
		return
	}
	if !h.requireClusterAccess(c, clusterID, k8sservice.ClusterGovernanceRead) {
		return
	}

	rules, total, err := h.alertService.ListRules(c.Request.Context(), clusterID, kubernetesAlertRuleQuery{
		ResourceType: c.Query("resourceType"),
		Metric:       c.Query("metric"),
		Enabled:      c.Query("enabled"),
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取 Kubernetes 告警规则失败", "error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": gin.H{"items": rules, "total": total}})
}

func (h *KubernetesAlertHandler) GetRule(c *gin.Context) {
	clusterID, ok := parseKubernetesAlertClusterIDParam(c)
	if !ok {
		return
	}
	if !h.requireClusterAccess(c, clusterID, k8sservice.ClusterGovernanceRead) {
		return
	}
	ruleID, ok := parseKubernetesAlertRuleIDParam(c)
	if !ok {
		return
	}

	rule, err := h.alertService.GetRule(c.Request.Context(), clusterID, ruleID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"code": 404, "message": "Kubernetes 告警规则不存在", "error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": rule})
}

func (h *KubernetesAlertHandler) CreateRule(c *gin.Context) {
	clusterID, ok := parseKubernetesAlertClusterIDParam(c)
	if !ok {
		return
	}
	if !h.requireClusterAccess(c, clusterID, k8sservice.ClusterGovernanceManage) {
		return
	}

	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	var req k8smodel.KubernetesAlertRule
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "请求参数错误", "error": err.Error()})
		return
	}
	req.ClusterID = clusterID
	req.CreatedBy = uint64(userID)

	if err := h.alertService.CreateRule(c.Request.Context(), &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "创建 Kubernetes 告警规则失败", "error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "创建成功", "data": req})
}

func (h *KubernetesAlertHandler) UpdateRule(c *gin.Context) {
	clusterID, ok := parseKubernetesAlertClusterIDParam(c)
	if !ok {
		return
	}
	if !h.requireClusterAccess(c, clusterID, k8sservice.ClusterGovernanceManage) {
		return
	}
	ruleID, ok := parseKubernetesAlertRuleIDParam(c)
	if !ok {
		return
	}

	var req k8smodel.KubernetesAlertRule
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "请求参数错误", "error": err.Error()})
		return
	}

	rule, err := h.alertService.UpdateRule(c.Request.Context(), clusterID, ruleID, &req)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "更新 Kubernetes 告警规则失败", "error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "更新成功", "data": rule})
}

func (h *KubernetesAlertHandler) DeleteRule(c *gin.Context) {
	clusterID, ok := parseKubernetesAlertClusterIDParam(c)
	if !ok {
		return
	}
	if !h.requireClusterAccess(c, clusterID, k8sservice.ClusterGovernanceManage) {
		return
	}
	ruleID, ok := parseKubernetesAlertRuleIDParam(c)
	if !ok {
		return
	}
	if err := h.alertService.DeleteRule(c.Request.Context(), clusterID, ruleID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "删除 Kubernetes 告警规则失败", "error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "删除成功"})
}

func (h *KubernetesAlertHandler) GetStats(c *gin.Context) {
	clusterID, ok := parseKubernetesAlertClusterIDParam(c)
	if !ok {
		return
	}
	if !h.requireClusterAccess(c, clusterID, k8sservice.ClusterGovernanceRead) {
		return
	}
	stats, err := h.alertService.GetStats(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取 Kubernetes 告警统计失败", "error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": stats})
}

func (h *KubernetesAlertHandler) ListStates(c *gin.Context) {
	clusterID, ok := parseKubernetesAlertClusterIDParam(c)
	if !ok {
		return
	}
	if !h.requireClusterAccess(c, clusterID, k8sservice.ClusterGovernanceRead) {
		return
	}
	states, total, err := h.alertService.ListStates(c.Request.Context(), clusterID, kubernetesAlertStateQuery{
		Status:       c.Query("status"),
		ResourceType: c.Query("resourceType"),
		Metric:       c.Query("metric"),
		ResourceName: c.Query("resourceName"),
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取 Kubernetes 告警状态失败", "error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": gin.H{"items": states, "total": total}})
}

func (h *KubernetesAlertHandler) RunScan(c *gin.Context) {
	clusterID, ok := parseKubernetesAlertClusterIDParam(c)
	if !ok {
		return
	}
	if !h.requireClusterAccess(c, clusterID, k8sservice.ClusterGovernanceManage) {
		return
	}
	result := h.alertService.ScanCluster(c.Request.Context(), clusterID)
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "扫描完成", "data": result})
}

type KubernetesAlertService struct {
	db             *gorm.DB
	clusterService *k8sservice.ClusterService
	dispatcher     *monitorservice.AlertDispatcher
}

func NewKubernetesAlertService(clusterService *k8sservice.ClusterService, db *gorm.DB) *KubernetesAlertService {
	return &KubernetesAlertService{
		db:             db,
		clusterService: clusterService,
		dispatcher:     monitorservice.NewAlertDispatcher(db),
	}
}

type kubernetesAlertRuleQuery struct {
	ResourceType string
	Metric       string
	Enabled      string
}

type kubernetesAlertStateQuery struct {
	Status       string
	ResourceType string
	Metric       string
	ResourceName string
}

type KubernetesAlertScanResult struct {
	Rules     int      `json:"rules"`
	Evaluated int      `json:"evaluated"`
	Firing    int      `json:"firing"`
	Resolved  int      `json:"resolved"`
	Skipped   int      `json:"skipped"`
	Errors    []string `json:"errors"`
	StartedAt string   `json:"startedAt"`
	EndedAt   string   `json:"endedAt"`
}

func (s *KubernetesAlertService) ListRules(ctx context.Context, clusterID uint64, filter kubernetesAlertRuleQuery) ([]k8smodel.KubernetesAlertRule, int64, error) {
	query := s.db.WithContext(ctx).Model(&k8smodel.KubernetesAlertRule{}).Where("cluster_id = ?", clusterID)
	if filter.ResourceType != "" {
		query = query.Where("resource_type = ?", filter.ResourceType)
	}
	if filter.Metric != "" {
		query = query.Where("metric = ?", filter.Metric)
	}
	if filter.Enabled != "" {
		enabled := filter.Enabled == "true" || filter.Enabled == "1"
		query = query.Where("enabled = ?", enabled)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var rules []k8smodel.KubernetesAlertRule
	if err := query.Order("updated_at DESC").Find(&rules).Error; err != nil {
		return nil, 0, err
	}
	for i := range rules {
		decodeKubernetesAlertRuleChannelIDs(&rules[i])
	}
	return rules, total, nil
}

func (s *KubernetesAlertService) GetRule(ctx context.Context, clusterID uint64, ruleID uint) (*k8smodel.KubernetesAlertRule, error) {
	var rule k8smodel.KubernetesAlertRule
	if err := s.db.WithContext(ctx).Where("cluster_id = ? AND id = ?", clusterID, ruleID).First(&rule).Error; err != nil {
		return nil, err
	}
	decodeKubernetesAlertRuleChannelIDs(&rule)
	return &rule, nil
}

func (s *KubernetesAlertService) CreateRule(ctx context.Context, rule *k8smodel.KubernetesAlertRule) error {
	if err := normalizeAndValidateKubernetesAlertRule(rule); err != nil {
		return err
	}
	rule.ChannelIDs = sanitizeKubernetesAlertChannelIDs(rule.ChannelIDs)
	rule.ChannelIDsJSON = encodeKubernetesAlertRuleChannelIDs(rule.ChannelIDs)
	return s.db.WithContext(ctx).Create(rule).Error
}

func (s *KubernetesAlertService) UpdateRule(ctx context.Context, clusterID uint64, ruleID uint, req *k8smodel.KubernetesAlertRule) (*k8smodel.KubernetesAlertRule, error) {
	rule, err := s.GetRule(ctx, clusterID, ruleID)
	if err != nil {
		return nil, err
	}

	rule.Name = req.Name
	rule.ResourceType = req.ResourceType
	rule.Namespace = req.Namespace
	rule.Kind = req.Kind
	rule.ResourceName = req.ResourceName
	rule.Metric = req.Metric
	rule.Operator = req.Operator
	rule.Threshold = req.Threshold
	rule.DurationSeconds = req.DurationSeconds
	rule.AlertInterval = req.AlertInterval
	rule.Severity = req.Severity
	rule.Enabled = req.Enabled
	rule.Description = req.Description
	rule.ChannelIDs = req.ChannelIDs

	if err := normalizeAndValidateKubernetesAlertRule(rule); err != nil {
		return nil, err
	}
	rule.ChannelIDs = sanitizeKubernetesAlertChannelIDs(rule.ChannelIDs)
	rule.ChannelIDsJSON = encodeKubernetesAlertRuleChannelIDs(rule.ChannelIDs)
	if err := s.db.WithContext(ctx).Save(rule).Error; err != nil {
		return nil, err
	}
	decodeKubernetesAlertRuleChannelIDs(rule)
	return rule, nil
}

func (s *KubernetesAlertService) DeleteRule(ctx context.Context, clusterID uint64, ruleID uint) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("cluster_id = ? AND id = ?", clusterID, ruleID).Delete(&k8smodel.KubernetesAlertRule{}).Error; err != nil {
			return err
		}
		return tx.Where("cluster_id = ? AND rule_id = ?", clusterID, ruleID).Delete(&k8smodel.KubernetesAlertState{}).Error
	})
}

func (s *KubernetesAlertService) GetStats(ctx context.Context, clusterID uint64) (map[string]int64, error) {
	var total, enabled, firing, resolved int64
	if err := s.db.WithContext(ctx).Model(&k8smodel.KubernetesAlertRule{}).Where("cluster_id = ?", clusterID).Count(&total).Error; err != nil {
		return nil, err
	}
	if err := s.db.WithContext(ctx).Model(&k8smodel.KubernetesAlertRule{}).Where("cluster_id = ? AND enabled = ?", clusterID, true).Count(&enabled).Error; err != nil {
		return nil, err
	}
	if err := s.db.WithContext(ctx).Model(&k8smodel.KubernetesAlertState{}).Where("cluster_id = ? AND status = ?", clusterID, k8smodel.KubernetesAlertStateFiring).Count(&firing).Error; err != nil {
		return nil, err
	}
	if err := s.db.WithContext(ctx).Model(&k8smodel.KubernetesAlertState{}).Where("cluster_id = ? AND status = ?", clusterID, k8smodel.KubernetesAlertStateResolved).Count(&resolved).Error; err != nil {
		return nil, err
	}
	return map[string]int64{
		"total":    total,
		"enabled":  enabled,
		"disabled": total - enabled,
		"firing":   firing,
		"resolved": resolved,
	}, nil
}

func (s *KubernetesAlertService) ListStates(ctx context.Context, clusterID uint64, filter kubernetesAlertStateQuery) ([]k8smodel.KubernetesAlertState, int64, error) {
	query := s.db.WithContext(ctx).Model(&k8smodel.KubernetesAlertState{}).Where("cluster_id = ?", clusterID)
	if filter.Status != "" {
		query = query.Where("status = ?", filter.Status)
	}
	if filter.ResourceType != "" {
		query = query.Where("resource_type = ?", filter.ResourceType)
	}
	if filter.Metric != "" {
		query = query.Where("metric = ?", filter.Metric)
	}
	if filter.ResourceName != "" {
		query = query.Where("resource_name = ?", filter.ResourceName)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var states []k8smodel.KubernetesAlertState
	if err := query.Order("updated_at DESC").Find(&states).Error; err != nil {
		return nil, 0, err
	}
	return states, total, nil
}

func (s *KubernetesAlertService) CheckRules(ctx context.Context) KubernetesAlertScanResult {
	return s.scan(ctx, 0)
}

func (s *KubernetesAlertService) ScanCluster(ctx context.Context, clusterID uint64) KubernetesAlertScanResult {
	return s.scan(ctx, clusterID)
}

func (s *KubernetesAlertService) scan(ctx context.Context, clusterID uint64) KubernetesAlertScanResult {
	startedAt := time.Now()
	result := KubernetesAlertScanResult{
		StartedAt: startedAt.Format(time.RFC3339),
		Errors:    []string{},
	}

	query := s.db.WithContext(ctx).Where("enabled = ?", true)
	if clusterID > 0 {
		query = query.Where("cluster_id = ?", clusterID)
	}
	var rules []k8smodel.KubernetesAlertRule
	if err := query.Find(&rules).Error; err != nil {
		result.Errors = append(result.Errors, err.Error())
		result.EndedAt = time.Now().Format(time.RFC3339)
		return result
	}
	result.Rules = len(rules)

	for i := range rules {
		rule := &rules[i]
		decodeKubernetesAlertRuleChannelIDs(rule)
		if err := normalizeAndValidateKubernetesAlertRule(rule); err != nil {
			result.Skipped++
			result.Errors = append(result.Errors, fmt.Sprintf("rule %d: %s", rule.ID, err.Error()))
			continue
		}

		evalCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		evaluations, err := s.evaluateRule(evalCtx, rule)
		cancel()
		if err != nil {
			result.Skipped++
			result.Errors = append(result.Errors, fmt.Sprintf("rule %d: %s", rule.ID, err.Error()))
			continue
		}

		for _, evaluation := range evaluations {
			result.Evaluated++
			status, err := s.applyEvaluation(ctx, rule, evaluation)
			if err != nil {
				result.Errors = append(result.Errors, fmt.Sprintf("rule %d %s: %s", rule.ID, evaluation.ResourceName, err.Error()))
				continue
			}
			switch status {
			case k8smodel.KubernetesAlertStateFiring:
				result.Firing++
			case k8smodel.KubernetesAlertStateResolved:
				result.Resolved++
			}
		}
	}

	result.EndedAt = time.Now().Format(time.RFC3339)
	return result
}

type kubernetesAlertEvaluation struct {
	Fingerprint     string
	ClusterID       uint64
	ClusterName     string
	ResourceType    string
	Namespace       string
	Kind            string
	ResourceName    string
	ResourceTarget  string
	Metric          string
	AlertType       string
	CurrentValue    *float64
	ThresholdValue  *float64
	Firing          bool
	Message         string
	RecoveryMessage string
}

type prometheusInstantVectorData struct {
	ResultType string `json:"resultType"`
	Result     []struct {
		Metric map[string]string `json:"metric"`
		Value  []any             `json:"value"`
	} `json:"result"`
}

type prometheusVectorSample struct {
	Metric map[string]string
	Value  float64
}

func (s *KubernetesAlertService) evaluateRule(ctx context.Context, rule *k8smodel.KubernetesAlertRule) ([]kubernetesAlertEvaluation, error) {
	clusterName := s.getClusterDisplayName(ctx, rule.ClusterID)

	switch rule.Metric {
	case k8smodel.KubernetesAlertMetricNodeReady:
		return s.evaluateNodeReady(ctx, rule, clusterName)
	case k8smodel.KubernetesAlertMetricCPUUsage, k8smodel.KubernetesAlertMetricMemoryUsage:
		return s.evaluateNodeUsage(ctx, rule, clusterName)
	case k8smodel.KubernetesAlertMetricRestartCount:
		return s.evaluatePodRestartIncrease(ctx, rule, clusterName)
	case k8smodel.KubernetesAlertMetricUnavailableReplicas:
		return s.evaluateWorkloadUnavailableReplicas(ctx, rule, clusterName)
	case k8smodel.KubernetesAlertMetricTargetUp:
		return s.evaluatePrometheusTargetDown(ctx, rule, clusterName)
	default:
		return nil, fmt.Errorf("不支持的 Kubernetes 告警指标: %s", rule.Metric)
	}
}

func (s *KubernetesAlertService) evaluateNodeReady(ctx context.Context, rule *k8smodel.KubernetesAlertRule, clusterName string) ([]kubernetesAlertEvaluation, error) {
	clientset, err := s.clusterService.GetCachedClientset(ctx, uint(rule.ClusterID))
	if err != nil {
		return nil, fmt.Errorf("获取集群客户端失败: %w", err)
	}

	var nodes []corev1.Node
	if strings.TrimSpace(rule.ResourceName) != "" {
		node, err := clientset.CoreV1().Nodes().Get(ctx, rule.ResourceName, metav1.GetOptions{})
		if err != nil {
			return nil, err
		}
		nodes = append(nodes, *node)
	} else {
		list, err := clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil, err
		}
		nodes = list.Items
	}

	evaluations := make([]kubernetesAlertEvaluation, 0, len(nodes))
	for i := range nodes {
		node := nodes[i]
		ready := isNodeReady(&node)
		current := 0.0
		if ready {
			current = 1
		}
		threshold := 1.0
		firing := !ready
		evaluations = append(evaluations, kubernetesAlertEvaluation{
			Fingerprint:     buildKubernetesAlertFingerprint(rule, node.Name),
			ClusterID:       rule.ClusterID,
			ClusterName:     clusterName,
			ResourceType:    k8smodel.KubernetesAlertResourceNode,
			ResourceName:    node.Name,
			ResourceTarget:  buildKubernetesAlertResourceTarget(rule.ClusterID, "node", node.Name),
			Metric:          rule.Metric,
			AlertType:       "kubernetes_node_not_ready",
			CurrentValue:    &current,
			ThresholdValue:  &threshold,
			Firing:          firing,
			Message:         fmt.Sprintf("Kubernetes 集群 %s 节点 %s NotReady", clusterName, node.Name),
			RecoveryMessage: fmt.Sprintf("Kubernetes 集群 %s 节点 %s 已恢复 Ready", clusterName, node.Name),
		})
	}
	return evaluations, nil
}

func (s *KubernetesAlertService) evaluateNodeUsage(ctx context.Context, rule *k8smodel.KubernetesAlertRule, clusterName string) ([]kubernetesAlertEvaluation, error) {
	if rule.Threshold == nil {
		return nil, fmt.Errorf("指标 %s 必须配置阈值", rule.Metric)
	}

	clientset, err := s.clusterService.GetCachedClientset(ctx, uint(rule.ClusterID))
	if err != nil {
		return nil, fmt.Errorf("获取集群客户端失败: %w", err)
	}
	metricsClient, err := s.clusterService.GetCachedMetricsClientset(ctx, uint(rule.ClusterID))
	if err != nil {
		return nil, fmt.Errorf("获取 Metrics API 客户端失败: %w", err)
	}

	nodeList, err := clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	metricsList, err := metricsClient.MetricsV1beta1().NodeMetricses().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("Metrics API 查询失败: %w", err)
	}
	metricsByNode := make(map[string]corev1.ResourceList, len(metricsList.Items))
	for _, item := range metricsList.Items {
		metricsByNode[item.Name] = item.Usage
	}

	evaluations := make([]kubernetesAlertEvaluation, 0, len(nodeList.Items))
	for i := range nodeList.Items {
		node := nodeList.Items[i]
		if strings.TrimSpace(rule.ResourceName) != "" && rule.ResourceName != node.Name {
			continue
		}
		usage, ok := metricsByNode[node.Name]
		if !ok {
			continue
		}

		current, ok := computeNodeUsagePercent(&node, usage, rule.Metric)
		if !ok {
			continue
		}
		threshold := *rule.Threshold
		firing := compareKubernetesAlertValue(current, threshold, rule.Operator)
		metricLabel := "CPU"
		alertType := "kubernetes_node_cpu_high"
		if rule.Metric == k8smodel.KubernetesAlertMetricMemoryUsage {
			metricLabel = "内存"
			alertType = "kubernetes_node_memory_high"
		}
		evaluations = append(evaluations, kubernetesAlertEvaluation{
			Fingerprint:     buildKubernetesAlertFingerprint(rule, node.Name),
			ClusterID:       rule.ClusterID,
			ClusterName:     clusterName,
			ResourceType:    k8smodel.KubernetesAlertResourceNode,
			ResourceName:    node.Name,
			ResourceTarget:  buildKubernetesAlertResourceTarget(rule.ClusterID, "node", node.Name),
			Metric:          rule.Metric,
			AlertType:       alertType,
			CurrentValue:    &current,
			ThresholdValue:  &threshold,
			Firing:          firing,
			Message:         fmt.Sprintf("Kubernetes 集群 %s 节点 %s %s 使用率 %.2f%%，阈值 %.2f%%", clusterName, node.Name, metricLabel, current, threshold),
			RecoveryMessage: fmt.Sprintf("Kubernetes 集群 %s 节点 %s %s 使用率已恢复，当前 %.2f%%，阈值 %.2f%%", clusterName, node.Name, metricLabel, current, threshold),
		})
	}
	return evaluations, nil
}

func (s *KubernetesAlertService) evaluatePodRestartIncrease(ctx context.Context, rule *k8smodel.KubernetesAlertRule, clusterName string) ([]kubernetesAlertEvaluation, error) {
	clientset, candidate, err := s.boundPrometheusClient(ctx, rule.ClusterID)
	if err != nil {
		return nil, err
	}

	matchers := []string{}
	if rule.Namespace != "" {
		matchers = append(matchers, kubernetesAlertMatcher("namespace", rule.Namespace))
	}
	if rule.ResourceName != "" {
		matchers = append(matchers, kubernetesAlertMatcher("pod", rule.ResourceName))
	}
	selector := prometheusMetricSelector("kube_pod_container_status_restarts_total", matchers)
	query := fmt.Sprintf(`sum by (namespace,pod) (increase(%s[15m]))`, selector)
	samples, err := s.prometheusInstantVector(ctx, clientset, candidate, query)
	if err != nil {
		return nil, fmt.Errorf("Prometheus 查询 Pod 重启指标失败: %w", err)
	}

	threshold := kubernetesAlertThreshold(rule, 0)
	evaluations := make([]kubernetesAlertEvaluation, 0, len(samples))
	for _, sample := range samples {
		namespace := strings.TrimSpace(sample.Metric["namespace"])
		podName := strings.TrimSpace(sample.Metric["pod"])
		if namespace == "" || podName == "" {
			continue
		}
		current := roundMetric(sample.Value)
		firing := compareKubernetesAlertValue(current, threshold, rule.Operator)
		evaluations = append(evaluations, kubernetesAlertEvaluation{
			Fingerprint:     buildKubernetesAlertFingerprintFor(rule, namespace, "", podName),
			ClusterID:       rule.ClusterID,
			ClusterName:     clusterName,
			ResourceType:    k8smodel.KubernetesAlertResourcePod,
			Namespace:       namespace,
			ResourceName:    podName,
			ResourceTarget:  buildKubernetesAlertNamespacedResourceTarget(rule.ClusterID, namespace, "pod", "", podName),
			Metric:          rule.Metric,
			AlertType:       "kubernetes_pod_restarts_high",
			CurrentValue:    &current,
			ThresholdValue:  &threshold,
			Firing:          firing,
			Message:         fmt.Sprintf("Kubernetes 集群 %s Pod %s/%s 15 分钟内重启增加 %.0f 次，阈值 %.0f 次", clusterName, namespace, podName, current, threshold),
			RecoveryMessage: fmt.Sprintf("Kubernetes 集群 %s Pod %s/%s 重启增长已恢复，当前 %.0f 次，阈值 %.0f 次", clusterName, namespace, podName, current, threshold),
		})
	}
	return evaluations, nil
}

func (s *KubernetesAlertService) evaluateWorkloadUnavailableReplicas(ctx context.Context, rule *k8smodel.KubernetesAlertRule, clusterName string) ([]kubernetesAlertEvaluation, error) {
	clientset, candidate, err := s.boundPrometheusClient(ctx, rule.ClusterID)
	if err != nil {
		return nil, err
	}

	threshold := kubernetesAlertThreshold(rule, 0)
	evaluations := []kubernetesAlertEvaluation{}
	for _, kind := range workloadKindsForRule(rule.Kind) {
		query, resourceLabel, ok := workloadUnavailableQuery(kind, rule.Namespace, rule.ResourceName)
		if !ok {
			continue
		}
		samples, err := s.prometheusInstantVector(ctx, clientset, candidate, query)
		if err != nil {
			return nil, fmt.Errorf("Prometheus 查询 %s 不可用副本失败: %w", kind, err)
		}
		for _, sample := range samples {
			namespace := strings.TrimSpace(sample.Metric["namespace"])
			name := strings.TrimSpace(sample.Metric[resourceLabel])
			if namespace == "" || name == "" {
				continue
			}
			current := roundMetric(sample.Value)
			firing := compareKubernetesAlertValue(current, threshold, rule.Operator)
			evaluations = append(evaluations, kubernetesAlertEvaluation{
				Fingerprint:     buildKubernetesAlertFingerprintFor(rule, namespace, kind, name),
				ClusterID:       rule.ClusterID,
				ClusterName:     clusterName,
				ResourceType:    k8smodel.KubernetesAlertResourceWorkload,
				Namespace:       namespace,
				Kind:            kind,
				ResourceName:    name,
				ResourceTarget:  buildKubernetesAlertNamespacedResourceTarget(rule.ClusterID, namespace, "workload", kind, name),
				Metric:          rule.Metric,
				AlertType:       "kubernetes_workload_unavailable_replicas",
				CurrentValue:    &current,
				ThresholdValue:  &threshold,
				Firing:          firing,
				Message:         fmt.Sprintf("Kubernetes 集群 %s 工作负载 %s %s/%s 不可用副本 %.0f 个，阈值 %.0f 个", clusterName, kind, namespace, name, current, threshold),
				RecoveryMessage: fmt.Sprintf("Kubernetes 集群 %s 工作负载 %s %s/%s 不可用副本已恢复，当前 %.0f 个，阈值 %.0f 个", clusterName, kind, namespace, name, current, threshold),
			})
		}
	}
	return evaluations, nil
}

func (s *KubernetesAlertService) evaluatePrometheusTargetDown(ctx context.Context, rule *k8smodel.KubernetesAlertRule, clusterName string) ([]kubernetesAlertEvaluation, error) {
	clientset, candidate, err := s.boundPrometheusClient(ctx, rule.ClusterID)
	if err != nil {
		return nil, err
	}

	samples, err := s.prometheusInstantVector(ctx, clientset, candidate, `count(up == 0)`)
	if err != nil {
		return nil, fmt.Errorf("Prometheus 查询 Target 状态失败: %w", err)
	}
	current := 0.0
	if len(samples) > 0 {
		current = roundMetric(samples[0].Value)
	}
	threshold := kubernetesAlertThreshold(rule, 0)
	firing := compareKubernetesAlertValue(current, threshold, rule.Operator)
	return []kubernetesAlertEvaluation{{
		Fingerprint:     buildKubernetesAlertFingerprintFor(rule, "", "", "prometheus-targets"),
		ClusterID:       rule.ClusterID,
		ClusterName:     clusterName,
		ResourceType:    k8smodel.KubernetesAlertResourceCluster,
		ResourceName:    clusterName,
		ResourceTarget:  buildKubernetesAlertResourceTarget(rule.ClusterID, "prometheus", "targets"),
		Metric:          rule.Metric,
		AlertType:       "kubernetes_target_down",
		CurrentValue:    &current,
		ThresholdValue:  &threshold,
		Firing:          firing,
		Message:         fmt.Sprintf("Kubernetes 集群 %s Prometheus 存在 %.0f 个 Down Target，阈值 %.0f 个", clusterName, current, threshold),
		RecoveryMessage: fmt.Sprintf("Kubernetes 集群 %s Prometheus Down Target 已恢复，当前 %.0f 个，阈值 %.0f 个", clusterName, current, threshold),
	}}, nil
}

func (s *KubernetesAlertService) boundPrometheusClient(ctx context.Context, clusterID uint64) (*kubernetes.Clientset, prometheusServiceCandidate, error) {
	binding, candidate, err := s.loadBoundPrometheusCandidate(ctx, clusterID)
	if err != nil {
		return nil, prometheusServiceCandidate{}, err
	}
	if binding == nil || !binding.Bound {
		return nil, prometheusServiceCandidate{}, fmt.Errorf("当前集群未绑定 Prometheus")
	}
	clientset, err := s.clusterService.GetCachedClientset(ctx, uint(clusterID))
	if err != nil {
		return nil, prometheusServiceCandidate{}, fmt.Errorf("获取集群客户端失败: %w", err)
	}
	return clientset, candidate, nil
}

func (s *KubernetesAlertService) loadBoundPrometheusCandidate(ctx context.Context, clusterID uint64) (*prometheusBindingConfig, prometheusServiceCandidate, error) {
	cfg, found, err := s.loadPrometheusBindingConfigByAddonKey(ctx, clusterID, addonKeyPrometheusDatasource)
	if err != nil {
		return nil, prometheusServiceCandidate{}, err
	}
	if found {
		if cfg.Prometheus == nil || !cfg.Prometheus.Bound {
			return nil, prometheusServiceCandidate{}, nil
		}
		return cfg.Prometheus, cfg.Prometheus.prometheusServiceCandidate(), nil
	}
	cfg, found, err = s.loadPrometheusBindingConfigByAddonKey(ctx, clusterID, addonKeyMonitoring)
	if err != nil || !found {
		return nil, prometheusServiceCandidate{}, err
	}
	if cfg.Prometheus == nil || !cfg.Prometheus.Bound {
		return nil, prometheusServiceCandidate{}, nil
	}
	return cfg.Prometheus, cfg.Prometheus.prometheusServiceCandidate(), nil
}

func (s *KubernetesAlertService) loadPrometheusBindingConfigByAddonKey(ctx context.Context, clusterID uint64, addonKey string) (monitoringAddonConfig, bool, error) {
	var addon k8smodel.ClusterAddon
	err := s.db.WithContext(ctx).
		Where("cluster_id = ? AND addon_key = ? AND deleted_at IS NULL", clusterID, addonKey).
		First(&addon).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return monitoringAddonConfig{}, false, nil
		}
		return monitoringAddonConfig{}, false, err
	}
	var cfg monitoringAddonConfig
	if strings.TrimSpace(addon.ConfigJSON) != "" {
		if err := json.Unmarshal([]byte(addon.ConfigJSON), &cfg); err != nil {
			return monitoringAddonConfig{}, false, err
		}
	}
	return cfg, true, nil
}

func (s *KubernetesAlertService) prometheusInstantVector(ctx context.Context, clientset *kubernetes.Clientset, candidate prometheusServiceCandidate, query string) ([]prometheusVectorSample, error) {
	var data prometheusInstantVectorData
	if err := prometheusProxyAPI(ctx, clientset, candidate, "/api/v1/query", map[string]string{"query": query}, &data); err != nil {
		return nil, err
	}
	samples := make([]prometheusVectorSample, 0, len(data.Result))
	for _, item := range data.Result {
		if len(item.Value) < 2 {
			continue
		}
		value, ok := item.Value[1].(string)
		if !ok {
			continue
		}
		parsed, err := strconv.ParseFloat(value, 64)
		if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) {
			continue
		}
		samples = append(samples, prometheusVectorSample{
			Metric: item.Metric,
			Value:  parsed,
		})
	}
	return samples, nil
}

func (s *KubernetesAlertService) applyEvaluation(ctx context.Context, rule *k8smodel.KubernetesAlertRule, evaluation kubernetesAlertEvaluation) (string, error) {
	now := time.Now()
	var state k8smodel.KubernetesAlertState
	err := s.db.WithContext(ctx).Where("fingerprint = ?", evaluation.Fingerprint).First(&state).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		state = k8smodel.KubernetesAlertState{
			RuleID:       rule.ID,
			Fingerprint:  evaluation.Fingerprint,
			ClusterID:    evaluation.ClusterID,
			ResourceType: evaluation.ResourceType,
			Namespace:    evaluation.Namespace,
			Kind:         evaluation.Kind,
			ResourceName: evaluation.ResourceName,
			Metric:       evaluation.Metric,
			Status:       k8smodel.KubernetesAlertStateResolved,
		}
	} else if err != nil {
		return "", err
	}

	if evaluation.Firing {
		return s.applyFiringEvaluation(ctx, rule, evaluation, &state, errors.Is(err, gorm.ErrRecordNotFound), now)
	}
	return s.applyResolvedEvaluation(ctx, rule, evaluation, &state, errors.Is(err, gorm.ErrRecordNotFound), now)
}

func (s *KubernetesAlertService) applyFiringEvaluation(ctx context.Context, rule *k8smodel.KubernetesAlertRule, evaluation kubernetesAlertEvaluation, state *k8smodel.KubernetesAlertState, isNew bool, now time.Time) (string, error) {
	if isNew || state.Status != k8smodel.KubernetesAlertStateFiring {
		state.FirstTriggeredAt = &now
		state.LastSentAt = nil
	}
	state.Status = k8smodel.KubernetesAlertStateFiring
	state.LastTriggeredAt = &now
	state.LastValue = evaluation.CurrentValue
	state.ThresholdValue = evaluation.ThresholdValue
	state.Message = evaluation.Message

	if isNew {
		if err := s.db.WithContext(ctx).Create(state).Error; err != nil {
			return "", err
		}
	} else if err := s.db.WithContext(ctx).Save(state).Error; err != nil {
		return "", err
	}

	if rule.DurationSeconds > 0 && state.FirstTriggeredAt != nil && now.Sub(*state.FirstTriggeredAt) < time.Duration(rule.DurationSeconds)*time.Second {
		return k8smodel.KubernetesAlertStateFiring, nil
	}
	if state.LastSentAt != nil && now.Sub(*state.LastSentAt) < time.Duration(rule.AlertInterval)*time.Second {
		return k8smodel.KubernetesAlertStateFiring, nil
	}

	message := buildKubernetesMonitorAlertMessage(rule, evaluation, k8smodel.KubernetesAlertStateFiring)
	channelSummary, err := s.dispatcher.Dispatch(message, rule.ChannelIDs...)
	status := "success"
	errorMsg := ""
	if err != nil {
		status = "failed"
		errorMsg = err.Error()
	}
	state.LastSentAt = &now
	s.writeAlertLog(ctx, rule, evaluation, message, status, channelSummary, errorMsg)
	return k8smodel.KubernetesAlertStateFiring, s.db.WithContext(ctx).Save(state).Error
}

func (s *KubernetesAlertService) applyResolvedEvaluation(ctx context.Context, rule *k8smodel.KubernetesAlertRule, evaluation kubernetesAlertEvaluation, state *k8smodel.KubernetesAlertState, isNew bool, now time.Time) (string, error) {
	if isNew {
		return "", nil
	}
	if state.Status != k8smodel.KubernetesAlertStateFiring {
		state.LastValue = evaluation.CurrentValue
		state.ThresholdValue = evaluation.ThresholdValue
		return "", s.db.WithContext(ctx).Save(state).Error
	}

	state.Status = k8smodel.KubernetesAlertStateResolved
	state.LastResolvedAt = &now
	state.LastValue = evaluation.CurrentValue
	state.ThresholdValue = evaluation.ThresholdValue
	state.Message = evaluation.RecoveryMessage

	if state.LastSentAt != nil {
		message := buildKubernetesMonitorAlertMessage(rule, evaluation, k8smodel.KubernetesAlertStateResolved)
		message.Message = evaluation.RecoveryMessage
		channelSummary, err := s.dispatcher.Dispatch(message, rule.ChannelIDs...)
		status := "success"
		errorMsg := ""
		if err != nil {
			status = "failed"
			errorMsg = err.Error()
		}
		s.writeAlertLog(ctx, rule, evaluation, message, status, channelSummary, errorMsg)
	}
	return k8smodel.KubernetesAlertStateResolved, s.db.WithContext(ctx).Save(state).Error
}

func (s *KubernetesAlertService) writeAlertLog(ctx context.Context, rule *k8smodel.KubernetesAlertRule, evaluation kubernetesAlertEvaluation, message monitorservice.AlertMessage, status, channel, errorMsg string) {
	alertLog := &monitormodel.AlertLog{
		AlertType:       message.AlertType,
		ResourceType:    evaluation.ResourceType,
		ResourceID:      0,
		ResourceName:    evaluation.ResourceName,
		ResourceTarget:  evaluation.ResourceTarget,
		Metric:          evaluation.Metric,
		Severity:        firstNonEmptyKubernetesAlertValue(rule.Severity, "warning"),
		CurrentValue:    evaluation.CurrentValue,
		ThresholdValue:  evaluation.ThresholdValue,
		AlertRuleID:     &rule.ID,
		DomainMonitorID: 0,
		Domain:          firstNonEmptyKubernetesAlertValue(evaluation.ResourceTarget, evaluation.ResourceName, evaluation.ClusterName),
		Status:          status,
		Message:         message.Message,
		ChannelType:     channel,
		ErrorMsg:        errorMsg,
		SentAt:          time.Now(),
	}
	_ = s.db.WithContext(ctx).Create(alertLog).Error
}

func (s *KubernetesAlertService) getClusterDisplayName(ctx context.Context, clusterID uint64) string {
	var cluster datamodel.Cluster
	if err := s.db.WithContext(ctx).First(&cluster, uint(clusterID)).Error; err != nil {
		return fmt.Sprintf("cluster-%d", clusterID)
	}
	return firstNonEmptyKubernetesAlertValue(cluster.Alias, cluster.Name, fmt.Sprintf("cluster-%d", clusterID))
}

func normalizeAndValidateKubernetesAlertRule(rule *k8smodel.KubernetesAlertRule) error {
	rule.Name = strings.TrimSpace(rule.Name)
	rule.ResourceType = strings.TrimSpace(rule.ResourceType)
	rule.Namespace = strings.TrimSpace(rule.Namespace)
	rule.Kind = strings.TrimSpace(rule.Kind)
	rule.ResourceName = strings.TrimSpace(rule.ResourceName)
	rule.Metric = strings.TrimSpace(rule.Metric)
	rule.Operator = strings.TrimSpace(rule.Operator)
	rule.Severity = strings.TrimSpace(rule.Severity)
	rule.Description = strings.TrimSpace(rule.Description)

	if rule.ClusterID == 0 {
		return fmt.Errorf("clusterId 不能为空")
	}
	if rule.Name == "" {
		return fmt.Errorf("规则名称不能为空")
	}
	if rule.ResourceType == "" {
		rule.ResourceType = k8smodel.KubernetesAlertResourceNode
	}
	if rule.Severity == "" {
		rule.Severity = "warning"
	}
	if rule.AlertInterval <= 0 {
		rule.AlertInterval = 600
	}
	if rule.Operator == "" {
		rule.Operator = ">"
	}

	switch rule.Metric {
	case k8smodel.KubernetesAlertMetricNodeReady:
		rule.ResourceType = k8smodel.KubernetesAlertResourceNode
		rule.Operator = "=="
	case k8smodel.KubernetesAlertMetricCPUUsage, k8smodel.KubernetesAlertMetricMemoryUsage:
		rule.ResourceType = k8smodel.KubernetesAlertResourceNode
		if rule.Threshold == nil {
			return fmt.Errorf("指标 %s 必须配置阈值", rule.Metric)
		}
	case k8smodel.KubernetesAlertMetricRestartCount:
		rule.ResourceType = k8smodel.KubernetesAlertResourcePod
		setKubernetesAlertDefaultThreshold(rule, 0)
	case k8smodel.KubernetesAlertMetricUnavailableReplicas:
		rule.ResourceType = k8smodel.KubernetesAlertResourceWorkload
		if rule.Kind != "" {
			rule.Kind = normalizeWorkloadKind(rule.Kind)
			if len(workloadKindsForRule(rule.Kind)) == 0 {
				return fmt.Errorf("不支持的工作负载类型: %s", rule.Kind)
			}
		}
		setKubernetesAlertDefaultThreshold(rule, 0)
	case k8smodel.KubernetesAlertMetricTargetUp:
		rule.ResourceType = k8smodel.KubernetesAlertResourceCluster
		setKubernetesAlertDefaultThreshold(rule, 0)
	default:
		return fmt.Errorf("不支持的 Kubernetes 告警指标: %s", rule.Metric)
	}

	if !isValidKubernetesAlertOperator(rule.Operator) {
		return fmt.Errorf("不支持的比较操作符: %s", rule.Operator)
	}
	return nil
}

func isNodeReady(node *corev1.Node) bool {
	for _, condition := range node.Status.Conditions {
		if condition.Type == corev1.NodeReady {
			return condition.Status == corev1.ConditionTrue
		}
	}
	return false
}

func computeNodeUsagePercent(node *corev1.Node, usage corev1.ResourceList, metric string) (float64, bool) {
	switch metric {
	case k8smodel.KubernetesAlertMetricCPUUsage:
		allocatable := node.Status.Allocatable.Cpu().MilliValue()
		if allocatable <= 0 {
			return 0, false
		}
		return float64(usage.Cpu().MilliValue()) / float64(allocatable) * 100, true
	case k8smodel.KubernetesAlertMetricMemoryUsage:
		allocatable := node.Status.Allocatable.Memory().Value()
		if allocatable <= 0 {
			return 0, false
		}
		return float64(usage.Memory().Value()) / float64(allocatable) * 100, true
	default:
		return 0, false
	}
}

func setKubernetesAlertDefaultThreshold(rule *k8smodel.KubernetesAlertRule, fallback float64) {
	if rule.Threshold != nil {
		return
	}
	value := fallback
	rule.Threshold = &value
}

func kubernetesAlertThreshold(rule *k8smodel.KubernetesAlertRule, fallback float64) float64 {
	if rule.Threshold == nil {
		return fallback
	}
	return *rule.Threshold
}

func prometheusMetricSelector(metric string, matchers []string) string {
	if len(matchers) == 0 {
		return metric
	}
	return fmt.Sprintf(`%s{%s}`, metric, strings.Join(matchers, ","))
}

func kubernetesAlertMatcher(label, value string) string {
	return fmt.Sprintf(`%s="%s"`, sanitizePrometheusLabelName(label), escapePrometheusLabelValue(value))
}

func workloadKindsForRule(kind string) []string {
	if strings.TrimSpace(kind) == "" {
		return []string{"Deployment", "StatefulSet", "DaemonSet"}
	}
	normalized := normalizeWorkloadKind(kind)
	switch normalized {
	case "Deployment", "StatefulSet", "DaemonSet":
		return []string{normalized}
	default:
		return []string{}
	}
}

func workloadUnavailableQuery(kind, namespace, name string) (string, string, bool) {
	label := ""
	metric := ""
	readyMetric := ""
	switch kind {
	case "Deployment":
		label = "deployment"
		metric = "kube_deployment_status_replicas_unavailable"
	case "StatefulSet":
		label = "statefulset"
		metric = "kube_statefulset_replicas"
		readyMetric = "kube_statefulset_status_replicas_ready"
	case "DaemonSet":
		label = "daemonset"
		metric = "kube_daemonset_status_desired_number_scheduled"
		readyMetric = "kube_daemonset_status_number_ready"
	default:
		return "", "", false
	}

	matchers := []string{}
	if namespace != "" {
		matchers = append(matchers, kubernetesAlertMatcher("namespace", namespace))
	}
	if name != "" {
		matchers = append(matchers, kubernetesAlertMatcher(label, name))
	}
	if kind == "Deployment" {
		return fmt.Sprintf(`sum by (namespace,%s) (%s)`, label, prometheusMetricSelector(metric, matchers)), label, true
	}
	return fmt.Sprintf(
		`sum by (namespace,%s) (%s) - sum by (namespace,%s) (%s)`,
		label,
		prometheusMetricSelector(metric, matchers),
		label,
		prometheusMetricSelector(readyMetric, matchers),
	), label, true
}

func compareKubernetesAlertValue(current, threshold float64, operator string) bool {
	switch operator {
	case ">":
		return current > threshold
	case ">=":
		return current >= threshold
	case "<":
		return current < threshold
	case "<=":
		return current <= threshold
	case "==", "=":
		return current == threshold
	case "!=", "<>":
		return current != threshold
	default:
		return current > threshold
	}
}

func isValidKubernetesAlertOperator(operator string) bool {
	switch operator {
	case ">", ">=", "<", "<=", "==", "=", "!=", "<>":
		return true
	default:
		return false
	}
}

func buildKubernetesAlertFingerprint(rule *k8smodel.KubernetesAlertRule, resourceName string) string {
	return fmt.Sprintf("%d:%d:%s:%s:%s:%s:%s",
		rule.ID,
		rule.ClusterID,
		rule.ResourceType,
		rule.Namespace,
		rule.Kind,
		resourceName,
		rule.Metric,
	)
}

func buildKubernetesAlertFingerprintFor(rule *k8smodel.KubernetesAlertRule, namespace, kind, resourceName string) string {
	return fmt.Sprintf("%d:%d:%s:%s:%s:%s:%s",
		rule.ID,
		rule.ClusterID,
		rule.ResourceType,
		namespace,
		kind,
		resourceName,
		rule.Metric,
	)
}

func buildKubernetesAlertResourceTarget(clusterID uint64, resourceKind, resourceName string) string {
	return fmt.Sprintf("cluster/%d/%s/%s", clusterID, resourceKind, resourceName)
}

func buildKubernetesAlertNamespacedResourceTarget(clusterID uint64, namespace, resourceKind, kind, resourceName string) string {
	if kind != "" {
		return fmt.Sprintf("cluster/%d/namespace/%s/%s/%s/%s", clusterID, namespace, resourceKind, kind, resourceName)
	}
	return fmt.Sprintf("cluster/%d/namespace/%s/%s/%s", clusterID, namespace, resourceKind, resourceName)
}

func buildKubernetesMonitorAlertMessage(rule *k8smodel.KubernetesAlertRule, evaluation kubernetesAlertEvaluation, status string) monitorservice.AlertMessage {
	now := time.Now()
	messageText := evaluation.Message
	if status == k8smodel.KubernetesAlertStateResolved {
		messageText = evaluation.RecoveryMessage
	}
	message := monitorservice.AlertMessage{
		AlertType:      evaluation.AlertType,
		ResourceType:   evaluation.ResourceType,
		ResourceID:     0,
		ResourceName:   evaluation.ResourceName,
		ResourceTarget: evaluation.ResourceTarget,
		Metric:         evaluation.Metric,
		Severity:       firstNonEmptyKubernetesAlertValue(rule.Severity, "warning"),
		CurrentValue:   evaluation.CurrentValue,
		ThresholdValue: evaluation.ThresholdValue,
		AlertRuleID:    &rule.ID,
		Domain:         evaluation.ResourceTarget,
		Status:         status,
		Message:        messageText,
		Timestamp:      now.Format(time.RFC3339),
	}
	return message
}

func decodeKubernetesAlertRuleChannelIDs(rule *k8smodel.KubernetesAlertRule) {
	if rule == nil {
		return
	}
	raw := strings.TrimSpace(rule.ChannelIDsJSON)
	if raw == "" {
		rule.ChannelIDs = sanitizeKubernetesAlertChannelIDs(rule.ChannelIDs)
		return
	}
	var channelIDs []uint
	if err := json.Unmarshal([]byte(raw), &channelIDs); err != nil {
		rule.ChannelIDs = []uint{}
		return
	}
	rule.ChannelIDs = sanitizeKubernetesAlertChannelIDs(channelIDs)
}

func encodeKubernetesAlertRuleChannelIDs(channelIDs []uint) string {
	channelIDs = sanitizeKubernetesAlertChannelIDs(channelIDs)
	if len(channelIDs) == 0 {
		return "[]"
	}
	data, err := json.Marshal(channelIDs)
	if err != nil {
		return "[]"
	}
	return string(data)
}

func sanitizeKubernetesAlertChannelIDs(channelIDs []uint) []uint {
	if len(channelIDs) == 0 {
		return []uint{}
	}
	seen := make(map[uint]struct{}, len(channelIDs))
	result := make([]uint, 0, len(channelIDs))
	for _, channelID := range channelIDs {
		if channelID == 0 {
			continue
		}
		if _, ok := seen[channelID]; ok {
			continue
		}
		seen[channelID] = struct{}{}
		result = append(result, channelID)
	}
	return result
}

func firstNonEmptyKubernetesAlertValue(values ...string) string {
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			return value
		}
	}
	return ""
}

func parseKubernetesAlertClusterIDParam(c *gin.Context) (uint64, bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "无效的集群ID"})
		return 0, false
	}
	return id, true
}

func parseKubernetesAlertRuleIDParam(c *gin.Context) (uint, bool) {
	id, err := strconv.ParseUint(c.Param("ruleId"), 10, 64)
	if err != nil || id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "无效的规则ID"})
		return 0, false
	}
	return uint(id), true
}
