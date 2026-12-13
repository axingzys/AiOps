package asset

import (
	"github.com/gin-gonic/gin"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	rbacService "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"net/http"
)

func (s *HostInspectionService) ListDeliveries(c *gin.Context) {
	if s == nil || s.scheduleUseCase == nil {
		response.ErrorCode(c, http.StatusInternalServerError, "通知投递服务未配置")
		return
	}
	query := assetbiz.HostInspectionDeliveryQuery{Page: parseIntQuery(c, "page", 1), PageSize: parseIntQuery(c, "pageSize", 20), BatchID: parseUintQuery(c, "batchId"), OperatorID: rbacService.GetUserID(c), Status: c.Query("status")}
	query.Page, query.PageSize = normalizeHostInspectionEmailLogPagination(query.Page, query.PageSize)
	if query.OperatorID == 0 {
		response.ErrorCode(c, http.StatusForbidden, "权限不足")
		return
	}
	rows, total, err := s.scheduleUseCase.ListDeliveries(c.Request.Context(), query)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "查询通知投递失败")
		return
	}
	response.Success(c, gin.H{"list": rows, "total": total, "page": query.Page, "pageSize": query.PageSize})
}
func (s *HostInspectionService) RetryDelivery(c *gin.Context) {
	if s == nil || s.scheduleUseCase == nil {
		response.ErrorCode(c, http.StatusInternalServerError, "通知投递服务未配置")
		return
	}
	id, ok := parseInspectionUintParam(c, "id")
	if !ok {
		return
	}
	userID := rbacService.GetUserID(c)
	if userID == 0 {
		response.ErrorCode(c, http.StatusForbidden, "权限不足")
		return
	}
	if err := s.scheduleUseCase.RetryDelivery(c.Request.Context(), id, userID); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	response.Success(c, gin.H{"message": "已加入重试队列"})
}
