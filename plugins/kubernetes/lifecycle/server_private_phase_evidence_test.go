package lifecycle

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestServerPrivateCRDPhaseEvidenceRoundTripBindsRenderedSet(t *testing.T) {
	phase, err := newIsolatedKindCRDPhase(
		&phaseTargetStub{}, &crdPhaseClientStub{}, phaseTestAuthenticator(),
		"kind-cluster", "executor", "cred-1",
	)
	if err != nil {
		t.Fatal(err)
	}
	objects := []RenderedObject{phaseCRDObject(t, "widgets.example.io")}
	approval, err := phase.Preflight(context.Background(), objects)
	if err != nil {
		t.Fatal(err)
	}
	evidence, err := NewServerPrivatePhaseEvidence(&approval, nil)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(evidence)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), approval.ExecutionMAC) || !strings.Contains(string(encoded), approval.MACKeyVersion) {
		t.Fatalf("server-private encoding omitted execution evidence: %s", encoded)
	}
	var decoded ServerPrivatePhaseEvidence
	decoder := json.NewDecoder(strings.NewReader(string(encoded)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&decoded); err != nil {
		t.Fatal(err)
	}
	restored, err := CRDPhaseApprovalFromServerPrivateEvidence(&decoded, objects)
	if err != nil {
		t.Fatal(err)
	}
	if restored.ExecutionMAC != approval.ExecutionMAC || restored.ManifestDigest != approval.ManifestDigest {
		t.Fatalf("restored CRD approval changed: got=%+v want=%+v", restored, approval)
	}
}

func TestServerPrivateCRDPhaseEvidenceRejectsTamperingAndUnexpectedApproval(t *testing.T) {
	phase, err := newIsolatedKindCRDPhase(
		&phaseTargetStub{}, &crdPhaseClientStub{}, phaseTestAuthenticator(),
		"kind-cluster", "executor", "cred-1",
	)
	if err != nil {
		t.Fatal(err)
	}
	objects := []RenderedObject{phaseCRDObject(t, "widgets.example.io")}
	approval, err := phase.Preflight(context.Background(), objects)
	if err != nil {
		t.Fatal(err)
	}
	evidence, err := NewServerPrivatePhaseEvidence(&approval, nil)
	if err != nil {
		t.Fatal(err)
	}
	evidence.CRD.ObjectIdentities[0] = "apiextensions.k8s.io/v1/CustomResourceDefinition//other.example.io"
	if _, err := CRDPhaseApprovalFromServerPrivateEvidence(evidence, objects); err == nil {
		t.Fatal("changed CRD identity must not restore an approval")
	}
	evidence.CRD.ObjectIdentities[0] = objects[0].Identity()
	evidence.CRD.ExecutionMAC = strings.Repeat("g", 64)
	if err := ValidateServerPrivatePhaseEvidence(evidence); err == nil {
		t.Fatal("non-hex CRD approval MAC must fail closed")
	}
	evidence.CRD.ExecutionMAC = approval.ExecutionMAC
	if _, err := CRDPhaseApprovalFromServerPrivateEvidence(evidence, nil); err == nil {
		t.Fatal("approval for an empty CRD bundle must fail closed")
	}
}

func TestServerPrivateSecretEvidenceBindsTargetSetWithoutMaterial(t *testing.T) {
	ref := mustSecretRef(t, "opshub-secret://tenants/tenant-a/secrets/loki?version=7")
	provider := &secretProviderStub{values: map[string][]byte{
		"username": []byte("loki"), "password": []byte("server-private-canary"),
	}}
	materializer := newSecretMaterializerForTest(t, &secretMaterializationClientStub{}, provider)
	spec := secretMaterializationSpec(t, "storage", "install-1", ref)
	approval, err := materializer.Preflight(
		context.Background(), phaseSecretScope(), phaseSecretExecutor(), []SecretMaterializationSpec{spec},
	)
	if err != nil {
		t.Fatal(err)
	}
	evidence, err := NewServerPrivatePhaseEvidence(nil, &approval)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(evidence)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "server-private-canary") || strings.Contains(string(encoded), ref.String()) {
		t.Fatalf("Secret material/reference leaked into private approval envelope: %s", encoded)
	}
	restored, err := SecretMaterializationApprovalFromServerPrivateEvidence(evidence, []SecretMaterializationSpec{spec})
	if err != nil || restored.ExecutionMAC != approval.ExecutionMAC {
		t.Fatalf("restore private Secret approval: restored=%+v error=%v", restored, err)
	}
	changed := spec
	changed.Target.Name = "other"
	if _, err := SecretMaterializationApprovalFromServerPrivateEvidence(evidence, []SecretMaterializationSpec{changed}); err == nil {
		t.Fatal("Secret approval must not restore for a changed target identity")
	}
	if _, err := SecretMaterializationApprovalFromServerPrivateEvidence(evidence, nil); err == nil {
		t.Fatal("Secret approval must not restore for an empty target set")
	}
}
