-- Durable Agent upgrade queue. Also created by server AutoMigrate at startup.
CREATE TABLE IF NOT EXISTS asset_agent_upgrade_batches (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  created_at DATETIME(3) DEFAULT NULL,
  operator_id BIGINT UNSIGNED NOT NULL,
  request_id VARCHAR(64) NOT NULL,
  request_hash VARCHAR(64) NOT NULL,
  current_version VARCHAR(50) NOT NULL,
  base_url VARCHAR(2048) NOT NULL,
  UNIQUE KEY idx_agent_upgrade_request (operator_id, request_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS asset_agent_upgrade_items (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  batch_id BIGINT UNSIGNED NOT NULL,
  host_id BIGINT UNSIGNED NOT NULL,
  host_name VARCHAR(255) DEFAULT NULL,
  owner VARCHAR(64) NOT NULL,
  status VARCHAR(32) NOT NULL,
  stage VARCHAR(64) DEFAULT NULL,
  message TEXT,
  job_id BIGINT UNSIGNED DEFAULT NULL,
  started_at DATETIME(3) DEFAULT NULL,
  finished_at DATETIME(3) DEFAULT NULL,
  updated_at DATETIME(3) DEFAULT NULL,
  KEY idx_asset_agent_upgrade_items_batch_id (batch_id),
  KEY idx_asset_agent_upgrade_items_host_id (host_id),
  KEY idx_agent_upgrade_queue (status, started_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS asset_agent_operation_locks (
  host_id BIGINT UNSIGNED NOT NULL PRIMARY KEY,
  owner VARCHAR(64) NOT NULL,
  expires_at DATETIME(3) DEFAULT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
