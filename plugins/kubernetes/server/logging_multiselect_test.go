package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"

	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

func TestLoggingMultiSelectionValidation(t *testing.T) {
	base := loggingContextQueryRequest{Scope: "pod", Namespace: "apps", Pods: []string{"b", "a", "a"}}
	selected, err := normalizeLoggingResourceSelection(base)
	if err != nil || !reflect.DeepEqual(selected.Pods, []string{"a", "b"}) {
		t.Fatalf("%+v %v", selected, err)
	}
	for _, tc := range []struct {
		name   string
		change func(*loggingContextQueryRequest)
	}{
		{"empty", func(r *loggingContextQueryRequest) { r.Pods = []string{} }},
		{"empty member", func(r *loggingContextQueryRequest) { r.Pods = []string{"a", ""} }},
		{"injection", func(r *loggingContextQueryRequest) { r.Pods = []string{`a|.*`} }},
		{"conflict", func(r *loggingContextQueryRequest) { r.Pod = "a" }},
		{"cross pod containers", func(r *loggingContextQueryRequest) { r.Container = "app" }},
		{"missing containers", func(r *loggingContextQueryRequest) { r.Scope = "CONTAINER"; r.Pods = []string{"a"} }},
		{"too many pods", func(r *loggingContextQueryRequest) {
			r.Pods = nil
			for i := 0; i < 51; i++ {
				r.Pods = append(r.Pods, fmt.Sprintf("pod-%d", i))
			}
		}},
		{"too many workloads", func(r *loggingContextQueryRequest) {
			r.Scope = "workload"
			r.WorkloadKind = "Deployment"
			for i := 0; i < 21; i++ {
				r.WorkloadNames = append(r.WorkloadNames, fmt.Sprintf("app-%d", i))
			}
		}},
		{"too many containers", func(r *loggingContextQueryRequest) {
			r.Scope = "container"
			r.Pods = []string{"a"}
			for i := 0; i < 21; i++ {
				r.Containers = append(r.Containers, fmt.Sprintf("app-%d", i))
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := base
			tc.change(&req)
			if _, err := normalizeLoggingResourceSelection(req); err == nil {
				t.Fatal("invalid selection accepted")
			}
		})
	}
	base.Pods = []string{"a", "a"}
	base.Pod = "a"
	base.Container = "app"
	if _, err := normalizeLoggingResourceSelection(base); err != nil {
		t.Fatal("matching legacy scalar should remain valid", err)
	}
}

func TestLoggingMultiSelectionPlansAuthorizeEveryResource(t *testing.T) {
	var calls []string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		name := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		if name == "forbidden" {
			w.WriteHeader(403)
			fmt.Fprint(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","code":403}`)
			return
		}
		if strings.Contains(r.URL.Path, "/deployments/") {
			fmt.Fprintf(w, `{"kind":"Deployment","apiVersion":"apps/v1","metadata":{"name":%q},"spec":{"selector":{"matchLabels":{"app":%q}}}}`, name, name)
			return
		}
		if name == "pods" {
			fmt.Fprint(w, `{"kind":"PodList","apiVersion":"v1","items":[{"metadata":{"name":"shared"}},{"metadata":{"name":"replica"}}]}`)
			return
		}
		fmt.Fprintf(w, `{"kind":"Pod","apiVersion":"v1","metadata":{"name":%q},"spec":{"containers":[{"name":"app"},{"name":"sidecar"}]}}`, name)
	}))
	defer api.Close()
	client, err := kubernetes.NewForConfig(&rest.Config{Host: api.URL})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.WithValue(context.Background(), loggingAccessContextKey{}, &loggingAccessScope{AllNamespaces: true, actor: client})
	cfg := defaultLoggingConfig()
	cfg.LabelCompatibility = map[string]bool{"namespace": true, "pod": true, "container": true, "workload": true, "workload_kind": true}
	cfg.DataScope = loggingDataScope{Mode: "shared", ClusterLabel: "cluster", ClusterValue: "cluster-a"}
	build := func(req loggingContextQueryRequest) (loggingQueryPlan, error) {
		calls = nil
		return (&AddonHandler{}).buildLoggingContextQuery(ctx, client, cfg, req)
	}
	req := loggingContextQueryRequest{Scope: "pod", Namespace: "apps", Pods: []string{"b", "a.v1", "b"}, Keyword: "timeout"}
	plan, err := build(req)
	if err != nil || plan.LogQL != `{cluster="cluster-a",namespace="apps",pod=~"^(?:a\\.v1|b)$"} |= "timeout"` || len(calls) != 2 || plan.UsedFallback {
		t.Fatalf("plan=%+v err=%v calls=%v", plan, err, calls)
	}
	req.Pods = []string{"a.v1", "b"}
	same, err := build(req)
	if err != nil || same.LogQL != plan.LogQL {
		t.Fatal("selection order changed cursor fingerprint", same, err)
	}
	req.Pods = []string{"a", "forbidden"}
	_, err = build(req)
	if !k8serrors.IsForbidden(err) || len(calls) != 2 {
		t.Fatalf("partially authorized request: %v %v", calls, err)
	}
	req = loggingContextQueryRequest{Scope: "container", Namespace: "apps", Pods: []string{"a"}, Containers: []string{"sidecar", "app"}}
	plan, err = build(req)
	if err != nil || !strings.Contains(plan.LogQL, `container=~"^(?:app|sidecar)$"`) {
		t.Fatalf("%+v %v", plan, err)
	}
	req.Containers = []string{"app", "missing"}
	if _, err = build(req); err == nil {
		t.Fatal("missing selected container accepted")
	}
	req = loggingContextQueryRequest{Scope: "workload", Namespace: "apps", WorkloadKind: "Deployment", WorkloadNames: []string{"b", "a"}}
	plan, err = build(req)
	if err != nil || !strings.Contains(plan.LogQL, `workload=~"^(?:a|b)$"`) || len(calls) != 2 {
		t.Fatalf("%+v %v calls %v", plan, err, calls)
	}
	cfg.LabelCompatibility["workload"] = false
	cfg.QueryLimits.MaxPods = 2
	plan, err = build(req)
	if err != nil || !strings.Contains(plan.LogQL, `pod=~"^(?:replica|shared)$"`) || !plan.UsedFallback || len(calls) != 4 {
		t.Fatalf("fallback union: %+v %v %v", plan, err, calls)
	}
	cfg.QueryLimits.MaxPods = 1
	if _, err = build(req); err == nil {
		t.Fatal("aggregate fallback limit ignored")
	}
}

func TestLoggingMultiSelectionHistoryRoundTrip(t *testing.T) {
	req := loggingContextQueryRequest{Scope: "pod", Namespace: "apps", Pods: []string{"b", "a"}, Cursor: "secret-cursor", Keywords: []string{"timeout"}}
	var request map[string]any
	if err := json.Unmarshal([]byte(sanitizeLoggingAuditRequest(req)), &request); err != nil {
		t.Fatal(err)
	}
	restored := normalizeSavedLoggingContext(loggingContextFromMap(map[string]any{"context": request}))
	if restored.Cursor != "" || !reflect.DeepEqual(restored.Pods, []string{"a", "b"}) || !reflect.DeepEqual(restored.Keywords, req.Keywords) {
		t.Fatalf("round trip lost filters: %+v", restored)
	}
}

func TestLoggingMultiSelectionSavedAndOwnedSharePersistence(t *testing.T) {
	db, mock, closeDB := newLoggingHistoryMockDatabase(t)
	defer closeDB()
	original := loggingContextQueryRequest{Scope: "container", Namespace: "apps", Pods: []string{"api"}, Containers: []string{"sidecar", "app"}, Keywords: []string{"private-query-text"}}
	mock.ExpectQuery("SELECT .*k8s_logging_query_records.*operator_id.*query_id.*raw_log_ql.*namespace IN").
		WillReturnRows(sqlmock.NewRows([]string{"query_id", "request_json", "query_hash"}).AddRow("query-original", mustJSON(original), "query-hash"))
	expectLoggingSavedConfig(mock, defaultLoggingConfig())
	expectLoggingRecordInsert(mock)
	persisted := captureLoggingRecord(t, db)
	c, w := loggingScopedRequest("POST", "/", mustJSON(loggingSavedQueryRequest{Name: "containers", QueryID: "query-original"}), &loggingAccessScope{Namespaces: []string{"apps"}})
	h := &AddonHandler{db: db}
	h.SaveLoggingQuery(c)
	if w.Code != http.StatusOK {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	item := loggingSavedQueryFromRecord(*persisted)
	if !reflect.DeepEqual(item.Context.Pods, []string{"api"}) || !reflect.DeepEqual(item.Context.Containers, []string{"app", "sidecar"}) {
		t.Fatalf("lost selection: %+v", item)
	}
	mock.ExpectQuery("SELECT .*k8s_logging_query_records.*cluster_id.*operator_id.*shared.*share_id IS NOT NULL.*share_expire >.*raw_log_ql.*namespace IN.*ORDER BY share_expire DESC").
		WillReturnRows(sqlmock.NewRows([]string{"query_id", "share_id", "share_expire", "scope", "namespace", "request_json", "created_at"}).AddRow("query-1", "shared-query", time.Now().Add(time.Hour), "container", "apps", sanitizeLoggingAuditRequest(original), time.Now()))
	c, w = loggingScopedRequest("GET", "/", "", &loggingAccessScope{Namespaces: []string{"apps"}})
	h.ListLoggingShares(c)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"containers":["sidecar","app"]`) || strings.Contains(w.Body.String(), "private-query-text") {
		t.Fatalf("share summary: %d %s", w.Code, w.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
