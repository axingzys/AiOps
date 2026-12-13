package asset

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
)

type siteStreamCapability struct {
	runtimeHash string
	seenAt      time.Time
}

func (uc *AgentUseCase) SetSiteRDPCapability(gateway *AgentSiteGateway, enabled bool) {
	setSiteStreamCapability(&uc.siteRDPCapabilities, gateway, enabled)
}

func setSiteStreamCapability(capabilities *sync.Map, gateway *AgentSiteGateway, enabled bool) {
	if enabled && gateway.RuntimeHash != nil {
		capabilities.Store(gateway.ID, siteStreamCapability{runtimeHash: *gateway.RuntimeHash, seenAt: time.Now()})
	} else {
		capabilities.Delete(gateway.ID)
	}
}

func (uc *AgentUseCase) siteGatewaySupportsRDP(gateway *AgentSiteGateway, now time.Time) bool {
	return hasSiteStreamCapability(&uc.siteRDPCapabilities, gateway, now)
}

func hasSiteStreamCapability(capabilities *sync.Map, gateway *AgentSiteGateway, now time.Time) bool {
	value, ok := capabilities.Load(gateway.ID)
	if !ok || gateway.RuntimeHash == nil {
		return false
	}
	capability := value.(siteStreamCapability)
	return capability.runtimeHash == *gateway.RuntimeHash && now.Sub(capability.seenAt) < siteHeartbeatTTL
}

func (uc *AgentUseCase) onlineSiteGateway(ctx context.Context, id uint) (*AgentSiteGateway, error) {
	if uc.siteGatewayRepo == nil {
		return nil, ErrSiteGatewayOffline
	}
	gateway, err := uc.siteGatewayRepo.GetGateway(ctx, id)
	if err != nil || gateway == nil || !gateway.Online(time.Now()) || gateway.RuntimeHash == nil {
		return nil, ErrSiteGatewayOffline
	}
	return gateway, nil
}

func siteRDPTarget(host *Host) (agentgateway.Target, error) {
	address, err := gatewayTargetIP(host.IP)
	port := host.DesktopPort
	if port == 0 {
		port = 3389
	}
	if host.OSType != OSTypeWindows || !host.DesktopEnabled || (host.DesktopProtocol != "" && host.DesktopProtocol != "rdp") ||
		err != nil || port < 1 || port > 65535 {
		return agentgateway.Target{}, errors.New("主机的站点 RDP 配置不可用，请检查 Windows 桌面访问和目标地址")
	}
	return agentgateway.Target{Address: address, Port: port, OS: OSTypeWindows}, nil
}

func (uc *AgentUseCase) SiteRDPGatewayID(ctx context.Context, host *Host) (uint, error) {
	if host.AgentSiteGatewayID != 0 {
		return host.AgentSiteGatewayID, nil
	}
	selfGateways, err := uc.selfGatewaysByHost(ctx, []uint{host.ID})
	if err != nil {
		return 0, fmt.Errorf("读取网关本机关联失败: %w", err)
	}
	return selfGateways[host.ID].ID, nil
}

func (uc *AgentUseCase) OpenSiteRDP(ctx, lifetime context.Context, host *Host, gatewayID uint) (net.Conn, string, error) {
	target, err := siteRDPTarget(host)
	if err != nil {
		return nil, "", err
	}
	gateway, err := uc.onlineSiteGateway(ctx, gatewayID)
	if err != nil {
		return nil, "", err
	}
	if host.AgentSiteGatewayID != gatewayID &&
		(host.AgentSiteGatewayID != 0 || gateway.SelfHostID == nil || *gateway.SelfHostID != host.ID) {
		return nil, "", errors.New("主机的站点桌面配置已变更")
	}
	if !uc.siteGatewaySupportsRDP(gateway, time.Now()) {
		return nil, "", fmt.Errorf("站点网关 %s 尚未上报 RDP 支持，请检查网关版本和心跳", gateway.Name)
	}
	return uc.openSiteStream(ctx, lifetime, gateway, host.ID, agentgateway.ActionRDP, target)
}
