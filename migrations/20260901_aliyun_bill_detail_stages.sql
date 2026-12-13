-- 阿里云详单补充暂存区：与 cloud_bill_records 快照完全隔离。
-- 本表只保存来源、时间字段和校验状态；不保存云密钥，也不修改费用金额。

SET NAMES utf8mb4;
SET FOREIGN_KEY_CHECKS = 0;

CREATE TABLE IF NOT EXISTS `aliyun_bill_detail_stages` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `cloud_account_id` bigint unsigned NOT NULL COMMENT '关联阿里云账号ID',
  `billing_month` char(7) NOT NULL COMMENT '账期 YYYY-MM',
  `source_type` varchar(32) NOT NULL COMMENT 'query_bill/order_detail/oss_detail_file',
  `source_key` char(64) NOT NULL COMMENT '账号+账期+来源+稳定记录标识 SHA-256',
  `provider_record_id` varchar(255) NOT NULL COMMENT '云厂商稳定记录标识，不使用分页序号',
  `order_id` varchar(255) DEFAULT NULL COMMENT '阿里云订单ID',
  `sub_order_id` varchar(255) DEFAULT NULL COMMENT '阿里云子订单ID',
  `payment_transaction_id` varchar(255) DEFAULT NULL COMMENT '支付流水ID',
  `resource_id` varchar(255) DEFAULT NULL COMMENT '资源实例ID',
  `product_code` varchar(100) DEFAULT NULL COMMENT '产品编码',
  `product_type` varchar(255) DEFAULT NULL COMMENT '产品类型',
  `period_kind` varchar(32) NOT NULL COMMENT 'billing_usage/service',
  `payment_time` varchar(40) DEFAULT NULL COMMENT '厂商返回的订单扣费时间',
  `usage_start_time` varchar(40) DEFAULT NULL COMMENT '账单使用期或服务期起点',
  `usage_end_time` varchar(40) DEFAULT NULL COMMENT '账单使用期或服务期终点',
  `service_period` varchar(255) DEFAULT NULL COMMENT '厂商原始服务周期文本',
  `service_period_unit` varchar(32) DEFAULT NULL COMMENT '厂商原始服务周期单位',
  `provider_request_id` varchar(255) DEFAULT NULL COMMENT '厂商请求追踪ID',
  `payload_sha256` char(64) DEFAULT NULL COMMENT '原始详单负载摘要',
  `raw_payload` longtext COMMENT '原始详单负载，不包含访问密钥',
  `observed_at` datetime(3) NOT NULL COMMENT '采集时间',
  `validation_status` varchar(32) NOT NULL COMMENT 'staged/validated/rejected',
  `validation_error` varchar(1000) DEFAULT NULL COMMENT '本地校验错误摘要',
  `validated_at` datetime(3) DEFAULT NULL COMMENT '最近校验时间',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_aliyun_bill_detail_source_key` (`source_key`),
  KEY `idx_aliyun_bill_detail_stages_deleted_at` (`deleted_at`),
  KEY `idx_aliyun_bill_detail_scope` (`cloud_account_id`, `billing_month`, `source_type`),
  KEY `idx_aliyun_bill_detail_identity` (`cloud_account_id`, `billing_month`, `provider_record_id`, `sub_order_id`),
  KEY `idx_aliyun_bill_detail_order_id` (`order_id`),
  KEY `idx_aliyun_bill_detail_payment_transaction_id` (`payment_transaction_id`),
  KEY `idx_aliyun_bill_detail_resource_id` (`resource_id`),
  KEY `idx_aliyun_bill_detail_product_code` (`product_code`),
  KEY `idx_aliyun_bill_detail_payment_time` (`payment_time`),
  KEY `idx_aliyun_bill_detail_payload_sha256` (`payload_sha256`),
  KEY `idx_aliyun_bill_detail_observed_at` (`observed_at`),
  KEY `idx_aliyun_bill_detail_validation_status` (`validation_status`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='阿里云账单详单补充暂存区';

SET FOREIGN_KEY_CHECKS = 1;
