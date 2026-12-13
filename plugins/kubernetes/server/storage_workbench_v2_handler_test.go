package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestParseStorageWorkbenchV2VolumeQuery(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/?q=+data+&namespace=prod&status=Pending&attention=true&storageClass=fast&page=2&pageSize=50", nil)

	query, ok := parseStorageWorkbenchV2VolumeQuery(ctx)
	if !ok {
		t.Fatalf("expected valid query, response=%s", recorder.Body.String())
	}
	if query.Q != "data" || query.Namespace != "prod" || query.Status != "Pending" || query.StorageClass != "fast" {
		t.Fatalf("unexpected normalized filters: %+v", query)
	}
	if query.Attention == nil || !*query.Attention || query.Page != 2 || query.PageSize != 50 {
		t.Fatalf("unexpected paging/attention query: %+v", query)
	}
}

func TestStorageWorkbenchV2QueryRejectsClientRiskPolicy(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tests := []string{
		"/?warningUsagePercent=70",
		"/?criticalUsagePercent=95",
		"/?attention=maybe",
		"/?pageSize=zero",
		"/?usage=anything",
	}
	for _, target := range tests {
		t.Run(target, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = httptest.NewRequest(http.MethodGet, target, nil)

			if _, ok := parseStorageWorkbenchV2VolumeQuery(ctx); ok {
				t.Fatal("expected invalid query to be rejected")
			}
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("expected HTTP 400, got %d", recorder.Code)
			}
		})
	}
}

func TestStoragePVCUsageCacheKeyIsScopedByUser(t *testing.T) {
	candidate := prometheusServiceCandidate{Namespace: "monitoring", Service: "prometheus", Port: 9090}
	targets := []storagePVCMetricTarget{{Namespace: "prod", Name: "data"}}
	first := storagePVCUsageCacheKey(7, 101, candidate, targets)
	second := storagePVCUsageCacheKey(7, 202, candidate, targets)
	if first == second {
		t.Fatalf("user-scoped metric caches must not share a key: %q", first)
	}
}
