package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	biz "github.com/ydcloud-dy/opshub/internal/biz/aiops"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/kubernetes"
)

const k8sRevisionAnnotation = "deployment.kubernetes.io/revision"

type AIOpsK8sProvider struct {
	db         *gorm.DB
	clusters   *ClusterService
	operations *ResourceOperationService
	external   ExternalAssetResolver
	tracing    AIOpsTracingBridge
}

func NewAIOpsK8sProvider(db *gorm.DB, clusters *ClusterService, operations *ResourceOperationService, external ExternalAssetResolver) *AIOpsK8sProvider {
	return &AIOpsK8sProvider{
		db:         db,
		clusters:   clusters,
		operations: operations,
		external:   external,
	}
}

func (p *AIOpsK8sProvider) CollectK8sContext(
	ctx context.Context,
	actor biz.ActorContext,
	target biz.DiagnosisTarget,
	windowStart, windowEnd time.Time,
) (
	subjectTitle string,
	subjectStatus string,
	subjectMeta map[string]string,
	quickActions []biz.ActionLink,
	topo []biz.TopologyNode,
	l1 biz.LayerSummary,
	l2 biz.LayerSummary,
	l3 biz.LayerSummary,
	l5Partial []biz.EvidenceFact,
	nodeLink *biz.K8sNodeLink,
	err error,
) {
	subjectMeta = map[string]string{}
	l1 = biz.LayerSummary{Key: biz.LayerL1Instance, Title: biz.LayerTitle(biz.LayerL1Instance), Status: biz.LayerStatusHealthy}
	l2 = biz.LayerSummary{Key: biz.LayerL2Change, Title: biz.LayerTitle(biz.LayerL2Change), Status: biz.LayerStatusHealthy}
	l3 = biz.LayerSummary{Key: biz.LayerL3LogTrace, Title: biz.LayerTitle(biz.LayerL3LogTrace), Status: biz.LayerStatusHealthy}

	if p.clusters == nil {
		return "", "unknown", subjectMeta, nil, nil, l1, l2, l3, nil, nil, errors.New("Kubernetes 服务未初始化")
	}

	// If triggered from K8s Application Workbench (UUID), resolve application & primary bound K8s resource first
	var appExtraFacts []biz.EvidenceFact
	if appID := strings.TrimSpace(target.ApplicationID); appID != "" {
		appSvc := NewApplicationService(p.db, p.clusters, p.operations, p.external)
		appObj, getErr := appSvc.Get(ctx, actor.UserID, appID)
		if getErr != nil {
			return "", "unknown", subjectMeta, nil, nil, l1, l2, l3, nil, nil, getErr
		}
		subjectTitle = fmt.Sprintf("应用工作台 · %s", appObj.Name)
		subjectMeta["应用名称"] = appObj.Name
		if appObj.Environment != "" {
			subjectMeta["环境"] = appObj.Environment
		}
		tl, tlErr := appSvc.Timeline(ctx, actor.UserID, appID, model.EvidenceWindow{From: windowStart, To: windowEnd})
		if tlErr == nil && tl != nil {
			for _, b := range tl.Bindings {
				if b.Kind == "kubernetes" && b.Status == "ready" && b.ResourceRef != nil && target.ClusterID == 0 {
					target.ClusterID = b.ResourceRef.ClusterID
					target.Namespace = b.ResourceRef.Namespace
					target.ResourceKind = b.ResourceRef.Kind
					target.ResourceName = b.ResourceRef.Name
				}
			}
			for _, item := range tl.Items {
				ts := ""
				if item.EventTime != nil {
					ts = item.EventTime.Local().Format("15:04:05")
				}
				sev := "info"
				if item.Status == "failed" || item.Status == "degraded" || item.Status == "Warning" {
					sev = "warning"
				}
				appExtraFacts = append(appExtraFacts, biz.EvidenceFact{
					Layer:     biz.LayerL2Change,
					Timestamp: ts,
					Category:  "应用关联证据(" + item.Kind + ")",
					Severity:  sev,
					Title:     strings.TrimSpace(item.Title + " [" + item.Status + "]"),
				})
				if len(appExtraFacts) >= 8 {
					break
				}
			}
		}
		if target.ClusterID == 0 {
			l1.Status = biz.LayerStatusPartial
			l1.Headline = "应用当前尚未绑定就绪的 Kubernetes 资源"
			l2.Facts = append(l2.Facts, appExtraFacts...)
			if len(l2.Facts) > 0 {
				l2.Headline = fmt.Sprintf("应用证据时间线共捕获 %d 条记录", len(l2.Facts))
			} else {
				l2.Headline = "窗口期内未捕获应用变更或事件"
			}
			l3.Status = biz.LayerStatusNotConfigured
			l3.Headline = "未定位到关联 Pod 容器日志"
			return subjectTitle, "warning", subjectMeta, quickActions, topo, l1, l2, l3, nil, nil, nil
		}
	}

	if target.ClusterID == 0 {
		return "", "unknown", subjectMeta, nil, nil, l1, l2, l3, nil, nil, errors.New("缺少 Kubernetes 集群 ID")
	}

	// Enforce user's K8s RBAC via GetClientsetForUser
	clientset, csErr := p.clusters.GetClientsetForUser(ctx, target.ClusterID, actor.UserID)
	if csErr != nil {
		return "", "unknown", subjectMeta, nil, nil, l1, l2, l3, nil, nil, fmt.Errorf("无该集群访问权限或连接失败: %w", csErr)
	}
	clusterName := fmt.Sprintf("Cluster#%d", target.ClusterID)
	if cl, clErr := p.clusters.GetCluster(ctx, target.ClusterID); clErr == nil && cl != nil && cl.Name != "" {
		clusterName = cl.Name
	}
	subjectMeta["集群"] = clusterName

	// Trace / APM Topology / External Middleware Peer diagnosis scenario
	if target.Scenario == biz.ScenarioK8sTrace {
		return p.collectTraceScenario(ctx, actor, clientset, target.ClusterID, clusterName, target, windowStart, windowEnd)
	}

	// Node-only diagnosis scenario
	if target.Scenario == biz.ScenarioK8sNode || strings.EqualFold(target.ResourceKind, "Node") {
		nodeName := strings.TrimSpace(target.ResourceName)
		if nodeName == "" {
			return "", "unknown", subjectMeta, nil, nil, l1, l2, l3, nil, nil, errors.New("缺少节点名称")
		}
		return p.collectNodeScenario(ctx, clientset, target.ClusterID, clusterName, nodeName, windowStart, windowEnd)
	}

	ns := strings.TrimSpace(target.Namespace)
	if ns == "" {
		ns = "default"
	}
	subjectMeta["命名空间"] = ns
	kind := strings.TrimSpace(target.ResourceKind)
	if kind == "" {
		if target.Scenario == biz.ScenarioK8sWorkload {
			kind = "Deployment"
		} else {
			kind = "Pod"
		}
	}
	resName := strings.TrimSpace(target.ResourceName)
	if resName == "" {
		return "", "unknown", subjectMeta, nil, nil, l1, l2, l3, nil, nil, errors.New("缺少目标资源名称")
	}

	tL1Start := time.Now()
	var focusPod *corev1.Pod
	var ownerDeploy *appsv1.Deployment
	subjectStatus = "healthy"

	// Resolve target Pod or Workload -> Pod
	if strings.EqualFold(kind, "Pod") {
		pod, getErr := clientset.CoreV1().Pods(ns).Get(ctx, resName, metav1.GetOptions{})
		if getErr != nil {
			return "", "unknown", subjectMeta, nil, nil, l1, l2, l3, nil, nil, fmt.Errorf("读取 Pod %s/%s 失败: %w", ns, resName, getErr)
		}
		focusPod = pod
		if subjectTitle == "" {
			subjectTitle = fmt.Sprintf("Pod · %s", pod.Name)
		}
		ownerDeploy = resolveParentDeployment(ctx, clientset, pod)
	} else {
		if subjectTitle == "" {
			subjectTitle = fmt.Sprintf("%s · %s", kind, resName)
		}
		var selector labels.Selector
		switch strings.ToLower(kind) {
		case "deployment", "deploy":
			dep, depErr := clientset.AppsV1().Deployments(ns).Get(ctx, resName, metav1.GetOptions{})
			if depErr != nil {
				return "", "unknown", subjectMeta, nil, nil, l1, l2, l3, nil, nil, fmt.Errorf("读取 Deployment 失败: %w", depErr)
			}
			ownerDeploy = dep
			desired := int32(1)
			if dep.Spec.Replicas != nil {
				desired = *dep.Spec.Replicas
			}
			sev := "normal"
			if dep.Status.ReadyReplicas < desired || dep.Status.UnavailableReplicas > 0 {
				sev = "critical"
				subjectStatus = "critical"
				l1.Status = biz.LayerStatusAnomaly
			}
			l1.Facts = append(l1.Facts, biz.EvidenceFact{
				Layer:    biz.LayerL1Instance,
				Category: "Deployment副本状态",
				Severity: sev,
				Title:    fmt.Sprintf("Deployment/%s 就绪副本 %d/%d，不可用副本 %d，更新副本 %d (Generation %d)", dep.Name, dep.Status.ReadyReplicas, desired, dep.Status.UnavailableReplicas, dep.Status.UpdatedReplicas, dep.Generation),
			})
			for _, cond := range dep.Status.Conditions {
				if cond.Status == corev1.ConditionFalse && (cond.Type == appsv1.DeploymentAvailable || cond.Type == appsv1.DeploymentProgressing) {
					l1.Status = biz.LayerStatusAnomaly
					subjectStatus = "critical"
					l1.Facts = append(l1.Facts, biz.EvidenceFact{
						Layer:    biz.LayerL1Instance,
						Category: "工作负载条件异常",
						Severity: "critical",
						Title:    fmt.Sprintf("条件 %s=False (%s): %s", cond.Type, cond.Reason, cond.Message),
					})
				}
			}
			selector, _ = metav1.LabelSelectorAsSelector(dep.Spec.Selector)
		case "statefulset", "sts":
			sts, stsErr := clientset.AppsV1().StatefulSets(ns).Get(ctx, resName, metav1.GetOptions{})
			if stsErr != nil {
				return "", "unknown", subjectMeta, nil, nil, l1, l2, l3, nil, nil, fmt.Errorf("读取 StatefulSet 失败: %w", stsErr)
			}
			desired := int32(1)
			if sts.Spec.Replicas != nil {
				desired = *sts.Spec.Replicas
			}
			sev := "normal"
			if sts.Status.ReadyReplicas < desired {
				sev = "critical"
				subjectStatus = "critical"
				l1.Status = biz.LayerStatusAnomaly
			}
			l1.Facts = append(l1.Facts, biz.EvidenceFact{
				Layer:    biz.LayerL1Instance,
				Category: "StatefulSet副本状态",
				Severity: sev,
				Title:    fmt.Sprintf("StatefulSet/%s 就绪副本 %d/%d", sts.Name, sts.Status.ReadyReplicas, desired),
			})
			selector, _ = metav1.LabelSelectorAsSelector(sts.Spec.Selector)
		case "daemonset", "ds":
			ds, dsErr := clientset.AppsV1().DaemonSets(ns).Get(ctx, resName, metav1.GetOptions{})
			if dsErr != nil {
				return "", "unknown", subjectMeta, nil, nil, l1, l2, l3, nil, nil, fmt.Errorf("读取 DaemonSet 失败: %w", dsErr)
			}
			sev := "normal"
			if ds.Status.NumberReady < ds.Status.DesiredNumberScheduled || ds.Status.NumberUnavailable > 0 {
				sev = "critical"
				subjectStatus = "critical"
				l1.Status = biz.LayerStatusAnomaly
			}
			l1.Facts = append(l1.Facts, biz.EvidenceFact{
				Layer:    biz.LayerL1Instance,
				Category: "DaemonSet调度状态",
				Severity: sev,
				Title:    fmt.Sprintf("DaemonSet/%s 就绪节点 %d/%d，不可用 %d", ds.Name, ds.Status.NumberReady, ds.Status.DesiredNumberScheduled, ds.Status.NumberUnavailable),
			})
			selector, _ = metav1.LabelSelectorAsSelector(ds.Spec.Selector)
		}

		if selector != nil && !selector.Empty() {
			podList, _ := clientset.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{LabelSelector: selector.String(), Limit: 60})
			if podList != nil && len(podList.Items) > 0 {
				focusPod = pickMostAbnormalPod(podList.Items)
			}
		}
	}

	var candidateTexts []string

	// Extract L1 Pod details, container exit codes, probe failures, resource usage & Warning Events
	if focusPod != nil {
		subjectMeta["目标Pod"] = focusPod.Name
		if focusPod.Spec.NodeName != "" {
			subjectMeta["所在节点"] = focusPod.Spec.NodeName
		}
		if focusPod.Status.PodIP != "" {
			subjectMeta["Pod IP"] = focusPod.Status.PodIP
		}

		quickActions = append(quickActions, biz.ActionLink{
			Type:      "k8s_logs",
			Label:     "容器日志工作台",
			RoutePath: fmt.Sprintf("/kubernetes/pods/%d/%s/%s", target.ClusterID, ns, focusPod.Name),
			ClusterID: target.ClusterID,
			Namespace: ns,
			PodName:   focusPod.Name,
		})

		podAnom, podFacts, podTexts := inspectPodL1(ctx, p.clusters, clientset, target.ClusterID, focusPod, windowStart)
		candidateTexts = append(candidateTexts, podTexts...)
		l1.Facts = append(l1.Facts, podFacts...)
		if podAnom {
			l1.Status = biz.LayerStatusAnomaly
			subjectStatus = "critical"
		}

		podNodeStatus := "healthy"
		if podAnom {
			podNodeStatus = "critical"
		}
		topo = append(topo, biz.TopologyNode{
			Role:     "pod",
			ID:       "pod:" + focusPod.Name,
			Name:     focusPod.Name,
			Subtitle: fmt.Sprintf("%s · %s", ns, focusPod.Status.Phase),
			Status:   podNodeStatus,
			Layer:    biz.LayerL1Instance,
		})
	}
	if len(l1.Facts) == 0 {
		l1.Headline = "未发现编排状态或容器退出异常"
	} else if l1.Status == biz.LayerStatusAnomaly {
		l1.Headline = l1.Facts[0].Title
	} else {
		l1.Headline = fmt.Sprintf("实例与容器运行状态正常（已核查 %d 项指标）", len(l1.Facts))
	}
	l1.DurationMs = time.Since(tL1Start).Milliseconds()

	// L2: ReplicaSet Revision Diff + Mounted ConfigMap/Secret mutation check + Platform K8s Audit
	tL2Start := time.Now()
	l2.Facts = append(l2.Facts, appExtraFacts...)
	changeFacts, changeTexts, changedCMName := p.collectK8sChangesL2(ctx, clientset, target.ClusterID, ns, focusPod, ownerDeploy, windowStart, windowEnd)
	candidateTexts = append(candidateTexts, changeTexts...)
	l2.Facts = append(l2.Facts, changeFacts...)
	hasL2Warn := false
	for _, f := range l2.Facts {
		if f.Severity == "warning" || f.Severity == "critical" {
			hasL2Warn = true
			break
		}
	}
	if hasL2Warn {
		l2.Status = biz.LayerStatusAnomaly
		l2.Headline = l2.Facts[0].Title
		if changedCMName != "" {
			topo = append(topo, biz.TopologyNode{
				Role:     "config",
				ID:       "cm:" + changedCMName,
				Name:     changedCMName,
				Subtitle: "窗口期内发生变更",
				Status:   "warning",
				Layer:    biz.LayerL2Change,
			})
		}
	} else {
		l2.Status = biz.LayerStatusHealthy
		l2.Headline = fmt.Sprintf("过去 %d 分钟未检测到关联版本滚动、ConfigMap 修改或平台变更操作", int(windowEnd.Sub(windowStart).Minutes()))
		if len(l2.Facts) == 0 {
			l2.Facts = append(l2.Facts, biz.EvidenceFact{
				Layer:    biz.LayerL2Change,
				Category: "变更基线核查",
				Severity: "normal",
				Title:    l2.Headline,
			})
		}
	}
	l2.DurationMs = time.Since(tL2Start).Milliseconds()

	// L3: Dual-Mode Container Logs (--previous & live) + Cluster Loki + APM RED & Tempo Critical-Path Spans
	tL3Start := time.Now()
	if focusPod != nil {
		logFacts, logTexts, logHasErr := p.collectPodLogsAndTracesL3(ctx, clientset, target.ClusterID, focusPod, windowStart, windowEnd)
		candidateTexts = append(candidateTexts, logTexts...)
		l3.Facts = append(l3.Facts, logFacts...)
		if logHasErr {
			l3.Status = biz.LayerStatusAnomaly
			l3.Headline = logFacts[0].Title
			if subjectStatus == "healthy" {
				subjectStatus = "warning"
			}
		} else if len(l3.Facts) > 0 {
			l3.Status = biz.LayerStatusHealthy
			l3.Headline = "已读取容器最新日志，未捕获崩溃堆栈或 ERROR 异常"
		} else {
			l3.Status = biz.LayerStatusPartial
			l3.Headline = "当前无可用容器标准输出日志"
		}
	} else {
		l3.Status = biz.LayerStatusPartial
		l3.Headline = "工作负载下暂无运行或异常 Pod 实例可供提取容器日志"
	}

	apmL3, apmL5, apmTopo, apmActions, apmDownstreamTargets, apmHasAnom := p.enrichWithAPMAndTraces(
		ctx, actor, clientset, target.ClusterID, ns, focusPod, ownerDeploy,
		target.ServiceName, target.ServiceNamespace, target.Endpoint, target.CallerService,
		windowStart, windowEnd,
	)
	if len(apmL3) > 0 {
		l3.Facts = append(l3.Facts, apmL3...)
		if apmHasAnom {
			l3.Status = biz.LayerStatusAnomaly
			l3.Headline = apmL3[0].Title
			if subjectStatus == "healthy" {
				subjectStatus = "warning"
			}
		} else if l3.Status == biz.LayerStatusPartial {
			l3.Status = biz.LayerStatusHealthy
			l3.Headline = apmL3[0].Title
		}
	}
	l3.DurationMs = time.Since(tL3Start).Milliseconds()

	quickActions = append(quickActions, apmActions...)
	topo = append(topo, apmTopo...)
	l5Partial = append(l5Partial, apmL5...)

	// L4 Node Bridge & L5 Service Endpoints + APM External Middleware Asset Targets
	if focusPod != nil {
		// Service Endpoints check for L5
		svcFacts := inspectMatchingServiceEndpoints(ctx, clientset, focusPod)
		l5Partial = append(l5Partial, svcFacts...)

		if focusPod.Spec.NodeName != "" {
			nl := buildNodeLink(ctx, clientset, target.ClusterID, clusterName, focusPod.Spec.NodeName, focusPod.Status.HostIP)
			nl.CandidateEndpoints = biz.ExtractEndpoints(candidateTexts...)
			nl.APMDownstreamTargets = apmDownstreamTargets
			nodeLink = nl
		}
	}
	if nodeLink == nil && (len(candidateTexts) > 0 || len(apmDownstreamTargets) > 0) {
		nodeLink = &biz.K8sNodeLink{
			ClusterID:            target.ClusterID,
			ClusterName:          clusterName,
			CandidateEndpoints:   biz.ExtractEndpoints(candidateTexts...),
			APMDownstreamTargets: apmDownstreamTargets,
		}
	}

	return subjectTitle, subjectStatus, subjectMeta, quickActions, topo, l1, l2, l3, l5Partial, nodeLink, nil
}

func (p *AIOpsK8sProvider) collectNodeScenario(
	ctx context.Context,
	clientset *kubernetes.Clientset,
	clusterID uint,
	clusterName string,
	nodeName string,
	windowStart, windowEnd time.Time,
) (
	subjectTitle string,
	subjectStatus string,
	subjectMeta map[string]string,
	quickActions []biz.ActionLink,
	topo []biz.TopologyNode,
	l1 biz.LayerSummary,
	l2 biz.LayerSummary,
	l3 biz.LayerSummary,
	l5Partial []biz.EvidenceFact,
	nodeLink *biz.K8sNodeLink,
	err error,
) {
	subjectMeta = map[string]string{"集群": clusterName, "节点名称": nodeName}
	subjectTitle = fmt.Sprintf("K8s 节点 · %s", nodeName)
	subjectStatus = "healthy"
	l1 = biz.LayerSummary{Key: biz.LayerL1Instance, Title: biz.LayerTitle(biz.LayerL1Instance), Status: biz.LayerStatusHealthy}
	l2 = biz.LayerSummary{Key: biz.LayerL2Change, Title: biz.LayerTitle(biz.LayerL2Change), Status: biz.LayerStatusHealthy}
	l3 = biz.LayerSummary{Key: biz.LayerL3LogTrace, Title: biz.LayerTitle(biz.LayerL3LogTrace), Status: biz.LayerStatusNotConfigured, Headline: "节点级内核与系统日志将由 L4 宿主机穿透层联合采集"}

	node, getErr := clientset.CoreV1().Nodes().Get(ctx, nodeName, metav1.GetOptions{})
	if getErr != nil {
		return "", "unknown", subjectMeta, nil, nil, l1, l2, l3, nil, nil, fmt.Errorf("读取节点 %s 失败: %w", nodeName, getErr)
	}
	nl := extractNodeConditionsToLink(clusterID, clusterName, node)
	nodeLink = nl
	if nl.NodeInternalIP != "" {
		subjectMeta["节点内网 IP"] = nl.NodeInternalIP
	}
	subjectMeta["Kubelet版本"] = node.Status.NodeInfo.KubeletVersion
	subjectMeta["容器运行时"] = node.Status.NodeInfo.ContainerRuntimeVersion

	var condNotes []string
	hasPressure := !nl.NodeReady || nl.MemoryPressure || nl.DiskPressure || nl.PIDPressure || nl.NetworkUnavail
	for _, c := range node.Status.Conditions {
		condNotes = append(condNotes, fmt.Sprintf("%s=%s", c.Type, c.Status))
	}
	sev := "normal"
	if hasPressure {
		sev = "critical"
		subjectStatus = "critical"
		l1.Status = biz.LayerStatusAnomaly
	}
	l1.Facts = append(l1.Facts, biz.EvidenceFact{
		Layer:    biz.LayerL1Instance,
		Category: "节点K8s状态与污点",
		Severity: sev,
		Title:    fmt.Sprintf("Node/%s Unschedulable=%v | Conditions: %s", node.Name, node.Spec.Unschedulable, strings.Join(condNotes, ", ")),
	})

	// Check evicted or OOM pods on this node
	podsOnNode, _ := clientset.CoreV1().Pods("").List(ctx, metav1.ListOptions{FieldSelector: "spec.nodeName=" + node.Name, Limit: 250})
	if podsOnNode != nil {
		evicted, oomCount := 0, 0
		for _, po := range podsOnNode.Items {
			if strings.EqualFold(po.Status.Reason, "Evicted") {
				evicted++
			}
			for _, cs := range po.Status.ContainerStatuses {
				if (cs.LastTerminationState.Terminated != nil && cs.LastTerminationState.Terminated.ExitCode == 137) ||
					(cs.State.Terminated != nil && cs.State.Terminated.ExitCode == 137) {
					oomCount++
				}
			}
		}
		podSev := "normal"
		if evicted > 0 || oomCount > 0 {
			podSev = "warning"
			l1.Status = biz.LayerStatusAnomaly
			if subjectStatus == "healthy" {
				subjectStatus = "warning"
			}
		}
		l1.Facts = append(l1.Facts, biz.EvidenceFact{
			Layer:    biz.LayerL1Instance,
			Category: "节点承载Pod态势",
			Severity: podSev,
			Title:    fmt.Sprintf("当前节点共承载 %d 个 Pod，其中驱逐(Evicted) %d 个，近期发生 137 OOM 终止容器 %d 个", len(podsOnNode.Items), evicted, oomCount),
		})
	}
	l1.Headline = l1.Facts[0].Title

	// Node recent warning events
	evList, _ := clientset.CoreV1().Events("").List(ctx, metav1.ListOptions{FieldSelector: "involvedObject.name=" + node.Name, Limit: 30})
	if evList != nil {
		for _, ev := range evList.Items {
			evTime := eventTimestamp(ev)
			if !evTime.IsZero() && evTime.Before(windowStart) {
				continue
			}
			if ev.Type == corev1.EventTypeWarning {
				l1.Status = biz.LayerStatusAnomaly
				l1.Facts = append(l1.Facts, biz.EvidenceFact{
					Layer:     biz.LayerL1Instance,
					Timestamp: formatShortTime(evTime),
					Category:  "节点Warning事件",
					Severity:  "warning",
					Title:     fmt.Sprintf("[%s] %s", ev.Reason, ev.Message),
				})
			}
		}
	}

	// L2 recent platform operations on this node
	var ops []model.ResourceOperation
	if p.db != nil {
		_ = p.db.WithContext(ctx).
			Where("created_at >= ? AND created_at <= ?", windowStart, windowEnd).
			Order("created_at DESC").Limit(20).Find(&ops).Error
		for _, op := range ops {
			if op.Target.ClusterID == clusterID && strings.EqualFold(op.Target.Name, nodeName) {
				l2.Status = biz.LayerStatusAnomaly
				l2.Facts = append(l2.Facts, biz.EvidenceFact{
					Layer:     biz.LayerL2Change,
					Timestamp: op.CreatedAt.Local().Format("15:04:05"),
					Category:  "节点运维操作",
					Severity:  "warning",
					Title:     fmt.Sprintf("平台执行节点操作 %s [%s]", op.Kind, op.Status),
				})
			}
		}
	}
	if len(l2.Facts) == 0 {
		l2.Headline = "窗口期内未检测到针对该节点的封锁、排水或配置操作"
		l2.Facts = append(l2.Facts, biz.EvidenceFact{
			Layer:    biz.LayerL2Change,
			Category: "节点变更核查",
			Severity: "normal",
			Title:    l2.Headline,
		})
	} else {
		l2.Headline = l2.Facts[0].Title
	}

	nodeSt := "healthy"
	if hasPressure {
		nodeSt = "critical"
	}
	topo = append(topo, biz.TopologyNode{
		Role:     "k8s_node",
		ID:       "node:" + node.Name,
		Name:     node.Name,
		Subtitle: nl.NodeInternalIP,
		Status:   nodeSt,
		Layer:    biz.LayerL1Instance,
	})
	return subjectTitle, subjectStatus, subjectMeta, quickActions, topo, l1, l2, l3, l5Partial, nodeLink, nil
}

func inspectPodL1(
	ctx context.Context,
	clusters *ClusterService,
	clientset *kubernetes.Clientset,
	clusterID uint,
	pod *corev1.Pod,
	windowStart time.Time,
) (hasAnomaly bool, facts []biz.EvidenceFact, extractedTexts []string) {
	// Fetch live metrics if metrics-server available
	cpuUsageMap := map[string]int64{}
	memUsageMap := map[string]int64{}
	if mClient, mErr := clusters.GetCachedMetricsClientset(ctx, clusterID); mErr == nil && mClient != nil {
		mCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
		if pm, pmErr := mClient.MetricsV1beta1().PodMetricses(pod.Namespace).Get(mCtx, pod.Name, metav1.GetOptions{}); pmErr == nil && pm != nil {
			for _, c := range pm.Containers {
				cpuUsageMap[c.Name] = c.Usage.Cpu().MilliValue()
				memUsageMap[c.Name] = c.Usage.Memory().Value()
			}
		}
		cancel()
	}

	specByName := map[string]corev1.Container{}
	for _, c := range pod.Spec.InitContainers {
		specByName[c.Name] = c
	}
	for _, c := range pod.Spec.Containers {
		specByName[c.Name] = c
	}

	if pod.Status.Phase == corev1.PodPending || pod.Status.Phase == corev1.PodFailed {
		hasAnomaly = true
		facts = append(facts, biz.EvidenceFact{
			Layer:    biz.LayerL1Instance,
			Category: "Pod生命周期异常",
			Severity: "critical",
			Title:    fmt.Sprintf("Pod/%s 当前处于 %s 阶段 (QoS=%s, Reason=%s %s)", pod.Name, pod.Status.Phase, pod.Status.QOSClass, pod.Status.Reason, pod.Status.Message),
		})
	}

	allStatuses := append([]corev1.ContainerStatus{}, pod.Status.InitContainerStatuses...)
	allStatuses = append(allStatuses, pod.Status.ContainerStatuses...)

	for _, cs := range allStatuses {
		spec := specByName[cs.Name]
		memLim := spec.Resources.Limits.Memory().Value()
		cpuLim := spec.Resources.Limits.Cpu().MilliValue()
		memUsed := memUsageMap[cs.Name]
		cpuUsed := cpuUsageMap[cs.Name]

		var metrics []biz.FormattedMetric
		if memUsed > 0 {
			valTxt := formatBytes(uint64(memUsed))
			st := "normal"
			if memLim > 0 {
				pct := float64(memUsed) * 100 / float64(memLim)
				valTxt = fmt.Sprintf("%s / %s (%.1f%%)", formatBytes(uint64(memUsed)), formatBytes(uint64(memLim)), pct)
				if pct >= 90 {
					st = "critical"
				} else if pct >= 75 {
					st = "elevated"
				}
			}
			metrics = append(metrics, biz.FormattedMetric{Label: "容器实时内存", ValueText: valTxt, State: st})
		}
		if cpuUsed > 0 {
			valTxt := fmt.Sprintf("%dm", cpuUsed)
			st := "normal"
			if cpuLim > 0 {
				pct := float64(cpuUsed) * 100 / float64(cpuLim)
				valTxt = fmt.Sprintf("%dm / %dm (%.1f%%)", cpuUsed, cpuLim, pct)
				if pct >= 90 {
					st = "critical"
				}
			}
			metrics = append(metrics, biz.FormattedMetric{Label: "容器实时CPU", ValueText: valTxt, State: st})
		}

		// Analyze Waiting / Terminated / LastTerminationState
		var stateDesc []string
		sev := "normal"
		if cs.State.Waiting != nil {
			hasAnomaly = true
			sev = "critical"
			stateDesc = append(stateDesc, fmt.Sprintf("当前等待状态: %s (%s)", cs.State.Waiting.Reason, cs.State.Waiting.Message))
			extractedTexts = append(extractedTexts, cs.State.Waiting.Message)
		}
		if term := cs.State.Terminated; term != nil && term.ExitCode != 0 {
			hasAnomaly = true
			sev = "critical"
			stateDesc = append(stateDesc, explainExitCode(term.ExitCode, term.Reason, term.Message))
		}
		if prev := cs.LastTerminationState.Terminated; prev != nil {
			hasAnomaly = true
			if sev == "normal" {
				sev = "warning"
			}
			stateDesc = append(stateDesc, "上次终止: "+explainExitCode(prev.ExitCode, prev.Reason, prev.Message)+" 结束于 "+prev.FinishedAt.Local().Format("15:04:05"))
		}
		if !cs.Ready && pod.Status.Phase == corev1.PodRunning {
			hasAnomaly = true
			if sev == "normal" {
				sev = "warning"
			}
			stateDesc = append(stateDesc, "容器未就绪(Ready=false)")
		}
		if len(stateDesc) == 0 {
			stateDesc = append(stateDesc, fmt.Sprintf("运行就绪 (Ready=%v, 重启次数=%d)", cs.Ready, cs.RestartCount))
		} else {
			stateDesc = append([]string{fmt.Sprintf("重启次数=%d", cs.RestartCount)}, stateDesc...)
		}

		facts = append(facts, biz.EvidenceFact{
			Layer:    biz.LayerL1Instance,
			Category: "容器运行态(" + cs.Name + ")",
			Severity: sev,
			Title:    fmt.Sprintf("容器 %s [%s]: %s", cs.Name, spec.Image, strings.Join(stateDesc, "；")),
			Metrics:  metrics,
		})
	}

	// Fetch Pod Warning Events
	evCtx, cancelEv := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancelEv()
	evList, err := clientset.CoreV1().Events(pod.Namespace).List(evCtx, metav1.ListOptions{
		FieldSelector: "involvedObject.name=" + pod.Name,
		Limit:         40,
	})
	if err == nil && evList != nil {
		sort.Slice(evList.Items, func(i, j int) bool {
			return eventTimestamp(evList.Items[i]).After(eventTimestamp(evList.Items[j]))
		})
		added := 0
		for _, ev := range evList.Items {
			evT := eventTimestamp(ev)
			if !evT.IsZero() && evT.Before(windowStart.Add(-30*time.Minute)) {
				continue
			}
			if ev.Type == corev1.EventTypeWarning || strings.Contains(ev.Reason, "BackOff") || strings.Contains(ev.Reason, "Failed") || strings.Contains(ev.Reason, "Unhealthy") || strings.Contains(ev.Reason, "Killing") {
				hasAnomaly = true
				extractedTexts = append(extractedTexts, ev.Message)
				facts = append(facts, biz.EvidenceFact{
					Layer:     biz.LayerL1Instance,
					Timestamp: formatShortTime(evT),
					Category:  "K8s事件(" + ev.Reason + ")",
					Severity:  "warning",
					Title:     fmt.Sprintf("[%s ×%d] %s", ev.Reason, maxInt32(ev.Count, 1), ev.Message),
				})
				added++
				if added >= 6 {
					break
				}
			}
		}
	}
	return hasAnomaly, facts, extractedTexts
}

func explainExitCode(code int32, reason, msg string) string {
	base := fmt.Sprintf("exitCode=%d", code)
	if reason != "" {
		base += " (" + reason + ")"
	}
	switch code {
	case 137:
		base += " [收到SIGKILL/通常为容器内存超限OOMKilled或宿主强制终止]"
	case 1:
		base += " [应用进程运行期报错退出，非137内存OOM]"
	case 143:
		base += " [收到SIGTERM优雅退出信号]"
	case 126, 127:
		base += " [启动命令不存在或无执行权限]"
	case 139:
		base += " [SIGSEGV段错误崩溃]"
	}
	if msg != "" {
		base += " " + msg
	}
	return base
}

func (p *AIOpsK8sProvider) collectK8sChangesL2(
	ctx context.Context,
	clientset *kubernetes.Clientset,
	clusterID uint,
	ns string,
	pod *corev1.Pod,
	deploy *appsv1.Deployment,
	windowStart, windowEnd time.Time,
) (facts []biz.EvidenceFact, extractedTexts []string, changedCM string) {
	// 1. Deployment ReplicaSet Revision Diff
	if deploy != nil {
		rsList, err := listDeploymentReplicaSetsSorted(ctx, clientset, deploy)
		if err == nil && len(rsList) >= 2 {
			curr := rsList[0]
			prev := rsList[1]
			currRev := curr.Annotations[k8sRevisionAnnotation]
			prevRev := prev.Annotations[k8sRevisionAnnotation]
			diffLines := diffPodTemplateSpecs(prev.Spec.Template.Spec, curr.Spec.Template.Spec)
			inWindow := !curr.CreationTimestamp.Time.Before(windowStart)
			sev := "info"
			prefix := "历史最近一次版本演进"
			if inWindow {
				sev = "warning"
				prefix = "故障时间窗内发生滚动发版"
			}
			if len(diffLines) > 0 {
				block := strings.Join(diffLines, "\n")
				extractedTexts = append(extractedTexts, block)
				facts = append(facts, biz.EvidenceFact{
					Layer:       biz.LayerL2Change,
					Timestamp:   curr.CreationTimestamp.Local().Format("2006-01-02 15:04:05"),
					Category:    "工作负载版本Diff",
					Severity:    sev,
					Title:       fmt.Sprintf("%s：Deployment/%s Revision %s → %s（共 %d 处模板差异）", prefix, deploy.Name, prevRev, currRev, len(diffLines)),
					DetailBlock: block,
					BlockLang:   "diff",
				})
			}
		}
	}

	// 2. Mounted ConfigMap & Secret update timestamp check (NEVER reading Secret values!)
	cmNames := map[string]bool{}
	secNames := map[string]bool{}
	var containers []corev1.Container
	if pod != nil {
		for _, v := range pod.Spec.Volumes {
			if v.ConfigMap != nil {
				cmNames[v.ConfigMap.Name] = true
			}
			if v.Secret != nil {
				secNames[v.Secret.SecretName] = true
			}
		}
		containers = append(containers, pod.Spec.InitContainers...)
		containers = append(containers, pod.Spec.Containers...)
	} else if deploy != nil {
		for _, v := range deploy.Spec.Template.Spec.Volumes {
			if v.ConfigMap != nil {
				cmNames[v.ConfigMap.Name] = true
			}
			if v.Secret != nil {
				secNames[v.Secret.SecretName] = true
			}
		}
		containers = append(containers, deploy.Spec.Template.Spec.Containers...)
	}
	for _, c := range containers {
		for _, ef := range c.EnvFrom {
			if ef.ConfigMapRef != nil {
				cmNames[ef.ConfigMapRef.Name] = true
			}
			if ef.SecretRef != nil {
				secNames[ef.SecretRef.Name] = true
			}
		}
		for _, e := range c.Env {
			if e.Value != "" {
				extractedTexts = append(extractedTexts, e.Name+"="+e.Value)
			}
			if e.ValueFrom != nil {
				if e.ValueFrom.ConfigMapKeyRef != nil {
					cmNames[e.ValueFrom.ConfigMapKeyRef.Name] = true
				}
				if e.ValueFrom.SecretKeyRef != nil {
					secNames[e.ValueFrom.SecretKeyRef.Name] = true
				}
			}
		}
	}

	for cmName := range cmNames {
		if cmName == "" {
			continue
		}
		cm, err := clientset.CoreV1().ConfigMaps(ns).Get(ctx, cmName, metav1.GetOptions{})
		if err != nil || cm == nil {
			continue
		}
		lastMod := latestManagedFieldTime(cm.ObjectMeta)
		var keys []string
		for k, v := range cm.Data {
			keys = append(keys, k)
			// Extract candidate IP:Port endpoints from ConfigMap data without leaking secrets
			extractedTexts = append(extractedTexts, biz.RedactText(v))
		}
		sort.Strings(keys)
		if !lastMod.IsZero() && !lastMod.Before(windowStart) {
			if changedCM == "" {
				changedCM = cm.Name
			}
			facts = append(facts, biz.EvidenceFact{
				Layer:     biz.LayerL2Change,
				Timestamp: lastMod.Local().Format("15:04:05"),
				Category:  "ConfigMap配置更新",
				Severity:  "warning",
				Title:     fmt.Sprintf("关联 ConfigMap/%s 在故障时间窗内发生更新（包含配置键: %s）", cm.Name, strings.Join(keys[:minInt(8, len(keys))], ", ")),
			})
		}
	}

	for secName := range secNames {
		if secName == "" {
			continue
		}
		// Fetch metadata/keys ONLY; never output Secret.Data values!
		sec, err := clientset.CoreV1().Secrets(ns).Get(ctx, secName, metav1.GetOptions{})
		if err != nil || sec == nil {
			continue
		}
		lastMod := latestManagedFieldTime(sec.ObjectMeta)
		if !lastMod.IsZero() && !lastMod.Before(windowStart) {
			var keyNames []string
			for k := range sec.Data {
				keyNames = append(keyNames, k)
			}
			sort.Strings(keyNames)
			facts = append(facts, biz.EvidenceFact{
				Layer:     biz.LayerL2Change,
				Timestamp: lastMod.Local().Format("15:04:05"),
				Category:  "Secret凭据更新",
				Severity:  "warning",
				Title:     fmt.Sprintf("关联 Secret/%s 在故障时间窗内发生更新（涉及键名: %s，密文已保护）", sec.Name, strings.Join(keyNames[:minInt(8, len(keyNames))], ", ")),
			})
		}
	}

	// 3. Platform K8s YAML edit & ResourceOperation audit records
	if p.db != nil {
		var yamlHist []model.WorkloadYAMLHistory
		_ = p.db.WithContext(ctx).
			Where("cluster_id = ? AND namespace = ? AND created_at >= ? AND created_at <= ?", clusterID, ns, windowStart, windowEnd).
			Order("created_at DESC").Limit(8).Find(&yamlHist).Error
		for _, h := range yamlHist {
			facts = append(facts, biz.EvidenceFact{
				Layer:       biz.LayerL2Change,
				Timestamp:   h.CreatedAt.Local().Format("15:04:05"),
				Category:    "平台YAML变更审计",
				Severity:    "warning",
				Title:       fmt.Sprintf("用户 %s 执行 %s %s/%s (成功=%v)", nonEmpty(h.OperatorName, "平台用户"), h.Operation, h.ResourceType, h.ResourceName, h.Success),
				DetailBlock: biz.SafeTruncateUTF8(biz.RedactText(h.DiffSummary), 1200),
				BlockLang:   "diff",
			})
		}

		var resOps []model.ResourceOperation
		_ = p.db.WithContext(ctx).
			Where("created_at >= ? AND created_at <= ?", windowStart, windowEnd).
			Order("created_at DESC").Limit(30).Find(&resOps).Error
		for _, op := range resOps {
			if op.Target.ClusterID == clusterID && (op.Target.Namespace == ns || op.Target.Namespace == "") {
				facts = append(facts, biz.EvidenceFact{
					Layer:     biz.LayerL2Change,
					Timestamp: op.CreatedAt.Local().Format("15:04:05"),
					Category:  "平台K8s操作记录",
					Severity:  "warning",
					Title:     fmt.Sprintf("平台操作 [%s] %s/%s 状态=%s %s", op.Kind, op.Target.Kind, op.Target.Name, op.Status, op.ErrorMessage),
				})
				if len(facts) >= 10 {
					break
				}
			}
		}
	}
	return facts, extractedTexts, changedCM
}

func (p *AIOpsK8sProvider) collectPodLogsAndTracesL3(
	ctx context.Context,
	clientset *kubernetes.Clientset,
	clusterID uint,
	pod *corev1.Pod,
	windowStart, windowEnd time.Time,
) (facts []biz.EvidenceFact, extractedTexts []string, hasError bool) {
	allStatuses := append([]corev1.ContainerStatus{}, pod.Status.InitContainerStatuses...)
	allStatuses = append(allStatuses, pod.Status.ContainerStatuses...)

	tailLines := int64(120)
	limitBytes := int64(64 << 10)

	for _, cs := range allStatuses {
		// 1. If container crashed/restarted, pull `--previous` crash logs FIRST!
		if cs.RestartCount > 0 || cs.LastTerminationState.Terminated != nil {
			lCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
			rawPrev, prevErr := clientset.CoreV1().Pods(pod.Namespace).GetLogs(pod.Name, &corev1.PodLogOptions{
				Container:  cs.Name,
				Previous:   true,
				TailLines:  &tailLines,
				LimitBytes: &limitBytes,
			}).DoRaw(lCtx)
			cancel()
			if prevErr == nil && len(rawPrev) > 0 {
				snippet, errHits := compressHighSignalLogs(string(rawPrev), 28)
				if snippet != "" {
					hasError = true
					extractedTexts = append(extractedTexts, snippet)
					facts = append(facts, biz.EvidenceFact{
						Layer:       biz.LayerL3LogTrace,
						Category:    "崩溃前日志(--previous)",
						Severity:    "critical",
						Title:       fmt.Sprintf("容器 %s 上一次崩溃退出前捕获 %d 处异常堆栈/错误日志", cs.Name, maxInt(errHits, 1)),
						DetailBlock: snippet,
						BlockLang:   "log",
					})
				}
			}
		}

		// 2. Pull live/current container logs
		lCtx2, cancel2 := context.WithTimeout(ctx, 2500*time.Millisecond)
		rawCurr, currErr := clientset.CoreV1().Pods(pod.Namespace).GetLogs(pod.Name, &corev1.PodLogOptions{
			Container:  cs.Name,
			Previous:   false,
			TailLines:  &tailLines,
			LimitBytes: &limitBytes,
		}).DoRaw(lCtx2)
		cancel2()
		if currErr == nil && len(rawCurr) > 0 {
			snippet, errHits := compressHighSignalLogs(string(rawCurr), 24)
			if errHits > 0 {
				hasError = true
				extractedTexts = append(extractedTexts, snippet)
				facts = append(facts, biz.EvidenceFact{
					Layer:       biz.LayerL3LogTrace,
					Category:    "当前容器错误日志",
					Severity:    "warning",
					Title:       fmt.Sprintf("容器 %s 当前输出中检测到 %d 处错误/异常行", cs.Name, errHits),
					DetailBlock: snippet,
					BlockLang:   "log",
				})
			} else if len(facts) == 0 && snippet != "" {
				facts = append(facts, biz.EvidenceFact{
					Layer:       biz.LayerL3LogTrace,
					Category:    "当前容器最新日志",
					Severity:    "normal",
					Title:       fmt.Sprintf("容器 %s 最新标准输出正常，未见 Exception/ERROR 关键字", cs.Name),
					DetailBlock: biz.SafeTruncateUTF8(snippet, 900),
					BlockLang:   "log",
				})
			}
		}
	}

	// 3. Query Cluster-bound Loki via K8s Service Proxy if configured & needed
	if p.db != nil {
		var lokiBind model.IntegrationBinding
		if err := p.db.WithContext(ctx).
			Where("cluster_id = ? AND integration_key = ? AND deleted_at IS NULL", clusterID, "loki").
			Limit(1).Find(&lokiBind).Error; err == nil && lokiBind.ID != 0 && lokiBind.ConfigJSON != "" {
			if lokiSnippet, hits := queryClusterLokiErrors(ctx, clientset, lokiBind.ConfigJSON, pod.Namespace, pod.Name, windowStart, windowEnd); hits > 0 {
				hasError = true
				extractedTexts = append(extractedTexts, lokiSnippet)
				facts = append(facts, biz.EvidenceFact{
					Layer:       biz.LayerL3LogTrace,
					Category:    "集群Loki持久化日志",
					Severity:    "warning",
					Title:       fmt.Sprintf("集群 Loki 检索到该 Pod %d 条历史错误日志样本", hits),
					DetailBlock: lokiSnippet,
					BlockLang:   "log",
				})
			}
		}
	}
	return facts, extractedTexts, hasError
}

func queryClusterLokiErrors(ctx context.Context, clientset *kubernetes.Clientset, cfgJSON, ns, podName string, start, end time.Time) (string, int) {
	var ep struct {
		Endpoint struct {
			Namespace string `json:"namespace"`
			Service   string `json:"service"`
			Port      int    `json:"port"`
		} `json:"endpoint"`
	}
	if json.Unmarshal([]byte(cfgJSON), &ep) != nil || ep.Endpoint.Namespace == "" || ep.Endpoint.Service == "" || ep.Endpoint.Port <= 0 {
		return "", 0
	}
	lCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	logQL := fmt.Sprintf(`{namespace=%q, pod=%q} |~ "(?i)(error|exception|fatal|panic|timeout|refused)"`, ns, podName)
	proxyPath := fmt.Sprintf("/api/v1/namespaces/%s/services/%s:%d/proxy/loki/api/v1/query_range",
		ep.Endpoint.Namespace, ep.Endpoint.Service, ep.Endpoint.Port)
	raw, err := clientset.CoreV1().RESTClient().Get().
		AbsPath(proxyPath).
		Param("query", logQL).
		Param("start", strconv.FormatInt(start.UnixNano(), 10)).
		Param("end", strconv.FormatInt(end.UnixNano(), 10)).
		Param("limit", "20").
		DoRaw(lCtx)
	if err != nil {
		return "", 0
	}
	var parsed struct {
		Data struct {
			Result []struct {
				Values [][2]string `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &parsed) != nil {
		return "", 0
	}
	var lines []string
	for _, stream := range parsed.Data.Result {
		for _, v := range stream.Values {
			lines = append(lines, strings.TrimSpace(v[1]))
			if len(lines) >= 15 {
				break
			}
		}
	}
	if len(lines) == 0 {
		return "", 0
	}
	return biz.SafeTruncateUTF8(strings.Join(lines, "\n"), 2200), len(lines)
}

func inspectMatchingServiceEndpoints(ctx context.Context, clientset *kubernetes.Clientset, pod *corev1.Pod) []biz.EvidenceFact {
	if len(pod.Labels) == 0 {
		return nil
	}
	sCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	svcs, err := clientset.CoreV1().Services(pod.Namespace).List(sCtx, metav1.ListOptions{Limit: 100})
	if err != nil || svcs == nil {
		return nil
	}
	var out []biz.EvidenceFact
	for _, svc := range svcs.Items {
		if len(svc.Spec.Selector) == 0 {
			continue
		}
		if !labels.SelectorFromSet(svc.Spec.Selector).Matches(labels.Set(pod.Labels)) {
			continue
		}
		ep, epErr := clientset.CoreV1().Endpoints(pod.Namespace).Get(sCtx, svc.Name, metav1.GetOptions{})
		readyCnt, notReadyCnt := 0, 0
		if epErr == nil && ep != nil {
			for _, sub := range ep.Subsets {
				readyCnt += len(sub.Addresses)
				notReadyCnt += len(sub.NotReadyAddresses)
			}
		}
		sev := "normal"
		if readyCnt == 0 {
			sev = "critical"
		} else if notReadyCnt > 0 {
			sev = "warning"
		}
		out = append(out, biz.EvidenceFact{
			Layer:    biz.LayerL5NetDep,
			Category: "K8s Service就绪端点",
			Severity: sev,
			Title:    fmt.Sprintf("关联 Service/%s (ClusterIP=%s) 当前就绪后端 Endpoints=%d，未就绪=%d", svc.Name, svc.Spec.ClusterIP, readyCnt, notReadyCnt),
		})
	}
	return out
}

func buildNodeLink(ctx context.Context, clientset *kubernetes.Clientset, clusterID uint, clusterName, nodeName, fallbackHostIP string) *biz.K8sNodeLink {
	nCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	node, err := clientset.CoreV1().Nodes().Get(nCtx, nodeName, metav1.GetOptions{})
	if err != nil || node == nil {
		return &biz.K8sNodeLink{
			ClusterID:      clusterID,
			ClusterName:    clusterName,
			NodeName:       nodeName,
			NodeInternalIP: fallbackHostIP,
			NodeReady:      true,
		}
	}
	nl := extractNodeConditionsToLink(clusterID, clusterName, node)
	if nl.NodeInternalIP == "" {
		nl.NodeInternalIP = fallbackHostIP
	}
	return nl
}

func extractNodeConditionsToLink(clusterID uint, clusterName string, node *corev1.Node) *biz.K8sNodeLink {
	nl := &biz.K8sNodeLink{
		ClusterID:   clusterID,
		ClusterName: clusterName,
		NodeName:    node.Name,
		NodeReady:   true,
	}
	for _, addr := range node.Status.Addresses {
		if addr.Type == corev1.NodeInternalIP && addr.Address != "" {
			nl.NodeInternalIP = addr.Address
			break
		}
	}
	for _, c := range node.Status.Conditions {
		switch c.Type {
		case corev1.NodeReady:
			nl.NodeReady = c.Status == corev1.ConditionTrue
		case corev1.NodeMemoryPressure:
			nl.MemoryPressure = c.Status == corev1.ConditionTrue
		case corev1.NodeDiskPressure:
			nl.DiskPressure = c.Status == corev1.ConditionTrue
		case corev1.NodePIDPressure:
			nl.PIDPressure = c.Status == corev1.ConditionTrue
		case corev1.NodeNetworkUnavailable:
			nl.NetworkUnavail = c.Status == corev1.ConditionTrue
		}
	}
	return nl
}

func resolveParentDeployment(ctx context.Context, clientset *kubernetes.Clientset, pod *corev1.Pod) *appsv1.Deployment {
	owner := metav1.GetControllerOf(pod)
	if owner == nil || owner.Kind != "ReplicaSet" {
		return nil
	}
	rs, err := clientset.AppsV1().ReplicaSets(pod.Namespace).Get(ctx, owner.Name, metav1.GetOptions{})
	if err != nil || rs == nil {
		return nil
	}
	rsOwner := metav1.GetControllerOf(rs)
	if rsOwner == nil || rsOwner.Kind != "Deployment" {
		return nil
	}
	dep, err := clientset.AppsV1().Deployments(pod.Namespace).Get(ctx, rsOwner.Name, metav1.GetOptions{})
	if err != nil {
		return nil
	}
	return dep
}

func listDeploymentReplicaSetsSorted(ctx context.Context, clientset *kubernetes.Clientset, dep *appsv1.Deployment) ([]appsv1.ReplicaSet, error) {
	sel, err := metav1.LabelSelectorAsSelector(dep.Spec.Selector)
	if err != nil {
		return nil, err
	}
	list, err := clientset.AppsV1().ReplicaSets(dep.Namespace).List(ctx, metav1.ListOptions{LabelSelector: sel.String()})
	if err != nil {
		return nil, err
	}
	var owned []appsv1.ReplicaSet
	for _, rs := range list.Items {
		if ctrl := metav1.GetControllerOf(&rs); ctrl != nil && ctrl.UID == dep.UID {
			owned = append(owned, rs)
		}
	}
	sort.Slice(owned, func(i, j int) bool {
		ri, _ := strconv.ParseInt(owned[i].Annotations[k8sRevisionAnnotation], 10, 64)
		rj, _ := strconv.ParseInt(owned[j].Annotations[k8sRevisionAnnotation], 10, 64)
		return ri > rj
	})
	return owned, nil
}

func diffPodTemplateSpecs(oldSpec, newSpec corev1.PodSpec) []string {
	var diffs []string
	oldMap := map[string]corev1.Container{}
	for _, c := range oldSpec.Containers {
		oldMap[c.Name] = c
	}
	for _, nc := range newSpec.Containers {
		oc, exists := oldMap[nc.Name]
		if !exists {
			diffs = append(diffs, fmt.Sprintf("+ 新增容器 %s (image=%s)", nc.Name, nc.Image))
			continue
		}
		if oc.Image != nc.Image {
			diffs = append(diffs, fmt.Sprintf("- [%s] image: %s\n+ [%s] image: %s", nc.Name, oc.Image, nc.Name, nc.Image))
		}
		if strings.Join(oc.Command, " ") != strings.Join(nc.Command, " ") || strings.Join(oc.Args, " ") != strings.Join(nc.Args, " ") {
			diffs = append(diffs, fmt.Sprintf("~ [%s] 启动命令/参数变更: %v %v → %v %v", nc.Name, oc.Command, oc.Args, nc.Command, nc.Args))
		}
		if !oc.Resources.Limits.Memory().Equal(*nc.Resources.Limits.Memory()) || !oc.Resources.Limits.Cpu().Equal(*nc.Resources.Limits.Cpu()) {
			diffs = append(diffs, fmt.Sprintf("~ [%s] 资源Limits变更: CPU %s→%s, Memory %s→%s",
				nc.Name, oc.Resources.Limits.Cpu().String(), nc.Resources.Limits.Cpu().String(),
				oc.Resources.Limits.Memory().String(), nc.Resources.Limits.Memory().String()))
		}
		oldEnv := map[string]string{}
		for _, e := range oc.Env {
			oldEnv[e.Name] = describeEnvValue(e)
		}
		newEnv := map[string]string{}
		for _, e := range nc.Env {
			newEnv[e.Name] = describeEnvValue(e)
		}
		for k, nv := range newEnv {
			if ov, ok := oldEnv[k]; !ok {
				diffs = append(diffs, fmt.Sprintf("+ [%s] 新增环境变量 %s=%s", nc.Name, k, nv))
			} else if ov != nv {
				diffs = append(diffs, fmt.Sprintf("~ [%s] 环境变量 %s: %s → %s", nc.Name, k, ov, nv))
			}
		}
		for k := range oldEnv {
			if _, ok := newEnv[k]; !ok {
				diffs = append(diffs, fmt.Sprintf("- [%s] 移除环境变量 %s", nc.Name, k))
			}
		}
	}
	return diffs
}

func describeEnvValue(e corev1.EnvVar) string {
	if e.ValueFrom != nil {
		if e.ValueFrom.SecretKeyRef != nil {
			return fmt.Sprintf("secretRef(%s.%s)", e.ValueFrom.SecretKeyRef.Name, e.ValueFrom.SecretKeyRef.Key)
		}
		if e.ValueFrom.ConfigMapKeyRef != nil {
			return fmt.Sprintf("configMapRef(%s.%s)", e.ValueFrom.ConfigMapKeyRef.Name, e.ValueFrom.ConfigMapKeyRef.Key)
		}
		return "valueFrom"
	}
	low := strings.ToLower(e.Name)
	if strings.Contains(low, "pass") || strings.Contains(low, "secret") || strings.Contains(low, "token") || strings.Contains(low, "key") {
		return "<REDACTED>"
	}
	if u, err := url.Parse(e.Value); err == nil && u.User != nil {
		return biz.RedactText(e.Value)
	}
	return biz.SafeTruncateUTF8(biz.RedactText(e.Value), 120)
}

func pickMostAbnormalPod(pods []corev1.Pod) *corev1.Pod {
	bestIdx := 0
	bestScore := -1
	for i := range pods {
		score := podAbnormalityScore(&pods[i])
		if score > bestScore {
			bestScore = score
			bestIdx = i
		}
	}
	return &pods[bestIdx]
}

func podAbnormalityScore(p *corev1.Pod) int {
	score := 0
	if p.Status.Phase != corev1.PodRunning && p.Status.Phase != corev1.PodSucceeded {
		score += 50
	}
	for _, cs := range p.Status.ContainerStatuses {
		if cs.State.Waiting != nil {
			score += 100
		}
		if !cs.Ready {
			score += 40
		}
		score += int(cs.RestartCount) * 5
	}
	return score
}

func compressHighSignalLogs(raw string, maxLines int) (string, int) {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	var errIdxs []int
	for i, l := range lines {
		low := strings.ToLower(l)
		if strings.Contains(low, "error") || strings.Contains(low, "exception") ||
			strings.Contains(low, "fatal") || strings.Contains(low, "panic") ||
			strings.Contains(low, "caused by") || strings.Contains(low, "timed out") ||
			strings.Contains(low, "timeout") || strings.Contains(low, "refused") ||
			strings.Contains(low, "outofmemory") || strings.Contains(low, "oom") ||
			strings.Contains(low, "failed") || strings.Contains(low, "denied") {
			errIdxs = append(errIdxs, i)
		}
	}
	if len(errIdxs) == 0 {
		// Return last tail lines
		start := len(lines) - minInt(12, len(lines))
		var tail []string
		for _, l := range lines[start:] {
			if t := strings.TrimSpace(l); t != "" {
				tail = append(tail, biz.SafeTruncateUTF8(biz.RedactText(t), 300))
			}
		}
		return strings.Join(tail, "\n"), 0
	}

	keep := map[int]bool{}
	for _, idx := range errIdxs {
		for k := maxInt(0, idx-1); k <= minInt(len(lines)-1, idx+3); k++ {
			keep[k] = true
		}
	}
	var picked []string
	lastLine := ""
	dupCnt := 0
	for i := 0; i < len(lines); i++ {
		if !keep[i] {
			continue
		}
		clean := biz.SafeTruncateUTF8(biz.RedactText(strings.TrimRight(lines[i], " \t")), 320)
		if clean == "" {
			continue
		}
		if clean == lastLine {
			dupCnt++
			continue
		}
		if dupCnt > 0 && len(picked) > 0 {
			picked[len(picked)-1] += fmt.Sprintf("  [重复 ×%d]", dupCnt+1)
			dupCnt = 0
		}
		lastLine = clean
		picked = append(picked, clean)
	}
	if dupCnt > 0 && len(picked) > 0 {
		picked[len(picked)-1] += fmt.Sprintf("  [重复 ×%d]", dupCnt+1)
	}
	if len(picked) > maxLines {
		picked = picked[len(picked)-maxLines:]
	}
	return strings.Join(picked, "\n"), len(errIdxs)
}

func latestManagedFieldTime(meta metav1.ObjectMeta) time.Time {
	latest := meta.CreationTimestamp.Time
	for _, mf := range meta.ManagedFields {
		if mf.Time != nil && mf.Time.Time.After(latest) {
			latest = mf.Time.Time
		}
	}
	return latest
}

func eventTimestamp(ev corev1.Event) time.Time {
	if !ev.EventTime.IsZero() {
		return ev.EventTime.Time
	}
	if !ev.LastTimestamp.IsZero() {
		return ev.LastTimestamp.Time
	}
	return ev.CreationTimestamp.Time
}

func formatShortTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format("15:04:05")
}

func formatBytes(b uint64) string {
	const (
		KiB = 1024
		MiB = 1024 * KiB
		GiB = 1024 * MiB
	)
	switch {
	case b >= GiB:
		return fmt.Sprintf("%.2f GiB", float64(b)/float64(GiB))
	case b >= MiB:
		return fmt.Sprintf("%.1f MiB", float64(b)/float64(MiB))
	case b >= KiB:
		return fmt.Sprintf("%.1f KiB", float64(b)/float64(KiB))
	default:
		return fmt.Sprintf("%d B", b)
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func maxInt32(a, b int32) int32 {
	if a > b {
		return a
	}
	return b
}

func nonEmpty(v, fallback string) string {
	if strings.TrimSpace(v) != "" {
		return v
	}
	return fallback
}

// InspectK8sForChat provides RBAC-scoped interactive Kubernetes inspection for AI investigation chat.
func (p *AIOpsK8sProvider) InspectK8sForChat(ctx context.Context, actor biz.ActorContext, req biz.K8sChatInspectRequest) (string, error) {
	if p == nil || p.clusters == nil {
		return "", errors.New("Kubernetes 服务未初始化")
	}
	if req.ClusterID == 0 {
		type clusterBrief struct {
			ID      uint
			Name    string
			Version string
			Status  int
		}
		var clusters []clusterBrief
		if err := p.db.WithContext(ctx).Table("k8s_clusters").
			Select("id, name, version, status").
			Where("is_deleted = 0").
			Order("id ASC").Limit(20).Scan(&clusters).Error; err != nil {
			return "", err
		}
		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("当前平台已纳管 %d 个 Kubernetes 集群（请指定 clusterId 继续查询具体资源）：\n", len(clusters)))
		for _, cl := range clusters {
			if _, err := p.clusters.GetClientsetForUser(ctx, cl.ID, actor.UserID); err != nil {
				continue
			}
			sb.WriteString(fmt.Sprintf("- clusterId=%d | 名称=%s | 版本=%s | 状态=%d\n", cl.ID, cl.Name, cl.Version, cl.Status))
		}
		return sb.String(), nil
	}

	clientset, err := p.clusters.GetClientsetForUser(ctx, req.ClusterID, actor.UserID)
	if err != nil {
		return "", fmt.Errorf("无集群 #%d 访问权限或连接失败: %w", req.ClusterID, err)
	}

	kind := strings.ToLower(strings.TrimSpace(req.ResourceKind))
	ns := strings.TrimSpace(req.Namespace)
	name := strings.TrimSpace(req.ResourceName)

	// Scan abnormal / restarting pods across namespace or all namespaces
	if kind == "" || kind == "abnormalpods" || (kind == "pod" && name == "") {
		listNS := ns
		pods, lErr := clientset.CoreV1().Pods(listNS).List(ctx, metav1.ListOptions{Limit: 300})
		if lErr != nil {
			return "", fmt.Errorf("查询 Pod 列表失败: %w", lErr)
		}
		type podRow struct {
			ns       string
			name     string
			phase    string
			reason   string
			restarts int32
			node     string
		}
		var abnormal []podRow
		total := len(pods.Items)
		for i := range pods.Items {
			po := &pods.Items[i]
			var restarts int32
			allReady := true
			reason := string(po.Status.Phase)
			for _, cs := range po.Status.ContainerStatuses {
				restarts += cs.RestartCount
				if !cs.Ready {
					allReady = false
				}
				if cs.State.Waiting != nil && cs.State.Waiting.Reason != "" {
					reason = cs.State.Waiting.Reason
				} else if cs.LastTerminationState.Terminated != nil && cs.LastTerminationState.Terminated.Reason != "" && restarts > 0 {
					reason = fmt.Sprintf("%s(lastExit=%d,%s)", po.Status.Phase, cs.LastTerminationState.Terminated.ExitCode, cs.LastTerminationState.Terminated.Reason)
				}
			}
			isBad := po.Status.Phase != corev1.PodRunning && po.Status.Phase != corev1.PodSucceeded
			if po.Status.Phase == corev1.PodRunning && !allReady {
				isBad = true
			}
			if isBad || restarts > 0 {
				abnormal = append(abnormal, podRow{
					ns: po.Namespace, name: po.Name, phase: string(po.Status.Phase),
					reason: reason, restarts: restarts, node: po.Spec.NodeName,
				})
			}
		}
		sort.Slice(abnormal, func(i, j int) bool {
			return abnormal[i].restarts > abnormal[j].restarts
		})
		var sb strings.Builder
		scopeTxt := "全部命名空间"
		if listNS != "" {
			scopeTxt = "命名空间 " + listNS
		}
		sb.WriteString(fmt.Sprintf("集群 #%d [%s] 共扫描 %d 个 Pod，发现异常或发生过重启的 Pod %d 个：\n", req.ClusterID, scopeTxt, total, len(abnormal)))
		limit := minInt(len(abnormal), 25)
		for i := 0; i < limit; i++ {
			r := abnormal[i]
			sb.WriteString(fmt.Sprintf("- %s/%s | 状态=%s | 原因=%s | 重启=%d | 节点=%s\n", r.ns, r.name, r.phase, r.reason, r.restarts, r.node))
		}
		return sb.String(), nil
	}

	if kind == "node" {
		if name == "" {
			nodes, nErr := clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
			if nErr != nil {
				return "", nErr
			}
			var sb strings.Builder
			sb.WriteString(fmt.Sprintf("集群 #%d 共 %d 个节点：\n", req.ClusterID, len(nodes.Items)))
			for i := range nodes.Items {
				nd := &nodes.Items[i]
				ready := "Unknown"
				var ip string
				for _, c := range nd.Status.Conditions {
					if c.Type == corev1.NodeReady {
						ready = string(c.Status)
					}
				}
				for _, a := range nd.Status.Addresses {
					if a.Type == corev1.NodeInternalIP {
						ip = a.Address
					}
				}
				sb.WriteString(fmt.Sprintf("- %s | InternalIP=%s | Ready=%s | Kubelet=%s\n", nd.Name, ip, ready, nd.Status.NodeInfo.KubeletVersion))
			}
			return sb.String(), nil
		}
		windowEnd := time.Now()
		_, _, _, _, _, l1, _, _, _, _, nErr := p.collectNodeScenario(ctx, clientset, req.ClusterID, fmt.Sprintf("Cluster#%d", req.ClusterID), name, windowEnd.Add(-60*time.Minute), windowEnd)
		if nErr != nil {
			return "", nErr
		}
		raw, _ := json.Marshal(l1)
		return biz.RedactText(string(raw)), nil
	}

	if ns == "" {
		ns = "default"
	}

	// Pod detail + Events + filtered container logs
	if kind == "pod" && name != "" {
		po, gErr := clientset.CoreV1().Pods(ns).Get(ctx, name, metav1.GetOptions{})
		if gErr != nil {
			return "", fmt.Errorf("读取 Pod %s/%s 失败: %w", ns, name, gErr)
		}
		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("Pod %s/%s | Phase=%s | Node=%s | PodIP=%s\n", ns, po.Name, po.Status.Phase, po.Spec.NodeName, po.Status.PodIP))
		targetContainer := strings.TrimSpace(req.ContainerName)
		for _, cs := range po.Status.ContainerStatuses {
			if targetContainer == "" {
				targetContainer = cs.Name
			}
			sb.WriteString(fmt.Sprintf("- 容器 %s: Ready=%v RestartCount=%d Image=%s", cs.Name, cs.Ready, cs.RestartCount, cs.Image))
			if cs.State.Waiting != nil {
				sb.WriteString(fmt.Sprintf(" Waiting=%s(%s)", cs.State.Waiting.Reason, cs.State.Waiting.Message))
			}
			if cs.LastTerminationState.Terminated != nil {
				t := cs.LastTerminationState.Terminated
				sb.WriteString(fmt.Sprintf(" LastTerminated=ExitCode:%d,Reason:%s", t.ExitCode, t.Reason))
			}
			sb.WriteString("\n")
		}
		// Fetch recent events for this pod
		evList, _ := clientset.CoreV1().Events(ns).List(ctx, metav1.ListOptions{
			FieldSelector: "involvedObject.name=" + po.Name,
			Limit:         15,
		})
		if evList != nil && len(evList.Items) > 0 {
			sb.WriteString("近期 K8s Events:\n")
			for _, ev := range evList.Items {
				sb.WriteString(fmt.Sprintf("  [%s] %s: %s\n", ev.Type, ev.Reason, biz.SafeTruncateUTF8(ev.Message, 220)))
			}
		}
		if targetContainer != "" {
			tail := int64(100)
			if req.TailLines > 0 && req.TailLines <= 200 {
				tail = int64(req.TailLines)
			}
			logOpts := &corev1.PodLogOptions{
				Container: targetContainer,
				Previous:  req.PreviousLogs,
				TailLines: &tail,
			}
			rawLogs, lErr := clientset.CoreV1().Pods(ns).GetLogs(po.Name, logOpts).DoRaw(ctx)
			if lErr != nil && req.PreviousLogs {
				logOpts.Previous = false
				rawLogs, lErr = clientset.CoreV1().Pods(ns).GetLogs(po.Name, logOpts).DoRaw(ctx)
			}
			if lErr == nil && len(rawLogs) > 0 {
				lines := strings.Split(biz.RedactText(string(rawLogs)), "\n")
				kw := strings.ToLower(strings.TrimSpace(req.LogKeyword))
				sb.WriteString(fmt.Sprintf("\n容器 [%s] 日志 (previous=%v):\n", targetContainer, logOpts.Previous))
				matched := 0
				for _, ln := range lines {
					if strings.TrimSpace(ln) == "" {
						continue
					}
					if kw != "" && !strings.Contains(strings.ToLower(ln), kw) {
						continue
					}
					sb.WriteString(biz.SafeTruncateUTF8(ln, 300) + "\n")
					matched++
					if matched >= 60 {
						break
					}
				}
				if kw != "" && matched == 0 {
					sb.WriteString(fmt.Sprintf("（最近 %d 行日志中未匹配到关键词 %q）\n", tail, req.LogKeyword))
				}
			} else if lErr != nil {
				sb.WriteString(fmt.Sprintf("\n读取容器日志提示: %v\n", lErr))
			}
		}
		return biz.SafeTruncateUTF8(sb.String(), 14000), nil
	}

	// Workload (Deployment / StatefulSet / DaemonSet) quick inspection via CollectK8sContext
	windowEnd := time.Now()
	title, status, _, _, _, l1, l2, l3, _, _, cErr := p.CollectK8sContext(ctx, actor, biz.DiagnosisTarget{
		Scenario:     biz.ScenarioK8sWorkload,
		ClusterID:    req.ClusterID,
		Namespace:    ns,
		ResourceKind: req.ResourceKind,
		ResourceName: name,
	}, windowEnd.Add(-60*time.Minute), windowEnd)
	if cErr != nil {
		return "", cErr
	}
	summaryObj := map[string]any{
		"subject": title,
		"status":  status,
		"L1":      l1,
		"L2":      l2,
		"L3":      l3,
	}
	raw, _ := json.Marshal(summaryObj)
	return biz.SafeTruncateUTF8(biz.RedactText(string(raw)), 16000), nil
}
