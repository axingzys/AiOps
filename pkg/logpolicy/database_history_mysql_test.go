package logpolicy

import (
	"context"
	"database/sql"
	"encoding/json"
	mysqlDriver "github.com/go-sql-driver/mysql"
	"github.com/ydcloud-dy/opshub/pkg/mysqlstats"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"os"
	"strings"
	"testing"
	"time"
)

func TestMySQLDatabaseHistoryProtectsScopesEvidenceAndClosedGate(t *testing.T) {
	dsn := os.Getenv("OPSHUB_HISTORY_TEST_DSN")
	if dsn == "" {
		t.Skip("isolated MySQL fixture required")
	}
	cfg, err := mysqlDriver.ParseDSN(dsn)
	if err != nil || !strings.HasPrefix(cfg.DBName, "history_qa") {
		t.Fatal("history tests require isolated history_qa database")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	schema := []string{
		`CREATE TABLE nginx_access_logs(id bigint PRIMARY KEY,source_id bigint,raw_hash varchar(64),INDEX idx_nginx_legacy_source_rawhash(source_id,raw_hash))`,
		`CREATE TABLE nginx_fact_access_logs(id bigint PRIMARY KEY,source_id bigint,raw_hash varchar(64),INDEX idx_nginx_fact_source_rawhash(source_id,raw_hash))`,
		`CREATE TABLE nginx_security_events(id bigint PRIMARY KEY,event_type varchar(60),status int,severity varchar(20),method varchar(10),uri varchar(1000),user_agent varchar(500))`,
		`CREATE TABLE database_instances(id bigint PRIMARY KEY,db_type varchar(30))`,
		`CREATE TABLE sys_operation_log (id bigint PRIMARY KEY AUTO_INCREMENT,created_at datetime(3),updated_at datetime(3),retention_class varchar(30),module varchar(50),action varchar(50),method varchar(10),path varchar(200),params text,status int,error_msg text)`,
		`CREATE TABLE sys_config (id bigint PRIMARY KEY AUTO_INCREMENT, ` + "`key`" + ` varchar(100) UNIQUE, value text, deleted_at datetime(3))`,
		`CREATE TABLE database_capacity_snapshots (id bigint PRIMARY KEY AUTO_INCREMENT,instance_id bigint,database_name varchar(100),object_type varchar(20),collected_at datetime(3),deleted_at datetime(3),INDEX scope_time(instance_id,database_name,collected_at))`,
		`CREATE TABLE database_replication_checks (id bigint PRIMARY KEY AUTO_INCREMENT,instance_id bigint,retention_class varchar(30),checked_at datetime(3),deleted_at datetime(3),health_status varchar(30),error_message text,risk_flags_json text,state_changed bool DEFAULT false,operator_id bigint DEFAULT 0,trigger_source varchar(40),role_detected varchar(30),INDEX scope_time(instance_id,checked_at))`,
		`CREATE TABLE database_instance_replicas (id bigint PRIMARY KEY,last_check_id bigint)`,
		`CREATE TABLE database_replica_incident_guides (id bigint PRIMARY KEY,preferred_check_id bigint)`,
		`CREATE TABLE database_replica_actions (id bigint PRIMARY KEY,before_check_id bigint,after_check_id bigint)`,
	}
	for _, q := range schema {
		if err := db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	defer func() {
		for _, table := range []string{"nginx_access_logs", "nginx_fact_access_logs", "nginx_security_events", "database_instances", "database_replica_actions", "database_replica_incident_guides", "database_instance_replicas", "database_replication_checks", "database_capacity_snapshots", "sys_config", "sys_operation_log"} {
			db.Exec("DROP TABLE " + table)
		}
	}()
	now := time.Now().Truncate(time.Second)
	capacity := func(id, instance int, name, kind string, age int) {
		if err := db.Exec("INSERT INTO database_capacity_snapshots(id,instance_id,database_name,object_type,collected_at) VALUES (?,?,?,?,?)", id, instance, name, kind, now.AddDate(0, 0, -age)).Error; err != nil {
			t.Fatal(err)
		}
	}
	capacity(1, 1, "a", "instance", 200)
	capacity(2, 1, "a", "table", 200)
	capacity(3, 1, "a", "instance", 10)
	capacity(4, 1, "a", "table", 10)
	capacity(5, 1, "b", "instance", 200)
	capacity(6, 1, "b", "table", 200)
	capacity(7, 2, "a", "instance", 1)
	capacity(8, 2, "a", "table", 200)
	db.Exec("INSERT INTO database_instances VALUES(3,'postgresql')")
	capacity(9, 3, "", "instance", 200)
	capacity(10, 3, "", "instance", 5)
	capacity(11, 3, "", "table", 200)
	capacity(12, 3, "pg_a", "instance", 1)
	capacity(13, 1, "A", "instance", 200)
	capacity(14, 1, "A", "table", 200)
	replica := func(id, instance int, class, health string, age int) {
		if err := db.Exec("INSERT INTO database_replication_checks(id,instance_id,retention_class,checked_at,health_status,error_message,risk_flags_json,trigger_source,role_detected) VALUES (?,?,?,?,?,'','[]','scheduler','replica')", id, instance, class, now.AddDate(0, 0, -age), health).Error; err != nil {
			t.Fatal(err)
		}
	}
	replica(1, 1, "routine", "healthy", 10)
	replica(2, 1, "routine", "healthy", 1)
	replica(3, 2, "abnormal", "warning", 120)
	replica(4, 2, "routine", "healthy", 60)
	replica(5, 3, "abnormal", "warning", 120)
	replica(6, 3, "abnormal", "warning", 1)
	replica(7, 1, "manual", "healthy", 150)
	replica(8, 1, "legacy", "healthy", 40)
	replica(9, 1, "legacy", "healthy", 40)
	db.Exec("UPDATE database_replication_checks SET trigger_source='manual',operator_id=1 WHERE id=9")
	replica(10, 1, "routine", "healthy", 10)
	replica(11, 1, "routine", "healthy", 10)
	replica(12, 1, "routine", "healthy", 10)
	db.Exec("INSERT INTO database_instance_replicas VALUES(1,10)")
	db.Exec("INSERT INTO database_replica_incident_guides VALUES(1,11)")
	db.Exec("INSERT INTO database_replica_actions VALUES(1,12,12)")
	p := DefaultDatabaseHistoryPolicy()
	p.CapacityAutoCleanup = true
	p.ReplicaAutoCleanup = true
	preview, err := PreviewDatabaseHistory(db, p, now)
	if err != nil {
		t.Fatal(err)
	}
	// Capacity IDs 1,2,8; checks 1,3,8. Latest scope b remains protected even
	// though its snapshot is older than all snapshots of scope a.
	if preview.TotalRows != 6 {
		t.Fatalf("unexpected candidates: %+v", preview)
	}
	encoded, _ := json.Marshal(p)
	if err := db.Exec("INSERT INTO sys_config(`key`,value) VALUES (?,?)", DatabaseHistoryPolicyKey, string(encoded)).Error; err != nil {
		t.Fatal(err)
	}
	if n, err := RunDatabaseHistoryRetention(db, now); err != nil || n != 0 {
		t.Fatalf("closed gate deleted %d: %v", n, err)
	}
	db.Exec("INSERT INTO sys_config(`key`,value) VALUES (?,'true')", DeletionKey)
	if n, err := RunDatabaseHistoryRetention(db, now); err != nil || n != 6 {
		t.Fatalf("cleanup deleted %d: %v", n, err)
	}
	var capacityIDs, replicaIDs []int
	db.Table("database_capacity_snapshots").Order("id").Pluck("id", &capacityIDs)
	db.Table("database_replication_checks").Order("id").Pluck("id", &replicaIDs)
	if got, _ := json.Marshal(capacityIDs); string(got) != "[3,4,5,6,7,9,10,11,12,13,14]" {
		t.Fatalf("capacity boundary broken: %s", got)
	}
	if got, _ := json.Marshal(replicaIDs); string(got) != "[2,4,5,6,7,9,10,11,12]" {
		t.Fatalf("evidence protection broken: %s", got)
	}

	// A new action reference between selecting a batch and executing DELETE wins.
	replica(13, 1, "routine", "healthy", 10)
	referenced := false
	db.Callback().Row().After("gorm:row").Register("test:late_evidence", func(tx *gorm.DB) {
		text := tx.Statement.SQL.String()
		if !referenced && strings.Contains(text, "c.id") && strings.Contains(text, "LIMIT") && strings.Contains(text, "database_replication_checks") {
			referenced = true
			if err := db.Exec("INSERT INTO database_replica_actions VALUES(2,13,13)").Error; err != nil {
				t.Fatal(err)
			}
		}
	})
	if n, err := RunDatabaseHistoryRetention(db, now); err != nil || n != 0 || !referenced {
		t.Fatalf("late reference was not protected: deleted=%d err=%v referenced=%t", n, err, referenced)
	}
	db.Callback().Row().Remove("test:late_evidence")
	db.Exec("INSERT INTO nginx_access_logs VALUES(1,1,'same'),(2,1,'old-only'),(3,1,''),(4,2,'same')")
	db.Exec("INSERT INTO nginx_fact_access_logs VALUES(1,1,'same'),(2,1,'same')")
	for i, row := range []struct {
		status     int
		class, err string
	}{{204, "legacy", ""}, {200, "legacy", ""}, {204, "legacy", "failed"}, {204, "critical", ""}} {
		db.Exec("INSERT INTO sys_operation_log(retention_class,method,path,status,error_msg) VALUES (?,'POST','/api/v1/public/application-logs/1/push',?,?)", row.class, row.status, row.err)
		_ = i
	}
	db.Exec("INSERT INTO nginx_security_events VALUES(1,'security_relevant_request',200,'warning','GET','/blog','curl'),(2,'security_relevant_request',200,'warning','GET','/.env','curl'),(3,'scanner_user_agent',200,'high','GET','/blog','sqlmap')")
	logs := HistoricalLogPreview(db)
	if len(logs) != 3 {
		t.Fatal(logs)
	}
	for _, b := range logs {
		if !b.Complete || b.Rows == nil || *b.Rows != 1 {
			t.Fatalf("incorrect historical preview: %+v", b)
		}
	}
	if *logs[0].ProtectedRows != 3 || !logs[2].ReviewRequired {
		t.Fatal("history protection missing")
	}
	var unchanged int64
	db.Table("nginx_access_logs").Count(&unchanged)
	if unchanged != 4 {
		t.Fatal("preview deleted rows")
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	var oldValue, globalBefore, globalAfter uint64
	sqlDB.QueryRow("SELECT @@SESSION.information_schema_stats_expiry").Scan(&oldValue)
	sqlDB.QueryRow("SELECT @@GLOBAL.information_schema_stats_expiry").Scan(&globalBefore)
	fresh, err := mysqlstats.WithFresh(context.Background(), sqlDB, func(conn *sql.Conn) error {
		var value int
		if err := conn.QueryRowContext(context.Background(), "SELECT @@SESSION.information_schema_stats_expiry").Scan(&value); err != nil {
			return err
		}
		if value != 0 {
			t.Fatal("real MySQL connection still cached")
		}
		return nil
	})
	if err != nil || !fresh {
		t.Fatalf("real fresh statistics: %t %v", fresh, err)
	}
	var restored uint64
	sqlDB.QueryRow("SELECT @@SESSION.information_schema_stats_expiry").Scan(&restored)
	sqlDB.QueryRow("SELECT @@GLOBAL.information_schema_stats_expiry").Scan(&globalAfter)
	if restored != oldValue || globalAfter != globalBefore {
		t.Fatal("MySQL statistics setting leaked")
	}
	// A timed-out maintenance run must still write a critical partial-result
	// audit using an independent context; otherwise the important failure vanishes.
	capacity(20, 1, "cancel_scope", "instance", 200)
	capacity(21, 1, "cancel_scope", "instance", 1)
	runCtx, cancelRun := context.WithCancel(context.Background())
	db.Callback().Raw().After("gorm:raw").Register("test:cancel_after_delete", func(tx *gorm.DB) {
		if strings.HasPrefix(tx.Statement.SQL.String(), "DELETE FROM") && tx.RowsAffected > 0 {
			cancelRun()
		}
	})
	n, runErr := RunDatabaseHistoryRetention(db.WithContext(runCtx), now)
	db.Callback().Raw().Remove("test:cancel_after_delete")
	cancelRun()
	if n != 1 || runErr == nil {
		t.Fatalf("partial cancellation not reported: %d %v", n, runErr)
	}
	var auditRows int64
	if err := db.Table("sys_operation_log").Where("module='database-history' AND status=500").Count(&auditRows).Error; err != nil || auditRows != 1 {
		t.Fatalf("partial cleanup audit lost: %d %v", auditRows, err)
	}

}
