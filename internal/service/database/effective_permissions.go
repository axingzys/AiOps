package database

import (
	"context"
	"slices"

	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
)

// DescribeEffectivePermissions reuses the database permission preview's target
// resolver and effective mask. It reads local catalogue and grant records only.
func (s *Service) DescribeEffectivePermissions(ctx context.Context, userID uint, admin bool, roleNames map[uint]string, instanceIDs []uint) (string, []rbacbiz.PermissionOverviewRow, error) {
	rows := []rbacbiz.PermissionOverviewRow{}
	mode, err := s.databasePermissionMode(ctx)
	if err != nil || userID == 0 || len(instanceIDs) == 0 {
		return mode, rows, err
	}
	hasRules, err := s.permissionRepo.HasAnyRules(ctx)
	if err != nil {
		return mode, nil, err
	}
	policy, err := s.useCase.GetWritePolicy(ctx)
	if err != nil {
		return mode, nil, err
	}
	actions, instanceActions, err := s.effectiveDatabaseActions(ctx, userID, policy)
	if err != nil || len(actions) == 0 && len(instanceActions) == 0 {
		return mode, rows, err
	}
	scope := &databasePermissionScope{userID: userID, admin: admin, permissionMode: mode, enforced: dbbiz.DatabasePermissionsEnforced(mode, hasRules)}
	repo, _ := s.permissionRepo.(dbbiz.DatabaseScopePermissionRepo)
	for _, id := range instanceIDs {
		var grants []*dbbiz.DatabaseInstancePermission
		if !admin && (scope.enforced || mode == dbbiz.DatabasePermissionModeOpenCompat) && repo != nil {
			grants, err = repo.GetUserDatabaseGrants(ctx, userID, id)
			if err != nil {
				return mode, nil, err
			}
		}
		instance, targets, err := s.useCase.GetPermissionPreviewTargets(ctx, id)
		if err != nil {
			if ctx.Err() != nil {
				return mode, nil, ctx.Err()
			}
			// An inconsistent catalogue must not prevent inspecting other grants.
			// Do not display unverified actions for the affected instance.
			if record, lookupErr := s.useCase.GetInstance(ctx, id); lookupErr == nil && (admin || !scope.enforced || len(grants) > 0) {
				rows = append(rows, rbacbiz.PermissionOverviewRow{
					Resource: record.Name, Scope: "库权限暂不可核对",
					Actions: []string{}, Sources: []string{},
				})
			}
			continue
		}
		resourceName := instance.Name
		if instance.Status != "" && instance.Status != dbbiz.DatabaseInstanceStatusEnabled {
			resourceName = instance.Name + "（已停用）"
		}
		targetActions := actions
		if instance.DBType != dbbiz.DBTypePostgreSQL {
			targetActions = append(slices.Clone(actions), instanceActions...)
		} else if len(instanceActions) > 0 {
			// Strict mode requires an explicit all-databases grant for PostgreSQL
			// topology, backup, and restore. Do not count a selected catalogue grant.
			wholeGrants := grants
			if mode == dbbiz.DatabasePermissionModeWhitelist {
				wholeGrants = slices.DeleteFunc(slices.Clone(grants), func(grant *dbbiz.DatabaseInstancePermission) bool {
					return grant.DatabaseScope != "all"
				})
			}
			row := describeDatabasePermissionRow(resourceName, dbbiz.DatabaseTarget{InstanceID: id}, scope, instanceActions, wholeGrants, roleNames)
			if len(row.Actions) > 0 {
				rows = append(rows, row)
			}
		}
		for _, target := range targets {
			row := describeDatabasePermissionRow(resourceName, target, scope, targetActions, grants, roleNames)
			if len(row.Actions) > 0 {
				rows = append(rows, row)
			}
		}
	}
	return mode, rows, nil
}

func (s *Service) effectiveDatabaseActions(ctx context.Context, userID uint, policy *dbbiz.DatabaseWritePolicy) ([]databasePermissionPreviewAction, []databasePermissionPreviewAction, error) {
	allActions, err := s.databasePermissionPreviewActions(ctx, userID, policy)
	if err != nil {
		return nil, nil, err
	}
	const pgWholeInstanceMask = dbbiz.DatabasePermissionTopology | dbbiz.DatabasePermissionBackup | dbbiz.DatabasePermissionRestore
	targetActions := make([]databasePermissionPreviewAction, 0, len(allActions))
	instanceActions := make([]databasePermissionPreviewAction, 0, 5)
	for _, action := range allActions {
		if action.mask&pgWholeInstanceMask != 0 {
			instanceActions = append(instanceActions, action)
		} else {
			targetActions = append(targetActions, action)
		}
	}
	return targetActions, instanceActions, nil
}

func describeDatabasePermissionRow(instance string, target dbbiz.DatabaseTarget, scope *databasePermissionScope, actions []databasePermissionPreviewAction, grants []*dbbiz.DatabaseInstancePermission, roleNames map[uint]string) rbacbiz.PermissionOverviewRow {
	var explicit uint
	match := make([]*dbbiz.DatabaseInstancePermission, 0, len(grants))
	for _, grant := range grants {
		if target.DatabaseName == "" || dbbiz.DatabaseGrantAllows(grant, target.DatabaseName, target.InitialDatabase) {
			explicit |= grant.Permissions
			match = append(match, grant)
		}
	}
	mask := databaseTargetPermissionMask(scope, target, explicit)
	if target.DatabaseName == "" && scope.permissionMode == dbbiz.DatabasePermissionModeAutoCompat && !scope.enforced {
		mask |= dbbiz.DatabasePermissionDDL
	}
	row := rbacbiz.PermissionOverviewRow{
		Resource: instance, Scope: target.DatabaseName,
		Actions: []string{}, Sources: []string{},
	}
	if row.Scope == "" {
		row.Scope = "实例"
	}
	var displayed uint
	for _, action := range actions {
		if mask&action.mask != 0 {
			row.Actions = append(row.Actions, action.name)
			displayed |= action.mask
		}
	}
	if displayed == 0 {
		return row
	}
	compatible := (scope.permissionMode == dbbiz.DatabasePermissionModeOpenCompat && displayed&dbbiz.DatabasePermissionCompatibility != 0) ||
		(scope.permissionMode == dbbiz.DatabasePermissionModeAutoCompat && !scope.enforced)
	if scope.admin {
		row.Sources = append(row.Sources, "平台管理员")
	} else if compatible {
		row.Sources = append(row.Sources, "数据库兼容策略")
		if scope.permissionMode == dbbiz.DatabasePermissionModeOpenCompat {
			displayed &= dbbiz.DatabasePermissionElevated
		} else {
			displayed = 0
		}
	}
	for _, grant := range match {
		if role := roleNames[grant.RoleID]; displayed&grant.Permissions != 0 && role != "" {
			row.Sources = append(row.Sources, role)
		}
	}
	slices.Sort(row.Sources)
	row.Sources = slices.Compact(row.Sources)
	return row
}
