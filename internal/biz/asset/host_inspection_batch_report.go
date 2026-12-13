package asset

import (
	"encoding/json"
	"fmt"
	"strings"

	docxrender "github.com/ydcloud-dy/opshub/internal/pkg/docx"
	"github.com/ydcloud-dy/opshub/pkg/agentprocess"
)

// Summary and individual reports use the same frozen checks. Normal process
// rows remain in individual reports; the batch carries only exceptions.
func populateInspectionBatchSummary(batch *HostInspectionBatchVO, reports map[uint]*HostInspectionReport) {
	batch.Exceptions = []HostInspectionBatchExceptionVO{}
	for _, item := range batch.Items {
		item.EnabledRuleCount = 0
		appendException := func(title, object, value, threshold, status, reason string) {
			batch.Exceptions = append(batch.Exceptions, HostInspectionBatchExceptionVO{
				HostID: item.HostID, ReportID: item.ReportID, HostName: item.HostName, HostIP: item.HostIP,
				Title: title, MonitorObject: object, CurrentValue: value, Threshold: threshold, Status: status, Reason: reason,
			})
		}
		if item.Status == HostInspectionStatusFailed || item.Status == HostInspectionStatusTimeout || item.Status == HostInspectionStatusCanceled || item.Status == "skipped" {
			appendException("巡检执行", "主机", firstNonEmptyString(item.ErrorMessage, inspectionStatusText(item.Status)), "巡检完成", "execution_failed", item.ErrorMessage)
		}
		report := reports[item.ReportID]
		if report == nil {
			continue
		}
		for _, field := range inspectionBasicInformation(report) {
			if field.Key == "os" {
				item.OS = fmt.Sprint(field.Value)
			}
		}
		var processes struct {
			Version  int        `json:"version"`
			Total    int        `json:"total"`
			Complete bool       `json:"complete"`
			Items    []struct{} `json:"items"`
		}
		if json.Unmarshal([]byte(report.ProcessSnapshotJSON), &processes) == nil && (processes.Version == 1 || processes.Version == agentprocess.SnapshotVersion) && (processes.Total > 0 || processes.Complete) {
			count := len(processes.Items)
			item.ProcessCount, item.ProcessComplete = &count, processes.Complete
		}
		isWindows := isReportWindows(report)
		for _, check := range inspectionBaseChecks(DecodeHostInspectionChecks(report)) {
			if check.ObservationOnly || (check.Status != HostInspectionCheckFailed && check.Status != HostInspectionCheckSkipped) {
				continue
			}
			if isFrozenPseudoMountCheck(check) || isFrozenWindowsLinuxOnlyCheck(check, isWindows) {
				continue
			}
			appendException(
				check.Title,
				firstNonEmptyString(check.MonitorObject, inspectionBuiltinObject(check)),
				formatCheckDisplayValue(check),
				formatCheckDisplayThreshold(check),
				check.Status,
				humanizeInspectionError(check.Reason),
			)
		}
		for _, rule := range item.MonitoringSummary.Items {
			if rule.RuleState == "enabled" {
				item.EnabledRuleCount++
			}
			status := inspectionMonitorCheckStatus(rule)
			if status == HostInspectionCheckFailed || status == HostInspectionCheckSkipped {
				appendException(rule.RuleName, rule.MonitorObject, rule.CurrentValue, rule.Condition, status, rule.EvaluationReason)
			}
		}
	}
}

func formatReportHostLabel(name, ip string) string {
	n := strings.TrimSpace(name)
	a := strings.TrimSpace(ip)
	if n == "" {
		return firstNonEmptyString(a, "—")
	}
	if a == "" || n == a || strings.Contains(n, a) {
		return n
	}
	return n + "\n" + a
}

func inspectionBatchHostTable(batch *HostInspectionBatchVO) docxrender.InspectionAppendix {
	hasSiteGateway := len(batch.SiteGatewayNames) > 0 || len(collectBatchSiteGatewayNames(batch.Items)) > 0
	headers := []string{"主机", "系统", "执行状态", "检查项", "正常", "异常", "数据不足", "进程数量", "启用规则数", "周期内告警次数"}
	if hasSiteGateway {
		headers = []string{"主机", "站点网关", "系统", "执行状态", "检查项", "正常", "异常", "数据不足", "进程数量", "启用规则数", "周期内告警次数"}
	}
	table := docxrender.InspectionAppendix{Title: "主机检查汇总", Headers: headers}
	for _, item := range batch.Items {
		host := formatReportHostLabel(item.HostName, item.HostIP)
		checks, passed, failed, skipped, processes := "—", "—", "—", "—", "—"
		if c := item.Coverage; c != nil {
			checks, passed, failed, skipped = fmt.Sprint(c.Applicable), fmt.Sprint(c.Passed), fmt.Sprint(c.Failed), fmt.Sprint(c.Skipped)
		}
		if item.ProcessCount != nil {
			processes = fmt.Sprint(*item.ProcessCount)
			if !item.ProcessComplete {
				processes += "（部分）"
			}
		}
		if hasSiteGateway {
			table.Rows = append(table.Rows, []string{host, formatSiteGatewayLabel(item.SiteGatewayName, item.SiteGatewayRole), firstNonEmptyString(item.OS, "—"), inspectionStatusText(item.Status), checks, passed, failed, skipped, processes, fmt.Sprint(item.EnabledRuleCount), fmt.Sprint(item.AlertHistory.Total)})
		} else {
			table.Rows = append(table.Rows, []string{host, firstNonEmptyString(item.OS, "—"), inspectionStatusText(item.Status), checks, passed, failed, skipped, processes, fmt.Sprint(item.EnabledRuleCount), fmt.Sprint(item.AlertHistory.Total)})
		}
	}
	return table
}

func inspectionBatchExceptionStatus(status string) string {
	if status == "execution_failed" {
		return "执行失败"
	}
	return inspectionCheckStatusText(status)
}

func inspectionBatchExceptionTable(batch *HostInspectionBatchVO) docxrender.InspectionAppendix {
	table := docxrender.InspectionAppendix{Title: "异常明细", Headers: []string{"主机", "检查项目", "监控对象", "检测值", "判定标准", "状态"}}
	for _, item := range batch.Exceptions {
		table.Rows = append(table.Rows, []string{firstNonEmptyString(item.HostIP, item.HostName, "—"), item.Title, item.MonitorObject, firstNonEmptyString(item.CurrentValue, item.Reason, "—"), readableInspectionThreshold(item.Threshold), inspectionBatchExceptionStatus(item.Status)})
	}
	return table
}

func inspectionBatchAlertTable(history HostInspectionAlertHistory) docxrender.InspectionAppendix {
	table := docxrender.InspectionAppendix{Title: "周期告警记录", Headers: []string{"主机", "告警名称", "发现时间", "恢复 / 关闭时间", "周期内持续", "状态"}}
	for _, item := range history.Items {
		end := reportDisplayTime(item.RecoveredAt)
		if item.ClosedAt != nil {
			end = reportDisplayTime(item.ClosedAt)
		}
		if item.Status == "firing" && item.RecoveredAt == nil && item.ClosedAt == nil {
			end = "尚未恢复"
		}
		table.Rows = append(table.Rows, []string{firstNonEmptyString(item.HostIP, item.HostName, "—"), item.RuleName, reportDisplayTime(item.StartsAt), end, reportAlertDuration(item.PeriodDurationSeconds), reportAlertRecordStatus(item)})
	}
	return table
}
