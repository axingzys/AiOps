// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package operation

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

func TestWorkerRealHTTPAPITimeoutCreatesRecoveryHold(t *testing.T) {
	requestStarted := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
		close(requestStarted)
		<-request.Context().Done()
	}))
	defer server.Close()

	claim := testClaim(1200, "upgrade", false)
	store := &fakeStore{pending: []Claim{claim}}
	client := &http.Client{Timeout: 25 * time.Millisecond}
	executor := &fakeExecutor{executeFn: func(ctx context.Context, guard ExecutionGuard, _ model.Operation) (ExecutionResult, error) {
		if err := guard.Check(ctx, GuardRequest{Stage: GuardStageBeforeMutation}); err != nil {
			return ExecutionResult{}, err
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodPut, server.URL+"/apis/apps/v1/namespaces/logging/deployments/loki", nil)
		if err != nil {
			return ExecutionResult{}, err
		}
		response, err := client.Do(request)
		if response != nil {
			_ = response.Body.Close()
		}
		return ExecutionResult{}, err
	}}
	registry := NewExecutorRegistry()
	if err := registry.Register("upgrade", executor); err != nil {
		t.Fatal(err)
	}
	worker := mustWorker(t, store, registry, &fakeLeaseManager{lease: &fakeExecutionLease{}}, &stageRecorder{})

	if err := worker.PendingCycle(context.Background()); err != nil {
		t.Fatalf("PendingCycle() error = %v", err)
	}
	select {
	case <-requestStarted:
	default:
		t.Fatal("executor did not issue a real HTTP request")
	}
	states := store.finalizationSnapshot()
	if len(states) != 1 || states[0].state.Status != model.OperationStatusFailed ||
		states[0].state.Phase != "RecoveryRequired" || !states[0].state.RecoveryHold ||
		states[0].state.Failure.Code != "RECOVERY_REQUIRED" {
		t.Fatalf("HTTP timeout finalization = %#v", states)
	}
}

// These tests model the exact gap between the separately verified CRD/Secret
// phases and Helm. The executor deliberately exposes the same guard stages as
// HelmOperationExecutor without making a real cluster mutation.
func TestWorkerCancellationAfterCRDAndSecretBeforeHelmCreatesRecoveryHold(t *testing.T) {
	claim := testClaim(1201, "install", false)
	store := &fakeStore{
		pending: []Claim{claim},
		// runClaim, execution-lease, before-execute, CRD phase, CRD
		// resource, Secret phase and Secret resource all observe no
		// cancellation. The Helm boundary is the first observation of it.
		cancellationResponses: []bool{false, false, false, false, false, false, false, true},
	}
	var crdCompleted atomic.Bool
	var secretCompleted atomic.Bool
	var helmStarted atomic.Bool
	executor := &fakeExecutor{executeFn: func(ctx context.Context, guard ExecutionGuard, _ model.Operation) (ExecutionResult, error) {
		for _, stage := range []GuardStage{GuardStageBeforeCRDMutation, GuardStageBeforeCRDResourceMutation} {
			if err := guard.Check(ctx, GuardRequest{Stage: stage}); err != nil {
				return ExecutionResult{}, err
			}
		}
		crdCompleted.Store(true)
		for _, stage := range []GuardStage{GuardStageBeforeSecretMutation, GuardStageBeforeSecretResourceMutation} {
			if err := guard.Check(ctx, GuardRequest{Stage: stage}); err != nil {
				return ExecutionResult{}, err
			}
		}
		secretCompleted.Store(true)
		if err := guard.Check(ctx, GuardRequest{Stage: GuardStageBeforeHelmMutation}); err != nil {
			return ExecutionResult{}, err
		}
		helmStarted.Store(true)
		return ExecutionResult{}, nil
	}}
	registry := NewExecutorRegistry()
	if err := registry.Register("install", executor); err != nil {
		t.Fatal(err)
	}
	worker := mustWorker(t, store, registry, &fakeLeaseManager{lease: &fakeExecutionLease{}}, &stageRecorder{})

	if err := worker.PendingCycle(context.Background()); err != nil {
		t.Fatalf("PendingCycle() error = %v", err)
	}
	if !crdCompleted.Load() || !secretCompleted.Load() || helmStarted.Load() {
		t.Fatalf("phase completion CRD=%t Secret=%t Helm=%t, want true/true/false",
			crdCompleted.Load(), secretCompleted.Load(), helmStarted.Load())
	}
	states := store.finalizationSnapshot()
	if len(states) != 1 || states[0].state.Status != model.OperationStatusFailed ||
		states[0].state.Phase != "RecoveryRequired" || !states[0].state.RecoveryHold ||
		states[0].state.Failure.Code != "RECOVERY_REQUIRED" ||
		states[0].state.Failure.DetailsJSONRedacted != `{"trigger":"cancelRequested"}` {
		t.Fatalf("post-phase cancellation finalization = %#v", states)
	}
}

func TestWorkerLeaseLossAfterCRDAndSecretBeforeHelmIsFencedThenRecoveryConverges(t *testing.T) {
	claim := testClaim(1202, "install", false)
	store := &phaseFaultStore{
		fakeStore:       &fakeStore{pending: []Claim{claim}},
		staleLeaseToken: claim.Lease.LeaseToken,
		// execution-lease, before-execute, CRD phase, CRD resource,
		// Secret phase and Secret resource pass. The Helm boundary loses the
		// DB claim, modelling takeover by another worker.
		loseOnLeaseCheck: 7,
	}
	var crdCompleted atomic.Bool
	var secretCompleted atomic.Bool
	var helmStarted atomic.Bool
	executor := &fakeExecutor{
		executeFn: func(ctx context.Context, guard ExecutionGuard, _ model.Operation) (ExecutionResult, error) {
			for _, stage := range []GuardStage{GuardStageBeforeCRDMutation, GuardStageBeforeCRDResourceMutation} {
				if err := guard.Check(ctx, GuardRequest{Stage: stage}); err != nil {
					return ExecutionResult{}, err
				}
			}
			crdCompleted.Store(true)
			for _, stage := range []GuardStage{GuardStageBeforeSecretMutation, GuardStageBeforeSecretResourceMutation} {
				if err := guard.Check(ctx, GuardRequest{Stage: stage}); err != nil {
					return ExecutionResult{}, err
				}
			}
			secretCompleted.Store(true)
			if err := guard.Check(ctx, GuardRequest{Stage: GuardStageBeforeHelmMutation}); err != nil {
				return ExecutionResult{}, err
			}
			helmStarted.Store(true)
			return ExecutionResult{}, nil
		},
		recoverFn: func(context.Context, ExecutionGuard, model.Operation) (RecoveryDecision, error) {
			return RecoveryDecision{
				Disposition: RecoveryRequiresOperator,
				Failure: SanitizedFailure{
					Code: "RECOVERY_PHASE_OUTCOME_UNKNOWN", Message: "A pre-Helm phase may have committed.",
					OutcomeUncertain: true,
				},
			}, nil
		},
	}
	registry := NewExecutorRegistry()
	if err := registry.Register("install", executor); err != nil {
		t.Fatal(err)
	}
	worker := mustWorker(t, store, registry, &fakeLeaseManager{lease: &fakeExecutionLease{}}, &stageRecorder{})

	if err := worker.PendingCycle(context.Background()); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("stale PendingCycle() error = %v, want ErrLeaseLost", err)
	}
	if !crdCompleted.Load() || !secretCompleted.Load() || helmStarted.Load() {
		t.Fatalf("phase completion CRD=%t Secret=%t Helm=%t, want true/true/false",
			crdCompleted.Load(), secretCompleted.Load(), helmStarted.Load())
	}
	if states := store.finalizationSnapshot(); len(states) != 0 {
		t.Fatalf("stale worker committed terminal state: %#v", states)
	}

	recovery := recoveredClaimFrom(claim, "recovery-worker", "00000000-0000-4000-8000-000000001202")
	store.mu.Lock()
	store.expired = []Claim{recovery}
	store.mu.Unlock()
	if err := worker.RecoverCycle(context.Background()); err != nil {
		t.Fatalf("RecoverCycle() error = %v", err)
	}
	states := store.finalizationSnapshot()
	if len(states) != 1 || states[0].state.Status != model.OperationStatusFailed ||
		states[0].state.Phase != "RecoveryRequired" || !states[0].state.RecoveryHold ||
		states[0].state.Failure.Code != "RECOVERY_REQUIRED" {
		t.Fatalf("recovery finalization = %#v", states)
	}
	if executor.executeCount.Load() != 1 || executor.recoverCount.Load() != 1 {
		t.Fatalf("executor calls execute=%d recover=%d, want 1/1",
			executor.executeCount.Load(), executor.recoverCount.Load())
	}
}

func TestWorkerHelmSuccessWithRolledBackFinalizeRecoversWithoutPermanentRunning(t *testing.T) {
	claim := testClaim(1203, "upgrade", false)
	store := &fakeStore{pending: []Claim{claim}}
	commitFailure := errors.New("forced terminal transaction rollback")
	executor := &fakeExecutor{
		executeFn: func(ctx context.Context, guard ExecutionGuard, _ model.Operation) (ExecutionResult, error) {
			if err := guard.Check(ctx, GuardRequest{Stage: GuardStageBeforeHelmMutation}); err != nil {
				return ExecutionResult{}, err
			}
			return ExecutionResult{SummaryJSONRedacted: `{"release":"loki","revision":2}`}, nil
		},
		recoverFn: func(context.Context, ExecutionGuard, model.Operation) (RecoveryDecision, error) {
			return RecoveryDecision{
				Disposition: RecoverySucceeded,
				Result:      ExecutionResult{SummaryJSONRedacted: `{"release":"loki","revision":2}`},
			}, nil
		},
		finalizeSuccessErr: commitFailure,
	}
	registry := NewExecutorRegistry()
	if err := registry.Register("upgrade", executor); err != nil {
		t.Fatal(err)
	}
	worker := mustWorker(t, store, registry, &fakeLeaseManager{lease: &fakeExecutionLease{}}, &stageRecorder{})

	if err := worker.PendingCycle(context.Background()); !errors.Is(err, commitFailure) {
		t.Fatalf("PendingCycle() error = %v, want terminal transaction rollback", err)
	}
	if states := store.finalizationSnapshot(); len(states) != 0 {
		t.Fatalf("failed terminal transaction leaked finalization: %#v", states)
	}

	// The durable row remains Running until its lease expires. A later worker
	// observes Helm's committed revision and atomically converges it to success.
	executor.finalizeSuccessErr = nil
	recovery := recoveredClaimFrom(claim, "recovery-worker", "00000000-0000-4000-8000-000000001203")
	store.mu.Lock()
	store.expired = []Claim{recovery}
	store.mu.Unlock()
	if err := worker.RecoverCycle(context.Background()); err != nil {
		t.Fatalf("RecoverCycle() error = %v", err)
	}
	states := store.finalizationSnapshot()
	if len(states) != 1 || states[0].state.Status != model.OperationStatusSucceeded ||
		states[0].state.Phase != "Recovered" || states[0].state.RecoveryHold {
		t.Fatalf("recovered terminal state = %#v", states)
	}
	if executor.executeCount.Load() != 1 || executor.recoverCount.Load() != 1 ||
		executor.successFinalizeCount.Load() != 2 {
		t.Fatalf("executor calls execute=%d recover=%d finalizeSuccess=%d, want 1/1/2",
			executor.executeCount.Load(), executor.recoverCount.Load(), executor.successFinalizeCount.Load())
	}
}

// phaseFaultStore behaves like fakeStore except the original fencing identity
// becomes stale at an exact lease check. It also rejects that stale worker's
// terminal transaction, as the MySQL store does with its full lease CAS.
type phaseFaultStore struct {
	*fakeStore

	faultMu          sync.Mutex
	staleLeaseToken  string
	loseOnLeaseCheck int
	staleChecks      int
}

func (store *phaseFaultStore) CheckLease(_ context.Context, claim Claim) error {
	store.faultMu.Lock()
	defer store.faultMu.Unlock()
	if claim.Lease.LeaseToken != store.staleLeaseToken {
		return nil
	}
	store.staleChecks++
	if store.staleChecks >= store.loseOnLeaseCheck {
		return ErrLeaseLost
	}
	return nil
}

func (store *phaseFaultStore) Finalize(
	ctx context.Context,
	claim Claim,
	state TerminalState,
	finalizer AtomicFinalizer,
) error {
	store.faultMu.Lock()
	stale := claim.Lease.LeaseToken == store.staleLeaseToken
	store.faultMu.Unlock()
	if stale {
		return ErrLeaseLost
	}
	return store.fakeStore.Finalize(ctx, claim, state, finalizer)
}

func recoveredClaimFrom(original Claim, workerID, leaseToken string) Claim {
	recovered := original
	recovered.Recovery = true
	recovered.Operation.ExecutionPhase = "Recovering"
	recovered.Operation.LeaseOwner = &workerID
	recovered.Operation.LeaseToken = &leaseToken
	recovered.Lease.WorkerID = workerID
	recovered.Lease.LeaseToken = leaseToken
	recovered.Lease.FencingToken++
	return recovered
}
