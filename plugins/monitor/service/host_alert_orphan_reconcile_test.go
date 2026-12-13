package service

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	mysqldriver "github.com/go-sql-driver/mysql"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestListFiringIncidentsAppliesEnabledRuleAndLiveHostDoubleFilter(t *testing.T) {
	db, mock := newMockOverviewDB(t)
	svc := &HostAlertService{db: db}

	// Verify both COUNT and SELECT for status="firing" enforce enabled rule + non-deleted host subqueries.
	mock.ExpectQuery("SELECT count\\(\\*\\) FROM `alert_incidents` WHERE status <> \\? AND status = \\? AND \\(rule_id IN \\(SELECT id FROM host_alert_rules WHERE enabled = \\?\\) AND host_id IN \\(SELECT id FROM hosts WHERE deleted_at IS NULL\\)\\)").
		WithArgs(model.AlertIncidentStatusNormal, model.AlertIncidentStatusFiring, true).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))

	mock.ExpectQuery("SELECT \\* FROM `alert_incidents` WHERE status <> \\? AND status = \\? AND \\(rule_id IN \\(SELECT id FROM host_alert_rules WHERE enabled = \\?\\) AND host_id IN \\(SELECT id FROM hosts WHERE deleted_at IS NULL\\)\\)").
		WithArgs(model.AlertIncidentStatusNormal, model.AlertIncidentStatusFiring, true, 20).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	res, err := svc.ListIncidentsForScope(context.Background(), model.AlertIncidentStatusFiring, 0, 1, 20, nil)
	if err != nil {
		t.Fatalf("ListIncidentsForScope() unexpected error: %v", err)
	}
	if res.Total != 0 || len(res.List) != 0 {
		t.Fatalf("expected empty active firing list, got %+v", res)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet SQL expectations: %v", err)
	}
}

func TestBackfillAndReconcileOrphanHostAlertIncidentsMySQL(t *testing.T) {
	dsn := os.Getenv("OPSHUB_ORPHAN_RECONCILE_TEST_DSN")
	if dsn == "" {
		t.Skip("OPSHUB_ORPHAN_RECONCILE_TEST_DSN is not set; uses an isolated temporary database")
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

	dbName := fmt.Sprintf("opshub_orphan_alert_test_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE DATABASE `" + dbName + "`").Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = admin.Exec("DROP DATABASE `" + dbName + "`").Error
	})

	cfg.DBName = dbName
	db, err := gorm.Open(mysql.Open(cfg.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	t.Cleanup(func() { _ = sqlDB.Close() })

	if err := db.AutoMigrate(&assetbiz.Host{}, &model.HostAlertRule{}, &model.AlertIncident{}, &model.AlertOccurrence{}); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	oldStart := time.Now().Add(-30 * 24 * time.Hour).Truncate(time.Millisecond)
	curVal := 1524.55
	thresh := 500.0

	// Host 63: active online Agent host (reproducing 192.168.170.160)
	liveHost := assetbiz.Host{
		Model:          gorm.Model{ID: 63},
		Name:           "192.168.170.160",
		IP:             "192.168.170.160",
		ManagementMode: assetbiz.ManagementModeAgent,
		AgentID:        "agent-63",
	}
	// Host 64: soft-deleted host
	deletedHost := assetbiz.Host{
		Model:          gorm.Model{ID: 64},
		Name:           "192.168.170.161",
		IP:             "192.168.170.161",
		ManagementMode: assetbiz.ManagementModeAgent,
		AgentID:        "agent-64",
	}
	if err := db.Create(&liveHost).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&deletedHost).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Delete(&deletedHost).Error; err != nil {
		t.Fatal(err)
	}

	// Rule 4: disabled rule (enabled=false), reproducing rule #4 on test
	disabledRule := model.HostAlertRule{
		ID:                     4,
		Name:                   "Agent 上报超时",
		Metric:                 hostAlertMetricAgentReportStale,
		Threshold:              500,
		Severity:               "warning",
		Enabled:                false,
		HostIDsJSON:            "[]",
		ChannelIDsJSON:         "[]",
		WatchConfigJSON:        "null",
		MaintenanceWindowsJSON: "[]",
	}
	if err := db.Create(&disabledRule).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&disabledRule).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}

	// Rule 1: active enabled rule
	activeRule := model.HostAlertRule{
		ID:                     1,
		Name:                   "CPU 使用率偏高",
		Metric:                 hostAlertMetricCPUUsage,
		Threshold:              85,
		Severity:               "critical",
		Enabled:                true,
		HostIDsJSON:            "[]",
		ChannelIDsJSON:         "[]",
		WatchConfigJSON:        "null",
		MaintenanceWindowsJSON: "[]",
	}
	if err := db.Create(&activeRule).Error; err != nil {
		t.Fatal(err)
	}

	// Incident 273: firing on disabled Rule 4 + live Host 63 (exact 192.168.170.160 reproduction)
	orphanDisabled := model.AlertIncident{
		ID:                    273,
		Fingerprint:           "fp-273",
		RuleID:                4,
		ResourceType:          "host",
		ResourceID:            63,
		ResourceName:          "192.168.170.160",
		ResourceTarget:        "192.168.170.160",
		HostID:                63,
		Metric:                hostAlertMetricAgentReportStale,
		Severity:              "warning",
		Status:                model.AlertIncidentStatusFiring,
		CurrentValue:          &curVal,
		ThresholdValue:        &thresh,
		RecoverThresholdValue: &thresh,
		StartsAt:              &oldStart,
		LastEvaluatedAt:       &oldStart,
		Summary:               "192.168.170.160 当前上报超时 1525 秒",
		LabelsJSON:            "{}",
		AnnotationsJSON:       "{}",
	}
	// Incident 274: firing on active Rule 1 + deleted Host 64
	orphanDeletedHost := model.AlertIncident{
		ID:              274,
		Fingerprint:     "fp-274",
		RuleID:          1,
		ResourceType:    "host",
		ResourceID:      64,
		ResourceName:    "192.168.170.161",
		ResourceTarget:  "192.168.170.161",
		HostID:          64,
		Metric:          hostAlertMetricCPUUsage,
		Severity:        "critical",
		Status:          model.AlertIncidentStatusFiring,
		CurrentValue:    &curVal,
		ThresholdValue:  &thresh,
		StartsAt:        &oldStart,
		LastEvaluatedAt: &oldStart,
		Summary:         "deleted host firing",
		LabelsJSON:      "{}",
		AnnotationsJSON: "{}",
	}
	// Incident 275: legitimate firing on active Rule 1 + live Host 63 (MUST REMAIN firing!)
	validFiring := model.AlertIncident{
		ID:              275,
		Fingerprint:     "fp-275",
		RuleID:          1,
		ResourceType:    "host",
		ResourceID:      63,
		ResourceName:    "192.168.170.160",
		ResourceTarget:  "192.168.170.160",
		HostID:          63,
		Metric:          hostAlertMetricCPUUsage,
		Severity:        "critical",
		Status:          model.AlertIncidentStatusFiring,
		CurrentValue:    &curVal,
		ThresholdValue:  &thresh,
		StartsAt:        &oldStart,
		LastEvaluatedAt: &oldStart,
		Summary:         "legitimate active firing",
		LabelsJSON:      "{}",
		AnnotationsJSON: "{}",
	}
	for _, inc := range []*model.AlertIncident{&orphanDisabled, &orphanDeletedHost, &validFiring} {
		if err := db.Create(inc).Error; err != nil {
			t.Fatal(err)
		}
	}

	// Even before reconciliation runs, read-side double filter must return ONLY validFiring (id=275)!
	svc := &HostAlertService{db: db}
	beforeList, err := svc.ListIncidentsForScope(ctx, model.AlertIncidentStatusFiring, 0, 1, 20, nil)
	if err != nil {
		t.Fatal(err)
	}
	if beforeList.Total != 1 || beforeList.List[0].ID != 275 {
		t.Fatalf("read-side double filter should only expose incident 275, got total=%d list=%+v", beforeList.Total, beforeList.List)
	}

	// Now run BackfillHostAlertOccurrences (which runs on server startup and calls ReconcileOrphanHostAlertIncidents)
	if err := BackfillHostAlertOccurrences(ctx, db); err != nil {
		t.Fatalf("BackfillHostAlertOccurrences() error = %v", err)
	}

	var after273, after274, after275 model.AlertIncident
	_ = db.First(&after273, 273).Error
	_ = db.First(&after274, 274).Error
	_ = db.First(&after275, 275).Error

	if after273.Status != "closed" || after273.Summary != "规则已停用" || after273.EndsAt == nil {
		t.Fatalf("expected incident 273 closed with 规则已停用, got %+v", after273)
	}
	if after274.Status != "closed" || after274.Summary != "监控目标主机已删除" || after274.EndsAt == nil {
		t.Fatalf("expected incident 274 closed with 监控目标主机已删除, got %+v", after274)
	}
	if after275.Status != model.AlertIncidentStatusFiring {
		t.Fatalf("expected legitimate incident 275 to remain firing, got %+v", after275)
	}

	var occ273, occ275 model.AlertOccurrence
	_ = db.Where("incident_id = ?", 273).First(&occ273).Error
	_ = db.Where("incident_id = ?", 275).First(&occ275).Error
	if occ273.Status != "closed" || occ273.CloseReason != "规则已停用" || occ273.ClosedAt == nil {
		t.Fatalf("expected occurrence for 273 closed with 规则已停用, got %+v", occ273)
	}
	if occ275.Status != model.AlertIncidentStatusFiring {
		t.Fatalf("expected occurrence for 275 to remain firing, got %+v", occ275)
	}
}
