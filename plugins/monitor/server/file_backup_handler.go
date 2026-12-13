package server

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	rbacdata "github.com/ydcloud-dy/opshub/internal/data/rbac"
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"github.com/ydcloud-dy/opshub/plugins/monitor/service"
	"gorm.io/gorm"
)

type FileBackupHandler struct {
	fileBackupService   *service.FileBackupService
	assetPermissionRepo rbacbiz.AssetPermissionRepo
	isAdmin             func(context.Context, uint) (bool, error)
}

func NewFileBackupHandler(db *gorm.DB) *FileBackupHandler {
	roleRepo := rbacdata.NewRoleRepo(db)
	return &FileBackupHandler{
		fileBackupService:   service.NewFileBackupService(db),
		assetPermissionRepo: rbacdata.NewAssetPermissionRepo(db),
		isAdmin: func(ctx context.Context, userID uint) (bool, error) {
			roles, err := roleRepo.GetByUserID(ctx, userID)
			if err != nil {
				return false, err
			}
			return rbacbiz.HasPlatformAction(roles, rbacbiz.ActionPlatformAdminister), nil
		},
	}
}

func (h *FileBackupHandler) checkAdmin(c *gin.Context) (admin, ok bool) {
	if h.isAdmin == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": http.StatusInternalServerError, "message": "管理员权限检查未初始化"})
		return false, false
	}
	admin, err := h.isAdmin(c.Request.Context(), rbacservice.GetUserID(c))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": http.StatusInternalServerError, "message": "管理员权限检查失败"})
		return false, false
	}
	return admin, true
}

func (h *FileBackupHandler) requireAdmin(c *gin.Context) bool {
	admin, ok := h.checkAdmin(c)
	if ok && !admin {
		c.JSON(http.StatusForbidden, gin.H{"code": http.StatusForbidden, "message": "此操作仅限管理员"})
	}
	return ok && admin
}

func (h *FileBackupHandler) readScope(c *gin.Context) (service.FileBackupReadScope, bool) {
	admin, ok := h.checkAdmin(c)
	if !ok || admin {
		return service.FileBackupReadScope{Admin: admin}, ok
	}
	if h.assetPermissionRepo == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": http.StatusInternalServerError, "message": "资产权限检查未初始化"})
		return service.FileBackupReadScope{}, false
	}
	ids, err := h.assetPermissionRepo.GetUserAccessibleHostIDsWithPermission(
		c.Request.Context(), rbacservice.GetUserID(c), rbacbiz.PermissionFile,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": http.StatusInternalServerError, "message": "资产权限检查失败"})
		return service.FileBackupReadScope{}, false
	}
	return service.FileBackupReadScope{HostIDs: ids}, true
}

func (h *FileBackupHandler) ensurePolicyHostPermission(c *gin.Context, policy *model.FileBackupPolicy, operation uint) bool {
	if policy == nil || strings.TrimSpace(policy.SourceType) != model.FileBackupSourceSSHHost {
		return h.requireAdmin(c)
	}
	if policy.SourceConfig.AssetHostID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"code": http.StatusBadRequest, "message": "SSH 远端源必须选择已授权的资产主机"})
		return false
	}
	if h.assetPermissionRepo == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": http.StatusInternalServerError, "message": "资产权限检查未初始化"})
		return false
	}
	allowed, err := h.assetPermissionRepo.CheckHostOperationPermission(
		c.Request.Context(),
		rbacservice.GetUserID(c),
		policy.SourceConfig.AssetHostID,
		operation,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": http.StatusInternalServerError, "message": "资产权限检查失败"})
		return false
	}
	if !allowed {
		c.JSON(http.StatusForbidden, gin.H{"code": http.StatusForbidden, "message": "权限不足：无权读取该主机文件"})
		return false
	}
	return true
}

func (h *FileBackupHandler) ListPolicies(c *gin.Context) {
	scope, ok := h.readScope(c)
	if !ok {
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "20"))
	data, err := h.fileBackupService.ListPolicies(
		c.Request.Context(),
		c.Query("keyword"),
		c.Query("status"),
		c.Query("mode"),
		c.Query("sourceType"),
		page,
		pageSize,
		scope,
	)
	if err != nil {
		c.JSON(500, gin.H{"code": 500, "message": "获取文件备份策略失败", "error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"code": 0, "message": "success", "data": data})
}

func (h *FileBackupHandler) GetPolicy(c *gin.Context) {
	policyID, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	data, err := h.fileBackupService.GetPolicy(c.Request.Context(), policyID)
	if err != nil {
		c.JSON(404, gin.H{"code": 404, "message": "文件备份策略不存在", "error": err.Error()})
		return
	}
	if !h.ensurePolicyHostPermission(c, data, rbacbiz.PermissionFile) {
		return
	}
	admin, ok := h.checkAdmin(c)
	if !ok {
		return
	}
	scope := service.FileBackupReadScope{Admin: admin}
	scope.RedactPolicy(data)
	c.JSON(200, gin.H{"code": 0, "message": "success", "data": data})
}

func (h *FileBackupHandler) CreatePolicy(c *gin.Context) {
	var req model.FileBackupPolicy
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(400, gin.H{"code": 400, "message": "请求参数错误", "error": err.Error()})
		return
	}
	if !h.ensurePolicyHostPermission(c, &req, rbacbiz.PermissionFile) {
		return
	}
	req.CreatedBy = rbacservice.GetUserID(c)
	admin, ok := h.checkAdmin(c)
	if !ok {
		return
	}
	if err := h.fileBackupService.CreatePolicy(c.Request.Context(), &req); err != nil {
		c.JSON(500, gin.H{"code": 500, "message": "创建文件备份策略失败", "error": err.Error()})
		return
	}
	scope := service.FileBackupReadScope{Admin: admin}
	scope.RedactPolicy(&req)
	c.JSON(200, gin.H{"code": 0, "message": "创建成功", "data": req})
}

func (h *FileBackupHandler) UpdatePolicy(c *gin.Context) {
	policyID, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	current, err := h.fileBackupService.GetPolicy(c.Request.Context(), policyID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"code": http.StatusNotFound, "message": "文件备份策略不存在"})
		return
	}
	if !h.ensurePolicyHostPermission(c, current, rbacbiz.PermissionFile) {
		return
	}
	var req model.FileBackupPolicy
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(400, gin.H{"code": 400, "message": "请求参数错误", "error": err.Error()})
		return
	}
	if !h.ensurePolicyHostPermission(c, &req, rbacbiz.PermissionFile) {
		return
	}
	req.CreatedBy = rbacservice.GetUserID(c)
	admin, ok := h.checkAdmin(c)
	if !ok {
		return
	}
	data, err := h.fileBackupService.UpdatePolicy(c.Request.Context(), current, &req)
	if err != nil {
		if errors.Is(err, service.ErrFileBackupPolicyChanged) {
			c.JSON(http.StatusConflict, gin.H{"code": http.StatusConflict, "message": err.Error()})
			return
		}
		c.JSON(500, gin.H{"code": 500, "message": "更新文件备份策略失败", "error": err.Error()})
		return
	}
	scope := service.FileBackupReadScope{Admin: admin}
	scope.RedactPolicy(data)
	c.JSON(200, gin.H{"code": 0, "message": "更新成功", "data": data})
}

func (h *FileBackupHandler) DeletePolicy(c *gin.Context) {
	policyID, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	policy, err := h.fileBackupService.GetPolicy(c.Request.Context(), policyID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"code": http.StatusNotFound, "message": "文件备份策略不存在"})
		return
	}
	if !h.ensurePolicyHostPermission(c, policy, rbacbiz.PermissionFile) {
		return
	}
	if err := h.fileBackupService.DeletePolicy(c.Request.Context(), policy); err != nil {
		if errors.Is(err, service.ErrFileBackupPolicyChanged) {
			c.JSON(http.StatusConflict, gin.H{"code": http.StatusConflict, "message": err.Error()})
			return
		}
		c.JSON(500, gin.H{"code": 500, "message": "删除文件备份策略失败", "error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"code": 0, "message": "删除成功"})
}

func (h *FileBackupHandler) RunPolicy(c *gin.Context) {
	policyID, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	policy, err := h.fileBackupService.GetPolicy(c.Request.Context(), policyID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"code": http.StatusNotFound, "message": "文件备份策略不存在"})
		return
	}
	if !h.ensurePolicyHostPermission(c, policy, rbacbiz.PermissionFile) {
		return
	}
	data, err := h.fileBackupService.RunPolicySnapshot(c.Request.Context(), policy, model.FileBackupTriggerManual)
	if err != nil {
		if errors.Is(err, service.ErrFileBackupPolicyChanged) {
			c.JSON(http.StatusConflict, gin.H{"code": http.StatusConflict, "message": err.Error()})
			return
		}
		c.JSON(500, gin.H{"code": 500, "message": "执行文件备份失败", "data": data, "error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"code": 0, "message": "执行成功", "data": data})
}

func (h *FileBackupHandler) TestPolicySource(c *gin.Context) {
	var req model.FileBackupPolicy
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(400, gin.H{"code": 400, "message": "请求参数错误", "error": err.Error()})
		return
	}
	if !h.ensurePolicyHostPermission(c, &req, rbacbiz.PermissionFile) {
		return
	}
	data, err := h.fileBackupService.TestPolicySource(c.Request.Context(), &req)
	if err != nil {
		c.JSON(500, gin.H{"code": 500, "message": "源路径检查失败", "data": data, "error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"code": 0, "message": "源路径检查通过", "data": data})
}

func (h *FileBackupHandler) ListSSHHosts(c *gin.Context) {
	if h.assetPermissionRepo == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": http.StatusInternalServerError, "message": "资产权限检查未初始化"})
		return
	}
	allowedHostIDs, err := h.assetPermissionRepo.GetUserAccessibleHostIDsWithPermission(
		c.Request.Context(),
		rbacservice.GetUserID(c),
		rbacbiz.PermissionFile,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": http.StatusInternalServerError, "message": "资产权限检查失败"})
		return
	}
	data, err := h.fileBackupService.ListSSHHosts(c.Request.Context(), allowedHostIDs)
	if err != nil {
		c.JSON(500, gin.H{"code": 500, "message": "获取 SSH 主机列表失败", "error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"code": 0, "message": "success", "data": data})
}

func (h *FileBackupHandler) TestPolicyDestination(c *gin.Context) {
	if !h.requireAdmin(c) {
		return
	}
	var req model.FileBackupPolicy
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(400, gin.H{"code": 400, "message": "请求参数错误", "error": err.Error()})
		return
	}
	data, err := h.fileBackupService.TestPolicyDestination(c.Request.Context(), &req)
	if err != nil {
		c.JSON(500, gin.H{"code": 500, "message": "目标路径检查失败", "data": data, "error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"code": 0, "message": "目标路径检查通过", "data": data})
}

func (h *FileBackupHandler) ListRuns(c *gin.Context) {
	scope, ok := h.readScope(c)
	if !ok {
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "20"))
	policyID := parseOptionalUintQuery(c, "policyId")
	data, err := h.fileBackupService.ListRuns(c.Request.Context(), policyID, c.Query("status"), page, pageSize, scope)
	if err != nil {
		c.JSON(500, gin.H{"code": 500, "message": "获取文件备份执行记录失败", "error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"code": 0, "message": "success", "data": data})
}

func (h *FileBackupHandler) DownloadRunArtifact(c *gin.Context) {
	if !h.requireAdmin(c) {
		return
	}
	runID, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	path, name, err := h.fileBackupService.GetRunArtifact(c.Request.Context(), runID)
	if err != nil {
		c.JSON(404, gin.H{"code": 404, "message": "备份产物不可下载", "error": err.Error()})
		return
	}
	c.FileAttachment(path, name)
}

func (h *FileBackupHandler) ListAlertStates(c *gin.Context) {
	scope, ok := h.readScope(c)
	if !ok {
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "20"))
	policyID := parseOptionalUintQuery(c, "policyId")
	data, err := h.fileBackupService.ListAlertStates(c.Request.Context(), policyID, c.Query("status"), page, pageSize, scope)
	if err != nil {
		c.JSON(500, gin.H{"code": 500, "message": "获取文件备份告警状态失败", "error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"code": 0, "message": "success", "data": data})
}

func (h *FileBackupHandler) GetSummary(c *gin.Context) {
	scope, ok := h.readScope(c)
	if !ok {
		return
	}
	data, err := h.fileBackupService.GetSummary(c.Request.Context(), scope)
	if err != nil {
		c.JSON(500, gin.H{"code": 500, "message": "获取文件备份摘要失败", "error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"code": 0, "message": "success", "data": data})
}

func parseOptionalUintQuery(c *gin.Context, key string) uint {
	raw := c.Query(key)
	if raw == "" {
		return 0
	}
	value, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return 0
	}
	return uint(value)
}
