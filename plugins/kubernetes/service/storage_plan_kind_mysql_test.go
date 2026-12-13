//go:build storage_kind

package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	storagev1 "k8s.io/api/storage/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

type storageIntegrationFixture struct {
	plans     *StoragePlanService
	ops       *ResourceOperationService
	config    *rest.Config
	k         *kubernetes.Clientset
	actor     uint
	cluster   uint
	namespace string
}

func storagePlanIntegration(t *testing.T) *storageIntegrationFixture {
	t.Helper()
	cfg, k := storageKindClient(t)
	db := resourceOperationMySQLDB(t)
	if err := MigrateStoragePlans(db); err != nil {
		t.Fatal(err)
	}
	const actor uint = 987654410
	const cluster uint = 987654410
	for _, sql := range []string{"INSERT INTO sys_user(id,status) VALUES (987654410,1),(987654411,1) ON DUPLICATE KEY UPDATE status=1,deleted_at=NULL", "INSERT INTO sys_role(id,code,status) VALUES (987654410,'admin',1),(987654411,'viewer',1) ON DUPLICATE KEY UPDATE status=1,deleted_at=NULL", "INSERT IGNORE INTO sys_user_role(user_id,role_id) VALUES (987654410,987654410),(987654411,987654411)", "INSERT INTO k8s_clusters(id,is_deleted) VALUES (987654410,0) ON DUPLICATE KEY UPDATE is_deleted=0"} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	ns, err := k.CoreV1().Namespaces().Create(context.Background(), &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "storage-lifecycle-"}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	plans := NewStoragePlanService(db, nil)
	plans.pollInterval = 200 * time.Millisecond
	plans.resolveConfig = func(ctx context.Context, clusterID, user uint) (*rest.Config, error) {
		if clusterID != cluster || user != actor && user != actor+1 {
			return nil, ErrClusterAccessDenied
		}
		if _, err := resolveActivePlatformAdmin(ctx, db, user); err != nil {
			return nil, err
		}
		return rest.CopyConfig(cfg), nil
	}
	ops := NewResourceOperationService(db, nil)
	ops.resolveConfig = plans.resolveConfig
	if err = RegisterStorageOperationExecutors(ops, plans); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPSHUB_STORAGE_PLAN_KEY", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{3}, 32)))
	for _, a := range storageActions {
		t.Setenv(storageActionEnv[a], "true")
		if _, err := plans.UpdatePolicy(context.Background(), actor, cluster, a, true, 0); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		_ = k.CoreV1().Namespaces().Delete(context.Background(), ns.Name, metav1.DeleteOptions{})
		var opIDs []string
		_ = db.Model(&model.ResourceOperation{}).Where("actor_id IN ?", []uint{actor, actor + 1}).Pluck("id", &opIDs).Error
		if len(opIDs) > 0 {
			_ = db.Where("operation_id IN ?", opIDs).Delete(&model.ResourceOperationLock{}).Error
			_ = db.Where("operation_id IN ?", opIDs).Delete(&model.ResourceOperationEvent{}).Error
			_ = db.Where("operation_id IN ?", opIDs).Delete(&model.StorageSnapshotUse{}).Error
		}
		_ = db.Where("actor_id IN ?", []uint{actor, actor + 1}).Delete(&model.ResourceOperation{}).Error
		_ = db.Where("actor_id IN ?", []uint{actor, actor + 1}).Delete(&model.StoragePlan{}).Error
		_ = db.Where("cluster_id = ?", cluster).Delete(&model.StorageActionPolicy{}).Error
		_ = db.Exec("DELETE FROM sys_user_role WHERE user_id IN (987654410,987654411)").Error
		_ = db.Exec("DELETE FROM sys_user WHERE id IN (987654410,987654411)").Error
		_ = db.Exec("DELETE FROM sys_role WHERE id IN (987654410,987654411)").Error
		_ = db.Exec("DELETE FROM k8s_clusters WHERE id=987654410").Error
	})
	return &storageIntegrationFixture{plans, ops, cfg, k, actor, cluster, ns.Name}
}
func storageExecuteOne(t *testing.T, f *storageIntegrationFixture, id string) *model.ResourceOperation {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	op, err := f.ops.claim(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if op.ID != id {
		t.Fatalf("unexpected queue target %s", op.ID)
	}
	f.ops.execute(ctx, op)
	stored, err := f.ops.Get(context.Background(), f.actor, id)
	if err != nil {
		t.Fatal(err)
	}
	return stored
}
func storageWaitPVC(t *testing.T, f *storageIntegrationFixture, name string) *corev1.PersistentVolumeClaim {
	t.Helper()
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		p, e := f.k.CoreV1().PersistentVolumeClaims(f.namespace).Get(context.Background(), name, metav1.GetOptions{})
		if e == nil && p.Status.Phase == corev1.ClaimBound {
			return p
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("PVC did not bind")
	return nil
}
func TestStoragePlanKindMySQLAtomicSubmissionCreateExpandAndStop(t *testing.T) {
	f := storagePlanIntegration(t)
	ctx := context.Background()
	className := "storage-ci-" + uuid.NewString()
	allow := true
	preview, err := f.plans.Create(ctx, f.actor, f.cluster, StoragePlanRequest{Action: "storageclass.create", Template: &StorageClassTemplateRequest{Template: "csi-generic", Name: className, Provisioner: "hostpath.csi.k8s.io", ReclaimPolicy: "Delete", VolumeBindingMode: "Immediate", AllowVolumeExpansion: &allow, Annotations: map[string]string{"example": "sentinel-sensitive"}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.k.StorageV1().StorageClasses().Delete(ctx, className, metav1.DeleteOptions{}) })
	if _, e := f.k.StorageV1().StorageClasses().Get(ctx, className, metav1.GetOptions{}); !apierrors.IsNotFound(e) {
		t.Fatal("plan precheck created class")
	}
	var record model.StoragePlan
	if e := f.plans.db.Where("id = ?", preview.ID).First(&record).Error; e != nil {
		t.Fatal(e)
	}
	if bytes.Contains(record.EncryptedMaterial, []byte("sentinel-sensitive")) || strings.Contains(record.PublicJSON, "sentinel-sensitive") {
		t.Fatal("plan plaintext leaked")
	}
	op, e := f.plans.Submit(ctx, f.actor, f.cluster, preview.ID, preview.Hash, "class-"+uuid.NewString())
	if e != nil {
		t.Fatal(e)
	}
	if result := storageExecuteOne(t, f, op.ID); result.Status != model.ResourceOperationSucceeded {
		t.Fatalf("class create: %+v", result)
	}
	request := StoragePlanRequest{Action: "pvc.create", Namespace: f.namespace, Name: "data", Capacity: "10Mi", StorageClassMode: "named", StorageClassName: className}
	preview, e = f.plans.Create(ctx, f.actor, f.cluster, request)
	if e != nil {
		t.Fatal(e)
	}
	idem := "pvc-" + uuid.NewString()
	var wg sync.WaitGroup
	var mu sync.Mutex
	ids := []string{}
	errs := []error{}
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			op, e := f.plans.Submit(ctx, f.actor, f.cluster, preview.ID, preview.Hash, idem)
			mu.Lock()
			defer mu.Unlock()
			if e != nil {
				errs = append(errs, e)
			} else {
				ids = append(ids, op.ID)
			}
		}()
	}
	wg.Wait()
	if len(errs) > 0 || len(ids) != 12 {
		t.Fatal("duplicate enqueue did not converge", errs)
	}
	for _, id := range ids {
		if id != ids[0] {
			t.Fatal("plan duplicated")
		}
	}
	// A different plan aimed at the reserved name must roll back its consumption.
	competing, e := f.plans.Create(ctx, f.actor, f.cluster, request)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.plans.Submit(ctx, f.actor, f.cluster, competing.ID, competing.Hash, "competing-"+uuid.NewString()); !errors.Is(e, ErrResourceOperationTargetBusy) {
		t.Fatalf("target lock bypass: %v", e)
	}
	record = model.StoragePlan{}
	if e = f.plans.db.Where("id = ?", competing.ID).First(&record).Error; e != nil {
		t.Fatal(e)
	}
	if record.OperationID != nil {
		t.Fatal("failed enqueue consumed plan")
	}
	createdOp := storageExecuteOne(t, f, ids[0])
	if createdOp.Status != model.ResourceOperationSucceeded {
		t.Fatalf("PVC create: %+v", createdOp)
	}
	var result map[string]interface{}
	_ = json.Unmarshal(createdOp.Result, &result)
	if result["completionGoal"] != "object_created" || result["createdRef"] == nil {
		t.Fatal("creation claimed readiness or lost UID")
	}
	pvc := storageWaitPVC(t, f, "data")
	pod, err := f.k.CoreV1().Pods(f.namespace).Create(ctx, &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "test-consumer"}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Image: "registry.k8s.io/sig-storage/hostpathplugin:v1.17.1", Command: []string{"/bin/sh", "-c"}, Args: []string{"printf storage-fixture-data > /data/payload; echo SOURCE_READY; sleep 3600"}, VolumeMounts: []corev1.VolumeMount{{Name: "data", MountPath: "/data"}}}}, Volumes: []corev1.Volume{{Name: "data", VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: "data"}}}}}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_ = pod
	deadline := time.Now().Add(45 * time.Second)
	running := false
	for time.Now().Before(deadline) {
		p, e := f.k.CoreV1().Pods(f.namespace).Get(ctx, "test-consumer", metav1.GetOptions{})
		if e == nil && p.Status.Phase == corev1.PodRunning {
			running = true
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if !running {
		t.Fatal("fixture consumer did not become Running")
	}
	pvc, err = f.k.CoreV1().PersistentVolumeClaims(f.namespace).Get(ctx, "data", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	preview, err = f.plans.Create(ctx, f.actor, f.cluster, StoragePlanRequest{Action: "pvc.expand", Target: StorageResourceRef(f.cluster, "PersistentVolumeClaim", pvc), Capacity: "20Mi"})
	if err != nil {
		t.Fatal(err)
	}
	expand, e := f.plans.Submit(ctx, f.actor, f.cluster, preview.ID, preview.Hash, "expand-"+uuid.NewString())
	if e != nil {
		t.Fatal(e)
	}
	expanded := storageExecuteOne(t, f, expand.ID)
	if expanded.Status != model.ResourceOperationSucceeded {
		t.Fatalf("real CSI expansion: %+v", expanded)
	}
	_ = json.Unmarshal(expanded.Result, &result)
	if result["completionGoal"] != "capacity_reconciled" || result["runtimeVerified"] != false {
		t.Fatal("expansion confused report and runtime")
	}
	// A fresh service instance recovers the same actor's historical task even
	// with expired plan and a current shared stop revision.
	if err = f.plans.db.Model(&model.StoragePlan{}).Where("id = ?", preview.ID).Update("expires_at", time.Now().Add(-time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	p, _ := StorageCurrentActionPolicy(ctx, f.plans.db, f.cluster, "pvc.expand")
	if _, e = f.plans.UpdatePolicy(ctx, f.actor, f.cluster, "pvc.expand", false, p.Revision); e != nil {
		t.Fatal(e)
	}
	b := NewResourceOperationService(f.plans.db, nil)
	b.resolveConfig = f.plans.resolveConfig
	bplans := NewStoragePlanService(f.plans.db, nil)
	bplans.resolveConfig = f.plans.resolveConfig
	if e = RegisterStorageOperationExecutors(b, bplans); e != nil {
		t.Fatal(e)
	}
	if _, e = b.Get(ctx, f.actor, expand.ID); e != nil {
		t.Fatal("historical task lost through expiry or stop", e)
	}
	if _, e = b.Get(ctx, f.actor+1, expand.ID); e == nil {
		t.Fatal("another actor read task")
	}
	if _, e = b.List(ctx, f.actor+1, 20); e != nil {
		t.Fatal("valid ordinary actor task history was admin-gated", e)
	}
	request.Name = "revoked"
	preview, e = f.plans.Create(ctx, f.actor, f.cluster, request)
	if e != nil {
		t.Fatal(e)
	}
	op, e = f.plans.Submit(ctx, f.actor, f.cluster, preview.ID, preview.Hash, "revoke-"+uuid.NewString())
	if e != nil {
		t.Fatal(e)
	}
	if e = f.plans.db.Exec("UPDATE sys_user SET status=0 WHERE id=?", f.actor).Error; e != nil {
		t.Fatal(e)
	}
	claimed, e := f.ops.claim(ctx)
	if e != nil {
		t.Fatal(e)
	}
	f.ops.execute(ctx, claimed)
	_ = f.plans.db.Exec("UPDATE sys_user SET status=1 WHERE id=?", f.actor).Error
	revoked, e := f.ops.Get(ctx, f.actor, op.ID)
	if e != nil {
		t.Fatal(e)
	}
	if revoked.Status != model.ResourceOperationFailed {
		t.Fatal("revoked worker wrote or became retryable unknown", revoked.Status)
	}
	if _, e = f.k.CoreV1().PersistentVolumeClaims(f.namespace).Get(ctx, "revoked", metav1.GetOptions{}); !apierrors.IsNotFound(e) {
		t.Fatal("worker substituted privileged credentials")
	}
	// Two executable instances observe the shared revision; acknowledgement
	// records do not imply rollback of requests already in flight.
	if e = f.plans.observePolicy(ctx); e != nil {
		t.Fatal(e)
	}
	if e = bplans.observePolicy(ctx); e != nil {
		t.Fatal(e)
	}
	status, e := f.plans.PolicyStatus(ctx, f.actor, f.cluster)
	if e != nil || !status.AllInstancesAcknowledged {
		t.Fatal("stop revision not acknowledged", e)
	}
	f.plans.retirePolicyInstance()
	bplans.retirePolicyInstance()
	t.Log(fmt.Sprintf("isolated CSI create/expand and MySQL plan atomicity verified in %s", f.namespace))
}

func TestStoragePlanKindMySQLWaitingConsumerCancelAndUnknownOutcome(t *testing.T) {
	f := storagePlanIntegration(t)
	ctx := context.Background()
	name := "waiting-" + uuid.NewString()
	allow := true
	mode := storagev1.VolumeBindingWaitForFirstConsumer
	_, err := f.k.StorageV1().StorageClasses().Create(ctx, &storagev1.StorageClass{ObjectMeta: metav1.ObjectMeta{Name: name}, Provisioner: "hostpath.csi.k8s.io", VolumeBindingMode: &mode, AllowVolumeExpansion: &allow}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.k.StorageV1().StorageClasses().Delete(ctx, name, metav1.DeleteOptions{}) })
	request := StoragePlanRequest{Action: "pvc.create", Namespace: f.namespace, Name: "waiting", Capacity: "10Mi", StorageClassMode: "named", StorageClassName: name}
	p, err := f.plans.Create(ctx, f.actor, f.cluster, request)
	if err != nil {
		t.Fatal(err)
	}
	op, err := f.plans.Submit(ctx, f.actor, f.cluster, p.ID, p.Hash, uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	completed := storageExecuteOne(t, f, op.ID)
	if completed.Status != model.ResourceOperationSucceeded {
		t.Fatal(completed.ErrorCode)
	}
	live, err := f.k.CoreV1().PersistentVolumeClaims(f.namespace).Get(ctx, "waiting", metav1.GetOptions{})
	if err != nil || live.Status.Phase == corev1.ClaimBound {
		t.Fatal("WFFC task altered readiness", err)
	}
	pods, err := f.k.CoreV1().Pods(f.namespace).List(ctx, metav1.ListOptions{})
	if err != nil || len(pods.Items) != 0 {
		t.Fatal("product created a consumer", err)
	}
	request.Name = "cancelled"
	p, err = f.plans.Create(ctx, f.actor, f.cluster, request)
	if err != nil {
		t.Fatal(err)
	}
	op, err = f.plans.Submit(ctx, f.actor, f.cluster, p.ID, p.Hash, uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	cancelled, err := f.ops.Cancel(ctx, f.actor, op.ID)
	if err != nil || cancelled.Status != model.ResourceOperationCancelled {
		t.Fatal(err)
	}
	if _, err = f.k.CoreV1().PersistentVolumeClaims(f.namespace).Get(ctx, "cancelled", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatal("pending cancellation wrote")
	}
	request.Name = "expired"
	p, err = f.plans.Create(ctx, f.actor, f.cluster, request)
	if err != nil {
		t.Fatal(err)
	}
	expired := time.Now().UTC().Add(-time.Minute).Truncate(time.Millisecond)
	var stored model.StoragePlan
	if err = f.plans.db.Where("id = ?", p.ID).First(&stored).Error; err != nil {
		t.Fatal(err)
	}
	material, err := openStoragePlan(&stored)
	if err != nil {
		t.Fatal(err)
	}
	stored.ExpiresAt = expired
	stored.ExpiresAtUnixMilli = expired.UnixMilli()
	stored.Hash = storagePlanHash(&stored, material)
	key, _, _ := storagePlanCurrentKey()
	stored.EncryptedMaterial, err = sealStoragePlan(&stored, material, key)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.plans.db.Save(&stored).Error; err != nil {
		t.Fatal(err)
	}
	if _, err = f.plans.Submit(ctx, f.actor, f.cluster, p.ID, stored.Hash, uuid.NewString()); !errors.Is(err, ErrStoragePlanRejected) {
		t.Fatal("expired plan accepted", err)
	}
	request.Name = "unknown"
	p, err = f.plans.Create(ctx, f.actor, f.cluster, request)
	if err != nil {
		t.Fatal(err)
	}
	op, err = f.plans.Submit(ctx, f.actor, f.cluster, p.ID, p.Hash, uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	original := f.plans.resolveConfig
	f.plans.resolveConfig = func(ctx context.Context, c, a uint) (*rest.Config, error) {
		cfg, err := original(ctx, c, a)
		if err != nil {
			return nil, err
		}
		previous := cfg.WrapTransport
		cfg.WrapTransport = func(base http.RoundTripper) http.RoundTripper {
			if previous != nil {
				base = previous(base)
			}
			return storageDroppedCreateResponse{base}
		}
		return cfg, nil
	}
	unknown := storageExecuteOne(t, f, op.ID)
	if unknown.Status != model.ResourceOperationNeedsAttention {
		t.Fatalf("unknown write replayable: %s %s", unknown.Status, unknown.ErrorCode)
	}
	if _, err = f.k.CoreV1().PersistentVolumeClaims(f.namespace).Get(ctx, "unknown", metav1.GetOptions{}); err != nil {
		t.Fatal("unknown fixture did not actually write", err)
	}
	var locks int64
	_ = f.plans.db.Model(&model.ResourceOperationLock{}).Where("operation_id = ?", op.ID).Count(&locks).Error
	if locks != 1 {
		t.Fatal("unknown outcome released target")
	}
}

type storageDroppedCreateResponse struct{ base http.RoundTripper }

func (r storageDroppedCreateResponse) RoundTrip(req *http.Request) (*http.Response, error) {
	response, err := r.base.RoundTrip(req)
	if err == nil && req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/persistentvolumeclaims") && req.URL.Query().Get("dryRun") == "" && response.StatusCode < 300 {
		response.Body.Close()
		return nil, context.DeadlineExceeded
	}
	return response, err
}

func TestStoragePlanKindMySQLCrossInstanceTimezone(t *testing.T) {
	f := storagePlanIntegration(t)
	ctx := context.Background()
	config, err := mysqldriver.ParseDSN(os.Getenv("OPSHUB_RESOURCE_OPERATION_MYSQL_DSN"))
	if err != nil || config.DBName != "opshub_roadmap_test" {
		t.Fatal("refusing any database except disposable opshub_roadmap_test")
	}
	config.Loc, err = time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	config.ParseTime = true
	config.ClientFoundRows = true
	localDB, err := gorm.Open(mysql.Open(config.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	connection, err := localDB.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = connection.Close() })
	localPlans := NewStoragePlanService(localDB, nil)
	localPlans.resolveConfig = f.plans.resolveConfig
	localOperations := NewResourceOperationService(localDB, nil)
	localOperations.resolveConfig = f.plans.resolveConfig
	if err = RegisterStorageOperationExecutors(localOperations, localPlans); err != nil {
		t.Fatal(err)
	}
	preview, err := localPlans.Create(ctx, f.actor, f.cluster, StoragePlanRequest{Action: "pvc.create", Namespace: f.namespace, Name: "timezone", Capacity: "1Mi", StorageClassMode: "none"})
	if err != nil {
		t.Fatal("local-zone instance could not prepare", err)
	}
	var utcRead model.StoragePlan
	if err = f.plans.db.First(&utcRead, "id = ?", preview.ID).Error; err != nil {
		t.Fatal(err)
	}
	// MySQL DATETIME has no zone. The readers deliberately interpret the same
	// wall-clock column differently; cryptography and validity must use epoch.
	if utcRead.ExpiresAt.Sub(preview.ExpiresAt) != 8*time.Hour || !storagePlanExpiry(&utcRead).Equal(preview.ExpiresAt) {
		t.Fatal("fixture did not exercise different DATETIME interpretations")
	}
	if _, err = openStoragePlan(&utcRead); err != nil {
		t.Fatal("cross-instance decryption changed the plan identity", err)
	}
	op, err := f.plans.Submit(ctx, f.actor, f.cluster, preview.ID, preview.Hash, uuid.NewString())
	if err != nil {
		t.Fatal("UTC instance rejected a valid local-zone plan", err)
	}
	if done := storageExecuteOne(t, f, op.ID); done.Status != model.ResourceOperationSucceeded {
		t.Fatalf("cross-instance plan did not execute: %s %s", done.Status, done.ErrorCode)
	}
	if err = localPlans.observePolicy(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(localPlans.retirePolicyInstance)
	status, err := f.plans.PolicyStatus(ctx, f.actor, f.cluster)
	if err != nil || !status.AllInstancesAcknowledged || len(status.Instances) != 1 {
		t.Fatal("policy acknowledgement depended on the reader's time zone", err)
	}
	if delta := time.Since(status.Instances[0].LastSeenAt); delta < 0 || delta > 5*time.Second {
		t.Fatal("policy observation time was not normalized", delta)
	}
	if err = localDB.Model(&model.StoragePolicyInstance{}).Where("id = ?", localPlans.instanceID).Update("last_seen_unix_milli", time.Now().Add(-time.Minute).UnixMilli()).Error; err != nil {
		t.Fatal(err)
	}
	status, err = f.plans.PolicyStatus(ctx, f.actor, f.cluster)
	if err != nil || status.AllInstancesAcknowledged {
		t.Fatal("stale epoch acknowledgement was treated as current", err)
	}
	if err = localPlans.observePolicy(ctx); err != nil {
		t.Fatal(err)
	}
	live, err := f.k.CoreV1().PersistentVolumeClaims(f.namespace).Get(ctx, "timezone", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ref := StorageResourceRef(f.cluster, "PersistentVolumeClaim", live)
	patch := []byte(fmt.Sprintf(`[{"op":"test","path":"/metadata/resourceVersion","value":%q},{"op":"test","path":"/metadata/uid","value":%q},{"op":"add","path":"/metadata/labels","value":{"timezone":"verified"}}]`, ref.ResourceVersion, ref.UID))
	_, err = localPlans.RunMetadataMutation(ctx, f.actor, ref, patch, func(writeCtx context.Context) (model.ResourceRef, error) {
		var leaseSeconds int64
		if err := localDB.WithContext(writeCtx).Raw("SELECT TIMESTAMPDIFF(SECOND, UTC_TIMESTAMP(3), lease_until) FROM k8s_resource_operations WHERE target_key = ? AND status = ?", operationTargetKey(ref), model.ResourceOperationRunning).Scan(&leaseSeconds).Error; err != nil {
			return model.ResourceRef{}, err
		}
		if leaseSeconds <= 0 || leaseSeconds > 45 {
			return model.ResourceRef{}, fmt.Errorf("metadata lease was not a 45-second UTC lease: %d", leaseSeconds)
		}
		updated, err := f.k.CoreV1().PersistentVolumeClaims(f.namespace).Patch(writeCtx, ref.Name, types.JSONPatchType, patch, metav1.PatchOptions{})
		if err != nil {
			return model.ResourceRef{}, err
		}
		return StorageResourceRef(f.cluster, "PersistentVolumeClaim", updated), nil
	})
	if err != nil {
		t.Fatal("local-zone metadata mutation failed", err)
	}
	var metadata model.ResourceOperation
	if err = f.plans.db.First(&metadata, "target_key = ? AND kind = ?", operationTargetKey(ref), "storage.metadata.update").Error; err != nil || metadata.Status != model.ResourceOperationSucceeded || metadata.LeaseUntil != nil {
		t.Fatal("metadata completion retained a lease or lost its result", err)
	}
}

func TestStoragePlanKindNamespaceActorAndMetadataProtection(t *testing.T) {
	f := storagePlanIntegration(t)
	ctx := context.Background()
	actor := f.actor + 1
	principal := "storage-namespace-writer-" + uuid.NewString()
	_, e := f.k.RbacV1().Roles(f.namespace).Create(ctx, &rbacv1.Role{ObjectMeta: metav1.ObjectMeta{Name: "pvc-writer"}, Rules: []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"persistentvolumeclaims"}, Verbs: []string{"get", "list", "create", "patch"}}}}, metav1.CreateOptions{})
	if e != nil {
		t.Fatal(e)
	}
	binding := &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: "pvc-writer"}, RoleRef: rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "Role", Name: "pvc-writer"}, Subjects: []rbacv1.Subject{{Kind: "User", APIGroup: "rbac.authorization.k8s.io", Name: principal}}}
	if _, e = f.k.RbacV1().RoleBindings(f.namespace).Create(ctx, binding, metav1.CreateOptions{}); e != nil {
		t.Fatal(e)
	}
	original := f.plans.resolveConfig
	f.plans.resolveConfig = func(ctx context.Context, c, a uint) (*rest.Config, error) {
		cfg, e := original(ctx, c, a)
		if e != nil {
			return nil, e
		}
		if a == actor {
			cfg.Impersonate = rest.ImpersonationConfig{UserName: principal, Groups: []string{"system:authenticated"}}
		}
		return cfg, nil
	}
	f.ops.resolveConfig = f.plans.resolveConfig
	req := StoragePlanRequest{Action: "pvc.create", Namespace: f.namespace, Name: "ordinary", Capacity: "10Mi", StorageClassMode: "none"}
	plan, e := f.plans.Create(ctx, actor, f.cluster, req)
	if e != nil {
		t.Fatal("namespace actor blocked", e)
	}
	op, e := f.plans.Submit(ctx, actor, f.cluster, plan.ID, plan.Hash, uuid.NewString())
	if e != nil {
		t.Fatal(e)
	}
	done := storageExecuteForActor(t, f, op.ID, actor)
	if done.Status != model.ResourceOperationSucceeded {
		t.Fatal("namespace actor worker substituted/fell back", done.ErrorCode)
	}
	if _, e = f.plans.UpdatePolicy(ctx, actor, f.cluster, "pvc.create", false, 0); !errors.Is(e, ErrClusterAccessDenied) {
		t.Fatal("ordinary actor changed governance", e)
	}
	req.Name = "ordinary-revoked"
	plan, e = f.plans.Create(ctx, actor, f.cluster, req)
	if e != nil {
		t.Fatal(e)
	}
	op, e = f.plans.Submit(ctx, actor, f.cluster, plan.ID, plan.Hash, uuid.NewString())
	if e != nil {
		t.Fatal(e)
	}
	if e = f.k.RbacV1().RoleBindings(f.namespace).Delete(ctx, "pvc-writer", metav1.DeleteOptions{}); e != nil {
		t.Fatal(e)
	}
	claimed, e := f.ops.claim(ctx)
	if e != nil || claimed.ID != op.ID {
		t.Fatal(e)
	}
	f.ops.execute(ctx, claimed)
	if _, e = f.k.CoreV1().PersistentVolumeClaims(f.namespace).Get(ctx, "ordinary-revoked", metav1.GetOptions{}); !apierrors.IsNotFound(e) {
		t.Fatal("worker used admin credentials after namespace revocation", e)
	}
	binding.ResourceVersion = ""
	binding.UID = ""
	if _, e = f.k.RbacV1().RoleBindings(f.namespace).Create(ctx, binding, metav1.CreateOptions{}); e != nil {
		t.Fatal(e)
	}
	if done, e = f.ops.Get(ctx, actor, op.ID); e != nil || done.Status != model.ResourceOperationFailed {
		t.Fatal("restored history incorrectly re-executed", e)
	}
	noClass := ""
	bare, e := f.k.CoreV1().PersistentVolumeClaims(f.namespace).Create(ctx, &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "metadata"}, Spec: corev1.PersistentVolumeClaimSpec{StorageClassName: &noClass, AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}, Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1Mi")}}}}, metav1.CreateOptions{})
	if e != nil {
		t.Fatal(e)
	}
	ref := StorageResourceRef(f.cluster, "PersistentVolumeClaim", bare)
	patch := []byte(fmt.Sprintf(`[{"op":"test","path":"/metadata/resourceVersion","value":%q},{"op":"test","path":"/metadata/uid","value":%q},{"op":"add","path":"/metadata/annotations","value":{"team":"storage-ci"}}]`, ref.ResourceVersion, ref.UID))
	cfg, e := f.plans.config(ctx, actor, f.cluster)
	if e != nil {
		t.Fatal(e)
	}
	namespaceClient, e := kubernetes.NewForConfig(cfg)
	if e != nil {
		t.Fatal(e)
	}
	result, e := f.plans.RunMetadataMutation(ctx, actor, ref, patch, func(ctx context.Context) (model.ResourceRef, error) {
		updated, e := namespaceClient.CoreV1().PersistentVolumeClaims(f.namespace).Patch(ctx, ref.Name, types.JSONPatchType, patch, metav1.PatchOptions{})
		if e != nil {
			return model.ResourceRef{}, e
		}
		return StorageResourceRef(f.cluster, "PersistentVolumeClaim", updated), nil
	})
	if e != nil {
		t.Fatal("first ordinary annotation rejected", e)
	}
	if result.UID != ref.UID || result.ResourceVersion == ref.ResourceVersion {
		t.Fatal("metadata CAS result wrong")
	}
	if e = f.plans.CheckMetadataMutation(ctx, actor, result, patch); !errors.Is(e, ErrStoragePlanRejected) {
		t.Fatal("old metadata identity accepted", e)
	}
	var metadataLocks int64
	_ = f.plans.db.Model(&model.ResourceOperationLock{}).Where("target_key = ?", operationTargetKey(ref)).Count(&metadataLocks).Error
	if metadataLocks != 0 {
		t.Fatal("known metadata completion kept target lock")
	}
}
