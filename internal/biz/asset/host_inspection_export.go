package asset

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/xuri/excelize/v2"
	docxrender "github.com/ydcloud-dy/opshub/internal/pkg/docx"
	"github.com/ydcloud-dy/opshub/pkg/collector"
)

func (uc *HostInspectionUseCase) ExportReportDOCX(ctx context.Context, id uint) ([]byte, string, error) {
	detail, err := uc.GetReportDetail(ctx, id)
	if err != nil {
		return nil, "", err
	}
	data, err := docxrender.RenderHostInspectionReport(uc.buildSingleReportDelivery(ctx, detail))
	if err != nil {
		return nil, "", err
	}
	return data, fmt.Sprintf("%s.docx", detail.Report.ReportNo), nil
}

func buildHostInspectionDocxReport(detail *HostInspectionReportDetailVO) docxrender.HostInspectionReport {
	if detail == nil || detail.Report == nil {
		return docxrender.HostInspectionReport{}
	}
	report := detail.Report
	displayFindings := docxDisplayFindings(detail.Findings)
	return docxrender.HostInspectionReport{
		ReportNo:             report.ReportNo,
		HostName:             report.HostName,
		HostIP:               report.HostIP,
		GroupName:            report.GroupName,
		CollectMode:          report.CollectMode,
		MetricWindow:         report.MetricWindow,
		Status:               inspectionStatusText(report.Status),
		RiskLevel:            inspectionRiskText(report.RiskLevel),
		RiskLevelExplanation: detail.RiskLevelExplanation,
		GeneratedAt:          firstNonEmptyString(report.GeneratedAt, report.CreatedAt),
		OperatorName:         report.OperatorName,
		Summary:              report.Summary,
		FindingTotal:         report.FindingTotal,
		CriticalCount:        report.CriticalCount,
		HighCount:            report.HighCount,
		WarningCount:         report.WarningCount,
		InfoCount:            report.InfoCount,
		DataConfidence:       docxDataConfidence(detail.DataFreshness),
		PriorityRows:         docxPriorityRows(displayFindings),
		FindingRows:          docxFindingRows(displayFindings),
		FindingDetails:       docxFindingDetails(displayFindings),
		ResourceRows:         docxResourceRows(detail.ResourceItems),
		DiskRows:             docxDiskRows(detail.DiskItems),
		NetworkRows:          docxNetworkRows(detail.NetworkPorts, detail.Findings),
		ProcessRows:          docxProcessRows(detail.ProcessItems),
		AgentRows:            docxKeyValueRows(detail.AgentItems),
		AlertRows:            docxAlertRows(detail.AlertItems),
		DataSourceRows:       docxDataSourceRows(detail.DataSources),
		MissingRows:          docxMissingRows(detail.DataFreshness, detail.DataSources),
		ThresholdRows:        docxThresholdRows(detail.TemplateSnapshot),
		CheckRows:            docxInspectionCheckRows(detail.Checks),
		RawSummaryValue: map[string]any{
			"snapshot":        detail.Snapshot,
			"resourceSummary": detail.ResourceSummary,
			"diskSummary":     detail.DiskSummary,
			"agentSummary":    detail.AgentSummary,
			"networkSummary":  detail.NetworkSummary,
			"processSummary":  detail.ProcessSummary,
			"metricSummary":   detail.MetricSummary,
			"alertSummary":    detail.AlertSummary,
			"dataFreshness":   detail.DataFreshness,
		},
	}
}

type docxNetworkPortFindingGroup struct {
	finding  *HostInspectionFindingVO
	protocol string
	port     string
	addrs    []string
	seen     map[string]bool
}

func docxDisplayFindings(findings []*HostInspectionFindingVO) []*HostInspectionFindingVO {
	rows := make([]*HostInspectionFindingVO, 0, len(findings))
	groups := make(map[string]*docxNetworkPortFindingGroup)
	for _, finding := range findings {
		key, protocol, port, addr, ok := docxSensitivePortDisplayKey(finding)
		if !ok {
			rows = append(rows, finding)
			continue
		}
		group := groups[key]
		if group == nil {
			group = &docxNetworkPortFindingGroup{
				finding:  cloneHostInspectionFindingVO(finding),
				protocol: protocol,
				port:     port,
				seen:     make(map[string]bool),
			}
			groups[key] = group
			rows = append(rows, group.finding)
		}
		group.add(finding, addr)
	}
	return rows
}

func (g *docxNetworkPortFindingGroup) add(finding *HostInspectionFindingVO, addr string) {
	if findingSeverityWeight(finding.Severity) > findingSeverityWeight(g.finding.Severity) {
		g.finding.Severity = finding.Severity
		g.finding.ScoreDeduct = finding.ScoreDeduct
	}
	addr = docxDisplayListenAddr(addr)
	if addr != "" && !g.seen[addr] {
		g.seen[addr] = true
		g.addrs = append(g.addrs, addr)
		sort.SliceStable(g.addrs, func(i, j int) bool {
			return docxListenAddrOrder(g.addrs[i]) < docxListenAddrOrder(g.addrs[j])
		})
	}
	if len(g.addrs) == 0 {
		g.finding.CurrentValue = finding.CurrentValue
	} else {
		g.finding.CurrentValue = fmt.Sprintf("%s/%s %s", g.protocol, g.port, strings.Join(g.addrs, "、"))
	}
	if strings.TrimSpace(g.finding.Threshold) != "" {
		g.finding.Reason = fmt.Sprintf("%s：当前值为 %s，期望值为 %s。", g.finding.Title, g.finding.CurrentValue, g.finding.Threshold)
	} else {
		g.finding.Reason = fmt.Sprintf("%s：当前值为 %s。", g.finding.Title, g.finding.CurrentValue)
	}
}

func docxSensitivePortDisplayKey(finding *HostInspectionFindingVO) (string, string, string, string, bool) {
	if finding == nil || finding.CheckKey != "sensitive_port_exposed" {
		return "", "", "", "", false
	}
	protocol, port, addr, process := docxSensitivePortParts(finding)
	if protocol == "" || port == "" || addr == "" || !isUnspecifiedListenAddr(addr) {
		return "", "", "", "", false
	}
	key := strings.Join([]string{
		finding.CheckKey,
		finding.Title,
		finding.Category,
		finding.Threshold,
		finding.Suggestion,
		protocol,
		port,
		process,
	}, "\x00")
	return key, protocol, port, addr, true
}

func docxSensitivePortParts(finding *HostInspectionFindingVO) (string, string, string, string) {
	evidence, _ := finding.Evidence.(map[string]any)
	protocol := strings.ToLower(strings.TrimSpace(mapString(evidence, "protocol")))
	port := strings.TrimSpace(docxValue(evidence["port"]))
	if port == "-" {
		port = ""
	}
	addr := strings.TrimSpace(mapString(evidence, "listenAddr"))
	process := strings.TrimSpace(mapString(evidence, "processName"))
	if protocol != "" && port != "" && addr != "" {
		return protocol, port, addr, process
	}
	parts := strings.Fields(finding.CurrentValue)
	if len(parts) >= 2 {
		addr = firstNonEmptyString(addr, parts[1])
		protocolPort := strings.SplitN(parts[0], "/", 2)
		if len(protocolPort) == 2 {
			protocol = firstNonEmptyString(protocol, strings.ToLower(strings.TrimSpace(protocolPort[0])))
			port = firstNonEmptyString(port, strings.TrimSpace(protocolPort[1]))
		}
	}
	return protocol, port, addr, process
}

func cloneHostInspectionFindingVO(finding *HostInspectionFindingVO) *HostInspectionFindingVO {
	if finding == nil {
		return nil
	}
	cloned := *finding
	return &cloned
}

func docxDisplayListenAddr(addr string) string {
	addr = normalizeListenAddr(addr)
	if addr == "" {
		return "全部地址"
	}
	return addr
}

func docxListenAddrOrder(addr string) int {
	switch normalizeListenAddr(addr) {
	case "":
		return 0
	case "0.0.0.0":
		return 1
	case "::":
		return 2
	default:
		return 10
	}
}

func docxPriorityRows(findings []*HostInspectionFindingVO) [][]string {
	items := make([]*HostInspectionFindingVO, 0)
	for _, finding := range findings {
		if finding == nil || finding.Status != HostInspectionFindingStatusFailed {
			continue
		}
		if finding.Severity != HostInspectionSeverityCritical && finding.Severity != HostInspectionSeverityHigh {
			continue
		}
		items = append(items, finding)
	}
	sort.SliceStable(items, func(i, j int) bool {
		return findingSeverityWeight(items[i].Severity) > findingSeverityWeight(items[j].Severity)
	})
	rows := make([][]string, 0, len(items))
	for i, finding := range items {
		rows = append(rows, []string{
			fmt.Sprintf("%d", i+1),
			inspectionSeverityText(finding.Severity),
			inspectionCategoryText(finding.Category),
			finding.Title,
			finding.Suggestion,
			finding.Verify,
		})
	}
	return rows
}

func docxFindingRows(findings []*HostInspectionFindingVO) [][]string {
	rows := make([][]string, 0, len(findings))
	for _, finding := range findings {
		if finding == nil {
			continue
		}
		rows = append(rows, []string{
			inspectionSeverityText(finding.Severity),
			inspectionCategoryText(finding.Category),
			finding.Title,
			finding.CurrentValue,
			finding.Threshold,
			finding.Reason,
			finding.Impact,
			finding.Suggestion,
			finding.Verify,
			finding.Source,
		})
	}
	return rows
}

func docxFindingDetails(findings []*HostInspectionFindingVO) []docxrender.HostInspectionFindingDetail {
	rows := make([]docxrender.HostInspectionFindingDetail, 0, len(findings))
	for _, finding := range findings {
		if finding == nil {
			continue
		}
		rows = append(rows, docxrender.HostInspectionFindingDetail{
			Severity:     inspectionSeverityText(finding.Severity),
			Category:     inspectionCategoryText(finding.Category),
			Title:        finding.Title,
			CurrentValue: finding.CurrentValue,
			Threshold:    finding.Threshold,
			Reason:       finding.Reason,
			Impact:       finding.Impact,
			Suggestion:   finding.Suggestion,
			Verify:       finding.Verify,
			Source:       finding.Source,
		})
	}
	return rows
}

func docxResourceRows(items []*HostInspectionResourceItemVO) [][]string {
	rows := make([][]string, 0, len(items))
	for _, item := range items {
		if item == nil {
			continue
		}
		rows = append(rows, []string{item.Name, docxMetricValue(item.Value, item.Unit), item.Threshold, resourceStatusText(item.Status)})
	}
	return rows
}

func docxDiskRows(value any) [][]string {
	rows := make([][]string, 0)
	for _, item := range docxObjectRows(value) {
		mountPoint := docxValue(item["mountPoint"])
		if shared, _ := item["summaryMountPoint"].(string); shared != "" {
			mountPoint += "（共用 " + shared + "）"
		}
		rows = append(rows, []string{
			docxValue(item["device"]),
			mountPoint,
			docxValue(item["fstype"]),
			docxBytes(item["total"]),
			docxBytes(item["used"]),
			docxPercent(item["usage"]),
		})
	}
	return rows
}

func docxDiskAppendices(value any) []docxrender.InspectionAppendix {
	local := make([]map[string]any, 0)
	network := make([]map[string]any, 0)
	for _, item := range docxObjectRows(value) {
		device, _ := item["device"].(string)
		fsType, _ := item["fstype"].(string)
		if collector.DiskStorageType(device, fsType) == "network" {
			network = append(network, item)
		} else {
			local = append(local, item)
		}
	}
	result := make([]docxrender.InspectionAppendix, 0, 2)
	for _, group := range []struct {
		title string
		rows  []map[string]any
	}{{"本地文件系统", local}, {"网络文件系统（NFS / SMB）", network}} {
		if len(group.rows) > 0 {
			result = append(result, docxrender.InspectionAppendix{
				Title: group.title, Headers: []string{"设备", "挂载点", "文件系统", "总量", "已用", "使用率"}, Rows: docxDiskRows(group.rows),
			})
		}
	}
	return result
}

func docxNetworkRows(value any, findings []*HostInspectionFindingVO) [][]string {
	hints := networkRiskHints(findings)
	rows := make([][]string, 0)
	for _, item := range docxObjectRows(value) {
		protocol := docxValue(item["protocol"])
		port := docxValue(item["port"])
		addr := docxValue(item["listenAddr"])
		rows = append(rows, []string{
			protocol,
			addr,
			port,
			docxDisplayNameValue(item),
			docxrender.SafeText(docxValue(item["command"]), 300),
			docxValue(item["pid"]),
			firstNonEmptyString(hints[fmt.Sprintf("%s/%s %s", protocol, port, addr)], "-"),
		})
	}
	return rows
}

func docxProcessRows(value any) [][]string {
	rows := make([][]string, 0)
	for _, item := range docxObjectRows(value) {
		rows = append(rows, []string{
			docxValue(item["pid"]),
			docxDisplayNameValue(item),
			docxPercent(item["cpuPercent"]),
			docxPercent(item["memoryPercent"]),
			docxrender.SafeText(docxValue(item["command"]), 300),
		})
	}
	return rows
}

func docxKeyValueRows(items []*HostInspectionKeyValueVO) [][2]string {
	rows := make([][2]string, 0, len(items))
	for _, item := range items {
		if item == nil {
			continue
		}
		rows = append(rows, [2]string{item.Label, docxValue(item.Value)})
	}
	return rows
}

func docxAlertRows(value any) [][]string {
	rows := make([][]string, 0)
	for _, item := range docxObjectRows(value) {
		rows = append(rows, []string{
			docxValue(item["metric"]),
			inspectionSeverityText(docxValue(item["severity"])),
			docxValue(item["summary"]),
			docxValue(item["currentValue"]),
			docxValue(item["thresholdValue"]),
			docxValue(item["startsAt"]),
		})
	}
	return rows
}

func docxDataSourceRows(items []*HostInspectionDataSourceVO) [][]string {
	rows := make([][]string, 0, len(items))
	for _, item := range items {
		if item == nil {
			continue
		}
		rows = append(rows, []string{item.Name, sourceStatusText(item.Status), item.Time, item.Message})
	}
	return rows
}

func docxMissingRows(dataFreshness any, sources []*HostInspectionDataSourceVO) [][]string {
	rows := make([][]string, 0)
	for _, source := range sources {
		if source == nil || source.Status == "" || source.Status == "ok" {
			continue
		}
		rows = append(rows, []string{source.Name, fmt.Sprintf("%s：%s", sourceStatusText(source.Status), source.Message)})
	}
	if value, ok := dataFreshness.(map[string]any); ok {
		if message := mapString(value, "message"); strings.TrimSpace(message) != "" {
			rows = append(rows, []string{"报告可信度", message})
		}
	}
	if len(rows) == 0 {
		rows = append(rows, []string{"数据完整性", "未发现数据源缺失或过期。"})
	}
	return rows
}

func docxThresholdRows(snapshots ...*HostInspectionTemplateSnapshot) [][]string {
	if len(snapshots) > 0 && snapshots[0] != nil {
		s := snapshots[0]
		t := s.Thresholds
		return [][]string{
			{"执行模板", fmt.Sprintf("%s v%d / %s", s.Name, s.Version, s.RuleVersion), strings.Join(s.Categories, ", ")},
			{"CPU 当前值/窗口峰值", fmt.Sprintf("预警 >= %g%%，高风险 >= %g%%", t.CPUWarning, t.CPUHigh), "合并同一资源的异常"},
			{"内存当前值/窗口峰值", fmt.Sprintf("预警 >= %g%%，高风险 >= %g%%", t.MemoryWarning, t.MemoryHigh), "合并同一资源的异常"},
			{"磁盘/挂载点", fmt.Sprintf("预警 >= %g%%，高风险 >= %g%%", t.DiskWarning, t.DiskHigh), "按挂载点评估"},
			{"inode", fmt.Sprintf("预警 >= %g%%，高风险 >= %g%%", t.InodeWarning, t.InodeHigh), "指标窗口规则"},
			{"磁盘 IO", fmt.Sprintf("同采样点忙碌率 >= %g%% 且延迟 >= %gms", t.DiskBusyWarning, t.DiskAwaitWarningMS), "达到 busy 高阈值或 await 高阈值提升风险"},
			{"进程样本", fmt.Sprintf("CPU >= %g%% 或内存 >= %g%%", t.ProcessCPUWarning, t.ProcessMemoryWarning), "未采样进程不推断健康"},
			{"主机/库存时效性", fmt.Sprintf("%g 小时 / %g 小时", t.HostStaleHours, t.InventoryStaleHours), "缺失数据不判为通过"},
			{"Agent 心跳/库存", fmt.Sprintf("%g 秒 / %g 秒", t.AgentHeartbeatStaleSeconds, t.AgentInventoryStaleSeconds), "仅 Agent 主机适用"},
		}
	}
	return [][]string{
		{"CPU 当前使用率", "预警 >= 75%，高风险 >= 90%", "主机巡检资源规则"},
		{"内存当前使用率", "预警 >= 75%，高风险 >= 90%", "主机巡检资源规则"},
		{"磁盘当前使用率", "预警 >= 80%，高风险 >= 90%", "主机巡检资源规则"},
		{"CPU/内存/磁盘窗口峰值", "CPU/内存预警 75%，磁盘预警 80%；高风险 90%", "Prometheus 指标窗口规则"},
		{"敏感网络端口", "仅监听必要地址；公网主机监听 0.0.0.0/:: 提升风险级别", "主机巡检网络端口规则"},
		{"Top 进程资源占用", "CPU 或内存 >= 80%", "Agent 库存 Top 进程规则"},
		{"Agent 心跳/库存上报", "超过配置的过期秒数判定异常", "HostInspection 配置"},
	}
}

func docxBatchItemRows(items []*HostInspectionBatchItemVO, failedOnly bool) [][]string {
	rows := make([][]string, 0, len(items))
	for _, item := range items {
		if item == nil {
			continue
		}
		if failedOnly && item.Status != HostInspectionStatusFailed && item.Status != HostInspectionStatusTimeout && item.Status != HostInspectionStatusPartialFailed {
			continue
		}
		if failedOnly {
			rows = append(rows, []string{
				item.HostName,
				item.HostIP,
				inspectionStatusText(item.Status),
				fmt.Sprintf("%d", item.ReportID),
				item.ErrorMessage,
			})
			continue
		}
		rows = append(rows, []string{
			item.HostName,
			item.HostIP,
			inspectionStatusText(item.Status),
			inspectionRiskText(item.RiskLevel),
			fmt.Sprintf("%d", item.ReportID),
			fmt.Sprintf("%d", item.DurationMS),
			item.ErrorMessage,
		})
	}
	return rows
}

func docxDataConfidence(value any) string {
	data, _ := value.(map[string]any)
	level := mapString(data, "confidenceLevel")
	message := mapString(data, "message")
	if level == "" && message == "" {
		return "-"
	}
	return strings.TrimSpace(fmt.Sprintf("%s %s", confidenceLevelText(level), message))
}

func networkRiskHints(findings []*HostInspectionFindingVO) map[string]string {
	hints := make(map[string]string)
	for _, finding := range findings {
		if finding == nil || finding.CheckKey != "sensitive_port_exposed" {
			continue
		}
		hints[finding.CurrentValue] = finding.Title
	}
	return hints
}

func docxObjectRows(value any) []map[string]any {
	switch typed := value.(type) {
	case []map[string]any:
		return typed
	case []any:
		rows := make([]map[string]any, 0, len(typed))
		for _, item := range typed {
			if row, ok := item.(map[string]any); ok {
				rows = append(rows, row)
			}
		}
		return rows
	case map[string]any:
		return []map[string]any{typed}
	default:
		return nil
	}
}

func docxValue(value any) string {
	if value == nil {
		return "-"
	}
	switch typed := value.(type) {
	case string:
		if strings.TrimSpace(typed) == "" {
			return "-"
		}
		return typed
	case json.Number:
		return typed.String()
	case float64:
		if math.Trunc(typed) == typed {
			return fmt.Sprintf("%.0f", typed)
		}
		return fmt.Sprintf("%.2f", typed)
	case float32:
		return docxValue(float64(typed))
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return fmt.Sprint(typed)
	case bool:
		if typed {
			return "是"
		}
		return "否"
	case map[string]any, []any:
		data, _ := json.Marshal(typed)
		return string(data)
	default:
		text := strings.TrimSpace(fmt.Sprint(typed))
		if text == "" {
			return "-"
		}
		return text
	}
}

func docxDisplayNameValue(item map[string]any) string {
	return firstNonEmptyString(docxValue(item["displayName"]), docxValue(item["processName"]), docxValue(item["name"]))
}

func docxMetricValue(value any, unit string) string {
	text := docxValue(value)
	if text == "-" || strings.TrimSpace(unit) == "" {
		return text
	}
	return strings.TrimSpace(text + " " + unit)
}

func docxPercent(value any) string {
	num := floatFromAny(value)
	if num <= 0 && docxValue(value) == "-" {
		return "-"
	}
	return fmt.Sprintf("%.2f%%", num)
}

func docxBytes(value any) string {
	num := floatFromAny(value)
	if num <= 0 {
		return "-"
	}
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	size := num
	index := 0
	for size >= 1024 && index < len(units)-1 {
		size /= 1024
		index++
	}
	precision := 1
	if index == 0 {
		precision = 0
	}
	return fmt.Sprintf("%.*f %s", precision, size, units[index])
}

func findingSeverityWeight(severity string) int {
	switch strings.ToLower(severity) {
	case HostInspectionSeverityCritical:
		return 4
	case HostInspectionSeverityHigh:
		return 3
	case HostInspectionSeverityWarning:
		return 2
	default:
		return 1
	}
}

func inspectionSeverityText(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case HostInspectionSeverityCritical:
		return "严重"
	case HostInspectionSeverityHigh:
		return "高危"
	case HostInspectionSeverityWarning:
		return "预警"
	case HostInspectionSeverityInfo:
		return "信息"
	default:
		return firstNonEmptyString(value, "-")
	}
}

func inspectionRiskText(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case HostInspectionRiskCritical:
		return "严重"
	case HostInspectionRiskHigh:
		return "高风险"
	case HostInspectionRiskMedium:
		return "中风险"
	case HostInspectionRiskLow:
		return "低风险"
	case "unknown":
		return "未完整评估"
	default:
		return firstNonEmptyString(value, "-")
	}
}

func inspectionStatusText(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case HostInspectionStatusPending:
		return "等待中"
	case HostInspectionStatusRunning:
		return "巡检中"
	case HostInspectionStatusSuccess:
		return "成功"
	case HostInspectionStatusPartialFailed:
		return "部分失败"
	case HostInspectionStatusFailed:
		return "失败"
	case HostInspectionStatusTimeout:
		return "超时"
	case HostInspectionStatusCanceled:
		return "已取消"
	default:
		return firstNonEmptyString(value, "-")
	}
}

func sourceStatusText(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "ok":
		return "可用"
	case "stale":
		return "过期"
	case "missing":
		return "缺失"
	case "skipped":
		return "跳过"
	case "partial":
		return "部分可用"
	case "partial_failed":
		return "部分失败"
	default:
		return firstNonEmptyString(value, "-")
	}
}

func resourceStatusText(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "success":
		return "正常"
	case "warning":
		return "预警"
	case "danger":
		return "高风险"
	case "info":
		return "无数据"
	default:
		return firstNonEmptyString(value, "-")
	}
}

func confidenceLevelText(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "high":
		return "高可信"
	case "medium":
		return "中可信"
	case "low":
		return "低可信"
	case "unknown":
		return "未知可信度"
	default:
		return firstNonEmptyString(value, "-")
	}
}

func buildHostInspectionBatchDocx(summary *HostInspectionBatchSummaryVO) docxrender.HostInspectionBatch {
	if summary == nil {
		return docxrender.HostInspectionBatch{}
	}
	return docxrender.HostInspectionBatch{
		BatchNo:                summary.BatchNo,
		BatchName:              summary.BatchName,
		CollectMode:            summary.CollectMode,
		MetricWindow:           summary.MetricWindow,
		Status:                 inspectionStatusText(summary.Status),
		TotalHosts:             summary.TotalHosts,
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
		Conclusion:             summary.Conclusion,
		OperatorName:           summary.OperatorName,
		StartedAt:              summary.StartedAt,
		FinishedAt:             summary.FinishedAt,
		DurationMS:             summary.DurationMS,
		HostRows:               docxBatchHostSummaryRows(summary.Hosts),
		PriorityRows:           docxBatchPriorityRows(summary.PriorityFindings),
		CommonIssueRows:        docxBatchCommonIssueRows(summary.CommonIssues),
		CategoryRows:           docxBatchCategoryRows(summary.CategorySummaries),
		FailedRows:             docxBatchFailedRows(summary.FailedItems),
		DataSourceRows:         docxBatchDataSourceRows(summary.DataSourceRows),
	}
}

func docxOptionalFloat(value *float64) string {
	if value == nil {
		return "-"
	}
	return fmt.Sprintf("%.1f", *value)
}

func docxOptionalInt(value *int) string {
	if value == nil {
		return "-"
	}
	return fmt.Sprintf("%d", *value)
}

func docxBatchHostSummaryRows(items []*HostInspectionHostSummaryVO) [][]string {
	rows := make([][]string, 0, len(items))
	for _, item := range items {
		if item == nil {
			continue
		}
		rows = append(rows, []string{
			item.HostName,
			item.HostIP,
			inspectionStatusText(item.Status),
			inspectionRiskText(item.RiskLevel),
			fmt.Sprintf("%d", item.CriticalCount),
			fmt.Sprintf("%d", item.HighCount),
			fmt.Sprintf("%d", item.WarningCount),
			strings.Join(item.MainIssues, "；"),
			sourceStatusText(firstNonEmptyString(item.DataSourceStatus, "-")),
			fmt.Sprintf("%d", item.ReportID),
		})
	}
	return rows
}

func docxBatchPriorityRows(items []*HostInspectionPriorityFindingVO) [][]string {
	rows := make([][]string, 0, len(items))
	for _, item := range items {
		if item == nil {
			continue
		}
		rows = append(rows, []string{
			item.HostName,
			item.HostIP,
			inspectionSeverityText(item.Severity),
			inspectionCategoryText(item.Category),
			item.Title,
			item.CurrentValue,
			item.Threshold,
			item.Suggestion,
		})
	}
	return rows
}

func docxBatchCommonIssueRows(items []*HostInspectionCommonIssueVO) [][]string {
	rows := make([][]string, 0, len(items))
	for _, item := range items {
		if item == nil {
			continue
		}
		rows = append(rows, []string{
			item.CheckKey,
			item.Title,
			inspectionSeverityText(item.Severity),
			fmt.Sprintf("%d", item.HostCount),
			fmt.Sprintf("%d", item.FindingCount),
			strings.Join(item.HostExamples, "、"),
			item.Suggestion,
		})
	}
	return rows
}

func docxBatchCategoryRows(items []*HostInspectionCategorySummaryVO) [][]string {
	rows := make([][]string, 0, len(items))
	for _, item := range items {
		if item == nil {
			continue
		}
		rows = append(rows, []string{
			firstNonEmptyString(item.CategoryName, inspectionCategoryText(item.Category)),
			fmt.Sprintf("%d", item.AffectedHosts),
			fmt.Sprintf("%d", item.CriticalCount),
			fmt.Sprintf("%d", item.HighCount),
			fmt.Sprintf("%d", item.WarningCount),
			item.Summary,
			strings.Join(item.Examples, "；"),
		})
	}
	return rows
}

func docxBatchFailedRows(items []*HostInspectionFailedItemVO) [][]string {
	rows := make([][]string, 0, len(items))
	for _, item := range items {
		if item == nil {
			continue
		}
		rows = append(rows, []string{
			item.HostName,
			item.HostIP,
			inspectionStatusText(item.Status),
			fmt.Sprintf("%d", item.ReportID),
			item.ErrorMessage,
		})
	}
	return rows
}

func docxBatchDataSourceRows(items []*HostInspectionBatchDataSourceSummaryVO) [][]string {
	rows := make([][]string, 0, len(items))
	for _, item := range items {
		if item == nil {
			continue
		}
		rows = append(rows, []string{
			item.Status,
			fmt.Sprintf("%d", item.Count),
			item.Remark,
		})
	}
	return rows
}

func writeFindingsSheet(f *excelize.File, sheet string, findings []*HostInspectionFindingVO) {
	_, _ = f.NewSheet(sheet)
	header := []any{"类别", "检查项", "标题", "级别", "状态", "当前值", "阈值", "判断依据", "影响", "建议", "验证方式", "数据来源", "采集时间"}
	_ = f.SetSheetRow(sheet, "A1", &header)
	for i, finding := range findings {
		row := []any{finding.Category, finding.CheckKey, finding.Title, finding.Severity, finding.Status, finding.CurrentValue, finding.Threshold, finding.Reason, finding.Impact, finding.Suggestion, finding.Verify, finding.Source, finding.CollectedAt}
		_ = f.SetSheetRow(sheet, fmt.Sprintf("A%d", i+2), &row)
	}
	_ = f.AutoFilter(sheet, "A1:M1", nil)
}

func writePrioritySheet(f *excelize.File, sheet string, findings []*HostInspectionFindingVO) {
	_, _ = f.NewSheet(sheet)
	header := []any{"优先级", "级别", "类别", "风险项", "建议处理动作", "验证方式"}
	_ = f.SetSheetRow(sheet, "A1", &header)
	rowIndex := 2
	for _, finding := range findings {
		if finding.Status != HostInspectionFindingStatusFailed {
			continue
		}
		if finding.Severity != HostInspectionSeverityCritical && finding.Severity != HostInspectionSeverityHigh {
			continue
		}
		row := []any{rowIndex - 1, finding.Severity, finding.Category, finding.Title, finding.Suggestion, finding.Verify}
		_ = f.SetSheetRow(sheet, fmt.Sprintf("A%d", rowIndex), &row)
		rowIndex++
	}
	_ = f.AutoFilter(sheet, "A1:F1", nil)
}

func writeObjectSheet(f *excelize.File, sheet string, value any) {
	_, _ = f.NewSheet(sheet)
	_ = f.SetSheetRow(sheet, "A1", &[]any{"内容"})
	data, _ := json.MarshalIndent(value, "", "  ")
	text := sanitizeInspectionText(string(data))
	if len([]rune(text)) > 30000 {
		text = string([]rune(text)[:30000]) + "..."
	}
	_ = f.SetCellValue(sheet, "A2", text)
}

func writeBatchItemsSheet(f *excelize.File, sheet string, items []*HostInspectionBatchItemVO) {
	_, _ = f.NewSheet(sheet)
	header := []any{"主机名", "IP", "状态", "风险等级", "报告ID", "耗时(ms)", "错误"}
	_ = f.SetSheetRow(sheet, "A1", &header)
	for i, item := range items {
		row := []any{item.HostName, item.HostIP, item.Status, inspectionRiskText(item.RiskLevel), item.ReportID, item.DurationMS, item.ErrorMessage}
		_ = f.SetSheetRow(sheet, fmt.Sprintf("A%d", i+2), &row)
	}
	_ = f.AutoFilter(sheet, "A1:G1", nil)
}

func writeFailedHostsSheet(f *excelize.File, sheet string, items []*HostInspectionBatchItemVO) {
	_, _ = f.NewSheet(sheet)
	header := []any{"主机名", "IP", "状态", "报告ID", "错误"}
	_ = f.SetSheetRow(sheet, "A1", &header)
	rowIndex := 2
	for _, item := range items {
		if item.Status != HostInspectionStatusFailed && item.Status != HostInspectionStatusTimeout && item.Status != HostInspectionStatusPartialFailed {
			continue
		}
		row := []any{item.HostName, item.HostIP, item.Status, item.ReportID, item.ErrorMessage}
		_ = f.SetSheetRow(sheet, fmt.Sprintf("A%d", rowIndex), &row)
		rowIndex++
	}
	_ = f.AutoFilter(sheet, "A1:E1", nil)
}

func writeStreamFindingSheet(f *excelize.File, sheet string, findings []*HostInspectionFinding, severity string) {
	_, _ = f.NewSheet(sheet)
	writer, err := f.NewStreamWriter(sheet)
	if err != nil {
		return
	}
	_ = writer.SetRow("A1", []any{"报告ID", "主机ID", "类别", "检查项", "标题", "级别", "状态", "当前值", "阈值", "判断依据", "影响", "建议", "验证方式", "数据来源", "采集时间"})
	rowIndex := 2
	for _, finding := range findings {
		if severity != "" && !strings.EqualFold(finding.Severity, severity) {
			continue
		}
		reason, impact, verify, source, collectedAt := extractFindingEvidenceFields(decodeInspectionJSON(finding.EvidenceJSON))
		cell, _ := excelize.CoordinatesToCellName(1, rowIndex)
		_ = writer.SetRow(cell, []any{finding.ReportID, finding.HostID, finding.Category, finding.CheckKey, finding.Title, finding.Severity, finding.Status, finding.CurrentValue, finding.Threshold, reason, impact, finding.Suggestion, verify, source, collectedAt})
		rowIndex++
	}
	_ = writer.Flush()
	_ = f.AutoFilter(sheet, "A1:O1", nil)
}

type inspectionExportColumn struct {
	Header string
	Key    string
}

func writeDataSourcesSheet(f *excelize.File, sheet string, items []*HostInspectionDataSourceVO) {
	_, _ = f.NewSheet(sheet)
	header := []any{"数据源", "状态", "采集时间", "说明"}
	_ = f.SetSheetRow(sheet, "A1", &header)
	for i, item := range items {
		row := []any{item.Name, item.Status, item.Time, item.Message}
		_ = f.SetSheetRow(sheet, fmt.Sprintf("A%d", i+2), &row)
	}
	_ = f.AutoFilter(sheet, "A1:D1", nil)
}

func writeResourceItemsSheet(f *excelize.File, sheet string, items []*HostInspectionResourceItemVO) {
	_, _ = f.NewSheet(sheet)
	header := []any{"指标", "当前值", "单位", "阈值", "状态"}
	_ = f.SetSheetRow(sheet, "A1", &header)
	for i, item := range items {
		row := []any{item.Name, excelCellValue(item.Value), item.Unit, item.Threshold, item.Status}
		_ = f.SetSheetRow(sheet, fmt.Sprintf("A%d", i+2), &row)
	}
	_ = f.AutoFilter(sheet, "A1:E1", nil)
}

func writeKeyValueSheet(f *excelize.File, sheet string, items []*HostInspectionKeyValueVO) {
	_, _ = f.NewSheet(sheet)
	header := []any{"字段", "值"}
	_ = f.SetSheetRow(sheet, "A1", &header)
	for i, item := range items {
		row := []any{item.Label, excelCellValue(item.Value)}
		_ = f.SetSheetRow(sheet, fmt.Sprintf("A%d", i+2), &row)
	}
	_ = f.AutoFilter(sheet, "A1:B1", nil)
}

func writeAnyTableSheet(f *excelize.File, sheet string, value any, columns []inspectionExportColumn) {
	_, _ = f.NewSheet(sheet)
	header := make([]any, 0, len(columns))
	for _, column := range columns {
		header = append(header, column.Header)
	}
	_ = f.SetSheetRow(sheet, "A1", &header)
	for i, item := range inspectionExportRows(value) {
		row := make([]any, 0, len(columns))
		for _, column := range columns {
			row = append(row, excelCellValue(inspectionExportValue(item, column.Key)))
		}
		_ = f.SetSheetRow(sheet, fmt.Sprintf("A%d", i+2), &row)
	}
	if len(columns) > 0 {
		last, _ := excelize.ColumnNumberToName(len(columns))
		_ = f.AutoFilter(sheet, fmt.Sprintf("A1:%s1", last), nil)
	}
}

func inspectionExportValue(item map[string]any, key string) any {
	if key == "monitorObject" {
		return firstNonEmptyAny(item[key], item["resourceKey"])
	}
	if key == "status" {
		if status, ok := item[key].(string); ok && (status == HostInspectionCheckPassed || status == HostInspectionCheckFailed || status == HostInspectionCheckSkipped || status == HostInspectionCheckNotApplicable) {
			return inspectionCheckStatusText(status)
		}
	}
	if key == "displayName" {
		return firstNonEmptyAny(item["displayName"], item["processName"], item["name"])
	}
	return item[key]
}

func firstNonEmptyAny(values ...any) any {
	for _, value := range values {
		if strings.TrimSpace(docxValue(value)) != "" && docxValue(value) != "-" {
			return value
		}
	}
	return nil
}

func writeHostFindingSummarySheet(f *excelize.File, sheet string, items []*HostInspectionBatchItemVO, findings []*HostInspectionFinding) {
	_, _ = f.NewSheet(sheet)
	header := []any{"主机ID", "主机名", "IP", "风险等级", "Critical", "High", "Warning", "Info"}
	_ = f.SetSheetRow(sheet, "A1", &header)
	countsByHost := make(map[uint]inspectionFindingCounts)
	for _, finding := range findings {
		counts := countsByHost[finding.HostID]
		counts.Total++
		switch finding.Severity {
		case HostInspectionSeverityCritical:
			counts.Critical++
		case HostInspectionSeverityHigh:
			counts.High++
		case HostInspectionSeverityWarning:
			counts.Warning++
		default:
			counts.Info++
		}
		countsByHost[finding.HostID] = counts
	}
	for i, item := range items {
		counts := countsByHost[item.HostID]
		row := []any{item.HostID, item.HostName, item.HostIP, inspectionRiskText(item.RiskLevel), counts.Critical, counts.High, counts.Warning, counts.Info}
		_ = f.SetSheetRow(sheet, fmt.Sprintf("A%d", i+2), &row)
	}
	_ = f.AutoFilter(sheet, "A1:H1", nil)
}

func writeCategorySummarySheet(f *excelize.File, sheet string, findings []*HostInspectionFinding) {
	_, _ = f.NewSheet(sheet)
	header := []any{"类别", "Critical", "High", "Warning", "Info", "合计"}
	_ = f.SetSheetRow(sheet, "A1", &header)
	countsByCategory := make(map[string]inspectionFindingCounts)
	categories := make([]string, 0)
	for _, finding := range findings {
		if _, ok := countsByCategory[finding.Category]; !ok {
			categories = append(categories, finding.Category)
		}
		counts := countsByCategory[finding.Category]
		counts.Total++
		switch finding.Severity {
		case HostInspectionSeverityCritical:
			counts.Critical++
		case HostInspectionSeverityHigh:
			counts.High++
		case HostInspectionSeverityWarning:
			counts.Warning++
		default:
			counts.Info++
		}
		countsByCategory[finding.Category] = counts
	}
	for i, category := range categories {
		counts := countsByCategory[category]
		row := []any{category, counts.Critical, counts.High, counts.Warning, counts.Info, counts.Total}
		_ = f.SetSheetRow(sheet, fmt.Sprintf("A%d", i+2), &row)
	}
	_ = f.AutoFilter(sheet, "A1:F1", nil)
}

func writeCheckKeyFindingSheet(f *excelize.File, sheet string, findings []*HostInspectionFinding, keys ...string) {
	keySet := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		keySet[key] = struct{}{}
	}
	filtered := make([]*HostInspectionFinding, 0)
	for _, finding := range findings {
		if _, ok := keySet[finding.CheckKey]; ok {
			filtered = append(filtered, finding)
		}
	}
	writeStreamFindingSheet(f, sheet, filtered, "")
}

func inspectionExportRows(value any) []map[string]any {
	list, ok := value.([]any)
	if !ok {
		return nil
	}
	rows := make([]map[string]any, 0, len(list))
	for _, item := range list {
		if row, ok := item.(map[string]any); ok {
			rows = append(rows, row)
		}
	}
	return rows
}

func excelCellValue(value any) any {
	if value == nil {
		return ""
	}
	switch v := value.(type) {
	case map[string]any, []any:
		data, _ := json.Marshal(v)
		text := sanitizeInspectionText(string(data))
		if len([]rune(text)) > 30000 {
			text = string([]rune(text)[:30000]) + "..."
		}
		return text
	default:
		return value
	}
}

func inspectionCheckStatusText(status string) string {
	switch status {
	case HostInspectionCheckPassed:
		return "正常"
	case HostInspectionCheckFailed:
		return "异常"
	case HostInspectionCheckNotApplicable:
		return "不适用"
	default:
		return "数据不足"
	}
}
func docxInspectionCheckRows(checks []HostInspectionCheckResult) [][]string {
	rows := make([][]string, 0, len(checks))
	for _, c := range checks {
		rows = append(rows, []string{c.Title, firstNonEmptyString(c.MonitorObject, c.ResourceKey), inspectionCheckResultStatus(c), firstNonEmptyString(c.CurrentValue, "—"), firstNonEmptyString(c.Threshold, "—"), c.Reason, formatTimePtr(c.CollectedAt)})
	}
	return rows
}
