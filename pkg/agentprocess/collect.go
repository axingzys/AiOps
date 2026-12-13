package agentprocess

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/shirou/gopsutil/v4/process"
)

// CollectFullSnapshot samples all currently running processes with a single
// shared 250ms CPU interval and confirms PID liveness after measurement.
func CollectFullSnapshot(
	ctx context.Context,
	sanitizeCommand func(string) string,
	displayName func(name, command string) string,
) (Snapshot, error) {
	started := time.Now()
	processes, err := process.ProcessesWithContext(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	memory, err := mem.VirtualMemoryWithContext(ctx)
	if err != nil || memory.Total == 0 {
		return Snapshot{}, fmt.Errorf("无法读取主机内存总量")
	}
	result := Snapshot{Version: SnapshotVersion, StartedAt: started, Items: []Process{}}
	if count, err := cpu.CountsWithContext(ctx, true); err == nil && count > 0 {
		result.LogicalCPUCount, result.CPUCountSource = count, "agent"
	}
	entries := make([]*snapshotEntry, 0, len(processes))
	for _, proc := range processes {
		if proc.Pid <= 0 {
			continue
		}
		entries = append(entries, &snapshotEntry{
			proc:        proc,
			item:        Process{PID: int(proc.Pid)},
			sanitize:    sanitizeCommand,
			displayName: displayName,
		})
	}
	for _, entry := range entries {
		if ctx.Err() == nil {
			entry.prime(ctx)
		}
	}
	// Percent(0) primes cumulative counters. One shared interval avoids a
	// blocking wait per process and measures this scan, not lifetime averages.
	waitSnapshotInterval(ctx)
	retry := []*snapshotEntry{}
	for _, entry := range entries {
		entry.read(ctx, memory.Total)
		if !entry.exited && !entry.measured && ctx.Err() == nil {
			retry = append(retry, entry)
		}
	}
	if len(retry) > 0 && ctx.Err() == nil {
		waitSnapshotInterval(ctx)
		for _, entry := range retry {
			entry.read(ctx, memory.Total)
		}
	}
	for _, entry := range entries {
		// Recheck identity after sampling: a recycled PID must never combine
		// counters or metadata from two different processes.
		if !entry.exited && ctx.Err() == nil {
			entry.confirm(ctx)
		}
		if entry.exited {
			result.ExitedCount++
		} else if entry.measured && entry.err == nil {
			result.Items = append(result.Items, entry.item)
		} else {
			reason := "进程采集失败"
			if entry.err != nil {
				reason = entry.err.Error()
			}
			result.Failures = append(result.Failures, Failure{PID: entry.item.PID, Name: entry.item.Name, Reason: reason})
		}
	}
	result.Total = len(result.Items) + len(result.Failures)
	result.Complete = ctx.Err() == nil && len(result.Failures) == 0 && len(result.Items) > 0
	if ctx.Err() != nil {
		result.Error = "进程采集超时"
	} else if len(result.Failures) > 0 {
		result.Error = fmt.Sprintf("%d 个进程补采后仍读取失败", len(result.Failures))
	} else if len(result.Items) == 0 {
		result.Error = "未读取到有效进程"
	}
	result.CollectedAt = time.Now()
	sort.Slice(result.Items, func(i, j int) bool { return result.Items[i].PID < result.Items[j].PID })
	return result, nil
}

type snapshotEntry struct {
	proc        *process.Process
	item        Process
	sanitize    func(string) string
	displayName func(name, command string) string
	primed      bool
	measured    bool
	exited      bool
	err         error
}

func waitSnapshotInterval(ctx context.Context) {
	timer := time.NewTimer(250 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
	}
}

func (e *snapshotEntry) formatCommand(raw string) string {
	if e.sanitize != nil {
		return e.sanitize(raw)
	}
	return strings.TrimSpace(raw)
}

func (e *snapshotEntry) formatDisplayName(name, command string) string {
	if e.displayName != nil {
		return e.displayName(name, command)
	}
	return strings.TrimSpace(name)
}

func (e *snapshotEntry) prime(ctx context.Context) {
	e.item.StartTime, e.err = e.proc.CreateTimeWithContext(ctx)
	if e.err == nil {
		_, e.err = e.proc.PercentWithContext(ctx, 0)
		e.primed = e.err == nil
	}
	if name, err := e.proc.NameWithContext(ctx); err == nil {
		e.item.Name = strings.TrimSpace(name)
	}
	command, _ := e.proc.CmdlineWithContext(ctx)
	e.item.Command = e.formatCommand(command)
	e.item.DisplayName = e.formatDisplayName(e.item.Name, command)
}

func (e *snapshotEntry) confirm(ctx context.Context) {
	running, err := e.proc.IsRunningWithContext(ctx)
	if errors.Is(err, process.ErrorProcessNotRunning) || os.IsNotExist(err) || (err == nil && !running) {
		e.exited = true
		e.measured = false
	} else if err != nil {
		e.err = fmt.Errorf("无法确认进程身份: %w", err)
		e.measured = false
	}
}

func (e *snapshotEntry) read(ctx context.Context, totalMemory uint64) {
	if ctx.Err() != nil {
		e.err = errors.New("进程采集超时")
		return
	}
	e.measured, e.err = false, nil
	if !e.primed || e.item.StartTime <= 0 {
		e.prime(ctx)
		if e.err == nil {
			e.err = errors.New("CPU 采样尚未完成")
		}
	} else {
		if e.item.Name == "" {
			e.item.Name, e.err = e.proc.NameWithContext(ctx)
		}
		cpuVal, cpuErr := e.proc.PercentWithContext(ctx, 0)
		memory, memoryErr := e.proc.MemoryInfoWithContext(ctx)
		switch {
		case e.err != nil || strings.TrimSpace(e.item.Name) == "":
			e.err = errors.New("无法读取进程名称")
		case cpuErr != nil:
			e.err = fmt.Errorf("CPU 读取失败: %w", cpuErr)
		case memoryErr != nil:
			e.err = fmt.Errorf("内存读取失败: %w", memoryErr)
		case memory == nil:
			e.err = errors.New("内存读取失败")
		default:
			percent := 100 * float64(memory.RSS) / float64(totalMemory)
			e.item.CPUPercent, e.item.MemoryPercent = &cpuVal, &percent
			e.item.DisplayName = e.formatDisplayName(e.item.Name, e.item.Command)
			e.measured = e.item.Measured()
			if !e.measured {
				e.err = errors.New("进程采样值无效")
			}
		}
	}
	e.confirm(ctx)
}
