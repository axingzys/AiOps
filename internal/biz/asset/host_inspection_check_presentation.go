package asset

import (
	"fmt"
	"strings"
)

// Complete state checks from their frozen evidence. Callers must pass the
// thresholds saved with the report, never the current template or host state.
func completeInspectionCheck(c *HostInspectionCheckResult, t HostInspectionThresholds) {
	if c.MonitorRuleID != 0 {
		return
	}
	if c.CheckKey == "collect_freshness" {
		c.Title = "主机数据时效性"
	}
	if c.MonitorObject == "" {
		c.MonitorObject = inspectionBuiltinObject(*c)
	}
	result, standard := "", ""
	passed := c.Status == HostInspectionCheckPassed && c.Trustworthy
	switch c.CheckKey {
	case "collect_channel":
		standard = "已配置采集通道"
		if passed {
			result = "已配置"
		}
	case "collect_status":
		standard = "最近一次采集成功"
		if passed {
			result = "采集成功"
		} else if c.Status == HostInspectionCheckFailed {
			result = "采集失败"
		}
	case "collect_freshness":
		result = inspectionCheckTimestamp("最近采集", c)
		standard = inspectionUpdateStandard(t.HostStaleHours, "小时")
	case "live_collect":
		standard = "采集完成且无错误"
		if passed {
			result = "本次采集成功"
		} else if c.Status == HostInspectionCheckFailed {
			result = "本次采集失败"
		}
	case "agent_registered":
		standard = "Agent 已完成注册"
		if passed {
			result = "已注册"
		}
	case "agent_heartbeat":
		result = inspectionCheckTimestamp("最近心跳", c)
		standard = inspectionUpdateStandard(t.AgentHeartbeatStaleSeconds, "秒")
	case "agent_inventory":
		result = inspectionCheckTimestamp("最近上报", c)
		standard = inspectionUpdateStandard(t.AgentInventoryStaleSeconds, "秒")
	case "network_source":
		if t.InventoryStaleHours > 0 {
			standard = fmt.Sprintf("列表可读取，且在 %g 小时有效期内", t.InventoryStaleHours)
		}
		if passed {
			result = "端口列表可用"
		}
	case "alert_source":
		standard = "告警记录可读取"
		if passed {
			result = "查询成功"
		}
	case "sensitive_port_exposed":
		standard = "仅监听必要地址"
	case "process_collection":
		if c.Status == HostInspectionCheckSkipped && (c.CollectedAt == nil || c.CollectedAt.IsZero()) {
			c.CurrentValue = firstNonEmptyString(c.Reason, "未取得全量进程快照")
		}
	case "mount_usage":
		if t.DiskWarning > 0 && t.DiskHigh > 0 {
			standard = fmt.Sprintf("warning %.2f%% / high %.2f%%", t.DiskWarning, t.DiskHigh)
		}
	case "top_process_high_usage":
		if t.ProcessCPUWarning > 0 && t.ProcessMemoryWarning > 0 {
			standard = fmt.Sprintf("CPU < %.2f%% / MEM < %.2f%%", t.ProcessCPUWarning, t.ProcessMemoryWarning)
		}
	}
	if c.Status == HostInspectionCheckNotApplicable {
		result, standard = c.Reason, "不适用"
	}
	if strings.TrimSpace(c.CurrentValue) == "" {
		c.CurrentValue = firstNonEmptyString(result, c.Reason, "未记录")
	}
	if strings.TrimSpace(c.Threshold) == "" {
		c.Threshold = firstNonEmptyString(standard, "未记录")
	}
}

func inspectionCheckTimestamp(label string, c *HostInspectionCheckResult) string {
	if c.CollectedAt == nil || c.CollectedAt.IsZero() {
		return ""
	}
	return label + "：" + reportDisplayTime(c.CollectedAt)
}

func inspectionUpdateStandard(value float64, unit string) string {
	if value <= 0 {
		return ""
	}
	return fmt.Sprintf("%g %s内更新", value, unit)
}
