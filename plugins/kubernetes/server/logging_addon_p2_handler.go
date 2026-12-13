package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	k8smodel "github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

const (
	loggingGrafanaDatasourceUIDPrefix = "opshub-loki-"
	loggingSavedQueryAction           = "saved_query"
	loggingTimelineDefaultLimit       = 300
	loggingTimelineMaxEvents          = 80

	errorCodeLoggingGrafanaNotBound = "LOGGING_GRAFANA_NOT_BOUND"
	errorCodeLoggingSavedNotFound   = "LOGGING_SAVED_QUERY_NOT_FOUND"
)

type loggingGrafanaDatasourceSyncRequest struct {
	APIToken   string                  `json:"apiToken"`
	LokiURL    string                  `json:"lokiUrl"`
	Datasource grafanaDatasourceConfig `json:"datasource"`
}

type loggingGrafanaDatasourceSyncResponse struct {
	Supported  bool                    `json:"supported"`
	Datasource grafanaDatasourceConfig `json:"datasource"`
	Status     string                  `json:"status"`
	Message    string                  `json:"message,omitempty"`
	UpdatedAt  string                  `json:"updatedAt,omitempty"`
}

type loggingGrafanaExploreRequest struct {
	loggingContextQueryRequest
}

type loggingGrafanaExploreResponse struct {
	Supported   bool   `json:"supported"`
	URL         string `json:"url,omitempty"`
	OpenMode    string `json:"openMode,omitempty"`
	Datasource  string `json:"datasource,omitempty"`
	ErrorCode   string `json:"errorCode,omitempty"`
	Message     string `json:"message,omitempty"`
	GeneratedAt string `json:"generatedAt,omitempty"`
}

type loggingTimelineItem struct {
	Type         string            `json:"type"`
	Timestamp    string            `json:"timestamp"`
	UnixNano     string            `json:"unixNano,omitempty"`
	Severity     string            `json:"severity,omitempty"`
	Reason       string            `json:"reason,omitempty"`
	Message      string            `json:"message"`
	Namespace    string            `json:"namespace,omitempty"`
	WorkloadKind string            `json:"workloadKind,omitempty"`
	WorkloadName string            `json:"workloadName,omitempty"`
	Pod          string            `json:"pod,omitempty"`
	Container    string            `json:"container,omitempty"`
	Source       string            `json:"source,omitempty"`
	Count        int32             `json:"count,omitempty"`
	Labels       map[string]string `json:"labels,omitempty"`
	InvolvedKind string            `json:"involvedKind,omitempty"`
	InvolvedName string            `json:"involvedName,omitempty"`
}

type loggingTimelineResponse struct {
	Items     []loggingTimelineItem `json:"items"`
	Logs      int                   `json:"logs"`
	Events    int                   `json:"events"`
	Truncated bool                  `json:"truncated"`
	Warnings  []string              `json:"warnings,omitempty"`
	Stats     loggingQueryStats     `json:"stats"`
}

type loggingSavedQueryRequest struct {
	Name          string                      `json:"name"`
	RelativeRange string                      `json:"relativeRange"`
	QueryID       string                      `json:"queryId"`
	Context       *loggingContextQueryRequest `json:"context"`
}

type loggingSavedQueryItem struct {
	QueryID       string                     `json:"queryId"`
	Name          string                     `json:"name"`
	RelativeRange string                     `json:"relativeRange"`
	Scope         string                     `json:"scope"`
	Namespace     string                     `json:"namespace"`
	WorkloadKind  string                     `json:"workloadKind,omitempty"`
	WorkloadName  string                     `json:"workloadName,omitempty"`
	Pod           string                     `json:"pod,omitempty"`
	Container     string                     `json:"container,omitempty"`
	Context       loggingContextQueryRequest `json:"context"`
	CreatedAt     string                     `json:"createdAt"`
	UpdatedAt     string                     `json:"updatedAt"`
}

type loggingSavedQueryRecordPayload struct {
	Name          string                     `json:"name"`
	RelativeRange string                     `json:"relativeRange"`
	Context       loggingContextQueryRequest `json:"context"`
}

func (h *AddonHandler) SyncLoggingGrafanaDatasource(c *gin.Context) {
	if rejectP0ManagedAddonMutation(c) {
		return
	}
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
	var req loggingGrafanaDatasourceSyncRequest
	if err := c.ShouldBindJSON(&req); err != nil && err.Error() != "EOF" {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "请求参数错误: "+err.Error())
		return
	}
	token := strings.TrimSpace(req.APIToken)
	if token == "" {
		writeLoggingError(c, http.StatusUnprocessableEntity, errorCodeGrafanaTokenRequired, "同步 Loki datasource 需要一次性 Grafana API Token，Token 不会保存")
		return
	}
	loggingCfg, _, err := h.loadLoggingAddonConfig(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取 Loki 配置失败: " + err.Error()})
		return
	}
	if !loggingCfg.Bound {
		writeLoggingError(c, http.StatusConflict, errorCodeLoggingNotConfigured, "聚合日志未启用")
		return
	}
	grafanaCfg, _, err := h.loadGrafanaAddonConfig(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取 Grafana 配置失败: " + err.Error()})
		return
	}
	if !grafanaCfg.Bound {
		writeLoggingError(c, http.StatusConflict, errorCodeLoggingGrafanaNotBound, "当前集群尚未绑定 Grafana")
		return
	}
	if err := validateGrafanaConfigForSave(grafanaCfg); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "errorCode": grafanaConfigErrorCode(err), "message": err.Error()})
		return
	}

	datasource := normalizeLoggingGrafanaDatasource(clusterID, req.Datasource)
	datasource.URL = firstNonEmpty(strings.TrimSpace(req.LokiURL), datasource.URL, loggingGrafanaDatasourceURL(loggingCfg))
	if datasource.URL == "" {
		writeLoggingError(c, http.StatusUnprocessableEntity, errorCodeLoggingInvalid, "无法推断 Grafana 可访问的 Loki URL，请显式填写 lokiUrl")
		return
	}
	state, err := h.ensureGrafanaLokiDatasource(c.Request.Context(), clusterID, userID, grafanaCfg, token, datasource)
	if err != nil {
		c.JSON(grafanaAPIErrorStatus(err), gin.H{"code": grafanaAPIErrorStatus(err), "errorCode": errorCodeGrafanaAPIUnavailable, "message": err.Error()})
		return
	}
	healthMessage := ""
	if healthErr := h.testGrafanaDatasourceHealth(c.Request.Context(), clusterID, userID, grafanaCfg, token, state.UID); healthErr != nil {
		state.Status = "warning"
		healthMessage = healthErr.Error()
	} else if state.Status == "" || state.Status == "reused" {
		state.Status = firstNonEmpty(state.Status, "ready")
	}
	loggingCfg.GrafanaDatasource = loggingComponentStatus{Mode: "grafana", Status: firstNonEmpty(state.Status, "ready"), Message: firstNonEmpty(healthMessage, "Grafana Loki datasource 已同步")}
	now := time.Now().UTC().Format(time.RFC3339)
	loggingCfg.UpdatedBy = userID
	loggingCfg.UpdatedAt = now
	if err := h.persistLoggingAddonConfig(c.Request.Context(), clusterID, userID, loggingCfg); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "保存日志套件 Grafana 状态失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": loggingGrafanaDatasourceSyncResponse{
		Supported:  true,
		Datasource: state,
		Status:     state.Status,
		Message:    loggingCfg.GrafanaDatasource.Message,
		UpdatedAt:  now,
	}})
}

func (h *AddonHandler) GetLoggingGrafanaExploreLink(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	_, ok = GetCurrentUserID(c)
	if !ok {
		return
	}
	var req loggingGrafanaExploreRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "请求参数错误: "+err.Error())
		return
	}
	if err := requireLoggingNamespace(c.Request.Context(), req.Namespace); err != nil {
		writeLoggingQueryPlanError(c, err)
		return
	}
	if scope, ok := loggingScope(c.Request.Context()); !ok || !scope.AllNamespaces {
		c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": loggingGrafanaExploreResponse{Supported: false, ErrorCode: errorCodeLoggingPermissionDenied, Message: "命名空间授权仅支持在平台内查询日志"}})
		return
	}
	loggingCfg, _, err := h.loadLoggingAddonConfig(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取 Loki 配置失败: " + err.Error()})
		return
	}
	if !loggingCfg.Bound {
		c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": loggingGrafanaExploreResponse{Supported: false, ErrorCode: errorCodeLoggingNotConfigured, Message: "聚合日志未启用"}})
		return
	}
	grafanaCfg, _, err := h.loadGrafanaAddonConfig(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取 Grafana 配置失败: " + err.Error()})
		return
	}
	if !grafanaCfg.Bound {
		c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": loggingGrafanaExploreResponse{Supported: false, ErrorCode: errorCodeLoggingGrafanaNotBound, Message: "当前集群尚未绑定 Grafana"}})
		return
	}
	start, end, _, _, ok := validateLoggingQueryWindow(c, loggingCfg.QueryLimits, req.Start, req.End, 1, "backward")
	if !ok {
		return
	}
	clientset, err := loggingActorClient(c.Request.Context())
	if err != nil {
		writeLoggingError(c, http.StatusForbidden, errorCodeLoggingPermissionDenied, "获取用户集群访问凭据失败: "+err.Error())
		return
	}
	plan, err := h.buildLoggingContextQuery(c.Request.Context(), clientset, loggingCfg, req.loggingContextQueryRequest)
	if err != nil {
		writeLoggingQueryPlanError(c, err)
		return
	}
	datasource := loggingGrafanaDatasourceUID(clusterID, loggingCfg)
	link, err := loggingGrafanaExploreURL(clusterID, grafanaCfg, datasource, plan.LogQL, start, end)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": loggingGrafanaExploreResponse{Supported: false, ErrorCode: errorCodeGrafanaProxyNotEnabled, Message: err.Error()}})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": loggingGrafanaExploreResponse{
		Supported:   true,
		URL:         link,
		OpenMode:    grafanaCfg.OpenMode,
		Datasource:  datasource,
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
	}})
}

func (h *AddonHandler) QueryLoggingTimeline(c *gin.Context) {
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
	if limit <= 0 || limit > loggingTimelineDefaultLimit {
		limit = loggingTimelineDefaultLimit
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
	logResp, err := h.executeLoggingRangeQuery(c.Request.Context(), clusterID, h.loggingAccessUserID(cfg, userID), cfg, plan.LogQL, start, end, limit, direction, false, plan.Warnings)
	if err != nil {
		writeLoggingClientError(c, err)
		return
	}
	events := h.loggingTimelineEvents(c.Request.Context(), clientset, req, start, end)
	items := mergeLoggingTimeline(logResp.Lines, events, req, direction)
	if err := h.recordLoggingQuery(c.Request.Context(), c, clusterID, loggingAuditPayload{
		QueryID:      loggingQueryID(plan.LogQL, start, end, time.Now()),
		Action:       "timeline",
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
		Warnings:     logResp.Warnings,
		ResultLines:  len(logResp.Lines),
		Truncated:    logResp.Truncated,
		DurationMs:   logResp.Stats.DurationMs,
		Status:       "success",
	}); err != nil {
		writeLoggingHistoryPersistError(c)
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": loggingTimelineResponse{
		Items:     items,
		Logs:      len(logResp.Lines),
		Events:    len(events),
		Truncated: logResp.Truncated,
		Warnings:  logResp.Warnings,
		Stats:     logResp.Stats,
	}})
}

func (h *AddonHandler) SaveLoggingQuery(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	var req loggingSavedQueryRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "请求参数错误: "+err.Error())
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "保存查询名称不能为空")
		return
	}
	if utf8.RuneCountInString(name) > 40 {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "保存查询名称不能超过 40 个字符")
		return
	}
	relativeRange, err := normalizeLoggingSavedRelativeRange(req.RelativeRange)
	if err != nil {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, err.Error())
		return
	}
	ctxReq, queryHash, err := h.resolveLoggingSavedQueryContext(c.Request.Context(), clusterID, userID, req)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			writeLoggingError(c, http.StatusNotFound, errorCodeLoggingSavedNotFound, "查询记录不存在")
			return
		}
		writeLoggingQueryPlanError(c, err)
		return
	}
	if _, err := normalizeLoggingResourceSelection(ctxReq); err != nil {
		writeLoggingQueryPlanError(c, err)
		return
	}
	if relativeRange == "custom" {
		start, startErr := parseLoggingAPITime(ctxReq.Start)
		end, endErr := parseLoggingAPITime(ctxReq.End)
		if startErr != nil || endErr != nil || !end.After(start) {
			writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "自定义时间范围必须提供有效的 start 和 end，且 end 晚于 start")
			return
		}
		ctxReq.Start, ctxReq.End = start.Format(time.RFC3339Nano), end.Format(time.RFC3339Nano)
	}
	cfg, _, err := h.loadLoggingAddonConfig(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取 Loki 配置失败: " + err.Error()})
		return
	}
	validationStart, validationEnd := ctxReq.Start, ctxReq.End
	if relativeRange != "custom" {
		// Validate the replay range rather than the historical absolute window
		// attached to the source query. Relative favorites execute relative to now.
		duration, _ := time.ParseDuration(relativeRange)
		end := time.Now().UTC()
		validationStart, validationEnd = end.Add(-duration).Format(time.RFC3339Nano), end.Format(time.RFC3339Nano)
	}
	_, _, limit, direction, valid := validateLoggingQueryWindow(c, cfg.QueryLimits, validationStart, validationEnd, ctxReq.Limit, ctxReq.Direction)
	if !valid {
		return
	}
	ctxReq.Limit, ctxReq.Direction = limit, direction
	token, err := randomKubernetesSessionID()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "生成保存查询 ID 失败: " + err.Error()})
		return
	}
	payload := loggingSavedQueryRecordPayload{Name: name, RelativeRange: relativeRange, Context: ctxReq}
	record := k8smodel.LoggingQueryRecord{
		QueryID:      "lsq_" + token,
		ClusterID:    uint64(clusterID),
		AddonKey:     addonKeyLogging,
		Action:       loggingSavedQueryAction,
		Scope:        ctxReq.Scope,
		Namespace:    ctxReq.Namespace,
		WorkloadKind: ctxReq.WorkloadKind,
		WorkloadName: ctxReq.WorkloadName,
		Pod:          ctxReq.Pod,
		Container:    ctxReq.Container,
		StartAt:      parseLoggingTimePtr(ctxReq.Start),
		EndAt:        parseLoggingTimePtr(ctxReq.End),
		Limit:        ctxReq.Limit,
		Direction:    ctxReq.Direction,
		RawLogQL:     false,
		QueryHash:    queryHash,
		RequestJSON:  mustJSON(payload),
		WarningsJSON: "[]",
		Status:       "saved",
		OperatorID:   uint64(userID),
		OperatorName: currentKubernetesUsername(c),
		ClientIP:     c.ClientIP(),
	}
	if err := h.db.WithContext(c.Request.Context()).Create(&record).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "保存常用查询失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": loggingSavedQueryFromRecord(record)})
}

func (h *AddonHandler) ListLoggingSavedQueries(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	var records []k8smodel.LoggingQueryRecord
	if err := h.db.WithContext(c.Request.Context()).Scopes(loggingRecordScope(c.Request.Context())).
		Where("cluster_id = ? AND operator_id = ? AND action = ?", clusterID, userID, loggingSavedQueryAction).
		Order("updated_at DESC").
		Limit(100).
		Find(&records).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取保存查询失败: " + err.Error()})
		return
	}
	items := make([]loggingSavedQueryItem, 0, len(records))
	for _, record := range records {
		items = append(items, loggingSavedQueryFromRecord(record))
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": gin.H{"items": items}})
}

func (h *AddonHandler) DeleteLoggingSavedQuery(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	queryID := strings.TrimSpace(c.Param("queryId"))
	if queryID == "" {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "queryId 不能为空")
		return
	}
	result := h.db.WithContext(c.Request.Context()).Scopes(loggingRecordScope(c.Request.Context())).
		Where("cluster_id = ? AND operator_id = ? AND query_id = ? AND action = ?", clusterID, userID, queryID, loggingSavedQueryAction).
		Delete(&k8smodel.LoggingQueryRecord{})
	if result.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "删除保存查询失败: " + result.Error.Error()})
		return
	}
	if result.RowsAffected == 0 {
		writeLoggingError(c, http.StatusNotFound, errorCodeLoggingSavedNotFound, "保存查询不存在")
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": gin.H{"queryId": queryID}})
}

func normalizeLoggingGrafanaDatasource(clusterID uint, in grafanaDatasourceConfig) grafanaDatasourceConfig {
	in.UID = strings.TrimSpace(in.UID)
	if in.UID == "" {
		in.UID = fmt.Sprintf("%s%d", loggingGrafanaDatasourceUIDPrefix, clusterID)
	}
	in.Name = firstNonEmpty(strings.TrimSpace(in.Name), fmt.Sprintf("OpsHub Loki %d", clusterID))
	in.Type = "loki"
	in.URL = strings.TrimSpace(in.URL)
	return in
}

func loggingGrafanaDatasourceUID(clusterID uint, cfg loggingAddonConfig) string {
	return fmt.Sprintf("%s%d", loggingGrafanaDatasourceUIDPrefix, clusterID)
}

func loggingGrafanaDatasourceURL(cfg loggingAddonConfig) string {
	if cfg.Mode == loggingModeManaged && cfg.Managed != nil {
		namespace := firstNonEmpty(cfg.Managed.Namespace, managedLoggingNamespaceDefault)
		return fmt.Sprintf("http://%s.%s.svc:%d", managedLoggingLokiName, namespace, 3100)
	}
	return firstNonEmpty(cfg.Endpoint.LogicalURL, cfg.Endpoint.URL)
}

func (h *AddonHandler) ensureGrafanaLokiDatasource(ctx context.Context, clusterID, userID uint, cfg grafanaAddonConfig, token string, datasource grafanaDatasourceConfig) (grafanaDatasourceConfig, error) {
	datasource = normalizeLoggingGrafanaDatasource(clusterID, datasource)
	var existing map[string]any
	err := h.grafanaAPIJSON(ctx, clusterID, userID, cfg, token, http.MethodGet, "/api/datasources/uid/"+url.PathEscape(datasource.UID), nil, &existing)
	if err == nil {
		if existingType, _ := existing["type"].(string); existingType != "" && existingType != "loki" {
			return datasource, fmt.Errorf("Grafana 中 UID %s 已存在但类型是 %s，不会覆盖为 Loki", datasource.UID, existingType)
		}
		datasource.Status = "reused"
		if name, ok := existing["name"].(string); ok && strings.TrimSpace(name) != "" {
			datasource.Name = name
		}
		if uid, ok := existing["uid"].(string); ok && strings.TrimSpace(uid) != "" {
			datasource.UID = uid
		}
		return datasource, nil
	}
	var apiErr *grafanaAPIHTTPError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusNotFound {
		return datasource, err
	}
	payload := map[string]any{
		"name":      datasource.Name,
		"uid":       datasource.UID,
		"type":      "loki",
		"access":    "proxy",
		"url":       datasource.URL,
		"isDefault": false,
		"jsonData": map[string]any{
			"maxLines": 1000,
		},
	}
	var created map[string]any
	if err := h.grafanaAPIJSON(ctx, clusterID, userID, cfg, token, http.MethodPost, "/api/datasources", payload, &created); err != nil {
		return datasource, err
	}
	datasource.Status = "created"
	return datasource, nil
}

func (h *AddonHandler) testGrafanaDatasourceHealth(ctx context.Context, clusterID, userID uint, cfg grafanaAddonConfig, token string, uid string) error {
	var out map[string]any
	err := h.grafanaAPIJSON(ctx, clusterID, userID, cfg, token, http.MethodGet, "/api/datasources/uid/"+url.PathEscape(uid)+"/health", nil, &out)
	if err == nil {
		return nil
	}
	var apiErr *grafanaAPIHTTPError
	if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound {
		return fmt.Errorf("Grafana 当前版本未提供 datasource health 或 UID 不存在")
	}
	return err
}

func loggingGrafanaExploreURL(clusterID uint, cfg grafanaAddonConfig, datasourceUID string, logQL string, start time.Time, end time.Time) (string, error) {
	baseURL := strings.TrimRight(cfg.ExternalURL, "/")
	if cfg.OpenMode == grafanaOpenModeBackendProxy {
		baseURL = fmt.Sprintf("/api/v1/plugins/kubernetes/clusters/%d/addons/grafana/proxy", clusterID)
	}
	if baseURL == "" {
		return "", fmt.Errorf("当前 Grafana 绑定不支持 Explore 外链")
	}
	paneID := "opshub"
	panes := map[string]any{
		paneID: map[string]any{
			"datasource": datasourceUID,
			"queries": []map[string]any{
				{
					"refId":     "A",
					"expr":      logQL,
					"queryType": "range",
				},
			},
			"range": map[string]string{
				"from": start.Format(time.RFC3339),
				"to":   end.Format(time.RFC3339),
			},
		},
	}
	rawPanes, _ := json.Marshal(panes)
	query := url.Values{}
	query.Set("schemaVersion", "1")
	query.Set("orgId", "1")
	query.Set("panes", string(rawPanes))
	return baseURL + "/explore?" + query.Encode(), nil
}

func (h *AddonHandler) loggingTimelineEvents(ctx context.Context, clientset *kubernetes.Clientset, req loggingContextQueryRequest, start time.Time, end time.Time) []EventInfo {
	namespace := strings.TrimSpace(req.Namespace)
	scope := strings.ToLower(strings.TrimSpace(req.Scope))
	if namespace == "" {
		return []EventInfo{}
	}
	events := []EventInfo{}
	selection, err := normalizeLoggingResourceSelection(req)
	if err != nil {
		return events
	}
	switch scope {
	case "pod", "container":
		for _, pod := range selection.Pods {
			events = append(events, h.listObjectEvents(ctx, clientset, namespace, "Pod", pod)...)
		}
	case "workload":
		kind := normalizeLoggingWorkloadKind(req.WorkloadKind)
		seenPods := map[string]bool{}
		for _, name := range selection.Workloads {
			events = append(events, h.listObjectEvents(ctx, clientset, namespace, kind, name)...)
			if pods, err := podsForLoggingWorkload(ctx, clientset, namespace, kind, name); err == nil {
				for _, pod := range pods {
					if len(seenPods) >= 10 {
						break
					}
					if seenPods[pod] {
						continue
					}
					seenPods[pod] = true
					events = append(events, h.listObjectEvents(ctx, clientset, namespace, "Pod", pod)...)
				}
			}
		}
	case "namespace", "":
		events = append(events, listNamespaceTimelineEvents(ctx, clientset, namespace)...)
	}
	return filterTimelineEvents(events, start, end)
}

func listNamespaceTimelineEvents(ctx context.Context, clientset *kubernetes.Clientset, namespace string) []EventInfo {
	items, err := clientset.CoreV1().Events(namespace).List(ctx, metav1.ListOptions{Limit: loggingTimelineMaxEvents})
	if err != nil {
		return []EventInfo{}
	}
	sort.Slice(items.Items, func(i, j int) bool {
		return eventTime(items.Items[i]).After(eventTime(items.Items[j]))
	})
	out := make([]EventInfo, 0, len(items.Items))
	for _, event := range items.Items {
		out = append(out, eventInfoFromCoreEvent(event))
	}
	return out
}

func filterTimelineEvents(events []EventInfo, start time.Time, end time.Time) []EventInfo {
	out := make([]EventInfo, 0, minInt(len(events), loggingTimelineMaxEvents))
	seen := map[string]struct{}{}
	for _, item := range events {
		t, err := parseTimelineEventTime(item)
		if err != nil || t.Before(start) || t.After(end) {
			continue
		}
		key := fmt.Sprintf("%s/%s/%s/%s/%s", item.InvolvedObject.Kind, item.InvolvedObject.Namespace, item.InvolvedObject.Name, item.Reason, item.LastTimestamp)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, item)
		if len(out) >= loggingTimelineMaxEvents {
			break
		}
	}
	return out
}

func mergeLoggingTimeline(lines []loggingLogLine, events []EventInfo, req loggingContextQueryRequest, direction string) []loggingTimelineItem {
	items := make([]loggingTimelineItem, 0, len(lines)+len(events))
	for _, line := range lines {
		items = append(items, loggingTimelineItem{
			Type:         "log",
			Timestamp:    line.Timestamp,
			UnixNano:     line.UnixNano,
			Severity:     line.Level,
			Message:      line.Message,
			Namespace:    firstNonEmpty(line.Namespace, req.Namespace),
			WorkloadKind: req.WorkloadKind,
			WorkloadName: firstNonEmpty(line.Workload, req.WorkloadName),
			Pod:          line.Pod,
			Container:    line.Container,
			Labels:       line.Labels,
		})
	}
	for _, event := range events {
		t, _ := parseTimelineEventTime(event)
		items = append(items, loggingTimelineItem{
			Type:         "event",
			Timestamp:    t.Format(time.RFC3339),
			UnixNano:     fmt.Sprintf("%d", t.UnixNano()),
			Severity:     event.Type,
			Reason:       event.Reason,
			Message:      event.Message,
			Namespace:    event.InvolvedObject.Namespace,
			WorkloadKind: req.WorkloadKind,
			WorkloadName: req.WorkloadName,
			Pod:          timelineEventPod(event),
			Source:       event.Source,
			Count:        event.Count,
			InvolvedKind: event.InvolvedObject.Kind,
			InvolvedName: event.InvolvedObject.Name,
		})
	}
	sort.Slice(items, func(i, j int) bool {
		if direction == "forward" {
			return items[i].UnixNano < items[j].UnixNano
		}
		return items[i].UnixNano > items[j].UnixNano
	})
	return items
}

func parseTimelineEventTime(event EventInfo) (time.Time, error) {
	for _, raw := range []string{event.LastTimestamp, event.FirstTimestamp} {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		if t, err := time.Parse(time.RFC3339, raw); err == nil {
			return t.UTC(), nil
		}
		if t, err := time.Parse("2006-01-02 15:04:05", raw); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("event time missing")
}

func timelineEventPod(event EventInfo) string {
	if event.InvolvedObject.Kind == "Pod" {
		return event.InvolvedObject.Name
	}
	return ""
}

func (h *AddonHandler) resolveLoggingSavedQueryContext(ctx context.Context, clusterID uint, userID uint, req loggingSavedQueryRequest) (loggingContextQueryRequest, string, error) {
	if req.Context != nil {
		cfg, _, err := h.loadLoggingAddonConfig(ctx, clusterID)
		if err != nil {
			return loggingContextQueryRequest{}, "", err
		}
		clientset, err := loggingActorClient(ctx)
		if err != nil {
			return loggingContextQueryRequest{}, "", err
		}
		plan, err := h.buildLoggingContextQuery(ctx, clientset, cfg, *req.Context)
		if err != nil {
			return loggingContextQueryRequest{}, "", err
		}
		return normalizeSavedLoggingContext(*req.Context), loggingHash(plan.LogQL), nil
	}
	queryID := strings.TrimSpace(req.QueryID)
	if queryID == "" {
		return loggingContextQueryRequest{}, "", fmt.Errorf("queryId 或 context 必填")
	}
	var record k8smodel.LoggingQueryRecord
	if err := h.db.WithContext(ctx).Scopes(loggingRecordScope(ctx)).
		Where("cluster_id = ? AND operator_id = ? AND query_id = ?", clusterID, userID, queryID).
		First(&record).Error; err != nil {
		return loggingContextQueryRequest{}, "", err
	}
	request := map[string]any{}
	_ = json.Unmarshal([]byte(record.RequestJSON), &request)
	ctxReq := loggingContextFromMap(request)
	if err := requireLoggingNamespace(ctx, ctxReq.Namespace); err != nil {
		return loggingContextQueryRequest{}, "", err
	}
	return normalizeSavedLoggingContext(ctxReq), record.QueryHash, nil
}

func normalizeSavedLoggingContext(req loggingContextQueryRequest) loggingContextQueryRequest {
	req.Cursor = ""
	req.Scope = strings.ToLower(strings.TrimSpace(req.Scope))
	if req.Scope == "" {
		req.Scope = "namespace"
	}
	req.Namespace = strings.TrimSpace(req.Namespace)
	req.Pod = strings.TrimSpace(req.Pod)
	req.Container = strings.TrimSpace(req.Container)
	req.WorkloadKind = normalizeLoggingWorkloadKind(req.WorkloadKind)
	req.WorkloadName = strings.TrimSpace(req.WorkloadName)
	if selection, err := normalizeLoggingResourceSelection(req); err == nil {
		if req.Pods != nil {
			req.Pods = selection.Pods
		}
		if req.Containers != nil {
			req.Containers = selection.Containers
		}
		if req.WorkloadNames != nil {
			req.WorkloadNames = selection.Workloads
		}
	}
	if req.Level == "" {
		req.Level = "all"
	}
	if req.KeywordMode == "" {
		req.KeywordMode = "contains"
	}
	if req.Limit <= 0 {
		req.Limit = 500
	}
	if req.Direction == "" {
		req.Direction = "backward"
	}
	return req
}

func normalizeLoggingSavedRelativeRange(value string) (string, error) {
	switch value = strings.TrimSpace(value); value {
	case "":
		// Older saved queries did not persist a relative time selection.
		return "15m", nil
	case "5m", "15m", "1h", "6h", "custom":
		return value, nil
	default:
		return "", fmt.Errorf("relativeRange 必须是 5m、15m、1h、6h 或 custom")
	}
}

func loggingContextFromMap(request map[string]any) loggingContextQueryRequest {
	req := loggingContextQueryRequest{}
	if nested, ok := request["context"].(map[string]any); ok {
		request = nested
	}
	// Round-trip the typed request so new query fields survive history/favorites.
	if raw, err := json.Marshal(request); err == nil {
		_ = json.Unmarshal(raw, &req)
	}
	req.Cursor = ""
	return req
}

func loggingSavedQueryFromRecord(record k8smodel.LoggingQueryRecord) loggingSavedQueryItem {
	payload := loggingSavedQueryRecordPayload{}
	_ = json.Unmarshal([]byte(record.RequestJSON), &payload)
	if payload.Name == "" {
		payload.Name = record.QueryID
	}
	if payload.Context.Scope == "" {
		payload.Context = loggingContextFromMap(map[string]any{})
	}
	relativeRange, err := normalizeLoggingSavedRelativeRange(payload.RelativeRange)
	if err != nil {
		relativeRange = "15m"
	}
	return loggingSavedQueryItem{
		QueryID:       record.QueryID,
		Name:          payload.Name,
		RelativeRange: relativeRange,
		Scope:         firstNonEmpty(payload.Context.Scope, record.Scope),
		Namespace:     firstNonEmpty(payload.Context.Namespace, record.Namespace),
		WorkloadKind:  firstNonEmpty(payload.Context.WorkloadKind, record.WorkloadKind),
		WorkloadName:  firstNonEmpty(payload.Context.WorkloadName, record.WorkloadName),
		Pod:           firstNonEmpty(payload.Context.Pod, record.Pod),
		Container:     firstNonEmpty(payload.Context.Container, record.Container),
		Context:       payload.Context,
		CreatedAt:     record.CreatedAt.Format(time.RFC3339),
		UpdatedAt:     record.UpdatedAt.Format(time.RFC3339),
	}
}

func parseLoggingTimePtr(raw string) *time.Time {
	t, err := parseLoggingAPITime(raw)
	if err != nil {
		return nil
	}
	return &t
}

func stringFromAny(value any) string {
	if s, ok := value.(string); ok {
		return s
	}
	return ""
}

func intFromAny(value any) int {
	switch v := value.(type) {
	case float64:
		return int(v)
	case int:
		return v
	case json.Number:
		i, _ := v.Int64()
		return int(i)
	default:
		return 0
	}
}
