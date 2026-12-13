package service

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestInspectionNotificationDetailsReachOnlySimulatedChannels(t *testing.T) {
	message := AlertMessage{ResourceType: "host_inspection_schedule", AlertType: "host_inspection_schedule_completed", ResourceName: "mock inspection", Status: "partial_failed", Timestamp: "2026-11-25 10:00:00",
		Message: "巡检计划：mock inspection\n巡检主机：10.0.0.1\n重点风险：\n1. 10.0.0.1：CPU 风险\n另有 3 条重点风险\n失败主机：\n1. 10.0.0.1：采集超时\n另有 2 台失败主机"}
	card := &HostInspectionScheduleAlertCardData{TaskName: "mock inspection", BatchNo: "HIB-mock", Result: "部分失败", TotalHosts: 12, FailedCount: 7, HighCount: 8, PriorityFindingTotal: 8, FailedHostTotal: 7}
	for i := 1; i <= 10; i++ {
		card.HostIPs = append(card.HostIPs, fmt.Sprintf("10.0.0.%d", i))
		if i <= 5 {
			card.PriorityFindings = append(card.PriorityFindings, HostInspectionScheduleAlertFindingData{HostIP: "10.0.0.1", HostName: "mock-host", Severity: "高危", Title: "CPU 风险"})
			card.FailedHosts = append(card.FailedHosts, HostInspectionScheduleAlertFailedHostData{HostIP: "10.0.0.1", HostName: "mock-host", Status: "失败", Reason: "采集超时"})
		}
	}
	message.Inspection = card
	for _, channel := range []string{"wecom", "dingtalk", "feishu", "webhook"} {
		t.Run(channel, func(t *testing.T) {
			payloads := make(chan map[string]interface{}, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var payload map[string]interface{}
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Error(err)
				}
				payloads <- payload
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"code":0,"errcode":0}`))
			}))
			defer server.Close()
			config := AlertChannelConfig{WeChatWebhook: server.URL, DingTalkWebhook: server.URL, FeishuWebhook: server.URL, WebhookURL: server.URL}
			service := NewAlertService()
			var err error
			switch channel {
			case "wecom":
				err = service.sendWeChat(message, config, nil)
			case "dingtalk":
				err = service.sendDingTalk(message, config, nil)
			case "feishu":
				err = service.sendFeishu(message, config, nil)
			case "webhook":
				err = service.sendWebhook(message, config)
			}
			if err != nil {
				t.Fatal(err)
			}
			var payload map[string]interface{}
			select {
			case payload = <-payloads:
			default:
				t.Fatal("simulated receiver did not get a payload")
			}
			body, _ := json.Marshal(payload)
			for _, want := range []string{"10.0.0.1", "CPU 风险", "采集超时", "另有 3 条重点风险", "另有 2 台失败主机"} {
				if !strings.Contains(string(body), want) {
					t.Fatalf("%s lost notification detail %q: %s", channel, want, body)
				}
			}
			if channel == "webhook" {
				data := payload["inspection"].(map[string]interface{})
				if data["priorityFindingTotal"] != float64(8) || data["failedHostTotal"] != float64(7) || len(data["priorityFindings"].([]interface{})) != 5 {
					t.Fatal("bounded details lost their original total")
				}
			}
		})
	}
	// Email rendering is checked as HTML only; no SMTP connection is opened.
	email := buildHostInspectionEmailHTML(message)
	for _, want := range []string{"CPU 风险", "采集超时", "另有 3 条重点风险", "另有 2 台失败主机", "等 12 台"} {
		if !strings.Contains(email, want) {
			t.Fatalf("email lost %q", want)
		}
	}
}

func TestInspectionNoticeKnownTotalsDoNotBecomeNoRiskWhenDetailsAreMissing(t *testing.T) {
	card := &HostInspectionScheduleAlertCardData{PriorityFindingTotal: 8, FailedHostTotal: 7}
	message := AlertMessage{ResourceType: "host_inspection_schedule", Inspection: card}
	if got := buildFeishuCardPriorityFindingText(nil, 8); strings.Contains(got, "\n无") || !strings.Contains(got, "8 条") {
		t.Fatalf("missing finding details became no risk: %s", got)
	}
	if got := buildFeishuCardFailedHostText(nil, 7); !strings.Contains(got, "7 台") {
		t.Fatalf("missing failure details became no failed host: %s", got)
	}
	if got := buildHostInspectionEmailHTML(message); !strings.Contains(got, "8 条") || !strings.Contains(got, "7 台") {
		t.Fatal("email hid known failures when detail arrays were absent")
	}
}
