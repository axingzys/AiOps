package database

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
)

type databaseTargetKey struct{}

type DatabaseTarget struct {
	InstanceID      uint
	DatabaseName    string
	InitialDatabase string
}

// WithDatabaseTarget carries an immutable target, never changing saved asset configuration.
func WithDatabaseTarget(ctx context.Context, target DatabaseTarget) context.Context {
	return context.WithValue(ctx, databaseTargetKey{}, target)
}

func DatabaseTargetFromContext(ctx context.Context) DatabaseTarget {
	target, _ := ctx.Value(databaseTargetKey{}).(DatabaseTarget)
	return target
}

func DatabaseNameForInstance(ctx context.Context, instanceID uint) string {
	target := DatabaseTargetFromContext(ctx)
	if target.InstanceID == instanceID {
		return target.DatabaseName
	}
	return ""
}

func withRequestedDatabase(ctx context.Context, instanceID uint, name string) context.Context {
	if name == "" {
		return ctx
	}
	return WithDatabaseTarget(ctx, DatabaseTarget{InstanceID: instanceID, DatabaseName: name})
}

func (uc *UseCase) ResolveDatabaseTarget(ctx context.Context, instanceID uint, name string) (DatabaseTarget, error) {
	item, err := uc.instanceRepo.GetByID(ctx, instanceID)
	if err != nil {
		return DatabaseTarget{}, fmt.Errorf("数据库实例不存在")
	}
	if normalizeDBType(item.DBType) != DBTypePostgreSQL {
		if name != "" {
			return DatabaseTarget{}, fmt.Errorf("该引擎暂不支持独立数据库选择")
		}
		return DatabaseTarget{InstanceID: instanceID}, nil
	}
	initial := strings.TrimSpace(item.DefaultDatabase)
	if initial == "" {
		if uc.credentialResolver == nil {
			return DatabaseTarget{}, fmt.Errorf("连接凭据解析器未配置")
		}
		credential, err := uc.credentialResolver(ctx, item.CredentialID)
		if err != nil || credential == nil {
			return DatabaseTarget{}, fmt.Errorf("凭据不存在")
		}
		initial = strings.TrimSpace(credential.Username)
	}
	if name == "" {
		name = initial
	}
	if name == "" || len(name) > 150 || strings.ContainsRune(name, '\x00') {
		return DatabaseTarget{}, fmt.Errorf("无效的 PostgreSQL 数据库名")
	}
	return DatabaseTarget{InstanceID: instanceID, DatabaseName: name, InitialDatabase: initial}, nil
}

func (uc *UseCase) resolveDatabaseInstance(ctx context.Context, item *DatabaseInstance) (context.Context, *DatabaseInstance, error) {
	requested := DatabaseNameForInstance(ctx, item.ID)
	if normalizeDBType(item.DBType) != DBTypePostgreSQL {
		if requested != "" {
			return ctx, nil, fmt.Errorf("该引擎暂不支持独立数据库选择")
		}
		return ctx, item, nil
	}
	target, err := uc.ResolveDatabaseTarget(ctx, item.ID, requested)
	if err != nil {
		return ctx, nil, err
	}
	copy := *item
	copy.ConnectionDatabase = target.DatabaseName
	return WithDatabaseTarget(ctx, target), &copy, nil
}

type DatabaseCatalog struct {
	gorm.Model
	InstanceID          uint       `gorm:"not null;uniqueIndex:idx_database_catalog" json:"instanceId"`
	DatabaseName        string     `gorm:"type:varchar(150);not null;uniqueIndex:idx_database_catalog" json:"databaseName"`
	OID                 int64      `gorm:"column:oid" json:"oid"`
	Owner               string     `gorm:"type:varchar(150)" json:"owner"`
	Encoding            string     `gorm:"type:varchar(80)" json:"encoding"`
	Collation           string     `gorm:"type:varchar(150)" json:"collation"`
	IsTemplate          bool       `json:"isTemplate"`
	AllowsConnections   bool       `json:"allowsConnections"`
	HasConnectPrivilege bool       `json:"hasConnectPrivilege"`
	LastSeenAt          time.Time  `json:"lastSeenAt"`
	LastSyncAt          *time.Time `json:"lastSyncAt,omitempty"`
	SyncStatus          string     `gorm:"type:varchar(30)" json:"syncStatus"`
	SyncError           string     `gorm:"type:varchar(500)" json:"syncError,omitempty"`
	IsInitial           bool       `gorm:"-" json:"isInitial"`
	Permissions         uint       `gorm:"-" json:"permissions"`
}

func (DatabaseCatalog) TableName() string { return "database_catalogs" }

type DatabaseCatalogRepo interface {
	List(context.Context, uint) ([]*DatabaseCatalog, error)
	Replace(context.Context, uint, []*DatabaseCatalog) error
	SetSyncStatus(context.Context, uint, string, string, string) error
}

func (uc *UseCase) WithDatabaseCatalogRepo(repo DatabaseCatalogRepo) *UseCase {
	uc.catalogRepo = repo
	return uc
}

// Optional extension retains compatibility with existing permission implementations.
type DatabaseScopePermissionRepo interface {
	GetUserDatabaseGrants(context.Context, uint, uint) ([]*DatabaseInstancePermission, error)
}

func DatabaseGrantAllows(grant *DatabaseInstancePermission, name, initial string) bool {
	switch grant.DatabaseScope {
	case "all":
		return true
	case "selected":
		var names []string
		if json.Unmarshal([]byte(grant.DatabaseNames), &names) != nil {
			return false
		}
		for _, allowed := range names {
			if allowed == name {
				return true
			}
		}
		return false
	default:
		return name == initial
	}
}

func (uc *UseCase) getQueryTargetInstance(ctx context.Context, instanceID uint) (*DatabaseInstance, error) {
	item, err := uc.instanceRepo.GetByID(ctx, instanceID)
	if err != nil {
		return nil, fmt.Errorf("数据库实例不存在")
	}
	_, target, err := uc.resolveDatabaseInstance(ctx, item)
	return target, err
}

type databaseAuditAccessKey struct{}
type DatabaseAuditAccess struct {
	UserID        uint
	Required      uint
	Compatibility bool
	Strict        bool
}

func WithDatabaseAuditAccess(ctx context.Context, access DatabaseAuditAccess) context.Context {
	return context.WithValue(ctx, databaseAuditAccessKey{}, access)
}
func DatabaseAuditAccessFromContext(ctx context.Context) (DatabaseAuditAccess, bool) {
	access, ok := ctx.Value(databaseAuditAccessKey{}).(DatabaseAuditAccess)
	return access, ok
}
