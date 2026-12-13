package server

import (
	"context"
	"errors"
	"time"

	k8sservice "github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var errCapabilityReadOnlyExecutorClusterMismatch = errors.New("capability readonly executor cluster mismatch")

type addonCatalogSnapshot struct {
	Addons     []addonItem
	ObservedAt time.Time
}

// buildCapabilityCatalogSnapshot never enters the legacy actor credential
// resolver. A missing or denied observer is represented as an explicit Unknown
// condition, not as NotConfigured and not by silently using the admin client.
func (h *AddonHandler) buildCapabilityCatalogSnapshot(ctx context.Context, clusterID uint) (addonCatalogSnapshot, error) {
	var metricsStatus metricsAPIAddonStatusData
	reason := ""
	message := ""
	executor, err := h.resolveCapabilityReadOnlyExecutor(ctx, clusterID)
	if errors.Is(err, errCapabilityReadOnlyExecutorClusterMismatch) {
		reason = "READONLY_EXECUTOR_CLUSTER_MISMATCH"
		message = "只读观察身份与目标集群不匹配，无法确认 Metrics API 状态"
	} else if errors.Is(err, k8sservice.ErrCapabilityReadOnlyExecutorUnavailable) {
		reason = "READONLY_EXECUTOR_UNAVAILABLE"
		message = "只读观察身份不可用，无法确认 Metrics API 状态"
	} else if err != nil {
		reason = "READONLY_OBSERVATION_FAILED"
		message = "只读观察请求失败，无法确认 Metrics API 状态"
		if k8serrors.IsForbidden(err) || k8serrors.IsUnauthorized(err) {
			reason = "READONLY_EXECUTOR_ACCESS_DENIED"
			message = "只读观察身份权限不足，无法确认 Metrics API 状态"
		}
	} else {
		metricsStatus, err = h.collectMetricsAPIAddonStatusWithClients(ctx, executor.Kubernetes, executor.APIRegistration, executor.Metrics)
		if err != nil {
			reason = "READONLY_OBSERVATION_FAILED"
			message = "只读观察请求失败，无法确认 Metrics API 状态"
			if k8serrors.IsForbidden(err) || k8serrors.IsUnauthorized(err) {
				reason = "READONLY_EXECUTOR_ACCESS_DENIED"
				message = "只读观察身份权限不足，无法确认 Metrics API 状态"
			}
		}
	}
	return h.buildCatalogSnapshotFromMetrics(ctx, clusterID, metricsStatus, reason, message)
}

func (h *AddonHandler) resolveCapabilityReadOnlyExecutor(ctx context.Context, clusterID uint) (k8sservice.CapabilityReadOnlyExecutor, error) {
	if h == nil || h.capabilityObserver == nil {
		return k8sservice.CapabilityReadOnlyExecutor{}, k8sservice.ErrCapabilityReadOnlyExecutorUnavailable
	}
	executor, err := h.capabilityObserver.ResolveCapabilityReadOnlyExecutor(ctx, uint64(clusterID))
	if err != nil {
		return k8sservice.CapabilityReadOnlyExecutor{}, err
	}
	if executor.ClusterUID == "" || executor.Executor.Ref == "" || executor.Executor.CredentialVersion == "" ||
		executor.Kubernetes == nil || executor.APIRegistration == nil || executor.Metrics == nil || executor.Dynamic == nil {
		return k8sservice.CapabilityReadOnlyExecutor{}, k8sservice.ErrCapabilityReadOnlyExecutorUnavailable
	}
	namespace, err := executor.Kubernetes.CoreV1().Namespaces().Get(ctx, "kube-system", metav1.GetOptions{})
	if err != nil {
		return k8sservice.CapabilityReadOnlyExecutor{}, err
	}
	if string(namespace.UID) != executor.ClusterUID {
		return k8sservice.CapabilityReadOnlyExecutor{}, errCapabilityReadOnlyExecutorClusterMismatch
	}
	return executor, nil
}

func (h *AddonHandler) buildCatalogSnapshotFromMetrics(
	ctx context.Context,
	clusterID uint,
	metricsAddonStatus metricsAPIAddonStatusData,
	observationReason string,
	observationMessage string,
) (addonCatalogSnapshot, error) {
	metricsStatus := metricsAPIStatus{
		Available: metricsAddonStatus.Available,
		Message:   firstNonEmpty(metricsAddonStatus.MetricsQuery.Message, metricsAddonStatus.APIService.Message),
		Reason:    firstNonEmpty(metricsAddonStatus.MetricsQuery.Reason, metricsAddonStatus.APIService.Reason),
	}
	binding, bindingErr := h.loadPrometheusBinding(ctx, clusterID)
	grafanaCfg, _, grafanaErr := h.loadGrafanaAddonConfig(ctx, clusterID)
	now := time.Now().UTC()
	loggingItem, loggingErr := h.loggingAddonItem(ctx, clusterID, now)
	trafficItem, trafficErr := h.trafficGatewayAddonItem(ctx, clusterID, now)
	if bindingErr != nil && grafanaErr != nil && loggingErr != nil && trafficErr != nil {
		return addonCatalogSnapshot{}, errors.New("all capability participant reads failed")
	}
	addons := []addonItem{
		h.monitoringAddonItem(metricsStatus, now, binding, grafanaCfg),
		h.metricsAPIAddonItem(metricsAddonStatus, now),
		h.prometheusDatasourceAddonItem(binding, now),
		h.grafanaAddonItem(grafanaCfg, now),
		loggingItem,
		trafficItem,
	}
	for index := range addons {
		addons[index] = enrichAddonCatalogItem(addons[index], now)
	}
	if observationReason != "" {
		markCapabilityObserverUnavailable(addons, observationReason, observationMessage, now)
	}
	if bindingErr != nil {
		addons[0] = markAddonObservationError(addons[0], "PROMETHEUS_BINDING_READ_FAILED", "Prometheus 绑定状态暂时无法读取", now)
		addons[2] = markAddonObservationError(addons[2], "PROMETHEUS_BINDING_READ_FAILED", "Prometheus 绑定状态暂时无法读取", now)
	}
	if grafanaErr != nil {
		addons[0] = markAddonObservationError(addons[0], "GRAFANA_BINDING_READ_FAILED", "Grafana 绑定状态暂时无法读取", now)
		addons[3] = markAddonObservationError(addons[3], "GRAFANA_BINDING_READ_FAILED", "Grafana 绑定状态暂时无法读取", now)
	}
	if loggingErr != nil {
		addons[4] = markAddonObservationError(addons[4], "LOGGING_CONFIG_READ_FAILED", "日志套件状态暂时无法读取", now)
	}
	if trafficErr != nil {
		addons[5] = markAddonObservationError(addons[5], "TRAFFIC_STATE_READ_FAILED", "流量治理状态暂时无法读取", now)
	}
	return addonCatalogSnapshot{Addons: addons, ObservedAt: now}, nil
}

func markCapabilityObserverUnavailable(addons []addonItem, reason, message string, now time.Time) {
	for _, index := range []int{0, 1} {
		if index >= len(addons) {
			continue
		}
		addons[index].LastDetectedAt = ""
		addons[index] = markAddonObservationError(addons[index], reason, message, now)
	}
}
