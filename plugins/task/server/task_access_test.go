package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
)

func TestTaskExecuteRequiresActionAndEveryHostBeforeJobCreation(t *testing.T) {
	for _, test := range []struct {
		name   string
		action bool
		calls  []uint
	}{
		{name: "missing action"},
		{name: "one host outside scope", action: true, calls: []uint{11, 12}},
	} {
		t.Run(test.name, func(t *testing.T) {
			repo := &fileDistributionPermissionRepoStub{allowed: map[uint]bool{11: true}}
			// A nil database proves rejection occurs before any task record is written.
			router := gin.New()
			group := router.Group("/", func(c *gin.Context) { c.Set(rbacservice.UserIdKey, uint(7)) })
			registerTaskRoutes(group, &Handler{assetPermissionRepo: repo}, func(_ context.Context, user uint, code string) (bool, error) {
				return test.action && user == 7 && code == ExecutePermission, nil
			})
			req := httptest.NewRequest(http.MethodPost, "/task/execute", strings.NewReader(`{"hostIds":[11,12],"scriptType":"Shell","content":"fixture"}`))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"code":403`) {
				t.Fatalf("response=%d %s, want business denial", rec.Code, rec.Body.String())
			}
			if !reflect.DeepEqual(repo.calls, test.calls) {
				t.Fatalf("host checks=%v, want %v", repo.calls, test.calls)
			}
			for _, op := range repo.ops {
				if op != rbacbiz.PermissionTerminal {
					t.Fatalf("operation=%d, want terminal", op)
				}
			}
		})
	}
}

func TestTaskOnlineHistoryDeleteRoutesAreAbsent(t *testing.T) {
	router := gin.New()
	registerTaskRoutes(router.Group("/"), &Handler{}, func(context.Context, uint, string) (bool, error) { return true, nil })
	for _, req := range []*http.Request{
		httptest.NewRequest(http.MethodDelete, "/task/execution-history/1", nil),
		httptest.NewRequest(http.MethodPost, "/task/execution-history/batch-delete", nil),
		httptest.NewRequest(http.MethodDelete, "/task/jobs/1", nil),
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s %s status=%d, want 404", req.Method, req.URL.Path, rec.Code)
		}
	}
}
