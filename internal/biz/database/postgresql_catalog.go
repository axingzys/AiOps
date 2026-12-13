package database

import (
	"context"
	"fmt"
	"time"
)

func (uc *UseCase) ListDatabases(ctx context.Context, instanceID uint, refresh bool) ([]*DatabaseCatalog, error) {
	instance, err := uc.instanceRepo.GetByID(ctx, instanceID)
	if err != nil {
		return nil, fmt.Errorf("数据库实例不存在")
	}
	if instance.DBType != DBTypePostgreSQL {
		return nil, fmt.Errorf("当前仅 PostgreSQL 支持数据库目录")
	}
	if instance.Status != DatabaseInstanceStatusEnabled {
		return nil, fmt.Errorf("数据库实例已禁用")
	}
	target, err := uc.ResolveDatabaseTarget(ctx, instanceID, "")
	if err != nil {
		return nil, err
	}
	if uc.catalogRepo == nil {
		return nil, fmt.Errorf("数据库目录仓库未配置")
	}
	items, err := uc.catalogRepo.List(ctx, instanceID)
	if err != nil {
		return nil, err
	}
	if refresh || (len(items) == 0 && instance.ShowAllDatabases) {
		if uc.credentialResolver == nil {
			return nil, fmt.Errorf("连接凭据解析器未配置")
		}
		credential, err := uc.credentialResolver(ctx, instance.CredentialID)
		if err != nil {
			return nil, fmt.Errorf("凭据不存在")
		}
		items, err = collectPostgreSQLDatabases(ctx, instance, credential)
		if err != nil {
			return nil, err
		}
		if err = uc.catalogRepo.Replace(ctx, instanceID, items); err != nil {
			return nil, err
		}
		items, err = uc.catalogRepo.List(ctx, instanceID)
		if err != nil {
			return nil, err
		}
	}
	result := make([]*DatabaseCatalog, 0, len(items))
	for _, item := range items {
		item.IsInitial = item.DatabaseName == target.InitialDatabase
		if !instance.ShowAllDatabases && !item.IsInitial {
			continue
		}
		if item.IsTemplate && !instance.ShowTemplateDatabases {
			continue
		}
		if (!item.AllowsConnections || !item.HasConnectPrivilege) && !instance.ShowUnavailableDatabases {
			continue
		}
		result = append(result, item)
	}
	if len(items) == 0 && !instance.ShowAllDatabases {
		result = append(result, &DatabaseCatalog{InstanceID: instanceID, DatabaseName: target.InitialDatabase, IsInitial: true, AllowsConnections: true, HasConnectPrivilege: true, SyncStatus: "unknown"})
	}
	return result, nil
}

func collectPostgreSQLDatabases(ctx context.Context, instance *DatabaseInstance, credential *ConnectionCredential) ([]*DatabaseCatalog, error) {
	// Discovery always uses the saved initial database, independent of editor selection.
	copy := *instance
	copy.ConnectionDatabase = ""
	db, release, err := acquirePostgreSQLDB(ctx, &copy, credential)
	if err != nil {
		return nil, err
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	rows, err := db.QueryContext(ctx, `SELECT d.oid::bigint, d.datname, pg_get_userbyid(d.datdba),
pg_encoding_to_char(d.encoding), d.datcollate, d.datistemplate, d.datallowconn,
has_database_privilege(current_user, d.oid, 'CONNECT')
FROM pg_catalog.pg_database d ORDER BY d.datname`)
	if err != nil {
		return nil, fmt.Errorf("发现 PostgreSQL 数据库失败: %w", err)
	}
	defer rows.Close()
	items := make([]*DatabaseCatalog, 0)
	for rows.Next() {
		item := &DatabaseCatalog{InstanceID: instance.ID, LastSeenAt: time.Now(), SyncStatus: "pending"}
		if err := rows.Scan(&item.OID, &item.DatabaseName, &item.Owner, &item.Encoding, &item.Collation, &item.IsTemplate, &item.AllowsConnections, &item.HasConnectPrivilege); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// GetPermissionPreviewTargets reads the configured instance and existing catalog
// only. Permission preview never refreshes metadata or opens an instance connection.
func (uc *UseCase) GetPermissionPreviewTargets(ctx context.Context, instanceID uint) (*DatabaseInstance, []DatabaseTarget, error) {
	instance, err := uc.instanceRepo.GetByID(ctx, instanceID)
	if err != nil {
		return nil, nil, fmt.Errorf("数据库实例不存在")
	}
	initial, err := uc.ResolveDatabaseTarget(ctx, instanceID, "")
	if err != nil {
		return nil, nil, err
	}
	targets := []DatabaseTarget{initial}
	if initial.DatabaseName == "" || uc.catalogRepo == nil {
		return instance, targets, nil
	}
	items, err := uc.catalogRepo.List(ctx, instanceID)
	if err != nil {
		return nil, nil, err
	}
	for _, entry := range items {
		if entry.DatabaseName == initial.DatabaseName {
			continue
		}
		target := initial
		target.DatabaseName = entry.DatabaseName
		targets = append(targets, target)
	}
	return instance, targets, nil
}
