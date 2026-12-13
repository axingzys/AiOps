package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

func monitorTestClient(t *testing.T, handler http.HandlerFunc) *kubernetes.Clientset {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client, err := kubernetes.NewForConfig(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestHistoryQueriesPreserveZeroWhenAnotherMetricFails(t *testing.T) {
	client := monitorTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query().Get("query")
		if !strings.Contains(query, `cluster="prod"`) {
			t.Errorf("unscoped transport query: %s", query)
		}
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(query, "container_memory") {
			w.WriteHeader(403)
			fmt.Fprint(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","code":403}`)
			return
		}
		fmt.Fprint(w, `{"status":"success","data":{"resultType":"matrix","result":[{"metric":{},"values":[[100,"0"],[160,"125"]]}]}}`)
	})
	candidate := prometheusServiceCandidate{Scope: "shared", ClusterLabel: "cluster", ClusterValue: "prod", Namespace: "monitoring", Service: "prometheus", Port: 9090}
	results := queryHistoryMetrics(context.Background(), client, candidate, map[string]string{"cpu": "sum(container_cpu_usage_seconds_total)", "memory": "sum(container_memory_working_set_bytes)"}, time.Unix(100, 0), time.Unix(200, 0), 60)
	status, metrics := historyResultStatus(results)
	if status != "partial" || metrics["memory"].ReasonCode != "PROMETHEUS_FORBIDDEN" || metrics["cpu"].Status != "ready" {
		t.Fatalf("unexpected statuses: %s %+v", status, metrics)
	}
	if value, ok := results["cpu"].Values[100]; !ok || value != 0 {
		t.Fatalf("valid zero lost: %+v", results["cpu"])
	}
}

func TestHistoryMultipleSeriesCannotSilentlyOverwrite(t *testing.T) {
	client := monitorTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"status":"success","data":{"resultType":"matrix","result":[{"metric":{"replica":"a"},"values":[[100,"1"]]},{"metric":{"replica":"b"},"values":[[100,"2"]]}]}}`)
	})
	_, err := prometheusRangeQuery(context.Background(), client, prometheusServiceCandidate{Scope: "dedicated", Namespace: "m", Service: "p", Port: 9090}, "up", time.Unix(100, 0), time.Unix(200, 0), 60)
	if err == nil || historyErrorStatus(err).ReasonCode != "PROMETHEUS_MULTIPLE_SERIES" {
		t.Fatalf("multiple series accepted: %v", err)
	}
}

func TestHistoryNoDataIsDistinctFromScopeError(t *testing.T) {
	client := monitorTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"status":"success","data":{"resultType":"matrix","result":[]}}`)
	})
	queries := map[string]string{"cpu": "up"}
	for _, scope := range []string{"dedicated", ""} {
		result := queryHistoryMetrics(context.Background(), client, prometheusServiceCandidate{Scope: scope, Namespace: "m", Service: "p", Port: 9090}, queries, time.Unix(100, 0), time.Unix(200, 0), 60)
		status, metrics := historyResultStatus(result)
		if scope == "dedicated" && status != "no_data" {
			t.Fatalf("no data: %s", status)
		}
		if scope == "" && (status != "error" || metrics["cpu"].ReasonCode != "PROMETHEUS_SCOPE_UNCONFIRMED") {
			t.Fatalf("scope error: %s %+v", status, metrics)
		}
	}
}

func TestPrometheusProbeKeepsCPUAndMemoryIndependent(t *testing.T) {
	client := monitorTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query().Get("query")
		if !strings.Contains(query, `cluster="prod"`) {
			t.Errorf("unscoped probe: %s", query)
		}
		value := "0"
		if strings.Contains(query, "container_cpu_usage_seconds_total") || strings.Contains(query, "node_cpu_seconds_total") || strings.Contains(query, "node_memory_MemAvailable_bytes") {
			value = "1"
		}
		fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{},"value":[100,%q]}]}}`, value)
	})
	status := prometheusCandidateStatus{}
	status.probeCoreMetrics(context.Background(), client, prometheusServiceCandidate{Scope: "shared", ClusterLabel: "cluster", ClusterValue: "prod", Namespace: "m", Service: "p", Port: 9090})
	if !status.Capabilities.PodCPU || status.Capabilities.PodMemory || status.Capabilities.PodMetrics || !status.Capabilities.NodeCPU || status.Capabilities.NodeMemory || status.Capabilities.ReplicaHistory {
		t.Fatalf("misleading capabilities: %+v", status.Capabilities)
	}
}
