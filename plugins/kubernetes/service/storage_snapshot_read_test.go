package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

func TestStorageSnapshotReadPreservesMissingForbiddenAndBindingUID(t *testing.T) {
	for _, status := range []int{403, 404} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" {
					t.Error("snapshot observation wrote", r.Method)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(status)
				_ = json.NewEncoder(w).Encode(map[string]interface{}{"apiVersion": "v1", "kind": "Status", "status": "Failure", "reason": map[int]string{403: "Forbidden", 404: "NotFound"}[status], "code": status})
			}))
			defer server.Close()
			k, _ := kubernetes.NewForConfig(StorageReadConfig(context.Background(), &rest.Config{Host: server.URL}))
			_, e := storageGetSnapshotObject(context.Background(), k, storageAddress(1, "VolumeSnapshot", "ns", "snapshot"))
			if status == 403 && !apierrors.IsForbidden(e) || status == 404 && !apierrors.IsNotFound(e) {
				t.Fatal("source outcome collapsed", e)
			}
		})
	}
	snapshot := &unstructured.Unstructured{Object: map[string]interface{}{"apiVersion": "snapshot.storage.k8s.io/v1", "kind": "VolumeSnapshot", "metadata": map[string]interface{}{"name": "snapshot", "namespace": "ns", "uid": "new-snapshot"}, "status": map[string]interface{}{"boundVolumeSnapshotContentName": "content"}}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"apiVersion": "snapshot.storage.k8s.io/v1", "kind": "VolumeSnapshotContent", "metadata": map[string]interface{}{"name": "content", "uid": "content-uid"}, "spec": map[string]interface{}{"volumeSnapshotRef": map[string]interface{}{"namespace": "ns", "name": "snapshot", "uid": "old-snapshot"}}})
	}))
	defer server.Close()
	k, _ := kubernetes.NewForConfig(StorageReadConfig(context.Background(), &rest.Config{Host: server.URL}))
	if _, e := storageBoundSnapshotContent(context.Background(), k, 1, snapshot); e != ErrStoragePlanRejected {
		t.Fatal("old content rebound to replacement snapshot", e)
	}
	safe, e := StorageSafeResourceYAML(map[string]interface{}{"status": map[string]interface{}{"snapshotHandle": "snapshot-private-handle"}, "spec": map[string]interface{}{"source": map[string]interface{}{"volumeHandle": "volume-private-handle"}}})
	if e != nil || strings.Contains(safe, "private-handle") {
		t.Fatal("backend handles escaped", safe, e)
	}
	for _, path := range []model.ResourceRef{{Kind: "VolumeSnapshot", Namespace: "ns/other", Name: "snapshot"}, {Kind: "VolumeSnapshotContent", Name: "../secret"}, {Kind: "Secret", Name: "secret"}} {
		if _, e = storageSnapshotPath(path.Kind, path.Namespace, path.Name); e == nil {
			t.Fatal("arbitrary storage path accepted")
		}
	}
}
