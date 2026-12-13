package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

type HelmPlanHandler struct {
	plans      *service.HelmPlanService
	operations *service.ResourceOperationService
}

func RegisterHelmPlanRoutes(router *gin.RouterGroup, plans *service.HelmPlanService, operations *service.ResourceOperationService) {
	handler := &HelmPlanHandler{plans, operations}
	router.POST("/clusters/:id/helm/plans", handler.Create)
	router.GET("/clusters/:id/helm/plans/:planId", handler.Get)
	router.POST("/clusters/:id/helm/operations", handler.Submit)
}

func helmPlanActor(c *gin.Context) (uint, uint, bool) {
	c.Header("Cache-Control", "no-store")
	actorID, ok := GetCurrentUserID(c)
	if !ok {
		return 0, 0, false
	}
	clusterID, ok := parseClusterIDParam(c, "id")
	return actorID, clusterID, ok
}

func (h *HelmPlanHandler) Create(c *gin.Context) {
	actorID, clusterID, ok := helmPlanActor(c)
	if !ok {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<20)
	var request service.HelmPlanRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(400, gin.H{"code": 400, "message": "请提供有效的 Helm 计划参数，Chart 压缩包最多 2 MiB"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 45*time.Second)
	defer cancel()
	preview, err := h.plans.Create(ctx, actorID, clusterID, request)
	if err != nil {
		writeHelmPlanError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"code": 0, "message": "计划预检查通过，确认资源差异后可提交", "data": preview})
}

func (h *HelmPlanHandler) Get(c *gin.Context) {
	actorID, clusterID, ok := helmPlanActor(c)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	preview, err := h.plans.Get(ctx, actorID, clusterID, c.Param("planId"))
	if err != nil {
		writeHelmPlanError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "data": preview})
}

func (h *HelmPlanHandler) Submit(c *gin.Context) {
	actorID, clusterID, ok := helmPlanActor(c)
	if !ok {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	var request service.HelmPlanSubmission
	if c.ShouldBindJSON(&request) != nil {
		c.JSON(400, gin.H{"code": 400, "message": "请提供计划标识、摘要和幂等键"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()
	input, err := h.plans.Submission(ctx, actorID, clusterID, request)
	if err != nil {
		writeHelmPlanError(c, err)
		return
	}
	operation, err := h.operations.Submit(ctx, input)
	if err != nil {
		writeHelmPlanError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"code": 0, "message": "任务已提交，可在操作记录中查看结果", "data": operation})
}

func writeHelmPlanError(c *gin.Context, err error) {
	status, message := http.StatusUnprocessableEntity, "Helm 计划检查未通过，请检查 Chart、Values、用户权限和目标状态；敏感原始错误不会返回"
	switch {
	case errors.Is(err, service.ErrHelmPlanKeyUnavailable):
		status, message = http.StatusServiceUnavailable, service.ErrHelmPlanKeyUnavailable.Error()
	case errors.Is(err, service.ErrClusterAccessDenied):
		status, message = http.StatusForbidden, "没有目标 Helm 变更所需的当前权限"
	case errors.Is(err, service.ErrHelmPlanRejected):
		status, message = http.StatusConflict, service.ErrHelmPlanRejected.Error()
	case errors.Is(err, service.ErrHelmChartUnsupported):
		message = service.ErrHelmChartUnsupported.Error()
	case errors.Is(err, service.ErrResourceOperationConflict), errors.Is(err, service.ErrResourceOperationTargetBusy):
		status, message = http.StatusConflict, err.Error()
	case errors.Is(err, service.ErrResourceOperationInvalid):
		status, message = http.StatusBadRequest, "操作参数或幂等键无效"
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		status, message = http.StatusGatewayTimeout, "Helm 预检查超时或请求取消，未提交执行任务"
	}
	c.JSON(status, gin.H{"code": status, "message": message})
}
