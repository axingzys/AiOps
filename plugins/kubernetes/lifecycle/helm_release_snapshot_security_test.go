// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package lifecycle

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

const (
	helmSnapshotTestInstallationUID = "01K4HELMRELEASESNAPSHOT001"
	helmSnapshotTestPayloadMarker   = "DO-NOT-RETURN-HELM-VALUES-OR-MANIFEST"
)

type helmSnapshotSecurityReader struct {
	secret          HelmReleaseSecret
	err             error
	wantedNamespace string
	wantedName      string
	calls           int
}

func (reader *helmSnapshotSecurityReader) ReadHelmReleaseSecret(
	_ context.Context,
	namespace string,
	name string,
) (HelmReleaseSecret, error) {
	reader.calls++
	reader.wantedNamespace = namespace
	reader.wantedName = name
	return reader.secret, reader.err
}

func TestHelmReleaseSnapshotIsSanitizedBoundedAndZeroesReaderPayload(t *testing.T) {
	for _, compressed := range []bool{false, true} {
		t.Run(fmt.Sprintf("gzip=%t", compressed), func(t *testing.T) {
			expected := helmSnapshotManagedObject("sample-config", "7", helmSnapshotTestPayloadMarker)
			record := helmSnapshotReleaseRecord("sample", "logging", 4, "deployed", helmSnapshotManifest(expected))
			record["config"] = map[string]interface{}{"password": helmSnapshotTestPayloadMarker}
			reader, transferred := helmSnapshotReader(t, record, "deployed", 4, compressed)

			snapshot, err := (HelmReleaseSnapshotVerifier{Reader: reader}).Verify(context.Background(), HelmReleaseSnapshotRequest{
				Namespace: "logging", ReleaseName: "sample", Revision: 4,
				InstallationUID: helmSnapshotTestInstallationUID, OwnershipEpoch: 7,
				ExpectedBundle:    RenderedBundle{RendererVersion: RendererVersion, Regular: []RenderedObject{expected}},
				ExpectedSecretUID: "release-secret-uid", ExpectedSecretResourceVersion: "42",
			})
			if err != nil {
				t.Fatal(err)
			}
			if reader.calls != 1 || reader.wantedNamespace != "logging" || reader.wantedName != "sh.helm.release.v1.sample.v4" {
				t.Fatalf("reader scope was not exact: calls=%d namespace=%q name=%q", reader.calls, reader.wantedNamespace, reader.wantedName)
			}
			if !allZeroBytes(transferred) {
				t.Fatal("reader-owned Helm release bytes were not wiped after success")
			}
			if snapshot.SecretName != "sh.helm.release.v1.sample.v4" || snapshot.Namespace != "logging" ||
				snapshot.SecretUID != "release-secret-uid" || snapshot.SecretResourceVersion != "42" ||
				snapshot.SecretType != "helm.sh/release.v1" || snapshot.ReleaseName != "sample" ||
				snapshot.Revision != 4 || snapshot.Status != "deployed" || len(snapshot.Inventory) != 1 ||
				snapshot.Inventory[0] != (HelmReleaseInventoryItem{
					APIVersion: "v1", Kind: "ConfigMap", Namespace: "logging", Name: "sample-config", Phase: "regular",
				}) || !durableSHA256(snapshot.LabelsDigest) || !durableSHA256(snapshot.ManifestDigest) ||
				!durableSHA256(snapshot.ContentDigest) || !durableSHA256(snapshot.StorageBaselineHash) {
				t.Fatalf("snapshot is incomplete: %#v", snapshot)
			}
			encoded, marshalErr := json.Marshal(snapshot)
			if marshalErr != nil {
				t.Fatal(marshalErr)
			}
			if bytes.Contains(encoded, []byte(helmSnapshotTestPayloadMarker)) ||
				bytes.Contains(encoded, []byte(`"config"`)) || bytes.Contains(encoded, []byte(`"manifest"`)) {
				t.Fatalf("sanitized snapshot exposed Helm payload: %s", encoded)
			}
		})
	}
}

func TestHelmReleaseSnapshotRejectsPoisoningAndWipesPayload(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*helmSnapshotPoisonCase)
	}{
		{
			name: "extra object",
			mutate: func(test *helmSnapshotPoisonCase) {
				test.actual = append(test.actual, helmSnapshotManagedObject("unexpected", "7", "extra"))
			},
		},
		{
			name: "wrong owner",
			mutate: func(test *helmSnapshotPoisonCase) {
				test.actual = []RenderedObject{helmSnapshotManagedObject("sample-config", "7", "safe")}
				test.actual[0].Object["metadata"].(map[string]interface{})["annotations"].(map[string]interface{})[AnnotationInstallationUID] = "01K4ATTACKER00000000000000"
				test.actual[0] = helmSnapshotCanonicalObject(t, test.actual[0])
			},
		},
		{
			name: "wrong ownership epoch",
			mutate: func(test *helmSnapshotPoisonCase) {
				test.actual = []RenderedObject{helmSnapshotManagedObject("sample-config", "8", "safe")}
			},
		},
		{
			name:   "wrong release",
			mutate: func(test *helmSnapshotPoisonCase) { test.releaseName = "other" },
		},
		{
			name:   "wrong namespace",
			mutate: func(test *helmSnapshotPoisonCase) { test.releaseNamespace = "other" },
		},
		{
			name:   "wrong version",
			mutate: func(test *helmSnapshotPoisonCase) { test.releaseVersion = 3 },
		},
		{
			name:   "payload status disagrees with Secret label",
			mutate: func(test *helmSnapshotPoisonCase) { test.releaseStatus = "superseded" },
		},
		{
			name: "disallowed Secret status",
			mutate: func(test *helmSnapshotPoisonCase) {
				test.releaseStatus = "failed"
				test.secretStatus = "failed"
			},
		},
		{
			name: "malformed manifest",
			mutate: func(test *helmSnapshotPoisonCase) {
				test.manifestOverride = "apiVersion: [" + helmSnapshotTestPayloadMarker
			},
		},
		{
			name:   "duplicate resource identity",
			mutate: func(test *helmSnapshotPoisonCase) { test.actual = append(test.actual, test.actual[0]) },
		},
		{
			name: "duplicate YAML key",
			mutate: func(test *helmSnapshotPoisonCase) {
				test.manifestOverride = `apiVersion: v1
kind: ConfigMap
metadata:
  name: sample-config
  name: hidden-config
  namespace: logging
`
			},
		},
		{
			name: "hook annotation",
			mutate: func(test *helmSnapshotPoisonCase) {
				object := helmSnapshotManagedObject("sample-config", "7", "hook")
				object.Object["metadata"].(map[string]interface{})["annotations"].(map[string]interface{})["helm.sh/hook"] = "pre-delete"
				object = helmSnapshotCanonicalObject(t, object)
				test.actual, test.expected = []RenderedObject{object}, []RenderedObject{object}
			},
		},
		{
			name: "Secret manifest object",
			mutate: func(test *helmSnapshotPoisonCase) {
				object := helmSnapshotManagedObject("hidden", "7", helmSnapshotTestPayloadMarker)
				object.Kind = "Secret"
				object.Object["kind"] = "Secret"
				object = helmSnapshotCanonicalObject(t, object)
				test.actual = []RenderedObject{object}
			},
		},
		{
			name: "cross namespace object",
			mutate: func(test *helmSnapshotPoisonCase) {
				object := helmSnapshotManagedObject("sample-config", "7", "cross-namespace")
				object.Namespace = "other"
				object.Object["metadata"].(map[string]interface{})["namespace"] = "other"
				object = helmSnapshotCanonicalObject(t, object)
				test.actual = []RenderedObject{object}
			},
		},
		{
			name: "Helm List wrapper",
			mutate: func(test *helmSnapshotPoisonCase) {
				test.manifestOverride = `apiVersion: v1
kind: List
metadata: {name: hidden-list}
items:
- apiVersion: v1
  kind: ConfigMap
  metadata: {name: hidden, namespace: logging}
`
			},
		},
		{
			name: "CRD in regular Helm manifest",
			mutate: func(test *helmSnapshotPoisonCase) {
				object := helmSnapshotManagedObject("widgets.example.test", "7", "crd")
				object.APIVersion, object.Kind = "apiextensions.k8s.io/v1", "CustomResourceDefinition"
				object.Namespace = ""
				object.Object["apiVersion"], object.Object["kind"] = object.APIVersion, object.Kind
				delete(object.Object["metadata"].(map[string]interface{}), "namespace")
				object = helmSnapshotCanonicalObject(t, object)
				test.actual, test.expected = []RenderedObject{object}, []RenderedObject{object}
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fixture := newHelmSnapshotPoisonCase()
			test.mutate(&fixture)
			manifest := fixture.manifestOverride
			if manifest == "" {
				manifest = helmSnapshotManifest(fixture.actual...)
			}
			record := helmSnapshotReleaseRecord(
				fixture.releaseName, fixture.releaseNamespace, fixture.releaseVersion, fixture.releaseStatus, manifest,
			)
			record["config"] = map[string]interface{}{"marker": helmSnapshotTestPayloadMarker}
			reader, transferred := helmSnapshotReader(t, record, fixture.secretStatus, 4, true)
			request := helmSnapshotManagedRequest(fixture.expected)
			_, err := (HelmReleaseSnapshotVerifier{Reader: reader}).Verify(context.Background(), request)
			if !errors.Is(err, ErrHelmMutationPlanChanged) {
				t.Fatalf("poisoned snapshot was accepted: %v", err)
			}
			if err != nil && strings.Contains(err.Error(), helmSnapshotTestPayloadMarker) {
				t.Fatalf("error exposed Helm payload: %v", err)
			}
			if !allZeroBytes(transferred) {
				t.Fatal("reader-owned Helm release bytes were not wiped after rejection")
			}
		})
	}
}

func TestHelmReleaseSnapshotRejectsSizeDepthTokenAndCASViolations(t *testing.T) {
	expected := helmSnapshotManagedObject("sample-config", "7", "safe")
	baseRecord := helmSnapshotReleaseRecord("sample", "logging", 4, "deployed", helmSnapshotManifest(expected))
	tests := []struct {
		name     string
		verifier HelmReleaseSnapshotVerifier
		request  func() HelmReleaseSnapshotRequest
		record   func() map[string]interface{}
	}{
		{
			name:     "compressed limit",
			verifier: HelmReleaseSnapshotVerifier{MaxCompressedBytes: 32},
			request:  func() HelmReleaseSnapshotRequest { return helmSnapshotManagedRequest([]RenderedObject{expected}) },
			record:   func() map[string]interface{} { return cloneHelmSnapshotRecord(baseRecord) },
		},
		{
			name:     "uncompressed gzip bomb limit",
			verifier: HelmReleaseSnapshotVerifier{MaxCompressedBytes: 1 << 20, MaxUncompressedBytes: 512},
			request:  func() HelmReleaseSnapshotRequest { return helmSnapshotManagedRequest([]RenderedObject{expected}) },
			record: func() map[string]interface{} {
				record := cloneHelmSnapshotRecord(baseRecord)
				record["config"] = map[string]interface{}{"bomb": strings.Repeat("A", 4096)}
				return record
			},
		},
		{
			name:     "manifest limit",
			verifier: HelmReleaseSnapshotVerifier{MaxManifestBytes: 64},
			request:  func() HelmReleaseSnapshotRequest { return helmSnapshotManagedRequest([]RenderedObject{expected}) },
			record:   func() map[string]interface{} { return cloneHelmSnapshotRecord(baseRecord) },
		},
		{
			name:     "object limit",
			verifier: HelmReleaseSnapshotVerifier{MaxObjects: 1},
			request: func() HelmReleaseSnapshotRequest {
				second := helmSnapshotManagedObject("second", "7", "safe")
				return helmSnapshotManagedRequest([]RenderedObject{expected, second})
			},
			record: func() map[string]interface{} {
				record := cloneHelmSnapshotRecord(baseRecord)
				record["manifest"] = helmSnapshotManifest(expected, helmSnapshotManagedObject("second", "7", "safe"))
				return record
			},
		},
		{
			name:     "YAML depth limit",
			verifier: HelmReleaseSnapshotVerifier{MaxDocumentDepth: 3},
			request:  func() HelmReleaseSnapshotRequest { return helmSnapshotManagedRequest([]RenderedObject{expected}) },
			record:   func() map[string]interface{} { return cloneHelmSnapshotRecord(baseRecord) },
		},
		{
			name:     "JSON token limit",
			verifier: HelmReleaseSnapshotVerifier{MaxJSONTokens: 8},
			request:  func() HelmReleaseSnapshotRequest { return helmSnapshotManagedRequest([]RenderedObject{expected}) },
			record:   func() map[string]interface{} { return cloneHelmSnapshotRecord(baseRecord) },
		},
		{
			name:     "Secret UID CAS",
			verifier: HelmReleaseSnapshotVerifier{},
			request: func() HelmReleaseSnapshotRequest {
				request := helmSnapshotManagedRequest([]RenderedObject{expected})
				request.ExpectedSecretUID = "recreated-secret-uid"
				return request
			},
			record: func() map[string]interface{} { return cloneHelmSnapshotRecord(baseRecord) },
		},
		{
			name:     "Secret resourceVersion CAS",
			verifier: HelmReleaseSnapshotVerifier{},
			request: func() HelmReleaseSnapshotRequest {
				request := helmSnapshotManagedRequest([]RenderedObject{expected})
				request.ExpectedSecretResourceVersion = "43"
				return request
			},
			record: func() map[string]interface{} { return cloneHelmSnapshotRecord(baseRecord) },
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			reader, transferred := helmSnapshotReader(t, test.record(), "deployed", 4, true)
			verifier := test.verifier
			verifier.Reader = reader
			if _, err := verifier.Verify(context.Background(), test.request()); !errors.Is(err, ErrHelmMutationPlanChanged) {
				t.Fatalf("unsafe bounded/CAS snapshot accepted: %v", err)
			}
			if reader.calls != 0 && !allZeroBytes(transferred) {
				t.Fatal("reader-owned payload was not wiped on bounded/CAS rejection")
			}
		})
	}
}

func TestHelmReleaseSnapshotRejectsGzipMultistreamAndDuplicateReleaseJSON(t *testing.T) {
	expected := helmSnapshotManagedObject("sample-config", "7", "safe")
	manifest := helmSnapshotManifest(expected)
	valid := helmSnapshotReleaseRecord("sample", "logging", 4, "deployed", manifest)
	validJSON, err := json.Marshal(valid)
	if err != nil {
		t.Fatal(err)
	}
	duplicateNameJSON := []byte(`{"name":"sample","name":"attacker","namespace":"logging","version":4,"manifest":` +
		string(mustJSONMarshal(t, manifest)) + `,"info":{"status":"deployed"}}`)

	for _, test := range []struct {
		name string
		data []byte
	}{
		{name: "gzip multistream", data: append(helmSnapshotGzip(t, validJSON), helmSnapshotGzip(t, []byte(" "))...)},
		{name: "duplicate release JSON key", data: helmSnapshotGzip(t, duplicateNameJSON)},
	} {
		t.Run(test.name, func(t *testing.T) {
			encoded := []byte(base64.StdEncoding.EncodeToString(test.data))
			transferred := encoded
			reader := &helmSnapshotSecurityReader{secret: helmSnapshotSecret("deployed", 4, encoded)}
			_, verifyErr := (HelmReleaseSnapshotVerifier{Reader: reader}).Verify(
				context.Background(), helmSnapshotManagedRequest([]RenderedObject{expected}),
			)
			if !errors.Is(verifyErr, ErrHelmMutationPlanChanged) {
				t.Fatalf("poisoned stream accepted: %v", verifyErr)
			}
			if !allZeroBytes(transferred) {
				t.Fatal("reader-owned payload was not wiped")
			}
		})
	}
}

func TestHelmReleaseSnapshotAppliesYAMLNodeBudgetAcrossWholeManifest(t *testing.T) {
	first := helmSnapshotManagedObject("first", "7", "safe")
	second := helmSnapshotManagedObject("second", "7", "safe")
	record := helmSnapshotReleaseRecord(
		"sample", "logging", 4, "deployed", helmSnapshotManifest(first, second),
	)
	reader, transferred := helmSnapshotReader(t, record, "deployed", 4, true)
	_, err := (HelmReleaseSnapshotVerifier{
		Reader: reader,
		// Each document is below this budget, while the aggregate manifest is
		// above it.  Resetting the counter per document defeats the configured
		// structural cap and permits object-count multiplication of parser work.
		MaxYAMLNodes: 30,
	}).Verify(context.Background(), helmSnapshotManagedRequest([]RenderedObject{first, second}))
	if !errors.Is(err, ErrHelmMutationPlanChanged) {
		t.Fatalf("aggregate YAML node budget was not enforced: %v", err)
	}
	if !allZeroBytes(transferred) {
		t.Fatal("reader-owned payload was not wiped after aggregate budget rejection")
	}
}

func TestHelmReleaseSnapshotRejectsInconsistentExpectedBundleEvidence(t *testing.T) {
	actual := helmSnapshotManagedObject("sample-config", "7", "safe")
	expected := actual
	expected.Canonical = append([]byte(nil), actual.Canonical...)
	expected.Canonical[len(expected.Canonical)-2] ^= 1
	record := helmSnapshotReleaseRecord(
		"sample", "logging", 4, "deployed", helmSnapshotManifest(actual),
	)
	reader, transferred := helmSnapshotReader(t, record, "deployed", 4, true)
	_, err := (HelmReleaseSnapshotVerifier{Reader: reader}).Verify(
		context.Background(), helmSnapshotManagedRequest([]RenderedObject{expected}),
	)
	if !errors.Is(err, ErrHelmMutationPlanChanged) {
		t.Fatalf("snapshot accepted expected Object/Canonical split-brain: %v", err)
	}
	if reader.calls != 0 && !allZeroBytes(transferred) {
		t.Fatal("reader-owned payload was not wiped after expected-bundle rejection")
	}
}

func TestHelmReleaseSnapshotBindsFullLabelsAndOpaqueContent(t *testing.T) {
	expected := helmSnapshotManagedObject("sample-config", "7", "same-manifest")
	verify := func(label, value string) VerifiedHelmReleaseSnapshot {
		record := helmSnapshotReleaseRecord("sample", "logging", 4, "deployed", helmSnapshotManifest(expected))
		record["config"] = map[string]interface{}{"opaque": value}
		reader, _ := helmSnapshotReader(t, record, "deployed", 4, true)
		reader.secret.Labels["audit.opshub.io/evidence"] = label
		snapshot, err := (HelmReleaseSnapshotVerifier{Reader: reader}).Verify(
			context.Background(), helmSnapshotManagedRequest([]RenderedObject{expected}),
		)
		if err != nil {
			t.Fatal(err)
		}
		return snapshot
	}
	first := verify("a", "opaque-a")
	labelChanged := verify("b", "opaque-a")
	contentChanged := verify("a", "opaque-b")
	if first.LabelsDigest == labelChanged.LabelsDigest || first.StorageBaselineHash == labelChanged.StorageBaselineHash {
		t.Fatal("storage baseline did not bind the complete sanitized label set")
	}
	if first.ContentDigest == contentChanged.ContentDigest || first.StorageBaselineHash == contentChanged.StorageBaselineHash {
		t.Fatal("storage baseline did not bind opaque decoded release content")
	}
	if first.ManifestDigest != contentChanged.ManifestDigest {
		t.Fatal("values-only change unexpectedly altered manifest digest")
	}
}

func TestHelmReleaseSnapshotLegacyModeAcceptsTransportOnlyHelmMetadataAbsence(t *testing.T) {
	// The post-rendered manifest stored in the Helm Secret contains OpsHub's
	// annotations. Helm ownership metadata is added later by the guarded wire
	// transport and therefore exists only on the live resource.
	stored := helmSnapshotManagedObject("legacy-config", "1", "legacy")
	expected := helmSnapshotManagedObject("legacy-config", "1", "legacy")
	reader, _ := helmSnapshotReader(t,
		helmSnapshotReleaseRecord("sample", "logging", 4, "deployed", helmSnapshotManifest(stored)),
		"deployed", 4, true,
	)
	request := HelmReleaseSnapshotRequest{
		Namespace: "logging", ReleaseName: "sample", Revision: 4,
		InstallationUID: helmSnapshotTestInstallationUID, OwnershipEpoch: 8,
		ExpectedBundle:  RenderedBundle{RendererVersion: RendererVersion, Regular: []RenderedObject{expected}},
		LegacyOwnership: true,
	}
	if _, err := (HelmReleaseSnapshotVerifier{Reader: reader}).Verify(context.Background(), request); err != nil {
		t.Fatalf("exact legacy stored manifest without transport-only metadata rejected: %v", err)
	}

	// The only normalization is removal of the two OpsHub annotations. Every
	// other immutable stored-manifest field remains an exact comparison.
	drifted := helmSnapshotManagedObject("legacy-config", "1", "changed")
	reader, transferred := helmSnapshotReader(t,
		helmSnapshotReleaseRecord("sample", "logging", 4, "deployed", helmSnapshotManifest(drifted)),
		"deployed", 4, true,
	)
	if _, err := (HelmReleaseSnapshotVerifier{Reader: reader}).Verify(context.Background(), request); !errors.Is(err, ErrHelmMutationPlanChanged) {
		t.Fatalf("drifted legacy stored manifest accepted: %v", err)
	}
	if !allZeroBytes(transferred) {
		t.Fatal("legacy drift rejection did not wipe reader-owned payload")
	}
}

func TestHelmReleaseSnapshotLegacyModeRejectsConflictingStoredHelmMetadata(t *testing.T) {
	valid := helmSnapshotLegacyObject("sample", "logging")
	expected := helmSnapshotWithOpsHubOwnership(valid, "8")
	request := HelmReleaseSnapshotRequest{
		Namespace: "logging", ReleaseName: "sample", Revision: 4,
		InstallationUID: helmSnapshotTestInstallationUID, OwnershipEpoch: 8,
		ExpectedBundle:  RenderedBundle{RendererVersion: RendererVersion, Regular: []RenderedObject{expected}},
		LegacyOwnership: true,
	}

	// Even if poisoned inventory were supplied by a caller, legacy mode itself
	// must never accept stored metadata that contradicts the release Secret.
	wrong := helmSnapshotLegacyObject("other", "logging")
	wrongExpected := helmSnapshotWithOpsHubOwnership(wrong, "8")
	reader, transferred := helmSnapshotReader(t,
		helmSnapshotReleaseRecord("sample", "logging", 4, "deployed", helmSnapshotManifest(wrong)),
		"deployed", 4, true,
	)
	request.ExpectedBundle.Regular = []RenderedObject{wrongExpected}
	if _, err := (HelmReleaseSnapshotVerifier{Reader: reader}).Verify(context.Background(), request); !errors.Is(err, ErrHelmMutationPlanChanged) {
		t.Fatalf("foreign legacy Helm ownership accepted: %v", err)
	}
	if !allZeroBytes(transferred) {
		t.Fatal("legacy rejection did not wipe reader-owned payload")
	}
}

func TestKubernetesHelmReleaseSecretReaderRejectsExtraSecretMaterial(t *testing.T) {
	inner := []byte(base64.StdEncoding.EncodeToString([]byte(`{"name":"sample"}`)))
	outer := base64.StdEncoding.EncodeToString(inner)
	base := func() *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]interface{}{
			"apiVersion": "v1", "kind": "Secret", "type": "helm.sh/release.v1",
			"metadata": map[string]interface{}{
				"name": "sh.helm.release.v1.sample.v4", "namespace": "logging",
				"uid": "release-secret-uid", "resourceVersion": "42",
				"labels": map[string]interface{}{"owner": "helm", "name": "sample", "status": "deployed", "version": "4"},
			},
			"data": map[string]interface{}{"release": outer},
		}}
	}
	for _, test := range []struct {
		name   string
		mutate func(*unstructured.Unstructured)
	}{
		{name: "extra data key", mutate: func(secret *unstructured.Unstructured) {
			secret.Object["data"].(map[string]interface{})["hidden"] = base64.StdEncoding.EncodeToString([]byte(helmSnapshotTestPayloadMarker))
		}},
		{name: "stringData present", mutate: func(secret *unstructured.Unstructured) {
			secret.Object["stringData"] = map[string]interface{}{"hidden": helmSnapshotTestPayloadMarker}
		}},
		{name: "wrong kind", mutate: func(secret *unstructured.Unstructured) { secret.Object["kind"] = "ConfigMap" }},
		{name: "unsafe UID", mutate: func(secret *unstructured.Unstructured) {
			secret.Object["metadata"].(map[string]interface{})["uid"] = "uid\n" + helmSnapshotTestPayloadMarker
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			secret := base()
			test.mutate(secret)
			client := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), secret)
			adapter := &KubernetesPreflightRuntime{dynamic: client}
			_, err := adapter.ReadHelmReleaseSecret(context.Background(), "logging", "sh.helm.release.v1.sample.v4")
			if !errors.Is(err, ErrHelmMutationPlanChanged) {
				t.Fatalf("unsafe Kubernetes Helm Secret accepted: %v", err)
			}
			if err != nil && strings.Contains(err.Error(), helmSnapshotTestPayloadMarker) {
				t.Fatalf("adapter error exposed Secret material: %v", err)
			}
		})
	}

	client := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), base())
	adapter := &KubernetesPreflightRuntime{dynamic: client}
	secret, err := adapter.ReadHelmReleaseSecret(context.Background(), "logging", "sh.helm.release.v1.sample.v4")
	if err != nil {
		t.Fatal(err)
	}
	defer zeroBytes(secret.ReleaseData)
	if !bytes.Equal(secret.ReleaseData, inner) {
		t.Fatal("Kubernetes data base64 layer was not decoded exactly once")
	}
}

type helmSnapshotPoisonCase struct {
	actual           []RenderedObject
	expected         []RenderedObject
	releaseName      string
	releaseNamespace string
	releaseVersion   int
	releaseStatus    string
	secretStatus     string
	manifestOverride string
}

func newHelmSnapshotPoisonCase() helmSnapshotPoisonCase {
	return helmSnapshotPoisonCase{
		actual:           []RenderedObject{helmSnapshotManagedObject("sample-config", "7", "safe")},
		expected:         []RenderedObject{helmSnapshotManagedObject("sample-config", "7", "safe")},
		releaseName:      "sample",
		releaseNamespace: "logging",
		releaseVersion:   4,
		releaseStatus:    "deployed",
		secretStatus:     "deployed",
	}
}

func helmSnapshotManagedRequest(expected []RenderedObject) HelmReleaseSnapshotRequest {
	return HelmReleaseSnapshotRequest{
		Namespace: "logging", ReleaseName: "sample", Revision: 4,
		InstallationUID: helmSnapshotTestInstallationUID, OwnershipEpoch: 7,
		ExpectedBundle:    RenderedBundle{RendererVersion: RendererVersion, Regular: expected},
		ExpectedSecretUID: "release-secret-uid", ExpectedSecretResourceVersion: "42",
	}
}

func helmSnapshotManagedObject(name, epoch, value string) RenderedObject {
	object := RenderedObject{
		Source: "snapshot-test", APIVersion: "v1", Kind: "ConfigMap", Namespace: "logging", Name: name,
		Object: map[string]interface{}{
			"apiVersion": "v1",
			"kind":       "ConfigMap",
			"metadata": map[string]interface{}{
				"name": name, "namespace": "logging",
				"annotations": map[string]interface{}{
					AnnotationInstallationUID: helmSnapshotTestInstallationUID,
					AnnotationOwnershipEpoch:  epoch,
				},
			},
			"data": map[string]interface{}{"value": value},
		},
	}
	return helmSnapshotCanonicalObject(nil, object)
}

func helmSnapshotLegacyObject(releaseName, namespace string) RenderedObject {
	object := RenderedObject{
		Source: "snapshot-test", APIVersion: "v1", Kind: "ConfigMap", Namespace: "logging", Name: "legacy-config",
		Object: map[string]interface{}{
			"apiVersion": "v1",
			"kind":       "ConfigMap",
			"metadata": map[string]interface{}{
				"name": "legacy-config", "namespace": "logging",
				"labels": map[string]interface{}{"app.kubernetes.io/managed-by": "Helm"},
				"annotations": map[string]interface{}{
					"meta.helm.sh/release-name":      releaseName,
					"meta.helm.sh/release-namespace": namespace,
				},
			},
			"data": map[string]interface{}{"value": "legacy"},
		},
	}
	return helmSnapshotCanonicalObject(nil, object)
}

func helmSnapshotWithOpsHubOwnership(source RenderedObject, epoch string) RenderedObject {
	copy := deepCopyJSONMap(source.Object)
	annotations := copy["metadata"].(map[string]interface{})["annotations"].(map[string]interface{})
	annotations[AnnotationInstallationUID] = helmSnapshotTestInstallationUID
	annotations[AnnotationOwnershipEpoch] = epoch
	source.Object = copy
	return helmSnapshotCanonicalObject(nil, source)
}

func helmSnapshotCanonicalObject(t *testing.T, object RenderedObject) RenderedObject {
	encoded, err := json.Marshal(object.Object)
	if err != nil {
		if t != nil {
			t.Fatal(err)
		}
		panic(err)
	}
	object.Canonical = encoded
	return object
}

func helmSnapshotManifest(objects ...RenderedObject) string {
	var result strings.Builder
	for _, object := range objects {
		result.WriteString("---\n")
		result.Write(object.Canonical)
		result.WriteByte('\n')
	}
	return result.String()
}

func helmSnapshotReleaseRecord(name, namespace string, revision int, status, manifest string) map[string]interface{} {
	return map[string]interface{}{
		"name": name, "namespace": namespace, "version": revision, "manifest": manifest,
		"info": map[string]interface{}{"status": status},
	}
}

func cloneHelmSnapshotRecord(source map[string]interface{}) map[string]interface{} {
	encoded, err := json.Marshal(source)
	if err != nil {
		panic(err)
	}
	var result map[string]interface{}
	if err := json.Unmarshal(encoded, &result); err != nil {
		panic(err)
	}
	return result
}

func helmSnapshotReader(
	t *testing.T,
	record map[string]interface{},
	status string,
	revision uint32,
	compressed bool,
) (*helmSnapshotSecurityReader, []byte) {
	t.Helper()
	raw := mustJSONMarshal(t, record)
	if compressed {
		raw = helmSnapshotGzip(t, raw)
	}
	encoded := []byte(base64.StdEncoding.EncodeToString(raw))
	return &helmSnapshotSecurityReader{secret: helmSnapshotSecret(status, revision, encoded)}, encoded
}

func helmSnapshotSecret(status string, revision uint32, releaseData []byte) HelmReleaseSecret {
	return HelmReleaseSecret{
		Name: "sh.helm.release.v1.sample.v4", Namespace: "logging", UID: "release-secret-uid", ResourceVersion: "42",
		Type: "helm.sh/release.v1",
		Labels: map[string]string{
			"owner": "helm", "name": "sample", "status": status, "version": fmt.Sprint(revision),
		},
		ReleaseData: releaseData,
	}
}

func helmSnapshotGzip(t *testing.T, raw []byte) []byte {
	t.Helper()
	var output bytes.Buffer
	writer := gzip.NewWriter(&output)
	if _, err := writer.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

func mustJSONMarshal(t *testing.T, value interface{}) []byte {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}

func allZeroBytes(value []byte) bool {
	for _, character := range value {
		if character != 0 {
			return false
		}
	}
	return true
}
