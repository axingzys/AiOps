package system

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	systemservice "github.com/ydcloud-dy/opshub/internal/service/system"
	"github.com/ydcloud-dy/opshub/pkg/response"
)

type deniedSystemConfigPermission struct{}

func (deniedSystemConfigPermission) RequireMenuPermission(code string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if code != "system-config" {
			c.AbortWithStatus(http.StatusInternalServerError)
			return
		}
		response.ErrorCode(c, http.StatusForbidden, "权限不足")
		c.Abort()
	}
}

func (deniedSystemConfigPermission) RequireAdmin() gin.HandlerFunc {
	return func(c *gin.Context) {
		panic("an unprivileged request reached the LDAP admin check")
	}
}

func TestSystemConfigRoutesDenyUnprivilegedRequests(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	reached := func(c *gin.Context) { t.Fatalf("unprivileged request reached %s", c.FullPath()) }
	server := &HTTPServer{
		configService:          &systemservice.ConfigService{},
		authMiddleware:         deniedSystemConfigPermission{},
		storageUsage:           reached,
		auditPreview:           reached,
		databaseHistory:        reached,
		databaseHistoryPreview: reached,
		historicalLogPreview:   reached,
	}
	server.RegisterRoutes(router.Group("/api/v1"), router.Group("/api/v1/public"))
	var verified int
	for _, route := range router.Routes() {
		if !strings.HasPrefix(route.Path, "/api/v1/system/config") {
			continue
		}
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(route.Method, route.Path, nil))
		var result response.Response
		if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil || recorder.Code != http.StatusOK || result.Code != http.StatusForbidden {
			t.Errorf("%s %s returned HTTP %d, body %s", route.Method, route.Path, recorder.Code, recorder.Body)
		}
		verified++
	}
	if verified != 26 {
		t.Fatalf("checked %d configuration routes, want 26", verified)
	}
}
