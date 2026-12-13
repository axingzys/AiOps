package server

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/common/model"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	"golang.org/x/sync/errgroup"
)

const apmTopologyEdgeLimit = 200

type apmTopologyService struct {
	Name             string `json:"name"`
	ServiceNamespace string `json:"serviceNamespace"`
}

type apmTopologyEdge struct {
	Source         apmTopologyService `json:"source"`
	Target         apmTopologyService `json:"target"`
	ConnectionType string             `json:"connectionType,omitempty"`
	Requests       float64            `json:"requests"`
	FailedRequests float64            `json:"failedRequests"`
	RPM            float64            `json:"rpm"`
	ErrorRate      float64            `json:"errorRate"`
	AvgMs          *float64           `json:"avgMs"`
	P95Ms          *float64           `json:"p95Ms,omitempty"`
}

type apmTopologyNode struct {
	Name              string              `json:"name"`
	ServiceNamespace  string              `json:"serviceNamespace"`
	DisplayName       string              `json:"displayName,omitempty"`
	Alias             string              `json:"alias,omitempty"`
	Remark            string              `json:"remark,omitempty"`
	BrowserEntry      bool                `json:"browserEntry,omitempty"`
	External          bool                `json:"external,omitempty"`
	MiddlewareType    string              `json:"middlewareType,omitempty"`
	Category          string              `json:"category,omitempty"`
	Host              string              `json:"host,omitempty"`
	Port              int                 `json:"port,omitempty"`
	Endpoint          string              `json:"endpoint,omitempty"`
	ResolvedIP        string              `json:"resolvedIp,omitempty"`
	KubernetesService string              `json:"kubernetesService,omitempty"`
	LinkedHost        *apmLinkedHost      `json:"linkedHost,omitempty"`
	LinkedDatabases   []apmLinkedDatabase `json:"linkedDatabases,omitempty"`
	LinkedMonitors    []apmLinkedMonitor  `json:"linkedMonitors,omitempty"`
	Requests          *float64            `json:"requests,omitempty"`
	RPM               *float64            `json:"rpm,omitempty"`
	FailedRequests    *float64            `json:"failedRequests,omitempty"`
	ErrorRate         *float64            `json:"errorRate,omitempty"`
	SuccessRate       *float64            `json:"successRate,omitempty"`
	AvgMs             *float64            `json:"avgMs,omitempty"`
	P95Ms             *float64            `json:"p95Ms,omitempty"`
	Apdex             *float64            `json:"apdex,omitempty"`
}

func (q apmQuery) topologyExpression() string {
	// Only paired client/server spans from the same authorized namespace and
	// registered cluster are eligible. Virtual and external peers lack one side.
	labels := fmt.Sprintf(`job=%q,client_k8s_cluster_uid=%q,server_k8s_cluster_uid=%q,client_k8s_namespace_name=%q,server_k8s_namespace_name=%q,connection_type=""`,
		q.job(), q.clusterUID, q.clusterUID, q.namespace, q.namespace)
	duration := fmt.Sprintf("%dms", max(int64(1), q.end.Sub(q.start).Milliseconds()))
	previous := q.previousScrape(duration)
	const dimensions = "client,client_service_namespace,server,server_service_namespace"
	const prefix = "traces_service_graph_request_"
	result := make([]string, 0, 5)
	for _, item := range [][2]string{
		{"count", "total"}, {"failed", "failed_total"}, {"sum", "server_seconds_sum"}, {"samples", "server_seconds_count"},
	} {
		selector := fmt.Sprintf("%s%s{%s}", prefix, item[1], labels)
		result = append(result, fmt.Sprintf(`label_replace(sum by (%s) (%s), "apm_stat", %q, "", "")`,
			dimensions, apmCounterIncrease(selector, duration, previous), item[0]))
	}
	bucketSelector := fmt.Sprintf("%sserver_seconds_bucket{%s}", prefix, labels)
	result = append(result, fmt.Sprintf(`label_replace(sum by (%s,le) (%s), "apm_stat", "bucket", "", "")`,
		dimensions, apmCounterIncrease(bucketSelector, duration, previous)))
	return strings.Join(result, " or ")
}

func (q apmQuery) externalTopologyExpression() string {
	// External middleware & unpaired virtual nodes lack server_k8s_cluster_uid and
	// record latency in client_seconds_* histograms. Also capture paired in-cluster
	// async messaging edges (connection_type="messaging_system").
	extLabels := fmt.Sprintf(`job=%q,client_k8s_cluster_uid=%q,client_k8s_namespace_name=%q,server_k8s_cluster_uid="",connection_type=~"virtual_node|database|messaging_system",server=~".+@.+"`,
		q.job(), q.clusterUID, q.namespace)
	mqLabels := fmt.Sprintf(`job=%q,client_k8s_cluster_uid=%q,server_k8s_cluster_uid=%q,client_k8s_namespace_name=%q,server_k8s_namespace_name=%q,connection_type="messaging_system"`,
		q.job(), q.clusterUID, q.clusterUID, q.namespace, q.namespace)
	duration := fmt.Sprintf("%dms", max(int64(1), q.end.Sub(q.start).Milliseconds()))
	previous := q.previousScrape(duration)
	const dimensions = "client,client_service_namespace,server,server_service_namespace,connection_type"
	const prefix = "traces_service_graph_request_"
	result := make([]string, 0, 10)
	for _, labels := range []string{extLabels, mqLabels} {
		for _, item := range [][2]string{
			{"count", "total"}, {"failed", "failed_total"}, {"sum", "client_seconds_sum"}, {"samples", "client_seconds_count"},
		} {
			selector := fmt.Sprintf("%s%s{%s}", prefix, item[1], labels)
			result = append(result, fmt.Sprintf(`label_replace(sum by (%s) (%s), "apm_stat", %q, "", "")`,
				dimensions, apmCounterIncrease(selector, duration, previous), item[0]))
		}
		bucketSelector := fmt.Sprintf("%sclient_seconds_bucket{%s}", prefix, labels)
		result = append(result, fmt.Sprintf(`label_replace(sum by (%s,le) (%s), "apm_stat", "bucket", "", "")`,
			dimensions, apmCounterIncrease(bucketSelector, duration, previous)))
	}
	return strings.Join(result, " or ")
}

func apmHistogramQuantile(buckets map[float64]float64, fraction float64) *float64 {
	if len(buckets) == 0 {
		return nil
	}
	total := buckets[math.Inf(1)]
	if total <= 0 {
		return nil
	}
	bounds := make([]float64, 0, len(buckets))
	for le := range buckets {
		if !math.IsInf(le, 1) {
			bounds = append(bounds, le)
		}
	}
	if len(bounds) == 0 {
		return nil
	}
	sort.Float64s(bounds)
	rank := fraction * total
	prevBound, prevCount := 0.0, 0.0
	for _, le := range bounds {
		count := buckets[le]
		if count >= rank && count > prevCount {
			return apmNumber(prevBound + (le-prevBound)*(rank-prevCount)/(count-prevCount))
		}
		prevCount, prevBound = count, le
	}
	return apmNumber(bounds[len(bounds)-1])
}

func (q apmQuery) topologyEdges(series []model.SampleStream) []apmTopologyEdge {
	type pair struct{ source, target apmTopologyService }
	type measurement struct {
		count, failed, sum, samples float64
		buckets                     map[float64]float64
		connectionType              string
	}
	observations := make(map[pair]*measurement)
	for _, s := range series {
		connType := string(s.Metric["connection_type"])
		targetName := string(s.Metric["server"])
		targetNS := string(s.Metric["server_service_namespace"])
		if connType == "virtual_node" || connType == "database" || (connType == "messaging_system" && strings.Contains(targetName, "@")) {
			peer, ok := service.ParseExternalTopologyPeer(targetName)
			if !ok {
				continue
			}
			targetName = peer.Canonical
			targetNS = ""
		}
		key := pair{
			source: apmTopologyService{string(s.Metric["client"]), string(s.Metric["client_service_namespace"])},
			target: apmTopologyService{targetName, targetNS},
		}
		if len(s.Values) != 1 || key.source.Name == "" || key.target.Name == "" || key.source == key.target {
			continue
		}
		value := float64(s.Values[0].Value)
		if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
			continue
		}
		m := observations[key]
		if m == nil {
			m = &measurement{connectionType: connType}
			observations[key] = m
		} else if m.connectionType == "" && connType != "" {
			m.connectionType = connType
		}
		switch s.Metric["apm_stat"] {
		case "count":
			m.count += value
		case "failed":
			m.failed += value
		case "sum":
			m.sum += value
		case "samples":
			m.samples += value
		case "bucket":
			le, err := strconv.ParseFloat(string(s.Metric["le"]), 64)
			if err != nil || math.IsNaN(le) || le < 0 {
				continue
			}
			if m.buckets == nil {
				m.buckets = make(map[float64]float64)
			}
			m.buckets[le] += value
		}
	}
	rows := make([]apmTopologyEdge, 0, len(observations))
	for k, m := range observations {
		if m.count <= 0 {
			continue
		}
		failed := min(m.failed, m.count)
		row := apmTopologyEdge{
			Source: k.source, Target: k.target, ConnectionType: m.connectionType,
			Requests: m.count, FailedRequests: failed,
			RPM: m.count / q.end.Sub(q.start).Minutes(), ErrorRate: 100 * failed / m.count,
		}
		if m.samples > 0 {
			row.AvgMs = apmNumber(1000 * m.sum / m.samples)
		}
		if q95 := apmHistogramQuantile(m.buckets, 0.95); q95 != nil {
			row.P95Ms = apmNumber(1000 * (*q95))
		}
		rows = append(rows, row)
	}
	slices.SortFunc(rows, func(a, b apmTopologyEdge) int {
		if n := cmp.Compare(b.Requests, a.Requests); n != 0 {
			return n
		}
		if n := compareAPMTopologyService(a.Source, b.Source); n != 0 {
			return n
		}
		return compareAPMTopologyService(a.Target, b.Target)
	})
	return rows
}

func compareAPMTopologyService(a, b apmTopologyService) int {
	if n := cmp.Compare(a.Name, b.Name); n != 0 {
		return n
	}
	return cmp.Compare(a.ServiceNamespace, b.ServiceNamespace)
}

func apmTopologyServices(rows []apmTopologyEdge) []apmTopologyService {
	names := make(map[apmTopologyService]bool)
	services := make([]apmTopologyService, 0)
	for _, row := range rows {
		for _, side := range []apmTopologyService{row.Source, row.Target} {
			if !names[side] {
				names[side] = true
				services = append(services, side)
			}
		}
	}
	slices.SortFunc(services, compareAPMTopologyService)
	return services
}

func apmTopologyNeighborhood(rows []apmTopologyEdge, focus apmTopologyService, depth int) []apmTopologyEdge {
	if focus.Name == "" {
		return rows
	}
	discovered := map[apmTopologyService]bool{focus: true}
	selected := make([]bool, len(rows))
	for hop := 0; hop < depth; hop++ {
		next := make(map[apmTopologyService]bool)
		for i, row := range rows {
			if discovered[row.Source] || discovered[row.Target] {
				next[row.Source], next[row.Target] = true, true
				selected[i] = true
			}
		}
		discovered = next
	}
	result := make([]apmTopologyEdge, 0)
	for i, row := range rows {
		if selected[i] {
			result = append(result, row)
		}
	}
	return result
}

func buildAPMTopologyNodes(services []apmTopologyService, serviceRows, browserRows []apmRow) []apmTopologyNode {
	svcExact := make(map[apmTopologyService]apmRow, len(serviceRows))
	svcByName := make(map[string]apmRow, len(serviceRows))
	for _, row := range serviceRows {
		svcExact[apmTopologyService{Name: row.Name, ServiceNamespace: row.ServiceNamespace}] = row
		if _, exists := svcByName[row.Name]; !exists {
			svcByName[row.Name] = row
		}
	}
	browserExact := make(map[apmTopologyService]apmRow, len(browserRows))
	browserByName := make(map[string]apmRow, len(browserRows))
	for _, row := range browserRows {
		browserExact[apmTopologyService{Name: row.Name, ServiceNamespace: row.ServiceNamespace}] = row
		if _, exists := browserByName[row.Name]; !exists {
			browserByName[row.Name] = row
		}
	}

	nodes := make([]apmTopologyNode, 0, len(services))
	for _, svc := range services {
		bRow, isBrowser := browserExact[svc]
		if !isBrowser && svc.ServiceNamespace == "" {
			bRow, isBrowser = browserByName[svc.Name]
		}
		sRow, hasSvc := svcExact[svc]
		if !hasSvc {
			if fallback, ok := svcByName[svc.Name]; ok && (svc.ServiceNamespace == "" || fallback.ServiceNamespace == "") {
				sRow, hasSvc = fallback, true
			}
		}
		node := apmTopologyNode{
			Name:             svc.Name,
			ServiceNamespace: svc.ServiceNamespace,
			BrowserEntry:     isBrowser,
		}
		if hasSvc {
			node.Requests = sRow.Requests
			node.RPM = sRow.RPM
			node.FailedRequests = sRow.FailedRequests
			node.ErrorRate = sRow.ErrorRate
			node.SuccessRate = sRow.SuccessRate
			node.AvgMs = sRow.AvgMs
			node.P95Ms = sRow.P95Ms
			node.Apdex = sRow.Apdex
		} else if isBrowser {
			node.Requests = bRow.Requests
			node.RPM = bRow.RPM
			node.FailedRequests = bRow.FailedRequests
			node.ErrorRate = bRow.ErrorRate
			node.SuccessRate = bRow.SuccessRate
			node.AvgMs = bRow.AvgMs
			node.P95Ms = bRow.P95Ms
		} else if peer, isExt := service.ParseExternalTopologyPeer(svc.Name); isExt && svc.ServiceNamespace == "" {
			node.External = true
			node.MiddlewareType = peer.MiddlewareType
			node.Category = peer.Category
			node.DisplayName = peer.DisplayName
			node.Host = peer.Host
			node.Port = peer.Port
			node.Endpoint = peer.Endpoint
		}
		nodes = append(nodes, node)
	}
	return nodes
}

func populateExternalNodeTelemetry(nodes []apmTopologyNode, edges []apmTopologyEdge) {
	type agg struct {
		requests, failed, rpm float64
		weightedLatencySum    float64
		weightedLatencyReq    float64
		maxP95                *float64
	}
	byTarget := make(map[apmTopologyService]*agg)
	for _, e := range edges {
		a := byTarget[e.Target]
		if a == nil {
			a = &agg{}
			byTarget[e.Target] = a
		}
		a.requests += e.Requests
		a.failed += e.FailedRequests
		a.rpm += e.RPM
		if e.AvgMs != nil && e.Requests > 0 {
			a.weightedLatencySum += (*e.AvgMs) * e.Requests
			a.weightedLatencyReq += e.Requests
		}
		if e.P95Ms != nil && (a.maxP95 == nil || *e.P95Ms > *a.maxP95) {
			v := *e.P95Ms
			a.maxP95 = &v
		}
	}
	for i := range nodes {
		if !nodes[i].External {
			continue
		}
		a := byTarget[apmTopologyService{Name: nodes[i].Name, ServiceNamespace: nodes[i].ServiceNamespace}]
		if a == nil || a.requests <= 0 {
			continue
		}
		nodes[i].Requests = apmNumber(a.requests)
		nodes[i].RPM = apmNumber(a.rpm)
		nodes[i].FailedRequests = apmNumber(a.failed)
		errRate := min(100.0, 100.0*a.failed/a.requests)
		nodes[i].ErrorRate = apmNumber(errRate)
		nodes[i].SuccessRate = apmNumber(max(0.0, 100.0-errRate))
		if a.weightedLatencyReq > 0 {
			nodes[i].AvgMs = apmNumber(a.weightedLatencySum / a.weightedLatencyReq)
		}
		if a.maxP95 != nil {
			nodes[i].P95Ms = apmNumber(*a.maxP95)
		}
	}
}

func (h *AddonHandler) writeTracingAPMTopology(c *gin.Context, ctx context.Context, clusterID uint, q apmQuery) {
	var (
		coverage       apmCoverage
		internalSeries []model.SampleStream
		externalSeries []model.SampleStream
		serviceRows    []apmRow
		browserRows    []apmRow
	)
	evalTime := q.end.Format(time.RFC3339Nano)
	window := q.end.Sub(q.start)
	group, gctx := errgroup.WithContext(ctx)
	group.Go(func() error {
		var err error
		coverage, err = q.scrapeCoverage(gctx)
		return err
	})
	group.Go(func() error {
		var err error
		internalSeries, err = apmPrometheus(gctx, "query", url.Values{"query": {q.topologyExpression()}, "time": {evalTime}})
		return err
	})
	group.Go(func() error {
		// External virtual edges are best-effort so older collectors without client_seconds series never break topology.
		if series, err := apmPrometheus(gctx, "query", url.Values{"query": {q.externalTopologyExpression()}, "time": {evalTime}}); err == nil {
			externalSeries = series
		}
		return nil
	})
	group.Go(func() error {
		svcQuery := apmQuery{view: "services", clusterUID: q.clusterUID, namespace: q.namespace, start: q.start, end: q.end, sort: "rpm", order: "desc"}
		if series, err := apmPrometheus(gctx, "query", url.Values{"query": {svcQuery.expression(window)}, "time": {evalTime}}); err == nil {
			serviceRows = svcQuery.rows(series)
		}
		return nil
	})
	group.Go(func() error {
		brQuery := apmQuery{view: "browser-services", clusterUID: q.clusterUID, namespace: q.namespace, start: q.start, end: q.end, sort: "rpm", order: "desc"}
		if series, err := apmPrometheus(gctx, "query", url.Values{"query": {brQuery.expression(window)}, "time": {evalTime}}); err == nil {
			browserRows = brQuery.rows(series)
		}
		return nil
	})
	if err := group.Wait(); err != nil {
		tracingError(c, 503, "APM_SOURCE_UNAVAILABLE", "服务拓扑查询失败，请检查 Prometheus 连通性后重试")
		return
	}
	combinedSeries := make([]model.SampleStream, 0, len(internalSeries)+len(externalSeries))
	combinedSeries = append(combinedSeries, internalSeries...)
	combinedSeries = append(combinedSeries, externalSeries...)
	rows := q.topologyEdges(combinedSeries)
	services := apmTopologyServices(rows)
	nodes := buildAPMTopologyNodes(services, serviceRows, browserRows)
	populateExternalNodeTelemetry(nodes, rows)
	actor := currentAPMUserID(c)
	h.resolveExternalServiceEndpoints(ctx, clusterID, actor, q.namespace, nodes)
	h.enrichAPMExternalAliases(ctx, clusterID, nodes)
	h.enrichAPMExternalAssets(ctx, actor, nodes)
	focus := apmTopologyService{q.service, q.serviceGroup}
	rows = apmTopologyNeighborhood(rows, focus, q.depth)
	warnings := []string{}
	if coverage.Warning != "" {
		warnings = append(warnings, coverage.Warning)
	}
	c.JSON(200, gin.H{"code": 0, "data": gin.H{
		"scope":    gin.H{"clusterId": clusterID, "namespace": q.namespace},
		"window":   gin.H{"start": q.start, "end": q.end},
		"coverage": coverage.State, "lastObservedAt": coverage.LastObserved, "warnings": warnings,
		"services": services, "nodes": nodes, "total": len(rows), "edges": rows[:min(len(rows), apmTopologyEdgeLimit)],
	}})
}
