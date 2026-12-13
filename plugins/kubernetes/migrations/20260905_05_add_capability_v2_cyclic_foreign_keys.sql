-- Copyright (c) 2026 DYCloud J.
--
-- MySQL 8 has no ADD CONSTRAINT IF NOT EXISTS. Guard the two intentional cyclic
-- pointers so this forward-only migration is safe to replay after partial runs.

SET @capability_v2_schema = DATABASE();

SET @capability_v2_sql = IF(
  EXISTS (
    SELECT 1
      FROM `information_schema`.`table_constraints`
     WHERE `constraint_schema` = @capability_v2_schema
       AND `table_name` = 'k8s_addon_repositories'
       AND `constraint_name` = 'fk_addon_repository_active_snapshot'
       AND `constraint_type` = 'FOREIGN KEY'
  ),
  'SELECT 1',
  'ALTER TABLE `k8s_addon_repositories` ADD CONSTRAINT `fk_addon_repository_active_snapshot` FOREIGN KEY (`active_sync_snapshot_id`) REFERENCES `k8s_addon_repository_sync_snapshots` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT'
);
PREPARE capability_v2_stmt FROM @capability_v2_sql;
EXECUTE capability_v2_stmt;
DEALLOCATE PREPARE capability_v2_stmt;

SET @capability_v2_sql = IF(
  EXISTS (
    SELECT 1
      FROM `information_schema`.`table_constraints`
     WHERE `constraint_schema` = @capability_v2_schema
       AND `table_name` = 'k8s_addon_installations'
       AND `constraint_name` = 'fk_addon_installation_current_revision'
       AND `constraint_type` = 'FOREIGN KEY'
  ),
  'SELECT 1',
  'ALTER TABLE `k8s_addon_installations` ADD CONSTRAINT `fk_addon_installation_current_revision` FOREIGN KEY (`current_revision_id`) REFERENCES `k8s_addon_revisions` (`id`) ON DELETE RESTRICT ON UPDATE RESTRICT'
);
PREPARE capability_v2_stmt FROM @capability_v2_sql;
EXECUTE capability_v2_stmt;
DEALLOCATE PREPARE capability_v2_stmt;

SET @capability_v2_sql = NULL;
SET @capability_v2_schema = NULL;
