package service

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func TestStorageWorkbenchV2CoverageAndMissingFilterUseActualBytes(t *testing.T) {
	class := "fast"
	block := corev1.PersistentVolumeBlock
	objects := []runtime.Object{&storagev1.StorageClass{ObjectMeta: metav1.ObjectMeta{Name: class}}}
	for _, name := range []string{"zero", "missing", "partial", "block", "pending"} {
		pvc := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "prod", CreationTimestamp: metav1.Now()}, Spec: corev1.PersistentVolumeClaimSpec{StorageClassName: &class}, Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound}}
		if name == "block" {
			pvc.Spec.VolumeMode = &block
		}
		if name == "pending" {
			pvc.Status.Phase = corev1.ClaimPending
		}
		objects = append(objects, pvc)
	}
	client := fake.NewSimpleClientset(objects...)
	zero, used, zeroBytes := 0.0, int64(10), int64(0)
	loader := func(context.Context, []StorageWorkbenchV2UsageTarget) (map[string]StorageRuntimeUsage, StorageWorkbenchV2MetricsStatus) {
		return map[string]StorageRuntimeUsage{
			"prod/zero":    {Status: "partial", UsagePercent: &zero, UsedBytes: &zeroBytes, Scope: "pvc"},
			"prod/partial": {Status: "partial", UsedBytes: &used, Reason: "partial_metrics"},
		}, StorageWorkbenchV2MetricsStatus{Prometheus: "ok", Metrics: "partial"}
	}
	svc := NewStorageWorkbenchV2Service()
	policies, err := svc.ListPolicies(context.Background(), client, StorageWorkbenchV2PolicyQuery{}, loader)
	if err != nil {
		t.Fatal(err)
	}
	policy := policies.Items[0]
	if policy.UsageTotal != 3 || policy.UsageCollected != 1 || policy.UsageUnsupported != 1 || len(policy.DataGaps) != 2 {
		t.Fatalf("coverage must exclude Pending/Block and count zero percent as observed: %+v", policy)
	}
	if policy.AttentionCount != 0 {
		t.Fatalf("missing metrics must not become a resource finding: %+v", policy)
	}
	page, err := svc.ListVolumes(context.Background(), client, StorageWorkbenchV2VolumeQuery{StorageClass: class, Usage: "missing", PageSize: 1}, loader)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 2 || len(page.Items) != 1 || len(page.Items[0].DataGaps) != 1 {
		t.Fatalf("missing filter must run before pagination and retain reasons: %+v", page)
	}
	if page.Summary.UsageTotal != 3 || page.Summary.UsageCollected != 1 || page.Summary.Total != 5 {
		t.Fatalf("summary must retain scoped coverage while filtering missing volumes: %+v", page.Summary)
	}
}

func TestStorageWorkbenchV2PermissionGapsRemainDistinctFromUsageGaps(t *testing.T) {
	for _, resource := range []string{"pods", "persistentvolumes", "persistentvolumeclaims"} {
		t.Run(resource, func(t *testing.T) {
			client := newStorageWorkbenchV2Fixture(t)
			client.PrependReactor("list", resource, func(ktesting.Action) (bool, runtime.Object, error) {
				return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: resource}, "", nil)
			})
			page, err := NewStorageWorkbenchV2Service().ListPolicies(context.Background(), client, StorageWorkbenchV2PolicyQuery{}, nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, policy := range page.Items {
				if len(policy.DataGaps) == 0 || policy.DataGaps[0].Count != 0 || policy.DataGaps[0].Suggestion == "" {
					t.Fatalf("policy must explain invisible data without inventing affected volume counts: %+v", policy)
				}
			}
		})
	}
}
