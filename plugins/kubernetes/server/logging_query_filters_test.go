package server

import (
	"context"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	"k8s.io/client-go/dynamic"
	kubeaggregator "k8s.io/kube-aggregator/pkg/client/clientset_generated/clientset"
	metricsv "k8s.io/metrics/pkg/client/clientset/versioned"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

func TestLoggingKeywordFilters(t *testing.T) {
	for _, tc := range []struct {
		name    string
		req     loggingContextQueryRequest
		want    string
		invalid bool
	}{
		{"literal AND", loggingContextQueryRequest{Keywords: []string{"timeout", "request_id=7"}}, `{namespace="apps"} |= "timeout" |= "request_id=7"`, false},
		{"literal OR escapes regex", loggingContextQueryRequest{Keywords: []string{"a.b", "x|y"}, KeywordMatch: "any", IgnoreCase: true}, `{namespace="apps"} |~ "(?i)(?:a\\.b)|(?:x\\|y)"`, false},
		{"exclusions", loggingContextQueryRequest{Keywords: []string{"health", "probe"}, KeywordMode: "exclude", IgnoreCase: true}, `{namespace="apps"} !~ "(?i)health" !~ "(?i)probe"`, false},
		{"legacy escaped quote", loggingContextQueryRequest{Keyword: "a\"b"}, `{namespace="apps"} |= "a\"b"`, false},
		{"invalid RE2", loggingContextQueryRequest{Keywords: []string{"(?=secret)"}, KeywordMode: "regex"}, "", true},
		{"oversized regex", loggingContextQueryRequest{Keyword: strings.Repeat("x", 121), KeywordMode: "regex"}, "", true},
		{"too many terms", loggingContextQueryRequest{Keywords: make([]string, 9)}, "", true},
		{"invalid operator", loggingContextQueryRequest{KeywordMatch: "raw"}, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := appendLoggingFilters(`{namespace="apps"}`, tc.req)
			if (err != nil) != tc.invalid || (!tc.invalid && got != tc.want) {
				t.Fatalf("got %q, err %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestLoggingHistoricalPodAndLabelAliases(t *testing.T) {
	var calls []string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/namespaces/apps/pods/old-pod" {
			w.WriteHeader(404)
			fmt.Fprint(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","code":404}`)
			return
		}
		fmt.Fprint(w, `{"kind":"PodList","apiVersion":"v1","items":[]}`)
	}))
	defer api.Close()
	client, err := kubernetes.NewForConfig(&rest.Config{Host: api.URL})
	if err != nil {
		t.Fatal(err)
	}
	cfg := defaultLoggingConfig()
	cfg.LabelCompatibility = map[string]bool{"namespace": true, "pod": true, "container": true}
	cfg.LabelMapping = discoverLoggingLabelMapping([]string{"namespace_name", "pod_name", "container_name"})
	plan, err := (&AddonHandler{}).buildLoggingContextQuery(context.WithValue(context.Background(), loggingAccessContextKey{}, &loggingAccessScope{AllNamespaces: true, actor: client}), client, cfg, loggingContextQueryRequest{Scope: "container", Namespace: "apps", Pod: "old-pod", Container: "app", Keywords: []string{"timeout"}})
	if err != nil {
		t.Fatal(err)
	}
	if plan.LogQL != `{container_name="app",namespace_name="apps",pod_name="old-pod"} |= "timeout"` {
		t.Fatal(plan.LogQL)
	}
	if len(plan.Warnings) == 0 || len(calls) != 2 {
		t.Fatalf("expected historical warning and namespace check: %+v %v", plan, calls)
	}
	for _, call := range calls {
		if !strings.HasPrefix(call, "GET ") {
			t.Fatal(call)
		}
	}
	if discoverLoggingLabelMapping([]string{"namespace", "namespace_name"})["namespace"] != "namespace" {
		t.Fatal("canonical label must take precedence")
	}
}

func TestLoggingLineIdentityIncludesStreamLabels(t *testing.T) {
	line := loggingLogLine{UnixNano: "1", Namespace: "apps", Pod: "api", Container: "app", Message: "same", Labels: map[string]string{"stream": "stdout"}}
	first := loggingLineKey(line)
	line.Labels = map[string]string{"stream": "stderr"}
	if first == loggingLineKey(line) {
		t.Fatal("distinct Loki streams must not be deduplicated")
	}
}

type loggingTestObserver struct {
	executor service.CapabilityReadOnlyExecutor
}

func (observer loggingTestObserver) ResolveCapabilityReadOnlyExecutor(context.Context, uint64) (service.CapabilityReadOnlyExecutor, error) {
	return observer.executor, nil
}

func TestLoggingResourcesAndRangeUseReadOnlyClusterConnection(t *testing.T) {
	var paths []string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/namespaces/kube-system":
			fmt.Fprint(w, `{"apiVersion":"v1","kind":"Namespace","metadata":{"name":"kube-system","uid":"cluster-test"}}`)
		case "/apis/apps/v1/namespaces/apps/deployments":
			if r.URL.Query().Get("limit") != "500" {
				t.Errorf("unbounded resource list")
			}
			fmt.Fprint(w, `{"items":[{"metadata":{"name":"checkout"}},{"metadata":{"name":"api"}}]}`)
		case "/api/v1/namespaces/ids-monitoring/services/loki:3100/proxy/loki/api/v1/query_range":
			if r.URL.Query().Get("query") != `{namespace="apps"} |= "timeout"` || r.URL.Query().Get("limit") != "11" {
				t.Errorf("incorrect bounded query: %s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `{"status":"success","data":{"result":[{"stream":{"namespace_name":"apps","pod_name":"api-1"},"values":[["1788573570000000000","timeout"]]}]}}`)
		default:
			t.Errorf("unexpected API path: %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer api.Close()
	config := &rest.Config{Host: api.URL}
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	dynamicClient, err := dynamic.NewForConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	h := &AddonHandler{capabilityObserver: loggingTestObserver{service.CapabilityReadOnlyExecutor{
		ClusterUID: "cluster-test", Executor: capability.ExecutorIdentity{Ref: "readonly-test", CredentialVersion: "v1"},
		Kubernetes: client, APIRegistration: &kubeaggregator.Clientset{}, Metrics: &metricsv.Clientset{}, Dynamic: dynamicClient,
	}}}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Params = gin.Params{{Key: "id", Value: "20"}}
	c.Request = httptest.NewRequest("GET", "/?resource=workload&namespace=apps&kind=Deployment", nil)
	c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), loggingAccessContextKey{}, &loggingAccessScope{AllNamespaces: true, actor: client}))
	h.GetLoggingResources(c)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"items":["api","checkout"]`) {
		t.Fatalf("resources: %d %s", w.Code, w.Body.String())
	}
	cfg := defaultLoggingConfig()
	cfg.Endpoint = loggingEndpointConfig{Type: loggingEndpointClusterService, Namespace: "ids-monitoring", ServiceName: "loki", ServicePort: 3100, Scheme: "http"}
	cfg.LabelMapping = discoverLoggingLabelMapping([]string{"namespace_name", "pod_name"})
	end := time.Date(2026, 9, 5, 2, 0, 0, 0, time.UTC)
	result, err := h.executeLoggingRangeQuery(context.Background(), 20, 77, cfg, `{namespace="apps"} |= "timeout"`, end.Add(-time.Minute), end, 10, "forward", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Lines) != 1 || result.Lines[0].Namespace != "apps" || result.Lines[0].Pod != "api-1" {
		t.Fatalf("aliases not normalized: %+v", result.Lines)
	}
	for _, path := range paths {
		if !strings.HasPrefix(path, "GET ") {
			t.Fatalf("unexpected mutation: %s", path)
		}
	}

	for _, query := range []string{"resource=secret&namespace=apps", "resource=pod&namespace=../secrets", "resource=workload&namespace=apps&kind=Secret"} {
		before := len(paths)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Params = gin.Params{{Key: "id", Value: "20"}}
		c.Request = httptest.NewRequest("GET", "/?"+query, nil)
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), loggingAccessContextKey{}, &loggingAccessScope{AllNamespaces: true, actor: client}))
		h.GetLoggingResources(c)
		if w.Code != 400 || len(paths) != before {
			t.Fatalf("invalid selector reached observer: %s, %d", query, w.Code)
		}
	}
}
