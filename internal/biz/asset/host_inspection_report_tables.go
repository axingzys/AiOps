package asset

import (
	"fmt"
	"strings"

	"github.com/xuri/excelize/v2"
	docxrender "github.com/ydcloud-dy/opshub/internal/pkg/docx"
)

func inspectionOverviewTable(at, template string, h HostInspectionAlertHistory) docxrender.InspectionAppendix {
	return docxrender.InspectionAppendix{
		Headers: []string{"巡检时间", "模板", "统计周期"},
		Rows:    [][]string{{reportTimeText(at), firstNonEmptyString(template, "标准巡检"), reportHistoryPeriod(h)}},
	}
}

func inspectionBasicInformationTable(items []*HostInspectionKeyValueVO) docxrender.InspectionAppendix {
	table := docxrender.InspectionAppendix{Title: "主机基本信息", Headers: []string{"项目", "内容", "项目", "内容"}}
	for i := 0; i < len(items); i += 2 {
		row := []string{items[i].Label, docxValue(items[i].Value), "", ""}
		if i+1 < len(items) {
			row[2], row[3] = items[i+1].Label, docxValue(items[i+1].Value)
		}
		table.Rows = append(table.Rows, row)
	}
	return table
}

func inspectionCheckTotalsTable(c *HostInspectionCoverage) docxrender.InspectionAppendix {
	values := []string{"未记录", "未记录", "未记录", "未记录"}
	if c != nil {
		values = []string{fmt.Sprint(c.Applicable), fmt.Sprint(c.Passed), fmt.Sprint(c.Failed), fmt.Sprint(c.Skipped)}
	}
	return docxrender.InspectionAppendix{Headers: []string{"检查项", "正常", "异常", "数据不足"}, Rows: [][]string{values}}
}

func inspectionBatchCheckTotalsTable(batch *HostInspectionBatchVO) docxrender.InspectionAppendix {
	table := inspectionCheckTotalsTable(&batch.Coverage)
	table.Headers = append([]string{"主机数量"}, table.Headers...)
	table.Rows[0] = append([]string{fmt.Sprint(batch.TotalHosts)}, table.Rows[0]...)
	return table
}

func inspectionHistoryStart(h HostInspectionAlertHistory) string {
	if h.RecordedSince == nil || h.RecordedSince.IsZero() {
		return "未记录"
	}
	return reportDisplayTime(h.RecordedSince)
}

func inspectionAlertTotalsTable(h HostInspectionAlertHistory) docxrender.InspectionAppendix {
	headers := []string{"告警次数", "告警中", "已恢复", "已关闭"}
	values := []string{fmt.Sprint(h.Total), fmt.Sprint(h.Firing), fmt.Sprint(h.Recovered), fmt.Sprint(h.Closed)}
	if h.Unknown > 0 {
		headers = append(headers, "恢复待核实")
		values = append(values, fmt.Sprint(h.Unknown))
	}
	switch h.DataStatus {
	case "partial":
		headers = append(headers, "完整记录起始")
		values = append(values, inspectionHistoryStart(h))
	case "unavailable":
		headers = append(headers, "数据状态")
		values = append(values, "告警数据不可用")
	}
	return docxrender.InspectionAppendix{Title: "告警汇总", Headers: headers, Rows: [][]string{values}}
}

// writeInspectionOverviewSheet renders an executive 6-column overview sheet
// without narrow-column merging hacks so customers can copy/edit cleanly.
func writeInspectionOverviewSheet(f *excelize.File, brand, title, subtitle, number, updatedAt string, conclusion docxrender.ReportCallout, kpis []docxrender.ReportKPICard, blocks ...docxrender.InspectionAppendix) {
	const name = "报告概览"
	f.SetSheetName("Sheet1", name)
	for colIdx, w := range []float64{18, 26, 20, 22, 22, 24} {
		colName, _ := excelize.ColumnNumberToName(colIdx + 1)
		_ = f.SetColWidth(name, colName, colName, w)
	}

	bannerStyle, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Family: "Microsoft YaHei", Size: 16, Bold: true, Color: "FFFFFF"},
		Fill:      excelize.Fill{Type: "pattern", Color: []string{"1E3A5F"}, Pattern: 1},
		Alignment: &excelize.Alignment{Horizontal: "left", Vertical: "center", Indent: 1},
	})
	subStyle, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Family: "Microsoft YaHei", Size: 10.5, Color: "334155"},
		Fill:      excelize.Fill{Type: "pattern", Color: []string{"F8FAFC"}, Pattern: 1},
		Alignment: &excelize.Alignment{Horizontal: "left", Vertical: "center", Indent: 1},
	})

	bannerTitle := title
	if strings.TrimSpace(brand) != "" {
		bannerTitle = fmt.Sprintf("%s · %s", brand, title)
	}
	_ = f.MergeCell(name, "A1", "F1")
	_ = f.SetCellValue(name, "A1", bannerTitle)
	_ = f.SetCellStyle(name, "A1", "F1", bannerStyle)
	_ = f.SetRowHeight(name, 1, 36)

	_ = f.MergeCell(name, "A2", "F2")
	_ = f.SetCellValue(name, "A2", fmt.Sprintf("%s    |    编号：%s    |    告警更新：%s", firstNonEmptyString(subtitle, "-"), number, firstNonEmptyString(updatedAt, "—")))
	_ = f.SetCellStyle(name, "A2", "F2", subStyle)
	_ = f.SetRowHeight(name, 2, 24)

	row := 4
	if strings.TrimSpace(conclusion.Title) != "" || strings.TrimSpace(conclusion.Body) != "" {
		fill, textColor := excelToneColors(conclusion.Tone)
		borders := []excelize.Border{
			{Type: "left", Color: textColor, Style: 5},
			{Type: "top", Color: "CBD5E1", Style: 1},
			{Type: "right", Color: "CBD5E1", Style: 1},
			{Type: "bottom", Color: "CBD5E1", Style: 1},
		}
		calloutStyle, _ := f.NewStyle(&excelize.Style{
			Font:      &excelize.Font{Family: "Microsoft YaHei", Size: 10.5, Bold: true, Color: textColor},
			Fill:      excelize.Fill{Type: "pattern", Color: []string{fill}, Pattern: 1},
			Border:    borders,
			Alignment: &excelize.Alignment{Horizontal: "left", Vertical: "center", WrapText: true, Indent: 1},
		})
		_ = f.MergeCell(name, fmt.Sprintf("A%d", row), fmt.Sprintf("F%d", row))
		_ = f.SetCellValue(name, fmt.Sprintf("A%d", row), strings.TrimSpace(conclusion.Title+"："+conclusion.Body))
		_ = f.SetCellStyle(name, fmt.Sprintf("A%d", row), fmt.Sprintf("F%d", row), calloutStyle)
		_ = f.SetRowHeight(name, row, 46)
		row += 2
	}

	if len(kpis) > 0 {
		kpiBlock := docxrender.InspectionAppendix{
			Title:   "核心指标概览",
			Headers: make([]string, 0, len(kpis)),
			Rows:    [][]string{make([]string, 0, len(kpis))},
		}
		for _, kpi := range kpis {
			kpiBlock.Headers = append(kpiBlock.Headers, kpi.Label)
			val := kpi.Value
			if kpi.Subtext != "" {
				val += "\n" + kpi.Subtext
			}
			kpiBlock.Rows[0] = append(kpiBlock.Rows[0], val)
		}
		row = writeOverviewBlock(f, name, row, kpiBlock)
	}

	for _, block := range blocks {
		if len(block.Headers) == 0 || len(block.Rows) == 0 {
			continue
		}
		row = writeOverviewBlock(f, name, row, block)
	}
}

func writeOverviewBlock(f *excelize.File, sheet string, startRow int, block docxrender.InspectionAppendix) int {
	if len(block.Headers) == 0 {
		return startRow
	}
	if strings.TrimSpace(block.Title) != "" {
		secStyle, _ := f.NewStyle(&excelize.Style{
			Font:      &excelize.Font{Family: "Microsoft YaHei", Size: 11, Bold: true, Color: "0F172A"},
			Alignment: &excelize.Alignment{Horizontal: "left", Vertical: "center"},
		})
		_ = f.SetCellValue(sheet, fmt.Sprintf("A%d", startRow), block.Title)
		_ = f.SetCellStyle(sheet, fmt.Sprintf("A%d", startRow), fmt.Sprintf("A%d", startRow), secStyle)
		_ = f.SetRowHeight(sheet, startRow, 22)
		startRow++
	}
	bodyStyle, stripeStyle, headerStyle := compactSheetStyles(f, "center")
	endCol, _ := excelize.ColumnNumberToName(len(block.Headers))
	_ = f.SetSheetRow(sheet, fmt.Sprintf("A%d", startRow), &block.Headers)
	_ = f.SetCellStyle(sheet, fmt.Sprintf("A%d", startRow), fmt.Sprintf("%s%d", endCol, startRow), headerStyle)
	_ = f.SetRowHeight(sheet, startRow, 26)
	for i, r := range block.Rows {
		targetRow := startRow + 1 + i
		_ = f.SetSheetRow(sheet, fmt.Sprintf("A%d", targetRow), &r)
		style := bodyStyle
		if i%2 == 1 {
			style = stripeStyle
		}
		_ = f.SetCellStyle(sheet, fmt.Sprintf("A%d", targetRow), fmt.Sprintf("%s%d", endCol, targetRow), style)
		_ = f.SetRowHeight(sheet, targetRow, excelEstimatedRowHeight(r))
	}
	return startRow + len(block.Rows) + 2
}

func excelToneColors(tone string) (fill, textColor string) {
	switch strings.ToLower(strings.TrimSpace(tone)) {
	case "danger", "critical":
		return "FEE2E2", "B91C1C"
	case "warning":
		return "FEF3C7", "B45309"
	case "success":
		return "DCFCE7", "15803D"
	default:
		return "EFF6FF", "1E3A5F"
	}
}
