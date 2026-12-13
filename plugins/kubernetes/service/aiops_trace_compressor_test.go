package service

import (
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestCompressTraceCriticalPathMergedIntervalsAndRedaction(t *testing.T) {
	// Root span (3000ms) spawns:
	// - two overlapping parallel cache calls [100ms..600ms] and [200ms..700ms] (merged child coverage = 600ms)
	// - one slow sequential Postgres query [800ms..2900ms] (2100ms, error=true, raw SQL literal)
	// Expected Root self-time = 3000ms - (600ms + 2100ms) = 300ms (10%), NOT naive 3000 - (500+500+2100) = 0!
	detail := TraceDetail{
		TraceID:      "4bf92f3577b34da6a3ce929d0e0e4736",
		DurationNs:   "3000000000",
		SpanCount:    4,
		ServiceCount: 2,
		RootSpanIDs:  []string{"0000000000000001"},
		Spans: []TraceSpan{
			{
				SpanID:      "0000000000000001",
				ServiceName: "order-api",
				Name:        "POST /api/v1/orders",
				Kind:        "server",
				Status:      "error",
				OffsetNs:    "0",
				DurationNs:  "3000000000",
				Attributes: map[string]any{
					"http.request.method":       "POST",
					"http.route":                "/api/v1/orders",
					"http.response.status_code": 500,
				},
				ResourceAttributes: map[string]any{
					"k8s.pod.name":       "order-api-6d8f9-abc",
					"k8s.namespace.name": "prod",
				},
				LogsContext: &TraceLogsContext{
					Namespace: "prod",
					Pod:       "order-api-6d8f9-abc",
					TraceID:   "4bf92f3577b34da6a3ce929d0e0e4736",
					SpanID:    "0000000000000001",
				},
			},
			{
				SpanID:       "0000000000000002",
				ParentSpanID: "0000000000000001",
				ServiceName:  "order-api",
				Name:         "GET user_session",
				Kind:         "client",
				Status:       "ok",
				OffsetNs:     "100000000",
				DurationNs:   "500000000",
				Attributes: map[string]any{
					"db.system":      "redis",
					"server.address": "192.168.170.75",
					"server.port":    7001,
				},
			},
			{
				SpanID:       "0000000000000003",
				ParentSpanID: "0000000000000001",
				ServiceName:  "order-api",
				Name:         "GET inventory_cache",
				Kind:         "client",
				Status:       "ok",
				OffsetNs:     "200000000",
				DurationNs:   "500000000",
				Attributes: map[string]any{
					"db.system":      "redis",
					"server.address": "192.168.170.75",
					"server.port":    7001,
				},
			},
			{
				SpanID:       "0000000000000004",
				ParentSpanID: "0000000000000001",
				ServiceName:  "order-api",
				Name:         "SELECT orders",
				Kind:         "client",
				Status:       "error",
				OffsetNs:     "800000000",
				DurationNs:   "2100000000",
				Attributes: map[string]any{
					"db.system":      "postgresql",
					"db.name":        "core_orders",
					"db.statement":   "SELECT * FROM orders WHERE phone = '13800138000' AND status = 2",
					"server.address": "192.168.169.204",
					"server.port":    54321,
				},
				Events: []TraceEvent{
					{
						Name: "exception",
						Attributes: map[string]any{
							"exception.type":    "PSQLException",
							"exception.message": "canceling statement due to statement timeout",
						},
					},
				},
			},
		},
	}

	digest := CompressTraceCriticalPath(detail, "0000000000000004")
	if len(digest.TopBottlenecks) == 0 {
		t.Fatalf("expected top bottlenecks, got none")
	}
	// #1 bottleneck by self-time must be the 2100ms Postgres span
	top := digest.TopBottlenecks[0]
	if top.SpanID != "0000000000000004" || int(top.SelfMs) != 2100 {
		t.Fatalf("expected #1 bottleneck span 0000000000000004 with 2100ms self-time, got %+v", top)
	}
	// Verify root span self-time used merged interval (300ms) instead of naive subtraction
	var rootSelf float64
	for _, b := range digest.TopBottlenecks {
		if b.SpanID == "0000000000000001" {
			rootSelf = b.SelfMs
		}
	}
	if int(rootSelf) != 300 {
		t.Fatalf("expected root span merged-interval self-time 300ms, got %.1fms", rootSelf)
	}
	// Verify SQL literal phone number '13800138000' was parameterized out!
	if strings.Contains(digest.FormattedReport, "13800138000") {
		t.Fatalf("expected SQL literal to be parameterized, got:\n%s", digest.FormattedReport)
	}
	if !strings.Contains(digest.FocusSpanSummary, "order-api:POST /api/v1/orders → order-api:SELECT orders") {
		t.Fatalf("expected focused span call lineage, got:\n%s", digest.FocusSpanSummary)
	}
	if len(digest.ExternalPeers) != 2 {
		t.Fatalf("expected 2 unique external peers (redis & postgresql), got %v", digest.ExternalPeers)
	}
}

func TestInferPodOTelServiceNameAndTracingRoute(t *testing.T) {
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:   "address-search-ai-79f4b6-xk2",
			Labels: map[string]string{"app": "address-search"},
		},
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{
				{
					Name: "app",
					Env: []corev1.EnvVar{
						{Name: "OTEL_RESOURCE_ATTRIBUTES", Value: "deployment.environment=prod,service.name=address-search-service,service.namespace=gis"},
					},
				},
			},
		},
	}
	observed := []AIOpsAPMRow{
		{Name: "geoserver", ServiceNamespace: ""},
		{Name: "address-search-service", ServiceNamespace: "gis"},
	}
	svc, grp := inferPodOTelServiceName(pod, nil, "", observed)
	if svc != "address-search-service" || grp != "gis" {
		t.Fatalf("unexpected inferred OTel service: svc=%q grp=%q", svc, grp)
	}

	now := time.Date(2026, 12, 12, 15, 0, 0, 0, time.UTC)
	r1 := buildTracingWorkbenchRoute(2, "prod", "topology", "address-search-service", "gis", "", "", now.Add(-30*time.Minute), now)
	if !strings.Contains(r1, "apmView=topology") || !strings.Contains(r1, "serviceName=address-search-service") {
		t.Fatalf("unexpected topology route: %s", r1)
	}
	r2 := buildTracingWorkbenchRoute(2, "prod", "service", "address-search-service", "", "", "", now.Add(-30*time.Minute), now)
	if strings.Contains(r2, "apmView=") || !strings.Contains(r2, "mode=services") {
		t.Fatalf("service overview route should omit apmView per tracingModel.ts, got: %s", r2)
	}
}
