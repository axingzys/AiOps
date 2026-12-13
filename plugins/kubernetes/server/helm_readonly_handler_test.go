package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestHelmReadonlyUsesFreshUserClientAndNamespaceScope(t *testing.T) {
	gin.SetMode(gin.TestMode)
	client := fake.NewSimpleClientset()
	resolved := 0
	handler := &HelmReadonlyHandler{service: service.NewHelmReadonlyService(), resolveClient: func(_ context.Context, clusterID, userID uint) (kubernetes.Interface, error) {
		resolved++
		if clusterID != 7 || userID != 19 {
			t.Fatalf("resolved cluster=%d user=%d", clusterID, userID)
		}
		return client, nil
	}}
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("user_id", uint(19)); c.Next() })
	router.GET("/clusters/:id/helm/releases", handler.List)
	for i := 0; i < 2; i++ {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/clusters/7/helm/releases?namespace=apps", nil))
		if recorder.Code != 200 || recorder.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("response=%d %s", recorder.Code, recorder.Body.String())
		}
	}
	if resolved != 2 {
		t.Fatalf("resolved %d times", resolved)
	}
	for _, action := range client.Actions() {
		if action.GetVerb() != "list" || action.GetNamespace() != "apps" {
			t.Fatalf("unexpected action: %#v", action)
		}
	}
}

func TestHelmReadonlyUnauthorizedDoesNotResolveClient(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := &HelmReadonlyHandler{resolveClient: func(context.Context, uint, uint) (kubernetes.Interface, error) {
		t.Fatal("resolved client without user")
		return nil, nil
	}}
	router := gin.New()
	router.GET("/clusters/:id/helm/releases", handler.List)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/clusters/7/helm/releases", nil))
	if recorder.Code != 401 {
		t.Fatalf("HTTP %d", recorder.Code)
	}
}

func TestHelmReadonlyForbiddenDoesNotReflectStorageErrorContent(t *testing.T) {
	gin.SetMode(gin.TestMode)
	client := fake.NewSimpleClientset()
	client.PrependReactor("list", "secrets", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "secrets"}, "CREDENTIAL", errors.New("RAW_SECRET_BODY"))
	})
	handler := &HelmReadonlyHandler{service: service.NewHelmReadonlyService(), resolveClient: func(context.Context, uint, uint) (kubernetes.Interface, error) { return client, nil }}
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("user_id", uint(19)); c.Next() })
	router.GET("/clusters/:id/helm/releases", handler.List)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/clusters/7/helm/releases", nil))
	if recorder.Code != 403 || strings.Contains(recorder.Body.String(), "CREDENTIAL") || strings.Contains(recorder.Body.String(), "RAW_SECRET_BODY") {
		t.Fatalf("response %d %s", recorder.Code, recorder.Body.String())
	}
}
