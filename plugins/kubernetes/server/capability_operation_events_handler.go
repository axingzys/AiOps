// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

const (
	capabilityOperationStreamHeartbeatInterval = 15 * time.Second
	capabilityOperationStreamPollInterval      = time.Second
)

type capabilityOperationEventsUseCase interface {
	ReadEvents(context.Context, uint64, string, uint64, int) (k8sservice.CapabilityOperationEventBatch, error)
	AuthorizeLiveStream(context.Context, uint64, string) error
	RequestCancellation(context.Context, k8sservice.CapabilityOperationCancellationRequest) (k8sservice.CapabilityOperationCancellationResult, error)
}

// CapabilityOperationStreamTicker is injectable so stream heartbeat behavior
// can be tested without waiting fifteen seconds.
type CapabilityOperationStreamTicker interface {
	Channel() <-chan time.Time
	Stop()
}

type CapabilityOperationStreamTickerFactory interface {
	NewTicker(interval time.Duration) CapabilityOperationStreamTicker
}

type CapabilityOperationEventsHandler struct {
	events             capabilityOperationEventsUseCase
	checkClusterAccess func(context.Context, uint, uint) error
	tickers            CapabilityOperationStreamTickerFactory
	now                func() time.Time
}

func NewCapabilityOperationEventsHandler(
	db *gorm.DB,
	gate k8sservice.CapabilityOperationCancellationGate,
) *CapabilityOperationEventsHandler {
	return NewCapabilityOperationEventsHandlerWithTicker(db, gate, realCapabilityOperationTickerFactory{})
}

func NewCapabilityOperationEventsHandlerWithTicker(
	db *gorm.DB,
	gate k8sservice.CapabilityOperationCancellationGate,
	tickers CapabilityOperationStreamTickerFactory,
) *CapabilityOperationEventsHandler {
	if tickers == nil {
		tickers = realCapabilityOperationTickerFactory{}
	}
	return &CapabilityOperationEventsHandler{
		events: k8sservice.NewCapabilityOperationEventService(db, gate),
		checkClusterAccess: func(ctx context.Context, clusterID, userID uint) error {
			return checkCapabilityV2ClusterReadAccess(ctx, db, clusterID, userID)
		},
		tickers: tickers,
		now:     func() time.Time { return time.Now().UTC() },
	}
}

func newCapabilityOperationEventsHandlerForTest(
	events capabilityOperationEventsUseCase,
	checkClusterAccess func(context.Context, uint, uint) error,
	tickers CapabilityOperationStreamTickerFactory,
	now func() time.Time,
) *CapabilityOperationEventsHandler {
	if tickers == nil {
		tickers = realCapabilityOperationTickerFactory{}
	}
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	return &CapabilityOperationEventsHandler{
		events:             events,
		checkClusterAccess: checkClusterAccess,
		tickers:            tickers,
		now:                now,
	}
}

// ListEvents returns a cursor page. Route registration is intentionally left to
// the P4 integration change; constructing this handler has no side effects.
func (h *CapabilityOperationEventsHandler) ListEvents(c *gin.Context) {
	clusterID, _, operationUID, ok := h.authorizeOperationRequest(c)
	if !ok {
		return
	}
	afterSequence, ok := parseCapabilityOperationCursor(c)
	if !ok {
		return
	}
	limit, ok := parseCapabilityOperationEventLimit(c)
	if !ok {
		return
	}
	payload, err := h.events.ReadEvents(c.Request.Context(), uint64(clusterID), operationUID, afterSequence, limit)
	if err != nil {
		writeCapabilityOperationEventError(c, err)
		return
	}
	response.Success(c, payload)
}

// Stream emits the snapshot, replays events after Last-Event-ID, then polls for
// new events. It runs entirely in the request goroutine and starts no worker.
func (h *CapabilityOperationEventsHandler) Stream(c *gin.Context) {
	clusterID, _, operationUID, ok := h.authorizeOperationRequest(c)
	if !ok {
		return
	}
	if err := h.events.AuthorizeLiveStream(c.Request.Context(), uint64(clusterID), operationUID); err != nil {
		writeCapabilityOperationEventError(c, err)
		return
	}
	afterSequence, ok := parseCapabilityOperationCursor(c)
	if !ok {
		return
	}
	flusher, ok := c.Writer.(http.Flusher)
	if !ok {
		writeCapabilityV2Error(c, http.StatusInternalServerError, "OPERATION_STREAM_UNAVAILABLE", "当前响应不支持事件流", nil)
		return
	}

	batch, err := h.events.ReadEvents(c.Request.Context(), uint64(clusterID), operationUID, afterSequence, k8sservice.MaximumCapabilityOperationEventLimit)
	if err != nil {
		writeCapabilityOperationEventError(c, err)
		return
	}

	c.Header("Content-Type", "text/event-stream; charset=utf-8")
	c.Header("Cache-Control", "no-cache, no-transform")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Status(http.StatusOK)
	if err := writeCapabilityOperationSSE(c.Writer, "", "operation.snapshot", gin.H{
		"schemaVersion": capability.SchemaVersion,
		"operation":     batch.Operation,
	}); err != nil {
		return
	}
	afterSequence, ok = h.writeOperationEventBatch(c, flusher, batch, afterSequence)
	if !ok || (batch.Terminal && !batch.HasMore) {
		return
	}

	// Drain a retained backlog before entering timed polling.
	for batch.HasMore {
		batch, err = h.events.ReadEvents(c.Request.Context(), uint64(clusterID), operationUID, afterSequence, k8sservice.MaximumCapabilityOperationEventLimit)
		if err != nil {
			h.writeStreamError(c, flusher, err)
			return
		}
		afterSequence, ok = h.writeOperationEventBatch(c, flusher, batch, afterSequence)
		if !ok {
			return
		}
	}
	if batch.Terminal {
		return
	}
	flusher.Flush()

	pollTicker := h.tickers.NewTicker(capabilityOperationStreamPollInterval)
	if pollTicker == nil {
		return
	}
	defer pollTicker.Stop()
	heartbeatTicker := h.tickers.NewTicker(capabilityOperationStreamHeartbeatInterval)
	if heartbeatTicker == nil {
		return
	}
	defer heartbeatTicker.Stop()

	for {
		select {
		case <-c.Request.Context().Done():
			return
		case <-pollTicker.Channel():
			batch, err = h.events.ReadEvents(c.Request.Context(), uint64(clusterID), operationUID, afterSequence, k8sservice.MaximumCapabilityOperationEventLimit)
			if err != nil {
				h.writeStreamError(c, flusher, err)
				return
			}
			afterSequence, ok = h.writeOperationEventBatch(c, flusher, batch, afterSequence)
			if !ok {
				return
			}
			for batch.HasMore {
				batch, err = h.events.ReadEvents(c.Request.Context(), uint64(clusterID), operationUID, afterSequence, k8sservice.MaximumCapabilityOperationEventLimit)
				if err != nil {
					h.writeStreamError(c, flusher, err)
					return
				}
				afterSequence, ok = h.writeOperationEventBatch(c, flusher, batch, afterSequence)
				if !ok {
					return
				}
			}
			if batch.Terminal {
				return
			}
			flusher.Flush()
		case heartbeatAt := <-heartbeatTicker.Channel():
			if heartbeatAt.IsZero() {
				heartbeatAt = h.now().UTC()
			}
			if err := writeCapabilityOperationSSE(c.Writer, "", "heartbeat", gin.H{
				"schemaVersion": capability.SchemaVersion,
				"observedAt":    heartbeatAt.UTC().Format(time.RFC3339Nano),
			}); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (h *CapabilityOperationEventsHandler) Cancel(c *gin.Context) {
	clusterID, userID, operationUID, ok := h.authorizeOperationRequest(c)
	if !ok {
		return
	}
	idempotencyKey := strings.TrimSpace(c.GetHeader("Idempotency-Key"))
	if err := capability.ValidateIdempotencyKey(idempotencyKey); err != nil {
		writeCapabilityOperationEventError(c, k8sservice.ErrCapabilityOperationInvalidIdempotencyKey)
		return
	}
	if err := decodeCapabilityV2VersionedAction(c); err != nil {
		writeCapabilityV2Error(c, http.StatusBadRequest, "INVALID_OPERATION_CANCELLATION", "取消请求无效", nil)
		return
	}
	result, err := h.events.RequestCancellation(c.Request.Context(), k8sservice.CapabilityOperationCancellationRequest{
		ClusterID:      uint64(clusterID),
		OperationUID:   operationUID,
		IdempotencyKey: idempotencyKey,
		ActorID:        uint64(userID),
		ActorName:      capabilityOperationActorName(c, userID),
	})
	if err != nil {
		writeCapabilityOperationEventError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, response.Response{
		Code:      0,
		Message:   "success",
		Data:      result,
		Timestamp: h.now().Unix(),
	})
}

func (h *CapabilityOperationEventsHandler) authorizeOperationRequest(c *gin.Context) (uint, uint, string, bool) {
	setCapabilityV2ReadHeaders(c)
	clusterID, ok := parseCapabilityV2ClusterIDParam(c, "id")
	if !ok {
		return 0, 0, "", false
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return 0, 0, "", false
	}
	if h == nil || h.events == nil || h.checkClusterAccess == nil {
		writeCapabilityV2Error(c, http.StatusServiceUnavailable, "OPERATION_EVENTS_UNAVAILABLE", "操作事件服务暂时不可用", nil)
		return 0, 0, "", false
	}
	if err := h.checkClusterAccess(c.Request.Context(), clusterID, userID); err != nil {
		writeCapabilityV2ClusterAccessError(c, err)
		return 0, 0, "", false
	}
	operationUID, ok := requireCapabilityV2UID(c, "operationId", "OPERATION_NOT_FOUND", "未找到该操作记录")
	if !ok {
		return 0, 0, "", false
	}
	return clusterID, userID, operationUID, true
}

func parseCapabilityOperationCursor(c *gin.Context) (uint64, bool) {
	value := strings.TrimSpace(c.GetHeader("Last-Event-ID"))
	if value == "" {
		value = strings.TrimSpace(c.Query("afterSequence"))
	}
	if value == "" {
		return 0, true
	}
	if len(value) > 20 {
		writeCapabilityV2Error(c, http.StatusBadRequest, "INVALID_EVENT_CURSOR", "事件游标无效", nil)
		return 0, false
	}
	parsed, err := strconv.ParseUint(value, 10, 64)
	if err != nil {
		writeCapabilityV2Error(c, http.StatusBadRequest, "INVALID_EVENT_CURSOR", "事件游标无效", nil)
		return 0, false
	}
	return parsed, true
}

func parseCapabilityOperationEventLimit(c *gin.Context) (int, bool) {
	value := strings.TrimSpace(c.Query("limit"))
	if value == "" {
		return k8sservice.DefaultCapabilityOperationEventLimit, true
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed < 1 || parsed > k8sservice.MaximumCapabilityOperationEventLimit {
		writeCapabilityV2Error(c, http.StatusBadRequest, "INVALID_QUERY_FILTER", "查询条件无效", gin.H{"field": "limit", "value": value})
		return 0, false
	}
	return parsed, true
}

func (h *CapabilityOperationEventsHandler) writeOperationEventBatch(
	c *gin.Context,
	flusher http.Flusher,
	batch k8sservice.CapabilityOperationEventBatch,
	afterSequence uint64,
) (uint64, bool) {
	for _, event := range batch.Items {
		if event.Sequence <= afterSequence {
			continue
		}
		if err := writeCapabilityOperationSSE(c.Writer, strconv.FormatUint(event.Sequence, 10), event.Type, event); err != nil {
			return afterSequence, false
		}
		afterSequence = event.Sequence
	}
	if len(batch.Items) > 0 {
		flusher.Flush()
	}
	return afterSequence, true
}

func (h *CapabilityOperationEventsHandler) writeStreamError(c *gin.Context, flusher http.Flusher, err error) {
	code := "OPERATION_STREAM_UNAVAILABLE"
	message := "操作事件流暂时不可用"
	if errors.Is(err, k8sservice.ErrCapabilityOperationCursorExpired) {
		code = "EVENT_CURSOR_EXPIRED"
		message = "事件游标已过期，请先重新获取操作快照"
	}
	_ = writeCapabilityOperationSSE(c.Writer, "", "operation.error", gin.H{
		"schemaVersion": capability.SchemaVersion,
		"error": gin.H{
			"code":    code,
			"message": message,
		},
	})
	flusher.Flush()
}

func writeCapabilityOperationSSE(writer http.ResponseWriter, id, eventType string, value any) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if id != "" {
		if _, err := fmt.Fprintf(writer, "id: %s\n", id); err != nil {
			return err
		}
	}
	if _, err := fmt.Fprintf(writer, "event: %s\n", eventType); err != nil {
		return err
	}
	_, err = fmt.Fprintf(writer, "data: %s\n\n", encoded)
	return err
}

func writeCapabilityOperationEventError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, k8sservice.ErrCapabilityOperationNotFound), errors.Is(err, gorm.ErrRecordNotFound):
		writeCapabilityV2Error(c, http.StatusNotFound, "OPERATION_NOT_FOUND", "未找到该操作记录", nil)
	case errors.Is(err, k8sservice.ErrCapabilityOperationCursorExpired):
		writeCapabilityV2Error(c, http.StatusGone, "EVENT_CURSOR_EXPIRED", "事件游标已过期，请先重新获取操作快照", nil)
	case errors.Is(err, k8sservice.ErrCapabilityOperationCursorAhead):
		writeCapabilityV2Error(c, http.StatusBadRequest, "INVALID_EVENT_CURSOR", "事件游标超出当前操作事件范围", nil)
	case errors.Is(err, k8sservice.ErrCapabilityOperationLiveStreamDisabled):
		writeCapabilityV2Error(c, http.StatusForbidden, "OPERATION_STREAM_DISABLED", "实时操作抽屉仅对隔离 kind 集群的允许套件开放", nil)
	case errors.Is(err, k8sservice.ErrCapabilityOperationInvalidIdempotencyKey):
		writeCapabilityV2Error(c, http.StatusBadRequest, "INVALID_IDEMPOTENCY_KEY", "Idempotency-Key 无效或缺失", nil)
	case errors.Is(err, k8sservice.ErrCapabilityOperationCancellationDisabled):
		writeCapabilityV2Error(c, http.StatusForbidden, "MANAGED_WRITES_DISABLED", "当前集群或套件未开放受控写操作", nil)
	case errors.Is(err, k8sservice.ErrCapabilityOperationNotCancellable):
		writeCapabilityV2Error(c, http.StatusConflict, "OPERATION_NOT_CANCELLABLE", "当前操作无法取消", nil)
	default:
		writeCapabilityV2Error(c, http.StatusServiceUnavailable, "OPERATION_EVENTS_UNAVAILABLE", "操作事件服务暂时不可用", nil)
	}
}

func capabilityOperationActorName(c *gin.Context, userID uint) string {
	for _, key := range []string{"username", "user_name", "display_name"} {
		if value, exists := c.Get(key); exists {
			if name, ok := value.(string); ok && strings.TrimSpace(name) != "" {
				return strings.TrimSpace(name)
			}
		}
	}
	return strconv.FormatUint(uint64(userID), 10)
}

type realCapabilityOperationTickerFactory struct{}

func (realCapabilityOperationTickerFactory) NewTicker(interval time.Duration) CapabilityOperationStreamTicker {
	return &realCapabilityOperationTicker{ticker: time.NewTicker(interval)}
}

type realCapabilityOperationTicker struct {
	ticker *time.Ticker
}

func (ticker *realCapabilityOperationTicker) Channel() <-chan time.Time { return ticker.ticker.C }

func (ticker *realCapabilityOperationTicker) Stop() { ticker.ticker.Stop() }
