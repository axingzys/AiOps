package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
)

func testContext() context.Context { return context.Background() }

type rendererStub struct {
	bundles []RenderedBundle
	calls   int
}

func (stub *rendererStub) Render(context.Context, RenderCommand) (RenderedBundle, error) {
	index := stub.calls
	stub.calls++
	if index >= len(stub.bundles) {
		index = len(stub.bundles) - 1
	}
	return stub.bundles[index], nil
}

type productAuthorizationRecorder struct {
	permissions []capability.ProductPermission
}

func (recorder *productAuthorizationRecorder) Authorize(_ context.Context, _ capability.ActorIdentity, permission capability.ProductPermission, _ capability.AuthorizationScope) error {
	recorder.permissions = append(recorder.permissions, permission)
	return nil
}

type allowKubernetes struct{}

func (allowKubernetes) Review(context.Context, capability.ExecutorIdentity, capability.AuthorizationScope, capability.KubernetesAccess) (bool, string, error) {
	return true, "", nil
}

type denyKubernetesVerb struct{ verb string }

func (denier denyKubernetesVerb) Review(_ context.Context, _ capability.ExecutorIdentity, _ capability.AuthorizationScope, access capability.KubernetesAccess) (bool, string, error) {
	if access.Verb == denier.verb {
		return false, "verb denied", nil
	}
	return true, "", nil
}

type allowOwnership struct{}

func (allowOwnership) Check(_ context.Context, object RenderedObject) (ObjectCheckResult, error) {
	return ObjectCheckResult{Identity: object.Identity(), Allowed: true}, nil
}

type dryRunRecorder struct{ phases []string }

func (recorder *dryRunRecorder) DryRun(_ context.Context, phase string, _ RenderedObject) error {
	recorder.phases = append(recorder.phases, phase)
	return nil
}

type baselineStub struct{}

func (baselineStub) Hash(context.Context, []RenderedObject) (string, error) { return "baseline", nil }

type installMutationPlannerStub struct{}

func (installMutationPlannerStub) PlanHelmMutation(_ context.Context, request HelmMutationPlanRequest) (HelmMutationPlan, error) {
	return testEmptyInstallHelmMutationPlan(request.Namespace, request.ReleaseName)
}

func (installMutationPlannerStub) VerifyHelmMutation(_ context.Context, request HelmMutationPlanRequest, expected HelmMutationPlan) error {
	actual, err := testEmptyInstallHelmMutationPlan(request.Namespace, request.ReleaseName)
	if err != nil || actual.PlanHash != expected.PlanHash {
		return ErrHelmMutationPlanChanged
	}
	return nil
}

type resourceResolverStub struct{}

func (resourceResolverStub) Resolve(_ context.Context, apiVersion, kind string) (ResourceMapping, error) {
	if kind == "CustomResourceDefinition" {
		return ResourceMapping{Group: "apiextensions.k8s.io", Resource: "customresourcedefinitions", Namespaced: false}, nil
	}
	if kind == "Deployment" && apiVersion == "apps/v1" {
		return ResourceMapping{Group: "apps", Resource: "deployments", Namespaced: true}, nil
	}
	if kind == "Secret" && apiVersion == "v1" {
		return ResourceMapping{Resource: "secrets", Namespaced: true}, nil
	}
	return ResourceMapping{}, errors.New("unknown mapping")
}

func object(apiVersion, kind, namespace, name string, crd, hook bool) RenderedObject {
	canonical := []byte(`{"apiVersion":"` + apiVersion + `","kind":"` + kind + `","metadata":{"name":"` + name + `"}}`)
	return RenderedObject{APIVersion: apiVersion, Kind: kind, Namespace: namespace, Name: name, Canonical: canonical, Object: map[string]interface{}{
		"apiVersion": apiVersion, "kind": kind, "metadata": map[string]interface{}{"name": name},
	}, CRD: crd, Hook: hook}
}

func TestPreflightRunsTwoRendersAuthorizationAndPhasedDryRun(t *testing.T) {
	bundle := RenderedBundle{RendererVersion: RendererVersion,
		CRDs:    []RenderedObject{object("apiextensions.k8s.io/v1", "CustomResourceDefinition", "", "tests.example.io", true, false)},
		Regular: []RenderedObject{object("apps/v1", "Deployment", "", "app", false, false)}, Hooks: []RenderedObject{},
	}
	renderer := &rendererStub{bundles: []RenderedBundle{bundle, bundle}}
	product := &productAuthorizationRecorder{}
	dryRun := &dryRunRecorder{}
	engine := PreflightEngine{
		Renderer: renderer, Authorizer: capability.DualAuthorizer{Product: product, Kubernetes: allowKubernetes{}},
		Ownership: allowOwnership{}, DryRunner: dryRun, Baseline: baselineStub{}, Resources: resourceResolverStub{},
		Signer:    HMACBundleSigner{KeyVersion: "v1", Key: []byte("01234567890123456789012345678901")},
		Mutations: installMutationPlannerStub{},
	}
	result, err := engine.Run(testContext(), PreflightRequest{
		Action: capability.ActionInstallationInstall, Actor: capability.ActorIdentity{TenantUID: "tenant"},
		Executor: capability.ExecutorIdentity{Ref: "service-account", CredentialVersion: "1"},
		Scope:    capability.AuthorizationScope{ClusterUID: "cluster", Namespace: "logging"},
		Render:   RenderCommand{ReleaseName: "app", Namespace: "logging"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if renderer.calls != 2 || len(result.Accesses) != 10 || len(dryRun.phases) != 2 || dryRun.phases[0] != "crd" || dryRun.phases[1] != "regular" {
		t.Fatalf("unexpected preflight result=%#v phases=%#v renders=%d", result, dryRun.phases, renderer.calls)
	}
	if len(product.permissions) != 2 || product.permissions[0] != capability.PermissionInstallationsInstall || product.permissions[1] != capability.PermissionClusterScopedRiskApprove {
		t.Fatalf("product permissions = %#v", product.permissions)
	}
	payload, _ := executionBundlePayload(bundle, nil, "baseline", result.RiskSetHash, result.HelmMutationPlan)
	if !VerifyBundleMAC(payload, result.ExecutionBundleMAC, []byte("01234567890123456789012345678901")) {
		t.Fatal("execution bundle MAC did not verify")
	}
}

func TestPreflightRequiresHelmStorageAndSecretCASUpdateAccess(t *testing.T) {
	secret := object("v1", "Secret", "logging", "opshub-sec-fixed", false, false)
	secret.Source = "server-private/secret-materialization/object-storage"
	secret.Object["metadata"].(map[string]interface{})["namespace"] = "logging"
	secret.Object["metadata"].(map[string]interface{})["annotations"] = map[string]interface{}{
		AnnotationInstallationUID: "06G79TTEST0000000000000000",
		AnnotationOwnershipEpoch:  "1",
		AnnotationResourcePolicy:  ResourcePolicyKeep,
	}
	var err error
	secret.Canonical, err = json.Marshal(secret.Object)
	if err != nil {
		t.Fatal(err)
	}
	bundle := RenderedBundle{RendererVersion: RendererVersion, Regular: []RenderedObject{}}
	renderer := &rendererStub{bundles: []RenderedBundle{bundle, bundle}}
	engine := PreflightEngine{
		Renderer: renderer,
		Authorizer: capability.DualAuthorizer{
			Product: &productAuthorizationRecorder{}, Kubernetes: denyKubernetesVerb{verb: "update"},
		},
		Ownership: allowOwnership{}, DryRunner: &dryRunRecorder{}, Baseline: baselineStub{}, Resources: resourceResolverStub{},
		Signer:    HMACBundleSigner{KeyVersion: "v1", Key: []byte("01234567890123456789012345678901")},
		Mutations: installMutationPlannerStub{},
	}
	_, err = engine.Run(testContext(), PreflightRequest{
		Action: capability.ActionInstallationInstall,
		Actor:  capability.ActorIdentity{TenantUID: "tenant"},
		Executor: capability.ExecutorIdentity{
			Ref: "service-account", CredentialVersion: "1",
		},
		Scope:  capability.AuthorizationScope{ClusterUID: "cluster", Namespace: "logging"},
		Render: RenderCommand{ReleaseName: "app", Namespace: "logging"},
	})
	if !errors.Is(err, capability.ErrKubernetesAccessDenied) {
		t.Fatalf("preflight with patch but no update grant error=%v", err)
	}

	accesses, err := requiredAccesses(testContext(), resourceResolverStub{}, capability.ActionInstallationInstall, "logging", []RenderedObject{secret})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{
		"secrets/get/logging/opshub-sec-fixed":    true,
		"secrets/create/logging/opshub-sec-fixed": true,
		"secrets/update/logging/opshub-sec-fixed": true,
		"secrets/get/logging/":                    true,
		"secrets/list/logging/":                   true,
		"secrets/create/logging/":                 true,
		"secrets/update/logging/":                 true,
	}
	for _, access := range accesses {
		delete(want, strings.Join([]string{access.Resource, access.Verb, access.Namespace, access.Name}, "/"))
		if access.Name == "opshub-sec-fixed" && access.Verb == "patch" {
			t.Fatal("Secret CAS access incorrectly accepted patch instead of update")
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing Secret/Helm storage accesses: %#v (got %#v)", want, accesses)
	}
}

func TestRequiredHelmReleaseStorageVerbsExcludeUnplannedHistoryPruning(t *testing.T) {
	for _, test := range []struct {
		action     capability.ActionName
		wantDelete bool
	}{
		{capability.ActionInstallationInstall, false},
		{capability.ActionInstallationUpgrade, false},
		{capability.ActionInstallationRollback, false},
		{capability.ActionInstallationReconcile, false},
		{capability.ActionInstallationMigrate, false},
		{capability.ActionInstallationUninstall, false},
	} {
		verbs := requiredHelmReleaseStorageVerbs(test.action)
		set := make(map[string]bool, len(verbs))
		for _, verb := range verbs {
			set[verb] = true
		}
		for _, required := range []string{"get", "list", "update"} {
			if !set[required] {
				t.Fatalf("%s lacks Helm storage %s: %#v", test.action, required, verbs)
			}
		}
		if test.action != capability.ActionInstallationUninstall && !set["create"] {
			t.Fatalf("%s lacks Helm storage create: %#v", test.action, verbs)
		}
		if set["delete"] != test.wantDelete {
			t.Fatalf("%s delete=%t, want %t: %#v", test.action, set["delete"], test.wantDelete, verbs)
		}
	}
}

func TestPreflightRejectsNonDeterministicRenderAndHooks(t *testing.T) {
	first := RenderedBundle{RendererVersion: RendererVersion, Regular: []RenderedObject{object("apps/v1", "Deployment", "", "one", false, false)}}
	second := RenderedBundle{RendererVersion: RendererVersion, Regular: []RenderedObject{object("apps/v1", "Deployment", "", "two", false, false)}}
	engine := PreflightEngine{Renderer: &rendererStub{bundles: []RenderedBundle{first, second}}, Ownership: allowOwnership{}, DryRunner: &dryRunRecorder{}, Baseline: baselineStub{}, Resources: resourceResolverStub{}, Signer: HMACBundleSigner{KeyVersion: "v1", Key: make([]byte, 32)}}
	if _, err := engine.Run(testContext(), PreflightRequest{}); !errors.Is(err, ErrNonDeterministicChart) {
		t.Fatalf("non-deterministic render error = %v", err)
	}

	hook := object("batch/v1", "Job", "", "hook", false, true)
	hookBundle := RenderedBundle{RendererVersion: RendererVersion, Hooks: []RenderedObject{hook}}
	engine.Renderer = &rendererStub{bundles: []RenderedBundle{hookBundle, hookBundle}}
	if _, err := engine.Run(testContext(), PreflightRequest{}); !errors.Is(err, ErrHooksForbidden) {
		t.Fatalf("hook error = %v", err)
	}
}
