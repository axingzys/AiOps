package service

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	authv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/yaml"
)

type StoragePlanRequest struct {
	Action            string                              `json:"action"`
	Target            model.ResourceRef                   `json:"target"`
	Namespace         string                              `json:"namespace"`
	Name              string                              `json:"name"`
	Capacity          string                              `json:"capacity,omitempty"`
	AccessModes       []corev1.PersistentVolumeAccessMode `json:"accessModes,omitempty"`
	VolumeMode        corev1.PersistentVolumeMode         `json:"volumeMode,omitempty"`
	StorageClassMode  string                              `json:"storageClassMode,omitempty"`
	StorageClassName  string                              `json:"storageClassName,omitempty"`
	VolumeName        string                              `json:"volumeName,omitempty"`
	Template          *StorageClassTemplateRequest        `json:"template,omitempty"`
	Source            *model.ResourceRef                  `json:"source,omitempty"`
	SnapshotClassName string                              `json:"snapshotClassName,omitempty"`
}
type StoragePlanPreview struct {
	ID             string                 `json:"id"`
	Hash           string                 `json:"hash"`
	Action         string                 `json:"action"`
	Target         model.ResourceRef      `json:"target"`
	ExpiresAt      time.Time              `json:"expiresAt"`
	OperationID    *string                `json:"operationId,omitempty"`
	PolicyRevision string                 `json:"policyRevision"`
	Sources        []model.ResourceRef    `json:"sources"`
	Summary        map[string]interface{} `json:"summary"`
	Risks          []string               `json:"risks"`
	YAML           string                 `json:"yaml,omitempty"`
	CompletionGoal string                 `json:"completionGoal"`
}
type storagePlanPayload struct {
	PlanID string `json:"planId"`
	Hash   string `json:"hash"`
}
type StoragePlanService struct {
	db            *gorm.DB
	resolveConfig func(context.Context, uint, uint) (*rest.Config, error)
	operations    *ResourceOperationService
	instanceID    string
	pollInterval  time.Duration
}

func NewStoragePlanService(db *gorm.DB, clusters *ClusterService) *StoragePlanService {
	s := &StoragePlanService{db: db, instanceID: uuid.NewString(), pollInterval: 2 * time.Second}
	if clusters != nil {
		s.resolveConfig = clusters.GetRESTConfigForUser
	}
	return s
}
func (s *StoragePlanService) config(ctx context.Context, actor, cluster uint) (*rest.Config, error) {
	if s.resolveConfig == nil {
		return nil, ErrClusterAccessDenied
	}
	cfg, err := s.resolveConfig(ctx, cluster, actor)
	if err != nil {
		return nil, err
	}
	cfg = rest.CopyConfig(cfg)
	cfg.Timeout = 10 * time.Second
	return cfg, nil
}
func (s *StoragePlanService) requireAdministrator(ctx context.Context, actor, cluster uint) error {
	if _, err := s.config(ctx, actor, cluster); err != nil {
		return err
	}
	admin, err := CurrentPlatformAdministrator(ctx, s.db, actor)
	if err != nil || !admin {
		return ErrClusterAccessDenied
	}
	return nil
}
func storageActionKind(action string) string {
	switch action {
	case "pvc.create", "pvc.expand", "snapshot.restore":
		return "PersistentVolumeClaim"
	case "storageclass.create":
		return "StorageClass"
	case "snapshot.create", "snapshot.delete":
		return "VolumeSnapshot"
	}
	return ""
}
func storageAddress(cluster uint, kind, ns, name string) model.ResourceRef {
	gvr, _, _ := StorageKindResource(kind)
	return model.ResourceRef{ClusterID: cluster, APIGroup: gvr.Group, Version: gvr.Version, Resource: gvr.Resource, Kind: kind, Namespace: ns, Name: name}
}
func validateStoragePlanRequest(cluster uint, r *StoragePlanRequest) error {
	if storageActionKind(r.Action) == "" || cluster == 0 {
		return ErrResourceOperationInvalid
	}
	if r.Action == "pvc.expand" || r.Action == "snapshot.delete" {
		if r.Target.ClusterID != cluster || r.Target.Kind != storageActionKind(r.Action) || ValidateStorageResourceRef(r.Target) != nil || r.Target.ResourceVersion == "" {
			return ErrStoragePlanRejected
		}
		if r.Name != "" && r.Name != r.Target.Name || r.Namespace != "" && r.Namespace != r.Target.Namespace {
			return ErrStoragePlanRejected
		}
		r.Name = r.Target.Name
		r.Namespace = r.Target.Namespace
	} else {
		if r.Target.UID != "" || r.Target.ResourceVersion != "" {
			return ErrStoragePlanRejected
		}
		if r.Action == "storageclass.create" {
			if r.Template == nil {
				return ErrResourceOperationInvalid
			}
			r.Name = strings.TrimSpace(r.Template.Name)
			r.Namespace = ""
		}
		if len(validation.IsDNS1123Subdomain(r.Name)) != 0 || r.Name == "" || r.Action != "storageclass.create" && (r.Namespace == "" || len(validation.IsDNS1123Label(r.Namespace)) != 0) {
			return ErrResourceOperationInvalid
		}
		expected := storageAddress(cluster, storageActionKind(r.Action), r.Namespace, r.Name)
		if r.Target.Name != "" && r.Target.Key() != expected.Key() {
			return ErrStoragePlanRejected
		}
		r.Target = expected
	}
	if r.Action == "pvc.create" || r.Action == "snapshot.restore" || r.Action == "pvc.expand" {
		q, e := resource.ParseQuantity(r.Capacity)
		if e != nil || q.Sign() <= 0 || q.Value() <= 0 || q.Cmp(resource.NewQuantity(math.MaxInt64, resource.DecimalSI).DeepCopy()) > 0 {
			return ErrStoragePlanRejected
		}
		r.Capacity = q.String()
		if r.Action != "pvc.expand" {
			if len(r.AccessModes) == 0 {
				r.AccessModes = []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}
			}
			if len(r.AccessModes) > 4 {
				return ErrStoragePlanRejected
			}
			for _, mode := range r.AccessModes {
				if !slices.Contains([]corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce, corev1.ReadWriteMany, corev1.ReadOnlyMany, corev1.ReadWriteOncePod}, mode) {
					return ErrStoragePlanRejected
				}
			}
			if slices.Contains(r.AccessModes, corev1.ReadWriteOncePod) && len(r.AccessModes) != 1 {
				return ErrStoragePlanRejected
			}
			if r.VolumeMode == "" {
				r.VolumeMode = corev1.PersistentVolumeFilesystem
			}
			if r.VolumeMode != corev1.PersistentVolumeFilesystem && r.VolumeMode != corev1.PersistentVolumeBlock {
				return ErrStoragePlanRejected
			}
			if r.StorageClassMode == "" {
				r.StorageClassMode = "default"
			}
			if !slices.Contains([]string{"default", "none", "named"}, r.StorageClassMode) || r.StorageClassMode == "named" && (r.StorageClassName == "" || len(validation.IsDNS1123Subdomain(r.StorageClassName)) != 0) || r.StorageClassMode != "named" && r.StorageClassName != "" {
				return ErrStoragePlanRejected
			}
			if r.VolumeName != "" && len(validation.IsDNS1123Subdomain(r.VolumeName)) != 0 {
				return ErrStoragePlanRejected
			}
		}
	}
	raw, _ := json.Marshal(r)
	if len(raw) > 16<<10 {
		return ErrStoragePlanRejected
	}
	return nil
}
func storageSSAR(ctx context.Context, k kubernetes.Interface, ref model.ResourceRef, verb string) error {
	r, e := k.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, &authv1.SelfSubjectAccessReview{Spec: authv1.SelfSubjectAccessReviewSpec{ResourceAttributes: &authv1.ResourceAttributes{Namespace: ref.Namespace, Group: ref.APIGroup, Version: ref.Version, Resource: ref.Resource, Name: ref.Name, Verb: verb}}}, metav1.CreateOptions{})
	if e != nil {
		return e
	}
	if !r.Status.Allowed || r.Status.Denied || r.Status.EvaluationError != "" {
		return ErrClusterAccessDenied
	}
	return nil
}
func (s *StoragePlanService) authorizeAction(ctx context.Context, actor, cluster uint, action string, target model.ResourceRef, sources []model.ResourceRef) error {
	cfg, e := s.config(ctx, actor, cluster)
	if e != nil {
		return e
	}
	k, e := kubernetes.NewForConfig(cfg)
	if e != nil {
		return e
	}
	if action == "storageclass.create" {
		if e = s.requireAdministrator(ctx, actor, cluster); e != nil {
			return e
		}
	}
	verb := "create"
	if action == "pvc.expand" {
		verb = "patch"
	}
	if action == "snapshot.delete" {
		verb = "delete"
	}
	if e = storageSSAR(ctx, k, target, verb); e != nil {
		return e
	}
	if e = storageSSAR(ctx, k, target, "get"); e != nil {
		return e
	}
	for _, ref := range sources {
		if e = storageSSAR(ctx, k, ref, "get"); e != nil {
			return e
		}
	}
	return nil
}
func (s *StoragePlanService) Create(ctx context.Context, actor, cluster uint, r StoragePlanRequest) (*StoragePlanPreview, error) {
	if err := validateStoragePlanRequest(cluster, &r); err != nil {
		return nil, err
	}
	key, keyID, err := storagePlanCurrentKey()
	if err != nil {
		return nil, err
	}
	if err = StorageRequireActionEnabled(ctx, s.db, cluster, r.Action); err != nil {
		return nil, err
	}
	if err = s.authorizeAction(ctx, actor, cluster, r.Action, r.Target, nil); err != nil {
		return nil, err
	}
	cfg, err := s.config(ctx, actor, cluster)
	if err != nil {
		return nil, err
	}
	k, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	p := &model.StoragePlan{ID: uuid.NewString(), ActorID: actor, ClusterID: cluster, Action: r.Action, Target: r.Target, KeyID: keyID, ExpiresAt: time.Now().UTC().Add(10 * time.Minute).Truncate(time.Millisecond)}
	p.ExpiresAtUnixMilli = p.ExpiresAt.UnixMilli()
	m, summary, risks, err := s.prepare(ctx, k, p, r)
	if err != nil {
		return nil, err
	}
	if err = s.authorizeAction(ctx, actor, cluster, r.Action, p.Target, m.Sources); err != nil {
		return nil, err
	}
	policy, err := StorageCurrentActionPolicy(ctx, s.db, cluster, r.Action)
	if err != nil {
		return nil, err
	}
	p.Hash = storagePlanHash(p, m)
	preview := StoragePlanPreview{ID: p.ID, Hash: p.Hash, Action: p.Action, Target: p.Target, ExpiresAt: p.ExpiresAt, PolicyRevision: storagePolicyRevisionString(policy), Sources: m.Sources, Summary: summary, Risks: risks, CompletionGoal: "object_created"}
	if p.Action == "pvc.expand" {
		preview.CompletionGoal = "capacity_reconciled"
	}
	if p.Action == "snapshot.create" {
		preview.CompletionGoal = "snapshot_ready"
	}
	if p.Action == "snapshot.delete" {
		preview.CompletionGoal = "snapshot_deleted"
	}
	if len(m.Object) > 0 {
		var o interface{}
		_ = json.Unmarshal(m.Object, &o)
		preview.YAML, _ = StorageSafeResourceYAML(o)
	}
	raw, _ := json.Marshal(preview)
	p.PublicJSON = string(raw)
	p.EncryptedMaterial, err = sealStoragePlan(p, m, key)
	if err != nil {
		return nil, err
	}
	if err = s.db.WithContext(ctx).Create(p).Error; err != nil {
		return nil, err
	}
	// Only unused expired plans are eligible; consumed plans remain with audit.
	_ = s.db.WithContext(ctx).Where("operation_id IS NULL AND expires_at_unix_milli > 0 AND expires_at_unix_milli < ?", time.Now().Add(-24*time.Hour).UnixMilli()).Limit(100).Delete(&model.StoragePlan{}).Error
	return &preview, nil
}
func (s *StoragePlanService) prepare(ctx context.Context, k kubernetes.Interface, p *model.StoragePlan, r StoragePlanRequest) (storagePlanMaterial, map[string]interface{}, []string, error) {
	m := storagePlanMaterial{Request: r, Sources: []model.ResourceRef{}}
	summary := map[string]interface{}{}
	risks := []string{"本任务不会部署存储驱动或创建挂载工作负载。"}
	switch r.Action {
	case "pvc.create":
		if _, e := k.CoreV1().PersistentVolumeClaims(r.Namespace).Get(ctx, r.Name, metav1.GetOptions{}); !apierrors.IsNotFound(e) {
			if e == nil {
				return m, nil, nil, ErrStoragePlanRejected
			}
			return m, nil, nil, e
		}
		class, mode, e := storageCreationClass(ctx, k, r, &m)
		if e != nil {
			return m, nil, nil, e
		}
		m.BindingMode = mode
		q := resource.MustParse(r.Capacity)
		pvc := &corev1.PersistentVolumeClaim{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "PersistentVolumeClaim"}, ObjectMeta: metav1.ObjectMeta{Name: r.Name, Namespace: r.Namespace, Annotations: map[string]string{"opshub.ydcloud.com/storage-plan": p.ID}}, Spec: corev1.PersistentVolumeClaimSpec{StorageClassName: &class, AccessModes: r.AccessModes, VolumeMode: &r.VolumeMode, VolumeName: r.VolumeName, Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: q}}}}
		if r.VolumeName != "" {
			pv, e := k.CoreV1().PersistentVolumes().Get(ctx, r.VolumeName, metav1.GetOptions{})
			if e != nil {
				return m, nil, nil, e
			}
			if pv.Status.Phase != corev1.VolumeAvailable || pv.Spec.ClaimRef != nil || pv.Spec.StorageClassName != class || quantityLessThan(pv.Spec.Capacity[corev1.ResourceStorage], q) || pvVolumeMode(pv) != string(r.VolumeMode) {
				return m, nil, nil, ErrStoragePlanRejected
			}
			for _, am := range r.AccessModes {
				if !slices.Contains(pv.Spec.AccessModes, am) {
					return m, nil, nil, ErrStoragePlanRejected
				}
			}
			m.Sources = append(m.Sources, StorageResourceRef(p.ClusterID, "PersistentVolume", pv))
		}
		if _, e = k.CoreV1().PersistentVolumeClaims(r.Namespace).Create(ctx, pvc, metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}, FieldValidation: "Strict"}); e != nil {
			return m, nil, nil, e
		}
		m.Object, _ = json.Marshal(pvc)
		m.TargetCapacity = r.Capacity
		summary = map[string]interface{}{"capacity": r.Capacity, "storageClassMode": r.StorageClassMode, "resolvedStorageClass": class, "volumeMode": r.VolumeMode, "accessModes": r.AccessModes, "volumeName": r.VolumeName, "bindingMode": mode, "mustNotExist": true}
		if mode == string(storagev1.VolumeBindingWaitForFirstConsumer) {
			risks = append(risks, "WaitForFirstConsumer 卷创建后可以保持 Pending；本任务完成仅表示 PVC 已创建。")
		}
		if r.StorageClassMode == "none" {
			risks = append(risks, "已明确选择无存储类；需要兼容的静态 PV，平台不会自动安装供应器。")
		}
	case "pvc.expand":
		pvc, e := k.CoreV1().PersistentVolumeClaims(r.Namespace).Get(ctx, r.Name, metav1.GetOptions{})
		if e != nil {
			return m, nil, nil, e
		}
		if string(pvc.UID) != p.Target.UID || pvc.ResourceVersion != p.Target.ResourceVersion || pvc.Status.Phase != corev1.ClaimBound || pvc.DeletionTimestamp != nil {
			return m, nil, nil, ErrStoragePlanRejected
		}
		old := pvc.Spec.Resources.Requests[corev1.ResourceStorage]
		target := resource.MustParse(r.Capacity)
		if target.Cmp(old) <= 0 {
			return m, nil, nil, ErrStoragePlanRejected
		}
		className := storageClassNameFromPVC(pvc)
		if className == "" {
			return m, nil, nil, ErrStoragePlanRejected
		}
		sc, e := k.StorageV1().StorageClasses().Get(ctx, className, metav1.GetOptions{})
		if e != nil {
			return m, nil, nil, e
		}
		if sc.AllowVolumeExpansion == nil || !*sc.AllowVolumeExpansion {
			return m, nil, nil, ErrStoragePlanRejected
		}
		m.Sources = append(m.Sources, StorageResourceRef(p.ClusterID, "StorageClass", sc))
		pv, e := k.CoreV1().PersistentVolumes().Get(ctx, pvc.Spec.VolumeName, metav1.GetOptions{})
		if e != nil {
			return m, nil, nil, e
		}
		if !storageWorkbenchV2BindingMatches(pvc, pv) || pv.Spec.CSI == nil {
			return m, nil, nil, ErrStoragePlanRejected
		}
		m.Sources = append(m.Sources, StorageResourceRef(p.ClusterID, "PersistentVolume", pv))
		m.Driver = pv.Spec.CSI.Driver
		m.OldRequest = old.String()
		m.TargetCapacity = r.Capacity
		patch := []map[string]interface{}{{"op": "test", "path": "/metadata/uid", "value": p.Target.UID}, {"op": "test", "path": "/metadata/resourceVersion", "value": p.Target.ResourceVersion}, {"op": "test", "path": "/spec/resources/requests/storage", "value": old.String()}, {"op": "replace", "path": "/spec/resources/requests/storage", "value": r.Capacity}}
		m.Patch, _ = json.Marshal(patch)
		if _, e = k.CoreV1().PersistentVolumeClaims(r.Namespace).Patch(ctx, r.Name, types.JSONPatchType, m.Patch, metav1.PatchOptions{DryRun: []string{metav1.DryRunAll}, FieldValidation: "Strict"}); e != nil {
			return m, nil, nil, e
		}
		summary = map[string]interface{}{"oldRequest": m.OldRequest, "targetRequest": r.Capacity, "reportedCapacityBytes": quantityString(pvc.Status.Capacity[corev1.ResourceStorage]), "driver": m.Driver, "volumeMode": pvcVolumeMode(pvc), "uid": p.Target.UID, "resourceVersion": p.Target.ResourceVersion}
		risks = append(risks, "不允许缩容。提交 request 不代表控制器、节点文件系统或应用已经完成扩容；等待消费者时平台不会创建临时 Pod。")
	case "storageclass.create":
		if r.Template.SetDefault {
			return m, nil, nil, fmt.Errorf("首版不在创建时切换默认存储类，请通过独立治理流程变更默认配置")
		}
		if r.Template.ReclaimPolicy != "" && !slices.Contains([]string{"Retain", "Delete"}, r.Template.ReclaimPolicy) || r.Template.VolumeBindingMode != "" && !slices.Contains([]string{"Immediate", "WaitForFirstConsumer"}, r.Template.VolumeBindingMode) {
			return m, nil, nil, ErrStoragePlanRejected
		}
		if _, e := k.StorageV1().StorageClasses().Get(ctx, r.Name, metav1.GetOptions{}); !apierrors.IsNotFound(e) {
			if e == nil {
				return m, nil, nil, ErrStoragePlanRejected
			}
			return m, nil, nil, e
		}
		rendered, warnings, e := RenderStorageClassTemplate(*r.Template)
		if e != nil {
			return m, nil, nil, e
		}
		var sc storagev1.StorageClass
		if e = yaml.UnmarshalStrict([]byte(rendered), &sc); e != nil {
			return m, nil, nil, e
		}
		if sc.Annotations == nil {
			sc.Annotations = map[string]string{}
		}
		sc.Annotations["opshub.ydcloud.com/storage-plan"] = p.ID
		if _, e = k.StorageV1().StorageClasses().Create(ctx, &sc, metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}, FieldValidation: "Strict"}); e != nil {
			return m, nil, nil, e
		}
		m.Object, _ = json.Marshal(sc)
		m.Driver = sc.Provisioner
		summary = map[string]interface{}{"template": r.Template.Template, "provisioner": sc.Provisioner, "bindingMode": sc.VolumeBindingMode, "reclaimPolicy": sc.ReclaimPolicy, "allowExpansion": sc.AllowVolumeExpansion, "mustNotExist": true}
		risks = append(risks, warnings...)
		risks = append(risks, "这里只创建 StorageClass，未验证外部供应器能成功供应卷。")
	default:
		return s.prepareSnapshot(ctx, k, p, r)
	}
	return m, summary, risks, nil
}
func storageCreationClass(ctx context.Context, k kubernetes.Interface, r StoragePlanRequest, m *storagePlanMaterial) (string, string, error) {
	name := r.StorageClassName
	if r.StorageClassMode == "none" {
		return "", "", nil
	}
	if r.StorageClassMode == "default" {
		classes, cut, e := storageReadClasses(ctx, k)
		if e != nil {
			return "", "", e
		}
		if cut {
			return "", "", ErrStoragePlanRejected
		}
		defaults := []string{}
		for _, sc := range classes {
			if storageClassIsDefault(&sc) {
				defaults = append(defaults, sc.Name)
			}
		}
		if len(defaults) != 1 {
			return "", "", fmt.Errorf("默认存储类缺失或不唯一，请明确选择存储类或无类")
		}
		name = defaults[0]
	}
	sc, e := k.StorageV1().StorageClasses().Get(ctx, name, metav1.GetOptions{})
	if e != nil {
		return "", "", e
	}
	m.Sources = append(m.Sources, StorageResourceRef(r.Target.ClusterID, "StorageClass", sc))
	mode := "Immediate"
	if sc.VolumeBindingMode != nil {
		mode = string(*sc.VolumeBindingMode)
	}
	return name, mode, nil
}
func (s *StoragePlanService) load(ctx context.Context, actor, cluster uint, id, hash string) (*model.StoragePlan, storagePlanMaterial, error) {
	var p model.StoragePlan
	var m storagePlanMaterial
	if len(id) != 36 || len(hash) != 64 {
		return nil, m, ErrStoragePlanRejected
	}
	if e := s.db.WithContext(ctx).Where("id = ? AND actor_id = ? AND cluster_id = ?", id, actor, cluster).First(&p).Error; e != nil {
		return nil, m, e
	}
	if p.Hash != hash {
		return nil, m, ErrStoragePlanRejected
	}
	m, e := openStoragePlan(&p)
	return &p, m, e
}
func (s *StoragePlanService) Get(ctx context.Context, actor, cluster uint, id string) (*StoragePlanPreview, error) {
	var p model.StoragePlan
	if e := s.db.WithContext(ctx).Where("id = ? AND actor_id = ? AND cluster_id = ?", id, actor, cluster).First(&p).Error; e != nil {
		return nil, e
	}
	var preview StoragePlanPreview
	if json.Unmarshal([]byte(p.PublicJSON), &preview) != nil {
		return nil, ErrStoragePlanRejected
	}
	if e := s.authorizeAction(ctx, actor, cluster, p.Action, p.Target, preview.Sources); e != nil {
		return nil, e
	}
	preview.OperationID = p.OperationID
	return &preview, nil
}
func (s *StoragePlanService) Submit(ctx context.Context, actor, cluster uint, id, hash, key string) (*model.ResourceOperation, error) {
	if s.operations == nil {
		return nil, ErrStorageWriteDisabled
	}
	p, m, e := s.load(ctx, actor, cluster, id, hash)
	if e != nil {
		return nil, e
	}
	if p.OperationID != nil {
		var original model.ResourceOperation
		if err := s.db.WithContext(ctx).Where("id = ? AND actor_id = ?", *p.OperationID, actor).First(&original).Error; err != nil {
			return nil, err
		}
		if original.IdempotencyKey != key {
			return nil, ErrStoragePlanConsumed
		}
	}
	payload, _ := json.Marshal(storagePlanPayload{PlanID: id, Hash: hash})
	req := ResourceOperationRequest{ActorID: actor, Kind: "storage." + p.Action, Target: p.Target, IdempotencyKey: key, Payload: payload}
	return s.operations.submitWithConsumption(ctx, req, func(tx *gorm.DB, op *model.ResourceOperation) error {
		var current model.StoragePlan
		if e := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND actor_id = ? AND cluster_id = ?", id, actor, cluster).First(&current).Error; e != nil {
			return e
		}
		if current.OperationID != nil {
			return ErrStoragePlanConsumed
		}
		if current.Hash != hash || !storagePlanExpiry(&current).After(time.Now()) {
			return ErrStoragePlanRejected
		}
		// The policy row is locked with plan consumption. A stop revision cannot
		// commit concurrently with this enqueue and leave it using an older flag.
		var policy model.StorageActionPolicy
		if e := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("cluster_id = ? AND action = ?", cluster, p.Action).First(&policy).Error; e != nil || !policy.Enabled || !storageEnvEnabled(p.Action) {
			return ErrStorageWriteDisabled
		}
		if e := s.coordinateSnapshotSubmission(tx, op, p, m); e != nil {
			return e
		}
		return tx.Model(&current).Update("operation_id", op.ID).Error
	})
}
func (s *StoragePlanService) recheck(ctx context.Context, k kubernetes.Interface, p *model.StoragePlan, m storagePlanMaterial) error {
	if !storagePlanExpiry(p).After(time.Now()) {
		return ErrStoragePlanRejected
	}
	if err := StorageRequireActionEnabled(ctx, s.db, p.ClusterID, p.Action); err != nil {
		return err
	}
	for _, ref := range m.Sources {
		if err := VerifyStorageResourceVersion(ctx, k, ref); err != nil {
			return err
		}
	}
	if strings.HasPrefix(p.Action, "snapshot.") {
		if err := s.recheckSnapshot(ctx, k, p, m); err != nil {
			return err
		}
	}
	if p.Action == "pvc.expand" || p.Action == "snapshot.delete" {
		return VerifyStorageResourceVersion(ctx, k, p.Target)
	}
	switch p.Target.Kind {
	case "PersistentVolumeClaim":
		_, e := k.CoreV1().PersistentVolumeClaims(p.Target.Namespace).Get(ctx, p.Target.Name, metav1.GetOptions{})
		if !apierrors.IsNotFound(e) {
			if e != nil {
				return e
			}
			return ErrStoragePlanRejected
		}
	case "StorageClass":
		_, e := k.StorageV1().StorageClasses().Get(ctx, p.Target.Name, metav1.GetOptions{})
		if !apierrors.IsNotFound(e) {
			if e != nil {
				return e
			}
			return ErrStoragePlanRejected
		}
	default:
		return s.recheckSnapshot(ctx, k, p, m)
	}
	return nil
}
func VerifyStorageResourceVersion(ctx context.Context, k kubernetes.Interface, ref model.ResourceRef) error {
	var o metav1.Object
	var err error
	switch ref.Kind {
	case "PersistentVolumeClaim":
		o, err = k.CoreV1().PersistentVolumeClaims(ref.Namespace).Get(ctx, ref.Name, metav1.GetOptions{})
	case "PersistentVolume":
		o, err = k.CoreV1().PersistentVolumes().Get(ctx, ref.Name, metav1.GetOptions{})
	case "StorageClass":
		o, err = k.StorageV1().StorageClasses().Get(ctx, ref.Name, metav1.GetOptions{})
	default:
		if storageSnapshotKind(ref.Kind) {
			o, err = storageGetSnapshotObject(ctx, k, ref)
		} else {
			return ErrStoragePlanRejected
		}
	}
	if err != nil {
		return err
	}
	if string(o.GetUID()) != ref.UID || o.GetResourceVersion() != ref.ResourceVersion {
		return ErrStoragePlanRejected
	}
	return nil
}

func quantityLessThan(a, b resource.Quantity) bool { return a.Cmp(b) < 0 }
