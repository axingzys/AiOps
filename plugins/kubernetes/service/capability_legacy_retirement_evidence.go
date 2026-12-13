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

// LegacyDatabaseRetirementEvidence is a transactionally consistent, read-only
// snapshot of the database gates used by PR-13. It deliberately excludes live
// Kubernetes inventory and drill attestations: the retirement gate obtains
// those only from its independently signed durable evidence bundle.
type LegacyDatabaseRetirementEvidence struct {
	CapturedAt              time.Time `json:"capturedAt"`
	LegacyAddons            uint64    `json:"legacyAddons"`
	LegacyTasks             uint64    `json:"legacyTasks"`
	MappedLegacyIDs         uint64    `json:"mappedLegacyIds"`
	UnmappedLegacyIDs       uint64    `json:"unmappedLegacyIds"`
	OpenMigrationIssues     uint64    `json:"openMigrationIssues"`
	ResolvedMigrationIssues uint64    `json:"resolvedMigrationIssues"`
	PendingOrRunningTasks   uint64    `json:"pendingOrRunningTasks"`
}

// CollectLegacyDatabaseRetirementEvidence uses one transaction and raw SQL so
// soft-deleted legacy rows remain in scope. A source ID is covered only by a
// mapping or by an explicitly Resolved/Accepted issue. Missing tables or an
// incomplete result fail closed.
func CollectLegacyDatabaseRetirementEvidence(ctx context.Context, db *gorm.DB) (LegacyDatabaseRetirementEvidence, error) {
	if db == nil {
		return LegacyDatabaseRetirementEvidence{}, errors.New("legacy retirement evidence database is unavailable")
	}
	var evidence LegacyDatabaseRetirementEvidence
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var collectErr error
		evidence, collectErr = collectLegacyDatabaseRetirementEvidenceWithDB(tx)
		if collectErr != nil {
			return collectErr
		}
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelSerializable, ReadOnly: true})
	if err != nil {
		return LegacyDatabaseRetirementEvidence{}, err
	}
	return evidence, nil
}

func collectLegacyDatabaseRetirementEvidenceWithDB(db *gorm.DB) (LegacyDatabaseRetirementEvidence, error) {
	if db == nil {
		return LegacyDatabaseRetirementEvidence{}, errors.New("legacy retirement evidence database is unavailable")
	}
	capturedAt, err := readLegacyDatabaseNowUTC(db)
	if err != nil {
		return LegacyDatabaseRetirementEvidence{}, err
	}
	return collectLegacyDatabaseRetirementEvidenceWithDBAt(db, capturedAt)
}

func collectLegacyDatabaseRetirementEvidenceWithDBAt(db *gorm.DB, capturedAt time.Time) (LegacyDatabaseRetirementEvidence, error) {
	if db == nil || capturedAt.IsZero() || capturedAt.Location() != time.UTC {
		return LegacyDatabaseRetirementEvidence{}, errors.New("legacy retirement evidence database clock is unavailable")
	}
	var evidence LegacyDatabaseRetirementEvidence
	result := db.Raw(legacyDatabaseRetirementEvidenceSQL).Scan(&evidence)
	if result.Error != nil {
		return LegacyDatabaseRetirementEvidence{}, result.Error
	}
	if result.RowsAffected != 1 {
		return LegacyDatabaseRetirementEvidence{}, errors.New("legacy retirement database evidence is incomplete")
	}
	evidence.CapturedAt = capturedAt
	return evidence, nil
}

const legacyDatabaseRetirementEvidenceSQL = `
SELECT
	  (SELECT COUNT(*) FROM k8s_cluster_addons) AS legacy_addons,
  (SELECT COUNT(*) FROM k8s_cluster_addon_tasks) AS legacy_tasks,
  (
    SELECT COUNT(*)
    FROM (
      SELECT source_table, source_pk
      FROM k8s_addon_migration_mappings
      WHERE source_table IN ('k8s_cluster_addons', 'k8s_cluster_addon_tasks')
        AND source_fragment = 'record'
      GROUP BY source_table, source_pk
    ) AS mapped
  ) AS mapped_legacy_ids,
  (
    SELECT COUNT(*)
    FROM (
      SELECT 'k8s_cluster_addons' AS source_table, CAST(id AS CHAR) AS source_pk
      FROM k8s_cluster_addons
      UNION ALL
      SELECT 'k8s_cluster_addon_tasks' AS source_table, CAST(id AS CHAR) AS source_pk
      FROM k8s_cluster_addon_tasks
    ) AS legacy
    WHERE NOT EXISTS (
      SELECT 1
      FROM k8s_addon_migration_mappings AS mapping
      WHERE CAST(mapping.source_table AS BINARY) = CAST(legacy.source_table AS BINARY)
        AND CAST(mapping.source_pk AS BINARY) = CAST(legacy.source_pk AS BINARY)
        AND mapping.source_fragment = 'record'
    )
      AND NOT EXISTS (
        SELECT 1
        FROM k8s_addon_migration_issues AS issue
        WHERE CAST(issue.source_table AS BINARY) = CAST(legacy.source_table AS BINARY)
          AND CAST(issue.source_pk AS BINARY) = CAST(legacy.source_pk AS BINARY)
          AND issue.source_fragment = 'record'
          AND issue.resolution_status IN ('Resolved', 'Accepted')
      )
  ) AS unmapped_legacy_ids,
  (
    SELECT COUNT(*)
    FROM k8s_addon_migration_issues
    WHERE COALESCE(resolution_status, '') NOT IN ('Resolved', 'Accepted')
  ) AS open_migration_issues,
  (
    SELECT COUNT(*)
    FROM k8s_addon_migration_issues
    WHERE resolution_status IN ('Resolved', 'Accepted')
  ) AS resolved_migration_issues,
  (
    SELECT COUNT(*)
    FROM k8s_cluster_addon_tasks
    WHERE LOWER(TRIM(status)) IN ('pending', 'running')
  ) AS pending_or_running_tasks
`
