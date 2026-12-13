package asset

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
)

type agentSiteMetricHealth struct {
	GatewayID uint
	Up        bool
}

func (uc *AgentUseCase) querySiteMetricHealth(ctx context.Context) (map[uint]agentSiteMetricHealth, error) {
	reportMetricsEnabled := strings.TrimSpace(uc.promCfg.SiteAgentReportListenAddr) != ""
	if !reportMetricsEnabled && (!uc.promCfg.Enabled || uc.promCfg.SiteGatewayReceiverURL == "") {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(uc.promCfg.GetQueryTimeoutSeconds())*time.Second)
	defer cancel()
	selector := `up{job="opshub_agent",opshub_gateway_id!=""}`
	maxAge := 90
	if reportMetricsEnabled {
		maxAge = int(SiteAgentReportMetricFreshness.Seconds())
	}
	values := url.Values{"query": {fmt.Sprintf("%s and (time() - timestamp(%s) < %d)", selector, selector, maxAge)}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, uc.promCfg.GetBaseURL()+"/api/v1/query?"+values.Encode(), nil)
	if err != nil {
		return nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var payload struct {
		Status string `json:"status"`
		Data   struct {
			Result []struct {
				Metric map[string]string `json:"metric"`
				Value  []json.RawMessage `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&payload) != nil || payload.Status != "success" {
		return nil, fmt.Errorf("读取站点指标状态失败")
	}
	rows := make(map[uint]agentSiteMetricHealth)
	for _, result := range payload.Data.Result {
		hostID, hostErr := strconv.ParseUint(result.Metric["host_id"], 10, 32)
		gatewayID, gatewayErr := strconv.ParseUint(result.Metric[agentgateway.MetricGatewayLabel], 10, 32)
		if hostErr == nil && gatewayErr == nil && len(result.Value) == 2 {
			rows[uint(hostID)] = agentSiteMetricHealth{GatewayID: uint(gatewayID), Up: string(result.Value[1]) == `"1"`}
		}
	}
	return rows, nil
}

func applySiteMetricStatus(item *AgentListItemVO, gateway *AgentSiteGateway, health agentSiteMetricHealth, queryErr error) {
	item.SiteGatewayStatus = "offline"
	if gateway != nil {
		item.SiteGatewayName = gateway.Name
	}
	if gateway != nil && gateway.Online(time.Now()) {
		item.SiteGatewayStatus = "online"
	}
	item.SiteMetricsStatus = "missing"
	switch {
	case queryErr != nil:
		item.SiteMetricsStatus = "unknown"
	case health.GatewayID != 0 && health.GatewayID == item.SiteGatewayID && health.Up:
		item.SiteMetricsStatus = "up"
	case health.GatewayID != 0 && health.GatewayID == item.SiteGatewayID:
		item.SiteMetricsStatus = "down"
	}
}
