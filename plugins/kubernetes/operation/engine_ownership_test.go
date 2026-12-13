// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package operation

import (
	"context"
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const ownershipTestScope = "installation:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestLegacyMutationFenceRejectsNewOwnerWithStableCondition(t *testing.T) {
	db, mock := newOwnershipSQLMock(t)
	coordinator, err := NewEngineOwnershipCoordinator(db)
	if err != nil {
		t.Fatal(err)
	}
	mock.ExpectQuery("SELECT ownership\\.scope_key, ownership\\.owner, ownership\\.ownership_epoch").
		WithArgs(uint64(20), "opshub-logging").
		WillReturnRows(sqlmock.NewRows([]string{"scope_key", "owner", "ownership_epoch"}).
			AddRow(ownershipTestScope, model.EngineOwnerNew, 8))

	_, err = coordinator.CaptureLegacyMutationFence(context.Background(), 20, "opshub-logging")
	if !errors.Is(err, ErrInstallationManagedByNewEngine) {
		t.Fatalf("CaptureLegacyMutationFence error = %v", err)
	}
	assertOwnershipExpectations(t, mock)
}

func TestLegacyMutationFenceRequiresExactEpochAtEveryBoundary(t *testing.T) {
	db, mock := newOwnershipSQLMock(t)
	coordinator, err := NewEngineOwnershipCoordinator(db)
	if err != nil {
		t.Fatal(err)
	}
	mock.ExpectQuery("SELECT ownership\\.scope_key, ownership\\.owner, ownership\\.ownership_epoch").
		WithArgs(uint64(20), "opshub-logging").
		WillReturnRows(sqlmock.NewRows([]string{"scope_key", "owner", "ownership_epoch"}).
			AddRow(ownershipTestScope, model.EngineOwnerLegacy, 7))
	fence, err := coordinator.CaptureLegacyMutationFence(context.Background(), 20, "opshub-logging")
	if err != nil {
		t.Fatal(err)
	}
	if fence.ScopeKey != ownershipTestScope || fence.OwnershipEpoch != 7 {
		t.Fatalf("fence = %#v", fence)
	}

	mock.ExpectQuery(regexp.QuoteMeta("SELECT * FROM `k8s_addon_engine_ownership` WHERE scope_key = ? LIMIT ?")).
		WithArgs(ownershipTestScope, 1).
		WillReturnRows(sqlmock.NewRows([]string{"scope_key", "owner", "ownership_epoch", "updated_at", "updated_by"}).
			AddRow(ownershipTestScope, model.EngineOwnerLegacy, 8, time.Now(), 42))
	if err := coordinator.VerifyLegacyMutationFence(context.Background(), fence); !errors.Is(err, ErrEngineOwnershipFenceLost) {
		t.Fatalf("VerifyLegacyMutationFence error = %v", err)
	}
	assertOwnershipExpectations(t, mock)
}

func TestTransitionLegacyToNewIsMonotonicAndDrainsBothEngines(t *testing.T) {
	db, mock := newOwnershipSQLMock(t)
	now := time.Date(2026, 9, 5, 11, 12, 13, 456000000, time.UTC)
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT \\* FROM `k8s_addon_engine_ownership`.*FOR UPDATE").
		WithArgs(ownershipTestScope, 1).
		WillReturnRows(sqlmock.NewRows([]string{"scope_key", "owner", "ownership_epoch", "updated_at", "updated_by"}).
			AddRow(ownershipTestScope, model.EngineOwnerLegacy, 7, now.Add(-time.Hour), 11))
	mock.ExpectQuery("SELECT COUNT\\(\\*\\).*FROM k8s_addon_installations").
		WithArgs(ownershipTestScope, uint64(20), "opshub-logging", model.InstallationManagementModeLegacyManaged, model.InstallationManagementModeDetached).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT count(*) FROM `k8s_cluster_addon_tasks` WHERE cluster_id = ? AND addon_key = ? AND LOWER(status) IN (?,?) AND deleted_at IS NULL")).
		WithArgs(uint64(20), "logging", "pending", "running").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT count(*) FROM `k8s_addon_operations` WHERE scope_key = ? AND status IN (?,?)")).
		WithArgs(ownershipTestScope, model.OperationStatusPending, model.OperationStatusRunning).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT NOW(3)")).
		WillReturnRows(sqlmock.NewRows([]string{"now"}).AddRow(now))
	mock.ExpectExec("UPDATE `k8s_addon_engine_ownership` SET .* WHERE scope_key = \\? AND owner = \\? AND ownership_epoch = \\?").
		WithArgs(model.EngineOwnerNew, uint64(8), now, uint64(42), ownershipTestScope, model.EngineOwnerLegacy, uint64(7)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	var ownership model.EngineOwnership
	err := db.Transaction(func(tx *gorm.DB) error {
		var transitionErr error
		ownership, transitionErr = TransitionLegacyToNew(context.Background(), tx, LegacyToNewOwnershipTransition{
			ScopeKey: ownershipTestScope, ClusterID: 20, PackageKey: "opshub-logging", LegacyAddonKey: "logging", ExpectedEpoch: 7, ActorID: 42,
		})
		return transitionErr
	})
	if err != nil {
		t.Fatal(err)
	}
	if ownership.Owner != model.EngineOwnerNew || ownership.OwnershipEpoch != 8 || ownership.UpdatedBy != 42 || !ownership.UpdatedAt.Equal(now) {
		t.Fatalf("ownership = %#v", ownership)
	}
	assertOwnershipExpectations(t, mock)
}

func TestTransitionLegacyToNewRejectsActiveLegacyTaskWithoutChangingOwner(t *testing.T) {
	db, mock := newOwnershipSQLMock(t)
	now := time.Now().UTC()
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT \\* FROM `k8s_addon_engine_ownership`.*FOR UPDATE").
		WithArgs(ownershipTestScope, 1).
		WillReturnRows(sqlmock.NewRows([]string{"scope_key", "owner", "ownership_epoch", "updated_at", "updated_by"}).
			AddRow(ownershipTestScope, model.EngineOwnerLegacy, 3, now, 11))
	mock.ExpectQuery("SELECT COUNT\\(\\*\\).*FROM k8s_addon_installations").
		WithArgs(ownershipTestScope, uint64(20), "opshub-logging", model.InstallationManagementModeLegacyManaged, model.InstallationManagementModeDetached).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT count(*) FROM `k8s_cluster_addon_tasks` WHERE cluster_id = ? AND addon_key = ? AND LOWER(status) IN (?,?) AND deleted_at IS NULL")).
		WithArgs(uint64(20), "logging", "pending", "running").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT count(*) FROM `k8s_addon_operations` WHERE scope_key = ? AND status IN (?,?)")).
		WithArgs(ownershipTestScope, model.OperationStatusPending, model.OperationStatusRunning).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	mock.ExpectRollback()

	err := db.Transaction(func(tx *gorm.DB) error {
		_, transitionErr := TransitionLegacyToNew(context.Background(), tx, LegacyToNewOwnershipTransition{
			ScopeKey: ownershipTestScope, ClusterID: 20, PackageKey: "opshub-logging", LegacyAddonKey: "logging", ExpectedEpoch: 3, ActorID: 42,
		})
		return transitionErr
	})
	if !errors.Is(err, ErrEngineOwnershipMigrationBusy) {
		t.Fatalf("TransitionLegacyToNew error = %v", err)
	}
	assertOwnershipExpectations(t, mock)
}

func TestTransitionLegacyToNewRejectsAlreadyNewAndLateEpoch(t *testing.T) {
	for _, testCase := range []struct {
		name          string
		owner         model.EngineOwner
		currentEpoch  uint64
		expectedEpoch uint64
		want          error
	}{
		{name: "already new", owner: model.EngineOwnerNew, currentEpoch: 8, expectedEpoch: 7, want: ErrInstallationManagedByNewEngine},
		{name: "late legacy epoch", owner: model.EngineOwnerLegacy, currentEpoch: 8, expectedEpoch: 7, want: ErrEngineOwnershipFenceLost},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			db, mock := newOwnershipSQLMock(t)
			mock.ExpectBegin()
			mock.ExpectQuery("SELECT \\* FROM `k8s_addon_engine_ownership`.*FOR UPDATE").
				WithArgs(ownershipTestScope, 1).
				WillReturnRows(sqlmock.NewRows([]string{"scope_key", "owner", "ownership_epoch", "updated_at", "updated_by"}).
					AddRow(ownershipTestScope, testCase.owner, testCase.currentEpoch, time.Now(), 11))
			mock.ExpectRollback()
			err := db.Transaction(func(tx *gorm.DB) error {
				_, transitionErr := TransitionLegacyToNew(context.Background(), tx, LegacyToNewOwnershipTransition{
					ScopeKey: ownershipTestScope, ClusterID: 20, PackageKey: "opshub-logging", LegacyAddonKey: "logging", ExpectedEpoch: testCase.expectedEpoch, ActorID: 42,
				})
				return transitionErr
			})
			if !errors.Is(err, testCase.want) {
				t.Fatalf("TransitionLegacyToNew error = %v, want %v", err, testCase.want)
			}
			assertOwnershipExpectations(t, mock)
		})
	}
}

func TestTransitionLegacyToNewRejectsAutocommitDB(t *testing.T) {
	db, mock := newOwnershipSQLMock(t)
	_, err := TransitionLegacyToNew(context.Background(), db, LegacyToNewOwnershipTransition{
		ScopeKey: ownershipTestScope, ClusterID: 20, PackageKey: "opshub-logging", LegacyAddonKey: "logging", ExpectedEpoch: 7, ActorID: 42,
	})
	if !errors.Is(err, ErrEngineOwnershipInvalid) {
		t.Fatalf("TransitionLegacyToNew error = %v", err)
	}
	assertOwnershipExpectations(t, mock)
}

func newOwnershipSQLMock(t *testing.T) (*gorm.DB, sqlmock.Sqlmock) {
	t.Helper()
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	return db, mock
}

func assertOwnershipExpectations(t *testing.T, mock sqlmock.Sqlmock) {
	t.Helper()
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
