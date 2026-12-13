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

package rbac

import (
	"context"
	"time"

	"github.com/ydcloud-dy/opshub/internal/biz/rbac"
	"gorm.io/gorm"
)

type assetPermissionRepo struct {
	db *gorm.DB
}

// NewAssetPermissionRepo 创建资产权限仓储
func NewAssetPermissionRepo(db *gorm.DB) *assetPermissionRepo {
	return &assetPermissionRepo{db: db}
}

// CreateBatch 批量创建资产权限
func (r *assetPermissionRepo) CreateBatch(ctx context.Context, roleID, assetGroupID uint, hostIDs []uint) error {
	// 先删除该角色对该资产分组的所有现有权限
	if err := r.DeleteByRoleAndGroup(ctx, roleID, assetGroupID); err != nil {
		return err
	}

	// 创建单条记录，支持多个主机ID，默认权限为查看
	permission := &rbac.SysRoleAssetPermission{
		RoleID:       roleID,
		AssetGroupID: assetGroupID,
		HostIDs:      hostIDs,             // 直接存储主机ID数组
		Permissions:  rbac.PermissionView, // 默认权限
	}
	return r.db.WithContext(ctx).Create(permission).Error
}

// CreateBatchWithPermissions 批量创建资产权限（支持指定操作权限）
func (r *assetPermissionRepo) CreateBatchWithPermissions(ctx context.Context, roleID, assetGroupID uint, hostIDs []uint, permissions uint, includeChildren bool) error {
	if permissions == 0 {
		permissions = rbac.PermissionView
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("role_id = ? AND asset_group_id = ?", roleID, assetGroupID).
			Unscoped().Delete(&rbac.SysRoleAssetPermission{}).Error; err != nil {
			return err
		}
		return tx.Create(&rbac.SysRoleAssetPermission{
			RoleID: roleID, AssetGroupID: assetGroupID, HostIDs: hostIDs,
			Permissions: permissions, IncludeChildren: includeChildren,
		}).Error
	})
}

// DeleteByRoleAndGroup 删除指定角色对指定资产分组的所有权限
func (r *assetPermissionRepo) DeleteByRoleAndGroup(ctx context.Context, roleID, assetGroupID uint) error {
	// 硬删除（不是软删除），确保记录完全移除
	return r.db.WithContext(ctx).
		Where("role_id = ? AND asset_group_id = ?", roleID, assetGroupID).
		Unscoped().Delete(&rbac.SysRoleAssetPermission{}).Error
}

// Delete 删除单个权限
func (r *assetPermissionRepo) Delete(ctx context.Context, id uint) error {
	// 硬删除（不是软删除），确保记录完全移除
	// 这样才能避免与唯一索引的冲突
	return r.db.WithContext(ctx).Unscoped().Delete(&rbac.SysRoleAssetPermission{}, id).Error
}

// GetByID 根据ID获取权限详情
func (r *assetPermissionRepo) GetByID(ctx context.Context, id uint) (*rbac.SysRoleAssetPermission, error) {
	var permission rbac.SysRoleAssetPermission
	err := r.db.WithContext(ctx).First(&permission, id).Error
	if err != nil {
		return nil, err
	}
	return &permission, nil
}

// UpdatePermissions 更新权限配置
func (r *assetPermissionRepo) UpdatePermissions(ctx context.Context, id uint, permissions uint) error {
	return r.db.WithContext(ctx).Model(&rbac.SysRoleAssetPermission{}).
		Where("id = ?", id).
		Update("permissions", permissions).Error
}

// GetDetailByID 根据ID获取权限详情（用于编辑）
func (r *assetPermissionRepo) GetDetailByID(ctx context.Context, id uint) (*rbac.AssetPermissionDetailVO, error) {
	var permission rbac.SysRoleAssetPermission
	if err := r.db.WithContext(ctx).First(&permission, id).Error; err != nil {
		return nil, err
	}

	// 获取角色名称
	var role rbac.SysRole
	if err := r.db.WithContext(ctx).First(&role, permission.RoleID).Error; err != nil {
		return nil, err
	}

	// 获取资产分组名称
	var group struct {
		Name string
	}
	if err := r.db.WithContext(ctx).
		Table("asset_group").
		Select("name").
		Where("id = ?", permission.AssetGroupID).
		First(&group).Error; err != nil {
		return nil, err
	}

	// 直接使用 HostIDs（已通过 Scan 方法处理了 JSON 转换）
	hostIDs := []uint(permission.HostIDs)

	return &rbac.AssetPermissionDetailVO{
		ID:              permission.ID,
		RoleID:          permission.RoleID,
		RoleName:        role.Name,
		AssetGroupID:    permission.AssetGroupID,
		AssetGroupName:  group.Name,
		HostIDs:         hostIDs,
		Permissions:     permission.Permissions,
		IncludeChildren: permission.IncludeChildren,
		CreatedAt:       permission.CreatedAt,
	}, nil
}

// UpdateAssetPermission 更新权限配置（支持修改角色、分组、主机、权限）
func (r *assetPermissionRepo) UpdateAssetPermission(ctx context.Context, id uint, roleID, assetGroupID uint, hostIDs []uint, permissions uint, includeChildren *bool) error {
	if permissions == 0 {
		permissions = rbac.PermissionView
	}
	fields := map[string]any{
		"role_id": roleID, "asset_group_id": assetGroupID,
		"host_ids": rbac.UintArray(hostIDs), "permissions": permissions,
	}
	if includeChildren != nil {
		fields["include_children"] = *includeChildren
	}
	return r.db.WithContext(ctx).Model(&rbac.SysRoleAssetPermission{}).Where("id = ?", id).Updates(fields).Error
}

// GetByRoleID 获取角色的所有资产权限
func (r *assetPermissionRepo) GetByRoleID(ctx context.Context, roleID uint) ([]*rbac.AssetPermissionInfo, error) {
	var permissions []*rbac.AssetPermissionInfo

	err := r.db.WithContext(ctx).
		Table("sys_role_asset_permission AS p").
		Select(`
			p.id,
			p.role_id,
			r.name AS role_name,
			r.code AS role_code,
			p.asset_group_id,
			g.name AS asset_group_name,
			p.host_ids,
			p.permissions,
			 p.include_children,
			p.created_at
		`).
		Joins("LEFT JOIN sys_role AS r ON p.role_id = r.id").
		Joins("LEFT JOIN asset_group AS g ON p.asset_group_id = g.id").
		Where("p.role_id = ? AND p.deleted_at IS NULL", roleID).
		Order("p.created_at DESC").
		Find(&permissions).Error

	return permissions, err
}

// GetByAssetGroupID 获取资产分组的所有权限配置
func (r *assetPermissionRepo) GetByAssetGroupID(ctx context.Context, assetGroupID uint) ([]*rbac.AssetPermissionInfo, error) {
	var permissions []*rbac.AssetPermissionInfo

	err := r.db.WithContext(ctx).
		Table("sys_role_asset_permission AS p").
		Select(`
			p.id,
			p.role_id,
			r.name AS role_name,
			r.code AS role_code,
			p.asset_group_id,
			g.name AS asset_group_name,
			p.host_ids,
			p.permissions,
			 p.include_children,
			p.created_at
		`).
		Joins("LEFT JOIN sys_role AS r ON p.role_id = r.id").
		Joins("LEFT JOIN asset_group AS g ON p.asset_group_id = g.id").
		Where("p.asset_group_id = ? AND p.deleted_at IS NULL", assetGroupID).
		Order("p.created_at DESC").
		Find(&permissions).Error

	return permissions, err
}

// List 分页查询权限列表
func (r *assetPermissionRepo) List(ctx context.Context, page, pageSize int, roleID, assetGroupID *uint) ([]*rbac.AssetPermissionInfo, int64, error) {
	var permissions []*rbac.AssetPermissionInfo
	var total int64

	query := r.db.WithContext(ctx).
		Table("sys_role_asset_permission AS p").
		Select(`
			p.id,
			p.role_id,
			r.name AS role_name,
			r.code AS role_code,
			p.asset_group_id,
			g.name AS asset_group_name,
			p.host_ids,
			p.permissions,
			 p.include_children,
			p.created_at
		`).
		Joins("LEFT JOIN sys_role AS r ON p.role_id = r.id").
		Joins("LEFT JOIN asset_group AS g ON p.asset_group_id = g.id").
		Where("p.deleted_at IS NULL")

	if roleID != nil {
		query = query.Where("p.role_id = ?", *roleID)
	}
	if assetGroupID != nil {
		query = query.Where("p.asset_group_id = ?", *assetGroupID)
	}

	// 统计总数
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	// 分页查询
	err := query.
		Order("p.created_at DESC").
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&permissions).Error

	return permissions, total, err
}

// A nil, JSON null, or empty host list is a grant for the whole group.
const wholeAssetGroup = "(JSON_TYPE(p.host_ids) = 'NULL' OR JSON_LENGTH(COALESCE(p.host_ids, JSON_ARRAY())) = 0)"
const assetGrantIncludesHost = "(" + wholeAssetGroup + " OR JSON_CONTAINS(p.host_ids, CAST(h.id AS JSON)))"
const effectiveGrantMatchesHost = "((p.direct_hosts = 0 AND p.group_id = h.group_id AND " + assetGrantIncludesHost + ") OR (p.direct_hosts = 1 AND JSON_CONTAINS(p.host_ids, CAST(h.id AS JSON))))"

func (r *assetPermissionRepo) activeAdminMembership(ctx context.Context, userID uint) *gorm.DB {
	return r.db.WithContext(ctx).Table("sys_user_role AS ur").
		Joins("JOIN sys_role AS r ON ur.role_id = r.id AND r.status = 1 AND r.deleted_at IS NULL").
		Joins("JOIN sys_user AS u ON ur.user_id = u.id AND u.status = 1 AND u.deleted_at IS NULL").
		Where("ur.user_id = ? AND r.code = ?", userID, "admin")
}

func (r *assetPermissionRepo) IsAdmin(ctx context.Context, userID uint) (bool, error) {
	return r.isActiveAdmin(ctx, userID)
}

func (r *assetPermissionRepo) isActiveAdmin(ctx context.Context, userID uint) (bool, error) {
	var count int64
	err := r.activeAdminMembership(ctx, userID).Count(&count).Error
	return count > 0, err
}

func (r *assetPermissionRepo) activeHostGrants(ctx context.Context, userID uint) *gorm.DB {
	return r.db.WithContext(ctx).Table("sys_role_asset_permission AS p").
		Joins("JOIN sys_user_role AS ur ON p.role_id = ur.role_id").
		Joins("JOIN sys_role AS r ON ur.role_id = r.id AND r.status = 1 AND r.deleted_at IS NULL").
		Joins("JOIN sys_user AS u ON ur.user_id = u.id AND u.status = 1 AND u.deleted_at IS NULL").
		Where("ur.user_id = ? AND p.deleted_at IS NULL", userID)
}

// UNION DISTINCT prevents malformed or cyclic group relationships from walking forever.
const assetGroupScope = `(WITH RECURSIVE asset_permission_scope (grant_id, group_id, recursive_grant) AS (
	?
	UNION DISTINCT
	SELECT scope.grant_id, child.id, scope.recursive_grant
	FROM asset_permission_scope AS scope
	JOIN asset_group AS child ON child.parent_id = scope.group_id AND child.deleted_at IS NULL
	WHERE scope.recursive_grant = 1
)
SELECT grant_id, group_id FROM asset_permission_scope)`

const unifiedEffectiveHostGrantsSQL = `(WITH RECURSIVE asset_permission_scope (grant_type, grant_id, group_id, recursive_grant) AS (
	SELECT 1 AS grant_type, p.id AS grant_id, p.asset_group_id AS group_id, (p.include_children AND root_group.id IS NOT NULL) AS recursive_grant
	FROM sys_role_asset_permission AS p
	JOIN sys_user_role AS ur ON p.role_id = ur.role_id
	JOIN sys_role AS r ON ur.role_id = r.id AND r.status = 1 AND r.deleted_at IS NULL
	JOIN sys_user AS u ON ur.user_id = u.id AND u.status = 1 AND u.deleted_at IS NULL
	LEFT JOIN asset_group AS root_group ON root_group.id = p.asset_group_id AND root_group.deleted_at IS NULL
	WHERE ur.user_id = ? AND p.deleted_at IS NULL
	UNION DISTINCT
	SELECT 2 AS grant_type, up.id AS grant_id, up.asset_group_id AS group_id,
		(CASE WHEN up.scope_type = 'hosts' THEN 0 ELSE (up.include_children AND root_group.id IS NOT NULL) END) AS recursive_grant
	FROM sys_user_asset_permission AS up
	JOIN sys_user AS u ON up.user_id = u.id AND u.status = 1 AND u.deleted_at IS NULL
	LEFT JOIN asset_group AS root_group ON root_group.id = up.asset_group_id AND root_group.deleted_at IS NULL
	WHERE up.user_id = ? AND up.deleted_at IS NULL AND (up.expires_at IS NULL OR up.expires_at > ?)
	UNION DISTINCT
	SELECT scope.grant_type, scope.grant_id, child.id, scope.recursive_grant
	FROM asset_permission_scope AS scope
	JOIN asset_group AS child ON child.parent_id = scope.group_id AND child.deleted_at IS NULL
	WHERE scope.recursive_grant = 1
)
SELECT scope.grant_type,
	scope.grant_id,
	src.role_name,
	src.asset_group_id AS origin_group_id,
	scope.group_id,
	src.include_children,
	src.host_ids,
	src.permissions,
	src.direct_hosts,
	src.expires_at
FROM asset_permission_scope AS scope
JOIN (
	SELECT 1 AS grant_type, p.id AS grant_id, r.name AS role_name, p.asset_group_id, p.include_children, p.host_ids, p.permissions, 0 AS direct_hosts, CAST(NULL AS DATETIME) AS expires_at
	FROM sys_role_asset_permission AS p
	JOIN sys_user_role AS ur ON p.role_id = ur.role_id
	JOIN sys_role AS r ON ur.role_id = r.id AND r.status = 1 AND r.deleted_at IS NULL
	JOIN sys_user AS u ON ur.user_id = u.id AND u.status = 1 AND u.deleted_at IS NULL
	WHERE ur.user_id = ? AND p.deleted_at IS NULL
	UNION ALL
	SELECT 2 AS grant_type, up.id AS grant_id, '个人授权' AS role_name, up.asset_group_id, up.include_children, up.host_ids, up.permissions,
		(CASE WHEN up.scope_type = 'hosts' THEN 1 ELSE 0 END) AS direct_hosts, up.expires_at
	FROM sys_user_asset_permission AS up
	JOIN sys_user AS u ON up.user_id = u.id AND u.status = 1 AND u.deleted_at IS NULL
	WHERE up.user_id = ? AND up.deleted_at IS NULL AND (up.expires_at IS NULL OR up.expires_at > ?)
) AS src ON src.grant_type = scope.grant_type AND src.grant_id = scope.grant_id)`

func (r *assetPermissionRepo) effectiveHostGrantsTable(ctx context.Context, userID uint, now time.Time) *gorm.DB {
	return r.db.WithContext(ctx).Table(
		unifiedEffectiveHostGrantsSQL+" AS p",
		userID, userID, now, userID, userID, now,
	)
}

func (r *assetPermissionRepo) scopedHostGrants(ctx context.Context, userID uint) *gorm.DB {
	anchors := r.activeHostGrants(ctx, userID).
		Select("p.id, p.asset_group_id, p.include_children AND root_group.id IS NOT NULL").
		Joins("LEFT JOIN asset_group AS root_group ON root_group.id = p.asset_group_id AND root_group.deleted_at IS NULL")
	return r.activeHostGrants(ctx, userID).
		Joins("JOIN "+assetGroupScope+" AS grant_scope ON grant_scope.grant_id = p.id", anchors)
}

// CanChangeGroupParent preserves delegated group management when neither
// parent chain carries an explicitly recursive asset grant.
func (r *assetPermissionRepo) CanChangeGroupParent(ctx context.Context, userID, groupID, newParentID uint) (bool, error) {
	if userID == 0 {
		return false, nil
	}

	var recursiveGrant bool
	var err error
	now := time.Now()
	if groupID == 0 {
		if newParentID == 0 {
			return true, nil
		}
		err = r.db.WithContext(ctx).Raw(`
			WITH RECURSIVE affected_groups (id, parent_id) AS (
				SELECT g.id, g.parent_id
				FROM asset_group AS g
				WHERE g.id = ? AND g.deleted_at IS NULL
				UNION DISTINCT
				SELECT g.id, g.parent_id
				FROM affected_groups AS ancestor
				JOIN asset_group AS g ON g.id = ancestor.parent_id AND g.deleted_at IS NULL
			)
			SELECT (
				EXISTS (
					SELECT 1 FROM affected_groups AS g
					JOIN sys_role_asset_permission AS p ON p.asset_group_id = g.id
					WHERE p.include_children = TRUE AND p.deleted_at IS NULL
				) OR EXISTS (
					SELECT 1 FROM affected_groups AS g
					JOIN sys_user_asset_permission AS up ON up.asset_group_id = g.id
					WHERE up.scope_type <> 'hosts' AND up.include_children = TRUE AND up.deleted_at IS NULL
					  AND (up.expires_at IS NULL OR up.expires_at > ?)
				)
			)`, newParentID, now).Scan(&recursiveGrant).Error
	} else {
		err = r.db.WithContext(ctx).Raw(`
			WITH RECURSIVE affected_groups (id, parent_id) AS (
				SELECT g.id, g.parent_id
				FROM asset_group AS moved
				JOIN asset_group AS g ON (g.id = moved.parent_id OR g.id = ?)
				WHERE moved.id = ? AND moved.deleted_at IS NULL
				  AND COALESCE(moved.parent_id, 0) <> ? AND g.deleted_at IS NULL
				UNION DISTINCT
				SELECT g.id, g.parent_id
				FROM affected_groups AS ancestor
				JOIN asset_group AS g ON g.id = ancestor.parent_id AND g.deleted_at IS NULL
			)
			SELECT (
				EXISTS (
					SELECT 1 FROM affected_groups AS g
					JOIN sys_role_asset_permission AS p ON p.asset_group_id = g.id
					WHERE p.include_children = TRUE AND p.deleted_at IS NULL
				) OR EXISTS (
					SELECT 1 FROM affected_groups AS g
					JOIN sys_user_asset_permission AS up ON up.asset_group_id = g.id
					WHERE up.scope_type <> 'hosts' AND up.include_children = TRUE AND up.deleted_at IS NULL
					  AND (up.expires_at IS NULL OR up.expires_at > ?)
				)
			)`, newParentID, groupID, newParentID, now).Scan(&recursiveGrant).Error
	}
	if err != nil || !recursiveGrant {
		return err == nil, err
	}
	return r.isActiveAdmin(ctx, userID)
}

// CanMoveHostToGroup requires active admin when moving a host would expand the
// caller's own operation mask or grant new whole-group access to another active role.
func (r *assetPermissionRepo) CanMoveHostToGroup(ctx context.Context, userID, hostID, targetGroupID uint) (bool, error) {
	if userID == 0 || hostID == 0 {
		return false, nil
	}
	if targetGroupID != 0 {
		var groups int64
		if err := r.db.WithContext(ctx).Table("asset_group").
			Where("id = ? AND deleted_at IS NULL", targetGroupID).Count(&groups).Error; err != nil || groups == 0 {
			return false, err
		}
	}
	admin, err := r.isActiveAdmin(ctx, userID)
	if err != nil || admin || targetGroupID == 0 {
		return admin, err
	}

	now := time.Now()
	var destMask uint
	if err := r.effectiveHostGrantsTable(ctx, userID, now).
		Select("COALESCE(BIT_OR(p.permissions), 0)").
		Where("p.direct_hosts = 0 AND p.group_id = ? AND "+wholeAssetGroup, targetGroupID).
		Scan(&destMask).Error; err != nil {
		return false, err
	}
	destMask &= rbac.PermissionAll
	if destMask&rbac.PermissionEdit != rbac.PermissionEdit {
		return false, nil
	}
	srcMask, err := r.GetUserHostPermissions(ctx, userID, hostID)
	if err != nil {
		return false, err
	}
	if destMask&^srcMask != 0 {
		return false, nil
	}

	var expanded bool
	err = r.db.WithContext(ctx).Raw(`
		WITH RECURSIVE asset_permission_scope (subject_type, grant_id, subject_id, group_id, recursive_grant) AS (
			SELECT 1, p.id, p.role_id, p.asset_group_id, p.include_children AND root_group.id IS NOT NULL
			FROM sys_role_asset_permission AS p
			JOIN sys_role AS r ON p.role_id = r.id AND r.status = 1 AND r.deleted_at IS NULL
			LEFT JOIN asset_group AS root_group ON root_group.id = p.asset_group_id AND root_group.deleted_at IS NULL
			WHERE p.deleted_at IS NULL
			UNION DISTINCT
			SELECT 2, up.id, up.user_id, up.asset_group_id, up.include_children AND root_group.id IS NOT NULL
			FROM sys_user_asset_permission AS up
			JOIN sys_user AS u ON up.user_id = u.id AND u.status = 1 AND u.deleted_at IS NULL
			LEFT JOIN asset_group AS root_group ON root_group.id = up.asset_group_id AND root_group.deleted_at IS NULL
			WHERE up.deleted_at IS NULL AND up.scope_type <> 'hosts' AND up.user_id <> ?
			  AND (up.expires_at IS NULL OR up.expires_at > ?)
			UNION DISTINCT
			SELECT scope.subject_type, scope.grant_id, scope.subject_id, child.id, scope.recursive_grant
			FROM asset_permission_scope AS scope
			JOIN asset_group AS child ON child.parent_id = scope.group_id AND child.deleted_at IS NULL
			WHERE scope.recursive_grant = 1
		),
		all_group_grants AS (
			SELECT 1 AS subject_type, p.id AS grant_id, p.host_ids, p.permissions FROM sys_role_asset_permission AS p WHERE p.deleted_at IS NULL
			UNION ALL
			SELECT 2 AS subject_type, up.id AS grant_id, up.host_ids, up.permissions FROM sys_user_asset_permission AS up
			WHERE up.deleted_at IS NULL AND up.scope_type <> 'hosts' AND (up.expires_at IS NULL OR up.expires_at > ?)
		),
		target_subject_masks AS (
			SELECT scope.subject_type, scope.subject_id, (BIT_OR(p.permissions) & ?) AS mask
			FROM asset_permission_scope AS scope
			JOIN all_group_grants AS p ON p.subject_type = scope.subject_type AND p.grant_id = scope.grant_id
			WHERE scope.group_id = ? AND `+wholeAssetGroup+`
			GROUP BY scope.subject_type, scope.subject_id
		),
		source_subject_masks AS (
			SELECT scope.subject_type, scope.subject_id, (BIT_OR(p.permissions) & ?) AS mask
			FROM asset_permission_scope AS scope
			JOIN all_group_grants AS p ON p.subject_type = scope.subject_type AND p.grant_id = scope.grant_id
			JOIN hosts AS h ON h.group_id = scope.group_id AND h.deleted_at IS NULL
			WHERE h.id = ? AND `+assetGrantIncludesHost+`
			GROUP BY scope.subject_type, scope.subject_id
		)
		SELECT EXISTS (
			SELECT 1
			FROM target_subject_masks AS t
			LEFT JOIN source_subject_masks AS s ON s.subject_type = t.subject_type AND s.subject_id = t.subject_id
			WHERE (t.mask & ~COALESCE(s.mask, 0)) <> 0
		)`, userID, now, now, rbac.PermissionAll, targetGroupID, rbac.PermissionAll, hostID).Scan(&expanded).Error
	if err != nil {
		return false, err
	}
	return !expanded, nil
}

func (r *assetPermissionRepo) PreviewGroupHosts(ctx context.Context, groupID uint, includeChildren bool, hostIDs []uint, page, pageSize int) ([]rbac.AssetPermissionPreviewHost, int64, error) {
	db := r.db.WithContext(ctx)
	anchors := db.Table("asset_group").Select("id, id, ?", includeChildren).
		Where("id = ? AND deleted_at IS NULL", groupID)
	query := db.Table("hosts AS h").
		Joins("JOIN "+assetGroupScope+" AS grant_scope ON grant_scope.group_id = h.group_id", anchors).
		Where("h.deleted_at IS NULL")
	if len(hostIDs) > 0 {
		query = query.Where("h.id IN ?", hostIDs)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	hosts := make([]rbac.AssetPermissionPreviewHost, 0)
	err := query.Select("h.id, h.name, h.ip, h.group_id").Order("h.id").
		Offset((page - 1) * pageSize).Limit(pageSize).Find(&hosts).Error
	return hosts, total, err
}

func validAssetOperation(operation uint) bool {
	return operation != 0 && operation&^rbac.PermissionAll == 0
}

// CheckGroupOperationPermission checks whole-group grants when the host to be
// created or moved is not yet a member of the target group.
func (r *assetPermissionRepo) CheckGroupOperationPermission(ctx context.Context, userID, groupID, operation uint) (bool, error) {
	if userID == 0 || !validAssetOperation(operation) {
		return false, nil
	}
	if groupID != 0 {
		var groups int64
		err := r.db.WithContext(ctx).Table("asset_group").
			Where("id = ? AND deleted_at IS NULL", groupID).Count(&groups).Error
		if err != nil || groups == 0 {
			return false, err
		}
	}

	admin, err := r.isActiveAdmin(ctx, userID)
	if err != nil || admin || groupID == 0 {
		return admin, err
	}

	now := time.Now()
	var mask uint
	err = r.effectiveHostGrantsTable(ctx, userID, now).
		Select("COALESCE(BIT_OR(p.permissions), 0)").
		Where("p.direct_hosts = 0 AND p.group_id = ? AND "+wholeAssetGroup, groupID).
		Scan(&mask).Error
	return err == nil && mask&operation == operation, err
}

func (r *assetPermissionRepo) CheckHostPermission(ctx context.Context, userID, hostID uint) (bool, error) {
	mask, err := r.GetUserHostPermissions(ctx, userID, hostID)
	return mask != 0, err
}

func (r *assetPermissionRepo) GetUserAccessibleHostIDs(ctx context.Context, userID uint) ([]uint, error) {
	return r.accessibleHostIDs(ctx, userID, 0)
}

func (r *assetPermissionRepo) GetUserAccessibleHostIDsWithPermission(ctx context.Context, userID, permission uint) ([]uint, error) {
	if !validAssetOperation(permission) {
		return []uint{}, nil
	}
	return r.accessibleHostIDs(ctx, userID, permission)
}

func (r *assetPermissionRepo) accessibleHostIDs(ctx context.Context, userID, permission uint) ([]uint, error) {
	if userID == 0 {
		return []uint{}, nil
	}
	admin, err := r.isActiveAdmin(ctx, userID)
	if err != nil {
		return nil, err
	}
	var ids []uint
	if admin {
		err = r.db.WithContext(ctx).Table("hosts").Where("deleted_at IS NULL").Pluck("id", &ids).Error
		return ids, err
	}

	now := time.Now()
	query := r.effectiveHostGrantsTable(ctx, userID, now).
		Joins("JOIN hosts AS h ON h.deleted_at IS NULL AND "+effectiveGrantMatchesHost).
		Select("h.id").Group("h.id")
	if permission != 0 {
		query = query.Having("(BIT_OR(p.permissions) & ?) = ?", permission, permission)
	} else {
		query = query.Having("(BIT_OR(p.permissions) & ?) > 0", rbac.PermissionAll)
	}
	err = query.Find(&ids).Error
	return ids, err
}

// CheckHostOperationPermission checks every required bit against the combined
// grants of the user's active roles.
func (r *assetPermissionRepo) CheckHostOperationPermission(ctx context.Context, userID, hostID, operation uint) (bool, error) {
	if !validAssetOperation(operation) {
		return false, nil
	}
	mask, err := r.GetUserHostPermissions(ctx, userID, hostID)
	return err == nil && mask&operation == operation, err
}

func (r *assetPermissionRepo) GetUserHostPermissions(ctx context.Context, userID, hostID uint) (uint, error) {
	if userID == 0 || hostID == 0 {
		return 0, nil
	}
	admin, err := r.isActiveAdmin(ctx, userID)
	if err != nil {
		return 0, err
	}
	if admin {
		var count int64
		err := r.db.WithContext(ctx).Table("hosts").
			Where("id = ? AND deleted_at IS NULL", hostID).Count(&count).Error
		if err != nil || count == 0 {
			return 0, err
		}
		return rbac.PermissionAll, nil
	}

	now := time.Now()
	var mask uint
	err = r.effectiveHostGrantsTable(ctx, userID, now).
		Select("COALESCE(BIT_OR(p.permissions), 0)").
		Joins("JOIN hosts AS h ON h.deleted_at IS NULL AND "+effectiveGrantMatchesHost).
		Where("h.id = ?", hostID).
		Scan(&mask).Error
	return mask & rbac.PermissionAll, err
}

// GetUserHostPermissionMasks resolves a page's operation masks in one query.
func (r *assetPermissionRepo) GetUserHostPermissionMasks(ctx context.Context, userID uint, hostIDs []uint) (map[uint]uint, error) {
	masks := make(map[uint]uint, len(hostIDs))
	if userID == 0 || len(hostIDs) == 0 {
		return masks, nil
	}

	now := time.Now()
	adminMembership := r.activeAdminMembership(ctx, userID).Select("1")
	grants := r.effectiveHostGrantsTable(ctx, userID, now).Select("p.group_id, p.host_ids, p.permissions, p.direct_hosts")
	var rows []struct {
		ID          uint
		Permissions uint
	}
	err := r.db.WithContext(ctx).Table("hosts AS h").
		Select("h.id, CASE WHEN EXISTS (?) THEN ? ELSE BIT_OR(p.permissions) END AS permissions", adminMembership, rbac.PermissionAll).
		Joins("LEFT JOIN (?) AS p ON "+effectiveGrantMatchesHost, grants).
		Where("h.deleted_at IS NULL AND h.id IN ?", hostIDs).
		Group("h.id").Find(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		masks[row.ID] = row.Permissions & rbac.PermissionAll
	}
	return masks, nil
}
