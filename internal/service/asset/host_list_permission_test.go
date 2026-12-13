package asset

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/gin-gonic/gin"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	"github.com/ydcloud-dy/opshub/internal/conf"
	rbacService "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"gorm.io/gorm"
)

func TestListHostsIncludesOperationMasksOnlyForReturnedPage(t *testing.T) {
	hosts := &pagedHostPermissionListRepo{}
	permissions := &pageMasksRepo{}
	useCase := assetbiz.NewHostUseCase(hosts, nil, nil, nil, nil, nil, conf.PrometheusConfig{}, nil)
	service := NewHostService(useCase, nil, nil, rbacbiz.NewAssetPermissionUseCase(permissions))
	writer := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(writer)
	ctx.Set(rbacService.UserIdKey, uint(7))
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/v1/hosts?page=2&pageSize=2", nil)

	service.ListHosts(ctx)

	var response struct {
		Code int
		Data struct {
			Total int
			Page  int
			List  []struct {
				ID              uint
				UserPermissions *uint
			}
		}
	}
	if err := json.Unmarshal(writer.Body.Bytes(), &response); err != nil || response.Code != 0 {
		t.Fatalf("decode response: %v, body=%s", err, writer.Body.String())
	}
	if hosts.query.Page != 2 || !slices.Equal(hosts.query.AccessibleHostIDs, []uint{11, 12, 13, 17}) {
		t.Fatalf("unexpected host page lookup: %+v", hosts.query)
	}
	if permissions.calls != 1 || permissions.userID != 7 || !slices.Equal(permissions.hostIDs, []uint{13, 17}) {
		t.Fatalf("unexpected mask lookup: %+v", permissions)
	}
	rows := response.Data.List
	if response.Data.Total != 4 || response.Data.Page != 2 || len(rows) != 2 || rows[0].ID != 13 || rows[1].ID != 17 {
		t.Fatalf("pagination changed: %s", writer.Body.String())
	}
	if rows[0].UserPermissions == nil || *rows[0].UserPermissions != rbacbiz.PermissionView|rbacbiz.PermissionDesktop || rows[1].UserPermissions == nil || *rows[1].UserPermissions != 0 {
		t.Fatalf("incorrect or absent permissions: %s", writer.Body.String())
	}
}

type pagedHostPermissionListRepo struct {
	assetbiz.HostRepo
	query assetbiz.HostListQuery
}

func (r *pagedHostPermissionListRepo) List(_ context.Context, query assetbiz.HostListQuery) ([]*assetbiz.Host, int64, error) {
	r.query = query
	return []*assetbiz.Host{{Model: gorm.Model{ID: 13}}, {Model: gorm.Model{ID: 17}}}, 4, nil
}

func (*pagedHostPermissionListRepo) MachineTypeFacets(context.Context, assetbiz.HostListQuery) (*assetbiz.HostMachineTypeFacets, error) {
	return &assetbiz.HostMachineTypeFacets{All: 4}, nil
}

type pageMasksRepo struct {
	rbacbiz.AssetPermissionRepo
	calls   int
	userID  uint
	hostIDs []uint
}

func (*pageMasksRepo) GetUserAccessibleHostIDs(context.Context, uint) ([]uint, error) {
	return []uint{11, 12, 13, 17}, nil
}

func (r *pageMasksRepo) GetUserHostPermissionMasks(_ context.Context, userID uint, hostIDs []uint) (map[uint]uint, error) {
	r.calls++
	r.userID = userID
	r.hostIDs = slices.Clone(hostIDs)
	return map[uint]uint{13: rbacbiz.PermissionView | rbacbiz.PermissionDesktop}, nil
}
