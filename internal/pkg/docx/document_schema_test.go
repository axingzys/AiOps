package docx

import (
	"encoding/xml"
	"strings"
	"testing"
)

const (
	wordprocessingNamespace = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	drawingNamespace        = "http://schemas.openxmlformats.org/drawingml/2006/main"
)

type schemaElement struct {
	XMLName  xml.Name
	Attrs    []xml.Attr      `xml:",any,attr"`
	Children []schemaElement `xml:",any"`
}

// XML can be well-formed while violating the OOXML content models that Word
// requires. These checks cover the defects that caused Word's repair prompt.
func TestGeneratedDocumentsWordSchema(t *testing.T) {
	for _, name := range []string{"plain", "formatted", "report", "batch"} {
		t.Run(name, func(t *testing.T) {
			var data []byte
			var err error
			switch name {
			case "plain":
				doc := New()
				doc.Paragraph("Plain document")
				data, err = doc.Bytes()
			case "formatted":
				doc := NewWithOptions(DocumentOptions{Footer: "Report footer"})
				doc.Title("Report <&>")
				doc.InfoBox("Information")
				doc.MetricCards([]MetricCard{{Title: "CPU", Value: "12%"}})
				doc.StyledTable([]string{"Metric", "Value"}, [][]string{{"Memory", "40%"}}, TableOptions{
					FillFunc: func(_, _ int, _ string) string { return "F7F9FB" },
				})
				doc.RawBlock("Line one\nLine two")
				data, err = doc.Bytes()
			case "report":
				data, err = RenderHostInspectionReport(HostInspectionReport{
					BrandName: "opscenter",
					ReportNo:  "HIR-schema",
					HostName:  "host",
					HostIP:    "10.0.0.1",
					ConclusionBox: ReportCallout{Tone: "warning", Title: "存在预警风险", Body: "检查发现 1 项磁盘预警。"},
					KPICards:  []ReportKPICard{{Label: "检查通过率", Value: "90%", Subtext: "9/10", Tone: "warning"}},
					ResourceTable: InspectionAppendix{Title: "核心资源水位", Headers: []string{"项目", "当前值", "期望/标准", "状态"}, Rows: [][]string{{"CPU", "82.00%", "预警 ≥ 75%", "预警"}}},
				})
			case "batch":
				data, err = RenderHostInspectionBatch(HostInspectionBatch{
					BrandName:     "opscenter",
					BatchNo:       "HIB-schema",
					BatchName:     "hosts",
					TotalHosts:    2,
					ConclusionBox: ReportCallout{Tone: "danger", Title: "存在高风险项", Body: "1 台主机异常。"},
					KPICards:      []ReportKPICard{{Label: "受检主机", Value: "2", Subtext: "成功 2", Tone: "success"}},
					GroupTable:    InspectionAppendix{Headers: []string{"业务分组", "主机数", "异常", "通过率"}, Rows: [][]string{{"核心业务", "2", "1", "90.0%"}}},
				})
			}
			if err != nil {
				t.Fatal(err)
			}
			for part, raw := range readDocxFiles(t, data) {
				if !strings.HasSuffix(part, ".xml") {
					continue
				}
				var root schemaElement
				if err := xml.Unmarshal([]byte(raw), &root); err != nil {
					t.Fatalf("%s: %v", part, err)
				}
				checkWordSchema(t, part, root)
			}
		})
	}
}

func checkWordSchema(t *testing.T, part string, element schemaElement) {
	t.Helper()
	if element.XMLName.Space == wordprocessingNamespace {
		switch element.XMLName.Local {
		case "tbl":
			grids := 0
			for _, child := range element.Children {
				if child.XMLName == (xml.Name{Space: wordprocessingNamespace, Local: "tblGrid"}) {
					grids++
				}
			}
			if grids != 1 {
				t.Errorf("%s: table requires one column grid, got %d", part, grids)
			}
		case "shd":
			hasPattern := false
			for _, attr := range element.Attrs {
				if attr.Name == (xml.Name{Space: wordprocessingNamespace, Local: "val"}) && attr.Value != "" {
					hasPattern = true
				}
			}
			if !hasPattern {
				t.Errorf("%s: shading requires the w:val pattern attribute", part)
			}
		case "tblPr":
			checkSchemaOrder(t, part, element, []string{"tblW", "tblBorders", "tblLayout", "tblCellMar", "tblLook"})
		case "tblCellMar":
			checkSchemaOrder(t, part, element, []string{"top", "left", "bottom", "right"})
		case "tcPr":
			checkSchemaOrder(t, part, element, []string{"tcW", "gridSpan", "tcBorders", "shd", "tcMar", "vAlign"})
		case "pPr":
			checkSchemaOrder(t, part, element, []string{"pStyle", "keepNext", "keepLines", "pBdr", "shd", "tabs", "spacing", "ind", "jc", "rPr", "outlineLvl"})
		case "rPr":
			checkSchemaOrder(t, part, element, []string{"rFonts", "b", "bCs", "color", "sz", "szCs"})
		}
	}
	if element.XMLName.Space == drawingNamespace {
		switch element.XMLName.Local {
		case "fillStyleLst", "lnStyleLst", "effectStyleLst", "bgFillStyleLst":
			if len(element.Children) != 3 {
				t.Errorf("%s: %s requires three styles, got %d", part, element.XMLName.Local, len(element.Children))
			}
		case "majorFont", "minorFont":
			for i, name := range []string{"latin", "ea", "cs"} {
				if len(element.Children) <= i || element.Children[i].XMLName != (xml.Name{Space: drawingNamespace, Local: name}) {
					t.Errorf("%s: %s requires font child %s at position %d", part, element.XMLName.Local, name, i)
				}
			}
		}
	}
	for _, child := range element.Children {
		checkWordSchema(t, part, child)
	}
}

func checkSchemaOrder(t *testing.T, part string, element schemaElement, order []string) {
	t.Helper()
	previous := -1
	for _, child := range element.Children {
		if child.XMLName.Space != element.XMLName.Space {
			continue
		}
		for rank, name := range order {
			if child.XMLName.Local != name {
				continue
			}
			if rank <= previous {
				t.Errorf("%s: %s child %s is out of schema order", part, element.XMLName.Local, name)
			}
			previous = rank
			break
		}
	}
}
