-- Copyright (c) 2026 DYCloud J.
--
-- capability-v2 M1/M2 expand migration: idempotent shadow-import bookkeeping.

CREATE TABLE IF NOT EXISTS `k8s_addon_migration_mappings` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `uid` CHAR(26) NOT NULL,
  `source_table` VARCHAR(128) NOT NULL,
  `source_pk` VARCHAR(191) NOT NULL,
  `source_fragment` VARCHAR(128) NOT NULL,
  `source_checksum` CHAR(64) NOT NULL,
  `target_type` VARCHAR(64) NOT NULL,
  `target_uid` CHAR(26) NOT NULL,
  `migration_version` VARCHAR(64) NOT NULL,
  `migrated_at` DATETIME(3) NOT NULL,
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_addon_migration_mapping_uid` (`uid`),
  UNIQUE KEY `uk_addon_migration_mapping` (`source_table`, `source_pk`, `source_fragment`, `target_type`),
  KEY `idx_addon_migration_mapping_target` (`target_type`, `target_uid`),
  KEY `idx_addon_migration_mapping_version` (`migration_version`, `migrated_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
  COMMENT='one-to-many idempotent legacy-to-v2 identity mappings';

CREATE TABLE IF NOT EXISTS `k8s_addon_migration_issues` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `uid` CHAR(26) NOT NULL,
  `source_table` VARCHAR(128) NOT NULL,
  `source_pk` VARCHAR(191) NOT NULL,
  `source_fragment` VARCHAR(128) NOT NULL,
  `cluster_id` BIGINT UNSIGNED NULL,
  `reason_code` VARCHAR(96) NOT NULL,
  `evidence_json_redacted` JSON NOT NULL,
  `severity` VARCHAR(24) NOT NULL,
  `resolution_status` VARCHAR(24) NOT NULL DEFAULT 'Unresolved',
  `resolution_note` TEXT NULL,
  `resolved_by` BIGINT UNSIGNED NULL,
  `resolved_at` DATETIME(3) NULL,
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `updated_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_addon_migration_issue_uid` (`uid`),
  UNIQUE KEY `uk_addon_migration_issue` (`source_table`, `source_pk`, `source_fragment`, `reason_code`),
  KEY `idx_addon_migration_issue_resolution` (`resolution_status`, `severity`, `created_at`),
  KEY `idx_addon_migration_issue_cluster` (`cluster_id`, `resolution_status`),
  CONSTRAINT `fk_addon_migration_issue_cluster`
    FOREIGN KEY (`cluster_id`) REFERENCES `k8s_clusters` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
  COMMENT='unresolved, non-authorizing shadow migration findings';

CREATE TABLE IF NOT EXISTS `k8s_addon_migration_checkpoints` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `uid` CHAR(26) NOT NULL,
  `importer_key` VARCHAR(128) NOT NULL,
  `source_table` VARCHAR(128) NOT NULL,
  `migration_version` VARCHAR(64) NOT NULL,
  `last_source_pk` VARCHAR(191) NULL,
  `last_checksum` CHAR(64) NULL,
  `status` VARCHAR(24) NOT NULL,
  `processed_count` BIGINT UNSIGNED NOT NULL DEFAULT 0,
  `mapped_count` BIGINT UNSIGNED NOT NULL DEFAULT 0,
  `issue_count` BIGINT UNSIGNED NOT NULL DEFAULT 0,
  `report_json` JSON NOT NULL,
  `started_at` DATETIME(3) NULL,
  `finished_at` DATETIME(3) NULL,
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `updated_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_addon_migration_checkpoint_uid` (`uid`),
  UNIQUE KEY `uk_addon_migration_checkpoint` (`importer_key`, `source_table`),
  KEY `idx_addon_migration_checkpoint_status` (`status`, `updated_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
  COMMENT='resumable capability-v2 shadow import checkpoints';
