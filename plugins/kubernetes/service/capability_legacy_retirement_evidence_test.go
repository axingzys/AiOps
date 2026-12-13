package service

import (
	"context"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestCollectLegacyDatabaseRetirementEvidenceIsConsistentAndIncludesSoftDeletedRows(t *testing.T) {
	db, mock, cleanup := shadowImporterSQLMock(t)
	defer cleanup()
	now := time.Date(2026, time.September, 5, 7, 30, 0, 0, time.UTC)

	mock.ExpectBegin()
	mock.ExpectQuery("SELECT DATE_FORMAT\\(UTC_TIMESTAMP").
		WillReturnRows(sqlmock.NewRows([]string{"captured_at_rfc3339"}).AddRow("2026-09-05T07:30:00.000000Z"))
	mock.ExpectQuery("SELECT[[:space:]]+\\(SELECT COUNT").
		WillReturnRows(sqlmock.NewRows([]string{
			"legacy_addons", "legacy_tasks", "mapped_legacy_ids", "unmapped_legacy_ids",
			"open_migration_issues", "resolved_migration_issues", "pending_or_running_tasks",
		}).AddRow(6, 37, 43, 0, 0, 2, 0))
	mock.ExpectCommit()

	evidence, err := CollectLegacyDatabaseRetirementEvidence(context.Background(), db)
	if err != nil {
		t.Fatalf("collect evidence: %v", err)
	}
	if evidence.CapturedAt != now || evidence.LegacyAddons != 6 || evidence.LegacyTasks != 37 || evidence.MappedLegacyIDs != 43 ||
		evidence.UnmappedLegacyIDs != 0 || evidence.OpenMigrationIssues != 0 || evidence.ResolvedMigrationIssues != 2 || evidence.PendingOrRunningTasks != 0 {
		t.Fatalf("evidence = %#v", evidence)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestCollectLegacyDatabaseRetirementEvidenceFailsClosedWithoutDatabase(t *testing.T) {
	if _, err := CollectLegacyDatabaseRetirementEvidence(context.Background(), nil); err == nil {
		t.Fatal("nil database must fail closed")
	}
}
