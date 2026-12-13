package asset

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode"

	"gorm.io/gorm"
)

const (
	hostDiskCorrelationProcessLimit       = 5
	hostDiskCorrelationPortLimit          = 8
	hostDiskBusyPressureThreshold         = 70.0
	hostDiskAwaitPressureThresholdSeconds = 0.020
	hostDiskQueuePressureThreshold        = 5.0
	hostDiskCapacityRiskThreshold         = 90.0
)

type HostDiskProcessCorrelation struct {
	Device               string                     `json:"device"`
	DeviceType           string                     `json:"deviceType,omitempty"`
	Confidence           string                     `json:"confidence"`
	HasPressure          bool                       `json:"hasPressure"`
	HasCapacityRisk      bool                       `json:"hasCapacityRisk"`
	BusyRatioMax         *float64                   `json:"busyRatioMax,omitempty"`
	AwaitSecondsMax      *float64                   `json:"awaitSecondsMax,omitempty"`
	ReadAwaitSecondsMax  *float64                   `json:"readAwaitSecondsMax,omitempty"`
	WriteAwaitSecondsMax *float64                   `json:"writeAwaitSecondsMax,omitempty"`
	IOPSMax              *float64                   `json:"iopsMax,omitempty"`
	QueueDepthMax        *float64                   `json:"queueDepthMax,omitempty"`
	InFlightMax          *float64                   `json:"inFlightMax,omitempty"`
	MountPoints          []HostDiskMountCorrelation `json:"mountPoints"`
	TopProcesses         []AgentProcessInfo         `json:"topProcesses"`
	Ports                []AgentPortInfo            `json:"ports"`
	JVMWatches           []AgentWatchResult         `json:"jvmWatches"`
	Summary              string                     `json:"summary"`
	Action               string                     `json:"action"`
}

type HostDiskMountCorrelation struct {
	Device     string  `json:"device"`
	MountPoint string  `json:"mountPoint"`
	FSType     string  `json:"fstype"`
	Usage      float64 `json:"usage"`
	ReadOnly   bool    `json:"readOnly"`
}

type hostDiskCorrelationDevice struct {
	Device   string
	Type     string
	Pressure *HostDiskPressureDevicePoint
}

func BuildHostDiskProcessCorrelations(trend *HostMetricTrendVO, inventory *HostInventoryVO) []HostDiskProcessCorrelation {
	devices := hostDiskCorrelationDevices(trend, inventory)
	if len(devices) == 0 {
		return nil
	}
	processes := hostDiskCandidateProcesses(inventory, hostDiskCorrelationProcessLimit)
	ports := hostDiskCorrelationPorts(processes, inventory)
	jvmWatches := hostDiskCorrelationJVMWatches(processes, ports, inventory)

	result := make([]HostDiskProcessCorrelation, 0, len(devices))
	for _, device := range devices {
		item := HostDiskProcessCorrelation{
			Device:      device.Device,
			DeviceType:  device.Type,
			Confidence:  "inventory",
			MountPoints: hostDiskCorrelationMounts(device.Device, inventory),
			TopProcesses: copyAgentProcesses(processes,
				hostDiskCorrelationProcessLimit),
			Ports:      copyAgentPorts(ports, hostDiskCorrelationPortLimit),
			JVMWatches: copyAgentWatchResults(jvmWatches, hostDiskCorrelationPortLimit),
		}
		if device.Pressure != nil {
			item.Confidence = "candidate"
			item.BusyRatioMax = device.Pressure.BusyRatioMax
			item.AwaitSecondsMax = device.Pressure.AwaitSecondsMax
			item.ReadAwaitSecondsMax = device.Pressure.ReadAwaitSecondsMax
			item.WriteAwaitSecondsMax = device.Pressure.WriteAwaitSecondsMax
			item.IOPSMax = device.Pressure.IOPSMax
			item.QueueDepthMax = device.Pressure.QueueDepthMax
			item.InFlightMax = device.Pressure.InFlightMax
		}
		item.HasPressure = hostDiskCorrelationHasPressure(item)
		item.HasCapacityRisk = hostDiskCorrelationHasCapacityRisk(item)
		item.Summary = hostDiskCorrelationSummary(item)
		item.Action = hostDiskCorrelationAction(item)
		result = append(result, item)
	}

	sort.Slice(result, func(i, j int) bool {
		if result[i].HasPressure != result[j].HasPressure {
			return result[i].HasPressure
		}
		if result[i].HasCapacityRisk != result[j].HasCapacityRisk {
			return result[i].HasCapacityRisk
		}
		leftBusy := pointerFloatValue(result[i].BusyRatioMax)
		rightBusy := pointerFloatValue(result[j].BusyRatioMax)
		if leftBusy != rightBusy {
			return leftBusy > rightBusy
		}
		leftAwait := pointerFloatValue(result[i].AwaitSecondsMax)
		rightAwait := pointerFloatValue(result[j].AwaitSecondsMax)
		if leftAwait != rightAwait {
			return leftAwait > rightAwait
		}
		return result[i].Device < result[j].Device
	})
	return result
}

func loadHostInventorySnapshot(ctx context.Context, repo AssetHostInventoryRepo, host *Host) *HostInventoryVO {
	if repo == nil || host == nil {
		return nil
	}
	vo := &HostInventoryVO{HostID: host.ID}
	item, err := repo.GetByHostID(ctx, host.ID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			applyHostInventoryIPFallback(vo, host)
			return vo
		}
		return vo
	}
	decodeJSON(item.PrivateIPsJSON, &vo.PrivateIPs)
	decodeJSON(item.PublicIPsJSON, &vo.PublicIPs)
	decodeJSON(item.InterfacesJSON, &vo.Interfaces)
	decodeJSON(item.DisksJSON, &vo.Disks)
	decodeJSON(item.TopProcessesJSON, &vo.TopProcesses)
	applyTopIOProcesses(vo)
	decodeJSON(item.ListeningPortsJSON, &vo.ListeningPorts)
	decodeJSON(item.WatchResultsJSON, &vo.WatchResults)
	decodeJSON(item.ConfigSummaryJSON, &vo.ConfigSummary)
	decodeJSON(item.MachineIdentityJSON, &vo.MachineIdentity)
	if item.CollectedAt != nil {
		vo.CollectedAt = item.CollectedAt.Format("2006-01-02 15:04:05")
	}
	applyHostInventoryIPFallback(vo, host)
	return vo
}

func (uc *HostUseCase) applyHostDiskProcessCorrelations(ctx context.Context, host *Host, trend *HostMetricTrendVO) {
	if uc == nil || trend == nil {
		return
	}
	inventory := loadHostInventorySnapshot(ctx, uc.inventoryRepo, host)
	trend.DiskProcessCorrelations = BuildHostDiskProcessCorrelations(trend, inventory)
}

func hostDiskCorrelationDevices(trend *HostMetricTrendVO, inventory *HostInventoryVO) []hostDiskCorrelationDevice {
	seen := make(map[string]bool)
	devices := make([]hostDiskCorrelationDevice, 0)
	for _, item := range trendDiskPressureDevices(trend) {
		device := strings.TrimSpace(item.Device)
		if device == "" {
			continue
		}
		key := normalizeDiskDevice(device)
		if seen[key] {
			continue
		}
		seen[key] = true
		pressure := item
		devices = append(devices, hostDiskCorrelationDevice{Device: device, Type: item.Type, Pressure: &pressure})
	}
	if len(devices) > 0 || inventory == nil {
		return devices
	}
	for _, disk := range inventory.Disks {
		device := diskRootDevice(disk.Device)
		if device == "" {
			continue
		}
		key := normalizeDiskDevice(device)
		if seen[key] {
			continue
		}
		seen[key] = true
		devices = append(devices, hostDiskCorrelationDevice{Device: device})
	}
	return devices
}

func hostDiskCorrelationMounts(device string, inventory *HostInventoryVO) []HostDiskMountCorrelation {
	if inventory == nil {
		return nil
	}
	items := make([]HostDiskMountCorrelation, 0)
	for _, disk := range inventory.Disks {
		if !diskMatchesPressureDevice(device, disk.Device) {
			continue
		}
		if shouldHideHostDiskCorrelationMount(disk.MountPoint) {
			continue
		}
		items = append(items, HostDiskMountCorrelation{
			Device:     disk.Device,
			MountPoint: disk.MountPoint,
			FSType:     disk.Fstype,
			Usage:      disk.Usage,
			ReadOnly:   disk.ReadOnly,
		})
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].MountPoint < items[j].MountPoint
	})
	return items
}

func shouldHideHostDiskCorrelationMount(mountPoint string) bool {
	mount := strings.ReplaceAll(strings.TrimSpace(mountPoint), "\\", "/")
	if mount == "" {
		return false
	}
	if !strings.HasPrefix(mount, "/var/lib/kubelet/pods/") {
		return false
	}
	return strings.Contains(mount, "/volume-subpaths/")
}

func hostDiskCandidateProcesses(inventory *HostInventoryVO, limit int) []AgentProcessInfo {
	if inventory == nil {
		return nil
	}
	processes := inventory.TopIOProcesses
	if len(processes) == 0 {
		processes = DeriveTopIOProcesses(inventory.TopProcesses, defaultTopIOProcessLimit)
	}
	return copyAgentProcesses(processes, limit)
}

func hostDiskCorrelationPorts(processes []AgentProcessInfo, inventory *HostInventoryVO) []AgentPortInfo {
	if inventory == nil || len(inventory.ListeningPorts) == 0 {
		return nil
	}
	pids := make(map[int]bool)
	hasJava := false
	for _, process := range processes {
		if process.PID > 0 {
			pids[process.PID] = true
		}
		if isJavaProcessName(process.Name) || strings.Contains(strings.ToLower(process.Command), "java ") {
			hasJava = true
		}
	}
	ports := make([]AgentPortInfo, 0)
	for _, port := range inventory.ListeningPorts {
		if port.PID > 0 && pids[port.PID] {
			ports = append(ports, port)
			continue
		}
		if hasJava && (isJavaProcessName(port.ProcessName) || strings.Contains(strings.ToLower(port.Command), "java ")) {
			ports = append(ports, port)
		}
	}
	sort.Slice(ports, func(i, j int) bool {
		if ports[i].Port == ports[j].Port {
			return ports[i].PID < ports[j].PID
		}
		return ports[i].Port < ports[j].Port
	})
	return copyAgentPorts(ports, hostDiskCorrelationPortLimit)
}

func hostDiskCorrelationJVMWatches(processes []AgentProcessInfo, ports []AgentPortInfo, inventory *HostInventoryVO) []AgentWatchResult {
	if inventory == nil || len(inventory.WatchResults) == 0 {
		return nil
	}
	pids := make(map[int]bool)
	hasJava := false
	for _, process := range processes {
		if process.PID > 0 {
			pids[process.PID] = true
		}
		if isJavaProcessName(process.Name) || strings.Contains(strings.ToLower(process.Command), "java ") {
			hasJava = true
		}
	}
	for _, port := range ports {
		if port.PID > 0 {
			pids[port.PID] = true
		}
		if isJavaProcessName(port.ProcessName) || strings.Contains(strings.ToLower(port.Command), "java ") {
			hasJava = true
		}
	}
	items := make([]AgentWatchResult, 0)
	for _, watch := range inventory.WatchResults {
		if watch.Type != "jvm_http" {
			continue
		}
		if watch.PID > 0 && pids[watch.PID] {
			items = append(items, watch)
			continue
		}
		if hasJava {
			items = append(items, watch)
		}
	}
	return copyAgentWatchResults(items, hostDiskCorrelationPortLimit)
}

func hostDiskCorrelationSummary(item HostDiskProcessCorrelation) string {
	processes := hostDiskCorrelationProcessNames(item.TopProcesses, 3)
	mounts := hostDiskCorrelationMountNames(item.MountPoints, 3)
	if item.HasPressure {
		if len(processes) > 0 {
			return "检测到 IO 压力，候选业务进程：" + strings.Join(processes, "、")
		}
		return "检测到 IO 压力，但当前快照没有 Top IO 进程。"
	}
	if mount, ok := hostDiskCorrelationHighestCapacityMount(item); ok {
		prefix := ""
		if hostDiskCorrelationHasMetrics(item) {
			prefix = "当前无明显 IO 压力；"
		}
		return fmt.Sprintf("%s挂载点 %s 容量使用率 %.1f%%，存在容量风险。", prefix, mount.MountPoint, mount.Usage)
	}
	if hostDiskCorrelationHasMetrics(item) {
		if len(processes) > 0 {
			return "当前无明显 IO 压力；主机级活跃进程：" + strings.Join(processes, "、")
		}
		return "当前无明显 IO 压力。"
	}
	if len(mounts) > 0 {
		return "已关联挂载点：" + strings.Join(mounts, "、")
	}
	return "仅发现设备信息，暂未关联到挂载点或业务进程。"
}

func hostDiskCorrelationAction(item HostDiskProcessCorrelation) string {
	if item.HasPressure && len(item.TopProcesses) > 0 {
		return "核对候选进程的日志、数据目录和端口流量；如需精确归因，可补充 PID 文件句柄到挂载点采集。"
	}
	if item.HasPressure {
		return "检查设备延迟、队列深度和底层存储状态，并补充 Top IO 进程采集以便归因。"
	}
	if mount, ok := hostDiskCorrelationHighestCapacityMount(item); ok {
		return fmt.Sprintf("优先清理或扩容挂载点 %s；当前 IO 指标正常，进程列表仅供参考。", mount.MountPoint)
	}
	if hostDiskCorrelationHasMetrics(item) {
		return "当前 IO 指标正常；进程列表仅供主机级活跃度参考，无需按 IO 故障处置。"
	}
	if len(item.MountPoints) > 0 {
		return "检查挂载点容量、inode、只读状态和业务目录写入量。"
	}
	return "等待 Agent 下一次上报，或检查磁盘设备信息采集权限。"
}

func hostDiskCorrelationHasPressure(item HostDiskProcessCorrelation) bool {
	if item.BusyRatioMax != nil && *item.BusyRatioMax >= hostDiskBusyPressureThreshold {
		return true
	}
	for _, latency := range []*float64{item.AwaitSecondsMax, item.ReadAwaitSecondsMax, item.WriteAwaitSecondsMax} {
		if latency != nil && *latency >= hostDiskAwaitPressureThresholdSeconds {
			return true
		}
	}
	return item.QueueDepthMax != nil && *item.QueueDepthMax >= hostDiskQueuePressureThreshold
}

func hostDiskCorrelationHasMetrics(item HostDiskProcessCorrelation) bool {
	return item.BusyRatioMax != nil ||
		item.AwaitSecondsMax != nil ||
		item.ReadAwaitSecondsMax != nil ||
		item.WriteAwaitSecondsMax != nil ||
		item.IOPSMax != nil ||
		item.QueueDepthMax != nil ||
		item.InFlightMax != nil
}

func hostDiskCorrelationHasCapacityRisk(item HostDiskProcessCorrelation) bool {
	_, ok := hostDiskCorrelationHighestCapacityMount(item)
	return ok
}

func hostDiskCorrelationHighestCapacityMount(item HostDiskProcessCorrelation) (HostDiskMountCorrelation, bool) {
	var highest HostDiskMountCorrelation
	found := false
	for _, mount := range item.MountPoints {
		if mount.Usage < hostDiskCapacityRiskThreshold {
			continue
		}
		if !found || mount.Usage > highest.Usage {
			highest = mount
			found = true
		}
	}
	return highest, found
}

func hostDiskCorrelationProcessNames(processes []AgentProcessInfo, limit int) []string {
	names := make([]string, 0, limit)
	seen := make(map[string]bool)
	for _, process := range processes {
		name := strings.TrimSpace(process.DisplayName)
		if name == "" {
			name = strings.TrimSpace(process.Name)
		}
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		names = append(names, name)
		if len(names) >= limit {
			break
		}
	}
	return names
}

func hostDiskCorrelationMountNames(mounts []HostDiskMountCorrelation, limit int) []string {
	names := make([]string, 0, limit)
	for _, mount := range mounts {
		name := strings.TrimSpace(mount.MountPoint)
		if name == "" {
			continue
		}
		names = append(names, name)
		if len(names) >= limit {
			break
		}
	}
	return names
}

func diskMatchesPressureDevice(pressureDevice, diskDevice string) bool {
	target := normalizeDiskDevice(diskRootDevice(pressureDevice))
	disk := normalizeDiskDevice(diskDevice)
	diskRoot := normalizeDiskDevice(diskRootDevice(diskDevice))
	if target == "" || disk == "" {
		return false
	}
	return target == disk || target == diskRoot || strings.HasPrefix(disk, target)
}

func diskRootDevice(device string) string {
	device = stripDiskDevicePrefix(device)
	if device == "" {
		return ""
	}
	if strings.HasPrefix(device, "nvme") || strings.HasPrefix(device, "mmcblk") {
		if index := strings.LastIndex(device, "p"); index > 0 && allDigits(device[index+1:]) {
			return device[:index]
		}
		return device
	}
	index := len(device)
	for index > 0 && unicode.IsDigit(rune(device[index-1])) {
		index--
	}
	if index > 0 && index < len(device) {
		return device[:index]
	}
	return device
}

func normalizeDiskDevice(device string) string {
	return strings.ToLower(stripDiskDevicePrefix(device))
}

func stripDiskDevicePrefix(device string) string {
	device = strings.TrimSpace(device)
	device = strings.TrimPrefix(device, "/dev/")
	device = strings.TrimPrefix(device, "./")
	return device
}

func allDigits(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

func copyAgentProcesses(items []AgentProcessInfo, limit int) []AgentProcessInfo {
	if len(items) == 0 || limit <= 0 {
		return nil
	}
	if len(items) > limit {
		items = items[:limit]
	}
	result := make([]AgentProcessInfo, len(items))
	copy(result, items)
	return result
}

func copyAgentPorts(items []AgentPortInfo, limit int) []AgentPortInfo {
	if len(items) == 0 || limit <= 0 {
		return nil
	}
	if len(items) > limit {
		items = items[:limit]
	}
	result := make([]AgentPortInfo, len(items))
	copy(result, items)
	return result
}

func copyAgentWatchResults(items []AgentWatchResult, limit int) []AgentWatchResult {
	if len(items) == 0 || limit <= 0 {
		return nil
	}
	if len(items) > limit {
		items = items[:limit]
	}
	result := make([]AgentWatchResult, len(items))
	copy(result, items)
	return result
}
