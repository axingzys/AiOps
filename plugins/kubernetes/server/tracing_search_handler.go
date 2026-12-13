package server

import (
	"context"
	"errors"
	"net/url"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
)

const (
	tracingSearchLookupTimeout      = 12 * time.Second
	tracingSearchVerifyTimeout      = 15 * time.Second
	tracingAPMSearchLookupTimeout   = 24 * time.Second
	tracingAPMSearchVerifyTimeout   = 26 * time.Second
	tracingSearchRecheckTime        = 5 * time.Second
	tracingSearchHotWindowThreshold = 15 * time.Minute
	tracingSearchHotWindow          = 10 * time.Minute
	tracingSearchHotLookupCap       = 8 * time.Second
	tracingSearchHotVerifyCap       = 10 * time.Second
	tempoCompatCacheTTL             = 30 * time.Minute
)

type tempoCompatCacheKey struct {
	clusterID  uint
	generation uint64
	connection tracingConnection
}

func (h *AddonHandler) isTempoCompatCached(key tempoCompatCacheKey, now time.Time) bool {
	raw, ok := h.tempoCompatCache.Load(key)
	if !ok {
		return false
	}
	expiresAt, ok := raw.(time.Time)
	if !ok || !now.Before(expiresAt) {
		h.tempoCompatCache.Delete(key)
		return false
	}
	return true
}

func (h *AddonHandler) markTempoCompatCached(key tempoCompatCacheKey, now time.Time) {
	h.tempoCompatCache.Store(key, now.Add(tempoCompatCacheTTL))
}

func (h *AddonHandler) executeTempoSearchLookup(
	lookupCtx context.Context,
	executor tracingQueryExecutor,
	connection tracingConnection,
	compatKey tempoCompatCacheKey,
	request service.TraceSearchRequest,
) ([]byte, url.Values, bool, error) {
	query, err := service.BuildTraceSearchQuery(request, connection.DataScope)
	if err != nil {
		return nil, nil, false, err
	}
	fallback, fallbackErr := service.BuildCompatibleTraceSearchQuery(request, connection.DataScope)
	hasFallback := fallbackErr == nil && fallback.Get("q") != query.Get("q")
	now := time.Now()
	if hasFallback && h.isTempoCompatCached(compatKey, now) {
		raw, err := tracingServiceGET(lookupCtx, executor, connection, "api/search", fallback, service.TraceSearchMaxBytes)
		return raw, fallback, err == nil, err
	}
	raw, err := tracingServiceGET(lookupCtx, executor, connection, "api/search", query, service.TraceSearchMaxBytes)
	compatible := false
	// Older Tempo versions reject scoped intrinsics with HTTP 400. Retry once
	// within the same lookup budget, preserving namespace, cluster and service
	// constraints, and cache compatibility for this connection generation.
	var upstreamStatus k8serrors.APIStatus
	if errors.As(err, &upstreamStatus) && upstreamStatus.Status().Code == 400 && hasFallback {
		raw, err = tracingServiceGET(lookupCtx, executor, connection, "api/search", fallback, service.TraceSearchMaxBytes)
		if err == nil {
			compatible = true
			query = fallback
			h.markTempoCompatCached(compatKey, now)
		}
	}
	return raw, query, compatible, err
}

// SearchTracingTraces never returns Tempo's search metadata directly. Every row
// comes from a complete trace whose resources passed the same access checks as
// a direct lookup. Unknown query keys (including q) are rejected before access.
func (h *AddonHandler) SearchTracingTraces(c *gin.Context) {
	scope, ok := tracingRequestScope(c)
	if !ok {
		return
	}
	clusterID, ok := parseClusterIDParam(c, "id")
	if !ok {
		return
	}
	values, err := url.ParseQuery(c.Request.URL.RawQuery)
	if err != nil {
		tracingError(c, 400, "TRACE_SEARCH_INVALID", "搜索参数格式无效")
		return
	}
	request, err := service.ParseTraceSearchRequest(values, time.Now())
	if err != nil {
		tracingError(c, 400, "TRACE_SEARCH_INVALID", "请选择业务命名空间和不超过 24 小时的时间范围；结果上限为 20 条，耗时为非负毫秒")
		return
	}
	if !scope.allows(request.Namespace) {
		tracingError(c, 403, "TRACE_SCOPE_DENIED", "没有所选命名空间的链路读取权限")
		return
	}
	lookupTimeout, verifyTimeout := tracingSearchLookupTimeout, tracingSearchVerifyTimeout
	if request.HasAPMDrilldownScope() {
		// A scoped historical drilldown can read stored Tempo blocks for both
		// metadata and candidates. Keep the two budgets separate and bounded.
		lookupTimeout, verifyTimeout = tracingAPMSearchLookupTimeout, tracingAPMSearchVerifyTimeout
	}
	workTimeout := lookupTimeout + verifyTimeout
	ctx, cancel := context.WithTimeout(c.Request.Context(), workTimeout+tracingSearchRecheckTime)
	defer cancel()
	workCtx, cancelWork := context.WithTimeout(ctx, workTimeout)
	defer cancelWork()
	configured, generation, err := h.loadTracingConnection(workCtx, clusterID)
	if err != nil {
		tracingError(c, 503, "TRACING_CONFIGURATION_UNAVAILABLE", "暂时无法读取链路连接配置")
		return
	}
	if configured == nil {
		tracingError(c, 503, "TRACING_NOT_CONFIGURED", "当前集群尚未接入链路数据源")
		return
	}
	connection, err := h.apmTraceConnection(workCtx, clusterID, configured, request.APMSignal)
	if err != nil {
		writeTracingUpstreamError(c, err)
		return
	}
	if _, err := service.BuildTraceSearchQuery(request, connection.DataScope); err != nil {
		tracingError(c, 400, "TRACE_SEARCH_INVALID", "当前数据范围不支持安全搜索，请检查集群隔离属性")
		return
	}
	executor, err := h.tracingExecutor(workCtx, clusterID, *connection)
	if err != nil {
		writeTracingUpstreamError(c, err)
		return
	}
	defer executor.Close()
	compatKey := tempoCompatCacheKey{clusterID: clusterID, generation: generation, connection: *connection}
	access := service.TraceAccess{AllNamespaces: scope.AllNamespaces, Namespaces: scope.Namespaces, Namespace: request.Namespace, ClusterUID: executor.ClusterUID, DataScope: connection.DataScope}

	var (
		response   service.TraceSearchResponse
		compatible bool
		resolved   bool
	)
	// For broad windows (>15m, e.g. 1h/24h APM drilldowns), probe the recent 10m
	// hot ingester/head-block slice first so active incidents return in 1–3s
	// instead of scanning cold object-store blocks; fall back transparently to
	// the full window when the recent slice has 0 verified matches.
	if request.End.Sub(request.Start) > tracingSearchHotWindowThreshold {
		hotReq := request
		hotReq.Start = request.End.Add(-tracingSearchHotWindow)
		hotLookupBudget := min(lookupTimeout/2, tracingSearchHotLookupCap)
		hotLookupCtx, stopHotLookup := context.WithTimeout(workCtx, hotLookupBudget)
		hotRaw, hotQuery, hotCompat, hotErr := h.executeTempoSearchLookup(hotLookupCtx, executor, *connection, compatKey, hotReq)
		stopHotLookup()
		if hotErr != nil && !errors.Is(hotErr, context.DeadlineExceeded) {
			if tracingSearchUnsupported(hotErr) {
				for _, path := range []string{"ready", "api/echo"} {
					if _, probeErr := tracingServiceGET(ctx, executor, *connection, path, nil, 4096); probeErr != nil {
						writeTracingUpstreamError(c, probeErr)
						return
					}
				}
				tracingError(c, 501, "TRACE_SEARCH_UNSUPPORTED", "当前数据源不支持受控 TraceQL 搜索，可继续使用 Trace ID 查询")
				return
			}
			writeTracingUpstreamError(c, hotErr)
			return
		}
		if hotErr == nil {
			hotIDs, hotBounded, parseErr := service.ParseTempoSearchCandidates(hotRaw, hotReq.Limit)
			if parseErr != nil {
				writeTracingUpstreamError(c, parseErr)
				return
			}
			if len(hotIDs) > 0 {
				hotTraceQuery := url.Values{"start": hotQuery["start"], "end": hotQuery["end"]}
				hotVerifyBudget := min(verifyTimeout/2, tracingSearchHotVerifyCap)
				hotVerifyCtx, stopHotVerify := context.WithTimeout(workCtx, hotVerifyBudget)
				hotResponse := service.VerifyTraceSearchCandidates(hotVerifyCtx, hotIDs, hotBounded, request, access, func(fetchCtx context.Context, traceID string) ([]byte, error) {
					return tracingServiceGET(fetchCtx, executor, *connection, "api/traces/"+traceID, hotTraceQuery, service.TraceSearchCandidateMaxBytes)
				})
				stopHotVerify()
				if len(hotResponse.Results) > 0 {
					hotResponse.Truncated = true
					hotResponse.Warnings = append(hotResponse.Warnings, "已优先返回最近 10 分钟内的活跃匹配链路以加快响应；如需查找更早时段，可将结束时间前移缩小范围。")
					response = hotResponse
					compatible = hotCompat
					resolved = true
				}
			}
		}
	}

	if !resolved {
		// Metadata lookup has its own budget, leaving time to read and authorize
		// complete candidates even when Tempo searches older blocks.
		lookupCtx, stopLookup := context.WithTimeout(workCtx, lookupTimeout)
		raw, query, fullCompat, err := h.executeTempoSearchLookup(lookupCtx, executor, *connection, compatKey, request)
		stopLookup()
		if err != nil {
			if tracingSearchUnsupported(err) {
				// A missing Kubernetes Service must not be labeled unsupported search.
				for _, path := range []string{"ready", "api/echo"} {
					if _, probeErr := tracingServiceGET(ctx, executor, *connection, path, nil, 4096); probeErr != nil {
						writeTracingUpstreamError(c, probeErr)
						return
					}
				}
				tracingError(c, 501, "TRACE_SEARCH_UNSUPPORTED", "当前数据源不支持受控 TraceQL 搜索，可继续使用 Trace ID 查询")
				return
			}
			writeTracingUpstreamError(c, err)
			return
		}
		ids, bounded, err := service.ParseTempoSearchCandidates(raw, request.Limit)
		if err != nil {
			writeTracingUpstreamError(c, err)
			return
		}
		traceQuery := url.Values{"start": query["start"], "end": query["end"]}
		verifyCtx, stopVerify := context.WithTimeout(workCtx, verifyTimeout)
		response = service.VerifyTraceSearchCandidates(verifyCtx, ids, bounded, request, access, func(fetchCtx context.Context, traceID string) ([]byte, error) {
			return tracingServiceGET(fetchCtx, executor, *connection, "api/traces/"+traceID, traceQuery, service.TraceSearchCandidateMaxBytes)
		})
		stopVerify()
		compatible = fullCompat
	}
	if compatible && (request.MinDurationNs != nil || request.MaxDurationNs != nil) {
		response.Warnings = append(response.Warnings, "当前 Tempo 使用兼容搜索，耗时条件按候选的完整链路校验；候选数量受限，可缩小时间范围以查找更多结果。")
	}
	if ctx.Err() != nil {
		writeTracingUpstreamError(c, ctx.Err())
		return
	}
	current, currentGeneration, err := h.loadTracingConnection(ctx, clusterID)
	if err != nil || current == nil || *current != *configured || currentGeneration != generation {
		tracingError(c, 409, "TRACING_CONNECTION_CHANGED", "搜索期间链路连接已改变，请刷新后重试")
		return
	}
	if err := executor.ValidateCurrent(ctx); err != nil {
		writeTracingUpstreamError(c, err)
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": response})
}

func tracingSearchUnsupported(err error) bool {
	var status k8serrors.APIStatus
	if !errors.As(err, &status) {
		return false
	}
	switch status.Status().Code {
	case 400, 404, 405, 501:
		return true
	default:
		return false
	}
}
