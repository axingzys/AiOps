package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
)

type fileBackupAssetPermissionRepoStub struct {
	rbacbiz.AssetPermissionRepo
	allowed   bool
	hostID    uint
	operation uint
}

func (r *fileBackupAssetPermissionRepoStub) CheckHostOperationPermission(_ context.Context, _ uint, hostID uint, operation uint) (bool, error) {
	r.hostID = hostID
	r.operation = operation
	return r.allowed, nil
}

func TestRequireMonitorMenuPermissionRequiresEveryCode(t *testing.T) {
	gin.SetMode(gin.TestMode)
	called := false
	checker := func(_ context.Context, _ uint, code string) (bool, error) {
		return code != credentialBindPermission, nil
	}
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(rbacservice.UserIdKey, uint(9))
		c.Next()
	})
	router.GET("/", requireMonitorMenuPermission(checker, fileBackupMenuPermission, credentialBindPermission), func(c *gin.Context) {
		called = true
		c.Status(http.StatusNoContent)
	})

	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", response.Code)
	}
	if called {
		t.Fatal("protected handler ran without credential:bind")
	}
}

func TestRequireMonitorMenuPermissionAllowsAuthorizedUser(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(rbacservice.UserIdKey, uint(9))
		c.Next()
	})
	router.GET("/", requireMonitorMenuPermission(func(context.Context, uint, string) (bool, error) {
		return true, nil
	}, fileBackupMenuPermission, credentialBindPermission), func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})

	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d", response.Code)
	}
}

func TestEnsurePolicyHostPermissionRejectsDirectAndUnauthorizedHosts(t *testing.T) {
	gin.SetMode(gin.TestMode)

	directResponse := httptest.NewRecorder()
	directContext, _ := gin.CreateTestContext(directResponse)
	directContext.Request = httptest.NewRequest(http.MethodPost, "/", nil)
	directContext.Set(rbacservice.UserIdKey, uint(9))
	handler := &FileBackupHandler{assetPermissionRepo: &fileBackupAssetPermissionRepoStub{allowed: true}}
	if handler.ensurePolicyHostPermission(directContext, &model.FileBackupPolicy{
		SourceType: model.FileBackupSourceSSHHost,
	}, rbacbiz.PermissionFile) {
		t.Fatal("direct SSH source unexpectedly passed authorization")
	}
	if directResponse.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for direct source, got %d", directResponse.Code)
	}

	permissionRepo := &fileBackupAssetPermissionRepoStub{allowed: false}
	deniedResponse := httptest.NewRecorder()
	deniedContext, _ := gin.CreateTestContext(deniedResponse)
	deniedContext.Request = httptest.NewRequest(http.MethodPost, "/", nil)
	deniedContext.Set(rbacservice.UserIdKey, uint(9))
	handler = &FileBackupHandler{assetPermissionRepo: permissionRepo}
	if handler.ensurePolicyHostPermission(deniedContext, &model.FileBackupPolicy{
		SourceType: model.FileBackupSourceSSHHost,
		SourceConfig: model.FileBackupSourceConfig{
			AssetHostID: 42,
		},
	}, rbacbiz.PermissionFile) {
		t.Fatal("unauthorized asset host unexpectedly passed authorization")
	}
	if deniedResponse.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", deniedResponse.Code)
	}
	if permissionRepo.hostID != 42 || permissionRepo.operation != rbacbiz.PermissionFile {
		t.Fatalf("unexpected permission check: host=%d operation=%d", permissionRepo.hostID, permissionRepo.operation)
	}
}

func TestFileBackupAdminActionsDenyBeforeAccessingFiles(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := &FileBackupHandler{
		isAdmin: func(context.Context, uint) (bool, error) { return false, nil },
	}
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set(rbacservice.UserIdKey, uint(9)) })
	router.POST("/create", handler.CreatePolicy)
	router.POST("/test-source", handler.TestPolicySource)
	router.POST("/test-destination", handler.TestPolicyDestination)
	router.GET("/runs/:id/download", handler.DownloadRunArtifact)

	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/create"},
		{http.MethodPost, "/test-source"},
		{http.MethodPost, "/test-destination"},
		{http.MethodGet, "/runs/1/download"},
	} {
		response := httptest.NewRecorder()
		request := httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{"sourceType":"local_path","sourcePaths":["/tmp/fixture"]}`))
		request.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(response, request)
		if response.Code != http.StatusForbidden {
			t.Fatalf("%s %s: expected 403, got %d", tc.method, tc.path, response.Code)
		}
	}
}
