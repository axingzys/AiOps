package asset

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

const (
	batchSummaryPriorityLimit        = 20
	batchSummaryCommonIssueLimit     = 10
	batchSummaryMainIssueLimit       = 3
	batchSummaryCategoryExampleLimit = 3
	batchSummaryHostExampleLimit     = 5
	batchSummaryPerHostPriorityLimit = 5
	batchSummaryPerKeyPriorityLimit  = 5
)

type batchSummaryIssueGroup struct {
	key          string
	checkKey     string
	category     string
	title        string
	severity     string
	suggestion   string
	findingCount int
	hosts        map[uint]string
}

type batchSummaryCategoryGroup struct {
	category string
	name     string
	counts   inspectionFindingCounts
	hosts    map[uint]struct{}
	examples []string
}

func (uc *HostInspectionUseCase) BuildBatchSummary(ctx context.Context, batchID uint) (*HostInspectionBatchSummaryVO, error) {
	batch, err := uc.repo.GetBatchByID(ctx, batchID)
	if err != nil {
		return nil, err
	}
	items, err := uc.repo.GetBatchItems(ctx, batchID)
	if err != nil {
		return nil, err
	}
	reportIDs := collectBatchReportIDs(items)
	reports, err := uc.repo.GetReportsByIDs(ctx, reportIDs)
	if err != nil {
		return nil, err
	}
	findings, err := uc.repo.GetFindingsByReportIDs(ctx, reportIDs)
	if err != nil {
		return nil, err
	}

	reportByID := make(map[uint]*HostInspectionReport, len(reports))
	for _, report := range reports {
		if report != nil {
			reportByID[report.ID] = report
		}
	}
	findingsByReportID := make(map[uint][]*HostInspectionFinding)
	for _, finding := range findings {
		if finding != nil {
			findingsByReportID[finding.ReportID] = append(findingsByReportID[finding.ReportID], finding)
		}
	}
	for reportID := range findingsByReportID {
		sortFindingsForExport(findingsByReportID[reportID])
	}

	summary := &HostInspectionBatchSummaryVO{
		ID:           batch.ID,
		BatchNo:      batch.BatchNo,
		BatchName:    batch.BatchName,
		CollectMode:  batch.CollectMode,
		MetricWindow: batch.MetricWindow,
		Status:       batch.Status,
		OperatorName: batch.OperatorName,
		StartedAt:    formatTimePtr(batch.StartedAt),
		FinishedAt:   formatTimePtr(batch.FinishedAt),
		DurationMS:   batch.DurationMS,
		TotalHosts:   batch.TotalHosts,
		SkippedHosts: batch.SkippedCount,
		Hosts:        make([]*HostInspectionHostSummaryVO, 0, len(items)),
	}
	if summary.TotalHosts <= 0 {
		summary.TotalHosts = len(items)
	}

	priorityCandidates := make([]*HostInspectionPriorityFindingVO, 0)
	commonGroups := make(map[string]*batchSummaryIssueGroup)
	categoryGroups := make(map[string]*batchSummaryCategoryGroup)
	completeHostCount := 0
	highestRiskRank := 0

	for _, item := range items {
		if item == nil {
			continue
		}
		report := reportByID[item.ReportID]
		reportFindings := findingsByReportID[item.ReportID]
		hostSummary := buildBatchHostSummary(item, report, reportFindings)
		if report != nil {
			hostSummary.Coverage = DecodeHostInspectionCoverage(report)
			hostSummary.AlertHistory = uc.reportAlertHistory(ctx, report)
			hostSummary.MonitoringSummary = uc.reportMonitoringSummary(ctx, report, hostSummary.AlertHistory)
			combinedCoverage := inspectionPeriodCoverage(DecodeHostInspectionChecks(report), hostSummary.MonitoringSummary)
			hostSummary.Coverage = &combinedCoverage
			mergeMonitoringSummary(&summary.MonitoringSummary, hostSummary.MonitoringSummary)
			if hostSummary.Coverage != nil {
				addInspectionCoverage(&summary.Coverage, *hostSummary.Coverage)
			}
			mergeInspectionAlertHistory(&summary.AlertHistory, hostSummary.AlertHistory)
		}
		summary.Hosts = append(summary.Hosts, hostSummary)

		switch item.Status {
		case HostInspectionStatusSuccess:
			if report != nil {
				summary.SuccessHosts++
			}
		case HostInspectionStatusPartialFailed:
			if report != nil {
				summary.PartialHosts++
			}
		case HostInspectionStatusFailed:
			summary.FailedHosts++
		case HostInspectionStatusTimeout:
			summary.TimeoutHosts++
		case HostInspectionStatusCanceled:
			summary.CanceledHosts++
		default:
			summary.UnfinishedHosts++
		}

		if report == nil || !isBatchSummaryResultStatus(item.Status) || report.GeneratedAt == nil {
			if shouldDisplayBatchFailedItem(item.Status) || report == nil {
				summary.FailedItems = append(summary.FailedItems, buildBatchFailedItem(item, report))
			}
			continue
		}

		summary.EvaluatedHostCount++
		if isInspectionReportComplete(report) {
			completeHostCount++
		}

		switch strings.TrimSpace(report.DataSourceStatus) {
		case "partial":
			summary.DataSourcePartialHosts++
		case "missing":
			summary.DataSourceMissingHosts++
		}

		hostHasHighRisk := false
		hasActionableFinding := false
		for _, finding := range reportFindings {
			if !isActionableBatchFinding(finding) {
				continue
			}
			hasActionableFinding = true
			summary.ActionableFindingTotal++
			switch finding.Severity {
			case HostInspectionSeverityCritical:
				summary.CriticalCount++
			case HostInspectionSeverityHigh:
				summary.HighCount++
			case HostInspectionSeverityWarning:
				summary.WarningCount++
			}
			rank := severityRank(finding.Severity)
			if rank > highestRiskRank {
				highestRiskRank = rank
			}
			if finding.Severity == HostInspectionSeverityCritical || finding.Severity == HostInspectionSeverityHigh {
				hostHasHighRisk = true
				priorityCandidates = append(priorityCandidates, buildPriorityFinding(item, report, finding))
			}
			addCommonIssue(commonGroups, item, finding)
			addCategoryIssue(categoryGroups, item, finding)
		}
		if !hasActionableFinding {
			rank := riskLevelRank(report.RiskLevel)
			if rank > highestRiskRank {
				highestRiskRank = rank
			}
		}
		if hostHasHighRisk || (!hasActionableFinding && isHighRiskLevel(report.RiskLevel)) {
			summary.RiskHostCount++
		}
	}

	summary.HighestRiskLevel = riskLevelFromRank(highestRiskRank)
	if highestRiskRank <= 1 && (completeHostCount == 0 || completeHostCount < summary.SuccessHosts+summary.PartialHosts) {
		summary.HighestRiskLevel = "unknown"
	}
	summary.PriorityFindings = limitPriorityFindings(priorityCandidates)
	summary.CommonIssues = buildCommonIssues(commonGroups)
	summary.CategorySummaries = buildCategorySummaries(categoryGroups)
	summary.DataSourceRows = buildBatchDataSourceRows(summary)
	uc.backfillSummarySiteGateways(ctx, summary)
	summary.SiteGatewayNames = collectSummarySiteGatewayNames(summary.Hosts)
	summary.AlertHistory.summarize()
	summary.Conclusion = reportCoverageSummary(&summary.Coverage) + "；" + reportHistorySummary(summary.AlertHistory)
	return summary, nil
}

func (uc *HostInspectionUseCase) backfillSummarySiteGateways(ctx context.Context, summary *HostInspectionBatchSummaryVO) {
	if uc == nil || summary == nil || uc.siteGatewayRepo == nil || uc.hostRepo == nil || len(summary.Hosts) == 0 {
		return
	}
	missing := make([]*Host, 0)
	for _, item := range summary.Hosts {
		if item == nil || item.HostID == 0 || strings.TrimSpace(item.SiteGatewayName) != "" {
			continue
		}
		if host, err := uc.hostRepo.GetByID(ctx, item.HostID); err == nil && host != nil {
			missing = append(missing, host)
		}
	}
	if len(missing) == 0 {
		return
	}
	bindings := resolveHostSiteGatewayBindings(ctx, uc.siteGatewayRepo, missing)
	for _, item := range summary.Hosts {
		if item == nil || strings.TrimSpace(item.SiteGatewayName) != "" {
			continue
		}
		if binding, ok := bindings[item.HostID]; ok {
			item.SiteGatewayID = binding.GatewayID
			item.SiteGatewayName = binding.GatewayName
			item.SiteGatewayRole = binding.Role
		}
	}
}

func collectBatchReportIDs(items []*HostInspectionBatchItem) []uint {
	ids := make([]uint, 0, len(items))
	seen := make(map[uint]struct{}, len(items))
	for _, item := range items {
		if item == nil || item.ReportID == 0 {
			continue
		}
		if _, ok := seen[item.ReportID]; ok {
			continue
		}
		seen[item.ReportID] = struct{}{}
		ids = append(ids, item.ReportID)
	}
	return ids
}

func buildBatchHostSummary(item *HostInspectionBatchItem, report *HostInspectionReport, findings []*HostInspectionFinding) *HostInspectionHostSummaryVO {
	host := &HostInspectionHostSummaryVO{
		HostID:          item.HostID,
		ReportID:        item.ReportID,
		HostName:        item.HostNameSnapshot,
		HostIP:          item.HostIPSnapshot,
		SiteGatewayID:   item.SiteGatewayIDSnapshot,
		SiteGatewayName: item.SiteGatewayNameSnapshot,
		SiteGatewayRole: item.SiteGatewayRoleSnapshot,
		Status:          item.Status,
		ErrorMessage:    item.ErrorMessage,
		MainIssues:      make([]string, 0, batchSummaryMainIssueLimit),
	}
	if report != nil {

		host.RiskLevel = report.RiskLevel
		host.DataSourceStatus = report.DataSourceStatus
	}
	for _, finding := range findings {
		if !isActionableBatchFinding(finding) {
			continue
		}
		switch finding.Severity {
		case HostInspectionSeverityCritical:
			host.CriticalCount++
		case HostInspectionSeverityHigh:
			host.HighCount++
		case HostInspectionSeverityWarning:
			host.WarningCount++
		}
		if len(host.MainIssues) < batchSummaryMainIssueLimit {
			host.MainIssues = append(host.MainIssues, finding.Title)
		}
	}
	return host
}

// A complete report has valid evidence for every applicable check.
func isInspectionReportComplete(report *HostInspectionReport) bool {
	if report == nil || report.GeneratedAt == nil || !isBatchSummaryResultStatus(report.Status) {
		return false
	}
	if strings.TrimSpace(report.CoverageJSON) == "" {
		return true
	}
	coverage := DecodeHostInspectionCoverage(report)
	freshness, _ := decodeInspectionJSON(report.DataFreshnessJSON).(map[string]any)
	return coverage != nil && coverage.Applicable > 0 && coverage.Skipped == 0 &&
		coverage.Evaluated == coverage.Applicable && report.Status == HostInspectionStatusSuccess &&
		report.DataSourceStatus == "ok" && mapString(freshness, "confidenceLevel") == "high"
}

func isBatchSummaryResultStatus(status string) bool {
	return status == HostInspectionStatusSuccess || status == HostInspectionStatusPartialFailed
}

func isActionableBatchFinding(finding *HostInspectionFinding) bool {
	return finding != nil && finding.Status == HostInspectionFindingStatusFailed
}

func shouldDisplayBatchFailedItem(status string) bool {
	switch status {
	case HostInspectionStatusFailed, HostInspectionStatusTimeout, HostInspectionStatusCanceled, HostInspectionStatusPending, HostInspectionStatusRunning:
		return true
	default:
		return false
	}
}

func buildBatchFailedItem(item *HostInspectionBatchItem, report *HostInspectionReport) *HostInspectionFailedItemVO {
	reason := strings.TrimSpace(item.ErrorMessage)
	if reason == "" && report != nil {
		reason = strings.TrimSpace(report.ErrorMessage)
	}
	if reason == "" && report == nil {
		reason = "巡检报告未生成"
	}
	return &HostInspectionFailedItemVO{
		HostID:       item.HostID,
		HostName:     item.HostNameSnapshot,
		HostIP:       item.HostIPSnapshot,
		Status:       item.Status,
		ReportID:     item.ReportID,
		ErrorMessage: reason,
	}
}

func buildPriorityFinding(item *HostInspectionBatchItem, report *HostInspectionReport, finding *HostInspectionFinding) *HostInspectionPriorityFindingVO {
	return &HostInspectionPriorityFindingVO{
		HostID:       item.HostID,
		HostName:     item.HostNameSnapshot,
		HostIP:       item.HostIPSnapshot,
		Severity:     finding.Severity,
		Category:     finding.Category,
		CheckKey:     finding.CheckKey,
		Title:        finding.Title,
		CurrentValue: finding.CurrentValue,
		Threshold:    finding.Threshold,
		Suggestion:   finding.Suggestion,
		SortOrder:    finding.SortOrder,
		FindingID:    finding.ID,
	}
}

func limitPriorityFindings(items []*HostInspectionPriorityFindingVO) []*HostInspectionPriorityFindingVO {
	sort.SliceStable(items, func(i, j int) bool {
		left, right := items[i], items[j]
		if severityRank(left.Severity) != severityRank(right.Severity) {
			return severityRank(left.Severity) > severityRank(right.Severity)
		}

		if left.SortOrder != right.SortOrder {
			return left.SortOrder < right.SortOrder
		}
		return left.FindingID < right.FindingID
	})
	hostCount := make(map[uint]int)
	keyCount := make(map[string]int)
	result := make([]*HostInspectionPriorityFindingVO, 0, minInt(len(items), batchSummaryPriorityLimit))
	for _, item := range items {
		if len(result) >= batchSummaryPriorityLimit {
			break
		}
		key := firstNonEmptyString(strings.TrimSpace(item.CheckKey), item.Title)
		if hostCount[item.HostID] >= batchSummaryPerHostPriorityLimit || keyCount[key] >= batchSummaryPerKeyPriorityLimit {
			continue
		}
		hostCount[item.HostID]++
		keyCount[key]++
		result = append(result, item)
	}
	return result
}

func addCommonIssue(groups map[string]*batchSummaryIssueGroup, item *HostInspectionBatchItem, finding *HostInspectionFinding) {
	key := batchCommonIssueKey(finding)
	group := groups[key]
	if group == nil {
		group = &batchSummaryIssueGroup{
			key:        key,
			checkKey:   finding.CheckKey,
			category:   finding.Category,
			title:      finding.Title,
			severity:   finding.Severity,
			suggestion: finding.Suggestion,
			hosts:      make(map[uint]string),
		}
		groups[key] = group
	}
	group.findingCount++
	if severityRank(finding.Severity) > severityRank(group.severity) {
		group.severity = finding.Severity
		group.title = finding.Title
		group.suggestion = finding.Suggestion
	} else if group.suggestion == "" {
		group.suggestion = finding.Suggestion
	}
	group.hosts[item.HostID] = hostLabel(item.HostNameSnapshot, item.HostIPSnapshot)
}

func batchCommonIssueKey(finding *HostInspectionFinding) string {
	checkKey := strings.TrimSpace(finding.CheckKey)
	if checkKey != "" {
		return checkKey
	}
	return strings.TrimSpace(finding.Category) + ":" + normalizeBatchIssueTitle(finding.Title)
}

func normalizeBatchIssueTitle(title string) string {
	title = strings.TrimSpace(title)
	if title == "" {
		return "-"
	}
	fields := strings.Fields(title)
	return strings.Join(fields, " ")
}

func buildCommonIssues(groups map[string]*batchSummaryIssueGroup) []*HostInspectionCommonIssueVO {
	items := make([]*HostInspectionCommonIssueVO, 0, len(groups))
	for _, group := range groups {
		examples := make([]string, 0, len(group.hosts))
		for _, label := range group.hosts {
			examples = append(examples, label)
		}
		sort.Strings(examples)
		if len(examples) > batchSummaryHostExampleLimit {
			examples = examples[:batchSummaryHostExampleLimit]
		}
		items = append(items, &HostInspectionCommonIssueVO{
			CheckKey:     group.checkKey,
			Category:     group.category,
			Title:        group.title,
			Severity:     group.severity,
			HostCount:    len(group.hosts),
			FindingCount: group.findingCount,
			HostExamples: examples,
			Suggestion:   group.suggestion,
		})
	}
	sort.SliceStable(items, func(i, j int) bool {
		left, right := items[i], items[j]
		if severityRank(left.Severity) != severityRank(right.Severity) {
			return severityRank(left.Severity) > severityRank(right.Severity)
		}
		if left.HostCount != right.HostCount {
			return left.HostCount > right.HostCount
		}
		if left.FindingCount != right.FindingCount {
			return left.FindingCount > right.FindingCount
		}
		return left.CheckKey < right.CheckKey
	})
	if len(items) > batchSummaryCommonIssueLimit {
		return items[:batchSummaryCommonIssueLimit]
	}
	return items
}

func addCategoryIssue(groups map[string]*batchSummaryCategoryGroup, item *HostInspectionBatchItem, finding *HostInspectionFinding) {
	category, name := batchSummaryCategory(finding)
	group := groups[category]
	if group == nil {
		group = &batchSummaryCategoryGroup{
			category: category,
			name:     name,
			hosts:    make(map[uint]struct{}),
			examples: make([]string, 0, batchSummaryCategoryExampleLimit),
		}
		groups[category] = group
	}
	group.hosts[item.HostID] = struct{}{}
	switch finding.Severity {
	case HostInspectionSeverityCritical:
		group.counts.Critical++
	case HostInspectionSeverityHigh:
		group.counts.High++
	case HostInspectionSeverityWarning:
		group.counts.Warning++
	default:
		group.counts.Info++
	}
	group.counts.Total++
	if len(group.examples) < batchSummaryCategoryExampleLimit {
		group.examples = append(group.examples, fmt.Sprintf("%s：%s", hostLabel(item.HostNameSnapshot, item.HostIPSnapshot), finding.Title))
	}
}

func batchSummaryCategory(finding *HostInspectionFinding) (string, string) {
	key := strings.TrimSpace(finding.CheckKey)
	switch key {
	case "collect_channel_missing", "collect_offline", "collect_not_configured", "collect_never", "collect_stale", "live_collect_failed":
		return "connectivity", "连通性"
	case "cpu_usage", "memory_usage":
		return "resource", "资源"
	case "disk_usage", "mount_usage_high", "mount_usage_warning", "metric_disk_peak":
		return "disk", "磁盘"
	case "agent_missing", "agent_heartbeat_stale", "agent_report_stale", "inventory_missing":
		return "agent", "Agent"
	case "sensitive_port_exposed":
		return "network", "网络端口"
	case "top_process_high_usage":
		return "process", "进程"
	case "prometheus_skipped", "prometheus_no_data", "metric_cpu_peak", "metric_memory_peak":
		return "metric", "指标"
	case "active_alert", "alert_query_skipped":
		return "alert", "告警"
	default:
		if finding.Category != "" {
			return finding.Category, inspectionCategoryText(finding.Category)
		}
		return "other", "其他"
	}
}

func buildCategorySummaries(groups map[string]*batchSummaryCategoryGroup) []*HostInspectionCategorySummaryVO {
	items := make([]*HostInspectionCategorySummaryVO, 0, len(groups))
	for _, group := range groups {
		items = append(items, &HostInspectionCategorySummaryVO{
			Category:      group.category,
			CategoryName:  group.name,
			CriticalCount: group.counts.Critical,
			HighCount:     group.counts.High,
			WarningCount:  group.counts.Warning,
			AffectedHosts: len(group.hosts),
			Examples:      group.examples,
			Summary:       fmt.Sprintf("影响 %d 台主机，Critical %d / High %d / Warning %d。", len(group.hosts), group.counts.Critical, group.counts.High, group.counts.Warning),
		})
	}
	sort.SliceStable(items, func(i, j int) bool {
		left, right := items[i], items[j]
		if left.CriticalCount != right.CriticalCount {
			return left.CriticalCount > right.CriticalCount
		}
		if left.HighCount != right.HighCount {
			return left.HighCount > right.HighCount
		}
		if left.WarningCount != right.WarningCount {
			return left.WarningCount > right.WarningCount
		}
		if left.AffectedHosts != right.AffectedHosts {
			return left.AffectedHosts > right.AffectedHosts
		}
		return left.Category < right.Category
	})
	return items
}

func buildBatchDataSourceRows(summary *HostInspectionBatchSummaryVO) []*HostInspectionBatchDataSourceSummaryVO {
	complete, partial, missing, unknown, noResult := 0, 0, 0, 0, 0
	for _, host := range summary.Hosts {
		if !isBatchSummaryResultStatus(host.Status) {
			noResult++
			continue
		}
		switch strings.TrimSpace(host.DataSourceStatus) {
		case "partial":
			partial++
		case "missing":
			missing++
		default:
			if host.DataSourceStatus == "ok" && host.Status == HostInspectionStatusSuccess {
				complete++
			} else {
				unknown++
			}
		}
	}
	return []*HostInspectionBatchDataSourceSummaryVO{
		{Status: "完整", Count: complete, Remark: "所有适用检查均有有效证据"},
		{Status: "部分可用", Count: partial, Remark: "存在部分数据源缺失或过期"},
		{Status: "缺失", Count: missing, Remark: "核心数据源缺失，报告可信度较低"},
		{Status: "待核实", Count: unknown, Remark: "尚无充分证据确认完整度"},
		{Status: "未生成结果", Count: noResult, Remark: "失败、超时、取消或尚未完成"},
	}
}

func buildBatchConclusion(summary *HostInspectionBatchSummaryVO) string {
	if summary == nil {
		return "本批次暂无可用巡检结果，请先等待巡检完成或处理失败主机。"
	}

	risk := inspectionRiskText(summary.HighestRiskLevel)
	if strings.TrimSpace(risk) == "" || risk == "-" {
		risk = "低风险"
	}
	parts := []string{
		fmt.Sprintf("本批次共 %d 台主机，%d 台已生成巡检结果。", summary.TotalHosts, summary.EvaluatedHostCount),
		fmt.Sprintf("最高风险等级为 %s，存在 %d 台 Critical/High 风险主机。", risk, summary.RiskHostCount),
	}
	if summary.EvaluatedHostCount == 0 {
		parts[0] = fmt.Sprintf("本批次共 %d 台主机，暂无可用巡检结果；请结合已发现风险和数据来源判断。", summary.TotalHosts)
	}
	incomplete := 0
	for _, host := range summary.Hosts {
		if isBatchSummaryResultStatus(host.Status) && (host.Status == HostInspectionStatusPartialFailed || host.DataSourceStatus == "partial" || host.DataSourceStatus == "missing" || host.DataSourceStatus == "") {
			incomplete++
		}
	}
	if incomplete > 0 {
		parts = append(parts, fmt.Sprintf("%d 台主机为部分失败或数据源不完整，建议查看数据来源说明。", incomplete))
	}
	if summary.FailedHosts+summary.TimeoutHosts+summary.CanceledHosts+summary.UnfinishedHosts > 0 {
		parts = append(parts, fmt.Sprintf("%d 台主机失败、超时、取消或未完成。", summary.FailedHosts+summary.TimeoutHosts+summary.CanceledHosts+summary.UnfinishedHosts))
	}
	if len(summary.CommonIssues) > 0 {
		parts = append(parts, fmt.Sprintf("最主要共性问题为“%s”，影响 %d 台主机。", summary.CommonIssues[0].Title, summary.CommonIssues[0].HostCount))
	}
	return strings.Join(parts, "")
}

func riskLevelRank(level string) int {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case HostInspectionRiskCritical:
		return 4
	case HostInspectionRiskHigh:
		return 3
	case HostInspectionRiskMedium:
		return 2
	default:
		return 1
	}
}

func riskLevelFromRank(rank int) string {
	switch {
	case rank >= 4:
		return HostInspectionRiskCritical
	case rank == 3:
		return HostInspectionRiskHigh
	case rank == 2:
		return HostInspectionRiskMedium
	case rank == 1:
		return HostInspectionRiskLow
	default:
		return ""
	}
}

func isHighRiskLevel(level string) bool {
	level = strings.ToLower(strings.TrimSpace(level))
	return level == HostInspectionRiskCritical || level == HostInspectionRiskHigh
}

func hostLabel(name, ip string) string {
	name = strings.TrimSpace(name)
	ip = strings.TrimSpace(ip)
	if name == "" {
		return firstNonEmptyString(ip, "-")
	}
	if ip == "" {
		return name
	}
	return fmt.Sprintf("%s(%s)", name, ip)
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
