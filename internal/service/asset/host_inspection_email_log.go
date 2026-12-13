package asset

import (
	"net/http"

	"github.com/gin-gonic/gin"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	rbacService "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/response"
)

func (s *HostInspectionService) ListEmailLogs(c *gin.Context) {
	if s == nil || s.useCase == nil {
		response.ErrorCode(c, http.StatusInternalServerError, "主机巡检服务未配置")
		return
	}
	query := assetbiz.HostInspectionEmailLogQuery{
		Page:       parseIntQuery(c, "page", 1),
		PageSize:   parseIntQuery(c, "pageSize", 10),
		SourceType: c.Query("sourceType"),
		TargetType: c.Query("targetType"),
		Status:     c.Query("status"),
		ReportID:   parseUintQuery(c, "reportId"),
		BatchID:    parseUintQuery(c, "batchId"),
		ScheduleID: parseUintQuery(c, "scheduleId"),
	}
	query.Page, query.PageSize = normalizeHostInspectionEmailLogPagination(query.Page, query.PageSize)
	if !s.ensureEmailLogTargetPermission(c, &query) {
		return
	}
	items, total, err := s.useCase.ListEmailLogs(c.Request.Context(), query)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "查询邮件发送记录失败: "+err.Error())
		return
	}
	response.Success(c, gin.H{
		"list":     items,
		"total":    total,
		"page":     query.Page,
		"pageSize": query.PageSize,
	})
}

func (s *HostInspectionService) ensureEmailLogTargetPermission(c *gin.Context, query *assetbiz.HostInspectionEmailLogQuery) bool {
	if query == nil {
		response.ErrorCode(c, http.StatusBadRequest, "请指定邮件记录目标")
		return false
	}
	if query.ReportID > 0 && query.BatchID > 0 {
		response.ErrorCode(c, http.StatusBadRequest, "请指定单一邮件记录目标")
		return false
	}
	if query.ReportID > 0 {
		if query.TargetType != "" && query.TargetType != assetbiz.HostInspectionEmailLogTargetReport {
			response.ErrorCode(c, http.StatusBadRequest, "邮件记录目标类型不匹配")
			return false
		}
		report, err := s.useCase.GetReportRaw(c.Request.Context(), query.ReportID)
		if err != nil {
			response.ErrorCode(c, http.StatusNotFound, "巡检报告不存在")
			return false
		}
		query.TargetType = assetbiz.HostInspectionEmailLogTargetReport
		if !s.ensureHostViewPermission(c, report.HostID) {
			return false
		}
	}
	if query.BatchID > 0 {
		if query.TargetType != "" && query.TargetType != assetbiz.HostInspectionEmailLogTargetBatch {
			response.ErrorCode(c, http.StatusBadRequest, "邮件记录目标类型不匹配")
			return false
		}
		batch, err := s.useCase.GetBatchRaw(c.Request.Context(), query.BatchID)
		if err != nil {
			response.ErrorCode(c, http.StatusNotFound, "巡检批次不存在")
			return false
		}
		if batch.OperatorID != rbacService.GetUserID(c) {
			response.ErrorCode(c, http.StatusForbidden, "权限不足")
			return false
		}
		query.TargetType = assetbiz.HostInspectionEmailLogTargetBatch
	}
	if query.ScheduleID > 0 {
		if query.TargetType != "" &&
			query.TargetType != assetbiz.HostInspectionEmailLogTargetReport &&
			query.TargetType != assetbiz.HostInspectionEmailLogTargetBatch {
			response.ErrorCode(c, http.StatusBadRequest, "邮件记录目标类型不匹配")
			return false
		}
		if s == nil || s.scheduleUseCase == nil {
			response.ErrorCode(c, http.StatusInternalServerError, "定时巡检服务未配置")
			return false
		}
		userID := rbacService.GetUserID(c)
		if userID == 0 {
			response.ErrorCode(c, http.StatusForbidden, "权限不足")
			return false
		}
		if _, err := s.scheduleUseCase.GetSchedule(c.Request.Context(), query.ScheduleID, userID); err != nil {
			writeHostInspectionScheduleError(c, err, "获取定时巡检")
			return false
		}
	}
	if query.ReportID > 0 || query.BatchID > 0 || query.ScheduleID > 0 {
		return true
	}
	response.ErrorCode(c, http.StatusBadRequest, "请指定报告、批次或定时巡检")
	return false
}

func normalizeHostInspectionEmailLogPagination(page, pageSize int) (int, int) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 10 {
		pageSize = 10
	}
	return page, pageSize
}
