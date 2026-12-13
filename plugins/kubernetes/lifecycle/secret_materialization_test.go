package lifecycle

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestSecretMaterializerPreflightApplyAndDestroyMaterial(t *testing.T) {
	ref := mustSecretRef(t, "opshub-secret://tenants/tenant-a/secrets/loki?version=7")
	provider := &secretProviderStub{values: map[string][]byte{"username": []byte("loki"), "password": []byte("canary-password")}}
	client := &secretMaterializationClientStub{}
	materializer := newSecretMaterializerForTest(t, client, provider)
	spec := secretMaterializationSpec(t, "storage", "install-1", ref)
	scope := phaseSecretScope()
	executor := phaseSecretExecutor()

	approval, err := materializer.Preflight(context.Background(), scope, executor, []SecretMaterializationSpec{spec})
	if err != nil {
		t.Fatal(err)
	}
	if len(client.dryRunHashes) != 1 || len(client.appliedHashes) != 0 || len(provider.materials) != 1 || !provider.materials[0].destroyed {
		t.Fatalf("preflight did not use and destroy material safely: approval=%+v client=%+v provider=%+v", approval, client, provider)
	}
	if len(client.retained) != 1 || client.retained[0].Data != nil {
		t.Fatal("preflight Secret data remained reachable after dry-run")
	}
	encoded, err := json.Marshal(approval)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"canary-password", ref.String(), approval.ExecutionMAC, approval.MACKeyVersion} {
		if forbidden != "" && strings.Contains(string(encoded), forbidden) {
			t.Fatalf("Secret approval JSON leaked sensitive/server-only value %q: %s", forbidden, encoded)
		}
	}

	guard := &phaseGuardStub{}
	result, err := materializer.MaterializeApproved(
		context.Background(), guard, secretExecutionCheck(), scope, executor,
		[]SecretMaterializationSpec{spec}, approval,
	)
	if err != nil {
		t.Fatal(err)
	}
	if result.Applied != 1 || len(client.appliedHashes) != 1 || guard.calls != 1 || len(provider.materials) != 2 || !provider.materials[1].destroyed {
		t.Fatalf("unexpected materialization result=%+v client=%+v provider=%+v", result, client, provider)
	}
	if len(client.retained) != 2 || client.retained[1].Data != nil {
		t.Fatal("applied Secret data remained reachable after materialization")
	}
}

func TestSecretMaterializerRejectsChangedMaterialBeforeMutation(t *testing.T) {
	ref := mustSecretRef(t, "opshub-secret://tenants/tenant-a/secrets/loki?version=7")
	provider := &secretProviderStub{values: map[string][]byte{"username": []byte("loki"), "password": []byte("first-value")}}
	client := &secretMaterializationClientStub{}
	materializer := newSecretMaterializerForTest(t, client, provider)
	spec := secretMaterializationSpec(t, "storage", "install-1", ref)
	approval, err := materializer.Preflight(context.Background(), phaseSecretScope(), phaseSecretExecutor(), []SecretMaterializationSpec{spec})
	if err != nil {
		t.Fatal(err)
	}
	provider.values["password"] = []byte("changed-value")
	_, err = materializer.MaterializeApproved(
		context.Background(), &phaseGuardStub{}, secretExecutionCheck(), phaseSecretScope(), phaseSecretExecutor(),
		[]SecretMaterializationSpec{spec}, approval,
	)
	if err == nil || !strings.Contains(err.Error(), "SECRET_MATERIALIZATION_APPROVAL_INVALID") {
		t.Fatalf("changed fixed version must fail approval verification, got %v", err)
	}
	if len(client.appliedHashes) != 0 {
		t.Fatalf("changed material reached Kubernetes mutation: %#v", client.appliedHashes)
	}
	if material := provider.materials[len(provider.materials)-1]; !material.destroyed {
		t.Fatal("changed material was not destroyed after rejection")
	}
}

func TestKubernetesSecretRefRequiresSameScopeAndResourceVersion(t *testing.T) {
	ref := mustSecretRef(t, "k8s-secret://clusters/kind-cluster/namespaces/logging/secrets/source?resourceVersion=42")
	provider := &secretProviderStub{err: errors.New("opshub provider must not run")}
	client := &secretMaterializationClientStub{source: &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "source", Namespace: "logging", ResourceVersion: "42"},
		Data:       map[string][]byte{"username": []byte("loki"), "password": []byte("canary")},
	}}
	materializer := newSecretMaterializerForTest(t, client, provider)
	spec := secretMaterializationSpec(t, "storage", "install-1", ref)
	if _, err := materializer.Preflight(context.Background(), phaseSecretScope(), phaseSecretExecutor(), []SecretMaterializationSpec{spec}); err != nil {
		t.Fatal(err)
	}
	if provider.calls != 0 || client.gets != 2 || client.source.Data["password"] == nil {
		t.Fatalf("Kubernetes source resolution mutated provider/source: provider=%+v client=%+v", provider, client)
	}

	client.source.ResourceVersion = "43"
	_, err := materializer.Preflight(context.Background(), phaseSecretScope(), phaseSecretExecutor(), []SecretMaterializationSpec{spec})
	if err == nil || strings.Contains(err.Error(), "canary") {
		t.Fatalf("resourceVersion mismatch must fail without material leakage, got %v", err)
	}
	wrongScope := phaseSecretScope()
	wrongScope.Namespace = "other"
	if _, err := materializer.Preflight(context.Background(), wrongScope, phaseSecretExecutor(), []SecretMaterializationSpec{spec}); err == nil {
		t.Fatal("cross-namespace Kubernetes SecretRef must fail")
	}
}

func TestSecretMaterializerPartialApplyRequiresRecoveryAndZeroizesAll(t *testing.T) {
	refOne := mustSecretRef(t, "opshub-secret://tenants/tenant-a/secrets/one?version=1")
	refTwo := mustSecretRef(t, "opshub-secret://tenants/tenant-a/secrets/two?version=1")
	provider := &secretProviderStub{values: map[string][]byte{"username": []byte("loki"), "password": []byte("canary")}}
	client := &secretMaterializationClientStub{applyErrAt: 2}
	materializer := newSecretMaterializerForTest(t, client, provider)
	specs := []SecretMaterializationSpec{
		secretMaterializationSpec(t, "one", "install-1", refOne),
		secretMaterializationSpec(t, "two", "install-1", refTwo),
	}
	approval, err := materializer.Preflight(context.Background(), phaseSecretScope(), phaseSecretExecutor(), specs)
	if err != nil {
		t.Fatal(err)
	}
	result, err := materializer.MaterializeApproved(
		context.Background(), &phaseGuardStub{}, secretExecutionCheck(), phaseSecretScope(), phaseSecretExecutor(), specs, approval,
	)
	assertUncertainPhaseError(t, err, "secretMaterialization")
	if result.Applied != 1 {
		t.Fatalf("partial Secret materialization evidence lost: %+v", result)
	}
	for _, material := range provider.materials {
		if !material.destroyed {
			t.Fatal("provider material was retained after partial failure")
		}
	}
	for _, retained := range client.retained {
		if retained.Data != nil {
			t.Fatal("Secret data was retained after partial failure")
		}
	}
}

func TestSecretMaterializerNeverReturnsProviderMaterialInErrors(t *testing.T) {
	ref := mustSecretRef(t, "opshub-secret://tenants/tenant-a/secrets/loki?version=7")
	provider := &secretProviderStub{err: errors.New("Authorization: Bearer canary-provider-secret")}
	materializer := newSecretMaterializerForTest(t, &secretMaterializationClientStub{}, provider)
	_, err := materializer.Preflight(
		context.Background(), phaseSecretScope(), phaseSecretExecutor(),
		[]SecretMaterializationSpec{secretMaterializationSpec(t, "storage", "install-1", ref)},
	)
	if err == nil || strings.Contains(err.Error(), "canary-provider-secret") || strings.Contains(err.Error(), "Bearer") {
		t.Fatalf("provider error leaked secret material: %v", err)
	}
}

func TestSecretMaterializerRejectsInlineOrNonDeterministicTarget(t *testing.T) {
	ref := mustSecretRef(t, "opshub-secret://tenants/tenant-a/secrets/loki?version=7")
	provider := &secretProviderStub{values: map[string][]byte{"username": []byte("loki"), "password": []byte("canary")}}
	materializer := newSecretMaterializerForTest(t, &secretMaterializationClientStub{}, provider)
	spec := secretMaterializationSpec(t, "storage", "install-1", ref)
	spec.Target.Name = "chosen-by-client"
	if _, err := materializer.Preflight(context.Background(), phaseSecretScope(), phaseSecretExecutor(), []SecretMaterializationSpec{spec}); err == nil {
		t.Fatal("non-deterministic target name must fail")
	}
	spec = secretMaterializationSpec(t, "storage", "install-1", ref)
	spec.Target.Object["stringData"] = map[string]interface{}{"password": "canary"}
	spec.Target.Canonical, _ = json.Marshal(spec.Target.Object)
	if _, err := materializer.Preflight(context.Background(), phaseSecretScope(), phaseSecretExecutor(), []SecretMaterializationSpec{spec}); err == nil || strings.Contains(err.Error(), "canary") {
		t.Fatalf("inline material must fail without leakage, got %v", err)
	}
}

func newSecretMaterializerForTest(t *testing.T, client secretMaterializationClient, provider OpsHubSecretMaterialProvider) *IsolatedKindSecretMaterializer {
	t.Helper()
	materializer, err := newIsolatedKindSecretMaterializer(
		&phaseTargetStub{}, client, provider, phaseTestAuthenticator(), "kind-cluster", "executor", "cred-1",
	)
	if err != nil {
		t.Fatal(err)
	}
	return materializer
}

func secretMaterializationSpec(t *testing.T, bindingKey, installationUID string, ref capability.CanonicalSecretRef) SecretMaterializationSpec {
	t.Helper()
	name := MaterializedSecretName("kind-cluster", "logging", installationUID, bindingKey)
	object := map[string]interface{}{
		"apiVersion": "v1", "kind": "Secret", "type": "Opaque",
		"metadata": map[string]interface{}{
			"name": name, "namespace": "logging",
			"annotations": map[string]interface{}{
				AnnotationInstallationUID: installationUID,
				AnnotationOwnershipEpoch:  "4",
				AnnotationResourcePolicy:  ResourcePolicyKeep,
			},
		},
	}
	canonical, err := json.Marshal(object)
	if err != nil {
		t.Fatal(err)
	}
	return SecretMaterializationSpec{
		BindingKey: bindingKey, InstallationUID: installationUID, Reference: ref,
		RequiredKeys: []string{"username", "password"},
		Target: RenderedObject{
			APIVersion: "v1", Kind: "Secret", Namespace: "logging", Name: name,
			Object: object, Canonical: canonical,
		},
	}
}

func mustSecretRef(t *testing.T, raw string) capability.CanonicalSecretRef {
	t.Helper()
	ref, err := capability.ParseSecretRef(raw)
	if err != nil {
		t.Fatal(err)
	}
	return ref
}

func phaseSecretScope() capability.SecretScope {
	return capability.SecretScope{TenantUID: "tenant-a", ClusterUID: "kind-cluster", Namespace: "logging"}
}

func phaseSecretExecutor() capability.ExecutorIdentity {
	return capability.ExecutorIdentity{Ref: "executor", CredentialVersion: "cred-1"}
}

func secretExecutionCheck() ExecutionCheck {
	check := phaseExecutionCheck()
	check.Phase = PhaseBeforeSecretResourceMutation
	return check
}

type secretProviderStub struct {
	values    map[string][]byte
	err       error
	calls     int
	materials []*SecretMaterial
}

func (stub *secretProviderStub) ResolveOpsHubSecretVersion(
	_ context.Context,
	_ capability.ExecutorIdentity,
	ref capability.CanonicalSecretRef,
	_ []string,
) (capability.CanonicalSecretRef, *SecretMaterial, error) {
	stub.calls++
	if stub.err != nil {
		return capability.CanonicalSecretRef{}, nil, stub.err
	}
	material, err := NewSecretMaterial(stub.values)
	if err != nil {
		return capability.CanonicalSecretRef{}, nil, err
	}
	stub.materials = append(stub.materials, material)
	return ref, material, nil
}

type secretMaterializationClientStub struct {
	source             *corev1.Secret
	gets               int
	dryRunHashes       []string
	dryRunCreateHashes []string
	dryRunUpdateHashes []string
	appliedHashes      []string
	createdHashes      []string
	updatedHashes      []string
	retained           []*corev1.Secret
	applyErrAt         int
}

func (stub *secretMaterializationClientStub) GetSecret(_ context.Context, namespace, name string) (*corev1.Secret, error) {
	stub.gets++
	if stub.source == nil || stub.source.Namespace != namespace || stub.source.Name != name {
		return nil, apierrors.NewNotFound(schema.GroupResource{Resource: "secrets"}, "target")
	}
	return stub.source.DeepCopy(), nil
}

func (stub *secretMaterializationClientStub) DryRunCreateSecret(_ context.Context, secret *corev1.Secret) error {
	stub.dryRunHashes = append(stub.dryRunHashes, secretDataHash(secret.Data))
	stub.dryRunCreateHashes = append(stub.dryRunCreateHashes, secretDataHash(secret.Data))
	stub.retained = append(stub.retained, secret)
	return nil
}

func (stub *secretMaterializationClientStub) DryRunUpdateSecret(_ context.Context, secret *corev1.Secret) error {
	stub.dryRunHashes = append(stub.dryRunHashes, secretDataHash(secret.Data))
	stub.dryRunUpdateHashes = append(stub.dryRunUpdateHashes, secretDataHash(secret.Data))
	stub.retained = append(stub.retained, secret)
	return nil
}

func (stub *secretMaterializationClientStub) CreateSecret(_ context.Context, secret *corev1.Secret) error {
	stub.appliedHashes = append(stub.appliedHashes, secretDataHash(secret.Data))
	stub.createdHashes = append(stub.createdHashes, secretDataHash(secret.Data))
	stub.retained = append(stub.retained, secret)
	if stub.applyErrAt > 0 && len(stub.appliedHashes) == stub.applyErrAt {
		return errors.New("timeout")
	}
	return nil
}

func (stub *secretMaterializationClientStub) UpdateSecret(_ context.Context, secret *corev1.Secret) error {
	stub.appliedHashes = append(stub.appliedHashes, secretDataHash(secret.Data))
	stub.updatedHashes = append(stub.updatedHashes, secretDataHash(secret.Data))
	stub.retained = append(stub.retained, secret)
	if stub.applyErrAt > 0 && len(stub.appliedHashes) == stub.applyErrAt {
		return errors.New("timeout")
	}
	return nil
}

func secretDataHash(data map[string][]byte) string {
	encoded, _ := json.Marshal(data)
	digest := sha256Sum(encoded)
	zeroBytes(encoded)
	return digest
}

func sha256Sum(value []byte) string {
	// Test helpers keep only a one-way observation, never the material itself.
	digest := sha256.Sum256(value)
	return hex.EncodeToString(digest[:])
}
