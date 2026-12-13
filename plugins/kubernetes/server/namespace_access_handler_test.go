package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

func TestNamespaceAccessRoutesRequireActivePlatformAdmin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	base := "/clusters/20/namespace-access"
	id := "5f075026-cc92-4a31-931b-658eb0810caf"
	for _, tc := range []struct{ method, path, body string }{
		{"GET", base, ""}, {"GET", base + "/options", ""}, {"GET", base + "/" + id, ""}, {"GET", base + "/" + id + "/download", ""}, {"GET", base + "/" + id + "/audits", ""},
		{"POST", base, `{}`}, {"POST", base + "/" + id + "/update", `{}`}, {"POST", base + "/" + id + "/retry", `{}`}, {"POST", base + "/" + id + "/revoke", `{}`},
		{"DELETE", base + "/" + id, ""},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			db, mock := governanceHandlerDB(t)
			expectGovernanceHandlerPrincipal(mock)
			router := gin.New()
			router.Use(func(c *gin.Context) { c.Set("user_id", uint(77)) })
			RegisterNamespaceAccessRoutes(router.Group(""), service.NewNamespaceAccessService(db, nil, nil))
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if w.Code != http.StatusForbidden {
				t.Fatalf("nonadmin reached grant store: status %d", w.Code)
			}
			if w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("sensitive endpoint allows caching")
			}
		})
	}
}

func TestNamespaceAccessRouteRejectsUnauthenticatedAndNeverEchoesSecrets(t *testing.T) {
	router := gin.New()
	RegisterNamespaceAccessRoutes(router.Group(""), service.NewNamespaceAccessService(nil, nil, nil))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", "/clusters/20/namespace-access", nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatal("anonymous request accepted")
	}
	w = httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	writeNamespaceAccessError(c, errors.New("PRIVATE KEY material from upstream"))
	if strings.Contains(w.Body.String(), "PRIVATE KEY") {
		t.Fatal("raw secret-bearing error escaped")
	}
}
