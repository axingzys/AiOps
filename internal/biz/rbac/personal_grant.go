package rbac

import (
	"context"
	"time"

	"gorm.io/gorm"
)

const (
	PersonalAssetScopeGroup = "group"
	PersonalAssetScopeHosts = "hosts"
)

// SysUserAssetPermission 用户个人专属主机/资产分组授权
// 与用户所属角色的主机权限按 BIT_OR 取并集；支持按分组（含子分组）或跨分组直接指定主机，并支持到期自动失效。
type SysUserAssetPermission struct {
	ID              uint           `gorm:"primarykey" json:"id"`
	CreatedAt       time.Time      `json:"createdAt"`
	UpdatedAt       time.Time      `json:"updatedAt"`
	DeletedAt       gorm.DeletedAt `gorm:"index" json:"-"`
	UserID          uint           `gorm:"not null;index:idx_user_asset" json:"userId"`
	ScopeType       string         `gorm:"type:varchar(20);not null;default:'group';index:idx_user_asset" json:"scopeType"` // group | hosts
	AssetGroupID    uint           `gorm:"not null;default:0;index:idx_user_asset" json:"assetGroupId"`
	HostIDs         UintArray      `gorm:"type:json" json:"hostIds"`
	IncludeChildren bool           `gorm:"not null;default:false" json:"includeChildren"`
	Permissions     uint           `gorm:"type:int unsigned;default:1;comment:操作权限位掩码：1=查看,2=编辑,4=删除,8=终端,16=文件,32=采集,64=桌面" json:"permissions"`
	ExpiresAt       *time.Time     `gorm:"index" json:"expiresAt,omitempty"`
	Remark          string         `gorm:"type:varchar(255)" json:"remark"`
}

func (SysUserAssetPermission) TableName() string {
	return "sys_user_asset_permission"
}

// SysUserMenu 用户个人附加菜单/功能按钮权限
// 与用户所属角色的菜单权限取并集；不支持授予平台级超管保留动作（platform:*）。
type SysUserMenu struct {
	UserID    uint       `gorm:"primaryKey;column:user_id;index:idx_user_menu" json:"userId"`
	MenuID    uint       `gorm:"primaryKey;column:menu_id;index:idx_user_menu" json:"menuId"`
	ExpiresAt *time.Time `gorm:"index" json:"expiresAt,omitempty"`
	Remark    string     `gorm:"type:varchar(255)" json:"remark"`
	CreatedAt time.Time  `json:"createdAt"`
	UpdatedAt time.Time  `json:"updatedAt"`
}

func (SysUserMenu) TableName() string {
	return "sys_user_menu"
}

type PersonalGrantHostSummary struct {
	ID        uint   `json:"id"`
	Name      string `json:"name"`
	IP        string `json:"ip"`
	GroupID   uint   `json:"groupId"`
	GroupName string `json:"groupName,omitempty"`
}

type PersonalHostGrantVO struct {
	ID              uint                       `json:"id"`
	UserID          uint                       `json:"userId"`
	ScopeType       string                     `json:"scopeType"`
	AssetGroupID    uint                       `json:"assetGroupId"`
	AssetGroupName  string                     `json:"assetGroupName,omitempty"`
	IncludeChildren bool                       `json:"includeChildren"`
	HostIDs         []uint                     `json:"hostIds"`
	Hosts           []PersonalGrantHostSummary `json:"hosts,omitempty"`
	IsAllHosts      bool                       `json:"isAllHosts"`
	Permissions     uint                       `json:"permissions"`
	ExpiresAt       *time.Time                 `json:"expiresAt,omitempty"`
	IsExpired       bool                       `json:"isExpired"`
	Remark          string                     `json:"remark"`
	CreatedAt       time.Time                  `json:"createdAt"`
}

type PersonalMenuGrantsVO struct {
	MenuIDs     []uint              `json:"menuIds"`
	RoleMenuMap map[uint][]string   `json:"roleMenuMap"`
	ExpiresAt   *time.Time          `json:"expiresAt,omitempty"`
	IsExpired   bool                `json:"isExpired"`
	Remark      string              `json:"remark"`
}

type PersonalPermissionsOverview struct {
	HostGrants []PersonalHostGrantVO `json:"hostGrants"`
	MenuGrants PersonalMenuGrantsVO  `json:"menuGrants"`
}

type PersonalHostGrantUpsert struct {
	ScopeType       string     `json:"scopeType"`
	AssetGroupID    uint       `json:"assetGroupId"`
	IncludeChildren bool       `json:"includeChildren"`
	HostIDs         []uint     `json:"hostIds"`
	Permissions     uint       `json:"permissions"`
	ExpiresAt       *time.Time `json:"expiresAt"`
	Remark          string     `json:"remark"`
}

type PersonalMenuGrantSave struct {
	MenuIDs   []uint     `json:"menuIds"`
	ExpiresAt *time.Time `json:"expiresAt"`
	Remark    string     `json:"remark"`
}

type PersonalGrantCounts struct {
	HostGrants int `json:"hostGrants"`
	MenuGrants int `json:"menuGrants"`
}

// PersonalPermissionRepo 管理用户个人主机与附加功能权限
type PersonalPermissionRepo interface {
	GetOverview(ctx context.Context, userID uint) (*PersonalPermissionsOverview, error)
	CreateHostGrant(ctx context.Context, userID uint, req PersonalHostGrantUpsert) (*PersonalHostGrantVO, error)
	UpdateHostGrant(ctx context.Context, userID, grantID uint, req PersonalHostGrantUpsert) (*PersonalHostGrantVO, error)
	DeleteHostGrant(ctx context.Context, userID, grantID uint) error
	SaveMenuGrants(ctx context.Context, userID uint, req PersonalMenuGrantSave) error
	CopyActiveGrants(ctx context.Context, sourceUserID, targetUserID uint) error
	GetActiveGrantCountsMap(ctx context.Context, userIDs []uint) (map[uint]PersonalGrantCounts, error)
}
