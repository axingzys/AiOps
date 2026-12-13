package plugin

import (
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestInheritSiblingMonitorMenuGrants(t *testing.T) {
	sqlDB, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherRegexp))
	if err != nil {
		t.Fatalf("sqlmock.New() error = %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	db, err := gorm.Open(mysql.New(mysql.Config{
		Conn:                      sqlDB,
		SkipInitializeWithVersion: true,
	}), &gorm.Config{
		SkipDefaultTransaction: true,
		Logger:                 logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("gorm.Open() error = %v", err)
	}

	mock.ExpectQuery("SELECT `id` FROM `sys_menu` WHERE parent_id = \\? AND id <> \\? AND deleted_at IS NULL").
		WithArgs(20, 99).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(21).AddRow(22))

	mock.ExpectQuery("SELECT DISTINCT `?role_id`? FROM `sys_role_menu` WHERE menu_id IN \\(\\?,\\?\\)").
		WithArgs(21, 22).
		WillReturnRows(sqlmock.NewRows([]string{"role_id"}).AddRow(2).AddRow(5))

	mock.ExpectExec("INSERT INTO `sys_role_menu`").
		WithArgs(99, 2, 99, 5).
		WillReturnResult(sqlmock.NewResult(0, 2))

	mock.ExpectQuery("SELECT count\\(\\*\\) FROM information_schema.tables").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))

	if err := inheritSiblingMonitorMenuGrants(db, 99, 20); err != nil {
		t.Fatalf("inheritSiblingMonitorMenuGrants() error = %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations: %v", err)
	}
}
