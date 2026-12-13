package service

import (
	"context"
	"net/http"
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
)

func TestAlertDestinationsBlockPrivateLoopbackAndMetadataByDefault(t *testing.T) {
	prev := allowLoopbackAlertTargetsForTest
	allowLoopbackAlertTargetsForTest = false
	t.Cleanup(func() { allowLoopbackAlertTargetsForTest = prev })

	for _, blockedHost := range []string{
		"127.0.0.1",
		"::1",
		"169.254.169.254",
		"10.0.0.8",
		"192.168.1.1",
		"100.64.0.1",
	} {
		if err := validateAlertTargetHost(context.Background(), blockedHost); err == nil {
			t.Fatalf("expected %s to be blocked by default", blockedHost)
		}
	}

	channel := savedTestChannel(t, "webhook", map[string]any{"webhookUrl": "http://169.254.169.254/latest/meta-data/"})
	if res := SendAlertChannelTest(context.Background(), channel, ""); res == nil || res.Status != http.StatusBadRequest {
		t.Fatalf("expected 400 for metadata webhook, got %+v", res)
	}

	smtp := model.AlertChannel{
		ID:          1,
		Name:        "internal-smtp",
		ChannelType: "email",
		Config:      `{"smtpHost":"127.0.0.1","smtpPort":25,"fromEmail":"alert@example.com"}`,
	}
	if res := SendAlertChannelTest(context.Background(), smtp, "user@example.com"); res == nil || res.Status != http.StatusBadRequest {
		t.Fatalf("expected 400 for loopback SMTP when loopback test exemption is off, got %+v", res)
	}

	t.Setenv("OPSHUB_ALLOW_PRIVATE_ALERT_WEBHOOK", "true")
	if err := validateAlertTargetHost(context.Background(), "10.0.0.8"); err != nil {
		t.Fatalf("expected OPSHUB_ALLOW_PRIVATE_ALERT_WEBHOOK=true to allow private destination, got %v", err)
	}
}
