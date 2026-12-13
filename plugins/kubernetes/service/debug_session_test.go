package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

const debugTestImage = "registry.example/debug@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func debugTestPod() *corev1.Pod {
	return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "app", Namespace: "demo", UID: "original", ResourceVersion: "4"}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "business", Image: "business"}}}, Status: corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{{Name: "business", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}}}}
}
func debugTestRequest() DebugSessionRequest {
	return DebugSessionRequest{Namespace: "demo", PodName: "app", PodUID: "original", ResourceVersion: "4", TargetContainer: "business", ImageID: "busybox", IdempotencyKey: "request-1"}
}

func TestDebugImageConfigurationRequiresPinnedApprovedImage(t *testing.T) {
	t.Setenv("OPSHUB_DEBUG_IMAGES", "")
	config, err := DebugImages()
	if err != nil || config.Enabled || len(config.Items) != 0 {
		t.Fatal("empty configuration unexpectedly enabled")
	}
	for _, value := range []string{`[{"id":"x","image":"busybox:latest"}]`, `[{"id":"x","image":"https://example/image"}]`, `[{"id":"x","image":"` + debugTestImage + `","privileged":true}]`, `[{"id":"x","image":"` + debugTestImage + `"},{"id":"x","image":"` + debugTestImage + `"}]`} {
		t.Setenv("OPSHUB_DEBUG_IMAGES", value)
		if _, err := DebugImages(); !errors.Is(err, ErrDebugDisabled) {
			t.Fatal("unsafe image configuration accepted")
		}
	}
	t.Setenv("OPSHUB_DEBUG_IMAGES", `[{"id":"busybox","image":"`+debugTestImage+`"}]`)
	if config, err := DebugImages(); err != nil || !config.Enabled {
		t.Fatal("valid config rejected")
	}
}

func TestDebugPodCASAndSafeEphemeralAppend(t *testing.T) {
	pod, request := debugTestPod(), debugTestRequest()
	if err := validateDebugPod(pod, request); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*corev1.Pod){func(p *corev1.Pod) { p.UID = "replacement" }, func(p *corev1.Pod) { p.ResourceVersion = "5" }, func(p *corev1.Pod) { p.Spec.HostPID = true }, func(p *corev1.Pod) { p.Spec.HostNetwork = true }, func(p *corev1.Pod) { p.Status.Phase = corev1.PodSucceeded }} {
		copy := pod.DeepCopy()
		mutate(copy)
		if err := validateDebugPod(copy, request); err == nil {
			t.Fatal("unsafe/replaced target accepted")
		}
	}
	input := plannedDebugPod(pod, &model.DebugSession{ContainerName: "debug-test", Image: debugTestImage, TargetContainer: "business"})
	if len(pod.Spec.EphemeralContainers) != 0 || len(input.Spec.Containers) != 1 || input.UID != pod.UID || input.ResourceVersion != pod.ResourceVersion {
		t.Fatal("business pod or CAS changed")
	}
	ephemeral := input.Spec.EphemeralContainers[0]
	if ephemeral.TargetContainerName != "business" || *ephemeral.SecurityContext.RunAsUser != 65532 || *ephemeral.SecurityContext.Privileged || *ephemeral.SecurityContext.AllowPrivilegeEscalation || len(ephemeral.VolumeMounts) != 0 || len(ephemeral.Env) != 0 || strings.Join(ephemeral.Command, " ") != "/bin/sh -c exec sleep 900" {
		t.Fatal("unsafe debug profile")
	}
}

func TestDebugAuthorizationRequiresSpecificSubresource(t *testing.T) {
	client := fake.NewSimpleClientset()
	seen := map[string]bool{}
	client.PrependReactor("create", "selfsubjectaccessreviews", func(action k8stesting.Action) (bool, runtime.Object, error) {
		review := action.(k8stesting.CreateAction).GetObject().(*authorizationv1.SelfSubjectAccessReview)
		attr := review.Spec.ResourceAttributes
		seen[attr.Resource+"/"+attr.Subresource+"/"+attr.Verb] = true
		if attr.Name != "app" || attr.Namespace != "demo" {
			t.Fatal("authorization scope not pinned")
		}
		review.Status.Allowed = attr.Subresource != "ephemeralcontainers"
		return true, review, nil
	})
	if err := authorizeDebugPod(context.Background(), client, "demo", "app", true); !errors.Is(err, ErrClusterAccessDenied) || !seen["pods/ephemeralcontainers/update"] {
		t.Fatal("create ignored ephemeral permission")
	}
	if err := authorizeDebugPod(context.Background(), client, "demo", "app", false); err != nil {
		t.Fatal("existing terminal unnecessarily requires mutation permission")
	}
}

func TestDebugStatusLifecycleDoesNotPromiseDeletion(t *testing.T) {
	pod := debugTestPod()
	session := model.DebugSession{PodUID: "original", ContainerName: "debug", TargetContainer: "business", Image: debugTestImage, ExpiresAt: time.Now().Add(time.Minute)}
	pod = plannedDebugPod(pod, &session)
	projectDebugState(&session, pod)
	if session.Status != "Waiting" {
		t.Fatal(session.Status)
	}
	pod.Status.EphemeralContainerStatuses = []corev1.ContainerStatus{{Name: "debug", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff", Message: "PRIVATE_REGISTRY_CREDENTIAL"}}}}
	projectDebugState(&session, pod)
	encoded, _ := json.Marshal(debugSessionView(session))
	if session.Status != "Failed" || strings.Contains(string(encoded), "PRIVATE_REGISTRY_CREDENTIAL") {
		t.Fatal("pull failure status or redaction incorrect")
	}
	pod.Status.EphemeralContainerStatuses[0].State = corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}
	projectDebugState(&session, pod)
	if session.Status != "Running" {
		t.Fatal(session.Status)
	}
	now := time.Now()
	session.ClosedAt = &now
	projectDebugState(&session, pod)
	if session.Status != "Closed" || len(pod.Spec.EphemeralContainers) != 1 {
		t.Fatal("close changed pod")
	}
	pod.UID = "replacement"
	projectDebugState(&session, pod)
	if session.Status != "TargetReplaced" {
		t.Fatal("replacement accepted")
	}
}

func TestDebugSessionMySQLIdempotencyCloseAndActorIsolation(t *testing.T) {
	db := resourceOperationMySQLDB(t)
	if err := MigrateDebugSessions(db); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPSHUB_DEBUG_IMAGES", `[{"id":"busybox","image":"`+debugTestImage+`"}]`)
	client := fake.NewSimpleClientset(debugTestPod())
	client.Resources = []*metav1.APIResourceList{{GroupVersion: "v1", APIResources: []metav1.APIResource{{Name: "pods/ephemeralcontainers", Verbs: []string{"get", "update"}}}}}
	client.PrependReactor("create", "selfsubjectaccessreviews", func(action k8stesting.Action) (bool, runtime.Object, error) {
		review := action.(k8stesting.CreateAction).GetObject().(*authorizationv1.SelfSubjectAccessReview)
		review.Status.Allowed = true
		return true, review, nil
	})
	writes, dryRuns := 0, 0
	client.PrependReactor("update", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		update := action.(k8stesting.UpdateAction)
		if update.GetSubresource() != "ephemeralcontainers" {
			t.Fatal("regular Pod update attempted")
		}
		pod := update.GetObject().(*corev1.Pod)
		if len(action.(interface{ GetUpdateOptions() metav1.UpdateOptions }).GetUpdateOptions().DryRun) > 0 {
			dryRuns++
			return true, pod, nil
		}
		writes++
		return false, nil, nil
	})
	s := &DebugSessionService{db: db, resolveClient: func(context.Context, uint, uint) (kubernetes.Interface, error) { return client, nil }}
	request := debugTestRequest()
	request.IdempotencyKey = "debug-" + time.Now().Format("150405.000000000")
	view, err := s.Create(context.Background(), 987654335, 1, request)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Where("id = ?", view.ID).Delete(&model.DebugSession{}).Error })
	again, err := s.Create(context.Background(), 987654335, 1, request)
	if err != nil || again.ID != view.ID || writes != 1 || dryRuns != 1 {
		t.Fatalf("non-idempotent create: %v writes=%d dry=%d", err, writes, dryRuns)
	}
	request.TargetContainer = "different"
	if _, err := s.Create(context.Background(), 987654335, 1, request); !errors.Is(err, ErrDebugConflict) {
		t.Fatal("key reused for different input")
	}
	if _, err := s.Get(context.Background(), 987654336, 1, view.ID); !errors.Is(err, ErrDebugNotFound) {
		t.Fatal("cross-actor read")
	}
	closed, err := s.Close(context.Background(), 987654335, 1, view.ID)
	if err != nil || closed.Status != "Closed" {
		t.Fatal(err)
	}
	for _, action := range client.Actions() {
		if action.GetVerb() == "delete" {
			t.Fatal("debug close deleted a business resource")
		}
	}
	if _, err := s.AuthorizeTerminal(context.Background(), 987654335, 1, view.ID, "demo", "app", "original", view.ContainerName); !errors.Is(err, ErrDebugClosed) {
		t.Fatal("closed session connected")
	}
}
