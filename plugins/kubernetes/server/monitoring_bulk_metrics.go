package server

import (
	"time"

	metricsv1beta1 "k8s.io/metrics/pkg/apis/metrics/v1beta1"
)

type bulkPodMonitorMetric struct {
	CPU           *int64               `json:"cpu"`
	Memory        *int64               `json:"memory"`
	CPUStr        string               `json:"cpuStr"`
	MemoryStr     string               `json:"memoryStr"`
	MetricsStatus monitorMetricsStatus `json:"metricsStatus"`
}

// Coverage here is limited to the returned samples. The overview endpoints
// additionally compare them with the authorized Kubernetes resource list.
func bulkPodMonitorMetrics(items []metricsv1beta1.PodMetrics, now time.Time) (map[string]bulkPodMonitorMetric, monitorMetricsStatus) {
	result := make(map[string]bulkPodMonitorMetric, len(items))
	statuses := make([]monitorMetricsStatus, 0, len(items))
	fallback := newMonitorMetricsStatus("ready", "METRICS_READY", "资源指标接口可用", now)
	for _, item := range items {
		value := bulkPodMonitorMetric{CPUStr: "—", MemoryStr: "—"}
		containerStatuses := make([]monitorMetricsStatus, 0, len(item.Containers))
		for _, container := range item.Containers {
			cpu, memory := monitorMetricsUsage(container.Usage)
			addMonitorMetric(&value.CPU, cpu)
			addMonitorMetric(&value.Memory, memory)
			containerStatuses = append(containerStatuses, monitorSampleMetricsStatus(now, item.Timestamp, item.Window, cpu, memory))
		}
		value.MetricsStatus = monitorAggregateMetricsStatus(containerStatuses, fallback, now)
		if value.CPU != nil {
			value.CPUStr = formatCPUMetrics(*value.CPU)
		}
		if value.Memory != nil {
			value.MemoryStr = formatMemoryMetrics(*value.Memory)
		}
		result[item.Namespace+"/"+item.Name] = value
		statuses = append(statuses, value.MetricsStatus)
	}
	return result, monitorAggregateMetricsStatus(statuses, fallback, now)
}
