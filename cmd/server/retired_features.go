package server

import (
	"strings"

	"github.com/ydcloud-dy/opshub/internal/biz/rbac"
	"gorm.io/gorm"
)

// removeRetiredFeatureMenus also removes old role grants on upgraded installs.
// Historical analysis records and cluster resources are not affected.
func removeRetiredFeatureMenus(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var menus []rbac.SysMenu
		if err := tx.Unscoped().Select("id", "parent_id", "code", "path").Find(&menus).Error; err != nil {
			return err
		}
		ids := retiredFeatureMenuIDs(menus)
		if len(ids) == 0 {
			return nil
		}
		if err := tx.Where("menu_id IN ?", ids).Delete(&rbac.SysRoleMenu{}).Error; err != nil {
			return err
		}
		return tx.Unscoped().Where("id IN ?", ids).Delete(&rbac.SysMenu{}).Error
	})
}

func retiredFeatureMenuIDs(menus []rbac.SysMenu) []uint {
	retired := make(map[uint]bool)
	children := make(map[uint][]uint)
	var pending []uint
	for _, menu := range menus {
		children[menu.ParentID] = append(children[menu.ParentID], menu.ID)
		if menu.Code == "ai_diagnostics" || strings.HasPrefix(menu.Code, "ai:") ||
			menu.Path == "/ai" || strings.HasPrefix(menu.Path, "/ai/") ||
			menu.Path == "/kubernetes/addons" || strings.HasPrefix(menu.Path, "/kubernetes/addons/") {
			pending = append(pending, menu.ID)
		}
	}
	for len(pending) > 0 {
		id := pending[0]
		pending = pending[1:]
		if retired[id] {
			continue
		}
		retired[id] = true
		pending = append(pending, children[id]...)
	}
	var ids []uint
	for _, menu := range menus {
		if retired[menu.ID] {
			ids = append(ids, menu.ID)
		}
	}
	return ids
}
