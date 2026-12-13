package asset

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
)

const SiteGatewaySelfReportTimeout = agentHeartbeatTimeout

var (
	ErrGatewaySelfHost      = errors.New("站点网关与本机资产的关联已变更")
	ErrGatewaySelfHostInUse = errors.New("主机已关联普通 Agent 或站点网关，请先解除原采集关系")
	ErrGatewaySelfSnapshot  = errors.New("本机采集结果缺少系统、CPU 或内存信息")
)

type SiteGatewaySelfReport struct {
	HostID   uint               `json:"hostId"`
	Snapshot AgentReportRequest `json:"snapshot"`
}

func (g AgentSiteGateway) SelfCollection() *agentgateway.SelfCollection {
	if g.SelfHostID == nil {
		return nil
	}
	config := &agentgateway.SelfCollection{HostID: *g.SelfHostID}
	if g.SelfRequestedAt != nil && (g.SelfReportAt == nil || !g.SelfReportAt.After(*g.SelfRequestedAt)) {
		config.RequestedAt = g.SelfRequestedAt
	}
	return config
}

func (uc *AgentUseCase) SetSiteGatewaySelfHost(ctx context.Context, gatewayID, hostID uint) error {
	change := func(ctx context.Context) error {
		previousHostID, err := uc.siteGatewayRepo.SetSelfHost(ctx, gatewayID, hostID)
		if err == nil && previousHostID != 0 {
			uc.siteTerminals.closeHost(previousHostID)
			if previousHostID != hostID {
				uc.clearHostPreflights(ctx, previousHostID)
			}
		}
		return err
	}
	if hostID == 0 {
		return change(ctx)
	}
	_, err := uc.withAgentOperation(ctx, hostID, func(ctx context.Context) (*AgentJobVO, error) {
		return nil, change(ctx)
	})
	return err
}

func (uc *AgentUseCase) ReportSiteGatewaySelf(ctx context.Context, gateway *AgentSiteGateway, report SiteGatewaySelfReport) error {
	if gateway.SelfHostID == nil || *gateway.SelfHostID != report.HostID {
		return ErrGatewaySelfHost
	}
	snapshot := &report.Snapshot
	if strings.TrimSpace(snapshot.OS) == "" || snapshot.CPU.Threads < 1 || snapshot.Memory.Total == 0 {
		return ErrGatewaySelfSnapshot
	}
	info, err := SystemInfoFromAgentReport(snapshot)
	if err != nil {
		return err
	}
	host, err := uc.hostRepo.GetByID(ctx, report.HostID)
	if err != nil {
		return err
	}
	now := time.Now().Truncate(time.Millisecond)
	applyCollectedHostInfo(host, info, now)
	host.PrimaryPrivateIP = selectPrimaryPrivateIP(host.IP, snapshot.PrivateIPs, snapshot.Interfaces)
	inventory := agentInventoryFromReport(host.ID, snapshot, now)
	if err := uc.siteGatewayRepo.SaveSelfReport(ctx, gateway, host, inventory, now); err != nil {
		return err
	}
	if uc.siteAgentReportMetricRecorder != nil {
		uc.siteAgentReportMetricRecorder(host.ID, now, buildSiteAgentReportMetrics(host, gateway.ID, snapshot, now))
	}
	return nil
}

func (uc *AgentUseCase) collectSiteGatewaySelfHost(ctx context.Context, gateway AgentSiteGateway, hostID uint) error {
	if !gateway.Online(time.Now()) {
		return ErrSiteGatewayOffline
	}
	requestedAt := time.Now().Truncate(time.Millisecond)
	if err := uc.siteGatewayRepo.RequestSelfCollection(ctx, gateway.ID, hostID, requestedAt); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 22*time.Second)
	defer cancel()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("等待网关本机采集上报超时，请检查网关运行日志和版本: %w", ctx.Err())
		case <-ticker.C:
			current, err := uc.siteGatewayRepo.GetGateway(ctx, gateway.ID)
			if err != nil {
				return err
			}
			if current.SelfHostID == nil || *current.SelfHostID != hostID {
				return ErrGatewaySelfHost
			}
			if !current.Online(time.Now()) {
				return ErrSiteGatewayOffline
			}
			if current.SelfReportAt != nil && current.SelfReportAt.After(requestedAt) {
				return nil
			}
		}
	}
}

func (uc *AgentUseCase) selfGatewaysByHost(ctx context.Context, ids []uint) (map[uint]AgentSiteGateway, error) {
	if uc == nil || uc.siteGatewayRepo == nil || len(ids) == 0 {
		return nil, nil
	}
	rows, err := uc.siteGatewayRepo.ListSelfGateways(ctx, ids)
	if err != nil {
		return nil, err
	}
	result := make(map[uint]AgentSiteGateway, len(rows))
	for _, row := range rows {
		result[*row.SelfHostID] = row
	}
	return result, nil
}

func (uc *AgentUseCase) checkGatewaySelfCollection(ctx context.Context, hostID uint) error {
	gateways, err := uc.selfGatewaysByHost(ctx, []uint{hostID})
	if err != nil {
		return err
	}
	if _, bound := gateways[hostID]; bound {
		return errors.New("主机已启用站点网关自采集，请先解除本机资产关联")
	}
	return nil
}

func applySelfGatewayState(host *HostInfoVO, gateway AgentSiteGateway, now time.Time) {
	host.ManagementModeText = "站点网关自采集"
	host.SelfGateway = &HostSelfGatewayVO{
		ID: gateway.ID, Name: gateway.Name, Online: gateway.Online(now), Enabled: gateway.Enabled,
	}
	if gateway.SelfReportAt != nil {
		host.SelfGateway.LastReportAt = gateway.SelfReportAt.Format("2006-01-02 15:04:05")
	}
	host.CollectError = ""
	switch {
	case !gateway.Enabled:
		host.Status, host.StatusText = -1, "采集已停用"
		host.CollectStatus, host.CollectStatusText = CollectStatusNotConfigured, host.StatusText
	case gateway.SelfReportAt == nil:
		host.Status, host.StatusText = -1, "待上报"
		host.CollectStatus, host.CollectStatusText = CollectStatusPending, host.StatusText
	case now.Sub(*gateway.SelfReportAt) > SiteGatewaySelfReportTimeout:
		host.Status, host.StatusText = 0, "采集超时"
		host.CollectStatus, host.CollectStatusText = CollectStatusOffline, host.StatusText
		host.CollectError = "站点网关本机数据上报超时"
	default:
		host.Status, host.StatusText = 1, "在线"
		host.CollectStatus, host.CollectStatusText = CollectStatusOnline, "采集在线"
	}
}
