-- Apply before starting the new worker. Existing batches intentionally retain a
-- NULL snapshot and are not retroactively sent using a changed configuration.
SET @inspection_delivery_has_snapshot = (
  SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'asset_host_inspection_batches'
    AND COLUMN_NAME = 'notification_snapshot_json'
);
SET @inspection_delivery_add_snapshot = IF(
  @inspection_delivery_has_snapshot = 0,
  'ALTER TABLE `asset_host_inspection_batches` ADD COLUMN `notification_snapshot_json` longtext NULL COMMENT ''Private immutable notification configuration; never returned through API''',
  'SELECT 1'
);
PREPARE inspection_delivery_statement FROM @inspection_delivery_add_snapshot;
EXECUTE inspection_delivery_statement;
DEALLOCATE PREPARE inspection_delivery_statement;

CREATE TABLE IF NOT EXISTS `asset_host_inspection_deliveries` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `batch_id` bigint unsigned NOT NULL,
  `schedule_id` bigint unsigned DEFAULT NULL,
  `operator_id` bigint unsigned DEFAULT NULL,
  `channel_id` bigint unsigned NOT NULL,
  `channel_name` varchar(100) DEFAULT NULL,
  `channel_type` varchar(20) DEFAULT NULL,
  `purpose` varchar(30) NOT NULL,
  `status` varchar(20) NOT NULL,
  `attempts` bigint NOT NULL DEFAULT 0,
  `max_attempts` bigint NOT NULL DEFAULT 5,
  `next_attempt_at` datetime(3) DEFAULT NULL,
  `last_attempt_at` datetime(3) DEFAULT NULL,
  `sent_at` datetime(3) DEFAULT NULL,
  `lease_until` datetime(3) DEFAULT NULL,
  `claim_token` varchar(64) DEFAULT NULL,
  `idempotency_key` varchar(100) NOT NULL,
  `payload_json` longtext NULL COMMENT 'Private channel and recipient snapshot',
  `error_message` varchar(1000) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `idx_inspection_delivery_target` (`batch_id`,`channel_id`,`purpose`),
  UNIQUE KEY `idx_asset_host_inspection_deliveries_idempotency_key` (`idempotency_key`),
  KEY `idx_inspection_delivery_due` (`status`,`next_attempt_at`),
  KEY `idx_asset_host_inspection_deliveries_lease_until` (`lease_until`),
  KEY `idx_asset_host_inspection_deliveries_batch_id` (`batch_id`),
  KEY `idx_asset_host_inspection_deliveries_schedule_id` (`schedule_id`),
  KEY `idx_asset_host_inspection_deliveries_operator_id` (`operator_id`),
  KEY `idx_asset_host_inspection_deliveries_deleted_at` (`deleted_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
