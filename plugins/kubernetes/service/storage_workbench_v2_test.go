package service

import (
	"context"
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

func TestStorageWorkbenchV2ProjectsClaimsAndUnpairedPVsByUID(t *testing.T) {
	clientset := newStorageWorkbenchV2Fixture(t)
	page, err := NewStorageWorkbenchV2Service().ListVolumes(context.Background(), clientset, StorageWorkbenchV2VolumeQuery{PageSize: 50}, nil)
	if err != nil {
		t.Fatalf("ListVolumes returned error: %v", err)
	}

	if page.Total != 7 {
		t.Fatalf("expected two claims plus five unpaired PVs, got %d", page.Total)
	}
	uidMismatch := findStorageWorkbenchV2Volume(page.Items, "pv-uid-mismatch")
	if uidMismatch == nil || uidMismatch.Kind != "orphan_pv" || uidMismatch.RelationStatus != "claim_uid_mismatch" {
		t.Fatalf("UID-mismatched PV must remain an orphan row, got %+v", uidMismatch)
	}
	if !storageWorkbenchV2HasFinding(uidMismatch, "claim_uid_mismatch", "warning") {
		t.Fatalf("UID mismatch must carry a warning finding: %+v", uidMismatch.Findings)
	}

	pending := findStorageWorkbenchV2Volume(page.Items, "pending-recent")
	available := findStorageWorkbenchV2Volume(page.Items, "pv-available")
	recentReleased := findStorageWorkbenchV2Volume(page.Items, "pv-released-recent")
	if pending == nil || hasStorageWorkbenchV2Attention(*pending) {
		t.Fatalf("recent Pending without failure evidence must not need attention: %+v", pending)
	}
	if available == nil || hasStorageWorkbenchV2Attention(*available) {
		t.Fatalf("available unclaimed PV is informational, got %+v", available)
	}
	if recentReleased == nil || hasStorageWorkbenchV2Attention(*recentReleased) {
		t.Fatalf("recent Released PV must remain inside the grace window: %+v", recentReleased)
	}
	if oldReleased := findStorageWorkbenchV2Volume(page.Items, "pv-released-old"); oldReleased == nil || !hasStorageWorkbenchV2Attention(*oldReleased) {
		t.Fatalf("Released PV past the grace window must need attention: %+v", oldReleased)
	}
	if failed := findStorageWorkbenchV2Volume(page.Items, "pv-failed"); failed == nil || !hasStorageWorkbenchV2Attention(*failed) {
		t.Fatalf("Failed PV must need attention: %+v", failed)
	}
	if page.Summary.Pending != 1 || page.Summary.Released != 2 || page.Summary.Failed != 1 {
		t.Fatalf("unexpected phase summary: %+v", page.Summary)
	}
}

func TestStorageWorkbenchV2EnrichesUsageBeforeAttentionFilterAndPagination(t *testing.T) {
	clientset := newStorageWorkbenchV2Fixture(t)
	loader := func(_ context.Context, targets []StorageWorkbenchV2UsageTarget) (map[string]StorageRuntimeUsage, StorageWorkbenchV2MetricsStatus) {
		if len(targets) != 1 || targets[0].Name != "data" {
			t.Fatalf("expected only the bound filesystem claim as a metric target, got %+v", targets)
		}
		used := int64(95)
		capacity := int64(100)
		percent := 95.0
		return map[string]StorageRuntimeUsage{
			"prod/data": {Status: "collected", UsedBytes: &used, CapacityBytes: &capacity, UsagePercent: &percent, Source: "test", Scope: "pvc"},
		}, StorageWorkbenchV2MetricsStatus{Prometheus: "ok", Metrics: "collected"}
	}
	attention := true
	page, err := NewStorageWorkbenchV2Service().ListVolumes(context.Background(), clientset, StorageWorkbenchV2VolumeQuery{
		Attention: &attention, Page: 1, PageSize: 1,
	}, loader)
	if err != nil {
		t.Fatalf("ListVolumes returned error: %v", err)
	}
	if page.Total != 4 || len(page.Items) != 1 {
		t.Fatalf("attention filter must run before pagination; total=%d items=%d", page.Total, len(page.Items))
	}
	if page.Summary.UsageCollected != 1 || page.Summary.UsageTotal != 1 || page.DataStatus.Metrics != "collected" {
		t.Fatalf("metric summary/status must reflect the enriched logical set: %+v %+v", page.Summary, page.DataStatus)
	}

	fullPage, err := NewStorageWorkbenchV2Service().ListVolumes(context.Background(), clientset, StorageWorkbenchV2VolumeQuery{
		Attention: &attention, Page: 1, PageSize: 50,
	}, loader)
	if err != nil {
		t.Fatalf("ListVolumes full attention page returned error: %v", err)
	}
	data := findStorageWorkbenchV2Volume(fullPage.Items, "data")
	if data == nil || !storageWorkbenchV2HasFinding(data, "usage_high", "error") {
		t.Fatalf("metric-derived risk must participate in filtering before pagination: %+v", data)
	}
}

func TestStorageWorkbenchV2FiltersReleasedProjectionAndBuildsPolicyCounts(t *testing.T) {
	clientset := newStorageWorkbenchV2Fixture(t)
	page, err := NewStorageWorkbenchV2Service().ListVolumes(context.Background(), clientset, StorageWorkbenchV2VolumeQuery{
		Status: "Released", Namespace: "prod", Page: 1, PageSize: 1,
	}, nil)
	if err != nil {
		t.Fatalf("ListVolumes returned error: %v", err)
	}
	if page.Total != 2 || len(page.Items) != 1 || page.Items[0].Kind != "orphan_pv" {
		t.Fatalf("status/namespace filters must see projected orphan PVs before paging: %+v", page)
	}

	policies, err := NewStorageWorkbenchV2Service().ListPolicies(context.Background(), clientset, StorageWorkbenchV2PolicyQuery{}, nil)
	if err != nil {
		t.Fatalf("ListPolicies returned error: %v", err)
	}
	if policies.Total != 2 || !policies.Items[0].IsDefault {
		t.Fatalf("expected two policies with defaults first: %+v", policies.Items)
	}
	for _, policy := range policies.Items {
		for _, finding := range policy.Findings {
			if finding.Code == "multiple_default_storage_classes" && finding.Severity != "info" {
				t.Fatalf("multiple defaults is policy guidance, not attention: %+v", finding)
			}
		}
	}
}

func TestStorageWorkbenchV2DegradesWhenRelatedResourcesAreDenied(t *testing.T) {
	class := "hidden"
	clientset := fake.NewSimpleClientset(&corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "data", Namespace: "prod", UID: "claim-data", CreationTimestamp: metav1.NewTime(time.Now().Add(-48 * time.Hour))},
		Spec: corev1.PersistentVolumeClaimSpec{
			VolumeName:       "hidden-pv",
			StorageClassName: &class,
			Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("10Gi")},
			},
		},
		Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound},
	})
	for _, resourceName := range []string{"persistentvolumes", "storageclasses", "pods"} {
		name := resourceName
		clientset.Fake.PrependReactor("list", name, func(action ktesting.Action) (bool, runtime.Object, error) {
			return true, nil, apierrors.NewForbidden(schema.GroupResource{Group: action.GetResource().Group, Resource: name}, "", nil)
		})
	}

	page, err := NewStorageWorkbenchV2Service().ListVolumes(context.Background(), clientset, StorageWorkbenchV2VolumeQuery{}, nil)
	if err != nil {
		t.Fatalf("related-resource denial should degrade rather than fail: %v", err)
	}
	if page.DataStatus.KubernetesAPI != "partial" || page.Total != 1 {
		t.Fatalf("expected one degraded PVC row, got status=%+v total=%d", page.DataStatus, page.Total)
	}
	if page.Items[0].RelationStatus != "pv_denied" {
		t.Fatalf("expected an explicit denied relation, got %+v", page.Items[0])
	}
	if page.Items[0].ConsumerStatus != "denied" || page.DataStatus.Consumers != "denied" {
		t.Fatalf("consumer visibility must be explicit when Pod access is denied: item=%+v status=%+v", page.Items[0], page.DataStatus)
	}
	if hasStorageWorkbenchV2Attention(page.Items[0]) || storageWorkbenchV2HasFinding(&page.Items[0], "unmounted", "warning") {
		t.Fatalf("permission degradation must not create cleanup attention: %+v", page.Items[0].Findings)
	}
}

func TestStorageWorkbenchV2HugePageIsSafe(t *testing.T) {
	page, err := NewStorageWorkbenchV2Service().ListVolumes(context.Background(), newStorageWorkbenchV2Fixture(t), StorageWorkbenchV2VolumeQuery{
		Page: int(^uint(0) >> 1), PageSize: storageWorkbenchV2MaxPageSize,
	}, nil)
	if err != nil {
		t.Fatalf("ListVolumes returned error: %v", err)
	}
	if page.Total != 7 || page.Page != 1 || len(page.Items) != 7 {
		t.Fatalf("an out-of-range page must clamp safely to the last page, got page=%d total=%d items=%d", page.Page, page.Total, len(page.Items))
	}
}

func TestStorageWorkbenchV2PushesNamespaceIntoKubernetesLists(t *testing.T) {
	clientset := newStorageWorkbenchV2Fixture(t)
	clientset.ClearActions()
	page, err := NewStorageWorkbenchV2Service().ListVolumes(context.Background(), clientset, StorageWorkbenchV2VolumeQuery{Namespace: "prod", PageSize: 50}, nil)
	if err != nil {
		t.Fatalf("ListVolumes returned error: %v", err)
	}
	seen := map[string]string{}
	for _, action := range clientset.Actions() {
		if action.GetVerb() == "list" {
			seen[action.GetResource().Resource] = action.GetNamespace()
		}
	}
	if seen["persistentvolumeclaims"] != "prod" || seen["pods"] != "prod" {
		t.Fatalf("namespace-scoped resources must be queried in prod, got %+v", seen)
	}
	if seen["persistentvolumes"] != "" || seen["storageclasses"] != "" {
		t.Fatalf("cluster-scoped resources must remain cluster scoped, got %+v", seen)
	}
	if findStorageWorkbenchV2Volume(page.Items, "pv-available") != nil || findStorageWorkbenchV2Volume(page.Items, "pv-failed") != nil {
		t.Fatalf("namespace scope must not expose unrelated cluster-wide orphan PVs: %+v", page.Items)
	}
	for _, status := range page.Facets.Statuses {
		if status.Value == string(corev1.VolumeAvailable) || status.Value == string(corev1.VolumeFailed) {
			t.Fatalf("namespace facets must not count unrelated cluster-wide PVs: %+v", page.Facets)
		}
	}
}

func TestStorageWorkbenchV2PoliciesExposePartialRelatedCounts(t *testing.T) {
	clientset := newStorageWorkbenchV2Fixture(t)
	clientset.Fake.PrependReactor("list", "persistentvolumeclaims", func(action ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "persistentvolumeclaims"}, "", nil)
	})

	page, err := NewStorageWorkbenchV2Service().ListPolicies(context.Background(), clientset, StorageWorkbenchV2PolicyQuery{}, nil)
	if err != nil {
		t.Fatalf("optional PVC permission denial should degrade policy counts: %v", err)
	}
	if page.DataStatus.KubernetesAPI != "partial" || page.Total != 2 {
		t.Fatalf("StorageClass rows must remain visible with an explicit partial status: %+v", page)
	}
	for _, policy := range page.Items {
		if policy.RelatedVolumesStatus != "partial" || policy.AttentionStatus != "partial" {
			t.Fatalf("related counts must be marked partial: %+v", policy)
		}
	}
}

func TestStorageWorkbenchV2PoliciesRequireStorageClassPermission(t *testing.T) {
	clientset := newStorageWorkbenchV2Fixture(t)
	clientset.Fake.PrependReactor("list", "storageclasses", func(action ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Group: "storage.k8s.io", Resource: "storageclasses"}, "", nil)
	})
	if _, err := NewStorageWorkbenchV2Service().ListPolicies(context.Background(), clientset, StorageWorkbenchV2PolicyQuery{}, nil); !apierrors.IsForbidden(err) {
		t.Fatalf("policy page must not turn denied StorageClasses into a healthy empty list, got %v", err)
	}
}

func TestStorageWorkbenchV2SharedBackendUsageDoesNotBecomePVCRisk(t *testing.T) {
	fast := "nfs-client"
	pvc := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "shared-data", Namespace: "prod", UID: "claim-shared"},
		Spec: corev1.PersistentVolumeClaimSpec{
			VolumeName: "pv-shared", StorageClassName: &fast,
			Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("10Gi")}},
		},
		Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound, Capacity: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("10Gi")}},
	}
	pv := storageWorkbenchV2PV("pv-shared", corev1.VolumeBound, fast, &corev1.ObjectReference{Namespace: "prod", Name: "shared-data", UID: "claim-shared"}, nil)
	pv.Spec.NFS = &corev1.NFSVolumeSource{Server: "10.0.0.1", Path: "/exports"}
	clientset := fake.NewSimpleClientset(
		&storagev1.StorageClass{ObjectMeta: metav1.ObjectMeta{Name: fast}, Provisioner: "example.com/nfs"}, pvc, pv,
	)
	metricCapacity := int64(10 * 1024 * 1024 * 1024 * 1024)
	used := metricCapacity * 95 / 100
	percent := 95.0
	loader := func(_ context.Context, targets []StorageWorkbenchV2UsageTarget) (map[string]StorageRuntimeUsage, StorageWorkbenchV2MetricsStatus) {
		return map[string]StorageRuntimeUsage{
			"prod/shared-data": {Status: "collected", UsedBytes: &used, CapacityBytes: &metricCapacity, UsagePercent: &percent, Source: "test"},
		}, StorageWorkbenchV2MetricsStatus{Prometheus: "ok", Metrics: "collected"}
	}
	page, err := NewStorageWorkbenchV2Service().ListVolumes(context.Background(), clientset, StorageWorkbenchV2VolumeQuery{}, loader)
	if err != nil {
		t.Fatalf("ListVolumes returned error: %v", err)
	}
	item := findStorageWorkbenchV2Volume(page.Items, "shared-data")
	wantCapacityQuantity := resource.MustParse("10Gi")
	wantCapacity := wantCapacityQuantity.Value()
	if item == nil || item.CapacityBytes == nil || *item.CapacityBytes != wantCapacity {
		t.Fatalf("runtime backend capacity must not overwrite provisioned PVC capacity: %+v", item)
	}
	if item.Usage == nil || !item.Usage.SharedBackend || item.Usage.Scope != "backend" {
		t.Fatalf("shared backend scope must survive metric enrichment: %+v", item)
	}
	if storageWorkbenchV2HasFinding(item, "usage_high", "error") || hasStorageWorkbenchV2Attention(*item) {
		t.Fatalf("shared backend watermarks must not become per-PVC attention: %+v", item.Findings)
	}
}

func TestStorageWorkbenchV2RecognizesSharedCSIFilesystems(t *testing.T) {
	for _, driver := range []string{
		"smb.csi.k8s.io",
		"file.csi.azure.com",
		"efs.csi.aws.com",
		"filestore.csi.storage.gke.io",
		"cephfs.csi.ceph.com",
	} {
		t.Run(driver, func(t *testing.T) {
			usage := storageWorkbenchV2UsageFromLegacy(StorageVolumeCardItem{
				BackendType: "csi", BackendSummary: driver,
				Usage: StorageRuntimeUsage{Status: "not_collected", Scope: "pvc"},
			})
			if usage.Scope != "backend" || !usage.SharedBackend {
				t.Fatalf("shared CSI filesystem %q must not be treated as isolated PVC capacity: %+v", driver, usage)
			}
		})
	}
}

func TestStorageWorkbenchV2PoliciesUseTheSameMetricRiskProjection(t *testing.T) {
	class := "fast"
	pvc := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "database", Namespace: "prod", UID: "claim-database"},
		Spec:       corev1.PersistentVolumeClaimSpec{VolumeName: "pv-database", StorageClassName: &class},
		Status:     corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound},
	}
	pv := storageWorkbenchV2PV("pv-database", corev1.VolumeBound, class, &corev1.ObjectReference{Namespace: "prod", Name: "database", UID: "claim-database"}, nil)
	pv.Spec.CSI = &corev1.CSIPersistentVolumeSource{Driver: "csi.example/fast", VolumeHandle: "database"}
	clientset := fake.NewSimpleClientset(&storagev1.StorageClass{ObjectMeta: metav1.ObjectMeta{Name: class}}, pvc, pv)
	used, capacity, percent := int64(95), int64(100), 95.0
	loader := func(context.Context, []StorageWorkbenchV2UsageTarget) (map[string]StorageRuntimeUsage, StorageWorkbenchV2MetricsStatus) {
		return map[string]StorageRuntimeUsage{
			"prod/database": {Status: "collected", UsedBytes: &used, CapacityBytes: &capacity, UsagePercent: &percent, Scope: "pvc"},
		}, StorageWorkbenchV2MetricsStatus{Prometheus: "ok", Metrics: "collected"}
	}
	page, err := NewStorageWorkbenchV2Service().ListPolicies(context.Background(), clientset, StorageWorkbenchV2PolicyQuery{}, loader)
	if err != nil {
		t.Fatalf("ListPolicies returned error: %v", err)
	}
	if page.Total != 1 || page.Items[0].AttentionCount != 1 || page.Items[0].AttentionStatus != "complete" || page.DataStatus.Metrics != "collected" {
		t.Fatalf("policy attention must use the enriched volume projection: %+v", page)
	}
}

func TestStorageWorkbenchV2MetricReasonsReflectPrometheusState(t *testing.T) {
	tests := []struct {
		name       string
		status     StorageWorkbenchV2MetricsStatus
		wantMetric string
		wantUsage  string
	}{
		{name: "not configured", status: StorageWorkbenchV2MetricsStatus{Prometheus: "not_configured", Metrics: "not_collected"}, wantMetric: "not_configured", wantUsage: "prometheus_not_configured"},
		{name: "configured without sample", status: StorageWorkbenchV2MetricsStatus{Prometheus: "ok", Metrics: "not_collected"}, wantMetric: "not_collected", wantUsage: "usage_metrics_missing"},
		{name: "query error", status: StorageWorkbenchV2MetricsStatus{Prometheus: "ok", Metrics: "error"}, wantMetric: "error", wantUsage: "usage_metrics_error"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			loader := func(context.Context, []StorageWorkbenchV2UsageTarget) (map[string]StorageRuntimeUsage, StorageWorkbenchV2MetricsStatus) {
				return map[string]StorageRuntimeUsage{}, test.status
			}
			page, err := NewStorageWorkbenchV2Service().ListVolumes(context.Background(), newStorageWorkbenchV2Fixture(t), StorageWorkbenchV2VolumeQuery{PageSize: 50}, loader)
			if err != nil {
				t.Fatalf("ListVolumes returned error: %v", err)
			}
			item := findStorageWorkbenchV2Volume(page.Items, "data")
			if page.DataStatus.Metrics != test.wantMetric || item == nil || item.Usage == nil || item.Usage.Reason != test.wantUsage {
				t.Fatalf("unexpected status/reason: status=%+v item=%+v", page.DataStatus, item)
			}
		})
	}
}

func TestStorageWorkbenchV2RecentWFFCWithConsumerIsInformational(t *testing.T) {
	mode := storagev1.VolumeBindingWaitForFirstConsumer
	class := "delayed"
	clientset := fake.NewSimpleClientset(
		&storagev1.StorageClass{ObjectMeta: metav1.ObjectMeta{Name: class}, Provisioner: "csi.example/delayed", VolumeBindingMode: &mode},
		&corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: "cache", Namespace: "prod", UID: "claim-cache", CreationTimestamp: metav1.NewTime(time.Now().Add(-5 * time.Minute))},
			Spec:       corev1.PersistentVolumeClaimSpec{StorageClassName: &class}, Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimPending},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "worker", Namespace: "prod"},
			Spec:       corev1.PodSpec{Volumes: []corev1.Volume{{Name: "cache", VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: "cache"}}}}},
			Status:     corev1.PodStatus{Phase: corev1.PodPending},
		},
	)
	page, err := NewStorageWorkbenchV2Service().ListVolumes(context.Background(), clientset, StorageWorkbenchV2VolumeQuery{}, nil)
	if err != nil {
		t.Fatalf("ListVolumes returned error: %v", err)
	}
	item := findStorageWorkbenchV2Volume(page.Items, "cache")
	if item == nil || item.ConsumerCount != 1 || hasStorageWorkbenchV2Attention(*item) {
		t.Fatalf("recent WFFC with a normal consumer is not failure evidence: %+v", item)
	}
}

func TestStorageWorkbenchV2ReleasedWithoutTransitionUsesCreationAge(t *testing.T) {
	pv := storageWorkbenchV2PV("released-legacy", corev1.VolumeReleased, "archive", nil, nil)
	if !storageWorkbenchV2ReleasedPastGrace(pv, time.Now()) {
		t.Fatal("a legacy Released PV without transition time must not stay in grace forever")
	}
}

func TestStorageWorkbenchV2DetectsReverseBindingConflict(t *testing.T) {
	class := "fast"
	pvc := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "data", Namespace: "prod", UID: "claim-current"},
		Spec:       corev1.PersistentVolumeClaimSpec{VolumeName: "pv-primary", StorageClassName: &class}, Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound},
	}
	primary := storageWorkbenchV2PV("pv-primary", corev1.VolumeBound, class, &corev1.ObjectReference{Namespace: "prod", Name: "data", UID: "claim-current"}, nil)
	conflict := storageWorkbenchV2PV("pv-conflict", corev1.VolumeBound, class, &corev1.ObjectReference{Namespace: "prod", Name: "data", UID: "claim-current"}, nil)
	clientset := fake.NewSimpleClientset(&storagev1.StorageClass{ObjectMeta: metav1.ObjectMeta{Name: class}}, pvc, primary, conflict)
	page, err := NewStorageWorkbenchV2Service().ListVolumes(context.Background(), clientset, StorageWorkbenchV2VolumeQuery{PageSize: 50}, nil)
	if err != nil {
		t.Fatalf("ListVolumes returned error: %v", err)
	}
	item := findStorageWorkbenchV2Volume(page.Items, "pv-conflict")
	if item == nil || item.RelationStatus != "binding_inconsistent" || !storageWorkbenchV2HasFinding(item, "binding_inconsistent", "warning") {
		t.Fatalf("reverse PVC to PV mismatch must be actionable: %+v", item)
	}
}

func newStorageWorkbenchV2Fixture(t *testing.T) *fake.Clientset {
	t.Helper()
	now := time.Now().UTC()
	fast := "fast"
	claimUID := "claim-current"
	objects := []runtime.Object{
		&storagev1.StorageClass{ObjectMeta: metav1.ObjectMeta{Name: fast, Annotations: map[string]string{"storageclass.kubernetes.io/is-default-class": "true"}}, Provisioner: "csi.example/fast"},
		&storagev1.StorageClass{ObjectMeta: metav1.ObjectMeta{Name: "archive", Annotations: map[string]string{"storageclass.kubernetes.io/is-default-class": "true"}}, Provisioner: "csi.example/archive"},
		&corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: "data", Namespace: "prod", UID: "claim-current", CreationTimestamp: metav1.NewTime(now.Add(-48 * time.Hour))},
			Spec:       corev1.PersistentVolumeClaimSpec{VolumeName: "pv-match", StorageClassName: &fast, Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("10Gi")}}},
			Status:     corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound},
		},
		&corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: "pending-recent", Namespace: "prod", UID: "claim-pending", CreationTimestamp: metav1.NewTime(now.Add(-5 * time.Minute))},
			Spec:       corev1.PersistentVolumeClaimSpec{StorageClassName: &fast, Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1Gi")}}},
			Status:     corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimPending},
		},
		storageWorkbenchV2PV("pv-match", corev1.VolumeBound, fast, &corev1.ObjectReference{Namespace: "prod", Name: "data", UID: types.UID(claimUID)}, nil),
		storageWorkbenchV2PV("pv-uid-mismatch", corev1.VolumeBound, fast, &corev1.ObjectReference{Namespace: "prod", Name: "data", UID: "claim-old"}, nil),
		storageWorkbenchV2PV("pv-available", corev1.VolumeAvailable, fast, nil, nil),
		storageWorkbenchV2PV("pv-released-recent", corev1.VolumeReleased, "archive", &corev1.ObjectReference{Namespace: "prod", Name: "deleted-a", UID: "deleted-a"}, storageWorkbenchV2TimePtr(now.Add(-time.Hour))),
		storageWorkbenchV2PV("pv-released-old", corev1.VolumeReleased, "archive", &corev1.ObjectReference{Namespace: "prod", Name: "deleted-b", UID: "deleted-b"}, storageWorkbenchV2TimePtr(now.Add(-25*time.Hour))),
		storageWorkbenchV2PV("pv-failed", corev1.VolumeFailed, "archive", nil, storageWorkbenchV2TimePtr(now.Add(-2*time.Hour))),
	}
	return fake.NewSimpleClientset(objects...)
}

func storageWorkbenchV2PV(name string, phase corev1.PersistentVolumePhase, class string, claim *corev1.ObjectReference, transitioned *metav1.Time) *corev1.PersistentVolume {
	return &corev1.PersistentVolume{
		ObjectMeta: metav1.ObjectMeta{Name: name, UID: types.UID(name), CreationTimestamp: metav1.NewTime(time.Now().Add(-72 * time.Hour))},
		Spec: corev1.PersistentVolumeSpec{
			StorageClassName: class, ClaimRef: claim, PersistentVolumeReclaimPolicy: corev1.PersistentVolumeReclaimRetain,
			Capacity: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("10Gi")},
		},
		Status: corev1.PersistentVolumeStatus{Phase: phase, LastPhaseTransitionTime: transitioned},
	}
}

func storageWorkbenchV2TimePtr(value time.Time) *metav1.Time {
	result := metav1.NewTime(value)
	return &result
}

func findStorageWorkbenchV2Volume(items []StorageWorkbenchV2Volume, name string) *StorageWorkbenchV2Volume {
	for i := range items {
		if items[i].Name == name {
			return &items[i]
		}
	}
	return nil
}

func storageWorkbenchV2HasFinding(item *StorageWorkbenchV2Volume, code, severity string) bool {
	if item == nil {
		return false
	}
	for _, finding := range item.Findings {
		if finding.Code == code && finding.Severity == severity {
			return true
		}
	}
	return false
}
