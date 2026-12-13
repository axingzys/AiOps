//go:build storage_kind

package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"io"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
	"strings"
	"sync"
	"testing"
	"time"
)

func storageSnapshotFixture(t *testing.T, f *storageIntegrationFixture, class, source, name string) *unstructured.Unstructured {
	t.Helper()
	pvc, err := f.k.CoreV1().PersistentVolumeClaims(f.namespace).Get(context.Background(), source, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ref := StorageResourceRef(f.cluster, "PersistentVolumeClaim", pvc)
	plan, err := f.plans.Create(context.Background(), f.actor, f.cluster, StoragePlanRequest{Action: "snapshot.create", Source: &ref, Name: name, Namespace: f.namespace, SnapshotClassName: class})
	if err != nil {
		t.Fatal(err)
	}
	op, err := f.plans.Submit(context.Background(), f.actor, f.cluster, plan.ID, plan.Hash, uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	stored := storageExecuteOne(t, f, op.ID)
	if stored.Status != model.ResourceOperationSucceeded {
		t.Fatalf("snapshot create %s %s", stored.Status, stored.ErrorCode)
	}
	out, err := storageGetSnapshotObject(context.Background(), f.k, storageAddress(f.cluster, "VolumeSnapshot", f.namespace, name))
	if err != nil {
		t.Fatal(err)
	}
	if !snapBool(out, "status", "readyToUse") {
		t.Fatal("snapshot success before ready")
	}
	return out
}
func storageFixturePod(t *testing.T, f *storageIntegrationFixture, name, claim, command, expected string) {
	t.Helper()
	ctx := context.Background()
	_, err := f.k.CoreV1().Pods(f.namespace).Create(ctx, &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "fixture", Image: "registry.k8s.io/sig-storage/hostpathplugin:v1.17.1", Command: []string{"/bin/sh", "-c", command}, VolumeMounts: []corev1.VolumeMount{{Name: "data", MountPath: "/data"}}}}, Volumes: []corev1.Volume{{Name: "data", VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: claim}}}}}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		req := f.k.CoreV1().Pods(f.namespace).GetLogs(name, &corev1.PodLogOptions{Container: "fixture"})
		stream, e := req.Stream(ctx)
		if e == nil {
			raw, _ := io.ReadAll(io.LimitReader(stream, 4096))
			stream.Close()
			if strings.Contains(string(raw), expected) {
				return
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("isolated fixture did not report expected sample")
}
func storageRestorePlan(t *testing.T, f *storageIntegrationFixture, actor uint, snapshot *unstructured.Unstructured, class, name string) *StoragePlanPreview {
	t.Helper()
	ref := StorageResourceRef(f.cluster, "VolumeSnapshot", snapshot)
	p, e := f.plans.Create(context.Background(), actor, f.cluster, StoragePlanRequest{Action: "snapshot.restore", Source: &ref, Name: name, Namespace: f.namespace, Capacity: "10Mi", StorageClassMode: "named", StorageClassName: class})
	if e != nil {
		t.Fatal(e)
	}
	return p
}
func storageDeletePlan(t *testing.T, f *storageIntegrationFixture, snapshot *unstructured.Unstructured) *StoragePlanPreview {
	t.Helper()
	current, err := storageGetSnapshotObject(context.Background(), f.k, StorageResourceRef(f.cluster, "VolumeSnapshot", snapshot))
	if err != nil {
		t.Fatal(err)
	}
	if current.GetUID() != snapshot.GetUID() {
		t.Fatal("snapshot lifetime changed in fixture")
	}
	snapshot = current
	p, e := f.plans.Create(context.Background(), f.actor, f.cluster, StoragePlanRequest{Action: "snapshot.delete", Target: StorageResourceRef(f.cluster, "VolumeSnapshot", snapshot)})
	if e != nil {
		t.Fatal(e)
	}
	return p
}
func storageExecuteForActor(t *testing.T, f *storageIntegrationFixture, id string, actor uint) *model.ResourceOperation {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	claimed, e := f.ops.claim(ctx)
	if e != nil || claimed.ID != id {
		t.Fatal("unexpected snapshot queue", e)
	}
	f.ops.execute(ctx, claimed)
	op, e := f.ops.Get(context.Background(), actor, id)
	if e != nil {
		t.Fatal(e)
	}
	return op
}
func TestStorageSnapshotKindMySQLRestoreDataDeletionPoliciesAndCrossActorFence(t *testing.T) {
	f := storagePlanIntegration(t)
	ctx := context.Background()
	class := "snapshot-storage-" + uuid.NewString()
	mode := storagev1.VolumeBindingImmediate
	_, e := f.k.StorageV1().StorageClasses().Create(ctx, &storagev1.StorageClass{ObjectMeta: metav1.ObjectMeta{Name: class}, Provisioner: "hostpath.csi.k8s.io", VolumeBindingMode: &mode}, metav1.CreateOptions{})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = f.k.StorageV1().StorageClasses().Delete(ctx, class, metav1.DeleteOptions{}) })
	client, e := dynamic.NewForConfig(f.config)
	if e != nil {
		t.Fatal(e)
	}
	classGVR, _, _ := StorageKindResource("VolumeSnapshotClass")
	retainClass := "retain-" + uuid.NewString()
	_, e = client.Resource(classGVR).Create(ctx, &unstructured.Unstructured{Object: map[string]interface{}{"apiVersion": "snapshot.storage.k8s.io/v1", "kind": "VolumeSnapshotClass", "metadata": map[string]interface{}{"name": retainClass}, "driver": "hostpath.csi.k8s.io", "deletionPolicy": "Retain"}}, metav1.CreateOptions{})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = client.Resource(classGVR).Delete(ctx, retainClass, metav1.DeleteOptions{}) })
	_, e = f.k.CoreV1().PersistentVolumeClaims(f.namespace).Create(ctx, &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "source"}, Spec: corev1.PersistentVolumeClaimSpec{StorageClassName: &class, AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}, Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("10Mi")}}}}, metav1.CreateOptions{})
	if e != nil {
		t.Fatal(e)
	}
	source := storageWaitPVC(t, f, "source")
	sample := "opshub-isolated-restore-" + uuid.NewString()
	hash := sha256.Sum256([]byte(sample))
	digest := hex.EncodeToString(hash[:])
	storageFixturePod(t, f, "source-consumer", "source", fmt.Sprintf("printf '%s' > /data/payload; sha256sum /data/payload; echo SOURCE_READY; sleep 3600", sample), "SOURCE_READY")
	sourcePod, e := f.k.CoreV1().Pods(f.namespace).Get(ctx, "source-consumer", metav1.GetOptions{})
	if e != nil {
		t.Fatal(e)
	}
	source, e = f.k.CoreV1().PersistentVolumeClaims(f.namespace).Get(ctx, source.Name, metav1.GetOptions{})
	if e != nil {
		t.Fatal(e)
	}
	detail, e := ReadStorageResourceDetail(ctx, f.k, StorageResourceRef(f.cluster, "PersistentVolumeClaim", source))
	if e != nil || len(detail.Consumers) == 0 {
		t.Fatal("real CSI consumer chain missing", e)
	}
	delSnapshot := storageSnapshotFixture(t, f, "csi-hostpath-snapclass", "source", "delete-snapshot")
	retained := storageSnapshotFixture(t, f, retainClass, "source", "retained-snapshot")
	retainedContent, e := storageBoundSnapshotContent(ctx, f.k, f.cluster, retained)
	if e != nil {
		t.Fatal(e)
	}
	contentGVR, _, _ := StorageKindResource("VolumeSnapshotContent")
	t.Cleanup(func() { _ = client.Resource(contentGVR).Delete(ctx, retainedContent.GetName(), metav1.DeleteOptions{}) })
	restore := storageRestorePlan(t, f, f.actor, delSnapshot, class, "restored")
	queued, e := f.plans.Submit(ctx, f.actor, f.cluster, restore.ID, restore.Hash, uuid.NewString())
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.plans.Create(ctx, f.actor, f.cluster, StoragePlanRequest{Action: "snapshot.delete", Target: StorageResourceRef(f.cluster, "VolumeSnapshot", delSnapshot)}); !errors.Is(e, ErrStorageSnapshotInUse) {
		t.Fatal("queued restore did not block delete", e)
	}
	done := storageExecuteOne(t, f, queued.ID)
	if done.Status != model.ResourceOperationSucceeded {
		t.Fatal("restore create failed", done.ErrorCode)
	}
	var outcome map[string]interface{}
	_ = json.Unmarshal(done.Result, &outcome)
	if outcome["newPvcCreated"] != true || outcome["applicationVerification"] != "not_verified" {
		t.Fatal("restore conflated lifecycle with application")
	}
	var uses int64
	_ = f.plans.db.Model(&model.StorageSnapshotUse{}).Where("operation_id = ? AND released_at IS NULL", done.ID).Count(&uses).Error
	if uses != 1 {
		t.Fatal("object_created released source prematurely")
	}
	restoredPVC := storageWaitPVC(t, f, "restored")
	if restoredPVC.UID == source.UID {
		t.Fatal("restore reused source UID")
	}
	storageFixturePod(t, f, "restore-verifier", "restored", "sha256sum /data/payload; echo RESTORE_VERIFIED; sleep 3600", digest)
	reconciled, e := f.plans.ReconcileOwnSnapshotUse(ctx, f.actor, f.cluster, done.ID)
	if e != nil || reconciled.State != "released" || reconciled.EvidenceCode != "target_uid_csi_restore_bound" {
		t.Fatal("provisioning evidence did not release use", e, reconciled)
	}
	currentSource, e := f.k.CoreV1().PersistentVolumeClaims(f.namespace).Get(ctx, "source", metav1.GetOptions{})
	if e != nil || currentSource.UID != source.UID || currentSource.Spec.DataSource != nil {
		t.Fatal("product changed original source", e)
	}
	currentPod, e := f.k.CoreV1().Pods(f.namespace).Get(ctx, "source-consumer", metav1.GetOptions{})
	if e != nil || currentPod.UID != sourcePod.UID {
		t.Fatal("product replaced original consumer", e)
	}
	deletion := storageDeletePlan(t, f, delSnapshot)
	deleteOp, e := f.plans.Submit(ctx, f.actor, f.cluster, deletion.ID, deletion.Hash, uuid.NewString())
	if e != nil {
		t.Fatal(e)
	}
	deleted := storageExecuteOne(t, f, deleteOp.ID)
	if deleted.Status != model.ResourceOperationSucceeded {
		t.Fatal("Delete policy task failed", deleted.ErrorCode)
	}
	if _, e = storageGetSnapshotObject(ctx, f.k, StorageResourceRef(f.cluster, "VolumeSnapshot", delSnapshot)); !apierrors.IsNotFound(e) {
		t.Fatal("snapshot not deleted", e)
	}
	// Source PVC lifetime may end; ready snapshot/content remain a valid source.
	_ = f.k.CoreV1().Pods(f.namespace).Delete(ctx, "source-consumer", metav1.DeleteOptions{GracePeriodSeconds: func() *int64 { z := int64(0); return &z }()})
	_ = f.k.CoreV1().PersistentVolumeClaims(f.namespace).Delete(ctx, "source", metav1.DeleteOptions{})
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		_, e = f.k.CoreV1().PersistentVolumeClaims(f.namespace).Get(ctx, "source", metav1.GetOptions{})
		if apierrors.IsNotFound(e) {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if !apierrors.IsNotFound(e) {
		t.Fatal("source fixture did not disappear")
	}
	restore = storageRestorePlan(t, f, f.actor+1, retained, class, "from-deleted-source")
	queued, e = f.plans.Submit(ctx, f.actor+1, f.cluster, restore.ID, restore.Hash, uuid.NewString())
	if e != nil {
		t.Fatal(e)
	}
	done = storageExecuteForActor(t, f, queued.ID, f.actor+1)
	if done.Status != model.ResourceOperationSucceeded {
		t.Fatal("historical snapshot restore failed", done.ErrorCode)
	}
	_ = storageWaitPVC(t, f, "from-deleted-source")
	storageFixturePod(t, f, "historical-verifier", "from-deleted-source", "sha256sum /data/payload; sleep 3600", digest)
	if _, e = f.plans.ReconcileOwnSnapshotUse(ctx, f.actor+1, f.cluster, done.ID); e != nil {
		t.Fatal(e)
	}

	// An externally removed WFFC target must not implicitly release the source.
	// The administrator records current absence through the minimal context.
	wffcClass := "snapshot-wffc-" + uuid.NewString()
	wffc := storagev1.VolumeBindingWaitForFirstConsumer
	if _, e = f.k.StorageV1().StorageClasses().Create(ctx, &storagev1.StorageClass{ObjectMeta: metav1.ObjectMeta{Name: wffcClass}, Provisioner: "hostpath.csi.k8s.io", VolumeBindingMode: &wffc}, metav1.CreateOptions{}); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = f.k.StorageV1().StorageClasses().Delete(ctx, wffcClass, metav1.DeleteOptions{}) })
	retained, e = storageGetSnapshotObject(ctx, f.k, StorageResourceRef(f.cluster, "VolumeSnapshot", retained))
	if e != nil {
		t.Fatal(e)
	}
	pendingRestore := storageRestorePlan(t, f, f.actor+1, retained, wffcClass, "external-removed-restore")
	pendingOp, e := f.plans.Submit(ctx, f.actor+1, f.cluster, pendingRestore.ID, pendingRestore.Hash, uuid.NewString())
	if e != nil {
		t.Fatal(e)
	}
	if e = f.plans.ReleaseSnapshotUse(ctx, f.actor, f.cluster, pendingOp.ID, ResourceOperationResolutionRequest{Acknowledgement: "I_VERIFIED_RESTORE_DEPENDENCY_RESOLVED", ExecutionStopped: true, ResourceAbsent: true}); e == nil {
		t.Fatal("active restore dependency manually released")
	}
	pendingDone := storageExecuteForActor(t, f, pendingOp.ID, f.actor+1)
	if pendingDone.Status != model.ResourceOperationSucceeded {
		t.Fatal(pendingDone.ErrorCode)
	}
	verification, e := f.plans.VerificationContext(ctx, f.actor, f.cluster, pendingOp.ID)
	if e != nil || !verification.SourceDependencyHeld || verification.LiveRef == nil {
		t.Fatal("administrator missing dependency context", e)
	}
	minimal, _ := json.Marshal(verification)
	if strings.Contains(string(minimal), "actorId") || strings.Contains(string(minimal), "result") || strings.Contains(string(minimal), "payload") {
		t.Fatal("administrator received other actor task body")
	}
	// This deletion is a fixture action, not an OpsHub recovery shortcut.
	if e = f.k.CoreV1().PersistentVolumeClaims(f.namespace).Delete(ctx, "external-removed-restore", metav1.DeleteOptions{}); e != nil {
		t.Fatal(e)
	}
	deadline = time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		verification, e = f.plans.VerificationContext(ctx, f.actor, f.cluster, pendingOp.ID)
		if e == nil && verification.ResourceAbsent {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if e != nil || !verification.ResourceAbsent || !verification.SourceDependencyHeld {
		t.Fatal("absence was inferred as implicit source release", e)
	}
	if e = f.plans.ReleaseSnapshotUse(ctx, f.actor, f.cluster, pendingOp.ID, ResourceOperationResolutionRequest{Acknowledgement: "I_VERIFIED_RESTORE_DEPENDENCY_RESOLVED", ExecutionStopped: true, ExpectedTargetUID: verification.Target.UID, ResourceAbsent: true}); e != nil {
		t.Fatal("explicit administrator release failed", e)
	}

	// Two actors contend over the source UID, despite having different targets.
	retained, e = storageGetSnapshotObject(ctx, f.k, StorageResourceRef(f.cluster, "VolumeSnapshot", retained))
	if e != nil {
		t.Fatal(e)
	}
	rp := storageRestorePlan(t, f, f.actor+1, retained, class, "racing-restore")
	dp := storageDeletePlan(t, f, retained)
	var wg sync.WaitGroup
	var ro, do *model.ResourceOperation
	var re, de error
	wg.Add(2)
	go func() {
		defer wg.Done()
		ro, re = f.plans.Submit(ctx, f.actor+1, f.cluster, rp.ID, rp.Hash, uuid.NewString())
	}()
	go func() {
		defer wg.Done()
		do, de = f.plans.Submit(ctx, f.actor, f.cluster, dp.ID, dp.Hash, uuid.NewString())
	}()
	wg.Wait()
	if (re == nil) == (de == nil) {
		t.Fatalf("source fence allowed both or neither: restore=%v delete=%v", re, de)
	}
	if re == nil {
		if !errors.Is(de, ErrStorageSnapshotInUse) {
			t.Fatal("unexpected delete conflict", de)
		}
		cancelled, e := f.ops.Cancel(ctx, f.actor+1, ro.ID)
		if e != nil || cancelled.Status != model.ResourceOperationCancelled {
			t.Fatal("queued use cancellation failed", e)
		}
		dp = storageDeletePlan(t, f, retained)
		do, e = f.plans.Submit(ctx, f.actor, f.cluster, dp.ID, dp.Hash, uuid.NewString())
		if e != nil {
			t.Fatal(e)
		}
	} else if !errors.Is(re, ErrStorageSnapshotInUse) {
		t.Fatal("unexpected restore conflict", re)
	}
	deleted = storageExecuteOne(t, f, do.ID)
	if deleted.Status != model.ResourceOperationSucceeded {
		t.Fatal("Retain policy deletion failed", deleted.ErrorCode)
	}
	content, e := storageGetSnapshotObject(ctx, f.k, StorageResourceRef(f.cluster, "VolumeSnapshotContent", retainedContent))
	if e != nil || content.GetUID() != retainedContent.GetUID() {
		t.Fatal("Retain removed content", e)
	}
	t.Logf("snapshot restore fixture SHA256 %s; app consistency deliberately not claimed", digest)
}

func TestStorageSnapshotKindControllerErrorAndTimeoutRetainReservations(t *testing.T) {
	f := storagePlanIntegration(t)
	ctx := context.Background()
	class := "snapshot-errors-" + uuid.NewString()
	mode := storagev1.VolumeBindingImmediate
	_, e := f.k.StorageV1().StorageClasses().Create(ctx, &storagev1.StorageClass{ObjectMeta: metav1.ObjectMeta{Name: class}, Provisioner: "hostpath.csi.k8s.io", VolumeBindingMode: &mode}, metav1.CreateOptions{})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = f.k.StorageV1().StorageClasses().Delete(ctx, class, metav1.DeleteOptions{}) })
	_, e = f.k.CoreV1().PersistentVolumeClaims(f.namespace).Create(ctx, &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "source"}, Spec: corev1.PersistentVolumeClaimSpec{StorageClassName: &class, AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}, Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("10Mi")}}}}, metav1.CreateOptions{})
	if e != nil {
		t.Fatal(e)
	}
	source := storageWaitPVC(t, f, "source")
	controller, e := f.k.AppsV1().Deployments("kube-system").Get(ctx, "snapshot-controller", metav1.GetOptions{})
	if e != nil {
		t.Fatal(e)
	}
	original := *controller.Spec.Replicas
	zero := int32(0)
	controller.Spec.Replicas = &zero
	if _, e = f.k.AppsV1().Deployments("kube-system").Update(ctx, controller, metav1.UpdateOptions{}); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		current, err := f.k.AppsV1().Deployments("kube-system").Get(context.Background(), "snapshot-controller", metav1.GetOptions{})
		if err == nil {
			current.Spec.Replicas = &original
			_, _ = f.k.AppsV1().Deployments("kube-system").Update(context.Background(), current, metav1.UpdateOptions{})
		}
	})
	selector := metav1.FormatLabelSelector(controller.Spec.Selector)
	deadline := time.Now().Add(40 * time.Second)
	stopped := false
	for time.Now().Before(deadline) {
		pods, e := f.k.CoreV1().Pods("kube-system").List(ctx, metav1.ListOptions{LabelSelector: selector})
		if e == nil && len(pods.Items) == 0 {
			stopped = true
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if !stopped {
		t.Fatal("isolated controller did not stop")
	}
	client, e := dynamic.NewForConfig(f.config)
	if e != nil {
		t.Fatal(e)
	}
	gvr, _, _ := StorageKindResource("VolumeSnapshot")
	for _, failure := range []string{"controller-error", "controller-timeout"} {
		source, e = f.k.CoreV1().PersistentVolumeClaims(f.namespace).Get(ctx, "source", metav1.GetOptions{})
		if e != nil {
			t.Fatal(e)
		}
		ref := StorageResourceRef(f.cluster, "PersistentVolumeClaim", source)
		plan, e := f.plans.Create(ctx, f.actor, f.cluster, StoragePlanRequest{Action: "snapshot.create", Source: &ref, Name: failure, Namespace: f.namespace, SnapshotClassName: "csi-hostpath-snapclass"})
		if e != nil {
			t.Fatal(e)
		}
		queued, e := f.plans.Submit(ctx, f.actor, f.cluster, plan.ID, plan.Hash, uuid.NewString())
		if e != nil {
			t.Fatal(e)
		}
		claimed, e := f.ops.claim(ctx)
		if e != nil || claimed.ID != queued.ID {
			t.Fatal("queue claim failed", e)
		}
		executionCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		done := make(chan struct{})
		go func() { f.ops.execute(executionCtx, claimed); close(done) }()
		if failure == "controller-error" {
			deadline := time.Now().Add(3 * time.Second)
			patched := false
			for time.Now().Before(deadline) {
				obj, e := client.Resource(gvr).Namespace(f.namespace).Get(ctx, failure, metav1.GetOptions{})
				if e == nil {
					obj.Object["status"] = map[string]interface{}{"readyToUse": false, "error": map[string]interface{}{"message": "CSI failed password=sentinel", "time": time.Now().UTC().Format(time.RFC3339)}}
					_, e = client.Resource(gvr).Namespace(f.namespace).UpdateStatus(ctx, obj, metav1.UpdateOptions{})
					if e == nil {
						patched = true
						break
					}
				}
				time.Sleep(50 * time.Millisecond)
			}
			if !patched {
				cancel()
				<-done
				t.Fatal("fixture status failure injection failed")
			}
		}
		<-done
		cancel()
		op, e := f.ops.Get(ctx, f.actor, queued.ID)
		if e != nil {
			t.Fatal(e)
		}
		if op.Status != model.ResourceOperationNeedsAttention {
			t.Fatal("snapshot uncertainty auto-released", failure, op.Status, op.ErrorCode)
		}
		if strings.Contains(string(op.Result), "sentinel") {
			t.Fatal("controller secret escaped into task result")
		}
		var locks int64
		_ = f.plans.db.Model(&model.ResourceOperationLock{}).Where("operation_id = ?", op.ID).Count(&locks).Error
		if locks != 1 {
			t.Fatal("snapshot target reservation released")
		}
		obj, e := client.Resource(gvr).Namespace(f.namespace).Get(ctx, failure, metav1.GetOptions{})
		if e != nil {
			t.Fatal(e)
		}
		sref := StorageResourceRef(f.cluster, "VolumeSnapshot", obj)
		if _, e = f.plans.Create(ctx, f.actor, f.cluster, StoragePlanRequest{Action: "snapshot.restore", Source: &sref, Name: "not-ready-restore", Namespace: f.namespace, Capacity: "10Mi", StorageClassMode: "named", StorageClassName: class}); !errors.Is(e, ErrStoragePlanRejected) {
			t.Fatal("not-ready snapshot permitted restore", e)
		}
	}
}
