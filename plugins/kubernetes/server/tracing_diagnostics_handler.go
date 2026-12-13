package server

import (
	"context"
	"errors"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	"k8s.io/apimachinery/pkg/util/validation"
)

// Status capabilities describe supported adapter operations. Diagnostics checks
// report live observations separately; an unprobed search API is not unsupported.
type tracingCapabilities struct {
	TraceByID   bool `json:"traceById"`
	Search      bool `json:"search"`
	Diagnostics bool `json:"diagnostics"`
}

type tracingDiagnosticCheck struct {
	Key     string `json:"key"`
	Status  string `json:"status"`
	Title   string `json:"title"`
	Message string `json:"message"`
}

type tracingDiagnostics struct {
	CheckedAt    string                   `json:"checkedAt"`
	State        string                   `json:"state"`
	Capabilities tracingCapabilities      `json:"capabilities"`
	Checks       []tracingDiagnosticCheck `json:"checks"`
	Suggestions  []string                 `json:"suggestions"`
}

func (h *AddonHandler) GetTracingDiagnostics(c *gin.Context) {
	scope, ok := tracingRequestScope(c)
	if !ok {
		return
	}
	clusterID, ok := parseClusterIDParam(c, "id")
	if !ok {
		return
	}
	namespace := c.Query("namespace")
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
	connection, generation, err := h.loadTracingConnection(c.Request.Context(), clusterID)
	if err != nil {
		tracingError(c, 503, "TRACING_CONFIGURATION_UNAVAILABLE", "暂时无法读取链路连接配置")
		return
	}
	result := tracingDiagnostics{CheckedAt: time.Now().UTC().Format(time.RFC3339Nano), State: "unconfigured", Capabilities: tracingCapabilities{Diagnostics: true}, Checks: []tracingDiagnosticCheck{}, Suggestions: []string{}}
	add := func(key, status, title, message string) {
		result.Checks = append(result.Checks, tracingDiagnosticCheck{Key: key, Status: status, Title: title, Message: message})
	}
	if connection == nil {
		add("configuration", "warning", "链路数据源", "当前集群尚未绑定链路数据源，可继续使用现有日志查询")
		result.Suggestions = append(result.Suggestions, "请管理员接入集群内 Tempo Service，或选择已登记并限定当前集群范围的外部数据源")
		c.JSON(200, gin.H{"code": 0, "data": result})
		return
	}
	result.State = "ready"
	result.Capabilities = tracingCapabilities{TraceByID: true, Search: true, Diagnostics: true}
	add("configuration", "pass", "连接配置", "已保存连接，诊断仅执行受控只读请求")
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	executor, err := h.tracingExecutor(ctx, clusterID, *connection)
	if err != nil {
		result.State = "degraded"
		result.Capabilities.TraceByID = false
		result.Capabilities.Search = false
		message := "集群内 Tempo 专用只读访问未就绪，请检查身份及 Service 允许列表"
		if connection.Kind == "external" {
			message = "受控外部数据源不可用，或登记的集群归属与连接配置不一致，请联系管理员"
		}
		add("source", "error", "数据源访问", message)
		add("instrumentation", "unknown", "应用链路采集", "无法由连接失败判断应用是否已埋点或是否正在上报")
		c.JSON(200, gin.H{"code": 0, "data": result})
		return
	}
	defer executor.Close()
	add("source", "pass", "数据源访问", "已解析当前集群允许使用的数据源及可信集群归属")
	queryAvailable := true
	for _, check := range []struct{ path, key, title string }{{"ready", "connection", "数据源就绪状态"}, {"api/echo", "queryApi", "Tempo 查询入口"}} {
		probeCtx, stop := context.WithTimeout(ctx, 4*time.Second)
		_, probeErr := tracingServiceGET(probeCtx, executor, *connection, check.path, nil, 4096)
		stop()
		if probeErr != nil {
			result.State = "degraded"
			queryAvailable = false
			add(check.key, "error", check.title, "请求失败，请检查服务状态、网络、租户及只读权限；未返回上游响应内容")
		} else {
			add(check.key, "pass", check.title, "只读探测成功；实际链路数据仍需在查询时验证")
		}
	}
	if !queryAvailable {
		result.Capabilities.TraceByID = false
		add("searchApi", "unknown", "条件搜索接口", "连接或查询入口检查失败，本次未继续搜索探测")
	} else if namespace == "" {
		add("searchApi", "unknown", "条件搜索接口", "选择业务命名空间后可执行限定范围的搜索探测")
	} else {
		probeStart := start
		if end.Sub(probeStart) > 15*time.Minute {
			probeStart = end.Add(-15 * time.Minute)
		}
		query, queryErr := service.BuildTraceSearchQuery(service.TraceSearchRequest{Namespace: namespace, Start: probeStart, End: end, Limit: 1}, connection.DataScope)
		if queryErr != nil {
			tracingError(c, 400, "TRACING_INVALID", "当前范围无法构造安全搜索诊断")
			return
		}
		probeCtx, stop := context.WithTimeout(ctx, 4*time.Second)
		raw, probeErr := tracingServiceGET(probeCtx, executor, *connection, "api/search", query, service.TraceSearchMaxBytes)
		stop()
		if probeErr == nil {
			_, _, probeErr = service.ParseTempoSearchCandidates(raw, 1)
		}
		switch {
		case probeErr == nil:
			add("searchApi", "pass", "条件搜索接口", "限定命名空间和集群范围的搜索接口可用；探测窗口最多为所选时间范围末尾 15 分钟，未返回候选链路信息")
		case tracingSearchUnsupported(probeErr):
			result.State = "degraded"
			result.Capabilities.Search = false
			add("searchApi", "warning", "条件搜索接口", "当前数据源未开放受控搜索接口，可继续通过 Trace ID 查询")
		default:
			result.State = "degraded"
			add("searchApi", "error", "条件搜索接口", "受控搜索探测失败，请检查查询权限、数据源版本和查询限制")
		}
	}
	add("instrumentation", "unknown", "应用链路采集", "接口可用或结果为空都不能证明应用是否已埋点；采样、时间范围、保留策略和采集延迟均可能影响结果")
	result.Suggestions = append(result.Suggestions, "确认应用已启用 OpenTelemetry 或兼容埋点，并将链路发送到正确的采集器和租户", "确认资源属性包含 k8s.namespace.name 与稳定的集群标识；共享源必须与登记的数据范围一致", "检查采样策略、采集器导出错误、查询时间范围和链路保留周期")
	if ctx.Err() != nil && !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		writeTracingUpstreamError(c, ctx.Err())
		return
	}
	// Reserve the parent request for final configuration validation if a bounded
	// diagnostic probe exhausted its smaller per-probe deadline.
	validateCtx, stopValidate := context.WithTimeout(c.Request.Context(), 3*time.Second)
	defer stopValidate()
	current, currentGeneration, err := h.loadTracingConnection(validateCtx, clusterID)
	if err != nil || current == nil || currentGeneration != generation || *current != *connection {
		tracingError(c, 409, "TRACING_CONNECTION_CHANGED", "诊断期间链路连接已改变，请刷新后重试")
		return
	}
	if err := executor.ValidateCurrent(validateCtx); err != nil {
		writeTracingUpstreamError(c, err)
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": result})
}
