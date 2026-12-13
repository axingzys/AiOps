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

func TestHelmPlanWriteRequiresEncryptionKeyBeforeAnyClusterAccess(t *testing.T) {
	t.Setenv("OPSHUB_HELM_PLAN_KEY", "")
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("user_id", uint(19)); c.Next() })
	RegisterHelmPlanRoutes(router.Group(""), service.NewHelmPlanService(nil, &service.ClusterService{}), nil)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/clusters/7/helm/plans", strings.NewReader(`{"action":"install","namespace":"demo","releaseName":"app"}`))
	request.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(recorder, request)
	if recorder.Code != 503 || recorder.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("response=%d %s", recorder.Code, recorder.Body.String())
	}
}

func TestHelmPlanDoesNotReflectTemplateOrValuesErrors(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/error", func(c *gin.Context) { writeHelmPlanError(c, errors.New("privateValuesPassword=NEVER_RETURN")) })
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/error", nil))
	if recorder.Code != 422 || strings.Contains(recorder.Body.String(), "NEVER_RETURN") || strings.Contains(recorder.Body.String(), "privateValuesPassword") {
		t.Fatal("sensitive rendering error reflected")
	}
}

func TestHelmPlanUnauthenticatedRequestsDoNotAccessServices(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	RegisterHelmPlanRoutes(router.Group(""), nil, nil)
	for _, path := range []string{"/clusters/7/helm/plans", "/clusters/7/helm/operations"} {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{}`)))
		if recorder.Code != 401 {
			t.Fatalf("unauthenticated response %d", recorder.Code)
		}
	}
}
