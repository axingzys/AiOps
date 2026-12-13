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
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"gorm.io/gorm"
)

func TestSanitizeAgentBaseURLUsesRequestHostForLocalDefaults(t *testing.T) {
	tests := []struct {
		name         string
		rawBaseURL   string
		fallbackHost string
		defaultPort  int
		want         string
	}{
		{
			name:         "frontend host without port stays on frontend",
			rawBaseURL:   "http://localhost:9876",
			fallbackHost: "192.168.1.12",
			defaultPort:  9876,
			want:         "http://192.168.1.12",
		},
		{
			name:         "explicit request port is preserved",
			rawBaseURL:   "http://localhost:9876",
			fallbackHost: "192.168.1.12:8080",
			defaultPort:  9876,
			want:         "http://192.168.1.12:8080",
		},
		{
			name:         "configured public url is left unchanged",
			rawBaseURL:   "https://opshub.example.com",
			fallbackHost: "192.168.1.12",
			defaultPort:  9876,
			want:         "https://opshub.example.com",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := sanitizeAgentBaseURL(tt.rawBaseURL, tt.fallbackHost, tt.defaultPort); got != tt.want {
				t.Fatalf("sanitizeAgentBaseURL() = %q, want %q", got, tt.want)
			}
		})
	}
}

type serviceUpgradeRepo struct {
	assetbiz.AgentUpgradeRepo
	batch *assetbiz.AgentUpgradeBatch
	items []*assetbiz.AgentUpgradeItem
}

func (r *serviceUpgradeRepo) CreateBatch(_ context.Context, batch *assetbiz.AgentUpgradeBatch, items []*assetbiz.AgentUpgradeItem) (*assetbiz.AgentUpgradeBatch, error) {
	batch.ID = 123
	for i, item := range items {
		item.ID, item.BatchID = uint(i+1), batch.ID
	}
	r.batch, r.items = batch, items
	return batch, nil
}

func (r *serviceUpgradeRepo) GetBatch(_ context.Context, id, operatorID uint) (*assetbiz.AgentUpgradeBatch, []*assetbiz.AgentUpgradeItem, error) {
	if r.batch == nil || r.batch.ID != id || r.batch.OperatorID != operatorID {
		return nil, nil, gorm.ErrRecordNotFound
	}
	return r.batch, r.items, nil
}

type serviceUpgradeAgents struct{ assetbiz.AssetAgentRepo }

func (*serviceUpgradeAgents) ListGovernance(context.Context, []uint) ([]*assetbiz.AgentGovernanceRecord, error) {
	return []*assetbiz.AgentGovernanceRecord{{HostID: 11, HostName: "linux"}, {HostID: 12, HostName: "windows"}}, nil
}

type lifecyclePermissions struct {
	rbacbiz.AssetPermissionRepo
	editable []uint
}

func (p lifecyclePermissions) GetUserAccessibleHostIDsWithPermission(_ context.Context, userID, permission uint) ([]uint, error) {
	if userID == 42 && permission == rbacbiz.PermissionEdit {
		return p.editable, nil
	}
	return nil, nil
}

func TestAgentSafeUpgradeReturnsPersistedBatchBeforeAnyRemoteWork(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &serviceUpgradeRepo{}
	// No SSH/WinRM dependencies: invoking preflight in the handler would fail.
	uc := assetbiz.NewAgentUseCase(nil, nil, &serviceUpgradeAgents{}, nil, nil, nil, "", conf.AgentConfig{}, conf.PrometheusConfig{})
	uc.SetUpgradeRepo(repo)
	permissions := rbacbiz.NewAssetPermissionUseCase(lifecyclePermissions{editable: []uint{11, 12}})
	service := NewAgentService(uc, permissions, &conf.Config{})
	reqCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/agents/safe-upgrade", strings.NewReader(`{"hostIds":[11,12],"requestId":"one-click"}`)).WithContext(reqCtx)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-OpsHub-Base-URL", "https://example.test")
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Set(rbacservice.UserIdKey, uint(42))
	c.Request = req
	service.SafeUpgrade(c)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d, body=%s", recorder.Code, recorder.Body.String())
	}
	var result struct {
		Data assetbiz.AgentUpgradeBatchVO `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	cancel()
	if result.Data.ID != 123 || result.Data.Pending != 2 || len(repo.items) != 2 || repo.items[0].ID == 0 {
		t.Fatalf("response did not identify persisted work: %+v", result.Data)
	}
	if _, _, err := repo.GetBatch(context.Background(), result.Data.ID, 42); err != nil {
		t.Fatalf("request cancellation lost persisted work: %v", err)
	}
}

func TestAgentDeployReturnsBeforeBackgroundRunnerFinishes(t *testing.T) {
	gin.SetMode(gin.TestMode)

	runnerCtxCh := make(chan context.Context, 1)
	releaseRunner := make(chan struct{})
	defer close(releaseRunner)

	service := &AgentService{
		cfg:                    &conf.Config{},
		assetPermissionUseCase: rbacbiz.NewAssetPermissionUseCase(lifecyclePermissions{editable: []uint{10, 11}}),
		deployRunner: func(ctx context.Context, hostIDs []uint, operatorID uint, baseURL string) ([]*assetbiz.AgentJobVO, error) {
			if len(hostIDs) != 2 || hostIDs[0] != 11 || hostIDs[1] != 10 {
				t.Errorf("hostIDs = %#v, want [11 10]", hostIDs)
			}
			runnerCtxCh <- ctx
			<-releaseRunner
			return nil, nil
		},
	}

	reqCtx, cancelReq := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodPost, "/api/v1/agents/deploy", strings.NewReader(`{"hostIds":[11,12,10]}`)).WithContext(reqCtx)
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Set(rbacservice.UserIdKey, uint(42))
	c.Request = req

	done := make(chan struct{})
	go func() {
		service.Deploy(c)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(200 * time.Millisecond):
		t.Fatal("Deploy handler blocked waiting for background runner")
	}

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "部署任务已提交") {
		t.Fatalf("body = %s, want submitted message", recorder.Body.String())
	}

	var runnerCtx context.Context
	select {
	case runnerCtx = <-runnerCtxCh:
	case <-time.After(time.Second):
		t.Fatal("background runner was not started")
	}

	cancelReq()
	select {
	case <-runnerCtx.Done():
		t.Fatal("background runner context was canceled with HTTP request context")
	case <-time.After(50 * time.Millisecond):
	}
}

func TestFilterAgentHostIDsRequiresRequestedHostsInPermissionScope(t *testing.T) {
	requested := []uint{7, 3, 9, 3}
	allowed := []uint{3, 8}
	got := filterAgentHostIDs(requested, allowed)
	if len(got) != 2 || got[0] != 3 || got[1] != 3 {
		t.Fatalf("filterAgentHostIDs() = %v, want [3 3]", got)
	}

	if got := filterAgentHostIDs(requested, []uint{}); len(got) != 0 {
		t.Fatalf("filterAgentHostIDs() with no edit permission = %v, want empty", got)
	}
}
