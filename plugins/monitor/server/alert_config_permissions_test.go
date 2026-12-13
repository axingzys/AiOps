package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
)

func TestAlertConfigResponsesMaskSavedEndpointsAndSecrets(t *testing.T) {
	channel := model.AlertChannel{Config: `{"smtpHost":"mail.example.test","smtpPassword":"fixture-password","smtpPort":465,"smtpSecurity":"ssl","feishuWebhook":"https://example.test/private","unknown":{"token":"opaque"},"https://example.test/key":"hidden"}`}
	safe := safeAlertChannel(channel)
	want := `{"feishuWebhook":"******","smtpHost":"******","smtpPassword":"******","smtpPort":465,"smtpSecurity":"ssl"}`
	if safe.Config != want {
		t.Fatalf("unexpected sanitized config: %s", safe.Config)
	}
	if !strings.Contains(channel.Config, "fixture-password") {
		t.Fatal("response sanitization modified saved config")
	}
	relation := safeAlertReceiverChannel(model.AlertReceiverChannel{Config: channel.Config})
	if relation.Config != "" {
		t.Fatalf("receiver channel echoed config: %s", relation.Config)
	}
}

func TestMergeAlertConfigRetainsExistingSecretsOnlyForSameDestination(t *testing.T) {
	previous := `{"smtpHost":"mail.example.test","smtpPassword":"fixture-password","smtpPort":465,"smtpSecurity":"ssl"}`
	got, err := mergeAlertConfig(previous, `{"smtpHost":"******","smtpPassword":"","smtpPort":465,"smtpSecurity":"ssl","fromName":"OpsHub"}`, "email")
	if err != nil || !strings.Contains(got, "fixture-password") || !strings.Contains(got, "mail.example.test") || !strings.Contains(got, "OpsHub") {
		t.Fatalf("stored values were lost after masked edit: %q (%v)", got, err)
	}
	if _, err := mergeAlertConfig(previous, `{"smtpHost":"smtp-new.example.test","smtpPassword":"******"}`, "email"); err == nil {
		t.Fatal("change of destination reused an existing SMTP password")
	}
	if _, err := mergeAlertConfig(previous, `{"SMTPHOST":"smtp-new.example.test","SMTPPASSWORD":"******"}`, "email"); err == nil {
		t.Fatal("case alias bypassed SMTP destination binding")
	}
	if _, err := mergeAlertConfig(previous, `{"smtpHost":"******","SMTPHOST":"smtp-new.example.test"}`, "email"); err == nil {
		t.Fatal("duplicate destination aliases were accepted")
	}
	if _, err := mergeAlertConfig(`{"dingtalkWebhook":"https://example.test/1","dingtalkSecret":"fixture-signing-key"}`, `{"dingtalkWebhook":"https://example.test/2"}`, "dingtalk"); err == nil {
		t.Fatal("change of destination reused an existing signing key")
	}
	if got, err := mergeAlertConfig("", `{"feishuWebhook":"******"}`, "feishu"); err != nil || got != "{}" {
		t.Fatalf("mask placeholder should not be stored: %q (%v)", got, err)
	}
}

func TestMonitorSelectorsAllowTheCallingFeatureWithoutGrantingChannelManagement(t *testing.T) {
	checker := func(_ context.Context, _ uint, code string) (bool, error) {
		return code == hostInspectionMenuPermission, nil
	}
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set(rbacservice.UserIdKey, uint(9)) })
	handler := func(c *gin.Context) { c.Status(http.StatusNoContent) }
	router.GET("/channels", requireAnyMonitorMenuPermission(checker, alertChannelMenuPermission, hostInspectionMenuPermission), handler)
	router.GET("/channels/1", requireMonitorMenuPermission(checker, alertChannelMenuPermission), handler)
	for _, tc := range []struct {
		path string
		want int
	}{
		{"/channels", http.StatusNoContent},
		{"/channels/1", http.StatusForbidden},
	} {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if response.Code != tc.want {
			t.Fatalf("%s returned %d, want %d", tc.path, response.Code, tc.want)
		}
	}
}
