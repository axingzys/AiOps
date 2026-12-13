package database

import (
	"context"
	"fmt"
	"time"
)

type PostgreSQLInventoryRow struct {
	DatabaseName        string `json:"databaseName"`
	Owner               string `json:"owner"`
	IsInitial           bool   `json:"isInitial"`
	IsTemplate          bool   `json:"isTemplate"`
	AllowsConnections   bool   `json:"allowsConnections"`
	HasConnectPrivilege bool   `json:"hasConnectPrivilege"`
	SizeBytes           *int64 `json:"sizeBytes,omitempty"`
	Connections         *int64 `json:"connections,omitempty"`
}

type PostgreSQLInventory struct {
	ObservedAt time.Time                `json:"observedAt"`
	Databases  []PostgreSQLInventoryRow `json:"databases"`
}

// PostgreSQLDatabaseInventory reads the shared catalog without opening a
// connection to each child database or replacing the saved structure catalog.
func (uc *UseCase) PostgreSQLDatabaseInventory(ctx context.Context, instanceID uint, sizes, connections bool) (*PostgreSQLInventory, string, error) {
	instance, err := uc.instanceRepo.GetByID(ctx, instanceID)
	if err != nil || instance == nil {
		return nil, "", fmt.Errorf("数据库实例不存在")
	}
	if instance.DBType != DBTypePostgreSQL || instance.Status != DatabaseInstanceStatusEnabled {
		return nil, "", fmt.Errorf("数据库清单需要已启用的 PostgreSQL 实例")
	}
	target, err := uc.ResolveDatabaseTarget(ctx, instanceID, "")
	if err != nil {
		return nil, "", err
	}
	credential, err := uc.resolveDiagnosableCredential(ctx, instance)
	if err != nil || credential == nil {
		return nil, "", fmt.Errorf("连接凭据不可用")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	initial := *instance
	initial.ConnectionDatabase = target.InitialDatabase
	db, release, err := acquirePostgreSQLDB(ctx, &initial, credential)
	if err != nil {
		return nil, "", fmt.Errorf("连接 PostgreSQL 初始数据库失败: %w", err)
	}
	defer release()
	rows, err := db.QueryContext(ctx, `
SELECT d.datname, pg_get_userbyid(d.datdba), d.datistemplate, d.datallowconn,
       has_database_privilege(d.oid, 'CONNECT'),
       CASE WHEN $1::boolean AND d.datallowconn AND has_database_privilege(d.oid, 'CONNECT')
            THEN pg_database_size(d.oid) END,
       CASE WHEN $2::boolean AND s.numbackends IS NOT NULL
            THEN GREATEST(s.numbackends - CASE WHEN d.datname = current_database() THEN 1 ELSE 0 END, 0) END
FROM pg_catalog.pg_database d
LEFT JOIN pg_catalog.pg_stat_database s ON s.datid = d.oid
WHERE ($3::boolean OR NOT d.datistemplate)
  AND ($4::boolean OR (d.datallowconn AND has_database_privilege(d.oid, 'CONNECT')))
ORDER BY d.datname`, sizes, connections, instance.ShowTemplateDatabases, instance.ShowUnavailableDatabases)
	if err != nil {
		return nil, "", fmt.Errorf("读取 PostgreSQL 数据库清单失败: %w", err)
	}
	defer rows.Close()
	inventory := &PostgreSQLInventory{ObservedAt: time.Now(), Databases: []PostgreSQLInventoryRow{}}
	for rows.Next() {
		var row PostgreSQLInventoryRow
		if err := rows.Scan(&row.DatabaseName, &row.Owner, &row.IsTemplate, &row.AllowsConnections,
			&row.HasConnectPrivilege, &row.SizeBytes, &row.Connections); err != nil {
			return nil, "", err
		}
		row.IsInitial = row.DatabaseName == target.InitialDatabase
		inventory.Databases = append(inventory.Databases, row)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	return inventory, target.InitialDatabase, nil
}
