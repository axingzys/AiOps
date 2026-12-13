package audit

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	auditservice "github.com/ydcloud-dy/opshub/internal/service/audit"
	"github.com/ydcloud-dy/opshub/pkg/response"
)

type auditPermissions struct{}

func (auditPermissions) RequireMenuPermission(code string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !strings.HasPrefix(c.Request.URL.Path, "/api/v1/audit/"+code) {
			c.AbortWithStatus(http.StatusInternalServerError)
			return
		}
		response.ErrorCode(c, http.StatusForbidden, "权限不足")
		c.Abort()
	}
}

func TestPlatformAuditRegistersOnlyGuardedReadEndpoints(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	server := NewHTTPService(&auditservice.OperationLogService{}, &auditservice.LoginLogService{}, &auditservice.DataLogService{})
	server.RegisterRoutes(router.Group("/api/v1"), auditPermissions{})
	for _, category := range []string{"operation-logs", "login-logs", "data-logs"} {
		base := "/api/v1/audit/" + category
		for _, path := range []string{base, base + "/42"} {
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
			var result response.Response
			if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil || recorder.Code != http.StatusOK || result.Code != http.StatusForbidden {
				t.Errorf("unprivileged GET %s returned HTTP %d, body %s", path, recorder.Code, recorder.Body)
			}
		}
		for _, req := range []*http.Request{
			httptest.NewRequest(http.MethodDelete, base+"/42", nil),
			httptest.NewRequest(http.MethodPost, base+"/batch-delete", nil),
		} {
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, req)
			if recorder.Code != http.StatusNotFound {
				t.Errorf("%s %s returned HTTP %d, want not found", req.Method, req.URL.Path, recorder.Code)
			}
		}
	}
}
