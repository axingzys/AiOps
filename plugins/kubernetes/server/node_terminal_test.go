package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func nodeShellTestClient(allow func(*authorizationv1.ResourceAttributes) bool) *fake.Clientset {
	client := fake.NewSimpleClientset(&corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "worker-1", UID: "node-original"}})
	client.PrependReactor("create", "selfsubjectaccessreviews", func(action ktesting.Action) (bool, runtime.Object, error) {
		request := action.(ktesting.CreateAction).GetObject().(*authorizationv1.SelfSubjectAccessReview)
		return true, &authorizationv1.SelfSubjectAccessReview{Status: authorizationv1.SubjectAccessReviewStatus{Allowed: allow(request.Spec.ResourceAttributes)}}, nil
	})
	return client
}

func TestNodeShellRejectsNamespaceOnlyPodAndExecPrivileges(t *testing.T) {
	attrsSeen := []authorizationv1.ResourceAttributes{}
	client := nodeShellTestClient(func(attrs *authorizationv1.ResourceAttributes) bool {
		attrsSeen = append(attrsSeen, *attrs)
		if attrs.Resource == "nodes" {
			return attrs.Name == "worker-1" && attrs.Verb == "get"
		}
		return attrs.Namespace == "default" // default-only RoleBinding must be insufficient.
	})
	if _, err := authorizeNodeShellClient(context.Background(), client, "worker-1", ""); !errors.Is(err, service.ErrClusterAccessDenied) {
		t.Fatalf("namespace-only grants reached privileged node shell: %v", err)
	}
	for _, attrs := range attrsSeen {
		if attrs.Namespace != "" {
			t.Fatal("privileged node authorization evaluated only one namespace")
		}
	}
	for _, action := range client.Actions() {
		if action.GetResource().Resource == "pods" {
			t.Fatal("created or executed Pod before authorization")
		}
	}
}

func TestNodeShellChecksGlobalCreateExecAndExactNodeIdentity(t *testing.T) {
	attrsSeen := []authorizationv1.ResourceAttributes{}
	client := nodeShellTestClient(func(attrs *authorizationv1.ResourceAttributes) bool {
		attrsSeen = append(attrsSeen, *attrs)
		return true
	})
	node, err := authorizeNodeShellClient(context.Background(), client, "worker-1", "node-original")
	if err != nil || node.UID != "node-original" {
		t.Fatalf("cluster administrator denied: %#v %v", node, err)
	}
	expected := []authorizationv1.ResourceAttributes{
		{Verb: "get", Resource: "nodes", Name: "worker-1"},
		{Verb: "create", Resource: "pods"},
		{Verb: "create", Resource: "pods", Subresource: "exec"},
	}
	if !reflect.DeepEqual(attrsSeen, expected) {
		t.Fatalf("wrong authorization scope: %#v", attrsSeen)
	}
	if _, err := authorizeNodeShellClient(context.Background(), client, "worker-1", "node-replaced"); err == nil {
		t.Fatal("replaced node accepted")
	}
}

func TestNodeShellExecPermissionCannotBeInferredFromPodCreation(t *testing.T) {
	client := nodeShellTestClient(func(attrs *authorizationv1.ResourceAttributes) bool { return attrs.Subresource != "exec" })
	if _, err := authorizeNodeShellClient(context.Background(), client, "worker-1", ""); !errors.Is(err, service.ErrClusterAccessDenied) {
		t.Fatal("missing exec permission accepted")
	}
}

func TestNodeShellFailedPermissionReviewFailsClosed(t *testing.T) {
	client := nodeShellTestClient(func(*authorizationv1.ResourceAttributes) bool { return true })
	client.PrependReactor("create", "selfsubjectaccessreviews", func(ktesting.Action) (bool, runtime.Object, error) {
		return true, &authorizationv1.SelfSubjectAccessReview{Status: authorizationv1.SubjectAccessReviewStatus{Allowed: true, EvaluationError: "unavailable"}}, nil
	})
	if _, err := authorizeNodeShellClient(context.Background(), client, "worker-1", ""); err == nil {
		t.Fatal("unconfirmed global privilege accepted")
	}
}

func TestNodeShellWatcherClosesOnRevocationAndBoundsChecks(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ticks := make(chan time.Time, 1)
	done := make(chan struct{})
	closed := make(chan struct{}, 1)
	var checkCtx context.Context
	go func() {
		defer close(done)
		watchTerminalAccess(ctx, ticks, func(ctx context.Context) error { checkCtx = ctx; return service.ErrClusterAccessDenied }, func() { cancel(); closed <- struct{}{} })
	}()
	ticks <- time.Now()
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("revoked shell was not closed")
	}
	<-done
	if _, ok := checkCtx.Deadline(); !ok {
		t.Fatal("permission check has no deadline")
	}
	if checkCtx.Err() == nil {
		t.Fatal("permission check context was not canceled")
	}
	if ctx.Err() == nil {
		t.Fatal("underlying exec stream was not canceled")
	}
}

func TestNodeShellWatcherStopsWithoutTouchingEndedSessions(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		watchTerminalAccess(ctx, make(chan time.Time), func(context.Context) error { t.Error("ended shell reauthorized"); return nil }, func() { t.Error("ended shell closed twice") })
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("authorization watcher leaked after cancellation")
	}
}

func nodeShellTestPod() *corev1.Pod {
	pod := newNodeShellPod("worker-1")
	pod.Name = "opshub-node-shell-test"
	pod.UID = "pod-original"
	pod.ResourceVersion = "12"
	return pod
}

func TestNodeShellCleanupUsesOwnedUIDAndImmediateDeletion(t *testing.T) {
	created := nodeShellTestPod()
	cleanup := fake.NewSimpleClientset(created.DeepCopy())
	if err := cleanupNodeShellPod(context.Background(), cleanup, created); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, action := range cleanup.Actions() {
		if action.GetVerb() != "delete" {
			continue
		}
		found = true
		opts := action.(ktesting.DeleteAction).GetDeleteOptions()
		if action.GetNamespace() != created.Namespace || opts.Preconditions == nil || *opts.Preconditions.UID != created.UID || *opts.Preconditions.ResourceVersion != "12" || opts.GracePeriodSeconds == nil || *opts.GracePeriodSeconds != 0 {
			t.Fatal("cleanup not confined to original Pod identity")
		}
	}
	if !found {
		t.Fatal("owned privileged Pod was not removed")
	}
}

func TestNodeShellCleanupRefusesReplacementOrForeignPods(t *testing.T) {
	for _, modify := range []func(*corev1.Pod){
		func(p *corev1.Pod) { p.UID = "recreated" },
		func(p *corev1.Pod) { p.Labels = nil },
		func(p *corev1.Pod) { p.Spec.NodeName = "other-node" },
	} {
		created := nodeShellTestPod()
		current := created.DeepCopy()
		modify(current)
		cleanup := fake.NewSimpleClientset(current)
		if err := cleanupNodeShellPod(context.Background(), cleanup, created); err == nil {
			t.Fatal("unrelated Pod accepted for privileged cleanup")
		}
		for _, action := range cleanup.Actions() {
			if action.GetVerb() == "delete" {
				t.Fatal("unrelated Pod delete attempted")
			}
		}
	}
}

func TestNodeShellCleanupFailureIsReported(t *testing.T) {
	created := nodeShellTestPod()
	cleanup := fake.NewSimpleClientset(created.DeepCopy())
	cleanup.PrependReactor("delete", "pods", func(ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "pods"}, created.Name, errors.New("cleanup forbidden"))
	})
	if err := cleanupNodeShellPod(context.Background(), cleanup, created); err == nil {
		t.Fatal("cleanup failure hidden")
	}
}

func TestNodeShellInputCancelsAndPreservesPartialReads(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	data := make(chan []byte, 1)
	data <- []byte("123456")
	reader := &terminalInputReader{ctx: ctx, data: data}
	buffer := make([]byte, 3)
	n, err := reader.Read(buffer)
	if err != nil || n != 3 || string(buffer) != "123" {
		t.Fatal("first input chunk wrong")
	}
	n, err = reader.Read(buffer)
	if err != nil || n != 3 || string(buffer) != "456" {
		t.Fatal("remaining terminal input discarded")
	}
	cancel()
	if _, err = reader.Read(buffer); err != io.EOF {
		t.Fatal("stdin did not unblock after revocation")
	}
}

func TestNodeShellRejectsAnonymousBeforeWebSocketUpgrade(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/shell/nodes/:nodeName", (&ResourceHandler{}).NodeShellWebSocket)
	request := httptest.NewRequest("GET", "/shell/nodes/worker-1?clusterId=4", nil)
	request.Header.Set("Upgrade", "websocket")
	request.Header.Set("Connection", "Upgrade")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnauthorized || recorder.Header().Get("Upgrade") != "" {
		t.Fatal("anonymous connection upgraded")
	}
}

func TestNodeShellWatcherClosesWhenAuthorizationBackendStalls(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ticks := make(chan time.Time, 1)
	ticks <- time.Now()
	release := make(chan struct{})
	defer close(release)
	entered := make(chan struct{})
	closed := make(chan struct{}, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		watchTerminalAccess(ctx, ticks, func(context.Context) error {
			close(entered)
			<-release // Deliberately ignore ctx, as legacy token clients can do.
			return nil
		}, func() { closed <- struct{}{} })
	}()
	<-entered
	select {
	case <-closed:
	case <-time.After(7 * time.Second):
		t.Fatal("stalled permission check kept the privileged shell alive")
	}
	<-done
}
