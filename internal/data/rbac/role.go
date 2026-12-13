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
	"strings"

	"github.com/ydcloud-dy/opshub/internal/biz/rbac"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type roleRepo struct {
	db           *gorm.DB
	roleMutation PlatformRoleMutation
}

func NewRoleRepo(db *gorm.DB) rbac.RoleRepo {
	return NewRoleRepoWithRoleMutation(db, nil)
}

func NewRoleRepoWithRoleMutation(db *gorm.DB, roleMutation PlatformRoleMutation) rbac.RoleRepo {
	return &roleRepo{db: db, roleMutation: roleMutation}
}

func (r *roleRepo) Create(ctx context.Context, role *rbac.SysRole) error {
	if strings.EqualFold(strings.TrimSpace(role.Code), rbac.PlatformAdminRoleCode) {
		return rbac.ErrReservedPlatformAdminCode
	}
	return r.db.WithContext(ctx).Create(role).Error
}

func (r *roleRepo) Update(ctx context.Context, role *rbac.SysRole, status *int) error {
	return withPlatformRoleMutation(ctx, r.db, r.roleMutation, 0, role.ID, func(tx *gorm.DB) error {
		var current rbac.SysRole
		if err := tx.Select("code").Clauses(clause.Locking{Strength: "UPDATE"}).First(&current, role.ID).Error; err != nil {
			return err
		}
		if current.Code == rbac.PlatformAdminRoleCode {
			if (role.Code != "" && role.Code != current.Code) || (status != nil && *status != 1) {
				return rbac.ErrProtectedPlatformAdminRole
			}
		} else if strings.EqualFold(strings.TrimSpace(role.Code), rbac.PlatformAdminRoleCode) {
			return rbac.ErrReservedPlatformAdminCode
		}
		if err := tx.Model(role).Omit("created_at", "deleted_at", "status").Updates(role).Error; err != nil {
			return err
		}
		if status != nil {
			return tx.Model(role).Update("status", *status).Error
		}
		return nil
	})
}

func (r *roleRepo) Delete(ctx context.Context, id uint) error {
	return withPlatformRoleMutation(ctx, r.db, r.roleMutation, 0, id, func(tx *gorm.DB) error {
		var role rbac.SysRole
		if err := tx.Select("code").Clauses(clause.Locking{Strength: "UPDATE"}).First(&role, id).Error; err != nil {
			return err
		}
		if role.Code == rbac.PlatformAdminRoleCode {
			return rbac.ErrProtectedPlatformAdminRole
		}
		// 删除角色菜单关联
		if err := tx.Where("role_id = ?", id).Delete(&rbac.SysRoleMenu{}).Error; err != nil {
			return err
		}
		// 删除用户角色关联
		if err := tx.Where("role_id = ?", id).Delete(&rbac.SysUserRole{}).Error; err != nil {
			return err
		}
		// 删除角色
		return tx.Delete(&rbac.SysRole{}, id).Error
	})
}

func (r *roleRepo) GetByID(ctx context.Context, id uint) (*rbac.SysRole, error) {
	var role rbac.SysRole
	err := r.db.WithContext(ctx).Preload("Menus").First(&role, id).Error
	if err != nil {
		return &role, err
	}
	r.populateRoleSummaries(ctx, []*rbac.SysRole{&role})
	return &role, nil
}

func (r *roleRepo) List(ctx context.Context, page, pageSize int, keyword string) ([]*rbac.SysRole, int64, error) {
	var roles []*rbac.SysRole
	var total int64

	query := r.db.WithContext(ctx).Model(&rbac.SysRole{})
	if keyword != "" {
		query = query.Where("name LIKE ? OR code LIKE ?", "%"+keyword+"%", "%"+keyword+"%")
	}

	err := query.Count(&total).Error
	if err != nil {
		return nil, 0, err
	}

	err = query.Offset((page - 1) * pageSize).Limit(pageSize).
		Order("sort ASC, created_at DESC").
		Find(&roles).Error
	if err != nil {
		return nil, 0, err
	}

	r.populateRoleSummaries(ctx, roles)
	return roles, total, nil
}

type roleCountRow struct {
	RoleID uint  `gorm:"column:role_id"`
	Total  int64 `gorm:"column:total"`
}

func (r *roleRepo) populateRoleSummaries(ctx context.Context, roles []*rbac.SysRole) {
	if len(roles) == 0 {
		return
	}
	byID := make(map[uint]*rbac.SysRole, len(roles))
	ids := make([]uint, 0, len(roles))
	for _, role := range roles {
		if role == nil || role.ID == 0 {
			continue
		}
		byID[role.ID] = role
		ids = append(ids, role.ID)
	}
	if len(ids) == 0 {
		return
	}

	db := r.db.WithContext(ctx)
	migrator := db.Migrator()
	apply := func(rows []roleCountRow, assign func(role *rbac.SysRole, count int64)) {
		for _, row := range rows {
			if role, ok := byID[row.RoleID]; ok {
				assign(role, row.Total)
			}
		}
	}

	if migrator.HasTable("sys_user_role") && migrator.HasTable("sys_user") {
		var rows []roleCountRow
		if err := db.Table("sys_user_role AS ur").
			Select("ur.role_id AS role_id, COUNT(DISTINCT ur.user_id) AS total").
			Joins("JOIN sys_user AS u ON u.id = ur.user_id AND u.deleted_at IS NULL").
			Where("ur.role_id IN ?", ids).
			Group("ur.role_id").
			Scan(&rows).Error; err == nil {
			apply(rows, func(role *rbac.SysRole, count int64) { role.UserCount = count })
		}
	}

	if migrator.HasTable("sys_role_menu") && migrator.HasTable("sys_menu") {
		var rows []roleCountRow
		if err := db.Table("sys_role_menu AS rm").
			Select("rm.role_id AS role_id, COUNT(DISTINCT rm.menu_id) AS total").
			Joins("JOIN sys_menu AS m ON m.id = rm.menu_id AND m.deleted_at IS NULL AND m.status = 1").
			Where("rm.role_id IN ?", ids).
			Group("rm.role_id").
			Scan(&rows).Error; err == nil {
			apply(rows, func(role *rbac.SysRole, count int64) { role.MenuCount = count })
		}
	}

	if migrator.HasTable("sys_role_asset_permission") {
		var rows []roleCountRow
		if err := db.Table("sys_role_asset_permission").
			Select("role_id AS role_id, COUNT(*) AS total").
			Where("deleted_at IS NULL AND role_id IN ?", ids).
			Group("role_id").
			Scan(&rows).Error; err == nil {
			apply(rows, func(role *rbac.SysRole, count int64) { role.AssetGrantCount = count })
		}
	}

	if migrator.HasTable("database_instance_permissions") {
		var rows []roleCountRow
		if err := db.Table("database_instance_permissions").
			Select("role_id AS role_id, COUNT(*) AS total").
			Where("deleted_at IS NULL AND role_id IN ?", ids).
			Group("role_id").
			Scan(&rows).Error; err == nil {
			apply(rows, func(role *rbac.SysRole, count int64) { role.DatabaseGrantCount = count })
		}
	}

	if migrator.HasTable("k8s_platform_role_templates") {
		var rows []roleCountRow
		if err := db.Table("k8s_platform_role_templates").
			Select("source_role_id AS role_id, COUNT(*) AS total").
			Where("source_role_id IN ?", ids).
			Group("source_role_id").
			Scan(&rows).Error; err == nil {
			apply(rows, func(role *rbac.SysRole, count int64) { role.K8sGrantCount = count })
		}
	}
}

func (r *roleRepo) GetAll(ctx context.Context) ([]*rbac.SysRole, error) {
	var roles []*rbac.SysRole
	err := r.db.WithContext(ctx).Where("status = 1").Order("sort ASC").Find(&roles).Error
	return roles, err
}

func (r *roleRepo) AssignMenus(ctx context.Context, roleID uint, menuIDs []uint) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 删除原有菜单
		if err := tx.Where("role_id = ?", roleID).Delete(&rbac.SysRoleMenu{}).Error; err != nil {
			return err
		}

		// 如果没有菜单ID，直接返回
		if len(menuIDs) == 0 {
			return nil
		}

		// 批量添加新菜单
		roleMenus := make([]rbac.SysRoleMenu, 0, len(menuIDs))
		for _, menuID := range menuIDs {
			roleMenus = append(roleMenus, rbac.SysRoleMenu{
				RoleID: roleID,
				MenuID: menuID,
			})
		}

		// 使用批量插入
		if err := tx.Create(&roleMenus).Error; err != nil {
			return err
		}

		return nil
	})
}

func (r *roleRepo) GetByUserID(ctx context.Context, userID uint) ([]*rbac.SysRole, error) {
	var roles []*rbac.SysRole
	err := r.db.WithContext(ctx).
		Joins("JOIN sys_user_role ON sys_user_role.role_id = sys_role.id").
		Where("sys_user_role.user_id = ? AND sys_role.status = 1", userID).
		Find(&roles).Error
	return roles, err
}

func (r *roleRepo) GetUsers(ctx context.Context, roleID uint, page, pageSize int, keyword string) ([]*rbac.SysUser, int64, error) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	var users []*rbac.SysUser
	var total int64

	query := r.db.WithContext(ctx).Model(&rbac.SysUser{}).
		Joins("JOIN sys_user_role ON sys_user_role.user_id = sys_user.id").
		Where("sys_user_role.role_id = ?", roleID)
	if trimmed := strings.TrimSpace(keyword); trimmed != "" {
		like := "%" + trimmed + "%"
		query = query.Where("sys_user.username LIKE ? OR sys_user.real_name LIKE ? OR sys_user.email LIKE ?", like, like, like)
	}
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if err := query.Preload("Department").
		Offset((page - 1) * pageSize).Limit(pageSize).
		Order("sys_user.id ASC").
		Find(&users).Error; err != nil {
		return nil, 0, err
	}
	for _, user := range users {
		user.Password = ""
	}
	return users, total, nil
}

func (r *roleRepo) AssignUsers(ctx context.Context, roleID uint, userIDs []uint) error {
	uniqueIDs := make([]uint, 0, len(userIDs))
	seen := make(map[uint]struct{}, len(userIDs))
	for _, id := range userIDs {
		if id == 0 {
			continue
		}
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			uniqueIDs = append(uniqueIDs, id)
		}
	}
	if len(uniqueIDs) == 0 {
		return nil
	}
	return withPlatformRoleMutation(ctx, r.db, r.roleMutation, 0, roleID, func(tx *gorm.DB) error {
		var role rbac.SysRole
		if err := tx.Select("id").First(&role, roleID).Error; err != nil {
			return err
		}
		var validUsers []uint
		if err := tx.Model(&rbac.SysUser{}).Where("id IN ?", uniqueIDs).Pluck("id", &validUsers).Error; err != nil {
			return err
		}
		if len(validUsers) == 0 {
			return nil
		}
		var existing []uint
		if err := tx.Model(&rbac.SysUserRole{}).Where("role_id = ? AND user_id IN ?", roleID, validUsers).Pluck("user_id", &existing).Error; err != nil {
			return err
		}
		existingSet := make(map[uint]struct{}, len(existing))
		for _, id := range existing {
			existingSet[id] = struct{}{}
		}
		toCreate := make([]rbac.SysUserRole, 0, len(validUsers))
		for _, uid := range validUsers {
			if _, ok := existingSet[uid]; !ok {
				toCreate = append(toCreate, rbac.SysUserRole{UserID: uid, RoleID: roleID})
			}
		}
		if len(toCreate) == 0 {
			return nil
		}
		return tx.Create(&toCreate).Error
	})
}

func (r *roleRepo) RemoveUser(ctx context.Context, roleID, userID uint) error {
	return withPlatformRoleMutation(ctx, r.db, r.roleMutation, userID, roleID, func(tx *gorm.DB) error {
		var role rbac.SysRole
		if err := tx.Select("id", "code").First(&role, roleID).Error; err != nil {
			return err
		}
		if role.Code == rbac.PlatformAdminRoleCode {
			if err := protectLastPlatformAdmin(tx, userID, nil); err != nil {
				return err
			}
		}
		return tx.Where("role_id = ? AND user_id = ?", roleID, userID).Delete(&rbac.SysUserRole{}).Error
	})
}
