package logpolicy

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	mysqlDriver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestMySQLMaintenanceFrozenPreviewAndEvidence(t *testing.T) {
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
	schema := []string{
		`CREATE TABLE sys_config(id bigint PRIMARY KEY AUTO_INCREMENT,` + "`key`" + ` varchar(100) UNIQUE,value text,deleted_at datetime(3))`,
		`CREATE TABLE database_instances(id bigint PRIMARY KEY,db_type varchar(30))`,
		`CREATE TABLE database_capacity_snapshots(id bigint PRIMARY KEY,instance_id bigint,database_name varchar(100),object_type varchar(20),collected_at datetime(3),deleted_at datetime(3))`,
		`CREATE TABLE database_replication_checks(id bigint PRIMARY KEY,instance_id bigint,retention_class varchar(30),checked_at datetime(3),deleted_at datetime(3),health_status varchar(30),error_message text,risk_flags_json text,state_changed bool DEFAULT false,operator_id bigint DEFAULT 0,trigger_source varchar(40),role_detected varchar(30))`,
		`CREATE TABLE database_instance_replicas(id bigint PRIMARY KEY,last_check_id bigint)`,
		`CREATE TABLE database_replica_incident_guides(id bigint PRIMARY KEY,preferred_check_id bigint)`,
		`CREATE TABLE database_replica_actions(id bigint PRIMARY KEY,before_check_id bigint,after_check_id bigint)`,
		`CREATE TABLE nginx_access_logs(id bigint PRIMARY KEY,source_id bigint,raw_hash varchar(64))`,
		`CREATE TABLE nginx_fact_access_logs(id bigint PRIMARY KEY,source_id bigint,raw_hash varchar(64))`,
		`CREATE TABLE sys_operation_log(id bigint PRIMARY KEY AUTO_INCREMENT,created_at datetime(3),updated_at datetime(3),retention_class varchar(30),module varchar(50),action varchar(50),method varchar(10),path varchar(200),params text,status int,error_msg text)`,
		`CREATE TABLE application_log_checks(id bigint PRIMARY KEY,rule_id bigint,revision int,checked_at datetime(3),status varchar(20),error text)`,
		`CREATE TABLE database_query_audits(id bigint PRIMARY KEY,instance_id bigint,created_at datetime(3),deleted_at datetime(3),operator_id bigint,operator_name varchar(100),audit_action varchar(40),sql_type varchar(30),sql_text text,risk_level varchar(20),status varchar(20),error_message text,reason text)`,
	}
	for _, s := range schema {
		if err := db.Exec(s).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for i := len(schema) - 1; i >= 0; i-- {
			table := strings.Fields(schema[i])[2]
			table = strings.Split(table, "(")[0]
			if err := db.Exec("DROP TABLE " + table).Error; err != nil {
				t.Error(err)
			}
		}
	})
	exec := func(q string, args ...any) {
		t.Helper()
		if err := db.Exec(q, args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().Truncate(time.Second)
	old := now.AddDate(0, 0, -10)
	exec("INSERT INTO database_capacity_snapshots VALUES(1,1,'a','instance',?,NULL),(2,1,'a','table',?,NULL),(3,1,'a','instance',?,NULL),(4,1,'a','table',?,NULL)", old, old, now, now)
	exec("INSERT INTO database_replication_checks(id,instance_id,retention_class,checked_at,health_status,trigger_source,role_detected) VALUES(1,1,'routine',?,'healthy','scheduler','replica'),(2,1,'routine',?,'healthy','scheduler','replica'),(3,2,'abnormal',?,'unknown','scheduler','replica')", old, now, now.AddDate(0, 0, -200))
	exec("INSERT INTO database_replication_checks(id,instance_id,retention_class,checked_at,health_status,trigger_source,role_detected,operator_id) VALUES(4,1,'routine',?,'healthy','topology_auto_refresh','replica',1)", old)
	exec("INSERT INTO nginx_access_logs VALUES(1,1,'covered'),(2,1,''),(3,1,'missing'),(4,2,'covered')")
	exec("INSERT INTO nginx_fact_access_logs VALUES(1,1,'covered')")
	exec("INSERT INTO sys_operation_log(id,retention_class,method,path,status,error_msg) VALUES(1,'routine','POST','/api/v1/public/application-logs/1/push',204,''),(2,'routine','POST','/api/v1/public/application-logs/1/push',200,''),(3,'critical','POST','/api/v1/public/application-logs/1/push',204,''),(4,'routine','POST','/api/v1/public/application-logs/1/push',204,'failed')")
	exec("INSERT INTO application_log_checks VALUES(1,1,1,?,'normal',''),(2,1,1,?,'normal',''),(3,1,2,?,'normal',''),(4,1,1,?,'normal','error'),(5,1,1,?,'firing',''),(6,1,1,?,'no_data','error'),(7,1,1,?,'normal','')", old, now, old, old, old, old, now.AddDate(0, 0, -2))
	for i := 1; i <= 9; i++ {
		at := old.Add(time.Duration(i) * time.Second)
		operator := 0
		name := "system-replication-scheduler"
		status := "success"
		msg := ""
		reason := ""
		switch i {
		case 4:
			status = "failed"
			msg = "connection refused"
		case 5:
			reason = "unknown"
		case 6:
			operator = 1
		case 7:
			reason = "trigger=manual retention=manual state_changed=false"
		case 8:
			reason = "trigger=scheduler retention=state_change state_changed=true"
		case 9:
			at = now
		}
		exec("INSERT INTO database_query_audits VALUES(?,1,?,NULL,?,?,'replica_check_run','REPLICATION_CHECK','replication status check','low',?,?,?)", i, at, operator, name, status, msg, reason)
	}
	p, err := PreviewMaintenance(db, now)
	if err != nil {
		t.Fatal(err)
	}
	expect := map[string]int64{"capacity_trend": 0, "capacity_detail": 1, "replica_routine": 1, "replica_events": 0, "replica_legacy_healthy": 0, "legacy_covered": 1, "audit_transport": 1, "application_checks": 1, "automatic_query_success": 2}
	for _, b := range p.Buckets {
		if b.EligibleRows != expect[b.Kind] {
			t.Fatalf("%s: got %d want %d", b.Kind, b.EligibleRows, expect[b.Kind])
		}
	}
	if _, err := RunMaintenance(db, db, *p, "application_checks", "wrong", 100, 10, 0); err == nil {
		t.Fatal("accepted unapproved preview")
	}
	other := *p
	other.Database = "wrong"
	if _, err := RunMaintenance(db, db, other, "application_checks", other.Digest(), 100, 10, 0); err == nil {
		t.Fatal("accepted wrong database")
	}
	if _, err := RunMaintenance(db, db, *p, "legacy_covered", p.Digest(), 100, 10, 0); err == nil {
		t.Fatal("legacy retirement must require separate checks")
	}
	// New rows outside the preview ID range are never silently swept up.
	exec("INSERT INTO application_log_checks VALUES(8,1,1,?,'normal','')", old)
	// A reference created after candidate selection must defeat deletion.
	referenced := false
	err = db.Callback().Row().After("gorm:row").Register("test:maintenance_reference", func(tx *gorm.DB) {
		s := tx.Statement.SQL.String()
		if !referenced && strings.Contains(s, "c.id") && strings.Contains(s, "LIMIT") && strings.Contains(s, "database_replication_checks") {
			referenced = true
			if e := db.Exec("INSERT INTO database_replica_actions VALUES(1,1,1)").Error; e != nil {
				t.Error(e)
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Callback().Row().Remove("test:maintenance_reference")
	for _, kind := range []string{"replica_routine", "capacity_detail", "application_checks", "audit_transport", "automatic_query_success"} {
		r, err := RunMaintenance(db, db, *p, kind, p.Digest(), 100, 10, 0)
		if err != nil {
			t.Fatal(kind, err)
		}
		want := expect[kind]
		if kind == "replica_routine" {
			want = 0
		}
		if r.DeletedRows != want {
			t.Fatalf("%s deleted %d want %d", kind, r.DeletedRows, want)
		}
	}
	for table, want := range map[string]string{"database_capacity_snapshots": "[1 3 4]", "database_replication_checks": "[1 2 3 4]", "application_log_checks": "[2 3 4 5 6 7 8]", "database_query_audits": "[1 4 5 6 7 8 9]", "nginx_access_logs": "[1 2 3 4]"} {
		var ids []int
		db.Table(table).Order("id").Pluck("id", &ids)
		if got := fmt.Sprint(ids); got != want {
			t.Fatalf("%s IDs %s != %s", table, got, want)
		}
	}
	if DeletionEnabled(db) {
		t.Fatal("operator maintenance opened scheduled gate")
	}
	var audits int64
	db.Table("sys_operation_log").Where("retention_class='critical' AND module='storage-maintenance'").Count(&audits)
	if audits != 4 {
		t.Fatal("missing maintenance evidence", audits)
	}
	// Cancellation cannot turn into an unbounded deletion.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := RunMaintenance(db.WithContext(ctx), db, *p, "application_checks", p.Digest(), 100, 10, 0); err == nil {
		t.Fatal("ignored cancellation")
	}
	// Cancel immediately after a committed batch on a dedicated connection.
	// Its independently pooled audit must survive, and unknown remaining rows
	// must not be reported as zero.
	for i := 1000; i < 1250; i++ {
		exec("INSERT INTO application_log_checks VALUES(?,99,1,?,'normal','')", i, old)
	}
	exec("INSERT INTO application_log_checks VALUES(2000,99,1,?,'normal','')", now)
	resume, err := PreviewMaintenance(db, now)
	if err != nil {
		t.Fatal(err)
	}
	sqldb, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqldb.SetMaxOpenConns(2)
	partialCtx, stop := context.WithCancel(context.Background())
	defer stop()
	interrupted := false
	if err := db.Callback().Raw().After("gorm:raw").Register("test:maintenance_cancel_batch", func(tx *gorm.DB) {
		if !interrupted && strings.HasPrefix(tx.Statement.SQL.String(), "DELETE FROM application_log_checks") && tx.RowsAffected > 0 {
			interrupted = true
			stop()
		}
	}); err != nil {
		t.Fatal(err)
	}
	defer db.Callback().Raw().Remove("test:maintenance_cancel_batch")
	var partial MaintenanceResult
	err = db.WithContext(partialCtx).Connection(func(conn *gorm.DB) error {
		var runErr error
		partial, runErr = RunMaintenance(conn, db, *resume, "application_checks", resume.Digest(), 100, 10, time.Millisecond)
		return runErr
	})
	if err == nil || partial.DeletedRows != 100 || partial.RemainingRows != nil {
		t.Fatalf("partial cleanup was misreported: %+v %v", partial, err)
	}
	var receipts int64
	db.Table("sys_operation_log").Where("module='storage-maintenance' AND status=500 AND JSON_EXTRACT(params,'$.deletedRows')=100").Count(&receipts)
	if receipts != 1 {
		t.Fatalf("missing interrupted cleanup receipt: %d", receipts)
	}
}
