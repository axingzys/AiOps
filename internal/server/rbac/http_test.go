// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy of
// this software and associated documentation files (the "Software"), to deal in
// the Software without restriction, including without limitation the rights to
// use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of
// the Software, and to permit persons to whom the Software is furnished to do so,
// subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS
// FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR
// COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER
// IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN
// CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.

package rbac

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
)

const rbacRouteTestJWTSecret = "rbac-route-test-secret"

type rbacRouteTestUserRepo struct {
	updateCalls          int
	assignRolesCalls     int
	assignPositionsCalls int
}

func (r *rbacRouteTestUserRepo) Create(context.Context, *rbacbiz.SysUser) error { return nil }

func (r *rbacRouteTestUserRepo) Update(_ context.Context, _ uint, _ rbacbiz.UserUpdate) error {
	r.updateCalls++
	return nil
}

func (r *rbacRouteTestUserRepo) Delete(context.Context, uint) error { return nil }

func (r *rbacRouteTestUserRepo) GetByID(context.Context, uint) (*rbacbiz.SysUser, error) {
	return &rbacbiz.SysUser{Username: "target"}, nil
}

func (r *rbacRouteTestUserRepo) GetByUsername(context.Context, string) (*rbacbiz.SysUser, error) {
	return &rbacbiz.SysUser{}, nil
}

func (r *rbacRouteTestUserRepo) List(context.Context, int, int, string, uint) ([]*rbacbiz.SysUser, int64, error) {
	return nil, 0, nil
}

func (r *rbacRouteTestUserRepo) AssignRoles(_ context.Context, _ uint, _ []uint) error {
	r.assignRolesCalls++
	return nil
}

func (r *rbacRouteTestUserRepo) AssignPositions(context.Context, uint, []uint) error {
	r.assignPositionsCalls++
	return nil
}
func (r *rbacRouteTestUserRepo) UpdateLastLogin(context.Context, uint) error         { return nil }
func (r *rbacRouteTestUserRepo) RevokeSessions(context.Context, uint) error          { return nil }
func (r *rbacRouteTestUserRepo) UpdatePassword(context.Context, uint, string, *string) error {
	return nil
}

type rbacRouteTestRoleRepo struct {
	assignMenusCalls int
	assignUsersCalls int
	removeUserCalls  int
}

type rbacRouteTestMenuRepo struct{ rbacbiz.MenuRepo }

func (rbacRouteTestMenuRepo) HasUserMenuCode(_ context.Context, userID uint, code string) (bool, error) {
	if userID == 5 && code == "database:instance:update" {
		return true, nil
	}
	if userID == 6 && code == "roles" {
		return true, nil
	}
	return false, nil
}

func (r *rbacRouteTestRoleRepo) Create(context.Context, *rbacbiz.SysRole) error       { return nil }
func (r *rbacRouteTestRoleRepo) Update(context.Context, *rbacbiz.SysRole, *int) error { return nil }
func (r *rbacRouteTestRoleRepo) Delete(context.Context, uint) error                   { return nil }

func (r *rbacRouteTestRoleRepo) GetByID(context.Context, uint) (*rbacbiz.SysRole, error) {
	return &rbacbiz.SysRole{}, nil
}

func (r *rbacRouteTestRoleRepo) List(context.Context, int, int, string) ([]*rbacbiz.SysRole, int64, error) {
	return nil, 0, nil
}

func (r *rbacRouteTestRoleRepo) GetAll(context.Context) ([]*rbacbiz.SysRole, error) {
	return nil, nil
}

func (r *rbacRouteTestRoleRepo) AssignMenus(_ context.Context, _ uint, _ []uint) error {
	r.assignMenusCalls++
	return nil
}

func (r *rbacRouteTestRoleRepo) GetUsers(_ context.Context, _ uint, _, _ int, _ string) ([]*rbacbiz.SysUser, int64, error) {
	return []*rbacbiz.SysUser{}, 0, nil
}

func (r *rbacRouteTestRoleRepo) AssignUsers(_ context.Context, _ uint, _ []uint) error {
	r.assignUsersCalls++
	return nil
}

func (r *rbacRouteTestRoleRepo) RemoveUser(_ context.Context, _, _ uint) error {
	r.removeUserCalls++
	return nil
}

func (r *rbacRouteTestRoleRepo) GetByUserID(_ context.Context, userID uint) ([]*rbacbiz.SysRole, error) {
	switch userID {
	case 1, 4:
		return []*rbacbiz.SysRole{{Code: "admin", Status: 1}}, nil
	case 3:
		return []*rbacbiz.SysRole{{Code: "admin", Status: 0}}, nil
	default:
		return []*rbacbiz.SysRole{{Code: "viewer", Status: 1}}, nil
	}
}

type rbacRouteTestResponse struct {
	Code int `json:"code"`
}

type rbacRouteTestPersonalPermRepo struct {
	createHostCalls int
	updateHostCalls int
	deleteHostCalls int
	saveMenuCalls   int
	copyCalls       int
}

func (r *rbacRouteTestPersonalPermRepo) GetOverview(_ context.Context, _ uint) (*rbacbiz.PersonalPermissionsOverview, error) {
	return &rbacbiz.PersonalPermissionsOverview{
		HostGrants: []rbacbiz.PersonalHostGrantVO{},
		MenuGrants: rbacbiz.PersonalMenuGrantsVO{MenuIDs: []uint{}, RoleMenuMap: map[uint][]string{}},
	}, nil
}

func (r *rbacRouteTestPersonalPermRepo) CreateHostGrant(_ context.Context, userID uint, req rbacbiz.PersonalHostGrantUpsert) (*rbacbiz.PersonalHostGrantVO, error) {
	r.createHostCalls++
	return &rbacbiz.PersonalHostGrantVO{ID: 1, UserID: userID, ScopeType: req.ScopeType, Permissions: req.Permissions}, nil
}

func (r *rbacRouteTestPersonalPermRepo) UpdateHostGrant(_ context.Context, userID, grantID uint, req rbacbiz.PersonalHostGrantUpsert) (*rbacbiz.PersonalHostGrantVO, error) {
	r.updateHostCalls++
	return &rbacbiz.PersonalHostGrantVO{ID: grantID, UserID: userID, ScopeType: req.ScopeType, Permissions: req.Permissions}, nil
}

func (r *rbacRouteTestPersonalPermRepo) DeleteHostGrant(context.Context, uint, uint) error {
	r.deleteHostCalls++
	return nil
}

func (r *rbacRouteTestPersonalPermRepo) SaveMenuGrants(context.Context, uint, rbacbiz.PersonalMenuGrantSave) error {
	r.saveMenuCalls++
	return nil
}

func (r *rbacRouteTestPersonalPermRepo) CopyActiveGrants(context.Context, uint, uint) error {
	r.copyCalls++
	return nil
}

func (r *rbacRouteTestPersonalPermRepo) GetActiveGrantCountsMap(context.Context, []uint) (map[uint]rbacbiz.PersonalGrantCounts, error) {
	return map[uint]rbacbiz.PersonalGrantCounts{}, nil
}

type rbacRouteTestFixture struct {
	router       *gin.Engine
	auth         *rbacservice.AuthService
	userRepo     *rbacRouteTestUserRepo
	roleRepo     *rbacRouteTestRoleRepo
	personalRepo *rbacRouteTestPersonalPermRepo
}

func newRBACRouteTestFixture(t *testing.T) *rbacRouteTestFixture {
	t.Helper()

	gin.SetMode(gin.TestMode)
	userRepo := &rbacRouteTestUserRepo{}
	roleRepo := &rbacRouteTestRoleRepo{}
	userUseCase := rbacbiz.NewUserUseCase(userRepo)
	roleUseCase := rbacbiz.NewRoleUseCase(roleRepo)
	authService := rbacservice.NewAuthService(rbacRouteTestJWTSecret, roleUseCase)
	authMiddleware := rbacservice.NewAuthMiddleware(authService)
	authMiddleware.SetActiveUserCheck(func(_ context.Context, userID uint) (bool, error) {
		return userID != 4, nil
	})
	authMiddleware.SetMenuUseCase(rbacbiz.NewMenuUseCase(rbacRouteTestMenuRepo{}))
	personalRepo := &rbacRouteTestPersonalPermRepo{}
	userService := rbacservice.NewUserService(userUseCase, authService)
	userService.SetPersonalPermissionRepo(personalRepo)
	server := NewHTTPServer(
		userService,
		rbacservice.NewRoleService(roleUseCase),
		nil,
		nil,
		nil,
		nil,
		nil,
		authMiddleware,
	)
	router := gin.New()
	server.RegisterRoutes(router)

	return &rbacRouteTestFixture{
		router:       router,
		auth:         authService,
		userRepo:     userRepo,
		roleRepo:     roleRepo,
		personalRepo: personalRepo,
	}
}

func TestRBACDisabledAccountRejectsPreviouslySignedToken(t *testing.T) {
	fixture := newRBACRouteTestFixture(t)
	response := performRBACRouteTestRequest(t, fixture.router, fixture.token(t, 4), http.MethodPut, "/api/v1/users/42", `{"username":"blocked"}`)
	if response.Code != http.StatusUnauthorized || fixture.userRepo.updateCalls != 0 {
		t.Fatalf("disabled account reached a privileged mutation: code=%d updates=%d", response.Code, fixture.userRepo.updateCalls)
	}
}

func TestRBACManagementReadsRequirePermissionAndPreserveScopedRoleSelector(t *testing.T) {
	fixture := newRBACRouteTestFixture(t)
	for _, path := range []string{
		"/api/v1/users", "/api/v1/users/42", "/api/v1/roles", "/api/v1/roles/all",
		"/api/v1/roles/42", "/api/v1/roles/42/users", "/api/v1/menus/tree", "/api/v1/asset-permissions",
		"/api/v1/asset-permissions/42", "/api/v1/asset-permissions/role/42",
	} {
		t.Run(path, func(t *testing.T) {
			response := performRBACRouteTestRequest(t, fixture.router, fixture.token(t, 2), http.MethodGet, path, "")
			if response.Code != http.StatusForbidden {
				t.Fatalf("unprivileged management read returned application code %d", response.Code)
			}
		})
	}

	for _, userID := range []uint{1, 5, 6} {
		response := performRBACRouteTestRequest(t, fixture.router, fixture.token(t, userID), http.MethodGet, "/api/v1/roles/all", "")
		if response.Code != 0 {
			t.Fatalf("authorized role selector user %d returned application code %d", userID, response.Code)
		}
	}
	for _, path := range []string{"/api/v1/roles/42/users", "/api/v1/users"} {
		response := performRBACRouteTestRequest(t, fixture.router, fixture.token(t, 6), http.MethodGet, path, "")
		if response.Code != 0 {
			t.Fatalf("roles menu user reading %s returned application code %d", path, response.Code)
		}
	}
}

func (f *rbacRouteTestFixture) token(t *testing.T, userID uint) string {
	t.Helper()
	token, err := f.auth.GenerateToken(userID, "route-test-user")
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}
	return token
}

func performRBACRouteTestRequest(t *testing.T, router http.Handler, token, method, path, body string) rbacRouteTestResponse {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("%s %s returned HTTP %d: %s", method, path, recorder.Code, recorder.Body.String())
	}
	var payload rbacRouteTestResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode %s %s response %q: %v", method, path, recorder.Body.String(), err)
	}
	return payload
}

func TestRBACMutationRoutesRejectNonAdminUsers(t *testing.T) {
	fixture := newRBACRouteTestFixture(t)
	token := fixture.token(t, 2)
	tests := []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/v1/users"},
		{http.MethodPut, "/api/v1/users/42"},
		{http.MethodDelete, "/api/v1/users/42"},
		{http.MethodPost, "/api/v1/users/42/roles"},
		{http.MethodPost, "/api/v1/users/42/positions"},
		{http.MethodPost, "/api/v1/users/batch/department"},
		{http.MethodPost, "/api/v1/users/batch/roles"},
		{http.MethodPost, "/api/v1/users/batch/status"},
		{http.MethodPut, "/api/v1/users/42/reset-password"},
		{http.MethodPost, "/api/v1/users/42/unlock"},
		{http.MethodPost, "/api/v1/roles"},
		{http.MethodPut, "/api/v1/roles/42"},
		{http.MethodDelete, "/api/v1/roles/42"},
		{http.MethodPost, "/api/v1/roles/42/menus"},
		{http.MethodPost, "/api/v1/roles/42/users"},
		{http.MethodDelete, "/api/v1/roles/42/users/7"},
		{http.MethodPost, "/api/v1/departments"},
		{http.MethodPut, "/api/v1/departments/42"},
		{http.MethodDelete, "/api/v1/departments/42"},
		{http.MethodPost, "/api/v1/menus"},
		{http.MethodPut, "/api/v1/menus/42"},
		{http.MethodDelete, "/api/v1/menus/42"},
		{http.MethodPost, "/api/v1/positions"},
		{http.MethodPut, "/api/v1/positions/42"},
		{http.MethodDelete, "/api/v1/positions/42"},
		{http.MethodPost, "/api/v1/positions/42/users"},
		{http.MethodDelete, "/api/v1/positions/42/users/7"},
		{http.MethodPost, "/api/v1/asset-permissions"},
		{http.MethodPut, "/api/v1/asset-permissions/42"},
		{http.MethodDelete, "/api/v1/asset-permissions/42"},
		{http.MethodDelete, "/api/v1/asset-permissions"},
	}

	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			response := performRBACRouteTestRequest(t, fixture.router, token, tt.method, tt.path, `{}`)
			if response.Code != http.StatusForbidden {
				t.Fatalf("expected application code %d, got %d", http.StatusForbidden, response.Code)
			}
		})
	}

	if fixture.userRepo.updateCalls != 0 || fixture.userRepo.assignRolesCalls != 0 || fixture.roleRepo.assignMenusCalls != 0 || fixture.roleRepo.assignUsersCalls != 0 || fixture.roleRepo.removeUserCalls != 0 {
		t.Fatalf(
			"non-admin request reached mutation handlers: update=%d assignRoles=%d assignMenus=%d assignUsers=%d removeUser=%d",
			fixture.userRepo.updateCalls,
			fixture.userRepo.assignRolesCalls,
			fixture.roleRepo.assignMenusCalls,
			fixture.roleRepo.assignUsersCalls,
			fixture.roleRepo.removeUserCalls,
		)
	}
}

func TestRBACMutationRoutesRejectDisabledAdminRole(t *testing.T) {
	fixture := newRBACRouteTestFixture(t)
	response := performRBACRouteTestRequest(
		t,
		fixture.router,
		fixture.token(t, 3),
		http.MethodPut,
		"/api/v1/users/42",
		`{"username":"blocked"}`,
	)
	if response.Code != http.StatusForbidden {
		t.Fatalf("expected application code %d, got %d", http.StatusForbidden, response.Code)
	}
	if fixture.userRepo.updateCalls != 0 {
		t.Fatalf("disabled admin role reached UpdateUser handler %d times", fixture.userRepo.updateCalls)
	}
}

func TestRBACMutationRoutesAllowActiveAdminRole(t *testing.T) {
	fixture := newRBACRouteTestFixture(t)
	token := fixture.token(t, 1)
	tests := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"UpdateUser", http.MethodPut, "/api/v1/users/42", `{"username":"updated"}`},
		{"AssignUserRoles", http.MethodPost, "/api/v1/users/42/roles", `{"roleIds":[5]}`},
		{"AssignRoleMenus", http.MethodPost, "/api/v1/roles/42/menus", `{"menuIds":[9]}`},
		{"AssignRoleUsers", http.MethodPost, "/api/v1/roles/42/users", `{"userIds":[7,8]}`},
		{"RemoveRoleUser", http.MethodDelete, "/api/v1/roles/42/users/7", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			response := performRBACRouteTestRequest(t, fixture.router, token, tt.method, tt.path, tt.body)
			if response.Code != 0 {
				t.Fatalf("expected success application code, got %d", response.Code)
			}
		})
	}

	if fixture.userRepo.updateCalls != 1 {
		t.Fatalf("expected UpdateUser once, got %d", fixture.userRepo.updateCalls)
	}
	if fixture.userRepo.assignRolesCalls != 1 {
		t.Fatalf("expected AssignUserRoles once, got %d", fixture.userRepo.assignRolesCalls)
	}
	if fixture.roleRepo.assignMenusCalls != 1 {
		t.Fatalf("expected AssignRoleMenus once, got %d", fixture.roleRepo.assignMenusCalls)
	}
	if fixture.roleRepo.assignUsersCalls != 1 {
		t.Fatalf("expected AssignRoleUsers once, got %d", fixture.roleRepo.assignUsersCalls)
	}
	if fixture.roleRepo.removeUserCalls != 1 {
		t.Fatalf("expected RemoveRoleUser once, got %d", fixture.roleRepo.removeUserCalls)
	}
}

func TestRBACUserGovernanceBatchAndSelfGuardRoutes(t *testing.T) {
	fixture := newRBACRouteTestFixture(t)
	token := fixture.token(t, 1)

	// Self-disable must be rejected
	selfDisable := performRBACRouteTestRequest(t, fixture.router, token, http.MethodPost, "/api/v1/users/batch/status", `{"userIds":[1,42],"status":0}`)
	if selfDisable.Code != http.StatusBadRequest {
		t.Fatalf("expected self-disable batch to return 400, got %d", selfDisable.Code)
	}

	// Self-delete must be rejected
	selfDelete := performRBACRouteTestRequest(t, fixture.router, token, http.MethodDelete, "/api/v1/users/1", "")
	if selfDelete.Code != http.StatusBadRequest {
		t.Fatalf("expected self-delete to return 400, got %d", selfDelete.Code)
	}

	// Batch department assignment succeeds for active admin
	batchDept := performRBACRouteTestRequest(t, fixture.router, token, http.MethodPost, "/api/v1/users/batch/department", `{"userIds":[7,8],"departmentId":3}`)
	if batchDept.Code != 0 {
		t.Fatalf("expected batch department assignment success, got %d", batchDept.Code)
	}

	// Batch role append merges existing roles
	batchRoles := performRBACRouteTestRequest(t, fixture.router, token, http.MethodPost, "/api/v1/users/batch/roles", `{"userIds":[7,8],"roleIds":[5],"mode":"append"}`)
	if batchRoles.Code != 0 {
		t.Fatalf("expected batch role append success, got %d", batchRoles.Code)
	}

	// Batch status disable on other users succeeds
	batchStatus := performRBACRouteTestRequest(t, fixture.router, token, http.MethodPost, "/api/v1/users/batch/status", `{"userIds":[7,8],"status":0}`)
	if batchStatus.Code != 0 {
		t.Fatalf("expected batch status update success, got %d", batchStatus.Code)
	}
}

func TestRBACPersonalPermissionRoutesRequireManageActionAndSupportCloneCopy(t *testing.T) {
	fixture := newRBACRouteTestFixture(t)
	unprivileged := fixture.token(t, 2)
	admin := fixture.token(t, 1)

	// Unprivileged user cannot read or mutate personal permissions
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/api/v1/users/42/personal-permissions", ""},
		{http.MethodGet, "/api/v1/users/host-candidates", ""},
		{http.MethodPost, "/api/v1/users/42/personal-permissions/hosts", `{"scopeType":"hosts","hostIds":[11],"permissions":9}`},
		{http.MethodPut, "/api/v1/users/42/personal-permissions/hosts/1", `{"scopeType":"hosts","hostIds":[11],"permissions":9}`},
		{http.MethodDelete, "/api/v1/users/42/personal-permissions/hosts/1", ""},
		{http.MethodPut, "/api/v1/users/42/personal-permissions/menus", `{"menuIds":[10,12]}`},
	} {
		resp := performRBACRouteTestRequest(t, fixture.router, unprivileged, tc.method, tc.path, tc.body)
		if resp.Code != http.StatusForbidden {
			t.Fatalf("%s %s expected 403 for unprivileged user, got %d", tc.method, tc.path, resp.Code)
		}
	}

	// Admin succeeds on personal host & menu grant mutations and clone copy
	if resp := performRBACRouteTestRequest(t, fixture.router, admin, http.MethodPost, "/api/v1/users/42/personal-permissions/hosts", `{"scopeType":"hosts","hostIds":[11],"permissions":9}`); resp.Code != 0 {
		t.Fatalf("expected CreateHostGrant success, got %d", resp.Code)
	}
	if resp := performRBACRouteTestRequest(t, fixture.router, admin, http.MethodPut, "/api/v1/users/42/personal-permissions/hosts/1", `{"scopeType":"hosts","hostIds":[11],"permissions":25}`); resp.Code != 0 {
		t.Fatalf("expected UpdateHostGrant success, got %d", resp.Code)
	}
	if resp := performRBACRouteTestRequest(t, fixture.router, admin, http.MethodPut, "/api/v1/users/42/personal-permissions/menus", `{"menuIds":[10,12]}`); resp.Code != 0 {
		t.Fatalf("expected SaveMenuGrants success, got %d", resp.Code)
	}
	if resp := performRBACRouteTestRequest(t, fixture.router, admin, http.MethodDelete, "/api/v1/users/42/personal-permissions/hosts/1", ""); resp.Code != 0 {
		t.Fatalf("expected DeleteHostGrant success, got %d", resp.Code)
	}
	if resp := performRBACRouteTestRequest(t, fixture.router, admin, http.MethodPost, "/api/v1/users", `{"username":"cloned_dev","password":"Password123!","copyPersonalPermissionsFromUserId":42}`); resp.Code != 0 {
		t.Fatalf("expected CreateUser with clone copy success, got %d", resp.Code)
	}

	if fixture.personalRepo.createHostCalls != 1 || fixture.personalRepo.updateHostCalls != 1 || fixture.personalRepo.deleteHostCalls != 1 || fixture.personalRepo.saveMenuCalls != 1 {
		t.Fatalf("unexpected personal repo call counts: %+v", fixture.personalRepo)
	}
}
