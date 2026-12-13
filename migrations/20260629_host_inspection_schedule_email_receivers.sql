ALTER TABLE `asset_host_inspection_schedules`
  ADD COLUMN `notify_email_receiver_emails_json` text COMMENT '自动邮件报告收件人邮箱JSON' AFTER `notify_email_report_scope`;
