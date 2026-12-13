package service

import (
	"context"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
	"time"
)

// Compatibility resolution only describes the current object. It never claims
// the identity or ownership of a historical name-only link.
func ReadStorageResourceIdentity(ctx context.Context, k kubernetes.Interface, cluster uint, kind, ns, name string) (model.ResourceRef, error) {
	_, namespaced, ok := StorageKindResource(kind)
	if !ok || cluster == 0 || len(validation.IsDNS1123Subdomain(name)) != 0 || name == "" || namespaced && (ns == "" || len(validation.IsDNS1123Label(ns)) != 0) || !namespaced && ns != "" {
		return model.ResourceRef{}, ErrResourceOperationInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	ref := storageAddress(cluster, kind, ns, name)
	var obj metav1.Object
	var err error
	switch kind {
	case "PersistentVolumeClaim":
		obj, err = k.CoreV1().PersistentVolumeClaims(ns).Get(ctx, name, metav1.GetOptions{})
	case "PersistentVolume":
		obj, err = k.CoreV1().PersistentVolumes().Get(ctx, name, metav1.GetOptions{})
	case "StorageClass":
		obj, err = k.StorageV1().StorageClasses().Get(ctx, name, metav1.GetOptions{})
	default:
		if storageSnapshotKind(kind) {
			obj, err = storageGetSnapshotObject(ctx, k, ref)
		} else {
			obj, err = storageGetCSIObject(ctx, k, ref)
		}
	}
	if err != nil {
		return model.ResourceRef{}, err
	}
	if obj.GetUID() == "" {
		return model.ResourceRef{}, ErrStorageResourceReplaced
	}
	return StorageResourceRef(cluster, kind, obj), nil
}
