package service

import (
	"context"
	"errors"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
	"testing"
)

func TestStorageCSIAttachmentDiagnosticsAreReadOnlyAndUIDBound(t *testing.T) {
	name := "pv"
	pv := &corev1.PersistentVolume{ObjectMeta: metav1.ObjectMeta{Name: name, UID: "pv-uid"}, Spec: corev1.PersistentVolumeSpec{PersistentVolumeSource: corev1.PersistentVolumeSource{CSI: &corev1.CSIPersistentVolumeSource{Driver: "test.csi", VolumeHandle: "private-handle"}}}}
	a := &storagev1.VolumeAttachment{ObjectMeta: metav1.ObjectMeta{Name: "failed", UID: "a-uid"}, Spec: storagev1.VolumeAttachmentSpec{Attacher: "test.csi", NodeName: "node", Source: storagev1.VolumeAttachmentSource{PersistentVolumeName: &name}}, Status: storagev1.VolumeAttachmentStatus{AttachError: &storagev1.VolumeError{Message: "rpc failed token=sentinel"}}}
	k := fake.NewSimpleClientset(pv, a, &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "node", UID: "node-uid"}}, &storagev1.CSINode{ObjectMeta: metav1.ObjectMeta{Name: "node", UID: "csi-node-uid"}})
	d, e := ReadStorageResourceDetail(context.Background(), k, StorageResourceRef(1, "VolumeAttachment", a))
	if e != nil {
		t.Fatal(e)
	}
	codes := map[string]bool{}
	for _, f := range d.Findings {
		codes[f.Code] = true
		if f.Message == "rpc failed token=sentinel" {
			t.Fatal("unscrubbed driver error")
		}
	}
	if !codes["attach_error"] || !codes["node_driver_missing"] {
		t.Fatal("missing evidence diagnostics")
	}
	for _, a := range k.Actions() {
		if a.GetVerb() != "get" && a.GetVerb() != "list" {
			t.Fatal("CSI observation wrote", a.GetVerb())
		}
	}
	ref := d.Ref
	ref.UID = string(types.UID("replacement"))
	if _, e = ReadStorageResourceDetail(context.Background(), k, ref); e != ErrStorageResourceReplaced {
		t.Fatal("same-name attachment substitution")
	}
	gvr, ns, ok := StorageKindResource("CSIStorageCapacity")
	if !ok || !ns || gvr.Resource != "csistoragecapacities" {
		t.Fatal("capacity was flattened into cluster scope")
	}
}

func TestStorageCSIMissingAttachmentPermissionStaysUnknown(t *testing.T) {
	pv := &corev1.PersistentVolume{ObjectMeta: metav1.ObjectMeta{Name: "data", UID: "pv"}, Spec: corev1.PersistentVolumeSpec{PersistentVolumeSource: corev1.PersistentVolumeSource{CSI: &corev1.CSIPersistentVolumeSource{Driver: "example.csi"}}}}
	k := fake.NewSimpleClientset(pv)
	k.PrependReactor("list", "volumeattachments", func(ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Group: "storage.k8s.io", Resource: "volumeattachments"}, "", errors.New("denied"))
	})
	d, e := ReadStorageResourceDetail(context.Background(), k, StorageResourceRef(1, "PersistentVolume", pv))
	if e != nil {
		t.Fatal(e)
	}
	found := false
	for _, s := range d.Sources {
		if s.Source == "attachments" && s.State == "forbidden" {
			found = true
		}
	}
	if !found {
		t.Fatal("attachment permission gap disappeared")
	}
	for _, f := range d.Findings {
		if f.Code == "attachment_not_observed" {
			t.Fatal("forbidden source inferred absent attachment")
		}
	}
}
