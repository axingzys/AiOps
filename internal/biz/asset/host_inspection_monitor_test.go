package asset

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/xuri/excelize/v2"
	"strings"
	"testing"
	"time"
)

type inspectionMonitorTestProvider struct{ rules []HostInspectionMonitorRule }

func (p *inspectionMonitorTestProvider) ListInspectionRules(context.Context) ([]HostInspectionMonitorRule, error) {
	return p.rules, nil
}
func (p *inspectionMonitorTestProvider) EvaluateInspectionRule(_ context.Context, _ *Host, rule HostInspectionMonitorRule, _ time.Duration) (HostInspectionCheckResult, error) {
	status := map[uint]string{1: HostInspectionCheckPassed, 2: HostInspectionCheckFailed, 3: HostInspectionCheckSkipped, 4: HostInspectionCheckNotApplicable}[rule.ID]
	return HostInspectionCheckResult{Status: status, Severity: HostInspectionSeverityHigh, CurrentValue: "0 个", MonitorObject: "测试主机 · nginx", Trustworthy: status == HostInspectionCheckPassed || status == HostInspectionCheckFailed, Reason: "采样结果"}, nil
}

func TestInspectionMonitorTemplateFreezesRulesAndAllowsMonitorOnly(t *testing.T) {
	ctx := context.Background()
	provider := &inspectionMonitorTestProvider{rules: []HostInspectionMonitorRule{{ID: 1, Name: "nginx 存活", Threshold: "告警 < 1 个", Enabled: true, Config: json.RawMessage(`{"threshold":1}`)}}}
	repo := &inspectionTemplateTestRepo{templates: map[uint]*HostInspectionTemplate{}}
	uc := &HostInspectionUseCase{repo: repo, monitorProvider: provider}
	template, err := uc.SaveInspectionTemplate(ctx, 0, HostInspectionTemplateRequest{Name: "业务进程", MonitorRuleIDs: []uint{1, 1}}, 9)
	if err != nil {
		t.Fatal(err)
	}
	if len(template.MonitorRuleIDs) != 1 || len(template.Categories) != 0 {
		t.Fatalf("template=%+v", template)
	}
	snapshot, err := uc.resolveInspectionTemplate(ctx, template.ID, 9, nil)
	if err != nil {
		t.Fatal(err)
	}
	report := &HostInspectionReport{}
	ApplyHostInspectionTemplateSnapshot(report, snapshot)
	provider.rules[0].Threshold = "告警 < 3 个"
	provider.rules[0].Config = json.RawMessage(`{"threshold":3}`)
	frozen, err := DecodeHostInspectionTemplateSnapshot(report.TemplateSnapshotJSON)
	if err != nil || len(frozen.MonitorRules) != 1 || frozen.MonitorRules[0].Threshold != "告警 < 1 个" {
		t.Fatalf("snapshot changed: %+v %v", frozen, err)
	}
	if _, err = uc.SaveInspectionTemplate(ctx, 0, HostInspectionTemplateRequest{Name: "已删除规则", MonitorRuleIDs: []uint{99}}, 9); err == nil {
		t.Fatal("deleted monitor rule accepted")
	}
	visible, err := uc.ListInspectionMonitorRules(ctx, []uint{})
	if err != nil || len(visible) != 0 {
		t.Fatalf("empty access scope leaked rules: %+v %v", visible, err)
	}
	visible, err = uc.ListInspectionMonitorRules(ctx, []uint{1})
	if err != nil || len(visible) != 1 || len(visible[0].Config) != 0 {
		t.Fatalf("selector leaked raw rule config: %+v %v", visible, err)
	}
}

func TestInspectionMonitorChecksPreserveEveryResult(t *testing.T) {
	provider := &inspectionMonitorTestProvider{rules: []HostInspectionMonitorRule{{ID: 1}, {ID: 2}, {ID: 3}, {ID: 4}}}
	uc := &HostInspectionUseCase{monitorProvider: provider}
	snapshot := DefaultHostInspectionTemplateSnapshot()
	snapshot.MonitorRules = provider.rules
	host := &Host{}
	host.ID = 8
	checks, findings := uc.appendInspectionMonitorChecks(context.Background(), snapshot, host, nil, nil)
	coverage := BuildHostInspectionCoverage(checks)
	if len(checks) != 4 || len(findings) != 1 || coverage.Passed != 1 || coverage.Failed != 1 || coverage.Skipped != 1 || coverage.NotApplicable != 1 {
		t.Fatalf("checks=%+v coverage=%+v findings=%+v", checks, coverage, findings)
	}
	if checks[0].CurrentValue != "0 个" || checks[0].MonitorObject == "" || checks[0].ResourceKey == checks[1].ResourceKey {
		t.Fatal("monitor object, zero sample or per-rule identity was lost")
	}
	if findings[0].ScoreDeduct != 0 {
		t.Fatal("monitor findings still deduct points")
	}
}

func TestInspectionLegacyAlertsDisplayAndExportWithoutScores(t *testing.T) {
	report := &HostInspectionReport{Status: HostInspectionStatusSuccess, HostNameSnapshot: "测试主机", Summary: "巡检完成，健康分 90", HealthScore: 90,
		AlertSummaryJSON: `[{"ID":77,"HostID":8,"Metric":"memory_usage","Severity":"warning","CurrentValue":"95.80","ThresholdValue":"90.00","Summary":"内存使用率偏高","StartsAt":"2026-11-10T11:12:43+08:00"}]`,
		CheckResultsJSON: `[{"checkKey":"monitor_rule_1","monitorRuleId":1,"monitorObject":"nginx","title":"关键进程数量","status":"passed","currentValue":"2 个","threshold":"告警 < 1 个"}]`}
	report.ID = 62
	uc := &HostInspectionUseCase{repo: &fakeExportInspectionRepo{report: report}}
	detail, err := uc.GetReportDetail(context.Background(), 62)
	if err != nil {
		t.Fatal(err)
	}
	items := detail.AlertItems.([]any)
	if len(items) != 1 || items[0].(map[string]any)["metric"] != "memory_usage" || items[0].(map[string]any)["currentValue"] != "95.80" {
		t.Fatalf("legacy alerts not normalized: %#v", items)
	}
	// The old latest value is retained, but does not establish an alert trigger
	// value or a verified recovery that the legacy record never captured.
	if len(detail.AlertHistory.Items) != 1 || detail.AlertHistory.Items[0].CurrentValue != "95.80" || detail.AlertHistory.Items[0].TriggerValue != "" || detail.AlertHistory.Items[0].Status != "unknown" {
		t.Fatalf("legacy alert evidence was changed or invented: %#v", detail.AlertHistory.Items)
	}
	if len(detail.Checks) != 1 || detail.Checks[0].MonitorObject != "nginx" || detail.Checks[0].CurrentValue != "2 个" {
		t.Fatalf("legacy check evidence not preserved: %#v", detail.Checks)
	}
	raw, _ := json.Marshal(detail)
	for _, retired := range []string{"healthScore", "scoreDeduct", "usedForScore", "健康分"} {
		if strings.Contains(string(raw), retired) {
			t.Fatalf("API retained %s", retired)
		}
	}
	data, _, err := uc.ExportReportDOCX(context.Background(), 62)
	if err != nil {
		t.Fatal(err)
	}
	xml := readDocxDocumentXML(t, data)
	for _, expected := range []string{"内存使用率", "未记录", "恢复待核实"} {
		if !strings.Contains(xml, expected) {
			t.Fatalf("DOCX missing %q", expected)
		}
	}
	for _, retired := range []string{"健康分", "评分", "扣分"} {
		if strings.Contains(xml, retired) {
			t.Fatalf("DOCX retained %s", retired)
		}
	}
	spreadsheet, _, err := uc.ExportReportXLSX(context.Background(), 62)
	if err != nil {
		t.Fatal(err)
	}
	book, err := excelize.OpenReader(bytes.NewReader(spreadsheet))
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	for _, sheet := range book.GetSheetList() {
		rows, err := book.GetRows(sheet)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			text := strings.Join(row, " ")
			for _, retired := range []string{"健康分", "扣分", "参与评分"} {
				if strings.Contains(text, retired) {
					t.Fatalf("XLSX retained %s in %s", retired, sheet)
				}
			}
		}
	}
	rows, err := book.GetRows("告警记录")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("XLSX legacy alert record missing: %+v", rows)
	}
	for _, expected := range []string{"内存使用率", "未记录", "恢复待核实"} {
		if !strings.Contains(strings.Join(rows[1], " "), expected) {
			t.Fatalf("XLSX legacy alert missing %q: %+v", expected, rows)
		}
	}
}

func TestInspectionWritableFilesystemRetainsZeroSample(t *testing.T) {
	series := []prometheusMatrixSeries{{Metric: map[string]string{"mount_point": "/", "device": "/dev/sda1"}, Values: [][]interface{}{{float64(1700000000), "0"}}}}
	values := buildFilesystemReadonlyCountSeries(series, true)
	value, ok := values[1700000000]
	if !ok || value != 0 {
		t.Fatalf("writable sample discarded: %+v", values)
	}
	snapshot, host, inv, model, now := inspectionRulesFixture("metric")
	trend := &HostMetricTrendVO{Points: []*HostMetricTrendPoint{{Timestamp: now.Unix(), FilesystemReadonlyCount: &value}}}
	checks, _ := evaluateHostInspectionRules(snapshot, host, inv, trend, nil, model, now, nil, nil, false)
	if check := inspectionRuleCheck(t, checks, "filesystem_readonly"); check.Status != HostInspectionCheckPassed {
		t.Fatalf("writable filesystem marked insufficient: %+v", check)
	}
	for _, stamp := range []int64{0, now.Add(-4 * time.Minute).Unix(), now.Add(time.Minute).Unix()} {
		trend.Points[0].Timestamp = stamp
		checks, _ := evaluateHostInspectionRules(snapshot, host, inv, trend, nil, model, now, nil, nil, false)
		if check := inspectionRuleCheck(t, checks, "filesystem_readonly"); check.Status != HostInspectionCheckSkipped {
			t.Fatalf("invalid-time zero sample proved writable: %+v", check)
		}
	}
	for _, invalid := range []string{"NaN", "+Inf", "-1"} {
		series[0].Values[0][1] = invalid
		if got := buildFilesystemReadonlyCountSeries(series, true); len(got) != 0 {
			t.Fatalf("invalid sample %q counted as valid: %+v", invalid, got)
		}
	}
}
