package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

type DebugSessionHandler struct {
	sessions *service.DebugSessionService
	clusters *service.ClusterService
}

func RegisterDebugSessionRoutes(router *gin.RouterGroup, sessions *service.DebugSessionService, clusters *service.ClusterService) {
	h := &DebugSessionHandler{sessions, clusters}
	router.GET("/clusters/:id/debug/images", h.Images)
	router.POST("/clusters/:id/debug/sessions", h.Create)
	router.GET("/clusters/:id/debug/sessions/:sessionId", h.Get)
	router.POST("/clusters/:id/debug/sessions/:sessionId/close", h.Close)
}

func (h *DebugSessionHandler) Images(c *gin.Context) {
	actor, cluster, ok := helmPlanActor(c)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	if _, err := h.clusters.GetRESTConfigForUser(ctx, cluster, actor); err != nil {
		writeDebugSessionError(c, err)
		return
	}
	config, err := service.DebugImages()
	if err != nil {
		writeDebugSessionError(c, err)
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": config})
}
func (h *DebugSessionHandler) Create(c *gin.Context) {
	actor, cluster, ok := helmPlanActor(c)
	if !ok {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	var request service.DebugSessionRequest
	if c.ShouldBindJSON(&request) != nil {
		c.JSON(400, gin.H{"code": 400, "message": "无效的调试申请参数"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()
	view, err := h.sessions.Create(ctx, actor, cluster, request)
	if err != nil {
		writeDebugSessionError(c, err)
		return
	}
	c.JSON(201, gin.H{"code": 0, "data": view})
}
func (h *DebugSessionHandler) Get(c *gin.Context) {
	actor, cluster, ok := helmPlanActor(c)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	view, err := h.sessions.Get(ctx, actor, cluster, c.Param("sessionId"))
	if err != nil {
		writeDebugSessionError(c, err)
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": view})
}
func (h *DebugSessionHandler) Close(c *gin.Context) {
	actor, cluster, ok := helmPlanActor(c)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	view, err := h.sessions.Close(ctx, actor, cluster, c.Param("sessionId"))
	if err != nil {
		writeDebugSessionError(c, err)
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": view})
}
func writeDebugSessionError(c *gin.Context, err error) {
	status, message := 422, "调试申请未通过，请检查用户权限、Pod 状态及受控镜像配置"
	switch {
	case errors.Is(err, service.ErrClusterAccessDenied):
		status, message = 403, "当前用户无权访问或调试该 Pod"
	case errors.Is(err, service.ErrDebugDisabled):
		status, message = 503, service.ErrDebugDisabled.Error()
	case errors.Is(err, service.ErrDebugConflict):
		status, message = 409, service.ErrDebugConflict.Error()
	case errors.Is(err, service.ErrDebugNotFound):
		status, message = 404, service.ErrDebugNotFound.Error()
	case errors.Is(err, service.ErrDebugClosed):
		status, message = 409, service.ErrDebugClosed.Error()
	case errors.Is(err, service.ErrDebugUnsupported):
		status, message = 422, service.ErrDebugUnsupported.Error()
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		status, message = 504, "请求已取消或超时；请用原幂等键刷新会话状态，避免重新申请"
	}
	c.JSON(status, gin.H{"code": status, "message": message})
}
