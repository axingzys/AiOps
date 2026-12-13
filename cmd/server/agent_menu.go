package server

import (
	"errors"

	"github.com/ydcloud-dy/opshub/internal/biz/rbac"
	"gorm.io/gorm"
)

// Move the existing record so the original role grants keep working. Older
// installs can also contain both menu codes after a manual move.
func ensureAgentManagementMenu(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var assetMenu rbac.SysMenu
		if err := tx.Where("code = ?", "asset-management").First(&assetMenu).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}

		var menus []rbac.SysMenu
		if err := tx.Unscoped().Where("code IN ?", []string{"asset-agents", "plugin-agents"}).Find(&menus).Error; err != nil {
			return err
		}
		var current, legacy *rbac.SysMenu
		canonicalCodeExists := false
		for i := range menus {
			menu := &menus[i]
			if menu.Code == "asset-agents" {
				canonicalCodeExists = true
				if !menu.DeletedAt.Valid {
					current = menu
				}
			} else if !menu.DeletedAt.Valid {
				legacy = menu
			}
		}
		if current == nil {
			current, legacy = legacy, nil
		}
		if current == nil {
			return nil
		}

		code := current.Code
		if !canonicalCodeExists {
			code = "asset-agents"
		}
		if current.ParentID != assetMenu.ID || current.Path != "/asset/agents" || current.Code != code || current.Sort != 2 {
			if err := tx.Model(current).Updates(map[string]any{
				"parent_id": assetMenu.ID, "path": "/asset/agents", "code": code, "sort": 2,
			}).Error; err != nil {
				return err
			}
		}

		grantDirectory := func(from, to uint) error {
			return tx.Exec(`INSERT INTO sys_role_menu (role_id, menu_id)
				SELECT role_id, ? FROM sys_role_menu WHERE menu_id = ?
				ON DUPLICATE KEY UPDATE menu_id = ?`, to, from, to).Error
		}
		if legacy != nil {
			if err := grantDirectory(legacy.ID, current.ID); err != nil {
				return err
			}
			if err := tx.Model(&rbac.SysMenu{}).Where("parent_id = ?", legacy.ID).Update("parent_id", current.ID).Error; err != nil {
				return err
			}
			if err := tx.Delete(legacy).Error; err != nil {
				return err
			}
		}
		// The menu tree requires the parent directory to be assigned as well.
		return grantDirectory(current.ID, assetMenu.ID)
	})
}
