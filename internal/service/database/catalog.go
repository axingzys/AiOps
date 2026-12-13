package database

import (
	"context"
	"encoding/json"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/response"
)

func defaultDatabaseScope(value string) string {
	if value == "" {
		return "default"
	}
	return value
}
func encodeDatabaseNames(names []string) string { data, _ := json.Marshal(names); return string(data) }

func (s *Service) databaseTargetPermissions(c *gin.Context, target dbbiz.DatabaseTarget, required uint) (uint, error) {
	scope, ok := s.databasePermissionScope(c, required)
	if !ok {
		return 0, nil
	}
	if scope.permissionMode == dbbiz.DatabasePermissionModeOpenCompat && !scope.admin && required&dbbiz.DatabasePermissionElevated == 0 {
		return dbbiz.DatabasePermissionCompatibility, nil
	}
	return s.databaseTargetPermissionsForScope(c.Request.Context(), scope, target)
}

func (s *Service) databaseTargetPermissionsForScope(ctx context.Context, scope *databasePermissionScope, target dbbiz.DatabaseTarget) (uint, error) {
	if s.permissionRepo == nil || scope.admin {
		return dbbiz.DatabasePermissionAll, nil
	}
	if !scope.enforced && scope.permissionMode != dbbiz.DatabasePermissionModeOpenCompat {
		return databaseTargetPermissionMask(scope, target, 0), nil
	}
	permissions, err := s.explicitDatabaseTargetPermissions(ctx, scope.userID, target)
	if err != nil {
		return 0, err
	}
	return databaseTargetPermissionMask(scope, target, permissions), nil
}

func databaseTargetPermissionMask(scope *databasePermissionScope, target dbbiz.DatabaseTarget, explicit uint) uint {
	switch {
	case scope.admin:
		return dbbiz.DatabasePermissionAll
	case scope.permissionMode == dbbiz.DatabasePermissionModeOpenCompat:
		return dbbiz.DatabasePermissionCompatibility | explicit&dbbiz.DatabasePermissionElevated
	case scope.enforced:
		return explicit
	case target.DatabaseName == target.InitialDatabase:
		return dbbiz.DatabasePermissionCompatibility
	default:
		return 0
	}
}

func (s *Service) explicitDatabaseTargetPermissions(ctx context.Context, userID uint, target dbbiz.DatabaseTarget) (uint, error) {
	repo, ok := s.permissionRepo.(dbbiz.DatabaseScopePermissionRepo)
	if !ok || target.DatabaseName == "" {
		if target.DatabaseName == target.InitialDatabase {
			return s.permissionRepo.GetUserInstancePermissions(ctx, userID, target.InstanceID)
		}
		return 0, nil
	}
	grants, err := repo.GetUserDatabaseGrants(ctx, userID, target.InstanceID)
	if err != nil {
		return 0, err
	}
	return databaseTargetGrantMask(grants, target), nil
}

func databaseTargetGrantMask(grants []*dbbiz.DatabaseInstancePermission, target dbbiz.DatabaseTarget) uint {
	var permissions uint
	for _, grant := range grants {
		if dbbiz.DatabaseGrantAllows(grant, target.DatabaseName, target.InitialDatabase) {
			permissions |= grant.Permissions
		}
	}
	return permissions
}

func (s *Service) ensureDatabasePermission(c *gin.Context, instanceID uint, databaseName string, required uint) bool {
	if !s.ensureInstancePermission(c, instanceID, required) {
		return false
	}
	if s.useCase == nil {
		return databaseName == ""
	}
	target, err := s.useCase.ResolveDatabaseTarget(c.Request.Context(), instanceID, databaseName)
	if err != nil {
		writeDatabaseError(c, "数据库目标无效: ", err)
		return false
	}
	if target.DatabaseName != "" {
		permissions, err := s.databaseTargetPermissions(c, target, required)
		if err != nil {
			writeDatabaseError(c, "数据库权限检查失败: ", err)
			return false
		}
		if permissions&required == 0 {
			if !c.Writer.Written() {
				response.ErrorCode(c, http.StatusForbidden, "权限不足：无权操作该数据库")
			}
			return false
		}
	}
	c.Request = c.Request.WithContext(dbbiz.WithDatabaseTarget(c.Request.Context(), target))
	return true
}

func (s *Service) ListDatabases(c *gin.Context)    { s.listDatabases(c, false) }
func (s *Service) RefreshDatabases(c *gin.Context) { s.listDatabases(c, true) }

func (s *Service) PostgreSQLDatabaseInventory(c *gin.Context) {
	id, ok := parseUintParam(c, "id", "实例ID")
	if !ok || !s.ensureInstancePermission(c, id, dbbiz.DatabasePermissionView) {
		return
	}
	ctx := c.Request.Context()
	var sizes bool
	if s.menuPermissionChecker != nil {
		var err error
		sizes, err = s.menuPermissionChecker(ctx, rbacservice.GetUserID(c), menuDatabaseCapacityView)
		if err != nil {
			writeDatabaseError(c, "容量权限检查失败: ", err)
			return
		}
	}
	inventory, initial, err := s.useCase.PostgreSQLDatabaseInventory(ctx, id, sizes, true)
	if err != nil {
		writeDatabaseError(c, "读取数据库清单失败: ", err)
		return
	}
	visible := inventory.Databases[:0]
	for _, row := range inventory.Databases {
		target := dbbiz.DatabaseTarget{InstanceID: id, InitialDatabase: initial, DatabaseName: row.DatabaseName}
		permissions, err := s.databaseTargetPermissions(c, target, dbbiz.DatabasePermissionView)
		if err != nil {
			writeDatabaseError(c, "数据库权限检查失败: ", err)
			return
		}
		if permissions&(dbbiz.DatabasePermissionView|dbbiz.DatabasePermissionQuery|dbbiz.DatabasePermissionWrite) == 0 {
			continue
		}
		if permissions&dbbiz.DatabasePermissionDiagnosis == 0 {
			row.SizeBytes, row.Connections = nil, nil
		}
		visible = append(visible, row)
	}
	inventory.Databases = visible
	response.Success(c, inventory)
}

func (s *Service) listDatabases(c *gin.Context, refresh bool) {
	id, ok := parseUintParam(c, "id", "实例ID")
	if !ok {
		return
	}
	required := dbbiz.DatabasePermissionView
	if refresh {
		required = dbbiz.DatabasePermissionManage
	}
	if !s.ensureInstancePermission(c, id, required) {
		return
	}
	items, err := s.useCase.ListDatabases(c.Request.Context(), id, refresh)
	if err != nil {
		writeDatabaseError(c, "读取数据库目录失败: ", err)
		return
	}
	target, err := s.useCase.ResolveDatabaseTarget(c.Request.Context(), id, "")
	if err != nil {
		writeDatabaseError(c, "读取初始数据库失败: ", err)
		return
	}
	result := make([]*dbbiz.DatabaseCatalog, 0, len(items))
	for _, item := range items {
		target.DatabaseName = item.DatabaseName
		permissions, err := s.databaseTargetPermissions(c, target, dbbiz.DatabasePermissionView)
		if err != nil {
			writeDatabaseError(c, "数据库权限检查失败: ", err)
			return
		}
		if permissions&(dbbiz.DatabasePermissionView|dbbiz.DatabasePermissionQuery|dbbiz.DatabasePermissionWrite) == 0 {
			continue
		}
		item.Permissions = permissions
		result = append(result, item)
	}
	response.Success(c, result)
}

func (s *Service) attachDatabaseAuditAccess(c *gin.Context, scope *databasePermissionScope, required uint) {
	if scope == nil || scope.admin || s.permissionRepo == nil || scope.permissionMode == dbbiz.DatabasePermissionModeOpenCompat {
		return
	}
	c.Request = c.Request.WithContext(dbbiz.WithDatabaseAuditAccess(c.Request.Context(), dbbiz.DatabaseAuditAccess{UserID: scope.userID, Required: required, Compatibility: !scope.enforced, Strict: scope.permissionMode == dbbiz.DatabasePermissionModeWhitelist}))
}

func bindTargetDatabaseName(c *gin.Context) (string, bool) {
	name := c.Query("databaseName")
	if c.Request.Body != nil && c.Request.ContentLength != 0 {
		var req struct {
			DatabaseName string `json:"databaseName" binding:"omitempty,max=150"`
		}
		if err := c.ShouldBindJSON(&req); err != nil && err != io.EOF {
			response.ErrorCode(c, http.StatusBadRequest, "数据库目标参数错误")
			return "", false
		}
		if req.DatabaseName != "" {
			if name != "" && name != req.DatabaseName {
				response.ErrorCode(c, http.StatusBadRequest, "请求中的数据库目标不一致")
				return "", false
			}
			name = req.DatabaseName
		}
	}
	return name, true
}
