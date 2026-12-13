package service

import (
	"context"
	"encoding/json"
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
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func TestBuildOverviewStorageClassGroupsDoNotReturnFullVolumes(t *testing.T) {
	clientset := fake.NewSimpleClientset(
		&corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: "data-a", Namespace: "default", UID: "pvc-a"},
			Spec: corev1.PersistentVolumeClaimSpec{
				StorageClassName: stringPtr("fast"),
				Resources: corev1.VolumeResourceRequirements{
					Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1Gi")},
				},
			},
			Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound},
		},
		&corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: "data-b", Namespace: "default", UID: "pvc-b"},
			Spec: corev1.PersistentVolumeClaimSpec{
				StorageClassName: stringPtr("fast"),
				Resources: corev1.VolumeResourceRequirements{
					Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("2Gi")},
				},
			},
			Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound},
		},
	)

	overview, err := NewStorageOverviewService().BuildOverview(context.Background(), clientset, StorageOverviewQuery{Limit: 1})
	if err != nil {
		t.Fatalf("BuildOverview returned error: %v", err)
	}

	if got := len(overview.Preview.PersistentVolumeClaims.Items); got != 1 {
		t.Fatalf("preview should be limited to one PVC, got %d", got)
	}
	if got := len(overview.StorageClasses); got != 1 {
		t.Fatalf("expected one StorageClass group, got %d", got)
	}
	group := overview.StorageClasses[0]
	if group.PVCCount != 2 {
		t.Fatalf("StorageClass group should count all filtered PVCs, got %d", group.PVCCount)
	}
	if len(group.Volumes) != 0 {
		t.Fatalf("StorageClass group should not carry volume arrays, got %d", len(group.Volumes))
	}

	payload, err := json.Marshal(overview)
	if err != nil {
		t.Fatalf("marshal overview: %v", err)
	}
	if strings.Contains(string(payload), `"volumes"`) {
		t.Fatalf("overview JSON should not include StorageClass group volume arrays: %s", string(payload))
	}
}

func TestBuildOverviewReturnsForbiddenWhenPVCListDenied(t *testing.T) {
	clientset := fake.NewSimpleClientset()
	clientset.Fake.PrependReactor("list", "persistentvolumeclaims", func(action ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "persistentvolumeclaims"}, "", nil)
	})

	_, err := NewStorageOverviewService().BuildOverview(context.Background(), clientset, StorageOverviewQuery{})
	if !apierrors.IsForbidden(err) {
		t.Fatalf("expected PVC list forbidden error, got %v", err)
	}
}

func TestBuildOverviewDefaultClassDiagnostics(t *testing.T) {
	oldTime := metav1.NewTime(time.Now().Add(-2 * time.Hour))
	newTime := metav1.NewTime(time.Now().Add(-1 * time.Hour))
	clientset := fake.NewSimpleClientset(
		&storagev1.StorageClass{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "standard",
				CreationTimestamp: oldTime,
				Annotations:       map[string]string{"storageclass.kubernetes.io/is-default-class": "true"},
			},
			Provisioner: "example.com/standard",
		},
		&storagev1.StorageClass{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "fast",
				CreationTimestamp: newTime,
				Annotations:       map[string]string{"storageclass.kubernetes.io/is-default-class": "true"},
			},
			Provisioner: "example.com/fast",
		},
		&storagev1.StorageClass{
			ObjectMeta:  metav1.ObjectMeta{Name: "archive"},
			Provisioner: "example.com/archive",
		},
	)

	overview, err := NewStorageOverviewService().BuildOverview(context.Background(), clientset, StorageOverviewQuery{})
	if err != nil {
		t.Fatalf("BuildOverview returned error: %v", err)
	}
	if overview.DefaultClasses == nil {
		t.Fatal("expected default class diagnostics")
	}
	if overview.DefaultClasses.Count != 2 {
		t.Fatalf("expected two default classes, got %d", overview.DefaultClasses.Count)
	}
	if overview.DefaultClasses.EffectiveDefaultClass != "fast" {
		t.Fatalf("expected latest default class fast, got %q", overview.DefaultClasses.EffectiveDefaultClass)
	}
	if got := len(overview.StorageClasses); got != 3 {
		t.Fatalf("expected all StorageClasses in groups, got %d", got)
	}
}

func TestBuildOverviewCountsTerminatingPodsSeparately(t *testing.T) {
	deletionTime := metav1.NewTime(time.Now())
	clientset := fake.NewSimpleClientset(
		&corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: "data", Namespace: "default", UID: "pvc-data", CreationTimestamp: metav1.NewTime(time.Now().Add(-time.Hour))},
			Spec: corev1.PersistentVolumeClaimSpec{
				Resources: corev1.VolumeResourceRequirements{
					Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1Gi")},
				},
			},
			Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "consumer", Namespace: "default", DeletionTimestamp: &deletionTime},
			Spec: corev1.PodSpec{
				Volumes: []corev1.Volume{{
					Name: "data",
					VolumeSource: corev1.VolumeSource{
						PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: "data"},
					},
				}},
			},
			Status: corev1.PodStatus{Phase: corev1.PodRunning},
		},
	)

	overview, err := NewStorageOverviewService().BuildOverview(context.Background(), clientset, StorageOverviewQuery{})
	if err != nil {
		t.Fatalf("BuildOverview returned error: %v", err)
	}
	if got := len(overview.Preview.PersistentVolumeClaims.Items); got != 1 {
		t.Fatalf("expected one PVC item, got %d", got)
	}
	refs := overview.Preview.PersistentVolumeClaims.Items[0].PodRefs
	if refs.TerminatingPods != 1 || refs.ActivePods != 0 || refs.TotalPods != 1 {
		t.Fatalf("unexpected pod refs: %+v", refs)
	}
}

func TestBuildVolumeDetailEventsDeniedIsDegraded(t *testing.T) {
	clientset := fake.NewSimpleClientset(&corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "data", Namespace: "default", UID: "pvc-data"},
		Spec: corev1.PersistentVolumeClaimSpec{
			Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1Gi")},
			},
		},
		Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound},
	})
	clientset.Fake.PrependReactor("list", "events", func(action ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Group: action.GetResource().Group, Resource: "events"}, "", nil)
	})

	detail, err := NewStorageOverviewService().BuildVolumeDetail(context.Background(), clientset, "default", "data")
	if err != nil {
		t.Fatalf("BuildVolumeDetail returned error: %v", err)
	}
	if detail.Permissions.Events != storagePermissionDenied {
		t.Fatalf("expected events denied permission, got %q", detail.Permissions.Events)
	}
	if len(detail.Events) != 0 {
		t.Fatalf("expected no events when events permission is denied, got %d", len(detail.Events))
	}
}

func TestBuildVolumeDetailIncludesSourceAndVolumeUses(t *testing.T) {
	readOnly := true
	blockMode := corev1.PersistentVolumeBlock
	volumeAttributesClass := "fast-iops"
	clientset := fake.NewSimpleClientset(
		&corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: "data", Namespace: "default", UID: "pvc-data"},
			Spec: corev1.PersistentVolumeClaimSpec{
				VolumeName:                "manual-pv",
				VolumeMode:                &blockMode,
				StorageClassName:          stringPtr("manual"),
				VolumeAttributesClassName: &volumeAttributesClass,
				Selector: &metav1.LabelSelector{
					MatchLabels: map[string]string{"app": "mysql"},
				},
				DataSource: &corev1.TypedLocalObjectReference{
					APIGroup: stringPtr("snapshot.storage.k8s.io"),
					Kind:     "VolumeSnapshot",
					Name:     "mysql-snapshot",
				},
				Resources: corev1.VolumeResourceRequirements{
					Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1Gi")},
				},
			},
			Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "mysql-0", Namespace: "default"},
			Spec: corev1.PodSpec{
				NodeName: "node-a",
				Volumes: []corev1.Volume{{
					Name: "data",
					VolumeSource: corev1.VolumeSource{
						PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: "data", ReadOnly: readOnly},
					},
				}},
				Containers: []corev1.Container{{
					Name: "mysql",
					VolumeMounts: []corev1.VolumeMount{{
						Name:      "data",
						MountPath: "/var/lib/mysql",
						ReadOnly:  true,
					}},
					VolumeDevices: []corev1.VolumeDevice{{
						Name:       "data",
						DevicePath: "/dev/xvdb",
					}},
				}},
			},
			Status: corev1.PodStatus{Phase: corev1.PodRunning},
		},
	)

	detail, err := NewStorageOverviewService().BuildVolumeDetail(context.Background(), clientset, "default", "data")
	if err != nil {
		t.Fatalf("BuildVolumeDetail returned error: %v", err)
	}
	if detail.Source == nil {
		t.Fatal("expected PVC source")
	}
	if detail.Source.BindingMode != "static-volume-name" {
		t.Fatalf("expected static-volume-name binding, got %q", detail.Source.BindingMode)
	}
	if detail.PVC.VolumeAttributesClassName != "fast-iops" {
		t.Fatalf("expected VolumeAttributesClass name, got %q", detail.PVC.VolumeAttributesClassName)
	}
	if detail.Source.DataSource["kind"] != "VolumeSnapshot" || detail.Source.DataSource["name"] != "mysql-snapshot" {
		t.Fatalf("expected VolumeSnapshot source, got %+v", detail.Source.DataSource)
	}
	if detail.Source.Selector["matchLabels"].(map[string]string)["app"] != "mysql" {
		t.Fatalf("expected selector in source, got %+v", detail.Source.Selector)
	}
	if detail.Usage.Status != "not_supported" {
		t.Fatalf("expected block volume usage to be not_supported, got %+v", detail.Usage)
	}
	if len(detail.VolumeUses) != 1 {
		t.Fatalf("expected one volume use, got %+v", detail.VolumeUses)
	}
	use := detail.VolumeUses[0]
	if use.ContainerName != "mysql" || use.MountPath != "/var/lib/mysql" || use.DevicePath != "/dev/xvdb" || !use.ReadOnly {
		t.Fatalf("unexpected volume use: %+v", use)
	}
}

func TestBuildOverviewFiltersNotSupportedUsage(t *testing.T) {
	blockMode := corev1.PersistentVolumeBlock
	clientset := fake.NewSimpleClientset(
		&corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: "block", Namespace: "default", UID: "pvc-block"},
			Spec: corev1.PersistentVolumeClaimSpec{
				VolumeMode: &blockMode,
				Resources: corev1.VolumeResourceRequirements{
					Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1Gi")},
				},
			},
			Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound},
		},
		&corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: "filesystem", Namespace: "default", UID: "pvc-fs"},
			Spec: corev1.PersistentVolumeClaimSpec{
				Resources: corev1.VolumeResourceRequirements{
					Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1Gi")},
				},
			},
			Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound},
		},
	)

	overview, err := NewStorageOverviewService().BuildOverview(context.Background(), clientset, StorageOverviewQuery{UsageStatus: "not_supported"})
	if err != nil {
		t.Fatalf("BuildOverview returned error: %v", err)
	}
	if overview.Total != 1 || overview.Preview.PersistentVolumeClaims.Items[0].PVCName != "block" {
		t.Fatalf("expected only block PVC for not_supported usage, got %+v", overview.Preview.PersistentVolumeClaims.Items)
	}
}

func TestBuildOverviewAddsPVCResizeFindings(t *testing.T) {
	allowExpansion := false
	clientset := fake.NewSimpleClientset(
		&storagev1.StorageClass{
			ObjectMeta:           metav1.ObjectMeta{Name: "fixed"},
			Provisioner:          "example.com/fixed",
			AllowVolumeExpansion: &allowExpansion,
		},
		&corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: "data", Namespace: "default", UID: "pvc-data"},
			Spec: corev1.PersistentVolumeClaimSpec{
				StorageClassName: stringPtr("fixed"),
				Resources: corev1.VolumeResourceRequirements{
					Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("2Gi")},
				},
			},
			Status: corev1.PersistentVolumeClaimStatus{
				Phase:    corev1.ClaimBound,
				Capacity: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1Gi")},
				Conditions: []corev1.PersistentVolumeClaimCondition{{
					Type:   corev1.PersistentVolumeClaimFileSystemResizePending,
					Status: corev1.ConditionTrue,
					Reason: "WaitingForPodRestart",
				}},
				AllocatedResources: corev1.ResourceList{
					corev1.ResourceStorage: resource.MustParse("2Gi"),
				},
				AllocatedResourceStatuses: map[corev1.ResourceName]corev1.ClaimResourceStatus{
					corev1.ResourceStorage: corev1.PersistentVolumeClaimNodeResizePending,
				},
			},
		},
	)

	overview, err := NewStorageOverviewService().BuildOverview(context.Background(), clientset, StorageOverviewQuery{})
	if err != nil {
		t.Fatalf("BuildOverview returned error: %v", err)
	}
	if got := len(overview.Preview.PersistentVolumeClaims.Items); got != 1 {
		t.Fatalf("expected one PVC item, got %d", got)
	}
	item := overview.Preview.PersistentVolumeClaims.Items[0]
	if !volumeHasRisk(item, "pvc_filesystem_resize_pending") {
		t.Fatalf("expected filesystem resize pending finding, got %+v", item.Findings)
	}
	if !volumeHasRisk(item, "pvc_resize_pending") {
		t.Fatalf("expected resize pending finding, got %+v", item.Findings)
	}
	if !volumeHasRisk(item, "storage_class_expansion_disabled") {
		t.Fatalf("expected expansion disabled finding, got %+v", item.Findings)
	}

	detail, err := NewStorageOverviewService().BuildVolumeDetail(context.Background(), clientset, "default", "data")
	if err != nil {
		t.Fatalf("BuildVolumeDetail returned error: %v", err)
	}
	if len(detail.PVC.Conditions) != 1 {
		t.Fatalf("expected PVC condition in detail, got %+v", detail.PVC.Conditions)
	}
	if detail.PVC.AllocatedResources["storage"] != int64(2*1024*1024*1024) {
		t.Fatalf("expected allocated storage in detail, got %+v", detail.PVC.AllocatedResources)
	}
	if detail.PVC.AllocatedResourceStatuses["storage"] != string(corev1.PersistentVolumeClaimNodeResizePending) {
		t.Fatalf("expected allocated resource status in detail, got %+v", detail.PVC.AllocatedResourceStatuses)
	}
}

func TestBuildOverviewAddsPVCResizeFailedFinding(t *testing.T) {
	clientset := fake.NewSimpleClientset(&corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "data", Namespace: "default", UID: "pvc-data"},
		Spec: corev1.PersistentVolumeClaimSpec{
			Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("2Gi")},
			},
		},
		Status: corev1.PersistentVolumeClaimStatus{
			Phase: corev1.ClaimBound,
			AllocatedResourceStatuses: map[corev1.ResourceName]corev1.ClaimResourceStatus{
				corev1.ResourceStorage: corev1.PersistentVolumeClaimControllerResizeInfeasible,
			},
		},
	})

	overview, err := NewStorageOverviewService().BuildOverview(context.Background(), clientset, StorageOverviewQuery{})
	if err != nil {
		t.Fatalf("BuildOverview returned error: %v", err)
	}
	item := overview.Preview.PersistentVolumeClaims.Items[0]
	if !volumeHasRisk(item, "pvc_resize_failed") {
		t.Fatalf("expected resize failed finding, got %+v", item.Findings)
	}
}

func TestBuildOverviewP0Contracts(t *testing.T) {
	now := time.Now()
	clientset := fake.NewSimpleClientset(
		&corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: "normal", Namespace: "default", UID: "pvc-normal", CreationTimestamp: metav1.NewTime(now)},
			Spec: corev1.PersistentVolumeClaimSpec{
				Resources: corev1.VolumeResourceRequirements{
					Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1Gi")},
				},
			},
			Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound},
		},
		&corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: "pending", Namespace: "default", UID: "pvc-pending", CreationTimestamp: metav1.NewTime(now.Add(-25 * time.Hour))},
			Spec: corev1.PersistentVolumeClaimSpec{
				Resources: corev1.VolumeResourceRequirements{
					Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1Gi")},
				},
			},
			Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimPending},
		},
		&corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: "lost", Namespace: "default", UID: "pvc-lost", CreationTimestamp: metav1.NewTime(now.Add(-time.Hour))},
			Spec: corev1.PersistentVolumeClaimSpec{
				Resources: corev1.VolumeResourceRequirements{
					Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1Gi")},
				},
			},
			Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimLost},
		},
	)

	overview, err := NewStorageOverviewService().BuildOverview(context.Background(), clientset, StorageOverviewQuery{Limit: 1, SortBy: "risk", SortOrder: "desc"})
	if err != nil {
		t.Fatalf("BuildOverview returned error: %v", err)
	}
	if got := overview.Preview.PersistentVolumeClaims.Items[0].PVCName; got != "lost" {
		t.Fatalf("expected risk sort to put lost PVC first, got %q", got)
	}
	if overview.Preview.PersistentVolumeClaims.Continue == "" {
		t.Fatal("expected pagination continue token")
	}
	if !findingSummaryHas(overview.FindingSummary, "pvc_lost", storageSeverityError, "pvc", 1) {
		t.Fatalf("expected pvc_lost finding summary, got %+v", overview.FindingSummary)
	}
	firstFinding := overview.Preview.PersistentVolumeClaims.Items[0].Findings[0]
	if firstFinding.Evidence["strongEvidence"] == nil {
		t.Fatalf("expected structured strong evidence, got %+v", firstFinding.Evidence)
	}

	problemOnly, err := NewStorageOverviewService().BuildOverview(context.Background(), clientset, StorageOverviewQuery{RiskLevel: "problem", Limit: 10})
	if err != nil {
		t.Fatalf("BuildOverview riskLevel returned error: %v", err)
	}
	if problemOnly.Total != 2 {
		t.Fatalf("expected two problem PVCs, got %d", problemOnly.Total)
	}

	summaryOnly, err := NewStorageOverviewService().BuildOverview(context.Background(), clientset, StorageOverviewQuery{SummaryOnly: true})
	if err != nil {
		t.Fatalf("BuildOverview summaryOnly returned error: %v", err)
	}
	if len(summaryOnly.Preview.PersistentVolumeClaims.Items) != 0 || len(summaryOnly.Groups) != 0 || len(summaryOnly.TopRiskItems) != 0 {
		t.Fatalf("summaryOnly should not return preview/groups/topRiskItems: %+v", summaryOnly)
	}
}

func TestBuildNamespaceSummariesAggregatesPVCsByNamespace(t *testing.T) {
	now := time.Now()
	clientset := fake.NewSimpleClientset(
		&corev1.PersistentVolume{
			ObjectMeta: metav1.ObjectMeta{Name: "pv-a", UID: "pv-a"},
			Spec: corev1.PersistentVolumeSpec{
				Capacity:                      corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("10Gi")},
				PersistentVolumeReclaimPolicy: corev1.PersistentVolumeReclaimDelete,
				ClaimRef:                      &corev1.ObjectReference{Namespace: "team-a", Name: "data-a", UID: "pvc-a"},
			},
			Status: corev1.PersistentVolumeStatus{Phase: corev1.VolumeBound},
		},
		&corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: "data-a", Namespace: "team-a", UID: "pvc-a", CreationTimestamp: metav1.NewTime(now)},
			Spec: corev1.PersistentVolumeClaimSpec{
				VolumeName: "pv-a",
				Resources: corev1.VolumeResourceRequirements{
					Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("10Gi")},
				},
			},
			Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound},
		},
		&corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: "data-b", Namespace: "team-b", UID: "pvc-b", CreationTimestamp: metav1.NewTime(now.Add(-25 * time.Hour))},
			Spec: corev1.PersistentVolumeClaimSpec{
				Resources: corev1.VolumeResourceRequirements{
					Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("2Gi")},
				},
			},
			Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimPending},
		},
	)

	result, err := NewStorageOverviewService().BuildNamespaceSummaries(context.Background(), clientset, StorageOverviewQuery{SortBy: "requestedBytes", SortOrder: "desc"})
	if err != nil {
		t.Fatalf("BuildNamespaceSummaries returned error: %v", err)
	}
	if len(result.Items) != 2 {
		t.Fatalf("expected two namespace summaries, got %d", len(result.Items))
	}
	if got := result.Items[0].Namespace; got != "team-a" {
		t.Fatalf("expected team-a first by requested bytes, got %q", got)
	}
	if result.Items[0].PVCCount != 1 || result.Items[0].BoundPVCCount != 1 {
		t.Fatalf("unexpected team-a counts: %+v", result.Items[0])
	}
	if result.Items[0].PVCapacityBytes == nil || *result.Items[0].PVCapacityBytes != int64(10*1024*1024*1024) {
		t.Fatalf("expected team-a PV capacity, got %+v", result.Items[0].PVCapacityBytes)
	}
	if result.Items[1].PendingPVCCount != 1 || result.Items[1].RiskObjectCount != 1 {
		t.Fatalf("expected team-b pending risk, got %+v", result.Items[1])
	}

	problemOnly, err := NewStorageOverviewService().BuildNamespaceSummaries(context.Background(), clientset, StorageOverviewQuery{RiskLevel: "problem"})
	if err != nil {
		t.Fatalf("BuildNamespaceSummaries risk filter returned error: %v", err)
	}
	if len(problemOnly.Items) != 1 || problemOnly.Items[0].Namespace != "team-b" {
		t.Fatalf("expected only team-b for risk filter, got %+v", problemOnly.Items)
	}
}

func TestBuildStorageClassDetailIncludesResourcePreviews(t *testing.T) {
	clientset := fake.NewSimpleClientset(
		&storagev1.StorageClass{
			ObjectMeta:  metav1.ObjectMeta{Name: "fast"},
			Provisioner: "example.com/fast",
		},
		&corev1.PersistentVolume{
			ObjectMeta: metav1.ObjectMeta{Name: "pv-fast", UID: "pv-fast"},
			Spec: corev1.PersistentVolumeSpec{
				StorageClassName: "fast",
				Capacity:         corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1Gi")},
				ClaimRef:         &corev1.ObjectReference{Namespace: "default", Name: "data", UID: "pvc-data"},
			},
			Status: corev1.PersistentVolumeStatus{Phase: corev1.VolumeBound},
		},
		&corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Name: "data", Namespace: "default", UID: "pvc-data"},
			Spec: corev1.PersistentVolumeClaimSpec{
				StorageClassName: stringPtr("fast"),
				VolumeName:       "pv-fast",
				Resources: corev1.VolumeResourceRequirements{
					Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1Gi")},
				},
			},
			Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound},
		},
	)

	detail, err := NewStorageOverviewService().BuildStorageClassDetail(context.Background(), clientset, "fast")
	if err != nil {
		t.Fatalf("BuildStorageClassDetail returned error: %v", err)
	}
	if detail.StorageClass == nil || detail.StorageClass.Name != "fast" {
		t.Fatalf("expected fast StorageClass detail, got %+v", detail.StorageClass)
	}
	if len(detail.PVCPreview) != 1 || detail.PVCPreview[0].PVCName != "data" {
		t.Fatalf("expected PVC preview, got %+v", detail.PVCPreview)
	}
	if len(detail.PVPreview) != 1 || detail.PVPreview[0].Name != "pv-fast" {
		t.Fatalf("expected PV preview, got %+v", detail.PVPreview)
	}
}

func findingSummaryHas(items []StorageFindingSummary, code string, severity string, resourceName string, count int) bool {
	for _, item := range items {
		if item.Code == code && item.Severity == severity && item.Resource == resourceName && item.Count == count {
			return true
		}
	}
	return false
}

func stringPtr(value string) *string {
	return &value
}
