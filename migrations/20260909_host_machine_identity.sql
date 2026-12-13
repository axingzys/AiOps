-- 主机资源形态第二阶段：识别证据、人工锁定/冲突与虚拟化宿主映射。

ALTER TABLE `hosts`
  ADD COLUMN `machine_type_locked` tinyint(1) NOT NULL DEFAULT 0 COMMENT '是否锁定人工判定' AFTER `machine_type_source`,
  ADD COLUMN `machine_type_confidence` int NOT NULL DEFAULT 0 COMMENT '形态判定置信度0-100' AFTER `machine_type_locked`,
  ADD COLUMN `machine_type_detected_at` datetime(3) DEFAULT NULL COMMENT '最近形态判定时间' AFTER `machine_type_confidence`,
  ADD COLUMN `machine_type_evidence` text COMMENT '最近形态判定证据JSON' AFTER `machine_type_detected_at`,
  ADD COLUMN `machine_type_conflict` tinyint(1) NOT NULL DEFAULT 0 COMMENT '自动证据是否与当前判定冲突' AFTER `machine_type_evidence`,
  ADD COLUMN `machine_type_conflict_message` varchar(500) DEFAULT NULL COMMENT '形态判定冲突说明' AFTER `machine_type_conflict`,
  ADD COLUMN `virtualization_vendor` varchar(64) DEFAULT NULL COMMENT '虚拟化厂商或技术' AFTER `machine_type_conflict_message`,
  ADD KEY `idx_hosts_machine_type_locked` (`machine_type_locked`),
  ADD KEY `idx_hosts_machine_type_conflict` (`machine_type_conflict`);

ALTER TABLE `asset_host_inventory`
  ADD COLUMN `machine_identity_json` json DEFAULT NULL COMMENT '机器形态识别证据' AFTER `config_summary_json`;

ALTER TABLE `virtualization_hosts`
  ADD COLUMN `asset_host_id` bigint unsigned NOT NULL DEFAULT 0 COMMENT '关联资产主机ID' AFTER `management_ip`,
  ADD COLUMN `asset_binding_type` varchar(20) DEFAULT NULL COMMENT '资产绑定方式 manual/auto' AFTER `asset_host_id`,
  ADD COLUMN `asset_binding_confidence` int NOT NULL DEFAULT 0 COMMENT '资产绑定置信度0-100' AFTER `asset_binding_type`,
  ADD COLUMN `asset_bound_at` datetime(3) DEFAULT NULL COMMENT '资产绑定时间' AFTER `asset_binding_confidence`,
  ADD KEY `idx_virtualization_hosts_asset_host_id` (`asset_host_id`);

CREATE TABLE IF NOT EXISTS `host_machine_identity_events` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `host_id` bigint unsigned NOT NULL COMMENT '主机ID',
  `machine_type` varchar(20) NOT NULL COMMENT '观测到的资源形态',
  `source` varchar(20) NOT NULL COMMENT '证据来源',
  `confidence` int NOT NULL DEFAULT 0 COMMENT '置信度0-100',
  `virtualization_vendor` varchar(64) DEFAULT NULL COMMENT '虚拟化厂商或技术',
  `detector_version` varchar(64) DEFAULT NULL COMMENT '识别器版本',
  `evidence_json` text COMMENT '识别证据JSON',
  `applied` tinyint(1) NOT NULL DEFAULT 0 COMMENT '是否更新当前判定',
  `conflict` tinyint(1) NOT NULL DEFAULT 0 COMMENT '是否与当前判定冲突',
  `decision_reason` varchar(500) DEFAULT NULL COMMENT '判定说明',
  `observed_at` datetime(3) NOT NULL COMMENT '观测时间',
  `operator_id` bigint unsigned NOT NULL DEFAULT 0 COMMENT '操作人ID，0为系统',
  PRIMARY KEY (`id`),
  KEY `idx_host_machine_identity_events_deleted_at` (`deleted_at`),
  KEY `idx_host_machine_identity_events_host_id` (`host_id`),
  KEY `idx_host_machine_identity_events_source` (`source`),
  KEY `idx_host_machine_identity_events_applied` (`applied`),
  KEY `idx_host_machine_identity_events_conflict` (`conflict`),
  KEY `idx_host_machine_identity_events_observed_at` (`observed_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='主机机器形态识别证据历史';

UPDATE `hosts`
SET `machine_type_locked` = 1,
    `machine_type_confidence` = 100,
    `machine_type_detected_at` = COALESCE(`machine_type_detected_at`, `updated_at`, NOW())
WHERE `deleted_at` IS NULL
  AND `machine_type_source` = 'manual'
  AND `machine_type` IN ('physical', 'virtual');

UPDATE `hosts`
SET `machine_type_source` = 'unknown',
    `machine_type_locked` = 0,
    `machine_type_confidence` = 0
WHERE `deleted_at` IS NULL
  AND `machine_type` = 'unknown'
  AND `machine_type_source` = 'manual';

UPDATE `hosts`
SET `machine_type_confidence` = CASE
      WHEN `machine_type_source` = 'virtualization' THEN 98
      WHEN `machine_type_source` = 'agent' THEN 92
      WHEN `machine_type_source` = 'cloud' THEN 80
      ELSE `machine_type_confidence`
    END,
    `machine_type_detected_at` = COALESCE(`machine_type_detected_at`, `updated_at`, NOW())
WHERE `deleted_at` IS NULL
  AND `machine_type` IN ('physical', 'virtual')
  AND `machine_type_confidence` = 0;
