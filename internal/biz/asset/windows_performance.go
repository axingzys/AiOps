package asset

import (
	"encoding/json"
	"math"
	"sort"
	"strings"

	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
)

const windowsMetricPrefix = "opshub_agent_windows_"

func (s siteAgentReportSeries) addWindowsPerformance(raw json.RawMessage, sampledAtMillis int64) {
	var sample agentgateway.WindowsPerformance
	if err := json.Unmarshal(raw, &sample); err != nil {
		return
	}
	values := map[string]float64{
		"windows_processor_queue_available": 0,
		"windows_disk_sample_timestamp_ms":  float64(sampledAtMillis),
	}
	if sample.ProcessorQueue != nil {
		values["windows_processor_queue_available"] = 1
		values["windows_processor_queue"] = float64(*sample.ProcessorQueue)
	}
	s.add(values)
	seen := make(map[string]bool)
	for _, disk := range sample.Disks {
		device := strings.ToUpper(strings.TrimSpace(disk.Device))
		if len(device) != 2 || device[0] < 'A' || device[0] > 'Z' || device[1] != ':' || seen[device] {
			continue
		}
		seen[device] = true
		values := map[string]float64{
			"windows_disk_seen_timestamp_ms": float64(sampledAtMillis),
			"windows_disk_queue":             float64(disk.Queue),
		}
		addWindowsMeasurement(values, "windows_disk_read_latency_seconds", disk.ReadLatency, math.MaxFloat64/1000)
		addWindowsMeasurement(values, "windows_disk_write_latency_seconds", disk.WriteLatency, math.MaxFloat64/1000)
		addWindowsMeasurement(values, "windows_disk_busy_percent", disk.Busy, 100)
		s.add(values, "device", device)
	}
}

func addWindowsMeasurement(values map[string]float64, name string, value agentgateway.WindowsMeasurement, max float64) {
	state := value.State
	if state > agentgateway.WindowsMetricMeasured ||
		state == agentgateway.WindowsMetricMeasured && (math.IsNaN(value.Value) || value.Value < 0 || value.Value > max) {
		state = agentgateway.WindowsMetricUnavailable
	}
	values[name+"_state"] = float64(state)
	if state == agentgateway.WindowsMetricMeasured {
		values[name] = value.Value
	}
}

type WindowsPerformanceTrendPoint struct {
	ProcessorQueueLength  *float64                        `json:"processorQueueLength,omitempty"`
	WindowsDiskQueue      *float64                        `json:"windowsDiskQueue,omitempty"`
	WindowsDiskBusy       *float64                        `json:"windowsDiskBusy,omitempty"`
	WindowsReadLatencyMs  *float64                        `json:"windowsReadLatencyMs,omitempty"`
	WindowsWriteLatencyMs *float64                        `json:"windowsWriteLatencyMs,omitempty"`
	WindowsReadState      agentgateway.WindowsMetricState `json:"windowsReadState,omitempty"`
	WindowsWriteState     agentgateway.WindowsMetricState `json:"windowsWriteState,omitempty"`
	WindowsBusyState      agentgateway.WindowsMetricState `json:"windowsBusyState,omitempty"`
	WindowsSlowDisk       string                          `json:"windowsSlowDisk,omitempty"`
}

type WindowsDiskTrendDevice struct {
	Device            string                          `json:"device"`
	QueueMax          *float64                        `json:"queueMax,omitempty"`
	BusyMax           *float64                        `json:"busyMax,omitempty"`
	ReadLatencyMsMax  *float64                        `json:"readLatencyMsMax,omitempty"`
	WriteLatencyMsMax *float64                        `json:"writeLatencyMsMax,omitempty"`
	ReadState         agentgateway.WindowsMetricState `json:"readState"`
	WriteState        agentgateway.WindowsMetricState `json:"writeState"`
	BusyState         agentgateway.WindowsMetricState `json:"busyState"`
}

func buildWindowsPerformanceTrend(series []prometheusMatrixSeries) (map[int64]WindowsPerformanceTrendPoint, []WindowsDiskTrendDevice) {
	points := make(map[int64]WindowsPerformanceTrendPoint)
	var cpuQueue, cpuAvailable, diskSamples map[int64]float64
	disks := make(map[string]map[string]map[int64]float64)
	for _, metric := range series {
		name := strings.TrimPrefix(metric.Metric["__name__"], windowsMetricPrefix)
		values := seriesSamplesMap(metric)
		switch name {
		case "processor_queue":
			cpuQueue = values
		case "processor_queue_available":
			cpuAvailable = values
		case "disk_sample_timestamp_ms":
			diskSamples = values
		default:
			device := metric.Metric["device"]
			if device != "" {
				if disks[device] == nil {
					disks[device] = make(map[string]map[int64]float64)
				}
				disks[device][name] = values
			}
		}
	}
	for ts, value := range cpuQueue {
		if cpuAvailable[ts] == 1 {
			points[ts] = WindowsPerformanceTrendPoint{ProcessorQueueLength: &value}
		}
	}
	devices := make([]WindowsDiskTrendDevice, 0, len(disks))
	slowest := make(map[int64]float64)
	for device, counters := range disks {
		item := WindowsDiskTrendDevice{Device: device}
		var latest int64
		for ts, queue := range counters["disk_queue"] {
			// A missing disk can still have an older Prometheus lookback value.
			if marker := diskSamples[ts]; marker == 0 || counters["disk_seen_timestamp_ms"][ts] != marker {
				continue
			}
			read, readState := windowsTrendValue(counters, "disk_read_latency_seconds", ts, 1000)
			write, writeState := windowsTrendValue(counters, "disk_write_latency_seconds", ts, 1000)
			busy, busyState := windowsTrendValue(counters, "disk_busy_percent", ts, 1)
			if ts > latest {
				latest = ts
				item.ReadState, item.WriteState, item.BusyState = readState, writeState, busyState
			}
			p := points[ts]
			first := p.WindowsDiskQueue == nil
			p.WindowsReadState = mergeWindowsState(p.WindowsReadState, readState, first)
			p.WindowsWriteState = mergeWindowsState(p.WindowsWriteState, writeState, first)
			p.WindowsBusyState = mergeWindowsState(p.WindowsBusyState, busyState, first)
			setFloatPointerMax(&p.WindowsDiskQueue, queue)
			setFloatPointerMax(&item.QueueMax, queue)
			if read != nil {
				keepWindowsLatencyMax(&p.WindowsReadLatencyMs, *read)
				keepWindowsLatencyMax(&item.ReadLatencyMsMax, *read)
			}
			if write != nil {
				keepWindowsLatencyMax(&p.WindowsWriteLatencyMs, *write)
				keepWindowsLatencyMax(&item.WriteLatencyMsMax, *write)
			}
			if busy != nil {
				setFloatPointerMax(&p.WindowsDiskBusy, *busy)
				setFloatPointerMax(&item.BusyMax, *busy)
			}
			var diskLatency *float64
			for _, latency := range []*float64{read, write} {
				if latency != nil {
					keepWindowsLatencyMax(&diskLatency, *latency)
				}
			}
			if diskLatency != nil && (p.WindowsSlowDisk == "" || *diskLatency > slowest[ts] ||
				*diskLatency == slowest[ts] && device < p.WindowsSlowDisk) {
				p.WindowsSlowDisk = device
				slowest[ts] = *diskLatency
			}
			points[ts] = p
		}
		if item.QueueMax != nil {
			devices = append(devices, item)
		}
	}
	sort.Slice(devices, func(i, j int) bool { return devices[i].Device < devices[j].Device })
	return points, devices
}

func keepWindowsLatencyMax(target **float64, value float64) {
	if *target == nil || value > **target {
		*target = &value
	}
}

func mergeWindowsState(previous, next agentgateway.WindowsMetricState, first bool) agentgateway.WindowsMetricState {
	if first || previous == next {
		return next
	}
	if previous == agentgateway.WindowsMetricMeasured || next == agentgateway.WindowsMetricMeasured {
		return agentgateway.WindowsMetricMeasured
	}
	if previous == agentgateway.WindowsMetricWaiting || next == agentgateway.WindowsMetricWaiting {
		return agentgateway.WindowsMetricWaiting
	}
	return agentgateway.WindowsMetricUnavailable
}

func windowsTrendValue(counters map[string]map[int64]float64, name string, ts int64, scale float64) (*float64, agentgateway.WindowsMetricState) {
	state := agentgateway.WindowsMetricState(counters[name+"_state"][ts])
	if state != agentgateway.WindowsMetricMeasured {
		return nil, state
	}
	if value, ok := counters[name][ts]; ok {
		value *= scale
		return &value, state
	}
	return nil, agentgateway.WindowsMetricUnavailable
}
