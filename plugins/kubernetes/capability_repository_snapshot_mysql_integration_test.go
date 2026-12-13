//go:build mysqlintegration

package kubernetes

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	datarepository "github.com/ydcloud-dy/opshub/plugins/kubernetes/data/repository"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	k8sservice "github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

type repositorySnapshotVerifier struct {
	err error
}

func (v repositorySnapshotVerifier) Verify(
	_ context.Context,
	input k8sservice.RepositorySupplyChainInput,
) (k8sservice.RepositorySupplyChainVerification, error) {
	if v.err != nil {
		return k8sservice.RepositorySupplyChainVerification{}, v.err
	}
	digest := input.Candidate.Version.ArtifactDigest
	return k8sservice.RepositorySupplyChainVerification{
		Verified:             true,
		ObservedDigest:       digest,
		ArtifactMediaType:    "application/vnd.cncf.helm.chart.content.v1.tar+gzip",
		ArtifactSize:         2048,
		ArtifactStorageRef:   "oci://registry.internal.test/catalog@sha256:" + digest,
		VerifiedAt:           time.Now().UTC().Truncate(time.Millisecond),
		SignatureStatus:      "Verified",
		SecuritySummaryJSON:  json.RawMessage(`{"critical":0}`),
		EvidenceRedactedJSON: json.RawMessage(`{"signature":"verified"}`),
	}, nil
}

func TestMySQLIntegrationRepositorySyncActiveSnapshotControlsCatalogVisibility(t *testing.T) {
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
		t.Fatalf("refuse repository sync test outside an isolated *_ci/*_test database: %q", parsed.DBName)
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
		t.Fatalf("prepare capability-v2 migrations: %v", err)
	}

	now := time.Now().UTC().Truncate(time.Millisecond)
	repositoryUID := mustRepositorySnapshotUID(t)
	packageKey := "snapshot-" + strings.ToLower(mustRepositorySnapshotUID(t))
	repositoryRecord := model.Repository{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: repositoryUID},
		RepositoryKey:        "snapshot-" + strings.ToLower(mustRepositorySnapshotUID(t)),
		DisplayName:          "snapshot membership integration",
		RepositoryType:       model.RepositoryTypeHelmOCI,
		URL:                  "oci://registry.example.test/catalog",
		TrustPolicyJSON:      `{}`,
		Enabled:              true,
		SyncStatus:           model.RepositorySyncStatusNeverSynced,
		CapabilityV2Timestamps: model.CapabilityV2Timestamps{
			CreatedAt: now, UpdatedAt: now,
		},
	}
	if err := db.Create(&repositoryRecord).Error; err != nil {
		t.Fatalf("create repository: %v", err)
	}

	operationIDs := make([]uint64, 0, 3)
	createOperation := func() string {
		t.Helper()
		uid := mustRepositorySnapshotUID(t)
		operation := model.Operation{
			CapabilityV2Identity: model.CapabilityV2Identity{UID: uid},
			TargetType:           "repository",
			TargetUID:            repositoryUID,
			Action:               string(capability.ActionRepositorySync),
			ScopeKey:             "repository:" + repositoryUID,
			Status:               model.OperationStatusPending,
			ExecutionPhase:       "Pending",
			RequestID:            "snapshot-test-" + uid,
			IdempotencyKey:       "snapshot-test-" + uid,
			RequestHash:          strings.Repeat("f", 64),
			CommandJSONRedacted:  `{}`,
			NotBefore:            now,
			ErrorDetailsJSON:     `{}`,
			OperatorID:           1,
			OperatorName:         "snapshot-test",
			CapabilityV2Timestamps: model.CapabilityV2Timestamps{
				CreatedAt: now, UpdatedAt: now,
			},
		}
		if err := db.Create(&operation).Error; err != nil {
			t.Fatalf("create repository sync operation: %v", err)
		}
		operationIDs = append(operationIDs, operation.ID)
		return uid
	}

	store, err := k8sservice.NewGormCapabilityRepositorySyncStore(db)
	if err != nil {
		t.Fatal(err)
	}
	syncService := k8sservice.NewCapabilityRepositorySyncService(store, repositorySnapshotVerifier{})
	version1 := repositorySnapshotCandidate(packageKey, "1.0.0", "a")
	version2 := repositorySnapshotCandidate(packageKey, "2.0.0", "b")
	operationA := createOperation()
	resultA, err := syncService.Sync(t.Context(), k8sservice.RepositorySyncRequest{
		RepositoryUID: repositoryUID, SourceOperationUID: operationA,
		ExpectedGeneration: 0, IndexDigest: strings.Repeat("1", 64),
		Candidates: []k8sservice.RepositorySyncCandidate{version1, version2},
	})
	if err != nil || !resultA.Active || resultA.Generation != 1 {
		t.Fatalf("activate snapshot A: result=%#v err=%v", resultA, err)
	}

	readStore := datarepository.NewCapabilityV2ReadRepository(db)
	pkg, err := readStore.GetPackage(t.Context(), packageKey)
	if err != nil {
		t.Fatalf("read package from snapshot A: %v", err)
	}
	listQuery := capability.ListQuery{Page: 1, PageSize: 20}
	versionsA, totalA, err := readStore.ListPackageVersions(t.Context(), pkg.ID, listQuery)
	if err != nil {
		t.Fatalf("list snapshot A versions: %v", err)
	}
	if got := repositorySnapshotVersions(versionsA); totalA != 2 || strings.Join(got, ",") != "1.0.0,2.0.0" {
		t.Fatalf("snapshot A versions=%v total=%d, want v1/v2", got, totalA)
	}
	versionIDs := make(map[string]uint64, len(versionsA))
	for _, version := range versionsA {
		versionIDs[version.Version] = version.ID
	}
	version1ID := versionIDs["1.0.0"]
	version2ID := versionIDs["2.0.0"]

	operationB := createOperation()
	requestB := k8sservice.RepositorySyncRequest{
		RepositoryUID: repositoryUID, SourceOperationUID: operationB,
		ExpectedGeneration: 1, IndexDigest: strings.Repeat("2", 64),
		Candidates: []k8sservice.RepositorySyncCandidate{version2},
	}
	resultB, err := syncService.Sync(t.Context(), requestB)
	if err != nil || !resultB.Active || resultB.Generation != 2 {
		t.Fatalf("activate snapshot B: result=%#v err=%v", resultB, err)
	}
	versionsB, totalB, err := readStore.ListPackageVersions(t.Context(), pkg.ID, listQuery)
	if err != nil {
		t.Fatalf("list snapshot B versions: %v", err)
	}
	if got := repositorySnapshotVersions(versionsB); totalB != 1 || strings.Join(got, ",") != "2.0.0" {
		t.Fatalf("snapshot B versions=%v total=%d, want only v2", got, totalB)
	}
	if _, err := readStore.GetPackageVersion(t.Context(), pkg.ID, "1.0.0"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("removed v1 catalog lookup error=%v, want not found", err)
	}
	historical, err := readStore.PackageVersionsByIDs(t.Context(), []uint64{version1ID})
	if err != nil || historical[version1ID].Version != "1.0.0" {
		t.Fatalf("historical v1 lookup=%#v err=%v", historical, err)
	}

	var repositoryAfterB model.Repository
	if err := db.First(&repositoryAfterB, repositoryRecord.ID).Error; err != nil {
		t.Fatal(err)
	}
	activeB := *repositoryAfterB.ActiveSyncSnapshotID
	if err := db.Where("snapshot_id = ? AND package_version_id = ?", activeB, version2ID).
		Delete(&model.RepositorySnapshotVersion{}).Error; err != nil {
		t.Fatalf("remove expected B membership: %v", err)
	}
	if err := db.Create(&model.RepositorySnapshotVersion{
		SnapshotID: activeB, PackageVersionID: version1ID, CreatedAt: now,
	}).Error; err != nil {
		t.Fatalf("insert equal-count wrong B membership: %v", err)
	}
	if _, err := syncService.Sync(t.Context(), requestB); !errors.Is(err, k8sservice.ErrRepositorySyncIncomplete) {
		t.Fatalf("idempotent active replay with wrong membership error=%v, want incomplete", err)
	}
	if err := db.Where("snapshot_id = ?", activeB).Delete(&model.RepositorySnapshotVersion{}).Error; err != nil {
		t.Fatalf("remove corrupt B membership: %v", err)
	}
	if err := db.Create(&model.RepositorySnapshotVersion{
		SnapshotID: activeB, PackageVersionID: version2ID, CreatedAt: now,
	}).Error; err != nil {
		t.Fatalf("restore B membership: %v", err)
	}
	operationC := createOperation()
	failingService := k8sservice.NewCapabilityRepositorySyncService(store, repositorySnapshotVerifier{err: errors.New("verification failed")})
	if _, err := failingService.Sync(t.Context(), k8sservice.RepositorySyncRequest{
		RepositoryUID: repositoryUID, SourceOperationUID: operationC,
		ExpectedGeneration: 2, IndexDigest: strings.Repeat("3", 64),
		Candidates: []k8sservice.RepositorySyncCandidate{version1},
	}); !errors.Is(err, k8sservice.ErrRepositorySupplyChainRejected) {
		t.Fatalf("snapshot C verification failure=%v, want supply-chain rejection", err)
	}
	if err := db.First(&repositoryAfterB, repositoryRecord.ID).Error; err != nil {
		t.Fatal(err)
	}
	if repositoryAfterB.ActiveSyncSnapshotID == nil || *repositoryAfterB.ActiveSyncSnapshotID != activeB || repositoryAfterB.SyncGeneration != 2 {
		t.Fatalf("failed snapshot C polluted active pointer: %#v", repositoryAfterB)
	}
	versionsAfterFailure, totalAfterFailure, err := readStore.ListPackageVersions(t.Context(), pkg.ID, listQuery)
	if err != nil || totalAfterFailure != 1 || strings.Join(repositorySnapshotVersions(versionsAfterFailure), ",") != "2.0.0" {
		t.Fatalf("catalog after failed C versions=%v total=%d err=%v", repositorySnapshotVersions(versionsAfterFailure), totalAfterFailure, err)
	}

	t.Cleanup(func() {
		_ = db.Model(&model.Repository{}).Where("id = ?", repositoryRecord.ID).Update("active_sync_snapshot_id", nil).Error
		var snapshots []model.RepositorySyncSnapshot
		_ = db.Where("repository_id = ?", repositoryRecord.ID).Find(&snapshots).Error
		snapshotIDs := make([]uint64, 0, len(snapshots))
		for _, snapshot := range snapshots {
			snapshotIDs = append(snapshotIDs, snapshot.ID)
		}
		if len(snapshotIDs) > 0 {
			_ = db.Where("snapshot_id IN ?", snapshotIDs).Delete(&model.RepositorySnapshotVersion{}).Error
			_ = db.Where("snapshot_id IN ?", snapshotIDs).Delete(&model.ArtifactObservation{}).Error
			_ = db.Where("snapshot_id IN ?", snapshotIDs).Delete(&model.RepositorySyncItem{}).Error
			_ = db.Where("id IN ?", snapshotIDs).Delete(&model.RepositorySyncSnapshot{}).Error
		}
		var packages []model.Package
		_ = db.Where("repository_id = ?", repositoryRecord.ID).Find(&packages).Error
		packageIDs := make([]uint64, 0, len(packages))
		for _, packageRecord := range packages {
			packageIDs = append(packageIDs, packageRecord.ID)
		}
		var versions []model.PackageVersion
		if len(packageIDs) > 0 {
			_ = db.Where("package_id IN ?", packageIDs).Find(&versions).Error
			_ = db.Where("package_id IN ?", packageIDs).Delete(&model.PackageVersion{}).Error
			_ = db.Where("id IN ?", packageIDs).Delete(&model.Package{}).Error
		}
		artifactIDs := make([]uint64, 0, len(versions))
		for _, version := range versions {
			if version.ArtifactID != nil {
				artifactIDs = append(artifactIDs, *version.ArtifactID)
			}
		}
		if len(artifactIDs) > 0 {
			_ = db.Where("id IN ?", artifactIDs).Delete(&model.Artifact{}).Error
		}
		if len(operationIDs) > 0 {
			_ = db.Where("id IN ?", operationIDs).Delete(&model.Operation{}).Error
		}
		_ = db.Delete(&repositoryRecord).Error
	})
}

func mustRepositorySnapshotUID(t *testing.T) string {
	t.Helper()
	uid, err := capability.NewUID()
	if err != nil {
		t.Fatalf("create UID: %v", err)
	}
	return uid
}

func repositorySnapshotCandidate(packageKey, version, digestCharacter string) k8sservice.RepositorySyncCandidate {
	// Deliberately use a key order that native MySQL JSON does not promise to
	// preserve. Repository synchronization must remain replay-safe after this
	// nested metadata has made a real database round trip.
	valuesSchema := json.RawMessage(`{"type":"object","properties":{"longerName":{"z":2,"a":1},"threshold":{"default":1e3,"type":"number"},"a":{"type":"integer"}}}`)
	uiSchema := json.RawMessage(`{"ui:order":["longerName","threshold","a"],"threshold":{"ui:step":1.2300},"a":{"ui:widget":"number"}}`)
	return k8sservice.RepositorySyncCandidate{
		ItemKey: "fixture@" + version,
		Package: k8sservice.RepositorySyncPackageCandidate{
			PackageKey: packageKey, SourceName: "fixture/chart", DisplayName: "Snapshot fixture",
			Description: "active snapshot integration fixture", Category: "test",
			PackageKind: model.CapabilityCatalogKindSuite, DeliveryType: "helm",
			MaintainersJSON: json.RawMessage(`[]`), LifecycleStatus: model.PackageLifecycleStatusActive,
			RiskLevel: "Low",
		},
		Version: k8sservice.RepositorySyncVersionCandidate{
			Version: version, ArtifactRef: "oci://registry.example.test/fixture/" + version,
			ArtifactDigest:    strings.Repeat(digestCharacter, 64),
			ChartMetadataJSON: json.RawMessage(`{}`), ValuesSchemaJSON: valuesSchema,
			ValuesSchemaDigest: repositorySnapshotJSONDigest(valuesSchema), UISchemaJSON: uiSchema,
			UISchemaDigest: repositorySnapshotJSONDigest(uiSchema), DependenciesJSON: json.RawMessage(`[]`),
			ImagesJSON: json.RawMessage(`[]`), CRDsJSON: json.RawMessage(`[]`),
			Status: model.PackageLifecycleStatusActive,
		},
	}
}

func repositorySnapshotJSONDigest(raw json.RawMessage) string {
	canonical, err := capability.CanonicalizeStoredJSON(string(raw), 1<<20)
	if err != nil {
		panic(err)
	}
	digest := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(digest[:])
}

func repositorySnapshotVersions(versions []model.PackageVersion) []string {
	result := make([]string, 0, len(versions))
	for _, version := range versions {
		result = append(result, version.Version)
	}
	sort.Strings(result)
	return result
}
