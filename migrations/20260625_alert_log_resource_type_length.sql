ALTER TABLE `alert_logs`
  MODIFY COLUMN `resource_type` varchar(50) NOT NULL DEFAULT 'domain' COMMENT '资源类型',
  MODIFY COLUMN `channel_type` varchar(100) DEFAULT NULL COMMENT '发送通道';
