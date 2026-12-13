package logpolicy

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	driver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func retentionExecutionDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("OPSHUB_HISTORY_TEST_DSN")
	if dsn == "" {
		t.Skip("isolated MySQL required")
	}
	cfg, err := driver.ParseDSN(dsn)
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
		"CREATE TABLE sys_config(id bigint PRIMARY KEY AUTO_INCREMENT,`key` varchar(100) UNIQUE,value text,deleted_at datetime(3))",
		"CREATE TABLE sys_operation_log(id bigint PRIMARY KEY AUTO_INCREMENT,created_at datetime(3),updated_at datetime(3),retention_class varchar(30),module varchar(50),action varchar(50),method varchar(10),path varchar(200),params text,status int)",
		"CREATE TABLE database_instances(id bigint PRIMARY KEY,db_type varchar(30))",
		"CREATE TABLE database_capacity_snapshots(id bigint PRIMARY KEY,instance_id bigint,database_name varchar(100),object_type varchar(20),collected_at datetime(3),deleted_at datetime(3))",
		"CREATE TABLE database_instance_replicas(id bigint PRIMARY KEY,last_check_id bigint)",
		"CREATE TABLE database_replica_incident_guides(id bigint PRIMARY KEY,preferred_check_id bigint)",
		"CREATE TABLE database_replica_actions(id bigint PRIMARY KEY,before_check_id bigint,after_check_id bigint)",
		"CREATE TABLE nginx_security_events(id bigint PRIMARY KEY,source_id bigint,event_type varchar(60),status int,severity varchar(20),method varchar(10),uri varchar(1000),user_agent varchar(500),client_ip varchar(50))",
		"CREATE TABLE nginx_security_action_rules(id bigint PRIMARY KEY,source_id bigint,scope varchar(30),value varchar(500))",
		"CREATE TABLE nginx_security_action_executions(id bigint PRIMARY KEY,source_id bigint,scope varchar(30),value varchar(500))",
	}
	for _, q := range schema {
		if err := db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.AutoMigrate(&replicationIntervalSample{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Migrator().DropTable(&replicationIntervalSample{})
		for i := len(schema) - 1; i >= 0; i-- {
			name := strings.Split(strings.Fields(schema[i])[2], "(")[0]
			if err := db.Exec("DROP TABLE " + name).Error; err != nil {
				t.Error(err)
			}
		}
	})
	return db
}

func setExecutionKey(t *testing.T, db *gorm.DB, key string, value string) {
	t.Helper()
	if err := db.Exec("REPLACE INTO sys_config(`key`,value) VALUES(?,?)", key, value).Error; err != nil {
		t.Fatal(err)
	}
}

func TestMySQLCategoryApprovalsDoNotOpenOtherRetention(t *testing.T) {
	db := retentionExecutionDB(t)
	now := time.Now().Truncate(time.Second)
	old := now.AddDate(0, 0, -200)
	setExecutionKey(t, db, NginxDeletionKey, "true")
	setExecutionKey(t, db, CapacityDeletionKey, "true")
	if DeletionEnabled(db) || !NginxDeletionEnabled(db) || !CapacityDeletionEnabled(db) {
		t.Fatal("category approval leaked to global deletion")
	}
	p := DefaultDatabaseHistoryPolicy()
	p.CapacityAutoCleanup = true
	p.ReplicaAutoCleanup = true
	raw, _ := json.Marshal(p)
	setExecutionKey(t, db, DatabaseHistoryPolicyKey, string(raw))
	if err := db.Exec("INSERT INTO database_capacity_snapshots VALUES(1,1,'a','instance',?,NULL),(2,1,'a','table',?,NULL),(3,1,'a','instance',?,NULL),(4,1,'a','table',?,NULL)", old, old, now, now).Error; err != nil {
		t.Fatal(err)
	}
	samples := []replicationIntervalSample{{ID: 1, InstanceID: 1, RetentionClass: "routine", HealthStatus: "healthy", CheckedAt: &old}, {ID: 2, InstanceID: 1, RetentionClass: "routine", HealthStatus: "healthy", CheckedAt: &now}}
	if err := db.Create(&samples).Error; err != nil {
		t.Fatal(err)
	}
	n, err := RunDatabaseHistoryRetention(db, now)
	if err != nil || n != 2 {
		t.Fatalf("capacity scheduler: %d %v", n, err)
	}
	var ids []uint64
	db.Table("database_capacity_snapshots").Order("id").Pluck("id", &ids)
	if len(ids) != 2 || ids[0] != 3 || ids[1] != 4 {
		t.Fatalf("latest complete capacity batch lost: %v", ids)
	}
	var replicas int64
	db.Table("database_replication_checks").Count(&replicas)
	if replicas != 2 {
		t.Fatal("capacity approval deleted replication history")
	}
	setExecutionKey(t, db, CapacityDeletionKey, "false")
	db.Exec("INSERT INTO database_capacity_snapshots VALUES(5,1,'a','table',?,NULL)", old)
	if n, err := RunDatabaseHistoryRetention(db, now); err != nil || n != 0 {
		t.Fatalf("revoked capacity gate: %d %v", n, err)
	}
	if !NginxDeletionEnabled(db) || DeletionEnabled(db) {
		t.Fatal("revoking one category changed another")
	}
}

func TestMySQLGenericSecurityCleanupPreservesAttacksGovernanceAndNewRows(t *testing.T) {
	db := retentionExecutionDB(t)
	for id := 1; id <= 9; id++ {
		typeName, severity, uri, ua, status, ip := "security_relevant_request", "warning", "/api/ok", "browser", 200, "10.0.0.1"
		switch id {
		case 2:
			status = 500
		case 3:
			uri = "/.env"
		case 4:
			typeName = "sensitive_path_probe"
		case 5:
			severity = "high"
		case 6:
			ua = "sqlmap"
		case 7:
			ip = "10.0.0.7"
		case 8:
			uri = "/retained"
		}
		if err := db.Exec("INSERT INTO nginx_security_events VALUES(?,1,?,?,?,?,?,?,?)", id, typeName, status, severity, "GET", uri, ua, ip).Error; err != nil {
			t.Fatal(err)
		}
	}
	db.Exec("INSERT INTO nginx_security_action_rules VALUES(1,1,'ip','10.0.0.7')")
	db.Exec("INSERT INTO nginx_security_action_executions VALUES(1,NULL,'uri','/retained')")
	p, err := PreviewGenericSecurityMaintenance(db, time.Now())
	if err != nil || len(p.Buckets) != 1 || p.Buckets[0].EligibleRows != 2 {
		t.Fatalf("generic candidates: %+v %v", p, err)
	}
	db.Exec("INSERT INTO nginx_security_events VALUES(10,1,'security_relevant_request',200,'warning','GET','/new','browser','10.0.0.1')")
	db.Exec("UPDATE nginx_security_events SET severity='critical' WHERE id=9")
	r, err := RunMaintenance(db, db, *p, "security_generic", p.Digest(), 100, 10, 0)
	if err != nil || r.DeletedRows != 1 {
		t.Fatalf("generic deletion: %+v %v", r, err)
	}
	var ids []uint64
	db.Table("nginx_security_events").Order("id").Pluck("id", &ids)
	if len(ids) != 9 || ids[0] != 2 || ids[len(ids)-1] != 10 {
		t.Fatalf("protected event lost: %v", ids)
	}
	if r, err := RunMaintenance(db, db, *p, "security_generic", p.Digest(), 100, 10, 0); err != nil || r.DeletedRows != 0 {
		t.Fatalf("generic replay: %+v %v", r, err)
	}
}

func seedReplicaInterval(t *testing.T, db *gorm.DB, count int) []replicationIntervalSample {
	t.Helper()
	var samples []replicationIntervalSample
	base := time.Now().Add(-4 * time.Hour).Truncate(time.Millisecond)
	for id := 1; id <= count; id++ {
		at := base.Add(time.Duration(id) * time.Minute)
		samples = append(samples, replicationIntervalSample{ID: uint64(id), InstanceID: 1, Engine: "mysql", RoleDetected: "replica", SourceInstanceID: 9, HealthStatus: "unknown", ErrorMessage: "dial tcp: timeout", RiskFlagsJSON: "[]", RawStatusJSON: `{"Source_Host":"primary","sample":` + stringInt(id) + `}`, CheckedAt: &at, TriggerSource: "scheduler", RetentionClass: "legacy", RepeatCount: 1})
	}
	latest := time.Now().Add(-time.Minute).Truncate(time.Millisecond)
	samples[len(samples)-1].CheckedAt = &latest
	if err := db.Create(&samples).Error; err != nil {
		t.Fatal(err)
	}
	return samples
}

func stringInt(v int) string { b, _ := json.Marshal(v); return string(b) }

func TestMySQLReplicaFaultIntervalsKeepBoundariesReferencesCountsAndReplay(t *testing.T) {
	db := retentionExecutionDB(t)
	seedReplicaInterval(t, db, 24)
	for _, q := range []string{
		"UPDATE database_replication_checks SET state_changed=true WHERE id IN (1,7,20)",
		"UPDATE database_replication_checks SET health_status='healthy',error_message='' WHERE id=6",
		"UPDATE database_replication_checks SET trigger_source='manual',operator_id=42 WHERE id=11",
		"INSERT INTO database_instance_replicas VALUES(1,13)",
		"INSERT INTO database_replica_incident_guides VALUES(1,14)",
		"INSERT INTO database_replica_actions VALUES(1,15,16)",
		"UPDATE database_replication_checks SET raw_status_json='{bad' WHERE id=23",
	} {
		if err := db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	var protected []replicationIntervalSample
	db.Where("id IN ?", []uint64{1, 6, 7, 11, 13, 14, 15, 16, 20, 23, 24}).Order("id").Find(&protected)
	beforeHash := replicaIntervalHash(protected)
	p, err := PreviewReplicationIntervalMaintenance(db, time.Now())
	if err != nil || len(p.ReplicaIntervals) == 0 {
		t.Fatalf("interval preview: %v", err)
	}
	for _, part := range p.ReplicaIntervals {
		for _, id := range part.IDs {
			if id == 13 || id == 14 || id == 15 || id == 16 || id == 24 {
				t.Fatalf("protected id in interval: %d", id)
			}
		}
	}
	r, err := RunMaintenance(db, db, *p, "replica_intervals", p.Digest(), 100, 100, 0)
	if err != nil || r.DeletedRows < 3 {
		t.Fatalf("interval execution: %+v %v", r, err)
	}
	var after []replicationIntervalSample
	db.Where("id IN ?", []uint64{1, 6, 7, 11, 13, 14, 15, 16, 20, 23, 24}).Order("id").Find(&after)
	if replicaIntervalHash(after) != beforeHash {
		t.Fatal("boundary/manual/governance/latest evidence changed")
	}
	var count uint64
	db.Table("database_replication_checks").Select("SUM(repeat_count)").Scan(&count)
	if count != 24 {
		t.Fatalf("lost sample multiplicity: %d", count)
	}
	var keeper replicationIntervalSample
	db.First(&keeper, 5)
	if keeper.RepeatCount != 4 || !strings.Contains(keeper.FirstRawStatusJSON, `"sample":2`) || !strings.Contains(keeper.RawStatusJSON, `"sample":5`) {
		t.Fatalf("first/latest evidence lost: %+v", keeper)
	}
	if r, err := RunMaintenance(db, db, *p, "replica_intervals", p.Digest(), 100, 100, 0); err != nil || r.DeletedRows != 0 {
		t.Fatalf("interval replay: %+v %v", r, err)
	}
}

func TestMySQLReplicaIntervalLateReferenceAndChangedEvidenceWin(t *testing.T) {
	for _, mode := range []string{"late reference", "changed evidence", "late intervening sample", "delete failure"} {
		t.Run(mode, func(t *testing.T) {
			db := retentionExecutionDB(t)
			samples := seedReplicaInterval(t, db, 6)
			p, err := PreviewReplicationIntervalMaintenance(db, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			var expectedErr bool
			switch mode {
			case "late reference":
				db.Exec("INSERT INTO database_replica_actions VALUES(1,3,0)")
			case "changed evidence":
				db.Exec("UPDATE database_replication_checks SET error_message='new fault' WHERE id=3")
				expectedErr = true
			case "late intervening sample":
				s := samples[1]
				s.ID = 100
				at := s.CheckedAt.Add(30 * time.Second)
				s.CheckedAt = &at
				db.Create(&s)
				expectedErr = true
			case "delete failure":
				expectedErr = true
				db.Callback().Delete().Before("gorm:delete").Register("test:interval_failure", func(tx *gorm.DB) { tx.AddError(errors.New("injected interval failure")) })
				t.Cleanup(func() { db.Callback().Delete().Remove("test:interval_failure") })
			}
			var before []replicationIntervalSample
			db.Order("id").Find(&before)
			r, err := RunMaintenance(db, db, *p, "replica_intervals", p.Digest(), 100, 100, 0)
			if (err != nil) != expectedErr || r.DeletedRows != 0 {
				t.Fatalf("%s: %+v %v", mode, r, err)
			}
			var after []replicationIntervalSample
			db.Order("id").Find(&after)
			if replicaIntervalHash(before) != replicaIntervalHash(after) {
				t.Fatal("partial interval fold escaped rollback or protection")
			}
		})
	}
}
