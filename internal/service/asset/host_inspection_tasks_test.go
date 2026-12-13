package asset

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/gin-gonic/gin"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	"github.com/ydcloud-dy/opshub/internal/conf"
	rbacService "github.com/ydcloud-dy/opshub/internal/service/rbac"
)

func (r *serviceFakeInspectionRepo) ListTasks(context.Context, assetbiz.HostInspectionTaskQuery) ([]*assetbiz.HostInspectionTaskVO, int64, error) {
	return nil, 0, nil
}

func (r *serviceFakeInspectionRepo) SummarizeTasks(context.Context, assetbiz.HostInspectionTaskQuery) (assetbiz.HostInspectionTaskSummary, error) {
	return assetbiz.HostInspectionTaskSummary{}, nil
}

type taskListServiceRepo struct {
	serviceFakeInspectionRepo
	query        assetbiz.HostInspectionTaskQuery
	summaryQuery assetbiz.HostInspectionTaskQuery
	summary      assetbiz.HostInspectionTaskSummary
	calls        int
	summaryCalls int
}

func (r *taskListServiceRepo) ListTasks(_ context.Context, query assetbiz.HostInspectionTaskQuery) ([]*assetbiz.HostInspectionTaskVO, int64, error) {
	r.calls++
	r.query = query
	return []*assetbiz.HostInspectionTaskVO{}, 0, nil
}

func (r *taskListServiceRepo) SummarizeTasks(_ context.Context, query assetbiz.HostInspectionTaskQuery) (assetbiz.HostInspectionTaskSummary, error) {
	r.summaryCalls++
	r.summaryQuery = query
	return r.summary, nil
}

type taskListPermissionRepo struct {
	serviceFakeAssetPermissionRepo
	hostIDs    []uint
	err        error
	userID     uint
	permission uint
}

func (r *taskListPermissionRepo) GetUserAccessibleHostIDsWithPermission(_ context.Context, userID, permission uint) ([]uint, error) {
	r.userID, r.permission = userID, permission
	return r.hostIDs, r.err
}

func TestListInspectionTasksScopesVisibilityBeforePagination(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, hostIDs := range [][]uint{{3, 7}, {}, nil} {
		repo := &taskListServiceRepo{
			summary: assetbiz.HostInspectionTaskSummary{Total: 12, Active: 1, Risk: 4, Insufficient: 2, Failed: 1, Clean: 5},
		}
		permissions := &taskListPermissionRepo{hostIDs: hostIDs}
		service := NewHostInspectionService(assetbiz.NewHostInspectionUseCase(repo, nil, nil, nil, nil, conf.HostInspectionConfig{}, conf.AgentConfig{}), nil, nil, rbacbiz.NewAssetPermissionUseCase(permissions), conf.HostInspectionConfig{})
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set(rbacService.UserIdKey, uint(42))
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/host-inspection-tasks?page=2&pageSize=500&hostId=7&kind=batch&triggerType=schedule&status=running&result=risk&keyword=prod", nil)
		service.ListTasks(c)
		if w.Code != http.StatusOK || repo.calls != 1 || repo.summaryCalls != 1 {
			t.Fatalf("response = %d %s, calls = %d/%d", w.Code, w.Body.String(), repo.calls, repo.summaryCalls)
		}
		wantHosts := hostIDs
		if wantHosts == nil {
			wantHosts = []uint{}
		}
		if !reflect.DeepEqual(repo.query.AccessibleHostIDs, wantHosts) || repo.query.OperatorID != 42 || permissions.userID != 42 || permissions.permission != rbacbiz.PermissionView {
			t.Fatalf("incorrect visibility scope: %#v, permission=%d", repo.query, permissions.permission)
		}
		if repo.query.Page != 2 || repo.query.PageSize != 100 || repo.query.HostID != 7 || repo.query.Kind != "batch" || repo.query.TriggerType != "schedule" || repo.query.Status != "running" || repo.query.Result != "risk" || repo.query.Keyword != "prod" {
			t.Fatalf("incorrect filters: %#v", repo.query)
		}
		if repo.summaryQuery.Result != "" || repo.summaryQuery.Keyword != "prod" {
			t.Fatalf("summary query should clear result filter while keeping search scope: %#v", repo.summaryQuery)
		}
		var body struct {
			Data struct {
				PageSize int                                `json:"pageSize"`
				Summary  assetbiz.HostInspectionTaskSummary `json:"summary"`
			} `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Data.PageSize != 100 || body.Data.Summary.Risk != 4 || body.Data.Summary.Total != 12 {
			t.Fatalf("response must advertise applied pagination and summary: %s, error=%v", w.Body.String(), err)
		}
	}
}

func TestListInspectionTasksRejectsUnauthenticatedAndPermissionErrors(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tt := range []struct {
		name   string
		userID uint
		err    error
		query  string
		status int
	}{
		{name: "unauthenticated", status: http.StatusForbidden},
		{name: "permission failure", userID: 42, err: errors.New("permission database unavailable"), status: http.StatusInternalServerError},
		{name: "invalid kind", userID: 42, query: "?kind=invalid", status: http.StatusBadRequest},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo := &taskListServiceRepo{}
			permissions := &taskListPermissionRepo{err: tt.err}
			service := NewHostInspectionService(assetbiz.NewHostInspectionUseCase(repo, nil, nil, nil, nil, conf.HostInspectionConfig{}, conf.AgentConfig{}), nil, nil, rbacbiz.NewAssetPermissionUseCase(permissions), conf.HostInspectionConfig{})
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Set(rbacService.UserIdKey, tt.userID)
			c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/host-inspection-tasks"+tt.query, nil)
			service.ListTasks(c)
			var body struct {
				Code int `json:"code"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if body.Code != tt.status || repo.calls != 0 {
				t.Fatalf("response = %d %s; repo calls=%d", w.Code, w.Body.String(), repo.calls)
			}
		})
	}
}
