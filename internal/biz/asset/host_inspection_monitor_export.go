package asset

import (
	"fmt"
	"strings"

	"github.com/ydcloud-dy/opshub/internal/biz/inspection"
	docxrender "github.com/ydcloud-dy/opshub/internal/pkg/docx"
)

func monitorAlertCountText(item InspectionMonitorPeriodItem) string {
	return fmt.Sprintf("%d 次", item.AlertCount)
}

func inspectionMonitoringTables(summary HostInspectionMonitoringSummary, batch bool, includeDetails ...bool) []docxrender.InspectionAppendix {
	return buildInspectionMonitoringTables(summary, batch, false, includeDetails...)
}

func inspectionMonitoringTablesForDocument(summary HostInspectionMonitoringSummary, batch bool, includeDetails ...bool) []docxrender.InspectionAppendix {
	return buildInspectionMonitoringTables(summary, batch, true, includeDetails...)
}

func buildInspectionMonitoringTables(summary HostInspectionMonitoringSummary, batch, compactDoc bool, includeDetails ...bool) []docxrender.InspectionAppendix {
	table := docxrender.InspectionAppendix{Title: "主机告警规则", Headers: []string{"告警规则", "作用主机", "监控对象", "启用状态", "告警条件", "检测值", "周期内告警次数", "检查结果"}, Rows: [][]string{}}
	enabled := docxrender.InspectionAppendix{Title: "规则启用情况", Headers: []string{"告警规则", "作用主机", "本周期启用区间", "本周期启用时长"}, Rows: [][]string{}}
	lifecycle := docxrender.InspectionAppendix{Title: "规则启停与变更", Headers: []string{"告警规则", "时间", "操作", "版本", "监控对象", "告警条件"}}

	type enabledGroup struct {
		sourceName string
		host       string
		ranges     string
		duration   string
		firstRule  string
		firstObj   string
		count      int
		objects    map[string]struct{}
	}
	enabledOrder := []string{}
	enabledGroups := map[string]*enabledGroup{}

	type appLogGroup struct {
		sourceName string
		host       string
		target     string
		ruleNames  []string
	}
	appLogOrder := []string{}
	appLogGroups := map[string]*appLogGroup{}
	collapseNormalAppLogs := compactDoc && len(summary.Items) > 15

	for _, item := range summary.Items {
		name := item.RuleName
		host := firstNonEmptyString(item.HostIP, item.HostName, "—")
		sourceLabel := "主机告警"
		if item.Source != "" && item.Source != "host" {
			table.Title = "监控规则"
			sourceLabel = firstNonEmptyString(item.SourceName, "监控规则")
			name = fmt.Sprintf("【%s】%s", sourceLabel, item.RuleName)
		}
		count := monitorAlertCountText(item)
		if item.AlertCount > 0 {
			if item.AlertDurationKnown {
				count += "\n" + reportAlertDuration(&item.AlertDurationSeconds)
			} else {
				count += "\n持续时间未确认"
			}
		}
		enabledState := map[string]string{"enabled": "已启用", "disabled": "已停用", "paused": "已暂停", "historical": "历史规则"}[item.RuleState]
		resultText := inspectionCheckStatusText(inspectionMonitorCheckStatus(item))
		if item.RuleState == "paused" {
			resultText = "已暂停"
		}

		checkStatus := inspectionMonitorCheckStatus(item)
		if collapseNormalAppLogs && item.Source == "application_logs" && item.RuleState == "enabled" && item.AlertCount == 0 && checkStatus == HostInspectionCheckPassed {
			gk := sourceLabel + "\x00" + host + "\x00" + item.MonitorObject
			grp := appLogGroups[gk]
			if grp == nil {
				grp = &appLogGroup{sourceName: sourceLabel, host: host, target: item.MonitorObject}
				appLogGroups[gk] = grp
				appLogOrder = append(appLogOrder, gk)
			}
			shortTitle := strings.TrimSpace(strings.TrimPrefix(item.RuleName, sourceLabel))
			if shortTitle == "" {
				shortTitle = item.RuleName
			}
			grp.ruleNames = append(grp.ruleNames, shortTitle)
		} else {
			table.Rows = append(table.Rows, []string{name, host, item.MonitorObject, enabledState, readableInspectionThreshold(item.Condition), firstNonEmptyString(item.CurrentValue, "未记录"), count, resultText})
		}

		periods, seconds := inspectionRuleEnabledPeriods(item, summary.PeriodStart, summary.PeriodEnd)
		ranges := []string{}
		for _, period := range periods {
			ranges = append(ranges, reportDisplayTime(period.Start)+" 至 "+reportDisplayTime(&period.End))
		}
		if len(ranges) > 0 {
			rangeText := strings.Join(ranges, "\n")
			durText := reportAlertDuration(seconds)
			egKey := sourceLabel + "\x00" + host + "\x00" + rangeText + "\x00" + durText
			eg := enabledGroups[egKey]
			if eg == nil {
				eg = &enabledGroup{
					sourceName: sourceLabel,
					host:       host,
					ranges:     rangeText,
					duration:   durText,
					firstRule:  name,
					firstObj:   strings.TrimSpace(item.MonitorObject),
					objects:    map[string]struct{}{},
				}
				enabledGroups[egKey] = eg
				enabledOrder = append(enabledOrder, egKey)
			}
			eg.count++
			if obj := strings.TrimSpace(item.MonitorObject); obj != "" {
				eg.objects[obj] = struct{}{}
			}
		}
		if len(includeDetails) > 0 && includeDetails[0] {
			lifecycleName := name
			if batch {
				lifecycleName = host + "\n" + name
			}
			for _, event := range item.Lifecycle {
				version := "未记录"
				if event.Revision > 0 {
					version = fmt.Sprint(event.Revision)
				}
				lifecycle.Rows = append(lifecycle.Rows, []string{lifecycleName, reportDisplayTime(&event.OccurredAt), inspectionRuleActionText(event), version, event.Target, event.Condition})
			}
		}
	}
	for _, gk := range appLogOrder {
		grp := appLogGroups[gk]
		ruleTitle := fmt.Sprintf("【%s】%d 条日志规则均正常", grp.sourceName, len(grp.ruleNames))
		table.Rows = append(table.Rows, []string{
			ruleTitle,
			grp.host,
			firstNonEmptyString(grp.target, "—"),
			"已启用",
			strings.Join(grp.ruleNames, " / "),
			"均未触发",
			"0 次",
			"正常",
		})
	}
	for _, egKey := range enabledOrder {
		eg := enabledGroups[egKey]
		ruleCell := eg.firstRule
		if eg.count > 1 {
			if len(eg.objects) > 1 {
				ruleCell = fmt.Sprintf("【%s】共 %d 条规则（覆盖 %d 个监控对象）", eg.sourceName, eg.count, len(eg.objects))
			} else {
				ruleCell = fmt.Sprintf("【%s】共 %d 条同类规则", eg.sourceName, eg.count)
			}
		} else if eg.firstObj != "" && eg.firstObj != eg.host && !strings.Contains(ruleCell, eg.firstObj) {
			ruleCell = fmt.Sprintf("%s（%s）", ruleCell, eg.firstObj)
		}
		enabled.Rows = append(enabled.Rows, []string{ruleCell, eg.host, eg.ranges, eg.duration})
	}
	tables := []docxrender.InspectionAppendix{table}
	if len(enabled.Rows) > 0 {
		tables = append(tables, enabled)
	}
	if len(lifecycle.Rows) > 0 {
		tables = append(tables, lifecycle)
	}
	return tables
}

func inspectionRuleActionText(event inspection.RuleEvent) string {
	if event.Action == "created" {
		if event.Enabled {
			return "创建并启用"
		}
		return "创建规则"
	}
	return map[string]string{"enabled": "启用规则", "disabled": "停用规则", "updated": "调整规则", "source_updated": "调整日志源", "source_start": "启动采集", "source_pause": "暂停采集", "source_delete": "删除日志源", "deleted": "删除规则", "observed": "记录现有状态"}[event.Action]
}

func inspectionHasAppendix(appendices []string, key string) bool {
	for _, appendix := range appendices {
		if appendix == key {
			return true
		}
	}
	return false
}

func reportAlertRecordStatus(row HostInspectionAlertRecord) string {
	status := reportAlertStatus(row.Status)
	if row.RecoveredAfterPeriod {
		status += "（报告后恢复）"
	}
	if row.ClosedAfterPeriod {
		status += "（报告后关闭）"
	}
	return status
}
