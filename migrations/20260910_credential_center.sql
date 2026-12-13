-- 统一凭据中心增量结构。
-- protocol/type 继续保留给旧消费者；新实现使用 category/target_type/auth_method。

ALTER TABLE `credentials`
  ADD COLUMN `category` varchar(30) NOT NULL DEFAULT 'legacy' COMMENT '凭据分类 host/database/middleware/platform/legacy' AFTER `type`,
  ADD COLUMN `target_type` varchar(40) NOT NULL DEFAULT 'legacy' COMMENT '目标系统类型' AFTER `category`,
  ADD COLUMN `auth_method` varchar(40) NOT NULL DEFAULT 'legacy' COMMENT '认证方式' AFTER `target_type`,
  ADD COLUMN `status` varchar(20) NOT NULL DEFAULT 'enabled' COMMENT '凭据状态' AFTER `auth_method`,
  ADD COLUMN `owner` varchar(100) DEFAULT NULL COMMENT '负责人' AFTER `passphrase`,
  ADD COLUMN `environment` varchar(50) DEFAULT NULL COMMENT '环境' AFTER `owner`,
  ADD COLUMN `tags` varchar(500) DEFAULT NULL COMMENT '标签' AFTER `environment`,
  ADD COLUMN `expires_at` datetime(3) DEFAULT NULL COMMENT '到期时间' AFTER `tags`,
  ADD COLUMN `last_verified_at` datetime(3) DEFAULT NULL COMMENT '最近验证时间' AFTER `expires_at`,
  ADD COLUMN `verify_status` varchar(20) NOT NULL DEFAULT 'unverified' COMMENT '验证状态' AFTER `last_verified_at`,
  MODIFY COLUMN `password` varchar(4096) DEFAULT NULL COMMENT '密码(V2 envelope 加密)',
  MODIFY COLUMN `passphrase` varchar(4096) DEFAULT NULL COMMENT '私钥口令(V2 envelope 加密)',
  ADD KEY `idx_credentials_category` (`category`),
  ADD KEY `idx_credentials_target_type` (`target_type`),
  ADD KEY `idx_credentials_auth_method` (`auth_method`),
  ADD KEY `idx_credentials_status` (`status`),
  ADD KEY `idx_credentials_environment` (`environment`),
  ADD KEY `idx_credentials_expires_at` (`expires_at`),
  ADD KEY `idx_credentials_verify_status` (`verify_status`);

CREATE TABLE IF NOT EXISTS `credential_bindings` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `credential_id` bigint unsigned NOT NULL COMMENT '凭据ID',
  `resource_type` varchar(50) NOT NULL COMMENT '资源类型',
  `resource_id` bigint unsigned NOT NULL COMMENT '资源ID',
  `purpose` varchar(50) NOT NULL COMMENT '绑定用途',
  `target_type` varchar(40) DEFAULT NULL COMMENT '目标系统类型',
  `status` varchar(20) NOT NULL DEFAULT 'active' COMMENT '状态',
  `created_by` bigint unsigned NOT NULL DEFAULT 0 COMMENT '创建人',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_credential_binding` (`credential_id`,`resource_type`,`resource_id`,`purpose`),
  KEY `idx_credential_bindings_deleted_at` (`deleted_at`),
  KEY `idx_credential_bindings_credential_id` (`credential_id`),
  KEY `idx_credential_bindings_resource` (`resource_type`,`resource_id`),
  KEY `idx_credential_bindings_status` (`status`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='凭据资源绑定';

CREATE TABLE IF NOT EXISTS `credential_secret_versions` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `credential_id` bigint unsigned NOT NULL COMMENT '凭据ID',
  `version` bigint unsigned NOT NULL COMMENT '秘密版本',
  `encrypted_payload` longtext NOT NULL COMMENT '版本化密文载荷',
  `key_id` varchar(100) DEFAULT NULL COMMENT 'Envelope key ID',
  `state` varchar(20) NOT NULL DEFAULT 'current' COMMENT 'current/retired/revoked',
  `activated_at` datetime(3) DEFAULT NULL,
  `revoked_at` datetime(3) DEFAULT NULL,
  `created_by` bigint unsigned NOT NULL DEFAULT 0,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_credential_secret_version` (`credential_id`,`version`),
  KEY `idx_credential_secret_versions_deleted_at` (`deleted_at`),
  KEY `idx_credential_secret_versions_credential_id` (`credential_id`),
  KEY `idx_credential_secret_versions_state` (`state`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='凭据秘密版本';

CREATE TABLE IF NOT EXISTS `credential_audit_events` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `credential_id` bigint unsigned NOT NULL COMMENT '凭据ID',
  `action` varchar(30) NOT NULL COMMENT 'create/update/rotate/test/bind/delete',
  `result` varchar(20) NOT NULL COMMENT 'success/failed/denied',
  `operator_id` bigint unsigned NOT NULL DEFAULT 0,
  `operator_name` varchar(100) DEFAULT NULL,
  `client_ip` varchar(80) DEFAULT NULL,
  `message` varchar(500) DEFAULT NULL,
  PRIMARY KEY (`id`),
  KEY `idx_credential_audit_events_deleted_at` (`deleted_at`),
  KEY `idx_credential_audit_events_credential_id` (`credential_id`),
  KEY `idx_credential_audit_events_action` (`action`),
  KEY `idx_credential_audit_events_result` (`result`),
  KEY `idx_credential_audit_events_operator_id` (`operator_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='凭据安全审计事件';

-- 只能从旧协议明确判断的 Windows 凭据可以安全回填。
UPDATE `credentials`
SET `category` = 'host',
    `target_type` = 'windows',
    `auth_method` = 'windows_password'
WHERE `deleted_at` IS NULL
  AND `category` = 'legacy'
  AND `protocol` IN ('winrm', 'rdp');
