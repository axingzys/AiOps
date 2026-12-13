package asset

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	docxrender "github.com/ydcloud-dy/opshub/internal/pkg/docx"
)

const (
	exportPriorityLimit   = 40
	exportComparisonLimit = 30
)

func (uc *HostInspectionUseCase) buildBatchDeliveryReport(ctx context.Context, batchID uint) (docxrender.HostInspectionBatch, *HostInspectionBatchVO, *HostInspectionBatchSummaryVO, error) {
	batchVO, err := uc.GetBatch(ctx, batchID)
	if err != nil {
		return docxrender.HostInspectionBatch{}, nil, nil, err
	}
	summary, err := uc.BuildBatchSummary(ctx, batchID)
	if err != nil {
		return docxrender.HostInspectionBatch{}, nil, nil, err
	}
	rawBatch, _ := uc.repo.GetBatchByID(ctx, batchID)
	items, _ := uc.repo.GetBatchItems(ctx, batchID)
	reportIDs := collectBatchReportIDs(items)
	reports, _ := uc.repo.GetReportsByIDs(ctx, reportIDs)
	findings, _ := uc.repo.GetFindingsByReportIDs(ctx, reportIDs)

	reportByID := make(map[uint]*HostInspectionReport, len(reports))
	for _, r := range reports {
		if r != nil {
			reportByID[r.ID] = r
		}
	}
	findingsByReportID := make(map[uint][]*HostInspectionFinding)
	for _, f := range findings {
		if f != nil {
			findingsByReportID[f.ReportID] = append(findingsByReportID[f.ReportID], f)
		}
	}
	for id := range findingsByReportID {
		sortFindingsForExport(findingsByReportID[id])
	}

	h := batchVO.AlertHistory
	brand := uc.reportBrand(ctx)
	generatedAt := reportTimeText(firstNonEmptyString(batchVO.FinishedAt, batchVO.CreatedAt))
	durationText := formatExportDurationMS(batchVO.DurationMS)
	triggerText := inspectionTriggerTypeText(rawBatch)

	out := docxrender.HostInspectionBatch{
		BrandName:              brand,
		TriggerType:            triggerText,
		GeneratedAt:            generatedAt,
		DurationText:           durationText,
		BatchNo:                batchVO.BatchNo,
		BatchName:              batchVO.BatchName,
		CollectMode:            batchVO.CollectMode,
		MetricWindow:           batchVO.MetricWindow,
		Status:                 inspectionStatusText(batchVO.Status),
		TotalHosts:             batchVO.TotalHosts,
		SuccessCount:           summary.SuccessHosts,
		PartialCount:           summary.PartialHosts,
		FailedCount:            summary.FailedHosts,
		TimeoutCount:           summary.TimeoutHosts,
		CanceledCount:          summary.CanceledHosts,
		UnfinishedCount:        summary.UnfinishedHosts,
		SkippedCount:           summary.SkippedHosts,
		EvaluatedHostCount:     summary.EvaluatedHostCount,
		HighestRiskLevel:       inspectionRiskText(summary.HighestRiskLevel),
		RiskHostCount:          summary.RiskHostCount,
		ActionableFindingTotal: summary.ActionableFindingTotal,
		CriticalCount:          summary.CriticalCount,
		HighCount:              summary.HighCount,
		WarningCount:           summary.WarningCount,
		DataSourcePartialHosts: summary.DataSourcePartialHosts,
		DataSourceMissingHosts: summary.DataSourceMissingHosts,
		OperatorName:           batchVO.OperatorName,
		StartedAt:              batchVO.StartedAt,
		FinishedAt:             reportTimeText(batchVO.FinishedAt),
		DurationMS:             batchVO.DurationMS,
		TemplateName:           batchVO.TemplateName,
		Period:                 reportHistoryPeriod(h),
		CheckSummary:           reportCoverageSummary(&batchVO.Coverage),
		HistorySummary:         reportHistorySummary(h),
		HistoryUpdatedAt:       reportDisplayTime(&h.UpdatedAt),
		Overview:               inspectionOverviewTable(firstNonEmptyString(batchVO.FinishedAt, batchVO.CreatedAt), batchVO.TemplateName, h),
		CheckTotals:            inspectionBatchCheckTotalsTable(batchVO),
		AlertTotals:            inspectionAlertTotalsTable(h),
		HostTable:              inspectionBatchHostTable(batchVO),
		ExceptionTable:         inspectionBatchExceptionTable(batchVO),
		AlertTable:             inspectionBatchAlertTable(h),
		HostRows:               docxBatchHostSummaryRows(summary.Hosts),
		PriorityRows:           docxBatchPriorityRows(summary.PriorityFindings),
		CommonIssueRows:        docxBatchCommonIssueRows(summary.CommonIssues),
		CategoryRows:           docxBatchCategoryRows(summary.CategorySummaries),
		FailedRows:             docxBatchFailedRows(summary.FailedItems),
		DataSourceRows:         docxBatchDataSourceRows(summary.DataSourceRows),
	}
	if rawBatch != nil {
		out.Remark = rawBatch.Remark
	}

	out.ConclusionBox, out.Conclusion = buildCustomerBatchConclusion(batchVO, summary, reports)
	out.KPICards = buildBatchKPICards(batchVO, summary)
	out.HealthSegments = buildBatchHealthSegments(batchVO, summary)
	out.CategoryBars = buildBatchCategoryBars(summary.CategorySummaries)

	issueByKey := uc.loadIssuesByFindings(ctx, findings)
	out.Comparison = uc.buildBatchComparison(ctx, items, reportByID)
	out.GroupTable = buildBatchGroupTable(batchVO.Items, reportByID)
	out.CommonIssueTable = buildBatchCommonIssueTable(summary.CommonIssues)
	out.CategoryTable = buildBatchCategoryTable(summary.CategorySummaries)
	out.PriorityTable = buildBatchPriorityTable(batchVO.Items, reportByID, findingsByReportID, issueByKey)
	out.ExceptionTable, out.DataGapTable = buildBatchSplitExceptionTables(batchVO.Exceptions)
	out.FailedTable = buildBatchFailedTable(summary.FailedItems, batchVO.SkippedCount)

	resTable, topBars := buildBatchResourceTable(batchVO.Items, reportByID)
	out.ResourceTable = resTable
	out.ResourceTopBars = topBars

	covTable, covNote := buildBatchMonitoringCoverageTable(batchVO.MonitoringSummary)
	out.MonitoringCoverageTable = covTable
	out.MonitoringCoverageNote = covNote

	credTable, gapNote := buildBatchDataCredibilityTable(summary.DataSourceRows, reportByID)
	out.DataCredibilityTable = credTable
	out.DataGapNote = gapNote

	out.TaskMetaTable = buildBatchTaskMetaTable(batchVO, rawBatch, triggerText, generatedAt, durationText)
	if rawBatch != nil && strings.TrimSpace(rawBatch.TemplateSnapshotJSON) != "" {
		if snap, snapErr := DecodeHostInspectionTemplateSnapshot(rawBatch.TemplateSnapshotJSON); snapErr == nil {
			out.ThresholdTable = docxrender.InspectionAppendix{
				Title:   "模板判定阈值标准",
				Headers: []string{"检查维度", "阈值口径", "评估说明"},
				Rows:    docxThresholdRows(&snap),
			}
		}
	}
	if len(out.ThresholdTable.Headers) == 0 {
		out.ThresholdTable = docxrender.InspectionAppendix{
			Title:   "模板判定阈值标准",
			Headers: []string{"检查维度", "阈值口径", "评估说明"},
			Rows:    docxThresholdRows(),
		}
	}
	return out, batchVO, summary, nil
}

func (uc *HostInspectionUseCase) buildSingleReportDelivery(ctx context.Context, detail *HostInspectionReportDetailVO) docxrender.HostInspectionReport {
	out := buildCompactInspectionDocx(detail)
	if detail == nil || detail.Report == nil {
		return out
	}
	r := detail.Report
	h := detail.AlertHistory
	out.BrandName = uc.reportBrand(ctx)
	out.DurationText = formatExportDurationMS(r.DurationMS)
	out.ConclusionBox = buildCustomerSingleConclusion(detail)
	out.KPICards = buildSingleKPICards(detail)
	out.CheckSegments = buildSingleCheckSegments(detail.Coverage)
	out.ResourceTable, out.ResourceBars = buildSingleResourceTable(detail.ResourceItems, detail.MetricSummary, detail.TemplateSnapshot)

	findings := make([]*HostInspectionFinding, 0, len(detail.Findings))
	for _, f := range detail.Findings {
		if f == nil {
			continue
		}
		findings = append(findings, &HostInspectionFinding{
			HostID:      r.HostID,
			CheckKey:    f.CheckKey,
			ResourceKey: f.ResourceKey,
		})
	}
	issueByKey := uc.loadIssuesByFindings(ctx, findings)
	out.PriorityTable = buildSinglePriorityTable(r.HostID, detail.Findings, issueByKey)

	if _, ok := uc.repo.(HostInspectionFollowupRepo); ok && r.ID > 0 {
		if cmp, err := uc.CompareReport(ctx, r.ID, 0); err == nil && cmp != nil {
			out.Comparison = singleComparisonSummary(cmp)
		}
	}
	out.DataCredibilityTable = docxrender.InspectionAppendix{
		Title:   "数据源完整性",
		Headers: []string{"数据源", "状态", "采集时间", "说明"},
		Rows:    docxDataSourceRows(detail.DataSources),
	}
	if freshness, ok := detail.DataFreshness.(map[string]any); ok {
		if msg := mapString(freshness, "message"); msg != "" {
			out.DataGapNote = "可信度评估：" + docxDataConfidence(detail.DataFreshness)
		}
	}
	if detail.TemplateSnapshot != nil {
		out.ThresholdTable = docxrender.InspectionAppendix{
			Title:   "判定阈值标准",
			Headers: []string{"检查维度", "阈值口径", "评估说明"},
			Rows:    docxThresholdRows(detail.TemplateSnapshot),
		}
	}
	out.TaskMetaTable = docxrender.InspectionAppendix{
		Title:   "巡检任务信息",
		Headers: []string{"项目", "内容", "项目", "内容"},
		Rows: [][]string{
			{"报告编号", r.ReportNo, "执行耗时", firstNonEmptyString(out.DurationText, "—")},
			{"巡检时间", reportTimeText(firstNonEmptyString(r.GeneratedAt, r.CreatedAt)), "采集模式", firstNonEmptyString(r.CollectMode, "quick")},
			{"统计周期", reportHistoryPeriod(h), "发起人", firstNonEmptyString(r.OperatorName, "—")},
			{"巡检模板", fmt.Sprintf("%s（v%d）", firstNonEmptyString(r.TemplateName, "标准巡检"), max(1, r.TemplateVersion)), "数据状态", sourceStatusText(firstNonEmptyString(r.DataSourceStatus, "unknown"))},
		},
	}
	return out
}

func buildCustomerBatchConclusion(batch *HostInspectionBatchVO, summary *HostInspectionBatchSummaryVO, reports []*HostInspectionReport) (docxrender.ReportCallout, string) {
	c := batch.Coverage
	passRate := "—"
	if c.Applicable > 0 {
		passRate = fmt.Sprintf("%.1f%%", float64(c.Passed)*100/float64(c.Applicable))
	}
	riskLabel := inspectionRiskText(summary.HighestRiskLevel)
	if riskLabel == "" || riskLabel == "-" {
		riskLabel = "低风险"
	}
	tone := "success"
	title := "巡检整体健康 · 运行状态良好"
	switch {
	case summary.CriticalCount > 0 || summary.FailedHosts > 0 || summary.TimeoutHosts > 0 || batch.AlertHistory.Firing > 0:
		tone = "danger"
		title = fmt.Sprintf("存在高危或中断风险（最高风险等级：%s）· 需立即处置", riskLabel)
	case summary.HighCount > 0 || summary.WarningCount > 0 || summary.PartialHosts > 0 || c.Skipped > 0:
		tone = "warning"
		title = fmt.Sprintf("发现异常或未完整评估项（最高风险等级：%s）· 建议按清单跟进", riskLabel)
	}

	parts := []string{
		fmt.Sprintf("本批次共纳入 %d 台主机（成功 %d 台、部分完成 %d 台、失败/超时 %d 台），累计完成 %d 项有效检查，综合通过率 %s。",
			batch.TotalHosts, summary.SuccessHosts, summary.PartialHosts, summary.FailedHosts+summary.TimeoutHosts+summary.CanceledHosts, c.Applicable, passRate),
	}
	if summary.ActionableFindingTotal > 0 {
		parts = append(parts, fmt.Sprintf("共检出 %d 项待处理风险（严重 %d、高危 %d、预警 %d），涉及 %d 台风险主机。",
			summary.ActionableFindingTotal, summary.CriticalCount, summary.HighCount, summary.WarningCount, summary.RiskHostCount))
	} else {
		parts = append(parts, "所有已评估检查项均未发现异常风险。")
	}
	if batch.AlertHistory.Total > 0 {
		parts = append(parts, fmt.Sprintf("统计周期内累计触发告警 %d 次（其中 %d 次仍在告警中，%d 次已恢复，%d 次已关闭）。",
			batch.AlertHistory.Total, batch.AlertHistory.Firing, batch.AlertHistory.Recovered, batch.AlertHistory.Closed))
	}
	if len(summary.CommonIssues) > 0 {
		parts = append(parts, fmt.Sprintf("最突出共性问题为「%s」（影响 %d 台主机）。", summary.CommonIssues[0].Title, summary.CommonIssues[0].HostCount))
	}
	if c.Skipped > 0 || summary.DataSourcePartialHosts+summary.DataSourceMissingHosts > 0 {
		parts = append(parts, fmt.Sprintf("另有 %d 项检查因数据源缺失或过期未能判定（%d 台数据源不完整），未评估项不代表健康，请结合数据可信度章节核查。",
			c.Skipped, summary.DataSourcePartialHosts+summary.DataSourceMissingHosts))
	}
	if note := buildLifecycleAndCapacityNote(reports); note != "" {
		parts = append(parts, note)
	}
	body := strings.Join(parts, "")
	return docxrender.ReportCallout{Tone: tone, Title: title, Body: body}, body
}

func buildBatchKPICards(batch *HostInspectionBatchVO, summary *HostInspectionBatchSummaryVO) []docxrender.ReportKPICard {
	c := batch.Coverage
	passRate := "—"
	passTone := "neutral"
	if c.Applicable > 0 {
		pct := float64(c.Passed) * 100 / float64(c.Applicable)
		passRate = fmt.Sprintf("%.1f%%", pct)
		switch {
		case pct >= 95 && c.Failed == 0:
			passTone = "success"
		case pct >= 80:
			passTone = "warning"
		default:
			passTone = "danger"
		}
	}
	hostTone := "success"
	failTotal := summary.FailedHosts + summary.TimeoutHosts + summary.CanceledHosts
	if failTotal > 0 {
		hostTone = "danger"
	} else if summary.PartialHosts > 0 {
		hostTone = "warning"
	}
	riskTone := "success"
	if summary.CriticalCount > 0 || summary.HighCount > 0 {
		riskTone = "danger"
	} else if summary.WarningCount > 0 {
		riskTone = "warning"
	}
	skipTone := "success"
	if c.Skipped > 0 {
		skipTone = "warning"
	}
	alertTone := "success"
	if batch.AlertHistory.Firing > 0 {
		alertTone = "danger"
	} else if batch.AlertHistory.Total > 0 {
		alertTone = "warning"
	}
	return []docxrender.ReportKPICard{
		{
			Label:   "受检主机",
			Value:   fmt.Sprintf("%d 台", batch.TotalHosts),
			Subtext: fmt.Sprintf("成功 %d · 部分 %d · 失败 %d", summary.SuccessHosts, summary.PartialHosts, failTotal),
			Tone:    hostTone,
		},
		{
			Label:   "检查通过率",
			Value:   passRate,
			Subtext: fmt.Sprintf("正常 %d / 适用 %d 项", c.Passed, c.Applicable),
			Tone:    passTone,
		},
		{
			Label:   "待处置风险项",
			Value:   fmt.Sprintf("%d 项", summary.ActionableFindingTotal),
			Subtext: fmt.Sprintf("严重 %d · 高危 %d · 预警 %d", summary.CriticalCount, summary.HighCount, summary.WarningCount),
			Tone:    riskTone,
		},
		{
			Label:   "数据不足项",
			Value:   fmt.Sprintf("%d 项", c.Skipped),
			Subtext: fmt.Sprintf("不完整数据源 %d 台", summary.DataSourcePartialHosts+summary.DataSourceMissingHosts),
			Tone:    skipTone,
		},
		{
			Label:   "周期告警次数",
			Value:   fmt.Sprintf("%d 次", batch.AlertHistory.Total),
			Subtext: fmt.Sprintf("告警中 %d · 已恢复 %d", batch.AlertHistory.Firing, batch.AlertHistory.Recovered+batch.AlertHistory.Closed),
			Tone:    alertTone,
		},
	}
}

func buildBatchHealthSegments(batch *HostInspectionBatchVO, summary *HostInspectionBatchSummaryVO) []docxrender.ReportChartSegment {
	healthy, warnOnly, highRisk, failed := 0, 0, 0, 0
	for _, host := range summary.Hosts {
		if host == nil {
			continue
		}
		if !isBatchSummaryResultStatus(host.Status) {
			failed++
			continue
		}
		if host.CriticalCount > 0 || host.HighCount > 0 || isHighRiskLevel(host.RiskLevel) {
			highRisk++
		} else if host.WarningCount > 0 || host.Status == HostInspectionStatusPartialFailed {
			warnOnly++
		} else {
			healthy++
		}
	}
	return []docxrender.ReportChartSegment{
		{Label: "正常无异常", Value: healthy, Color: "#16A34A"},
		{Label: "预警 / 部分可用", Value: warnOnly, Color: "#D97706"},
		{Label: "严重 / 高危", Value: highRisk, Color: "#DC2626"},
		{Label: "失败 / 未完成", Value: failed, Color: "#64748B"},
	}
}

func buildBatchCategoryBars(categories []*HostInspectionCategorySummaryVO) []docxrender.ReportBarItem {
	bars := make([]docxrender.ReportBarItem, 0, len(categories))
	for _, item := range categories {
		if item == nil {
			continue
		}
		total := item.CriticalCount + item.HighCount + item.WarningCount
		if total == 0 {
			continue
		}
		color := "#D97706"
		if item.CriticalCount > 0 {
			color = "#DC2626"
		} else if item.HighCount > 0 {
			color = "#EA580C"
		}
		bars = append(bars, docxrender.ReportBarItem{
			Label:   firstNonEmptyString(item.CategoryName, inspectionCategoryText(item.Category)),
			Value:   float64(total),
			Display: fmt.Sprintf("%d 项（%d 台）", total, item.AffectedHosts),
			Color:   color,
		})
	}
	return bars
}

func (uc *HostInspectionUseCase) loadIssuesByFindings(ctx context.Context, findings []*HostInspectionFinding) map[string]*HostInspectionIssue {
	result := map[string]*HostInspectionIssue{}
	repo, ok := uc.repo.(HostInspectionFollowupRepo)
	if !ok || len(findings) == 0 {
		return result
	}
	keys := make([]string, 0, len(findings))
	seen := make(map[string]struct{}, len(findings))
	for _, f := range findings {
		if f == nil || f.HostID == 0 || f.CheckKey == "" {
			continue
		}
		k := HostInspectionIssueIdentity(f.HostID, f.CheckKey, f.ResourceKey)
		if _, exists := seen[k]; !exists {
			seen[k] = struct{}{}
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return result
	}
	issues, err := repo.GetInspectionIssuesByKeys(ctx, keys)
	if err != nil {
		return result
	}
	for _, issue := range issues {
		if issue != nil {
			result[issue.IssueKey] = issue
		}
	}
	return result
}

func (uc *HostInspectionUseCase) buildBatchComparison(ctx context.Context, items []*HostInspectionBatchItem, reportByID map[uint]*HostInspectionReport) *docxrender.BatchComparisonSummary {
	if _, ok := uc.repo.(HostInspectionFollowupRepo); !ok {
		return nil
	}
	type deltaEntry struct {
		rank   int
		host   string
		change string
		title  string
		sev    string
		status string
		reason string
	}
	summary := &docxrender.BatchComparisonSummary{
		Headers: []string{"主机", "变更类型", "检查项目", "严重度", "当前状态", "对比说明"},
	}
	entries := make([]deltaEntry, 0)
	changeRank := map[string]int{"new": 0, "persistent": 1, "resolved": 2, "unknown": 3}

	for _, item := range items {
		if item == nil || item.ReportID == 0 {
			continue
		}
		report := reportByID[item.ReportID]
		if report == nil || report.GeneratedAt == nil || !isBatchSummaryResultStatus(report.Status) {
			continue
		}
		cmp, err := uc.CompareReport(ctx, report.ID, 0)
		if err != nil || cmp == nil {
			continue
		}
		if cmp.BaselineReportID == 0 {
			summary.FirstHosts++
		} else if cmp.Comparable {
			summary.ComparableHosts++
		}
		summary.NewCount += cmp.NewCount
		summary.PersistentCount += cmp.PersistentCount
		summary.ResolvedCount += cmp.ResolvedCount
		summary.UnknownCount += cmp.UnknownCount

		host := firstNonEmptyString(item.HostIPSnapshot, item.HostNameSnapshot, "—")
		for _, ci := range cmp.Items {
			if ci == nil {
				continue
			}
			entries = append(entries, deltaEntry{
				rank:   changeRank[ci.Change],
				host:   host,
				change: comparisonChangeText(ci.Change),
				title:  ci.Title,
				sev:    inspectionSeverityText(ci.Severity),
				status: inspectionCheckStatusText(ci.CurrentStatus),
				reason: ci.Reason,
			})
		}
	}

	if summary.ComparableHosts == 0 && summary.FirstHosts == 0 && len(entries) == 0 {
		return nil
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].rank != entries[j].rank {
			return entries[i].rank < entries[j].rank
		}
		return entries[i].host < entries[j].host
	})
	limit := minInt(len(entries), exportComparisonLimit)
	for i := 0; i < limit; i++ {
		e := entries[i]
		summary.Rows = append(summary.Rows, []string{e.host, e.change, e.title, e.sev, e.status, e.reason})
	}
	summary.Note = fmt.Sprintf("可同口径对比主机 %d 台（首次巡检 %d 台）：新增异常 %d 项、持续未消 %d 项、已恢复 %d 项、待核实 %d 项。",
		summary.ComparableHosts, summary.FirstHosts, summary.NewCount, summary.PersistentCount, summary.ResolvedCount, summary.UnknownCount)
	if len(entries) > exportComparisonLimit {
		summary.Note += fmt.Sprintf("（明细共 %d 条，此处展示前 %d 条）", len(entries), exportComparisonLimit)
	}
	return summary
}

func singleComparisonSummary(cmp *HostInspectionComparison) *docxrender.BatchComparisonSummary {
	if cmp == nil {
		return nil
	}
	out := &docxrender.BatchComparisonSummary{
		NewCount:        cmp.NewCount,
		PersistentCount: cmp.PersistentCount,
		ResolvedCount:   cmp.ResolvedCount,
		UnknownCount:    cmp.UnknownCount,
		Headers:         []string{"变更类型", "检查项目", "严重度", "上次状态", "当前状态", "说明"},
	}
	if cmp.BaselineReportID == 0 {
		out.FirstHosts = 1
	} else if cmp.Comparable {
		out.ComparableHosts = 1
	}
	out.Note = fmt.Sprintf("新增 %d 项、持续 %d 项、已恢复 %d 项、待核实 %d 项。%s",
		cmp.NewCount, cmp.PersistentCount, cmp.ResolvedCount, cmp.UnknownCount, cmp.Reason)
	for _, ci := range cmp.Items {
		if ci == nil {
			continue
		}
		out.Rows = append(out.Rows, []string{
			comparisonChangeText(ci.Change),
			ci.Title,
			inspectionSeverityText(ci.Severity),
			firstNonEmptyString(inspectionCheckStatusTextOrDash(ci.PreviousStatus), "—"),
			firstNonEmptyString(inspectionCheckStatusTextOrDash(ci.CurrentStatus), "—"),
			ci.Reason,
		})
	}
	return out
}

func comparisonChangeText(change string) string {
	switch change {
	case "new":
		return "新增"
	case "persistent":
		return "持续"
	case "resolved":
		return "已恢复"
	default:
		return "待核实"
	}
}

func inspectionCheckStatusTextOrDash(status string) string {
	if strings.TrimSpace(status) == "" {
		return "—"
	}
	return inspectionCheckStatusText(status)
}

func buildBatchGroupTable(items []*HostInspectionBatchItemVO, reportByID map[uint]*HostInspectionReport) docxrender.InspectionAppendix {
	type groupAgg struct {
		name       string
		total      int
		success    int
		incomplete int
		highCrit   int
		warning    int
		passed     int
		applicable int
		alerts     int
	}
	groupBySiteGateway := len(collectBatchSiteGatewayNames(items)) > 0
	groups := map[string]*groupAgg{}
	order := []string{}
	for _, item := range items {
		if item == nil {
			continue
		}
		groupName := "未分组"
		if groupBySiteGateway {
			groupName = firstNonEmptyString(strings.TrimSpace(item.SiteGatewayName), "直连")
		} else if r := reportByID[item.ReportID]; r != nil && strings.TrimSpace(r.HostGroupNameSnapshot) != "" {
			groupName = strings.TrimSpace(r.HostGroupNameSnapshot)
		}
		agg := groups[groupName]
		if agg == nil {
			agg = &groupAgg{name: groupName}
			groups[groupName] = agg
			order = append(order, groupName)
		}
		agg.total++
		switch item.Status {
		case HostInspectionStatusSuccess:
			agg.success++
		default:
			agg.incomplete++
		}
		agg.highCrit += item.CriticalCount + item.HighCount
		agg.warning += item.WarningCount
		if item.Coverage != nil {
			agg.passed += item.Coverage.Passed
			agg.applicable += item.Coverage.Applicable
		}
		agg.alerts += item.AlertHistory.Total
	}
	sort.Strings(order)
	title := "按业务分组健康统计"
	firstHeader := "业务分组"
	if groupBySiteGateway {
		title = "按站点网关健康统计"
		firstHeader = "站点网关"
	}
	table := docxrender.InspectionAppendix{
		Title:   title,
		Headers: []string{firstHeader, "主机数", "成功", "部分/失败", "高危/严重", "预警", "通过率", "告警次数"},
	}
	for _, name := range order {
		agg := groups[name]
		rate := "—"
		if agg.applicable > 0 {
			rate = fmt.Sprintf("%.1f%%", float64(agg.passed)*100/float64(agg.applicable))
		}
		table.Rows = append(table.Rows, []string{
			agg.name,
			fmt.Sprint(agg.total),
			fmt.Sprint(agg.success),
			fmt.Sprint(agg.incomplete),
			fmt.Sprint(agg.highCrit),
			fmt.Sprint(agg.warning),
			rate,
			fmt.Sprint(agg.alerts),
		})
	}
	return table
}

func buildBatchCommonIssueTable(items []*HostInspectionCommonIssueVO) docxrender.InspectionAppendix {
	table := docxrender.InspectionAppendix{
		Title:   "共性问题 Top N",
		Headers: []string{"编号", "检查项目", "严重度", "影响台数", "示例主机", "统一治理建议"},
	}
	for i, item := range items {
		if item == nil {
			continue
		}
		table.Rows = append(table.Rows, []string{
			fmt.Sprintf("%02d", i+1),
			item.Title,
			inspectionSeverityText(item.Severity),
			fmt.Sprint(item.HostCount),
			firstNonEmptyString(strings.Join(item.HostExamples, "、"), "—"),
			firstNonEmptyString(item.Suggestion, "—"),
		})
	}
	return table
}

func buildBatchCategoryTable(items []*HostInspectionCategorySummaryVO) docxrender.InspectionAppendix {
	table := docxrender.InspectionAppendix{
		Title:   "风险分类分布",
		Headers: []string{"风险维度", "影响台数", "严重", "高危", "预警", "典型问题示例"},
	}
	for _, item := range items {
		if item == nil {
			continue
		}
		table.Rows = append(table.Rows, []string{
			firstNonEmptyString(item.CategoryName, inspectionCategoryText(item.Category)),
			fmt.Sprint(item.AffectedHosts),
			fmt.Sprint(item.CriticalCount),
			fmt.Sprint(item.HighCount),
			fmt.Sprint(item.WarningCount),
			firstNonEmptyString(strings.Join(item.Examples, "；"), "—"),
		})
	}
	return table
}

func buildBatchPriorityTable(items []*HostInspectionBatchItemVO, reportByID map[uint]*HostInspectionReport, findingsByReportID map[uint][]*HostInspectionFinding, issueByKey map[string]*HostInspectionIssue) docxrender.InspectionAppendix {
	type candidate struct {
		host     string
		severity string
		weight   int
		order    int
		title    string
		object   string
		current  string
		thresh   string
		advice   string
		followup string
	}
	candidates := make([]candidate, 0)
	for _, item := range items {
		if item == nil || item.ReportID == 0 {
			continue
		}
		report := reportByID[item.ReportID]
		host := formatReportHostLabel(item.HostName, item.HostIP)
		vos := make([]*HostInspectionFindingVO, 0, len(findingsByReportID[item.ReportID]))
		for _, f := range findingsByReportID[item.ReportID] {
			if f == nil || f.Status != HostInspectionFindingStatusFailed {
				continue
			}
			ev := decodeInspectionJSON(f.EvidenceJSON)
			reason, impact, verify, source, collectedAt := extractFindingEvidenceFields(ev)
			vos = append(vos, &HostInspectionFindingVO{
				ID:           f.ID,
				Category:     f.Category,
				CheckKey:     f.CheckKey,
				ResourceKey:  f.ResourceKey,
				Title:        f.Title,
				Severity:     f.Severity,
				Status:       f.Status,
				CurrentValue: f.CurrentValue,
				Threshold:    f.Threshold,
				Evidence:     ev,
				Suggestion:   f.Suggestion,
				Reason:       reason,
				Impact:       impact,
				Verify:       verify,
				Source:       source,
				CollectedAt:  collectedAt,
				SortOrder:    f.SortOrder,
			})
		}
		for _, f := range docxDisplayFindings(vos) {
			if f == nil {
				continue
			}
			adviceParts := []string{}
			if strings.TrimSpace(f.Impact) != "" {
				adviceParts = append(adviceParts, "影响："+strings.TrimSpace(f.Impact))
			}
			if strings.TrimSpace(f.Suggestion) != "" {
				adviceParts = append(adviceParts, "建议："+strings.TrimSpace(f.Suggestion))
			}
			if strings.TrimSpace(f.Verify) != "" {
				adviceParts = append(adviceParts, "验证："+strings.TrimSpace(f.Verify))
			}
			issueKey := ""
			if report != nil {
				issueKey = HostInspectionIssueIdentity(report.HostID, f.CheckKey, f.ResourceKey)
			}
			candidates = append(candidates, candidate{
				host:     host,
				severity: inspectionSeverityText(f.Severity),
				weight:   findingSeverityWeight(f.Severity),
				order:    f.SortOrder,
				title:    f.Title,
				object:   firstNonEmptyString(f.ResourceKey, inspectionCategoryText(f.Category)),
				current:  firstNonEmptyString(f.CurrentValue, "—"),
				thresh:   readableInspectionThreshold(f.Threshold),
				advice:   firstNonEmptyString(strings.Join(adviceParts, "\n"), "—"),
				followup: issueFollowupStatusText(issueByKey[issueKey]),
			})
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].weight != candidates[j].weight {
			return candidates[i].weight > candidates[j].weight
		}
		if candidates[i].order != candidates[j].order {
			return candidates[i].order < candidates[j].order
		}
		return candidates[i].host < candidates[j].host
	})
	table := docxrender.InspectionAppendix{
		Title:   "优先处置清单",
		Headers: []string{"编号", "主机", "级别", "检查项目", "检测值 / 判定标准", "影响与修复建议", "闭环状态"},
	}
	limit := minInt(len(candidates), exportPriorityLimit)
	for i := 0; i < limit; i++ {
		c := candidates[i]
		valLine := c.current
		if c.thresh != "" && c.thresh != "—" {
			valLine += "\n标准：" + c.thresh
		}
		table.Rows = append(table.Rows, []string{
			fmt.Sprintf("%02d", i+1),
			c.host,
			c.severity,
			c.title,
			valLine,
			c.advice,
			c.followup,
		})
	}
	return table
}

func buildSinglePriorityTable(hostID uint, findings []*HostInspectionFindingVO, issueByKey map[string]*HostInspectionIssue) docxrender.InspectionAppendix {
	table := docxrender.InspectionAppendix{
		Title:   "重点风险与处置建议",
		Headers: []string{"编号", "级别", "检查项目", "检测值 / 判定标准", "影响与修复建议", "闭环状态"},
	}
	display := docxDisplayFindings(findings)
	sort.SliceStable(display, func(i, j int) bool {
		return findingSeverityWeight(display[i].Severity) > findingSeverityWeight(display[j].Severity)
	})
	idx := 0
	for _, f := range display {
		if f == nil || f.Status != HostInspectionFindingStatusFailed {
			continue
		}
		idx++
		adviceParts := []string{}
		if strings.TrimSpace(f.Impact) != "" {
			adviceParts = append(adviceParts, "影响："+strings.TrimSpace(f.Impact))
		}
		if strings.TrimSpace(f.Suggestion) != "" {
			adviceParts = append(adviceParts, "建议："+strings.TrimSpace(f.Suggestion))
		}
		if strings.TrimSpace(f.Verify) != "" {
			adviceParts = append(adviceParts, "验证："+strings.TrimSpace(f.Verify))
		}
		valLine := firstNonEmptyString(f.CurrentValue, "—")
		if thresh := readableInspectionThreshold(f.Threshold); thresh != "" && thresh != "—" {
			valLine += "\n标准：" + thresh
		}
		issue := issueByKey[HostInspectionIssueIdentity(hostID, f.CheckKey, f.ResourceKey)]
		table.Rows = append(table.Rows, []string{
			fmt.Sprintf("%02d", idx),
			inspectionSeverityText(f.Severity),
			f.Title,
			valLine,
			firstNonEmptyString(strings.Join(adviceParts, "\n"), "—"),
			issueFollowupStatusText(issue),
		})
	}
	return table
}

func issueFollowupStatusText(issue *HostInspectionIssue) string {
	if issue == nil {
		return "待处理"
	}
	days := int(time.Since(issue.FirstSeenAt).Hours() / 24)
	duration := ""
	if !issue.FirstSeenAt.IsZero() && days >= 1 {
		duration = fmt.Sprintf(" · 持续 %d 天", days)
	}
	switch issue.Status {
	case "acknowledged":
		if strings.TrimSpace(issue.AssigneeName) != "" {
			return "已认领（" + issue.AssigneeName + "）" + duration
		}
		return "已认领" + duration
	case "ignored":
		return "已忽略"
	case "resolved":
		return "已恢复"
	default:
		return "待处理" + duration
	}
}

func buildBatchFailedTable(items []*HostInspectionFailedItemVO, skippedCount int) docxrender.InspectionAppendix {
	table := docxrender.InspectionAppendix{
		Title:   "执行失败与未完成主机清单",
		Headers: []string{"主机", "执行状态", "失败 / 跳过原因"},
	}
	for _, item := range items {
		if item == nil {
			continue
		}
		host := formatReportHostLabel(item.HostName, item.HostIP)
		table.Rows = append(table.Rows, []string{host, inspectionStatusText(item.Status), firstNonEmptyString(item.ErrorMessage, "未生成巡检结果")})
	}
	if skippedCount > 0 {
		table.Rows = append(table.Rows, []string{fmt.Sprintf("未纳入主机（%d 台）", skippedCount), "已跳过", "因权限不足、重复或超过批次上限未纳入本批次执行"})
	}
	return table
}

func buildBatchResourceTable(items []*HostInspectionBatchItemVO, reportByID map[uint]*HostInspectionReport) (docxrender.InspectionAppendix, []docxrender.ReportResourceBar) {
	table := docxrender.InspectionAppendix{
		Title:   "主机资源与容量水位全景",
		Headers: []string{"主机", "分组 / 系统", "硬件规格", "CPU（当前/峰值）", "内存（当前/峰值）", "最大磁盘/挂载点", "Load1 / IO 峰值", "运行时长"},
	}
	type barRank struct {
		maxPct float64
		bar    docxrender.ReportResourceBar
	}
	ranked := make([]barRank, 0, len(items))
	for _, item := range items {
		if item == nil || item.ReportID == 0 {
			continue
		}
		report := reportByID[item.ReportID]
		if report == nil {
			continue
		}
		resMap, _ := decodeInspectionJSON(report.ResourceSummaryJSON).(map[string]any)
		metMap, _ := decodeInspectionJSON(report.MetricSummaryJSON).(map[string]any)
		diskList := docxObjectRows(decodeInspectionJSON(report.DiskSummaryJSON))

		host := formatReportHostLabel(item.HostName, item.HostIP)
		groupOS := firstNonEmptyString(report.HostGroupNameSnapshot, "未分组")
		if item.OS != "" && item.OS != "—" {
			groupOS += "\n" + item.OS
		}
		spec := formatHostSpec(resMap)
		cpuNow, cpuHas := optionalFloatFromMap(resMap, "cpuUsage")
		cpuPeak, cpuPeakHas := optionalFloatFromMap(metMap, "cpuMax")
		memNow, memHas := optionalFloatFromMap(resMap, "memoryUsage")
		memPeak, memPeakHas := optionalFloatFromMap(metMap, "memoryMax")
		diskNow, diskHas := optionalFloatFromMap(resMap, "diskUsage")
		topMount, topMountPct, topMountHas := maxLocalMountUsage(diskList)
		diskDisplayVal := diskNow
		if topMountHas && topMountPct > diskDisplayVal {
			diskDisplayVal = topMountPct
		}
		diskText := formatCurrentPeak(diskNow, diskHas, 0, false)
		if topMountHas {
			diskText = fmt.Sprintf("%.1f%% (%s)", topMountPct, topMount)
			if diskHas && math.Abs(topMountPct-diskNow) > 0.5 {
				diskText = fmt.Sprintf("整机 %.1f%%\n%s %.1f%%", diskNow, topMount, topMountPct)
			}
		}

		loadIO := formatLoadAndIO(metMap)
		uptime := firstNonEmptyString(mapString(resMap, "uptime"), "—")
		table.Rows = append(table.Rows, []string{
			host,
			groupOS,
			spec,
			formatCurrentPeak(cpuNow, cpuHas, cpuPeak, cpuPeakHas),
			formatCurrentPeak(memNow, memHas, memPeak, memPeakHas),
			diskText,
			loadIO,
			uptime,
		})

		cpuBar := maxFloat(cpuNow, cpuPeak)
		memBar := maxFloat(memNow, memPeak)
		peakScore := maxFloat(cpuBar, maxFloat(memBar, diskDisplayVal))
		ranked = append(ranked, barRank{
			maxPct: peakScore,
			bar: docxrender.ReportResourceBar{
				Host:   firstNonEmptyString(item.HostIP, item.HostName),
				CPU:    clampPct(cpuBar),
				Memory: clampPct(memBar),
				Disk:   clampPct(diskDisplayVal),
			},
		})
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		return ranked[i].maxPct > ranked[j].maxPct
	})
	bars := make([]docxrender.ReportResourceBar, 0, minInt(5, len(ranked)))
	for i := 0; i < len(ranked) && i < 5; i++ {
		bars = append(bars, ranked[i].bar)
	}
	return table, bars
}

func buildSingleResourceTable(items []*HostInspectionResourceItemVO, metricSummary any, snapshot *HostInspectionTemplateSnapshot) (docxrender.InspectionAppendix, []docxrender.ReportBarItem) {
	metMap, _ := metricSummary.(map[string]any)
	table := docxrender.InspectionAppendix{
		Title:   "核心资源与周期峰值水位",
		Headers: []string{"资源指标", "当前值", "周期峰值", "判定阈值", "状态"},
	}
	bars := make([]docxrender.ReportBarItem, 0, 4)
	peakKeys := map[string]string{
		"cpuUsage":    "cpuMax",
		"memoryUsage": "memoryMax",
		"diskUsage":   "diskMax",
		"load1":       "load1Max",
		"inodeUsage":  "inodeUsageMax",
	}
	for _, item := range items {
		if item == nil {
			continue
		}
		current := docxMetricValue(item.Value, item.Unit)
		peak := "—"
		if pk := peakKeys[item.Key]; pk != "" {
			if val, ok := optionalFloatFromMap(metMap, pk); ok {
				if item.Unit == "%" {
					peak = fmt.Sprintf("%.2f%%", val)
				} else {
					peak = fmt.Sprintf("%.2f", val)
				}
			}
		}
		table.Rows = append(table.Rows, []string{
			item.Name,
			current,
			peak,
			firstNonEmptyString(readableInspectionThreshold(item.Threshold), "—"),
			singleResourceItemStatusText(item, snapshot),
		})
		if item.Unit == "%" {
			val := floatFromAny(item.Value)
			color := "#2563EB"
			if val >= 90 {
				color = "#DC2626"
			} else if val >= 75 {
				color = "#D97706"
			}
			bars = append(bars, docxrender.ReportBarItem{
				Label:   item.Name,
				Value:   clampPct(val),
				Display: fmt.Sprintf("%.1f%%", val),
				Color:   color,
			})
		}
	}
	_ = snapshot
	return table, bars
}

func buildBatchMonitoringCoverageTable(summary HostInspectionMonitoringSummary) (docxrender.InspectionAppendix, string) {
	type srcAgg struct {
		name    string
		total   int
		enabled int
		passed  int
		failed  int
		skipped int
		covered int64
		period  int64
		alerts  int
		gaps    int
	}
	order := []string{"host", "availability", "application_logs"}
	defaultNames := map[string]string{
		"host":             "主机告警规则",
		"availability":     "可用性监控",
		"application_logs": "应用日志监控",
	}
	aggMap := map[string]*srcAgg{}
	for _, item := range summary.Items {
		src := firstNonEmptyString(item.Source, "host")
		agg := aggMap[src]
		if agg == nil {
			agg = &srcAgg{name: firstNonEmptyString(item.SourceName, defaultNames[src], src)}
			aggMap[src] = agg
			if src != "host" && src != "availability" && src != "application_logs" {
				order = append(order, src)
			}
		}
		agg.total++
		if item.RuleState == "enabled" {
			agg.enabled++
		}
		switch inspectionMonitorCheckStatus(item) {
		case HostInspectionCheckPassed:
			agg.passed++
		case HostInspectionCheckFailed:
			agg.failed++
		case HostInspectionCheckSkipped:
			agg.skipped++
		}
		agg.covered += item.CoveredSeconds
		agg.period += item.CoveredSeconds + item.MissingSeconds
		agg.alerts += item.AlertCount
		if len(item.Missing) > 0 {
			agg.gaps++
		}
	}
	table := docxrender.InspectionAppendix{
		Title:   "监控规则覆盖摘要",
		Headers: []string{"监控来源", "规则数", "启用数", "正常", "异常", "数据不足", "覆盖率", "告警次数"},
	}
	totalGaps := 0
	for _, key := range order {
		agg := aggMap[key]
		if agg == nil {
			continue
		}
		totalGaps += agg.gaps
		cov := "—"
		if agg.period > 0 {
			cov = fmt.Sprintf("%.1f%%", float64(agg.covered)*100/float64(agg.period))
		}
		table.Rows = append(table.Rows, []string{
			agg.name,
			fmt.Sprint(agg.total),
			fmt.Sprint(agg.enabled),
			fmt.Sprint(agg.passed),
			fmt.Sprint(agg.failed),
			fmt.Sprint(agg.skipped),
			cov,
			fmt.Sprint(agg.alerts),
		})
	}
	note := ""
	if totalGaps > 0 {
		note = fmt.Sprintf("注：共有 %d 条次规则在统计周期内存在采集或启用空白区间，详情可在单机报告中追溯。", totalGaps)
	}
	return table, note
}

func buildBatchDataCredibilityTable(rows []*HostInspectionBatchDataSourceSummaryVO, reportByID map[uint]*HostInspectionReport) (docxrender.InspectionAppendix, string) {
	table := docxrender.InspectionAppendix{
		Title:   "数据来源完整性与可信度",
		Headers: []string{"状态", "主机数", "说明"},
		Rows:    docxBatchDataSourceRows(rows),
	}
	hostGaps, invGaps, promGaps := 0, 0, 0
	for _, report := range reportByID {
		if report == nil {
			continue
		}
		freshness, _ := decodeInspectionJSON(report.DataFreshnessJSON).(map[string]any)
		if freshness == nil {
			continue
		}
		if sub, ok := freshness["hostSnapshot"].(map[string]any); ok {
			if st := mapString(sub, "status"); st != "" && st != "ok" {
				hostGaps++
			}
		}
		if sub, ok := freshness["inventory"].(map[string]any); ok {
			if st := mapString(sub, "status"); st != "" && st != "ok" {
				invGaps++
			}
		}
		if sub, ok := freshness["prometheus"].(map[string]any); ok {
			if st := mapString(sub, "status"); st != "" && st != "ok" {
				promGaps++
			}
		}
	}
	gaps := []string{}
	if hostGaps > 0 {
		gaps = append(gaps, fmt.Sprintf("主机基础快照缺失/过期 %d 台", hostGaps))
	}
	if invGaps > 0 {
		gaps = append(gaps, fmt.Sprintf("Agent 库存缺失/过期 %d 台", invGaps))
	}
	if promGaps > 0 {
		gaps = append(gaps, fmt.Sprintf("Prometheus 趋势指标不可用 %d 台", promGaps))
	}
	note := "所有受检主机数据来源完整，报告评估结论具备高可信度。"
	if len(gaps) > 0 {
		note = "数据源缺口提示：" + strings.Join(gaps, "；") + "。"
	}
	return table, note
}

func buildBatchTaskMetaTable(batchVO *HostInspectionBatchVO, rawBatch *HostInspectionBatch, triggerText, generatedAt, durationText string) docxrender.InspectionAppendix {
	version := max(1, batchVO.TemplateVersion)
	rows := [][]string{
		{"批次编号", batchVO.BatchNo, "触发方式", triggerText},
		{"巡检时间", generatedAt, "执行耗时", firstNonEmptyString(durationText, "—")},
		{"统计周期", reportHistoryPeriod(batchVO.AlertHistory), "采集模式", firstNonEmptyString(batchVO.CollectMode, "quick")},
		{"巡检模板", fmt.Sprintf("%s（v%d）", firstNonEmptyString(batchVO.TemplateName, "标准巡检"), version), "发起人", firstNonEmptyString(batchVO.OperatorName, "—")},
	}
	if len(batchVO.SiteGatewayNames) > 0 {
		rows = append(rows, []string{"站点网关", strings.Join(batchVO.SiteGatewayNames, "、"), "受检主机数", fmt.Sprintf("%d 台", batchVO.TotalHosts)})
	}
	return docxrender.InspectionAppendix{
		Title:   "巡检任务口径",
		Headers: []string{"项目", "内容", "项目", "内容"},
		Rows:    rows,
	}
}

func buildCustomerSingleConclusion(detail *HostInspectionReportDetailVO) docxrender.ReportCallout {
	r := detail.Report
	c := detail.Coverage
	passRate := "—"
	if c != nil && c.Applicable > 0 {
		passRate = fmt.Sprintf("%.1f%%", float64(c.Passed)*100/float64(c.Applicable))
	}
	tone := "success"
	title := "主机运行健康 · 未发现异常风险"
	switch {
	case r.CriticalCount > 0 || detail.AlertHistory.Firing > 0 || r.Status == HostInspectionStatusFailed || r.Status == HostInspectionStatusTimeout:
		tone = "danger"
		title = fmt.Sprintf("存在严重异常或告警中（风险等级：%s）· 请优先处理", inspectionRiskText(r.RiskLevel))
	case r.HighCount > 0 || r.WarningCount > 0 || r.Status == HostInspectionStatusPartialFailed || (c != nil && c.Skipped > 0):
		tone = "warning"
		title = fmt.Sprintf("存在关注风险或未完整评估项（风险等级：%s）", inspectionRiskText(r.RiskLevel))
	}
	parts := []string{
		fmt.Sprintf("主机 %s（%s）本次共完成 %d 项检查（通过率 %s），发现 %d 项风险（严重 %d、高危 %d、预警 %d）。",
			firstNonEmptyString(r.HostName, r.HostIP), firstNonEmptyString(r.HostIP, "—"),
			valueOrZeroInt(c, func(v *HostInspectionCoverage) int { return v.Applicable }), passRate,
			r.CriticalCount+r.HighCount+r.WarningCount, r.CriticalCount, r.HighCount, r.WarningCount),
	}
	if detail.AlertHistory.Total > 0 {
		parts = append(parts, fmt.Sprintf("周期内触发告警 %d 次（告警中 %d 次）。", detail.AlertHistory.Total, detail.AlertHistory.Firing))
	}
	if conf := docxDataConfidence(detail.DataFreshness); conf != "-" && conf != "" {
		parts = append(parts, "数据可信度："+conf+"。")
	}
	if note := buildSingleLifecycleAndCapacityNote(detail); note != "" {
		parts = append(parts, note)
	}
	return docxrender.ReportCallout{Tone: tone, Title: title, Body: strings.Join(parts, "")}
}

func buildSingleKPICards(detail *HostInspectionReportDetailVO) []docxrender.ReportKPICard {
	r := detail.Report
	c := detail.Coverage
	applicable, passed, failed, skipped := 0, 0, 0, 0
	if c != nil {
		applicable, passed, failed, skipped = c.Applicable, c.Passed, c.Failed, c.Skipped
	}
	passRate := "—"
	passTone := "neutral"
	if applicable > 0 {
		pct := float64(passed) * 100 / float64(applicable)
		passRate = fmt.Sprintf("%.1f%%", pct)
		if pct >= 95 && failed == 0 {
			passTone = "success"
		} else if pct >= 80 {
			passTone = "warning"
		} else {
			passTone = "danger"
		}
	}
	riskTone := "success"
	if r.CriticalCount > 0 || r.HighCount > 0 {
		riskTone = "danger"
	} else if r.WarningCount > 0 {
		riskTone = "warning"
	}
	confLabel := "待核实"
	confTone := "warning"
	if freshness, ok := detail.DataFreshness.(map[string]any); ok {
		lvl := mapString(freshness, "confidenceLevel")
		confLabel = confidenceLevelText(lvl)
		if lvl == "high" {
			confTone = "success"
		} else if lvl == "low" || lvl == "unknown" {
			confTone = "danger"
		}
	}
	alertTone := "success"
	if detail.AlertHistory.Firing > 0 {
		alertTone = "danger"
	} else if detail.AlertHistory.Total > 0 {
		alertTone = "warning"
	}
	return []docxrender.ReportKPICard{
		{Label: "检查通过率", Value: passRate, Subtext: fmt.Sprintf("正常 %d / 适用 %d 项", passed, applicable), Tone: passTone},
		{Label: "风险异常项", Value: fmt.Sprintf("%d 项", r.CriticalCount+r.HighCount+r.WarningCount), Subtext: fmt.Sprintf("严重 %d · 高危 %d · 预警 %d", r.CriticalCount, r.HighCount, r.WarningCount), Tone: riskTone},
		{Label: "数据可信度", Value: confLabel, Subtext: fmt.Sprintf("数据不足 %d 项", skipped), Tone: confTone},
		{Label: "周期告警次数", Value: fmt.Sprintf("%d 次", detail.AlertHistory.Total), Subtext: fmt.Sprintf("告警中 %d · 已恢复 %d", detail.AlertHistory.Firing, detail.AlertHistory.Recovered+detail.AlertHistory.Closed), Tone: alertTone},
	}
}

func buildSingleCheckSegments(c *HostInspectionCoverage) []docxrender.ReportChartSegment {
	if c == nil {
		return nil
	}
	return []docxrender.ReportChartSegment{
		{Label: "正常", Value: c.Passed, Color: "#16A34A"},
		{Label: "异常", Value: c.Failed, Color: "#DC2626"},
		{Label: "数据不足", Value: c.Skipped, Color: "#D97706"},
	}
}

func formatHostSpec(res map[string]any) string {
	cores, coresOk := optionalFloatFromMap(res, "cpuCores")
	mem, memOk := optionalFloatFromMap(res, "memoryTotal")
	disk, diskOk := optionalFloatFromMap(res, "diskTotal")
	parts := []string{}
	if coresOk && cores > 0 {
		parts = append(parts, fmt.Sprintf("%.0fC", cores))
	}
	if memOk && mem > 0 {
		parts = append(parts, inspectionBasicBytes(mem))
	}
	if diskOk && disk > 0 {
		parts = append(parts, inspectionBasicBytes(disk))
	}
	if len(parts) == 0 {
		return "—"
	}
	return strings.Join(parts, " / ")
}

func formatCurrentPeak(current float64, hasCurrent bool, peak float64, hasPeak bool) string {
	switch {
	case hasCurrent && hasPeak:
		return fmt.Sprintf("%.1f%% / %.1f%%", current, peak)
	case hasCurrent:
		return fmt.Sprintf("%.1f%% / —", current)
	case hasPeak:
		return fmt.Sprintf("— / %.1f%%", peak)
	default:
		return "—"
	}
}

func maxLocalMountUsage(disks []map[string]any) (string, float64, bool) {
	bestMount := ""
	bestPct := -1.0
	for _, d := range disks {
		if d == nil {
			continue
		}
		if st, _ := d["storageType"].(string); st == "network" {
			continue
		}
		if shared, _ := d["summaryMountPoint"].(string); shared != "" {
			continue
		}
		if isPseudoMountPoint(mapString(d, "mountPoint"), mapString(d, "fstype")) {
			continue
		}
		pct, ok := optionalFloatFromMap(d, "usage")
		if !ok {
			continue
		}
		if bestPct < 0 || pct > bestPct {
			bestPct = pct
			bestMount = firstNonEmptyString(mapString(d, "mountPoint"), mapString(d, "device"), "/")
		}
	}
	return bestMount, bestPct, bestPct >= 0
}

func formatLoadAndIO(met map[string]any) string {
	load1, hasLoad := optionalFloatFromMap(met, "load1Max")
	busy, hasBusy := optionalFloatFromMap(met, "diskBusyRatioMax")
	parts := []string{}
	if hasLoad {
		parts = append(parts, fmt.Sprintf("Load %.2f", load1))
	}
	if hasBusy {
		parts = append(parts, fmt.Sprintf("IO %.1f%%", busy))
	}
	if len(parts) == 0 {
		return "—"
	}
	return strings.Join(parts, " / ")
}

func optionalFloatFromMap(m map[string]any, key string) (float64, bool) {
	if m == nil {
		return 0, false
	}
	raw, exists := m[key]
	if !exists || raw == nil {
		return 0, false
	}
	switch v := raw.(type) {
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case json.Number:
		f, err := v.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

func formatExportDurationMS(ms int64) string {
	if ms <= 0 {
		return "—"
	}
	sec := ms / 1000
	if sec < 60 {
		return fmt.Sprintf("%d 秒", max(1, int(sec)))
	}
	return reportAlertDuration(&sec)
}

func inspectionTriggerTypeText(batch *HostInspectionBatch) string {
	if batch != nil && batch.TriggerType == HostInspectionTriggerTypeSchedule {
		return "定时巡检"
	}
	return "手动触发"
}

func valueOrZeroInt[T any](ptr *T, fn func(*T) int) int {
	if ptr == nil {
		return 0
	}
	return fn(ptr)
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

func clampPct(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func buildBatchSplitExceptionTables(exceptions []HostInspectionBatchExceptionVO) (docxrender.InspectionAppendix, docxrender.InspectionAppendix) {
	riskTable := docxrender.InspectionAppendix{
		Title:   "异常明细",
		Headers: []string{"主机", "检查项目", "监控对象", "检测值", "判定标准", "状态"},
	}
	gapTable := docxrender.InspectionAppendix{
		Title:   "数据不足与待核实明细",
		Headers: []string{"主机", "检查项目", "影响范围", "缺失/跳过原因", "核查建议", "状态"},
	}
	type gapGroup struct {
		host  string
		items []HostInspectionBatchExceptionVO
	}
	gapOrder := []string{}
	gapByHost := map[string]*gapGroup{}
	for _, ex := range exceptions {
		if ex.Status != HostInspectionCheckSkipped {
			riskTable.Rows = append(riskTable.Rows, []string{
				firstNonEmptyString(ex.HostIP, ex.HostName, "—"),
				ex.Title,
				ex.MonitorObject,
				firstNonEmptyString(ex.CurrentValue, humanizeInspectionError(ex.Reason), "—"),
				readableInspectionThreshold(ex.Threshold),
				inspectionBatchExceptionStatus(ex.Status),
			})
			continue
		}
		host := firstNonEmptyString(ex.HostIP, ex.HostName, "—")
		grp := gapByHost[host]
		if grp == nil {
			grp = &gapGroup{host: host}
			gapByHost[host] = grp
			gapOrder = append(gapOrder, host)
		}
		grp.items = append(grp.items, ex)
	}
	for _, host := range gapOrder {
		grp := gapByHost[host]
		if len(grp.items) <= 3 {
			for _, ex := range grp.items {
				gapTable.Rows = append(gapTable.Rows, []string{
					host,
					ex.Title,
					ex.MonitorObject,
					firstNonEmptyString(ex.CurrentValue, humanizeInspectionError(ex.Reason), "—"),
					readableInspectionThreshold(ex.Threshold),
					"数据不足",
				})
			}
			continue
		}
		titles := make([]string, 0, minInt(4, len(grp.items)))
		reason := ""
		for _, ex := range grp.items {
			if len(titles) < 4 {
				titles = append(titles, ex.Title)
			}
			r := firstNonEmptyString(humanizeInspectionError(ex.Reason), humanizeInspectionError(ex.CurrentValue))
			if reason == "" && r != "" && r != "—" {
				reason = r
			}
		}
		scope := strings.Join(titles, "、")
		if len(grp.items) > 4 {
			scope += fmt.Sprintf(" 等 %d 项", len(grp.items))
		}
		gapTable.Rows = append(gapTable.Rows, []string{
			host,
			fmt.Sprintf("采集不完整（共 %d 项未判定）", len(grp.items)),
			scope,
			firstNonEmptyString(reason, "部分库存、Agent 或监控指标采样缺失"),
			"优先恢复 Agent 注册/心跳与指标采集后重新巡检",
			"数据不足",
		})
	}
	return riskTable, gapTable
}

func singleResourceItemStatusText(item *HostInspectionResourceItemVO, snapshot *HostInspectionTemplateSnapshot) string {
	base := resourceStatusText(item.Status)
	if base != "正常" || item == nil || item.Unit != "%" {
		return base
	}
	val := floatFromAny(item.Value)
	warn := 75.0
	if snapshot != nil {
		switch item.Key {
		case "cpuUsage":
			warn = snapshot.Thresholds.CPUWarning
		case "memoryUsage":
			warn = snapshot.Thresholds.MemoryWarning
		case "diskUsage":
			warn = snapshot.Thresholds.DiskWarning
		case "inodeUsage":
			warn = snapshot.Thresholds.InodeWarning
		}
	} else {
		switch item.Key {
		case "diskUsage":
			warn = 80
		case "inodeUsage":
			warn = 85
		}
	}
	if warn > 0 && val >= warn {
		return "关注"
	}
	return base
}

func buildLifecycleAndCapacityNote(reports []*HostInspectionReport) string {
	if len(reports) == 0 {
		return ""
	}
	eolHosts := 0
	eolLabels := map[string]struct{}{}
	longUptimeHosts := 0
	maxUptimeDays := 0
	highWaterHosts := make([]string, 0)
	highWaterSeen := map[string]struct{}{}

	for _, r := range reports {
		if r == nil {
			continue
		}
		var frozen struct {
			Host map[string]any `json:"host"`
		}
		_ = json.Unmarshal([]byte(r.SnapshotJSON), &frozen)
		osText := strings.TrimSpace(mapString(frozen.Host, "os"))
		if label := detectEOLOperatingSystem(osText); label != "" {
			eolHosts++
			eolLabels[label] = struct{}{}
		}
		resMap, _ := decodeInspectionJSON(r.ResourceSummaryJSON).(map[string]any)
		if days, ok := parseUptimeDays(mapString(resMap, "uptime")); ok && days > 365 {
			longUptimeHosts++
			if days > maxUptimeDays {
				maxUptimeDays = days
			}
		}
		mem, memOk := optionalFloatFromMap(resMap, "memoryUsage")
		cpu, cpuOk := optionalFloatFromMap(resMap, "cpuUsage")
		disk, diskOk := optionalFloatFromMap(resMap, "diskUsage")
		diskList := docxObjectRows(decodeInspectionJSON(r.DiskSummaryJSON))
		_, topMountPct, topMountOk := maxLocalMountUsage(diskList)
		if (cpuOk && cpu >= 80) || (memOk && mem >= 75) || (diskOk && disk >= 80) || (topMountOk && topMountPct >= 80) {
			host := firstNonEmptyString(r.HostIPSnapshot, r.HostNameSnapshot)
			if host != "" {
				if _, exists := highWaterSeen[host]; !exists {
					highWaterSeen[host] = struct{}{}
					highWaterHosts = append(highWaterHosts, host)
				}
			}
		}
	}

	notes := []string{}
	if eolHosts > 0 {
		labels := make([]string, 0, len(eolLabels))
		for l := range eolLabels {
			labels = append(labels, l)
		}
		sort.Strings(labels)
		notes = append(notes, fmt.Sprintf("%d 台主机运行已停止官方维护的操作系统（%s）", eolHosts, strings.Join(labels, " / ")))
	}
	if longUptimeHosts > 0 {
		notes = append(notes, fmt.Sprintf("%d 台主机连续运行时长超过 365 天（最长 %d 天未重启）", longUptimeHosts, maxUptimeDays))
	}
	if len(highWaterHosts) > 0 {
		preview := strings.Join(highWaterHosts[:minInt(3, len(highWaterHosts))], "、")
		if len(highWaterHosts) > 3 {
			preview += fmt.Sprintf(" 等 %d 台主机", len(highWaterHosts))
		}
		notes = append(notes, fmt.Sprintf("%s 存在内存 ≥75%% 或磁盘 ≥80%% 高水位情况", preview))
	}
	if len(notes) == 0 {
		return ""
	}
	return "运行稳定性与容量提示：" + strings.Join(notes, "；") + "，建议统筹纳入系统升级、窗口期重启及容量治理计划。"
}

func buildSingleLifecycleAndCapacityNote(detail *HostInspectionReportDetailVO) string {
	if detail == nil || detail.Report == nil {
		return ""
	}
	osText := ""
	uptime := ""
	for _, item := range detail.BasicInformation {
		if item == nil {
			continue
		}
		if item.Key == "os" {
			osText = strings.TrimSpace(fmt.Sprint(item.Value))
		} else if item.Key == "uptime" {
			uptime = strings.TrimSpace(fmt.Sprint(item.Value))
		}
	}
	resMap, _ := detail.ResourceSummary.(map[string]any)
	if uptime == "" || uptime == "—" {
		uptime = mapString(resMap, "uptime")
	}
	notes := []string{}
	if label := detectEOLOperatingSystem(osText); label != "" {
		notes = append(notes, fmt.Sprintf("操作系统 %s 已停止官方维护", label))
	}
	if days, ok := parseUptimeDays(uptime); ok && days > 365 {
		notes = append(notes, fmt.Sprintf("主机已连续运行 %d 天未重启", days))
	}
	mem, memOk := optionalFloatFromMap(resMap, "memoryUsage")
	cpu, cpuOk := optionalFloatFromMap(resMap, "cpuUsage")
	disk, diskOk := optionalFloatFromMap(resMap, "diskUsage")
	_, topMountPct, topMountOk := maxLocalMountUsage(docxObjectRows(detail.DiskItems))
	if (cpuOk && cpu >= 80) || (memOk && mem >= 75) || (diskOk && disk >= 80) || (topMountOk && topMountPct >= 80) {
		notes = append(notes, "存在资源高水位（内存 ≥75% 或磁盘 ≥80%）")
	}
	if len(notes) == 0 {
		return ""
	}
	return "运行稳定性与容量提示：" + strings.Join(notes, "；") + "，建议统筹纳入维护与容量治理计划。"
}

func detectEOLOperatingSystem(osText string) string {
	lower := strings.ToLower(strings.TrimSpace(osText))
	if lower == "" {
		return ""
	}
	switch {
	case strings.Contains(lower, "centos") && strings.Contains(lower, " 7"):
		return "CentOS 7"
	case strings.Contains(lower, "centos") && strings.Contains(lower, " 6"):
		return "CentOS 6"
	case strings.Contains(lower, "ubuntu") && strings.Contains(lower, "18.04"):
		return "Ubuntu 18.04"
	case strings.Contains(lower, "ubuntu") && strings.Contains(lower, "16.04"):
		return "Ubuntu 16.04"
	case strings.Contains(lower, "windows server 2008"):
		return "Windows Server 2008"
	case strings.Contains(lower, "windows server 2012"):
		return "Windows Server 2012"
	default:
		return ""
	}
}

func parseUptimeDays(uptime string) (int, bool) {
	u := strings.ToLower(strings.TrimSpace(uptime))
	if u == "" || u == "—" {
		return 0, false
	}
	for _, sep := range []string{"d", "天"} {
		if idx := strings.Index(u, sep); idx > 0 {
			numStr := strings.TrimSpace(u[:idx])
			if n, err := strconv.Atoi(numStr); err == nil {
				return n, true
			}
		}
	}
	return 0, false
}
