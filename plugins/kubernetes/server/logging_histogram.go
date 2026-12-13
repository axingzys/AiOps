package server

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

type loggingHistogramBucket struct {
	Start string `json:"start"`
	End   string `json:"end"`
	Count int64  `json:"count"`
}

type loggingHistogramResponse struct {
	Buckets    []loggingHistogramBucket `json:"buckets"`
	TotalLines int64                    `json:"totalLines"`
	IntervalMs int64                    `json:"intervalMs"`
	Warnings   []string                 `json:"warnings,omitempty"`
}

func (h *AddonHandler) QueryLoggingHistogram(c *gin.Context) {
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
		writeLoggingError(c, http.StatusInternalServerError, errorCodeLoggingInvalid, "读取 Loki 配置失败")
		return
	}
	if !cfg.Bound {
		writeLoggingError(c, http.StatusConflict, errorCodeLoggingNotConfigured, "聚合日志未启用")
		return
	}
	// Histogram aggregation covers the whole window, independent of page size/cursor.
	start, end, _, _, ok := validateLoggingQueryWindow(c, cfg.QueryLimits, req.Start, req.End, 1, "forward")
	if !ok {
		return
	}
	if end.Sub(start)%time.Millisecond != 0 {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "趋势图查询时间跨度须为整数毫秒")
		return
	}
	client, err := loggingActorClient(c.Request.Context())
	if err != nil {
		writeLoggingQueryPlanError(c, err)
		return
	}
	plan, err := h.buildLoggingContextQuery(c.Request.Context(), client, cfg, req)
	if err != nil {
		writeLoggingQueryPlanError(c, err)
		return
	}
	started := time.Now()
	resp, err := h.executeLoggingHistogram(c.Request.Context(), clusterID, h.loggingAccessUserID(cfg, userID), cfg, plan, start, end)
	if err != nil {
		writeLoggingClientError(c, err)
		return
	}
	req.Cursor = ""
	if err := h.recordLoggingQuery(c.Request.Context(), c, clusterID, loggingAuditPayload{
		QueryID: loggingQueryID(plan.LogQL, start, end, started), Action: "histogram", Scope: req.Scope,
		Namespace: req.Namespace, WorkloadKind: req.WorkloadKind, WorkloadName: req.WorkloadName,
		Pod: req.Pod, Container: req.Container, StartAt: &start, EndAt: &end,
		Query: plan.LogQL, Request: req, Warnings: resp.Warnings, DurationMs: time.Since(started).Milliseconds(), Status: "success",
	}); err != nil {
		writeLoggingHistoryPersistError(c)
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": resp})
}

func (h *AddonHandler) executeLoggingHistogram(ctx context.Context, clusterID, userID uint, cfg loggingAddonConfig, plan loggingQueryPlan, start, end time.Time) (loggingHistogramResponse, error) {
	duration := end.Sub(start)
	if duration <= 0 || duration%time.Millisecond != 0 {
		return loggingHistogramResponse{}, fmt.Errorf("趋势图查询时间跨度须为正整数毫秒")
	}
	// Range queries and any legacy fallback share one total timeout budget.
	ctx, cancel := context.WithTimeout(ctx, time.Duration(normalizeLoggingQueryLimits(cfg.QueryLimits).TimeoutSeconds)*time.Second)
	defer cancel()
	intervalMs := (duration.Milliseconds() + 59) / 60
	interval := time.Duration(intervalMs) * time.Millisecond
	resp := loggingHistogramResponse{Buckets: []loggingHistogramBucket{}, IntervalMs: intervalMs, Warnings: append([]string(nil), plan.Warnings...)}
	for from := start; from.Before(end); from = from.Add(interval) {
		to := from.Add(interval)
		if to.After(end) {
			to = end
		}
		resp.Buckets = append(resp.Buckets, loggingHistogramBucket{Start: from.UTC().Format(time.RFC3339Nano), End: to.UTC().Format(time.RFC3339Nano)})
	}
	full := int(duration / interval)
	if full > 0 {
		counts, err := h.queryLoggingHistogramBuckets(ctx, clusterID, userID, cfg, plan.LogQL, start.Add(interval).Add(-time.Nanosecond), interval, full)
		if err != nil {
			if loggingNegativeOffsetUnsupported(err) {
				return h.executeLoggingLegacyHistogram(ctx, clusterID, userID, cfg, plan.LogQL, start, end, resp)
			}
			return resp, err
		}
		for i, count := range counts {
			resp.Buckets[i].Count = count
		}
	}
	if remainder := duration % interval; remainder > 0 {
		counts, err := h.queryLoggingHistogramBuckets(ctx, clusterID, userID, cfg, plan.LogQL, end.Add(-time.Nanosecond), remainder, 1)
		if err != nil {
			if loggingNegativeOffsetUnsupported(err) {
				return h.executeLoggingLegacyHistogram(ctx, clusterID, userID, cfg, plan.LogQL, start, end, resp)
			}
			return resp, err
		}
		resp.Buckets[len(resp.Buckets)-1].Count = counts[0]
	}
	for _, bucket := range resp.Buckets {
		resp.TotalLines += bucket.Count
	}
	return resp, nil
}

func (h *AddonHandler) queryLoggingHistogramBuckets(ctx context.Context, clusterID, userID uint, cfg loggingAddonConfig, query string, firstEnd time.Time, interval time.Duration, count int) ([]int64, error) {
	// Preserve scope labels through aggregation so the response can be checked too.
	// Loki's query frontend aligns metric evaluation to epoch step boundaries.
	// Evaluate on that grid and use a negative offset to move the actual log
	// window to [bucket.start, bucket.end). Submillisecond positive offsets lose
	// a millisecond when Loki forms sample timestamps; negative offsets preserve
	// both the exact nanosecond log bounds and the aligned output timestamps.
	stepMs := interval.Milliseconds()
	evaluationStart := time.UnixMilli(firstEnd.UnixMilli() / stepMs * stepMs)
	offset := evaluationStart.Sub(firstEnd)
	if offset == 0 {
		// Always exercise negative-offset support, even for exact grid boundaries.
		// Otherwise Loki 2.6 accepts this query but drops the final nanosecond.
		evaluationStart = evaluationStart.Add(-interval)
		offset = -interval
	}
	query = "sum by (" + loggingHistogramGrouping(cfg) + ") (count_over_time(" + query + "[" + strconv.FormatInt(stepMs, 10) + "ms] offset " + strconv.FormatInt(offset.Nanoseconds(), 10) + "ns))"
	params := url.Values{"query": {query}, "start": {strconv.FormatInt(evaluationStart.UnixNano(), 10)},
		"end":  {strconv.FormatInt(evaluationStart.Add(time.Duration(count-1)*interval).UnixNano(), 10)},
		"step": {strconv.FormatFloat(interval.Seconds(), 'f', 3, 64)}}
	raw, _, err := h.loggingLokiRaw(ctx, clusterID, userID, cfg, http.MethodGet, "/loki/api/v1/query_range", params, nil)
	if err != nil {
		return nil, err
	}
	var result struct {
		Status string `json:"status"`
		Error  string `json:"error"`
		Data   struct {
			ResultType string `json:"resultType"`
			Result     []struct {
				Metric map[string]string   `json:"metric"`
				Values [][]json.RawMessage `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, fmt.Errorf("解析 Loki 聚合响应失败: %w", err)
	}
	if result.Status != "success" || result.Data.ResultType != "matrix" {
		return nil, fmt.Errorf("Loki 趋势聚合失败: %s", firstNonEmpty(result.Error, result.Status))
	}
	counts := make([]int64, count)
	for _, series := range result.Data.Result {
		if err := validateLoggingResultScope(ctx, cfg, series.Metric); err != nil {
			return nil, err
		}
		seen := map[int]bool{}
		for _, value := range series.Values {
			if len(value) != 2 {
				return nil, fmt.Errorf("Loki 趋势数据格式无效")
			}
			var seconds float64
			var text string
			if json.Unmarshal(value[0], &seconds) != nil || json.Unmarshal(value[1], &text) != nil {
				return nil, fmt.Errorf("Loki 趋势数据格式无效")
			}
			millis := int64(math.Round(seconds * 1000))
			delta := millis - evaluationStart.UnixMilli()
			idx := int(delta / interval.Milliseconds())
			amount, err := strconv.ParseFloat(text, 64)
			if delta < 0 || delta%interval.Milliseconds() != 0 || idx >= count || seen[idx] || err != nil || math.IsNaN(amount) || math.IsInf(amount, 0) || amount < 0 || amount != math.Trunc(amount) || amount > 1<<53 {
				return nil, fmt.Errorf("Loki 趋势数据超出请求区间或包含无效计数")
			}
			seen[idx] = true
			counts[idx] += int64(amount)
		}
	}
	return counts, nil
}

func loggingHistogramGrouping(cfg loggingAddonConfig) string {
	namespaceLabel := "namespace"
	if actual := cfg.LabelMapping[namespaceLabel]; actual != "" {
		namespaceLabel = actual
	}
	group := []string{namespaceLabel}
	if cfg.DataScope.Mode == "shared" {
		group = append(group, cfg.DataScope.ClusterLabel)
	}
	return strings.Join(group, ",")
}
