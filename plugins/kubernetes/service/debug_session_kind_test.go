//go:build roadmap_kind

package service

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

func TestDebugSessionKindEphemeralCASAndClose(t *testing.T) {
	path, image := os.Getenv("OPSHUB_ROADMAP_KUBECONFIG"), os.Getenv("OPSHUB_DEBUG_TEST_IMAGE")
	if path == "" || image == "" {
		t.Skip("isolated roadmap kind and cached digest debug image required")
	}
	raw, err := clientcmd.LoadFromFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if raw.CurrentContext != "kind-opshub-roadmap-ci" {
		t.Fatal("refusing non-roadmap cluster")
	}
	config, err := clientcmd.NewDefaultClientConfig(*raw, &clientcmd.ConfigOverrides{}).ClientConfig()
	if err != nil {
		t.Fatal(err)
	}
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	db := resourceOperationMySQLDB(t)
	if err := MigrateDebugSessions(db); err != nil {
		t.Fatal(err)
	}
	configuration, _ := json.Marshal([]DebugImage{{ID: "test", Image: image}})
	t.Setenv("OPSHUB_DEBUG_IMAGES", string(configuration))
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Second)
	defer cancel()
	ns, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "roadmap-debug-"}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		_ = client.CoreV1().Namespaces().Delete(cleanup, ns.Name, metav1.DeleteOptions{})
	})
	pod, err := client.CoreV1().Pods(ns.Name).Create(ctx, &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "no-shell"}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "business", Image: "registry.k8s.io/pause:3.10", ImagePullPolicy: corev1.PullIfNotPresent}}}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for {
		pod, err = client.CoreV1().Pods(ns.Name).Get(ctx, pod.Name, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if pod.Status.Phase == corev1.PodRunning && len(pod.Status.ContainerStatuses) > 0 && pod.Status.ContainerStatuses[0].State.Running != nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("target pod never ran")
		case <-time.After(250 * time.Millisecond):
		}
	}
	s := &DebugSessionService{db: db, resolveClient: func(context.Context, uint, uint) (kubernetes.Interface, error) { return client, nil }}
	request := DebugSessionRequest{Namespace: ns.Name, PodName: pod.Name, PodUID: string(pod.UID), ResourceVersion: pod.ResourceVersion, TargetContainer: "business", ImageID: "test", IdempotencyKey: ns.Name}
	view, err := s.Create(ctx, 987654337, 1, request)
	if err != nil {
		t.Fatalf("debug create: %v", err)
	}
	t.Cleanup(func() { _ = db.Where("id = ?", view.ID).Delete(&model.DebugSession{}).Error })
	for {
		view, err = s.Get(ctx, 987654337, 1, view.ID)
		if err != nil {
			t.Fatal(err)
		}
		if view.Status == "Running" {
			break
		}
		if view.Status == "Failed" || view.Status == "NeedsAttention" || view.Status == "Terminated" {
			t.Fatalf("debug failed: %s", view.Reason)
		}
		select {
		case <-ctx.Done():
			t.Fatal("debug never ran")
		case <-time.After(250 * time.Millisecond):
		}
	}
	if _, err := s.AuthorizeTerminal(ctx, 987654337, 1, view.ID, ns.Name, pod.Name, string(pod.UID), view.ContainerName); err != nil {
		t.Fatal(err)
	}
	again, err := s.Create(ctx, 987654337, 1, request)
	if err != nil || again.ID != view.ID {
		t.Fatalf("repeat create: %v", err)
	}
	if _, err := s.Close(ctx, 987654337, 1, view.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuthorizeTerminal(ctx, 987654337, 1, view.ID, ns.Name, pod.Name, string(pod.UID), view.ContainerName); !errors.Is(err, ErrDebugClosed) {
		t.Fatal("closed session still connects")
	}
	pod, err = client.CoreV1().Pods(ns.Name).Get(ctx, pod.Name, metav1.GetOptions{})
	if err != nil || len(pod.Spec.Containers) != 1 || len(pod.Spec.EphemeralContainers) != 1 {
		t.Fatal("close removed business Pod or duplicated debug record")
	}
	stale := request
	stale.IdempotencyKey += "-stale"
	if _, err := s.Create(ctx, 987654337, 1, stale); !errors.Is(err, ErrDebugConflict) {
		t.Fatalf("old RV accepted: %v", err)
	}
}
