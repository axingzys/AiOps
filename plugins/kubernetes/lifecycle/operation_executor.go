// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package lifecycle

import (
	"context"
	"errors"
	"fmt"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/operation"
)

// HelmOperationRequestLoader reconstructs a Helm request exclusively from the
// durable operation, preflight/revision records and content-addressed artifact
// store. It must never fetch a mutable repository tag at execution time.
type HelmOperationRequestLoader interface {
	LoadHelmMutation(context.Context, model.Operation) (HelmMutationRequest, error)
}

// HelmOperationRecoveryProbe observes the release after an interrupted worker.
// It returns a conservative durable-worker recovery disposition; uncertainty
// must become RecoveryRequiresOperator.
type HelmOperationRecoveryProbe interface {
	RecoverHelmMutation(context.Context, operation.ExecutionGuard, model.Operation, HelmMutationRequest) (operation.RecoveryDecision, error)
}

// HelmOperationFinalizer updates Installation/Revision state using the same DB
// transaction that closes the Operation and writes its final Event/outbox.
type HelmOperationFinalizer interface {
	FinalizeHelmSuccess(context.Context, operation.DBTX, model.Operation, HelmMutationRequest, HelmMutationResult) error
	FinalizeHelmFailure(context.Context, operation.DBTX, model.Operation, operation.SanitizedFailure) error
}

type HelmOperationExecutionValue struct {
	Request HelmMutationRequest
	Result  HelmMutationResult
}

// HelmOperationExecutor adapts the generic persistent worker to the verified
// Helm lifecycle. A per-claim lifecycle copy carries the worker's double-lease
// guard, which prevents guard state from leaking across concurrent operations.
type HelmOperationExecutor struct {
	Lifecycle          HelmLifecycle
	Loader             HelmOperationRequestLoader
	Recovery           HelmOperationRecoveryProbe
	Finalizer          HelmOperationFinalizer
	CRDPhase           *IsolatedKindCRDPhase
	SecretMaterializer *IsolatedKindSecretMaterializer
}

func (executor *HelmOperationExecutor) VerifyIsolatedKindTargetBinding(target *operation.IsolatedKindTargetGate) error {
	if executor == nil {
		return operation.ErrIsolatedKindTargetNotTrusted
	}
	bound, ok := executor.Lifecycle.Factory.(interface {
		VerifyIsolatedKindTargetBinding(*operation.IsolatedKindTargetGate) error
	})
	if !ok {
		return operation.ErrIsolatedKindTargetNotTrusted
	}
	if err := bound.VerifyIsolatedKindTargetBinding(target); err != nil {
		return err
	}
	if executor.CRDPhase != nil {
		if err := executor.CRDPhase.VerifyIsolatedKindTargetBinding(target); err != nil {
			return err
		}
	}
	if executor.SecretMaterializer != nil {
		return executor.SecretMaterializer.VerifyIsolatedKindTargetBinding(target)
	}
	return nil
}

func (executor *HelmOperationExecutor) Validate() error {
	if executor == nil || executor.Loader == nil || executor.Recovery == nil || executor.Finalizer == nil {
		return errors.New("helm operation executor dependencies are incomplete")
	}
	if executor.Lifecycle.Factory == nil || executor.Lifecycle.Runtime == nil {
		return errors.New("helm operation executor lifecycle is incomplete")
	}
	return nil
}

func (executor *HelmOperationExecutor) Execute(
	ctx context.Context,
	guard operation.ExecutionGuard,
	durable model.Operation,
) (operation.ExecutionResult, error) {
	if err := executor.Validate(); err != nil {
		return operation.ExecutionResult{}, err
	}
	if guard == nil {
		return operation.ExecutionResult{}, errors.New("helm operation executor guard is required")
	}
	request, err := executor.Loader.LoadHelmMutation(ctx, durable)
	if err != nil {
		return operation.ExecutionResult{}, classifiedHelmExecutionError("OPERATION_BUNDLE_INVALID", "The immutable operation bundle could not be loaded.", false, err)
	}
	if request.OperationUID != durable.UID {
		return operation.ExecutionResult{}, classifiedHelmExecutionError("OPERATION_BUNDLE_MISMATCH", "The operation bundle identity does not match the durable operation.", false, nil)
	}
	lifecycle := executor.Lifecycle
	lifecycle.Guard = operationLifecycleGuard{guard: guard}
	if len(request.SecretMaterializationSpecs) != 0 {
		if executor.SecretMaterializer == nil || request.SecretMaterializationApproval == nil {
			return operation.ExecutionResult{}, classifiedHelmExecutionError(
				"SECRET_MATERIALIZATION_APPROVAL_MISSING", "The verified Secret materialization approval is unavailable.", false, nil,
			)
		}
		lifecycle.Secrets = ApprovedSecretMutator{
			Phase: executor.SecretMaterializer, Guard: lifecycle.Guard,
			Check: executionCheckForHelmMutation(request, PhaseBeforeSecretResourceMutation),
			Scope: capability.SecretScope{
				TenantUID: request.ActorTenantUID, ClusterUID: request.ClusterUID, Namespace: request.Namespace,
			},
			Executor: capability.ExecutorIdentity{
				Ref: request.ExecutorCredentialIdentity, CredentialVersion: request.ExecutorCredentialVersion,
			},
			Specs: request.SecretMaterializationSpecs, Approval: *request.SecretMaterializationApproval,
		}
	} else if request.SecretMaterializationApproval != nil {
		return operation.ExecutionResult{}, classifiedHelmExecutionError(
			"SECRET_MATERIALIZATION_APPROVAL_UNEXPECTED", "The Secret approval does not match the immutable binding set.", false, nil,
		)
	}
	if len(request.ApprovedBundle.CRDs) != 0 {
		if executor.CRDPhase == nil || request.CRDPhaseApproval == nil {
			return operation.ExecutionResult{}, classifiedHelmExecutionError(
				"CRD_PHASE_APPROVAL_MISSING", "The verified CRD phase approval is unavailable.", false, nil,
			)
		}
		lifecycle.CRDs = ApprovedCRDMutator{
			Phase: executor.CRDPhase, Guard: lifecycle.Guard,
			Check: executionCheckForHelmMutation(request, PhaseBeforeCRDResourceMutation), Approval: *request.CRDPhaseApproval,
		}
	} else if request.CRDPhaseApproval != nil {
		return operation.ExecutionResult{}, classifiedHelmExecutionError(
			"CRD_PHASE_APPROVAL_UNEXPECTED", "The CRD phase approval does not match the immutable bundle.", false, nil,
		)
	}
	result, err := lifecycle.Execute(ctx, request)
	if err != nil {
		// Helm/action errors are outcome-uncertain unless the concrete adapter
		// classified them before invoking the mutation.
		return operation.ExecutionResult{}, err
	}
	summary := fmt.Sprintf(`{"releaseName":%q,"revision":%d,"status":%q,"fallback":%t}`,
		result.ReleaseName, result.Revision, result.Status, result.Fallback)
	return operation.ExecutionResult{
		SummaryJSONRedacted: summary,
		Value:               HelmOperationExecutionValue{Request: request, Result: result},
	}, nil
}

func executionCheckForHelmMutation(request HelmMutationRequest, phase ExecutionPhase) ExecutionCheck {
	return ExecutionCheck{
		Phase: phase, Command: request.Command, ClusterUID: request.ClusterUID,
		InstallationUID: request.InstallationUID, OperationUID: request.OperationUID,
		ExecutorCredentialVersion: request.ExecutorCredentialVersion,
		OwnershipEpoch:            request.OwnershipEpoch, ApprovedManifestDigest: request.ApprovedBundle.Digest(),
	}
}

func (executor *HelmOperationExecutor) Recover(
	ctx context.Context,
	guard operation.ExecutionGuard,
	durable model.Operation,
) (operation.RecoveryDecision, error) {
	if err := executor.Validate(); err != nil {
		return operation.RecoveryDecision{}, err
	}
	if guard == nil {
		return operation.RecoveryDecision{}, errors.New("helm operation recovery guard is required")
	}
	request, err := executor.Loader.LoadHelmMutation(ctx, durable)
	if err != nil || request.OperationUID != durable.UID {
		return operation.RecoveryDecision{
			Disposition: operation.RecoveryRequiresOperator,
			Failure: operation.SanitizedFailure{
				Code: "RECOVERY_REQUIRED", Message: "The immutable operation bundle could not be verified during recovery.",
				OutcomeUncertain: true, Cause: err,
			},
		}, nil
	}
	return executor.Recovery.RecoverHelmMutation(ctx, guard, durable, request)
}

func (executor *HelmOperationExecutor) FinalizeSuccess(
	ctx context.Context,
	tx operation.DBTX,
	durable model.Operation,
	result operation.ExecutionResult,
) error {
	if err := executor.Validate(); err != nil {
		return err
	}
	value, ok := result.Value.(HelmOperationExecutionValue)
	if !ok || value.Request.OperationUID != durable.UID {
		return errors.New("helm operation success result is incomplete")
	}
	return executor.Finalizer.FinalizeHelmSuccess(ctx, tx, durable, value.Request, value.Result)
}

func (executor *HelmOperationExecutor) FinalizeFailure(
	ctx context.Context,
	tx operation.DBTX,
	durable model.Operation,
	failure operation.SanitizedFailure,
) error {
	if err := executor.Validate(); err != nil {
		return err
	}
	return executor.Finalizer.FinalizeHelmFailure(ctx, tx, durable, failure)
}

type operationLifecycleGuard struct{ guard operation.ExecutionGuard }

func (adapter operationLifecycleGuard) Check(ctx context.Context, check ExecutionCheck) error {
	if adapter.guard == nil {
		return errors.New("persistent operation guard is unavailable")
	}
	stage := operation.GuardStageBeforeMutation
	switch check.Phase {
	case PhaseBeforeCRDMutation:
		stage = operation.GuardStageBeforeCRDMutation
	case PhaseBeforeCRDResourceMutation:
		stage = operation.GuardStageBeforeCRDResourceMutation
	case PhaseBeforeSecretMaterialization:
		stage = operation.GuardStageBeforeSecretMutation
	case PhaseBeforeSecretResourceMutation:
		stage = operation.GuardStageBeforeSecretResourceMutation
	case PhaseBeforeHelmMutation:
		stage = operation.GuardStageBeforeHelmMutation
	case PhaseBeforeHelmTransportMutation:
		stage = operation.GuardStageBeforeHelmTransportMutation
	}
	return adapter.guard.Check(ctx, operation.GuardRequest{Stage: stage})
}

func classifiedHelmExecutionError(code, message string, retryable bool, cause error) error {
	return &operation.ExecutionError{Failure: operation.SanitizedFailure{
		Code: code, Message: message, DetailsJSONRedacted: `{}`, Retryable: retryable,
		OutcomeUncertain: false, Cause: cause,
	}}
}
