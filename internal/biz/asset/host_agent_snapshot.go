package asset

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
	"github.com/ydcloud-dy/opshub/pkg/collector"
)

const (
	agentSnapshotPath        = "/api/v1/snapshot"
	maxAgentSnapshotBytes    = 16 << 20
	agentSnapshotDialTimeout = 2 * time.Second
	agentSnapshotHTTPTimeout = 15 * time.Second
)

type agentEndpointCandidate struct {
	Endpoint string
	Source   string
}

func (uc *HostUseCase) collectAgentSnapshot(ctx context.Context, host *Host) (*collector.SystemInfo, error) {
	if host.AgentSiteGatewayID != 0 {
		if uc.siteGateway == nil {
			return nil, ErrSiteGatewayOffline
		}
		payload, err := uc.siteGateway.runSiteTask(ctx, host, agentgateway.ActionSnapshot, "")
		if err != nil {
			return nil, err
		}
		var snapshot AgentReportRequest
		if err := json.Unmarshal(payload, &snapshot); err != nil {
			return nil, fmt.Errorf("解析网关采集结果失败: %w", err)
		}
		return SystemInfoFromAgentReport(&snapshot)
	}
	candidates, token, agentModel, err := uc.resolveAgentEndpoints(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(candidates) == 0 {
		return nil, fmt.Errorf("当前主机缺少可访问的 Agent 地址")
	}

	client := newAgentSnapshotHTTPClient(agentSnapshotHTTPTimeout, agentSnapshotDialTimeout)
	defer client.CloseIdleConnections()

	failures := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		info, err := uc.requestAgentSnapshot(ctx, client, candidate.Endpoint, token)
		if err == nil {
			uc.rememberAgentEndpoint(ctx, agentModel, candidate.Endpoint)
			return info, nil
		}
		failures = append(failures, fmt.Sprintf("%s %s: %s", candidate.Source, candidate.Endpoint, err.Error()))
		if ctx.Err() != nil {
			return nil, fmt.Errorf("连接 Agent 实时采集接口失败: %w", ctx.Err())
		}
	}

	return nil, fmt.Errorf("连接 Agent 实时采集接口失败，所有候选地址均不可用: %s", strings.Join(failures, "; "))
}

func (uc *HostUseCase) requestAgentSnapshot(ctx context.Context, client *http.Client, endpoint string, token string) (*collector.SystemInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(endpoint, "/")+agentSnapshotPath, nil)
	if err != nil {
		return nil, fmt.Errorf("创建 Agent 实时采集请求失败: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("Agent 版本过低，不支持实时采集，请重新部署 Agent")
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("Agent 访问令牌无效，请重新部署 Agent")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Agent 实时采集接口返回 %d: %s", resp.StatusCode, readAgentFileError(resp.Body))
	}

	var snapshot AgentReportRequest
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxAgentSnapshotBytes)).Decode(&snapshot); err != nil {
		return nil, fmt.Errorf("解析 Agent 实时采集结果失败: %w", err)
	}

	return SystemInfoFromAgentReport(&snapshot)
}

func (uc *HostUseCase) resolveAgentEndpoints(ctx context.Context, host *Host) ([]agentEndpointCandidate, string, *AssetAgent, error) {
	agentModel, token, port, err := uc.resolveBoundAgent(ctx, host)
	if err != nil {
		return nil, "", nil, err
	}
	return uc.agentEndpointCandidates(ctx, host, agentModel, port), token, agentModel, nil
}

func (uc *HostUseCase) resolveBoundAgent(ctx context.Context, host *Host) (*AssetAgent, string, int, error) {
	if uc.agentRepo == nil {
		return nil, "", 0, fmt.Errorf("Agent 仓储未初始化")
	}
	if host == nil {
		return nil, "", 0, fmt.Errorf("主机不存在")
	}

	agentModel, err := uc.agentRepo.GetByHostID(ctx, host.ID)
	if err != nil {
		return nil, "", 0, fmt.Errorf("获取 Agent 记录失败: %w", err)
	}

	token, err := decryptAgentSecret(uc.agentSecretKey, agentModel.AccessToken)
	if err != nil {
		return nil, "", 0, fmt.Errorf("解密 Agent 访问令牌失败: %w", err)
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, "", 0, fmt.Errorf("当前 Agent 缺少访问令牌，请重新部署 Agent")
	}

	port := firstPositive(agentModel.ListenPort, host.AgentPort, 19100)
	return agentModel, token, port, nil
}

func (uc *HostUseCase) resolveAgentEndpoint(ctx context.Context, host *Host) (string, string, error) {
	candidates, token, _, err := uc.resolveAgentEndpoints(ctx, host)
	if err != nil {
		return "", "", err
	}
	if len(candidates) == 0 {
		return "", "", fmt.Errorf("当前主机缺少可访问的 Agent 地址")
	}
	return candidates[0].Endpoint, token, nil
}

func (uc *HostUseCase) agentEndpointCandidates(ctx context.Context, host *Host, agentModel *AssetAgent, port int) []agentEndpointCandidate {
	candidates := make([]agentEndpointCandidate, 0, 8)
	seen := make(map[string]struct{})
	addEndpoint := func(source string, endpoint string) {
		endpoint = normalizeAgentEndpoint(endpoint, port)
		if endpoint == "" {
			return
		}
		if _, ok := seen[endpoint]; ok {
			return
		}
		seen[endpoint] = struct{}{}
		candidates = append(candidates, agentEndpointCandidate{Endpoint: endpoint, Source: source})
	}
	addAddress := func(source string, address string) {
		address = normalizeReportedIP(address)
		if address == "" {
			return
		}
		addEndpoint(source, fmt.Sprintf("http://%s", net.JoinHostPort(address, strconv.Itoa(port))))
	}

	if agentModel != nil {
		addEndpoint("last_endpoint", agentModel.LastEndpoint)
	}
	if host != nil {
		addAddress("primary_private_ip", host.PrimaryPrivateIP)
		addAddress("host_ip", host.IP)
		addAddress("primary_public_ip", host.PrimaryPublicIP)
	}
	for _, ip := range uc.hostInventoryIPs(ctx, host, true) {
		addAddress("inventory_public_ip", ip)
	}
	for _, ip := range uc.hostInventoryIPs(ctx, host, false) {
		addAddress("inventory_private_ip", ip)
	}
	return candidates
}

func (uc *HostUseCase) hostInventoryIPs(ctx context.Context, host *Host, public bool) []string {
	if uc == nil || uc.inventoryRepo == nil || host == nil || host.ID == 0 {
		return nil
	}
	item, err := uc.inventoryRepo.GetByHostID(ctx, host.ID)
	if err != nil || item == nil {
		return nil
	}
	var values []string
	if public {
		decodeJSON(item.PublicIPsJSON, &values)
	} else {
		decodeJSON(item.PrivateIPsJSON, &values)
	}
	return values
}

func normalizeAgentEndpoint(endpoint string, port int) string {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return ""
	}
	if !strings.Contains(endpoint, "://") {
		endpoint = "http://" + endpoint
	}
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return ""
	}
	host := parsed.Hostname()
	if host == "" {
		return ""
	}
	parsed.Scheme = "http"
	parsed.Path = ""
	parsed.RawQuery = ""
	parsed.Fragment = ""
	endpointPort := parsed.Port()
	if endpointPort == "" {
		endpointPort = strconv.Itoa(port)
	}
	parsed.Host = net.JoinHostPort(host, endpointPort)
	return strings.TrimRight(parsed.String(), "/")
}

func (uc *HostUseCase) rememberAgentEndpoint(ctx context.Context, agentModel *AssetAgent, endpoint string) {
	if uc == nil || uc.agentRepo == nil || agentModel == nil {
		return
	}
	endpoint = normalizeAgentEndpoint(endpoint, firstPositive(agentModel.ListenPort, 19100))
	if endpoint == "" || strings.TrimSpace(agentModel.LastEndpoint) == endpoint {
		return
	}
	agentModel.LastEndpoint = endpoint
	_ = uc.agentRepo.Update(ctx, agentModel)
}

func newAgentSnapshotHTTPClient(timeout time.Duration, dialTimeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = agentSnapshotHTTPTimeout
	}
	if dialTimeout <= 0 {
		dialTimeout = agentSnapshotDialTimeout
	}
	transport := &http.Transport{
		Proxy: func(*http.Request) (*url.URL, error) {
			return nil, nil
		},
		DialContext: (&net.Dialer{
			Timeout:   dialTimeout,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ResponseHeaderTimeout: timeout,
		ExpectContinueTimeout: 1 * time.Second,
	}

	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
	}
}

func SystemInfoFromAgentReport(req *AgentReportRequest) (*collector.SystemInfo, error) {
	if req == nil {
		return nil, errors.New("Agent 实时采集结果为空")
	}
	if strings.TrimSpace(req.OS) == "" && req.CPU.Threads == 0 && req.Memory.Total == 0 && len(req.Disk) == 0 {
		return nil, errors.New("Agent 实时采集结果为空")
	}

	return &collector.SystemInfo{
		OS:       strings.TrimSpace(req.OS),
		Kernel:   strings.TrimSpace(req.Kernel),
		Arch:     strings.TrimSpace(req.Arch),
		CPU:      req.CPU,
		Memory:   req.Memory,
		Disk:     summarizeReportedDisks(req.Disk),
		Uptime:   strings.TrimSpace(req.Uptime),
		Hostname: strings.TrimSpace(req.Hostname),
	}, nil
}
