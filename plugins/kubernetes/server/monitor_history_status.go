package server

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/kubernetes"
)

type historyMetricStatus struct {
	Status     string `json:"status"`
	ReasonCode string `json:"reasonCode,omitempty"`
	Message    string `json:"message,omitempty"`
}

type historyMetricResult struct {
	Values map[int64]float64
	Status historyMetricStatus
}

type prometheusMultipleSeriesError struct{}

func (*prometheusMultipleSeriesError) Error() string {
	return "Prometheus 返回多条未聚合序列，无法确定单条曲线"
}

func historyErrorStatus(err error) historyMetricStatus {
	state := historyMetricStatus{Status: "error", ReasonCode: "PROMETHEUS_QUERY_FAILED", Message: "历史指标查询失败"}
	var scopeErr *prometheusScopeError
	var multiple *prometheusMultipleSeriesError
	switch {
	case errors.As(err, &scopeErr):
		state.ReasonCode, state.Message = scopeErr.Code, scopeErr.Message
	case errors.As(err, &multiple):
		state.ReasonCode, state.Message = "PROMETHEUS_MULTIPLE_SERIES", multiple.Error()
	case apierrors.IsForbidden(err) || strings.Contains(err.Error(), "403"):
		state.ReasonCode, state.Message = "PROMETHEUS_FORBIDDEN", "当前账号没有读取历史指标的权限；Service 代理需要单独的读取授权"
	case apierrors.IsUnauthorized(err) || strings.Contains(err.Error(), "401"):
		state.ReasonCode, state.Message = "PROMETHEUS_UNAUTHORIZED", "监控连接认证失败；当前外部连接尚不支持 Basic、Bearer 或 mTLS 凭据"
	case errors.Is(err, context.DeadlineExceeded):
		state.ReasonCode, state.Message = "PROMETHEUS_QUERY_TIMEOUT", "历史指标查询超时"
	}
	return state
}

func queryHistoryMetrics(ctx context.Context, clientset *kubernetes.Clientset, candidate prometheusServiceCandidate, queries map[string]string, start, end time.Time, step int) map[string]historyMetricResult {
	results := make(map[string]historyMetricResult, len(queries))
	var mutex sync.Mutex
	var workers sync.WaitGroup
	for key, query := range queries {
		workers.Add(1)
		go func(key, query string) {
			defer workers.Done()
			result := historyMetricResult{Values: map[int64]float64{}, Status: historyMetricStatus{Status: "no_data", ReasonCode: "PROMETHEUS_NO_DATA", Message: "当前资源和时间范围内暂无数据"}}
			if query != "" {
				values, err := prometheusRangeQuery(ctx, clientset, candidate, query, start, end, step)
				if err != nil {
					result.Status = historyErrorStatus(err)
				} else if len(values) > 0 {
					result.Values, result.Status = values, historyMetricStatus{Status: "ready"}
				}
			}
			mutex.Lock()
			results[key] = result
			mutex.Unlock()
		}(key, query)
	}
	workers.Wait()
	return results
}

func historyResultStatus(results map[string]historyMetricResult) (string, map[string]historyMetricStatus) {
	metrics := make(map[string]historyMetricStatus, len(results))
	ready, failed := 0, 0
	for key, result := range results {
		metrics[key] = result.Status
		if result.Status.Status == "ready" {
			ready++
		}
		if result.Status.Status == "error" {
			failed++
		}
	}
	if ready == len(results) && ready > 0 {
		return "ready", metrics
	}
	if ready > 0 {
		return "partial", metrics
	}
	if failed > 0 {
		return "error", metrics
	}
	return "no_data", metrics
}
