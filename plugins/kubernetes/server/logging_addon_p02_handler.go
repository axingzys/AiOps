package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	k8smodel "github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

const (
	loggingTailSessionTTL      = 30 * time.Minute
	loggingTailIdleTimeout     = 2 * time.Minute
	loggingTailPollInterval    = 2 * time.Second
	loggingTailMaxPerUser      = 3
	loggingTailInitialLookback = 10 * time.Second
	loggingContextAroundWindow = 15 * time.Minute

	errorCodeLoggingTailLimit = "LOGGING_TAIL_SESSION_LIMIT"
)

type loggingContextAroundRequest struct {
	loggingContextQueryRequest
	Timestamp string `json:"timestamp"`
	Before    int    `json:"before"`
	After     int    `json:"after"`
}

type loggingExportRequest struct {
	loggingContextQueryRequest
	Format string `json:"format"`
}

type loggingTailSessionResponse struct {
	SchemaVersion       string   `json:"schemaVersion"`
	SessionID           string   `json:"sessionId"`
	StreamURL           string   `json:"streamUrl"`
	ExpiresAt           string   `json:"expiresAt"`
	IdleTimeoutSeconds  int      `json:"idleTimeoutSeconds"`
	PollIntervalSeconds int      `json:"pollIntervalSeconds"`
	Warnings            []string `json:"warnings,omitempty"`
}

type loggingShareRequest struct {
	QueryID string `json:"queryId"`
}

type loggingShareResponse struct {
	SchemaVersion string `json:"schemaVersion"`
	QueryID       string `json:"queryId"`
	ShareID       string `json:"shareId"`
	URL           string `json:"url"`
	ExpiresAt     string `json:"expiresAt"`
}

type loggingHistoryItem struct {
	SchemaVersion string         `json:"schemaVersion"`
	QueryID       string         `json:"queryId"`
	ShareID       string         `json:"shareId,omitempty"`
	Action        string         `json:"action"`
	Scope         string         `json:"scope"`
	Namespace     string         `json:"namespace"`
	WorkloadKind  string         `json:"workloadKind,omitempty"`
	WorkloadName  string         `json:"workloadName,omitempty"`
	Pod           string         `json:"pod,omitempty"`
	Container     string         `json:"container,omitempty"`
	StartAt       string         `json:"startAt,omitempty"`
	EndAt         string         `json:"endAt,omitempty"`
	Limit         int            `json:"limit"`
	Direction     string         `json:"direction,omitempty"`
	RawLogQL      bool           `json:"rawLogQL"`
	ResultLines   int            `json:"resultLines"`
	Truncated     bool           `json:"truncated"`
	DurationMs    int64          `json:"durationMs"`
	Status        string         `json:"status"`
	ErrorCode     string         `json:"errorCode,omitempty"`
	Request       map[string]any `json:"request,omitempty"`
	CreatedAt     string         `json:"createdAt"`
}

type loggingAuditPayload struct {
	QueryID      string
	Action       string
	Scope        string
	Namespace    string
	WorkloadKind string
	WorkloadName string
	Pod          string
	Container    string
	StartAt      *time.Time
	EndAt        *time.Time
	Limit        int
	Direction    string
	RawLogQL     bool
	Query        string
	Request      any
	Warnings     []string
	ResultLines  int
	Truncated    bool
	DurationMs   int64
	Status       string
	ErrorCode    string
}

func (h *AddonHandler) CreateLoggingTailSession(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	var req loggingContextQueryRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "请求参数错误: "+err.Error())
		return
	}
	if err := requireLoggingNamespace(c.Request.Context(), req.Namespace); err != nil {
		writeLoggingQueryPlanError(c, err)
		return
	}
	cfg, _, err := h.loadLoggingAddonConfig(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取 Loki 配置失败: " + err.Error()})
		return
	}
	if !cfg.Bound {
		writeLoggingError(c, http.StatusConflict, errorCodeLoggingNotConfigured, "聚合日志未启用")
		return
	}
	clientset, err := loggingActorClient(c.Request.Context())
	if err != nil {
		writeLoggingError(c, http.StatusForbidden, errorCodeLoggingPermissionDenied, "获取用户集群访问凭据失败: "+err.Error())
		return
	}
	plan, err := h.buildLoggingContextQuery(c.Request.Context(), clientset, cfg, req)
	if err != nil {
		writeLoggingQueryPlanError(c, err)
		return
	}

	now := time.Now().UTC()
	h.expireLoggingTailSessions(c.Request.Context(), now)
	var activeCount int64
	if err := h.db.WithContext(c.Request.Context()).
		Model(&k8smodel.LoggingTailSession{}).
		Where("cluster_id = ? AND user_id = ? AND status = ?", clusterID, userID, "active").
		Count(&activeCount).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "检查 tail session 失败: " + err.Error()})
		return
	}
	if activeCount >= loggingTailMaxPerUser {
		writeLoggingError(c, http.StatusTooManyRequests, errorCodeLoggingTailLimit, fmt.Sprintf("每个用户最多同时打开 %d 个实时跟随会话", loggingTailMaxPerUser))
		return
	}

	sessionToken, err := randomKubernetesSessionID()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "生成 tail session 失败: " + err.Error()})
		return
	}
	req.Start = ""
	req.End = ""
	req.Cursor = ""
	req.Direction = "forward"
	if req.Limit <= 0 {
		req.Limit = 500
	}
	if max := normalizeLoggingQueryLimits(cfg.QueryLimits).MaxLines; req.Limit > max {
		req.Limit = max
	}
	requestJSON := mustJSON(req)
	expiresAt := now.Add(loggingTailSessionTTL)
	sessionID := "lts_" + sessionToken
	session := k8smodel.LoggingTailSession{
		SessionID:    sessionID,
		ClusterID:    uint64(clusterID),
		UserID:       uint64(userID),
		QueryHash:    loggingHash(plan.LogQL),
		RequestJSON:  requestJSON,
		Status:       "active",
		OperatorName: currentKubernetesUsername(c),
		ClientIP:     c.ClientIP(),
		ExpiresAt:    expiresAt,
		LastAccessAt: now,
	}
	historyPersistFailed := false
	err = h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&session).Error; err != nil {
			return err
		}
		if err := h.recordLoggingQueryWithDB(c.Request.Context(), tx, c, clusterID, loggingAuditPayload{
			QueryID:      sessionID,
			Action:       "tail_create",
			Scope:        req.Scope,
			Namespace:    req.Namespace,
			WorkloadKind: req.WorkloadKind,
			WorkloadName: req.WorkloadName,
			Pod:          req.Pod,
			Container:    req.Container,
			Limit:        req.Limit,
			Direction:    "forward",
			Query:        plan.LogQL,
			Request:      req,
			Warnings:     plan.Warnings,
			Status:       "success",
		}); err != nil {
			historyPersistFailed = true
			return err
		}
		return nil
	})
	if err != nil {
		if historyPersistFailed {
			writeLoggingHistoryPersistError(c)
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "保存 tail session 失败: " + err.Error()})
		return
	}

	// Always return the canonical P6 workbench stream URL. The deprecated
	// /addons adapter remains routable for old callers, but a canonical session
	// must never send the new UI back through legacy telemetry.
	streamURL := canonicalLoggingTailStreamURL(clusterID, sessionID)
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": loggingTailSessionResponse{
		SchemaVersion:       capability.SchemaVersion,
		SessionID:           sessionID,
		StreamURL:           streamURL,
		ExpiresAt:           expiresAt.Format(time.RFC3339),
		IdleTimeoutSeconds:  int(loggingTailIdleTimeout.Seconds()),
		PollIntervalSeconds: int(loggingTailPollInterval.Seconds()),
		Warnings:            plan.Warnings,
	}})
}

func canonicalLoggingTailStreamURL(clusterID uint, sessionID string) string {
	return fmt.Sprintf("/api/v1/plugins/kubernetes/clusters/%d/logging-workbench/tail/sessions/%s/stream", clusterID, sessionID)
}

func (h *AddonHandler) StreamLoggingTailSession(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	if _, ok := loggingScope(c.Request.Context()); !ok {
		writeLoggingError(c, http.StatusForbidden, errorCodeLoggingPermissionDenied, "没有日志读取权限")
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	sessionID := strings.TrimSpace(c.Param("sessionId"))
	if sessionID == "" {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "sessionId 不能为空")
		return
	}
	var session k8smodel.LoggingTailSession
	err := h.db.WithContext(c.Request.Context()).
		Where("cluster_id = ? AND user_id = ? AND session_id = ? AND status = ?", clusterID, userID, sessionID, "active").
		First(&session).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		writeLoggingError(c, http.StatusNotFound, errorCodeLoggingInvalid, "tail session 不存在或已关闭")
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取 tail session 失败: " + err.Error()})
		return
	}
	now := time.Now().UTC()
	if now.After(session.ExpiresAt) {
		h.closeLoggingTailSession(c.Request.Context(), sessionID, "expired")
		writeLoggingError(c, http.StatusGone, errorCodeLoggingInvalid, "tail session 已过期")
		return
	}
	var req loggingContextQueryRequest
	if err := json.Unmarshal([]byte(session.RequestJSON), &req); err != nil {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "tail session 查询条件损坏")
		return
	}
	cfg, _, err := h.loadLoggingAddonConfig(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取 Loki 配置失败: " + err.Error()})
		return
	}
	if !cfg.Bound {
		writeLoggingError(c, http.StatusConflict, errorCodeLoggingNotConfigured, "聚合日志未启用")
		return
	}
	clientset, err := loggingActorClient(c.Request.Context())
	if err != nil {
		writeLoggingError(c, http.StatusForbidden, errorCodeLoggingPermissionDenied, "当前用户身份不可用，无法建立日志流")
		return
	}
	plan, err := h.buildLoggingContextQuery(c.Request.Context(), clientset, cfg, req)
	if err != nil {
		writeLoggingQueryPlanError(c, err)
		return
	}
	// The SSE connection terminates at OpsHub. Upstream requests remain bounded
	// GET query_range calls through the executor's exact Service allowlist.
	flusher, ok := c.Writer.(http.Flusher)
	if !ok {
		writeLoggingError(c, http.StatusInternalServerError, errorCodeLoggingInvalid, "当前响应不支持流式输出")
		return
	}

	c.Writer.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	c.Writer.Header().Set("Cache-Control", "no-cache")
	c.Writer.Header().Set("Connection", "keep-alive")
	c.Writer.Header().Set("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
	sendLoggingSSE(c.Writer, "ready", gin.H{"schemaVersion": capability.SchemaVersion, "sessionId": sessionID, "expiresAt": session.ExpiresAt.Format(time.RFC3339)})
	flusher.Flush()

	streamStarted := time.Now()
	lastStart := time.Now().UTC().Add(-loggingTailInitialLookback)
	lastActivity := time.Now()
	seen := map[string]int{}
	closeReason := "disconnect"
	defer func() {
		h.closeLoggingTailSession(context.Background(), sessionID, closeReason)
		if err := h.recordLoggingQuery(context.Background(), c, clusterID, loggingAuditPayload{
			QueryID:      sessionID + "_close",
			Action:       "tail_close",
			Scope:        req.Scope,
			Namespace:    req.Namespace,
			WorkloadKind: req.WorkloadKind,
			WorkloadName: req.WorkloadName,
			Pod:          req.Pod,
			Container:    req.Container,
			Limit:        req.Limit,
			Direction:    "forward",
			Query:        plan.LogQL,
			Request:      req,
			DurationMs:   time.Since(streamStarted).Milliseconds(),
			Status:       "success",
		}); err != nil {
			// The SSE response has already been committed. Closing history is
			// deliberately best-effort, but surface the failure to Gin middleware.
			_ = c.Error(fmt.Errorf("persist tail close history: %w", err))
		}
	}()

	ticker := time.NewTicker(loggingTailPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-c.Request.Context().Done():
			return
		case <-ticker.C:
			if time.Now().After(session.ExpiresAt) {
				closeReason = "expired"
				sendLoggingSSE(c.Writer, "close", gin.H{"reason": closeReason})
				flusher.Flush()
				return
			}
			if time.Since(lastActivity) > loggingTailIdleTimeout {
				closeReason = "idle_timeout"
				sendLoggingSSE(c.Writer, "close", gin.H{"reason": closeReason})
				flusher.Flush()
				return
			}
			if !h.loggingTailSessionActive(c.Request.Context(), sessionID) {
				closeReason = "client_closed"
				sendLoggingSSE(c.Writer, "close", gin.H{"reason": closeReason})
				flusher.Flush()
				return
			}
			// Recheck active grants and Kubernetes RBAC on every upstream poll.
			// A long-lived SSE connection must not keep a revoked permission alive.
			freshScope, accessErr := h.resolveLoggingAccess(c.Request.Context(), clusterID, userID)
			if accessErr != nil || !freshScope.allows(req.Namespace) {
				closeReason = "permission_revoked"
				sendLoggingSSE(c.Writer, "close", gin.H{"reason": closeReason})
				flusher.Flush()
				return
			}
			freshConfig, _, configErr := h.loadLoggingAddonConfig(c.Request.Context(), clusterID)
			if configErr != nil || !freshConfig.Bound || freshConfig.ConnectionGeneration != cfg.ConnectionGeneration || freshConfig.DataScope != cfg.DataScope || freshConfig.Endpoint != cfg.Endpoint {
				closeReason = "connection_changed"
				sendLoggingSSE(c.Writer, "close", gin.H{"reason": closeReason})
				flusher.Flush()
				return
			}
			end := time.Now().UTC()
			resp, err := h.executeLoggingRangeQuery(c.Request.Context(), clusterID, h.loggingAccessUserID(cfg, userID), cfg, plan.LogQL, lastStart, end, req.Limit, "forward", false, plan.Warnings)
			if err != nil {
				sendLoggingSSE(c.Writer, "error", gin.H{"errorCode": loggingErrorCodeFromError(err), "message": err.Error()})
				flusher.Flush()
				continue
			}
			if resp.Truncated {
				sendLoggingSSE(c.Writer, "error", gin.H{"message": "日志量超过单次跟随上限，请缩小范围后重试，或使用历史查询查看完整时间段"})
				closeReason = "overflow"
				flusher.Flush()
				return
			}
			// Re-query a small overlap to accept delayed ingestion. Counts retain
			// legitimate repeated identical lines while deduplicating polling.
			batch := map[string]int{}
			for _, line := range resp.Lines {
				key := loggingLineKey(line)
				batch[key]++
				if batch[key] <= seen[key] {
					continue
				}
				sendLoggingSSE(c.Writer, "line", line)
				lastActivity = time.Now()
			}
			seen = batch
			lastStart = end.Add(-10 * time.Second)
			flusher.Flush()
			_ = h.db.WithContext(c.Request.Context()).Model(&k8smodel.LoggingTailSession{}).
				Where("session_id = ?", sessionID).
				Update("last_access_at", time.Now().UTC()).Error
		}
	}
}

func (h *AddonHandler) DeleteLoggingTailSession(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	sessionID := strings.TrimSpace(c.Param("sessionId"))
	if sessionID == "" {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "sessionId 不能为空")
		return
	}
	var session k8smodel.LoggingTailSession
	err := h.db.WithContext(c.Request.Context()).
		Where("cluster_id = ? AND user_id = ? AND session_id = ?", clusterID, userID, sessionID).
		First(&session).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		writeLoggingError(c, http.StatusNotFound, errorCodeLoggingInvalid, "tail session 不存在")
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取 tail session 失败: " + err.Error()})
		return
	}
	var req loggingContextQueryRequest
	if err := json.Unmarshal([]byte(session.RequestJSON), &req); err != nil {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "tail session 查询条件损坏")
		return
	}
	if err := requireLoggingNamespace(c.Request.Context(), req.Namespace); err != nil {
		writeLoggingQueryPlanError(c, err)
		return
	}
	h.closeLoggingTailSession(c.Request.Context(), sessionID, "client_closed")
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": gin.H{
		"schemaVersion": capability.SchemaVersion,
		"sessionId":     sessionID,
		"status":        "closed",
	}})
}

func (h *AddonHandler) QueryLoggingContextAround(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	var req loggingContextAroundRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "请求参数错误: "+err.Error())
		return
	}
	if err := requireLoggingNamespace(c.Request.Context(), req.Namespace); err != nil {
		writeLoggingQueryPlanError(c, err)
		return
	}
	center, err := parseLoggingLineTimestamp(req.Timestamp)
	if err != nil {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "timestamp 必须是日志行 unixNano 或 RFC3339 时间")
		return
	}
	before := clampLoggingContextLines(req.Before)
	after := clampLoggingContextLines(req.After)
	cfg, _, err := h.loadLoggingAddonConfig(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取 Loki 配置失败: " + err.Error()})
		return
	}
	if !cfg.Bound {
		writeLoggingError(c, http.StatusConflict, errorCodeLoggingNotConfigured, "聚合日志未启用")
		return
	}
	clientset, err := loggingActorClient(c.Request.Context())
	if err != nil {
		writeLoggingError(c, http.StatusForbidden, errorCodeLoggingPermissionDenied, "获取用户集群访问凭据失败: "+err.Error())
		return
	}
	// Context must include neighbouring lines that did not match the search.
	req.Keyword, req.KeywordMode, req.Level = "", "", ""
	req.Keywords, req.KeywordMatch, req.IgnoreCase = nil, "", false
	req.Filters, req.Cursor = nil, ""
	plan, err := h.buildLoggingContextQuery(c.Request.Context(), clientset, cfg, req.loggingContextQueryRequest)
	if err != nil {
		writeLoggingQueryPlanError(c, err)
		return
	}
	window := loggingContextAroundWindow
	maxWindow := time.Duration(normalizeLoggingQueryLimits(cfg.QueryLimits).MaxRangeSeconds) * time.Second / 2
	if window > maxWindow {
		window = maxWindow
	}
	// Persist the actual context window, not the original search range. A
	// history/share replay is a normal forward query over these boundaries.
	req.Start, req.End = center.Add(-window).Format(time.RFC3339Nano), center.Add(window).Format(time.RFC3339Nano)
	req.Limit, req.Direction = before+after+1, "forward"
	req.Before, req.After = before, after
	beforeResp, err := h.executeLoggingRangeQuery(c.Request.Context(), clusterID, h.loggingAccessUserID(cfg, userID), cfg, plan.LogQL, center.Add(-window), center, before, "backward", false, plan.Warnings)
	if err != nil {
		writeLoggingClientError(c, err)
		return
	}
	afterResp, err := h.executeLoggingRangeQuery(c.Request.Context(), clusterID, h.loggingAccessUserID(cfg, userID), cfg, plan.LogQL, center, center.Add(window), after+1, "forward", false, nil)
	if err != nil {
		writeLoggingClientError(c, err)
		return
	}
	lines := mergeLoggingContextLines(beforeResp.Lines, afterResp.Lines)
	resp := loggingQueryResponse{
		SchemaVersion: capability.SchemaVersion,
		QueryID:       loggingQueryID(plan.LogQL, center.Add(-window), center.Add(window), time.Now()),
		Lines:         lines,
		Truncated:     beforeResp.Truncated || afterResp.Truncated,
		Stats: loggingQueryStats{
			TotalLines: len(lines),
			DurationMs: beforeResp.Stats.DurationMs + afterResp.Stats.DurationMs,
		},
		Warnings: append(beforeResp.Warnings, afterResp.Warnings...),
	}
	if err := h.recordLoggingQuery(c.Request.Context(), c, clusterID, loggingAuditPayload{
		QueryID:      resp.QueryID,
		Action:       "context_around",
		Scope:        req.Scope,
		Namespace:    req.Namespace,
		WorkloadKind: req.WorkloadKind,
		WorkloadName: req.WorkloadName,
		Pod:          req.Pod,
		Container:    req.Container,
		StartAt:      timePtr(center.Add(-window)),
		EndAt:        timePtr(center.Add(window)),
		Limit:        before + after + 1,
		Direction:    "around",
		Query:        plan.LogQL,
		Request:      req,
		Warnings:     resp.Warnings,
		ResultLines:  len(resp.Lines),
		Truncated:    resp.Truncated,
		DurationMs:   resp.Stats.DurationMs,
		Status:       "success",
	}); err != nil {
		writeLoggingHistoryPersistError(c)
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": resp})
}

func (h *AddonHandler) ExportLogging(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	var req loggingExportRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "请求参数错误: "+err.Error())
		return
	}
	if err := requireLoggingNamespace(c.Request.Context(), req.Namespace); err != nil {
		writeLoggingQueryPlanError(c, err)
		return
	}
	cfg, _, err := h.loadLoggingAddonConfig(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取 Loki 配置失败: " + err.Error()})
		return
	}
	if !cfg.Bound {
		writeLoggingError(c, http.StatusConflict, errorCodeLoggingNotConfigured, "聚合日志未启用")
		return
	}
	start, end, limit, direction, ok := validateLoggingQueryWindow(c, cfg.QueryLimits, req.Start, req.End, req.Limit, req.Direction)
	if !ok {
		return
	}
	clientset, err := loggingActorClient(c.Request.Context())
	if err != nil {
		writeLoggingError(c, http.StatusForbidden, errorCodeLoggingPermissionDenied, "获取用户集群访问凭据失败: "+err.Error())
		return
	}
	plan, err := h.buildLoggingContextQuery(c.Request.Context(), clientset, cfg, req.loggingContextQueryRequest)
	if err != nil {
		writeLoggingQueryPlanError(c, err)
		return
	}
	resp, err := h.executeLoggingRangeQuery(c.Request.Context(), clusterID, h.loggingAccessUserID(cfg, userID), cfg, plan.LogQL, start, end, limit, direction, false, plan.Warnings)
	if err != nil {
		writeLoggingClientError(c, err)
		return
	}
	if err := h.recordLoggingQuery(c.Request.Context(), c, clusterID, loggingAuditPayload{
		QueryID:      resp.QueryID,
		Action:       "export",
		Scope:        req.Scope,
		Namespace:    req.Namespace,
		WorkloadKind: req.WorkloadKind,
		WorkloadName: req.WorkloadName,
		Pod:          req.Pod,
		Container:    req.Container,
		StartAt:      &start,
		EndAt:        &end,
		Limit:        limit,
		Direction:    direction,
		Query:        plan.LogQL,
		Request:      req,
		Warnings:     resp.Warnings,
		ResultLines:  len(resp.Lines),
		Truncated:    resp.Truncated,
		DurationMs:   resp.Stats.DurationMs,
		Status:       "success",
	}); err != nil {
		writeLoggingHistoryPersistError(c)
		return
	}
	if req.Format == "json" {
		c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="opshub-logs-%s.json"`, time.Now().UTC().Format("20060102-150405")))
		c.JSON(http.StatusOK, resp)
		return
	}
	c.Header("Content-Type", "text/plain; charset=utf-8")
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="opshub-logs-%s.log"`, time.Now().UTC().Format("20060102-150405")))
	c.String(http.StatusOK, formatLoggingExport(resp.Lines))
}

func (h *AddonHandler) ShareLoggingQuery(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	var req loggingShareRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "请求参数错误: "+err.Error())
		return
	}
	req.QueryID = strings.TrimSpace(req.QueryID)
	if req.QueryID == "" {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "queryId 不能为空")
		return
	}
	var record k8smodel.LoggingQueryRecord
	err := h.db.WithContext(c.Request.Context()).Scopes(loggingRecordScope(c.Request.Context())).
		Where("cluster_id = ? AND operator_id = ? AND query_id = ?", clusterID, userID, req.QueryID).
		First(&record).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		writeLoggingError(c, http.StatusNotFound, errorCodeLoggingInvalid, "查询记录不存在")
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取查询记录失败: " + err.Error()})
		return
	}
	shareID := ""
	if record.Shared && record.ShareID != nil && strings.TrimSpace(*record.ShareID) != "" && record.ShareExpire != nil && record.ShareExpire.After(time.Now()) {
		shareID = *record.ShareID
	} else {
		token, err := randomKubernetesSessionID()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "生成分享链接失败: " + err.Error()})
			return
		}
		shareID = "lqs_" + token
		expire := time.Now().UTC().Add(7 * 24 * time.Hour)
		if err := h.db.WithContext(c.Request.Context()).Scopes(loggingRecordScope(c.Request.Context())).Model(&record).Updates(map[string]any{
			"share_id":     &shareID,
			"shared":       true,
			"share_expire": &expire,
		}).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "保存分享链接失败: " + err.Error()})
			return
		}
		record.ShareExpire = &expire
	}
	urlValue := canonicalLoggingShareURL(clusterID, shareID)
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": loggingShareResponse{
		SchemaVersion: capability.SchemaVersion,
		QueryID:       req.QueryID,
		ShareID:       shareID,
		URL:           urlValue,
		ExpiresAt:     formatTimePtr(record.ShareExpire),
	}})
}

func canonicalLoggingShareURL(clusterID uint, shareID string) string {
	query := url.Values{}
	query.Set("clusterId", strconv.FormatUint(uint64(clusterID), 10))
	query.Set("shareId", strings.TrimSpace(shareID))
	return "/kubernetes/logging?" + query.Encode()
}

func (h *AddonHandler) GetLoggingShare(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	if _, ok := GetCurrentUserID(c); !ok {
		return
	}
	shareID := strings.TrimSpace(c.Param("shareId"))
	if shareID == "" {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "shareId 不能为空")
		return
	}
	var record k8smodel.LoggingQueryRecord
	err := h.db.WithContext(c.Request.Context()).Scopes(loggingRecordScope(c.Request.Context())).
		Where("cluster_id = ? AND share_id = ? AND shared = ?", clusterID, shareID, true).
		First(&record).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		writeLoggingError(c, http.StatusNotFound, errorCodeLoggingShareNotFound, "分享链接不存在或已撤销")
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取分享链接失败: " + err.Error()})
		return
	}
	if record.ShareExpire == nil || !record.ShareExpire.After(time.Now()) {
		writeLoggingError(c, http.StatusGone, errorCodeLoggingShareExpired, "分享链接已过期，请联系分享者重新生成")
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": loggingHistoryFromRecord(record)})
}

func (h *AddonHandler) ListLoggingHistory(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	limit := 20
	if raw, supplied := c.GetQuery("limit"); supplied {
		raw = strings.TrimSpace(raw)
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 200 {
			writeLoggingError(c, http.StatusBadRequest, "INVALID_QUERY_FILTER", "limit 必须是 1 到 200 之间的整数")
			return
		}
		limit = parsed
	}
	var records []k8smodel.LoggingQueryRecord
	// Keep automatic histogram audit records out of user query history.
	if err := h.db.WithContext(c.Request.Context()).Scopes(loggingRecordScope(c.Request.Context())).
		Where("cluster_id = ? AND operator_id = ? AND action IN ?", clusterID, userID, []string{"query-range", "context-query", "context_around", "export", "timeline"}).
		Order("created_at DESC").
		Limit(limit).
		Find(&records).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取查询历史失败: " + err.Error()})
		return
	}
	items := make([]loggingHistoryItem, 0, len(records))
	for _, record := range records {
		items = append(items, loggingHistoryFromRecord(record))
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": gin.H{
		"schemaVersion": capability.SchemaVersion,
		"items":         items,
	}})
}

func (h *AddonHandler) recordLoggingQuery(ctx context.Context, c *gin.Context, clusterID uint, payload loggingAuditPayload) error {
	if h == nil {
		return errors.New("logging query history handler is not configured")
	}
	return h.recordLoggingQueryWithDB(ctx, h.db, c, clusterID, payload)
}

func (h *AddonHandler) recordLoggingQueryWithDB(ctx context.Context, db *gorm.DB, c *gin.Context, clusterID uint, payload loggingAuditPayload) error {
	if db == nil {
		return errors.New("logging query history database is not configured")
	}
	if c == nil {
		return errors.New("logging query history request context is not configured")
	}
	userIDValue, exists := c.Get("user_id")
	userID, ok := userIDValue.(uint)
	if !exists || !ok || userID == 0 {
		return errors.New("logging query history actor is not configured")
	}
	queryID := strings.TrimSpace(payload.QueryID)
	if queryID == "" {
		return errors.New("logging query history query id is empty")
	}
	status := firstNonEmpty(payload.Status, "success")
	record := k8smodel.LoggingQueryRecord{
		QueryID:      queryID,
		ClusterID:    uint64(clusterID),
		AddonKey:     addonKeyLogging,
		Action:       payload.Action,
		Scope:        payload.Scope,
		Namespace:    payload.Namespace,
		WorkloadKind: payload.WorkloadKind,
		WorkloadName: payload.WorkloadName,
		Pod:          payload.Pod,
		Container:    payload.Container,
		StartAt:      payload.StartAt,
		EndAt:        payload.EndAt,
		Limit:        payload.Limit,
		Direction:    payload.Direction,
		RawLogQL:     payload.RawLogQL,
		QueryHash:    loggingHash(payload.Query),
		RequestJSON:  sanitizeLoggingAuditRequest(payload.Request),
		WarningsJSON: mustJSON(payload.Warnings),
		ResultLines:  payload.ResultLines,
		Truncated:    payload.Truncated,
		DurationMs:   payload.DurationMs,
		Status:       status,
		ErrorCode:    payload.ErrorCode,
		OperatorID:   uint64(userID),
		OperatorName: currentKubernetesUsername(c),
		ClientIP:     c.ClientIP(),
	}
	if err := db.WithContext(ctx).Create(&record).Error; err != nil {
		return fmt.Errorf("persist logging query history: %w", err)
	}
	return nil
}

func writeLoggingQueryPlanError(c *gin.Context, err error) {
	if errors.Is(err, errLoggingDataScopeUnconfirmed) {
		writeLoggingError(c, http.StatusForbidden, "LOGGING_DATA_SCOPE_UNCONFIRMED", err.Error())
		return
	}
	if k8serrors.IsForbidden(err) {
		writeLoggingError(c, http.StatusForbidden, errorCodeLoggingPermissionDenied, "权限不足：你没有权限查询该资源的聚合日志")
		return
	}
	if errors.Is(err, errLoggingLabelIncompatible) {
		writeLoggingError(c, http.StatusUnprocessableEntity, errorCodeLoggingLabelIncompatible, err.Error())
		return
	}
	writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, err.Error())
}

func (h *AddonHandler) expireLoggingTailSessions(ctx context.Context, now time.Time) {
	_ = h.db.WithContext(ctx).Model(&k8smodel.LoggingTailSession{}).
		Where("status = ? AND expires_at < ?", "active", now).
		Updates(map[string]any{"status": "expired", "close_reason": "expired", "closed_at": now}).Error
}

func (h *AddonHandler) closeLoggingTailSession(ctx context.Context, sessionID string, reason string) {
	now := time.Now().UTC()
	_ = h.db.WithContext(ctx).Model(&k8smodel.LoggingTailSession{}).
		Where("session_id = ? AND status = ?", sessionID, "active").
		Updates(map[string]any{"status": "closed", "close_reason": reason, "closed_at": now}).Error
}

func (h *AddonHandler) loggingTailSessionActive(ctx context.Context, sessionID string) bool {
	var count int64
	if err := h.db.WithContext(ctx).Model(&k8smodel.LoggingTailSession{}).
		Where("session_id = ? AND status = ?", sessionID, "active").
		Count(&count).Error; err != nil {
		return false
	}
	return count > 0
}

func sendLoggingSSE(w http.ResponseWriter, event string, value any) {
	raw, _ := json.Marshal(value)
	_, _ = fmt.Fprintf(w, "event: %s\n", event)
	_, _ = fmt.Fprintf(w, "data: %s\n\n", raw)
}

func loggingLineKey(line loggingLogLine) string {
	identity, _ := json.Marshal([]any{line.UnixNano, line.Namespace, line.Pod, line.Container, line.Labels, line.Message})
	sum := sha256.Sum256(identity)
	return hex.EncodeToString(sum[:])
}

func parseLoggingLineTimestamp(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, fmt.Errorf("empty timestamp")
	}
	if ns, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return time.Unix(0, ns).UTC(), nil
	}
	return parseLoggingAPITime(raw)
}

func clampLoggingContextLines(value int) int {
	if value <= 0 {
		return 50
	}
	if value > 50 {
		return 50
	}
	return value
}

func mergeLoggingContextLines(before []loggingLogLine, after []loggingLogLine) []loggingLogLine {
	out := make([]loggingLogLine, 0, len(before)+len(after))
	// Loki returns [start, end): the before query excludes the anchor timestamp,
	// and the after query includes it. These windows never overlap. Identical
	// entries inside either response are real occurrences, not boundary replay.
	out = append(out, before...)
	out = append(out, after...)
	sort.SliceStable(out, func(i, j int) bool {
		left, _ := strconv.ParseInt(out[i].UnixNano, 10, 64)
		right, _ := strconv.ParseInt(out[j].UnixNano, 10, 64)
		return left < right
	})
	return out
}

func formatLoggingExport(lines []loggingLogLine) string {
	var builder strings.Builder
	for _, line := range lines {
		builder.WriteString(firstNonEmpty(line.Timestamp, line.UnixNano))
		builder.WriteByte('\t')
		builder.WriteString(firstNonEmpty(line.Level, "-"))
		builder.WriteByte('\t')
		builder.WriteString(firstNonEmpty(line.Namespace, "-"))
		builder.WriteByte('\t')
		builder.WriteString(firstNonEmpty(line.Pod, "-"))
		builder.WriteByte('\t')
		builder.WriteString(firstNonEmpty(line.Container, "-"))
		builder.WriteByte('\t')
		builder.WriteString(strings.ReplaceAll(line.Message, "\n", "\\n"))
		builder.WriteByte('\n')
	}
	return builder.String()
}

func loggingHistoryFromRecord(record k8smodel.LoggingQueryRecord) loggingHistoryItem {
	request := map[string]any{}
	if strings.TrimSpace(record.RequestJSON) != "" {
		_ = json.Unmarshal([]byte(record.RequestJSON), &request)
	}
	shareID := ""
	if record.ShareID != nil {
		shareID = *record.ShareID
	}
	return loggingHistoryItem{
		SchemaVersion: capability.SchemaVersion,
		QueryID:       record.QueryID,
		ShareID:       shareID,
		Action:        record.Action,
		Scope:         record.Scope,
		Namespace:     record.Namespace,
		WorkloadKind:  record.WorkloadKind,
		WorkloadName:  record.WorkloadName,
		Pod:           record.Pod,
		Container:     record.Container,
		StartAt:       formatTimePtr(record.StartAt),
		EndAt:         formatTimePtr(record.EndAt),
		Limit:         record.Limit,
		Direction:     record.Direction,
		RawLogQL:      record.RawLogQL,
		ResultLines:   record.ResultLines,
		Truncated:     record.Truncated,
		DurationMs:    record.DurationMs,
		Status:        record.Status,
		ErrorCode:     record.ErrorCode,
		Request:       request,
		CreatedAt:     record.CreatedAt.Format(time.RFC3339),
	}
}

func loggingHash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func loggingErrorCodeFromError(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.DeadlineExceeded) || strings.Contains(strings.ToLower(err.Error()), "timeout") || strings.Contains(strings.ToLower(err.Error()), "deadline") {
		return errorCodeLoggingLokiTimeout
	}
	return errorCodeLoggingLokiUnavailable
}

func sanitizeLoggingAuditRequest(value any) string {
	switch req := value.(type) {
	case loggingContextQueryRequest:
		req.Cursor = ""
		return mustJSON(req)
	case loggingRangeQueryRequest:
		req.Query = ""
		return mustJSON(req)
	case *loggingRangeQueryRequest:
		if req == nil {
			return "{}"
		}
		copyReq := *req
		copyReq.Query = ""
		return mustJSON(copyReq)
	default:
		return mustJSON(value)
	}
}

func mustJSON(value any) string {
	if value == nil {
		return "{}"
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return "{}"
	}
	return string(raw)
}

func timePtr(value time.Time) *time.Time {
	return &value
}
