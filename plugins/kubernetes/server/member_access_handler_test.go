package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

func TestMemberAccessRoutesRequireActivePlatformAdmin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct{ method, path string }{
		{"GET", "/clusters/4/members"},
		{"GET", "/clusters/4/platform-role-templates"}, {"POST", "/clusters/4/platform-role-templates"},
		{"DELETE", "/clusters/4/platform-role-templates/8"}, {"GET", "/members/platform-roles"}, {"GET", "/members/users"}, {"GET", "/members/roles"}, {"POST", "/members/grants"}, {"DELETE", "/members/grants/2?clusterId=4"}, {"GET", "/members/grants/2/migration-preview?clusterId=4"},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			db, mock := governanceHandlerDB(t)
			expectGovernanceHandlerPrincipal(mock)
			router := gin.New()
			router.Use(func(c *gin.Context) { c.Set("user_id", uint(77)) })
			RegisterMemberAccessRoutes(router.Group(""), db, service.NewClusterService(db))
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{}`)))
			if w.Code != http.StatusForbidden {
				t.Fatalf("non-admin reached member data: %d %s", w.Code, w.Body.String())
			}
			if w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("member response can be cached")
			}
		})
	}
}

func TestMemberAccessRoutesRejectDisabledAndAnonymousUsers(t *testing.T) {
	db, mock := governanceHandlerDB(t)
	mock.ExpectQuery("SELECT count.*FROM `sys_user`.*status = 1 AND deleted_at IS NULL").WithArgs(uint(77)).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("user_id", uint(77)) })
	RegisterMemberAccessRoutes(router.Group(""), db, service.NewClusterService(db))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", "/members/roles", nil))
	if w.Code != 403 {
		t.Fatal("disabled user reached templates")
	}
	router = gin.New()
	RegisterMemberAccessRoutes(router.Group(""), nil, nil)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", "/members/roles", nil))
	if w.Code != 401 {
		t.Fatal("anonymous request accepted")
	}
}

func TestMemberAccessErrorsDoNotEchoClusterCredentials(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	writeMemberAccessError(c, errors.New("upstream PRIVATE KEY"))
	if w.Code != 503 || strings.Contains(w.Body.String(), "PRIVATE KEY") {
		t.Fatal("unsafe upstream error exposed")
	}
}
