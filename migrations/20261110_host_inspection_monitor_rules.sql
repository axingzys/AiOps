-- Main inspection migration must already be applied. Safe to re-run on MySQL 8.
-- Existing templates keep their current checks until monitor rules are selected.
SET @inspection_monitor_ddl = (SELECT IF(COUNT(*) = 0,
 'ALTER TABLE asset_host_inspection_templates ADD COLUMN monitor_rule_ids_json TEXT NULL', 'SELECT 1')
 FROM information_schema.columns WHERE table_schema = DATABASE()
 AND table_name = 'asset_host_inspection_templates' AND column_name = 'monitor_rule_ids_json');
PREPARE inspection_monitor_stmt FROM @inspection_monitor_ddl;
EXECUTE inspection_monitor_stmt;
DEALLOCATE PREPARE inspection_monitor_stmt;
