package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	authv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/yaml"
)

const (
	storageClassTemplateNFS       = "nfs-subdir"
	storageClassTemplateLocalPath = "local-path"
	storageClassTemplateCSI       = "csi-generic"

	envStorageClassTemplateEnabled = "OPSHUB_KUBERNETES_STORAGECLASS_TEMPLATE_ENABLED"
	envStorageClassApplyEnabled    = "OPSHUB_KUBERNETES_STORAGECLASS_APPLY_ENABLED"
)

type storageClassTemplateCapabilities struct {
	FeatureFlags    storageClassTemplateFeatureFlags `json:"featureFlags"`
	PlatformAdmin   bool                             `json:"platformAdmin"`
	RBAC            storageClassTemplateRBAC         `json:"rbac"`
	CanGenerate     bool                             `json:"canGenerate"`
	CanDryRun       bool                             `json:"canDryRun"`
	CanApply        bool                             `json:"canApply"`
	DisabledReasons []string                         `json:"disabledReasons"`
	Templates       []storageClassTemplateOption     `json:"templates"`
}

type storageClassTemplateFeatureFlags struct {
	TemplateEnabled bool `json:"templateEnabled"`
	DryRunEnabled   bool `json:"dryRunEnabled"`
	ApplyEnabled    bool `json:"applyEnabled"`
}

type storageClassTemplateRBAC struct {
	CreateStorageClasses string `json:"createStorageClasses"`
	Reason               string `json:"reason,omitempty"`
}

type storageClassTemplateOption struct {
	Key         string   `json:"key"`
	Name        string   `json:"name"`
	Provisioner string   `json:"provisioner,omitempty"`
	Description string   `json:"description"`
	Parameters  []string `json:"parameters,omitempty"`
}

type storageClassTemplateRequest = service.StorageClassTemplateRequest

type storageClassTemplateRenderResponse struct {
	YAML     string   `json:"yaml"`
	Warnings []string `json:"warnings"`
	Template string   `json:"template"`
	Name     string   `json:"name"`
}

type storageClassTemplateYAMLRequest struct {
	YAML string `json:"yaml" binding:"required"`
}

type storageClassTemplateDryRunResponse struct {
	Valid            bool     `json:"valid"`
	Message          string   `json:"message"`
	StorageClassName string   `json:"storageClassName,omitempty"`
	YAMLHash         string   `json:"yamlHash,omitempty"`
	Warnings         []string `json:"warnings,omitempty"`
	RawError         string   `json:"rawError,omitempty"`
}

type storageClassTemplateApplyResponse struct {
	StorageClassName string   `json:"storageClassName"`
	UID              string   `json:"uid"`
	ResourceVersion  string   `json:"resourceVersion"`
	HistoryID        uint64   `json:"historyId"`
	YAMLHash         string   `json:"yamlHash"`
	Warnings         []string `json:"warnings,omitempty"`
}

func (h *ResourceHandler) GetStorageClassTemplateCapabilities(c *gin.Context) {
	clusterID, ok := parseStorageClassTemplateClusterID(c)
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}

	caps := h.storageClassTemplateCapabilities(c.Request.Context(), clusterID, userID)
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": caps})
}

func (h *ResourceHandler) RenderStorageClassTemplate(c *gin.Context) {
	if _, ok := parseStorageClassTemplateClusterID(c); !ok {
		return
	}
	if _, ok := GetCurrentUserID(c); !ok {
		return
	}
	if !storageClassTemplateEnabled() {
		c.JSON(http.StatusForbidden, gin.H{"code": 403, "message": "StorageClass YAML 模板生成功能未启用"})
		return
	}

	var req storageClassTemplateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "请求参数错误: " + err.Error()})
		return
	}

	yamlText, warnings, err := renderStorageClassTemplateYAML(req)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": storageClassTemplateRenderResponse{
		YAML:     yamlText,
		Warnings: warnings,
		Template: normalizeStorageClassTemplateKey(req.Template),
		Name:     strings.TrimSpace(req.Name),
	}})
}

func (h *ResourceHandler) DryRunStorageClassTemplate(c *gin.Context) {
	clusterID, ok := parseStorageClassTemplateClusterID(c)
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	if !storageClassTemplateEnabled() {
		c.JSON(http.StatusForbidden, gin.H{"code": 403, "message": "StorageClass YAML 模板生成功能未启用"})
		return
	}
	if !h.requireStorageClassTemplateAdmin(c, userID) {
		return
	}

	var req storageClassTemplateYAMLRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "请求参数错误: " + err.Error()})
		return
	}
	sc, normalizedYAML, err := parseStorageClassTemplateYAML(req.YAML)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "YAML 校验失败: " + err.Error(), "data": storageClassTemplateDryRunResponse{Valid: false, RawError: err.Error()}})
		return
	}

	clientset, err := h.clusterService.GetClientsetForUser(c.Request.Context(), uint(clusterID), userID)
	if err != nil {
		if h.handleGetClientsetError(c, err) {
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取集群连接失败: " + err.Error()})
		return
	}
	allowed, reason, err := selfSubjectStorageClassAllowed(c.Request.Context(), clientset, "create")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "权限探测失败: " + err.Error()})
		return
	}
	if !allowed {
		c.JSON(http.StatusForbidden, gin.H{"code": 403, "message": firstNonEmpty(reason, "当前 Kubernetes 凭据无 storageclasses create 权限")})
		return
	}

	if _, err := dryRunCreateStorageClass(c.Request.Context(), clientset, sc); err != nil {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"code": http.StatusUnprocessableEntity, "message": "StorageClass dry-run 未通过: " + err.Error(), "data": storageClassTemplateDryRunResponse{
			Valid:            false,
			Message:          "StorageClass dry-run 未通过",
			StorageClassName: sc.Name,
			YAMLHash:         sha256Hex(normalizedYAML),
			RawError:         err.Error(),
		}})
		return
	}

	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "dry-run 通过，未修改集群资源", "data": storageClassTemplateDryRunResponse{
		Valid:            true,
		Message:          "dry-run 通过，未修改集群资源",
		StorageClassName: sc.Name,
		YAMLHash:         sha256Hex(normalizedYAML),
	}})
}

func (h *ResourceHandler) ApplyStorageClassTemplate(c *gin.Context) {
	if h.legacyStorageWriteMigration(c, "StorageClass", "create") {
		return
	}
	clusterID, ok := parseStorageClassTemplateClusterID(c)
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	if !h.requireStorageClassCreatePolicy(c, userID) {
		return
	}

	var req storageClassTemplateYAMLRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "请求参数错误: " + err.Error()})
		return
	}
	sc, normalizedYAML, err := parseStorageClassTemplateYAML(req.YAML)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "YAML 校验失败: " + err.Error()})
		return
	}

	clientset, err := h.clusterService.GetClientsetForUser(c.Request.Context(), uint(clusterID), userID)
	if err != nil {
		if h.handleGetClientsetError(c, err) {
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取集群连接失败: " + err.Error()})
		return
	}
	allowed, reason, err := selfSubjectStorageClassAllowed(c.Request.Context(), clientset, "create")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "权限探测失败: " + err.Error()})
		return
	}
	if !allowed {
		c.JSON(http.StatusForbidden, gin.H{"code": 403, "message": firstNonEmpty(reason, "当前 Kubernetes 凭据无 storageclasses create 权限")})
		return
	}

	target, desc := storageClassTemplateYAMLTarget(clusterID, sc.Name)
	if _, err := dryRunCreateStorageClass(c.Request.Context(), clientset, sc); err != nil {
		h.recordResourceYAMLHistory(c, target, desc, "create", userID, nil, submittedResourceYAMLSnapshot(normalizedYAML, desc), []string{"StorageClass 创建 dry-run 未通过"}, false, err.Error())
		c.JSON(http.StatusUnprocessableEntity, gin.H{"code": http.StatusUnprocessableEntity, "message": "StorageClass dry-run 未通过，已拒绝提交: " + err.Error()})
		return
	}

	created, err := createStorageClass(c.Request.Context(), clientset, sc)
	if err != nil {
		h.recordResourceYAMLHistory(c, target, desc, "create", userID, nil, submittedResourceYAMLSnapshot(normalizedYAML, desc), []string{"StorageClass 创建失败"}, false, err.Error())
		if apierrors.IsAlreadyExists(err) {
			c.JSON(http.StatusConflict, gin.H{"code": 409, "message": "StorageClass 已存在: " + sc.Name})
			return
		}
		handleResourceYAMLK8sError(c, err, "StorageClass")
		return
	}

	after := submittedResourceYAMLSnapshot(normalizedYAML, desc)
	after.UID = string(created.UID)
	after.ResourceVersion = created.ResourceVersion
	historyID := h.recordResourceYAMLHistory(c, target, desc, "create", userID, nil, after, []string{"StorageClass YAML 模板创建"}, true, "")
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "StorageClass 创建成功", "data": storageClassTemplateApplyResponse{
		StorageClassName: created.Name,
		UID:              string(created.UID),
		ResourceVersion:  created.ResourceVersion,
		HistoryID:        historyID,
		YAMLHash:         sha256Hex(normalizedYAML),
	}})
}

func parseStorageClassTemplateClusterID(c *gin.Context) (int, bool) {
	value := c.Param("id")
	if strings.TrimSpace(value) == "" {
		value = c.Query("clusterId")
	}
	clusterID, err := strconvAtoiPositive(value)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "无效的集群ID"})
		return 0, false
	}
	return clusterID, true
}

func strconvAtoiPositive(value string) (int, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, fmt.Errorf("empty")
	}
	var out int
	for _, ch := range value {
		if ch < '0' || ch > '9' {
			return 0, fmt.Errorf("invalid")
		}
		out = out*10 + int(ch-'0')
	}
	if out <= 0 {
		return 0, fmt.Errorf("invalid")
	}
	return out, nil
}

func (h *ResourceHandler) storageClassTemplateCapabilities(ctx context.Context, clusterID int, userID uint) storageClassTemplateCapabilities {
	templateEnabled := storageClassTemplateEnabled()
	applyEnabled := storageClassApplyEnabled()
	platformAdmin, adminErr := h.isPlatformAdmin(ctx, userID)
	rbacStatus := storageClassTemplateRBAC{CreateStorageClasses: "unknown"}

	if templateEnabled {
		if clientset, err := h.clusterService.GetClientsetForUser(ctx, uint(clusterID), userID); err == nil {
			allowed, reason, err := selfSubjectStorageClassAllowed(ctx, clientset, "create")
			if err != nil {
				rbacStatus.Reason = err.Error()
			} else if allowed {
				rbacStatus.CreateStorageClasses = "allowed"
				rbacStatus.Reason = reason
			} else {
				rbacStatus.CreateStorageClasses = "denied"
				rbacStatus.Reason = reason
			}
		}
	}

	reasons := []string{}
	if !templateEnabled {
		reasons = append(reasons, "StorageClass YAML 模板功能未启用")
	}
	if adminErr != nil {
		reasons = append(reasons, "无法确认平台管理员身份: "+adminErr.Error())
	} else if !platformAdmin {
		reasons = append(reasons, "提交和 dry-run 仅对平台管理员开放")
	}
	if rbacStatus.CreateStorageClasses != "allowed" {
		reasons = append(reasons, "当前 Kubernetes 凭据无 storageclasses create 权限")
	}
	if !applyEnabled {
		reasons = append(reasons, "StorageClass 提交 feature flag 未开启")
	}

	canDryRun := templateEnabled && platformAdmin && rbacStatus.CreateStorageClasses == "allowed"
	return storageClassTemplateCapabilities{
		FeatureFlags: storageClassTemplateFeatureFlags{
			TemplateEnabled: templateEnabled,
			DryRunEnabled:   templateEnabled,
			ApplyEnabled:    applyEnabled,
		},
		PlatformAdmin:   platformAdmin,
		RBAC:            rbacStatus,
		CanGenerate:     templateEnabled,
		CanDryRun:       canDryRun,
		CanApply:        false,
		DisabledReasons: append(reasons, "直接提交已迁移到存储预检查计划与任务，请使用存储管理新入口"),
		Templates:       storageClassTemplateOptions(),
	}
}

func (h *ResourceHandler) requireStorageClassTemplateAdmin(c *gin.Context, userID uint) bool {
	platformAdmin, err := h.isPlatformAdmin(c.Request.Context(), userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取用户角色失败: " + err.Error()})
		return false
	}
	if !platformAdmin {
		c.JSON(http.StatusForbidden, gin.H{"code": 403, "message": "权限不足：StorageClass dry-run 和提交仅限平台管理员"})
		return false
	}
	return true
}

func (h *ResourceHandler) isPlatformAdmin(ctx context.Context, userID uint) (bool, error) {
	if h.db == nil {
		return false, nil
	}
	return service.CurrentPlatformAdministrator(ctx, h.db, userID)
}

func storageClassTemplateEnabled() bool {
	return envBoolDefault(envStorageClassTemplateEnabled, true)
}

func storageClassApplyEnabled() bool {
	return envBoolDefault(envStorageClassApplyEnabled, false)
}

func envBoolDefault(key string, fallback bool) bool {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	switch strings.ToLower(value) {
	case "1", "true", "yes", "y", "on", "enabled":
		return true
	case "0", "false", "no", "n", "off", "disabled":
		return false
	default:
		return fallback
	}
}

func storageClassTemplateOptions() []storageClassTemplateOption {
	return []storageClassTemplateOption{
		{
			Key:         storageClassTemplateNFS,
			Name:        "NFS Subdir",
			Provisioner: "cluster.local/nfs-subdir-external-provisioner",
			Description: "适用于已安装 nfs-subdir-external-provisioner 的集群，只生成 StorageClass 对象。",
			Parameters:  []string{"archiveOnDelete", "onDelete", "pathPattern"},
		},
		{
			Key:         storageClassTemplateLocalPath,
			Name:        "local-path",
			Provisioner: "rancher.io/local-path",
			Description: "适用于已安装 local-path-provisioner 的单集群本地路径动态供应。",
			Parameters:  []string{"nodePath"},
		},
		{
			Key:         storageClassTemplateCSI,
			Name:        "通用 CSI",
			Description: "适用于明确知道 CSI driver 和白名单参数的场景。",
			Parameters:  []string{"type", "fsType", "encrypted", "iops", "throughput", "csi.storage.k8s.io/fstype"},
		},
	}
}

func renderStorageClassTemplateYAML(req storageClassTemplateRequest) (string, []string, error) {
	return service.RenderStorageClassTemplate(req)
}

func normalizeStorageClassTemplateKey(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	value = strings.ReplaceAll(value, "_", "-")
	switch value {
	case "nfs", "nfs-subdir-external-provisioner":
		return storageClassTemplateNFS
	case "local", "localpath":
		return storageClassTemplateLocalPath
	case "csi", "generic-csi":
		return storageClassTemplateCSI
	default:
		return value
	}
}

func defaultStorageClassProvisioner(templateKey string) string {
	switch templateKey {
	case storageClassTemplateNFS:
		return "cluster.local/nfs-subdir-external-provisioner"
	case storageClassTemplateLocalPath:
		return "rancher.io/local-path"
	default:
		return ""
	}
}

func normalizeStorageClassReclaimPolicy(value string) corev1.PersistentVolumeReclaimPolicy {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "retain":
		return corev1.PersistentVolumeReclaimRetain
	default:
		return corev1.PersistentVolumeReclaimDelete
	}
}

func normalizeStorageClassBindingMode(value string) storagev1.VolumeBindingMode {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "waitforfirstconsumer", "wait_for_first_consumer":
		return storagev1.VolumeBindingWaitForFirstConsumer
	default:
		return storagev1.VolumeBindingImmediate
	}
}

func defaultAllowVolumeExpansion(templateKey string) bool {
	return templateKey != storageClassTemplateLocalPath
}

func sanitizeStorageClassTemplateParameters(templateKey string, params map[string]string) (map[string]string, []string, error) {
	out := map[string]string{}
	warnings := []string{}
	allowed := storageClassTemplateAllowedParameters(templateKey)
	for key, value := range params {
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if key == "" || value == "" {
			continue
		}
		if storageClassSensitiveKey(key) {
			return nil, nil, fmt.Errorf("参数 %s 命中敏感字段策略，不能写入模板", key)
		}
		if _, ok := allowed[key]; !ok {
			warnings = append(warnings, fmt.Sprintf("参数 %s 不在 %s 模板白名单内，已忽略", key, templateKey))
			continue
		}
		out[key] = value
	}
	sort.Strings(warnings)
	return out, warnings, nil
}

func storageClassTemplateAllowedParameters(templateKey string) map[string]struct{} {
	values := []string{}
	switch templateKey {
	case storageClassTemplateNFS:
		values = []string{"archiveOnDelete", "onDelete", "pathPattern"}
	case storageClassTemplateLocalPath:
		values = []string{"nodePath"}
	case storageClassTemplateCSI:
		values = []string{"type", "fsType", "encrypted", "iops", "throughput", "zones", "csi.storage.k8s.io/fstype"}
	}
	out := make(map[string]struct{}, len(values))
	for _, value := range values {
		out[value] = struct{}{}
	}
	return out
}

var storageClassSensitivePattern = regexp.MustCompile(`(?i)(secret|password|passwd|token|credential|accesskey|secretkey|privatekey|csi\.storage\.k8s\.io/.*secret|storage\.kubernetes\.io/csiprovisioneridentity)`)

func storageClassSensitiveKey(key string) bool {
	return storageClassSensitivePattern.MatchString(strings.TrimSpace(key))
}

func cleanStorageClassStringMap(input map[string]string) map[string]string {
	out := map[string]string{}
	for key, value := range input {
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if key == "" || value == "" || storageClassSensitiveKey(key) {
			continue
		}
		out[key] = value
	}
	return out
}

func cleanStorageClassStringList(input []string) []string {
	seen := map[string]struct{}{}
	out := []string{}
	for _, value := range input {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}

func nilIfEmptyMap(input map[string]string) map[string]string {
	if len(input) == 0 {
		return nil
	}
	return input
}

func validateStorageClassName(name string) error {
	if name == "" {
		return fmt.Errorf("StorageClass 名称不能为空")
	}
	if problems := validation.IsDNS1123Subdomain(name); len(problems) > 0 {
		return fmt.Errorf("StorageClass 名称不合法: %s", strings.Join(problems, "; "))
	}
	return nil
}

func parseStorageClassTemplateYAML(yamlText string) (*storagev1.StorageClass, string, error) {
	parsed, err := parseResourceYAMLDocument(yamlText)
	if err != nil {
		return nil, "", err
	}
	if apiVersion, _ := parsed["apiVersion"].(string); apiVersion != "storage.k8s.io/v1" {
		return nil, "", fmt.Errorf("apiVersion 必须为 storage.k8s.io/v1")
	}
	if kind, _ := parsed["kind"].(string); kind != "StorageClass" {
		return nil, "", fmt.Errorf("kind 必须为 StorageClass")
	}
	metadata, ok := parsed["metadata"].(map[string]interface{})
	if !ok {
		return nil, "", fmt.Errorf("缺少 metadata")
	}
	name, _ := metadata["name"].(string)
	if err := validateStorageClassName(name); err != nil {
		return nil, "", err
	}
	if namespace, _ := metadata["namespace"].(string); strings.TrimSpace(namespace) != "" {
		return nil, "", fmt.Errorf("StorageClass 是集群级资源，metadata.namespace 必须为空")
	}
	parameters, _ := parsed["parameters"].(map[string]interface{})
	for key := range parameters {
		if storageClassSensitiveKey(key) {
			return nil, "", fmt.Errorf("parameters.%s 命中敏感字段策略", key)
		}
	}
	normalizedBytes, err := yaml.Marshal(parsed)
	if err != nil {
		return nil, "", fmt.Errorf("序列化 YAML 失败: %w", err)
	}
	jsonBytes, err := json.Marshal(parsed)
	if err != nil {
		return nil, "", fmt.Errorf("序列化 YAML 对象失败: %w", err)
	}
	var sc storagev1.StorageClass
	if err := json.Unmarshal(jsonBytes, &sc); err != nil {
		return nil, "", fmt.Errorf("解析 StorageClass 失败: %w", err)
	}
	return &sc, string(normalizedBytes), nil
}

func dryRunCreateStorageClass(ctx context.Context, clientset kubernetes.Interface, sc *storagev1.StorageClass) (*storagev1.StorageClass, error) {
	return clientset.StorageV1().StorageClasses().Create(ctx, sc, metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}, FieldValidation: "Strict"})
}

func createStorageClass(ctx context.Context, clientset kubernetes.Interface, sc *storagev1.StorageClass) (*storagev1.StorageClass, error) {
	return clientset.StorageV1().StorageClasses().Create(ctx, sc, metav1.CreateOptions{FieldValidation: "Strict"})
}

func selfSubjectStorageClassAllowed(ctx context.Context, clientset kubernetes.Interface, verb string) (bool, string, error) {
	review := &authv1.SelfSubjectAccessReview{Spec: authv1.SelfSubjectAccessReviewSpec{ResourceAttributes: &authv1.ResourceAttributes{
		Verb:     verb,
		Group:    "storage.k8s.io",
		Resource: "storageclasses",
	}}}
	result, err := clientset.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, review, metav1.CreateOptions{})
	if err != nil {
		return false, "", err
	}
	return result.Status.Allowed, result.Status.Reason, nil
}

func storageClassTemplateYAMLTarget(clusterID int, name string) (ResourceYAMLTarget, ResourceYAMLDescriptor) {
	desc := resourceYAMLDescriptors[resourceYAMLDescriptorKey("storage.k8s.io", "v1", "storageclasses", "StorageClass")]
	target := ResourceYAMLTarget{
		ClusterID:  clusterID,
		APIGroup:   "storage.k8s.io",
		APIVersion: "storage.k8s.io/v1",
		Version:    "v1",
		Resource:   "storageclasses",
		Kind:       "StorageClass",
		Name:       name,
		Namespaced: false,
	}
	return target, desc
}
