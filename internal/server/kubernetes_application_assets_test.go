package server

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	systembiz "github.com/ydcloud-dy/opshub/internal/biz/system"
	rbacdata "github.com/ydcloud-dy/opshub/internal/data/rbac"
	k8smodel "github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestApplicationAssetIdentityAndStatus(t *testing.T) {
	meta := applicationAssetMetadata{ID: 7, CreatedAt: time.Unix(100, 0)}
	first := applicationAssetIdentity("host", meta)
	if first == applicationAssetIdentity("database", meta) {
		t.Fatal("kind not bound")
	}
	meta.CreatedAt = meta.CreatedAt.Add(time.Second)
	if first == applicationAssetIdentity("host", meta) {
		t.Fatal("recreated asset identity reused")
	}
	if evidenceRecordStatus("SECRET SQL") != "unknown" || evidenceRecordStatus("SUCCESS") != "succeeded" {
		t.Fatal("unbounded status")
	}
	resolution, err := (&applicationAssetResolver{}).Resolve(context.Background(), 0, k8smodel.ExternalAssetRef{Kind: "host", ID: 7})
	if err != nil || resolution.Status != "forbidden" || resolution.Ref.ID != 0 {
		t.Fatal("anonymous identity exposed")
	}
}

func applicationAssetsMySQL(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("OPSHUB_RESOURCE_OPERATION_MYSQL_DSN")
	if dsn == "" {
		t.Skip("disposable MySQL not configured")
	}
	cfg, err := mysqldriver.ParseDSN(dsn)
	if err != nil || cfg.DBName != "opshub_roadmap_test" {
		t.Fatal("refusing non-test database")
	}
	cfg.ParseTime, cfg.Loc = true, time.UTC
	db, err := gorm.Open(mysql.Open(cfg.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal("could not open disposable MySQL")
	}
	sqlDB, _ := db.DB()
	t.Cleanup(func() { _ = sqlDB.Close() })
	var actual string
	if err := db.Raw("SELECT DATABASE()").Scan(&actual).Error; err != nil || actual != "opshub_roadmap_test" {
		t.Fatal("database identity mismatch")
	}
	ddls := []string{
		"CREATE TABLE IF NOT EXISTS sys_config (id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY, `key` VARCHAR(100) UNIQUE, value TEXT, deleted_at DATETIME NULL)",
		"CREATE TABLE IF NOT EXISTS credentials (id BIGINT UNSIGNED PRIMARY KEY, username VARCHAR(100))",
		"CREATE TABLE IF NOT EXISTS sys_user (id BIGINT UNSIGNED PRIMARY KEY,status INT NOT NULL,deleted_at DATETIME NULL)",
		"CREATE TABLE IF NOT EXISTS sys_role (id BIGINT UNSIGNED PRIMARY KEY,code VARCHAR(50),status INT NOT NULL,deleted_at DATETIME NULL)",
		"CREATE TABLE IF NOT EXISTS sys_user_role (user_id BIGINT UNSIGNED,role_id BIGINT UNSIGNED,PRIMARY KEY(user_id,role_id))",
		"CREATE TABLE IF NOT EXISTS sys_menu (id BIGINT UNSIGNED PRIMARY KEY,code VARCHAR(100),status INT,deleted_at DATETIME NULL)",
		"CREATE TABLE IF NOT EXISTS sys_role_menu (role_id BIGINT UNSIGNED,menu_id BIGINT UNSIGNED,PRIMARY KEY(role_id,menu_id))",
		"CREATE TABLE IF NOT EXISTS sys_user_menu (user_id BIGINT UNSIGNED,menu_id BIGINT UNSIGNED,expires_at DATETIME NULL,remark VARCHAR(255) DEFAULT '',created_at DATETIME NULL,updated_at DATETIME NULL,PRIMARY KEY(user_id,menu_id))",
		"CREATE TABLE IF NOT EXISTS hosts (id BIGINT UNSIGNED PRIMARY KEY,name VARCHAR(100),group_id BIGINT UNSIGNED,created_at DATETIME(6),deleted_at DATETIME NULL)",
		"CREATE TABLE IF NOT EXISTS asset_group (id BIGINT UNSIGNED PRIMARY KEY,parent_id BIGINT UNSIGNED,deleted_at DATETIME NULL)",
		"CREATE TABLE IF NOT EXISTS sys_role_asset_permission (id BIGINT UNSIGNED PRIMARY KEY,role_id BIGINT UNSIGNED,asset_group_id BIGINT UNSIGNED,host_ids JSON,permissions BIGINT UNSIGNED,include_children BOOLEAN NOT NULL DEFAULT FALSE,deleted_at DATETIME NULL)",
		"CREATE TABLE IF NOT EXISTS sys_user_asset_permission (id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,user_id BIGINT UNSIGNED,scope_type VARCHAR(20) NOT NULL DEFAULT 'group',asset_group_id BIGINT UNSIGNED DEFAULT 0,host_ids JSON,permissions BIGINT UNSIGNED,include_children BOOLEAN NOT NULL DEFAULT FALSE,expires_at DATETIME NULL,remark VARCHAR(255) DEFAULT '',created_at DATETIME NULL,updated_at DATETIME NULL,deleted_at DATETIME NULL)",
	}
	for _, table := range []string{"database_instances"} {
		ddls = append(ddls, "CREATE TABLE IF NOT EXISTS "+table+" (id BIGINT UNSIGNED PRIMARY KEY,name VARCHAR(100),created_at DATETIME(6),deleted_at DATETIME NULL,db_type VARCHAR(50) DEFAULT 'mysql',credential_id BIGINT UNSIGNED,default_database VARCHAR(150))")
	}
	for _, table := range []string{"database_instance_permissions"} {
		ddls = append(ddls, "CREATE TABLE IF NOT EXISTS "+table+" (id BIGINT UNSIGNED PRIMARY KEY,role_id BIGINT UNSIGNED,instance_id BIGINT UNSIGNED,permissions BIGINT UNSIGNED,deleted_at DATETIME NULL,database_scope VARCHAR(20) DEFAULT 'default',database_names TEXT)")
	}
	for _, table := range []string{"database_query_audits", "asset_host_inspection_reports"} {
		ddls = append(ddls, "CREATE TABLE IF NOT EXISTS "+table+" (id BIGINT UNSIGNED PRIMARY KEY,instance_id BIGINT UNSIGNED,host_id BIGINT UNSIGNED,status VARCHAR(100),created_at DATETIME(6),deleted_at DATETIME NULL,private_payload TEXT,database_name VARCHAR(150) DEFAULT '')")
	}
	for _, ddl := range ddls {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func TestApplicationAssetsMySQLPermissionsIdentityEvidence(t *testing.T) {
	db := applicationAssetsMySQL(t)
	ctx := context.Background()
	base := uint(time.Now().UnixNano()%1_000_000_000) + 8_000_000_000
	now := time.Now().UTC().Truncate(time.Second)
	insert := func(table string, values map[string]any) {
		t.Helper()
		if err := db.Table(table).Create(values).Error; err != nil {
			t.Fatal(err)
		}
	}
	update := func(table, column string, value any) {
		t.Helper()
		if err := db.Table(table).Where("id = ?", base).Update(column, value).Error; err != nil {
			t.Fatal(err)
		}
	}
	allTables := []string{"sys_user", "sys_role", "sys_menu", "hosts", "asset_group", "sys_role_asset_permission", "database_instances", "database_instance_permissions", "database_query_audits", "asset_host_inspection_reports"}
	t.Cleanup(func() {
		for _, table := range allTables {
			db.Exec("DELETE FROM "+table+" WHERE id >= ? AND id < ?", base, base+1000)
		}
		db.Exec("DELETE FROM sys_user_role WHERE user_id = ?", base)
		db.Exec("DELETE FROM sys_role_menu WHERE role_id = ?", base)
	})
	insert("sys_user", map[string]any{"id": base, "status": 1})
	insert("sys_role", map[string]any{"id": base, "code": "evidence-viewer", "status": 1})
	insert("sys_user_role", map[string]any{"user_id": base, "role_id": base})
	codes := []string{"database:instance:view", "database:diagnosis:view", "database:audit:view"}
	for i, code := range codes {
		id := base + uint(i)
		insert("sys_menu", map[string]any{"id": id, "code": code, "status": 1})
		insert("sys_role_menu", map[string]any{"role_id": base, "menu_id": id})
	}
	for _, table := range []string{"hosts", "database_instances"} {
		values := map[string]any{"id": base, "name": "asset-canary", "created_at": now.Add(-time.Hour)}
		if table == "hosts" {
			values["group_id"] = base + 1
		}
		insert(table, values)
	}
	for _, table := range []string{"database_instance_permissions"} {
		insert(table, map[string]any{"id": base, "role_id": base, "instance_id": base, "permissions": 1023})
	}
	insert("asset_group", map[string]any{"id": base})
	insert("asset_group", map[string]any{"id": base + 1, "parent_id": base})
	insert("asset_group", map[string]any{"id": base + 2})
	insert("asset_group", map[string]any{"id": base + 3})
	insert("sys_role_asset_permission", map[string]any{"id": base, "role_id": base, "asset_group_id": base, "host_ids": "[]", "permissions": 1})
	resolver := &applicationAssetResolver{db: db}
	direct, err := resolver.Resolve(ctx, base, k8smodel.ExternalAssetRef{Kind: "host", ID: base})
	if err != nil || direct.Status != "forbidden" {
		t.Fatalf("legacy grant included a child group: %+v %v", direct, err)
	}
	assetPermissions := rbacdata.NewAssetPermissionRepo(db)
	checkParentChange := func(groupID, newParentID uint, want bool) {
		t.Helper()
		allowed, err := assetPermissions.CanChangeGroupParent(ctx, base, groupID, newParentID)
		if err != nil || allowed != want {
			t.Fatalf("change parent of %d to %d = %t, %v, want %t", groupID, newParentID, allowed, err, want)
		}
	}
	checkParentChange(base+1, base+2, true)
	update("sys_role_asset_permission", "include_children", true)
	checkParentChange(base+1, base+2, false)
	checkParentChange(base+2, base+1, false)
	checkParentChange(base+2, base+3, true)
	checkParentChange(base+1, base, true)
	for _, table := range []string{"database_query_audits", "asset_host_inspection_reports"} {
		insert(table, map[string]any{"id": base, "instance_id": base, "host_id": base, "status": "success", "created_at": now.Add(-time.Minute), "private_payload": "PRIVATE-SQL-CREDENTIAL-CANARY"})
		insert(table, map[string]any{"id": base + 1, "instance_id": base, "host_id": base, "status": "failed", "created_at": now.Add(-2 * time.Hour), "private_payload": "OLD-ASSET-RECORD"})
	}
	window := k8smodel.EvidenceWindow{From: now.Add(-3 * time.Hour), To: now}
	refs := map[string]k8smodel.ExternalAssetRef{}
	findSource := func(sources []k8smodel.EvidenceSourceResult, name string) k8smodel.EvidenceSourceResult {
		t.Helper()
		for _, source := range sources {
			if source.Source == name {
				return source
			}
		}
		t.Fatalf("source %s absent: %#v", name, sources)
		return k8smodel.EvidenceSourceResult{}
	}
	for _, kind := range []string{"host", "database"} {
		result, err := resolver.Resolve(ctx, base, k8smodel.ExternalAssetRef{Kind: kind, ID: base})
		if err != nil || result.Status != "ready" || result.Ref.Identity == "" {
			t.Fatalf("preview %s failed: %+v %v", kind, result, err)
		}
		refs[kind] = result.Ref
		evidence, err := resolver.Evidence(ctx, base, result.Ref, window)
		if err != nil {
			t.Fatal(err)
		}
		records := findSource(evidence, kind+"-records")
		if records.Status != "available" || len(records.Items) != 1 || records.Items[0].EventTime != nil || records.Items[0].ReceivedAt == nil || records.Items[0].TimeBasis != "record_created_at" {
			t.Fatalf("invalid evidence %s: %+v", kind, records)
		}
		data, _ := json.Marshal(evidence)
		if strings.Contains(string(data), "PRIVATE-SQL") || strings.Contains(string(data), "OLD-ASSET") {
			t.Fatal("private or previous identity data leaked")
		}
	}
	t.Run("database evidence follows strict catalogue permissions", func(t *testing.T) {
		tx := db.Begin()
		if tx.Error != nil {
			t.Fatal(tx.Error)
		}
		t.Cleanup(func() { tx.Rollback() })
		exec := func(statement string, args ...any) {
			t.Helper()
			if err := tx.Exec(statement, args...).Error; err != nil {
				t.Fatal(err)
			}
		}
		setMode := func(mode string) {
			exec("INSERT INTO sys_config (`key`, value) VALUES (?, ?) ON DUPLICATE KEY UPDATE value = VALUES(value), deleted_at = NULL", systembiz.ConfigKeyDatabaseInstancePermissionMode, mode)
		}
		exec("UPDATE database_instances SET db_type = 'postgresql', default_database = 'app' WHERE id = ?", base)
		exec("UPDATE database_instance_permissions SET database_scope = 'selected', database_names = ? WHERE id = ?", `["reports"]`, base)
		exec("UPDATE database_query_audits SET database_name = 'reports' WHERE id = ?", base)
		exec("INSERT INTO database_query_audits (id, instance_id, database_name, status, created_at) VALUES (?, ?, 'private', 'failed', ?), (?, ?, '', 'pending', ?)", base+2, base, now.Add(-time.Minute), base+3, base, now.Add(-time.Minute))
		scopedResolver := &applicationAssetResolver{db: tx}
		for _, tt := range []struct {
			mode string
			want int
		}{
			{"compat", 3},
			{"open_compat", 3},
			{"whitelist", 1},
		} {
			setMode(tt.mode)
			evidence, err := scopedResolver.Evidence(ctx, base, refs["database"], window)
			if err != nil {
				t.Fatal(err)
			}
			records := findSource(evidence, "database-records")
			if records.Status != "available" || len(records.Items) != tt.want || records.Truncated {
				t.Fatalf("mode %s: expected %d permitted audit records, got %+v", tt.mode, tt.want, records)
			}
			if tt.mode == "whitelist" && records.Items[0].Link.Query["recordId"] != strconv.FormatUint(uint64(base), 10) {
				t.Fatalf("returned unauthorised database evidence: %+v", records.Items[0])
			}
		}
		// Keep the instance permission bit while revoking the only allowed database.
		var scopeRevoked atomic.Bool
		callback := "test:evidence_catalogue_revoke"
		if err := db.Callback().Query().After("gorm:query").Register(callback, func(query *gorm.DB) {
			if query.Statement.Table == "database_query_audits" && scopeRevoked.CompareAndSwap(false, true) {
				exec("UPDATE database_instance_permissions SET database_names = ? WHERE id = ?", `["other"]`, base)
			}
		}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Callback().Query().Remove(callback) })
		evidence, err := scopedResolver.Evidence(ctx, base, refs["database"], window)
		if err != nil {
			t.Fatal(err)
		}
		records := findSource(evidence, "database-records")
		if !scopeRevoked.Load() || records.Status != "empty" || len(records.Items) != 0 {
			t.Fatalf("catalogue revocation after read leaked records: %+v", records)
		}
	})

	// Disabled roles and users cannot benefit from previously granted object/menu permissions.
	update("sys_role", "status", 0)
	for _, ref := range refs {
		result, _ := resolver.Resolve(ctx, base, ref)
		if result.Status != "forbidden" || result.DisplayName != "" || result.Ref.ID != 0 {
			t.Fatal("disabled role leaked identity", result)
		}
	}
	update("sys_role", "status", 1)
	update("sys_user", "status", 0)
	result, _ := resolver.Resolve(ctx, base, refs["host"])
	if result.Status != "forbidden" {
		t.Fatal("disabled user permitted")
	}
	update("sys_user", "status", 1)
	// IDs are insufficient after deletion/recreation.
	update("hosts", "created_at", now)
	result, _ = resolver.Resolve(ctx, base, refs["host"])
	if result.Status != "stale" || result.DisplayName != "" || result.Ref.ID != 0 {
		t.Fatal("recreated host silently rebound")
	}
	update("hosts", "created_at", now.Add(-time.Hour))
	// A specific host list excludes other hosts, even in an allowed asset group.
	update("sys_role_asset_permission", "host_ids", "[1]")
	result, _ = resolver.Resolve(ctx, base, refs["host"])
	if result.Status != "forbidden" {
		t.Fatal("host list bypass")
	}
	update("sys_role_asset_permission", "host_ids", "[]")
	// Revoke view role after the database read: no collected identity or evidence survives.
	var revoked atomic.Bool
	callbackName := "test:evidence_revoke"
	if err := db.Callback().Query().After("gorm:query").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement.Table == "database_query_audits" && revoked.CompareAndSwap(false, true) {
			db.Table("sys_role").Where("id = ?", base).Update("status", 0)
		}
	}); err != nil {
		t.Fatal(err)
	}
	evidence, err := resolver.Evidence(ctx, base, refs["database"], window)
	db.Callback().Query().Remove(callbackName)
	if err != nil || !revoked.Load() || len(evidence) != 1 || evidence[0].Status != "forbidden" || len(evidence[0].Items) != 0 || evidence[0].Link != nil {
		t.Fatalf("post-read revocation failed: %+v %v", evidence, err)
	}
	update("sys_role", "status", 1)
	// Truncation is explicit and unrelated large result sets remain bounded.
	for i := 2; i < 104; i++ {
		insert("asset_host_inspection_reports", map[string]any{"id": base + uint(i), "host_id": base, "status": "success", "created_at": now.Add(-time.Minute)})
	}
	evidence, err = resolver.Evidence(ctx, base, refs["host"], window)
	records := findSource(evidence, "host-records")
	if err != nil || !records.Truncated || len(records.Items) != 100 {
		t.Fatal("unbounded or unmarked truncation")
	}
	if _, err := resolver.Evidence(ctx, base, refs["host"], k8smodel.EvidenceWindow{From: now.Add(-25 * time.Hour), To: now}); err == nil {
		t.Fatal("unbounded evidence window")
	}
}
