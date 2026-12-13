package docx

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const hostInspectionReportBrand = "opscenter"

type ReportMetaItem struct {
	Label string
	Value string
}

type ReportCallout struct {
	Tone  string
	Title string
	Body  string
}

type ReportKPICard struct {
	Label   string
	Value   string
	Subtext string
	Tone    string
}

type ReportChartSegment struct {
	Label string
	Value int
	Color string
}

type ReportBarItem struct {
	Label   string
	Value   float64
	Display string
	Color   string
}

type ReportResourceBar struct {
	Host   string
	CPU    float64
	Memory float64
	Disk   float64
}

type BatchComparisonSummary struct {
	ComparableHosts int
	FirstHosts      int
	NewCount        int
	PersistentCount int
	ResolvedCount   int
	UnknownCount    int
	Note            string
	Headers         []string
	Rows            [][]string
}

type HostInspectionReport struct {
	BrandName        string
	TriggerType      string
	DurationText     string
	ConclusionBox    ReportCallout
	KPICards         []ReportKPICard
	CheckSegments    []ReportChartSegment
	ResourceBars     []ReportBarItem
	Comparison       *BatchComparisonSummary
	ResourceTable    InspectionAppendix
	PriorityTable    InspectionAppendix
	DataCredibilityTable InspectionAppendix
	DataGapNote      string
	ThresholdTable   InspectionAppendix
	TaskMetaTable    InspectionAppendix

	BasicInformation  InspectionAppendix
	Overview          InspectionAppendix
	CheckTotals       InspectionAppendix
	AlertTotals       InspectionAppendix
	MonitoringTables  []InspectionAppendix
	CheckSections     []InspectionAppendix
	TemplateName      string
	Period            string
	CheckSummary      string
	HistorySummary    string
	HistoryUpdatedAt  string
	AlertEvidenceRows [][]string
	Appendices        []InspectionAppendix

	ReportNo             string
	HostName             string
	HostIP               string
	GroupName            string
	CollectMode          string
	MetricWindow         string
	Status               string
	RiskLevel            string
	RiskLevelExplanation string
	GeneratedAt          string
	OperatorName         string
	Summary              string
	FindingTotal         int
	CriticalCount        int
	HighCount            int
	WarningCount         int
	InfoCount            int
	DataConfidence       string

	PriorityRows    [][]string
	FindingRows     [][]string
	FindingDetails  []HostInspectionFindingDetail
	ResourceRows    [][]string
	DiskRows        [][]string
	NetworkRows     [][]string
	ProcessRows     [][]string
	AgentRows       [][2]string
	AlertRows       [][]string
	DataSourceRows  [][]string
	MissingRows     [][]string
	CheckRows       [][]string
	ThresholdRows   [][]string
	RawSummaryValue any
}

type HostInspectionFindingDetail struct {
	Severity     string
	Category     string
	Title        string
	CurrentValue string
	Threshold    string
	Reason       string
	Impact       string
	Suggestion   string
	Verify       string
	Source       string
}

type HostInspectionBatch struct {
	BrandName               string
	TriggerType             string
	GeneratedAt             string
	DurationText            string
	Remark                  string
	ConclusionBox           ReportCallout
	KPICards                []ReportKPICard
	HealthSegments          []ReportChartSegment
	CategoryBars            []ReportBarItem
	ResourceTopBars         []ReportResourceBar
	Comparison              *BatchComparisonSummary
	GroupTable              InspectionAppendix
	CommonIssueTable        InspectionAppendix
	CategoryTable           InspectionAppendix
	PriorityTable           InspectionAppendix
	FailedTable             InspectionAppendix
	DataGapTable            InspectionAppendix
	ResourceTable           InspectionAppendix
	MonitoringCoverageTable InspectionAppendix
	MonitoringCoverageNote  string
	DataCredibilityTable    InspectionAppendix
	DataGapNote             string
	ThresholdTable          InspectionAppendix
	TaskMetaTable           InspectionAppendix

	HostTable         InspectionAppendix
	ExceptionTable    InspectionAppendix
	AlertTable        InspectionAppendix
	Overview          InspectionAppendix
	CheckTotals       InspectionAppendix
	AlertTotals       InspectionAppendix
	MonitoringTables  []InspectionAppendix
	TemplateName      string
	Period            string
	CheckSummary      string
	HistorySummary    string
	HistoryUpdatedAt  string
	AlertEvidenceRows [][]string
	Appendices        []InspectionAppendix

	AlertRows [][]string
	CheckRows [][]string

	BatchNo                string
	BatchName              string
	CollectMode            string
	MetricWindow           string
	Status                 string
	TotalHosts             int
	SuccessCount           int
	PartialCount           int
	FailedCount            int
	TimeoutCount           int
	CanceledCount          int
	UnfinishedCount        int
	SkippedCount           int
	EvaluatedHostCount     int
	HighestRiskLevel       string
	RiskHostCount          int
	ActionableFindingTotal int
	CriticalCount          int
	HighCount              int
	WarningCount           int
	DataSourcePartialHosts int
	DataSourceMissingHosts int
	Conclusion             string
	OperatorName           string
	StartedAt              string
	FinishedAt             string
	DurationMS             int64
	ErrorMessage           string
	HostRows               [][]string
	PriorityRows           [][]string
	CommonIssueRows        [][]string
	CategoryRows           [][]string
	FailedRows             [][]string
	DataSourceRows         [][]string
}

type InspectionAppendix struct {
	Title       string
	CollectedAt string
	Note        string
	Headers     []string
	Rows        [][]string
}

func cnSectionNum(n int) string {
	nums := []string{"一", "二", "三", "四", "五", "六", "七", "八", "九", "十"}
	if n >= 1 && n <= len(nums) {
		return nums[n-1]
	}
	return fmt.Sprint(n)
}

func RenderHostInspectionReport(report HostInspectionReport) ([]byte, error) {
	host := report.HostName
	if host == "" {
		host = report.HostIP
	}
	if report.HostIP != "" && report.HostIP != host && !strings.Contains(host, report.HostIP) {
		host += "  (" + report.HostIP + ")"
	}
	doc := newBrandedInspectionDocument(report.BrandName, "主机巡检报告", report.ReportNo, firstNonEmpty(report.HostIP, report.HostName), time.Now())
	metaParts := []string{}
	if report.ReportNo != "" {
		metaParts = append(metaParts, "报告编号 "+report.ReportNo)
	}
	if report.GeneratedAt != "" {
		metaParts = append(metaParts, "巡检时间 "+report.GeneratedAt)
	}
	if report.TemplateName != "" {
		metaParts = append(metaParts, "模板 "+report.TemplateName)
	}
	if report.Period != "" {
		metaParts = append(metaParts, "统计周期 "+report.Period)
	}
	if report.OperatorName != "" {
		metaParts = append(metaParts, "发起人 "+report.OperatorName)
	}
	inspectionBanner(doc, report.BrandName, "主机巡检报告", firstNonEmpty(host, "目标主机"), strings.Join(metaParts, "  |  "))
	if report.ConclusionBox.Title != "" || report.ConclusionBox.Body != "" {
		inspectionCallout(doc, report.ConclusionBox)
	}
	if len(report.KPICards) > 0 {
		inspectionKPICards(doc, report.KPICards)
	} else if len(report.Overview.Headers) > 0 {
		compactInspectionTable(doc, report.Overview.Headers, report.Overview.Rows)
		inspectionTableGap(doc)
		if len(report.CheckTotals.Headers) > 0 {
			compactInspectionTable(doc, report.CheckTotals.Headers, report.CheckTotals.Rows)
			inspectionTableGap(doc)
		}
	} else if report.CheckSummary != "" {
		inspectionParagraph(doc, report.CheckSummary)
	}

	secIdx := 0
	nextSec := func() string {
		secIdx++
		return cnSectionNum(secIdx)
	}

	if len(report.BasicInformation.Rows) > 0 {
		inspectionSectionHeading(doc, nextSec(), "主机基本信息与资源水位")
		inspectionSubHeading(doc, "主机基本信息")
		compactInspectionTable(doc, report.BasicInformation.Headers, report.BasicInformation.Rows)
		if len(report.ResourceTable.Rows) > 0 {
			inspectionSubHeading(doc, "核心资源与周期峰值水位")
			compactInspectionTable(doc, report.ResourceTable.Headers, report.ResourceTable.Rows)
		}
	} else if len(report.ResourceTable.Rows) > 0 {
		inspectionSectionHeading(doc, nextSec(), "核心资源与周期峰值水位")
		compactInspectionTable(doc, report.ResourceTable.Headers, report.ResourceTable.Rows)
	}

	if report.Comparison != nil && (len(report.Comparison.Rows) > 0 || report.Comparison.Note != "") {
		inspectionSectionHeading(doc, nextSec(), "较上次巡检变化")
		if report.Comparison.Note != "" {
			inspectionParagraph(doc, report.Comparison.Note)
		}
		if len(report.Comparison.Rows) > 0 {
			compactInspectionTable(doc, report.Comparison.Headers, report.Comparison.Rows)
		}
	}

	if len(report.PriorityTable.Rows) > 0 {
		inspectionSectionHeading(doc, nextSec(), "重点风险与处置建议")
		compactInspectionTable(doc, report.PriorityTable.Headers, report.PriorityTable.Rows)
	}

	hasMonitor := false
	for i := range report.MonitoringTables {
		if i <= 1 {
			hasMonitor = true
			break
		}
	}
	if hasMonitor || len(report.AlertTotals.Headers) > 0 || len(report.AlertRows) > 0 || report.HistorySummary != "" {
		inspectionSectionHeading(doc, nextSec(), "监控规则与周期告警")
		for i, table := range report.MonitoringTables {
			if i > 1 {
				continue
			}
			inspectionSubHeading(doc, table.Title)
			compactInspectionTable(doc, table.Headers, table.Rows)
		}
		inspectionSubHeading(doc, "告警记录")
		if len(report.AlertTotals.Headers) > 0 {
			compactInspectionTable(doc, report.AlertTotals.Headers, report.AlertTotals.Rows)
			inspectionTableGap(doc)
		} else if report.HistorySummary != "" {
			inspectionParagraph(doc, report.HistorySummary)
		}
		if len(report.AlertRows) > 0 || len(report.AlertTotals.Headers) == 0 {
			compactInspectionTable(doc, []string{"编号", "告警名称 / 监控对象", "触发值 / 阈值", "恢复值 / 阈值", "发现时间", "恢复 / 关闭时间", "周期内持续", "状态"}, numberedInspectionRows(report.AlertRows))
		} else {
			inspectionNoteParagraph(doc, "本统计周期内未触发告警记录。")
		}
	} else {
		inspectionHeading(doc, "告警记录")
		compactInspectionTable(doc, []string{"编号", "告警名称 / 监控对象", "触发值 / 阈值", "恢复值 / 阈值", "发现时间", "恢复 / 关闭时间", "周期内持续", "状态"}, numberedInspectionRows(report.AlertRows))
	}

	if len(report.CheckSections) > 0 {
		inspectionSectionHeading(doc, nextSec(), "逐项巡检明细")
		for _, section := range report.CheckSections {
			inspectionSubHeading(doc, section.Title)
			if section.CollectedAt != "" {
				inspectionNoteParagraph(doc, "采集时间  "+section.CollectedAt)
			}
			if section.Note != "" {
				inspectionNoteParagraph(doc, section.Note)
			}
			compactInspectionTable(doc, section.Headers, section.Rows)
		}
	} else {
		inspectionSectionHeading(doc, nextSec(), "基础巡检")
		compactInspectionTable(doc, []string{"序号", "检查项目", "监控对象", "检测结果", "判定标准", "状态"}, numberedInspectionRows(report.CheckRows))
	}

	hasExtraMon := len(report.MonitoringTables) > 2
	if hasExtraMon || len(report.Appendices) > 0 {
		inspectionSectionHeading(doc, nextSec(), "扩展监控与明细附录")
		for i, table := range report.MonitoringTables {
			if i <= 1 {
				continue
			}
			inspectionSubHeading(doc, table.Title)
			compactInspectionTable(doc, table.Headers, table.Rows)
		}
		for _, appendix := range report.Appendices {
			inspectionSubHeading(doc, appendix.Title)
			if appendix.Note != "" {
				inspectionNoteParagraph(doc, appendix.Note)
			}
			compactInspectionTable(doc, appendix.Headers, appendix.Rows)
		}
	}

	if len(report.DataCredibilityTable.Rows) > 0 || len(report.ThresholdTable.Rows) > 0 {
		inspectionSectionHeading(doc, nextSec(), "数据可信度与巡检口径")
		if len(report.DataCredibilityTable.Rows) > 0 {
			inspectionSubHeading(doc, "数据源完整性")
			compactInspectionTable(doc, report.DataCredibilityTable.Headers, report.DataCredibilityTable.Rows)
			if report.DataGapNote != "" {
				inspectionNoteParagraph(doc, report.DataGapNote)
			}
		}
		if len(report.ThresholdTable.Rows) > 0 {
			inspectionSubHeading(doc, "判定阈值标准")
			compactInspectionTable(doc, report.ThresholdTable.Headers, report.ThresholdTable.Rows)
		}
	}
	if len(report.KPICards) > 0 || report.BrandName != "" {
		inspectionSignOff(doc, report.OperatorName, report.GeneratedAt)
	}
	return doc.Bytes()
}

func RenderHostInspectionBatch(batch HostInspectionBatch) ([]byte, error) {
	doc := newBrandedInspectionDocument(batch.BrandName, "主机巡检汇总报告", batch.BatchNo, fmt.Sprintf("%d 台主机", batch.TotalHosts), time.Now())
	metaParts := []string{}
	if batch.BatchNo != "" {
		metaParts = append(metaParts, "批次编号 "+batch.BatchNo)
	}
	if at := firstNonEmpty(batch.GeneratedAt, batch.FinishedAt); at != "" {
		metaParts = append(metaParts, "巡检时间 "+at)
	}
	if batch.TemplateName != "" {
		metaParts = append(metaParts, "模板 "+batch.TemplateName)
	}
	if batch.Period != "" {
		metaParts = append(metaParts, "统计周期 "+batch.Period)
	}
	if batch.OperatorName != "" {
		metaParts = append(metaParts, "发起人 "+batch.OperatorName)
	}
	if batch.DurationText != "" {
		metaParts = append(metaParts, "耗时 "+batch.DurationText)
	}
	inspectionBanner(doc, batch.BrandName, "主机巡检汇总报告", firstNonEmpty(batch.BatchName, fmt.Sprintf("纳管主机批量健康巡检（共 %d 台）", batch.TotalHosts)), strings.Join(metaParts, "  |  "))

	if batch.ConclusionBox.Title != "" || batch.ConclusionBox.Body != "" {
		inspectionCallout(doc, batch.ConclusionBox)
	} else if batch.Conclusion != "" {
		inspectionCallout(doc, ReportCallout{Tone: "info", Title: "巡检执行结论", Body: batch.Conclusion})
	}
	if len(batch.KPICards) > 0 {
		inspectionKPICards(doc, batch.KPICards)
	} else if len(batch.Overview.Headers) > 0 {
		compactInspectionTable(doc, batch.Overview.Headers, batch.Overview.Rows)
		inspectionTableGap(doc)
		if len(batch.CheckTotals.Headers) > 0 {
			compactInspectionTable(doc, batch.CheckTotals.Headers, batch.CheckTotals.Rows)
			inspectionTableGap(doc)
		}
	} else if batch.CheckSummary != "" {
		inspectionParagraph(doc, batch.CheckSummary)
	}

	hasTrendOrGroup := batch.Comparison != nil || len(batch.GroupTable.Rows) > 0 || len(batch.CommonIssueTable.Rows) > 0 || len(batch.CategoryTable.Rows) > 0
	if hasTrendOrGroup {
		inspectionSectionHeading(doc, "一", "巡检概览与变化趋势")
		if batch.Comparison != nil {
			inspectionSubHeading(doc, "环比变化摘要（对比上次同口径巡检）")
			if batch.Comparison.Note != "" {
				inspectionParagraph(doc, batch.Comparison.Note)
			}
			if len(batch.Comparison.Rows) > 0 {
				compactInspectionTable(doc, batch.Comparison.Headers, batch.Comparison.Rows)
			}
		}
		if len(batch.GroupTable.Rows) > 0 {
			inspectionSubHeading(doc, firstNonEmpty(batch.GroupTable.Title, "按业务分组健康统计"))
			compactInspectionTable(doc, batch.GroupTable.Headers, batch.GroupTable.Rows)
		}
		if len(batch.CommonIssueTable.Rows) > 0 {
			inspectionSubHeading(doc, "共性问题 Top N（横向共因聚合）")
			compactInspectionTable(doc, batch.CommonIssueTable.Headers, batch.CommonIssueTable.Rows)
		}
		if len(batch.CategoryTable.Rows) > 0 {
			inspectionSubHeading(doc, "风险分类分布")
			compactInspectionTable(doc, batch.CategoryTable.Headers, batch.CategoryTable.Rows)
		}
	}

	inspectionSectionHeading(doc, "二", "重点风险与处置建议")
	if len(batch.PriorityTable.Rows) > 0 {
		inspectionSubHeading(doc, "优先处置清单（含业务影响、修复与闭环状态）")
		compactInspectionTable(doc, batch.PriorityTable.Headers, batch.PriorityTable.Rows)
	}
	inspectionSubHeading(doc, "异常明细")
	if len(batch.ExceptionTable.Rows) > 0 {
		compactInspectionTable(doc, batch.ExceptionTable.Headers, batch.ExceptionTable.Rows)
	} else {
		inspectionParagraph(doc, "本批次已评估项未发现风险异常。")
	}
	if len(batch.DataGapTable.Rows) > 0 {
		inspectionSubHeading(doc, "数据不足与待核实明细")
		compactInspectionTable(doc, batch.DataGapTable.Headers, batch.DataGapTable.Rows)
	}
	if len(batch.FailedTable.Rows) > 0 {
		inspectionSubHeading(doc, "执行失败与未完成主机清单")
		compactInspectionTable(doc, batch.FailedTable.Headers, batch.FailedTable.Rows)
	}

	inspectionSectionHeading(doc, "三", "主机健康与资源水位全景")
	inspectionSubHeading(doc, "主机检查汇总")
	if len(batch.HostTable.Headers) > 0 {
		compactInspectionTable(doc, batch.HostTable.Headers, batch.HostTable.Rows)
	} else {
		compactInspectionTable(doc, []string{"主机", "执行状态", "正常", "异常", "数据不足", "告警次数", "告警中", "已恢复"}, batch.HostRows)
	}
	if len(batch.ResourceTable.Rows) > 0 {
		inspectionSubHeading(doc, "主机资源与容量水位全景")
		compactInspectionTable(doc, batch.ResourceTable.Headers, batch.ResourceTable.Rows)
	}

	inspectionSectionHeading(doc, "四", "监控规则覆盖与周期告警")
	if len(batch.MonitoringCoverageTable.Rows) > 0 {
		inspectionSubHeading(doc, "监控规则覆盖摘要")
		compactInspectionTable(doc, batch.MonitoringCoverageTable.Headers, batch.MonitoringCoverageTable.Rows)
		if batch.MonitoringCoverageNote != "" {
			inspectionNoteParagraph(doc, batch.MonitoringCoverageNote)
		}
	}
	inspectionSubHeading(doc, "周期告警记录")
	if len(batch.AlertTable.Rows) == 0 {
		inspectionParagraph(doc, "本周期告警 0 次")
	} else {
		if len(batch.AlertTotals.Headers) > 0 {
			compactInspectionTable(doc, batch.AlertTotals.Headers, batch.AlertTotals.Rows)
			inspectionTableGap(doc)
		}
		compactInspectionTable(doc, batch.AlertTable.Headers, batch.AlertTable.Rows)
	}

	if len(batch.DataCredibilityTable.Rows) > 0 || len(batch.TaskMetaTable.Rows) > 0 || len(batch.ThresholdTable.Rows) > 0 || len(batch.KPICards) > 0 {
		inspectionSectionHeading(doc, "五", "数据可信度与巡检口径")
		if len(batch.DataCredibilityTable.Rows) > 0 {
			inspectionSubHeading(doc, "数据来源完整性与可信度")
			compactInspectionTable(doc, batch.DataCredibilityTable.Headers, batch.DataCredibilityTable.Rows)
			if batch.DataGapNote != "" {
				inspectionNoteParagraph(doc, batch.DataGapNote)
			}
		}
		if len(batch.TaskMetaTable.Rows) > 0 {
			inspectionSubHeading(doc, "巡检任务口径")
			compactInspectionTable(doc, batch.TaskMetaTable.Headers, batch.TaskMetaTable.Rows)
		}
		if len(batch.ThresholdTable.Rows) > 0 {
			inspectionSubHeading(doc, "模板判定阈值标准")
			compactInspectionTable(doc, batch.ThresholdTable.Headers, batch.ThresholdTable.Rows)
		}
		inspectionSignOff(doc, batch.OperatorName, firstNonEmpty(batch.GeneratedAt, batch.FinishedAt))
	}
	return doc.Bytes()
}

func normalizedFindingDetails(report HostInspectionReport) []HostInspectionFindingDetail {
	if len(report.FindingDetails) > 0 {
		return report.FindingDetails
	}
	details := make([]HostInspectionFindingDetail, 0, len(report.FindingRows))
	for _, row := range report.FindingRows {
		details = append(details, HostInspectionFindingDetail{
			Severity:     valueAt(row, 0),
			Category:     valueAt(row, 1),
			Title:        valueAt(row, 2),
			CurrentValue: valueAt(row, 3),
			Threshold:    valueAt(row, 4),
			Reason:       valueAt(row, 5),
			Impact:       valueAt(row, 6),
			Suggestion:   valueAt(row, 7),
			Verify:       valueAt(row, 8),
			Source:       valueAt(row, 9),
		})
	}
	return details
}

func findingOverviewRows(details []HostInspectionFindingDetail) [][]string {
	rows := make([][]string, 0, len(details))
	for index, finding := range details {
		rows = append(rows, []string{
			fmt.Sprintf("%d", index+1),
			finding.Severity,
			finding.Category,
			finding.Title,
			finding.CurrentValue,
			finding.Threshold,
			finding.Suggestion,
		})
	}
	return rows
}

func confidenceLabel(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || value == "-" {
		return "-"
	}
	fields := strings.Fields(value)
	if len(fields) > 0 {
		return fields[0]
	}
	return value
}

func riskFill(value string) string {
	switch {
	case strings.Contains(value, "严重") || strings.Contains(strings.ToLower(value), "critical"):
		return "FADBD8"
	case strings.Contains(value, "高") || strings.Contains(strings.ToLower(value), "high"):
		return "FCE8E6"
	case strings.Contains(value, "中") || strings.Contains(value, "预警") || strings.Contains(strings.ToLower(value), "warning"):
		return "FFF3CD"
	case strings.Contains(value, "低") || strings.Contains(value, "正常") || strings.Contains(strings.ToLower(value), "low"):
		return "EAF7EA"
	default:
		return "EEF2FF"
	}
}

func riskColor(value string) string {
	switch {
	case strings.Contains(value, "严重") || strings.Contains(value, "高") || strings.Contains(strings.ToLower(value), "critical") || strings.Contains(strings.ToLower(value), "high"):
		return "DC2626"
	case strings.Contains(value, "预警") || strings.Contains(strings.ToLower(value), "warning"):
		return "B45309"
	case strings.Contains(value, "低") || strings.Contains(value, "正常") || strings.Contains(strings.ToLower(value), "low"):
		return "15803D"
	default:
		return "111827"
	}
}

func severityFill(value string) string {
	lower := strings.ToLower(value)
	switch {
	case strings.Contains(value, "严重") || strings.Contains(value, "Critical") || strings.Contains(lower, "critical"):
		return "FADBD8"
	case strings.Contains(value, "高危") || strings.Contains(value, "高风险") || strings.Contains(value, "High") || strings.Contains(lower, "high"):
		return "FCE8E6"
	case strings.Contains(value, "预警") || strings.Contains(value, "Warning") || strings.Contains(lower, "warning"):
		return "FFF3CD"
	case strings.Contains(value, "正常") || strings.Contains(value, "Info") || strings.Contains(lower, "info"):
		return "EAF7EA"
	default:
		return ""
	}
}

func statusFill(value string) string {
	switch {
	case strings.Contains(value, "正常") || strings.Contains(value, "成功") || strings.Contains(value, "可用"):
		return "EAF7EA"
	case strings.Contains(value, "预警") || strings.Contains(value, "部分"):
		return "FFF3CD"
	case strings.Contains(value, "异常") || strings.Contains(value, "失败") || strings.Contains(value, "高危"):
		return "FCE8E6"
	default:
		return ""
	}
}

func sourceFill(value string) string {
	switch {
	case strings.Contains(value, "可用") || strings.Contains(value, "ok"):
		return "EAF7EA"
	case strings.Contains(value, "过期") || strings.Contains(value, "缺失") || strings.Contains(value, "失败"):
		return "FCE8E6"
	default:
		return ""
	}
}

func rawSummaryText(value any) string {
	if value == nil {
		return "-"
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Sprint(value)
	}
	return string(data)
}
