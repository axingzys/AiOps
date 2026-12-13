package collector

import (
	"context"
	"fmt"
	"net"
	"sort"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/mem"
)

type NetworkInterface struct {
	Name      string   `json:"name"`
	Hardware  string   `json:"hardware"`
	Addresses []string `json:"addresses"`
}

func LocalCPUInfo(ctx context.Context, cpuItems []cpu.InfoStat, cpuPercent []float64) CPUInfo {
	var info CPUInfo
	if len(cpuItems) > 0 {
		totalCores := 0
		totalThreads := 0
		for _, item := range cpuItems {
			totalCores += int(item.Cores)
			if item.Cores > 0 {
				totalThreads += int(item.Cores)
			}
		}
		info = CPUInfo{
			ModelName: cpuItems[0].ModelName,
			Cores:     totalCores,
			Threads:   max(totalThreads, len(cpuItems)),
			Usage:     firstFloat(cpuPercent),
			MHz:       cpuItems[0].Mhz,
			VendorID:  cpuItems[0].VendorID,
		}
	}

	if cpuCounts, err := cpu.CountsWithContext(ctx, true); err == nil && cpuCounts > 0 {
		info.Threads = cpuCounts
	}

	return info
}

func CollectLocalMemory(ctx context.Context) (MemoryInfo, error) {
	virtual, err := mem.VirtualMemoryWithContext(ctx)
	if err != nil {
		return MemoryInfo{}, err
	}
	info := MemoryInfo{Total: virtual.Total, Used: virtual.Used, Free: virtual.Free, Available: virtual.Available, Usage: virtual.UsedPercent}
	if swap, err := mem.SwapMemoryWithContext(ctx); err == nil {
		info.SwapTotal, info.SwapUsed = swap.Total, swap.Used
	}
	return info, nil
}

func CollectLocalInterfaces() ([]string, []string, []NetworkInterface, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, nil, nil, err
	}

	privateSet := make(map[string]struct{})
	publicSet := make(map[string]struct{})
	items := make([]NetworkInterface, 0, len(ifaces))

	for _, iface := range ifaces {
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}

		addresses := make([]string, 0, len(addrs))
		for _, addr := range addrs {
			ip, _, err := net.ParseCIDR(addr.String())
			if err != nil || ip == nil {
				continue
			}
			if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
				continue
			}

			addrText := ip.String()
			addresses = append(addresses, addrText)
			switch {
			case ip.IsPrivate():
				privateSet[addrText] = struct{}{}
			case ip.IsGlobalUnicast():
				publicSet[addrText] = struct{}{}
			}
		}

		if len(addresses) == 0 {
			continue
		}

		items = append(items, NetworkInterface{
			Name:      iface.Name,
			Hardware:  iface.HardwareAddr.String(),
			Addresses: addresses,
		})
	}

	return mapKeysSorted(privateSet), mapKeysSorted(publicSet), items, nil
}

func CollectLocalDisks(ctx context.Context) []DiskInfo {
	partitions, err := disk.PartitionsWithContext(ctx, true)
	if err != nil {
		return nil
	}

	items := make([]DiskInfo, 0, len(partitions))
	for _, partition := range partitions {
		usage, err := disk.UsageWithContext(ctx, partition.Mountpoint)
		if err != nil {
			continue
		}
		items = append(items, DiskInfo{
			Device:      partition.Device,
			MountPoint:  partition.Mountpoint,
			Fstype:      partition.Fstype,
			Total:       usage.Total,
			Used:        usage.Used,
			Free:        usage.Free,
			Usage:       usage.UsedPercent,
			InodesTotal: usage.InodesTotal,
			InodesUsed:  usage.InodesUsed,
			InodesFree:  usage.InodesFree,
			InodeUsage:  firstNonZeroFloat(usage.InodesUsedPercent, inodeUsagePercent(usage.InodesUsed, usage.InodesTotal)),
			ReadOnly:    partitionReadonly(partition),
		})
	}

	sort.Slice(items, func(i, j int) bool {
		return items[i].MountPoint < items[j].MountPoint
	})
	return items
}

func FormatUptime(seconds uint64) string {
	d := time.Duration(seconds) * time.Second
	days := d / (24 * time.Hour)
	d -= days * 24 * time.Hour
	hours := d / time.Hour
	d -= hours * time.Hour
	minutes := d / time.Minute

	parts := make([]string, 0, 3)
	if days > 0 {
		parts = append(parts, fmt.Sprintf("%dd", days))
	}
	if hours > 0 {
		parts = append(parts, fmt.Sprintf("%dh", hours))
	}
	if minutes > 0 {
		parts = append(parts, fmt.Sprintf("%dm", minutes))
	}
	if len(parts) == 0 {
		parts = append(parts, fmt.Sprintf("%ds", seconds))
	}
	return strings.Join(parts, " ")
}

func inodeUsagePercent(used, total uint64) float64 {
	if total == 0 {
		return 0
	}
	return float64(used) / float64(total) * 100
}

func partitionReadonly(partition disk.PartitionStat) bool {
	for _, opt := range partition.Opts {
		if strings.EqualFold(strings.TrimSpace(opt), "ro") {
			return true
		}
	}
	return false
}

func mapKeysSorted(items map[string]struct{}) []string {
	values := make([]string, 0, len(items))
	for key := range items {
		values = append(values, key)
	}
	sort.Strings(values)
	return values
}

func firstFloat(items []float64) float64 {
	if len(items) == 0 {
		return 0
	}
	return items[0]
}

func firstNonZeroFloat(values ...float64) float64 {
	for _, value := range values {
		if value != 0 {
			return value
		}
	}
	return 0
}
