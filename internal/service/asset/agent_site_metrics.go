package asset

import (
	"bytes"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
	"github.com/ydcloud-dy/opshub/pkg/response"
)

var siteMetricsReceiver = &http.Client{
	Timeout:       20 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (s *AgentService) SiteGatewayMetricTargets(c *gin.Context) {
	gateway, ok := s.siteGatewayIdentity(c)
	if !ok {
		return
	}
	targets, err := s.useCase.SiteGatewayMetricTargets(c.Request.Context(), gateway.ID)
	if err != nil {
		siteProtocolError(c, http.StatusInternalServerError, "无法加载站点采集目标")
		return
	}
	response.Success(c, targets)
}

func (s *AgentService) SiteGatewayMetricsWrite(c *gin.Context) {
	gateway, ok := s.siteGatewayIdentity(c)
	if !ok {
		return
	}
	baseURL := strings.TrimRight(strings.TrimSpace(s.cfg.Monitoring.Prometheus.SiteGatewayReceiverURL), "/")
	if baseURL == "" || !s.cfg.Monitoring.Prometheus.Enabled {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	if c.GetHeader("Content-Encoding") != "snappy" || c.GetHeader("Content-Type") != "application/x-protobuf" ||
		c.GetHeader("X-Prometheus-Remote-Write-Version") != "0.1.0" {
		c.Status(http.StatusUnsupportedMediaType)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, agentgateway.MaxRemoteWriteBytes))
	if err != nil {
		c.Status(http.StatusRequestEntityTooLarge)
		return
	}
	hosts, err := s.useCase.SiteGatewayHosts(c.Request.Context(), gateway.ID)
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	allowed := make(map[string]struct{}, len(hosts))
	for _, host := range hosts {
		allowed[strconv.FormatUint(uint64(host.ID), 10)] = struct{}{}
	}
	if err := agentgateway.ValidateRemoteWriteScope(body, gateway.ID, allowed); err != nil {
		c.Status(http.StatusForbidden)
		return
	}
	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, baseURL+"/api/v1/write", bytes.NewReader(body))
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	for _, header := range []string{"Content-Encoding", "Content-Type", "X-Prometheus-Remote-Write-Version"} {
		req.Header.Set(header, c.GetHeader(header))
	}
	res, err := siteMetricsReceiver.Do(req)
	if err != nil {
		c.Status(http.StatusBadGateway)
		return
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
	c.Status(res.StatusCode)
}
