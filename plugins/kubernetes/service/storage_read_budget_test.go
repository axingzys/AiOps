package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	eventsv1 "k8s.io/api/events/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
)

func TestStorageReadTransportRejectsWrites(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"apiVersion":"v1","kind":"PodList","items":[]}`))
	}))
	defer server.Close()
	k, e := kubernetes.NewForConfig(StorageReadConfig(context.Background(), &rest.Config{Host: server.URL}))
	if e != nil {
		t.Fatal(e)
	}
	if _, e = k.CoreV1().Pods("prod").List(context.Background(), metav1.ListOptions{}); e != nil {
		t.Fatal(e)
	}
	if _, e = k.CoreV1().Pods("prod").Create(context.Background(), &corev1.Pod{}, metav1.CreateOptions{}); e == nil {
		t.Fatal("read client issued write")
	}
	if calls != 1 {
		t.Fatalf("mutation reached server: %d calls", calls)
	}
}

func TestStoragePagedItemsBoundsAndContinues(t *testing.T) {
	calls := 0
	items, cut, err := storagePagedItems(context.Background(), 3, func(_ context.Context, o metav1.ListOptions) ([]int, string, error) {
		calls++
		if calls == 1 {
			if o.Continue != "" {
				t.Fatal("unexpected first cursor")
			}
			return []int{1, 2}, "next", nil
		}
		if o.Continue != "next" {
			t.Fatal("cursor lost")
		}
		return []int{3, 4}, "last", nil
	})
	if err != nil || !cut || len(items) != 3 || calls != 2 {
		t.Fatalf("unbounded list: %v %v %v", items, cut, err)
	}
}

func TestStorageEventsIgnoreOldUIDAndRedactText(t *testing.T) {
	k := fake.NewSimpleClientset(
		&eventsv1.Event{ObjectMeta: metav1.ObjectMeta{Name: "old", Namespace: "prod", UID: "event-old"}, Regarding: corev1.ObjectReference{Kind: "PersistentVolumeClaim", Name: "data", UID: "old"}, Note: "old object"},
		&eventsv1.Event{ObjectMeta: metav1.ObjectMeta{Name: "current", Namespace: "prod", UID: "event-current"}, Regarding: corev1.ObjectReference{Kind: "PersistentVolumeClaim", Name: "data", UID: "current"}, Note: "token=private https://admin:password@storage.example/path"},
	)
	events, e := NewStorageOverviewService().listEventsForObjectUID(context.Background(), k, "prod", "PersistentVolumeClaim", "data", "current")
	if e != nil {
		t.Fatal(e)
	}
	if len(events) != 1 || events[0].InvolvedUID != "current" || strings.Contains(events[0].Message, "private") || strings.Contains(events[0].Message, "admin:password") {
		t.Fatalf("wrong lifetime/sensitive evidence: %+v", events)
	}
	if events[0].CollectedAt == "" {
		t.Fatal("missing collection time")
	}
}
