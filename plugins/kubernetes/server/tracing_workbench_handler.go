package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/util/validation"
)

const tracingQueryTimeout = 20 * time.Second

type tracingConnection struct {
	Kind             string                 `json:"kind,omitempty"`
	ExternalSourceID string                 `json:"externalSourceId,omitempty"`
	Namespace        string                 `json:"namespace,omitempty"`
	ServiceName      string                 `json:"serviceName,omitempty"`
	Port             int                    `json:"port,omitempty"`
	DataScope        service.TraceDataScope `json:"dataScope"`
}

type tracingConnectionRequest struct {
	tracingConnection
	ExpectedGeneration *uint64 `json:"expectedGeneration,omitempty"`
}

type tracingStatus struct {
	Configured           bool                                 `json:"configured"`
	CanManage            bool                                 `json:"canManage"`
	Generation           uint64                               `json:"generation"`
	Connection           *tracingConnection                   `json:"connection,omitempty"`
	ReadOnlyConfigured   bool                                 `json:"readOnlyConfigured"`
	AvailableServices    []service.TempoReadOnlyService       `json:"availableServices,omitempty"`
	ExternalSources      []service.ExternalTraceSourceSummary `json:"externalSources,omitempty"`
	ExternalSourcesState string                               `json:"externalSourcesState,omitempty"`
	Capabilities         tracingCapabilities                  `json:"capabilities"`
	State                string                               `json:"state"`
	Message              string                               `json:"message"`
	AllowedNamespaces    []string                             `json:"allowedNamespaces"`
	AllNamespaces        bool                                 `json:"allNamespaces"`
	Limits               map[string]int                       `json:"limits"`
	Tested               bool                                 `json:"tested,omitempty"`
}

func registerTracingWorkbenchRoutes(router *gin.RouterGroup, h *AddonHandler) {
	group := router.Group("/clusters/:id/tracing-workbench")
	group.Use(h.requireTracingWorkbenchReadAccess)
	group.GET("/status", h.GetTracingStatus)
	group.POST("/connection/test", h.TestTracingConnection)
	group.PUT("/connection", h.SaveTracingConnection)
	group.DELETE("/connection", h.DeleteTracingConnection)
	group.GET("/traces/:traceId", h.GetTracingTrace)
	group.GET("/search", h.SearchTracingTraces)
	group.GET("/diagnostics", h.GetTracingDiagnostics)
	registerTracingAPMRoutes(group, h)
}

func tracingError(c *gin.Context, status int, code, message string) {
	c.JSON(status, gin.H{"code": status, "errorCode": code, "message": message})
}

func (h *AddonHandler) requireTracingWorkbenchReadAccess(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "id")
	if !ok {
		c.Abort()
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		c.Abort()
		return
	}
	// Reuse the current namespace and pods/log permission checks without requiring
	// a Loki binding. Trace payloads can contain the same sensitive application data.
	scope, err := h.resolveLoggingAccess(c.Request.Context(), clusterID, userID)
	if err != nil {
		if errors.Is(err, service.ErrClusterAccessDenied) || k8serrors.IsForbidden(err) || k8serrors.IsUnauthorized(err) {
			tracingError(c, 403, "TRACING_PERMISSION_DENIED", "当前用户没有该集群的应用诊断读取权限")
		} else {
			tracingError(c, 503, "TRACING_ACCESS_UNAVAILABLE", "暂时无法验证应用诊断读取权限")
		}
		c.Abort()
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), loggingAccessContextKey{}, scope))
	c.Next()
}

func tracingRequestScope(c *gin.Context) (*loggingAccessScope, bool) {
	scope, ok := loggingScope(c.Request.Context())
	if !ok {
		tracingError(c, 403, "TRACING_PERMISSION_DENIED", "未验证应用诊断读取权限")
		return nil, false
	}
	return scope, true
}

func (h *AddonHandler) requireTracingAdmin(c *gin.Context) (uint, bool) {
	scope, ok := tracingRequestScope(c)
	if !ok {
		return 0, false
	}
	if !scope.PlatformAdmin {
		tracingError(c, 403, "TRACING_MANAGE_DENIED", "链路数据源配置仅限平台管理员")
		return 0, false
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return 0, false
	}
	if h.db == nil {
		tracingError(c, 503, "TRACING_CONFIGURATION_UNAVAILABLE", "数据源配置暂不可用")
		return 0, false
	}
	admin, err := service.CurrentPlatformAdministrator(c.Request.Context(), h.db, userID)
	if err != nil || !admin {
		tracingError(c, 403, "TRACING_MANAGE_DENIED", "链路数据源配置仅限有效的平台管理员账号")
		return 0, false
	}
	return userID, true
}

func (h *AddonHandler) loadTracingConnection(ctx context.Context, clusterID uint) (*tracingConnection, uint64, error) {
	if h.db == nil {
		return nil, 0, errors.New("tracing database unavailable")
	}
	var binding model.IntegrationBinding
	err := h.db.WithContext(ctx).Where("cluster_id = ? AND integration_key = ?", clusterID, "tempo").Take(&binding).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	var stored struct {
		Connection *tracingConnection `json:"tracingWorkbench"`
	}
	if json.Unmarshal([]byte(binding.ConfigJSON), &stored) != nil {
		return nil, binding.Generation, errors.New("invalid stored tracing configuration")
	}
	if binding.BindingStatus != "Bound" {
		return nil, binding.Generation, nil
	}
	if stored.Connection == nil || !validTracingConnection(*stored.Connection) || binding.AuthSecretRef != nil {
		return nil, binding.Generation, errors.New("unsupported tracing configuration")
	}
	return stored.Connection, binding.Generation, nil
}

func validTracingConnection(connection tracingConnection) bool {
	if connection.Kind == "external" {
		return connection.ExternalSourceID != "" && len(connection.ExternalSourceID) <= 64 && connection.Namespace == "" && connection.ServiceName == "" && connection.Port == 0 && connection.DataScope.Mode == "shared" && service.ValidTraceDataScope(connection.DataScope)
	}
	return (connection.Kind == "" || connection.Kind == "service") && connection.ExternalSourceID == "" && len(validation.IsDNS1123Label(connection.Namespace)) == 0 && len(validation.IsDNS1123Label(connection.ServiceName)) == 0 && connection.Port > 0 && connection.Port <= 65535 && service.ValidTraceDataScope(connection.DataScope)
}

func (h *AddonHandler) tracingStatus(ctx context.Context, clusterID uint, connection *tracingConnection, generation uint64, scope *loggingAccessScope) tracingStatus {
	status := tracingStatus{Configured: connection != nil, CanManage: scope.PlatformAdmin, Generation: generation, State: "unconfigured", Message: "当前集群未接入链路数据源，可继续使用已有日志能力", AllowedNamespaces: append([]string{}, scope.Namespaces...), AllNamespaces: scope.AllNamespaces, Limits: map[string]int{"maxSpans": service.TraceMaxSpans, "maxRangeHours": service.TraceMaxRangeHours}}
	if scope.PlatformAdmin {
		status.Connection = connection
	}
	if h.capabilityObserver != nil {
		executor, err := h.capabilityObserver.ResolveCapabilityReadOnlyExecutor(ctx, uint64(clusterID))
		if err == nil && executor.ClusterUID != "" && executor.Kubernetes != nil {
			if scope.PlatformAdmin {
				status.AvailableServices = executor.TempoReadOnlyServices()
			}
			for _, target := range executor.TempoReadOnlyServices() {
				if connection == nil || connection.Kind != "external" && tracingTargetMatches(target, *connection) {
					status.ReadOnlyConfigured = true
					break
				}
			}
		}
	}
	externalSources, externalState := h.tracingExternalSources.List(ctx, uint64(clusterID))
	if scope.PlatformAdmin {
		status.ExternalSources = externalSources
		status.ExternalSourcesState = externalState
	}
	if connection != nil && connection.Kind == "external" {
		status.ReadOnlyConfigured = false
		for _, source := range externalSources {
			if source.ID == connection.ExternalSourceID && source.DataScope == connection.DataScope {
				status.ReadOnlyConfigured = true
				break
			}
		}
	} else if connection == nil && len(externalSources) > 0 {
		status.ReadOnlyConfigured = true
	}
	status.Capabilities = tracingCapabilities{TraceByID: connection != nil && status.ReadOnlyConfigured, Search: connection != nil && status.ReadOnlyConfigured, Diagnostics: true}
	if connection != nil {
		status.State = "configured"
		status.Message = "已保存链路连接；查询时验证当前连通性和数据权限"
		if !status.ReadOnlyConfigured {
			status.State = "unavailable"
			status.Message = "链路专用只读访问未就绪，请联系管理员配置 Tempo Service 允许列表"
			if connection.Kind == "external" {
				status.Message = "外部链路源未就绪或集群归属配置已变化，请联系管理员检查受控数据源配置"
			}
		}
	} else if !status.ReadOnlyConfigured && scope.PlatformAdmin {
		status.Message = "当前集群未接入链路数据源；请配置 Tempo Service 只读访问或登记受控外部数据源"
	}
	return status
}

func (h *AddonHandler) GetTracingStatus(c *gin.Context) {
	scope, ok := tracingRequestScope(c)
	if !ok {
		return
	}
	clusterID, ok := parseClusterIDParam(c, "id")
	if !ok {
		return
	}
	connection, generation, err := h.loadTracingConnection(c.Request.Context(), clusterID)
	if err != nil {
		tracingError(c, 503, "TRACING_CONFIGURATION_UNAVAILABLE", "暂时无法读取链路连接配置")
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": h.tracingStatus(c.Request.Context(), clusterID, connection, generation, scope)})
}

func decodeTracingJSON(c *gin.Context, target any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 8<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		return errors.New("trailing JSON")
	}
	return nil
}

func (h *AddonHandler) TestTracingConnection(c *gin.Context) { h.configureTracingConnection(c, false) }
func (h *AddonHandler) SaveTracingConnection(c *gin.Context) { h.configureTracingConnection(c, true) }

func (h *AddonHandler) configureTracingConnection(c *gin.Context, save bool) {
	userID, ok := h.requireTracingAdmin(c)
	if !ok {
		return
	}
	clusterID, ok := parseClusterIDParam(c, "id")
	if !ok {
		return
	}
	var request tracingConnectionRequest
	if decodeTracingJSON(c, &request) != nil || !validTracingConnection(request.tracingConnection) {
		tracingError(c, 400, "TRACING_INVALID", "请选择有效的集群 Service 或已登记外部数据源，并确认集群数据范围")
		return
	}
	if save && request.ExpectedGeneration == nil {
		tracingError(c, 428, "TRACING_PRECONDITION_REQUIRED", "请先刷新链路连接状态")
		return
	}
	_, generation, err := h.loadTracingConnection(c.Request.Context(), clusterID)
	if err != nil {
		tracingError(c, 503, "TRACING_CONFIGURATION_UNAVAILABLE", "暂时无法读取链路连接配置")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), tracingQueryTimeout)
	defer cancel()
	executor, err := h.tracingExecutor(ctx, clusterID, request.tracingConnection)
	if err != nil {
		writeTracingUpstreamError(c, err)
		return
	}
	defer executor.Close()
	for _, path := range []string{"ready", "api/echo"} {
		if _, err := tracingServiceGET(ctx, executor, request.tracingConnection, path, nil, 4096); err != nil {
			tracingError(c, 502, "TRACING_UPSTREAM_UNAVAILABLE", "Tempo 就绪检查或查询接口检查失败，请检查数据源网络、认证及读取权限")
			return
		}
	}
	if err := executor.ValidateCurrent(ctx); err != nil {
		writeTracingUpstreamError(c, err)
		return
	}
	if save {
		generation, err = h.persistTracingConnection(ctx, clusterID, userID, &request.tracingConnection, *request.ExpectedGeneration)
		if err != nil {
			writeTracingPersistenceError(c, err)
			return
		}
	}
	if err := executor.ValidateCurrent(ctx); err != nil {
		writeTracingUpstreamError(c, err)
		return
	}
	scope, _ := tracingRequestScope(c)
	status := h.tracingStatus(ctx, clusterID, &request.tracingConnection, generation, scope)
	status.Tested = true
	status.Message = "连接测试通过，尚未保存"
	if save {
		status.Message = "链路数据源已保存，连接测试通过"
	}
	c.JSON(200, gin.H{"code": 0, "data": status})
}

func (h *AddonHandler) DeleteTracingConnection(c *gin.Context) {
	userID, ok := h.requireTracingAdmin(c)
	if !ok {
		return
	}
	clusterID, ok := parseClusterIDParam(c, "id")
	if !ok {
		return
	}
	var request struct {
		ExpectedGeneration *uint64 `json:"expectedGeneration"`
	}
	if decodeTracingJSON(c, &request) != nil || request.ExpectedGeneration == nil {
		tracingError(c, 400, "TRACING_INVALID", "解除连接需要当前版本号")
		return
	}
	generation, err := h.persistTracingConnection(c.Request.Context(), clusterID, userID, nil, *request.ExpectedGeneration)
	if err != nil {
		writeTracingPersistenceError(c, err)
		return
	}
	scope, _ := tracingRequestScope(c)
	status := h.tracingStatus(c.Request.Context(), clusterID, nil, generation, scope)
	status.Message = "已解除链路连接，集群内组件及历史数据保持不变"
	c.JSON(200, gin.H{"code": 0, "data": status})
}

var errTracingGeneration = errors.New("tracing generation conflict")

func (h *AddonHandler) persistTracingConnection(ctx context.Context, clusterID, userID uint, connection *tracingConnection, expected uint64) (uint64, error) {
	var generation uint64
	err := h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var cluster struct{ ID uint64 }
		if err := tx.Table("k8s_clusters").Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Where("id = ?", clusterID).Take(&cluster).Error; err != nil {
			return err
		}
		var binding model.IntegrationBinding
		err := tx.Where("cluster_id = ? AND integration_key = ?", clusterID, "tempo").Take(&binding).Error
		exists := err == nil
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if binding.Generation != expected {
			return errTracingGeneration
		}
		if exists {
			var stored map[string]json.RawMessage
			if json.Unmarshal([]byte(binding.ConfigJSON), &stored) != nil || binding.AuthSecretRef != nil || stored["tracingWorkbench"] == nil || len(stored) != 1 {
				return errors.New("existing provider is protected")
			}
		}
		if !exists {
			uid, err := capability.NewUID()
			if err != nil {
				return err
			}
			binding.UID = uid
			binding.ClusterID = uint64(clusterID)
			binding.IntegrationKey = "tempo"
			binding.CreatedBy = uint64(userID)
		}
		generation = binding.Generation + 1
		config, _ := json.Marshal(map[string]any{"tracingWorkbench": connection})
		binding.ConfigJSON = string(config)
		binding.TLSConfigJSON = `{"mode":"SystemCA"}`
		binding.CapabilitiesJSON = `{"traceById":true}`
		binding.Generation = generation
		binding.ObservedGeneration = generation
		binding.UpdatedBy = uint64(userID)
		binding.BindingStatus = "Unbound"
		binding.HealthStatus = "Unknown"
		binding.EndpointURL = nil
		binding.LastTestedAt = nil
		if connection != nil {
			endpoint := fmt.Sprintf("k8s-service://%s/%s:%d", connection.Namespace, connection.ServiceName, connection.Port)
			if connection.Kind == "external" {
				endpoint = "external-source://" + connection.ExternalSourceID
			}
			binding.EndpointURL = &endpoint
			binding.BindingStatus = "Bound"
			binding.HealthStatus = "Healthy"
			now := time.Now().UTC()
			binding.LastTestedAt = &now
		}
		return tx.Save(&binding).Error
	})
	return generation, err
}

func writeTracingPersistenceError(c *gin.Context, err error) {
	if errors.Is(err, errTracingGeneration) {
		tracingError(c, 409, "TRACING_CONNECTION_CHANGED", "链路连接已被修改，请刷新后重试")
	} else {
		tracingError(c, 409, "TRACING_CONNECTION_SAVE_FAILED", "无法更新链路连接，现有配置可能受保护，请刷新后重试")
	}
}

func tracingTargetMatches(target service.TempoReadOnlyService, connection tracingConnection) bool {
	return target.Namespace == connection.Namespace && target.Name == connection.ServiceName && target.Port == strconv.Itoa(connection.Port)
}

type tracingQueryExecutor struct {
	ClusterUID string
	kubernetes service.CapabilityReadOnlyExecutor
	external   *service.ExternalTraceSource
}

func (executor tracingQueryExecutor) Close() {
	if executor.external != nil {
		executor.external.Close()
	}
}
func (executor tracingQueryExecutor) ValidateCurrent(ctx context.Context) error {
	if executor.external != nil {
		return executor.external.ValidateCurrent(ctx)
	}
	return ctx.Err()
}

// A second, allowlisted Tempo can provide the shared browser and topology
// evidence while keeping the cluster's original trace binding for other views.
func (h *AddonHandler) apmTraceConnection(ctx context.Context, clusterID uint, configured *tracingConnection, signal string) (*tracingConnection, error) {
	if signal == "" || configured.Kind == "external" {
		return configured, nil
	}
	executor, err := h.resolveCapabilityReadOnlyExecutor(ctx, clusterID)
	if err != nil {
		return nil, service.ErrCapabilityReadOnlyExecutorUnavailable
	}
	for _, target := range executor.TempoReadOnlyServices() {
		if target.APMSignals {
			port, _ := strconv.Atoi(target.Port)
			selected := tracingConnection{
				Kind: configured.Kind, Namespace: target.Namespace, ServiceName: target.Name,
				Port: port, DataScope: configured.DataScope,
			}
			if target.APMSignalsDataScope != nil {
				selected.DataScope = *target.APMSignalsDataScope
			}
			return &selected, nil
		}
	}
	return configured, nil
}

func (h *AddonHandler) tracingExecutor(ctx context.Context, clusterID uint, connection tracingConnection) (tracingQueryExecutor, error) {
	if connection.Kind == "external" {
		source, err := h.tracingExternalSources.Resolve(ctx, uint64(clusterID), connection.ExternalSourceID, connection.DataScope)
		if err != nil {
			return tracingQueryExecutor{}, err
		}
		return tracingQueryExecutor{ClusterUID: source.ClusterUID, external: source}, nil
	}
	executor, err := h.resolveCapabilityReadOnlyExecutor(ctx, clusterID)
	if err != nil {
		return tracingQueryExecutor{}, service.ErrCapabilityReadOnlyExecutorUnavailable
	}
	for _, target := range executor.TempoReadOnlyServices() {
		if tracingTargetMatches(target, connection) {
			return tracingQueryExecutor{ClusterUID: executor.ClusterUID, kubernetes: executor}, nil
		}
	}
	return tracingQueryExecutor{}, service.ErrCapabilityReadOnlyExecutorUnavailable
}

func tracingServiceGET(ctx context.Context, executor tracingQueryExecutor, connection tracingConnection, path string, query url.Values, limit int64) ([]byte, error) {
	if !service.AllowedTempoReadRequest(path, query) || limit <= 0 || limit > service.TraceMaxBytes {
		return nil, service.ErrCapabilityReadOnlyExecutorUnavailable
	}
	if executor.external != nil {
		return executor.external.GET(ctx, path, query, limit)
	}
	if executor.kubernetes.Kubernetes == nil {
		return nil, service.ErrCapabilityReadOnlyExecutorUnavailable
	}
	request := executor.kubernetes.Kubernetes.CoreV1().RESTClient().Get().Namespace(connection.Namespace).Resource("services").Name(connection.ServiceName+":"+strconv.Itoa(connection.Port)).SubResource("proxy").SetHeader("Accept", "application/json")
	for _, part := range strings.Split(path, "/") {
		request = request.Suffix(part)
	}
	for key, values := range query {
		for _, value := range values {
			request = request.Param(key, value)
		}
	}
	body, err := request.Stream(ctx)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	raw, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, service.ErrTraceTooLarge
	}
	return raw, nil
}

func parseTracingWindow(startText, endText string) (time.Time, time.Time, error) {
	start, e1 := time.Parse(time.RFC3339Nano, startText)
	end, e2 := time.Parse(time.RFC3339Nano, endText)
	if e1 != nil || e2 != nil || start.Unix() <= 0 || !end.After(start) || end.Sub(start) > service.TraceMaxRangeHours*time.Hour || end.After(time.Now().Add(5*time.Minute)) {
		return time.Time{}, time.Time{}, errors.New("invalid trace query window")
	}
	return start, end, nil
}

func (h *AddonHandler) GetTracingTrace(c *gin.Context) {
	scope, ok := tracingRequestScope(c)
	if !ok {
		return
	}
	clusterID, ok := parseClusterIDParam(c, "id")
	if !ok {
		return
	}
	traceID := strings.ToLower(c.Param("traceId"))
	if !service.ValidTraceID(traceID) {
		tracingError(c, 400, "TRACE_INVALID_ID", "Trace ID 必须为非零的 32 位十六进制字符串")
		return
	}
	namespace := c.Query("namespace")
	signal := c.Query("apmSignal")
	if !service.ValidAPMTraceSignal(signal) || signal != "" && namespace == "" {
		tracingError(c, 400, "TRACING_INVALID", "请选择有效的应用观测范围和业务命名空间")
		return
	}
	if namespace != "" && len(validation.IsDNS1123Label(namespace)) != 0 {
		tracingError(c, 400, "TRACING_INVALID", "请选择有效的命名空间")
		return
	}
	if namespace != "" && !scope.allows(namespace) {
		tracingError(c, 403, "TRACE_SCOPE_DENIED", "没有所选命名空间的链路读取权限")
		return
	}
	start, end, err := parseTracingWindow(c.Query("start"), c.Query("end"))
	if err != nil {
		tracingError(c, 400, "TRACING_INVALID", "请选择有效时间范围，最长支持 7 天")
		return
	}
	configured, generation, err := h.loadTracingConnection(c.Request.Context(), clusterID)
	if err != nil {
		tracingError(c, 503, "TRACING_CONFIGURATION_UNAVAILABLE", "暂时无法读取链路连接配置")
		return
	}
	if configured == nil {
		tracingError(c, 503, "TRACING_NOT_CONFIGURED", "当前集群尚未接入链路数据源")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), service.TraceDetailTimeout)
	defer cancel()
	connection, err := h.apmTraceConnection(ctx, clusterID, configured, signal)
	if err != nil {
		writeTracingUpstreamError(c, err)
		return
	}
	executor, err := h.tracingExecutor(ctx, clusterID, *connection)
	if err != nil {
		writeTracingUpstreamError(c, err)
		return
	}
	defer executor.Close()
	// Round outwards to Tempo's seconds precision. All arithmetic on returned
	// nanoseconds stays integer/string; the API's time range can yield partial traces.
	endSeconds := end.Unix()
	if end.Nanosecond() > 0 {
		endSeconds++
	}
	query := url.Values{"start": {strconv.FormatInt(start.Unix(), 10)}, "end": {strconv.FormatInt(endSeconds, 10)}}
	raw, err := tracingServiceGET(ctx, executor, *connection, "api/traces/"+traceID, query, service.TraceMaxBytes)
	if k8serrors.IsNotFound(err) {
		// Kubernetes can return 404 for a deleted Service or missing proxy path.
		// Only a currently healthy Tempo query endpoint can attest trace absence.
		for _, path := range []string{"ready", "api/echo"} {
			if _, probeErr := tracingServiceGET(ctx, executor, *connection, path, nil, 4096); probeErr != nil {
				tracingError(c, 502, "TRACING_UPSTREAM_UNAVAILABLE", "Tempo 数据源或查询接口不可用，无法确认链路是否存在")
				return
			}
		}
		err = service.ErrTraceNotFound
	}
	if err != nil {
		writeTracingUpstreamError(c, err)
		return
	}
	trace, err := service.NormalizeTempoTrace(raw, traceID, service.TraceAccess{AllNamespaces: scope.AllNamespaces, Namespaces: scope.Namespaces, Namespace: namespace, ClusterUID: executor.ClusterUID, DataScope: connection.DataScope})
	if err != nil {
		writeTracingUpstreamError(c, err)
		return
	}
	if ctx.Err() != nil {
		writeTracingUpstreamError(c, ctx.Err())
		return
	}
	// An in-flight query must not publish a response after administrators unbind
	// or replace its data source. Permissions are request-scoped and rechecked on
	// every subsequent lookup, including shared URLs.
	current, currentGeneration, err := h.loadTracingConnection(ctx, clusterID)
	if err != nil || current == nil || *current != *configured || currentGeneration != generation {
		tracingError(c, 409, "TRACING_CONNECTION_CHANGED", "查询期间链路连接已改变，请刷新后重试")
		return
	}
	if err := executor.ValidateCurrent(ctx); err != nil {
		writeTracingUpstreamError(c, err)
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": trace})
}

func writeTracingUpstreamError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrTracingExternalChanged):
		tracingError(c, 409, "TRACING_SOURCE_CHANGED", "查询期间外部数据源配置已变化，请刷新后重试")
	case errors.Is(err, service.ErrTracingExternalScopeMismatch):
		tracingError(c, 403, "TRACING_SOURCE_SCOPE_DENIED", "所选外部数据源与当前集群的固定数据范围不匹配")
	case errors.Is(err, service.ErrTracingExternalUnavailable), errors.Is(err, service.ErrTracingExternalConfigInvalid):
		tracingError(c, 503, "TRACING_EXTERNAL_UNAVAILABLE", "外部链路数据源未登记或服务器配置无效，请联系管理员")
	case errors.Is(err, service.ErrTraceNotFound):
		tracingError(c, 404, "TRACE_NOT_FOUND", "所选时间范围内未找到该链路，请检查采样、保留时间与 Trace ID")
	case errors.Is(err, service.ErrTraceScopeDenied):
		tracingError(c, 403, "TRACE_SCOPE_DENIED", "链路包含未授权或无法确认归属的命名空间/集群，无法展示")
	case errors.Is(err, service.ErrTraceTooLarge):
		tracingError(c, 413, "TRACE_TOO_LARGE", "链路超过安全查询上限，请缩小范围或在数据源侧排查")
	case errors.Is(err, service.ErrTraceInvalidResponse), errors.Is(err, io.ErrUnexpectedEOF):
		tracingError(c, 502, "TRACE_INVALID_RESPONSE", "链路数据不完整或格式不受支持，无法安全展示")
	case errors.Is(err, service.ErrCapabilityReadOnlyExecutorUnavailable):
		tracingError(c, 503, "TRACING_READONLY_UNAVAILABLE", "Tempo 专用只读身份或 Service 允许列表未就绪，请联系管理员")
	case errors.Is(err, context.Canceled):
		tracingError(c, 499, "TRACING_QUERY_CANCELED", "链路查询已取消")
	case errors.Is(err, context.DeadlineExceeded):
		tracingError(c, 504, "TRACING_QUERY_TIMEOUT", "链路查询超时，请缩小时间范围后重试")
	default:
		tracingError(c, 502, "TRACING_UPSTREAM_UNAVAILABLE", "无法访问 Tempo，请检查数据源网络、认证、租户及读取权限")
	}
}
