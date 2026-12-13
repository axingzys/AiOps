-- 阿里云 OSS 账单详单来源与导入审计。
-- 本迁移不会创建 Bucket、不会创建或修改阿里云账单订阅，也不保存 OSS 独立密钥。

SET NAMES utf8mb4;
SET FOREIGN_KEY_CHECKS = 0;

-- MySQL 8.0 does not accept ADD COLUMN / CREATE INDEX IF NOT EXISTS. These
-- guarded statements work both before and after GORM AutoMigrate.
SET @aliyun_oss_schema = DATABASE();

-- A content key lets failed/skipped imports be recorded as new attempts while
-- retaining a clean successful file as idempotent. The guard also supports an
-- early development deployment that created the table before this column.
SET @aliyun_oss_ddl = (SELECT IF(
  EXISTS(SELECT 1 FROM information_schema.tables WHERE table_schema = @aliyun_oss_schema AND table_name = 'aliyun_bill_oss_imports')
  AND NOT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema = @aliyun_oss_schema AND table_name = 'aliyun_bill_oss_imports' AND column_name = 'content_key'),
  'ALTER TABLE `aliyun_bill_oss_imports` ADD COLUMN `content_key` char(64) NOT NULL DEFAULT '''' COMMENT ''对象版本与内容键'' AFTER `billing_month`',
  'SELECT 1'
));
PREPARE aliyun_oss_statement FROM @aliyun_oss_ddl; EXECUTE aliyun_oss_statement; DEALLOCATE PREPARE aliyun_oss_statement;

SET @aliyun_oss_ddl = (SELECT IF(COUNT(*) = 0, 'ALTER TABLE `aliyun_bill_detail_stages` ADD COLUMN `billing_item` varchar(255) DEFAULT NULL COMMENT ''计费项名称'' AFTER `product_type`', 'SELECT 1') FROM information_schema.columns WHERE table_schema = @aliyun_oss_schema AND table_name = 'aliyun_bill_detail_stages' AND column_name = 'billing_item');
PREPARE aliyun_oss_statement FROM @aliyun_oss_ddl; EXECUTE aliyun_oss_statement; DEALLOCATE PREPARE aliyun_oss_statement;
SET @aliyun_oss_ddl = (SELECT IF(COUNT(*) = 0, 'ALTER TABLE `aliyun_bill_detail_stages` ADD COLUMN `billing_item_code` varchar(255) DEFAULT NULL COMMENT ''计费项编码'' AFTER `billing_item`', 'SELECT 1') FROM information_schema.columns WHERE table_schema = @aliyun_oss_schema AND table_name = 'aliyun_bill_detail_stages' AND column_name = 'billing_item_code');
PREPARE aliyun_oss_statement FROM @aliyun_oss_ddl; EXECUTE aliyun_oss_statement; DEALLOCATE PREPARE aliyun_oss_statement;
SET @aliyun_oss_ddl = (SELECT IF(COUNT(*) = 0, 'ALTER TABLE `aliyun_bill_detail_stages` ADD COLUMN `payment_mode` varchar(100) DEFAULT NULL COMMENT ''付费方式'' AFTER `billing_item_code`', 'SELECT 1') FROM information_schema.columns WHERE table_schema = @aliyun_oss_schema AND table_name = 'aliyun_bill_detail_stages' AND column_name = 'payment_mode');
PREPARE aliyun_oss_statement FROM @aliyun_oss_ddl; EXECUTE aliyun_oss_statement; DEALLOCATE PREPARE aliyun_oss_statement;
SET @aliyun_oss_ddl = (SELECT IF(COUNT(*) = 0, 'ALTER TABLE `aliyun_bill_detail_stages` ADD COLUMN `oss_import_id` bigint unsigned DEFAULT NULL COMMENT ''OSS 文件导入审计ID'' AFTER `payment_mode`', 'SELECT 1') FROM information_schema.columns WHERE table_schema = @aliyun_oss_schema AND table_name = 'aliyun_bill_detail_stages' AND column_name = 'oss_import_id');
PREPARE aliyun_oss_statement FROM @aliyun_oss_ddl; EXECUTE aliyun_oss_statement; DEALLOCATE PREPARE aliyun_oss_statement;
SET @aliyun_oss_ddl = (SELECT IF(COUNT(*) = 0, 'ALTER TABLE `aliyun_bill_detail_stages` ADD COLUMN `source_object_key` varchar(1024) DEFAULT NULL COMMENT ''OSS 对象键'' AFTER `oss_import_id`', 'SELECT 1') FROM information_schema.columns WHERE table_schema = @aliyun_oss_schema AND table_name = 'aliyun_bill_detail_stages' AND column_name = 'source_object_key');
PREPARE aliyun_oss_statement FROM @aliyun_oss_ddl; EXECUTE aliyun_oss_statement; DEALLOCATE PREPARE aliyun_oss_statement;
SET @aliyun_oss_ddl = (SELECT IF(COUNT(*) = 0, 'ALTER TABLE `aliyun_bill_detail_stages` ADD COLUMN `source_object_etag` varchar(255) DEFAULT NULL COMMENT ''OSS 对象 ETag'' AFTER `source_object_key`', 'SELECT 1') FROM information_schema.columns WHERE table_schema = @aliyun_oss_schema AND table_name = 'aliyun_bill_detail_stages' AND column_name = 'source_object_etag');
PREPARE aliyun_oss_statement FROM @aliyun_oss_ddl; EXECUTE aliyun_oss_statement; DEALLOCATE PREPARE aliyun_oss_statement;
SET @aliyun_oss_ddl = (SELECT IF(COUNT(*) = 0, 'ALTER TABLE `aliyun_bill_detail_stages` ADD COLUMN `source_line_number` int DEFAULT NULL COMMENT ''CSV 来源行号'' AFTER `source_object_etag`', 'SELECT 1') FROM information_schema.columns WHERE table_schema = @aliyun_oss_schema AND table_name = 'aliyun_bill_detail_stages' AND column_name = 'source_line_number');
PREPARE aliyun_oss_statement FROM @aliyun_oss_ddl; EXECUTE aliyun_oss_statement; DEALLOCATE PREPARE aliyun_oss_statement;
SET @aliyun_oss_ddl = (SELECT IF(COUNT(*) = 0, 'ALTER TABLE `aliyun_bill_detail_stages` ADD COLUMN `source_line_key` char(64) DEFAULT NULL COMMENT ''OSS 来源行稳定键'' AFTER `source_line_number`', 'SELECT 1') FROM information_schema.columns WHERE table_schema = @aliyun_oss_schema AND table_name = 'aliyun_bill_detail_stages' AND column_name = 'source_line_key');
PREPARE aliyun_oss_statement FROM @aliyun_oss_ddl; EXECUTE aliyun_oss_statement; DEALLOCATE PREPARE aliyun_oss_statement;
SET @aliyun_oss_ddl = (SELECT IF(COUNT(*) = 0, 'ALTER TABLE `aliyun_bill_detail_stages` ADD COLUMN `source_account_uid` varchar(64) DEFAULT NULL COMMENT ''文件中的资源购买账号 UID'' AFTER `source_line_key`', 'SELECT 1') FROM information_schema.columns WHERE table_schema = @aliyun_oss_schema AND table_name = 'aliyun_bill_detail_stages' AND column_name = 'source_account_uid');
PREPARE aliyun_oss_statement FROM @aliyun_oss_ddl; EXECUTE aliyun_oss_statement; DEALLOCATE PREPARE aliyun_oss_statement;

SET @aliyun_oss_ddl = (SELECT IF(COUNT(*) = 0, 'CREATE INDEX `idx_aliyun_bill_detail_oss_import` ON `aliyun_bill_detail_stages` (`oss_import_id`)', 'SELECT 1') FROM information_schema.statistics WHERE table_schema = @aliyun_oss_schema AND table_name = 'aliyun_bill_detail_stages' AND index_name = 'idx_aliyun_bill_detail_oss_import');
PREPARE aliyun_oss_statement FROM @aliyun_oss_ddl; EXECUTE aliyun_oss_statement; DEALLOCATE PREPARE aliyun_oss_statement;
SET @aliyun_oss_ddl = (SELECT IF(COUNT(*) = 0, 'CREATE INDEX `idx_aliyun_bill_detail_source_line_key` ON `aliyun_bill_detail_stages` (`source_line_key`)', 'SELECT 1') FROM information_schema.statistics WHERE table_schema = @aliyun_oss_schema AND table_name = 'aliyun_bill_detail_stages' AND index_name = 'idx_aliyun_bill_detail_source_line_key');
PREPARE aliyun_oss_statement FROM @aliyun_oss_ddl; EXECUTE aliyun_oss_statement; DEALLOCATE PREPARE aliyun_oss_statement;
SET @aliyun_oss_ddl = (SELECT IF(COUNT(*) = 0, 'CREATE INDEX `idx_aliyun_bill_detail_source_account_uid` ON `aliyun_bill_detail_stages` (`source_account_uid`)', 'SELECT 1') FROM information_schema.statistics WHERE table_schema = @aliyun_oss_schema AND table_name = 'aliyun_bill_detail_stages' AND index_name = 'idx_aliyun_bill_detail_source_account_uid');
PREPARE aliyun_oss_statement FROM @aliyun_oss_ddl; EXECUTE aliyun_oss_statement; DEALLOCATE PREPARE aliyun_oss_statement;

CREATE TABLE IF NOT EXISTS `aliyun_bill_oss_sources` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `name` varchar(100) NOT NULL COMMENT '来源名称',
  `reader_cloud_account_id` bigint unsigned NOT NULL COMMENT '用于只读访问 OSS 的阿里云账号ID',
  `target_cloud_account_id` bigint unsigned NOT NULL COMMENT '需要回填时间字段的阿里云账号ID',
  `expected_account_uid` varchar(64) NOT NULL COMMENT '文件中资源购买账号 UID',
  `bucket` varchar(255) NOT NULL COMMENT '已存在的 OSS Bucket',
  `endpoint` varchar(255) NOT NULL COMMENT 'HTTPS OSS Endpoint',
  `path_prefix` varchar(1024) DEFAULT NULL COMMENT '只读目录前缀',
  `file_format` varchar(64) NOT NULL COMMENT 'v2_consume_detail/legacy_instance_detail',
  `enabled` tinyint(1) NOT NULL DEFAULT 1 COMMENT '是否启用',
  `last_scanned_at` datetime(3) DEFAULT NULL,
  `last_imported_at` datetime(3) DEFAULT NULL,
  `last_error` varchar(1000) DEFAULT NULL,
  PRIMARY KEY (`id`),
  KEY `idx_aliyun_bill_oss_sources_deleted_at` (`deleted_at`),
  KEY `idx_aliyun_bill_oss_source_reader` (`reader_cloud_account_id`),
  KEY `idx_aliyun_bill_oss_source_target` (`target_cloud_account_id`),
  KEY `idx_aliyun_bill_oss_sources_enabled` (`enabled`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='阿里云 OSS 账单详单只读来源';

CREATE TABLE IF NOT EXISTS `aliyun_bill_oss_imports` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `source_id` bigint unsigned NOT NULL COMMENT 'OSS 账单来源ID',
  `cloud_account_id` bigint unsigned NOT NULL COMMENT '目标阿里云账号ID',
  `billing_month` char(7) NOT NULL COMMENT '账期 YYYY-MM',
  `content_key` char(64) NOT NULL COMMENT '来源+对象版本+内容稳定键',
  `import_key` char(64) NOT NULL COMMENT '来源+对象版本+内容摘要稳定键',
  `object_key` varchar(1024) NOT NULL COMMENT 'OSS 对象键',
  `object_etag` varchar(255) DEFAULT NULL,
  `object_version_id` varchar(255) DEFAULT NULL,
  `content_sha256` char(64) DEFAULT NULL,
  `file_format` varchar(64) NOT NULL,
  `status` varchar(32) NOT NULL,
  `started_at` datetime(3) NOT NULL,
  `finished_at` datetime(3) DEFAULT NULL,
  `file_count` int NOT NULL DEFAULT 0,
  `line_count` int NOT NULL DEFAULT 0,
  `parsed_count` int NOT NULL DEFAULT 0,
  `staged_count` int NOT NULL DEFAULT 0,
  `validated_count` int NOT NULL DEFAULT 0,
  `rejected_count` int NOT NULL DEFAULT 0,
  `matched_count` int NOT NULL DEFAULT 0,
  `applied_count` int NOT NULL DEFAULT 0,
  `already_present_count` int NOT NULL DEFAULT 0,
  `unmatched_count` int NOT NULL DEFAULT 0,
  `ambiguous_count` int NOT NULL DEFAULT 0,
  `error_message` varchar(1000) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_aliyun_bill_oss_import_key` (`import_key`),
  KEY `idx_aliyun_bill_oss_imports_deleted_at` (`deleted_at`),
  KEY `idx_aliyun_bill_oss_import_source_month` (`source_id`, `billing_month`),
  KEY `idx_aliyun_bill_oss_import_account_month` (`cloud_account_id`, `billing_month`),
  KEY `idx_aliyun_bill_oss_import_content_key` (`content_key`),
  KEY `idx_aliyun_bill_oss_imports_status` (`status`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='阿里云 OSS 账单文件导入审计';

SET @aliyun_oss_ddl = (SELECT IF(COUNT(*) = 0, 'CREATE INDEX `idx_aliyun_bill_oss_import_content_key` ON `aliyun_bill_oss_imports` (`content_key`)', 'SELECT 1') FROM information_schema.statistics WHERE table_schema = @aliyun_oss_schema AND table_name = 'aliyun_bill_oss_imports' AND index_name = 'idx_aliyun_bill_oss_import_content_key');
PREPARE aliyun_oss_statement FROM @aliyun_oss_ddl; EXECUTE aliyun_oss_statement; DEALLOCATE PREPARE aliyun_oss_statement;

-- OSS source configuration can exercise an existing cloud account's OSS read
-- permission, so it is deliberately a separate administrator-granted button
-- permission rather than part of the ordinary billing-sync capability.
INSERT INTO `sys_menu` (`name`, `code`, `type`, `parent_id`, `path`, `component`, `icon`, `sort`, `visible`, `status`, `created_at`, `updated_at`)
SELECT '管理 OSS 账单详单', 'asset:billing:oss-detail', 3, m.id, '', '', '', 1004, 0, 1, NOW(), NOW()
FROM `sys_menu` m
WHERE m.code = 'asset_cloud_billing'
  AND m.deleted_at IS NULL
  AND NOT EXISTS (
    SELECT 1 FROM `sys_menu` existing
    WHERE existing.code = 'asset:billing:oss-detail' AND existing.deleted_at IS NULL
  );

INSERT IGNORE INTO `sys_role_menu` (`role_id`, `menu_id`)
SELECT r.id, m.id
FROM `sys_role` r
JOIN `sys_menu` m ON m.code = 'asset:billing:oss-detail' AND m.deleted_at IS NULL
WHERE r.code = 'admin' AND r.deleted_at IS NULL;

SET FOREIGN_KEY_CHECKS = 1;
