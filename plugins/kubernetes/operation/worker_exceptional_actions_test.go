// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package operation

import (
	"context"
	"errors"
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

func TestWorkerBlockedMigrationBeforeExecuteCreatesRecoveryHold(t *testing.T) {
	claim := testClaim(81, string(capability.ActionInstallationMigrate), false)
	store := &fakeStore{pending: []Claim{claim}}
	executor := &fakeExecutor{}
	registry := NewExecutorRegistry()
	if err := registry.Register(string(capability.ActionInstallationMigrate), executor); err != nil {
		t.Fatal(err)
	}
	guard := &stageRecorder{errorsAt: map[GuardStage]error{
		GuardStageBeforeExecute: errors.New("artifact digest or package version was blocked after submission"),
	}}
	worker := mustWorker(t, store, registry, &fakeLeaseManager{lease: &fakeExecutionLease{}}, guard)

	if err := worker.PendingCycle(context.Background()); err != nil {
		t.Fatalf("PendingCycle() error = %v", err)
	}
	if executor.executeCount.Load() != 0 {
		t.Fatal("blocked migration reached the external executor")
	}
	if executor.failureFinalizeCount.Load() != 1 {
		t.Fatalf("migration failure finalizer calls = %d, want 1", executor.failureFinalizeCount.Load())
	}
	finalizations := store.finalizationSnapshot()
	if len(finalizations) != 1 {
		t.Fatalf("migration finalizations = %d, want 1", len(finalizations))
	}
	state := finalizations[0].state
	if state.Status != model.OperationStatusFailed || state.Phase != "RecoveryRequired" ||
		state.Failure.Code != "RECOVERY_REQUIRED" || !state.RecoveryHold || !state.Failure.OutcomeUncertain {
		t.Fatalf("blocked migration terminal state = %#v", state)
	}
}

func TestWorkerCancelledRecoveryReservationCreatesRecoveryHold(t *testing.T) {
	claim := testClaim(82, string(capability.ActionInstallationResolveRecovery), false)
	cancelledAt := claim.Operation.CreatedAt
	claim.Operation.CancelRequestedAt = &cancelledAt
	store := &fakeStore{pending: []Claim{claim}}
	executor := &fakeExecutor{}
	registry := NewExecutorRegistry()
	if err := registry.Register(string(capability.ActionInstallationResolveRecovery), executor); err != nil {
		t.Fatal(err)
	}
	worker := mustWorker(t, store, registry, &fakeLeaseManager{lease: &fakeExecutionLease{}}, &stageRecorder{})

	if err := worker.PendingCycle(context.Background()); err != nil {
		t.Fatalf("PendingCycle() error = %v", err)
	}
	if executor.executeCount.Load() != 0 || executor.failureFinalizeCount.Load() != 1 {
		t.Fatalf("cancelled recovery calls execute=%d finalizeFailure=%d", executor.executeCount.Load(), executor.failureFinalizeCount.Load())
	}
	state := store.finalizationSnapshot()[0].state
	if state.Status != model.OperationStatusFailed || state.Failure.Code != "RECOVERY_REQUIRED" || !state.RecoveryHold {
		t.Fatalf("cancelled recovery terminal state = %#v", state)
	}
}
