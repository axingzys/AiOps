package asset

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	"github.com/ydcloud-dy/opshub/internal/conf"
	rbacService "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"gorm.io/gorm"
)

func TestGetResourceSummariesFiltersRequestedIDsToAccessibleHosts(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service := newResourceSummaryTestService(
		[]*assetbiz.Host{
			{Model: gorm.Model{ID: 11}, ManagementMode: assetbiz.ManagementModeAgent, AgentID: "agent-11", CPUUsage: 37.5},
			{Model: gorm.Model{ID: 12}, ManagementMode: assetbiz.ManagementModeSSH, CPUUsage: 99},
		},
		rbacbiz.NewAssetPermissionUseCase(&resourceSummaryPermissionRepo{accessible: []uint{11}}),
	)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set(rbacService.UserIdKey, uint(7))
	c.Request = resourceSummaryRequest("11,12")

	service.GetResourceSummaries(c)

	payload := decodeResourceSummaryResponse(t, w)
	if payload.Code != 0 {
		t.Fatalf("response code = %d, want 0: %s", payload.Code, w.Body.String())
	}
	var summaries []assetbiz.HostResourceSummaryVO
	if err := json.Unmarshal(payload.Data.List, &summaries); err != nil {
		t.Fatalf("unmarshal summaries: %v; body=%s", err, w.Body.String())
	}
	if len(summaries) != 1 {
		t.Fatalf("summary count = %d, want 1: %#v", len(summaries), summaries)
	}
	if summaries[0].ID != 11 || summaries[0].CPUUsage != 37.5 {
		t.Fatalf("summary = %#v, want only saved host 11 snapshot", summaries[0])
	}
}

func TestGetResourceSummariesRejectsMalformedOrOversizedIDs(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service := newResourceSummaryTestService(
		[]*assetbiz.Host{{Model: gorm.Model{ID: 11}}},
		rbacbiz.NewAssetPermissionUseCase(&resourceSummaryPermissionRepo{accessible: []uint{11}}),
	)

	tests := []struct {
		name string
		ids  string
	}{
		{name: "empty", ids: ""},
		{name: "zero", ids: "0"},
		{name: "empty token", ids: "1,,2"},
		{name: "non decimal", ids: "1,abc"},
		{name: "more than one hundred unique IDs", ids: resourceSummaryIDList(101)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Set(rbacService.UserIdKey, uint(7))
			c.Request = resourceSummaryRequest(tt.ids)

			service.GetResourceSummaries(c)

			payload := decodeResourceSummaryResponse(t, w)
			if payload.Code != http.StatusBadRequest {
				t.Fatalf("response code = %d, want %d: %s", payload.Code, http.StatusBadRequest, w.Body.String())
			}
		})
	}
}

func TestGetResourceSummariesRejectsAnonymousRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service := newResourceSummaryTestService(
		[]*assetbiz.Host{{Model: gorm.Model{ID: 11}}},
		rbacbiz.NewAssetPermissionUseCase(&resourceSummaryPermissionRepo{accessible: []uint{11}}),
	)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = resourceSummaryRequest("11")

	service.GetResourceSummaries(c)

	payload := decodeResourceSummaryResponse(t, w)
	if payload.Code != http.StatusUnauthorized {
		t.Fatalf("response code = %d, want %d: %s", payload.Code, http.StatusUnauthorized, w.Body.String())
	}
}

func TestGetResourceSummariesRejectsAnonymousMalformedRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service := newResourceSummaryTestService(
		[]*assetbiz.Host{{Model: gorm.Model{ID: 11}}},
		rbacbiz.NewAssetPermissionUseCase(&resourceSummaryPermissionRepo{accessible: []uint{11}}),
	)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = resourceSummaryRequest("not-an-id")

	service.GetResourceSummaries(c)

	payload := decodeResourceSummaryResponse(t, w)
	if payload.Code != http.StatusUnauthorized {
		t.Fatalf("response code = %d, want %d: %s", payload.Code, http.StatusUnauthorized, w.Body.String())
	}
}

func TestGetResourceSummariesReturnsEmptyListWhenNoRequestedHostsAreAccessible(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service := newResourceSummaryTestService(
		[]*assetbiz.Host{{Model: gorm.Model{ID: 11}}},
		rbacbiz.NewAssetPermissionUseCase(&resourceSummaryPermissionRepo{accessible: []uint{12}}),
	)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set(rbacService.UserIdKey, uint(7))
	c.Request = resourceSummaryRequest("11")

	service.GetResourceSummaries(c)

	payload := decodeResourceSummaryResponse(t, w)
	if payload.Code != 0 {
		t.Fatalf("response code = %d, want 0: %s", payload.Code, w.Body.String())
	}
	if string(payload.Data.List) != "[]" {
		t.Fatalf("summary list = %s, want []", payload.Data.List)
	}
}

func TestGetResourceSummariesRequiresViewPermission(t *testing.T) {
	gin.SetMode(gin.TestMode)
	permissionRepo := &resourceSummaryPermissionRepo{
		accessible:               []uint{11},
		viewAccessible:           []uint{},
		viewAccessibleConfigured: true,
	}
	service := newResourceSummaryTestService(
		[]*assetbiz.Host{{Model: gorm.Model{ID: 11}, ManagementMode: assetbiz.ManagementModeAgent, CPUUsage: 37.5}},
		rbacbiz.NewAssetPermissionUseCase(permissionRepo),
	)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set(rbacService.UserIdKey, uint(7))
	c.Request = resourceSummaryRequest("11")

	service.GetResourceSummaries(c)

	payload := decodeResourceSummaryResponse(t, w)
	if payload.Code != 0 {
		t.Fatalf("response code = %d, want 0: %s", payload.Code, w.Body.String())
	}
	if string(payload.Data.List) != "[]" {
		t.Fatalf("summary list = %s, want [] for a user without view permission", payload.Data.List)
	}
	if permissionRepo.lastRequiredPermission != rbacbiz.PermissionView {
		t.Fatalf("required permission = %d, want view permission %d", permissionRepo.lastRequiredPermission, rbacbiz.PermissionView)
	}
}

func TestGetResourceSummariesFailsClosedWhenPermissionLookupIsUnavailable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	hosts := []*assetbiz.Host{{Model: gorm.Model{ID: 11}}}
	tests := []struct {
		name    string
		service *HostService
	}{
		{
			name:    "missing permission use case",
			service: newResourceSummaryTestService(hosts, nil),
		},
		{
			name:    "permission lookup error",
			service: newResourceSummaryTestService(hosts, rbacbiz.NewAssetPermissionUseCase(&resourceSummaryPermissionRepo{err: errors.New("permission backend unavailable")})),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Set(rbacService.UserIdKey, uint(7))
			c.Request = resourceSummaryRequest("11")

			tt.service.GetResourceSummaries(c)

			payload := decodeResourceSummaryResponse(t, w)
			if payload.Code != http.StatusInternalServerError {
				t.Fatalf("response code = %d, want %d: %s", payload.Code, http.StatusInternalServerError, w.Body.String())
			}
		})
	}
}

type resourceSummaryResponse struct {
	Code int `json:"code"`
	Data struct {
		List json.RawMessage `json:"list"`
	} `json:"data"`
}

func decodeResourceSummaryResponse(t *testing.T, w *httptest.ResponseRecorder) resourceSummaryResponse {
	t.Helper()
	var payload resourceSummaryResponse
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal response: %v; body=%s", err, w.Body.String())
	}
	return payload
}

func resourceSummaryRequest(ids string) *http.Request {
	query := url.Values{"ids": []string{ids}}
	return httptest.NewRequest(http.MethodGet, "/api/v1/hosts/resource-summaries?"+query.Encode(), nil)
}

func resourceSummaryIDList(count int) string {
	ids := make([]string, count)
	for i := 1; i <= count; i++ {
		ids[i-1] = strconv.Itoa(i)
	}
	return strings.Join(ids, ",")
}

func newResourceSummaryTestService(hosts []*assetbiz.Host, permissionUseCase *rbacbiz.AssetPermissionUseCase) *HostService {
	hostUseCase := assetbiz.NewHostUseCase(&resourceSummaryServiceHostRepo{hosts: hosts}, nil, nil, nil, nil, nil, conf.PrometheusConfig{}, nil)
	return NewHostService(hostUseCase, nil, nil, permissionUseCase)
}

type resourceSummaryServiceHostRepo struct {
	assetbiz.HostRepo
	hosts []*assetbiz.Host
}

func (r *resourceSummaryServiceHostRepo) Create(context.Context, *assetbiz.Host) error { return nil }
func (r *resourceSummaryServiceHostRepo) CreateOrUpdate(context.Context, *assetbiz.Host) error {
	return nil
}
func (r *resourceSummaryServiceHostRepo) Update(context.Context, *assetbiz.Host) error { return nil }
func (r *resourceSummaryServiceHostRepo) Delete(context.Context, uint) error           { return nil }
func (r *resourceSummaryServiceHostRepo) GetByID(_ context.Context, id uint) (*assetbiz.Host, error) {
	for _, host := range r.hosts {
		if host.ID == id {
			return host, nil
		}
	}
	return nil, gorm.ErrRecordNotFound
}
func (r *resourceSummaryServiceHostRepo) List(_ context.Context, query assetbiz.HostListQuery) ([]*assetbiz.Host, int64, error) {
	allowed := make(map[uint]struct{}, len(query.AccessibleHostIDs))
	for _, id := range query.AccessibleHostIDs {
		allowed[id] = struct{}{}
	}
	list := make([]*assetbiz.Host, 0, len(query.AccessibleHostIDs))
	for _, host := range r.hosts {
		if _, ok := allowed[host.ID]; ok {
			list = append(list, host)
		}
	}
	return list, int64(len(list)), nil
}
func (r *resourceSummaryServiceHostRepo) MachineTypeFacets(context.Context, assetbiz.HostListQuery) (*assetbiz.HostMachineTypeFacets, error) {
	return &assetbiz.HostMachineTypeFacets{}, nil
}
func (r *resourceSummaryServiceHostRepo) GetByGroupID(context.Context, uint) ([]*assetbiz.Host, error) {
	return nil, nil
}
func (r *resourceSummaryServiceHostRepo) GetByIP(context.Context, string) (*assetbiz.Host, error) {
	return nil, gorm.ErrRecordNotFound
}
func (r *resourceSummaryServiceHostRepo) GetByCloudInstanceID(context.Context, string) (*assetbiz.Host, error) {
	return nil, gorm.ErrRecordNotFound
}
func (r *resourceSummaryServiceHostRepo) CountByCredentialID(context.Context, uint) (int64, error) {
	return 0, nil
}

type resourceSummaryPermissionRepo struct {
	accessible               []uint
	viewAccessible           []uint
	viewAccessibleConfigured bool
	lastRequiredPermission   uint
	err                      error
}

func (r *resourceSummaryPermissionRepo) CreateBatch(context.Context, uint, uint, []uint) error {
	return nil
}
func (r *resourceSummaryPermissionRepo) CreateBatchWithPermissions(context.Context, uint, uint, []uint, uint, bool) error {
	return nil
}
func (r *resourceSummaryPermissionRepo) DeleteByRoleAndGroup(context.Context, uint, uint) error {
	return nil
}
func (r *resourceSummaryPermissionRepo) Delete(context.Context, uint) error { return nil }
func (r *resourceSummaryPermissionRepo) GetDetailByID(context.Context, uint) (*rbacbiz.AssetPermissionDetailVO, error) {
	return nil, gorm.ErrRecordNotFound
}
func (r *resourceSummaryPermissionRepo) UpdateAssetPermission(context.Context, uint, uint, uint, []uint, uint, *bool) error {
	return nil
}
func (r *resourceSummaryPermissionRepo) GetByRoleID(context.Context, uint) ([]*rbacbiz.AssetPermissionInfo, error) {
	return nil, nil
}
func (r *resourceSummaryPermissionRepo) GetByAssetGroupID(context.Context, uint) ([]*rbacbiz.AssetPermissionInfo, error) {
	return nil, nil
}
func (r *resourceSummaryPermissionRepo) List(context.Context, int, int, *uint, *uint) ([]*rbacbiz.AssetPermissionInfo, int64, error) {
	return nil, 0, nil
}
func (r *resourceSummaryPermissionRepo) CanChangeGroupParent(context.Context, uint, uint, uint) (bool, error) {
	return false, nil
}
func (r *resourceSummaryPermissionRepo) CanMoveHostToGroup(context.Context, uint, uint, uint) (bool, error) {
	return false, nil
}
func (r *resourceSummaryPermissionRepo) IsAdmin(context.Context, uint) (bool, error) {
	return false, nil
}

func (r *resourceSummaryPermissionRepo) PreviewGroupHosts(context.Context, uint, bool, []uint, int, int) ([]rbacbiz.AssetPermissionPreviewHost, int64, error) {
	return nil, 0, nil
}

func (r *resourceSummaryPermissionRepo) CheckHostPermission(context.Context, uint, uint) (bool, error) {
	return false, nil
}
func (r *resourceSummaryPermissionRepo) CheckHostOperationPermission(context.Context, uint, uint, uint) (bool, error) {
	return false, nil
}
func (r *resourceSummaryPermissionRepo) GetUserHostPermissions(context.Context, uint, uint) (uint, error) {
	return 0, nil
}
func (r *resourceSummaryPermissionRepo) GetUserHostPermissionMasks(context.Context, uint, []uint) (map[uint]uint, error) {
	return nil, nil
}
func (r *resourceSummaryPermissionRepo) GetUserAccessibleHostIDs(context.Context, uint) ([]uint, error) {
	if r.err != nil {
		return nil, r.err
	}
	return append([]uint(nil), r.accessible...), nil
}

func (r *resourceSummaryPermissionRepo) GetUserAccessibleHostIDsWithPermission(_ context.Context, _ uint, permission uint) ([]uint, error) {
	r.lastRequiredPermission = permission
	if r.err != nil {
		return nil, r.err
	}
	if r.viewAccessibleConfigured {
		return append([]uint(nil), r.viewAccessible...), nil
	}
	return append([]uint(nil), r.accessible...), nil
}
