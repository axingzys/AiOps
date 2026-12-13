package logpolicy

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestNoiseWhitelistKeepsFailuresAndSensitiveActions(t *testing.T) {
	cases := []struct {
		method, path string
		status       int
		skip         bool
	}{
		{"POST", "/api/v1/public/agents/report", 200, true},
		{"POST", "/api/v1/desktop-sessions/17/heartbeat", 200, true},
		{"POST", "/api/v1/desktop-sessions/17/recording/chunks", 200, true},
		{"PATCH", "/api/v1/desktop-sessions/17/files/transfers/abc-123/chunks", 202, true},
		{"PATCH", "/api/v1/desktop-sessions/17/files/transfers/abc-123/chunks", 200, false},
		{"POST", "/api/v1/public/application-logs/8/push", 204, true},
		{"GET", "/api/v1/databases/instances/2/performance?time=1", 200, true},
		{"GET", "/api/v1/network-device-monitoring", 200, true},
		{"GET", "/api/v1/network-device-monitoring/4", 200, true},
		{"GET", "/api/v1/network-device-monitoring/4/trend?interface=1", 200, true},
		{"PUT", "/api/v1/network-device-monitoring/4/settings", 200, false},
		{"GET", "/api/v1/databases/instances/2/sql/export", 200, false},
		{"POST", "/api/v1/desktop-sessions/17/close", 200, false},
		{"POST", "/api/v1/desktop-sessions/x/heartbeat", 200, false},
		{"POST", "/api/v1/public/agents/report-extra", 200, false},
		{"POST", "/api/v1/public/application-logs/0/push", 204, false},
	}
	for _, c := range cases {
		if got := RoutineSuccess(c.method, c.path, c.status); got != c.skip {
			t.Errorf("%s %s %d skip=%v", c.method, c.path, c.status, got)
		}
		for _, failure := range []int{401, 403, 429, 500, 503} {
			if RoutineSuccess(c.method, c.path, failure) || AuditClass(c.method, c.path, failure) != "critical" {
				t.Errorf("lost failure %s %d", c.path, failure)
			}
		}
	}
	for _, path := range []string{"/api/v1/credentials/1", "/api/v1/database/export", "/api/v1/clusters/1/kubeconfig"} {
		if AuditClass("GET", path, 200) != "critical" {
			t.Errorf("lost critical read %s", path)
		}
	}
}
func TestBoundParamsKeepsStructuredUTF8Summary(t *testing.T) {
	raw := strings.Repeat("中文", 1200)
	out := BoundParams(raw)
	var data map[string]interface{}
	if !utf8.ValidString(out) || len(out) > 4096 || json.Unmarshal([]byte(out), &data) != nil || data["originalBytes"] != float64(len(raw)) || data["sha256"] == "" {
		t.Fatal("missing bounded valid UTF-8 audit summary")
	}
	if BoundParams(`{"id":1}`) != `{"id":1}` {
		t.Fatal("short metadata changed")
	}
}

func TestBoundParamsHandlesEscapingExpansion(t *testing.T) {
	raw := strings.Repeat("<>&\u0000", 2000)
	out := BoundParams(raw)
	if len(out) > 4096 || !json.Valid([]byte(out)) {
		t.Fatal("JSON escaping exceeded the audit payload limit")
	}
}
