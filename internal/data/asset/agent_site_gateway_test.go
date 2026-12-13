package asset

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newMockSiteGatewayRepo(t *testing.T) (*agentSiteGatewayRepo, sqlmock.Sqlmock) {
	t.Helper()
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New() error = %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	db, err := gorm.Open(mysql.New(mysql.Config{
		Conn:                      sqlDB,
		SkipInitializeWithVersion: true,
	}), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("gorm.Open() error = %v", err)
	}
	return &agentSiteGatewayRepo{db: db}, mock
}

func gatewayLockRows(id uint, enabled bool, selfHostID *uint) *sqlmock.Rows {
	cols := []string{"id", "name", "url", "enabled", "self_host_id"}
	if selfHostID != nil {
		return sqlmock.NewRows(cols).AddRow(id, "zhxf", "https://10.42.188.92:18443", enabled, *selfHostID)
	}
	return sqlmock.NewRows(cols).AddRow(id, "zhxf", "https://10.42.188.92:18443", enabled, nil)
}

func TestDeleteGatewayGuardsAndCleanup(t *testing.T) {
	t.Run("not found", func(t *testing.T) {
		repo, mock := newMockSiteGatewayRepo(t)
		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT \* FROM ` + "`asset_agent_site_gateways`" + `.*FOR UPDATE`).
			WillReturnRows(sqlmock.NewRows([]string{"id"}))
		mock.ExpectRollback()

		if err := repo.DeleteGateway(context.Background(), 2); !errors.Is(err, assetbiz.ErrSiteGatewayNotFound) {
			t.Fatalf("got %v, want ErrSiteGatewayNotFound", err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("rejects enabled gateway", func(t *testing.T) {
		repo, mock := newMockSiteGatewayRepo(t)
		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT \* FROM ` + "`asset_agent_site_gateways`" + `.*FOR UPDATE`).
			WillReturnRows(gatewayLockRows(2, true, nil))
		mock.ExpectRollback()

		if err := repo.DeleteGateway(context.Background(), 2); !errors.Is(err, assetbiz.ErrSiteGatewayEnabled) {
			t.Fatalf("got %v, want ErrSiteGatewayEnabled", err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("rejects gateway with self host", func(t *testing.T) {
		repo, mock := newMockSiteGatewayRepo(t)
		selfHost := uint(102)
		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT \* FROM ` + "`asset_agent_site_gateways`" + `.*FOR UPDATE`).
			WillReturnRows(gatewayLockRows(2, false, &selfHost))
		mock.ExpectRollback()

		if err := repo.DeleteGateway(context.Background(), 2); !errors.Is(err, assetbiz.ErrSiteGatewayHasSelfHost) {
			t.Fatalf("got %v, want ErrSiteGatewayHasSelfHost", err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("rejects gateway with bound hosts", func(t *testing.T) {
		repo, mock := newMockSiteGatewayRepo(t)
		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT \* FROM ` + "`asset_agent_site_gateways`" + `.*FOR UPDATE`).
			WillReturnRows(gatewayLockRows(2, false, nil))
		mock.ExpectQuery(`SELECT count\(\*\) FROM ` + "`hosts`" + ` WHERE agent_site_gateway_id = \?`).
			WithArgs(2).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
		mock.ExpectRollback()

		if err := repo.DeleteGateway(context.Background(), 2); !errors.Is(err, assetbiz.ErrSiteGatewayHasHosts) {
			t.Fatalf("got %v, want ErrSiteGatewayHasHosts", err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("rejects gateway with active upgrade", func(t *testing.T) {
		repo, mock := newMockSiteGatewayRepo(t)
		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT \* FROM ` + "`asset_agent_site_gateways`" + `.*FOR UPDATE`).
			WillReturnRows(gatewayLockRows(2, false, nil))
		mock.ExpectQuery(`SELECT count\(\*\) FROM ` + "`hosts`" + ` WHERE agent_site_gateway_id = \?`).
			WithArgs(2).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
		mock.ExpectQuery(`SELECT \* FROM ` + "`asset_agent_site_gateway_upgrades`" + ` WHERE gateway_id = \?`).
			WithArgs(2, 1).
			WillReturnRows(sqlmock.NewRows([]string{"gateway_id", "id", "status", "requested_at"}).
				AddRow(2, "job-1", agentgateway.UpgradeDownloading, time.Now()))
		mock.ExpectRollback()

		if err := repo.DeleteGateway(context.Background(), 2); !errors.Is(err, assetbiz.ErrSiteGatewayUpgradeActive) {
			t.Fatalf("got %v, want ErrSiteGatewayUpgradeActive", err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("deletes disabled unbound gateway and related records", func(t *testing.T) {
		repo, mock := newMockSiteGatewayRepo(t)
		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT \* FROM ` + "`asset_agent_site_gateways`" + `.*FOR UPDATE`).
			WillReturnRows(gatewayLockRows(2, false, nil))
		mock.ExpectQuery(`SELECT count\(\*\) FROM ` + "`hosts`" + ` WHERE agent_site_gateway_id = \?`).
			WithArgs(2).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
		mock.ExpectQuery(`SELECT \* FROM ` + "`asset_agent_site_gateway_upgrades`" + ` WHERE gateway_id = \?`).
			WithArgs(2, 1).
			WillReturnRows(sqlmock.NewRows([]string{"gateway_id", "id", "status", "requested_at"}).
				AddRow(2, "job-old", agentgateway.UpgradeSucceeded, time.Now().Add(-time.Hour)))
		mock.ExpectExec(`DELETE FROM ` + "`asset_agent_site_tasks`" + ` WHERE gateway_id = \?`).
			WithArgs(2).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec(`DELETE FROM ` + "`asset_agent_site_preflights`" + ` WHERE gateway_id = \?`).
			WithArgs(2).
			WillReturnResult(sqlmock.NewResult(0, 3))
		mock.ExpectExec(`DELETE FROM ` + "`asset_agent_site_gateway_upgrades`" + ` WHERE gateway_id = \?`).
			WithArgs(2).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec(`DELETE FROM ` + "`asset_agent_site_gateway_upgrade_history`" + ` WHERE gateway_id = \?`).
			WithArgs(2).
			WillReturnResult(sqlmock.NewResult(0, 2))
		mock.ExpectExec(`DELETE FROM ` + "`asset_agent_site_gateways`" + ` WHERE id = \? AND enabled = \?`).
			WithArgs(2, false).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()

		if err := repo.DeleteGateway(context.Background(), 2); err != nil {
			t.Fatalf("DeleteGateway() unexpected error: %v", err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})
}

func TestSitePreflightRepoUpsertListAndDelete(t *testing.T) {
	repo, mock := newMockSiteGatewayRepo(t)
	now := time.Now().Truncate(time.Second)

	mock.ExpectBegin()
	mock.ExpectExec(`INSERT INTO ` + "`asset_agent_site_preflights`" + `.*ON DUPLICATE KEY UPDATE`).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	if err := repo.UpsertSitePreflight(context.Background(), &assetbiz.AgentSitePreflight{
		GatewayID: 3,
		HostID:    101,
		Kind:      assetbiz.SitePreflightKindMaintenance,
		Status:    assetbiz.SitePreflightStatusPassed,
		Message:   "ok",
		CheckedAt: now,
		UpdatedAt: now,
	}); err != nil {
		t.Fatalf("UpsertSitePreflight() error = %v", err)
	}

	mock.ExpectQuery(`SELECT \* FROM ` + "`asset_agent_site_preflights`" + ` WHERE gateway_id = \?`).
		WithArgs(3).
		WillReturnRows(sqlmock.NewRows([]string{"id", "gateway_id", "host_id", "kind", "status", "message", "checked_at", "updated_at"}).
			AddRow(1, 3, 101, "maintenance", "passed", "ok", now, now))

	rows, err := repo.ListSitePreflightsByGateway(context.Background(), 3)
	if err != nil || len(rows) != 1 || rows[0].Status != "passed" {
		t.Fatalf("ListSitePreflightsByGateway() = %+v, err = %v", rows, err)
	}

	mock.ExpectBegin()
	mock.ExpectExec(`DELETE FROM ` + "`asset_agent_site_preflights`" + ` WHERE host_id = \?`).
		WithArgs(101).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	if err := repo.DeleteSitePreflightsByHost(context.Background(), 101); err != nil {
		t.Fatalf("DeleteSitePreflightsByHost() error = %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
