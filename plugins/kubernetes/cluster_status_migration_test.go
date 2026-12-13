package kubernetes

import (
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestClusterStatusMigrationAddsOnlyMissingColumns(t *testing.T) {
	for _, tc := range []struct {
		name    string
		exists  []int
		failAdd bool
	}{
		{"existing columns", []int{1, 1, 1, 1}, false},
		{"legacy table", []int{0, 0, 0, 0}, false},
		{"partially migrated table", []int{0, 1, 1, 0}, false},
		{"DDL failure is returned", []int{0}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sqlDB, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer sqlDB.Close()
			db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
			if err != nil {
				t.Fatal(err)
			}
			fields := []string{"is_deleted", "node_count", "pod_count", "status_synced_at"}
			for i, exists := range tc.exists {
				mock.ExpectQuery("SELECT DATABASE\\(\\)").WillReturnRows(sqlmock.NewRows([]string{"DATABASE()"}).AddRow("opshub"))
				mock.ExpectQuery("SELECT SCHEMA_NAME from Information_schema.SCHEMATA").WithArgs("opshub%", "opshub").
					WillReturnRows(sqlmock.NewRows([]string{"SCHEMA_NAME"}).AddRow("opshub"))
				mock.ExpectQuery("SELECT count.*FROM INFORMATION_SCHEMA.columns").WithArgs("opshub", "k8s_clusters", fields[i]).
					WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(exists))
				if exists == 0 {
					q := mock.ExpectExec("ALTER TABLE `k8s_clusters` ADD `" + fields[i] + "`")
					if tc.failAdd {
						q.WillReturnError(errors.New("DDL denied"))
					} else {
						q.WillReturnResult(sqlmock.NewResult(0, 0))
					}
				}
			}
			if err := migrateClusterStatusCache(db); (err != nil) != tc.failAdd {
				t.Fatalf("migration error = %v, want error %v", err, tc.failAdd)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
