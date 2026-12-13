package server

import (
	assetmodel "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/internal/biz/rbac"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func ensureNetworkDeviceMenu(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var parent rbac.SysMenu
		if err := tx.Where("code = ?", "asset-management").First(&parent).Error; err != nil {
			return err
		}
		var admin rbac.SysRole
		if err := tx.Where("code = ?", "admin").First(&admin).Error; err != nil {
			return err
		}
		var menu rbac.SysMenu
		if err := tx.Where("code = ?", assetmodel.NetworkDeviceMenuCode).Attrs(rbac.SysMenu{
			Code: assetmodel.NetworkDeviceMenuCode, Name: "网络设备", Type: 2, ParentID: parent.ID,
			Path: "/asset/network-devices", Component: "asset/NetworkDevices", Icon: "Share", Sort: 1, Visible: 1, Status: 1,
		}).FirstOrCreate(&menu).Error; err != nil {
			return err
		}
		var permission rbac.SysMenu
		if err := tx.Where("code = ?", assetmodel.NetworkDeviceManagePermission).Attrs(rbac.SysMenu{
			Code: assetmodel.NetworkDeviceManagePermission, Name: "维护网络设备", Type: 3, ParentID: menu.ID, Sort: 1, Status: 1,
		}).FirstOrCreate(&permission).Error; err != nil {
			return err
		}
		if permission.Visible != 0 {
			if err := tx.Model(&permission).Update("visible", 0).Error; err != nil {
				return err
			}
		}
		grants := []rbac.SysRoleMenu{{RoleID: admin.ID, MenuID: menu.ID}, {RoleID: admin.ID, MenuID: permission.ID}}
		return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&grants).Error
	})
}
