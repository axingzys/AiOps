package server

import (
	"encoding/json"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/pkg/middleware"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	auditbiz "github.com/ydcloud-dy/opshub/internal/biz/audit"
	"github.com/ydcloud-dy/opshub/pkg/logpolicy"
	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
	"github.com/ydcloud-dy/opshub/plugins/nginx/repository"
	"gorm.io/gorm"
)

func historyGovernanceDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := retentionTestDB(t)
	models := []interface{}{&model.NginxSource{}, &model.NginxAccessLog{}, &model.NginxFactAccessLog{}, &model.NginxDimIP{}, &model.NginxDimURL{}, &model.NginxDimReferer{}, &model.NginxDimUserAgent{}, &model.NginxSecurityEvent{}, &model.NginxSession{}, &model.NginxAggHourly{}, &model.NginxAggDaily{}}
	if err := db.AutoMigrate(models...); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Exec("DROP VIEW IF EXISTS " + repository.FlatAccessHistoryTable)
		db.Exec("DROP VIEW IF EXISTS " + repository.AccessHistoryTable)
		db.Exec("DROP VIEW IF EXISTS " + repository.FactHistoryTable)
		if err := db.Migrator().DropTable(models...); err != nil {
			t.Error(err)
		}
	})
	if err := repository.EnsureHistoryViews(db); err != nil {
		t.Fatal(err)
	}
	// A platform restart must not disable collection when views already exist.
	if err := repository.EnsureHistoryViews(db); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestMySQLHistoryKeepsLegacyOnlyRowsAndFactReplay(t *testing.T) {
	db := historyGovernanceDB(t)
	now := time.Now().Truncate(time.Second)
	handler := &Handler{db: db, repo: repository.NewNginxRepository(db)}
	old := []model.NginxAccessLog{
		{ID: 1, SourceID: 1, Timestamp: now, RawHash: "duplicate", RemoteAddr: "10.0.0.1", URI: "/dup", Country: "CN", Status: 200, RequestType: "page"},
		{ID: 2, SourceID: 1, Timestamp: now, RawHash: "legacy-only", RemoteAddr: "10.0.0.2", URI: "/legacy", Country: "US", Host: "legacy.example", Browser: "Firefox", HTTPReferer: "https://ref.example/old", DeviceType: "mobile", Status: 200, RequestType: "page"},
		{ID: 3, SourceID: 1, Timestamp: now, RemoteAddr: "10.0.0.3", URI: "/unknown-hash", Status: 200},
		{ID: 5005, SourceID: 1, Timestamp: now, RawHash: "boundary-legacy", RemoteAddr: "10.0.0.5", URI: "/boundary", Status: 200},
	}
	if err := db.Create(&old).Error; err != nil {
		t.Fatal(err)
	}
	incoming := []model.NginxAccessLog{old[0], {SourceID: 1, Timestamp: now, RawHash: "fact-only", RemoteAddr: "10.0.0.4", URI: "/fact", Country: "GB", Status: 500, RequestType: "page", RemoteUser: "user", Request: "GET /fact HTTP/1.1"}}
	facts, err := handler.buildFactAccessLogs(db, incoming)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&facts).Error; err != nil {
		t.Fatal(err)
	}
	if err := repository.EnsureHistoryViews(db); err != nil {
		t.Fatal(err)
	}
	views, total, _, err := handler.repo.ListFactAccessLogsWithDimensions(1, 1, 20, nil, nil, nil)
	if err != nil || total != 5 || len(views) != 5 {
		t.Fatalf("mixed history count=%d len=%d err=%v", total, len(views), err)
	}
	seen := map[string]bool{}
	for _, view := range views {
		seen[view.URI] = true
	}
	for _, path := range []string{"/dup", "/fact", "/legacy", "/unknown-hash"} {
		if !seen[path] {
			t.Fatalf("lost history path %s: %#v", path, views)
		}
	}
	sourceID := uint(1)
	value, sample, err := handler.queryAlertMetricValue(&model.NginxAlertRule{SourceID: &sourceID, WindowMinutes: 5, Metric: "5xx_count"}, now.Add(time.Second))
	if err != nil || value != 1 || sample != 5 {
		t.Fatalf("new fact-only errors disappeared from alerts: %v %d %v", value, sample, err)
	}
	pages, err := handler.getOverviewTopPages(1, now.Add(-time.Minute), now.Add(time.Minute), 20, "request", "legacy.example")
	if err != nil || len(pages) != 1 || pages[0].Path != "/legacy" {
		t.Fatalf("legacy domain/page dimension lost: %+v %v", pages, err)
	}
	geo, err := handler.getOverviewGeoStats(1, now.Add(-time.Minute), now.Add(time.Minute), "global", "request", "legacy.example")
	if err != nil || len(geo) != 1 || geo[0].Country != "US" {
		t.Fatalf("legacy geo dimension lost: %+v %v", geo, err)
	}

	newLogs, duplicates, err := filterDuplicateAccessLogs(db, 1, append(incoming, old[1]))
	if err != nil || duplicates != 3 || len(newLogs) != 0 {
		t.Fatalf("replay changed after legacy writer stopped: %d %d %v", duplicates, len(newLogs), err)
	}
	var request struct{ RemoteUser, Request string }
	if err := db.Table(repository.AccessHistoryTable).Where("raw_hash=?", "fact-only").First(&request).Error; err != nil || request.RemoteUser != "user" || request.Request == "" {
		t.Fatalf("lost original request metadata: %+v %v", request, err)
	}
	// Cross the batching boundary with IDs colliding across history origins.
	more := make([]model.NginxFactAccessLog, 5001)
	for i := range more {
		more[i] = model.NginxFactAccessLog{ID: uint64(i + 10), SourceID: 1, Timestamp: now, RawHash: fmt.Sprintf("more-%d", i), Status: 200, IPID: facts[0].IPID, URLID: facts[0].URLID, IsPV: true, IncludeInPV: true}
	}
	if err := db.CreateInBatches(more, 500).Error; err != nil {
		t.Fatal(err)
	}
	acc, err := handler.aggregateAccessLogs(aggregationRebuildPlan{sourceID: 1, startTime: now.Add(-time.Minute), endTime: now.Add(time.Minute)})
	if err != nil || acc.total != 5006 {
		t.Fatalf("history aggregation lost/duplicated rows at page boundary: total=%v err=%v", acc, err)
	}
	seenIDs := map[string]bool{}
	for page := 1; page <= 3; page++ {
		items, total, _, err := handler.repo.ListAccessLogs(1, page, 2000, nil, nil, nil)
		if err != nil || total != 5006 {
			t.Fatalf("bounded history page: %d %v", total, err)
		}
		for _, item := range items {
			key := fmt.Sprintf("%d:%s", item.ID, item.RawHash)
			if seenIDs[key] {
				t.Fatalf("duplicate paged row %s", key)
			}
			seenIDs[key] = true
		}
	}
	if len(seenIDs) != 5006 {
		t.Fatalf("missing rows from bounded pages: %d", len(seenIDs))
	}

	var oldCount int64
	db.Model(&model.NginxAccessLog{}).Count(&oldCount)
	if oldCount != 4 {
		t.Fatal("history was mutated")
	}
}

func TestMySQLCoveredLegacyRetirementKeepsReadersExportAndReplay(t *testing.T) {
	db := historyGovernanceDB(t)
	now := time.Now().Truncate(time.Second)
	h := &Handler{db: db, repo: repository.NewNginxRepository(db)}
	old := []model.NginxAccessLog{
		{ID: 10, SourceID: 1, Timestamp: now, RawHash: "retire-covered-1", LineHash: "line-1", RemoteAddr: "10.0.0.1", URI: "/one", Host: "app.example", Country: "CN", Status: 200, Method: "GET", RequestType: "page"},
		{ID: 20, SourceID: 1, Timestamp: now.Add(time.Second), RawHash: "retire-covered-2", LineHash: "line-2", RemoteAddr: "10.0.0.2", URI: "/.env", Host: "app.example", Country: "US", Status: 403, Method: "GET"},
	}
	if err := db.Create(&old).Error; err != nil {
		t.Fatal(err)
	}
	facts, err := h.buildFactAccessLogs(db, old)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Create(&facts).Error; err != nil {
		t.Fatal(err)
	}
	if err = h.recordSecurityEvents(db, facts, map[string]model.NginxAccessLog{old[0].RawHash: old[0], old[1].RawHash: old[1]}); err != nil {
		t.Fatal(err)
	}
	before, total, _, err := h.repo.ListFactAccessLogsWithDimensions(1, 1, 50, nil, nil, nil)
	if err != nil || total != 2 {
		t.Fatal(total, err)
	}
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodGet, "/?sourceId=1", nil)
	exportBefore, exported, err := h.loadExportAccessLogs(ctx, &model.NginxSource{ID: 1})
	if err != nil || exported != 2 {
		t.Fatal(exported, err)
	}
	events := func() string {
		var rows []struct {
			FactID       uint64
			RawHash, URI string
		}
		if err := db.Table("nginx_security_events e").Select("e.fact_id,f.raw_hash,u.url_path AS uri").Joins("JOIN nginx_fact_access_logs f ON f.id=e.fact_id").Joins("JOIN nginx_dim_url u ON u.id=f.url_id").Order("e.id").Scan(&rows).Error; err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(rows)
		return string(b)
	}
	eventBefore := events()
	plan := aggregationRebuildPlan{sourceID: 1, startTime: now.Add(-time.Minute), endTime: now.Add(time.Minute)}
	aggBefore, err := h.aggregateAccessLogs(plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("TRUNCATE TABLE nginx_access_logs").Error; err != nil {
		t.Fatal(err)
	}
	if err := repository.EnsureHistoryViews(db); err != nil {
		t.Fatal(err)
	}
	after, total, _, err := h.repo.ListFactAccessLogsWithDimensions(1, 1, 50, nil, nil, nil)
	if err != nil || total != 2 || !reflect.DeepEqual(before, after) {
		t.Fatalf("reader changed: %d %v", total, err)
	}
	exportAfter, exported, err := h.loadExportAccessLogs(ctx, &model.NginxSource{ID: 1})
	if err != nil || exported != 2 || !reflect.DeepEqual(exportBefore, exportAfter) {
		t.Fatalf("export changed: %d %v", exported, err)
	}
	if events() != eventBefore {
		t.Fatal("security context lost")
	}
	aggAfter, err := h.aggregateAccessLogs(plan)
	if err != nil || aggBefore.total != aggAfter.total || aggAfter.total != 2 {
		t.Fatalf("aggregation changed: %v", err)
	}
	logs, duplicates, err := filterDuplicateAccessLogs(db, 1, old)
	if err != nil || len(logs) != 0 || duplicates != 2 {
		t.Fatalf("replay after retirement: %d %d %v", len(logs), duplicates, err)
	}
	if db.Migrator().HasIndex(&model.NginxFactAccessLog{}, "idx_nginx_fact_access_logs_line_hash") {
		t.Fatal("ORM recreated retired line-hash index")
	}
}

func TestMySQLIndependentRetentionAndClosedDeletionGate(t *testing.T) {
	db := historyGovernanceDB(t)
	now := time.Now().Truncate(time.Second)
	handler := &Handler{db: db, repo: repository.NewNginxRepository(db)}
	source := &model.NginxSource{ID: 1, RetentionDays: 7, SecurityRetentionDays: 30, SecurityHighRetentionDays: 90, SessionRetentionDays: 14, HourlyRetentionDays: 90, DailyRetentionDays: 180, TaskRetentionDays: 90}
	plan := buildSourceRetentionPlan(source, 3, now)
	entries := []model.NginxSecurityEvent{{SourceID: 1, FactID: 1, EventType: "bad_request", DetectedAt: now.AddDate(0, 0, -40), Severity: "warning"}, {SourceID: 1, FactID: 2, EventType: "sensitive_path_probe", DetectedAt: now.AddDate(0, 0, -40), Severity: "high"}, {SourceID: 1, FactID: 3, EventType: "path_traversal", DetectedAt: now.AddDate(0, 0, -100), Severity: "critical"}}
	if err := db.Create(&entries).Error; err != nil {
		t.Fatal(err)
	}
	preview, err := handler.inspectRetentionCleanup(plan)
	if err != nil || preview.SecurityEventRows != 2 || preview.SecurityHighRows != 1 || !preview.HourlyCutoff.Equal(now.AddDate(0, 0, -90)) || !preview.DetailCutoff.Equal(now.AddDate(0, 0, -3)) {
		t.Fatalf("independent preview: %+v %v", preview, err)
	}
	if err := db.Exec("UPDATE sys_config SET value='false' WHERE `key`=?", logpolicy.DeletionKey).Error; err != nil {
		t.Fatal(err)
	}
	if _, _, err := handler.executeRetentionCleanup(plan, "manual"); err == nil {
		t.Fatal("closed gate permitted deletion")
	}
	if err := handler.RunDueRetentionCleanups(t.Context()); err != nil {
		t.Fatal(err)
	}
	var remaining int64
	db.Model(&model.NginxSecurityEvent{}).Count(&remaining)
	if remaining != 3 {
		t.Fatal("preview or closed gate removed events")
	}
	var batches int64
	db.Model(&model.NginxCollectBatch{}).Count(&batches)
	if batches != 0 {
		t.Fatal("closed gate created a misleading execution task")
	}
}

func TestMySQLAuditPreviewProtectsErrorsAndCriticalHistory(t *testing.T) {
	db := retentionTestDB(t)
	if err := db.AutoMigrate(&auditbiz.SysOperationLog{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Migrator().DropTable(&auditbiz.SysOperationLog{}) })
	now := time.Now().Truncate(time.Second)
	logs := []auditbiz.SysOperationLog{
		{Method: "POST", Path: "/api/v1/public/application-logs/4/push", Status: 204, CreatedAt: now.AddDate(0, 0, -8)},
		{Method: "POST", Path: "/api/v1/public/application-logs/4/push", Status: 503, CreatedAt: now.AddDate(0, 0, -8)},
		{Method: "GET", Path: "/api/v1/database/export", Status: 200, CreatedAt: now.AddDate(0, 0, -35)},
		{Method: "DELETE", Path: "/api/v1/hosts/1", Status: 200, CreatedAt: now.AddDate(0, 0, -100)},
		{Method: "GET", Path: "/api/v1/hosts", Status: 200, CreatedAt: now.AddDate(0, 0, -31)},
		{Method: "GET", Path: "/api/v1/hosts", Status: 500, CreatedAt: now.AddDate(0, 0, -100)},
		// Old HTTP-200 responses have no recorded business code: retain the old
		// ordinary period instead of assuming these machine requests succeeded.
		{Method: "POST", Path: "/api/v1/desktop-sessions/4/recording/chunks", Status: 200, CreatedAt: now.AddDate(0, 0, -8)},
		{Method: "GET", Path: "/api/v1/public/application-log-agent/config", Status: 200, CreatedAt: now.AddDate(0, 0, -8)},
	}
	if err := db.Create(&logs).Error; err != nil {
		t.Fatal(err)
	}
	buckets, err := logpolicy.PreviewAudit(db, logpolicy.AuditRetention{StandardDays: 30, CriticalDays: 90, TransportDays: 7}, now)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, b := range buckets {
		got[b.Class] = b.Rows
	}
	if got["transport"] != 1 || got["standard"] != 1 || got["critical"] != 2 {
		t.Fatalf("unsafe legacy audit classification: %+v", buckets)
	}
	var count int64
	db.Model(&auditbiz.SysOperationLog{}).Count(&count)
	if count != 8 {
		t.Fatal("preview mutated audit history")
	}
}

func TestMySQLAuditRetainsBusinessErrorsFromExcludedAgentRoute(t *testing.T) {
	db := retentionTestDB(t)
	if err := db.AutoMigrate(&auditbiz.SysOperationLog{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Migrator().DropTable(&auditbiz.SysOperationLog{}) })
	router := gin.New()
	router.Use(middleware.AuditLogOperation(db))
	router.POST("/api/v1/public/agents/report", func(c *gin.Context) {
		if c.Query("bad") == "1" {
			response.ErrorCode(c, 400, "private failure payload")
		} else {
			response.Success(c, nil)
		}
	})
	router.GET("/api/v1/hosts/1", func(c *gin.Context) { response.ErrorCode(c, 500, "private host failure") })
	for _, path := range []string{"/api/v1/public/agents/report?bad=1", "/api/v1/public/agents/report", "/api/v1/hosts/1"} {
		recorder := httptest.NewRecorder()
		method := http.MethodPost
		if path == "/api/v1/hosts/1" {
			method = http.MethodGet
		}
		router.ServeHTTP(recorder, httptest.NewRequest(method, path, nil))
		if recorder.Code != 200 {
			t.Fatal("audit changed the Agent protocol")
		}
	}
	deadline := time.Now().Add(time.Second)
	var logs []auditbiz.SysOperationLog
	for time.Now().Before(deadline) {
		db.Find(&logs)
		if len(logs) == 3 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	critical, recovered := 0, 0
	for _, log := range logs {
		if log.Status != 200 || strings.Contains(log.ErrorMsg, "private") {
			t.Fatal("protocol changed or response body persisted")
		}
		if log.RetentionClass == "critical" && log.ErrorMsg != "" {
			critical++
		}
		if log.Action == "report_recovered" && log.ErrorMsg == "" {
			recovered++
		}
	}
	if len(logs) != 3 || critical != 2 || recovered != 1 {
		t.Fatalf("business errors or recovery audit lost: %+v", logs)
	}
}
