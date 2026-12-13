package database

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	"github.com/ydcloud-dy/opshub/pkg/agentdb"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Uses disposable source and control databases only. No network is used unless
// both test connection environment variables are explicitly supplied.
func TestPostgreSQLMultipleDatabasesIntegration(t *testing.T) {
	dsn, pgURL := os.Getenv("OPSHUB_PG_TEST_MYSQL_DSN"), os.Getenv("OPSHUB_PG_TEST_POSTGRES_URL")
	if dsn == "" || pgURL == "" {
		t.Skip("set OPSHUB_PG_TEST_MYSQL_DSN and OPSHUB_PG_TEST_POSTGRES_URL for disposable database integration")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	control, _ := db.DB()
	t.Cleanup(func() { _ = control.Close() })
	models := []any{&dbbiz.DatabaseMetadataTask{}, &dbbiz.DatabaseMetadataLease{}, &dbbiz.DatabaseInstance{}, &dbbiz.DatabaseCatalog{}, &dbbiz.DatabaseInstancePermission{}, &dbbiz.DatabaseSchema{}, &dbbiz.DatabaseTable{}, &dbbiz.DatabaseColumn{}, &dbbiz.DatabaseIndex{}, &dbbiz.DatabaseTableRelation{}, &dbbiz.DatabaseSyncJob{}, &dbbiz.DatabaseQueryAudit{}, &dbbiz.DatabaseCapacitySnapshot{}}
	if err := db.AutoMigrate(models...); err != nil {
		t.Fatal(err)
	}
	// Reproduce the pre-upgrade unique key: the migration must remove it.
	if !db.Migrator().HasIndex(&dbbiz.DatabaseSchema{}, "idx_database_schema") {
		if err := db.Exec("CREATE UNIQUE INDEX idx_database_schema ON database_schemas(instance_id, schema_name)").Error; err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		if err := MigrateDatabaseCatalogKeys(db); err != nil {
			t.Fatal(err)
		}
	}
	if db.Migrator().HasIndex(&dbbiz.DatabaseSchema{}, "idx_database_schema") {
		t.Fatal("legacy index still blocks identical schemas in different databases")
	}
	parsed, err := url.Parse(pgURL)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(parsed.Port())
	if port == 0 {
		port = 5432
	}
	password, _ := parsed.User.Password()
	credential := &dbbiz.ConnectionCredential{Username: parsed.User.Username(), Password: password}
	admin, err := sql.Open("pgx", pgURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	quote := func(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }
	prefix := fmt.Sprintf("opshub_multi_%d", time.Now().UnixNano())
	a, b, blocked, aCase := prefix+"_a", prefix+"_B-开发", prefix+"_blocked", prefix+"_A"
	for _, name := range []string{a, b, blocked, aCase} {
		if _, err := admin.Exec("CREATE DATABASE " + quote(name)); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if _, err := admin.Exec("DROP DATABASE IF EXISTS " + quote(name) + " WITH (FORCE)"); err != nil {
				t.Errorf("drop test database: %v", err)
			}
		})
		if name == blocked {
			continue
		}
		connectionURL := *parsed
		connectionURL.Path = "/" + name
		source, err := sql.Open("pgx", connectionURL.String())
		if err != nil {
			t.Fatal(err)
		}
		_, err = source.Exec(`CREATE TABLE public.users(id integer PRIMARY KEY, marker text); CREATE TABLE public.children(id integer PRIMARY KEY, user_id integer REFERENCES public.users(id));`)
		if err == nil {
			_, err = source.Exec("INSERT INTO public.users VALUES (1, $1)", name)
		}
		_ = source.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := admin.Exec("ALTER DATABASE " + quote(blocked) + " ALLOW_CONNECTIONS false"); err != nil {
		t.Fatal(err)
	}
	instanceRepo := NewInstanceRepo(db)
	instance := &dbbiz.DatabaseInstance{Name: prefix, DBType: dbbiz.DBTypePostgreSQL, Host: parsed.Hostname(), Port: port, DefaultDatabase: a, CredentialID: 1, Status: dbbiz.DatabaseInstanceStatusEnabled, ShowAllDatabases: true}
	if err := instanceRepo.Create(context.Background(), instance); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, model := range append(databaseMetadataModels(), &dbbiz.DatabaseMetadataTask{}, &dbbiz.DatabaseCatalog{}, &dbbiz.DatabaseQueryAudit{}, &dbbiz.DatabaseSyncJob{}, &dbbiz.DatabaseCapacitySnapshot{}, &dbbiz.DatabaseInstancePermission{}) {
			_ = db.Unscoped().Where("instance_id = ?", instance.ID).Delete(model).Error
		}
		_ = db.Unscoped().Delete(instance).Error
	})
	uc := dbbiz.NewUseCase(instanceRepo, NewSchemaRepo(db), NewTableRepo(db), NewColumnRepo(db), NewIndexRepo(db), NewTableRelationRepo(db), NewMetadataRepo(db), nil, NewSyncJobRepo(db), NewQueryAuditRepo(db), nil, nil, nil, NewCapacitySnapshotRepo(db), nil, nil,
		func(context.Context, uint) (*dbbiz.ConnectionCredential, error) { return credential, nil },
		func(context.Context) (*dbbiz.DatabaseWritePolicy, error) {
			return &dbbiz.DatabaseWritePolicy{WriteEnabled: true, WriteExplainEnabled: true, DDLEnabled: true, MaxAffectedRows: 10}, nil
		}, nil).WithDatabaseCatalogRepo(NewDatabaseCatalogRepo(db))
	ctx := context.Background()
	catalog, err := uc.ListDatabases(ctx, instance.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, row := range catalog {
		seen[row.DatabaseName] = true
	}
	if !seen[a] || !seen[b] || seen[blocked] || seen["template0"] || seen["template1"] {
		t.Fatalf("unexpected visible catalogs: %v", seen)
	}
	// Listing permission is distinct from PG CONNECT and from actual connectivity.
	role := prefix + "_reader"
	if _, err := admin.Exec("CREATE ROLE " + quote(role) + " LOGIN PASSWORD 'disposable-test-only'"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec("DROP ROLE " + quote(role)); err != nil {
			t.Errorf("drop test role: %v", err)
		}
	})
	if _, err := admin.Exec("REVOKE CONNECT ON DATABASE " + quote(b) + " FROM PUBLIC"); err != nil {
		t.Fatal(err)
	}
	adminCredential := credential
	credential = &dbbiz.ConnectionCredential{Username: role, Password: "disposable-test-only"}
	restrictedCatalog, err := uc.ListDatabases(ctx, instance.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range restrictedCatalog {
		if row.DatabaseName == b {
			t.Fatal("database without CONNECT was shown as available")
		}
	}
	if _, err := uc.ExecuteQuery(ctx, instance.ID, &dbbiz.DatabaseQueryRequest{DatabaseName: b, SQLText: "SELECT current_database()"}, dbbiz.QueryOperator{ID: 7}); err == nil {
		t.Fatal("CONNECT denial silently fell back to an accessible database")
	}
	inventory, initial, err := uc.PostgreSQLDatabaseInventory(ctx, instance.ID, true, true)
	if err != nil || initial != a {
		t.Fatalf("inventory initial database %q: %v", initial, err)
	}
	var foundInitial bool
	for _, row := range inventory.Databases {
		if row.DatabaseName == b || row.DatabaseName == blocked || row.IsTemplate {
			t.Fatalf("inventory exposed an unavailable database: %s", row.DatabaseName)
		}
		if row.DatabaseName == a {
			foundInitial = row.IsInitial && row.SizeBytes != nil && *row.SizeBytes > 0 && row.Connections != nil
		}
	}
	if !foundInitial {
		t.Fatal("initial database with current size and connections missing from inventory")
	}
	limited, err := agentdb.OpenPostgreSQL(parsed.Host, a, role, credential.Password, false)
	if err != nil {
		t.Fatal(err)
	}
	defer limited.Close()
	var sampler agentdb.PostgreSQLPerformanceSampler
	start := time.Now()
	fullStats, fullAt := sampler.Sample(ctx, admin, parsed.Host, start, 10*time.Second)
	limitedStats, limitedAt := sampler.Sample(ctx, limited, parsed.Host, start, 10*time.Second)
	if fullStats.Status != agentdb.StatusOK || limitedStats.Status != agentdb.StatusOK || fullAt.IsZero() || !fullAt.Equal(limitedAt) || fullStats.Identity != limitedStats.Identity {
		t.Fatalf("same node through separate databases and logins did not share a sample: %s at %s, %s at %s", fullStats.Status, fullAt, limitedStats.Status, limitedAt)
	}
	if _, ok := fullStats.Counters["connections"]; !ok {
		t.Fatal("full session count missing for privileged login")
	}
	if _, ok := limitedStats.Counters["connections"]; ok {
		t.Fatal("shared sample exposed privileged session statistics to limited login")
	}
	credential = adminCredential
	if _, err := admin.Exec("GRANT CONNECT ON DATABASE " + quote(b) + " TO PUBLIC"); err != nil {
		t.Fatal(err)
	}
	if _, err := uc.ListDatabases(ctx, instance.ID, true); err != nil {
		t.Fatal(err)
	}
	ctxA := dbbiz.WithDatabaseTarget(ctx, dbbiz.DatabaseTarget{InstanceID: instance.ID, DatabaseName: a})
	ctxB := dbbiz.WithDatabaseTarget(ctx, dbbiz.DatabaseTarget{InstanceID: instance.ID, DatabaseName: b})
	ctxCase := dbbiz.WithDatabaseTarget(ctx, dbbiz.DatabaseTarget{InstanceID: instance.ID, DatabaseName: aCase})
	legacy := &dbbiz.DatabaseSchema{InstanceID: instance.ID, SchemaName: "public"}
	if err := db.Create(legacy).Error; err != nil {
		t.Fatal(err)
	}
	for _, target := range []context.Context{ctxB, ctxA, ctxCase, ctxA} {
		if _, err := uc.SyncMetadata(target, instance.ID); err != nil {
			t.Fatal(err)
		}
	}
	var legacyCount int64
	if err := db.Model(&dbbiz.DatabaseSchema{}).Where("instance_id = ? AND database_name = ''", instance.ID).Count(&legacyCount).Error; err != nil || legacyCount != 0 {
		t.Fatalf("legacy snapshot was not retired: count=%d err=%v", legacyCount, err)
	}
	for _, target := range []context.Context{ctxA, ctxB, ctxCase} {
		name := dbbiz.DatabaseNameForInstance(target, instance.ID)
		schemas, err := uc.ListSchemas(target, instance.ID)
		if err != nil || len(schemas) == 0 || schemas[0].DatabaseName != name {
			t.Fatalf("scoped schemas: %v %v", schemas, err)
		}
		tables, err := uc.ListTables(target, instance.ID, "public")
		if err != nil || len(tables) != 2 {
			t.Fatalf("scoped tables: %v %v", tables, err)
		}
		ddl, err := uc.GetTableDDL(target, instance.ID, "public", "users")
		if err != nil || ddl.DatabaseName != name {
			t.Fatalf("DDL target: %+v %v", ddl, err)
		}
		dictionary, err := uc.ExportTableDictionary(target, instance.ID, "public", "users", dbbiz.QueryOperator{ID: 7})
		if err != nil || dictionary.DatabaseName != name || len(dictionary.Rows) != 2 {
			t.Fatalf("dictionary target: %+v %v", dictionary, err)
		}
	}
	// Requests from concurrent editors must not share a mutable default database.
	var wg sync.WaitGroup
	for _, name := range []string{a, b, a, b} {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			result, err := uc.ExecuteQuery(ctx, instance.ID, &dbbiz.DatabaseQueryRequest{DatabaseName: name, SchemaName: "public", SQLText: "SELECT current_database() AS db, marker FROM public.users", Limit: 10}, dbbiz.QueryOperator{ID: 7})
			if err != nil {
				t.Error(err)
				return
			}
			if result.DatabaseName != name || len(result.Rows) != 1 || result.Rows[0]["db"] != name || result.Rows[0]["marker"] != name {
				t.Errorf("query crossed database: %+v", result)
			}
		}(name)
	}
	wg.Wait()
	for _, run := range []func(context.Context, uint, *dbbiz.DatabaseQueryRequest, dbbiz.QueryOperator) (*dbbiz.DatabaseQueryResultVO, error){uc.ExportQuery, uc.ExplainQuery} {
		result, err := run(ctx, instance.ID, &dbbiz.DatabaseQueryRequest{DatabaseName: b, SchemaName: "public", SQLText: "SELECT marker FROM public.users", Limit: 10}, dbbiz.QueryOperator{ID: 7})
		if err != nil || result.DatabaseName != b {
			t.Fatalf("export/explain target: %+v %v", result, err)
		}
	}
	write, err := uc.ExecuteWriteQuery(ctx, instance.ID, &dbbiz.DatabaseWriteExecuteRequest{DatabaseName: b, SchemaName: "public", SQLText: "UPDATE public.users SET marker = 'changed' WHERE id = 1", Confirmed: true, Reason: "integration"}, dbbiz.QueryOperator{ID: 7})
	if err != nil || write.DatabaseName != b {
		t.Fatalf("write target: %+v %v", write, err)
	}
	ddl, err := uc.ExecuteDDLQuery(ctx, instance.ID, &dbbiz.DatabaseWriteExecuteRequest{DatabaseName: b, SchemaName: "public", SQLText: "CREATE TABLE public.only_b(id integer)", Confirmed: true, Reason: "integration"}, dbbiz.QueryOperator{ID: 7})
	if err != nil || ddl.DatabaseName != b {
		t.Fatalf("DDL execution: %+v %v", ddl, err)
	}
	result, err := uc.ExecuteQuery(ctx, instance.ID, &dbbiz.DatabaseQueryRequest{SQLText: "SELECT current_database() AS db, marker FROM public.users", Limit: 10}, dbbiz.QueryOperator{ID: 7})
	if err != nil || result.Rows[0]["db"] != a || result.Rows[0]["marker"] != a {
		t.Fatalf("legacy default changed: %+v %v", result, err)
	}
	if _, err := uc.ExecuteQuery(ctx, instance.ID, &dbbiz.DatabaseQueryRequest{DatabaseName: blocked, SQLText: "SELECT 1"}, dbbiz.QueryOperator{ID: 7}); err == nil {
		t.Fatal("unavailable target silently fell back")
	}
	if _, err := uc.SyncMetadata(dbbiz.WithDatabaseTarget(ctx, dbbiz.DatabaseTarget{InstanceID: instance.ID, DatabaseName: blocked}), instance.ID); err == nil {
		t.Fatal("unavailable database sync succeeded")
	}
	if _, err := admin.Exec("ALTER DATABASE " + quote(b) + " ALLOW_CONNECTIONS false"); err != nil {
		t.Fatal(err)
	}
	if _, err := uc.SyncMetadata(ctxB, instance.ID); err == nil {
		t.Fatal("failed connection unexpectedly replaced metadata")
	}
	if tables, err := uc.ListTables(ctxB, instance.ID, "public"); err != nil || len(tables) != 2 {
		t.Fatalf("failed sync removed last successful snapshot: %v %v", tables, err)
	}
	var failedCatalog dbbiz.DatabaseCatalog
	if err := db.Where("instance_id = ? AND database_name = ?", instance.ID, b).First(&failedCatalog).Error; err != nil || failedCatalog.SyncStatus != "failed" || failedCatalog.LastSyncAt == nil {
		t.Fatalf("missing failure status or old timestamp: %+v %v", failedCatalog, err)
	}
	if _, err := admin.Exec("ALTER DATABASE " + quote(b) + " ALLOW_CONNECTIONS true"); err != nil {
		t.Fatal(err)
	}
	saved, err := instanceRepo.GetByID(ctx, instance.ID)
	if err != nil || saved.DefaultDatabase != a || saved.ConnectionDatabase != "" {
		t.Fatalf("request modified saved instance: %+v %v", saved, err)
	}
	var count int64
	if err := db.Model(&dbbiz.DatabaseQueryAudit{}).Where("instance_id = ? AND database_name = ?", instance.ID, b).Count(&count).Error; err != nil || count < 4 {
		t.Fatalf("missing database in audit count=%d err=%v", count, err)
	}
	// Actual MySQL filtering must happen before count and pagination.
	for _, statement := range []string{
		"CREATE TABLE IF NOT EXISTS credentials (id bigint PRIMARY KEY, username varchar(100))",
		"CREATE TABLE IF NOT EXISTS sys_role (id bigint PRIMARY KEY, code varchar(100), status int, deleted_at datetime NULL)",
		"CREATE TABLE IF NOT EXISTS sys_user_role (user_id bigint, role_id bigint)",
		"REPLACE INTO credentials VALUES (1, 'postgres')",
		"REPLACE INTO sys_role VALUES (991, 'pg_test', 1, NULL)",
		"DELETE FROM sys_user_role WHERE user_id = 991",
		"INSERT INTO sys_user_role VALUES (991, 991)",
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	grant := &dbbiz.DatabaseInstancePermission{RoleID: 991, InstanceID: instance.ID, Permissions: dbbiz.DatabasePermissionView, DatabaseScope: "selected", DatabaseNames: strconv.Quote(b)}
	grant.DatabaseNames = "[" + grant.DatabaseNames + "]"
	if err := NewDatabasePermissionRepo(db).Upsert(ctx, grant); err != nil {
		t.Fatal(err)
	}
	access := dbbiz.WithDatabaseAuditAccess(ctx, dbbiz.DatabaseAuditAccess{UserID: 991, Required: dbbiz.DatabasePermissionView})
	audits, total, err := NewQueryAuditRepo(db).List(access, &dbbiz.DatabaseQueryAuditListRequest{InstanceID: instance.ID, PageSize: 100})
	if err != nil || total == 0 {
		t.Fatalf("scoped audit query: total=%d err=%v", total, err)
	}
	for _, audit := range audits {
		if audit.DatabaseName != b {
			t.Fatalf("leaked audit from %q", audit.DatabaseName)
		}
	}
	compat := dbbiz.WithDatabaseAuditAccess(ctx, dbbiz.DatabaseAuditAccess{UserID: 991, Required: dbbiz.DatabasePermissionView, Compatibility: true})
	audits, _, err = NewQueryAuditRepo(db).List(compat, &dbbiz.DatabaseQueryAuditListRequest{InstanceID: instance.ID, PageSize: 100})
	if err != nil {
		t.Fatal(err)
	}
	for _, audit := range audits {
		if audit.DatabaseName != a {
			t.Fatalf("compat mode broadened access: %q", audit.DatabaseName)
		}
	}
	for _, target := range []context.Context{ctxA, ctxB} {
		result, err := uc.CollectCapacitySnapshotForUser(target, instance.ID, dbbiz.QueryOperator{ID: 7})
		if err != nil || result.DatabaseName != dbbiz.DatabaseNameForInstance(target, instance.ID) {
			t.Fatalf("capacity collection crossed databases: %+v %v", result, err)
		}
	}
	capacity := NewCapacitySnapshotRepo(db)
	for _, target := range []context.Context{ctxA, ctxB, ctx} {
		want := dbbiz.DatabaseNameForInstance(target, instance.ID)
		if want == "" {
			want = a
		}
		latest, err := capacity.LatestInstance(target, instance.ID)
		if err != nil || latest.DatabaseName != want {
			t.Fatalf("capacity selected %q: %+v %v", want, latest, err)
		}
	}
	if rows, err := capacity.ListInstanceTrend(dbbiz.WithDatabaseTarget(access, dbbiz.DatabaseTarget{InstanceID: instance.ID, DatabaseName: a}), instance.ID, time.Time{}); err != nil || len(rows) != 0 {
		t.Fatalf("capacity leaked ungranted database: %+v %v", rows, err)
	}
	if rows, err := capacity.ListInstanceTrend(compat, instance.ID, time.Time{}); err != nil || len(rows) != 1 || rows[0].DatabaseName != a {
		t.Fatalf("compatibility capacity scope: %+v %v", rows, err)
	}
	verifyPostgreSQLWorkbench(t, db, admin, parsed, uc, instance, a, b, blocked)
	// Recreating a database under the same name must invalidate its old objects.
	if _, err := admin.Exec("DROP DATABASE " + quote(b) + " WITH (FORCE)"); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec("CREATE DATABASE " + quote(b)); err != nil {
		t.Fatal(err)
	}
	if _, err := uc.ListDatabases(ctx, instance.ID, true); err != nil {
		t.Fatal(err)
	}
	if tables, err := uc.ListTables(ctxB, instance.ID, "public"); err != nil || len(tables) != 0 {
		t.Fatalf("recreated database kept old tables: %+v %v", tables, err)
	}
	if _, err := admin.Exec("DROP DATABASE " + quote(aCase) + " WITH (FORCE)"); err != nil {
		t.Fatal(err)
	}
	if _, err := uc.ListDatabases(ctx, instance.ID, true); err != nil {
		t.Fatal(err)
	}
	if tables, err := uc.ListTables(ctxCase, instance.ID, "public"); err != nil || len(tables) != 0 {
		t.Fatalf("removed database kept an orphaned snapshot: %+v %v", tables, err)
	}
}
