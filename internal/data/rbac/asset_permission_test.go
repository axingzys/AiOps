package rbac

import (
	"context"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/ydcloud-dy/opshub/internal/biz/rbac"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestGetUserAccessibleHostIDsWithPermissionTreatsJSONNullAsAllHosts(t *testing.T) {
	var capturedSQL string
	db, err := gorm.Open(mysql.New(mysql.Config{
		DSN:                       "gorm:gorm@tcp(localhost:9910)/gorm?charset=utf8&parseTime=True&loc=Local",
		SkipInitializeWithVersion: true,
	}), &gorm.Config{
		DryRun:                 true,
		DisableAutomaticPing:   true,
		SkipDefaultTransaction: true,
	})
	if err != nil {
		t.Fatalf("gorm.Open() error = %v", err)
	}
	if err := db.Callback().Query().After("gorm:query").Register("test:capture_host_permission_query", func(tx *gorm.DB) {
		capturedSQL = tx.Statement.SQL.String()
	}); err != nil {
		t.Fatalf("register callback error = %v", err)
	}

	repo := &assetPermissionRepo{db: db}
	if _, err := repo.GetUserAccessibleHostIDsWithPermission(context.Background(), 7, rbac.PermissionFile|rbac.PermissionTerminal); err != nil {
		t.Fatalf("GetUserAccessibleHostIDsWithPermission() error = %v", err)
	}

	if !strings.Contains(capturedSQL, "JSON_TYPE(p.host_ids) = 'NULL'") {
		t.Fatalf("sql = %q, want legacy JSON null to be treated as whole-group permission", capturedSQL)
	}
	for _, clause := range []string{
		"r.status = 1 AND r.deleted_at IS NULL",
		"u.status = 1 AND u.deleted_at IS NULL",
		"sys_user_asset_permission AS up",
		"up.expires_at IS NULL OR up.expires_at > ?",
		"JOIN asset_group AS child ON child.parent_id = scope.group_id AND child.deleted_at IS NULL",
		"WHERE scope.recursive_grant = 1",
		"HAVING (BIT_OR(p.permissions) & ?) = ?",
	} {
		if !strings.Contains(capturedSQL, clause) {
			t.Errorf("sql = %q, missing %q", capturedSQL, clause)
		}
	}
}

func TestGetUserHostPermissionMasksUsesOneScopedPageQuery(t *testing.T) {
	conn, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: conn, SkipInitializeWithVersion: true}), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	var query string
	if err := db.Callback().Query().After("gorm:query").Register("test:capture_page_masks", func(tx *gorm.DB) {
		query = tx.Statement.SQL.String()
	}); err != nil {
		t.Fatal(err)
	}
	mock.ExpectQuery(`SELECT h\.id, CASE WHEN EXISTS .*BIT_OR\(p\.permissions\).* LEFT JOIN .* h\.id IN \(\?,\?\).*`).
		WithArgs(
			uint(7), "admin", rbac.PermissionAll,
			uint(7), uint(7), sqlmock.AnyArg(), uint(7), uint(7), sqlmock.AnyArg(),
			uint(13), uint(17),
		).
		WillReturnRows(sqlmock.NewRows([]string{"id", "permissions"}).
			AddRow(13, rbac.PermissionView|rbac.PermissionTerminal).
			AddRow(17, 128))

	masks, err := NewAssetPermissionRepo(db).GetUserHostPermissionMasks(context.Background(), 7, []uint{13, 17})
	if err != nil || len(masks) != 2 || masks[13] != rbac.PermissionView|rbac.PermissionTerminal || masks[17] != 0 {
		t.Fatalf("page masks = %v, err = %v", masks, err)
	}
	for _, clause := range []string{
		"r.status = 1 AND r.deleted_at IS NULL",
		"u.status = 1 AND u.deleted_at IS NULL",
		"sys_user_asset_permission AS up",
		"p.direct_hosts = 1 AND JSON_CONTAINS(p.host_ids, CAST(h.id AS JSON))",
		"WHERE scope.recursive_grant = 1",
		"p.group_id = h.group_id",
		assetGrantIncludesHost,
		"h.deleted_at IS NULL",
	} {
		if !strings.Contains(query, clause) {
			t.Errorf("query = %q, missing %q", query, clause)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
