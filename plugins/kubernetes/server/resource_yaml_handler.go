// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy of
// this software and associated documentation files (the "Software"), to deal in
// the Software without restriction, including without limitation the rights to
// use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of
// the Software, and to permit persons to whom the Software is furnished to do so,
// subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
// SOFTWARE.

package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	k8syaml "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/yaml"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

const (
	resourceYAMLModeMergePatch = "mergePatch"
	resourceYAMLRedactedValue  = "<redacted>"
	resourceYAMLHistoryMaxSize = 1024 * 1024
)

type ResourceYAMLTarget struct {
	ClusterID       int    `json:"clusterId"`
	APIGroup        string `json:"apiGroup"`
	APIVersion      string `json:"apiVersion"`
	Version         string `json:"version"`
	Resource        string `json:"resource"`
	Kind            string `json:"kind"`
	Name            string `json:"name"`
	Namespace       string `json:"namespace"`
	Namespaced      bool   `json:"namespaced"`
	UID             string `json:"uid"`
	ResourceVersion string `json:"resourceVersion"`
	Title           string `json:"title"`
	Sensitive       bool   `json:"sensitive"`
}

type ResourceYAMLRequest struct {
	Target      ResourceYAMLTarget `json:"target" binding:"required"`
	YAML        string             `json:"yaml" binding:"required"`
	Mode        string             `json:"mode"`
	DiffSummary []string           `json:"diffSummary"`
}

type ResourceYAMLRollbackRequest struct {
	Target          ResourceYAMLTarget `json:"target" binding:"required"`
	HistoryID       uint64             `json:"historyId" binding:"required"`
	ResourceVersion string             `json:"resourceVersion"`
}

type ResourceYAMLDescriptor struct {
	APIGroup      string
	Version       string
	Resource      string
	Kind          string
	Namespaced    bool
	AllowEdit     bool
	AllowHistory  bool
	AllowRollback bool
	Sensitive     bool
}

type resourceYAMLSnapshot struct {
	YAML            string
	UID             string
	ResourceVersion string
	Object          *unstructured.Unstructured
	Redacted        bool
}

type resourceYAMLWarningCollector struct {
	mu       sync.Mutex
	warnings []string
	seen     map[string]struct{}
}

func newResourceYAMLWarningCollector() *resourceYAMLWarningCollector {
	return &resourceYAMLWarningCollector{seen: map[string]struct{}{}}
}

func (w *resourceYAMLWarningCollector) HandleWarningHeader(code int, agent string, text string) {
	w.mu.Lock()
	defer w.mu.Unlock()

	message := strings.TrimSpace(text)
	if message == "" {
		return
	}
	if _, ok := w.seen[message]; ok {
		return
	}
	w.seen[message] = struct{}{}
	w.warnings = append(w.warnings, message)
}

func (w *resourceYAMLWarningCollector) List() []string {
	if w == nil {
		return []string{}
	}
	w.mu.Lock()
	defer w.mu.Unlock()

	out := make([]string, len(w.warnings))
	copy(out, w.warnings)
	return out
}

var resourceYAMLDescriptors = map[string]ResourceYAMLDescriptor{}

func init() {
	registerResourceYAMLDescriptor("", "v1", "configmaps", "ConfigMap", true, true, true, true, false)
	registerResourceYAMLDescriptor("", "v1", "secrets", "Secret", true, true, true, false, true)
	registerResourceYAMLDescriptor("", "v1", "services", "Service", true, true, true, true, false)
	registerResourceYAMLDescriptor("", "v1", "endpoints", "Endpoints", true, true, true, true, false)
	registerResourceYAMLDescriptor("", "v1", "resourcequotas", "ResourceQuota", true, true, true, true, false)
	registerResourceYAMLDescriptor("", "v1", "limitranges", "LimitRange", true, true, true, true, false)
	registerResourceYAMLDescriptor("", "v1", "persistentvolumeclaims", "PersistentVolumeClaim", true, true, true, true, false)
	registerResourceYAMLDescriptor("", "v1", "persistentvolumes", "PersistentVolume", false, true, true, true, false)
	registerResourceYAMLDescriptor("", "v1", "namespaces", "Namespace", false, true, true, true, false)
	registerResourceYAMLDescriptor("", "v1", "nodes", "Node", false, true, true, true, false)
	registerResourceYAMLDescriptor("", "v1", "serviceaccounts", "ServiceAccount", true, true, true, true, false)
	registerResourceYAMLDescriptor("networking.k8s.io", "v1", "ingresses", "Ingress", true, true, true, true, false)
	registerResourceYAMLDescriptor("networking.k8s.io", "v1", "networkpolicies", "NetworkPolicy", true, true, true, true, false)
	registerResourceYAMLDescriptor("autoscaling", "v1", "horizontalpodautoscalers", "HorizontalPodAutoscaler", true, true, true, true, false)
	registerResourceYAMLDescriptor("policy", "v1", "poddisruptionbudgets", "PodDisruptionBudget", true, true, true, true, false)
	registerResourceYAMLDescriptor("storage.k8s.io", "v1", "storageclasses", "StorageClass", false, true, true, true, false)
	registerResourceYAMLDescriptor("rbac.authorization.k8s.io", "v1", "roles", "Role", true, true, true, true, false)
	registerResourceYAMLDescriptor("rbac.authorization.k8s.io", "v1", "rolebindings", "RoleBinding", true, true, true, true, false)
	registerResourceYAMLDescriptor("rbac.authorization.k8s.io", "v1", "clusterroles", "ClusterRole", false, true, true, true, false)
	registerResourceYAMLDescriptor("rbac.authorization.k8s.io", "v1", "clusterrolebindings", "ClusterRoleBinding", false, true, true, true, false)
}

func registerResourceYAMLDescriptor(apiGroup, version, resource, kind string, namespaced, allowEdit, allowHistory, allowRollback, sensitive bool) {
	desc := ResourceYAMLDescriptor{
		APIGroup:      apiGroup,
		Version:       version,
		Resource:      resource,
		Kind:          kind,
		Namespaced:    namespaced,
		AllowEdit:     allowEdit,
		AllowHistory:  allowHistory,
		AllowRollback: allowRollback,
		Sensitive:     sensitive,
	}
	resourceYAMLDescriptors[resourceYAMLDescriptorKey(apiGroup, version, resource, kind)] = desc
}

func resourceYAMLDescriptorKey(apiGroup, version, resource, kind string) string {
	return strings.Join([]string{apiGroup, version, strings.ToLower(resource), kind}, "|")
}

// GetResourceYAML returns sanitized YAML for an allowlisted Kubernetes resource.
func (h *ResourceHandler) GetResourceYAML(c *gin.Context) {
	target, desc, ok := h.parseAndValidateResourceYAMLQuery(c)
	if !ok {
		return
	}

	currentUserID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}

	client, warnings, err := h.getResourceYAMLDynamicClient(c, target.ClusterID, currentUserID)
	if err != nil {
		return
	}

	live, err := h.getResourceYAMLLive(c.Request.Context(), client, desc, target)
	if err != nil {
		handleResourceYAMLK8sError(c, err, desc.Kind)
		return
	}

	snapshot, err := buildResourceYAMLSnapshot(live, desc)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "序列化 YAML 失败: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"message": "success",
		"data": gin.H{
			"yaml":            snapshot.YAML,
			"uid":             snapshot.UID,
			"resourceVersion": snapshot.ResourceVersion,
			"redacted":        snapshot.Redacted,
			"warnings":        warnings.List(),
			"target":          target.withLiveIdentity(snapshot),
		},
	})
}

// DryRunResourceYAML validates and dry-runs a YAML patch without changing the resource.
func (h *ResourceHandler) DryRunResourceYAML(c *gin.Context) {
	req, desc, ok := h.parseAndValidateResourceYAMLRequest(c, true)
	if !ok {
		return
	}

	currentUserID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}

	client, warnings, err := h.getResourceYAMLDynamicClient(c, req.Target.ClusterID, currentUserID)
	if err != nil {
		return
	}

	live, err := h.getResourceYAMLLive(c.Request.Context(), client, desc, req.Target)
	if err != nil {
		handleResourceYAMLK8sError(c, err, desc.Kind)
		return
	}

	if err := validateResourceYAMLLiveIdentity(req.Target, live, true); err != nil {
		writeResourceYAMLConflict(c, err, live)
		return
	}

	patchData, err := buildResourceYAMLJSONPatchData(req.Target, desc, live, req.YAML)
	if err != nil {
		if storageDomainError(c, err) {
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "预检查失败: " + resourceYAMLSafeError(desc, err), "data": gin.H{"valid": false, "rawError": resourceYAMLSafeError(desc, err)}})
		return
	}

	_, err = h.patchResourceYAML(c.Request.Context(), client, desc, req.Target, patchData, true)
	if err != nil {
		if storageDomainError(c, err) {
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "预检查失败: " + resourceYAMLSafeError(desc, err), "data": gin.H{"valid": false, "rawError": resourceYAMLSafeError(desc, err)}})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"message": "预检查通过，未修改集群资源",
		"data": gin.H{
			"valid":    true,
			"message":  "预检查通过，未修改集群资源",
			"warnings": warnings.List(),
		},
	})
}

// UpdateResourceYAML applies a YAML patch to an allowlisted Kubernetes resource.
func (h *ResourceHandler) UpdateResourceYAML(c *gin.Context) {
	req, desc, ok := h.parseAndValidateResourceYAMLRequest(c, true)
	if !ok {
		return
	}
	if !desc.AllowEdit {
		c.JSON(http.StatusForbidden, gin.H{"code": 403, "message": "该资源暂不允许 YAML 编辑"})
		return
	}

	currentUserID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}

	client, warnings, err := h.getResourceYAMLDynamicClient(c, req.Target.ClusterID, currentUserID)
	if err != nil {
		return
	}

	live, err := h.getResourceYAMLLive(c.Request.Context(), client, desc, req.Target)
	if err != nil {
		handleResourceYAMLK8sError(c, err, desc.Kind)
		return
	}

	beforeSnapshot, err := buildResourceYAMLSnapshot(live, desc)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "序列化当前 YAML 失败: " + resourceYAMLSafeError(desc, err)})
		return
	}

	if err := validateResourceYAMLLiveIdentity(req.Target, live, true); err != nil {
		writeResourceYAMLConflict(c, err, live)
		return
	}

	patchData, err := buildResourceYAMLJSONPatchData(req.Target, desc, live, req.YAML)
	if err != nil {
		h.recordResourceYAMLHistory(c, req.Target, desc, "update", currentUserID, beforeSnapshot, submittedResourceYAMLSnapshot(req.YAML, desc), req.DiffSummary, false, resourceYAMLSafeError(desc, err))
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "YAML 校验失败: " + resourceYAMLSafeError(desc, err)})
		return
	}

	if _, err := h.patchResourceYAML(c.Request.Context(), client, desc, req.Target, patchData, true); err != nil {
		if storageDomainError(c, err) {
			return
		}
		h.recordResourceYAMLHistory(c, req.Target, desc, "update", currentUserID, beforeSnapshot, submittedResourceYAMLSnapshot(req.YAML, desc), req.DiffSummary, false, resourceYAMLSafeError(desc, err))
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "预检查失败: " + resourceYAMLSafeError(desc, err)})
		return
	}

	updated, err := h.patchResourceYAML(c.Request.Context(), client, desc, req.Target, patchData, false)
	if err != nil {
		h.recordResourceYAMLHistory(c, req.Target, desc, "update", currentUserID, beforeSnapshot, submittedResourceYAMLSnapshot(req.YAML, desc), req.DiffSummary, false, resourceYAMLSafeError(desc, err))
		handleResourceYAMLK8sError(c, err, desc.Kind)
		return
	}

	afterSnapshot, err := buildResourceYAMLSnapshot(updated, desc)
	if err != nil {
		afterSnapshot = submittedResourceYAMLSnapshot(req.YAML, desc)
		afterSnapshot.UID = string(updated.GetUID())
		afterSnapshot.ResourceVersion = updated.GetResourceVersion()
	}
	historyID := h.recordResourceYAMLHistory(c, req.Target, desc, "update", currentUserID, beforeSnapshot, afterSnapshot, req.DiffSummary, true, "")

	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"message": "更新成功",
		"data": gin.H{
			"needRefresh":     true,
			"historyId":       historyID,
			"yaml":            afterSnapshot.YAML,
			"uid":             afterSnapshot.UID,
			"resourceVersion": afterSnapshot.ResourceVersion,
			"redacted":        afterSnapshot.Redacted,
			"warnings":        warnings.List(),
		},
	})
}

// ListResourceYAMLHistory lists YAML change history for an allowlisted resource.
func (h *ResourceHandler) ListResourceYAMLHistory(c *gin.Context) {
	target, desc, ok := h.parseAndValidateResourceYAMLQuery(c)
	if !ok {
		return
	}
	if !desc.AllowHistory {
		c.JSON(http.StatusForbidden, gin.H{"code": 403, "message": "该资源暂不支持 YAML 历史"})
		return
	}

	if !h.ensureResourceYAMLGetPermission(c, target, desc) {
		return
	}

	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "20"))
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}

	query := h.resourceYAMLHistoryQuery(c, target, desc)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "查询 YAML 历史失败: " + err.Error()})
		return
	}

	var histories []model.ResourceYAMLHistory
	if err := query.
		Select("id, cluster_id, api_group, api_version, version, resource, kind, namespace, resource_name, uid, operation, operator_id, operator_name, yaml_hash_before, yaml_hash_after, diff_summary, resource_version_before, resource_version_after, redacted, success, error_message, request_id, client_ip, created_at, updated_at").
		Order("created_at DESC, id DESC").
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&histories).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "查询 YAML 历史失败: " + err.Error()})
		return
	}

	if desc.Sensitive {
		for i := range histories {
			redactSecretHistory(&histories[i])
		}
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": gin.H{"items": histories, "total": total, "page": page, "pageSize": pageSize}})
}

// GetResourceYAMLHistory returns one YAML history record after checking live get permission.
func (h *ResourceHandler) GetResourceYAMLHistory(c *gin.Context) {
	target, desc, ok := h.parseAndValidateResourceYAMLQuery(c)
	if !ok {
		return
	}
	if !h.ensureResourceYAMLGetPermission(c, target, desc) {
		return
	}

	historyID, err := strconv.ParseUint(c.Param("historyId"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "无效的历史ID"})
		return
	}

	var history model.ResourceYAMLHistory
	if err := h.resourceYAMLHistoryQuery(c, target, desc).
		Where("id = ?", historyID).
		First(&history).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"code": 404, "message": "YAML 历史记录不存在"})
		return
	}

	if desc.Sensitive {
		redactSecretHistory(&history)
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": history})
}

// RollbackResourceYAML rolls a resource back to a successful history version.
func (h *ResourceHandler) RollbackResourceYAML(c *gin.Context) {
	var req ResourceYAMLRollbackRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "请求参数错误: " + err.Error()})
		return
	}

	target, desc, err := validateResourceYAMLTarget(req.Target)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": err.Error()})
		return
	}
	if !desc.AllowRollback || desc.Sensitive {
		c.JSON(http.StatusForbidden, gin.H{"code": 403, "message": "该资源暂不支持 YAML 回滚"})
		return
	}
	if strings.TrimSpace(req.ResourceVersion) != "" {
		target.ResourceVersion = strings.TrimSpace(req.ResourceVersion)
	}

	if storageYAMLResource(target.Resource) && (target.UID == "" || target.ResourceVersion == "") {
		c.JSON(400, gin.H{"code": 400, "message": "存储回滚必须携带当前 UID 与 resourceVersion"})
		return
	}
	currentUserID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}

	client, warnings, err := h.getResourceYAMLDynamicClient(c, target.ClusterID, currentUserID)
	if err != nil {
		return
	}

	live, err := h.getResourceYAMLLive(c.Request.Context(), client, desc, target)
	if err != nil {
		handleResourceYAMLK8sError(c, err, desc.Kind)
		return
	}

	beforeSnapshot, err := buildResourceYAMLSnapshot(live, desc)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "序列化当前 YAML 失败: " + err.Error()})
		return
	}
	if err := validateResourceYAMLLiveIdentity(target, live, true); err != nil {
		writeResourceYAMLConflict(c, err, live)
		return
	}
	if target.ResourceVersion != "" && beforeSnapshot.ResourceVersion != target.ResourceVersion {
		writeResourceYAMLConflict(c, fmt.Errorf("resourceVersion conflict"), live)
		return
	}

	var history model.ResourceYAMLHistory
	if err := h.resourceYAMLHistoryQuery(c, target, desc).
		Where("id = ? AND success = ?", req.HistoryID, true).
		First(&history).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"code": 404, "message": "可回滚的 YAML 历史记录不存在"})
		return
	}
	if strings.TrimSpace(history.AfterYAML) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "历史记录没有可回滚的 YAML 内容"})
		return
	}
	if history.UID != "" && history.UID != beforeSnapshot.UID {
		c.JSON(http.StatusConflict, gin.H{"code": 409, "message": "当前资源 UID 与历史记录不一致，可能已被删除并重建，已拒绝回滚"})
		return
	}

	rollbackTarget := target
	rollbackTarget.UID = beforeSnapshot.UID
	rollbackTarget.ResourceVersion = beforeSnapshot.ResourceVersion
	patchData, err := buildResourceYAMLJSONPatchData(rollbackTarget, desc, live, history.AfterYAML)
	if err != nil {
		h.recordResourceYAMLHistory(c, target, desc, "rollback", currentUserID, beforeSnapshot, &resourceYAMLSnapshot{YAML: history.AfterYAML, Redacted: desc.Sensitive}, []string{fmt.Sprintf("回滚到历史记录 #%d", req.HistoryID)}, false, err.Error())
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "回滚 YAML 校验失败: " + err.Error()})
		return
	}
	if _, err := h.patchResourceYAML(c.Request.Context(), client, desc, rollbackTarget, patchData, true); err != nil {
		if storageDomainError(c, err) {
			return
		}
		h.recordResourceYAMLHistory(c, target, desc, "rollback", currentUserID, beforeSnapshot, &resourceYAMLSnapshot{YAML: history.AfterYAML, Redacted: desc.Sensitive}, []string{fmt.Sprintf("回滚到历史记录 #%d", req.HistoryID)}, false, err.Error())
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "回滚预检查失败: " + err.Error()})
		return
	}
	updated, err := h.patchResourceYAML(c.Request.Context(), client, desc, rollbackTarget, patchData, false)
	if err != nil {
		h.recordResourceYAMLHistory(c, target, desc, "rollback", currentUserID, beforeSnapshot, &resourceYAMLSnapshot{YAML: history.AfterYAML, Redacted: desc.Sensitive}, []string{fmt.Sprintf("回滚到历史记录 #%d", req.HistoryID)}, false, err.Error())
		handleResourceYAMLK8sError(c, err, desc.Kind)
		return
	}

	afterSnapshot, err := buildResourceYAMLSnapshot(updated, desc)
	if err != nil {
		afterSnapshot = &resourceYAMLSnapshot{YAML: history.AfterYAML, UID: string(updated.GetUID()), ResourceVersion: updated.GetResourceVersion(), Redacted: desc.Sensitive}
	}
	historyID := h.recordResourceYAMLHistory(c, target, desc, "rollback", currentUserID, beforeSnapshot, afterSnapshot, []string{fmt.Sprintf("回滚到历史记录 #%d", req.HistoryID)}, true, "")

	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"message": "回滚成功",
		"data": gin.H{
			"needRefresh":     true,
			"historyId":       historyID,
			"yaml":            afterSnapshot.YAML,
			"uid":             afterSnapshot.UID,
			"resourceVersion": afterSnapshot.ResourceVersion,
			"redacted":        afterSnapshot.Redacted,
			"warnings":        warnings.List(),
		},
	})
}

func (h *ResourceHandler) parseAndValidateResourceYAMLQuery(c *gin.Context) (ResourceYAMLTarget, ResourceYAMLDescriptor, bool) {
	clusterID, err := strconv.Atoi(c.Query("clusterId"))
	if err != nil || clusterID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "无效的集群ID"})
		return ResourceYAMLTarget{}, ResourceYAMLDescriptor{}, false
	}
	namespaced, _ := strconv.ParseBool(c.DefaultQuery("namespaced", "false"))
	target := ResourceYAMLTarget{
		ClusterID:       clusterID,
		APIGroup:        c.Query("apiGroup"),
		APIVersion:      c.Query("apiVersion"),
		Version:         c.Query("version"),
		Resource:        c.Query("resource"),
		Kind:            c.Query("kind"),
		Name:            c.Query("name"),
		Namespace:       c.Query("namespace"),
		Namespaced:      namespaced,
		UID:             c.Query("uid"),
		ResourceVersion: c.Query("resourceVersion"),
	}
	target, desc, err := validateResourceYAMLTarget(target)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": err.Error()})
		return ResourceYAMLTarget{}, ResourceYAMLDescriptor{}, false
	}
	return target, desc, true
}

func (h *ResourceHandler) parseAndValidateResourceYAMLRequest(c *gin.Context, requireResourceVersion bool) (ResourceYAMLRequest, ResourceYAMLDescriptor, bool) {
	var req ResourceYAMLRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "请求参数错误: " + err.Error()})
		return ResourceYAMLRequest{}, ResourceYAMLDescriptor{}, false
	}
	if req.Mode == "" {
		req.Mode = resourceYAMLModeMergePatch
	}
	if req.Mode != resourceYAMLModeMergePatch {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "第一版仅支持 mergePatch 保存模式"})
		return ResourceYAMLRequest{}, ResourceYAMLDescriptor{}, false
	}
	target, desc, err := validateResourceYAMLTarget(req.Target)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": err.Error()})
		return ResourceYAMLRequest{}, ResourceYAMLDescriptor{}, false
	}
	if requireResourceVersion && strings.TrimSpace(target.ResourceVersion) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "缺少打开时的 resourceVersion，请刷新 YAML 后重试"})
		return ResourceYAMLRequest{}, ResourceYAMLDescriptor{}, false
	}
	if requireResourceVersion && storageYAMLResource(target.Resource) && target.UID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "存储变更必须携带打开时的 UID"})
		return ResourceYAMLRequest{}, ResourceYAMLDescriptor{}, false
	}
	req.Target = target
	return req, desc, true
}

func validateResourceYAMLTarget(target ResourceYAMLTarget) (ResourceYAMLTarget, ResourceYAMLDescriptor, error) {
	target.APIGroup = strings.TrimSpace(target.APIGroup)
	target.APIVersion = strings.TrimSpace(target.APIVersion)
	target.Version = strings.TrimSpace(target.Version)
	target.Resource = strings.ToLower(strings.TrimSpace(target.Resource))
	target.Kind = strings.TrimSpace(target.Kind)
	target.Name = strings.TrimSpace(target.Name)
	target.Namespace = strings.TrimSpace(target.Namespace)
	target.UID = strings.TrimSpace(target.UID)
	target.ResourceVersion = strings.TrimSpace(target.ResourceVersion)

	if target.ClusterID <= 0 {
		return target, ResourceYAMLDescriptor{}, fmt.Errorf("缺少集群ID")
	}
	if target.APIVersion == "" {
		return target, ResourceYAMLDescriptor{}, fmt.Errorf("缺少 apiVersion")
	}
	if target.Version == "" {
		target.Version = versionFromAPIVersion(target.APIVersion)
	}
	if target.APIGroup == "" {
		target.APIGroup = apiGroupFromAPIVersion(target.APIVersion)
	}
	if target.Resource == "" || target.Kind == "" || target.Name == "" {
		return target, ResourceYAMLDescriptor{}, fmt.Errorf("缺少 resource/kind/name 参数")
	}

	desc, ok := resourceYAMLDescriptors[resourceYAMLDescriptorKey(target.APIGroup, target.Version, target.Resource, target.Kind)]
	if !ok {
		return target, ResourceYAMLDescriptor{}, fmt.Errorf("该资源未纳入 YAML 编辑 allowlist: %s/%s %s %s", target.APIGroup, target.Version, target.Resource, target.Kind)
	}
	if target.Namespaced != desc.Namespaced {
		return target, ResourceYAMLDescriptor{}, fmt.Errorf("资源 namespaced 标记不匹配")
	}
	if desc.Namespaced && target.Namespace == "" {
		return target, ResourceYAMLDescriptor{}, fmt.Errorf("命名空间资源必须提供 namespace")
	}
	if !desc.Namespaced && target.Namespace != "" {
		return target, ResourceYAMLDescriptor{}, fmt.Errorf("集群级资源不能提供 namespace")
	}
	target.Sensitive = desc.Sensitive
	target.APIVersion = apiVersionFromGroupVersion(desc.APIGroup, desc.Version)
	target.APIGroup = desc.APIGroup
	target.Version = desc.Version
	target.Resource = desc.Resource
	target.Kind = desc.Kind
	target.Namespaced = desc.Namespaced
	return target, desc, nil
}

func versionFromAPIVersion(apiVersion string) string {
	if index := strings.LastIndex(apiVersion, "/"); index >= 0 {
		return apiVersion[index+1:]
	}
	return apiVersion
}

func apiGroupFromAPIVersion(apiVersion string) string {
	if index := strings.LastIndex(apiVersion, "/"); index >= 0 {
		return apiVersion[:index]
	}
	return ""
}

func apiVersionFromGroupVersion(apiGroup, version string) string {
	if apiGroup == "" {
		return version
	}
	return apiGroup + "/" + version
}

func (target ResourceYAMLTarget) withLiveIdentity(snapshot *resourceYAMLSnapshot) ResourceYAMLTarget {
	target.UID = snapshot.UID
	target.ResourceVersion = snapshot.ResourceVersion
	target.Sensitive = snapshot.Redacted
	return target
}

func (h *ResourceHandler) getResourceYAMLDynamicClient(c *gin.Context, clusterID int, userID uint) (dynamic.Interface, *resourceYAMLWarningCollector, error) {
	restConfig, err := h.clusterService.GetRESTConfigForUser(c.Request.Context(), uint(clusterID), userID)
	if err != nil {
		if h.handleGetClientsetError(c, err) {
			return nil, nil, err
		}
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取集群客户端失败: " + err.Error()})
		return nil, nil, err
	}
	c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), storageMutationActorKey{}, userID))
	configCopy := rest.CopyConfig(restConfig)
	warnings := newResourceYAMLWarningCollector()
	configCopy.WarningHandler = warnings
	client, err := dynamic.NewForConfig(configCopy)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "创建动态客户端失败: " + err.Error()})
		return nil, nil, err
	}
	return client, warnings, nil
}

func (h *ResourceHandler) getResourceYAMLLive(ctx context.Context, client dynamic.Interface, desc ResourceYAMLDescriptor, target ResourceYAMLTarget) (*unstructured.Unstructured, error) {
	resource := client.Resource(schema.GroupVersionResource{Group: desc.APIGroup, Version: desc.Version, Resource: desc.Resource})
	if desc.Namespaced {
		return resource.Namespace(target.Namespace).Get(ctx, target.Name, metav1.GetOptions{})
	}
	return resource.Get(ctx, target.Name, metav1.GetOptions{})
}

func (h *ResourceHandler) patchResourceYAML(ctx context.Context, client dynamic.Interface, desc ResourceYAMLDescriptor, target ResourceYAMLTarget, patchData []byte, dryRun bool) (*unstructured.Unstructured, error) {
	resource := client.Resource(schema.GroupVersionResource{Group: desc.APIGroup, Version: desc.Version, Resource: desc.Resource})
	options := metav1.PatchOptions{FieldValidation: "Strict"}
	if dryRun {
		options.DryRun = []string{metav1.DryRunAll}
	}
	var updated *unstructured.Unstructured
	write := func(ctx context.Context) (model.ResourceRef, error) {
		var err error
		if desc.Namespaced {
			updated, err = resource.Namespace(target.Namespace).Patch(ctx, target.Name, types.JSONPatchType, patchData, options)
		} else {
			updated, err = resource.Patch(ctx, target.Name, types.JSONPatchType, patchData, options)
		}
		if err != nil {
			return model.ResourceRef{}, err
		}
		return service.StorageResourceRef(uint(target.ClusterID), desc.Kind, updated), nil
	}
	if storageYAMLResource(target.Resource) {
		if h.storageOperations == nil || h.storageOperations.StoragePlans() == nil {
			return nil, service.ErrStorageWriteDisabled
		}
		actor, _ := ctx.Value(storageMutationActorKey{}).(uint)
		ref := model.ResourceRef{ClusterID: uint(target.ClusterID), APIGroup: desc.APIGroup, Version: desc.Version, Resource: desc.Resource, Kind: desc.Kind, Namespace: target.Namespace, Name: target.Name, UID: target.UID, ResourceVersion: target.ResourceVersion}
		plans := h.storageOperations.StoragePlans()
		if dryRun {
			if err := plans.CheckMetadataMutation(ctx, actor, ref, patchData); err != nil {
				return nil, err
			}
			_, err := write(ctx)
			return updated, err
		}
		_, err := plans.RunMetadataMutation(ctx, actor, ref, patchData, write)
		return updated, err
	}
	_, err := write(ctx)
	return updated, err
}

type storageMutationActorKey struct{}

func validateResourceYAMLLiveIdentity(target ResourceYAMLTarget, live *unstructured.Unstructured, requireVersion bool) error {
	if target.UID != "" && string(live.GetUID()) != target.UID {
		return fmt.Errorf("当前资源 UID 与打开时不一致，可能已被删除并重建")
	}
	if requireVersion && target.ResourceVersion != "" && live.GetResourceVersion() != target.ResourceVersion {
		return fmt.Errorf("resourceVersion conflict")
	}
	return nil
}

func writeResourceYAMLConflict(c *gin.Context, err error, live *unstructured.Unstructured) {
	message := "当前资源已被其他操作修改。为避免覆盖他人变更，请刷新 YAML 后重新编辑。"
	if err != nil && !strings.Contains(err.Error(), "resourceVersion") {
		message = err.Error()
	}
	c.JSON(http.StatusConflict, gin.H{
		"code":    409,
		"message": message,
		"data": gin.H{
			"current": live.GetResourceVersion(),
			"uid":     string(live.GetUID()),
		},
	})
}

func handleResourceYAMLK8sError(c *gin.Context, err error, kind string) {
	if storageDomainError(c, err) {
		return
	}
	if kind == "Secret" {
		handleSecretError(c, err)
		return
	}
	if apierrors.IsNotFound(err) {
		c.JSON(http.StatusNotFound, gin.H{"code": 404, "message": kind + " 不存在"})
		return
	}
	if apierrors.IsConflict(err) {
		c.JSON(http.StatusConflict, gin.H{"code": 409, "message": "当前资源已被其他操作修改。为避免覆盖他人变更，请刷新 YAML 后重新编辑。", "data": gin.H{"rawError": err.Error()}})
		return
	}
	if apierrors.IsForbidden(err) {
		c.JSON(http.StatusForbidden, gin.H{"code": 403, "message": "当前用户没有操作该资源的权限: " + err.Error()})
		return
	}
	c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "操作 " + kind + " 失败: " + err.Error()})
}

func parseResourceYAMLDocument(yamlText string) (map[string]interface{}, error) {
	if strings.TrimSpace(yamlText) == "" {
		return nil, fmt.Errorf("YAML 内容不能为空")
	}

	decoder := k8syaml.NewYAMLOrJSONDecoder(bytes.NewReader([]byte(yamlText)), 4096)
	var first map[string]interface{}
	if err := decoder.Decode(&first); err != nil {
		if err == io.EOF {
			return nil, fmt.Errorf("YAML 内容不能为空")
		}
		return nil, fmt.Errorf("解析 YAML 失败: %w", err)
	}
	if len(first) == 0 {
		return nil, fmt.Errorf("YAML 顶层必须是 Kubernetes 对象")
	}

	for {
		var extra map[string]interface{}
		err := decoder.Decode(&extra)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("解析 YAML 失败: %w", err)
		}
		if len(extra) > 0 {
			return nil, fmt.Errorf("第一版不支持多文档 YAML")
		}
	}
	return first, nil
}

func validateDesiredResourceYAML(target ResourceYAMLTarget, desired map[string]interface{}) error {
	apiVersion, _ := desired["apiVersion"].(string)
	if apiVersion == "" {
		return fmt.Errorf("缺少 apiVersion")
	}
	if apiVersion != target.APIVersion {
		return fmt.Errorf("apiVersion 必须为 %s", target.APIVersion)
	}
	kind, _ := desired["kind"].(string)
	if kind == "" {
		return fmt.Errorf("缺少 kind")
	}
	if kind != target.Kind {
		return fmt.Errorf("kind 必须为 %s", target.Kind)
	}

	metadata, ok := desired["metadata"].(map[string]interface{})
	if !ok {
		return fmt.Errorf("缺少 metadata")
	}
	name, _ := metadata["name"].(string)
	if name != target.Name {
		return fmt.Errorf("metadata.name 必须为 %s", target.Name)
	}
	namespace, hasNamespace := metadata["namespace"].(string)
	if target.Namespaced {
		if !hasNamespace || namespace == "" {
			return fmt.Errorf("metadata.namespace 必须为 %s", target.Namespace)
		}
		if namespace != target.Namespace {
			return fmt.Errorf("metadata.namespace 必须为 %s", target.Namespace)
		}
	} else if hasNamespace && namespace != "" {
		return fmt.Errorf("集群级资源不能设置 metadata.namespace")
	}
	return nil
}

func buildResourceYAMLJSONPatchData(target ResourceYAMLTarget, desc ResourceYAMLDescriptor, live *unstructured.Unstructured, yamlText string) ([]byte, error) {
	desired, err := parseResourceYAMLDocument(yamlText)
	if err != nil {
		return nil, err
	}
	if err := validateDesiredResourceYAML(target, desired); err != nil {
		return nil, err
	}

	liveForDiff := sanitizeResourceYAMLMap(live.Object, false)
	desiredForDiff := sanitizeResourceYAMLMap(desired, false)
	if desc.Sensitive {
		if err := mergeResourceYAMLRedactedSecretValues(liveForDiff, desiredForDiff); err != nil {
			return nil, err
		}
	}

	ops := []map[string]interface{}{
		{"op": "test", "path": "/metadata/resourceVersion", "value": target.ResourceVersion},
	}
	if target.UID != "" {
		ops = append(ops, map[string]interface{}{"op": "test", "path": "/metadata/uid", "value": target.UID})
	}
	ops = appendJSONPatchDiff(ops, "", liveForDiff, desiredForDiff)
	return json.Marshal(ops)
}

func appendJSONPatchDiff(ops []map[string]interface{}, path string, live interface{}, desired interface{}) []map[string]interface{} {
	if reflect.DeepEqual(live, desired) {
		return ops
	}

	liveMap, liveIsMap := live.(map[string]interface{})
	desiredMap, desiredIsMap := desired.(map[string]interface{})
	if liveIsMap && desiredIsMap {
		keySet := map[string]struct{}{}
		for key := range liveMap {
			keySet[key] = struct{}{}
		}
		for key := range desiredMap {
			keySet[key] = struct{}{}
		}
		keys := make([]string, 0, len(keySet))
		for key := range keySet {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			nextPath := path + "/" + escapeJSONPointer(key)
			liveValue, liveOK := liveMap[key]
			desiredValue, desiredOK := desiredMap[key]
			switch {
			case !desiredOK:
				ops = append(ops, map[string]interface{}{"op": "remove", "path": nextPath})
			case !liveOK:
				ops = append(ops, map[string]interface{}{"op": "add", "path": nextPath, "value": desiredValue})
			default:
				ops = appendJSONPatchDiff(ops, nextPath, liveValue, desiredValue)
			}
		}
		return ops
	}

	op := "replace"
	if path == "" {
		path = ""
	}
	ops = append(ops, map[string]interface{}{"op": op, "path": path, "value": desired})
	return ops
}

func escapeJSONPointer(value string) string {
	value = strings.ReplaceAll(value, "~", "~0")
	value = strings.ReplaceAll(value, "/", "~1")
	return value
}

func sanitizeResourceYAMLMap(input map[string]interface{}, keepIdentity bool) map[string]interface{} {
	copied := deepCopyStringMap(input)
	delete(copied, "status")

	metadata, ok := copied["metadata"].(map[string]interface{})
	if !ok {
		return copied
	}
	for _, key := range []string{"managedFields", "creationTimestamp", "generation", "selfLink", "deletionTimestamp", "deletionGracePeriodSeconds"} {
		delete(metadata, key)
	}
	if !keepIdentity {
		delete(metadata, "uid")
		delete(metadata, "resourceVersion")
	}
	if len(metadata) == 0 {
		delete(copied, "metadata")
	}
	return copied
}

func deepCopyStringMap(input map[string]interface{}) map[string]interface{} {
	if input == nil {
		return map[string]interface{}{}
	}
	bytes, err := json.Marshal(input)
	if err != nil {
		return map[string]interface{}{}
	}
	var copied map[string]interface{}
	if err := json.Unmarshal(bytes, &copied); err != nil {
		return map[string]interface{}{}
	}
	return copied
}

func buildResourceYAMLSnapshot(obj *unstructured.Unstructured, desc ResourceYAMLDescriptor) (*resourceYAMLSnapshot, error) {
	data := sanitizeResourceYAMLMap(obj.Object, false)
	redacted := desc.Sensitive
	if desc.Sensitive {
		redactResourceYAMLSecretValues(data)
	}
	yamlBytes, err := yaml.Marshal(data)
	if err != nil {
		return nil, err
	}
	return &resourceYAMLSnapshot{
		YAML:            string(yamlBytes),
		UID:             string(obj.GetUID()),
		ResourceVersion: obj.GetResourceVersion(),
		Object:          obj,
		Redacted:        redacted,
	}, nil
}

func submittedResourceYAMLSnapshot(yamlText string, desc ResourceYAMLDescriptor) *resourceYAMLSnapshot {
	if !desc.Sensitive {
		return &resourceYAMLSnapshot{YAML: yamlText, Redacted: false}
	}
	parsed, err := parseResourceYAMLDocument(yamlText)
	if err != nil {
		return &resourceYAMLSnapshot{YAML: "", Redacted: true}
	}
	redactResourceYAMLSecretValues(parsed)
	out, err := yaml.Marshal(parsed)
	if err != nil {
		return &resourceYAMLSnapshot{YAML: "", Redacted: true}
	}
	return &resourceYAMLSnapshot{YAML: string(out), Redacted: true}
}

func redactResourceYAMLSecretValues(obj map[string]interface{}) {
	for _, values := range secretValueMaps(obj) {
		for key := range values {
			values[key] = resourceYAMLRedactedValue
		}
	}
}

func mergeResourceYAMLRedactedSecretValues(live, desired map[string]interface{}) error {
	liveMaps, desiredMaps := secretValueMaps(live), secretValueMaps(desired)
	for index, values := range desiredMaps {
		for key, value := range values {
			if value != resourceYAMLRedactedValue {
				continue
			}
			if existing, ok := liveMaps[index][key]; ok {
				values[key] = existing
				continue
			}
			// Kubernetes stores stringData as base64 data, never as stringData.
			if index == 1 {
				if encoded, ok := liveMaps[0][key].(string); ok {
					decoded, err := base64.StdEncoding.DecodeString(encoded)
					if err == nil {
						values[key] = string(decoded)
						continue
					}
				}
			}
			return fmt.Errorf("隐藏占位符只能用于原有字段；新增或重命名字段需要填写新值")
		}
	}
	return nil
}

func (h *ResourceHandler) ensureResourceYAMLGetPermission(c *gin.Context, target ResourceYAMLTarget, desc ResourceYAMLDescriptor) bool {
	currentUserID, ok := GetCurrentUserID(c)
	if !ok {
		return false
	}
	client, _, err := h.getResourceYAMLDynamicClient(c, target.ClusterID, currentUserID)
	if err != nil {
		return false
	}
	if _, err := h.getResourceYAMLLive(c.Request.Context(), client, desc, target); err != nil {
		handleResourceYAMLK8sError(c, err, desc.Kind)
		return false
	}
	return true
}

func (h *ResourceHandler) resourceYAMLHistoryQuery(c *gin.Context, target ResourceYAMLTarget, desc ResourceYAMLDescriptor) *gorm.DB {
	targetHash := model.ResourceYAMLTargetHash(
		uint64(target.ClusterID),
		desc.APIGroup,
		apiVersionFromGroupVersion(desc.APIGroup, desc.Version),
		desc.Resource,
		target.Namespace,
		target.Name,
	)
	query := h.db.WithContext(c.Request.Context()).Model(&model.ResourceYAMLHistory{}).
		Where("(target_hash = ? OR (target_hash = '' AND cluster_id = ? AND api_group = ? AND api_version = ? AND resource = ? AND namespace = ? AND resource_name = ?))",
			targetHash,
			target.ClusterID, desc.APIGroup, apiVersionFromGroupVersion(desc.APIGroup, desc.Version), desc.Resource, target.Namespace, target.Name)
	if target.UID != "" {
		query = query.Where("uid = ?", target.UID)
	}
	return query
}

func (h *ResourceHandler) recordResourceYAMLHistory(c *gin.Context, target ResourceYAMLTarget, desc ResourceYAMLDescriptor, operation string, operatorID uint, before, after *resourceYAMLSnapshot, diffSummary []string, success bool, errorMessage string) uint64 {
	if h.db == nil {
		return 0
	}

	var beforeYAML, afterYAML, beforeHash, afterHash, beforeVersion, afterVersion, uid string
	redacted := desc.Sensitive
	if before != nil {
		beforeYAML = before.YAML
		beforeHash = sha256Hex(before.YAML)
		beforeVersion = before.ResourceVersion
		uid = before.UID
		redacted = redacted || before.Redacted
	}
	if after != nil {
		afterYAML = after.YAML
		afterHash = sha256Hex(after.YAML)
		afterVersion = after.ResourceVersion
		if uid == "" {
			uid = after.UID
		}
		redacted = redacted || after.Redacted
	}
	if desc.Sensitive {
		// Secret 历史只保留 hash、摘要和字段元数据，避免敏感 YAML 正文长期沉淀到业务库。
		beforeYAML = ""
		afterYAML = ""
		diffSummary = []string{"Secret 内容已隐藏"}
		if errorMessage != "" {
			errorMessage = "Secret 操作失败，错误详情已隐藏"
		}
	} else {
		beforeYAML, errorMessage = trimResourceYAMLHistoryContent(beforeYAML, errorMessage)
		afterYAML, errorMessage = trimResourceYAMLHistoryContent(afterYAML, errorMessage)
	}

	history := &model.ResourceYAMLHistory{
		TargetHash:            model.ResourceYAMLTargetHash(uint64(target.ClusterID), desc.APIGroup, apiVersionFromGroupVersion(desc.APIGroup, desc.Version), desc.Resource, target.Namespace, target.Name),
		ClusterID:             uint64(target.ClusterID),
		APIGroup:              desc.APIGroup,
		APIVersion:            apiVersionFromGroupVersion(desc.APIGroup, desc.Version),
		Version:               desc.Version,
		Resource:              desc.Resource,
		Kind:                  desc.Kind,
		Namespace:             target.Namespace,
		ResourceName:          target.Name,
		UID:                   uid,
		Operation:             operation,
		OperatorID:            uint64(operatorID),
		OperatorName:          getUsernameFromContext(c),
		BeforeYAML:            beforeYAML,
		AfterYAML:             afterYAML,
		YAMLHashBefore:        beforeHash,
		YAMLHashAfter:         afterHash,
		DiffSummary:           joinWorkloadYAMLDiffSummary(diffSummary),
		ResourceVersionBefore: beforeVersion,
		ResourceVersionAfter:  afterVersion,
		Redacted:              redacted,
		Success:               success,
		ErrorMessage:          errorMessage,
		RequestID:             c.GetHeader("X-Request-ID"),
		ClientIP:              c.ClientIP(),
		UserAgent:             c.Request.UserAgent(),
	}
	if err := h.db.WithContext(c.Request.Context()).Create(history).Error; err != nil {
		fmt.Printf("❌ [recordResourceYAMLHistory] 保存通用资源 YAML 历史失败: %v\n", err)
		return 0
	}
	return history.ID
}

func trimResourceYAMLHistoryContent(value, errorMessage string) (string, string) {
	if len(value) <= resourceYAMLHistoryMaxSize {
		return value, errorMessage
	}
	message := fmt.Sprintf("YAML 内容超过 %d 字节，已只保存 hash 和摘要", resourceYAMLHistoryMaxSize)
	if strings.TrimSpace(errorMessage) != "" {
		errorMessage += "\n" + message
	} else {
		errorMessage = message
	}
	return "", errorMessage
}

func sha256Hex(value string) string {
	if value == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}
