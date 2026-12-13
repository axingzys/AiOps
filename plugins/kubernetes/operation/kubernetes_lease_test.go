// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package operation

import (
	"context"
	"errors"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	coordinationclient "k8s.io/client-go/kubernetes/typed/coordination/v1"
)

func TestKubernetesLeaseManagerFencesAndTakesOverOnlyAfterExpiry(t *testing.T) {
	clientset := fake.NewSimpleClientset()
	clock := &mutableOperationClock{now: time.Date(2026, 9, 5, 12, 0, 0, 0, time.UTC)}
	manager := NewKubernetesLeaseManager(CoordinationLeaseProviderFunc(func(_ context.Context, clusterID uint64) (coordinationclient.LeaseInterface, error) {
		if clusterID != 20 {
			t.Fatalf("cluster id = %d", clusterID)
		}
		return clientset.CoordinationV1().Leases(DefaultExecutionLeaseNamespace), nil
	}), "")
	manager.Clock = clock

	firstRequest := operationLeaseTestRequest("worker-a", "lease-a", 1)
	first, err := manager.Acquire(context.Background(), firstRequest)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Check(context.Background()); err != nil {
		t.Fatalf("first Check() error = %v", err)
	}
	if _, err := manager.Acquire(context.Background(), operationLeaseTestRequest("worker-b", "lease-b", 2)); !errors.Is(err, ErrScopeBusy) {
		t.Fatalf("second Acquire() error = %v, want scope busy", err)
	}

	clock.now = clock.now.Add(31 * time.Second)
	second, err := manager.Acquire(context.Background(), operationLeaseTestRequest("worker-b", "lease-b", 2))
	if err != nil {
		t.Fatalf("expired takeover error = %v", err)
	}
	if err := first.Check(context.Background()); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("stale holder Check() error = %v", err)
	}
	if err := second.Check(context.Background()); err != nil {
		t.Fatalf("new holder Check() error = %v", err)
	}

	name, _ := executionLeaseName(firstRequest.ScopeKey)
	stored, err := clientset.CoordinationV1().Leases(DefaultExecutionLeaseNamespace).Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if stored.Spec.LeaseTransitions == nil || *stored.Spec.LeaseTransitions != 1 {
		t.Fatalf("lease transitions = %#v", stored.Spec.LeaseTransitions)
	}
	if stored.Annotations[executionLeaseFencingToken] != "2" {
		t.Fatalf("fencing annotation = %q", stored.Annotations[executionLeaseFencingToken])
	}
}

func TestKubernetesExecutionLeaseRenewsAndReleasesWithPreconditions(t *testing.T) {
	clientset := fake.NewSimpleClientset()
	clock := &mutableOperationClock{now: time.Date(2026, 9, 5, 12, 0, 0, 0, time.UTC)}
	manager := NewKubernetesLeaseManager(CoordinationLeaseProviderFunc(func(context.Context, uint64) (coordinationclient.LeaseInterface, error) {
		return clientset.CoordinationV1().Leases("worker-leases"), nil
	}), "worker-leases")
	manager.Clock = clock
	request := operationLeaseTestRequest("worker-a", "lease-a", 9)
	lease, err := manager.Acquire(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	clock.now = clock.now.Add(10 * time.Second)
	if err := lease.Renew(context.Background(), 30*time.Second); err != nil {
		t.Fatal(err)
	}
	clock.now = clock.now.Add(25 * time.Second)
	if err := lease.Check(context.Background()); err != nil {
		t.Fatalf("renewed lease expired early: %v", err)
	}
	if err := lease.Release(context.Background()); err != nil {
		t.Fatal(err)
	}
	name, _ := executionLeaseName(request.ScopeKey)
	if _, err := clientset.CoordinationV1().Leases("worker-leases").Get(context.Background(), name, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("released lease Get() error = %v, want not found", err)
	}
}

func TestKubernetesLeaseManagerFailsClosedWithoutClusterOrProvider(t *testing.T) {
	manager := NewKubernetesLeaseManager(nil, "")
	request := operationLeaseTestRequest("worker-a", "lease-a", 1)
	if _, err := manager.Acquire(context.Background(), request); err == nil {
		t.Fatal("Acquire() succeeded without provider")
	}
	request.ClusterID = nil
	if _, err := manager.Acquire(context.Background(), request); err == nil {
		t.Fatal("Acquire() succeeded without cluster id")
	}
}

func operationLeaseTestRequest(workerID, token string, fencing uint64) ExecutionLeaseRequest {
	clusterID := uint64(20)
	return ExecutionLeaseRequest{
		OperationUID: "01ARZ3NDEKTSV4RRFFQ69G5FAV", OperationID: 41, ClusterID: &clusterID,
		ScopeKey: "cluster/20/installation/01ARZ3NDEKTSV4RRFFQ69G5FAW", WorkerID: workerID,
		LeaseToken: token, FencingToken: fencing, TTL: 30 * time.Second,
	}
}

type mutableOperationClock struct{ now time.Time }

func (clock *mutableOperationClock) Now() time.Time { return clock.now }
