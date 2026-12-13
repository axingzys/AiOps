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
)

func writeClientAccessError(c *gin.Context, err error) {
	if errors.Is(err, service.ErrNamespaceAccessInvalid) || errors.Is(err, service.ErrResourceOperationInvalid) {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "客户端访问参数无效，请刷新后重新提交"})
		return
	}
	writeNamespaceAccessError(c, err)
}

func clientAccessIdentityParam(c *gin.Context) (string, bool) {
	id := c.Param("identityId")
	if _, err := uuid.Parse(id); err != nil {
		c.JSON(400, gin.H{"code": 400, "message": "访问身份 ID 无效"})
		return "", false
	}
	return id, true
}

func RegisterClientAccessRoutes(router *gin.RouterGroup, access *service.ClientAccessService) {
	group := router.Group("/clusters/:id/client-access")
	group.Use(func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Header("Pragma", "no-cache")
		c.Header("X-Content-Type-Options", "nosniff")
		ctx, cancel := context.WithTimeout(c.Request.Context(), 60*time.Second)
		defer cancel()
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})
	group.GET("", func(c *gin.Context) {
		actor, cluster, _, ok := namespaceAccessTarget(c, false)
		if !ok {
			return
		}
		page, e1 := strconv.Atoi(c.DefaultQuery("page", "1"))
		size, e2 := strconv.Atoi(c.DefaultQuery("pageSize", "20"))
		if e1 != nil || e2 != nil {
			writeClientAccessError(c, service.ErrNamespaceAccessInvalid)
			return
		}
		rows, total, err := access.ListClients(c.Request.Context(), actor, cluster, service.ClientAccessListOptions{Search: c.Query("search"), Namespace: c.Query("namespace"), Kind: c.Query("kind"), Source: c.Query("source"), ShowSystem: c.Query("showSystem") == "true", Page: page, PageSize: size})
		if err != nil {
			writeClientAccessError(c, err)
			return
		}
		c.JSON(200, gin.H{"code": 0, "data": gin.H{"items": rows, "total": total}})
	})
	group.GET("/options", func(c *gin.Context) {
		actor, cluster, _, ok := namespaceAccessTarget(c, false)
		if !ok {
			return
		}
		roles, err := access.ClientOptions(c.Request.Context(), actor, cluster)
		if err != nil {
			writeClientAccessError(c, err)
			return
		}
		c.JSON(200, gin.H{"code": 0, "data": gin.H{"roles": roles}})
	})
	group.POST("/requests", func(c *gin.Context) {
		actor, cluster, _, ok := namespaceAccessTarget(c, false)
		if !ok {
			return
		}
		var request service.ClientAccessRequest
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
		if err := c.ShouldBindJSON(&request); err != nil {
			writeClientAccessError(c, service.ErrNamespaceAccessInvalid)
			return
		}
		op, err := access.SubmitClient(c.Request.Context(), actor, cluster, request)
		if err != nil {
			writeClientAccessError(c, err)
			return
		}
		c.JSON(http.StatusAccepted, gin.H{"code": 0, "data": op})
	})
	group.GET("/:identityId", func(c *gin.Context) {
		actor, cluster, _, ok := namespaceAccessTarget(c, false)
		if !ok {
			return
		}
		id, ok := clientAccessIdentityParam(c)
		if !ok {
			return
		}
		row, err := access.GetClient(c.Request.Context(), actor, cluster, id)
		if err != nil {
			writeClientAccessError(c, err)
			return
		}
		c.JSON(200, gin.H{"code": 0, "data": row})
	})
	group.GET("/:identityId/audits", func(c *gin.Context) {
		actor, cluster, _, ok := namespaceAccessTarget(c, false)
		if !ok {
			return
		}
		id, ok := clientAccessIdentityParam(c)
		if !ok {
			return
		}
		rows, err := access.ClientAudits(c.Request.Context(), actor, cluster, id)
		if err != nil {
			writeClientAccessError(c, err)
			return
		}
		c.JSON(200, gin.H{"code": 0, "data": gin.H{"items": rows}})
	})
	group.GET("/:identityId/credentials/:credentialId/download", func(c *gin.Context) {
		actor, cluster, _, ok := namespaceAccessTarget(c, false)
		if !ok {
			return
		}
		id, ok := clientAccessIdentityParam(c)
		if !ok {
			return
		}
		credential := c.Param("credentialId")
		if _, err := uuid.Parse(credential); err != nil {
			writeClientAccessError(c, service.ErrNamespaceAccessInvalid)
			return
		}
		content, err := access.DownloadClientCredential(c.Request.Context(), actor, cluster, id, credential, c.Query("source"))
		if err != nil {
			writeClientAccessError(c, err)
			return
		}
		defer clear(content)
		c.Header("Content-Disposition", `attachment; filename="client-`+credential+`.yaml"`)
		c.Data(200, "application/yaml; charset=utf-8", content)
	})
}
