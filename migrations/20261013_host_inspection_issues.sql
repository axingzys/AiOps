-- Persistent inspection issues and append-only evidence. Existing reports are
-- unchanged; only new runs with explicit check results drive the lifecycle.
CREATE TABLE IF NOT EXISTS asset_host_inspection_issues (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  issue_key CHAR(64) NOT NULL,
  host_id BIGINT UNSIGNED NOT NULL,
  host_name VARCHAR(100), host_ip VARCHAR(50),
  check_key VARCHAR(80) NOT NULL, resource_key VARCHAR(500) NOT NULL,
  category VARCHAR(40), title VARCHAR(200), severity VARCHAR(20),
  status VARCHAR(20) NOT NULL,
  first_report_id BIGINT UNSIGNED NOT NULL DEFAULT 0,
  last_report_id BIGINT UNSIGNED NOT NULL DEFAULT 0,
  last_evaluated_report_id BIGINT UNSIGNED NOT NULL DEFAULT 0,
  template_snapshot_hash VARCHAR(64), rule_version VARCHAR(30),
  first_seen_at DATETIME(3) NOT NULL, last_seen_at DATETIME(3) NOT NULL,
  resolved_at DATETIME(3) NULL,
  assignee_id BIGINT UNSIGNED NOT NULL DEFAULT 0, assignee_name VARCHAR(100),
  ignore_reason VARCHAR(1000), version BIGINT UNSIGNED NOT NULL DEFAULT 1,
  created_at DATETIME(3), updated_at DATETIME(3),
  UNIQUE KEY idx_inspection_issue_identity (issue_key),
  KEY idx_inspection_issue_host (host_id), KEY idx_inspection_issue_status (status),
  KEY idx_inspection_issue_severity (severity), KEY idx_inspection_issue_assignee (assignee_id),
  KEY idx_inspection_issue_check (check_key), KEY idx_inspection_issue_last_seen (last_seen_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS asset_host_inspection_issue_events (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  issue_id BIGINT UNSIGNED NOT NULL, report_id BIGINT UNSIGNED NOT NULL DEFAULT 0,
  action VARCHAR(30) NOT NULL, from_status VARCHAR(20), to_status VARCHAR(20),
  actor_id BIGINT UNSIGNED NOT NULL DEFAULT 0, actor_name VARCHAR(100), note VARCHAR(1000),
  created_at DATETIME(3), KEY idx_inspection_event_issue (issue_id, id), KEY idx_inspection_event_report (report_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS asset_host_inspection_issue_occurrences (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  issue_id BIGINT UNSIGNED NOT NULL DEFAULT 0, issue_key CHAR(64) NOT NULL,
  report_id BIGINT UNSIGNED NOT NULL, check_key VARCHAR(80), resource_key VARCHAR(500),
  status VARCHAR(30), `change` VARCHAR(20), trustworthy BOOLEAN NOT NULL DEFAULT FALSE,
  reason VARCHAR(1000), observed_at DATETIME(3) NOT NULL, created_at DATETIME(3),
  UNIQUE KEY idx_inspection_occurrence (report_id, issue_key),
  KEY idx_inspection_occurrence_issue (issue_id), KEY idx_inspection_occurrence_identity (issue_key)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS asset_host_inspection_issue_host_states (
  host_id BIGINT UNSIGNED NOT NULL PRIMARY KEY,
  last_report_id BIGINT UNSIGNED NOT NULL DEFAULT 0,
  last_observed_at DATETIME(3) NOT NULL, updated_at DATETIME(3)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS asset_host_inspection_retry_links (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  request_key_hash CHAR(64) NOT NULL,
  issue_id BIGINT UNSIGNED NOT NULL DEFAULT 0,
  source_report_id BIGINT UNSIGNED NOT NULL DEFAULT 0,
  source_batch_id BIGINT UNSIGNED NOT NULL DEFAULT 0,
  report_id BIGINT UNSIGNED NOT NULL DEFAULT 0,
  batch_id BIGINT UNSIGNED NOT NULL DEFAULT 0,
  operator_id BIGINT UNSIGNED NOT NULL DEFAULT 0,
  created_at DATETIME(3),
  UNIQUE KEY idx_inspection_retry_request (request_key_hash),
  KEY idx_inspection_retry_issue (issue_id), KEY idx_inspection_retry_source_report (source_report_id),
  KEY idx_inspection_retry_source_batch (source_batch_id), KEY idx_inspection_retry_report (report_id),
  KEY idx_inspection_retry_batch (batch_id), KEY idx_inspection_retry_operator (operator_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
