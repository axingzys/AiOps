package server

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func drainTestPod(name string) *corev1.Pod {
	controller := true
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "apps", UID: types.UID(name + "-uid"), OwnerReferences: []metav1.OwnerReference{{Kind: "ReplicaSet", Name: "app", UID: "owner", Controller: &controller}}},
		Spec:       corev1.PodSpec{NodeName: "worker-1"}, Status: corev1.PodStatus{Phase: corev1.PodRunning},
	}
}

func drainTestSettings(t *testing.T) nodeDrainSettings {
	t.Helper()
	settings, err := (NodeDrainOptions{}).settings()
	if err != nil {
		t.Fatal(err)
	}
	settings.pollInterval = time.Millisecond
	return settings
}

func drainTestClient(pods ...*corev1.Pod) *fake.Clientset {
	objects := []runtime.Object{&corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "worker-1", UID: "node-uid", ResourceVersion: "1"}}}
	for _, pod := range pods {
		objects = append(objects, pod)
	}
	return fake.NewSimpleClientset(objects...)
}

func drainTestEvictions(client *fake.Clientset, reactor func(*policyv1.Eviction) error) {
	client.PrependReactor("create", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		if action.GetSubresource() != "eviction" {
			return false, nil, nil
		}
		eviction := action.(k8stesting.CreateAction).GetObject().(*policyv1.Eviction)
		return true, eviction, reactor(eviction)
	})
}

func drainTestForgetPod(client *fake.Clientset, eviction *policyv1.Eviction) error {
	return client.Tracker().Delete(schema.GroupVersionResource{Version: "v1", Resource: "pods"}, eviction.Namespace, eviction.Name)
}

func assertDrainNeverDeletes(t *testing.T, client *fake.Clientset) {
	t.Helper()
	for _, action := range client.Actions() {
		if action.GetVerb() == "delete" || action.GetVerb() == "delete-collection" {
			t.Fatalf("drain issued direct deletion: %#v", action)
		}
	}
}

func TestNodeDrainCordonBeforeEvictionAndWaitForRemoval(t *testing.T) {
	pod := drainTestPod("app-1")
	daemon := drainTestPod("daemon")
	daemon.OwnerReferences[0].Kind = "DaemonSet"
	mirror := drainTestPod("static")
	mirror.Annotations = map[string]string{corev1.MirrorPodAnnotationKey: "hash"}
	other := drainTestPod("other")
	other.Spec.NodeName = "worker-2"
	client := drainTestClient(pod, daemon, mirror, other)
	actualEvictions := 0
	drainTestEvictions(client, func(eviction *policyv1.Eviction) error {
		if eviction.Name != pod.Name || eviction.DeleteOptions.Preconditions == nil || *eviction.DeleteOptions.Preconditions.UID != pod.UID {
			t.Fatalf("unexpected eviction target: %#v", eviction)
		}
		if eviction.DeleteOptions.GracePeriodSeconds != nil {
			t.Fatal("default should preserve the Pod grace period")
		}
		node, _ := client.Tracker().Get(schema.GroupVersionResource{Version: "v1", Resource: "nodes"}, "", "worker-1")
		if len(eviction.DeleteOptions.DryRun) > 0 {
			if node.(*corev1.Node).Spec.Unschedulable {
				t.Fatal("dry-run should precede cordon")
			}
			return nil
		}
		if !node.(*corev1.Node).Spec.Unschedulable {
			t.Fatal("actual eviction preceded cordon")
		}
		actualEvictions++
		return drainTestForgetPod(client, eviction)
	})
	settings := drainTestSettings(t)
	settings.force = true // Must not turn ignored DaemonSets into eviction targets.
	result := drainNode(context.Background(), client, "worker-1", settings)
	if !result.Success || !result.Cordoned || result.OriginallyUnschedulable || result.EvictedPods != 1 || actualEvictions != 1 || len(result.Pods) != 3 || result.WorkloadHealth != "not_checked" {
		t.Fatalf("unexpected drain result: %#v", result)
	}
	assertDrainNeverDeletes(t, client)
}

func TestNodeDrainPreflightBlocksUnsafePodsWithoutMutation(t *testing.T) {
	for _, test := range []struct {
		name   string
		mutate func(*corev1.Pod, *nodeDrainSettings)
	}{
		{"unmanaged", func(p *corev1.Pod, _ *nodeDrainSettings) { p.OwnerReferences = nil }},
		{"emptyDir", func(p *corev1.Pod, _ *nodeDrainSettings) {
			p.Spec.Volumes = []corev1.Volume{{Name: "data", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}}}
		}},
		{"hostPath", func(p *corev1.Pod, _ *nodeDrainSettings) {
			p.Spec.Volumes = []corev1.Volume{{Name: "data", VolumeSource: corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: "/data"}}}}
		}},
		{"daemonNotIgnored", func(p *corev1.Pod, s *nodeDrainSettings) {
			p.OwnerReferences[0].Kind = "DaemonSet"
			s.ignoreDaemonsets = false
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			pod, settings := drainTestPod("unsafe"), drainTestSettings(t)
			test.mutate(pod, &settings)
			client := drainTestClient(pod)
			result := drainNode(context.Background(), client, "worker-1", settings)
			if result.Success || result.Cordoned || len(result.Pods) != 1 || result.Pods[0].Status != "blocked" {
				t.Fatalf("unsafe preflight = %#v", result)
			}
			for _, action := range client.Actions() {
				if action.GetVerb() != "get" && action.GetVerb() != "list" {
					t.Fatalf("unsafe preflight mutated state: %#v", action)
				}
			}
		})
	}
}

func TestNodeDrainPreflightPDBAndForbiddenAreExplicitFailures(t *testing.T) {
	for _, rejection := range []error{
		apierrors.NewTooManyRequests("Cannot evict pod as it would violate the pod's disruption budget", 1),
		apierrors.NewForbidden(schema.GroupResource{Resource: "pods/eviction"}, "app-1", errors.New("denied")),
	} {
		client := drainTestClient(drainTestPod("app-1"))
		drainTestEvictions(client, func(eviction *policyv1.Eviction) error {
			if len(eviction.DeleteOptions.DryRun) == 0 {
				t.Fatal("blocked preflight must not issue a real eviction")
			}
			return rejection
		})
		result := drainNode(context.Background(), client, "worker-1", drainTestSettings(t))
		if result.Success || result.Cordoned || result.Pods[0].Status != "blocked" || !strings.Contains(result.Pods[0].Message, rejection.Error()) {
			t.Fatalf("preflight rejection not reported: %#v", result)
		}
		assertDrainNeverDeletes(t, client)
	}
}

func TestNodeDrainPDBRaceRetriesEvictionInsteadOfDeleting(t *testing.T) {
	client := drainTestClient(drainTestPod("app-1"))
	attempts := 0
	drainTestEvictions(client, func(eviction *policyv1.Eviction) error {
		if len(eviction.DeleteOptions.DryRun) > 0 {
			return nil
		}
		attempts++
		if attempts == 1 {
			return apierrors.NewTooManyRequests("PDB temporarily blocks eviction", 0)
		}
		return drainTestForgetPod(client, eviction)
	})
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	result := drainNode(ctx, client, "worker-1", drainTestSettings(t))
	if !result.Success || attempts != 2 {
		t.Fatalf("retry result = %#v; attempts=%d", result, attempts)
	}
	assertDrainNeverDeletes(t, client)
}

func TestNodeDrainPartialEvictionFailureIsNotSuccess(t *testing.T) {
	client := drainTestClient(drainTestPod("a"), drainTestPod("b"))
	drainTestEvictions(client, func(eviction *policyv1.Eviction) error {
		if len(eviction.DeleteOptions.DryRun) > 0 {
			return nil
		}
		if eviction.Name == "b" {
			return apierrors.NewForbidden(schema.GroupResource{Resource: "pods/eviction"}, "b", errors.New("access revoked"))
		}
		return drainTestForgetPod(client, eviction)
	})
	result := drainNode(context.Background(), client, "worker-1", drainTestSettings(t))
	if result.Success || !result.Cordoned || result.EvictedPods != 1 {
		t.Fatalf("partial failure = %#v", result)
	}
	found := false
	for _, pod := range result.Pods {
		found = found || pod.Name == "b" && pod.Status == "failed"
	}
	if !found {
		t.Fatalf("missing per-Pod error: %#v", result.Pods)
	}
	assertDrainNeverDeletes(t, client)
}

func TestNodeDrainTimeoutKeepsNodeCordonedAndDoesNotClaimRemoval(t *testing.T) {
	for _, blocked := range []bool{false, true} {
		t.Run(map[bool]string{false: "acceptedButStillTerminating", true: "PDBBlockedAfterPreflight"}[blocked], func(t *testing.T) {
			client := drainTestClient(drainTestPod("app-1"))
			drainTestEvictions(client, func(eviction *policyv1.Eviction) error {
				if blocked && len(eviction.DeleteOptions.DryRun) == 0 {
					return apierrors.NewTooManyRequests("PDB exhausted", 0)
				}
				return nil // Eviction accepted, but the Pod has not disappeared.
			})
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
			defer cancel()
			result := drainNode(ctx, client, "worker-1", drainTestSettings(t))
			if result.Success || !result.TimedOut || !result.Cordoned || result.EvictedPods != 0 || result.Pods[0].Status != "incomplete" {
				t.Fatalf("timeout = %#v", result)
			}
			if blocked && !strings.Contains(result.Pods[0].Message, "PDB") {
				t.Fatalf("missing PDB cause: %#v", result)
			}
			assertDrainNeverDeletes(t, client)
		})
	}
}

func TestNodeDrainCancellationBeforeStartDoesNotMutate(t *testing.T) {
	client := drainTestClient(drainTestPod("app-1"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result := drainNode(ctx, client, "worker-1", drainTestSettings(t))
	if result.Success || len(client.Actions()) > 0 {
		t.Fatalf("canceled request = %#v actions=%#v", result, client.Actions())
	}
}

func TestNodeDrainCordonFailureDoesNotEvict(t *testing.T) {
	client := drainTestClient(drainTestPod("app-1"))
	client.PrependReactor("update", "nodes", func(k8stesting.Action) (bool, runtime.Object, error) { return true, nil, errors.New("cannot cordon") })
	drainTestEvictions(client, func(eviction *policyv1.Eviction) error {
		if len(eviction.DeleteOptions.DryRun) == 0 {
			t.Fatal("evicted without cordon")
		}
		return nil
	})
	result := drainNode(context.Background(), client, "worker-1", drainTestSettings(t))
	if result.Success || result.Cordoned {
		t.Fatalf("cordon failure = %#v", result)
	}
}

func TestNodeDrainRecreatedPodOnNodePreventsSuccess(t *testing.T) {
	client := drainTestClient(drainTestPod("app-1"))
	drainTestEvictions(client, func(eviction *policyv1.Eviction) error {
		if len(eviction.DeleteOptions.DryRun) > 0 {
			return nil
		}
		if err := drainTestForgetPod(client, eviction); err != nil {
			return err
		}
		replacement := drainTestPod("app-1")
		replacement.UID = "replacement-uid"
		return client.Tracker().Create(schema.GroupVersionResource{Version: "v1", Resource: "pods"}, replacement, replacement.Namespace)
	})
	result := drainNode(context.Background(), client, "worker-1", drainTestSettings(t))
	if result.Success || result.Pods[len(result.Pods)-1].Status != "remaining" {
		t.Fatalf("missed new Pod: %#v", result)
	}
	assertDrainNeverDeletes(t, client)
}

func TestNodeDrainBatchStopsBeforeNextNodeOnFailure(t *testing.T) {
	pod := drainTestPod("unmanaged")
	pod.OwnerReferences = nil
	client := drainTestClient(pod)
	results := drainNodes(context.Background(), client, []string{"worker-1", "worker-2"}, drainTestSettings(t))
	if len(results) != 2 || results[0].Success || results[1].Success || !strings.Contains(results[1].Message, "未开始") {
		t.Fatalf("batch = %#v", results)
	}
	for _, action := range client.Actions() {
		if get, ok := action.(k8stesting.GetAction); ok && get.GetName() == "worker-2" {
			t.Fatal("started next node after failure")
		}
	}
}

func TestNodeDrainOptionsRejectUnboundedTimeout(t *testing.T) {
	for _, value := range []int{-1, 301} {
		if _, err := (NodeDrainOptions{Timeout: value}).settings(); err == nil {
			t.Fatalf("accepted timeout %d", value)
		}
	}
}
