package repository

import (
	"reflect"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

func TestCapabilityV2LikePatternEscapesWildcards(t *testing.T) {
	if got, want := likePattern(` 50%_off\\today `), `%50\%\_off\\\\today%`; got != want {
		t.Fatalf("likePattern = %q, want %q", got, want)
	}
}

func TestCapabilityV2ReadHelpersDeduplicateWithoutExposingZeroIDs(t *testing.T) {
	if got, want := uniqueUint64([]uint64{0, 7, 7, 9, 0}), []uint64{7, 9}; !reflect.DeepEqual(got, want) {
		t.Fatalf("uniqueUint64 = %#v, want %#v", got, want)
	}
	if got, want := uniqueStrings([]string{"", " package-a ", "package-a", "package-b"}), []string{"package-a", "package-b"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("uniqueStrings = %#v, want %#v", got, want)
	}
}

func TestCapabilityV2PageOffsetUsesCanonicalPaging(t *testing.T) {
	if got, want := pageOffset(capability.ListQuery{Page: 3, PageSize: 20}), 40; got != want {
		t.Fatalf("pageOffset = %d, want %d", got, want)
	}
}

func TestCapabilityV2RevisionQueriesKeepInstallationAndClusterScopeInSQL(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	repository := NewCapabilityV2ReadRepository(db)

	const revisionUID = "01ARZ3NDEKTSV4RRFFQ69G5FAW"
	mock.ExpectQuery("SELECT .* FROM `k8s_addon_revisions` WHERE installation_id = \\? AND uid = \\?.*LIMIT \\?").
		WithArgs(uint64(10), revisionUID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "uid", "installation_id"}).AddRow(40, revisionUID, 10))
	row, err := repository.GetInstallationRevision(t.Context(), 10, revisionUID)
	if err != nil || row.InstallationID != 10 || row.UID != revisionUID {
		t.Fatalf("GetInstallationRevision row=%+v err=%v", row, err)
	}

	const installationUID = "01ARZ3NDEKTSV4RRFFQ69G5FAV"
	mock.ExpectQuery("SELECT .* FROM `k8s_addon_operations` WHERE .*id = \\? AND cluster_id = \\? AND target_type = \\? AND target_uid = \\?.*LIMIT \\?").
		WithArgs(uint64(60), uint64(20), "installation", installationUID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "uid", "cluster_id", "target_type", "target_uid"}).
			AddRow(60, "01ARZ3NDEKTSV4RRFFQ69G5FAY", 20, "installation", installationUID))
	operation, err := repository.GetInstallationSourceOperation(t.Context(), 20, installationUID, 60)
	if err != nil || operation.ClusterID == nil || *operation.ClusterID != 20 || operation.TargetUID != installationUID {
		t.Fatalf("GetInstallationSourceOperation row=%+v err=%v", operation, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestCapabilityV2CatalogQueriesAreBoundToActiveRepositorySnapshot(t *testing.T) {
	sqlDB, _, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}), &gorm.Config{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}

	packageSQL := db.ToSQL(func(tx *gorm.DB) *gorm.DB {
		var items []model.Package
		return activePackageCatalogQuery(tx).
			Select("DISTINCT p.*").
			Where("p.package_key = ?", "logging-loki").
			Find(&items)
	})
	versionSQL := db.ToSQL(func(tx *gorm.DB) *gorm.DB {
		var items []model.PackageVersion
		return activePackageVersionCatalogQuery(tx).
			Select("pv.*").
			Where("pv.package_id = ?", uint64(19)).
			Find(&items)
	})

	for name, generated := range map[string]string{"package": packageSQL, "version": versionSQL} {
		for _, required := range []string{
			"JOIN k8s_addon_repositories AS r",
			"JOIN k8s_addon_repository_sync_snapshots AS active_snapshot",
			"active_snapshot.id = r.active_sync_snapshot_id",
			"active_snapshot.repository_id = r.id",
			"active_snapshot.status = 'Active'",
			"JOIN k8s_addon_repository_snapshot_versions AS membership",
		} {
			if !strings.Contains(generated, required) {
				t.Errorf("%s catalog SQL is missing %q: %s", name, required, generated)
			}
		}
	}
	if !strings.Contains(packageSQL, "active_version.package_id = p.id") {
		t.Fatalf("package query does not derive membership through version package identity: %s", packageSQL)
	}
	if !strings.Contains(versionSQL, "membership.package_version_id = pv.id") {
		t.Fatalf("version query does not bind the selected version to membership: %s", versionSQL)
	}
}

func TestCapabilityV2HistoricalVersionLookupDoesNotUseActiveSnapshotFilter(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	repository := NewCapabilityV2ReadRepository(db)
	mock.ExpectQuery("SELECT \\* FROM `k8s_addon_package_versions` WHERE id IN \\(\\?\\)").
		WithArgs(uint64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "uid", "package_id", "version"}).
			AddRow(7, "01ARZ3NDEKTSV4RRFFQ69G5FAV", 4, "1.0.0"))
	versions, err := repository.PackageVersionsByIDs(t.Context(), []uint64{7})
	if err != nil {
		t.Fatal(err)
	}
	if versions[7].Version != "1.0.0" {
		t.Fatalf("historical version was not returned: %#v", versions)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
