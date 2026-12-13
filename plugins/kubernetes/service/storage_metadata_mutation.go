package service

import (
	"context"
	"encoding/json"
	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"strings"
	"time"
)

const storageMetadataAction = "metadata.update"

type storageMetadataExecutor struct{ plans *StoragePlanService }

func (e *storageMetadataExecutor) Authorize(ctx context.Context, r ResourceOperationRequest) error {
	if ValidateStorageResourceRef(r.Target) != nil || r.Target.ResourceVersion == "" || !storageYAMLKind(r.Target.Kind) {
		return ErrStoragePlanRejected
	}
	cfg, err := e.plans.config(ctx, r.ActorID, r.Target.ClusterID)
	if err != nil {
		return err
	}
	k, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return err
	}
	for _, verb := range []string{"get", "patch"} {
		if err = storageSSAR(ctx, k, r.Target, verb); err != nil {
			return err
		}
	}
	return nil
}
func (e *storageMetadataExecutor) Validate(context.Context, ResourceOperationRequest) error {
	return ErrStoragePlanRequired
}
func (e *storageMetadataExecutor) Execute(context.Context, *ResourceOperationExecution) (json.RawMessage, error) {
	return nil, ResourceOperationSafeFailure("SynchronousOnly", "该操作只允许已核验的同步元数据更新")
}
func storageYAMLKind(kind string) bool {
	return kind == "PersistentVolumeClaim" || kind == "PersistentVolume" || kind == "StorageClass"
}
func ValidateStorageMetadataPatch(raw []byte) error {
	var patch []struct {
		Op    string      `json:"op"`
		Path  string      `json:"path"`
		Value interface{} `json:"value"`
	}
	if json.Unmarshal(raw, &patch) != nil || len(patch) > 100 {
		return ErrStoragePlanRejected
	}
	for _, p := range patch {
		if p.Op == "test" && (p.Path == "/metadata/uid" || p.Path == "/metadata/resourceVersion") {
			continue
		}
		if !strings.HasPrefix(p.Path, "/metadata/labels/") && !strings.HasPrefix(p.Path, "/metadata/annotations/") && p.Path != "/metadata/labels" && p.Path != "/metadata/annotations" {
			return ErrStoragePlanRequired
		}
		if p.Op != "add" && p.Op != "replace" && p.Op != "remove" {
			return ErrStoragePlanRejected
		}
		decodedPath := strings.ReplaceAll(strings.ReplaceAll(p.Path, "~1", "/"), "~0", "~")
		if strings.Contains(strings.ToLower(decodedPath), "is-default-class") || strings.Contains(decodedPath, "opshub.ydcloud.com/storage-plan") || storageSensitiveKey(decodedPath) {
			return ErrStoragePlanRequired
		}
		// Whole-map operations could remove protected annotations implicitly.
		if p.Path == "/metadata/annotations" {
			if p.Op != "add" {
				return ErrStoragePlanRequired
			}
			values, ok := p.Value.(map[string]interface{})
			if !ok {
				return ErrStoragePlanRejected
			}
			for key, value := range values {
				if strings.Contains(key, "is-default-class") || key == "opshub.ydcloud.com/storage-plan" || storageSensitiveKey(key) {
					return ErrStoragePlanRequired
				}
				if _, ok := value.(string); !ok {
					return ErrStoragePlanRejected
				}
			}
		}
		if p.Path == "/metadata/labels" && p.Op != "remove" {
			values, ok := p.Value.(map[string]interface{})
			if !ok {
				return ErrStoragePlanRejected
			}
			for key := range values {
				if storageSensitiveKey(key) {
					return ErrStoragePlanRejected
				}
			}
		}
		b, _ := json.Marshal(p.Value)
		if len(b) > 16<<10 || storageEvidenceText(string(b)) != string(b) {
			return ErrStoragePlanRejected
		}
	}
	return nil
}
func (s *StoragePlanService) CheckMetadataMutation(ctx context.Context, actor uint, ref model.ResourceRef, patch []byte) error {
	if err := ValidateStorageMetadataPatch(patch); err != nil {
		return err
	}
	var tests []struct {
		Op    string      `json:"op"`
		Path  string      `json:"path"`
		Value interface{} `json:"value"`
	}
	_ = json.Unmarshal(patch, &tests)
	if len(tests) < 2 || tests[0].Op != "test" || tests[0].Path != "/metadata/resourceVersion" || tests[0].Value != ref.ResourceVersion || tests[1].Op != "test" || tests[1].Path != "/metadata/uid" || tests[1].Value != ref.UID {
		return ErrStoragePlanRejected
	}
	if err := StorageRequireActionEnabled(ctx, s.db, ref.ClusterID, storageMetadataAction); err != nil {
		return err
	}
	if err := (&storageMetadataExecutor{s}).Authorize(ctx, ResourceOperationRequest{ActorID: actor, Target: ref}); err != nil {
		return err
	}
	for _, p := range tests {
		if p.Path != "/metadata/annotations" {
			continue
		}
		cfg, err := s.config(ctx, actor, ref.ClusterID)
		if err != nil {
			return err
		}
		k, err := kubernetes.NewForConfig(StorageReadConfig(ctx, cfg))
		if err != nil {
			return err
		}
		var obj metav1.Object
		switch ref.Kind {
		case "PersistentVolumeClaim":
			obj, err = k.CoreV1().PersistentVolumeClaims(ref.Namespace).Get(ctx, ref.Name, metav1.GetOptions{})
		case "PersistentVolume":
			obj, err = k.CoreV1().PersistentVolumes().Get(ctx, ref.Name, metav1.GetOptions{})
		case "StorageClass":
			obj, err = k.StorageV1().StorageClasses().Get(ctx, ref.Name, metav1.GetOptions{})
		}
		if err != nil {
			return err
		}
		if obj.GetUID() == "" || string(obj.GetUID()) != ref.UID || obj.GetResourceVersion() != ref.ResourceVersion {
			return ErrStoragePlanRejected
		}
		if len(obj.GetAnnotations()) != 0 {
			return ErrStoragePlanRequired
		}
	}
	return nil
}
func (s *StoragePlanService) RunMetadataMutation(ctx context.Context, actor uint, ref model.ResourceRef, patch []byte, write func(context.Context) (model.ResourceRef, error)) (model.ResourceRef, error) {
	if s.operations == nil {
		return ref, ErrStorageWriteDisabled
	}
	if err := s.CheckMetadataMutation(ctx, actor, ref, patch); err != nil {
		return ref, err
	}
	payload, _ := json.Marshal(map[string]string{"metadataHash": operationDigest(string(patch))})
	req, hash, err := normalizeOperationRequest(ResourceOperationRequest{ActorID: actor, Kind: "storage.metadata.update", Target: ref, IdempotencyKey: uuid.NewString(), Payload: payload})
	if err != nil {
		return ref, err
	}
	op := newResourceOperation(req, hash)
	token := uuid.NewString()
	now := time.Now().UTC()
	until := now.Add(resourceOperationLease)
	op.Status = model.ResourceOperationRunning
	op.WorkerToken = token
	op.StartedAt = &now
	op.LeaseUntil = &until
	if err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := insertResourceOperation(tx, op); err != nil {
			return err
		}
		return tx.Model(op).Updates(map[string]interface{}{"started_at": gorm.Expr("UTC_TIMESTAMP(3)"), "lease_until": gorm.Expr("DATE_ADD(UTC_TIMESTAMP(3), INTERVAL 45 SECOND)")}).Error
	}); err != nil {
		return ref, err
	}
	x := &ResourceOperationExecution{Operation: *op, Target: ref, Payload: payload, service: s.operations}
	var result model.ResourceRef
	if err = x.Check(ctx); err == nil {
		err = StorageRequireActionEnabled(ctx, s.db, ref.ClusterID, storageMetadataAction)
	}
	if err != nil {
		err = storageBeforeWriteFailure(err)
	} else {
		writeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		result, err = write(writeCtx)
		cancel()
		if err != nil {
			err = storageWriteFailure(err)
		}
	}
	raw, _ := json.Marshal(map[string]interface{}{"completionGoal": "metadata_updated", "target": result, "metadataHash": operationDigest(string(patch))})
	finishCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if finishErr := s.operations.finish(finishCtx, op, raw, err, false); finishErr != nil {
		return result, finishErr
	}
	return result, err
}
