package rbac

import (
	"context"
	"time"

	biz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	"gorm.io/gorm"
)

type MenuPermissionSource struct {
	Code     string
	Name     string
	Path     string
	Type     int
	Visible  int
	RoleName string
}

// ListMenuPermissionSources includes hidden action codes as well as navigation.
func ListMenuPermissionSources(ctx context.Context, db *gorm.DB, userID uint, admin bool) ([]MenuPermissionSource, error) {
	var rows []MenuPermissionSource
	if admin {
		err := db.WithContext(ctx).Table("sys_menu AS m").
			Select("m.code, m.name, m.path, m.type, m.visible").
			Where("m.deleted_at IS NULL AND m.status = 1").
			Order("m.sort, m.id").Scan(&rows).Error
		return rows, err
	}
	now := time.Now()
	err := db.WithContext(ctx).Raw(`
		SELECT m.code, m.name, m.path, m.type, m.visible, src.role_name
		FROM sys_menu AS m
		JOIN (
			SELECT rm.menu_id, r.name AS role_name
			FROM sys_role_menu AS rm
			JOIN sys_role AS r ON r.id = rm.role_id AND r.status = 1 AND r.deleted_at IS NULL
			JOIN sys_user_role AS ur ON ur.role_id = r.id
			JOIN sys_user AS u ON u.id = ur.user_id AND u.status = 1 AND u.deleted_at IS NULL
			WHERE ur.user_id = ?
			UNION ALL
			SELECT um.menu_id, '个人授权' AS role_name
			FROM sys_user_menu AS um
			JOIN sys_user AS u ON u.id = um.user_id AND u.status = 1 AND u.deleted_at IS NULL
			WHERE um.user_id = ? AND (um.expires_at IS NULL OR um.expires_at > ?)
		) AS src ON src.menu_id = m.id
		WHERE m.deleted_at IS NULL AND m.status = 1
		ORDER BY m.sort, m.id
	`, userID, userID, now).Scan(&rows).Error
	return rows, err
}

type HostPermissionSource struct {
	HostID           uint
	HostName         string
	IP               string
	RoleName         string
	GroupName        string
	DirectHosts      bool
	IncludesChildren bool
	Permissions      uint
	ExpiresAt        *time.Time
}

// ListHostPermissionSources projects the source of each matching bit through the
// same subtree and explicit-host matcher used to enforce permissions.
func ListHostPermissionSources(ctx context.Context, db *gorm.DB, userID uint) ([]HostPermissionSource, error) {
	repo := &assetPermissionRepo{db: db}
	now := time.Now()
	var rows []HostPermissionSource
	err := repo.effectiveHostGrantsTable(ctx, userID, now).
		Select("h.id AS host_id, h.name AS host_name, h.ip, p.role_name, COALESCE(g.name, '') AS group_name, p.direct_hosts, p.include_children AS includes_children, p.permissions, p.expires_at").
		Joins("JOIN hosts AS h ON h.deleted_at IS NULL AND " + effectiveGrantMatchesHost).
		Joins("LEFT JOIN asset_group AS g ON g.id = p.origin_group_id AND g.deleted_at IS NULL").
		Where("p.permissions & ? <> 0", biz.PermissionAll).
		Order("h.id, p.grant_type, p.grant_id").Scan(&rows).Error
	return rows, err
}
