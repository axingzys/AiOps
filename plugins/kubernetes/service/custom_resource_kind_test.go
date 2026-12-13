//go:build roadmap_kind

package service

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/yaml"
)

func TestCustomResourceKindLifecycleDiscoveryCASAndSensitiveAudit(t *testing.T) {
	path := os.Getenv("OPSHUB_ROADMAP_KUBECONFIG")
	if path == "" {
		t.Skip("isolated roadmap kind kubeconfig required")
	}
	raw, err := clientcmd.LoadFromFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if raw.CurrentContext != "kind-opshub-roadmap-ci" {
		t.Fatal("refusing non-roadmap Kubernetes context")
	}
	config, err := clientcmd.NewDefaultClientConfig(*raw, &clientcmd.ConfigOverrides{}).ClientConfig()
	if err != nil {
		t.Fatal(err)
	}
	config.QPS, config.Burst = 100, 150
	client, err := dynamic.NewForConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	namespaces := client.Resource(schema.GroupVersionResource{Version: "v1", Resource: "namespaces"})
	namespace, err := namespaces.Create(ctx, &unstructured.Unstructured{Object: map[string]interface{}{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]interface{}{"generateName": "roadmap-cr-"}}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	group := "roadmap-" + uuid.NewString()[:8] + ".example.test"
	crdName := "databases." + group
	definitions := client.Resource(schema.GroupVersionResource{Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"})
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), 15*time.Second)
		defer done()
		_ = definitions.Delete(cleanup, crdName, metav1.DeleteOptions{})
		_ = namespaces.Delete(cleanup, namespace.GetName(), metav1.DeleteOptions{})
	})
	validationSchema := map[string]interface{}{"openAPIV3Schema": map[string]interface{}{"type": "object", "properties": map[string]interface{}{"spec": map[string]interface{}{"type": "object", "required": []interface{}{"password", "replicas"}, "properties": map[string]interface{}{"password": map[string]interface{}{"type": "string", "minLength": int64(3)}, "replicas": map[string]interface{}{"type": "integer", "minimum": int64(1)}}}}}}
	versions := []interface{}{map[string]interface{}{"name": "v1", "served": true, "storage": true, "schema": validationSchema}, map[string]interface{}{"name": "v1beta1", "served": true, "storage": false, "schema": validationSchema}}
	_, err = definitions.Create(ctx, &unstructured.Unstructured{Object: map[string]interface{}{"apiVersion": "apiextensions.k8s.io/v1", "kind": "CustomResourceDefinition", "metadata": map[string]interface{}{"name": crdName}, "spec": map[string]interface{}{"group": group, "scope": "Namespaced", "names": map[string]interface{}{"plural": "databases", "singular": "database", "kind": "Database", "listKind": "DatabaseList"}, "versions": versions}}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	s := NewCustomResourceService(nil, nil)
	s.resolveConfig = func(context.Context, uint, uint) (*rest.Config, error) { return rest.CopyConfig(config), nil }
	s.editAllowlist = func() string { return group + "/databases" }
	var auditIDs []string
	var savedAudits []model.CustomResourceAudit
	if os.Getenv("OPSHUB_RESOURCE_OPERATION_MYSQL_DSN") != "" {
		db := resourceOperationMySQLDB(t)
		if err := MigrateCustomResourceAudit(db); err != nil {
			t.Fatal(err)
		}
		s.db = db
		s.createAudit = func(ctx context.Context, audit *model.CustomResourceAudit) error {
			auditIDs = append(auditIDs, audit.ID)
			return db.WithContext(ctx).Create(audit).Error
		}
		s.finishAudit = func(ctx context.Context, audit *model.CustomResourceAudit) error {
			return db.WithContext(ctx).Model(&model.CustomResourceAudit{}).Where("id = ?", audit.ID).Updates(map[string]interface{}{"status": audit.Status, "error_code": audit.ErrorCode, "resource_version_after": audit.ResourceVersionAfter}).Error
		}
		t.Cleanup(func() {
			if len(auditIDs) > 0 {
				_ = db.Where("id IN ?", auditIDs).Delete(&model.CustomResourceAudit{}).Error
			}
		})
	} else {
		s.createAudit = func(_ context.Context, audit *model.CustomResourceAudit) error {
			savedAudits = append(savedAudits, *audit)
			return nil
		}
		s.finishAudit = func(_ context.Context, audit *model.CustomResourceAudit) error {
			savedAudits = append(savedAudits, *audit)
			return nil
		}
	}
	countVersions := func() int {
		view, err := s.Types(ctx, 20, 77)
		if err != nil {
			return -1
		}
		count := 0
		for _, item := range view.Items {
			if item.APIGroup == group && item.Resource == "databases" {
				if item.Source != "crd" || !item.Namespaced {
					t.Fatal("CRD source/scope not discovered")
				}
				count++
			}
		}
		return count
	}
	if err := wait.PollUntilContextTimeout(ctx, 200*time.Millisecond, 20*time.Second, true, func(context.Context) (bool, error) { return countVersions() == 2, nil }); err != nil {
		t.Fatal("served CRD versions not discovered", err)
	}
	api := client.Resource(schema.GroupVersionResource{Group: group, Version: "v1", Resource: "databases"}).Namespace(namespace.GetName())
	live, err := api.Create(ctx, &unstructured.Unstructured{Object: map[string]interface{}{"apiVersion": group + "/v1", "kind": "Database", "metadata": map[string]interface{}{"name": "example", "namespace": namespace.GetName()}, "spec": map[string]interface{}{"password": "real-kind-private-canary", "replicas": int64(1)}}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	target := model.ResourceRef{ClusterID: 20, APIGroup: group, Version: "v1", Resource: "databases", Kind: "Database", Namespace: namespace.GetName(), Name: live.GetName(), UID: string(live.GetUID()), ResourceVersion: live.GetResourceVersion()}
	view, err := s.Get(ctx, 77, target)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(view)
	if strings.Contains(string(body), "real-kind-private-canary") {
		t.Fatal("default list/detail exposed CR body")
	}
	editor, err := s.Edit(ctx, 77, target)
	if err != nil {
		t.Fatal(err)
	}
	invalid := CustomResourceEditRequest{Target: target, YAML: strings.Replace(editor.YAML, "replicas: 1", "replicas: -1", 1)}
	if _, err := s.DryRun(ctx, 77, invalid); err == nil {
		t.Fatal("CRD schema admission dry-run accepted invalid replicas")
	}
	afterRejected, err := api.Get(ctx, target.Name, metav1.GetOptions{})
	if err != nil || afterRejected.GetResourceVersion() != target.ResourceVersion {
		t.Fatal("rejected dry-run changed resource", err)
	}
	desired := customResourceEditDocument(live)
	_ = unstructured.SetNestedField(desired, int64(2), "spec", "replicas")
	_ = unstructured.SetNestedField(desired, "edited-kind-private-canary", "spec", "password")
	encoded, _ := yaml.Marshal(desired)
	req := CustomResourceEditRequest{Target: target, YAML: string(encoded)}
	preview, err := s.DryRun(ctx, 77, req)
	if err != nil {
		t.Fatal(err)
	}
	req.Digest = preview.Digest
	previewBody, _ := json.Marshal(preview)
	if strings.Contains(string(previewBody), "private-canary") || strings.Contains(string(previewBody), "password") {
		t.Fatal("dry-run diff exposed secret content")
	}
	updated, err := s.Update(ctx, 77, req)
	if err != nil {
		t.Fatal(err)
	}
	if !updated.Submitted || updated.Ref.ResourceVersion == target.ResourceVersion || updated.ControllerStatus != "Unknown" {
		t.Fatal("submission or controller status incorrect")
	}
	if _, err := s.Update(ctx, 77, req); err == nil {
		t.Fatal("stale UID/resourceVersion submitted again")
	}
	if s.db != nil {
		savedAudits, err = s.History(ctx, 77, updated.Ref)
		if err != nil {
			t.Fatal(err)
		}
	}
	historyBody, _ := json.Marshal(savedAudits)
	if len(savedAudits) == 0 || strings.Contains(string(historyBody), "private-canary") || strings.Contains(string(historyBody), "password") {
		t.Fatal("sensitive body persisted in custom-resource history")
	}
	// Disable an actually served version, then uninstall the CRD entirely. Every
	// discovery request uses the current user's connection without stale caching.
	crd, err := definitions.Get(ctx, crdName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	currentVersions, _, _ := unstructured.NestedSlice(crd.Object, "spec", "versions")
	currentVersions[1].(map[string]interface{})["served"] = false
	_ = unstructured.SetNestedSlice(crd.Object, currentVersions, "spec", "versions")
	if _, err := definitions.Update(ctx, crd, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := wait.PollUntilContextTimeout(ctx, 200*time.Millisecond, 20*time.Second, true, func(context.Context) (bool, error) { return countVersions() == 1, nil }); err != nil {
		t.Fatal("disabled served version still present", err)
	}
	if err := definitions.Delete(ctx, crdName, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := wait.PollUntilContextTimeout(ctx, 200*time.Millisecond, 20*time.Second, true, func(context.Context) (bool, error) { return countVersions() == 0, nil }); err != nil {
		t.Fatal("uninstalled CRD remained discoverable", err)
	}
	if _, err := s.Get(ctx, 77, updated.Ref); err == nil {
		t.Fatal("uninstalled resource endpoint remained usable")
	}
}
