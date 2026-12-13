package rbac

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
)

func TestDepartmentTreeExcludesSoftDeletedUsersAndSeparatesDirectCount(t *testing.T) {
	db, mock := platformRoleTestDB(t)
	repo := NewDepartmentRepo(db)

	mock.ExpectQuery("SELECT \\* FROM `sys_department` WHERE `sys_department`\\.`deleted_at` IS NULL ORDER BY sort ASC").
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "code", "parent_id", "dept_type", "sort", "status"}).
			AddRow(1, "总公司", "hq", 0, 1, 1, 1).
			AddRow(2, "运维部", "ops", 1, 3, 1, 1))

	mock.ExpectQuery("SELECT department_id, COUNT\\(\\*\\) as count FROM `sys_user` WHERE department_id > 0 AND `sys_user`\\.`deleted_at` IS NULL GROUP BY `department_id`").
		WillReturnRows(sqlmock.NewRows([]string{"department_id", "count"}).
			AddRow(1, 4).
			AddRow(2, 6))

	tree, err := repo.GetTree(context.Background())
	if err != nil {
		t.Fatalf("GetTree returned error: %v", err)
	}
	if len(tree) != 1 {
		t.Fatalf("expected 1 root department, got %d", len(tree))
	}
	if tree[0].DirectUserCount != 4 || tree[0].UserCount != 10 {
		t.Fatalf("expected root direct=4 total=10, got direct=%d total=%d", tree[0].DirectUserCount, tree[0].UserCount)
	}
	if len(tree[0].Children) != 1 || tree[0].Children[0].DirectUserCount != 6 || tree[0].Children[0].UserCount != 6 {
		t.Fatalf("unexpected child counts: %+v", tree[0].Children)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestBatchAssignDepartmentValidatesTargetAndAllowsClearing(t *testing.T) {
	db, mock := platformRoleTestDB(t)
	repo := NewUserRepo(db).(rbacbiz.UserGovernanceRepo)

	// Assign to department 3
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT count\\(\\*\\) FROM `sys_department` WHERE id = \\? AND `sys_department`\\.`deleted_at` IS NULL").
		WithArgs(uint(3)).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectExec("UPDATE `sys_user` SET `department_id`=\\?,`updated_at`=\\? WHERE id IN \\(\\?,\\?\\) AND `sys_user`\\.`deleted_at` IS NULL").
		WithArgs(uint(3), sqlmock.AnyArg(), uint(11), uint(12)).
		WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectCommit()

	if err := repo.BatchAssignDepartment(context.Background(), []uint{11, 12}, 3); err != nil {
		t.Fatalf("BatchAssignDepartment(3) failed: %v", err)
	}

	// Clear department (0)
	mock.ExpectBegin()
	mock.ExpectExec("UPDATE `sys_user` SET `department_id`=\\?,`updated_at`=\\? WHERE id IN \\(\\?\\) AND `sys_user`\\.`deleted_at` IS NULL").
		WithArgs(uint(0), sqlmock.AnyArg(), uint(11)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	if err := repo.BatchAssignDepartment(context.Background(), []uint{11}, 0); err != nil {
		t.Fatalf("BatchAssignDepartment(0) failed: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
