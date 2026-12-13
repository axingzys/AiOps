package service

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLokiProxyIsRestrictedToExactServiceAndReadAPIs(t *testing.T) {
	services := []LokiReadOnlyService{{Namespace: "log", Name: "loki", Port: "3100"}}
	prefix := "/api/v1/namespaces/log/services/loki:3100/proxy"
	for _, tc := range []struct {
		path, method string
		allowed      bool
	}{
		{prefix + "/ready", "GET", true}, {prefix + "/loki/api/v1/labels", "GET", true},
		{prefix + "/loki/api/v1/label/namespace/values", "GET", true}, {prefix + "/loki/api/v1/query_range", "GET", true},
		{prefix + "/loki/api/v1/query", "GET", true}, {prefix + "/loki/api/v1/query", "POST", false},
		{"/api/v1/namespaces/other/services/loki:3100/proxy/loki/api/v1/query", "GET", false},
		{prefix + "/loki/api/v1/query/extra", "GET", false},
		{prefix + "/loki/api/v1/push", "POST", false}, {prefix + "/flush", "GET", false}, {prefix + "/config", "GET", false},
		{prefix + "/loki/api/v1/delete", "GET", false}, {prefix + "/ready", "POST", false},
		{"/api/v1/namespaces/kuboard/services/loki:3100/proxy/ready", "GET", false},
		{"/api/v1/namespaces/log/services/other:3100/proxy/ready", "GET", false},
		{prefix + "/../ready", "GET", false}, {prefix + "/%2e%2e/ready", "GET", false},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, "https://cluster"+tc.path, nil)
			if got := allowedLokiReadOnlyProxy(r, r.URL.Path, services); got != tc.allowed {
				t.Fatalf("allowed=%v want=%v", got, tc.allowed)
			}
		})
	}
	r := httptest.NewRequest(http.MethodGet, "https://cluster"+prefix+"/ready", nil)
	if allowedLokiReadOnlyProxy(r, r.URL.Path, nil) {
		t.Fatal("missing allowlist accepted")
	}
}
