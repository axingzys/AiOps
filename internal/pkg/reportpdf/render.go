package reportpdf

import (
	"bytes"
	"context"
	"fmt"
	"html/template"
	"strings"

	"github.com/ydcloud-dy/opshub/internal/pkg/docx"
)

type kpiView struct {
	Label   string
	Value   string
	Subtext string
	Class   string
}

type batchTemplateModel struct {
	Brand           string
	Title           string
	Subtitle        string
	MetaLine        string
	HasCallout      bool
	CalloutClass    string
	CalloutTitle    string
	CalloutBody     string
	KPICards        []kpiView
	HasCharts       bool
	ChartLeft       template.HTML
	ChartMiddle     template.HTML
	ChartRight      template.HTML
	HasTrendOrGroup bool
	HostHeaders     []string
	HostRows        [][]string
	Operator        string
	GeneratedAt     string
	Batch           docx.HostInspectionBatch
}

type singleTemplateModel struct {
	Brand               string
	Title               string
	Subtitle            string
	MetaLine            string
	HasCallout          bool
	CalloutClass        string
	CalloutTitle        string
	CalloutBody         string
	KPICards            []kpiView
	HasCharts           bool
	ChartLeft           template.HTML
	ChartRight          template.HTML
	MonitoringTop       []docx.InspectionAppendix
	MonitoringRest      []docx.InspectionAppendix
	SecBasic            string
	SecCompare          string
	SecPriority         string
	SecMonitor          string
	SecChecks           string
	SecAppendix         string
	SecCredibility      string
	AlertHeaders        []string
	AlertRows           [][]string
	DefaultCheckHeaders []string
	DefaultCheckRows    [][]string
	Operator            string
	GeneratedAt         string
	Report              docx.HostInspectionReport
}

func RenderHostInspectionBatchHTML(batch docx.HostInspectionBatch) (string, error) {
	brand := firstNonEmpty(batch.BrandName, "opscenter")
	metaParts := []string{}
	if batch.BatchNo != "" {
		metaParts = append(metaParts, "批次编号 "+batch.BatchNo)
	}
	at := firstNonEmpty(batch.GeneratedAt, batch.FinishedAt)
	if at != "" {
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

	hostHeaders := batch.HostTable.Headers
	hostRows := batch.HostTable.Rows
	if len(hostHeaders) == 0 {
		hostHeaders = []string{"主机", "执行状态", "正常", "异常", "数据不足", "告警次数", "告警中", "已恢复"}
		hostRows = batch.HostRows
	}

	calloutTitle := batch.ConclusionBox.Title
	calloutBody := batch.ConclusionBox.Body
	if calloutTitle == "" && calloutBody == "" && batch.Conclusion != "" {
		calloutTitle = "巡检执行结论"
		calloutBody = batch.Conclusion
	}

	var chartLeft, chartMiddle, chartRight template.HTML
	hasCharts := len(batch.HealthSegments) > 0 || len(batch.CategoryBars) > 0 || len(batch.ResourceTopBars) > 0
	if hasCharts {
		if len(batch.HealthSegments) > 0 {
			chartLeft = DonutChartSVG("主机状态分布", batch.HealthSegments, fmt.Sprintf("%d", batch.TotalHosts), "受检主机(台)")
		}
		if len(batch.CategoryBars) > 0 {
			chartMiddle = HorizontalBarChartSVG("风险维度分布", batch.CategoryBars, "本批次无异常风险维度")
		}
		if len(batch.ResourceTopBars) > 0 {
			chartRight = ResourceWaterlineChartSVG("高水位主机 Top 5", batch.ResourceTopBars)
		}
	}

	model := batchTemplateModel{
		Brand:           brand,
		Title:           "主机巡检汇总报告",
		Subtitle:        firstNonEmpty(batch.BatchName, fmt.Sprintf("纳管主机批量健康巡检（共 %d 台）", batch.TotalHosts)),
		MetaLine:        strings.Join(metaParts, "  |  "),
		HasCallout:      calloutTitle != "" || calloutBody != "",
		CalloutClass:    calloutToneClass(batch.ConclusionBox.Tone),
		CalloutTitle:    calloutTitle,
		CalloutBody:     calloutBody,
		KPICards:        toKPIViews(batch.KPICards),
		HasCharts:       hasCharts,
		ChartLeft:       chartLeft,
		ChartMiddle:     chartMiddle,
		ChartRight:      chartRight,
		HasTrendOrGroup: batch.Comparison != nil || len(batch.GroupTable.Rows) > 0 || len(batch.CommonIssueTable.Rows) > 0 || len(batch.CategoryTable.Rows) > 0,
		HostHeaders:     hostHeaders,
		HostRows:        hostRows,
		Operator:        firstNonEmpty(batch.OperatorName, "系统运维团队"),
		GeneratedAt:     firstNonEmpty(at, "—"),
		Batch:           batch,
	}
	var buf bytes.Buffer
	if err := batchHTMLTmpl.Execute(&buf, model); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func RenderHostInspectionBatchPDF(ctx context.Context, batch docx.HostInspectionBatch) ([]byte, error) {
	htmlDoc, err := RenderHostInspectionBatchHTML(batch)
	if err != nil {
		return nil, err
	}
	return HTMLToPDF(ctx, htmlDoc, PDFPageOptions{
		Brand:       firstNonEmpty(batch.BrandName, "opscenter"),
		Title:       "主机巡检汇总报告",
		HeaderRight: fmt.Sprintf("%d 台主机", batch.TotalHosts),
		ReportNo:    firstNonEmpty(batch.BatchNo, "-"),
	})
}

func RenderHostInspectionReportHTML(report docx.HostInspectionReport) (string, error) {
	brand := firstNonEmpty(report.BrandName, "opscenter")
	host := report.HostName
	if host == "" {
		host = report.HostIP
	}
	if report.HostIP != "" && report.HostIP != host && !strings.Contains(host, report.HostIP) {
		host += "  (" + report.HostIP + ")"
	}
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

	var topMon, restMon []docx.InspectionAppendix
	for i, m := range report.MonitoringTables {
		if i <= 1 {
			topMon = append(topMon, m)
		} else {
			restMon = append(restMon, m)
		}
	}

	alertRows := make([][]string, 0, len(report.AlertRows))
	for i, r := range report.AlertRows {
		alertRows = append(alertRows, append([]string{fmt.Sprintf("%02d", i+1)}, r...))
	}
	checkRows := make([][]string, 0, len(report.CheckRows))
	for i, r := range report.CheckRows {
		checkRows = append(checkRows, append([]string{fmt.Sprintf("%02d", i+1)}, r...))
	}

	hasCharts := len(report.CheckSegments) > 0 || len(report.ResourceBars) > 0
	var chartLeft, chartRight template.HTML
	if len(report.CheckSegments) > 0 {
		totalChecks := 0
		for _, s := range report.CheckSegments {
			totalChecks += s.Value
		}
		chartLeft = DonutChartSVG("检查项分布", report.CheckSegments, fmt.Sprintf("%d", totalChecks), "检查项(个)")
	}
	if len(report.ResourceBars) > 0 {
		chartRight = HorizontalBarChartSVG("核心资源当前水位", report.ResourceBars, "暂无资源水位采样")
	}

	secIdx := 0
	nextSec := func(enabled bool) string {
		if !enabled {
			return ""
		}
		secIdx++
		nums := []string{"一", "二", "三", "四", "五", "六", "七", "八", "九", "十"}
		if secIdx <= len(nums) {
			return nums[secIdx-1] + "、"
		}
		return fmt.Sprintf("%d、", secIdx)
	}
	hasBasic := len(report.BasicInformation.Rows) > 0 || len(report.ResourceTable.Rows) > 0
	hasCompare := report.Comparison != nil
	hasPriority := len(report.PriorityTable.Rows) > 0
	hasChecks := true
	hasAppendix := len(restMon) > 0 || len(report.Appendices) > 0
	hasCredibility := len(report.DataCredibilityTable.Rows) > 0 || len(report.ThresholdTable.Rows) > 0

	model := singleTemplateModel{
		Brand:               brand,
		Title:               "主机巡检报告",
		Subtitle:            firstNonEmpty(host, "目标主机"),
		MetaLine:            strings.Join(metaParts, "  |  "),
		HasCallout:          report.ConclusionBox.Title != "" || report.ConclusionBox.Body != "",
		CalloutClass:        calloutToneClass(report.ConclusionBox.Tone),
		CalloutTitle:        report.ConclusionBox.Title,
		CalloutBody:         report.ConclusionBox.Body,
		KPICards:            toKPIViews(report.KPICards),
		HasCharts:           hasCharts,
		ChartLeft:           chartLeft,
		ChartRight:          chartRight,
		MonitoringTop:       topMon,
		MonitoringRest:      restMon,
		SecBasic:            nextSec(hasBasic),
		SecCompare:          nextSec(hasCompare),
		SecPriority:         nextSec(hasPriority),
		SecMonitor:          nextSec(true),
		SecChecks:           nextSec(hasChecks),
		SecAppendix:         nextSec(hasAppendix),
		SecCredibility:      nextSec(hasCredibility),
		AlertHeaders:        []string{"编号", "告警名称 / 监控对象", "触发值 / 阈值", "恢复值 / 阈值", "发现时间", "恢复 / 关闭时间", "周期内持续", "状态"},
		AlertRows:           alertRows,
		DefaultCheckHeaders: []string{"序号", "检查项目", "监控对象", "检测结果", "判定标准", "状态"},
		DefaultCheckRows:    checkRows,
		Operator:            firstNonEmpty(report.OperatorName, "系统运维团队"),
		GeneratedAt:         firstNonEmpty(report.GeneratedAt, "—"),
		Report:              report,
	}
	var buf bytes.Buffer
	if err := singleHTMLTmpl.Execute(&buf, model); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func RenderHostInspectionReportPDF(ctx context.Context, report docx.HostInspectionReport) ([]byte, error) {
	htmlDoc, err := RenderHostInspectionReportHTML(report)
	if err != nil {
		return nil, err
	}
	return HTMLToPDF(ctx, htmlDoc, PDFPageOptions{
		Brand:       firstNonEmpty(report.BrandName, "opscenter"),
		Title:       "主机巡检报告",
		HeaderRight: firstNonEmpty(report.HostIP, report.HostName, "-"),
		ReportNo:    firstNonEmpty(report.ReportNo, "-"),
	})
}

func toKPIViews(cards []docx.ReportKPICard) []kpiView {
	out := make([]kpiView, 0, len(cards))
	for _, c := range cards {
		cls := ""
		switch strings.ToLower(strings.TrimSpace(c.Tone)) {
		case "danger", "critical":
			cls = "kpi-danger"
		case "warning":
			cls = "kpi-warning"
		case "success":
			cls = "kpi-success"
		}
		out = append(out, kpiView{Label: c.Label, Value: c.Value, Subtext: c.Subtext, Class: cls})
	}
	return out
}

func calloutToneClass(tone string) string {
	switch strings.ToLower(strings.TrimSpace(tone)) {
	case "danger", "critical":
		return "callout-danger"
	case "warning":
		return "callout-warning"
	case "success":
		return "callout-success"
	default:
		return ""
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
