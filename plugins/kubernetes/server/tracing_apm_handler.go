package server

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	"golang.org/x/sync/errgroup"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func registerTracingAPMRoutes(group *gin.RouterGroup, h *AddonHandler) {
	for _, view := range []string{"status", "services", "service", "endpoints", "instances", "instance-rankings", "browser-services", "browser", "topology"} {
		group.GET("/apm/"+view, func(c *gin.Context) { h.getTracingAPM(c, view) })
	}
	group.PUT("/apm/external-alias", h.SaveTracingAPMExternalAlias)
	group.GET("/apm/external-insights", h.GetTracingAPMExternalInsights)
}

func parseAPMQuery(raw, view string, now time.Time) (apmQuery, error) {
	q := apmQuery{view: view, page: 1, pageSize: 25, order: "desc", sort: "rpm"}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return q, err
	}
	allowed := []string{"namespace", "start", "end"}
	switch view {
	case "services", "browser-services":
		allowed = append(allowed, "search", "sort", "order", "page", "pageSize")
	case "service", "instance-rankings", "browser":
		allowed = append(allowed, "serviceName", "serviceNamespace")
	case "topology":
		allowed = append(allowed, "serviceName", "serviceNamespace", "depth")
	case "endpoints", "instances":
		allowed = append(allowed, "serviceName", "serviceNamespace", "sort", "search", "page", "entity")
	case "status":
	default:
		return q, errors.New("unknown view")
	}
	if view == "instance-rankings" {
		q.view = "instances"
	}
	for key, list := range values {
		if !slices.Contains(allowed, key) || len(list) != 1 {
			return q, errors.New("unexpected or duplicate field")
		}
		v := list[0]
		if len(v) > 256 || !utf8.ValidString(v) || strings.IndexFunc(v, unicode.IsControl) >= 0 {
			return q, errors.New("invalid field")
		}
	}
	args := url.Values{"namespace": {values.Get("namespace")}, "start": {values.Get("start")}, "end": {values.Get("end")}, "serviceName": {values.Get("serviceName")}}
	req, err := service.ParseTraceSearchRequest(args, now)
	if err != nil {
		return q, err
	}
	q.namespace, q.start, q.end, q.service = req.Namespace, req.Start, req.End, req.ServiceName
	q.serviceGroup = values.Get("serviceNamespace")
	if view != "services" && view != "browser-services" && view != "status" && view != "topology" && q.service == "" {
		return q, errors.New("service required")
	}
	q.search = strings.TrimSpace(values.Get("search"))
	q.entityName = values.Get("entity")
	if values.Has("entity") && (q.entityName == "" || values.Has("search") || values.Has("page") || values.Has("sort")) {
		return q, errors.New("invalid rank entity query")
	}
	if values.Has("sort") {
		q.sort = values.Get("sort")
	}
	if (view == "services" || view == "browser-services") && !slices.Contains([]string{"rpm", "errorRate", "avgMs", "p95Ms", "apdex"}, q.sort) {
		return q, errors.New("invalid sort")
	}
	if (view == "endpoints" || view == "instances") && !slices.Contains([]string{"rpm", "avgMs", "successRate", "failedRequests"}, q.sort) {
		return q, errors.New("invalid rank")
	}
	if q.sort == "successRate" {
		q.order = "asc"
	}
	if values.Has("order") {
		q.order = values.Get("order")
		if q.order != "asc" && q.order != "desc" {
			return q, errors.New("invalid order")
		}
	}
	if values.Has("page") {
		q.page, err = strconv.Atoi(values.Get("page"))
		if err != nil || q.page < 1 || q.page > 1000000 {
			return q, errors.New("invalid page")
		}
	}
	if values.Has("pageSize") {
		q.pageSize, err = strconv.Atoi(values.Get("pageSize"))
		if err != nil || q.pageSize < 1 || q.pageSize > 100 {
			return q, errors.New("invalid page size")
		}
	}
	if view == "topology" {
		q.depth = 1
		switch values.Get("depth") {
		case "", "1":
		case "2":
			q.depth = 2
		default:
			return q, errors.New("invalid topology depth")
		}
		if q.service == "" && q.serviceGroup != "" {
			return q, errors.New("topology group needs a service")
		}
	}
	return q, nil
}

// Resolve the identity on the registered cluster after namespace authorization.
// A namespace-scoped account may lack permission to GET kube-system, so the
// platform's provisioned readonly executor can attest its identity instead.
func (h *AddonHandler) apmClusterUID(ctx context.Context, clusterID uint, scope *loggingAccessScope) (string, error) {
	if scope.actor != nil {
		ns, err := scope.actor.CoreV1().Namespaces().Get(ctx, "kube-system", metav1.GetOptions{})
		if err == nil && ns.UID != "" {
			return string(ns.UID), nil
		}
	}
	if h.capabilityObserver != nil {
		exec, err := h.capabilityObserver.ResolveCapabilityReadOnlyExecutor(ctx, uint64(clusterID))
		if err == nil && exec.Kubernetes != nil && exec.ClusterUID != "" {
			ns, err := exec.Kubernetes.CoreV1().Namespaces().Get(ctx, "kube-system", metav1.GetOptions{})
			if err == nil && string(ns.UID) == exec.ClusterUID {
				return exec.ClusterUID, nil
			}
		}
	}
	return "", errors.New("cluster UID unavailable")
}

type apmCoverage struct {
	State        string
	LastObserved *time.Time
	Warning      string
}

func (q apmQuery) scrapeCoverage(ctx context.Context) (apmCoverage, error) {
	window := fmt.Sprintf("%dms", max(int64(1), q.end.Sub(q.start).Milliseconds()))
	labels := q.targetLabels()
	// With the fixed pilot scrape job's trusted target labels, health can be
	// determined for a namespace even if a service has emitted no requests.
	up := "up{" + labels + "}"
	// The comparison produces an evaluation-time sample. Take the timestamp of
	// the original scrape first, then filter it to successfully scraped targets.
	expr := fmt.Sprintf(`label_replace(min(min_over_time(%[1]s[%[2]s])), "apm_stat", "coverage", "", "") or label_replace(max(timestamp(%[1]s) and (%[1]s == 1)), "apm_stat", "last", "", "")`, up, window)
	series, err := apmPrometheus(ctx, "query", url.Values{"query": {expr}, "time": {q.end.Format(time.RFC3339Nano)}})
	if err != nil {
		return apmCoverage{}, err
	}
	c := apmCoverage{State: "empty", Warning: "所选范围没有已登记的 APM 抓取样本"}
	for _, s := range series {
		if len(s.Values) != 1 {
			continue
		}
		value := float64(s.Values[0].Value)
		switch s.Metric["apm_stat"] {
		case "coverage":
			c.State, c.Warning = "observed", ""
			if value < 1 {
				c.State, c.Warning = "stale", "所选时间内发生指标抓取中断，统计可能缺少请求"
			}
		case "last":
			t := time.UnixMilli(int64(math.Round(value * 1000))).UTC()
			c.LastObserved = &t
		}
	}
	if c.State == "observed" && (c.LastObserved == nil || q.end.Sub(*c.LastObserved) > apmScrapeLookback) {
		c.State, c.Warning = "stale", "查询窗口末尾缺少最近的成功抓取"
	}
	return c, nil
}

func (h *AddonHandler) getTracingAPM(c *gin.Context, view string) {
	scope, ok := tracingRequestScope(c)
	if !ok {
		return
	}
	clusterID, ok := parseClusterIDParam(c, "id")
	if !ok {
		return
	}
	q, err := parseAPMQuery(c.Request.URL.RawQuery, view, time.Now())
	if err != nil {
		tracingError(c, 400, "APM_INVALID", "请选择业务命名空间、不超过 24 小时的时段和有效的查询条件")
		return
	}
	if !scope.allows(q.namespace) {
		tracingError(c, 403, "APM_SCOPE_DENIED", "没有所选命名空间的读取权限")
		return
	}
	hasTrend := view == "service" || view == "browser" || q.entityName != ""
	timeout := 5 * time.Second
	if hasTrend {
		timeout = 8 * time.Second
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), timeout)
	defer cancel()
	q.clusterUID, err = h.apmClusterUID(ctx, clusterID, scope)
	if err != nil {
		tracingError(c, 503, "APM_CLUSTER_UNAVAILABLE", "无法确认该集群的实际身份，请检查集群连接与只读配置")
		return
	}
	if view == "topology" {
		h.writeTracingAPMTopology(c, ctx, clusterID, q)
		return
	}

	step, trendWindow, _ := q.trendParams()
	data := gin.H{
		"scope":  gin.H{"clusterId": clusterID, "namespace": q.namespace},
		"window": gin.H{"start": q.start, "end": q.end, "stepSeconds": step.Seconds(), "rollingSeconds": trendWindow.Seconds()},
		"items":  []apmRow{}, "warnings": []string{}, "total": 0, "apdexThresholdMs": 500,
	}
	var coverage apmCoverage
	var rows []apmRow
	var trends []apmTrend
	var lastMinute []apmRow
	group, gctx := errgroup.WithContext(ctx)
	group.Go(func() error { var err error; coverage, err = q.scrapeCoverage(gctx); return err })
	if view != "status" {
		group.Go(func() error {
			series, err := apmPrometheus(gctx, "query", url.Values{"query": {q.expression(q.end.Sub(q.start))}, "time": {q.end.Format(time.RFC3339Nano)}})
			if err == nil {
				rows = q.rows(series)
			}
			return err
		})
	}
	if hasTrend {
		group.Go(func() error { var err error; trends, err = q.trends(gctx); return err })
	}
	if view == "browser" {
		group.Go(func() error {
			minute := q
			minute.start = minute.end.Add(-time.Minute)
			series, err := apmPrometheus(gctx, "query", url.Values{"query": {minute.expression(time.Minute)}, "time": {minute.end.Format(time.RFC3339Nano)}})
			if err == nil {
				lastMinute = minute.rows(series)
			}
			return err
		})
	}
	if err = group.Wait(); err != nil {
		tracingError(c, 503, "APM_SOURCE_UNAVAILABLE", "APM 指标查询失败或超时，请检查主 Prometheus 的连通性和查询预算")
		return
	}
	data["coverage"] = coverage.State
	if coverage.LastObserved != nil {
		data["lastObservedAt"] = coverage.LastObserved
	}
	if coverage.Warning != "" {
		data["warnings"] = []string{coverage.Warning}
	}
	switch {
	case view == "status":
		conn, _, err := h.loadTracingConnection(ctx, clusterID)
		if err == nil {
			data["tempoConfigured"] = conn != nil
		}
		if h.db != nil {
			logging, _, err := h.loadLoggingAddonConfig(ctx, clusterID)
			if err == nil {
				data["loggingConfigured"] = logging.Bound
			}
		}
	case hasTrend:
		name := q.service
		if q.entityName != "" {
			name = q.entityName
		}
		summary := apmRow{Name: name, ServiceNamespace: q.serviceGroup}
		if len(rows) > 0 {
			summary = rows[0]
		}
		data["summary"], data["trends"] = summary, trends
		if len(lastMinute) > 0 {
			data["lastMinute"] = lastMinute[0]
		}
	case view == "services" || view == "browser-services":
		start := min(len(rows), (q.page-1)*q.pageSize)
		data["total"], data["items"] = len(rows), rows[start:min(len(rows), start+q.pageSize)]
	case q.entityLabel() != "":
		maxRows := 20
		if q.view == "instances" {
			maxRows = 10
		}
		// An inactive counter may persist while other entities receive requests.
		// Only entities with observations in this window qualify for rankings.
		rows = slices.DeleteFunc(rows, func(row apmRow) bool { return row.Requests == nil || *row.Requests <= 0 })
		data["total"] = len(rows)
		if view == "instance-rankings" {
			data["rankings"] = apmInstanceRankings(rows, maxRows)
			break
		}
		start := min(len(rows), (q.page-1)*maxRows)
		data["items"] = rows[start:min(len(rows), start+maxRows)]
	}
	c.JSON(200, gin.H{"code": 0, "data": data})
}
