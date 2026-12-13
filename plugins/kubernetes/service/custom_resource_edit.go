package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	k8syaml "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/yaml"
)

type CustomResourceEditView struct {
	YAML                 string            `json:"yaml"`
	Ref                  model.ResourceRef `json:"ref"`
	Sensitive            bool              `json:"sensitive"`
	HistoryStoresContent bool              `json:"historyStoresContent"`
}

type CustomResourceEditRequest struct {
	Target model.ResourceRef `json:"target"`
	YAML   string            `json:"yaml"`
	Digest string            `json:"digest"`
}

type CustomResourceDryRun struct {
	Ref         model.ResourceRef `json:"ref"`
	Digest      string            `json:"digest"`
	DiffSummary []string          `json:"diffSummary"`
	Submitted   bool              `json:"submitted"`
}

type CustomResourceUpdate struct {
	CustomResourceView
	Submitted     bool     `json:"submitted"`
	AuditID       string   `json:"auditId"`
	AuditRecorded bool     `json:"auditRecorded"`
	DiffSummary   []string `json:"diffSummary"`
}

func customResourceEditDocument(live *unstructured.Unstructured) map[string]interface{} {
	document := live.DeepCopy().Object
	delete(document, "status")
	metadata := map[string]interface{}{"name": live.GetName(), "uid": string(live.GetUID()), "resourceVersion": live.GetResourceVersion()}
	if live.GetNamespace() != "" {
		metadata["namespace"] = live.GetNamespace()
	}
	for _, field := range []string{"labels", "annotations"} {
		if value, ok, _ := unstructured.NestedFieldCopy(live.Object, "metadata", field); ok {
			metadata[field] = value
		}
	}
	document["metadata"] = metadata
	return document
}

func (s *CustomResourceService) Edit(ctx context.Context, actorID uint, target model.ResourceRef) (*CustomResourceEditView, error) {
	_, _, desc, live, err := s.read(ctx, actorID, target, true)
	if err != nil {
		return nil, err
	}
	body, err := yaml.Marshal(customResourceEditDocument(live))
	if err != nil {
		return nil, ErrCustomResourceInvalid
	}
	view := projectCustomResource(target.ClusterID, desc, live)
	return &CustomResourceEditView{YAML: string(body), Ref: view.Ref, Sensitive: true, HistoryStoresContent: false}, nil
}

func parseCustomResourceEdit(req CustomResourceEditRequest, live *unstructured.Unstructured) (map[string]interface{}, []byte, []string, error) {
	if len(req.YAML) == 0 || len(req.YAML) > 1<<20 || req.Target.UID == "" || req.Target.ResourceVersion == "" {
		return nil, nil, nil, ErrCustomResourceInvalid
	}
	if string(live.GetUID()) != req.Target.UID || live.GetResourceVersion() != req.Target.ResourceVersion {
		return nil, nil, nil, ErrCustomResourceConflict
	}
	decoder := k8syaml.NewYAMLOrJSONDecoder(strings.NewReader(req.YAML), 4096)
	var desired unstructured.Unstructured
	if err := decoder.Decode(&desired); err != nil || desired.Object == nil {
		return nil, nil, nil, ErrCustomResourceInvalid
	}
	var additional interface{}
	if err := decoder.Decode(&additional); err != io.EOF {
		return nil, nil, nil, ErrCustomResourceInvalid
	}
	if desired.GetAPIVersion() != live.GetAPIVersion() || desired.GetKind() != live.GetKind() || desired.GetName() != live.GetName() || desired.GetNamespace() != live.GetNamespace() || string(desired.GetUID()) != req.Target.UID || desired.GetResourceVersion() != req.Target.ResourceVersion {
		return nil, nil, nil, ErrCustomResourceInvalid
	}
	if _, hasStatus := desired.Object["status"]; hasStatus {
		return nil, nil, nil, ErrCustomResourceInvalid
	}
	metadata, ok := desired.Object["metadata"].(map[string]interface{})
	if !ok {
		return nil, nil, nil, ErrCustomResourceInvalid
	}
	for key := range metadata {
		switch key {
		case "name", "namespace", "uid", "resourceVersion", "labels", "annotations":
		default:
			return nil, nil, nil, ErrCustomResourceInvalid
		}
	}
	for _, field := range []string{"labels", "annotations"} {
		if _, exists := metadata[field]; exists {
			if _, _, err := unstructured.NestedStringMap(desired.Object, "metadata", field); err != nil {
				return nil, nil, nil, ErrCustomResourceInvalid
			}
		}
	}
	before := customResourceEditDocument(live)
	ops := []map[string]interface{}{{"op": "test", "path": "/metadata/uid", "value": req.Target.UID}, {"op": "test", "path": "/metadata/resourceVersion", "value": req.Target.ResourceVersion}}
	keys := map[string]bool{}
	for key := range before {
		keys[key] = true
	}
	for key := range desired.Object {
		keys[key] = true
	}
	ordered := []string{}
	for key := range keys {
		ordered = append(ordered, key)
	}
	sort.Strings(ordered)
	configurationChanged := false
	appendField := func(path string, old interface{}, oldOK bool, value interface{}, newOK bool) {
		if oldOK == newOK && reflect.DeepEqual(old, value) {
			return
		}
		if !newOK {
			ops = append(ops, map[string]interface{}{"op": "remove", "path": path})
		} else {
			operation := "replace"
			if !oldOK {
				operation = "add"
			}
			ops = append(ops, map[string]interface{}{"op": operation, "path": path, "value": value})
		}
	}
	for _, key := range ordered {
		if key == "metadata" || key == "apiVersion" || key == "kind" {
			continue
		}
		old, oldOK := before[key]
		value, newOK := desired.Object[key]
		if oldOK != newOK || !reflect.DeepEqual(old, value) {
			configurationChanged = true
		}
		appendField("/"+strings.ReplaceAll(strings.ReplaceAll(key, "~", "~0"), "/", "~1"), old, oldOK, value, newOK)
	}
	summary := []string{}
	if configurationChanged {
		summary = append(summary, "资源配置已变更，字段名称与内容保持隐藏")
	}
	beforeMetadata := before["metadata"].(map[string]interface{})
	for _, field := range []string{"labels", "annotations"} {
		old, oldOK := beforeMetadata[field]
		value, newOK := metadata[field]
		if oldOK != newOK || !reflect.DeepEqual(old, value) {
			if field == "labels" {
				summary = append(summary, "标签已变更，内容保持隐藏")
			} else {
				summary = append(summary, "注解已变更，内容保持隐藏")
			}
		}
		appendField("/metadata/"+field, old, oldOK, value, newOK)
	}
	if len(summary) == 0 {
		summary = append(summary, "配置无变化")
	}
	patch, err := json.Marshal(ops)
	if err != nil {
		return nil, nil, nil, ErrCustomResourceInvalid
	}
	return desired.Object, patch, summary, nil
}

func customResourceRequestDigest(actorID uint, target model.ResourceRef, patch []byte) string {
	return operationDigest(struct {
		ActorID uint
		Target  model.ResourceRef
		Patch   json.RawMessage
	}{actorID, target, json.RawMessage(patch)})
}

func (s *CustomResourceService) DryRun(ctx context.Context, actorID uint, req CustomResourceEditRequest) (*CustomResourceDryRun, error) {
	_, client, desc, live, err := s.read(ctx, actorID, req.Target, true)
	if err != nil {
		return nil, err
	}
	_, patch, summary, err := parseCustomResourceEdit(req, live)
	if err != nil {
		return nil, err
	}
	_, err = customResourceAPI(client, req.Target, desc).Patch(ctx, req.Target.Name, types.JSONPatchType, patch, metav1.PatchOptions{DryRun: []string{metav1.DryRunAll}, FieldManager: "opshub-custom-resources", FieldValidation: "Strict"})
	if err != nil {
		return nil, err
	}
	return &CustomResourceDryRun{Ref: projectCustomResource(req.Target.ClusterID, desc, live).Ref, Digest: customResourceRequestDigest(actorID, req.Target, patch), DiffSummary: summary, Submitted: false}, nil
}

func (s *CustomResourceService) Update(ctx context.Context, actorID uint, req CustomResourceEditRequest) (*CustomResourceUpdate, error) {
	_, client, desc, live, err := s.read(ctx, actorID, req.Target, true)
	if err != nil {
		return nil, err
	}
	desired, patch, summary, err := parseCustomResourceEdit(req, live)
	if err != nil {
		return nil, err
	}
	digest := customResourceRequestDigest(actorID, req.Target, patch)
	if req.Digest == "" || req.Digest != digest {
		return nil, ErrCustomResourceConflict
	}
	// Always repeat the server admission dry-run at submission time. A digest is
	// a content/identity binding, not an authorization token or approval bypass.
	_, err = customResourceAPI(client, req.Target, desc).Patch(ctx, req.Target.Name, types.JSONPatchType, patch, metav1.PatchOptions{DryRun: []string{metav1.DryRunAll}, FieldManager: "opshub-custom-resources", FieldValidation: "Strict"})
	if err != nil {
		return nil, err
	}
	audit := &model.CustomResourceAudit{ID: uuid.NewString(), ActorID: actorID, TargetHash: operationDigest(req.Target.Key()), Target: req.Target, BeforeHash: operationDigest(customResourceEditDocument(live)), DesiredHash: operationDigest(desired), RequestDigest: digest, Status: "Prepared"}
	if err := s.createAudit(ctx, audit); err != nil {
		return nil, ErrCustomResourceAudit
	}
	finish := func() {
		auditCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.finishAudit(auditCtx, audit)
	}
	// Resolve the principal/credential and served resource again after dry-run and
	// durable intent recording. A warm client cannot survive platform revocation.
	_, currentClient, currentDesc, current, err := s.read(ctx, actorID, req.Target, true)
	if err != nil {
		audit.Status = "Rejected"
		audit.ErrorCode = customResourceErrorCode(err)
		finish()
		return nil, err
	}
	if current.GetResourceVersion() != req.Target.ResourceVersion {
		audit.Status = "Rejected"
		audit.ErrorCode = "Conflict"
		finish()
		return nil, ErrCustomResourceConflict
	}
	updated, err := customResourceAPI(currentClient, req.Target, currentDesc).Patch(ctx, req.Target.Name, types.JSONPatchType, patch, metav1.PatchOptions{FieldManager: "opshub-custom-resources", FieldValidation: "Strict"})
	if err != nil {
		audit.Status = "NeedsAttention"
		audit.ErrorCode = customResourceErrorCode(err)
		if apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) || apierrors.IsConflict(err) || apierrors.IsInvalid(err) || apierrors.IsBadRequest(err) || apierrors.IsNotFound(err) {
			audit.Status = "Rejected"
		}
		finish()
		return nil, err
	}
	audit.Status = "Submitted"
	audit.ResourceVersionAfter = updated.GetResourceVersion()
	auditCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	recorded := s.finishAudit(auditCtx, audit) == nil
	return &CustomResourceUpdate{CustomResourceView: projectCustomResource(req.Target.ClusterID, currentDesc, updated), Submitted: true, AuditID: audit.ID, AuditRecorded: recorded, DiffSummary: summary}, nil
}

func (s *CustomResourceService) History(ctx context.Context, actorID uint, target model.ResourceRef) ([]model.CustomResourceAudit, error) {
	if _, _, _, _, err := s.read(ctx, actorID, target, false); err != nil {
		return nil, err
	}
	if s.db == nil {
		return nil, ErrCustomResourceAudit
	}
	items := []model.CustomResourceAudit{}
	err := s.db.WithContext(ctx).Where("actor_id = ? AND target_hash = ?", actorID, operationDigest(target.Key())).Order("created_at DESC,id DESC").Limit(50).Find(&items).Error
	return items, err
}

func customResourceErrorCode(err error) string {
	switch {
	case errors.Is(err, ErrClusterAccessDenied), apierrors.IsForbidden(err), apierrors.IsUnauthorized(err):
		return "Forbidden"
	case errors.Is(err, ErrCustomResourceReadOnly):
		return "ReadOnly"
	case errors.Is(err, ErrCustomResourceConflict), apierrors.IsConflict(err):
		return "Conflict"
	case errors.Is(err, ErrCustomResourceNotServed), apierrors.IsNotFound(err):
		return "NotFound"
	case errors.Is(err, ErrCustomResourceInvalid):
		return "Invalid"
	case apierrors.IsInvalid(err), apierrors.IsBadRequest(err):
		return "ValidationRejected"
	case errors.Is(err, ErrCustomResourceAudit):
		return "AuditUnavailable"
	default:
		return "Unavailable"
	}
}

// SafeCustomResourceError never returns an API server's validation text because
// webhook/schema errors can quote arbitrary secret-bearing custom field values.
func SafeCustomResourceError(err error) (int, string, string) {
	code := customResourceErrorCode(err)
	switch code {
	case "Forbidden":
		return 403, code, "当前无权访问或修改该资源"
	case "ReadOnly":
		return 403, code, "该资源类型当前仅支持元数据浏览"
	case "Conflict":
		return 409, code, "资源身份、版本或预检查内容已变化，请重新读取"
	case "NotFound":
		return 404, code, "资源或版本当前不存在，请刷新资源发现结果"
	case "Invalid":
		return 400, code, "资源目标或编辑文档无效，身份及只读字段不可修改"
	case "ValidationRejected":
		return 400, code, "服务端校验未通过；为保护敏感字段，未返回原始校验正文"
	case "AuditUnavailable":
		return 503, code, "无法保存变更记录，未提交变更"
	default:
		return 503, code, "资源服务暂时不可用；若在提交期间中断，请先核实实际资源状态"
	}
}
