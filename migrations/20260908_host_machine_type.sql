-- 主机资源形态：将“来源(self/cloud)”与“物理机/虚拟机”拆为独立维度。

ALTER TABLE `hosts`
  ADD COLUMN `machine_type` varchar(20) NOT NULL DEFAULT 'unknown'
    COMMENT '资源形态 physical:物理机 virtual:虚拟机 unknown:待识别' AFTER `type`,
  ADD COLUMN `machine_type_source` varchar(20) NOT NULL DEFAULT 'unknown'
    COMMENT '形态判定来源 manual/cloud/virtualization/agent/unknown' AFTER `machine_type`,
  ADD KEY `idx_hosts_machine_type` (`machine_type`);

-- 普通云实例默认按虚拟机处理；后续识别为裸金属时可在主机编辑页覆盖。
UPDATE `hosts`
SET `machine_type` = 'virtual', `machine_type_source` = 'cloud'
WHERE `deleted_at` IS NULL
  AND `type` = 'cloud'
  AND (`machine_type` = 'unknown' OR `machine_type` = '')
  AND (`machine_type_source` = 'unknown' OR `machine_type_source` = '');

-- 活跃虚机纳管关系是更高优先级的判定依据。
UPDATE `hosts` h
JOIN `virtualization_guest_bindings` b
  ON b.`asset_host_id` = h.`id`
  AND b.`status` = 'active'
  AND b.`deleted_at` IS NULL
SET h.`machine_type` = 'virtual',
    h.`machine_type_source` = 'virtualization'
WHERE h.`deleted_at` IS NULL;
