package service

import (
	"encoding/json"
	"math"
	"net/url"
	"strings"
	"testing"
	"time"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
)

func TestHostAlertFeishuLifecycleCards(t *testing.T) {
	now := time.Date(2026, 11, 6, 15, 12, 0, 0, time.FixedZone("CST", 8*3600))
	started := now.Add(-12 * time.Minute)
	host := &assetbiz.Host{Name: "dev-node-12", IP: "192.168.1.12"}
	host.ID = 12
	for _, metric := range []string{hostAlertMetricCPUUsage, hostAlertMetricMemoryUsage, hostAlertMetricDiskUsage} {
		for _, action := range []hostAlertAction{hostAlertActionTrigger, hostAlertActionRepeat, hostAlertActionRecover} {
			t.Run(metric+"/"+string(action), func(t *testing.T) {
				rule := &model.HostAlertRule{ID: 23, Name: "业务保护规则", Metric: metric, Threshold: 85, Severity: "critical", NotificationTemplate: "自定义说明：{{message}}"}
				cfg := hostAlertRuleConfig{TriggerCount: 4, TriggerTotal: 5, RecoverCount: 3, RecoverThreshold: 75}
				evaluation := hostAlertEvaluation{CurrentValue: 91.6, Threshold: 85, RecoverThreshold: 75, TriggerMessage: "指标超过阈值", RecoveryMessage: "指标已恢复"}
				incident := &model.AlertIncident{ID: 42, HostID: host.ID, StartsAt: &started}
				message := buildHostAlertMessage(host, rule, evaluation)
				if action == hostAlertActionRecover {
					incident.ResolvedAt = &now
					evaluation.CurrentValue = 42.3
					message = buildHostRecoveryMessage(host, rule, evaluation)
				}
				applyHostAlertCardData(&message, rule, cfg, incident, evaluation, action, now, "http://192.168.1.12")
				receivers := []ReceiverInfo{{FeishuID: "ou_valid_user"}, {FeishuID: "all"}}
				payload := captureAlertWebhookPayload(t, func(endpoint string) error {
					return NewAlertService().sendFeishu(message, AlertChannelConfig{FeishuWebhook: endpoint}, &receivers)
				})
				if payload["msg_type"] != "interactive" || payload["content"] != nil {
					t.Fatalf("not a native interactive card: %#v", payload)
				}
				header := payload["card"].(map[string]interface{})["header"].(map[string]interface{})
				text := marshalPayload(t, payload)
				for _, want := range []string{"dev-node-12", "192.168.1.12", "业务保护规则", "自定义说明", "4 次", "12 分钟", "ou_valid_user", "/asset/hosts?hostId=12", "/monitor/host-alert-rules?hostId=12"} {
					if action == hostAlertActionRecover && want == "4 次" {
						want = "连续 3 次"
					}
					if !strings.Contains(text, want) {
						t.Errorf("missing %q in %s", want, text)
					}
				}
				if action == hostAlertActionRecover {
					if header["template"] != "green" || !strings.Contains(text, "已恢复") || !strings.Contains(text, "42.30%") || !strings.Contains(text, "75.00%") || !strings.Contains(text, "恢复时间") || !strings.Contains(text, "status=resolved") {
						t.Fatalf("recovery must be green and carry recovery values, even for critical rules: %s", text)
					}
					if strings.Contains(text, "91.60%") {
						t.Fatal("recovery shows an old trigger value")
					}
				} else if header["template"] != "red" || !strings.Contains(text, "91.60%") || !strings.Contains(text, "85.00%") {
					t.Fatalf("critical trigger card is wrong: %s", text)
				}
				if action == hostAlertActionRepeat && !strings.Contains(text, "持续告警") {
					t.Fatal("repeat notification is indistinguishable from first trigger")
				}
			})
		}
	}
}

func TestHostAlertFeishuEscapingAndMissingMetadata(t *testing.T) {
	value := 2.0
	message := AlertMessage{ResourceType: "host", ResourceName: "<at id=all></at>*host*", Metric: hostAlertMetricProcessMissing, CurrentValue: &value, Status: "warning", Message: "原始自定义文案 <at id=all></at>"}
	payload := buildHostAlertFeishuCard(message, nil)
	if payload["card"].(map[string]interface{})["header"].(map[string]interface{})["template"] != "orange" {
		t.Fatal("warning color is wrong")
	}
	data := payload["card"].(map[string]interface{})["elements"].([]map[string]interface{})
	for _, el := range data {
		if text, ok := el["text"].(map[string]interface{}); ok && text["tag"] == "lark_md" && strings.Contains(text["content"].(string), "<at id=all>") {
			t.Fatal("untrusted text created a mention")
		}
		if fields, ok := el["fields"].([]map[string]interface{}); ok {
			for _, field := range fields {
				content := field["text"].(map[string]interface{})["content"].(string)
				if strings.Contains(content, "<at id=all>") {
					t.Fatal("untrusted host name created a mention")
				}
			}
		}
		if el["tag"] == "action" {
			t.Fatal("legacy metadata generated bogus action links")
		}
	}
	if !strings.Contains(marshalPayload(t, payload), "2 个") {
		t.Fatal("process counts were formatted as a percentage")
	}
	message.CurrentValue = nil
	if !strings.Contains(marshalPayload(t, buildHostAlertFeishuCard(message, nil)), "暂无数据") {
		t.Fatal("missing metric became zero")
	}
}

func TestHostAlertCardMetadataUsesCurrentOccurrence(t *testing.T) {
	now := time.Date(2026, 11, 6, 15, 0, 0, 0, time.UTC)
	old := now.Add(-24 * time.Hour)
	incident := &model.AlertIncident{HostID: 12, Status: model.AlertIncidentStatusResolved, FirstTriggeredAt: &old, StartsAt: &old, EndsAt: &old, ResolvedAt: &old, LabelsJSON: "{}", AnnotationsJSON: "{}"}
	cfg := hostAlertRuleConfig{TriggerCount: 1, TriggerTotal: 1, RecoverCount: 2, RecoverThreshold: 75}
	evaluation := hostAlertEvaluation{Alerting: true, CurrentValue: 91.6, Threshold: 85, RecoverThreshold: 75}
	action := applyHostAlertEvaluation(incident, cfg, evaluation, now)
	rule := &model.HostAlertRule{Metric: hostAlertMetricMemoryUsage, Name: "memory", Threshold: 85}
	message := AlertMessage{}
	applyHostAlertCardData(&message, rule, cfg, incident, evaluation, action, now, "https://ops.example.com/ops")
	if action != hostAlertActionTrigger || !message.HostAlert.StartsAt.Equal(now) || message.HostAlert.ResolvedAt != nil {
		t.Fatal("new occurrence reused old lifecycle timestamps")
	}
	if message.HostAlert.HostURL != "https://ops.example.com/ops/asset/hosts?hostId=12" {
		t.Fatal(message.HostAlert.HostURL)
	}
	evaluation.Alerting, evaluation.Recovering = false, true
	for i := 1; i <= 2; i++ {
		action = applyHostAlertEvaluation(incident, cfg, evaluation, now.Add(time.Duration(i)*time.Minute))
	}
	applyHostAlertCardData(&message, rule, cfg, incident, evaluation, action, now.Add(2*time.Minute), "https://ops.example.com")
	u, _ := url.Parse(message.HostAlert.AlertsURL)
	if action != hostAlertActionRecover || u.Query().Get("status") != "resolved" || formatHostAlertCardDuration(*message.HostAlert.StartsAt, *message.HostAlert.ResolvedAt) != "2 分钟" {
		t.Fatalf("wrong recovery context: %+v", message.HostAlert)
	}
	encoded, _ := json.Marshal(message)
	var decoded AlertMessage
	if err := json.Unmarshal(encoded, &decoded); err != nil || decoded.HostAlert == nil || !decoded.HostAlert.ResolvedAt.Equal(*incident.ResolvedAt) {
		t.Fatal("structured delivery data did not survive serialization")
	}
}

func TestHostAlertCardRejectsUnsafeURLsAndFormatsValues(t *testing.T) {
	for _, base := range []string{"", "javascript:alert(1)", "ftp://example.com", "https://user:password@example.com", "https://example.com/?token=secret", "https://example.com/#fragment"} {
		if link := hostAlertCardURL(base, "/asset/hosts", nil); link != "" {
			t.Errorf("unsafe platform URL accepted: %q", base)
		}
	}
	for _, tc := range []struct {
		metric string
		value  float64
		want   string
	}{
		{hostAlertMetricCPUUsage, 91.6, "91.60%"}, {hostAlertMetricProcessCPUUsage, 240, "240.00%"},
		{hostAlertMetricDiskIOAwait, 0.123, "0.123 秒"}, {hostAlertMetricAgentReportStale, 180, "180 秒"},
		{hostAlertMetricJVMThreadCount, 16, "16 个"}, {hostAlertMetricDiskTemperature, 42, "42.00 ℃"},
		{hostAlertMetricCPUUsage, math.NaN(), "暂无数据"},
	} {
		if got := formatHostAlertCardValue(tc.metric, tc.value); got != tc.want {
			t.Errorf("%s: %q != %q", tc.metric, got, tc.want)
		}
	}
	if hostAlertCardOperator(hostAlertMetricProcessMissing, true) != "≥" || hostAlertCardOperator(hostAlertMetricAgentReportStale, true) != "≤" {
		t.Fatal("low-is-bad or timeout recovery operator is incorrect")
	}
}

func TestHostAlertCardRuntimeFrontendURL(t *testing.T) {
	t.Setenv("OPSHUB_SERVER_FRONTEND_URL", " http://192.168.1.12 ")
	t.Setenv("OPSHUB_SERVER_EXTERNAL_URL", "https://api.example.com")
	if got := hostAlertCardFrontendURL(); got != "http://192.168.1.12" {
		t.Fatalf("explicit frontend URL lost to a local development default: %q", got)
	}
	t.Setenv("OPSHUB_SERVER_FRONTEND_URL", "")
	if got := hostAlertCardFrontendURL(); got != "https://api.example.com" {
		t.Fatalf("external URL fallback missing: %q", got)
	}
}
