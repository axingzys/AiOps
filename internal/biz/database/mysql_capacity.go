package database

import (
	"context"
	"database/sql"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentdb"
)

func collectFreshMySQLCapacity(ctx context.Context, db *sql.DB, instanceID uint) ([]*DatabaseSchema, []*DatabaseTable, string, error) {
	catalog, err := agentdb.ReadMySQLCapacity(ctx, db, false, 0)
	if err != nil {
		return nil, nil, "", err
	}
	schemas, tables := sqlCapacityObjects(catalog.Schemas, catalog.Tables, instanceID, time.Now())
	return schemas, tables, mysqlCapacityNote(catalog.Fresh), nil
}

func mysqlCapacityNote(fresh bool) string {
	if fresh {
		return "已跳过 MySQL 统计缓存，容量与行数仍为引擎估算"
	}
	return "当前数据库不支持跳过统计缓存，已按原生估算采集"
}

func sqlCapacityObjects(catalogSchemas []*agentdb.SchemaCapacity, catalogTables []*agentdb.TableCapacity, instanceID uint, now time.Time) ([]*DatabaseSchema, []*DatabaseTable) {
	schemas := make([]*DatabaseSchema, 0, len(catalogSchemas))
	for _, schema := range catalogSchemas {
		schemas = append(schemas, &DatabaseSchema{
			InstanceID: instanceID, SchemaName: schema.SchemaName, Charset: schema.Charset, Collation: schema.Collation,
			SizeBytes: schema.SizeBytes, TableCount: schema.TableCount, LastSyncAt: &now,
		})
	}
	tables := make([]*DatabaseTable, 0, len(catalogTables))
	for _, table := range catalogTables {
		tables = append(tables, &DatabaseTable{
			InstanceID: instanceID, SchemaName: table.SchemaName, Name: table.Name, TableType: table.TableType,
			Engine: table.Engine, RowCount: table.RowCount, DataSizeBytes: table.DataSizeBytes, IndexSizeBytes: table.IndexSizeBytes,
			Comment: trimText(table.Comment, 500), LastSyncAt: &now,
		})
	}
	return schemas, tables
}
