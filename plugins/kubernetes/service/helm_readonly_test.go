package service

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage/driver"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func helmReadonlyFixture(namespace, name string, revision int) *release.Release {
	return &release.Release{
		Name: name, Namespace: namespace, Version: revision,
		Info:     &release.Info{Status: release.StatusDeployed, Notes: "NOTES_CREDENTIAL", Description: "DESCRIPTION_CREDENTIAL"},
		Chart:    &chart.Chart{Metadata: &chart.Metadata{Name: "sample-chart", Version: "1.0.0", AppVersion: "1.2"}, Values: map[string]interface{}{"DEFAULT_KEY_CREDENTIAL": "DEFAULT_VALUE_CREDENTIAL"}, Templates: []*chart.File{{Name: "templates/secret.yaml", Data: []byte("TEMPLATE_CREDENTIAL")}}},
		Config:   map[string]interface{}{"ARBITRARY_KEY_CREDENTIAL": "ARBITRARY_VALUE_CREDENTIAL", "nested": []interface{}{map[string]interface{}{"ordinary": "NESTED_CREDENTIAL"}}},
		Labels:   map[string]string{"extra": "LABEL_CREDENTIAL"},
		Manifest: "apiVersion: v1\nkind: Secret\nmetadata:\n  name: hidden-resource-name\n  namespace: hidden-resource-namespace\n  annotations:\n    ordinary: ANNOTATION_CREDENTIAL\nstringData:\n  ordinary: MANIFEST_CREDENTIAL\n---\napiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: app\nspec:\n  arbitrary: SPEC_CREDENTIAL\n",
		Hooks:    []*release.Hook{{Name: "hook", Manifest: "HOOK_CREDENTIAL"}},
	}
}

func helmReadonlyStore(t *testing.T, client *fake.Clientset, storage string, release *release.Release) {
	t.Helper()
	key := fmt.Sprintf("sh.helm.release.v1.%s.v%d", release.Name, release.Version)
	var err error
	if storage == "configmaps" {
		err = driver.NewConfigMaps(client.CoreV1().ConfigMaps(release.Namespace)).Create(key, release)
	} else {
		err = driver.NewSecrets(client.CoreV1().Secrets(release.Namespace)).Create(key, release)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestHelmReadonlyOfficialStorageListLatestAndHistory(t *testing.T) {
	for _, storage := range []string{"secrets", "configmaps"} {
		t.Run(storage, func(t *testing.T) {
			client := fake.NewSimpleClientset()
			helmReadonlyStore(t, client, storage, helmReadonlyFixture("apps", "demo", 1))
			helmReadonlyStore(t, client, storage, helmReadonlyFixture("apps", "demo", 2))
			helmReadonlyStore(t, client, storage, helmReadonlyFixture("other", "demo", 9))
			client.ClearActions()
			svc := NewHelmReadonlyService()
			list, err := svc.List(context.Background(), client, HelmReadonlyQuery{Namespace: "apps", Storage: storage})
			if err != nil || list.Total != 1 || list.Items[0].Revision != 2 || list.Items[0].Namespace != "apps" {
				t.Fatalf("list=%#v err=%v", list, err)
			}
			history, err := svc.History(context.Background(), client, HelmReadonlyQuery{Namespace: "apps", Name: "demo", Storage: storage})
			if err != nil || history.Total != 2 || history.Items[0].Revision != 2 || history.Items[1].Revision != 1 {
				t.Fatalf("history=%#v err=%v", history, err)
			}
			for _, action := range client.Actions() {
				if action.GetVerb() != "list" || action.GetNamespace() != "apps" {
					t.Fatalf("unexpected request: %#v", action)
				}
			}
		})
	}
}

func TestHelmReadonlyAllResponseSurfacesWithholdArbitrarySensitiveContent(t *testing.T) {
	client := fake.NewSimpleClientset()
	helmReadonlyStore(t, client, "secrets", helmReadonlyFixture("apps", "demo", 1))
	svc := NewHelmReadonlyService()
	query := HelmReadonlyQuery{Namespace: "apps", Name: "demo"}
	detail, err := svc.Detail(context.Background(), client, query)
	if err != nil {
		t.Fatal(err)
	}
	if !detail.Values.Redacted || !detail.Notes.Redacted || !detail.Manifest.Redacted || !detail.Values.Present || !detail.Notes.Present || detail.Manifest.ResourceCount != 2 || detail.HookCount != 1 {
		t.Fatalf("detail=%#v", detail)
	}
	list, err := svc.List(context.Background(), client, HelmReadonlyQuery{Namespace: "apps"})
	if err != nil {
		t.Fatal(err)
	}
	history, err := svc.History(context.Background(), client, query)
	if err != nil {
		t.Fatal(err)
	}
	for name, surface := range map[string]interface{}{"detail": detail, "list": list, "history": history} {
		payload, err := json.Marshal(surface)
		if err != nil {
			t.Fatal(err)
		}
		for _, forbidden := range []string{"CREDENTIAL", "hidden-resource-name", "hidden-resource-namespace", "stringData", "templates/secret.yaml"} {
			if strings.Contains(string(payload), forbidden) {
				t.Fatalf("%s leaked %q: %s", name, forbidden, payload)
			}
		}
	}
}

func TestHelmReadonlyCorruptLatestDoesNotPresentOldRevisionAsCurrent(t *testing.T) {
	client := fake.NewSimpleClientset()
	helmReadonlyStore(t, client, "secrets", helmReadonlyFixture("apps", "demo", 1))
	helmReadonlyStore(t, client, "secrets", helmReadonlyFixture("apps", "demo", 2))
	key := "sh.helm.release.v1.demo.v2"
	secret, err := client.CoreV1().Secrets("apps").Get(context.Background(), key, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	secret.Data["release"] = []byte("malformed CREDENTIAL")
	if err := client.Tracker().Update(schema.GroupVersionResource{Version: "v1", Resource: "secrets"}, secret, "apps"); err != nil {
		t.Fatal(err)
	}
	svc := NewHelmReadonlyService()
	list, err := svc.List(context.Background(), client, HelmReadonlyQuery{Namespace: "apps"})
	if err != nil || list.Total != 0 || len(list.Warnings) == 0 {
		t.Fatalf("list=%#v err=%v", list, err)
	}
	_, err = svc.Detail(context.Background(), client, HelmReadonlyQuery{Namespace: "apps", Name: "demo"})
	if !errors.Is(err, ErrHelmRecordInvalid) {
		t.Fatalf("detail error=%v", err)
	}
}

func TestHelmReadonlyRejectsStorageIdentityMismatch(t *testing.T) {
	client := fake.NewSimpleClientset()
	helmReadonlyStore(t, client, "secrets", helmReadonlyFixture("apps", "demo", 1))
	secret, _ := client.CoreV1().Secrets("apps").Get(context.Background(), "sh.helm.release.v1.demo.v1", metav1.GetOptions{})
	secret.Namespace = "other"
	if _, err := decodeHelmReadonlyRecord(helmStorageRecord{meta: secret.ObjectMeta, encoded: secret.Data["release"]}); !errors.Is(err, ErrHelmRecordInvalid) {
		t.Fatalf("accepted spoofed namespace: %v", err)
	}
}

func TestHelmReadonlyDeniedNamespaceNeverFallsBack(t *testing.T) {
	client := fake.NewSimpleClientset()
	client.PrependReactor("list", "secrets", func(action k8stesting.Action) (bool, runtime.Object, error) {
		if action.GetNamespace() != "restricted" {
			t.Fatalf("changed namespace: %#v", action)
		}
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "secrets"}, "", errors.New("denied"))
	})
	_, err := NewHelmReadonlyService().List(context.Background(), client, HelmReadonlyQuery{Namespace: "restricted"})
	if !apierrors.IsForbidden(err) || len(client.Actions()) != 1 {
		t.Fatalf("err=%v actions=%#v", err, client.Actions())
	}
}

func TestHelmReadonlyRejectsDecompressionBombAndRawJSONLeak(t *testing.T) {
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	_, _ = writer.Write(bytes.Repeat([]byte("x"), helmReadonlyMaxDecoded+1))
	_ = writer.Close()
	_, err := decodeHelmReadonlyRecord(helmStorageRecord{encoded: []byte(base64.StdEncoding.EncodeToString(compressed.Bytes()))})
	if !errors.Is(err, ErrHelmRecordInvalid) {
		t.Fatalf("decompression bomb error=%v", err)
	}
	_, err = decodeHelmReadonlyRecord(helmStorageRecord{encoded: []byte(base64.StdEncoding.EncodeToString([]byte(`{"name":"CREDENTIAL",invalid`)))})
	if !errors.Is(err, ErrHelmRecordInvalid) || strings.Contains(err.Error(), "CREDENTIAL") {
		t.Fatalf("raw error leak=%v", err)
	}
}

func TestHelmReadonlyRejectsMalformedQueryAndMissingRevision(t *testing.T) {
	for _, query := range []HelmReadonlyQuery{{Namespace: "../other"}, {Name: "demo,owner=other"}, {Storage: "sql"}, {Revision: -1}} {
		if err := query.Validate(); err == nil {
			t.Fatalf("accepted %#v", query)
		}
	}
	client := fake.NewSimpleClientset()
	helmReadonlyStore(t, client, "secrets", helmReadonlyFixture("apps", "demo", 1))
	_, err := NewHelmReadonlyService().Detail(context.Background(), client, HelmReadonlyQuery{Namespace: "apps", Name: "demo", Revision: 2})
	if !errors.Is(err, ErrHelmReleaseNotFound) {
		t.Fatalf("revision error=%v", err)
	}
}

func TestHelmReadonlyRecordLimitFailsExplicitly(t *testing.T) {
	client := fake.NewSimpleClientset()
	client.PrependReactor("list", "secrets", func(k8stesting.Action) (bool, runtime.Object, error) {
		items := make([]corev1.Secret, helmReadonlyMaxRecords+1)
		for i := range items {
			items[i].Labels = map[string]string{"owner": "helm"}
		}
		return true, &corev1.SecretList{Items: items}, nil
	})
	_, err := NewHelmReadonlyService().List(context.Background(), client, HelmReadonlyQuery{})
	if !errors.Is(err, ErrHelmReadLimit) {
		t.Fatalf("limit error=%v", err)
	}
}

func TestHelmReadonlyManifestKindsDoNotLeakResourceMetadata(t *testing.T) {
	resources, count, err := helmManifestKinds("apiVersion: v1\nkind: Secret\nmetadata:\n  name: private\n---\napiVersion: v1\nkind: Secret\nmetadata:\n  name: another-private\n")
	if err != nil || count != 2 || len(resources) != 1 || resources[0].Count != 2 {
		t.Fatalf("kinds=%#v count=%d error=%v", resources, count, err)
	}
	if _, _, err := helmManifestKinds("apiVersion: 'token: CREDENTIAL'\nkind: 'CREDENTIAL bad kind'\n"); err == nil {
		t.Fatal("accepted non-identity text as resource kind")
	}
}
