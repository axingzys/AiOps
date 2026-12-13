-- Add dynamic site-gateway target scope to host inspection schedules
-- and site-gateway snapshot columns to host inspection batch items.

ALTER TABLE asset_host_inspection_schedules
  ADD COLUMN IF NOT EXISTS target_scope_json LONGTEXT NULL AFTER host_ids_json;

ALTER TABLE asset_host_inspection_batch_items
  ADD COLUMN IF NOT EXISTS site_gateway_id_snapshot BIGINT UNSIGNED NOT NULL DEFAULT 0 AFTER host_ip_snapshot,
  ADD COLUMN IF NOT EXISTS site_gateway_name_snapshot VARCHAR(120) NOT NULL DEFAULT '' AFTER site_gateway_id_snapshot,
  ADD COLUMN IF NOT EXISTS site_gateway_role_snapshot VARCHAR(20) NOT NULL DEFAULT '' AFTER site_gateway_name_snapshot,
  ADD INDEX IF NOT EXISTS idx_batch_item_site_gateway_id (site_gateway_id_snapshot);
