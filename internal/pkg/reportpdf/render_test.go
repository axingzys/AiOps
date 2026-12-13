package reportpdf

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/ydcloud-dy/opshub/internal/pkg/docx"
)

func TestRenderBatchAndSingleHTMLContainsTier1SectionsAndEscapesXSS(t *testing.T) {
	batch := docx.HostInspectionBatch{
		BrandName:    "opscenter",
		BatchNo:      "HIB-20261202-001",
		BatchName:    "生产核心集群巡检 <script>alert(1)</script>",
		TotalHosts:   4,
		OperatorName: "admin",
		GeneratedAt:  "2026-12-02 22:00:00",
		DurationText: "12 秒",
		ConclusionBox: docx.ReportCallout{
			Tone:  "warning",
			Title: "存在预警项 · 建议关注",
			Body:  "共纳入 4 台主机，综合通过率 92.5%。",
		},
		KPICards: []docx.ReportKPICard{
			{Label: "受检主机", Value: "4 台", Subtext: "成功 3 · 部分 1", Tone: "warning"},
			{Label: "检查通过率", Value: "92.5%", Subtext: "正常 37 / 适用 40", Tone: "warning"},
		},
		HealthSegments: []docx.ReportChartSegment{
			{Label: "正常无异常", Value: 3, Color: "#16A34A"},
			{Label: "预警", Value: 1, Color: "#D97706"},
		},
		CategoryBars: []docx.ReportBarItem{
			{Label: "磁盘", Value: 2, Display: "2 项（2 台）", Color: "#D97706"},
		},
		ResourceTopBars: []docx.ReportResourceBar{
			{Host: "10.0.0.1", CPU: 45, Memory: 78, Disk: 82},
		},
		Comparison: &docx.BatchComparisonSummary{
			Note:    "新增 1 项、持续 1 项、已恢复 2 项",
			Headers: []string{"主机", "变更类型", "检查项目", "严重度", "当前状态", "对比说明"},
			Rows:    [][]string{{"10.0.0.1", "新增", "磁盘容量预警", "预警", "异常", "首次达到阈值"}},
		},
		GroupTable: docx.InspectionAppendix{
			Headers: []string{"业务分组", "主机数", "成功", "部分/失败", "高危/严重", "预警", "通过率", "告警次数"},
			Rows:    [][]string{{"核心交易", "4", "3", "1", "0", "2", "92.5%", "1"}},
		},
		CommonIssueTable: docx.InspectionAppendix{
			Headers: []string{"编号", "检查项目", "严重度", "影响台数", "示例主机", "统一治理建议"},
			Rows:    [][]string{{"01", "敏感端口监听", "预警", "2", "10.0.0.1", "收敛监听地址"}},
		},
		PriorityTable: docx.InspectionAppendix{
			Headers: []string{"编号", "主机", "级别", "检查项目", "检测值 / 判定标准", "影响与修复建议", "闭环状态"},
			Rows:    [][]string{{"01", "10.0.0.1", "预警", "根磁盘使用率", "82.00%", "建议：清理日志", "已认领（张三）"}},
		},
		HostTable: docx.InspectionAppendix{
			Headers: []string{"主机", "系统", "执行状态", "检查项", "正常", "异常", "数据不足", "进程数量", "启用规则数", "周期内告警次数"},
			Rows:    [][]string{{"10.0.0.1", "Ubuntu 22.04", "成功", "10", "9", "1", "0", "32", "4", "1"}},
		},
		ResourceTable: docx.InspectionAppendix{
			Headers: []string{"主机", "分组 / 系统", "硬件规格", "CPU（当前/峰值）", "内存（当前/峰值）", "最大磁盘/挂载点", "Load1 / IO 峰值", "运行时长"},
			Rows:    [][]string{{"10.0.0.1", "核心交易", "8C / 32 GiB", "22.0% / 45.0%", "64.0% / 78.0%", "82.0% (/)", "Load 1.20", "45天"}},
		},
		MonitoringCoverageTable: docx.InspectionAppendix{
			Headers: []string{"监控来源", "规则数", "启用数", "正常", "异常", "数据不足", "覆盖率", "告警次数"},
			Rows:    [][]string{{"主机告警规则", "4", "4", "3", "1", "0", "100.0%", "1"}},
		},
		DataCredibilityTable: docx.InspectionAppendix{
			Headers: []string{"状态", "主机数", "说明"},
			Rows:    [][]string{{"完整", "4", "所有适用检查均有有效证据"}},
		},
		ThresholdTable: docx.InspectionAppendix{
			Headers: []string{"检查维度", "阈值口径", "评估说明"},
			Rows:    [][]string{{"CPU", "预警 >= 75%，高风险 >= 90%", "合并评估"}},
		},
	}

	batchHTML, err := RenderHostInspectionBatchHTML(batch)
	if err != nil {
		t.Fatalf("RenderHostInspectionBatchHTML() error = %v", err)
	}
	if strings.Contains(batchHTML, "<script>alert(1)</script>") {
		t.Fatal("XSS script tag was not escaped")
	}
	if !strings.Contains(batchHTML, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Fatal("expected escaped batch name in HTML")
	}
	for _, want := range []string{
		"主机巡检汇总报告", "<svg", "一、巡检概览与变化趋势", "二、重点风险与处置建议",
		"三、主机健康与资源水位全景", "四、监控规则覆盖与周期告警", "五、数据可信度与巡检口径",
		"交付签核", "核心交易", "82.0% (/)", "已认领（张三）",
	} {
		if !strings.Contains(batchHTML, want) {
			t.Fatalf("batch HTML missing %q", want)
		}
	}
	for _, forbidden := range []string{"健康分", "评分", "扣分", "参与评分", "OpsHub"} {
		if strings.Contains(batchHTML, forbidden) {
			t.Fatalf("batch HTML leaked forbidden term %q", forbidden)
		}
	}

	single := docx.HostInspectionReport{
		BrandName:    "opscenter",
		ReportNo:     "HIR-20261202-001",
		HostName:     "app-01",
		HostIP:       "10.0.0.10",
		GeneratedAt:  "2026-12-02 22:00:00",
		OperatorName: "admin",
		ConclusionBox: docx.ReportCallout{
			Tone:  "success",
			Title: "主机运行健康",
			Body:  "主机检查全部通过。",
		},
		KPICards: []docx.ReportKPICard{
			{Label: "检查通过率", Value: "100.0%", Subtext: "正常 10 / 适用 10", Tone: "success"},
		},
		CheckSegments: []docx.ReportChartSegment{
			{Label: "正常", Value: 10, Color: "#16A34A"},
		},
		ResourceBars: []docx.ReportBarItem{
			{Label: "CPU", Value: 25, Display: "25.0%", Color: "#2563EB"},
		},
		BasicInformation: docx.InspectionAppendix{
			Headers: []string{"项目", "内容", "项目", "内容"},
			Rows:    [][]string{{"主机名称", "app-01", "主机 IP", "10.0.0.10"}},
		},
	}
	singleHTML, err := RenderHostInspectionReportHTML(single)
	if err != nil {
		t.Fatalf("RenderHostInspectionReportHTML() error = %v", err)
	}
	for _, want := range []string{"主机巡检报告", "app-01", "10.0.0.10", "<svg", "交付签核"} {
		if !strings.Contains(singleHTML, want) {
			t.Fatalf("single HTML missing %q", want)
		}
	}
}

func TestRenderBatchPDFWithInjectedConverter(t *testing.T) {
	orig := HTMLToPDF
	defer func() { HTMLToPDF = orig }()

	var captured PDFPageOptions
	HTMLToPDF = func(_ context.Context, htmlContent string, opts PDFPageOptions) ([]byte, error) {
		captured = opts
		if !strings.Contains(htmlContent, "HIB-stub") {
			t.Fatalf("HTML missing batch no")
		}
		return []byte("%PDF-1.4\nstub"), nil
	}

	pdf, err := RenderHostInspectionBatchPDF(context.Background(), docx.HostInspectionBatch{
		BrandName:  "opscenter",
		BatchNo:    "HIB-stub",
		TotalHosts: 2,
	})
	if err != nil {
		t.Fatalf("RenderHostInspectionBatchPDF() error = %v", err)
	}
	if !bytes.HasPrefix(pdf, []byte("%PDF-")) {
		t.Fatalf("unexpected pdf output: %q", string(pdf))
	}
	if captured.ReportNo != "HIB-stub" || captured.HeaderRight != "2 台主机" {
		t.Fatalf("unexpected page options: %+v", captured)
	}
}

func TestRenderBatchPDFChromiumIntegration(t *testing.T) {
	if FindChromiumBinary() == "" {
		t.Skip("chromium not installed on host")
	}
	pdf, err := RenderHostInspectionBatchPDF(context.Background(), docx.HostInspectionBatch{
		BrandName:  "opscenter",
		BatchNo:    "HIB-integration",
		BatchName:  "集成验证测试",
		TotalHosts: 1,
		ConclusionBox: docx.ReportCallout{
			Tone:  "success",
			Title: "运行正常",
			Body:  "主机巡检全部通过。",
		},
	})
	if err != nil {
		t.Fatalf("RenderHostInspectionBatchPDF() error = %v", err)
	}
	if !bytes.HasPrefix(pdf, []byte("%PDF-")) || len(pdf) < 5000 {
		t.Fatalf("invalid pdf bytes len=%d", len(pdf))
	}
}
