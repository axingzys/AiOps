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

package asset

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/xuri/excelize/v2"
	"github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/internal/biz/rbac"
	rbacService "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/response"
)

type HostService struct {
	hostUseCase            *asset.HostUseCase
	credentialUseCase      *asset.CredentialUseCase
	cloudUseCase           *asset.CloudAccountUseCase
	assetPermissionUseCase *rbac.AssetPermissionUseCase
	credentialBindChecker  func(ctx context.Context, userID uint, code string) (bool, error)
	groupPermissionChecker func(context.Context, uint, uint, uint) (bool, error)
}

func NewHostService(hostUseCase *asset.HostUseCase, credentialUseCase *asset.CredentialUseCase, cloudUseCase *asset.CloudAccountUseCase, assetPermissionUseCase *rbac.AssetPermissionUseCase) *HostService {
	return &HostService{
		hostUseCase:            hostUseCase,
		credentialUseCase:      credentialUseCase,
		cloudUseCase:           cloudUseCase,
		assetPermissionUseCase: assetPermissionUseCase,
	}
}

func (s *HostService) SetCredentialBindPermissionChecker(checker func(ctx context.Context, userID uint, code string) (bool, error)) {
	s.credentialBindChecker = checker
}

func (s *HostService) SetGroupPermissionChecker(checker func(context.Context, uint, uint, uint) (bool, error)) {
	s.groupPermissionChecker = checker
}

var errHostOperationDenied = errors.New("权限不足：主机或目标分组未授权")

func (s *HostService) checkGroupEdit(c *gin.Context, groupID uint) error {
	if s.groupPermissionChecker == nil {
		return errors.New("资产分组权限检查未初始化")
	}
	allowed, err := s.groupPermissionChecker(c.Request.Context(), rbacService.GetUserID(c), groupID, rbac.PermissionEdit)
	if err != nil {
		return fmt.Errorf("资产分组权限检查失败: %w", err)
	}
	if !allowed {
		return errHostOperationDenied
	}
	return nil
}

func (s *HostService) checkHostGroupMove(c *gin.Context, hostID, groupID uint) error {
	if s.assetPermissionUseCase != nil {
		allowed, err := s.assetPermissionUseCase.CanMoveHostToGroup(c.Request.Context(), rbacService.GetUserID(c), hostID, groupID)
		if err != nil {
			return fmt.Errorf("主机移组权限检查失败: %w", err)
		}
		if !allowed {
			return errHostOperationDenied
		}
		return nil
	}
	return s.checkGroupEdit(c, groupID)
}

func (s *HostService) ensureCloudAccountPermission(c *gin.Context) bool {
	if s.credentialBindChecker == nil {
		response.ErrorCode(c, http.StatusInternalServerError, "云账号权限检查未初始化")
		return false
	}
	ok, err := s.credentialBindChecker(c.Request.Context(), rbacService.GetUserID(c), "cloud-accounts")
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "云账号权限检查失败")
		return false
	}
	if !ok {
		response.ErrorCode(c, http.StatusForbidden, "权限不足：缺少云账号管理权限")
		return false
	}
	return true
}

func writeHostAuthorizationError(c *gin.Context, err error) {
	if errors.Is(err, errHostOperationDenied) {
		response.ErrorCode(c, http.StatusForbidden, errHostOperationDenied.Error())
		return
	}
	response.ErrorCode(c, http.StatusInternalServerError, "资产权限检查失败")
}

func (s *HostService) ensureBatchHostPermission(c *gin.Context, hostIDs []uint, operation uint) bool {
	if len(hostIDs) == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "请选择目标主机")
		return false
	}
	if s.assetPermissionUseCase == nil {
		response.ErrorCode(c, http.StatusInternalServerError, "资产权限检查未初始化")
		return false
	}
	seen := make(map[uint]struct{}, len(hostIDs))
	for _, id := range hostIDs {
		if id == 0 {
			response.ErrorCode(c, http.StatusBadRequest, "无效的主机ID")
			return false
		}
		if _, checked := seen[id]; checked {
			continue
		}
		seen[id] = struct{}{}
		allowed, err := s.assetPermissionUseCase.CheckHostOperationPermission(c.Request.Context(), rbacService.GetUserID(c), id, operation)
		if err != nil {
			writeHostAuthorizationError(c, err)
			return false
		}
		if !allowed {
			writeHostAuthorizationError(c, errHostOperationDenied)
			return false
		}
	}
	return true
}

func (s *HostService) ensureCredentialBindPermission(c *gin.Context) bool {
	if s.credentialBindChecker == nil {
		response.ErrorCode(c, http.StatusInternalServerError, "凭据绑定权限检查未初始化")
		return false
	}
	ok, err := s.credentialBindChecker(c.Request.Context(), rbacService.GetUserID(c), "credential:bind")
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "凭据绑定权限检查失败")
		return false
	}
	if !ok {
		response.ErrorCode(c, http.StatusForbidden, "权限不足：缺少凭据绑定权限")
		return false
	}
	return true
}

// CreateHost 创建主机
// @Summary 创建主机
// @Description 创建新的主机资源
// @Tags 资产管理-主机
// @Accept json
// @Produce json
// @Security Bearer
// @Param body body asset.HostRequest true "主机信息"
// @Success 200 {object} response.Response{} "创建成功"
// @Router /api/v1/hosts [post]
func (s *HostService) CreateHost(c *gin.Context) {
	s.createHost(c, 0)
}

func (s *HostService) CreateHostInSite(c *gin.Context) {
	siteID, ok := siteGatewayID(c)
	if ok {
		s.createHost(c, siteID)
	}
}

func (s *HostService) createHost(c *gin.Context, siteID uint) {
	var req asset.HostRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	if siteID != 0 && req.GroupID == 0 {
		req.GroupID = s.hostUseCase.DefaultGroupForSiteGateway(c.Request.Context(), siteID)
	}
	if err := s.checkGroupEdit(c, req.GroupID); err != nil {
		writeHostAuthorizationError(c, err)
		return
	}
	if req.CloudAccountID > 0 && !s.ensureCloudAccountPermission(c) {
		return
	}
	if (req.CredentialID > 0 || req.ManagementCredentialID > 0 || req.DesktopCredentialID > 0 ||
		(req.WinRMCredentialID != nil && *req.WinRMCredentialID > 0)) && !s.ensureCredentialBindPermission(c) {
		return
	}

	host, err := s.hostUseCase.CreateAtSite(c.Request.Context(), &req, siteID)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "创建失败: "+err.Error())
		return
	}
	if siteID != 0 {
		response.Success(c, gin.H{"id": host.ID})
		return
	}

	response.Success(c, host)
}

// UpdateHost 更新主机
// @Summary 更新主机信息
// @Description 更新已有的主机信息
// @Tags 资产管理-主机
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path int true "主机ID"
// @Param body body asset.HostRequest true "主机信息"
// @Success 200 {object} response.Response "更新成功"
// @Router /api/v1/hosts/{id} [put]
func (s *HostService) UpdateHost(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的主机ID")
		return
	}

	var req asset.HostRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}

	req.ID = uint(id)
	bindingChanged, groupChanged, err := s.hostUseCase.AuthorizationChanges(c.Request.Context(), &req)
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "主机不存在")
		return
	}
	if groupChanged {
		if err := s.checkHostGroupMove(c, req.ID, req.GroupID); err != nil {
			writeHostAuthorizationError(c, err)
			return
		}
	}
	if req.CloudAccountID > 0 {
		existing, err := s.hostUseCase.GetByID(c.Request.Context(), req.ID)
		if err == nil && existing.CloudAccountID != req.CloudAccountID && !s.ensureCloudAccountPermission(c) {
			return
		}
	}
	if bindingChanged && !s.ensureCredentialBindPermission(c) {
		return
	}
	if err := s.hostUseCase.Update(c.Request.Context(), &req); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "更新失败: "+err.Error())
		return
	}

	response.SuccessWithMessage(c, "更新成功", nil)
}

// DeleteHost 删除主机
// @Summary 删除主机
// @Description 删除指定的主机资源
// @Tags 资产管理-主机
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path int true "主机ID"
// @Success 200 {object} response.Response "删除成功"
// @Router /api/v1/hosts/{id} [delete]
func (s *HostService) DeleteHost(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的主机ID")
		return
	}

	if err := s.hostUseCase.Delete(c.Request.Context(), uint(id)); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "删除失败: "+err.Error())
		return
	}

	response.SuccessWithMessage(c, "删除成功", nil)
}

// GetHost 获取主机详情
// @Summary 获取主机详情
// @Description 获取单个主机的详细信息
// @Tags 资产管理-主机
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path int true "主机ID"
// @Success 200 {object} response.Response{} "获取成功"
// @Router /api/v1/hosts/{id} [get]
func (s *HostService) GetHost(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的主机ID")
		return
	}

	host, err := s.hostUseCase.GetByID(c.Request.Context(), uint(id))
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "主机不存在")
		return
	}

	response.Success(c, host)
}

func (s *HostService) DetectMachineIdentity(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的主机ID")
		return
	}
	item, err := s.hostUseCase.DetectMachineIdentity(c.Request.Context(), uint(id), rbacService.GetUserID(c))
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "识别失败: "+err.Error())
		return
	}
	response.Success(c, item)
}

func (s *HostService) BatchDetectMachineIdentity(c *gin.Context) {
	var req asset.HostMachineIdentityBatchRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	userID := rbacService.GetUserID(c)
	if userID == 0 || s.assetPermissionUseCase == nil {
		response.ErrorCode(c, http.StatusForbidden, "无法校验主机采集权限")
		return
	}
	accessibleIDs, err := s.assetPermissionUseCase.GetUserAccessibleHostIDsWithPermission(c.Request.Context(), userID, rbac.PermissionCollect)
	if err != nil {
		response.ErrorCode(c, http.StatusForbidden, "无法校验主机采集权限")
		return
	}
	allowed := make(map[uint]struct{}, len(accessibleIDs))
	for _, hostID := range accessibleIDs {
		allowed[hostID] = struct{}{}
	}
	filtered := make([]uint, 0, len(req.HostIDs))
	for _, hostID := range req.HostIDs {
		if _, ok := allowed[hostID]; ok {
			filtered = append(filtered, hostID)
		}
	}
	if len(filtered) == 0 {
		response.ErrorCode(c, http.StatusForbidden, "没有可采集识别的主机")
		return
	}
	req.HostIDs = filtered
	response.Success(c, s.hostUseCase.BatchDetectMachineIdentity(c.Request.Context(), req.HostIDs, userID))
}

func (s *HostService) ListMachineIdentityEvents(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的主机ID")
		return
	}
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	items, err := s.hostUseCase.ListMachineIdentityEvents(c.Request.Context(), uint(id), limit)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取识别记录失败: "+err.Error())
		return
	}
	response.Success(c, gin.H{"list": items})
}

func (s *HostService) SetMachineIdentityLock(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的主机ID")
		return
	}
	var req asset.HostMachineIdentityLockRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	item, err := s.hostUseCase.SetMachineIdentityLock(c.Request.Context(), uint(id), &req, rbacService.GetUserID(c))
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "更新机器形态失败: "+err.Error())
		return
	}
	response.Success(c, item)
}

// GetMetricTrend 获取主机资源趋势
// @Summary 获取主机资源趋势
// @Description 获取主机 CPU、内存、磁盘的 1 小时或 24 小时趋势
// @Tags 资产管理-主机
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path int true "主机ID"
// @Param range query string false "时间范围(1h/24h)" default(1h)
// @Success 200 {object} response.Response{} "获取成功"
// @Router /api/v1/hosts/{id}/trends [get]
func (s *HostService) GetMetricTrend(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的主机ID")
		return
	}

	trend, err := s.hostUseCase.GetMetricTrend(c.Request.Context(), uint(id), c.DefaultQuery("range", "1h"))
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取主机趋势失败: "+err.Error())
		return
	}

	response.Success(c, trend)
}

// ListHosts 主机列表
// @Summary 获取主机列表
// @Description 分页获取主机列表，支持搜索和按分组筛选
// @Tags 资产管理-主机
// @Accept json
// @Produce json
// @Security Bearer
// @Param page query int false "页码" default(1)
// @Param pageSize query int false "每页数量" default(10)
// @Param keyword query string false "搜索关键字"
// @Param groupId query int false "分组ID"
// @Param status query int false "主机状态(1:在线 0:离线 -1:未知)"
// @Param machineType query string false "资源形态(physical:物理机 virtual:虚拟机 unknown:待识别)"
// @Param sourceType query string false "资源来源(self:自建 cloud:云主机)"
// @Param osType query string false "操作系统(linux/windows)"
// @Success 200 {object} response.Response{} "获取成功"
// @Router /api/v1/hosts [get]
func (s *HostService) ListHosts(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "10"))
	keyword := c.Query("keyword")
	machineType := strings.ToLower(strings.TrimSpace(c.Query("machineType")))
	if machineType != "" && !asset.IsValidHostMachineType(machineType) {
		response.ErrorCode(c, http.StatusBadRequest, "无效的资源形态")
		return
	}
	osType := strings.ToLower(strings.TrimSpace(c.Query("osType")))
	if osType != "" && osType != asset.OSTypeLinux && osType != asset.OSTypeWindows {
		response.ErrorCode(c, http.StatusBadRequest, "无效的操作系统")
		return
	}

	sourceType := strings.ToLower(strings.TrimSpace(c.Query("sourceType")))
	if sourceType != "" && !asset.IsValidHostSourceType(sourceType) {
		response.ErrorCode(c, http.StatusBadRequest, "无效的资源来源")
		return
	}

	var groupID uint64
	var groupIDErr error
	if groupIDStr := c.Query("groupId"); groupIDStr != "" {
		groupID, groupIDErr = strconv.ParseUint(groupIDStr, 10, 64)
	}
	if groupIDErr != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的分组ID")
		return
	}
	groupScope := c.Query("groupScope")
	switch {
	case groupScope == "":
	case groupScope == "direct" && groupID > 0:
	case groupScope == "ungrouped" && groupID == 0:
	default:
		response.ErrorCode(c, http.StatusBadRequest, "无效的分组范围")
		return
	}

	// 支持状态筛选
	var status *int
	if statusStr := c.Query("status"); statusStr != "" {
		s, err := strconv.Atoi(statusStr)
		if err == nil {
			status = &s
		}
	}

	var siteGatewayID uint64
	if siteGatewayIDStr := strings.TrimSpace(c.Query("siteGatewayId")); siteGatewayIDStr != "" {
		parsed, err := strconv.ParseUint(siteGatewayIDStr, 10, 64)
		if err != nil {
			response.ErrorCode(c, http.StatusBadRequest, "无效的站点网关ID")
			return
		}
		siteGatewayID = parsed
	}
	siteScope := strings.ToLower(strings.TrimSpace(c.Query("siteScope")))
	if siteScope != "" && siteScope != "direct" {
		response.ErrorCode(c, http.StatusBadRequest, "无效的站点范围")
		return
	}

	hostRole := strings.ToLower(strings.TrimSpace(c.Query("hostRole")))
	if !asset.IsValidHostRole(hostRole) {
		response.ErrorCode(c, http.StatusBadRequest, "无效的主机角色")
		return
	}
	var parentHostID uint64
	if parentHostIDStr := strings.TrimSpace(c.Query("parentHostId")); parentHostIDStr != "" {
		parsed, err := strconv.ParseUint(parentHostIDStr, 10, 64)
		if err != nil {
			response.ErrorCode(c, http.StatusBadRequest, "无效的宿主机ID")
			return
		}
		parentHostID = parsed
	}
	parentScope := strings.ToLower(strings.TrimSpace(c.Query("parentScope")))
	if parentScope != "" && parentScope != "unbound_vm" && parentScope != "standalone_physical" {
		response.ErrorCode(c, http.StatusBadRequest, "无效的拓扑范围")
		return
	}
	tag := strings.TrimSpace(c.Query("tag"))

	accessibleHostIDs, ok := listVisibleHostIDs(c, s.assetPermissionUseCase)
	if !ok {
		return
	}

	query := asset.HostListQuery{
		Page:              page,
		PageSize:          pageSize,
		Keyword:           keyword,
		Ungrouped:         groupScope == "ungrouped",
		AccessibleHostIDs: accessibleHostIDs,
		Status:            status,
		MachineType:       machineType,
		OSType:            osType,
		SourceType:        sourceType,
		SiteGatewayID:     uint(siteGatewayID),
		SiteScope:         siteScope,
		HostRole:          hostRole,
		ParentHostID:      uint(parentHostID),
		ParentScope:       parentScope,
		Tag:               tag,
	}
	hosts, total, facets, err := s.hostUseCase.List(c.Request.Context(), query, uint(groupID), groupScope == "direct")
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "查询失败: "+err.Error())
		return
	}
	hostIDs := make([]uint, 0, len(hosts))
	for _, host := range hosts {
		hostIDs = append(hostIDs, host.ID)
	}
	masks, err := s.assetPermissionUseCase.GetUserHostPermissionMasks(c.Request.Context(), rbacService.GetUserID(c), hostIDs)
	if err != nil {
		writeHostAuthorizationError(c, err)
		return
	}
	type listRow struct {
		*asset.HostInfoVO
		UserPermissions uint `json:"userPermissions"`
	}
	rows := make([]listRow, 0, len(hosts))
	for _, host := range hosts {
		rows = append(rows, listRow{HostInfoVO: host, UserPermissions: masks[host.ID]})
	}

	response.Success(c, gin.H{
		"list":     rows,
		"total":    total,
		"page":     page,
		"pageSize": pageSize,
		"facets":   facets,
	})
}

// CreateCredential 创建凭证
// @Summary 创建凭证
// @Description 创建新的凭证用于主机连接
// @Tags 资产管理-凭证
// @Accept json
// @Produce json
// @Security Bearer
// @Param body body asset.CredentialRequest true "凭证信息"
// @Success 200 {object} response.Response{} "创建成功"
// @Router /api/v1/credentials [post]
func (s *HostService) CreateCredential(c *gin.Context) {
	var req asset.CredentialRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	req.OperatorID = rbacService.GetUserID(c)
	req.OperatorName = rbacService.GetUsername(c)
	req.ClientIP = c.ClientIP()

	credential, err := s.credentialUseCase.Create(c.Request.Context(), &req)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "创建失败: "+err.Error())
		return
	}

	response.Success(c, credential)
}

// UpdateCredential 更新凭证
// @Summary 更新凭证
// @Description 更新已有的凭证信息
// @Tags 资产管理-凭证
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path int true "凭证ID"
// @Param body body asset.CredentialRequest true "凭证信息"
// @Success 200 {object} response.Response "更新成功"
// @Router /api/v1/credentials/{id} [put]
func (s *HostService) UpdateCredential(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的凭证ID")
		return
	}

	var req asset.CredentialRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}

	req.ID = uint(id)
	req.OperatorID = rbacService.GetUserID(c)
	req.OperatorName = rbacService.GetUsername(c)
	req.ClientIP = c.ClientIP()
	if err := s.credentialUseCase.Update(c.Request.Context(), &req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "更新失败: "+err.Error())
		return
	}

	response.SuccessWithMessage(c, "更新成功", nil)
}

// DeleteCredential 删除凭证
// @Summary 删除凭证
// @Description 删除指定的凭证
// @Tags 资产管理-凭证
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path int true "凭证ID"
// @Success 200 {object} response.Response "删除成功"
// @Router /api/v1/credentials/{id} [delete]
func (s *HostService) DeleteCredential(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的凭证ID")
		return
	}

	if err := s.credentialUseCase.Delete(
		c.Request.Context(),
		uint(id),
		rbacService.GetUserID(c),
		rbacService.GetUsername(c),
		c.ClientIP(),
	); err != nil {
		var inUse *asset.CredentialInUseError
		if errors.As(err, &inUse) {
			response.ErrorCode(c, http.StatusConflict, err.Error())
			return
		}
		response.ErrorCode(c, http.StatusInternalServerError, "删除失败: "+err.Error())
		return
	}

	response.SuccessWithMessage(c, "删除成功", nil)
}

// GetCredential 获取凭证详情
// @Summary 获取凭证详情
// @Description 获取单个凭证的脱敏详细信息和资源绑定
// @Tags 资产管理-凭证
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path int true "凭证ID"
// @Success 200 {object} response.Response{} "获取成功"
// @Router /api/v1/credentials/{id} [get]
func (s *HostService) GetCredential(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的凭证ID")
		return
	}

	credential, err := s.credentialUseCase.GetDetail(c.Request.Context(), uint(id))
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "凭证不存在")
		return
	}

	response.Success(c, credential)
}

// ListCredentials 凭证列表
// @Summary 获取凭证列表
// @Description 分页获取凭证列表，支持搜索
// @Tags 资产管理-凭证
// @Accept json
// @Produce json
// @Security Bearer
// @Param page query int false "页码" default(1)
// @Param pageSize query int false "每页数量" default(10)
// @Param keyword query string false "搜索关键字"
// @Success 200 {object} response.Response{} "获取成功"
// @Router /api/v1/credentials [get]
func (s *HostService) ListCredentials(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "10"))
	query := asset.CredentialListQuery{
		Page:         page,
		PageSize:     pageSize,
		Keyword:      c.Query("keyword"),
		Category:     c.Query("category"),
		TargetType:   c.Query("targetType"),
		AuthMethod:   c.Query("authMethod"),
		Status:       c.Query("status"),
		Environment:  c.Query("environment"),
		VerifyStatus: c.Query("verifyStatus"),
	}

	credentials, total, err := s.credentialUseCase.List(c.Request.Context(), query)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "查询失败: "+err.Error())
		return
	}

	response.Success(c, gin.H{
		"list":     credentials,
		"total":    total,
		"page":     page,
		"pageSize": pageSize,
	})
}

// GetCredentialOptions 按目标系统和绑定用途返回兼容凭据，替代无范围的 all 下拉。
func (s *HostService) GetCredentialOptions(c *gin.Context) {
	items, err := s.credentialUseCase.Options(c.Request.Context(), asset.CredentialOptionQuery{
		Keyword:    c.Query("keyword"),
		TargetType: c.Query("targetType"),
		Purpose:    c.Query("purpose"),
		Protocol:   c.Query("protocol"),
	})
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "查询失败: "+err.Error())
		return
	}
	response.Success(c, items)
}

func (s *HostService) GetCredentialBindings(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的凭据ID")
		return
	}
	items, err := s.credentialUseCase.GetBindings(c.Request.Context(), uint(id))
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "凭据不存在")
		return
	}
	response.Success(c, items)
}

func (s *HostService) RotateCredential(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的凭据ID")
		return
	}
	var req asset.CredentialRotateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	req.OperatorID = rbacService.GetUserID(c)
	req.OperatorName = rbacService.GetUsername(c)
	req.ClientIP = c.ClientIP()
	item, err := s.credentialUseCase.Rotate(c.Request.Context(), uint(id), &req)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "轮换失败: "+err.Error())
		return
	}
	response.Success(c, item)
}

// VerifyCredential 验证凭据结构、有效期和本地密文完整性；不会连接目标资源。
func (s *HostService) VerifyCredential(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的凭据ID")
		return
	}
	result, err := s.credentialUseCase.Verify(c.Request.Context(), uint(id), rbacService.GetUserID(c), rbacService.GetUsername(c), c.ClientIP())
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "验证失败: "+err.Error())
		return
	}
	response.Success(c, result)
}

// GetAllCredentials 获取所有凭证（用于下拉选择）
// @Summary 获取所有凭证
// @Description 获取所有凭证列表，用于下拉选择
// @Tags 资产管理-凭证
// @Accept json
// @Produce json
// @Security Bearer
// @Success 200 {object} response.Response "获取成功"
// @Router /api/v1/credentials/all [get]
func (s *HostService) GetAllCredentials(c *gin.Context) {
	credentials, err := s.credentialUseCase.GetAll(c.Request.Context())
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "查询失败: "+err.Error())
		return
	}

	response.Success(c, credentials)
}

// CreateCloudAccount 创建云平台账号
// @Summary 创建云平台账号
// @Description 创建新的云平台账号配置
// @Tags 资产管理-云账号
// @Accept json
// @Produce json
// @Security Bearer
// @Param body body asset.CloudAccountRequest true "云账号信息"
// @Success 200 {object} response.Response "创建成功"
// @Failure 400 {object} response.Response "参数错误"
// @Router /api/v1/cloud-accounts [post]
func (s *HostService) CreateCloudAccount(c *gin.Context) {
	var req asset.CloudAccountRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}

	account, err := s.cloudUseCase.Create(c.Request.Context(), &req)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "创建失败: "+err.Error())
		return
	}

	response.Success(c, account)
}

// UpdateCloudAccount 更新云平台账号
// @Summary 更新云平台账号
// @Description 更新指定的云平台账号配置
// @Tags 资产管理-云账号
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path int true "云账号ID"
// @Param body body asset.CloudAccountRequest true "云账号信息"
// @Success 200 {object} response.Response "更新成功"
// @Failure 400 {object} response.Response "参数错误"
// @Router /api/v1/cloud-accounts/{id} [put]
func (s *HostService) UpdateCloudAccount(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的账号ID")
		return
	}

	var req asset.CloudAccountRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}

	req.ID = uint(id)
	if err := s.cloudUseCase.Update(c.Request.Context(), &req); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "更新失败: "+err.Error())
		return
	}

	response.SuccessWithMessage(c, "更新成功", nil)
}

// DeleteCloudAccount 删除云平台账号
// @Summary 删除云平台账号
// @Description 删除指定的云平台账号
// @Tags 资产管理-云账号
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path int true "云账号ID"
// @Success 200 {object} response.Response "删除成功"
// @Failure 400 {object} response.Response "参数错误"
// @Router /api/v1/cloud-accounts/{id} [delete]
func (s *HostService) DeleteCloudAccount(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的账号ID")
		return
	}

	if err := s.cloudUseCase.Delete(c.Request.Context(), uint(id)); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "删除失败: "+err.Error())
		return
	}

	response.SuccessWithMessage(c, "删除成功", nil)
}

// GetCloudAccount 获取云平台账号详情
// @Summary 获取云平台账号详情
// @Description 获取指定云平台账号的详细信息
// @Tags 资产管理-云账号
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path int true "云账号ID"
// @Success 200 {object} response.Response "获取成功"
// @Failure 404 {object} response.Response "账号不存在"
// @Router /api/v1/cloud-accounts/{id} [get]
func (s *HostService) GetCloudAccount(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的账号ID")
		return
	}

	account, err := s.cloudUseCase.GetByID(c.Request.Context(), uint(id))
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "账号不存在")
		return
	}

	response.Success(c, account)
}

// ListCloudAccounts 云平台账号列表
// @Summary 获取云平台账号列表
// @Description 分页获取云平台账号列表
// @Tags 资产管理-云账号
// @Accept json
// @Produce json
// @Security Bearer
// @Param page query int false "页码" default(1)
// @Param pageSize query int false "每页数量" default(10)
// @Success 200 {object} response.Response "获取成功"
// @Router /api/v1/cloud-accounts [get]
func (s *HostService) ListCloudAccounts(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "10"))

	accounts, total, err := s.cloudUseCase.List(c.Request.Context(), page, pageSize)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "查询失败: "+err.Error())
		return
	}

	response.Success(c, gin.H{
		"list":     accounts,
		"total":    total,
		"page":     page,
		"pageSize": pageSize,
	})
}

// GetAllCloudAccounts 获取所有启用的云平台账号
// @Summary 获取所有云平台账号
// @Description 获取所有启用的云平台账号列表
// @Tags 资产管理-云账号
// @Accept json
// @Produce json
// @Security Bearer
// @Success 200 {object} response.Response "获取成功"
// @Router /api/v1/cloud-accounts/all [get]
func (s *HostService) GetAllCloudAccounts(c *gin.Context) {
	accounts, err := s.cloudUseCase.GetAll(c.Request.Context())
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "查询失败: "+err.Error())
		return
	}

	response.Success(c, accounts)
}

// GetCloudInstances 获取云平台的实例列表
// @Summary 获取云平台实例列表
// @Description 获取指定云账号在指定区域的实例列表
// @Tags 资产管理-云账号
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path int true "云账号ID"
// @Param region query string true "区域"
// @Success 200 {object} response.Response "获取成功"
// @Failure 400 {object} response.Response "参数错误"
// @Router /api/v1/cloud-accounts/{id}/instances [get]
func (s *HostService) GetCloudInstances(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的账号ID")
		return
	}

	// 从查询参数获取区域
	region := c.Query("region")
	if region == "" {
		response.ErrorCode(c, http.StatusBadRequest, "请指定区域")
		return
	}

	instances, err := s.cloudUseCase.GetInstances(c.Request.Context(), uint(id), region)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取实例列表失败: "+err.Error())
		return
	}

	response.Success(c, instances)
}

// GetCloudRegions 获取云平台的区域列表
// @Summary 获取云平台区域列表
// @Description 获取指定云账号可用的区域列表
// @Tags 资产管理-云账号
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path int true "云账号ID"
// @Success 200 {object} response.Response "获取成功"
// @Failure 400 {object} response.Response "参数错误"
// @Router /api/v1/cloud-accounts/{id}/regions [get]
func (s *HostService) GetCloudRegions(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的账号ID")
		return
	}

	regions, err := s.cloudUseCase.GetRegions(c.Request.Context(), uint(id))
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取区域列表失败: "+err.Error())
		return
	}

	response.Success(c, regions)
}

// ImportFromCloud 从云平台导入主机
// @Summary 从云平台导入主机
// @Description 从云平台批量导入主机资源
// @Tags 资产管理-云账号
// @Accept json
// @Produce json
// @Security Bearer
// @Param body body asset.CloudImportRequest true "导入配置"
// @Success 200 {object} response.Response "导入成功"
// @Failure 400 {object} response.Response "参数错误"
// @Router /api/v1/cloud-accounts/import [post]
func (s *HostService) ImportFromCloud(c *gin.Context) {
	var req asset.CloudImportRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}

	if err := s.checkGroupEdit(c, req.GroupID); err != nil {
		writeHostAuthorizationError(c, err)
		return
	}

	if err := s.cloudUseCase.ImportFromCloud(c.Request.Context(), &req, s.hostUseCase); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "导入失败: "+err.Error())
		return
	}

	response.SuccessWithMessage(c, "导入成功", nil)
}

// CollectHostInfo 采集主机信息
// @Summary 采集主机信息
// @Description 采集指定主机的系统信息
// @Tags 资产管理-主机
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path int true "主机ID"
// @Success 200 {object} response.Response "采集成功"
// @Failure 400 {object} response.Response "参数错误"
// @Router /api/v1/hosts/{id}/collect [post]
func (s *HostService) CollectHostInfo(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的主机ID")
		return
	}

	if err := s.hostUseCase.CollectHostInfo(c.Request.Context(), uint(id)); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "采集失败: "+err.Error())
		return
	}

	response.SuccessWithMessage(c, "采集成功", nil)
}

// TestHostConnection 测试主机连接
// @Summary 测试主机连接
// @Description 测试指定主机的SSH连接是否正常
// @Tags 资产管理-主机
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path int true "主机ID"
// @Success 200 {object} response.Response "连接成功"
// @Failure 400 {object} response.Response "参数错误"
// @Router /api/v1/hosts/{id}/test [post]
func (s *HostService) TestHostConnection(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的主机ID")
		return
	}

	if err := s.hostUseCase.TestConnection(c.Request.Context(), uint(id)); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "连接失败: "+err.Error())
		return
	}

	response.SuccessWithMessage(c, "连接成功", nil)
}

// BatchCollectHostInfo 批量采集主机信息
// @Summary 批量采集主机信息
// @Description 批量采集多个主机的系统信息
// @Tags 资产管理-主机
// @Accept json
// @Produce json
// @Security Bearer
// @Param body body object true "主机ID列表 {hostIds: []uint}"
// @Success 200 {object} response.Response "采集完成"
// @Failure 400 {object} response.Response "参数错误"
// @Router /api/v1/hosts/batch-collect [post]
func (s *HostService) BatchCollectHostInfo(c *gin.Context) {
	var req struct {
		HostIDs []uint `json:"hostIds" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}

	if !s.ensureBatchHostPermission(c, req.HostIDs, rbac.PermissionCollect) {
		return
	}

	if err := s.hostUseCase.BatchCollectHostInfo(c.Request.Context(), req.HostIDs); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "批量采集失败: "+err.Error())
		return
	}

	response.SuccessWithMessage(c, "批量采集完成", nil)
}

// BatchDeleteHosts 批量删除主机
// @Summary 批量删除主机
// @Description 批量删除多个主机资源
// @Tags 资产管理-主机
// @Accept json
// @Produce json
// @Security Bearer
// @Param body body object true "主机ID列表 {hostIds: []uint}"
// @Success 200 {object} response.Response "删除成功"
// @Failure 400 {object} response.Response "参数错误"
// @Router /api/v1/hosts/batch-delete [post]
func (s *HostService) BatchDeleteHosts(c *gin.Context) {
	var req struct {
		HostIDs []uint `json:"hostIds" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}

	if !s.ensureBatchHostPermission(c, req.HostIDs, rbac.PermissionDelete) {
		return
	}

	if err := s.hostUseCase.BatchDelete(c.Request.Context(), req.HostIDs); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "批量删除失败: "+err.Error())
		return
	}

	response.SuccessWithMessage(c, "批量删除成功", nil)
}

// BatchMoveHostsGroup 批量移动主机所属分组
func (s *HostService) BatchMoveHostsGroup(c *gin.Context) {
	var req struct {
		HostIDs []uint `json:"hostIds" binding:"required"`
		GroupID uint   `json:"groupId"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || len(req.HostIDs) == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "请选择要移动的主机")
		return
	}
	if !s.ensureBatchHostPermission(c, req.HostIDs, rbac.PermissionEdit) {
		return
	}
	seen := make(map[uint]bool, len(req.HostIDs))
	for _, hostID := range req.HostIDs {
		if hostID == 0 || seen[hostID] {
			continue
		}
		seen[hostID] = true
		if err := s.checkHostGroupMove(c, hostID, req.GroupID); err != nil {
			writeHostAuthorizationError(c, err)
			return
		}
	}
	if err := s.hostUseCase.BatchMoveGroup(c.Request.Context(), req.HostIDs, req.GroupID); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	response.SuccessWithMessage(c, "主机分组已更新", nil)
}

// GetHostPerspectives 获取主机多维导航统计（虚拟化拓扑 / 接入站点 / 标签）
func (s *HostService) GetHostPerspectives(c *gin.Context) {
	accessibleHostIDs, ok := listVisibleHostIDs(c, s.assetPermissionUseCase)
	if !ok {
		return
	}
	perspectives, err := s.hostUseCase.GetPerspectives(c.Request.Context(), accessibleHostIDs)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "读取资产多维导航失败: "+err.Error())
		return
	}
	response.Success(c, perspectives)
}

// BatchAssignHostsParent 批量绑定或解除主机所属宿主机
func (s *HostService) BatchAssignHostsParent(c *gin.Context) {
	var req struct {
		HostIDs      []uint `json:"hostIds" binding:"required"`
		ParentHostID uint   `json:"parentHostId"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || len(req.HostIDs) == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "请选择目标主机")
		return
	}
	if !s.ensureBatchHostPermission(c, req.HostIDs, rbac.PermissionEdit) {
		return
	}
	if req.ParentHostID > 0 && s.assetPermissionUseCase != nil {
		allowed, err := s.assetPermissionUseCase.CheckHostOperationPermission(c.Request.Context(), rbacService.GetUserID(c), req.ParentHostID, rbac.PermissionView)
		if err != nil || !allowed {
			writeHostAuthorizationError(c, errHostOperationDenied)
			return
		}
	}
	if err := s.hostUseCase.BatchAssignParentHost(c.Request.Context(), req.HostIDs, req.ParentHostID); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	if req.ParentHostID == 0 {
		response.SuccessWithMessage(c, "已解除宿主机关联", nil)
		return
	}
	response.SuccessWithMessage(c, "已绑定所属宿主机", nil)
}

// BatchUpdateHostsTags 批量添加、移除或覆盖主机标签
func (s *HostService) BatchUpdateHostsTags(c *gin.Context) {
	var req struct {
		HostIDs []uint   `json:"hostIds" binding:"required"`
		Mode    string   `json:"mode" binding:"required"`
		Tags    []string `json:"tags"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || len(req.HostIDs) == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "请选择目标主机和标签操作")
		return
	}
	if !s.ensureBatchHostPermission(c, req.HostIDs, rbac.PermissionEdit) {
		return
	}
	if err := s.hostUseCase.BatchUpdateTags(c.Request.Context(), req.HostIDs, req.Mode, req.Tags); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	response.SuccessWithMessage(c, "主机标签已更新", nil)
}

// DownloadExcelTemplate 下载Excel导入模板
// @Summary 下载导入模板
// @Description 下载主机Excel导入模板文件
// @Tags 资产管理-主机
// @Accept json
// @Produce application/vnd.openxmlformats-officedocument.spreadsheetml.sheet
// @Security Bearer
// @Success 200 {file} file "Excel模板文件"
// @Router /api/v1/hosts/template/download [get]
func (s *HostService) DownloadExcelTemplate(c *gin.Context) {
	f := excelize.NewFile()
	// 获取默认sheet名称 (默认是 "Sheet1")
	sheetName := f.GetSheetName(0)

	// 设置列标题
	headers := []string{"主机名称*", "所属分组", "SSH用户名*", "IP地址*", "SSH端口*", "凭证名称", "标签", "备注", "所属宿主机"}

	// 创建标题行样式
	headerStyle, _ := f.NewStyle(&excelize.Style{
		Font: &excelize.Font{
			Bold: true,
		},
		Fill: excelize.Fill{
			Type:    "pattern",
			Color:   []string{"#E6E6FA"},
			Pattern: 1,
		},
		Alignment: &excelize.Alignment{
			Horizontal: "center",
			Vertical:   "center",
		},
	})

	// 设置列宽
	f.SetColWidth(sheetName, "A", "I", 20)

	// 写入标题行
	for i, header := range headers {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		f.SetCellValue(sheetName, cell, header)
		f.SetCellStyle(sheetName, cell, cell, headerStyle)
	}

	// 添加示例数据
	examples := [][]string{
		{"Web服务器-01", "生产环境", "root", "192.168.1.100", "22", "生产环境凭证", "web,生产", "Web应用服务器", ""},
		{"数据库服务器", "A机柜", "ubuntu", "192.168.1.200", "22", "", "db,中间件", "MySQL数据库虚机", "192.168.169.81"},
	}
	for i, example := range examples {
		for j, val := range example {
			cell, _ := excelize.CoordinatesToCellName(j+1, i+2)
			f.SetCellValue(sheetName, cell, val)
		}
	}

	// 添加说明行
	for i, note := range []string{
		"说明：",
		"1. 带*号的是必填项",
		"2. 所属分组：可填分组名称、层级路径（如 A机柜/数据库组）或分组编码，留空则归入导入弹窗所选分组",
		"3. SSH端口：默认22",
		"4. 凭证名称：需要在系统中已存在，可在凭证管理中查看",
		"5. 标签：多个标签用逗号分隔（推荐用标签标记业务角色或环境，如 中间件,devops,考试环境）",
		"6. 所属宿主机：选填，若为宿主机承载的虚拟机，可填已录入虚拟化宿主机的IP或主机名称",
	} {
		cell, _ := excelize.CoordinatesToCellName(1, 5+i)
		f.SetCellValue(sheetName, cell, note)
	}

	// 生成到buffer
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "生成模板文件失败")
		return
	}

	c.Header("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	c.Header("Content-Disposition", "attachment; filename=host_import_template.xlsx")
	c.Data(http.StatusOK, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", buf.Bytes())
}

// ImportFromExcel Excel批量导入主机
// @Summary Excel批量导入主机
// @Description 通过Excel文件批量导入主机
// @Tags 资产管理-主机
// @Accept multipart/form-data
// @Produce json
// @Security Bearer
// @Param file formData file true "Excel文件"
// @Param type formData string false "资源来源" default(self)
// @Param machineType formData string false "资源形态" default(unknown)
// @Param groupId formData int false "分组ID"
// @Success 200 {object} response.Response "导入结果"
// @Failure 400 {object} response.Response "参数错误"
// @Router /api/v1/hosts/import [post]
func (s *HostService) ImportFromExcel(c *gin.Context) {
	// 获取上传的文件
	file, err := c.FormFile("file")
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "请选择要上传的文件")
		return
	}

	// 获取主机类型（默认为自建主机）
	hostType := c.PostForm("type")
	if hostType == "" {
		hostType = asset.HostSourceTypeSelf
	}
	if !asset.IsValidHostSourceType(hostType) {
		response.ErrorCode(c, http.StatusBadRequest, "无效的资源来源")
		return
	}

	machineType := strings.ToLower(strings.TrimSpace(c.PostForm("machineType")))
	if machineType == "" {
		machineType = asset.HostMachineTypeUnknown
	}
	if !asset.IsValidHostMachineType(machineType) {
		response.ErrorCode(c, http.StatusBadRequest, "无效的资源形态")
		return
	}

	// 获取分组ID
	var groupID uint
	if groupIDStr := c.PostForm("groupId"); groupIDStr != "" {
		id, err := strconv.ParseUint(groupIDStr, 10, 32)
		if err != nil {
			response.ErrorCode(c, http.StatusBadRequest, "无效的分组ID")
			return
		}
		groupID = uint(id)
	}

	// 检查文件类型
	if file.Header.Get("Content-Type") != "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet" &&
		!strings.HasSuffix(file.Filename, ".xlsx") {
		response.ErrorCode(c, http.StatusBadRequest, "请上传Excel文件(.xlsx格式)")
		return
	}

	// 读取文件内容
	src, err := file.Open()
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "打开文件失败")
		return
	}
	defer src.Close()

	var buf bytes.Buffer
	if _, err := buf.ReadFrom(src); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "读取文件失败")
		return
	}

	// 调用导入方法
	result, err := s.hostUseCase.ImportFromExcelWithAuthorization(c.Request.Context(), buf.Bytes(), hostType, machineType, groupID, func(groupID uint) error {
		return s.checkGroupEdit(c, groupID)
	})
	if err != nil {
		if errors.Is(err, errHostOperationDenied) {
			writeHostAuthorizationError(c, err)
			return
		}
		response.ErrorCode(c, http.StatusInternalServerError, "导入失败: "+err.Error())
		return
	}

	response.Success(c, result)
}

// ListHostFiles 列出主机文件
// @Summary 获取主机文件列表
// @Description 获取指定主机上指定目录的文件列表
// @Tags 资产管理-主机文件
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path int true "主机ID"
// @Param path query string false "目录路径" default(~)
// @Success 200 {object} response.Response "获取成功"
// @Failure 400 {object} response.Response "参数错误"
// @Router /api/v1/hosts/{id}/files [get]
func (s *HostService) ListHostFiles(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的主机ID")
		return
	}

	// 获取目录路径参数，默认为用户主目录
	remotePath := c.Query("path")

	files, err := s.hostUseCase.ListFiles(c.Request.Context(), uint(id), remotePath)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取文件列表失败: "+err.Error())
		return
	}

	response.Success(c, files)
}

// UploadHostFile 上传文件到主机
// @Summary 上传文件到主机
// @Description 将文件上传到指定主机的指定目录
// @Tags 资产管理-主机文件
// @Accept multipart/form-data
// @Produce json
// @Security Bearer
// @Param id path int true "主机ID"
// @Param file formData file true "上传的文件"
// @Param path formData string false "远程目录路径" default(~/)
// @Param conflictPolicy formData string false "同名文件处理策略(error|overwrite|rename|skip)" default(error)
// @Success 200 {object} response.Response "上传成功"
// @Failure 400 {object} response.Response "参数错误"
// @Failure 409 {object} response.Response "目标文件冲突"
// @Failure 413 {object} response.Response "上传文件过大"
// @Router /api/v1/hosts/{id}/files/upload [post]
func (s *HostService) UploadHostFile(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, asset.HostFileMaxUploadBytes+asset.HostFileMultipartOverhead)

	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的主机ID")
		return
	}

	// 获取上传的文件
	file, err := c.FormFile("file")
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			response.ErrorCode(c, http.StatusRequestEntityTooLarge, fmt.Sprintf("上传文件不能超过 %d MiB", asset.HostFileMaxUploadBytes/(1024*1024)))
			return
		}
		response.ErrorCode(c, http.StatusBadRequest, "请选择要上传的文件")
		return
	}
	if file.Size < 0 || file.Size > asset.HostFileMaxUploadBytes {
		response.ErrorCode(c, http.StatusRequestEntityTooLarge, fmt.Sprintf("上传文件不能超过 %d MiB", asset.HostFileMaxUploadBytes/(1024*1024)))
		return
	}

	// 获取远程路径参数
	remotePath := c.PostForm("path")
	conflictPolicy := c.PostForm("conflictPolicy")
	if _, err := asset.ParseHostFileConflictPolicy(conflictPolicy); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}

	// 打开文件
	src, err := file.Open()
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "打开文件失败")
		return
	}
	defer src.Close()

	// 上传文件
	result, err := s.hostUseCase.UploadFile(c.Request.Context(), uint(id), src, remotePath, file.Filename, conflictPolicy)
	if err != nil {
		switch {
		case errors.Is(err, asset.ErrHostFileUploadTooLarge):
			response.ErrorCode(c, http.StatusRequestEntityTooLarge, "上传文件失败: "+err.Error())
		case errors.Is(err, asset.ErrHostFileConflict):
			response.ErrorCode(c, http.StatusConflict, "上传文件失败: "+err.Error())
		case errors.Is(err, asset.ErrHostFileInvalidRequest):
			response.ErrorCode(c, http.StatusBadRequest, "上传文件失败: "+err.Error())
		default:
			response.ErrorCode(c, http.StatusInternalServerError, "上传文件失败: "+err.Error())
		}
		return
	}

	message := "文件上传成功"
	if result != nil && result.Status == "skipped" {
		message = "目标文件已存在，已跳过"
	}
	response.SuccessWithMessage(c, message, result)
}

// DownloadHostFile 从主机下载文件
// @Summary 从主机下载文件
// @Description 从指定主机下载指定路径的文件
// @Tags 资产管理-主机文件
// @Accept json
// @Produce application/octet-stream
// @Security Bearer
// @Param id path int true "主机ID"
// @Param path query string true "文件路径"
// @Success 200 {file} file "文件内容"
// @Failure 400 {object} response.Response "参数错误"
// @Router /api/v1/hosts/{id}/files/download [get]
func (s *HostService) DownloadHostFile(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的主机ID")
		return
	}

	// 获取文件路径参数
	remotePath := c.Query("path")
	if remotePath == "" {
		response.ErrorCode(c, http.StatusBadRequest, "请指定文件路径")
		return
	}

	// 获取文件名
	fileName := extractRemoteFileName(remotePath)

	// 设置响应头
	c.Header("Content-Type", "application/octet-stream")
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"", fileName))
	c.Header("Content-Transfer-Encoding", "binary")

	// 下载文件
	if err := s.hostUseCase.DownloadFile(c.Request.Context(), uint(id), remotePath, c.Writer); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "下载文件失败: "+err.Error())
		return
	}
}

func extractRemoteFileName(remotePath string) string {
	normalized := strings.TrimSpace(strings.ReplaceAll(remotePath, "\\", "/"))
	if normalized == "" {
		return "download"
	}
	if idx := strings.LastIndex(normalized, "/"); idx >= 0 {
		return normalized[idx+1:]
	}
	return normalized
}

// DeleteHostFile 删除主机文件
// @Summary 删除主机文件
// @Description 删除指定主机上的指定文件
// @Tags 资产管理-主机文件
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path int true "主机ID"
// @Param body body object true "文件路径 {path: string}"
// @Success 200 {object} response.Response "删除成功"
// @Failure 400 {object} response.Response "参数错误"
// @Router /api/v1/hosts/{id}/files [delete]
func (s *HostService) DeleteHostFile(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无效的主机ID")
		return
	}

	var req struct {
		Path string `json:"path" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}

	if err := s.hostUseCase.DeleteFile(c.Request.Context(), uint(id), req.Path); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "删除文件失败: "+err.Error())
		return
	}

	response.SuccessWithMessage(c, "文件删除成功", nil)
}
