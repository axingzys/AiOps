package asset

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/ydcloud-dy/opshub/pkg/collector"
)

func inspectionCPUModel(host *Host) string {
	var cpu collector.CPUInfo
	_ = json.Unmarshal([]byte(host.CPUInfo), &cpu)
	return cpu.ModelName
}

func inspectionBasicInformation(report *HostInspectionReport) []*HostInspectionKeyValueVO {
	var frozen struct {
		Host map[string]any `json:"host"`
	}
	_ = json.Unmarshal([]byte(report.SnapshotJSON), &frozen)
	var resources map[string]any
	_ = json.Unmarshal([]byte(report.ResourceSummaryJSON), &resources)
	mode := firstNonEmptyString(mapString(frozen.Host, "managementMode"), report.ManagementModeSnapshot)
	mode = map[string]string{"agent": "Agent", "ssh": "SSH", "winrm": "WinRM"}[mode]
	value := func(key string) string { return firstNonEmptyString(mapString(frozen.Host, key), "—") }
	osHost := strings.TrimSpace(mapString(frozen.Host, "hostname"))
	assetName := strings.TrimSpace(report.HostNameSnapshot)
	hostDisplay := firstNonEmptyString(assetName, osHost, "—")
	if assetName != "" && osHost != "" && !strings.EqualFold(assetName, osHost) {
		hostDisplay = fmt.Sprintf("%s（OS: %s）", assetName, osHost)
	}
	return []*HostInspectionKeyValueVO{
		{Key: "hostName", Label: "主机名称", Value: hostDisplay},
		{Key: "hostIp", Label: "主机 IP", Value: firstNonEmptyString(report.HostIPSnapshot, "—")},
		{Key: "os", Label: "操作系统", Value: value("os")},
		{Key: "arch", Label: "系统架构", Value: value("arch")},
		{Key: "kernel", Label: "内核版本", Value: value("kernel")},
		{Key: "managementMode", Label: "采集方式", Value: firstNonEmptyString(mode, "—")},
		{Key: "cpuModel", Label: "CPU 型号", Value: value("cpuModel")},
		{Key: "cpuCores", Label: "CPU 核数", Value: inspectionBasicNumber(resources["cpuCores"], " 核")},
		{Key: "memoryTotal", Label: "内存容量", Value: inspectionBasicBytes(resources["memoryTotal"])},
		{Key: "diskTotal", Label: "磁盘容量", Value: inspectionBasicBytes(resources["diskTotal"])},
		{Key: "groupName", Label: "所属分组", Value: firstNonEmptyString(report.HostGroupNameSnapshot, "—")},
		{Key: "uptime", Label: "系统运行时长", Value: firstNonEmptyString(mapString(resources, "uptime"), "—")},
	}
}

func inspectionBasicNumber(value any, suffix string) string {
	if n, ok := value.(float64); ok && n > 0 {
		return fmt.Sprintf("%.0f%s", n, suffix)
	}
	return "—"
}

func inspectionBasicBytes(value any) string {
	n, ok := value.(float64)
	if !ok || n <= 0 {
		return "—"
	}
	units := []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB"}
	i := 0
	for n >= 1024 && i < len(units)-1 {
		n /= 1024
		i++
	}
	return fmt.Sprintf("%.2f %s", n, units[i])
}
