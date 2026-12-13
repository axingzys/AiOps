-- Copyright (c) 2026 DYCloud J.
--
-- capability-v2 M6 expand migration: fail-closed legacy telemetry recorder
-- health and monotonic watermarks used by the PR-13 retirement gate.

CREATE TABLE IF NOT EXISTS `k8s_addon_legacy_telemetry_recorder_state` (
  `singleton_key` VARCHAR(32) NOT NULL,
  `attempt_watermark` BIGINT UNSIGNED NOT NULL DEFAULT 0,
  `success_watermark` BIGINT UNSIGNED NOT NULL DEFAULT 0,
  `failure_watermark` BIGINT UNSIGNED NOT NULL DEFAULT 0,
  `in_flight` BIGINT UNSIGNED NOT NULL DEFAULT 0,
  `healthy` TINYINT(1) NOT NULL DEFAULT 0,
  `last_attempt_at` DATETIME(3) NULL,
  `last_success_at` DATETIME(3) NULL,
  `last_failure_at` DATETIME(3) NULL,
  `last_healthcheck_at` DATETIME(3) NULL,
  `last_error_code` VARCHAR(96) NULL,
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `updated_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`singleton_key`),
  KEY `idx_addon_legacy_telemetry_health` (`healthy`, `last_healthcheck_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
  COMMENT='durable health and monotonic watermarks for legacy retirement telemetry';

INSERT INTO `k8s_addon_legacy_telemetry_recorder_state`
  (`singleton_key`, `attempt_watermark`, `success_watermark`, `failure_watermark`, `in_flight`, `healthy`, `created_at`, `updated_at`)
VALUES
  ('endpoint-hits', 0, 0, 0, 0, 0, CURRENT_TIMESTAMP(3), CURRENT_TIMESTAMP(3))
ON DUPLICATE KEY UPDATE `singleton_key` = VALUES(`singleton_key`);
