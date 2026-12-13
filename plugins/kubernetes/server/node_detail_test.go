package server

import (
	"context"
	"errors"
	"reflect"
	"testing"

	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func detailResources(cpu, memory string) corev1.ResourceList {
	return corev1.ResourceList{corev1.ResourceCPU: resource.MustParse(cpu), corev1.ResourceMemory: resource.MustParse(memory)}
}

func TestNodeDetailPodResourcesIncludeInitSidecarAndOverhead(t *testing.T) {
	always := corev1.ContainerRestartPolicyAlways
	pod := &corev1.Pod{Spec: corev1.PodSpec{
		Containers: []corev1.Container{
			{Resources: corev1.ResourceRequirements{Requests: detailResources("200m", "100Mi"), Limits: detailResources("1", "500Mi")}},
			{Resources: corev1.ResourceRequirements{Requests: detailResources("100m", "50Mi")}},
		},
		InitContainers: []corev1.Container{
			{RestartPolicy: &always, Resources: corev1.ResourceRequirements{Requests: detailResources("100m", "50Mi"), Limits: detailResources("200m", "100Mi")}},
			{Resources: corev1.ResourceRequirements{Requests: detailResources("800m", "300Mi"), Limits: detailResources("2", "1Gi")}},
		},
		Overhead: detailResources("10m", "10Mi"),
	}}
	want := PodResourceAllocation{CPURequestMilli: 910, CPULimitMilli: 2210, MemoryRequestBytes: 360 * 1024 * 1024, MemoryLimitBytes: 1134 * 1024 * 1024, CPUUnbounded: true, MemoryUnbounded: true}
	if got := podResourceAllocation(pod); got != want {
		t.Fatalf("resources = %#v, want %#v", got, want)
	}
	pod.Spec.Resources = &corev1.ResourceRequirements{Requests: detailResources("1500m", "2Gi"), Limits: detailResources("3", "4Gi")}
	got := podResourceAllocation(pod)
	if got.CPURequestMilli != 1510 || got.CPULimitMilli != 3010 || got.MemoryRequestBytes != (2048+10)*1024*1024 || got.CPUUnbounded || got.MemoryUnbounded {
		t.Fatalf("Pod-level resources not respected: %#v", got)
	}
}

func TestNodeDetailUnsetLimitsStayUnboundedWithOverhead(t *testing.T) {
	pod := &corev1.Pod{Spec: corev1.PodSpec{Containers: []corev1.Container{{}}, Overhead: detailResources("10m", "1Mi")}}
	got := podResourceAllocation(pod)
	if got.CPULimitMilli != 0 || got.MemoryLimitBytes != 0 || !got.CPUUnbounded || !got.MemoryUnbounded {
		t.Fatalf("missing limits presented as bounded: %#v", got)
	}
}

func TestNodeDetailImagesPreserveAliasesAndSortWithoutMutatingNode(t *testing.T) {
	node := &corev1.Node{Status: corev1.NodeStatus{Images: []corev1.ContainerImage{{Names: []string{"image:tag", "image@sha256:123"}, SizeBytes: 5}, {Names: []string{"large:tag"}, SizeBytes: 10}}}}
	original := node.DeepCopy()
	images := reportedNodeImages(node)
	if images[0].SizeBytes != 10 || !reflect.DeepEqual(images[1].Names, original.Status.Images[0].Names) || !reflect.DeepEqual(node, original) {
		t.Fatalf("unexpected images: %#v", images)
	}
	if reportedNodeImages(&corev1.Node{}) == nil {
		t.Fatal("empty images should serialize as []")
	}
}

func TestNodeDetailEvictionPreservesUIDGraceAndPDBRejection(t *testing.T) {
	for _, rejection := range []error{nil, apierrors.NewTooManyRequests("PDB blocks eviction", 3), apierrors.NewForbidden(schema.GroupResource{Resource: "pods/eviction"}, "app", errors.New("denied"))} {
		pod := drainTestPod("app")
		client := drainTestClient(pod)
		calls := 0
		drainTestEvictions(client, func(eviction *policyv1.Eviction) error {
			calls++
			if eviction.DeleteOptions.Preconditions == nil || *eviction.DeleteOptions.Preconditions.UID != pod.UID || eviction.DeleteOptions.GracePeriodSeconds != nil {
				t.Fatalf("unsafe eviction: %#v", eviction)
			}
			return rejection
		})
		err := evictNodePod(context.Background(), client, "worker-1", "apps", "app", EvictNodePodRequest{UID: pod.UID})
		if err != rejection || calls != 1 {
			t.Fatalf("rejection swallowed or retried: %v, calls=%d", err, calls)
		}
		assertDrainNeverDeletes(t, client)
	}
}

func TestNodeDetailEvictionBlocksStaleIdentityAndUnconfirmedRisks(t *testing.T) {
	for _, name := range []string{"staleUID", "wrongNode", "static", "terminating", "unmanaged", "localData"} {
		t.Run(name, func(t *testing.T) {
			pod := drainTestPod("app")
			req := EvictNodePodRequest{UID: pod.UID}
			switch name {
			case "staleUID":
				req.UID = "old-uid"
			case "wrongNode":
				pod.Spec.NodeName = "another-node"
			case "static":
				pod.Annotations = map[string]string{corev1.MirrorPodAnnotationKey: "hash"}
			case "terminating":
				now := metav1.Now()
				pod.DeletionTimestamp = &now
			case "unmanaged":
				pod.OwnerReferences = nil
			case "localData":
				pod.Spec.Volumes = []corev1.Volume{{VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}}}
			}
			client := drainTestClient(pod)
			if err := evictNodePod(context.Background(), client, "worker-1", "apps", "app", req); err == nil {
				t.Fatal("unsafe eviction accepted")
			}
			for _, action := range client.Actions() {
				if action.GetVerb() != "get" {
					t.Fatalf("unexpected mutation: %#v", action)
				}
			}
		})
	}
}

func TestNodeDetailEvictionAllowsExplicitLocalAndUnmanagedConfirmation(t *testing.T) {
	pod := drainTestPod("app")
	pod.OwnerReferences = nil
	pod.Spec.Volumes = []corev1.Volume{{VolumeSource: corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: "/data"}}}}
	client := drainTestClient(pod)
	calls := 0
	drainTestEvictions(client, func(*policyv1.Eviction) error { calls++; return nil })
	if err := evictNodePod(context.Background(), client, "worker-1", "apps", "app", EvictNodePodRequest{UID: pod.UID, AllowUnmanaged: true, DeleteLocalData: true}); err != nil || calls != 1 {
		t.Fatalf("confirmed eviction failed: %v", err)
	}
}
