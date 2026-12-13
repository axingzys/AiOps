package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	"gorm.io/gorm"
	authv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

func storageDomainError(c *gin.Context, err error) bool {
	status, reason, message := 0, "", ""
	switch {
	case errors.Is(err, service.ErrStoragePlanRequired):
		status, reason, message = 428, "STORAGE_PLAN_REQUIRED", err.Error()
	case errors.Is(err, service.ErrStorageSnapshotInUse):
		status, reason, message = 409, "SOURCE_SNAPSHOT_BUSY", err.Error()
	case errors.Is(err, service.ErrStorageWriteDisabled):
		status, reason, message = 403, "FEATURE_DISABLED", err.Error()
	case errors.Is(err, service.ErrStoragePlanKeyUnavailable):
		status, reason, message = 503, "PLAN_KEY_UNAVAILABLE", err.Error()
	case errors.Is(err, service.ErrStoragePlanRejected):
		status, reason, message = 409, "PLAN_STALE", err.Error()
	case errors.Is(err, service.ErrStoragePlanConsumed):
		status, reason, message = 409, "PLAN_CONSUMED", err.Error()
	case errors.Is(err, service.ErrResourceOperationConflict):
		status, reason, message = 409, "IDEMPOTENCY_CONFLICT", err.Error()
	case errors.Is(err, service.ErrResourceOperationTargetBusy):
		status, reason, message = 409, "TARGET_BUSY", err.Error()
	case errors.Is(err, service.ErrClusterAccessDenied):
		status, reason, message = 403, "AUTHORIZATION_DENIED", "当前账号或资源权限不满足此操作"
	case errors.Is(err, service.ErrResourceOperationInvalid):
		status, reason, message = 400, "INVALID_QUERY", "请求结构或动作参数无效"
	case errors.Is(err, gorm.ErrRecordNotFound):
		status, reason, message = 404, "RESOURCE_NOT_FOUND", "目标计划或记录不存在或不可访问"
	}
	if status == 0 {
		return false
	}
	c.JSON(status, gin.H{"code": status, "reasonCode": reason, "message": message})
	return true
}
func (h *StorageWorkbenchV3Handler) planRequestActor(c *gin.Context) (uint, uint, *service.StoragePlanService, bool) {
	actor, ok := GetCurrentUserID(c)
	if !ok {
		return 0, 0, nil, false
	}
	cluster, e := strconv.ParseUint(c.Param("id"), 10, 32)
	if e != nil || cluster == 0 {
		c.JSON(400, gin.H{"code": 400, "message": "无效集群 ID"})
		return 0, 0, nil, false
	}
	plans := h.operations.StoragePlans()
	if plans == nil {
		c.JSON(503, gin.H{"code": 503, "reasonCode": "TASK_SERVICE_UNAVAILABLE", "message": "存储任务服务未就绪"})
		return 0, 0, nil, false
	}
	return actor, uint(cluster), plans, true
}
func storagePlanBind(c *gin.Context, value interface{}) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 20<<10)
	d := json.NewDecoder(c.Request.Body)
	d.DisallowUnknownFields()
	if d.Decode(value) != nil || d.Decode(new(interface{})) != io.EOF {
		c.JSON(400, gin.H{"code": 400, "message": "存储操作请求包含无效、未知或超限字段"})
		return false
	}
	return true
}
func (h *StorageWorkbenchV3Handler) GetCapabilities(c *gin.Context) {
	actor, cluster, plans, ok := h.planRequestActor(c)
	if !ok {
		return
	}
	data, err := plans.Capabilities(c.Request.Context(), actor, cluster, c.Query("namespace"), c.Query("name"))
	if err != nil {
		storageV3Error(c, err)
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": data})
}
func (h *StorageWorkbenchV3Handler) CreatePlan(c *gin.Context) {
	actor, cluster, plans, ok := h.planRequestActor(c)
	if !ok {
		return
	}
	var req service.StoragePlanRequest
	if !storagePlanBind(c, &req) {
		return
	}
	data, err := plans.Create(c.Request.Context(), actor, cluster, req)
	if err != nil {
		storageV3Error(c, err)
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": data})
}
func (h *StorageWorkbenchV3Handler) GetPlan(c *gin.Context) {
	actor, cluster, plans, ok := h.planRequestActor(c)
	if !ok {
		return
	}
	data, err := plans.Get(c.Request.Context(), actor, cluster, c.Param("planId"))
	if err != nil {
		storageV3Error(c, err)
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": data})
}
func (h *StorageWorkbenchV3Handler) SubmitPlan(c *gin.Context) {
	actor, cluster, plans, ok := h.planRequestActor(c)
	if !ok {
		return
	}
	var req struct {
		PlanID         string `json:"planId"`
		Hash           string `json:"hash"`
		IdempotencyKey string `json:"idempotencyKey"`
		Confirmation   string `json:"confirmation"`
		TargetName     string `json:"targetName"`
	}
	if !storagePlanBind(c, &req) {
		return
	}
	preview, err := plans.Get(c.Request.Context(), actor, cluster, req.PlanID)
	if err != nil {
		storageV3Error(c, err)
		return
	}
	if req.Confirmation != "I_REVIEWED_STORAGE_PLAN" || req.TargetName != preview.Target.Name {
		c.JSON(400, gin.H{"code": 400, "reasonCode": "CONFIRMATION_REQUIRED", "message": "请核对计划、输入目标名称并确认风险"})
		return
	}
	op, err := plans.Submit(c.Request.Context(), actor, cluster, req.PlanID, req.Hash, req.IdempotencyKey)
	if err != nil {
		storageV3Error(c, err)
		return
	}
	c.JSON(202, gin.H{"code": 0, "data": op})
}
func (h *StorageWorkbenchV3Handler) GetPolicies(c *gin.Context) {
	actor, cluster, plans, ok := h.planRequestActor(c)
	if !ok {
		return
	}
	status, err := plans.PolicyStatus(c.Request.Context(), actor, cluster)
	if err != nil {
		storageV3Error(c, err)
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": status})
}
func (h *StorageWorkbenchV3Handler) UpdatePolicy(c *gin.Context) {
	actor, cluster, plans, ok := h.planRequestActor(c)
	if !ok {
		return
	}
	var req struct {
		Action           string `json:"action"`
		Enabled          bool   `json:"enabled"`
		ExpectedRevision uint64 `json:"expectedRevision"`
	}
	if !storagePlanBind(c, &req) {
		return
	}
	policy, err := plans.UpdatePolicy(c.Request.Context(), actor, cluster, req.Action, req.Enabled, req.ExpectedRevision)
	if err != nil {
		storageV3Error(c, err)
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": policy})
}
func (h *StorageWorkbenchV3Handler) RetirePolicyInstance(c *gin.Context) {
	actor, cluster, plans, ok := h.planRequestActor(c)
	if !ok {
		return
	}
	var req struct {
		Acknowledgement string `json:"acknowledgement"`
	}
	if !storagePlanBind(c, &req) {
		return
	}
	if err := plans.RetireInstance(c.Request.Context(), actor, cluster, c.Param("instanceId"), req.Acknowledgement); err != nil {
		storageV3Error(c, err)
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": gin.H{"retired": true}})
}

// Compatibility writes cannot bypass the storage plan/action domain. Ordinary
// metadata edits continue through the guarded generic YAML endpoint.
func (h *ResourceHandler) legacyStorageWriteMigration(c *gin.Context, kind, verb string) bool {
	actor, ok := GetCurrentUserID(c)
	if !ok {
		return true
	}
	raw := c.Query("clusterId")
	if raw == "" {
		raw = c.Param("id")
	}
	id, e := strconv.ParseUint(raw, 10, 32)
	if e != nil || id == 0 {
		c.JSON(400, gin.H{"code": 400, "message": "无效集群 ID"})
		return true
	}
	if h.clusterService == nil {
		c.JSON(503, gin.H{"code": 503, "message": "集群服务未就绪"})
		return true
	}
	cfg, e := h.clusterService.GetRESTConfigForUser(c.Request.Context(), uint(id), actor)
	if e != nil {
		storageV3Error(c, e)
		return true
	}
	k, e := kubernetes.NewForConfig(cfg)
	if e != nil {
		storageV3Error(c, e)
		return true
	}
	gvr, ns, _ := service.StorageKindResource(kind)
	namespace := ""
	if ns {
		namespace = c.Param("namespace")
	}
	r, e := k.AuthorizationV1().SelfSubjectAccessReviews().Create(c.Request.Context(), &authv1.SelfSubjectAccessReview{Spec: authv1.SelfSubjectAccessReviewSpec{ResourceAttributes: &authv1.ResourceAttributes{Group: gvr.Group, Version: gvr.Version, Resource: gvr.Resource, Namespace: namespace, Name: c.Param("name"), Verb: verb}}}, metav1.CreateOptions{})
	if e != nil {
		storageV3Error(c, e)
		return true
	}
	if !r.Status.Allowed || r.Status.Denied || r.Status.EvaluationError != "" {
		storageDomainError(c, service.ErrClusterAccessDenied)
		return true
	}
	c.JSON(428, gin.H{"code": 428, "reasonCode": "STORAGE_PLAN_REQUIRED", "message": "直接存储变更已迁移；创建/扩容请使用存储计划和任务，标签/注解请使用受控通用 YAML 元数据更新。首版不开放 PV 创建、PVC/PV/SC 删除或其他规格变更。", "data": gin.H{"planEndpoint": "/api/v1/plugins/kubernetes/clusters/" + raw + "/storage/v3/plans"}})
	return true
}

func (h *StorageWorkbenchV3Handler) GetOperationVerification(c *gin.Context) {
	actor, cluster, plans, ok := h.planRequestActor(c)
	if !ok {
		return
	}
	result, err := plans.VerificationContext(c.Request.Context(), actor, cluster, c.Param("operationId"))
	if err != nil {
		storageV3Error(c, err)
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": result})
}

func (h *StorageWorkbenchV3Handler) ReconcileSnapshotUse(c *gin.Context) {
	actor, cluster, plans, ok := h.planRequestActor(c)
	if !ok {
		return
	}
	status, err := plans.ReconcileOwnSnapshotUse(c.Request.Context(), actor, cluster, c.Param("operationId"))
	if err != nil {
		storageV3Error(c, err)
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": status})
}
func (h *StorageWorkbenchV3Handler) ReleaseSnapshotUse(c *gin.Context) {
	actor, cluster, plans, ok := h.planRequestActor(c)
	if !ok {
		return
	}
	var req service.ResourceOperationResolutionRequest
	if !storagePlanBind(c, &req) {
		return
	}
	if err := plans.ReleaseSnapshotUse(c.Request.Context(), actor, cluster, c.Param("operationId"), req); err != nil {
		storageV3Error(c, err)
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": gin.H{"released": true}})
}
