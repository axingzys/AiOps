package server

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	driver "github.com/go-sql-driver/mysql"
	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
	"github.com/ydcloud-dy/opshub/plugins/nginx/repository"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func retentionTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("OPSHUB_NGINX_RETENTION_TEST_DSN")
	if dsn == "" {
		t.Skip("OPSHUB_NGINX_RETENTION_TEST_DSN is not set")
	}
	cfg, err := driver.ParseDSN(dsn)
	if err != nil || !strings.HasPrefix(cfg.DBName, "opshub_retention_test_") {
		t.Fatal("retention integration tests require a disposable opshub_retention_test_ database")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open disposable MySQL database: %v", err)
	}
	connection, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = connection.Close() })
	if err := db.Exec("CREATE TABLE IF NOT EXISTS sys_config (`key` varchar(255) PRIMARY KEY, `value` text, deleted_at datetime NULL)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("REPLACE INTO sys_config (`key`,`value`) VALUES ('log_retention_deletion_enabled','true')").Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Exec("DROP TABLE IF EXISTS sys_config") })
	models := []interface{}{&model.NginxParseFailureSample{}, &model.NginxCollectBatch{}, &model.NginxRetentionCleanupAudit{}}
	if err := db.AutoMigrate(models...); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Migrator().DropTable(models...); err != nil {
			t.Errorf("drop owned test tables: %v", err)
		}
	})
	return db
}

func seedRetentionSamples(t *testing.T, db *gorm.DB, now time.Time, expired int) {
	t.Helper()
	items := make([]model.NginxParseFailureSample, 0, expired+2)
	for i := 0; i < expired; i++ {
		items = append(items, model.NginxParseFailureSample{SourceID: 1, CreatedAt: now.AddDate(0, 0, -100)})
	}
	items = append(items,
		model.NginxParseFailureSample{SourceID: 1, CreatedAt: now},
		model.NginxParseFailureSample{SourceID: 2, CreatedAt: now.AddDate(0, 0, -100)},
	)
	if err := db.CreateInBatches(items, 500).Error; err != nil {
		t.Fatal(err)
	}
}

func TestMySQLRetentionCleanupBatchesPreserveOtherSourcesAndRecentRows(t *testing.T) {
	db := retentionTestDB(t)
	now := time.Now()
	expired := retentionDeleteBatchSize*2 + 17
	seedRetentionSamples(t, db, now, expired)
	handler := &Handler{db: db, repo: repository.NewNginxRepository(db)}
	batch, result, err := handler.executeRetentionCleanup(buildRetentionCleanupPlan(1, 30, 0, now), "manual")
	if err != nil {
		t.Fatal(err)
	}
	if result.DeletedRows != int64(expired) || batch.LineInserted != int64(expired) || batch.Status != collectBatchStatusSuccess {
		t.Fatalf("incorrect cleanup result: deleted=%d inserted=%d status=%s", result.DeletedRows, batch.LineInserted, batch.Status)
	}
	var remaining []model.NginxParseFailureSample
	if err := db.Order("id").Find(&remaining).Error; err != nil {
		t.Fatal(err)
	}
	if len(remaining) != 2 || remaining[0].SourceID != 1 || remaining[1].SourceID != 2 {
		t.Fatalf("cleanup removed retained or other-source rows: %#v", remaining)
	}
	if !db.Migrator().HasIndex(&model.NginxParseFailureSample{}, "idx_nginx_parse_failure_source_created") {
		t.Fatal("missing source/cutoff index")
	}
}

func TestMySQLRetentionCleanupKeepsCommittedProgressAfterLaterBatchFails(t *testing.T) {
	db := retentionTestDB(t)
	now := time.Now()
	seedRetentionSamples(t, db, now, retentionDeleteBatchSize+17)
	injected := errors.New("injected later-batch failure")
	deletes := 0
	if err := db.Callback().Delete().Before("gorm:delete").Register("test:retention_failure", func(tx *gorm.DB) {
		if tx.Statement.Table == "nginx_parse_failure_samples" {
			deletes++
			if deletes == 2 {
				tx.AddError(injected)
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Callback().Delete().Remove("test:retention_failure") })
	handler := &Handler{db: db, repo: repository.NewNginxRepository(db)}
	batch, _, err := handler.executeRetentionCleanup(buildRetentionCleanupPlan(1, 30, 0, now), "manual")
	if !errors.Is(err, injected) {
		t.Fatalf("expected injected error, got %v", err)
	}
	var remaining int64
	if err := db.Model(&model.NginxParseFailureSample{}).Count(&remaining).Error; err != nil {
		t.Fatal(err)
	}
	if remaining != 19 {
		t.Fatalf("successful batch was rolled back: %d rows remain, want 19", remaining)
	}
	if batch.Status != collectBatchStatusFailed || batch.LineInserted != retentionDeleteBatchSize {
		t.Fatalf("failed task lost committed progress: %#v", batch)
	}
	var audit model.NginxRetentionCleanupAudit
	if err := db.Where("collect_batch_id = ?", batch.ID).First(&audit).Error; err != nil {
		t.Fatal(err)
	}
	if audit.RowsDeleted != retentionDeleteBatchSize || audit.Status != collectBatchStatusFailed {
		t.Fatalf("failed audit lost committed progress: %#v", audit)
	}
}
