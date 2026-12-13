package server

import (
	"strings"
	"testing"
)

func TestPrometheusSharedScopeCoversSelectorsWithoutChangingLabelsOrStrings(t *testing.T) {
	candidate := prometheusServiceCandidate{Scope: "shared", ClusterLabel: "cluster", ClusterValue: `prod"a\b`}
	matcher := `cluster="prod\"a\\b"`
	tests := []struct{ query, want string }{
		{`count(container_cpu_usage_seconds_total)`, `count(container_cpu_usage_seconds_total{` + matcher + `})`},
		{`sum(max by (namespace,pod,container) (rate(container_cpu_usage_seconds_total{namespace="prod",pod=~"a|b",container!="POD"}[5m]))) * 1000`, `sum(max by (namespace,pod,container) (rate(container_cpu_usage_seconds_total{namespace="prod",pod=~"a|b",container!="POD",` + matcher + `}[5m]))) * 1000`},
		{`100 * (1 - max(node_memory_MemAvailable_bytes{node="n"}) / max(node_memory_MemTotal_bytes{node="n"}))`, `100 * (1 - max(node_memory_MemAvailable_bytes{node="n",` + matcher + `}) / max(node_memory_MemTotal_bytes{node="n",` + matcher + `}))`},
		{`sum by (namespace,pod) (increase(kube_pod_container_status_restarts_total{}[15m]))`, `sum by (namespace,pod) (increase(kube_pod_container_status_restarts_total{` + matcher + `}[15m]))`},
		{`max by (namespace,persistentvolumeclaim) (kubelet_volume_stats_used_bytes{namespace=~"^(a|b)$"})`, `max by (namespace,persistentvolumeclaim) (kubelet_volume_stats_used_bytes{namespace=~"^(a|b)$",` + matcher + `})`},
		{`count({__name__=~"node_cpu_seconds_total|node_uname_info",node="a"})`, `count({__name__=~"node_cpu_seconds_total|node_uname_info",node="a",` + matcher + `})`},
		{`kube_metric_a - on(namespace,pod) group_left(node) kube_metric_b`, `kube_metric_a{` + matcher + `} - on(namespace,pod) group_left(node) kube_metric_b{` + matcher + `}`},
		{`label_replace(up{job="a}b"}, "node", "$1", "instance", "(.*):.*")`, `label_replace(up{job="a}b",` + matcher + `}, "node", "$1", "instance", "(.*):.*")`},
	}
	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			got, err := scopePrometheusQuery(candidate, tt.query)
			if err != nil || got != tt.want {
				t.Fatalf("got %s (%v), want %s", got, err, tt.want)
			}
		})
	}
}

func TestPrometheusScopeMustBeConfirmed(t *testing.T) {
	for _, candidate := range []prometheusServiceCandidate{{}, {Scope: "shared"}, {Scope: "shared", ClusterLabel: "__name__", ClusterValue: "prod"}, {Scope: "shared", ClusterLabel: "cluster;bad", ClusterValue: "prod"}} {
		if _, err := scopePrometheusQuery(candidate, `sum(up)`); err == nil {
			t.Fatalf("unsafe scope accepted: %+v", candidate)
		}
	}
	query := `sum(up{job="prometheus"})`
	got, err := scopePrometheusQuery(prometheusServiceCandidate{Scope: "dedicated"}, query)
	if err != nil || got != query {
		t.Fatalf("dedicated expression changed: %s %v", got, err)
	}
	if got, err := scopePrometheusQuery(prometheusServiceCandidate{}, "vector(1)"); err != nil || got != "vector(1)" {
		t.Fatal("connection-only query must remain available")
	}
}

func TestPrometheusSharedScopeRejectsIncompleteSelectors(t *testing.T) {
	candidate := prometheusServiceCandidate{Scope: "shared", ClusterLabel: "cluster", ClusterValue: "prod"}
	for _, query := range []string{`sum(up{job="x")`, `rate(up[5m)`, `label_replace(up,"unterminated)`} {
		if _, err := scopePrometheusQuery(candidate, query); err == nil {
			t.Fatalf("expected malformed query rejected: %s", query)
		}
	}
	for _, metric := range prometheusMetricChecks {
		query, err := scopePrometheusQuery(candidate, metric.Query)
		if err != nil || !strings.Contains(query, `cluster="prod"`) {
			t.Fatalf("probe not scoped: %s %v", query, err)
		}
	}
}

func TestStorageMetricsCacheSeparatesPrometheusClusterScope(t *testing.T) {
	candidate := prometheusServiceCandidate{Scope: "shared", ClusterLabel: "cluster", ClusterValue: "prod", Namespace: "m", Service: "p", Port: 9090}
	targets := []storagePVCMetricTarget{{Namespace: "prod", Name: "data"}}
	first := storagePVCUsageCacheKey(1, 2, candidate, targets)
	candidate.ClusterValue = "stage"
	if first == storagePVCUsageCacheKey(1, 2, candidate, targets) {
		t.Fatal("changed cluster filter reused cached metrics")
	}
	candidate.ClusterValue = "prod"
	candidate.Scope = "dedicated"
	if first == storagePVCUsageCacheKey(1, 2, candidate, targets) {
		t.Fatal("changed data source scope reused cached metrics")
	}
}
