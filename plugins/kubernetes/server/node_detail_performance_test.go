package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func nodeDetailManyOwners(count int) ([]corev1.Pod, []runtime.Object) {
	pods := make([]corev1.Pod, 0, count)
	objects := make([]runtime.Object, 0, count*2)
	for i := 0; i < count; i++ {
		name, rs := fmt.Sprintf("app-%d", i), fmt.Sprintf("rs-%d", i)
		pods = append(pods, corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: name, UID: types.UID("pod-" + name), OwnerReferences: nodeDetailOwner("ReplicaSet", rs, rs)}, Spec: corev1.PodSpec{NodeName: "worker"}})
		objects = append(objects,
			&appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: rs, UID: types.UID(rs), OwnerReferences: nodeDetailOwner("Deployment", name, name)}},
			&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: name, UID: types.UID(name)}},
		)
	}
	return pods, objects
}

func TestNodeDetailBatchOwnersAvoidPerPodRequests(t *testing.T) {
	pods, objects := nodeDetailManyOwners(80)
	client := fake.NewSimpleClientset(objects...)
	r := newPodWorkloadResolver(context.Background(), client, 4)
	r.prefetchPodOwners(pods)
	for i := range pods {
		got := r.resolve(&pods[i])
		if got.Ref == nil || got.Ref.Name != pods[i].Name {
			t.Fatalf("incorrect owner: %#v", got)
		}
	}
	if len(client.Actions()) != 2 {
		t.Fatalf("80 owners should use two namespace lists, got %d calls", len(client.Actions()))
	}
	for _, action := range client.Actions() {
		if action.GetVerb() != "list" || action.GetNamespace() != "apps" {
			t.Fatalf("unexpected scope/verb: %#v", action)
		}
	}
	pods[0].OwnerReferences[0].UID = "replaced"
	if got := r.resolve(&pods[0]); got.Ref != nil {
		t.Fatal("batch cache bypassed UID validation")
	}
}

func TestNodeDetailBatchOwnersPreserveGetOnlyPermissions(t *testing.T) {
	pods, objects := nodeDetailManyOwners(3)
	client := fake.NewSimpleClientset(objects...)
	client.PrependReactor("list", "*", func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(action.GetResource().GroupResource(), "", errors.New("GET only"))
	})
	client.PrependReactor("get", "deployments", func(action k8stesting.Action) (bool, runtime.Object, error) {
		if action.(k8stesting.GetAction).GetName() == "app-1" {
			return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "deployments"}, "app-1", errors.New("denied"))
		}
		return false, nil, nil
	})
	r := newPodWorkloadResolver(context.Background(), client, 4)
	r.prefetchPodOwners(pods)
	for i := range pods {
		got := r.resolve(&pods[i])
		if (got.Ref != nil) != (i != 1) {
			t.Fatalf("GET permissions not respected for %d: %#v", i, got)
		}
	}
}

func TestNodeDetailBatchOwnersFollowPagination(t *testing.T) {
	pods, objects := nodeDetailManyOwners(3)
	client := fake.NewSimpleClientset(objects...)
	pages := 0
	client.PrependReactor("list", "replicasets", func(action k8stesting.Action) (bool, runtime.Object, error) {
		opts := action.(k8stesting.ListActionImpl).ListOptions
		pages++
		if opts.Continue == "" {
			return true, &appsv1.ReplicaSetList{ListMeta: metav1.ListMeta{Continue: "next"}, Items: []appsv1.ReplicaSet{*objects[0].(*appsv1.ReplicaSet)}}, nil
		}
		if opts.Continue != "next" {
			t.Fatalf("wrong cursor: %q", opts.Continue)
		}
		return true, &appsv1.ReplicaSetList{Items: []appsv1.ReplicaSet{*objects[2].(*appsv1.ReplicaSet), *objects[4].(*appsv1.ReplicaSet)}}, nil
	})
	r := newPodWorkloadResolver(context.Background(), client, 4)
	r.prefetchPodOwners(pods)
	for i := range pods {
		if r.resolve(&pods[i]).Ref == nil {
			t.Fatalf("missing paginated owner %d", i)
		}
	}
	if pages != 2 || len(client.Actions()) != 3 {
		t.Fatalf("pagination performed unnecessary calls: %d", len(client.Actions()))
	}
}

func TestNodeDetailWorkloadEndpointChecksNodeUIDAndSelector(t *testing.T) {
	pods, objects := nodeDetailManyOwners(3)
	objects = append(objects, &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "worker", UID: "node-uid"}})
	for i := range pods {
		objects = append(objects, &pods[i])
	}
	client := fake.NewSimpleClientset(objects...)
	if _, err := readNodePodWorkloads(context.Background(), client, 4, "worker", "old-uid"); !apierrors.IsConflict(err) {
		t.Fatalf("expected UID conflict: %v", err)
	}
	if len(client.Actions()) != 1 {
		t.Fatal("stale node triggered pod/controller reads")
	}
	client.ClearActions()
	client.PrependReactor("list", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		if action.(k8stesting.ListAction).GetListRestrictions().Fields.String() != "spec.nodeName=worker" {
			t.Fatal("unscoped Pod query")
		}
		return false, nil, nil
	})
	result, err := readNodePodWorkloads(context.Background(), client, 4, "worker", "node-uid")
	if err != nil || len(result) != 3 {
		t.Fatalf("result count %d: %v", len(result), err)
	}
	if len(client.Actions()) != 4 {
		t.Fatalf("expected node + Pods + two owner lists, got %d", len(client.Actions()))
	}
}

func TestNodeDetailMetadataDoesNotInventUsageOrPodCount(t *testing.T) {
	node := &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "worker", UID: "uid", Annotations: map[string]string{"projectcalico.org/IPv4IPIPTunnelAddr": "10.0.0.1"}}}
	encoded, err := json.Marshal(nodeMetadata(node))
	if err != nil {
		t.Fatal(err)
	}
	var result map[string]any
	if err := json.Unmarshal(encoded, &result); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"podCount", "cpuUsed", "memoryUsed"} {
		if _, exists := result[key]; exists {
			t.Fatalf("unknown %s reported as zero", key)
		}
	}
	if result["uid"] != "uid" || result["name"] != "worker" {
		t.Fatal("node identity lost")
	}
	encoded, _ = json.Marshal(NodeInfo{NodeMetadata: nodeMetadata(node), PodCount: 4})
	_ = json.Unmarshal(encoded, &result)
	if result["podCount"] != float64(4) || result["name"] != "worker" {
		t.Fatal("list response compatibility broken")
	}
}
