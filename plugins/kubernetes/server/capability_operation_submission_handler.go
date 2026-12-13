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
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/operation"
	k8sservice "github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

const maximumCapabilityOperationSubmissionBytes int64 = 128 << 10

type capabilityOperationSubmissionUseCase interface {
	Submit(context.Context, k8sservice.CapabilityOperationSubmissionRequest) (k8sservice.CapabilityOperationSubmissionResult, error)
}

// CapabilityOperationSubmissionHandler only adapts authenticated HTTP input.
// It neither registers routes nor starts a worker. Its service remains disabled
// unless the isolated kind overlay injects an exact cluster/package allowlist.
type CapabilityOperationSubmissionHandler struct {
	operations         capabilityOperationSubmissionUseCase
	checkClusterAccess func(context.Context, uint, uint) error
	now                func() time.Time
}

func NewCapabilityOperationSubmissionHandler(
	db *gorm.DB,
	preflights *k8sservice.CapabilityPreflightService,
	gate k8sservice.CapabilityOperationSubmissionGate,
) (*CapabilityOperationSubmissionHandler, error) {
	operations, err := k8sservice.NewCapabilityOperationSubmissionDispatcher(db, preflights, gate)
	if err != nil {
		return nil, err
	}
	return &CapabilityOperationSubmissionHandler{
		operations: operations,
		checkClusterAccess: func(ctx context.Context, clusterID, userID uint) error {
			return checkCapabilityV2ClusterReadAccess(ctx, db, clusterID, userID)
		},
		now: func() time.Time { return time.Now().UTC() },
	}, nil
}

// NewDisabledCapabilityOperationSubmissionHandler exposes the stable HTTP
// contract without constructing a mutation service. Production uses this
// constructor so every request fails closed after normal authentication and
// cluster-scope validation. Only the isolated kind router may use the enabled
// constructor above with a fully configured preflight service and exact gate.
func NewDisabledCapabilityOperationSubmissionHandler(db *gorm.DB) *CapabilityOperationSubmissionHandler {
	return &CapabilityOperationSubmissionHandler{
		checkClusterAccess: func(ctx context.Context, clusterID, userID uint) error {
			return checkCapabilityV2ClusterReadAccess(ctx, db, clusterID, userID)
		},
		now: func() time.Time { return time.Now().UTC() },
	}
}

func newCapabilityOperationSubmissionHandlerForTest(
	operations capabilityOperationSubmissionUseCase,
	checkClusterAccess func(context.Context, uint, uint) error,
	now func() time.Time,
) *CapabilityOperationSubmissionHandler {
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	return &CapabilityOperationSubmissionHandler{operations: operations, checkClusterAccess: checkClusterAccess, now: now}
}

func (handler *CapabilityOperationSubmissionHandler) CreateInstallation(c *gin.Context) {
	handler.submit(c, "")
}

func (handler *CapabilityOperationSubmissionHandler) CreateInstallationOperation(c *gin.Context) {
	handler.submit(c, strings.TrimSpace(c.Param("installationId")))
}

func (handler *CapabilityOperationSubmissionHandler) submit(c *gin.Context, installationUID string) {
	clusterID, actorID, ok := handler.authorize(c)
	if !ok {
		return
	}
	body, err := decodeCapabilityOperationSubmissionBody(c)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeCapabilityV2Error(c, http.StatusRequestEntityTooLarge, "OPERATION_REQUEST_TOO_LARGE", "操作请求超过大小限制", nil)
			return
		}
		writeCapabilityV2Error(c, http.StatusBadRequest, "INVALID_OPERATION_SUBMISSION", "操作请求无效", nil)
		return
	}
	if handler.operations == nil {
		writeCapabilityOperationSubmissionError(c, k8sservice.ErrCapabilityOperationSubmissionDisabled)
		return
	}
	requestID := capabilityOperationSubmissionRequestMetadata(c, "X-Request-ID")
	if requestID == "" {
		requestID, _ = capability.NewUID()
	}
	result, err := handler.operations.Submit(c.Request.Context(), k8sservice.CapabilityOperationSubmissionRequest{
		ClusterID: uint64(clusterID), InstallationUID: installationUID,
		ActorID: uint64(actorID), ActorName: capabilityPreflightActorName(c, actorID),
		IdempotencyKey: strings.TrimSpace(c.GetHeader("Idempotency-Key")),
		IfMatch:        strings.TrimSpace(c.GetHeader("If-Match")), IfNoneMatch: strings.TrimSpace(c.GetHeader("If-None-Match")),
		RequestID: requestID, TraceID: capabilityOperationSubmissionRequestMetadata(c, "X-Trace-ID"), Body: body,
	})
	if err != nil {
		writeCapabilityOperationSubmissionError(c, err)
		return
	}
	status := http.StatusAccepted
	if result.Replayed {
		status = http.StatusOK
	}
	setCapabilityPreflightHeaders(c)
	c.Header("Location", "/api/v1/plugins/kubernetes/clusters/"+strconv.FormatUint(uint64(clusterID), 10)+"/operations/"+result.OperationID)
	c.JSON(status, response.Response{Code: 0, Message: "success", Data: result, Timestamp: handler.now().Unix()})
}

func (handler *CapabilityOperationSubmissionHandler) authorize(c *gin.Context) (uint, uint, bool) {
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
		writeCapabilityV2Error(c, http.StatusServiceUnavailable, "CLUSTER_ACCESS_UNAVAILABLE", "暂时无法验证集群访问权限", nil)
		return 0, 0, false
	}
	if err := handler.checkClusterAccess(c.Request.Context(), parsed, actorID); err != nil {
		writeCapabilityV2ClusterAccessError(c, err)
		return 0, 0, false
	}
	return parsed, actorID, true
}

func decodeCapabilityOperationSubmissionBody(c *gin.Context) (k8sservice.CapabilityOperationSubmissionBody, error) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maximumCapabilityOperationSubmissionBytes)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	var wire capabilityOperationSubmissionTransport
	if err := decoder.Decode(&wire); err != nil {
		return k8sservice.CapabilityOperationSubmissionBody{}, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return k8sservice.CapabilityOperationSubmissionBody{}, errors.New("operation submission must contain exactly one JSON object")
	}
	return wire.domain()
}

func capabilityOperationSubmissionRequestMetadata(c *gin.Context, header string) string {
	value := strings.TrimSpace(c.GetHeader(header))
	if value == "" || len(value) > 120 {
		return ""
	}
	for _, character := range value {
		if character < 0x20 || character > 0x7e {
			return ""
		}
	}
	return value
}

func writeCapabilityOperationSubmissionError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, k8sservice.ErrCapabilityOwnershipMigrationInvalid):
		writeCapabilityV2Error(c, http.StatusBadRequest, "INVALID_OWNERSHIP_MIGRATION", "所有权迁移请求无效", nil)
	case errors.Is(err, k8sservice.ErrCapabilityRecoverySubmissionInvalid):
		writeCapabilityV2Error(c, http.StatusBadRequest, "INVALID_RECOVERY_SUBMISSION", "恢复处理请求无效", nil)
	case errors.Is(err, k8sservice.ErrCapabilityOwnershipMigrationBusy), errors.Is(err, operation.ErrEngineOwnershipMigrationBusy):
		writeCapabilityV2Error(c, http.StatusConflict, "OWNERSHIP_MIGRATION_BUSY", "旧引擎或新引擎仍有进行中的任务，暂不能迁移", nil)
	case errors.Is(err, k8sservice.ErrCapabilityOwnershipMigrationLineage):
		writeCapabilityV2Error(c, http.StatusConflict, "OWNERSHIP_MIGRATION_LINEAGE_CONFLICT", "旧记录映射、迁移问题或资源清单已变化，请重新核对", nil)
	case errors.Is(err, operation.ErrInstallationManagedByNewEngine):
		writeCapabilityV2Error(c, http.StatusConflict, "INSTALLATION_MANAGED_BY_NEW_ENGINE", "该安装实例已由 capability-v2 引擎管理", nil)
	case errors.Is(err, operation.ErrLegacyEngineOwnershipRequired), errors.Is(err, operation.ErrEngineOwnershipFenceLost):
		writeCapabilityV2Error(c, http.StatusConflict, "LEGACY_OWNERSHIP_REQUIRED", "旧引擎所有权或版本栅栏已变化，请重新预检", nil)
	case errors.Is(err, operation.ErrEngineOwnershipMigrationExhausted):
		writeCapabilityV2Error(c, http.StatusConflict, "OWNERSHIP_EPOCH_EXHAUSTED", "所有权版本已耗尽，必须人工处理", nil)
	case errors.Is(err, k8sservice.ErrCapabilityOperationSubmissionDisabled):
		writeCapabilityV2Error(c, http.StatusForbidden, "MANAGED_WRITES_DISABLED", "生命周期操作仅对隔离 kind 集群的允许套件开放", nil)
	case errors.Is(err, k8sservice.ErrCapabilityOperationSubmissionInvalidIdempotencyKey):
		writeCapabilityV2Error(c, http.StatusBadRequest, "INVALID_IDEMPOTENCY_KEY", "Idempotency-Key 无效或缺失", nil)
	case errors.Is(err, k8sservice.ErrCapabilityOperationSubmissionInvalid):
		writeCapabilityV2Error(c, http.StatusBadRequest, "INVALID_OPERATION_SUBMISSION", "操作请求无效", nil)
	case errors.Is(err, k8sservice.ErrCapabilityPreflightNotFound), errors.Is(err, gorm.ErrRecordNotFound):
		writeCapabilityV2Error(c, http.StatusNotFound, "PREFLIGHT_NOT_FOUND", "未找到该安装预检", nil)
	case errors.Is(err, k8sservice.ErrCapabilityPreflightExpired):
		writeCapabilityV2Error(c, http.StatusGone, "PREFLIGHT_EXPIRED", "安装预检已过期，请重新执行", nil)
	case errors.Is(err, k8sservice.ErrCapabilityPreflightEvidenceUnsafe), errors.Is(err, k8sservice.ErrCapabilityOperationSubmissionUnsafeEvidence):
		writeCapabilityV2Error(c, http.StatusServiceUnavailable, "PREFLIGHT_EVIDENCE_UNSAFE", "预检证据校验失败", nil)
	case errors.Is(err, k8sservice.ErrCapabilityOperationSubmissionPreconditionRequired):
		writeCapabilityV2Error(c, http.StatusPreconditionRequired, "PRECONDITION_REQUIRED", "创建必须使用 If-None-Match: *，变更必须使用带引号的 If-Match", nil)
	case errors.Is(err, k8sservice.ErrCapabilityOperationSubmissionPreconditionFailed):
		writeCapabilityV2Error(c, http.StatusPreconditionFailed, "PRECONDITION_FAILED", "安装状态或 ETag 已变化，请重新预检", nil)
	case errors.Is(err, k8sservice.ErrCapabilityOperationSubmissionInstallationNotFound):
		writeCapabilityV2Error(c, http.StatusNotFound, "INSTALLATION_NOT_FOUND", "未找到该安装实例", nil)
	case errors.Is(err, k8sservice.ErrCapabilityOperationSubmissionRiskApproval):
		writeCapabilityV2Error(c, http.StatusUnprocessableEntity, "RISK_ACKNOWLEDGEMENT_REQUIRED", "必须确认预检列出的全部高风险项", nil)
	case errors.Is(err, k8sservice.ErrCapabilityOperationSubmissionPreflightMismatch):
		writeCapabilityV2Error(c, http.StatusConflict, "PREFLIGHT_MISMATCH", "提交内容与预检结果不一致，请重新预检", nil)
	case errors.Is(err, k8sservice.ErrCapabilityOperationSubmissionPreflightConsumed):
		writeCapabilityV2Error(c, http.StatusConflict, "PREFLIGHT_ALREADY_CONSUMED", "该预检已被另一个操作消费", nil)
	case errors.Is(err, k8sservice.ErrCapabilityOperationSubmissionIdempotencyConflict):
		writeCapabilityV2Error(c, http.StatusConflict, "IDEMPOTENCY_KEY_REUSED", "Idempotency-Key 已用于不同请求", nil)
	case errors.Is(err, k8sservice.ErrCapabilityOperationSubmissionInstallationExists):
		writeCapabilityV2Error(c, http.StatusPreconditionFailed, "INSTALLATION_ALREADY_EXISTS", "该 Helm release 目标已存在", nil)
	case errors.Is(err, k8sservice.ErrCapabilityOperationSubmissionInProgress):
		writeCapabilityV2Error(c, http.StatusConflict, "INSTALLATION_OPERATION_IN_PROGRESS", "该安装实例已有进行中的操作", nil)
	case errors.Is(err, k8sservice.ErrCapabilityOperationSubmissionRecoveryHold):
		writeCapabilityV2Error(c, http.StatusConflict, "RECOVERY_HOLD_ACTIVE", "该安装实例处于恢复保护状态", nil)
	case errors.Is(err, k8sservice.ErrCapabilityOperationSubmissionRecoveryRequired):
		writeCapabilityV2Error(c, http.StatusConflict, "RECOVERY_HOLD_REQUIRED", "该安装实例没有待处理的恢复保护", nil)
	case errors.Is(err, k8sservice.ErrCapabilityOperationSubmissionOwnershipConflict):
		writeCapabilityV2Error(c, http.StatusConflict, "INSTALLATION_MANAGED_BY_OTHER_ENGINE", "该安装实例不属于 capability-v2 引擎", nil)
	case errors.Is(err, capability.ErrProductAccessDenied), errors.Is(err, capability.ErrKubernetesAccessDenied):
		writeCapabilityV2Error(c, http.StatusForbidden, "OPERATION_ACCESS_DENIED", "当前 Actor 或 Executor 无权执行该操作", nil)
	default:
		writeCapabilityV2Error(c, http.StatusServiceUnavailable, "OPERATION_SUBMISSION_UNAVAILABLE", "操作提交服务暂时不可用", nil)
	}
}
