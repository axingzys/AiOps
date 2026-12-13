package docx

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	defaultParagraphLimit = 2000
	defaultCellLimit      = 500

	portraitPageWidth  = 11906
	portraitPageHeight = 16838
	portraitMargin     = 1080

	landscapePageWidth  = 16834
	landscapePageHeight = 11909
	landscapeMargin     = 648
	landscapeTableWidth = 15264
)

var keyValueSecretPattern = regexp.MustCompile(`(?i)(password|passwd|pwd|token|secret|access[_-]?key|private[_-]?key|authorization|credential)(\s*[:=]\s*)("[^"]*"|'[^']*'|[^\s,;&]+)`)
var flagSecretPattern = regexp.MustCompile(`(?i)(--(?:password|passwd|pwd|token|secret|access[_-]?key|private[_-]?key|authorization|credential)(?:=|\s+))("[^"]*"|'[^']*'|[^\s,;&]+)`)
var bearerSecretPattern = regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._~+/=-]+`)

type DocumentOptions struct {
	Landscape   bool
	Footer      string
	Title       string
	Subject     string
	Creator     string
	Brand       string
	CreatedAt   time.Time
	Page        *PageLayout
	Header      string
	HeaderRight string
	PageNumbers bool
}

type PageLayout struct {
	Width, Height            int
	Top, Right, Bottom, Left int
	Header, Footer           int
}

type Document struct {
	body strings.Builder
	opts DocumentOptions
}

type MetricCard struct {
	Title       string
	Value       string
	Description string
	Fill        string
	Color       string
}

type TableOptions struct {
	Width                    int
	Grid                     []int
	Border                   string
	InsideVColor             string
	BorderSz                 int
	Header                   string
	HeaderTextColor          string
	HeaderFontSize           int
	FontSize                 int
	CellLimit                int
	FillFunc                 func(row, col int, value string) string
	StyleFunc                func(row, col int, value string) (fill, color string, bold bool)
	MonoCols                 []bool
	RepeatHeader             bool
	CellMarginX, CellMarginY int
	LineSpacing              int
	HeaderAlign              string
	Alignments               []string
	BodyColor                string
	PreserveShortRows        bool
}

type paragraphOptions struct {
	Style        string
	Bold         bool
	Mono         bool
	Size         int
	Before       int
	After        int
	Color        string
	Align        string
	Limit        int
	Line         int
	KeepNext     bool
	BorderBottom string
	BorderLeft   string
	BorderLeftSz int
	Shading      string
}

type cellOptions struct {
	Bold     bool
	Size     int
	Fill     string
	Color    string
	Align    string
	Width    int
	CellSpan int
	Limit    int
}

func New() *Document {
	return NewWithOptions(DocumentOptions{})
}

func NewWithOptions(opts DocumentOptions) *Document {
	if opts.Creator == "" {
		opts.Creator = hostInspectionReportBrand
	}
	return &Document{opts: opts}
}

func (d *Document) Title(text string) {
	d.paragraph(text, paragraphOptions{Bold: true, Size: 34, After: 80, Color: "1F2937"})
}

func (d *Document) Subtitle(text string) {
	d.paragraph(text, paragraphOptions{Size: 20, After: 180, Color: "4B5563"})
}

func (d *Document) Heading(level int, text string) {
	size := 23
	if level <= 1 {
		size = 26
	}
	d.paragraph(text, paragraphOptions{Bold: true, Size: size, Before: 220, After: 110, Color: "111827"})
}

func (d *Document) Paragraph(text string) {
	d.paragraph(text, paragraphOptions{Size: 21, After: 120, Color: "374151"})
}

func (d *Document) InfoBox(text string) {
	d.table([][]tableCell{{
		{Text: text, Fill: "EAF2F8", Width: d.contentWidth(), Size: 20, Color: "374151", Limit: defaultParagraphLimit},
	}}, TableOptions{Width: d.contentWidth(), Grid: []int{d.contentWidth()}, Border: "BFD7EA", BorderSz: 8})
}

func (d *Document) KeyValues(rows [][2]string) {
	tableRows := make([][]string, 0, len(rows))
	for _, row := range rows {
		tableRows = append(tableRows, []string{row[0], row[1]})
	}
	d.Table([]string{"字段", "值"}, tableRows)
}

func (d *Document) KeyValueGrid(rows [][2]string) {
	width := d.contentWidth()
	colW := width / 4
	values := make([][]string, 0, (len(rows)+1)/2)
	for i := 0; i < len(rows); i += 2 {
		row := []string{rows[i][0], rows[i][1], "-", "-"}
		if i+1 < len(rows) {
			row[2] = rows[i+1][0]
			row[3] = rows[i+1][1]
		}
		values = append(values, row)
	}
	d.StyledTable([]string{"字段", "值", "字段", "值"}, values, TableOptions{
		Width:  width,
		Grid:   []int{colW, colW, colW, colW},
		Border: "D9DEE8",
		Header: "F3F6FA",
	})
}

func (d *Document) Table(headers []string, rows [][]string) {
	d.StyledTable(headers, rows, TableOptions{
		Width:  d.contentWidth(),
		Border: "D9DEE8",
		Header: "F3F6FA",
	})
}

func (d *Document) StyledTable(headers []string, rows [][]string, opts TableOptions) {
	if opts.Width == 0 {
		opts.Width = d.contentWidth()
	}
	if opts.Border == "" {
		opts.Border = "D9DEE8"
	}
	if opts.BorderSz == 0 {
		opts.BorderSz = 6
	}
	if opts.Header == "" {
		opts.Header = "F3F6FA"
	}
	if opts.FontSize == 0 {
		opts.FontSize = 18
	}
	if opts.CellLimit == 0 {
		opts.CellLimit = defaultCellLimit
	}
	colCount := len(headers)
	for _, row := range rows {
		if len(row) > colCount {
			colCount = len(row)
		}
	}
	if colCount == 0 {
		colCount = 1
	}
	grid := normalizeGrid(opts.Grid, colCount, opts.Width)
	opts.Grid = grid
	tableRows := make([][]tableCell, 0, len(rows)+1)
	if len(headers) > 0 {
		headerSize := firstPositive(opts.HeaderFontSize, opts.FontSize)
		headerColor := firstNonEmpty(opts.HeaderTextColor, opts.BodyColor)
		headerCells := make([]tableCell, colCount)
		for i := 0; i < colCount; i++ {
			headerCells[i] = tableCell{Text: valueAt(headers, i), Bold: true, Size: headerSize, Fill: opts.Header, Width: grid[i], Limit: opts.CellLimit, Align: opts.HeaderAlign, Line: opts.LineSpacing, KeepNext: opts.RepeatHeader, Color: headerColor}
		}
		tableRows = append(tableRows, headerCells)
	}
	if len(rows) == 0 {
		empty := make([]tableCell, colCount)
		empty[0] = tableCell{Text: "无数据", Size: opts.FontSize, Width: grid[0], Limit: opts.CellLimit, Color: "64748B"}
		for i := 1; i < colCount; i++ {
			empty[i] = tableCell{Text: "-", Size: opts.FontSize, Width: grid[i], Limit: opts.CellLimit, Color: "64748B"}
		}
		tableRows = append(tableRows, empty)
	} else {
		for rowIndex, row := range rows {
			cells := make([]tableCell, colCount)
			for colIndex := 0; colIndex < colCount; colIndex++ {
				text := valueAt(row, colIndex)
				fill := ""
				color := opts.BodyColor
				bold := false
				if opts.StyleFunc != nil {
					var customColor string
					fill, customColor, bold = opts.StyleFunc(rowIndex, colIndex, text)
					if customColor != "" {
						color = customColor
					}
				} else if opts.FillFunc != nil {
					fill = opts.FillFunc(rowIndex, colIndex, text)
				}
				align := ""
				if colIndex < len(opts.Alignments) {
					align = opts.Alignments[colIndex]
				}
				mono := false
				if colIndex < len(opts.MonoCols) {
					mono = opts.MonoCols[colIndex]
				}
				cells[colIndex] = tableCell{Text: text, Bold: bold, Mono: mono, Size: opts.FontSize, Fill: fill, Width: grid[colIndex], Limit: opts.CellLimit, Align: align, Line: opts.LineSpacing, Color: color}
			}
			tableRows = append(tableRows, cells)
		}
	}
	d.table(tableRows, opts)
}

func (d *Document) MetricCards(cards []MetricCard) {
	if len(cards) == 0 {
		return
	}
	width := d.contentWidth()
	cellWidth := width / len(cards)
	d.body.WriteString(`<w:tbl>`)
	d.writeTablePr(TableOptions{Width: width, Grid: repeatWidth(cellWidth, len(cards)), Border: "C8D6E5", BorderSz: 8})
	d.body.WriteString(`<w:tr>`)
	for _, card := range cards {
		fill := firstNonEmpty(card.Fill, "EEF2FF")
		color := firstNonEmpty(card.Color, "1F2937")
		d.body.WriteString(`<w:tc><w:tcPr>`)
		d.body.WriteString(fmt.Sprintf(`<w:tcW w:w="%d" w:type="dxa"/>`, cellWidth))
		d.body.WriteString(fmt.Sprintf(`<w:shd w:val="clear" w:fill="%s"/>`, escapeXMLAttr(fill)))
		d.body.WriteString(`<w:vAlign w:val="center"/></w:tcPr>`)
		d.cellParagraph(card.Title, paragraphOptions{Bold: true, Size: 18, Color: color, After: 20, Limit: 120})
		d.cellParagraph(card.Value, paragraphOptions{Bold: true, Size: 30, Color: color, After: 20, Limit: 120})
		d.cellParagraph(card.Description, paragraphOptions{Size: 16, Color: "4B5563", Limit: 220})
		d.body.WriteString(`</w:tc>`)
	}
	d.body.WriteString(`</w:tr></w:tbl>`)
}

func (d *Document) RawBlock(text string) {
	d.table([][]tableCell{{
		{Text: text, Fill: "F8FAFC", Width: d.contentWidth(), Size: 16, Color: "374151", Limit: 5000},
	}}, TableOptions{Width: d.contentWidth(), Grid: []int{d.contentWidth()}, Border: "D9DEE8", BorderSz: 6})
}

func (d *Document) Bytes() ([]byte, error) {
	documentXML := d.documentXML()

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, file := range d.packageFiles(documentXML) {
		w, err := zw.Create(file.name)
		if err != nil {
			_ = zw.Close()
			return nil, err
		}
		if _, err := io.WriteString(w, file.content); err != nil {
			_ = zw.Close()
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type tableCell struct {
	Text        string
	Bold        bool
	Mono        bool
	Size        int
	Fill        string
	Color       string
	Align       string
	Width       int
	CellSpan    int
	Limit       int
	Line        int
	KeepNext    bool
	BorderTop   string
	BorderTopSz int
	BorderLeft  string
	BorderLeftSz int
}

type packageFile struct {
	name    string
	content string
}

func (d *Document) paragraph(text string, opts paragraphOptions) {
	d.body.WriteString(`<w:p>`)
	d.paragraphPr(opts)
	d.writeRun(text, opts.Bold, opts.Mono, opts.Size, opts.Color, firstPositive(opts.Limit, defaultParagraphLimit))
	d.body.WriteString(`</w:p>`)
}

func (d *Document) cellParagraph(text string, opts paragraphOptions) {
	d.body.WriteString(`<w:p>`)
	d.paragraphPr(opts)
	d.writeRun(text, opts.Bold, opts.Mono, opts.Size, opts.Color, firstPositive(opts.Limit, defaultCellLimit))
	d.body.WriteString(`</w:p>`)
}

func (d *Document) paragraphPr(opts paragraphOptions) {
	d.body.WriteString(`<w:pPr>`)
	if opts.Style != "" {
		d.body.WriteString(fmt.Sprintf(`<w:pStyle w:val="%s"/>`, escapeXMLAttr(opts.Style)))
	}
	if opts.KeepNext {
		d.body.WriteString(`<w:keepNext/>`)
	} else {
		d.body.WriteString(`<w:keepNext w:val="0"/>`)
	}
	if opts.BorderBottom != "" || opts.BorderLeft != "" {
		d.body.WriteString(`<w:pBdr>`)
		if opts.BorderLeft != "" {
			sz := firstPositive(opts.BorderLeftSz, 24)
			d.body.WriteString(fmt.Sprintf(`<w:left w:val="single" w:sz="%d" w:space="8" w:color="%s"/>`, sz, escapeXMLAttr(opts.BorderLeft)))
		}
		if opts.BorderBottom != "" {
			d.body.WriteString(fmt.Sprintf(`<w:bottom w:val="single" w:sz="6" w:space="4" w:color="%s"/>`, escapeXMLAttr(opts.BorderBottom)))
		}
		d.body.WriteString(`</w:pBdr>`)
	}
	if opts.Shading != "" {
		d.body.WriteString(fmt.Sprintf(`<w:shd w:val="clear" w:fill="%s"/>`, escapeXMLAttr(opts.Shading)))
	}
	if opts.Line > 0 {
		d.body.WriteString(fmt.Sprintf(`<w:spacing w:before="%d" w:after="%d" w:line="%d" w:lineRule="auto"/>`, opts.Before, opts.After, opts.Line))
	} else if opts.Before > 0 || opts.After > 0 {
		d.body.WriteString(fmt.Sprintf(`<w:spacing w:before="%d" w:after="%d"/>`, opts.Before, opts.After))
	}
	if opts.Align != "" {
		d.body.WriteString(fmt.Sprintf(`<w:jc w:val="%s"/>`, escapeXMLAttr(opts.Align)))
	}
	d.body.WriteString(`</w:pPr>`)
}

func (d *Document) table(rows [][]tableCell, opts TableOptions) {
	if opts.Width == 0 {
		opts.Width = d.contentWidth()
	}
	if opts.Border == "" {
		opts.Border = "D9DEE8"
	}
	if opts.BorderSz == 0 {
		opts.BorderSz = 6
	}
	d.body.WriteString(`<w:tbl>`)
	d.writeTablePr(opts)
	for index, row := range rows {
		d.body.WriteString(`<w:tr>`)
		if index == 0 && opts.RepeatHeader {
			d.body.WriteString(`<w:trPr><w:cantSplit/><w:tblHeader/></w:trPr>`)
		} else if opts.PreserveShortRows {
			short := true
			for _, cell := range row {
				if utf8.RuneCountInString(cell.Text) > 80 || strings.Count(cell.Text, "\n") > 2 {
					short = false
					break
				}
			}
			if short {
				d.body.WriteString(`<w:trPr><w:cantSplit/></w:trPr>`)
			}
		}
		for _, cell := range row {
			d.writeCell(cell)
		}
		d.body.WriteString(`</w:tr>`)
	}
	d.body.WriteString(`</w:tbl>`)
}

func (d *Document) writeTablePr(opts TableOptions) {
	d.body.WriteString(`<w:tblPr>`)
	d.body.WriteString(fmt.Sprintf(`<w:tblW w:type="dxa" w:w="%d"/>`, opts.Width))
	// CT_TblPr requires borders before layout, cell margins and table look.
	d.body.WriteString(`<w:tblBorders>`)
	insideV := firstNonEmpty(opts.InsideVColor, opts.Border)
	for _, border := range []string{"top", "left", "bottom", "right", "insideH", "insideV"} {
		color := opts.Border
		if border == "insideV" {
			color = insideV
		}
		d.body.WriteString(fmt.Sprintf(`<w:%s w:val="single" w:sz="%d" w:space="0" w:color="%s"/>`, border, opts.BorderSz, escapeXMLAttr(color)))
	}
	d.body.WriteString(`</w:tblBorders>`)
	d.body.WriteString(`<w:tblLayout w:type="fixed"/>`)
	if opts.CellMarginX > 0 || opts.CellMarginY > 0 {
		d.body.WriteString(fmt.Sprintf(`<w:tblCellMar><w:top w:w="%d" w:type="dxa"/><w:left w:w="%d" w:type="dxa"/><w:bottom w:w="%d" w:type="dxa"/><w:right w:w="%d" w:type="dxa"/></w:tblCellMar>`, opts.CellMarginY, opts.CellMarginX, opts.CellMarginY, opts.CellMarginX))
	}
	d.body.WriteString(`<w:tblLook w:firstColumn="1" w:firstRow="1" w:lastColumn="0" w:lastRow="0" w:noHBand="0" w:noVBand="1" w:val="04A0"/>`)
	d.body.WriteString(`</w:tblPr>`)
	if len(opts.Grid) > 0 {
		d.body.WriteString(`<w:tblGrid>`)
		for _, width := range opts.Grid {
			d.body.WriteString(fmt.Sprintf(`<w:gridCol w:w="%d"/>`, width))
		}
		d.body.WriteString(`</w:tblGrid>`)
	}
}

func (d *Document) writeCell(cell tableCell) {
	if cell.Size == 0 {
		cell.Size = 18
	}
	if cell.Limit == 0 {
		cell.Limit = defaultCellLimit
	}
	d.body.WriteString(`<w:tc><w:tcPr>`)
	if cell.Width > 0 {
		d.body.WriteString(fmt.Sprintf(`<w:tcW w:w="%d" w:type="dxa"/>`, cell.Width))
	}
	if cell.CellSpan > 1 {
		d.body.WriteString(fmt.Sprintf(`<w:gridSpan w:val="%d"/>`, cell.CellSpan))
	}
	if cell.BorderTop != "" || cell.BorderLeft != "" {
		d.body.WriteString(`<w:tcBorders>`)
		if cell.BorderTop != "" {
			sz := firstPositive(cell.BorderTopSz, 18)
			d.body.WriteString(fmt.Sprintf(`<w:top w:val="single" w:sz="%d" w:space="0" w:color="%s"/>`, sz, escapeXMLAttr(cell.BorderTop)))
		}
		if cell.BorderLeft != "" {
			sz := firstPositive(cell.BorderLeftSz, 24)
			d.body.WriteString(fmt.Sprintf(`<w:left w:val="single" w:sz="%d" w:space="0" w:color="%s"/>`, sz, escapeXMLAttr(cell.BorderLeft)))
		}
		d.body.WriteString(`</w:tcBorders>`)
	}
	if cell.Fill != "" {
		d.body.WriteString(fmt.Sprintf(`<w:shd w:val="clear" w:fill="%s"/>`, escapeXMLAttr(cell.Fill)))
	}
	d.body.WriteString(`<w:vAlign w:val="center"/></w:tcPr><w:p>`)
	d.paragraphPr(paragraphOptions{Align: cell.Align, Line: cell.Line, KeepNext: cell.KeepNext})
	d.writeRun(cell.Text, cell.Bold, cell.Mono, cell.Size, cell.Color, cell.Limit)
	d.body.WriteString(`</w:p></w:tc>`)
}

func (d *Document) writeRun(text string, bold bool, mono bool, size int, color string, limit int) {
	text = SafeText(text, limit)
	parts := strings.Split(text, "\n")
	latinFont := "Segoe UI"
	if mono {
		latinFont = "Consolas"
	}
	for index, part := range parts {
		if index > 0 {
			d.body.WriteString(`<w:r><w:br/></w:r>`)
		}
		d.body.WriteString(`<w:r>`)
		if bold || mono || size > 0 || color != "" {
			d.body.WriteString(`<w:rPr>`)
			d.body.WriteString(fmt.Sprintf(`<w:rFonts w:ascii="%s" w:hAnsi="%s" w:eastAsia="Microsoft YaHei" w:cs="%s"/>`, latinFont, latinFont, latinFont))
			if bold {
				d.body.WriteString(`<w:b/><w:bCs/>`)
			}
			if color != "" {
				d.body.WriteString(fmt.Sprintf(`<w:color w:val="%s"/>`, escapeXMLAttr(color)))
			}
			if size > 0 {
				d.body.WriteString(fmt.Sprintf(`<w:sz w:val="%d"/><w:szCs w:val="%d"/>`, size, size))
			}
			d.body.WriteString(`</w:rPr>`)
		}
		d.body.WriteString(`<w:t xml:space="preserve">`)
		d.body.WriteString(escapeXML(part))
		d.body.WriteString(`</w:t></w:r>`)
	}
}

func (d *Document) documentXML() string {
	pageW, pageH, margin := portraitPageWidth, portraitPageHeight, portraitMargin
	orientation := ""
	if d.opts.Landscape {
		pageW, pageH, margin = landscapePageWidth, landscapePageHeight, landscapeMargin
		orientation = ` w:orient="landscape"`
	}
	layout := PageLayout{Width: pageW, Height: pageH, Top: margin, Right: margin, Bottom: margin, Left: margin, Header: 720, Footer: 720}
	if d.opts.Page != nil {
		layout = *d.opts.Page
	}
	var document strings.Builder
	document.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	document.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">`)
	document.WriteString(`<w:body>`)
	document.WriteString(d.body.String())
	document.WriteString(`<w:sectPr>`)
	if d.opts.Header != "" || d.opts.HeaderRight != "" {
		document.WriteString(`<w:headerReference w:type="default" r:id="rId6"/>`)
	}
	if d.opts.Footer != "" {
		document.WriteString(`<w:footerReference w:type="default" r:id="rId5"/>`)
	}
	document.WriteString(fmt.Sprintf(`<w:pgSz w:w="%d" w:h="%d"%s/>`, layout.Width, layout.Height, orientation))
	document.WriteString(fmt.Sprintf(`<w:pgMar w:top="%d" w:right="%d" w:bottom="%d" w:left="%d" w:header="%d" w:footer="%d" w:gutter="0"/>`, layout.Top, layout.Right, layout.Bottom, layout.Left, layout.Header, layout.Footer))
	document.WriteString(`<w:cols w:space="720"/><w:docGrid w:linePitch="360"/></w:sectPr>`)
	document.WriteString(`</w:body></w:document>`)
	return document.String()
}

func (d *Document) packageFiles(documentXML string) []packageFile {
	hasFooter := d.opts.Footer != ""
	contentTypes, rels := contentTypesXML(hasFooter), documentRelsXML(hasFooter)
	if d.opts.Header != "" || d.opts.HeaderRight != "" {
		contentTypes = strings.Replace(contentTypes, `</Types>`, `<Override PartName="/word/header1.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.header+xml"/></Types>`, 1)
		rels = strings.Replace(rels, `</Relationships>`, `<Relationship Id="rId6" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/header" Target="header1.xml"/></Relationships>`, 1)
	}
	files := []packageFile{
		{"[Content_Types].xml", contentTypes},
		{"_rels/.rels", packageRelsXML},
		{"docProps/core.xml", coreXML(d.opts)},
		{"docProps/app.xml", appXML},
		{"word/document.xml", documentXML},
		{"word/_rels/document.xml.rels", rels},
		{"word/styles.xml", stylesXML},
		{"word/stylesWithEffects.xml", stylesXML},
		{"word/settings.xml", settingsXML},
		{"word/webSettings.xml", webSettingsXML},
		{"word/fontTable.xml", fontTableXML},
		{"word/theme/theme1.xml", themeXML},
		{"word/numbering.xml", numberingXML},
	}
	if hasFooter {
		footer := footerXML(d.opts.Footer)
		if d.opts.PageNumbers {
			footer = d.reportFooterXML()
		}
		files = append(files, packageFile{"word/footer1.xml", footer})
	}
	if d.opts.Header != "" || d.opts.HeaderRight != "" {
		files = append(files, packageFile{"word/header1.xml", d.reportHeaderXML()})
	}
	return files
}

func (d *Document) contentWidth() int {
	if d.opts.Page != nil {
		return d.opts.Page.Width - d.opts.Page.Left - d.opts.Page.Right
	}
	if d.opts.Landscape {
		return landscapeTableWidth
	}
	return portraitPageWidth - 2*portraitMargin
}

func SafeText(value string, limit int) string {
	value = strings.TrimSpace(cleanXMLText(value))
	if value == "" {
		return "-"
	}
	value = maskSensitive(value)
	if limit > 0 && utf8.RuneCountInString(value) > limit {
		runes := []rune(value)
		value = string(runes[:limit]) + "..."
	}
	return value
}

func maskSensitive(value string) string {
	value = bearerSecretPattern.ReplaceAllString(value, `$1******`)
	value = keyValueSecretPattern.ReplaceAllString(value, `$1$2******`)
	value = flagSecretPattern.ReplaceAllString(value, `$1******`)
	return value
}

func cleanXMLText(value string) string {
	if value == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range value {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			b.WriteRune(r)
		case r >= 0x20 && r <= 0xD7FF:
			b.WriteRune(r)
		case r >= 0xE000 && r <= 0xFFFD:
			b.WriteRune(r)
		case r >= 0x10000 && r <= 0x10FFFF:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func escapeXML(value string) string {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(value))
	return buf.String()
}

func escapeXMLAttr(value string) string {
	return escapeXML(value)
}

func normalizeGrid(grid []int, colCount int, width int) []int {
	if len(grid) >= colCount {
		return grid[:colCount]
	}
	if colCount <= 0 {
		return nil
	}
	result := make([]int, colCount)
	copy(result, grid)
	remainingWidth := width
	for _, value := range grid {
		remainingWidth -= value
	}
	remainingCols := colCount - len(grid)
	defaultWidth := width / colCount
	if remainingCols > 0 && remainingWidth > 0 {
		defaultWidth = remainingWidth / remainingCols
	}
	for i := len(grid); i < colCount; i++ {
		result[i] = defaultWidth
	}
	return result
}

func repeatWidth(width, count int) []int {
	result := make([]int, count)
	for i := range result {
		result[i] = width
	}
	return result
}

func valueAt(values []string, index int) string {
	if index >= 0 && index < len(values) {
		return values[index]
	}
	return "-"
}

func firstPositive(values ...int) int {
	for _, value := range values {
		if value > 0 {
			return value
		}
	}
	return 0
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func contentTypesXML(hasFooter bool) string {
	footer := ""
	if hasFooter {
		footer = `  <Override PartName="/word/footer1.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.footer+xml"/>
`
	}
	return `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
  <Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
  <Default Extension="xml" ContentType="application/xml"/>
  <Override PartName="/docProps/core.xml" ContentType="application/vnd.openxmlformats-package.core-properties+xml"/>
  <Override PartName="/docProps/app.xml" ContentType="application/vnd.openxmlformats-officedocument.extended-properties+xml"/>
  <Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>
  <Override PartName="/word/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml"/>
  <Override PartName="/word/stylesWithEffects.xml" ContentType="application/vnd.ms-word.stylesWithEffects+xml"/>
  <Override PartName="/word/settings.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.settings+xml"/>
  <Override PartName="/word/webSettings.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.webSettings+xml"/>
  <Override PartName="/word/fontTable.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.fontTable+xml"/>
  <Override PartName="/word/theme/theme1.xml" ContentType="application/vnd.openxmlformats-officedocument.theme+xml"/>
  <Override PartName="/word/numbering.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.numbering+xml"/>
` + footer + `</Types>`
}

const packageRelsXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>
  <Relationship Id="rId2" Type="http://schemas.openxmlformats.org/package/2006/relationships/metadata/core-properties" Target="docProps/core.xml"/>
  <Relationship Id="rId3" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/extended-properties" Target="docProps/app.xml"/>
</Relationships>`

func documentRelsXML(hasFooter bool) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	b.WriteString(`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`)
	b.WriteString(`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>`)
	b.WriteString(`<Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/settings" Target="settings.xml"/>`)
	b.WriteString(`<Relationship Id="rId3" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/fontTable" Target="fontTable.xml"/>`)
	b.WriteString(`<Relationship Id="rId4" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/theme" Target="theme/theme1.xml"/>`)
	if hasFooter {
		b.WriteString(`<Relationship Id="rId5" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/footer" Target="footer1.xml"/>`)
	}
	b.WriteString(`</Relationships>`)
	return b.String()
}

func coreXML(opts DocumentOptions) string {
	brand := firstNonEmpty(opts.Brand, hostInspectionReportBrand)
	title := firstNonEmpty(opts.Title, brand+" DOCX Report")
	subject := firstNonEmpty(opts.Subject, title)
	creator := firstNonEmpty(opts.Creator, brand)
	createdAt := opts.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	} else {
		createdAt = createdAt.UTC()
	}
	ts := createdAt.Format("2006-01-02T15:04:05Z")
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<cp:coreProperties xmlns:cp="http://schemas.openxmlformats.org/package/2006/metadata/core-properties" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:dcterms="http://purl.org/dc/terms/" xmlns:dcmitype="http://purl.org/dc/dcmitype/" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance">
  <dc:title>%s</dc:title>
  <dc:subject>%s</dc:subject>
  <dc:creator>%s</dc:creator>
  <cp:lastModifiedBy>%s</cp:lastModifiedBy>
  <dcterms:created xsi:type="dcterms:W3CDTF">%s</dcterms:created>
  <dcterms:modified xsi:type="dcterms:W3CDTF">%s</dcterms:modified>
</cp:coreProperties>`, escapeXML(title), escapeXML(subject), escapeXML(creator), escapeXML(creator), ts, ts)
}

func footerXML(text string) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:ftr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
  <w:p>
    <w:pPr><w:jc w:val="center"/></w:pPr>
    <w:r><w:rPr><w:rFonts w:ascii="Segoe UI" w:hAnsi="Segoe UI" w:eastAsia="Microsoft YaHei" w:cs="Segoe UI"/><w:color w:val="64748B"/><w:sz w:val="16"/><w:szCs w:val="16"/></w:rPr><w:t xml:space="preserve">%s</w:t></w:r>
  </w:p>
</w:ftr>`, escapeXML(SafeText(text, 240)))
}

const appXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Properties xmlns="http://schemas.openxmlformats.org/officeDocument/2006/extended-properties" xmlns:vt="http://schemas.openxmlformats.org/officeDocument/2006/docPropsVTypes">
  <Application>opscenter</Application>
  <DocSecurity>0</DocSecurity>
  <ScaleCrop>false</ScaleCrop>
  <Company>opscenter</Company>
  <LinksUpToDate>false</LinksUpToDate>
  <SharedDoc>false</SharedDoc>
  <HyperlinksChanged>false</HyperlinksChanged>
  <AppVersion>1.0</AppVersion>
</Properties>`

const stylesXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
  <w:docDefaults>
    <w:rPrDefault><w:rPr><w:rFonts w:ascii="Segoe UI" w:eastAsia="Microsoft YaHei" w:hAnsi="Segoe UI" w:cs="Segoe UI"/><w:color w:val="1E293B"/><w:sz w:val="19"/><w:szCs w:val="19"/></w:rPr></w:rPrDefault>
    <w:pPrDefault><w:pPr><w:spacing w:after="80" w:line="276" w:lineRule="auto"/></w:pPr></w:pPrDefault>
  </w:docDefaults>
  <w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/><w:qFormat/></w:style>
  <w:style w:type="paragraph" w:styleId="Heading1"><w:name w:val="heading 1"/><w:basedOn w:val="Normal"/><w:next w:val="Normal"/><w:qFormat/><w:pPr><w:keepNext/><w:spacing w:before="240" w:after="100"/><w:outlineLvl w:val="0"/></w:pPr><w:rPr><w:rFonts w:ascii="Segoe UI" w:eastAsia="Microsoft YaHei" w:hAnsi="Segoe UI" w:cs="Segoe UI"/><w:b/><w:bCs/><w:color w:val="0F172A"/><w:sz w:val="26"/><w:szCs w:val="26"/></w:rPr></w:style>
  <w:style w:type="paragraph" w:styleId="Heading2"><w:name w:val="heading 2"/><w:basedOn w:val="Normal"/><w:next w:val="Normal"/><w:qFormat/><w:pPr><w:keepNext/><w:spacing w:before="160" w:after="80"/><w:outlineLvl w:val="1"/></w:pPr><w:rPr><w:rFonts w:ascii="Segoe UI" w:eastAsia="Microsoft YaHei" w:hAnsi="Segoe UI" w:cs="Segoe UI"/><w:b/><w:bCs/><w:color w:val="1E293B"/><w:sz w:val="21"/><w:szCs w:val="21"/></w:rPr></w:style>
</w:styles>`

const settingsXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:settings xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
  <w:zoom w:percent="100"/>
  <w:defaultTabStop w:val="720"/>
  <w:characterSpacingControl w:val="doNotCompress"/>
  <w:compat><w:compatSetting w:name="compatibilityMode" w:uri="http://schemas.microsoft.com/office/word" w:val="15"/></w:compat>
</w:settings>`

const webSettingsXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:webSettings xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
  <w:optimizeForBrowser/>
</w:webSettings>`

const fontTableXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:fonts xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
  <w:font w:name="Microsoft YaHei"><w:charset w:val="86"/><w:family w:val="swiss"/></w:font>
  <w:font w:name="Segoe UI"><w:charset w:val="00"/><w:family w:val="swiss"/></w:font>
  <w:font w:name="Consolas"><w:charset w:val="00"/><w:family w:val="modern"/></w:font>
  <w:font w:name="PingFang SC"><w:charset w:val="86"/><w:family w:val="swiss"/></w:font>
  <w:font w:name="Noto Sans CJK SC"><w:charset w:val="86"/><w:family w:val="swiss"/></w:font>
</w:fonts>`

const numberingXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:numbering xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"/>`

const themeXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<a:theme xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" name="opscenter">
  <a:themeElements>
    <a:clrScheme name="opscenter">
      <a:dk1><a:srgbClr val="0F172A"/></a:dk1>
      <a:lt1><a:srgbClr val="FFFFFF"/></a:lt1>
      <a:dk2><a:srgbClr val="334155"/></a:dk2>
      <a:lt2><a:srgbClr val="F8FAFC"/></a:lt2>
      <a:accent1><a:srgbClr val="1E3A5F"/></a:accent1>
      <a:accent2><a:srgbClr val="2563EB"/></a:accent2>
      <a:accent3><a:srgbClr val="D97706"/></a:accent3>
      <a:accent4><a:srgbClr val="15803D"/></a:accent4>
      <a:accent5><a:srgbClr val="DC2626"/></a:accent5>
      <a:accent6><a:srgbClr val="64748B"/></a:accent6>
      <a:hlink><a:srgbClr val="2563EB"/></a:hlink>
      <a:folHlink><a:srgbClr val="475569"/></a:folHlink>
    </a:clrScheme>
    <a:fontScheme name="opscenter"><a:majorFont><a:latin typeface="Segoe UI"/><a:ea typeface="Microsoft YaHei"/><a:cs typeface=""/></a:majorFont><a:minorFont><a:latin typeface="Segoe UI"/><a:ea typeface="Microsoft YaHei"/><a:cs typeface=""/></a:minorFont></a:fontScheme>
    <a:fmtScheme name="opscenter">
      <a:fillStyleLst>
        <a:solidFill><a:schemeClr val="phClr"/></a:solidFill>
        <a:solidFill><a:schemeClr val="phClr"/></a:solidFill>
        <a:solidFill><a:schemeClr val="phClr"/></a:solidFill>
      </a:fillStyleLst>
      <a:lnStyleLst>
        <a:ln w="6350" cap="flat" cmpd="sng" algn="ctr"><a:solidFill><a:schemeClr val="phClr"/></a:solidFill></a:ln>
        <a:ln w="12700" cap="flat" cmpd="sng" algn="ctr"><a:solidFill><a:schemeClr val="phClr"/></a:solidFill></a:ln>
        <a:ln w="19050" cap="flat" cmpd="sng" algn="ctr"><a:solidFill><a:schemeClr val="phClr"/></a:solidFill></a:ln>
      </a:lnStyleLst>
      <a:effectStyleLst>
        <a:effectStyle><a:effectLst/></a:effectStyle>
        <a:effectStyle><a:effectLst/></a:effectStyle>
        <a:effectStyle><a:effectLst/></a:effectStyle>
      </a:effectStyleLst>
      <a:bgFillStyleLst>
        <a:solidFill><a:schemeClr val="phClr"/></a:solidFill>
        <a:solidFill><a:schemeClr val="phClr"/></a:solidFill>
        <a:solidFill><a:schemeClr val="phClr"/></a:solidFill>
      </a:bgFillStyleLst>
    </a:fmtScheme>
  </a:themeElements>
</a:theme>`
