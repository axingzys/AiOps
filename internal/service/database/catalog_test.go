package database

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	"gorm.io/gorm"
)

type scopedPermissionTestRepo struct {
	fakeDatabasePermissionRepo
	grants []*dbbiz.DatabaseInstancePermission
}

func (r *scopedPermissionTestRepo) GetUserDatabaseGrants(context.Context, uint, uint) ([]*dbbiz.DatabaseInstancePermission, error) {
	return r.grants, nil
}

type targetInstanceTestRepo struct {
	dbbiz.InstanceRepo
	item *dbbiz.DatabaseInstance
}

func (r *targetInstanceTestRepo) GetByID(context.Context, uint) (*dbbiz.DatabaseInstance, error) {
	return r.item, nil
}

func TestDatabasePermissionsMatchEachRoleBeforeCombiningActions(t *testing.T) {
	repo := &scopedPermissionTestRepo{fakeDatabasePermissionRepo: fakeDatabasePermissionRepo{hasRules: true, permissions: map[uint]uint{42: dbbiz.DatabasePermissionQuery | dbbiz.DatabasePermissionWrite}}, grants: []*dbbiz.DatabaseInstancePermission{
		{Permissions: dbbiz.DatabasePermissionQuery, DatabaseScope: "selected", DatabaseNames: `["eb"]`},
		{Permissions: dbbiz.DatabasePermissionWrite, DatabaseScope: "selected", DatabaseNames: `["event"]`},
	}}
	uc := dbbiz.NewUseCase(&targetInstanceTestRepo{item: &dbbiz.DatabaseInstance{Model: gorm.Model{ID: 42}, DBType: dbbiz.DBTypePostgreSQL, DefaultDatabase: "eb"}}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	svc := NewService(uc, repo)
	for _, test := range []struct {
		name    string
		action  uint
		allowed bool
	}{{"eb", dbbiz.DatabasePermissionQuery, true}, {"eb", dbbiz.DatabasePermissionWrite, false}, {"event", dbbiz.DatabasePermissionWrite, true}, {"event", dbbiz.DatabasePermissionQuery, false}} {
		c, recorder := newPermissionTestContext()
		if got := svc.ensureDatabasePermission(c, 42, test.name, test.action); got != test.allowed {
			t.Fatalf("%s action=%d allowed=%v response=%s", test.name, test.action, got, recorder.Body.String())
		}
		if test.allowed && dbbiz.DatabaseNameForInstance(c.Request.Context(), 42) != test.name {
			t.Fatal("allowed target was not propagated")
		}
	}
}

func TestCompatibilityPermissionsKeepOnlyInitialDatabase(t *testing.T) {
	svc := NewService(nil, &fakeDatabasePermissionRepo{hasRules: false})
	for _, test := range []struct {
		name    string
		allowed bool
	}{{"eb", true}, {"event", false}} {
		c, _ := newPermissionTestContext()
		permissions, err := svc.databaseTargetPermissions(c, dbbiz.DatabaseTarget{InstanceID: 42, DatabaseName: test.name, InitialDatabase: "eb"}, dbbiz.DatabasePermissionQuery)
		if err != nil || (permissions&dbbiz.DatabasePermissionQuery != 0) != test.allowed {
			t.Fatalf("target=%s permissions=%d err=%v", test.name, permissions, err)
		}
	}
}

func TestDatabaseTargetBodyAndQueryMustAgree(t *testing.T) {
	for _, test := range []struct {
		query, body, want string
		ok                bool
	}{{"", `{"databaseName":"eb"}`, "eb", true}, {"?databaseName=eb", `{"databaseName":"event"}`, "", false}, {"?databaseName=eb", "", "eb", true}} {
		c, _ := newPermissionTestContext()
		c.Request = httptest.NewRequest("POST", "/sync"+test.query, strings.NewReader(test.body))
		c.Request.Header.Set("Content-Type", "application/json")
		name, ok := bindTargetDatabaseName(c)
		if name != test.want || ok != test.ok {
			t.Fatalf("body=%s query=%s got=%s,%v", test.body, test.query, name, ok)
		}
	}
}

func TestQueuedMetadataRechecksCurrentMenuAndDatabaseGrant(t *testing.T) {
	repo := &scopedPermissionTestRepo{fakeDatabasePermissionRepo: fakeDatabasePermissionRepo{hasRules: true}, grants: []*dbbiz.DatabaseInstancePermission{{Permissions: dbbiz.DatabasePermissionManage, DatabaseScope: "selected", DatabaseNames: `["A"]`}, {Permissions: dbbiz.DatabasePermissionView, DatabaseScope: "selected", DatabaseNames: `["B"]`}}}
	svc := NewService(nil, repo).WithMenuPermissionChecker(func(context.Context, uint, string) (bool, error) { return true, nil })
	for _, item := range []struct {
		name    string
		allowed bool
	}{{"A", true}, {"B", false}} {
		err := svc.AuthorizeMetadataTask(context.Background(), 1, dbbiz.DatabaseTarget{InstanceID: 42, InitialDatabase: "A", DatabaseName: item.name})
		if (err == nil) != item.allowed {
			t.Fatalf("queued target %s allowed=%v err=%v", item.name, item.allowed, err)
		}
	}
	svc.WithMenuPermissionChecker(func(context.Context, uint, string) (bool, error) { return false, nil })
	if err := svc.AuthorizeMetadataTask(context.Background(), 1, dbbiz.DatabaseTarget{InstanceID: 42, InitialDatabase: "A", DatabaseName: "A"}); err == nil {
		t.Fatal("revoked menu permission accepted")
	}
}

func TestUnverifiedCompatibleEnginesCannotUseNewMultiDatabasePaths(t *testing.T) {
	for _, engine := range []string{dbbiz.DBTypeOpenGauss, dbbiz.DBTypeKingbase} {
		uc := dbbiz.NewUseCase(&targetInstanceTestRepo{item: &dbbiz.DatabaseInstance{Model: gorm.Model{ID: 42}, DBType: engine, DefaultDatabase: "postgres", Status: "enabled"}}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
		if _, err := uc.ResolveDatabaseTarget(context.Background(), 42, "another"); err == nil {
			t.Fatalf("%s enabled without verification", engine)
		}
		if _, err := uc.BrowsePostgreSQL(context.Background(), 42, dbbiz.PostgreSQLBrowseRequest{Kind: "functions"}); err == nil {
			t.Fatalf("%s used PG catalogue without verification", engine)
		}
	}
}

func TestDatabasePolicyModesRespectTargetScopeAndElevatedGrants(t *testing.T) {
	repo := &scopedPermissionTestRepo{
		fakeDatabasePermissionRepo: fakeDatabasePermissionRepo{hasRules: true, permissions: map[uint]uint{
			42: dbbiz.DatabasePermissionQuery | dbbiz.DatabasePermissionDDL,
		}},
		grants: []*dbbiz.DatabaseInstancePermission{
			{Permissions: dbbiz.DatabasePermissionQuery | dbbiz.DatabasePermissionDDL, DatabaseScope: "selected", DatabaseNames: `["eb"]`},
		},
	}
	uc := dbbiz.NewUseCase(&targetInstanceTestRepo{item: &dbbiz.DatabaseInstance{Model: gorm.Model{ID: 42}, DBType: dbbiz.DBTypePostgreSQL, DefaultDatabase: "eb"}}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	for _, tt := range []struct {
		mode      string
		hasRules  bool
		otherRead bool
		firstDDL  bool
	}{
		{"compat", false, false, false},
		{dbbiz.DatabasePermissionModeAutoCompat, true, false, true},
		{dbbiz.DatabasePermissionModeOpenCompat, true, true, true},
		{dbbiz.DatabasePermissionModeWhitelist, true, false, true},
	} {
		t.Run(tt.mode, func(t *testing.T) {
			repo.hasRules = tt.hasRules
			svc := NewService(uc, repo, func(context.Context) (string, error) { return tt.mode, nil })
			for _, check := range []struct {
				database string
				bit      uint
				allowed  bool
			}{
				{"event", dbbiz.DatabasePermissionQuery, tt.otherRead},
				{"eb", dbbiz.DatabasePermissionDDL, tt.firstDDL},
				{"event", dbbiz.DatabasePermissionDDL, false},
			} {
				c, recorder := newPermissionTestContext()
				if got := svc.ensureDatabasePermission(c, 42, check.database, check.bit); got != check.allowed {
					t.Fatalf("database=%s permission=%d allowed=%t, want %t (%s)", check.database, check.bit, got, check.allowed, recorder.Body.String())
				}
			}
		})
	}
}

type previewCatalogRepo struct {
	dbbiz.DatabaseCatalogRepo
	items []*dbbiz.DatabaseCatalog
}

func (r previewCatalogRepo) List(context.Context, uint) ([]*dbbiz.DatabaseCatalog, error) {
	return r.items, nil
}

func TestDatabasePermissionPreviewUsesStoredCatalogAndMenuAndWritePolicy(t *testing.T) {
	repo := &scopedPermissionTestRepo{fakeDatabasePermissionRepo: fakeDatabasePermissionRepo{hasRules: true},
		grants: []*dbbiz.DatabaseInstancePermission{{Permissions: dbbiz.DatabasePermissionQuery, DatabaseScope: "selected", DatabaseNames: `["eb"]`}},
	}
	uc := dbbiz.NewUseCase(&targetInstanceTestRepo{item: &dbbiz.DatabaseInstance{
		Model: gorm.Model{ID: 42}, DBType: dbbiz.DBTypePostgreSQL, DefaultDatabase: "eb", ShowAllDatabases: true, Status: "enabled",
	}}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil).
		WithDatabaseCatalogRepo(previewCatalogRepo{items: []*dbbiz.DatabaseCatalog{{DatabaseName: "event"}}})
	svc := NewService(uc, repo, func(context.Context) (string, error) { return dbbiz.DatabasePermissionModeOpenCompat, nil }).
		WithPermissionPreviewUserChecker(func(context.Context, uint) (bool, error) { return true, nil }).
		WithMenuPermissionChecker(func(_ context.Context, _ uint, code string) (bool, error) {
			return code == "database:query:execute" || code == "database:query:write" || code == "database:query:ddl", nil
		})
	c, recorder := newPermissionTestContext()
	c.Request = httptest.NewRequest("GET", "/permission-preview?userId=7&instanceId=42", nil)
	svc.GetPermissionPreview(c)
	var reply struct {
		Code int
		Data struct {
			CurrentMode  string
			WriteEnabled bool
			Rows         []databasePermissionPreviewRow
		}
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &reply); err != nil || reply.Code != 0 {
		t.Fatalf("preview response=%s, error=%v", recorder.Body.String(), err)
	}
	if reply.Data.CurrentMode != dbbiz.DatabasePermissionModeOpenCompat || reply.Data.WriteEnabled || len(reply.Data.Rows) != 2 {
		t.Fatalf("unexpected preview: %+v", reply.Data)
	}
	if row := reply.Data.Rows[1]; row.DatabaseName != "event" || !slices.Equal(row.RemovedOperations, []string{"查询 SQL"}) {
		t.Fatalf("expected only query removed for the ungranted database, got %+v", row)
	}
	if row := reply.Data.Rows[0]; row.DatabaseName != "eb" || !slices.Equal(row.WhitelistOperations, []string{"查询 SQL"}) || len(row.RemovedOperations) != 0 {
		t.Fatalf("expected granted query preserved, got %+v", row)
	}
}
