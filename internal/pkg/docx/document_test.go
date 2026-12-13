package docx

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"io"
	"strings"
	"testing"
)

func TestRenderHostInspectionReportDocxStructureAndXML(t *testing.T) {
	data, err := RenderHostInspectionReport(HostInspectionReport{
		ReportNo:     "HIR<2026>&001",
		HostName:     "host\nname",
		HostIP:       "192.168.1.188",
		CheckSummary: "特殊字符 <tag> & \"quote\" \x01",
		CheckRows: [][]string{{
			"SSH 敏感端口监听范围较大", "tcp/22 0.0.0.0", "增加暴露面", "仅监听必要地址", "异常",
		}},
		MonitoringTables: []InspectionAppendix{{
			Title:   "资源概览",
			Headers: []string{"监控对象", "检测值", "阈值", "状态"},
			Rows:    [][]string{{"CPU 当前使用率", "10.55%", "< 75%", "正常"}},
		}, {
			Title:   "进程概览",
			Headers: []string{"PID", "进程名称", "CPU 使用率", "内存使用率", "命令"},
			Rows: [][]string{{
				"858", "opshub-agent", "0.18%", "0.03%",
				"/opt/app --password=leaked-password token=leaked-token Authorization: Bearer leaked-bearer",
			}},
		}},
	})
	if err != nil {
		t.Fatalf("RenderHostInspectionReport() error = %v", err)
	}

	files := readDocxFiles(t, data)
	for _, name := range []string{
		"[Content_Types].xml",
		"_rels/.rels",
		"docProps/core.xml",
		"docProps/app.xml",
		"word/document.xml",
		"word/_rels/document.xml.rels",
		"word/styles.xml",
		"word/stylesWithEffects.xml",
		"word/settings.xml",
		"word/webSettings.xml",
		"word/fontTable.xml",
		"word/theme/theme1.xml",
		"word/numbering.xml",
		"word/footer1.xml",
		"word/header1.xml",
	} {
		if files[name] == "" {
			t.Fatalf("missing docx file %s", name)
		}
	}
	for name, raw := range files {
		if strings.HasSuffix(name, ".xml") || strings.HasSuffix(name, ".rels") {
			assertXMLTokens(t, raw)
		}
	}

	documentXML := files["word/document.xml"]
	for _, leaked := range []string{"leaked-password", "leaked-token", "leaked-bearer", "\x01"} {
		if strings.Contains(documentXML, leaked) {
			t.Fatalf("document xml leaked %q: %s", leaked, documentXML)
		}
	}
	if !strings.Contains(documentXML, "&lt;tag&gt;") {
		t.Fatalf("document xml did not escape special chars: %s", documentXML)
	}
	if !strings.Contains(documentXML, "<w:br/>") {
		t.Fatalf("document xml did not preserve newline as break: %s", documentXML)
	}
	for _, expected := range []string{
		`w:orient="landscape"`,
		"主机巡检报告",
		"告警记录",
		"基础巡检",
		"资源概览",
		"进程概览",
		"SSH 敏感端口监听范围较大",
	} {
		if !strings.Contains(documentXML, expected) {
			t.Fatalf("document xml missing %q: %s", expected, documentXML)
		}
	}
	if strings.Contains(documentXML+files["word/footer1.xml"], "OpsHub") {
		t.Fatalf("host inspection report should not contain old brand OpsHub")
	}
	if !strings.Contains(files["docProps/app.xml"], "<Application>opscenter</Application>") {
		t.Fatal("document metadata missing opscenter application")
	}
	if !strings.Contains(files["word/footer1.xml"], "报告编号  HIR&lt;2026&gt;&amp;001") {
		t.Fatalf("footer xml missing escaped report number: %s", files["word/footer1.xml"])
	}
	if strings.Contains(files["docProps/core.xml"], "2026-01-01T00:00:00Z") {
		t.Fatalf("core.xml should not use hardcoded 2026-01-01 timestamp: %s", files["docProps/core.xml"])
	}
	if !strings.Contains(files["word/styles.xml"], `styleId="Heading1"`) || !strings.Contains(files["word/styles.xml"], `styleId="Heading2"`) {
		t.Fatalf("styles.xml missing Heading1/Heading2 outline styles")
	}
	if !strings.Contains(files["word/footer1.xml"], `w:sz w:val="16"`) || strings.Contains(files["word/footer1.xml"], `<w:r><w:t`) {
		t.Fatalf("footer runs should carry consistent rPr: %s", files["word/footer1.xml"])
	}
	if !strings.Contains(documentXML, `w:ascii="Consolas"`) {
		t.Fatalf("document xml missing Consolas monospace font for numeric/code columns")
	}
	if !strings.Contains(documentXML, `w:fill="1E3A5F"`) {
		t.Fatalf("document xml missing Executive Slate Navy table header fill")
	}
}

func TestRenderHostInspectionReportEmptyData(t *testing.T) {
	data, err := RenderHostInspectionReport(HostInspectionReport{ReportNo: "HIR-empty"})
	if err != nil {
		t.Fatalf("RenderHostInspectionReport() error = %v", err)
	}
	documentXML := readDocxFiles(t, data)["word/document.xml"]
	if !strings.Contains(documentXML, "无数据") {
		t.Fatalf("empty tables should contain placeholder: %s", documentXML)
	}
}

func TestSafeTextTruncatesAndMasks(t *testing.T) {
	text := SafeText(strings.Repeat("x", 20)+" secret=plain-secret", 12)
	if strings.Contains(text, "plain-secret") {
		t.Fatalf("SafeText leaked secret: %s", text)
	}
	if got := []rune(text); len(got) > 15 {
		t.Fatalf("SafeText length = %d, want truncated text", len(got))
	}
}

func readDocxFiles(t *testing.T, data []byte) map[string]string {
	t.Helper()
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("open docx zip: %v", err)
	}
	files := make(map[string]string)
	for _, file := range reader.File {
		rc, err := file.Open()
		if err != nil {
			t.Fatalf("open %s: %v", file.Name, err)
		}
		content, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("read %s: %v", file.Name, err)
		}
		files[file.Name] = string(content)
	}
	return files
}

func assertXMLTokens(t *testing.T, raw string) {
	t.Helper()
	decoder := xml.NewDecoder(strings.NewReader(raw))
	for {
		_, err := decoder.Token()
		if err == io.EOF {
			return
		}
		if err != nil {
			t.Fatalf("invalid xml: %v\n%s", err, raw)
		}
	}
}
