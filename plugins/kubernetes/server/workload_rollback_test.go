package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func rollbackFixtures() (*appsv1.Deployment, *appsv1.ReplicaSet) {
	replicas := int32(2)
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "api", Namespace: "prod", UID: "current-owner", ResourceVersion: "12"},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"service": "billing"}},
			Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"service": "billing"}}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "api", Image: "app:new"}}}},
		},
	}
	replicaSet := &appsv1.ReplicaSet{
		ObjectMeta: metav1.ObjectMeta{
			Name: "api-old", Namespace: "prod", UID: "revision-object",
			Labels:          map[string]string{"service": "billing"},
			Annotations:     map[string]string{deploymentRevisionAnnotation: "2"},
			OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(deployment, appsv1.SchemeGroupVersion.WithKind("Deployment"))},
		},
		Spec: appsv1.ReplicaSetSpec{Template: corev1.PodTemplateSpec{
			ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"service": "billing", appsv1.DefaultDeploymentUniqueLabelKey: "old-hash"}},
			Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "api", Image: "app:old"}}},
		}},
	}
	return deployment, replicaSet
}

func TestDeploymentRollbackUsesOwnerUIDAndRealSelector(t *testing.T) {
	deployment, own := rollbackFixtures()
	other := own.DeepCopy()
	other.Name = "unrelated"
	other.OwnerReferences[0].UID = "another-deployment"
	other.Spec.Template.Spec.Containers[0].Image = "wrong:revision"
	stale := own.DeepCopy()
	stale.Name = "same-name-old-owner"
	stale.OwnerReferences[0].UID = "deleted-owner"
	nonController := own.DeepCopy()
	nonController.Name = "non-controller-owner"
	no := false
	nonController.OwnerReferences[0].Controller = &no
	client := fake.NewSimpleClientset(deployment, own, other, stale, nonController)

	listed, err := listOwnedDeploymentReplicaSets(context.Background(), client, deployment)
	if err != nil || len(listed) != 1 || listed[0].Name != own.Name {
		t.Fatalf("owned revisions = %#v, error = %v", listed, err)
	}
	updated, err := submitDeploymentRollback(context.Background(), client, "prod", "api", "2", deployment.UID, "12")
	if err != nil {
		t.Fatal(err)
	}
	if updated.Spec.Template.Spec.Containers[0].Image != "app:old" {
		t.Fatal("rollback selected another owner's revision")
	}
	if _, found := updated.Spec.Template.Labels[appsv1.DefaultDeploymentUniqueLabelKey]; found {
		t.Fatal("ReplicaSet hash must not be copied into Deployment template")
	}
	if updated.UID != deployment.UID || updated.ResourceVersion != "12" || *updated.Spec.Replicas != 2 {
		t.Fatal("rollback must retain target identity, concurrency baseline and replica count")
	}
	stored, _ := client.AppsV1().ReplicaSets("prod").Get(context.Background(), own.Name, metav1.GetOptions{})
	if stored.Spec.Template.Labels[appsv1.DefaultDeploymentUniqueLabelKey] != "old-hash" {
		t.Fatal("history template was mutated")
	}
}

func TestDeploymentRollbackRejectsUnsafeTargetsBeforeMutation(t *testing.T) {
	cases := []struct {
		name    string
		prepare func(*appsv1.Deployment, *appsv1.ReplicaSet)
		uid     types.UID
		version string
		missing bool
	}{
		{name: "rebuilt deployment", uid: "old-owner", version: "12"},
		{name: "concurrent update", uid: "current-owner", version: "11"},
		{name: "paused", prepare: func(d *appsv1.Deployment, _ *appsv1.ReplicaSet) { d.Spec.Paused = true }},
		{name: "foreign owner", prepare: func(_ *appsv1.Deployment, rs *appsv1.ReplicaSet) { rs.OwnerReferences[0].UID = "foreign" }, missing: true},
		{name: "different namespace", prepare: func(_ *appsv1.Deployment, rs *appsv1.ReplicaSet) { rs.Namespace = "other" }, missing: true},
		{name: "selector mismatch", prepare: func(_ *appsv1.Deployment, rs *appsv1.ReplicaSet) { rs.Spec.Template.Labels["service"] = "other" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			deployment, rs := rollbackFixtures()
			if tc.prepare != nil {
				tc.prepare(deployment, rs)
			}
			client := fake.NewSimpleClientset(deployment, rs)
			_, err := submitDeploymentRollback(context.Background(), client, "prod", "api", "2", tc.uid, tc.version)
			if err == nil || (tc.missing && !apierrors.IsNotFound(err)) || (!tc.missing && !apierrors.IsConflict(err)) {
				t.Fatalf("expected refusal, got %v", err)
			}
			assertNoRollbackMutation(t, client)
		})
	}
}

func TestDeploymentRollbackRejectsInvalidRevisionWithoutAPIRequests(t *testing.T) {
	for _, revision := range []string{"", "0", "-1", "+1", "01", "1.5", " 2", "latest", "9223372036854775808"} {
		client := fake.NewSimpleClientset()
		_, err := submitDeploymentRollback(context.Background(), client, "prod", "api", revision, "", "")
		if !apierrors.IsBadRequest(err) || len(client.Actions()) != 0 {
			t.Fatalf("revision %q: error=%v actions=%v", revision, err, client.Actions())
		}
	}
}

func TestDeploymentRollbackRejectsDuplicateRevision(t *testing.T) {
	deployment, first := rollbackFixtures()
	second := first.DeepCopy()
	second.Name = "duplicate"
	client := fake.NewSimpleClientset(deployment, first, second)
	_, err := submitDeploymentRollback(context.Background(), client, "prod", "api", "2", "", "")
	if !apierrors.IsConflict(err) {
		t.Fatalf("expected revision conflict, got %v", err)
	}
	assertNoRollbackMutation(t, client)
}

func TestDeploymentRollbackPreservesKubernetesPermissionAndConflictErrors(t *testing.T) {
	for _, verb := range []string{"get", "update"} {
		t.Run(verb, func(t *testing.T) {
			deployment, rs := rollbackFixtures()
			client := fake.NewSimpleClientset(deployment, rs)
			expected := apierrors.NewForbidden(schema.GroupResource{Group: "apps", Resource: "deployments"}, "api", nil)
			if verb == "update" {
				expected = apierrors.NewConflict(schema.GroupResource{Group: "apps", Resource: "deployments"}, "api", nil)
			}
			client.PrependReactor(verb, "deployments", func(ktesting.Action) (bool, runtime.Object, error) { return true, nil, expected })
			_, err := submitDeploymentRollback(context.Background(), client, "prod", "api", "2", "", "")
			if err != expected {
				t.Fatalf("got %v, want %v", err, expected)
			}
			if verb == "get" {
				assertNoRollbackMutation(t, client)
			}
		})
	}
}

func TestRollbackHandlerRequiresUserAndSupportedType(t *testing.T) {
	for _, tc := range []struct {
		kind   string
		status int
	}{{"Deployment", http.StatusUnauthorized}, {"StatefulSet", http.StatusBadRequest}} {
		response := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(response)
		c.Request = httptest.NewRequest(http.MethodPost, "/rollback", strings.NewReader(`{"clusterId":1,"namespace":"prod","name":"api","type":"`+tc.kind+`","revision":"2"}`))
		c.Request.Header.Set("Content-Type", "application/json")
		(&ResourceHandler{}).RollbackWorkload(c)
		if response.Code != tc.status {
			t.Fatalf("%s: status=%d body=%s", tc.kind, response.Code, response.Body.String())
		}
	}
}

func assertNoRollbackMutation(t *testing.T, client *fake.Clientset) {
	t.Helper()
	for _, action := range client.Actions() {
		if action.GetVerb() == "update" || action.GetVerb() == "patch" || action.GetVerb() == "create" || action.GetVerb() == "delete" {
			t.Fatalf("unexpected mutation: %#v", action)
		}
	}
}
