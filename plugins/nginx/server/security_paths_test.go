package server

import (
	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
	"testing"
)

func TestPlatformConfigurationAndMissingStaticKeepRealRisks(t *testing.T) {
	for _, tc := range []struct {
		path, method, ua string
		status           int
		want             string
	}{
		{"/api/v1/system/config", "GET", "browser", 200, ""},
		{"/api/v1/system/config/monitoring", "GET", "browser", 200, ""},
		{"/api/v1/system/config/audit-log", "GET", "browser", 200, ""},
		{"/api/v1/system/config/audit-log/preview", "GET", "browser", 200, ""},
		{"/api/v1/system/config/logo", "POST", "browser", 200, ""},
		{"/api/v1/system/config/ldap/test", "POST", "browser", 200, ""},
		{"/api/v1/system/config/unknown", "GET", "browser", 200, "sensitive_path_probe"},
		{"/api/v1/system/config/logo", "GET", "browser", 200, "sensitive_path_probe"},

		{"/api/v1/system/config/database-history/preview", "GET", "browser", 200, ""},
		{"/api/v1/system/config", "GET", "browser", 403, "sensitive_path_probe"},
		{"/api/v1/system/config.bak", "GET", "browser", 200, "sensitive_path_probe"},
		{"/api/v1/system/config?file=..%2f.env", "GET", "browser", 200, "path_traversal"},
		{"/api/v1/system/config?x=%27%20or%201=1", "GET", "browser", 200, "sql_injection"},
		{"/api/v1/system/config", "GET", "sqlmap", 200, "scanner_user_agent"},
		{"/robots.txt", "GET", "browser", 404, ""},
		{"/favicon.ico", "HEAD", "browser", 404, ""},
		{"/robots.txt?x=%3Cscript%3E", "GET", "browser", 404, "xss"},
		{"/robots.txt", "GET", "nmap", 404, "scanner_user_agent"},
		{"/.env", "GET", "browser", 404, "sensitive_path_probe"},
		{"/business/missing", "GET", "browser", 404, "not_found_probe"},
	} {
		log := model.NginxAccessLog{URI: tc.path, Method: tc.method, Status: tc.status, HTTPUserAgent: tc.ua}
		if got := securityEventTypeForAccessLog(log); got != tc.want {
			t.Errorf("%s %d got %s want %s", tc.path, tc.status, got, tc.want)
		}
	}
}

func TestEchoFilterOnlyDropsSuccessfulSafeTransport(t *testing.T) {
	for _, tc := range []struct {
		uri    string
		status int
		want   bool
	}{
		{"/api/v1/public/agents/echo-ip", 200, true},
		{"/api/v1/public/agents/echo-ip?version=2", 200, true},
		{"/api/v1/public/agents/echo-ip", 503, false},
		{"/api/v1/public/agents/echo-ip?file=../.env", 200, false},
		{"/api/v1/public/agents/echo-ip/extra", 200, false},
	} {
		if got := excludeSuccessfulAgentLogRequest(&model.NginxSource{}, NginxLogEntry{Method: "GET", URI: tc.uri, Status: tc.status}); got != tc.want {
			t.Errorf("%s %d filter=%t", tc.uri, tc.status, got)
		}
	}
}
