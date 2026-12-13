package server

import (
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
)

func TestExcludeSuccessfulAgentLogRequests(t *testing.T) {
	source := &model.NginxSource{ExcludeAgentLogSuccess: true}
	tests := []struct {
		method, path string
		status       int
		excluded     bool
	}{
		{"POST", "/api/v1/public/application-logs/42/push", 204, true},
		{"POST", "/api/v1/public/application-logs/42/heartbeat", 204, true},
		{"GET", "/api/v1/public/application-log-agent/config?version=1", 200, true},
		{"POST", "/api/v1/public/application-logs/42/push", 503, false},
		{"GET", "/api/v1/public/application-log-agent/config", 401, false},
		{"GET", "/api/v1/public/application-logs/42/push", 204, false},
		{"POST", "/api/v1/public/application-logs/42/push/test", 204, false},
		{"POST", "/api/v1/public/application-logs/bad/heartbeat", 204, false},
		{"GET", "/api/other/config", 200, false},
	}
	for _, test := range tests {
		log := NginxLogEntry{Method: test.method, URI: test.path, Status: test.status}
		if excluded := excludeSuccessfulAgentLogRequest(source, log); excluded != test.excluded {
			t.Errorf("%s %s %d excluded=%v, want %v", test.method, test.path, test.status, excluded, test.excluded)
		}
		if got := excludeSuccessfulAgentLogRequest(&model.NginxSource{}, log); got != test.excluded {
			t.Errorf("%s %s mandatory machine-transport filter mismatch", test.method, test.path)
		}
	}
}

func TestAgentConfigRequestSecurityClassification(t *testing.T) {
	log := model.NginxAccessLog{URI: "/api/v1/public/application-log-agent/config", Method: "GET", Status: 200}
	if event := securityEventTypeForAccessLog(log); event != "" {
		t.Fatalf("successful Agent config request classified as %q", event)
	}
	log.Status = 401
	if event := securityEventTypeForAccessLog(log); event != "sensitive_path_probe" {
		t.Fatalf("failed Agent config request classified as %q", event)
	}
}
