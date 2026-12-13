package server

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	"gorm.io/gorm"
)

func writeResourceOperationError(c *gin.Context, err error) {
	status := http.StatusServiceUnavailable
	message := "任务服务暂时不可用"
	switch {
	case errors.Is(err, service.ErrClusterAccessDenied):
		status = http.StatusForbidden
		message = "当前无权访问目标资源"
	case errors.Is(err, gorm.ErrRecordNotFound):
		status = http.StatusNotFound
		message = "任务不存在"
	case errors.Is(err, service.ErrResourceOperationConflict), errors.Is(err, service.ErrResourceOperationTargetBusy), errors.Is(err, service.ErrResourceOperationNotUncertain):
		status = http.StatusConflict
		message = err.Error()
	case errors.Is(err, service.ErrResourceOperationInvalid):
		status = http.StatusBadRequest
		message = "任务参数无效"
	}
	c.JSON(status, gin.H{"code": status, "message": message})
}

func operationRequestID(c *gin.Context) (string, bool) {
	id := c.Param("id")
	if _, err := uuid.Parse(id); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "任务ID无效"})
		return "", false
	}
	return id, true
}

// RegisterResourceOperationRoutes uses the same service instance as domain
// submit handlers and the plugin-owned worker. No generic raw-payload submit API.
func RegisterResourceOperationRoutes(router *gin.RouterGroup, operations *service.ResourceOperationService) {
	router.POST("/resource-operations/:id/resolve", func(c *gin.Context) {
		actor, ok := GetCurrentUserID(c)
		if !ok {
			return
		}
		id, ok := operationRequestID(c)
		if !ok {
			return
		}
		var req service.ResourceOperationResolutionRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(400, gin.H{"code": 400, "message": "必须提交人工核实声明及资源身份记录"})
			return
		}
		op, err := operations.Resolve(c.Request.Context(), actor, id, req)
		if err != nil {
			writeResourceOperationError(c, err)
			return
		}
		c.JSON(200, gin.H{"code": 0, "data": op})
	})
	router.GET("/resource-operations", func(c *gin.Context) {
		actor, ok := GetCurrentUserID(c)
		if !ok {
			return
		}
		limit := 50
		if raw := c.Query("limit"); raw != "" {
			parsed, err := strconv.Atoi(raw)
			if err != nil || parsed < 1 || parsed > 100 {
				c.JSON(400, gin.H{"code": 400, "message": "limit须为1到100"})
				return
			}
			limit = parsed
		}
		items, err := operations.List(c.Request.Context(), actor, limit)
		if err != nil {
			writeResourceOperationError(c, err)
			return
		}
		c.JSON(200, gin.H{"code": 0, "data": gin.H{"items": items}})
	})
	router.GET("/resource-operations/:id", func(c *gin.Context) {
		actor, ok := GetCurrentUserID(c)
		if !ok {
			return
		}
		id, ok := operationRequestID(c)
		if !ok {
			return
		}
		op, err := operations.Get(c.Request.Context(), actor, id)
		if err != nil {
			writeResourceOperationError(c, err)
			return
		}
		c.JSON(200, gin.H{"code": 0, "data": op})
	})
	router.GET("/resource-operations/:id/events", func(c *gin.Context) {
		actor, ok := GetCurrentUserID(c)
		if !ok {
			return
		}
		id, ok := operationRequestID(c)
		if !ok {
			return
		}
		after := uint64(0)
		if raw := c.Query("after"); raw != "" {
			parsed, err := strconv.ParseUint(raw, 10, 64)
			if err != nil {
				c.JSON(400, gin.H{"code": 400, "message": "after须为非负序号"})
				return
			}
			after = parsed
		}
		items, err := operations.Events(c.Request.Context(), actor, id, after)
		if err != nil {
			writeResourceOperationError(c, err)
			return
		}
		c.JSON(200, gin.H{"code": 0, "data": gin.H{"items": items}})
	})
	router.POST("/resource-operations/:id/cancel", func(c *gin.Context) {
		actor, ok := GetCurrentUserID(c)
		if !ok {
			return
		}
		id, ok := operationRequestID(c)
		if !ok {
			return
		}
		op, err := operations.Cancel(c.Request.Context(), actor, id)
		if err != nil {
			writeResourceOperationError(c, err)
			return
		}
		c.JSON(200, gin.H{"code": 0, "data": op})
	})
}

func RegisterInspectionBatchRoutes(router *gin.RouterGroup, operations *service.ResourceOperationService, inspections *service.InspectionService) {
	router.POST("/inspection-batches", func(c *gin.Context) {
		actor, ok := GetCurrentUserID(c)
		if !ok {
			return
		}
		var req service.InspectionBatchRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(400, gin.H{"code": 400, "message": "批次参数无效"})
			return
		}
		batch, err := inspections.StartInspectionBatch(c.Request.Context(), operations, actor, req)
		if err != nil {
			writeResourceOperationError(c, err)
			return
		}
		c.JSON(202, gin.H{"code": 0, "data": batch})
	})
	router.GET("/inspection-batches/:id", func(c *gin.Context) {
		actor, ok := GetCurrentUserID(c)
		if !ok {
			return
		}
		id, ok := operationRequestID(c)
		if !ok {
			return
		}
		batch, err := inspections.GetInspectionBatch(c.Request.Context(), operations, actor, id)
		if err != nil {
			writeResourceOperationError(c, err)
			return
		}
		c.JSON(200, gin.H{"code": 0, "data": batch})
	})
}
