package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const resourceOperationLease = 45 * time.Second

type ResourceOperationExecution struct {
	Operation model.ResourceOperation
	Target    model.ResourceRef
	Payload   json.RawMessage
	service   *ResourceOperationService
}

// Check must immediately precede every external write. A lost/expired lease is
// never taken over; its target stays reserved, even if the old HTTP call finishes.
func (e *ResourceOperationExecution) Check(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := e.service.authorize(ctx, operationRequest(&e.Operation)); err != nil {
		return err
	}
	var op model.ResourceOperation
	if err := e.service.db.WithContext(ctx).Where("id = ? AND status = ? AND worker_token = ? AND lease_until > UTC_TIMESTAMP(3)", e.Operation.ID, model.ResourceOperationRunning, e.Operation.WorkerToken).First(&op).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrResourceOperationLeaseLost
		}
		return err
	}
	if op.CancelRequested {
		return ErrResourceOperationCancelled
	}
	var count int64
	if err := e.service.db.WithContext(ctx).Model(&model.ResourceOperationLock{}).Where("target_key = ? AND operation_id = ?", op.TargetKey, op.ID).Count(&count).Error; err != nil {
		return err
	}
	if count != 1 {
		return ErrResourceOperationLeaseLost
	}
	return nil
}

// Emit accepts only an executor-authored redacted message, never command output,
// Helm values, raw Kubernetes errors, or Secret data.
func (e *ResourceOperationExecution) Emit(ctx context.Context, eventType, message string) error {
	if len(eventType) == 0 || len(eventType) > 64 || len(message) > 512 {
		return ErrResourceOperationInvalid
	}
	if err := e.Check(ctx); err != nil {
		return err
	}
	return e.service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		op, err := lockRunningOperation(tx, e.Operation.ID, e.Operation.WorkerToken)
		if err != nil {
			return err
		}
		if op.CancelRequested {
			return ErrResourceOperationCancelled
		}
		return appendResourceOperationEvent(tx, op, eventType, message)
	})
}

func appendResourceOperationEvent(tx *gorm.DB, op *model.ResourceOperation, eventType, message string) error {
	// All callers hold the operation row lock (or have just inserted its row).
	op.EventSequence++
	if err := tx.Model(&model.ResourceOperation{}).Where("id = ?", op.ID).Update("event_sequence", op.EventSequence).Error; err != nil {
		return err
	}
	return tx.Create(&model.ResourceOperationEvent{OperationID: op.ID, Sequence: op.EventSequence, Type: eventType, Message: message}).Error
}

func lockRunningOperation(tx *gorm.DB, id, token string) (*model.ResourceOperation, error) {
	var op model.ResourceOperation
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND status = ? AND worker_token = ? AND lease_until > UTC_TIMESTAMP(3)", id, model.ResourceOperationRunning, token).First(&op).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrResourceOperationLeaseLost
	}
	return &op, err
}

func (s *ResourceOperationService) Cancel(ctx context.Context, actorID uint, id string) (*model.ResourceOperation, error) {
	if _, err := s.Get(ctx, actorID, id); err != nil {
		return nil, err
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var op model.ResourceOperation
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND actor_id = ?", id, actorID).First(&op).Error; err != nil {
			return err
		}
		if op.Status != model.ResourceOperationPending && op.Status != model.ResourceOperationRunning {
			return nil
		}
		if op.CancelRequested {
			return nil
		}
		updates := map[string]any{"cancel_requested": true}
		if op.Status == model.ResourceOperationPending {
			if s.storagePlans != nil {
				if err := s.storagePlans.finishSnapshotCoordination(tx, &op, model.ResourceOperationCancelled, nil); err != nil {
					return err
				}
			}
			updates["status"] = model.ResourceOperationCancelled
			updates["finished_at"] = gorm.Expr("UTC_TIMESTAMP(3)")
			if err := tx.Where("target_key = ? AND operation_id = ?", op.TargetKey, op.ID).Delete(&model.ResourceOperationLock{}).Error; err != nil {
				return err
			}
		}
		if err := tx.Model(&op).Updates(updates).Error; err != nil {
			return err
		}
		return appendResourceOperationEvent(tx, &op, "cancel-requested", "已请求停止执行；取消不会撤销已发生的变更")
	})
	if err != nil {
		return nil, err
	}
	return s.Get(ctx, actorID, id)
}

// Run is tied to the plugin lifecycle, not a request. Register all executors
// before calling it. Multiple instances share SQL row locks and durable target
// reservations. Running operations are NEVER retried after lease expiry.
func (s *ResourceOperationService) Run(ctx context.Context) {
	var observerDone chan struct{}
	if s.storagePlans != nil {
		observerDone = make(chan struct{})
		go func() { defer close(observerDone); s.storagePlans.observePolicies(ctx) }()
	}
	var workers sync.WaitGroup
	for i := 0; i < 4; i++ {
		workers.Add(1)
		go func() { defer workers.Done(); s.workerLoop(ctx) }()
	}
	defer func() {
		workers.Wait()
		if observerDone != nil {
			<-observerDone
			s.storagePlans.retirePolicyInstance()
		}
	}()
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		recoveryCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		_ = s.RecoverExpired(recoveryCtx)
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *ResourceOperationService) workerLoop(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		claimCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		op, err := s.claim(claimCtx)
		cancel()
		if err == nil && op != nil {
			s.execute(ctx, op)
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *ResourceOperationService) claim(ctx context.Context) (*model.ResourceOperation, error) {
	s.mu.RLock()
	kinds := make([]string, 0, len(s.executors))
	for kind := range s.executors {
		kinds = append(kinds, kind)
	}
	s.mu.RUnlock()
	if len(kinds) == 0 {
		return nil, nil
	}
	var op model.ResourceOperation
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).Where("status = ? AND kind IN ?", model.ResourceOperationPending, kinds).Order("created_at ASC, id ASC").First(&op).Error; err != nil {
			return err
		}
		var reservation model.ResourceOperationLock
		if err := tx.Where("target_key = ? AND operation_id = ?", op.TargetKey, op.ID).First(&reservation).Error; err != nil {
			return err
		}
		op.WorkerToken = uuid.NewString()
		if err := tx.Model(&op).Updates(map[string]any{"status": model.ResourceOperationRunning, "worker_token": op.WorkerToken, "started_at": gorm.Expr("UTC_TIMESTAMP(3)"), "lease_until": gorm.Expr("DATE_ADD(UTC_TIMESTAMP(3), INTERVAL 45 SECOND)")}).Error; err != nil {
			return err
		}
		op.Status = model.ResourceOperationRunning
		return appendResourceOperationEvent(tx, &op, "started", "任务开始执行")
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &op, err
}

func (s *ResourceOperationService) heartbeat(ctx context.Context, op *model.ResourceOperation) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		current, err := lockRunningOperation(tx, op.ID, op.WorkerToken)
		if err != nil {
			return err
		}
		if current.CancelRequested {
			return ErrResourceOperationCancelled
		}
		return tx.Model(current).Update("lease_until", gorm.Expr("DATE_ADD(UTC_TIMESTAMP(3), INTERVAL 45 SECOND)")).Error
	})
}

func invokeResourceExecutor(ctx context.Context, executor ResourceOperationExecutor, execution *ResourceOperationExecution) (result json.RawMessage, err error) {
	defer func() {
		if recover() != nil {
			result = nil
			err = errors.New("executor panic; outcome requires verification")
		}
	}()
	return executor.Execute(ctx, execution)
}

func (s *ResourceOperationService) execute(parent context.Context, op *model.ResourceOperation) {
	r, err := s.registration(op.Kind)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 15*time.Minute)
	defer cancel()
	execution := &ResourceOperationExecution{Operation: *op, Target: op.Target, Payload: op.Payload, service: s}
	var result json.RawMessage
	var executionErr error
	if err := execution.Check(ctx); err != nil {
		if errors.Is(err, ErrResourceOperationCancelled) || errors.Is(err, context.Canceled) {
			executionErr = ResourceOperationSafeFailure("Cancelled", "任务在变更前已取消，没有执行回滚")
		} else {
			executionErr = ResourceOperationSafeFailure("AuthorizationDenied", "执行前授权或租约验证失败，未执行变更")
		}
	} else {
		done := make(chan struct{})
		go func() {
			defer close(done)
			ticker := time.NewTicker(10 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					if execution.Check(ctx) != nil || s.heartbeat(ctx, op) != nil {
						cancel()
						return
					}
				}
			}
		}()
		result, executionErr = invokeResourceExecutor(ctx, r.executor, execution)
		if executionErr == nil {
			executionErr = execution.Check(ctx)
		}
		cancel()
		<-done
	}
	finishCtx, finishCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer finishCancel()
	_ = s.finish(finishCtx, op, result, executionErr, r.access == ClusterGovernanceRead)
}

func resourceOperationOutcome(err error, readOnly bool) (status, code, message string) {
	if err == nil {
		return model.ResourceOperationSucceeded, "", "任务已完成"
	}
	var safe *ResourceOperationFailure
	if errors.As(err, &safe) {
		if safe.Code == "Cancelled" {
			return model.ResourceOperationCancelled, safe.Code, safe.Message
		}
		return model.ResourceOperationFailed, safe.Code, safe.Message
	}
	if readOnly {
		if errors.Is(err, context.Canceled) || errors.Is(err, ErrResourceOperationCancelled) {
			return model.ResourceOperationCancelled, "Cancelled", "巡检已取消，没有执行回滚"
		}
		return model.ResourceOperationFailed, "InspectionFailed", "巡检未完成"
	}
	return model.ResourceOperationNeedsAttention, "OutcomeUncertain", "执行已中断或结果无法确认；需核实实际资源状态，目标仍被保留"
}

func (s *ResourceOperationService) finish(ctx context.Context, op *model.ResourceOperation, result json.RawMessage, executionErr error, readOnly bool) error {
	status, code, message := resourceOperationOutcome(executionErr, readOnly)
	if err := validateOperationResult(result); err != nil {
		// Executor output is never echoed into diagnostics. Invalid or oversized
		// results cannot turn an uncertain external effect into a safe failure.
		result = nil
		status, code, message = model.ResourceOperationNeedsAttention, "InvalidExecutorResult", "执行结果无法安全保存，需要核实实际资源状态"
		executionErr = err
	}
	if len(code) > 64 || len(message) > 512 {
		status, code, message = model.ResourceOperationNeedsAttention, "InvalidExecutorFailure", "执行结果需要核实"
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		current, err := lockRunningOperation(tx, op.ID, op.WorkerToken)
		if err != nil {
			return err
		}
		updates := map[string]any{"status": status, "error_code": code, "error_message": "", "finished_at": gorm.Expr("UTC_TIMESTAMP(3)"), "lease_until": nil, "worker_token": ""}
		if executionErr != nil {
			updates["error_message"] = message
		}
		if len(result) > 0 {
			updates["result"] = []byte(result)
		}
		if err := tx.Model(current).Updates(updates).Error; err != nil {
			return err
		}
		if s.storagePlans != nil {
			if err := s.storagePlans.finishSnapshotCoordination(tx, op, status, result); err != nil {
				return err
			}
		}
		if status != model.ResourceOperationNeedsAttention {
			if err := tx.Where("target_key = ? AND operation_id = ?", op.TargetKey, op.ID).Delete(&model.ResourceOperationLock{}).Error; err != nil {
				return err
			}
		}
		return appendResourceOperationEvent(tx, current, "finished", message)
	})
}

// RecoverExpired records uncertainty rather than replaying writes. It does not
// release the target reservation. This also covers abrupt process termination.
func (s *ResourceOperationService) RecoverExpired(ctx context.Context) error {
	for i := 0; i < 100; i++ {
		err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var op model.ResourceOperation
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).Where("status = ? AND (lease_until IS NULL OR lease_until <= UTC_TIMESTAMP(3))", model.ResourceOperationRunning).Order("id ASC").First(&op).Error; err != nil {
				return err
			}
			if err := tx.Model(&op).Updates(map[string]any{"status": model.ResourceOperationNeedsAttention, "error_code": "WorkerInterrupted", "error_message": "执行租约已失效，结果需要核实；系统不会自动重放任务", "worker_token": "", "lease_until": nil, "finished_at": gorm.Expr("UTC_TIMESTAMP(3)")}).Error; err != nil {
				return err
			}
			return appendResourceOperationEvent(tx, &op, "interrupted", "任务中断，目标继续保留；取消不会回滚已发生的变更")
		})
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("recover resource operations: %w", err)
		}
	}
	return nil
}
