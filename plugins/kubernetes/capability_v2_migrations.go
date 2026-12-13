package kubernetes

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"time"
	"unicode"

	"gorm.io/gorm"
)

//go:embed migrations/20260905_*.sql
var capabilityV2MigrationFiles embed.FS

const capabilityV2MigrationLock = "opshub:kubernetes:capability-v2-migrations"
const capabilityV2RepositorySnapshotMembershipMigration = "20260905_12_create_capability_v2_repository_snapshot_membership"

type capabilityV2MigrationRecord struct {
	Version   string    `gorm:"primaryKey;type:varchar(160)"`
	Checksum  string    `gorm:"type:char(64);not null"`
	AppliedAt time.Time `gorm:"type:datetime(3);not null"`
}

func (capabilityV2MigrationRecord) TableName() string {
	return "k8s_addon_schema_migrations"
}

// runCapabilityV2Migrations applies only the forward-only capability-v2 expand
// set. DDL is replay-safe and a MySQL advisory lock prevents concurrent plugin
// instances from racing startup. Legacy migrations are intentionally excluded.
func runCapabilityV2Migrations(db *gorm.DB) error {
	if db == nil {
		return errors.New("capability-v2 migration database is nil")
	}
	if db.Dialector.Name() != "mysql" {
		return fmt.Errorf("capability-v2 migrations require mysql, got %s", db.Dialector.Name())
	}
	entries, err := fs.Glob(capabilityV2MigrationFiles, "migrations/20260905_*.sql")
	if err != nil || len(entries) == 0 {
		return errors.New("capability-v2 migration files are unavailable")
	}
	sort.Strings(entries)

	return db.Connection(func(connection *gorm.DB) error {
		var acquired int
		if err := connection.Raw("SELECT GET_LOCK(?, ?)", capabilityV2MigrationLock, 60).Scan(&acquired).Error; err != nil {
			return fmt.Errorf("acquire capability-v2 migration lock: %w", err)
		}
		if acquired != 1 {
			return errors.New("timed out acquiring capability-v2 migration lock")
		}
		defer connection.Exec("SELECT RELEASE_LOCK(?)", capabilityV2MigrationLock)

		if err := connection.Exec(`CREATE TABLE IF NOT EXISTS k8s_addon_schema_migrations (
version VARCHAR(160) NOT NULL,
checksum CHAR(64) NOT NULL,
applied_at DATETIME(3) NOT NULL,
PRIMARY KEY (version)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`).Error; err != nil {
			return fmt.Errorf("create capability-v2 migration ledger: %w", err)
		}

		for _, filename := range entries {
			contents, readErr := capabilityV2MigrationFiles.ReadFile(filename)
			if readErr != nil {
				return fmt.Errorf("read migration %s: %w", filename, readErr)
			}
			digest := sha256.Sum256(contents)
			checksum := hex.EncodeToString(digest[:])
			version := strings.TrimSuffix(strings.TrimPrefix(filename, "migrations/"), ".sql")

			var existing capabilityV2MigrationRecord
			lookup := connection.Raw(`SELECT version, checksum, applied_at
FROM k8s_addon_schema_migrations
WHERE version = ?
LIMIT 1`, version).Scan(&existing)
			if lookup.Error != nil {
				return fmt.Errorf("read capability-v2 migration ledger: %w", lookup.Error)
			}
			if lookup.RowsAffected > 0 {
				if existing.Checksum != checksum {
					return fmt.Errorf("capability-v2 migration %s checksum changed", version)
				}
				continue
			}

			statements, splitErr := splitMySQLMigration(string(contents))
			if splitErr != nil {
				return fmt.Errorf("parse migration %s: %w", version, splitErr)
			}
			for index, statement := range statements {
				if execErr := connection.Exec(statement).Error; execErr != nil {
					return fmt.Errorf("execute migration %s statement %d: %w", version, index+1, execErr)
				}
			}
			if version == capabilityV2RepositorySnapshotMembershipMigration {
				if validateErr := validateCapabilityV2RepositorySnapshotMembership(connection); validateErr != nil {
					return fmt.Errorf("validate migration %s: %w", version, validateErr)
				}
			}
			record := capabilityV2MigrationRecord{Version: version, Checksum: checksum, AppliedAt: time.Now().UTC()}
			if createErr := connection.Exec(`INSERT INTO k8s_addon_schema_migrations
(version, checksum, applied_at) VALUES (?, ?, ?)`, record.Version, record.Checksum, record.AppliedAt).Error; createErr != nil {
				return fmt.Errorf("record migration %s: %w", version, createErr)
			}
		}
		// Recheck on every startup, including when M12 was already recorded. This
		// makes a mixed-version writer or later membership corruption fail closed
		// instead of serving a partial active catalog after restart.
		if err := validateCapabilityV2RepositorySnapshotMembership(connection); err != nil {
			return fmt.Errorf("validate active repository snapshot membership: %w", err)
		}
		return nil
	})
}

// validateCapabilityV2RepositorySnapshotMembership prevents recording M12 when
// an existing active snapshot cannot be reconstructed exactly. Returning an
// error leaves the migration ledger unset, so a corrected data set can safely
// replay the idempotent DDL/backfill rather than exposing a partial catalog.
func validateCapabilityV2RepositorySnapshotMembership(db *gorm.DB) error {
	var invalidRepositories int64
	result := db.Raw(`SELECT COUNT(*)
FROM k8s_addon_repositories AS repository_record
LEFT JOIN k8s_addon_repository_sync_snapshots AS snapshot
  ON snapshot.id = repository_record.active_sync_snapshot_id
 AND snapshot.repository_id = repository_record.id
 AND snapshot.status = 'Active'
WHERE repository_record.active_sync_snapshot_id IS NOT NULL
  AND (
    snapshot.id IS NULL
    OR (SELECT COUNT(*)
        FROM k8s_addon_repository_sync_items AS all_item
        WHERE all_item.snapshot_id = snapshot.id) = 0
    OR (SELECT COUNT(*)
        FROM k8s_addon_repository_sync_items AS all_item
        WHERE all_item.snapshot_id = snapshot.id)
       <> (SELECT COUNT(*)
           FROM k8s_addon_repository_sync_items AS verified_item
           WHERE verified_item.snapshot_id = snapshot.id
             AND verified_item.item_type = 'packageVersion'
             AND verified_item.validation_status = 'Verified')
    OR (SELECT COUNT(*)
        FROM k8s_addon_repository_sync_items AS verified_item
        WHERE verified_item.snapshot_id = snapshot.id
          AND verified_item.item_type = 'packageVersion'
          AND verified_item.validation_status = 'Verified')
       <> (SELECT COUNT(*)
           FROM k8s_addon_repository_snapshot_versions AS membership
           WHERE membership.snapshot_id = snapshot.id)
    OR EXISTS (
      SELECT 1
      FROM k8s_addon_repository_sync_items AS verified_item
      WHERE verified_item.snapshot_id = snapshot.id
        AND verified_item.item_type = 'packageVersion'
        AND verified_item.validation_status = 'Verified'
        AND NOT EXISTS (
          SELECT 1
          FROM k8s_addon_repository_snapshot_versions AS membership
          INNER JOIN k8s_addon_package_versions AS version_record
            ON version_record.id = membership.package_version_id
          INNER JOIN k8s_addon_packages AS package_record
            ON package_record.id = version_record.package_id
          WHERE membership.snapshot_id = snapshot.id
            AND package_record.repository_id = repository_record.id
            AND package_record.source_name = COALESCE(
              NULLIF(verified_item.package_source_name, ''),
              JSON_UNQUOTE(JSON_EXTRACT(verified_item.candidate_json, '$.candidate.package.sourceName'))
            )
            AND package_record.package_key = JSON_UNQUOTE(
              JSON_EXTRACT(verified_item.candidate_json, '$.candidate.package.packageKey')
            )
            AND version_record.version = COALESCE(
              NULLIF(verified_item.version, ''),
              JSON_UNQUOTE(JSON_EXTRACT(verified_item.candidate_json, '$.candidate.version.version'))
            )
            AND version_record.artifact_digest = COALESCE(
              NULLIF(verified_item.artifact_digest, ''),
              JSON_UNQUOTE(JSON_EXTRACT(verified_item.candidate_json, '$.candidate.version.artifactDigest'))
            )
        )
    )
  )`).Scan(&invalidRepositories)
	if result.Error != nil {
		return result.Error
	}
	if invalidRepositories != 0 {
		return fmt.Errorf("%d active repositories have incomplete or inconsistent snapshot membership", invalidRepositories)
	}
	return nil
}

func splitMySQLMigration(script string) ([]string, error) {
	statements := []string{}
	var current strings.Builder
	var quote rune
	escaped := false
	lineComment := false
	blockComment := false
	runes := []rune(script)
	for index := 0; index < len(runes); index++ {
		character := runes[index]
		next := rune(0)
		if index+1 < len(runes) {
			next = runes[index+1]
		}
		if lineComment {
			if character == '\n' {
				lineComment = false
				current.WriteRune(character)
			}
			continue
		}
		if blockComment {
			if character == '*' && next == '/' {
				blockComment = false
				index++
			}
			continue
		}
		if quote != 0 {
			current.WriteRune(character)
			if escaped {
				escaped = false
				continue
			}
			if character == '\\' && quote != '`' {
				escaped = true
				continue
			}
			if character == quote {
				if next == quote && quote != '`' {
					current.WriteRune(next)
					index++
					continue
				}
				quote = 0
			}
			continue
		}
		if character == '-' && next == '-' && (index+2 == len(runes) || unicode.IsSpace(runes[index+2])) {
			lineComment = true
			index++
			continue
		}
		if character == '#' {
			lineComment = true
			continue
		}
		if character == '/' && next == '*' {
			blockComment = true
			index++
			continue
		}
		if character == '\'' || character == '"' || character == '`' {
			quote = character
			current.WriteRune(character)
			continue
		}
		if character == ';' {
			if statement := strings.TrimSpace(current.String()); statement != "" {
				statements = append(statements, statement)
			}
			current.Reset()
			continue
		}
		current.WriteRune(character)
	}
	if quote != 0 || blockComment {
		return nil, errors.New("unterminated SQL quote or comment")
	}
	if statement := strings.TrimSpace(current.String()); statement != "" {
		statements = append(statements, statement)
	}
	return statements, nil
}
