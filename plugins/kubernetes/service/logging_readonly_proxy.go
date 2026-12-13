package service

import (
	"net/http"
	"regexp"
	"strings"
)

// LokiReadOnlyService authorizes only Loki's query endpoints on an exact Service.
// It does not authorize general Kubernetes service proxy access.
type LokiReadOnlyService struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Port      string `json:"port"`
}

var lokiDNSName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
var lokiLabelName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

func (s LokiReadOnlyService) valid() bool {
	return len(s.Namespace) <= 63 && len(s.Name) <= 63 && len(s.Port) <= 63 && lokiDNSName.MatchString(s.Namespace) && lokiDNSName.MatchString(s.Name) && lokiDNSName.MatchString(s.Port)
}

func allowedLokiReadOnlyProxy(r *http.Request, path string, services []LokiReadOnlyService) bool {
	if r.Method != http.MethodGet || strings.ContainsAny(path, "%\\") || strings.Contains(path, "..") || strings.Contains(path, "//") {
		return false
	}
	for _, s := range services {
		if !s.valid() {
			continue
		}
		prefix := "/api/v1/namespaces/" + s.Namespace + "/services/" + s.Name + ":" + s.Port + "/proxy"
		if !strings.HasPrefix(path, prefix+"/") {
			continue
		}
		suffix := strings.TrimPrefix(path, prefix)
		switch suffix {
		case "/ready", "/loki/api/v1/labels", "/loki/api/v1/query_range", "/loki/api/v1/query":
			return true
		}
		parts := strings.Split(suffix, "/")
		if len(parts) == 7 && parts[1] == "loki" && parts[2] == "api" && parts[3] == "v1" && parts[4] == "label" && lokiLabelName.MatchString(parts[5]) && parts[6] == "values" {
			return true
		}
	}
	return false
}
