// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestGormCapabilityCatalogAdminCreateCommitsRepositoryAndAuditOutboxTogether(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	now := catalogAdminTestNow()
	command := capabilityCatalogRepositoryCreateCommand{
		Repository: catalogAdminRepository(now, nil),
		Outbox: model.AuditOutbox{
			CapabilityV2Identity: model.CapabilityV2Identity{UID: catalogAdminTestOutboxUID}, AggregateType: "catalog", AggregateUID: catalogAdminTestRepositoryUID,
			EventType: "RepositoryCreated", PayloadRedactedJSON: `{"repositoryKey":"internal-loki"}`, RequestID: "catalog-request-001",
			ActorID: 7, ActorName: "catalog-admin", DedupeKey: "catalog:create:test", DeliveryStatus: "Pending", AvailableAt: now,
			CapabilityV2Timestamps: model.CapabilityV2Timestamps{CreatedAt: now, UpdatedAt: now},
		},
	}
	command.Repository.ID = 0
	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO `k8s_addon_repositories`").WillReturnResult(sqlmock.NewResult(41, 1))
	mock.ExpectExec("INSERT INTO `k8s_addon_audit_outbox`").WillReturnResult(sqlmock.NewResult(42, 1))
	mock.ExpectCommit()

	created, err := (&gormCapabilityCatalogAdminStore{db: db}).CreateRepository(context.Background(), command)
	if err != nil {
		t.Fatalf("CreateRepository: %v", err)
	}
	if created.ID != 41 || created.UID != catalogAdminTestRepositoryUID {
		t.Fatalf("created=%+v", created)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestGormCapabilityCatalogAdminCreateRollsBackWhenAuditOutboxFails(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	now := catalogAdminTestNow()
	command := capabilityCatalogRepositoryCreateCommand{
		Repository: catalogAdminRepository(now, nil),
		Outbox: model.AuditOutbox{
			CapabilityV2Identity: model.CapabilityV2Identity{UID: catalogAdminTestOutboxUID}, AggregateType: "catalog", AggregateUID: catalogAdminTestRepositoryUID,
			EventType: "RepositoryCreated", PayloadRedactedJSON: `{}`, RequestID: "catalog-request-001", ActorID: 7, ActorName: "catalog-admin",
			DedupeKey: "catalog:create:test", DeliveryStatus: "Pending", AvailableAt: now,
			CapabilityV2Timestamps: model.CapabilityV2Timestamps{CreatedAt: now, UpdatedAt: now},
		},
	}
	command.Repository.ID = 0
	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO `k8s_addon_repositories`").WillReturnResult(sqlmock.NewResult(41, 1))
	mock.ExpectExec("INSERT INTO `k8s_addon_audit_outbox`").WillReturnError(gorm.ErrInvalidDB)
	mock.ExpectRollback()

	_, err = (&gormCapabilityCatalogAdminStore{db: db}).CreateRepository(context.Background(), command)
	if err == nil {
		t.Fatal("outbox failure must roll back catalog mutation")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
