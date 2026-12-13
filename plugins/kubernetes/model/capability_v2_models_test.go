package model

import (
	"reflect"
	"strings"
	"sync"
	"testing"

	"gorm.io/gorm/schema"
)

func TestCapabilityV2ModelTableNames(t *testing.T) {
	t.Parallel()

	got := map[string]string{
		"Repository":                   (Repository{}).TableName(),
		"RepositorySyncSnapshot":       (RepositorySyncSnapshot{}).TableName(),
		"RepositorySyncItem":           (RepositorySyncItem{}).TableName(),
		"RepositorySnapshotVersion":    (RepositorySnapshotVersion{}).TableName(),
		"Artifact":                     (Artifact{}).TableName(),
		"Package":                      (Package{}).TableName(),
		"PackageVersion":               (PackageVersion{}).TableName(),
		"ArtifactObservation":          (ArtifactObservation{}).TableName(),
		"Operation":                    (Operation{}).TableName(),
		"OperationEvent":               (OperationEvent{}).TableName(),
		"OperationLock":                (OperationLock{}).TableName(),
		"RecoveryHold":                 (RecoveryHold{}).TableName(),
		"EngineOwnership":              (EngineOwnership{}).TableName(),
		"Installation":                 (Installation{}).TableName(),
		"Revision":                     (Revision{}).TableName(),
		"IntegrationBinding":           (IntegrationBinding{}).TableName(),
		"IntegrationTestReceipt":       (IntegrationTestReceipt{}).TableName(),
		"ComponentObservation":         (ComponentObservation{}).TableName(),
		"Condition":                    (Condition{}).TableName(),
		"Preflight":                    (Preflight{}).TableName(),
		"LegacyEndpointHit":            (LegacyEndpointHit{}).TableName(),
		"LegacyTelemetryRecorderState": (LegacyTelemetryRecorderState{}).TableName(),
		"AuditOutbox":                  (AuditOutbox{}).TableName(),
		"MigrationMapping":             (MigrationMapping{}).TableName(),
		"MigrationIssue":               (MigrationIssue{}).TableName(),
		"MigrationCheckpoint":          (MigrationCheckpoint{}).TableName(),
		"TrafficGovernanceSnapshot":    (TrafficGovernanceSnapshot{}).TableName(),
	}

	want := map[string]string{
		"Repository":                   "k8s_addon_repositories",
		"RepositorySyncSnapshot":       "k8s_addon_repository_sync_snapshots",
		"RepositorySyncItem":           "k8s_addon_repository_sync_items",
		"RepositorySnapshotVersion":    "k8s_addon_repository_snapshot_versions",
		"Artifact":                     "k8s_addon_artifacts",
		"Package":                      "k8s_addon_packages",
		"PackageVersion":               "k8s_addon_package_versions",
		"ArtifactObservation":          "k8s_addon_artifact_observations",
		"Operation":                    "k8s_addon_operations",
		"OperationEvent":               "k8s_addon_operation_events",
		"OperationLock":                "k8s_addon_operation_locks",
		"RecoveryHold":                 "k8s_addon_recovery_holds",
		"EngineOwnership":              "k8s_addon_engine_ownership",
		"Installation":                 "k8s_addon_installations",
		"Revision":                     "k8s_addon_revisions",
		"IntegrationBinding":           "k8s_integration_bindings",
		"IntegrationTestReceipt":       "k8s_integration_test_receipts",
		"ComponentObservation":         "k8s_component_observations",
		"Condition":                    "k8s_capability_conditions",
		"Preflight":                    "k8s_addon_preflights",
		"LegacyEndpointHit":            "k8s_addon_legacy_endpoint_hits",
		"LegacyTelemetryRecorderState": "k8s_addon_legacy_telemetry_recorder_state",
		"AuditOutbox":                  "k8s_addon_audit_outbox",
		"MigrationMapping":             "k8s_addon_migration_mappings",
		"MigrationIssue":               "k8s_addon_migration_issues",
		"MigrationCheckpoint":          "k8s_addon_migration_checkpoints",
		"TrafficGovernanceSnapshot":    "k8s_traffic_governance_snapshots",
	}

	for modelName, wantTable := range want {
		if got[modelName] != wantTable {
			t.Errorf("%s.TableName() = %q, want %q", modelName, got[modelName], wantTable)
		}
	}
}

func TestCapabilityV2PublicEntitiesUseInternalBigintAndPublicULID(t *testing.T) {
	t.Parallel()

	entities := []any{
		Repository{}, RepositorySyncSnapshot{}, RepositorySyncItem{}, Artifact{},
		Package{}, PackageVersion{}, ArtifactObservation{}, Operation{}, OperationEvent{},
		Installation{}, Revision{}, IntegrationBinding{}, IntegrationTestReceipt{},
		ComponentObservation{}, Condition{}, Preflight{}, AuditOutbox{}, MigrationMapping{},
		MigrationIssue{}, MigrationCheckpoint{},
		TrafficGovernanceSnapshot{},
	}

	for _, entity := range entities {
		typ := reflect.TypeOf(entity)
		t.Run(typ.Name(), func(t *testing.T) {
			id, ok := typ.FieldByName("ID")
			if !ok || id.Type.Kind() != reflect.Uint64 {
				t.Fatalf("ID must be an internal uint64 primary key")
			}
			if id.Tag.Get("json") != "-" || !strings.Contains(id.Tag.Get("gorm"), "primaryKey") {
				t.Fatalf("ID must be hidden from JSON and marked primaryKey: %#v", id.Tag)
			}

			uid, ok := typ.FieldByName("UID")
			if !ok || uid.Type.Kind() != reflect.String {
				t.Fatalf("UID must be a string ULID")
			}
			gormTag := uid.Tag.Get("gorm")
			if uid.Tag.Get("json") != "uid" || !strings.Contains(gormTag, "char(26)") ||
				!strings.Contains(gormTag, "not null") || !strings.Contains(gormTag, "uniqueIndex") {
				t.Fatalf("UID must be a required, unique CHAR(26) public identity: %#v", uid.Tag)
			}
		})
	}
}

func TestCapabilityV2CoordinationRowsUseScopePrimaryKey(t *testing.T) {
	t.Parallel()

	for _, entity := range []any{OperationLock{}, RecoveryHold{}, EngineOwnership{}} {
		typ := reflect.TypeOf(entity)
		field, ok := typ.FieldByName("ScopeKey")
		if !ok || !strings.Contains(field.Tag.Get("gorm"), "primaryKey") {
			t.Errorf("%s.ScopeKey must be the primary key", typ.Name())
		}
	}
}

func TestCapabilityV2RepositorySnapshotMembershipUsesCompositePrimaryKey(t *testing.T) {
	t.Parallel()

	typ := reflect.TypeOf(RepositorySnapshotVersion{})
	for _, fieldName := range []string{"SnapshotID", "PackageVersionID"} {
		field, ok := typ.FieldByName(fieldName)
		if !ok || !strings.Contains(field.Tag.Get("gorm"), "primaryKey") ||
			!strings.Contains(field.Tag.Get("gorm"), "autoIncrement:false") {
			t.Errorf("RepositorySnapshotVersion.%s must be a non-incrementing composite primary key", fieldName)
		}
	}
}

func TestCapabilityV2CriticalCompositeConstraintsAreDeclared(t *testing.T) {
	t.Parallel()

	assertCompositeTag(t, reflect.TypeOf(Installation{}), "ClusterID", "uk_addon_helm_release_target")
	assertCompositeTag(t, reflect.TypeOf(Installation{}), "Namespace", "uk_addon_helm_release_target")
	assertCompositeTag(t, reflect.TypeOf(Installation{}), "ReleaseName", "uk_addon_helm_release_target")
	assertCompositeTag(t, reflect.TypeOf(Operation{}), "OperatorID", "uk_addon_operation_idempotency")
	assertCompositeTag(t, reflect.TypeOf(Operation{}), "ScopeKey", "uk_addon_operation_idempotency")
	assertCompositeTag(t, reflect.TypeOf(Operation{}), "IdempotencyKey", "uk_addon_operation_idempotency")
	assertCompositeTag(t, reflect.TypeOf(MigrationMapping{}), "SourceTable", "uk_addon_migration_mapping")
	assertCompositeTag(t, reflect.TypeOf(MigrationMapping{}), "SourcePK", "uk_addon_migration_mapping")
	assertCompositeTag(t, reflect.TypeOf(MigrationMapping{}), "SourceFragment", "uk_addon_migration_mapping")
	assertCompositeTag(t, reflect.TypeOf(MigrationMapping{}), "TargetType", "uk_addon_migration_mapping")
	assertCompositeTag(t, reflect.TypeOf(TrafficGovernanceSnapshot{}), "ClusterID", "uk_k8s_tg_snapshot_scan")
	assertCompositeTag(t, reflect.TypeOf(TrafficGovernanceSnapshot{}), "ScanID", "uk_k8s_tg_snapshot_scan")
	assertCompositeTag(t, reflect.TypeOf(TrafficGovernanceSnapshot{}), "ClusterID", "uk_k8s_tg_snapshot_idempotency")
	assertCompositeTag(t, reflect.TypeOf(TrafficGovernanceSnapshot{}), "IdempotencyKey", "uk_k8s_tg_snapshot_idempotency")
	assertCompositeTag(t, reflect.TypeOf(TrafficGovernanceSnapshot{}), "UID", "uk_k8s_tg_snapshot_uid")
	assertIndexTag(t, reflect.TypeOf(TrafficGovernanceSnapshot{}), "ClusterID", "idx_k8s_tg_snapshot_latest")
	assertIndexTag(t, reflect.TypeOf(TrafficGovernanceSnapshot{}), "ObservedAt", "idx_k8s_tg_snapshot_latest")
	assertIndexTag(t, reflect.TypeOf(TrafficGovernanceSnapshot{}), "ID", "idx_k8s_tg_snapshot_latest")
}

func TestCapabilityV2SecretAndExecutionMaterialIsNotJSONSerializable(t *testing.T) {
	t.Parallel()

	fields := []struct {
		entity any
		name   string
	}{
		{Repository{}, "AuthSecretRef"},
		{Repository{}, "CASecretRef"},
		{IntegrationBinding{}, "AuthSecretRef"},
		{IntegrationTestReceipt{}, "SecretRefVersion"},
		{Revision{}, "SecretRefsJSON"},
		{Revision{}, "ExecutionBundleMAC"},
		{Preflight{}, "SecretRefVersionsJSON"},
		{Preflight{}, "ExecutionBundleMAC"},
		{Operation{}, "CommandJSONRedacted"},
		{Operation{}, "ExecutorCredentialVersion"},
	}

	for _, item := range fields {
		typ := reflect.TypeOf(item.entity)
		field, ok := typ.FieldByName(item.name)
		if !ok {
			t.Fatalf("%s.%s does not exist", typ.Name(), item.name)
		}
		if field.Tag.Get("json") != "-" {
			t.Errorf("%s.%s json tag = %q, want -", typ.Name(), item.name, field.Tag.Get("json"))
		}
	}
}

func TestCapabilityV2AcronymColumnsMatchExplicitSQL(t *testing.T) {
	t.Parallel()

	cases := []struct {
		entity any
		field  string
		column string
	}{
		{Repository{}, "UID", "uid"},
		{Repository{}, "URL", "url"},
		{Repository{}, "CASecretRef", "ca_secret_ref"},
		{PackageVersion{}, "UISchemaJSON", "ui_schema_json"},
		{PackageVersion{}, "CRDsJSON", "crds_json"},
		{IntegrationBinding{}, "TLSConfigJSON", "tls_config_json"},
		{IntegrationTestReceipt{}, "BaseBindingUID", "base_binding_uid"},
		{IntegrationTestReceipt{}, "BaseETag", "base_etag"},
		{Revision{}, "ExecutionBundleMAC", "execution_bundle_mac"},
		{AuditOutbox{}, "AggregateUID", "aggregate_uid"},
		{MigrationMapping{}, "SourcePK", "source_pk"},
		{TrafficGovernanceSnapshot{}, "UID", "uid"},
		{TrafficGovernanceSnapshot{}, "ScanID", "scan_id"},
		{TrafficGovernanceSnapshot{}, "PayloadJSON", "payload_json"},
		{TrafficGovernanceSnapshot{}, "PayloadSHA256", "payload_sha256"},
	}

	cache := &sync.Map{}
	for _, item := range cases {
		parsed, err := schema.Parse(item.entity, cache, schema.NamingStrategy{})
		if err != nil {
			t.Fatalf("parse %T: %v", item.entity, err)
		}
		field := parsed.LookUpField(item.field)
		if field == nil {
			t.Fatalf("%T.%s is missing from GORM schema", item.entity, item.field)
		}
		if field.DBName != item.column {
			t.Errorf("%T.%s DBName = %q, want %q", item.entity, item.field, field.DBName, item.column)
		}
	}
}

func assertCompositeTag(t *testing.T, typ reflect.Type, fieldName, indexName string) {
	t.Helper()
	field, ok := typ.FieldByName(fieldName)
	if !ok {
		t.Fatalf("%s.%s does not exist", typ.Name(), fieldName)
	}
	if !strings.Contains(field.Tag.Get("gorm"), "uniqueIndex:"+indexName) {
		t.Errorf("%s.%s is missing composite unique index %s", typ.Name(), fieldName, indexName)
	}
}

func assertIndexTag(t *testing.T, typ reflect.Type, fieldName, indexName string) {
	t.Helper()
	field, ok := typ.FieldByName(fieldName)
	if !ok {
		t.Fatalf("%s.%s does not exist", typ.Name(), fieldName)
	}
	if !strings.Contains(field.Tag.Get("gorm"), "index:"+indexName) {
		t.Errorf("%s.%s is missing index %s", typ.Name(), fieldName, indexName)
	}
}
