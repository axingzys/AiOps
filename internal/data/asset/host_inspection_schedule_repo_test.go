package asset

import (
	"context"
	"strings"
	"testing"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestListCompletedUnnotifiedSchedulesSelectsAutoEmailEnabledSchedules(t *testing.T) {
	var capturedSQL string
	var capturedVars []any
	db, err := gorm.Open(mysql.New(mysql.Config{
		DSN:                       "gorm:gorm@tcp(localhost:9910)/gorm?charset=utf8&parseTime=True&loc=Local",
		SkipInitializeWithVersion: true,
	}), &gorm.Config{
		DryRun:                 true,
		DisableAutomaticPing:   true,
		SkipDefaultTransaction: true,
	})
	if err != nil {
		t.Fatalf("gorm.Open() error = %v", err)
	}
	if err := db.Callback().Query().After("gorm:query").Register("test:capture_unnotified_schedule_query", func(tx *gorm.DB) {
		capturedSQL = tx.Statement.SQL.String()
		capturedVars = append([]any(nil), tx.Statement.Vars...)
	}); err != nil {
		t.Fatalf("register callback error = %v", err)
	}

	repo := &hostInspectionRepo{db: db}
	if _, err := repo.ListCompletedUnnotifiedSchedules(context.Background(), 1); err != nil {
		t.Fatalf("ListCompletedUnnotifiedSchedules() error = %v", err)
	}

	if !strings.Contains(capturedSQL, "JOIN asset_host_inspection_batches b ON b.id = asset_host_inspection_schedules.last_batch_id") {
		t.Fatalf("sql = %q, want batch join", capturedSQL)
	}
	if !strings.Contains(capturedSQL, "(asset_host_inspection_schedules.notify_enabled = ? OR asset_host_inspection_schedules.notify_email_report_enabled = ?)") {
		t.Fatalf("sql = %q, want general notify or auto-email selection", capturedSQL)
	}
	if !strings.Contains(capturedSQL, "asset_host_inspection_schedules.last_batch_id > 0") ||
		!strings.Contains(capturedSQL, "asset_host_inspection_schedules.last_notified_batch_id <> asset_host_inspection_schedules.last_batch_id") ||
		!strings.Contains(capturedSQL, "b.status IN") {
		t.Fatalf("sql = %q, want existing last batch/status filters", capturedSQL)
	}
	if len(capturedVars) < 2 || capturedVars[0] != true || capturedVars[1] != true {
		t.Fatalf("vars = %#v, want notify/email enabled vars first", capturedVars)
	}
}
