-- MySQL 8. Startup AutoMigrate also applies this schema and imports only known
-- incident episodes. This migration never removes historical report/issue data.
CREATE TABLE IF NOT EXISTS host_alert_occurrences (
 id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
 episode_key VARCHAR(120) NOT NULL,
 incident_id BIGINT UNSIGNED,
 rule_id BIGINT UNSIGNED,
 host_id BIGINT UNSIGNED,
 host_name VARCHAR(120), host_ip VARCHAR(100), rule_name VARCHAR(200),
 monitor_object TEXT, metric VARCHAR(100), severity VARCHAR(30), status VARCHAR(30),
 trigger_value VARCHAR(100), recovery_value VARCHAR(100), current_value VARCHAR(100),
 threshold VARCHAR(150), recovery_threshold VARCHAR(150),
 starts_at DATETIME(3), ends_at DATETIME(3), recovered_at DATETIME(3), closed_at DATETIME(3), last_evaluated_at DATETIME(3),
 close_reason VARCHAR(200), history_source VARCHAR(30), created_at DATETIME(3), updated_at DATETIME(3),
 UNIQUE KEY idx_host_alert_occurrences_episode_key (episode_key),
 KEY idx_alert_history_host_time (host_id, starts_at),
 KEY idx_host_alert_occurrences_incident_id (incident_id),
 KEY idx_host_alert_occurrences_rule_id (rule_id),
 KEY idx_host_alert_occurrences_status (status),
 KEY idx_host_alert_occurrences_ends_at (ends_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
CREATE TABLE IF NOT EXISTS host_alert_history_state (
 id BIGINT UNSIGNED NOT NULL PRIMARY KEY,
 recording_started_at DATETIME(3)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
-- RecordingStartedAt is initialized by the monitor service, when recording begins.

SET @inspection_history_ddl = (SELECT IF(COUNT(*) = 0,
 'ALTER TABLE asset_host_inspection_reports ADD COLUMN alert_history_json LONGTEXT NULL', 'SELECT 1')
 FROM information_schema.columns WHERE table_schema = DATABASE()
 AND table_name = 'asset_host_inspection_reports' AND column_name = 'alert_history_json');
PREPARE inspection_history_stmt FROM @inspection_history_ddl;
EXECUTE inspection_history_stmt;
DEALLOCATE PREPARE inspection_history_stmt;

SET @inspection_history_ddl = (SELECT IF(COUNT(*) = 0,
 'ALTER TABLE asset_host_inspection_templates ADD COLUMN monitor_mode VARCHAR(20) NULL', 'SELECT 1')
 FROM information_schema.columns WHERE table_schema = DATABASE()
 AND table_name = 'asset_host_inspection_templates' AND column_name = 'monitor_mode');
PREPARE inspection_history_stmt FROM @inspection_history_ddl;
EXECUTE inspection_history_stmt;
DEALLOCATE PREPARE inspection_history_stmt;

SET @inspection_history_ddl = (SELECT IF(COUNT(*) = 0,
 'ALTER TABLE asset_host_inspection_templates ADD COLUMN report_window VARCHAR(20) NULL', 'SELECT 1')
 FROM information_schema.columns WHERE table_schema = DATABASE()
 AND table_name = 'asset_host_inspection_templates' AND column_name = 'report_window');
PREPARE inspection_history_stmt FROM @inspection_history_ddl;
EXECUTE inspection_history_stmt;
DEALLOCATE PREPARE inspection_history_stmt;

SET @inspection_history_ddl = (SELECT IF(COUNT(*) = 0,
 'ALTER TABLE asset_host_inspection_templates ADD COLUMN appendices_json TEXT NULL', 'SELECT 1')
 FROM information_schema.columns WHERE table_schema = DATABASE()
 AND table_name = 'asset_host_inspection_templates' AND column_name = 'appendices_json');
PREPARE inspection_history_stmt FROM @inspection_history_ddl;
EXECUTE inspection_history_stmt;
DEALLOCATE PREPARE inspection_history_stmt;
