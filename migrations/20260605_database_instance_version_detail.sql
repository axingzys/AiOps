-- 数据库实例版本信息拆分：短版本用于列表展示，完整版本用于详情排查。

ALTER TABLE `database_instances`
  MODIFY COLUMN `version` varchar(255) DEFAULT NULL COMMENT '数据库短版本',
  ADD COLUMN `version_detail` text COMMENT '数据库完整版本信息' AFTER `version`;
