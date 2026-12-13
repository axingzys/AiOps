package rbac

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	"gorm.io/gorm"
)

func TestPersonalHostGrantAutoIncludesViewBitAndValidatesCrossGroupHosts(t *testing.T) {
	db, mock := platformRoleTestDB(t)
	repo := NewPersonalPermissionRepo(db)

	// 1. User existence check
	mock.ExpectQuery("SELECT count\\(\\*\\) FROM `sys_user` WHERE id = \\? AND `sys_user`\\.`deleted_at` IS NULL").
		WithArgs(uint(12)).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

	// 2. Validate 2 distinct hosts across groups (deduped from [101, 205, 101])
	mock.ExpectQuery("SELECT count\\(\\*\\) FROM `hosts` WHERE id IN \\(\\?,\\?\\) AND deleted_at IS NULL").
		WithArgs(uint(101), uint(205)).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))

	// 3. Insert personal host grant: permissions=8 (Terminal) must auto-include 1 (View) => 9
	exp := time.Now().Add(24 * time.Hour).Truncate(time.Second)
	mock.ExpectExec("INSERT INTO `sys_user_asset_permission`").
		WithArgs(
			sqlmock.AnyArg(), // created_at
			sqlmock.AnyArg(), // updated_at
			nil,              // deleted_at
			uint(12),         // user_id
			"hosts",          // scope_type
			uint(0),          // asset_group_id
			sqlmock.AnyArg(), // host_ids JSON [101,205]
			false,            // include_children
			uint(rbacbiz.PermissionView|rbacbiz.PermissionTerminal), // 9
			exp,
			"临时排障订单机",
		).
		WillReturnResult(sqlmock.NewResult(55, 1))

	// 4. Hydrate host summaries
	mock.ExpectQuery("SELECT h.id, h.name, h.ip, h.group_id, COALESCE\\(g.name, ''\\) AS group_name FROM hosts AS h").
		WithArgs(uint(101), uint(205)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "ip", "group_id", "group_name"}).
			AddRow(101, "order-01", "10.0.1.11", 3, "订单组").
			AddRow(205, "unassigned-gw", "10.101.167.152", 0, ""))

	vo, err := repo.CreateHostGrant(context.Background(), 12, rbacbiz.PersonalHostGrantUpsert{
		ScopeType:   "hosts",
		HostIDs:     []uint{101, 205, 101},
		Permissions: rbacbiz.PermissionTerminal,
		ExpiresAt:   &exp,
		Remark:      "  临时排障订单机  ",
	})
	if err != nil {
		t.Fatalf("CreateHostGrant returned error: %v", err)
	}
	if vo.ID != 55 || vo.ScopeType != "hosts" || vo.Permissions != (rbacbiz.PermissionView|rbacbiz.PermissionTerminal) {
		t.Fatalf("unexpected created VO: %+v", vo)
	}
	if vo.IsExpired || len(vo.Hosts) != 2 {
		t.Fatalf("expected unexpired grant with 2 hydrated hosts, got %+v", vo)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestPersonalMenuGrantsRejectPlatformAdminActions(t *testing.T) {
	db, mock := platformRoleTestDB(t)
	repo := NewPersonalPermissionRepo(db)

	mock.ExpectQuery("SELECT count\\(\\*\\) FROM `sys_user` WHERE id = \\? AND `sys_user`\\.`deleted_at` IS NULL").
		WithArgs(uint(12)).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

	mock.ExpectQuery("SELECT id, code FROM `sys_menu` WHERE \\(id IN \\(\\?\\) AND status = 1\\) AND `sys_menu`\\.`deleted_at` IS NULL").
		WithArgs(uint(99)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "code"}).
			AddRow(99, rbacbiz.ActionPlatformAdminister))

	err := repo.SaveMenuGrants(context.Background(), 12, rbacbiz.PersonalMenuGrantSave{
		MenuIDs: []uint{99},
	})
	if err == nil || !strings.Contains(err.Error(), "不可通过个人菜单") {
		t.Fatalf("expected platform admin menu grant to be rejected, got err=%v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestHasUserMenuCodeChecksBothRoleAndUnexpiredPersonalGrants(t *testing.T) {
	db, mock := platformRoleTestDB(t)
	var capturedSQL string
	if err := db.Callback().Query().After("gorm:query").Register("test:capture_menu_code", func(tx *gorm.DB) {
		capturedSQL = tx.Statement.SQL.String()
	}); err != nil {
		t.Fatal(err)
	}

	mock.ExpectQuery("SELECT count\\(\\*\\) FROM `sys_menu`").
		WithArgs("host:inspection:run", uint(18), uint(18), sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

	ok, err := NewMenuRepo(db).HasUserMenuCode(context.Background(), 18, "host:inspection:run")
	if err != nil || !ok {
		t.Fatalf("expected HasUserMenuCode=true, got ok=%v err=%v", ok, err)
	}
	for _, want := range []string{"sys_role_menu", "sys_user_menu", "sys_user_menu.expires_at IS NULL OR sys_user_menu.expires_at > ?"} {
		if !strings.Contains(capturedSQL, want) {
			t.Errorf("SQL %q missing %q", capturedSQL, want)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
