-- Copyright (c) 2026 DYCloud J.
--
-- capability-v2 M8 expand migration: bind the legacy endpoint recorder to a
-- manually sealed continuity epoch. Application traffic may open a gap, but it
-- can never close one or rotate the epoch by itself. Every DDL step is guarded
-- independently because MySQL DDL auto-commits: replay after a crash between a
-- DDL statement and the migration-ledger INSERT must remain safe.

SET @capability_v2_schema = DATABASE();

SET @capability_v2_sql = IF(
  EXISTS (
    SELECT 1 FROM `information_schema`.`columns`
     WHERE `table_schema` = @capability_v2_schema
       AND `table_name` = 'k8s_addon_legacy_telemetry_recorder_state'
       AND `column_name` = 'recorder_epoch'
  ),
  'SELECT 1',
  'ALTER TABLE `k8s_addon_legacy_telemetry_recorder_state` ADD COLUMN `recorder_epoch` CHAR(26) NOT NULL DEFAULT ''00000000000000000000000000'' AFTER `singleton_key`'
);
PREPARE capability_v2_stmt FROM @capability_v2_sql;
EXECUTE capability_v2_stmt;
DEALLOCATE PREPARE capability_v2_stmt;

SET @capability_v2_sql = IF(
  EXISTS (
    SELECT 1 FROM `information_schema`.`columns`
     WHERE `table_schema` = @capability_v2_schema
       AND `table_name` = 'k8s_addon_legacy_telemetry_recorder_state'
       AND `column_name` = 'gap_generation'
  ),
  'SELECT 1',
  'ALTER TABLE `k8s_addon_legacy_telemetry_recorder_state` ADD COLUMN `gap_generation` BIGINT UNSIGNED NOT NULL DEFAULT 1 AFTER `recorder_epoch`'
);
PREPARE capability_v2_stmt FROM @capability_v2_sql;
EXECUTE capability_v2_stmt;
DEALLOCATE PREPARE capability_v2_stmt;

SET @capability_v2_sql = IF(
  EXISTS (
    SELECT 1 FROM `information_schema`.`columns`
     WHERE `table_schema` = @capability_v2_schema
       AND `table_name` = 'k8s_addon_legacy_telemetry_recorder_state'
       AND `column_name` = 'gap_open'
  ),
  'SELECT 1',
  'ALTER TABLE `k8s_addon_legacy_telemetry_recorder_state` ADD COLUMN `gap_open` TINYINT(1) NOT NULL DEFAULT 1 AFTER `gap_generation`'
);
PREPARE capability_v2_stmt FROM @capability_v2_sql;
EXECUTE capability_v2_stmt;
DEALLOCATE PREPARE capability_v2_stmt;

SET @capability_v2_sql = IF(
  EXISTS (
    SELECT 1 FROM `information_schema`.`columns`
     WHERE `table_schema` = @capability_v2_schema
       AND `table_name` = 'k8s_addon_legacy_telemetry_recorder_state'
       AND `column_name` = 'continuity_seal_digest'
  ),
  'SELECT 1',
  'ALTER TABLE `k8s_addon_legacy_telemetry_recorder_state` ADD COLUMN `continuity_seal_digest` VARCHAR(71) NULL AFTER `gap_open`'
);
PREPARE capability_v2_stmt FROM @capability_v2_sql;
EXECUTE capability_v2_stmt;
DEALLOCATE PREPARE capability_v2_stmt;

SET @capability_v2_sql = IF(
  EXISTS (
    SELECT 1 FROM `information_schema`.`columns`
     WHERE `table_schema` = @capability_v2_schema
       AND `table_name` = 'k8s_addon_legacy_telemetry_recorder_state'
       AND `column_name` = 'continuity_sealed_at'
  ),
  'SELECT 1',
  'ALTER TABLE `k8s_addon_legacy_telemetry_recorder_state` ADD COLUMN `continuity_sealed_at` DATETIME(3) NULL AFTER `continuity_seal_digest`'
);
PREPARE capability_v2_stmt FROM @capability_v2_sql;
EXECUTE capability_v2_stmt;
DEALLOCATE PREPARE capability_v2_stmt;

SET @capability_v2_sql = IF(
  EXISTS (
    SELECT 1 FROM `information_schema`.`statistics`
     WHERE `table_schema` = @capability_v2_schema
       AND `table_name` = 'k8s_addon_legacy_telemetry_recorder_state'
       AND `index_name` = 'idx_addon_legacy_telemetry_continuity'
  ),
  'SELECT 1',
  'ALTER TABLE `k8s_addon_legacy_telemetry_recorder_state` ADD KEY `idx_addon_legacy_telemetry_continuity` (`recorder_epoch`, `gap_generation`, `gap_open`)'
);
PREPARE capability_v2_stmt FROM @capability_v2_sql;
EXECUTE capability_v2_stmt;
DEALLOCATE PREPARE capability_v2_stmt;

SET @capability_v2_sql = NULL;
SET @capability_v2_schema = NULL;
