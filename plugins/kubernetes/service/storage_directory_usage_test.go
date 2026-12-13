package service

import (
	"context"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestStorageDirectoryUsageOverridesSharedScopeWithoutQuotaAlarm(t *testing.T) {
	k, _ := storageV3CoverageFixture()
	pvs, _ := k.CoreV1().PersistentVolumes().List(context.Background(), metav1.ListOptions{})
	for i := range pvs.Items {
		pv := &pvs.Items[i]
		pv.Spec.NFS = &corev1.NFSVolumeSource{Server: "nfs", Path: "/export/" + pv.Name}
		_, _ = k.CoreV1().PersistentVolumes().Update(context.Background(), pv, metav1.UpdateOptions{})
	}
	loader := func(_ context.Context, targets []StorageWorkbenchV2UsageTarget) (map[string]StorageRuntimeUsage, StorageWorkbenchV2MetricsStatus) {
		usage := map[string]StorageRuntimeUsage{}
		for _, target := range targets {
			if target.NFS == nil || target.NFS.PVUID == "" || target.NFS.Path != "/export/"+target.Name {
				t.Fatalf("directory must come from verified PV: %+v", target)
			}
			used := int64(150 * 1024 * 1024 * 1024)
			usage[pvcKey(target.Namespace, target.Name)] = StorageRuntimeUsage{Status: "collected", UsedBytes: &used, Scope: "pvc", Measurement: "directory_allocated_bytes", CapacityBasis: "request", CollectedAt: time.Now().Format(time.RFC3339)}
		}
		return usage, StorageWorkbenchV2MetricsStatus{Prometheus: "ok", Metrics: "collected"}
	}
	svc := NewStorageV3Service()
	page, err := svc.ListVolumes(context.Background(), k, 1, StorageV3VolumeQuery{StorageWorkbenchV2VolumeQuery: StorageWorkbenchV2VolumeQuery{PageSize: 100}, VolumeType: "pvc"}, loader)
	if err != nil {
		t.Fatal(err)
	}
	if page.Summary.UsageCollected != 23 || page.Summary.UsageBackendOnly != 0 || page.Summary.UsageUnavailable != 0 || page.Summary.Attention != 0 {
		t.Fatalf("directory coverage includes inactive claims without inventing a quota alarm: %+v", page.Summary)
	}
	for _, volume := range page.Items {
		if volume.Usage.SharedBackend || volume.Usage.Scope != "pvc" || len(volume.DataGaps) != 0 {
			t.Fatalf("directory was overwritten by legacy NFS scope: %+v", volume)
		}
	}
	classes, err := svc.ListClasses(context.Background(), k, StorageWorkbenchV2PolicyQuery{}, loader)
	if err != nil || classes.Items[0].UsageCollected != 23 {
		t.Fatalf("class differs from volumes: %+v %v", classes, err)
	}
	missing, err := svc.ListVolumes(context.Background(), k, 1, StorageV3VolumeQuery{StorageWorkbenchV2VolumeQuery: StorageWorkbenchV2VolumeQuery{Usage: "missing"}, VolumeType: "pvc"}, loader)
	if err != nil || missing.Total != 0 {
		t.Fatalf("fresh directory samples must not be reported missing: %+v %v", missing, err)
	}
}

func TestStorageDirectoryUsageRejectsMismatchedClaimUID(t *testing.T) {
	k, _ := storageV3CoverageFixture()
	pv, _ := k.CoreV1().PersistentVolumes().Get(context.Background(), "data-00", metav1.GetOptions{})
	pv.Spec.NFS = &corev1.NFSVolumeSource{Server: "nfs", Path: "/export/secret"}
	pv.Spec.ClaimRef.UID = "replaced"
	_, _ = k.CoreV1().PersistentVolumes().Update(context.Background(), pv, metav1.UpdateOptions{})
	_, err := NewStorageWorkbenchV2Service().ListVolumes(context.Background(), k, StorageWorkbenchV2VolumeQuery{}, func(_ context.Context, targets []StorageWorkbenchV2UsageTarget) (map[string]StorageRuntimeUsage, StorageWorkbenchV2MetricsStatus) {
		for _, target := range targets {
			if target.Name == "data-00" && target.NFS != nil {
				t.Fatal("mismatched binding must not expose directory usage")
			}
		}
		return nil, StorageWorkbenchV2MetricsStatus{}
	})
	if err != nil {
		t.Fatal(err)
	}
}
