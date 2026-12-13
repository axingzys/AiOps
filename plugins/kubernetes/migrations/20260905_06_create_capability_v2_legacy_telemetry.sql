-- Copyright (c) 2026 DYCloud J.
--
-- capability-v2 M5 expand migration: privacy-minimized legacy endpoint telemetry.

CREATE TABLE IF NOT EXISTS `k8s_addon_legacy_endpoint_hits` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `observed_date` DATE NOT NULL,
  `route_template` VARCHAR(255) NOT NULL,
  `method` VARCHAR(12) NOT NULL,
  `cluster_id` BIGINT UNSIGNED NULL,
  `cluster_scope` BIGINT UNSIGNED GENERATED ALWAYS AS (IFNULL(`cluster_id`, 0)) STORED,
  `response_status` SMALLINT UNSIGNED NOT NULL,
  `hit_count` BIGINT UNSIGNED NOT NULL DEFAULT 1,
  `first_seen_at` DATETIME(3) NOT NULL,
  `last_seen_at` DATETIME(3) NOT NULL,
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  `updated_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_addon_legacy_endpoint_hit` (`observed_date`, `route_template`, `method`, `cluster_scope`, `response_status`),
  KEY `idx_addon_legacy_endpoint_zero_gate` (`observed_date`, `route_template`, `hit_count`),
  CONSTRAINT `fk_addon_legacy_endpoint_hit_cluster`
    FOREIGN KEY (`cluster_id`) REFERENCES `k8s_clusters` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
  COMMENT='daily aggregate telemetry used only for the legacy retirement zero-call gate';
