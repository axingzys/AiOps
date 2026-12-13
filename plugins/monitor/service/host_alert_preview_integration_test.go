package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/internal/conf"
	"github.com/ydcloud-dy/opshub/pkg/agentprocess"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Set OPSHUB_PROCESS_PREVIEW_TEST_DSN to a MySQL account with CREATE DATABASE
// permission. Each run creates and drops its own isolated database.
func TestProcessPreviewMySQLLifecycle(t *testing.T) {
	dsn := os.Getenv("OPSHUB_PROCESS_PREVIEW_TEST_DSN")
	if dsn == "" {
		t.Skip("OPSHUB_PROCESS_PREVIEW_TEST_DSN is not set")
	}
	config, err := mysqldriver.ParseDSN(dsn)
	if err != nil {
		t.Fatal("invalid integration DSN")
	}
	config.DBName, config.ParseTime, config.Loc = "", true, time.UTC
	gormConfig := &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)}
	admin, err := gorm.Open(mysql.Open(config.FormatDSN()), gormConfig)
	if err != nil {
		t.Fatal("cannot connect to integration MySQL")
	}
	adminSQL, _ := admin.DB()
	t.Cleanup(func() { _ = adminSQL.Close() })
	databaseName := fmt.Sprintf("opshub_preview_test_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE DATABASE `" + databaseName + "`").Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := admin.Exec("DROP DATABASE `" + databaseName + "`").Error; err != nil {
			t.Error(err)
		}
	})
	config.DBName = databaseName
	db, err := gorm.Open(mysql.Open(config.FormatDSN()), gormConfig)
	if err != nil {
		t.Fatal("cannot open isolated test database")
	}
	sqlDB, _ := db.DB()
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&assetbiz.Host{}, &assetbiz.AssetHostInventory{}, &model.HostAlertRule{}, &model.HostAlertPreviewWatch{}, &model.AlertIncident{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	service := newHostAlertServiceForTest(db, conf.PrometheusConfig{})
	// A separate instance represents the Agent report endpoint's provider.
	provider := newHostAlertServiceForTest(db, conf.PrometheusConfig{})
	host := assetbiz.Host{Name: "process-preview-test", IP: "127.0.0.75", AgentID: "test-agent", ManagementMode: assetbiz.ManagementModeAgent}
	if err := db.Create(&host).Error; err != nil {
		t.Fatal(err)
	}
	hostID := host.ID
	rule := &model.HostAlertRule{Name: "business Java count", HostID: &hostID, Metric: hostAlertMetricProcessMissing, Threshold: 48, Enabled: true,
		WatchConfig: &model.HostAlertWatchConfig{WatchID: "business_java", Type: "process", NameRegex: "^java$", CmdlineRegex: "twms", MinCount: 1}}
	old := time.Now().Add(-time.Minute)
	processes := make([]assetbiz.AgentProcessInfo, 20)
	for i := range processes {
		processes[i] = assetbiz.AgentProcessInfo{Name: "other"}
		if i < 6 {
			processes[i] = assetbiz.AgentProcessInfo{Name: "java", Command: "java -jar twms.jar"}
		}
	}
	inventory := assetbiz.AssetHostInventory{HostID: hostID, CollectedAt: &old, TopProcessesJSON: mustHostAlertTestJSON(t, processes), WatchResultsJSON: "[]"}
	if err := db.Select("HostID", "CollectedAt", "TopProcessesJSON", "WatchResultsJSON").Create(&inventory).Error; err != nil {
		t.Fatal(err)
	}
	preview := func() *HostAlertRulePreviewResult {
		t.Helper()
		result, err := service.PreviewRule(ctx, rule)
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Items) != 1 {
			t.Fatalf("unexpected preview: %#v", result)
		}
		return result
	}
	waiting := preview()
	if item := waiting.Items[0]; item.Available || item.CurrentValue != nil || !item.WaitingForCollection || waiting.Alerting != 0 {
		t.Fatalf("Top 20 was accepted as full data: %#v", item)
	}
	watches, err := provider.ListAgentWatchConfigs(ctx, hostID)
	if err != nil || len(watches) != 1 || watches[0].CmdlineRegex != "twms" {
		t.Fatalf("temporary watch not delivered: %#v, %v", watches, err)
	}
	watchID := watches[0].WatchID
	if !strings.HasPrefix(watchID, "preview_process_") || rule.WatchConfig.WatchID != "business_java" {
		t.Fatal("temporary ID was not isolated from the saved configuration")
	}
	if other, err := provider.ListAgentWatchConfigs(ctx, hostID+1); err != nil || len(other) != 0 {
		t.Fatalf("watch leaked to a different host: %#v %v", other, err)
	}
	for _, count := range []int{45, 48, 0} {
		now := time.Now().Add(time.Second)
		results := mustHostAlertTestJSON(t, []assetbiz.AgentWatchResult{{WatchID: watchID, Type: "process", Count: count}})
		if err := db.Model(&inventory).Updates(map[string]any{"collected_at": now, "watch_results_json": results}).Error; err != nil {
			t.Fatal(err)
		}
		item := preview().Items[0]
		if !item.Available || item.WaitingForCollection || item.CurrentValue == nil || *item.CurrentValue != float64(count) || item.Alerting != (count < 48) {
			t.Fatalf("incorrect full count %d: %#v", count, item)
		}
	}
	for _, table := range []string{"host_alert_rules", "alert_incidents"} {
		var count int64
		if err := db.Table(table).Count(&count).Error; err != nil || count != 0 {
			t.Fatalf("preview wrote to %s: count=%d err=%v", table, count, err)
		}
	}
	// Keeping the same user-facing ID while changing a regex must wait again.
	rule.WatchConfig.CmdlineRegex = "another_service"
	if item := preview().Items[0]; item.Available || !item.WaitingForCollection {
		t.Fatalf("reused a result for the previous regex: %#v", item)
	}
	// Expired entries disappear from Agent responses even before cleanup runs.
	expiredAt := time.Now().Add(-time.Minute)
	if err := db.Model(&model.HostAlertPreviewWatch{}).Where("host_id = ?", hostID).Update("expires_at", expiredAt).Error; err != nil {
		t.Fatal(err)
	}
	if watches, err := provider.ListAgentWatchConfigs(ctx, hostID); err != nil || len(watches) != 0 {
		t.Fatalf("expired watches still delivered: %#v %v", watches, err)
	}
	rule.WatchConfig.CmdlineRegex = "twms"
	if err := db.Model(&inventory).Update("collected_at", expiredAt).Error; err != nil {
		t.Fatal(err)
	}
	if item := preview().Items[0]; item.Available || !item.WaitingForCollection {
		t.Fatalf("consumed an old result after expiry: %#v", item)
	}
	var requests int64
	if err := db.Model(&model.HostAlertPreviewWatch{}).Count(&requests).Error; err != nil || requests != 1 {
		t.Fatalf("expired requests were not cleaned up: %d %v", requests, err)
	}
	encodeHostAlertRuleRuntimeFields(rule)
	if err := db.Create(rule).Error; err != nil {
		t.Fatal(err)
	}
	watches, err = provider.ListAgentWatchConfigs(ctx, hostID)
	if err != nil || len(watches) != 2 || watches[0].WatchID != "business_java" {
		t.Fatalf("saved and temporary watches must coexist: %#v %v", watches, err)
	}
	// The background checker also must not interpret Top 20 as a full count
	// while the new permanent watch is waiting for its first report.
	service.CheckRules(ctx)
	var incidents int64
	if err := db.Model(&model.AlertIncident{}).Count(&incidents).Error; err != nil || incidents != 0 {
		t.Fatalf("background checker created an incident from Top 20: %d %v", incidents, err)
	}
	t.Run("instant cache thresholds refresh expiry and usage", func(t *testing.T) {
		instant := newHostAlertServiceForTest(db, conf.PrometheusConfig{})
		var calls atomic.Int32
		instant.processPreviewCollector = func(_ context.Context, _ *assetbiz.Host, request agentprocess.Request) (agentprocess.Result, error) {
			calls.Add(1)
			result := agentprocess.Result{Complete: true, Count: 45, CollectedAt: time.Now()}
			if request.IncludeCPU {
				value := 12.0
				result.CPUPercent = &value
			}
			if request.IncludeMemory {
				value := 34.0
				result.MemoryPercent = &value
			}
			return result, nil
		}
		request := &model.HostAlertRule{HostID: &hostID, Metric: hostAlertMetricProcessMissing, Threshold: 48, WatchConfig: &model.HostAlertWatchConfig{Type: "process", WatchID: "instant", NameRegex: "^java$", CmdlineRegex: "instant-cache", MinCount: 1}}
		check := func(force bool) HostAlertRulePreviewItem {
			t.Helper()
			result, err := instant.PreviewRuleWithRefresh(ctx, request, force)
			if err != nil {
				t.Fatal(err)
			}
			return result.Items[0]
		}
		if item := check(false); !item.Available || item.DataSource != "live" || item.CollectedAt == nil || *item.CurrentValue != 45 {
			t.Fatalf("instant result: %#v", item)
		}
		request.Threshold = 44
		request.WatchConfig.MinCount = 48
		if item := check(false); !item.Available || item.DataSource != "cache" || item.Alerting || calls.Load() != 1 {
			t.Fatalf("threshold/minCount triggered collection: %#v calls=%d", item, calls.Load())
		}
		if item := check(true); item.DataSource != "live" || calls.Load() != 2 {
			t.Fatalf("force refresh reused cache: %#v calls=%d", item, calls.Load())
		}
		request.Metric = hostAlertMetricProcessCPUUsage
		if item := check(false); !item.Available || *item.CurrentValue != 12 || calls.Load() != 3 {
			t.Fatalf("missing CPU metric reused a count-only cache: %#v calls=%d", item, calls.Load())
		}
		request.Metric = hostAlertMetricProcessMemoryUsage
		if item := check(false); !item.Available || *item.CurrentValue != 34 || calls.Load() != 4 {
			t.Fatalf("missing memory metric reused cache: %#v calls=%d", item, calls.Load())
		}
		cachedWatch, _ := processPreviewWatch(hostID, request)
		oldSample, _ := json.Marshal(agentprocess.Result{Complete: true, Count: 45, CollectedAt: time.Now().Add(-time.Minute)})
		if err := db.Model(&model.HostAlertPreviewWatch{}).Where("watch_id = ?", cachedWatch.WatchID).Update("result_json", string(oldSample)).Error; err != nil {
			t.Fatal(err)
		}
		if item := check(false); !item.Available || item.DataSource != "live" || calls.Load() != 5 {
			t.Fatalf("expired cache was accepted: %#v calls=%d", item, calls.Load())
		}
		watches, err := provider.ListAgentWatchConfigs(ctx, hostID)
		if err != nil {
			t.Fatal(err)
		}
		for _, watch := range watches {
			if watch.WatchID == cachedWatch.WatchID {
				t.Fatal("instant-only cache was registered as a periodic watch")
			}
		}
		request.WatchConfig.CmdlineRegex = "instant-partial"
		instant.processPreviewCollector = func(context.Context, *assetbiz.Host, agentprocess.Request) (agentprocess.Result, error) {
			return agentprocess.Result{Count: 6, CollectedAt: time.Now()}, nil
		}
		if item := check(false); item.Available || item.CurrentValue != nil || item.WaitingForCollection {
			t.Fatalf("incomplete sample accepted: %#v", item)
		}
	})
	t.Run("concurrent requests across service instances share collection", func(t *testing.T) {
		one, two := newHostAlertServiceForTest(db, conf.PrometheusConfig{}), newHostAlertServiceForTest(db, conf.PrometheusConfig{})
		entered, release := make(chan struct{}), make(chan struct{})
		var calls atomic.Int32
		collector := func(context.Context, *assetbiz.Host, agentprocess.Request) (agentprocess.Result, error) {
			if calls.Add(1) == 1 {
				close(entered)
				<-release
			}
			return agentprocess.Result{Complete: true, Count: 45, CollectedAt: time.Now()}, nil
		}
		one.processPreviewCollector, two.processPreviewCollector = collector, collector
		makeRule := func() *model.HostAlertRule {
			return &model.HostAlertRule{HostID: &hostID, Metric: hostAlertMetricProcessMissing, Threshold: 48, WatchConfig: &model.HostAlertWatchConfig{Type: "process", NameRegex: "java", CmdlineRegex: "concurrent-preview"}}
		}
		done := make(chan error, 1)
		go func() { _, err := one.PreviewRule(ctx, makeRule()); done <- err }()
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("first collector did not start")
		}
		pending, err := two.PreviewRule(ctx, makeRule())
		close(release)
		if err != nil {
			t.Fatal(err)
		}
		if !pending.Items[0].WaitingForCollection {
			t.Fatalf("concurrent request did not share the in-flight scan: %#v", pending.Items[0])
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		cached, err := two.PreviewRule(ctx, makeRule())
		if err != nil {
			t.Fatal(err)
		}
		if !cached.Items[0].Available || cached.Items[0].DataSource != "cache" || calls.Load() != 1 {
			t.Fatalf("duplicate collection: %#v calls=%d", cached.Items[0], calls.Load())
		}
	})
	t.Run("saved watch must identify the sampled config", func(t *testing.T) {
		instant := newHostAlertServiceForTest(db, conf.PrometheusConfig{})
		var calls atomic.Int32
		instant.processPreviewCollector = func(context.Context, *assetbiz.Host, agentprocess.Request) (agentprocess.Result, error) {
			calls.Add(1)
			return agentprocess.Result{Complete: true, Count: 45, CollectedAt: time.Now()}, nil
		}
		rule.WatchConfig.CmdlineRegex = "saved-config-reuse"
		encodeHostAlertRuleRuntimeFields(rule)
		if err := db.Model(rule).Update("watch_config_json", rule.WatchConfigJSON).Error; err != nil {
			t.Fatal(err)
		}
		fresh := time.Now()
		values := []assetbiz.AgentWatchResult{{WatchID: "business_java", Type: "process", Count: 48, ProcessConfigHash: agentprocess.PatternKey("^java$", "saved-config-reuse")}}
		if err := db.Model(&inventory).Updates(map[string]any{"collected_at": fresh, "watch_results_json": mustHostAlertTestJSON(t, values)}).Error; err != nil {
			t.Fatal(err)
		}
		result, err := instant.PreviewRule(ctx, rule)
		if err != nil {
			t.Fatal(err)
		}
		if item := result.Items[0]; !item.Available || item.DataSource != "watch" || *item.CurrentValue != 48 || calls.Load() != 0 {
			t.Fatalf("saved watch was not reused: %#v calls=%d", item, calls.Load())
		}
		rule.WatchConfig.CmdlineRegex = "saved-config-edited"
		encodeHostAlertRuleRuntimeFields(rule)
		if err := db.Model(rule).Update("watch_config_json", rule.WatchConfigJSON).Error; err != nil {
			t.Fatal(err)
		}
		result, err = instant.PreviewRule(ctx, rule)
		if err != nil {
			t.Fatal(err)
		}
		if item := result.Items[0]; !item.Available || item.DataSource != "live" || *item.CurrentValue != 45 || calls.Load() != 1 {
			t.Fatalf("old regex result was reused: %#v calls=%d", item, calls.Load())
		}
	})
	t.Run("legacy fallback upgrades to instant zero count", func(t *testing.T) {
		instant := newHostAlertServiceForTest(db, conf.PrometheusConfig{})
		var calls atomic.Int32
		upgraded := false
		instant.processPreviewCollector = func(context.Context, *assetbiz.Host, agentprocess.Request) (agentprocess.Result, error) {
			calls.Add(1)
			if !upgraded {
				return agentprocess.Result{}, assetbiz.ErrAgentProcessPreviewUnsupported
			}
			return agentprocess.Result{Complete: true, Count: 0, CollectedAt: time.Now()}, nil
		}
		request := &model.HostAlertRule{HostID: &hostID, Metric: hostAlertMetricProcessMissing, Threshold: 1, WatchConfig: &model.HostAlertWatchConfig{Type: "process", NameRegex: "java", CmdlineRegex: "legacy-upgrade"}}
		for i := 0; i < 2; i++ {
			result, err := instant.PreviewRule(ctx, request)
			if err != nil {
				t.Fatal(err)
			}
			if item := result.Items[0]; item.Available || item.CurrentValue != nil || !item.WaitingForCollection || !strings.Contains(item.Summary, "需升级") {
				t.Fatalf("legacy fallback: %#v", item)
			}
		}
		if calls.Load() != 1 {
			t.Fatal("legacy capability failure was retried on every poll")
		}
		upgraded = true
		result, err := instant.PreviewRuleWithRefresh(ctx, request, true)
		if err != nil {
			t.Fatal(err)
		}
		if item := result.Items[0]; !item.Available || item.CurrentValue == nil || *item.CurrentValue != 0 || !item.Alerting || item.DataSource != "live" {
			t.Fatalf("zero count after upgrade: %#v", item)
		}
	})
}
