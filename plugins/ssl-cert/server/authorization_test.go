package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestCertificateRoutesDenyBeforeCallingServices(t *testing.T) {
	router := gin.New()
	RegisterRoutes(router.Group("/ssl-cert"), nil, nil, nil, nil, nil)
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/certificates"},
		{http.MethodGet, "/certificates/1/download"},
		{http.MethodGet, "/dns-providers/1/detail"},
		{http.MethodPost, "/deploy-configs/1/deploy"},
		{http.MethodGet, "/tasks"},
	} {
		t.Run(route.method+route.path, func(t *testing.T) {
			out := httptest.NewRecorder()
			router.ServeHTTP(out, httptest.NewRequest(route.method, "/ssl-cert"+route.path, nil))
			if out.Code != http.StatusForbidden {
				t.Fatalf("expected denial, got HTTP %d", out.Code)
			}
		})
	}
}
