ALTER TABLE `asset_host_inspection_schedules`
  ADD COLUMN `remark` varchar(500) DEFAULT NULL COMMENT '备注' AFTER `created_by_name`;
