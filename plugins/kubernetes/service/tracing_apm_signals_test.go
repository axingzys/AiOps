package service

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestTraceSearchBrowserRequiresMarkedHTTPInstrumentation(t *testing.T) {
	values := url.Values{
		"namespace": {"apps"}, "serviceName": {"web"}, "serviceNamespace": {"group"}, "apmSignal": {"browser"},
		"start": {"2026-01-01T00:00:00Z"}, "end": {"2026-01-01T00:01:00Z"}, "errorOnly": {"true"},
	}
	r, err := ParseTraceSearchRequest(values, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, builder := range []func(TraceSearchRequest, TraceDataScope) (url.Values, error){BuildTraceSearchQuery, BuildCompatibleTraceSearchQuery} {
		query, err := builder(r, TraceDataScope{Mode: "dedicated"})
		if err != nil || !strings.Contains(query.Get("q"), `resource.ids.telemetry.role = "browser"`) || !AllowedTempoReadRequest("api/search", query) {
			t.Fatalf("browser query escaped the fixed templates: %v %v", query, err)
		}
		mutated := strings.Replace(query.Get("q"), ` && resource.ids.telemetry.role = "browser"`, "", 1)
		query.Set("q", mutated)
		if AllowedTempoReadRequest("api/search", query) {
			t.Fatal("client search was accepted without a browser marker")
		}
	}
	span := TraceSpan{
		Kind: "client", instrumentation: "@opentelemetry/instrumentation-fetch",
		ResourceAttributes: map[string]any{"service.namespace": "group", "ids.telemetry.role": "browser"},
		Attributes:         map[string]any{"http.request.method": "GET", "http.response.status_code": "404"},
	}
	if !r.matchesAPMSpan(span) {
		t.Fatal("browser HTTP 404 with unset OTLP status was missed")
	}
	span.instrumentation = "@opentelemetry/instrumentation-document-load"
	if r.matchesAPMSpan(span) {
		t.Fatal("document load was counted as Fetch/XHR")
	}
	values.Set("instance", "worker")
	if _, err := ParseTraceSearchRequest(values, time.Now()); err == nil {
		t.Fatal("mixed browser and backend filters were accepted")
	}
}

func TestTraceSearchTopologyRequiresMatchingAuthorizedParentChild(t *testing.T) {
	group := "backend"
	r := TraceSearchRequest{
		Namespace: "apps", ServiceName: "payments", ServiceGroup: &group, APMSignal: "topology",
		CallerService: "web", CallerGroup: "frontend", ErrorOnly: true,
	}
	caller := TraceSpan{
		SpanID: "client", Kind: "client", Status: "error",
		ResourceAttributes: map[string]any{"k8s.namespace.name": "apps", "service.name": "web", "service.namespace": "frontend"},
	}
	server := TraceSpan{
		SpanID: "server", ParentSpanID: "client", Kind: "server",
		ResourceAttributes: map[string]any{"k8s.namespace.name": "apps", "service.name": "payments", "service.namespace": "backend"},
	}
	if got := r.matchingAPMTopologySpan([]TraceSpan{caller, server}); got != "server" {
		t.Fatalf("lost the paired caller failure: %q", got)
	}
	caller.ResourceAttributes["k8s.namespace.name"] = "private"
	if got := r.matchingAPMTopologySpan([]TraceSpan{caller, server}); got != "" {
		t.Fatal("a relation escaped the selected namespace")
	}
	caller.ResourceAttributes["k8s.namespace.name"] = "apps"
	server.ParentSpanID = "unrelated"
	if got := r.matchingAPMTopologySpan([]TraceSpan{caller, server}); got != "" {
		t.Fatal("unrelated spans in one trace were joined")
	}
}

func TestExternalTopologyPeerParsingAndTraceSearchDrilldown(t *testing.T) {
	if _, ok := ParseExternalTopologyPeer("http@10.68.0.1:443"); ok {
		t.Fatal("in-cluster kubernetes API VIP should be filtered from external peers")
	}
	if _, ok := ParseExternalTopologyPeer("http@172.20.71.168:80"); ok {
		t.Fatal("pod CIDR address should be filtered from external peers")
	}
	redisPeer, ok := ParseExternalTopologyPeer("redis@192.168.173.198:7003")
	if !ok || redisPeer.Canonical != "redis@192.168.173.198" || redisPeer.Port != 0 {
		t.Fatalf("redis cluster port should collapse to host identity, got %+v", redisPeer)
	}
	pgPeer, ok := ParseExternalTopologyPeer("postgresql@192.168.173.198:54321")
	if !ok || pgPeer.MiddlewareType != "postgresql" || pgPeer.Port != 54321 || pgPeer.Category != "database" {
		t.Fatalf("unexpected postgresql peer: %+v", pgPeer)
	}

	values := url.Values{
		"namespace": {"ids-service-dev"}, "apmSignal": {"topology"},
		"serviceName": {"postgresql@192.168.173.198:54321"}, "serviceNamespace": {""},
		"callerServiceName": {"ids-alarm-client"}, "callerServiceNamespace": {""},
		"start": {"2026-01-01T00:00:00Z"}, "end": {"2026-01-01T00:10:00Z"},
	}
	req, err := ParseTraceSearchRequest(values, time.Now())
	if err != nil {
		t.Fatalf("ParseTraceSearchRequest failed: %v", err)
	}
	for _, builder := range []func(TraceSearchRequest, TraceDataScope) (url.Values, error){BuildTraceSearchQuery, BuildCompatibleTraceSearchQuery} {
		q, err := builder(req, TraceDataScope{Mode: "dedicated"})
		if err != nil || !AllowedTempoReadRequest("api/search", q) {
			t.Fatalf("external topology search query rejected: %v err=%v", q, err)
		}
		if !strings.Contains(q.Get("q"), `resource.service.name = "ids-alarm-client"`) || !strings.Contains(q.Get("q"), `span.db.system = "postgresql"`) {
			t.Fatalf("unexpected external topology TraceQL: %s", q.Get("q"))
		}
	}

	pgSpan := TraceSpan{
		SpanID: "pg-span-1", Kind: "client", Status: "ok",
		ResourceAttributes: map[string]any{"k8s.namespace.name": "ids-service-dev", "service.name": "ids-alarm-client"},
		Attributes:         map[string]any{"db.system": "postgresql", "server.address": "192.168.173.198", "server.port": "54321"},
	}
	if got := req.matchingAPMTopologySpan([]TraceSpan{pgSpan}); got != "pg-span-1" {
		t.Fatalf("expected matching external postgresql client span pg-span-1, got %q", got)
	}
}
