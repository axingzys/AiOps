package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

func TestApplicationHandlerRejectsExternalURLsAndOversizedWindow(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("user_id", uint(77)); c.Next() })
	RegisterApplicationRoutes(router.Group(""), service.NewApplicationService(nil, nil, nil, nil))
	for _, item := range []struct{ method, path, body string }{
		{http.MethodPost, "/applications", `{"name":"app","externalURL":"https://private-canary.test"}`},
		{http.MethodPost, "/applications/x/bindings/preview", `{"kind":"external","externalRef":{"kind":"host","id":7},"url":"https://private-canary.test"}`},
		{http.MethodPost, "/applications/x/notes", `{"category":"fact","text":"private-canary","extra":true}`},
		{http.MethodGet, "/applications/x/timeline?from=2026-10-01T00:00:00Z&to=2026-10-03T00:00:00Z", ""},
	} {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(item.method, item.path, strings.NewReader(item.body))
		request.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(recorder, request)
		if recorder.Code != 422 || recorder.Header().Get("Cache-Control") != "no-store" || strings.Contains(recorder.Body.String(), "private-canary") {
			t.Fatalf("unexpected response %d %s", recorder.Code, recorder.Body.String())
		}
	}
}
func TestApplicationProviderUnavailableIsExplicit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	RegisterApplicationRoutesWithProvider(router.Group(""), func() *service.ApplicationService { return nil })
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/applications", nil))
	if response.Code != 503 {
		t.Fatal("disabled runtime not unavailable")
	}
}
