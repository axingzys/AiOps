//go:build mysqlintegration

// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"database/sql"
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	gormmysql "gorm.io/driver/mysql"
	"gorm.io/gorm"
)

const legacyTelemetryRecorderTestKey = "endpoint-hits"

func TestMySQLIntegrationLegacyDatabaseClockIsUTCWithLocalDriverLocation(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("OPSHUB_CAPABILITY_MYSQL_DSN"))
	if dsn == "" {
		t.Skip("OPSHUB_CAPABILITY_MYSQL_DSN is not configured")
	}
	parsed, err := mysqldriver.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("parse MySQL DSN: %v", err)
	}
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("load Asia/Shanghai: %v", err)
	}
	parsed.ParseTime = true
	parsed.Loc = shanghai

	db, err := gorm.Open(gormmysql.Open(parsed.FormatDSN()), &gorm.Config{})
	if err != nil {
		t.Fatalf("open MySQL with loc=Asia/Shanghai: %v", err)
	}
	capturedAt, err := readLegacyDatabaseNowUTC(db)
	if err != nil {
		t.Fatalf("read UTC database clock: %v", err)
	}
	if capturedAt.Location() != time.UTC {
		t.Fatalf("database clock location = %v, want UTC", capturedAt.Location())
	}

	var databaseUnixMillis struct {
		Value uint64 `gorm:"column:value"`
	}
	if err := db.Raw(`SELECT CAST(ROUND(UNIX_TIMESTAMP(UTC_TIMESTAMP(3)) * 1000) AS UNSIGNED) AS value`).Scan(&databaseUnixMillis).Error; err != nil {
		t.Fatalf("read independent database unix clock: %v", err)
	}
	delta := math.Abs(float64(capturedAt.UnixMilli() - int64(databaseUnixMillis.Value)))
	if delta > 2_000 {
		t.Fatalf("RFC3339 database clock differs from unix clock by %.0fms; loc=Local conversion regressed", delta)
	}

	// Signed-at and continuity-seal DATETIME values have an explicit UTC storage
	// contract and are transported as RFC3339 text, never scanned through the
	// driver's loc=Local time.Time conversion.
	knownInstant := time.Date(2026, time.September, 5, 3, 4, 5, 123_000_000, time.UTC)
	var persistedUTC struct {
		Value string `gorm:"column:value"`
	}
	if err := db.Raw(`SELECT DATE_FORMAT(CAST('2026-09-05 03:04:05.123' AS DATETIME(3)), '%Y-%m-%dT%H:%i:%s.%fZ') AS value`).Scan(&persistedUTC).Error; err != nil {
		t.Fatalf("transport explicit UTC DATETIME as RFC3339: %v", err)
	}
	parsedUTC, err := parseNullableLegacyRFC3339UTC(persistedUTC.Value)
	if err != nil || !parsedUTC.Equal(knownInstant) {
		t.Fatalf("explicit UTC DATETIME = %q/%s, want %s: %v", persistedUTC.Value, parsedUTC, knownInstant, err)
	}
}

// TestMySQLIntegrationLegacyRetirementStateLockSerializesRecorderCompletion
// proves the MySQL locking property relied on by the production gate: after the
// gate takes the singleton state row FOR SHARE, a recorder completion cannot
// take that same row FOR UPDATE and publish a hit until the gate snapshot has
// committed. Ordered sqlmock tests separately pin the production query order.
func TestMySQLIntegrationLegacyRetirementStateLockSerializesRecorderCompletion(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("OPSHUB_CAPABILITY_MYSQL_DSN"))
	if dsn == "" {
		t.Skip("OPSHUB_CAPABILITY_MYSQL_DSN is not configured")
	}
	parsed, err := mysqldriver.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("parse isolated MySQL DSN: %v", err)
	}
	databaseName := strings.ToLower(strings.TrimSpace(parsed.DBName))
	if !strings.HasSuffix(databaseName, "_ci") && !strings.HasSuffix(databaseName, "_test") {
		t.Fatalf("refuse concurrency DDL outside an isolated *_ci/*_test database: %q", parsed.DBName)
	}

	db, err := gorm.Open(gormmysql.Open(parsed.FormatDSN()), &gorm.Config{})
	if err != nil {
		t.Fatalf("open isolated MySQL: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("unwrap isolated MySQL: %v", err)
	}
	sqlDB.SetMaxOpenConns(4)

	tableName := fmt.Sprintf("k8s_legacy_gate_lock_%d", time.Now().UTC().UnixNano())
	quotedTable := "`" + tableName + "`"
	if err := db.Exec("CREATE TABLE " + quotedTable + " (`singleton_key` VARCHAR(32) NOT NULL PRIMARY KEY, `completion_count` BIGINT UNSIGNED NOT NULL DEFAULT 0) ENGINE=InnoDB").Error; err != nil {
		t.Fatalf("create isolated lock table: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Exec("DROP TABLE IF EXISTS " + quotedTable).Error; err != nil {
			t.Errorf("drop isolated lock table: %v", err)
		}
	})
	if err := db.Exec("INSERT INTO "+quotedTable+" (`singleton_key`) VALUES (?)", legacyTelemetryRecorderTestKey).Error; err != nil {
		t.Fatalf("seed isolated lock table: %v", err)
	}

	gateTx := db.Begin(&sql.TxOptions{Isolation: sql.LevelSerializable})
	if gateTx.Error != nil {
		t.Fatalf("begin gate transaction: %v", gateTx.Error)
	}
	gateCommitted := false
	defer func() {
		if !gateCommitted {
			_ = gateTx.Rollback().Error
		}
	}()
	var singletonKey string
	if err := gateTx.Raw("SELECT `singleton_key` FROM "+quotedTable+" WHERE `singleton_key` = ? FOR SHARE", legacyTelemetryRecorderTestKey).Scan(&singletonKey).Error; err != nil {
		t.Fatalf("lock gate state row: %v", err)
	}
	if singletonKey != legacyTelemetryRecorderTestKey {
		t.Fatalf("locked singleton = %q", singletonKey)
	}

	writerStarted := make(chan struct{})
	writerDone := make(chan error, 1)
	go func() {
		writerDone <- db.Transaction(func(tx *gorm.DB) error {
			close(writerStarted)
			var key string
			if err := tx.Raw("SELECT `singleton_key` FROM "+quotedTable+" WHERE `singleton_key` = ? FOR UPDATE", legacyTelemetryRecorderTestKey).Scan(&key).Error; err != nil {
				return err
			}
			return tx.Exec("UPDATE "+quotedTable+" SET `completion_count` = `completion_count` + 1 WHERE `singleton_key` = ?", legacyTelemetryRecorderTestKey).Error
		})
	}()
	<-writerStarted
	select {
	case err := <-writerDone:
		t.Fatalf("recorder completion escaped the gate state lock: %v", err)
	case <-time.After(250 * time.Millisecond):
		// Expected: the recorder's FOR UPDATE waits behind the gate's FOR SHARE.
	}

	if err := gateTx.Commit().Error; err != nil {
		t.Fatalf("commit gate transaction: %v", err)
	}
	gateCommitted = true
	select {
	case err := <-writerDone:
		if err != nil {
			t.Fatalf("recorder completion after gate commit: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("recorder completion remained blocked after gate commit")
	}

	var completionCount uint64
	if err := db.Raw("SELECT `completion_count` FROM "+quotedTable+" WHERE `singleton_key` = ?", legacyTelemetryRecorderTestKey).Scan(&completionCount).Error; err != nil {
		t.Fatalf("read completion count: %v", err)
	}
	if completionCount != 1 {
		t.Fatalf("completion count = %d, want 1", completionCount)
	}
}
