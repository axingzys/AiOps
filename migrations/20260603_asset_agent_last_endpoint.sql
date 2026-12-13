-- Agent 实时采集最近可用访问地址

ALTER TABLE `asset_agents`
  ADD COLUMN `last_endpoint` varchar(255) DEFAULT '' COMMENT '最近可用访问地址' AFTER `listen_port`;
