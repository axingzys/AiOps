// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package operation

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
)

func TestWorkerDefaultsAndBatchLimit(t *testing.T) {
	store := &fakeStore{}
	target := newTestIsolatedKindTargetGate(t, "worker-a")
	manager := &fakeLeaseManager{isolatedTarget: target}
	worker, err := NewWorker(WorkerConfig{
		Environment: WorkerEnvironmentIsolated, WorkerID: "worker-a", BatchSize: 200,
		IsolatedKindTarget: target,
	}, store, NewExecutorRegistry(), manager, newTestSealedExecutionGuard(t, nil))
	if err != nil {
		t.Fatalf("NewWorker() error = %v", err)
	}
	if err := worker.PendingCycle(context.Background()); err != nil {
		t.Fatalf("PendingCycle() error = %v", err)
	}

	request := store.lastPendingRequest()
	if request.Limit != MaximumBatchSize {
		t.Fatalf("claim limit = %d, want %d", request.Limit, MaximumBatchSize)
	}
	if request.LeaseTTL != DefaultLeaseTTL {
		t.Fatalf("lease ttl = %s, want %s", request.LeaseTTL, DefaultLeaseTTL)
	}
	if request.DefaultMaxAttempts != DefaultMaxAttempts {
		t.Fatalf("max attempts = %d, want %d", request.DefaultMaxAttempts, DefaultMaxAttempts)
	}
	if delay := request.BusyDelay(); delay < DefaultBusyDelayMin || delay > DefaultBusyDelayMax {
		t.Fatalf("busy delay = %s, want [%s,%s]", delay, DefaultBusyDelayMin, DefaultBusyDelayMax)
	}
}

func TestWorkerTickerBoundaryDeterministicallyPrefersCancellation(t *testing.T) {
	t.Run("cancelled before selected ticker does not probe", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		calls := 0
		err := revalidateWorkerTickerBoundary(ctx, func(context.Context) error {
			calls++
			return ErrIsolatedKindTargetNotTrusted
		})
		if !errors.Is(err, context.Canceled) || calls != 0 {
			t.Fatalf("ticker boundary error=%v calls=%d, want context.Canceled and no probe", err, calls)
		}
	})

	t.Run("cancelled during target probe masks probe error", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		calls := 0
		err := revalidateWorkerTickerBoundary(ctx, func(context.Context) error {
			calls++
			cancel()
			return ErrIsolatedKindTargetNotTrusted
		})
		if !errors.Is(err, context.Canceled) || calls != 1 {
			t.Fatalf("ticker boundary error=%v calls=%d, want context.Canceled after one probe", err, calls)
		}
	})
}

func TestWorkerRequiresDoubleLeaseAndChecksGuardAtEveryBoundary(t *testing.T) {
	claim := testClaim(1, "install", false)
	store := &fakeStore{pending: []Claim{claim}}
	lease := &fakeExecutionLease{}
	manager := &fakeLeaseManager{lease: lease}
	stages := &stageRecorder{}
	executor := &fakeExecutor{
		executeFn: func(ctx context.Context, guard ExecutionGuard, operation model.Operation) (ExecutionResult, error) {
			if err := guard.Check(ctx, GuardRequest{Stage: GuardStageBeforeMutation}); err != nil {
				return ExecutionResult{}, err
			}
			return ExecutionResult{SummaryJSONRedacted: `{"release":"loki"}`}, nil
		},
	}
	registry := NewExecutorRegistry()
	if err := registry.Register("install", executor); err != nil {
		t.Fatal(err)
	}
	worker := mustWorker(t, store, registry, manager, stages)

	if err := worker.PendingCycle(context.Background()); err != nil {
		t.Fatalf("PendingCycle() error = %v", err)
	}
	if got := manager.acquireCount(); got != 1 {
		t.Fatalf("Kubernetes Lease acquisitions = %d, want 1", got)
	}
	if got := lease.releaseCount(); got != 1 {
		t.Fatalf("Kubernetes Lease releases = %d, want 1", got)
	}
	if executor.executeCount.Load() != 1 || executor.successFinalizeCount.Load() != 1 {
		t.Fatalf("executor calls execute=%d finalizeSuccess=%d, want 1/1", executor.executeCount.Load(), executor.successFinalizeCount.Load())
	}
	finalizations := store.finalizationSnapshot()
	if len(finalizations) != 1 || finalizations[0].state.Status != model.OperationStatusSucceeded {
		t.Fatalf("finalizations = %#v, want one success", finalizations)
	}

	for _, stage := range []GuardStage{
		GuardStageClaimed,
		GuardStageExecutionLeaseAcquired,
		GuardStageBeforeExecute,
		GuardStageBeforeMutation,
		GuardStageBeforeFinalizeSuccess,
	} {
		if !stages.contains(stage) {
			t.Errorf("guard stage %q was not checked", stage)
		}
	}
	if got := store.checkLeaseCount(); got < 4 {
		t.Fatalf("DB lease checks = %d, want at least 4", got)
	}
}

func TestWorkerUnknownActionFailsClosedWithoutCallingCluster(t *testing.T) {
	store := &fakeStore{pending: []Claim{testClaim(2, "future-action", false)}}
	manager := &fakeLeaseManager{lease: &fakeExecutionLease{}}
	worker := mustWorker(t, store, NewExecutorRegistry(), manager, &stageRecorder{})

	if err := worker.PendingCycle(context.Background()); err != nil {
		t.Fatalf("PendingCycle() error = %v", err)
	}
	if got := manager.acquireCount(); got != 0 {
		t.Fatalf("Kubernetes Lease acquisitions = %d, want 0", got)
	}
	finalizations := store.finalizationSnapshot()
	if len(finalizations) != 1 {
		t.Fatalf("finalizations = %d, want 1", len(finalizations))
	}
	state := finalizations[0].state
	if state.Status != model.OperationStatusFailed || state.Failure.Code != "UNSUPPORTED_OPERATION_ACTION" || state.RecoveryHold {
		t.Fatalf("unexpected fail-closed state: %#v", state)
	}
}

func TestWorkerUnknownRecoveryActionCreatesHold(t *testing.T) {
	store := &fakeStore{expired: []Claim{testClaim(3, "removed-action", true)}}
	worker := mustWorker(t, store, NewExecutorRegistry(), &fakeLeaseManager{}, &stageRecorder{})

	if err := worker.RecoverCycle(context.Background()); err != nil {
		t.Fatalf("RecoverCycle() error = %v", err)
	}
	state := store.finalizationSnapshot()[0].state
	if !state.RecoveryHold || state.Failure.Code != "RECOVERY_REQUIRED" || state.Phase != "RecoveryRequired" {
		t.Fatalf("unexpected recovery state: %#v", state)
	}
}

func TestWorkerCancelsClaimedPendingBeforeAcquiringKubernetesLease(t *testing.T) {
	claim := testClaim(30, "install", false)
	cancelledAt := time.Date(2026, 9, 5, 9, 59, 0, 0, time.UTC)
	claim.Operation.CancelRequestedAt = &cancelledAt
	store := &fakeStore{pending: []Claim{claim}}
	executor := &fakeExecutor{}
	registry := NewExecutorRegistry()
	if err := registry.Register("install", executor); err != nil {
		t.Fatal(err)
	}
	manager := &fakeLeaseManager{lease: &fakeExecutionLease{}}
	worker := mustWorker(t, store, registry, manager, &stageRecorder{})

	if err := worker.PendingCycle(context.Background()); err != nil {
		t.Fatalf("PendingCycle() error = %v", err)
	}
	if manager.acquireCount() != 0 || executor.executeCount.Load() != 0 {
		t.Fatalf("cancelled operation reached cluster: lease=%d execute=%d", manager.acquireCount(), executor.executeCount.Load())
	}
	if store.cancellationCheckCount() != 0 {
		t.Fatal("claim-time cancellation performed a redundant fallible database read")
	}
	if executor.failureFinalizeCount.Load() != 1 {
		t.Fatalf("failure finalizer calls = %d, want 1", executor.failureFinalizeCount.Load())
	}
	state := store.finalizationSnapshot()[0].state
	if state.Status != model.OperationStatusCancelled || state.Phase != "Cancelled" || state.Failure.Code != "OPERATION_CANCELLED" || state.RecoveryHold {
		t.Fatalf("cancelled terminal state = %#v", state)
	}
}

func TestWorkerCancellationAtFirstMutationBoundaryIsSafe(t *testing.T) {
	claim := testClaim(31, "install", false)
	// Initial, lease-acquired and before-execute checks are clear. The first
	// BeforeMutation check observes cancellation and therefore no write began.
	store := &fakeStore{pending: []Claim{claim}, cancellationResponses: []bool{false, false, false, true}}
	executor := &fakeExecutor{executeFn: func(ctx context.Context, guard ExecutionGuard, _ model.Operation) (ExecutionResult, error) {
		return ExecutionResult{}, guard.Check(ctx, GuardRequest{Stage: GuardStageBeforeMutation})
	}}
	registry := NewExecutorRegistry()
	if err := registry.Register("install", executor); err != nil {
		t.Fatal(err)
	}
	worker := mustWorker(t, store, registry, &fakeLeaseManager{lease: &fakeExecutionLease{}}, &stageRecorder{})

	if err := worker.PendingCycle(context.Background()); err != nil {
		t.Fatalf("PendingCycle() error = %v", err)
	}
	state := store.finalizationSnapshot()[0].state
	if state.Status != model.OperationStatusCancelled || state.RecoveryHold {
		t.Fatalf("first-boundary cancellation = %#v, want safe cancellation", state)
	}
}

func TestWorkerCancellationAfterMutationBoundaryCreatesRecoveryHold(t *testing.T) {
	claim := testClaim(32, "upgrade", false)
	// Cancellation becomes visible at the second mutation boundary. A prior
	// boundary passed, so the worker cannot prove the first write did not land.
	store := &fakeStore{pending: []Claim{claim}, cancellationResponses: []bool{false, false, false, false, true}}
	executor := &fakeExecutor{executeFn: func(ctx context.Context, guard ExecutionGuard, _ model.Operation) (ExecutionResult, error) {
		if err := guard.Check(ctx, GuardRequest{Stage: GuardStageBeforeMutation}); err != nil {
			return ExecutionResult{}, err
		}
		return ExecutionResult{}, guard.Check(ctx, GuardRequest{Stage: GuardStageBeforeMutation})
	}}
	registry := NewExecutorRegistry()
	if err := registry.Register("upgrade", executor); err != nil {
		t.Fatal(err)
	}
	worker := mustWorker(t, store, registry, &fakeLeaseManager{lease: &fakeExecutionLease{}}, &stageRecorder{})

	if err := worker.PendingCycle(context.Background()); err != nil {
		t.Fatalf("PendingCycle() error = %v", err)
	}
	state := store.finalizationSnapshot()[0].state
	if state.Status != model.OperationStatusFailed || !state.RecoveryHold || state.Failure.Code != "RECOVERY_REQUIRED" ||
		state.Failure.DetailsJSONRedacted != `{"trigger":"cancelRequested"}` {
		t.Fatalf("post-mutation cancellation = %#v, want recovery hold", state)
	}
}

func TestWorkerHeartbeatPollsCancellationAndStopsRunningDriver(t *testing.T) {
	claim := testClaim(34, "upgrade", false)
	store := &fakeStore{pending: []Claim{claim}}
	driverCancelled := make(chan struct{})
	executor := &fakeExecutor{executeFn: func(ctx context.Context, guard ExecutionGuard, _ model.Operation) (ExecutionResult, error) {
		if err := guard.Check(ctx, GuardRequest{Stage: GuardStageBeforeMutation}); err != nil {
			return ExecutionResult{}, err
		}
		// Publish cancellation only after the driver crosses its mutation
		// boundary. Counting polling calls races with the heartbeat goroutine.
		store.mu.Lock()
		store.cancellationDefault = true
		store.mu.Unlock()
		<-ctx.Done()
		close(driverCancelled)
		return ExecutionResult{}, ctx.Err()
	}}
	registry := NewExecutorRegistry()
	if err := registry.Register("upgrade", executor); err != nil {
		t.Fatal(err)
	}
	worker := mustWorkerWithConfig(t, WorkerConfig{
		Environment:       WorkerEnvironmentIsolated,
		WorkerID:          "worker-test",
		LeaseTTL:          100 * time.Millisecond,
		HeartbeatInterval: 2 * time.Millisecond,
	}, store, registry, &fakeLeaseManager{lease: &fakeExecutionLease{}}, &stageRecorder{})

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := worker.PendingCycle(ctx); err != nil {
		t.Fatalf("PendingCycle() error = %v", err)
	}
	select {
	case <-driverCancelled:
	default:
		t.Fatal("running driver did not receive cooperative cancellation")
	}
	state := store.finalizationSnapshot()[0].state
	if state.Status != model.OperationStatusFailed || !state.RecoveryHold || state.Failure.Code != "RECOVERY_REQUIRED" {
		t.Fatalf("heartbeat cancellation state = %#v, want recovery hold", state)
	}
}

func TestWorkerRecoverySafeRetryHonorsCancellationAfterObservation(t *testing.T) {
	claim := testClaim(33, "upgrade", true)
	store := &fakeStore{expired: []Claim{claim}, cancellationResponses: []bool{true}}
	executor := &fakeExecutor{recoverFn: func(context.Context, ExecutionGuard, model.Operation) (RecoveryDecision, error) {
		return RecoveryDecision{Disposition: RecoveryRetry}, nil
	}}
	registry := NewExecutorRegistry()
	if err := registry.Register("upgrade", executor); err != nil {
		t.Fatal(err)
	}
	worker := mustWorker(t, store, registry, &fakeLeaseManager{lease: &fakeExecutionLease{}}, &stageRecorder{})

	if err := worker.RecoverCycle(context.Background()); err != nil {
		t.Fatalf("RecoverCycle() error = %v", err)
	}
	if executor.recoverCount.Load() != 1 {
		t.Fatal("recovery was interrupted before it established a safe outcome")
	}
	state := store.finalizationSnapshot()[0].state
	if state.Status != model.OperationStatusCancelled || state.RecoveryHold {
		t.Fatalf("safe recovery cancellation = %#v", state)
	}
}

func TestWorkerKubernetesHeartbeatFailureCancelsDriverAndCreatesHold(t *testing.T) {
	claim := testClaim(4, "install", false)
	store := &fakeStore{pending: []Claim{claim}}
	lease := &fakeExecutionLease{renewErr: errors.New("lease holder changed")}
	manager := &fakeLeaseManager{lease: lease}
	driverCancelled := make(chan struct{})
	executor := &fakeExecutor{
		executeFn: func(ctx context.Context, _ ExecutionGuard, _ model.Operation) (ExecutionResult, error) {
			<-ctx.Done()
			close(driverCancelled)
			return ExecutionResult{}, ctx.Err()
		},
	}
	registry := NewExecutorRegistry()
	if err := registry.Register("install", executor); err != nil {
		t.Fatal(err)
	}
	worker := mustWorkerWithConfig(t, WorkerConfig{
		Environment:       WorkerEnvironmentIsolated,
		WorkerID:          "worker-test",
		LeaseTTL:          100 * time.Millisecond,
		HeartbeatInterval: 2 * time.Millisecond,
	}, store, registry, manager, &stageRecorder{})

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := worker.PendingCycle(ctx); err != nil {
		t.Fatalf("PendingCycle() error = %v", err)
	}
	select {
	case <-driverCancelled:
	default:
		t.Fatal("driver was not cancelled after Kubernetes Lease renewal failed")
	}
	if lease.renewCount() == 0 {
		t.Fatal("Kubernetes Lease was never renewed")
	}
	state := store.finalizationSnapshot()[0].state
	if !state.RecoveryHold || state.Failure.Code != "RECOVERY_REQUIRED" {
		t.Fatalf("heartbeat failure state = %#v, want recovery hold", state)
	}
}

func TestWorkerDatabaseHeartbeatFailureCancelsDriverAndCreatesHold(t *testing.T) {
	claim := testClaim(5, "upgrade", false)
	store := &fakeStore{pending: []Claim{claim}, renewErr: ErrLeaseLost}
	lease := &fakeExecutionLease{}
	executor := &fakeExecutor{
		executeFn: func(ctx context.Context, _ ExecutionGuard, _ model.Operation) (ExecutionResult, error) {
			<-ctx.Done()
			return ExecutionResult{}, ctx.Err()
		},
	}
	registry := NewExecutorRegistry()
	if err := registry.Register("upgrade", executor); err != nil {
		t.Fatal(err)
	}
	worker := mustWorkerWithConfig(t, WorkerConfig{
		Environment:       WorkerEnvironmentIsolated,
		WorkerID:          "worker-test",
		LeaseTTL:          100 * time.Millisecond,
		HeartbeatInterval: 2 * time.Millisecond,
	}, store, registry, &fakeLeaseManager{lease: lease}, &stageRecorder{})

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := worker.PendingCycle(ctx); err != nil {
		t.Fatalf("PendingCycle() error = %v", err)
	}
	if store.renewCount() == 0 {
		t.Fatal("DB lease was never renewed")
	}
	if lease.renewCount() != 0 {
		t.Fatalf("Kubernetes Lease renewed %d times after DB fencing failed, want 0", lease.renewCount())
	}
	state := store.finalizationSnapshot()[0].state
	if !state.RecoveryHold || state.Failure.Code != "RECOVERY_REQUIRED" {
		t.Fatalf("heartbeat failure state = %#v, want recovery hold", state)
	}
}

func TestWorkerStartupRecoveryUsesExecutorRecoverWithoutIncrementingAttempt(t *testing.T) {
	claim := testClaim(6, "upgrade", true)
	claim.Operation.Attempt = 2
	store := &fakeStore{expired: []Claim{claim}}
	executor := &fakeExecutor{
		recoverFn: func(context.Context, ExecutionGuard, model.Operation) (RecoveryDecision, error) {
			return RecoveryDecision{
				Disposition: RecoveryRetry,
				Failure: SanitizedFailure{
					Code:    "RECOVERY_SAFE_RETRY",
					Message: "No target changes were observed.",
				},
			}, nil
		},
	}
	registry := NewExecutorRegistry()
	if err := registry.Register("upgrade", executor); err != nil {
		t.Fatal(err)
	}
	worker := mustWorker(t, store, registry, &fakeLeaseManager{lease: &fakeExecutionLease{}}, &stageRecorder{})

	if err := worker.RecoverCycle(context.Background()); err != nil {
		t.Fatalf("RecoverCycle() error = %v", err)
	}
	if executor.recoverCount.Load() != 1 || executor.executeCount.Load() != 0 {
		t.Fatalf("executor calls recover=%d execute=%d, want 1/0", executor.recoverCount.Load(), executor.executeCount.Load())
	}
	requeues := store.requeueSnapshot()
	if len(requeues) != 1 {
		t.Fatalf("requeues = %d, want 1", len(requeues))
	}
	if requeues[0].claim.Operation.Attempt != 2 {
		t.Fatalf("recovery changed attempt to %d, want 2", requeues[0].claim.Operation.Attempt)
	}
}

func TestWorkerRecoveryCanConfirmSuccess(t *testing.T) {
	claim := testClaim(7, "uninstall", true)
	store := &fakeStore{expired: []Claim{claim}}
	executor := &fakeExecutor{
		recoverFn: func(context.Context, ExecutionGuard, model.Operation) (RecoveryDecision, error) {
			return RecoveryDecision{Disposition: RecoverySucceeded, Result: ExecutionResult{SummaryJSONRedacted: `{"resourcesGone":true}`}}, nil
		},
	}
	registry := NewExecutorRegistry()
	if err := registry.Register("uninstall", executor); err != nil {
		t.Fatal(err)
	}
	worker := mustWorker(t, store, registry, &fakeLeaseManager{lease: &fakeExecutionLease{}}, &stageRecorder{})

	if err := worker.RecoverCycle(context.Background()); err != nil {
		t.Fatalf("RecoverCycle() error = %v", err)
	}
	state := store.finalizationSnapshot()[0].state
	if state.Status != model.OperationStatusSucceeded || state.Phase != "Recovered" {
		t.Fatalf("recovery final state = %#v", state)
	}
	if executor.successFinalizeCount.Load() != 1 {
		t.Fatalf("success finalizer calls = %d, want 1", executor.successFinalizeCount.Load())
	}
}

func TestWorkerRecoveryFinalizationConflictConvergesToPersistentHold(t *testing.T) {
	claim := testClaim(35, "upgrade", true)
	store := &fakeStore{expired: []Claim{claim}}
	executor := &fakeExecutor{
		recoverFn: func(context.Context, ExecutionGuard, model.Operation) (RecoveryDecision, error) {
			return RecoveryDecision{Disposition: RecoverySucceeded, Result: ExecutionResult{SummaryJSONRedacted: `{"release":"loki"}`}}, nil
		},
		finalizeSuccessErr: errors.New("target pointer commit conflict"),
	}
	registry := NewExecutorRegistry()
	if err := registry.Register("upgrade", executor); err != nil {
		t.Fatal(err)
	}
	worker := mustWorker(t, store, registry, &fakeLeaseManager{lease: &fakeExecutionLease{}}, &stageRecorder{})

	if err := worker.RecoverCycle(context.Background()); err != nil {
		t.Fatalf("RecoverCycle() error = %v", err)
	}
	if executor.successFinalizeCount.Load() != 1 || executor.failureFinalizeCount.Load() != 1 {
		t.Fatalf("finalizer calls success=%d failure=%d, want 1/1", executor.successFinalizeCount.Load(), executor.failureFinalizeCount.Load())
	}
	states := store.finalizationSnapshot()
	if len(states) != 1 || states[0].state.Status != model.OperationStatusFailed || !states[0].state.RecoveryHold ||
		states[0].state.Failure.Code != "RECOVERY_REQUIRED" {
		t.Fatalf("recovery conflict finalizations = %#v", states)
	}
}

func TestWorkerUnclassifiedExecutorErrorCreatesRecoveryHold(t *testing.T) {
	claim := testClaim(8, "install", false)
	store := &fakeStore{pending: []Claim{claim}}
	executor := &fakeExecutor{
		executeFn: func(context.Context, ExecutionGuard, model.Operation) (ExecutionResult, error) {
			return ExecutionResult{}, errors.New("raw error that must not be persisted")
		},
	}
	registry := NewExecutorRegistry()
	if err := registry.Register("install", executor); err != nil {
		t.Fatal(err)
	}
	worker := mustWorker(t, store, registry, &fakeLeaseManager{lease: &fakeExecutionLease{}}, &stageRecorder{})

	if err := worker.PendingCycle(context.Background()); err != nil {
		t.Fatalf("PendingCycle() error = %v", err)
	}
	state := store.finalizationSnapshot()[0].state
	if !state.RecoveryHold || state.Failure.Code != "RECOVERY_REQUIRED" {
		t.Fatalf("unclassified error state = %#v", state)
	}
	if state.Failure.Message == "raw error that must not be persisted" {
		t.Fatal("raw executor error leaked into persistent message")
	}
}

func TestWorkerRetriesOnlyDeterminateFailuresBelowAttemptLimit(t *testing.T) {
	tests := []struct {
		name         string
		attempt      uint32
		wantRequeue  bool
		wantFinalize bool
	}{
		{name: "below maximum", attempt: 2, wantRequeue: true},
		{name: "at maximum", attempt: 3, wantFinalize: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			claim := testClaim(9, "upgrade", false)
			claim.Operation.Attempt = test.attempt
			claim.Operation.MaxAttempts = 3
			store := &fakeStore{pending: []Claim{claim}}
			executor := &fakeExecutor{
				executeFn: func(context.Context, ExecutionGuard, model.Operation) (ExecutionResult, error) {
					return ExecutionResult{}, &ExecutionError{Failure: SanitizedFailure{
						Code:      "API_TEMPORARY",
						Message:   "The target API is temporarily unavailable.",
						Retryable: true,
					}}
				},
			}
			registry := NewExecutorRegistry()
			if err := registry.Register("upgrade", executor); err != nil {
				t.Fatal(err)
			}
			worker := mustWorker(t, store, registry, &fakeLeaseManager{lease: &fakeExecutionLease{}}, &stageRecorder{})

			if err := worker.PendingCycle(context.Background()); err != nil {
				t.Fatalf("PendingCycle() error = %v", err)
			}
			if got := len(store.requeueSnapshot()); (got == 1) != test.wantRequeue {
				t.Fatalf("requeues = %d, want requeue=%v", got, test.wantRequeue)
			}
			if got := len(store.finalizationSnapshot()); (got == 1) != test.wantFinalize {
				t.Fatalf("finalizations = %d, want finalize=%v", got, test.wantFinalize)
			}
		})
	}
}

func TestWorkerDefersRecoveryWhenKubernetesLeaseIsUnavailable(t *testing.T) {
	claim := testClaim(10, "install", true)
	store := &fakeStore{expired: []Claim{claim}}
	executor := &fakeExecutor{}
	registry := NewExecutorRegistry()
	if err := registry.Register("install", executor); err != nil {
		t.Fatal(err)
	}
	worker := mustWorker(t, store, registry, &fakeLeaseManager{acquireErr: errors.New("apiserver unavailable")}, &stageRecorder{})

	if err := worker.RecoverCycle(context.Background()); err != nil {
		t.Fatalf("RecoverCycle() error = %v", err)
	}
	releases := store.releaseSnapshot()
	if len(releases) != 1 || releases[0].code != "EXECUTION_LEASE_UNAVAILABLE" {
		t.Fatalf("recovery releases = %#v", releases)
	}
	if executor.recoverCount.Load() != 0 {
		t.Fatal("executor recovery ran without the Kubernetes Lease")
	}
}

func TestWorkerNeverExecutesMoreThanThirtyTwoClaimsPerCycle(t *testing.T) {
	claims := make([]Claim, 40)
	for index := range claims {
		claims[index] = testClaim(uint64(index+100), "observe", false)
	}
	store := &fakeStore{pending: claims}
	executor := &fakeExecutor{}
	registry := NewExecutorRegistry()
	if err := registry.Register("observe", executor); err != nil {
		t.Fatal(err)
	}
	worker := mustWorker(t, store, registry, &fakeLeaseManager{lease: &fakeExecutionLease{}}, &stageRecorder{})

	if err := worker.PendingCycle(context.Background()); err != nil {
		t.Fatalf("PendingCycle() error = %v", err)
	}
	if got := executor.executeCount.Load(); got != MaximumBatchSize {
		t.Fatalf("executions = %d, want %d", got, MaximumBatchSize)
	}
}

func TestWorkerLeavesRunningForRecoveryWhenTerminalTransactionFails(t *testing.T) {
	claim := testClaim(11, "install", false)
	store := &fakeStore{pending: []Claim{claim}}
	executor := &fakeExecutor{finalizeSuccessErr: errors.New("target row conflict")}
	registry := NewExecutorRegistry()
	if err := registry.Register("install", executor); err != nil {
		t.Fatal(err)
	}
	lease := &fakeExecutionLease{}
	worker := mustWorker(t, store, registry, &fakeLeaseManager{lease: lease}, &stageRecorder{})

	if err := worker.PendingCycle(context.Background()); err == nil {
		t.Fatal("PendingCycle() error = nil, want terminal transaction error")
	}
	if got := len(store.finalizationSnapshot()); got != 0 {
		t.Fatalf("committed finalizations = %d, want 0", got)
	}
	if lease.releaseCount() != 1 {
		t.Fatal("Kubernetes Lease was not released after transaction rollback")
	}
}

func TestNewWorkerRejectsUnsafeHeartbeatConfiguration(t *testing.T) {
	target := newTestIsolatedKindTargetGate(t, "worker-a")
	_, err := NewWorker(WorkerConfig{
		Environment:        WorkerEnvironmentIsolated,
		WorkerID:           "worker-a",
		IsolatedKindTarget: target,
		LeaseTTL:           10 * time.Second,
		HeartbeatInterval:  10 * time.Second,
	}, &fakeStore{}, NewExecutorRegistry(), &fakeLeaseManager{isolatedTarget: target}, newTestSealedExecutionGuard(t, &stageRecorder{}))
	if err == nil {
		t.Fatal("NewWorker() accepted heartbeat interval equal to lease TTL")
	}
}

func TestNewWorkerRejectsUnsealedAndTypedNilExecutionGuards(t *testing.T) {
	target := newTestIsolatedKindTargetGate(t, "worker-untrusted-guard")
	config := WorkerConfig{
		Environment:        WorkerEnvironmentIsolated,
		WorkerID:           "worker-untrusted-guard",
		IsolatedKindTarget: target,
	}
	var typedNil *allowAllExecutionGuard
	var typedNilFunc GuardFunc
	for name, guard := range map[string]ExecutionGuard{
		"custom allow-all":   &allowAllExecutionGuard{},
		"function allow-all": GuardFunc(func(context.Context, GuardRequest) error { return nil }),
		"typed nil pointer":  typedNil,
		"typed nil function": typedNilFunc,
		"unsealed verified":  completeVerifiedExecutionGuard(),
		"pointer to seal":    &sealedVerifiedExecutionGuard{guard: completeVerifiedExecutionGuard()},
	} {
		t.Run(name, func(t *testing.T) {
			worker, err := NewWorker(config, &fakeStore{}, NewExecutorRegistry(), &fakeLeaseManager{}, guard)
			if worker != nil || !errors.Is(err, ErrUnverifiedExecutionGuard) {
				t.Fatalf("NewWorker() worker=%#v error=%v, want sealed-guard rejection", worker, err)
			}
		})
	}
}

func TestInternalExecutionGuardWrappersFailClosedWithoutBase(t *testing.T) {
	request := GuardRequest{Stage: GuardStageBeforeMutation}
	if err := (isolatedKindTargetExecutionGuard{}).Check(context.Background(), request); err == nil {
		t.Fatal("isolated target wrapper accepted a nil base guard")
	}
	if err := (productionReadinessExecutionGuard{}).Check(context.Background(), request); err == nil {
		t.Fatal("production readiness wrapper accepted a nil base guard")
	}
}

func TestProductionWorkerCannotStartWithoutExternalRuntimeAttestation(t *testing.T) {
	config := WorkerConfig{
		Environment: WorkerEnvironmentProduction,
		WorkerID:    "production-worker",
	}
	store := &fakeStore{}
	registry := NewExecutorRegistry()
	leases := &fakeLeaseManager{}
	var baseCalls atomic.Int32
	baseGuard := GuardFunc(func(context.Context, GuardRequest) error {
		baseCalls.Add(1)
		return nil
	})

	if _, err := NewWorker(config, store, registry, leases, baseGuard); err == nil {
		t.Fatal("NewWorker() accepted a production worker without the readiness constructor")
	}
	if _, err := NewProductionWorker(context.Background(), config, store, registry, leases, nil, nil); err == nil {
		t.Fatal("NewProductionWorker() accepted a missing execution guard")
	}
	if _, err := NewProductionWorker(context.Background(), config, store, registry, leases, baseGuard, nil); err == nil {
		t.Fatal("NewProductionWorker() accepted a missing concrete readiness gate")
	}

	if worker, err := NewProductionWorker(
		context.Background(), config, store, registry, leases, baseGuard, &capability.ProductionReadinessGate{},
	); err == nil || worker != nil || !errors.Is(err, capability.ErrProductionRuntimeAttestationUnavailable) {
		t.Fatalf("production Worker started without external runtime attestation: worker=%#v error=%v", worker, err)
	}
	if got := baseCalls.Load(); got != 0 {
		t.Fatalf("base guard calls = %d, want 0 while production is blocked", got)
	}
}

func TestProductionWorkerRequiresExplicitProductionEnvironment(t *testing.T) {
	if _, err := NewWorker(
		WorkerConfig{WorkerID: "unspecified-worker"},
		&fakeStore{},
		NewExecutorRegistry(),
		&fakeLeaseManager{},
		GuardFunc(func(context.Context, GuardRequest) error { return nil }),
	); err == nil {
		t.Fatal("NewWorker() accepted an implicit environment")
	}

	_, err := NewProductionWorker(
		context.Background(),
		WorkerConfig{WorkerID: "production-worker"},
		&fakeStore{},
		NewExecutorRegistry(),
		&fakeLeaseManager{},
		GuardFunc(func(context.Context, GuardRequest) error { return nil }),
		nil,
	)
	if err == nil {
		t.Fatal("NewProductionWorker() accepted an implicit environment")
	}
}

func mustWorker(t *testing.T, store Store, registry *ExecutorRegistry, manager ExecutionLeaseManager, guard ExecutionGuard) *Worker {
	t.Helper()
	return mustWorkerWithConfig(t, WorkerConfig{
		Environment: WorkerEnvironmentIsolated,
		WorkerID:    "worker-test",
		Clock:       fixedClock{now: time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)},
		BusyDelay: fixedBusyDelay{
			delay: 2 * time.Second,
		},
	}, store, registry, manager, guard)
}

func mustWorkerWithConfig(t *testing.T, config WorkerConfig, store Store, registry *ExecutorRegistry, manager ExecutionLeaseManager, guard ExecutionGuard) *Worker {
	t.Helper()
	if config.Clock == nil {
		config.Clock = fixedClock{now: time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)}
	}
	if config.BusyDelay == nil {
		config.BusyDelay = fixedBusyDelay{delay: 2 * time.Second}
	}
	if config.Environment == WorkerEnvironmentIsolated && config.IsolatedKindTarget == nil {
		config.IsolatedKindTarget = newTestIsolatedKindTargetGate(t, config.WorkerID)
	}
	if config.Environment == WorkerEnvironmentIsolated {
		bindTestRuntimeTarget(t, registry, manager, config.IsolatedKindTarget)
		guard = newTestSealedExecutionGuard(t, guard)
	}
	worker, err := NewWorker(config, store, registry, manager, guard)
	if err != nil {
		t.Fatalf("NewWorker() error = %v", err)
	}
	return worker
}

func newTestSealedExecutionGuard(t *testing.T, delegate ExecutionGuard) ExecutionGuard {
	t.Helper()
	return sealVerifiedExecutionGuardForTest(t, delegate)
}

type allowAllExecutionGuard struct{}

func (*allowAllExecutionGuard) Check(context.Context, GuardRequest) error { return nil }

func testClaim(id uint64, action string, recovery bool) Claim {
	now := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	owner := "worker-test"
	token := "00000000-0000-4000-8000-000000000001"
	expires := now.Add(time.Minute)
	clusterID := uint64(20)
	return Claim{
		Operation: model.Operation{
			CapabilityV2Identity: model.CapabilityV2Identity{ID: id, UID: "01K4D5XS2H0000000000000000"},
			TargetType:           "Installation",
			TargetUID:            "01K4D5XS2H0000000000000001",
			ClusterID:            &clusterID,
			Action:               action,
			ScopeKey:             "cluster:20/release:loki",
			Status:               model.OperationStatusRunning,
			Attempt:              1,
			MaxAttempts:          3,
			LeaseOwner:           &owner,
			LeaseToken:           &token,
			LeaseExpiresAt:       &expires,
			RequestID:            "request-1",
			OperatorID:           42,
			OperatorName:         "operator",
		},
		Lease: LeaseIdentity{
			OperationID:    id,
			ScopeKey:       "cluster:20/release:loki",
			WorkerID:       owner,
			LeaseToken:     token,
			FencingToken:   id + 10,
			LeaseExpiresAt: expires,
		},
		Recovery: recovery,
	}
}

type fixedClock struct{ now time.Time }

func (clock fixedClock) Now() time.Time { return clock.now }

type fixedBusyDelay struct{ delay time.Duration }

func (delay fixedBusyDelay) Delay(time.Duration, time.Duration) time.Duration { return delay.delay }

type fakeDBTX struct{}

func (fakeDBTX) GormDB() *gorm.DB { return nil }

type fakeFinalization struct {
	claim Claim
	state TerminalState
}

type fakeRequeue struct {
	claim Claim
	state RequeueState
}

type fakeRelease struct {
	claim   Claim
	retryAt time.Time
	code    string
	message string
}

type fakeStore struct {
	mu sync.Mutex

	pending []Claim
	expired []Claim

	pendingRequest ClaimRequest
	expiredRequest ClaimRequest

	renewErr   error
	checkErr   error
	renewCalls int
	checkCalls int

	cancellationErr       error
	cancellationDefault   bool
	cancellationResponses []bool
	cancellationCalls     int

	finalizations []fakeFinalization
	requeues      []fakeRequeue
	releases      []fakeRelease
	isolateSeal   *isolatedKindSealReplayClaim
}

func (store *fakeStore) claimIsolatedKindSeal(_ context.Context, claim isolatedKindSealReplayClaim) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.isolateSeal != nil {
		return ErrIsolatedKindTargetNotTrusted
	}
	copy := claim
	store.isolateSeal = &copy
	return nil
}

func (store *fakeStore) verifyIsolatedKindSealClaim(_ context.Context, claim isolatedKindSealReplayClaim) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.isolateSeal == nil || store.isolateSeal.ClaimedAt.IsZero() {
		return ErrIsolatedKindTargetNotTrusted
	}
	// Production verification checks that claimed_at exists, while the immutable
	// seal fields are compared to the presented claim. Mirror that behavior here.
	claim.ClaimedAt = store.isolateSeal.ClaimedAt
	if *store.isolateSeal != claim {
		return ErrIsolatedKindTargetNotTrusted
	}
	return nil
}

func (store *fakeStore) ClaimPending(_ context.Context, request ClaimRequest) ([]Claim, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.pendingRequest = request
	claims := append([]Claim(nil), store.pending...)
	store.pending = nil
	return claims, nil
}

func (store *fakeStore) ClaimExpired(_ context.Context, request ClaimRequest) ([]Claim, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.expiredRequest = request
	claims := append([]Claim(nil), store.expired...)
	store.expired = nil
	return claims, nil
}

func (store *fakeStore) Renew(_ context.Context, _ RenewRequest) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.renewCalls++
	return store.renewErr
}

func (store *fakeStore) CheckLease(_ context.Context, _ Claim) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.checkCalls++
	return store.checkErr
}

func (store *fakeStore) CancellationRequested(_ context.Context, _ Claim) (bool, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.cancellationCalls++
	if store.cancellationErr != nil {
		return false, store.cancellationErr
	}
	if len(store.cancellationResponses) == 0 {
		return store.cancellationDefault, nil
	}
	requested := store.cancellationResponses[0]
	store.cancellationResponses = store.cancellationResponses[1:]
	return requested, nil
}

func (store *fakeStore) Finalize(ctx context.Context, claim Claim, state TerminalState, finalizer AtomicFinalizer) error {
	if finalizer != nil {
		if err := finalizer(ctx, fakeDBTX{}, claim.Operation); err != nil {
			return err
		}
	}
	store.mu.Lock()
	store.finalizations = append(store.finalizations, fakeFinalization{claim: claim, state: state})
	store.mu.Unlock()
	return nil
}

func (store *fakeStore) Requeue(_ context.Context, claim Claim, state RequeueState) error {
	store.mu.Lock()
	store.requeues = append(store.requeues, fakeRequeue{claim: claim, state: state})
	store.mu.Unlock()
	return nil
}

func (store *fakeStore) ReleaseForRecovery(_ context.Context, claim Claim, retryAt time.Time, code, message string) error {
	store.mu.Lock()
	store.releases = append(store.releases, fakeRelease{claim: claim, retryAt: retryAt, code: code, message: message})
	store.mu.Unlock()
	return nil
}

func (store *fakeStore) lastPendingRequest() ClaimRequest {
	store.mu.Lock()
	defer store.mu.Unlock()
	return store.pendingRequest
}

func (store *fakeStore) finalizationSnapshot() []fakeFinalization {
	store.mu.Lock()
	defer store.mu.Unlock()
	return append([]fakeFinalization(nil), store.finalizations...)
}

func (store *fakeStore) requeueSnapshot() []fakeRequeue {
	store.mu.Lock()
	defer store.mu.Unlock()
	return append([]fakeRequeue(nil), store.requeues...)
}

func (store *fakeStore) releaseSnapshot() []fakeRelease {
	store.mu.Lock()
	defer store.mu.Unlock()
	return append([]fakeRelease(nil), store.releases...)
}

func (store *fakeStore) renewCount() int {
	store.mu.Lock()
	defer store.mu.Unlock()
	return store.renewCalls
}

func (store *fakeStore) checkLeaseCount() int {
	store.mu.Lock()
	defer store.mu.Unlock()
	return store.checkCalls
}

func (store *fakeStore) cancellationCheckCount() int {
	store.mu.Lock()
	defer store.mu.Unlock()
	return store.cancellationCalls
}

type fakeExecutionLease struct {
	mu sync.Mutex

	checkErr error
	renewErr error

	checks   int
	renewals int
	releases int
}

func (lease *fakeExecutionLease) Check(context.Context) error {
	lease.mu.Lock()
	defer lease.mu.Unlock()
	lease.checks++
	return lease.checkErr
}

func (lease *fakeExecutionLease) Renew(context.Context, time.Duration) error {
	lease.mu.Lock()
	defer lease.mu.Unlock()
	lease.renewals++
	return lease.renewErr
}

func (lease *fakeExecutionLease) Release(context.Context) error {
	lease.mu.Lock()
	defer lease.mu.Unlock()
	lease.releases++
	return nil
}

func (lease *fakeExecutionLease) renewCount() int {
	lease.mu.Lock()
	defer lease.mu.Unlock()
	return lease.renewals
}

func (lease *fakeExecutionLease) releaseCount() int {
	lease.mu.Lock()
	defer lease.mu.Unlock()
	return lease.releases
}

type fakeLeaseManager struct {
	mu sync.Mutex

	lease          ExecutionLease
	acquireErr     error
	requests       []ExecutionLeaseRequest
	isolatedTarget *IsolatedKindTargetGate
}

func (manager *fakeLeaseManager) VerifyIsolatedKindTargetBinding(target *IsolatedKindTargetGate) error {
	if manager == nil || manager.isolatedTarget != target || target == nil {
		return ErrIsolatedKindTargetNotTrusted
	}
	return nil
}

func (manager *fakeLeaseManager) Acquire(_ context.Context, request ExecutionLeaseRequest) (ExecutionLease, error) {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	manager.requests = append(manager.requests, request)
	if manager.acquireErr != nil {
		return nil, manager.acquireErr
	}
	if manager.lease == nil {
		manager.lease = &fakeExecutionLease{}
	}
	return manager.lease, nil
}

func (manager *fakeLeaseManager) acquireCount() int {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	return len(manager.requests)
}

type fakeExecutor struct {
	executeFn func(context.Context, ExecutionGuard, model.Operation) (ExecutionResult, error)
	recoverFn func(context.Context, ExecutionGuard, model.Operation) (RecoveryDecision, error)

	finalizeSuccessErr error
	finalizeFailureErr error

	executeCount         atomic.Int32
	recoverCount         atomic.Int32
	successFinalizeCount atomic.Int32
	failureFinalizeCount atomic.Int32
	isolateTarget        *IsolatedKindTargetGate
}

func (executor *fakeExecutor) VerifyIsolatedKindTargetBinding(target *IsolatedKindTargetGate) error {
	if executor == nil || executor.isolateTarget != target || target == nil {
		return ErrIsolatedKindTargetNotTrusted
	}
	return nil
}

func bindTestRuntimeTarget(t *testing.T, registry *ExecutorRegistry, manager ExecutionLeaseManager, target *IsolatedKindTargetGate) {
	t.Helper()
	registry.mu.Lock()
	for action, registered := range registry.executors {
		executor, ok := registered.(*fakeExecutor)
		if !ok {
			registry.mu.Unlock()
			t.Fatalf("test executor %q cannot bind isolated target", action)
		}
		executor.isolateTarget = target
	}
	registry.mu.Unlock()
	leaseManager, ok := manager.(*fakeLeaseManager)
	if !ok {
		t.Fatalf("test lease manager cannot bind isolated target: %T", manager)
	}
	leaseManager.isolatedTarget = target
}

func (executor *fakeExecutor) Execute(ctx context.Context, guard ExecutionGuard, operation model.Operation) (ExecutionResult, error) {
	executor.executeCount.Add(1)
	if executor.executeFn != nil {
		return executor.executeFn(ctx, guard, operation)
	}
	return ExecutionResult{}, nil
}

func (executor *fakeExecutor) Recover(ctx context.Context, guard ExecutionGuard, operation model.Operation) (RecoveryDecision, error) {
	executor.recoverCount.Add(1)
	if executor.recoverFn != nil {
		return executor.recoverFn(ctx, guard, operation)
	}
	return RecoveryDecision{Disposition: RecoveryRequiresOperator}, nil
}

func (executor *fakeExecutor) FinalizeSuccess(context.Context, DBTX, model.Operation, ExecutionResult) error {
	executor.successFinalizeCount.Add(1)
	return executor.finalizeSuccessErr
}

func (executor *fakeExecutor) FinalizeFailure(context.Context, DBTX, model.Operation, SanitizedFailure) error {
	executor.failureFinalizeCount.Add(1)
	return executor.finalizeFailureErr
}

type stageRecorder struct {
	mu       sync.Mutex
	stages   []GuardStage
	err      error
	errorsAt map[GuardStage]error
}

func (recorder *stageRecorder) Check(_ context.Context, request GuardRequest) error {
	recorder.mu.Lock()
	recorder.stages = append(recorder.stages, request.Stage)
	err := recorder.err
	if stageErr, found := recorder.errorsAt[request.Stage]; found {
		err = stageErr
	}
	recorder.mu.Unlock()
	return err
}

func (recorder *stageRecorder) contains(stage GuardStage) bool {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	for _, recorded := range recorder.stages {
		if recorded == stage {
			return true
		}
	}
	return false
}
