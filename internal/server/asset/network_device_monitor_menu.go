package asset

import (
	"errors"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/internal/biz/rbac"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func EnsureNetworkDeviceMonitorMenu(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var parent rbac.SysMenu
		if err := tx.Where("path = ?", "/monitor").First(&parent).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		var admin rbac.SysRole
		if err := tx.Where("code = ?", "admin").First(&admin).Error; err != nil {
			return err
		}
		var menu rbac.SysMenu
		if err := tx.Where("code = ?", assetbiz.NetworkDeviceMonitorMenuCode).Attrs(rbac.SysMenu{
			Name: "网络设备监控", Code: assetbiz.NetworkDeviceMonitorMenuCode, Type: 2, ParentID: parent.ID,
			Path: "/monitor/network-devices", Component: "monitor/NetworkDeviceMonitoring", Icon: "Share", Sort: 4, Visible: 1, Status: 1,
		}).FirstOrCreate(&menu).Error; err != nil {
			return err
		}
		grant := rbac.SysRoleMenu{RoleID: admin.ID, MenuID: menu.ID}
		return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&grant).Error
	})
}
