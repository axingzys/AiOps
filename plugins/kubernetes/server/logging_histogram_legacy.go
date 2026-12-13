package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

func loggingNegativeOffsetUnsupported(err error) bool {
	var failure *loggingConnectionError
	if !errors.As(err, &failure) || failure.code != errorCodeLoggingQueryRejected || failure.cause == nil {
		return false
	}
	message := strings.ToLower(failure.cause.Error())
	// Kubernetes wraps a text/plain proxy error in a generic StatusError; the
	// actual Loki parser message is in its causes rather than Error().
	if cause, ok := k8serrors.StatusCause(failure.cause, metav1.CauseTypeUnexpectedServerResponse); ok {
		message += " " + strings.ToLower(cause.Message)
	}
	return strings.Contains(message, "unexpected -") && strings.Contains(message, "expecting duration")
}

// Loki 2.6 rejects negative offsets. Only that parser error selects this path;
// permission failures, timeouts and unrelated query errors must not fan out.
func (h *AddonHandler) executeLoggingLegacyHistogram(ctx context.Context, clusterID, userID uint, cfg loggingAddonConfig, query string, start, end time.Time, resp loggingHistogramResponse) (loggingHistogramResponse, error) {
	var clientset *kubernetes.Clientset
	if cfg.Endpoint.Type == loggingEndpointClusterService {
		var err error
		clientset, err = h.loggingReadClientset(ctx, clusterID, userID)
		if err != nil {
			return loggingHistogramResponse{}, classifyLoggingConnectionError(err)
		}
	}
	group, ctx := errgroup.WithContext(ctx)
	// Each instant expression is also sharded inside Loki. Keep concurrency low
	// enough for the older query frontend's outstanding-request limit.
	group.SetLimit(2)
	interval := time.Duration(resp.IntervalMs) * time.Millisecond
	for i := range resp.Buckets {
		group.Go(func() error {
			if err := ctx.Err(); err != nil {
				return err
			}
			from := start.Add(time.Duration(i) * interval)
			to := from.Add(interval)
			if to.After(end) {
				to = end
			}
			count, err := h.queryLoggingLegacyHistogramBucket(ctx, clusterID, userID, cfg, query, from, to, clientset)
			if err != nil {
				return err
			}
			resp.Buckets[i].Count = count
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		return loggingHistogramResponse{}, err
	}
	resp.TotalLines = 0
	for _, bucket := range resp.Buckets {
		if bucket.Count > math.MaxInt64-resp.TotalLines {
			return loggingHistogramResponse{}, fmt.Errorf("Loki 趋势计数超出有效范围")
		}
		resp.TotalLines += bucket.Count
	}
	return resp, nil
}

func (h *AddonHandler) queryLoggingLegacyHistogramBucket(ctx context.Context, clusterID, userID uint, cfg loggingAddonConfig, query string, start, end time.Time, clientset *kubernetes.Clientset) (int64, error) {
	// In Loki 2.6 an instant sample request excludes its end, while the range
	// iterator excludes its start. A plain count at end-1ns drops the last ns;
	// a count at end drops the exact start. Subtract a 1ms prefix instead:
	// (start-1ms, end) - (start-1ms, start) = [start, end).
	// Integer-ms positive offsets keep both vectors' sample timestamps equal.
	// Return both counts with an internal label and subtract locally, so an
	// empty prefix cannot discard the wide count during vector matching.
	widthMs := end.Sub(start).Milliseconds()
	grouping := loggingHistogramGrouping(cfg)
	partLabel := "__opshub_histogram_part"
	for strings.Contains(","+grouping+",", ","+partLabel+",") {
		partLabel += "_"
	}
	aggregate := "sum by (" + grouping + ") (count_over_time("
	wide := aggregate + query + "[" + strconv.FormatInt(widthMs+1, 10) + "ms]))"
	prefix := aggregate + query + "[1ms] offset " + strconv.FormatInt(widthMs, 10) + "ms))"
	params := url.Values{
		"query": {"label_replace(" + wide + ", \"" + partLabel + "\", \"window\", \"\", \"\") or label_replace(" + prefix + ", \"" + partLabel + "\", \"prefix\", \"\", \"\")"},
		"time":  {strconv.FormatInt(end.UnixNano(), 10)},
	}
	raw, _, err := h.loggingLokiRawWithClient(ctx, clusterID, userID, cfg, http.MethodGet, "/loki/api/v1/query", params, nil, clientset)
	if err != nil {
		return 0, err
	}
	var result struct {
		Status string `json:"status"`
		Data   struct {
			ResultType string `json:"resultType"`
			Result     []struct {
				Metric map[string]string `json:"metric"`
				Value  []json.RawMessage `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return 0, fmt.Errorf("解析 Loki 聚合响应失败: %w", err)
	}
	if result.Status != "success" || result.Data.ResultType != "vector" {
		return 0, fmt.Errorf("Loki 单点聚合响应无效")
	}
	counts := map[string]int64{"window": 0, "prefix": 0}
	for _, series := range result.Data.Result {
		if err := validateLoggingResultScope(ctx, cfg, series.Metric); err != nil {
			return 0, err
		}
		part := series.Metric[partLabel]
		if _, ok := counts[part]; !ok {
			return 0, fmt.Errorf("Loki 趋势数据包含无效的统计窗口")
		}
		var seconds float64
		var text string
		if len(series.Value) != 2 || json.Unmarshal(series.Value[0], &seconds) != nil || json.Unmarshal(series.Value[1], &text) != nil {
			return 0, fmt.Errorf("Loki 趋势数据格式无效")
		}
		amount, err := strconv.ParseFloat(text, 64)
		if int64(math.Round(seconds*1000)) != end.UnixMilli() || err != nil || math.IsNaN(amount) || math.IsInf(amount, 0) || amount < 0 || amount != math.Trunc(amount) || amount > 1<<53 || int64(amount) > math.MaxInt64-counts[part] {
			return 0, fmt.Errorf("Loki 趋势数据超出请求区间或包含无效计数")
		}
		counts[part] += int64(amount)
	}
	if counts["prefix"] > counts["window"] {
		return 0, fmt.Errorf("Loki 趋势数据包含无效的统计窗口计数")
	}
	return counts["window"] - counts["prefix"], nil
}
