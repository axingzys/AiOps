package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func storageV3CoverageFixture() (*fake.Clientset, StorageWorkbenchV2UsageLoader) {
	class := "nfs-client"
	objects := []runtime.Object{&storagev1.StorageClass{ObjectMeta: metav1.ObjectMeta{Name: class, UID: "class-uid"}, Provisioner: "cluster.local/nfs-subdir-external-provisioner"}}
	usage := map[string]StorageRuntimeUsage{}
	for i := 0; i < 23; i++ {
		name := fmt.Sprintf("data-%02d", i)
		uid := types.UID(name)
		objects = append(objects,
			&corev1.PersistentVolumeClaim{
				ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "prod", UID: uid},
				Spec:       corev1.PersistentVolumeClaimSpec{StorageClassName: &class, VolumeName: name, Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("10Gi")}}},
				Status:     corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound},
			},
			&corev1.PersistentVolume{
				ObjectMeta: metav1.ObjectMeta{Name: name, UID: types.UID("pv-" + name)},
				Spec:       corev1.PersistentVolumeSpec{StorageClassName: class, ClaimRef: &corev1.ObjectReference{Name: name, Namespace: "prod", UID: uid}, Capacity: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("10Gi")}},
				Status:     corev1.PersistentVolumeStatus{Phase: corev1.VolumeBound},
			},
		)
		if i < 6 {
			continue
		}
		objects = append(objects, &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "app-" + name, Namespace: "prod"},
			Spec:       corev1.PodSpec{Volumes: []corev1.Volume{{Name: "data", VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: name}}}}},
			Status:     corev1.PodStatus{Phase: corev1.PodRunning},
		})
		percent := 50.0
		used, capacity := int64(5*1024*1024*1024), int64(10*1024*1024*1024)
		usage["prod/"+name] = StorageRuntimeUsage{Status: "collected", UsagePercent: &percent, UsedBytes: &used, CapacityBytes: &capacity, Scope: "backend", SharedBackend: true}
	}
	return fake.NewSimpleClientset(objects...), func(context.Context, []StorageWorkbenchV2UsageTarget) (map[string]StorageRuntimeUsage, StorageWorkbenchV2MetricsStatus) {
		return usage, StorageWorkbenchV2MetricsStatus{Prometheus: "ok", Metrics: "partial"}
	}
}

func TestStorageV3ClassesCoverageMatchesMissingVolumeDrilldown(t *testing.T) {
	k, loader := storageV3CoverageFixture()
	svc := NewStorageV3Service()
	classes, err := svc.ListClasses(context.Background(), k, StorageWorkbenchV2PolicyQuery{ClusterID: 4}, loader)
	if err != nil {
		t.Fatal(err)
	}
	if len(classes.Items) != 1 {
		t.Fatalf("expected one storage class: %+v", classes)
	}
	policy := classes.Items[0]
	if policy.Ref.ClusterID != 4 || policy.VolumeCount != 23 || policy.UsageCollected != 0 || policy.UsageTotal != 23 || policy.UsageBackendOnly != 17 || policy.UsageUnavailable != 6 {
		t.Fatalf("class must distinguish zero actual measurements, 17 backend samples and 6 unavailable: %+v", policy)
	}
	if classes.DataStatus.Prometheus != "ok" || classes.DataStatus.Metrics != "partial" || classes.DataStatus.Consumers != "collected" || classes.DataStatus.KubernetesAPI != "ok" {
		t.Fatalf("successful observations must not be reported as missing configuration or permissions: %+v", classes.DataStatus)
	}
	if len(policy.DataGaps) != 2 || policy.DataGaps[0].Code != "usage_metrics_missing" || policy.DataGaps[0].Count != 6 || policy.DataGaps[1].Count != 17 {
		t.Fatalf("backend-only observations and missing samples must remain distinct: %+v", policy.DataGaps)
	}
	volumes, err := svc.ListVolumes(context.Background(), k, 1, StorageV3VolumeQuery{StorageWorkbenchV2VolumeQuery: StorageWorkbenchV2VolumeQuery{ClusterID: 4, StorageClass: policy.Name, Usage: "missing", PageSize: 100}, VolumeType: "pvc"}, loader)
	if err != nil {
		t.Fatal(err)
	}
	if volumes.Total != 23 || len(volumes.Items) != 23 || volumes.Summary.UsageCollected != policy.UsageCollected || volumes.Summary.UsageTotal != policy.UsageTotal || volumes.DataStatus != classes.DataStatus {
		t.Fatalf("class coverage and drilldown must agree: policy=%+v volumes=%+v", policy, volumes)
	}
	for _, volume := range volumes.Items {
		if volume.ConsumerStatus != "collected" {
			t.Fatalf("missing actual usage must retain consumer observations: %+v", volume)
		}
	}
	for _, action := range k.Actions() {
		if action.GetVerb() != "list" {
			t.Fatalf("coverage collection must remain read-only: %s", action.GetVerb())
		}
	}
}

func TestStorageV3ClassesPreserveRealPermissionAndMetricFailures(t *testing.T) {
	t.Run("Pod denial does not discard observed metrics", func(t *testing.T) {
		k, loader := storageV3CoverageFixture()
		k.PrependReactor("list", "pods", func(ktesting.Action) (bool, runtime.Object, error) {
			return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "pods"}, "", errors.New("denied"))
		})
		page, err := NewStorageV3Service().ListClasses(context.Background(), k, StorageWorkbenchV2PolicyQuery{}, loader)
		if err != nil {
			t.Fatal(err)
		}
		if page.DataStatus.Consumers != "denied" || page.DataStatus.KubernetesAPI != "partial" || page.Items[0].UsageCollected != 0 || page.Items[0].UsageBackendOnly != 17 {
			t.Fatalf("permission failures must remain separate from available metrics: %+v", page)
		}
		found := false
		for _, gap := range page.Items[0].DataGaps {
			found = found || gap.Code == "pod_read_denied"
		}
		if !found {
			t.Fatal("real Pod permission denial was hidden")
		}
	})
	for _, tc := range []struct{ prometheus, metrics, gap string }{
		{"error", "error", "usage_metrics_error"},
		{"not_configured", "not_configured", "prometheus_not_configured"},
	} {
		t.Run(tc.prometheus, func(t *testing.T) {
			k, _ := storageV3CoverageFixture()
			loader := func(context.Context, []StorageWorkbenchV2UsageTarget) (map[string]StorageRuntimeUsage, StorageWorkbenchV2MetricsStatus) {
				return nil, StorageWorkbenchV2MetricsStatus{Prometheus: tc.prometheus, Metrics: tc.metrics}
			}
			page, err := NewStorageV3Service().ListClasses(context.Background(), k, StorageWorkbenchV2PolicyQuery{}, loader)
			if err != nil {
				t.Fatal(err)
			}
			policy := page.Items[0]
			if page.DataStatus.Prometheus != tc.prometheus || page.DataStatus.Metrics != tc.metrics || page.DataStatus.Consumers != "collected" || policy.UsageCollected != 0 || len(policy.DataGaps) != 1 || policy.DataGaps[0].Code != tc.gap || policy.DataGaps[0].Count != 23 {
				t.Fatalf("actual metric failure must explain all unavailable samples: status=%+v policy=%+v", page.DataStatus, policy)
			}
		})
	}
}

func TestStorageV3SnapshotIdentityScopeAndPartialRelationships(t *testing.T) {
	pvc := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "data", UID: "claim", ResourceVersion: "1"}, Spec: corev1.PersistentVolumeClaimSpec{VolumeName: "volume", Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("9007199254740993")}}}, Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound}}
	pv := &corev1.PersistentVolume{ObjectMeta: metav1.ObjectMeta{Name: "volume", UID: "pv"}, Spec: corev1.PersistentVolumeSpec{ClaimRef: &corev1.ObjectReference{Namespace: "ns", Name: "data", UID: pvc.UID}}, Status: corev1.PersistentVolumeStatus{Phase: corev1.VolumeBound}}
	k := fake.NewSimpleClientset(pvc, pv)
	s := NewStorageV3Service()
	q := StorageV3VolumeQuery{StorageWorkbenchV2VolumeQuery: StorageWorkbenchV2VolumeQuery{ClusterID: 1, Namespace: "ns"}, VolumeType: "pvc"}
	first, e := s.ListVolumes(context.Background(), k, 1, q, nil)
	if e != nil {
		t.Fatal(e)
	}
	if len(first.Items) != 1 || first.Items[0].RequestedBytes == nil || *first.Items[0].RequestedBytes != "9007199254740993" {
		t.Fatalf("decimal contract: %+v", first.Items)
	}
	raw, _ := json.Marshal(first.Items[0])
	if !strings.Contains(string(raw), `"requestedBytes":"9007199254740993"`) {
		t.Fatalf("numeric precision lost: %s", raw)
	}
	if e = k.CoreV1().PersistentVolumeClaims("ns").Delete(context.Background(), "data", metav1.DeleteOptions{}); e != nil {
		t.Fatal(e)
	}
	q.SnapshotID = first.SnapshotID
	page, e := s.ListVolumes(context.Background(), k, 1, q, nil)
	if e != nil || len(page.Items) != 1 {
		t.Fatal("paging did not retain inventory snapshot", e)
	}
	if _, e = s.ListVolumes(context.Background(), k, 2, q, nil); !errors.Is(e, ErrStorageSnapshotExpired) {
		t.Fatal("snapshot escaped actor", e)
	}
	s.snapshots[first.SnapshotID].created = time.Now().Add(-3 * time.Minute)
	if _, e = s.ListVolumes(context.Background(), k, 1, q, nil); !errors.Is(e, ErrStorageSnapshotExpired) {
		t.Fatal("expired snapshot accepted", e)
	}
	k.PrependReactor("list", "persistentvolumeclaims", func(ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(corev1.Resource("persistentvolumeclaims"), "", errors.New("denied"))
	})
	q = StorageV3VolumeQuery{StorageWorkbenchV2VolumeQuery: StorageWorkbenchV2VolumeQuery{ClusterID: 1}, VolumeType: "pv"}
	page, e = s.ListVolumes(context.Background(), k, 1, q, nil)
	if e != nil || len(page.Items) != 1 || page.Items[0].RelationStatus != "unknown" {
		t.Fatalf("partial inventory inferred absence: %+v %v", page, e)
	}
	q.VolumeType = "unpaired-pv"
	page, e = s.ListVolumes(context.Background(), k, 1, q, nil)
	if e != nil || len(page.Items) != 0 {
		t.Fatal("unverified claim exposed as unpaired", e)
	}
}
func TestStorageDetailRejectsReplacementAndProtectsOverview(t *testing.T) {
	pvc := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "data", UID: types.UID("new")}}
	k := fake.NewSimpleClientset(pvc)
	ref := StorageResourceRef(1, "PersistentVolumeClaim", pvc)
	ref.UID = "old"
	if _, e := ReadStorageResourceDetail(context.Background(), k, ref); !errors.Is(e, ErrStorageResourceReplaced) {
		t.Fatal(e)
	}
	safe, e := StorageSafeResourceYAML(map[string]interface{}{"parameters": map[string]string{"token": "sensitive"}, "message": "Bearer abc password=hidden"})
	if e != nil || strings.Contains(safe, "sensitive") || strings.Contains(safe, "hidden") || strings.Contains(safe, " abc") {
		t.Fatal("sensitive detail escaped", safe, e)
	}
}
