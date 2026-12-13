package service

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
)

func TestInspectionSnapshotTransportKeepsIdempotencyKey(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("Idempotency-Key") != "inspection:4:2:notification" {
			t.Error("missing stable idempotency key")
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	config, _ := json.Marshal(map[string]string{"webhookUrl": server.URL})
	raw, _ := json.Marshal(alertDispatchSnapshotPayload{Channel: model.AlertChannel{ID: 2, Name: "original", ChannelType: "webhook", Config: string(config)}})
	dispatcher := NewAlertDispatcher(nil)
	for i := 0; i < 2; i++ {
		if _, err := dispatcher.DispatchSnapshot(AlertMessage{Message: "isolated transport test"}, string(raw), "inspection:4:2:notification"); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 2 {
		t.Fatalf("local stub calls=%d", calls)
	}
}
func TestInspectionSMTPStableMessageID(t *testing.T) {
	service := NewAlertService()
	message := AlertMessage{IdempotencyKey: "inspection:4:2:email_report", Message: "test"}
	config := AlertChannelConfig{FromEmail: "sender@example.com"}
	first, err := service.buildEmailMessage(message, config, []string{"recipient@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.buildEmailMessage(message, config, []string{"recipient@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	messageID := func(raw []byte) string {
		for _, line := range strings.Split(string(raw), "\r\n") {
			if strings.HasPrefix(line, "Message-ID:") {
				return line
			}
		}
		return ""
	}
	if messageID(first) == "" || messageID(first) != messageID(second) {
		t.Fatal("missing stable Message-ID")
	}
}
