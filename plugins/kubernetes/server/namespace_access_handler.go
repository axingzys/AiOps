package server

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	"gorm.io/gorm"
)

func writeNamespaceAccessError(c *gin.Context, err error) {
	status, message := http.StatusServiceUnavailable, "用户授权服务暂不可用，请检查集群连接和服务配置"
	switch {
	case errors.Is(err, service.ErrClusterAccessDenied):
		status, message = http.StatusForbidden, "仅有效的平台管理员可管理和下载用户授权"
	case errors.Is(err, gorm.ErrRecordNotFound):
		status, message = http.StatusNotFound, "用户授权记录不存在"
	case errors.Is(err, service.ErrNamespaceAccessDeleteBlocked):
		status, message = http.StatusConflict, err.Error()
	case errors.Is(err, service.ErrNamespaceAccessInvalid), errors.Is(err, service.ErrResourceOperationInvalid):
		status, message = http.StatusBadRequest, service.ErrNamespaceAccessInvalid.Error()
	case errors.Is(err, service.ErrNamespaceAccessConflict), errors.Is(err, service.ErrResourceOperationConflict), errors.Is(err, service.ErrResourceOperationTargetBusy), errors.Is(err, service.ErrNamespaceAccessNotReady), errors.Is(err, service.ErrNamespaceAccessIdentity):
		status, message = http.StatusConflict, err.Error()
	case errors.Is(err, service.ErrNamespaceAccessKey):
		message = err.Error()
	default:
		var safe interface{ NamespaceAccessMessage() string }
		if errors.As(err, &safe) {
			message = safe.NamespaceAccessMessage()
		}
	}
	c.JSON(status, gin.H{"code": status, "message": message})
}

func namespaceAccessTarget(c *gin.Context, withGrant bool) (uint, uint, string, bool) {
	actor, ok := GetCurrentUserID(c)
	if !ok {
		return 0, 0, "", false
	}
	cluster, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || cluster == 0 {
		c.JSON(400, gin.H{"code": 400, "message": "集群 ID 无效"})
		return 0, 0, "", false
	}
	id := c.Param("grantId")
	if withGrant {
		if _, err := uuid.Parse(id); err != nil {
			c.JSON(400, gin.H{"code": 400, "message": "授权 ID 无效"})
			return 0, 0, "", false
		}
	}
	return actor, uint(cluster), id, true
}

func bindNamespaceAccessJSON(c *gin.Context, target any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8<<10)
	if err := c.ShouldBindJSON(target); err != nil {
		c.JSON(400, gin.H{"code": 400, "message": "用户授权表单参数无效"})
		return false
	}
	return true
}

func RegisterNamespaceAccessRoutes(router *gin.RouterGroup, access *service.NamespaceAccessService) {
	group := router.Group("/clusters/:id/namespace-access")
	group.Use(func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Header("Pragma", "no-cache")
		c.Header("X-Content-Type-Options", "nosniff")
		ctx, cancel := context.WithTimeout(c.Request.Context(), 45*time.Second)
		defer cancel()
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})
	group.GET("/options", func(c *gin.Context) {
		actor, cluster, _, ok := namespaceAccessTarget(c, false)
		if !ok {
			return
		}
		options, err := access.Options(c.Request.Context(), actor, cluster)
		if err != nil {
			writeNamespaceAccessError(c, err)
			return
		}
		c.JSON(200, gin.H{"code": 0, "data": options})
	})
	group.GET("", func(c *gin.Context) {
		actor, cluster, _, ok := namespaceAccessTarget(c, false)
		if !ok {
			return
		}
		page, err := strconv.Atoi(c.DefaultQuery("page", "1"))
		if err != nil {
			writeNamespaceAccessError(c, service.ErrNamespaceAccessInvalid)
			return
		}
		size, err := strconv.Atoi(c.DefaultQuery("pageSize", "20"))
		if err != nil {
			writeNamespaceAccessError(c, service.ErrNamespaceAccessInvalid)
			return
		}
		items, total, err := access.List(c.Request.Context(), actor, cluster, c.Query("namespace"), c.Query("search"), page, size)
		if err != nil {
			writeNamespaceAccessError(c, err)
			return
		}
		c.JSON(200, gin.H{"code": 0, "data": gin.H{"items": items, "total": total}})
	})
	group.POST("", func(c *gin.Context) {
		actor, cluster, _, ok := namespaceAccessTarget(c, false)
		if !ok {
			return
		}
		var req service.NamespaceAccessRequest
		if !bindNamespaceAccessJSON(c, &req) {
			return
		}
		grant, err := access.Create(c.Request.Context(), actor, cluster, req)
		if err != nil {
			writeNamespaceAccessError(c, err)
			return
		}
		c.JSON(http.StatusAccepted, gin.H{"code": 0, "data": grant})
	})
	group.GET("/:grantId", func(c *gin.Context) {
		actor, cluster, id, ok := namespaceAccessTarget(c, true)
		if !ok {
			return
		}
		grant, err := access.Get(c.Request.Context(), actor, cluster, id)
		if err != nil {
			writeNamespaceAccessError(c, err)
			return
		}
		c.JSON(200, gin.H{"code": 0, "data": grant})
	})
	group.DELETE("/:grantId", func(c *gin.Context) {
		actor, cluster, id, ok := namespaceAccessTarget(c, true)
		if !ok {
			return
		}
		if err := access.Delete(c.Request.Context(), actor, cluster, id); err != nil {
			writeNamespaceAccessError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"code": 0, "message": "授权记录已删除"})
	})
	group.GET("/:grantId/download", func(c *gin.Context) {
		actor, cluster, id, ok := namespaceAccessTarget(c, true)
		if !ok {
			return
		}
		content, filename, err := access.Download(c.Request.Context(), actor, cluster, id)
		if err != nil {
			writeNamespaceAccessError(c, err)
			return
		}
		defer clear(content)
		c.Header("Content-Disposition", `attachment; filename="`+filename+`"`)
		c.Data(http.StatusOK, "application/yaml; charset=utf-8", content)
	})
	group.GET("/:grantId/audits", func(c *gin.Context) {
		actor, cluster, id, ok := namespaceAccessTarget(c, true)
		if !ok {
			return
		}
		items, err := access.Audits(c.Request.Context(), actor, cluster, id)
		if err != nil {
			writeNamespaceAccessError(c, err)
			return
		}
		c.JSON(200, gin.H{"code": 0, "data": gin.H{"items": items}})
	})
	for _, action := range []string{"update", "revoke", "retry"} {
		group.POST("/:grantId/"+action, func(c *gin.Context) {
			actor, cluster, id, ok := namespaceAccessTarget(c, true)
			if !ok {
				return
			}
			var req service.NamespaceAccessAction
			if !bindNamespaceAccessJSON(c, &req) {
				return
			}
			grant, err := access.Action(c.Request.Context(), actor, cluster, id, action, req)
			if err != nil {
				writeNamespaceAccessError(c, err)
				return
			}
			c.JSON(http.StatusAccepted, gin.H{"code": 0, "data": grant})
		})
	}
}
