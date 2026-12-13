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
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/internal/biz/rbac"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type userRepo struct {
	db           *gorm.DB
	roleMutation PlatformRoleMutation
}

func NewUserRepo(db *gorm.DB) rbac.UserRepo {
	return NewUserRepoWithRoleMutation(db, nil)
}

func NewUserRepoWithRoleMutation(db *gorm.DB, roleMutation PlatformRoleMutation) rbac.UserRepo {
	return &userRepo{db: db, roleMutation: roleMutation}
}

// IsActiveUser checks the current account without loading its profile associations.
func IsActiveUser(ctx context.Context, db *gorm.DB, userID uint) (bool, error) {
	if userID == 0 {
		return false, nil
	}
	var count int64
	err := db.WithContext(ctx).Model(&rbac.SysUser{}).
		Where("id = ? AND status = 1", userID).Count(&count).Error
	return count == 1, err
}

func (r *userRepo) Create(ctx context.Context, user *rbac.SysUser) error {
	create := func(tx *gorm.DB) error {
		if user.DepartmentID == 0 {
			tx = tx.Omit("department_id")
		}
		return tx.Create(user).Error
	}
	if len(user.Roles) > 0 && r.roleMutation != nil {
		if err := create(r.db.WithContext(ctx)); err != nil {
			return err
		}
		if err := withPlatformRoleMutation(ctx, r.db, r.roleMutation, user.ID, 0, func(*gorm.DB) error {
			return nil
		}); err != nil {
			_ = r.db.WithContext(ctx).Unscoped().Delete(&rbac.SysUser{}, user.ID).Error
			return err
		}
		return nil
	}
	return create(r.db.WithContext(ctx))
}

// UserSessionState loads the current account status and revocation version in one query.
func UserSessionState(ctx context.Context, db *gorm.DB, userID uint) (bool, uint64, error) {
	var user rbac.SysUser
	err := db.WithContext(ctx).Select("status", "token_version").First(&user, userID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, 0, nil
	}
	return user.Status == 1, user.TokenVersion, err
}

func (r *userRepo) Update(ctx context.Context, id uint, changes rbac.UserUpdate) error {
	if id == 0 {
		return gorm.ErrRecordNotFound
	}
	fields := make(map[string]any)
	if changes.RealName != nil {
		fields["real_name"] = *changes.RealName
	}
	if changes.Email != nil {
		fields["email"] = *changes.Email
	}
	if changes.Phone != nil {
		fields["phone"] = *changes.Phone
	}
	if changes.Bio != nil {
		fields["bio"] = *changes.Bio
	}
	if changes.Username != nil {
		fields["username"] = *changes.Username
	}
	if changes.DepartmentID != nil {
		fields["department_id"] = *changes.DepartmentID
	}
	if changes.Avatar != nil {
		fields["avatar"] = *changes.Avatar
	}
	if changes.Source != nil {
		fields["source"] = *changes.Source
	}
	if changes.Status == nil {
		if len(fields) == 0 {
			return nil
		}
		return r.db.WithContext(ctx).Model(&rbac.SysUser{}).Where("id = ?", id).Updates(fields).Error
	}
	var current rbac.SysUser
	if err := r.db.WithContext(ctx).Select("status").First(&current, id).Error; err != nil {
		return err
	}
	if current.Status == *changes.Status {
		if len(fields) == 0 {
			return nil
		}
		return r.db.WithContext(ctx).Model(&rbac.SysUser{}).Where("id = ?", id).Updates(fields).Error
	}
	fields["status"] = *changes.Status
	return withPlatformRoleMutation(ctx, r.db, r.roleMutation, id, 0, func(tx *gorm.DB) error {
		if *changes.Status == 0 {
			if err := protectLastPlatformAdmin(tx, id, nil); err != nil {
				return err
			}
		}
		var previous rbac.SysUser
		if err := tx.Select("status").Clauses(clause.Locking{Strength: "UPDATE"}).First(&previous, id).Error; err != nil {
			return err
		}
		if previous.Status == 1 && *changes.Status == 0 {
			fields["token_version"] = gorm.Expr("token_version + 1")
		}
		return tx.Model(&rbac.SysUser{}).Where("id = ?", id).Updates(fields).Error
	})
}

// Lock the built-in role before checking active memberships. All operations
// that can remove an active administrator take this lock in the same order.
func protectLastPlatformAdmin(tx *gorm.DB, userID uint, retainedRoles []uint) error {
	lock := clause.Locking{Strength: "UPDATE"}
	var role rbac.SysRole
	err := tx.Select("id", "code", "status").Where("code = ?", rbac.PlatformAdminRoleCode).
		Clauses(lock).Take(&role).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if role.Code != rbac.PlatformAdminRoleCode || role.Status != 1 || slices.Contains(retainedRoles, role.ID) {
		return nil
	}

	var active []uint
	if err := tx.Table("sys_user_role AS membership").
		Joins("JOIN sys_user AS account ON account.id = membership.user_id").
		Where("membership.role_id = ? AND account.status = 1 AND account.deleted_at IS NULL", role.ID).
		Order("account.id").Limit(2).Clauses(lock).Pluck("account.id", &active).Error; err != nil {
		return err
	}
	if len(active) == 1 && active[0] == userID {
		return rbac.ErrLastPlatformAdmin
	}
	return nil
}

func (r *userRepo) UpdatePassword(ctx context.Context, userID uint, hashedPassword string, expectedHash *string) error {
	query := r.db.WithContext(ctx).Model(&rbac.SysUser{}).Where("id = ?", userID)
	if expectedHash != nil {
		query = query.Where("password = ? AND status = 1", *expectedHash)
	}
	result := query.Updates(map[string]any{"password": hashedPassword, "token_version": gorm.Expr("token_version + 1")})
	return requireAccountUpdate(result)
}

func (r *userRepo) RevokeSessions(ctx context.Context, userID uint) error {
	result := r.db.WithContext(ctx).Model(&rbac.SysUser{}).Where("id = ?", userID).Update("token_version", gorm.Expr("token_version + 1"))
	return requireAccountUpdate(result)
}

func requireAccountUpdate(result *gorm.DB) error {
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return errors.New("账号状态已变化，请重试")
	}
	return nil
}

func (r *userRepo) Delete(ctx context.Context, id uint) error {
	return withPlatformRoleMutation(ctx, r.db, r.roleMutation, id, 0, func(tx *gorm.DB) error {
		if err := protectLastPlatformAdmin(tx, id, nil); err != nil {
			return err
		}
		return tx.Delete(&rbac.SysUser{}, id).Error
	})
}

func (r *userRepo) GetByID(ctx context.Context, id uint) (*rbac.SysUser, error) {
	var user rbac.SysUser
	err := r.db.WithContext(ctx).Preload("Department").Preload("Roles").Preload("Positions").First(&user, id).Error
	return &user, err
}

func (r *userRepo) GetByUsername(ctx context.Context, username string) (*rbac.SysUser, error) {
	var user rbac.SysUser
	// 直接使用 Preload 加载关联数据
	err := r.db.WithContext(ctx).
		Preload("Department").
		Preload("Roles").
		Preload("Positions").
		Where("username = ?", username).
		First(&user).Error
	if err != nil {
		return &user, err
	}
	return &user, nil
}

func (r *userRepo) List(ctx context.Context, page, pageSize int, keyword string, departmentID uint) ([]*rbac.SysUser, int64, error) {
	users, total, _, _, err := r.ListGovernance(ctx, rbac.UserListFilter{
		Page:         page,
		PageSize:     pageSize,
		Keyword:      keyword,
		DepartmentID: departmentID,
		DeptScope:    "subtree",
	})
	return users, total, err
}

func (r *userRepo) resolveDepartmentSubtreeIDs(ctx context.Context, rootID uint) ([]uint, error) {
	if rootID == 0 {
		return nil, nil
	}
	var rows []struct {
		ID       uint
		ParentID uint
	}
	if err := r.db.WithContext(ctx).Model(&rbac.SysDepartment{}).
		Select("id, parent_id").
		Scan(&rows).Error; err != nil {
		return []uint{rootID}, nil
	}
	childrenMap := make(map[uint][]uint, len(rows))
	for _, row := range rows {
		childrenMap[row.ParentID] = append(childrenMap[row.ParentID], row.ID)
	}
	seen := map[uint]struct{}{rootID: {}}
	queue := []uint{rootID}
	result := []uint{rootID}
	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]
		for _, childID := range childrenMap[curr] {
			if _, exists := seen[childID]; !exists {
				seen[childID] = struct{}{}
				result = append(result, childID)
				queue = append(queue, childID)
			}
		}
	}
	return result, nil
}

func (r *userRepo) applyDepartmentScope(query *gorm.DB, deptScope string, departmentID uint, subtreeIDs []uint) *gorm.DB {
	switch deptScope {
	case "unassigned":
		return query.Where("(sys_user.department_id = 0 OR sys_user.department_id IS NULL)")
	case "direct":
		if departmentID > 0 {
			return query.Where("sys_user.department_id = ?", departmentID)
		}
	default:
		if departmentID > 0 {
			if len(subtreeIDs) > 1 {
				return query.Where("sys_user.department_id IN ?", subtreeIDs)
			}
			return query.Where("sys_user.department_id = ?", departmentID)
		}
	}
	return query
}

func (r *userRepo) ListGovernance(ctx context.Context, filter rbac.UserListFilter) ([]*rbac.SysUser, int64, *rbac.UserGovernanceFacets, map[uint]bool, error) {
	var users []*rbac.SysUser
	var total int64

	now := time.Now()
	inactiveCutoff := now.AddDate(0, 0, -30)
	var subtreeIDs []uint
	if filter.DepartmentID > 0 && filter.DeptScope != "direct" && filter.DeptScope != "unassigned" {
		subtreeIDs, _ = r.resolveDepartmentSubtreeIDs(ctx, filter.DepartmentID)
	}

	query := r.db.WithContext(ctx).Model(&rbac.SysUser{})
	query = r.applyDepartmentScope(query, filter.DeptScope, filter.DepartmentID, subtreeIDs)

	if kw := strings.TrimSpace(filter.Keyword); kw != "" {
		like := "%" + kw + "%"
		query = query.Where(
			"(sys_user.username LIKE ? OR sys_user.real_name LIKE ? OR sys_user.email LIKE ? OR sys_user.phone LIKE ?)",
			like, like, like, like,
		)
	}

	if filter.WithoutRole {
		query = query.Where("NOT EXISTS (SELECT 1 FROM sys_user_role ur JOIN sys_role sr ON sr.id = ur.role_id AND sr.deleted_at IS NULL WHERE ur.user_id = sys_user.id)")
	} else if filter.RoleID > 0 {
		query = query.Where("EXISTS (SELECT 1 FROM sys_user_role ur WHERE ur.user_id = sys_user.id AND ur.role_id = ?)", filter.RoleID)
	}

	switch filter.Source {
	case rbac.UserSourceLDAP:
		query = query.Where("sys_user.source = ?", rbac.UserSourceLDAP)
	case rbac.UserSourceLocal:
		query = query.Where("(sys_user.source = ? OR sys_user.source = '' OR sys_user.source IS NULL)", rbac.UserSourceLocal)
	}

	switch filter.Status {
	case "active":
		query = query.Where("sys_user.status = 1")
	case "disabled":
		query = query.Where("sys_user.status = 0")
	case "locked":
		query = query.Where("EXISTS (SELECT 1 FROM sys_user_login_attempt la WHERE la.username = sys_user.username AND la.locked_until > ?)", now)
	}

	switch filter.MFA {
	case "enabled":
		query = query.Where("EXISTS (SELECT 1 FROM mfa_settings ms WHERE ms.user_id = sys_user.id AND ms.totp_enabled = 1 AND ms.totp_verified = 1)")
	case "disabled":
		query = query.Where("NOT EXISTS (SELECT 1 FROM mfa_settings ms WHERE ms.user_id = sys_user.id AND ms.totp_enabled = 1 AND ms.totp_verified = 1)")
	}

	if filter.Inactive == "30d" {
		query = query.Where("(sys_user.last_login_at IS NULL OR sys_user.last_login_at < ?)", inactiveCutoff)
	}

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, nil, nil, err
	}

	err := query.Preload("Department").Preload("Roles").Preload("Positions").
		Offset((filter.Page - 1) * filter.PageSize).Limit(filter.PageSize).
		Order("sys_user.created_at DESC").
		Find(&users).Error
	if err != nil {
		return nil, 0, nil, nil, err
	}

	userIDs := make([]uint, 0, len(users))
	for _, u := range users {
		userIDs = append(userIDs, u.ID)
	}
	mfaMap, _ := r.GetMFAEnabledMap(ctx, userIDs)
	facets := r.computeGovernanceFacets(ctx, now, inactiveCutoff)

	return users, total, facets, mfaMap, nil
}

func (r *userRepo) computeGovernanceFacets(ctx context.Context, now, inactiveCutoff time.Time) *rbac.UserGovernanceFacets {
	var agg struct {
		Total          int64
		Active         int64
		Disabled       int64
		UnassignedDept int64
		LDAP           int64
		Inactive30d    int64
		WithoutRole    int64
		MFAEnabled     int64
		Locked         int64
	}
	err := r.db.WithContext(ctx).Model(&rbac.SysUser{}).Select(`
		COUNT(*) AS total,
		COALESCE(SUM(CASE WHEN sys_user.status = 1 THEN 1 ELSE 0 END), 0) AS active,
		COALESCE(SUM(CASE WHEN sys_user.status = 0 THEN 1 ELSE 0 END), 0) AS disabled,
		COALESCE(SUM(CASE WHEN sys_user.department_id = 0 OR sys_user.department_id IS NULL THEN 1 ELSE 0 END), 0) AS unassigned_dept,
		COALESCE(SUM(CASE WHEN sys_user.source = 'ldap' THEN 1 ELSE 0 END), 0) AS ldap,
		COALESCE(SUM(CASE WHEN sys_user.last_login_at IS NULL OR sys_user.last_login_at < ? THEN 1 ELSE 0 END), 0) AS inactive30d,
		COALESCE(SUM(CASE WHEN NOT EXISTS (SELECT 1 FROM sys_user_role ur JOIN sys_role sr ON sr.id = ur.role_id AND sr.deleted_at IS NULL WHERE ur.user_id = sys_user.id) THEN 1 ELSE 0 END), 0) AS without_role,
		COALESCE(SUM(CASE WHEN EXISTS (SELECT 1 FROM mfa_settings ms WHERE ms.user_id = sys_user.id AND ms.totp_enabled = 1 AND ms.totp_verified = 1) THEN 1 ELSE 0 END), 0) AS mfa_enabled,
		COALESCE(SUM(CASE WHEN EXISTS (SELECT 1 FROM sys_user_login_attempt la WHERE la.username = sys_user.username AND la.locked_until > ?) THEN 1 ELSE 0 END), 0) AS locked
	`, inactiveCutoff, now).Scan(&agg).Error
	if err != nil {
		return &rbac.UserGovernanceFacets{}
	}
	unenrolled := agg.Total - agg.MFAEnabled
	if unenrolled < 0 {
		unenrolled = 0
	}
	return &rbac.UserGovernanceFacets{
		Total:          agg.Total,
		Active:         agg.Active,
		Disabled:       agg.Disabled,
		Locked:         agg.Locked,
		UnassignedDept: agg.UnassignedDept,
		WithoutRole:    agg.WithoutRole,
		MFAEnabled:     agg.MFAEnabled,
		MFAUnenrolled:  unenrolled,
		Inactive30d:    agg.Inactive30d,
		LDAP:           agg.LDAP,
	}
}

func (r *userRepo) GetMFAEnabledMap(ctx context.Context, userIDs []uint) (map[uint]bool, error) {
	result := make(map[uint]bool, len(userIDs))
	if len(userIDs) == 0 {
		return result, nil
	}
	var enabledIDs []uint
	err := r.db.WithContext(ctx).Table("mfa_settings").
		Where("user_id IN ? AND totp_enabled = ? AND totp_verified = ?", userIDs, true, true).
		Pluck("user_id", &enabledIDs).Error
	if err != nil {
		return result, err
	}
	for _, uid := range enabledIDs {
		result[uid] = true
	}
	return result, nil
}

func (r *userRepo) BatchAssignDepartment(ctx context.Context, userIDs []uint, departmentID uint) error {
	if len(userIDs) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if departmentID > 0 {
			var count int64
			if err := tx.Model(&rbac.SysDepartment{}).Where("id = ?", departmentID).Count(&count).Error; err != nil {
				return err
			}
			if count == 0 {
				return gorm.ErrRecordNotFound
			}
		}
		return tx.Model(&rbac.SysUser{}).Where("id IN ?", userIDs).Update("department_id", departmentID).Error
	})
}

func (r *userRepo) AssignRoles(ctx context.Context, userID uint, roleIDs []uint) error {
	return withPlatformRoleMutation(ctx, r.db, r.roleMutation, userID, 0, func(tx *gorm.DB) error {
		if err := protectLastPlatformAdmin(tx, userID, roleIDs); err != nil {
			return err
		}
		// 删除原有角色
		if err := tx.Where("user_id = ?", userID).Delete(&rbac.SysUserRole{}).Error; err != nil {
			return err
		}

		// 添加新角色
		for _, roleID := range roleIDs {
			userRole := &rbac.SysUserRole{
				UserID: userID,
				RoleID: roleID,
			}
			if err := tx.Create(userRole).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *userRepo) AssignPositions(ctx context.Context, userID uint, positionIDs []uint) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 删除原有岗位
		if err := tx.Where("user_id = ?", userID).Delete(&rbac.SysUserPosition{}).Error; err != nil {
			return err
		}

		// 添加新岗位
		for _, positionID := range positionIDs {
			userPosition := &rbac.SysUserPosition{
				UserID:     userID,
				PositionID: positionID,
			}
			if err := tx.Create(userPosition).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *userRepo) UpdateLastLogin(ctx context.Context, userID uint) error {
	return r.db.WithContext(ctx).Model(&rbac.SysUser{}).
		Where("id = ?", userID).
		Update("last_login_at", gorm.Expr("NOW()")).Error
}
