package service

import (
	"bytes"
	"encoding/base64"
	"errors"
	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"testing"
	"time"
)

func TestStoragePlanEncryptionIdentityAndKeyRotation(t *testing.T) {
	key := bytes.Repeat([]byte{9}, 32)
	t.Setenv("OPSHUB_STORAGE_PLAN_KEY", base64.StdEncoding.EncodeToString(key))
	_, id, e := storagePlanCurrentKey()
	if e != nil {
		t.Fatal(e)
	}
	p := &model.StoragePlan{ID: uuid.NewString(), ActorID: 1, ClusterID: 2, Action: "pvc.create", KeyID: id, PublicJSON: `{"summary":"redacted"}`, ExpiresAt: time.Now().UTC().Truncate(time.Millisecond)}
	m := storagePlanMaterial{Object: []byte(`{"metadata":{"annotations":{"x":"sentinel-sensitive"}}}`)}
	p.Hash = storagePlanHash(p, m)
	p.EncryptedMaterial, e = sealStoragePlan(p, m, key)
	if e != nil {
		t.Fatal(e)
	}
	if bytes.Contains(p.EncryptedMaterial, []byte("sentinel-sensitive")) {
		t.Fatal("plaintext material leaked")
	}
	if _, e = openStoragePlan(p); e != nil {
		t.Fatal(e)
	}
	changed := *p
	changed.ActorID++
	if _, e = openStoragePlan(&changed); !errors.Is(e, ErrStoragePlanRejected) {
		t.Fatal("actor substitution accepted")
	}
	changed = *p
	changed.PublicJSON = `{}`
	if _, e = openStoragePlan(&changed); !errors.Is(e, ErrStoragePlanRejected) {
		t.Fatal("preview substitution accepted")
	}
	t.Setenv("OPSHUB_STORAGE_PLAN_PREVIOUS_KEY", base64.StdEncoding.EncodeToString(key))
	t.Setenv("OPSHUB_STORAGE_PLAN_KEY", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{8}, 32)))
	if _, e = openStoragePlan(p); e != nil {
		t.Fatal("rotation lost active plan", e)
	}
}
func TestStorageExpansionCompletionRequiresReportedCapacityAndConditions(t *testing.T) {
	q := resource.MustParse("2Gi")
	p := &corev1.PersistentVolumeClaim{Spec: corev1.PersistentVolumeClaimSpec{Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: q}}}, Status: corev1.PersistentVolumeClaimStatus{Capacity: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1Gi")}}}
	if ok, _ := storageExpansionState(p, q); ok {
		t.Fatal("request submission reported success")
	}
	p.Status.Capacity[corev1.ResourceStorage] = q
	p.Status.Conditions = []corev1.PersistentVolumeClaimCondition{{Type: corev1.PersistentVolumeClaimFileSystemResizePending, Status: corev1.ConditionTrue}}
	if ok, stage := storageExpansionState(p, q); ok || stage != "waiting_node" {
		t.Fatal("node pending ignored")
	}
	p.Status.Conditions = nil
	p.Status.AllocatedResourceStatuses = map[corev1.ResourceName]corev1.ClaimResourceStatus{corev1.ResourceStorage: "NodeResizeInProgress"}
	if ok, _ := storageExpansionState(p, q); ok {
		t.Fatal("driver resize state ignored")
	}
	p.Status.AllocatedResourceStatuses = nil
	if ok, _ := storageExpansionState(p, q); !ok {
		t.Fatal("reported completion rejected")
	}
}
func TestStorageMetadataDomainBlocksSpecAndSnapshotCRBypass(t *testing.T) {
	for _, patch := range []string{`[{"op":"replace","path":"/spec/resources/requests/storage","value":"5Gi"}]`, `[{"op":"remove","path":"/metadata/finalizers"}]`, `[{"op":"replace","path":"/metadata/annotations/storageclass.kubernetes.io~1is-default-class","value":"true"}]`} {
		if ValidateStorageMetadataPatch([]byte(patch)) == nil {
			t.Fatal("unsafe patch permitted", patch)
		}
	}
	s := &CustomResourceService{editAllowlist: func() string { return "snapshot.storage.k8s.io/volumesnapshots" }}
	if s.editAllowed("snapshot.storage.k8s.io", "volumesnapshots") {
		t.Fatal("Snapshot bypassed domain through CR allowlist")
	}
}

func TestStorageClassActionHonorsTemplateAndApplyGates(t *testing.T) {
	for _, test := range []struct {
		name, apply, template string
		want                  bool
	}{
		{"default closed", "", "", false},
		{"apply enabled with default template", "true", "", true},
		{"template explicitly closed", "true", "false", false},
		{"both enabled", "true", "true", true},
		{"template alone cannot write", "false", "true", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("OPSHUB_KUBERNETES_STORAGECLASS_APPLY_ENABLED", test.apply)
			t.Setenv("OPSHUB_KUBERNETES_STORAGECLASS_TEMPLATE_ENABLED", test.template)
			if got := storageEnvEnabled("storageclass.create"); got != test.want {
				t.Fatalf("StorageClass action gate = %v, want %v", got, test.want)
			}
		})
	}
}
