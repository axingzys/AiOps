package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestStorageWorkbenchV2RoutesAreCanonicalAndReadOnly(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	RegisterRoutes(engine.Group("/api/v1/plugins"), nil)

	want := map[string]bool{
		"/api/v1/plugins/kubernetes/clusters/:id/storage/volumes":  false,
		"/api/v1/plugins/kubernetes/clusters/:id/storage/policies": false,
	}
	for _, route := range engine.Routes() {
		if !strings.HasPrefix(route.Path, "/api/v1/plugins/kubernetes/clusters/:id/storage/") {
			continue
		}
		if strings.Contains(route.Path, "/storage/v3/") {
			continue // v3 has an explicitly separate contract and route tests.
		}
		seen, expected := want[route.Path]
		if !expected {
			t.Fatalf("unexpected v2 storage workbench route: %s %s", route.Method, route.Path)
		}
		if seen {
			t.Fatalf("duplicate v2 storage workbench route: %s", route.Path)
		}
		if route.Method != http.MethodGet {
			t.Fatalf("v2 storage workbench must be read-only, got %s %s", route.Method, route.Path)
		}
		want[route.Path] = true
	}

	for path, seen := range want {
		if !seen {
			t.Fatalf("missing v2 storage workbench route: GET %s", path)
		}
	}
}
