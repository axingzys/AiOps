package database

import (
	"fmt"

	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	"gorm.io/gorm"
)

// Run after AutoMigrate and before starting any metadata writers. Existing PG
// snapshots retain an empty database_name until a successful, explicitly scoped sync.
func MigrateDatabaseCatalogKeys(db *gorm.DB) error {
	if db.Dialector.Name() != "mysql" {
		return nil
	}
	models := []struct {
		model        any
		old, current string
	}{
		{&dbbiz.DatabaseSchema{}, "idx_database_schema", "idx_database_schema_database"},
		{&dbbiz.DatabaseTable{}, "idx_database_table", "idx_database_table_database"},
		{&dbbiz.DatabaseColumn{}, "idx_database_column", "idx_database_column_database"},
		{&dbbiz.DatabaseIndex{}, "idx_database_index", "idx_database_index_database"},
	}
	for _, pair := range models {
		if !db.Migrator().HasIndex(pair.model, pair.current) {
			return fmt.Errorf("缺少多数据库唯一索引 %s", pair.current)
		}
		if db.Migrator().HasIndex(pair.model, pair.old) {
			if err := db.Migrator().DropIndex(pair.model, pair.old); err != nil {
				return err
			}
		}
	}
	// PG quoted identifiers are case sensitive, unlike the application's default
	// MySQL collation. Use NO PAD binary collation to also preserve trailing spaces.
	for table, fields := range map[string][]string{
		"database_metadata_tasks":     {"database_name"},
		"database_catalogs":           {"database_name"},
		"database_schemas":            {"database_name", "schema_name"},
		"database_tables":             {"database_name", "schema_name", "table_name"},
		"database_columns":            {"database_name", "schema_name", "table_name", "column_name"},
		"database_indexes":            {"database_name", "schema_name", "table_name", "index_name"},
		"database_table_relations":    {"database_name"},
		"database_query_audits":       {"database_name"},
		"database_sync_jobs":          {"database_name"},
		"database_capacity_snapshots": {"database_name"},
	} {
		if !db.Migrator().HasTable(table) {
			continue
		}
		for _, column := range fields {
			var collation string
			if err := db.Raw("SELECT COALESCE(COLLATION_NAME, '') FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND COLUMN_NAME = ?", table, column).Scan(&collation).Error; err != nil {
				return err
			}
			if collation == "utf8mb4_0900_bin" {
				continue
			}
			if err := db.Exec(fmt.Sprintf("ALTER TABLE `%s` MODIFY COLUMN `%s` varchar(150) CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin NOT NULL DEFAULT ''", table, column)).Error; err != nil {
				return fmt.Errorf("迁移数据库对象名称 %s.%s: %w", table, column, err)
			}
		}
	}
	return nil
}
