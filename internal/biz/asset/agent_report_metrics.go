package asset

import (
	"encoding/json"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
	"github.com/ydcloud-dy/opshub/pkg/agentmetrics"
	"github.com/ydcloud-dy/opshub/pkg/collector"
)

const SiteAgentReportMetricFreshness = agentHeartbeatTimeout

// Keep optional performance fields independent of the required report payload.
// An older or incompatible metric field must not reject an Agent heartbeat.
type agentReportPerformance struct {
	Load               json.RawMessage `json:"load,omitempty"`
	CPUSeconds         json.RawMessage `json:"cpuSeconds,omitempty"`
	Network            json.RawMessage `json:"network,omitempty"`
	DiskIO             json.RawMessage `json:"diskIo,omitempty"`
	DiskDevices        json.RawMessage `json:"diskDevices,omitempty"`
	PressureIO         json.RawMessage `json:"pressureIo,omitempty"`
	WindowsPerformance json.RawMessage `json:"windowsPerformance,omitempty"`
}

type SiteAgentReportMetricRecorder func(hostID uint, sampledAt time.Time, metrics string)

func (uc *AgentUseCase) SetSiteAgentReportMetricRecorder(recorder SiteAgentReportMetricRecorder) {
	uc.siteAgentReportMetricRecorder = recorder
}

type reportLoad struct {
	Load1, Load5, Load15 *float64
}

type reportCPUTime struct {
	Mode    string
	Seconds float64
}

type reportNetworkIO struct {
	Name                   string
	BytesRecv, BytesSent   uint64
	ErrorsRecv, ErrorsSent uint64
	DropRecv, DropSent     uint64
}

type reportDiskIO struct {
	Device                               string
	ReadBytes, WriteBytes                uint64
	ReadCount, WriteCount, InFlight      uint64
	ReadTimeSeconds, WriteTimeSeconds    float64
	IOTimeSeconds, WeightedIOTimeSeconds float64
}

type reportDiskDevice struct {
	Device, Rotational, Type string
}

type reportPressureIO struct {
	Type, Window string
	Ratio        float64
}

func readAgentReportPerformance[T any](raw json.RawMessage) (value T) {
	if len(raw) != 0 && json.Unmarshal(raw, &value) != nil {
		var zero T
		return zero
	}
	return value
}

var reportMetricLabelEscaper = strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "\n", "\\n")

type siteAgentReportSeries struct {
	baseLabels string
	values     map[string]float64
}

func (s siteAgentReportSeries) add(values map[string]float64, extraLabels ...string) {
	labels := s.baseLabels
	for i := 0; i < len(extraLabels); i += 2 {
		labels += "," + reportMetricLabel(extraLabels[i], extraLabels[i+1])
	}
	for metric, value := range values {
		s.values["opshub_agent_"+metric+"{"+labels+"}"] = value
	}
}

func reportMetricLabel(key, value string) string {
	return key + "=\"" + reportMetricLabelEscaper.Replace(value) + "\""
}

func reportMetricLabelValue(value string) string {
	if value = strings.TrimSpace(value); value != "" {
		return value
	}
	return "unknown"
}

func buildSiteAgentReportMetrics(host *Host, gatewayID uint, req *AgentReportRequest, sampledAt time.Time) string {
	instance := host.IP
	if host.AgentSiteGatewayID != 0 {
		instance = net.JoinHostPort(host.IP, strconv.Itoa(host.AgentPort))
	}
	series := siteAgentReportSeries{
		baseLabels: strings.Join([]string{
			reportMetricLabel("host_id", strconv.FormatUint(uint64(host.ID), 10)),
			reportMetricLabel("host_name", host.Name),
			reportMetricLabel("instance", instance),
			reportMetricLabel("os_type", host.OSType),
			reportMetricLabel("job", "opshub_agent"),
			reportMetricLabel(agentgateway.MetricGatewayLabel, strconv.FormatUint(uint64(gatewayID), 10)),
		}, ","),
		values: make(map[string]float64),
	}
	series.values["up{"+series.baseLabels+"}"] = 1
	series.add(map[string]float64{
		"up": 1, "last_report_timestamp_seconds": float64(sampledAt.Unix()),
		"cpu_usage_percent":    req.CPU.Usage,
		"memory_usage_percent": req.Memory.Usage,
		"memory_total_bytes":   float64(req.Memory.Total), "memory_used_bytes": float64(req.Memory.Used),
		"memory_available_bytes": float64(req.Memory.Available),
	})
	if req.Memory.Total > 0 {
		series.add(map[string]float64{"memory_available_percent": float64(req.Memory.Available) / float64(req.Memory.Total) * 100})
	}
	if req.Memory.SwapTotal > 0 {
		series.add(map[string]float64{"swap_usage_percent": float64(req.Memory.SwapUsed) / float64(req.Memory.SwapTotal) * 100})
	}
	load := readAgentReportPerformance[reportLoad](req.Load)
	for name, value := range map[string]*float64{"load1": load.Load1, "load5": load.Load5, "load15": load.Load15} {
		if value != nil {
			series.add(map[string]float64{name: *value})
		}
	}
	for _, item := range readAgentReportPerformance[[]reportCPUTime](req.CPUSeconds) {
		series.add(map[string]float64{"cpu_seconds_total": item.Seconds}, "mode", reportMetricLabelValue(item.Mode))
	}
	for _, item := range readAgentReportPerformance[[]reportNetworkIO](req.Network) {
		series.add(map[string]float64{
			"network_receive_bytes_total": float64(item.BytesRecv), "network_transmit_bytes_total": float64(item.BytesSent),
			"network_receive_errors_total": float64(item.ErrorsRecv), "network_transmit_errors_total": float64(item.ErrorsSent),
			"network_receive_drops_total": float64(item.DropRecv), "network_transmit_drops_total": float64(item.DropSent),
		}, "interface", reportMetricLabelValue(item.Name))
	}
	for _, item := range readAgentReportPerformance[[]reportPressureIO](req.PressureIO) {
		switch pressureType := strings.ToLower(strings.TrimSpace(item.Type)); pressureType {
		case "some", "full":
			series.add(map[string]float64{"pressure_io_" + pressureType + "_ratio": item.Ratio}, "window", reportMetricLabelValue(item.Window))
		}
	}
	// A Windows gateway self-report includes throughput and operation counters.
	// Preserve the existing pressure metrics of Agents relayed by a gateway.
	series.addDisks(req, host.AgentSiteGatewayID != 0 || host.OSType != OSTypeWindows)
	if host.OSType == OSTypeWindows && host.AgentSiteGatewayID == 0 && len(req.WindowsPerformance) > 0 {
		series.addWindowsPerformance(req.WindowsPerformance, sampledAt.UnixMilli())
	}

	keys := make([]string, 0, len(series.values))
	for name := range series.values {
		keys = append(keys, name)
	}
	sort.Strings(keys)
	var output strings.Builder
	for _, name := range keys {
		fmt.Fprintf(&output, "%s %s %d\n", name, strconv.FormatFloat(series.values[name], 'g', -1, 64), sampledAt.UnixMilli())
	}
	return output.String()
}

func (s siteAgentReportSeries) addDisks(req *AgentReportRequest, hasDiskPressure bool) {
	mounted := make(map[string]bool)
	for _, disk := range collector.DiskMounts(req.Disk) {
		labels := []string{"device", disk.Device, "mount_point", disk.MountPoint, "fstype", reportMetricLabelValue(disk.Fstype)}
		s.add(map[string]float64{
			"disk_usage_percent": disk.Usage, "disk_total_bytes": float64(disk.Total), "disk_used_bytes": float64(disk.Used),
			"filesystem_info": 1,
		}, labels...)
		if disk.InodesTotal > 0 {
			s.add(map[string]float64{
				"filesystem_files_total": float64(disk.InodesTotal), "filesystem_files_used": float64(disk.InodesUsed),
				"filesystem_files_free": float64(disk.InodesFree),
			}, labels...)
		}
		if agentmetrics.IgnoreMountedDisk(disk.Device, disk.MountPoint) {
			continue
		}
		readOnly := float64(0)
		if disk.ReadOnly {
			readOnly = 1
		}
		s.add(map[string]float64{"filesystem_readonly": readOnly}, labels...)
		if device := agentmetrics.NormalizeDiskDeviceName(disk.Device); device != "" {
			mounted[device] = true
		}
	}
	hasDeviceAlias := false
	for dev := range mounted {
		if strings.HasPrefix(dev, "mapper/") || strings.HasPrefix(dev, "disk/") {
			hasDeviceAlias = true
			break
		}
	}
	diskIOItems := readAgentReportPerformance[[]reportDiskIO](req.DiskIO)
	candidates := make([]reportDiskIO, 0, len(diskIOItems))
	matched := make([]reportDiskIO, 0, len(diskIOItems))
	for _, item := range diskIOItems {
		if agentmetrics.IgnoreDiskIODevice(item.Device) {
			continue
		}
		candidates = append(candidates, item)
		norm := agentmetrics.NormalizeDiskDeviceName(item.Device)
		if len(mounted) == 0 || mounted[norm] || (hasDeviceAlias && strings.HasPrefix(norm, "dm-")) {
			matched = append(matched, item)
		}
	}
	if len(matched) == 0 && len(mounted) > 0 {
		matched = candidates
	}
	for _, item := range matched {
		values := map[string]float64{
			"disk_read_bytes_total": float64(item.ReadBytes), "disk_write_bytes_total": float64(item.WriteBytes),
			"disk_reads_completed_total": float64(item.ReadCount), "disk_writes_completed_total": float64(item.WriteCount),
		}
		if hasDiskPressure {
			values["disk_read_time_seconds_total"] = item.ReadTimeSeconds
			values["disk_write_time_seconds_total"] = item.WriteTimeSeconds
			values["disk_io_time_seconds_total"] = item.IOTimeSeconds
			values["disk_io_weighted_time_seconds_total"] = item.WeightedIOTimeSeconds
			values["disk_io_in_flight"] = float64(item.InFlight)
		}
		s.add(values, "device", reportMetricLabelValue(item.Device))
	}
	for _, item := range readAgentReportPerformance[[]reportDiskDevice](req.DiskDevices) {
		s.add(map[string]float64{"disk_device_info": 1}, "device", reportMetricLabelValue(item.Device),
			"rotational", reportMetricLabelValue(item.Rotational), "type", reportMetricLabelValue(item.Type))
	}
}
