package agentdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/pkg/mysqlstats"
)

const (
	CapacityMinimumVersion = "opshub-agent/0.2.20"
	CapacityPath           = "/api/v1/public/database-monitor-agent/capacity"
	MaxCapacityObjects     = 20000
	CapacityRequestLimit   = 8 << 20
	StatusCapacityTooLarge = "capacity_too_large"
)

var ErrCapacityTooLarge = errors.New("库表数量超过 Agent 单次容量采样上限")

type CapacityTask struct {
	InstanceID    uint    `json:"instanceId"`
	Engine        string  `json:"engine,omitempty"`
	RequestID     string  `json:"requestId"`
	Address       string  `json:"address"`
	CredentialRef string  `json:"credentialRef"`
	TLS           bool    `json:"tls"`
	Options       Options `json:"options,omitempty"`
	DatabaseName  string  `json:"databaseName,omitempty"`
	AllDatabases  bool    `json:"allDatabases,omitempty"`
}

type CapacityReport struct {
	InstanceID uint                `json:"instanceId"`
	Engine     string              `json:"engine,omitempty"`
	RequestID  string              `json:"requestId"`
	SampledAt  time.Time           `json:"sampledAt"`
	Status     string              `json:"status"`
	Catalog    *MySQLCapacity      `json:"catalog,omitempty"`
	PostgreSQL *PostgreSQLCapacity `json:"postgresql,omitempty"`
	Redis      *RedisCapacity      `json:"redis,omitempty"`
}

type MySQLCapacity struct {
	Identity string            `json:"serverUuid,omitempty"`
	Fresh    bool              `json:"fresh"`
	Schemas  []*SchemaCapacity `json:"schemas"`
	Tables   []*TableCapacity  `json:"tables"`
}

type SchemaCapacity struct {
	SchemaName string `json:"schemaName"`
	Charset    string `json:"-"`
	Collation  string `json:"-"`
	SizeBytes  int64  `json:"sizeBytes"`
	TableCount int    `json:"tableCount"`
}

type TableCapacity struct {
	SchemaName     string `json:"schemaName"`
	Name           string `json:"name"`
	TableType      string `json:"-"`
	Engine         string `json:"-"`
	Comment        string `json:"-"`
	RowCount       int64  `json:"rowCount"`
	DataSizeBytes  int64  `json:"dataSizeBytes"`
	IndexSizeBytes int64  `json:"indexSizeBytes"`
}

func ReadMySQLCapacity(ctx context.Context, db *sql.DB, includeIdentity bool, limit int) (*MySQLCapacity, error) {
	result := &MySQLCapacity{}
	fresh, err := mysqlstats.WithFresh(ctx, db, func(conn *sql.Conn) error {
		if includeIdentity {
			if err := conn.QueryRowContext(ctx, "SELECT @@GLOBAL.server_uuid").Scan(&result.Identity); err != nil {
				return err
			}
		}
		var err error
		result.Schemas, err = collectMySQLSchemas(ctx, conn, limit)
		if err != nil {
			return err
		}
		result.Tables, err = collectMySQLTables(ctx, conn, limit)
		return err
	})
	if err != nil {
		return nil, err
	}
	result.Fresh = fresh
	return result, nil
}

func (r CapacityReport) Valid() bool {
	engine := ReportEngine(r.Engine)
	if !EngineSupported(engine) {
		return false
	}
	switch r.Status {
	case StatusFailed, StatusCredentials, StatusUnreachable, StatusPermissionDenied, StatusCapacityTooLarge,
		StatusIncomplete, StatusIdentityChanged:
		return r.Catalog == nil && r.PostgreSQL == nil && r.Redis == nil
	case StatusOK:
		switch engine {
		case EngineMySQL:
			return r.Catalog != nil && r.PostgreSQL == nil && r.Redis == nil && r.Catalog.valid()
		case EnginePostgreSQL:
			return r.Catalog == nil && r.PostgreSQL != nil && r.Redis == nil && r.PostgreSQL.valid()
		case EngineRedis:
			return r.Catalog == nil && r.PostgreSQL == nil && r.Redis != nil && r.Redis.valid()
		}
	default:
		return false
	}
	return false
}

func (r *MySQLCapacity) valid() bool {
	if _, err := uuid.Parse(r.Identity); err != nil || len(r.Identity) != 36 ||
		len(r.Schemas) > MaxCapacityObjects || len(r.Tables) > MaxCapacityObjects {
		return false
	}
	return validSQLCapacity(r.Schemas, r.Tables)
}

func validSQLCapacity(schemaItems []*SchemaCapacity, tableItems []*TableCapacity) bool {
	schemas := make(map[string]struct{}, len(schemaItems))
	var totalSchemaSize, totalTableSize, rows int64
	for _, schema := range schemaItems {
		if schema == nil || !validCapacityName(schema.SchemaName) || schema.TableCount < 0 || schema.SizeBytes < 0 ||
			totalSchemaSize > math.MaxInt64-schema.SizeBytes {
			return false
		}
		if _, exists := schemas[schema.SchemaName]; exists {
			return false
		}
		schemas[schema.SchemaName] = struct{}{}
		totalSchemaSize += schema.SizeBytes
	}
	type tableKey struct{ schema, table string }
	tables := make(map[tableKey]struct{}, len(tableItems))
	for _, table := range tableItems {
		if table == nil || !validCapacityName(table.SchemaName) || !validCapacityName(table.Name) ||
			table.RowCount < 0 || table.DataSizeBytes < 0 || table.IndexSizeBytes < 0 ||
			totalTableSize > math.MaxInt64-table.DataSizeBytes ||
			totalTableSize+table.DataSizeBytes > math.MaxInt64-table.IndexSizeBytes || rows > math.MaxInt64-table.RowCount {
			return false
		}
		key := tableKey{table.SchemaName, table.Name}
		if _, exists := tables[key]; exists {
			return false
		}
		tables[key] = struct{}{}
		totalTableSize += table.DataSizeBytes + table.IndexSizeBytes
		rows += table.RowCount
	}
	return true
}

func validCapacityName(name string) bool {
	return strings.TrimSpace(name) != "" && len(name) <= 256 && !strings.ContainsRune(name, 0)
}

func collectMySQLSchemas(ctx context.Context, db *sql.Conn, limit int) ([]*SchemaCapacity, error) {
	rows, err := db.QueryContext(ctx, `
SELECT
	s.SCHEMA_NAME,
	COALESCE(s.DEFAULT_CHARACTER_SET_NAME, ''),
	COALESCE(s.DEFAULT_COLLATION_NAME, ''),
	COALESCE(SUM(COALESCE(t.DATA_LENGTH, 0) + COALESCE(t.INDEX_LENGTH, 0)), 0),
	COUNT(t.TABLE_NAME)
FROM information_schema.SCHEMATA s
LEFT JOIN information_schema.TABLES t ON t.TABLE_SCHEMA = s.SCHEMA_NAME
WHERE UPPER(s.SCHEMA_NAME) NOT IN ('INFORMATION_SCHEMA', 'MYSQL', 'PERFORMANCE_SCHEMA', 'SYS', 'METRICS_SCHEMA', 'INSPECTION_SCHEMA', 'OCEANBASE', '__RECYCLEBIN')
GROUP BY s.SCHEMA_NAME, s.DEFAULT_CHARACTER_SET_NAME, s.DEFAULT_COLLATION_NAME
ORDER BY s.SCHEMA_NAME`)
	if err != nil {
		return nil, fmt.Errorf("读取 Schema 元数据失败: %w", err)
	}
	defer rows.Close()

	items := make([]*SchemaCapacity, 0)
	for rows.Next() {
		if limit > 0 && len(items) >= limit {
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

func collectMySQLTables(ctx context.Context, db *sql.Conn, limit int) ([]*TableCapacity, error) {
	rows, err := db.QueryContext(ctx, `
SELECT
	TABLE_SCHEMA,
	TABLE_NAME,
	COALESCE(TABLE_TYPE, ''),
	COALESCE(ENGINE, ''),
	COALESCE(TABLE_ROWS, 0),
	COALESCE(DATA_LENGTH, 0),
	COALESCE(INDEX_LENGTH, 0),
	COALESCE(TABLE_COMMENT, '')
FROM information_schema.TABLES
WHERE UPPER(TABLE_SCHEMA) NOT IN ('INFORMATION_SCHEMA', 'MYSQL', 'PERFORMANCE_SCHEMA', 'SYS', 'METRICS_SCHEMA', 'INSPECTION_SCHEMA', 'OCEANBASE', '__RECYCLEBIN')
ORDER BY TABLE_SCHEMA, TABLE_NAME`)
	if err != nil {
		return nil, fmt.Errorf("读取表元数据失败: %w", err)
	}
	defer rows.Close()

	items := make([]*TableCapacity, 0)
	for rows.Next() {
		if limit > 0 && len(items) >= limit {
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
