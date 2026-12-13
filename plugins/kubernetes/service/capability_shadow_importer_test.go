package service

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

func TestLegacyTaskOperationIsTerminalAndNotRecoverable(t *testing.T) {
	now := time.Now().UTC()
	task := &model.ClusterAddonTask{ID: 7, TaskID: "task-7", ClusterID: 2, AddonKey: "logging", Action: "install", Status: "Running", CreatedAt: now}
	operation := legacyTaskOperation(task, now)
	if operation.Status != model.OperationStatusFailed || operation.ErrorCode == nil || *operation.ErrorCode != "LEGACY_TASK_NOT_RECOVERABLE" {
		t.Fatalf("legacy running task = %#v", operation)
	}
	if operation.LegacyTaskID == nil || *operation.LegacyTaskID != task.ID || operation.UID == "" {
		t.Fatalf("legacy linkage missing: %#v", operation)
	}
}

func TestSanitizedLegacyEndpointDropsSecretsAndQuery(t *testing.T) {
	endpoint := sanitizedLegacyEndpoint(`{"url":"https://loki.example.test/api?token=secret#frag"}`)
	if endpoint == nil || *endpoint != "https://loki.example.test/api" {
		t.Fatalf("sanitized endpoint = %#v", endpoint)
	}
	if got := sanitizedLegacyEndpoint(`{"url":"https://user:password@example.test"}`); got != nil {
		t.Fatalf("userinfo endpoint must be rejected: %q", *got)
	}
	if got := sanitizedLegacyEndpoint(`{"token":"secret"}`); got != nil {
		t.Fatalf("unexpected endpoint from secret-only config: %q", *got)
	}
}

func TestLegacyActionNeverBecomesArbitraryNewEngineAction(t *testing.T) {
	if got := legacyAction("future-action"); !strings.HasPrefix(got, "legacy.") {
		t.Fatalf("unknown action = %q", got)
	}
}

func TestLegacyAddonDomainRouteIsExplicitAndNonAuthorizing(t *testing.T) {
	tests := []struct {
		addonKey      string
		targetType    string
		canonicalPath string
		oldIssue      string
	}{
		{
			addonKey:      "traffic-gateway",
			targetType:    "networkWorkbench",
			canonicalPath: "/kubernetes/network/traffic-governance",
			oldIssue:      "MOVED_TO_NETWORK_DOMAIN",
		},
		{
			addonKey:      " volume-browser ",
			targetType:    "storageWorkbench",
			canonicalPath: "/kubernetes/storage",
			oldIssue:      "UNKNOWN_LEGACY_ADDON",
		},
	}
	for _, test := range tests {
		t.Run(strings.TrimSpace(test.addonKey), func(t *testing.T) {
			projection, ok := legacyAddonDomainRoute(test.addonKey)
			if !ok {
				t.Fatal("expected an explicit domain route projection")
			}
			if projection.TargetType != test.targetType || projection.CanonicalRoute != test.canonicalPath || projection.SupersededIssue != test.oldIssue {
				t.Fatalf("projection = %#v", projection)
			}
			if strings.EqualFold(projection.TargetType, "installation") || strings.EqualFold(projection.TargetType, "integration") {
				t.Fatalf("domain route mapping must not grant lifecycle authority: %#v", projection)
			}
		})
	}
	if _, ok := legacyAddonDomainRoute("future-addon"); ok {
		t.Fatal("unknown add-on must remain a migration issue")
	}
}

func TestResolveSupersededMigrationIssueIsScopedAndAuditable(t *testing.T) {
	db, mock, cleanup := shadowImporterSQLMock(t)
	defer cleanup()

	now := time.Date(2026, time.September, 5, 6, 30, 0, 0, time.UTC)
	mock.ExpectBegin()
	mock.ExpectExec("UPDATE `k8s_addon_migration_issues`").
		WithArgs(
			"已显式映射到 /kubernetes/storage；该映射不授予 capability-v2 写权限。",
			"Resolved",
			now,
			now,
			"k8s_cluster_addons",
			"3",
			"record",
			"UNKNOWN_LEGACY_ADDON",
			"Unresolved",
		).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	err := db.WithContext(context.Background()).Transaction(func(tx *gorm.DB) error {
		return resolveSupersededMigrationIssue(
			tx,
			"k8s_cluster_addons",
			3,
			"UNKNOWN_LEGACY_ADDON",
			"已显式映射到 /kubernetes/storage；该映射不授予 capability-v2 写权限。",
			now,
		)
	})
	if err != nil {
		t.Fatalf("resolve issue: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
	if err := resolveSupersededMigrationIssue(nil, "table", 1, "reason", "note", now); err == nil {
		t.Fatal("nil database must fail closed")
	}
}

func shadowImporterSQLMock(t *testing.T) (*gorm.DB, sqlmock.Sqlmock, func()) {
	t.Helper()
	sqlDB, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherRegexp))
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	gormDB, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}), &gorm.Config{})
	if err != nil {
		_ = sqlDB.Close()
		t.Fatalf("gorm: %v", err)
	}
	return gormDB, mock, func() { _ = closeShadowImporterSQLDB(sqlDB) }
}

func closeShadowImporterSQLDB(db *sql.DB) error { return db.Close() }
