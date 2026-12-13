package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

func TestResourceOperationRoutesDoNotExposeOtherActors(t *testing.T) {
	gin.SetMode(gin.TestMode)
	id := "626a7c7e-eed6-41d9-baa5-bcde4483a7b6"
	for _, endpoint := range []struct{ method, suffix string }{{http.MethodGet, ""}, {http.MethodGet, "/events"}, {http.MethodPost, "/cancel"}} {
		t.Run(endpoint.suffix, func(t *testing.T) {
			db, mock := governanceHandlerDB(t)
			router := gin.New()
			router.Use(func(c *gin.Context) { c.Set("user_id", uint(77)); c.Next() })
			RegisterResourceOperationRoutes(router.Group(""), service.NewResourceOperationService(db, nil))
			mock.ExpectQuery("SELECT .* FROM `k8s_resource_operations` WHERE id = \\? AND actor_id = \\?").WithArgs(id, uint(77), 1).WillReturnRows(sqlmock.NewRows([]string{"id"}))
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(endpoint.method, "/resource-operations/"+id+endpoint.suffix, nil))
			if w.Code != http.StatusNotFound {
				t.Fatalf("actor-isolated task endpoint returned %d: %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestResourceOperationRoutesValidateBeforeDatabase(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, _ := governanceHandlerDB(t)
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("user_id", uint(77)); c.Next() })
	ops := service.NewResourceOperationService(db, nil)
	RegisterResourceOperationRoutes(router.Group(""), ops)
	RegisterInspectionBatchRoutes(router.Group(""), ops, service.NewInspectionService(db, nil))
	for _, test := range []struct {
		method, path, body string
		status             int
	}{
		{http.MethodGet, "/resource-operations/not-a-uuid", "", 400},
		{http.MethodGet, "/resource-operations?limit=1000", "", 400},
		{http.MethodGet, "/resource-operations/626a7c7e-eed6-41d9-baa5-bcde4483a7b6/events?after=-1", "", 400},
		{http.MethodPost, "/inspection-batches", `{"clusterIds":[20,20],"idempotencyKey":"one"}`, 400},
		{http.MethodPost, "/inspection-batches", `{"clusterIds":[]}`, 400},
		{http.MethodPost, "/resource-operations", `{"kind":"arbitrary.write","payload":{"token":"secret"}}`, 404},
	} {
		w := httptest.NewRecorder()
		request := httptest.NewRequest(test.method, test.path, strings.NewReader(test.body))
		request.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, request)
		if w.Code != test.status {
			t.Fatalf("%s got %d: %s", test.path, w.Code, w.Body.String())
		}
	}
}
