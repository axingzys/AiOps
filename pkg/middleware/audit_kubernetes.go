package middleware

import (
	"net/http"
	"strings"
)

// Kubernetes write payloads may contain embedded YAML, Helm values or arbitrary
// Secret keys. Keep their audit envelope, never the request body or admission error.
func isKubernetesWriteAudit(req *http.Request) bool {
	return req != nil && req.Method != http.MethodGet && req.Method != http.MethodHead &&
		(strings.Contains(req.URL.Path, "/plugins/kubernetes/") || strings.Contains(req.URL.Path, "/public/kubernetes/"))
}
