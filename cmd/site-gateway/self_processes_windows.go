//go:build windows

package main

import (
	"context"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/shirou/gopsutil/v4/process"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/pkg/agentprocess"
	"github.com/yusufpapurcu/wmi"
)

type windowsPerfProcRow struct {
	IDProcess            uint32
	Name                 string
	PercentProcessorTime uint64
	Timestamp_Sys100NS   uint64
	WorkingSet           uint64
}

type windowsProcessMetaRow struct {
	ProcessId      uint32
	Name           string
	CreationDate   *string
	CommandLine    *string
	WorkingSetSize uint64
}

func newSelfWMIClient() (*wmi.SWbemServices, error) {
	return wmi.InitializeSWbemServices(&wmi.Client{
		AllowMissingFields: true,
		NonePtrZero:        true,
		PtrNil:             true,
	})
}

func collectSelfFullProcessSnapshot(ctx context.Context) (agentprocess.Snapshot, error) {
	snapshot, err := collectWindowsSelfProcessSnapshotWMI(ctx)
	if err == nil && snapshot.Complete {
		return snapshot, nil
	}
	if err != nil {
		log.Printf("网关本机 WMI 进程快照采集回退: %v", err)
	}
	fallback, fbErr := agentprocess.CollectFullSnapshot(ctx, sanitizeSelfCommand, nil)
	if fbErr == nil {
		if fallback.LogicalCPUCount > 0 {
			fallback.CPUCountSource = "site_gateway"
		}
		return fallback, nil
	}
	if err != nil {
		return agentprocess.Snapshot{}, err
	}
	return snapshot, nil
}

// collectWindowsSelfProcessSnapshotWMI samples process CPU and memory via WMI
// counters, which remain readable under NT AUTHORITY\LocalService without
// opening administrative handles to SYSTEM processes.
func collectWindowsSelfProcessSnapshotWMI(ctx context.Context) (agentprocess.Snapshot, error) {
	started := time.Now()
	memory, err := mem.VirtualMemoryWithContext(ctx)
	if err != nil || memory.Total == 0 {
		return agentprocess.Snapshot{}, fmt.Errorf("无法读取主机内存总量")
	}
	logicalCPUs, _ := cpu.CountsWithContext(ctx, true)
	bootTimeSec, _ := host.BootTimeWithContext(ctx)
	fallbackStartMS := started.UnixMilli()
	if bootTimeSec > 0 {
		fallbackStartMS = int64(bootTimeSec) * 1000
	}

	client, err := newSelfWMIClient()
	if err != nil {
		return agentprocess.Snapshot{}, err
	}
	defer client.Close()

	var firstSample []windowsPerfProcRow
	if err := client.Query("SELECT IDProcess, Name, PercentProcessorTime, Timestamp_Sys100NS, WorkingSet FROM Win32_PerfRawData_PerfProc_Process", &firstSample); err != nil {
		return agentprocess.Snapshot{}, err
	}

	timer := time.NewTimer(250 * time.Millisecond)
	select {
	case <-timer.C:
	case <-ctx.Done():
		timer.Stop()
		return agentprocess.Snapshot{}, ctx.Err()
	}

	var secondSample []windowsPerfProcRow
	if err := client.Query("SELECT IDProcess, Name, PercentProcessorTime, Timestamp_Sys100NS, WorkingSet FROM Win32_PerfRawData_PerfProc_Process", &secondSample); err != nil {
		return agentprocess.Snapshot{}, err
	}

	var metaRows []windowsProcessMetaRow
	if err := client.Query("SELECT ProcessId, Name, CreationDate, CommandLine FROM Win32_Process", &metaRows); err != nil {
		log.Printf("网关本机 Win32_Process 元数据读取失败: %v", err)
	}

	firstByPID := indexWindowsPerfProcRows(firstSample)
	secondByPID := indexWindowsPerfProcRows(secondSample)
	metaByPID := make(map[int]windowsProcessMetaRow, len(metaRows))
	for _, row := range metaRows {
		if row.ProcessId > 0 {
			metaByPID[int(row.ProcessId)] = row
		}
	}

	result := agentprocess.Snapshot{
		Version:     agentprocess.SnapshotVersion,
		StartedAt:   started,
		Items:       make([]agentprocess.Process, 0, len(secondByPID)),
		CollectedAt: time.Now(),
	}
	if logicalCPUs > 0 {
		result.LogicalCPUCount = logicalCPUs
		result.CPUCountSource = "site_gateway"
	}

	for pid := range firstByPID {
		if _, alive := secondByPID[pid]; !alive {
			result.ExitedCount++
		}
	}

	for pid, cur := range secondByPID {
		prev, existed := firstByPID[pid]
		var cpuVal float64
		if existed && cur.Timestamp_Sys100NS > prev.Timestamp_Sys100NS && cur.PercentProcessorTime >= prev.PercentProcessorTime {
			cpuVal = float64(cur.PercentProcessorTime-prev.PercentProcessorTime) * 100 / float64(cur.Timestamp_Sys100NS-prev.Timestamp_Sys100NS)
		}
		memVal := 100 * float64(cur.WorkingSet) / float64(memory.Total)
		if memVal < 0 {
			memVal = 0
		}
		name := normalizeWindowsPerfProcName(cur.Name)
		command := ""
		startMS := fallbackStartMS
		if meta, ok := metaByPID[pid]; ok {
			if trimmed := strings.TrimSpace(meta.Name); trimmed != "" {
				name = trimmed
			}
			if meta.CommandLine != nil {
				command = sanitizeSelfCommand(*meta.CommandLine)
			}
			if meta.CreationDate != nil {
				if parsedMS, ok := parseWindowsCIMTime(*meta.CreationDate); ok {
					startMS = parsedMS
				}
			}
		}
		if name == "" {
			name = fmt.Sprintf("pid-%d", pid)
		}
		cpuCopy := cpuVal
		memCopy := memVal
		result.Items = append(result.Items, agentprocess.Process{
			PID:           pid,
			StartTime:     startMS,
			Name:          name,
			DisplayName:   name,
			Command:       command,
			CPUPercent:    &cpuCopy,
			MemoryPercent: &memCopy,
		})
	}

	sort.Slice(result.Items, func(i, j int) bool { return result.Items[i].PID < result.Items[j].PID })
	result.Total = len(result.Items)
	result.Complete = ctx.Err() == nil && len(result.Items) > 0
	if len(result.Items) == 0 {
		result.Error = "未读取到有效进程"
	}
	result.CollectedAt = time.Now()
	return result, nil
}

func indexWindowsPerfProcRows(rows []windowsPerfProcRow) map[int]windowsPerfProcRow {
	out := make(map[int]windowsPerfProcRow, len(rows))
	for _, row := range rows {
		if row.IDProcess == 0 {
			continue
		}
		trimmed := strings.TrimSpace(row.Name)
		if trimmed == "" || strings.EqualFold(trimmed, "_Total") || strings.EqualFold(trimmed, "Idle") {
			continue
		}
		out[int(row.IDProcess)] = row
	}
	return out
}

func normalizeWindowsPerfProcName(name string) string {
	trimmed := strings.TrimSpace(name)
	if idx := strings.IndexByte(trimmed, '#'); idx > 0 {
		trimmed = strings.TrimSpace(trimmed[:idx])
	}
	return trimmed
}

func collectSelfTopProcesses(ctx context.Context) []assetbiz.AgentProcessInfo {
	memory, err := mem.VirtualMemoryWithContext(ctx)
	if err != nil || memory.Total == 0 {
		return nil
	}
	client, err := newSelfWMIClient()
	if err != nil {
		log.Printf("网关本机 Top 进程 WMI 初始化失败: %v", err)
		return nil
	}
	defer client.Close()

	var rows []windowsPerfProcRow
	if err := client.Query("SELECT IDProcess, Name, WorkingSet FROM Win32_PerfRawData_PerfProc_Process", &rows); err != nil {
		log.Printf("网关本机 Top 进程性能计数器查询失败: %v", err)
		rows = nil
	}
	var metaRows []windowsProcessMetaRow
	if err := client.Query("SELECT ProcessId, Name, CommandLine, WorkingSetSize FROM Win32_Process", &metaRows); err != nil {
		log.Printf("网关本机 Top 进程元数据查询失败: %v", err)
		metaRows = nil
	}
	metaByPID := make(map[int]windowsProcessMetaRow, len(metaRows))
	for _, row := range metaRows {
		if row.ProcessId > 0 {
			metaByPID[int(row.ProcessId)] = row
		}
	}

	indexed := indexWindowsPerfProcRows(rows)
	items := make([]assetbiz.AgentProcessInfo, 0, max(len(indexed), len(metaByPID)))
	if len(indexed) > 0 {
		for pid, row := range indexed {
			name := normalizeWindowsPerfProcName(row.Name)
			command := ""
			workingSet := row.WorkingSet
			if meta, ok := metaByPID[pid]; ok {
				if trimmed := strings.TrimSpace(meta.Name); trimmed != "" {
					name = trimmed
				}
				if meta.CommandLine != nil {
					command = sanitizeSelfCommand(*meta.CommandLine)
				}
				if workingSet == 0 && meta.WorkingSetSize > 0 {
					workingSet = meta.WorkingSetSize
				}
			}
			if name == "" {
				continue
			}
			items = append(items, assetbiz.AgentProcessInfo{
				PID:           pid,
				Name:          name,
				DisplayName:   name,
				Command:       command,
				MemoryPercent: 100 * float64(workingSet) / float64(memory.Total),
			})
		}
	} else {
		for pid, meta := range metaByPID {
			name := strings.TrimSpace(meta.Name)
			if name == "" {
				continue
			}
			command := ""
			if meta.CommandLine != nil {
				command = sanitizeSelfCommand(*meta.CommandLine)
			}
			items = append(items, assetbiz.AgentProcessInfo{
				PID:           pid,
				Name:          name,
				DisplayName:   name,
				Command:       command,
				MemoryPercent: 100 * float64(meta.WorkingSetSize) / float64(memory.Total),
			})
		}
	}
	if len(items) == 0 {
		return nil
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].MemoryPercent == items[j].MemoryPercent {
			return items[i].PID < items[j].PID
		}
		return items[i].MemoryPercent > items[j].MemoryPercent
	})
	if len(items) > selfMaxTopProcesses {
		items = items[:selfMaxTopProcesses]
	}
	return items
}

func lookupSelfProcessIdentities(ctx context.Context, pids []int32) map[int32]selfProcessIdentity {
	out := make(map[int32]selfProcessIdentity, len(pids))
	if len(pids) == 0 {
		return out
	}
	wanted := make(map[int32]struct{}, len(pids))
	for _, pid := range pids {
		if pid > 0 {
			wanted[pid] = struct{}{}
		}
	}
	if client, err := newSelfWMIClient(); err == nil {
		defer client.Close()
		var rows []windowsProcessMetaRow
		if err := client.Query("SELECT ProcessId, Name, CommandLine FROM Win32_Process", &rows); err == nil {
			for _, row := range rows {
				pid := int32(row.ProcessId)
				if _, ok := wanted[pid]; !ok {
					continue
				}
				name := strings.TrimSpace(row.Name)
				if name == "" {
					continue
				}
				command := ""
				if row.CommandLine != nil {
					command = sanitizeSelfCommand(*row.CommandLine)
				}
				out[pid] = selfProcessIdentity{Name: name, DisplayName: name, Command: command}
			}
		} else {
			log.Printf("网关本机监听端口进程元数据查询失败: %v", err)
		}
	} else {
		log.Printf("网关本机监听端口 WMI 初始化失败: %v", err)
	}
	for pid := range wanted {
		if _, ok := out[pid]; ok {
			continue
		}
		proc, err := process.NewProcessWithContext(ctx, pid)
		if err != nil {
			continue
		}
		name, _ := proc.NameWithContext(ctx)
		name = strings.TrimSpace(name)
		cmdline, _ := proc.CmdlineWithContext(ctx)
		out[pid] = selfProcessIdentity{Name: name, DisplayName: name, Command: sanitizeSelfCommand(cmdline)}
	}
	return out
}
