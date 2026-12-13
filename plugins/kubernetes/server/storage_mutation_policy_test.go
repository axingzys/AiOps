package server

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestStorageMutationRejectsReplacedAndStaleObject(t *testing.T) {
	live := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "data", Namespace: "prod", UID: "new", ResourceVersion: "20"}}
	for _, m := range []metav1.ObjectMeta{
		{Name: "data", Namespace: "prod", UID: "old", ResourceVersion: "20"},
		{Name: "data", Namespace: "prod", UID: "new", ResourceVersion: "19"},
		{Name: "other", Namespace: "prod", UID: "new", ResourceVersion: "20"},
		{Name: "data", Namespace: "other", UID: "new", ResourceVersion: "20"},
		{Name: "data", Namespace: "prod", ResourceVersion: "20"},
	} {
		if validateStorageMutationIdentity(&corev1.PersistentVolumeClaim{ObjectMeta: m}, live, "prod", "data") == nil {
			t.Fatalf("accepted stale/mismatched target: %+v", m)
		}
	}
	if err := validateStorageMutationIdentity(live.DeepCopy(), live, "prod", "data"); err != nil {
		t.Fatal(err)
	}
}

func TestStorageDeleteRequiresUIDAndVersionPreconditions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, query := range []string{"", "?uid=old", "?resourceVersion=10"} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("DELETE", "/data"+query, nil)
		if _, ok := storageDeleteOptions(c); ok {
			t.Fatalf("accepted incomplete identity %q", query)
		}
	}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("DELETE", "/data?uid=original&resourceVersion=10", nil)
	o, ok := storageDeleteOptions(c)
	if !ok || string(*o.Preconditions.UID) != "original" || *o.Preconditions.ResourceVersion != "10" {
		t.Fatalf("missing original preconditions: %+v", o)
	}
}

func TestStorageYAMLContainsUIDAndVersionAtomicTests(t *testing.T) {
	target := ResourceYAMLTarget{ClusterID: 1, Version: "v1", APIVersion: "v1", Resource: "persistentvolumeclaims", Kind: "PersistentVolumeClaim", Namespace: "prod", Namespaced: true, Name: "data", UID: "original", ResourceVersion: "10"}
	live := &unstructured.Unstructured{Object: map[string]interface{}{"apiVersion": "v1", "kind": "PersistentVolumeClaim", "metadata": map[string]interface{}{"name": "data", "namespace": "prod", "uid": "original", "resourceVersion": "10"}, "spec": map[string]interface{}{"resources": map[string]interface{}{"requests": map[string]interface{}{"storage": "10Gi"}}}}}
	_, desc, e := validateResourceYAMLTarget(target)
	if e != nil {
		t.Fatal(e)
	}
	patch, e := buildResourceYAMLJSONPatchData(target, desc, live, "apiVersion: v1\nkind: PersistentVolumeClaim\nmetadata:\n  name: data\n  namespace: prod\nspec:\n  resources:\n    requests:\n      storage: 20Gi\n")
	if e != nil {
		t.Fatal(e)
	}
	var ops []map[string]interface{}
	if e = json.Unmarshal(patch, &ops); e != nil {
		t.Fatal(e)
	}
	if len(ops) < 3 || ops[0]["path"] != "/metadata/resourceVersion" || ops[1]["path"] != "/metadata/uid" || ops[1]["value"] != "original" {
		t.Fatalf("patch can hit replacement: %s", patch)
	}
}
