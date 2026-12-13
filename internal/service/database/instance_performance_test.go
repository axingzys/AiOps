package database

import (
	"encoding/json"
	"net/http"
	"testing"

	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	"gorm.io/gorm"
)

func TestPostgreSQLInstancePerformanceDoesNotExpandScopedGrants(t *testing.T) {
	diagnosis := dbbiz.DatabasePermissionDiagnosis
	manage := dbbiz.DatabasePermissionManage
	repo := &scopedPermissionTestRepo{fakeDatabasePermissionRepo: fakeDatabasePermissionRepo{
		hasRules: true, permissions: map[uint]uint{42: diagnosis | manage},
	}, grants: []*dbbiz.DatabaseInstancePermission{
		{DatabaseScope: "selected", DatabaseNames: `["orders"]`, Permissions: diagnosis | manage},
	}}
	instance := &dbbiz.DatabaseInstance{Model: gorm.Model{ID: 42}, DBType: dbbiz.DBTypePostgreSQL, DefaultDatabase: "orders"}
	uc := dbbiz.NewUseCase(&targetInstanceTestRepo{item: instance}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	service := NewService(uc, repo)
	requireForbidden := func(allowed bool, body []byte) {
		t.Helper()
		var result struct {
			Code int `json:"code"`
		}
		if err := json.Unmarshal(body, &result); err != nil || allowed || result.Code != http.StatusForbidden {
			t.Fatalf("expected the API to deny instance-wide access, got %s", body)
		}
	}
	c, w := newPermissionTestContext()
	c.AddParam("id", "42")
	_, _, allowed := service.performanceAccess(c, diagnosis, false)
	requireForbidden(allowed, w.Body.Bytes())
	c, _ = newPermissionTestContext()
	if !service.ensureDatabasePermission(c, 42, "orders", diagnosis) {
		t.Fatal("the scoped user lost access to the authorized database")
	}

	repo.grants = append(repo.grants, &dbbiz.DatabaseInstancePermission{DatabaseScope: "all", Permissions: diagnosis})
	c, _ = newPermissionTestContext()
	c.AddParam("id", "42")
	_, permissions, allowed := service.performanceAccess(c, diagnosis, false)
	if !allowed || permissions&manage != 0 {
		t.Fatal("all-database read permission should not confer all-database management")
	}
	c, w = newPermissionTestContext()
	c.AddParam("id", "42")
	_, _, allowed = service.performanceAccess(c, diagnosis|manage, false)
	requireForbidden(allowed, w.Body.Bytes())
}
