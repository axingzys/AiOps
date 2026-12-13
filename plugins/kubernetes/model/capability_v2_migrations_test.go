package model

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

func TestCapabilityV2MigrationsAreAdditiveAndComplete(t *testing.T) {
	t.Parallel()

	_, testFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate test source")
	}
	paths, err := filepath.Glob(filepath.Join(filepath.Dir(testFile), "..", "migrations", "20260905_*.sql"))
	if err != nil {
		t.Fatalf("glob migrations: %v", err)
	}
	if len(paths) != 13 {
		t.Fatalf("capability-v2 migration file count = %d, want 13", len(paths))
	}
	sort.Strings(paths)

	var combined strings.Builder
	for _, path := range paths {
		contents, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Fatalf("read %s: %v", path, readErr)
		}
		combined.Write(contents)
		combined.WriteByte('\n')
	}
	sql := combined.String()
	upperSQL := strings.ToUpper(sql)

	for _, destructive := range []string{"DROP TABLE", "DROP COLUMN", "RENAME TABLE", "TRUNCATE TABLE"} {
		if strings.Contains(upperSQL, destructive) {
			t.Errorf("expand migration contains forbidden destructive operation %q", destructive)
		}
	}
	if strings.Contains(upperSQL, " ON DELETE CASCADE") || strings.Contains(upperSQL, " ON DELETE SET NULL") {
		t.Error("capability-v2 history must never cascade or null out foreign-key history")
	}
	createCount := strings.Count(upperSQL, "CREATE TABLE")
	guardedCreateCount := strings.Count(upperSQL, "CREATE TABLE IF NOT EXISTS")
	if createCount != 30 {
		t.Errorf("CREATE TABLE count = %d, want 30", createCount)
	}
	if guardedCreateCount != createCount {
		t.Errorf("guarded CREATE TABLE count = %d, total CREATE TABLE count = %d", guardedCreateCount, createCount)
	}
	if count := strings.Count(upperSQL, "ON DELETE RESTRICT"); count < 20 {
		t.Errorf("ON DELETE RESTRICT count = %d, want at least 20", count)
	}

	expectedTables := []string{
		"k8s_addon_repositories",
		"k8s_addon_repository_sync_snapshots",
		"k8s_addon_repository_sync_items",
		"k8s_addon_repository_snapshot_versions",
		"k8s_addon_artifacts",
		"k8s_addon_packages",
		"k8s_addon_package_versions",
		"k8s_addon_artifact_observations",
		"k8s_addon_installations",
		"k8s_addon_revisions",
		"k8s_integration_bindings",
		"k8s_integration_test_receipts",
		"k8s_component_observations",
		"k8s_capability_conditions",
		"k8s_addon_preflights",
		"k8s_addon_operations",
		"k8s_addon_operation_events",
		"k8s_addon_operation_locks",
		"k8s_addon_recovery_holds",
		"k8s_addon_engine_ownership",
		"k8s_addon_migration_mappings",
		"k8s_addon_migration_issues",
		"k8s_addon_migration_checkpoints",
		"k8s_addon_audit_outbox",
		"k8s_addon_legacy_endpoint_hits",
		"k8s_addon_legacy_telemetry_recorder_state",
		"k8s_addon_legacy_retirement_evidence",
		"k8s_addon_production_readiness_evidence",
		"k8s_addon_isolated_kind_seal_claims",
		"k8s_traffic_governance_snapshots",
	}
	normalizedSQL := strings.ReplaceAll(sql, "`", "")
	for _, table := range expectedTables {
		needle := "CREATE TABLE IF NOT EXISTS " + table
		if !strings.Contains(normalizedSQL, needle) {
			t.Errorf("missing additive table declaration %s", table)
		}
	}
}

func TestCapabilityV2MigrationHasRequiredSafetyConstraints(t *testing.T) {
	t.Parallel()

	_, testFile, _, _ := runtime.Caller(0)
	migrationDir := filepath.Join(filepath.Dir(testFile), "..", "migrations")

	read := func(name string) string {
		t.Helper()
		contents, err := os.ReadFile(filepath.Join(migrationDir, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		return string(contents)
	}

	operationSQL := read("20260905_01_create_capability_v2_operation_tables.sql")
	catalogSQL := read("20260905_02_create_capability_v2_catalog_tables.sql")
	runtimeSQL := read("20260905_03_create_capability_v2_runtime_tables.sql")
	migrationSQL := read("20260905_04_create_capability_v2_migration_support.sql")
	cyclicSQL := read("20260905_05_add_capability_v2_cyclic_foreign_keys.sql")
	telemetrySQL := read("20260905_06_create_capability_v2_legacy_telemetry.sql")
	hardeningSQL := read("20260905_09_harden_capability_v2_legacy_telemetry.sql")
	readinessSQL := read("20260905_10_create_capability_v2_production_readiness_evidence.sql")
	membershipSQL := read("20260905_12_create_capability_v2_repository_snapshot_membership.sql")
	trafficSnapshotSQL := read("20260905_13_create_traffic_governance_snapshots.sql")

	for _, constraint := range []struct {
		sql  string
		name string
	}{
		{operationSQL, "uk_addon_operation_idempotency"},
		{operationSQL, "idx_addon_operation_claim"},
		{operationSQL, "uk_addon_operation_event_sequence"},
		{operationSQL, "uk_addon_audit_outbox_dedupe"},
		{catalogSQL, "uk_addon_package_source"},
		{catalogSQL, "uk_addon_package_version"},
		{catalogSQL, "uk_addon_repository_snapshot_operation"},
		{runtimeSQL, "uk_addon_helm_release_target"},
		{runtimeSQL, "uk_addon_revision_source_operation"},
		{runtimeSQL, "uk_cluster_integration"},
		{runtimeSQL, "uk_component_observation"},
		{runtimeSQL, "uk_capability_condition"},
		{migrationSQL, "uk_addon_migration_mapping"},
		{migrationSQL, "uk_addon_migration_issue"},
		{telemetrySQL, "uk_addon_legacy_endpoint_hit"},
		{readinessSQL, "uk_addon_production_readiness_evidence_uid"},
		{readinessSQL, "uk_addon_production_readiness_scope_sequence"},
		{membershipSQL, "idx_addon_repository_snapshot_version_reverse"},
		{trafficSnapshotSQL, "uk_k8s_tg_snapshot_uid"},
		{trafficSnapshotSQL, "uk_k8s_tg_snapshot_scan"},
		{trafficSnapshotSQL, "uk_k8s_tg_snapshot_idempotency"},
		{trafficSnapshotSQL, "idx_k8s_tg_snapshot_latest"},
	} {
		if !strings.Contains(constraint.sql, "`"+constraint.name+"`") {
			t.Errorf("missing safety constraint %s", constraint.name)
		}
	}
	if !strings.Contains(telemetrySQL, "`cluster_id` BIGINT UNSIGNED NULL") ||
		!strings.Contains(telemetrySQL, "GENERATED ALWAYS AS (IFNULL(`cluster_id`, 0)) STORED") {
		t.Error("legacy URL telemetry must aggregate both scoped and unscoped redirects without inventing a cluster foreign key")
	}

	if strings.Count(cyclicSQL, "information_schema`.`table_constraints") != 2 {
		t.Error("each cyclic foreign key must be protected by an information_schema replay guard")
	}
	if strings.Count(hardeningSQL, "information_schema`.`columns") != 5 ||
		strings.Count(hardeningSQL, "information_schema`.`statistics") != 1 {
		t.Error("legacy telemetry hardening DDL must guard every column and index for partial replay")
	}
	for _, required := range []string{"`gap_open` TINYINT(1) NOT NULL DEFAULT 1", "`gap_generation` BIGINT UNSIGNED NOT NULL DEFAULT 1", "continuity_seal_digest"} {
		if !strings.Contains(hardeningSQL, required) {
			t.Errorf("legacy telemetry hardening migration is missing fail-closed state %q", required)
		}
	}
	for _, required := range []string{
		"`environment`", "`deployment_uid`", "`database_identity_digest`", "`execution_target_identity_digest`",
		"`evidence_sequence`", "`signature` BINARY(64)", "CHECK (`evidence_sequence` > 0)",
	} {
		if !strings.Contains(readinessSQL, required) {
			t.Errorf("production readiness evidence migration is missing binding or replay guard %q", required)
		}
	}
	for _, name := range []string{
		"fk_addon_repository_active_snapshot",
		"fk_addon_installation_current_revision",
	} {
		if !strings.Contains(cyclicSQL, name) {
			t.Errorf("missing guarded cyclic foreign key %s", name)
		}
	}
	for _, name := range []string{
		"fk_addon_repository_snapshot_version_snapshot",
		"fk_addon_repository_snapshot_version_version",
	} {
		if !strings.Contains(membershipSQL, name) {
			t.Errorf("missing repository snapshot membership constraint %s", name)
		}
	}
	if strings.Contains(strings.ToUpper(membershipSQL), "INSERT IGNORE") {
		t.Error("repository snapshot membership replay must not suppress non-duplicate data errors")
	}
	for _, required := range []string{
		"FOREIGN KEY (`cluster_id`) REFERENCES `k8s_clusters` (`id`) ON DELETE RESTRICT",
		"CHECK (JSON_VALID(`payload_json`))",
		"CHECK (`payload_sha256` REGEXP '^[0-9a-f]{64}$')",
		"`payload_json` MEDIUMTEXT NOT NULL",
	} {
		if !strings.Contains(trafficSnapshotSQL, required) {
			t.Errorf("traffic governance snapshot migration is missing immutable integrity rule %q", required)
		}
	}
	for _, identity := range []string{
		"$.candidate.package.packageKey",
		"$.candidate.package.sourceName",
		"$.candidate.version.version",
		"$.candidate.version.artifactDigest",
	} {
		if !strings.Contains(membershipSQL, identity) {
			t.Errorf("repository snapshot membership backfill is missing identity check %s", identity)
		}
	}
}
