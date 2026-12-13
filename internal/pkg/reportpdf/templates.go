package reportpdf

import (
	"fmt"
	"html"
	"html/template"
	"strconv"
	"strings"
)

const sharedReportCSS = `
* { box-sizing: border-box; }
body {
  margin: 0;
  padding: 0;
  color: #1E293B;
  font-family: 'Noto Sans CJK SC', 'PingFang SC', 'Microsoft YaHei', 'Hiragino Sans GB', 'Open Sans', sans-serif;
  font-size: 9.5pt;
  line-height: 1.45;
  -webkit-print-color-adjust: exact;
  print-color-adjust: exact;
}
.mono {
  font-family: 'DejaVu Sans Mono', 'JetBrains Mono', 'Consolas', monospace;
  font-variant-numeric: tabular-nums;
}
.banner {
  border: 1px solid #E2E8F0;
  border-top: 4px solid #1E3A5F;
  background: linear-gradient(180deg, #F8FAFC 0%, #FFFFFF 100%);
  border-radius: 6px;
  padding: 12px 16px;
  margin-bottom: 10px;
}
.banner-eyebrow {
  font-size: 8pt;
  font-weight: 700;
  color: #2563EB;
  letter-spacing: 0.4px;
  margin-bottom: 3px;
}
.banner-title {
  margin: 0;
  font-size: 18pt;
  font-weight: 700;
  color: #0F172A;
  line-height: 1.25;
}
.banner-sub {
  margin: 4px 0 0;
  font-size: 10pt;
  color: #334155;
}
.banner-meta {
  margin: 6px 0 0;
  font-size: 8pt;
  color: #64748B;
}
.callout {
  border: 1px solid #BFDBFE;
  border-left: 4px solid #2563EB;
  background: #EFF6FF;
  border-radius: 5px;
  padding: 9px 13px;
  margin-bottom: 10px;
  break-inside: avoid;
}
.callout-danger { border-color: #FECACA; border-left-color: #DC2626; background: #FEF2F2; }
.callout-warning { border-color: #FDE68A; border-left-color: #D97706; background: #FFFBEB; }
.callout-success { border-color: #BBF7D0; border-left-color: #16A34A; background: #F0FDF4; }
.callout-title {
  font-size: 10pt;
  font-weight: 700;
  color: #1E3A5F;
  margin-bottom: 3px;
}
.callout-danger .callout-title { color: #B91C1C; }
.callout-warning .callout-title { color: #B45309; }
.callout-success .callout-title { color: #15803D; }
.callout-body { font-size: 9pt; color: #1E293B; }

.kpi-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(140px, 1fr));
  gap: 8px;
  margin-bottom: 10px;
  break-inside: avoid;
}
.kpi-card {
  border: 1px solid #E2E8F0;
  border-top: 3px solid #1E3A5F;
  background: #F8FAFC;
  border-radius: 5px;
  padding: 8px 10px;
}
.kpi-danger { border-top-color: #DC2626; background: #FEF2F2; }
.kpi-warning { border-top-color: #D97706; background: #FFFBEB; }
.kpi-success { border-top-color: #16A34A; background: #F0FDF4; }
.kpi-label { font-size: 7.8pt; font-weight: 700; color: #64748B; }
.kpi-value { font-size: 15pt; font-weight: 700; color: #0F172A; margin: 2px 0; }
.kpi-danger .kpi-value { color: #B91C1C; }
.kpi-warning .kpi-value { color: #B45309; }
.kpi-success .kpi-value { color: #15803D; }
.kpi-sub { font-size: 7.5pt; color: #475569; }

.chart-row {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(240px, 1fr));
  gap: 10px;
  margin-bottom: 12px;
  break-inside: avoid;
}
.chart-card {
  border: 1px solid #E2E8F0;
  background: #FFFFFF;
  border-radius: 6px;
  padding: 9px 12px;
}
.chart-title {
  font-size: 9pt;
  font-weight: 700;
  color: #0F172A;
  margin-bottom: 6px;
}
.chart-body {
  display: flex;
  align-items: center;
  gap: 12px;
}
.donut-svg { flex-shrink: 0; }
.chart-legend { flex: 1; display: flex; flex-direction: column; gap: 4px; }
.legend-row { display: flex; align-items: center; font-size: 8pt; color: #334155; }
.legend-dot { width: 8px; height: 8px; border-radius: 2px; margin-right: 6px; flex-shrink: 0; }
.legend-label { flex: 1; }
.legend-val { font-weight: 600; color: #0F172A; font-family: 'DejaVu Sans Mono', 'Consolas', monospace; }
.chart-empty { font-size: 8.5pt; color: #64748B; padding: 14px 0; text-align: center; }

.section-heading {
  font-size: 12pt;
  font-weight: 700;
  color: #0F172A;
  border-bottom: 1.5px solid #CBD5E1;
  padding-bottom: 4px;
  margin: 14px 0 8px;
  break-after: avoid;
}
.sub-heading {
  font-size: 9.5pt;
  font-weight: 700;
  color: #1E293B;
  border-left: 3px solid #2563EB;
  padding-left: 7px;
  margin: 10px 0 6px;
  break-after: avoid;
}
.note {
  font-size: 8.2pt;
  color: #475569;
  margin: 4px 0 8px;
}
table.report-table {
  width: 100%;
  border-collapse: collapse;
  margin-bottom: 8px;
  font-size: 8.2pt;
}
table.report-table thead { display: table-header-group; }
table.report-table tr { break-inside: avoid; }
table.report-table th {
  background: #1E3A5F;
  color: #FFFFFF;
  font-weight: 700;
  text-align: center;
  padding: 6px 7px;
  border: 1px solid #1E3A5F;
  white-space: nowrap;
}
table.report-table td {
  padding: 5px 7px;
  border-top: 1px solid #CBD5E1;
  border-bottom: 1px solid #CBD5E1;
  border-left: 1px solid #E8EDF3;
  border-right: 1px solid #E8EDF3;
  vertical-align: middle;
  word-break: break-word;
}
table.report-table tbody tr:nth-child(even) { background: #F8FAFC; }
.td-center { text-align: center; }
.td-left { text-align: left; }
.badge {
  display: inline-block;
  padding: 1px 6px;
  border-radius: 3px;
  font-size: 7.8pt;
  font-weight: 700;
  line-height: 1.35;
}
.badge-danger { background: #FEE2E2; color: #B91C1C; }
.badge-high { background: #FFEDD5; color: #C2410C; }
.badge-warning { background: #FEF3C7; color: #B45309; }
.badge-success { background: #DCFCE7; color: #15803D; }
.badge-info { background: #EFF6FF; color: #1D4ED8; }
.badge-muted { background: #F1F5F9; color: #475569; }
.water-danger { background: #FEE2E2 !important; color: #B91C1C; font-weight: 700; }
.water-warning { background: #FEF3C7 !important; color: #B45309; font-weight: 700; }

.signoff-grid {
  display: grid;
  grid-template-columns: repeat(3, 1fr);
  gap: 10px;
  margin-top: 10px;
  break-inside: avoid;
}
.signoff-box {
  border: 1px solid #CBD5E1;
  border-radius: 5px;
  overflow: hidden;
}
.signoff-head {
  background: #F1F5F9;
  font-size: 8.2pt;
  font-weight: 700;
  color: #1E293B;
  padding: 5px 9px;
  border-bottom: 1px solid #CBD5E1;
}
.signoff-body {
  padding: 8px 9px;
  font-size: 8pt;
  color: #475569;
  line-height: 1.75;
}
`

const batchTemplateText = `<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="UTF-8">
<title>{{.Title}}</title>
<style>` + sharedReportCSS + `</style>
</head>
<body>
  <div class="banner">
    {{if .Brand}}<div class="banner-eyebrow">{{.Brand}} · 基础设施运维巡检交付报告</div>{{end}}
    <h1 class="banner-title">{{.Title}}</h1>
    {{if .Subtitle}}<div class="banner-sub">{{.Subtitle}}</div>{{end}}
    {{if .MetaLine}}<div class="banner-meta mono">{{.MetaLine}}</div>{{end}}
  </div>

  {{if .HasCallout}}
  <div class="callout {{.CalloutClass}}">
    <div class="callout-title">{{.CalloutTitle}}</div>
    <div class="callout-body">{{.CalloutBody}}</div>
  </div>
  {{end}}

  {{if .KPICards}}
  <div class="kpi-grid">
    {{range .KPICards}}
    <div class="kpi-card {{.Class}}">
      <div class="kpi-label">{{.Label}}</div>
      <div class="kpi-value mono">{{.Value}}</div>
      {{if .Subtext}}<div class="kpi-sub">{{.Subtext}}</div>{{end}}
    </div>
    {{end}}
  </div>
  {{end}}

  {{if .HasCharts}}
  <div class="chart-row">
    {{.ChartLeft}}
    {{.ChartMiddle}}
    {{.ChartRight}}
  </div>
  {{end}}

  {{if .HasTrendOrGroup}}
  <div class="section-heading">一、巡检概览与变化趋势</div>
  {{if .Batch.Comparison}}
    <div class="sub-heading">环比变化摘要（对比上次同口径巡检）</div>
    {{if .Batch.Comparison.Note}}<div class="note">{{.Batch.Comparison.Note}}</div>{{end}}
    {{if .Batch.Comparison.Rows}}{{renderTable .Batch.Comparison.Headers .Batch.Comparison.Rows}}{{end}}
  {{end}}
  {{if .Batch.GroupTable.Rows}}
    <div class="sub-heading">{{if .Batch.GroupTable.Title}}{{.Batch.GroupTable.Title}}{{else}}按业务分组健康统计{{end}}</div>
    {{renderTable .Batch.GroupTable.Headers .Batch.GroupTable.Rows}}
  {{end}}
  {{if .Batch.CommonIssueTable.Rows}}
    <div class="sub-heading">共性问题 Top N（横向共因聚合）</div>
    {{renderTable .Batch.CommonIssueTable.Headers .Batch.CommonIssueTable.Rows}}
  {{end}}
  {{if .Batch.CategoryTable.Rows}}
    <div class="sub-heading">风险分类分布</div>
    {{renderTable .Batch.CategoryTable.Headers .Batch.CategoryTable.Rows}}
  {{end}}
  {{end}}

  <div class="section-heading">二、重点风险与处置建议</div>
  {{if .Batch.PriorityTable.Rows}}
    <div class="sub-heading">优先处置清单（含业务影响、修复与闭环状态）</div>
    {{renderTable .Batch.PriorityTable.Headers .Batch.PriorityTable.Rows}}
  {{end}}
  <div class="sub-heading">异常明细</div>
  {{if .Batch.ExceptionTable.Rows}}
    {{renderTable .Batch.ExceptionTable.Headers .Batch.ExceptionTable.Rows}}
  {{else}}
    <div class="note">本批次已评估项未发现风险异常。</div>
  {{end}}
  {{if .Batch.DataGapTable.Rows}}
    <div class="sub-heading">数据不足与待核实明细</div>
    {{renderTable .Batch.DataGapTable.Headers .Batch.DataGapTable.Rows}}
  {{end}}
  {{if .Batch.FailedTable.Rows}}
    <div class="sub-heading">执行失败与未完成主机清单</div>
    {{renderTable .Batch.FailedTable.Headers .Batch.FailedTable.Rows}}
  {{end}}

  <div class="section-heading">三、主机健康与资源水位全景</div>
  <div class="sub-heading">主机检查汇总</div>
  {{renderTable .HostHeaders .HostRows}}
  {{if .Batch.ResourceTable.Rows}}
    <div class="sub-heading">主机资源与容量水位全景</div>
    {{renderTable .Batch.ResourceTable.Headers .Batch.ResourceTable.Rows}}
  {{end}}

  <div class="section-heading">四、监控规则覆盖与周期告警</div>
  {{if .Batch.MonitoringCoverageTable.Rows}}
    <div class="sub-heading">监控规则覆盖摘要</div>
    {{renderTable .Batch.MonitoringCoverageTable.Headers .Batch.MonitoringCoverageTable.Rows}}
    {{if .Batch.MonitoringCoverageNote}}<div class="note">{{.Batch.MonitoringCoverageNote}}</div>{{end}}
  {{end}}
  <div class="sub-heading">周期告警记录</div>
  {{if .Batch.AlertTable.Rows}}
    {{if .Batch.AlertTotals.Headers}}{{renderTable .Batch.AlertTotals.Headers .Batch.AlertTotals.Rows}}{{end}}
    {{renderTable .Batch.AlertTable.Headers .Batch.AlertTable.Rows}}
  {{else}}
    <div class="note">本周期告警 0 次。</div>
  {{end}}

  <div class="section-heading">五、数据可信度与巡检口径</div>
  {{if .Batch.DataCredibilityTable.Rows}}
    <div class="sub-heading">数据来源完整性与可信度</div>
    {{renderTable .Batch.DataCredibilityTable.Headers .Batch.DataCredibilityTable.Rows}}
    {{if .Batch.DataGapNote}}<div class="note">{{.Batch.DataGapNote}}</div>{{end}}
  {{end}}
  {{if .Batch.TaskMetaTable.Rows}}
    <div class="sub-heading">巡检任务口径</div>
    {{renderTable .Batch.TaskMetaTable.Headers .Batch.TaskMetaTable.Rows}}
  {{end}}
  {{if .Batch.ThresholdTable.Rows}}
    <div class="sub-heading">模板判定阈值标准</div>
    {{renderTable .Batch.ThresholdTable.Headers .Batch.ThresholdTable.Rows}}
  {{end}}

  <div class="sub-heading">交付签核</div>
  <div class="signoff-grid">
    <div class="signoff-box">
      <div class="signoff-head">巡检实施 / 报告编制</div>
      <div class="signoff-body">实施人：{{.Operator}}<br>生成时间：{{.GeneratedAt}}</div>
    </div>
    <div class="signoff-box">
      <div class="signoff-head">技术复核确认</div>
      <div class="signoff-body">复核人：________________<br>日期：____ 年 __ 月 __ 日</div>
    </div>
    <div class="signoff-box">
      <div class="signoff-head">客户方签收与日期</div>
      <div class="signoff-body">签收人：________________<br>日期：____ 年 __ 月 __ 日</div>
    </div>
  </div>
</body>
</html>`

const singleTemplateText = `<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="UTF-8">
<title>{{.Title}}</title>
<style>` + sharedReportCSS + `</style>
</head>
<body>
  <div class="banner">
    {{if .Brand}}<div class="banner-eyebrow">{{.Brand}} · 基础设施运维巡检交付报告</div>{{end}}
    <h1 class="banner-title">{{.Title}}</h1>
    {{if .Subtitle}}<div class="banner-sub">{{.Subtitle}}</div>{{end}}
    {{if .MetaLine}}<div class="banner-meta mono">{{.MetaLine}}</div>{{end}}
  </div>

  {{if .HasCallout}}
  <div class="callout {{.CalloutClass}}">
    <div class="callout-title">{{.CalloutTitle}}</div>
    <div class="callout-body">{{.CalloutBody}}</div>
  </div>
  {{end}}

  {{if .KPICards}}
  <div class="kpi-grid">
    {{range .KPICards}}
    <div class="kpi-card {{.Class}}">
      <div class="kpi-label">{{.Label}}</div>
      <div class="kpi-value mono">{{.Value}}</div>
      {{if .Subtext}}<div class="kpi-sub">{{.Subtext}}</div>{{end}}
    </div>
    {{end}}
  </div>
  {{end}}

  {{if .HasCharts}}
  <div class="chart-row">
    {{.ChartLeft}}
    {{.ChartRight}}
  </div>
  {{end}}

  {{if or .Report.BasicInformation.Rows .Report.ResourceTable.Rows}}
  <div class="section-heading">{{.SecBasic}}主机基本信息与资源水位</div>
  {{if .Report.BasicInformation.Rows}}
    <div class="sub-heading">主机基本信息</div>
    {{renderTable .Report.BasicInformation.Headers .Report.BasicInformation.Rows}}
  {{end}}
  {{if .Report.ResourceTable.Rows}}
    <div class="sub-heading">核心资源与周期峰值水位</div>
    {{renderTable .Report.ResourceTable.Headers .Report.ResourceTable.Rows}}
  {{end}}
  {{end}}

  {{if .Report.Comparison}}
    <div class="section-heading">{{.SecCompare}}较上次巡检变化</div>
    {{if .Report.Comparison.Note}}<div class="note">{{.Report.Comparison.Note}}</div>{{end}}
    {{if .Report.Comparison.Rows}}{{renderTable .Report.Comparison.Headers .Report.Comparison.Rows}}{{end}}
  {{end}}

  {{if .Report.PriorityTable.Rows}}
    <div class="section-heading">{{.SecPriority}}重点风险与处置建议</div>
    {{renderTable .Report.PriorityTable.Headers .Report.PriorityTable.Rows}}
  {{end}}

  <div class="section-heading">{{.SecMonitor}}监控规则与周期告警</div>
  {{range .MonitoringTop}}
    <div class="sub-heading">{{.Title}}</div>
    {{renderTable .Headers .Rows}}
  {{end}}

  <div class="sub-heading">告警记录</div>
  {{if .Report.AlertTotals.Headers}}
    {{renderTable .Report.AlertTotals.Headers .Report.AlertTotals.Rows}}
  {{else if .Report.HistorySummary}}
    <div class="note">{{.Report.HistorySummary}}</div>
  {{end}}
  {{if or .AlertRows (not .Report.AlertTotals.Headers)}}
    {{renderTable .AlertHeaders .AlertRows}}
  {{else}}
    <div class="note">本统计周期内未触发告警记录。</div>
  {{end}}

  <div class="section-heading">{{.SecChecks}}逐项巡检明细</div>
  {{if .Report.CheckSections}}
    {{range .Report.CheckSections}}
      <div class="sub-heading">{{.Title}}</div>
      {{if .CollectedAt}}<div class="note">采集时间：{{.CollectedAt}}</div>{{end}}
      {{if .Note}}<div class="note">{{.Note}}</div>{{end}}
      {{renderTable .Headers .Rows}}
    {{end}}
  {{else}}
    <div class="sub-heading">基础巡检</div>
    {{renderTable .DefaultCheckHeaders .DefaultCheckRows}}
  {{end}}

  {{if or .MonitoringRest .Report.Appendices}}
    <div class="section-heading">{{.SecAppendix}}扩展监控与明细附录</div>
    {{range .MonitoringRest}}
      <div class="sub-heading">{{.Title}}</div>
      {{renderTable .Headers .Rows}}
    {{end}}
    {{range .Report.Appendices}}
      <div class="sub-heading">{{.Title}}</div>
      {{if .Note}}<div class="note">{{.Note}}</div>{{end}}
      {{renderTable .Headers .Rows}}
    {{end}}
  {{end}}

  {{if or .Report.DataCredibilityTable.Rows .Report.ThresholdTable.Rows}}
    <div class="section-heading">{{.SecCredibility}}数据可信度与巡检口径</div>
    {{if .Report.DataCredibilityTable.Rows}}
      <div class="sub-heading">数据源完整性</div>
      {{renderTable .Report.DataCredibilityTable.Headers .Report.DataCredibilityTable.Rows}}
      {{if .Report.DataGapNote}}<div class="note">{{.Report.DataGapNote}}</div>{{end}}
    {{end}}
    {{if .Report.ThresholdTable.Rows}}
      <div class="sub-heading">判定阈值标准</div>
      {{renderTable .Report.ThresholdTable.Headers .Report.ThresholdTable.Rows}}
    {{end}}
  {{end}}

  <div class="sub-heading">交付签核</div>
  <div class="signoff-grid">
    <div class="signoff-box">
      <div class="signoff-head">巡检实施 / 报告编制</div>
      <div class="signoff-body">实施人：{{.Operator}}<br>生成时间：{{.GeneratedAt}}</div>
    </div>
    <div class="signoff-box">
      <div class="signoff-head">技术复核确认</div>
      <div class="signoff-body">复核人：________________<br>日期：____ 年 __ 月 __ 日</div>
    </div>
    <div class="signoff-box">
      <div class="signoff-head">客户方签收与日期</div>
      <div class="signoff-body">签收人：________________<br>日期：____ 年 __ 月 __ 日</div>
    </div>
  </div>
</body>
</html>`

var templateFuncs = template.FuncMap{
	"renderTable": renderHTMLTable,
}

var (
	batchHTMLTmpl  = template.Must(template.New("batch").Funcs(templateFuncs).Parse(batchTemplateText))
	singleHTMLTmpl = template.Must(template.New("single").Funcs(templateFuncs).Parse(singleTemplateText))
)

func renderHTMLTable(headers []string, rows [][]string) template.HTML {
	if len(headers) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(`<table class="report-table"><thead><tr>`)
	for _, h := range headers {
		b.WriteString(`<th>` + formatMultilineHTML(h) + `</th>`)
	}
	b.WriteString(`</tr></thead><tbody>`)
	if len(rows) == 0 {
		b.WriteString(fmt.Sprintf(`<tr><td colspan="%d" class="td-center" style="color:#64748B;">无数据</td></tr>`, len(headers)))
	} else {
		for _, row := range rows {
			b.WriteString(`<tr>`)
			for colIdx, h := range headers {
				val := "-"
				if colIdx < len(row) && strings.TrimSpace(row[colIdx]) != "" {
					val = row[colIdx]
				}
				tdClass, cellHTML := formatTableCell(h, val)
				b.WriteString(fmt.Sprintf(`<td class="%s">%s</td>`, tdClass, cellHTML))
			}
			b.WriteString(`</tr>`)
		}
	}
	b.WriteString(`</tbody></table>`)
	return template.HTML(b.String())
}

func formatMultilineHTML(text string) string {
	parts := strings.Split(text, "\n")
	for i := range parts {
		parts[i] = html.EscapeString(parts[i])
	}
	return strings.Join(parts, "<br>")
}

func formatTableCell(header, value string) (tdClass string, cellHTML string) {
	v := strings.TrimSpace(value)
	align := "td-left"
	if isCenteredHeader(header) {
		align = "td-center"
	}
	if isMonoHeader(header) {
		align += " mono"
	}

	if badgeClass := badgeClassForCell(header, v); badgeClass != "" {
		return align, fmt.Sprintf(`<span class="badge %s">%s</span>`, badgeClass, formatMultilineHTML(v))
	}
	if waterClass := waterlineClassForCell(header, v); waterClass != "" {
		return align + " " + waterClass, formatMultilineHTML(v)
	}
	return align, formatMultilineHTML(v)
}

func isCenteredHeader(header string) bool {
	switch {
	case header == "序号" || header == "编号" || header == "PID" || header == "端口" || header == "协议" ||
		header == "状态" || header == "执行状态" || header == "检查结果" || header == "启用状态" ||
		header == "级别" || header == "严重度" || header == "变更类型" || header == "闭环状态" ||
		header == "数据状态" || header == "通过率" || header == "覆盖率" || header == "主机数" ||
		header == "影响台数" || header == "正常" || header == "异常" || header == "数据不足" ||
		header == "严重" || header == "高危" || header == "预警" || header == "告警次数" ||
		header == "周期内告警次数" || header == "启用规则数" || header == "进程数量" ||
		header == "告警中" || header == "已恢复" || header == "已关闭" || header == "恢复待核实" ||
		header == "成功" || header == "部分/失败" || header == "高危/严重" || header == "规则数" ||
		header == "启用数" || header == "主机数量" || header == "检查项":
		return true
	case strings.Contains(header, "时间") || strings.Contains(header, "使用率") ||
		strings.Contains(header, "当前/峰值") || strings.Contains(header, "挂载点") ||
		strings.Contains(header, "Load1") || header == "运行时长" || header == "硬件规格":
		return true
	default:
		return false
	}
}

func isMonoHeader(header string) bool {
	switch {
	case header == "序号" || header == "编号" || header == "PID" || header == "端口" ||
		header == "通过率" || header == "覆盖率" || header == "运行时长" || header == "硬件规格":
		return true
	case strings.Contains(header, "时间") || strings.Contains(header, "使用率") ||
		strings.Contains(header, "当前/峰值") || strings.Contains(header, "Load1"):
		return true
	default:
		return false
	}
}

func badgeClassForCell(header, v string) string {
	if v == "" || v == "-" || v == "—" {
		return ""
	}
	isSemantic := header == "状态" || header == "执行状态" || header == "检查结果" || header == "级别" ||
		header == "严重度" || header == "变更类型" || header == "闭环状态" || header == "数据状态" || header == "启用状态"
	if !isSemantic {
		return ""
	}
	switch {
	case strings.Contains(v, "严重") || strings.Contains(v, "执行失败") || strings.Contains(v, "失败") || strings.Contains(v, "超时") || strings.Contains(v, "告警中") || strings.Contains(v, "缺失") || strings.Contains(v, "新增"):
		return "badge-danger"
	case strings.Contains(v, "高危") || strings.Contains(v, "高风险"):
		return "badge-high"
	case strings.Contains(v, "预警") || strings.Contains(v, "关注") || strings.Contains(v, "异常") || strings.Contains(v, "部分") || strings.Contains(v, "数据不足") || strings.Contains(v, "过期") || strings.Contains(v, "持续") || strings.Contains(v, "待核实") || strings.Contains(v, "待处理"):
		return "badge-warning"
	case strings.Contains(v, "正常") || strings.Contains(v, "成功") || strings.Contains(v, "可用") || strings.Contains(v, "已恢复") || strings.Contains(v, "低风险") || strings.Contains(v, "完整") || strings.Contains(v, "已启用"):
		return "badge-success"
	case strings.Contains(v, "按告警规则"):
		return "badge-info"
	case strings.Contains(v, "已关闭") || strings.Contains(v, "已停用") || strings.Contains(v, "已忽略") || strings.Contains(v, "不适用"):
		return "badge-muted"
	default:
		return ""
	}
}

func waterlineClassForCell(header, v string) string {
	if !strings.Contains(header, "CPU") && !strings.Contains(header, "内存") && !strings.Contains(header, "磁盘") && header != "使用率" {
		return ""
	}
	maxPct := -1.0
	for _, token := range strings.FieldsFunc(v, func(r rune) bool {
		return (r < '0' || r > '9') && r != '.' && r != '%'
	}) {
		if !strings.HasSuffix(token, "%") {
			continue
		}
		if val, err := strconv.ParseFloat(strings.TrimSuffix(token, "%"), 64); err == nil && val > maxPct {
			maxPct = val
		}
	}
	if maxPct < 0 {
		return ""
	}
	warn := 75.0
	if strings.Contains(header, "磁盘") {
		warn = 80.0
	}
	if maxPct >= 90 {
		return "water-danger"
	}
	if maxPct >= warn {
		return "water-warning"
	}
	return ""
}
