package database

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"log"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func verifyPostgreSQLWorkbench(t *testing.T, control *gorm.DB, admin *sql.DB, parsed *url.URL, uc *dbbiz.UseCase, instance *dbbiz.DatabaseInstance, a, b, blocked string) {
	t.Helper()
	ctx := context.Background()
	repo := NewMetadataTaskRepo(control)
	t.Run("empty queue polling does not emit error logs", func(t *testing.T) {
		var output bytes.Buffer
		recording := logger.New(log.New(&output, "", 0), logger.Config{LogLevel: logger.Info, SlowThreshold: 5 * time.Second})
		quiet := NewMetadataTaskRepo(control.Session(&gorm.Session{Logger: recording}))
		task, err := quiet.Claim(ctx)
		if err != nil || task != nil {
			t.Fatalf("empty claim: %+v %v", task, err)
		}
		if output.Len() != 0 {
			t.Fatalf("empty queue produced log noise: %s", output.String())
		}
	})
	uc.WithMetadataTasks(repo, nil)
	defer uc.WithMetadataTasks(nil, nil)
	dbURL := *parsed
	dbURL.Path = "/" + b
	source, err := sql.Open("pgx", dbURL.String())
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	for _, stmt := range []string{
		`CREATE SCHEMA "多 空格"`,
		`CREATE TABLE "多 空格"."O'Quoted" (id bigint PRIMARY KEY, value text)`,
		`CREATE FUNCTION public.overloaded(integer) RETURNS integer LANGUAGE sql AS 'SELECT $1'`,
		`CREATE FUNCTION public.overloaded(text) RETURNS text LANGUAGE sql AS 'SELECT $1'`,
		`CREATE SEQUENCE "多 空格".seq START 17 INCREMENT 3`,
		`CREATE VIEW "多 空格".v AS SELECT * FROM "多 空格"."O'Quoted"`,
	} {
		if _, err := source.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	target := dbbiz.WithDatabaseTarget(ctx, dbbiz.DatabaseTarget{InstanceID: instance.ID, DatabaseName: b})
	t.Run("lazy catalog objects and exact names", func(t *testing.T) {
		schemas, err := uc.BrowsePostgreSQL(target, instance.ID, dbbiz.PostgreSQLBrowseRequest{Kind: "schemas"})
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range schemas.Items {
			if s.Name == "pg_catalog" {
				t.Fatal("system schema shown by default")
			}
		}
		systems, err := uc.BrowsePostgreSQL(target, instance.ID, dbbiz.PostgreSQLBrowseRequest{Kind: "schemas", Search: "pg_catalog", ShowSystem: true})
		if err != nil || len(systems.Items) != 1 {
			t.Fatalf("system schema option: %+v %v", systems, err)
		}
		functions, err := uc.BrowsePostgreSQL(target, instance.ID, dbbiz.PostgreSQLBrowseRequest{Kind: "functions", SchemaName: "public", Search: "overloaded", Limit: 1})
		if err != nil || len(functions.Items) != 1 || !functions.HasMore {
			t.Fatalf("overload pagination: %+v %v", functions, err)
		}
		next, err := uc.BrowsePostgreSQL(target, instance.ID, dbbiz.PostgreSQLBrowseRequest{Kind: "functions", SchemaName: "public", Search: "overloaded", Limit: 1, Offset: 1})
		if err != nil || len(next.Items) != 1 || next.HasMore || next.Items[0].OID == functions.Items[0].OID || next.Items[0].Signature == functions.Items[0].Signature {
			t.Fatalf("overloads collided: %+v %v", next, err)
		}
		detail, err := uc.PostgreSQLObjectDetail(target, instance.ID, dbbiz.PostgreSQLBrowseRequest{Kind: "functions", OID: functions.Items[0].OID})
		if err != nil || !strings.Contains(detail.Definition, "CREATE OR REPLACE FUNCTION") {
			t.Fatalf("function definition: %+v %v", detail, err)
		}
		for _, kind := range []string{"tables", "views", "sequences", "extensions"} {
			req := dbbiz.PostgreSQLBrowseRequest{Kind: kind, SchemaName: "多 空格"}
			if kind == "extensions" {
				req.SchemaName = ""
				req.ShowSystem = true
			}
			result, err := uc.BrowsePostgreSQL(target, instance.ID, req)
			if err != nil || len(result.Items) == 0 {
				t.Fatalf("%s: %+v %v", kind, result, err)
			}
			req.OID = result.Items[0].OID
			detail, err := uc.PostgreSQLObjectDetail(target, instance.ID, req)
			if err != nil || detail.DatabaseName != b {
				t.Fatalf("%s detail: %+v %v", kind, detail, err)
			}
			if kind == "tables" && (len(detail.Columns) != 2 || len(detail.Indexes) != 1) {
				t.Fatalf("table children not loaded: %+v", detail)
			}
			if kind == "sequences" && (len(detail.Properties) != 1 || detail.Properties[0]["start_value"] != "17") {
				t.Fatalf("sequence: %+v", detail)
			}
		}
		rows, err := uc.BrowsePostgreSQL(target, instance.ID, dbbiz.PostgreSQLBrowseRequest{Kind: "tables", Search: "' OR true --"})
		if err != nil || len(rows.Items) != 0 {
			t.Fatalf("search treated as SQL: %+v %v", rows, err)
		}
		other := dbbiz.WithDatabaseTarget(ctx, dbbiz.DatabaseTarget{InstanceID: instance.ID, DatabaseName: a})
		rows, err = uc.BrowsePostgreSQL(other, instance.ID, dbbiz.PostgreSQLBrowseRequest{Kind: "functions", Search: "overloaded"})
		if err != nil || len(rows.Items) != 0 {
			t.Fatalf("objects crossed databases: %+v %v", rows, err)
		}
	})
	t.Run("durable partial batch concurrent workers and retry", func(t *testing.T) {
		batch, err := uc.EnqueueMetadata(ctx, instance.ID, []string{a, b, blocked}, 7)
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for {
					worked, err := uc.RunMetadataTask(ctx)
					if err != nil {
						t.Error(err)
						return
					}
					if !worked {
						return
					}
				}
			}()
		}
		wg.Wait()
		tasks, err := repo.List(ctx, instance.ID, batch)
		if err != nil || len(tasks) != 3 {
			t.Fatalf("tasks: %+v %v", tasks, err)
		}
		failed := []uint{}
		for _, task := range tasks {
			want := "success"
			if task.DatabaseName == blocked {
				want = "failed"
				failed = append(failed, task.ID)
			}
			if task.Status != want || task.Attempts != 1 || task.Progress != 100 {
				t.Fatalf("partial batch: %+v", task)
			}
		}
		if _, err := admin.Exec("ALTER DATABASE " + quoteWorkbench(blocked) + " ALLOW_CONNECTIONS true"); err != nil {
			t.Fatal(err)
		}
		if err := repo.Retry(ctx, instance.ID, batch, failed, 7); err != nil {
			t.Fatal(err)
		}
		if _, err := uc.RunMetadataTask(ctx); err != nil {
			t.Fatal(err)
		}
		tasks, _ = repo.List(ctx, instance.ID, batch)
		for _, task := range tasks {
			want := 1
			if task.DatabaseName == blocked {
				want = 2
			}
			if task.Status != "success" || task.Attempts != want {
				t.Fatalf("retry repeated successes: %+v", task)
			}
		}
		if _, err := admin.Exec("ALTER DATABASE " + quoteWorkbench(blocked) + " ALLOW_CONNECTIONS false"); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("leases coordinate separate repositories and fence old writers", func(t *testing.T) {
		peer := NewMetadataTaskRepo(control.Session(&gorm.Session{NewDB: true}))
		key := dbbiz.MetadataLeaseKey(instance.ID, b, "结构同步")
		ok, err := repo.AcquireLease(ctx, key, "first", time.Minute)
		if err != nil || !ok {
			t.Fatalf("acquire %v %v", ok, err)
		}
		if ok, err := peer.AcquireLease(ctx, key, "second", time.Minute); err != nil || ok {
			t.Fatalf("second worker acquired live lease %v %v", ok, err)
		}
		if _, err := uc.SyncMetadata(target, instance.ID); err == nil {
			t.Fatal("synchronous endpoint bypassed worker lock")
		}
		if err := control.Model(&dbbiz.DatabaseMetadataLease{}).Where("`key` = ?", key).Update("expires_at", time.Now().Add(-time.Minute)).Error; err != nil {
			t.Fatal(err)
		}
		if ok, err := peer.AcquireLease(ctx, key, "second", time.Minute); err != nil || !ok {
			t.Fatal("failed takeover", err)
		}
		stale := dbbiz.MetadataLeaseContext(target, key, "first")
		if err := NewMetadataRepo(control).ReplaceAll(stale, instance.ID, nil, nil, nil, nil, nil); err == nil {
			t.Fatal("stale writer replaced snapshot")
		}
		tables, err := uc.ListTables(target, instance.ID, "public")
		if err != nil || len(tables) == 0 {
			t.Fatal("stale writer erased snapshot", err)
		}
		if ok, err := repo.RenewLease(ctx, key, "first", time.Minute); err != nil || ok {
			t.Fatal("stale owner renewed lease", err)
		}
		if err := repo.ReleaseLease(ctx, key, "first"); err != nil {
			t.Fatal(err)
		}
		if ok, _ := repo.AcquireLease(ctx, key, "third", time.Minute); ok {
			t.Fatal("stale release unlocked new lease")
		}
		if err := peer.ReleaseLease(ctx, key, "second"); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("abandoned task recovery and revoked permission", func(t *testing.T) {
		batch, err := uc.EnqueueMetadata(ctx, instance.ID, []string{b}, 7)
		if err != nil {
			t.Fatal(err)
		}
		old, err := repo.Claim(ctx)
		if err != nil || old == nil {
			t.Fatal("claim failed", err)
		}
		if err := control.Model(old).Update("lease_until", time.Now().Add(-time.Minute)).Error; err != nil {
			t.Fatal(err)
		}
		replacement, err := repo.Claim(ctx)
		if err != nil || replacement == nil || replacement.ID != old.ID || replacement.Token == old.Token {
			t.Fatal("task not recovered", err)
		}
		if ok, err := repo.UpdateTask(ctx, old, "success", 100, "stale"); err != nil || ok {
			t.Fatal("stale task completion accepted", err)
		}
		if _, err := repo.UpdateTask(ctx, replacement, "failed", 100, "simulate restart"); err != nil {
			t.Fatal(err)
		}
		if err := repo.Retry(ctx, instance.ID, batch, []uint{old.ID}, 7); err != nil {
			t.Fatal(err)
		}
		uc.WithMetadataTasks(repo, func(context.Context, uint, dbbiz.DatabaseTarget) error { return fmt.Errorf("permission revoked") })
		if _, err := uc.RunMetadataTask(ctx); err != nil {
			t.Fatal(err)
		}
		tasks, _ := repo.List(ctx, instance.ID, batch)
		if len(tasks) != 1 || tasks[0].Status != "failed" || tasks[0].Message != "permission revoked" {
			t.Fatalf("revoked task: %+v", tasks)
		}
		uc.WithMetadataTasks(repo, nil)
	})
	// Remove samples created by this verification to preserve legacy assertions.
	t.Run("capacity samples every eligible database once", func(t *testing.T) {
		if _, err := uc.CollectCapacitySnapshots(ctx); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{a, b} {
			scoped := dbbiz.WithDatabaseTarget(ctx, dbbiz.DatabaseTarget{InstanceID: instance.ID, DatabaseName: name})
			last, err := NewCapacitySnapshotRepo(control).LatestInstance(scoped, instance.ID)
			if err != nil || last == nil || last.DatabaseName != name {
				t.Fatalf("missing per-db capacity %q: %+v %v", name, last, err)
			}
		}
		count, err := uc.CollectCapacitySnapshots(ctx)
		if err != nil || count != 0 {
			t.Fatalf("duplicate scheduled samples: %d %v", count, err)
		}
		_ = control.Unscoped().Where("instance_id = ?", instance.ID).Delete(&dbbiz.DatabaseCapacitySnapshot{}).Error
	})
}
func quoteWorkbench(value string) string { return `"` + strings.ReplaceAll(value, `"`, `""`) + `"` }
