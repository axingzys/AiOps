package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"k8s.io/client-go/rest"
)

const ClusterGovernanceExecute ClusterGovernanceAccess = "execute"

var (
	ErrResourceOperationConflict     = errors.New("幂等键已用于不同请求")
	ErrResourceOperationTargetBusy   = errors.New("目标已有未完成或结果待核实的任务")
	ErrResourceOperationInvalid      = errors.New("任务参数无效")
	ErrResourceOperationLeaseLost    = errors.New("任务执行租约已失效")
	ErrResourceOperationCancelled    = errors.New("任务已请求取消；不代表回滚")
	ErrResourceOperationNotUncertain = errors.New("仅结果待核实的任务可以人工解除占用")
)

type ResourceOperationRequest struct {
	ActorID        uint
	Kind           string
	Target         model.ResourceRef
	IdempotencyKey string
	Payload        json.RawMessage // Nonsecret plan references only; not user-visible.
}

type ResourceOperationExecutor interface {
	Validate(context.Context, ResourceOperationRequest) error
	Execute(context.Context, *ResourceOperationExecution) (json.RawMessage, error)
}

// Authorize is required for Execute access. It must recheck actual current
// namespace/resource permissions without making changes, including on reads.
type ResourceOperationAuthorizer interface {
	Authorize(context.Context, ResourceOperationRequest) error
}

type resourceOperationRegistration struct {
	access   ClusterGovernanceAccess
	executor ResourceOperationExecutor
}

type ResourceOperationService struct {
	db            *gorm.DB
	clusters      *ClusterService
	mu            sync.RWMutex
	executors     map[string]resourceOperationRegistration
	storagePlans  *StoragePlanService
	resolveConfig func(context.Context, uint, uint) (*rest.Config, error)
}

func NewResourceOperationService(db *gorm.DB, clusters *ClusterService) *ResourceOperationService {
	return &ResourceOperationService{db: db, clusters: clusters, executors: map[string]resourceOperationRegistration{}}
}

func MigrateResourceOperations(db *gorm.DB) error {
	return db.AutoMigrate(&model.ResourceOperation{}, &model.ResourceOperationLock{}, &model.ResourceOperationEvent{}, &model.ResourceOperationInspectionBatch{}, &model.ResourceOperationInspectionChild{})
}

func (s *ResourceOperationService) Register(kind string, access ClusterGovernanceAccess, executor ResourceOperationExecutor) error {
	if kind == "" || len(kind) > 64 || executor == nil {
		return ErrResourceOperationInvalid
	}
	if access != ClusterGovernanceRead && access != ClusterGovernanceManage && access != ClusterGovernanceExecute {
		return ErrResourceOperationInvalid
	}
	if access == ClusterGovernanceExecute {
		if _, ok := executor.(ResourceOperationAuthorizer); !ok {
			return errors.New("resource executor requires current resource authorization")
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.executors[kind]; exists {
		return errors.New("operation executor already registered")
	}
	s.executors[kind] = resourceOperationRegistration{access, executor}
	return nil
}

func (s *ResourceOperationService) registration(kind string) (resourceOperationRegistration, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.executors[kind]
	if !ok {
		return r, ErrResourceOperationInvalid
	}
	return r, nil
}

func operationRequest(op *model.ResourceOperation) ResourceOperationRequest {
	return ResourceOperationRequest{ActorID: op.ActorID, Kind: op.Kind, Target: op.Target, IdempotencyKey: op.IdempotencyKey, Payload: op.Payload}
}

func (s *ResourceOperationService) authorize(ctx context.Context, req ResourceOperationRequest) error {
	r, err := s.registration(req.Kind)
	if err != nil {
		return err
	}
	if r.access == ClusterGovernanceExecute {
		if s.clusters == nil && s.resolveConfig == nil {
			return ErrClusterAccessDenied
		}
		resolve := s.resolveConfig
		if resolve == nil {
			resolve = s.clusters.GetRESTConfigForUser
		}
		if _, err := resolve(ctx, req.Target.ClusterID, req.ActorID); err != nil {
			return err
		}
	} else if err := NewClusterAccessService(s.db).Check(ctx, uint64(req.Target.ClusterID), req.ActorID, r.access); err != nil {
		return err
	}
	if a, ok := r.executor.(ResourceOperationAuthorizer); ok {
		return a.Authorize(ctx, req)
	}
	return nil
}

func operationDigest(value any) string {
	b, _ := json.Marshal(value)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func operationTargetKey(target model.ResourceRef) string {
	// UID intentionally excluded: a delete/recreate must not bypass an unresolved
	// reservation for this logical target.
	return operationDigest([]any{target.ClusterID, target.APIGroup, target.Resource, target.Namespace, target.Name})
}

func normalizeOperationRequest(req ResourceOperationRequest) (ResourceOperationRequest, string, error) {
	if req.ActorID == 0 || req.Target.ClusterID == 0 || req.Target.Resource == "" || req.Target.Name == "" || req.Kind == "" || len(req.Kind) > 64 || strings.TrimSpace(req.IdempotencyKey) == "" || len(req.IdempotencyKey) > 128 || len(req.Payload) > 16384 {
		return req, "", ErrResourceOperationInvalid
	}
	if len(req.Payload) == 0 {
		req.Payload = json.RawMessage(`{}`)
	}
	var canonical any
	decoder := json.NewDecoder(bytes.NewReader(req.Payload))
	decoder.UseNumber()
	if !json.Valid(req.Payload) || decoder.Decode(&canonical) != nil {
		return req, "", ErrResourceOperationInvalid
	}
	req.Payload, _ = json.Marshal(canonical)
	return req, operationDigest(struct {
		Kind    string
		Target  model.ResourceRef
		Payload json.RawMessage
	}{req.Kind, req.Target, req.Payload}), nil
}

func newResourceOperation(req ResourceOperationRequest, hash string) *model.ResourceOperation {
	return &model.ResourceOperation{ID: uuid.NewString(), ActorID: req.ActorID, IdempotencyKey: req.IdempotencyKey, RequestHash: hash, Kind: req.Kind, Target: req.Target, TargetKey: operationTargetKey(req.Target), Payload: req.Payload, Status: model.ResourceOperationPending}
}

func (s *ResourceOperationService) Submit(ctx context.Context, req ResourceOperationRequest) (*model.ResourceOperation, error) {
	return s.submitWithConsumption(ctx, req, nil)
}

// Only in-package domain services may consume their persisted plan in the same
// SQL transaction as the existing reservation and operation insertion.
func (s *ResourceOperationService) submitWithConsumption(ctx context.Context, req ResourceOperationRequest, consume func(*gorm.DB, *model.ResourceOperation) error) (*model.ResourceOperation, error) {
	req, hash, err := normalizeOperationRequest(req)
	if err != nil {
		return nil, err
	}
	if err := s.authorize(ctx, req); err != nil {
		return nil, err
	}
	var existing model.ResourceOperation
	err = s.db.WithContext(ctx).Where("actor_id = ? AND idempotency_key = ?", req.ActorID, req.IdempotencyKey).First(&existing).Error
	if err == nil {
		if existing.RequestHash != hash {
			return nil, ErrResourceOperationConflict
		}
		return &existing, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	r, _ := s.registration(req.Kind)
	if err := r.executor.Validate(ctx, req); err != nil {
		if s.db.WithContext(ctx).Where("actor_id = ? AND idempotency_key = ?", req.ActorID, req.IdempotencyKey).First(&existing).Error == nil {
			if existing.RequestHash != hash {
				return nil, ErrResourceOperationConflict
			}
			return &existing, nil
		}
		return nil, err
	}
	op := newResourceOperation(req, hash)
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if consume != nil {
			if err := consume(tx, op); err != nil {
				return err
			}
		}
		return insertResourceOperation(tx, op)
	})
	if err != nil {
		// Concurrent duplicate submissions converge on the actor-scoped key.
		if e := s.db.WithContext(ctx).Where("actor_id = ? AND idempotency_key = ?", req.ActorID, req.IdempotencyKey).First(&existing).Error; e == nil {
			if existing.RequestHash != hash {
				return nil, ErrResourceOperationConflict
			}
			return &existing, nil
		}
		return nil, err
	}
	return op, nil
}

func insertResourceOperation(tx *gorm.DB, op *model.ResourceOperation) error {
	reservation := model.ResourceOperationLock{TargetKey: op.TargetKey, OperationID: op.ID}
	result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&reservation)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrResourceOperationTargetBusy
	}
	// CLIENT_FOUND_ROWS can report a no-op duplicate UPDATE as one affected row.
	// Verify reservation ownership instead of trusting affected-row semantics.
	var stored model.ResourceOperationLock
	if err := tx.Where("target_key = ?", op.TargetKey).First(&stored).Error; err != nil {
		return err
	}
	if stored.OperationID != op.ID {
		return ErrResourceOperationTargetBusy
	}
	if err := tx.Create(op).Error; err != nil {
		return err
	}
	return appendResourceOperationEvent(tx, op, "queued", "任务已排队")
}

func (s *ResourceOperationService) Get(ctx context.Context, actorID uint, id string) (*model.ResourceOperation, error) {
	var op model.ResourceOperation
	// Include actor in the SELECT: even administrators cannot enumerate another
	// person's operation payload or events.
	if err := s.db.WithContext(ctx).Where("id = ? AND actor_id = ?", id, actorID).First(&op).Error; err != nil {
		return nil, err
	}
	if err := s.authorize(ctx, operationRequest(&op)); err != nil {
		return nil, err
	}
	return &op, nil
}

func (s *ResourceOperationService) List(ctx context.Context, actorID uint, limit int) ([]model.ResourceOperation, error) {
	if _, err := resolveActivePlatformAdmin(ctx, s.db, actorID); err != nil {
		return nil, err
	}
	if limit < 1 || limit > 100 {
		limit = 50
	}
	var candidates []model.ResourceOperation
	if err := s.db.WithContext(ctx).Where("actor_id = ?", actorID).Order("created_at DESC, id DESC").Limit(limit).Find(&candidates).Error; err != nil {
		return nil, err
	}
	items := []model.ResourceOperation{}
	for _, op := range candidates {
		if err := s.authorize(ctx, operationRequest(&op)); err == nil {
			items = append(items, op)
		}
	}
	return items, nil
}

func (s *ResourceOperationService) Events(ctx context.Context, actorID uint, id string, after uint64) ([]model.ResourceOperationEvent, error) {
	if _, err := s.Get(ctx, actorID, id); err != nil {
		return nil, err
	}
	events := []model.ResourceOperationEvent{}
	err := s.db.WithContext(ctx).Where("operation_id = ? AND sequence > ?", id, after).Order("sequence ASC").Limit(200).Find(&events).Error
	return events, err
}

// SafeFailure may only be returned when the executor knows no external change
// occurred (or, for a read-only task, no uncertain write can exist).
type ResourceOperationFailure struct{ Code, Message string }

func (e *ResourceOperationFailure) Error() string { return e.Message }
func ResourceOperationSafeFailure(code, message string) error {
	return &ResourceOperationFailure{Code: code, Message: message}
}

func validateOperationResult(result json.RawMessage) error {
	if len(result) > 65536 || (len(result) > 0 && !json.Valid(result)) {
		return fmt.Errorf("invalid redacted operation result")
	}
	return nil
}
