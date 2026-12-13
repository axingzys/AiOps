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
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	appsv1 "k8s.io/api/apps/v1"
	authv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	yamlutil "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/restmapper"
	"sigs.k8s.io/yaml"

	k8smodel "github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

const (
	trafficGatewayManagedFieldManager = "opshub-traffic-gateway-managed"
	trafficGatewayGatewayAPIVersion   = "v1.5.1"

	trafficGatewayManagedViewPermission      = "traffic-gateway:managed:view"
	trafficGatewayManagedPlanPermission      = "traffic-gateway:managed:plan"
	trafficGatewayManagedDryRunPermission    = "traffic-gateway:managed:dry-run"
	trafficGatewayManagedInstallPermission   = "traffic-gateway:managed:install"
	trafficGatewayManagedUpgradePermission   = "traffic-gateway:managed:upgrade"
	trafficGatewayManagedUninstallPermission = "traffic-gateway:managed:uninstall"
	trafficGatewayManagedRollbackPermission  = "traffic-gateway:managed:rollback"
)

type trafficGatewayManagedRequest struct {
	ControllerType        string            `json:"controllerType"`
	InstallMode           string            `json:"installMode"`
	Namespace             string            `json:"namespace"`
	ReleaseName           string            `json:"releaseName"`
	ServiceType           string            `json:"serviceType"`
	ServiceAnnotations    map[string]string `json:"serviceAnnotations"`
	GatewayAPICRDStrategy string            `json:"gatewayApiCrdStrategy"`
	CreateGatewayClass    *bool             `json:"createGatewayClass"`
	GatewayClassName      string            `json:"gatewayClassName"`
	CreateDefaultGateway  bool              `json:"createDefaultGateway"`
	GatewayNamespace      string            `json:"gatewayNamespace"`
	GatewayName           string            `json:"gatewayName"`
	GatewayTLSSecret      string            `json:"gatewayTlsSecret"`
	IngressClassName      string            `json:"ingressClassName"`
	IngressClassDefault   bool              `json:"ingressClassDefault"`
	Metrics               *bool             `json:"metrics"`
	AccessLog             *bool             `json:"accessLog"`
	Dashboard             bool              `json:"dashboard"`
	Resources             map[string]any    `json:"resources"`
	NodeSelector          map[string]string `json:"nodeSelector"`
	Tolerations           []map[string]any  `json:"tolerations"`
	Affinity              map[string]any    `json:"affinity"`
	IdempotencyKey        string            `json:"idempotencyKey"`
	ConfirmText           string            `json:"confirmText"`
}

type trafficGatewayManagedChart struct {
	Repo    string `json:"repo"`
	Name    string `json:"name"`
	Version string `json:"version"`
}

type trafficGatewayManagedFeatures struct {
	GatewayAPIProvider bool `json:"gatewayApiProvider"`
	IngressProvider    bool `json:"ingressProvider"`
	Metrics            bool `json:"metrics"`
	AccessLog          bool `json:"accessLog"`
	Dashboard          bool `json:"dashboard"`
}

type trafficGatewayManagedControllerItem struct {
	ID              uint64                        `json:"id,omitempty"`
	ControllerType  string                        `json:"controllerType"`
	InstallMode     string                        `json:"installMode"`
	Namespace       string                        `json:"namespace"`
	ReleaseName     string                        `json:"releaseName"`
	Chart           trafficGatewayManagedChart    `json:"chart"`
	Features        trafficGatewayManagedFeatures `json:"features"`
	ManagedByOpsHub bool                          `json:"managedByOpsHub"`
	Status          string                        `json:"status"`
	Health          string                        `json:"health"`
	GatewayClass    string                        `json:"gatewayClass,omitempty"`
	IngressClass    string                        `json:"ingressClass,omitempty"`
	ServiceRef      string                        `json:"serviceRef,omitempty"`
	LastTaskID      string                        `json:"lastTaskId,omitempty"`
	InstalledBy     uint64                        `json:"installedBy,omitempty"`
	CreatedAt       string                        `json:"createdAt,omitempty"`
	UpdatedAt       string                        `json:"updatedAt,omitempty"`
}

type trafficGatewayManagedCapabilities struct {
	Permissions []string                              `json:"permissions"`
	Installers  []trafficGatewayManagedInstallerBrief `json:"installers"`
	GatewayAPI  trafficGatewayManagedGatewayAPICaps   `json:"gatewayApi"`
}

type trafficGatewayManagedGatewayAPICaps struct {
	DefaultVersion string   `json:"defaultVersion"`
	Strategies     []string `json:"strategies"`
}

type trafficGatewayManagedInstallerBrief struct {
	ControllerType   string                     `json:"controllerType"`
	Name             string                     `json:"name"`
	Chart            trafficGatewayManagedChart `json:"chart"`
	DefaultMode      string                     `json:"defaultMode"`
	Modes            []string                   `json:"modes"`
	Description      string                     `json:"description"`
	Warnings         []string                   `json:"warnings,omitempty"`
	PlanEnabled      bool                       `json:"planEnabled"`
	DryRunEnabled    bool                       `json:"dryRunEnabled"`
	InstallEnabled   bool                       `json:"installEnabled"`
	UninstallEnabled bool                       `json:"uninstallEnabled"`
	Adapter          string                     `json:"adapter"`
	DisabledReason   string                     `json:"disabledReason,omitempty"`
	SupportedModes   []string                   `json:"supportedModes"`
	Notes            []string                   `json:"notes,omitempty"`
}

type trafficGatewayManagedPreflightResponse struct {
	Result      string                                `json:"result"`
	Checks      []trafficGatewayManagedPreflightCheck `json:"checks"`
	Permissions map[string]bool                       `json:"permissions"`
	GeneratedAt string                                `json:"generatedAt"`
}

type trafficGatewayManagedPreflightCheck struct {
	ID       string   `json:"id"`
	Severity string   `json:"severity"`
	Blocking bool     `json:"blocking"`
	Message  string   `json:"message"`
	Evidence []string `json:"evidence,omitempty"`
}

type trafficGatewayManagedResourcePlan struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name"`
	Action    string `json:"action"`
	Managed   bool   `json:"managed"`
	Message   string `json:"message,omitempty"`
}

type trafficGatewayManagedPlanResponse struct {
	PlanID           string                              `json:"planId"`
	ControllerType   string                              `json:"controllerType"`
	Mode             string                              `json:"mode"`
	Namespace        string                              `json:"namespace"`
	ReleaseName      string                              `json:"releaseName"`
	Chart            trafficGatewayManagedChart          `json:"chart"`
	Steps            []trafficGatewayManagedPlanStep     `json:"steps"`
	Warnings         []string                            `json:"warnings"`
	ValuesYAML       string                              `json:"valuesYaml"`
	ManifestsPreview string                              `json:"manifestsPreview"`
	Resources        []trafficGatewayManagedResourcePlan `json:"resources"`
	Features         trafficGatewayManagedFeatures       `json:"features"`
	GeneratedAt      string                              `json:"generatedAt"`
}

type trafficGatewayManagedPlanStep struct {
	Order  int    `json:"order"`
	Action string `json:"action"`
	Target string `json:"target"`
}

type trafficGatewayManagedDryRunResponse struct {
	PlanID           string                              `json:"planId"`
	Result           string                              `json:"result"`
	Resources        []trafficGatewayManagedResourcePlan `json:"resources"`
	Warnings         []string                            `json:"warnings"`
	PermissionErrors []string                            `json:"permissionErrors"`
	Conflicts        []string                            `json:"conflicts"`
	ManifestsPreview string                              `json:"manifestsPreview"`
	GeneratedAt      string                              `json:"generatedAt"`
}

type trafficGatewayManagedInstaller struct {
	ControllerType   string
	Name             string
	Chart            trafficGatewayManagedChart
	DefaultMode      string
	Modes            []string
	Description      string
	Warnings         []string
	Notes            []string
	ControllerName   string
	Image            string
	ServiceName      string
	ContainerPorts   map[string]int
	PlanEnabled      bool
	DryRunEnabled    bool
	InstallEnabled   bool
	UninstallEnabled bool
	Adapter          string
	DisabledReason   string
}

type trafficGatewayChartAdapter interface {
	ControllerType() string
	Validate(trafficGatewayManagedRequest) error
	BuildValues(trafficGatewayManagedRequest) (map[string]any, error)
	Render(trafficGatewayManagedRequest, map[string]any) (string, error)
	Verify(context.Context, *AddonHandler, uint, uint, trafficGatewayManagedRequest) error
	Redact(map[string]any) map[string]any
}

type trafficGatewayEmbeddedChartAdapter struct {
	installer trafficGatewayManagedInstaller
}

func trafficGatewayManagedAdapter(controllerType string) (trafficGatewayChartAdapter, bool) {
	installer, ok := trafficGatewayManagedInstallers()[controllerType]
	if !ok {
		return nil, false
	}
	return trafficGatewayEmbeddedChartAdapter{installer: installer}, true
}

func (a trafficGatewayEmbeddedChartAdapter) ControllerType() string {
	return a.installer.ControllerType
}

func (a trafficGatewayEmbeddedChartAdapter) Validate(req trafficGatewayManagedRequest) error {
	if !containsString(a.installer.Modes, req.InstallMode) {
		return fmt.Errorf("%s 不支持安装模式 %s", a.installer.Name, req.InstallMode)
	}
	if req.ControllerType == "kong" && req.Dashboard {
		return fmt.Errorf("Kong 托管安装不支持通过 dashboard 开关暴露 Admin API")
	}
	return nil
}

func (a trafficGatewayEmbeddedChartAdapter) BuildValues(req trafficGatewayManagedRequest) (map[string]any, error) {
	return buildTrafficGatewayManagedValues(req, a.installer), nil
}

func (a trafficGatewayEmbeddedChartAdapter) Render(req trafficGatewayManagedRequest, values map[string]any) (string, error) {
	return renderTrafficGatewayManagedChart(a.installer, req, values)
}

func (a trafficGatewayEmbeddedChartAdapter) Verify(ctx context.Context, h *AddonHandler, clusterID uint, userID uint, req trafficGatewayManagedRequest) error {
	return h.verifyTrafficGatewayManagedController(ctx, clusterID, userID, req)
}

func (a trafficGatewayEmbeddedChartAdapter) Redact(values map[string]any) map[string]any {
	return redactTrafficGatewayManagedValues(values)
}

func trafficGatewayManagedInstallers() map[string]trafficGatewayManagedInstaller {
	return map[string]trafficGatewayManagedInstaller{
		"traefik": {
			ControllerType:   "traefik",
			Name:             "Traefik",
			Chart:            trafficGatewayManagedChart{Repo: "https://traefik.github.io/charts", Name: "traefik", Version: "37.4.0"},
			DefaultMode:      "gateway-api-only",
			Modes:            []string{"gateway-api-only", "ingress-compatible", "dual-stack"},
			Description:      "轻量通用入口 Controller，适合 Gateway API 新入口和 Ingress 兼容治理。",
			Notes:            []string{"默认不接管 classless Ingress。", "dashboard 默认不外部暴露。"},
			ControllerName:   "traefik.io/gateway-controller",
			Image:            "traefik:v3.6.2",
			ServiceName:      "traefik",
			ContainerPorts:   map[string]int{"web": 8000, "websecure": 8443, "metrics": 9100},
			PlanEnabled:      true,
			DryRunEnabled:    true,
			InstallEnabled:   true,
			UninstallEnabled: true,
			Adapter:          "traefik",
		},
		"haproxy": {
			ControllerType:   "haproxy",
			Name:             "HAProxy Kubernetes Ingress Controller",
			Chart:            trafficGatewayManagedChart{Repo: "https://haproxytech.github.io/helm-charts", Name: "kubernetes-ingress", Version: "1.44.0"},
			DefaultMode:      "ingress-compatible",
			Modes:            []string{"ingress-compatible", "dual-stack", "gateway-api-only"},
			Description:      "适合传统 Ingress 入口和高性能负载均衡场景。",
			Notes:            []string{"默认不接管 classless Ingress。", "不修改已有 IngressClass。"},
			ControllerName:   "haproxy.org/gateway-controller",
			Image:            "haproxytech/kubernetes-ingress:3.1.0-rc1",
			ServiceName:      "haproxy-ingress",
			ContainerPorts:   map[string]int{"http": 8080, "https": 8443, "metrics": 1024},
			PlanEnabled:      true,
			DryRunEnabled:    true,
			InstallEnabled:   true,
			UninstallEnabled: true,
			Adapter:          "haproxy",
		},
		"kong": {
			ControllerType:   "kong",
			Name:             "Kong Gateway",
			Chart:            trafficGatewayManagedChart{Repo: "https://charts.konghq.com", Name: "ingress", Version: "0.21.0"},
			DefaultMode:      "api-gateway",
			Modes:            []string{"api-gateway", "ingress-compatible", "dual-stack"},
			Description:      "API Gateway 型 Controller，适合鉴权、限流、插件治理等场景。",
			Warnings:         []string{"Kong 作为普通入口 Controller 使用时复杂度高于 Traefik / HAProxy。", "默认不外部暴露 Admin API。"},
			Notes:            []string{"不创建 KongPlugin / KongConsumer。", "不读取或输出 Secret 内容。", "Admin API 仅绑定 Pod 内 localhost。"},
			ControllerName:   "konghq.com/kic-gateway-controller",
			Image:            "kong/kubernetes-ingress-controller:3.5",
			ServiceName:      "kong-proxy",
			ContainerPorts:   map[string]int{"proxy": 8000, "proxy-ssl": 8443, "metrics": 10255},
			PlanEnabled:      true,
			DryRunEnabled:    true,
			InstallEnabled:   true,
			UninstallEnabled: true,
			Adapter:          "kong",
		},
	}
}

func (h *AddonHandler) ListTrafficGatewayManagedControllers(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "id")
	if !ok {
		return
	}
	if _, ok := GetCurrentUserID(c); !ok {
		return
	}
	_ = h.ensureTrafficGatewayManagedTables(c.Request.Context())
	var records []k8smodel.TrafficGatewayManagedController
	query := h.db.WithContext(c.Request.Context()).Where("cluster_id = ?", clusterID)
	if strings.ToLower(c.Query("includeNotInstalled")) != "true" {
		query = query.Where("COALESCE(status, '') <> ?", "NotInstalled")
	}
	_ = query.Order("updated_at DESC").Find(&records).Error
	items := make([]trafficGatewayManagedControllerItem, 0, len(records))
	for _, record := range records {
		if !trafficGatewayManagedControllerVisible(record, strings.ToLower(c.Query("includeNotInstalled")) == "true") {
			continue
		}
		items = append(items, trafficGatewayManagedControllerFromModel(record))
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": gin.H{"items": items, "total": len(items)}})
}

func trafficGatewayManagedControllerVisible(record k8smodel.TrafficGatewayManagedController, includeNotInstalled bool) bool {
	return includeNotInstalled || record.Status != "NotInstalled"
}

func (h *AddonHandler) GetTrafficGatewayManagedCapabilities(c *gin.Context) {
	if _, ok := parseClusterIDParam(c, "id"); !ok {
		return
	}
	if _, ok := GetCurrentUserID(c); !ok {
		return
	}
	installers := trafficGatewayManagedInstallers()
	briefs := make([]trafficGatewayManagedInstallerBrief, 0, len(installers))
	for _, installer := range installers {
		briefs = append(briefs, installer.brief())
	}
	sort.Slice(briefs, func(i, j int) bool { return briefs[i].ControllerType < briefs[j].ControllerType })
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": trafficGatewayManagedCapabilities{
		Permissions: []string{
			trafficGatewayManagedViewPermission,
			trafficGatewayManagedPlanPermission,
			trafficGatewayManagedDryRunPermission,
			trafficGatewayManagedInstallPermission,
			trafficGatewayManagedUpgradePermission,
			trafficGatewayManagedUninstallPermission,
			trafficGatewayManagedRollbackPermission,
		},
		Installers: briefs,
		GatewayAPI: trafficGatewayManagedGatewayAPICaps{
			DefaultVersion: trafficGatewayGatewayAPIVersion,
			Strategies:     []string{"UseExisting", "InstallStandard", "Skip"},
		},
	}})
}

func (h *AddonHandler) PreflightTrafficGatewayManaged(c *gin.Context) {
	if rejectP0ManagedAddonMutation(c) {
		return
	}
	clusterID, userID, req, ok := h.bindTrafficGatewayManagedRequest(c, false)
	if !ok {
		return
	}
	resp, err := h.trafficGatewayManagedPreflight(c.Request.Context(), clusterID, userID, req)
	if err != nil {
		if (&ResourceHandler{clusterService: h.clusterService}).handleGetClientsetError(c, err) {
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "托管安装预检失败: " + err.Error()})
		return
	}
	h.recordTrafficGatewayAudit(c, clusterID, "managed_preflight", 0, "", "", "success", "", req)
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": resp})
}

func (h *AddonHandler) PlanTrafficGatewayManaged(c *gin.Context) {
	if rejectP0ManagedAddonMutation(c) {
		return
	}
	clusterID, userID, req, ok := h.bindTrafficGatewayManagedRequest(c, false)
	if !ok {
		return
	}
	plan, err := h.buildTrafficGatewayManagedPlan(c.Request.Context(), clusterID, userID, req)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": err.Error()})
		h.recordTrafficGatewayAudit(c, clusterID, "managed_plan", 0, "", "", "failed", err.Error(), req)
		return
	}
	h.recordTrafficGatewayAudit(c, clusterID, "managed_plan", 0, "", "", "success", "", req)
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": plan})
}

func (h *AddonHandler) DryRunTrafficGatewayManaged(c *gin.Context) {
	if rejectP0ManagedAddonMutation(c) {
		return
	}
	clusterID, userID, req, ok := h.bindTrafficGatewayManagedRequest(c, false)
	if !ok {
		return
	}
	resp, err := h.dryRunTrafficGatewayManaged(c.Request.Context(), clusterID, userID, req)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": err.Error()})
		h.recordTrafficGatewayAudit(c, clusterID, "managed_dry_run", 0, "", "", "failed", err.Error(), req)
		return
	}
	h.recordTrafficGatewayAudit(c, clusterID, "managed_dry_run", 0, "", "", resp.Result, trafficGatewayManagedDryRunAuditMessage(resp), req)
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": resp})
}

func (h *AddonHandler) InstallTrafficGatewayManaged(c *gin.Context) {
	if rejectP0ManagedAddonMutation(c) {
		return
	}
	if !RequireAdmin(c, h.db) {
		return
	}
	clusterID, userID, req, ok := h.bindTrafficGatewayManagedRequest(c, false)
	if !ok {
		return
	}
	if !trafficGatewayManagedInstallEnabled(req.ControllerType) {
		message := trafficGatewayManagedInstallDisabledMessage(req.ControllerType)
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "errorCode": "TRAFFIC_GATEWAY_INSTALL_NOT_ENABLED", "message": message})
		h.recordTrafficGatewayAudit(c, clusterID, "managed_install", 0, "", "", "blocked", message, req)
		return
	}
	task, reused, err := h.createAddonTask(c.Request.Context(), clusterID, userID, addonKeyTrafficGateway, "managed_install", req.IdempotencyKey, trafficGatewayManagedTaskSteps("install"))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "创建安装任务失败: " + err.Error()})
		return
	}
	if !reused && task.Status == "Pending" {
		go h.runTrafficGatewayManagedInstallTask(uint(clusterID), userID, task.ID, req, false)
	}
	h.recordTrafficGatewayAudit(c, clusterID, "managed_install", task.ID, "", "", "created", "", req)
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": h.addonTaskResponse(task)})
}

func (h *AddonHandler) UpgradeTrafficGatewayManaged(c *gin.Context) {
	if rejectP0ManagedAddonMutation(c) {
		return
	}
	if !RequireAdmin(c, h.db) {
		return
	}
	clusterID, userID, req, ok := h.bindTrafficGatewayManagedRequest(c, false)
	if !ok {
		return
	}
	if !trafficGatewayManagedInstallEnabled(req.ControllerType) {
		message := trafficGatewayManagedInstallDisabledMessage(req.ControllerType)
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "errorCode": "TRAFFIC_GATEWAY_INSTALL_NOT_ENABLED", "message": message})
		h.recordTrafficGatewayAudit(c, clusterID, "managed_upgrade", 0, "", "", "blocked", message, req)
		return
	}
	task, reused, err := h.createAddonTask(c.Request.Context(), clusterID, userID, addonKeyTrafficGateway, "managed_upgrade", req.IdempotencyKey, trafficGatewayManagedTaskSteps("upgrade"))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "创建升级任务失败: " + err.Error()})
		return
	}
	if !reused && task.Status == "Pending" {
		go h.runTrafficGatewayManagedInstallTask(uint(clusterID), userID, task.ID, req, true)
	}
	h.recordTrafficGatewayAudit(c, clusterID, "managed_upgrade", task.ID, "", "", "created", "", req)
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": h.addonTaskResponse(task)})
}

func (h *AddonHandler) UninstallTrafficGatewayManaged(c *gin.Context) {
	if rejectP0ManagedAddonMutation(c) {
		return
	}
	if !RequireAdmin(c, h.db) {
		return
	}
	clusterID, userID, req, ok := h.bindTrafficGatewayManagedRequest(c, true)
	if !ok {
		return
	}
	if strings.TrimSpace(req.ConfirmText) != strings.TrimSpace(req.ReleaseName) {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "errorCode": "CONFIRM_TEXT_REQUIRED", "message": "请输入 releaseName 确认卸载"})
		return
	}
	if record, err := h.loadTrafficGatewayManagedController(c.Request.Context(), clusterID, req.ControllerType); err == nil && record.Status == "NotInstalled" {
		task, _, createErr := h.createAddonTask(c.Request.Context(), clusterID, userID, addonKeyTrafficGateway, "managed_uninstall", req.IdempotencyKey, trafficGatewayManagedTaskSteps("uninstall"))
		if createErr != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "创建卸载任务失败: " + createErr.Error()})
			return
		}
		h.markTaskRunning(c.Request.Context(), task, "validate", 20, "Controller 已卸载，无需重复卸载")
		h.updateAddonTaskStep(c.Request.Context(), task, "delete", "succeeded", "没有需要删除的托管资源", 80)
		if err := h.clearTrafficGatewayManagedRuntimeFields(c.Request.Context(), &record, task.TaskID); err != nil {
			h.failAddonTask(c.Request.Context(), task, "保存卸载状态失败: "+err.Error())
			c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "保存卸载状态失败: " + err.Error()})
			return
		}
		h.updateAddonTaskStep(c.Request.Context(), task, "persist", "succeeded", "卸载状态已清理", 100)
		h.finishAddonTask(c.Request.Context(), task, "Succeeded", "")
		h.recordTrafficGatewayAudit(c, clusterID, "managed_uninstall", task.ID, "", "", "success", "Controller 已卸载，无需重复卸载", req)
		c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": h.addonTaskResponse(task)})
		return
	}
	if err := h.validateTrafficGatewayManagedUninstall(c.Request.Context(), clusterID, userID, req); err != nil {
		c.JSON(http.StatusConflict, gin.H{"code": http.StatusConflict, "errorCode": "TRAFFIC_GATEWAY_UNINSTALL_BLOCKED", "message": err.Error()})
		h.recordTrafficGatewayAudit(c, clusterID, "managed_uninstall", 0, "", "", "blocked", err.Error(), req)
		return
	}
	task, reused, err := h.createAddonTask(c.Request.Context(), clusterID, userID, addonKeyTrafficGateway, "managed_uninstall", req.IdempotencyKey, trafficGatewayManagedTaskSteps("uninstall"))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "创建卸载任务失败: " + err.Error()})
		return
	}
	if !reused && task.Status == "Pending" {
		go h.runTrafficGatewayManagedUninstallTask(uint(clusterID), userID, task.ID, req)
	}
	h.recordTrafficGatewayAudit(c, clusterID, "managed_uninstall", task.ID, "", "", "created", "", req)
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": h.addonTaskResponse(task)})
}

func (h *AddonHandler) RollbackTrafficGatewayManaged(c *gin.Context) {
	if rejectP0ManagedAddonMutation(c) {
		return
	}
	if !RequireAdmin(c, h.db) {
		return
	}
	clusterID, userID, req, ok := h.bindTrafficGatewayManagedRequest(c, true)
	if !ok {
		return
	}
	record, err := h.loadTrafficGatewayManagedController(c.Request.Context(), clusterID, req.ControllerType)
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"code": http.StatusConflict, "message": err.Error()})
		return
	}
	req.InstallMode = record.InstallMode
	req.Namespace = record.Namespace
	req.ReleaseName = record.ReleaseName
	req.GatewayClassName = record.GatewayClass
	req.IngressClassName = record.IngressClass
	task, reused, err := h.createAddonTask(c.Request.Context(), clusterID, userID, addonKeyTrafficGateway, "managed_rollback", req.IdempotencyKey, trafficGatewayManagedTaskSteps("rollback"))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "创建回滚任务失败: " + err.Error()})
		return
	}
	if !reused && task.Status == "Pending" {
		go h.runTrafficGatewayManagedInstallTask(uint(clusterID), userID, task.ID, req, true)
	}
	h.recordTrafficGatewayAudit(c, clusterID, "managed_rollback", task.ID, "", "", "created", "", req)
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": h.addonTaskResponse(task)})
}

func (h *AddonHandler) GetTrafficGatewayManagedTask(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "id")
	if !ok {
		return
	}
	taskID := c.Param("taskId")
	if taskID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "任务ID不能为空"})
		return
	}
	var task k8smodel.ClusterAddonTask
	err := h.db.WithContext(c.Request.Context()).
		Where("cluster_id = ? AND addon_key = ? AND task_id = ?", clusterID, addonKeyTrafficGateway, taskID).
		First(&task).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"code": 404, "message": "任务不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "查询任务失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": h.addonTaskResponse(&task)})
}

func (h *AddonHandler) bindTrafficGatewayManagedRequest(c *gin.Context, allowEmptyBody bool) (uint, uint, trafficGatewayManagedRequest, bool) {
	clusterID, ok := parseClusterIDParam(c, "id")
	if !ok {
		return 0, 0, trafficGatewayManagedRequest{}, false
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return 0, 0, trafficGatewayManagedRequest{}, false
	}
	var req trafficGatewayManagedRequest
	if c.Request.Body != nil {
		if err := c.ShouldBindJSON(&req); err != nil && !allowEmptyBody {
			c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "请求体无效: " + err.Error()})
			return 0, 0, req, false
		}
	}
	req = normalizeTrafficGatewayManagedRequest(req)
	if _, ok := trafficGatewayManagedInstallers()[req.ControllerType]; !ok {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "不支持的 Controller 类型: " + req.ControllerType})
		return 0, 0, req, false
	}
	return clusterID, userID, req, true
}

func normalizeTrafficGatewayManagedRequest(req trafficGatewayManagedRequest) trafficGatewayManagedRequest {
	req.ControllerType = strings.ToLower(strings.TrimSpace(req.ControllerType))
	if req.ControllerType == "" {
		req.ControllerType = "traefik"
	}
	installers := trafficGatewayManagedInstallers()
	installer, ok := installers[req.ControllerType]
	if !ok {
		return req
	}
	req.InstallMode = strings.ToLower(strings.TrimSpace(req.InstallMode))
	if req.InstallMode == "" {
		req.InstallMode = installer.DefaultMode
	}
	if !containsString(installer.Modes, req.InstallMode) {
		req.InstallMode = installer.DefaultMode
	}
	req.Namespace = strings.TrimSpace(req.Namespace)
	if req.Namespace == "" {
		req.Namespace = defaultTrafficGatewayManagedNamespace(req.ControllerType)
	}
	req.ReleaseName = strings.TrimSpace(req.ReleaseName)
	if req.ReleaseName == "" {
		req.ReleaseName = "opshub-" + req.ControllerType
	}
	req.ServiceType = strings.TrimSpace(req.ServiceType)
	if req.ServiceType == "" {
		req.ServiceType = string(corev1.ServiceTypeLoadBalancer)
	}
	req.GatewayAPICRDStrategy = strings.TrimSpace(req.GatewayAPICRDStrategy)
	if req.GatewayAPICRDStrategy == "" {
		if trafficGatewayManagedModeGateway(req.InstallMode) {
			req.GatewayAPICRDStrategy = "UseExisting"
		} else {
			req.GatewayAPICRDStrategy = "Skip"
		}
	}
	if req.CreateGatewayClass == nil {
		v := trafficGatewayManagedModeGateway(req.InstallMode)
		req.CreateGatewayClass = &v
	}
	req.GatewayClassName = strings.TrimSpace(req.GatewayClassName)
	if req.GatewayClassName == "" {
		req.GatewayClassName = req.ReleaseName
	}
	req.GatewayNamespace = strings.TrimSpace(req.GatewayNamespace)
	if req.GatewayNamespace == "" {
		req.GatewayNamespace = "traffic-gateway-system"
	}
	req.GatewayName = strings.TrimSpace(req.GatewayName)
	if req.GatewayName == "" {
		req.GatewayName = "opshub-default"
	}
	req.IngressClassName = strings.TrimSpace(req.IngressClassName)
	if req.IngressClassName == "" {
		req.IngressClassName = req.ReleaseName
	}
	if req.Metrics == nil {
		v := true
		req.Metrics = &v
	}
	if req.AccessLog == nil {
		v := true
		req.AccessLog = &v
	}
	if req.ServiceAnnotations == nil {
		req.ServiceAnnotations = map[string]string{}
	}
	if req.NodeSelector == nil {
		req.NodeSelector = map[string]string{}
	}
	return req
}

func defaultTrafficGatewayManagedNamespace(controllerType string) string {
	switch controllerType {
	case "traefik":
		return "traefik"
	case "haproxy":
		return "haproxy-controller"
	case "kong":
		return "kong"
	default:
		return "traffic-gateway-system"
	}
}

func trafficGatewayManagedModeGateway(mode string) bool {
	return mode == "gateway-api-only" || mode == "dual-stack" || mode == "api-gateway"
}

func trafficGatewayManagedModeIngress(mode string) bool {
	return mode == "ingress-compatible" || mode == "dual-stack" || mode == "api-gateway"
}

func trafficGatewayManagedInstallEnabled(controllerType string) bool {
	installer, ok := trafficGatewayManagedInstallers()[controllerType]
	return ok && installer.InstallEnabled
}

func trafficGatewayManagedInstallDisabledMessage(controllerType string) string {
	installer, ok := trafficGatewayManagedInstallers()[controllerType]
	name := controllerType
	if ok {
		name = installer.Name
		if installer.DisabledReason != "" {
			return installer.DisabledReason
		}
	}
	return name + " 托管安装暂未开放。"
}

func trafficGatewayManagedCreateGatewayClass(req trafficGatewayManagedRequest) bool {
	return req.CreateGatewayClass != nil && *req.CreateGatewayClass
}

func trafficGatewayManagedRequestsGatewayResources(req trafficGatewayManagedRequest) bool {
	return trafficGatewayManagedCreateGatewayClass(req) || req.CreateDefaultGateway
}

func (i trafficGatewayManagedInstaller) brief() trafficGatewayManagedInstallerBrief {
	return trafficGatewayManagedInstallerBrief{
		ControllerType:   i.ControllerType,
		Name:             i.Name,
		Chart:            i.Chart,
		DefaultMode:      i.DefaultMode,
		Modes:            i.Modes,
		Description:      i.Description,
		Warnings:         i.Warnings,
		PlanEnabled:      i.PlanEnabled,
		DryRunEnabled:    i.DryRunEnabled,
		InstallEnabled:   i.InstallEnabled,
		UninstallEnabled: i.UninstallEnabled,
		Adapter:          i.Adapter,
		DisabledReason:   i.DisabledReason,
		SupportedModes:   i.Modes,
		Notes:            i.Notes,
	}
}

func (h *AddonHandler) trafficGatewayManagedPreflight(ctx context.Context, clusterID uint, userID uint, req trafficGatewayManagedRequest) (trafficGatewayManagedPreflightResponse, error) {
	clientset, err := h.clusterService.GetClientsetForUser(ctx, clusterID, userID)
	if err != nil {
		return trafficGatewayManagedPreflightResponse{}, err
	}
	restConfig, err := h.clusterService.GetRESTConfigForUser(ctx, clusterID, userID)
	if err != nil {
		return trafficGatewayManagedPreflightResponse{}, err
	}
	resp := trafficGatewayManagedPreflightResponse{
		Result:      "Passed",
		Checks:      []trafficGatewayManagedPreflightCheck{},
		Permissions: map[string]bool{},
		GeneratedAt: time.Now().Format(time.RFC3339),
	}
	version, err := clientset.Discovery().ServerVersion()
	if err != nil {
		resp.addCheck("kubernetes-version", "Warning", false, "无法读取 Kubernetes 版本: "+err.Error(), nil)
	} else {
		resp.addCheck("kubernetes-version", "Info", false, "Kubernetes "+version.String(), nil)
	}
	gatewayVersions := discoverGatewayResources(clientset)
	discovery := trafficGatewayAPIDiscovery{Installed: len(gatewayVersions) > 0, AvailableResources: []string{}, UnavailableResources: []string{}}
	for _, name := range []string{"gatewayclasses", "gateways", "httproutes", "referencegrants"} {
		if version := gatewayVersions[name]; version != "" {
			discovery.AvailableResources = append(discovery.AvailableResources, gatewayKindFromResource(name)+" "+version)
			if discovery.PreferredVersion == "" {
				discovery.PreferredVersion = version
			}
		}
	}
	if trafficGatewayManagedRequestsGatewayResources(req) && !discovery.Installed && req.GatewayAPICRDStrategy != "InstallStandard" {
		resp.addCheck("gateway-api-crds-missing-for-resources", "Critical", true, "当前计划会创建 Gateway API 资源，但集群未检测到 Gateway API CRD。请选择 InstallStandard，或取消创建 GatewayClass / 默认 Gateway。", []string{"strategy=" + req.GatewayAPICRDStrategy})
	} else if trafficGatewayManagedModeGateway(req.InstallMode) && !discovery.Installed && req.GatewayAPICRDStrategy == "UseExisting" {
		resp.addCheck("gateway-api-crds-missing", "Warning", false, "Gateway API CRD 未检测到；可选择 InstallStandard 或改用 Ingress 兼容模式。", []string{"strategy=UseExisting"})
	} else if req.GatewayAPICRDStrategy == "InstallStandard" {
		resp.addCheck("gateway-api-crds-install-standard", "Info", false, "计划安装 Gateway API Standard channel CRD "+trafficGatewayGatewayAPIVersion+"。", trafficGatewayStandardCRDNames())
	} else if discovery.Installed {
		resp.addCheck("gateway-api-crds-present", "Info", false, "已检测到 Gateway API CRD。", discovery.AvailableResources)
	}
	if !trafficGatewayManagedModeGateway(req.InstallMode) && trafficGatewayManagedRequestsGatewayResources(req) {
		resp.addCheck("gateway-resources-with-ingress-compatible-mode", "Warning", false, "当前安装模式主要用于 Ingress 兼容；创建 GatewayClass / 默认 Gateway 不会创建业务 HTTPRoute，也不会自动接管流量。", []string{"installMode=" + req.InstallMode})
	}
	if !trafficGatewayManagedInstallEnabled(req.ControllerType) {
		resp.addCheck("managed-install-not-enabled", "Critical", true, trafficGatewayManagedInstallDisabledMessage(req.ControllerType), []string{"controllerType=" + req.ControllerType})
	}
	h.preflightTrafficGatewayClassConflicts(ctx, clientset, restConfig, req, &resp)
	h.preflightTrafficGatewayNamespaceAndService(ctx, clientset, req, &resp)
	h.preflightTrafficGatewayExistingControllers(ctx, clusterID, userID, &resp)
	h.preflightTrafficGatewayIntegrations(ctx, restConfig, &resp)
	for _, attr := range trafficGatewayManagedPermissionAttributes(req) {
		allowed, reason, err := selfSubjectTrafficGatewayManagedAllowed(ctx, clientset, attr.Verb, attr.Group, attr.Resource, attr.Namespace)
		key := attr.Verb + "." + firstNonEmpty(attr.Group, "core") + "." + attr.Resource
		resp.Permissions[key] = allowed
		if err != nil {
			resp.addCheck("write-permission-"+key, "Warning", false, "无法验证写权限: "+err.Error(), nil)
		} else if !allowed {
			resp.addCheck("write-permission-"+key, "Critical", true, "缺少 Kubernetes 写权限: "+key, []string{reason})
		}
	}
	resp.finalize()
	return resp, nil
}

func (r *trafficGatewayManagedPreflightResponse) addCheck(id, severity string, blocking bool, message string, evidence []string) {
	r.Checks = append(r.Checks, trafficGatewayManagedPreflightCheck{ID: id, Severity: severity, Blocking: blocking, Message: message, Evidence: evidence})
}

func (r *trafficGatewayManagedPreflightResponse) finalize() {
	blocking := false
	warning := false
	for _, check := range r.Checks {
		if check.Blocking {
			blocking = true
		}
		if strings.EqualFold(check.Severity, "Warning") || strings.EqualFold(check.Severity, "High") {
			warning = true
		}
	}
	switch {
	case blocking:
		r.Result = "Blocked"
	case warning:
		r.Result = "PassedWithWarnings"
	default:
		r.Result = "Passed"
	}
}

func (h *AddonHandler) preflightTrafficGatewayClassConflicts(ctx context.Context, clientset *kubernetes.Clientset, restConfig *rest.Config, req trafficGatewayManagedRequest, resp *trafficGatewayManagedPreflightResponse) {
	if trafficGatewayManagedCreateGatewayClass(req) && req.GatewayClassName != "" {
		if dyn, err := dynamic.NewForConfig(restConfig); err == nil {
			obj, getErr := dyn.Resource(schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "gatewayclasses"}).Get(ctx, req.GatewayClassName, metav1.GetOptions{})
			if getErr == nil && !isTrafficGatewayManagedObject(obj.GetLabels(), obj.GetAnnotations(), req.ControllerType, req.ReleaseName) {
				resp.addCheck("gatewayclass-conflict", "Critical", true, "已存在同名 GatewayClass，且不是 OpsHub 托管资源。", []string{"GatewayClass/" + req.GatewayClassName})
			}
		}
	}
	if trafficGatewayManagedModeIngress(req.InstallMode) && req.IngressClassName != "" {
		class, err := clientset.NetworkingV1().IngressClasses().Get(ctx, req.IngressClassName, metav1.GetOptions{})
		if err == nil && !isTrafficGatewayManagedObject(class.Labels, class.Annotations, req.ControllerType, req.ReleaseName) {
			resp.addCheck("ingressclass-conflict", "Critical", true, "已存在同名 IngressClass，且不是 OpsHub 托管资源。", []string{"IngressClass/" + req.IngressClassName})
		}
	}
}

func (h *AddonHandler) preflightTrafficGatewayNamespaceAndService(ctx context.Context, clientset *kubernetes.Clientset, req trafficGatewayManagedRequest, resp *trafficGatewayManagedPreflightResponse) {
	if _, err := clientset.CoreV1().Namespaces().Get(ctx, req.Namespace, metav1.GetOptions{}); err != nil {
		if apierrors.IsNotFound(err) {
			resp.addCheck("namespace-missing", "Info", false, "目标 namespace 不存在，计划将创建。", []string{"Namespace/" + req.Namespace})
		} else {
			resp.addCheck("namespace-read-error", "Warning", false, "无法读取目标 namespace: "+err.Error(), nil)
		}
	}
	if req.CreateDefaultGateway && req.GatewayNamespace != "" && req.GatewayNamespace != req.Namespace {
		if _, err := clientset.CoreV1().Namespaces().Get(ctx, req.GatewayNamespace, metav1.GetOptions{}); err != nil {
			if apierrors.IsNotFound(err) {
				resp.addCheck("gateway-namespace-missing", "Info", false, "默认 Gateway namespace 不存在，计划将创建。", []string{"Namespace/" + req.GatewayNamespace})
			} else {
				resp.addCheck("gateway-namespace-read-error", "Warning", false, "无法读取默认 Gateway namespace: "+err.Error(), nil)
			}
		}
	}
	svcName := trafficGatewayManagedInstallers()[req.ControllerType].ServiceName
	if svc, err := clientset.CoreV1().Services(req.Namespace).Get(ctx, svcName, metav1.GetOptions{}); err == nil && !isTrafficGatewayManagedObject(svc.Labels, svc.Annotations, req.ControllerType, req.ReleaseName) {
		resp.addCheck("service-conflict", "Critical", true, "已存在同名 Service，且不是 OpsHub 托管资源。", []string{"Service/" + req.Namespace + "/" + svcName})
	}
	services, err := clientset.CoreV1().Services("").List(ctx, metav1.ListOptions{})
	if err != nil {
		resp.addCheck("loadbalancer-read-error", "Warning", false, "无法检查 80/443 LoadBalancer 冲突: "+err.Error(), nil)
		return
	}
	for _, svc := range services.Items {
		if svc.Spec.Type != corev1.ServiceTypeLoadBalancer {
			continue
		}
		for _, p := range svc.Spec.Ports {
			if p.Port == 80 || p.Port == 443 {
				resp.addCheck("existing-loadbalancer-80-443", "Warning", false, "集群已存在暴露 80/443 的 LoadBalancer Service。", []string{"Service/" + svc.Namespace + "/" + svc.Name})
				return
			}
		}
	}
}

func (h *AddonHandler) preflightTrafficGatewayExistingControllers(ctx context.Context, clusterID uint, userID uint, resp *trafficGatewayManagedPreflightResponse) {
	state, err := h.collectTrafficGatewayState(ctx, clusterID, userID)
	if err != nil {
		resp.addCheck("existing-controller-scan", "Warning", false, "无法复用入口治理扫描结果: "+err.Error(), nil)
		return
	}
	for _, ctrl := range state.Controllers {
		if containsString([]string{"ingress-nginx", "traefik", "haproxy", "kong"}, ctrl.Type) {
			resp.addCheck("existing-controller-"+ctrl.Type, "Info", false, "检测到现有入口 Controller: "+ctrl.Type, ctrl.Evidence)
		}
	}
}

func (h *AddonHandler) preflightTrafficGatewayIntegrations(ctx context.Context, restConfig *rest.Config, resp *trafficGatewayManagedPreflightResponse) {
	clientset, err := kubernetes.NewForConfig(restConfig)
	if err != nil {
		return
	}
	resources := discoverTrafficGatewayCustomResources(clientset)
	if _, ok := resources["cert-manager.certificates"]; ok {
		resp.addCheck("cert-manager-detected", "Info", false, "已检测到 cert-manager。", nil)
	}
	if _, ok := resources["prometheus.servicemonitors"]; ok {
		resp.addCheck("prometheus-operator-detected", "Info", false, "已检测到 Prometheus Operator ServiceMonitor CRD。", nil)
	}
}

func trafficGatewayManagedPermissionAttributes(req trafficGatewayManagedRequest) []struct {
	Verb      string
	Group     string
	Resource  string
	Namespace string
} {
	items := []struct {
		Verb      string
		Group     string
		Resource  string
		Namespace string
	}{
		{"create", "", "namespaces", ""},
		{"create", "", "services", req.Namespace},
		{"create", "apps", "deployments", req.Namespace},
		{"create", "rbac.authorization.k8s.io", "clusterroles", ""},
		{"create", "rbac.authorization.k8s.io", "clusterrolebindings", ""},
	}
	if trafficGatewayManagedModeIngress(req.InstallMode) {
		items = append(items, struct {
			Verb      string
			Group     string
			Resource  string
			Namespace string
		}{"create", "networking.k8s.io", "ingressclasses", ""})
	}
	if trafficGatewayManagedCreateGatewayClass(req) {
		items = append(items, struct {
			Verb      string
			Group     string
			Resource  string
			Namespace string
		}{"create", "gateway.networking.k8s.io", "gatewayclasses", ""})
	}
	if req.CreateDefaultGateway {
		items = append(items, struct {
			Verb      string
			Group     string
			Resource  string
			Namespace string
		}{"create", "gateway.networking.k8s.io", "gateways", req.GatewayNamespace})
	}
	return items
}

func selfSubjectTrafficGatewayManagedAllowed(ctx context.Context, clientset kubernetes.Interface, verb, group, resource, namespace string) (bool, string, error) {
	review := &authv1.SelfSubjectAccessReview{Spec: authv1.SelfSubjectAccessReviewSpec{ResourceAttributes: &authv1.ResourceAttributes{
		Namespace: namespace,
		Verb:      verb,
		Group:     group,
		Resource:  resource,
	}}}
	result, err := clientset.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, review, metav1.CreateOptions{})
	if err != nil {
		return false, "", err
	}
	return result.Status.Allowed, result.Status.Reason, nil
}

func (h *AddonHandler) buildTrafficGatewayManagedPlan(ctx context.Context, clusterID uint, userID uint, req trafficGatewayManagedRequest) (trafficGatewayManagedPlanResponse, error) {
	installer := trafficGatewayManagedInstallers()[req.ControllerType]
	adapter, ok := trafficGatewayManagedAdapter(req.ControllerType)
	if !ok {
		return trafficGatewayManagedPlanResponse{}, fmt.Errorf("不支持的 Controller 类型: %s", req.ControllerType)
	}
	if err := adapter.Validate(req); err != nil {
		return trafficGatewayManagedPlanResponse{}, err
	}
	values, err := adapter.BuildValues(req)
	if err != nil {
		return trafficGatewayManagedPlanResponse{}, err
	}
	valuesYAMLBytes, _ := yaml.Marshal(adapter.Redact(values))
	rendered, err := adapter.Render(req, values)
	if err != nil {
		return trafficGatewayManagedPlanResponse{}, err
	}
	manifest := rendered
	if req.GatewayAPICRDStrategy == "InstallStandard" {
		manifest = strings.TrimSpace(trafficGatewayManagedStandardCRDManifest()) + "\n---\n" + strings.TrimSpace(rendered) + "\n"
	}
	if err := validateTrafficGatewayManagedManifest(req.ControllerType, manifest); err != nil {
		return trafficGatewayManagedPlanResponse{}, err
	}
	resources := trafficGatewayManagedResourcePlans(manifest)
	steps := []trafficGatewayManagedPlanStep{{Order: 1, Action: "CreateNamespace", Target: "namespace/" + req.Namespace}}
	if req.CreateDefaultGateway && req.GatewayNamespace != "" && req.GatewayNamespace != req.Namespace {
		steps = append(steps, trafficGatewayManagedPlanStep{Order: len(steps) + 1, Action: "CreateNamespace", Target: "namespace/" + req.GatewayNamespace})
	}
	if req.GatewayAPICRDStrategy == "InstallStandard" {
		steps = append(steps, trafficGatewayManagedPlanStep{Order: len(steps) + 1, Action: "InstallGatewayApiCrds", Target: "gateway.networking.k8s.io/" + trafficGatewayGatewayAPIVersion})
	}
	steps = append(steps, trafficGatewayManagedPlanStep{Order: len(steps) + 1, Action: "HelmSDKRender", Target: installer.Chart.Name + "/" + req.ReleaseName})
	steps = append(steps, trafficGatewayManagedPlanStep{Order: len(steps) + 1, Action: "ServerSideApply", Target: req.Namespace + "/" + req.ReleaseName})
	if trafficGatewayManagedCreateGatewayClass(req) {
		steps = append(steps, trafficGatewayManagedPlanStep{Order: len(steps) + 1, Action: "CreateGatewayClass", Target: "gatewayclass/" + req.GatewayClassName})
	}
	if req.CreateDefaultGateway {
		steps = append(steps, trafficGatewayManagedPlanStep{Order: len(steps) + 1, Action: "CreateGateway", Target: req.GatewayNamespace + "/" + req.GatewayName})
	}
	warnings := append([]string{}, installer.Warnings...)
	preflight, err := h.trafficGatewayManagedPreflight(ctx, clusterID, userID, req)
	if err == nil {
		for _, check := range preflight.Checks {
			if check.Blocking || check.Severity == "Warning" {
				warnings = append(warnings, check.Message)
			}
		}
	}
	return trafficGatewayManagedPlanResponse{
		PlanID:           fmt.Sprintf("tg-plan-%s-%d", req.ControllerType, time.Now().UnixNano()),
		ControllerType:   req.ControllerType,
		Mode:             req.InstallMode,
		Namespace:        req.Namespace,
		ReleaseName:      req.ReleaseName,
		Chart:            installer.Chart,
		Steps:            steps,
		Warnings:         uniqueStrings(warnings),
		ValuesYAML:       string(valuesYAMLBytes),
		ManifestsPreview: sanitizeTrafficGatewayManagedManifest(manifest),
		Resources:        resources,
		Features:         trafficGatewayManagedFeaturesFromRequest(req),
		GeneratedAt:      time.Now().Format(time.RFC3339),
	}, nil
}

func (h *AddonHandler) dryRunTrafficGatewayManaged(ctx context.Context, clusterID uint, userID uint, req trafficGatewayManagedRequest) (trafficGatewayManagedDryRunResponse, error) {
	plan, err := h.buildTrafficGatewayManagedPlan(ctx, clusterID, userID, req)
	if err != nil {
		return trafficGatewayManagedDryRunResponse{}, err
	}
	restConfig, err := h.clusterService.GetRESTConfigForUser(ctx, clusterID, userID)
	if err != nil {
		return trafficGatewayManagedDryRunResponse{}, err
	}
	client, err := dynamic.NewForConfig(restConfig)
	if err != nil {
		return trafficGatewayManagedDryRunResponse{}, err
	}
	mapper, err := trafficGatewayRESTMapper(restConfig)
	if err != nil {
		return trafficGatewayManagedDryRunResponse{}, err
	}
	objects, err := trafficGatewayManagedObjectsFromYAML(plan.ManifestsPreview)
	if err != nil {
		return trafficGatewayManagedDryRunResponse{}, err
	}
	result := "Succeeded"
	var permissionErrors []string
	var conflicts []string
	var warnings []string
	warnedNamespaces := map[string]bool{}
	warnedCRDs := map[string]bool{}
	plannedNamespaces := trafficGatewayManagedPlannedNamespaces(objects)
	plannedCRDs := trafficGatewayManagedPlannedGatewayCRDs(objects)
	for _, obj := range objects {
		if err := trafficGatewayManagedApplyObject(ctx, client, mapper, obj, true); err != nil {
			if ns, ok := trafficGatewayManagedNamespaceMissingInPlan(obj, err, plannedNamespaces); ok {
				if !warnedNamespaces[ns] {
					warnings = append(warnings, fmt.Sprintf("Namespace/%s 当前不存在，但已包含在本次安装计划中；Kubernetes server-side dry-run 不会持久化 Namespace，因此该类 namespaced 资源校验按非阻塞警告处理。", ns))
					warnedNamespaces[ns] = true
				}
				continue
			}
			if kind, ok := trafficGatewayManagedGatewayCRDMissingInPlan(obj, err, plannedCRDs); ok {
				if !warnedCRDs[kind] {
					warnings = append(warnings, fmt.Sprintf("%s CRD 当前不可用，但已包含在本次 InstallStandard 计划中；Kubernetes server-side dry-run 不会持久化 CRD，因此后续 Gateway API 资源按非阻塞警告处理。", kind))
					warnedCRDs[kind] = true
				}
				continue
			}
			result = "Failed"
			if apierrors.IsForbidden(err) {
				permissionErrors = append(permissionErrors, trafficGatewayManagedObjectRef(obj)+": "+err.Error())
			} else {
				conflicts = append(conflicts, trafficGatewayManagedObjectRef(obj)+": "+err.Error())
			}
		}
	}
	if result == "Succeeded" && len(warnings) > 0 {
		result = "PassedWithWarnings"
	}
	return trafficGatewayManagedDryRunResponse{
		PlanID:           plan.PlanID,
		Result:           result,
		Resources:        plan.Resources,
		Warnings:         warnings,
		PermissionErrors: permissionErrors,
		Conflicts:        conflicts,
		ManifestsPreview: plan.ManifestsPreview,
		GeneratedAt:      time.Now().Format(time.RFC3339),
	}, nil
}

func buildTrafficGatewayManagedValues(req trafficGatewayManagedRequest, installer trafficGatewayManagedInstaller) map[string]any {
	features := trafficGatewayManagedFeaturesFromRequest(req)
	values := map[string]any{
		"controllerType": req.ControllerType,
		"namespace":      req.Namespace,
		"releaseName":    req.ReleaseName,
		"name":           installer.ServiceName,
		"image":          installer.Image,
		"service": map[string]any{
			"name":        installer.ServiceName,
			"type":        req.ServiceType,
			"annotations": req.ServiceAnnotations,
			"ports":       trafficGatewayManagedServicePorts(req, installer),
		},
		"features": map[string]any{
			"gatewayApiProvider": features.GatewayAPIProvider,
			"ingressProvider":    features.IngressProvider,
			"metrics":            features.Metrics,
			"accessLog":          features.AccessLog,
			"dashboard":          features.Dashboard,
		},
		"gateway": map[string]any{
			"createClass":    *req.CreateGatewayClass,
			"className":      req.GatewayClassName,
			"controllerName": installer.ControllerName,
			"createDefault":  req.CreateDefaultGateway,
			"namespace":      req.GatewayNamespace,
			"name":           req.GatewayName,
			"tlsSecret":      req.GatewayTLSSecret,
		},
		"ingress": map[string]any{
			"className":      req.IngressClassName,
			"defaultClass":   req.IngressClassDefault,
			"controllerName": trafficGatewayManagedIngressControllerName(req.ControllerType),
		},
		"containers":   trafficGatewayManagedContainers(req, installer, features),
		"configMap":    trafficGatewayManagedConfigMap(req),
		"nodeSelector": req.NodeSelector,
		"tolerations":  req.Tolerations,
		"affinity":     req.Affinity,
		"resources":    req.Resources,
	}
	return values
}

func trafficGatewayManagedContainerArgs(req trafficGatewayManagedRequest, features trafficGatewayManagedFeatures) []string {
	switch req.ControllerType {
	case "traefik":
		args := []string{
			"--entrypoints.web.address=:8000",
			"--entrypoints.websecure.address=:8443",
		}
		if features.GatewayAPIProvider {
			args = append(args, "--providers.kubernetesgateway=true")
		}
		if features.IngressProvider {
			args = append(args,
				"--providers.kubernetesingress=true",
				"--providers.kubernetesingress.ingressclass="+req.IngressClassName,
			)
		}
		if features.Metrics {
			args = append(args,
				"--entrypoints.metrics.address=:9100",
				"--metrics.prometheus=true",
				"--metrics.prometheus.entrypoint=metrics",
			)
		}
		if features.AccessLog {
			args = append(args, "--accesslog=true")
		}
		if features.Dashboard {
			args = append(args, "--api.dashboard=true")
		}
		return args
	default:
		return []string{}
	}
}

func trafficGatewayManagedContainers(req trafficGatewayManagedRequest, installer trafficGatewayManagedInstaller, features trafficGatewayManagedFeatures) []map[string]any {
	switch req.ControllerType {
	case "haproxy":
		args := []string{
			"--configmap=$(POD_NAMESPACE)/" + req.ReleaseName,
			"--ingress.class=" + req.IngressClassName,
			"--publish-service=$(POD_NAMESPACE)/" + installer.ServiceName,
		}
		return []map[string]any{{
			"name":  "controller",
			"image": installer.Image,
			"args":  args,
			"env": []map[string]any{{
				"name":      "POD_NAMESPACE",
				"fieldPath": "metadata.namespace",
			}},
			"ports": trafficGatewayManagedContainerPorts(installer.ContainerPorts),
		}}
	case "kong":
		kongEnv := []map[string]any{
			{"name": "KONG_DATABASE", "value": "off"},
			{"name": "KONG_PROXY_LISTEN", "value": "0.0.0.0:8000, 0.0.0.0:8443 ssl"},
			{"name": "KONG_ADMIN_LISTEN", "value": "127.0.0.1:8001"},
			{"name": "KONG_STATUS_LISTEN", "value": "0.0.0.0:8100"},
			{"name": "KONG_LOG_LEVEL", "value": "notice"},
			{"name": "KONG_PROXY_ACCESS_LOG", "value": "/dev/stdout"},
			{"name": "KONG_ADMIN_ACCESS_LOG", "value": "off"},
			{"name": "KONG_ADMIN_ERROR_LOG", "value": "/dev/stderr"},
		}
		controllerEnv := []map[string]any{
			{"name": "CONTROLLER_KONG_ADMIN_URL", "value": "http://127.0.0.1:8001"},
			{"name": "CONTROLLER_PUBLISH_SERVICE", "value": req.Namespace + "/" + installer.ServiceName},
			{"name": "CONTROLLER_INGRESS_CLASS", "value": req.IngressClassName},
			{"name": "CONTROLLER_GATEWAY_API_CONTROLLER_NAME", "value": installer.ControllerName},
			{"name": "CONTROLLER_LOG_LEVEL", "value": "info"},
			{"name": "CONTROLLER_METRICS_BIND_ADDRESS", "value": "0.0.0.0:10255"},
		}
		return []map[string]any{
			{
				"name":  "gateway",
				"image": "kong:3.9",
				"env":   kongEnv,
				"ports": []map[string]any{
					{"name": "proxy", "containerPort": 8000},
					{"name": "proxy-ssl", "containerPort": 8443},
					{"name": "status", "containerPort": 8100},
					{"name": "admin", "containerPort": 8001},
				},
			},
			{
				"name":  "controller",
				"image": installer.Image,
				"env":   controllerEnv,
				"ports": []map[string]any{{"name": "metrics", "containerPort": 10255}},
			},
		}
	default:
		return []map[string]any{{
			"name":  "controller",
			"image": installer.Image,
			"args":  trafficGatewayManagedContainerArgs(req, features),
			"ports": trafficGatewayManagedContainerPorts(installer.ContainerPorts),
		}}
	}
}

func trafficGatewayManagedContainerPorts(ports map[string]int) []map[string]any {
	names := make([]string, 0, len(ports))
	for name := range ports {
		names = append(names, name)
	}
	sort.Strings(names)
	result := make([]map[string]any, 0, len(names))
	for _, name := range names {
		result = append(result, map[string]any{"name": name, "containerPort": ports[name]})
	}
	return result
}

func trafficGatewayManagedServicePorts(req trafficGatewayManagedRequest, installer trafficGatewayManagedInstaller) []map[string]any {
	switch req.ControllerType {
	case "haproxy":
		ports := []map[string]any{{"name": "http", "port": 80, "targetPort": "http"}, {"name": "https", "port": 443, "targetPort": "https"}}
		if req.Metrics != nil && *req.Metrics {
			ports = append(ports, map[string]any{"name": "metrics", "port": 9100, "targetPort": "metrics"})
		}
		return ports
	case "kong":
		ports := []map[string]any{{"name": "http", "port": 80, "targetPort": "proxy"}, {"name": "https", "port": 443, "targetPort": "proxy-ssl"}}
		if req.Metrics != nil && *req.Metrics {
			ports = append(ports, map[string]any{"name": "metrics", "port": 9100, "targetPort": "metrics"})
		}
		return ports
	default:
		ports := []map[string]any{{"name": "http", "port": 80, "targetPort": "web"}, {"name": "https", "port": 443, "targetPort": "websecure"}}
		if req.Metrics != nil && *req.Metrics {
			ports = append(ports, map[string]any{"name": "metrics", "port": 9100, "targetPort": "metrics"})
		}
		return ports
	}
}

func trafficGatewayManagedConfigMap(req trafficGatewayManagedRequest) map[string]any {
	if req.ControllerType != "haproxy" {
		return nil
	}
	return map[string]any{
		"name": req.ReleaseName,
		"data": map[string]string{
			"ssl-redirect": "false",
		},
	}
}

func redactTrafficGatewayManagedValues(values map[string]any) map[string]any {
	raw, _ := json.Marshal(values)
	var cloned map[string]any
	_ = json.Unmarshal(raw, &cloned)
	return redactTrafficGatewayManagedMap(cloned)
}

func redactTrafficGatewayManagedMap(values map[string]any) map[string]any {
	for key, value := range values {
		lowerKey := strings.ToLower(key)
		if strings.Contains(lowerKey, "tls.key") || strings.Contains(lowerKey, "password") || strings.Contains(lowerKey, "token") || strings.Contains(lowerKey, "credential") {
			values[key] = "[REDACTED]"
			continue
		}
		switch typed := value.(type) {
		case map[string]any:
			values[key] = redactTrafficGatewayManagedMap(typed)
		case []any:
			values[key] = redactTrafficGatewayManagedSlice(typed)
		}
	}
	return values
}

func redactTrafficGatewayManagedSlice(values []any) []any {
	for i, value := range values {
		switch typed := value.(type) {
		case map[string]any:
			values[i] = redactTrafficGatewayManagedMap(typed)
		case []any:
			values[i] = redactTrafficGatewayManagedSlice(typed)
		}
	}
	return values
}

func trafficGatewayManagedFeaturesFromRequest(req trafficGatewayManagedRequest) trafficGatewayManagedFeatures {
	return trafficGatewayManagedFeatures{
		GatewayAPIProvider: trafficGatewayManagedModeGateway(req.InstallMode),
		IngressProvider:    trafficGatewayManagedModeIngress(req.InstallMode),
		Metrics:            req.Metrics != nil && *req.Metrics,
		AccessLog:          req.AccessLog != nil && *req.AccessLog,
		Dashboard:          req.Dashboard,
	}
}

func trafficGatewayManagedIngressControllerName(controllerType string) string {
	switch controllerType {
	case "traefik":
		return "traefik.io/ingress-controller"
	case "haproxy":
		return "haproxy.org/ingress-controller"
	case "kong":
		return "ingress-controllers.konghq.com/kong"
	default:
		return controllerType
	}
}

func renderTrafficGatewayManagedChart(installer trafficGatewayManagedInstaller, req trafficGatewayManagedRequest, values map[string]any) (string, error) {
	ch := &chart.Chart{
		Metadata: &chart.Metadata{
			APIVersion: "v2",
			Name:       installer.Chart.Name,
			Version:    installer.Chart.Version,
		},
		Templates: []*chart.File{{Name: "templates/managed.yaml", Data: []byte(trafficGatewayManagedTemplate)}},
	}
	renderValues := chartutil.Values{
		"Release": map[string]any{"Name": req.ReleaseName, "Namespace": req.Namespace, "Service": "Helm"},
		"Chart":   map[string]any{"Name": installer.Chart.Name, "Version": installer.Chart.Version},
		"Values":  values,
	}
	rendered, err := engine.Render(ch, renderValues)
	if err != nil {
		return "", err
	}
	keys := make([]string, 0, len(rendered))
	for key := range rendered {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		text := strings.TrimSpace(rendered[key])
		if text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n---\n") + "\n", nil
}

const trafficGatewayManagedTemplate = `
apiVersion: v1
kind: Namespace
metadata:
  name: {{ .Values.namespace }}
  labels:
    app.kubernetes.io/managed-by: opshub
    opshub.io/addon: traffic-gateway
    opshub.io/managed: "true"
  annotations:
    opshub.io/field-manager: {{ .Values.releaseName }}
{{- with .Values.configMap }}
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: {{ .name }}
  namespace: {{ $.Values.namespace }}
  labels:
    app.kubernetes.io/name: {{ $.Values.name }}
    app.kubernetes.io/instance: {{ $.Values.releaseName }}
    app.kubernetes.io/managed-by: opshub
    opshub.io/addon: traffic-gateway
    opshub.io/controller-type: {{ $.Values.controllerType }}
    opshub.io/managed: "true"
data:
  {{- range $key, $value := .data }}
  {{ $key }}: {{ $value | quote }}
  {{- end }}
{{- end }}
---
apiVersion: v1
kind: ServiceAccount
metadata:
  name: {{ .Values.releaseName }}
  namespace: {{ .Values.namespace }}
  labels:
    app.kubernetes.io/name: {{ .Values.name }}
    app.kubernetes.io/instance: {{ .Values.releaseName }}
    app.kubernetes.io/managed-by: opshub
    opshub.io/addon: traffic-gateway
    opshub.io/controller-type: {{ .Values.controllerType }}
    opshub.io/managed: "true"
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: {{ .Values.releaseName }}
  labels:
    app.kubernetes.io/instance: {{ .Values.releaseName }}
    app.kubernetes.io/managed-by: opshub
    opshub.io/addon: traffic-gateway
    opshub.io/controller-type: {{ .Values.controllerType }}
    opshub.io/managed: "true"
rules:
  - apiGroups: [""]
    resources: ["services", "endpoints", "endpointslices", "secrets", "pods", "nodes", "configmaps", "namespaces"]
    verbs: ["get", "list", "watch"]
  - apiGroups: [""]
    resources: ["events"]
    verbs: ["get", "list", "watch", "create", "patch", "update"]
  - apiGroups: ["networking.k8s.io"]
    resources: ["ingresses", "ingressclasses"]
    verbs: ["get", "list", "watch"]
  - apiGroups: ["networking.k8s.io"]
    resources: ["ingresses/status"]
    verbs: ["get", "patch", "update"]
  - apiGroups: ["gateway.networking.k8s.io"]
    resources: ["gatewayclasses", "gateways", "httproutes", "referencegrants", "grpcroutes", "tlsroutes"]
    verbs: ["get", "list", "watch"]
  - apiGroups: ["gateway.networking.k8s.io"]
    resources: ["gatewayclasses/status", "gateways/status", "httproutes/status", "grpcroutes/status", "tlsroutes/status"]
    verbs: ["get", "patch", "update"]
  - apiGroups: ["discovery.k8s.io"]
    resources: ["endpointslices"]
    verbs: ["get", "list", "watch"]
  - apiGroups: ["coordination.k8s.io"]
    resources: ["leases"]
    verbs: ["get", "list", "watch", "create", "update", "patch", "delete"]
  - apiGroups: ["apiextensions.k8s.io"]
    resources: ["customresourcedefinitions"]
    verbs: ["get", "list", "watch"]
  - apiGroups: ["configuration.konghq.com", "konghq.com"]
    resources: ["*"]
    verbs: ["get", "list", "watch"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: {{ .Values.releaseName }}
  labels:
    app.kubernetes.io/instance: {{ .Values.releaseName }}
    app.kubernetes.io/managed-by: opshub
    opshub.io/addon: traffic-gateway
    opshub.io/controller-type: {{ .Values.controllerType }}
    opshub.io/managed: "true"
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: {{ .Values.releaseName }}
subjects:
  - kind: ServiceAccount
    name: {{ .Values.releaseName }}
    namespace: {{ .Values.namespace }}
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: {{ .Values.releaseName }}
  namespace: {{ .Values.namespace }}
  labels:
    app.kubernetes.io/name: {{ .Values.name }}
    app.kubernetes.io/instance: {{ .Values.releaseName }}
    app.kubernetes.io/managed-by: opshub
    opshub.io/addon: traffic-gateway
    opshub.io/controller-type: {{ .Values.controllerType }}
    opshub.io/managed: "true"
spec:
  replicas: 1
  selector:
    matchLabels:
      app.kubernetes.io/name: {{ .Values.name }}
      app.kubernetes.io/instance: {{ .Values.releaseName }}
  template:
    metadata:
      labels:
        app.kubernetes.io/name: {{ .Values.name }}
        app.kubernetes.io/instance: {{ .Values.releaseName }}
        app.kubernetes.io/managed-by: opshub
        opshub.io/addon: traffic-gateway
        opshub.io/controller-type: {{ .Values.controllerType }}
        opshub.io/managed: "true"
    spec:
      serviceAccountName: {{ .Values.releaseName }}
      containers:
        {{- range .Values.containers }}
        - name: {{ .name }}
          image: {{ .image }}
          imagePullPolicy: IfNotPresent
          {{- if .args }}
          args:
            {{- range .args }}
            - {{ . | quote }}
            {{- end }}
          {{- end }}
          {{- if .env }}
          env:
            {{- range .env }}
            - name: {{ .name }}
              {{- if .fieldPath }}
              valueFrom:
                fieldRef:
                  fieldPath: {{ .fieldPath }}
              {{- else }}
              value: {{ .value | quote }}
              {{- end }}
            {{- end }}
          {{- end }}
          ports:
            {{- range .ports }}
            - name: {{ .name }}
              containerPort: {{ .containerPort }}
            {{- end }}
        {{- end }}
---
apiVersion: v1
kind: Service
metadata:
  name: {{ .Values.service.name }}
  namespace: {{ .Values.namespace }}
  labels:
    app.kubernetes.io/name: {{ .Values.name }}
    app.kubernetes.io/instance: {{ .Values.releaseName }}
    app.kubernetes.io/managed-by: opshub
    opshub.io/addon: traffic-gateway
    opshub.io/controller-type: {{ .Values.controllerType }}
    opshub.io/managed: "true"
  annotations:
    {{- range $key, $value := .Values.service.annotations }}
    {{ $key }}: {{ $value | quote }}
    {{- end }}
spec:
  type: {{ .Values.service.type }}
  selector:
    app.kubernetes.io/name: {{ .Values.name }}
    app.kubernetes.io/instance: {{ .Values.releaseName }}
  ports:
    {{- range .Values.service.ports }}
    - name: {{ .name }}
      port: {{ .port }}
      targetPort: {{ .targetPort }}
    {{- end }}
{{- if .Values.features.ingressProvider }}
---
apiVersion: networking.k8s.io/v1
kind: IngressClass
metadata:
  name: {{ .Values.ingress.className }}
  labels:
    app.kubernetes.io/instance: {{ .Values.releaseName }}
    app.kubernetes.io/managed-by: opshub
    opshub.io/addon: traffic-gateway
    opshub.io/controller-type: {{ .Values.controllerType }}
    opshub.io/managed: "true"
  annotations:
    {{- if .Values.ingress.defaultClass }}
    ingressclass.kubernetes.io/is-default-class: "true"
    {{- end }}
spec:
  controller: {{ .Values.ingress.controllerName }}
{{- end }}
{{- if .Values.gateway.createClass }}
---
apiVersion: gateway.networking.k8s.io/v1
kind: GatewayClass
metadata:
  name: {{ .Values.gateway.className }}
  labels:
    app.kubernetes.io/instance: {{ .Values.releaseName }}
    app.kubernetes.io/managed-by: opshub
    opshub.io/addon: traffic-gateway
    opshub.io/controller-type: {{ .Values.controllerType }}
    opshub.io/managed: "true"
spec:
  controllerName: {{ .Values.gateway.controllerName }}
{{- end }}
{{- if .Values.gateway.createDefault }}
---
apiVersion: v1
kind: Namespace
metadata:
  name: {{ .Values.gateway.namespace }}
  labels:
    app.kubernetes.io/managed-by: opshub
    opshub.io/addon: traffic-gateway
    opshub.io/managed: "true"
---
apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata:
  name: {{ .Values.gateway.name }}
  namespace: {{ .Values.gateway.namespace }}
  labels:
    app.kubernetes.io/instance: {{ .Values.releaseName }}
    app.kubernetes.io/managed-by: opshub
    opshub.io/addon: traffic-gateway
    opshub.io/controller-type: {{ .Values.controllerType }}
    opshub.io/managed: "true"
spec:
  gatewayClassName: {{ .Values.gateway.className }}
  listeners:
    - name: http
      port: 80
      protocol: HTTP
    - name: https
      port: 443
      protocol: HTTPS
      {{- if .Values.gateway.tlsSecret }}
      tls:
        mode: Terminate
        certificateRefs:
          - kind: Secret
            name: {{ .Values.gateway.tlsSecret }}
      {{- end }}
{{- end }}
`

func trafficGatewayManagedResourcePlans(manifest string) []trafficGatewayManagedResourcePlan {
	objects, _ := trafficGatewayManagedObjectsFromYAML(manifest)
	plans := make([]trafficGatewayManagedResourcePlan, 0, len(objects))
	for _, obj := range objects {
		plans = append(plans, trafficGatewayManagedResourcePlan{
			Kind:      obj.GetKind(),
			Namespace: obj.GetNamespace(),
			Name:      obj.GetName(),
			Action:    "apply",
			Managed:   true,
		})
	}
	return plans
}

func trafficGatewayManagedStandardCRDManifest() string {
	return strings.Join([]string{
		trafficGatewayManagedCRD("gatewayclasses", "gatewayclass", "GatewayClass", "GatewayClassList", "Cluster"),
		trafficGatewayManagedCRD("gateways", "gateway", "Gateway", "GatewayList", "Namespaced"),
		trafficGatewayManagedCRD("httproutes", "httproute", "HTTPRoute", "HTTPRouteList", "Namespaced"),
		trafficGatewayManagedCRD("referencegrants", "referencegrant", "ReferenceGrant", "ReferenceGrantList", "Namespaced"),
	}, "\n---\n")
}

func trafficGatewayManagedCRD(plural, singular, kind, listKind, scope string) string {
	return fmt.Sprintf(`apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: %s.gateway.networking.k8s.io
  labels:
    app.kubernetes.io/managed-by: opshub
    opshub.io/addon: traffic-gateway
    opshub.io/managed: "true"
    gateway.networking.k8s.io/channel: standard
    gateway.networking.k8s.io/version: %s
  annotations:
    opshub.io/field-manager: %s
spec:
  group: gateway.networking.k8s.io
  scope: %s
  names:
    plural: %s
    singular: %s
    kind: %s
    listKind: %s
  versions:
    - name: v1
      served: true
      storage: true
      schema:
        openAPIV3Schema:
          type: object
          x-kubernetes-preserve-unknown-fields: true
      subresources:
        status: {}
`, plural, trafficGatewayGatewayAPIVersion, trafficGatewayManagedFieldManager, scope, plural, singular, kind, listKind)
}

func trafficGatewayManagedObjectsFromYAML(manifest string) ([]*unstructured.Unstructured, error) {
	decoder := yamlutil.NewYAMLOrJSONDecoder(bytes.NewReader([]byte(manifest)), 4096)
	var objects []*unstructured.Unstructured
	for {
		obj := map[string]any{}
		err := decoder.Decode(&obj)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if len(obj) == 0 {
			continue
		}
		u := &unstructured.Unstructured{Object: obj}
		if u.GetKind() == "" || u.GetName() == "" {
			continue
		}
		objects = append(objects, u)
	}
	return objects, nil
}

func trafficGatewayManagedPlannedNamespaces(objects []*unstructured.Unstructured) map[string]bool {
	namespaces := map[string]bool{}
	for _, obj := range objects {
		if obj.GetKind() == "Namespace" && obj.GetName() != "" {
			namespaces[obj.GetName()] = true
		}
	}
	return namespaces
}

func trafficGatewayManagedPlannedGatewayCRDs(objects []*unstructured.Unstructured) map[string]bool {
	crds := map[string]bool{}
	for _, obj := range objects {
		if obj.GetKind() != "CustomResourceDefinition" {
			continue
		}
		switch obj.GetName() {
		case "gatewayclasses.gateway.networking.k8s.io":
			crds["GatewayClass"] = true
		case "gateways.gateway.networking.k8s.io":
			crds["Gateway"] = true
		case "httproutes.gateway.networking.k8s.io":
			crds["HTTPRoute"] = true
		case "referencegrants.gateway.networking.k8s.io":
			crds["ReferenceGrant"] = true
		}
	}
	return crds
}

func trafficGatewayManagedNamespaceMissingInPlan(obj *unstructured.Unstructured, err error, plannedNamespaces map[string]bool) (string, bool) {
	if err == nil || obj == nil || len(plannedNamespaces) == 0 {
		return "", false
	}
	ns := obj.GetNamespace()
	if ns == "" || !plannedNamespaces[ns] {
		return "", false
	}
	message := err.Error()
	if apierrors.IsNotFound(err) && (strings.Contains(message, fmt.Sprintf("namespaces %q not found", ns)) || strings.Contains(message, fmt.Sprintf("namespace %q not found", ns))) {
		return ns, true
	}
	return "", false
}

func trafficGatewayManagedGatewayCRDMissingInPlan(obj *unstructured.Unstructured, err error, plannedCRDs map[string]bool) (string, bool) {
	if err == nil || obj == nil || len(plannedCRDs) == 0 {
		return "", false
	}
	kind := obj.GetKind()
	if !plannedCRDs[kind] {
		return "", false
	}
	message := strings.ToLower(err.Error())
	if apierrors.IsNotFound(err) || strings.Contains(message, "could not find the requested resource") || strings.Contains(message, "no matches for kind") {
		return kind, true
	}
	return "", false
}

func trafficGatewayManagedObjectRef(obj *unstructured.Unstructured) string {
	if obj == nil {
		return "-"
	}
	if obj.GetNamespace() != "" {
		return obj.GetKind() + "/" + obj.GetNamespace() + "/" + obj.GetName()
	}
	return obj.GetKind() + "/" + obj.GetName()
}

func trafficGatewayManagedDryRunAuditMessage(resp trafficGatewayManagedDryRunResponse) string {
	parts := []string{
		fmt.Sprintf("warnings=%d", len(resp.Warnings)),
		fmt.Sprintf("permissionErrors=%d", len(resp.PermissionErrors)),
		fmt.Sprintf("conflicts=%d", len(resp.Conflicts)),
	}
	if len(resp.PermissionErrors) > 0 {
		parts = append(parts, "firstPermissionError="+trafficGatewayManagedTruncate(resp.PermissionErrors[0], 240))
	}
	if len(resp.Conflicts) > 0 {
		parts = append(parts, "firstConflict="+trafficGatewayManagedTruncate(resp.Conflicts[0], 240))
	}
	if len(resp.Warnings) > 0 {
		parts = append(parts, "firstWarning="+trafficGatewayManagedTruncate(resp.Warnings[0], 240))
	}
	return strings.Join(parts, "; ")
}

func sanitizeTrafficGatewayManagedManifest(manifest string) string {
	lines := strings.Split(manifest, "\n")
	for i, line := range lines {
		lower := strings.ToLower(line)
		if strings.Contains(lower, "tls.key") || strings.Contains(lower, "secret data") || strings.Contains(lower, "password") || strings.Contains(lower, "token:") {
			lines[i] = "  # redacted sensitive field"
		}
	}
	return strings.Join(lines, "\n")
}

func validateTrafficGatewayManagedManifest(controllerType string, manifest string) error {
	lower := strings.ToLower(manifest)
	if strings.Contains(lower, "--opshub-managed") {
		return fmt.Errorf("托管安装 manifest 包含内部参数 --opshub-managed，不能传递给入口 Controller 容器")
	}
	if controllerType != "traefik" && strings.Contains(lower, "--providers.kubernetes") {
		return fmt.Errorf("%s manifest 包含 Traefik provider 参数，必须使用专属 chart adapter 后才能安装", controllerType)
	}
	return nil
}

func trafficGatewayRESTMapper(restConfig *rest.Config) (meta.RESTMapper, error) {
	discoveryClient, err := discovery.NewDiscoveryClientForConfig(restConfig)
	if err != nil {
		return nil, err
	}
	groupResources, err := restmapper.GetAPIGroupResources(discoveryClient)
	if err != nil {
		return nil, err
	}
	return restmapper.NewDiscoveryRESTMapper(groupResources), nil
}

func trafficGatewayManagedApplyObject(ctx context.Context, client dynamic.Interface, mapper meta.RESTMapper, obj *unstructured.Unstructured, dryRun bool) error {
	gvk := obj.GroupVersionKind()
	mapping, err := mapper.RESTMapping(gvk.GroupKind(), gvk.Version)
	if err != nil {
		mapping = trafficGatewayManagedFallbackMapping(gvk)
		if mapping == nil {
			return err
		}
	}
	labels := obj.GetLabels()
	if labels == nil {
		labels = map[string]string{}
	}
	labels["app.kubernetes.io/managed-by"] = "opshub"
	labels["opshub.io/addon"] = addonKeyTrafficGateway
	labels["opshub.io/managed"] = "true"
	obj.SetLabels(labels)
	annotations := obj.GetAnnotations()
	if annotations == nil {
		annotations = map[string]string{}
	}
	annotations["opshub.io/field-manager"] = trafficGatewayManagedFieldManager
	obj.SetAnnotations(annotations)
	data, err := json.Marshal(obj.Object)
	if err != nil {
		return err
	}
	options := metav1.PatchOptions{FieldManager: trafficGatewayManagedFieldManager, Force: boolPtr(true)}
	if dryRun {
		options.DryRun = []string{metav1.DryRunAll}
	}
	resource := client.Resource(mapping.Resource)
	if mapping.Scope.Name() == meta.RESTScopeNameNamespace {
		ns := obj.GetNamespace()
		if ns == "" {
			ns = "default"
		}
		_, err = resource.Namespace(ns).Patch(ctx, obj.GetName(), types.ApplyPatchType, data, options)
		return err
	}
	_, err = resource.Patch(ctx, obj.GetName(), types.ApplyPatchType, data, options)
	return err
}

func trafficGatewayManagedFallbackMapping(gvk schema.GroupVersionKind) *meta.RESTMapping {
	resource := ""
	namespaced := true
	switch gvk.Kind {
	case "Namespace":
		resource, namespaced = "namespaces", false
	case "ServiceAccount":
		resource = "serviceaccounts"
	case "Service":
		resource = "services"
	case "Deployment":
		resource = "deployments"
	case "ClusterRole":
		resource, namespaced = "clusterroles", false
	case "ClusterRoleBinding":
		resource, namespaced = "clusterrolebindings", false
	case "IngressClass":
		resource, namespaced = "ingressclasses", false
	case "GatewayClass":
		resource, namespaced = "gatewayclasses", false
	case "Gateway":
		resource = "gateways"
	case "CustomResourceDefinition":
		resource, namespaced = "customresourcedefinitions", false
	default:
		return nil
	}
	gvr := schema.GroupVersionResource{Group: gvk.Group, Version: gvk.Version, Resource: resource}
	if gvk.Kind == "Deployment" {
		gvr.Group = "apps"
	}
	if gvk.Kind == "ClusterRole" || gvk.Kind == "ClusterRoleBinding" {
		gvr.Group = "rbac.authorization.k8s.io"
	}
	if gvk.Kind == "IngressClass" {
		gvr.Group = "networking.k8s.io"
	}
	if gvk.Kind == "Gateway" || gvk.Kind == "GatewayClass" {
		gvr.Group = "gateway.networking.k8s.io"
	}
	if gvk.Kind == "CustomResourceDefinition" {
		gvr.Group = "apiextensions.k8s.io"
	}
	scope := meta.RESTScopeNamespace
	if !namespaced {
		scope = meta.RESTScopeRoot
	}
	return &meta.RESTMapping{Resource: gvr, GroupVersionKind: gvk, Scope: scope}
}

func (h *AddonHandler) runTrafficGatewayManagedInstallTask(clusterID uint, userID uint, taskPK uint64, req trafficGatewayManagedRequest, upgrade bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	task := h.loadAddonTask(ctx, taskPK)
	if task == nil {
		return
	}
	actionWord := "安装"
	if upgrade {
		actionWord = "升级"
	}
	h.markTaskRunning(ctx, task, "preflight", 5, "执行入口 Controller "+actionWord+"预检")
	preflight, err := h.trafficGatewayManagedPreflight(ctx, clusterID, userID, req)
	if err != nil {
		h.failAddonTask(ctx, task, "预检失败: "+err.Error())
		h.recordTrafficGatewayManagedTaskAudit(ctx, clusterID, userID, task.Action, task.ID, "failed", err.Error(), req)
		return
	}
	if preflight.Result == "Blocked" {
		h.failAddonTask(ctx, task, "预检存在阻塞项")
		h.recordTrafficGatewayManagedTaskAudit(ctx, clusterID, userID, task.Action, task.ID, "blocked", "preflight blocked", req)
		return
	}
	h.updateAddonTaskStep(ctx, task, "preflight", "succeeded", "预检通过: "+preflight.Result, 15)
	plan, err := h.buildTrafficGatewayManagedPlan(ctx, clusterID, userID, req)
	if err != nil {
		h.failAddonTask(ctx, task, "生成安装计划失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "render", "succeeded", "Helm SDK 已渲染 "+fmt.Sprint(len(plan.Resources))+" 个资源", 35)
	restConfig, err := h.clusterService.GetRESTConfigForUser(ctx, clusterID, userID)
	if err != nil {
		h.failAddonTask(ctx, task, "获取集群连接失败: "+err.Error())
		return
	}
	dyn, err := dynamic.NewForConfig(restConfig)
	if err != nil {
		h.failAddonTask(ctx, task, "创建 dynamic client 失败: "+err.Error())
		return
	}
	mapper, err := trafficGatewayRESTMapper(restConfig)
	if err != nil {
		h.failAddonTask(ctx, task, "创建 REST mapper 失败: "+err.Error())
		return
	}
	objects, err := trafficGatewayManagedObjectsFromYAML(plan.ManifestsPreview)
	if err != nil {
		h.failAddonTask(ctx, task, "解析渲染资源失败: "+err.Error())
		return
	}
	for i, obj := range objects {
		if err := trafficGatewayManagedApplyObject(ctx, dyn, mapper, obj, false); err != nil {
			h.failAddonTask(ctx, task, fmt.Sprintf("应用 %s/%s 失败: %v", obj.GetKind(), obj.GetName(), err))
			h.recordTrafficGatewayManagedTaskAudit(ctx, clusterID, userID, task.Action, task.ID, "failed", err.Error(), req)
			return
		}
		percent := 35 + (i+1)*35/maxInt(len(objects), 1)
		h.updateAddonTaskStep(ctx, task, "apply", "running", fmt.Sprintf("已应用 %s/%s", obj.GetKind(), obj.GetName()), percent)
	}
	h.updateAddonTaskStep(ctx, task, "apply", "succeeded", "所有托管资源已应用", 70)
	h.updateAddonTaskStep(ctx, task, "verify", "running", "验证 Controller 工作负载和 Service", 78)
	adapter, _ := trafficGatewayManagedAdapter(req.ControllerType)
	if err := adapter.Verify(ctx, h, clusterID, userID, req); err != nil {
		_ = h.persistTrafficGatewayManagedController(ctx, clusterID, userID, req, plan, task.TaskID, "Failed", "Degraded")
		h.updateAddonTaskStep(ctx, task, "verify", "failed", err.Error(), 92)
		h.failAddonTask(ctx, task, "安装后验证失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "verify", "succeeded", "Controller 已就绪或资源已创建", 92)
	if err := h.persistTrafficGatewayManagedController(ctx, clusterID, userID, req, plan, task.TaskID, "Installed", "Ready"); err != nil {
		h.failAddonTask(ctx, task, "保存托管状态失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "persist", "succeeded", "托管状态已写入 OpsHub", 100)
	h.finishAddonTask(ctx, task, "Succeeded", "")
	h.recordTrafficGatewayManagedTaskAudit(ctx, clusterID, userID, task.Action, task.ID, "success", "", req)
}

func (h *AddonHandler) verifyTrafficGatewayManagedController(ctx context.Context, clusterID uint, userID uint, req trafficGatewayManagedRequest) error {
	clientset, err := h.clusterService.GetClientsetForUser(ctx, clusterID, userID)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(4 * time.Minute)
	var deploy *appsv1.Deployment
	var lastErr error
	for {
		deploy, err = clientset.AppsV1().Deployments(req.Namespace).Get(ctx, req.ReleaseName, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if deploy.Status.ReadyReplicas > 0 {
			break
		}
		lastErr = fmt.Errorf("Deployment %s/%s 尚未 ready: %s", req.Namespace, req.ReleaseName, h.trafficGatewayManagedDeploymentFailureSummary(ctx, clientset, deploy))
		if time.Now().After(deadline) {
			return lastErr
		}
		select {
		case <-ctx.Done():
			if lastErr != nil {
				return lastErr
			}
			return ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
	installer := trafficGatewayManagedInstallers()[req.ControllerType]
	if _, err := clientset.CoreV1().Services(req.Namespace).Get(ctx, installer.ServiceName, metav1.GetOptions{}); err != nil {
		return err
	}
	return nil
}

func (h *AddonHandler) trafficGatewayManagedDeploymentFailureSummary(ctx context.Context, clientset *kubernetes.Clientset, deploy *appsv1.Deployment) string {
	if deploy == nil {
		return "Deployment 不存在"
	}
	parts := []string{fmt.Sprintf("replicas=%d ready=%d updated=%d available=%d", deploy.Status.Replicas, deploy.Status.ReadyReplicas, deploy.Status.UpdatedReplicas, deploy.Status.AvailableReplicas)}
	for _, condition := range deploy.Status.Conditions {
		if condition.Status != corev1.ConditionTrue {
			parts = append(parts, fmt.Sprintf("condition %s=%s reason=%s message=%s", condition.Type, condition.Status, condition.Reason, condition.Message))
		}
	}
	selector := metav1.FormatLabelSelector(deploy.Spec.Selector)
	if selector == "" {
		return trafficGatewayManagedTruncate(strings.Join(parts, "; "), 1800)
	}
	pods, err := clientset.CoreV1().Pods(deploy.Namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		parts = append(parts, "读取 Pod 失败: "+err.Error())
		return trafficGatewayManagedTruncate(strings.Join(parts, "; "), 1800)
	}
	if len(pods.Items) == 0 {
		parts = append(parts, "未找到匹配 Pod")
		return trafficGatewayManagedTruncate(strings.Join(parts, "; "), 1800)
	}
	for _, pod := range pods.Items {
		podParts := []string{fmt.Sprintf("Pod %s phase=%s", pod.Name, pod.Status.Phase)}
		for _, cs := range pod.Status.ContainerStatuses {
			switch {
			case cs.State.Waiting != nil:
				podParts = append(podParts, fmt.Sprintf("container %s waiting reason=%s message=%s", cs.Name, cs.State.Waiting.Reason, cs.State.Waiting.Message))
				if logText := h.trafficGatewayManagedPodLogTail(ctx, clientset, pod.Namespace, pod.Name, cs.Name); logText != "" {
					podParts = append(podParts, "logTail="+logText)
				}
			case cs.State.Terminated != nil:
				podParts = append(podParts, fmt.Sprintf("container %s terminated exitCode=%d reason=%s message=%s", cs.Name, cs.State.Terminated.ExitCode, cs.State.Terminated.Reason, cs.State.Terminated.Message))
				if logText := h.trafficGatewayManagedPodLogTail(ctx, clientset, pod.Namespace, pod.Name, cs.Name); logText != "" {
					podParts = append(podParts, "logTail="+logText)
				}
			case cs.LastTerminationState.Terminated != nil:
				podParts = append(podParts, fmt.Sprintf("container %s lastTerminated exitCode=%d reason=%s", cs.Name, cs.LastTerminationState.Terminated.ExitCode, cs.LastTerminationState.Terminated.Reason))
			}
		}
		parts = append(parts, strings.Join(podParts, " "))
	}
	return trafficGatewayManagedTruncate(strings.Join(parts, "; "), 1800)
}

func (h *AddonHandler) trafficGatewayManagedPodLogTail(ctx context.Context, clientset *kubernetes.Clientset, namespace string, podName string, containerName string) string {
	tailLines := int64(40)
	raw, err := clientset.CoreV1().Pods(namespace).GetLogs(podName, &corev1.PodLogOptions{Container: containerName, TailLines: &tailLines}).Do(ctx).Raw()
	if err != nil || len(raw) == 0 {
		return ""
	}
	return trafficGatewayManagedTruncate(strings.TrimSpace(string(raw)), 900)
}

func (h *AddonHandler) persistTrafficGatewayManagedController(ctx context.Context, clusterID uint, userID uint, req trafficGatewayManagedRequest, plan trafficGatewayManagedPlanResponse, taskID string, status string, health string) error {
	featuresJSON, _ := json.Marshal(plan.Features)
	resourcesJSON, _ := json.Marshal(plan.Resources)
	hash := sha256.Sum256([]byte(plan.ValuesYAML))
	valuesHash := hex.EncodeToString(hash[:])
	installer := trafficGatewayManagedInstallers()[req.ControllerType]
	serviceRef := req.Namespace + "/" + installer.ServiceName
	gatewayClass := ""
	if trafficGatewayManagedPlanHasResource(plan.Resources, "GatewayClass", "", req.GatewayClassName) {
		gatewayClass = req.GatewayClassName
	}
	ingressClass := ""
	if trafficGatewayManagedPlanHasResource(plan.Resources, "IngressClass", "", req.IngressClassName) {
		ingressClass = req.IngressClassName
	}
	record := k8smodel.TrafficGatewayManagedController{
		ClusterID:            uint64(clusterID),
		ControllerType:       req.ControllerType,
		InstallMode:          req.InstallMode,
		Namespace:            req.Namespace,
		ReleaseName:          req.ReleaseName,
		ChartRepo:            installer.Chart.Repo,
		ChartName:            installer.Chart.Name,
		ChartVersion:         installer.Chart.Version,
		FeaturesJSON:         string(featuresJSON),
		ValuesHash:           valuesHash,
		AppliedResourcesJSON: string(resourcesJSON),
		Status:               status,
		Health:               health,
		ManagedByOpsHub:      true,
		GatewayClass:         gatewayClass,
		IngressClass:         ingressClass,
		ServiceRef:           serviceRef,
		LastTaskID:           taskID,
		InstalledBy:          uint64(userID),
	}
	var existing k8smodel.TrafficGatewayManagedController
	err := h.db.WithContext(ctx).Where("cluster_id = ? AND controller_type = ?", clusterID, req.ControllerType).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return h.db.WithContext(ctx).Create(&record).Error
	}
	if err != nil {
		return err
	}
	return h.db.WithContext(ctx).Model(&existing).Updates(map[string]any{
		"install_mode":           record.InstallMode,
		"namespace":              record.Namespace,
		"release_name":           record.ReleaseName,
		"chart_repo":             record.ChartRepo,
		"chart_name":             record.ChartName,
		"chart_version":          record.ChartVersion,
		"features_json":          record.FeaturesJSON,
		"values_hash":            record.ValuesHash,
		"applied_resources_json": record.AppliedResourcesJSON,
		"status":                 record.Status,
		"health":                 record.Health,
		"managed_by_ops_hub":     record.ManagedByOpsHub,
		"gateway_class":          record.GatewayClass,
		"ingress_class":          record.IngressClass,
		"service_ref":            record.ServiceRef,
		"last_task_id":           record.LastTaskID,
		"installed_by":           record.InstalledBy,
		"updated_at":             time.Now(),
	}).Error
}

func trafficGatewayManagedPlanHasResource(resources []trafficGatewayManagedResourcePlan, kind string, namespace string, name string) bool {
	for _, res := range resources {
		if res.Kind == kind && res.Namespace == namespace && res.Name == name {
			return true
		}
	}
	return false
}

func (h *AddonHandler) validateTrafficGatewayManagedUninstall(ctx context.Context, clusterID uint, userID uint, req trafficGatewayManagedRequest) error {
	record, err := h.loadTrafficGatewayManagedController(ctx, clusterID, req.ControllerType)
	if err != nil {
		return err
	}
	if !record.ManagedByOpsHub {
		return fmt.Errorf("当前 Controller 不是 OpsHub 托管，拒绝卸载")
	}
	clientset, err := h.clusterService.GetClientsetForUser(ctx, clusterID, userID)
	if err != nil {
		return err
	}
	if record.IngressClass != "" {
		ings, err := clientset.NetworkingV1().Ingresses("").List(ctx, metav1.ListOptions{})
		if err == nil {
			managedResources := trafficGatewayManagedAppliedResourceSet(record.AppliedResourcesJSON)
			for _, ing := range ings.Items {
				if ing.Spec.IngressClassName != nil && *ing.Spec.IngressClassName == record.IngressClass {
					if trafficGatewayManagedResourceIsApplied(managedResources, "Ingress", ing.Namespace, ing.Name) {
						continue
					}
					return fmt.Errorf("IngressClass %s 仍被 Ingress %s/%s 使用", record.IngressClass, ing.Namespace, ing.Name)
				}
			}
		}
	}
	if record.GatewayClass != "" {
		state, err := h.collectTrafficGatewayState(ctx, clusterID, userID)
		if err == nil {
			if blocker := trafficGatewayManagedGatewayAPIUninstallBlocker(record, state.GatewayAPIResources); blocker != "" {
				return fmt.Errorf("%s", blocker)
			}
		}
	}
	return nil
}

func trafficGatewayAPIResourceMentionsGatewayClass(item trafficGatewayAPIResource, class string) bool {
	for _, parent := range item.ParentRefs {
		if fmt.Sprint(parent["gatewayClassName"]) == class {
			return true
		}
	}
	return false
}

func trafficGatewayManagedGatewayAPIUninstallBlocker(record k8smodel.TrafficGatewayManagedController, items []trafficGatewayAPIResource) string {
	if record.GatewayClass == "" {
		return ""
	}
	managedResources := trafficGatewayManagedAppliedResourceSet(record.AppliedResourcesJSON)
	managedGatewaysUsingClass := map[string]bool{}
	for _, item := range items {
		if item.Kind != "Gateway" || item.GatewayClass != record.GatewayClass {
			continue
		}
		if trafficGatewayManagedResourceIsApplied(managedResources, "Gateway", item.Namespace, item.Name) {
			managedGatewaysUsingClass[namespacedKey(item.Namespace, item.Name)] = true
			continue
		}
		return fmt.Sprintf("GatewayClass %s 仍被外部 Gateway %s 使用", record.GatewayClass, resourceKey(item.Namespace, item.Name))
	}
	for _, item := range items {
		if item.Kind != "HTTPRoute" {
			continue
		}
		if trafficGatewayManagedResourceIsApplied(managedResources, "HTTPRoute", item.Namespace, item.Name) {
			continue
		}
		if trafficGatewayAPIResourceMentionsGatewayClass(item, record.GatewayClass) {
			return fmt.Sprintf("GatewayClass %s 仍被外部 HTTPRoute %s 使用", record.GatewayClass, resourceKey(item.Namespace, item.Name))
		}
		if gatewayRef, ok := trafficGatewayHTTPRouteReferencesManagedGateway(item, managedGatewaysUsingClass); ok {
			return fmt.Sprintf("GatewayClass %s 仍被外部 HTTPRoute %s 通过 Gateway %s 使用", record.GatewayClass, resourceKey(item.Namespace, item.Name), gatewayRef)
		}
	}
	return ""
}

func trafficGatewayHTTPRouteReferencesManagedGateway(item trafficGatewayAPIResource, managedGateways map[string]bool) (string, bool) {
	for _, parent := range item.ParentRefs {
		kind := firstNonEmpty(trafficStringFromAny(parent["kind"]), "Gateway")
		if kind != "Gateway" {
			continue
		}
		ns := firstNonEmpty(trafficStringFromAny(parent["namespace"]), item.Namespace)
		name := trafficStringFromAny(parent["name"])
		key := namespacedKey(ns, name)
		if managedGateways[key] {
			return key, true
		}
	}
	return "", false
}

func trafficGatewayManagedAppliedResourceSet(appliedResourcesJSON string) map[string]bool {
	var resources []trafficGatewayManagedResourcePlan
	_ = json.Unmarshal([]byte(appliedResourcesJSON), &resources)
	set := make(map[string]bool, len(resources))
	for _, res := range resources {
		set[trafficGatewayManagedResourcePlanKey(res.Kind, res.Namespace, res.Name)] = true
	}
	return set
}

func trafficGatewayManagedResourceIsApplied(resources map[string]bool, kind string, namespace string, name string) bool {
	return resources[trafficGatewayManagedResourcePlanKey(kind, namespace, name)]
}

func trafficGatewayManagedResourcePlanKey(kind string, namespace string, name string) string {
	return kind + "|" + namespace + "|" + name
}

func (h *AddonHandler) loadTrafficGatewayManagedController(ctx context.Context, clusterID uint, controllerType string) (k8smodel.TrafficGatewayManagedController, error) {
	var record k8smodel.TrafficGatewayManagedController
	err := h.db.WithContext(ctx).Where("cluster_id = ? AND controller_type = ?", clusterID, controllerType).First(&record).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return record, fmt.Errorf("未找到 OpsHub 托管的 %s Controller", controllerType)
	}
	return record, err
}

func (h *AddonHandler) runTrafficGatewayManagedUninstallTask(clusterID uint, userID uint, taskPK uint64, req trafficGatewayManagedRequest) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	task := h.loadAddonTask(ctx, taskPK)
	if task == nil {
		return
	}
	h.markTaskRunning(ctx, task, "validate", 5, "校验入口 Controller 卸载保护")
	record, err := h.loadTrafficGatewayManagedController(ctx, clusterID, req.ControllerType)
	if err != nil {
		h.failAddonTask(ctx, task, err.Error())
		return
	}
	if record.Status == "NotInstalled" {
		h.updateAddonTaskStep(ctx, task, "validate", "succeeded", "Controller 已卸载，无需重复卸载", 30)
		h.updateAddonTaskStep(ctx, task, "delete", "succeeded", "没有需要删除的托管资源", 80)
		if err := h.clearTrafficGatewayManagedRuntimeFields(ctx, &record, task.TaskID); err != nil {
			h.failAddonTask(ctx, task, "保存卸载状态失败: "+err.Error())
			return
		}
		h.updateAddonTaskStep(ctx, task, "persist", "succeeded", "卸载状态已清理", 100)
		h.finishAddonTask(ctx, task, "Succeeded", "")
		h.recordTrafficGatewayManagedTaskAudit(ctx, clusterID, userID, "managed_uninstall", task.ID, "success", "Controller 已卸载，无需重复卸载", req)
		return
	}
	if err := h.validateTrafficGatewayManagedUninstall(ctx, clusterID, userID, req); err != nil {
		h.failAddonTask(ctx, task, err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "validate", "succeeded", "卸载保护已通过，仅删除 OpsHub 托管资源", 15)
	restConfig, err := h.clusterService.GetRESTConfigForUser(ctx, clusterID, userID)
	if err != nil {
		h.failAddonTask(ctx, task, err.Error())
		return
	}
	dyn, err := dynamic.NewForConfig(restConfig)
	if err != nil {
		h.failAddonTask(ctx, task, err.Error())
		return
	}
	mapper, err := trafficGatewayRESTMapper(restConfig)
	if err != nil {
		h.failAddonTask(ctx, task, err.Error())
		return
	}
	var resources []trafficGatewayManagedResourcePlan
	_ = json.Unmarshal([]byte(record.AppliedResourcesJSON), &resources)
	for i := len(resources) - 1; i >= 0; i-- {
		res := resources[i]
		if res.Kind == "Namespace" {
			continue
		}
		obj := &unstructured.Unstructured{}
		obj.SetAPIVersion(trafficGatewayManagedAPIVersionForKind(res.Kind))
		obj.SetKind(res.Kind)
		obj.SetNamespace(res.Namespace)
		obj.SetName(res.Name)
		if err := trafficGatewayManagedDeleteObject(ctx, dyn, mapper, obj); err != nil && !apierrors.IsNotFound(err) {
			h.failAddonTask(ctx, task, fmt.Sprintf("删除 %s/%s 失败: %v", res.Kind, res.Name, err))
			return
		}
	}
	h.updateAddonTaskStep(ctx, task, "delete", "succeeded", "OpsHub 托管资源已删除，namespace 默认保留", 80)
	if err := h.clearTrafficGatewayManagedRuntimeFields(ctx, &record, task.TaskID); err != nil {
		h.failAddonTask(ctx, task, "保存卸载状态失败: "+err.Error())
		return
	}
	h.updateAddonTaskStep(ctx, task, "persist", "succeeded", "卸载状态已保存", 100)
	h.finishAddonTask(ctx, task, "Succeeded", "")
	h.recordTrafficGatewayManagedTaskAudit(ctx, clusterID, userID, "managed_uninstall", task.ID, "success", "", req)
}

func (h *AddonHandler) clearTrafficGatewayManagedRuntimeFields(ctx context.Context, record *k8smodel.TrafficGatewayManagedController, taskID string) error {
	return h.db.WithContext(ctx).Model(record).Updates(map[string]any{
		"status":                 "NotInstalled",
		"health":                 "Unknown",
		"applied_resources_json": "[]",
		"gateway_class":          "",
		"ingress_class":          "",
		"service_ref":            "",
		"values_hash":            "",
		"last_task_id":           taskID,
		"updated_at":             time.Now(),
	}).Error
}

func trafficGatewayManagedDeleteObject(ctx context.Context, client dynamic.Interface, mapper meta.RESTMapper, obj *unstructured.Unstructured) error {
	gvk := obj.GroupVersionKind()
	mapping, err := mapper.RESTMapping(gvk.GroupKind(), gvk.Version)
	if err != nil {
		mapping = trafficGatewayManagedFallbackMapping(gvk)
		if mapping == nil {
			return err
		}
	}
	resource := client.Resource(mapping.Resource)
	if mapping.Scope.Name() == meta.RESTScopeNameNamespace {
		return resource.Namespace(obj.GetNamespace()).Delete(ctx, obj.GetName(), metav1.DeleteOptions{})
	}
	return resource.Delete(ctx, obj.GetName(), metav1.DeleteOptions{})
}

func trafficGatewayManagedAPIVersionForKind(kind string) string {
	switch kind {
	case "Deployment":
		return "apps/v1"
	case "ClusterRole", "ClusterRoleBinding":
		return "rbac.authorization.k8s.io/v1"
	case "IngressClass":
		return "networking.k8s.io/v1"
	case "GatewayClass", "Gateway":
		return "gateway.networking.k8s.io/v1"
	default:
		return "v1"
	}
}

func trafficGatewayManagedTaskSteps(action string) []addonTaskStep {
	switch action {
	case "uninstall":
		return []addonTaskStep{{Key: "validate", Name: "校验卸载保护", Status: "pending"}, {Key: "delete", Name: "删除托管资源", Status: "pending"}, {Key: "persist", Name: "保存状态", Status: "pending"}}
	default:
		return []addonTaskStep{{Key: "preflight", Name: "安装前检查", Status: "pending"}, {Key: "render", Name: "Helm SDK 渲染", Status: "pending"}, {Key: "apply", Name: "Server-side Apply", Status: "pending"}, {Key: "verify", Name: "安装后验证", Status: "pending"}, {Key: "persist", Name: "保存托管状态", Status: "pending"}}
	}
}

func isTrafficGatewayManagedObject(labels map[string]string, annotations map[string]string, controllerType string, releaseName string) bool {
	return labels["opshub.io/addon"] == addonKeyTrafficGateway &&
		labels["opshub.io/managed"] == "true" &&
		(firstNonEmpty(labels["opshub.io/controller-type"], "") == controllerType || labels["app.kubernetes.io/instance"] == releaseName || annotations["opshub.io/field-manager"] == trafficGatewayManagedFieldManager)
}

func trafficGatewayManagedControllerFromModel(record k8smodel.TrafficGatewayManagedController) trafficGatewayManagedControllerItem {
	var features trafficGatewayManagedFeatures
	_ = json.Unmarshal([]byte(record.FeaturesJSON), &features)
	return trafficGatewayManagedControllerItem{
		ID:              record.ID,
		ControllerType:  record.ControllerType,
		InstallMode:     record.InstallMode,
		Namespace:       record.Namespace,
		ReleaseName:     record.ReleaseName,
		Chart:           trafficGatewayManagedChart{Repo: record.ChartRepo, Name: record.ChartName, Version: record.ChartVersion},
		Features:        features,
		ManagedByOpsHub: record.ManagedByOpsHub,
		Status:          record.Status,
		Health:          record.Health,
		GatewayClass:    record.GatewayClass,
		IngressClass:    record.IngressClass,
		ServiceRef:      record.ServiceRef,
		LastTaskID:      record.LastTaskID,
		InstalledBy:     record.InstalledBy,
		CreatedAt:       record.CreatedAt.Format(time.RFC3339),
		UpdatedAt:       record.UpdatedAt.Format(time.RFC3339),
	}
}

func (h *AddonHandler) ensureTrafficGatewayManagedTables(ctx context.Context) error {
	return h.db.WithContext(ctx).AutoMigrate(&k8smodel.TrafficGatewayManagedController{})
}

func (h *AddonHandler) recordTrafficGatewayManagedTaskAudit(ctx context.Context, clusterID uint, userID uint, action string, taskID uint64, result string, message string, payload any) {
	requestJSON, _ := json.Marshal(payload)
	_ = h.db.WithContext(ctx).Create(&k8smodel.TrafficGatewayAudit{
		ClusterID:   uint64(clusterID),
		Action:      action,
		TargetID:    taskID,
		RequestJSON: string(requestJSON),
		Result:      result,
		Message:     trafficGatewayManagedTruncate(message, 1000),
		OperatorID:  uint64(userID),
		CreatedAt:   time.Now(),
	}).Error
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func trafficGatewayManagedTruncate(value string, limit int) string {
	if limit <= 0 || len(value) <= limit {
		return value
	}
	return value[:limit]
}

func trafficGatewayStandardCRDNames() []string {
	return []string{
		"gatewayclasses.gateway.networking.k8s.io",
		"gateways.gateway.networking.k8s.io",
		"httproutes.gateway.networking.k8s.io",
		"referencegrants.gateway.networking.k8s.io",
	}
}
