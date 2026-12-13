package server

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

func writeGovernanceAccessError(c *gin.Context, err error) bool {
	status := 0
	message := ""
	switch {
	case errors.Is(err, service.ErrClusterAccessDenied):
		status, message = http.StatusForbidden, "权限不足：需要目标集群的相应授权"
	case errors.Is(err, service.ErrInspectionSingleCluster):
		status, message = http.StatusBadRequest, err.Error()
	case errors.Is(err, gorm.ErrRecordNotFound):
		status, message = http.StatusNotFound, "记录不存在"
	default:
		return false
	}
	c.JSON(status, gin.H{"code": status, "message": message})
	return true
}

func (h *KubernetesAlertHandler) requireClusterAccess(c *gin.Context, clusterID uint64, access service.ClusterGovernanceAccess) bool {
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return false
	}
	if h.alertService == nil || h.alertService.db == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"code": 503, "message": "暂时无法验证集群权限"})
		return false
	}
	if err := service.NewClusterAccessService(h.alertService.db).Check(c.Request.Context(), clusterID, userID, access); err != nil {
		if !writeGovernanceAccessError(c, err) {
			c.JSON(http.StatusServiceUnavailable, gin.H{"code": 503, "message": "暂时无法验证集群权限"})
		}
		return false
	}
	return true
}
