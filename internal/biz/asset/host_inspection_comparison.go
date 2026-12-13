package asset

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"gorm.io/gorm"
)

type HostInspectionComparisonItem struct {
	CheckKey       string `json:"checkKey"`
	ResourceKey    string `json:"resourceKey"`
	Title          string `json:"title"`
	Severity       string `json:"severity"`
	Change         string `json:"change"`
	IssueID        uint   `json:"issueId"`
	CurrentStatus  string `json:"currentStatus"`
	PreviousStatus string `json:"previousStatus"`
	Reason         string `json:"reason"`
}

type HostInspectionComparison struct {
	ReportID         uint                            `json:"reportId"`
	BaselineReportID uint                            `json:"baselineReportId"`
	Comparable       bool                            `json:"comparable"`
	Reason           string                          `json:"reason"`
	NewCount         int                             `json:"newCount"`
	PersistentCount  int                             `json:"persistentCount"`
	ResolvedCount    int                             `json:"resolvedCount"`
	UnknownCount     int                             `json:"unknownCount"`
	Items            []*HostInspectionComparisonItem `json:"items"`
}

func BuildHostInspectionComparison(current, baseline *HostInspectionReport) *HostInspectionComparison {
	result := &HostInspectionComparison{ReportID: current.ID, Items: make([]*HostInspectionComparisonItem, 0)}
	if baseline != nil {
		result.BaselineReportID = baseline.ID
		result.Comparable = current.TemplateSnapshotHash != "" && current.TemplateSnapshotHash == baseline.TemplateSnapshotHash && current.RuleVersion != "" && current.RuleVersion == baseline.RuleVersion
		if !result.Comparable {
			result.Reason = "模板或规则口径不同，变化项需人工核实"
		}
	} else {
		result.Reason = "没有更早的报告，本次可信异常作为首次发现记录"
	}
	currentChecks := make(map[string]HostInspectionCheckResult)
	previousChecks := make(map[string]HostInspectionCheckResult)
	keys := make(map[string]struct{})
	for _, check := range DecodeHostInspectionChecks(current) {
		key := HostInspectionIssueIdentity(current.HostID, check.CheckKey, check.ResourceKey)
		currentChecks[key] = check
		if check.Status == "failed" && !HostInspectionCheckIsMerged(check) {
			keys[key] = struct{}{}
		}
	}
	if baseline != nil {
		for _, check := range DecodeHostInspectionChecks(baseline) {
			key := HostInspectionIssueIdentity(current.HostID, check.CheckKey, check.ResourceKey)
			previousChecks[key] = check
			if check.Status == "failed" && !HostInspectionCheckIsMerged(check) {
				keys[key] = struct{}{}
			}
		}
	}
	// Legacy findings remain visible, but their absent pass/coverage evidence
	// cannot establish either a new problem or a recovery.
	if len(currentChecks) == 0 {
		result.Comparable = false
		result.Reason = "当前报告没有逐项检查证据，无法确认变化"
	}
	for key := range keys {
		check, present := currentChecks[key]
		previous, existed := previousChecks[key]
		source := check
		if !present {
			source = previous
		}
		item := &HostInspectionComparisonItem{CheckKey: source.CheckKey, ResourceKey: source.ResourceKey, Title: source.Title, Severity: source.Severity, Change: "unknown", CurrentStatus: check.Status, PreviousStatus: previous.Status}
		switch {
		case !present:
			item.Reason = "本次未覆盖该检查或资源，不能判定恢复"
		case HostInspectionCheckIsMerged(check):
			item.Reason = "本次汇总风险已合并到具体资源，不能直接比较该历史汇总项"
		case !check.Trustworthy || check.Status == "skipped" || check.Status == "not_applicable":
			item.Reason = "当前数据不足、过期或规则不适用，不能确认变化"
		case baseline == nil && check.Status == "failed":
			item.Change, item.Reason = "new", "首次巡检发现的可信异常"
		case !result.Comparable:
			item.Reason = "模板或规则口径不同，不能确认新增或恢复"
		case !existed || !previous.Trustworthy || (previous.Status != "failed" && previous.Status != "passed"):
			item.Reason = "上次未充分检查该资源，无法确认变化"
		case check.Status == "failed" && previous.Status == "failed":
			item.Change, item.Reason = "persistent", "同口径检查仍发现异常"
		case check.Status == "failed" && previous.Status == "passed":
			item.Change, item.Reason = "new", "上次检查通过，本次发现异常"
		case check.Status == "passed" && previous.Status == "failed" && (current.Status == HostInspectionStatusSuccess || current.Status == HostInspectionStatusPartialFailed):
			item.Change, item.Reason = "resolved", "同口径可信检查明确通过"
		default:
			item.Reason = "本次未完整完成，无法确认问题恢复"
		}
		switch item.Change {
		case "new":
			result.NewCount++
		case "persistent":
			result.PersistentCount++
		case "resolved":
			result.ResolvedCount++
		default:
			result.UnknownCount++
		}
		result.Items = append(result.Items, item)
	}
	sort.Slice(result.Items, func(i, j int) bool {
		if result.Items[i].CheckKey != result.Items[j].CheckKey {
			return result.Items[i].CheckKey < result.Items[j].CheckKey
		}
		return result.Items[i].ResourceKey < result.Items[j].ResourceKey
	})
	return result
}

func (uc *HostInspectionUseCase) CompareReport(ctx context.Context, reportID, baselineID uint) (*HostInspectionComparison, error) {
	report, err := uc.repo.GetReportByID(ctx, reportID)
	if err != nil {
		return nil, err
	}
	if report.GeneratedAt == nil || (report.Status != HostInspectionStatusSuccess && report.Status != HostInspectionStatusPartialFailed) {
		return nil, fmt.Errorf("报告尚未生成有效检查结果")
	}
	repo, err := uc.followupRepo()
	if err != nil {
		return nil, err
	}
	var baseline *HostInspectionReport
	if baselineID > 0 {
		baseline, err = uc.repo.GetReportByID(ctx, baselineID)
		if err != nil {
			return nil, err
		}
		if baseline.HostID != report.HostID || baseline.ID == report.ID {
			return nil, fmt.Errorf("只能与同一主机的其他巡检报告对比")
		}
		currentTime, previousTime := HostInspectionObservedAt(report), HostInspectionObservedAt(baseline)
		if previousTime.After(currentTime) || (previousTime.Equal(currentTime) && baseline.ID > report.ID) {
			return nil, fmt.Errorf("基准报告必须早于当前报告")
		}
		if baseline.GeneratedAt == nil {
			return nil, fmt.Errorf("基准报告没有可用检查结果")
		}
	} else {
		baseline, err = repo.FindInspectionComparisonBaseline(ctx, report)
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
	}
	// Old immutable reports did not record successful/skipped checks. Preserve
	// their findings as explicitly untrusted comparison evidence, never a pass.
	withLegacyChecks := func(source *HostInspectionReport) (*HostInspectionReport, error) {
		if source == nil || len(DecodeHostInspectionChecks(source)) > 0 {
			return source, nil
		}
		findings, err := uc.repo.GetFindingsByReportID(ctx, source.ID)
		if err != nil {
			return nil, err
		}
		checks := make([]HostInspectionCheckResult, 0, len(findings))
		for _, finding := range findings {
			if finding.Status == HostInspectionFindingStatusFailed {
				checks = append(checks, HostInspectionCheckResult{CheckKey: finding.CheckKey, ResourceKey: finding.ResourceKey, Title: finding.Title, Severity: finding.Severity, Status: "failed", Trustworthy: false, Reason: "历史报告缺少完整逐项证据"})
			}
		}
		copy := *source
		copy.CheckResultsJSON = encodeInspectionJSON(checks)
		return &copy, nil
	}
	comparisonReport, err := withLegacyChecks(report)
	if err != nil {
		return nil, err
	}
	comparisonBaseline, err := withLegacyChecks(baseline)
	if err != nil {
		return nil, err
	}
	result := BuildHostInspectionComparison(comparisonReport, comparisonBaseline)
	keys := make([]string, 0, len(result.Items))
	for _, item := range result.Items {
		keys = append(keys, HostInspectionIssueIdentity(report.HostID, item.CheckKey, item.ResourceKey))
	}
	issues, err := repo.GetInspectionIssuesByKeys(ctx, keys)
	if err != nil {
		return nil, err
	}
	byKey := make(map[string]uint, len(issues))
	for _, issue := range issues {
		byKey[issue.IssueKey] = issue.ID
	}
	for _, item := range result.Items {
		item.IssueID = byKey[HostInspectionIssueIdentity(report.HostID, item.CheckKey, item.ResourceKey)]
	}
	return result, nil
}
