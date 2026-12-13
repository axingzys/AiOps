package server

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// Self-service endpoints use the current platform identity, not a stale JWT
// username or an attacker-controlled ServiceAccount prefix.
func (h *ClusterHandler) currentCredentialPrincipal(c *gin.Context) (uint, string, bool) {
	actor, ok := GetCurrentUserID(c)
	if !ok {
		return 0, "", false
	}
	if h.db == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"code": 503, "message": "暂时无法确认凭据权限"})
		return 0, "", false
	}
	var principal struct{ Username string }
	result := h.db.WithContext(c.Request.Context()).Table("sys_user").Select("username").
		Where("id = ? AND status = 1 AND deleted_at IS NULL", actor).Limit(1).Scan(&principal)
	if result.Error != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"code": 503, "message": "暂时无法确认凭据权限"})
		return 0, "", false
	}
	if result.RowsAffected != 1 || principal.Username == "" {
		c.JSON(http.StatusForbidden, gin.H{"code": 403, "message": "当前账号不可用"})
		return 0, "", false
	}
	return actor, principal.Username, true
}

func (h *ClusterHandler) requireOwnClusterCredential(c *gin.Context, clusterID uint, serviceAccount string) (uint, string, bool) {
	actor, username, ok := h.currentCredentialPrincipal(c)
	if !ok {
		return 0, "", false
	}
	query := h.db.WithContext(c.Request.Context()).Table("k8s_user_kube_configs").
		Where("cluster_id = ? AND user_id = ? AND is_active = 1 AND revoked_at IS NULL AND service_account <> ''", clusterID, actor)
	if serviceAccount != "" {
		query = query.Where("service_account = ?", serviceAccount)
	}
	var count int64
	if err := query.Count(&count).Error; err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"code": 503, "message": "暂时无法确认凭据权限"})
		return 0, "", false
	}
	if count != 1 {
		c.JSON(http.StatusForbidden, gin.H{"code": 403, "message": "当前用户没有此有效凭据的访问权限"})
		return 0, "", false
	}
	return actor, username, true
}
