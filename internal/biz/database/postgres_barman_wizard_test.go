package database

import (
	"context"
	"testing"
)

func TestPostgresBarmanReadinessCheckBlocks(t *testing.T) {
	resolved := &postgresBarmanPITRWizardResolved{}
	resolved.addReadinessCheck("wal_level", "wal_level", DatabaseProtectionReadinessFailed, "源库 wal_level=minimal", "set_wal_level_replica", true)
	if len(resolved.ReadinessChecks) != 1 {
		t.Fatalf("expected one readiness check, got %d", len(resolved.ReadinessChecks))
	}
	if len(resolved.BlockingReasons) != 1 || resolved.Warnings != nil {
		t.Fatalf("unexpected blocking/warnings: blockers=%#v warnings=%#v", resolved.BlockingReasons, resolved.Warnings)
	}
	if got := resolved.ReadinessChecks[0]; got.Status != DatabaseProtectionReadinessFailed || !got.Blocking {
		t.Fatalf("unexpected readiness check: %#v", got)
	}
}

func TestPostgresBarmanWALReadinessMissingCatalogIsRepairable(t *testing.T) {
	resolved := &postgresBarmanPITRWizardResolved{
		Instance: &DatabaseInstance{DBType: DBTypePostgreSQL},
		ExistingStream: &DatabaseLogArchiveStream{
			Status:  DatabaseLogArchiveStreamStatusRunning,
			Enabled: true,
		},
	}
	uc := &UseCase{}
	uc.addPostgresBarmanWALReadiness(context.Background(), resolved)
	if len(resolved.BlockingReasons) != 0 {
		t.Fatalf("missing base backup/WAL catalog should not block repair, got %#v", resolved.BlockingReasons)
	}
	if !containsProtectionWizardString(resolved.Warnings, "full backup") {
		t.Fatalf("expected full backup warning, got %#v", resolved.Warnings)
	}
	if len(resolved.ReadinessChecks) != 3 {
		t.Fatalf("expected stream/base/WAL readiness checks, got %#v", resolved.ReadinessChecks)
	}
	if got := resolved.ReadinessChecks[2]; got.ID != "wal_catalog" || got.Status != DatabaseProtectionReadinessPending || got.Blocking {
		t.Fatalf("unexpected WAL catalog readiness: %#v", got)
	}
}
