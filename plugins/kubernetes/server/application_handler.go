package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

type ApplicationHandler struct{ service *service.ApplicationService }

func RegisterApplicationRoutes(router *gin.RouterGroup, svc *service.ApplicationService) {
	RegisterApplicationRoutesWithProvider(router, func() *service.ApplicationService { return svc })
}
func RegisterApplicationRoutesWithProvider(router *gin.RouterGroup, provider func() *service.ApplicationService) {
	group := router.Group("/applications")
	group.Use(func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Header("Pragma", "no-cache")
		ctx, cancel := context.WithTimeout(c.Request.Context(), 40*time.Second)
		defer cancel()
		c.Request = c.Request.WithContext(ctx)
		var svc *service.ApplicationService
		if provider != nil {
			svc = provider()
		}
		if svc == nil {
			writeApplicationError(c, service.ErrApplicationUnavailable)
			c.Abort()
			return
		}
		c.Set("applicationService", svc)
		c.Next()
	})
	bind := func(fn func(*ApplicationHandler, *gin.Context)) gin.HandlerFunc {
		return func(c *gin.Context) {
			fn(&ApplicationHandler{c.MustGet("applicationService").(*service.ApplicationService)}, c)
		}
	}
	group.GET("", bind((*ApplicationHandler).List))
	group.POST("", bind((*ApplicationHandler).Create))
	group.GET("/:applicationId", bind((*ApplicationHandler).Get))
	group.PUT("/:applicationId", bind((*ApplicationHandler).Update))
	group.DELETE("/:applicationId", bind((*ApplicationHandler).Delete))
	group.GET("/:applicationId/bindings", bind((*ApplicationHandler).Bindings))
	group.POST("/:applicationId/bindings/preview", bind((*ApplicationHandler).Preview))
	group.POST("/:applicationId/bindings", bind((*ApplicationHandler).Bind))
	group.DELETE("/:applicationId/bindings/:bindingId", bind((*ApplicationHandler).Unbind))
	group.GET("/:applicationId/timeline", bind((*ApplicationHandler).Timeline))
	group.GET("/:applicationId/notes", bind((*ApplicationHandler).Notes))
	group.POST("/:applicationId/notes", bind((*ApplicationHandler).AddNote))
	group.DELETE("/:applicationId/notes/:noteId", bind((*ApplicationHandler).DeleteNote))
}
func writeApplicationError(c *gin.Context, err error) {
	status, message := 503, "应用数据暂不可用"
	var binding *service.ApplicationBindingError
	switch {
	case errors.Is(err, service.ErrApplicationInvalid):
		status, message = 422, "参数无效；时间窗口不得超过 24 小时，绑定必须包含完整目标身份"
	case errors.Is(err, service.ErrApplicationNotFound):
		status, message = 404, "应用或记录不存在"
	case errors.Is(err, service.ErrApplicationForbidden):
		status, message = 403, "当前主体不可访问应用"
	case errors.Is(err, service.ErrApplicationLimit):
		status, message = 409, "记录数量已达到上限"
	case errors.As(err, &binding):
		status, message = 409, "目标身份或权限已变化，请重新预览后绑定"
	}
	body := gin.H{"code": status, "message": message}
	if binding != nil {
		body["bindingStatus"] = binding.Status
	}
	c.JSON(status, body)
}
func applicationJSON(c *gin.Context, output interface{}) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(output); err != nil {
		writeApplicationError(c, service.ErrApplicationInvalid)
		return false
	}
	var extra interface{}
	if decoder.Decode(&extra) != io.EOF {
		writeApplicationError(c, service.ErrApplicationInvalid)
		return false
	}
	return true
}
func applicationReply(c *gin.Context, status int, value interface{}, err error) {
	if err != nil {
		writeApplicationError(c, err)
		return
	}
	c.JSON(status, gin.H{"code": 0, "data": value})
}
func (h *ApplicationHandler) List(c *gin.Context) {
	actor, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	items, truncated, err := h.service.List(c.Request.Context(), actor)
	applicationReply(c, 200, gin.H{"items": items, "truncated": truncated}, err)
}
func (h *ApplicationHandler) Get(c *gin.Context) {
	actor, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	value, err := h.service.Get(c.Request.Context(), actor, c.Param("applicationId"))
	applicationReply(c, 200, value, err)
}
func (h *ApplicationHandler) Create(c *gin.Context) {
	actor, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	var input service.ApplicationRequest
	if !applicationJSON(c, &input) {
		return
	}
	value, err := h.service.Create(c.Request.Context(), actor, input)
	applicationReply(c, 201, value, err)
}
func (h *ApplicationHandler) Update(c *gin.Context) {
	actor, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	var input service.ApplicationRequest
	if !applicationJSON(c, &input) {
		return
	}
	value, err := h.service.Update(c.Request.Context(), actor, c.Param("applicationId"), input)
	applicationReply(c, 200, value, err)
}
func (h *ApplicationHandler) Delete(c *gin.Context) {
	actor, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	err := h.service.Delete(c.Request.Context(), actor, c.Param("applicationId"))
	applicationReply(c, 200, gin.H{"deleted": err == nil, "externalResourcesChanged": false}, err)
}
func (h *ApplicationHandler) Bindings(c *gin.Context) {
	actor, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	items, err := h.service.Bindings(c.Request.Context(), actor, c.Param("applicationId"))
	applicationReply(c, 200, gin.H{"items": items}, err)
}
func (h *ApplicationHandler) Preview(c *gin.Context) {
	actor, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	var input service.ApplicationBindingRequest
	if !applicationJSON(c, &input) {
		return
	}
	value, err := h.service.PreviewBinding(c.Request.Context(), actor, c.Param("applicationId"), input)
	applicationReply(c, 200, value, err)
}
func (h *ApplicationHandler) Bind(c *gin.Context) {
	actor, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	var input service.ApplicationBindingRequest
	if !applicationJSON(c, &input) {
		return
	}
	value, err := h.service.Bind(c.Request.Context(), actor, c.Param("applicationId"), input)
	applicationReply(c, 201, value, err)
}
func (h *ApplicationHandler) Unbind(c *gin.Context) {
	actor, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	err := h.service.Unbind(c.Request.Context(), actor, c.Param("applicationId"), c.Param("bindingId"))
	applicationReply(c, 200, gin.H{"deleted": err == nil, "externalResourcesChanged": false}, err)
}
func (h *ApplicationHandler) Timeline(c *gin.Context) {
	actor, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	window, err := service.ParseEvidenceWindow(c.Query("from"), c.Query("to"), time.Now())
	if err != nil {
		writeApplicationError(c, err)
		return
	}
	value, err := h.service.Timeline(c.Request.Context(), actor, c.Param("applicationId"), window)
	applicationReply(c, 200, value, err)
}
func (h *ApplicationHandler) Notes(c *gin.Context) {
	actor, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	items, truncated, err := h.service.Notes(c.Request.Context(), actor, c.Param("applicationId"), nil)
	applicationReply(c, 200, gin.H{"items": items, "truncated": truncated, "notesAreUserStatements": true}, err)
}
func (h *ApplicationHandler) AddNote(c *gin.Context) {
	actor, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	var input service.ApplicationNoteRequest
	if !applicationJSON(c, &input) {
		return
	}
	value, err := h.service.AddNote(c.Request.Context(), actor, c.Param("applicationId"), input)
	applicationReply(c, 201, value, err)
}
func (h *ApplicationHandler) DeleteNote(c *gin.Context) {
	actor, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	err := h.service.DeleteNote(c.Request.Context(), actor, c.Param("applicationId"), c.Param("noteId"))
	applicationReply(c, 200, gin.H{"deleted": err == nil}, err)
}
