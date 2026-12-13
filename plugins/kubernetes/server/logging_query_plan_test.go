package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

func TestLoggingContextKeywordsPrecedeLevelParsing(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/namespaces/apps/pods" {
			t.Errorf("unexpected resource access: %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"apiVersion":"v1","kind":"PodList","items":[]}`)
	}))
	defer api.Close()
	client, err := kubernetes.NewForConfig(&rest.Config{Host: api.URL})
	if err != nil {
		t.Fatal(err)
	}
	cfg := defaultLoggingConfig()
	cfg.LabelCompatibility = map[string]bool{"namespace": true}
	cfg.DataScope = loggingDataScope{Mode: "shared", ClusterLabel: "cluster", ClusterValue: "one"}
	ctx := context.WithValue(context.Background(), loggingAccessContextKey{}, &loggingAccessScope{Namespaces: []string{"apps"}, actor: client})
	for _, tc := range []struct {
		name string
		req  loggingContextQueryRequest
		want string
	}{
		{"contains", loggingContextQueryRequest{Keywords: []string{"longestWaitingSeconds"}}, ` |= "longestWaitingSeconds"`},
		{"all", loggingContextQueryRequest{Keywords: []string{"timeout", "request_id=7"}}, ` |= "timeout" |= "request_id=7"`},
		{"any", loggingContextQueryRequest{Keywords: []string{"a.b", "x|y"}, KeywordMatch: "any", IgnoreCase: true}, ` |~ "(?i)(?:a\\.b)|(?:x\\|y)"`},
		{"exclude", loggingContextQueryRequest{Keywords: []string{"health", "probe"}, KeywordMode: "exclude"}, ` != "health" != "probe"`},
		{"regex", loggingContextQueryRequest{Keywords: []string{"error.*timeout"}, KeywordMode: "regex"}, ` |~ "error.*timeout"`},
		{"legacy", loggingContextQueryRequest{Keyword: "a\"b"}, ` |= "a\"b"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.req.Scope, tc.req.Namespace, tc.req.Level = "namespace", "apps", "info"
			plan, err := (&AddonHandler{}).buildLoggingContextQuery(ctx, client, cfg, tc.req)
			if err != nil {
				t.Fatal(err)
			}
			// Namespace and cluster isolation stay in the selector, followed by
			// selective line filters before any per-line level parsing/formatting.
			prefix := `{cluster="one",namespace="apps"}` + tc.want + ` | label_format `
			if !strings.HasPrefix(plan.LogQL, prefix) || !strings.Contains(plan.LogQL, ` | regexp `) || len(plan.Warnings) == 0 {
				t.Fatalf("keyword must filter before level parsing without losing scope: %s", plan.LogQL)
			}
		})
	}
}

func TestLoggingIndexedLevelKeepsSelectorBeforeKeywords(t *testing.T) {
	cfg := defaultLoggingConfig()
	cfg.LabelCompatibility = map[string]bool{"level": true}
	cfg.LabelMapping = map[string]string{"level": "severity_text"}
	query, warnings, err := buildLoggingLogQL(map[string]string{"namespace": "apps"}, cfg, "info", "longestWaitingSeconds", "contains")
	if err != nil {
		t.Fatal(err)
	}
	if query != `{namespace="apps",severity_text=~"(?i)^info$"} |= "longestWaitingSeconds"` || len(warnings) != 0 {
		t.Fatalf("indexed level must remain in the stream selector: %s, warnings=%v", query, warnings)
	}
}
