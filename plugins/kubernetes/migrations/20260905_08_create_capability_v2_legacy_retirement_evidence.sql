-- Copyright (c) 2026 DYCloud J.
--
-- capability-v2 M7 expand migration: append-only, externally signed PR-13
-- retirement evidence. This table is evidence storage only; it does not enable
-- or execute legacy cleanup.

CREATE TABLE IF NOT EXISTS `k8s_addon_legacy_retirement_evidence` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `evidence_uid` CHAR(26) NOT NULL,
  `schema_version` VARCHAR(64) NOT NULL,
  `key_id` VARCHAR(128) NOT NULL,
  `evidence_json` MEDIUMTEXT NOT NULL,
  `evidence_digest` CHAR(64) NOT NULL,
  `signature` BINARY(64) NOT NULL,
  `signed_at` DATETIME(3) NOT NULL,
  `created_at` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_addon_legacy_retirement_evidence_uid` (`evidence_uid`),
  KEY `idx_addon_legacy_retirement_evidence_latest` (`signed_at`, `id`),
  CONSTRAINT `chk_addon_legacy_retirement_evidence_json`
    CHECK (JSON_VALID(`evidence_json`))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
  COMMENT='append-only externally signed evidence bundles for the PR-13 eligibility gate';
