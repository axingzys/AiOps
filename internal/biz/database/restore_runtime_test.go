package database

import (
	"strings"
	"testing"
)

func TestNormalizeRestoreRuntimeConfigRejectsSecretsAndDangerousVolumes(t *testing.T) {
	if _, err := normalizeRestoreRuntimeConfig(DBTypePostgreSQL, &DatabaseRestoreRuntimeConfig{
		ContainerImage: "postgres:17",
		Env: map[string]string{
			"POSTGRES_PASSWORD": "secret",
		},
	}); err == nil {
		t.Fatalf("expected password-like env to be rejected")
	}
	if _, err := normalizeRestoreRuntimeConfig(DBTypePostgreSQL, &DatabaseRestoreRuntimeConfig{
		ContainerImage: "postgres:17",
		VolumeMounts: []DatabaseRestoreRuntimeVolumeMount{{
			SourcePath:     "/var/run/docker.sock",
			ContainerPath:  "/var/run/docker.sock",
			ReadOnly:       true,
			RequiredOnHost: true,
		}},
	}); err == nil {
		t.Fatalf("expected docker socket mount to be rejected")
	}
}

func TestMatchPostgreSQLRestoreRuntimeRequiresMajorAndExtensions(t *testing.T) {
	manifest := DatabaseRuntimeManifestPayload{
		Engine:                 DBTypePostgreSQL,
		Version:                "17.5",
		ServerVersionNum:       170005,
		SharedPreloadLibraries: []string{"timescaledb"},
		InstalledExtensions: []DatabaseRuntimeExtension{
			{Name: "postgis", Version: "3.5"},
			{Name: "timescaledb", Version: "2.17"},
		},
	}
	capability := DatabaseRestoreRuntimeCapability{
		Engine:              DBTypePostgreSQL,
		ContainerImage:      "postgres:16",
		Version:             "16.9",
		ServerVersionNum:    160009,
		AvailableExtensions: []string{"postgis"},
	}
	result := matchRestoreRuntime(manifest, capability)
	if result.Status != DatabaseRestoreRuntimeMatchFailed {
		t.Fatalf("status=%s, want failed: %+v", result.Status, result)
	}
	if !runtimeMatchHasBlockingIssue(result, "version_major_mismatch") {
		t.Fatalf("expected version major blocking issue: %+v", result.Checks)
	}
	if !runtimeMatchHasBlockingIssue(result, "missing_preload_library") || !runtimeMatchHasBlockingIssue(result, "missing_extension") {
		t.Fatalf("expected extension/preload blocking issues: %+v", result.Checks)
	}
}

func TestMatchPostgreSQLRestoreRuntimeReportsPassingPreloadAndExtensions(t *testing.T) {
	manifest := DatabaseRuntimeManifestPayload{
		Engine:                 DBTypePostgreSQL,
		Version:                "14.23",
		ServerVersionNum:       140023,
		SharedPreloadLibraries: []string{"pg_stat_statements"},
		InstalledExtensions: []DatabaseRuntimeExtension{
			{Name: "hstore", Version: "1.8"},
			{Name: "pg_stat_statements", Version: "1.9"},
			{Name: "pgcrypto", Version: "1.3"},
			{Name: "uuid-ossp", Version: "1.1"},
			{Name: "plpgsql", Version: "1.0"},
		},
	}
	capability := DatabaseRestoreRuntimeCapability{
		Engine:                 DBTypePostgreSQL,
		ContainerImage:         "postgres:14",
		CommandArgs:            []string{"-c", "shared_preload_libraries=pg_stat_statements"},
		Version:                "postgres (PostgreSQL) 14.23",
		ServerVersionNum:       140023,
		AvailableExtensions:    []string{"hstore", "pg_stat_statements", "pgcrypto", "uuid-ossp", "plpgsql"},
		SharedPreloadLibraries: []string{"pg_stat_statements"},
	}
	result := matchRestoreRuntime(manifest, capability)
	if result.Status != DatabaseRestoreRuntimeMatchPassed {
		t.Fatalf("status=%s, want passed: %+v", result.Status, result)
	}
	if !runtimeMatchHasPassedCheck(result, "preload_libraries") {
		t.Fatalf("expected passed preload check: %+v", result.Checks)
	}
	if !runtimeMatchHasPassedCheck(result, "postgresql_extensions") {
		t.Fatalf("expected passed extension check: %+v", result.Checks)
	}
}

func TestBuildBarmanRestoreScriptUsesRuntimeDataDirAndArgs(t *testing.T) {
	script, err := buildBarmanRestoreScript(barmanRestoreScriptInput{
		RestoreJobID:     12,
		RestorePlanID:    7,
		RunnerHostID:     3,
		WorkRoot:         "/var/lib/opshub/database-runner",
		ContainerName:    "opshub-pg-restore-12",
		ContainerImage:   "postgis-timescaledb:17-3.5",
		ListenPort:       25432,
		DatabaseName:     "postgres",
		DBUsername:       "postgres",
		DBPassword:       "secret",
		BarmanServerName: "pg-main",
		BackupID:         "20260429T010203",
		TargetType:       "time",
		TargetValue:      "2026-04-29 10:00:00",
		TargetAction:     "pause",
		GetWAL:           true,
		StartInstance:    true,
		RuntimeConfig: DatabaseRestoreRuntimeConfig{
			DataDirMountPath:    "/var/lib/postgresql/custom-data",
			ListenContainerPort: 5433,
			CommandArgs:         []string{"-c", "shared_preload_libraries=timescaledb"},
		},
	})
	if err != nil {
		t.Fatalf("build script: %v", err)
	}
	for _, want := range []string{
		`RESTORE_DATADIR_MOUNT='/var/lib/postgresql/custom-data'`,
		`RESTORE_CONTAINER_PORT=5433`,
		`restore_command = 'cp ''/var/lib/postgresql/custom-data/barman_wal/%f'' ''%p'''`,
		`-p "127.0.0.1:$LISTEN_PORT:$RESTORE_CONTAINER_PORT"`,
		`-v "$DEST_DIR:$RESTORE_DATADIR_MOUNT"`,
		`"$CONTAINER_IMAGE" -c listen_addresses='*' -c port="$RESTORE_CONTAINER_PORT" -c shared_preload_libraries=timescaledb`,
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("script missing %q:\n%s", want, script)
		}
	}
}

func TestBuildPhysicalRestoreScriptUsesRuntimeDataDir(t *testing.T) {
	script, err := buildPhysicalRestoreScript(physicalRestoreScriptInput{
		RestoreJobID:    11,
		RestorePlanID:   22,
		RunnerHostID:    7,
		WorkRoot:        "/var/lib/opshub/database-runner",
		ContainerName:   "opshub-restore-22",
		ContainerImage:  "mysql:8.0",
		ListenPort:      24306,
		ToolName:        "xtrabackup",
		TargetTime:      "2026-04-29 10:00:00",
		BackupBinlogPos: 4,
		Base: physicalRestoreArtifact{
			Kind:           "base",
			ID:             1,
			FileName:       "base.physical.tar.gz",
			SourcePath:     "/backup/base.physical.tar.gz",
			ChecksumSHA256: strings.Repeat("a", 64),
			FileSize:       1024,
		},
		RuntimeConfig: DatabaseRestoreRuntimeConfig{
			DataDirMountPath: "/custom/mysql-data",
			CommandArgs:      []string{"--lower_case_table_names=1"},
		},
	})
	if err != nil {
		t.Fatalf("build script: %v", err)
	}
	for _, want := range []string{
		`RESTORE_DATADIR_MOUNT='/custom/mysql-data'`,
		`-v "$BASE_DIR:$RESTORE_DATADIR_MOUNT"`,
		`--skip-grant-tables --skip-networking=OFF --port=3306 --bind-address=0.0.0.0 --lower_case_table_names=1`,
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("script missing %q:\n%s", want, script)
		}
	}
}

func runtimeMatchHasBlockingIssue(result DatabaseRestoreRuntimeMatchResult, id string) bool {
	for _, check := range result.Checks {
		if check.ID == id && check.Blocking {
			return true
		}
	}
	return false
}

func runtimeMatchHasPassedCheck(result DatabaseRestoreRuntimeMatchResult, id string) bool {
	for _, check := range result.Checks {
		if check.ID == id && check.Status == DatabaseRestoreRuntimeMatchPassed {
			return true
		}
	}
	return false
}
