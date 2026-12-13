package rbac

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestKubernetesTerminalProtocolTokenScopeAndDuplicates(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/api/v1/plugins/kubernetes/shell/pods?debugSessionId=session", nil)
	request.Header.Set("Upgrade", "websocket")
	request.Header.Set("Sec-WebSocket-Protocol", "opshub-terminal-v1, opshub-bearer.header-token")
	if token := kubernetesTerminalProtocolToken(request); token != "header-token" {
		t.Fatal("protocol auth missing")
	}
	request.URL.Path = "/api/v1/plugins/kubernetes/shell/nodes/node-1"
	if token := kubernetesTerminalProtocolToken(request); token != "header-token" {
		t.Fatal("node shell protocol auth missing")
	}
	request.URL.Path = "/api/v1/plugins/kubernetes/arthas/ws"
	if token := kubernetesTerminalProtocolToken(request); token != "header-token" {
		t.Fatal("arthas ws protocol auth missing")
	}
	request.URL.Path = "/api/v1/users"
	if token := kubernetesTerminalProtocolToken(request); token != "" {
		t.Fatal("token parsed on unrelated route")
	}
	request.URL.Path = "/api/v1/plugins/kubernetes/shell/pods"
	request.Header.Set("Sec-WebSocket-Protocol", "opshub-terminal-v1, opshub-bearer.first, opshub-bearer.second")
	if token := kubernetesTerminalProtocolToken(request); token != "" {
		t.Fatal("ambiguous bearer accepted")
	}
	request.Header.Set("Sec-WebSocket-Protocol", "opshub-bearer.token")
	if token := kubernetesTerminalProtocolToken(request); token != "" {
		t.Fatal("missing version accepted")
	}
}
