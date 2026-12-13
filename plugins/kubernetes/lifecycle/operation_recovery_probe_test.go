// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package lifecycle

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/operation"
	"helm.sh/helm/v3/pkg/release"
)

func TestConservativeRecoveryProbeMapsOnlyExplicitEvidence(t *testing.T) {
	durable := model.Operation{CapabilityV2Identity: model.CapabilityV2Identity{ID: 7, UID: "01K4D7S3NS2AW9E5D0Y4H3V1Q8"}}
	request := HelmMutationRequest{OperationUID: durable.UID, ReleaseName: "sample"}
	guard := operation.GuardFunc(func(context.Context, operation.GuardRequest) error { return nil })
	tests := []struct {
		name        string
		observation HelmRecoveryObservation
		want        operation.RecoveryDisposition
		wantHold    bool
	}{
		{name: "succeeded", observation: HelmRecoveryObservation{State: HelmRecoverySucceeded, Result: HelmMutationResult{ReleaseName: "sample", Revision: 4, Status: "deployed"}}, want: operation.RecoverySucceeded},
		{name: "not started", observation: HelmRecoveryObservation{State: HelmRecoveryNotStarted}, want: operation.RecoveryRetry},
		{name: "confirmed failure", observation: HelmRecoveryObservation{State: HelmRecoveryConfirmedFailed}, want: operation.RecoveryFailed},
		{name: "pending", observation: HelmRecoveryObservation{State: HelmRecoveryPending, RetryAfter: time.Hour}, want: operation.RecoveryWait},
		{name: "unknown", observation: HelmRecoveryObservation{State: HelmRecoveryUnknown}, want: operation.RecoveryRequiresOperator, wantHold: true},
		{name: "unsupported", observation: HelmRecoveryObservation{State: "surprise"}, want: operation.RecoveryRequiresOperator, wantHold: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			probe := ConservativeHelmOperationRecoveryProbe{Observer: recoveryObserverFunc(func(context.Context, operation.ExecutionGuard, model.Operation, HelmMutationRequest) (HelmRecoveryObservation, error) {
				return test.observation, nil
			})}
			decision, err := probe.RecoverHelmMutation(context.Background(), guard, durable, request)
			if err != nil || decision.Disposition != test.want {
				t.Fatalf("decision=%#v err=%v", decision, err)
			}
			if test.wantHold && !decision.Failure.OutcomeUncertain {
				t.Fatalf("decision does not require a hold: %#v", decision)
			}
			if test.observation.State == HelmRecoveryPending && decision.RetryAfter != operation.DefaultBusyDelayMax {
				t.Fatalf("pending retry delay = %s", decision.RetryAfter)
			}
			if test.observation.State == HelmRecoverySucceeded {
				value, ok := decision.Result.Value.(HelmOperationExecutionValue)
				if !ok || value.Request.OperationUID != durable.UID || value.Result.Revision != 4 {
					t.Fatalf("success execution value = %#v", decision.Result.Value)
				}
			}
		})
	}
}

func TestConservativeRecoveryProbeTreatsObservationErrorAsUncertain(t *testing.T) {
	durable := model.Operation{CapabilityV2Identity: model.CapabilityV2Identity{ID: 7, UID: "01K4D7S3NS2AW9E5D0Y4H3V1Q8"}}
	probe := ConservativeHelmOperationRecoveryProbe{Observer: recoveryObserverFunc(func(context.Context, operation.ExecutionGuard, model.Operation, HelmMutationRequest) (HelmRecoveryObservation, error) {
		return HelmRecoveryObservation{}, errors.New("timeout Authorization: Bearer should-not-leak")
	})}
	decision, err := probe.RecoverHelmMutation(context.Background(), operation.GuardFunc(func(context.Context, operation.GuardRequest) error { return nil }), durable, HelmMutationRequest{OperationUID: durable.UID})
	if err != nil || decision.Disposition != operation.RecoveryRequiresOperator || decision.Failure.Code != "RECOVERY_OBSERVATION_FAILED" {
		t.Fatalf("decision=%#v err=%v", decision, err)
	}
	if decision.Failure.Cause != nil {
		t.Fatal("observer error was retained in persistent failure")
	}
}

func TestConservativeRecoveryProbeSanitizesConfirmedFailure(t *testing.T) {
	durable := model.Operation{CapabilityV2Identity: model.CapabilityV2Identity{ID: 7, UID: "01K4D7S3NS2AW9E5D0Y4H3V1Q8"}}
	probe := ConservativeHelmOperationRecoveryProbe{Observer: recoveryObserverFunc(func(context.Context, operation.ExecutionGuard, model.Operation, HelmMutationRequest) (HelmRecoveryObservation, error) {
		return HelmRecoveryObservation{State: HelmRecoveryConfirmedFailed, Code: "bad code", Message: "Authorization Bearer secret"}, nil
	})}
	decision, err := probe.RecoverHelmMutation(context.Background(), operation.GuardFunc(func(context.Context, operation.GuardRequest) error { return nil }), durable, HelmMutationRequest{OperationUID: durable.UID})
	if err != nil {
		t.Fatal(err)
	}
	if decision.Failure.Code != "RECOVERY_CONFIRMED_FAILURE" || decision.Failure.Message != "Recovery confirmed that the mutation failed." {
		t.Fatalf("unsafe failure was not sanitized: %#v", decision.Failure)
	}
}

func TestSDKHelmRecoveryObserverRequiresApprovedStoredManifest(t *testing.T) {
	request := validLifecycleRequest(t)
	configuration := secretConfiguration()
	stored := &release.Release{
		Name: request.ReleaseName, Namespace: request.Namespace, Version: 3,
		Info: &release.Info{Status: release.StatusDeployed}, Manifest: bundleManifest(request.ApprovedBundle),
	}
	if err := configuration.Releases.Create(stored); err != nil {
		t.Fatal(err)
	}
	observer := SDKHelmMutationOutcomeObserver{Factory: staticHelmFactory{
		configuration: configuration,
		evidence: HelmConfigurationEvidence{
			MutationsGuarded: true, ClusterUID: request.ClusterUID,
			ExecutorCredentialVersion: request.ExecutorCredentialVersion,
		},
	}}
	observation, err := observer.ObserveHelmMutation(context.Background(), nil, model.Operation{}, request)
	if err != nil || observation.State != HelmRecoverySucceeded || observation.Result.Revision != 3 {
		t.Fatalf("observation=%#v err=%v", observation, err)
	}

	stored.Manifest = "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: tampered\n"
	if err := configuration.Releases.Update(stored); err != nil {
		t.Fatal(err)
	}
	observation, err = observer.ObserveHelmMutation(context.Background(), nil, model.Operation{}, request)
	if err != nil || observation.State != HelmRecoveryUnknown {
		t.Fatalf("tampered observation=%#v err=%v", observation, err)
	}
}

func TestSDKHelmRecoveryObserverOnlyTreatsMissingInstallAsNotStarted(t *testing.T) {
	request := validLifecycleRequest(t)
	observer := SDKHelmMutationOutcomeObserver{Factory: staticHelmFactory{
		configuration: secretConfiguration(), evidence: HelmConfigurationEvidence{
			MutationsGuarded: true, ClusterUID: request.ClusterUID,
			ExecutorCredentialVersion: request.ExecutorCredentialVersion,
		},
	}}
	observation, err := observer.ObserveHelmMutation(context.Background(), nil, model.Operation{}, request)
	if err != nil || observation.State != HelmRecoveryNotStarted {
		t.Fatalf("install observation=%#v err=%v", observation, err)
	}
	request.Command = HelmUpgrade
	observation, err = observer.ObserveHelmMutation(context.Background(), nil, model.Operation{}, request)
	if err != nil || observation.State != HelmRecoveryUnknown {
		t.Fatalf("upgrade observation=%#v err=%v", observation, err)
	}
}

func bundleManifest(bundle RenderedBundle) string {
	var output bytes.Buffer
	for _, object := range bundle.Regular {
		output.WriteString("---\n")
		output.Write(object.Canonical)
		output.WriteByte('\n')
	}
	return output.String()
}

type recoveryObserverFunc func(context.Context, operation.ExecutionGuard, model.Operation, HelmMutationRequest) (HelmRecoveryObservation, error)

func (observe recoveryObserverFunc) ObserveHelmMutation(ctx context.Context, guard operation.ExecutionGuard, durable model.Operation, request HelmMutationRequest) (HelmRecoveryObservation, error) {
	return observe(ctx, guard, durable, request)
}
