-- 主机巡检报告摘要字段扩容

ALTER TABLE `asset_host_inspection_reports`
  MODIFY COLUMN `resource_summary_json` longtext,
  MODIFY COLUMN `disk_summary_json` longtext,
  MODIFY COLUMN `agent_summary_json` longtext,
  MODIFY COLUMN `network_summary_json` longtext,
  MODIFY COLUMN `process_summary_json` longtext,
  MODIFY COLUMN `metric_summary_json` longtext,
  MODIFY COLUMN `alert_summary_json` longtext,
  MODIFY COLUMN `data_freshness_json` longtext;
