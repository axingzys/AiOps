package server

import (
	"net/http"
	"testing"
)

func TestPercentile(t *testing.T) {
	values := []float64{0.4, 0.1, 0.2, 0.3}

	if got := percentile(values, 0.5); got != 0.25 {
		t.Fatalf("median = %v, want 0.25", got)
	}
	if got := percentile(values, 0.95); got != 0.385 {
		t.Fatalf("p95 = %v, want 0.385", got)
	}
	if got := percentile(nil, 0.95); got != 0 {
		t.Fatalf("empty percentile = %v, want 0", got)
	}
}

func TestDetectSecurityFeatures(t *testing.T) {
	cases := []struct {
		name     string
		uri      string
		ua       string
		status   int
		expected string
	}{
		{name: "sensitive path", uri: "/.env", ua: "Mozilla/5.0", status: http.StatusOK, expected: "sensitive_path"},
		{name: "sql injection", uri: "/search?q=1%20union%20select%20password", ua: "Mozilla/5.0", status: http.StatusOK, expected: "sql_injection"},
		{name: "xss", uri: "/?q=%3Cscript%3Ealert(1)%3C/script%3E", ua: "Mozilla/5.0", status: http.StatusOK, expected: "xss"},
		{name: "path traversal", uri: "/download?file=../../etc/passwd", ua: "Mozilla/5.0", status: http.StatusOK, expected: "path_traversal"},
		{name: "scanner ua", uri: "/", ua: "sqlmap/1.7", status: http.StatusOK, expected: "scanner_user_agent"},
		{name: "auth probe", uri: "/admin/login", ua: "Mozilla/5.0", status: http.StatusForbidden, expected: "auth_probe"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			features := detectSecurityFeatures(analysisLogRow{
				URI:           tc.uri,
				HTTPUserAgent: tc.ua,
				Status:        tc.status,
			})
			if !hasFeature(features, tc.expected) {
				t.Fatalf("features = %v, want %s", features, tc.expected)
			}
		})
	}
}

func TestDetectSecurityFeaturesUsesFactSemantics(t *testing.T) {
	cases := []struct {
		name     string
		row      analysisLogRow
		expected string
	}{
		{name: "empty bad request", row: analysisLogRow{RequestType: "bad_request", Status: 400}, expected: "empty_request"},
		{name: "connect tunnel", row: analysisLogRow{Method: "CONNECT", URI: "example.com:443", Status: 400}, expected: "connect_tunnel_probe"},
		{name: "absolute uri", row: analysisLogRow{Method: "GET", URI: "http://example.com/.env", Status: 404}, expected: "absolute_uri_proxy_scan"},
		{name: "persisted event type", row: analysisLogRow{SecurityEventType: "scanner_user_agent"}, expected: "scanner_user_agent"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			features := detectSecurityFeatures(tc.row)
			if !hasFeature(features, tc.expected) {
				t.Fatalf("features = %v, want %s", features, tc.expected)
			}
		})
	}
}

func TestNormalizeAnalysisURI(t *testing.T) {
	if got := normalizeAnalysisURI("https://example.com/a/b?token=secret"); got != "/a/b" {
		t.Fatalf("normalized full URL = %q, want /a/b", got)
	}
	if got := normalizeAnalysisURI("/api/users?page=1"); got != "/api/users" {
		t.Fatalf("normalized path = %q, want /api/users", got)
	}
}

func hasFeature(features []string, expected string) bool {
	for _, feature := range features {
		if feature == expected {
			return true
		}
	}
	return false
}
