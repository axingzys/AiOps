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
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/lifecycle"
	k8sservice "github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

const maximumCapabilityPreflightRequestBytes int64 = 1 << 20

type capabilityPreflightUseCase interface {
	Create(context.Context, k8sservice.CapabilityPreflightCreateRequest) (k8sservice.CapabilityPreflightReceipt, error)
	GetResourceChanges(context.Context, uint64, uint64, string) (k8sservice.CapabilityPreflightResourceChangesPayload, error)
	GetRenderedManifest(context.Context, uint64, uint64, string) (k8sservice.CapabilityPreflightRenderedManifestPayload, error)
}

// CapabilityPreflightHandler has no route-registration or worker side effects.
// The kind overlay must construct a service with its explicit write allowlist.
type CapabilityPreflightHandler struct {
	preflights         capabilityPreflightUseCase
	checkClusterAccess func(context.Context, uint, uint) error
	now                func() time.Time
}

func NewCapabilityPreflightHandler(db *gorm.DB, preflights *k8sservice.CapabilityPreflightService) *CapabilityPreflightHandler {
	return &CapabilityPreflightHandler{
		preflights: preflights,
		checkClusterAccess: func(ctx context.Context, clusterID, userID uint) error {
			return checkCapabilityV2ClusterReadAccess(ctx, db, clusterID, userID)
		},
		now: func() time.Time { return time.Now().UTC() },
	}
}

func newCapabilityPreflightHandlerForTest(
	preflights capabilityPreflightUseCase,
	checkClusterAccess func(context.Context, uint, uint) error,
	now func() time.Time,
) *CapabilityPreflightHandler {
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	return &CapabilityPreflightHandler{preflights: preflights, checkClusterAccess: checkClusterAccess, now: now}
}

func (handler *CapabilityPreflightHandler) Create(c *gin.Context) {
	clusterID, actorID, ok := handler.authorize(c)
	if !ok {
		return
	}
	idempotencyKey := strings.TrimSpace(c.GetHeader("Idempotency-Key"))
	if capability.ValidateIdempotencyKey(idempotencyKey) != nil {
		writeCapabilityPreflightError(c, k8sservice.ErrCapabilityPreflightInvalid)
		return
	}
	intent, err := decodeCapabilityPreflightIntent(c)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeCapabilityV2Error(c, http.StatusRequestEntityTooLarge, "PREFLIGHT_REQUEST_TOO_LARGE", "预检请求超过大小限制", nil)
			return
		}
		writeCapabilityPreflightError(c, k8sservice.ErrCapabilityPreflightInvalid)
		return
	}
	if handler.preflights == nil {
		writeCapabilityPreflightError(c, k8sservice.ErrCapabilityPreflightDisabled)
		return
	}
	receipt, err := handler.preflights.Create(c.Request.Context(), k8sservice.CapabilityPreflightCreateRequest{
		ClusterID: uint64(clusterID), ActorID: uint64(actorID), ActorName: capabilityPreflightActorName(c, actorID),
		IdempotencyKey: idempotencyKey, Intent: intent,
	})
	if err != nil {
		writeCapabilityPreflightError(c, err)
		return
	}
	status := http.StatusCreated
	if receipt.Replayed {
		status = http.StatusOK
	}
	setCapabilityPreflightHeaders(c)
	c.JSON(status, response.Response{Code: 0, Message: "success", Data: receipt, Timestamp: handler.now().Unix()})
}

func (handler *CapabilityPreflightHandler) GetResourceChanges(c *gin.Context) {
	clusterID, actorID, ok := handler.authorize(c)
	if !ok {
		return
	}
	if handler.preflights == nil {
		writeCapabilityPreflightError(c, k8sservice.ErrCapabilityPreflightDisabled)
		return
	}
	payload, err := handler.preflights.GetResourceChanges(
		c.Request.Context(), uint64(clusterID), uint64(actorID), strings.TrimSpace(c.Param("preflightToken")),
	)
	if err != nil {
		writeCapabilityPreflightError(c, err)
		return
	}
	setCapabilityPreflightHeaders(c)
	response.Success(c, payload)
}

func (handler *CapabilityPreflightHandler) GetRenderedManifest(c *gin.Context) {
	clusterID, actorID, ok := handler.authorize(c)
	if !ok {
		return
	}
	if handler.preflights == nil {
		writeCapabilityPreflightError(c, k8sservice.ErrCapabilityPreflightDisabled)
		return
	}
	payload, err := handler.preflights.GetRenderedManifest(
		c.Request.Context(), uint64(clusterID), uint64(actorID), strings.TrimSpace(c.Param("preflightToken")),
	)
	if err != nil {
		writeCapabilityPreflightError(c, err)
		return
	}
	setCapabilityPreflightHeaders(c)
	response.Success(c, payload)
}

func (handler *CapabilityPreflightHandler) authorize(c *gin.Context) (uint, uint, bool) {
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
	if handler.checkClusterAccess == nil {
		writeCapabilityV2Error(c, http.StatusServiceUnavailable, "CLUSTER_ACCESS_UNAVAILABLE", "暂时无法验证集群读取权限", nil)
		return 0, 0, false
	}
	if err := handler.checkClusterAccess(c.Request.Context(), parsed, actorID); err != nil {
		writeCapabilityV2ClusterAccessError(c, err)
		return 0, 0, false
	}
	setCapabilityPreflightHeaders(c)
	return parsed, actorID, true
}

func decodeCapabilityPreflightIntent(c *gin.Context) (k8sservice.CapabilityPreflightIntent, error) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maximumCapabilityPreflightRequestBytes)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	var wire capabilityPreflightIntentTransport
	if err := decoder.Decode(&wire); err != nil {
		return k8sservice.CapabilityPreflightIntent{}, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return k8sservice.CapabilityPreflightIntent{}, errors.New("preflight request must contain exactly one JSON object")
	}
	return wire.domain()
}

func writeCapabilityPreflightError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, k8sservice.ErrCapabilityPreflightDisabled):
		writeCapabilityV2Error(c, http.StatusForbidden, "MANAGED_WRITES_DISABLED", "安装预检仅对隔离 kind 集群的允许套件开放", nil)
	case errors.Is(err, k8sservice.ErrCapabilityPreflightInvalid):
		writeCapabilityV2Error(c, http.StatusBadRequest, "INVALID_PREFLIGHT_REQUEST", "安装预检请求无效", nil)
	case errors.Is(err, k8sservice.ErrCapabilityPreflightInlineSecret):
		writeCapabilityV2Error(c, http.StatusBadRequest, "INLINE_SECRET_MATERIAL_FORBIDDEN", "参数中不得包含 Secret 明文，请使用 SecretRef", nil)
	case errors.Is(err, k8sservice.ErrCapabilityPreflightIdempotencyConflict):
		writeCapabilityV2Error(c, http.StatusConflict, "IDEMPOTENCY_KEY_REUSED", "Idempotency-Key 已用于不同的预检请求", nil)
	case errors.Is(err, k8sservice.ErrCapabilityExceptionalPreflightConflict):
		writeCapabilityV2Error(c, http.StatusConflict, "PREFLIGHT_STATE_CONFLICT", "安装、迁移或恢复状态已变化，请刷新后重试", nil)
	case errors.Is(err, k8sservice.ErrCapabilityPreflightNotFound), errors.Is(err, gorm.ErrRecordNotFound):
		writeCapabilityV2Error(c, http.StatusNotFound, "PREFLIGHT_NOT_FOUND", "未找到该安装预检", nil)
	case errors.Is(err, k8sservice.ErrCapabilityPreflightExpired):
		writeCapabilityV2Error(c, http.StatusGone, "PREFLIGHT_EXPIRED", "安装预检已过期，请重新执行", nil)
	case errors.Is(err, k8sservice.ErrCapabilityPreflightEvidenceUnsafe):
		writeCapabilityV2Error(c, http.StatusServiceUnavailable, "PREFLIGHT_EVIDENCE_UNSAFE", "预检结果无法安全展示", nil)
	case errors.Is(err, capability.ErrProductAccessDenied), errors.Is(err, capability.ErrKubernetesAccessDenied):
		writeCapabilityV2Error(c, http.StatusForbidden, "PREFLIGHT_ACCESS_DENIED", "当前 Actor 或 Executor 无权执行该预检", nil)
	case errors.Is(err, lifecycle.ErrHooksForbidden):
		writeCapabilityV2Error(c, http.StatusUnprocessableEntity, "HELM_HOOKS_FORBIDDEN", "套件包含当前策略禁止的 Helm hook", nil)
	case errors.Is(err, lifecycle.ErrNonDeterministicChart):
		writeCapabilityV2Error(c, http.StatusUnprocessableEntity, "NON_DETERMINISTIC_CHART", "套件无法确定性渲染", nil)
	default:
		writeCapabilityV2Error(c, http.StatusServiceUnavailable, "PREFLIGHT_UNAVAILABLE", "安装预检服务暂时不可用", nil)
	}
}

func capabilityPreflightActorName(c *gin.Context, actorID uint) string {
	for _, key := range []string{"username", "user_name", "display_name"} {
		if value, exists := c.Get(key); exists {
			if name, ok := value.(string); ok && strings.TrimSpace(name) != "" {
				return strings.TrimSpace(name)
			}
		}
	}
	return strconv.FormatUint(uint64(actorID), 10)
}

func setCapabilityPreflightHeaders(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	c.Header("X-Content-Type-Options", "nosniff")
}
