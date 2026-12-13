package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDebugTerminalOriginIsolation(t *testing.T) {
	t.Setenv("OPSHUB_PUBLIC_ORIGIN", "https://ops.example")
	for _, item := range []struct {
		origin  string
		allowed bool
	}{{"https://ops.example", true}, {"http://ops.example", false}, {"https://attacker.example", false}, {"https://ops.example/path", false}, {"", false}} {
		request := httptest.NewRequest(http.MethodGet, "https://internal/api/v1/plugins/kubernetes/shell/pods", nil)
		request.Header.Set("Origin", item.origin)
		if actual := debugTerminalOriginAllowed(request); actual != item.allowed {
			t.Fatalf("origin %q allowed=%v", item.origin, actual)
		}
	}
}
