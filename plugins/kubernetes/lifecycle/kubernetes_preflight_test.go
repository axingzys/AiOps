// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package lifecycle

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime/schema"
	fakediscovery "k8s.io/client-go/discovery/fake"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"
)

func TestKubernetesPreflightRuntimeUsesScopedReadsAndStrictServerDryRun(t *testing.T) {
	var mu sync.Mutex
	patches := 0
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/api/v1/namespaces/logging/configmaps/sample" {
			t.Errorf("unexpected Kubernetes request path %q", request.URL.Path)
			http.NotFound(response, request)
			return
		}
		response.Header().Set("Content-Type", "application/json")
		switch request.Method {
		case http.MethodGet:
			_, _ = io.WriteString(response, `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"sample","namespace":"logging","resourceVersion":"17","annotations":{"opshub.io/installation-uid":"01ARZ3NDEKTSV4RRFFQ69G5FAW","opshub.io/ownership-epoch":"1"}},"data":{"mode":"safe"}}`)
		case http.MethodPatch:
			mu.Lock()
			patches++
			mu.Unlock()
			if request.URL.Query().Get("dryRun") != "All" ||
				request.URL.Query().Get("fieldManager") != kubernetesPreflightFieldManager ||
				request.URL.Query().Get("fieldValidation") != "Strict" ||
				request.URL.Query().Get("force") != "true" {
				t.Errorf("unsafe patch options: %s", request.URL.RawQuery)
			}
			if !strings.Contains(request.Header.Get("Content-Type"), "apply-patch") {
				t.Errorf("patch content type = %q", request.Header.Get("Content-Type"))
			}
			body, _ := io.ReadAll(request.Body)
			_, _ = response.Write(body)
		default:
			t.Errorf("unexpected Kubernetes method %s", request.Method)
			response.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer server.Close()

	client, err := dynamic.NewForConfig(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	mapper := meta.NewDefaultRESTMapper([]schema.GroupVersion{{Version: "v1"}})
	mapper.Add(schema.GroupVersionKind{Version: "v1", Kind: "ConfigMap"}, meta.RESTScopeNamespace)
	runtime, err := newKubernetesPreflightRuntime(
		client, mapper, &fakediscovery.FakeDiscovery{Fake: &k8stesting.Fake{}},
	)
	if err != nil {
		t.Fatal(err)
	}
	object := RenderedObject{
		APIVersion: "v1", Kind: "ConfigMap", Name: "sample",
		Object: map[string]interface{}{
			"apiVersion": "v1", "kind": "ConfigMap",
			"metadata": map[string]interface{}{
				"name": "sample",
				"annotations": map[string]interface{}{
					AnnotationInstallationUID: "01ARZ3NDEKTSV4RRFFQ69G5FAW",
					AnnotationOwnershipEpoch:  "1",
				},
			},
			"data": map[string]interface{}{"mode": "safe"},
		},
	}

	observation, err := runtime.ObserveInNamespace(context.Background(), "logging", object)
	if err != nil {
		t.Fatal(err)
	}
	if !observation.Exists || !observation.Owned || !observation.DesiredSubset {
		t.Fatalf("unexpected live observation: %+v", observation)
	}
	first, err := runtime.HashInNamespace(context.Background(), "logging", []RenderedObject{object})
	if err != nil {
		t.Fatal(err)
	}
	second, err := runtime.HashInNamespace(context.Background(), "logging", []RenderedObject{object})
	if err != nil || first != second || len(first) != 64 {
		t.Fatalf("non-deterministic baseline first=%q second=%q error=%v", first, second, err)
	}
	scoped := context.WithValue(context.Background(), preflightNamespaceContextKey{}, "logging")
	if err := runtime.DryRun(scoped, "regular", object); err != nil {
		t.Fatalf("DryRun: %v", err)
	}
	mu.Lock()
	patchCount := patches
	mu.Unlock()
	if patchCount != 1 {
		t.Fatalf("server dry-run patch count = %d", patchCount)
	}

	escape := object
	escape.Namespace = "other"
	if _, err := runtime.ObserveInNamespace(context.Background(), "logging", escape); !errors.Is(err, ErrKubernetesPreflightUnavailable) {
		t.Fatalf("namespace escape error = %v", err)
	}
	secret := object
	secret.Kind = "Secret"
	if err := runtime.DryRun(scoped, "regular", secret); !errors.Is(err, ErrSecretMaterializationDeferred) {
		t.Fatalf("Secret dry-run error = %v", err)
	}
	crd := object
	crd.Kind, crd.CRD = "CustomResourceDefinition", true
	if err := runtime.DryRun(scoped, "crd", crd); !errors.Is(err, ErrCRDPreflightDeferred) {
		t.Fatalf("CRD dry-run error = %v", err)
	}
}
