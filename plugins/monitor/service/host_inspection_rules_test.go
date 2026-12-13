package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/internal/conf"
	assetdata "github.com/ydcloud-dy/opshub/internal/data/asset"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestInspectionMonitorMySQLEngineResultsAndImmutableRules(t *testing.T) {
	dsn := os.Getenv("OPSHUB_INSPECTION_RULE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPSHUB_INSPECTION_RULE_TEST_DSN is not set; uses an isolated temporary database")
	}
	cfg, err := mysqldriver.ParseDSN(dsn)
	if err != nil {
		t.Fatal("invalid integration DSN")
	}
	cfg.DBName, cfg.ParseTime, cfg.Loc = "", true, time.UTC
	admin, err := gorm.Open(mysql.Open(cfg.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal("cannot connect to integration MySQL")
	}
	adminSQL, _ := admin.DB()
	t.Cleanup(func() { _ = adminSQL.Close() })
	name := fmt.Sprintf("opshub_inspection_rule_test_%d", time.Now().UnixNano())
	if err = admin.Exec("CREATE DATABASE `" + name + "`").Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := admin.Exec("DROP DATABASE `" + name + "`").Error; err != nil {
			t.Error(err)
		}
	})
	cfg.DBName = name
	db, err := gorm.Open(mysql.Open(cfg.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal("cannot open isolated database")
	}
	sqlDB, _ := db.DB()
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err = db.AutoMigrate(&assetbiz.Host{}, &assetbiz.AssetHostInventory{}, &assetbiz.HostInspectionTemplate{}, &model.HostAlertRule{}, &model.AlertIncident{}, &model.HostAlertMonitorSpan{}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	host := assetbiz.Host{Name: "inspection-test", IP: "127.0.0.88", AgentID: "test-agent", AgentLastReportAt: &now}
	if err = db.Create(&host).Error; err != nil {
		t.Fatal(err)
	}
	rule := model.HostAlertRule{Name: "nginx 数量", HostID: &host.ID, Metric: hostAlertMetricProcessMissing, Threshold: 1, Severity: "critical", TriggerCount: 4, TriggerTotal: 5, Enabled: true, Datasource: "db_snapshot", WatchConfig: &model.HostAlertWatchConfig{WatchID: "nginx", Type: "process", NameRegex: "^nginx$", MinCount: 1}}
	encodeHostAlertRuleRuntimeFields(&rule)
	if err = db.Create(&rule).Error; err != nil {
		t.Fatal(err)
	}
	service := newHostAlertServiceForTest(db, conf.PrometheusConfig{})
	rules, err := service.ListInspectionRules(context.Background())
	if err != nil || len(rules) != 1 {
		t.Fatalf("rules=%+v err=%v", rules, err)
	}
	snapshot := rules[0]
	seed := func(state, spanState string, value float64, at time.Time, samples []bool) {
		t.Helper()
		if err := db.Where("rule_id = ?", rule.ID).Delete(&model.AlertIncident{}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Where("rule_id = ?", rule.ID).Delete(&model.HostAlertMonitorSpan{}).Error; err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(snapshot)
		key := fmt.Sprintf("%d:%d", rule.ID, host.ID)
		span := model.HostAlertMonitorSpan{ActiveKey: &key, RuleID: rule.ID, HostID: host.ID, State: spanState, RuleSnapshot: string(raw), StartedAt: at, LastEvaluatedAt: at}
		if err := db.Create(&span).Error; err != nil {
			t.Fatal(err)
		}
		annotations, _ := json.Marshal(hostAlertIncidentAnnotations{TriggerSamples: samples})
		incident := model.AlertIncident{Fingerprint: key, RuleID: rule.ID, ResourceType: "host", ResourceID: host.ID, HostID: host.ID, Metric: rule.Metric, DimensionKey: "watch_id", DimensionValue: "nginx", Status: state, CurrentValue: &value, LastEvaluatedAt: &at, EvalCount: 9, AnnotationsJSON: string(annotations), LabelsJSON: "{}"}
		if err := db.Create(&incident).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name, state, spanState string
		value                  float64
		samples                []bool
		stale                  bool
		want                   string
	}{
		{"one high sample does not trigger", "normal", "valid", 0, []bool{false, false, false, false, true}, false, assetbiz.HostInspectionCheckPassed},
		{"engine triggered four of five", "firing", "valid", 0, []bool{true, true, false, true, true}, false, assetbiz.HostInspectionCheckFailed},
		{"lower value does not bypass recovery count", "firing", "valid", 2, nil, false, assetbiz.HostInspectionCheckFailed},
		{"engine recovery", "resolved", "valid", 2, nil, false, assetbiz.HostInspectionCheckPassed},
		{"initial window incomplete", "normal", "valid", 2, []bool{false, false}, false, assetbiz.HostInspectionCheckSkipped},
		{"engine data unavailable", "normal", "no_data", 2, nil, false, assetbiz.HostInspectionCheckSkipped},
		{"engine stale", "normal", "valid", 2, nil, true, assetbiz.HostInspectionCheckSkipped},
	} {
		t.Run(tc.name, func(t *testing.T) {
			at := time.Now().Truncate(time.Millisecond)
			if tc.stale {
				at = at.Add(-time.Hour)
			}
			seed(tc.state, tc.spanState, tc.value, at, tc.samples)
			var before model.AlertIncident
			if err := db.First(&before).Error; err != nil {
				t.Fatal(err)
			}
			result, err := service.EvaluateInspectionRule(context.Background(), &host, snapshot, 180*time.Second)
			if err != nil || result.Status != tc.want {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			if result.Source != "alertEngine" {
				t.Fatalf("source=%s", result.Source)
			}
			var after model.AlertIncident
			if err := db.First(&after).Error; err != nil {
				t.Fatal(err)
			}
			if after.EvalCount != before.EvalCount || after.AnnotationsJSON != before.AnnotationsJSON || after.Status != before.Status {
				t.Fatal("inspection advanced engine state")
			}
		})
	}
	// Configuration changes require a new engine evaluation, never re-evaluation
	// of today's raw sample against a task's older condition.
	if err = db.Model(&model.HostAlertRule{}).Where("id = ?", rule.ID).Updates(map[string]any{"threshold": 3, "revision": 1}).Error; err != nil {
		t.Fatal(err)
	}
	frozen, err := service.EvaluateInspectionRule(context.Background(), &host, snapshot, 180*time.Second)
	if err != nil || frozen.Status != assetbiz.HostInspectionCheckSkipped {
		t.Fatalf("old rule used: %+v %v", frozen, err)
	}
	updated, err := service.ListInspectionRules(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	snapshot = updated[0]
	seed("firing", "valid", 2, time.Now().Truncate(time.Millisecond), []bool{true, true, false, true, true})
	changed, err := service.EvaluateInspectionRule(context.Background(), &host, snapshot, 180*time.Second)
	if err != nil || changed.Status != assetbiz.HostInspectionCheckFailed {
		t.Fatalf("new engine result ignored: %+v %v", changed, err)
	}
	other := host
	other.ID++
	outside, err := service.EvaluateInspectionRule(context.Background(), &other, snapshot, 180*time.Second)
	if err != nil || outside.Status != assetbiz.HostInspectionCheckNotApplicable {
		t.Fatalf("host scope ignored: %+v %v", outside, err)
	}
	t.Run("template rule selection persists and can be cleared", func(t *testing.T) {
		uc := assetbiz.NewHostInspectionUseCase(assetdata.NewHostInspectionRepo(db), nil, nil, nil, nil, conf.HostInspectionConfig{}, conf.AgentConfig{})
		uc.SetMonitorProvider(service)
		input := assetbiz.HostInspectionTemplateRequest{Name: "业务进程巡检", MonitorRuleIDs: []uint{rule.ID}}
		created, err := uc.SaveInspectionTemplate(context.Background(), 0, input, 42)
		if err != nil {
			t.Fatal(err)
		}
		loaded, err := uc.GetInspectionTemplate(context.Background(), created.ID, 42)
		if err != nil || len(loaded.MonitorRuleIDs) != 1 || loaded.MonitorRuleIDs[0] != rule.ID {
			t.Fatalf("monitor selection not persisted: %+v %v", loaded, err)
		}
		input.Version, input.Categories, input.MonitorRuleIDs = created.Version, []string{"resource"}, []uint{}
		if _, err = uc.SaveInspectionTemplate(context.Background(), created.ID, input, 42); err != nil {
			t.Fatal(err)
		}
		loaded, err = uc.GetInspectionTemplate(context.Background(), created.ID, 42)
		if err != nil || len(loaded.MonitorRuleIDs) != 0 {
			t.Fatalf("monitor selection not cleared: %+v %v", loaded, err)
		}
	})
}
