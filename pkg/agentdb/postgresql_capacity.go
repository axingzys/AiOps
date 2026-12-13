package agentdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

type sqlCapacityQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func ReadPostgreSQLSchemas(ctx context.Context, db sqlCapacityQueryer, limit int) ([]*SchemaCapacity, error) {
	rows, err := db.QueryContext(ctx, `
SELECT
	n.nspname,
	COALESCE(pg_encoding_to_char(d.encoding), ''),
	COALESCE(d.datcollate, ''),
	COALESCE(SUM(CASE WHEN c.oid IS NULL THEN 0 ELSE pg_total_relation_size(c.oid) END), 0)::bigint,
	COUNT(c.oid)::bigint
FROM pg_namespace n
CROSS JOIN pg_database d
LEFT JOIN pg_class c ON c.relnamespace = n.oid AND c.relkind IN ('r', 'p', 'v', 'm', 'f')
WHERE d.datname = current_database()
	AND n.nspname NOT IN ('pg_catalog', 'information_schema')
	AND n.nspname NOT LIKE 'pg_toast%'
GROUP BY n.nspname, d.encoding, d.datcollate
ORDER BY n.nspname`)
	if err != nil {
		return nil, fmt.Errorf("读取 Schema 元数据失败: %w", err)
	}
	defer rows.Close()

	items := make([]*SchemaCapacity, 0)
	for rows.Next() {
		if limit >= 0 && len(items) >= limit {
			return nil, ErrCapacityTooLarge
		}
		var (
			item       SchemaCapacity
			sizeBytes  int64
			tableCount int64
		)
		if err := rows.Scan(&item.SchemaName, &item.Charset, &item.Collation, &sizeBytes, &tableCount); err != nil {
			return nil, fmt.Errorf("解析 Schema 元数据失败: %w", err)
		}
		item.SizeBytes = sizeBytes
		item.TableCount = int(tableCount)
		items = append(items, &item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历 Schema 元数据失败: %w", err)
	}
	return items, nil
}

func ReadPostgreSQLTables(ctx context.Context, db sqlCapacityQueryer, limit int) ([]*TableCapacity, error) {
	rows, err := db.QueryContext(ctx, `
SELECT
	n.nspname,
	c.relname,
	CASE c.relkind
		WHEN 'r' THEN 'BASE TABLE'
		WHEN 'p' THEN 'PARTITIONED TABLE'
		WHEN 'v' THEN 'VIEW'
		WHEN 'm' THEN 'MATERIALIZED VIEW'
		WHEN 'f' THEN 'FOREIGN TABLE'
		ELSE c.relkind::text
	END,
	'',
	COALESCE(GREATEST(c.reltuples, 0)::bigint, 0),
	COALESCE(pg_relation_size(c.oid), 0),
	COALESCE(pg_indexes_size(c.oid), 0),
	COALESCE(obj_description(c.oid), '')
FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname NOT IN ('pg_catalog', 'information_schema')
	AND n.nspname NOT LIKE 'pg_toast%'
	AND c.relkind IN ('r', 'p', 'v', 'm', 'f')
ORDER BY n.nspname, c.relname`)
	if err != nil {
		return nil, fmt.Errorf("读取表元数据失败: %w", err)
	}
	defer rows.Close()

	items := make([]*TableCapacity, 0)
	for rows.Next() {
		if limit >= 0 && len(items) >= limit {
			return nil, ErrCapacityTooLarge
		}
		var item TableCapacity
		if err := rows.Scan(
			&item.SchemaName,
			&item.Name,
			&item.TableType,
			&item.Engine,
			&item.RowCount,
			&item.DataSizeBytes,
			&item.IndexSizeBytes,
			&item.Comment,
		); err != nil {
			return nil, fmt.Errorf("解析表元数据失败: %w", err)
		}
		items = append(items, &item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历表元数据失败: %w", err)
	}
	return items, nil
}

type PostgreSQLCapacity struct {
	InitialDatabase string                       `json:"initialDatabase"`
	ProbeIdentity   string                       `json:"probeIdentity"`
	ClusterIdentity string                       `json:"clusterIdentity,omitempty"`
	Databases       []PostgreSQLDatabaseCapacity `json:"databases"`
}

type PostgreSQLDatabaseCapacity struct {
	Name    string            `json:"name"`
	Schemas []*SchemaCapacity `json:"schemas"`
	Tables  []*TableCapacity  `json:"tables"`
}

func (r *PostgreSQLCapacity) valid() bool {
	if !validCapacityName(r.InitialDatabase) || !validHash(r.ProbeIdentity) || !validPGClusterIdentity(r.ClusterIdentity) ||
		len(r.Databases) == 0 || len(r.Databases) > MaxCapacityObjects {
		return false
	}
	seen := make(map[string]struct{}, len(r.Databases))
	remaining := MaxCapacityObjects
	for _, item := range r.Databases {
		if _, exists := seen[item.Name]; exists || !validCapacityName(item.Name) ||
			remaining < 1+len(item.Schemas)+len(item.Tables) || !validSQLCapacity(item.Schemas, item.Tables) {
			return false
		}
		remaining -= 1 + len(item.Schemas) + len(item.Tables)
		seen[item.Name] = struct{}{}
	}
	return true
}

var errPostgreSQLCapacityTarget = errors.New("PostgreSQL 容量采集期间连接节点发生变化")

func ReadPostgreSQLCapacity(ctx context.Context, task CapacityTask, open func(string) (*sql.DB, error)) (*PostgreSQLCapacity, string) {
	initial := task.Options.Database
	db, err := open(initial)
	if err != nil {
		return nil, PostgreSQLStatus(err, StatusUnreachable)
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, PostgreSQLStatus(err, StatusUnreachable)
	}
	defer conn.Close()
	node, err := readPostgresNode(ctx, conn)
	if err != nil {
		return nil, PostgreSQLStatus(err, StatusFailed)
	}
	names := []string{initial}
	if task.DatabaseName != "" {
		names = []string{task.DatabaseName}
	} else if task.AllDatabases {
		names, err = listPostgreSQLCapacityDatabases(ctx, conn)
		if err != nil || len(names) == 0 {
			return nil, postgreSQLCapacityStatus(err)
		}
	}
	result := &PostgreSQLCapacity{
		InitialDatabase: initial, ProbeIdentity: node.probeIdentity(), ClusterIdentity: node.cluster,
		Databases: make([]PostgreSQLDatabaseCapacity, 0, len(names)),
	}
	remaining := MaxCapacityObjects - len(names)
	for _, name := range names {
		var item PostgreSQLDatabaseCapacity
		if name == initial {
			item, err = readPostgreSQLDatabaseCapacity(ctx, conn, name, remaining)
		} else {
			item, err = readOtherPostgreSQLDatabaseCapacity(ctx, open, node, name, remaining)
		}
		if err != nil {
			return nil, postgreSQLCapacityStatus(err)
		}
		result.Databases = append(result.Databases, item)
		remaining -= len(item.Schemas) + len(item.Tables)
	}
	return result, StatusOK
}

func listPostgreSQLCapacityDatabases(ctx context.Context, conn *sql.Conn) ([]string, error) {
	rows, err := conn.QueryContext(ctx, `
SELECT datname FROM pg_catalog.pg_database
WHERE NOT datistemplate AND datallowconn AND has_database_privilege(current_user, oid, 'CONNECT')
ORDER BY datname LIMIT $1`, MaxCapacityObjects+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		if len(names) >= MaxCapacityObjects {
			return nil, ErrCapacityTooLarge
		}
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

func readOtherPostgreSQLDatabaseCapacity(ctx context.Context, open func(string) (*sql.DB, error), initial postgresNode, database string, limit int) (PostgreSQLDatabaseCapacity, error) {
	db, err := open(database)
	if err != nil {
		return PostgreSQLDatabaseCapacity{}, err
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		return PostgreSQLDatabaseCapacity{}, err
	}
	defer conn.Close()
	node, err := readPostgresNode(ctx, conn)
	if err != nil {
		return PostgreSQLDatabaseCapacity{}, err
	}
	if node.probeIdentity() != initial.probeIdentity() ||
		(node.cluster != "" && initial.cluster != "" && node.cluster != initial.cluster) {
		return PostgreSQLDatabaseCapacity{}, errPostgreSQLCapacityTarget
	}
	return readPostgreSQLDatabaseCapacity(ctx, conn, database, limit)
}

func readPostgreSQLDatabaseCapacity(ctx context.Context, conn *sql.Conn, name string, limit int) (PostgreSQLDatabaseCapacity, error) {
	item := PostgreSQLDatabaseCapacity{Name: name}
	var actual string
	if err := conn.QueryRowContext(ctx, "SELECT current_database()").Scan(&actual); err != nil {
		return item, err
	}
	if actual != name {
		return item, errPostgreSQLCapacityTarget
	}
	var err error
	item.Schemas, err = ReadPostgreSQLSchemas(ctx, conn, limit)
	if err == nil {
		item.Tables, err = ReadPostgreSQLTables(ctx, conn, limit-len(item.Schemas))
	}
	return item, err
}

func postgreSQLCapacityStatus(err error) string {
	switch {
	case errors.Is(err, errPostgreSQLCapacityTarget):
		return StatusIdentityChanged
	case errors.Is(err, ErrCapacityTooLarge):
		return StatusCapacityTooLarge
	default:
		return PostgreSQLStatus(err, StatusFailed)
	}
}
