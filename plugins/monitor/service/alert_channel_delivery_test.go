package service

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
)

func TestAlertChannelTestChecksSelectedWebhookReceipt(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("a different channel was contacted")
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer other.Close()

	for _, tc := range []struct {
		name, channel, key, response string
		httpStatus, wantStatus       int
		wantMessage                  string
	}{
		{"Feishu accepted", "feishu", "feishuWebhook", `{"code":0}`, 200, 0, ""},
		{"Feishu legacy receipt", "feishu", "feishuWebhook", `{"StatusCode":0}`, 200, 0, ""},
		{"Feishu refused", "feishu", "feishuWebhook", `{"code":19021,"msg":"private-reply"}`, 200, 502, "19021"},
		{"WeChat accepted", "wechat", "wechatWebhook", `{"errcode":0}`, 200, 0, ""},
		{"WeChat no receipt", "wechat", "wechatWebhook", `{}`, 200, 502, "缺少结果码"},
		{"DingTalk accepted", "dingtalk", "dingtalkWebhook", `{"errcode":0}`, 200, 0, ""},
		{"DingTalk refused", "dingtalk", "dingtalkWebhook", `{"errcode":310000,"errmsg":"private-reply"}`, 200, 502, "310000"},
		{"custom Webhook accepted", "webhook", "webhookUrl", "", 204, 0, ""},
		{"HTTP refused", "webhook", "webhookUrl", "private-reply", 503, 502, "HTTP 503"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			selected := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				raw, err := io.ReadAll(r.Body)
				if err != nil || r.Method != http.MethodPost || !strings.Contains(string(raw), "【测试】") {
					t.Errorf("expected one labeled test message, got %s %s (%v)", r.Method, raw, err)
				}
				w.WriteHeader(tc.httpStatus)
				if tc.response != "" {
					_, _ = io.WriteString(w, tc.response)
				}
			}))
			defer selected.Close()

			config := map[string]any{"webhookUrl": other.URL}
			config[tc.key] = selected.URL
			channel := savedTestChannel(t, tc.channel, config)
			result := SendAlertChannelTest(t.Context(), channel, "")
			if tc.wantStatus == 0 {
				if result != nil {
					t.Fatalf("test delivery unexpectedly failed: %v", result)
				}
			} else if result == nil || result.Status != tc.wantStatus || !strings.Contains(result.Message, tc.wantMessage) || strings.Contains(result.Message, "private-reply") {
				t.Fatalf("unexpected test result: %+v", result)
			}
			if calls.Load() != 1 {
				t.Fatalf("sent %d requests to selected channel", calls.Load())
			}
		})
	}
}

func TestAlertChannelTestWebhookTimeoutAndRedirect(t *testing.T) {
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("test send followed a redirect")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer sink.Close()

	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, sink.URL, http.StatusTemporaryRedirect)
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}))
	defer slow.Close()

	redirected := savedTestChannel(t, "webhook", map[string]any{"webhookUrl": slow.URL + "/redirect"})
	if result := SendAlertChannelTest(t.Context(), redirected, ""); result == nil || result.Status != http.StatusBadGateway {
		t.Fatalf("redirect accepted: %+v", result)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	timeout := savedTestChannel(t, "webhook", map[string]any{"webhookUrl": slow.URL})
	if result := SendAlertChannelTest(ctx, timeout, ""); result == nil || result.Status != http.StatusGatewayTimeout {
		t.Fatalf("unexpected timeout result: %+v", result)
	}
}

func TestAlertChannelTestSMTPOnlySendsToExplicitRecipient(t *testing.T) {
	server := newFakeSMTPServer(t, fakeSMTPOptions{})
	channel := smtpTestChannel(t, server.addr)

	if result := SendAlertChannelTest(t.Context(), channel, ""); result == nil || result.Status != http.StatusBadRequest {
		t.Fatalf("missing recipient accepted: %+v", result)
	}
	if result := SendAlertChannelTest(t.Context(), channel, "a@example.com, b@example.com"); result == nil || result.Status != http.StatusBadRequest {
		t.Fatalf("multiple recipients accepted: %+v", result)
	}
	if result := SendAlertChannelTest(t.Context(), channel, "test@example.com"); result != nil {
		t.Fatalf("SMTP test failed: %v", result)
	}
	server.assertCommand(t, "RCPT TO:<test@example.com>")
	server.assertCommand(t, "DATA")
	server.mu.Lock()
	defer server.mu.Unlock()
	total := 0
	for _, command := range server.commands {
		if strings.HasPrefix(command, "RCPT TO:") {
			total++
		}
	}
	if total != 1 {
		t.Fatalf("got %d SMTP recipients", total)
	}
}

func TestAlertChannelTestSMTPRejectsWithoutEchoingProviderMessage(t *testing.T) {
	server := newFakeSMTPServer(t, fakeSMTPOptions{recipientReply: "550 private-reply"})
	result := SendAlertChannelTest(t.Context(), smtpTestChannel(t, server.addr), "test@example.com")
	if result == nil || result.Status != http.StatusBadGateway || !strings.Contains(result.Message, "550") || strings.Contains(result.Message, "private-reply") {
		t.Fatalf("unexpected SMTP refusal result: %+v", result)
	}
	server.assertNoCommand(t, "DATA")
}

func TestAlertChannelTestSMTPTimeout(t *testing.T) {
	server := newFakeSMTPServer(t, fakeSMTPOptions{stallGreeting: true})
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	result := SendAlertChannelTest(ctx, smtpTestChannel(t, server.addr), "test@example.com")
	if result == nil || result.Status != http.StatusGatewayTimeout {
		t.Fatalf("unexpected SMTP timeout result: %+v", result)
	}
}

func smtpTestChannel(t *testing.T, addr string) model.AlertChannel {
	t.Helper()
	host, portText, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	return savedTestChannel(t, "email", map[string]any{
		"smtpHost": host, "smtpPort": port, "smtpSecurity": "none", "fromEmail": "opshub@example.com",
	})
}

func savedTestChannel(t *testing.T, channelType string, config map[string]any) model.AlertChannel {
	t.Helper()
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	return model.AlertChannel{ID: 21, Name: "模拟通道", ChannelType: channelType, Config: string(raw)}
}
