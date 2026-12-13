package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

func TestCustomResourceHandlerProtectsBodiesAndTargets(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("user_id", uint(77)); c.Next() })
	RegisterCustomResourceRoutes(router.Group(""), nil, nil)
	for _, item := range []struct{ method, path, body string }{
		{http.MethodGet, "/clusters/20/custom-resources/db?apiGroup=example.test&version=v1&resource=databases&namespace=team", ""},
		{http.MethodPost, "/clusters/20/custom-resources/db/dry-run", `{"target":{"clusterId":21,"name":"db"},"yaml":"password: private-body"}`},
		{http.MethodPut, "/clusters/20/custom-resources/db", `{"target":{"clusterId":20,"name":"different"},"yaml":"password: private-body"}`},
		{http.MethodPost, "/clusters/20/custom-resources/db/dry-run", `{"yaml":"private-body",oops}`},
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(item.method, item.path, strings.NewReader(item.body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, req)
		if w.Code != 400 || strings.Contains(w.Body.String(), "private-body") || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("unsafe response %d %s", w.Code, w.Body.String())
		}
	}
}

func TestCustomResourceHandlerSuppressesAdmissionSecretEcho(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	writeCustomResourceError(c, apierrors.NewBadRequest("webhook rejected password=private-value"))
	if w.Code != http.StatusBadRequest || strings.Contains(w.Body.String(), "private-value") {
		t.Fatal("arbitrary admission error body was returned")
	}
}
