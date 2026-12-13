package asset

import (
	"context"
	"encoding/json"
	"sort"
	"strconv"
	"time"

	"github.com/ydcloud-dy/opshub/internal/biz/inspection"
)

// The scheduler runs every minute. A missed heartbeat beyond this tolerance
// creates a gap, even when the next successful sample has the same value.
const InspectionMonitorHeartbeatGrace = 90 * time.Second

type HostInspectionMonitorSpan struct {
	RuleID                                uint
	RuleHash, RuleSnapshot, State, Reason string
	StartedAt, LastEvaluatedAt            time.Time
	EndedAt                               *time.Time
}

type HostInspectionMonitorPeriodRepo interface {
	ListInspectionMonitorSpans(context.Context, uint, time.Time, time.Time) ([]HostInspectionMonitorSpan, error)
	ListInspectionMonitorRecordingStarts(context.Context, uint) (map[uint]time.Time, error)
}

type HostInspectionRuleLifecycleRepo interface {
	ListInspectionRuleEvents(context.Context, uint, time.Time) ([]inspection.RuleEvent, error)
}

type inspectionMonitorEvidence struct {
	RecordingStarts map[uint]time.Time
	Lifecycle       []inspection.RuleEvent
}

type InspectionMonitorRange = inspection.Range

type InspectionMonitorRevision = inspection.Revision

type InspectionMonitorPeriodItem = inspection.RuleReport

type HostInspectionMonitoringSummary struct {
	Version       int                           `json:"version"`
	PeriodStart   time.Time                     `json:"periodStart"`
	PeriodEnd     time.Time                     `json:"periodEnd"`
	Total         int                           `json:"total"`
	Passed        int                           `json:"passed"`
	Failed        int                           `json:"failed"`
	Skipped       int                           `json:"skipped"`
	NotApplicable int                           `json:"notApplicable"`
	Items         []InspectionMonitorPeriodItem `json:"items"`
}

func (uc *HostInspectionUseCase) reportMonitoringSummary(ctx context.Context, report *HostInspectionReport, history HostInspectionAlertHistory) HostInspectionMonitoringSummary {
	var summary HostInspectionMonitoringSummary
	if report.MonitoringSummaryJSON != "" && json.Unmarshal([]byte(report.MonitoringSummaryJSON), &summary) == nil && summary.Version == 1 {
		summary.normalizeCoverage(report)
		return summary
	}
	// Old reports have snapshots and occurrences, but no proof of continuous
	// evaluation. Never use today's healthy monitor to fill their historical gaps.
	return buildInspectionMonitoringSummary(report, history, nil, "历史监测过程未记录")
}

func (uc *HostInspectionUseCase) freezeMonitoringSummary(ctx context.Context, report *HostInspectionReport, history HostInspectionAlertHistory) HostInspectionMonitoringSummary {
	var spans []HostInspectionMonitorSpan
	var recordingStarts map[uint]time.Time
	var lifecycle []inspection.RuleEvent
	reason := "未记录有效监测"
	if repo, ok := uc.repo.(HostInspectionMonitorPeriodRepo); ok {
		var err error
		spans, err = repo.ListInspectionMonitorSpans(ctx, report.HostID, history.PeriodStart, history.PeriodEnd)
		if err == nil {
			recordingStarts, err = repo.ListInspectionMonitorRecordingStarts(ctx, report.HostID)
		}
		if err != nil {
			spans, reason = nil, "监测过程读取失败"
		}
	}
	if repo, ok := uc.repo.(HostInspectionRuleLifecycleRepo); ok {
		lifecycle, _ = repo.ListInspectionRuleEvents(ctx, report.HostID, history.PeriodEnd)
	}
	return buildInspectionMonitoringSummary(report, history, spans, reason, inspectionMonitorEvidence{RecordingStarts: recordingStarts, Lifecycle: lifecycle})
}

func buildInspectionMonitoringSummary(report *HostInspectionReport, history HostInspectionAlertHistory, spans []HostInspectionMonitorSpan, gapReason string, evidence ...inspectionMonitorEvidence) HostInspectionMonitoringSummary {
	summary := HostInspectionMonitoringSummary{Version: 1, PeriodStart: history.PeriodStart, PeriodEnd: history.PeriodEnd, Items: []InspectionMonitorPeriodItem{}}
	snapshot, _ := DecodeHostInspectionTemplateSnapshot(report.TemplateSnapshotJSON)
	snapshot = inspectionSnapshotForHost(snapshot, report.HostID)
	// The task's frozen rule list defines report membership. Lifecycle, samples
	// and alert occurrences provide evidence only; they cannot add old rules.
	rules := map[uint]HostInspectionMonitorRule{}
	for _, rule := range snapshot.MonitorRules {
		rules[rule.ID] = rule
	}
	resource := inspection.Resource{Type: "host", ID: strconv.FormatUint(uint64(report.HostID), 10)}
	metadata := inspectionMonitorEvidence{}
	if len(evidence) > 0 {
		metadata = evidence[0]
	}
	lifecycles := map[uint][]inspection.RuleEvent{}
	for _, event := range metadata.Lifecycle {
		if _, selected := rules[event.RuleID]; selected {
			lifecycles[event.RuleID] = append(lifecycles[event.RuleID], event)
		}
	}
	byRule := map[uint][]HostInspectionMonitorSpan{}
	for _, span := range spans {
		if _, selected := rules[span.RuleID]; !selected {
			continue
		}
		byRule[span.RuleID] = append(byRule[span.RuleID], span)
	}
	alerts := map[uint][]HostInspectionAlertRecord{}
	for _, event := range history.Items {
		if event.RuleID == 0 || (event.Source != "" && event.Source != "host") {
			continue
		}
		if _, selected := rules[event.RuleID]; !selected {
			continue
		}
		// Other rules' occurrences remain in the independent alert history.
		alerts[event.RuleID] = append(alerts[event.RuleID], event)
	}
	checks := map[uint]HostInspectionCheckResult{}
	for _, check := range DecodeHostInspectionChecks(report) {
		if check.MonitorRuleID > 0 && check.Status != HostInspectionCheckNotApplicable {
			checks[check.MonitorRuleID] = check
		}
	}
	for id, rule := range rules {
		displayRule := rule
		for _, event := range lifecycles[id] {
			if event.After != nil && event.After.AppliesTo(resource) {
				displayRule = *event.After
			} else if event.Before != nil && event.Before.AppliesTo(resource) {
				displayRule = *event.Before
			}
		}
		item := InspectionMonitorPeriodItem{RuleID: id, HostID: report.HostID, HostName: report.HostNameSnapshot, HostIP: report.HostIPSnapshot,
			Source: "host", SourceName: "主机告警", Resource: resource,
			RuleName: displayRule.Name, MonitorObject: displayRule.Target, Condition: firstNonEmptyString(displayRule.Condition, displayRule.Threshold, "历史条件未记录"), Severity: displayRule.Severity,
			SnapshotStatus: HostInspectionCheckSkipped, Missing: []InspectionMonitorRange{}, Revisions: []InspectionMonitorRevision{}, AlertCountKnown: history.DataStatus == "complete", AlertDurationKnown: true}
		if metadata.RecordingStarts != nil {
			if at, ok := metadata.RecordingStarts[id]; ok {
				item.RecordedSince = &at
			}
		}
		item.EnabledAt, item.Revision = displayRule.EnabledAt, displayRule.Revision
		item.Lifecycle = lifecycles[id]
		item.LifecycleRecorded = len(item.Lifecycle) > 0
		item.ActivePeriods = inspection.EffectivePeriods(resource, item.Lifecycle, history.PeriodStart, history.PeriodEnd)
		item.RuleState = "disabled"
		if rule.Enabled {
			item.RuleState = "enabled"
		}
		if events := lifecycles[id]; len(events) > 0 && events[len(events)-1].After != nil {
			last := events[len(events)-1]
			if last.Action == "deleted" || !last.After.AppliesTo(resource) {
				item.RuleState = "historical"
			} else if last.After.Enabled {
				item.RuleState = "enabled"
			} else {
				item.RuleState = "disabled"
			}
			if last.After.AppliesTo(resource) {
				item.EnabledAt = last.After.EnabledAt
				item.Revision = last.After.Revision
			}
		}
		if check, ok := checks[id]; ok {
			item.CurrentValue, item.SnapshotStatus, item.SnapshotAt = check.CurrentValue, check.Status, check.CollectedAt
			item.SnapshotSource, item.EvaluationReason = check.Source, check.Reason
		}
		if item.RuleState != "enabled" || item.Revision != rule.Revision {
			item.CurrentValue, item.SnapshotAt = "", nil
			item.SnapshotStatus = HostInspectionCheckSkipped
		}
		buildMonitorCoverage(&item, byRule[id], history.PeriodStart, history.PeriodEnd, gapReason)
		applyInspectionActivePeriods(&item, history)
		var alertRanges []InspectionMonitorRange
		seen := map[string]bool{}
		for _, event := range alerts[id] {
			if event.EpisodeKey != "" && seen[event.EpisodeKey] {
				continue
			}
			seen[event.EpisodeKey] = true
			end := history.PeriodEnd
			if event.EndsAt != nil && event.EndsAt.Before(end) {
				end = *event.EndsAt
			}
			if event.RecoveredAt != nil && event.RecoveredAt.Before(end) {
				end = *event.RecoveredAt
			}
			if event.ClosedAt != nil && event.ClosedAt.Before(end) {
				end = *event.ClosedAt
			}
			var eventRanges []InspectionMonitorRange
			if event.StartsAt != nil {
				for _, active := range item.ActivePeriods {
					if period, ok := clipMonitorRange(*event.StartsAt, end, active.Start, active.End); ok {
						eventRanges = append(eventRanges, period)
					}
				}
				if len(eventRanges) == 0 {
					continue
				}
			}
			item.AlertCount++
			if event.StartsAt == nil || (event.Status == "unknown" && event.RecoveredAt == nil && event.ClosedAt == nil) {
				item.AlertDurationKnown = false
				continue
			}
			if event.RecoveredAt != nil && !event.RecoveredAt.After(history.PeriodEnd) {
				item.RecoveredInPeriod++
			} else if event.ClosedAt != nil && !event.ClosedAt.After(history.PeriodEnd) {
				item.ClosedInPeriod++
			} else if event.Status != "unknown" && len(item.ActivePeriods) > 0 && item.ActivePeriods[len(item.ActivePeriods)-1].End.Equal(history.PeriodEnd) {
				item.FiringAtEnd++
			}
			alertRanges = append(alertRanges, eventRanges...)
		}
		item.AlertDurationSeconds = monitorUnionSeconds(alertRanges)
		item.MissingSeconds = monitorUnionSeconds(item.Missing)
		item.Status = HostInspectionCheckPassed
		if item.AlertCount > 0 {
			item.Status = HostInspectionCheckFailed
		} else if item.LifecycleRecorded && len(item.ActivePeriods) == 0 {
			item.Status = HostInspectionCheckNotApplicable
		} else if len(item.Missing) > 0 || !item.AlertCountKnown {
			item.Status = HostInspectionCheckSkipped
		}
		summary.Items = append(summary.Items, item)
	}
	summary.summarize()
	summary.normalizeCoverage(report)
	return summary
}

func buildMonitorCoverage(item *InspectionMonitorPeriodItem, spans []HostInspectionMonitorSpan, start, end time.Time, gapReason string) {
	sort.SliceStable(spans, func(i, j int) bool { return spans[i].StartedAt.Before(spans[j].StartedAt) })
	cursor := start
	lastRevision := ""
	for _, span := range spans {
		at := span.StartedAt
		if item.RecordedSince == nil || at.Before(*item.RecordedSince) {
			item.RecordedSince = &at
		}
	}
	for _, span := range spans {
		until := end
		if span.EndedAt != nil {
			until = *span.EndedAt
		}
		if span.State == "valid" || span.State == "no_data" {
			if limit := span.LastEvaluatedAt.Add(InspectionMonitorHeartbeatGrace); limit.Before(until) {
				until = limit
			}
		}
		range_, ok := clipMonitorRange(span.StartedAt, until, start, end)
		if !ok {
			continue
		}
		var rule HostInspectionMonitorRule
		_ = json.Unmarshal([]byte(span.RuleSnapshot), &rule)
		revision := span.RuleHash + ":" + span.State
		if revision == lastRevision && len(item.Revisions) > 0 {
			item.Revisions[len(item.Revisions)-1].End = range_.End
		} else {
			item.Revisions = append(item.Revisions, InspectionMonitorRevision{Start: range_.Start, End: range_.End, Name: rule.Name, Target: rule.Target, Condition: firstNonEmptyString(rule.Condition, rule.Threshold), State: span.State})
		}
		lastRevision = revision
		if range_.Start.After(cursor) {
			item.Missing = append(item.Missing, InspectionMonitorRange{Start: cursor, End: range_.Start, Reason: gapReason})
		}
		if range_.Start.Before(cursor) {
			range_.Start = cursor
		}
		if !range_.End.After(range_.Start) {
			continue
		}
		if span.State == "valid" {
			item.CoveredSeconds += int64(range_.End.Sub(range_.Start).Seconds())
		} else {
			range_.Kind = monitorSpanCoverageKind(span.State)
			range_.Reason = firstNonEmptyString(span.Reason, "采集缺失")
			item.Missing = append(item.Missing, range_)
		}
		cursor = range_.End
	}
	if cursor.Before(end) {
		item.Missing = append(item.Missing, InspectionMonitorRange{Start: cursor, End: end, Reason: gapReason})
	}
}

func clipMonitorRange(start, end, lower, upper time.Time) (InspectionMonitorRange, bool) {
	if start.Before(lower) {
		start = lower
	}
	if end.After(upper) {
		end = upper
	}
	return InspectionMonitorRange{Start: start, End: end}, end.After(start)
}

func monitorUnionSeconds(ranges []InspectionMonitorRange) int64 {
	if len(ranges) == 0 {
		return 0
	}
	ranges = append([]InspectionMonitorRange(nil), ranges...)
	sort.Slice(ranges, func(i, j int) bool { return ranges[i].Start.Before(ranges[j].Start) })
	start, end := ranges[0].Start, ranges[0].End
	var total time.Duration
	for _, item := range ranges[1:] {
		if item.Start.After(end) {
			total += end.Sub(start)
			start, end = item.Start, item.End
		} else if item.End.After(end) {
			end = item.End
		}
	}
	total += end.Sub(start)
	return int64(total.Seconds())
}

func (s *HostInspectionMonitoringSummary) summarize() {
	s.Total, s.Passed, s.Failed, s.Skipped, s.NotApplicable = len(s.Items), 0, 0, 0, 0
	for _, row := range s.Items {
		switch inspectionMonitorCheckStatus(row) {
		case HostInspectionCheckPassed:
			s.Passed++
		case HostInspectionCheckFailed:
			s.Failed++
		case HostInspectionCheckNotApplicable:
			s.NotApplicable++
		default:
			s.Skipped++
		}
	}
	rank := map[string]int{HostInspectionCheckFailed: 0, HostInspectionCheckSkipped: 1, HostInspectionCheckPassed: 2, HostInspectionCheckNotApplicable: 3}
	sort.SliceStable(s.Items, func(i, j int) bool {
		a, b := s.Items[i], s.Items[j]
		if rank[inspectionMonitorCheckStatus(a)] != rank[inspectionMonitorCheckStatus(b)] {
			return rank[inspectionMonitorCheckStatus(a)] < rank[inspectionMonitorCheckStatus(b)]
		}
		if a.HostID != b.HostID {
			return a.HostID < b.HostID
		}
		if a.Source != b.Source {
			return a.Source < b.Source
		}
		return a.RuleID < b.RuleID
	})
}

func mergeMonitoringSummary(dst *HostInspectionMonitoringSummary, src HostInspectionMonitoringSummary) {
	dst.Version = 1
	if dst.PeriodStart.IsZero() || src.PeriodStart.Before(dst.PeriodStart) {
		dst.PeriodStart = src.PeriodStart
	}
	if src.PeriodEnd.After(dst.PeriodEnd) {
		dst.PeriodEnd = src.PeriodEnd
	}
	dst.Items = append(dst.Items, src.Items...)
	dst.summarize()
}

func inspectionPeriodCoverage(checks []HostInspectionCheckResult, summary HostInspectionMonitoringSummary) HostInspectionCoverage {
	combined := inspectionBaseChecks(checks)
	for _, row := range summary.Items {
		combined = append(combined, HostInspectionCheckResult{Status: inspectionMonitorCheckStatus(row)})
	}
	return BuildHostInspectionCoverage(combined)
}

func inspectionBaseChecks(checks []HostInspectionCheckResult) []HostInspectionCheckResult {
	result := []HostInspectionCheckResult{}
	for _, check := range checks {
		if check.MonitorRuleID == 0 {
			result = append(result, check)
		}
	}
	return result
}
