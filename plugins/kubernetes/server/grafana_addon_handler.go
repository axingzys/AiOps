package server

import (
	"context"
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
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	k8smodel "github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

const (
	grafanaAccessModeExternalLink = "external_link"
	grafanaAccessModeDirect       = "direct_external"
	grafanaAccessModeKubeAPI      = "kube_api_proxy"
	grafanaOpenModeExternalLink   = "external_link"
	grafanaOpenModeBackendProxy   = "backend_proxy"

	errorCodeGrafanaNotBound                = "GRAFANA_NOT_BOUND"
	errorCodeGrafanaURLBlocked              = "GRAFANA_URL_BLOCKED"
	errorCodeGrafanaDashboardMappingMissing = "GRAFANA_DASHBOARD_MAPPING_MISSING"
	errorCodeGrafanaProxyNotEnabled         = "GRAFANA_PROXY_NOT_ENABLED"
	errorCodeGrafanaProxyDisabled           = "GRAFANA_PROXY_DISABLED"
	errorCodeGrafanaTokenRequired           = "GRAFANA_TOKEN_REQUIRED"
	errorCodeGrafanaAPIUnavailable          = "GRAFANA_API_UNAVAILABLE"
)

var grafanaSafeIdentifierPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,79}$`)

var errGrafanaBackendProxyDisabled = errors.New("Grafana 后端代理已禁用；请使用经过校验的 external_link")

type grafanaDatasourceConfig struct {
	UID    string `json:"uid"`
	Name   string `json:"name,omitempty"`
	Type   string `json:"type,omitempty"`
	URL    string `json:"url,omitempty"`
	Status string `json:"status,omitempty"`
}

type grafanaDashboardMapping struct {
	UID       string            `json:"uid"`
	Slug      string            `json:"slug"`
	Variables map[string]string `json:"variables"`
}

type grafanaDashboardImportState struct {
	Key            string `json:"key"`
	UID            string `json:"uid"`
	Slug           string `json:"slug,omitempty"`
	Title          string `json:"title,omitempty"`
	Version        string `json:"version,omitempty"`
	Hash           string `json:"hash,omitempty"`
	Status         string `json:"status"`
	Message        string `json:"message,omitempty"`
	LastImportedAt string `json:"lastImportedAt,omitempty"`
	LastCheckedAt  string `json:"lastCheckedAt,omitempty"`
}

type grafanaHealthStatus struct {
	Status       string `json:"status"`
	Reachable    bool   `json:"reachable"`
	AuthRequired bool   `json:"authRequired"`
	HTTPStatus   int    `json:"httpStatus,omitempty"`
	Version      string `json:"version,omitempty"`
	Message      string `json:"message,omitempty"`
	TestedAt     string `json:"testedAt,omitempty"`
}

type grafanaAddonConfig struct {
	Bound             bool                                   `json:"bound"`
	AccessMode        string                                 `json:"accessMode"`
	OpenMode          string                                 `json:"openMode"`
	ExternalURL       string                                 `json:"externalUrl"`
	Namespace         string                                 `json:"namespace,omitempty"`
	ServiceName       string                                 `json:"serviceName,omitempty"`
	ServicePort       int32                                  `json:"servicePort,omitempty"`
	ServicePath       string                                 `json:"servicePath,omitempty"`
	Version           string                                 `json:"version,omitempty"`
	SecretRef         string                                 `json:"secretRef,omitempty"`
	Datasource        grafanaDatasourceConfig                `json:"datasource"`
	DashboardMappings map[string]grafanaDashboardMapping     `json:"dashboardMappings"`
	Dashboards        map[string]grafanaDashboardImportState `json:"dashboards,omitempty"`
	Health            grafanaHealthStatus                    `json:"health"`
	LastTestedAt      string                                 `json:"lastTestedAt,omitempty"`
	UpdatedBy         uint                                   `json:"updatedBy,omitempty"`
	UpdatedAt         string                                 `json:"updatedAt,omitempty"`
}

type grafanaStatusResponse struct {
	Bound        bool                   `json:"bound"`
	Status       string                 `json:"status"`
	Config       grafanaAddonConfig     `json:"config"`
	Health       grafanaHealthStatus    `json:"health"`
	Capabilities addonCapabilities      `json:"capabilities"`
	Candidates   []grafanaCandidateItem `json:"candidates,omitempty"`
	Message      string                 `json:"message,omitempty"`
	UpdatedAt    string                 `json:"updatedAt"`
}

type grafanaCandidateItem struct {
	Name                  string `json:"name"`
	Namespace             string `json:"namespace"`
	Service               string `json:"service"`
	Port                  int32  `json:"port"`
	PortName              string `json:"portName,omitempty"`
	LogicalURL            string `json:"logicalUrl"`
	RecommendedAccessMode string `json:"recommendedAccessMode"`
	Available             bool   `json:"available"`
	Status                string `json:"status"`
	EndpointCount         int    `json:"endpointCount"`
	Message               string `json:"message,omitempty"`
}

type grafanaBindRequest struct {
	Bound             bool                               `json:"bound"`
	AccessMode        string                             `json:"accessMode"`
	OpenMode          string                             `json:"openMode"`
	ExternalURL       string                             `json:"externalUrl"`
	Namespace         string                             `json:"namespace"`
	ServiceName       string                             `json:"serviceName"`
	ServicePort       int32                              `json:"servicePort"`
	ServicePath       string                             `json:"servicePath"`
	Datasource        grafanaDatasourceConfig            `json:"datasource"`
	DashboardMappings map[string]grafanaDashboardMapping `json:"dashboardMappings"`
	Candidate         *grafanaCandidateItem              `json:"candidate"`
}

func (h *AddonHandler) GetGrafanaStatus(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	cfg, _, err := h.loadGrafanaAddonConfig(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取 Grafana 绑定配置失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": grafanaStatusFromConfig(cfg, nil)})
}

func (h *AddonHandler) DetectGrafana(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	var req grafanaBindRequest
	_ = c.ShouldBindJSON(&req)

	cfg, _, err := h.loadGrafanaAddonConfig(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取 Grafana 绑定配置失败: " + err.Error()})
		return
	}
	candidates, err := h.detectGrafanaServiceCandidates(c.Request.Context(), clusterID, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "探测 Grafana Service 失败: " + err.Error()})
		return
	}
	if strings.TrimSpace(req.ExternalURL) != "" {
		probeCfg := grafanaConfigFromRequest(req, userID)
		health := h.probeGrafanaHealth(c.Request.Context(), probeCfg)
		probeCfg.Health = health
		probeCfg.Version = firstNonEmpty(health.Version, probeCfg.Version)
		cfg = mergeGrafanaConfig(cfg, probeCfg)
	}
	resp := grafanaStatusFromConfig(cfg, candidates)
	if len(candidates) > 0 && resp.Message == "" {
		resp.Message = "已发现集群内 Grafana Service；第一批默认使用外链打开，不启用后端代理。"
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": resp})
}

func (h *AddonHandler) TestGrafana(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	var req grafanaBindRequest
	if err := c.ShouldBindJSON(&req); err != nil && err.Error() != "EOF" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "请求参数错误: " + err.Error()})
		return
	}
	cfg := grafanaConfigFromRequest(req, userID)
	if !cfg.Bound {
		current, _, err := h.loadGrafanaAddonConfig(c.Request.Context(), clusterID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取 Grafana 绑定配置失败: " + err.Error()})
			return
		}
		cfg = current
	}
	if !cfg.Bound {
		c.JSON(http.StatusConflict, gin.H{"code": http.StatusConflict, "errorCode": errorCodeGrafanaNotBound, "message": "当前集群尚未绑定 Grafana，也未提供待测试配置"})
		return
	}
	if err := validateGrafanaConfigForSave(cfg); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "errorCode": grafanaConfigErrorCode(err), "message": err.Error()})
		return
	}
	cfg.Health = h.probeGrafanaHealth(c.Request.Context(), cfg)
	cfg.Version = firstNonEmpty(cfg.Health.Version, cfg.Version)
	cfg.LastTestedAt = time.Now().Format(time.RFC3339)
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": grafanaStatusFromConfig(cfg, nil)})
}

func (h *AddonHandler) BindGrafana(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	var req grafanaBindRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "请求参数错误: " + err.Error()})
		return
	}
	cfg := grafanaConfigFromRequest(req, userID)
	if err := validateGrafanaConfigForSave(cfg); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "errorCode": grafanaConfigErrorCode(err), "message": err.Error()})
		return
	}
	cfg.Health = h.probeGrafanaHealth(c.Request.Context(), cfg)
	cfg.Version = firstNonEmpty(cfg.Health.Version, cfg.Version)
	cfg.LastTestedAt = time.Now().Format(time.RFC3339)
	cfg.UpdatedAt = cfg.LastTestedAt
	if err := h.persistGrafanaConfig(c.Request.Context(), clusterID, userID, cfg); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "保存 Grafana 绑定失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": grafanaStatusFromConfig(cfg, nil)})
}

func (h *AddonHandler) UnbindGrafana(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	cfg := defaultGrafanaConfig()
	cfg.Bound = false
	cfg.UpdatedBy = userID
	cfg.UpdatedAt = time.Now().Format(time.RFC3339)
	if err := h.persistGrafanaConfig(c.Request.Context(), clusterID, userID, cfg); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "解除 Grafana 绑定失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": grafanaStatusFromConfig(cfg, nil)})
}

func (h *AddonHandler) GetGrafanaLinks(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	cfg, _, err := h.loadGrafanaAddonConfig(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取 Grafana 绑定配置失败: " + err.Error()})
		return
	}
	if !cfg.Bound {
		c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": grafanaLinkUnsupported(errorCodeGrafanaNotBound, "当前集群未绑定 Grafana", cfg.ExternalURL)})
		return
	}
	if cfg.OpenMode == grafanaOpenModeBackendProxy {
		c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": grafanaLinkUnsupported(errorCodeGrafanaProxyDisabled, "旧 Grafana 后端代理配置已停用，请改为安全外链", cfg.ExternalURL)})
		return
	}
	resourceType := strings.TrimSpace(c.DefaultQuery("resourceType", "cluster"))
	mapping, ok := cfg.DashboardMappings[resourceType]
	if !ok || strings.TrimSpace(mapping.UID) == "" || strings.TrimSpace(mapping.Slug) == "" {
		c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": grafanaLinkUnsupported(errorCodeGrafanaDashboardMappingMissing, "当前资源类型未配置 Grafana Dashboard 映射", cfg.ExternalURL)})
		return
	}
	if cfg.OpenMode != grafanaOpenModeExternalLink {
		c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": grafanaLinkUnsupported(errorCodeGrafanaProxyNotEnabled, "当前 Grafana 绑定不支持浏览器外链打开", cfg.ExternalURL)})
		return
	}
	normalizedBaseURL, normalizeErr := normalizeGrafanaExternalURL(cfg.ExternalURL)
	if normalizeErr != nil {
		c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": grafanaLinkUnsupported(errorCodeGrafanaURLBlocked, normalizeErr.Error(), "")})
		return
	}
	baseURL := strings.TrimRight(normalizedBaseURL.String(), "/")
	vars := h.grafanaVariableValues(c.Request.Context(), clusterID, resourceType, c)
	query := url.Values{}
	for semantic, variableName := range mapping.Variables {
		variableName = strings.TrimSpace(variableName)
		value := strings.TrimSpace(vars[semantic])
		if variableName == "" || value == "" {
			continue
		}
		query.Set("var-"+variableName, value)
	}
	applyGrafanaTimeRange(query, c.DefaultQuery("range", "1h"))
	dashboardURL := fmt.Sprintf("%s/d/%s/%s", baseURL, url.PathEscape(mapping.UID), url.PathEscape(mapping.Slug))
	if encoded := query.Encode(); encoded != "" {
		dashboardURL += "?" + encoded
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": gin.H{
		"supported":    true,
		"resourceType": resourceType,
		"openMode":     cfg.OpenMode,
		"url":          dashboardURL,
		"fallbackUrl":  cfg.ExternalURL,
		"message":      "",
	}})
}

func defaultGrafanaConfig() grafanaAddonConfig {
	return grafanaAddonConfig{
		AccessMode:  grafanaAccessModeExternalLink,
		OpenMode:    grafanaOpenModeExternalLink,
		ServicePort: 3000,
		Datasource: grafanaDatasourceConfig{
			UID:    "prometheus",
			Name:   "Prometheus",
			Type:   "prometheus",
			Status: "unknown",
		},
		DashboardMappings: defaultGrafanaDashboardMappings(),
	}
}

func defaultGrafanaDashboardMappings() map[string]grafanaDashboardMapping {
	return map[string]grafanaDashboardMapping{
		"cluster": {
			UID:  "opshub-k8s-cluster-overview",
			Slug: "k8s-cluster-overview",
			Variables: map[string]string{
				"datasource": "datasource",
				"cluster":    "cluster",
			},
		},
		"node": {
			UID:  "opshub-k8s-node-detail",
			Slug: "k8s-node-detail",
			Variables: map[string]string{
				"datasource": "datasource",
				"cluster":    "cluster",
				"node":       "node",
			},
		},
		"pod": {
			UID:  "opshub-k8s-pod-detail",
			Slug: "k8s-pod-detail",
			Variables: map[string]string{
				"datasource": "datasource",
				"namespace":  "namespace",
				"pod":        "pod",
			},
		},
		"workload": {
			UID:  "opshub-k8s-workload-detail",
			Slug: "k8s-workload-detail",
			Variables: map[string]string{
				"datasource": "datasource",
				"namespace":  "namespace",
				"kind":       "kind",
				"workload":   "workload",
			},
		},
	}
}

func grafanaConfigFromRequest(req grafanaBindRequest, userID uint) grafanaAddonConfig {
	cfg := defaultGrafanaConfig()
	if req.Candidate != nil {
		req.Namespace = firstNonEmpty(req.Namespace, req.Candidate.Namespace)
		req.ServiceName = firstNonEmpty(req.ServiceName, req.Candidate.Service)
		req.ServicePort = req.Candidate.Port
		req.ExternalURL = firstNonEmpty(req.ExternalURL, req.Candidate.LogicalURL)
		req.AccessMode = firstNonEmpty(req.AccessMode, req.Candidate.RecommendedAccessMode)
	}
	cfg.Bound = true
	cfg.AccessMode = firstNonEmpty(strings.TrimSpace(req.AccessMode), grafanaAccessModeExternalLink)
	cfg.OpenMode = firstNonEmpty(strings.TrimSpace(req.OpenMode), grafanaOpenModeExternalLink)
	cfg.ExternalURL = strings.TrimRight(strings.TrimSpace(req.ExternalURL), "/")
	cfg.Namespace = strings.TrimSpace(req.Namespace)
	cfg.ServiceName = strings.TrimSpace(req.ServiceName)
	cfg.ServicePort = req.ServicePort
	if cfg.ServicePort == 0 {
		cfg.ServicePort = 3000
	}
	cfg.ServicePath = sanitizeGrafanaServicePath(req.ServicePath)
	cfg.Datasource = sanitizeGrafanaDatasource(req.Datasource)
	if len(req.DashboardMappings) > 0 {
		cfg.DashboardMappings = sanitizeGrafanaMappings(req.DashboardMappings)
	}
	cfg.UpdatedBy = userID
	cfg.UpdatedAt = time.Now().Format(time.RFC3339)
	return cfg
}

func mergeGrafanaConfig(current grafanaAddonConfig, incoming grafanaAddonConfig) grafanaAddonConfig {
	if incoming.ExternalURL != "" {
		current.ExternalURL = incoming.ExternalURL
	}
	if incoming.AccessMode != "" {
		current.AccessMode = incoming.AccessMode
	}
	if incoming.OpenMode != "" {
		current.OpenMode = incoming.OpenMode
	}
	if incoming.Namespace != "" {
		current.Namespace = incoming.Namespace
	}
	if incoming.ServiceName != "" {
		current.ServiceName = incoming.ServiceName
	}
	if incoming.ServicePort > 0 {
		current.ServicePort = incoming.ServicePort
	}
	if incoming.Health.Status != "" {
		current.Health = incoming.Health
	}
	return current
}

func validateGrafanaConfigForSave(cfg grafanaAddonConfig) error {
	if !cfg.Bound {
		return fmt.Errorf("Grafana 绑定配置不能为空")
	}
	if cfg.OpenMode == grafanaOpenModeBackendProxy {
		return errGrafanaBackendProxyDisabled
	}
	if cfg.OpenMode != grafanaOpenModeExternalLink {
		return fmt.Errorf("Grafana 打开方式仅支持 external_link")
	}
	switch cfg.AccessMode {
	case grafanaAccessModeExternalLink, grafanaAccessModeDirect:
		if _, err := normalizeGrafanaExternalURL(cfg.ExternalURL); err != nil {
			return err
		}
	case grafanaAccessModeKubeAPI:
		if cfg.Namespace == "" || cfg.ServiceName == "" || cfg.ServicePort <= 0 {
			return fmt.Errorf("集群内 Service 方式必须填写 namespace、serviceName 和 servicePort")
		}
	default:
		return fmt.Errorf("不支持的 Grafana 接入方式: %s", cfg.AccessMode)
	}
	for resourceType, mapping := range cfg.DashboardMappings {
		if !isKnownGrafanaResourceType(resourceType) {
			return fmt.Errorf("不支持的 Dashboard 资源类型: %s", resourceType)
		}
		if strings.TrimSpace(mapping.UID) == "" || strings.TrimSpace(mapping.Slug) == "" {
			return fmt.Errorf("%s Dashboard 必须填写 UID 和 Slug", resourceType)
		}
		for semantic, variableName := range mapping.Variables {
			if !grafanaSafeIdentifierPattern.MatchString(semantic) || !grafanaSafeIdentifierPattern.MatchString(variableName) {
				return fmt.Errorf("Dashboard 变量名只能使用字母、数字和下划线")
			}
		}
	}
	return nil
}

func grafanaConfigErrorCode(err error) string {
	if errors.Is(err, errGrafanaBackendProxyDisabled) {
		return errorCodeGrafanaProxyDisabled
	}
	return errorCodeGrafanaURLBlocked
}

func normalizeGrafanaExternalURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, fmt.Errorf("Grafana 外部 URL 不能为空")
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return nil, fmt.Errorf("Grafana 外部 URL 格式不正确")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, fmt.Errorf("Grafana 外部 URL 仅支持 http / https")
	}
	if parsed.User != nil {
		return nil, fmt.Errorf("Grafana 外部 URL 不允许携带用户名、密码或 token")
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return nil, fmt.Errorf("Grafana 外部 URL 不允许使用 localhost")
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
			return nil, fmt.Errorf("Grafana 外部 URL 不允许使用本机、链路本地或未指定地址")
		}
		if ip4 := ip.To4(); ip4 != nil && ip4[0] == 169 && ip4[1] == 254 {
			return nil, fmt.Errorf("Grafana 外部 URL 不允许访问云元数据地址")
		}
	}
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed, nil
}

func (h *AddonHandler) probeGrafanaHealth(ctx context.Context, cfg grafanaAddonConfig) grafanaHealthStatus {
	testedAt := time.Now().Format(time.RFC3339)
	if cfg.AccessMode == grafanaAccessModeKubeAPI {
		return grafanaHealthStatus{Status: "service_only", Reachable: true, Message: "集群内 Service 已保存；第一批不启用后端代理访问 Grafana API", TestedAt: testedAt}
	}
	base, err := normalizeGrafanaExternalURL(cfg.ExternalURL)
	if err != nil {
		return grafanaHealthStatus{Status: "error", Message: err.Error(), TestedAt: testedAt}
	}
	healthURL := strings.TrimRight(base.String(), "/") + "/api/health"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, healthURL, nil)
	if err != nil {
		return grafanaHealthStatus{Status: "error", Message: err.Error(), TestedAt: testedAt}
	}
	client := &http.Client{
		Timeout: 6 * time.Second,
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
		return grafanaHealthStatus{Status: "unreachable", Message: err.Error(), TestedAt: testedAt}
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return grafanaHealthStatus{Status: "auth_required", Reachable: true, AuthRequired: true, HTTPStatus: resp.StatusCode, Message: "Grafana 可达，但需要登录或凭据", TestedAt: testedAt}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return grafanaHealthStatus{Status: "unreachable", Reachable: false, HTTPStatus: resp.StatusCode, Message: fmt.Sprintf("Grafana /api/health 返回 HTTP %d", resp.StatusCode), TestedAt: testedAt}
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var health struct {
		Database string `json:"database"`
		Version  string `json:"version"`
		Commit   string `json:"commit"`
	}
	_ = json.Unmarshal(body, &health)
	message := "Grafana /api/health 可访问"
	if health.Database != "" {
		message = "Grafana health: " + health.Database
	}
	return grafanaHealthStatus{Status: "ok", Reachable: true, HTTPStatus: resp.StatusCode, Version: health.Version, Message: message, TestedAt: testedAt}
}

func (h *AddonHandler) detectGrafanaServiceCandidates(ctx context.Context, clusterID, _ uint) ([]grafanaCandidateItem, error) {
	executor, err := h.resolveCapabilityReadOnlyExecutor(ctx, clusterID)
	if err != nil {
		return nil, err
	}
	clientset := executor.Kubernetes
	if clientset == nil {
		return nil, errors.New("Grafana read-only executor Kubernetes client is unavailable")
	}
	services, err := clientset.CoreV1().Services("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	candidates := make([]grafanaCandidateItem, 0)
	for _, svc := range services.Items {
		if !looksLikeGrafanaService(svc) {
			continue
		}
		for _, port := range svc.Spec.Ports {
			if !looksLikeGrafanaPort(port) {
				continue
			}
			endpoints := endpointCountForService(ctx, clientset, svc.Namespace, svc.Name)
			status := "Unavailable"
			message := "Service 暂无 Endpoint"
			if endpoints > 0 {
				status = "Available"
				message = fmt.Sprintf("%d 个 Endpoint", endpoints)
			}
			candidates = append(candidates, grafanaCandidateItem{
				Name:                  svc.Namespace + "/" + svc.Name,
				Namespace:             svc.Namespace,
				Service:               svc.Name,
				Port:                  port.Port,
				PortName:              port.Name,
				LogicalURL:            fmt.Sprintf("http://%s.%s.svc:%d", svc.Name, svc.Namespace, port.Port),
				RecommendedAccessMode: grafanaAccessModeKubeAPI,
				Available:             endpoints > 0,
				Status:                status,
				EndpointCount:         endpoints,
				Message:               message,
			})
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Available != candidates[j].Available {
			return candidates[i].Available
		}
		if candidates[i].EndpointCount != candidates[j].EndpointCount {
			return candidates[i].EndpointCount > candidates[j].EndpointCount
		}
		return candidates[i].Name < candidates[j].Name
	})
	return candidates, nil
}

func looksLikeGrafanaService(svc corev1.Service) bool {
	text := strings.ToLower(svc.Name)
	for key, value := range svc.Labels {
		text += " " + strings.ToLower(key) + "=" + strings.ToLower(value)
	}
	return strings.Contains(text, "grafana")
}

func looksLikeGrafanaPort(port corev1.ServicePort) bool {
	name := strings.ToLower(port.Name)
	return strings.Contains(name, "grafana") || strings.Contains(name, "http") || port.Port == 3000 || port.Port == 80 || port.Port == 443
}

func (h *AddonHandler) loadGrafanaAddonConfig(ctx context.Context, clusterID uint) (grafanaAddonConfig, *k8smodel.ClusterAddon, error) {
	cfg := defaultGrafanaConfig()
	var addon k8smodel.ClusterAddon
	err := h.db.WithContext(ctx).
		Where("cluster_id = ? AND addon_key = ? AND deleted_at IS NULL", clusterID, addonKeyGrafana).
		First(&addon).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return cfg, nil, nil
		}
		return cfg, nil, err
	}
	if strings.TrimSpace(addon.ConfigJSON) != "" {
		if err := json.Unmarshal([]byte(addon.ConfigJSON), &cfg); err != nil {
			return defaultGrafanaConfig(), nil, err
		}
		cfg = normalizeLoadedGrafanaConfig(cfg)
	}
	return cfg, &addon, nil
}

func normalizeLoadedGrafanaConfig(cfg grafanaAddonConfig) grafanaAddonConfig {
	defaults := defaultGrafanaConfig()
	if cfg.AccessMode == "" {
		cfg.AccessMode = defaults.AccessMode
	}
	if cfg.OpenMode == "" {
		cfg.OpenMode = defaults.OpenMode
	}
	if cfg.ServicePort == 0 {
		cfg.ServicePort = defaults.ServicePort
	}
	if cfg.Datasource.UID == "" {
		cfg.Datasource = defaults.Datasource
	}
	if len(cfg.DashboardMappings) == 0 {
		cfg.DashboardMappings = defaults.DashboardMappings
	}
	if cfg.Dashboards == nil {
		cfg.Dashboards = map[string]grafanaDashboardImportState{}
	}
	for key, mapping := range defaults.DashboardMappings {
		if _, ok := cfg.DashboardMappings[key]; !ok {
			cfg.DashboardMappings[key] = mapping
		}
	}
	return cfg
}

func (h *AddonHandler) persistGrafanaConfig(ctx context.Context, clusterID uint, userID uint, cfg grafanaAddonConfig) error {
	cfg = normalizeLoadedGrafanaConfig(cfg)
	configJSON, _ := json.Marshal(cfg)
	summaryJSON, _ := json.Marshal(grafanaSummaryJSON(cfg))
	componentJSON, _ := json.Marshal(map[string]string{"grafana": firstNonEmpty(cfg.Version, "external")})
	resourcesJSON, _ := json.Marshal([]any{})
	now := time.Now()
	status := addonStatusUnbound
	mode := addonModeNotConfigured
	if cfg.Bound {
		status = addonStatusBound
		mode = firstNonEmpty(cfg.OpenMode, addonModeExternalLink)
		if cfg.Health.Reachable || cfg.Health.AuthRequired {
			status = addonStatusReady
		}
		if cfg.Health.Status == "unreachable" || cfg.Health.Status == "error" {
			status = addonStatusDegraded
		}
	}
	namespace := cfg.Namespace
	version := cfg.Version
	var namespacePtr *string
	if namespace != "" {
		namespacePtr = &namespace
	}
	var versionPtr *string
	if version != "" {
		versionPtr = &version
	}
	var existing k8smodel.ClusterAddon
	err := h.db.WithContext(ctx).Where("cluster_id = ? AND addon_key = ?", clusterID, addonKeyGrafana).First(&existing).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return h.db.WithContext(ctx).Create(&k8smodel.ClusterAddon{
				ClusterID:             uint64(clusterID),
				AddonKey:              addonKeyGrafana,
				DisplayName:           addonNameGrafana,
				Mode:                  mode,
				Status:                status,
				Namespace:             namespacePtr,
				Version:               versionPtr,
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
	return h.db.WithContext(ctx).Model(&existing).Updates(map[string]any{
		"display_name":            addonNameGrafana,
		"mode":                    mode,
		"status":                  status,
		"namespace":               namespacePtr,
		"version":                 versionPtr,
		"component_versions_json": string(componentJSON),
		"config_json":             string(configJSON),
		"summary_json":            string(summaryJSON),
		"applied_resources_json":  string(resourcesJSON),
		"last_detected_at":        &now,
		"installed_by":            uint64(userID),
		"updated_at":              now,
	}).Error
}

func grafanaStatusFromConfig(cfg grafanaAddonConfig, candidates []grafanaCandidateItem) grafanaStatusResponse {
	status := addonStatusUnbound
	message := "当前集群尚未绑定 Grafana"
	capabilities := addonCapabilities{}
	if cfg.Bound {
		status = addonStatusBound
		message = "Grafana 已绑定"
		capabilities.Grafana = true
		if cfg.Health.Reachable || cfg.Health.AuthRequired {
			status = addonStatusReady
			message = firstNonEmpty(cfg.Health.Message, "Grafana 可用")
		}
		if cfg.Health.Status == "unreachable" || cfg.Health.Status == "error" {
			status = addonStatusDegraded
			message = firstNonEmpty(cfg.Health.Message, "Grafana 当前不可达")
		}
	}
	return grafanaStatusResponse{
		Bound:        cfg.Bound,
		Status:       status,
		Config:       cfg,
		Health:       cfg.Health,
		Capabilities: capabilities,
		Candidates:   candidates,
		Message:      message,
		UpdatedAt:    firstNonEmpty(cfg.UpdatedAt, cfg.LastTestedAt, time.Now().Format(time.RFC3339)),
	}
}

func grafanaSummaryJSON(cfg grafanaAddonConfig) map[string]any {
	dashboardStates := map[string]string{}
	for resourceType, mapping := range cfg.DashboardMappings {
		if strings.TrimSpace(mapping.UID) != "" && strings.TrimSpace(mapping.Slug) != "" {
			dashboardStates[resourceType] = "configured"
		} else {
			dashboardStates[resourceType] = "missing"
		}
	}
	importStates := map[string]string{}
	for key, state := range cfg.Dashboards {
		importStates[key] = state.Status
	}
	return map[string]any{
		"grafana":          firstNonEmpty(cfg.Health.Status, "unbound"),
		"openMode":         cfg.OpenMode,
		"health":           cfg.Health.Status,
		"version":          cfg.Version,
		"datasource":       firstNonEmpty(cfg.Datasource.Status, "unknown"),
		"dashboards":       dashboardStates,
		"dashboardImports": importStates,
		"browserReachable": cfg.ExternalURL != "",
		"lastError":        cfg.Health.Message,
	}
}

func grafanaProviderText(cfg grafanaAddonConfig) string {
	if cfg.AccessMode == grafanaAccessModeKubeAPI && cfg.Namespace != "" && cfg.ServiceName != "" {
		return fmt.Sprintf("%s/%s:%d", cfg.Namespace, cfg.ServiceName, cfg.ServicePort)
	}
	return cfg.ExternalURL
}

func grafanaLinkUnsupported(errorCode, message, fallbackURL string) gin.H {
	return gin.H{
		"supported":   false,
		"errorCode":   errorCode,
		"message":     message,
		"fallbackUrl": fallbackURL,
	}
}

func (h *AddonHandler) grafanaVariableValues(ctx context.Context, clusterID uint, resourceType string, c *gin.Context) map[string]string {
	clusterName := "cluster-" + strconv.Itoa(int(clusterID))
	if cluster, err := h.clusterService.GetCluster(ctx, clusterID); err == nil && cluster != nil {
		clusterName = firstNonEmpty(cluster.Alias, cluster.Name, clusterName)
	}
	values := map[string]string{
		"datasource": firstNonEmpty(c.Query("datasource"), "prometheus"),
		"cluster":    firstNonEmpty(c.Query("cluster"), clusterName),
		"namespace":  c.Query("namespace"),
		"node":       c.Query("name"),
		"pod":        c.Query("name"),
		"kind":       c.Query("kind"),
		"workload":   c.Query("name"),
	}
	if resourceType == "node" {
		values["node"] = c.Query("name")
	}
	return values
}

func applyGrafanaTimeRange(query url.Values, rangeKey string) {
	switch rangeKey {
	case "24h":
		query.Set("from", "now-24h")
	case "7d":
		query.Set("from", "now-7d")
	case "15d":
		query.Set("from", "now-15d")
	default:
		query.Set("from", "now-1h")
	}
	query.Set("to", "now")
}

func sanitizeGrafanaDatasource(in grafanaDatasourceConfig) grafanaDatasourceConfig {
	defaults := defaultGrafanaConfig().Datasource
	uid := strings.TrimSpace(in.UID)
	if uid == "" {
		uid = defaults.UID
	}
	return grafanaDatasourceConfig{
		UID:    limitString(uid, 120),
		Name:   limitString(firstNonEmpty(strings.TrimSpace(in.Name), "Prometheus"), 120),
		Type:   limitString(firstNonEmpty(strings.TrimSpace(in.Type), "prometheus"), 80),
		Status: limitString(firstNonEmpty(strings.TrimSpace(in.Status), "unknown"), 80),
		URL:    limitString(strings.TrimRight(strings.TrimSpace(in.URL), "/"), 300),
	}
}

func sanitizeGrafanaMappings(in map[string]grafanaDashboardMapping) map[string]grafanaDashboardMapping {
	defaults := defaultGrafanaDashboardMappings()
	out := make(map[string]grafanaDashboardMapping, len(defaults))
	for key, value := range defaults {
		out[key] = value
	}
	for resourceType, mapping := range in {
		resourceType = strings.TrimSpace(resourceType)
		if !isKnownGrafanaResourceType(resourceType) {
			continue
		}
		vars := map[string]string{}
		for semantic, variableName := range mapping.Variables {
			semantic = strings.TrimSpace(semantic)
			variableName = strings.TrimSpace(variableName)
			if grafanaSafeIdentifierPattern.MatchString(semantic) && grafanaSafeIdentifierPattern.MatchString(variableName) {
				vars[semantic] = variableName
			}
		}
		if len(vars) == 0 {
			vars = defaults[resourceType].Variables
		}
		out[resourceType] = grafanaDashboardMapping{
			UID:       limitString(strings.TrimSpace(mapping.UID), 160),
			Slug:      limitString(strings.TrimSpace(mapping.Slug), 160),
			Variables: vars,
		}
	}
	return out
}

func sanitizeGrafanaServicePath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" || path == "/" {
		return ""
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return strings.TrimRight(path, "/")
}

func isKnownGrafanaResourceType(resourceType string) bool {
	switch resourceType {
	case "cluster", "node", "pod", "workload":
		return true
	default:
		return false
	}
}

func limitString(value string, max int) string {
	if len(value) <= max {
		return value
	}
	return value[:max]
}
