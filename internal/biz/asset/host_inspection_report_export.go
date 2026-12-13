package asset

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"
	docxrender "github.com/ydcloud-dy/opshub/internal/pkg/docx"
	"github.com/ydcloud-dy/opshub/internal/pkg/reportpdf"
)

func reportDisplayTime(at *time.Time) string {
	if at == nil || at.IsZero() {
		return "—"
	}
	return at.In(time.FixedZone("CST", 8*3600)).Format("2006-01-02 15:04:05")
}
func reportTimeText(text string) string {
	if at, err := time.Parse(time.RFC3339, text); err == nil {
		return reportDisplayTime(&at)
	}
	if text == "" {
		return "—"
	}
	return text
}
func reportHistoryPeriod(h HostInspectionAlertHistory) string {
	return reportDisplayTime(&h.PeriodStart) + " 至 " + reportDisplayTime(&h.PeriodEnd)
}
func reportHistorySummary(h HostInspectionAlertHistory) string {
	text := fmt.Sprintf("共 %d 次    告警中 %d    已恢复 %d    已关闭 %d", h.Total, h.Firing, h.Recovered, h.Closed)
	if h.Unknown > 0 {
		text += fmt.Sprintf("    恢复待核实 %d", h.Unknown)
	}
	if h.DataStatus == "partial" {
		text += "    完整记录起始 " + inspectionHistoryStart(h)
	}
	if h.DataStatus == "unavailable" {
		text += "    告警数据不可用"
	}
	return text
}
func reportCoverageSummary(c *HostInspectionCoverage) string {
	if c == nil {
		return "暂无逐项检查记录"
	}
	return fmt.Sprintf("检查项 %d    正常 %d    异常 %d    数据不足 %d", c.Applicable, c.Passed, c.Failed, c.Skipped)
}
func reportAlertStatus(status string) string {
	switch status {
	case "firing":
		return "告警中"
	case "resolved":
		return "已恢复"
	case "closed":
		return "已关闭"
	default:
		return "恢复待核实"
	}
}
func reportAlertDuration(seconds *int64) string {
	if seconds == nil {
		return "—"
	}
	n := *seconds
	if n >= 86400 {
		return fmt.Sprintf("%d天 %d小时", n/86400, n%86400/3600)
	}
	if n >= 3600 {
		return fmt.Sprintf("%d小时 %d分钟", n/3600, n%3600/60)
	}
	if n >= 60 {
		return fmt.Sprintf("%d分钟 %d秒", n/60, n%60)
	}
	return fmt.Sprintf("%d秒", n)
}
func compactAlertRows(history HostInspectionAlertHistory, batch bool) [][]string {
	rows := [][]string{}
	for _, item := range history.Items {
		recovered := reportDisplayTime(item.RecoveredAt)
		status := reportAlertRecordStatus(item)
		if item.ClosedAt != nil {
			recovered = reportDisplayTime(item.ClosedAt)
			if item.CloseReason != "" {
				status += "\n" + item.CloseReason
			}
		}
		if item.Status == "firing" {
			recovered = "尚未恢复"
		}
		name := item.RuleName + "\n" + item.MonitorObject
		if item.Source != "" && item.Source != "host" {
			name = firstNonEmptyString(item.SourceName, "监控规则") + "\n" + name
		}
		if batch {
			name = firstNonEmptyString(item.HostIP, item.HostName) + "\n" + name
		}
		rows = append(rows, []string{name, firstNonEmptyString(item.TriggerValue, "未记录") + "\n" + readableInspectionThreshold(item.Threshold), firstNonEmptyString(item.RecoveryValue, "—") + "\n" + readableInspectionThreshold(item.RecoveryThreshold), strings.Replace(reportDisplayTime(item.StartsAt), " ", "\n", 1), strings.Replace(recovered, " ", "\n", 1), reportAlertDuration(item.PeriodDurationSeconds), status})
	}
	return rows
}
func compactAlertEvidenceRows(history HostInspectionAlertHistory) [][]string {
	rows := [][]string{}
	for _, item := range history.Items {
		close := "—"
		if item.ClosedAt != nil {
			close = reportDisplayTime(item.ClosedAt) + " " + item.CloseReason
		}
		rows = append(rows, []string{firstNonEmptyString(item.HostIP, item.HostName) + "\n" + item.RuleName + "\n" + reportDisplayTime(item.StartsAt), firstNonEmptyString(item.TriggerValue, "未记录"), item.Threshold, firstNonEmptyString(item.RecoveryValue, "—"), item.RecoveryThreshold, close})
	}
	return rows
}
func isReportWindows(report *HostInspectionReport) bool {
	if report == nil {
		return false
	}
	return isWindowsOSType(report.OSTypeSnapshot)
}

func isDetailWindows(detail *HostInspectionReportDetailVO) bool {
	if detail == nil {
		return false
	}
	for _, item := range detail.BasicInformation {
		if item != nil && item.Key == "os" && isWindowsOSType(fmt.Sprint(item.Value)) {
			return true
		}
	}
	if snap, ok := detail.Snapshot.(map[string]any); ok {
		if hostMap, ok := snap["host"].(map[string]any); ok {
			if isWindowsOSType(mapString(hostMap, "os")) {
				return true
			}
		}
	}
	return false
}

func isFrozenPseudoMountCheck(c HostInspectionCheckResult) bool {
	if c.CheckKey != "mount_usage" {
		return false
	}
	mp := mapString(c.Evidence, "mountPoint")
	if mp == "" {
		mp = strings.TrimPrefix(strings.TrimSpace(c.ResourceKey), "mount:")
	}
	if mp == "" {
		mp = strings.TrimSpace(c.MonitorObject)
	}
	return isPseudoMountPoint(mp, mapString(c.Evidence, "fstype"))
}

func isFrozenWindowsLinuxOnlyCheck(c HostInspectionCheckResult, isWindows bool) bool {
	if !isWindows {
		return false
	}
	return (c.CheckKey == "inode_usage" || c.CheckKey == "filesystem_readonly") && c.Status == HostInspectionCheckSkipped
}

func formatCheckDisplayValue(c HostInspectionCheckResult) string {
	raw := strings.TrimSpace(c.CurrentValue)
	switch c.CheckKey {
	case "inode_usage":
		if raw != "" && raw != "—" && raw != "-" && !strings.Contains(raw, "%") {
			if _, err := strconv.ParseFloat(raw, 64); err == nil {
				return raw + "%"
			}
		}
	case "filesystem_readonly":
		if raw != "" && raw != "—" && raw != "-" {
			if v, err := strconv.ParseFloat(raw, 64); err == nil {
				if v <= 0 {
					return "无只读挂载（0 个）"
				}
				return fmt.Sprintf("发现 %.0f 个只读挂载", v)
			}
		}
	}
	if c.Status == HostInspectionCheckSkipped && (raw == "" || raw == "—" || raw == "-") && strings.TrimSpace(c.Reason) != "" {
		return humanizeInspectionError(c.Reason)
	}
	return humanizeInspectionError(firstNonEmptyString(c.CurrentValue, "—"))
}

func formatCheckDisplayThreshold(c HostInspectionCheckResult) string {
	raw := strings.TrimSpace(c.Threshold)
	switch c.CheckKey {
	case "inode_usage":
		if raw != "" && !strings.Contains(raw, "%") {
			r := readableInspectionThreshold(raw)
			parts := strings.Split(r, "/")
			for i, p := range parts {
				p = strings.TrimSpace(p)
				fields := strings.Fields(p)
				if len(fields) > 0 {
					last := fields[len(fields)-1]
					if _, err := strconv.ParseFloat(last, 64); err == nil {
						parts[i] = p + "%"
					}
				}
			}
			return strings.Join(parts, " / ")
		}
	case "filesystem_readonly":
		if raw == "warning 1.00 / high 1.00" || strings.Contains(raw, "关注 ≥ 1") || strings.Contains(raw, "warning 1") {
			return "不允许存在只读挂载"
		}
	}
	return readableInspectionThreshold(raw)
}

func compactInspectionCheckRows(checks []HostInspectionCheckResult) [][]string {
	return compactInspectionCheckRowsForOS(checks, false)
}

func compactInspectionCheckRowsForOS(checks []HostInspectionCheckResult, isWindows bool) [][]string {
	rows := [][]string{}
	for _, c := range checks {
		if c.Status == HostInspectionCheckNotApplicable && !c.ObservationOnly {
			continue
		}
		if isFrozenPseudoMountCheck(c) || isFrozenWindowsLinuxOnlyCheck(c, isWindows) {
			continue
		}
		target := firstNonEmptyString(c.MonitorObject, inspectionBuiltinObject(c))
		threshold := formatCheckDisplayThreshold(c)
		rows = append(rows, []string{c.Title, target, formatCheckDisplayValue(c), firstNonEmptyString(threshold, "—"), inspectionCheckResultStatus(c)})
	}
	return rows
}

func readableInspectionThreshold(value string) string {
	return strings.NewReplacer("warning ", "关注 ≥ ", "high ", "异常 ≥ ", "MEM ", "内存 ", ">=", "≥", "<=", "≤").Replace(firstNonEmptyString(value, "—"))
}

func inspectionDocxCheckSections(checks []HostInspectionCheckResult) []docxrender.InspectionAppendix {
	return inspectionDocxCheckSectionsForOS(checks, false)
}

func inspectionDocxCheckSectionsForOS(checks []HostInspectionCheckResult, isWindows bool) []docxrender.InspectionAppendix {
	groups := make([][]HostInspectionCheckResult, 3)
	for _, check := range checks {
		if check.Status == HostInspectionCheckNotApplicable && !check.ObservationOnly {
			continue
		}
		if isFrozenPseudoMountCheck(check) || isFrozenWindowsLinuxOnlyCheck(check, isWindows) {
			continue
		}
		index := 1
		switch check.Category {
		case "connectivity", "network", "agent":
			index = 0
		case "process":
			index = 2
		}
		groups[index] = append(groups[index], check)
	}
	titles := []string{"采集与端口检查", "资源检查", "进程检查明细"}
	sections, number := []docxrender.InspectionAppendix{}, 0
	for i, checks := range groups {
		if len(checks) == 0 {
			continue
		}
		rows := compactInspectionCheckRowsForOS(checks, isWindows)
		headers := []string{"序号", "检查项目", "监控对象", "检测结果", "判定标准", "状态"}
		if i == 2 {
			if processHeaders, processRows, ok := compactProcessCheckRows(checks); ok {
				headers, rows = processHeaders, processRows
			}
		}
		for j, row := range rows {
			number++
			rows[j] = append([]string{fmt.Sprintf("%02d", number)}, row...)
		}
		sections = append(sections, docxrender.InspectionAppendix{Title: titles[i], Headers: headers, Rows: rows})
	}
	return sections
}

// A shared threshold can live in the column heading. Mixed or incomplete
// checks retain their individual thresholds in the general inspection table.
func compactProcessCheckRows(checks []HostInspectionCheckResult) ([]string, [][]string, bool) {
	if len(checks) == 0 {
		return nil, nil, false
	}
	threshold := readableInspectionThreshold(checks[0].Threshold)
	limits := strings.Split(threshold, " / ")
	if len(limits) != 2 || !strings.HasPrefix(limits[0], "CPU ") || !strings.HasPrefix(limits[1], "内存 ") {
		return nil, nil, false
	}
	rows := make([][]string, 0, len(checks))
	for _, check := range checks {
		if check.CheckKey != "top_process_high_usage" || readableInspectionThreshold(check.Threshold) != threshold || !strings.HasPrefix(check.CurrentValue, "CPU ") {
			return nil, nil, false
		}
		var sample struct {
			Name   string   `json:"name"`
			PID    *int     `json:"pid"`
			CPU    *float64 `json:"cpuPercent"`
			Memory *float64 `json:"memoryPercent"`
		}
		data, err := json.Marshal(check.Evidence)
		if err != nil || json.Unmarshal(data, &sample) != nil || sample.Name == "" || sample.PID == nil || sample.CPU == nil || sample.Memory == nil {
			return nil, nil, false
		}
		rows = append(rows, []string{sample.Name, fmt.Sprint(*sample.PID), fmt.Sprintf("%.2f%%", *sample.CPU), fmt.Sprintf("%.2f%%", *sample.Memory), inspectionCheckStatusText(check.Status)})
	}
	return []string{"序号", "进程名称", "PID", "CPU 使用率\n" + strings.TrimPrefix(limits[0], "CPU "), "内存使用率\n" + strings.TrimPrefix(limits[1], "内存 "), "状态"}, rows, true
}
func inspectionReportChecks(detail *HostInspectionReportDetailVO) []HostInspectionCheckResult {
	checks := inspectionBaseChecks(detail.Checks)
	if detail.ProcessSnapshot == nil {
		return checks
	}
	filtered := make([]HostInspectionCheckResult, 0, len(checks))
	for _, check := range checks {
		if check.CheckKey != "process_resource_usage" {
			filtered = append(filtered, check)
		}
	}
	return filtered
}

func inspectionProcessTable(scan *HostInspectionProcessSnapshot) docxrender.InspectionAppendix {
	cpuLabel := "CPU 使用率（单核累计）"
	if scan.CPUPercentBasis == "host" {
		cpuLabel = "CPU 使用率（整机）"
	}
	section := docxrender.InspectionAppendix{Title: fmt.Sprintf("进程检查明细（%d 条）", len(scan.Items)), CollectedAt: reportDisplayTime(&scan.CollectedAt), Headers: []string{"序号", "进程名称", "PID", cpuLabel, "内存使用率", "判定标准", "状态"}}
	for i, item := range scan.Items {
		status := inspectionCheckStatusText(item.Status)
		if item.ObservationOnly {
			status = "按告警规则"
		}
		section.Rows = append(section.Rows, []string{fmt.Sprint(i + 1), firstNonEmptyString(item.DisplayName, item.Name), fmt.Sprint(item.PID), inspectionProcessPercent(item.CPUPercent), inspectionProcessPercent(item.MemoryPercent), firstNonEmptyString(item.Threshold, "—"), status})
	}
	return section
}

func inspectionProcessSummaryTable(scan *HostInspectionProcessSnapshot) docxrender.InspectionAppendix {
	if scan == nil || len(scan.Items) <= 20 {
		return inspectionProcessTable(scan)
	}
	cpuLabel := "CPU 使用率（单核累计）"
	if scan.CPUPercentBasis == "host" {
		cpuLabel = "CPU 使用率（整机）"
	}
	passedCnt, failedCnt, skippedCnt := 0, 0, 0
	selected := make([]HostInspectionProcess, 0, 20)
	activePassed := make([]HostInspectionProcess, 0, len(scan.Items))
	fallbackPassed := make([]HostInspectionProcess, 0, 15)
	for _, item := range scan.Items {
		switch item.Status {
		case HostInspectionCheckFailed:
			failedCnt++
			selected = append(selected, item)
		case HostInspectionCheckSkipped:
			skippedCnt++
			selected = append(selected, item)
		case HostInspectionCheckNotApplicable:
			passedCnt++
			selected = append(selected, item)
		default:
			passedCnt++
			cpu := 0.0
			if item.CPUPercent != nil {
				cpu = *item.CPUPercent
			}
			mem := 0.0
			if item.MemoryPercent != nil {
				mem = *item.MemoryPercent
			}
			if cpu > 0.01 || mem > 0.05 {
				activePassed = append(activePassed, item)
			} else if len(fallbackPassed) < 15 {
				fallbackPassed = append(fallbackPassed, item)
			}
		}
	}
	const topLimit = 15
	for _, item := range activePassed {
		if len(selected) >= topLimit && failedCnt+skippedCnt == 0 {
			break
		}
		if len(activePassed) > topLimit && len(selected) >= failedCnt+skippedCnt+topLimit {
			break
		}
		selected = append(selected, item)
	}
	if len(selected) < 10 {
		for _, item := range fallbackPassed {
			if len(selected) >= 10 {
				break
			}
			selected = append(selected, item)
		}
	}
	rows := make([][]string, 0, len(selected))
	for i, item := range selected {
		status := inspectionCheckStatusText(item.Status)
		if item.ObservationOnly {
			status = "按告警规则"
		}
		rows = append(rows, []string{fmt.Sprint(i + 1), firstNonEmptyString(item.DisplayName, item.Name), fmt.Sprint(item.PID), inspectionProcessPercent(item.CPUPercent), inspectionProcessPercent(item.MemoryPercent), firstNonEmptyString(item.Threshold, "—"), status})
	}
	note := fmt.Sprintf("共采集 %d 个进程（正常 %d、异常 %d、未完整 %d），此处仅展示异常及高资源占用 Top %d 进程（已过滤 0%% 占用系统内核线程）；全量进程明细请查看配套 Excel 报告。",
		len(scan.Items), passedCnt, failedCnt, skippedCnt, len(rows))
	return docxrender.InspectionAppendix{
		Title:       fmt.Sprintf("进程检查摘要（共 %d 个，展示 Top %d）", len(scan.Items), len(rows)),
		CollectedAt: reportDisplayTime(&scan.CollectedAt),
		Note:        note,
		Headers:     []string{"序号", "进程名称", "PID", cpuLabel, "内存使用率", "判定标准", "状态"},
		Rows:        rows,
	}
}

func buildCompactInspectionDocx(detail *HostInspectionReportDetailVO) docxrender.HostInspectionReport {
	r, h := detail.Report, detail.AlertHistory
	isWindows := isDetailWindows(detail)
	result := docxrender.HostInspectionReport{ReportNo: r.ReportNo, HostName: r.HostName, HostIP: r.HostIP, Status: inspectionStatusText(r.Status), GeneratedAt: reportTimeText(firstNonEmptyString(r.GeneratedAt, r.CreatedAt)), OperatorName: r.OperatorName, TemplateName: r.TemplateName, Period: reportHistoryPeriod(h), CheckSummary: reportCoverageSummary(detail.Coverage), HistorySummary: reportHistorySummary(h), HistoryUpdatedAt: reportDisplayTime(&h.UpdatedAt), AlertRows: compactAlertRows(h, false), AlertEvidenceRows: compactAlertEvidenceRows(h), CheckRows: compactInspectionCheckRowsForOS(inspectionBaseChecks(detail.Checks), isWindows)}
	result.Overview = inspectionOverviewTable(firstNonEmptyString(r.GeneratedAt, r.CreatedAt), r.TemplateName, h)
	result.BasicInformation = inspectionBasicInformationTable(detail.BasicInformation)
	result.CheckTotals = inspectionCheckTotalsTable(detail.Coverage)
	result.AlertTotals = inspectionAlertTotalsTable(h)
	baseChecks := inspectionReportChecks(detail)
	result.CheckSections = inspectionDocxCheckSectionsForOS(baseChecks, isWindows)
	if scan := detail.ProcessSnapshot; scan != nil && len(scan.Items) > 0 {
		result.CheckSections = append(result.CheckSections, inspectionProcessSummaryTable(scan))
	}
	includeMonitoringDetails := detail.TemplateSnapshot != nil && inspectionHasAppendix(detail.TemplateSnapshot.Appendices, "monitoring")
	result.MonitoringTables = inspectionMonitoringTablesForDocument(detail.MonitoringSummary, false, includeMonitoringDetails)
	if detail.TemplateSnapshot != nil {
		for _, key := range detail.TemplateSnapshot.Appendices {
			switch key {
			case "disk":
				result.Appendices = append(result.Appendices, docxDiskAppendices(detail.DiskItems)...)
			case "network":
				result.Appendices = append(result.Appendices, docxrender.InspectionAppendix{Title: "端口明细", Headers: []string{"协议", "监听地址", "端口", "应用/进程", "命令", "PID", "状态"}, Rows: docxNetworkRows(detail.NetworkPorts, detail.Findings)})
			case "process":
				if detail.ProcessSnapshot == nil {
					result.Appendices = append(result.Appendices, docxrender.InspectionAppendix{Title: "进程明细", Headers: []string{"PID", "应用/进程", "CPU", "内存", "命令"}, Rows: docxProcessRows(detail.ProcessItems)})
				}
			case "agent":
				rows := [][]string{}
				for _, pair := range docxKeyValueRows(detail.AgentItems) {
					rows = append(rows, []string{pair[0], pair[1]})
				}
				result.Appendices = append(result.Appendices, docxrender.InspectionAppendix{Title: "Agent 信息", Headers: []string{"项目", "值"}, Rows: rows})
			}
		}
	}
	return result
}
func (uc *HostInspectionUseCase) ExportReportXLSX(ctx context.Context, id uint) ([]byte, string, error) {
	detail, err := uc.GetReportDetail(ctx, id)
	if err != nil {
		return nil, "", err
	}
	r, h := detail.Report, detail.AlertHistory
	f := excelize.NewFile()
	defer f.Close()
	report := uc.buildSingleReportDelivery(ctx, detail)
	host := r.HostName
	if r.HostIP != "" && !strings.Contains(host, r.HostIP) {
		host = strings.TrimSpace(host + "  " + r.HostIP)
	}
	blocks := []docxrender.InspectionAppendix{report.TaskMetaTable, report.BasicInformation, report.CheckTotals, report.AlertTotals}
	if scan := detail.ProcessSnapshot; scan != nil {
		blocks = append(blocks, docxrender.InspectionAppendix{Title: "进程采集概览", Headers: []string{"进程采集时间", "进程总数", "已采集数量"}, Rows: [][]string{{reportDisplayTime(&scan.CollectedAt), fmt.Sprint(scan.Total), fmt.Sprint(len(scan.Items))}}})
	}
	writeInspectionOverviewSheet(f, report.BrandName, "主机巡检报告", host, r.ReportNo, report.HistoryUpdatedAt, report.ConclusionBox, report.KPICards, blocks...)
	if len(report.ResourceTable.Rows) > 0 {
		writeCompactSheet(f, "资源水位全景", report.ResourceTable.Headers, report.ResourceTable.Rows)
	}
	if len(report.PriorityTable.Rows) > 0 {
		writeCompactSheet(f, "优先处置清单", report.PriorityTable.Headers, report.PriorityTable.Rows)
	}
	if report.Comparison != nil && len(report.Comparison.Rows) > 0 {
		writeCompactSheet(f, "环比变化", report.Comparison.Headers, report.Comparison.Rows)
	}
	includeMonitoringDetails := detail.TemplateSnapshot != nil && inspectionHasAppendix(detail.TemplateSnapshot.Appendices, "monitoring")
	for _, table := range inspectionMonitoringTables(detail.MonitoringSummary, false, includeMonitoringDetails) {
		writeCompactSheet(f, table.Title, table.Headers, table.Rows)
	}
	writeCompactSheet(f, "告警记录", alertExportHeaders, fullAlertExportRows(h))
	writeCompactSheet(f, "基础巡检", []string{"检查项目", "监控对象", "检测结果", "判定标准", "状态"}, compactInspectionCheckRowsForOS(inspectionReportChecks(detail), isDetailWindows(detail)))
	if scan := detail.ProcessSnapshot; scan != nil && len(scan.Items) > 0 {
		table := inspectionProcessTable(scan)
		writeCompactSheet(f, "进程明细", table.Headers, table.Rows)
	}
	for _, appendix := range report.Appendices {
		writeCompactSheet(f, appendix.Title, appendix.Headers, appendix.Rows)
	}
	if len(report.DataCredibilityTable.Rows) > 0 {
		writeCompactSheet(f, "数据可信度", report.DataCredibilityTable.Headers, report.DataCredibilityTable.Rows)
	}
	if len(report.ThresholdTable.Rows) > 0 {
		writeCompactSheet(f, "判定阈值标准", report.ThresholdTable.Headers, report.ThresholdTable.Rows)
	}
	data, err := compactWorkbookBytes(f)
	return data, r.ReportNo + ".xlsx", err
}

var alertExportHeaders = []string{"主机", "告警名称", "监控对象", "状态", "发现时间", "恢复时间", "周期内持续", "触发值", "触发阈值", "恢复值", "恢复阈值", "关闭时间", "关闭原因"}

func fullAlertExportRows(h HostInspectionAlertHistory) [][]string {
	rows := [][]string{}
	for _, a := range h.Items {
		rows = append(rows, []string{firstNonEmptyString(a.HostIP, a.HostName), a.RuleName, a.MonitorObject, reportAlertRecordStatus(a), reportDisplayTime(a.StartsAt), reportDisplayTime(a.RecoveredAt), reportAlertDuration(a.PeriodDurationSeconds), firstNonEmptyString(a.TriggerValue, "未记录"), a.Threshold, firstNonEmptyString(a.RecoveryValue, "—"), a.RecoveryThreshold, reportDisplayTime(a.ClosedAt), a.CloseReason})
	}
	return rows
}

func (uc *HostInspectionUseCase) ExportBatchXLSX(ctx context.Context, id uint) ([]byte, string, error) {
	report, batch, _, err := uc.buildBatchDeliveryReport(ctx, id)
	if err != nil {
		return nil, "", err
	}
	f := excelize.NewFile()
	defer f.Close()
	h := batch.AlertHistory
	writeInspectionOverviewSheet(f, report.BrandName, "主机巡检汇总报告", firstNonEmptyString(batch.BatchName, fmt.Sprintf("%d 台主机", batch.TotalHosts)), batch.BatchNo, reportDisplayTime(&h.UpdatedAt), report.ConclusionBox, report.KPICards, report.TaskMetaTable, report.CheckTotals, report.AlertTotals)

	writeCompactSheet(f, report.HostTable.Title, report.HostTable.Headers, report.HostTable.Rows)
	if len(report.ResourceTable.Rows) > 0 {
		writeCompactSheet(f, "资源水位全景", report.ResourceTable.Headers, report.ResourceTable.Rows)
	}
	if len(report.PriorityTable.Rows) > 0 {
		writeCompactSheet(f, "优先处置清单", report.PriorityTable.Headers, report.PriorityTable.Rows)
	}
	fullExc := inspectionBatchExceptionTable(batch)
	writeCompactSheet(f, fullExc.Title, fullExc.Headers, fullExc.Rows)
	if len(batch.Exceptions) == 0 {
		_ = f.SetCellValue("异常明细", "A2", "本次巡检无异常及数据不足项")
	}
	if len(report.CommonIssueTable.Rows) > 0 {
		writeCompactSheet(f, "共性问题", report.CommonIssueTable.Headers, report.CommonIssueTable.Rows)
	}
	if len(report.GroupTable.Rows) > 0 {
		sheetTitle := "业务分组汇总"
		if strings.Contains(report.GroupTable.Title, "站点网关") {
			sheetTitle = "站点网关汇总"
		}
		writeCompactSheet(f, sheetTitle, report.GroupTable.Headers, report.GroupTable.Rows)
	}
	if report.Comparison != nil && len(report.Comparison.Rows) > 0 {
		writeCompactSheet(f, "环比变化", report.Comparison.Headers, report.Comparison.Rows)
	}
	writeCompactSheet(f, report.AlertTable.Title, report.AlertTable.Headers, report.AlertTable.Rows)
	if len(h.Items) == 0 {
		_ = f.SetCellValue("周期告警记录", "A2", "本周期告警 0 次")
	}
	if len(report.MonitoringCoverageTable.Rows) > 0 {
		writeCompactSheet(f, "监控覆盖摘要", report.MonitoringCoverageTable.Headers, report.MonitoringCoverageTable.Rows)
	}
	if len(report.DataCredibilityTable.Rows) > 0 {
		writeCompactSheet(f, "数据可信度", report.DataCredibilityTable.Headers, report.DataCredibilityTable.Rows)
	}
	if len(report.ThresholdTable.Rows) > 0 {
		writeCompactSheet(f, "判定阈值标准", report.ThresholdTable.Headers, report.ThresholdTable.Rows)
	}
	data, err := compactWorkbookBytes(f)
	return data, batch.BatchNo + ".xlsx", err
}

func (uc *HostInspectionUseCase) ExportBatchDOCX(ctx context.Context, id uint) ([]byte, string, error) {
	report, batch, _, err := uc.buildBatchDeliveryReport(ctx, id)
	if err != nil {
		return nil, "", err
	}
	data, err := docxrender.RenderHostInspectionBatch(report)
	return data, batch.BatchNo + ".docx", err
}

func (uc *HostInspectionUseCase) ExportBatchPDF(ctx context.Context, id uint) ([]byte, string, error) {
	report, batch, _, err := uc.buildBatchDeliveryReport(ctx, id)
	if err != nil {
		return nil, "", err
	}
	data, err := reportpdf.RenderHostInspectionBatchPDF(ctx, report)
	return data, batch.BatchNo + ".pdf", err
}

func (uc *HostInspectionUseCase) ExportReportPDF(ctx context.Context, id uint) ([]byte, string, error) {
	detail, err := uc.GetReportDetail(ctx, id)
	if err != nil {
		return nil, "", err
	}
	data, err := reportpdf.RenderHostInspectionReportPDF(ctx, uc.buildSingleReportDelivery(ctx, detail))
	if err != nil {
		return nil, "", err
	}
	return data, detail.Report.ReportNo + ".pdf", nil
}

func writeCompactSheet(f *excelize.File, name string, headers []string, rows [][]string) {
	if len(headers) == 0 {
		return
	}
	sheetName := sanitizeExcelSheetName(name)
	if index, _ := f.GetSheetIndex(sheetName); index < 0 {
		_, _ = f.NewSheet(sheetName)
	}
	_ = f.SetSheetRow(sheetName, "A1", &headers)
	for i, row := range rows {
		_ = f.SetSheetRow(sheetName, fmt.Sprintf("A%d", i+2), &row)
	}
	end, _ := excelize.ColumnNumberToName(len(headers))
	bodyStyle, stripeStyle, headerStyle := compactSheetStyles(f, "left")
	lastRow := max(1, len(rows)+1)
	_ = f.SetCellStyle(sheetName, "A1", fmt.Sprintf("%s%d", end, lastRow), bodyStyle)
	for row := 3; row <= len(rows)+1; row += 2 {
		_ = f.SetCellStyle(sheetName, fmt.Sprintf("A%d", row), fmt.Sprintf("%s%d", end, row), stripeStyle)
	}
	_ = f.SetCellStyle(sheetName, "A1", end+"1", headerStyle)
	_ = f.SetRowHeight(sheetName, 1, 28)

	// Apply semantic coloring & calculate per-column auto-fit widths.
	semanticCache := map[string]int{}
	colWidths := make([]float64, len(headers))
	for c, h := range headers {
		colWidths[c] = float64(excelDisplayWidth(h) + 4)
	}
	for rIdx, row := range rows {
		_ = f.SetRowHeight(sheetName, rIdx+2, excelEstimatedRowHeight(row))
		for cIdx := range headers {
			val := ""
			if cIdx < len(row) {
				val = row[cIdx]
			}
			for _, line := range strings.Split(val, "\n") {
				w := float64(excelDisplayWidth(line) + 4)
				if w > colWidths[cIdx] {
					colWidths[cIdx] = w
				}
			}
			if fill, color, bold := excelSemanticStyle(headers[cIdx], val); fill != "" {
				key := fmt.Sprintf("%s:%s:%v:%d", fill, color, bold, rIdx%2)
				styleID, ok := semanticCache[key]
				if !ok {
					styleID = createSemanticExcelStyle(f, fill, color, bold)
					semanticCache[key] = styleID
				}
				cell, _ := excelize.CoordinatesToCellName(cIdx+1, rIdx+2)
				_ = f.SetCellStyle(sheetName, cell, cell, styleID)
			}
		}
	}
	for cIdx, w := range colWidths {
		if w < 12 {
			w = 12
		} else if w > 52 {
			w = 52
		}
		colName, _ := excelize.ColumnNumberToName(cIdx + 1)
		_ = f.SetColWidth(sheetName, colName, colName, w)
	}
	_ = f.AutoFilter(sheetName, fmt.Sprintf("A1:%s1", end), nil)
	_ = f.SetPanes(sheetName, &excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"})
}

func sanitizeExcelSheetName(name string) string {
	replacer := strings.NewReplacer("/", "-", "\\", "-", "?", "", "*", "", "[", "(", "]", ")", ":", "-")
	clean := strings.TrimSpace(replacer.Replace(name))
	if clean == "" {
		clean = "Sheet"
	}
	runes := []rune(clean)
	if len(runes) > 31 {
		clean = string(runes[:31])
	}
	return clean
}

func excelDisplayWidth(text string) int {
	width := 0
	for _, r := range text {
		if r > 127 {
			width += 2
		} else {
			width++
		}
	}
	return width
}

func excelEstimatedRowHeight(row []string) float64 {
	lines := 1
	for _, cell := range row {
		n := strings.Count(cell, "\n") + 1
		if w := excelDisplayWidth(cell); w > 48 {
			est := (w + 47) / 48
			if est > n {
				n = est
			}
		}
		if n > lines {
			lines = n
		}
	}
	if lines > 5 {
		lines = 5
	}
	return float64(14 + lines*14)
}

func excelSemanticStyle(header, value string) (fill, color string, bold bool) {
	v := strings.TrimSpace(value)
	if v == "" || v == "-" || v == "—" {
		return "", "", false
	}
	isSemantic := header == "状态" || header == "执行状态" || header == "检查结果" || header == "级别" ||
		header == "严重度" || header == "数据状态" || header == "变更类型" || header == "闭环状态" || header == "启用状态"
	if isSemantic {
		switch {
		case strings.Contains(v, "严重") || strings.Contains(v, "执行失败") || strings.Contains(v, "失败") || strings.Contains(v, "超时") || strings.Contains(v, "告警中") || strings.Contains(v, "缺失") || strings.Contains(v, "新增"):
			return "FEE2E2", "B91C1C", true
		case strings.Contains(v, "高危") || strings.Contains(v, "高风险"):
			return "FFEDD5", "C2410C", true
		case strings.Contains(v, "预警") || strings.Contains(v, "关注") || strings.Contains(v, "异常") || strings.Contains(v, "部分") || strings.Contains(v, "数据不足") || strings.Contains(v, "过期") || strings.Contains(v, "持续") || strings.Contains(v, "待核实") || strings.Contains(v, "待处理"):
			return "FEF3C7", "B45309", true
		case strings.Contains(v, "正常") || strings.Contains(v, "成功") || strings.Contains(v, "可用") || strings.Contains(v, "已恢复") || strings.Contains(v, "低风险") || strings.Contains(v, "完整") || strings.Contains(v, "已启用"):
			return "DCFCE7", "15803D", true
		case strings.Contains(v, "按告警规则"):
			return "EFF6FF", "1D4ED8", false
		}
	}
	return "", "", false
}

func createSemanticExcelStyle(f *excelize.File, fill, color string, bold bool) int {
	borders := []excelize.Border{
		{Type: "left", Color: "CBD5E1", Style: 1},
		{Type: "right", Color: "CBD5E1", Style: 1},
		{Type: "top", Color: "CBD5E1", Style: 1},
		{Type: "bottom", Color: "CBD5E1", Style: 1},
	}
	id, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Family: "Microsoft YaHei", Size: 10, Bold: bold, Color: color},
		Border:    borders,
		Fill:      excelize.Fill{Type: "pattern", Color: []string{fill}, Pattern: 1},
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center", WrapText: true},
	})
	return id
}

func compactSheetStyles(f *excelize.File, alignment string) (bodyStyle, stripeStyle, headerStyle int) {
	borders := []excelize.Border{
		{Type: "left", Color: "CBD5E1", Style: 1},
		{Type: "right", Color: "CBD5E1", Style: 1},
		{Type: "top", Color: "CBD5E1", Style: 1},
		{Type: "bottom", Color: "CBD5E1", Style: 1},
	}
	bodyStyle, _ = f.NewStyle(&excelize.Style{Font: &excelize.Font{Family: "Microsoft YaHei", Size: 10, Color: "1E293B"}, Border: borders, Alignment: &excelize.Alignment{Horizontal: alignment, Vertical: "center", WrapText: true}})
	stripeStyle, _ = f.NewStyle(&excelize.Style{Font: &excelize.Font{Family: "Microsoft YaHei", Size: 10, Color: "1E293B"}, Border: borders, Fill: excelize.Fill{Type: "pattern", Color: []string{"F8FAFC"}, Pattern: 1}, Alignment: &excelize.Alignment{Horizontal: alignment, Vertical: "center", WrapText: true}})
	headerStyle, _ = f.NewStyle(&excelize.Style{Font: &excelize.Font{Family: "Microsoft YaHei", Size: 10, Bold: true, Color: "FFFFFF"}, Border: borders, Fill: excelize.Fill{Type: "pattern", Color: []string{"1E3A5F"}, Pattern: 1}, Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center", WrapText: true}})
	return
}
func compactWorkbookBytes(f *excelize.File) ([]byte, error) {
	var buffer bytes.Buffer
	_, err := f.WriteTo(&buffer)
	return buffer.Bytes(), err
}
