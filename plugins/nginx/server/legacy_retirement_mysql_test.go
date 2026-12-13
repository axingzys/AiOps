package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	mysqlDriver "github.com/go-sql-driver/mysql"
	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
	"github.com/ydcloud-dy/opshub/plugins/nginx/repository"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestMySQLNginxWithoutLegacyTables(t *testing.T) {
	dsn := os.Getenv("OPSHUB_NGINX_RETIREMENT_TEST_DSN")
	if dsn == "" {
		t.Skip("isolated MySQL fixture required")
	}
	cfg, err := mysqlDriver.ParseDSN(dsn)
	if err != nil || !strings.HasPrefix(cfg.DBName, "retirement_qa") {
		t.Fatal("isolated retirement_qa database required")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, v := range []string{repository.AccessHistoryTable, repository.FlatAccessHistoryTable, repository.FactHistoryTable} {
			db.Exec("DROP VIEW IF EXISTS " + v)
		}
		for _, m := range model.SchemaModels() {
			db.Migrator().DropTable(m)
		}
		if pool, e := db.DB(); e == nil {
			pool.Close()
		}
	})
	checkNoLegacy := func() {
		t.Helper()
		for _, table := range []string{"nginx_access_logs", "nginx_daily_stats", "nginx_hourly_stats"} {
			if db.Migrator().HasTable(table) {
				t.Fatalf("retired table recreated: %s", table)
			}
		}
	}
	if err := AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	if err := repository.EnsureHistoryViews(db); err != nil {
		t.Fatal(err)
	}
	checkNoLegacy()
	source := model.NginxSource{ID: 1, Name: "retirement-qa"}
	if err := db.Create(&source).Error; err != nil {
		t.Fatal(err)
	}
	h := &Handler{db: db, repo: repository.NewNginxRepository(db)}
	now := time.Now().Truncate(time.Second).Add(-10 * time.Minute)
	logs := []model.NginxAccessLog{
		{SourceID: 1, Timestamp: now, RemoteAddr: "10.0.0.1", URI: "/one", Host: "qa.example", Method: "GET", Status: 200, RequestType: "page", RawHash: "retirement-one", LineHash: "line-one"},
		{SourceID: 1, Timestamp: now.Add(time.Second), RemoteAddr: "10.0.0.2", URI: "/.env", Host: "qa.example", Method: "GET", Status: 403, RawHash: "retirement-two", LineHash: "line-two"},
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		facts, e := h.buildFactAccessLogs(tx, logs)
		if e != nil {
			return e
		}
		return tx.CreateInBatches(facts, 500).Error
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.rebuildAggregatesForInsertedLogs(1, logs); err != nil {
		t.Fatal(err)
	}
	items, total, _, err := h.repo.ListAccessLogs(1, 1, 20, nil, nil, nil)
	if err != nil || total != 2 || len(items) != 2 {
		t.Fatalf("fact reader: %d %v", total, err)
	}
	daily, err := h.repo.ListDailyStats(1, now.Add(-48*time.Hour), now.Add(48*time.Hour))
	if err != nil || len(daily) != 1 || daily[0].TotalRequests != 2 {
		t.Fatalf("daily report: %+v %v", daily, err)
	}
	hourly, err := h.repo.ListHourlyStats(1, now.Add(-time.Hour), now.Add(time.Hour))
	if err != nil || len(hourly) != 1 || hourly[0].TotalRequests != 2 {
		t.Fatalf("hourly report: %+v %v", hourly, err)
	}
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodGet, "/?sourceId=1", nil)
	exported, n, err := h.loadExportAccessLogs(ctx, &source)
	if err != nil || n != 2 || len(exported) != 2 {
		t.Fatalf("export: %d %v", n, err)
	}
	id := uint(1)
	empty, origin, err := h.loadAnalysisRows(&id, now.Add(48*time.Hour), now.Add(49*time.Hour))
	if err != nil || len(empty) != 0 || origin != "nginx_fact_access_logs" {
		t.Fatalf("empty analysis: %s %v", origin, err)
	}
	newRows, duplicates, err := filterDuplicateAccessLogs(db, 1, logs)
	if err != nil || len(newRows) != 0 || duplicates != 2 {
		t.Fatalf("replay: %d %v", duplicates, err)
	}
	// Both migration entrypoints share the native schema list, including a
	// repeat startup after data has been collected.
	if err := AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	if err := repository.EnsureHistoryViews(db); err != nil {
		t.Fatal(err)
	}
	checkNoLegacy()
	var dependent int64
	db.Raw("SELECT COUNT(*) FROM information_schema.views WHERE table_schema=DATABASE() AND view_definition LIKE '%nginx_access_logs%'").Scan(&dependent)
	if dependent != 0 {
		t.Fatal("fact-only views retain old table dependency")
	}
	if err := h.repo.DeleteSource(1); err != nil {
		t.Fatal("source deletion still needs retired tables", err)
	}
}
