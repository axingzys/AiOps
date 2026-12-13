package asset

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	"github.com/ydcloud-dy/opshub/internal/conf"
	rbacService "github.com/ydcloud-dy/opshub/internal/service/rbac"
)

type serviceMonitorProvider struct{}

func (*serviceMonitorProvider) ListInspectionRules(context.Context) ([]assetbiz.HostInspectionMonitorRule, error) {
	return []assetbiz.HostInspectionMonitorRule{
		{ID: 1, Name: "可巡检的规则", HostIDs: []uint{7}, Config: json.RawMessage(`{"watchId":"private-config"}`)},
		{ID: 2, Name: "其他主机的规则", HostIDs: []uint{9}},
	}, nil
}
func (*serviceMonitorProvider) EvaluateInspectionRule(context.Context, *assetbiz.Host, assetbiz.HostInspectionMonitorRule, time.Duration) (assetbiz.HostInspectionCheckResult, error) {
	return assetbiz.HostInspectionCheckResult{}, nil
}

func TestInspectionMonitorSelectorAndTemplateSaveEnforceHostPermissions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	permissions := &taskListPermissionRepo{hostIDs: []uint{7}}
	uc := assetbiz.NewHostInspectionUseCase(&serviceFakeInspectionRepo{}, nil, nil, nil, nil, conf.HostInspectionConfig{}, conf.AgentConfig{})
	uc.SetMonitorProvider(&serviceMonitorProvider{})
	service := NewHostInspectionService(uc, nil, nil, rbacbiz.NewAssetPermissionUseCase(permissions), conf.HostInspectionConfig{})
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set(rbacService.UserIdKey, uint(42))
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/host-inspection-monitor-rules", nil)
	service.ListInspectionMonitorRules(c)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "可巡检的规则") || strings.Contains(w.Body.String(), "其他主机") || strings.Contains(w.Body.String(), "private-config") || permissions.permission != rbacbiz.PermissionCollect {
		t.Fatalf("unscoped monitor selector: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(w)
	c.Set(rbacService.UserIdKey, uint(42))
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/host-inspection-templates", strings.NewReader(`{"name":"越权规则","monitorRuleIds":[2]}`))
	c.Request.Header.Set("Content-Type", "application/json")
	service.CreateInspectionTemplate(c)
	var body struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Code != http.StatusForbidden {
		t.Fatalf("unauthorized monitor selection accepted: %d %s", w.Code, w.Body.String())
	}
}
