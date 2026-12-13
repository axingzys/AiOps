-- 统一费用管理：高德开放平台授权 Cookie 数据源配置。
-- Cookie 仅保存加密密文；此迁移不创建高德账号、不会发起外部请求。

SET NAMES utf8mb4;

CREATE TABLE IF NOT EXISTS `amap_billing_sources` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `name` varchar(100) NOT NULL COMMENT '费用账户显示名称',
  `authorization_reference` varchar(255) NOT NULL COMMENT '高德书面授权或工单编号',
  `encrypted_session_cookie` text NOT NULL COMMENT 'AES-GCM 加密后的授权会话 Cookie',
  `cookie_updated_at` datetime(3) DEFAULT NULL COMMENT 'Cookie 最近更新时刻',
  `cookie_expires_at` datetime(3) DEFAULT NULL COMMENT '管理员填写的 Cookie 预计失效时刻',
  `default_project_name` varchar(255) DEFAULT NULL COMMENT '默认项目归属',
  `default_cost_center` varchar(255) DEFAULT NULL COMMENT '默认成本中心',
  `enabled` tinyint(1) NOT NULL DEFAULT 1 COMMENT '是否启用数据源',
  `auto_sync_enabled` tinyint(1) NOT NULL DEFAULT 1 COMMENT '是否参与后续自动同步',
  `last_verified_at` datetime(3) DEFAULT NULL COMMENT '最近一次只读会话验证时间',
  `last_sync_at` datetime(3) DEFAULT NULL COMMENT '最近一次账单同步时间',
  `last_error` varchar(1000) DEFAULT NULL COMMENT '脱敏后的最近错误',
  PRIMARY KEY (`id`),
  KEY `idx_amap_billing_sources_deleted_at` (`deleted_at`),
  KEY `idx_amap_billing_sources_enabled` (`enabled`),
  KEY `idx_amap_billing_sources_auto_sync` (`auto_sync_enabled`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='高德开放平台费用数据源';

UPDATE `sys_menu`
SET `name` = '费用管理', `updated_at` = NOW()
WHERE `code` = 'asset_cloud_billing' AND `deleted_at` IS NULL;

INSERT INTO `sys_menu` (`name`, `code`, `type`, `parent_id`, `path`, `component`, `icon`, `sort`, `visible`, `status`, `created_at`, `updated_at`)
SELECT '管理费用数据源', 'asset:billing:source', 3, m.id, '', '', '', 1005, 0, 1, NOW(), NOW()
FROM `sys_menu` m
WHERE m.code = 'asset_cloud_billing'
  AND m.deleted_at IS NULL
  AND NOT EXISTS (
    SELECT 1 FROM `sys_menu` existing
    WHERE existing.code = 'asset:billing:source' AND existing.deleted_at IS NULL
  );

INSERT IGNORE INTO `sys_role_menu` (`role_id`, `menu_id`)
SELECT r.id, m.id
FROM `sys_role` r
JOIN `sys_menu` m ON m.code = 'asset:billing:source' AND m.deleted_at IS NULL
WHERE r.code = 'admin' AND r.deleted_at IS NULL;
