package asset

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	rbacService "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/response"
)

const hostInspectionScheduleNoExecutableHostMessage = "没有可执行巡检的主机"

type hostInspectionScheduleToggleRequest struct {
	Enabled bool `json:"enabled"`
}

func (s *HostInspectionService) CreateSchedule(c *gin.Context) {
	if !s.ensureScheduleUseCase(c) {
		return
	}
	userID, ok := requireInspectionUser(c)
	if !ok {
		return
	}

	var req assetbiz.HostInspectionScheduleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	if !s.ensureScheduleRequestPermission(c, userID, req) {
		return
	}

	vo, err := s.scheduleUseCase.CreateSchedule(c.Request.Context(), req, currentInspectionOperator(c))
	if err != nil {
		writeHostInspectionScheduleError(c, err, "创建定时巡检")
		return
	}
	response.Success(c, vo)
}

func (s *HostInspectionService) UpdateSchedule(c *gin.Context) {
	if !s.ensureScheduleUseCase(c) {
		return
	}
	id, ok := parseInspectionUintParam(c, "id")
	if !ok {
		return
	}
	userID, ok := requireInspectionUser(c)
	if !ok {
		return
	}

	var req assetbiz.HostInspectionScheduleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	if !s.ensureScheduleRequestPermission(c, userID, req) {
		return
	}

	vo, err := s.scheduleUseCase.UpdateSchedule(c.Request.Context(), id, req, currentInspectionOperator(c))
	if err != nil {
		writeHostInspectionScheduleError(c, err, "更新定时巡检")
		return
	}
	response.Success(c, vo)
}

func (s *HostInspectionService) effectiveScheduleOperatorID(c *gin.Context, userID uint) (uint, bool) {
	if s != nil && s.assetPermissionUseCase != nil {
		admin, err := s.assetPermissionUseCase.IsAdmin(c.Request.Context(), userID)
		if err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "权限检查失败")
			return 0, false
		}
		if admin {
			return 0, true
		}
	}
	return userID, true
}

func (s *HostInspectionService) DeleteSchedule(c *gin.Context) {
	if !s.ensureScheduleUseCase(c) {
		return
	}
	id, ok := parseInspectionUintParam(c, "id")
	if !ok {
		return
	}
	userID, ok := requireInspectionUser(c)
	if !ok {
		return
	}
	scopeUserID, ok := s.effectiveScheduleOperatorID(c, userID)
	if !ok {
		return
	}
	if err := s.scheduleUseCase.DeleteSchedule(c.Request.Context(), id, scopeUserID); err != nil {
		writeHostInspectionScheduleError(c, err, "删除定时巡检")
		return
	}
	response.Success(c, gin.H{"id": id})
}

func (s *HostInspectionService) GetSchedule(c *gin.Context) {
	if !s.ensureScheduleUseCase(c) {
		return
	}
	id, ok := parseInspectionUintParam(c, "id")
	if !ok {
		return
	}
	userID, ok := requireInspectionUser(c)
	if !ok {
		return
	}
	scopeUserID, ok := s.effectiveScheduleOperatorID(c, userID)
	if !ok {
		return
	}

	vo, err := s.scheduleUseCase.GetSchedule(c.Request.Context(), id, scopeUserID)
	if err != nil {
		writeHostInspectionScheduleError(c, err, "获取定时巡检")
		return
	}
	response.Success(c, vo)
}

func (s *HostInspectionService) ListSchedules(c *gin.Context) {
	if !s.ensureScheduleUseCase(c) {
		return
	}
	userID, ok := requireInspectionUser(c)
	if !ok {
		return
	}
	scopeUserID, ok := s.effectiveScheduleOperatorID(c, userID)
	if !ok {
		return
	}

	page := parseIntQuery(c, "page", 1)
	pageSize := parseIntQuery(c, "pageSize", 10)
	query := assetbiz.HostInspectionScheduleQuery{
		Page:      page,
		PageSize:  pageSize,
		Keyword:   c.Query("keyword"),
		Status:    c.Query("status"),
		CreatedBy: scopeUserID,
	}
	if enabled := strings.TrimSpace(c.Query("enabled")); enabled != "" {
		value := enabled == "true" || enabled == "1"
		query.Enabled = &value
	}

	list, total, err := s.scheduleUseCase.ListSchedules(c.Request.Context(), query)
	if err != nil {
		writeHostInspectionScheduleError(c, err, "查询定时巡检")
		return
	}
	response.Success(c, gin.H{
		"list":     list,
		"total":    total,
		"page":     page,
		"pageSize": pageSize,
	})
}

func (s *HostInspectionService) ToggleSchedule(c *gin.Context) {
	if !s.ensureScheduleUseCase(c) {
		return
	}
	id, ok := parseInspectionUintParam(c, "id")
	if !ok {
		return
	}
	userID, ok := requireInspectionUser(c)
	if !ok {
		return
	}

	var req hostInspectionScheduleToggleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	scopeUserID, ok := s.effectiveScheduleOperatorID(c, userID)
	if !ok {
		return
	}
	schedule, err := s.scheduleUseCase.GetSchedule(c.Request.Context(), id, scopeUserID)
	if err != nil {
		writeHostInspectionScheduleError(c, err, "获取定时巡检")
		return
	}
	if req.Enabled && !s.ensureScheduleVOPermission(c, userID, schedule) {
		return
	}

	vo, err := s.scheduleUseCase.ToggleSchedule(c.Request.Context(), id, req.Enabled, scopeUserID)
	if err != nil {
		writeHostInspectionScheduleError(c, err, "切换定时巡检状态")
		return
	}
	response.Success(c, vo)
}

func (s *HostInspectionService) RunScheduleNow(c *gin.Context) {
	if !s.ensureScheduleUseCase(c) {
		return
	}
	id, ok := parseInspectionUintParam(c, "id")
	if !ok {
		return
	}
	userID, ok := requireInspectionUser(c)
	if !ok {
		return
	}

	schedule, err := s.scheduleUseCase.GetSchedule(c.Request.Context(), id, userID)
	if err != nil {
		writeHostInspectionScheduleError(c, err, "获取定时巡检")
		return
	}
	if !s.ensureScheduleVOPermission(c, userID, schedule) {
		return
	}
	batch, err := s.scheduleUseCase.RunScheduleNow(c.Request.Context(), id, currentInspectionOperator(c))
	if err != nil {
		writeHostInspectionScheduleError(c, err, "执行定时巡检")
		return
	}
	response.Success(c, batch)
}

func (s *HostInspectionService) ListScheduleRuns(c *gin.Context) {
	if !s.ensureScheduleUseCase(c) {
		return
	}
	id, ok := parseInspectionUintParam(c, "id")
	if !ok {
		return
	}
	userID, ok := requireInspectionUser(c)
	if !ok {
		return
	}

	scopeUserID, ok := s.effectiveScheduleOperatorID(c, userID)
	if !ok {
		return
	}

	query := assetbiz.HostInspectionBatchQuery{
		Page:       parseIntQuery(c, "page", 1),
		PageSize:   parseIntQuery(c, "pageSize", 10),
		Keyword:    c.Query("keyword"),
		Status:     c.Query("status"),
		OperatorID: scopeUserID,
	}
	list, total, err := s.scheduleUseCase.ListScheduleRuns(c.Request.Context(), id, query, scopeUserID)
	if err != nil {
		writeHostInspectionScheduleError(c, err, "查询定时巡检执行记录")
		return
	}
	response.Success(c, gin.H{
		"list":     list,
		"total":    total,
		"page":     query.Page,
		"pageSize": query.PageSize,
	})
}

func (s *HostInspectionService) ensureScheduleUseCase(c *gin.Context) bool {
	if s == nil || s.scheduleUseCase == nil {
		response.ErrorCode(c, http.StatusInternalServerError, "定时巡检服务未配置")
		return false
	}
	return true
}

func (s *HostInspectionService) ensureScheduleRequestPermission(c *gin.Context, userID uint, req assetbiz.HostInspectionScheduleRequest) bool {
	if strings.TrimSpace(req.TargetType) == assetbiz.HostInspectionScheduleTargetSiteGateways || (strings.TrimSpace(req.TargetType) == "" && len(req.SiteGatewayIDs) > 0) {
		return s.ensureScheduleSiteGatewayPermission(c, userID, req.SiteGatewayIDs, req.IncludeGatewaySelf)
	}
	return s.ensureScheduleHostCollectPermission(c, userID, req.HostIDs)
}

func (s *HostInspectionService) ensureScheduleVOPermission(c *gin.Context, userID uint, schedule *assetbiz.HostInspectionScheduleVO) bool {
	if schedule == nil {
		return true
	}
	if schedule.TargetType == assetbiz.HostInspectionScheduleTargetSiteGateways {
		includeSelf := schedule.IncludeGatewaySelf
		return s.ensureScheduleSiteGatewayPermission(c, userID, schedule.SiteGatewayIDs, &includeSelf)
	}
	return s.ensureScheduleHostCollectPermission(c, userID, schedule.HostIDs)
}

func (s *HostInspectionService) ensureScheduleSiteGatewayPermission(c *gin.Context, userID uint, siteGatewayIDs []uint, includeSelf *bool) bool {
	if len(siteGatewayIDs) == 0 {
		return true
	}
	if s == nil || s.assetPermissionUseCase == nil {
		response.ErrorCode(c, http.StatusInternalServerError, "权限检查失败")
		return false
	}
	admin, err := s.assetPermissionUseCase.IsAdmin(c.Request.Context(), userID)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "权限检查失败")
		return false
	}
	if admin {
		return true
	}
	resolved, err := s.scheduleUseCase.ResolveSiteGatewayTargets(c.Request.Context(), siteGatewayIDs, includeSelf)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "解析站点网关主机失败: "+err.Error())
		return false
	}
	if len(resolved.HostIDs) == 0 {
		return true
	}
	for _, hostID := range resolved.HostIDs {
		allowed, permErr := s.assetPermissionUseCase.CheckHostOperationPermission(c.Request.Context(), userID, hostID, rbacbiz.PermissionCollect)
		if permErr != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "权限检查失败")
			return false
		}
		if allowed {
			return true
		}
	}
	response.ErrorCode(c, http.StatusForbidden, hostInspectionScheduleNoExecutableHostMessage)
	return false
}

func (s *HostInspectionService) ensureScheduleHostCollectPermission(c *gin.Context, userID uint, hostIDs []uint) bool {
	if len(hostIDs) == 0 {
		return true
	}
	if s == nil || s.assetPermissionUseCase == nil {
		response.ErrorCode(c, http.StatusInternalServerError, "权限检查失败")
		return false
	}

	seen := make(map[uint]struct{}, len(hostIDs))
	for _, hostID := range hostIDs {
		if hostID == 0 {
			continue
		}
		if _, ok := seen[hostID]; ok {
			continue
		}
		seen[hostID] = struct{}{}

		allowed, err := s.assetPermissionUseCase.CheckHostOperationPermission(c.Request.Context(), userID, hostID, rbacbiz.PermissionCollect)
		if err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "权限检查失败")
			return false
		}
		if !allowed {
			response.ErrorCode(c, http.StatusForbidden, hostInspectionScheduleNoExecutableHostMessage)
			return false
		}
	}
	return true
}

func requireInspectionUser(c *gin.Context) (uint, bool) {
	userID := rbacService.GetUserID(c)
	if userID == 0 {
		response.ErrorCode(c, http.StatusForbidden, "权限不足")
		return 0, false
	}
	return userID, true
}

func writeHostInspectionScheduleError(c *gin.Context, err error, action string) {
	if err == nil {
		return
	}
	message := err.Error()
	switch {
	case strings.Contains(message, "无权访问"):
		response.ErrorCode(c, http.StatusForbidden, "权限不足")
	case strings.Contains(message, "record not found"), strings.Contains(message, "不存在"):
		response.ErrorCode(c, http.StatusNotFound, "定时巡检任务不存在")
	case strings.Contains(message, "不能为空"),
		strings.Contains(message, "至少"),
		strings.Contains(message, "无效"),
		strings.Contains(message, "支持"),
		strings.Contains(message, "超过"):
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+message)
	default:
		response.ErrorCode(c, http.StatusInternalServerError, action+"失败: "+message)
	}
}
