// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package lifecycle

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime/schema"
	fakediscovery "k8s.io/client-go/discovery/fake"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"
)

func TestKubernetesPreflightMigrationRequiresExactHelmObjectOwnership(t *testing.T) {
	liveBody := `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"loki","namespace":"logging","resourceVersion":"7","annotations":{"meta.helm.sh/release-name":"loki","meta.helm.sh/release-namespace":"logging"},"labels":{"app.kubernetes.io/managed-by":"Helm"}}}`
	clusterBody := `{"apiVersion":"rbac.authorization.k8s.io/v1","kind":"ClusterRole","metadata":{"name":"loki-reader","resourceVersion":"9","annotations":{"meta.helm.sh/release-name":"loki","meta.helm.sh/release-namespace":"logging"},"labels":{"app.kubernetes.io/managed-by":"Helm"}},"rules":[]}`
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		response.Header().Set("Content-Type", "application/json")
		switch request.URL.Path {
		case "/api/v1/namespaces/logging/configmaps/loki":
			_, _ = io.WriteString(response, liveBody)
		case "/apis/rbac.authorization.k8s.io/v1/clusterroles/loki-reader":
			_, _ = io.WriteString(response, clusterBody)
		default:
			http.NotFound(response, request)
		}
	}))
	defer server.Close()
	client, err := dynamic.NewForConfig(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	mapper := meta.NewDefaultRESTMapper([]schema.GroupVersion{
		{Version: "v1"},
		{Group: "rbac.authorization.k8s.io", Version: "v1"},
	})
	mapper.Add(schema.GroupVersionKind{Version: "v1", Kind: "ConfigMap"}, meta.RESTScopeNamespace)
	mapper.Add(schema.GroupVersionKind{Group: "rbac.authorization.k8s.io", Version: "v1", Kind: "ClusterRole"}, meta.RESTScopeRoot)
	runtime, err := newKubernetesPreflightRuntime(client, mapper, &fakediscovery.FakeDiscovery{Fake: &k8stesting.Fake{}})
	if err != nil {
		t.Fatal(err)
	}
	object := RenderedObject{APIVersion: "v1", Kind: "ConfigMap", Name: "loki", Object: map[string]interface{}{
		"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]interface{}{
			"name": "loki", "annotations": map[string]interface{}{
				AnnotationInstallationUID: "01ARZ3NDEKTSV4RRFFQ69G5FAW", AnnotationOwnershipEpoch: "8",
			},
		},
	}}
	ctx := context.WithValue(context.Background(), preflightNamespaceContextKey{}, "logging")
	ctx = withPreflightOperationContext(ctx, capability.ActionInstallationMigrate, "loki")
	check, err := runtime.Check(ctx, object)
	if err != nil || !check.Allowed {
		t.Fatalf("mapped Helm resource rejected: check=%+v error=%v", check, err)
	}
	wrong := withPreflightOperationContext(ctx, capability.ActionInstallationMigrate, "fake-release")
	check, err = runtime.Check(wrong, object)
	if err != nil || check.Allowed || check.Reason != "LEGACY_HELM_RESOURCE_BASELINE_MISMATCH" {
		t.Fatalf("wrong Helm release accepted: check=%+v error=%v", check, err)
	}

	clusterObject := RenderedObject{
		APIVersion: "rbac.authorization.k8s.io/v1", Kind: "ClusterRole", Name: "loki-reader",
		Object: map[string]interface{}{
			"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRole",
			"metadata": map[string]interface{}{
				"name": "loki-reader", "annotations": map[string]interface{}{
					AnnotationInstallationUID: "01ARZ3NDEKTSV4RRFFQ69G5FAW", AnnotationOwnershipEpoch: "8",
				},
			},
			"rules": []interface{}{},
		},
	}
	check, err = runtime.Check(ctx, clusterObject)
	if err != nil || !check.Allowed {
		t.Fatalf("cluster-scoped legacy Helm resource rejected: check=%+v error=%v", check, err)
	}
	clusterBody = `{"apiVersion":"rbac.authorization.k8s.io/v1","kind":"ClusterRole","metadata":{"name":"loki-reader","namespace":"logging","resourceVersion":"10","annotations":{"meta.helm.sh/release-name":"loki","meta.helm.sh/release-namespace":"logging"},"labels":{"app.kubernetes.io/managed-by":"Helm"}},"rules":[]}`
	check, err = runtime.Check(ctx, clusterObject)
	if err != nil || check.Allowed || check.Reason != "LEGACY_HELM_RESOURCE_BASELINE_MISMATCH" {
		t.Fatalf("cluster-scoped object with namespace accepted: check=%+v error=%v", check, err)
	}

	// Absence is valid only inside Helm's immutable stored manifest. A live
	// object without the exact transport-injected Helm markers is never
	// eligible for ownership migration.
	for name, body := range map[string]string{
		"missing Helm markers":         `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"loki","namespace":"logging","resourceVersion":"8"}}`,
		"missing namespaced namespace": `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"loki","resourceVersion":"8","annotations":{"meta.helm.sh/release-name":"loki","meta.helm.sh/release-namespace":"logging"},"labels":{"app.kubernetes.io/managed-by":"Helm"}}}`,
		"foreign release marker":       `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"loki","namespace":"logging","resourceVersion":"8","annotations":{"meta.helm.sh/release-name":"other","meta.helm.sh/release-namespace":"logging"},"labels":{"app.kubernetes.io/managed-by":"Helm"}}}`,
		"foreign namespace marker":     `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"loki","namespace":"logging","resourceVersion":"8","annotations":{"meta.helm.sh/release-name":"loki","meta.helm.sh/release-namespace":"other"},"labels":{"app.kubernetes.io/managed-by":"Helm"}}}`,
		"foreign manager marker":       `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"loki","namespace":"logging","resourceVersion":"8","annotations":{"meta.helm.sh/release-name":"loki","meta.helm.sh/release-namespace":"logging"},"labels":{"app.kubernetes.io/managed-by":"other"}}}`,
		"installation UID marker":      `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"loki","namespace":"logging","resourceVersion":"8","annotations":{"meta.helm.sh/release-name":"loki","meta.helm.sh/release-namespace":"logging","opshub.io/installation-uid":"foreign"},"labels":{"app.kubernetes.io/managed-by":"Helm"}}}`,
		"ownership epoch marker":       `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"loki","namespace":"logging","resourceVersion":"8","annotations":{"meta.helm.sh/release-name":"loki","meta.helm.sh/release-namespace":"logging","opshub.io/ownership-epoch":"7"},"labels":{"app.kubernetes.io/managed-by":"Helm"}}}`,
		"both OpsHub markers":          `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"loki","namespace":"logging","resourceVersion":"8","annotations":{"meta.helm.sh/release-name":"loki","meta.helm.sh/release-namespace":"logging","opshub.io/installation-uid":"foreign","opshub.io/ownership-epoch":"7"},"labels":{"app.kubernetes.io/managed-by":"Helm"}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			liveBody = body
			check, checkErr := runtime.Check(ctx, object)
			if checkErr != nil || check.Allowed || check.Reason != "LEGACY_HELM_RESOURCE_BASELINE_MISMATCH" {
				t.Fatalf("unsafe live ownership accepted: check=%+v error=%v", check, checkErr)
			}
		})
	}
}
