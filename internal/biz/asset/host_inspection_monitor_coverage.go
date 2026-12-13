package asset

import (
	"sort"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/internal/biz/inspection"
)

type InspectionMonitorCoverage = inspection.Coverage

var monitorCoverageKinds = []struct{ kind, label string }{
	{"history_unrecorded", "历史未记录"},
	{"interrupted", "监测记录中断"},
	{"invalid_sample", "采样无效"},
	{"disabled", "规则停用"},
	{"deleted", "规则删除"},
	{"pending", "等待采样"},
	{"unavailable", "监测记录不可用"},
}

func monitorCoverageLabel(kind string) string {
	for _, category := range monitorCoverageKinds {
		if category.kind == kind {
			return category.label
		}
	}
	return "监测记录不可用"
}

func monitorSpanCoverageKind(state string) string {
	switch state {
	case "no_data":
		return "invalid_sample"
	case "disabled", "deleted":
		return state
	case "pending", "changed":
		return "pending"
	default:
		return "unavailable"
	}
}

// Enrich the saved evidence for display. Do not re-read current rules or change
// the report's frozen period, alert counts, snapshot values, or verdicts.
func (s *HostInspectionMonitoringSummary) normalizeCoverage(report *HostInspectionReport) {
	snapshot, _ := DecodeHostInspectionTemplateSnapshot(report.TemplateSnapshotJSON)
	snapshot = inspectionSnapshotForHost(snapshot, report.HostID)
	states := map[uint]string{}
	rules := map[uint]HostInspectionMonitorRule{}
	for _, rule := range snapshot.MonitorRules {
		rules[rule.ID] = rule
		states[rule.ID] = "disabled"
		if rule.Enabled {
			states[rule.ID] = "enabled"
		}
	}
	// Older summaries could promote historical rules into the rule tables.
	// Project only the task's frozen membership without rewriting its evidence
	// or consulting today's rules, so genuinely older reports remain stable.
	items := make([]InspectionMonitorPeriodItem, 0, len(s.Items))
	for _, item := range s.Items {
		if item.Source == "" || item.Source == "host" {
			if _, selected := rules[item.RuleID]; !selected {
				continue
			}
		}
		items = append(items, item)
	}
	s.Items = items
	for i := range s.Items {
		item := &s.Items[i]
		if item.Source == "" {
			item.Source = "host"
		}
		if item.Source == "host" {
			if item.SourceName == "" {
				item.SourceName = "主机告警"
			}
			if item.EnabledAt == nil {
				item.EnabledAt = rules[item.RuleID].EnabledAt
			}
			if item.Revision == 0 {
				item.Revision = rules[item.RuleID].Revision
			}
		}
		if item.ActivePeriods == nil {
			item.ActivePeriods = []inspection.ActivePeriod{{Start: s.PeriodStart, End: s.PeriodEnd, Confirmed: false}}
			item.ActiveSeconds = int64(s.PeriodEnd.Sub(s.PeriodStart).Seconds())
		}
		if item.Lifecycle == nil {
			item.Lifecycle = []inspection.RuleEvent{}
		}
		if item.RuleState == "" {
			item.RuleState = "historical"
			if item.Source == "host" {
				item.RuleState = firstNonEmptyString(states[item.RuleID], "historical")
			}
		}
		if item.RecordedSince == nil {
			for _, revision := range item.Revisions {
				at := revision.Start
				if !at.IsZero() && (item.RecordedSince == nil || at.Before(*item.RecordedSince)) {
					item.RecordedSince = &at
				}
			}
		}
		// The first version used alert-history incompleteness as a sampling gap.
		// Recover coverage only when its saved revisions prove the whole period.
		if len(item.Missing) == 1 && item.Missing[0].Reason == "告警历史不完整" {
			var valid []InspectionMonitorRange
			for _, revision := range item.Revisions {
				if revision.State == "valid" {
					if span, ok := clipMonitorRange(revision.Start, revision.End, s.PeriodStart, s.PeriodEnd); ok {
						valid = append(valid, span)
					}
				}
			}
			periodSeconds := int64(s.PeriodEnd.Sub(s.PeriodStart).Seconds())
			if periodSeconds > 0 && monitorUnionSeconds(valid) >= periodSeconds {
				item.Missing, item.CoveredSeconds = nil, periodSeconds
			} else {
				item.Missing[0].Kind, item.Missing[0].Reason = "unavailable", "监测覆盖未确认"
			}
		}
		missing := []InspectionMonitorRange{}
		for _, gap := range item.Missing {
			if !gap.End.After(gap.Start) {
				continue
			}
			missing = append(missing, classifyMonitorGap(gap, item.RecordedSince)...)
		}
		sort.SliceStable(missing, func(i, j int) bool { return missing[i].Start.Before(missing[j].Start) })
		item.Missing = []InspectionMonitorRange{}
		for _, gap := range missing {
			if n := len(item.Missing); n > 0 {
				previous := &item.Missing[n-1]
				if previous.End.Equal(gap.Start) && previous.Kind == gap.Kind && previous.Reason == gap.Reason {
					previous.End = gap.End
					continue
				}
			}
			item.Missing = append(item.Missing, gap)
		}
		item.MissingSeconds = monitorUnionSeconds(item.Missing)
		item.CoverageBreakdown = []InspectionMonitorCoverage{}
		for _, category := range monitorCoverageKinds {
			var ranges []InspectionMonitorRange
			for _, gap := range item.Missing {
				if gap.Kind == category.kind {
					ranges = append(ranges, gap)
				}
			}
			if len(ranges) > 0 {
				item.CoverageBreakdown = append(item.CoverageBreakdown, InspectionMonitorCoverage{Kind: category.kind, Label: category.label, Seconds: monitorUnionSeconds(ranges), Count: len(ranges)})
			}
		}
		item.CheckStatus = inspectionMonitorCheckStatus(*item)
		item.EnabledPeriods, item.EnabledDurationSeconds = inspectionRuleEnabledPeriods(*item, s.PeriodStart, s.PeriodEnd)
	}
	s.summarize()
}

func applyInspectionActivePeriods(item *InspectionMonitorPeriodItem, history HostInspectionAlertHistory) {
	activeRanges := []InspectionMonitorRange{}
	for _, period := range item.ActivePeriods {
		activeRanges = append(activeRanges, InspectionMonitorRange{Start: period.Start, End: period.End})
	}
	item.ActiveSeconds = monitorUnionSeconds(activeRanges)
	item.InactiveSeconds = int64(history.PeriodEnd.Sub(history.PeriodStart).Seconds()) - item.ActiveSeconds
	if item.InactiveSeconds < 0 {
		item.InactiveSeconds = 0
	}
	missing := []InspectionMonitorRange{}
	for _, gap := range item.Missing {
		for _, active := range item.ActivePeriods {
			if clipped, ok := clipMonitorRange(gap.Start, gap.End, active.Start, active.End); ok {
				clipped.Kind, clipped.Reason = gap.Kind, gap.Reason
				missing = append(missing, clipped)
			}
		}
	}
	item.Missing = missing
	item.MissingSeconds = monitorUnionSeconds(missing)
	item.CoveredSeconds = item.ActiveSeconds - item.MissingSeconds
	if item.CoveredSeconds < 0 {
		item.CoveredSeconds = 0
	}
	if history.DataStatus == "partial" && history.RecordedSince != nil {
		item.AlertCountKnown = true
		for _, active := range item.ActivePeriods {
			if active.Start.Before(*history.RecordedSince) {
				item.AlertCountKnown = false
				break
			}
		}
	}
}

func classifyMonitorGap(gap InspectionMonitorRange, recordedSince *time.Time) []InspectionMonitorRange {
	if gap.Kind == "" {
		switch {
		case strings.Contains(gap.Reason, "历史"):
			gap.Kind, gap.Reason = "history_unrecorded", "历史未记录"
		case strings.Contains(gap.Reason, "停用"):
			gap.Kind = "disabled"
		case strings.Contains(gap.Reason, "删除"):
			gap.Kind = "deleted"
		case strings.Contains(gap.Reason, "等待"), strings.Contains(gap.Reason, "配置已调整"):
			gap.Kind = "pending"
		case strings.Contains(gap.Reason, "采集"), strings.Contains(gap.Reason, "采样"):
			gap.Kind = "invalid_sample"
		case gap.Reason == "未记录有效监测" || gap.Reason == "":
			if recordedSince == nil || !gap.End.After(*recordedSince) {
				gap.Kind, gap.Reason = "history_unrecorded", "历史未记录"
			} else if gap.Start.Before(*recordedSince) {
				before := InspectionMonitorRange{Start: gap.Start, End: *recordedSince, Kind: "history_unrecorded", Reason: "历史未记录"}
				gap.Start, gap.Kind, gap.Reason = *recordedSince, "interrupted", "监测记录中断"
				return []InspectionMonitorRange{before, gap}
			} else {
				gap.Kind, gap.Reason = "interrupted", "监测记录中断"
			}
		default:
			gap.Kind = "unavailable"
		}
	}
	if gap.Reason == "" {
		gap.Reason = monitorCoverageLabel(gap.Kind)
	}
	return []InspectionMonitorRange{gap}
}
