package rbac

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func platformRoleTestDB(t *testing.T) (*gorm.DB, sqlmock.Sqlmock) {
	t.Helper()
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: raw, SkipInitializeWithVersion: true}), &gorm.Config{
		SkipDefaultTransaction: true,
		Logger:                 logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	return db, mock
}

func TestRoleUpdateDistinguishesAnAbsentStatusFromDisabled(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		name := "omitted"
		if explicit {
			name = "disabled"
		}
		t.Run(name, func(t *testing.T) {
			db, mock := platformRoleTestDB(t)
			repo := NewRoleRepoWithRoleMutation(db, func(ctx context.Context, userID, roleID uint, mutation func(*gorm.DB) error) error {
				if userID != 0 || roleID != 12 {
					t.Fatalf("unexpected mutation scope %d/%d", userID, roleID)
				}
				return db.WithContext(ctx).Transaction(mutation)
			})
			role := &rbacbiz.SysRole{Model: gorm.Model{ID: 12}, Name: "new name"}
			mock.ExpectBegin()
			mock.ExpectQuery("SELECT .*code.* FROM .*sys_role.* FOR UPDATE").
				WillReturnRows(sqlmock.NewRows([]string{"code"}).AddRow("operator"))
			mock.ExpectExec("UPDATE `sys_role` SET .*name.* WHERE .*").
				WillReturnResult(sqlmock.NewResult(0, 1))
			var status *int
			if explicit {
				disabled := 0
				status = &disabled
				mock.ExpectExec("UPDATE `sys_role` SET `status`=.*,\x60updated_at\x60=.* WHERE .*").
					WithArgs(0, sqlmock.AnyArg(), uint(12)).
					WillReturnResult(sqlmock.NewResult(0, 1))
			}
			mock.ExpectCommit()
			if err := repo.Update(context.Background(), role, status); err != nil {
				t.Fatal(err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRoleProjectionFailureRollsBackUserMembership(t *testing.T) {
	db, mock := platformRoleTestDB(t)
	clusterErr := errors.New("cluster binding could not be reconciled")
	repo := NewUserRepoWithRoleMutation(db, func(ctx context.Context, userID, roleID uint, mutation func(*gorm.DB) error) error {
		if userID != 7 || roleID != 0 {
			t.Fatalf("unexpected mutation scope %d/%d", userID, roleID)
		}
		return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := mutation(tx); err != nil {
				return err
			}
			return clusterErr
		})
	})
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT .* FROM .*sys_role.* FOR UPDATE").
		WillReturnRows(sqlmock.NewRows([]string{"id", "code", "status"}))
	mock.ExpectExec("DELETE FROM `sys_user_role` WHERE user_id =").
		WithArgs(uint(7)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectRollback()
	if err := repo.AssignRoles(context.Background(), 7, nil); !errors.Is(err, clusterErr) {
		t.Fatalf("assignment returned %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
