// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package lifecycle

import (
	"context"
	"errors"
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/operation"
	"gorm.io/gorm"
)

func TestHelmOperationExecutorBindsPerClaimGuardAndFinalizerValue(t *testing.T) {
	durable := model.Operation{CapabilityV2Identity: model.CapabilityV2Identity{ID: 7, UID: "01ARZ3NDEKTSV4RRFFQ69G5FAV"}}
	request := validLifecycleRequest(t)
	request.OperationUID = durable.UID
	guard := &operationExecutorGuard{}
	finalizer := &operationExecutorFinalizer{}
	executor := &HelmOperationExecutor{
		Lifecycle: operationExecutorLifecycle(request),
		Loader:    helmOperationLoaderFunc(func(context.Context, model.Operation) (HelmMutationRequest, error) { return request, nil }),
		Recovery: helmRecoveryProbeFunc(func(context.Context, operation.ExecutionGuard, model.Operation, HelmMutationRequest) (operation.RecoveryDecision, error) {
			return operation.RecoveryDecision{Disposition: operation.RecoveryWait}, nil
		}),
		Finalizer: finalizer,
	}
	result, err := executor.Execute(context.Background(), guard, durable)
	if err != nil {
		t.Fatal(err)
	}
	if guard.calls != 2 {
		t.Fatalf("mutation guard calls = %d, want configuration and Helm boundaries", guard.calls)
	}
	if err := executor.FinalizeSuccess(context.Background(), operationDBTXStub{}, durable, result); err != nil {
		t.Fatal(err)
	}
	if !finalizer.success || finalizer.result.Revision != 1 {
		t.Fatalf("finalizer result = %#v success=%v", finalizer.result, finalizer.success)
	}
}

func TestHelmOperationExecutorRejectsBundleIdentityBeforeMutation(t *testing.T) {
	durable := model.Operation{CapabilityV2Identity: model.CapabilityV2Identity{ID: 7, UID: "01ARZ3NDEKTSV4RRFFQ69G5FAV"}}
	request := validLifecycleRequest(t)
	request.OperationUID = "01ARZ3NDEKTSV4RRFFQ69G5FAW"
	guard := &operationExecutorGuard{}
	executor := &HelmOperationExecutor{
		Lifecycle: operationExecutorLifecycle(request),
		Loader:    helmOperationLoaderFunc(func(context.Context, model.Operation) (HelmMutationRequest, error) { return request, nil }),
		Recovery: helmRecoveryProbeFunc(func(context.Context, operation.ExecutionGuard, model.Operation, HelmMutationRequest) (operation.RecoveryDecision, error) {
			return operation.RecoveryDecision{}, nil
		}),
		Finalizer: &operationExecutorFinalizer{},
	}
	_, err := executor.Execute(context.Background(), guard, durable)
	var classified *operation.ExecutionError
	if !errors.As(err, &classified) || classified.Failure.Code != "OPERATION_BUNDLE_MISMATCH" {
		t.Fatalf("Execute() error = %v", err)
	}
	if guard.calls != 0 {
		t.Fatal("mismatched bundle reached mutation guard")
	}
}

type helmOperationLoaderFunc func(context.Context, model.Operation) (HelmMutationRequest, error)

func (loader helmOperationLoaderFunc) LoadHelmMutation(ctx context.Context, durable model.Operation) (HelmMutationRequest, error) {
	return loader(ctx, durable)
}

type helmRecoveryProbeFunc func(context.Context, operation.ExecutionGuard, model.Operation, HelmMutationRequest) (operation.RecoveryDecision, error)

func (probe helmRecoveryProbeFunc) RecoverHelmMutation(ctx context.Context, guard operation.ExecutionGuard, durable model.Operation, request HelmMutationRequest) (operation.RecoveryDecision, error) {
	return probe(ctx, guard, durable, request)
}

type operationExecutorGuard struct{ calls int }

func (guard *operationExecutorGuard) Check(_ context.Context, request operation.GuardRequest) error {
	if request.Stage != operation.GuardStageBeforeMutation && request.Stage != operation.GuardStageBeforeCRDMutation &&
		request.Stage != operation.GuardStageBeforeSecretMutation && request.Stage != operation.GuardStageBeforeHelmMutation {
		return errors.New("unexpected guard stage")
	}
	guard.calls++
	return nil
}

type operationExecutorFinalizer struct {
	success bool
	result  HelmMutationResult
}

func (finalizer *operationExecutorFinalizer) FinalizeHelmSuccess(_ context.Context, _ operation.DBTX, _ model.Operation, _ HelmMutationRequest, result HelmMutationResult) error {
	finalizer.success = true
	finalizer.result = result
	return nil
}

func (finalizer *operationExecutorFinalizer) FinalizeHelmFailure(context.Context, operation.DBTX, model.Operation, operation.SanitizedFailure) error {
	return nil
}

type operationDBTXStub struct{}

func (operationDBTXStub) GormDB() *gorm.DB { return nil }

func operationExecutorLifecycle(request HelmMutationRequest) HelmLifecycle {
	return HelmLifecycle{
		Factory: staticHelmFactory{configuration: secretConfiguration(), evidence: HelmConfigurationEvidence{
			MutationsGuarded: true, ClusterUID: request.ClusterUID, ExecutorCredentialVersion: request.ExecutorCredentialVersion,
		}},
		Runtime: &recordingHelmRuntime{},
	}
}
