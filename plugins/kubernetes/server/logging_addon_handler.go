package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/kubernetes"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	k8smodel "github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

const (
	loggingEndpointExternalURL    = "external_url"
	loggingEndpointClusterService = "cluster_service"
	loggingModeExternal           = "external"
	loggingModeManaged            = "managed"
	loggingProviderLoki           = "loki"
	loggingDefaultMaxRangeSeconds = 6 * 60 * 60
	loggingDefaultMaxLines        = 1000
	loggingHardMaxLines           = 2000
	loggingDefaultTimeoutSeconds  = 20
	loggingWorkloadFallbackMaxPod = 50

	errorCodeLoggingNotConfigured     = "LOGGING_NOT_CONFIGURED"
	errorCodeLoggingDisabled          = "LOGGING_DISABLED"
	errorCodeLoggingPermissionDenied  = "LOGGING_PERMISSION_DENIED"
	errorCodeLoggingRawLogQLDenied    = "LOGGING_RAW_LOGQL_DENIED"
	errorCodeLoggingRangeTooLarge     = "LOGGING_QUERY_RANGE_TOO_LARGE"
	errorCodeLoggingLimitTooLarge     = "LOGGING_QUERY_LIMIT_TOO_LARGE"
	errorCodeLoggingInvalid           = "LOGGING_QUERY_INVALID"
	errorCodeLoggingQueryRejected     = "LOGGING_QUERY_REJECTED"
	errorCodeLoggingLokiUnavailable   = "LOGGING_LOKI_UNAVAILABLE"
	errorCodeLoggingLokiTimeout       = "LOGGING_LOKI_TIMEOUT"
	errorCodeLoggingLabelIncompatible = "LOGGING_LABEL_INCOMPATIBLE"
	errorCodeLoggingHistoryPersist    = "LOGGING_QUERY_HISTORY_PERSIST_FAILED"
)

var loggingSafeLabelName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

type loggingEndpointConfig struct {
	Type        string `json:"type"`
	URL         string `json:"url,omitempty"`
	Namespace   string `json:"namespace,omitempty"`
	ServiceName string `json:"serviceName,omitempty"`
	ServicePort int32  `json:"servicePort,omitempty"`
	PortName    string `json:"portName,omitempty"`
	Scheme      string `json:"scheme,omitempty"`
	LogicalURL  string `json:"logicalUrl,omitempty"`
}

type loggingTenantConfig struct {
	Mode          string `json:"mode,omitempty"`
	HeaderName    string `json:"headerName,omitempty"`
	DefaultTenant string `json:"defaultTenant,omitempty"`
}

type loggingQueryLimits struct {
	MaxRangeSeconds int `json:"maxRangeSeconds"`
	MaxLines        int `json:"maxLines"`
	TimeoutSeconds  int `json:"timeoutSeconds"`
	MaxPods         int `json:"maxPods"`
}

type loggingComponentStatus struct {
	Mode    string `json:"mode,omitempty"`
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
}

type loggingHealthStatus struct {
	ErrorCode     string `json:"errorCode,omitempty"`
	Status        string `json:"status"`
	Ready         bool   `json:"ready"`
	HTTPStatus    int    `json:"httpStatus,omitempty"`
	Message       string `json:"message,omitempty"`
	LastError     string `json:"lastError,omitempty"`
	LastCheckedAt string `json:"lastCheckedAt,omitempty"`
}

type loggingCapabilities struct {
	HasNamespaceLabel    bool `json:"hasNamespaceLabel"`
	HasPodLabel          bool `json:"hasPodLabel"`
	HasContainerLabel    bool `json:"hasContainerLabel"`
	HasWorkloadLabel     bool `json:"hasWorkloadLabel"`
	HasWorkloadKindLabel bool `json:"hasWorkloadKindLabel"`
	HasLevelLabel        bool `json:"hasLevelLabel"`
	SupportsTail         bool `json:"supportsTail"`
	SupportsEvents       bool `json:"supportsEvents"`
	SupportsRawLogQL     bool `json:"supportsRawLogQL"`
	WorkloadFallback     bool `json:"workloadFallback"`
}

type loggingAddonConfig struct {
	DataScope             loggingDataScope       `json:"dataScope"`
	ConnectionGeneration  uint64                 `json:"connectionGeneration"`
	Bound                 bool                   `json:"bound"`
	Provider              string                 `json:"provider"`
	Mode                  string                 `json:"mode"`
	Endpoint              loggingEndpointConfig  `json:"endpoint"`
	Tenant                loggingTenantConfig    `json:"tenant,omitempty"`
	QueryLimits           loggingQueryLimits     `json:"queryLimits"`
	LabelMapping          map[string]string      `json:"labelMapping,omitempty"`
	LabelCompatibility    map[string]bool        `json:"labelCompatibility,omitempty"`
	QueryMode             string                 `json:"queryMode,omitempty"`
	Collector             loggingComponentStatus `json:"collector"`
	Retention             loggingComponentStatus `json:"retention"`
	GrafanaDatasource     loggingComponentStatus `json:"grafanaDatasource"`
	Capabilities          loggingCapabilities    `json:"capabilities"`
	Health                loggingHealthStatus    `json:"health"`
	Managed               *loggingManagedConfig  `json:"managed,omitempty"`
	LastSuccessfulQueryAt string                 `json:"lastSuccessfulQueryAt,omitempty"`
	BoundBy               uint                   `json:"boundBy,omitempty"`
	BoundAt               string                 `json:"boundAt,omitempty"`
	LastTestedAt          string                 `json:"lastTestedAt,omitempty"`
	UpdatedBy             uint                   `json:"updatedBy,omitempty"`
	UpdatedAt             string                 `json:"updatedAt,omitempty"`
}

type loggingBindRequest struct {
	DataScope   loggingDataScope      `json:"dataScope"`
	Endpoint    loggingEndpointConfig `json:"endpoint"`
	Tenant      loggingTenantConfig   `json:"tenant"`
	QueryLimits loggingQueryLimits    `json:"queryLimits"`
}

type loggingStatusResponse struct {
	ReadOnlyAccess *loggingReadOnlyStatus `json:"readOnlyAccess,omitempty"`
	AccessScope    *loggingAccessScope    `json:"accessScope,omitempty"`
	SchemaVersion  string                 `json:"schemaVersion"`
	Key            string                 `json:"key"`
	DisplayName    string                 `json:"displayName"`
	Bound          bool                   `json:"bound"`
	Status         string                 `json:"status"`
	Mode           string                 `json:"mode"`
	Config         loggingAddonConfig     `json:"config"`
	Health         loggingHealthStatus    `json:"health"`
	Capabilities   loggingCapabilities    `json:"capabilities"`
	Diagnostics    []loggingDiagnostic    `json:"diagnostics,omitempty"`
	Message        string                 `json:"message,omitempty"`
	UpdatedAt      string                 `json:"updatedAt"`
}

type loggingDiagnostic struct {
	Key     string `json:"key"`
	Name    string `json:"name"`
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
}

type loggingLabelsResponse struct {
	Labels        []string            `json:"labels"`
	Capabilities  loggingCapabilities `json:"capabilities"`
	Compatibility map[string]bool     `json:"labelCompatibility"`
	QueryMode     string              `json:"queryMode"`
	Warnings      []string            `json:"warnings,omitempty"`
}

type loggingFieldFilter struct {
	Source   string `json:"source"`
	Field    string `json:"field"`
	Operator string `json:"operator"`
	Value    string `json:"value"`
}

type loggingContextQueryRequest struct {
	Filters       []loggingFieldFilter `json:"filters,omitempty"`
	Cursor        string               `json:"cursor,omitempty"`
	Scope         string               `json:"scope"`
	Namespace     string               `json:"namespace"`
	Pod           string               `json:"pod"`
	Container     string               `json:"container"`
	WorkloadKind  string               `json:"workloadKind"`
	WorkloadName  string               `json:"workloadName"`
	Pods          []string             `json:"pods,omitempty"`
	Containers    []string             `json:"containers,omitempty"`
	WorkloadNames []string             `json:"workloadNames,omitempty"`
	Level         string               `json:"level"`
	Keyword       string               `json:"keyword"`
	KeywordMode   string               `json:"keywordMode"`
	Keywords      []string             `json:"keywords,omitempty"`
	KeywordMatch  string               `json:"keywordMatch,omitempty"`
	IgnoreCase    bool                 `json:"ignoreCase,omitempty"`
	Start         string               `json:"start"`
	End           string               `json:"end"`
	Limit         int                  `json:"limit"`
	Direction     string               `json:"direction"`
}

type loggingRangeQueryRequest struct {
	Query     string `json:"query"`
	Start     string `json:"start"`
	End       string `json:"end"`
	Limit     int    `json:"limit"`
	Direction string `json:"direction"`
}

type loggingQueryStats struct {
	TotalLines     int   `json:"totalLines"`
	DurationMs     int64 `json:"durationMs"`
	BytesProcessed int64 `json:"bytesProcessed"`
}

type loggingLogLine struct {
	Timestamp string            `json:"timestamp"`
	UnixNano  string            `json:"unixNano"`
	Namespace string            `json:"namespace,omitempty"`
	Workload  string            `json:"workload,omitempty"`
	Pod       string            `json:"pod,omitempty"`
	Container string            `json:"container,omitempty"`
	Level     string            `json:"level,omitempty"`
	Message   string            `json:"message"`
	Labels    map[string]string `json:"labels,omitempty"`
}

type loggingQueryResponse struct {
	NextCursor    string            `json:"nextCursor,omitempty"`
	SchemaVersion string            `json:"schemaVersion"`
	QueryID       string            `json:"queryId"`
	ExecutedLogQL string            `json:"executedLogQL,omitempty"`
	Lines         []loggingLogLine  `json:"lines"`
	Truncated     bool              `json:"truncated"`
	Stats         loggingQueryStats `json:"stats"`
	Warnings      []string          `json:"warnings,omitempty"`
}

type lokiLabelsAPIResponse struct {
	Status string   `json:"status"`
	Data   []string `json:"data"`
	Error  string   `json:"error"`
}

type lokiQueryRangeAPIResponse struct {
	Status string `json:"status"`
	Error  string `json:"error"`
	Data   struct {
		ResultType string `json:"resultType"`
		Result     []struct {
			Stream map[string]string `json:"stream"`
			Values [][]string        `json:"values"`
		} `json:"result"`
		Stats map[string]any `json:"stats"`
	} `json:"data"`
}

type loggingQueryPlan struct {
	LogQL        string
	Warnings     []string
	UsedFallback bool
}

func defaultLoggingConfig() loggingAddonConfig {
	return loggingAddonConfig{
		Bound:    false,
		Provider: loggingProviderLoki,
		Mode:     addonModeNotConfigured,
		Endpoint: loggingEndpointConfig{Type: loggingEndpointExternalURL, Scheme: "http"},
		QueryLimits: loggingQueryLimits{
			MaxRangeSeconds: loggingDefaultMaxRangeSeconds,
			MaxLines:        loggingDefaultMaxLines,
			TimeoutSeconds:  loggingDefaultTimeoutSeconds,
			MaxPods:         loggingWorkloadFallbackMaxPod,
		},
		LabelCompatibility: map[string]bool{},
		QueryMode:          "not_configured",
		Collector:          loggingComponentStatus{Mode: "external", Status: "skipped"},
		Retention:          loggingComponentStatus{Mode: "external_managed", Status: "unknown"},
		GrafanaDatasource:  loggingComponentStatus{Status: "skipped"},
		Capabilities:       loggingCapabilities{},
		Health:             loggingHealthStatus{Status: "not_configured", Ready: false},
	}
}

func (h *AddonHandler) loggingReadClientset(ctx context.Context, clusterID, _ uint) (*kubernetes.Clientset, error) {
	executor, err := h.resolveCapabilityReadOnlyExecutor(ctx, clusterID)
	if err != nil {
		return nil, err
	}
	if executor.Kubernetes == nil {
		return nil, errors.New("logging read-only executor Kubernetes client is unavailable")
	}
	return executor.Kubernetes, nil
}

func (h *AddonHandler) GetLoggingStatus(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	cfg, _, err := h.loadLoggingAddonConfig(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取 Loki 绑定配置失败: " + err.Error()})
		return
	}
	status := h.loggingStatusFromConfig(cfg, nil)
	status.AccessScope, _ = loggingScope(c.Request.Context())
	status = h.withLoggingReadOnlyStatus(c.Request.Context(), clusterID, status, status.AccessScope != nil && status.AccessScope.PlatformAdmin)
	if status.AccessScope != nil && !status.AccessScope.PlatformAdmin {
		status.Capabilities.SupportsRawLogQL = false
		status.Config.Capabilities.SupportsRawLogQL = false
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": status})
}

func (h *AddonHandler) TestLogging(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	cfg, ok := h.loggingConfigFromRequestOrCurrent(c, clusterID, userID)
	if !ok {
		return
	}
	probed, labels, err := h.probeLoggingConfig(c.Request.Context(), clusterID, userID, cfg)
	if err != nil {
		writeLoggingClientError(c, err)
		return
	}
	resp := h.loggingStatusFromConfig(probed, loggingDiagnosticsFromConfig(probed, labels, nil))
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": resp})
}

func (h *AddonHandler) BindLogging(c *gin.Context) {
	if !RequireAdmin(c, h.db) {
		return
	}
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	current, _, err := h.loadLoggingAddonConfig(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取 Loki 绑定配置失败"})
		return
	}
	if current.Mode == loggingModeManaged || current.Managed != nil {
		c.JSON(http.StatusConflict, gin.H{"code": http.StatusConflict, "errorCode": "LEGACY_MANAGED_INSTANCE_READ_ONLY", "message": "托管日志实例处于只读保护，不能通过外部绑定覆盖"})
		return
	}
	cfg, ok := h.loggingConfigFromRequest(c, userID)
	if !ok {
		return
	}
	probed, _, err := h.probeLoggingConfig(c.Request.Context(), clusterID, userID, cfg)
	if err != nil {
		writeLoggingClientError(c, err)
		return
	}
	if !probed.Health.Ready {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"code": http.StatusUnprocessableEntity, "errorCode": errorCodeLoggingLokiUnavailable, "message": firstNonEmpty(probed.Health.Message, "Loki 未通过连接测试"), "data": h.loggingStatusFromConfig(probed, nil)})
		return
	}
	now := time.Now().Format(time.RFC3339)
	probed.Bound = true
	probed.Mode = loggingModeExternal
	probed.BoundBy = userID
	probed.BoundAt = now
	probed.UpdatedBy = userID
	probed.UpdatedAt = now
	probed.LastTestedAt = now
	if err := h.persistLoggingAddonConfig(c.Request.Context(), clusterID, userID, probed); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "保存 Loki 绑定失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": h.loggingStatusFromConfig(probed, nil)})
}

func (h *AddonHandler) UnbindLogging(c *gin.Context) {
	if !RequireAdmin(c, h.db) {
		return
	}
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	current, _, err := h.loadLoggingAddonConfig(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取 Loki 绑定配置失败"})
		return
	}
	if current.Mode == loggingModeManaged || current.Managed != nil {
		c.JSON(http.StatusConflict, gin.H{"code": http.StatusConflict, "errorCode": "LEGACY_MANAGED_INSTANCE_READ_ONLY", "message": "托管日志实例不能通过解除绑定隐式分离"})
		return
	}
	cfg := defaultLoggingConfig()
	cfg.UpdatedBy = userID
	cfg.UpdatedAt = time.Now().Format(time.RFC3339)
	if err := h.persistLoggingAddonConfig(c.Request.Context(), clusterID, userID, cfg); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "解除 Loki 绑定失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": h.loggingStatusFromConfig(cfg, nil)})
}

func (h *AddonHandler) GetLoggingLabels(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	cfg, _, err := h.loadLoggingAddonConfig(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取 Loki 配置失败: " + err.Error()})
		return
	}
	if !cfg.Bound {
		writeLoggingError(c, http.StatusConflict, errorCodeLoggingNotConfigured, "聚合日志未启用")
		return
	}
	labels, err := h.fetchLoggingLabels(c.Request.Context(), clusterID, h.loggingAccessUserID(cfg, userID), cfg)
	if err != nil {
		writeLoggingClientError(c, err)
		return
	}
	compat := loggingLabelCompatibility(labels)
	cfg.LabelMapping = discoverLoggingLabelMapping(labels)
	for canonical := range cfg.LabelMapping {
		compat[canonical] = true
	}
	cfg.LabelCompatibility = compat
	cfg.Capabilities = loggingCapabilitiesFromCompatibility(compat)
	cfg.QueryMode = loggingQueryMode(compat)
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": loggingLabelsResponse{
		Labels:        labels,
		Capabilities:  cfg.Capabilities,
		Compatibility: compat,
		QueryMode:     cfg.QueryMode,
		Warnings:      loggingCompatibilityWarnings(compat),
	}})
}

func (h *AddonHandler) GetLoggingLabelValues(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	name := strings.TrimSpace(c.Param("name"))
	if !loggingSafeLabelName.MatchString(name) {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "Label 名称不合法")
		return
	}
	cfg, _, err := h.loadLoggingAddonConfig(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取 Loki 配置失败: " + err.Error()})
		return
	}
	if !cfg.Bound {
		writeLoggingError(c, http.StatusConflict, errorCodeLoggingNotConfigured, "聚合日志未启用")
		return
	}
	values, err := h.fetchLoggingLabelValues(c.Request.Context(), clusterID, h.loggingAccessUserID(cfg, userID), cfg, name)
	if err != nil {
		writeLoggingClientError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": gin.H{"name": name, "values": values}})
}

func (h *AddonHandler) QueryLoggingRange(c *gin.Context) {
	if !RequireAdmin(c, h.db) {
		return
	}
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	var req loggingRangeQueryRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "请求参数错误: "+err.Error())
		return
	}
	cfg, _, err := h.loadLoggingAddonConfig(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取 Loki 配置失败: " + err.Error()})
		return
	}
	if !cfg.Bound {
		writeLoggingError(c, http.StatusConflict, errorCodeLoggingNotConfigured, "聚合日志未启用")
		return
	}
	start, end, limit, direction, ok := validateLoggingQueryWindow(c, cfg.QueryLimits, req.Start, req.End, req.Limit, req.Direction)
	if !ok {
		return
	}
	if strings.TrimSpace(req.Query) == "" {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "LogQL 不能为空")
		return
	}
	resp, err := h.executeLoggingRangeQuery(c.Request.Context(), clusterID, h.loggingAccessUserID(cfg, userID), cfg, req.Query, start, end, limit, direction, true, nil)
	if err != nil {
		writeLoggingClientError(c, err)
		return
	}
	if err := h.recordLoggingQuery(c.Request.Context(), c, clusterID, loggingAuditPayload{
		QueryID:     resp.QueryID,
		Action:      "query-range",
		StartAt:     &start,
		EndAt:       &end,
		Limit:       limit,
		Direction:   direction,
		RawLogQL:    true,
		Query:       req.Query,
		Request:     req,
		Warnings:    resp.Warnings,
		ResultLines: len(resp.Lines),
		Truncated:   resp.Truncated,
		DurationMs:  resp.Stats.DurationMs,
		Status:      "success",
	}); err != nil {
		writeLoggingHistoryPersistError(c)
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": resp})
}

func (h *AddonHandler) QueryLoggingContext(c *gin.Context) {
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
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取 Loki 配置失败: " + err.Error()})
		return
	}
	if !cfg.Bound {
		writeLoggingError(c, http.StatusConflict, errorCodeLoggingNotConfigured, "聚合日志未启用")
		return
	}
	start, end, limit, direction, ok := validateLoggingQueryWindow(c, cfg.QueryLimits, req.Start, req.End, req.Limit, req.Direction)
	if !ok {
		return
	}
	clientset, err := loggingActorClient(c.Request.Context())
	if err != nil {
		writeLoggingError(c, http.StatusForbidden, errorCodeLoggingPermissionDenied, "获取用户集群访问凭据失败: "+err.Error())
		return
	}
	plan, err := h.buildLoggingContextQuery(c.Request.Context(), clientset, cfg, req)
	if err != nil {
		writeLoggingQueryPlanError(c, err)
		return
	}
	if _, err := decodeLoggingPageCursor(req.Cursor, loggingPageFingerprint(clusterID, userID, cfg, plan, start, end, direction), start, end, minInt(normalizeLoggingQueryLimits(cfg.QueryLimits).MaxLines, loggingHardMaxLines)); err != nil {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, err.Error())
		return
	}
	resp, err := h.executeLoggingContextPage(c.Request.Context(), clusterID, userID, cfg, plan, start, end, limit, direction, req.Cursor)
	if err != nil {
		writeLoggingClientError(c, err)
		return
	}
	if err := h.recordLoggingQuery(c.Request.Context(), c, clusterID, loggingAuditPayload{
		QueryID:      resp.QueryID,
		Action:       "context-query",
		Scope:        req.Scope,
		Namespace:    req.Namespace,
		WorkloadKind: req.WorkloadKind,
		WorkloadName: req.WorkloadName,
		Pod:          req.Pod,
		Container:    req.Container,
		StartAt:      &start,
		EndAt:        &end,
		Limit:        limit,
		Direction:    direction,
		Query:        plan.LogQL,
		Request:      req,
		Warnings:     resp.Warnings,
		ResultLines:  len(resp.Lines),
		Truncated:    resp.Truncated,
		DurationMs:   resp.Stats.DurationMs,
		Status:       "success",
	}); err != nil {
		writeLoggingHistoryPersistError(c)
		return
	}
	if resp.Stats.TotalLines > 0 {
		cfg.LastSuccessfulQueryAt = time.Now().Format(time.RFC3339)
		_ = h.persistLoggingAddonConfig(c.Request.Context(), clusterID, cfg.BoundBy, cfg)
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": resp})
}

func (h *AddonHandler) GetLoggingDiagnostics(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	cfg, _, err := h.loadLoggingAddonConfig(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取 Loki 配置失败: " + err.Error()})
		return
	}
	diagnostics := loggingDiagnosticsFromConfig(cfg, nil, nil)
	if cfg.Bound {
		probed, labels, probeErr := h.probeLoggingConfig(c.Request.Context(), clusterID, h.loggingAccessUserID(cfg, userID), cfg)
		if probeErr != nil {
			diagnostics = loggingDiagnosticsFromConfig(cfg, nil, probeErr)
		} else {
			cfg = probed
			diagnostics = loggingDiagnosticsFromConfig(probed, labels, nil)
		}
	}
	if cfg.Mode == loggingModeManaged {
		namespace := managedLoggingNamespaceDefault
		if cfg.Managed != nil && cfg.Managed.Namespace != "" {
			namespace = cfg.Managed.Namespace
		}
		if managedStatus, statusErr := h.collectManagedLoggingStatus(c.Request.Context(), clusterID, userID, namespace); statusErr == nil {
			diagnostics = append(diagnostics, managedStatus.Diagnostics...)
		}
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": gin.H{
		"status":      h.loggingStatusFromConfig(cfg, diagnostics),
		"diagnostics": diagnostics,
	}})
}

func (h *AddonHandler) loggingAddonItem(ctx context.Context, clusterID uint, detectedAt time.Time) (addonItem, error) {
	cfg, _, err := h.loadLoggingAddonConfig(ctx, clusterID)
	if err != nil {
		cfg = defaultLoggingConfig()
	}
	status := loggingAddonStatus(cfg)
	mode := cfg.Mode
	if mode == "" {
		mode = addonModeNotConfigured
	}
	caps := addonCapabilities{
		Logging:              cfg.Bound,
		Query:                cfg.Bound && cfg.Health.Status != "error",
		ContextQuery:         cfg.Bound,
		Tail:                 cfg.Bound && cfg.Capabilities.SupportsTail,
		RawLogQL:             false,
		WorkloadFallback:     cfg.Capabilities.WorkloadFallback,
		HasNamespaceLabel:    cfg.Capabilities.HasNamespaceLabel,
		HasPodLabel:          cfg.Capabilities.HasPodLabel,
		HasContainerLabel:    cfg.Capabilities.HasContainerLabel,
		HasWorkloadLabel:     cfg.Capabilities.HasWorkloadLabel,
		HasWorkloadKindLabel: cfg.Capabilities.HasWorkloadKindLabel,
		HasLevelLabel:        cfg.Capabilities.HasLevelLabel,
	}
	actions := map[string]bool{
		"bind":        !cfg.Bound || cfg.Mode != loggingModeManaged,
		"install":     !cfg.Bound || cfg.Mode != loggingModeManaged,
		"uninstall":   cfg.Bound && cfg.Mode == loggingModeManaged,
		"unbind":      cfg.Bound && cfg.Mode != loggingModeManaged,
		"test":        true,
		"query":       cfg.Bound,
		"diagnostics": true,
	}
	lastDetectedAt := detectedAt.Format(time.RFC3339)
	if cfg.Bound {
		// Loading a saved Loki endpoint does not prove it is currently healthy.
		// A missing health timestamp therefore stays Unknown in addon-v1.
		lastDetectedAt = strings.TrimSpace(cfg.Health.LastCheckedAt)
	}
	return addonItem{
		Key:            addonKeyLogging,
		Name:           addonNameLogging,
		Category:       "observability",
		Route:          "/kubernetes/addons/logging",
		Status:         status,
		Mode:           mode,
		Namespace:      cfg.Endpoint.Namespace,
		Version:        firstNonEmpty(cfg.Endpoint.LogicalURL, cfg.Endpoint.URL, loggingProviderLoki),
		LastDetectedAt: lastDetectedAt,
		Summary: addonSummary{
			Loki:       cfg.Health.Status,
			Collector:  cfg.Collector.Status,
			Retention:  cfg.Retention.Status,
			Provider:   cfg.Provider,
			LogicalURL: firstNonEmpty(cfg.Endpoint.LogicalURL, cfg.Endpoint.URL),
			LastError:  cfg.Health.LastError,
			QueryMode:  cfg.QueryMode,
		},
		Capabilities: caps,
		FeatureFlags: phaseOneFeatureFlags(),
		Actions:      actions,
	}, err
}

func (h *AddonHandler) loggingConfigFromRequestOrCurrent(c *gin.Context, clusterID uint, userID uint) (loggingAddonConfig, bool) {
	var req loggingBindRequest
	if err := c.ShouldBindJSON(&req); err != nil && err.Error() != "EOF" {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "请求参数错误: "+err.Error())
		return loggingAddonConfig{}, false
	}
	if req.Endpoint.Type != "" || req.Endpoint.URL != "" || req.Endpoint.ServiceName != "" {
		return h.loggingConfigFromRequestData(c, req, userID)
	}
	cfg, _, err := h.loadLoggingAddonConfig(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取 Loki 配置失败: " + err.Error()})
		return loggingAddonConfig{}, false
	}
	if !cfg.Bound {
		writeLoggingError(c, http.StatusConflict, errorCodeLoggingNotConfigured, "当前集群尚未绑定 Loki，也未提供待测试配置")
		return loggingAddonConfig{}, false
	}
	return cfg, true
}

func (h *AddonHandler) loggingConfigFromRequest(c *gin.Context, userID uint) (loggingAddonConfig, bool) {
	var req loggingBindRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "请求参数错误: "+err.Error())
		return loggingAddonConfig{}, false
	}
	return h.loggingConfigFromRequestData(c, req, userID)
}

func (h *AddonHandler) loggingConfigFromRequestData(c *gin.Context, req loggingBindRequest, userID uint) (loggingAddonConfig, bool) {
	cfg := defaultLoggingConfig()
	cfg.Bound = true
	cfg.Mode = loggingModeExternal
	cfg.Endpoint = normalizeLoggingEndpoint(req.Endpoint)
	cfg.Tenant = normalizeLoggingTenant(req.Tenant)
	cfg.DataScope = req.DataScope
	cfg.QueryLimits = normalizeLoggingQueryLimits(req.QueryLimits)
	cfg.BoundBy = userID
	if err := validateLoggingEndpoint(cfg.Endpoint); err != nil {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, err.Error())
		return loggingAddonConfig{}, false
	}
	if cfg.Endpoint.Type == loggingEndpointExternalURL {
		parsed, err := normalizeLoggingExternalURL(cfg.Endpoint.URL)
		if err != nil {
			writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, err.Error())
			return loggingAddonConfig{}, false
		}
		cfg.Endpoint.URL = strings.TrimRight(parsed.String(), "/")
		cfg.Endpoint.LogicalURL = cfg.Endpoint.URL
	} else {
		cfg.Endpoint.LogicalURL = fmt.Sprintf("%s://%s.%s.svc:%d", cfg.Endpoint.Scheme, cfg.Endpoint.ServiceName, cfg.Endpoint.Namespace, cfg.Endpoint.ServicePort)
	}
	return cfg, true
}

func (h *AddonHandler) probeLoggingConfig(ctx context.Context, clusterID uint, userID uint, cfg loggingAddonConfig) (loggingAddonConfig, []string, error) {
	cfg = normalizeLoadedLoggingConfig(cfg)
	probeUserID := h.loggingAccessUserID(cfg, userID)
	testedAt := time.Now().Format(time.RFC3339)
	readyRaw, statusCode, readyErr := h.loggingLokiRaw(ctx, clusterID, probeUserID, cfg, http.MethodGet, "/ready", url.Values{}, nil)
	if readyErr != nil {
		failure := classifyLoggingConnectionError(readyErr)
		cfg.Health = loggingHealthStatus{Status: "unreachable", Ready: false, ErrorCode: failure.code, HTTPStatus: statusCode, LastError: failure.message, Message: failure.message, LastCheckedAt: testedAt}
		return cfg, nil, failure
	}
	readyText := strings.TrimSpace(string(readyRaw))
	labels, labelsErr := h.fetchLoggingLabels(ctx, clusterID, probeUserID, cfg)
	if labelsErr != nil {
		failure := classifyLoggingConnectionError(labelsErr)
		cfg.Health = loggingHealthStatus{Status: "degraded", Ready: false, ErrorCode: failure.code, HTTPStatus: statusCode, LastError: failure.message, Message: "Loki ready 可访问，但标签查询失败：" + failure.message, LastCheckedAt: testedAt}
		return cfg, nil, failure
	}
	compat := loggingLabelCompatibility(labels)
	cfg.LabelMapping = discoverLoggingLabelMapping(labels)
	for canonical := range cfg.LabelMapping {
		compat[canonical] = true
	}
	if err := validateLoggingScopeLabel(cfg, labels); err != nil {
		cfg.Health = loggingHealthStatus{Status: "degraded", Ready: false, HTTPStatus: statusCode, Message: err.Error(), LastError: err.Error(), LastCheckedAt: testedAt}
		return cfg, labels, nil
	}
	cfg.LabelCompatibility = compat
	cfg.Capabilities = loggingCapabilitiesFromCompatibility(compat)
	cfg.QueryMode = loggingQueryMode(compat)
	cfg.Health = loggingHealthStatus{Status: "ready", Ready: true, HTTPStatus: statusCode, Message: firstNonEmpty(readyText, "Loki ready 和 labels API 可访问"), LastCheckedAt: testedAt}
	if cfg.Mode == loggingModeManaged {
		cfg.Collector = loggingComponentStatus{Mode: "managed", Status: firstNonEmpty(cfg.Collector.Status, "ready"), Message: firstNonEmpty(cfg.Collector.Message, "Alloy DaemonSet 由 OpsHub 管理")}
		cfg.Retention = loggingComponentStatus{Mode: "managed", Status: firstNonEmpty(cfg.Retention.Status, "enabled"), Message: firstNonEmpty(cfg.Retention.Message, "Compactor retention 由 OpsHub 管理")}
	} else {
		cfg.Collector = loggingComponentStatus{Mode: "external", Status: "skipped"}
		cfg.Retention = loggingComponentStatus{Mode: "external_managed", Status: "unknown"}
	}
	cfg.GrafanaDatasource = loggingComponentStatus{Status: "skipped"}
	return cfg, labels, nil
}

func (h *AddonHandler) loadLoggingAddonConfig(ctx context.Context, clusterID uint) (loggingAddonConfig, *k8smodel.ClusterAddon, error) {
	return loadLoggingAddonConfigFromDB(ctx, h.db, clusterID)
}

func loadLoggingAddonConfigFromDB(ctx context.Context, db *gorm.DB, clusterID uint) (loggingAddonConfig, *k8smodel.ClusterAddon, error) {
	cfg := defaultLoggingConfig()
	var binding k8smodel.IntegrationBinding
	if db.Migrator().HasTable(&binding) {
		err := db.WithContext(ctx).Where("cluster_id = ? AND integration_key = ?", clusterID, "loki").Take(&binding).Error
		if err == nil {
			var saved struct {
				LoggingWorkbench *loggingAddonConfig `json:"loggingWorkbench"`
			}
			if err := json.Unmarshal([]byte(binding.ConfigJSON), &saved); err != nil {
				return cfg, nil, err
			}
			if saved.LoggingWorkbench != nil {
				saved.LoggingWorkbench.ConnectionGeneration = binding.Generation
				return normalizeLoadedLoggingConfig(*saved.LoggingWorkbench), nil, nil
			}
			cfg.ConnectionGeneration = binding.Generation
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return cfg, nil, err
		}
	}
	var addon k8smodel.ClusterAddon
	err := db.WithContext(ctx).
		Where("cluster_id = ? AND addon_key = ? AND deleted_at IS NULL", clusterID, addonKeyLogging).
		First(&addon).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return cfg, nil, nil
		}
		return cfg, nil, err
	}
	if strings.TrimSpace(addon.ConfigJSON) != "" {
		if err := json.Unmarshal([]byte(addon.ConfigJSON), &cfg); err != nil {
			return defaultLoggingConfig(), &addon, err
		}
	}
	cfg = normalizeLoadedLoggingConfig(cfg)
	return cfg, &addon, nil
}

func (h *AddonHandler) persistLoggingAddonConfig(ctx context.Context, clusterID uint, userID uint, cfg loggingAddonConfig) error {
	return persistLoggingAddonConfigToDB(ctx, h.db, clusterID, userID, cfg)
}

func persistLoggingAddonConfigToDB(ctx context.Context, db *gorm.DB, clusterID uint, userID uint, cfg loggingAddonConfig) error {
	cfg = normalizeLoadedLoggingConfig(cfg)
	configJSON, _ := json.Marshal(cfg)
	summary := addonSummary{
		Loki:       cfg.Health.Status,
		Collector:  cfg.Collector.Status,
		Retention:  cfg.Retention.Status,
		Provider:   cfg.Provider,
		LogicalURL: firstNonEmpty(cfg.Endpoint.LogicalURL, cfg.Endpoint.URL),
		LastError:  cfg.Health.LastError,
		QueryMode:  cfg.QueryMode,
	}
	summaryJSON, _ := json.Marshal(summary)
	componentJSON, _ := json.Marshal(map[string]string{"loki": cfg.Provider})
	resourcesJSON, _ := json.Marshal([]any{})
	now := time.Now()
	status := loggingAddonStatus(cfg)
	mode := cfg.Mode
	namespace := cfg.Endpoint.Namespace
	version := firstNonEmpty(cfg.Endpoint.LogicalURL, cfg.Endpoint.URL, "loki-external")
	var existing k8smodel.ClusterAddon
	err := db.WithContext(ctx).Where("cluster_id = ? AND addon_key = ?", clusterID, addonKeyLogging).First(&existing).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return db.WithContext(ctx).Create(&k8smodel.ClusterAddon{
				ClusterID:             uint64(clusterID),
				AddonKey:              addonKeyLogging,
				DisplayName:           addonNameLogging,
				Mode:                  mode,
				Status:                status,
				Namespace:             stringPtrOrNil(namespace),
				Version:               &version,
				ComponentVersionsJSON: string(componentJSON),
				ConfigJSON:            string(configJSON),
				SummaryJSON:           string(summaryJSON),
				AppliedResourcesJSON:  string(resourcesJSON),
				LastDetectedAt:        &now,
				InstalledBy:           uint64(userID),
			}).Error
		}
		return err
	}
	return db.WithContext(ctx).Model(&existing).Updates(map[string]any{
		"display_name":            addonNameLogging,
		"mode":                    mode,
		"status":                  status,
		"namespace":               stringPtrOrNil(namespace),
		"version":                 &version,
		"component_versions_json": string(componentJSON),
		"config_json":             string(configJSON),
		"summary_json":            string(summaryJSON),
		"applied_resources_json":  string(resourcesJSON),
		"last_detected_at":        &now,
		"installed_by":            uint64(userID),
		"updated_at":              now,
	}).Error
}

func (h *AddonHandler) loggingLokiRaw(ctx context.Context, clusterID uint, userID uint, cfg loggingAddonConfig, method string, apiPath string, query url.Values, body []byte) ([]byte, int, error) {
	return h.loggingLokiRawWithClient(ctx, clusterID, userID, cfg, method, apiPath, query, body, nil)
}

// A multi-bucket query may reuse a client after verifying its cluster identity
// once for this request. Its read-only transport restrictions remain in force.
func (h *AddonHandler) loggingLokiRawWithClient(ctx context.Context, clusterID uint, userID uint, cfg loggingAddonConfig, method string, apiPath string, query url.Values, body []byte, clientset *kubernetes.Clientset) ([]byte, int, error) {
	if err := validateLoggingAPIPath(apiPath); err != nil {
		return nil, 0, err
	}
	timeout := time.Duration(normalizeLoggingQueryLimits(cfg.QueryLimits).TimeoutSeconds) * time.Second
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if cfg.Endpoint.Type == loggingEndpointClusterService {
		if clientset == nil {
			var err error
			clientset, err = h.loggingReadClientset(reqCtx, clusterID, userID)
			if err != nil {
				return nil, 0, classifyLoggingConnectionError(err)
			}
		}
		raw, status, err := loggingKubeServiceRaw(reqCtx, clientset, cfg, method, apiPath, query, body)
		if err != nil {
			return nil, status, classifyLoggingLokiError(apiPath, status, err)
		}
		return raw, status, nil
	}
	base, err := normalizeLoggingExternalURL(cfg.Endpoint.URL)
	if err != nil {
		return nil, 0, err
	}
	target := strings.TrimRight(base.String(), "/") + apiPath
	if encoded := query.Encode(); encoded != "" {
		target += "?" + encoded
	}
	req, err := http.NewRequestWithContext(reqCtx, method, target, strings.NewReader(string(body)))
	if err != nil {
		return nil, 0, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if cfg.Tenant.HeaderName != "" && cfg.Tenant.DefaultTenant != "" {
		req.Header.Set(cfg.Tenant.HeaderName, cfg.Tenant.DefaultTenant)
	}
	client := &http.Client{
		Timeout: timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return http.ErrUseLastResponse
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if readErr != nil {
		return nil, resp.StatusCode, readErr
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		err := fmt.Errorf("Loki %s 返回 HTTP %d: %s", apiPath, resp.StatusCode, strings.TrimSpace(string(raw)))
		return nil, resp.StatusCode, classifyLoggingLokiError(apiPath, resp.StatusCode, err)
	}
	return raw, resp.StatusCode, nil
}

func loggingKubeServiceRaw(ctx context.Context, clientset *kubernetes.Clientset, cfg loggingAddonConfig, method string, apiPath string, query url.Values, body []byte) ([]byte, int, error) {
	name := cfg.Endpoint.ServiceName
	if cfg.Endpoint.PortName != "" {
		name += ":" + cfg.Endpoint.PortName
	} else if cfg.Endpoint.ServicePort > 0 {
		name += ":" + strconv.Itoa(int(cfg.Endpoint.ServicePort))
	}
	request := clientset.CoreV1().RESTClient().Get()
	switch method {
	case http.MethodPost:
		request = clientset.CoreV1().RESTClient().Post()
	case http.MethodPut:
		request = clientset.CoreV1().RESTClient().Put()
	case http.MethodDelete:
		request = clientset.CoreV1().RESTClient().Delete()
	}
	request = request.Namespace(cfg.Endpoint.Namespace).
		Resource("services").
		Name(name).
		SubResource("proxy").
		Timeout(time.Duration(normalizeLoggingQueryLimits(cfg.QueryLimits).TimeoutSeconds) * time.Second)
	for _, segment := range strings.Split(strings.TrimPrefix(apiPath, "/"), "/") {
		if segment != "" {
			request = request.Suffix(segment)
		}
	}
	for key, values := range query {
		for _, value := range values {
			request = request.Param(key, value)
		}
	}
	if cfg.Tenant.HeaderName != "" && cfg.Tenant.DefaultTenant != "" {
		request = request.SetHeader(cfg.Tenant.HeaderName, cfg.Tenant.DefaultTenant)
	}
	if body != nil {
		request = request.SetHeader("Content-Type", "application/x-www-form-urlencoded").Body(body)
	}
	var status int
	raw, err := request.Do(ctx).StatusCode(&status).Raw()
	if err != nil {
		// client-go can omit Result.statusCode for non-Kubernetes content types.
		// Recover the HTTP status and preserve the body only in the internal cause.
		var apiStatus k8serrors.APIStatus
		if status == 0 && errors.As(err, &apiStatus) {
			status = int(apiStatus.Status().Code)
		}
		if len(raw) > 0 {
			err = fmt.Errorf("%w: %s", err, strings.TrimSpace(string(raw)))
		}
		return nil, status, err
	}
	return raw, http.StatusOK, nil
}

func (h *AddonHandler) fetchLoggingLabels(ctx context.Context, clusterID uint, userID uint, cfg loggingAddonConfig) ([]string, error) {
	raw, _, err := h.loggingLokiRaw(ctx, clusterID, userID, cfg, http.MethodGet, "/loki/api/v1/labels", url.Values{}, nil)
	if err != nil {
		return nil, err
	}
	var resp lokiLabelsAPIResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("解析 Loki labels 响应失败: %w", err)
	}
	if resp.Status != "success" {
		return nil, fmt.Errorf("Loki labels 查询失败: %s", firstNonEmpty(resp.Error, resp.Status))
	}
	sort.Strings(resp.Data)
	return resp.Data, nil
}

func (h *AddonHandler) fetchLoggingLabelValues(ctx context.Context, clusterID uint, userID uint, cfg loggingAddonConfig, name string) ([]string, error) {
	raw, _, err := h.loggingLokiRaw(ctx, clusterID, userID, cfg, http.MethodGet, "/loki/api/v1/label/"+url.PathEscape(name)+"/values", url.Values{}, nil)
	if err != nil {
		return nil, err
	}
	var resp lokiLabelsAPIResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("解析 Loki label values 响应失败: %w", err)
	}
	if resp.Status != "success" {
		return nil, fmt.Errorf("Loki label values 查询失败: %s", firstNonEmpty(resp.Error, resp.Status))
	}
	sort.Strings(resp.Data)
	return resp.Data, nil
}

func (h *AddonHandler) executeLoggingRangeQuery(ctx context.Context, clusterID uint, userID uint, cfg loggingAddonConfig, query string, start time.Time, end time.Time, limit int, direction string, includeLogQL bool, warnings []string) (loggingQueryResponse, error) {
	started := time.Now()
	params := url.Values{}
	params.Set("query", query)
	params.Set("start", strconv.FormatInt(start.UnixNano(), 10))
	params.Set("end", strconv.FormatInt(end.UnixNano(), 10))
	params.Set("limit", strconv.Itoa(limit+1))
	params.Set("direction", direction)
	raw, _, err := h.loggingLokiRaw(ctx, clusterID, userID, cfg, http.MethodGet, "/loki/api/v1/query_range", params, nil)
	if err != nil {
		return loggingQueryResponse{}, err
	}
	var resp lokiQueryRangeAPIResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return loggingQueryResponse{}, fmt.Errorf("解析 Loki query_range 响应失败: %w", err)
	}
	if resp.Status != "success" {
		return loggingQueryResponse{}, fmt.Errorf("Loki query_range 查询失败: %s", firstNonEmpty(resp.Error, resp.Status))
	}
	for i := range resp.Data.Result {
		if err := validateLoggingResultScope(ctx, cfg, resp.Data.Result[i].Stream); err != nil {
			return loggingQueryResponse{}, err
		}
		for canonical, actual := range cfg.LabelMapping {
			if value, ok := resp.Data.Result[i].Stream[actual]; ok {
				resp.Data.Result[i].Stream[canonical] = value
			}
		}
	}
	lines := flattenLokiLogLines(resp)
	sort.SliceStable(lines, func(i, j int) bool {
		left, _ := strconv.ParseInt(lines[i].UnixNano, 10, 64)
		right, _ := strconv.ParseInt(lines[j].UnixNano, 10, 64)
		if left == right {
			return loggingLineKey(lines[i]) < loggingLineKey(lines[j])
		}
		if direction == "forward" {
			return left < right
		}
		return left > right
	})
	truncated := false
	if len(lines) > limit {
		truncated = true
		lines = lines[:limit]
		warnings = append(warnings, "查询结果超过限制，已截断")
	}
	out := loggingQueryResponse{
		SchemaVersion: capability.SchemaVersion,
		QueryID:       loggingQueryID(query, start, end, time.Now()),
		Lines:         lines,
		Truncated:     truncated,
		Stats: loggingQueryStats{
			TotalLines: len(lines),
			DurationMs: time.Since(started).Milliseconds(),
		},
		Warnings: warnings,
	}
	if includeLogQL {
		out.ExecutedLogQL = query
	}
	return out, nil
}

var errLoggingLabelIncompatible = errors.New("当前 Loki 标签不兼容该查询维度")

func (h *AddonHandler) buildLoggingContextQuery(ctx context.Context, clientset *kubernetes.Clientset, cfg loggingAddonConfig, req loggingContextQueryRequest) (loggingQueryPlan, error) {
	if err := requireLoggingNamespace(ctx, req.Namespace); err != nil {
		return loggingQueryPlan{}, err
	}
	scope := strings.ToLower(strings.TrimSpace(req.Scope))
	namespace := strings.TrimSpace(req.Namespace)
	if namespace == "" {
		return loggingQueryPlan{}, fmt.Errorf("namespace 不能为空")
	}
	if !cfg.LabelCompatibility["namespace"] {
		return loggingQueryPlan{}, fmt.Errorf("%w：缺少 namespace 标签", errLoggingLabelIncompatible)
	}
	if scope == "" {
		scope = "pod"
	}
	if err := checkLoggingDataScope(ctx, cfg); err != nil {
		return loggingQueryPlan{}, err
	}
	selection, err := normalizeLoggingResourceSelection(req)
	if err != nil {
		return loggingQueryPlan{}, err
	}
	matchers := map[string]string{"namespace": namespace}
	if err := applyLoggingDataScope(matchers, cfg); err != nil {
		return loggingQueryPlan{}, err
	}
	warnings := []string{}
	switch scope {
	case "namespace":
		if _, err := clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{Limit: 1}); err != nil {
			return loggingQueryPlan{}, err
		}
	case "pod", "container":
		if !cfg.LabelCompatibility["pod"] {
			return loggingQueryPlan{}, fmt.Errorf("%w：缺少 pod 标签", errLoggingLabelIncompatible)
		}
		for _, podName := range selection.Pods {
			pod, err := clientset.CoreV1().Pods(namespace).Get(ctx, podName, metav1.GetOptions{})
			if err != nil && !k8serrors.IsNotFound(err) {
				return loggingQueryPlan{}, err
			}
			if k8serrors.IsNotFound(err) {
				pod = nil
				if _, nsErr := clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{Limit: 1}); nsErr != nil {
					return loggingQueryPlan{}, nsErr
				}
				warnings = append(warnings, fmt.Sprintf("Pod %s 已删除，按历史标签查询；仅能查看 Loki 保留的日志", podName))
			}
			for _, container := range selection.Containers {
				if pod != nil && !podHasContainer(pod, container) {
					return loggingQueryPlan{}, fmt.Errorf("Pod %s 中不存在容器 %s", podName, container)
				}
				if !cfg.LabelCompatibility["container"] {
					return loggingQueryPlan{}, fmt.Errorf("%w：缺少 container 标签", errLoggingLabelIncompatible)
				}
			}
		}
		setLoggingSelectionMatcher(matchers, "pod", selection.Pods)
		if len(selection.Containers) > 0 {
			setLoggingSelectionMatcher(matchers, "container", selection.Containers)
		}
	case "workload":
		if !cfg.LabelCompatibility["pod"] && !(cfg.LabelCompatibility["workload"] && cfg.LabelCompatibility["workload_kind"]) {
			return loggingQueryPlan{}, fmt.Errorf("%w：缺少 pod 或 workload 标签", errLoggingLabelIncompatible)
		}
		kind := normalizeLoggingWorkloadKind(req.WorkloadKind)
		if cfg.LabelCompatibility["workload"] && cfg.LabelCompatibility["workload_kind"] {
			for _, name := range selection.Workloads {
				if err := authorizeLoggingWorkload(ctx, clientset, namespace, kind, name); err != nil {
					return loggingQueryPlan{}, err
				}
			}
			setLoggingSelectionMatcher(matchers, "workload", selection.Workloads)
			matchers["workload_kind"] = kind
		} else {
			uniquePods := map[string]bool{}
			maxPods := normalizeLoggingQueryLimits(cfg.QueryLimits).MaxPods
			for _, name := range selection.Workloads {
				pods, err := podsForLoggingWorkload(ctx, clientset, namespace, kind, name)
				if err != nil {
					return loggingQueryPlan{}, err
				}
				if len(pods) == 0 {
					return loggingQueryPlan{}, fmt.Errorf("%w：工作负载 %s 没有现存副本", errLoggingLabelIncompatible, name)
				}
				for _, pod := range pods {
					uniquePods[pod] = true
				}
				if len(uniquePods) > maxPods {
					return loggingQueryPlan{}, fmt.Errorf("工作负载关联 Pod 数量 %d 超过 fallback 限制 %d，请缩小范围或选择具体 Pod", len(uniquePods), maxPods)
				}
			}
			pods := make([]string, 0, len(uniquePods))
			for pod := range uniquePods {
				pods = append(pods, pod)
			}
			sort.Strings(pods)
			matchers["pod~"] = loggingPodRegex(pods)
			warnings = append(warnings, "Loki 缺少工作负载标签，当前仅查询现存副本；更早的副本请按命名空间或历史 Pod 名称查询")
		}
	default:
		return loggingQueryPlan{}, fmt.Errorf("不支持的 scope: %s", req.Scope)
	}
	query, levelWarnings, err := buildLoggingRequestLogQL(matchers, cfg, req)
	if err == nil {
		query, err = appendLoggingFieldFilters(query, req.Filters, cfg)
	}
	if err != nil {
		return loggingQueryPlan{}, err
	}
	warnings = append(warnings, levelWarnings...)
	return loggingQueryPlan{LogQL: query, Warnings: warnings, UsedFallback: scope == "workload" && matchers["pod~"] != ""}, nil
}

func buildLoggingLogQL(matchers map[string]string, cfg loggingAddonConfig, level string, keyword string, keywordMode string, filters ...loggingFieldFilter) (string, []string, error) {
	return buildLoggingRequestLogQL(matchers, cfg, loggingContextQueryRequest{
		Level: level, Keyword: keyword, KeywordMode: strings.ToLower(strings.TrimSpace(keywordMode)), Filters: filters,
	})
}

func buildLoggingRequestLogQL(matchers map[string]string, cfg loggingAddonConfig, req loggingContextQueryRequest) (string, []string, error) {
	parts := make([]string, 0, len(matchers))
	for key, value := range matchers {
		if strings.HasSuffix(key, "~") {
			label := strings.TrimSuffix(key, "~")
			if mapped := cfg.LabelMapping[label]; mapped != "" && loggingSafeLabelName.MatchString(mapped) {
				label = mapped
			}
			parts = append(parts, fmt.Sprintf(`%s=~"%s"`, label, escapeLogQLString(value)))
			continue
		}
		if mapped := cfg.LabelMapping[key]; mapped != "" && loggingSafeLabelName.MatchString(mapped) {
			key = mapped
		}
		parts = append(parts, fmt.Sprintf(`%s="%s"`, key, escapeLogQLString(value)))
	}
	sort.Strings(parts)
	query := "{" + strings.Join(parts, ",") + "}"
	warnings := []string{}
	levelStages := ""
	level := strings.ToLower(strings.TrimSpace(req.Level))
	if level != "" && level != "all" {
		if !validLoggingLevel(level) {
			return "", nil, fmt.Errorf("不支持的日志级别: %s", level)
		}
		pattern := loggingLevelPattern(level)
		if cfg.LabelCompatibility["level"] {
			label := "level"
			if mapped := cfg.LabelMapping[label]; mapped != "" && loggingSafeLabelName.MatchString(mapped) {
				label = mapped
			}
			query = strings.TrimSuffix(query, "}") + fmt.Sprintf(`,%s=~"%s"}`, label, escapeLogQLString(pattern))
		} else {
			alias := loggingLevelExtractionAlias(matchers, cfg, req.Filters)
			extracted := alias + "_extracted"
			original, extractedOriginal := alias+"_original", extracted+"_original"
			// Loki may suffix a capture when a stream label has the same name.
			// Move aside both possible names before extraction, then restore the
			// original labels. label_format also works with older Loki 2.x versions.
			levelStages += fmt.Sprintf(` | label_format %s=%s,%s=%s`, original, alias, extractedOriginal, extracted)
			levelStages += fmt.Sprintf(` | regexp "%s" | %s=~"%s" or %s=~"%s"`,
				escapeLogQLString(loggingLineLevelPattern(alias)), alias, escapeLogQLString(pattern), extracted, escapeLogQLString(pattern))
			levelStages += fmt.Sprintf(` | label_format %s="",%s="" | label_format %s=%s,%s=%s`,
				alias, extracted, alias, original, extracted, extractedOriginal)
			warnings = append(warnings, "当前 Loki 未检测到 level 标签，级别过滤按日志头或明确的级别字段解析；无法识别级别的日志不会匹配")
		}
	}
	// Level parsing preserves log text, so every keyword mode can run first.
	// Avoid parsing a whole namespace when only a few lines match the keywords.
	query, err := appendLoggingFilters(query, req)
	if err != nil {
		return "", nil, err
	}
	return query + levelStages, warnings, nil
}

func flattenLokiLogLines(resp lokiQueryRangeAPIResponse) []loggingLogLine {
	lines := []loggingLogLine{}
	for _, stream := range resp.Data.Result {
		labelsMap := stream.Stream
		for _, value := range stream.Values {
			if len(value) < 2 {
				continue
			}
			ts := value[0]
			when := ts
			if ns, err := strconv.ParseInt(ts, 10, 64); err == nil {
				when = time.Unix(0, ns).UTC().Format(time.RFC3339Nano)
			}
			lineLabels := map[string]string{}
			for key, val := range labelsMap {
				if val == "" && loggingLevelExtractionNameRE.MatchString(key) {
					continue
				}
				lineLabels[key] = val
			}
			level := labelsMap["level"]
			if level == "" {
				level = detectLevelFromLine(value[1])
			} else if normalized := normalizeLoggingLevel(level); normalized != "" {
				level = normalized
			}
			lines = append(lines, loggingLogLine{
				Timestamp: when,
				UnixNano:  ts,
				Namespace: labelsMap["namespace"],
				Workload:  labelsMap["workload"],
				Pod:       labelsMap["pod"],
				Container: labelsMap["container"],
				Level:     level,
				Message:   value[1],
				Labels:    lineLabels,
			})
		}
	}
	return lines
}

func validateLoggingQueryWindow(c *gin.Context, limits loggingQueryLimits, startRaw string, endRaw string, limit int, direction string) (time.Time, time.Time, int, string, bool) {
	limits = normalizeLoggingQueryLimits(limits)
	start, err := parseLoggingAPITime(startRaw)
	if err != nil {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "start 必须是绝对 UTC 时间")
		return time.Time{}, time.Time{}, 0, "", false
	}
	end, err := parseLoggingAPITime(endRaw)
	if err != nil {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "end 必须是绝对 UTC 时间")
		return time.Time{}, time.Time{}, 0, "", false
	}
	if !end.After(start) {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "end 必须晚于 start")
		return time.Time{}, time.Time{}, 0, "", false
	}
	if end.Sub(start) > time.Duration(limits.MaxRangeSeconds)*time.Second {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingRangeTooLarge, fmt.Sprintf("查询时间范围不能超过 %d 秒", limits.MaxRangeSeconds))
		return time.Time{}, time.Time{}, 0, "", false
	}
	if limit <= 0 {
		limit = 500
	}
	if limit > limits.MaxLines || limit > loggingHardMaxLines {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingLimitTooLarge, fmt.Sprintf("查询行数不能超过 %d", minInt(limits.MaxLines, loggingHardMaxLines)))
		return time.Time{}, time.Time{}, 0, "", false
	}
	direction = strings.ToLower(strings.TrimSpace(direction))
	if direction == "" {
		direction = "backward"
	}
	if direction != "forward" && direction != "backward" {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "direction 仅支持 forward / backward")
		return time.Time{}, time.Time{}, 0, "", false
	}
	return start, end, limit, direction, true
}

func parseLoggingAPITime(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.Contains(raw, "now") {
		return time.Time{}, fmt.Errorf("empty or relative time")
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		t, err = time.Parse(time.RFC3339, raw)
	}
	if err != nil {
		return time.Time{}, err
	}
	return t.UTC(), nil
}

func normalizeLoggingEndpoint(endpoint loggingEndpointConfig) loggingEndpointConfig {
	endpoint.Type = strings.TrimSpace(endpoint.Type)
	if endpoint.Type == "" {
		endpoint.Type = loggingEndpointExternalURL
	}
	endpoint.URL = strings.TrimSpace(endpoint.URL)
	endpoint.Namespace = strings.TrimSpace(endpoint.Namespace)
	endpoint.ServiceName = strings.TrimSpace(endpoint.ServiceName)
	endpoint.PortName = strings.TrimSpace(endpoint.PortName)
	endpoint.Scheme = strings.ToLower(strings.TrimSpace(endpoint.Scheme))
	if endpoint.Scheme == "" {
		endpoint.Scheme = "http"
	}
	return endpoint
}

func normalizeLoggingTenant(tenant loggingTenantConfig) loggingTenantConfig {
	tenant.Mode = strings.TrimSpace(tenant.Mode)
	tenant.HeaderName = strings.TrimSpace(tenant.HeaderName)
	tenant.DefaultTenant = strings.TrimSpace(tenant.DefaultTenant)
	if tenant.HeaderName == "" && tenant.DefaultTenant != "" {
		tenant.HeaderName = "X-Scope-OrgID"
	}
	return tenant
}

func normalizeLoggingQueryLimits(limits loggingQueryLimits) loggingQueryLimits {
	if limits.MaxRangeSeconds <= 0 || limits.MaxRangeSeconds > 24*60*60 {
		limits.MaxRangeSeconds = loggingDefaultMaxRangeSeconds
	}
	if limits.MaxLines <= 0 || limits.MaxLines > loggingHardMaxLines {
		limits.MaxLines = loggingDefaultMaxLines
	}
	if limits.TimeoutSeconds <= 0 || limits.TimeoutSeconds > 60 {
		limits.TimeoutSeconds = loggingDefaultTimeoutSeconds
	}
	if limits.MaxPods <= 0 || limits.MaxPods > loggingWorkloadFallbackMaxPod {
		limits.MaxPods = loggingWorkloadFallbackMaxPod
	}
	return limits
}

func normalizeLoadedLoggingConfig(cfg loggingAddonConfig) loggingAddonConfig {
	defaults := defaultLoggingConfig()
	if cfg.Provider == "" {
		cfg.Provider = loggingProviderLoki
	}
	if cfg.Mode == "" {
		if cfg.Bound {
			cfg.Mode = loggingModeExternal
		} else {
			cfg.Mode = addonModeNotConfigured
		}
	}
	cfg.Endpoint = normalizeLoggingEndpoint(cfg.Endpoint)
	cfg.Tenant = normalizeLoggingTenant(cfg.Tenant)
	cfg.QueryLimits = normalizeLoggingQueryLimits(cfg.QueryLimits)
	if cfg.LabelCompatibility == nil {
		cfg.LabelCompatibility = map[string]bool{}
	}
	if cfg.QueryMode == "" {
		cfg.QueryMode = loggingQueryMode(cfg.LabelCompatibility)
	}
	if cfg.Collector.Status == "" {
		cfg.Collector = defaults.Collector
	}
	if cfg.Retention.Status == "" {
		cfg.Retention = defaults.Retention
	}
	if cfg.GrafanaDatasource.Status == "" {
		cfg.GrafanaDatasource = defaults.GrafanaDatasource
	}
	if cfg.Health.Status == "" {
		cfg.Health = defaults.Health
	}
	cfg.Capabilities = loggingCapabilitiesFromCompatibility(cfg.LabelCompatibility)
	if cfg.Mode == loggingModeManaged && cfg.Managed != nil && cfg.Managed.CollectEvents {
		cfg.Capabilities.SupportsEvents = true
	}
	return cfg
}

func validateLoggingEndpoint(endpoint loggingEndpointConfig) error {
	switch endpoint.Type {
	case loggingEndpointExternalURL:
		if endpoint.URL == "" {
			return fmt.Errorf("external_url 模式必须填写 URL")
		}
	case loggingEndpointClusterService:
		if endpoint.Namespace == "" || endpoint.ServiceName == "" || endpoint.ServicePort <= 0 {
			return fmt.Errorf("cluster_service 模式必须填写 namespace、serviceName 和 servicePort")
		}
		if endpoint.Scheme != "http" && endpoint.Scheme != "https" {
			return fmt.Errorf("cluster_service scheme 仅支持 http / https")
		}
	default:
		return fmt.Errorf("不支持的 endpoint.type: %s", endpoint.Type)
	}
	return nil
}

func normalizeLoggingExternalURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return nil, fmt.Errorf("Loki 外部 URL 格式不正确")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, fmt.Errorf("Loki 外部 URL 仅支持 http / https")
	}
	if parsed.User != nil {
		return nil, fmt.Errorf("Loki 外部 URL 不允许携带用户名、密码或 token")
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return nil, fmt.Errorf("Loki 外部 URL 不允许使用 localhost")
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
			return nil, fmt.Errorf("Loki 外部 URL 不允许使用本机、链路本地或未指定地址")
		}
		if ip4 := ip.To4(); ip4 != nil && ip4[0] == 169 && ip4[1] == 254 {
			return nil, fmt.Errorf("Loki 外部 URL 不允许访问云元数据地址")
		}
	}
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed, nil
}

func validateLoggingAPIPath(path string) error {
	allowed := map[string]bool{
		"/ready":                   true,
		"/loki/api/v1/labels":      true,
		"/loki/api/v1/query":       true,
		"/loki/api/v1/query_range": true,
	}
	if allowed[path] {
		return nil
	}
	if strings.HasPrefix(path, "/loki/api/v1/label/") && strings.HasSuffix(path, "/values") {
		return nil
	}
	return fmt.Errorf("不允许代理到 Loki 路径 %s", path)
}

func loggingLabelCompatibility(labels []string) map[string]bool {
	set := map[string]bool{}
	for _, label := range labels {
		set[label] = true
	}
	return map[string]bool{
		"cluster":       set["cluster"],
		"namespace":     set["namespace"],
		"pod":           set["pod"],
		"container":     set["container"],
		"workload":      set["workload"],
		"workload_kind": set["workload_kind"],
		"level":         set["level"],
	}
}

func loggingCapabilitiesFromCompatibility(compat map[string]bool) loggingCapabilities {
	return loggingCapabilities{
		HasNamespaceLabel:    compat["namespace"],
		HasPodLabel:          compat["pod"],
		HasContainerLabel:    compat["container"],
		HasWorkloadLabel:     compat["workload"],
		HasWorkloadKindLabel: compat["workload_kind"],
		HasLevelLabel:        compat["level"],
		SupportsTail:         compat["namespace"] && compat["pod"],
		SupportsEvents:       false,
		SupportsRawLogQL:     false,
		WorkloadFallback:     !(compat["workload"] && compat["workload_kind"]) && compat["namespace"] && compat["pod"],
	}
}

func loggingQueryMode(compat map[string]bool) string {
	if len(compat) == 0 {
		return "unknown"
	}
	if compat["workload"] && compat["workload_kind"] {
		return "workload_label"
	}
	if compat["namespace"] && compat["pod"] {
		return "pod_fallback"
	}
	return "limited"
}

func loggingCompatibilityWarnings(compat map[string]bool) []string {
	warnings := []string{}
	if !compat["namespace"] {
		warnings = append(warnings, "未检测到 namespace 标签，普通用户查询将不可用")
	}
	if !compat["pod"] {
		warnings = append(warnings, "未检测到 pod 标签，Pod / Workload 上下文查询将受限")
	}
	if !compat["workload"] || !compat["workload_kind"] {
		warnings = append(warnings, "未检测到 workload/workload_kind 标签，Workload 查询将使用 selector -> pods fallback")
	}
	if !compat["level"] {
		warnings = append(warnings, "未检测到 level 标签，级别过滤将使用日志内容匹配或隐藏")
	}
	return warnings
}

func loggingAddonStatus(cfg loggingAddonConfig) string {
	if !cfg.Bound {
		if cfg.Mode == addonModeDisabled {
			return addonStatusDisabled
		}
		return addonStatusNotConfigured
	}
	switch cfg.Health.Status {
	case "ready":
		return addonStatusReady
	case "unreachable", "degraded", "error":
		return addonStatusDegraded
	default:
		return addonStatusExternalBound
	}
}

func (h *AddonHandler) loggingStatusFromConfig(cfg loggingAddonConfig, diagnostics []loggingDiagnostic) loggingStatusResponse {
	cfg = normalizeLoadedLoggingConfig(cfg)
	status := loggingAddonStatus(cfg)
	message := "聚合日志未启用"
	if cfg.Bound {
		message = firstNonEmpty(cfg.Health.Message, "Loki 已绑定")
	}
	return loggingStatusResponse{
		SchemaVersion: capability.SchemaVersion,
		Key:           addonKeyLogging,
		DisplayName:   addonNameLogging,
		Bound:         cfg.Bound,
		Status:        status,
		Mode:          cfg.Mode,
		Config:        cfg,
		Health:        cfg.Health,
		Capabilities:  cfg.Capabilities,
		Diagnostics:   diagnostics,
		Message:       message,
		UpdatedAt:     firstNonEmpty(cfg.UpdatedAt, cfg.Health.LastCheckedAt, time.Now().Format(time.RFC3339)),
	}
}

func loggingDiagnosticsFromConfig(cfg loggingAddonConfig, labels []string, err error) []loggingDiagnostic {
	checks := []loggingDiagnostic{}
	if !cfg.Bound {
		return []loggingDiagnostic{{Key: "configured", Name: "Loki 配置", Status: "warning", Message: "当前集群未配置 Loki"}}
	}
	if err != nil {
		checks = append(checks, loggingDiagnostic{Key: "loki_readiness", Name: "Loki Readiness", Status: "error", Message: err.Error()})
		return checks
	}
	readyStatus := "warning"
	if cfg.Health.Ready {
		readyStatus = "success"
	}
	checks = append(checks, loggingDiagnostic{Key: "loki_readiness", Name: "Loki Readiness", Status: readyStatus, Message: cfg.Health.Message})
	if labels != nil {
		checks = append(checks, loggingDiagnostic{Key: "labels_api", Name: "Labels API", Status: "success", Message: fmt.Sprintf("检测到 %d 个 label", len(labels))})
	}
	for _, warning := range loggingCompatibilityWarnings(cfg.LabelCompatibility) {
		checks = append(checks, loggingDiagnostic{Key: "label_compatibility", Name: "标签兼容性", Status: "warning", Message: warning})
	}
	if cfg.Mode == loggingModeManaged {
		collectorStatus := "success"
		if cfg.Collector.Status != "ready" {
			collectorStatus = "warning"
		}
		retentionStatus := "success"
		if cfg.Retention.Status != "enabled" {
			retentionStatus = "warning"
		}
		checks = append(checks, loggingDiagnostic{Key: "collector", Name: "采集器", Status: collectorStatus, Message: firstNonEmpty(cfg.Collector.Message, "Alloy DaemonSet 由 OpsHub 管理")})
		checks = append(checks, loggingDiagnostic{Key: "retention", Name: "保留策略", Status: retentionStatus, Message: firstNonEmpty(cfg.Retention.Message, "Compactor retention 由 OpsHub 管理")})
		if cfg.Managed != nil && cfg.Managed.LastWriteProbeAt != "" {
			probeStatus := "success"
			if cfg.Managed.LastWriteProbeStatus != "success" {
				probeStatus = "warning"
			}
			checks = append(checks, loggingDiagnostic{Key: "write_probe", Name: "写入探测", Status: probeStatus, Message: fmt.Sprintf("%s，最近探测 %s", firstNonEmpty(cfg.Managed.LastWriteProbeStatus, "unknown"), cfg.Managed.LastWriteProbeAt)})
		}
		return checks
	}
	checks = append(checks, loggingDiagnostic{Key: "collector", Name: "采集器", Status: "success", Message: "external 模式下由外部系统管理，OpsHub 跳过采集器健康判断"})
	checks = append(checks, loggingDiagnostic{Key: "retention", Name: "保留策略", Status: "warning", Message: "external 模式下 retention 由外部 Loki 管理"})
	return checks
}

func (h *AddonHandler) loggingAccessUserID(cfg loggingAddonConfig, currentUserID uint) uint {
	if cfg.Endpoint.Type == loggingEndpointClusterService && cfg.BoundBy > 0 {
		return cfg.BoundBy
	}
	return currentUserID
}

func authorizeLoggingWorkload(ctx context.Context, clientset *kubernetes.Clientset, namespace string, kind string, name string) error {
	_, err := workloadSelector(ctx, clientset, namespace, kind, name)
	return err
}

func podsForLoggingWorkload(ctx context.Context, clientset *kubernetes.Clientset, namespace string, kind string, name string) ([]string, error) {
	selector, err := workloadSelector(ctx, clientset, namespace, kind, name)
	if err != nil {
		return nil, err
	}
	pods, err := clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector.String()})
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(pods.Items))
	for _, pod := range pods.Items {
		names = append(names, pod.Name)
	}
	sort.Strings(names)
	return names, nil
}

func workloadSelector(ctx context.Context, clientset *kubernetes.Clientset, namespace string, kind string, name string) (labels.Selector, error) {
	switch normalizeLoggingWorkloadKind(kind) {
	case "Deployment":
		obj, err := clientset.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return nil, err
		}
		return metav1.LabelSelectorAsSelector(obj.Spec.Selector)
	case "StatefulSet":
		obj, err := clientset.AppsV1().StatefulSets(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return nil, err
		}
		return metav1.LabelSelectorAsSelector(obj.Spec.Selector)
	case "DaemonSet":
		obj, err := clientset.AppsV1().DaemonSets(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return nil, err
		}
		return metav1.LabelSelectorAsSelector(obj.Spec.Selector)
	case "Job":
		obj, err := clientset.BatchV1().Jobs(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return nil, err
		}
		if obj.Spec.Selector != nil {
			return metav1.LabelSelectorAsSelector(obj.Spec.Selector)
		}
		return labels.SelectorFromSet(labels.Set{"job-name": name}), nil
	case "CronJob":
		return nil, fmt.Errorf("CronJob 聚合日志将在 Events 时间线阶段补充，请先选择具体 Job 或 Pod")
	default:
		return nil, fmt.Errorf("不支持的工作负载类型: %s", kind)
	}
}

func normalizeLoggingWorkloadKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "deployment", "deployments":
		return "Deployment"
	case "statefulset", "statefulsets":
		return "StatefulSet"
	case "daemonset", "daemonsets":
		return "DaemonSet"
	case "job", "jobs":
		return "Job"
	case "cronjob", "cronjobs":
		return "CronJob"
	default:
		return strings.TrimSpace(kind)
	}
}

func loggingPodRegex(pods []string) string {
	parts := make([]string, 0, len(pods))
	for _, pod := range pods {
		parts = append(parts, regexp.QuoteMeta(pod))
	}
	return "^(?:" + strings.Join(parts, "|") + ")$"
}

func validLoggingLevel(level string) bool {
	switch level {
	case "error", "warn", "info", "debug":
		return true
	default:
		return false
	}
}

func escapeLogQLString(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, `"`, `\"`)
	value = strings.ReplaceAll(value, "\n", `\n`)
	return value
}

func loggingQueryID(query string, start time.Time, end time.Time, now time.Time) string {
	sum := sha256.Sum256([]byte(query + "|" + start.Format(time.RFC3339Nano) + "|" + end.Format(time.RFC3339Nano) + "|" + now.Format(time.RFC3339Nano)))
	return hex.EncodeToString(sum[:])[:16]
}

func writeLoggingError(c *gin.Context, status int, errorCode string, message string) {
	c.JSON(status, gin.H{"code": status, "errorCode": errorCode, "message": message})
}

func writeLoggingHistoryPersistError(c *gin.Context) {
	writeLoggingError(
		c,
		http.StatusServiceUnavailable,
		errorCodeLoggingHistoryPersist,
		"查询历史暂时无法持久保存，已拒绝返回未记录的结果，请稍后重试",
	)
}

func writeLoggingClientError(c *gin.Context, err error) {
	if err == nil {
		return
	}
	var failure *loggingConnectionError
	if errors.As(err, &failure) {
		writeLoggingError(c, failure.status, failure.code, failure.message)
		return
	}
	status := http.StatusBadGateway
	errorCode := errorCodeLoggingLokiUnavailable
	if errors.Is(err, context.DeadlineExceeded) || strings.Contains(strings.ToLower(err.Error()), "timeout") || strings.Contains(strings.ToLower(err.Error()), "deadline") {
		status = http.StatusGatewayTimeout
		errorCode = errorCodeLoggingLokiTimeout
	}
	c.JSON(status, gin.H{"code": status, "errorCode": errorCode, "message": err.Error()})
}

func stringPtrOrNil(value string) *string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	return &value
}
