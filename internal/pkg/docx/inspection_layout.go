package docx

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	paletteNavy       = "1E3A5F"
	paletteAccentBlue = "2563EB"
	paletteInk        = "0F172A"
	paletteBody       = "1E293B"
	paletteMuted      = "64748B"
	paletteBorder     = "CBD5E1"
	paletteInsideV    = "E8EDF3"
	paletteZebra      = "F8FAFC"
)

func newInspectionDocument(title, number, host string) *Document {
	return newBrandedInspectionDocument("", title, number, host, time.Time{})
}

func newBrandedInspectionDocument(brand, title, number, host string, createdAt time.Time) *Document {
	return NewWithOptions(DocumentOptions{
		Landscape: true, Footer: number, Title: title, Subject: number, Creator: firstNonEmpty(brand, hostInspectionReportBrand),
		Brand: firstNonEmpty(brand, hostInspectionReportBrand), CreatedAt: createdAt,
		Header: title, HeaderRight: host, PageNumbers: true,
		Page: &PageLayout{Width: 16838, Height: 11906, Top: 820, Right: 907, Bottom: 820, Left: 907, Header: 340, Footer: 340},
	})
}

func inspectionTitle(doc *Document, text string) {
	doc.paragraph(text, paragraphOptions{Bold: true, Size: 40, Before: 40, After: 120, Line: 240, Color: paletteInk, KeepNext: true})
}

func inspectionHeading(doc *Document, text string) {
	doc.paragraph(text, paragraphOptions{Style: "Heading1", Bold: true, Size: 26, Before: 220, After: 100, Line: 276, Color: paletteInk, KeepNext: true, BorderBottom: paletteBorder})
}

func inspectionSectionHeading(doc *Document, num, title string) {
	text := title
	if strings.TrimSpace(num) != "" {
		text = num + "、" + title
	}
	doc.paragraph(text, paragraphOptions{Style: "Heading1", Bold: true, Size: 26, Before: 240, After: 100, Line: 276, Color: paletteInk, KeepNext: true, BorderBottom: paletteBorder})
}

func inspectionSubHeading(doc *Document, title string) {
	doc.paragraph(title, paragraphOptions{Style: "Heading2", Bold: true, Size: 21, Before: 160, After: 80, Line: 264, Color: paletteBody, KeepNext: true, BorderLeft: paletteAccentBlue, BorderLeftSz: 18})
}

func inspectionParagraph(doc *Document, text string) {
	doc.paragraph(text, paragraphOptions{Size: 19, After: 80, Line: 288, Color: "334155"})
}

func inspectionNoteParagraph(doc *Document, text string) {
	doc.paragraph(text, paragraphOptions{Size: 17, Before: 40, After: 80, Line: 264, Color: paletteMuted})
}

func inspectionTableGap(doc *Document) {
	// Separate adjacent tables without a page break or a full text line.
	doc.body.WriteString(`<w:p><w:pPr><w:spacing w:before="0" w:after="0" w:line="100" w:lineRule="exact"/><w:rPr><w:sz w:val="2"/></w:rPr></w:pPr></w:p>`)
}

func inspectionBanner(doc *Document, brand, title, subtitle, metaLine string) {
	width := doc.contentWidth()
	d := doc
	d.body.WriteString(`<w:tbl>`)
	d.writeTablePr(TableOptions{Width: width, Grid: []int{width}, Border: "E2E8F0", InsideVColor: "E2E8F0", BorderSz: 4, CellMarginX: 180, CellMarginY: 130})
	d.body.WriteString(`<w:tr><w:trPr><w:cantSplit/></w:trPr><w:tc><w:tcPr>`)
	d.body.WriteString(fmt.Sprintf(`<w:tcW w:w="%d" w:type="dxa"/>`, width))
	d.body.WriteString(fmt.Sprintf(`<w:tcBorders><w:top w:val="single" w:sz="24" w:space="0" w:color="%s"/></w:tcBorders>`, paletteNavy))
	d.body.WriteString(`<w:shd w:val="clear" w:fill="F8FAFC"/>`)
	d.body.WriteString(`<w:vAlign w:val="center"/></w:tcPr>`)
	if strings.TrimSpace(brand) != "" {
		d.cellParagraph(strings.TrimSpace(brand)+" · 基础设施运维巡检交付报告", paragraphOptions{Bold: true, Size: 16, Color: paletteAccentBlue, After: 40, Line: 240, Limit: 200})
	}
	d.cellParagraph(title, paragraphOptions{Bold: true, Size: 40, Color: paletteInk, After: 60, Line: 240, Limit: 300})
	if strings.TrimSpace(subtitle) != "" {
		d.cellParagraph(subtitle, paragraphOptions{Size: 20, Color: "334155", After: 60, Line: 264, Limit: 400})
	}
	if strings.TrimSpace(metaLine) != "" {
		d.cellParagraph(metaLine, paragraphOptions{Mono: true, Size: 17, Color: paletteMuted, After: 0, Line: 252, Limit: 600})
	}
	d.body.WriteString(`</w:tc></w:tr></w:tbl>`)
	inspectionTableGap(doc)
}

func inspectionCallout(doc *Document, box ReportCallout) {
	if strings.TrimSpace(box.Title) == "" && strings.TrimSpace(box.Body) == "" {
		return
	}
	accent, fill, border, titleColor := toneColors(box.Tone)
	width := doc.contentWidth()
	doc.body.WriteString(`<w:tbl>`)
	doc.writeTablePr(TableOptions{Width: width, Grid: []int{width}, Border: border, InsideVColor: border, BorderSz: 4, CellMarginX: 160, CellMarginY: 110})
	doc.body.WriteString(`<w:tr><w:trPr><w:cantSplit/></w:trPr><w:tc><w:tcPr>`)
	doc.body.WriteString(fmt.Sprintf(`<w:tcW w:w="%d" w:type="dxa"/>`, width))
	doc.body.WriteString(fmt.Sprintf(`<w:tcBorders><w:left w:val="single" w:sz="24" w:space="0" w:color="%s"/></w:tcBorders>`, accent))
	doc.body.WriteString(fmt.Sprintf(`<w:shd w:val="clear" w:fill="%s"/>`, fill))
	doc.body.WriteString(`<w:vAlign w:val="center"/></w:tcPr>`)
	if strings.TrimSpace(box.Title) != "" {
		doc.cellParagraph(box.Title, paragraphOptions{Bold: true, Size: 20, Color: titleColor, After: 40, Line: 264, Limit: 300})
	}
	if strings.TrimSpace(box.Body) != "" {
		doc.cellParagraph(box.Body, paragraphOptions{Size: 19, Color: paletteBody, After: 0, Line: 280, Limit: 2000})
	}
	doc.body.WriteString(`</w:tc></w:tr></w:tbl>`)
	inspectionTableGap(doc)
}

func inspectionKPICards(doc *Document, cards []ReportKPICard) {
	if len(cards) == 0 {
		return
	}
	width := doc.contentWidth()
	cellWidth := width / len(cards)
	grid := repeatWidth(cellWidth, len(cards))
	grid[len(grid)-1] += width - cellWidth*len(cards)

	doc.body.WriteString(`<w:tbl>`)
	doc.writeTablePr(TableOptions{Width: width, Grid: grid, Border: "E2E8F0", InsideVColor: "E2E8F0", BorderSz: 4, CellMarginX: 115, CellMarginY: 95})
	doc.body.WriteString(`<w:tr><w:trPr><w:cantSplit/></w:trPr>`)
	for i, card := range cards {
		accent, fill, _, valueColor := toneColors(card.Tone)
		if card.Tone == "" || card.Tone == "neutral" {
			accent, fill, valueColor = paletteNavy, "F8FAFC", paletteInk
		}
		doc.body.WriteString(`<w:tc><w:tcPr>`)
		doc.body.WriteString(fmt.Sprintf(`<w:tcW w:w="%d" w:type="dxa"/>`, grid[i]))
		doc.body.WriteString(fmt.Sprintf(`<w:tcBorders><w:top w:val="single" w:sz="18" w:space="0" w:color="%s"/></w:tcBorders>`, accent))
		doc.body.WriteString(fmt.Sprintf(`<w:shd w:val="clear" w:fill="%s"/>`, fill))
		doc.body.WriteString(`<w:vAlign w:val="center"/></w:tcPr>`)
		doc.cellParagraph(card.Label, paragraphOptions{Bold: true, Size: 16, Color: paletteMuted, After: 30, Line: 240, Limit: 120})
		doc.cellParagraph(card.Value, paragraphOptions{Bold: true, Mono: true, Size: 32, Color: valueColor, After: 30, Line: 240, Limit: 120})
		if strings.TrimSpace(card.Subtext) != "" {
			doc.cellParagraph(card.Subtext, paragraphOptions{Size: 15, Color: "475569", After: 0, Line: 240, Limit: 220})
		}
		doc.body.WriteString(`</w:tc>`)
	}
	doc.body.WriteString(`</w:tr></w:tbl>`)
	inspectionTableGap(doc)
}

func inspectionSignOff(doc *Document, operator, generatedAt string) {
	inspectionSubHeading(doc, "交付签核")
	op := firstNonEmpty(operator, "系统运维团队")
	at := firstNonEmpty(generatedAt, "-")
	headers := []string{"巡检实施 / 编制", "技术复核确认", "客户方签收与日期"}
	rows := [][]string{{
		fmt.Sprintf("实施人：%s\n生成时间：%s", op, at),
		"复核人：________________\n日期：____ 年 __ 月 __ 日",
		"签收人：________________\n日期：____ 年 __ 月 __ 日",
	}}
	width := doc.contentWidth()
	colW := width / 3
	grid := []int{colW, colW, width - 2*colW}
	doc.StyledTable(headers, rows, TableOptions{
		Width: width, Grid: grid, Border: paletteBorder, InsideVColor: paletteBorder, BorderSz: 4,
		Header: "F1F5F9", HeaderTextColor: paletteBody, HeaderFontSize: 17, FontSize: 17, BodyColor: paletteBody,
		CellMarginX: 120, CellMarginY: 110, LineSpacing: 300, HeaderAlign: "left", Alignments: []string{"left", "left", "left"},
		RepeatHeader: true, PreserveShortRows: true,
	})
}

func toneColors(tone string) (accent, fill, border, textColor string) {
	switch strings.ToLower(strings.TrimSpace(tone)) {
	case "critical", "danger":
		return "DC2626", "FEF2F2", "FECACA", "B91C1C"
	case "high":
		return "EA580C", "FFF7ED", "FED7AA", "C2410C"
	case "warning":
		return "D97706", "FFFBEB", "FDE68A", "B45309"
	case "success":
		return "16A34A", "F0FDF4", "BBF7D0", "15803D"
	default:
		return paletteAccentBlue, "EFF6FF", "BFDBFE", paletteNavy
	}
}

func compactInspectionTable(doc *Document, headers []string, rows [][]string) {
	width := doc.contentWidth()
	weights, alignments, monoCols := make([]int, len(headers)), make([]string, len(headers)), make([]bool, len(headers))
	total := 0
	for i, header := range headers {
		weight, align, mono := inspectionColumnLayout(header)
		weights[i], alignments[i], monoCols[i] = weight, align, mono
		total += weight
	}
	if total == 0 {
		total = 1
	}
	grid, used := make([]int, len(headers)), 0
	for i, weight := range weights {
		grid[i] = width * weight / total
		used += grid[i]
	}
	if len(grid) > 0 {
		grid[len(grid)-1] += width - used
	}
	doc.StyledTable(headers, rows, TableOptions{
		Width: width, Grid: grid, Border: paletteBorder, InsideVColor: paletteInsideV, BorderSz: 4,
		Header: paletteNavy, HeaderTextColor: "FFFFFF", HeaderFontSize: 18,
		FontSize: 17, BodyColor: paletteBody, CellLimit: 1000,
		RepeatHeader: true, PreserveShortRows: true, HeaderAlign: "center",
		Alignments: alignments, MonoCols: monoCols, CellMarginX: 110, CellMarginY: 75, LineSpacing: 264,
		StyleFunc: func(row, col int, value string) (string, string, bool) {
			header := ""
			if col >= 0 && col < len(headers) {
				header = headers[col]
			}
			if fill, color, bold := semanticCellStyle(header, value); fill != "" || color != "" {
				return fill, color, bold
			}
			if row%2 == 1 {
				return paletteZebra, "", false
			}
			return "", "", false
		},
	})
}

func inspectionColumnLayout(header string) (weight int, align string, mono bool) {
	switch {
	case header == "序号" || header == "编号":
		return 750, "center", true
	case header == "项目":
		return 1400, "left", false
	case header == "内容" || header == "值":
		return 3600, "left", false
	case header == "统计周期" || header == "本周期启用区间":
		return 6000, "center", true
	case header == "巡检时间" || header == "完整记录起始":
		return 2800, "center", true
	case header == "模板":
		return 2000, "center", false
	case header == "主机" || header == "业务分组":
		return 2400, "left", false
	case header == "系统" || header == "分组 / 系统":
		return 2400, "left", false
	case header == "硬件规格":
		return 2200, "center", true
	case header == "CPU（当前/峰值）" || header == "内存（当前/峰值）" || header == "最大磁盘/挂载点" || header == "Load1 / IO 峰值":
		return 2200, "center", true
	case header == "运行时长":
		return 1500, "center", true
	case header == "进程名称":
		return 3800, "left", false
	case header == "PID":
		return 1100, "center", true
	case header == "端口":
		return 1000, "center", true
	case header == "协议":
		return 900, "center", true
	case header == "监听地址":
		return 2000, "center", true
	case strings.HasPrefix(header, "CPU 使用率") || strings.HasPrefix(header, "内存使用率") || header == "使用率" || header == "通过率" || header == "覆盖率":
		return 1700, "center", true
	case header == "级别" || header == "严重度" || header == "最高风险" || header == "变更类型":
		return 1300, "center", false
	case header == "状态" || header == "执行状态" || header == "检查结果" || header == "启用状态" || header == "数据状态" || header == "闭环状态":
		return 1450, "center", false
	case header == "作用主机":
		return 2000, "center", true
	case strings.Contains(header, "名称") || header == "检查项目" || header == "告警规则" || header == "检查项":
		return 2700, "left", false
	case header == "启用规则数" || header == "周期内告警次数" || header == "规则数" || header == "启用数":
		return 1300, "center", true
	case header == "本周期启用时长" || header == "周期内持续":
		return 1700, "center", true
	case strings.Contains(header, "时间"):
		return 2000, "center", true
	case header == "告警条件" || header == "判定条件" || header == "判定标准" || header == "期望/标准":
		return 2600, "left", false
	case header == "检测值" || header == "当前值" || header == "检测结果":
		return 2400, "left", false
	case strings.Contains(header, "阈值"):
		return 2300, "left", false
	case header == "监控对象":
		return 2200, "left", false
	case strings.Contains(header, "建议") || strings.Contains(header, "影响") || header == "说明" || header == "原因" || header == "示例主机":
		return 3800, "left", false
	case header == "命令":
		return 4200, "left", true
	case strings.Contains(header, "数量") || strings.Contains(header, "主机数") || header == "正常" || header == "异常" || header == "数据不足" || header == "已恢复" || header == "告警中" || header == "已关闭" || header == "恢复待核实" || header == "告警次数" || header == "影响台数" || header == "出现次数" || header == "严重" || header == "高危" || header == "预警" || header == "新增" || header == "持续" || header == "失败/超时":
		return 1100, "center", true
	default:
		return 2000, "left", false
	}
}

func semanticCellStyle(header, value string) (fill, color string, bold bool) {
	v := strings.TrimSpace(value)
	if v == "" || v == "-" || v == "—" {
		return "", "", false
	}
	isSemanticCol := header == "状态" || header == "执行状态" || header == "检查结果" || header == "级别" ||
		header == "严重度" || header == "最高风险" || header == "数据状态" || header == "变更类型" ||
		header == "闭环状态" || header == "启用状态"
	if isSemanticCol {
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
		case strings.Contains(v, "已关闭") || strings.Contains(v, "已停用") || strings.Contains(v, "已忽略") || strings.Contains(v, "不适用"):
			return "F1F5F9", "475569", false
		}
	}
	if header == "异常" && v != "0" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return "FEE2E2", "B91C1C", true
		}
	}
	if header == "数据不足" && v != "0" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return "FEF3C7", "B45309", true
		}
	}
	if strings.Contains(header, "CPU") || strings.Contains(header, "内存") || strings.Contains(header, "磁盘") || header == "使用率" {
		if maxPct, ok := maxPercentInText(v); ok {
			warnThreshold := 75.0
			if strings.Contains(header, "磁盘") {
				warnThreshold = 80.0
			}
			if maxPct >= 90 {
				return "FEE2E2", "B91C1C", true
			}
			if maxPct >= warnThreshold {
				return "FEF3C7", "B45309", true
			}
		}
	}
	return "", "", false
}

func maxPercentInText(text string) (float64, bool) {
	maxVal := -1.0
	found := false
	for _, token := range strings.FieldsFunc(text, func(r rune) bool {
		return (r < '0' || r > '9') && r != '.' && r != '%'
	}) {
		if !strings.HasSuffix(token, "%") {
			continue
		}
		numStr := strings.TrimSuffix(token, "%")
		if val, err := strconv.ParseFloat(numStr, 64); err == nil {
			if !found || val > maxVal {
				maxVal = val
				found = true
			}
		}
	}
	return maxVal, found
}

func numberedInspectionRows(rows [][]string) [][]string {
	result := make([][]string, 0, len(rows))
	for i, row := range rows {
		result = append(result, append([]string{fmt.Sprintf("%02d", i+1)}, row...))
	}
	return result
}

func (d *Document) reportHeaderXML() string {
	brand := firstNonEmpty(d.opts.Brand, hostInspectionReportBrand)
	left := escapeXML(SafeText(d.opts.Header, 120))
	if brand != "" && !strings.Contains(strings.ToLower(d.opts.Header), strings.ToLower(brand)) {
		left = escapeXML(SafeText(brand+" · "+d.opts.Header, 120))
	}
	right := escapeXML(SafeText(d.opts.HeaderRight, 120))
	const rPr = `<w:rPr><w:rFonts w:ascii="Segoe UI" w:hAnsi="Segoe UI" w:eastAsia="Microsoft YaHei" w:cs="Segoe UI"/><w:color w:val="64748B"/><w:sz w:val="16"/><w:szCs w:val="16"/></w:rPr>`
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:pPr><w:pBdr><w:bottom w:val="single" w:sz="4" w:space="4" w:color="CBD5E1"/></w:pBdr><w:tabs><w:tab w:val="right" w:pos="%d"/></w:tabs><w:spacing w:after="0"/></w:pPr><w:r>%s<w:t xml:space="preserve">%s</w:t><w:tab/><w:t xml:space="preserve">%s</w:t></w:r></w:p></w:hdr>`, d.contentWidth(), rPr, left, right)
}

func (d *Document) reportFooterXML() string {
	const rPr = `<w:rPr><w:rFonts w:ascii="Segoe UI" w:hAnsi="Segoe UI" w:eastAsia="Microsoft YaHei" w:cs="Segoe UI"/><w:color w:val="64748B"/><w:sz w:val="16"/><w:szCs w:val="16"/></w:rPr>`
	run := func(text string) string {
		return fmt.Sprintf(`<w:r>%s<w:t xml:space="preserve">%s</w:t></w:r>`, rPr, text)
	}
	field := func(instr string) string {
		return fmt.Sprintf(`<w:r>%s<w:fldChar w:fldCharType="begin"/></w:r><w:r>%s<w:instrText xml:space="preserve"> %s </w:instrText></w:r><w:r>%s<w:fldChar w:fldCharType="separate"/></w:r><w:r>%s<w:t>1</w:t></w:r><w:r>%s<w:fldChar w:fldCharType="end"/></w:r>`, rPr, rPr, instr, rPr, rPr, rPr)
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:ftr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:pPr><w:pBdr><w:top w:val="single" w:sz="4" w:space="4" w:color="E2E8F0"/></w:pBdr><w:tabs><w:tab w:val="right" w:pos="%d"/></w:tabs><w:spacing w:after="0"/></w:pPr><w:r>%s<w:t xml:space="preserve">报告编号  %s</w:t><w:tab/></w:r>%s%s%s%s%s</w:p></w:ftr>`,
		d.contentWidth(), rPr, escapeXML(SafeText(d.opts.Footer, 240)),
		run("第 "), field("PAGE"), run(" 页 / 共 "), field("NUMPAGES"), run(" 页"))
}
