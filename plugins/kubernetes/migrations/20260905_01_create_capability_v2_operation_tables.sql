-- Copyright (c) 2026 DYCloud J.
--
-- capability-v2 M1 expand migration: durable operation coordination and audit.
-- Forward-only and additive: legacy add-on tables remain untouched.

CREATE TABLE IF NOT EXISTS `k8s_addon_operations` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `uid` CHAR(26) NOT NULL,
  `target_type` VARCHAR(48) NOT NULL,
  `target_uid` CHAR(26) NOT NULL,
  `cluster_id` BIGINT UNSIGNED NULL,
  `action` VARCHAR(96) NOT NULL,
  `scope_key` VARCHAR(512) NOT NULL,
  `status` VARCHAR(32) NOT NULL DEFAULT 'Pending',
  `execution_phase` VARCHAR(64) NOT NULL DEFAULT 'Pending',
  `request_id` VARCHAR(120) NOT NULL,
  `trace_id` VARCHAR(120) NULL,
  `idempotency_key` VARCHAR(120) NOT NULL,
  `request_hash` CHAR(64) NOT NULL,
  `command_json_redacted` JSON NOT NULL,
  `desired_generation` BIGINT UNSIGNED NOT NULL DEFAULT 0,
  `ownership_epoch` BIGINT UNSIGNED NOT NULL DEFAULT 0,
  `current_step` VARCHAR(96) NULL,
  `completed_steps` INT UNSIGNED NOT NULL DEFAULT 0,
  `total_steps` INT UNSIGNED NOT NULL DEFAULT 0,
  `attempt` INT UNSIGNED NOT NULL DEFAULT 0,
  `max_attempts` INT UNSIGNED NOT NULL DEFAULT 3,
  `not_before` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `lease_owner` VARCHAR(160) NULL,
  `lease_token` CHAR(36) NULL,
  `lease_expires_at` DATETIME(3) NULL,
  `heartbeat_at` DATETIME(3) NULL,
  `cancel_requested_at` DATETIME(3) NULL,
  `error_code` VARCHAR(96) NULL,
  `error_message` TEXT NULL,
  `error_details_json` JSON NOT NULL,
  `operator_id` BIGINT UNSIGNED NOT NULL,
  `operator_name` VARCHAR(160) NOT NULL,
  `executor_credential_version` VARCHAR(160) NULL,
  `legacy_task_id` BIGINT UNSIGNED NULL,
  `started_at` DATETIME(3) NULL,
  `finished_at` DATETIME(3) NULL,
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `updated_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_addon_operation_uid` (`uid`),
  UNIQUE KEY `uk_addon_operation_idempotency` (`operator_id`, `scope_key`, `idempotency_key`),
  KEY `idx_addon_operation_claim` (`status`, `not_before`, `created_at`, `id`),
  KEY `idx_addon_operation_target` (`target_type`, `target_uid`, `created_at`),
  KEY `idx_addon_operation_cluster` (`cluster_id`, `created_at`),
  KEY `idx_addon_operation_action` (`action`, `created_at`),
  KEY `idx_addon_operation_request` (`request_id`),
  KEY `idx_addon_operation_lease` (`lease_expires_at`),
  KEY `idx_addon_operation_legacy_task` (`legacy_task_id`),
  CONSTRAINT `fk_addon_operation_cluster`
    FOREIGN KEY (`cluster_id`) REFERENCES `k8s_clusters` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
  COMMENT='capability-v2 durable operations';

CREATE TABLE IF NOT EXISTS `k8s_addon_operation_events` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `uid` CHAR(26) NOT NULL,
  `operation_id` BIGINT UNSIGNED NOT NULL,
  `sequence` BIGINT UNSIGNED NOT NULL,
  `step_key` VARCHAR(96) NOT NULL,
  `level` VARCHAR(24) NOT NULL,
  `code` VARCHAR(96) NOT NULL,
  `message` TEXT NOT NULL,
  `details_json` JSON NOT NULL,
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_addon_operation_event_uid` (`uid`),
  UNIQUE KEY `uk_addon_operation_event_sequence` (`operation_id`, `sequence`),
  KEY `idx_addon_operation_event_created` (`operation_id`, `created_at`),
  KEY `idx_addon_operation_event_code` (`code`),
  CONSTRAINT `fk_addon_operation_event_operation`
    FOREIGN KEY (`operation_id`) REFERENCES `k8s_addon_operations` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
  COMMENT='ordered, redacted capability-v2 operation events';

CREATE TABLE IF NOT EXISTS `k8s_addon_operation_locks` (
  `scope_key` VARCHAR(512) NOT NULL,
  `operation_id` BIGINT UNSIGNED NOT NULL,
  `lease_owner` VARCHAR(160) NOT NULL,
  `lease_token` CHAR(36) NOT NULL,
  `fencing_token` BIGINT UNSIGNED NOT NULL DEFAULT 1,
  `lease_expires_at` DATETIME(3) NOT NULL,
  `heartbeat_at` DATETIME(3) NOT NULL,
  `updated_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`scope_key`),
  UNIQUE KEY `uk_addon_operation_lock_operation` (`operation_id`),
  KEY `idx_addon_operation_lock_expiry` (`lease_expires_at`),
  CONSTRAINT `fk_addon_operation_lock_operation`
    FOREIGN KEY (`operation_id`) REFERENCES `k8s_addon_operations` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
  COMMENT='single-flight operation leases with fencing';

CREATE TABLE IF NOT EXISTS `k8s_addon_recovery_holds` (
  `scope_key` VARCHAR(512) NOT NULL,
  `status` VARCHAR(24) NOT NULL DEFAULT 'Active',
  `generation` BIGINT UNSIGNED NOT NULL DEFAULT 1,
  `reason_code` VARCHAR(96) NOT NULL,
  `evidence_json_redacted` JSON NOT NULL,
  `source_operation_id` BIGINT UNSIGNED NOT NULL,
  `held_at` DATETIME(3) NOT NULL,
  `held_by` VARCHAR(160) NOT NULL,
  `released_at` DATETIME(3) NULL,
  `released_by` VARCHAR(160) NULL,
  `resolution_operation_id` BIGINT UNSIGNED NULL,
  `resolution_note` TEXT NULL,
  `updated_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`scope_key`),
  KEY `idx_addon_recovery_hold_status` (`status`, `held_at`),
  KEY `idx_addon_recovery_hold_source_operation` (`source_operation_id`),
  KEY `idx_addon_recovery_hold_resolution_operation` (`resolution_operation_id`),
  CONSTRAINT `fk_addon_recovery_hold_source_operation`
    FOREIGN KEY (`source_operation_id`) REFERENCES `k8s_addon_operations` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT,
  CONSTRAINT `fk_addon_recovery_hold_resolution_operation`
    FOREIGN KEY (`resolution_operation_id`) REFERENCES `k8s_addon_operations` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
  COMMENT='persistent write holds for indeterminate operation outcomes';

CREATE TABLE IF NOT EXISTS `k8s_addon_engine_ownership` (
  `scope_key` VARCHAR(512) NOT NULL,
  `owner` VARCHAR(16) NOT NULL DEFAULT 'Legacy',
  `ownership_epoch` BIGINT UNSIGNED NOT NULL DEFAULT 0,
  `updated_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  `updated_by` BIGINT UNSIGNED NOT NULL DEFAULT 0,
  PRIMARY KEY (`scope_key`),
  KEY `idx_addon_engine_ownership_owner` (`owner`, `updated_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
  COMMENT='bridge-aware legacy/new engine ownership fencing';

CREATE TABLE IF NOT EXISTS `k8s_addon_audit_outbox` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `uid` CHAR(26) NOT NULL,
  `aggregate_type` VARCHAR(64) NOT NULL,
  `aggregate_uid` CHAR(26) NOT NULL,
  `event_type` VARCHAR(96) NOT NULL,
  `payload_redacted_json` JSON NOT NULL,
  `request_id` VARCHAR(120) NOT NULL,
  `trace_id` VARCHAR(120) NULL,
  `actor_id` BIGINT UNSIGNED NOT NULL,
  `actor_name` VARCHAR(160) NOT NULL,
  `operation_id` BIGINT UNSIGNED NULL,
  `dedupe_key` VARCHAR(255) NOT NULL,
  `delivery_status` VARCHAR(24) NOT NULL DEFAULT 'Pending',
  `attempt` INT UNSIGNED NOT NULL DEFAULT 0,
  `available_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `lease_owner` VARCHAR(160) NULL,
  `lease_token` CHAR(36) NULL,
  `lease_expires_at` DATETIME(3) NULL,
  `published_at` DATETIME(3) NULL,
  `last_error_code` VARCHAR(96) NULL,
  `last_error_message` TEXT NULL,
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `updated_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_addon_audit_outbox_uid` (`uid`),
  UNIQUE KEY `uk_addon_audit_outbox_dedupe` (`dedupe_key`),
  KEY `idx_addon_audit_outbox_claim` (`delivery_status`, `available_at`, `created_at`, `id`),
  KEY `idx_addon_audit_outbox_aggregate` (`aggregate_type`, `aggregate_uid`, `created_at`),
  KEY `idx_addon_audit_outbox_operation` (`operation_id`),
  KEY `idx_addon_audit_outbox_request` (`request_id`),
  KEY `idx_addon_audit_outbox_lease` (`lease_expires_at`),
  CONSTRAINT `fk_addon_audit_outbox_operation`
    FOREIGN KEY (`operation_id`) REFERENCES `k8s_addon_operations` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
  COMMENT='transactional redacted audit delivery outbox';
