package server

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func validCIRequest() ciReleaseRequest {
	return ciReleaseRequest{Image: "registry.test/team/web@sha256:" + strings.Repeat("a", 64), ExpectedResourceVersion: "10", IdempotencyKey: "build-1", Source: ciSource{Commit: "abcdef012345", BuildURL: "https://ci.test/build/1", Repository: "team/repo"}}
}
func TestCIReleaseRejectsMutableImagesAndCredentialBearingSource(t *testing.T) {
	good := validCIRequest()
	if err := validateCIRelease(good); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*ciReleaseRequest){
		func(r *ciReleaseRequest) { r.Image = "registry.test/team/web:latest" },
		func(r *ciReleaseRequest) { r.Source.BuildURL = "https://user:secret@ci.test/build/1" },
		func(r *ciReleaseRequest) { r.Source.BuildURL = "https://ci.test/build/1?token=secret" },
		func(r *ciReleaseRequest) { r.Source.BuildURL = "javascript:alert(1)" },
		func(r *ciReleaseRequest) { r.Source.Commit = "not-a-commit" },
		func(r *ciReleaseRequest) {
			r.Source.Repository = "https://gitlab-ci-token:PRIVATE@git.example/team/repo.git"
		},
		func(r *ciReleaseRequest) { r.Source.Repository = "team/repo?token=PRIVATE" },
		func(r *ciReleaseRequest) { r.ExpectedResourceVersion = "" },
	} {
		candidate := good
		mutate(&candidate)
		if validateCIRelease(candidate) == nil {
			t.Fatal("unsafe request accepted")
		}
	}
}
func TestCIImageUpdatePreservesOtherContainersAndRejectsStaleIdentity(t *testing.T) {
	one := int32(1)
	d := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "team", UID: "uid", ResourceVersion: "10", Generation: 2}, Spec: appsv1.DeploymentSpec{Replicas: &one, Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "web", Image: "old"}, {Name: "sidecar", Image: "keep"}}}}}}
	target := model.ResourceRef{Name: "web", Namespace: "team", UID: "uid", ResourceVersion: "10"}
	p := ciReleasePayload{Container: "web", Image: validCIRequest().Image}
	updated, err := prepareCIImageUpdate(d, target, p)
	if err != nil {
		t.Fatal(err)
	}
	if d.Spec.Template.Spec.Containers[0].Image != "old" || updated.Spec.Template.Spec.Containers[0].Image != p.Image || updated.Spec.Template.Spec.Containers[1].Image != "keep" {
		t.Fatal("unexpected mutation")
	}
	for _, mutate := range []func(*appsv1.Deployment){func(d *appsv1.Deployment) { d.UID = "new" }, func(d *appsv1.Deployment) { d.ResourceVersion = "11" }, func(d *appsv1.Deployment) { d.Spec.Paused = true }, func(d *appsv1.Deployment) { d.Labels = map[string]string{"argocd.argoproj.io/instance": "web"} }} {
		changed := d.DeepCopy()
		mutate(changed)
		if _, err := prepareCIImageUpdate(changed, target, p); err == nil {
			t.Fatal("unsafe target accepted")
		}
	}
}
func TestCIHealthRequiresObservedGenerationAndAllReplicas(t *testing.T) {
	one := int32(1)
	submitted := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{UID: "uid", Generation: 4}, Spec: appsv1.DeploymentSpec{Replicas: &one}}
	live := submitted.DeepCopy()
	live.Status = appsv1.DeploymentStatus{ObservedGeneration: 3, UpdatedReplicas: 1, Replicas: 1, ReadyReplicas: 1, AvailableReplicas: 1}
	if ready, _ := ciDeploymentHealthy(live, submitted); ready {
		t.Fatal("old generation reported healthy")
	}
	live.Status.ObservedGeneration = 4
	live.Status.ReadyReplicas = 0
	if ready, _ := ciDeploymentHealthy(live, submitted); ready {
		t.Fatal("unready replica reported healthy")
	}
	live.Status.ReadyReplicas = 1
	if ready, err := ciDeploymentHealthy(live, submitted); !ready || err != nil {
		t.Fatal("ready target not accepted")
	}
	live.Generation = 5
	if _, err := ciDeploymentHealthy(live, submitted); err == nil {
		t.Fatal("superseding release accepted")
	}
}
func TestCIPublicDoesNotAcceptPlatformCredentialsOrDisabledPlugin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	RegisterCIPublicRoutes(r.Group("/api/v1/public"), nil, nil, func() bool { return false })
	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/v1/public/kubernetes/ci/releases", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer platform-jwt")
	r.ServeHTTP(w, req)
	if w.Code != 503 {
		t.Fatalf("disabled public route: %d", w.Code)
	}
	r = gin.New()
	RegisterCIPublicRoutes(r.Group("/api/v1/public"), service.NewCIReleaseService(nil, nil), service.NewResourceOperationService(nil, nil), func() bool { return true })
	for _, scenario := range []struct{ path, header, cookie string }{
		{"/api/v1/public/kubernetes/ci/target", "Bearer platform.jwt.token", ""},
		{"/api/v1/public/kubernetes/ci/target", "", "token=platform.jwt.token"},
		{"/api/v1/public/kubernetes/ci/target?token=private", "Bearer oci_" + strings.Repeat("a", 64), ""},
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", scenario.path, nil)
		req.Header.Set("Authorization", scenario.header)
		req.Header.Set("Cookie", scenario.cookie)
		r.ServeHTTP(w, req)
		if w.Code != 401 {
			t.Fatalf("non-scoped credential accepted: %d", w.Code)
		}
	}
}
func TestCIJSONRejectsUnknownAndTrailingFields(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/", func(c *gin.Context) {
		var req ciReleaseRequest
		if bindCIJSON(c, &req) {
			c.Status(204)
		}
	})
	for _, body := range []string{`{"image":"foo","arbitraryPatch":{"secret":"private"}}`, `{} {"another":true}`, strings.Repeat("x", 17000)} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("POST", "/", strings.NewReader(body)))
		if w.Code != 400 {
			t.Fatal("unbounded or unknown payload accepted")
		}
		var response map[string]any
		if json.Unmarshal(w.Body.Bytes(), &response) != nil {
			t.Fatal("invalid response")
		}
		if strings.Contains(w.Body.String(), "private") {
			t.Fatal("payload reflected")
		}
	}
}
