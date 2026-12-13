package database

import "testing"

func TestPostgresProtectionBootstrapInitialStepsUseBarmanAndWAL(t *testing.T) {
	steps := postgresProtectionBootstrapInitialSteps(false)
	if len(steps) != 8 {
		t.Fatalf("step count = %d, want 8", len(steps))
	}
	want := []struct {
		step  string
		label string
	}{
		{DatabaseProtectionBootstrapStepPrecheck, "预检"},
		{DatabaseProtectionBootstrapStepApplyPolicy, "创建/复用 Barman"},
		{DatabaseProtectionBootstrapStepRunFull, "首次 Base Backup"},
		{DatabaseProtectionBootstrapStepSyncBarmanCatalog, "同步 Catalog"},
		{DatabaseProtectionBootstrapStepSyncWAL, "同步 WAL"},
		{DatabaseProtectionBootstrapStepBarmanCheck, "Barman check"},
		{DatabaseProtectionBootstrapStepRestorePlan, "恢复计划"},
		{DatabaseProtectionBootstrapStepProfile, "保护概览"},
	}
	for idx, item := range want {
		if steps[idx].Step != item.step || steps[idx].Label != item.label {
			t.Fatalf("step[%d] = %+v, want step=%q label=%q", idx, steps[idx], item.step, item.label)
		}
	}
	for _, step := range steps {
		if step.Step == DatabaseProtectionBootstrapStepCatchUpBinlog {
			t.Fatalf("PostgreSQL bootstrap must not expose MySQL binlog catch-up step: %+v", steps)
		}
	}
}

func TestPostgresProtectionBootstrapWizardRequestDefaults(t *testing.T) {
	req := postgresProtectionBootstrapWizardRequest(&DatabaseProtectionBootstrapRequest{
		DatabaseMySQLPITRWizardRequest: DatabaseMySQLPITRWizardRequest{
			InstanceID:   47,
			RunnerHostID: 15,
		},
		ReuseBarmanServerID: 9,
	}, false)

	if req.InstanceID != 47 || req.RunnerHostID != 15 || req.ReuseBarmanServerID != 9 {
		t.Fatalf("unexpected routing fields: %+v", req)
	}
	if req.RetentionPolicy != "RECOVERY WINDOW OF 30 DAYS" {
		t.Fatalf("retention = %q, want default recovery window", req.RetentionPolicy)
	}
	if req.BackupMethod != "postgres" {
		t.Fatalf("backupMethod = %q, want postgres", req.BackupMethod)
	}
	if !boolDefault(req.StreamingArchiverEnabled, false) {
		t.Fatalf("streaming archiver should default to enabled")
	}
	if boolDefault(req.ArchiverEnabled, true) {
		t.Fatalf("file archiver should default to disabled")
	}
	if req.RunCheckNow == nil || !*req.RunCheckNow || req.SyncCatalogNow == nil || !*req.SyncCatalogNow || req.SyncWALNow == nil || !*req.SyncWALNow {
		t.Fatalf("check/catalog/WAL sync should default to true: %+v", req)
	}
	if req.RunInitialBackupNow == nil || *req.RunInitialBackupNow {
		t.Fatalf("wizard apply should not dispatch initial backup directly: %+v", req)
	}
}
