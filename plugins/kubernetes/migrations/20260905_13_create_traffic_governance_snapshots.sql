-- Immutable snapshots for the canonical P6 Traffic Governance workbench.
-- Reads never trigger Kubernetes collection; an explicitly authorized scan
-- creates one content-verified row and old snapshots remain available by ID.

CREATE TABLE IF NOT EXISTS `k8s_traffic_governance_snapshots` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `uid` CHAR(26) NOT NULL,
  `cluster_id` BIGINT UNSIGNED NOT NULL,
  `scan_id` VARCHAR(64) NOT NULL,
  `idempotency_key` VARCHAR(128) NOT NULL,
  -- Preserve the exact bytes covered by payload_sha256. MySQL's native JSON
  -- type rewrites whitespace/key order on storage, invalidating that digest.
  `payload_json` MEDIUMTEXT NOT NULL,
  `payload_sha256` CHAR(64) NOT NULL,
  `observed_at` DATETIME(3) NOT NULL,
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_k8s_tg_snapshot_uid` (`uid`),
  UNIQUE KEY `uk_k8s_tg_snapshot_scan` (`cluster_id`, `scan_id`),
  UNIQUE KEY `uk_k8s_tg_snapshot_idempotency` (`cluster_id`, `idempotency_key`),
  KEY `idx_k8s_tg_snapshot_latest` (`cluster_id`, `observed_at` DESC, `id` DESC),
  CONSTRAINT `fk_k8s_tg_snapshot_cluster`
    FOREIGN KEY (`cluster_id`) REFERENCES `k8s_clusters` (`id`) ON DELETE RESTRICT,
  CONSTRAINT `chk_k8s_tg_snapshot_payload_json`
    CHECK (JSON_VALID(`payload_json`)),
  CONSTRAINT `chk_k8s_tg_snapshot_payload_sha256`
    CHECK (`payload_sha256` REGEXP '^[0-9a-f]{64}$')
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
  COMMENT='immutable content-verified Traffic Governance observation snapshots';
