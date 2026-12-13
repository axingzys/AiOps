package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	k8sresources "github.com/ydcloud-dy/opshub/plugins/kubernetes/resources"
)

const grafanaProxyMaxResponseBytes = 64 << 20

type grafanaDashboardSyncRequest struct {
	APIToken      string                  `json:"apiToken"`
	PrometheusURL string                  `json:"prometheusUrl"`
	Datasource    grafanaDatasourceConfig `json:"datasource"`
	Overwrite     bool                    `json:"overwrite"`
}

type grafanaDashboardSyncResponse struct {
	Datasource grafanaDatasourceConfig       `json:"datasource"`
	Dashboards []grafanaDashboardImportState `json:"dashboards"`
	Status     string                        `json:"status"`
	Message    string                        `json:"message,omitempty"`
	UpdatedAt  string                        `json:"updatedAt"`
	Config     grafanaAddonConfig            `json:"config"`
}

type grafanaAPIHTTPError struct {
	StatusCode int
	Body       string
}

func (e *grafanaAPIHTTPError) Error() string {
	if e.Body != "" {
		return fmt.Sprintf("Grafana API 返回 HTTP %d: %s", e.StatusCode, e.Body)
	}
	return fmt.Sprintf("Grafana API 返回 HTTP %d", e.StatusCode)
}

func (h *AddonHandler) SyncGrafanaDashboards(c *gin.Context) {
	if rejectP0ManagedAddonMutation(c) {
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
	var req grafanaDashboardSyncRequest
	if err := c.ShouldBindJSON(&req); err != nil && err.Error() != "EOF" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "请求参数错误: " + err.Error()})
		return
	}
	token := strings.TrimSpace(req.APIToken)
	if token == "" {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"code": http.StatusUnprocessableEntity, "errorCode": errorCodeGrafanaTokenRequired, "message": "自动导入需要一次性 Grafana API Token，Token 不会保存到 OpsHub 配置中"})
		return
	}
	cfg, _, err := h.loadGrafanaAddonConfig(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取 Grafana 配置失败: " + err.Error()})
		return
	}
	if !cfg.Bound {
		c.JSON(http.StatusConflict, gin.H{"code": http.StatusConflict, "errorCode": errorCodeGrafanaNotBound, "message": "当前集群尚未绑定 Grafana"})
		return
	}
	if err := validateGrafanaConfigForSave(cfg); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "errorCode": grafanaConfigErrorCode(err), "message": err.Error()})
		return
	}

	datasource := sanitizeGrafanaDatasource(req.Datasource)
	if datasource.UID == "" {
		datasource = cfg.Datasource
	}
	datasource.URL = firstNonEmpty(strings.TrimSpace(req.PrometheusURL), datasource.URL, cfg.Datasource.URL)
	if datasource.URL == "" {
		if binding, _ := h.loadPrometheusBinding(c.Request.Context(), clusterID); binding != nil && binding.Bound {
			datasource.URL = binding.LogicalURL
		}
	}
	if datasource.URL == "" {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"code": http.StatusUnprocessableEntity, "message": "请填写 Grafana 可访问的 Prometheus URL，或先绑定 Prometheus 数据源"})
		return
	}

	datasourceState, err := h.ensureGrafanaPrometheusDatasource(c.Request.Context(), clusterID, userID, cfg, token, datasource)
	if err != nil {
		c.JSON(grafanaAPIErrorStatus(err), gin.H{"code": grafanaAPIErrorStatus(err), "errorCode": errorCodeGrafanaAPIUnavailable, "message": err.Error()})
		return
	}
	cfg.Datasource = datasourceState
	cfg.Datasource.Status = firstNonEmpty(cfg.Datasource.Status, "ready")

	states, err := h.importGrafanaDashboardTemplates(c.Request.Context(), clusterID, userID, cfg, token, req.Overwrite)
	if err != nil {
		c.JSON(grafanaAPIErrorStatus(err), gin.H{"code": grafanaAPIErrorStatus(err), "errorCode": errorCodeGrafanaAPIUnavailable, "message": err.Error()})
		return
	}
	if cfg.Dashboards == nil {
		cfg.Dashboards = map[string]grafanaDashboardImportState{}
	}
	for _, state := range states {
		cfg.Dashboards[state.Key] = state
		if resourceType := grafanaResourceTypeForTemplateKey(state.Key); resourceType != "" && state.UID != "" {
			mapping := cfg.DashboardMappings[resourceType]
			mapping.UID = state.UID
			mapping.Slug = firstNonEmpty(state.Slug, mapping.Slug)
			if len(mapping.Variables) == 0 {
				mapping = defaultGrafanaDashboardMappings()[resourceType]
			}
			cfg.DashboardMappings[resourceType] = mapping
		}
	}
	now := time.Now().Format(time.RFC3339)
	cfg.UpdatedBy = userID
	cfg.UpdatedAt = now
	cfg.LastTestedAt = now
	if err := h.persistGrafanaConfig(c.Request.Context(), clusterID, userID, cfg); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "保存 Grafana 导入状态失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": grafanaDashboardSyncResponse{
		Datasource: cfg.Datasource,
		Dashboards: states,
		Status:     "synced",
		Message:    "Grafana datasource 和 OpsHub Dashboard 已同步",
		UpdatedAt:  now,
		Config:     cfg,
	}})
}

func (h *AddonHandler) CheckGrafanaDashboardDrift(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	var req grafanaDashboardSyncRequest
	if err := c.ShouldBindJSON(&req); err != nil && err.Error() != "EOF" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "请求参数错误: " + err.Error()})
		return
	}
	token := strings.TrimSpace(req.APIToken)
	if token == "" {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"code": http.StatusUnprocessableEntity, "errorCode": errorCodeGrafanaTokenRequired, "message": "漂移检测需要一次性 Grafana API Token，Token 不会保存到 OpsHub 配置中"})
		return
	}
	cfg, _, err := h.loadGrafanaAddonConfig(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取 Grafana 配置失败: " + err.Error()})
		return
	}
	if !cfg.Bound {
		c.JSON(http.StatusConflict, gin.H{"code": http.StatusConflict, "errorCode": errorCodeGrafanaNotBound, "message": "当前集群尚未绑定 Grafana"})
		return
	}
	states, err := h.detectGrafanaDashboardDrift(c.Request.Context(), clusterID, userID, cfg, token)
	if err != nil {
		c.JSON(grafanaAPIErrorStatus(err), gin.H{"code": grafanaAPIErrorStatus(err), "errorCode": errorCodeGrafanaAPIUnavailable, "message": err.Error()})
		return
	}
	if cfg.Dashboards == nil {
		cfg.Dashboards = map[string]grafanaDashboardImportState{}
	}
	for _, state := range states {
		cfg.Dashboards[state.Key] = state
	}
	cfg.UpdatedBy = userID
	cfg.UpdatedAt = time.Now().Format(time.RFC3339)
	if err := h.persistGrafanaConfig(c.Request.Context(), clusterID, userID, cfg); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "保存 Grafana 漂移状态失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": grafanaDashboardSyncResponse{
		Datasource: cfg.Datasource,
		Dashboards: states,
		Status:     "checked",
		UpdatedAt:  cfg.UpdatedAt,
		Config:     cfg,
	}})
}

func (h *AddonHandler) ProxyGrafana(c *gin.Context) {
	if !h.featureGates.GrafanaProxy {
		addonFeatureDisabled("Grafana 后端代理未启用")(c)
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
	cfg, _, err := h.loadGrafanaAddonConfig(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取 Grafana 配置失败: " + err.Error()})
		return
	}
	if !cfg.Bound {
		c.JSON(http.StatusConflict, gin.H{"code": http.StatusConflict, "errorCode": errorCodeGrafanaNotBound, "message": "当前集群尚未绑定 Grafana"})
		return
	}
	if cfg.OpenMode != grafanaOpenModeBackendProxy {
		c.JSON(http.StatusConflict, gin.H{"code": http.StatusConflict, "errorCode": errorCodeGrafanaProxyNotEnabled, "message": "当前 Grafana 绑定未启用后端代理"})
		return
	}
	proxyPath := c.Param("proxyPath")
	if proxyPath == "" {
		proxyPath = "/"
	}
	switch cfg.AccessMode {
	case grafanaAccessModeExternalLink, grafanaAccessModeDirect:
		h.proxyGrafanaExternal(c, cfg, proxyPath)
	case grafanaAccessModeKubeAPI:
		h.proxyGrafanaKubeService(c, clusterID, userID, cfg, proxyPath)
	default:
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "当前 Grafana 接入方式不支持后端代理"})
	}
}

func (h *AddonHandler) ensureGrafanaPrometheusDatasource(ctx context.Context, clusterID, userID uint, cfg grafanaAddonConfig, token string, datasource grafanaDatasourceConfig) (grafanaDatasourceConfig, error) {
	datasource = sanitizeGrafanaDatasource(datasource)
	if datasource.UID == "" {
		datasource.UID = "prometheus"
	}
	if datasource.Name == "" {
		datasource.Name = "Prometheus"
	}
	if datasource.Type == "" {
		datasource.Type = "prometheus"
	}
	var existing map[string]any
	err := h.grafanaAPIJSON(ctx, clusterID, userID, cfg, token, http.MethodGet, "/api/datasources/uid/"+url.PathEscape(datasource.UID), nil, &existing)
	if err == nil {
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
		"type":      "prometheus",
		"access":    "proxy",
		"url":       datasource.URL,
		"isDefault": false,
		"jsonData": map[string]any{
			"timeInterval": "30s",
		},
	}
	var created map[string]any
	if err := h.grafanaAPIJSON(ctx, clusterID, userID, cfg, token, http.MethodPost, "/api/datasources", payload, &created); err != nil {
		return datasource, err
	}
	datasource.Status = "created"
	return datasource, nil
}

func (h *AddonHandler) importGrafanaDashboardTemplates(ctx context.Context, clusterID, userID uint, cfg grafanaAddonConfig, token string, overwrite bool) ([]grafanaDashboardImportState, error) {
	templates, err := k8sresources.ListGrafanaDashboardTemplates()
	if err != nil {
		return nil, err
	}
	states := make([]grafanaDashboardImportState, 0, len(templates))
	for _, tmpl := range templates {
		dashboard, expectedHash, err := patchedGrafanaDashboard(tmpl.JSON, cfg.Datasource.UID)
		if err != nil {
			return nil, err
		}
		state := grafanaDashboardImportState{
			Key:     tmpl.Key,
			UID:     tmpl.UID,
			Slug:    tmpl.Slug,
			Title:   tmpl.Title,
			Hash:    expectedHash,
			Version: "1.0.0",
			Status:  "pending",
		}
		current, currentHash, exists, err := h.getGrafanaDashboard(ctx, clusterID, userID, cfg, token, tmpl.UID)
		if err != nil {
			return nil, err
		}
		if exists && !overwrite {
			known := cfg.Dashboards[tmpl.Key]
			if known.Hash == "" || (known.Hash != currentHash && currentHash != expectedHash) {
				state.Status = "conflict"
				state.Message = "Grafana 中已存在同 UID Dashboard；未勾选覆盖时不会覆盖用户内容"
				if title, ok := current["title"].(string); ok && title != "" {
					state.Title = title
				}
				states = append(states, state)
				continue
			}
		}
		payload := map[string]any{
			"dashboard": dashboard,
			"overwrite": true,
			"message":   "Imported by OpsHub Kubernetes Grafana addon",
		}
		var imported map[string]any
		if err := h.grafanaAPIJSON(ctx, clusterID, userID, cfg, token, http.MethodPost, "/api/dashboards/db", payload, &imported); err != nil {
			return nil, err
		}
		state.Status = "imported"
		state.Message = "已导入"
		state.LastImportedAt = time.Now().Format(time.RFC3339)
		states = append(states, state)
	}
	return states, nil
}

func (h *AddonHandler) detectGrafanaDashboardDrift(ctx context.Context, clusterID, userID uint, cfg grafanaAddonConfig, token string) ([]grafanaDashboardImportState, error) {
	templates, err := k8sresources.ListGrafanaDashboardTemplates()
	if err != nil {
		return nil, err
	}
	states := make([]grafanaDashboardImportState, 0, len(templates))
	for _, tmpl := range templates {
		_, expectedHash, err := patchedGrafanaDashboard(tmpl.JSON, cfg.Datasource.UID)
		if err != nil {
			return nil, err
		}
		state := grafanaDashboardImportState{
			Key:           tmpl.Key,
			UID:           tmpl.UID,
			Slug:          tmpl.Slug,
			Title:         tmpl.Title,
			Hash:          expectedHash,
			Status:        "missing",
			Message:       "Dashboard 不存在",
			LastCheckedAt: time.Now().Format(time.RFC3339),
		}
		current, currentHash, exists, err := h.getGrafanaDashboard(ctx, clusterID, userID, cfg, token, tmpl.UID)
		if err != nil {
			return nil, err
		}
		if !exists {
			states = append(states, state)
			continue
		}
		if title, ok := current["title"].(string); ok && title != "" {
			state.Title = title
		}
		knownHash := firstNonEmpty(cfg.Dashboards[tmpl.Key].Hash, expectedHash)
		if currentHash == knownHash || currentHash == expectedHash {
			state.Status = "synced"
			state.Message = "Dashboard 与 OpsHub 模板一致"
		} else {
			state.Status = "drifted"
			state.Message = "Grafana 中的 Dashboard 已被修改"
		}
		states = append(states, state)
	}
	return states, nil
}

func (h *AddonHandler) getGrafanaDashboard(ctx context.Context, clusterID, userID uint, cfg grafanaAddonConfig, token, uid string) (map[string]any, string, bool, error) {
	var resp struct {
		Dashboard map[string]any `json:"dashboard"`
	}
	err := h.grafanaAPIJSON(ctx, clusterID, userID, cfg, token, http.MethodGet, "/api/dashboards/uid/"+url.PathEscape(uid), nil, &resp)
	if err != nil {
		var apiErr *grafanaAPIHTTPError
		if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound {
			return nil, "", false, nil
		}
		return nil, "", false, err
	}
	hash, err := canonicalGrafanaDashboardHash(resp.Dashboard)
	if err != nil {
		return resp.Dashboard, "", true, err
	}
	return resp.Dashboard, hash, true, nil
}

func patchedGrafanaDashboard(raw []byte, datasourceUID string) (map[string]any, string, error) {
	var dashboard map[string]any
	if err := json.Unmarshal(raw, &dashboard); err != nil {
		return nil, "", err
	}
	delete(dashboard, "id")
	if templating, ok := dashboard["templating"].(map[string]any); ok {
		if list, ok := templating["list"].([]any); ok {
			for _, item := range list {
				variable, ok := item.(map[string]any)
				if !ok || variable["name"] != "datasource" {
					continue
				}
				variable["current"] = map[string]any{
					"text":  firstNonEmpty(datasourceUID, "prometheus"),
					"value": firstNonEmpty(datasourceUID, "prometheus"),
				}
			}
		}
	}
	hash, err := canonicalGrafanaDashboardHash(dashboard)
	return dashboard, hash, err
}

func canonicalGrafanaDashboardHash(dashboard map[string]any) (string, error) {
	clone := deepCopyMap(dashboard)
	delete(clone, "id")
	delete(clone, "version")
	delete(clone, "iteration")
	raw, err := json.Marshal(clone)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

func deepCopyMap(in map[string]any) map[string]any {
	raw, _ := json.Marshal(in)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	return out
}

func (h *AddonHandler) grafanaAPIJSON(ctx context.Context, clusterID, userID uint, cfg grafanaAddonConfig, token, method, apiPath string, payload any, out any) error {
	var body []byte
	var err error
	if payload != nil {
		body, err = json.Marshal(payload)
		if err != nil {
			return err
		}
	}
	var raw []byte
	if cfg.AccessMode == grafanaAccessModeKubeAPI {
		raw, err = h.grafanaKubeAPIProxyRaw(ctx, clusterID, userID, cfg, method, apiPath, nil, body, token)
	} else {
		raw, err = h.grafanaExternalAPIRaw(ctx, cfg, method, apiPath, body, token)
	}
	if err != nil {
		return err
	}
	if out == nil || len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("解析 Grafana API 响应失败: %w", err)
	}
	return nil
}

func (h *AddonHandler) grafanaExternalAPIRaw(ctx context.Context, cfg grafanaAddonConfig, method, apiPath string, body []byte, token string) ([]byte, error) {
	base, err := normalizeGrafanaExternalURL(cfg.ExternalURL)
	if err != nil {
		return nil, err
	}
	target := joinGrafanaURL(base.String(), apiPath)
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := grafanaHTTPClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &grafanaAPIHTTPError{StatusCode: resp.StatusCode, Body: string(raw)}
	}
	return raw, nil
}

func (h *AddonHandler) grafanaKubeAPIProxyRaw(ctx context.Context, clusterID, _ uint, cfg grafanaAddonConfig, method, apiPath string, query url.Values, body []byte, token string) ([]byte, error) {
	executor, err := h.resolveCapabilityReadOnlyExecutor(ctx, clusterID)
	if err != nil {
		return nil, err
	}
	clientset := executor.Kubernetes
	if clientset == nil {
		return nil, errors.New("Grafana read-only executor Kubernetes client is unavailable")
	}
	name := cfg.ServiceName
	if cfg.ServicePort > 0 {
		name += ":" + strconv.Itoa(int(cfg.ServicePort))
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
	request = request.Namespace(cfg.Namespace).
		Resource("services").
		Name(name).
		SubResource("proxy").
		Timeout(12 * time.Second)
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
	if token != "" {
		request = request.SetHeader("Authorization", "Bearer "+token)
	}
	if body != nil {
		request = request.SetHeader("Content-Type", "application/json").Body(body)
	}
	return request.Do(ctx).Raw()
}

func (h *AddonHandler) proxyGrafanaExternal(c *gin.Context, cfg grafanaAddonConfig, proxyPath string) {
	base, err := normalizeGrafanaExternalURL(cfg.ExternalURL)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "errorCode": errorCodeGrafanaURLBlocked, "message": err.Error()})
		return
	}
	target := joinGrafanaURL(base.String(), proxyPath)
	if c.Request.URL.RawQuery != "" {
		target += "?" + c.Request.URL.RawQuery
	}
	var body io.Reader
	if c.Request.Body != nil {
		body = io.LimitReader(c.Request.Body, 8<<20)
	}
	req, err := http.NewRequestWithContext(c.Request.Context(), c.Request.Method, target, body)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": err.Error()})
		return
	}
	copyGrafanaProxyHeaders(req.Header, c.Request.Header)
	resp, err := grafanaHTTPClient().Do(req)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"code": http.StatusBadGateway, "message": err.Error()})
		return
	}
	defer resp.Body.Close()
	copyGrafanaResponseHeaders(c.Writer.Header(), resp.Header)
	c.Status(resp.StatusCode)
	_, _ = io.Copy(c.Writer, io.LimitReader(resp.Body, grafanaProxyMaxResponseBytes))
}

func (h *AddonHandler) proxyGrafanaKubeService(c *gin.Context, clusterID, userID uint, cfg grafanaAddonConfig, proxyPath string) {
	if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
		c.JSON(http.StatusMethodNotAllowed, gin.H{"code": http.StatusMethodNotAllowed, "message": "集群内 Service 代理当前只支持 GET / HEAD"})
		return
	}
	raw, err := h.grafanaKubeAPIProxyRaw(c.Request.Context(), clusterID, userID, cfg, c.Request.Method, proxyPath, c.Request.URL.Query(), nil, "")
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"code": http.StatusBadGateway, "message": err.Error()})
		return
	}
	if contentType := mime.TypeByExtension(filepath.Ext(proxyPath)); contentType != "" {
		c.Header("Content-Type", contentType)
	}
	c.Data(http.StatusOK, c.Writer.Header().Get("Content-Type"), raw)
}

func copyGrafanaProxyHeaders(dst, src http.Header) {
	for _, key := range []string{"Accept", "Accept-Encoding", "Accept-Language", "Content-Type", "Cookie", "User-Agent"} {
		if values, ok := src[key]; ok {
			for _, value := range values {
				dst.Add(key, value)
			}
		}
	}
}

func copyGrafanaResponseHeaders(dst, src http.Header) {
	for _, key := range []string{"Content-Type", "Cache-Control", "Set-Cookie", "Location"} {
		if values, ok := src[key]; ok {
			for _, value := range values {
				dst.Add(key, value)
			}
		}
	}
}

func grafanaHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 15 * time.Second,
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
}

func joinGrafanaURL(base, suffix string) string {
	base = strings.TrimRight(base, "/")
	suffix = "/" + strings.TrimLeft(suffix, "/")
	cleaned := path.Clean(suffix)
	if cleaned == "." || cleaned == "/" {
		return base + "/"
	}
	return base + "/" + strings.TrimLeft(cleaned, "/")
}

func grafanaAPIErrorStatus(err error) int {
	var apiErr *grafanaAPIHTTPError
	if errors.As(err, &apiErr) {
		if apiErr.StatusCode == http.StatusUnauthorized || apiErr.StatusCode == http.StatusForbidden {
			return http.StatusUnauthorized
		}
		if apiErr.StatusCode == http.StatusNotFound {
			return http.StatusNotFound
		}
	}
	return http.StatusBadGateway
}

func grafanaResourceTypeForTemplateKey(key string) string {
	switch key {
	case "opshub-k8s-cluster-overview":
		return "cluster"
	case "opshub-k8s-node-detail":
		return "node"
	case "opshub-k8s-pod-detail":
		return "pod"
	case "opshub-k8s-workload-detail":
		return "workload"
	default:
		return ""
	}
}
