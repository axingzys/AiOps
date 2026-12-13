-- 高德开放平台费用采集第二阶段：安全的账单归属、增量写入状态与自动同步锁。
-- 所有 ADD COLUMN 均通过 information_schema 守卫，兼容先执行 GORM
-- AutoMigrate 或先执行 SQL 迁移的部署顺序。不会读取或输出 Cookie。

SET NAMES utf8mb4;
SET @amap_collector_schema = DATABASE();

SET @amap_collector_ddl = (
  SELECT IF(COUNT(*) = 0,
    'ALTER TABLE `cloud_bill_records` ADD COLUMN `amap_billing_source_id` bigint unsigned NOT NULL DEFAULT 0 COMMENT ''高德费用数据源ID；云账号账单为0'' AFTER `cloud_account_id`',
    'SELECT 1'
  ) FROM information_schema.columns
  WHERE table_schema = @amap_collector_schema AND table_name = 'cloud_bill_records' AND column_name = 'amap_billing_source_id'
);
PREPARE amap_collector_statement FROM @amap_collector_ddl;
EXECUTE amap_collector_statement;
DEALLOCATE PREPARE amap_collector_statement;

SET @amap_collector_ddl = (
  SELECT IF(COUNT(*) = 0,
    'ALTER TABLE `cloud_bill_records` ADD COLUMN `usage_quantity` decimal(24,8) NOT NULL DEFAULT 0 COMMENT ''供应商明确返回的计费用量'' AFTER `currency`',
    'SELECT 1'
  ) FROM information_schema.columns
  WHERE table_schema = @amap_collector_schema AND table_name = 'cloud_bill_records' AND column_name = 'usage_quantity'
);
PREPARE amap_collector_statement FROM @amap_collector_ddl;
EXECUTE amap_collector_statement;
DEALLOCATE PREPARE amap_collector_statement;

SET @amap_collector_ddl = (
  SELECT IF(COUNT(*) = 0,
    'ALTER TABLE `cloud_bill_records` ADD COLUMN `usage_unit` varchar(64) DEFAULT NULL COMMENT ''计费用量单位'' AFTER `usage_quantity`',
    'SELECT 1'
  ) FROM information_schema.columns
  WHERE table_schema = @amap_collector_schema AND table_name = 'cloud_bill_records' AND column_name = 'usage_unit'
);
PREPARE amap_collector_statement FROM @amap_collector_ddl;
EXECUTE amap_collector_statement;
DEALLOCATE PREPARE amap_collector_statement;

SET @amap_collector_ddl = (
  SELECT IF(COUNT(*) = 0,
    'ALTER TABLE `cloud_bill_records` ADD COLUMN `free_quota` decimal(24,8) NOT NULL DEFAULT 0 COMMENT ''供应商明确返回的免费额度'' AFTER `usage_unit`',
    'SELECT 1'
  ) FROM information_schema.columns
  WHERE table_schema = @amap_collector_schema AND table_name = 'cloud_bill_records' AND column_name = 'free_quota'
);
PREPARE amap_collector_statement FROM @amap_collector_ddl;
EXECUTE amap_collector_statement;
DEALLOCATE PREPARE amap_collector_statement;

SET @amap_collector_ddl = (
  SELECT IF(COUNT(*) = 0,
    'ALTER TABLE `cloud_bill_records` ADD COLUMN `deduction_quantity` decimal(24,8) NOT NULL DEFAULT 0 COMMENT ''供应商明确返回的套餐或流量包抵扣量'' AFTER `free_quota`',
    'SELECT 1'
  ) FROM information_schema.columns
  WHERE table_schema = @amap_collector_schema AND table_name = 'cloud_bill_records' AND column_name = 'deduction_quantity'
);
PREPARE amap_collector_statement FROM @amap_collector_ddl;
EXECUTE amap_collector_statement;
DEALLOCATE PREPARE amap_collector_statement;

SET @amap_collector_ddl = (
  SELECT IF(COUNT(*) = 0,
    'ALTER TABLE `cloud_bill_records` ADD COLUMN `balance_amount` decimal(20,8) NOT NULL DEFAULT 0 COMMENT ''供应商明确返回的账户余额'' AFTER `deduction_quantity`',
    'SELECT 1'
  ) FROM information_schema.columns
  WHERE table_schema = @amap_collector_schema AND table_name = 'cloud_bill_records' AND column_name = 'balance_amount'
);
PREPARE amap_collector_statement FROM @amap_collector_ddl;
EXECUTE amap_collector_statement;
DEALLOCATE PREPARE amap_collector_statement;

SET @amap_collector_ddl = (
  SELECT IF(COUNT(*) = 0,
    'ALTER TABLE `cloud_bill_records` ADD COLUMN `package_name` varchar(255) DEFAULT NULL COMMENT ''供应商明确返回的套餐或流量包名称'' AFTER `balance_amount`',
    'SELECT 1'
  ) FROM information_schema.columns
  WHERE table_schema = @amap_collector_schema AND table_name = 'cloud_bill_records' AND column_name = 'package_name'
);
PREPARE amap_collector_statement FROM @amap_collector_ddl;
EXECUTE amap_collector_statement;
DEALLOCATE PREPARE amap_collector_statement;

SET @amap_collector_ddl = (
  SELECT IF(COUNT(*) = 0,
    'ALTER TABLE `cloud_bill_records` ADD COLUMN `cost_center` varchar(255) DEFAULT NULL COMMENT ''成本中心'' AFTER `project_name`',
    'SELECT 1'
  ) FROM information_schema.columns
  WHERE table_schema = @amap_collector_schema AND table_name = 'cloud_bill_records' AND column_name = 'cost_center'
);
PREPARE amap_collector_statement FROM @amap_collector_ddl;
EXECUTE amap_collector_statement;
DEALLOCATE PREPARE amap_collector_statement;

SET @amap_collector_ddl = (
  SELECT IF(COUNT(*) = 0,
    'ALTER TABLE `cloud_bill_records` ADD COLUMN `data_quality_status` varchar(32) DEFAULT NULL COMMENT ''数据完整性状态'' AFTER `cost_center`',
    'SELECT 1'
  ) FROM information_schema.columns
  WHERE table_schema = @amap_collector_schema AND table_name = 'cloud_bill_records' AND column_name = 'data_quality_status'
);
PREPARE amap_collector_statement FROM @amap_collector_ddl;
EXECUTE amap_collector_statement;
DEALLOCATE PREPARE amap_collector_statement;

SET @amap_collector_ddl = (
  SELECT IF(COUNT(*) = 0,
    'ALTER TABLE `cloud_bill_records` ADD COLUMN `data_quality_message` varchar(500) DEFAULT NULL COMMENT ''数据完整性说明'' AFTER `data_quality_status`',
    'SELECT 1'
  ) FROM information_schema.columns
  WHERE table_schema = @amap_collector_schema AND table_name = 'cloud_bill_records' AND column_name = 'data_quality_message'
);
PREPARE amap_collector_statement FROM @amap_collector_ddl;
EXECUTE amap_collector_statement;
DEALLOCATE PREPARE amap_collector_statement;

SET @amap_collector_ddl = (
  SELECT IF(COUNT(*) = 0,
    'ALTER TABLE `cloud_bill_records` ADD KEY `idx_cloud_bill_amap_source_month` (`amap_billing_source_id`, `billing_month`)',
    'SELECT 1'
  ) FROM information_schema.statistics
  WHERE table_schema = @amap_collector_schema AND table_name = 'cloud_bill_records' AND index_name = 'idx_cloud_bill_amap_source_month'
);
PREPARE amap_collector_statement FROM @amap_collector_ddl;
EXECUTE amap_collector_statement;
DEALLOCATE PREPARE amap_collector_statement;

SET @amap_collector_ddl = (
  SELECT IF(COUNT(*) = 0,
    'ALTER TABLE `cloud_bill_sync_jobs` ADD COLUMN `amap_billing_source_id` bigint unsigned NOT NULL DEFAULT 0 COMMENT ''高德费用数据源ID；云账号任务为0'' AFTER `cloud_account_id`',
    'SELECT 1'
  ) FROM information_schema.columns
  WHERE table_schema = @amap_collector_schema AND table_name = 'cloud_bill_sync_jobs' AND column_name = 'amap_billing_source_id'
);
PREPARE amap_collector_statement FROM @amap_collector_ddl;
EXECUTE amap_collector_statement;
DEALLOCATE PREPARE amap_collector_statement;

SET @amap_collector_ddl = (
  SELECT IF(COUNT(*) = 0,
    'ALTER TABLE `cloud_bill_sync_jobs` ADD KEY `idx_cloud_bill_sync_amap_source_month` (`amap_billing_source_id`, `billing_month`)',
    'SELECT 1'
  ) FROM information_schema.statistics
  WHERE table_schema = @amap_collector_schema AND table_name = 'cloud_bill_sync_jobs' AND index_name = 'idx_cloud_bill_sync_amap_source_month'
);
PREPARE amap_collector_statement FROM @amap_collector_ddl;
EXECUTE amap_collector_statement;
DEALLOCATE PREPARE amap_collector_statement;

SET @amap_collector_ddl = (
  SELECT IF(COUNT(*) = 0,
    'ALTER TABLE `cloud_bill_sync_tasks` ADD COLUMN `amap_billing_source_id` bigint unsigned NOT NULL DEFAULT 0 COMMENT ''高德费用数据源ID；云账号任务为0'' AFTER `cloud_account_id`',
    'SELECT 1'
  ) FROM information_schema.columns
  WHERE table_schema = @amap_collector_schema AND table_name = 'cloud_bill_sync_tasks' AND column_name = 'amap_billing_source_id'
);
PREPARE amap_collector_statement FROM @amap_collector_ddl;
EXECUTE amap_collector_statement;
DEALLOCATE PREPARE amap_collector_statement;

SET @amap_collector_ddl = (
  SELECT IF(COUNT(*) = 0,
    'ALTER TABLE `cloud_bill_sync_tasks` ADD KEY `idx_cloud_bill_sync_task_amap_source_month` (`amap_billing_source_id`, `billing_month`)',
    'SELECT 1'
  ) FROM information_schema.statistics
  WHERE table_schema = @amap_collector_schema AND table_name = 'cloud_bill_sync_tasks' AND index_name = 'idx_cloud_bill_sync_task_amap_source_month'
);
PREPARE amap_collector_statement FROM @amap_collector_ddl;
EXECUTE amap_collector_statement;
DEALLOCATE PREPARE amap_collector_statement;

SET @amap_collector_ddl = (
  SELECT IF(COUNT(*) = 0,
    'ALTER TABLE `amap_billing_sources` ADD COLUMN `last_probed_at` datetime(3) DEFAULT NULL COMMENT ''最近账单字段探测时间'' AFTER `last_sync_at`',
    'SELECT 1'
  ) FROM information_schema.columns
  WHERE table_schema = @amap_collector_schema AND table_name = 'amap_billing_sources' AND column_name = 'last_probed_at'
);
PREPARE amap_collector_statement FROM @amap_collector_ddl;
EXECUTE amap_collector_statement;
DEALLOCATE PREPARE amap_collector_statement;

SET @amap_collector_ddl = (
  SELECT IF(COUNT(*) = 0,
    'ALTER TABLE `amap_billing_sources` ADD COLUMN `last_probe_summary` varchar(1000) DEFAULT NULL COMMENT ''仅字段形态的探测摘要'' AFTER `last_probed_at`',
    'SELECT 1'
  ) FROM information_schema.columns
  WHERE table_schema = @amap_collector_schema AND table_name = 'amap_billing_sources' AND column_name = 'last_probe_summary'
);
PREPARE amap_collector_statement FROM @amap_collector_ddl;
EXECUTE amap_collector_statement;
DEALLOCATE PREPARE amap_collector_statement;

CREATE TABLE IF NOT EXISTS `amap_billing_sync_locks` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `amap_billing_source_id` bigint unsigned NOT NULL,
  `billing_month` char(7) NOT NULL,
  `lease_token` varchar(128) NOT NULL DEFAULT '',
  `lease_until` datetime(3) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_amap_bill_sync_lock_source_month` (`amap_billing_source_id`, `billing_month`),
  KEY `idx_amap_billing_sync_locks_deleted_at` (`deleted_at`),
  KEY `idx_amap_billing_sync_locks_lease_token` (`lease_token`),
  KEY `idx_amap_billing_sync_locks_lease_until` (`lease_until`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='高德费用源账期同步锁';
