package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	driver "github.com/go-sql-driver/mysql"
	"github.com/ydcloud-dy/opshub/pkg/agentlogs"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestApplicationLogBackfillTenantAndOriginalTime(t *testing.T) {
	now := time.Now().UTC()
	at := now.Add(-2 * time.Hour)
	src := model.ApplicationLogSource{ID: 41, Application: "twms-brace-zuul", Directory: "/var/example/logs"}
	job := model.ApplicationLogBackfill{File: "log_warn.log", StartAt: at.Add(-time.Second), EndAt: at.Add(time.Second)}
	body, n, err := backfillLokiBody(src, job, []agentlogs.BackfillEntry{{Timestamp: at.UnixNano(), Level: "WARN", Message: "password=masked-by-server"}}, now)
	if err != nil || n != 1 || bytes.Contains(body, []byte("masked-by-server")) || !bytes.Contains(body, []byte(fmt.Sprint(at.UnixNano()))) {
		t.Fatalf("backfill record lost original time or was not redacted: %q, %d, %v", body, n, err)
	}
	type request struct {
		Path   string
		Tenant string
	}
	requests := make(chan request, 3)
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- request{r.URL.Path, r.Header.Get("X-Scope-OrgID")}
		if r.URL.Path == "/loki/api/v1/push" {
			w.WriteHeader(204)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": "vector", "result": []any{}}})
	}))
	defer mock.Close()
	loki := &ApplicationLogLoki{base: mock.URL, client: mock.Client()}
	ctx := context.Background()
	if err := loki.Historical().Push(ctx, src.ID, bytes.NewReader(body), "application/json"); err != nil {
		t.Fatal(err)
	}
	if _, err := loki.Count(ctx, src.ID, model.ApplicationLogRule{Level: "WARN"}, now, 60); err != nil {
		t.Fatal(err)
	}
	if historical, live := <-requests, <-requests; historical != (request{"/loki/api/v1/push", "opshub-app-source-41-history"}) ||
		live != (request{"/loki/api/v1/query", "opshub-app-source-41"}) {
		t.Fatalf("live and backfill used unexpected tenants: %v, %v", historical, live)
	}
}

func TestMySQLApplicationLogBackfillResumesWithoutChangingLiveState(t *testing.T) {
	dsn := os.Getenv("OPSHUB_WRITE_TEST_DSN")
	if dsn == "" {
		t.Skip("isolated MySQL required")
	}
	config, err := driver.ParseDSN(dsn)
	if err != nil || !strings.HasPrefix(config.DBName, "write_reduction_qa") {
		t.Fatal("isolated write_reduction_qa database required")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	conn, _ := db.DB()
	defer conn.Close()
	models := []any{&model.ApplicationLogSource{}, &model.ApplicationLogBackfill{}}
	if err := db.AutoMigrate(models...); err != nil {
		t.Fatal(err)
	}
	defer db.Migrator().DropTable(models...)
	if err := db.Exec("CREATE TABLE hosts (id bigint unsigned PRIMARY KEY, agent_version varchar(60), agent_last_report_at datetime(3), agent_last_heartbeat_at datetime(3), deleted_at datetime(3))").Error; err != nil {
		t.Fatal(err)
	}
	defer db.Exec("DROP TABLE hosts")

	now := applicationLogNow()
	if err := db.Exec("INSERT INTO hosts (id, agent_version, agent_last_report_at, agent_last_heartbeat_at) VALUES (1, ?, ?, ?)", agentlogs.BackfillMinVersion, now, now).Error; err != nil {
		t.Fatal(err)
	}
	src := model.ApplicationLogSource{
		ID: 41, HostID: 1, Application: "twms-brace-zuul", Name: "Zuul", Directory: "/var/example/logs", Files: []string{"log_warn.log"},
		CollectorMode: "agent", Enabled: true, CreatedAt: now.Add(-2 * time.Minute), LastHeartbeatAt: &now,
		ControlRevision: 1, AppliedControlRevision: 1,
	}
	src.AppliedRevision = ApplicationLogAgentSource(src).Revision
	if err := db.Create(&src).Error; err != nil {
		t.Fatal(err)
	}
	var pushes atomic.Int32
	loki := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Scope-OrgID") != "opshub-app-source-41-history" {
			w.WriteHeader(400)
			return
		}
		pushes.Add(1)
		w.WriteHeader(204)
	}))
	defer loki.Close()
	svc := NewApplicationLogService(db)
	svc.Loki = &ApplicationLogLoki{base: loki.URL, client: loki.Client()}
	ctx := context.Background()
	req := ApplicationLogBackfillRequest{File: "log_warn.log", StartAt: now.Add(-2 * time.Hour), EndAt: now.Add(-3 * time.Minute)}
	job, err := svc.StartBackfill(ctx, src, req)
	if err != nil {
		t.Fatal(err)
	}
	stamp := now.Add(-time.Hour).UnixNano()
	batch := agentlogs.BackfillBatch{
		Snapshot: strings.Repeat("a", 64), SnapshotBytes: 10, NextOffset: 5,
		Entries: []agentlogs.BackfillEntry{{Timestamp: stamp, Level: "WARN", Message: "before collection"}},
	}
	for i := 0; i < 2; i++ {
		if err := svc.AcceptBackfill(ctx, src, job.ID, batch); err != nil {
			t.Fatal(err)
		}
	}
	if pushes.Load() != 1 {
		t.Fatalf("acknowledged retry was written again: %d pushes", pushes.Load())
	}
	if _, err := svc.SetBackfillState(ctx, src.ID, job.ID, "pause"); err != nil {
		t.Fatal(err)
	}
	if task, err := svc.AgentBackfill(ctx, 1); err != nil || task != nil {
		t.Fatalf("paused task was assigned: %+v, %v", task, err)
	}
	if _, err := svc.SetBackfillState(ctx, src.ID, job.ID, "resume"); err != nil {
		t.Fatal(err)
	}
	if task, err := svc.AgentBackfill(ctx, 1); err != nil || task == nil || task.Offset != 5 || task.Snapshot != batch.Snapshot {
		t.Fatalf("task did not resume at its previous offset: %+v, %v", task, err)
	}
	batch.Offset, batch.NextOffset, batch.Done = 5, 10, true
	if err := svc.AcceptBackfill(ctx, src, job.ID, batch); err != nil {
		t.Fatal(err)
	}
	if err := db.First(&job, job.ID).Error; err != nil || job.Imported != 2 || job.Status != "completed" {
		t.Fatalf("backfill completion incorrect: %+v, %v", job, err)
	}
	live, err := svc.GetSource(ctx, src.ID)
	if err != nil || live.LastIngestedAt != nil || live.LastPushError != "" || !ApplicationLogHealthy(live, now) {
		t.Fatalf("backfill altered live ingestion or health: %+v, %v", live, err)
	}
}
