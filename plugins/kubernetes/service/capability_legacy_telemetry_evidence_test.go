// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestCaptureLegacyTelemetryWatermarkIsConsistentAndFailClosed(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta("FROM k8s_addon_legacy_telemetry_recorder_state")).
		WithArgs(legacyTelemetryRecorderSingletonKey).
		WillReturnRows(sqlmock.NewRows([]string{
			"singleton_key", "recorder_epoch", "gap_generation", "gap_open", "continuity_seal_digest", "continuity_sealed_at_rfc3339",
			"attempt_watermark", "success_watermark", "failure_watermark", "in_flight", "healthy",
		}).AddRow(legacyTelemetryRecorderSingletonKey, testLegacyRecorderEpoch, 1, false, testSHA256Digest(21),
			"2026-09-04T00:00:00.000000Z", 14, 12, 2, 0, true))
	mock.ExpectQuery(regexp.QuoteMeta(legacyDatabaseNowUTCSQL)).
		WillReturnRows(sqlmock.NewRows([]string{"captured_at_rfc3339"}).AddRow("2026-09-05T00:00:00.000000Z"))
	mock.ExpectExec(regexp.QuoteMeta("UPDATE k8s_addon_legacy_telemetry_recorder_state")).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	watermark, err := CaptureLegacyTelemetryWatermark(context.Background(), db)
	if err != nil {
		t.Fatalf("capture watermark: %v", err)
	}
	if watermark.CapturedAt.IsZero() || watermark.RecorderStatus != "healthy" || watermark.InFlight != 0 ||
		watermark.AttemptWatermark != 14 || watermark.SuccessWatermark != 12 || watermark.FailureWatermark != 2 ||
		watermark.RecorderEpoch != testLegacyRecorderEpoch || watermark.GapGeneration != 1 || watermark.GapOpen ||
		!watermark.ContinuitySealedAt.Equal(time.Date(2026, 9, 4, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("unexpected watermark: %#v", watermark)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}

	if _, err := CaptureLegacyTelemetryWatermark(context.Background(), nil); err == nil {
		t.Fatal("nil recorder database was interpreted as a valid watermark")
	}
}

func TestCaptureLegacyTelemetryWatermarkCannotHealAnUnhealthySealedEpoch(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	capturedAt := time.Date(2026, 9, 5, 0, 0, 0, 0, time.UTC)
	sealedAt := capturedAt.Add(-time.Hour)
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta("FROM k8s_addon_legacy_telemetry_recorder_state")).
		WithArgs(legacyTelemetryRecorderSingletonKey).
		WillReturnRows(sqlmock.NewRows([]string{
			"singleton_key", "recorder_epoch", "gap_generation", "gap_open", "continuity_seal_digest", "continuity_sealed_at_rfc3339",
			"attempt_watermark", "success_watermark", "failure_watermark", "in_flight", "healthy",
		}).AddRow(legacyTelemetryRecorderSingletonKey, testLegacyRecorderEpoch, 2, false, testSHA256Digest(21), sealedAt.Format(time.RFC3339Nano), 4, 4, 0, 0, false))
	mock.ExpectQuery(regexp.QuoteMeta(legacyDatabaseNowUTCSQL)).
		WillReturnRows(sqlmock.NewRows([]string{"captured_at_rfc3339"}).AddRow("2026-09-05T00:00:00.000000Z"))
	mock.ExpectExec(regexp.QuoteMeta("UPDATE k8s_addon_legacy_telemetry_recorder_state")).
		WithArgs(false, capturedAt, capturedAt, legacyTelemetryRecorderSingletonKey).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	watermark, err := CaptureLegacyTelemetryWatermark(context.Background(), db)
	if err != nil {
		t.Fatalf("capture unhealthy watermark: %v", err)
	}
	if watermark.RecorderStatus != "unhealthy" {
		t.Fatalf("boundary capture healed unhealthy recorder: %#v", watermark)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
