// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy of
// this software and associated documentation files (the "Software"), to deal in
// the Software without restriction, including without limitation the rights to
// use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of
// the Software, and to permit persons to whom the Software is furnished to do so,
// subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS
// FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR
// COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER
// IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN
// CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.

package asset

import (
	"context"

	"github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/gorm"
)

type assetGroupRepo struct {
	db *gorm.DB
}

func NewAssetGroupRepo(db *gorm.DB) asset.AssetGroupRepo {
	return &assetGroupRepo{db: db}
}

func (r *assetGroupRepo) Create(ctx context.Context, group *asset.AssetGroup) error {
	return r.db.WithContext(ctx).Create(group).Error
}

func (r *assetGroupRepo) Update(ctx context.Context, group *asset.AssetGroup) error {
	return r.db.WithContext(ctx).Model(&asset.AssetGroup{}).Where("id = ?", group.ID).Updates(map[string]any{
		"parent_id":   group.ParentID,
		"name":        group.Name,
		"code":        group.Code,
		"category":    group.Category,
		"description": group.Description,
		"sort":        group.Sort,
		"status":      group.Status,
	}).Error
}

func (r *assetGroupRepo) Delete(ctx context.Context, id uint) error {
	return r.DeleteWithOptions(ctx, id, asset.AssetGroupDeleteOptions{})
}

func (r *assetGroupRepo) DeleteWithOptions(ctx context.Context, id uint, opts asset.AssetGroupDeleteOptions) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var target asset.AssetGroup
		if err := tx.First(&target, id).Error; err != nil {
			return err
		}
		// 检查是否有子分组
		var count int64
		if err := tx.Model(&asset.AssetGroup{}).Where("parent_id = ?", id).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return asset.ErrAssetGroupHasChildren
		}
		var hostCount int64
		if err := tx.Model(&asset.Host{}).Where("group_id = ?", id).Count(&hostCount).Error; err != nil {
			return err
		}
		if hostCount > 0 {
			if !opts.RelocateHosts {
				return asset.ErrAssetGroupHasHosts
			}
			if opts.TargetGroupID == id {
				return asset.ErrInvalidTargetAssetGroup
			}
			if opts.TargetGroupID > 0 {
				var destCount int64
				if err := tx.Model(&asset.AssetGroup{}).Where("id = ?", opts.TargetGroupID).Count(&destCount).Error; err != nil {
					return err
				}
				if destCount == 0 {
					return asset.ErrInvalidTargetAssetGroup
				}
			}
			if err := tx.Model(&asset.Host{}).Where("group_id = ?", id).Update("group_id", opts.TargetGroupID).Error; err != nil {
				return err
			}
		}
		if err := tx.Table("sys_role_asset_permission").Where("asset_group_id = ? AND deleted_at IS NULL", id).
			Update("deleted_at", gorm.Expr("NOW()")).Error; err != nil {
			return err
		}
		if tx.Migrator().HasTable("sys_user_asset_permission") {
			if err := tx.Table("sys_user_asset_permission").Where("asset_group_id = ? AND deleted_at IS NULL", id).
				Update("deleted_at", gorm.Expr("NOW()")).Error; err != nil {
				return err
			}
		}
		_ = tx.Model(&asset.AgentSiteGateway{}).Where("default_group_id = ?", id).Update("default_group_id", 0).Error

		// 硬删除分组
		return tx.Unscoped().Delete(&asset.AssetGroup{}, id).Error
	})
}

func (r *assetGroupRepo) ReorderSiblings(ctx context.Context, movedID, newParentID uint, orderedSiblingIDs []uint) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&asset.AssetGroup{}).Where("id = ?", movedID).Update("parent_id", newParentID).Error; err != nil {
			return err
		}
		for idx, siblingID := range orderedSiblingIDs {
			if err := tx.Model(&asset.AssetGroup{}).Where("id = ?", siblingID).Update("sort", (idx+1)*10).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *assetGroupRepo) GetByID(ctx context.Context, id uint) (*asset.AssetGroup, error) {
	var group asset.AssetGroup
	err := r.db.WithContext(ctx).First(&group, id).Error
	return &group, err
}

func (r *assetGroupRepo) CountHostsByGroup(ctx context.Context, accessibleHostIDs []uint) (map[uint]int, error) {
	hostCounts := make(map[uint]int)
	query, noRows := filterAccessibleHosts(r.db.WithContext(ctx).Model(&asset.Host{}), accessibleHostIDs)
	if noRows {
		return hostCounts, nil
	}
	var results []struct {
		GroupID uint
		Count   int
	}
	if err := query.
		Select("COALESCE(group_id, 0) AS group_id, COUNT(*) AS count").
		Group("COALESCE(group_id, 0)").Scan(&results).Error; err != nil {
		return nil, err
	}
	for _, result := range results {
		hostCounts[result.GroupID] = result.Count
	}
	return hostCounts, nil
}

func (r *assetGroupRepo) GetAll(ctx context.Context) ([]*asset.AssetGroup, error) {
	var groups []*asset.AssetGroup
	err := r.db.WithContext(ctx).Order("sort ASC, id ASC").Find(&groups).Error
	return groups, err
}

func (r *assetGroupRepo) List(ctx context.Context, page, pageSize int, keyword string) ([]*asset.AssetGroup, int64, error) {
	var groups []*asset.AssetGroup
	var total int64

	query := r.db.WithContext(ctx).Model(&asset.AssetGroup{})
	if keyword != "" {
		query = query.Where("name LIKE ? OR code LIKE ?", "%"+keyword+"%", "%"+keyword+"%")
	}

	err := query.Count(&total).Error
	if err != nil {
		return nil, 0, err
	}

	err = query.Order("sort ASC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&groups).Error
	return groups, total, err
}
