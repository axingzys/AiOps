package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

func TestLoggingDataScopeRequiresExplicitConfirmationForDelegation(t *testing.T) {
	cfg := defaultLoggingConfig()
	namespaceContext := context.WithValue(context.Background(), loggingAccessContextKey{}, &loggingAccessScope{Namespaces: []string{"apps"}})
	clusterContext := context.WithValue(context.Background(), loggingAccessContextKey{}, &loggingAccessScope{AllNamespaces: true})
	if err := checkLoggingDataScope(namespaceContext, cfg); !errors.Is(err, errLoggingDataScopeUnconfirmed) {
		t.Fatalf("old binding unexpectedly delegated: %v", err)
	}
	if err := checkLoggingDataScope(clusterContext, cfg); err != nil {
		t.Fatalf("old cluster access regressed: %v", err)
	}
	cfg.DataScope.Mode = "dedicated"
	if err := checkLoggingDataScope(namespaceContext, cfg); err != nil {
		t.Fatal(err)
	}
}

func TestLoggingDataScopeRejectsInvalidOrCollidingClusterLabels(t *testing.T) {
	for _, scope := range []loggingDataScope{
		{}, {Mode: "other"}, {Mode: "dedicated", ClusterLabel: "cluster"},
		{Mode: "shared"}, {Mode: "shared", ClusterLabel: "cluster", ClusterValue: ""},
		{Mode: "shared", ClusterLabel: `cluster" or namespace!="`, ClusterValue: "c1"},
		{Mode: "shared", ClusterLabel: "namespace", ClusterValue: "c1"},
		{Mode: "shared", ClusterLabel: "namespace_name", ClusterValue: "c1"},
		{Mode: "shared", ClusterLabel: "cluster", ClusterValue: "c1\n"},
	} {
		if err := validateLoggingDataScope(scope, map[string]string{"namespace": "namespace_name"}, false); err == nil {
			t.Fatalf("invalid scope accepted: %+v", scope)
		}
	}
}

func TestSharedLoggingQueryAlwaysIncludesFixedClusterMatcher(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/api/v1/namespaces/apps/pods" {
			t.Errorf("unexpected actor request %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"kind":"PodList","apiVersion":"v1","items":[]}`)
	}))
	defer api.Close()
	client, err := kubernetes.NewForConfig(&rest.Config{Host: api.URL})
	if err != nil {
		t.Fatal(err)
	}
	cfg := defaultLoggingConfig()
	cfg.DataScope = loggingDataScope{Mode: "shared", ClusterLabel: "cluster_id", ClusterValue: "k8s-20"}
	cfg.LabelCompatibility = map[string]bool{"namespace": true}
	cfg.LabelMapping = map[string]string{"namespace": "namespace_name"}
	ctx := context.WithValue(context.Background(), loggingAccessContextKey{}, &loggingAccessScope{Namespaces: []string{"apps"}, actor: client})
	for _, keyword := range []string{"timeout", `"} or {cluster_id="other"`} {
		plan, err := (&AddonHandler{}).buildLoggingContextQuery(ctx, client, cfg, loggingContextQueryRequest{Scope: "namespace", Namespace: "apps", Keyword: keyword})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(plan.LogQL, `{cluster_id="k8s-20",namespace_name="apps"}`) {
			t.Fatalf("missing fixed cluster and namespace matchers: %s", plan.LogQL)
		}
	}
	if err := validateLoggingScopeLabel(cfg, []string{"namespace_name"}); err == nil {
		t.Fatal("shared source without cluster label passed connection test")
	}
	if err := validateLoggingScopeLabel(cfg, []string{"namespace_name", "cluster_id"}); err != nil {
		t.Fatal(err)
	}
}

func TestLoggingResponseCannotLeakAnotherClusterOrNamespace(t *testing.T) {
	cfg := defaultLoggingConfig()
	cfg.DataScope = loggingDataScope{Mode: "shared", ClusterLabel: "cluster", ClusterValue: "current"}
	cfg.LabelMapping = map[string]string{"namespace": "namespace_name"}
	ctx := context.WithValue(context.Background(), loggingAccessContextKey{}, &loggingAccessScope{Namespaces: []string{"apps"}})
	for _, labels := range []map[string]string{
		{"cluster": "other", "namespace_name": "apps"},
		{"cluster": "current", "namespace_name": "payments"},
		{"namespace_name": "apps"},
		{"cluster": "current"},
	} {
		if err := validateLoggingResultScope(ctx, cfg, labels); err == nil {
			t.Fatalf("out-of-scope stream accepted: %v", labels)
		}
	}
	if err := validateLoggingResultScope(ctx, cfg, map[string]string{"cluster": "current", "namespace_name": "apps"}); err != nil {
		t.Fatal(err)
	}
}
