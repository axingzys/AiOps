package service

import (
	"fmt"
	"html"
	"math"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/internal/conf"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
)

// HostAlertCardData carries the evaluated rule and this occurrence's lifecycle.
// Keep it structured: custom notification text is not a source of metric values.
type HostAlertCardData struct {
	RuleName         string     `json:"ruleName"`
	Action           string     `json:"action"`
	TriggerThreshold float64    `json:"triggerThreshold"`
	RecoverThreshold float64    `json:"recoverThreshold"`
	TriggerCount     int        `json:"triggerCount"`
	TriggerTotal     int        `json:"triggerTotal"`
	RecoverCount     int        `json:"recoverCount"`
	DimensionKey     string     `json:"dimensionKey,omitempty"`
	DimensionValue   string     `json:"dimensionValue,omitempty"`
	StartsAt         *time.Time `json:"startsAt,omitempty"`
	ResolvedAt       *time.Time `json:"resolvedAt,omitempty"`
	EvaluatedAt      time.Time  `json:"evaluatedAt"`
	HostURL          string     `json:"hostUrl,omitempty"`
	AlertsURL        string     `json:"alertsUrl,omitempty"`
}

func hostAlertCardFrontendURL() string {
	// Viper only unmarshals automatic environment values for known config keys.
	// Older deployed templates omit frontend_url/external_url, so honor the
	// explicit runtime overrides before consulting the loaded configuration.
	if value := strings.TrimSpace(os.Getenv("OPSHUB_SERVER_FRONTEND_URL")); value != "" {
		return value
	}
	cfg := conf.Get()
	if cfg != nil && strings.TrimSpace(cfg.Server.FrontendURL) != "" {
		return cfg.Server.FrontendURL
	}
	if value := strings.TrimSpace(os.Getenv("OPSHUB_SERVER_EXTERNAL_URL")); value != "" {
		return value
	}
	if cfg != nil {
		return strings.TrimSpace(cfg.Server.ExternalURL)
	}
	return ""
}

func applyHostAlertCardData(message *AlertMessage, rule *model.HostAlertRule, cfg hostAlertRuleConfig, incident *model.AlertIncident, evaluation hostAlertEvaluation, action hostAlertAction, now time.Time, frontendURL string) {
	status := model.AlertIncidentStatusFiring
	if action == hostAlertActionRecover {
		status = model.AlertIncidentStatusResolved
	}
	message.HostAlert = &HostAlertCardData{
		RuleName: rule.Name, Action: string(action),
		TriggerThreshold: rule.Threshold, RecoverThreshold: cfg.RecoverThreshold,
		TriggerCount: cfg.TriggerCount, TriggerTotal: cfg.TriggerTotal, RecoverCount: cfg.RecoverCount,
		DimensionKey: evaluation.DimensionKey, DimensionValue: evaluation.DimensionValue,
		StartsAt: incident.StartsAt, ResolvedAt: incident.ResolvedAt, EvaluatedAt: now,
		HostURL: hostAlertCardURL(frontendURL, "/asset/hosts", url.Values{"hostId": {strconv.FormatUint(uint64(incident.HostID), 10)}}),
		AlertsURL: hostAlertCardURL(frontendURL, "/monitor/host-alert-rules", url.Values{
			"hostId": {strconv.FormatUint(uint64(incident.HostID), 10)}, "status": {status},
		}),
	}
}

func hostAlertCardURL(base, path string, query url.Values) string {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	u.Path = strings.TrimRight(u.Path, "/") + path
	u.RawPath = ""
	u.RawQuery = query.Encode()
	return u.String()
}

func buildHostAlertFeishuCard(message AlertMessage, receivers *[]ReceiverInfo) map[string]interface{} {
	recovered := message.Status == model.AlertIncidentStatusResolved || strings.HasSuffix(message.AlertType, "_recovered")
	color, state := "orange", "警告 · 告警中"
	if message.Severity == "critical" || message.Status == "critical" {
		color, state = "red", "严重 · 告警中"
	}
	metricName := hostAlertMetricText(message.Metric)
	if message.Metric == "" {
		metricName = "主机监控"
	}
	title := metricName + "告警"
	switch message.Metric {
	case hostAlertMetricCPUUsage, hostAlertMetricMemoryUsage, hostAlertMetricDiskUsage:
		title = metricName + "持续偏高"
	}
	if message.HostAlert != nil && message.HostAlert.Action == string(hostAlertActionRepeat) {
		title, state = metricName+"持续告警", strings.Replace(state, "告警中", "持续告警", 1)
	}
	if recovered {
		color, state, title = "green", "已恢复", metricName+"已恢复"
	}
	current := "暂无数据"
	if message.CurrentValue != nil {
		current = formatHostAlertCardValue(message.Metric, *message.CurrentValue)
	}
	elements := []map[string]interface{}{
		hostAlertCardMarkdown("**当前" + hostAlertCardText(metricName) + "**\n**" + current + "**"),
		{"tag": "hr"},
	}
	fields := []map[string]interface{}{
		feishuCardField("主机", hostAlertCardText(message.displayResourceName())),
		feishuCardField("状态", state),
	}
	if target := message.displayResourceTarget(); target != "" && target != "-" && target != message.displayResourceName() {
		fields = append(fields, feishuCardField("IP 地址", hostAlertCardText(target)))
	}
	data := message.HostAlert
	if data != nil {
		fields = append(fields, feishuCardField("规则", hostAlertCardText(data.RuleName)))
		threshold, label := data.TriggerThreshold, "告警阈值"
		if recovered {
			threshold, label = data.RecoverThreshold, "恢复阈值"
		}
		fields = append(fields, feishuCardField(label, hostAlertCardOperator(message.Metric, recovered)+" "+formatHostAlertCardValue(message.Metric, threshold)))
		if data.DimensionValue != "" {
			label := map[string]string{"mount_point": "挂载点", "device": "设备", "interface": "网卡", "watch_id": "检查标识"}[data.DimensionKey]
			if label == "" {
				label = "监控维度"
			}
			fields = append(fields, feishuCardField(label, hostAlertCardText(data.DimensionValue)))
		}
	}
	elements = append(elements, map[string]interface{}{"tag": "div", "fields": fields})
	if data != nil {
		condition := fmt.Sprintf("**触发条件**\n最近 %d 次有效检查中，至少 %d 次命中告警条件。", data.TriggerTotal, data.TriggerCount)
		if recovered {
			condition = fmt.Sprintf("**恢复条件**\n连续 %d 次有效检查满足恢复条件，本次告警已解除。", data.RecoverCount)
		}
		elements = append(elements, hostAlertCardMarkdown(condition))
	}
	if strings.TrimSpace(message.Message) != "" {
		elements = append(elements, map[string]interface{}{
			"tag": "div", "text": map[string]interface{}{"tag": "plain_text", "content": limitFeishuCardText(message.Message)},
		})
	}
	if data != nil && data.StartsAt != nil && !data.StartsAt.IsZero() {
		end := data.EvaluatedAt
		times := "**告警时间**　" + data.StartsAt.Format("2006-01-02 15:04:05")
		if recovered && data.ResolvedAt != nil && !data.ResolvedAt.IsZero() {
			end = *data.ResolvedAt
			times += "\n**恢复时间**　" + end.Format("2006-01-02 15:04:05")
		}
		times += "\n**持续时间**　" + formatHostAlertCardDuration(*data.StartsAt, end)
		elements = append(elements, map[string]interface{}{"tag": "hr"}, hostAlertCardMarkdown(times))
	}
	if mentions := buildFeishuCardReceiverText(receivers); mentions != "" {
		elements = append(elements, hostAlertCardMarkdown(mentions))
	}
	if data != nil {
		actions := make([]map[string]interface{}, 0, 2)
		for _, button := range []struct{ label, link, kind string }{{"查看主机", data.HostURL, "primary"}, {"查看告警", data.AlertsURL, "default"}} {
			if isHostAlertCardLink(button.link) {
				actions = append(actions, map[string]interface{}{
					"tag": "button", "type": button.kind, "url": button.link,
					"text": map[string]interface{}{"tag": "plain_text", "content": button.label},
				})
			}
		}
		if len(actions) > 0 {
			elements = append(elements, map[string]interface{}{"tag": "action", "actions": actions})
		}
	}
	footer := "OpsCenter · 主机监控"
	if message.Timestamp != "" {
		footer += "　通知时间：" + message.Timestamp
	}
	elements = append(elements, map[string]interface{}{"tag": "note", "elements": []map[string]interface{}{{"tag": "plain_text", "content": footer}}})
	return map[string]interface{}{
		"msg_type": "interactive",
		"card": map[string]interface{}{
			"config":   map[string]interface{}{"wide_screen_mode": true},
			"header":   map[string]interface{}{"template": color, "title": map[string]interface{}{"tag": "plain_text", "content": title}},
			"elements": elements,
		},
	}
}

func hostAlertCardMarkdown(text string) map[string]interface{} {
	return map[string]interface{}{"tag": "div", "text": map[string]interface{}{"tag": "lark_md", "content": text}}
}

func hostAlertCardText(text string) string {
	text = html.EscapeString(text)
	return strings.NewReplacer("\\", "\\\\", "*", "\\*", "_", "\\_", "`", "\\`", "[", "\\[", "]", "\\]").Replace(text)
}

func isHostAlertCardLink(link string) bool {
	u, err := url.Parse(link)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil
}

func hostAlertCardOperator(metric string, recovered bool) string {
	if metric == hostAlertMetricAgentOffline || metric == hostAlertMetricAgentReportStale || metric == hostAlertMetricAgentMetricsStale {
		if recovered {
			return "≤"
		}
		return ">"
	}
	if hostAlertMetricIsLowerBad(metric) {
		if recovered {
			return "≥"
		}
		return "<"
	}
	if recovered {
		return "<"
	}
	return "≥"
}

func formatHostAlertCardValue(metric string, value float64) string {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return "暂无数据"
	}
	switch metric {
	case hostAlertMetricAgentOffline, hostAlertMetricAgentReportStale, hostAlertMetricAgentMetricsStale:
		return fmt.Sprintf("%.0f 秒", value)
	case hostAlertMetricDiskIOAwait:
		return fmt.Sprintf("%.3f 秒", value)
	case hostAlertMetricProcessMissing, hostAlertMetricJVMThreadCount:
		return fmt.Sprintf("%.0f 个", value)
	case hostAlertMetricNetworkErrorsRate, hostAlertMetricNetworkDropsRate:
		return fmt.Sprintf("%.2f 次/秒", value)
	case hostAlertMetricJVMGCTimeRate:
		return fmt.Sprintf("%.3f 秒/秒", value)
	case hostAlertMetricDiskTemperature:
		return fmt.Sprintf("%.2f ℃", value)
	case hostAlertMetricLoadPerCore, hostAlertMetricPromTargetDown:
		return fmt.Sprintf("%.2f", value)
	case hostAlertMetricPortListen, hostAlertMetricHTTPHealth, hostAlertMetricSmartHealth, hostAlertMetricFilesystemReadonly, hostAlertMetricProcessRestarted:
		return fmt.Sprintf("%.0f", value)
	default:
		return fmt.Sprintf("%.2f%%", value)
	}
}

func formatHostAlertCardDuration(start, end time.Time) string {
	if end.IsZero() || end.Before(start) {
		return "-"
	}
	seconds := int64(end.Sub(start) / time.Second)
	if seconds == 0 {
		return "刚刚触发"
	}
	parts := make([]string, 0, 4)
	for _, unit := range []struct {
		seconds int64
		name    string
	}{{86400, "天"}, {3600, "小时"}, {60, "分钟"}, {1, "秒"}} {
		if amount := seconds / unit.seconds; amount > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", amount, unit.name))
			seconds %= unit.seconds
		}
	}
	return strings.Join(parts, " ")
}
