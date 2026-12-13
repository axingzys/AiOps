package asset

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/internal/conf"
	"gorm.io/gorm"
)

func TestGetMetricTrendReadsSiteGatewaySelfHistory(t *testing.T) {
	self := &Host{Model: gorm.Model{ID: 2}, OSType: "windows"}
	member := &Host{Model: gorm.Model{ID: 3}, AgentID: "site-member", AgentSiteGatewayID: 9}
	uncollected := &Host{Model: gorm.Model{ID: 4}}
	reportedAt := time.Now().Add(-time.Hour)
	gateway := &AgentSiteGateway{ID: 9, Enabled: true, SelfHostID: &self.ID, SelfReportAt: &reportedAt}

	for _, tc := range []struct {
		name       string
		host       *Host
		window     string
		wantPoints int
	}{
		{"offline gateway self, one hour", self, "1h", 61},
		{"offline gateway self, one day", self, "24h", 145},
		{"ordinary site Agent", member, "1h", 61},
		{"no Agent or self binding", uncollected, "1h", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prometheus := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				params := r.URL.Query()
				metric, _, _ := strings.Cut(params.Get("query"), "{")
				hostLabel := `host_id="` + strconv.FormatUint(uint64(tc.host.ID), 10) + `"`
				if r.URL.Path != "/api/v1/query_range" || !strings.Contains(params.Get("query"), hostLabel) {
					t.Errorf("unexpected range query: %s", r.URL)
					http.Error(w, "unexpected range query", http.StatusBadRequest)
					return
				}
				start, err := strconv.ParseInt(params.Get("start"), 10, 64)
				if err != nil {
					t.Errorf("invalid range start: %v", err)
					http.Error(w, "invalid range start", http.StatusBadRequest)
					return
				}
				values := map[string]string{
					"opshub_agent_cpu_usage_percent":    "12",
					"opshub_agent_memory_usage_percent": "26",
					"opshub_agent_disk_used_bytes":      "200",
					"opshub_agent_disk_total_bytes":     "1000",
				}
				response := prometheusQueryRangeResponse{Status: "success"}
				response.Data.ResultType = "matrix"
				if value, ok := values[metric]; ok {
					response.Data.Result = []prometheusMatrixSeries{{
						Metric: map[string]string{"device": "C:", "mount_point": "C:", "fstype": "ntfs"},
						Values: [][]any{{start, value}},
					}}
				}
				if err := json.NewEncoder(w).Encode(response); err != nil {
					t.Errorf("write range response: %v", err)
				}
			}))
			defer prometheus.Close()

			uc := &HostUseCase{
				hostRepo:    gatewaySelfHostRepo{host: tc.host},
				siteGateway: &AgentUseCase{siteGatewayRepo: &selfRDPTargetRepo{self: gateway}},
				promCfg:     conf.PrometheusConfig{BaseURL: prometheus.URL},
			}
			trend, err := uc.GetMetricTrend(context.Background(), tc.host.ID, tc.window)
			if err != nil {
				t.Fatal(err)
			}
			if trend.Range != tc.window || len(trend.Points) != tc.wantPoints {
				t.Fatalf("range %q has %d points, want %q with %d points", trend.Range, len(trend.Points), tc.window, tc.wantPoints)
			}
			if tc.wantPoints == 0 {
				return
			}
			point := trend.Points[0]
			if point.CPUUsage == nil || *point.CPUUsage != 12 ||
				point.MemoryUsage == nil || *point.MemoryUsage != 26 ||
				point.DiskUsage == nil || *point.DiskUsage != 20 {
				t.Fatalf("expected historical CPU, memory and local disk from Prometheus, got %+v", point)
			}
		})
	}
}
