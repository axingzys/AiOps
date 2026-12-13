package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
)

// This is a local configuration check, not a claim that Loki is healthy. Only
// platform administrators receive the configured Service targets.
type loggingReadOnlyStatus struct {
	ClusterID  uint                          `json:"clusterId"`
	Configured bool                          `json:"configured"`
	ErrorCode  string                        `json:"errorCode,omitempty"`
	Message    string                        `json:"message"`
	Services   []service.LokiReadOnlyService `json:"services,omitempty"`
}

type loggingConnectionError struct {
	status  int
	code    string
	message string
	cause   error
}

func (err *loggingConnectionError) Error() string { return err.message }
func (err *loggingConnectionError) Unwrap() error { return err.cause }

// A reachable Loki can reject a query without any connection failure. Preserve
// its cause for internal compatibility handling, but never expose upstream bodies.
func classifyLoggingLokiError(apiPath string, status int, err error) *loggingConnectionError {
	if (apiPath == "/loki/api/v1/query_range" || apiPath == "/loki/api/v1/query") &&
		(status == http.StatusBadRequest || status == http.StatusUnprocessableEntity) {
		return &loggingConnectionError{
			status: http.StatusUnprocessableEntity, code: errorCodeLoggingQueryRejected,
			message: "Loki 拒绝执行查询，请检查查询条件、Loki 版本兼容性及查询限制", cause: err,
		}
	}
	return classifyLoggingConnectionError(err)
}

// Keep credential paths, upstream bodies and transport URLs out of responses.
func classifyLoggingConnectionError(err error) *loggingConnectionError {
	var classified *loggingConnectionError
	if errors.As(err, &classified) {
		return classified
	}
	result := &loggingConnectionError{
		status: http.StatusBadGateway, code: errorCodeLoggingLokiUnavailable,
		message: "无法访问 Loki，请检查集群 API、Service、端口及 Loki 运行状态", cause: err,
	}
	var networkError net.Error
	switch {
	case errors.Is(err, service.ErrCapabilityReadOnlyExecutorNotConfigured):
		result.status, result.code = http.StatusServiceUnavailable, "LOGGING_READONLY_NOT_CONFIGURED"
		result.message = "当前集群尚未配置日志专用只读访问，请为该集群配置独立凭据并重启后端"
	case errors.Is(err, service.ErrLokiReadOnlyServiceNotAllowed):
		result.status, result.code = http.StatusUnprocessableEntity, "LOGGING_SERVICE_NOT_ALLOWED"
		result.message = "目标 Service 未获得日志只读授权，请核对当前集群的命名空间、Service 和端口，并配置对应授权"
	case errors.Is(err, service.ErrCapabilityReadOnlyExecutorUnavailable):
		result.status, result.code = http.StatusServiceUnavailable, "LOGGING_READONLY_CONFIG_INVALID"
		result.message = "当前集群的日志只读配置无法加载，请检查注册表、凭据文件挂载及权限，修复后重启后端"
	case errors.Is(err, errCapabilityReadOnlyExecutorClusterMismatch):
		result.status, result.code = http.StatusServiceUnavailable, "LOGGING_READONLY_CLUSTER_MISMATCH"
		result.message = "只读凭据绑定的集群与实际集群不一致，请核对集群 ID 和 kube-system UID"
	case k8serrors.IsUnauthorized(err):
		result.status, result.code = http.StatusServiceUnavailable, "LOGGING_READONLY_CREDENTIAL_INVALID"
		result.message = "日志专用只读凭据认证失败，请检查凭据是否失效或已撤销，更新后重启后端"
	case k8serrors.IsForbidden(err):
		result.status, result.code = http.StatusServiceUnavailable, "LOGGING_READONLY_PERMISSION_DENIED"
		result.message = "日志专用只读身份权限不足，请检查 kube-system 读取权限和目标 Service 的 services/proxy GET 授权"
	case k8serrors.IsNotFound(err):
		result.status, result.code = http.StatusUnprocessableEntity, "LOGGING_SERVICE_NOT_FOUND"
		result.message = "未找到目标 Service 或 Loki 接口，请核对命名空间、Service 名称和端口"
	case errors.Is(err, context.DeadlineExceeded), k8serrors.IsTimeout(err), k8serrors.IsServerTimeout(err), errors.As(err, &networkError) && networkError.Timeout():
		result.status, result.code = http.StatusGatewayTimeout, errorCodeLoggingLokiTimeout
		result.message = "访问集群 API 或 Loki 超时，请检查网络及服务状态"
	}
	return result
}

func (h *AddonHandler) loggingReadOnlyStatus(ctx context.Context, clusterID uint) loggingReadOnlyStatus {
	status := loggingReadOnlyStatus{ClusterID: clusterID}
	var executor service.CapabilityReadOnlyExecutor
	var err error
	if h == nil || h.capabilityObserver == nil {
		err = service.ErrCapabilityReadOnlyExecutorNotConfigured
	} else {
		executor, err = h.capabilityObserver.ResolveCapabilityReadOnlyExecutor(ctx, uint64(clusterID))
		if err == nil && (executor.Kubernetes == nil || executor.ClusterUID == "") {
			err = service.ErrCapabilityReadOnlyExecutorConfigInvalid
		}
	}
	if err == nil {
		status.Services = executor.LokiReadOnlyServices()
		if len(status.Services) == 0 {
			err = service.ErrLokiReadOnlyServiceNotAllowed
		}
	}
	if err != nil {
		failure := classifyLoggingConnectionError(err)
		status.ErrorCode = failure.code
		status.Message = fmt.Sprintf("集群 ID %d：%s", clusterID, failure.message)
		return status
	}
	status.Configured = true
	status.Message = "当前集群已配置专用只读访问，请测试 Loki 连通性"
	return status
}

func (h *AddonHandler) checkLoggingConnectionPrerequisites(ctx context.Context, clusterID uint, endpoint loggingEndpointConfig) error {
	status := h.loggingReadOnlyStatus(ctx, clusterID)
	if !status.Configured {
		return &loggingConnectionError{status: http.StatusServiceUnavailable, code: status.ErrorCode, message: status.Message}
	}
	for _, target := range status.Services {
		if target.Namespace == endpoint.Namespace && target.Name == endpoint.ServiceName && target.Port == strconv.Itoa(int(endpoint.ServicePort)) {
			return nil
		}
	}
	return classifyLoggingConnectionError(service.ErrLokiReadOnlyServiceNotAllowed)
}

func (h *AddonHandler) loggingConnectionStatus(ctx context.Context, clusterID uint, cfg loggingAddonConfig, diagnostics []loggingDiagnostic) loggingStatusResponse {
	status := h.loggingStatusFromConfig(cfg, diagnostics)
	return h.withLoggingReadOnlyStatus(ctx, clusterID, status, true)
}

func (h *AddonHandler) withLoggingReadOnlyStatus(ctx context.Context, clusterID uint, status loggingStatusResponse, admin bool) loggingStatusResponse {
	prerequisites := h.loggingReadOnlyStatus(ctx, clusterID)
	status.ReadOnlyAccess = nil
	if admin {
		status.ReadOnlyAccess = &prerequisites
	}
	if status.Bound && status.Config.Endpoint.Type == loggingEndpointClusterService && !prerequisites.Configured {
		status.Health = loggingHealthStatus{Status: "error", Ready: false, ErrorCode: prerequisites.ErrorCode, Message: "当前集群的日志只读访问未就绪，请联系平台管理员检查配置"}
		if admin {
			status.Health.Message = prerequisites.Message
		}
		status.Config.Health = status.Health
		status.Status = addonStatusDegraded
		status.Message = status.Health.Message
	}
	return status
}
