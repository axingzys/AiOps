package asset

import (
	"sort"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
)

// Attention-level resource usage remains a passing snapshot check. Only the
// abnormal threshold creates a finding; sustained usage belongs to alert rules.
func inspectionUsageCheckState(value, warning, high float64) (status, severity, reason string) {
	severity = inspectionSeverityForValue(value, warning, high)
	switch severity {
	case HostInspectionSeverityHigh:
		return HostInspectionCheckFailed, severity, "本次有效采样达到异常阈值"
	case HostInspectionSeverityWarning:
		return HostInspectionCheckPassed, severity, "本次有效采样达到关注阈值，未达到异常阈值"
	default:
		return HostInspectionCheckPassed, "", "本次有效采样未达到关注阈值"
	}
}

// Current checks use the existing sample validity setting, bounded by the
// template's host/inventory limits. Historical trends are retained separately.
func inspectionCurrentMaxAge(t HostInspectionThresholds) time.Duration {
	seconds := t.AgentInventoryStaleSeconds
	if seconds <= 0 {
		seconds = 180
	}
	for _, hours := range []float64{t.HostStaleHours, t.InventoryStaleHours} {
		if hours > 0 && hours*3600 < seconds {
			seconds = hours * 3600
		}
	}
	return time.Duration(seconds * float64(time.Second))
}

func inspectionCurrentFresh(at *time.Time, now time.Time, maxAge time.Duration) bool {
	return at != nil && !at.After(now.Add(5*time.Second)) && now.Sub(*at) <= maxAge
}

func pointHasAnyMetric(point *HostMetricTrendPoint) bool {
	if point == nil {
		return false
	}
	return point.CPUUsage != nil || point.MemoryUsage != nil || point.DiskUsage != nil || point.Load1 != nil ||
		point.NetworkRecvRate != nil || point.NetworkSendRate != nil ||
		point.DiskReadRate != nil || point.DiskWriteRate != nil ||
		point.CPUIOWaitRatio != nil || point.DiskBusyRatio != nil || point.DiskAwaitSeconds != nil ||
		point.DiskIOPS != nil || point.InodeUsage != nil || point.FilesystemReadonlyCount != nil ||
		point.WindowsDiskBusy != nil || point.WindowsDiskQueue != nil ||
		point.WindowsReadLatencyMs != nil || point.WindowsWriteLatencyMs != nil ||
		point.ProcessorQueueLength != nil
}

func freshMetricPointsDesc(trend *HostMetricTrendVO, now time.Time, maxAge time.Duration) []*HostMetricTrendPoint {
	if trend == nil || len(trend.Points) == 0 {
		return nil
	}
	fresh := make([]*HostMetricTrendPoint, 0, len(trend.Points))
	for _, point := range trend.Points {
		if point == nil || point.Timestamp <= 0 {
			continue
		}
		at := time.Unix(point.Timestamp, 0)
		if inspectionCurrentFresh(&at, now, maxAge) {
			fresh = append(fresh, point)
		}
	}
	sort.SliceStable(fresh, func(i, j int) bool {
		return fresh[i].Timestamp > fresh[j].Timestamp
	})
	return fresh
}

func inspectionLatestMetricSample(trend *HostMetricTrendVO, now time.Time, maxAge time.Duration) (*HostMetricTrendPoint, *time.Time) {
	fresh := freshMetricPointsDesc(trend, now, maxAge)
	if len(fresh) == 0 {
		return nil, nil
	}
	chosen := fresh[0]
	for _, point := range fresh {
		if pointHasAnyMetric(point) {
			chosen = point
			break
		}
	}
	at := time.Unix(chosen.Timestamp, 0)
	return chosen, &at
}

type inspectionDiskIOSample struct {
	Timestamp      int64
	BusyPercent    float64
	AwaitSeconds   *float64
	IdleZeroOps    bool
	SlowDisk       string
	QueueDepth     *float64
	ReadLatencyMs  *float64
	WriteLatencyMs *float64
	SourceKind     string
}

func windowsMaxLatencySeconds(point *HostMetricTrendPoint) *float64 {
	if point == nil {
		return nil
	}
	var maxMs *float64
	for _, candidate := range []*float64{point.WindowsReadLatencyMs, point.WindowsWriteLatencyMs} {
		if candidate != nil && (maxMs == nil || *candidate > *maxMs) {
			v := *candidate
			maxMs = &v
		}
	}
	if maxMs == nil {
		return nil
	}
	sec := *maxMs / 1000.0
	return &sec
}

func inspectionLatestDiskIOSample(trend *HostMetricTrendVO, now time.Time, maxAge time.Duration) (*inspectionDiskIOSample, *time.Time, *float64) {
	fresh := freshMetricPointsDesc(trend, now, maxAge)
	var partialBusy *float64
	for _, point := range fresh {
		if partialBusy == nil && point.DiskBusyRatio != nil {
			partialBusy = point.DiskBusyRatio
		}
		if point.DiskBusyRatio != nil && point.DiskAwaitSeconds != nil {
			at := time.Unix(point.Timestamp, 0)
			return &inspectionDiskIOSample{
				Timestamp:    point.Timestamp,
				BusyPercent:  *point.DiskBusyRatio,
				AwaitSeconds: point.DiskAwaitSeconds,
				SourceKind:   "linux",
			}, &at, partialBusy
		}
		if point.DiskBusyRatio != nil && point.DiskIOPS != nil && *point.DiskIOPS == 0 {
			at := time.Unix(point.Timestamp, 0)
			return &inspectionDiskIOSample{
				Timestamp:   point.Timestamp,
				BusyPercent: *point.DiskBusyRatio,
				IdleZeroOps: true,
				SourceKind:  "linux",
			}, &at, partialBusy
		}
		if point.WindowsDiskBusy != nil {
			if partialBusy == nil {
				partialBusy = point.WindowsDiskBusy
			}
			if awaitSec := windowsMaxLatencySeconds(point); awaitSec != nil {
				at := time.Unix(point.Timestamp, 0)
				return &inspectionDiskIOSample{
					Timestamp:      point.Timestamp,
					BusyPercent:    *point.WindowsDiskBusy,
					AwaitSeconds:   awaitSec,
					SlowDisk:       point.WindowsSlowDisk,
					QueueDepth:     point.WindowsDiskQueue,
					ReadLatencyMs:  point.WindowsReadLatencyMs,
					WriteLatencyMs: point.WindowsWriteLatencyMs,
					SourceKind:     "windows",
				}, &at, partialBusy
			}
			winIdle := (point.WindowsReadState == agentgateway.WindowsMetricWaiting && point.WindowsWriteState == agentgateway.WindowsMetricWaiting) ||
				(point.DiskIOPS != nil && *point.DiskIOPS == 0)
			if winIdle {
				at := time.Unix(point.Timestamp, 0)
				return &inspectionDiskIOSample{
					Timestamp:   point.Timestamp,
					BusyPercent: *point.WindowsDiskBusy,
					IdleZeroOps: true,
					SlowDisk:    point.WindowsSlowDisk,
					QueueDepth:  point.WindowsDiskQueue,
					SourceKind:  "windows",
				}, &at, partialBusy
			}
		}
	}
	return nil, nil, partialBusy
}

func inspectionCheckResultStatus(c HostInspectionCheckResult) string {
	if c.ObservationOnly && c.Status != HostInspectionCheckSkipped {
		return "按告警规则"
	}
	if c.Status == HostInspectionCheckPassed && c.Severity == HostInspectionSeverityWarning {
		return "关注"
	}
	return inspectionCheckStatusText(c.Status)
}
