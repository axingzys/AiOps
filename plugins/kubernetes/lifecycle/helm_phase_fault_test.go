// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package lifecycle

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/action"
)

func TestHelmLifecycleStopsBetweenCompletedCRDSecretPhasesAndHelm(t *testing.T) {
	request := validLifecycleRequest(t)
	request.ApprovedBundle.CRDs = []RenderedObject{{
		APIVersion: "apiextensions.k8s.io/v1", Kind: "CustomResourceDefinition", Name: "widgets.fault-test.invalid", CRD: true,
		Object: map[string]interface{}{
			"apiVersion": "apiextensions.k8s.io/v1", "kind": "CustomResourceDefinition",
			"metadata": map[string]interface{}{
				"name": "widgets.fault-test.invalid",
				"annotations": map[string]interface{}{
					AnnotationInstallationUID: request.InstallationUID, AnnotationOwnershipEpoch: "7", AnnotationResourcePolicy: ResourcePolicyKeep,
				},
			},
		},
	}}
	request.ApprovedBundle.CRDs[0].Canonical, _ = json.Marshal(request.ApprovedBundle.CRDs[0].Object)
	secretTarget := RenderedObject{
		Source: "server-private/secret-materialization/object-storage", APIVersion: "v1", Kind: "Secret",
		Namespace: request.Namespace, Name: "opshub-object-storage",
		Object: map[string]interface{}{
			"apiVersion": "v1", "kind": "Secret", "metadata": map[string]interface{}{
				"name": "opshub-object-storage", "namespace": request.Namespace,
				"annotations": map[string]interface{}{
					AnnotationInstallationUID: request.InstallationUID, AnnotationOwnershipEpoch: "7", AnnotationResourcePolicy: ResourcePolicyKeep,
				},
			},
		},
	}
	secretTarget.Canonical, _ = json.Marshal(secretTarget.Object)
	request.SecretMaterializationSpecs = []SecretMaterializationSpec{{BindingKey: "object-storage", Target: secretTarget}}
	request.SecretMaterializationApproval = &SecretMaterializationApproval{}
	displayBundle, err := CombinedDisplayBundle(request.ApprovedBundle, request.SecretMaterializationSpecs)
	if err != nil {
		t.Fatal(err)
	}
	plan := testInstallHelmMutationPlan(t, displayBundle, request.Namespace, request.ReleaseName)
	request.HelmMutationPlan = &plan

	crds := &recordingCRDPhaseCompletion{}
	secrets := &recordingSecretPhaseCompletion{}
	runtime := &recordingHelmRuntime{}
	guard := &recordingExecutionGuard{failAt: PhaseBeforeHelmMutation}
	lifecycle := HelmLifecycle{
		Factory: staticHelmFactory{configuration: secretConfiguration(), evidence: HelmConfigurationEvidence{
			MutationsGuarded: true, ClusterUID: request.ClusterUID,
			ExecutorCredentialVersion: request.ExecutorCredentialVersion,
		}},
		Runtime: runtime,
		Guard:   guard,
		CRDs:    crds,
		Secrets: secrets,
	}

	_, err = lifecycle.Execute(context.Background(), request)
	if err == nil || !strings.Contains(err.Error(), "execution guard rejected helm mutation") {
		t.Fatalf("Execute() error = %v, want Helm-boundary rejection", err)
	}
	if crds.calls != 1 || secrets.calls != 1 || runtime.calls != 0 {
		t.Fatalf("phase calls CRD=%d Secret=%d Helm=%d, want 1/1/0",
			crds.calls, secrets.calls, runtime.calls)
	}
	wantPhases := []ExecutionPhase{
		PhaseBeforeConfiguration,
		PhaseBeforeCRDMutation,
		PhaseBeforeSecretMaterialization,
		PhaseBeforeHelmMutation,
	}
	if len(guard.phases) != len(wantPhases) {
		t.Fatalf("guard phases = %#v, want %#v", guard.phases, wantPhases)
	}
	for index := range wantPhases {
		if guard.phases[index] != wantPhases[index] {
			t.Fatalf("guard phases = %#v, want %#v", guard.phases, wantPhases)
		}
	}
}

type recordingCRDPhaseCompletion struct{ calls int }

func (phase *recordingCRDPhaseCompletion) Apply(
	context.Context,
	*action.Configuration,
	[]RenderedObject,
) error {
	phase.calls++
	return nil
}

type recordingSecretPhaseCompletion struct{ calls int }

func (phase *recordingSecretPhaseCompletion) Apply(context.Context) error {
	phase.calls++
	return nil
}
