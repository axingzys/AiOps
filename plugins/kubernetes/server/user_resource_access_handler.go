package server

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	"k8s.io/apimachinery/pkg/util/validation"
)

func registerUserResourceAccessRoutes(group *gin.RouterGroup, clusters *service.ClusterService) {
	group.GET("/clusters/:id/access", func(c *gin.Context) {
		actor, ok := GetCurrentUserID(c)
		if !ok {
			return
		}
		id, err := strconv.ParseUint(c.Param("id"), 10, 32)
		namespace := c.Query("namespace")
		if err != nil || id == 0 || (namespace != "" && len(validation.IsDNS1123Label(namespace)) > 0) {
			c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "集群或命名空间参数无效"})
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
		defer cancel()
		snapshot, err := clusters.ResolveUserAccess(ctx, uint(id), actor)
		if err == nil {
			err = clusters.PopulateUserActions(ctx, snapshot, namespace)
		}
		if err != nil {
			if !writeGovernanceAccessError(c, err) {
				c.JSON(http.StatusServiceUnavailable, gin.H{"code": 503, "message": "无法确认当前权限，请重试"})
			}
			return
		}
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": snapshot})
	})
}
