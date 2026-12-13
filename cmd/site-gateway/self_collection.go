package main

import (
	"context"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/host"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
	"github.com/ydcloud-dy/opshub/pkg/collector"
)

const selfReportInterval = time.Minute

type selfCollectionSchedule struct {
	hostID      uint
	lastAttempt time.Time
	lastRequest time.Time
	inFlight    <-chan struct{}
	performance selfPerformanceState
}

func (s *selfCollectionSchedule) start(ctx context.Context, gw *gateway, config agentgateway.SelfCollection, now time.Time) {
	if config.HostID == 0 {
		s.hostID = 0
		return
	}
	if s.inFlight != nil {
		select {
		case <-s.inFlight:
			s.inFlight = nil
		default:
			return
		}
	}
	requested := config.RequestedAt != nil && config.RequestedAt.After(s.lastRequest)
	if s.hostID == config.HostID && !requested && now.Sub(s.lastAttempt) < selfReportInterval {
		return
	}
	if s.hostID != config.HostID {
		s.performance = selfPerformanceState{}
	}
	s.hostID = config.HostID
	s.lastAttempt = now
	if config.RequestedAt != nil {
		s.lastRequest = *config.RequestedAt
	}
	done := make(chan struct{})
	s.inFlight = done
	go func() {
		defer close(done)
		sampleCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		if err := gw.reportSelfHost(sampleCtx, config.HostID, &s.performance); err != nil && ctx.Err() == nil {
			log.Printf("网关本机资产 %d 采集或上报失败: %v", config.HostID, err)
		}
	}()
}

func (g *gateway) reportSelfHost(ctx context.Context, hostID uint, performance *selfPerformanceState) error {
	info, err := host.InfoWithContext(ctx)
	if err != nil {
		return err
	}
	cpuItems, err := cpu.InfoWithContext(ctx)
	if err != nil {
		return err
	}
	usage, err := cpu.PercentWithContext(ctx, time.Second, false)
	if err != nil {
		return err
	}
	memory, err := collector.CollectLocalMemory(ctx)
	if err != nil {
		return err
	}
	privateIPs, publicIPs, interfaces, err := collector.CollectLocalInterfaces()
	if err != nil {
		return err
	}
	osRelease := strings.TrimSpace(info.Platform + " " + info.PlatformVersion)
	if osRelease == "" {
		osRelease = info.OS
	}
	report := assetbiz.SiteGatewaySelfReport{
		HostID: hostID,
		Snapshot: assetbiz.AgentReportRequest{
			Hostname: info.Hostname, OS: osRelease, Kernel: info.KernelVersion, Arch: info.KernelArch,
			Uptime: collector.FormatUptime(info.Uptime), CPU: collector.LocalCPUInfo(ctx, cpuItems, usage),
			Memory: memory, Disk: collector.CollectLocalDisks(ctx),
			PrivateIPs: privateIPs, PublicIPs: publicIPs, Interfaces: interfaces,
			TopProcesses:   collectSelfTopProcesses(ctx),
			ListeningPorts: collectSelfListeningPorts(ctx),
			ConfigSummary: assetbiz.AgentConfigSummary{
				OSRelease: osRelease, Kernel: info.KernelVersion, Arch: info.KernelArch,
				Timezone: time.Local.String(),
			},
		},
	}
	collectSelfPerformance(ctx, &report.Snapshot, performance)
	return g.call(ctx, http.MethodPost, "/self-report", report, nil)
}
