package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/rest"
)

func TestResourceSearchNeverIndexesBodiesOrAnnotations(t *testing.T) {
	obj := unstructured.Unstructured{Object: map[string]interface{}{"apiVersion": "v1", "kind": "Pod", "metadata": map[string]interface{}{"name": "web", "namespace": "ns", "uid": "original", "resourceVersion": "5", "annotations": map[string]interface{}{"config": "PRIVATE"}}, "spec": map[string]interface{}{"env": "PRIVATE"}, "status": map[string]interface{}{"phase": "Running"}}}
	client := fake.NewSimpleDynamicClient(runtime.NewScheme(), &obj)
	rows, truncated, err := listSearchScope(context.Background(), client, 1, searchResourceTypes[2], "ns", "web", "", 500)
	if err != nil || truncated || len(rows) != 1 {
		t.Fatalf("rows=%v truncated=%v err=%v", rows, truncated, err)
	}
	encoded, _ := json.Marshal(rows)
	if strings.Contains(string(encoded), "PRIVATE") || strings.Contains(string(encoded), "annotations") {
		t.Fatalf("sensitive body indexed: %s", encoded)
	}
	if rows[0].Ref.UID != "original" || rows[0].Ref.ResourceVersion != "5" {
		t.Fatal("object identity missing")
	}
}

func TestResourceSearchSecretMetadataOnlyAndHealthFilter(t *testing.T) {
	secretKind, ok := findSearchResourceType("Secret")
	if !ok || secretKind.Streamable {
		t.Fatalf("Secret must exist and never be streamable: %+v", secretKind)
	}
	secretObj := unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "v1",
		"kind":       "Secret",
		"type":       "Opaque",
		"metadata": map[string]interface{}{
			"name":            "db-creds",
			"namespace":       "ns",
			"uid":             "sec-1",
			"resourceVersion": "9",
			"annotations":     map[string]interface{}{"note": "TOPSECRET_ANN"},
		},
		"data": map[string]interface{}{"SECRET_KEY_NAME": "U0VDUkVUX1ZBTFVFA=="},
	}}
	crashingPod := unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "v1",
		"kind":       "Pod",
		"metadata":   map[string]interface{}{"name": "bad-pod", "namespace": "ns", "uid": "p-bad", "resourceVersion": "11"},
		"spec":       map[string]interface{}{"nodeName": "node-1"},
		"status": map[string]interface{}{
			"phase": "Running",
			"podIP": "10.244.1.9",
			"containerStatuses": []interface{}{
				map[string]interface{}{
					"name":         "app",
					"ready":        false,
					"restartCount": int64(5),
					"state": map[string]interface{}{
						"waiting": map[string]interface{}{"reason": "CrashLoopBackOff"},
					},
				},
			},
		},
	}}
	healthyPod := unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "v1",
		"kind":       "Pod",
		"metadata":   map[string]interface{}{"name": "ok-pod", "namespace": "ns", "uid": "p-ok", "resourceVersion": "12"},
		"status":     map[string]interface{}{"phase": "Running", "podIP": "10.244.1.10"},
	}}
	client := fake.NewSimpleDynamicClient(runtime.NewScheme(), &secretObj, &crashingPod, &healthyPod)
	secretRows, _, err := listSearchScope(context.Background(), client, 1, secretKind, "ns", "", "", 500)
	if err != nil || len(secretRows) != 1 {
		t.Fatalf("secret rows=%v err=%v", secretRows, err)
	}
	rawSecret, _ := json.Marshal(secretRows)
	for _, forbidden := range []string{"TOPSECRET_ANN", "SECRET_KEY_NAME", "U0VDUkVUX1ZBTFVFA"} {
		if strings.Contains(string(rawSecret), forbidden) {
			t.Fatalf("secret leaked sensitive metadata or value: %s", rawSecret)
		}
	}
	yamlOut, redacted, err := buildSanitizedInspectYAML("Secret", secretObj)
	if err != nil || !redacted || strings.Contains(yamlOut, "U0VDUkVUX1ZBTFVFA") || strings.Contains(yamlOut, "TOPSECRET_ANN") {
		t.Fatalf("inspect YAML leaked secret content: redacted=%v yaml=%s err=%v", redacted, yamlOut, err)
	}

	podKind, _ := findSearchResourceType("Pod")
	abnormalRows, _, err := listSearchScopeWithHealth(context.Background(), client, 1, podKind, "ns", "10.244.1.9", "", "abnormal", 500)
	if err != nil || len(abnormalRows) != 1 || abnormalRows[0].Ref.Name != "bad-pod" || abnormalRows[0].Status != "CrashLoopBackOff" {
		t.Fatalf("expected abnormal pod matched by IP and health filter, got %+v err=%v", abnormalRows, err)
	}
	_ = corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "compile-check"}}
}

func TestResourceSearchCursorRejectsOtherUserAndExpiredSnapshot(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name string
		user uint
		age  time.Duration
	}{{"other user", 9, 0}, {"expired", 7, 3 * time.Minute}} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Set("user_id", tc.user)
			c.Request = httptest.NewRequest("GET", "/resources/search?cursor=token:0", nil)
			h := &resourceSearchHandler{snapshots: map[string]*resourceSearchSnapshot{"token": {UserID: 7, Filter: resourceSearchFilter(c), CreatedAt: time.Now().Add(-tc.age)}}}
			h.Search(c)
			if w.Code != 410 {
				t.Fatalf("cursor accepted: %d", w.Code)
			}
		})
	}
}

func TestResourceSearchCursorRechecksKubernetesRBAC(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"apiVersion":"authorization.k8s.io/v1","kind":"SelfSubjectAccessReview","status":{"allowed":false}}`))
	}))
	defer api.Close()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set("user_id", uint(7))
	c.Request = httptest.NewRequest("GET", "/resources/search?cursor=token:0", nil)
	h := &resourceSearchHandler{configForUser: func(context.Context, uint, uint) (*rest.Config, error) { return &rest.Config{Host: api.URL}, nil }, snapshots: map[string]*resourceSearchSnapshot{"token": {UserID: 7, Filter: resourceSearchFilter(c), CreatedAt: time.Now(), Scopes: []resourceSearchScope{{1, schema.GroupVersionResource{Version: "v1", Resource: "pods"}, "ns", true}}}}}
	h.Search(c)
	if w.Code != 403 {
		t.Fatalf("revoked cursor accepted: %d %s", w.Code, w.Body.String())
	}
	if _, ok := h.snapshots["token"]; ok {
		t.Fatal("revoked snapshot retained")
	}
}
