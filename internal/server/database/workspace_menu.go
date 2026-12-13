package database

import (
	"errors"

	rbacmodel "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	"gorm.io/gorm"
)

// EnsureWorkspaceMenus follows the existing action grants when relocating the
// database views. The handlers continue enforcing action and instance grants.
func EnsureWorkspaceMenus(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		for _, item := range []struct {
			parentPath string
			action     string
			menu       rbacmodel.SysMenu
		}{
			{"/monitor", permDatabaseDiagnosisView, rbacmodel.SysMenu{
				Name: "中间件监控", Code: "database_monitoring", Type: 2, Path: "/monitor/databases",
				Component: "monitor/DatabaseMonitoring", Icon: "DataLine", Sort: 3, Visible: 1, Status: 1,
			}},
			{"/audit", permDatabaseAuditView, rbacmodel.SysMenu{
				Name: "数据库操作", Code: "database_operation_audit", Type: 2, Path: "/audit/database-operations",
				Component: "audit/DatabaseOperations", Icon: "Document", Sort: 4, Visible: 1, Status: 1,
			}},
		} {
			var parent rbacmodel.SysMenu
			if err := tx.Where("path = ?", item.parentPath).First(&parent).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					continue
				}
				return err
			}
			menu := item.menu
			menu.ParentID = parent.ID
			if err := tx.Where("code = ?", menu.Code).Assign(map[string]any{"parent_id": parent.ID}).FirstOrCreate(&menu).Error; err != nil {
				return err
			}
			for _, id := range []uint{menu.ID, parent.ID} {
				if err := tx.Exec(`INSERT INTO sys_role_menu (role_id, menu_id)
					SELECT granted.role_id, ? FROM sys_role_menu AS granted
					JOIN sys_menu AS action ON action.id = granted.menu_id AND action.code = ? AND action.status = 1 AND action.deleted_at IS NULL
					ON DUPLICATE KEY UPDATE role_id = sys_role_menu.role_id`, id, item.action).Error; err != nil {
					return err
				}
			}
		}
		return nil
	})
}
