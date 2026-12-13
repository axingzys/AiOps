package server

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	"gorm.io/gorm"
)

type CustomResourceHandler struct {
	service *service.CustomResourceService
}

func NewCustomResourceHandler(clusters *service.ClusterService, db *gorm.DB) *CustomResourceHandler {
	return &CustomResourceHandler{service.NewCustomResourceService(db, clusters)}
}

func RegisterCustomResourceRoutes(router *gin.RouterGroup, clusters *service.ClusterService, db *gorm.DB) {
	h := NewCustomResourceHandler(clusters, db)
	group := router.Group("/clusters/:id")
	group.Use(func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Header("Pragma", "no-cache")
		ctx, cancel := context.WithTimeout(c.Request.Context(), 45*time.Second)
		defer cancel()
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})
	group.GET("/custom-resource-types", h.Types)
	group.GET("/custom-resources", h.List)
	group.GET("/custom-resources/:name", h.Get)
	group.GET("/custom-resources/:name/inspect", h.Inspect)
	group.GET("/custom-resources/:name/edit", h.Edit)
	group.GET("/custom-resources/:name/history", h.History)
	group.POST("/custom-resources/:name/dry-run", h.DryRun)
	group.PUT("/custom-resources/:name", h.Update)
}

func writeCustomResourceError(c *gin.Context, err error) {
	status, code, message := service.SafeCustomResourceError(err)
	c.JSON(status, gin.H{"code": status, "errorCode": code, "message": message})
}

func customResourceActorCluster(c *gin.Context) (uint, uint, bool) {
	actor, ok := GetCurrentUserID(c)
	if !ok {
		return 0, 0, false
	}
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || clusterID == 0 {
		writeCustomResourceError(c, service.ErrCustomResourceInvalid)
		return 0, 0, false
	}
	return actor, uint(clusterID), true
}

func customResourceQuery(c *gin.Context, clusterID uint) model.ResourceRef {
	return model.ResourceRef{ClusterID: clusterID, APIGroup: c.Query("apiGroup"), Version: c.Query("version"), Resource: c.Query("resource"), Kind: c.Query("kind"), Namespace: c.Query("namespace"), Name: c.Param("name"), UID: c.Query("uid"), ResourceVersion: c.Query("resourceVersion")}
}

func (h *CustomResourceHandler) Types(c *gin.Context) {
	actor, cluster, ok := customResourceActorCluster(c)
	if !ok {
		return
	}
	view, err := h.service.Types(c.Request.Context(), cluster, actor)
	if err != nil {
		writeCustomResourceError(c, err)
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": view})
}

func (h *CustomResourceHandler) List(c *gin.Context) {
	actor, cluster, ok := customResourceActorCluster(c)
	if !ok {
		return
	}
	allNamespaces := c.Query("allNamespaces") == "1" || c.Query("allNamespaces") == "true"
	view, err := h.service.ListScope(c.Request.Context(), actor, customResourceQuery(c, cluster), c.Query("continue"), allNamespaces, c.Query("q"))
	if err != nil {
		writeCustomResourceError(c, err)
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": view})
}

func (h *CustomResourceHandler) Inspect(c *gin.Context) {
	actor, cluster, ok := customResourceActorCluster(c)
	if !ok {
		return
	}
	includeYAML := c.Query("includeYaml") == "1" || c.Query("includeYaml") == "true"
	view, err := h.service.Inspect(c.Request.Context(), actor, customResourceQuery(c, cluster), includeYAML)
	if err != nil {
		writeCustomResourceError(c, err)
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": view})
}

func (h *CustomResourceHandler) Get(c *gin.Context) {
	actor, cluster, ok := customResourceActorCluster(c)
	if !ok {
		return
	}
	view, err := h.service.Get(c.Request.Context(), actor, customResourceQuery(c, cluster))
	if err != nil {
		writeCustomResourceError(c, err)
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": view})
}

func (h *CustomResourceHandler) Edit(c *gin.Context) {
	actor, cluster, ok := customResourceActorCluster(c)
	if !ok {
		return
	}
	view, err := h.service.Edit(c.Request.Context(), actor, customResourceQuery(c, cluster))
	if err != nil {
		writeCustomResourceError(c, err)
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": view})
}

func (h *CustomResourceHandler) History(c *gin.Context) {
	actor, cluster, ok := customResourceActorCluster(c)
	if !ok {
		return
	}
	items, err := h.service.History(c.Request.Context(), actor, customResourceQuery(c, cluster))
	if err != nil {
		writeCustomResourceError(c, err)
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": gin.H{"items": items, "storesContent": false}})
}

func customResourceEditBody(c *gin.Context, clusterID uint) (service.CustomResourceEditRequest, bool) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2<<20)
	var req service.CustomResourceEditRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeCustomResourceError(c, service.ErrCustomResourceInvalid)
		return req, false
	}
	if req.Target.ClusterID != clusterID || req.Target.Name != c.Param("name") {
		writeCustomResourceError(c, service.ErrCustomResourceInvalid)
		return req, false
	}
	return req, true
}

func (h *CustomResourceHandler) DryRun(c *gin.Context) {
	actor, cluster, ok := customResourceActorCluster(c)
	if !ok {
		return
	}
	req, ok := customResourceEditBody(c, cluster)
	if !ok {
		return
	}
	view, err := h.service.DryRun(c.Request.Context(), actor, req)
	if err != nil {
		writeCustomResourceError(c, err)
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": view})
}

func (h *CustomResourceHandler) Update(c *gin.Context) {
	actor, cluster, ok := customResourceActorCluster(c)
	if !ok {
		return
	}
	req, ok := customResourceEditBody(c, cluster)
	if !ok {
		return
	}
	view, err := h.service.Update(c.Request.Context(), actor, req)
	if err != nil {
		writeCustomResourceError(c, err)
		return
	}
	c.JSON(200, gin.H{"code": 0, "message": "变更已提交，请根据控制器条件确认处理状态", "data": view})
}
