package asset

import (
	"net/http"

	"github.com/gin-gonic/gin"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	rbacService "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/response"
)

func (s *HostInspectionService) ListTasks(c *gin.Context) {
	userID := rbacService.GetUserID(c)
	if userID == 0 {
		response.ErrorCode(c, http.StatusForbidden, "权限不足")
		return
	}
	query, err := assetbiz.NormalizeHostInspectionTaskQuery(assetbiz.HostInspectionTaskQuery{
		Page: parseIntQuery(c, "page", 1), PageSize: parseIntQuery(c, "pageSize", 10),
		Keyword: c.Query("keyword"), Status: c.Query("status"), Result: c.Query("result"),
		TriggerType: c.Query("triggerType"), Kind: c.Query("kind"),
		HostID: parseUintQuery(c, "hostId"), OperatorID: userID,
	})
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	if s.assetPermissionUseCase == nil {
		response.ErrorCode(c, http.StatusInternalServerError, "主机权限服务不可用")
		return
	}
	// Use the same view permission as report detail/export. The permission
	// repository enumerates administrators' hosts too, so nil means no hosts.
	query.AccessibleHostIDs, err = s.assetPermissionUseCase.GetUserAccessibleHostIDsWithPermission(c.Request.Context(), userID, rbacbiz.PermissionView)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "查询主机权限失败")
		return
	}
	if query.AccessibleHostIDs == nil {
		query.AccessibleHostIDs = []uint{}
	}
	list, total, err := s.useCase.ListTasks(c.Request.Context(), query)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "查询巡检任务失败: "+err.Error())
		return
	}
	summary, err := s.useCase.SummarizeTasks(c.Request.Context(), query)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "统计巡检任务失败: "+err.Error())
		return
	}
	response.Success(c, gin.H{"list": list, "total": total, "summary": summary, "page": query.Page, "pageSize": query.PageSize})
}
