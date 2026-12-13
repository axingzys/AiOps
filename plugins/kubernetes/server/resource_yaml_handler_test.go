package server

import (
	"encoding/json"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestValidateResourceYAMLTarget(t *testing.T) {
	target, desc, err := validateResourceYAMLTarget(ResourceYAMLTarget{
		ClusterID:  1,
		APIVersion: "v1",
		Resource:   "configmaps",
		Kind:       "ConfigMap",
		Name:       "demo",
		Namespace:  "default",
		Namespaced: true,
	})
	if err != nil {
		t.Fatalf("validate target failed: %v", err)
	}
	if target.APIGroup != "" || target.Version != "v1" || desc.Resource != "configmaps" {
		t.Fatalf("unexpected normalized target=%+v desc=%+v", target, desc)
	}
}

func TestValidateResourceYAMLTargetRejectsUnknownAllowlist(t *testing.T) {
	_, _, err := validateResourceYAMLTarget(ResourceYAMLTarget{
		ClusterID:  1,
		APIVersion: "example.com/v1",
		Resource:   "widgets",
		Kind:       "Widget",
		Name:       "demo",
		Namespaced: false,
	})
	if err == nil || !strings.Contains(err.Error(), "allowlist") {
		t.Fatalf("expected allowlist rejection, got %v", err)
	}
}

func TestValidateResourceYAMLTargetSupportsNode(t *testing.T) {
	target, desc, err := validateResourceYAMLTarget(ResourceYAMLTarget{
		ClusterID:  1,
		APIVersion: "v1",
		Resource:   "nodes",
		Kind:       "Node",
		Name:       "k8s-node-01",
		Namespaced: false,
	})
	if err != nil {
		t.Fatalf("validate node target failed: %v", err)
	}
	if target.Namespace != "" || desc.Resource != "nodes" || desc.Namespaced {
		t.Fatalf("unexpected node target=%+v desc=%+v", target, desc)
	}
}

func TestParseResourceYAMLDocumentRejectsInvalidAndMultiDocument(t *testing.T) {
	if _, err := parseResourceYAMLDocument("apiVersion: v1\nkind: ConfigMap\nmetadata: ["); err == nil {
		t.Fatal("expected invalid YAML to be rejected")
	}

	_, err := parseResourceYAMLDocument(`apiVersion: v1
kind: ConfigMap
metadata:
  name: demo
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: demo-2
`)
	if err == nil || !strings.Contains(err.Error(), "多文档") {
		t.Fatalf("expected multi-document rejection, got %v", err)
	}
}

func TestBuildResourceYAMLJSONPatchDataRejectsIdentityMismatch(t *testing.T) {
	live := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "v1",
		"kind":       "ConfigMap",
		"metadata": map[string]interface{}{
			"name":            "demo",
			"namespace":       "default",
			"resourceVersion": "10",
		},
	}}
	target := ResourceYAMLTarget{
		ClusterID:       1,
		APIVersion:      "v1",
		Version:         "v1",
		Resource:        "configmaps",
		Kind:            "ConfigMap",
		Name:            "demo",
		Namespace:       "default",
		Namespaced:      true,
		ResourceVersion: "10",
	}

	_, err := buildResourceYAMLJSONPatchData(target, ResourceYAMLDescriptor{Version: "v1", Resource: "configmaps", Kind: "ConfigMap", Namespaced: true}, live, `apiVersion: v1
kind: Secret
metadata:
  name: demo
  namespace: default
`)
	if err == nil || !strings.Contains(err.Error(), "kind") {
		t.Fatalf("expected kind mismatch rejection, got %v", err)
	}

	_, err = buildResourceYAMLJSONPatchData(target, ResourceYAMLDescriptor{Version: "v1", Resource: "configmaps", Kind: "ConfigMap", Namespaced: true}, live, `apiVersion: v1
kind: ConfigMap
metadata:
  name: demo
  namespace: other
`)
	if err == nil || !strings.Contains(err.Error(), "metadata.namespace") {
		t.Fatalf("expected namespace mismatch rejection, got %v", err)
	}
}

func TestValidateResourceYAMLLiveIdentityRejectsUIDAndVersionMismatch(t *testing.T) {
	live := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "v1",
		"kind":       "ConfigMap",
		"metadata": map[string]interface{}{
			"name":            "demo",
			"namespace":       "default",
			"uid":             "live-uid",
			"resourceVersion": "20",
		},
	}}

	err := validateResourceYAMLLiveIdentity(ResourceYAMLTarget{UID: "opened-uid", ResourceVersion: "20"}, live, true)
	if err == nil || !strings.Contains(err.Error(), "UID") {
		t.Fatalf("expected UID mismatch rejection, got %v", err)
	}

	err = validateResourceYAMLLiveIdentity(ResourceYAMLTarget{UID: "live-uid", ResourceVersion: "10"}, live, true)
	if err == nil || !strings.Contains(err.Error(), "resourceVersion") {
		t.Fatalf("expected resourceVersion conflict, got %v", err)
	}
}

func TestBuildResourceYAMLJSONPatchDataAddsResourceVersionTest(t *testing.T) {
	live := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "v1",
		"kind":       "ConfigMap",
		"metadata": map[string]interface{}{
			"name":            "demo",
			"namespace":       "default",
			"uid":             "uid-1",
			"resourceVersion": "10",
		},
		"data": map[string]interface{}{"app.conf": "old"},
	}}
	target := ResourceYAMLTarget{
		ClusterID:       1,
		APIVersion:      "v1",
		Version:         "v1",
		Resource:        "configmaps",
		Kind:            "ConfigMap",
		Name:            "demo",
		Namespace:       "default",
		Namespaced:      true,
		UID:             "uid-1",
		ResourceVersion: "10",
	}

	patchData, err := buildResourceYAMLJSONPatchData(target, ResourceYAMLDescriptor{Version: "v1", Resource: "configmaps", Kind: "ConfigMap", Namespaced: true}, live, `apiVersion: v1
kind: ConfigMap
metadata:
  name: demo
  namespace: default
data:
  app.conf: new
`)
	if err != nil {
		t.Fatalf("build patch failed: %v", err)
	}

	var ops []map[string]interface{}
	if err := json.Unmarshal(patchData, &ops); err != nil {
		t.Fatalf("unmarshal patch failed: %v", err)
	}
	if len(ops) < 2 {
		t.Fatalf("expected resourceVersion test and data replace ops, got %v", ops)
	}
	if ops[0]["op"] != "test" || ops[0]["path"] != "/metadata/resourceVersion" || ops[0]["value"] != "10" {
		t.Fatalf("first op must be resourceVersion test, got %#v", ops[0])
	}
}

func TestSubmittedSecretSnapshotRedactsValues(t *testing.T) {
	snapshot := submittedResourceYAMLSnapshot(`apiVersion: v1
kind: Secret
metadata:
  name: demo
  namespace: default
data:
  password: b2xk
stringData:
  token: plain
`, ResourceYAMLDescriptor{Kind: "Secret", Sensitive: true})
	if !snapshot.Redacted {
		t.Fatal("expected secret snapshot to be marked redacted")
	}
	if strings.Contains(snapshot.YAML, "b2xk") || strings.Contains(snapshot.YAML, "plain") {
		t.Fatalf("secret snapshot leaked value: %s", snapshot.YAML)
	}
	if !strings.Contains(snapshot.YAML, resourceYAMLRedactedValue) {
		t.Fatalf("secret snapshot should contain redacted placeholder: %s", snapshot.YAML)
	}
}

func TestSecretRedactedPlaceholderKeepsLiveValue(t *testing.T) {
	live := map[string]interface{}{
		"apiVersion": "v1",
		"kind":       "Secret",
		"metadata": map[string]interface{}{
			"name":      "demo",
			"namespace": "default",
		},
		"data": map[string]interface{}{"password": "b2xk", "token": "dG9rZW4="},
	}
	desired := map[string]interface{}{
		"apiVersion": "v1",
		"kind":       "Secret",
		"metadata": map[string]interface{}{
			"name":      "demo",
			"namespace": "default",
		},
		"data": map[string]interface{}{"password": resourceYAMLRedactedValue, "token": "bmV3"},
	}

	mergeResourceYAMLRedactedSecretValues(live, desired)
	data := desired["data"].(map[string]interface{})
	if data["password"] != "b2xk" {
		t.Fatalf("redacted placeholder should keep live value, got %v", data["password"])
	}
	if data["token"] != "bmV3" {
		t.Fatalf("non-placeholder value should stay changed, got %v", data["token"])
	}
}

func TestResourceYAMLWarningCollectorDeduplicates(t *testing.T) {
	collector := newResourceYAMLWarningCollector()
	collector.HandleWarningHeader(299, "kube-apiserver", "field is deprecated")
	collector.HandleWarningHeader(299, "kube-apiserver", "field is deprecated")
	collector.HandleWarningHeader(299, "kube-apiserver", "another warning")

	warnings := collector.List()
	if len(warnings) != 2 {
		t.Fatalf("expected two unique warnings, got %v", warnings)
	}
}
