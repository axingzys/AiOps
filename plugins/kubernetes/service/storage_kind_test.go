//go:build storage_kind

package service

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	eventsv1 "k8s.io/api/events/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

func storageKindClient(t *testing.T) (*rest.Config, *kubernetes.Clientset) {
	t.Helper()
	path := os.Getenv("OPSHUB_STORAGE_KUBECONFIG")
	if path == "" {
		t.Skip("isolated storage kubeconfig required")
	}
	raw, e := clientcmd.LoadFromFile(path)
	if e != nil {
		t.Fatal(e)
	}
	if raw.CurrentContext != "kind-opshub-storage-ci" {
		t.Fatal("refusing non-storage test cluster")
	}
	cfg, e := clientcmd.NewDefaultClientConfig(*raw, &clientcmd.ConfigOverrides{}).ClientConfig()
	if e != nil {
		t.Fatal(e)
	}
	cfg.QPS = 50
	cfg.Burst = 100
	k, e := kubernetes.NewForConfig(cfg)
	if e != nil {
		t.Fatal(e)
	}
	return cfg, k
}
func TestStorageKindIdentityEventsAndNamespaceRBAC(t *testing.T) {
	cfg, k := storageKindClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	ns, e := k.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "storage-identity-"}}, metav1.CreateOptions{})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = k.CoreV1().Namespaces().Delete(context.Background(), ns.Name, metav1.DeleteOptions{}) })
	noClass := ""
	pvc, e := k.CoreV1().PersistentVolumeClaims(ns.Name).Create(ctx, &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "data"}, Spec: corev1.PersistentVolumeClaimSpec{StorageClassName: &noClass, AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}, Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1Gi")}}}}, metav1.CreateOptions{})
	if e != nil {
		t.Fatal(e)
	}
	old := pvc.DeepCopy()
	pvc.Labels = map[string]string{"revision": "new"}
	live, e := k.CoreV1().PersistentVolumeClaims(ns.Name).Update(ctx, pvc, metav1.UpdateOptions{})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = k.CoreV1().PersistentVolumeClaims(ns.Name).Update(ctx, old, metav1.UpdateOptions{}); !apierrors.IsConflict(e) {
		t.Fatalf("stale RV accepted: %v", e)
	}
	rv := old.ResourceVersion
	if e = k.CoreV1().PersistentVolumeClaims(ns.Name).Delete(ctx, pvc.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &old.UID, ResourceVersion: &rv}}); !apierrors.IsConflict(e) {
		t.Fatalf("stale delete accepted: %v", e)
	}
	wrongUID := types.UID("old-lifetime")
	if e = k.CoreV1().PersistentVolumeClaims(ns.Name).Delete(ctx, pvc.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &wrongUID}}); !apierrors.IsConflict(e) {
		t.Fatalf("wrong UID delete accepted: %v", e)
	}
	patch := fmt.Sprintf(`[{"op":"test","path":"/metadata/uid","value":"old-lifetime"},{"op":"test","path":"/metadata/resourceVersion","value":%q},{"op":"add","path":"/metadata/labels/unsafe","value":"true"}]`, live.ResourceVersion)
	if _, e = k.CoreV1().PersistentVolumeClaims(ns.Name).Patch(ctx, pvc.Name, types.JSONPatchType, []byte(patch), metav1.PatchOptions{}); e == nil {
		t.Fatal("UID patch test bypassed")
	}
	for i, uid := range []types.UID{live.UID, wrongUID} {
		_, e = k.EventsV1().Events(ns.Name).Create(ctx, &eventsv1.Event{ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("sample-%d", i)}, EventTime: metav1.NewMicroTime(time.Now()), Action: "Observe", Reason: "TestEvidence", ReportingController: "storage.test", ReportingInstance: "test", Type: "Warning", Note: "password=do-not-expose", Regarding: corev1.ObjectReference{Kind: "PersistentVolumeClaim", Namespace: ns.Name, Name: pvc.Name, UID: uid}}, metav1.CreateOptions{})
		if e != nil {
			t.Fatal(e)
		}
	}
	ref := StorageResourceRef(1, "PersistentVolumeClaim", live)
	events, e := ReadStorageResourceEvents(ctx, k, ref)
	if e != nil {
		t.Fatal(e)
	}
	found := false
	for _, event := range events {
		if event.InvolvedUID != ref.UID {
			t.Fatal("old lifetime event escaped")
		}
		if event.Reason == "TestEvidence" {
			found = true
			if event.Message == "password=do-not-expose" {
				t.Fatal("credential escaped")
			}
		}
	}
	if !found {
		t.Fatal("test evidence missing")
	}

	_, e = k.RbacV1().Roles(ns.Name).Create(ctx, &rbacv1.Role{ObjectMeta: metav1.ObjectMeta{Name: "pvc-reader"}, Rules: []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"persistentvolumeclaims"}, Verbs: []string{"get", "list"}}}}, metav1.CreateOptions{})
	if e != nil {
		t.Fatal(e)
	}
	_, e = k.RbacV1().RoleBindings(ns.Name).Create(ctx, &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: "pvc-reader"}, RoleRef: rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "Role", Name: "pvc-reader"}, Subjects: []rbacv1.Subject{{Kind: "User", Name: "storage-test-reader"}}}, metav1.CreateOptions{})
	if e != nil {
		t.Fatal(e)
	}
	readerCfg := rest.CopyConfig(cfg)
	readerCfg.Impersonate = rest.ImpersonationConfig{UserName: "storage-test-reader"}
	reader, e := kubernetes.NewForConfig(StorageReadConfig(ctx, readerCfg))
	if e != nil {
		t.Fatal(e)
	}
	detail, e := ReadStorageResourceDetail(ctx, reader, ref)
	if e != nil {
		t.Fatal(e)
	}
	if detail.Ref.UID != ref.UID || len(detail.DataGaps) == 0 {
		t.Fatal("optional RBAC failure did not degrade locally")
	}
	if _, e = reader.CoreV1().PersistentVolumes().List(ctx, metav1.ListOptions{}); !apierrors.IsForbidden(e) {
		t.Fatalf("PV permission escaped: %v", e)
	}
	if _, e = reader.CoreV1().Pods(ns.Name).Create(ctx, &corev1.Pod{}, metav1.CreateOptions{}); e == nil {
		t.Fatal("read transport allowed mutation")
	}
	if _, e = ReadStorageResourceEvents(ctx, reader, ref); !apierrors.IsForbidden(e) {
		t.Fatalf("events permission escaped: %v", e)
	}
}

func TestStorageCSIKindDriverInventoryAndUIDDetails(t *testing.T) {
	cfg, k := storageKindClient(t)
	ctx := context.Background()
	read, err := kubernetes.NewForConfig(StorageReadConfig(ctx, cfg))
	if err != nil {
		t.Fatal(err)
	}
	inventory, err := ReadStorageCSIInventory(ctx, read, 1, "CSIDriver", "", 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, row := range inventory.Items {
		if row.Ref.Name == "hostpath.csi.k8s.io" {
			found = true
			detail, e := ReadStorageResourceDetail(ctx, read, row.Ref)
			if e != nil {
				t.Fatal(e)
			}
			if detail.Ref.UID == "" {
				t.Fatal("driver UID lost")
			}
		}
	}
	if !found {
		t.Fatal("isolated CSI driver missing")
	}
	nodes, err := ReadStorageCSIInventory(ctx, read, 1, "CSINode", "", 1, 20)
	if err != nil || len(nodes.Items) == 0 {
		t.Fatal("node registration absent", err)
	}
	for _, row := range nodes.Items {
		detail, e := ReadStorageResourceDetail(ctx, read, row.Ref)
		if e != nil {
			t.Fatal(e)
		}
		if len(detail.Relations) == 0 {
			t.Fatal("no visible Node identity")
		}
	}
	_ = k
}
