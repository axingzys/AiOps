package database

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	"github.com/ydcloud-dy/opshub/internal/service/rbac"
)

type serviceOverviewInstanceRepo struct {
	req *dbbiz.DatabaseInstanceListRequest
}

type serviceOverviewAuditRepo struct {
	called bool
}

func (r *serviceOverviewAuditRepo) Create(context.Context, *dbbiz.DatabaseQueryAudit) error {
	return nil
}
func (r *serviceOverviewAuditRepo) Update(context.Context, *dbbiz.DatabaseQueryAudit) error {
	return nil
}
func (r *serviceOverviewAuditRepo) List(context.Context, *dbbiz.DatabaseQueryAuditListRequest) ([]*dbbiz.DatabaseQueryAudit, int64, error) {
	r.called = true
	return nil, 0, errors.New("audit repository must not be queried")
}
func (r *serviceOverviewAuditRepo) ListHistory(context.Context, uint, *dbbiz.DatabaseQueryHistoryRequest) ([]*dbbiz.DatabaseQueryAudit, error) {
	return nil, nil
}

func (r *serviceOverviewInstanceRepo) Create(context.Context, *dbbiz.DatabaseInstance) error {
	return nil
}
func (r *serviceOverviewInstanceRepo) Update(context.Context, *dbbiz.DatabaseInstance) error {
	return nil
}
func (r *serviceOverviewInstanceRepo) Delete(context.Context, uint) error { return nil }
func (r *serviceOverviewInstanceRepo) GetByID(context.Context, uint) (*dbbiz.DatabaseInstance, error) {
	return nil, errors.New("not found")
}
func (r *serviceOverviewInstanceRepo) List(_ context.Context, req *dbbiz.DatabaseInstanceListRequest) ([]*dbbiz.DatabaseInstance, int64, error) {
	copyReq := *req
	copyReq.AllowedIDs = append([]uint(nil), req.AllowedIDs...)
	r.req = &copyReq
	return nil, 0, nil
}
func (r *serviceOverviewInstanceRepo) ListEnabled(context.Context) ([]*dbbiz.DatabaseInstance, error) {
	return nil, nil
}

func TestWorkbenchSectionAccessRequiresMenuAndObjectPermission(t *testing.T) {
	checked := make([]string, 0)
	service := NewService(nil, nil).WithMenuPermissionChecker(func(_ context.Context, _ uint, code string) (bool, error) {
		checked = append(checked, code)
		return code == menuDatabaseAuditView || code == menuDatabaseTopologyView, nil
	})

	access, err := service.workbenchSectionAccess(context.Background(), 7, dbbiz.DatabasePermissionView|dbbiz.DatabasePermissionTopology)
	if err != nil {
		t.Fatalf("workbenchSectionAccess() error = %v", err)
	}
	if !access[dbbiz.DatabaseWorkbenchSectionAudit] || !access[dbbiz.DatabaseWorkbenchSectionTopology] {
		t.Fatalf("expected audit and topology access, got %#v", access)
	}
	if access[dbbiz.DatabaseWorkbenchSectionBackup] || access[dbbiz.DatabaseWorkbenchSectionCapacity] || access[dbbiz.DatabaseWorkbenchSectionInspection] || access[dbbiz.DatabaseWorkbenchSectionRestore] {
		t.Fatalf("object permission must gate optional sections, got %#v", access)
	}
	for _, code := range checked {
		if code == menuDatabaseBackupView || code == menuDatabaseCapacityView || code == menuDatabaseInspectionView || code == menuDatabaseRestoreView {
			t.Fatalf("menu checker should not be called without object permission, checked=%#v", checked)
		}
	}
}

func TestWorkbenchSectionAccessIsConservativeWithoutMenuChecker(t *testing.T) {
	service := NewService(nil, nil)
	access, err := service.workbenchSectionAccess(context.Background(), 7, dbbiz.DatabasePermissionAll)
	if err != nil {
		t.Fatalf("workbenchSectionAccess() error = %v", err)
	}
	for section, allowed := range access {
		if allowed {
			t.Fatalf("section %s unexpectedly allowed without menu checker", section)
		}
	}
}

func TestWorkbenchSectionAccessPropagatesMenuCheckerError(t *testing.T) {
	service := NewService(nil, nil).WithMenuPermissionChecker(func(context.Context, uint, string) (bool, error) {
		return false, errors.New("rbac unavailable")
	})
	if _, err := service.workbenchSectionAccess(context.Background(), 7, dbbiz.DatabasePermissionAll); err == nil {
		t.Fatal("expected menu checker error")
	}
}

func TestWorkbenchEffectivePermissionsSupportsNilPermissionRepository(t *testing.T) {
	c, _ := newPermissionTestContext()
	service := NewService(nil, nil)
	permissions, ok := service.workbenchEffectivePermissions(c, &databasePermissionScope{userID: 7}, 42)
	if !ok || permissions != dbbiz.DatabasePermissionAll {
		t.Fatalf("nil permission repository should preserve compatibility, got permissions=%d ok=%v", permissions, ok)
	}
}

func TestWorkbenchEffectivePermissionsRejectsMissingView(t *testing.T) {
	c, recorder := newPermissionTestContext()
	service := NewService(nil, &fakeDatabasePermissionRepo{
		hasRules: true,
		permissions: map[uint]uint{
			42: dbbiz.DatabasePermissionBackup,
		},
	})
	permissions, ok := service.workbenchEffectivePermissions(c, &databasePermissionScope{userID: 7, enforced: true}, 42)
	if ok || permissions != 0 {
		t.Fatalf("missing view permission should be rejected, got permissions=%d ok=%v", permissions, ok)
	}
	if !strings.Contains(recorder.Body.String(), `"code":403`) {
		t.Fatalf("body=%s, want business code 403", recorder.Body.String())
	}
}

func TestGetOverviewAppliesPermissionScopeAndMode(t *testing.T) {
	instanceRepo := &serviceOverviewInstanceRepo{}
	useCase := dbbiz.NewUseCase(
		instanceRepo,
		nil, nil, nil, nil, nil, nil, nil, nil,
		nil, nil, nil, nil, nil, nil,
		nil, nil, nil, nil,
	)
	service := NewService(useCase, &fakeDatabasePermissionRepo{
		hasRules:   true,
		allowedIDs: []uint{2, 4},
	}, func(context.Context) (string, error) { return "whitelist", nil })

	c, recorder := newPermissionTestContext()
	c.Request = httptest.NewRequest("GET", "/api/v1/databases/overview?environment=prod", nil)
	c.Set(rbac.UserIdKey, uint(7))
	service.GetOverview(c)

	if instanceRepo.req == nil {
		t.Fatalf("instance repository was not called, response=%s", recorder.Body.String())
	}
	if !instanceRepo.req.RestrictToAllowed || len(instanceRepo.req.AllowedIDs) != 2 || instanceRepo.req.AllowedIDs[0] != 2 || instanceRepo.req.AllowedIDs[1] != 4 {
		t.Fatalf("unexpected permission scope: %#v", instanceRepo.req)
	}
	if instanceRepo.req.Environment != "prod" {
		t.Fatalf("environment=%q, want prod", instanceRepo.req.Environment)
	}
	if !strings.Contains(recorder.Body.String(), `"permissionMode":"whitelist"`) ||
		!strings.Contains(recorder.Body.String(), `"permissionRulesEnabled":true`) ||
		!strings.Contains(recorder.Body.String(), `"permissionModeEnforced":true`) {
		t.Fatalf("overview response missing resolved permission mode: %s", recorder.Body.String())
	}
}

func TestOverviewSectionScopesIntersectViewAndCapabilityPermissions(t *testing.T) {
	service := NewService(nil, &fakeDatabasePermissionRepo{
		allowedIDsByPermission: map[uint][]uint{
			dbbiz.DatabasePermissionBackup:    {2, 4},
			dbbiz.DatabasePermissionDiagnosis: {3, 4},
		},
	}).WithMenuPermissionChecker(func(context.Context, uint, string) (bool, error) {
		return true, nil
	})
	base := &databasePermissionScope{userID: 7, enforced: true, allowedIDs: []uint{1, 2, 3}}

	scopes, err := service.overviewSectionScopes(context.Background(), base)
	if err != nil {
		t.Fatalf("overviewSectionScopes() error = %v", err)
	}
	assertOverviewScopeIDs(t, scopes[dbbiz.DatabaseOverviewSectionSQLRisk], []uint{1, 2, 3})
	if scopes[dbbiz.DatabaseOverviewSectionBackup].Allowed || scopes[dbbiz.DatabaseOverviewSectionInspection].Allowed {
		t.Fatalf("retired sections must stay disabled: %#v", scopes)
	}
	assertOverviewScopeIDs(t, scopes[dbbiz.DatabaseOverviewSectionCapacity], []uint{3})
}

func TestOverviewPermissionSectionRequiresInstanceUpdateMenu(t *testing.T) {
	checked := make(map[string]int)
	service := NewService(nil, nil).WithMenuPermissionChecker(func(_ context.Context, _ uint, code string) (bool, error) {
		checked[code]++
		return code != menuDatabaseInstanceUpdate, nil
	})

	scopes, err := service.overviewSectionScopes(context.Background(), &databasePermissionScope{userID: 7})
	if err != nil {
		t.Fatalf("overviewSectionScopes() error = %v", err)
	}
	if scopes[dbbiz.DatabaseOverviewSectionPermissions].Allowed {
		t.Fatalf("permission section must require %s: %#v", menuDatabaseInstanceUpdate, scopes)
	}
	if !scopes[dbbiz.DatabaseOverviewSectionSQLRisk].Allowed || !scopes[dbbiz.DatabaseOverviewSectionCapacity].Allowed {
		t.Fatalf("denying permission management must not deny unrelated sections: %#v", scopes)
	}
	if checked[menuDatabaseInstanceUpdate] != 1 {
		t.Fatalf("instance update menu was checked %d times, want 1", checked[menuDatabaseInstanceUpdate])
	}
}

func TestGetOverviewDoesNotQueryMenuDeniedRepository(t *testing.T) {
	instanceRepo := &serviceOverviewInstanceRepo{}
	auditRepo := &serviceOverviewAuditRepo{}
	useCase := dbbiz.NewUseCase(
		instanceRepo,
		nil, nil, nil, nil, nil, nil, nil, nil,
		auditRepo, nil, nil, nil, nil, nil,
		nil, nil, nil, nil,
	)
	service := NewService(useCase, nil).WithMenuPermissionChecker(func(context.Context, uint, string) (bool, error) {
		return false, nil
	})
	c, recorder := newPermissionTestContext()
	c.Request = httptest.NewRequest("GET", "/api/v1/databases/overview", nil)
	service.GetOverview(c)

	if auditRepo.called {
		t.Fatal("menu-denied audit repository was queried")
	}
	if !strings.Contains(recorder.Body.String(), `"sectionAccess":{"backup":false`) || !strings.Contains(recorder.Body.String(), `"sqlRisk":false`) {
		t.Fatalf("response should expose denied section access: %s", recorder.Body.String())
	}
	if strings.Contains(recorder.Body.String(), `"sqlRisk":"数据仓库未配置"`) {
		t.Fatalf("authorization denial must not be reported as repository failure: %s", recorder.Body.String())
	}
}

func assertOverviewScopeIDs(t *testing.T, scope dbbiz.DatabaseOverviewSectionScope, expected []uint) {
	t.Helper()
	if !scope.Allowed || !scope.RestrictToAllowed || len(scope.AllowedInstanceIDs) != len(expected) {
		t.Fatalf("unexpected overview scope: %#v, expected IDs %#v", scope, expected)
	}
	for i, id := range expected {
		if scope.AllowedInstanceIDs[i] != id {
			t.Fatalf("unexpected overview scope IDs: %#v, expected %#v", scope.AllowedInstanceIDs, expected)
		}
	}
}
