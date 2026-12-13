-- 云费用管理：阿里云 / 腾讯云资源账单本地快照、同步审计与菜单权限

SET NAMES utf8mb4;
SET FOREIGN_KEY_CHECKS = 0;

CREATE TABLE IF NOT EXISTS `cloud_bill_records` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `cloud_account_id` bigint unsigned NOT NULL COMMENT '关联云账号ID',
  `provider` varchar(32) NOT NULL COMMENT 'aliyun/tencent',
  `billing_month` char(7) NOT NULL COMMENT '账期 YYYY-MM',
  `billing_date` char(10) DEFAULT NULL COMMENT '账单日期',
  `payment_time` varchar(40) NOT NULL DEFAULT '' COMMENT '云厂商结算扣费时间',
  `provider_record_id` varchar(255) NOT NULL DEFAULT '' COMMENT '云厂商稳定账单记录标识',
  `sub_order_id` varchar(255) NOT NULL DEFAULT '' COMMENT '云厂商子订单标识',
  `record_key` char(64) NOT NULL COMMENT '标准化账单唯一键',
  `source_record_id` varchar(255) DEFAULT NULL COMMENT '云厂商源记录标识',
  `product_code` varchar(100) DEFAULT NULL,
  `product_name` varchar(255) DEFAULT NULL,
  `product_type` varchar(255) DEFAULT NULL,
  `region` varchar(100) DEFAULT NULL,
  `region_name` varchar(255) DEFAULT NULL,
  `resource_id` varchar(255) DEFAULT NULL,
  `resource_name` varchar(255) DEFAULT NULL,
  `billing_item` varchar(255) DEFAULT NULL,
  `payment_mode` varchar(100) DEFAULT NULL,
  `charge_type` varchar(255) DEFAULT NULL,
  `project_name` varchar(255) DEFAULT NULL,
  `currency` varchar(16) NOT NULL DEFAULT 'CNY',
  `amount` decimal(20,8) NOT NULL DEFAULT 0,
  `original_amount` decimal(20,8) NOT NULL DEFAULT 0,
  `discount_amount` decimal(20,8) NOT NULL DEFAULT 0,
  `cash_amount` decimal(20,8) NOT NULL DEFAULT 0,
  `usage_start_time` varchar(40) DEFAULT NULL,
  `usage_end_time` varchar(40) DEFAULT NULL,
  `service_period` varchar(64) DEFAULT NULL COMMENT '云厂商声明的服务时长',
  `service_period_unit` varchar(32) DEFAULT NULL COMMENT '服务时长单位',
  `host_id` bigint unsigned DEFAULT NULL COMMENT '已关联的平台主机ID',
  `raw_payload` longtext COMMENT '云厂商原始记录，仅用于审计排障',
  `synced_at` datetime(3) NOT NULL COMMENT '最近同步时间',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_cloud_bill_record_key` (`record_key`),
  KEY `idx_cloud_bill_records_deleted_at` (`deleted_at`),
  KEY `idx_cloud_bill_account_month` (`cloud_account_id`, `billing_month`),
  KEY `idx_cloud_bill_provider_month` (`provider`, `billing_month`),
  KEY `idx_cloud_bill_records_billing_date` (`billing_date`),
  KEY `idx_cloud_bill_records_payment_time` (`payment_time`),
  KEY `idx_cloud_bill_records_provider_record_id` (`provider_record_id`),
  KEY `idx_cloud_bill_records_sub_order_id` (`sub_order_id`),
  KEY `idx_cloud_bill_records_source_record_id` (`source_record_id`),
  KEY `idx_cloud_bill_records_product_code` (`product_code`),
  KEY `idx_cloud_bill_records_product_name` (`product_name`),
  KEY `idx_cloud_bill_records_region` (`region`),
  KEY `idx_cloud_bill_records_resource_id` (`resource_id`),
  KEY `idx_cloud_bill_records_payment_mode` (`payment_mode`),
  KEY `idx_cloud_bill_records_host_id` (`host_id`),
  KEY `idx_cloud_bill_records_synced_at` (`synced_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='云资源账单快照';

CREATE TABLE IF NOT EXISTS `cloud_bill_sync_jobs` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `cloud_account_id` bigint unsigned NOT NULL COMMENT '关联云账号ID',
  `provider` varchar(32) NOT NULL COMMENT 'aliyun/tencent',
  `billing_month` char(7) NOT NULL COMMENT '账期 YYYY-MM',
  `trigger_type` varchar(32) NOT NULL COMMENT 'manual/scheduled',
  `status` varchar(32) NOT NULL COMMENT 'running/success/failed',
  `record_count` bigint NOT NULL DEFAULT 0,
  `started_at` datetime(3) NOT NULL,
  `finished_at` datetime(3) DEFAULT NULL,
  `error_message` varchar(1000) DEFAULT NULL,
  `request_id` varchar(255) DEFAULT NULL,
  PRIMARY KEY (`id`),
  KEY `idx_cloud_bill_sync_jobs_deleted_at` (`deleted_at`),
  KEY `idx_cloud_bill_sync_account_month` (`cloud_account_id`, `billing_month`),
  KEY `idx_cloud_bill_sync_jobs_provider` (`provider`),
  KEY `idx_cloud_bill_sync_jobs_status` (`status`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='云费用同步任务';

-- 菜单和权限。采用 NOT EXISTS 以兼容历史库中 sys_menu 的软删除联合唯一键。
INSERT INTO `sys_menu` (`name`, `code`, `type`, `parent_id`, `path`, `component`, `icon`, `sort`, `visible`, `status`, `created_at`, `updated_at`)
SELECT '云费用管理', 'asset_cloud_billing', 2, m.id, '/asset/cloud-billing', 'asset/CloudBilling', 'Money', 10, 1, 1, NOW(), NOW()
FROM `sys_menu` m
WHERE m.code = 'asset-management'
  AND m.deleted_at IS NULL
  AND NOT EXISTS (
    SELECT 1 FROM `sys_menu` existing
    WHERE existing.code = 'asset_cloud_billing' AND existing.deleted_at IS NULL
  );

INSERT INTO `sys_menu` (`name`, `code`, `type`, `parent_id`, `path`, `component`, `icon`, `sort`, `visible`, `status`, `created_at`, `updated_at`)
SELECT '查看云费用', 'asset:billing:view', 3, m.id, '', '', '', 1001, 0, 1, NOW(), NOW()
FROM `sys_menu` m
WHERE m.code = 'asset_cloud_billing'
  AND m.deleted_at IS NULL
  AND NOT EXISTS (
    SELECT 1 FROM `sys_menu` existing
    WHERE existing.code = 'asset:billing:view' AND existing.deleted_at IS NULL
  );

INSERT INTO `sys_menu` (`name`, `code`, `type`, `parent_id`, `path`, `component`, `icon`, `sort`, `visible`, `status`, `created_at`, `updated_at`)
SELECT '同步云费用', 'asset:billing:sync', 3, m.id, '', '', '', 1002, 0, 1, NOW(), NOW()
FROM `sys_menu` m
WHERE m.code = 'asset_cloud_billing'
  AND m.deleted_at IS NULL
  AND NOT EXISTS (
    SELECT 1 FROM `sys_menu` existing
    WHERE existing.code = 'asset:billing:sync' AND existing.deleted_at IS NULL
  );

INSERT INTO `sys_menu` (`name`, `code`, `type`, `parent_id`, `path`, `component`, `icon`, `sort`, `visible`, `status`, `created_at`, `updated_at`)
SELECT '导出云费用', 'asset:billing:export', 3, m.id, '', '', '', 1003, 0, 1, NOW(), NOW()
FROM `sys_menu` m
WHERE m.code = 'asset_cloud_billing'
  AND m.deleted_at IS NULL
  AND NOT EXISTS (
    SELECT 1 FROM `sys_menu` existing
    WHERE existing.code = 'asset:billing:export' AND existing.deleted_at IS NULL
  );

INSERT IGNORE INTO `sys_role_menu` (`role_id`, `menu_id`)
SELECT r.id, m.id
FROM `sys_role` r
JOIN `sys_menu` m ON m.code IN ('asset_cloud_billing', 'asset:billing:view', 'asset:billing:sync', 'asset:billing:export')
  AND m.deleted_at IS NULL
WHERE r.code = 'admin' AND r.deleted_at IS NULL;

SET FOREIGN_KEY_CHECKS = 1;
