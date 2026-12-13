ALTER TABLE `asset_host_inspection_schedules`
  ADD COLUMN `notify_email_attachment_enabled` tinyint(1) NOT NULL DEFAULT 1 COMMENT '邮件通知是否附带巡检报告附件' AFTER `notify_statuses_json`,
  ADD COLUMN `notify_email_attachment_format` varchar(20) NOT NULL DEFAULT 'docx' COMMENT '邮件报告附件格式 docx/xlsx' AFTER `notify_email_attachment_enabled`;
