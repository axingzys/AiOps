package asset

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	rbacService "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/response"
)

const maxHostResourceSummaryIDs = 100

func parseHostResourceSummaryIDs(raw string) ([]uint, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, errors.New("主机ID不能为空")
	}

	ids := make([]uint, 0)
	seen := make(map[uint]struct{})
	for _, part := range strings.Split(raw, ",") {
		token := strings.TrimSpace(part)
		if token == "" {
			return nil, errors.New("主机ID不能为空")
		}
		id, err := strconv.ParseUint(token, 10, strconv.IntSize)
		if err != nil || id == 0 {
			return nil, errors.New("主机ID必须为正整数")
		}
		uintID := uint(id)
		if _, exists := seen[uintID]; exists {
			continue
		}
		seen[uintID] = struct{}{}
		ids = append(ids, uintID)
		if len(ids) > maxHostResourceSummaryIDs {
			return nil, errors.New("主机ID数量不能超过100")
		}
	}
	return ids, nil
}

func intersectHostIDs(requested, accessible []uint) []uint {
	accessibleSet := make(map[uint]struct{}, len(accessible))
	for _, id := range accessible {
		accessibleSet[id] = struct{}{}
	}

	ids := make([]uint, 0, len(requested))
	for _, id := range requested {
		if _, ok := accessibleSet[id]; ok {
			ids = append(ids, id)
		}
	}
	return ids
}

// GetResourceSummaries 获取指定主机的资源摘要
// @Summary 获取主机资源摘要
// @Description 获取当前用户有权限查看的指定主机的已保存资源快照
// @Tags 资产管理-主机
// @Produce json
// @Security Bearer
// @Param ids query string true "逗号分隔的主机ID，最多100个"
// @Success 200 {object} response.Response "获取成功"
// @Failure 400 {object} response.Response "参数错误"
// @Failure 401 {object} response.Response "未登录"
// @Router /api/v1/hosts/resource-summaries [get]
func (s *HostService) GetResourceSummaries(c *gin.Context) {
	userID := rbacService.GetUserID(c)
	if userID == 0 {
		response.ErrorCode(c, http.StatusUnauthorized, "未登录")
		return
	}

	requestedIDs, err := parseHostResourceSummaryIDs(c.Query("ids"))
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}

	if s == nil || s.assetPermissionUseCase == nil {
		response.ErrorCode(c, http.StatusInternalServerError, "权限检查失败")
		return
	}

	accessibleIDs, err := s.assetPermissionUseCase.GetUserAccessibleHostIDsWithPermission(c.Request.Context(), userID, rbacbiz.PermissionView)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "权限检查失败")
		return
	}
	if s.hostUseCase == nil {
		response.ErrorCode(c, http.StatusInternalServerError, "查询失败")
		return
	}

	summaries, err := s.hostUseCase.ListResourceSummaries(c.Request.Context(), intersectHostIDs(requestedIDs, accessibleIDs))
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "查询失败: "+err.Error())
		return
	}

	response.Success(c, gin.H{"list": summaries})
}
