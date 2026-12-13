package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

type ServiceAccessHandler struct{ gateway *service.ServiceAccessGateway }

func (h *ServiceAccessHandler) allowMutation(c *gin.Context) bool {
	if h.gateway == nil || !h.gateway.Configuration().Enabled {
		writeServiceAccessError(c, service.ErrServiceAccessUnavailable)
		return false
	}
	if !h.gateway.ManagementOriginAllowed(c.GetHeader("Origin")) {
		c.JSON(403, gin.H{"code": 403, "message": "临时访问操作必须来自平台主站"})
		return false
	}
	return true
}

func RegisterServiceAccessRoutes(router *gin.RouterGroup, gateway *service.ServiceAccessGateway) {
	RegisterServiceAccessRoutesWithProvider(router, func() *service.ServiceAccessGateway { return gateway })
}

func RegisterServiceAccessRoutesWithProvider(router *gin.RouterGroup, provider func() *service.ServiceAccessGateway) {
	current := func(action func(*ServiceAccessHandler, *gin.Context)) gin.HandlerFunc {
		return func(c *gin.Context) { action(&ServiceAccessHandler{provider()}, c) }
	}
	router.GET("/clusters/:id/service-access/config", current((*ServiceAccessHandler).Config))
	router.POST("/clusters/:id/service-access/sessions", current((*ServiceAccessHandler).Create))
	router.GET("/clusters/:id/service-access/sessions/:sessionId", current((*ServiceAccessHandler).Get))
	router.POST("/clusters/:id/service-access/sessions/:sessionId/bootstrap", current((*ServiceAccessHandler).Bootstrap))
	router.POST("/clusters/:id/service-access/sessions/:sessionId/close", current((*ServiceAccessHandler).Close))
}

func (h *ServiceAccessHandler) Config(c *gin.Context) {
	actor, cluster, ok := helmPlanActor(c)
	if !ok {
		return
	}
	if h.gateway == nil {
		c.JSON(200, gin.H{"code": 0, "data": service.ServiceAccessConfiguration{Enabled: false, Reason: service.ErrServiceAccessUnavailable.Error()}})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	if err := h.gateway.CheckClusterAccess(ctx, actor, cluster); err != nil {
		writeServiceAccessError(c, err)
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": h.gateway.Configuration()})
}
func (h *ServiceAccessHandler) Create(c *gin.Context) {
	actor, cluster, ok := helmPlanActor(c)
	if !ok {
		return
	}
	if !h.allowMutation(c) {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	var input service.ServiceAccessRequest
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(400, gin.H{"code": 400, "message": "无效的临时访问参数"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	result, err := h.gateway.Create(ctx, actor, cluster, input)
	if err != nil {
		writeServiceAccessError(c, err)
		return
	}
	c.JSON(201, gin.H{"code": 0, "data": result})
}
func (h *ServiceAccessHandler) Get(c *gin.Context) {
	actor, cluster, ok := helmPlanActor(c)
	if !ok {
		return
	}
	if h.gateway == nil {
		writeServiceAccessError(c, service.ErrServiceAccessUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	result, err := h.gateway.Get(ctx, actor, cluster, c.Param("sessionId"))
	if err != nil {
		writeServiceAccessError(c, err)
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": result})
}
func (h *ServiceAccessHandler) Bootstrap(c *gin.Context) {
	actor, cluster, ok := helmPlanActor(c)
	if !ok {
		return
	}
	if !h.allowMutation(c) {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	result, err := h.gateway.Bootstrap(ctx, actor, cluster, c.Param("sessionId"))
	if err != nil {
		writeServiceAccessError(c, err)
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": gin.H{"bootstrap": result}})
}
func (h *ServiceAccessHandler) Close(c *gin.Context) {
	actor, cluster, ok := helmPlanActor(c)
	if !ok {
		return
	}
	if !h.allowMutation(c) {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	result, err := h.gateway.CloseSession(ctx, actor, cluster, c.Param("sessionId"))
	if err != nil {
		writeServiceAccessError(c, err)
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": result})
}

func writeServiceAccessError(c *gin.Context, err error) {
	status, message := 422, "临时访问检查未通过"
	switch {
	case errors.Is(err, service.ErrServiceAccessUnavailable), errors.Is(err, service.ErrServiceAccessConfiguration):
		status, message = 503, err.Error()
	case errors.Is(err, service.ErrClusterAccessDenied):
		status, message = 403, "当前用户无权临时访问目标服务"
	case errors.Is(err, service.ErrServiceAccessTarget):
		status, message = 409, service.ErrServiceAccessTarget.Error()
	case errors.Is(err, service.ErrServiceAccessSession):
		status, message = 404, service.ErrServiceAccessSession.Error()
	case errors.Is(err, service.ErrServiceAccessConflict):
		status, message = 409, service.ErrServiceAccessConflict.Error()
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		status, message = 504, "临时访问请求超时或已取消"
	}
	c.JSON(status, gin.H{"code": status, "message": message})
}
