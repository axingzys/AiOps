package rbac

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	"gorm.io/gorm"
)

func TestRoleRemoveUserProtectsLastPlatformAdmin(t *testing.T) {
	db, mock := platformRoleTestDB(t)
	var calledUser, calledRole uint
	repo := NewRoleRepoWithRoleMutation(db, func(ctx context.Context, userID, roleID uint, mutation func(*gorm.DB) error) error {
		calledUser, calledRole = userID, roleID
		return db.WithContext(ctx).Transaction(mutation)
	})

	mock.ExpectBegin()
	mock.ExpectQuery("SELECT `id`,`code` FROM `sys_role` WHERE `sys_role`.`id` = \\? AND `sys_role`.`deleted_at` IS NULL ORDER BY `sys_role`.`id` LIMIT \\?").
		WithArgs(uint(1), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "code"}).AddRow(1, "admin"))
	mock.ExpectQuery("SELECT `id`,`code`,`status` FROM `sys_role` WHERE code = \\? AND `sys_role`.`deleted_at` IS NULL LIMIT \\? FOR UPDATE").
		WithArgs("admin", 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "code", "status"}).AddRow(1, "admin", 1))
	mock.ExpectQuery("SELECT `account`.`id` FROM sys_user_role AS membership JOIN sys_user AS account ON account.id = membership.user_id WHERE membership.role_id = \\? AND account.status = 1 AND account.deleted_at IS NULL ORDER BY account.id LIMIT \\? FOR UPDATE").
		WithArgs(uint(1), 2).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(10))
	mock.ExpectRollback()

	err := repo.RemoveUser(context.Background(), 1, 10)
	if !errors.Is(err, rbacbiz.ErrLastPlatformAdmin) {
		t.Fatalf("expected ErrLastPlatformAdmin, got %v", err)
	}
	if calledUser != 10 || calledRole != 1 {
		t.Fatalf("unexpected role mutation scope user=%d role=%d", calledUser, calledRole)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestRoleRemoveNonAdminUserInvokesRoleMutationAndDeletesMembership(t *testing.T) {
	db, mock := platformRoleTestDB(t)
	var calledUser, calledRole uint
	repo := NewRoleRepoWithRoleMutation(db, func(ctx context.Context, userID, roleID uint, mutation func(*gorm.DB) error) error {
		calledUser, calledRole = userID, roleID
		return db.WithContext(ctx).Transaction(mutation)
	})

	mock.ExpectBegin()
	mock.ExpectQuery("SELECT `id`,`code` FROM `sys_role` WHERE `sys_role`.`id` = \\? AND `sys_role`.`deleted_at` IS NULL ORDER BY `sys_role`.`id` LIMIT \\?").
		WithArgs(uint(2), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "code"}).AddRow(2, "kaifa"))
	mock.ExpectExec("DELETE FROM `sys_user_role` WHERE role_id = \\? AND user_id = \\?").
		WithArgs(uint(2), uint(11)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	if err := repo.RemoveUser(context.Background(), 2, 11); err != nil {
		t.Fatalf("RemoveUser returned %v", err)
	}
	if calledUser != 11 || calledRole != 2 {
		t.Fatalf("unexpected role mutation scope user=%d role=%d", calledUser, calledRole)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestRoleAssignUsersSkipsExistingMembersAndSyncsRoleScope(t *testing.T) {
	db, mock := platformRoleTestDB(t)
	var calledUser, calledRole uint
	repo := NewRoleRepoWithRoleMutation(db, func(ctx context.Context, userID, roleID uint, mutation func(*gorm.DB) error) error {
		calledUser, calledRole = userID, roleID
		return db.WithContext(ctx).Transaction(mutation)
	})

	mock.ExpectBegin()
	mock.ExpectQuery("SELECT `id` FROM `sys_role` WHERE `sys_role`.`id` = \\? AND `sys_role`.`deleted_at` IS NULL ORDER BY `sys_role`.`id` LIMIT \\?").
		WithArgs(uint(2), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(2))
	mock.ExpectQuery("SELECT `id` FROM `sys_user` WHERE id IN \\(\\?,\\?\\) AND `sys_user`.`deleted_at` IS NULL").
		WithArgs(uint(10), uint(11)).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(10).AddRow(11))
	mock.ExpectQuery("SELECT `user_id` FROM `sys_user_role` WHERE role_id = \\? AND user_id IN \\(\\?,\\?\\)").
		WithArgs(uint(2), uint(10), uint(11)).
		WillReturnRows(sqlmock.NewRows([]string{"user_id"}).AddRow(10))
	mock.ExpectExec("INSERT INTO `sys_user_role` .* VALUES \\(\\?,\\?\\)").
		WithArgs(uint(11), uint(2)).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	if err := repo.AssignUsers(context.Background(), 2, []uint{10, 11, 11}); err != nil {
		t.Fatalf("AssignUsers returned %v", err)
	}
	if calledUser != 0 || calledRole != 2 {
		t.Fatalf("unexpected role mutation scope user=%d role=%d", calledUser, calledRole)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
