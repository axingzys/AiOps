// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package lifecycle

import (
	"context"
	"errors"
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
)

type dbOnlyKubernetesRecorder struct{ calls int }

func (recorder *dbOnlyKubernetesRecorder) Review(
	context.Context,
	capability.ExecutorIdentity,
	capability.AuthorizationScope,
	capability.KubernetesAccess,
) (bool, string, error) {
	recorder.calls++
	return false, "DB-only recovery must not request Kubernetes authority", nil
}

type dbOnlyOwnershipRecorder struct{ calls int }

func (recorder *dbOnlyOwnershipRecorder) Check(_ context.Context, object RenderedObject) (ObjectCheckResult, error) {
	recorder.calls++
	return ObjectCheckResult{}, errors.New("DB-only recovery performed an ownership read for " + object.Identity())
}

type dbOnlyResourceResolverRecorder struct{ calls int }

func (recorder *dbOnlyResourceResolverRecorder) Resolve(context.Context, string, string) (ResourceMapping, error) {
	recorder.calls++
	return ResourceMapping{}, errors.New("DB-only recovery resolved a Kubernetes resource")
}

type dbOnlyBaselineRecorder struct {
	calls       int
	objectCount int
}

func (recorder *dbOnlyBaselineRecorder) Hash(_ context.Context, objects []RenderedObject) (string, error) {
	recorder.calls++
	recorder.objectCount += len(objects)
	return "db-only-empty-baseline", nil
}

func TestPreflightDBOnlyRecoveryPublishesNoKubernetesAuthorityOrChartEvidence(t *testing.T) {
	bundle := RenderedBundle{
		RendererVersion: RendererVersion,
		CRDs: []RenderedObject{
			object("apiextensions.k8s.io/v1", "CustomResourceDefinition", "", "tests.example.io", true, false),
		},
		Regular: []RenderedObject{
			object("apps/v1", "Deployment", "logging", "loki", false, false),
		},
		Hooks: []RenderedObject{},
	}
	renderer := &rendererStub{bundles: []RenderedBundle{bundle, bundle}}
	product := &productAuthorizationRecorder{}
	kubernetes := &dbOnlyKubernetesRecorder{}
	ownership := &dbOnlyOwnershipRecorder{}
	dryRun := &dryRunRecorder{}
	baseline := &dbOnlyBaselineRecorder{}
	resources := &dbOnlyResourceResolverRecorder{}
	engine := PreflightEngine{
		Renderer: renderer,
		Authorizer: capability.DualAuthorizer{
			Product: product, Kubernetes: kubernetes,
		},
		Ownership: ownership, DryRunner: dryRun, Baseline: baseline, Resources: resources,
		Signer: HMACBundleSigner{KeyVersion: "db-only-v1", Key: []byte("01234567890123456789012345678901")},
	}
	result, err := engine.Run(context.Background(), PreflightRequest{
		Action: capability.ActionInstallationResolveRecovery,
		Actor: capability.ActorIdentity{
			UID: "actor", TenantUID: "tenant",
		},
		Executor: capability.ExecutorIdentity{
			Ref: "service-account", CredentialVersion: "1",
		},
		Scope:  capability.AuthorizationScope{ClusterUID: "cluster", Namespace: "logging"},
		Render: RenderCommand{ReleaseName: "loki", Namespace: "logging"},
		DBOnly: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if renderer.calls != 2 || kubernetes.calls != 0 || ownership.calls != 0 || len(dryRun.phases) != 0 ||
		resources.calls != 0 || baseline.calls != 1 || baseline.objectCount != 0 {
		t.Fatalf("DB-only preflight crossed Kubernetes boundary: renders=%d SAR=%d ownership=%d dryRun=%#v resources=%d baseline=%d/%d",
			renderer.calls, kubernetes.calls, ownership.calls, dryRun.phases, resources.calls, baseline.calls, baseline.objectCount)
	}
	if len(result.Accesses) != 0 || len(result.Risks) != 0 || result.CRDCount != 0 || result.RegularCount != 0 ||
		result.HelmMutationPlan != nil || result.ResourceBaselineHash != "db-only-empty-baseline" ||
		result.CRDBaselineHash != result.ResourceBaselineHash || result.RegularBaselineHash != result.ResourceBaselineHash ||
		result.SecretBaselineHash != result.ResourceBaselineHash {
		t.Fatalf("DB-only preflight exposed chart/Kubernetes evidence: %#v", result)
	}
	if len(product.permissions) != 1 || product.permissions[0] != capability.PermissionRecoveryResolve {
		t.Fatalf("DB-only recovery product authorization = %#v", product.permissions)
	}
}

func TestPreflightDBOnlyRecoveryRejectsSecretInputsBeforeRender(t *testing.T) {
	for _, test := range []struct {
		name             string
		refs             []capability.CanonicalSecretRef
		materializations []SecretMaterializationSpec
	}{
		{name: "SecretRef", refs: []capability.CanonicalSecretRef{{Provider: capability.SecretProviderOpsHub}}},
		{name: "materialization", materializations: []SecretMaterializationSpec{{BindingKey: "object-storage"}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			renderer := &rendererStub{bundles: []RenderedBundle{{RendererVersion: RendererVersion}}}
			engine := PreflightEngine{
				Renderer: renderer, Ownership: allowOwnership{}, DryRunner: &dryRunRecorder{},
				Baseline: baselineStub{}, Resources: resourceResolverStub{},
				Signer: HMACBundleSigner{KeyVersion: "db-only-v1", Key: []byte("01234567890123456789012345678901")},
			}
			_, err := engine.Run(context.Background(), PreflightRequest{
				Action: capability.ActionInstallationResolveRecovery, Scope: capability.AuthorizationScope{Namespace: "logging"},
				Render: RenderCommand{ReleaseName: "loki", Namespace: "logging"}, DBOnly: true,
				SecretRefs: test.refs, SecretMaterializations: test.materializations,
			})
			if err == nil || renderer.calls != 0 {
				t.Fatalf("DB-only %s input reached render or was accepted: renders=%d error=%v", test.name, renderer.calls, err)
			}
		})
	}
}
