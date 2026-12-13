package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/common/model"
)

func TestTracingAPMMetricRulesAndMissingObservations(t *testing.T) {
	a := &apmObservation{}
	add := func(stat, outcome, le string, v float64) {
		a.add(model.Metric{"apm_stat": model.LabelValue(stat), "outcome": model.LabelValue(outcome), "le": model.LabelValue(le)}, v)
	}
	for _, test := range []struct {
		outcome                 string
		count, sum, b500, b2000 float64
	}{
		{"ok", 95, 10000, 80, 90}, {"error", 5, 100, 5, 5},
	} {
		add("count", test.outcome, "", test.count)
		add("sum", "", "", test.sum)
		add("bucket", test.outcome, "500", test.b500)
		add("bucket", test.outcome, "2000", test.b2000)
		add("bucket", test.outcome, "+Inf", test.count)
	}
	row := a.row(apmEntity{Name: "sample"}, time.Minute)
	if *row.RPM != 100 || *row.FailedRequests != 5 || *row.ErrorRate != 5 || *row.SuccessRate != 95 || *row.AvgMs != 101 || *row.Apdex != .85 || *row.P95Ms != 2000 {
		t.Fatalf("unexpected metrics %#v", row)
	}
	fractional := (&apmObservation{count: 165.5581395252838, sawCount: true}).row(apmEntity{}, time.Minute)
	if *fractional.SuccessRate != 100 {
		t.Fatalf("successful fractional counter increase returned %v%%", *fractional.SuccessRate)
	}
	empty := (&apmObservation{}).row(apmEntity{}, time.Minute)
	if empty.RPM != nil || empty.Apdex != nil || empty.FailedRequests != nil {
		t.Fatalf("missing samples reported as observed")
	}
	zero := (&apmObservation{sawCount: true}).row(apmEntity{}, time.Minute)
	if zero.RPM == nil || *zero.RPM != 0 || zero.AvgMs != nil || zero.ErrorRate != nil || *zero.FailedRequests != 0 {
		t.Fatalf("idle service incorrectly averaged")
	}
}

func TestTracingAPMFailureRankIncludesRareEndpointAndSupportsExactTrend(t *testing.T) {
	const endpoint = "GET /incidents/{incident_id}/dispatch-strength"
	start := time.Now().Add(-time.Hour).Truncate(time.Minute)
	end := start.Add(time.Minute)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.FormValue("query")
		w.Header().Set("Content-Type", "application/json")
		match := fmt.Sprintf(`,endpoint=%q}`, endpoint)
		if strings.Contains(query, `"apm_stat", "coverage"`) {
			fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"apm_stat":"coverage"},"value":[%d,"1"]},{"metric":{"apm_stat":"last"},"value":[%d,"%d"]}]}}`, end.Unix(), end.Unix(), end.Unix())
			return
		}
		if !strings.Contains(query, `scope="endpoint",cluster_uid="cluster-a",namespace="apps",service="report",service_group="reports"`) {
			t.Errorf("unexpected scope in %s", query)
		}
		metrics := []map[string]any{}
		push := func(name, outcome, count string) {
			row := map[string]any{"metric": map[string]string{"service": "report", "service_group": "reports", "endpoint": name, "outcome": outcome, "apm_stat": "count"}}
			if r.URL.Path == "/api/v1/query_range" {
				row["values"] = [][]any{{end.Unix(), count}}
			} else {
				row["value"] = []any{end.Unix(), count}
			}
			metrics = append(metrics, row)
		}
		push(endpoint, "error", "1")
		typ := "vector"
		if r.URL.Path == "/api/v1/query_range" {
			typ = "matrix"
			if !strings.Contains(query, match) {
				t.Error("trend query did not select the exact endpoint")
			}
		} else if !strings.Contains(query, match) {
			for i := 0; i < 22; i++ {
				push(fmt.Sprintf("GET /frequent-%02d", i), "ok", "200")
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": typ, "result": metrics}})
	}))
	defer upstream.Close()
	t.Setenv("OPSHUB_MONITORING_PROMETHEUS_BASE_URL", upstream.URL)
	h, _ := tracingReadonlyFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected Kubernetes request") })
	params := url.Values{"namespace": {"apps"}, "start": {start.Format(time.RFC3339Nano)}, "end": {end.Format(time.RFC3339Nano)}, "serviceName": {"report"}, "serviceNamespace": {"reports"}}
	for _, tc := range []struct {
		parameter string
		value     string
		contains  string
	}{
		{"sort", "failedRequests", `"items":[{"name":"` + endpoint + `"`},
		{"page", "2", `"items":[{"name":"GET /frequent-20"`},
		{"search", "dispatch-strength", `"total":1`},
		{"entity", endpoint, `"trends":[{"time":"`},
	} {
		values, _ := url.ParseQuery(params.Encode())
		values.Set(tc.parameter, tc.value)
		c, w := loggingScopedRequest("GET", "/?"+values.Encode(), "", &loggingAccessScope{Namespaces: []string{"apps"}})
		h.getTracingAPM(c, "endpoints")
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), tc.contains) {
			t.Fatalf("%s: %d %.300s", tc.parameter, w.Code, w.Body.String())
		}
		if tc.parameter == "entity" && strings.Count(w.Body.String(), `"failedRequests":1`) != 2 {
			t.Fatalf("summary and trend lost the rare failure: %s", w.Body.String())
		}
	}
}

func TestTracingAPMNamespaceAndFixedTemplates(t *testing.T) {
	c, w := loggingScopedRequest("GET", "/?namespace=other&start=2026-10-01T01:00:00Z&end=2026-10-01T02:00:00Z", "", &loggingAccessScope{Namespaces: []string{"apps"}})
	(&AddonHandler{}).getTracingAPM(c, "services")
	if w.Code != 403 || !strings.Contains(w.Body.String(), "SCOPE_DENIED") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	params := url.Values{"namespace": {"apps"}, "start": {"2026-10-01T01:00:00Z"}, "end": {"2026-10-01T02:00:00Z"}, "serviceName": {`foo"} or up{`}}
	q, err := parseAPMQuery(params.Encode(), "endpoints", time.Date(2026, 10, 2, 1, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	q.clusterUID = "trusted"
	expr := q.expression(time.Hour)
	if !strings.Contains(expr, `scope="endpoint",cluster_uid="trusted",namespace="apps",service="foo\"} or up{"`) ||
		!strings.Contains(expr, `up{job="opshub_apm_spans",apm_cluster_uid="trusted",apm_namespace="apps",apm_service="foo\"} or up{"}`) {
		t.Fatalf("missing exact label scoping: %s", expr)
	}
	params.Add("clusterUID", "untrusted")
	if _, err := parseAPMQuery(params.Encode(), "endpoints", time.Now()); err == nil {
		t.Fatal("accepted client identity override")
	}
}

func TestTracingAPMInstanceOverviewRanksFullSetWithOneQuery(t *testing.T) {
	start := time.Now().Add(-time.Hour).Truncate(time.Minute)
	end := start.Add(time.Minute)
	var metricQueries atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.FormValue("query")
		if strings.Contains(query, `"apm_stat", "coverage"`) {
			fmt.Fprint(w, `{"status":"success","data":{"resultType":"vector","result":[]}}`)
			return
		}
		metricQueries.Add(1)
		if r.URL.Path != "/api/v1/query" || !strings.Contains(query, `scope="instance",cluster_uid="cluster-a",namespace="apps",service="report",service_group="reports"`) {
			t.Errorf("unexpected instance query: %s %s", r.URL.Path, query)
		}
		var samples []map[string]any
		add := func(name, stat, outcome string, value int) {
			samples = append(samples, map[string]any{
				"metric": map[string]string{"service": "report", "service_group": "reports", "service_instance": name, "outcome": outcome, "apm_stat": stat},
				"value":  []any{end.Unix(), fmt.Sprint(value)},
			})
		}
		for i := 0; i < 11; i++ {
			name := fmt.Sprintf("busy-%02d", i)
			add(name, "count", "ok", 30-i)
			add(name, "sum", "", 30-i)
		}
		add("low-volume", "count", "error", 1)
		add("low-volume", "sum", "", 1200)
		add("idle", "count", "ok", 0)
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": "vector", "result": samples}})
	}))
	defer upstream.Close()
	t.Setenv("OPSHUB_MONITORING_PROMETHEUS_BASE_URL", upstream.URL)
	h, _ := tracingReadonlyFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected Kubernetes request") })
	params := url.Values{"namespace": {"apps"}, "start": {start.Format(time.RFC3339Nano)}, "end": {end.Format(time.RFC3339Nano)}, "serviceName": {"report"}, "serviceNamespace": {"reports"}}
	c, w := loggingScopedRequest("GET", "/?"+params.Encode(), "", &loggingAccessScope{Namespaces: []string{"apps"}})
	h.getTracingAPM(c, "instance-rankings")
	var response struct {
		Data struct {
			Total    int                 `json:"total"`
			Rankings map[string][]apmRow `json:"rankings"`
		} `json:"data"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &response) != nil || response.Data.Total != 12 || metricQueries.Load() != 1 {
		t.Fatalf("overview did not reuse the observed set: %d %s", w.Code, w.Body)
	}
	for key, first := range map[string]string{"rpm": "busy-00", "avgMs": "low-volume", "successRate": "low-volume"} {
		ranking := response.Data.Rankings[key]
		if len(ranking) != 10 || ranking[0].Name != first {
			t.Fatalf("%s did not rank the entire set: %+v", key, ranking)
		}
	}
}

func TestTracingAPMServiceDetailPrometheusQueries(t *testing.T) {
	start := time.Now().Add(-3 * time.Hour).Truncate(time.Minute).UTC()
	end := start.Add(time.Hour)
	stepStart := start.Add(time.Minute).Unix()
	lastScrape := end.Add(-6237 * time.Millisecond)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("unexpected method %s", r.Method)
		}
		query := r.FormValue("query")
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(query, `"apm_stat", "coverage"`) {
			if !strings.Contains(query, `apm_cluster_uid="cluster-a",apm_namespace="apps",apm_service="svc"`) {
				t.Errorf("unscoped health: %s", query)
			}
			target := `up{job="opshub_apm_spans",apm_cluster_uid="cluster-a",apm_namespace="apps",apm_service="svc"}`
			if !strings.Contains(query, "max(timestamp("+target+") and ("+target+" == 1))") {
				t.Errorf("last observed time must be derived before filtering: %s", query)
			}
			fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"apm_stat":"coverage"},"value":[%d,"1"]},{"metric":{"apm_stat":"last"},"value":[%d,"%.3f"]}]}}`, end.Unix(), end.Unix(), float64(lastScrape.UnixMilli())/1000)
			return
		}
		if !strings.Contains(query, `scope="service",cluster_uid="cluster-a",namespace="apps",service="svc",service_group=""`) {
			t.Errorf("unscoped metrics: %s", query)
		}
		if r.URL.Path == "/api/v1/query_range" {
			fmt.Fprintf(w, `{"status":"success","data":{"resultType":"matrix","result":[{"metric":{"service":"svc","outcome":"ok","apm_stat":"count"},"values":[[%d,"10"]]}]}}`, stepStart)
			return
		}
		fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"service":"svc","outcome":"ok","apm_stat":"count"},"value":[%d,"600"]}]}}`, end.Unix())
	}))
	defer up.Close()
	t.Setenv("OPSHUB_MONITORING_PROMETHEUS_BASE_URL", up.URL)
	h, _ := tracingReadonlyFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected Kubernetes request") })
	params := url.Values{"namespace": {"apps"}, "start": {start.Format(time.RFC3339Nano)}, "end": {end.Format(time.RFC3339Nano)}, "serviceName": {"svc"}}
	c, w := loggingScopedRequest("GET", "/?"+params.Encode(), "", &loggingAccessScope{Namespaces: []string{"apps"}})
	h.getTracingAPM(c, "service")
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, `"coverage":"observed"`) || !strings.Contains(body, `"lastObservedAt":"`+lastScrape.Format(time.RFC3339Nano)+`"`) || !strings.Contains(body, `"requests":600,"rpm":10`) || !strings.Contains(body, `"requests":10,"rpm":10`) || !strings.Contains(body, `"requests":null`) {
		t.Fatalf("unexpected response: %d %.1400s", w.Code, body)
	}
}

func TestTracingAPMFirstObservationPromQL(t *testing.T) {
	promtool, err := exec.LookPath("promtool")
	if err != nil {
		t.Skip("promtool is required to exercise the generated PromQL")
	}
	const target = `job="opshub_apm_spans",instance="collector",apm_cluster_uid="cluster-a",apm_namespace="apps",apm_service="report"`
	const service = `service="report",service_group="apps"`
	var input []map[string]string
	add := func(series, values string) {
		input = append(input, map[string]string{"series": series, "values": values})
	}
	metric := func(name, labels, scope string) string {
		return fmt.Sprintf(`%s{%s,%s,cluster_uid="cluster-a",namespace="apps",scope=%q,%s}`, name, target, service, scope, labels)
	}
	add(`up{`+target+`}`, "1x8")
	for scope, entity := range map[string]string{"service": "", "endpoint": `,endpoint="GET /report"`, "instance": `,service_instance="report-pod"`} {
		add(metric("opshub_apm_calls_total", `outcome="ok"`+entity, scope), "5 6 7 8 9 10 11 12 13")
		add(metric("opshub_apm_calls_total", `outcome="error"`+entity, scope), "_ _ _ _ _ 1 1 1 1")
		add(metric("opshub_apm_duration_milliseconds_sum", `outcome="error"`+entity, scope), "_ _ _ _ _ 4 4 4 4")
		if scope != "instance" {
			add(metric("opshub_apm_duration_milliseconds_bucket", `outcome="error",le="10"`+entity, scope), "_ _ _ _ _ 1 1 1 1")
		}
	}
	add(metric("opshub_apm_calls_total", `outcome="error",endpoint="GET /once"`, "endpoint"), "_ _ _ _ _ _ _ _ 1")
	add(metric("opshub_apm_calls_total", `outcome="error",endpoint="GET /from-zero"`, "endpoint"), "_ _ _ _ 0 1 1 1 1")
	add(metric("opshub_apm_calls_total", `outcome="error",endpoint="GET /previous"`, "endpoint"), "37x8")
	add(metric("opshub_apm_calls_total", `outcome="error",endpoint="GET /reset"`, "endpoint"), "1 2 3 4 5 1 2 3 4")

	other := strings.ReplaceAll(target, `instance="collector"`, `instance="unobserved"`)
	add(`up{`+other+`}`, "0 0 0 0 0 1 1 1 1")
	add(strings.ReplaceAll(metric("opshub_apm_calls_total", `outcome="error",endpoint="GET /after-gap"`, "endpoint"), target, other), "_ _ _ _ _ 90 90 90 90")

	point := func(stat, labels string, value float64) map[string]any {
		return map[string]any{"labels": fmt.Sprintf(`{%s,apm_stat=%q%s}`, service, stat, labels), "value": value}
	}
	var evaluations []map[string]any
	for view, entity := range map[string]string{"service": "", "endpoints": `,endpoint="GET /report"`, "instances": `,service_instance="report-pod"`} {
		q := apmQuery{view: view, namespace: "apps", clusterUID: "cluster-a", service: "report", serviceGroup: "apps"}
		expected := []map[string]any{
			point("count", `,outcome="ok"`+entity, 4),
			point("count", `,outcome="error"`+entity, 1),
			point("sum", entity, 4),
		}
		if view != "instances" {
			expected = append(expected, point("bucket", `,outcome="error",le="10"`+entity, 1))
		}
		if view == "endpoints" {
			expected = append(expected,
				point("count", `,outcome="error",endpoint="GET /once"`, 1),
				point("count", `,outcome="error",endpoint="GET /from-zero"`, 1),
				point("count", `,outcome="error",endpoint="GET /previous"`, 0),
				point("count", `,outcome="error",endpoint="GET /reset"`, 4),
				point("count", `,outcome="error",endpoint="GET /after-gap"`, 0),
			)
		}
		evaluations = append(evaluations, map[string]any{"expr": q.expression(time.Minute), "eval_time": "2m", "exp_samples": expected})
	}
	fixture, err := json.Marshal(map[string]any{"tests": []map[string]any{{"interval": "15s", "input_series": input, "promql_expr_test": evaluations}}})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "apm.yml")
	if err := os.WriteFile(file, fixture, 0600); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(promtool, "test", "rules", file).CombinedOutput(); err != nil {
		t.Fatalf("promtool: %v\n%s", err, output)
	}
}
