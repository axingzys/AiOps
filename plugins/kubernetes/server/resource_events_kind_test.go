//go:build roadmap_kind

package server

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	authenticationv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

type roadmapResourceStreamFrame struct{ event, data string }

func TestResourceEventsKindMetadataWatchAndImmediateRevocation(t *testing.T) {
	// Reuses the guarded, isolated namespace fixture and its 90-second deadline.
	ctx, admin, namespace := roadmapKindClient(t)
	raw, err := clientcmd.LoadFromFile(os.Getenv("OPSHUB_ROADMAP_KUBECONFIG"))
	if err != nil {
		t.Fatal(err)
	}
	if raw.CurrentContext != "kind-opshub-roadmap-ci" {
		t.Fatal("refusing non-roadmap Kubernetes context")
	}
	adminConfig, err := clientcmd.NewDefaultClientConfig(*raw, &clientcmd.ConfigOverrides{}).ClientConfig()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.CoreV1().ServiceAccounts(namespace).Create(ctx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "stream-viewer"}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	role, err := admin.RbacV1().Roles(namespace).Create(ctx, &rbacv1.Role{ObjectMeta: metav1.ObjectMeta{Name: "pod-stream"}, Rules: []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"list", "watch"}}}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = admin.RbacV1().RoleBindings(namespace).Create(ctx, &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: "pod-stream"}, RoleRef: rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "Role", Name: role.Name}, Subjects: []rbacv1.Subject{{Kind: "ServiceAccount", Namespace: namespace, Name: "stream-viewer"}}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ttl := int64(600)
	token, err := admin.CoreV1().ServiceAccounts(namespace).CreateToken(ctx, "stream-viewer", &authenticationv1.TokenRequest{Spec: authenticationv1.TokenRequestSpec{ExpirationSeconds: &ttl}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	actorConfig := rest.CopyConfig(adminConfig)
	actorConfig.CertData, actorConfig.KeyData = nil, nil
	actorConfig.CertFile, actorConfig.KeyFile, actorConfig.BearerTokenFile = "", "", ""
	actorConfig.Username, actorConfig.Password = "", ""
	actorConfig.AuthProvider, actorConfig.ExecProvider = nil, nil
	actorConfig.Impersonate = rest.ImpersonationConfig{}
	actorConfig.BearerToken = token.Status.Token
	actorClient, err := kubernetes.NewForConfig(actorConfig)
	if err != nil {
		t.Fatal(err)
	}
	kinds, err := resourceStreamKinds("Pod")
	if err != nil {
		t.Fatal(err)
	}
	roadmapEventually(t, ctx, func() bool { return canStreamResources(ctx, actorConfig, kinds, namespace) })
	var credentialReads atomic.Int32
	h := &resourceEventsHandler{active: map[uint]int{}, configForUser: func(_ context.Context, cluster, actor uint) (*rest.Config, error) {
		if cluster != 1 || actor != 7 {
			return nil, fmt.Errorf("unexpected stream identity")
		}
		credentialReads.Add(1)
		return rest.CopyConfig(actorConfig), nil
	}}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/clusters/:id/resource-events", func(c *gin.Context) { c.Set("user_id", uint(7)); h.Stream(c) })
	app := httptest.NewServer(router)
	defer app.Close()
	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(streamCtx, http.MethodGet, app.URL+"/clusters/1/resource-events?namespace="+namespace+"&kinds=Pod", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != 200 || !strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") || response.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("stream initialization status=%d", response.StatusCode)
	}
	frames := make(chan roadmapResourceStreamFrame, 32)
	finished := make(chan error, 1)
	go func() {
		scanner := bufio.NewScanner(response.Body)
		scanner.Buffer(make([]byte, 4096), 64<<10)
		frame := roadmapResourceStreamFrame{}
		for scanner.Scan() {
			line := scanner.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				frame.event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				frame.data = strings.TrimPrefix(line, "data: ")
			case line == "":
				if frame.event != "" {
					select {
					case frames <- frame:
					case <-streamCtx.Done():
						finished <- streamCtx.Err()
						return
					}
				}
				frame = roadmapResourceStreamFrame{}
			}
		}
		finished <- scanner.Err()
	}()
	all := strings.Builder{}
	expectRevoked := false
	await := func(event, resourceVersion string) *resourceSearchItem {
		t.Helper()
		deadline := time.NewTimer(10 * time.Second)
		defer deadline.Stop()
		for {
			select {
			case frame := <-frames:
				all.WriteString(frame.event)
				all.WriteString(frame.data)
				if strings.Contains(frame.data, "PRIVATE_") || strings.Contains(frame.data, "hidden-after-revoke") {
					t.Fatal("private resource data escaped stream")
				}
				if expectRevoked && strings.HasPrefix(frame.event, "resource-") {
					t.Fatal("resource event escaped after confirmed revocation")
				}
				if frame.event != event {
					if frame.event == "authorization-changed" || frame.event == "resync-required" {
						t.Fatalf("stream ended before %s: %s", event, frame.event)
					}
					continue
				}
				if event == "sync-status" {
					var status struct {
						Status string `json:"status"`
					}
					if json.Unmarshal([]byte(frame.data), &status) != nil {
						t.Fatal("invalid stream status")
					}
					if status.Status != "watching" {
						continue
					}
					return nil
				}
				if event == "authorization-changed" {
					return nil
				}
				var item resourceSearchItem
				if json.Unmarshal([]byte(frame.data), &item) != nil {
					t.Fatal("invalid resource metadata event")
				}
				if resourceVersion != "" && item.Ref.ResourceVersion != resourceVersion {
					continue
				}
				var fields map[string]json.RawMessage
				if json.Unmarshal([]byte(frame.data), &fields) != nil || len(fields) != 3 || fields["ref"] == nil || fields["status"] == nil || fields["observedAt"] == nil {
					t.Fatal("resource stream contains fields beyond metadata summary")
				}
				return &item
			case <-deadline.C:
				t.Fatalf("stream did not emit %s within 10 seconds", event)
			case <-ctx.Done():
				t.Fatal("isolated stream test exceeded deadline")
			}
		}
	}
	await("sync-status", "")
	newPod := func(name string) *corev1.Pod {
		return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name, Annotations: map[string]string{"private": "PRIVATE_ANNOTATION_CANARY"}}, Spec: corev1.PodSpec{SchedulerName: "roadmap-test-no-scheduler", Containers: []corev1.Container{{Name: "app", Image: "registry.k8s.io/pause:3.10", Env: []corev1.EnvVar{{Name: "PASSWORD", Value: "PRIVATE_ENV_CANARY"}}}}}}
	}
	pod, err := admin.CoreV1().Pods(namespace).Create(ctx, newPod("streamed-pod"), metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	assertRef := func(item *resourceSearchItem) {
		t.Helper()
		if item.Ref.ClusterID != 1 || item.Ref.APIGroup != "" || item.Ref.Version != "v1" || item.Ref.Resource != "pods" || item.Ref.Kind != "Pod" || item.Ref.Name != pod.Name || item.Ref.Namespace != namespace || item.Ref.UID != string(pod.UID) || item.Ref.ResourceVersion == "" || item.ObservedAt.IsZero() {
			t.Fatalf("wrong resource event identity: %+v", item)
		}
	}
	assertRef(await("resource-added", pod.ResourceVersion))
	if _, err := actorClient.CoreV1().Pods(namespace).Get(ctx, pod.Name, metav1.GetOptions{}); !apierrors.IsForbidden(err) {
		t.Fatal("fixture unexpectedly has permissions beyond list/watch")
	}
	updated, err := admin.CoreV1().Pods(namespace).Patch(ctx, pod.Name, types.MergePatchType, []byte(`{"metadata":{"annotations":{"change":"PRIVATE_MODIFICATION_CANARY"}}}`), metav1.PatchOptions{})
	if err != nil {
		t.Fatal(err)
	}
	assertRef(await("resource-updated", updated.ResourceVersion))
	zero := int64(0)
	if err := admin.CoreV1().Pods(namespace).Delete(ctx, pod.Name, metav1.DeleteOptions{GracePeriodSeconds: &zero, Preconditions: &metav1.Preconditions{UID: &pod.UID}}); err != nil {
		t.Fatal(err)
	}
	assertRef(await("resource-deleted", ""))
	// Kubernetes does not terminate an existing watch when RBAC changes. Queue
	// a new event after revocation to force the application's next-batch SSAR.
	role.Rules = nil
	if _, err := admin.RbacV1().Roles(namespace).Update(ctx, role, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	roadmapEventually(t, ctx, func() bool { return !canStreamResources(ctx, actorConfig, kinds, namespace) })
	expectRevoked = true
	started := time.Now()
	if _, err := admin.CoreV1().Pods(namespace).Create(ctx, newPod("hidden-after-revoke"), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	await("authorization-changed", "")
	if time.Since(started) >= 10*time.Second {
		t.Fatal("revocation waited for the 15-second heartbeat")
	}
	select {
	case err := <-finished:
		if err != nil && err != io.EOF {
			t.Fatalf("authorization closure returned stream error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("revoked stream did not terminate")
	}
	select {
	case frame := <-frames:
		t.Fatalf("event after authorization termination: %s", frame.event)
	default:
	}
	if credentialReads.Load() < 5 {
		t.Fatal("stream did not re-read current credentials for event batches")
	}
	h.mu.Lock()
	remaining := h.active[7]
	h.mu.Unlock()
	if remaining != 0 {
		t.Fatal("stream quota was not released")
	}
}
