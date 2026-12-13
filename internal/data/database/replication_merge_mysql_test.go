package database

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	driver "github.com/go-sql-driver/mysql"
	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestMySQLReplicationIntervalsPreserveEvidenceAndRejectInterveningWrites(t *testing.T) {
	dsn := os.Getenv("OPSHUB_WRITE_TEST_DSN")
	if dsn == "" {
		t.Skip("isolated MySQL required")
	}
	cfg, err := driver.ParseDSN(dsn)
	if err != nil || !strings.HasPrefix(cfg.DBName, "write_reduction_qa") {
		t.Fatal("isolated write_reduction_qa database required")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	pool, _ := db.DB()
	defer pool.Close()
	if err := db.AutoMigrate(&dbbiz.DatabaseReplicationCheck{}); err != nil {
		t.Fatal(err)
	}
	defer db.Migrator().DropTable(&dbbiz.DatabaseReplicationCheck{})
	for _, sql := range []string{"CREATE TABLE database_replica_incident_guides(id bigint PRIMARY KEY,preferred_check_id bigint)", "CREATE TABLE database_replica_actions(id bigint PRIMARY KEY,before_check_id bigint,after_check_id bigint)"} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	defer db.Exec("DROP TABLE database_replica_incident_guides,database_replica_actions")
	now := time.Now().Truncate(time.Millisecond)
	first := now.Add(-time.Hour)
	previous := &dbbiz.DatabaseReplicationCheck{InstanceID: 1, Engine: "mysql", RoleDetected: "unknown", HealthStatus: "warning", ErrorMessage: "connection refused", RawStatusJSON: `{"first_evidence":true}`, CheckedAt: &first, RetentionClass: "abnormal", StateChanged: true, TriggerSource: dbbiz.DatabaseReplicationCheckTriggerScheduler, RepeatCount: 1}
	r := &replicationCheckRepo{db: db}
	ctx := context.Background()
	if err := r.Create(ctx, previous); err != nil {
		t.Fatal(err)
	}
	loaded, err := r.LatestByInstanceID(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	current := *loaded
	current.CheckedAt = &now
	current.RawStatusJSON = `{"latest_debug":true}`
	current.StateChanged = false
	if merged, err := r.MergeAutomatic(ctx, loaded, &current); err != nil || !merged {
		t.Fatalf("merge failed: %t %v", merged, err)
	}
	if current.ID != previous.ID || current.RepeatCount != 2 || current.FirstCheckedAt == nil || !current.FirstCheckedAt.Equal(first) || current.FirstRawStatusJSON != previous.RawStatusJSON || current.RawStatusJSON != `{"latest_debug":true}` {
		t.Fatalf("first evidence lost: %+v", current)
	}
	var n int64
	db.Model(&dbbiz.DatabaseReplicationCheck{}).Count(&n)
	if n != 1 {
		t.Fatal("stable failure appended a row")
	}
	// A stale writer cannot double-count or rewrite the same interval.
	stale := current
	stale.StateChanged = false
	if merged, err := r.MergeAutomatic(ctx, loaded, &stale); err != nil || merged {
		t.Fatalf("stale writer merged: %t %v", merged, err)
	}
	if err := db.Exec("INSERT INTO database_replica_actions VALUES(1,?,?)", current.ID, current.ID).Error; err != nil {
		t.Fatal(err)
	}
	newer := now.Add(time.Minute)
	candidate := current
	candidate.StateChanged = false
	candidate.CheckedAt = &newer
	if merged, err := r.MergeAutomatic(ctx, &current, &candidate); err != nil || merged {
		t.Fatal("action evidence overwritten", err)
	}
	db.Exec("DELETE FROM database_replica_actions")
	if err := db.Exec("INSERT INTO database_replica_incident_guides VALUES(1,?)", current.ID).Error; err != nil {
		t.Fatal(err)
	}
	if merged, err := r.MergeAutomatic(ctx, &current, &candidate); err != nil || merged {
		t.Fatal("incident evidence overwritten", err)
	}
	db.Exec("DELETE FROM database_replica_incident_guides")
	manual := candidate
	manual.Model = gorm.Model{}
	manual.TriggerSource = dbbiz.DatabaseReplicationCheckTriggerManual
	manual.RetentionClass = "manual"
	manual.OperatorID = 1
	if err := r.Create(ctx, &manual); err != nil {
		t.Fatal(err)
	}
	newest := newer.Add(time.Minute)
	candidate.CheckedAt = &newest
	if merged, err := r.MergeAutomatic(ctx, &current, &candidate); err != nil || merged {
		t.Fatal("merged across intervening evidence", err)
	}
	if merged, err := r.MergeAutomatic(ctx, &manual, &candidate); err != nil || merged {
		t.Fatal("manual snapshot overwritten", err)
	}
}
