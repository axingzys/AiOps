package rbac

import (
	"errors"
	"slices"
)

var (
	ErrLastPlatformAdmin          = errors.New("必须保留至少一个启用的平台管理员")
	ErrProtectedPlatformAdminRole = errors.New("内置管理员角色不能禁用、删除或变更编码")
	ErrReservedPlatformAdminCode  = errors.New("admin 是内置管理员角色的保留编码")
)

const (
	PlatformAdminRoleCode = "admin"

	ActionPlatformAdminister         = "platform:administer"
	ActionPlatformPermissionsManage  = "platform:permissions:manage"
	ActionHostManageAll              = "asset:host:manage-all"
	ActionSiteGatewayManage          = "asset:site-gateway:manage"
	ActionDatabasePermissionsManage  = "database:permissions:manage"
	ActionKubernetesClusterManage    = "kubernetes:cluster:manage"
	ActionKubernetesMemberManage     = "kubernetes:member:manage"
	ActionKubernetesDatasourceManage = "kubernetes:datasource:manage"
	ActionKubernetesLoggingManage    = "kubernetes:logging:manage"
)

var platformActions = [...]string{
	ActionPlatformAdminister, ActionPlatformPermissionsManage,
	ActionHostManageAll, ActionSiteGatewayManage, ActionDatabasePermissionsManage,
	ActionKubernetesClusterManage, ActionKubernetesMemberManage,
	ActionKubernetesDatasourceManage, ActionKubernetesLoggingManage,
}

// PlatformActions are reserved capabilities of the active platform administrator.
// A role-menu association with the same code cannot confer one of these actions.
func PlatformActions() []string {
	return slices.Clone(platformActions[:])
}

func IsPlatformAction(code string) bool {
	return slices.Contains(platformActions[:], code)
}

func HasPlatformAction(roles []*SysRole, action string) bool {
	if !IsPlatformAction(action) {
		return false
	}
	for _, role := range roles {
		if role != nil && role.Code == PlatformAdminRoleCode && role.Status == 1 {
			return true
		}
	}
	return false
}

// PermissionOverviewRow is a read-only projection of current resource access.
type PermissionOverviewRow struct {
	Resource string   `json:"resource"`
	Scope    string   `json:"scope,omitempty"`
	Actions  []string `json:"actions"`
	Sources  []string `json:"sources"`
}
