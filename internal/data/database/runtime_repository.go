package database

import (
	"context"
	"strings"

	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type restoreRuntimeProfileRepo struct {
	db *gorm.DB
}

func NewRestoreRuntimeProfileRepo(db *gorm.DB) dbbiz.RestoreRuntimeProfileRepo {
	return &restoreRuntimeProfileRepo{db: db}
}

func (r *restoreRuntimeProfileRepo) Create(ctx context.Context, item *dbbiz.DatabaseRestoreRuntimeProfile) error {
	return r.db.WithContext(ctx).Create(item).Error
}

func (r *restoreRuntimeProfileRepo) Update(ctx context.Context, item *dbbiz.DatabaseRestoreRuntimeProfile) error {
	return r.db.WithContext(ctx).Save(item).Error
}

func (r *restoreRuntimeProfileRepo) Delete(ctx context.Context, id uint) error {
	return r.db.WithContext(ctx).Delete(&dbbiz.DatabaseRestoreRuntimeProfile{}, id).Error
}

func (r *restoreRuntimeProfileRepo) GetByID(ctx context.Context, id uint) (*dbbiz.DatabaseRestoreRuntimeProfile, error) {
	var item dbbiz.DatabaseRestoreRuntimeProfile
	if err := r.db.WithContext(ctx).First(&item, id).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *restoreRuntimeProfileRepo) List(ctx context.Context, req *dbbiz.DatabaseRestoreRuntimeProfileListRequest) ([]*dbbiz.DatabaseRestoreRuntimeProfile, int64, error) {
	var (
		items []*dbbiz.DatabaseRestoreRuntimeProfile
		total int64
	)
	query := r.db.WithContext(ctx).Model(&dbbiz.DatabaseRestoreRuntimeProfile{})
	if req != nil {
		if keyword := strings.TrimSpace(req.Keyword); keyword != "" {
			like := "%" + keyword + "%"
			query = query.Where("name LIKE ? OR container_image LIKE ?", like, like)
		}
		if engine := strings.TrimSpace(req.Engine); engine != "" {
			query = query.Where("engine = ?", engine)
		}
		if req.ScopeInstanceID > 0 {
			query = query.Where("scope_instance_id = ?", req.ScopeInstanceID)
		}
		if req.RunnerHostID > 0 {
			query = query.Where("runner_host_id = ?", req.RunnerHostID)
		}
		if req.Enabled != "" {
			query = query.Where("enabled = ?", req.Enabled == "true" || req.Enabled == "1")
		}
	}
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	page, pageSize := runtimeRepoPage(req), runtimeRepoPageSize(req)
	if err := query.Order("id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&items).Error; err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

type instanceRuntimeManifestRepo struct {
	db *gorm.DB
}

func NewInstanceRuntimeManifestRepo(db *gorm.DB) dbbiz.InstanceRuntimeManifestRepo {
	return &instanceRuntimeManifestRepo{db: db}
}

func (r *instanceRuntimeManifestRepo) UpsertByInstanceID(ctx context.Context, item *dbbiz.DatabaseInstanceRuntimeManifest) error {
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "instance_id"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"engine", "version", "version_major", "manifest_json", "status", "last_probe_at", "last_error", "updated_at",
		}),
	}).Create(item).Error
}

func (r *instanceRuntimeManifestRepo) GetByInstanceID(ctx context.Context, instanceID uint) (*dbbiz.DatabaseInstanceRuntimeManifest, error) {
	var item dbbiz.DatabaseInstanceRuntimeManifest
	if err := r.db.WithContext(ctx).Where("instance_id = ?", instanceID).First(&item).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *instanceRuntimeManifestRepo) List(ctx context.Context, req *dbbiz.DatabaseInstanceRuntimeManifestListRequest) ([]*dbbiz.DatabaseInstanceRuntimeManifest, int64, error) {
	var (
		items []*dbbiz.DatabaseInstanceRuntimeManifest
		total int64
	)
	query := r.db.WithContext(ctx).Model(&dbbiz.DatabaseInstanceRuntimeManifest{})
	if req != nil {
		if req.InstanceID > 0 {
			query = query.Where("instance_id = ?", req.InstanceID)
		}
		if engine := strings.TrimSpace(req.Engine); engine != "" {
			query = query.Where("engine = ?", engine)
		}
		if status := strings.TrimSpace(req.Status); status != "" {
			query = query.Where("status = ?", status)
		}
	}
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	page, pageSize := manifestRepoPage(req), manifestRepoPageSize(req)
	if err := query.Order("id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&items).Error; err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

func runtimeRepoPage(req *dbbiz.DatabaseRestoreRuntimeProfileListRequest) int {
	if req == nil || req.Page <= 0 {
		return 1
	}
	return req.Page
}

func runtimeRepoPageSize(req *dbbiz.DatabaseRestoreRuntimeProfileListRequest) int {
	if req == nil || req.PageSize <= 0 {
		return 10
	}
	if req.PageSize > 200 {
		return 200
	}
	return req.PageSize
}

func manifestRepoPage(req *dbbiz.DatabaseInstanceRuntimeManifestListRequest) int {
	if req == nil || req.Page <= 0 {
		return 1
	}
	return req.Page
}

func manifestRepoPageSize(req *dbbiz.DatabaseInstanceRuntimeManifestListRequest) int {
	if req == nil || req.PageSize <= 0 {
		return 10
	}
	if req.PageSize > 200 {
		return 200
	}
	return req.PageSize
}
