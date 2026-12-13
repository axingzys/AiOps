package asset

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/internal/biz/rbac"
	rbacService "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/response"
)

// Both asset navigation and host lists use the existing discovery scope.
// Individual operations still require the corresponding host permission.
func listVisibleHostIDs(c *gin.Context, permissions *rbac.AssetPermissionUseCase) ([]uint, bool) {
	userID := rbacService.GetUserID(c)
	if userID == 0 {
		response.ErrorCode(c, http.StatusUnauthorized, "未登录")
		return nil, false
	}

	ids, err := permissions.GetUserAccessibleHostIDs(c.Request.Context(), userID)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "查询主机访问范围失败")
		return nil, false
	}
	if ids == nil {
		// A nil filter would remove the restriction at the repository layer.
		ids = []uint{}
	}
	return ids, true
}
