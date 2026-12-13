// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/ydcloud-dy/opshub/pkg/response"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	k8sservice "github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

const maximumCapabilityIntegrationRequestBytes int64 = 1 << 20

type capabilityIntegrationUseCase interface {
	Test(context.Context, k8sservice.CapabilityIntegrationTestRequest) (k8sservice.CapabilityIntegrationTestReceiptPayload, error)
	Create(context.Context, k8sservice.CapabilityIntegrationMutationRequest) (k8sservice.CapabilityIntegrationMutationResult, error)
	Update(context.Context, k8sservice.CapabilityIntegrationMutationRequest) (k8sservice.CapabilityIntegrationMutationResult, error)
	Rebind(context.Context, k8sservice.CapabilityIntegrationMutationRequest) (k8sservice.CapabilityIntegrationMutationResult, error)
	Unbind(context.Context, k8sservice.CapabilityIntegrationMutationRequest) (k8sservice.CapabilityIntegrationMutationResult, error)
}

// CapabilityIntegrationHandler deliberately owns no default write wiring. The
// caller must inject a service whose kind cluster/integration allowlist,
// product RBAC, executor SAR, SecretRef resolver and driver registry are all
// configured. Passing nil therefore leaves every mutation fail-closed.
type CapabilityIntegrationHandler struct {
	integrations       capabilityIntegrationUseCase
	checkClusterAccess func(context.Context, uint, uint) error
	now                func() time.Time
}

func NewCapabilityIntegrationHandler(db *gorm.DB, integrations *k8sservice.CapabilityIntegrationService) *CapabilityIntegrationHandler {
	return &CapabilityIntegrationHandler{
		integrations: integrations,
		checkClusterAccess: func(ctx context.Context, clusterID, userID uint) error {
			return checkCapabilityV2ClusterReadAccess(ctx, db, clusterID, userID)
		},
		now: func() time.Time { return time.Now().UTC() },
	}
}

func newCapabilityIntegrationHandlerForTest(
	integrations capabilityIntegrationUseCase,
	checkClusterAccess func(context.Context, uint, uint) error,
	now func() time.Time,
) *CapabilityIntegrationHandler {
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	return &CapabilityIntegrationHandler{integrations: integrations, checkClusterAccess: checkClusterAccess, now: now}
}

// TestConnection handles POST /clusters/:clusterId/integration-tests.
func (handler *CapabilityIntegrationHandler) TestConnection(c *gin.Context) {
	clusterID, actorID, ok := handler.authorize(c)
	if !ok {
		return
	}
	request, err := decodeCapabilityIntegrationTestRequest(c)
	if err != nil {
		writeCapabilityIntegrationDecodeError(c, err)
		return
	}
	handler.runConnectionTest(c, clusterID, actorID, request)
}

// TestExisting handles POST /clusters/:clusterId/integrations/:integrationKey/actions/test.
func (handler *CapabilityIntegrationHandler) TestExisting(c *gin.Context) {
	clusterID, actorID, ok := handler.authorize(c)
	if !ok {
		return
	}
	integrationKey, ok := requireCapabilityV2Key(c, "integrationKey", "INTEGRATION_NOT_FOUND", "未找到该集成")
	if !ok {
		return
	}
	request, err := decodeCapabilityIntegrationTestRequest(c)
	if err != nil {
		writeCapabilityIntegrationDecodeError(c, err)
		return
	}
	if request.IntegrationKey != "" && strings.ToLower(strings.TrimSpace(request.IntegrationKey)) != integrationKey {
		writeCapabilityIntegrationError(c, k8sservice.ErrCapabilityIntegrationInvalid)
		return
	}
	request.IntegrationKey = integrationKey
	handler.runConnectionTest(c, clusterID, actorID, request)
}

func (handler *CapabilityIntegrationHandler) runConnectionTest(
	c *gin.Context,
	clusterID, actorID uint,
	request k8sservice.CapabilityIntegrationTestRequest,
) {
	if handler.integrations == nil {
		writeCapabilityIntegrationError(c, k8sservice.ErrCapabilityIntegrationDisabled)
		return
	}
	idempotencyKey, ok := requireCapabilityIntegrationIdempotency(c)
	if !ok {
		return
	}
	request.ClusterID = uint64(clusterID)
	request.ActorID = uint64(actorID)
	request.ActorName = capabilityIntegrationActorName(c, actorID)
	request.IdempotencyKey = idempotencyKey
	payload, err := handler.integrations.Test(c.Request.Context(), request)
	if err != nil {
		writeCapabilityIntegrationError(c, err)
		return
	}
	status := http.StatusCreated
	if payload.Replayed {
		status = http.StatusOK
	}
	setCapabilityIntegrationHeaders(c)
	c.JSON(status, response.Response{Code: 0, Message: "success", Data: payload, Timestamp: handler.now().Unix()})
}

// Create handles POST /clusters/:clusterId/integrations.
func (handler *CapabilityIntegrationHandler) Create(c *gin.Context) {
	handler.runMutation(c, k8sservice.CapabilityIntegrationIntentCreate, "", handler.integrationsCreate)
}

// Update handles PATCH /clusters/:clusterId/integrations/:integrationKey.
func (handler *CapabilityIntegrationHandler) Update(c *gin.Context) {
	handler.runMutation(c, k8sservice.CapabilityIntegrationIntentUpdate, "integrationKey", handler.integrationsUpdate)
}

// Rebind is registered by an explicit kind overlay when the rebind action is
// exposed. It retains the existing binding UID.
func (handler *CapabilityIntegrationHandler) Rebind(c *gin.Context) {
	handler.runMutation(c, k8sservice.CapabilityIntegrationIntentRebind, "integrationKey", handler.integrationsRebind)
}

// Unbind handles DELETE /clusters/:clusterId/integrations/:integrationKey.
func (handler *CapabilityIntegrationHandler) Unbind(c *gin.Context) {
	clusterID, actorID, ok := handler.authorize(c)
	if !ok {
		return
	}
	integrationKey, ok := requireCapabilityV2Key(c, "integrationKey", "INTEGRATION_NOT_FOUND", "未找到该集成")
	if !ok {
		return
	}
	idempotencyKey, ok := requireCapabilityIntegrationIdempotency(c)
	if !ok {
		return
	}
	etag, ok := requireCapabilityIntegrationIfMatch(c)
	if !ok {
		return
	}
	if !requireCapabilityIntegrationEmptyBody(c) {
		return
	}
	if handler.integrations == nil {
		writeCapabilityIntegrationError(c, k8sservice.ErrCapabilityIntegrationDisabled)
		return
	}
	request := k8sservice.CapabilityIntegrationMutationRequest{
		ClusterID: uint64(clusterID), ActorID: uint64(actorID), ActorName: capabilityIntegrationActorName(c, actorID),
		IdempotencyKey: idempotencyKey, IntegrationKey: integrationKey, IfMatch: etag,
		RequestID: capabilityIntegrationRequestID(c), TraceID: capabilityIntegrationTraceID(c),
	}
	result, err := handler.integrations.Unbind(c.Request.Context(), request)
	if err != nil {
		writeCapabilityIntegrationError(c, err)
		return
	}
	handler.writeMutation(c, http.StatusOK, result)
}

type capabilityIntegrationMutationCall func(context.Context, k8sservice.CapabilityIntegrationMutationRequest) (k8sservice.CapabilityIntegrationMutationResult, error)

func (handler *CapabilityIntegrationHandler) runMutation(
	c *gin.Context,
	intent k8sservice.CapabilityIntegrationIntent,
	routeKeyParam string,
	call capabilityIntegrationMutationCall,
) {
	clusterID, actorID, ok := handler.authorize(c)
	if !ok {
		return
	}
	routeKey := ""
	if routeKeyParam != "" {
		routeKey, ok = requireCapabilityV2Key(c, routeKeyParam, "INTEGRATION_NOT_FOUND", "未找到该集成")
		if !ok {
			return
		}
	}
	idempotencyKey, ok := requireCapabilityIntegrationIdempotency(c)
	if !ok {
		return
	}
	ifNoneMatch := false
	ifMatch := ""
	if intent == k8sservice.CapabilityIntegrationIntentCreate {
		if !requireCapabilityIntegrationIfNoneMatch(c) {
			return
		}
		ifNoneMatch = true
	} else {
		ifMatch, ok = requireCapabilityIntegrationIfMatch(c)
		if !ok {
			return
		}
	}
	request, err := decodeCapabilityIntegrationMutationRequest(c)
	if err != nil {
		writeCapabilityIntegrationDecodeError(c, err)
		return
	}
	if routeKey != "" {
		if request.IntegrationKey != "" && strings.ToLower(strings.TrimSpace(request.IntegrationKey)) != routeKey {
			writeCapabilityIntegrationError(c, k8sservice.ErrCapabilityIntegrationInvalid)
			return
		}
		request.IntegrationKey = routeKey
	}
	if strings.TrimSpace(request.IntegrationKey) == "" {
		writeCapabilityIntegrationError(c, k8sservice.ErrCapabilityIntegrationInvalid)
		return
	}
	request.ClusterID = uint64(clusterID)
	request.ActorID = uint64(actorID)
	request.ActorName = capabilityIntegrationActorName(c, actorID)
	request.IdempotencyKey = idempotencyKey
	request.RequestID = capabilityIntegrationRequestID(c)
	request.TraceID = capabilityIntegrationTraceID(c)
	request.Intent = intent
	request.IfNoneMatch = ifNoneMatch
	request.IfMatch = ifMatch
	if handler.integrations == nil || call == nil {
		writeCapabilityIntegrationError(c, k8sservice.ErrCapabilityIntegrationDisabled)
		return
	}
	result, err := call(c.Request.Context(), request)
	if err != nil {
		writeCapabilityIntegrationError(c, err)
		return
	}
	status := http.StatusOK
	if intent == k8sservice.CapabilityIntegrationIntentCreate {
		status = http.StatusCreated
	}
	handler.writeMutation(c, status, result)
}

func (handler *CapabilityIntegrationHandler) integrationsCreate(ctx context.Context, request k8sservice.CapabilityIntegrationMutationRequest) (k8sservice.CapabilityIntegrationMutationResult, error) {
	return handler.integrations.Create(ctx, request)
}

func (handler *CapabilityIntegrationHandler) integrationsUpdate(ctx context.Context, request k8sservice.CapabilityIntegrationMutationRequest) (k8sservice.CapabilityIntegrationMutationResult, error) {
	return handler.integrations.Update(ctx, request)
}

func (handler *CapabilityIntegrationHandler) integrationsRebind(ctx context.Context, request k8sservice.CapabilityIntegrationMutationRequest) (k8sservice.CapabilityIntegrationMutationResult, error) {
	return handler.integrations.Rebind(ctx, request)
}

func (handler *CapabilityIntegrationHandler) writeMutation(c *gin.Context, status int, result k8sservice.CapabilityIntegrationMutationResult) {
	setCapabilityIntegrationHeaders(c)
	setCapabilityV2ETag(c, result.Payload.Binding.ETag)
	c.JSON(status, response.Response{Code: 0, Message: "success", Data: result.Payload, Timestamp: handler.now().Unix()})
}

func (handler *CapabilityIntegrationHandler) authorize(c *gin.Context) (uint, uint, bool) {
	setCapabilityIntegrationHeaders(c)
	clusterValue := strings.TrimSpace(c.Param("clusterId"))
	if clusterValue == "" {
		clusterValue = strings.TrimSpace(c.Param("id"))
	}
	parsed, ok := parseCapabilityV2ClusterIDValue(c, clusterValue)
	if !ok {
		return 0, 0, false
	}
	actorID, ok := GetCurrentUserID(c)
	if !ok {
		return 0, 0, false
	}
	if handler == nil || handler.checkClusterAccess == nil {
		writeCapabilityV2Error(c, http.StatusServiceUnavailable, "CLUSTER_ACCESS_UNAVAILABLE", "暂时无法验证集群权限", nil)
		return 0, 0, false
	}
	if err := handler.checkClusterAccess(c.Request.Context(), parsed, actorID); err != nil {
		writeCapabilityV2ClusterAccessError(c, err)
		return 0, 0, false
	}
	return parsed, actorID, true
}

func decodeCapabilityIntegrationTestRequest(c *gin.Context) (k8sservice.CapabilityIntegrationTestRequest, error) {
	var wire capabilityIntegrationTestTransport
	if err := decodeCapabilityIntegrationJSONBody(c, &wire); err != nil {
		return k8sservice.CapabilityIntegrationTestRequest{}, err
	}
	return wire.domain()
}

func decodeCapabilityIntegrationMutationRequest(c *gin.Context) (k8sservice.CapabilityIntegrationMutationRequest, error) {
	var wire capabilityIntegrationMutationTransport
	if err := decodeCapabilityIntegrationJSONBody(c, &wire); err != nil {
		return k8sservice.CapabilityIntegrationMutationRequest{}, err
	}
	return wire.domain()
}

func decodeCapabilityIntegrationJSONBody(c *gin.Context, target any) error {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maximumCapabilityIntegrationRequestBytes)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return errors.New("integration request must contain exactly one JSON object")
	}
	return nil
}

func requireCapabilityIntegrationEmptyBody(c *gin.Context) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1)
	data, err := io.ReadAll(c.Request.Body)
	if err != nil {
		writeCapabilityIntegrationDecodeError(c, err)
		return false
	}
	if strings.TrimSpace(string(data)) != "" {
		writeCapabilityIntegrationError(c, k8sservice.ErrCapabilityIntegrationInvalid)
		return false
	}
	return true
}

func requireCapabilityIntegrationIdempotency(c *gin.Context) (string, bool) {
	value := strings.TrimSpace(c.GetHeader("Idempotency-Key"))
	if capability.ValidateIdempotencyKey(value) != nil {
		writeCapabilityV2Error(c, http.StatusBadRequest, "INVALID_IDEMPOTENCY_KEY", "Idempotency-Key 无效或缺失", nil)
		return "", false
	}
	return value, true
}

func requireCapabilityIntegrationIfNoneMatch(c *gin.Context) bool {
	if strings.TrimSpace(c.GetHeader("If-Match")) != "" {
		writeCapabilityIntegrationError(c, k8sservice.ErrCapabilityIntegrationInvalidETag)
		return false
	}
	value := strings.TrimSpace(c.GetHeader("If-None-Match"))
	if value == "" {
		writeCapabilityIntegrationError(c, k8sservice.ErrCapabilityIntegrationETagRequired)
		return false
	}
	if value != "*" {
		writeCapabilityIntegrationError(c, k8sservice.ErrCapabilityIntegrationInvalidETag)
		return false
	}
	return true
}

func requireCapabilityIntegrationIfMatch(c *gin.Context) (string, bool) {
	if strings.TrimSpace(c.GetHeader("If-None-Match")) != "" {
		writeCapabilityIntegrationError(c, k8sservice.ErrCapabilityIntegrationInvalidETag)
		return "", false
	}
	header := strings.TrimSpace(c.GetHeader("If-Match"))
	if header == "" {
		writeCapabilityIntegrationError(c, k8sservice.ErrCapabilityIntegrationETagRequired)
		return "", false
	}
	value, err := capability.ParseIfMatch(header)
	if err != nil {
		writeCapabilityIntegrationError(c, k8sservice.ErrCapabilityIntegrationInvalidETag)
		return "", false
	}
	return value, true
}

func writeCapabilityIntegrationDecodeError(c *gin.Context, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeCapabilityV2Error(c, http.StatusRequestEntityTooLarge, "INTEGRATION_REQUEST_TOO_LARGE", "集成请求超过大小限制", nil)
		return
	}
	writeCapabilityIntegrationError(c, k8sservice.ErrCapabilityIntegrationInvalid)
}

func writeCapabilityIntegrationError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, k8sservice.ErrCapabilityIntegrationDisabled):
		writeCapabilityV2Error(c, http.StatusForbidden, "MANAGED_WRITES_DISABLED", "集成写操作仅对隔离 kind 集群的允许集成开放", nil)
	case errors.Is(err, k8sservice.ErrCapabilityIntegrationInlineSecret):
		writeCapabilityV2Error(c, http.StatusBadRequest, "INLINE_SECRET_MATERIAL_FORBIDDEN", "配置中不得包含 Secret 明文，请使用 SecretRef", nil)
	case errors.Is(err, k8sservice.ErrCapabilityIntegrationInvalid):
		writeCapabilityV2Error(c, http.StatusBadRequest, "INVALID_INTEGRATION_REQUEST", "集成请求无效", nil)
	case errors.Is(err, k8sservice.ErrCapabilityIntegrationIdempotencyConflict):
		writeCapabilityV2Error(c, http.StatusConflict, "IDEMPOTENCY_KEY_REUSED", "Idempotency-Key 已用于不同的集成请求", nil)
	case errors.Is(err, k8sservice.ErrCapabilityIntegrationETagRequired):
		writeCapabilityV2Error(c, http.StatusPreconditionRequired, "ETAG_REQUIRED", "该操作需要资源版本前置条件", nil)
	case errors.Is(err, k8sservice.ErrCapabilityIntegrationInvalidETag):
		writeCapabilityV2Error(c, http.StatusBadRequest, "INVALID_ETAG", "资源版本 Header 格式无效", nil)
	case errors.Is(err, k8sservice.ErrCapabilityIntegrationETagMismatch):
		writeCapabilityV2Error(c, http.StatusPreconditionFailed, "ETAG_MISMATCH", "资源版本已变化，请刷新后重试", nil)
	case errors.Is(err, k8sservice.ErrCapabilityIntegrationResourceExists):
		writeCapabilityV2Error(c, http.StatusPreconditionFailed, "RESOURCE_ALREADY_EXISTS", "该集成身份已经存在", nil)
	case errors.Is(err, k8sservice.ErrCapabilityIntegrationTestRequired):
		writeCapabilityV2Error(c, http.StatusPreconditionRequired, "INTEGRATION_TEST_REQUIRED", "保存前必须先完成连接测试", nil)
	case errors.Is(err, k8sservice.ErrCapabilityIntegrationTestNotFound), errors.Is(err, gorm.ErrRecordNotFound):
		writeCapabilityV2Error(c, http.StatusNotFound, "INTEGRATION_TEST_NOT_FOUND", "未找到该连接测试票据", nil)
	case errors.Is(err, k8sservice.ErrCapabilityIntegrationTestExpired):
		writeCapabilityV2Error(c, http.StatusPreconditionFailed, "INTEGRATION_TEST_EXPIRED", "连接测试已过期，请重新测试", nil)
	case errors.Is(err, k8sservice.ErrCapabilityIntegrationTestRequestChanged):
		writeCapabilityV2Error(c, http.StatusPreconditionFailed, "INTEGRATION_TEST_REQUEST_CHANGED", "集成配置已变化，请重新测试", nil)
	case errors.Is(err, k8sservice.ErrCapabilityIntegrationTestBaseChanged):
		writeCapabilityV2Error(c, http.StatusPreconditionFailed, "INTEGRATION_TEST_BASE_CHANGED", "集成基线已变化，请刷新并重新测试", nil)
	case errors.Is(err, k8sservice.ErrCapabilityIntegrationTestAlreadyConsumed):
		writeCapabilityV2Error(c, http.StatusConflict, "INTEGRATION_TEST_ALREADY_CONSUMED", "连接测试票据已被另一请求消费", nil)
	case errors.Is(err, k8sservice.ErrCapabilityIntegrationAlreadyBound):
		writeCapabilityV2Error(c, http.StatusConflict, "INTEGRATION_ALREADY_BOUND", "该集成已经绑定", nil)
	case errors.Is(err, k8sservice.ErrCapabilityIntegrationNotBound):
		writeCapabilityV2Error(c, http.StatusConflict, "INTEGRATION_NOT_BOUND", "该集成当前未绑定", nil)
	case errors.Is(err, capability.ErrProductAccessDenied), errors.Is(err, capability.ErrKubernetesAccessDenied):
		writeCapabilityV2Error(c, http.StatusForbidden, "INTEGRATION_ACCESS_DENIED", "当前 Actor 或 Executor 无权执行该集成操作", nil)
	case errors.Is(err, k8sservice.ErrCapabilityIntegrationDriverUnavailable):
		writeCapabilityV2Error(c, http.StatusServiceUnavailable, "INTEGRATION_DRIVER_UNAVAILABLE", "集成驱动暂时不可用", nil)
	case errors.Is(err, k8sservice.ErrCapabilityIntegrationTestFailed):
		writeCapabilityV2Error(c, http.StatusUnprocessableEntity, "INTEGRATION_TEST_FAILED", "连接测试失败，请检查地址、TLS 和凭据引用", nil)
	case errors.Is(err, k8sservice.ErrCapabilityIntegrationReceiptUnsafe):
		writeCapabilityV2Error(c, http.StatusServiceUnavailable, "INTEGRATION_RECEIPT_UNSAFE", "连接测试票据无法安全使用", nil)
	default:
		writeCapabilityV2Error(c, http.StatusServiceUnavailable, "INTEGRATION_UNAVAILABLE", "集成服务暂时不可用", nil)
	}
}

func capabilityIntegrationActorName(c *gin.Context, actorID uint) string {
	for _, key := range []string{"username", "user_name", "display_name"} {
		if value, exists := c.Get(key); exists {
			if name, ok := value.(string); ok && strings.TrimSpace(name) != "" {
				return strings.TrimSpace(name)
			}
		}
	}
	return strconv.FormatUint(uint64(actorID), 10)
}

func capabilityIntegrationRequestID(c *gin.Context) string {
	return strings.TrimSpace(c.GetHeader("X-Request-ID"))
}

func capabilityIntegrationTraceID(c *gin.Context) *string {
	value := strings.TrimSpace(c.GetHeader("X-Trace-ID"))
	if value == "" {
		return nil
	}
	return &value
}

func setCapabilityIntegrationHeaders(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	c.Header("X-Content-Type-Options", "nosniff")
}
