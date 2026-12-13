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
	"slices"
	"time"

	"github.com/ydcloud-dy/opshub/internal/biz/rbac"
	"gorm.io/gorm"
)

type menuRepo struct {
	db *gorm.DB
}

func NewMenuRepo(db *gorm.DB) rbac.MenuRepo {
	return &menuRepo{db: db}
}

func (r *menuRepo) Create(ctx context.Context, menu *rbac.SysMenu) error {
	return r.db.WithContext(ctx).Create(menu).Error
}

func (r *menuRepo) Update(ctx context.Context, menu *rbac.SysMenu) error {
	return r.db.WithContext(ctx).Model(&rbac.SysMenu{}).Where("id = ?", menu.ID).Updates(map[string]interface{}{
		"name":      menu.Name,
		"code":      menu.Code,
		"type":      menu.Type,
		"parent_id": menu.ParentID,
		"path":      menu.Path,
		"component": menu.Component,
		"icon":      menu.Icon,
		"sort":      menu.Sort,
		"visible":   menu.Visible,
		"status":    menu.Status,
	}).Error
}

func (r *menuRepo) Delete(ctx context.Context, id uint) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 删除角色菜单关联
		if err := tx.Where("menu_id = ?", id).Delete(&rbac.SysRoleMenu{}).Error; err != nil {
			return err
		}
		if tx.Migrator().HasTable("sys_user_menu") {
			if err := tx.Where("menu_id = ?", id).Delete(&rbac.SysUserMenu{}).Error; err != nil {
				return err
			}
		}

		// 检查是否有子菜单
		var count int64
		if err := tx.Model(&rbac.SysMenu{}).Where("parent_id = ?", id).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return gorm.ErrRegistered // 存在子菜单，不能删除
		}

		// 删除菜单
		return tx.Delete(&rbac.SysMenu{}, id).Error
	})
}

func (r *menuRepo) GetByID(ctx context.Context, id uint) (*rbac.SysMenu, error) {
	var menu rbac.SysMenu
	err := r.db.WithContext(ctx).First(&menu, id).Error
	return &menu, err
}

func (r *menuRepo) GetTree(ctx context.Context) ([]*rbac.SysMenu, error) {
	var menus []*rbac.SysMenu
	err := r.db.WithContext(ctx).
		Order("sort ASC, id ASC").
		Find(&menus).Error
	if err != nil {
		return nil, err
	}
	return r.buildTree(menus, 0), nil
}

func (r *menuRepo) buildTree(menus []*rbac.SysMenu, parentID uint) []*rbac.SysMenu {
	var tree []*rbac.SysMenu
	for _, menu := range menus {
		if menu.ParentID == parentID {
			children := r.buildTree(menus, menu.ID)
			if len(children) > 0 {
				menu.Children = children
			}
			tree = append(tree, menu)
		}
	}
	return tree
}

func (r *menuRepo) GetByUserID(ctx context.Context, userID uint) ([]*rbac.SysMenu, error) {
	now := time.Now()
	var menus []*rbac.SysMenu
	err := r.db.WithContext(ctx).
		Where(`sys_menu.status = 1 AND sys_menu.visible = 1 AND (
			EXISTS (
				SELECT 1 FROM sys_role_menu
				JOIN sys_user_role ON sys_user_role.role_id = sys_role_menu.role_id
				JOIN sys_role ON sys_role.id = sys_user_role.role_id AND sys_role.status = 1 AND sys_role.deleted_at IS NULL
				WHERE sys_role_menu.menu_id = sys_menu.id AND sys_user_role.user_id = ?
			) OR EXISTS (
				SELECT 1 FROM sys_user_menu
				WHERE sys_user_menu.menu_id = sys_menu.id AND sys_user_menu.user_id = ?
				  AND (sys_user_menu.expires_at IS NULL OR sys_user_menu.expires_at > ?)
			)
		)`, userID, userID, now).
		Order("sys_menu.sort ASC, sys_menu.id ASC").
		Find(&menus).Error
	if err != nil {
		return nil, err
	}

	// 若用户通过个人附加权限仅勾选了子菜单，自动补齐其可见的父级目录节点，确保左侧菜单栏可正常展开
	haveIDs := make(map[uint]bool, len(menus))
	missingParents := make([]uint, 0)
	for _, m := range menus {
		haveIDs[m.ID] = true
	}
	for _, m := range menus {
		if m.ParentID > 0 && !haveIDs[m.ParentID] && !slices.Contains(missingParents, m.ParentID) {
			missingParents = append(missingParents, m.ParentID)
		}
	}
	if len(missingParents) > 0 {
		var allDirs []*rbac.SysMenu
		if dirErr := r.db.WithContext(ctx).
			Where("status = 1 AND visible = 1 AND type = 1").
			Find(&allDirs).Error; dirErr == nil {
			dirMap := make(map[uint]*rbac.SysMenu, len(allDirs))
			for _, d := range allDirs {
				dirMap[d.ID] = d
			}
			queue := missingParents
			for len(queue) > 0 {
				pid := queue[0]
				queue = queue[1:]
				if haveIDs[pid] {
					continue
				}
				if dir, ok := dirMap[pid]; ok {
					haveIDs[pid] = true
					menus = append(menus, dir)
					if dir.ParentID > 0 && !haveIDs[dir.ParentID] {
						queue = append(queue, dir.ParentID)
					}
				}
			}
			slices.SortFunc(menus, func(a, b *rbac.SysMenu) int {
				if a.Sort != b.Sort {
					return a.Sort - b.Sort
				}
				return int(a.ID) - int(b.ID)
			})
		}
	}

	return r.buildTree(menus, 0), nil
}

func (r *menuRepo) GetByRoleID(ctx context.Context, roleID uint) ([]*rbac.SysMenu, error) {
	var menus []*rbac.SysMenu
	err := r.db.WithContext(ctx).
		Joins("JOIN sys_role_menu ON sys_role_menu.menu_id = sys_menu.id").
		Where("sys_role_menu.role_id = ?", roleID).
		Find(&menus).Error
	return menus, err
}

func (r *menuRepo) HasUserMenuCode(ctx context.Context, userID uint, code string) (bool, error) {
	if rbac.IsPlatformAction(code) {
		return false, nil
	}
	now := time.Now()
	var count int64
	err := r.db.WithContext(ctx).
		Model(&rbac.SysMenu{}).
		Where(`sys_menu.code = ? AND sys_menu.status = 1 AND (
			EXISTS (
				SELECT 1 FROM sys_role_menu
				JOIN sys_user_role ON sys_user_role.role_id = sys_role_menu.role_id
				JOIN sys_role ON sys_role.id = sys_user_role.role_id AND sys_role.status = 1 AND sys_role.deleted_at IS NULL
				WHERE sys_role_menu.menu_id = sys_menu.id AND sys_user_role.user_id = ?
			) OR EXISTS (
				SELECT 1 FROM sys_user_menu
				WHERE sys_user_menu.menu_id = sys_menu.id AND sys_user_menu.user_id = ?
				  AND (sys_user_menu.expires_at IS NULL OR sys_user_menu.expires_at > ?)
			)
		)`, code, userID, userID, now).
		Count(&count).Error
	return count > 0, err
}

// NewMenuPermissionChecker gives plugin handlers the platform's active-user
// and menu authorization checks without introducing a server dependency.
func NewMenuPermissionChecker(db *gorm.DB) func(context.Context, uint, string) (bool, error) {
	roles, menus := NewRoleRepo(db), NewMenuRepo(db)
	return func(ctx context.Context, userID uint, code string) (bool, error) {
		if code == "" {
			return false, nil
		}
		active, err := IsActiveUser(ctx, db, userID)
		if err != nil || !active {
			return false, err
		}
		userRoles, err := roles.GetByUserID(ctx, userID)
		if err != nil {
			return false, err
		}
		if rbac.HasPlatformAction(userRoles, rbac.ActionPlatformAdminister) {
			return true, nil
		}
		if rbac.IsPlatformAction(code) {
			return false, nil
		}
		return menus.HasUserMenuCode(ctx, userID, code)
	}
}
