-- Copyright (c) 2026 DYCloud J.
--
-- capability-v2 additive migration: bind catalog-visible package versions to
-- the complete repository snapshot that admitted them.

CREATE TABLE IF NOT EXISTS `k8s_addon_repository_snapshot_versions` (
  `snapshot_id` BIGINT UNSIGNED NOT NULL,
  `package_version_id` BIGINT UNSIGNED NOT NULL,
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`snapshot_id`, `package_version_id`),
  KEY `idx_addon_repository_snapshot_version_reverse` (`package_version_id`, `snapshot_id`),
  CONSTRAINT `fk_addon_repository_snapshot_version_snapshot`
    FOREIGN KEY (`snapshot_id`) REFERENCES `k8s_addon_repository_sync_snapshots` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT,
  CONSTRAINT `fk_addon_repository_snapshot_version_version`
    FOREIGN KEY (`package_version_id`) REFERENCES `k8s_addon_package_versions` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
  COMMENT='immutable package-version membership for repository snapshots';

-- Backfill the currently selected complete snapshot. The duplicate-key clause
-- ignores only the exact composite primary key produced by a replay; broad
-- statement-level ignore semantics must not hide data-integrity errors.
INSERT INTO `k8s_addon_repository_snapshot_versions`
  (`snapshot_id`, `package_version_id`, `created_at`)
SELECT DISTINCT
  snapshot.`id`,
  version_record.`id`,
  COALESCE(snapshot.`activated_at`, CURRENT_TIMESTAMP(3))
FROM `k8s_addon_repositories` AS repository_record
INNER JOIN `k8s_addon_repository_sync_snapshots` AS snapshot
  ON snapshot.`id` = repository_record.`active_sync_snapshot_id`
 AND snapshot.`repository_id` = repository_record.`id`
 AND snapshot.`status` = 'Active'
INNER JOIN `k8s_addon_repository_sync_items` AS sync_item
  ON sync_item.`snapshot_id` = snapshot.`id`
 AND sync_item.`item_type` = 'packageVersion'
 AND sync_item.`validation_status` = 'Verified'
INNER JOIN `k8s_addon_packages` AS package_record
  ON package_record.`repository_id` = repository_record.`id`
 AND package_record.`source_name` = COALESCE(
   NULLIF(sync_item.`package_source_name`, ''),
   JSON_UNQUOTE(JSON_EXTRACT(sync_item.`candidate_json`, '$.candidate.package.sourceName'))
 )
 AND package_record.`package_key` = JSON_UNQUOTE(
   JSON_EXTRACT(sync_item.`candidate_json`, '$.candidate.package.packageKey')
 )
INNER JOIN `k8s_addon_package_versions` AS version_record
  ON version_record.`package_id` = package_record.`id`
 AND version_record.`version` = COALESCE(
   NULLIF(sync_item.`version`, ''),
   JSON_UNQUOTE(JSON_EXTRACT(sync_item.`candidate_json`, '$.candidate.version.version'))
 )
 AND version_record.`artifact_digest` = COALESCE(
   NULLIF(sync_item.`artifact_digest`, ''),
   JSON_UNQUOTE(JSON_EXTRACT(sync_item.`candidate_json`, '$.candidate.version.artifactDigest'))
 )
ON DUPLICATE KEY UPDATE
  `package_version_id` = VALUES(`package_version_id`);
