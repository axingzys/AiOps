package database

import (
	"context"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/response"
)

// Re-evaluate current permissions when a queued task begins, including the menu
// permission. Enqueue authorization is not a permanent grant to a worker.
func (s *Service) AuthorizeMetadataTask(ctx context.Context, user uint, target dbbiz.DatabaseTarget) error {
	if s.menuPermissionChecker != nil {
		ok, err := s.menuPermissionChecker(ctx, user, "database:metadata:sync")
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("同步权限已撤销")
		}
	}
	if s.permissionRepo == nil {
		return nil
	}
	admin, err := s.permissionRepo.IsAdmin(ctx, user)
	if err != nil {
		return err
	}
	if admin {
		return nil
	}
	mode, err := s.databasePermissionMode(ctx)
	if err != nil {
		return err
	}
	if mode == dbbiz.DatabasePermissionModeOpenCompat {
		return nil
	}
	rules, err := s.permissionRepo.HasAnyRules(ctx)
	if err != nil {
		return err
	}
	scope := &databasePermissionScope{userID: user, permissionMode: mode, enforced: dbbiz.DatabasePermissionsEnforced(mode, rules)}
	if _, ok := s.permissionRepo.(dbbiz.DatabaseScopePermissionRepo); !ok && scope.enforced {
		return fmt.Errorf("数据库范围权限不可用")
	}
	permissions, err := s.databaseTargetPermissionsForScope(ctx, scope, target)
	if err != nil {
		return err
	}
	if permissions&dbbiz.DatabasePermissionManage == 0 {
		return fmt.Errorf("无权同步该数据库")
	}
	return nil
}
func (s *Service) EnqueueMetadata(c *gin.Context) {
	id, ok := parseUintParam(c, "id", "实例ID")
	if !ok {
		return
	}
	var req struct {
		DatabaseNames []string `json:"databaseNames" binding:"required,min=1,max=500,dive,required,max=150"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "请选择要同步的数据库")
		return
	}
	for _, name := range req.DatabaseNames {
		if !s.ensureDatabasePermission(c, id, name, dbbiz.DatabasePermissionManage) {
			return
		}
	}
	batch, err := s.useCase.EnqueueMetadata(c.Request.Context(), id, req.DatabaseNames, rbacservice.GetUserID(c))
	if err != nil {
		writeDatabaseError(c, "提交同步失败: ", err)
		return
	}
	response.Success(c, gin.H{"batchId": batch})
}
func (s *Service) ListMetadataTasks(c *gin.Context) {
	id, ok := parseUintParam(c, "id", "实例ID")
	if !ok || !s.ensureInstancePermission(c, id, dbbiz.DatabasePermissionView) {
		return
	}
	tasks, err := s.useCase.ListMetadataTasks(c.Request.Context(), id, c.Query("batchId"))
	if err != nil {
		writeDatabaseError(c, "读取同步任务失败: ", err)
		return
	}
	result := make([]*dbbiz.DatabaseMetadataTask, 0, len(tasks))
	for _, task := range tasks {
		target, err := s.useCase.ResolveDatabaseTarget(c.Request.Context(), id, task.DatabaseName)
		if err != nil {
			writeDatabaseError(c, "解析数据库失败: ", err)
			return
		}
		permissions, err := s.databaseTargetPermissions(c, target, dbbiz.DatabasePermissionView)
		if err != nil {
			writeDatabaseError(c, "权限检查失败: ", err)
			return
		}
		if permissions&dbbiz.DatabasePermissionView != 0 {
			result = append(result, task)
		}
	}
	response.Success(c, result)
}
func (s *Service) RetryMetadataTasks(c *gin.Context) {
	id, ok := parseUintParam(c, "id", "实例ID")
	if !ok {
		return
	}
	var req struct {
		BatchID string `json:"batchId" binding:"required,max=36"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "同步批次参数错误")
		return
	}
	if !s.ensureInstancePermission(c, id, dbbiz.DatabasePermissionManage) {
		return
	}
	tasks, err := s.useCase.ListMetadataTasks(c.Request.Context(), id, req.BatchID)
	if err != nil {
		writeDatabaseError(c, "读取同步任务失败: ", err)
		return
	}
	ids := []uint{}
	for _, task := range tasks {
		if task.Status != "failed" {
			continue
		}
		target, err := s.useCase.ResolveDatabaseTarget(c.Request.Context(), id, task.DatabaseName)
		if err != nil {
			writeDatabaseError(c, "解析数据库失败: ", err)
			return
		}
		permissions, err := s.databaseTargetPermissions(c, target, dbbiz.DatabasePermissionManage)
		if err != nil {
			writeDatabaseError(c, "权限检查失败: ", err)
			return
		}
		if permissions&dbbiz.DatabasePermissionManage != 0 {
			ids = append(ids, task.ID)
		}
	}
	if err := s.useCase.RetryMetadataTasks(c.Request.Context(), id, req.BatchID, ids, rbacservice.GetUserID(c)); err != nil {
		writeDatabaseError(c, "重试失败: ", err)
		return
	}
	response.Success(c, gin.H{"retried": len(ids)})
}
