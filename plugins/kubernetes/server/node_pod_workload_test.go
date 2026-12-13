package server

import (
	"context"
	"errors"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func nodeDetailOwner(kind, name, uid string) []metav1.OwnerReference {
	controller := true
	group, _ := podWorkloadResource(kind)
	return []metav1.OwnerReference{{APIVersion: group + "/v1", Kind: kind, Name: name, UID: types.UID(uid), Controller: &controller}}
}

func TestNodeDetailWorkloadResolvesControllerChainsWithRequestCache(t *testing.T) {
	for _, chain := range []string{"Deployment", "CronJob"} {
		t.Run(chain, func(t *testing.T) {
			root := metav1.ObjectMeta{Namespace: "apps", Name: "api", UID: "root", ResourceVersion: "7"}
			middle := metav1.ObjectMeta{Namespace: "apps", Name: "api-run", UID: "middle", OwnerReferences: nodeDetailOwner(chain, "api", "root")}
			var objects []runtime.Object
			kind := "ReplicaSet"
			if chain == "Deployment" {
				objects = []runtime.Object{&appsv1.Deployment{ObjectMeta: root}, &appsv1.ReplicaSet{ObjectMeta: middle}}
			} else {
				kind = "Job"
				objects = []runtime.Object{&batchv1.CronJob{ObjectMeta: root}, &batchv1.Job{ObjectMeta: middle}}
			}
			client := fake.NewSimpleClientset(objects...)
			resolver := newPodWorkloadResolver(context.Background(), client, 4)
			pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", OwnerReferences: nodeDetailOwner(kind, "api-run", "middle")}}
			for i := 0; i < 3; i++ {
				got := resolver.resolve(pod)
				if got.Status != "ready" || got.Ref == nil || got.Ref.Kind != chain || got.Ref.Name != "api" || got.Ref.UID != "root" || got.Ref.Namespace != "apps" || got.Ref.ClusterID != 4 || got.Ref.ResourceVersion != "7" {
					t.Fatalf("incorrect chain: %#v", got)
				}
			}
			if len(client.Actions()) != 2 {
				t.Fatalf("expected one read per shared owner, got %d", len(client.Actions()))
			}
			// A same-name ownerReference to another incarnation must not use the cached target.
			pod.OwnerReferences[0].UID = "replacement"
			if got := resolver.resolve(pod); got.Ref != nil || got.Status != "unavailable" {
				t.Fatalf("stale UID linked to cached resource: %#v", got)
			}
		})
	}
}

func TestNodeDetailWorkloadDirectControllersAndNamespaces(t *testing.T) {
	for _, kind := range []string{"Deployment", "StatefulSet", "DaemonSet", "Job", "CronJob"} {
		t.Run(kind, func(t *testing.T) {
			meta := metav1.ObjectMeta{Namespace: "apps", Name: "same-name", UID: "correct"}
			var object runtime.Object
			switch kind {
			case "Deployment":
				object = &appsv1.Deployment{ObjectMeta: meta}
			case "StatefulSet":
				object = &appsv1.StatefulSet{ObjectMeta: meta}
			case "DaemonSet":
				object = &appsv1.DaemonSet{ObjectMeta: meta}
			case "Job":
				object = &batchv1.Job{ObjectMeta: meta}
			case "CronJob":
				object = &batchv1.CronJob{ObjectMeta: meta}
			}
			client := fake.NewSimpleClientset(object)
			resolver := newPodWorkloadResolver(context.Background(), client, 4)
			pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", OwnerReferences: nodeDetailOwner(kind, meta.Name, string(meta.UID))}}
			if got := resolver.resolve(pod); got.Ref == nil || got.Ref.Kind != kind {
				t.Fatalf("direct controller unavailable: %#v", got)
			}
			pod.Namespace = "other"
			if got := resolver.resolve(pod); got.Ref != nil || got.Status != "unavailable" {
				t.Fatalf("cross-namespace cache leaked target: %#v", got)
			}
		})
	}
}

func TestNodeDetailWorkloadDoesNotLinkUnreadableOrRebuiltParents(t *testing.T) {
	for _, problem := range []string{"forbidden", "missing", "rebuilt", "rebuiltAncestor", "expired", "wrongGroup", "missingUID"} {
		t.Run(problem, func(t *testing.T) {
			pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", OwnerReferences: nodeDetailOwner("ReplicaSet", "rs", "rs-uid")}}
			rs := &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Name: "rs", Namespace: "apps", UID: "rs-uid", OwnerReferences: nodeDetailOwner("Deployment", "app", "app-uid")}}
			app := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "app", Namespace: "apps", UID: "app-uid"}}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch problem {
			case "rebuilt":
				rs.UID = "new-rs"
			case "rebuiltAncestor":
				app.UID = "new-app"
			case "expired":
				cancel()
			case "wrongGroup":
				pod.OwnerReferences[0].APIVersion = "custom.example/v1"
			case "missingUID":
				pod.OwnerReferences[0].UID = ""
			}
			client := fake.NewSimpleClientset(rs, app)
			if problem == "forbidden" || problem == "missing" {
				client.PrependReactor("get", "deployments", func(k8stesting.Action) (bool, runtime.Object, error) {
					if problem == "missing" {
						return true, nil, apierrors.NewNotFound(schema.GroupResource{Resource: "deployments"}, "app")
					}
					return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "deployments"}, "app", errors.New("denied"))
				})
			}
			got := newPodWorkloadResolver(ctx, client, 4).resolve(pod)
			if got.Ref != nil || got.Status == "ready" || got.Message == "" {
				t.Fatalf("unverified target exposed: %#v", got)
			}
			if (problem == "expired" || problem == "wrongGroup" || problem == "missingUID") && len(client.Actions()) != 0 {
				t.Fatal("invalid lookup still contacted Kubernetes")
			}
		})
	}
}

func TestNodeDetailWorkloadDistinguishesIndependentStaticAndUnsupported(t *testing.T) {
	client := fake.NewSimpleClientset()
	resolver := newPodWorkloadResolver(context.Background(), client, 4)
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "apps"}}
	if got := resolver.resolve(pod); got.Status != "standalone" || got.Ref != nil {
		t.Fatalf("independent pod: %#v", got)
	}
	pod.OwnerReferences = nodeDetailOwner("CustomController", "controller", "controller-uid")
	if got := resolver.resolve(pod); got.Status != "unsupported" || got.Ref != nil {
		t.Fatalf("custom controller incorrectly linked: %#v", got)
	}
	pod.Annotations = map[string]string{corev1.MirrorPodAnnotationKey: "mirror"}
	if got := resolver.resolve(pod); got.Status != "static" || got.Ref != nil {
		t.Fatalf("static pod: %#v", got)
	}
	if len(client.Actions()) != 0 {
		t.Fatal("non-workload pod should not trigger lookups")
	}
}
