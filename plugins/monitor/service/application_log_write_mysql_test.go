package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	driver "github.com/go-sql-driver/mysql"
	"github.com/ydcloud-dy/opshub/internal/biz/inspection"
	"github.com/ydcloud-dy/opshub/pkg/logpolicy"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestMySQLApplicationEvaluationOverwritesLatestAndRetainsIncidents(t *testing.T) {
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
	models := []any{&model.ApplicationLogSource{}, &model.ApplicationLogRule{}, &model.ApplicationLogCheck{}, &model.ApplicationLogIncident{}, &model.ApplicationLogNotification{}, &model.ApplicationLogRuleEvent{}, &model.ApplicationLogDiscovery{}}
	if err := db.AutoMigrate(models...); err != nil {
		t.Fatal(err)
	}
	defer db.Migrator().DropTable(models...)
	if err := db.Exec("CREATE TABLE sys_config (`key` varchar(100) PRIMARY KEY,value text,deleted_at datetime(3))").Error; err != nil {
		t.Fatal(err)
	}
	defer db.Exec("DROP TABLE sys_config")
	now := applicationLogNow()
	before := now.Add(-10 * time.Minute)
	src := model.ApplicationLogSource{ID: 1, HostID: 1, Name: "service", Application: "service", Enabled: true, CollectorMode: "alloy", LastHeartbeatAt: &now, EnabledAt: &before}
	if err := db.Create(&src).Error; err != nil {
		t.Fatal(err)
	}
	rule := model.ApplicationLogRule{ID: 1, SourceID: 1, Name: "errors", Enabled: true, Revision: 1, EnabledAt: &before, WindowSeconds: 60, Threshold: 1, TriggerCount: 2, RecoverThreshold: 0, RecoverCount: 2, Status: "normal"}
	if err := db.Create(&rule).Error; err != nil {
		t.Fatal(err)
	}
	old := model.ApplicationLogCheck{RuleID: 1, Revision: 1, Status: "normal", CheckedAt: now.AddDate(0, 0, -100)}
	if err := db.Create(&old).Error; err != nil {
		t.Fatal(err)
	}
	var count atomic.Int64
	var unavailable atomic.Bool
	loki := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if unavailable.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/query_range") {
			fmt.Fprint(w, `{"status":"success","data":{"resultType":"streams","result":[]}}`)
			return
		}
		fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":[{"value":[1,"%d"]}]}}`, count.Load())
	}))
	defer loki.Close()
	s := NewApplicationLogService(db)
	s.Loki = &ApplicationLogLoki{base: loki.URL, client: loki.Client()}
	evaluate := func(n int64) model.ApplicationLogRule {
		t.Helper()
		count.Store(n)
		if err := db.Model(&model.ApplicationLogRule{}).Where("id=1").Update("last_evaluated_at", before).Error; err != nil {
			t.Fatal(err)
		}
		if err := s.Evaluate(context.Background(), 1); err != nil {
			t.Fatal(err)
		}
		var r model.ApplicationLogRule
		if err := db.First(&r, 1).Error; err != nil {
			t.Fatal(err)
		}
		return r
	}
	for i := 0; i < 5; i++ {
		r := evaluate(0)
		if r.Status != "normal" || r.CurrentCount == nil || *r.CurrentCount != 0 {
			t.Fatalf("normal snapshot lost: %+v", r)
		}
	}
	if r := evaluate(2); r.Status != "pending" {
		t.Fatal("trigger streak lost")
	}
	if r := evaluate(2); r.Status != "firing" || r.ActiveIncidentID == nil {
		t.Fatal("incident not opened")
	}
	if r := evaluate(0); r.Status != "firing" {
		t.Fatal("recovered before threshold")
	}
	r := evaluate(0)
	if r.Status != "normal" || r.ActiveIncidentID != nil {
		t.Fatal("recovery not retained")
	}
	var incident model.ApplicationLogIncident
	if err := db.First(&incident).Error; err != nil || incident.Status != "recovered" || incident.RecoveredAt == nil {
		t.Fatalf("recovery evidence lost: %v %+v", err, incident)
	}
	check, ok := currentApplicationLogCheck(r, applicationLogNow().Add(time.Second))
	if !ok || check.Count == nil || *check.Count != 0 || check.Revision != 1 {
		t.Fatal("inspection cannot read current evaluation")
	}
	if _, ok := currentApplicationLogCheck(r, before); ok {
		t.Fatal("future evaluation used in historical report")
	}
	var rows int64
	db.Model(&model.ApplicationLogCheck{}).Count(&rows)
	if rows != 1 {
		t.Fatalf("evaluations appended %d historical checks", rows-1)
	}
	assertLatest := func(want model.ApplicationLogRule) {
		t.Helper()
		var latest model.ApplicationLogCheck
		if err := db.First(&latest).Error; err != nil {
			t.Fatal(err)
		}
		if latest.ID != old.ID || latest.Revision != want.Revision || latest.Status != want.Status || latest.Error != want.LastError || !latest.CheckedAt.Equal(*want.LastEvaluatedAt) || (latest.Count == nil) != (want.CurrentCount == nil) || (latest.Count != nil && *latest.Count != *want.CurrentCount) {
			t.Fatalf("latest evaluation lost: check=%+v rule=%+v", latest, want)
		}
	}
	assertLatest(r)
	unavailable.Store(true)
	r = evaluate(0)
	if r.LastError == "" || r.Status != "no_data" {
		t.Fatal("evaluation failure was hidden")
	}
	assertLatest(r)
	evaluate(0)
	db.Model(&model.ApplicationLogCheck{}).Count(&rows)
	if rows != 1 {
		t.Fatal("identical evaluation errors appended history")
	}
	unavailable.Store(false)
	r = evaluate(0)
	db.Model(&model.ApplicationLogCheck{}).Count(&rows)
	if rows != 1 || r.LastError != "" {
		t.Fatal("evaluation recovery evidence lost")
	}
	assertLatest(r)
	legacy := model.ApplicationLogCheck{RuleID: 1, Revision: 1, Status: "firing", Error: "legacy", CheckedAt: before}
	if err := db.Create(&legacy).Error; err != nil {
		t.Fatal(err)
	}
	s.pruneApplicationLogs(context.Background(), now)
	if n, err := logpolicy.PruneLatestApplicationChecks(db, 100, 10); err != nil || n != 0 {
		t.Fatalf("closed independent gate: deleted=%d error=%v", n, err)
	}
	db.Model(&model.ApplicationLogCheck{}).Count(&rows)
	if rows != 2 {
		t.Fatal("legacy history deleted while gate is off")
	}
	if err := db.Exec("INSERT INTO sys_config (`key`,value) VALUES(?,'true')", logpolicy.ApplicationChecksLatestOnlyKey).Error; err != nil {
		t.Fatal(err)
	}
	if n, err := logpolicy.PruneLatestApplicationChecks(db, 100, 10); err != nil || n != 1 {
		t.Fatalf("latest-only cleanup: deleted=%d error=%v", n, err)
	}
	assertLatest(r)
	var after model.ApplicationLogIncident
	if err := db.First(&after, incident.ID).Error; err != nil || after.Status != incident.Status || after.TriggerCount != incident.TriggerCount || !after.StartedAt.Equal(incident.StartedAt) || !after.RecoveredAt.Equal(*incident.RecoveredAt) {
		t.Fatalf("cleanup changed real incident: %v %+v", err, after)
	}
	if err := db.Model(&model.ApplicationLogRule{}).Where("id=1").Updates(map[string]any{"revision": 2, "last_evaluated_at": nil}).Error; err != nil {
		t.Fatal(err)
	}
	r = evaluate(0)
	assertLatest(r)
	db.Model(&model.ApplicationLogCheck{}).Count(&rows)
	if rows != 1 || r.Revision != 2 {
		t.Fatal("revision appended a historical snapshot")
	}
	// A revision has no evaluation until the new rule has actually run.
	r.LastEvaluatedAt = nil
	r.Revision++
	if _, ok := currentApplicationLogCheck(r, now); ok {
		t.Fatal("unmeasured revision presented as normal")
	}
	// Concurrent first evaluations serialize on the rule and create one row.
	other := r
	other.ID = 2
	if err := db.Create(&other).Error; err != nil {
		t.Fatal(err)
	}
	errs := make(chan error, 8)
	for i := 0; i < cap(errs); i++ {
		go func() { errs <- s.Evaluate(context.Background(), 2) }()
	}
	for i := 0; i < cap(errs); i++ {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Model(&model.ApplicationLogCheck{}).Where("rule_id=2").Count(&rows).Error; err != nil || rows != 1 {
		t.Fatalf("concurrent first evaluation duplicated snapshots: %d %v", rows, err)
	}
	// A report captures only a valid current snapshot. Old point-in-time rows
	// must not become a fallback after latest-only retention is adopted.
	for _, sql := range []string{
		"CREATE TABLE sys_role(id bigint PRIMARY KEY,code varchar(20))",
		"CREATE TABLE sys_user_role(user_id bigint,role_id bigint)",
		"INSERT INTO sys_role VALUES(1,'admin')",
		"INSERT INTO sys_user_role VALUES(1,1)",
	} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	defer db.Exec("DROP TABLE sys_user_role,sys_role")
	for _, table := range []string{"application_log_sources", "application_log_rules"} {
		if err := db.Table(table).Where("id>0").Update("created_at", before).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Create(&model.ApplicationLogRuleEvent{RuleID: 1, SourceID: 1, Action: "created", Enabled: true, Revision: 1, OccurredAt: before}).Error; err != nil {
		t.Fatal(err)
	}
	capture := NewApplicationLogInspectionSource(db)
	end := applicationLogNow().Add(time.Second)
	req := inspection.CaptureRequest{OperatorID: 1, Resource: inspection.Resource{Type: "host", ID: "1"}, Start: before, End: end}
	report, err := capture.Capture(context.Background(), req)
	if err != nil || len(report.Rules) != 2 || report.Rules[0].SnapshotStatus != "passed" || len(report.Alerts) != 1 {
		t.Fatalf("current snapshot or real alert evidence lost: %+v %v", report, err)
	}
	historicalEnd := end.Add(-time.Minute)
	zero := int64(0)
	if err := db.Create(&model.ApplicationLogCheck{RuleID: 1, Revision: 2, Count: &zero, Status: "normal", CheckedAt: historicalEnd.Add(-time.Second)}).Error; err != nil {
		t.Fatal(err)
	}
	req.End = historicalEnd
	report, err = capture.Capture(context.Background(), req)
	if err != nil || len(report.Rules) != 2 || report.Rules[0].SnapshotStatus != "skipped" || report.Rules[0].SnapshotAt != nil || len(report.Alerts) != 0 {
		t.Fatalf("historical result fabricated from old/future check: %+v %v", report, err)
	}
	if err := db.Migrator().DropTable(&model.ApplicationLogCheck{}); err != nil {
		t.Fatal(err)
	}
	req.End = end
	report, err = capture.Capture(context.Background(), req)
	if err != nil || len(report.Rules) != 2 || report.Rules[0].SnapshotStatus != "passed" || len(report.Alerts) != 1 {
		t.Fatalf("inspection still depends on check history: %+v %v", report, err)
	}
}
