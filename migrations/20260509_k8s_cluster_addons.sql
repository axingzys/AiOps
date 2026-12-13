-- Kubernetes add-on center phase 1.
-- Creates current add-on state and async task tables for cluster-scoped add-ons.

SET NAMES utf8mb4;
SET FOREIGN_KEY_CHECKS = 0;

CREATE TABLE IF NOT EXISTS `k8s_cluster_addons` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT,
  `cluster_id` bigint unsigned NOT NULL COMMENT '集群ID',
  `addon_key` varchar(80) NOT NULL COMMENT '套件Key，如 monitoring/cloudtty',
  `display_name` varchar(100) NOT NULL COMMENT '套件名称',
  `mode` varchar(40) NOT NULL DEFAULT '' COMMENT '接入模式 realtime/external/managed',
  `status` varchar(40) NOT NULL DEFAULT 'Unknown' COMMENT '套件状态',
  `namespace` varchar(100) DEFAULT NULL COMMENT '安装命名空间',
  `version` varchar(80) DEFAULT NULL COMMENT '套件版本',
  `addon_version` varchar(80) DEFAULT NULL COMMENT '套件模板版本',
  `manifest_revision` varchar(120) DEFAULT NULL COMMENT '清单版本或生成版本',
  `component_versions_json` json DEFAULT NULL COMMENT '组件版本，如 Prometheus/node-exporter/kube-state-metrics',
  `config_json` json DEFAULT NULL COMMENT '非敏感套件配置',
  `secret_ref` varchar(160) DEFAULT NULL COMMENT '敏感凭据引用，不保存明文密钥',
  `summary_json` json DEFAULT NULL COMMENT '最近探测摘要',
  `applied_resources_json` json DEFAULT NULL COMMENT 'OpsHub已应用资源摘要，含kind/namespace/name/uid/hash',
  `last_applied_hash` varchar(128) DEFAULT NULL COMMENT '最近一次应用清单hash',
  `field_manager` varchar(80) DEFAULT 'opshub-addon-controller' COMMENT 'Server-Side Apply field manager',
  `last_detected_at` datetime(3) DEFAULT NULL COMMENT '最近探测时间',
  `installed_by` bigint unsigned DEFAULT 0 COMMENT '安装人',
  `created_at` datetime(3) NOT NULL,
  `updated_at` datetime(3) NOT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_k8s_cluster_addon` (`cluster_id`, `addon_key`),
  KEY `idx_k8s_cluster_addons_cluster` (`cluster_id`),
  KEY `idx_k8s_cluster_addons_status` (`status`),
  KEY `idx_k8s_cluster_addons_secret_ref` (`secret_ref`),
  KEY `idx_k8s_cluster_addons_deleted_at` (`deleted_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='Kubernetes集群套件配置';

CREATE TABLE IF NOT EXISTS `k8s_cluster_addon_tasks` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT,
  `task_id` varchar(120) NOT NULL COMMENT '任务ID',
  `cluster_id` bigint unsigned NOT NULL COMMENT '集群ID',
  `addon_key` varchar(80) NOT NULL COMMENT '套件Key',
  `action` varchar(40) NOT NULL COMMENT 'detect/bind/unbind/install/upgrade/disable/enable/uninstall/drift_check/cleanup/test_connection',
  `request_id` varchar(120) DEFAULT NULL COMMENT '请求ID，用于链路追踪',
  `idempotency_key` varchar(120) DEFAULT NULL COMMENT '幂等键，防止重复点击或请求重放；空值必须保存为NULL',
  `status` varchar(40) NOT NULL DEFAULT 'Pending' COMMENT '任务状态',
  `percent` int NOT NULL DEFAULT 0 COMMENT '进度',
  `current_step` varchar(80) DEFAULT NULL COMMENT '当前步骤',
  `steps_json` json DEFAULT NULL COMMENT '步骤详情',
  `logs_summary_json` json DEFAULT NULL COMMENT '最近日志摘要，只保留最近N条',
  `full_log_ref` varchar(200) DEFAULT NULL COMMENT '完整日志引用，可指向对象存储或日志系统',
  `error_message` text COMMENT '错误信息',
  `operator_id` bigint unsigned DEFAULT 0 COMMENT '操作人ID',
  `operator_name` varchar(100) DEFAULT NULL COMMENT '操作人',
  `started_at` datetime(3) DEFAULT NULL COMMENT '开始时间',
  `finished_at` datetime(3) DEFAULT NULL COMMENT '结束时间',
  `created_at` datetime(3) NOT NULL,
  `updated_at` datetime(3) NOT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_k8s_cluster_addon_tasks_task_id` (`task_id`),
  UNIQUE KEY `uk_k8s_addon_tasks_idempotency` (`cluster_id`, `addon_key`, `idempotency_key`),
  KEY `idx_k8s_cluster_addon_tasks_request_id` (`request_id`),
  KEY `idx_k8s_cluster_addon_tasks_cluster` (`cluster_id`),
  KEY `idx_k8s_cluster_addon_tasks_addon` (`addon_key`),
  KEY `idx_k8s_cluster_addon_tasks_status` (`status`),
  KEY `idx_k8s_cluster_addon_tasks_deleted_at` (`deleted_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='Kubernetes集群套件任务';

SET FOREIGN_KEY_CHECKS = 1;

-- Down migration, if the phase 1 tables must be removed before production use:
-- DROP TABLE IF EXISTS `k8s_cluster_addon_tasks`;
-- DROP TABLE IF EXISTS `k8s_cluster_addons`;
