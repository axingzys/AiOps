//go:build !windows

package main

import (
	"context"
	"sort"
	"strings"

	"github.com/shirou/gopsutil/v4/process"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/pkg/agentprocess"
)

func collectSelfFullProcessSnapshot(ctx context.Context) (agentprocess.Snapshot, error) {
	snapshot, err := agentprocess.CollectFullSnapshot(ctx, sanitizeSelfCommand, nil)
	if err == nil && snapshot.LogicalCPUCount > 0 {
		snapshot.CPUCountSource = "site_gateway"
	}
	return snapshot, err
}

func collectSelfTopProcesses(ctx context.Context) []assetbiz.AgentProcessInfo {
	ps, err := process.ProcessesWithContext(ctx)
	if err != nil {
		return nil
	}
	items := make([]assetbiz.AgentProcessInfo, 0, len(ps))
	for _, proc := range ps {
		if proc.Pid <= 0 {
			continue
		}
		name, _ := proc.NameWithContext(ctx)
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		cmdline, _ := proc.CmdlineWithContext(ctx)
		cpuPercent, _ := proc.CPUPercentWithContext(ctx)
		memPercent, _ := proc.MemoryPercentWithContext(ctx)
		items = append(items, assetbiz.AgentProcessInfo{
			PID:           int(proc.Pid),
			Name:          name,
			DisplayName:   name,
			Command:       sanitizeSelfCommand(cmdline),
			CPUPercent:    cpuPercent,
			MemoryPercent: float64(memPercent),
		})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].CPUPercent == items[j].CPUPercent {
			return items[i].MemoryPercent > items[j].MemoryPercent
		}
		return items[i].CPUPercent > items[j].CPUPercent
	})
	if len(items) > selfMaxTopProcesses {
		items = items[:selfMaxTopProcesses]
	}
	return items
}

func lookupSelfProcessIdentities(ctx context.Context, pids []int32) map[int32]selfProcessIdentity {
	out := make(map[int32]selfProcessIdentity, len(pids))
	for _, pid := range pids {
		if pid <= 0 {
			continue
		}
		proc, err := process.NewProcessWithContext(ctx, pid)
		if err != nil {
			continue
		}
		name, _ := proc.NameWithContext(ctx)
		name = strings.TrimSpace(name)
		cmdline, _ := proc.CmdlineWithContext(ctx)
		out[pid] = selfProcessIdentity{
			Name:        name,
			DisplayName: name,
			Command:     sanitizeSelfCommand(cmdline),
		}
	}
	return out
}
