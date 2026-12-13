package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestRetiredCapabilityRoutesAreUnavailable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	RegisterRoutes(engine.Group("/api/v1/plugins"), nil)

	paths := []string{
		"/capability-center/meta",
		"/capability-center/legacy-entry-hits",
		"/capability-catalog/packages",
		"/capability-catalog/repositories",
		"/clusters/20/capabilities",
		"/clusters/20/capabilities/logging",
		"/clusters/20/installations",
		"/clusters/20/installation-preflights",
		"/clusters/20/operations",
		"/clusters/20/integrations",
		"/clusters/20/integration-tests",
		"/clusters/20/components/logging/actions/observe",
		"/clusters/20/secret-reference-options",
		"/clusters/20/addons",
		"/clusters/20/addons/logging/status",
	}
	for _, path := range paths {
		for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
			t.Run(method+path, func(t *testing.T) {
				recorder := httptest.NewRecorder()
				engine.ServeHTTP(recorder, httptest.NewRequest(method, "/api/v1/plugins/kubernetes"+path, nil))
				if recorder.Code != http.StatusNotFound {
					t.Fatalf("status = %d, want 404: %s", recorder.Code, recorder.Body.String())
				}
			})
		}
	}
}
