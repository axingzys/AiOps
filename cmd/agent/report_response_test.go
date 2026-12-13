package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSendReportRejectsBusinessFailureWithHTTP200(t *testing.T) {
	for _, body := range []string{
		`{"code":401,"message":"保存主机信息失败: Error 1206"}`,
		`{"code":500,"message":"database unavailable","data":null}`,
		`{"code":500,"message":"database unavailable","data":{"watches":[]}}`,
	} {
		t.Run(body, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer test-token" {
					t.Errorf("unexpected report request: %s", r.Method)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(body))
			}))
			defer server.Close()
			cfg := &agentConfig{ReportURL: server.URL, AccessToken: "test-token", Watches: []agentWatchConfig{{WatchID: "existing", Type: "process"}}}
			app := &agentApp{cfg: cfg, httpClient: server.Client()}
			err := app.sendReport(context.Background(), &reportPayload{})
			if err == nil || !strings.Contains(err.Error(), "Agent report rejected") {
				t.Fatalf("expected business error for HTTP 200, got %v", err)
			}
			if len(cfg.Watches) != 1 || cfg.Watches[0].WatchID != "existing" {
				t.Fatal("failed report replaced the working watch configuration")
			}
		})
	}
}

func TestApplyAgentReportResponseRejectsMalformedSuccess(t *testing.T) {
	if err := applyAgentReportResponse(&agentConfig{}, []byte(`<html>upstream unavailable</html>`)); err == nil {
		t.Fatal("expected malformed response to fail")
	}
}
