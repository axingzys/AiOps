// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"gorm.io/gorm"
)

const legacyTelemetryRecorderSingletonKey = "endpoint-hits"

// LegacyTelemetryWatermarkSnapshot is a diagnostic boundary snapshot. It is
// not accepted directly by LegacyRetirementGate; release evidence must first
// be signed by the external evidence authority and loaded from the durable
// evidence table.
type LegacyTelemetryWatermarkSnapshot struct {
	CapturedAt           time.Time `json:"capturedAt"`
	RecorderEpoch        string    `json:"recorderEpoch"`
	GapGeneration        uint64    `json:"gapGeneration"`
	GapOpen              bool      `json:"gapOpen"`
	ContinuitySealDigest string    `json:"continuitySealDigest"`
	ContinuitySealedAt   time.Time `json:"continuitySealedAt"`
	AttemptWatermark     uint64    `json:"attemptWatermark"`
	SuccessWatermark     uint64    `json:"successWatermark"`
	FailureWatermark     uint64    `json:"failureWatermark"`
	InFlight             uint64    `json:"inFlight"`
	RecorderStatus       string    `json:"recorderStatus"`
}

// CaptureLegacyTelemetryWatermark takes a consistent, read-mostly boundary
// snapshot for a release window. The row lock prevents an endpoint hit from
// advancing only part of its durable counters while the watermark is read.
// A missing state table/row is an error and therefore can never be interpreted
// as a healthy zero-call interval.
func CaptureLegacyTelemetryWatermark(ctx context.Context, db *gorm.DB) (LegacyTelemetryWatermarkSnapshot, error) {
	if db == nil {
		return LegacyTelemetryWatermarkSnapshot{}, errors.New("legacy telemetry recorder database is unavailable")
	}
	var evidence LegacyTelemetryWatermarkSnapshot
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var state struct {
			RecorderEpoch             string  `gorm:"column:recorder_epoch"`
			GapGeneration             uint64  `gorm:"column:gap_generation"`
			GapOpen                   bool    `gorm:"column:gap_open"`
			ContinuitySealDigest      *string `gorm:"column:continuity_seal_digest"`
			ContinuitySealedAtRFC3339 string  `gorm:"column:continuity_sealed_at_rfc3339"`
			AttemptWatermark          uint64  `gorm:"column:attempt_watermark"`
			SuccessWatermark          uint64  `gorm:"column:success_watermark"`
			FailureWatermark          uint64  `gorm:"column:failure_watermark"`
			InFlight                  uint64  `gorm:"column:in_flight"`
			Healthy                   bool    `gorm:"column:healthy"`
		}
		result := tx.Raw(`SELECT singleton_key, recorder_epoch, gap_generation, gap_open,
continuity_seal_digest,
DATE_FORMAT(continuity_sealed_at, '%Y-%m-%dT%H:%i:%s.%fZ') AS continuity_sealed_at_rfc3339,
attempt_watermark, success_watermark, failure_watermark, in_flight, healthy
FROM k8s_addon_legacy_telemetry_recorder_state
WHERE singleton_key = ? FOR UPDATE`, legacyTelemetryRecorderSingletonKey).Scan(&state)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("legacy telemetry recorder state is missing")
		}
		capturedAt, err := readLegacyDatabaseNowUTC(tx)
		if err != nil {
			return err
		}

		settled := state.AttemptWatermark >= state.SuccessWatermark &&
			state.AttemptWatermark-state.SuccessWatermark == state.FailureWatermark
		continuitySealedAt, err := parseNullableLegacyRFC3339UTC(state.ContinuitySealedAtRFC3339)
		if err != nil {
			return err
		}
		sealed := legacyEvidenceUID.MatchString(state.RecorderEpoch) && state.GapGeneration > 0 && !state.GapOpen &&
			state.ContinuitySealDigest != nil && sha256ReceiptPattern.MatchString(*state.ContinuitySealDigest) &&
			!continuitySealedAt.IsZero() && !continuitySealedAt.After(capturedAt)
		// A boundary capture may preserve a healthy, manually sealed epoch, or
		// make it unhealthy. It must never heal a failed/gapped recorder itself.
		healthy := state.Healthy && state.InFlight == 0 && settled && sealed
		if err := tx.Exec(`UPDATE k8s_addon_legacy_telemetry_recorder_state
SET healthy = ?, last_healthcheck_at = ?, updated_at = ?
WHERE singleton_key = ?`, healthy, capturedAt, capturedAt, legacyTelemetryRecorderSingletonKey).Error; err != nil {
			return err
		}
		status := "unhealthy"
		if healthy {
			status = "healthy"
		}
		evidence = LegacyTelemetryWatermarkSnapshot{
			CapturedAt:           capturedAt,
			RecorderEpoch:        state.RecorderEpoch,
			GapGeneration:        state.GapGeneration,
			GapOpen:              state.GapOpen,
			ContinuitySealDigest: stringValue(state.ContinuitySealDigest),
			ContinuitySealedAt:   continuitySealedAt,
			AttemptWatermark:     state.AttemptWatermark,
			SuccessWatermark:     state.SuccessWatermark,
			FailureWatermark:     state.FailureWatermark,
			InFlight:             state.InFlight,
			RecorderStatus:       status,
		}
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return LegacyTelemetryWatermarkSnapshot{}, err
	}
	return evidence, nil
}

func stringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
