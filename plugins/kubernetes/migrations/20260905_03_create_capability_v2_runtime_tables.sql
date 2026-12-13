-- Copyright (c) 2026 DYCloud J.
--
-- capability-v2 M1 expand migration: installation, integration and observation state.

CREATE TABLE IF NOT EXISTS `k8s_addon_installations` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `uid` CHAR(26) NOT NULL,
  `cluster_id` BIGINT UNSIGNED NOT NULL,
  `package_id` BIGINT UNSIGNED NOT NULL,
  `release_name` VARCHAR(253) NOT NULL,
  `namespace` VARCHAR(253) NOT NULL,
  `management_mode` VARCHAR(32) NOT NULL,
  `lifecycle_status` VARCHAR(32) NOT NULL,
  `desired_package_version_id` BIGINT UNSIGNED NULL,
  `current_revision_id` BIGINT UNSIGNED NULL,
  `next_revision_number` BIGINT UNSIGNED NOT NULL DEFAULT 1,
  `generation` BIGINT UNSIGNED NOT NULL DEFAULT 0,
  `observed_generation` BIGINT UNSIGNED NOT NULL DEFAULT 0,
  `sync_status` VARCHAR(32) NOT NULL,
  `health_status` VARCHAR(32) NOT NULL,
  `ownership_key` VARCHAR(160) NOT NULL,
  `last_reconciled_at` DATETIME(3) NULL,
  `created_by` BIGINT UNSIGNED NOT NULL,
  `updated_by` BIGINT UNSIGNED NOT NULL,
  `legacy_source_id` BIGINT UNSIGNED NULL,
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `updated_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_addon_installation_uid` (`uid`),
  UNIQUE KEY `uk_addon_helm_release_target` (`cluster_id`, `namespace`, `release_name`),
  UNIQUE KEY `uk_addon_installation_ownership_key` (`ownership_key`),
  KEY `idx_addon_installation_package` (`cluster_id`, `package_id`),
  KEY `idx_addon_installation_desired_version` (`desired_package_version_id`),
  KEY `idx_addon_installation_current_revision` (`current_revision_id`),
  KEY `idx_addon_installation_state` (`cluster_id`, `lifecycle_status`, `sync_status`),
  KEY `idx_addon_installation_legacy_source` (`legacy_source_id`),
  CONSTRAINT `fk_addon_installation_cluster`
    FOREIGN KEY (`cluster_id`) REFERENCES `k8s_clusters` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT,
  CONSTRAINT `fk_addon_installation_package`
    FOREIGN KEY (`package_id`) REFERENCES `k8s_addon_packages` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT,
  CONSTRAINT `fk_addon_installation_desired_version`
    FOREIGN KEY (`desired_package_version_id`) REFERENCES `k8s_addon_package_versions` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
  COMMENT='persistent Helm release target identities';

CREATE TABLE IF NOT EXISTS `k8s_addon_revisions` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `uid` CHAR(26) NOT NULL,
  `installation_id` BIGINT UNSIGNED NOT NULL,
  `revision_number` BIGINT UNSIGNED NOT NULL,
  `helm_revision` INT UNSIGNED NULL,
  `package_version_id` BIGINT UNSIGNED NOT NULL,
  `artifact_id` BIGINT UNSIGNED NULL,
  `artifact_digest` CHAR(64) NOT NULL,
  `effective_values_redacted_json` JSON NOT NULL,
  `secret_refs_json` JSON NOT NULL,
  `display_manifest_digest` CHAR(64) NOT NULL,
  `execution_bundle_mac` VARCHAR(255) NOT NULL,
  `mac_key_version` VARCHAR(96) NOT NULL,
  `resource_inventory_json` JSON NOT NULL,
  `source_operation_id` BIGINT UNSIGNED NOT NULL,
  `rollback_from_revision_id` BIGINT UNSIGNED NULL,
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_addon_revision_uid` (`uid`),
  UNIQUE KEY `uk_addon_installation_revision` (`installation_id`, `revision_number`),
  UNIQUE KEY `uk_addon_revision_source_operation` (`source_operation_id`),
  KEY `idx_addon_revision_package_version` (`package_version_id`),
  KEY `idx_addon_revision_artifact` (`artifact_id`),
  KEY `idx_addon_revision_digest` (`artifact_digest`),
  KEY `idx_addon_revision_rollback_source` (`rollback_from_revision_id`),
  CONSTRAINT `fk_addon_revision_installation`
    FOREIGN KEY (`installation_id`) REFERENCES `k8s_addon_installations` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT,
  CONSTRAINT `fk_addon_revision_package_version`
    FOREIGN KEY (`package_version_id`) REFERENCES `k8s_addon_package_versions` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT,
  CONSTRAINT `fk_addon_revision_artifact`
    FOREIGN KEY (`artifact_id`) REFERENCES `k8s_addon_artifacts` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT,
  CONSTRAINT `fk_addon_revision_source_operation`
    FOREIGN KEY (`source_operation_id`) REFERENCES `k8s_addon_operations` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT,
  CONSTRAINT `fk_addon_revision_rollback_source`
    FOREIGN KEY (`rollback_from_revision_id`) REFERENCES `k8s_addon_revisions` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
  COMMENT='immutable successful release revisions';

CREATE TABLE IF NOT EXISTS `k8s_integration_bindings` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `uid` CHAR(26) NOT NULL,
  `cluster_id` BIGINT UNSIGNED NOT NULL,
  `integration_key` VARCHAR(120) NOT NULL,
  `endpoint_url` VARCHAR(1000) NULL,
  `auth_secret_ref` VARCHAR(512) NULL,
  `tls_config_json` JSON NOT NULL,
  `config_json` JSON NOT NULL,
  `binding_status` VARCHAR(24) NOT NULL,
  `generation` BIGINT UNSIGNED NOT NULL DEFAULT 0,
  `observed_generation` BIGINT UNSIGNED NOT NULL DEFAULT 0,
  `health_status` VARCHAR(32) NOT NULL,
  `capabilities_json` JSON NOT NULL,
  `last_tested_at` DATETIME(3) NULL,
  `created_by` BIGINT UNSIGNED NOT NULL,
  `updated_by` BIGINT UNSIGNED NOT NULL,
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `updated_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_integration_binding_uid` (`uid`),
  UNIQUE KEY `uk_cluster_integration` (`cluster_id`, `integration_key`),
  KEY `idx_integration_binding_state` (`cluster_id`, `binding_status`, `health_status`),
  CONSTRAINT `fk_integration_binding_cluster`
    FOREIGN KEY (`cluster_id`) REFERENCES `k8s_clusters` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
  COMMENT='durable single binding identity per cluster integration';

CREATE TABLE IF NOT EXISTS `k8s_integration_test_receipts` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `uid` CHAR(26) NOT NULL,
  `cluster_id` BIGINT UNSIGNED NOT NULL,
  `integration_key` VARCHAR(120) NOT NULL,
  `operator_id` BIGINT UNSIGNED NOT NULL,
  `intent` VARCHAR(24) NOT NULL,
  `base_binding_uid` CHAR(26) NULL,
  `base_generation` BIGINT UNSIGNED NOT NULL DEFAULT 0,
  `base_etag` VARCHAR(160) NULL,
  `canonical_config_redacted` JSON NOT NULL,
  `request_hash` CHAR(64) NOT NULL,
  `idempotency_key` VARCHAR(120) NOT NULL,
  `secret_ref_version` VARCHAR(512) NULL,
  `result_json` JSON NOT NULL,
  `expires_at` DATETIME(3) NOT NULL,
  `consumed_binding_id` BIGINT UNSIGNED NULL,
  `consumed_at` DATETIME(3) NULL,
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_integration_test_receipt_uid` (`uid`),
  UNIQUE KEY `uk_integration_receipt_idempotency` (`operator_id`, `cluster_id`, `integration_key`, `idempotency_key`),
  KEY `idx_integration_test_receipt_expiry` (`expires_at`, `consumed_at`),
  KEY `idx_integration_test_receipt_binding` (`consumed_binding_id`),
  CONSTRAINT `fk_integration_test_receipt_cluster`
    FOREIGN KEY (`cluster_id`) REFERENCES `k8s_clusters` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT,
  CONSTRAINT `fk_integration_test_receipt_binding`
    FOREIGN KEY (`consumed_binding_id`) REFERENCES `k8s_integration_bindings` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
  COMMENT='short-lived, atomically consumable integration test receipts';

CREATE TABLE IF NOT EXISTS `k8s_component_observations` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `uid` CHAR(26) NOT NULL,
  `cluster_id` BIGINT UNSIGNED NOT NULL,
  `component_key` VARCHAR(160) NOT NULL,
  `source` VARCHAR(24) NOT NULL,
  `presence_status` VARCHAR(24) NOT NULL,
  `health_status` VARCHAR(32) NOT NULL,
  `version` VARCHAR(160) NULL,
  `capabilities_json` JSON NOT NULL,
  `evidence_json_redacted` JSON NOT NULL,
  `detector_key` VARCHAR(160) NOT NULL,
  `detector_version` VARCHAR(96) NOT NULL,
  `detector_generation` BIGINT UNSIGNED NOT NULL DEFAULT 0,
  `observed_at` DATETIME(3) NULL,
  `expires_at` DATETIME(3) NULL,
  `consecutive_failures` INT UNSIGNED NOT NULL DEFAULT 0,
  `next_probe_at` DATETIME(3) NOT NULL,
  `last_error_code` VARCHAR(96) NULL,
  `last_error_message` TEXT NULL,
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `updated_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_component_observation_uid` (`uid`),
  UNIQUE KEY `uk_component_observation` (`cluster_id`, `component_key`),
  KEY `idx_component_observation_probe` (`next_probe_at`, `consecutive_failures`),
  KEY `idx_component_observation_expiry` (`expires_at`),
  KEY `idx_component_observation_state` (`cluster_id`, `presence_status`, `health_status`),
  CONSTRAINT `fk_component_observation_cluster`
    FOREIGN KEY (`cluster_id`) REFERENCES `k8s_clusters` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
  COMMENT='latest CAS-protected read-only component observation';

CREATE TABLE IF NOT EXISTS `k8s_capability_conditions` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `uid` CHAR(26) NOT NULL,
  `subject_type` VARCHAR(48) NOT NULL,
  `subject_uid` CHAR(26) NOT NULL,
  `condition_type` VARCHAR(96) NOT NULL,
  `cluster_id` BIGINT UNSIGNED NULL,
  `status` VARCHAR(16) NOT NULL,
  `reason` VARCHAR(96) NOT NULL,
  `message` TEXT NOT NULL,
  `observed_generation` BIGINT UNSIGNED NOT NULL DEFAULT 0,
  `last_probe_at` DATETIME(3) NULL,
  `last_transition_at` DATETIME(3) NOT NULL,
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `updated_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_capability_condition_uid` (`uid`),
  UNIQUE KEY `uk_capability_condition` (`subject_type`, `subject_uid`, `condition_type`),
  KEY `idx_capability_condition_cluster` (`cluster_id`, `status`),
  CONSTRAINT `fk_capability_condition_cluster`
    FOREIGN KEY (`cluster_id`) REFERENCES `k8s_clusters` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
  COMMENT='current normalized conditions for capability subjects';

CREATE TABLE IF NOT EXISTS `k8s_addon_preflights` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `uid` CHAR(26) NOT NULL,
  `cluster_id` BIGINT UNSIGNED NOT NULL,
  `operator_id` BIGINT UNSIGNED NOT NULL,
  `action` VARCHAR(96) NOT NULL,
  `installation_id` BIGINT UNSIGNED NULL,
  `package_version_id` BIGINT UNSIGNED NOT NULL,
  `artifact_digest` CHAR(64) NOT NULL,
  `target_json` JSON NOT NULL,
  `request_hash` CHAR(64) NOT NULL,
  `display_manifest_digest` CHAR(64) NOT NULL,
  `execution_bundle_mac` VARCHAR(255) NOT NULL,
  `mac_key_version` VARCHAR(96) NOT NULL,
  `renderer_version` VARCHAR(160) NOT NULL,
  `render_context_hash` CHAR(64) NOT NULL,
  `resource_baseline_hash` CHAR(64) NOT NULL,
  `canonical_command_json_redacted` JSON NOT NULL,
  `effective_values_redacted_json` JSON NOT NULL,
  `secret_ref_versions_json` JSON NOT NULL,
  `base_revision_id` BIGINT UNSIGNED NULL,
  `base_generation` BIGINT UNSIGNED NOT NULL DEFAULT 0,
  `risk_set_hash` CHAR(64) NOT NULL,
  `result_json` JSON NOT NULL,
  `expires_at` DATETIME(3) NOT NULL,
  `consumed_operation_id` BIGINT UNSIGNED NULL,
  `consumed_at` DATETIME(3) NULL,
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `updated_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_addon_preflight_uid` (`uid`),
  UNIQUE KEY `uk_addon_preflight_consumed_operation` (`consumed_operation_id`),
  KEY `idx_addon_preflight_expiry` (`expires_at`, `consumed_at`),
  KEY `idx_addon_preflight_request` (`cluster_id`, `operator_id`, `request_hash`),
  KEY `idx_addon_preflight_installation` (`installation_id`),
  KEY `idx_addon_preflight_package_version` (`package_version_id`),
  KEY `idx_addon_preflight_base_revision` (`base_revision_id`),
  CONSTRAINT `fk_addon_preflight_cluster`
    FOREIGN KEY (`cluster_id`) REFERENCES `k8s_clusters` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT,
  CONSTRAINT `fk_addon_preflight_installation`
    FOREIGN KEY (`installation_id`) REFERENCES `k8s_addon_installations` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT,
  CONSTRAINT `fk_addon_preflight_package_version`
    FOREIGN KEY (`package_version_id`) REFERENCES `k8s_addon_package_versions` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT,
  CONSTRAINT `fk_addon_preflight_base_revision`
    FOREIGN KEY (`base_revision_id`) REFERENCES `k8s_addon_revisions` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT,
  CONSTRAINT `fk_addon_preflight_consumed_operation`
    FOREIGN KEY (`consumed_operation_id`) REFERENCES `k8s_addon_operations` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
  COMMENT='short-lived deterministic preflight receipts';
