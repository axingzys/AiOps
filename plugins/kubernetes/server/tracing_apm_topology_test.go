package server

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/prometheus/common/model"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

func TestTracingAPMTopologyScopesBothPeersAndCalculatesDepth(t *testing.T) {
	q := apmQuery{view: "topology", clusterUID: "cluster", namespace: "apps", start: time.Unix(0, 1), end: time.Unix(120, 1)}
	expr := q.topologyExpression()
	for _, constraint := range []string{
		`job="opshub_apm_graph"`, `client_k8s_cluster_uid="cluster"`, `server_k8s_cluster_uid="cluster"`,
		`client_k8s_namespace_name="apps"`, `server_k8s_namespace_name="apps"`, `connection_type=""`,
		"traces_service_graph_request_server_seconds_sum", "traces_service_graph_request_server_seconds_bucket", `apm_namespace="apps"`,
	} {
		if !strings.Contains(expr, constraint) {
			t.Fatalf("missing graph selector %s", constraint)
		}
	}
	var series []model.SampleStream
	add := func(client, server, stat string, value float64) {
		series = append(series, model.SampleStream{
			Metric: model.Metric{"client": model.LabelValue(client), "server": model.LabelValue(server), "apm_stat": model.LabelValue(stat)},
			Values: []model.SamplePair{{Value: model.SampleValue(value)}},
		})
	}
	addBucket := func(client, server, le string, value float64) {
		series = append(series, model.SampleStream{
			Metric: model.Metric{"client": model.LabelValue(client), "server": model.LabelValue(server), "apm_stat": "bucket", "le": model.LabelValue(le)},
			Values: []model.SamplePair{{Value: model.SampleValue(value)}},
		})
	}
	add("web", "api", "count", 12)
	add("web", "api", "failed", 3)
	add("web", "api", "sum", .60)
	add("web", "api", "samples", 12)
	addBucket("web", "api", "0.05", 6)
	addBucket("web", "api", "0.25", 12)
	addBucket("web", "api", "+Inf", 12)
	add("api", "auth", "count", 4)
	add("auth", "audit", "count", 3)
	add("web", "web", "count", 2)
	edges := q.topologyEdges(series)
	if len(edges) != 3 || edges[0].RPM != 6 || edges[0].ErrorRate != 25 || edges[0].AvgMs == nil || *edges[0].AvgMs != 50 || edges[0].P95Ms == nil || *edges[0].P95Ms < 200 || *edges[0].P95Ms > 250 {
		t.Fatalf("wrong topology totals or latency: %+v", edges)
	}
	rpmWeb := 12.0
	p95Api := 180.0
	apdexApi := 0.94
	nodes := buildAPMTopologyNodes(
		apmTopologyServices(edges),
		[]apmRow{{Name: "api", RPM: &rpmWeb, P95Ms: &p95Api, Apdex: &apdexApi}},
		[]apmRow{{Name: "web", RPM: &rpmWeb}},
	)
	if len(nodes) != 4 || !nodes[3].BrowserEntry || nodes[0].P95Ms == nil || *nodes[0].P95Ms != 180 {
		t.Fatalf("unexpected enriched topology nodes: %+v", nodes)
	}
	if n := len(apmTopologyNeighborhood(edges, apmTopologyService{Name: "web"}, 1)); n != 1 {
		t.Fatalf("1 hop returned %d edges", n)
	}
	if n := len(apmTopologyNeighborhood(edges, apmTopologyService{Name: "web"}, 2)); n != 2 {
		t.Fatalf("2 hops returned %d edges", n)
	}
	c, w := loggingScopedRequest("GET", "/?namespace=private&start=2026-01-01T00:00:00Z&end=2026-01-01T00:01:00Z", "", &loggingAccessScope{Namespaces: []string{"apps"}})
	(&AddonHandler{}).getTracingAPM(c, "topology")
	if w.Code != http.StatusForbidden {
		t.Fatalf("out-of-scope topology reached a data source: %d", w.Code)
	}
}

func TestTracingAPMBrowserUsesDedicatedScrapeScope(t *testing.T) {
	q := apmQuery{view: "browser", service: "web", serviceGroup: "group", namespace: "apps", clusterUID: "cluster"}
	if !strings.Contains(q.expression(time.Minute), `job="opshub_apm_browser",scope="browser",cluster_uid="cluster",namespace="apps",service="web",service_group="group"`) ||
		strings.Contains(q.targetLabels(), "apm_service=") {
		t.Fatalf("browser query used backend counters or a per-service target: %s", q.targetLabels())
	}
}

func TestTracingAPMExternalMiddlewareEdgesAndNodeTelemetry(t *testing.T) {
	q := apmQuery{view: "topology", clusterUID: "cluster", namespace: "ids-service-dev", start: time.Unix(0, 1), end: time.Unix(60, 1)}
	extExpr := q.externalTopologyExpression()
	for _, constraint := range []string{
		`client_k8s_cluster_uid="cluster"`, `client_k8s_namespace_name="ids-service-dev"`,
		`server_k8s_cluster_uid=""`, `connection_type=~"virtual_node|database|messaging_system"`,
		"traces_service_graph_request_client_seconds_sum", "traces_service_graph_request_client_seconds_bucket",
	} {
		if !strings.Contains(extExpr, constraint) {
			t.Fatalf("missing external graph selector %s", constraint)
		}
	}
	series := []model.SampleStream{
		{
			Metric: model.Metric{"client": "ids-alarm-client", "server": "postgresql@192.168.173.198:54321", "connection_type": "database", "apm_stat": "count"},
			Values: []model.SamplePair{{Value: 30}},
		},
		{
			Metric: model.Metric{"client": "ids-alarm-client", "server": "postgresql@192.168.173.198:54321", "connection_type": "database", "apm_stat": "sum"},
			Values: []model.SamplePair{{Value: 0.6}},
		},
		{
			Metric: model.Metric{"client": "ids-alarm-client", "server": "postgresql@192.168.173.198:54321", "connection_type": "database", "apm_stat": "samples"},
			Values: []model.SamplePair{{Value: 30}},
		},
		{
			Metric: model.Metric{"client": "ids-bff-client", "server": "redis@192.168.173.198:7003", "connection_type": "database", "apm_stat": "count"},
			Values: []model.SamplePair{{Value: 15}},
		},
		{
			Metric: model.Metric{"client": "ids-bff-client", "server": "redis@192.168.173.198:7005", "connection_type": "database", "apm_stat": "count"},
			Values: []model.SamplePair{{Value: 25}},
		},
		{
			Metric: model.Metric{"client": "ids-bff-client", "server": "http@10.68.0.1:443", "connection_type": "virtual_node", "apm_stat": "count"},
			Values: []model.SamplePair{{Value: 10}},
		},
	}
	edges := q.topologyEdges(series)
	if len(edges) != 2 {
		t.Fatalf("expected 2 normalized external edges (redis ports collapsed and 10.68.0.1 filtered), got %d: %+v", len(edges), edges)
	}
	if edges[0].Target.Name != "redis@192.168.173.198" || edges[0].Requests != 40 {
		t.Fatalf("expected collapsed redis edge with 40 requests, got %+v", edges[0])
	}
	nodes := buildAPMTopologyNodes(apmTopologyServices(edges), nil, nil)
	populateExternalNodeTelemetry(nodes, edges)
	var pgNode *apmTopologyNode
	for i := range nodes {
		if nodes[i].Name == "postgresql@192.168.173.198:54321" {
			pgNode = &nodes[i]
		}
	}
	if pgNode == nil || !pgNode.External || pgNode.MiddlewareType != "postgresql" || pgNode.Host != "192.168.173.198" || pgNode.Port != 54321 || pgNode.AvgMs == nil || *pgNode.AvgMs != 20 {
		t.Fatalf("unexpected external postgresql node: %+v", pgNode)
	}
}

func TestAggregateExternalPeerInsightsExtractsTargetsAndSlowestErrorSample(t *testing.T) {
	pgPeer, ok := service.ParseExternalTopologyPeer("postgresql@192.168.173.198:54321")
	if !ok {
		t.Fatal("failed to parse postgresql canonical peer")
	}
	traces := []service.TraceDetail{
		{
			TraceID: "trace-fast",
			Spans: []service.TraceSpan{
				{
					SpanID:      "span-fast-1",
					Name:        "SELECT ods7alm.t_alarm",
					Kind:        "client",
					Status:      "ok",
					DurationNs:  "12000000", // 12ms
					ServiceName: "ids-alarm-client",
					ResourceAttributes: map[string]any{
						"k8s.namespace.name": "ids-service-dev",
					},
					Attributes: map[string]any{
						"db.system":       "postgresql",
						"db.name":         "ods7alm",
						"db.operation":    "SELECT",
						"db.sql.table":    "t_alarm",
						"network.peer.ip": "192.168.173.198",
						"server.address":  "192.168.173.198",
						"server.port":     int64(54321),
					},
				},
				{
					// Different namespace must be ignored
					SpanID:      "span-other-ns",
					Name:        "SELECT secret_db.users",
					Kind:        "client",
					Status:      "ok",
					DurationNs:  "50000000",
					ServiceName: "other-svc",
					ResourceAttributes: map[string]any{
						"k8s.namespace.name": "other-ns",
					},
					Attributes: map[string]any{
						"db.system":      "postgresql",
						"db.name":        "secret_db",
						"server.address": "192.168.173.198",
						"server.port":    int64(54321),
					},
				},
			},
		},
		{
			TraceID: "trace-slow-err",
			Spans: []service.TraceSpan{
				{
					SpanID:      "span-err-1",
					Name:        "SELECT ods7alm.t_alarm",
					Kind:        "client",
					Status:      "error",
					DurationNs:  "450000000", // 450ms
					ServiceName: "ids-alarm-client",
					ResourceAttributes: map[string]any{
						"k8s.namespace.name": "ids-service-dev",
					},
					Attributes: map[string]any{
						"db.system":      "postgresql",
						"db.name":        "ods7alm",
						"db.operation":   "SELECT",
						"db.sql.table":   "t_alarm",
						"server.address": "192.168.173.198",
						"server.port":    int64(54321),
					},
				},
				{
					SpanID:      "span-sys-1",
					Name:        "UPDATE sys_user",
					Kind:        "client",
					Status:      "ok",
					DurationNs:  "35000000", // 35ms
					ServiceName: "ids-system-client",
					ResourceAttributes: map[string]any{
						"k8s.namespace.name": "ids-service-dev",
					},
					Attributes: map[string]any{
						"db.system":      "postgresql",
						"db.name":        "sys",
						"db.operation":   "UPDATE",
						"db.sql.table":   "sys_user",
						"server.address": "192.168.173.198",
						"server.port":    int64(54321),
					},
				},
			},
		},
	}

	res := aggregateExternalPeerInsights(pgPeer, "ids-service-dev", traces)
	if res.SampledTraces != 2 || res.MatchedSpans != 3 {
		t.Fatalf("expected 2 sampled traces and 3 matched spans, got %+v", res)
	}
	if len(res.Targets) != 2 || res.Targets[0].Name != "ods7alm" || res.Targets[0].ErrorCount != 1 || res.Targets[1].Name != "sys" {
		t.Fatalf("unexpected targets: %+v", res.Targets)
	}
	if len(res.Operations) != 2 || res.Operations[0].Operation != "SELECT t_alarm" || res.Operations[0].SampleTraceID != "trace-slow-err" || res.Operations[0].SampleSpanID != "span-err-1" {
		t.Fatalf("expected failing SELECT t_alarm first with trace-slow-err/span-err-1, got %+v", res.Operations)
	}

	// Verify HTTP path sanitization strips query secrets and collapses numeric/hex IDs
	httpPeer, ok := service.ParseExternalTopologyPeer("http@192.168.173.138:9696")
	if !ok {
		t.Fatal("failed to parse http canonical peer")
	}
	httpTraces := []service.TraceDetail{
		{
			TraceID: "trace-webhook",
			Spans: []service.TraceSpan{
				{
					SpanID:      "span-wh-1",
					Name:        "POST /api/v1/webhooks/987654321?token=supersecret",
					Kind:        "client",
					Status:      "ok",
					DurationNs:  "14500000000",
					ServiceName: "ids-event-bridge-client",
					ResourceAttributes: map[string]any{
						"k8s.namespace.name": "ids-service-dev",
					},
					Attributes: map[string]any{
						"http.request.method": "POST",
						"url.full":            "http://192.168.173.138:9696/api/v1/webhooks/987654321?token=supersecret",
						"server.address":      "192.168.173.138",
						"server.port":         int64(9696),
					},
				},
			},
		},
	}
	httpRes := aggregateExternalPeerInsights(httpPeer, "ids-service-dev", httpTraces)
	if len(httpRes.Targets) != 1 || httpRes.Targets[0].Name != "/api/v1/webhooks/{id}" || strings.Contains(httpRes.Operations[0].Operation, "supersecret") {
		t.Fatalf("expected sanitized webhook path without query secret, got %+v", httpRes)
	}
}

func TestSaveAndEnrichAPMExternalAlias(t *testing.T) {
	database, mock, closeDB := newLoggingHistoryMockDatabase(t)
	defer closeDB()
	h := &AddonHandler{db: database}

	// Out-of-scope namespace is rejected with 403 before touching DB
	cDenied, wDenied := loggingScopedRequest(
		http.MethodPut,
		"/clusters/5/tracing-workbench/apm/external-alias",
		`{"namespace":"other-ns","canonical":"http@192.168.173.138:9696","alias":"CTI 回调网关"}`,
		&loggingAccessScope{Namespaces: []string{"ids-service-dev"}},
	)
	cDenied.Params = gin.Params{{Key: "id", Value: "5"}}
	h.SaveTracingAPMExternalAlias(cDenied)
	if wDenied.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for unauthorized namespace, got %d: %s", wDenied.Code, wDenied.Body.String())
	}

	// Authorized upsert
	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO `k8s_apm_external_aliases`")).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	cSave, wSave := loggingScopedRequest(
		http.MethodPut,
		"/clusters/5/tracing-workbench/apm/external-alias",
		`{"namespace":"ids-service-dev","canonical":"http@192.168.173.138:9696","alias":"CTI 告警推送","remark":"外部回调超时需排查"}`,
		&loggingAccessScope{Namespaces: []string{"ids-service-dev"}},
	)
	cSave.Params = gin.Params{{Key: "id", Value: "5"}}
	cSave.Set("user_id", uint(1))
	h.SaveTracingAPMExternalAlias(cSave)
	if wSave.Code != http.StatusOK || !strings.Contains(wSave.Body.String(), "CTI 告警推送") {
		t.Fatalf("expected 200 alias save response, got %d: %s", wSave.Code, wSave.Body.String())
	}

	// Enrichment populates Alias & Remark onto external topology nodes
	rows := sqlmock.NewRows([]string{"id", "cluster_id", "canonical_peer", "alias", "remark"}).
		AddRow(1, 5, "http@192.168.173.138:9696", "CTI 告警推送", "外部回调超时需排查")
	mock.ExpectQuery(regexp.QuoteMeta("SELECT * FROM `k8s_apm_external_aliases`")).
		WillReturnRows(rows)

	nodes := []apmTopologyNode{
		{Name: "ids-event-bridge-client", External: false},
		{Name: "http@192.168.173.138:9696", External: true},
	}
	h.enrichAPMExternalAliases(context.Background(), 5, nodes)
	if nodes[1].Alias != "CTI 告警推送" || nodes[1].Remark != "外部回调超时需排查" {
		t.Fatalf("expected enriched alias and remark, got %+v", nodes[1])
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
