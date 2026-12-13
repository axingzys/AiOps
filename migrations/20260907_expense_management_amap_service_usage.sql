-- 高德开放平台费用采集第三阶段：已购服务用量快照。
-- 本迁移只创建规范化的计数快照表，不保存 Cookie、响应原文、Key 或原始账单标识。

CREATE TABLE IF NOT EXISTS `amap_service_usage_snapshots` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `amap_billing_source_id` bigint unsigned NOT NULL,
  `service_key` char(64) NOT NULL,
  `observed_date` char(10) NOT NULL,
  `observed_at` datetime(3) NOT NULL,
  `service_name` varchar(255) NOT NULL,
  `product_code` varchar(255) DEFAULT NULL,
  `used_quantity` decimal(24,8) NOT NULL DEFAULT 0,
  `total_quantity` decimal(24,8) NOT NULL DEFAULT 0,
  `remaining_quantity` decimal(24,8) NOT NULL DEFAULT 0,
  `usage_percent` decimal(10,4) NOT NULL DEFAULT 0,
  `usage_unit` varchar(64) DEFAULT NULL,
  `purchase_channel` varchar(255) DEFAULT NULL,
  `available_apis` varchar(1000) DEFAULT NULL,
  `billing_period` varchar(255) DEFAULT NULL,
  `expires_at` datetime(3) DEFAULT NULL,
  `data_quality_status` varchar(32) NOT NULL DEFAULT 'collected',
  `data_quality_message` varchar(500) DEFAULT NULL,
  `source_endpoint` varchar(100) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_amap_service_usage_source_key_day` (`amap_billing_source_id`, `service_key`, `observed_date`),
  KEY `idx_amap_service_usage_snapshots_deleted_at` (`deleted_at`),
  KEY `idx_amap_service_usage_source_observed` (`amap_billing_source_id`, `observed_at`),
  KEY `idx_amap_service_usage_service_name` (`service_name`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='高德服务用量快照，与费用金额隔离';
