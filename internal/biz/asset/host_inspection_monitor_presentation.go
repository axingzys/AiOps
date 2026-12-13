package asset

import (
	"sort"
	"time"

	"github.com/ydcloud-dy/opshub/internal/biz/inspection"
)

// Check totals describe the frozen inspection sample. Period alert records and
// activation history are reported separately and do not replace that sample.
func inspectionMonitorCheckStatus(item InspectionMonitorPeriodItem) string {
	if item.RuleState == "disabled" || item.RuleState == "paused" || item.RuleState == "historical" {
		return HostInspectionCheckNotApplicable
	}
	switch item.SnapshotStatus {
	case HostInspectionCheckPassed, HostInspectionCheckFailed, HostInspectionCheckNotApplicable:
		return item.SnapshotStatus
	default:
		return HostInspectionCheckSkipped
	}
}

// Use activation evidence only. Sampling gaps never shorten an enabled period.
// An observation of an existing enabled rule is not its original activation.
// Display and total only periods with a recorded activation start.
func inspectionRuleEnabledPeriods(item InspectionMonitorPeriodItem, start, end time.Time) ([]inspection.EnabledPeriod, *int64) {
	periods := append([]inspection.ActivePeriod(nil), item.ActivePeriods...)
	needsStart := len(periods) == 0 || (len(periods) == 1 && !periods[0].Confirmed)
	if len(item.Lifecycle) == 0 && item.RuleState == "enabled" && item.EnabledAt != nil && needsStart {
		periods = nil
		if span, ok := clipMonitorRange(*item.EnabledAt, end, start, end); ok {
			periods = append(periods, inspection.ActivePeriod{Start: span.Start, End: span.End, Confirmed: true})
		}
	}
	sort.SliceStable(periods, func(i, j int) bool { return periods[i].Start.Before(periods[j].Start) })
	merged := []inspection.ActivePeriod{}
	for _, period := range periods {
		if !period.Confirmed {
			continue
		}
		span, ok := clipMonitorRange(period.Start, period.End, start, end)
		if !ok {
			continue
		}
		period.Start, period.End = span.Start, span.End
		if n := len(merged); n > 0 && !period.Start.After(merged[n-1].End) {
			previous := &merged[n-1]
			if period.End.After(previous.End) {
				previous.End = period.End
			}
			continue
		}
		merged = append(merged, period)
	}
	result := []inspection.EnabledPeriod{}
	total := int64(0)
	for _, period := range merged {
		at, seconds := period.Start, int64(period.End.Sub(period.Start).Seconds())
		result = append(result, inspection.EnabledPeriod{Start: &at, End: period.End, DurationSeconds: &seconds})
		total += seconds
	}
	if len(result) == 0 {
		return result, nil
	}
	return result, &total
}
