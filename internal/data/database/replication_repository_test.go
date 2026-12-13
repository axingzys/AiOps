package database

import (
	"context"
	"strings"
	"testing"
	"time"

	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestDeleteExpiredReplicationCheckBatchSelectsOnlyNewRoutineRowsAndProtectsEvidence(t *testing.T) {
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
	var capturedSQL string
	var capturedVars []any
	if err := db.Callback().Query().After("gorm:query").Register("test:capture_replication_retention_candidates", func(tx *gorm.DB) {
		capturedSQL = tx.Statement.SQL.String()
		capturedVars = append([]any(nil), tx.Statement.Vars...)
	}); err != nil {
		t.Fatalf("register callback error = %v", err)
	}

	repo := &replicationCheckRepo{db: db}
	_, err = repo.DeleteExpiredBatch(context.Background(), dbbiz.DatabaseReplicationCheckCleanupRequest{
		RoutineBefore: time.Date(2026, 9, 2, 0, 0, 0, 0, time.UTC),
		BatchSize:     500,
	})
	if err != nil {
		t.Fatalf("DeleteExpiredBatch() error = %v", err)
	}

	requiredFragments := []string{
		"retention_candidates.deleted_at IS NULL",
		"retention_candidates.retention_class = ?",
		"retention_candidates.checked_at IS NOT NULL",
		"newer_check.instance_id = retention_candidates.instance_id",
		"protected_relation.last_check_id = retention_candidates.id",
		"protected_guide.preferred_check_id = retention_candidates.id",
		"protected_action.before_check_id = retention_candidates.id",
		"protected_action.after_check_id = retention_candidates.id",
		"LIMIT ?",
	}
	for _, fragment := range requiredFragments {
		if !strings.Contains(capturedSQL, fragment) {
			t.Fatalf("candidate SQL = %q, want fragment %q", capturedSQL, fragment)
		}
	}
	if strings.Contains(capturedSQL, "retention_class <>") || strings.Contains(capturedSQL, "legacy") {
		t.Fatalf("candidate SQL must never select legacy/event classes: %q", capturedSQL)
	}
	if len(capturedVars) == 0 || capturedVars[0] != dbbiz.DatabaseReplicationCheckRetentionRoutine {
		t.Fatalf("candidate vars = %#v, want routine class first", capturedVars)
	}
}
