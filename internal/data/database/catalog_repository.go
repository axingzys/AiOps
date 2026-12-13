package database

import (
	"context"
	"time"

	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type catalogRepo struct{ db *gorm.DB }

func NewDatabaseCatalogRepo(db *gorm.DB) dbbiz.DatabaseCatalogRepo { return &catalogRepo{db: db} }

func (r *catalogRepo) List(ctx context.Context, instanceID uint) ([]*dbbiz.DatabaseCatalog, error) {
	items := make([]*dbbiz.DatabaseCatalog, 0)
	err := r.db.WithContext(ctx).Where("instance_id = ?", instanceID).Order("database_name").Find(&items).Error
	return items, err
}

func (r *catalogRepo) Replace(ctx context.Context, instanceID uint, items []*dbbiz.DatabaseCatalog) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		names := make([]string, 0, len(items))
		for _, item := range items {
			names = append(names, item.DatabaseName)
			// A recreated database invalidates the old structural snapshot.
			var old dbbiz.DatabaseCatalog
			if err := tx.Where("instance_id = ? AND database_name = ?", instanceID, item.DatabaseName).Take(&old).Error; err != nil && err != gorm.ErrRecordNotFound {
				return err
			}
			if old.ID != 0 && old.OID != 0 && old.OID != item.OID {
				for _, model := range databaseMetadataModels() {
					if err := tx.Unscoped().Where("instance_id = ? AND database_name = ?", instanceID, item.DatabaseName).Delete(model).Error; err != nil {
						return err
					}
				}
				if err := tx.Model(&old).Updates(map[string]any{"sync_status": "pending", "last_sync_at": nil, "sync_error": ""}).Error; err != nil {
					return err
				}
			}
			if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "instance_id"}, {Name: "database_name"}}, DoUpdates: clause.AssignmentColumns([]string{"oid", "owner", "encoding", "collation", "is_template", "allows_connections", "has_connect_privilege", "last_seen_at", "updated_at", "deleted_at"})}).Create(item).Error; err != nil {
				return err
			}
		}
		// Remove snapshots for disappeared databases now, so a later database
		// created with the same name cannot inherit an orphaned snapshot.
		for _, model := range databaseMetadataModels() {
			query := tx.Unscoped().Where("instance_id = ? AND database_name <> ''", instanceID)
			if len(names) > 0 {
				query = query.Where("database_name NOT IN ?", names)
			}
			if err := query.Delete(model).Error; err != nil {
				return err
			}
		}
		query := tx.Unscoped().Where("instance_id = ?", instanceID)
		if len(names) > 0 {
			query = query.Where("database_name NOT IN ?", names)
		}
		return query.Delete(&dbbiz.DatabaseCatalog{}).Error
	})
}

func (r *catalogRepo) SetSyncStatus(ctx context.Context, instanceID uint, name, status, message string) error {
	values := map[string]any{"sync_status": status, "sync_error": message}
	if status == "success" {
		values["last_sync_at"] = time.Now()
	}
	item := &dbbiz.DatabaseCatalog{InstanceID: instanceID, DatabaseName: name, LastSeenAt: time.Now(), SyncStatus: status, SyncError: message, AllowsConnections: status == "success", HasConnectPrivilege: status == "success"}
	if status == "success" {
		now := time.Now()
		item.LastSyncAt = &now
	}
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "instance_id"}, {Name: "database_name"}}, DoUpdates: clause.Assignments(values)}).Create(item).Error
}

func databaseMetadataModels() []any {
	return []any{&dbbiz.DatabaseTableRelation{}, &dbbiz.DatabaseIndex{}, &dbbiz.DatabaseColumn{}, &dbbiz.DatabaseTable{}, &dbbiz.DatabaseSchema{}}
}

func databaseMetadataScope(ctx context.Context, instanceID uint) func(*gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		return db.Where("database_name = ?", dbbiz.DatabaseNameForInstance(ctx, instanceID))
	}
}

func capacityDatabaseScope(ctx context.Context, instanceID uint) func(*gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		db = db.Scopes(resourceDatabaseScope(ctx, "database_capacity_snapshots"))
		target := dbbiz.DatabaseTargetFromContext(ctx)
		if target.InstanceID == instanceID {
			return db.Where("database_name = ?", target.DatabaseName)
		}
		return db.Where(`database_name = COALESCE((SELECT CASE WHEN i.db_type = 'postgresql' THEN COALESCE(NULLIF(TRIM(i.default_database), ''), (SELECT TRIM(c.username) FROM credentials c WHERE c.id = i.credential_id)) ELSE '' END FROM database_instances i WHERE i.id = ?), '') COLLATE utf8mb4_0900_bin`, instanceID)
	}
}
