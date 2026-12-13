package main

import (
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
)

const windowsTicksPerSecond = 10_000_000

type selfPerformanceState struct {
	windowsDisks map[string]windowsDiskPressureCounters
	lastSample   time.Time
}

// WMI's 64-bit precision timers count the accumulated 100 ns intervals.
// The average timer bases count completed operations of each direction.
type windowsDiskPressureCounters struct {
	Name                    string
	CurrentDiskQueueLength  uint32
	AvgDisksecPerRead_Base  uint32
	AvgDisksecPerWrite_Base uint32
	PercentDiskReadTime     uint64
	PercentDiskWriteTime    uint64
	PercentIdleTime         uint64
	PercentIdleTime_Base    uint64
}

func windowsDriveLetter(name string) string {
	device := strings.ToUpper(strings.TrimSpace(name))
	if len(device) != 2 || device[0] < 'A' || device[0] > 'Z' || device[1] != ':' {
		return ""
	}
	return device
}

func (s *selfPerformanceState) sampleWindowsDisks(now time.Time, rows []windowsDiskPressureCounters) []agentgateway.WindowsDiskPressure {
	previous := s.windowsDisks
	if elapsed := now.Sub(s.lastSample); elapsed <= 0 || elapsed > 3*selfReportInterval {
		previous = nil
	}
	s.lastSample = now
	s.windowsDisks = make(map[string]windowsDiskPressureCounters, len(rows))
	var items []agentgateway.WindowsDiskPressure
	for _, row := range rows {
		device := windowsDriveLetter(row.Name)
		if device == "" {
			continue
		}
		if _, duplicate := s.windowsDisks[device]; duplicate {
			continue
		}
		s.windowsDisks[device] = row
		prior, exists := previous[device]
		item := agentgateway.WindowsDiskPressure{Device: device, Queue: row.CurrentDiskQueueLength}
		if !exists || row.PercentIdleTime_Base < prior.PercentIdleTime_Base {
			item.ReadLatency.State = agentgateway.WindowsMetricWaiting
			item.WriteLatency.State = agentgateway.WindowsMetricWaiting
			item.Busy.State = agentgateway.WindowsMetricWaiting
		} else {
			item.ReadLatency = windowsLatency(prior.PercentDiskReadTime, row.PercentDiskReadTime, prior.AvgDisksecPerRead_Base, row.AvgDisksecPerRead_Base)
			item.WriteLatency = windowsLatency(prior.PercentDiskWriteTime, row.PercentDiskWriteTime, prior.AvgDisksecPerWrite_Base, row.AvgDisksecPerWrite_Base)
			item.Busy = windowsBusy(prior, row)
		}
		items = append(items, item)
	}
	return items
}

func windowsLatency(previousTime, currentTime uint64, previousOps, currentOps uint32) agentgateway.WindowsMeasurement {
	if currentTime < previousTime || currentOps < previousOps {
		return agentgateway.WindowsMeasurement{State: agentgateway.WindowsMetricWaiting}
	}
	if currentOps == previousOps {
		return agentgateway.WindowsMeasurement{State: agentgateway.WindowsMetricNoIO}
	}
	seconds := float64(currentTime-previousTime) / (windowsTicksPerSecond * float64(currentOps-previousOps))
	return agentgateway.WindowsMeasurement{State: agentgateway.WindowsMetricMeasured, Value: seconds}
}

func windowsBusy(previous, current windowsDiskPressureCounters) agentgateway.WindowsMeasurement {
	if previous.PercentIdleTime_Base == 0 || current.PercentIdleTime_Base == 0 {
		return agentgateway.WindowsMeasurement{State: agentgateway.WindowsMetricUnavailable}
	}
	if current.PercentIdleTime_Base <= previous.PercentIdleTime_Base || current.PercentIdleTime < previous.PercentIdleTime {
		return agentgateway.WindowsMeasurement{State: agentgateway.WindowsMetricWaiting}
	}
	elapsed := current.PercentIdleTime_Base - previous.PercentIdleTime_Base
	idle := current.PercentIdleTime - previous.PercentIdleTime
	if idle >= elapsed {
		// Native counters can report slightly more than 100% idle when
		// the disk did no work. The corresponding busy time is zero.
		return agentgateway.WindowsMeasurement{State: agentgateway.WindowsMetricMeasured}
	}
	return agentgateway.WindowsMeasurement{State: agentgateway.WindowsMetricMeasured, Value: 100 * float64(elapsed-idle) / float64(elapsed)}
}
