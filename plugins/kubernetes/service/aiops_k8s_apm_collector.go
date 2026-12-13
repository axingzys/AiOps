package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	biz "github.com/ydcloud-dy/opshub/internal/biz/aiops"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

func (p *AIOpsK8sProvider) WithTracingBridge(bridge AIOpsTracingBridge) *AIOpsK8sProvider {
	if p != nil {
		p.tracing = bridge
	}
	return p
}

func buildTracingWorkbenchRoute(clusterID uint, namespace, view, serviceName, serviceGroup, traceID, spanID string, start, end time.Time) string {
	q := url.Values{}
	q.Set("clusterId", strconv.FormatUint(uint64(clusterID), 10))
	if namespace != "" {
		q.Set("namespace", namespace)
	}
	if !start.IsZero() && !end.IsZero() {
		q.Set("start", start.UTC().Format(time.RFC3339))
		q.Set("end", end.UTC().Format(time.RFC3339))
	}
	if traceID != "" {
		q.Set("mode", "id")
		q.Set("traceId", traceID)
		if spanID != "" {
			q.Set("spanId", spanID)
		}
	} else {
		q.Set("mode", "services")
		if view != "" && view != "service" {
			q.Set("apmView", view)
		}
		if serviceName != "" {
			q.Set("serviceName", serviceName)
			if serviceGroup != "" {
				q.Set("serviceNamespace", serviceGroup)
			}
		}
	}
	return "/kubernetes/tracing?" + q.Encode()
}

func inferPodOTelServiceName(pod *corev1.Pod, deploy *appsv1.Deployment, fallbackName string, observed []AIOpsAPMRow) (string, string) {
	var candidates []string
	var groupHint string

	extractFromContainers := func(cs []corev1.Container) {
		for _, c := range cs {
			for _, e := range c.Env {
				if e.Name == "OTEL_SERVICE_NAME" && strings.TrimSpace(e.Value) != "" {
					candidates = append(candidates, strings.TrimSpace(e.Value))
				}
				if e.Name == "OTEL_RESOURCE_ATTRIBUTES" && e.Value != "" {
					for _, kv := range strings.Split(e.Value, ",") {
						parts := strings.SplitN(strings.TrimSpace(kv), "=", 2)
						if len(parts) != 2 {
							continue
						}
						k, v := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
						if k == "service.name" && v != "" {
							candidates = append(candidates, v)
						} else if k == "service.namespace" && v != "" && groupHint == "" {
							groupHint = v
						}
					}
				}
			}
		}
	}

	if pod != nil {
		extractFromContainers(pod.Spec.Containers)
		for _, lk := range []string{"service.opentelemetry.io/name", "app.kubernetes.io/name", "app", "k8s-app"} {
			if v := strings.TrimSpace(pod.Labels[lk]); v != "" {
				candidates = append(candidates, v)
			}
		}
		if groupHint == "" {
			groupHint = strings.TrimSpace(pod.Labels["service.opentelemetry.io/namespace"])
		}
	}
	if deploy != nil {
		extractFromContainers(deploy.Spec.Template.Spec.Containers)
		candidates = append(candidates, deploy.Name)
		for _, lk := range []string{"app.kubernetes.io/name", "app"} {
			if v := strings.TrimSpace(deploy.Labels[lk]); v != "" {
				candidates = append(candidates, v)
			}
		}
	}
	if fallbackName != "" {
		candidates = append(candidates, fallbackName)
	}

	if len(observed) == 0 {
		if len(candidates) > 0 {
			return candidates[0], groupHint
		}
		return "", groupHint
	}

	// Exact match against observed APM services first
	for _, cand := range candidates {
		for _, row := range observed {
			if strings.EqualFold(row.Name, cand) {
				return row.Name, row.ServiceNamespace
			}
		}
	}
	// Prefix / substring match (e.g. pod name `order-api-7c9f8b-x2k` -> service `order-api`)
	for _, cand := range candidates {
		lowCand := strings.ToLower(cand)
		for _, row := range observed {
			lowRow := strings.ToLower(row.Name)
			if lowRow != "" && (strings.HasPrefix(lowCand, lowRow+"-") || strings.HasPrefix(lowRow, lowCand+"-")) {
				return row.Name, row.ServiceNamespace
			}
		}
	}
	return "", groupHint
}

func resolveBackingWorkloadOrPod(ctx context.Context, clientset *kubernetes.Clientset, ns, serviceName string) (*corev1.Pod, *appsv1.Deployment) {
	if clientset == nil || ns == "" || serviceName == "" {
		return nil, nil
	}
	sCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()

	if dep, err := clientset.AppsV1().Deployments(ns).Get(sCtx, serviceName, metav1.GetOptions{}); err == nil && dep != nil {
		if sel, sErr := metav1.LabelSelectorAsSelector(dep.Spec.Selector); sErr == nil && !sel.Empty() {
			if pods, pErr := clientset.CoreV1().Pods(ns).List(sCtx, metav1.ListOptions{LabelSelector: sel.String(), Limit: 40}); pErr == nil && len(pods.Items) > 0 {
				return pickMostAbnormalPod(pods.Items), dep
			}
		}
		return nil, dep
	}

	pods, err := clientset.CoreV1().Pods(ns).List(sCtx, metav1.ListOptions{Limit: 120})
	if err != nil || pods == nil {
		return nil, nil
	}
	var matched []corev1.Pod
	lowSvc := strings.ToLower(serviceName)
	for _, po := range pods.Items {
		inferred, _ := inferPodOTelServiceName(&po, nil, "", []AIOpsAPMRow{{Name: serviceName}})
		if strings.EqualFold(inferred, serviceName) || strings.HasPrefix(strings.ToLower(po.Name), lowSvc+"-") {
			matched = append(matched, po)
		}
	}
	if len(matched) == 0 {
		return nil, nil
	}
	best := pickMostAbnormalPod(matched)
	return best, resolveParentDeployment(sCtx, clientset, best)
}

func formatOptMs(v *float64) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprintf("%.1fms", *v)
}

func collectTraceCorrelatedPodLogs(
	ctx context.Context,
	clientset *kubernetes.Clientset,
	clusterID uint,
	lokiCfgJSON string,
	ns string,
	traceID string,
	targets []TraceLogsContext,
	windowStart, windowEnd time.Time,
) string {
	if traceID == "" {
		return ""
	}
	var matchedLines []string
	seenPod := map[string]bool{}
	tailLines := int64(250)
	limitBytes := int64(96 << 10)
	lowTID := strings.ToLower(traceID)

	for _, t := range targets {
		podName := strings.TrimSpace(t.Pod)
		tNS := nonEmpty(strings.TrimSpace(t.Namespace), ns)
		if podName == "" || seenPod[tNS+"/"+podName] || clientset == nil {
			continue
		}
		seenPod[tNS+"/"+podName] = true
		lCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		opts := &corev1.PodLogOptions{TailLines: &tailLines, LimitBytes: &limitBytes}
		if t.Container != "" {
			opts.Container = t.Container
		}
		raw, err := clientset.CoreV1().Pods(tNS).GetLogs(podName, opts).DoRaw(lCtx)
		cancel()
		if err != nil || len(raw) == 0 {
			continue
		}
		for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
			if strings.Contains(strings.ToLower(line), lowTID) {
				matchedLines = append(matchedLines, fmt.Sprintf("[%s] %s", podName, biz.SafeTruncateUTF8(biz.RedactText(strings.TrimSpace(line)), 320)))
				if len(matchedLines) >= 12 {
					break
				}
			}
		}
		if len(matchedLines) >= 12 {
			break
		}
	}

	if len(matchedLines) == 0 && lokiCfgJSON != "" && clientset != nil && ns != "" {
		var ep struct {
			Endpoint struct {
				Namespace string `json:"namespace"`
				Service   string `json:"service"`
				Port      int    `json:"port"`
			} `json:"endpoint"`
		}
		if err := jsonUnmarshalSafe(lokiCfgJSON, &ep); err == nil && ep.Endpoint.Namespace != "" && ep.Endpoint.Service != "" && ep.Endpoint.Port > 0 {
			lCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
			logQL := fmt.Sprintf(`{namespace=%q} |= %q`, ns, lowTID)
			proxyPath := fmt.Sprintf("/api/v1/namespaces/%s/services/%s:%d/proxy/loki/api/v1/query_range",
				ep.Endpoint.Namespace, ep.Endpoint.Service, ep.Endpoint.Port)
			raw, lErr := clientset.CoreV1().RESTClient().Get().
				AbsPath(proxyPath).
				Param("query", logQL).
				Param("start", strconv.FormatInt(windowStart.Add(-2*time.Minute).UnixNano(), 10)).
				Param("end", strconv.FormatInt(windowEnd.Add(1*time.Minute).UnixNano(), 10)).
				Param("limit", "12").
				DoRaw(lCtx)
			cancel()
			if lErr == nil && len(raw) > 0 {
				var parsed struct {
					Data struct {
						Result []struct {
							Stream map[string]string `json:"stream"`
							Values [][2]string       `json:"values"`
						} `json:"result"`
					} `json:"data"`
				}
				if jsonUnmarshalSafe(string(raw), &parsed) == nil {
					for _, st := range parsed.Data.Result {
						pName := nonEmpty(st.Stream["pod"], "loki")
						for _, v := range st.Values {
							matchedLines = append(matchedLines, fmt.Sprintf("[%s] %s", pName, biz.SafeTruncateUTF8(biz.RedactText(strings.TrimSpace(v[1])), 320)))
							if len(matchedLines) >= 12 {
								break
							}
						}
					}
				}
			}
		}
	}
	return strings.Join(matchedLines, "\n")
}

func jsonUnmarshalSafe(raw string, out any) error {
	return json.Unmarshal([]byte(raw), out)
}

func (p *AIOpsK8sProvider) loadClusterLokiConfigJSON(ctx context.Context, clusterID uint) string {
	if p == nil || p.db == nil || clusterID == 0 {
		return ""
	}
	var lokiCfg struct {
		ConfigJSON string `gorm:"column:config_json"`
	}
	if err := p.db.WithContext(ctx).Table("k8s_integration_bindings").
		Select("config_json").
		Where("cluster_id = ? AND integration_key = ? AND deleted_at IS NULL", clusterID, "loki").
		Limit(1).Scan(&lokiCfg).Error; err == nil {
		return lokiCfg.ConfigJSON
	}
	return ""
}

// enrichWithAPMAndTraces augments L3 (RED metrics, endpoint/instance outliers,
// critical-path trace spans & traceId logs) and L5 (upstream/downstream service graph
// + external middleware virtual nodes & linked Host/DB targets).
func (p *AIOpsK8sProvider) enrichWithAPMAndTraces(
	ctx context.Context,
	actor biz.ActorContext,
	clientset *kubernetes.Clientset,
	clusterID uint,
	ns string,
	focusPod *corev1.Pod,
	ownerDeploy *appsv1.Deployment,
	explicitSvc, explicitGroup, explicitEndpoint, callerSvc string,
	windowStart, windowEnd time.Time,
) (
	l3Facts []biz.EvidenceFact,
	l5Facts []biz.EvidenceFact,
	topoNodes []biz.TopologyNode,
	actions []biz.ActionLink,
	downstreamTargets []biz.APMDownstreamTarget,
	hasL3Anom bool,
) {
	if p == nil || p.tracing == nil || clusterID == 0 || ns == "" {
		return
	}

	// 1. First fetch namespace-level snapshot (or focused if explicitSvc already known)
	snap, err := p.tracing.CollectNamespaceAPMSnapshot(ctx, clusterID, actor.UserID, ns, explicitSvc, explicitGroup, windowStart, windowEnd)
	if err != nil || (snap.Coverage == "empty" && len(snap.Services) == 0 && len(snap.Edges) == 0) {
		return
	}

	svcName, svcGroup := strings.TrimSpace(explicitSvc), strings.TrimSpace(explicitGroup)
	if svcName == "" {
		fallback := ""
		if ownerDeploy != nil {
			fallback = ownerDeploy.Name
		} else if focusPod != nil {
			fallback = focusPod.Name
		}
		svcName, svcGroup = inferPodOTelServiceName(focusPod, ownerDeploy, fallback, snap.Services)
		if svcName != "" {
			// Refetch with focusService so endpoint & instance rankings are populated
			if focusedSnap, fErr := p.tracing.CollectNamespaceAPMSnapshot(ctx, clusterID, actor.UserID, ns, svcName, svcGroup, windowStart, windowEnd); fErr == nil {
				snap = focusedSnap
			}
		}
	}
	if svcName == "" {
		return
	}

	actions = append(actions, biz.ActionLink{
		Type:        "k8s_tracing",
		Label:       "链路追踪拓扑",
		RoutePath:   buildTracingWorkbenchRoute(clusterID, ns, "topology", svcName, svcGroup, "", "", windowStart, windowEnd),
		ClusterID:   clusterID,
		Namespace:   ns,
		ServiceName: svcName,
	})

	// 2. Service RED / P95 / Apdex summary in L3
	var matchedSvc *AIOpsAPMRow
	for i := range snap.Services {
		if strings.EqualFold(snap.Services[i].Name, svcName) {
			matchedSvc = &snap.Services[i]
			svcName = matchedSvc.Name
			svcGroup = matchedSvc.ServiceNamespace
			break
		}
	}

	var sampleMinMs float64
	needTraceSample := false

	if matchedSvc != nil && matchedSvc.Requests > 0 {
		sev := "normal"
		errState := "normal"
		if matchedSvc.ErrorRate >= 5.0 {
			sev, errState = "critical", "critical"
			hasL3Anom, needTraceSample = true, true
		} else if matchedSvc.ErrorRate > 0.5 {
			sev, errState = "warning", "elevated"
			hasL3Anom, needTraceSample = true, true
		}
		p95State := "normal"
		if matchedSvc.P95Ms != nil {
			if *matchedSvc.P95Ms >= 2000 {
				if sev == "normal" {
					sev = "warning"
				}
				p95State = "critical"
				hasL3Anom, needTraceSample = true, true
				sampleMinMs = maxFloat(800, *matchedSvc.P95Ms*0.7)
			} else if *matchedSvc.P95Ms >= 900 {
				p95State = "elevated"
				needTraceSample = true
				sampleMinMs = 600
			}
		}
		metrics := []biz.FormattedMetric{
			{Label: "吞吐 RPM", ValueText: fmt.Sprintf("%.2f (总请求 %.0f)", matchedSvc.RPM, matchedSvc.Requests), State: "normal"},
			{Label: "错误率", ValueText: fmt.Sprintf("%.2f%% (失败 %.0f)", matchedSvc.ErrorRate, matchedSvc.FailedRequests), State: errState},
			{Label: "P95 延迟", ValueText: formatOptMs(matchedSvc.P95Ms), State: p95State},
		}
		if matchedSvc.Apdex != nil {
			apSt := "normal"
			if *matchedSvc.Apdex < 0.75 {
				apSt = "critical"
			} else if *matchedSvc.Apdex < 0.9 {
				apSt = "elevated"
			}
			metrics = append(metrics, biz.FormattedMetric{Label: "Apdex", ValueText: fmt.Sprintf("%.2f", *matchedSvc.Apdex), State: apSt})
		}
		l3Facts = append(l3Facts, biz.EvidenceFact{
			Layer:    biz.LayerL3LogTrace,
			Category: "APM服务黄金指标(RED)",
			Severity: sev,
			Title: fmt.Sprintf("APM 服务 %s 窗口期请求 %.0f 次 (%.2f RPM)，错误率 %.2f%%，平均耗时 %s，P95=%s",
				svcName, matchedSvc.Requests, matchedSvc.RPM, matchedSvc.ErrorRate, formatOptMs(matchedSvc.AvgMs), formatOptMs(matchedSvc.P95Ms)),
			Metrics: metrics,
			JumpLink: &biz.ActionLink{
				Type:        "k8s_tracing",
				Label:       "查看服务观测概览",
				RoutePath:   buildTracingWorkbenchRoute(clusterID, ns, "service", svcName, svcGroup, "", "", windowStart, windowEnd),
				ClusterID:   clusterID,
				Namespace:   ns,
				ServiceName: svcName,
			},
		})
	}

	// 3. Top Slow / Error Endpoints in L3
	if len(snap.Endpoints) > 0 {
		var epLines []string
		epSev := "info"
		sortedEP := append([]AIOpsAPMRow(nil), snap.Endpoints...)
		sort.Slice(sortedEP, func(i, j int) bool {
			if sortedEP[i].FailedRequests != sortedEP[j].FailedRequests {
				return sortedEP[i].FailedRequests > sortedEP[j].FailedRequests
			}
			return derefOpt(sortedEP[i].P95Ms) > derefOpt(sortedEP[j].P95Ms)
		})
		for idx, ep := range sortedEP {
			if idx >= 6 && (explicitEndpoint == "" || ep.Name != explicitEndpoint) {
				continue
			}
			if ep.Requests <= 0 {
				continue
			}
			flag := ""
			if ep.ErrorRate >= 5 || derefOpt(ep.P95Ms) >= 1500 {
				flag = " [异常劣化]"
				epSev = "warning"
				hasL3Anom, needTraceSample = true, true
			}
			epLines = append(epLines, fmt.Sprintf("端点=%-38s | 请求=%.0f (%.2f RPM) | 错误率=%.2f%% | Avg=%s | P95=%s%s",
				ep.Name, ep.Requests, ep.RPM, ep.ErrorRate, formatOptMs(ep.AvgMs), formatOptMs(ep.P95Ms), flag))
		}
		if len(epLines) > 0 {
			l3Facts = append(l3Facts, biz.EvidenceFact{
				Layer:       biz.LayerL3LogTrace,
				Category:    "APM接口延迟与报错分布",
				Severity:    epSev,
				Title:       fmt.Sprintf("服务 %s Top %d 活跃端点性能与错误分布", svcName, len(epLines)),
				DetailBlock: strings.Join(epLines, "\n"),
				BlockLang:   "text",
			})
		}
	}

	// 4. Single-Instance Outlier Detection across sibling Pod instances
	if len(snap.Instances) >= 2 {
		var activeInst []AIOpsAPMRow
		for _, in := range snap.Instances {
			if in.Requests >= 3 {
				activeInst = append(activeInst, in)
			}
		}
		if len(activeInst) >= 2 {
			sort.Slice(activeInst, func(i, j int) bool {
				return derefOpt(activeInst[i].AvgMs) < derefOpt(activeInst[j].AvgMs)
			})
			medianAvg := derefOpt(activeInst[len(activeInst)/2].AvgMs)
			var outlierNotes []string
			var allLines []string
			for _, in := range activeInst {
				avg := derefOpt(in.AvgMs)
				allLines = append(allLines, fmt.Sprintf("实例=%-36s | 请求=%.0f | 错误率=%.2f%% | 平均耗时=%.1fms",
					in.Name, in.Requests, in.ErrorRate, avg))
				if (medianAvg > 0 && avg >= maxFloat(300, medianAvg*2.2)) || in.ErrorRate >= 8.0 {
					outlierNotes = append(outlierNotes, fmt.Sprintf("%s (Avg=%.1fms vs 中位=%.1fms, 错误率=%.1f%%)", in.Name, avg, medianAvg, in.ErrorRate))
				}
			}
			if len(outlierNotes) > 0 && len(outlierNotes) < len(activeInst) {
				hasL3Anom = true
				l3Facts = append(l3Facts, biz.EvidenceFact{
					Layer:       biz.LayerL3LogTrace,
					Category:    "APM单实例长尾偏离(Outlier)",
					Severity:    "warning",
					Title:       fmt.Sprintf("检测到单实例性能偏离：%s 明显劣化于同服务其他副本（高度疑似单节点或局部连接池异常）", strings.Join(outlierNotes, ", ")),
					DetailBlock: strings.Join(allLines, "\n"),
					BlockLang:   "text",
				})
			}
		}
	}

	// 5. Upstream & Downstream APM Service-Graph Edges + External Middleware Penetration in L5
	nodeByName := map[string]AIOpsAPMNode{}
	for _, n := range snap.Nodes {
		nodeByName[n.Name] = n
	}

	var upstreamLines []string
	var downstreamLines []string
	downSev := "normal"

	for _, e := range snap.Edges {
		if strings.EqualFold(e.TargetName, svcName) {
			if callerSvc != "" && strings.EqualFold(e.SourceName, callerSvc) && (e.ErrorRate > 0 || derefOpt(e.P95Ms) >= 1000) {
				needTraceSample = true
			}
			upstreamLines = append(upstreamLines, fmt.Sprintf("%s → %s | 请求=%.0f (%.2f RPM) | 错误率=%.2f%% | Avg=%s | P95=%s",
				e.SourceName, e.TargetName, e.Requests, e.RPM, e.ErrorRate, formatOptMs(e.AvgMs), formatOptMs(e.P95Ms)))
			upSt := "healthy"
			if e.ErrorRate >= 5 {
				upSt = "critical"
			} else if e.ErrorRate > 0 || derefOpt(e.P95Ms) >= 1200 {
				upSt = "warning"
			}
			if len(topoNodes) < 2 {
				topoNodes = append(topoNodes, biz.TopologyNode{
					Role:     "upstream",
					ID:       "apm-up:" + e.SourceName,
					Name:     e.SourceName,
					Subtitle: fmt.Sprintf("上游调用 %.1f RPM · 错 %.1f%%", e.RPM, e.ErrorRate),
					Status:   upSt,
					Layer:    biz.LayerL3LogTrace,
				})
			}
		}

		if strings.EqualFold(e.SourceName, svcName) {
			tNode, hasNode := nodeByName[e.TargetName]
			label := e.TargetName
			assetNote := ""
			if hasNode && tNode.External {
				disp := nonEmpty(tNode.Alias, nonEmpty(tNode.DisplayName, tNode.Name))
				label = fmt.Sprintf("[外部%s] %s (%s)", ExternalMiddlewareLabel(tNode.MiddlewareType), disp, nonEmpty(tNode.ResolvedIP, tNode.Endpoint))
				var binds []string
				var linkedDBIDs []uint
				var linkedHostID uint
				if tNode.LinkedHost != nil {
					linkedHostID = tNode.LinkedHost.ID
					binds = append(binds, fmt.Sprintf("关联主机=%s(%s, 磁盘%.1f%%)", tNode.LinkedHost.Name, tNode.LinkedHost.IP, tNode.LinkedHost.DiskUsage))
				}
				for _, db := range tNode.LinkedDatabases {
					linkedDBIDs = append(linkedDBIDs, db.ID)
					binds = append(binds, fmt.Sprintf("关联数据库=%s(%s#%d)", db.Name, strings.ToUpper(db.DBType), db.ID))
				}
				if len(binds) > 0 {
					assetNote = " | " + strings.Join(binds, ", ")
				}
				downstreamTargets = append(downstreamTargets, biz.APMDownstreamTarget{
					Canonical:      tNode.Name,
					DisplayName:    disp,
					Alias:          tNode.Alias,
					MiddlewareType: tNode.MiddlewareType,
					Endpoint:       tNode.Endpoint,
					ResolvedIP:     tNode.ResolvedIP,
					Requests:       e.Requests,
					FailedRequests: e.FailedRequests,
					RPM:            e.RPM,
					ErrorRate:      e.ErrorRate,
					AvgMs:          e.AvgMs,
					P95Ms:          e.P95Ms,
					LinkedHostID:   linkedHostID,
					LinkedDBIDs:    linkedDBIDs,
				})
				extSt := "healthy"
				if e.ErrorRate >= 5 {
					extSt = "critical"
				} else if e.ErrorRate > 0 || derefOpt(e.P95Ms) >= 800 {
					extSt = "warning"
				}
				topoNodes = append(topoNodes, biz.TopologyNode{
					Role:     "downstream_db",
					ID:       "apm-ext:" + tNode.Name,
					Name:     disp,
					Subtitle: fmt.Sprintf("%s · P95 %s · 错 %.1f%%", ExternalMiddlewareLabel(tNode.MiddlewareType), formatOptMs(e.P95Ms), e.ErrorRate),
					Status:   extSt,
					Layer:    biz.LayerL5NetDep,
				})
			}
			if e.ErrorRate >= 5 {
				downSev = "critical"
				needTraceSample = true
			} else if (e.ErrorRate > 0 || derefOpt(e.P95Ms) >= 1000) && downSev == "normal" {
				downSev = "warning"
				needTraceSample = true
			}
			downstreamLines = append(downstreamLines, fmt.Sprintf("%s → %s | 请求=%.0f (%.2f RPM) | 错误率=%.2f%% | Avg=%s | P95=%s%s",
				e.SourceName, label, e.Requests, e.RPM, e.ErrorRate, formatOptMs(e.AvgMs), formatOptMs(e.P95Ms), assetNote))
		}
	}

	if len(upstreamLines) > 0 {
		l5Facts = append(l5Facts, biz.EvidenceFact{
			Layer:       biz.LayerL5NetDep,
			Category:    "APM上游调用方态势",
			Severity:    "info",
			Title:       fmt.Sprintf("服务 %s 存在 %d 条上游调用入边", svcName, len(upstreamLines)),
			DetailBlock: strings.Join(upstreamLines, "\n"),
			BlockLang:   "text",
		})
	}
	if len(downstreamLines) > 0 {
		l5Facts = append(l5Facts, biz.EvidenceFact{
			Layer:       biz.LayerL5NetDep,
			Category:    "APM下游服务与外部中间件依赖边",
			Severity:    downSev,
			Title:       fmt.Sprintf("服务 %s 运行时实际调用 %d 个下游服务/外部中间件依赖", svcName, len(downstreamLines)),
			DetailBlock: strings.Join(downstreamLines, "\n"),
			BlockLang:   "text",
			JumpLink: &biz.ActionLink{
				Type:        "k8s_tracing",
				Label:       "打开服务调用拓扑",
				RoutePath:   buildTracingWorkbenchRoute(clusterID, ns, "topology", svcName, svcGroup, "", "", windowStart, windowEnd),
				ClusterID:   clusterID,
				Namespace:   ns,
				ServiceName: svcName,
			},
		})
	}

	// Sort downstreamTargets so degraded/error or slowest external targets penetrate first
	sort.Slice(downstreamTargets, func(i, j int) bool {
		if downstreamTargets[i].FailedRequests != downstreamTargets[j].FailedRequests {
			return downstreamTargets[i].FailedRequests > downstreamTargets[j].FailedRequests
		}
		return derefOpt(downstreamTargets[i].P95Ms) > derefOpt(downstreamTargets[j].P95Ms)
	})

	// 6. Representative Error / Slow Trace Critical-Path Sampling in L3
	if snap.TraceReady && (needTraceSample || callerSvc != "" || explicitEndpoint != "") {
		var sampled []CompressedTraceDigest
		// Prefer error traces first
		errReq := AIOpsTraceSampleRequest{
			Namespace:        ns,
			ServiceName:      svcName,
			ServiceNamespace: svcGroup,
			CallerService:    callerSvc,
			Endpoint:         explicitEndpoint,
			ErrorOnly:        true,
			Start:            windowStart,
			End:              windowEnd,
			Limit:            1,
		}
		if errTraces, sErr := p.tracing.SampleRepresentativeTraces(ctx, clusterID, actor.UserID, errReq); sErr == nil && len(errTraces) > 0 {
			sampled = append(sampled, errTraces...)
		}
		if len(sampled) < 2 {
			slowReq := AIOpsTraceSampleRequest{
				Namespace:        ns,
				ServiceName:      svcName,
				ServiceNamespace: svcGroup,
				CallerService:    callerSvc,
				Endpoint:         explicitEndpoint,
				MinDurationMs:    sampleMinMs,
				ErrorOnly:        false,
				Start:            windowStart,
				End:              windowEnd,
				Limit:            1,
			}
			if slowTraces, sErr := p.tracing.SampleRepresentativeTraces(ctx, clusterID, actor.UserID, slowReq); sErr == nil {
				for _, st := range slowTraces {
					if len(sampled) == 0 || sampled[0].TraceID != st.TraceID {
						sampled = append(sampled, st)
					}
				}
			}
		}

		lokiCfg := p.loadClusterLokiConfigJSON(ctx, clusterID)
		for _, dg := range sampled {
			tSev := "info"
			if dg.ErrorSpanCount > 0 {
				tSev = "critical"
				hasL3Anom = true
			} else if dg.TotalDurationMs >= 1000 {
				tSev = "warning"
				hasL3Anom = true
			}
			bestSpan := ""
			if len(dg.ErrorSpans) > 0 {
				bestSpan = dg.ErrorSpans[0].SpanID
			} else if len(dg.TopBottlenecks) > 0 {
				bestSpan = dg.TopBottlenecks[0].SpanID
			}
			block := dg.FormattedReport
			if corrLogs := collectTraceCorrelatedPodLogs(ctx, clientset, clusterID, lokiCfg, ns, dg.TraceID, dg.LogTargets, windowStart, windowEnd); corrLogs != "" {
				block += "\n\n[同 TraceID 关联容器日志]:\n" + corrLogs
			}
			l3Facts = append(l3Facts, biz.EvidenceFact{
				Layer:       biz.LayerL3LogTrace,
				Category:    "Tempo调用链关键路径剖析",
				Severity:    tSev,
				Title:       fmt.Sprintf("抽样代表性调用链 %s (%s :: %s, 总耗时 %.1fms, 异常片段 %d 个)", dg.TraceID, dg.RootService, dg.RootOperation, dg.TotalDurationMs, dg.ErrorSpanCount),
				DetailBlock: block,
				BlockLang:   "text",
				JumpLink: &biz.ActionLink{
					Type:      "k8s_tracing",
					Label:     "打开调用链瀑布图",
					RoutePath: buildTracingWorkbenchRoute(clusterID, ns, "", "", "", dg.TraceID, bestSpan, windowStart, windowEnd),
					ClusterID: clusterID,
					Namespace: ns,
					TraceID:   dg.TraceID,
					SpanID:    bestSpan,
				},
			})
		}
	}

	return
}

// collectTraceScenario handles ScenarioK8sTrace triggered directly from TracingWorkbench:
// 1) Specific TraceID (+ SpanID) waterfall RCA
// 2) External Middleware Virtual Node (ExternalPeer) blast-radius & cross-host/DB RCA
// 3) APM Service / Anomaly Call Edge / Slow Endpoint RCA
func (p *AIOpsK8sProvider) collectTraceScenario(
	ctx context.Context,
	actor biz.ActorContext,
	clientset *kubernetes.Clientset,
	clusterID uint,
	clusterName string,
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
	ns := nonEmpty(strings.TrimSpace(target.Namespace), "default")
	subjectMeta = map[string]string{"集群": clusterName, "命名空间": ns}
	subjectStatus = "healthy"
	l1 = biz.LayerSummary{Key: biz.LayerL1Instance, Title: biz.LayerTitle(biz.LayerL1Instance), Status: biz.LayerStatusHealthy}
	l2 = biz.LayerSummary{Key: biz.LayerL2Change, Title: biz.LayerTitle(biz.LayerL2Change), Status: biz.LayerStatusHealthy}
	l3 = biz.LayerSummary{Key: biz.LayerL3LogTrace, Title: biz.LayerTitle(biz.LayerL3LogTrace), Status: biz.LayerStatusHealthy}

	if p.tracing == nil {
		return "", "unknown", subjectMeta, nil, nil, l1, l2, l3, nil, nil, errors.New("链路追踪取证服务未就绪")
	}

	// Sub-mode 1: Direct TraceID (+ optional focus SpanID) Waterfall RCA
	if tid := strings.ToLower(strings.TrimSpace(target.TraceID)); tid != "" {
		tStart := time.Now()
		subjectTitle = fmt.Sprintf("调用链深度解读 · %s", tid[:minInt(12, len(tid))])
		subjectMeta["Trace ID"] = tid
		if target.SpanID != "" {
			subjectMeta["聚焦 Span"] = target.SpanID
		}
		quickActions = append(quickActions, biz.ActionLink{
			Type:      "k8s_tracing",
			Label:     "返回调用链瀑布图",
			RoutePath: buildTracingWorkbenchRoute(clusterID, ns, "", "", "", tid, target.SpanID, windowStart.Add(-2*time.Hour), windowEnd),
			ClusterID: clusterID,
			Namespace: ns,
			TraceID:   tid,
			SpanID:    target.SpanID,
		})

		digest, fErr := p.tracing.FetchTraceCriticalPath(ctx, clusterID, actor.UserID, ns, tid, target.SpanID, windowStart.Add(-6*time.Hour), windowEnd.Add(2*time.Minute))
		if fErr != nil {
			return "", "unknown", subjectMeta, nil, nil, l1, l2, l3, nil, nil, fmt.Errorf("读取调用链 %s 失败: %w", tid, fErr)
		}
		subjectMeta["入口服务"] = fmt.Sprintf("%s :: %s", digest.RootService, digest.RootOperation)
		subjectMeta["链路总耗时"] = fmt.Sprintf("%.1f ms (%d Spans / %d 服务)", digest.TotalDurationMs, digest.SpanCount, digest.ServiceCount)

		tSev := "normal"
		if digest.ErrorSpanCount > 0 {
			tSev = "critical"
			subjectStatus = "critical"
			l3.Status = biz.LayerStatusAnomaly
		} else if digest.TotalDurationMs >= 1000 {
			tSev = "warning"
			subjectStatus = "warning"
			l3.Status = biz.LayerStatusAnomaly
		}

		// Pick primary bottleneck Pod/Service to inspect L1, L2 & L4
		primarySvc := digest.RootService
		primaryPodName := ""
		if len(digest.ErrorSpans) > 0 {
			primarySvc = nonEmpty(digest.ErrorSpans[0].ServiceName, primarySvc)
			primaryPodName = digest.ErrorSpans[0].PodName
		} else if len(digest.TopBottlenecks) > 0 {
			primarySvc = nonEmpty(digest.TopBottlenecks[0].ServiceName, primarySvc)
			primaryPodName = digest.TopBottlenecks[0].PodName
		}

		var focusPod *corev1.Pod
		var ownerDeploy *appsv1.Deployment
		if primaryPodName != "" {
			if po, pErr := clientset.CoreV1().Pods(ns).Get(ctx, primaryPodName, metav1.GetOptions{}); pErr == nil && po != nil {
				focusPod = po
				ownerDeploy = resolveParentDeployment(ctx, clientset, po)
			}
		}
		if focusPod == nil && primarySvc != "" {
			focusPod, ownerDeploy = resolveBackingWorkloadOrPod(ctx, clientset, ns, primarySvc)
		}

		var candidateTexts []string
		candidateTexts = append(candidateTexts, digest.ExternalPeers...)

		if focusPod != nil {
			subjectMeta["瓶颈/异常 Pod"] = focusPod.Name
			podAnom, podFacts, podTexts := inspectPodL1(ctx, p.clusters, clientset, clusterID, focusPod, windowStart)
			candidateTexts = append(candidateTexts, podTexts...)
			l1.Facts = append(l1.Facts, podFacts...)
			if podAnom {
				l1.Status = biz.LayerStatusAnomaly
				subjectStatus = "critical"
				l1.Headline = l1.Facts[0].Title
			} else {
				l1.Headline = fmt.Sprintf("关键瓶颈所在 Pod/%s 容器编排与探针状态正常", focusPod.Name)
			}
			topo = append(topo, biz.TopologyNode{
				Role:     "pod",
				ID:       "pod:" + focusPod.Name,
				Name:     focusPod.Name,
				Subtitle: fmt.Sprintf("%s · 瓶颈服务 %s", ns, primarySvc),
				Status:   map[bool]string{true: "critical", false: "healthy"}[podAnom],
				Layer:    biz.LayerL1Instance,
			})
		} else {
			l1.Headline = fmt.Sprintf("链路入口 %s 共跨越 %d 个服务、%d 个片段", digest.RootService, digest.ServiceCount, digest.SpanCount)
			l1.Facts = append(l1.Facts, biz.EvidenceFact{
				Layer:    biz.LayerL1Instance,
				Category: "调用链实例概览",
				Severity: "info",
				Title:    l1.Headline,
			})
		}
		l1.DurationMs = time.Since(tStart).Milliseconds()

		// L2 changes for primary workload/namespace
		tL2 := time.Now()
		chFacts, chTexts, _ := p.collectK8sChangesL2(ctx, clientset, clusterID, ns, focusPod, ownerDeploy, windowStart, windowEnd)
		candidateTexts = append(candidateTexts, chTexts...)
		l2.Facts = append(l2.Facts, chFacts...)
		for _, f := range l2.Facts {
			if f.Severity == "warning" || f.Severity == "critical" {
				l2.Status = biz.LayerStatusAnomaly
				l2.Headline = f.Title
				break
			}
		}
		if l2.Headline == "" {
			l2.Headline = fmt.Sprintf("窗口期内命名空间 %s 未检测到关联发版或配置变更", ns)
			if len(l2.Facts) == 0 {
				l2.Facts = append(l2.Facts, biz.EvidenceFact{Layer: biz.LayerL2Change, Category: "变更基线核查", Severity: "normal", Title: l2.Headline})
			}
		}
		l2.DurationMs = time.Since(tL2).Milliseconds()

		// L3 Trace Critical Path + Correlated Pod Logs + APM service baseline
		tL3 := time.Now()
		lokiCfg := p.loadClusterLokiConfigJSON(ctx, clusterID)
		reportBlock := digest.FormattedReport
		if corrLogs := collectTraceCorrelatedPodLogs(ctx, clientset, clusterID, lokiCfg, ns, tid, digest.LogTargets, windowStart, windowEnd); corrLogs != "" {
			reportBlock += "\n\n[同 TraceID 精确关联容器日志]:\n" + corrLogs
		}
		l3.Facts = append(l3.Facts, biz.EvidenceFact{
			Layer:       biz.LayerL3LogTrace,
			Category:    "目标调用链关键路径解包",
			Severity:    tSev,
			Title:       fmt.Sprintf("Trace %s 总耗时 %.1fms，跨 %d 个服务，独占耗时瓶颈与异常片段剖析", tid, digest.TotalDurationMs, digest.ServiceCount),
			DetailBlock: reportBlock,
			BlockLang:   "text",
		})

		apmL3, apmL5, apmTopo, _, downTargets, apmAnom := p.enrichWithAPMAndTraces(
			ctx, actor, clientset, clusterID, ns, focusPod, ownerDeploy, primarySvc, "", "", "", windowStart, windowEnd,
		)
		// Append service RED & outlier facts without duplicating sampled trace fact
		for _, f := range apmL3 {
			if f.Category != "Tempo调用链关键路径剖析" {
				l3.Facts = append(l3.Facts, f)
			}
		}
		if apmAnom && l3.Status == biz.LayerStatusHealthy {
			l3.Status = biz.LayerStatusAnomaly
		}
		l3.Headline = l3.Facts[0].Title
		l3.DurationMs = time.Since(tL3).Milliseconds()

		l5Partial = append(l5Partial, apmL5...)
		topo = append(topo, apmTopo...)

		if focusPod != nil && focusPod.Spec.NodeName != "" {
			nodeLink = buildNodeLink(ctx, clientset, clusterID, clusterName, focusPod.Spec.NodeName, focusPod.Status.HostIP)
		} else {
			nodeLink = &biz.K8sNodeLink{ClusterID: clusterID, ClusterName: clusterName}
		}
		nodeLink.CandidateEndpoints = biz.ExtractEndpoints(candidateTexts...)
		nodeLink.APMDownstreamTargets = downTargets
		return subjectTitle, subjectStatus, subjectMeta, quickActions, topo, l1, l2, l3, l5Partial, nodeLink, nil
	}

	// Sub-mode 2: External Middleware Virtual Node (ExternalPeer) Blast-Radius & Cross-Domain Penetration
	if extPeerRaw := strings.TrimSpace(target.ExternalPeer); extPeerRaw != "" {
		peer, ok := ParseExternalTopologyPeer(extPeerRaw)
		if !ok {
			return "", "unknown", subjectMeta, nil, nil, l1, l2, l3, nil, nil, errors.New("无效的外部中间件节点标识")
		}
		t0 := time.Now()
		snap, sErr := p.tracing.CollectNamespaceAPMSnapshot(ctx, clusterID, actor.UserID, ns, "", "", windowStart, windowEnd)
		if sErr != nil {
			return "", "unknown", subjectMeta, nil, nil, l1, l2, l3, nil, nil, fmt.Errorf("查询 APM 外部依赖拓扑失败: %w", sErr)
		}

		var extNode *AIOpsAPMNode
		for i := range snap.Nodes {
			if snap.Nodes[i].External && snap.Nodes[i].Name == peer.Canonical {
				extNode = &snap.Nodes[i]
				break
			}
		}
		dispName := peer.DisplayName
		if extNode != nil && extNode.Alias != "" {
			dispName = extNode.Alias
		}
		subjectTitle = fmt.Sprintf("外部%s依赖研判 · %s", ExternalMiddlewareLabel(peer.MiddlewareType), dispName)
		subjectMeta["中间件类型"] = ExternalMiddlewareLabel(peer.MiddlewareType)
		subjectMeta["节点标识"] = peer.Canonical
		if extNode != nil && extNode.ResolvedIP != "" {
			subjectMeta["K8s Endpoints 解析 IP"] = extNode.ResolvedIP
		}

		quickActions = append(quickActions, biz.ActionLink{
			Type:      "k8s_tracing",
			Label:     "返回服务拓扑",
			RoutePath: buildTracingWorkbenchRoute(clusterID, ns, "topology", "", "", "", "", windowStart, windowEnd),
			ClusterID: clusterID,
			Namespace: ns,
		})

		var callers []string
		var callerLines []string
		totalReq, totalFail, totalRPM, maxP95 := 0.0, 0.0, 0.0, 0.0
		for _, e := range snap.Edges {
			if e.TargetName == peer.Canonical {
				callers = append(callers, e.SourceName)
				totalReq += e.Requests
				totalFail += e.FailedRequests
				totalRPM += e.RPM
				if p95 := derefOpt(e.P95Ms); p95 > maxP95 {
					maxP95 = p95
				}
				callerLines = append(callerLines, fmt.Sprintf("上游服务=%-28s | 请求=%.0f (%.2f RPM) | 失败=%.0f (%.2f%%) | Avg=%s | P95=%s",
					e.SourceName, e.Requests, e.RPM, e.FailedRequests, e.ErrorRate, formatOptMs(e.AvgMs), formatOptMs(e.P95Ms)))
				cSt := "healthy"
				if e.ErrorRate >= 5 {
					cSt = "critical"
				} else if e.ErrorRate > 0 || derefOpt(e.P95Ms) >= 1000 {
					cSt = "warning"
				}
				if len(topo) < 3 {
					topo = append(topo, biz.TopologyNode{
						Role:     "upstream",
						ID:       "caller:" + e.SourceName,
						Name:     e.SourceName,
						Subtitle: fmt.Sprintf("%.1f RPM · P95 %s", e.RPM, formatOptMs(e.P95Ms)),
						Status:   cSt,
						Layer:    biz.LayerL1Instance,
					})
				}
			}
		}
		errRate := 0.0
		if totalReq > 0 {
			errRate = 100 * totalFail / totalReq
		}
		sev := "normal"
		if errRate >= 5 {
			sev, subjectStatus, l1.Status = "critical", "critical", biz.LayerStatusAnomaly
		} else if errRate > 0 || maxP95 >= 1000 {
			sev, subjectStatus, l1.Status = "warning", "warning", biz.LayerStatusAnomaly
		}
		l1.Headline = fmt.Sprintf("外部%s节点 %s 当前承载 %d 个 K8s 微服务调用（总计 %.2f RPM，错误率 %.2f%%，峰值 P95=%.1fms）",
			ExternalMiddlewareLabel(peer.MiddlewareType), dispName, len(callers), totalRPM, errRate, maxP95)
		l1.Facts = append(l1.Facts, biz.EvidenceFact{
			Layer:       biz.LayerL1Instance,
			Category:    "外部中间件爆炸半径(Blast Radius)",
			Severity:    sev,
			Title:       l1.Headline,
			DetailBlock: strings.Join(callerLines, "\n"),
			BlockLang:   "text",
		})
		l1.DurationMs = time.Since(t0).Milliseconds()

		topo = append(topo, biz.TopologyNode{
			Role:     "downstream_db",
			ID:       "ext:" + peer.Canonical,
			Name:     dispName,
			Subtitle: fmt.Sprintf("%s · 错 %.1f%% · P95 %.0fms", ExternalMiddlewareLabel(peer.MiddlewareType), errRate, maxP95),
			Status:   map[string]string{"critical": "critical", "warning": "warning", "normal": "healthy"}[sev],
			Layer:    biz.LayerL5NetDep,
		})

		// L2: Namespace config/deployment changes that might have altered external DB/MQ client settings
		tL2 := time.Now()
		chFacts, _, _ := p.collectK8sChangesL2(ctx, clientset, clusterID, ns, nil, nil, windowStart, windowEnd)
		l2.Facts = append(l2.Facts, chFacts...)
		for _, f := range l2.Facts {
			if f.Severity == "warning" || f.Severity == "critical" {
				l2.Status = biz.LayerStatusAnomaly
				l2.Headline = f.Title
				break
			}
		}
		if l2.Headline == "" {
			l2.Headline = fmt.Sprintf("窗口期内上游命名空间 %s 未发现 YAML 或配置修改审计", ns)
			l2.Facts = append(l2.Facts, biz.EvidenceFact{Layer: biz.LayerL2Change, Category: "上游K8s变更核查", Severity: "normal", Title: l2.Headline})
		}
		l2.DurationMs = time.Since(tL2).Milliseconds()

		// L3: External Peer Sampled Operation Insights + Sample Trace Critical-Path
		tL3 := time.Now()
		if len(callers) > 0 {
			insights, iErr := p.tracing.SampleExternalPeerInsights(ctx, clusterID, actor.UserID, ns, peer.Canonical, callers, windowStart, windowEnd)
			if iErr == nil && insights.MatchedSpans > 0 {
				var lines []string
				for _, t := range insights.Targets {
					lines = append(lines, fmt.Sprintf("访问目标 [%s] %s | 调用=%d | 报错=%d | 最大耗时=%.1fms | 来源=%s",
						t.Kind, t.Name, t.CallCount, t.ErrorCount, t.MaxMs, strings.Join(t.Services, ",")))
				}
				var sampleTID, sampleSID string
				for idx, op := range insights.Operations {
					if idx >= 8 {
						break
					}
					if sampleTID == "" && op.SampleTraceID != "" {
						sampleTID, sampleSID = op.SampleTraceID, op.SampleSpanID
					}
					lines = append(lines, fmt.Sprintf("操作 #%d %s :: %s (%s) | 样本=%d | 报错=%d | Avg=%.1fms | Max=%.1fms | Trace=%s",
						idx+1, op.ServiceName, op.Operation, nonEmpty(op.TargetName, "-"), op.SampleCount, op.ErrorCount, op.AvgMs, op.MaxMs, op.SampleTraceID))
				}
				iSev := "info"
				if errRate > 0 || maxP95 >= 1000 {
					iSev = "warning"
					l3.Status = biz.LayerStatusAnomaly
				}
				var jLink *biz.ActionLink
				if sampleTID != "" {
					jLink = &biz.ActionLink{
						Type:      "k8s_tracing",
						Label:     "直达慢/错样本瀑布图",
						RoutePath: buildTracingWorkbenchRoute(clusterID, ns, "", "", "", sampleTID, sampleSID, windowStart, windowEnd),
						ClusterID: clusterID,
						Namespace: ns,
						TraceID:   sampleTID,
						SpanID:    sampleSID,
					}
				}
				l3.Facts = append(l3.Facts, biz.EvidenceFact{
					Layer:       biz.LayerL3LogTrace,
					Category:    "外部依赖慢/错操作抽样洞察",
					Severity:    iSev,
					Title:       fmt.Sprintf("从 %d 条调用链中匹配到 %d 个客户端访问片段，识别出具体访问库/队列与慢操作分布", insights.SampledTraces, insights.MatchedSpans),
					DetailBlock: strings.Join(lines, "\n"),
					BlockLang:   "text",
					JumpLink:    jLink,
				})
				if sampleTID != "" {
					if dg, dErr := p.tracing.FetchTraceCriticalPath(ctx, clusterID, actor.UserID, ns, sampleTID, sampleSID, windowStart.Add(-2*time.Hour), windowEnd); dErr == nil && dg.SpanCount > 0 {
						l3.Facts = append(l3.Facts, biz.EvidenceFact{
							Layer:       biz.LayerL3LogTrace,
							Category:    "代表性样本调用链解包",
							Severity:    iSev,
							Title:       fmt.Sprintf("样本 Trace %s 关键路径耗时解包 (总耗时 %.1fms)", dg.TraceID, dg.TotalDurationMs),
							DetailBlock: dg.FormattedReport,
							BlockLang:   "text",
							JumpLink:    jLink,
						})
					}
				}
			}
		}
		if len(l3.Facts) == 0 {
			l3.Status = biz.LayerStatusPartial
			l3.Headline = "当前未抽样到针对该外部依赖的明细 Trace 片段（仅观测到聚合指标边）"
		} else {
			l3.Headline = l3.Facts[0].Title
		}
		l3.DurationMs = time.Since(tL3).Milliseconds()

		nodeLink = &biz.K8sNodeLink{ClusterID: clusterID, ClusterName: clusterName}
		if peer.Endpoint != "" {
			nodeLink.CandidateEndpoints = append(nodeLink.CandidateEndpoints, peer.Endpoint)
		}
		if extNode != nil {
			if extNode.ResolvedIP != "" && extNode.Port > 0 {
				nodeLink.CandidateEndpoints = append(nodeLink.CandidateEndpoints, fmt.Sprintf("%s:%d", extNode.ResolvedIP, extNode.Port))
			}
			var dbIDs []uint
			for _, db := range extNode.LinkedDatabases {
				dbIDs = append(dbIDs, db.ID)
			}
			var hostID uint
			if extNode.LinkedHost != nil {
				hostID = extNode.LinkedHost.ID
			}
			p95Copy := maxP95
			nodeLink.APMDownstreamTargets = append(nodeLink.APMDownstreamTargets, biz.APMDownstreamTarget{
				Canonical:      extNode.Name,
				DisplayName:    dispName,
				Alias:          extNode.Alias,
				MiddlewareType: extNode.MiddlewareType,
				Endpoint:       extNode.Endpoint,
				ResolvedIP:     extNode.ResolvedIP,
				Requests:       totalReq,
				FailedRequests: totalFail,
				RPM:            totalRPM,
				ErrorRate:      errRate,
				P95Ms:          &p95Copy,
				LinkedHostID:   hostID,
				LinkedDBIDs:    dbIDs,
			})
		}
		return subjectTitle, subjectStatus, subjectMeta, quickActions, topo, l1, l2, l3, l5Partial, nodeLink, nil
	}

	// Sub-mode 3: APM Service / Anomaly Edge / Endpoint Diagnosis
	svcName := strings.TrimSpace(target.ServiceName)
	if svcName == "" {
		return "", "unknown", subjectMeta, nil, nil, l1, l2, l3, nil, nil, errors.New("缺少链路追踪服务名、外部节点标识或 Trace ID")
	}
	if target.CallerService != "" {
		subjectTitle = fmt.Sprintf("APM 调用边研判 · %s → %s", target.CallerService, svcName)
		subjectMeta["上游调用方"] = target.CallerService
	} else if target.Endpoint != "" {
		subjectTitle = fmt.Sprintf("APM 慢/错接口研判 · %s (%s)", svcName, target.Endpoint)
		subjectMeta["目标端点"] = target.Endpoint
	} else {
		subjectTitle = fmt.Sprintf("APM 服务全链路研判 · %s", svcName)
	}
	subjectMeta["目标服务"] = svcName

	tL1 := time.Now()
	focusPod, ownerDeploy := resolveBackingWorkloadOrPod(ctx, clientset, ns, svcName)
	var candidateTexts []string
	if ownerDeploy != nil {
		desired := int32(1)
		if ownerDeploy.Spec.Replicas != nil {
			desired = *ownerDeploy.Spec.Replicas
		}
		dSev := "normal"
		if ownerDeploy.Status.ReadyReplicas < desired || ownerDeploy.Status.UnavailableReplicas > 0 {
			dSev = "critical"
			l1.Status = biz.LayerStatusAnomaly
			subjectStatus = "critical"
		}
		l1.Facts = append(l1.Facts, biz.EvidenceFact{
			Layer:    biz.LayerL1Instance,
			Category: "关联Deployment副本状态",
			Severity: dSev,
			Title:    fmt.Sprintf("Deployment/%s 就绪副本 %d/%d，不可用 %d", ownerDeploy.Name, ownerDeploy.Status.ReadyReplicas, desired, ownerDeploy.Status.UnavailableReplicas),
		})
	}
	if focusPod != nil {
		subjectMeta["关联Pod"] = focusPod.Name
		podAnom, podFacts, podTexts := inspectPodL1(ctx, p.clusters, clientset, clusterID, focusPod, windowStart)
		candidateTexts = append(candidateTexts, podTexts...)
		l1.Facts = append(l1.Facts, podFacts...)
		if podAnom {
			l1.Status = biz.LayerStatusAnomaly
			subjectStatus = "critical"
		}
		topo = append(topo, biz.TopologyNode{
			Role:     "pod",
			ID:       "pod:" + focusPod.Name,
			Name:     svcName,
			Subtitle: fmt.Sprintf("Pod %s (%s)", focusPod.Name, focusPod.Status.Phase),
			Status:   map[bool]string{true: "critical", false: "healthy"}[podAnom],
			Layer:    biz.LayerL1Instance,
		})
	}
	if len(l1.Facts) == 0 {
		l1.Headline = fmt.Sprintf("未匹配到与服务 %s 同名的 Deployment/Pod，已按 APM 服务观测层执行研判", svcName)
	} else if l1.Status == biz.LayerStatusAnomaly {
		l1.Headline = l1.Facts[0].Title
	} else {
		l1.Headline = fmt.Sprintf("关联 K8s 实例编排运行正常（零崩溃重启，已核查 %d 项指标）", len(l1.Facts))
	}
	l1.DurationMs = time.Since(tL1).Milliseconds()

	tL2 := time.Now()
	chFacts, chTexts, _ := p.collectK8sChangesL2(ctx, clientset, clusterID, ns, focusPod, ownerDeploy, windowStart, windowEnd)
	candidateTexts = append(candidateTexts, chTexts...)
	l2.Facts = append(l2.Facts, chFacts...)
	for _, f := range l2.Facts {
		if f.Severity == "warning" || f.Severity == "critical" {
			l2.Status = biz.LayerStatusAnomaly
			l2.Headline = f.Title
			break
		}
	}
	if l2.Headline == "" {
		l2.Headline = fmt.Sprintf("窗口期内未检测到服务 %s 关联滚动发版或 ConfigMap 修改", svcName)
		if len(l2.Facts) == 0 {
			l2.Facts = append(l2.Facts, biz.EvidenceFact{Layer: biz.LayerL2Change, Category: "变更基线核查", Severity: "normal", Title: l2.Headline})
		}
	}
	l2.DurationMs = time.Since(tL2).Milliseconds()

	tL3 := time.Now()
	if focusPod != nil {
		logFacts, logTexts, logErr := p.collectPodLogsAndTracesL3(ctx, clientset, clusterID, focusPod, windowStart, windowEnd)
		candidateTexts = append(candidateTexts, logTexts...)
		l3.Facts = append(l3.Facts, logFacts...)
		if logErr {
			l3.Status = biz.LayerStatusAnomaly
			if subjectStatus == "healthy" {
				subjectStatus = "warning"
			}
		}
	}
	apmL3, apmL5, apmTopo, apmActs, downTargets, apmAnom := p.enrichWithAPMAndTraces(
		ctx, actor, clientset, clusterID, ns, focusPod, ownerDeploy,
		svcName, target.ServiceNamespace, target.Endpoint, target.CallerService, windowStart, windowEnd,
	)
	// Prepend APM RED & Trace facts so L3 headline reflects call-chain state first
	l3.Facts = append(apmL3, l3.Facts...)
	if apmAnom {
		l3.Status = biz.LayerStatusAnomaly
		if subjectStatus == "healthy" {
			subjectStatus = "warning"
		}
	}
	if len(l3.Facts) > 0 {
		l3.Headline = l3.Facts[0].Title
	} else {
		l3.Status = biz.LayerStatusPartial
		l3.Headline = "所选窗口期暂无 APM 抓取指标或容器日志样本"
	}
	l3.DurationMs = time.Since(tL3).Milliseconds()

	quickActions = append(quickActions, apmActs...)
	topo = append(topo, apmTopo...)
	if focusPod != nil {
		l5Partial = append(l5Partial, inspectMatchingServiceEndpoints(ctx, clientset, focusPod)...)
	}
	l5Partial = append(l5Partial, apmL5...)

	if focusPod != nil && focusPod.Spec.NodeName != "" {
		nodeLink = buildNodeLink(ctx, clientset, clusterID, clusterName, focusPod.Spec.NodeName, focusPod.Status.HostIP)
	} else {
		nodeLink = &biz.K8sNodeLink{ClusterID: clusterID, ClusterName: clusterName}
	}
	nodeLink.CandidateEndpoints = biz.ExtractEndpoints(candidateTexts...)
	nodeLink.APMDownstreamTargets = downTargets
	return subjectTitle, subjectStatus, subjectMeta, quickActions, topo, l1, l2, l3, l5Partial, nodeLink, nil
}

func derefOpt(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

// InspectAPMForChat powers the AI Investigation Chat tool `inspect_apm_topology_and_traces`.
func (p *AIOpsK8sProvider) InspectAPMForChat(ctx context.Context, actor biz.ActorContext, req biz.APMChatInspectRequest) (string, error) {
	if p == nil || p.clusters == nil || p.tracing == nil {
		return "", errors.New("Kubernetes 链路追踪服务未初始化")
	}
	winMin := req.WindowMinutes
	if winMin < 5 || winMin > 1440 {
		winMin = 60
	}
	end := time.Now()
	start := end.Add(-time.Duration(winMin) * time.Minute)

	// If clusterId == 0, list authorized clusters and namespaces
	if req.ClusterID == 0 {
		return p.InspectK8sForChat(ctx, actor, biz.K8sChatInspectRequest{ClusterID: 0})
	}
	ns := strings.TrimSpace(req.Namespace)
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action == "" {
		if req.TraceID != "" {
			action = "trace_critical_path"
		} else if req.ExternalPeer != "" {
			action = "topology_and_blast_radius"
		} else {
			action = "service_overview"
		}
	}

	if action == "trace_critical_path" {
		if strings.TrimSpace(req.TraceID) == "" {
			return "", errors.New("trace_critical_path 模式需要提供 32 位 traceId")
		}
		dg, err := p.tracing.FetchTraceCriticalPath(ctx, req.ClusterID, actor.UserID, ns, req.TraceID, req.SpanID, end.Add(-12*time.Hour), end.Add(2*time.Minute))
		if err != nil {
			return "", err
		}
		out := dg.FormattedReport
		if clientset, cErr := p.clusters.GetClientsetForUser(ctx, req.ClusterID, actor.UserID); cErr == nil {
			if corrLogs := collectTraceCorrelatedPodLogs(ctx, clientset, req.ClusterID, p.loadClusterLokiConfigJSON(ctx, req.ClusterID), ns, dg.TraceID, dg.LogTargets, start, end); corrLogs != "" {
				out += "\n\n[同 TraceID 关联容器日志]:\n" + corrLogs
			}
		}
		return out, nil
	}

	// If namespace omitted, auto-discover authorized namespaces with active APM services
	if ns == "" {
		allNS, allowed, err := p.tracing.AllowedTracingNamespaces(ctx, req.ClusterID, actor.UserID)
		if err != nil {
			return "", fmt.Errorf("校验集群 #%d 链路访问权限失败: %w", req.ClusterID, err)
		}
		if allNS && len(allowed) == 0 {
			if cs, cErr := p.clusters.GetClientsetForUser(ctx, req.ClusterID, actor.UserID); cErr == nil {
				if nsList, lErr := cs.CoreV1().Namespaces().List(ctx, metav1.ListOptions{Limit: 30}); lErr == nil {
					for _, item := range nsList.Items {
						if item.Name != "kube-system" && item.Name != "kube-public" && item.Name != "kube-node-lease" {
							allowed = append(allowed, item.Name)
						}
					}
				}
			}
		}
		var summary []string
		for _, candNS := range allowed {
			if len(summary) >= 8 {
				break
			}
			snap, sErr := p.tracing.CollectNamespaceAPMSnapshot(ctx, req.ClusterID, actor.UserID, candNS, "", "", start, end)
			if sErr == nil && (len(snap.Services) > 0 || len(snap.Edges) > 0) {
				summary = append(summary, fmt.Sprintf("- namespace=%s | 活跃APM服务=%d | 拓扑调用边=%d | Tempo就绪=%v",
					candNS, len(snap.Services), len(snap.Edges), snap.TraceReady))
				if ns == "" {
					ns = candNS
				}
			}
		}
		if ns == "" {
			return fmt.Sprintf("集群 #%d 近 %d 分钟在已授权命名空间内未观测到活跃 APM 调用链指标样本（可确认应用是否已接入 OpenTelemetry 或指定具体 namespace 重试）。", req.ClusterID, winMin), nil
		}
		if len(summary) > 1 && req.ServiceName == "" && req.ExternalPeer == "" && action == "service_overview" {
			header := fmt.Sprintf("集群 #%d 发现以下活跃 APM 命名空间（当前默认展示 %s，可传 namespace 切换）：\n%s\n\n", req.ClusterID, ns, strings.Join(summary, "\n"))
			body, bErr := p.InspectAPMForChat(ctx, actor, biz.APMChatInspectRequest{
				ClusterID:     req.ClusterID,
				Namespace:     ns,
				Action:        action,
				WindowMinutes: winMin,
			})
			if bErr != nil {
				return header, nil
			}
			return header + body, nil
		}
	}

	switch action {
	case "search_traces":
		limit := req.Limit
		if limit <= 0 || limit > 5 {
			limit = 3
		}
		digests, err := p.tracing.SampleRepresentativeTraces(ctx, req.ClusterID, actor.UserID, AIOpsTraceSampleRequest{
			Namespace:        ns,
			ServiceName:      req.ServiceName,
			ServiceNamespace: req.ServiceNamespace,
			CallerService:    req.CallerService,
			ExternalPeer:     req.ExternalPeer,
			MinDurationMs:    req.MinDurationMs,
			ErrorOnly:        req.ErrorOnly,
			Start:            start,
			End:              end,
			Limit:            limit,
		})
		if err != nil {
			return "", err
		}
		if len(digests) == 0 {
			return fmt.Sprintf("在集群 #%d 命名空间 %s 近 %d 分钟内未检索到符合条件的调用链样本。", req.ClusterID, ns, winMin), nil
		}
		var blocks []string
		for idx, d := range digests {
			blocks = append(blocks, fmt.Sprintf("--- 样本 #%d ---\n%s", idx+1, d.FormattedReport))
		}
		return strings.Join(blocks, "\n\n"), nil

	case "topology_and_blast_radius":
		snap, err := p.tracing.CollectNamespaceAPMSnapshot(ctx, req.ClusterID, actor.UserID, ns, req.ServiceName, req.ServiceNamespace, start, end)
		if err != nil {
			return "", err
		}
		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("集群 #%d 命名空间 [%s] 近 %d 分钟 APM 服务拓扑与外部依赖（服务节点=%d, 调用边=%d）：\n",
			req.ClusterID, ns, winMin, len(snap.Nodes), len(snap.Edges)))
		var extLines []string
		for _, n := range snap.Nodes {
			if !n.External {
				continue
			}
			if req.ExternalPeer != "" && !strings.Contains(strings.ToLower(n.Name+" "+n.Alias+" "+n.ResolvedIP+" "+n.Endpoint), strings.ToLower(req.ExternalPeer)) {
				continue
			}
			assetInfo := "未关联平台资产"
			var parts []string
			if n.LinkedHost != nil {
				parts = append(parts, fmt.Sprintf("Host#%d %s(%s, CPU=%.1f%%, Mem=%.1f%%, Disk=%.1f%%)",
					n.LinkedHost.ID, n.LinkedHost.Name, n.LinkedHost.IP, n.LinkedHost.CPUUsage, n.LinkedHost.MemoryUsage, n.LinkedHost.DiskUsage))
			}
			for _, db := range n.LinkedDatabases {
				parts = append(parts, fmt.Sprintf("DB#%d %s(%s %s:%d)", db.ID, db.Name, strings.ToUpper(db.DBType), db.Host, db.Port))
			}
			if len(parts) > 0 {
				assetInfo = strings.Join(parts, "; ")
			}
			extLines = append(extLines, fmt.Sprintf("- [外部%s] canonical=%s | 别名=%s | 地址=%s (解析IP=%s) | RPM=%.2f | 错误率=%.2f%% | P95=%s | %s",
				ExternalMiddlewareLabel(n.MiddlewareType), n.Name, nonEmpty(n.Alias, "-"), n.Endpoint, nonEmpty(n.ResolvedIP, "-"),
				n.RPM, n.ErrorRate, formatOptMs(n.P95Ms), assetInfo))
		}
		if len(extLines) > 0 {
			sb.WriteString("\n【外部中间件虚拟节点与纳管资产映射】:\n" + strings.Join(extLines, "\n") + "\n")
		}
		var edgeLines []string
		for _, e := range snap.Edges {
			if req.ServiceName != "" && !strings.EqualFold(e.SourceName, req.ServiceName) && !strings.EqualFold(e.TargetName, req.ServiceName) {
				continue
			}
			if req.ExternalPeer != "" && !strings.Contains(strings.ToLower(e.TargetName), strings.ToLower(req.ExternalPeer)) {
				continue
			}
			edgeLines = append(edgeLines, fmt.Sprintf("- %s → %s | 请求=%.0f (%.2f RPM) | 失败=%.0f (%.2f%%) | Avg=%s | P95=%s",
				e.SourceName, e.TargetName, e.Requests, e.RPM, e.FailedRequests, e.ErrorRate, formatOptMs(e.AvgMs), formatOptMs(e.P95Ms)))
			if len(edgeLines) >= 35 {
				break
			}
		}
		if len(edgeLines) > 0 {
			sb.WriteString("\n【调用边明细】:\n" + strings.Join(edgeLines, "\n"))
		}
		return sb.String(), nil

	default: // service_overview
		snap, err := p.tracing.CollectNamespaceAPMSnapshot(ctx, req.ClusterID, actor.UserID, ns, req.ServiceName, req.ServiceNamespace, start, end)
		if err != nil {
			return "", err
		}
		if len(snap.Services) == 0 {
			return fmt.Sprintf("集群 #%d 命名空间 [%s] 近 %d 分钟暂无 APM 服务指标样本 (coverage=%s)。", req.ClusterID, ns, winMin, snap.Coverage), nil
		}
		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("集群 #%d 命名空间 [%s] 近 %d 分钟 APM 服务黄金指标概览 (Tempo就绪=%v)：\n", req.ClusterID, ns, winMin, snap.TraceReady))
		rows := append([]AIOpsAPMRow(nil), snap.Services...)
		sort.Slice(rows, func(i, j int) bool {
			if rows[i].ErrorRate != rows[j].ErrorRate {
				return rows[i].ErrorRate > rows[j].ErrorRate
			}
			return derefOpt(rows[i].P95Ms) > derefOpt(rows[j].P95Ms)
		})
		for idx, r := range rows {
			if idx >= 20 {
				break
			}
			apTxt := "-"
			if r.Apdex != nil {
				apTxt = fmt.Sprintf("%.2f", *r.Apdex)
			}
			sb.WriteString(fmt.Sprintf("- 服务=%s | 请求=%.0f (%.2f RPM) | 错误率=%.2f%% | Avg=%s | P95=%s | Apdex=%s\n",
				r.Name, r.Requests, r.RPM, r.ErrorRate, formatOptMs(r.AvgMs), formatOptMs(r.P95Ms), apTxt))
		}
		if req.ServiceName != "" && len(snap.Endpoints) > 0 {
			sb.WriteString(fmt.Sprintf("\n[%s Top 端点排行]:\n", req.ServiceName))
			for idx, ep := range snap.Endpoints {
				if idx >= 10 {
					break
				}
				sb.WriteString(fmt.Sprintf("  * %s | 请求=%.0f | 错误率=%.2f%% | Avg=%s | P95=%s\n",
					ep.Name, ep.Requests, ep.ErrorRate, formatOptMs(ep.AvgMs), formatOptMs(ep.P95Ms)))
			}
		}
		if req.ServiceName != "" && len(snap.Instances) > 0 {
			sb.WriteString(fmt.Sprintf("\n[%s 实例分布]:\n", req.ServiceName))
			for idx, in := range snap.Instances {
				if idx >= 10 {
					break
				}
				sb.WriteString(fmt.Sprintf("  * 实例=%s | 请求=%.0f | 错误率=%.2f%% | Avg=%s\n",
					in.Name, in.Requests, in.ErrorRate, formatOptMs(in.AvgMs)))
			}
		}
		return sb.String(), nil
	}
}

// FindReverseAPMCallers scans authorized K8s clusters to discover which K8s microservices
// actively depend on a given Host (by HostID / IP) or Database (by DatabaseID / Host:Port).
func (p *AIOpsK8sProvider) FindReverseAPMCallers(
	ctx context.Context,
	actor biz.ActorContext,
	query biz.ReverseAPMQuery,
	windowStart, windowEnd time.Time,
) ([]biz.ReverseAPMCallerFact, error) {
	if p == nil || p.db == nil || p.clusters == nil || p.tracing == nil {
		return nil, nil
	}
	ipSet := map[string]bool{}
	for _, ip := range query.HostIPs {
		if t := strings.TrimSpace(ip); t != "" {
			ipSet[t] = true
		}
	}
	if h := strings.TrimSpace(query.DBHost); h != "" {
		ipSet[h] = true
	}
	if query.HostID == 0 && query.DatabaseID == 0 && len(ipSet) == 0 {
		return nil, nil
	}

	subCtx, cancel := context.WithTimeout(ctx, 3500*time.Millisecond)
	defer cancel()

	type clusterRow struct {
		ID   uint
		Name string
	}
	var clusters []clusterRow
	_ = p.db.WithContext(subCtx).Table("k8s_clusters").
		Select("id, name").
		Where("is_deleted = 0 AND status = 1").
		Order("id ASC").Limit(8).Scan(&clusters).Error
	if len(clusters) == 0 {
		return nil, nil
	}

	var mu sync.Mutex
	var out []biz.ReverseAPMCallerFact
	var wg sync.WaitGroup

	for _, cl := range clusters {
		wg.Add(1)
		go func(cRow clusterRow) {
			defer wg.Done()
			allNS, allowed, err := p.tracing.AllowedTracingNamespaces(subCtx, cRow.ID, actor.UserID)
			if err != nil {
				return
			}
			if allNS && len(allowed) == 0 {
				if cs, cErr := p.clusters.GetClientsetForUser(subCtx, cRow.ID, actor.UserID); cErr == nil {
					if nsList, lErr := cs.CoreV1().Namespaces().List(subCtx, metav1.ListOptions{Limit: 15}); lErr == nil {
						for _, item := range nsList.Items {
							if item.Name != "kube-system" && item.Name != "kube-public" && item.Name != "kube-node-lease" {
								allowed = append(allowed, item.Name)
							}
						}
					}
				}
			}
			if len(allowed) > 6 {
				allowed = allowed[:6]
			}
			for _, ns := range allowed {
				snap, sErr := p.tracing.CollectNamespaceAPMSnapshot(subCtx, cRow.ID, actor.UserID, ns, "", "", windowStart, windowEnd)
				if sErr != nil || len(snap.Nodes) == 0 {
					continue
				}
				for _, n := range snap.Nodes {
					if !n.External {
						continue
					}
					matched := false
					if query.HostID > 0 && n.LinkedHost != nil && n.LinkedHost.ID == query.HostID {
						matched = true
					}
					if !matched && query.DatabaseID > 0 {
						for _, db := range n.LinkedDatabases {
							if db.ID == query.DatabaseID {
								matched = true
								break
							}
						}
					}
					if !matched && len(ipSet) > 0 {
						hostOnly := n.Host
						if h, _, splitErr := net.SplitHostPort(n.Endpoint); splitErr == nil && h != "" {
							hostOnly = h
						}
						if ipSet[hostOnly] || (n.ResolvedIP != "" && ipSet[n.ResolvedIP]) {
							if query.DBPort == 0 || n.Port == 0 || n.Port == query.DBPort {
								matched = true
							}
						}
					}
					if !matched {
						continue
					}

					var callers []biz.ReverseAPMCallerEdge
					totalRPM, totalFailed, maxErr, maxP95 := 0.0, 0.0, 0.0, 0.0
					for _, e := range snap.Edges {
						if e.TargetName == n.Name {
							totalRPM += e.RPM
							totalFailed += e.FailedRequests
							if e.ErrorRate > maxErr {
								maxErr = e.ErrorRate
							}
							if p95 := derefOpt(e.P95Ms); p95 > maxP95 {
								maxP95 = p95
							}
							callers = append(callers, biz.ReverseAPMCallerEdge{
								ServiceName:      e.SourceName,
								ServiceNamespace: e.SourceNamespace,
								Requests:         e.Requests,
								FailedRequests:   e.FailedRequests,
								RPM:              e.RPM,
								ErrorRate:        e.ErrorRate,
								AvgMs:            e.AvgMs,
								P95Ms:            e.P95Ms,
							})
						}
					}
					if len(callers) == 0 {
						continue
					}
					mu.Lock()
					out = append(out, biz.ReverseAPMCallerFact{
						ClusterID:         cRow.ID,
						ClusterName:       cRow.Name,
						Namespace:         ns,
						ExternalCanonical: n.Name,
						DisplayName:       nonEmpty(n.Alias, nonEmpty(n.DisplayName, n.Name)),
						Alias:             n.Alias,
						MiddlewareType:    n.MiddlewareType,
						Endpoint:          nonEmpty(n.ResolvedIP, n.Endpoint),
						TotalRPM:          totalRPM,
						TotalFailed:       totalFailed,
						MaxErrorRate:      maxErr,
						MaxP95Ms:          maxP95,
						Callers:           callers,
					})
					mu.Unlock()
				}
			}
		}(cl)
	}
	wg.Wait()
	return out, nil
}

// ScanAPMGrayFailures performs a fast (< 2.5s) proactive scan across active K8s clusters
// for "process alive, business degraded" APM gray failures (high error rate or P95 spike).
func (p *AIOpsK8sProvider) ScanAPMGrayFailures(ctx context.Context, userID uint, isPlatformAdmin bool) ([]biz.APMGrayFailureItem, error) {
	if p == nil || p.db == nil || p.clusters == nil || p.tracing == nil || userID == 0 {
		return nil, nil
	}
	subCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()

	type clusterRow struct {
		ID   uint
		Name string
	}
	var clusters []clusterRow
	q := p.db.WithContext(subCtx).Table("k8s_clusters").Select("id, name").Where("is_deleted = 0 AND status = 1")
	if !isPlatformAdmin {
		q = q.Where("EXISTS (SELECT 1 FROM k8s_user_role_bindings WHERE k8s_user_role_bindings.cluster_id = k8s_clusters.id AND k8s_user_role_bindings.user_id = ?)", userID)
	}
	_ = q.Order("id ASC").Limit(5).Scan(&clusters).Error
	if len(clusters) == 0 {
		return nil, nil
	}

	end := time.Now()
	start := end.Add(-30 * time.Minute)
	var mu sync.Mutex
	var items []biz.APMGrayFailureItem
	var wg sync.WaitGroup

	for _, cl := range clusters {
		wg.Add(1)
		go func(cRow clusterRow) {
			defer wg.Done()
			allNS, allowed, err := p.tracing.AllowedTracingNamespaces(subCtx, cRow.ID, userID)
			if err != nil {
				return
			}
			if allNS && len(allowed) == 0 {
				if cs, cErr := p.clusters.GetClientsetForUser(subCtx, cRow.ID, userID); cErr == nil {
					if nsList, lErr := cs.CoreV1().Namespaces().List(subCtx, metav1.ListOptions{Limit: 12}); lErr == nil {
						for _, item := range nsList.Items {
							if item.Name != "kube-system" && item.Name != "kube-public" && item.Name != "kube-node-lease" {
								allowed = append(allowed, item.Name)
							}
						}
					}
				}
			}
			if len(allowed) > 5 {
				allowed = allowed[:5]
			}
			for _, ns := range allowed {
				snap, sErr := p.tracing.CollectNamespaceAPMSnapshot(subCtx, cRow.ID, userID, ns, "", "", start, end)
				if sErr != nil || snap.Coverage == "empty" {
					continue
				}
				for _, svc := range snap.Services {
					if svc.Requests < 5 {
						continue
					}
					p95 := derefOpt(svc.P95Ms)
					if svc.ErrorRate < 5.0 && p95 < 1500 {
						continue
					}
					sev := "warning"
					if svc.ErrorRate >= 15.0 || p95 >= 3000 {
						sev = "critical"
					}
					mu.Lock()
					if len(items) < 6 {
						items = append(items, biz.APMGrayFailureItem{
							ID:          fmt.Sprintf("apm-svc:%d:%s:%s", cRow.ID, ns, svc.Name),
							ClusterID:   cRow.ID,
							ClusterName: cRow.Name,
							Namespace:   ns,
							Title:       fmt.Sprintf("[%s/%s] 微服务 %s 调用链灰故障劣化", cRow.Name, ns, svc.Name),
							Severity:    sev,
							MetricLabel: fmt.Sprintf("错误率 %.1f%% · P95 %.0fms (%.1f RPM)", svc.ErrorRate, p95, svc.RPM),
							Summary:     fmt.Sprintf("近 30 分钟请求 %.0f 次，失败 %.0f 次，P95 延迟 %.0fms，建议穿透核查慢 Span 与下游依赖", svc.Requests, svc.FailedRequests, p95),
							DiagnosisTarget: biz.DiagnosisTarget{
								Scenario:         biz.ScenarioK8sTrace,
								ClusterID:        cRow.ID,
								Namespace:        ns,
								ServiceName:      svc.Name,
								ServiceNamespace: svc.ServiceNamespace,
								WindowMinutes:    45,
							},
						})
					}
					mu.Unlock()
				}
				for _, n := range snap.Nodes {
					if !n.External || n.Requests < 5 {
						continue
					}
					p95 := derefOpt(n.P95Ms)
					if n.ErrorRate < 5.0 && p95 < 1500 {
						continue
					}
					sev := "warning"
					if n.ErrorRate >= 15.0 || p95 >= 3000 {
						sev = "critical"
					}
					disp := nonEmpty(n.Alias, nonEmpty(n.DisplayName, n.Name))
					mu.Lock()
					if len(items) < 8 {
						items = append(items, biz.APMGrayFailureItem{
							ID:          fmt.Sprintf("apm-ext:%d:%s:%s", cRow.ID, ns, n.Name),
							ClusterID:   cRow.ID,
							ClusterName: cRow.Name,
							Namespace:   ns,
							Title:       fmt.Sprintf("[%s/%s] 外部%s %s 调用异常", cRow.Name, ns, ExternalMiddlewareLabel(n.MiddlewareType), disp),
							Severity:    sev,
							MetricLabel: fmt.Sprintf("错误率 %.1f%% · P95 %.0fms", n.ErrorRate, p95),
							Summary:     fmt.Sprintf("近 30 分钟上游微服务访问该外部依赖失败 %.0f 次，峰值 P95 %.0fms", n.FailedRequests, p95),
							DiagnosisTarget: biz.DiagnosisTarget{
								Scenario:      biz.ScenarioK8sTrace,
								ClusterID:     cRow.ID,
								Namespace:     ns,
								ExternalPeer:  n.Name,
								WindowMinutes: 45,
							},
						})
					}
					mu.Unlock()
				}
			}
		}(cl)
	}
	wg.Wait()
	return items, nil
}
