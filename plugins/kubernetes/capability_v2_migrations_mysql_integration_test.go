//go:build mysqlintegration

package kubernetes

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

func TestMySQLIntegrationCapabilityV2MigrationsAreReplaySafe(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("OPSHUB_CAPABILITY_MYSQL_DSN"))
	if dsn == "" {
		t.Skip("OPSHUB_CAPABILITY_MYSQL_DSN is not configured")
	}
	parsed, err := mysqldriver.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("parse isolated MySQL DSN: %v", err)
	}
	databaseName := strings.ToLower(strings.TrimSpace(parsed.DBName))
	if !strings.HasSuffix(databaseName, "_ci") && !strings.HasSuffix(databaseName, "_test") {
		t.Fatalf("refuse migration replay test outside an isolated *_ci/*_test database: %q", parsed.DBName)
	}

	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open isolated MySQL: %v", err)
	}
	if err := db.Exec(`CREATE TABLE IF NOT EXISTS k8s_clusters (
		id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
		PRIMARY KEY (id)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`).Error; err != nil {
		t.Fatalf("create legacy cluster prerequisite: %v", err)
	}
	if err := runCapabilityV2Migrations(db); err != nil {
		t.Fatalf("first capability-v2 migration run: %v", err)
	}
	var firstLedger []capabilityV2MigrationRecord
	if err := db.Order("version").Find(&firstLedger).Error; err != nil {
		t.Fatalf("read first migration ledger: %v", err)
	}
	if err := runCapabilityV2Migrations(db); err != nil {
		t.Fatalf("replayed capability-v2 migration run: %v", err)
	}
	var replayedLedger []capabilityV2MigrationRecord
	if err := db.Order("version").Find(&replayedLedger).Error; err != nil {
		t.Fatalf("read replayed migration ledger: %v", err)
	}

	entries, err := fs.Glob(capabilityV2MigrationFiles, "migrations/20260905_*.sql")
	if err != nil {
		t.Fatalf("list embedded migrations: %v", err)
	}
	sort.Strings(entries)
	if len(entries) != 13 || len(firstLedger) != 13 || len(replayedLedger) != 13 {
		t.Fatalf("migration cardinality files/first/replay = %d/%d/%d, want 13/13/13", len(entries), len(firstLedger), len(replayedLedger))
	}
	for index, filename := range entries {
		contents, readErr := capabilityV2MigrationFiles.ReadFile(filename)
		if readErr != nil {
			t.Fatalf("read embedded migration %s: %v", filename, readErr)
		}
		digest := sha256.Sum256(contents)
		wantChecksum := hex.EncodeToString(digest[:])
		wantVersion := strings.TrimSuffix(strings.TrimPrefix(filename, "migrations/"), ".sql")
		first := firstLedger[index]
		replayed := replayedLedger[index]
		if first.Version != wantVersion || first.Checksum != wantChecksum {
			t.Fatalf("first ledger[%d] = %s/%s, want %s/%s", index, first.Version, first.Checksum, wantVersion, wantChecksum)
		}
		if replayed.Version != first.Version || replayed.Checksum != first.Checksum || !replayed.AppliedAt.Equal(first.AppliedAt) {
			t.Fatalf("replay mutated immutable ledger row %s: first=%#v replayed=%#v", wantVersion, first, replayed)
		}
	}

	var runtimeTables int64
	if err := db.Raw(`SELECT COUNT(*) FROM information_schema.tables
		WHERE table_schema = DATABASE()
		  AND table_name IN (
			'k8s_addon_packages',
			'k8s_addon_installations',
			'k8s_addon_operations',
			'k8s_addon_audit_outbox',
			'k8s_integration_test_receipts',
			'k8s_addon_repository_sync_items',
			'k8s_addon_repository_snapshot_versions',
			'k8s_traffic_governance_snapshots',
			'k8s_addon_production_readiness_evidence',
			'k8s_addon_isolated_kind_seal_claims'
		  )`).Scan(&runtimeTables).Error; err != nil {
		t.Fatalf("count capability-v2 runtime tables: %v", err)
	}
	if runtimeTables != 10 {
		t.Fatalf("critical capability-v2 runtime tables = %d, want 10", runtimeTables)
	}
}

func TestMySQLIntegrationTrafficGovernanceSnapshotSchemaAndConstraints(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("OPSHUB_CAPABILITY_MYSQL_DSN"))
	if dsn == "" {
		t.Skip("OPSHUB_CAPABILITY_MYSQL_DSN is not configured")
	}
	parsed, err := mysqldriver.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("parse isolated MySQL DSN: %v", err)
	}
	databaseName := strings.ToLower(strings.TrimSpace(parsed.DBName))
	if !strings.HasSuffix(databaseName, "_ci") && !strings.HasSuffix(databaseName, "_test") {
		t.Fatalf("refuse traffic snapshot test outside an isolated *_ci/*_test database: %q", parsed.DBName)
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open isolated MySQL: %v", err)
	}
	if err := db.Exec(`CREATE TABLE IF NOT EXISTS k8s_clusters (
		id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
		PRIMARY KEY (id)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`).Error; err != nil {
		t.Fatalf("create legacy cluster prerequisite: %v", err)
	}
	if err := runCapabilityV2Migrations(db); err != nil {
		t.Fatalf("prepare capability-v2 migrations: %v", err)
	}

	var columns int64
	if err := db.Raw(`SELECT COUNT(*) FROM information_schema.columns
		WHERE table_schema = DATABASE()
		  AND table_name = 'k8s_traffic_governance_snapshots'
		  AND column_name IN (
		    'id','uid','cluster_id','scan_id','idempotency_key','payload_json',
		    'payload_sha256','observed_at','created_at'
		  )`).Scan(&columns).Error; err != nil {
		t.Fatalf("count traffic snapshot columns: %v", err)
	}
	var indexes int64
	if err := db.Raw(`SELECT COUNT(DISTINCT index_name) FROM information_schema.statistics
		WHERE table_schema = DATABASE()
		  AND table_name = 'k8s_traffic_governance_snapshots'
		  AND index_name IN (
		    'uk_k8s_tg_snapshot_uid','uk_k8s_tg_snapshot_scan',
		    'uk_k8s_tg_snapshot_idempotency','idx_k8s_tg_snapshot_latest'
		  )`).Scan(&indexes).Error; err != nil {
		t.Fatalf("count traffic snapshot indexes: %v", err)
	}
	var foreignKeys int64
	if err := db.Raw(`SELECT COUNT(*) FROM information_schema.referential_constraints
		WHERE constraint_schema = DATABASE()
		  AND table_name = 'k8s_traffic_governance_snapshots'
		  AND constraint_name = 'fk_k8s_tg_snapshot_cluster'
		  AND delete_rule = 'RESTRICT'`).Scan(&foreignKeys).Error; err != nil {
		t.Fatalf("count traffic snapshot foreign keys: %v", err)
	}
	var checks int64
	if err := db.Raw(`SELECT COUNT(*) FROM information_schema.table_constraints
		WHERE constraint_schema = DATABASE()
		  AND table_name = 'k8s_traffic_governance_snapshots'
		  AND constraint_name IN (
		    'chk_k8s_tg_snapshot_payload_json',
		    'chk_k8s_tg_snapshot_payload_sha256'
		  )
		  AND constraint_type = 'CHECK'`).Scan(&checks).Error; err != nil {
		t.Fatalf("count traffic snapshot checks: %v", err)
	}
	var exactPayloadColumn int64
	if err := db.Raw(`SELECT COUNT(*) FROM information_schema.columns
		WHERE table_schema = DATABASE()
		  AND table_name = 'k8s_traffic_governance_snapshots'
		  AND column_name = 'payload_json'
		  AND data_type = 'mediumtext'`).Scan(&exactPayloadColumn).Error; err != nil {
		t.Fatalf("verify traffic snapshot payload storage: %v", err)
	}
	if columns != 9 || indexes != 4 || foreignKeys != 1 || checks != 2 || exactPayloadColumn != 1 {
		t.Fatalf("traffic snapshot schema columns/indexes/fks/checks/exact-payload=%d/%d/%d/%d/%d, want 9/4/1/2/1", columns, indexes, foreignKeys, checks, exactPayloadColumn)
	}

	clusterID := uint64(time.Now().UTC().UnixNano())
	if err := db.Exec(`INSERT INTO k8s_clusters (id) VALUES (?)`, clusterID).Error; err != nil {
		t.Fatalf("create traffic snapshot cluster fixture: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Where("cluster_id = ?", clusterID).Delete(&model.TrafficGovernanceSnapshot{}).Error
		_ = db.Exec(`DELETE FROM k8s_clusters WHERE id = ?`, clusterID).Error
	})

	uid, err := capability.NewUID()
	if err != nil {
		t.Fatalf("create traffic snapshot UID: %v", err)
	}
	scanID := "tg-" + uid
	payloadBytes, err := json.Marshal(map[string]any{
		"clusterId": clusterID,
		"scanId":    scanID,
		"mode":      "readonly",
	})
	if err != nil {
		t.Fatalf("marshal traffic snapshot payload: %v", err)
	}
	digest := sha256.Sum256(payloadBytes)
	now := time.Now().UTC().Truncate(time.Millisecond)
	record := model.TrafficGovernanceSnapshot{
		UID: uid, ClusterID: clusterID, ScanID: scanID,
		IdempotencyKey: "m13-idempotency-" + strings.ToLower(uid),
		PayloadJSON:    string(payloadBytes), PayloadSHA256: hex.EncodeToString(digest[:]),
		ObservedAt: now, CreatedAt: now,
	}
	if err := db.Create(&record).Error; err != nil {
		t.Fatalf("insert valid traffic snapshot: %v", err)
	}
	var stored model.TrafficGovernanceSnapshot
	if err := db.Where("cluster_id = ? AND scan_id = ?", clusterID, scanID).First(&stored).Error; err != nil {
		t.Fatalf("read inserted traffic snapshot: %v", err)
	}
	if stored.UID != uid || stored.PayloadJSON != string(payloadBytes) || stored.PayloadSHA256 != record.PayloadSHA256 {
		t.Fatalf("traffic snapshot round trip mismatch: %#v", stored)
	}

	newUID := func() string {
		t.Helper()
		value, uidErr := capability.NewUID()
		if uidErr != nil {
			t.Fatalf("create constraint fixture UID: %v", uidErr)
		}
		return value
	}
	duplicateScan := record
	duplicateScan.ID = 0
	duplicateScan.UID = newUID()
	duplicateScan.IdempotencyKey = "m13-idempotency-" + strings.ToLower(duplicateScan.UID)
	if err := db.Create(&duplicateScan).Error; err == nil {
		t.Fatal("duplicate cluster/scan identity was accepted")
	}
	duplicateIdempotency := record
	duplicateIdempotency.ID = 0
	duplicateIdempotency.UID = newUID()
	duplicateIdempotency.ScanID = "tg-" + duplicateIdempotency.UID
	if err := db.Create(&duplicateIdempotency).Error; err == nil {
		t.Fatal("duplicate cluster/idempotency identity was accepted")
	}
	invalidDigest := record
	invalidDigest.ID = 0
	invalidDigest.UID = newUID()
	invalidDigest.ScanID = "tg-" + invalidDigest.UID
	invalidDigest.IdempotencyKey = "m13-idempotency-" + strings.ToLower(invalidDigest.UID)
	invalidDigest.PayloadSHA256 = strings.Repeat("g", 64)
	if err := db.Create(&invalidDigest).Error; err == nil {
		t.Fatal("non-hex payload digest was accepted")
	}
	invalidJSON := record
	invalidJSON.ID = 0
	invalidJSON.UID = newUID()
	invalidJSON.ScanID = "tg-" + invalidJSON.UID
	invalidJSON.IdempotencyKey = "m13-idempotency-" + strings.ToLower(invalidJSON.UID)
	invalidJSON.PayloadJSON = "{"
	invalidJSONDigest := sha256.Sum256([]byte(invalidJSON.PayloadJSON))
	invalidJSON.PayloadSHA256 = hex.EncodeToString(invalidJSONDigest[:])
	if err := db.Create(&invalidJSON).Error; err == nil {
		t.Fatal("invalid JSON payload was accepted")
	}
	missingCluster := record
	missingCluster.ID = 0
	missingCluster.UID = newUID()
	missingCluster.ClusterID = clusterID + 1
	missingCluster.ScanID = "tg-" + missingCluster.UID
	missingCluster.IdempotencyKey = "m13-idempotency-" + strings.ToLower(missingCluster.UID)
	if err := db.Create(&missingCluster).Error; err == nil {
		t.Fatal("snapshot for a missing cluster was accepted")
	}
	if err := db.Exec(`DELETE FROM k8s_clusters WHERE id = ?`, clusterID).Error; err == nil {
		t.Fatal("cluster deletion bypassed M13 ON DELETE RESTRICT")
	}
	var rowCount int64
	if err := db.Model(&model.TrafficGovernanceSnapshot{}).Where("cluster_id = ?", clusterID).Count(&rowCount).Error; err != nil {
		t.Fatalf("count traffic snapshot rows: %v", err)
	}
	if rowCount != 1 {
		t.Fatalf("traffic snapshot rows=%d, want exactly one accepted insert", rowCount)
	}
}

func TestMySQLIntegrationRepositorySnapshotMembershipMigrationRecoversUnrecordedDDL(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("OPSHUB_CAPABILITY_MYSQL_DSN"))
	if dsn == "" {
		t.Skip("OPSHUB_CAPABILITY_MYSQL_DSN is not configured")
	}
	parsed, err := mysqldriver.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("parse isolated MySQL DSN: %v", err)
	}
	databaseName := strings.ToLower(strings.TrimSpace(parsed.DBName))
	if !strings.HasSuffix(databaseName, "_ci") && !strings.HasSuffix(databaseName, "_test") {
		t.Fatalf("refuse membership replay test outside an isolated *_ci/*_test database: %q", parsed.DBName)
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open isolated MySQL: %v", err)
	}
	if err := runCapabilityV2Migrations(db); err != nil {
		t.Fatalf("prepare capability-v2 migrations: %v", err)
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	newUID := func() string {
		t.Helper()
		uid, uidErr := capability.NewUID()
		if uidErr != nil {
			t.Fatalf("create fixture UID: %v", uidErr)
		}
		return uid
	}
	repositoryRecord := model.Repository{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: newUID()},
		RepositoryKey:        "m12-replay-" + strings.ToLower(newUID()),
		DisplayName:          "M12 replay fixture",
		RepositoryType:       model.RepositoryTypeHelmOCI,
		URL:                  "oci://registry.example.test/m12-replay",
		TrustPolicyJSON:      `{}`,
		Enabled:              true,
		SyncStatus:           model.RepositorySyncStatusReady,
		SyncGeneration:       1,
		CapabilityV2Timestamps: model.CapabilityV2Timestamps{
			CreatedAt: now, UpdatedAt: now,
		},
	}
	if err := db.Create(&repositoryRecord).Error; err != nil {
		t.Fatalf("create replay repository: %v", err)
	}
	artifactDigest := strings.Repeat("a", 64)
	artifactRecord := model.Artifact{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: newUID()},
		Digest:               artifactDigest,
		MediaType:            "application/vnd.cncf.helm.chart.content.v1.tar+gzip",
		Size:                 1,
		StorageRef:           "oci://registry.internal.test/m12@sha256:" + artifactDigest,
		RefCount:             1,
		CapabilityV2Timestamps: model.CapabilityV2Timestamps{
			CreatedAt: now, UpdatedAt: now,
		},
	}
	if err := db.Create(&artifactRecord).Error; err != nil {
		t.Fatalf("create replay artifact: %v", err)
	}
	packageRecord := model.Package{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: newUID()},
		PackageKey:           "m12-replay-" + strings.ToLower(newUID()),
		RepositoryID:         repositoryRecord.ID,
		SourceName:           "fixture/chart",
		DisplayName:          "M12 replay package",
		Description:          "migration replay fixture",
		Category:             "test",
		PackageKind:          model.CapabilityCatalogKindSuite,
		DeliveryType:         "helm",
		MaintainersJSON:      `[]`,
		LifecycleStatus:      model.PackageLifecycleStatusActive,
		RiskLevel:            "Low",
		CapabilityV2Timestamps: model.CapabilityV2Timestamps{
			CreatedAt: now, UpdatedAt: now,
		},
	}
	if err := db.Create(&packageRecord).Error; err != nil {
		t.Fatalf("create replay package: %v", err)
	}
	artifactID := artifactRecord.ID
	versionRecord := model.PackageVersion{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: newUID()},
		PackageID:            packageRecord.ID,
		Version:              "1.0.0",
		ArtifactID:           &artifactID,
		ArtifactRef:          artifactRecord.StorageRef,
		ArtifactDigest:       artifactDigest,
		ChartMetadataJSON:    `{}`,
		ValuesSchemaJSON:     `{}`,
		ValuesSchemaDigest:   strings.Repeat("b", 64),
		UISchemaJSON:         `{}`,
		UISchemaDigest:       strings.Repeat("c", 64),
		DependenciesJSON:     `[]`,
		ImagesJSON:           `[]`,
		CRDsJSON:             `[]`,
		SignatureStatus:      "Verified",
		SecuritySummaryJSON:  `{}`,
		Status:               model.PackageLifecycleStatusActive,
		SyncedAt:             now,
		CapabilityV2Timestamps: model.CapabilityV2Timestamps{
			CreatedAt: now, UpdatedAt: now,
		},
	}
	if err := db.Create(&versionRecord).Error; err != nil {
		t.Fatalf("create replay package version: %v", err)
	}
	indexDigest := strings.Repeat("d", 64)
	snapshotStatuses := []string{"Active", "Active", "Staging", "Failed"}
	snapshots := make([]model.RepositorySyncSnapshot, 0, len(snapshotStatuses))
	for index, status := range snapshotStatuses {
		snapshot := model.RepositorySyncSnapshot{
			CapabilityV2Identity: model.CapabilityV2Identity{UID: newUID()},
			RepositoryID:         repositoryRecord.ID,
			Generation:           uint64(index + 1),
			Status:               status,
			IndexDigest:          &indexDigest,
			CreatedAt:            now.Add(time.Duration(index) * time.Millisecond),
		}
		if status == "Active" {
			snapshot.ActivatedAt = &now
		}
		if err := db.Create(&snapshot).Error; err != nil {
			t.Fatalf("create replay snapshot %d: %v", index, err)
		}
		candidateJSON, marshalErr := json.Marshal(map[string]any{
			"candidate": map[string]any{
				"package": map[string]any{"packageKey": packageRecord.PackageKey, "sourceName": packageRecord.SourceName},
				"version": map[string]any{"version": versionRecord.Version, "artifactDigest": artifactDigest},
			},
		})
		if marshalErr != nil {
			t.Fatalf("marshal replay candidate: %v", marshalErr)
		}
		item := model.RepositorySyncItem{
			CapabilityV2Identity: model.CapabilityV2Identity{UID: newUID()},
			SnapshotID:           snapshot.ID,
			ItemKey:              "fixture@1.0.0",
			ItemType:             "packageVersion",
			CandidateJSON:        string(candidateJSON),
			ValidationStatus:     "Verified",
			CreatedAt:            now,
		}
		if err := db.Create(&item).Error; err != nil {
			t.Fatalf("create replay item %d: %v", index, err)
		}
		snapshots = append(snapshots, snapshot)
	}
	activeSnapshotID := snapshots[0].ID
	if err := db.Model(&model.Repository{}).Where("id = ?", repositoryRecord.ID).
		Updates(map[string]any{"active_sync_snapshot_id": activeSnapshotID, "sync_generation": snapshots[0].Generation}).Error; err != nil {
		t.Fatalf("select replay active snapshot: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Model(&model.Repository{}).Where("id = ?", repositoryRecord.ID).Update("active_sync_snapshot_id", nil).Error
		snapshotIDs := make([]uint64, 0, len(snapshots))
		for _, snapshot := range snapshots {
			snapshotIDs = append(snapshotIDs, snapshot.ID)
		}
		_ = db.Where("snapshot_id IN ?", snapshotIDs).Delete(&model.RepositorySnapshotVersion{}).Error
		_ = db.Where("snapshot_id IN ?", snapshotIDs).Delete(&model.RepositorySyncItem{}).Error
		_ = db.Where("id IN ?", snapshotIDs).Delete(&model.RepositorySyncSnapshot{}).Error
		_ = db.Delete(&versionRecord).Error
		_ = db.Delete(&packageRecord).Error
		_ = db.Delete(&artifactRecord).Error
		_ = db.Delete(&repositoryRecord).Error
	})

	// MySQL 8 commits CREATE TABLE/backfill independently from the migration
	// ledger row. Removing only the ledger simulates that crash window. The
	// primary-key upsert must replay without duplicating membership.
	const version = capabilityV2RepositorySnapshotMembershipMigration
	for replay := 1; replay <= 2; replay++ {
		if err := db.Exec(`DELETE FROM k8s_addon_schema_migrations WHERE version = ?`, version).Error; err != nil {
			t.Fatalf("remove isolated membership migration ledger row (replay %d): %v", replay, err)
		}
		if err := runCapabilityV2Migrations(db); err != nil {
			t.Fatalf("recover unrecorded repository membership migration (replay %d): %v", replay, err)
		}
		var membershipCount int64
		if err := db.Model(&model.RepositorySnapshotVersion{}).
			Where("snapshot_id IN ?", []uint64{snapshots[0].ID, snapshots[1].ID, snapshots[2].ID, snapshots[3].ID}).
			Count(&membershipCount).Error; err != nil {
			t.Fatalf("count replay membership (replay %d): %v", replay, err)
		}
		if membershipCount != 1 {
			t.Fatalf("membership rows after replay %d = %d, want exactly current Active snapshot only", replay, membershipCount)
		}
	}
	if err := db.Where("snapshot_id = ?", snapshots[0].ID).Delete(&model.RepositorySnapshotVersion{}).Error; err != nil {
		t.Fatalf("remove active membership for fail-closed restart check: %v", err)
	}
	if err := runCapabilityV2Migrations(db); err == nil || !strings.Contains(err.Error(), "incomplete or inconsistent snapshot membership") {
		t.Fatalf("startup with corrupt active membership error=%v, want fail-closed validation", err)
	}
	if err := db.Exec(`DELETE FROM k8s_addon_schema_migrations WHERE version = ?`, version).Error; err != nil {
		t.Fatalf("remove membership ledger for repair replay: %v", err)
	}
	if err := runCapabilityV2Migrations(db); err != nil {
		t.Fatalf("repair corrupt membership through replay: %v", err)
	}
	var repairedMembership int64
	if err := db.Model(&model.RepositorySnapshotVersion{}).Where("snapshot_id = ?", snapshots[0].ID).
		Count(&repairedMembership).Error; err != nil {
		t.Fatalf("count repaired active membership: %v", err)
	}
	if repairedMembership != 1 {
		t.Fatalf("repaired active membership rows=%d, want 1", repairedMembership)
	}

	var applied int64
	if err := db.Table((capabilityV2MigrationRecord{}).TableName()).Where("version = ?", version).Count(&applied).Error; err != nil {
		t.Fatalf("count recovered membership migration ledger row: %v", err)
	}
	var constraints int64
	if err := db.Raw(`SELECT COUNT(*) FROM information_schema.referential_constraints
		WHERE constraint_schema = DATABASE()
		  AND table_name = 'k8s_addon_repository_snapshot_versions'
		  AND constraint_name IN (
		    'fk_addon_repository_snapshot_version_snapshot',
		    'fk_addon_repository_snapshot_version_version'
		  )`).Scan(&constraints).Error; err != nil {
		t.Fatalf("count repository membership constraints: %v", err)
	}
	if applied != 1 || constraints != 2 {
		t.Fatalf("repository membership replay result ledger=%d constraints=%d, want 1/2", applied, constraints)
	}
}

func TestMySQLIntegrationProductionReadinessEvidenceMigrationRecoversUnrecordedDDL(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("OPSHUB_CAPABILITY_MYSQL_DSN"))
	if dsn == "" {
		t.Skip("OPSHUB_CAPABILITY_MYSQL_DSN is not configured")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open isolated MySQL: %v", err)
	}
	if err := runCapabilityV2Migrations(db); err != nil {
		t.Fatalf("prepare capability-v2 migrations: %v", err)
	}

	// MySQL 8 CREATE TABLE is atomic, but its commit and the migration-ledger
	// INSERT are separate. Simulate a crash in that gap: the table exists while
	// the ledger record does not. CREATE TABLE IF NOT EXISTS must replay cleanly.
	const version = "20260905_10_create_capability_v2_production_readiness_evidence"
	if err := db.Exec(`DELETE FROM k8s_addon_schema_migrations WHERE version = ?`, version).Error; err != nil {
		t.Fatalf("remove isolated migration ledger row: %v", err)
	}
	if err := runCapabilityV2Migrations(db); err != nil {
		t.Fatalf("recover unrecorded production readiness DDL: %v", err)
	}

	var applied int64
	if err := db.Table((capabilityV2MigrationRecord{}).TableName()).Where("version = ?", version).Count(&applied).Error; err != nil {
		t.Fatalf("count recovered migration ledger row: %v", err)
	}
	var indexes int64
	if err := db.Raw(`SELECT COUNT(DISTINCT index_name) FROM information_schema.statistics
		WHERE table_schema = DATABASE()
		  AND table_name = 'k8s_addon_production_readiness_evidence'
		  AND index_name IN (
			'uk_addon_production_readiness_evidence_uid',
			'uk_addon_production_readiness_scope_sequence',
			'idx_addon_production_readiness_latest',
			'idx_addon_production_readiness_expiry'
		  )`).Scan(&indexes).Error; err != nil {
		t.Fatalf("count production readiness evidence indexes: %v", err)
	}
	if applied != 1 || indexes != 4 {
		t.Fatalf("production readiness replay result ledger=%d indexes=%d, want 1/4", applied, indexes)
	}
}

func TestMySQLIntegrationCapabilityV2TelemetryHardeningRecoversPartialDDL(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("OPSHUB_CAPABILITY_MYSQL_DSN"))
	if dsn == "" {
		t.Skip("OPSHUB_CAPABILITY_MYSQL_DSN is not configured")
	}
	parsed, err := mysqldriver.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("parse isolated MySQL DSN: %v", err)
	}
	databaseName := strings.ToLower(strings.TrimSpace(parsed.DBName))
	if !strings.HasSuffix(databaseName, "_ci") && !strings.HasSuffix(databaseName, "_test") {
		t.Fatalf("refuse partial-DDL test outside an isolated *_ci/*_test database: %q", parsed.DBName)
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open isolated MySQL: %v", err)
	}
	if err := runCapabilityV2Migrations(db); err != nil {
		t.Fatalf("prepare capability-v2 migrations: %v", err)
	}

	const version = "20260905_09_harden_capability_v2_legacy_telemetry"
	if err := db.Exec(`DELETE FROM k8s_addon_schema_migrations WHERE version = ?`, version).Error; err != nil {
		t.Fatalf("remove isolated migration ledger row: %v", err)
	}
	if err := db.Exec(`ALTER TABLE k8s_addon_legacy_telemetry_recorder_state
		DROP INDEX idx_addon_legacy_telemetry_continuity,
		DROP COLUMN continuity_sealed_at,
		DROP COLUMN continuity_seal_digest,
		DROP COLUMN gap_open,
		DROP COLUMN gap_generation`).Error; err != nil {
		t.Fatalf("create isolated partial-DDL state: %v", err)
	}
	if err := runCapabilityV2Migrations(db); err != nil {
		t.Fatalf("recover partial capability-v2 migration: %v", err)
	}

	var columns int64
	if err := db.Raw(`SELECT COUNT(*) FROM information_schema.columns
		WHERE table_schema = DATABASE()
		  AND table_name = 'k8s_addon_legacy_telemetry_recorder_state'
		  AND column_name IN ('recorder_epoch','gap_generation','gap_open','continuity_seal_digest','continuity_sealed_at')`).Scan(&columns).Error; err != nil {
		t.Fatalf("count hardened recorder columns: %v", err)
	}
	var indexes int64
	if err := db.Raw(`SELECT COUNT(DISTINCT index_name) FROM information_schema.statistics
		WHERE table_schema = DATABASE()
		  AND table_name = 'k8s_addon_legacy_telemetry_recorder_state'
		  AND index_name = 'idx_addon_legacy_telemetry_continuity'`).Scan(&indexes).Error; err != nil {
		t.Fatalf("count hardened recorder index: %v", err)
	}
	if columns != 5 || indexes != 1 {
		t.Fatalf("partial replay result columns=%d indexes=%d, want 5/1", columns, indexes)
	}
}
