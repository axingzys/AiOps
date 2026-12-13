package server

import (
	"encoding/json"
	"strings"
	"testing"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestSecretEditPreservesRedactedDataAndAnnotations(t *testing.T) {
	live := &v1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "s", Namespace: "ns", UID: "uid", ResourceVersion: "3", Annotations: map[string]string{"kubectl.kubernetes.io/last-applied-configuration": "PRIVATE-MANIFEST"}}, Data: map[string][]byte{"config.json": []byte("PRIVATE-VALUE")}}
	desired := cleanSecretForYAML(live)
	encoded, _ := json.Marshal(desired)
	if strings.Contains(string(encoded), "PRIVATE") {
		t.Fatalf("secret leaked: %s", encoded)
	}
	if err := prepareSecretMergePatch(live, desired); err != nil {
		t.Fatal(err)
	}
	if desired["data"].(map[string]interface{})["config.json"] != "UFJJVkFURS1WQUxVRQ==" {
		t.Fatal("original data not preserved")
	}
	if live.Annotations["kubectl.kubernetes.io/last-applied-configuration"] != "PRIVATE-MANIFEST" {
		t.Fatal("read mutated original")
	}
	if desired["metadata"].(map[string]interface{})["resourceVersion"] != "3" {
		t.Fatal("concurrency precondition lost")
	}
}

func TestSecretEditRejectsStaleIdentityAndNewPlaceholder(t *testing.T) {
	live := &v1.Secret{ObjectMeta: metav1.ObjectMeta{UID: "uid", ResourceVersion: "3"}}
	desired := cleanSecretForYAML(live)
	desired["metadata"].(map[string]interface{})["resourceVersion"] = "2"
	if prepareSecretMergePatch(live, desired) == nil {
		t.Fatal("stale edit accepted")
	}
	desired = cleanSecretForYAML(live)
	desired["data"].(map[string]interface{})["new-key"] = resourceYAMLRedactedValue
	if prepareSecretMergePatch(live, desired) == nil {
		t.Fatal("new placeholder accepted")
	}
}

func TestSecretStringDataPlaceholderAndExplicitDeletion(t *testing.T) {
	live := map[string]interface{}{"data": map[string]interface{}{"a": "dmFsdWU="}}
	desired := map[string]interface{}{"stringData": map[string]interface{}{"a": resourceYAMLRedactedValue}, "data": map[string]interface{}{"old": nil}}
	if err := mergeResourceYAMLRedactedSecretValues(live, desired); err != nil {
		t.Fatal(err)
	}
	if desired["stringData"].(map[string]interface{})["a"] != "value" {
		t.Fatal("stringData corrupted")
	}
	if desired["data"].(map[string]interface{})["old"] != nil {
		t.Fatal("deletion lost")
	}
}
