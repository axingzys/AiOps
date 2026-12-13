package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	metrics "k8s.io/metrics/pkg/client/clientset/versioned"
)

func includeMonitorDetails(c *gin.Context) bool {
	return !strings.EqualFold(strings.TrimSpace(c.Query("includeDetails")), "false")
}

// A successful API request and a resource with a usable sample are separate
// facts. In particular, an empty list is not evidence of a missing provider.
type monitorMetricsCoverage struct {
	Expected  int `json:"expected"`
	Available int `json:"available"`
}

type monitorMetricsStatus struct {
	State         string                  `json:"state"`
	ReasonCode    string                  `json:"reasonCode"`
	Message       string                  `json:"message"`
	SampledAt     string                  `json:"sampledAt,omitempty"`
	WindowSeconds float64                 `json:"windowSeconds,omitempty"`
	FetchedAt     string                  `json:"fetchedAt"`
	Coverage      *monitorMetricsCoverage `json:"coverage,omitempty"`
}

func newMonitorMetricsStatus(state, reason, message string, now time.Time) monitorMetricsStatus {
	return monitorMetricsStatus{State: state, ReasonCode: reason, Message: message, FetchedAt: now.Format(time.RFC3339)}
}

func monitorMetricsQueryError(ctx context.Context, client *metrics.Clientset, err error, now time.Time) monitorMetricsStatus {
	switch {
	case apierrors.IsForbidden(err):
		return newMonitorMetricsStatus("forbidden", "METRICS_FORBIDDEN", "当前账号没有读取资源指标的权限，请联系管理员授权", now)
	case apierrors.IsUnauthorized(err):
		return newMonitorMetricsStatus("connection_error", "METRICS_UNAUTHORIZED", "集群身份校验失败，暂时无法获取资源指标", now)
	case apierrors.IsNotFound(err):
		// A PodMetrics 404 is normal before the first sample. Only an explicit
		// absence from the authenticated API discovery endpoint proves that the
		// group/version is not provided; lack of discovery permission is unknown.
		if client == nil || client.Discovery() == nil || client.Discovery().RESTClient() == nil {
			return newMonitorMetricsStatus("unknown", "METRICS_DISCOVERY_UNKNOWN", "暂时无法确认资源指标服务状态", now)
		}
		resources := &metav1.APIResourceList{}
		discoveryErr := client.Discovery().RESTClient().Get().AbsPath("/apis/metrics.k8s.io/v1beta1").Do(ctx).Into(resources)
		if apierrors.IsNotFound(discoveryErr) {
			return newMonitorMetricsStatus("not_provided", "METRICS_API_NOT_PROVIDED", "当前集群未提供资源指标，请管理员部署兼容的 Metrics Server 或其他兼容组件", now)
		}
		if discoveryErr == nil {
			return newMonitorMetricsStatus("no_sample", "METRICS_SAMPLE_MISSING", "等待资源指标采集", now)
		}
		return newMonitorMetricsStatus("unknown", "METRICS_DISCOVERY_UNKNOWN", "暂时无法确认资源指标服务状态，请重新检测", now)
	case apierrors.IsServiceUnavailable(err), apierrors.IsTimeout(err), apierrors.IsServerTimeout(err), apierrors.IsTooManyRequests(err), errors.Is(err, context.DeadlineExceeded):
		return newMonitorMetricsStatus("unavailable", "METRICS_SERVICE_UNAVAILABLE", "资源指标服务暂不可用，请检查提供组件的运行状态和采集连接", now)
	}
	var status apierrors.APIStatus
	if errors.As(err, &status) && status.Status().Code >= http.StatusInternalServerError {
		return newMonitorMetricsStatus("unavailable", "METRICS_SERVICE_UNAVAILABLE", "资源指标服务暂不可用，请稍后重试", now)
	}
	return newMonitorMetricsStatus("connection_error", "METRICS_CONNECTION_ERROR", "集群连接异常，暂时无法获取资源指标", now)
}

func monitorMetricsUsage(usage corev1.ResourceList) (*int64, *int64) {
	var cpu, memory *int64
	if quantity, ok := usage[corev1.ResourceCPU]; ok {
		value := quantity.MilliValue()
		cpu = &value
	}
	if quantity, ok := usage[corev1.ResourceMemory]; ok {
		value := quantity.Value()
		memory = &value
	}
	return cpu, memory
}

func monitorSampleMetricsStatus(now time.Time, timestamp metav1.Time, window metav1.Duration, cpu, memory *int64) monitorMetricsStatus {
	status := newMonitorMetricsStatus("no_sample", "METRICS_SAMPLE_MISSING", "等待资源指标采集", now)
	status.Coverage = &monitorMetricsCoverage{Expected: 1}
	if cpu == nil && memory == nil {
		return status
	}
	status.Coverage.Available = 1
	status.WindowSeconds = window.Duration.Seconds()
	if !timestamp.IsZero() {
		status.SampledAt = timestamp.Format(time.RFC3339)
	}
	// Two minutes tolerates several normal collection intervals. Providers
	// using a longer averaging window get a correspondingly longer allowance.
	maxAge := 2 * time.Minute
	if 3*window.Duration > maxAge {
		maxAge = 3 * window.Duration
	}
	switch {
	case timestamp.IsZero():
		status.State, status.ReasonCode, status.Message = "stale", "METRICS_TIMESTAMP_MISSING", "指标未提供采样时间，无法确认数据新鲜度"
	case timestamp.After(now.Add(30 * time.Second)):
		status.State, status.ReasonCode, status.Message = "stale", "METRICS_TIMESTAMP_INVALID", "指标采样时间异常，请检查集群时钟"
	case now.Sub(timestamp.Time) > maxAge:
		status.State, status.ReasonCode, status.Message = "stale", "METRICS_SAMPLE_STALE", "资源指标已过期，请刷新或检查采集状态"
	case cpu == nil || memory == nil:
		status.State, status.ReasonCode, status.Message = "partial", "METRICS_SAMPLE_PARTIAL", "部分资源指标暂缺"
	default:
		status.State, status.ReasonCode, status.Message = "ready", "METRICS_READY", "资源指标可用"
	}
	return status
}

// Aggregation retains only the oldest actual sample time, never fetch time.
// Coverage counts resources with at least one metric; partial fields remain
// visible through each resource's status and nullable values.
func monitorAggregateMetricsStatus(statuses []monitorMetricsStatus, fallback monitorMetricsStatus, now time.Time) monitorMetricsStatus {
	if !monitorMetricsReadable(fallback) {
		fallback.Coverage = &monitorMetricsCoverage{Expected: len(statuses)}
		return fallback
	}
	out := newMonitorMetricsStatus("no_sample", "METRICS_SAMPLE_MISSING", "等待资源指标采集", now)
	out.Coverage = &monitorMetricsCoverage{Expected: len(statuses)}
	partial, stale := false, false
	var oldest time.Time
	for _, status := range statuses {
		if status.Coverage == nil || status.Coverage.Available == 0 {
			partial = true
			continue
		}
		out.Coverage.Available++
		partial = partial || status.State == "partial"
		stale = stale || status.State == "stale"
		if sampled, err := time.Parse(time.RFC3339, status.SampledAt); err == nil && (oldest.IsZero() || sampled.Before(oldest)) {
			oldest = sampled
		}
		if status.WindowSeconds > out.WindowSeconds {
			out.WindowSeconds = status.WindowSeconds
		}
	}
	if !oldest.IsZero() {
		out.SampledAt = oldest.Format(time.RFC3339)
	}
	if out.Coverage.Available == 0 {
		return out
	}
	switch {
	case partial:
		out.State, out.ReasonCode, out.Message = "partial", "METRICS_SAMPLE_PARTIAL", "部分资源指标暂缺，当前合计仅包含已采集部分"
	case stale:
		out.State, out.ReasonCode, out.Message = "stale", "METRICS_SAMPLE_STALE", "部分资源指标已过期，请检查采样时间"
	default:
		out.State, out.ReasonCode, out.Message = "ready", "METRICS_READY", "资源指标可用"
	}
	return out
}

func monitorMetricsReadable(status monitorMetricsStatus) bool {
	switch status.State {
	case "ready", "partial", "stale", "no_sample":
		return true
	default:
		return false
	}
}

func monitorNullablePercent(used *int64, total int64) *float64 {
	if used == nil || total <= 0 {
		return nil
	}
	value := float64(*used) * 100 / float64(total)
	return &value
}

func addMonitorMetric(total **int64, value *int64) {
	if value == nil {
		return
	}
	if *total == nil {
		*total = new(int64)
	}
	**total += *value
}

func firstMonitorPercent(values ...*float64) *float64 {
	for _, value := range values {
		if value != nil {
			return value
		}
	}
	return nil
}
