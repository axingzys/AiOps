package database

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"
	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	"github.com/ydcloud-dy/opshub/pkg/response"
)

type databasePermissionPreviewRow struct {
	DatabaseName        string   `json:"databaseName"`
	CurrentOperations   []string `json:"currentOperations"`
	WhitelistOperations []string `json:"whitelistOperations"`
	AddedOperations     []string `json:"addedOperations"`
	RemovedOperations   []string `json:"removedOperations"`
}

func (s *Service) WithPermissionPreviewUserChecker(checker func(context.Context, uint) (bool, error)) *Service {
	s.permissionPreviewUserChecker = checker
	return s
}

func (s *Service) GetPermissionPreview(c *gin.Context) {
	var req struct {
		UserID     uint `form:"userId" binding:"required"`
		InstanceID uint `form:"instanceId" binding:"required"`
	}
	if err := c.ShouldBindQuery(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "请选择要预演的账号和数据库实例")
		return
	}
	if s.permissionPreviewUserChecker == nil || s.permissionRepo == nil || s.menuPermissionChecker == nil {
		response.ErrorCode(c, http.StatusInternalServerError, "数据库权限预演未初始化")
		return
	}
	ctx := c.Request.Context()
	active, err := s.permissionPreviewUserChecker(ctx, req.UserID)
	if err != nil {
		writeDatabaseError(c, "账号检查失败: ", err)
		return
	}
	if !active {
		response.ErrorCode(c, http.StatusBadRequest, "请选择启用的账号")
		return
	}
	mode, err := s.databasePermissionMode(ctx)
	if err != nil {
		writeDatabaseError(c, "读取权限模式失败: ", err)
		return
	}
	hasRules, err := s.permissionRepo.HasAnyRules(ctx)
	if err != nil {
		writeDatabaseError(c, "读取权限规则失败: ", err)
		return
	}
	admin, err := s.permissionRepo.IsAdmin(ctx, req.UserID)
	if err != nil {
		writeDatabaseError(c, "读取账号角色失败: ", err)
		return
	}
	policy, err := s.useCase.GetWritePolicy(ctx)
	if err != nil {
		writeDatabaseError(c, "读取数据库写开关失败: ", err)
		return
	}
	instance, targets, err := s.useCase.GetPermissionPreviewTargets(ctx, req.InstanceID)
	if err != nil {
		writeDatabaseError(c, "读取数据库目录失败: ", err)
		return
	}
	current := &databasePermissionScope{userID: req.UserID, permissionMode: mode, enforced: dbbiz.DatabasePermissionsEnforced(mode, hasRules), admin: admin}
	whitelist := &databasePermissionScope{userID: req.UserID, permissionMode: dbbiz.DatabasePermissionModeWhitelist, enforced: true, admin: admin}
	actions, err := s.databasePermissionPreviewActions(ctx, req.UserID, policy)
	if err != nil {
		writeDatabaseError(c, "读取功能权限失败: ", err)
		return
	}
	var grants []*dbbiz.DatabaseInstancePermission
	var instanceMask uint
	if !admin {
		if repo, ok := s.permissionRepo.(dbbiz.DatabaseScopePermissionRepo); ok && instance.DBType == dbbiz.DBTypePostgreSQL {
			grants, err = repo.GetUserDatabaseGrants(ctx, req.UserID, req.InstanceID)
		} else {
			instanceMask, err = s.permissionRepo.GetUserInstancePermissions(ctx, req.UserID, req.InstanceID)
		}
		if err != nil {
			writeDatabaseError(c, "读取数据库授权规则失败: ", err)
			return
		}
	}
	const pgWholeInstanceMask = dbbiz.DatabasePermissionTopology | dbbiz.DatabasePermissionBackup | dbbiz.DatabasePermissionRestore
	var wholeExplicit uint
	if instance.DBType == dbbiz.DBTypePostgreSQL {
		for _, grant := range grants {
			if grant != nil && grant.DatabaseScope == "all" {
				wholeExplicit |= grant.Permissions
			}
		}
	}
	rows := make([]databasePermissionPreviewRow, 0, len(targets))
	for _, target := range targets {
		explicit := databaseTargetGrantMask(grants, target)
		if target.DatabaseName == target.InitialDatabase {
			explicit |= instanceMask
		}
		before := databaseTargetPermissionMask(current, target, explicit)
		whitelistExplicit := explicit
		if instance.DBType == dbbiz.DBTypePostgreSQL && !admin {
			whitelistExplicit = (explicit &^ pgWholeInstanceMask) | (wholeExplicit & pgWholeInstanceMask)
		}
		after := databaseTargetPermissionMask(whitelist, target, whitelistExplicit)
		// Non-PostgreSQL legacy compatibility only had the global DDL and
		// menu gates. Preserve and show that behavior until strict cutover.
		if target.DatabaseName == "" && mode == dbbiz.DatabasePermissionModeAutoCompat && !current.enforced {
			before |= dbbiz.DatabasePermissionDDL
		}
		rows = append(rows, previewPermissionDifference(target.DatabaseName, actions, before, after))
	}
	response.Success(c, gin.H{
		"currentMode":         mode,
		"candidateMode":       dbbiz.DatabasePermissionModeWhitelist,
		"instanceId":          req.InstanceID,
		"instanceName":        instance.Name,
		"instanceStatus":      instance.Status,
		"engine":              instance.DBType,
		"userId":              req.UserID,
		"admin":               admin,
		"writeEnabled":        policy.WriteEnabled,
		"writeExplainEnabled": policy.WriteExplainEnabled,
		"ddlEnabled":          policy.DDLEnabled,
		"rows":                rows,
	})
}

type databasePermissionPreviewAction struct {
	name string
	mask uint
}

func (s *Service) databasePermissionPreviewActions(ctx context.Context, user uint, policy *dbbiz.DatabaseWritePolicy) ([]databasePermissionPreviewAction, error) {
	actions := []struct {
		databasePermissionPreviewAction
		menu    string
		enabled bool
	}{
		{databasePermissionPreviewAction{"查看实例及库", dbbiz.DatabasePermissionView}, "database:instance:view", true},
		{databasePermissionPreviewAction{"查看元数据", dbbiz.DatabasePermissionView}, "database:metadata:view", true},
		{databasePermissionPreviewAction{"查看操作审计", dbbiz.DatabasePermissionView}, menuDatabaseAuditView, true},
		{databasePermissionPreviewAction{"导出操作审计", dbbiz.DatabasePermissionView}, "database:audit:export", true},
		{databasePermissionPreviewAction{"同步元数据", dbbiz.DatabasePermissionManage}, "database:metadata:sync", true},
		{databasePermissionPreviewAction{"测试连接", dbbiz.DatabasePermissionManage}, "database:connection:test", true},
		{databasePermissionPreviewAction{"更新实例配置", dbbiz.DatabasePermissionManage}, menuDatabaseInstanceUpdate, true},
		{databasePermissionPreviewAction{"启停实例状态", dbbiz.DatabasePermissionManage}, "database:instance:status", true},
		{databasePermissionPreviewAction{"删除实例", dbbiz.DatabasePermissionManage}, "database:instance:delete", true},
		{databasePermissionPreviewAction{"清理副本操作记录", dbbiz.DatabasePermissionManage}, "database:replica:delete-record", true},
		{databasePermissionPreviewAction{"查询 SQL", dbbiz.DatabasePermissionQuery}, "database:query:execute", true},
		{databasePermissionPreviewAction{"执行查询计划", dbbiz.DatabasePermissionQuery}, "database:query:explain", true},
		{databasePermissionPreviewAction{"查看个人查询历史", dbbiz.DatabasePermissionQuery}, "database:query:history:view", true},
		{databasePermissionPreviewAction{"不限行数查询", dbbiz.DatabasePermissionQueryUnlimited}, "database:query:execute", true},
		{databasePermissionPreviewAction{"导出查询", dbbiz.DatabasePermissionExport}, "database:query:export", true},
		{databasePermissionPreviewAction{"导出元数据", dbbiz.DatabasePermissionExport}, "database:metadata:export", true},
		{databasePermissionPreviewAction{"写入 SQL", dbbiz.DatabasePermissionWrite}, "database:query:write", policy.WriteEnabled},
		{databasePermissionPreviewAction{"写入执行计划", dbbiz.DatabasePermissionWriteExplain}, "database:query:write-explain", policy.WriteExplainEnabled},
		{databasePermissionPreviewAction{"执行 DDL", dbbiz.DatabasePermissionDDL}, "database:query:ddl", policy.DDLEnabled},
		{databasePermissionPreviewAction{"数据库备份", dbbiz.DatabasePermissionBackup}, menuDatabaseBackupView, true},
		{databasePermissionPreviewAction{"数据库恢复", dbbiz.DatabasePermissionRestore}, menuDatabaseRestoreView, true},
		{databasePermissionPreviewAction{"查看诊断指标", dbbiz.DatabasePermissionDiagnosis}, "database:diagnosis:view", true},
		{databasePermissionPreviewAction{"查看容量趋势", dbbiz.DatabasePermissionDiagnosis}, menuDatabaseCapacityView, true},
		{databasePermissionPreviewAction{"采集容量快照", dbbiz.DatabasePermissionDiagnosis}, "database:capacity:collect", true},
		{databasePermissionPreviewAction{"查看巡检", dbbiz.DatabasePermissionDiagnosis}, menuDatabaseInspectionView, true},
		{databasePermissionPreviewAction{"查看拓扑", dbbiz.DatabasePermissionTopology}, menuDatabaseTopologyView, true},
		{databasePermissionPreviewAction{"查看副本状态", dbbiz.DatabasePermissionTopology}, "database:replica:view", true},
		{databasePermissionPreviewAction{"检查副本状态", dbbiz.DatabasePermissionTopology}, "database:replica:check", true},
	}
	result := make([]databasePermissionPreviewAction, 0, len(actions))
	for _, action := range actions {
		if !action.enabled {
			continue
		}
		allowed, err := s.menuPermissionChecker(ctx, user, action.menu)
		if err != nil {
			return nil, err
		}
		if allowed {
			result = append(result, action.databasePermissionPreviewAction)
		}
	}
	return result, nil
}

func previewPermissionDifference(name string, actions []databasePermissionPreviewAction, current, whitelist uint) databasePermissionPreviewRow {
	row := databasePermissionPreviewRow{DatabaseName: name, CurrentOperations: []string{}, WhitelistOperations: []string{}, AddedOperations: []string{}, RemovedOperations: []string{}}
	for _, action := range actions {
		before, after := current&action.mask != 0, whitelist&action.mask != 0
		if before {
			row.CurrentOperations = append(row.CurrentOperations, action.name)
		}
		if after {
			row.WhitelistOperations = append(row.WhitelistOperations, action.name)
		}
		if before && !after {
			row.RemovedOperations = append(row.RemovedOperations, action.name)
		}
		if after && !before {
			row.AddedOperations = append(row.AddedOperations, action.name)
		}
	}
	return row
}
