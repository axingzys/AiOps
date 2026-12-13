-- 云费用自动同步：持久任务队列与账号账期租约

SET NAMES utf8mb4;
SET FOREIGN_KEY_CHECKS = 0;

CREATE TABLE IF NOT EXISTS `cloud_bill_sync_tasks` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `run_key` varchar(191) NOT NULL COMMENT '调度幂等键',
  `cloud_account_id` bigint unsigned NOT NULL COMMENT '关联云账号ID',
  `provider` varchar(32) NOT NULL COMMENT 'aliyun/tencent',
  `billing_month` char(7) NOT NULL COMMENT '账期 YYYY-MM',
  `task_type` varchar(32) NOT NULL COMMENT 'daily_current/monthly_reconcile',
  `scheduled_at` datetime(3) NOT NULL COMMENT '计划执行时间',
  `status` varchar(32) NOT NULL COMMENT 'pending/running/retry_wait/success/failed/skipped',
  `attempt` int unsigned NOT NULL DEFAULT 0 COMMENT '已领取执行次数',
  `max_attempts` int unsigned NOT NULL DEFAULT 3 COMMENT '最大执行次数',
  `next_run_at` datetime(3) DEFAULT NULL COMMENT '下次可执行时间',
  `lease_token` varchar(128) DEFAULT NULL COMMENT '任务领取租约令牌',
  `lease_until` datetime(3) DEFAULT NULL COMMENT '任务租约到期时间',
  `last_job_id` bigint unsigned DEFAULT NULL COMMENT '最近一次云费用同步审计任务ID',
  `last_error_class` varchar(64) DEFAULT NULL COMMENT '最近错误分类',
  `last_error` varchar(1000) DEFAULT NULL COMMENT '最近错误摘要（不记录密钥）',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_cloud_bill_sync_task_run_key` (`run_key`),
  KEY `idx_cloud_bill_sync_tasks_deleted_at` (`deleted_at`),
  KEY `idx_cloud_bill_sync_task_account_month` (`cloud_account_id`, `billing_month`),
  KEY `idx_cloud_bill_sync_task_provider_month` (`provider`, `billing_month`),
  KEY `idx_cloud_bill_sync_task_due` (`status`, `next_run_at`),
  KEY `idx_cloud_bill_sync_task_lease` (`lease_until`),
  KEY `idx_cloud_bill_sync_tasks_task_type` (`task_type`),
  KEY `idx_cloud_bill_sync_tasks_scheduled_at` (`scheduled_at`),
  KEY `idx_cloud_bill_sync_tasks_last_job_id` (`last_job_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='云费用自动同步任务';

CREATE TABLE IF NOT EXISTS `cloud_bill_sync_locks` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `cloud_account_id` bigint unsigned NOT NULL COMMENT '关联云账号ID',
  `billing_month` char(7) NOT NULL COMMENT '账期 YYYY-MM',
  `lease_token` varchar(128) NOT NULL DEFAULT '' COMMENT '账号账期锁租约令牌',
  `lease_until` datetime(3) DEFAULT NULL COMMENT '账号账期锁租约到期时间',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_cloud_bill_sync_lock_account_month` (`cloud_account_id`, `billing_month`),
  KEY `idx_cloud_bill_sync_locks_deleted_at` (`deleted_at`),
  KEY `idx_cloud_bill_sync_locks_lease_until` (`lease_until`),
  KEY `idx_cloud_bill_sync_locks_lease_token` (`lease_token`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='云费用账号账期同步锁';

SET FOREIGN_KEY_CHECKS = 1;
