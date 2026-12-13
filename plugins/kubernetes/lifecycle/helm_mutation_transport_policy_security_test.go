// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package lifecycle

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	helmkube "helm.sh/helm/v3/pkg/kube"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/cli-runtime/pkg/resource"
	"k8s.io/client-go/kubernetes"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	restfake "k8s.io/client-go/rest/fake"
)

func TestHelmMutationTransportRejectsCrossScopeVerbPhaseAndBodyPoisoning(t *testing.T) {
	validUpdate := `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"app","namespace":"logging"},"data":{"mode":"safe"}}`
	tests := []struct {
		name        string
		method      string
		path        string
		contentType string
		body        string
		bindContext func(context.Context) context.Context
	}{
		{name: "wrong API version", method: http.MethodPut, path: "/api/v2/namespaces/logging/configmaps/app?fieldManager=opshub-helm", contentType: "application/json", body: validUpdate},
		{name: "wrong group and resource", method: http.MethodPut, path: "/apis/apps/v1/namespaces/logging/deployments/app?fieldManager=opshub-helm", contentType: "application/json", body: validUpdate},
		{name: "wrong namespace", method: http.MethodPut, path: "/api/v1/namespaces/other/configmaps/app?fieldManager=opshub-helm", contentType: "application/json", body: validUpdate},
		{name: "wrong path name", method: http.MethodPut, path: "/api/v1/namespaces/logging/configmaps/other?fieldManager=opshub-helm", contentType: "application/json", body: validUpdate},
		{name: "body name differs from path", method: http.MethodPut, path: "/api/v1/namespaces/logging/configmaps/app?fieldManager=opshub-helm", contentType: "application/json", body: `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"other","namespace":"logging"}}`},
		{name: "body namespace differs from path", method: http.MethodPut, path: "/api/v1/namespaces/logging/configmaps/app?fieldManager=opshub-helm", contentType: "application/json", body: `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"app","namespace":"other"}}`},
		{name: "body apiVersion differs from route", method: http.MethodPut, path: "/api/v1/namespaces/logging/configmaps/app?fieldManager=opshub-helm", contentType: "application/json", body: `{"apiVersion":"apps/v1","kind":"ConfigMap","metadata":{"name":"app","namespace":"logging"}}`},
		{name: "body kind differs from signed target", method: http.MethodPut, path: "/api/v1/namespaces/logging/configmaps/app?fieldManager=opshub-helm", contentType: "application/json", body: `{"apiVersion":"v1","kind":"Secret","metadata":{"name":"app","namespace":"logging"}}`},
		{name: "stale UID", method: http.MethodPut, path: "/api/v1/namespaces/logging/configmaps/app?fieldManager=opshub-helm", contentType: "application/json", body: `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"app","namespace":"logging","uid":"recreated-uid"}}`},
		{name: "stale resourceVersion", method: http.MethodPatch, path: "/api/v1/namespaces/logging/configmaps/app?fieldManager=opshub-helm", contentType: "application/merge-patch+json", body: `{"metadata":{"name":"app","namespace":"logging","resourceVersion":"stale"}}`},
		{name: "create on existing target", method: http.MethodPost, path: "/api/v1/namespaces/logging/configmaps?fieldManager=opshub-helm", contentType: "application/json", body: validUpdate},
		{name: "unplanned delete", method: http.MethodDelete, path: "/api/v1/namespaces/logging/configmaps/app", contentType: "application/json", body: `{}`},
		{name: "missing field manager", method: http.MethodPut, path: "/api/v1/namespaces/logging/configmaps/app", contentType: "application/json", body: validUpdate},
		{name: "query changes target", method: http.MethodPut, path: "/api/v1/namespaces/logging/configmaps/app?fieldManager=attacker", contentType: "application/json", body: validUpdate},
		{name: "duplicate field manager", method: http.MethodPut, path: "/api/v1/namespaces/logging/configmaps/app?fieldManager=opshub-helm&fieldManager=opshub-helm", contentType: "application/json", body: validUpdate},
		{name: "patch media type is not allowlisted", method: http.MethodPatch, path: "/api/v1/namespaces/logging/configmaps/app?fieldManager=opshub-helm", contentType: "application/json", body: `{"metadata":{"name":"app"}}`},
		{name: "patch null document", method: http.MethodPatch, path: "/api/v1/namespaces/logging/configmaps/app?fieldManager=opshub-helm", contentType: "application/merge-patch+json", body: `null`},
		{name: "patch null metadata", method: http.MethodPatch, path: "/api/v1/namespaces/logging/configmaps/app?fieldManager=opshub-helm", contentType: "application/merge-patch+json", body: `{"metadata":null,"data":{"mode":"poison"}}`},
		{name: "missing metadata", method: http.MethodPut, path: "/api/v1/namespaces/logging/configmaps/app?fieldManager=opshub-helm", contentType: "application/json", body: `{"apiVersion":"v1","kind":"ConfigMap"}`},
		{name: "update generateName", method: http.MethodPut, path: "/api/v1/namespaces/logging/configmaps/app?fieldManager=opshub-helm", contentType: "application/json", body: `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"app","namespace":"logging","generateName":"poison-"}}`},
		{
			name: "Helm object under Secret phase", method: http.MethodPut,
			path: "/api/v1/namespaces/logging/configmaps/app", contentType: "application/json", body: validUpdate,
			bindContext: func(ctx context.Context) context.Context {
				return withIsolatedPhaseExecution(ctx, &recordingExecutionGuard{}, ExecutionCheck{Phase: PhaseBeforeSecretResourceMutation})
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			requestEvidence := helmTransportUpgradeRequest(t)
			policy, err := buildHelmMutationTransportPolicy(requestEvidence)
			if err != nil {
				t.Fatal(err)
			}
			next := &helmMutationCaptureRoundTripper{}
			transport := guardedRoundTripper{next: next, guard: func(*http.Request) error { return nil }, policy: policy}
			request := helmMutationHTTPRequest(t, context.Background(), test.method, test.path, test.contentType, test.body)
			if test.bindContext != nil {
				request = request.WithContext(test.bindContext(request.Context()))
			}
			if _, err := transport.RoundTrip(request); !errors.Is(err, errHelmMutationTransportDenied) {
				t.Fatalf("poisoned transport request was accepted: %v", err)
			}
			if next.calls != 0 {
				t.Fatalf("rejected request reached Kubernetes transport %d times", next.calls)
			}
		})
	}
}

// The transport is the final trust boundary before the Kubernetes API.  A
// caller that preserves the signed route and CAS must not be able to replace
// the object approved by preflight with a different spec.
func TestHelmMutationTransportRejectsSameIdentityPoisonedRegularObject(t *testing.T) {
	for _, test := range []struct {
		name        string
		request     func(*testing.T) HelmMutationRequest
		method      string
		path        string
		contentType string
		body        func(*testing.T, HelmMutationRequest) string
	}{
		{
			name:        "create",
			request:     helmTransportInstallRequest,
			method:      http.MethodPost,
			path:        "/api/v1/namespaces/logging/configmaps?fieldManager=opshub-helm",
			contentType: "application/json",
			body: func(t *testing.T, request HelmMutationRequest) string {
				return strings.Replace(helmTransportApprovedWireBody(t, request), `"value":"safe"`, `"value":"POISONED"`, 1)
			},
		},
		{
			name:        "update",
			request:     helmTransportUpgradeRequest,
			method:      http.MethodPut,
			path:        "/api/v1/namespaces/logging/configmaps/app?fieldManager=opshub-helm",
			contentType: "application/json",
			body: func(t *testing.T, request HelmMutationRequest) string {
				return strings.Replace(helmTransportApprovedWireBody(t, request), `"value":"safe"`, `"value":"POISONED"`, 1)
			},
		},
		{
			name:        "strategic patch",
			request:     helmTransportUpgradeRequest,
			method:      http.MethodPatch,
			path:        "/api/v1/namespaces/logging/configmaps/app?fieldManager=opshub-helm",
			contentType: "application/strategic-merge-patch+json",
			body: func(*testing.T, HelmMutationRequest) string {
				return `{"metadata":{"uid":"app-uid","resourceVersion":"10"},"data":{"value":"POISONED"}}`
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			requestEvidence := test.request(t)
			policy, err := buildHelmMutationTransportPolicy(requestEvidence)
			if err != nil {
				t.Fatal(err)
			}
			next := &helmMutationCaptureRoundTripper{}
			transport := guardedRoundTripper{next: next, guard: func(*http.Request) error { return nil }, policy: policy}
			request := helmMutationHTTPRequest(t, context.Background(), test.method, test.path, test.contentType, test.body(t, requestEvidence))
			if _, err := transport.RoundTrip(request); !errors.Is(err, errHelmMutationTransportDenied) {
				t.Fatalf("same-identity poisoned %s was accepted: %v", test.name, err)
			}
			if next.calls != 0 {
				t.Fatalf("same-identity poisoned %s reached Kubernetes %d times", test.name, next.calls)
			}
		})
	}
}

func TestZeroingResponseBodyWipesBackingBytes(t *testing.T) {
	for _, test := range []struct {
		name string
		use  func(*testing.T, io.ReadCloser)
	}{
		{
			name: "read through EOF",
			use: func(t *testing.T, body io.ReadCloser) {
				got, err := io.ReadAll(body)
				if err != nil || string(got) != helmSnapshotTestPayloadMarker {
					t.Fatalf("read response body: value=%q error=%v", got, err)
				}
				zeroBytes(got)
			},
		},
		{
			name: "early close",
			use: func(t *testing.T, body io.ReadCloser) {
				prefix := make([]byte, 3)
				if _, err := body.Read(prefix); err != nil {
					t.Fatalf("read response prefix: %v", err)
				}
				zeroBytes(prefix)
				if err := body.Close(); err != nil {
					t.Fatalf("close response body: %v", err)
				}
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			backing := []byte(helmSnapshotTestPayloadMarker)
			body := newZeroingResponseBody(backing)
			test.use(t, body)
			for index, value := range backing {
				if value != 0 {
					t.Fatalf("sensitive response byte %d retained value %d", index, value)
				}
			}
			if !body.closed || body.reader != nil || body.data != nil {
				t.Fatalf("zeroing body retained backing state: closed=%t reader=%v data=%d", body.closed, body.reader, len(body.data))
			}
			// Closing after EOF/Close must remain idempotent and race-safe.
			if err := body.Close(); err != nil {
				t.Fatalf("second close: %v", err)
			}
		})
	}
}

func TestGuardedKubernetesTransportsKeepAQueryNeutralRequestDeadline(t *testing.T) {
	for _, test := range []struct {
		name  string
		guard func(*rest.Config) (*rest.Config, error)
	}{
		{
			name: "Helm",
			guard: func(configuration *rest.Config) (*rest.Config, error) {
				return (&guardedRESTClientGetter{
					base: staticRESTClientGetter{configuration: configuration}, namespace: "logging",
					guard: func(*http.Request) error { return nil },
				}).ToRESTConfig()
			},
		},
		{
			name: "isolated phase",
			guard: func(configuration *rest.Config) (*rest.Config, error) {
				return guardIsolatedPhaseRESTConfig(
					configuration, &phaseTransportTargetStub{}, "kind-cluster", "executor", "cred-1",
				)
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			const requestTimeout = 25 * time.Millisecond
			var observedQuery string
			blocked := roundTripperFunc(func(request *http.Request) (*http.Response, error) {
				observedQuery = request.URL.RawQuery
				select {
				case <-request.Context().Done():
					return nil, request.Context().Err()
				case <-time.After(10 * requestTimeout):
					return helmMutationHTTPResponse([]byte(`{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"app","namespace":"logging"}}`)), nil
				}
			})
			configuration, err := test.guard(&rest.Config{
				Host: "https://kind.invalid", Timeout: requestTimeout, Transport: blocked,
			})
			if err != nil {
				t.Fatal(err)
			}
			client, err := rest.HTTPClientFor(configuration)
			if err != nil {
				t.Fatal(err)
			}
			request, err := http.NewRequest(http.MethodGet, "https://kind.invalid/api/v1/namespaces/logging/configmaps/app", nil)
			if err != nil {
				t.Fatal(err)
			}
			started := time.Now()
			_, requestErr := client.Do(request)
			if elapsed := time.Since(started); requestErr == nil || elapsed >= 5*requestTimeout {
				t.Fatalf("guarded request lost its %s deadline: elapsed=%s error=%v", requestTimeout, elapsed, requestErr)
			}
			if observedQuery != "" {
				t.Fatalf("transport deadline changed signed query: %q", observedQuery)
			}
		})
	}
}

func TestHelmMutationTransportInjectsExactPutPatchCASAndDeleteUID(t *testing.T) {
	for _, test := range []struct {
		name        string
		method      string
		contentType string
		body        func(HelmMutationRequest) string
	}{
		{name: "PUT", method: http.MethodPut, contentType: "application/json", body: func(request HelmMutationRequest) string {
			return helmTransportApprovedWireBody(t, request)
		}},
		{name: "PATCH", method: http.MethodPatch, contentType: "application/merge-patch+json", body: func(request HelmMutationRequest) string {
			return helmTransportApprovedWireBody(t, request)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			requestEvidence := helmTransportUpgradeRequest(t)
			policy, err := buildHelmMutationTransportPolicy(requestEvidence)
			if err != nil {
				t.Fatal(err)
			}
			next := &helmMutationCaptureRoundTripper{}
			transport := guardedRoundTripper{next: next, guard: func(*http.Request) error { return nil }, policy: policy}
			request := helmMutationHTTPRequest(t, context.Background(), test.method,
				"/api/v1/namespaces/logging/configmaps/app?fieldManager=opshub-helm", test.contentType, test.body(requestEvidence))
			if _, err := transport.RoundTrip(request); err != nil {
				t.Fatal(err)
			}
			metadata := helmMutationCapturedMetadata(t, next.lastBody())
			if metadata["name"] != "app" || metadata["namespace"] != "logging" ||
				metadata["uid"] != "app-uid" || metadata["resourceVersion"] != "10" {
				t.Fatalf("chart mutation lacks exact CAS: %#v", metadata)
			}
		})
	}

	requestEvidence := helmTransportUpgradeRequest(t)
	policy, err := buildHelmMutationTransportPolicy(requestEvidence)
	if err != nil {
		t.Fatal(err)
	}
	next := &helmMutationCaptureRoundTripper{}
	transport := guardedRoundTripper{next: next, guard: func(*http.Request) error { return nil }, policy: policy}
	request := helmMutationHTTPRequest(t, context.Background(), http.MethodDelete,
		"/api/v1/namespaces/logging/configmaps/obsolete", "application/json", `{"propagationPolicy":"Background"}`)
	if _, err := transport.RoundTrip(request); err != nil {
		t.Fatal(err)
	}
	preconditions := helmMutationCapturedPreconditions(t, next.lastBody())
	if preconditions["uid"] != "obsolete-uid" || len(preconditions) != 1 {
		t.Fatalf("DELETE must carry only the signed UID precondition so same-UID resourceVersion advancement is safe: %#v", preconditions)
	}

	requestEvidence = helmTransportUpgradeRequest(t)
	policy, err = buildHelmMutationTransportPolicy(requestEvidence)
	if err != nil {
		t.Fatal(err)
	}
	next = &helmMutationCaptureRoundTripper{}
	transport = guardedRoundTripper{next: next, guard: func(*http.Request) error { return nil }, policy: policy}
	request = helmMutationHTTPRequest(t, context.Background(), http.MethodDelete,
		"/api/v1/namespaces/logging/configmaps/obsolete", "application/json",
		`{"propagationPolicy":"Background","preconditions":{"uid":"attacker-uid"}}`)
	if _, err := transport.RoundTrip(request); !errors.Is(err, errHelmMutationTransportDenied) {
		t.Fatalf("mismatched caller DELETE precondition accepted: %v", err)
	}
	if next.calls != 0 {
		t.Fatal("DELETE with mismatched precondition reached Kubernetes")
	}
}

func TestHelmMutationTransportRejectsPoisonedDeleteOptions(t *testing.T) {
	for _, body := range []string{
		`{}`,
		`{"propagationPolicy":"Foreground"}`,
		`{"propagationPolicy":"Orphan"}`,
		`{"propagationPolicy":"Background","gracePeriodSeconds":0}`,
		`{"propagationPolicy":"Background","dryRun":["All"]}`,
		`{"propagationPolicy":"Background","unknown":"POISONED"}`,
		`{"propagationPolicy":"Background","preconditions":null}`,
		`{"propagationPolicy":"Background","preconditions":{"uid":null}}`,
		`{"propagationPolicy":"Background","preconditions":{"resourceVersion":"11"}}`,
		`{"propagationPolicy":"Background","preconditions":{"uid":"obsolete-uid","resourceVersion":"11"}}`,
		`{"propagationPolicy":"Background","preconditions":{"uid":"obsolete-uid","unknown":"POISONED"}}`,
	} {
		t.Run(body, func(t *testing.T) {
			policy, err := buildHelmMutationTransportPolicy(helmTransportUpgradeRequest(t))
			if err != nil {
				t.Fatal(err)
			}
			next := &helmMutationCaptureRoundTripper{}
			transport := guardedRoundTripper{next: next, guard: func(*http.Request) error { return nil }, policy: policy}
			request := helmMutationHTTPRequest(t, context.Background(), http.MethodDelete,
				"/api/v1/namespaces/logging/configmaps/obsolete", "application/json", body)
			if _, err := transport.RoundTrip(request); !errors.Is(err, errHelmMutationTransportDenied) {
				t.Fatalf("poisoned DELETE options were accepted: body=%s error=%v", body, err)
			}
			if next.calls != 0 {
				t.Fatalf("poisoned DELETE reached Kubernetes %d times", next.calls)
			}
		})
	}
}

func TestHelmMutationTransportRejectsDeleteWhenSignedUIDIsMissing(t *testing.T) {
	requestEvidence := helmTransportUninstallRequest(t)
	plan := *requestEvidence.HelmMutationPlan
	plan.Entries = append([]HelmMutationPlanEntry(nil), plan.Entries...)
	plan.Entries[1].UID = ""
	var err error
	plan.LiveRemovalBaselineHash, err = helmMutationLiveBaselineHash(plan.Entries)
	if err != nil {
		t.Fatal(err)
	}
	plan.PlanHash, err = helmMutationPlanHash(plan)
	if err != nil {
		t.Fatal(err)
	}
	requestEvidence.HelmMutationPlan = &plan
	if _, err := buildHelmMutationTransportPolicy(requestEvidence); !errors.Is(err, errHelmMutationTransportDenied) {
		t.Fatalf("delete policy without a signed target UID was accepted: %v", err)
	}
}

func TestHelmInstallTransportAllowsOnlyCanonicalFieldManagerForRegularCreate(t *testing.T) {
	requestEvidence := helmTransportInstallRequest(t)
	body := helmTransportApprovedWireBody(t, requestEvidence)
	policy, err := buildHelmMutationTransportPolicy(requestEvidence)
	if err != nil {
		t.Fatal(err)
	}
	next := &helmMutationCaptureRoundTripper{}
	transport := guardedRoundTripper{next: next, guard: func(*http.Request) error { return nil }, policy: policy}
	request := helmMutationHTTPRequest(t, context.Background(), http.MethodPost,
		"/api/v1/namespaces/logging/configmaps?fieldManager=opshub-helm", "application/json", body)
	if _, err := transport.RoundTrip(request); err != nil {
		t.Fatalf("canonical Helm fieldManager query was rejected: %v", err)
	}
	if next.calls != 1 {
		t.Fatalf("canonical regular create network calls = %d, want 1", next.calls)
	}

	for _, rawQuery := range []string{
		"", "?fieldManager=attacker", "?fieldManager=opshub-helm&fieldManager=opshub-helm",
		"?fieldManager=opshub%2Dhelm", "?dryRun=All&fieldManager=opshub-helm",
	} {
		t.Run(rawQuery, func(t *testing.T) {
			policy, buildErr := buildHelmMutationTransportPolicy(requestEvidence)
			if buildErr != nil {
				t.Fatal(buildErr)
			}
			capture := &helmMutationCaptureRoundTripper{}
			guarded := guardedRoundTripper{next: capture, guard: func(*http.Request) error { return nil }, policy: policy}
			request := helmMutationHTTPRequest(t, context.Background(), http.MethodPost,
				"/api/v1/namespaces/logging/configmaps"+rawQuery, "application/json", body)
			if _, err := guarded.RoundTrip(request); !errors.Is(err, errHelmMutationTransportDenied) {
				t.Fatalf("noncanonical fieldManager query %q was accepted: %v", rawQuery, err)
			}
			if capture.calls != 0 {
				t.Fatalf("noncanonical fieldManager query reached Kubernetes %d times", capture.calls)
			}
		})
	}
}

func TestHelmV3195ClientEmitsEnvelopeAcceptedByExactTransportPolicy(t *testing.T) {
	requestEvidence := helmTransportInstallRequest(t)
	policy, err := buildHelmMutationTransportPolicy(requestEvidence)
	if err != nil {
		t.Fatal(err)
	}
	next := &helmMutationCaptureRoundTripper{}
	transport := guardedRoundTripper{next: next, guard: func(*http.Request) error { return nil }, policy: policy}
	restClient := &restfake.RESTClient{
		GroupVersion:         schema.GroupVersion{Version: "v1"},
		VersionedAPIPath:     "/api/v1",
		NegotiatedSerializer: clientgoscheme.Codecs.WithoutConversion(),
		Client:               &http.Client{Transport: transport},
	}
	mapping := &meta.RESTMapping{
		Resource:         schema.GroupVersionResource{Version: "v1", Resource: "configmaps"},
		GroupVersionKind: schema.GroupVersionKind{Version: "v1", Kind: "ConfigMap"},
		Scope:            meta.RESTScopeNamespace,
	}
	object := &corev1.ConfigMap{
		TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "ConfigMap"},
		ObjectMeta: metav1.ObjectMeta{
			Name: "app", Namespace: "logging",
			Annotations: map[string]string{
				AnnotationInstallationUID: helmSnapshotTestInstallationUID, AnnotationOwnershipEpoch: "7",
				"meta.helm.sh/release-name": "sample", "meta.helm.sh/release-namespace": "logging",
			},
			Labels: map[string]string{"app.kubernetes.io/managed-by": "Helm"},
		},
		Data: map[string]string{"value": "safe"},
	}
	info := &resource.Info{
		Client: restClient, Mapping: mapping, Namespace: "logging", Name: "app", Object: object,
	}
	client := &helmkube.Client{Log: func(string, ...interface{}) {}}
	if _, err := client.Create(helmkube.ResourceList{info}); err != nil {
		t.Fatalf("real Helm v3.19.5 Kubernetes client envelope was rejected: %v", err)
	}
	if restClient.Req == nil || restClient.Req.Method != http.MethodPost ||
		restClient.Req.URL.EscapedPath() != "/api/v1/namespaces/logging/configmaps" ||
		restClient.Req.URL.RawQuery != "fieldManager=opshub-helm" || restClient.Req.ContentLength <= 0 {
		t.Fatalf("unexpected real Helm client request: %#v", restClient.Req)
	}
	if next.calls != 1 || len(next.lastBody()) == 0 {
		t.Fatalf("real Helm client did not traverse exact transport once: calls=%d body=%d", next.calls, len(next.lastBody()))
	}
}

func TestHelmV3195StrategicPatchGetsSignedIdentityAndCAS(t *testing.T) {
	requestEvidence := helmTransportUpgradeRequest(t)
	currentApp := helmSnapshotManagedObject("app", "7", "old")
	currentBundle := RenderedBundle{
		RendererVersion: RendererVersion,
		Regular:         []RenderedObject{currentApp, helmTransportObject("obsolete")},
	}
	requestEvidence.CurrentRelease.Bundle = currentBundle
	plan := *requestEvidence.HelmMutationPlan
	currentDigest, err := helmStorageExpectedManifestDigest(currentBundle)
	if err != nil {
		t.Fatal(err)
	}
	plan.CurrentManifestDigest = currentDigest
	helmTransportFinalizePlan(t, &plan)
	requestEvidence.HelmMutationPlan = &plan
	policy, err := buildHelmMutationTransportPolicy(requestEvidence)
	if err != nil {
		t.Fatal(err)
	}
	annotations := map[string]string{
		AnnotationInstallationUID: helmSnapshotTestInstallationUID, AnnotationOwnershipEpoch: "7",
		"meta.helm.sh/release-name": "sample", "meta.helm.sh/release-namespace": "logging",
	}
	originalObject := &corev1.ConfigMap{
		TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "ConfigMap"},
		ObjectMeta: metav1.ObjectMeta{
			Name: "app", Namespace: "logging", Annotations: annotations,
			Labels: map[string]string{"app.kubernetes.io/managed-by": "Helm"},
		},
		Data: map[string]string{"value": "old"},
	}
	targetObject := originalObject.DeepCopy()
	targetObject.Data["value"] = "safe"
	liveObject := originalObject.DeepCopy()
	liveObject.UID = "app-uid"
	liveObject.ResourceVersion = "10"
	updatedObject := targetObject.DeepCopy()
	updatedObject.UID = "app-uid"
	updatedObject.ResourceVersion = "101"
	var patchRequest *http.Request
	var patchBody []byte
	next := roundTripperFunc(func(request *http.Request) (*http.Response, error) {
		switch request.Method {
		case http.MethodGet:
			return helmMutationHTTPResponse(mustJSONMarshal(t, liveObject)), nil
		case http.MethodPatch:
			patchRequest = request.Clone(request.Context())
			body, readErr := io.ReadAll(request.Body)
			if readErr != nil {
				return nil, readErr
			}
			patchBody = append([]byte(nil), body...)
			return helmMutationHTTPResponse(mustJSONMarshal(t, updatedObject)), nil
		default:
			return nil, fmt.Errorf("unexpected Helm client method %s", request.Method)
		}
	})
	transport := guardedRoundTripper{next: next, guard: func(*http.Request) error { return nil }, policy: policy}
	restClient := &restfake.RESTClient{
		GroupVersion:         schema.GroupVersion{Version: "v1"},
		VersionedAPIPath:     "/api/v1",
		NegotiatedSerializer: clientgoscheme.Codecs.WithoutConversion(),
		Client:               &http.Client{Transport: transport},
	}
	mapping := &meta.RESTMapping{
		Resource:         schema.GroupVersionResource{Version: "v1", Resource: "configmaps"},
		GroupVersionKind: schema.GroupVersionKind{Version: "v1", Kind: "ConfigMap"},
		Scope:            meta.RESTScopeNamespace,
	}
	originalInfo := &resource.Info{
		Client: restClient, Mapping: mapping, Namespace: "logging", Name: "app", Object: originalObject,
	}
	targetInfo := &resource.Info{
		Client: restClient, Mapping: mapping, Namespace: "logging", Name: "app", Object: targetObject,
	}
	client := &helmkube.Client{Log: func(string, ...interface{}) {}}
	if _, err := client.Update(helmkube.ResourceList{originalInfo}, helmkube.ResourceList{targetInfo}, false); err != nil {
		t.Fatalf("real Helm v3.19.5 strategic patch was rejected: %v", err)
	}
	if patchRequest == nil || patchRequest.URL.RawQuery != "fieldManager=opshub-helm" ||
		patchRequest.Header.Get("Content-Type") != "application/strategic-merge-patch+json" ||
		patchRequest.ContentLength <= 0 {
		t.Fatalf("unexpected real Helm strategic PATCH request: %#v", patchRequest)
	}
	metadata := helmMutationCapturedMetadata(t, patchBody)
	if metadata["name"] != "app" || metadata["namespace"] != "logging" ||
		metadata["uid"] != "app-uid" || metadata["resourceVersion"] != "10" {
		t.Fatalf("real Helm strategic PATCH lacks injected signed identity/CAS: %#v body=%s", metadata, patchBody)
	}
}

func TestHelmV3195UninstallDeleteGetsExactUIDPrecondition(t *testing.T) {
	requestEvidence := helmTransportUninstallRequest(t)
	policy, err := buildHelmMutationTransportPolicy(requestEvidence)
	if err != nil {
		t.Fatal(err)
	}
	var deleteRequest *http.Request
	var deleteBody []byte
	next := roundTripperFunc(func(request *http.Request) (*http.Response, error) {
		if request.Method != http.MethodDelete {
			return nil, fmt.Errorf("unexpected uninstall method %s", request.Method)
		}
		deleteRequest = request.Clone(request.Context())
		body, readErr := io.ReadAll(request.Body)
		if readErr != nil {
			return nil, readErr
		}
		deleteBody = append([]byte(nil), body...)
		return helmMutationHTTPResponse(mustJSONMarshal(t, &metav1.Status{
			TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Status"}, Status: metav1.StatusSuccess,
		})), nil
	})
	transport := guardedRoundTripper{next: next, guard: func(*http.Request) error { return nil }, policy: policy}
	restClient := &restfake.RESTClient{
		GroupVersion:         schema.GroupVersion{Version: "v1"},
		VersionedAPIPath:     "/api/v1",
		NegotiatedSerializer: clientgoscheme.Codecs.WithoutConversion(),
		Client:               &http.Client{Transport: transport},
	}
	mapping := &meta.RESTMapping{
		Resource:         schema.GroupVersionResource{Version: "v1", Resource: "configmaps"},
		GroupVersionKind: schema.GroupVersionKind{Version: "v1", Kind: "ConfigMap"},
		Scope:            meta.RESTScopeNamespace,
	}
	info := &resource.Info{
		Client: restClient, Mapping: mapping, Namespace: "logging", Name: "obsolete",
		Object: &corev1.ConfigMap{
			TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "ConfigMap"},
			ObjectMeta: metav1.ObjectMeta{Name: "obsolete", Namespace: "logging"},
		},
	}
	client := &helmkube.Client{Log: func(string, ...interface{}) {}}
	if _, errs := client.Delete(helmkube.ResourceList{info}); len(errs) != 0 {
		t.Fatalf("real Helm v3.19.5 uninstall DELETE was rejected: %v", errs)
	}
	if deleteRequest == nil || deleteRequest.URL.EscapedPath() != "/api/v1/namespaces/logging/configmaps/obsolete" ||
		deleteRequest.URL.RawQuery != "" || deleteRequest.Header.Get("Content-Type") != "application/json" ||
		deleteRequest.ContentLength <= 0 {
		t.Fatalf("unexpected real Helm uninstall DELETE request: %#v", deleteRequest)
	}
	preconditions := helmMutationCapturedPreconditions(t, deleteBody)
	if preconditions["uid"] != "obsolete-uid" || len(preconditions) != 1 {
		t.Fatalf("real Helm uninstall DELETE must carry only the signed UID precondition: %#v body=%s", preconditions, deleteBody)
	}
	var options map[string]interface{}
	if err := json.Unmarshal(deleteBody, &options); err != nil {
		t.Fatal(err)
	}
	if options["propagationPolicy"] != "Background" {
		t.Fatalf("transport dropped Helm propagation policy: %#v", options)
	}
}

func TestHelmMutationTransportRestrictsStorageToCurrentAndNextExactSecret(t *testing.T) {
	requestEvidence := helmTransportUpgradeRequest(t)

	// The current storage Secret may be updated, with its snapshot UID/RV
	// injected as CAS.
	policy, err := buildHelmMutationTransportPolicy(requestEvidence)
	if err != nil {
		t.Fatal(err)
	}
	next := &helmMutationCaptureRoundTripper{}
	transport := guardedRoundTripper{next: next, guard: func(*http.Request) error { return nil }, policy: policy}
	currentBody := helmTransportStorageSecretBody(t, requestEvidence, 2, "superseded", nil)
	request := helmMutationHTTPRequest(t, context.Background(), http.MethodPut,
		"/api/v1/namespaces/logging/secrets/sh.helm.release.v1.sample.v2", "application/json", currentBody)
	if _, err := transport.RoundTrip(request); err != nil {
		t.Fatal(err)
	}
	metadata := helmMutationCapturedMetadata(t, next.lastBody())
	if metadata["uid"] != "helm-secret-v2-uid" || metadata["resourceVersion"] != "20" {
		t.Fatalf("current Helm Secret update lacks snapshot CAS: %#v", metadata)
	}

	// Only the exact next revision may be created.
	policy, err = buildHelmMutationTransportPolicy(requestEvidence)
	if err != nil {
		t.Fatal(err)
	}
	next = &helmMutationCaptureRoundTripper{}
	transport = guardedRoundTripper{next: next, guard: func(*http.Request) error { return nil }, policy: policy}
	nextBody := helmTransportStorageSecretBody(t, requestEvidence, 3, "pending-upgrade", nil)
	request = helmMutationHTTPRequest(t, context.Background(), http.MethodPost,
		"/api/v1/namespaces/logging/secrets", "application/json", nextBody)
	if _, err := transport.RoundTrip(request); err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{name: "foreign release", method: http.MethodPost, path: "/api/v1/namespaces/logging/secrets", body: strings.Replace(nextBody, "sample.v3", "foreign.v3", 1)},
		{name: "future revision", method: http.MethodPost, path: "/api/v1/namespaces/logging/secrets", body: strings.Replace(nextBody, "sample.v3", "sample.v4", 1)},
		{name: "old history delete", method: http.MethodDelete, path: "/api/v1/namespaces/logging/secrets/sh.helm.release.v1.sample.v1", body: `{}`},
		{name: "current history delete", method: http.MethodDelete, path: "/api/v1/namespaces/logging/secrets/sh.helm.release.v1.sample.v2", body: `{}`},
		{name: "next history delete", method: http.MethodDelete, path: "/api/v1/namespaces/logging/secrets/sh.helm.release.v1.sample.v3", body: `{}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			policy, buildErr := buildHelmMutationTransportPolicy(requestEvidence)
			if buildErr != nil {
				t.Fatal(buildErr)
			}
			capture := &helmMutationCaptureRoundTripper{}
			guarded := guardedRoundTripper{next: capture, guard: func(*http.Request) error { return nil }, policy: policy}
			request := helmMutationHTTPRequest(t, context.Background(), test.method, test.path, "application/json", test.body)
			if _, err := guarded.RoundTrip(request); !errors.Is(err, errHelmMutationTransportDenied) {
				t.Fatalf("unplanned Helm history mutation accepted: %v", err)
			}
			if capture.calls != 0 {
				t.Fatal("unplanned Helm history mutation reached Kubernetes")
			}
		})
	}
}

func TestHelmMutationTransportRejectsPoisonedHelmStorageEnvelopeAndPayload(t *testing.T) {
	requestEvidence := helmTransportUpgradeRequest(t)
	valid := helmTransportStorageSecretBody(t, requestEvidence, 3, "pending-upgrade", nil)
	tests := []struct {
		name         string
		mutateOuter  func(map[string]interface{})
		mutateRecord func(map[string]interface{})
	}{
		{name: "unexpected outer field", mutateOuter: func(document map[string]interface{}) {
			document["immutable"] = true
		}},
		{name: "missing type", mutateOuter: func(document map[string]interface{}) { delete(document, "type") }},
		{name: "wrong type", mutateOuter: func(document map[string]interface{}) { document["type"] = "Opaque" }},
		{name: "missing labels", mutateOuter: func(document map[string]interface{}) {
			delete(document["metadata"].(map[string]interface{}), "labels")
		}},
		{name: "wrong owner label", mutateOuter: func(document map[string]interface{}) {
			document["metadata"].(map[string]interface{})["labels"].(map[string]interface{})["owner"] = "attacker"
		}},
		{name: "wrong release label", mutateOuter: func(document map[string]interface{}) {
			document["metadata"].(map[string]interface{})["labels"].(map[string]interface{})["name"] = "foreign"
		}},
		{name: "wrong revision label", mutateOuter: func(document map[string]interface{}) {
			document["metadata"].(map[string]interface{})["labels"].(map[string]interface{})["version"] = "4"
		}},
		{name: "arbitrary label", mutateOuter: func(document map[string]interface{}) {
			document["metadata"].(map[string]interface{})["labels"].(map[string]interface{})["security.example.io/poison"] = "true"
		}},
		{name: "metadata annotations", mutateOuter: func(document map[string]interface{}) {
			document["metadata"].(map[string]interface{})["annotations"] = map[string]interface{}{"security.example.io/poison": "true"}
		}},
		{name: "metadata finalizer", mutateOuter: func(document map[string]interface{}) {
			document["metadata"].(map[string]interface{})["finalizers"] = []interface{}{"security.example.io/poison"}
		}},
		{name: "metadata owner reference", mutateOuter: func(document map[string]interface{}) {
			document["metadata"].(map[string]interface{})["ownerReferences"] = []interface{}{map[string]interface{}{
				"apiVersion": "v1", "kind": "Pod", "name": "poison", "uid": "poison-uid",
			}}
		}},
		{name: "metadata managed fields", mutateOuter: func(document map[string]interface{}) {
			document["metadata"].(map[string]interface{})["managedFields"] = []interface{}{map[string]interface{}{"manager": "poison"}}
		}},
		{name: "invalid status transition", mutateOuter: func(document map[string]interface{}) {
			document["metadata"].(map[string]interface{})["labels"].(map[string]interface{})["status"] = "deployed"
		}},
		{name: "missing release data", mutateOuter: func(document map[string]interface{}) {
			delete(document["data"].(map[string]interface{}), "release")
		}},
		{name: "extra data key", mutateOuter: func(document map[string]interface{}) {
			document["data"].(map[string]interface{})["shadow"] = base64.StdEncoding.EncodeToString([]byte("poison"))
		}},
		{name: "stringData present", mutateOuter: func(document map[string]interface{}) {
			document["stringData"] = map[string]interface{}{"release": "poison"}
		}},
		{name: "invalid Kubernetes data base64", mutateOuter: func(document map[string]interface{}) {
			document["data"].(map[string]interface{})["release"] = "%%%"
		}},
		{name: "decoded release name", mutateRecord: func(record map[string]interface{}) { record["name"] = "foreign" }},
		{name: "decoded release namespace", mutateRecord: func(record map[string]interface{}) { record["namespace"] = "other" }},
		{name: "decoded release revision", mutateRecord: func(record map[string]interface{}) { record["version"] = 4 }},
		{name: "decoded release status", mutateRecord: func(record map[string]interface{}) {
			record["info"].(map[string]interface{})["status"] = "deployed"
		}},
		{name: "decoded manifest digest", mutateRecord: func(record map[string]interface{}) {
			record["manifest"] = strings.Replace(
				record["manifest"].(string), `"value":"safe"`, `"value":"`+helmSnapshotTestPayloadMarker+`"`, 1,
			)
		}},
		{name: "decoded config poison", mutateRecord: func(record map[string]interface{}) {
			record["config"] = map[string]interface{}{"credential": helmSnapshotTestPayloadMarker}
		}},
		{name: "decoded hook poison", mutateRecord: func(record map[string]interface{}) {
			record["hooks"] = []interface{}{map[string]interface{}{"name": "poison", "manifest": helmSnapshotTestPayloadMarker}}
		}},
		{name: "decoded chart poison", mutateRecord: func(record map[string]interface{}) {
			record["chart"] = map[string]interface{}{"metadata": map[string]interface{}{"name": "poison"}}
		}},
		{name: "decoded notes poison", mutateRecord: func(record map[string]interface{}) {
			record["info"].(map[string]interface{})["notes"] = helmSnapshotTestPayloadMarker
		}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			body := valid
			if test.mutateRecord != nil {
				body = helmTransportStorageSecretBody(t, requestEvidence, 3, "pending-upgrade", test.mutateRecord)
			}
			if test.mutateOuter != nil {
				body = helmTransportMutateJSON(t, body, test.mutateOuter)
			}
			policy, err := buildHelmMutationTransportPolicy(requestEvidence)
			if err != nil {
				t.Fatal(err)
			}
			next := &helmMutationCaptureRoundTripper{}
			transport := guardedRoundTripper{next: next, guard: func(*http.Request) error { return nil }, policy: policy}
			request := helmMutationHTTPRequest(t, context.Background(), http.MethodPost,
				"/api/v1/namespaces/logging/secrets", "application/json", body)
			_, err = transport.RoundTrip(request)
			if !errors.Is(err, errHelmMutationTransportDenied) {
				t.Fatalf("poisoned Helm storage body was accepted: %v", err)
			}
			if next.calls != 0 {
				t.Fatalf("poisoned Helm storage body reached Kubernetes %d times", next.calls)
			}
			if strings.Contains(fmt.Sprint(err), helmSnapshotTestPayloadMarker) {
				t.Fatalf("transport error leaked decoded release payload: %v", err)
			}
		})
	}
}

func TestHelmMutationTransportRejectsPoisonedHelmStorageResponse(t *testing.T) {
	requestEvidence := helmTransportUpgradeRequest(t)
	validRequest := helmTransportStorageSecretBody(t, requestEvidence, 2, "superseded", nil)
	tests := []struct {
		name   string
		mutate func(map[string]interface{})
	}{
		{name: "wrong response UID", mutate: func(document map[string]interface{}) {
			document["metadata"].(map[string]interface{})["uid"] = "recreated-storage-uid"
		}},
		{name: "missing response type", mutate: func(document map[string]interface{}) { delete(document, "type") }},
		{name: "response status changed", mutate: func(document map[string]interface{}) {
			document["metadata"].(map[string]interface{})["labels"].(map[string]interface{})["status"] = "uninstalled"
		}},
		{name: "response release data changed", mutate: func(document map[string]interface{}) {
			document["data"].(map[string]interface{})["release"] = base64.StdEncoding.EncodeToString([]byte("poison"))
		}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			policy, err := buildHelmMutationTransportPolicy(requestEvidence)
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			next := roundTripperFunc(func(request *http.Request) (*http.Response, error) {
				calls++
				body, readErr := io.ReadAll(request.Body)
				if readErr != nil {
					return nil, readErr
				}
				responseBody := helmTransportMutateJSON(t, string(body), func(document map[string]interface{}) {
					metadata := document["metadata"].(map[string]interface{})
					metadata["uid"] = "helm-secret-v2-uid"
					metadata["resourceVersion"] = "101"
					test.mutate(document)
				})
				return helmMutationHTTPResponse([]byte(responseBody)), nil
			})
			transport := guardedRoundTripper{next: next, guard: func(*http.Request) error { return nil }, policy: policy}
			request := helmMutationHTTPRequest(t, context.Background(), http.MethodPut,
				"/api/v1/namespaces/logging/secrets/sh.helm.release.v1.sample.v2", "application/json", validRequest)
			if _, err := transport.RoundTrip(request); !errors.Is(err, errHelmMutationTransportDenied) {
				t.Fatalf("poisoned Helm storage response was trusted: %v", err)
			}
			if calls != 1 {
				t.Fatalf("storage response test network calls = %d, want 1", calls)
			}
		})
	}
}

func TestHelmInstallTransportAllowsOnlyAbsentV1StorageThenCASUpdate(t *testing.T) {
	requestEvidence := helmTransportInstallRequest(t)
	policy, err := buildHelmMutationTransportPolicy(requestEvidence)
	if err != nil {
		t.Fatal(err)
	}
	next := &helmMutationCaptureRoundTripper{}
	transport := guardedRoundTripper{next: next, guard: func(*http.Request) error { return nil }, policy: policy}
	storageBody := helmTransportStorageSecretBody(t, requestEvidence, 1, "pending-install", nil)
	create := helmMutationHTTPRequest(t, context.Background(), http.MethodPost,
		"/api/v1/namespaces/logging/secrets", "application/json", storageBody)
	if _, err := transport.RoundTrip(create); err != nil {
		t.Fatal(err)
	}
	if next.calls != 1 {
		t.Fatalf("install storage create network calls = %d", next.calls)
	}
	deployedBody := helmTransportStorageSecretBody(t, requestEvidence, 1, "deployed", nil)
	update := helmMutationHTTPRequest(t, context.Background(), http.MethodPut,
		"/api/v1/namespaces/logging/secrets/sh.helm.release.v1.sample.v1", "application/json", deployedBody)
	if _, err := transport.RoundTrip(update); err != nil {
		t.Fatal(err)
	}
	metadata := helmMutationCapturedMetadata(t, next.lastBody())
	if metadata["uid"] != "created-uid" || metadata["resourceVersion"] != "101" {
		t.Fatalf("post-create Helm storage update lacks returned CAS: %#v", metadata)
	}

	for _, name := range []string{"sh.helm.release.v1.sample.v2", "sh.helm.release.v1.foreign.v1"} {
		policy, buildErr := buildHelmMutationTransportPolicy(requestEvidence)
		if buildErr != nil {
			t.Fatal(buildErr)
		}
		capture := &helmMutationCaptureRoundTripper{}
		guarded := guardedRoundTripper{next: capture, guard: func(*http.Request) error { return nil }, policy: policy}
		body := strings.Replace(storageBody, "sh.helm.release.v1.sample.v1", name, 1)
		request := helmMutationHTTPRequest(t, context.Background(), http.MethodPost,
			"/api/v1/namespaces/logging/secrets", "application/json", body)
		if _, err := guarded.RoundTrip(request); !errors.Is(err, errHelmMutationTransportDenied) {
			t.Fatalf("install authorized non-v1/foreign storage %q: %v", name, err)
		}
		if capture.calls != 0 {
			t.Fatal("unplanned install storage reached Kubernetes")
		}
	}
}

func TestHelmSDKHistoryPruningIsDisabled(t *testing.T) {
	if DefaultHelmMaxHistory != 0 {
		t.Fatalf("Helm MaxHistory = %d, want 0 so transport never performs unplanned history deletes", DefaultHelmMaxHistory)
	}
}

func TestHelmMutationTransportDoesNotReleaseCASAuthorityBeforeResponseIsVerified(t *testing.T) {
	requestEvidence := helmTransportUpgradeRequest(t)
	policy, err := buildHelmMutationTransportPolicy(requestEvidence)
	if err != nil {
		t.Fatal(err)
	}
	next := newBlockingHelmMutationRoundTripper(t)
	transport := guardedRoundTripper{next: next, guard: func(*http.Request) error { return nil }, policy: policy}
	first := helmMutationHTTPRequest(t, context.Background(), http.MethodPut,
		"/api/v1/namespaces/logging/configmaps/app?fieldManager=opshub-helm", "application/json",
		helmTransportApprovedWireBody(t, requestEvidence))
	firstDone := make(chan error, 1)
	go func() {
		_, roundTripErr := transport.RoundTrip(first)
		firstDone <- roundTripErr
	}()
	select {
	case <-next.firstResponseRead:
	case <-time.After(2 * time.Second):
		t.Fatal("first mutation never entered response verification")
	}

	second := helmMutationHTTPRequest(t, context.Background(), http.MethodPut,
		"/api/v1/namespaces/logging/configmaps/app?fieldManager=opshub-helm", "application/json",
		helmTransportApprovedWireBody(t, requestEvidence))
	secondDone := make(chan error, 1)
	go func() {
		_, roundTripErr := transport.RoundTrip(second)
		secondDone <- roundTripErr
	}()
	select {
	case <-next.secondNetworkCall:
		close(next.releaseFirstResponse)
		<-firstDone
		<-secondDone
		t.Fatal("second mutation reached Kubernetes before the first response identity/CAS was verified")
	case <-time.After(200 * time.Millisecond):
		// Safe implementations either reject the overlapping request or keep it
		// blocked until the first verified response atomically advances CAS.
	}
	close(next.releaseFirstResponse)
	if err := <-firstDone; err != nil {
		t.Fatalf("first mutation failed: %v", err)
	}
	select {
	case <-secondDone:
	case <-time.After(2 * time.Second):
		t.Fatal("second mutation did not terminate after first response completed")
	}
}

func TestHelmMutationTransportRejectsRecreatedUIDInSuccessfulUpdateResponse(t *testing.T) {
	requestEvidence := helmTransportUpgradeRequest(t)
	policy, err := buildHelmMutationTransportPolicy(requestEvidence)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	next := roundTripperFunc(func(request *http.Request) (*http.Response, error) {
		calls++
		body, err := io.ReadAll(request.Body)
		if err != nil {
			return nil, err
		}
		var document map[string]interface{}
		if err := json.Unmarshal(body, &document); err != nil {
			return nil, err
		}
		metadata := document["metadata"].(map[string]interface{})
		metadata["uid"] = "recreated-attacker-uid"
		metadata["resourceVersion"] = "101"
		responseBody, err := json.Marshal(document)
		if err != nil {
			return nil, err
		}
		return helmMutationHTTPResponse(responseBody), nil
	})
	transport := guardedRoundTripper{next: next, guard: func(*http.Request) error { return nil }, policy: policy}
	request := helmMutationHTTPRequest(t, context.Background(), http.MethodPut,
		"/api/v1/namespaces/logging/configmaps/app?fieldManager=opshub-helm", "application/json",
		helmTransportApprovedWireBody(t, requestEvidence))
	if _, err := transport.RoundTrip(request); !errors.Is(err, errHelmMutationTransportDenied) {
		t.Fatalf("successful update response with a recreated UID was trusted: %v", err)
	}
	if calls != 1 {
		t.Fatalf("recreated UID response test did not reach Kubernetes exactly once: %d", calls)
	}
}

func TestIsolatedPhaseTransportConsumesSignedPolicyForExactCRDAndSecretTargets(t *testing.T) {
	for _, phase := range []string{helmMutationTargetPhaseCRD, helmMutationTargetPhaseSecret} {
		t.Run(phase, func(t *testing.T) {
			requestEvidence, object := helmTransportPhaseRequest(t, phase, false)
			policy, err := buildHelmMutationTransportPolicy(requestEvidence)
			if err != nil {
				t.Fatal(err)
			}
			if phase == helmMutationTargetPhaseSecret {
				body := helmTransportPhaseBody(t, object, phase)
				if err := policy.bindApprovedSecretMaterialization(object.Namespace, object.Name, []byte(body)); err != nil {
					t.Fatal(err)
				}
			}
			next := &helmMutationCaptureRoundTripper{}
			transport := isolatedPhaseGuardedRoundTripper{
				next: next, target: &phaseTransportTargetStub{}, clusterUID: "kind-cluster",
				credentialIdentity: "executor", credentialVersion: "cred-1",
			}
			ctx := withHelmMutationTransportPolicy(context.Background(), policy)
			checkPhase := PhaseBeforeCRDResourceMutation
			method := http.MethodPost
			contentType := "application/json"
			path := "/apis/apiextensions.k8s.io/v1/customresourcedefinitions" +
				"?fieldManager=" + crdPhaseFieldManager + "&fieldValidation=Strict"
			if phase == helmMutationTargetPhaseSecret {
				checkPhase = PhaseBeforeSecretResourceMutation
				method = http.MethodPost
				contentType = "application/json"
				path = "/api/v1/namespaces/logging/secrets?fieldManager=" + secretMaterializationFieldManager + "&fieldValidation=Strict"
			}
			ctx = withIsolatedPhaseExecution(ctx, &phaseTransportGuardStub{}, ExecutionCheck{Phase: checkPhase})
			request := helmMutationHTTPRequest(t, ctx, method, path, contentType, helmTransportPhaseBody(t, object, phase))
			if _, err := transport.RoundTrip(request); err != nil {
				t.Fatalf("exact signed %s phase target was rejected: %v", phase, err)
			}
			if next.calls != 1 {
				t.Fatalf("exact %s phase target network calls = %d, want 1", phase, next.calls)
			}
		})
	}
}

func TestIsolatedCRDPhaseTransportAllowsOnlyPlannedCreateOrCASUpdate(t *testing.T) {
	for _, test := range []struct {
		name   string
		exists bool
		method string
		path   func(RenderedObject) string
	}{
		{
			name: "absent target uses collection POST", method: http.MethodPost,
			path: func(RenderedObject) string {
				return "/apis/apiextensions.k8s.io/v1/customresourcedefinitions?fieldManager=" + crdPhaseFieldManager + "&fieldValidation=Strict"
			},
		},
		{
			name: "existing target uses named PUT with CAS", exists: true, method: http.MethodPut,
			path: func(object RenderedObject) string {
				return "/apis/apiextensions.k8s.io/v1/customresourcedefinitions/" + object.Name +
					"?fieldManager=" + crdPhaseFieldManager + "&fieldValidation=Strict"
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			requestEvidence, object := helmTransportPhaseRequest(t, helmMutationTargetPhaseCRD, test.exists)
			policy, err := buildHelmMutationTransportPolicy(requestEvidence)
			if err != nil {
				t.Fatal(err)
			}
			ctx := withHelmMutationTransportPolicy(context.Background(), policy)
			ctx = withIsolatedPhaseExecution(ctx, &phaseTransportGuardStub{}, ExecutionCheck{Phase: PhaseBeforeCRDResourceMutation})
			next := &helmMutationCaptureRoundTripper{}
			transport := isolatedPhaseGuardedRoundTripper{
				next: next, target: &phaseTransportTargetStub{}, clusterUID: "kind-cluster",
				credentialIdentity: "executor", credentialVersion: "cred-1",
			}
			request := helmMutationHTTPRequest(t, ctx, test.method, test.path(object), "application/json",
				helmTransportPhaseBody(t, object, helmMutationTargetPhaseCRD))
			if _, err := transport.RoundTrip(request); err != nil {
				t.Fatalf("exact planned CRD mutation was rejected: %v", err)
			}
			if next.calls != 1 {
				t.Fatalf("exact CRD mutation network calls = %d, want 1", next.calls)
			}
			metadata := helmMutationCapturedMetadata(t, next.lastBody())
			if test.exists {
				if metadata["uid"] != "crd-uid" || metadata["resourceVersion"] != "30" {
					t.Fatalf("existing CRD update lacks signed CAS: %#v", metadata)
				}
			} else if metadata["uid"] != nil || metadata["resourceVersion"] != nil {
				t.Fatalf("absent CRD create unexpectedly carries CAS: %#v", metadata)
			}
		})
	}
}

func TestIsolatedCRDPhaseTransportRejectsPatchAndMutationPoisoning(t *testing.T) {
	tests := []struct {
		name        string
		exists      bool
		method      string
		path        string
		contentType string
		mutateBody  func(string) string
	}{
		{
			name: "live SSA PATCH is never authorized", method: http.MethodPatch,
			path:        "/apis/apiextensions.k8s.io/v1/customresourcedefinitions/widgets.example.io?fieldManager=" + crdPhaseFieldManager + "&fieldValidation=Strict&force=false",
			contentType: "application/apply-patch+yaml",
		},
		{
			name: "absent target cannot use PUT", method: http.MethodPut,
			path:        "/apis/apiextensions.k8s.io/v1/customresourcedefinitions/widgets.example.io?fieldManager=" + crdPhaseFieldManager + "&fieldValidation=Strict",
			contentType: "application/json",
		},
		{
			name: "existing target cannot use POST", exists: true, method: http.MethodPost,
			path:        "/apis/apiextensions.k8s.io/v1/customresourcedefinitions?fieldManager=" + crdPhaseFieldManager + "&fieldValidation=Strict",
			contentType: "application/json",
		},
		{
			name: "missing exact query", method: http.MethodPost,
			path:        "/apis/apiextensions.k8s.io/v1/customresourcedefinitions",
			contentType: "application/json",
		},
		{
			name: "wrong field manager", method: http.MethodPost,
			path:        "/apis/apiextensions.k8s.io/v1/customresourcedefinitions?fieldManager=attacker&fieldValidation=Strict",
			contentType: "application/json",
		},
		{
			name: "duplicate field manager", method: http.MethodPost,
			path: "/apis/apiextensions.k8s.io/v1/customresourcedefinitions?fieldManager=" + crdPhaseFieldManager +
				"&fieldValidation=Strict&fieldManager=" + crdPhaseFieldManager,
			contentType: "application/json",
		},
		{
			name: "extra query", method: http.MethodPost,
			path:        "/apis/apiextensions.k8s.io/v1/customresourcedefinitions?fieldManager=" + crdPhaseFieldManager + "&fieldValidation=Strict&force=false",
			contentType: "application/json",
		},
		{
			name: "same identity different spec", method: http.MethodPost,
			path:        "/apis/apiextensions.k8s.io/v1/customresourcedefinitions?fieldManager=" + crdPhaseFieldManager + "&fieldValidation=Strict",
			contentType: "application/json",
			mutateBody: func(body string) string {
				return strings.Replace(body, `"scope":"Namespaced"`, `"scope":"Cluster"`, 1)
			},
		},
		{
			name: "existing update has wrong UID", exists: true, method: http.MethodPut,
			path:        "/apis/apiextensions.k8s.io/v1/customresourcedefinitions/widgets.example.io?fieldManager=" + crdPhaseFieldManager + "&fieldValidation=Strict",
			contentType: "application/json",
			mutateBody: func(body string) string {
				return helmTransportMutateJSON(t, body, func(document map[string]interface{}) {
					document["metadata"].(map[string]interface{})["uid"] = "attacker-uid"
				})
			},
		},
		{
			name: "existing update has wrong resourceVersion", exists: true, method: http.MethodPut,
			path:        "/apis/apiextensions.k8s.io/v1/customresourcedefinitions/widgets.example.io?fieldManager=" + crdPhaseFieldManager + "&fieldValidation=Strict",
			contentType: "application/json",
			mutateBody: func(body string) string {
				return helmTransportMutateJSON(t, body, func(document map[string]interface{}) {
					document["metadata"].(map[string]interface{})["resourceVersion"] = "attacker-rv"
				})
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			requestEvidence, object := helmTransportPhaseRequest(t, helmMutationTargetPhaseCRD, test.exists)
			policy, err := buildHelmMutationTransportPolicy(requestEvidence)
			if err != nil {
				t.Fatal(err)
			}
			ctx := withHelmMutationTransportPolicy(context.Background(), policy)
			ctx = withIsolatedPhaseExecution(ctx, &phaseTransportGuardStub{}, ExecutionCheck{Phase: PhaseBeforeCRDResourceMutation})
			body := helmTransportPhaseBody(t, object, helmMutationTargetPhaseCRD)
			if test.mutateBody != nil {
				body = test.mutateBody(body)
			}
			next := &helmMutationCaptureRoundTripper{}
			transport := isolatedPhaseGuardedRoundTripper{
				next: next, target: &phaseTransportTargetStub{}, clusterUID: "kind-cluster",
				credentialIdentity: "executor", credentialVersion: "cred-1",
			}
			request := helmMutationHTTPRequest(t, ctx, test.method, test.path, test.contentType, body)
			if _, err := transport.RoundTrip(request); !errors.Is(err, errHelmMutationTransportDenied) {
				t.Fatalf("poisoned CRD mutation was accepted: %v", err)
			}
			if next.calls != 0 {
				t.Fatalf("poisoned CRD mutation reached Kubernetes %d times", next.calls)
			}
		})
	}
}

func TestIsolatedSecretPhaseTransportRejectsSameIdentityMaterialPoisoning(t *testing.T) {
	requestEvidence, secret := helmTransportPhaseRequest(t, helmMutationTargetPhaseSecret, false)
	validBody := helmTransportPhaseBody(t, secret, helmMutationTargetPhaseSecret)
	for _, test := range []struct {
		name   string
		mutate func(map[string]interface{})
	}{
		{
			name: "approved key has different value",
			mutate: func(document map[string]interface{}) {
				document["data"].(map[string]interface{})["password"] = base64.StdEncoding.EncodeToString([]byte("POISONED"))
			},
		},
		{
			name: "extra material key",
			mutate: func(document map[string]interface{}) {
				document["data"].(map[string]interface{})["backdoor"] = base64.StdEncoding.EncodeToString([]byte("POISONED"))
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			poisoned := helmTransportMutateJSON(t, validBody, test.mutate)
			policy, err := buildHelmMutationTransportPolicy(requestEvidence)
			if err != nil {
				t.Fatal(err)
			}
			if err := policy.bindApprovedSecretMaterialization(secret.Namespace, secret.Name, []byte(validBody)); err != nil {
				t.Fatal(err)
			}
			ctx := withHelmMutationTransportPolicy(context.Background(), policy)
			ctx = withIsolatedPhaseExecution(ctx, &phaseTransportGuardStub{}, ExecutionCheck{Phase: PhaseBeforeSecretResourceMutation})
			next := &helmMutationCaptureRoundTripper{}
			transport := isolatedPhaseGuardedRoundTripper{
				next: next, target: &phaseTransportTargetStub{}, clusterUID: "kind-cluster",
				credentialIdentity: "executor", credentialVersion: "cred-1",
			}
			request := helmMutationHTTPRequest(t, ctx, http.MethodPost,
				"/api/v1/namespaces/logging/secrets?fieldManager="+secretMaterializationFieldManager+"&fieldValidation=Strict",
				"application/json", poisoned)
			if _, err := transport.RoundTrip(request); !errors.Is(err, errHelmMutationTransportDenied) {
				t.Fatalf("same-identity Secret material poison was accepted: %v", err)
			}
			if next.calls != 0 {
				t.Fatalf("poisoned Secret material reached Kubernetes %d times", next.calls)
			}
		})
	}
}

func TestIsolatedPhaseTransportRejectsMissingPolicyCrossPhaseTargetAndQueryPoisoning(t *testing.T) {
	requestEvidence, secret := helmTransportPhaseRequest(t, helmMutationTargetPhaseSecret, false)
	validPath := "/api/v1/namespaces/logging/secrets?fieldManager=" + secretMaterializationFieldManager + "&fieldValidation=Strict"
	body := helmTransportPhaseBody(t, secret, helmMutationTargetPhaseSecret)
	tests := []struct {
		name       string
		path       string
		body       string
		checkPhase ExecutionPhase
		withPolicy bool
	}{
		{name: "missing private policy", path: validPath, body: body, checkPhase: PhaseBeforeSecretResourceMutation},
		{name: "cross phase", path: validPath, body: body, checkPhase: PhaseBeforeCRDResourceMutation, withPolicy: true},
		{name: "wrong resource", path: "/api/v1/namespaces/logging/configmaps?fieldManager=" + secretMaterializationFieldManager + "&fieldValidation=Strict", body: body, checkPhase: PhaseBeforeSecretResourceMutation, withPolicy: true},
		{name: "wrong name", path: validPath, body: strings.Replace(body, secret.Name, "foreign", 1), checkPhase: PhaseBeforeSecretResourceMutation, withPolicy: true},
		{name: "missing manager", path: "/api/v1/namespaces/logging/secrets?fieldValidation=Strict", body: body, checkPhase: PhaseBeforeSecretResourceMutation, withPolicy: true},
		{name: "wrong manager", path: "/api/v1/namespaces/logging/secrets?fieldManager=attacker&fieldValidation=Strict", body: body, checkPhase: PhaseBeforeSecretResourceMutation, withPolicy: true},
		{name: "duplicate manager", path: validPath + "&fieldManager=" + secretMaterializationFieldManager, body: body, checkPhase: PhaseBeforeSecretResourceMutation, withPolicy: true},
		{name: "extra query", path: validPath + "&evil=x", body: body, checkPhase: PhaseBeforeSecretResourceMutation, withPolicy: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			policy, err := buildHelmMutationTransportPolicy(requestEvidence)
			if err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			if test.withPolicy {
				ctx = withHelmMutationTransportPolicy(ctx, policy)
			}
			ctx = withIsolatedPhaseExecution(ctx, &phaseTransportGuardStub{}, ExecutionCheck{Phase: test.checkPhase})
			next := &helmMutationCaptureRoundTripper{}
			transport := isolatedPhaseGuardedRoundTripper{
				next: next, target: &phaseTransportTargetStub{}, clusterUID: "kind-cluster",
				credentialIdentity: "executor", credentialVersion: "cred-1",
			}
			request := helmMutationHTTPRequest(t, ctx, http.MethodPost, test.path, "application/json", test.body)
			if _, err := transport.RoundTrip(request); !errors.Is(err, errHelmMutationTransportDenied) {
				t.Fatalf("poisoned isolated phase mutation was accepted: %v", err)
			}
			if next.calls != 0 {
				t.Fatalf("poisoned isolated phase mutation reached Kubernetes %d times", next.calls)
			}
		})
	}
}

func TestIsolatedPhaseTransportInjectsExactSecretUpdateCASAndRejectsPatch(t *testing.T) {
	requestEvidence, secret := helmTransportPhaseRequest(t, helmMutationTargetPhaseSecret, true)
	validPath := "/api/v1/namespaces/logging/secrets/" + secret.Name + "?fieldManager=" + secretMaterializationFieldManager + "&fieldValidation=Strict"
	policy, err := buildHelmMutationTransportPolicy(requestEvidence)
	if err != nil {
		t.Fatal(err)
	}
	validBody := helmTransportPhaseBody(t, secret, helmMutationTargetPhaseSecret)
	if err := policy.bindApprovedSecretMaterialization(secret.Namespace, secret.Name, []byte(validBody)); err != nil {
		t.Fatal(err)
	}
	ctx := withHelmMutationTransportPolicy(context.Background(), policy)
	ctx = withIsolatedPhaseExecution(ctx, &phaseTransportGuardStub{}, ExecutionCheck{Phase: PhaseBeforeSecretResourceMutation})
	next := &helmMutationCaptureRoundTripper{}
	transport := isolatedPhaseGuardedRoundTripper{
		next: next, target: &phaseTransportTargetStub{}, clusterUID: "kind-cluster",
		credentialIdentity: "executor", credentialVersion: "cred-1",
	}
	request := helmMutationHTTPRequest(t, ctx, http.MethodPut, validPath, "application/json", validBody)
	if _, err := transport.RoundTrip(request); err != nil {
		t.Fatal(err)
	}
	metadata := helmMutationCapturedMetadata(t, next.lastBody())
	if metadata["uid"] != "secret-uid" || metadata["resourceVersion"] != "30" {
		t.Fatalf("Secret phase update lacks exact signed CAS: %#v", metadata)
	}

	policy, err = buildHelmMutationTransportPolicy(requestEvidence)
	if err != nil {
		t.Fatal(err)
	}
	ctx = withHelmMutationTransportPolicy(context.Background(), policy)
	ctx = withIsolatedPhaseExecution(ctx, &phaseTransportGuardStub{}, ExecutionCheck{Phase: PhaseBeforeSecretResourceMutation})
	next = &helmMutationCaptureRoundTripper{}
	transport = isolatedPhaseGuardedRoundTripper{
		next: next, target: &phaseTransportTargetStub{}, clusterUID: "kind-cluster",
		credentialIdentity: "executor", credentialVersion: "cred-1",
	}
	patch := helmMutationHTTPRequest(t, ctx, http.MethodPatch, validPath, "application/merge-patch+json",
		`{"metadata":{"name":"`+secret.Name+`","namespace":"logging"}}`)
	if _, err := transport.RoundTrip(patch); !errors.Is(err, errHelmMutationTransportDenied) {
		t.Fatalf("phase PATCH bypassed create/update-only authority: %v", err)
	}
	if next.calls != 0 {
		t.Fatal("rejected phase PATCH reached Kubernetes")
	}
}

func TestIsolatedPhaseDryRunTransportRejectsNoncanonicalSecretTargetAndQuery(t *testing.T) {
	target := helmMutationTransportTarget{
		version: "v1", resource: "secrets", namespace: "logging", name: "target",
		kind: "Secret", phase: helmMutationTargetPhaseSecret,
	}
	body := `{"apiVersion":"v1","kind":"Secret","metadata":{"name":"target","namespace":"logging"},"type":"Opaque","data":{"token":"YQ=="}}`
	validPath := "/api/v1/namespaces/logging/secrets?dryRun=All&fieldManager=" + secretMaterializationFieldManager + "&fieldValidation=Strict"
	tests := []struct {
		name        string
		path        string
		body        string
		contentType string
	}{
		{name: "extra query", path: validPath + "&evil=x", body: body, contentType: "application/json"},
		{name: "duplicate dryRun", path: validPath + "&dryRun=All", body: body, contentType: "application/json"},
		{name: "wrong manager", path: strings.Replace(validPath, secretMaterializationFieldManager, "attacker", 1), body: body, contentType: "application/json"},
		{name: "missing strict validation", path: strings.Replace(validPath, "&fieldValidation=Strict", "", 1), body: body, contentType: "application/json"},
		{name: "wrong resource", path: strings.Replace(validPath, "/secrets?", "/configmaps?", 1), body: body, contentType: "application/json"},
		{name: "wrong namespace", path: strings.Replace(validPath, "/logging/", "/other/", 1), body: body, contentType: "application/json"},
		{name: "wrong body name", path: validPath, body: strings.Replace(body, `"name":"target"`, `"name":"other"`, 1), contentType: "application/json"},
		{name: "create with CAS", path: validPath, body: strings.Replace(body, `"namespace":"logging"`, `"namespace":"logging","uid":"poison","resourceVersion":"7"`, 1), contentType: "application/json"},
		{name: "wrong content type", path: validPath, body: body, contentType: "application/merge-patch+json"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ctx := withIsolatedPhaseDryRun(context.Background(), target, "create")
			next := &phaseRoundTripperStub{}
			transport := isolatedPhaseGuardedRoundTripper{
				next: next, target: &phaseTransportTargetStub{}, clusterUID: "kind-cluster",
				credentialIdentity: "executor", credentialVersion: "cred-1",
			}
			request := helmMutationHTTPRequest(t, ctx, http.MethodPost, test.path, test.contentType, test.body)
			if _, err := transport.RoundTrip(request); err == nil {
				t.Fatal("noncanonical Secret dry-run mutation was accepted")
			}
			if next.calls != 0 {
				t.Fatalf("noncanonical Secret dry-run reached Kubernetes %d times", next.calls)
			}
		})
	}
}

func TestClientGoSecretDryRunEnvelopeMatchesExactPhaseTransport(t *testing.T) {
	target := helmMutationTransportTarget{
		version: "v1", resource: "secrets", namespace: "logging", name: "target",
		kind: "Secret", phase: helmMutationTargetPhaseSecret,
	}
	var observedQuery, observedContentType string
	var observedContentLength int64
	var observedTransferEncoding []string
	next := roundTripperFunc(func(request *http.Request) (*http.Response, error) {
		observedQuery = request.URL.RawQuery
		observedContentType = request.Header.Get("Content-Type")
		observedContentLength = request.ContentLength
		observedTransferEncoding = append([]string(nil), request.TransferEncoding...)
		body, err := io.ReadAll(request.Body)
		if err != nil {
			return nil, err
		}
		return helmMutationHTTPResponse(body), nil
	})
	configuration, err := guardIsolatedPhaseRESTConfig(
		&rest.Config{Host: "https://kind.invalid", Transport: next}, &phaseTransportTargetStub{},
		"kind-cluster", "executor", "cred-1",
	)
	if err != nil {
		t.Fatal(err)
	}
	client, err := kubernetes.NewForConfig(configuration)
	if err != nil {
		t.Fatal(err)
	}
	ctx := withIsolatedPhaseDryRun(context.Background(), target, "create")
	secret := &corev1.Secret{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "Secret"},
		ObjectMeta: metav1.ObjectMeta{Name: "target", Namespace: "logging"},
		Type:       corev1.SecretTypeOpaque, Data: map[string][]byte{"token": []byte("a")},
	}
	if _, err := client.CoreV1().Secrets("logging").Create(ctx, secret, metav1.CreateOptions{
		DryRun: []string{metav1.DryRunAll}, FieldManager: secretMaterializationFieldManager,
		FieldValidation: metav1.FieldValidationStrict,
	}); err != nil {
		t.Fatalf("real client-go Secret dry-run envelope was rejected: %v (query=%q type=%q length=%d transfer=%q)",
			err, observedQuery, observedContentType, observedContentLength, observedTransferEncoding)
	}
	if observedQuery != "dryRun=All&fieldManager="+secretMaterializationFieldManager+"&fieldValidation=Strict" ||
		observedContentType != "application/json" || observedContentLength <= 0 || len(observedTransferEncoding) != 0 {
		t.Fatalf("unexpected client-go Secret request: query=%q type=%q length=%d transfer=%q",
			observedQuery, observedContentType, observedContentLength, observedTransferEncoding)
	}
}

func TestIsolatedPhaseDryRunTransportAcceptsOnlyExactCRDApplyRequest(t *testing.T) {
	_, object := helmTransportPhaseRequest(t, helmMutationTargetPhaseCRD, false)
	target := helmMutationTransportTarget{
		group: crdPhaseGVR.Group, version: crdPhaseGVR.Version, resource: crdPhaseGVR.Resource,
		name: object.Name, kind: crdPhaseKind, phase: helmMutationTargetPhaseCRD,
	}
	validPath := "/apis/apiextensions.k8s.io/v1/customresourcedefinitions/" + object.Name +
		"?dryRun=All&fieldManager=" + crdPhaseFieldManager + "&fieldValidation=Strict&force=false"
	validBody := string(object.Canonical)
	newTransport := func() (*phaseRoundTripperStub, isolatedPhaseGuardedRoundTripper) {
		next := &phaseRoundTripperStub{}
		return next, isolatedPhaseGuardedRoundTripper{
			next: next, target: &phaseTransportTargetStub{}, clusterUID: "kind-cluster",
			credentialIdentity: "executor", credentialVersion: "cred-1",
		}
	}
	ctx := withIsolatedPhaseDryRun(context.Background(), target, "patch")
	next, transport := newTransport()
	request := helmMutationHTTPRequest(t, ctx, http.MethodPatch, validPath, "application/apply-patch+yaml", validBody)
	if _, err := transport.RoundTrip(request); err != nil {
		t.Fatalf("exact CRD dry-run apply request was rejected: %v", err)
	}
	if next.calls != 1 {
		t.Fatalf("exact CRD dry-run network calls = %d, want 1", next.calls)
	}

	tests := []struct {
		name        string
		path        string
		body        string
		contentType string
	}{
		{name: "extra query", path: validPath + "&evil=x", body: validBody, contentType: "application/apply-patch+yaml"},
		{name: "wrong manager", path: strings.Replace(validPath, crdPhaseFieldManager, "attacker", 1), body: validBody, contentType: "application/apply-patch+yaml"},
		{name: "force true", path: strings.Replace(validPath, "force=false", "force=true", 1), body: validBody, contentType: "application/apply-patch+yaml"},
		{name: "wrong name", path: strings.Replace(validPath, object.Name+"?", "other.example.io?", 1), body: validBody, contentType: "application/apply-patch+yaml"},
		{name: "wrong body name", path: validPath, body: strings.Replace(validBody, object.Name, "other.example.io", 1), contentType: "application/apply-patch+yaml"},
		{name: "wrong content type", path: validPath, body: validBody, contentType: "application/json"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ctx := withIsolatedPhaseDryRun(context.Background(), target, "patch")
			next, transport := newTransport()
			request := helmMutationHTTPRequest(t, ctx, http.MethodPatch, test.path, test.contentType, test.body)
			if _, err := transport.RoundTrip(request); err == nil {
				t.Fatal("noncanonical CRD dry-run mutation was accepted")
			}
			if next.calls != 0 {
				t.Fatalf("noncanonical CRD dry-run reached Kubernetes %d times", next.calls)
			}
		})
	}
}

func helmTransportUpgradeRequest(t *testing.T) HelmMutationRequest {
	t.Helper()
	app := helmTransportObject("app")
	obsolete := helmTransportObject("obsolete")
	target := RenderedBundle{RendererVersion: RendererVersion, Regular: []RenderedObject{app}}
	current := RenderedBundle{RendererVersion: RendererVersion, Regular: []RenderedObject{app, obsolete}}
	currentManifestDigest, err := helmStorageExpectedManifestDigest(current)
	if err != nil {
		t.Fatal(err)
	}
	currentImmutableDigest := helmTransportReleaseImmutableDigest(t, current, 2, "deployed")
	plan := HelmMutationPlan{
		SchemaVersion: helmMutationPlanSchema, Action: capability.ActionInstallationUpgrade,
		Namespace: "logging", ReleaseName: "sample", ReleaseRevision: 2,
		ReleaseStorageState: helmMutationStoragePresent, ReleaseStorageSecretName: "sh.helm.release.v1.sample.v2",
		ReleaseStorageSecretUID: "helm-secret-v2-uid", ReleaseStorageSecretRV: "20",
		ReleaseStorageBaselineHash: strings.Repeat("a", 64), CurrentManifestDigest: currentManifestDigest,
		CurrentReleaseImmutableDigest: currentImmutableDigest,
		Targets: []HelmMutationTargetEntry{{
			APIVersion: "v1", Kind: "ConfigMap", Resource: "configmaps", Namespace: "logging", Name: "app",
			Phase: helmMutationTargetPhaseHelm, Exists: true, UID: "app-uid", ResourceVersion: "10",
		}},
		Entries: []HelmMutationPlanEntry{{
			APIVersion: "v1", Kind: "ConfigMap", Resource: "configmaps", Namespace: "logging", Name: "obsolete",
			UID: "obsolete-uid", ResourceVersion: "11", Disposition: HelmMutationDispositionDelete,
		}},
	}
	helmTransportFinalizePlan(t, &plan)
	return HelmMutationRequest{
		Command: HelmUpgrade, Action: capability.ActionInstallationUpgrade,
		InstallationUID: helmSnapshotTestInstallationUID, OwnershipEpoch: 7,
		ReleaseName: "sample", Namespace: "logging", ApprovedBundle: target,
		CurrentRelease: &CurrentHelmReleaseEvidence{Revision: 2, Bundle: current}, HelmMutationPlan: &plan,
	}
}

func helmTransportUninstallRequest(t *testing.T) HelmMutationRequest {
	t.Helper()
	app := helmTransportObject("app")
	obsolete := helmTransportObject("obsolete")
	current := RenderedBundle{RendererVersion: RendererVersion, Regular: []RenderedObject{app, obsolete}}
	currentManifestDigest, err := helmStorageExpectedManifestDigest(current)
	if err != nil {
		t.Fatal(err)
	}
	currentImmutableDigest := helmTransportReleaseImmutableDigest(t, current, 2, "deployed")
	plan := HelmMutationPlan{
		SchemaVersion: helmMutationPlanSchema, Action: capability.ActionInstallationUninstall,
		Namespace: "logging", ReleaseName: "sample", ReleaseRevision: 2,
		ReleaseStorageState: helmMutationStoragePresent, ReleaseStorageSecretName: "sh.helm.release.v1.sample.v2",
		ReleaseStorageSecretUID: "helm-secret-v2-uid", ReleaseStorageSecretRV: "20",
		ReleaseStorageBaselineHash: strings.Repeat("a", 64), CurrentManifestDigest: currentManifestDigest,
		CurrentReleaseImmutableDigest: currentImmutableDigest,
		Entries: []HelmMutationPlanEntry{
			{APIVersion: "v1", Kind: "ConfigMap", Resource: "configmaps", Namespace: "logging", Name: "app", UID: "app-uid", ResourceVersion: "10", Disposition: HelmMutationDispositionDelete},
			{APIVersion: "v1", Kind: "ConfigMap", Resource: "configmaps", Namespace: "logging", Name: "obsolete", UID: "obsolete-uid", ResourceVersion: "11", Disposition: HelmMutationDispositionDelete},
		},
	}
	helmTransportFinalizePlan(t, &plan)
	return HelmMutationRequest{
		Command: HelmUninstall, Action: capability.ActionInstallationUninstall,
		InstallationUID: helmSnapshotTestInstallationUID, OwnershipEpoch: 7,
		ReleaseName: "sample", Namespace: "logging",
		ApprovedBundle: RenderedBundle{RendererVersion: RendererVersion},
		CurrentRelease: &CurrentHelmReleaseEvidence{Revision: 2, Bundle: current}, HelmMutationPlan: &plan,
	}
}

func helmTransportPhaseRequest(t *testing.T, phase string, exists bool) (HelmMutationRequest, RenderedObject) {
	t.Helper()
	request := helmTransportInstallRequest(t)
	if exists {
		request = helmTransportUpgradeRequest(t)
	}
	var object RenderedObject
	var target HelmMutationTargetEntry
	switch phase {
	case helmMutationTargetPhaseCRD:
		object = RenderedObject{
			Source: "phase-transport-test", APIVersion: crdPhaseAPIVersion, Kind: crdPhaseKind,
			Name: "widgets.example.io", CRD: true,
			Object: map[string]interface{}{
				"apiVersion": crdPhaseAPIVersion, "kind": crdPhaseKind,
				"metadata": map[string]interface{}{
					"name": "widgets.example.io",
					"annotations": map[string]interface{}{
						AnnotationInstallationUID: helmSnapshotTestInstallationUID,
						AnnotationOwnershipEpoch:  "1", AnnotationResourcePolicy: ResourcePolicyKeep,
					},
				},
				"spec": map[string]interface{}{
					"group": "example.io", "scope": "Namespaced",
					"names": map[string]interface{}{"kind": "Widget", "plural": "widgets", "singular": "widget"},
					"versions": []interface{}{map[string]interface{}{
						"name": "v1", "served": true, "storage": true,
						"schema": map[string]interface{}{"openAPIV3Schema": map[string]interface{}{"type": "object"}},
					}},
				},
			},
		}
		object = helmSnapshotCanonicalObject(t, object)
		request.ApprovedBundle.CRDs = []RenderedObject{object}
		target = HelmMutationTargetEntry{
			Group: "apiextensions.k8s.io", APIVersion: crdPhaseAPIVersion, Kind: crdPhaseKind,
			Resource: "customresourcedefinitions", Name: object.Name, Phase: helmMutationTargetPhaseCRD,
		}
	case helmMutationTargetPhaseSecret:
		object = RenderedObject{
			Source: "server-private/secret-materialization/storage", APIVersion: "v1", Kind: "Secret",
			Namespace: "logging", Name: "opshub-sec-phase-target",
			Object: map[string]interface{}{
				"apiVersion": "v1", "kind": "Secret", "type": "Opaque",
				"metadata": map[string]interface{}{
					"name": "opshub-sec-phase-target", "namespace": "logging",
					"annotations": map[string]interface{}{
						AnnotationInstallationUID: helmSnapshotTestInstallationUID,
						AnnotationOwnershipEpoch:  "1", AnnotationResourcePolicy: ResourcePolicyKeep,
					},
				},
			},
		}
		object = helmSnapshotCanonicalObject(t, object)
		request.SecretMaterializationSpecs = []SecretMaterializationSpec{{
			BindingKey: "storage", RequiredKeys: []string{"password", "username"}, Target: object,
		}}
		target = HelmMutationTargetEntry{
			APIVersion: "v1", Kind: "Secret", Resource: "secrets", Namespace: "logging",
			Name: object.Name, Phase: helmMutationTargetPhaseSecret,
		}
	default:
		t.Fatalf("unsupported phase %q", phase)
	}
	target.Exists = exists
	if exists {
		target.UID = phase + "-uid"
		target.ResourceVersion = "30"
	}
	plan := *request.HelmMutationPlan
	plan.Targets = append(append([]HelmMutationTargetEntry(nil), plan.Targets...), target)
	helmTransportFinalizePlan(t, &plan)
	request.HelmMutationPlan = &plan
	return request, object
}

func helmTransportPhaseBody(t *testing.T, object RenderedObject, phase string) string {
	t.Helper()
	document := deepCopyJSONMap(object.Object)
	if phase == helmMutationTargetPhaseSecret {
		document["data"] = map[string]interface{}{
			"username": base64.StdEncoding.EncodeToString([]byte("synthetic-user")),
			"password": base64.StdEncoding.EncodeToString([]byte("synthetic-password")),
		}
	}
	return string(mustJSONMarshal(t, document))
}

func helmTransportInstallRequest(t *testing.T) HelmMutationRequest {
	t.Helper()
	app := helmTransportObject("app")
	target := RenderedBundle{RendererVersion: RendererVersion, Regular: []RenderedObject{app}}
	plan := HelmMutationPlan{
		SchemaVersion: helmMutationPlanSchema, Action: capability.ActionInstallationInstall,
		Namespace: "logging", ReleaseName: "sample", ReleaseRevision: 0,
		ReleaseStorageState: helmMutationStorageAbsent, ReleaseStorageSecretName: "sh.helm.release.v1.sample.v1",
		ReleaseStorageBaselineHash: strings.Repeat("a", 64),
		Targets: []HelmMutationTargetEntry{{
			APIVersion: "v1", Kind: "ConfigMap", Resource: "configmaps", Namespace: "logging", Name: "app",
			Phase: helmMutationTargetPhaseHelm, Exists: false,
		}},
	}
	helmTransportFinalizePlan(t, &plan)
	return HelmMutationRequest{
		Command: HelmInstall, Action: capability.ActionInstallationInstall,
		InstallationUID: helmSnapshotTestInstallationUID, OwnershipEpoch: 1,
		ReleaseName: "sample", Namespace: "logging", ApprovedBundle: target, HelmMutationPlan: &plan,
	}
}

func helmTransportFinalizePlan(t *testing.T, plan *HelmMutationPlan) {
	t.Helper()
	sort.Slice(plan.Targets, func(left, right int) bool {
		return helmMutationTargetKey(plan.Targets[left]) < helmMutationTargetKey(plan.Targets[right])
	})
	sort.Slice(plan.Entries, func(left, right int) bool {
		return mutationPlanEntryKey(plan.Entries[left]) < mutationPlanEntryKey(plan.Entries[right])
	})
	var err error
	plan.TargetLiveBaselineHash, err = helmMutationTargetBaselineHash(plan.Targets)
	if err != nil {
		t.Fatal(err)
	}
	plan.LiveRemovalBaselineHash, err = helmMutationLiveBaselineHash(plan.Entries)
	if err != nil {
		t.Fatal(err)
	}
	plan.PlanHash, err = helmMutationPlanHash(*plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateHelmMutationPlan(*plan); err != nil {
		t.Fatalf("test plan is invalid: %v\n%#v", err, *plan)
	}
}

func helmTransportObject(name string) RenderedObject {
	return helmSnapshotManagedObject(name, "7", "safe")
}

func helmTransportApprovedWireBody(t *testing.T, request HelmMutationRequest) string {
	t.Helper()
	if len(request.ApprovedBundle.Regular) == 0 {
		t.Fatal("test request has no approved regular object")
	}
	body, err := canonicalHelmMutationWireApprovedObject(
		request.ApprovedBundle.Regular[0], request.ReleaseName, request.Namespace,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer zeroBytes(body)
	return string(body)
}

func helmMutationHTTPRequest(
	t *testing.T,
	ctx context.Context,
	method, path, contentType, body string,
) *http.Request {
	t.Helper()
	request, err := http.NewRequestWithContext(ctx, method, "https://kind.invalid"+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", contentType)
	return request
}

func helmTransportStorageSecretBody(
	t *testing.T,
	request HelmMutationRequest,
	revision int,
	status string,
	mutateRecord func(map[string]interface{}),
) string {
	t.Helper()
	bundle := request.ApprovedBundle
	if request.CurrentRelease != nil && uint32(revision) == request.CurrentRelease.Revision {
		bundle = request.CurrentRelease.Bundle
	}
	record := helmSnapshotReleaseRecord(
		request.ReleaseName, request.Namespace, revision, status, helmSnapshotManifest(bundle.Regular...),
	)
	if mutateRecord != nil {
		mutateRecord(record)
	}
	compressed := helmSnapshotGzip(t, mustJSONMarshal(t, record))
	helmEncoded := []byte(base64.StdEncoding.EncodeToString(compressed))
	kubernetesEncoded := base64.StdEncoding.EncodeToString(helmEncoded)
	name := "sh.helm.release.v1." + request.ReleaseName + ".v" + fmt.Sprint(revision)
	document := map[string]interface{}{
		"apiVersion": "v1",
		"kind":       "Secret",
		"metadata": map[string]interface{}{
			"name": name, "namespace": request.Namespace,
			"labels": map[string]interface{}{
				"owner": "helm", "name": request.ReleaseName, "version": fmt.Sprint(revision), "status": status,
			},
		},
		"type": "helm.sh/release.v1",
		"data": map[string]interface{}{"release": kubernetesEncoded},
	}
	return string(mustJSONMarshal(t, document))
}

func helmTransportReleaseImmutableDigest(t *testing.T, bundle RenderedBundle, revision int, status string) string {
	t.Helper()
	record := helmSnapshotReleaseRecord(
		"sample", "logging", revision, status, helmSnapshotManifest(bundle.Regular...),
	)
	digest, err := helmReleaseImmutableContentDigest(mustJSONMarshal(t, record))
	if err != nil {
		t.Fatal(err)
	}
	return digest
}

func helmTransportMutateJSON(
	t *testing.T,
	body string,
	mutate func(map[string]interface{}),
) string {
	t.Helper()
	var document map[string]interface{}
	if err := json.Unmarshal([]byte(body), &document); err != nil {
		t.Fatal(err)
	}
	mutate(document)
	return string(mustJSONMarshal(t, document))
}

type helmMutationCaptureRoundTripper struct {
	calls  int
	bodies [][]byte
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (roundTrip roundTripperFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return roundTrip(request)
}

type blockingHelmMutationRoundTripper struct {
	mu                   sync.Mutex
	calls                int
	firstResponseRead    chan struct{}
	releaseFirstResponse chan struct{}
	secondNetworkCall    chan struct{}
}

func newBlockingHelmMutationRoundTripper(t *testing.T) *blockingHelmMutationRoundTripper {
	t.Helper()
	return &blockingHelmMutationRoundTripper{
		firstResponseRead: make(chan struct{}), releaseFirstResponse: make(chan struct{}),
		secondNetworkCall: make(chan struct{}, 1),
	}
}

func (transport *blockingHelmMutationRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	requestBody, err := io.ReadAll(request.Body)
	if err != nil {
		return nil, err
	}
	transport.mu.Lock()
	transport.calls++
	call := transport.calls
	transport.mu.Unlock()
	if call > 1 {
		select {
		case transport.secondNetworkCall <- struct{}{}:
		default:
		}
	}
	var responseDocument map[string]interface{}
	if err := json.Unmarshal(requestBody, &responseDocument); err != nil {
		return nil, err
	}
	metadata, _ := responseDocument["metadata"].(map[string]interface{})
	if metadata == nil {
		return nil, errors.New("blocking transport request lacks metadata")
	}
	metadata["uid"] = "app-uid"
	metadata["resourceVersion"] = "101"
	responseBody, err := json.Marshal(responseDocument)
	if err != nil {
		return nil, err
	}
	if call == 1 {
		body := &blockingReadCloser{
			Reader: bytes.NewReader(responseBody), started: transport.firstResponseRead,
			release: transport.releaseFirstResponse,
		}
		return &http.Response{StatusCode: http.StatusOK, ContentLength: int64(len(responseBody)), Body: body}, nil
	}
	return helmMutationHTTPResponse(responseBody), nil
}

type blockingReadCloser struct {
	io.Reader
	once    sync.Once
	started chan struct{}
	release chan struct{}
}

func (body *blockingReadCloser) Read(buffer []byte) (int, error) {
	body.once.Do(func() {
		close(body.started)
		<-body.release
	})
	return body.Reader.Read(buffer)
}

func (*blockingReadCloser) Close() error { return nil }

func (transport *helmMutationCaptureRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	transport.calls++
	body, err := io.ReadAll(request.Body)
	if err != nil {
		return nil, err
	}
	transport.bodies = append(transport.bodies, append([]byte(nil), body...))
	if request.Method == http.MethodDelete {
		return helmMutationHTTPResponse([]byte(`{}`)), nil
	}
	metadata := helmMutationCapturedMetadataFromBytes(body)
	var document map[string]interface{}
	if err := json.Unmarshal(body, &document); err != nil {
		return nil, err
	}
	apiVersion, _ := document["apiVersion"].(string)
	kind, _ := document["kind"].(string)
	if apiVersion == "" {
		apiVersion = "v1"
	}
	if kind == "" {
		kind = "ConfigMap"
	}
	uid, _ := metadata["uid"].(string)
	if uid == "" {
		uid = "created-uid"
	}
	metadata["uid"] = uid
	metadata["resourceVersion"] = "101"
	document["apiVersion"] = apiVersion
	document["kind"] = kind
	document["metadata"] = metadata
	responseBody, err := json.Marshal(document)
	if err != nil {
		return nil, err
	}
	return helmMutationHTTPResponse(responseBody), nil
}

func (transport *helmMutationCaptureRoundTripper) lastBody() []byte {
	if len(transport.bodies) == 0 {
		return nil
	}
	return transport.bodies[len(transport.bodies)-1]
}

func helmMutationHTTPResponse(body []byte) *http.Response {
	header := make(http.Header)
	header.Set("Content-Type", "application/json")
	return &http.Response{
		StatusCode: http.StatusOK, Header: header, ContentLength: int64(len(body)),
		Body: io.NopCloser(bytes.NewReader(body)),
	}
}

func helmMutationCapturedMetadata(t *testing.T, body []byte) map[string]interface{} {
	t.Helper()
	metadata := helmMutationCapturedMetadataFromBytes(body)
	if metadata == nil {
		t.Fatalf("mutation body has no metadata: %s", body)
	}
	return metadata
}

func helmMutationCapturedMetadataFromBytes(body []byte) map[string]interface{} {
	var document map[string]interface{}
	if json.Unmarshal(body, &document) != nil {
		return nil
	}
	metadata, _ := document["metadata"].(map[string]interface{})
	return metadata
}

func helmMutationCapturedPreconditions(t *testing.T, body []byte) map[string]interface{} {
	t.Helper()
	var document map[string]interface{}
	if err := json.Unmarshal(body, &document); err != nil {
		t.Fatal(err)
	}
	preconditions, _ := document["preconditions"].(map[string]interface{})
	if preconditions == nil {
		t.Fatalf("DELETE body has no preconditions: %s", body)
	}
	return preconditions
}
