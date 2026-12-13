package database

import (
	"context"
	"strings"
	"time"

	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	"gorm.io/gorm"
)

type operationLockRepo struct {
	db *gorm.DB
}

func NewOperationLockRepo(db *gorm.DB) dbbiz.OperationLockRepo {
	return &operationLockRepo{db: db}
}

func (r *operationLockRepo) TryAcquire(ctx context.Context, key, owner string, ttl time.Duration) (bool, error) {
	key = strings.TrimSpace(key)
	owner = strings.TrimSpace(owner)
	if key == "" || owner == "" {
		return false, nil
	}
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	now := time.Now()
	expiresAt := now.Add(ttl)
	item := &dbbiz.DatabaseOperationLock{
		LockKey:   key,
		Owner:     owner,
		ExpiresAt: &expiresAt,
	}
	if err := r.db.WithContext(ctx).Create(item).Error; err == nil {
		return true, nil
	}
	result := r.db.WithContext(ctx).
		Unscoped().
		Model(&dbbiz.DatabaseOperationLock{}).
		Where("lock_key = ? AND (deleted_at IS NOT NULL OR expires_at IS NULL OR expires_at < ?)", key, now).
		Updates(map[string]any{
			"deleted_at": nil,
			"owner":      owner,
			"expires_at": expiresAt,
			"updated_at": now,
		})
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

func (r *operationLockRepo) Release(ctx context.Context, key, owner string) error {
	key = strings.TrimSpace(key)
	owner = strings.TrimSpace(owner)
	if key == "" || owner == "" {
		return nil
	}
	return r.db.WithContext(ctx).
		Unscoped().
		Where("lock_key = ? AND owner = ?", key, owner).
		Delete(&dbbiz.DatabaseOperationLock{}).Error
}

type protectionBootstrapJobRepo struct {
	db *gorm.DB
}

func NewProtectionBootstrapJobRepo(db *gorm.DB) dbbiz.ProtectionBootstrapJobRepo {
	return &protectionBootstrapJobRepo{db: db}
}

func (r *protectionBootstrapJobRepo) Create(ctx context.Context, item *dbbiz.DatabaseProtectionBootstrapJob) error {
	return r.db.WithContext(ctx).Create(item).Error
}

func (r *protectionBootstrapJobRepo) Update(ctx context.Context, item *dbbiz.DatabaseProtectionBootstrapJob) error {
	return r.db.WithContext(ctx).Save(item).Error
}

func (r *protectionBootstrapJobRepo) GetByID(ctx context.Context, id uint) (*dbbiz.DatabaseProtectionBootstrapJob, error) {
	var item dbbiz.DatabaseProtectionBootstrapJob
	if err := r.db.WithContext(ctx).First(&item, id).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *protectionBootstrapJobRepo) List(ctx context.Context, req *dbbiz.DatabaseProtectionBootstrapJobListRequest) ([]*dbbiz.DatabaseProtectionBootstrapJob, int64, error) {
	var (
		items []*dbbiz.DatabaseProtectionBootstrapJob
		total int64
	)
	query := r.db.WithContext(ctx).Model(&dbbiz.DatabaseProtectionBootstrapJob{})
	if req != nil {
		query = applyAllowedInstanceFilter(query, "instance_id", req.RestrictToAllowed, req.AllowedInstanceIDs)
		if req.InstanceID > 0 {
			query = query.Where("instance_id = ?", req.InstanceID)
		}
		if req.SourceInstanceID > 0 {
			query = query.Where("source_instance_id = ?", req.SourceInstanceID)
		}
		if req.RunnerHostID > 0 {
			query = query.Where("runner_host_id = ?", req.RunnerHostID)
		}
		if status := strings.TrimSpace(req.Status); status != "" {
			query = query.Where("status = ?", status)
		}
	}
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	page, pageSize := normalizeRepoPage(reqPage(req), reqPageSize(req))
	if err := query.Order("id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&items).Error; err != nil {
		return nil, 0, err
	}
	return items, total, nil
}
