package rbac

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/internal/biz/rbac"
	"gorm.io/gorm"
)

var (
	ErrInvalidPersonalScope       = errors.New("无效的授权范围类型，仅支持按分组或按指定主机")
	ErrPersonalGroupRequired      = errors.New("按资产分组授权时必须选择有效的资产分组")
	ErrPersonalHostsRequired      = errors.New("按指定主机授权时请至少选择一台主机")
	ErrPersonalPermissionRequired = errors.New("请至少勾选一项主机操作权限")
)

type personalPermissionRepo struct {
	db *gorm.DB
}

func NewPersonalPermissionRepo(db *gorm.DB) rbac.PersonalPermissionRepo {
	return &personalPermissionRepo{db: db}
}

func (r *personalPermissionRepo) ensureActiveOrExistingUser(ctx context.Context, userID uint) error {
	if userID == 0 {
		return gorm.ErrRecordNotFound
	}
	var count int64
	if err := r.db.WithContext(ctx).Model(&rbac.SysUser{}).Where("id = ?", userID).Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func dedupeUintIDs(ids []uint) []uint {
	if len(ids) == 0 {
		return []uint{}
	}
	seen := make(map[uint]struct{}, len(ids))
	out := make([]uint, 0, len(ids))
	for _, id := range ids {
		if id == 0 {
			continue
		}
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			out = append(out, id)
		}
	}
	return out
}

func truncateRemark(s string) string {
	trimmed := strings.TrimSpace(s)
	runes := []rune(trimmed)
	if len(runes) > 250 {
		return string(runes[:250])
	}
	return trimmed
}

func (r *personalPermissionRepo) validateAndNormalizeHostUpsert(ctx context.Context, req rbac.PersonalHostGrantUpsert) (rbac.PersonalHostGrantUpsert, error) {
	scopeType := strings.TrimSpace(req.ScopeType)
	if scopeType == "" {
		if req.AssetGroupID > 0 {
			scopeType = rbac.PersonalAssetScopeGroup
		} else {
			scopeType = rbac.PersonalAssetScopeHosts
		}
	}
	if scopeType != rbac.PersonalAssetScopeGroup && scopeType != rbac.PersonalAssetScopeHosts {
		return req, ErrInvalidPersonalScope
	}

	perms := req.Permissions & rbac.PermissionAll
	if perms == 0 {
		return req, ErrPersonalPermissionRequired
	}
	// 自动包含「查看」基础位，避免授予终端/文件等操作权限却无法在主机列表看到目标主机
	perms |= rbac.PermissionView

	hostIDs := dedupeUintIDs(req.HostIDs)

	if scopeType == rbac.PersonalAssetScopeGroup {
		if req.AssetGroupID == 0 {
			return req, ErrPersonalGroupRequired
		}
		var groupCount int64
		if err := r.db.WithContext(ctx).Table("asset_group").
			Where("id = ? AND deleted_at IS NULL", req.AssetGroupID).
			Count(&groupCount).Error; err != nil {
			return req, err
		}
		if groupCount == 0 {
			return req, ErrPersonalGroupRequired
		}
	} else {
		if len(hostIDs) == 0 {
			return req, ErrPersonalHostsRequired
		}
		req.AssetGroupID = 0
		req.IncludeChildren = false
	}

	if len(hostIDs) > 0 {
		var validCount int64
		if err := r.db.WithContext(ctx).Table("hosts").
			Where("id IN ? AND deleted_at IS NULL", hostIDs).
			Count(&validCount).Error; err != nil {
			return req, err
		}
		if int(validCount) != len(hostIDs) {
			return req, errors.New("所选主机中包含不存在或已删除的主机")
		}
	}

	req.ScopeType = scopeType
	req.HostIDs = hostIDs
	req.Permissions = perms
	req.Remark = truncateRemark(req.Remark)
	return req, nil
}

func (r *personalPermissionRepo) hydrateHostGrants(ctx context.Context, records []rbac.SysUserAssetPermission) ([]rbac.PersonalHostGrantVO, error) {
	if len(records) == 0 {
		return []rbac.PersonalHostGrantVO{}, nil
	}
	now := time.Now()
	groupIDs := make([]uint, 0, len(records))
	allHostIDs := make([]uint, 0)
	for _, rec := range records {
		if rec.AssetGroupID > 0 {
			groupIDs = append(groupIDs, rec.AssetGroupID)
		}
		allHostIDs = append(allHostIDs, rec.HostIDs...)
	}
	groupIDs = dedupeUintIDs(groupIDs)
	allHostIDs = dedupeUintIDs(allHostIDs)

	groupNames := make(map[uint]string, len(groupIDs))
	if len(groupIDs) > 0 {
		var groups []struct {
			ID   uint
			Name string
		}
		if err := r.db.WithContext(ctx).Table("asset_group").
			Select("id, name").
			Where("id IN ? AND deleted_at IS NULL", groupIDs).
			Scan(&groups).Error; err != nil {
			return nil, err
		}
		for _, g := range groups {
			groupNames[g.ID] = g.Name
		}
	}

	hostMap := make(map[uint]rbac.PersonalGrantHostSummary, len(allHostIDs))
	if len(allHostIDs) > 0 {
		var hosts []rbac.PersonalGrantHostSummary
		if err := r.db.WithContext(ctx).Table("hosts AS h").
			Select("h.id, h.name, h.ip, h.group_id, COALESCE(g.name, '') AS group_name").
			Joins("LEFT JOIN asset_group AS g ON g.id = h.group_id AND g.deleted_at IS NULL").
			Where("h.id IN ? AND h.deleted_at IS NULL", allHostIDs).
			Scan(&hosts).Error; err != nil {
			return nil, err
		}
		for _, h := range hosts {
			hostMap[h.ID] = h
		}
	}

	out := make([]rbac.PersonalHostGrantVO, 0, len(records))
	for _, rec := range records {
		scopeType := rec.ScopeType
		if scopeType == "" {
			if rec.AssetGroupID > 0 {
				scopeType = rbac.PersonalAssetScopeGroup
			} else {
				scopeType = rbac.PersonalAssetScopeHosts
			}
		}
		hostIDs := []uint(rec.HostIDs)
		if hostIDs == nil {
			hostIDs = []uint{}
		}
		hosts := make([]rbac.PersonalGrantHostSummary, 0, len(hostIDs))
		for _, hid := range hostIDs {
			if summary, ok := hostMap[hid]; ok {
				hosts = append(hosts, summary)
			}
		}
		isExpired := rec.ExpiresAt != nil && !rec.ExpiresAt.After(now)
		out = append(out, rbac.PersonalHostGrantVO{
			ID:              rec.ID,
			UserID:          rec.UserID,
			ScopeType:       scopeType,
			AssetGroupID:    rec.AssetGroupID,
			AssetGroupName:  groupNames[rec.AssetGroupID],
			IncludeChildren: rec.IncludeChildren,
			HostIDs:         hostIDs,
			Hosts:           hosts,
			IsAllHosts:      scopeType == rbac.PersonalAssetScopeGroup && len(hostIDs) == 0,
			Permissions:     rec.Permissions & rbac.PermissionAll,
			ExpiresAt:       rec.ExpiresAt,
			IsExpired:       isExpired,
			Remark:          rec.Remark,
			CreatedAt:       rec.CreatedAt,
		})
	}
	return out, nil
}

func (r *personalPermissionRepo) GetOverview(ctx context.Context, userID uint) (*rbac.PersonalPermissionsOverview, error) {
	if err := r.ensureActiveOrExistingUser(ctx, userID); err != nil {
		return nil, err
	}
	now := time.Now()

	var hostRecords []rbac.SysUserAssetPermission
	if err := r.db.WithContext(ctx).
		Where("user_id = ?", userID).
		Order("id DESC").
		Find(&hostRecords).Error; err != nil {
		return nil, err
	}
	hostGrants, err := r.hydrateHostGrants(ctx, hostRecords)
	if err != nil {
		return nil, err
	}

	var userMenus []rbac.SysUserMenu
	if err := r.db.WithContext(ctx).
		Joins("JOIN sys_menu AS m ON m.id = sys_user_menu.menu_id AND m.deleted_at IS NULL AND m.status = 1").
		Where("sys_user_menu.user_id = ?", userID).
		Order("sys_user_menu.menu_id ASC").
		Find(&userMenus).Error; err != nil {
		return nil, err
	}

	menuIDs := make([]uint, 0, len(userMenus))
	var menuExpiresAt *time.Time
	var menuRemark string
	for i, um := range userMenus {
		menuIDs = append(menuIDs, um.MenuID)
		if i == 0 {
			menuExpiresAt = um.ExpiresAt
			menuRemark = um.Remark
		}
	}
	menuExpired := menuExpiresAt != nil && !menuExpiresAt.After(now)

	var roleRows []struct {
		MenuID   uint
		RoleName string
	}
	if err := r.db.WithContext(ctx).Table("sys_role_menu AS rm").
		Select("rm.menu_id, r.name AS role_name").
		Joins("JOIN sys_user_role AS ur ON ur.role_id = rm.role_id").
		Joins("JOIN sys_role AS r ON r.id = ur.role_id AND r.status = 1 AND r.deleted_at IS NULL").
		Joins("JOIN sys_menu AS m ON m.id = rm.menu_id AND m.deleted_at IS NULL AND m.status = 1").
		Where("ur.user_id = ?", userID).
		Order("r.sort ASC, r.id ASC").
		Scan(&roleRows).Error; err != nil {
		return nil, err
	}

	roleMenuMap := make(map[uint][]string)
	for _, row := range roleRows {
		if !slices.Contains(roleMenuMap[row.MenuID], row.RoleName) {
			roleMenuMap[row.MenuID] = append(roleMenuMap[row.MenuID], row.RoleName)
		}
	}

	return &rbac.PersonalPermissionsOverview{
		HostGrants: hostGrants,
		MenuGrants: rbac.PersonalMenuGrantsVO{
			MenuIDs:     menuIDs,
			RoleMenuMap: roleMenuMap,
			ExpiresAt:   menuExpiresAt,
			IsExpired:   menuExpired,
			Remark:      menuRemark,
		},
	}, nil
}

func (r *personalPermissionRepo) CreateHostGrant(ctx context.Context, userID uint, req rbac.PersonalHostGrantUpsert) (*rbac.PersonalHostGrantVO, error) {
	if err := r.ensureActiveOrExistingUser(ctx, userID); err != nil {
		return nil, err
	}
	normalized, err := r.validateAndNormalizeHostUpsert(ctx, req)
	if err != nil {
		return nil, err
	}
	record := rbac.SysUserAssetPermission{
		UserID:          userID,
		ScopeType:       normalized.ScopeType,
		AssetGroupID:    normalized.AssetGroupID,
		HostIDs:         rbac.UintArray(normalized.HostIDs),
		IncludeChildren: normalized.IncludeChildren,
		Permissions:     normalized.Permissions,
		ExpiresAt:       normalized.ExpiresAt,
		Remark:          normalized.Remark,
	}
	if err := r.db.WithContext(ctx).Create(&record).Error; err != nil {
		return nil, err
	}
	hydrated, err := r.hydrateHostGrants(ctx, []rbac.SysUserAssetPermission{record})
	if err != nil || len(hydrated) == 0 {
		return nil, err
	}
	return &hydrated[0], nil
}

func (r *personalPermissionRepo) UpdateHostGrant(ctx context.Context, userID, grantID uint, req rbac.PersonalHostGrantUpsert) (*rbac.PersonalHostGrantVO, error) {
	if grantID == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	if err := r.ensureActiveOrExistingUser(ctx, userID); err != nil {
		return nil, err
	}
	var existing rbac.SysUserAssetPermission
	if err := r.db.WithContext(ctx).Where("id = ? AND user_id = ?", grantID, userID).First(&existing).Error; err != nil {
		return nil, err
	}
	normalized, err := r.validateAndNormalizeHostUpsert(ctx, req)
	if err != nil {
		return nil, err
	}

	updates := map[string]any{
		"scope_type":       normalized.ScopeType,
		"asset_group_id":   normalized.AssetGroupID,
		"host_ids":         rbac.UintArray(normalized.HostIDs),
		"include_children": normalized.IncludeChildren,
		"permissions":      normalized.Permissions,
		"expires_at":       normalized.ExpiresAt,
		"remark":           normalized.Remark,
	}
	if err := r.db.WithContext(ctx).Model(&existing).Updates(updates).Error; err != nil {
		return nil, err
	}
	if err := r.db.WithContext(ctx).First(&existing, grantID).Error; err != nil {
		return nil, err
	}
	hydrated, err := r.hydrateHostGrants(ctx, []rbac.SysUserAssetPermission{existing})
	if err != nil || len(hydrated) == 0 {
		return nil, err
	}
	return &hydrated[0], nil
}

func (r *personalPermissionRepo) DeleteHostGrant(ctx context.Context, userID, grantID uint) error {
	if userID == 0 || grantID == 0 {
		return gorm.ErrRecordNotFound
	}
	res := r.db.WithContext(ctx).Unscoped().
		Where("id = ? AND user_id = ?", grantID, userID).
		Delete(&rbac.SysUserAssetPermission{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (r *personalPermissionRepo) SaveMenuGrants(ctx context.Context, userID uint, req rbac.PersonalMenuGrantSave) error {
	if err := r.ensureActiveOrExistingUser(ctx, userID); err != nil {
		return err
	}
	menuIDs := dedupeUintIDs(req.MenuIDs)
	validMenus := make([]rbac.SysMenu, 0, len(menuIDs))
	if len(menuIDs) > 0 {
		if err := r.db.WithContext(ctx).
			Select("id, code").
			Where("id IN ? AND status = 1", menuIDs).
			Find(&validMenus).Error; err != nil {
			return err
		}
	}
	allowedIDs := make([]uint, 0, len(validMenus))
	for _, m := range validMenus {
		if rbac.IsPlatformAction(strings.TrimSpace(m.Code)) {
			return errors.New("平台超级管理保留权限不可通过个人菜单直接授予")
		}
		allowedIDs = append(allowedIDs, m.ID)
	}
	remark := truncateRemark(req.Remark)

	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("user_id = ?", userID).Delete(&rbac.SysUserMenu{}).Error; err != nil {
			return err
		}
		if len(allowedIDs) == 0 {
			return nil
		}
		rows := make([]rbac.SysUserMenu, 0, len(allowedIDs))
		for _, mid := range allowedIDs {
			rows = append(rows, rbac.SysUserMenu{
				UserID:    userID,
				MenuID:    mid,
				ExpiresAt: req.ExpiresAt,
				Remark:    remark,
			})
		}
		return tx.Create(&rows).Error
	})
}

func (r *personalPermissionRepo) CopyActiveGrants(ctx context.Context, sourceUserID, targetUserID uint) error {
	if sourceUserID == 0 || targetUserID == 0 || sourceUserID == targetUserID {
		return nil
	}
	now := time.Now()
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var hostGrants []rbac.SysUserAssetPermission
		if err := tx.Where("user_id = ? AND (expires_at IS NULL OR expires_at > ?)", sourceUserID, now).
			Order("id ASC").
			Find(&hostGrants).Error; err != nil {
			return err
		}
		if len(hostGrants) > 0 {
			clonedHosts := make([]rbac.SysUserAssetPermission, 0, len(hostGrants))
			for _, g := range hostGrants {
				clonedHosts = append(clonedHosts, rbac.SysUserAssetPermission{
					UserID:          targetUserID,
					ScopeType:       g.ScopeType,
					AssetGroupID:    g.AssetGroupID,
					HostIDs:         slices.Clone(g.HostIDs),
					IncludeChildren: g.IncludeChildren,
					Permissions:     g.Permissions,
					ExpiresAt:       g.ExpiresAt,
					Remark:          g.Remark,
				})
			}
			if err := tx.Create(&clonedHosts).Error; err != nil {
				return err
			}
		}

		var menuGrants []rbac.SysUserMenu
		if err := tx.Where("user_id = ? AND (expires_at IS NULL OR expires_at > ?)", sourceUserID, now).
			Order("menu_id ASC").
			Find(&menuGrants).Error; err != nil {
			return err
		}
		if len(menuGrants) > 0 {
			if err := tx.Where("user_id = ?", targetUserID).Delete(&rbac.SysUserMenu{}).Error; err != nil {
				return err
			}
			clonedMenus := make([]rbac.SysUserMenu, 0, len(menuGrants))
			for _, m := range menuGrants {
				clonedMenus = append(clonedMenus, rbac.SysUserMenu{
					UserID:    targetUserID,
					MenuID:    m.MenuID,
					ExpiresAt: m.ExpiresAt,
					Remark:    m.Remark,
				})
			}
			if err := tx.Create(&clonedMenus).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *personalPermissionRepo) GetActiveGrantCountsMap(ctx context.Context, userIDs []uint) (map[uint]rbac.PersonalGrantCounts, error) {
	result := make(map[uint]rbac.PersonalGrantCounts, len(userIDs))
	ids := dedupeUintIDs(userIDs)
	if len(ids) == 0 {
		return result, nil
	}
	now := time.Now()
	db := r.db.WithContext(ctx)
	migrator := db.Migrator()

	type countRow struct {
		UserID uint
		Total  int
	}

	if migrator.HasTable("sys_user_asset_permission") {
		var hostRows []countRow
		if err := db.Table("sys_user_asset_permission").
			Select("user_id, COUNT(*) AS total").
			Where("user_id IN ? AND deleted_at IS NULL AND (expires_at IS NULL OR expires_at > ?)", ids, now).
			Group("user_id").
			Scan(&hostRows).Error; err == nil {
			for _, row := range hostRows {
				c := result[row.UserID]
				c.HostGrants = row.Total
				result[row.UserID] = c
			}
		}
	}

	if migrator.HasTable("sys_user_menu") {
		var menuRows []countRow
		if err := db.Table("sys_user_menu AS um").
			Select("um.user_id, COUNT(DISTINCT um.menu_id) AS total").
			Joins("JOIN sys_menu AS m ON m.id = um.menu_id AND m.deleted_at IS NULL AND m.status = 1").
			Where("um.user_id IN ? AND (um.expires_at IS NULL OR um.expires_at > ?)", ids, now).
			Group("um.user_id").
			Scan(&menuRows).Error; err == nil {
			for _, row := range menuRows {
				c := result[row.UserID]
				c.MenuGrants = row.Total
				result[row.UserID] = c
			}
		}
	}

	return result, nil
}
