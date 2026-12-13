-- Copyright (c) 2026 DYCloud J.
--
-- capability-v2 M1 expand migration: repository, package and artifact catalog.

CREATE TABLE IF NOT EXISTS `k8s_addon_repositories` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `uid` CHAR(26) NOT NULL,
  `repository_key` VARCHAR(120) NOT NULL,
  `display_name` VARCHAR(160) NOT NULL,
  `repository_type` VARCHAR(32) NOT NULL,
  `url` VARCHAR(1000) NOT NULL,
  `auth_secret_ref` VARCHAR(512) NULL,
  `ca_secret_ref` VARCHAR(512) NULL,
  `trust_policy_json` JSON NOT NULL,
  `enabled` TINYINT(1) NOT NULL DEFAULT 1,
  `sync_status` VARCHAR(32) NOT NULL DEFAULT 'NeverSynced',
  `sync_generation` BIGINT UNSIGNED NOT NULL DEFAULT 0,
  `active_sync_snapshot_id` BIGINT UNSIGNED NULL,
  `index_digest` CHAR(64) NULL,
  `last_synced_at` DATETIME(3) NULL,
  `last_error_code` VARCHAR(96) NULL,
  `last_error_message` TEXT NULL,
  `created_by` BIGINT UNSIGNED NOT NULL DEFAULT 0,
  `updated_by` BIGINT UNSIGNED NOT NULL DEFAULT 0,
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `updated_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_addon_repository_uid` (`uid`),
  UNIQUE KEY `uk_addon_repository_key` (`repository_key`),
  KEY `idx_addon_repository_enabled` (`enabled`, `sync_status`),
  KEY `idx_addon_repository_active_snapshot` (`active_sync_snapshot_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
  COMMENT='approved capability package repositories';

CREATE TABLE IF NOT EXISTS `k8s_addon_repository_sync_snapshots` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `uid` CHAR(26) NOT NULL,
  `repository_id` BIGINT UNSIGNED NOT NULL,
  `source_operation_id` BIGINT UNSIGNED NULL,
  `generation` BIGINT UNSIGNED NOT NULL,
  `status` VARCHAR(32) NOT NULL,
  `index_digest` CHAR(64) NULL,
  `failure_code` VARCHAR(96) NULL,
  `failure_message` TEXT NULL,
  `activated_at` DATETIME(3) NULL,
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_addon_repository_snapshot_uid` (`uid`),
  UNIQUE KEY `uk_addon_repository_snapshot_operation` (`source_operation_id`),
  UNIQUE KEY `uk_addon_repository_snapshot_generation` (`repository_id`, `generation`),
  KEY `idx_addon_repository_snapshot_status` (`repository_id`, `status`, `created_at`),
  CONSTRAINT `fk_addon_repository_snapshot_repository`
    FOREIGN KEY (`repository_id`) REFERENCES `k8s_addon_repositories` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT,
  CONSTRAINT `fk_addon_repository_snapshot_operation`
    FOREIGN KEY (`source_operation_id`) REFERENCES `k8s_addon_operations` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
  COMMENT='atomic repository synchronization snapshots';

CREATE TABLE IF NOT EXISTS `k8s_addon_repository_sync_items` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `uid` CHAR(26) NOT NULL,
  `snapshot_id` BIGINT UNSIGNED NOT NULL,
  `item_key` VARCHAR(255) NOT NULL,
  `item_type` VARCHAR(48) NOT NULL,
  `package_source_name` VARCHAR(255) NULL,
  `version` VARCHAR(128) NULL,
  `artifact_ref` VARCHAR(1024) NULL,
  `artifact_digest` CHAR(64) NULL,
  `candidate_json` JSON NOT NULL,
  `validation_status` VARCHAR(32) NOT NULL,
  `reason_code` VARCHAR(96) NULL,
  `reason_message` TEXT NULL,
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_addon_repository_sync_item_uid` (`uid`),
  UNIQUE KEY `uk_addon_repository_sync_item` (`snapshot_id`, `item_key`),
  KEY `idx_addon_repository_sync_item_status` (`snapshot_id`, `validation_status`),
  KEY `idx_addon_repository_sync_item_digest` (`artifact_digest`),
  CONSTRAINT `fk_addon_repository_sync_item_snapshot`
    FOREIGN KEY (`snapshot_id`) REFERENCES `k8s_addon_repository_sync_snapshots` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
  COMMENT='staging items for an all-or-nothing repository snapshot';

CREATE TABLE IF NOT EXISTS `k8s_addon_artifacts` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `uid` CHAR(26) NOT NULL,
  `digest` CHAR(64) NOT NULL,
  `media_type` VARCHAR(160) NOT NULL,
  `size` BIGINT UNSIGNED NOT NULL,
  `storage_ref` VARCHAR(1024) NOT NULL,
  `verified_at` DATETIME(3) NULL,
  `ref_count` BIGINT UNSIGNED NOT NULL DEFAULT 0,
  `retention_until` DATETIME(3) NULL,
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `updated_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_addon_artifact_uid` (`uid`),
  UNIQUE KEY `uk_addon_artifact_digest` (`digest`),
  KEY `idx_addon_artifact_retention` (`retention_until`, `ref_count`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
  COMMENT='content-addressed package artifact metadata';

CREATE TABLE IF NOT EXISTS `k8s_addon_packages` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `uid` CHAR(26) NOT NULL,
  `package_key` VARCHAR(160) NOT NULL,
  `repository_id` BIGINT UNSIGNED NOT NULL,
  `source_name` VARCHAR(255) NOT NULL,
  `display_name` VARCHAR(160) NOT NULL,
  `description` TEXT NOT NULL,
  `category` VARCHAR(80) NOT NULL,
  `package_kind` VARCHAR(32) NOT NULL,
  `delivery_type` VARCHAR(32) NOT NULL DEFAULT 'helm',
  `icon_key` VARCHAR(120) NULL,
  `homepage` VARCHAR(1000) NULL,
  `source_url` VARCHAR(1000) NULL,
  `license` VARCHAR(120) NULL,
  `maintainers_json` JSON NOT NULL,
  `lifecycle_status` VARCHAR(32) NOT NULL DEFAULT 'Active',
  `risk_level` VARCHAR(24) NOT NULL,
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `updated_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_addon_package_uid` (`uid`),
  UNIQUE KEY `uk_addon_package_key` (`package_key`),
  UNIQUE KEY `uk_addon_package_source` (`repository_id`, `source_name`),
  KEY `idx_addon_package_catalog` (`lifecycle_status`, `category`, `package_kind`),
  CONSTRAINT `fk_addon_package_repository`
    FOREIGN KEY (`repository_id`) REFERENCES `k8s_addon_repositories` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
  COMMENT='stable package identities bound to one repository source';

CREATE TABLE IF NOT EXISTS `k8s_addon_package_versions` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `uid` CHAR(26) NOT NULL,
  `package_id` BIGINT UNSIGNED NOT NULL,
  `version` VARCHAR(128) NOT NULL,
  `app_version` VARCHAR(128) NULL,
  `artifact_id` BIGINT UNSIGNED NULL,
  `artifact_ref` VARCHAR(1024) NOT NULL,
  `artifact_digest` CHAR(64) NOT NULL,
  `kube_version_constraint` VARCHAR(255) NULL,
  `chart_metadata_json` JSON NOT NULL,
  `values_schema_json` JSON NOT NULL,
  `values_schema_digest` CHAR(64) NOT NULL,
  `ui_schema_json` JSON NOT NULL,
  `ui_schema_digest` CHAR(64) NOT NULL,
  `dependencies_json` JSON NOT NULL,
  `images_json` JSON NOT NULL,
  `crds_json` JSON NOT NULL,
  `changelog` LONGTEXT NULL,
  `signature_status` VARCHAR(32) NOT NULL,
  `security_summary_json` JSON NOT NULL,
  `status` VARCHAR(32) NOT NULL DEFAULT 'Active',
  `published_at` DATETIME(3) NULL,
  `synced_at` DATETIME(3) NOT NULL,
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `updated_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_addon_package_version_uid` (`uid`),
  UNIQUE KEY `uk_addon_package_version` (`package_id`, `version`),
  KEY `idx_addon_package_digest` (`artifact_digest`),
  KEY `idx_addon_package_version_artifact` (`artifact_id`),
  KEY `idx_addon_package_version_status` (`status`, `synced_at`),
  CONSTRAINT `fk_addon_package_version_package`
    FOREIGN KEY (`package_id`) REFERENCES `k8s_addon_packages` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT,
  CONSTRAINT `fk_addon_package_version_artifact`
    FOREIGN KEY (`artifact_id`) REFERENCES `k8s_addon_artifacts` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
  COMMENT='immutable package versions and verified artifact identity';

CREATE TABLE IF NOT EXISTS `k8s_addon_artifact_observations` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `uid` CHAR(26) NOT NULL,
  `repository_id` BIGINT UNSIGNED NOT NULL,
  `package_id` BIGINT UNSIGNED NULL,
  `snapshot_id` BIGINT UNSIGNED NULL,
  `version` VARCHAR(128) NOT NULL,
  `observed_digest` CHAR(64) NOT NULL,
  `expected_digest` CHAR(64) NULL,
  `artifact_ref` VARCHAR(1024) NOT NULL,
  `observed_at` DATETIME(3) NOT NULL,
  `result` VARCHAR(32) NOT NULL,
  `reason_code` VARCHAR(96) NULL,
  `details_json` JSON NOT NULL,
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_addon_artifact_observation_uid` (`uid`),
  KEY `idx_addon_artifact_observation_identity` (`repository_id`, `package_id`, `version`, `observed_at`),
  KEY `idx_addon_artifact_observation_digest` (`observed_digest`),
  KEY `idx_addon_artifact_observation_result` (`result`, `observed_at`),
  KEY `idx_addon_artifact_observation_snapshot` (`snapshot_id`),
  CONSTRAINT `fk_addon_artifact_observation_repository`
    FOREIGN KEY (`repository_id`) REFERENCES `k8s_addon_repositories` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT,
  CONSTRAINT `fk_addon_artifact_observation_package`
    FOREIGN KEY (`package_id`) REFERENCES `k8s_addon_packages` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT,
  CONSTRAINT `fk_addon_artifact_observation_snapshot`
    FOREIGN KEY (`snapshot_id`) REFERENCES `k8s_addon_repository_sync_snapshots` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
  COMMENT='append-only evidence for accepted and conflicting artifacts';
