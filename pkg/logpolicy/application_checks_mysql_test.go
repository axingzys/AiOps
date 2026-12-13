package logpolicy

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	mysqlDriver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func applicationCheckRetentionFixture(t *testing.T) (*gorm.DB, time.Time) {
	t.Helper()
	dsn := os.Getenv("OPSHUB_HISTORY_TEST_DSN")
	if dsn == "" {
		t.Skip("isolated MySQL fixture required")
	}
	cfg, err := mysqlDriver.ParseDSN(dsn)
	if err != nil || !strings.HasPrefix(cfg.DBName, "history_qa") {
		t.Fatal("isolated history_qa database required")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	pool, _ := db.DB()
	t.Cleanup(func() { pool.Close() })
	schema := []string{
		"CREATE TABLE sys_config (`key` varchar(100) PRIMARY KEY,value text,deleted_at datetime(3))",
		`CREATE TABLE application_log_rules(id bigint PRIMARY KEY,revision int,enabled bool,deleted_at datetime(3))`,
		`CREATE TABLE application_log_checks(id bigint PRIMARY KEY,rule_id bigint,revision int,checked_at datetime(3),status varchar(20),error text,INDEX idx_app_log_check(rule_id,checked_at))`,
		`CREATE TABLE application_log_incidents(id bigint PRIMARY KEY,status varchar(20),evidence text)`,
		`CREATE TABLE application_log_notifications(id bigint PRIMARY KEY,incident_id bigint,message text)`,
		`CREATE TABLE application_log_rule_events(id bigint PRIMARY KEY,rule_id bigint,evidence text)`,
		`CREATE TABLE asset_host_inspection_reports(id bigint PRIMARY KEY,monitoring_summary_json longtext,alert_history_json longtext)`,
		`CREATE TABLE sys_operation_log(id bigint PRIMARY KEY AUTO_INCREMENT,created_at datetime(3),updated_at datetime(3),retention_class varchar(30),module varchar(50),action varchar(50),method varchar(10),path varchar(200),params text,status int)`,
	}
	for _, sql := range schema {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for i := len(schema) - 1; i >= 0; i-- {
			name := strings.Split(strings.Fields(schema[i])[2], "(")[0]
			if err := db.Exec("DROP TABLE " + name).Error; err != nil {
				t.Error(err)
			}
		}
	})
	now := time.Now().UTC().Truncate(time.Millisecond)
	old := now.Add(-time.Minute)
	statements := []struct {
		sql  string
		args []any
	}{
		{"INSERT INTO application_log_rules VALUES(1,2,1,NULL),(2,2,1,NULL),(3,1,1,?),(4,1,0,NULL),(5,1,1,NULL)", []any{now}},
		{`INSERT INTO application_log_checks VALUES
 (1,1,1,?,'normal',''),(2,1,1,?,'firing',''),(3,1,2,?,'no_data','unavailable'),
 (4,2,1,?,'firing',''),(5,2,2,?,'normal',''),(6,3,1,?,'no_data','deleted'),
 (7,404,1,?,'firing','orphan'),(8,4,1,?,'normal',''),(9,1,1,?,'no_data','old'),(10,5,1,?,'pending','')`,
			[]any{old, old, now, now, now, now, now, old, old, old}},
		{"INSERT INTO application_log_incidents VALUES(1,'firing','real alert evidence'),(2,'recovered','recovery evidence')", nil},
		{"INSERT INTO application_log_notifications VALUES(1,1,'notification evidence')", nil},
		{"INSERT INTO application_log_rule_events VALUES(1,1,'rule revision evidence')", nil},
		{`INSERT INTO asset_host_inspection_reports VALUES(1,'{"frozen":"checks"}','{"frozen":"alerts"}')`, nil},
	}
	for _, stmt := range statements {
		if err := db.Exec(stmt.sql, stmt.args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	return db, now
}

func applicationCheckIDs(t *testing.T, db *gorm.DB) []uint64 {
	t.Helper()
	var ids []uint64
	if err := db.Table("application_log_checks").Order("id").Pluck("id", &ids).Error; err != nil {
		t.Fatal(err)
	}
	return ids
}

func TestMySQLLatestApplicationChecksFrozenPlanAndIndependentGate(t *testing.T) {
	db, now := applicationCheckRetentionFixture(t)
	for _, global := range []string{"false", "true"} {
		if err := db.Exec("REPLACE INTO sys_config (`key`,value) VALUES(?,?)", DeletionKey, global).Error; err != nil {
			t.Fatal(err)
		}
		if n, err := PruneLatestApplicationChecks(db, 100, 5); err != nil || n != 0 {
			t.Fatalf("global gate activated independent cleanup: n=%d err=%v", n, err)
		}
	}
	if err := db.Exec("REPLACE INTO sys_config (`key`,value) VALUES(?,'false')", DeletionKey).Error; err != nil {
		t.Fatal(err)
	}
	var before []map[string]any
	for _, name := range []string{"application_log_incidents", "application_log_notifications", "application_log_rule_events", "asset_host_inspection_reports"} {
		var rows []map[string]any
		if err := db.Table(name).Order("id").Find(&rows).Error; err != nil {
			t.Fatal(err)
		}
		before = append(before, map[string]any{"table": name, "rows": rows})
	}
	p, err := PreviewLatestApplicationCheckMaintenance(db, now)
	if err != nil {
		t.Fatal(err)
	}
	if !p.ApplicationChecksLatestOnly || len(p.Buckets) != 1 || p.Buckets[0].StoredRows != 10 || p.Buckets[0].EligibleRows != 6 {
		t.Fatalf("incorrect scoped preview: %+v", p)
	}
	if _, err := RunMaintenance(db, db, *p, "application_checks", "wrong", 100, 10, 0); err == nil {
		t.Fatal("unapproved preview accepted")
	}
	// A later insert is outside this preview, even with an old timestamp.
	if err := db.Exec("INSERT INTO application_log_checks VALUES(11,2,2,?,'normal','')", now.Add(time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	r, err := RunMaintenance(db, db, *p, "application_checks", p.Digest(), 100, 10, 0)
	if err != nil || r.DeletedRows != 6 || r.RemainingRows == nil || *r.RemainingRows != 0 {
		t.Fatalf("frozen cleanup: %+v %v", r, err)
	}
	if got := applicationCheckIDs(t, db); !reflect.DeepEqual(got, []uint64{3, 5, 8, 10, 11}) {
		t.Fatalf("latest rule/revision/tie/paused/future records lost: %v", got)
	}
	if err := db.Exec("INSERT INTO sys_config (`key`,value) VALUES(?,'true')", ApplicationChecksLatestOnlyKey).Error; err != nil {
		t.Fatal(err)
	}
	n, err := PruneLatestApplicationChecks(db, 100, 5)
	if err != nil || n != 1 || !reflect.DeepEqual(applicationCheckIDs(t, db), []uint64{3, 8, 10, 11}) {
		t.Fatalf("automatic latest-only retention: %d %v", n, err)
	}
	if n, err := PruneLatestApplicationChecks(db, 100, 5); err != nil || n != 0 {
		t.Fatalf("retention is not idempotent: %d %v", n, err)
	}
	for _, item := range before {
		var after []map[string]any
		if err := db.Table(item["table"].(string)).Order("id").Find(&after).Error; err != nil || !reflect.DeepEqual(after, item["rows"]) {
			t.Fatalf("real evidence changed: %s %v", item["table"], err)
		}
	}
}

func TestMySQLLatestApplicationChecksRecheckPromotionAndCancellation(t *testing.T) {
	db, now := applicationCheckRetentionFixture(t)
	if err := db.Exec("INSERT INTO sys_config (`key`,value) VALUES(?,'true')", ApplicationChecksLatestOnlyKey).Error; err != nil {
		t.Fatal(err)
	}
	var promoted atomic.Bool
	name := "application_check_test_promotion"
	if err := db.Callback().Raw().Before("gorm:raw").Register(name, func(tx *gorm.DB) {
		if strings.HasPrefix(tx.Statement.SQL.String(), "DELETE FROM application_log_checks") && promoted.CompareAndSwap(false, true) {
			// Promote a selected candidate after the scan, immediately before
			// DELETE. The execution-time guard must preserve the new latest row.
			tx.Error = db.Exec("UPDATE application_log_checks SET checked_at=? WHERE id=1", now.Add(time.Hour)).Error
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Callback().Raw().Remove(name) })
	n, err := PruneLatestApplicationChecks(db, 2, 1)
	if err != nil || n != 1 {
		t.Fatalf("promoted snapshot deleted: n=%d err=%v", n, err)
	}
	if got := applicationCheckIDs(t, db); !reflect.DeepEqual(got, []uint64{1, 3, 4, 5, 6, 7, 8, 9, 10}) {
		t.Fatalf("wrong rows after promotion: %v", got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cancelName := "application_check_test_cancel"
	if err := db.Callback().Raw().After("gorm:raw").Register(cancelName, func(tx *gorm.DB) {
		if strings.HasPrefix(tx.Statement.SQL.String(), "DELETE FROM application_log_checks") && tx.RowsAffected > 0 {
			cancel()
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Callback().Raw().Remove(cancelName) })
	n, err = PruneLatestApplicationChecks(db.WithContext(ctx), 2, 5)
	if n != 2 || !errors.Is(err, context.Canceled) {
		t.Fatalf("committed cancellation progress lost: n=%d err=%v", n, err)
	}
	if _, err := PruneLatestApplicationChecks(db, 100, 5); err != nil || !reflect.DeepEqual(applicationCheckIDs(t, db), []uint64{1, 5, 8, 10}) {
		t.Fatalf("cleanup cannot resume safely: %v", err)
	}
}
