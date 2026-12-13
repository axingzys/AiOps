package asset

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// These commands are fixed server-side; no asset metadata or browser input is
// interpolated. /etc/os-release is read as data, never sourced as shell code.
const terminalMonitorCommand = `LC_ALL=C; export LC_ALL
if [ "$(uname -s 2>/dev/null)" != Linux ]; then
  printf '__OPSHUB_MONITOR_UNSUPPORTED__\n'; exit 0
fi
printf '\n__OPSHUB_MONITOR_stat__\n'; sed -n '/^cpu/p' /proc/stat 2>/dev/null
printf '\n__OPSHUB_MONITOR_memory__\n'; cat /proc/meminfo 2>/dev/null
printf '\n__OPSHUB_MONITOR_load__\n'; cat /proc/loadavg 2>/dev/null
printf '\n__OPSHUB_MONITOR_uptime__\n'; cat /proc/uptime 2>/dev/null
printf '\n__OPSHUB_MONITOR_network__\n'; cat /proc/net/dev 2>/dev/null
`

const terminalMonitorSystemCommand = `printf '\n__OPSHUB_MONITOR_hostname__\n'; cat /proc/sys/kernel/hostname 2>/dev/null
printf '\n__OPSHUB_MONITOR_os__\n'; sed -n 's/^PRETTY_NAME=//p' /etc/os-release 2>/dev/null
printf '\n__OPSHUB_MONITOR_architecture__\n'; uname -m 2>/dev/null
printf '\n__OPSHUB_MONITOR_kernel__\n'; uname -r 2>/dev/null
`

const terminalMonitorDiskCommand = `printf '\n__OPSHUB_MONITOR_disks__\n'
if command -v timeout >/dev/null 2>&1; then timeout 2 df -P -k -T -l 2>/dev/null; else df -P -k -T -l 2>/dev/null; fi
printf '\n__OPSHUB_MONITOR_disk_status__\n%s\n' "$?"
`

type terminalMonitorCounters struct {
	time              time.Time
	uptime            float64
	uptimeValid       bool
	cpuTotal, cpuIdle uint64
	cpuValid          bool
	network           map[string][2]uint64
}

type terminalMonitorCollector struct {
	execute        func(context.Context, string) ([]byte, error)
	previous       *terminalMonitorCounters
	system         *terminalMonitorSystem
	disks          []terminalMonitorDisk
	disksSampledAt *time.Time
	diskAttempt    time.Time
	diskError      string
	unsupported    bool
}

func (c *terminalMonitorCollector) collect(ctx context.Context) (*terminalMonitorSnapshot, error) {
	if c.unsupported {
		return nil, errTerminalMonitorUnsupported
	}
	now := time.Now()
	collectSystem := c.system == nil
	collectDisks := c.diskAttempt.IsZero() || now.Sub(c.diskAttempt) >= terminalMonitorDiskInterval
	command := terminalMonitorCommand
	if collectSystem {
		command += terminalMonitorSystemCommand
	}
	if collectDisks {
		command += terminalMonitorDiskCommand
		c.diskAttempt = now
	}
	command += "\nexit 0\n"
	// Explicitly select a POSIX shell even when the login shell is fish/csh.
	command = "sh -c '" + strings.ReplaceAll(command, "'", "'\"'\"'") + "'"
	data, err := c.execute(ctx, command)
	if err != nil {
		c.previous = nil
		if collectDisks {
			c.diskError = "磁盘采集暂不可用"
		}
		return nil, err
	}
	snapshot, counters, err := parseTerminalMonitorSample(string(data), time.Now().UTC(), c.previous)
	if err != nil {
		c.previous = nil
		c.unsupported = errors.Is(err, errTerminalMonitorUnsupported)
		return nil, err
	}
	c.previous = counters
	if collectSystem && snapshot.System != nil {
		if snapshot.System.Hostname != "" && snapshot.System.Architecture != "" && snapshot.System.Kernel != "" {
			c.system = snapshot.System
		} else {
			snapshot.Errors["system"] = "系统基本信息暂不完整，将重试"
		}
	}
	if c.system != nil {
		system := *c.system
		if snapshot.System != nil {
			system.UptimeSeconds = snapshot.System.UptimeSeconds
		}
		snapshot.System = &system
	}
	if collectDisks {
		c.diskError = snapshot.Errors["disks"]
		if c.diskError == "" {
			c.disks = snapshot.Disks
			sampledAt := snapshot.SampledAt
			c.disksSampledAt = &sampledAt
		}
	}
	if c.disks != nil {
		snapshot.Disks = c.disks
	}
	snapshot.DisksSampledAt = c.disksSampledAt
	if c.diskError != "" {
		snapshot.Errors["disks"] = c.diskError
	}
	return snapshot, nil
}

func parseTerminalMonitorSample(data string, now time.Time, previous *terminalMonitorCounters) (*terminalMonitorSnapshot, *terminalMonitorCounters, error) {
	if len(data) > terminalMonitorOutputLimit {
		return nil, nil, errTerminalMonitorOutputLimit
	}
	builders := make(map[string]*strings.Builder)
	var key string
	for _, line := range strings.Split(data, "\n") {
		if line == "__OPSHUB_MONITOR_UNSUPPORTED__" {
			return nil, nil, errTerminalMonitorUnsupported
		}
		if strings.HasPrefix(line, "__OPSHUB_MONITOR_") && strings.HasSuffix(line, "__") {
			key = strings.TrimSuffix(strings.TrimPrefix(line, "__OPSHUB_MONITOR_"), "__")
			switch key {
			case "stat", "memory", "load", "uptime", "network", "hostname", "os", "architecture", "kernel", "disks", "disk_status":
				builders[key] = &strings.Builder{}
			default:
				key = ""
			}
		} else if key != "" {
			builders[key].WriteString(line)
			builders[key].WriteByte('\n')
		}
	}
	sections := make(map[string]string, len(builders))
	for name, builder := range builders {
		sections[name] = builder.String()
	}
	if _, ok := sections["stat"]; !ok {
		return nil, nil, errors.New("监控采集未返回有效数据")
	}
	snapshot := &terminalMonitorSnapshot{SampledAt: now, Errors: make(map[string]string), Network: make([]terminalMonitorNetwork, 0), Disks: make([]terminalMonitorDisk, 0)}
	counters := &terminalMonitorCounters{time: now, network: make(map[string][2]uint64)}
	uptimeFields := strings.Fields(sections["uptime"])
	if len(uptimeFields) > 0 {
		if value, err := terminalMonitorNumber(uptimeFields[0]); err == nil {
			counters.uptime = value
			counters.uptimeValid = true
			snapshot.System = &terminalMonitorSystem{
				Hostname: terminalMonitorText(sections["hostname"]), OS: strings.Trim(terminalMonitorText(sections["os"]), "\"'"),
				Architecture: terminalMonitorText(sections["architecture"]), Kernel: terminalMonitorText(sections["kernel"]), UptimeSeconds: value,
			}
			if snapshot.System.OS == "" {
				snapshot.System.OS = "Linux"
			}
		}
	}
	if snapshot.System == nil {
		snapshot.Errors["system"] = "无法读取系统运行时间"
	}
	if previous != nil && counters.uptimeValid && previous.uptimeValid && counters.uptime < previous.uptime {
		previous = nil
	}
	if cpu, total, idle, err := parseTerminalMonitorCPU(sections["stat"], sections["load"]); err == nil {
		counters.cpuTotal, counters.cpuIdle, counters.cpuValid = total, idle, true
		if previous != nil && previous.cpuValid && total > previous.cpuTotal && idle >= previous.cpuIdle {
			deltaTotal, deltaIdle := total-previous.cpuTotal, idle-previous.cpuIdle
			if deltaIdle <= deltaTotal {
				value := 100 * float64(deltaTotal-deltaIdle) / float64(deltaTotal)
				cpu.UsagePercent = &value
			}
		}
		snapshot.CPU = cpu
	} else {
		snapshot.Errors["cpu"] = "无法读取 CPU 或系统负载"
	}
	if memory, err := parseTerminalMonitorMemory(sections["memory"]); err == nil {
		snapshot.Memory = memory
	} else {
		snapshot.Errors["memory"] = "无法读取内存信息"
	}
	if network, err := parseTerminalMonitorNetwork(sections["network"]); err == nil {
		counters.network = network
		for _, line := range strings.Split(sections["network"], "\n") {
			name, _, ok := strings.Cut(line, ":")
			name = strings.TrimSpace(name)
			current, exists := network[name]
			if !ok || !exists {
				continue
			}
			item := terminalMonitorNetwork{Name: name}
			if previous != nil && counters.uptimeValid && previous.uptimeValid {
				// Remote uptime is sampled beside the counters, so an occasional
				// slow df invocation does not distort the displayed network rate.
				seconds := counters.uptime - previous.uptime
				before, found := previous.network[name]
				if found && seconds > 0 && current[0] >= before[0] && current[1] >= before[1] {
					recv, sent := float64(current[0]-before[0])/seconds, float64(current[1]-before[1])/seconds
					item.ReceiveBytesPerSecond, item.TransmitBytesPerSecond = &recv, &sent
				}
			}
			snapshot.Network = append(snapshot.Network, item)
		}
	} else {
		snapshot.Errors["network"] = "无法读取网卡流量"
	}
	if diskData, ok := sections["disks"]; ok {
		if disks, err := parseTerminalMonitorDisks(diskData); err == nil && strings.TrimSpace(sections["disk_status"]) == "0" {
			snapshot.Disks = disks
		} else {
			snapshot.Errors["disks"] = "无法读取本地磁盘容量"
		}
	}
	return snapshot, counters, nil
}

func parseTerminalMonitorCPU(stat, load string) (*terminalMonitorCPU, uint64, uint64, error) {
	var total, idle uint64
	cores := 0
	found := false
	for _, line := range strings.Split(stat, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if strings.HasPrefix(fields[0], "cpu") && fields[0] != "cpu" {
			if _, err := strconv.Atoi(strings.TrimPrefix(fields[0], "cpu")); err == nil {
				cores++
			}
		}
		if fields[0] != "cpu" {
			continue
		}
		if len(fields) < 5 {
			return nil, 0, 0, errors.New("invalid CPU counters")
		}
		// guest/guest_nice are already included in user/nice and must not be added.
		for i := 1; i < len(fields) && i <= 8; i++ {
			value, err := strconv.ParseUint(fields[i], 10, 64)
			if err != nil || math.MaxUint64-total < value {
				return nil, 0, 0, errors.New("invalid CPU counter")
			}
			total += value
			if i == 4 || i == 5 {
				idle += value
			}
		}
		found = true
	}
	fields := strings.Fields(load)
	if !found || cores == 0 || len(fields) < 3 {
		return nil, 0, 0, errors.New("missing CPU or load")
	}
	values := [3]float64{}
	for i := range values {
		value, err := terminalMonitorNumber(fields[i])
		if err != nil {
			return nil, 0, 0, err
		}
		values[i] = value
	}
	return &terminalMonitorCPU{Cores: cores, Load1: values[0], Load5: values[1], Load15: values[2]}, total, idle, nil
}

func parseTerminalMonitorMemory(data string) (*terminalMonitorMemory, error) {
	values := make(map[string]uint64)
	for _, line := range strings.Split(data, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		value, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil || value > math.MaxUint64/1024 {
			return nil, errors.New("invalid memory counter")
		}
		values[strings.TrimSuffix(fields[0], ":")] = value * 1024
	}
	total := values["MemTotal"]
	free, hasFree := values["MemFree"]
	if total == 0 || !hasFree {
		return nil, errors.New("missing memory counters")
	}
	// Bound each term by total before arithmetic, so malformed counters cannot wrap.
	cached := terminalMonitorCappedSum(total, values["Cached"], values["SReclaimable"])
	shmem := min(values["Shmem"], cached)
	cached = min(cached-shmem, total)
	available, hasAvailable := values["MemAvailable"]
	if !hasAvailable {
		available = terminalMonitorCappedSum(total, free, values["Buffers"], cached)
	}
	available = min(available, total)
	swapTotal := values["SwapTotal"]
	return &terminalMonitorMemory{TotalBytes: total, AvailableBytes: available, UsedBytes: total - available,
		CachedBytes: cached, SwapTotalBytes: swapTotal, SwapUsedBytes: swapTotal - min(values["SwapFree"], swapTotal)}, nil
}

func parseTerminalMonitorNetwork(data string) (map[string][2]uint64, error) {
	items := make(map[string][2]uint64)
	for _, line := range strings.Split(data, "\n") {
		name, values, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		fields := strings.Fields(values)
		if name == "" || len(name) > 128 || len(fields) < 16 || len(items) >= 256 {
			return nil, errors.New("invalid network counters")
		}
		recv, recvErr := strconv.ParseUint(fields[0], 10, 64)
		sent, sentErr := strconv.ParseUint(fields[8], 10, 64)
		if recvErr != nil || sentErr != nil {
			return nil, errors.New("invalid network bytes")
		}
		items[name] = [2]uint64{recv, sent}
	}
	if len(items) == 0 {
		return nil, errors.New("missing network counters")
	}
	return items, nil
}

func parseTerminalMonitorDisks(data string) ([]terminalMonitorDisk, error) {
	lines := strings.Split(strings.TrimSpace(data), "\n")
	if len(lines) < 2 || !strings.Contains(lines[0], "Filesystem") {
		return nil, errors.New("invalid disk output")
	}
	items := make([]terminalMonitorDisk, 0)
	for _, line := range lines[1:] {
		fields := strings.Fields(line)
		if len(fields) < 7 {
			return nil, errors.New("invalid disk row")
		}
		switch fields[1] {
		case "tmpfs", "devtmpfs", "squashfs", "proc", "sysfs", "cgroup", "cgroup2", "devpts", "debugfs", "tracefs", "securityfs":
			continue
		}
		if len(items) >= 256 {
			return nil, errors.New("too many mount points")
		}
		values := [3]uint64{}
		for i := range values {
			if i == 2 {
				// Filesystems can report negative availability after reserved
				// blocks are consumed. Keep the full filesystem visible.
				available, err := strconv.ParseInt(fields[i+2], 10, 64)
				if err != nil || uint64(max(available, 0)) > math.MaxUint64/1024 {
					return nil, errors.New("invalid disk availability")
				}
				values[i] = uint64(max(available, 0)) * 1024
				continue
			}
			value, err := strconv.ParseUint(fields[i+2], 10, 64)
			if err != nil || value > math.MaxUint64/1024 {
				return nil, errors.New("invalid disk capacity")
			}
			values[i] = value * 1024
		}
		if values[0] == 0 {
			continue
		}
		usage, err := terminalMonitorNumber(strings.TrimSuffix(fields[5], "%"))
		if err != nil {
			return nil, errors.New("invalid disk usage")
		}
		items = append(items, terminalMonitorDisk{Mount: terminalMonitorText(strings.Join(fields[6:], " ")), Filesystem: terminalMonitorText(fields[1]),
			TotalBytes: values[0], UsedBytes: values[1], AvailableBytes: values[2], UsagePercent: min(usage, 100)})
	}
	return items, nil
}

func terminalMonitorNumber(value string) (float64, error) {
	number, err := strconv.ParseFloat(value, 64)
	if err != nil || math.IsNaN(number) || math.IsInf(number, 0) || number < 0 {
		return 0, fmt.Errorf("invalid monitor number %q", value)
	}
	return number, nil
}

func terminalMonitorText(value string) string {
	value = strings.TrimSpace(value)
	if len(value) > 512 {
		value = value[:512]
	}
	return value
}

func terminalMonitorCappedSum(limit uint64, values ...uint64) uint64 {
	var total uint64
	for _, value := range values {
		total += min(value, limit-total)
	}
	return total
}
