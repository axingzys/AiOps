package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestPluginSourceManagementDisabledByDefault(t *testing.T) {
	t.Setenv("OPSHUB_PLUGIN_SOURCE_MANAGEMENT_ENABLED", "")
	service := &UploadServer{}
	r := gin.New()
	r.POST("/upload", service.UploadPlugin)
	r.DELETE("/plugins/:name", service.UninstallPlugin)
	for _, request := range []*http.Request{
		httptest.NewRequest(http.MethodPost, "/upload", nil),
		httptest.NewRequest(http.MethodDelete, "/plugins/demo", nil),
	} {
		response := httptest.NewRecorder()
		r.ServeHTTP(response, request)
		if response.Code != http.StatusForbidden {
			t.Fatalf("%s %s returned %d", request.Method, request.URL.Path, response.Code)
		}
	}
}
