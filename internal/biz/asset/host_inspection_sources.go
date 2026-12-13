package asset

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/ydcloud-dy/opshub/internal/biz/inspection"
)

// Register during application startup. The built-in host source retains its
// existing adapter; future modules supply the same resource-aware report data.
func (uc *HostInspectionUseCase) AddInspectionSource(source inspection.Source) error {
	if source == nil || !regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`).MatchString(source.Key()) || source.Key() == "host" || source.Name() == "" {
		return fmt.Errorf("巡检监控来源无效")
	}
	if uc.inspectionSources == nil {
		uc.inspectionSources = map[string]inspection.Source{}
	}
	if _, exists := uc.inspectionSources[source.Key()]; exists {
		return fmt.Errorf("巡检监控来源重复")
	}
	uc.inspectionSources[source.Key()] = source
	return nil
}

func inspectionReportResource(report *HostInspectionReport) inspection.Resource {
	return inspection.Resource{Type: "host", ID: strconv.FormatUint(uint64(report.HostID), 10), Name: report.HostNameSnapshot}
}

func (uc *HostInspectionUseCase) captureInspectionSources(ctx context.Context, report *HostInspectionReport, history *HostInspectionAlertHistory, summary *HostInspectionMonitoringSummary) error {
	snapshot, err := DecodeHostInspectionTemplateSnapshot(report.TemplateSnapshotJSON)
	if err != nil {
		return err
	}
	if snapshot.MonitorMode != "auto" || len(uc.inspectionSources) == 0 {
		return nil
	}
	resource := inspectionReportResource(report)
	keys := make([]string, 0, len(uc.inspectionSources))
	for key := range uc.inspectionSources {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	excludedAppLogRules := inspectionExcludedRuleNameSet(snapshot.ExcludedAppLogRuleNames)
	for _, key := range keys {
		source := uc.inspectionSources[key]
		captured, err := source.Capture(ctx, inspection.CaptureRequest{Resource: resource, OperatorID: report.OperatorID, Start: history.PeriodStart, End: history.PeriodEnd})
		if err != nil {
			return fmt.Errorf("读取%s巡检数据失败", source.Name())
		}
		seen := map[uint]bool{}
		excludedRuleIDs := map[uint]bool{}
		for _, item := range captured.Rules {
			if key == "application_logs" && excludedAppLogRules[strings.TrimSpace(item.RuleName)] {
				if item.RuleID > 0 {
					excludedRuleIDs[item.RuleID] = true
				}
				continue
			}
			associated := item.Resource.Type == resource.Type && item.Resource.ID == resource.ID
			for _, ref := range item.RelatedResources {
				associated = associated || ref.Type == resource.Type && ref.ID == resource.ID
			}
			if item.HostID == report.HostID {
				associated = true
			}
			validStatus := item.Status == HostInspectionCheckPassed || item.Status == HostInspectionCheckFailed || item.Status == HostInspectionCheckSkipped || item.Status == HostInspectionCheckNotApplicable
			validState := item.RuleState == "enabled" || item.RuleState == "disabled" || item.RuleState == "paused" || item.RuleState == "historical"
			if !associated || item.RuleID == 0 || seen[item.RuleID] || !validStatus || !validState || item.RuleName == "" || item.MonitorObject == "" {
				return fmt.Errorf("%s巡检规则数据不完整", source.Name())
			}
			if item.Status == HostInspectionCheckPassed && (item.CoveredSeconds <= 0 || len(item.Missing) > 0 || !item.AlertCountKnown || item.AlertCount > 0) {
				return fmt.Errorf("%s巡检结论缺少有效证据", source.Name())
			}
			seen[item.RuleID] = true
			item.Source, item.SourceName = key, source.Name()
			item.HostID, item.HostName, item.HostIP = report.HostID, report.HostNameSnapshot, report.HostIPSnapshot
			summary.Items = append(summary.Items, item)
		}
		for _, event := range captured.Alerts {
			if key == "application_logs" && (excludedRuleIDs[event.RuleID] || excludedAppLogRules[strings.TrimSpace(event.RuleName)]) {
				continue
			}
			if !seen[event.RuleID] || event.EpisodeKey == "" {
				return fmt.Errorf("%s告警记录缺少关联规则", source.Name())
			}
			event.Source = key
			event.SourceName = source.Name()
			event.HostID, event.HostName, event.HostIP = report.HostID, report.HostNameSnapshot, report.HostIPSnapshot
			history.Items = append(history.Items, event)
		}
		if len(seen) > 0 && captured.HistoryStatus != "complete" {
			history.DataStatus = "partial"
		}
		if captured.RecordedSince != nil && (history.RecordedSince == nil || captured.RecordedSince.After(*history.RecordedSince)) {
			history.RecordedSince = captured.RecordedSince
		}
	}
	summary.summarize()
	history.summarize()
	return nil
}

func (uc *HostInspectionUseCase) refreshInspectionSourceAlerts(ctx context.Context, report *HostInspectionReport, history *HostInspectionAlertHistory) {
	groups := map[string][]inspection.AlertRecord{}
	for _, event := range history.Items {
		if event.Source != "" && event.Source != "host" && (event.Status == "firing" || event.Status == "unknown") {
			groups[event.Source] = append(groups[event.Source], event)
		}
	}
	for key, frozen := range groups {
		source := uc.inspectionSources[key]
		if source == nil {
			history.DataStatus = "unavailable"
			continue
		}
		rows, err := source.Refresh(ctx, inspection.CaptureRequest{Resource: inspectionReportResource(report), OperatorID: report.OperatorID, Start: history.PeriodStart, End: history.PeriodEnd}, frozen)
		if err != nil {
			history.DataStatus = "unavailable"
			continue
		}
		live := map[string]inspection.AlertRecord{}
		for _, event := range rows {
			live[event.EpisodeKey] = event
		}
		for i := range history.Items {
			event := &history.Items[i]
			if event.Source != key {
				continue
			}
			if updated, ok := live[event.EpisodeKey]; ok && updated.RuleID == event.RuleID && updated.ID == event.ID {
				event.Status, event.RecoveredAt, event.ClosedAt, event.RecoveryValue, event.CloseReason, event.EndsAt = updated.Status, updated.RecoveredAt, updated.ClosedAt, updated.RecoveryValue, updated.CloseReason, updated.EndsAt
			}
		}
	}
}
