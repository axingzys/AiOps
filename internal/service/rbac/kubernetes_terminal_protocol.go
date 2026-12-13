package rbac

import (
	"net/http"
	"strings"
)

func isKubernetesWebSocketPath(path string) bool {
	return strings.HasSuffix(path, "/plugins/kubernetes/shell/pods") ||
		strings.Contains(path, "/plugins/kubernetes/shell/nodes/") ||
		strings.HasSuffix(path, "/plugins/kubernetes/arthas/ws")
}

// Browser WebSockets cannot set Authorization. Keep Kubernetes terminal bearer
// credentials in the upgrade header, never in URL/query or the selected protocol.
func kubernetesTerminalProtocolToken(request *http.Request) string {
	if request.Method != http.MethodGet || !isKubernetesWebSocketPath(request.URL.Path) || !strings.EqualFold(request.Header.Get("Upgrade"), "websocket") {
		return ""
	}
	protocols := strings.Split(request.Header.Get("Sec-WebSocket-Protocol"), ",")
	version, token := false, ""
	for _, value := range protocols {
		value = strings.TrimSpace(value)
		if value == "opshub-terminal-v1" {
			version = true
		}
		if strings.HasPrefix(value, "opshub-bearer.") {
			if token != "" {
				return ""
			}
			token = strings.TrimPrefix(value, "opshub-bearer.")
		}
	}
	if !version || len(token) == 0 || len(token) > 8192 || strings.ContainsAny(token, " \t\r\n") {
		return ""
	}
	return token
}
