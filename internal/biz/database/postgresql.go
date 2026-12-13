package database

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentdb"
)

func testPostgreSQLConnection(ctx context.Context, item *DatabaseInstance, credential *ConnectionCredential) (string, string, error) {
	db, err := openPostgreSQLDB(item, credential)
	if err != nil {
		return "", "", err
	}
	defer db.Close()

	testCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := db.PingContext(testCtx); err != nil {
		return "", "", fmt.Errorf("连接数据库失败: %w", err)
	}

	return readPostgreSQLVersionInfo(testCtx, db, item.DBType)
}

func collectPostgreSQLMetadata(ctx context.Context, item *DatabaseInstance, credential *ConnectionCredential) (string, string, []*DatabaseSchema, []*DatabaseTable, []*DatabaseColumn, []*DatabaseIndex, []*DatabaseTableRelation, error) {
	db, release, err := acquirePostgreSQLDB(ctx, item, credential)
	if err != nil {
		return "", "", nil, nil, nil, nil, nil, err
	}
	defer release()

	queryCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	if err := db.PingContext(queryCtx); err != nil {
		return "", "", nil, nil, nil, nil, nil, fmt.Errorf("连接数据库失败: %w", err)
	}

	version, versionDetail, err := readPostgreSQLVersionInfo(queryCtx, db, item.DBType)
	if err != nil {
		return "", "", nil, nil, nil, nil, nil, err
	}

	metadataProgress(ctx, 15)
	schemas, err := collectPostgreSQLSchemas(queryCtx, db)
	if err != nil {
		return "", "", nil, nil, nil, nil, nil, err
	}
	metadataProgress(ctx, 30)
	tables, err := collectPostgreSQLTables(queryCtx, db)
	if err != nil {
		return "", "", nil, nil, nil, nil, nil, err
	}
	metadataProgress(ctx, 50)
	columns, err := collectPostgreSQLColumns(queryCtx, db)
	if err != nil {
		return "", "", nil, nil, nil, nil, nil, err
	}
	metadataProgress(ctx, 70)
	indexes, err := collectPostgreSQLIndexes(queryCtx, db)
	if err != nil {
		return "", "", nil, nil, nil, nil, nil, err
	}
	metadataProgress(ctx, 85)
	relations, err := collectPostgreSQLRelations(queryCtx, db)
	if err != nil {
		return "", "", nil, nil, nil, nil, nil, err
	}
	return version, versionDetail, schemas, tables, columns, indexes, relations, nil
}

func executePostgreSQLQuery(ctx context.Context, item *DatabaseInstance, credential *ConnectionCredential, schemaName, sqlType, sqlText string, limit, timeoutSeconds int) (*DatabaseQueryResultVO, error) {
	db, release, err := acquirePostgreSQLDB(ctx, item, credential)
	if err != nil {
		return nil, err
	}
	defer release()

	queryCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSeconds)*time.Second)
	defer cancel()
	if err := db.PingContext(queryCtx); err != nil {
		return nil, fmt.Errorf("连接数据库失败: %w", err)
	}

	tx, err := db.BeginTx(queryCtx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("开启只读事务失败: %w", err)
	}
	defer tx.Rollback()

	if strings.TrimSpace(schemaName) != "" {
		if _, err := tx.ExecContext(queryCtx, "SET LOCAL search_path TO "+quotePostgreSQLIdentifier(schemaName)+", public"); err != nil {
			return nil, fmt.Errorf("设置 Schema 失败: %w", err)
		}
	}

	rows, err := tx.QueryContext(queryCtx, sqlText)
	if err != nil {
		return nil, fmt.Errorf("执行查询失败: %w", err)
	}
	result, err := readSQLQueryResult(rows, sqlType, sqlText, limit)
	closeErr := rows.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, fmt.Errorf("关闭查询结果失败: %w", closeErr)
	}
	return result, nil
}

func openPostgreSQLDB(item *DatabaseInstance, credential *ConnectionCredential) (*sql.DB, error) {
	if credential == nil || strings.TrimSpace(credential.Username) == "" {
		return nil, fmt.Errorf("凭据用户名不能为空")
	}
	if credential.Password == "" {
		return nil, fmt.Errorf("凭据密码不能为空")
	}

	dbName := item.ConnectionDatabase
	if dbName == "" {
		dbName = strings.TrimSpace(item.DefaultDatabase)
	}
	if dbName == "" {
		dbName = strings.TrimSpace(credential.Username)
	}
	db, err := agentdb.OpenPostgreSQL(net.JoinHostPort(strings.TrimSpace(item.Host), fmt.Sprintf("%d", item.Port)),
		dbName, strings.TrimSpace(credential.Username), credential.Password, item.TLSEnabled)
	if err != nil {
		return nil, fmt.Errorf("创建数据库连接失败: %w", err)
	}
	return db, nil
}

func collectPostgreSQLSchemas(ctx context.Context, db *sql.DB) ([]*DatabaseSchema, error) {
	rows, err := agentdb.ReadPostgreSQLSchemas(ctx, db, -1)
	if err != nil {
		return nil, err
	}
	items := make([]*DatabaseSchema, 0, len(rows))
	for _, row := range rows {
		items = append(items, &DatabaseSchema{
			SchemaName: row.SchemaName, Charset: row.Charset, Collation: row.Collation,
			SizeBytes: row.SizeBytes, TableCount: row.TableCount,
		})
	}
	return items, nil
}

func collectPostgreSQLTables(ctx context.Context, db *sql.DB) ([]*DatabaseTable, error) {
	rows, err := agentdb.ReadPostgreSQLTables(ctx, db, -1)
	if err != nil {
		return nil, err
	}
	items := make([]*DatabaseTable, 0, len(rows))
	for _, row := range rows {
		items = append(items, &DatabaseTable{
			SchemaName: row.SchemaName, Name: row.Name, TableType: row.TableType, Engine: row.Engine,
			RowCount: row.RowCount, DataSizeBytes: row.DataSizeBytes, IndexSizeBytes: row.IndexSizeBytes,
			Comment: trimText(row.Comment, 500),
		})
	}
	return items, nil
}

func collectPostgreSQLColumns(ctx context.Context, db *sql.DB) ([]*DatabaseColumn, error) {
	rows, err := db.QueryContext(ctx, `
SELECT
	c.table_schema,
	c.table_name,
	c.column_name,
	c.ordinal_position,
	CASE
		WHEN c.character_maximum_length IS NOT NULL THEN c.data_type || '(' || c.character_maximum_length::text || ')'
		WHEN c.numeric_precision IS NOT NULL AND c.numeric_scale IS NOT NULL THEN c.data_type || '(' || c.numeric_precision::text || ',' || c.numeric_scale::text || ')'
		WHEN c.numeric_precision IS NOT NULL THEN c.data_type || '(' || c.numeric_precision::text || ')'
		ELSE c.udt_name
	END,
	COALESCE(c.is_nullable, ''),
	c.column_default,
	CASE
		WHEN EXISTS (
			SELECT 1
			FROM information_schema.table_constraints tc
			JOIN information_schema.key_column_usage kcu
				ON kcu.constraint_name = tc.constraint_name
				AND kcu.constraint_schema = tc.constraint_schema
				AND kcu.table_schema = tc.table_schema
				AND kcu.table_name = tc.table_name
			WHERE tc.constraint_type = 'PRIMARY KEY'
				AND kcu.table_schema = c.table_schema
				AND kcu.table_name = c.table_name
				AND kcu.column_name = c.column_name
		) THEN 'PRI'
		ELSE ''
	END,
	COALESCE(pg_catalog.col_description((quote_ident(c.table_schema) || '.' || quote_ident(c.table_name))::regclass::oid, c.ordinal_position), '')
FROM information_schema.columns c
WHERE c.table_schema NOT IN ('pg_catalog', 'information_schema')
	AND c.table_schema NOT LIKE 'pg_toast%'
ORDER BY c.table_schema, c.table_name, c.ordinal_position`)
	if err != nil {
		return nil, fmt.Errorf("读取字段元数据失败: %w", err)
	}
	defer rows.Close()

	items := make([]*DatabaseColumn, 0)
	for rows.Next() {
		var (
			item         DatabaseColumn
			isNullable   string
			defaultValue sql.NullString
		)
		if err := rows.Scan(
			&item.SchemaName,
			&item.Table,
			&item.ColumnName,
			&item.OrdinalPosition,
			&item.DataType,
			&isNullable,
			&defaultValue,
			&item.ColumnKey,
			&item.Comment,
		); err != nil {
			return nil, fmt.Errorf("解析字段元数据失败: %w", err)
		}
		item.IsNullable = strings.EqualFold(isNullable, "YES")
		item.DefaultValue = nullString(defaultValue)
		item.Comment = trimText(item.Comment, 500)
		item.IsSensitive = isSensitiveColumn(item.ColumnName)
		items = append(items, &item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历字段元数据失败: %w", err)
	}
	return items, nil
}

func collectPostgreSQLIndexes(ctx context.Context, db *sql.DB) ([]*DatabaseIndex, error) {
	rows, err := db.QueryContext(ctx, `
SELECT
	ns.nspname,
	tbl.relname,
	idx.relname,
	CASE
		WHEN ix.indisprimary THEN 'PRIMARY'
		WHEN ix.indisunique THEN 'UNIQUE'
		ELSE COALESCE(am.amname, 'INDEX')
	END,
	COALESCE(pg_get_indexdef(idx.oid), ''),
	ix.indisunique,
	COALESCE(GREATEST(idx.reltuples, 0)::bigint, 0),
	COALESCE(obj_description(idx.oid), '')
FROM pg_index ix
JOIN pg_class idx ON idx.oid = ix.indexrelid
JOIN pg_class tbl ON tbl.oid = ix.indrelid
JOIN pg_namespace ns ON ns.oid = tbl.relnamespace
LEFT JOIN pg_am am ON am.oid = idx.relam
WHERE ns.nspname NOT IN ('pg_catalog', 'information_schema')
	AND ns.nspname NOT LIKE 'pg_toast%'
ORDER BY ns.nspname, tbl.relname, idx.relname`)
	if err != nil {
		return nil, fmt.Errorf("读取索引元数据失败: %w", err)
	}
	defer rows.Close()

	items := make([]*DatabaseIndex, 0)
	for rows.Next() {
		var item DatabaseIndex
		if err := rows.Scan(
			&item.SchemaName,
			&item.Table,
			&item.IndexName,
			&item.IndexType,
			&item.Columns,
			&item.IsUnique,
			&item.Cardinality,
			&item.Comment,
		); err != nil {
			return nil, fmt.Errorf("解析索引元数据失败: %w", err)
		}
		item.Columns = trimText(normalizePostgreSQLIndexColumns(item.Columns), 500)
		item.Comment = trimText(item.Comment, 500)
		items = append(items, &item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历索引元数据失败: %w", err)
	}
	return items, nil
}

func collectPostgreSQLRelations(ctx context.Context, db *sql.DB) ([]*DatabaseTableRelation, error) {
	rows, err := db.QueryContext(ctx, `
SELECT
	src_ns.nspname,
	src_tbl.relname,
	src_att.attname,
	ref_ns.nspname,
	ref_tbl.relname,
	ref_att.attname,
	con.conname,
	CASE con.confupdtype
		WHEN 'a' THEN 'NO ACTION'
		WHEN 'r' THEN 'RESTRICT'
		WHEN 'c' THEN 'CASCADE'
		WHEN 'n' THEN 'SET NULL'
		WHEN 'd' THEN 'SET DEFAULT'
		ELSE ''
	END,
	CASE con.confdeltype
		WHEN 'a' THEN 'NO ACTION'
		WHEN 'r' THEN 'RESTRICT'
		WHEN 'c' THEN 'CASCADE'
		WHEN 'n' THEN 'SET NULL'
		WHEN 'd' THEN 'SET DEFAULT'
		ELSE ''
	END
FROM pg_constraint con
JOIN pg_class src_tbl ON src_tbl.oid = con.conrelid
JOIN pg_namespace src_ns ON src_ns.oid = src_tbl.relnamespace
JOIN pg_class ref_tbl ON ref_tbl.oid = con.confrelid
JOIN pg_namespace ref_ns ON ref_ns.oid = ref_tbl.relnamespace
JOIN LATERAL unnest(con.conkey) WITH ORDINALITY AS fk_cols(attnum, ord) ON true
JOIN LATERAL unnest(con.confkey) WITH ORDINALITY AS ref_cols(attnum, ord) ON ref_cols.ord = fk_cols.ord
JOIN pg_attribute src_att ON src_att.attrelid = src_tbl.oid AND src_att.attnum = fk_cols.attnum
JOIN pg_attribute ref_att ON ref_att.attrelid = ref_tbl.oid AND ref_att.attnum = ref_cols.attnum
WHERE con.contype = 'f'
	AND src_ns.nspname NOT IN ('pg_catalog', 'information_schema')
	AND src_ns.nspname NOT LIKE 'pg_toast%'
ORDER BY src_ns.nspname, src_tbl.relname, con.conname, fk_cols.ord`)
	if err != nil {
		return nil, fmt.Errorf("读取表关系元数据失败: %w", err)
	}
	defer rows.Close()

	items := make([]*DatabaseTableRelation, 0)
	for rows.Next() {
		var item DatabaseTableRelation
		if err := rows.Scan(
			&item.SchemaName,
			&item.Table,
			&item.ColumnName,
			&item.ReferencedSchemaName,
			&item.ReferencedTableName,
			&item.ReferencedColumnName,
			&item.ConstraintName,
			&item.OnUpdate,
			&item.OnDelete,
		); err != nil {
			return nil, fmt.Errorf("解析表关系元数据失败: %w", err)
		}
		item.RelationType = DatabaseTableRelationTypeForeignKey
		item.RelationSource = DatabaseTableRelationSourceConstraint
		item.Confidence = 100
		item.Cardinality = DatabaseTableRelationCardinalityManyToOne
		item.Comment = "数据库外键约束"
		items = append(items, &item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历表关系元数据失败: %w", err)
	}
	return items, nil
}

func quotePostgreSQLIdentifier(value string) string {
	return `"` + strings.ReplaceAll(strings.TrimSpace(value), `"`, `""`) + `"`
}

func normalizePostgreSQLIndexColumns(indexDef string) string {
	indexDef = strings.TrimSpace(indexDef)
	if indexDef == "" {
		return ""
	}

	start := strings.Index(indexDef, "(")
	if start < 0 {
		return indexDef
	}

	depth := 0
	contentStart := -1
	for i := start; i < len(indexDef); i++ {
		switch indexDef[i] {
		case '(':
			depth++
			if depth == 1 {
				contentStart = i + 1
			}
		case ')':
			depth--
			if depth == 0 && contentStart >= 0 {
				return strings.TrimSpace(indexDef[contentStart:i])
			}
		}
	}

	return indexDef
}
