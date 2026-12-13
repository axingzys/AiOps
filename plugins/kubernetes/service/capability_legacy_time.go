// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"errors"
	"time"

	"gorm.io/gorm"
)

const legacyDatabaseNowUTCSQL = `SELECT DATE_FORMAT(UTC_TIMESTAMP(3), '%Y-%m-%dT%H:%i:%s.%fZ') AS captured_at_rfc3339`

type legacyDatabaseNowUTCRow struct {
	CapturedAtRFC3339 string `gorm:"column:captured_at_rfc3339"`
}

func parseNullableLegacyRFC3339UTC(value string) (time.Time, error) {
	if value == "" {
		return time.Time{}, nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil || parsed.Location() != time.UTC {
		return time.Time{}, errors.New("legacy retirement UTC timestamp is invalid")
	}
	return parsed.UTC(), nil
}

// readLegacyDatabaseNowUTC deliberately transports the database clock as an
// RFC3339 string. Scanning UTC_TIMESTAMP directly into time.Time is unsafe when
// go-sql-driver/mysql uses loc=Local: the timezone-less DATETIME would otherwise
// be interpreted as local wall time.
func readLegacyDatabaseNowUTC(db *gorm.DB) (time.Time, error) {
	if db == nil {
		return time.Time{}, errors.New("legacy retirement database clock is unavailable")
	}
	var row legacyDatabaseNowUTCRow
	result := db.Raw(legacyDatabaseNowUTCSQL).Scan(&row)
	if result.Error != nil {
		return time.Time{}, result.Error
	}
	if result.RowsAffected != 1 || row.CapturedAtRFC3339 == "" {
		return time.Time{}, errors.New("legacy retirement database clock is incomplete")
	}
	capturedAt, err := time.Parse(time.RFC3339Nano, row.CapturedAtRFC3339)
	if err != nil || capturedAt.Location() != time.UTC {
		return time.Time{}, errors.New("legacy retirement database clock is invalid")
	}
	return capturedAt.UTC(), nil
}
