-- AI Copilot M1: chat sessions, messages, and read-only tool call audit records.

CREATE TABLE IF NOT EXISTS `ai_chat_sessions` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT,
  `user_id` bigint unsigned NOT NULL,
  `title` varchar(255) NOT NULL,
  `status` varchar(32) NOT NULL DEFAULT 'active',
  `temporary` tinyint(1) NOT NULL DEFAULT 0,
  `last_message_at` datetime(3) DEFAULT NULL,
  `archived_at` datetime(3) DEFAULT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  PRIMARY KEY (`id`),
  KEY `idx_ai_chat_sessions_user` (`user_id`, `created_at`),
  KEY `idx_ai_chat_sessions_status` (`status`),
  KEY `idx_ai_chat_sessions_temporary` (`temporary`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS `ai_chat_messages` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT,
  `session_id` bigint unsigned NOT NULL,
  `user_id` bigint unsigned NOT NULL,
  `role` varchar(32) NOT NULL,
  `content` longtext NOT NULL,
  `status` varchar(32) NOT NULL DEFAULT 'success',
  `provider` varchar(64) DEFAULT NULL,
  `model` varchar(128) DEFAULT NULL,
  `prompt_tokens` bigint DEFAULT 0,
  `completion_tokens` bigint DEFAULT 0,
  `total_tokens` bigint DEFAULT 0,
  `provider_latency_ms` bigint DEFAULT 0,
  `error_message` text,
  `created_at` datetime(3) DEFAULT NULL,
  PRIMARY KEY (`id`),
  KEY `idx_ai_chat_messages_session` (`session_id`, `created_at`),
  KEY `idx_ai_chat_messages_user` (`user_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS `ai_tool_call_records` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT,
  `session_id` bigint unsigned NOT NULL,
  `message_id` bigint unsigned NOT NULL,
  `user_id` bigint unsigned NOT NULL,
  `tool_name` varchar(128) NOT NULL,
  `source_type` varchar(64) DEFAULT NULL,
  `source_id` varchar(128) DEFAULT NULL,
  `required_permission` varchar(128) DEFAULT NULL,
  `permission_result` varchar(32) DEFAULT NULL,
  `status` varchar(32) NOT NULL,
  `input_json` longtext,
  `output_summary` text,
  `output_json` longtext,
  `truncated` tinyint(1) NOT NULL DEFAULT 0,
  `source_refs_json` text,
  `duration_ms` bigint DEFAULT 0,
  `error_message` text,
  `created_at` datetime(3) DEFAULT NULL,
  PRIMARY KEY (`id`),
  KEY `idx_ai_tool_call_session` (`session_id`, `created_at`),
  KEY `idx_ai_tool_call_message` (`message_id`),
  KEY `idx_ai_tool_call_user` (`user_id`),
  KEY `idx_ai_tool_call_tool` (`tool_name`),
  KEY `idx_ai_tool_call_source` (`source_type`, `source_id`),
  KEY `idx_ai_tool_call_status` (`status`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
