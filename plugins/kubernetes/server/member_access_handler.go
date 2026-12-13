package server

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	"gorm.io/gorm"
)

func writeMemberAccessError(c *gin.Context, err error) {
	status, message := http.StatusServiceUnavailable, "成员授权操作失败，请检查集群连接、角色规则或绑定状态后重试"
	if errors.Is(err, service.ErrMemberAccessInvalid) {
		status, message = http.StatusBadRequest, err.Error()
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		status, message = http.StatusNotFound, "集群或授权记录不存在"
	}
	if errors.Is(err, service.ErrClusterAccessDenied) {
		status, message = http.StatusForbidden, "仅平台管理员可以管理成员授权"
	}
	c.JSON(status, gin.H{"code": status, "message": message})
}

func memberAccessID(c *gin.Context, value, label string) (uint64, bool) {
	id, err := strconv.ParseUint(value, 10, 32)
	if err != nil || id == 0 {
		c.JSON(400, gin.H{"code": 400, "message": label + "无效"})
		return 0, false
	}
	return id, true
}

// RegisterMemberAccessRoutes adds platform-account membership management.
// It does not replace the independent external kubeconfig identity APIs.
func RegisterMemberAccessRoutes(router *gin.RouterGroup, db *gorm.DB, clusters *service.ClusterService) {
	members := service.NewMemberAccessService(db, clusters)
	roleTemplates := service.NewPlatformRoleAccessService(db, clusters)
	users := service.NewRoleBindingService(db)
	admin := func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		if !requireMemberAccessAdmin(c, db) {
			c.Abort()
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 60*time.Second)
		defer cancel()
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
	router.GET("/clusters/:id/members", admin, func(c *gin.Context) {
		id, ok := memberAccessID(c, c.Param("id"), "集群 ID")
		if !ok {
			return
		}
		items, err := members.List(c.Request.Context(), id)
		if err != nil {
			writeMemberAccessError(c, err)
			return
		}
		c.JSON(200, gin.H{"code": 0, "data": items})
	})
	templates := router.Group("/clusters/:id/platform-role-templates", admin)
	templates.GET("", func(c *gin.Context) {
		cluster, ok := memberAccessID(c, c.Param("id"), "集群 ID")
		if !ok {
			return
		}
		items, err := roleTemplates.List(c.Request.Context(), cluster)
		if err != nil {
			writeMemberAccessError(c, err)
			return
		}
		c.JSON(200, gin.H{"code": 0, "data": items})
	})
	templates.POST("", func(c *gin.Context) {
		actor, ok := GetCurrentUserID(c)
		if !ok {
			return
		}
		cluster, ok := memberAccessID(c, c.Param("id"), "集群 ID")
		if !ok {
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
		var req service.PlatformRoleTemplateRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(400, gin.H{"code": 400, "message": "平台角色授权参数无效"})
			return
		}
		if err := roleTemplates.Create(c.Request.Context(), cluster, actor, req); err != nil {
			writeMemberAccessError(c, err)
			return
		}
		c.JSON(200, gin.H{"code": 0, "message": "平台角色授权已生效"})
	})
	templates.DELETE("/:templateId", func(c *gin.Context) {
		cluster, ok := memberAccessID(c, c.Param("id"), "集群 ID")
		if !ok {
			return
		}
		id, ok := memberAccessID(c, c.Param("templateId"), "映射 ID")
		if !ok {
			return
		}
		if err := roleTemplates.Remove(c.Request.Context(), cluster, id); err != nil {
			writeMemberAccessError(c, err)
			return
		}
		c.JSON(200, gin.H{"code": 0, "message": "平台角色授权已移除"})
	})
	group := router.Group("/members", admin)
	group.GET("/platform-roles", func(c *gin.Context) {
		items, err := roleTemplates.ListRoles(c.Request.Context())
		if err != nil {
			writeMemberAccessError(c, err)
			return
		}
		c.JSON(200, gin.H{"code": 0, "data": items})
	})
	group.GET("/users", func(c *gin.Context) {
		page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
		pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "50"))
		if page < 1 {
			page = 1
		}
		if pageSize < 1 || pageSize > 100 {
			pageSize = 50
		}
		items, total, err := users.GetAvailableUsers(c.Request.Context(), c.Query("keyword"), page, pageSize)
		if err != nil {
			writeMemberAccessError(c, err)
			return
		}
		c.JSON(200, gin.H{"code": 0, "data": gin.H{"items": items, "total": total}})
	})
	group.GET("/roles", func(c *gin.Context) { c.JSON(200, gin.H{"code": 0, "data": service.MemberRoleTemplates()}) })
	group.POST("/grants", func(c *gin.Context) {
		actor, ok := GetCurrentUserID(c)
		if !ok {
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
		var req service.MemberGrantRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(400, gin.H{"code": 400, "message": "成员授权表单参数无效"})
			return
		}
		result, err := members.Grant(c.Request.Context(), actor, req)
		if err != nil {
			writeMemberAccessError(c, err)
			return
		}
		message := "授权已生效"
		if result.Failed > 0 {
			message = "授权操作已完成，部分或全部范围失败，请查看逐项结果"
		}
		c.JSON(200, gin.H{"code": 0, "message": message, "data": result})
	})
	group.DELETE("/grants/:bindingId", func(c *gin.Context) {
		cluster, ok := memberAccessID(c, c.Query("clusterId"), "集群 ID")
		if !ok {
			return
		}
		binding, ok := memberAccessID(c, c.Param("bindingId"), "授权 ID")
		if !ok {
			return
		}
		if err := members.Revoke(c.Request.Context(), cluster, binding); err != nil {
			writeMemberAccessError(c, err)
			return
		}
		c.JSON(200, gin.H{"code": 0, "message": "授权已撤销"})
	})
	group.GET("/grants/:bindingId/migration-preview", func(c *gin.Context) {
		actor, ok := GetCurrentUserID(c)
		if !ok {
			return
		}
		cluster, ok := memberAccessID(c, c.Query("clusterId"), "集群 ID")
		if !ok {
			return
		}
		binding, ok := memberAccessID(c, c.Param("bindingId"), "授权 ID")
		if !ok {
			return
		}
		preview, err := members.MigrationPreview(c.Request.Context(), actor, cluster, binding)
		if err != nil {
			writeMemberAccessError(c, err)
			return
		}
		c.JSON(200, gin.H{"code": 0, "data": preview})
	})
}

func requireMemberAccessAdmin(c *gin.Context, db *gorm.DB) bool {
	actor, ok := GetCurrentUserID(c)
	if !ok {
		return false
	}
	if err := service.RequireMemberAccessAdmin(c.Request.Context(), db, actor); err != nil {
		writeMemberAccessError(c, err)
		return false
	}
	return true
}
