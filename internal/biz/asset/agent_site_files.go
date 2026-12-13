package asset

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
)

var ErrSiteFilesUnavailable = errors.New("站点 Windows 文件服务不可用")

func (uc *AgentUseCase) SetSiteFileCapability(gateway *AgentSiteGateway, enabled bool) {
	setSiteStreamCapability(&uc.siteFileCapabilities, gateway, enabled)
}

func (uc *AgentUseCase) ClaimSiteFiles(gateway *AgentSiteGateway) *agentgateway.Assignment {
	return uc.siteTerminals.claim(gateway, agentgateway.ActionFiles)
}

// OpenSiteFiles binds one stream to the approved Windows asset, gateway and
// current Agent listener. Its lifetime ends with the request or the caller's Close.
func (uc *AgentUseCase) OpenSiteFiles(ctx context.Context, host *Host, gatewayID uint, port int) (net.Conn, error) {
	gateway, err := uc.onlineSiteGateway(ctx, gatewayID)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrSiteFilesUnavailable, err)
	}
	if !hasSiteStreamCapability(&uc.siteFileCapabilities, gateway, time.Now()) {
		return nil, fmt.Errorf("%w: 网关 %s 尚未上报文件传输能力，请升级网关并检查心跳", ErrSiteFilesUnavailable, gateway.Name)
	}
	target, err := uc.siteFileTarget(ctx, host, gateway)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrSiteFilesUnavailable, err)
	}
	if target.Port != port {
		return nil, fmt.Errorf("%w: 目标主机的文件服务端口已变更", ErrSiteFilesUnavailable)
	}
	conn, _, err := uc.openSiteStream(ctx, ctx, gateway, host.ID, agentgateway.ActionFiles, target)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrSiteFilesUnavailable, err)
	}
	return conn, nil
}

func (uc *AgentUseCase) siteFileTarget(ctx context.Context, host *Host, gateway *AgentSiteGateway) (agentgateway.Target, error) {
	if host == nil || host.ID == 0 || host.OSType != OSTypeWindows {
		return agentgateway.Target{}, errors.New("站点 Windows 文件操作需要关联的 Windows 主机")
	}
	if host.AgentSiteGatewayID == 0 && gateway.SelfHostID != nil && *gateway.SelfHostID == host.ID {
		return agentgateway.Target{OS: OSTypeWindows}, nil
	}
	if host.AgentSiteGatewayID != gateway.ID || uc.agentRepo == nil {
		return agentgateway.Target{}, errors.New("目标主机未绑定到此站点网关")
	}
	agent, err := uc.agentRepo.GetByHostID(ctx, host.ID)
	if err != nil || agent == nil || agent.AccessToken == "" {
		return agentgateway.Target{}, errors.New("目标主机缺少可用的普通 Agent 文件服务")
	}
	address, err := gatewayTargetIP(host.IP)
	port := firstPositive(agent.ListenPort, host.AgentPort, 19100)
	if err != nil || port < 1 || port > 65535 {
		return agentgateway.Target{}, errors.New("目标主机的 Agent 文件服务地址或端口无效")
	}
	return agentgateway.Target{Address: address, Port: port, OS: OSTypeWindows}, nil
}
