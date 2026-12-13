-- Copyright (c) 2026 DYCloud J.
--
-- capability-v2 M10 expand migration: append-only, externally signed
-- production supply-chain readiness evidence. The application has no writer
-- for this table; production grants must remain SELECT-only.

CREATE TABLE IF NOT EXISTS `k8s_addon_production_readiness_evidence` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `evidence_uid` CHAR(26) NOT NULL,
  `schema_version` VARCHAR(64) NOT NULL,
  `key_id` VARCHAR(128) NOT NULL,
  `environment` VARCHAR(64) NOT NULL,
  `deployment_uid` VARCHAR(128) NOT NULL,
  `database_identity_digest` CHAR(71) NOT NULL,
  `execution_target_identity_digest` CHAR(71) NOT NULL,
  `evidence_sequence` BIGINT UNSIGNED NOT NULL,
  `evidence_json` MEDIUMTEXT NOT NULL,
  `evidence_digest` CHAR(64) NOT NULL,
  `signature` BINARY(64) NOT NULL,
  `signed_at` DATETIME(3) NOT NULL,
  `expires_at` DATETIME(3) NOT NULL,
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_addon_production_readiness_evidence_uid` (`evidence_uid`),
  UNIQUE KEY `uk_addon_production_readiness_scope_sequence`
    (`environment`, `deployment_uid`, `database_identity_digest`, `execution_target_identity_digest`, `evidence_sequence`),
  KEY `idx_addon_production_readiness_latest`
    (`environment`, `deployment_uid`, `database_identity_digest`, `execution_target_identity_digest`, `evidence_sequence`, `id`),
  KEY `idx_addon_production_readiness_expiry` (`expires_at`),
  CONSTRAINT `chk_addon_production_readiness_json`
    CHECK (JSON_VALID(`evidence_json`)),
  CONSTRAINT `chk_addon_production_readiness_sequence`
    CHECK (`evidence_sequence` > 0),
  CONSTRAINT `chk_addon_production_readiness_expiry_order`
    CHECK (`expires_at` > `signed_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
  COMMENT='append-only externally signed production supply-chain readiness evidence';
