-- Rule templates and immutable report/batch configuration snapshots.
-- Safe to re-run on MySQL 8. Historical reports remain readable without snapshots.
CREATE TABLE IF NOT EXISTS asset_host_inspection_templates (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  name VARCHAR(120) NOT NULL, description VARCHAR(500),
  builtin_key VARCHAR(40), version INT NOT NULL DEFAULT 1,
  categories_json TEXT, thresholds_json TEXT, created_by BIGINT UNSIGNED,
  created_at DATETIME(3), updated_at DATETIME(3), deleted_at DATETIME(3),
  UNIQUE KEY idx_asset_host_inspection_templates_builtin_key (builtin_key),
  KEY idx_asset_host_inspection_templates_created_by (created_by),
  KEY idx_asset_host_inspection_templates_deleted_at (deleted_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

SET @inspection_template_ddl = (SELECT IF(COUNT(*) = 0,
  'ALTER TABLE `asset_host_inspection_reports` ADD COLUMN `template_id` BIGINT UNSIGNED DEFAULT 0', 'SELECT 1')
  FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = 'asset_host_inspection_reports' AND column_name = 'template_id');
PREPARE inspection_template_stmt FROM @inspection_template_ddl;
EXECUTE inspection_template_stmt;
DEALLOCATE PREPARE inspection_template_stmt;

SET @inspection_template_ddl = (SELECT IF(COUNT(*) = 0,
  'ALTER TABLE `asset_host_inspection_reports` ADD COLUMN `template_version` INT DEFAULT 0', 'SELECT 1')
  FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = 'asset_host_inspection_reports' AND column_name = 'template_version');
PREPARE inspection_template_stmt FROM @inspection_template_ddl;
EXECUTE inspection_template_stmt;
DEALLOCATE PREPARE inspection_template_stmt;

SET @inspection_template_ddl = (SELECT IF(COUNT(*) = 0,
  'ALTER TABLE `asset_host_inspection_reports` ADD COLUMN `template_name_snapshot` VARCHAR(120)', 'SELECT 1')
  FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = 'asset_host_inspection_reports' AND column_name = 'template_name_snapshot');
PREPARE inspection_template_stmt FROM @inspection_template_ddl;
EXECUTE inspection_template_stmt;
DEALLOCATE PREPARE inspection_template_stmt;

SET @inspection_template_ddl = (SELECT IF(COUNT(*) = 0,
  'ALTER TABLE `asset_host_inspection_reports` ADD COLUMN `template_snapshot_hash` VARCHAR(64)', 'SELECT 1')
  FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = 'asset_host_inspection_reports' AND column_name = 'template_snapshot_hash');
PREPARE inspection_template_stmt FROM @inspection_template_ddl;
EXECUTE inspection_template_stmt;
DEALLOCATE PREPARE inspection_template_stmt;

SET @inspection_template_ddl = (SELECT IF(COUNT(*) = 0,
  'ALTER TABLE `asset_host_inspection_reports` ADD COLUMN `template_snapshot_json` LONGTEXT', 'SELECT 1')
  FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = 'asset_host_inspection_reports' AND column_name = 'template_snapshot_json');
PREPARE inspection_template_stmt FROM @inspection_template_ddl;
EXECUTE inspection_template_stmt;
DEALLOCATE PREPARE inspection_template_stmt;

SET @inspection_template_ddl = (SELECT IF(COUNT(*) = 0,
  'ALTER TABLE `asset_host_inspection_reports` ADD COLUMN `check_results_json` LONGTEXT', 'SELECT 1')
  FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = 'asset_host_inspection_reports' AND column_name = 'check_results_json');
PREPARE inspection_template_stmt FROM @inspection_template_ddl;
EXECUTE inspection_template_stmt;
DEALLOCATE PREPARE inspection_template_stmt;

SET @inspection_template_ddl = (SELECT IF(COUNT(*) = 0,
  'ALTER TABLE `asset_host_inspection_reports` ADD COLUMN `coverage_json` TEXT', 'SELECT 1')
  FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = 'asset_host_inspection_reports' AND column_name = 'coverage_json');
PREPARE inspection_template_stmt FROM @inspection_template_ddl;
EXECUTE inspection_template_stmt;
DEALLOCATE PREPARE inspection_template_stmt;

SET @inspection_template_ddl = (SELECT IF(COUNT(*) = 0,
  'ALTER TABLE `asset_host_inspection_batches` ADD COLUMN `template_id` BIGINT UNSIGNED DEFAULT 0', 'SELECT 1')
  FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = 'asset_host_inspection_batches' AND column_name = 'template_id');
PREPARE inspection_template_stmt FROM @inspection_template_ddl;
EXECUTE inspection_template_stmt;
DEALLOCATE PREPARE inspection_template_stmt;

SET @inspection_template_ddl = (SELECT IF(COUNT(*) = 0,
  'ALTER TABLE `asset_host_inspection_batches` ADD COLUMN `template_version` INT DEFAULT 0', 'SELECT 1')
  FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = 'asset_host_inspection_batches' AND column_name = 'template_version');
PREPARE inspection_template_stmt FROM @inspection_template_ddl;
EXECUTE inspection_template_stmt;
DEALLOCATE PREPARE inspection_template_stmt;

SET @inspection_template_ddl = (SELECT IF(COUNT(*) = 0,
  'ALTER TABLE `asset_host_inspection_batches` ADD COLUMN `template_name_snapshot` VARCHAR(120)', 'SELECT 1')
  FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = 'asset_host_inspection_batches' AND column_name = 'template_name_snapshot');
PREPARE inspection_template_stmt FROM @inspection_template_ddl;
EXECUTE inspection_template_stmt;
DEALLOCATE PREPARE inspection_template_stmt;

SET @inspection_template_ddl = (SELECT IF(COUNT(*) = 0,
  'ALTER TABLE `asset_host_inspection_batches` ADD COLUMN `template_snapshot_hash` VARCHAR(64)', 'SELECT 1')
  FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = 'asset_host_inspection_batches' AND column_name = 'template_snapshot_hash');
PREPARE inspection_template_stmt FROM @inspection_template_ddl;
EXECUTE inspection_template_stmt;
DEALLOCATE PREPARE inspection_template_stmt;

SET @inspection_template_ddl = (SELECT IF(COUNT(*) = 0,
  'ALTER TABLE `asset_host_inspection_batches` ADD COLUMN `template_snapshot_json` LONGTEXT', 'SELECT 1')
  FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = 'asset_host_inspection_batches' AND column_name = 'template_snapshot_json');
PREPARE inspection_template_stmt FROM @inspection_template_ddl;
EXECUTE inspection_template_stmt;
DEALLOCATE PREPARE inspection_template_stmt;

SET @inspection_template_ddl = (SELECT IF(COUNT(*) = 0,
  'ALTER TABLE `asset_host_inspection_schedules` ADD COLUMN `template_id` BIGINT UNSIGNED DEFAULT 0', 'SELECT 1')
  FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = 'asset_host_inspection_schedules' AND column_name = 'template_id');
PREPARE inspection_template_stmt FROM @inspection_template_ddl;
EXECUTE inspection_template_stmt;
DEALLOCATE PREPARE inspection_template_stmt;

SET @inspection_template_ddl = (SELECT IF(COUNT(*) = 0,
  'ALTER TABLE `asset_host_inspection_schedules` ADD COLUMN `categories_json` TEXT', 'SELECT 1')
  FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = 'asset_host_inspection_schedules' AND column_name = 'categories_json');
PREPARE inspection_template_stmt FROM @inspection_template_ddl;
EXECUTE inspection_template_stmt;
DEALLOCATE PREPARE inspection_template_stmt;

SET @inspection_template_ddl = (SELECT IF(COUNT(*) = 0,
  'ALTER TABLE `asset_host_inspection_findings` ADD COLUMN `resource_key` VARCHAR(500)', 'SELECT 1')
  FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = 'asset_host_inspection_findings' AND column_name = 'resource_key');
PREPARE inspection_template_stmt FROM @inspection_template_ddl;
EXECUTE inspection_template_stmt;
DEALLOCATE PREPARE inspection_template_stmt;

