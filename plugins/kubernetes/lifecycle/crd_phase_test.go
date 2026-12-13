package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/operation"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestIsolatedCRDPhasePreflightAndApplyExactApprovedSet(t *testing.T) {
	target := &phaseTargetStub{}
	client := &crdPhaseClientStub{}
	phase, err := newIsolatedKindCRDPhase(target, client, phaseTestAuthenticator(), "kind-cluster", "executor", "cred-1")
	if err != nil {
		t.Fatal(err)
	}
	objects := []RenderedObject{phaseCRDObject(t, "widgets.example.io"), phaseCRDObject(t, "gadgets.example.io")}
	approval, err := phase.Preflight(context.Background(), objects)
	if err != nil {
		t.Fatal(err)
	}
	if len(client.dryRuns) != 2 || len(client.applies) != 0 || approval.ManifestDigest == "" || len(approval.ObjectIdentities) != 2 {
		t.Fatalf("unexpected CRD preflight: approval=%+v client=%+v", approval, client)
	}
	encoded, err := json.Marshal(approval)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), approval.ExecutionMAC) || strings.Contains(string(encoded), approval.MACKeyVersion) {
		t.Fatalf("server-only CRD approval evidence leaked into JSON: %s", encoded)
	}
	guard := &phaseGuardStub{}
	result, err := phase.ApplyApproved(context.Background(), guard, phaseExecutionCheck(), objects, approval)
	if err != nil {
		t.Fatal(err)
	}
	if result.Applied != 2 || len(client.applies) != 2 || client.refreshes != 1 || guard.calls != 2 {
		t.Fatalf("unexpected CRD apply: result=%+v client=%+v guard=%+v", result, client, guard)
	}
	if client.applies[0] != "apiextensions.k8s.io/v1/CustomResourceDefinition//gadgets.example.io" {
		t.Fatalf("CRDs were not applied in canonical order: %#v", client.applies)
	}
}

func TestIsolatedCRDPhaseRejectsMismatchBeforeMutation(t *testing.T) {
	client := &crdPhaseClientStub{}
	phase, err := newIsolatedKindCRDPhase(&phaseTargetStub{}, client, phaseTestAuthenticator(), "kind-cluster", "executor", "cred-1")
	if err != nil {
		t.Fatal(err)
	}
	approved := []RenderedObject{phaseCRDObject(t, "widgets.example.io")}
	approval, err := phase.Preflight(context.Background(), approved)
	if err != nil {
		t.Fatal(err)
	}
	changed := []RenderedObject{phaseCRDObject(t, "other.example.io")}
	_, err = phase.ApplyApproved(context.Background(), &phaseGuardStub{}, phaseExecutionCheck(), changed, approval)
	if err == nil || !strings.Contains(err.Error(), "CRD_PHASE_APPROVAL_MISMATCH") {
		t.Fatalf("changed CRD set must fail closed, got %v", err)
	}
	if len(client.applies) != 0 {
		t.Fatalf("approval mismatch reached CRD mutation: %#v", client.applies)
	}

	tampered := approval
	tampered.ExecutionMAC = strings.Repeat("0", len(tampered.ExecutionMAC))
	_, err = phase.ApplyApproved(context.Background(), &phaseGuardStub{}, phaseExecutionCheck(), approved, tampered)
	if err == nil || !strings.Contains(err.Error(), "CRD_PHASE_APPROVAL_INVALID") || len(client.applies) != 0 {
		t.Fatalf("tampered MAC must fail before mutation, got %v calls=%#v", err, client.applies)
	}
}

func TestIsolatedCRDPhasePartialOrUnknownWriteRequiresRecovery(t *testing.T) {
	objects := []RenderedObject{phaseCRDObject(t, "one.example.io"), phaseCRDObject(t, "two.example.io")}
	client := &crdPhaseClientStub{applyErrAt: 2}
	phase, err := newIsolatedKindCRDPhase(&phaseTargetStub{}, client, phaseTestAuthenticator(), "kind-cluster", "executor", "cred-1")
	if err != nil {
		t.Fatal(err)
	}
	approval, err := phase.Preflight(context.Background(), objects)
	if err != nil {
		t.Fatal(err)
	}
	result, err := phase.ApplyApproved(context.Background(), &phaseGuardStub{}, phaseExecutionCheck(), objects, approval)
	assertUncertainPhaseError(t, err, "crd")
	if result.Applied != 1 {
		t.Fatalf("partial CRD evidence lost: %+v", result)
	}

	discoveryClient := &crdPhaseClientStub{refreshErr: errors.New("timeout")}
	discoveryPhase, err := newIsolatedKindCRDPhase(&phaseTargetStub{}, discoveryClient, phaseTestAuthenticator(), "kind-cluster", "executor", "cred-1")
	if err != nil {
		t.Fatal(err)
	}
	approval, err = discoveryPhase.Preflight(context.Background(), objects[:1])
	if err != nil {
		t.Fatal(err)
	}
	result, err = discoveryPhase.ApplyApproved(context.Background(), &phaseGuardStub{}, phaseExecutionCheck(), objects[:1], approval)
	assertUncertainPhaseError(t, err, "crd")
	if result.Applied != 1 {
		t.Fatalf("post-CRD discovery failure must retain applied evidence: %+v", result)
	}
}

func TestIsolatedCRDPhaseFailsClosedForHookRetentionAndTarget(t *testing.T) {
	phase, err := newIsolatedKindCRDPhase(&phaseTargetStub{}, &crdPhaseClientStub{}, phaseTestAuthenticator(), "kind-cluster", "executor", "cred-1")
	if err != nil {
		t.Fatal(err)
	}
	hook := phaseCRDObject(t, "widgets.example.io")
	hook.Hook = true
	if _, err := phase.Preflight(context.Background(), []RenderedObject{hook}); err == nil {
		t.Fatal("CRD hook must be rejected")
	}
	missingRetention := phaseCRDObject(t, "widgets.example.io")
	annotations := missingRetention.Object["metadata"].(map[string]interface{})["annotations"].(map[string]interface{})
	delete(annotations, AnnotationResourcePolicy)
	missingRetention.Canonical, _ = json.Marshal(missingRetention.Object)
	if _, err := phase.Preflight(context.Background(), []RenderedObject{missingRetention}); err == nil || !strings.Contains(err.Error(), "RETENTION_POLICY_MISSING") {
		t.Fatalf("CRD without keep policy must fail, got %v", err)
	}
	targetFailure := &phaseTargetStub{errAt: 1}
	phase, err = newIsolatedKindCRDPhase(targetFailure, &crdPhaseClientStub{}, phaseTestAuthenticator(), "kind-cluster", "executor", "cred-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := phase.Preflight(context.Background(), []RenderedObject{phaseCRDObject(t, "widgets.example.io")}); err == nil {
		t.Fatal("untrusted isolated target must fail closed")
	}
}

func TestKubernetesCRDPhaseClientUsesCreateThenCASUpdateNeverPatch(t *testing.T) {
	object := phaseCRDObject(t, "widgets.example.io")
	established := func(uid, resourceVersion string) *unstructured.Unstructured {
		live := &unstructured.Unstructured{Object: deepCopyJSONMap(object.Object)}
		live.SetUID(types.UID(uid))
		live.SetResourceVersion(resourceVersion)
		live.Object["status"] = map[string]interface{}{"conditions": []interface{}{
			map[string]interface{}{"type": "NamesAccepted", "status": "True"},
			map[string]interface{}{"type": "Established", "status": "True"},
		}}
		return live
	}

	createdClient := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
	createdClient.PrependReactor("get", "customresourcedefinitions", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, established("created-crd-uid", "31"), nil
	})
	client := &kubernetesCRDPhaseClient{dynamic: createdClient}
	if err := client.Apply(context.Background(), object, nil); err != nil {
		t.Fatalf("create absent CRD: %v", err)
	}
	createActions := createdClient.Actions()
	if len(createActions) < 2 || createActions[0].GetVerb() != "create" || createActions[0].GetResource() != crdPhaseGVR {
		t.Fatalf("absent CRD did not use create then observe: %#v", createActions)
	}
	create, ok := createActions[0].(k8stesting.CreateActionImpl)
	if !ok || create.GetCreateOptions().FieldManager != crdPhaseFieldManager ||
		create.GetCreateOptions().FieldValidation != "Strict" {
		t.Fatalf("CRD create options are not exact: %#v", createActions[0])
	}
	createWire, ok := create.GetObject().(*unstructured.Unstructured)
	if !ok {
		t.Fatalf("CRD create object has unexpected type: %#v", create.GetObject())
	}
	if _, found, _ := unstructured.NestedFieldNoCopy(createWire.Object, "status"); found {
		t.Fatalf("CRD create sent server-owned status: %#v", createWire.Object["status"])
	}
	for _, action := range createActions {
		if action.GetVerb() == "patch" {
			t.Fatalf("live absent CRD used PATCH: %#v", createActions)
		}
	}

	current := &unstructured.Unstructured{Object: deepCopyJSONMap(object.Object)}
	current.SetUID(types.UID("crd-uid"))
	current.SetResourceVersion("30")
	updatedClient := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), current.DeepCopy())
	updatedClient.PrependReactor("get", "customresourcedefinitions", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, established("crd-uid", "31"), nil
	})
	client = &kubernetesCRDPhaseClient{dynamic: updatedClient}
	if err := client.Apply(context.Background(), object, current); err != nil {
		t.Fatalf("update existing CRD: %v", err)
	}
	updateActions := updatedClient.Actions()
	if len(updateActions) < 2 || updateActions[0].GetVerb() != "update" || updateActions[0].GetResource() != crdPhaseGVR {
		t.Fatalf("existing CRD did not use update then observe: %#v", updateActions)
	}
	update, ok := updateActions[0].(k8stesting.UpdateActionImpl)
	if !ok || update.GetUpdateOptions().FieldManager != crdPhaseFieldManager ||
		update.GetUpdateOptions().FieldValidation != "Strict" {
		t.Fatalf("CRD update options are not exact: %#v", updateActions[0])
	}
	updateWire, ok := update.GetObject().(*unstructured.Unstructured)
	if !ok || string(updateWire.GetUID()) != "crd-uid" || updateWire.GetResourceVersion() != "30" {
		t.Fatalf("CRD update omitted current UID/resourceVersion CAS: %#v", update.GetObject())
	}
	if _, found, _ := unstructured.NestedFieldNoCopy(updateWire.Object, "status"); found {
		t.Fatalf("CRD update sent server-owned status: %#v", updateWire.Object["status"])
	}
	for _, action := range updateActions {
		if action.GetVerb() == "patch" {
			t.Fatalf("live existing CRD used PATCH: %#v", updateActions)
		}
	}
}

func phaseCRDObject(t *testing.T, name string) RenderedObject {
	t.Helper()
	object := map[string]interface{}{
		"apiVersion": crdPhaseAPIVersion,
		"kind":       crdPhaseKind,
		"metadata": map[string]interface{}{
			"name": name,
			"annotations": map[string]interface{}{
				AnnotationResourcePolicy:  ResourcePolicyKeep,
				AnnotationInstallationUID: "installation",
				AnnotationOwnershipEpoch:  "1",
			},
		},
		"spec": map[string]interface{}{
			"group": strings.TrimSuffix(name, strings.Split(name, ".")[0]+"."),
			"names": map[string]interface{}{"kind": "Widget", "plural": "widgets", "singular": "widget"},
			"scope": "Namespaced",
			"versions": []interface{}{map[string]interface{}{
				"name": "v1", "served": true, "storage": true,
				"schema": map[string]interface{}{"openAPIV3Schema": map[string]interface{}{"type": "object"}},
			}},
		},
	}
	canonical, err := json.Marshal(object)
	if err != nil {
		t.Fatal(err)
	}
	return RenderedObject{
		APIVersion: crdPhaseAPIVersion, Kind: crdPhaseKind, Name: name,
		Object: object, Canonical: canonical, CRD: true,
	}
}

func phaseExecutionCheck() ExecutionCheck {
	return ExecutionCheck{
		Phase: PhaseBeforeCRDResourceMutation, Command: HelmInstall, ClusterUID: "kind-cluster",
		InstallationUID: "installation", OperationUID: "operation",
		ExecutorCredentialVersion: "cred-1", OwnershipEpoch: 1,
		ApprovedManifestDigest: strings.Repeat("a", 64),
	}
}

func phaseTestAuthenticator() PhaseApprovalAuthenticator {
	key := []byte("01234567890123456789012345678901")
	return HMACPhaseApprovalAuthenticator{
		Signer: HMACBundleSigner{KeyVersion: "phase-key-1", Key: key},
		Keys:   phaseKeyResolver{key: key},
	}
}

type phaseKeyResolver struct{ key []byte }

func (resolver phaseKeyResolver) ResolveHMACKey(_ context.Context, _, keyVersion string) ([]byte, error) {
	if keyVersion != "phase-key-1" {
		return nil, errors.New("unknown key")
	}
	return append([]byte(nil), resolver.key...), nil
}

type phaseTargetStub struct {
	calls int
	errAt int
}

func (stub *phaseTargetStub) Verify(context.Context, string, string, string) error {
	stub.calls++
	if stub.errAt > 0 && stub.calls >= stub.errAt {
		return errors.New("not trusted")
	}
	return nil
}

type crdPhaseClientStub struct {
	dryRuns    []string
	applies    []string
	refreshes  int
	applyErrAt int
	refreshErr error
	current    map[string]*unstructured.Unstructured
}

func (stub *crdPhaseClientStub) DryRun(_ context.Context, object RenderedObject) error {
	stub.dryRuns = append(stub.dryRuns, object.Identity())
	return nil
}

func (stub *crdPhaseClientStub) Current(_ context.Context, object RenderedObject) (*unstructured.Unstructured, bool, error) {
	if stub.current == nil || stub.current[object.Identity()] == nil {
		return nil, false, nil
	}
	return stub.current[object.Identity()].DeepCopy(), true, nil
}

func (stub *crdPhaseClientStub) Apply(_ context.Context, object RenderedObject, current *unstructured.Unstructured) error {
	stub.applies = append(stub.applies, object.Identity())
	if stub.applyErrAt > 0 && len(stub.applies) == stub.applyErrAt {
		return errors.New("timeout")
	}
	if stub.current == nil {
		stub.current = make(map[string]*unstructured.Unstructured)
	}
	applied := &unstructured.Unstructured{Object: deepCopyJSONMap(object.Object)}
	applied.SetUID(types.UID(fmt.Sprintf("uid-%d", len(stub.applies))))
	applied.SetResourceVersion(fmt.Sprintf("%d", len(stub.applies)))
	if current != nil {
		applied.SetUID(current.GetUID())
	}
	applied.Object["status"] = map[string]interface{}{"conditions": []interface{}{
		map[string]interface{}{"type": "NamesAccepted", "status": "True"},
		map[string]interface{}{"type": "Established", "status": "True"},
	}}
	stub.current[object.Identity()] = applied
	return nil
}

func (stub *crdPhaseClientStub) RefreshDiscovery(context.Context) error {
	stub.refreshes++
	return stub.refreshErr
}

type phaseGuardStub struct {
	calls int
	errAt int
}

func (stub *phaseGuardStub) Check(context.Context, ExecutionCheck) error {
	stub.calls++
	if stub.errAt > 0 && stub.calls >= stub.errAt {
		return errors.New("guard rejected")
	}
	return nil
}

func assertUncertainPhaseError(t *testing.T, err error, expectedPhase string) {
	t.Helper()
	var executionError *operation.ExecutionError
	if !errors.As(err, &executionError) || !executionError.Failure.OutcomeUncertain || executionError.Failure.Code != "RECOVERY_REQUIRED" ||
		!strings.Contains(executionError.Failure.DetailsJSONRedacted, expectedPhase) {
		t.Fatalf("expected recovery-required %s error, got %#v", expectedPhase, err)
	}
}
