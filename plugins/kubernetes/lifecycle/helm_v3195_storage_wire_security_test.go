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
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	helmrelease "helm.sh/helm/v3/pkg/release"
	helmdriver "helm.sh/helm/v3/pkg/storage/driver"
	helmtime "helm.sh/helm/v3/pkg/time"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// TestHelmV3195SecretDriverWireEnvelopeMatchesExactPolicy exercises the actual
// Helm v3.19.5 Secret driver and client-go serializer. It deliberately does
// not hand-craft either the outer Kubernetes Secret or the inner Release JSON.
func TestHelmV3195SecretDriverWireEnvelopeMatchesExactPolicy(t *testing.T) {
	archive := testChartArchive(t, map[string]string{
		"Chart.yaml":          "apiVersion: v2\nname: storage-wire\nversion: 1.0.0\n",
		"values.yaml":         "mode: safe\n",
		"templates/NOTES.txt": "release={{ .Release.Name }} revision={{ .Release.Revision }} upgrade={{ .Release.IsUpgrade }} mode={{ .Values.mode }}\n",
	})
	requestEvidence := helmTransportInstallRequest(t)
	requestEvidence.ChartArchive = archive
	requestEvidence.Values = map[string]interface{}{"mode": "safe"}
	policy, err := buildHelmMutationTransportPolicy(requestEvidence)
	if err != nil {
		t.Fatal(err)
	}

	loaded, err := loader.LoadArchive(bytes.NewReader(archive))
	if err != nil {
		t.Fatal(err)
	}
	if err := chartutil.ProcessDependenciesWithMerge(loaded, requestEvidence.Values); err != nil {
		t.Fatal(err)
	}
	notes, err := renderHelmStorageExpectedNotes(loaded, requestEvidence, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	deployedAt := helmtime.Unix(1_700_000_000, 0)
	record := &helmrelease.Release{
		Name: requestEvidence.ReleaseName, Namespace: requestEvidence.Namespace, Version: 1,
		Chart: loaded, Config: requestEvidence.Values,
		Manifest: helmSnapshotManifest(requestEvidence.ApprovedBundle.Regular...),
		Info: &helmrelease.Info{
			FirstDeployed: deployedAt, LastDeployed: deployedAt,
			Status: helmrelease.StatusPendingInstall, Description: "Initial install underway", Notes: notes,
		},
	}
	downstream := &helmV3195APIServerRoundTripper{}
	exact := guardedRoundTripper{next: downstream, guard: func(*http.Request) error { return nil }, policy: policy}
	spy := &helmV3195StorageWireSpy{next: exact}
	client, err := kubernetes.NewForConfig(&rest.Config{
		Host: "https://kind.invalid", Transport: spy,
		ContentConfig: rest.ContentConfig{ContentType: "application/json", AcceptContentTypes: "application/json"},
	})
	if err != nil {
		t.Fatal(err)
	}
	storage := helmdriver.NewSecrets(client.CoreV1().Secrets(requestEvidence.Namespace))
	key := "sh.helm.release.v1.sample.v1"
	if err := storage.Create(key, record); err != nil {
		t.Fatalf("actual Helm v3.19.5 storage create rejected (%s): %v", helmV3195StorageWireSummary(spy.lastBody()), err)
	}
	record.Info.Status = helmrelease.StatusDeployed
	record.Info.Description = "Install complete"
	if err := storage.Update(key, record); err != nil {
		t.Fatalf("actual Helm v3.19.5 storage update rejected (%s): %v", helmV3195StorageWireSummary(spy.lastBody()), err)
	}

	if len(spy.requests) != 2 || downstream.calls != 2 {
		t.Fatalf("storage wire calls before/after policy = %d/%d, want 2/2", len(spy.requests), downstream.calls)
	}
	helmV3195AssertStorageWire(t, spy.requests[0], http.MethodPost, "pending-install", "createdAt")
	helmV3195AssertStorageWire(t, spy.requests[1], http.MethodPut, "deployed", "modifiedAt")
}

func TestHelmV3195ExactPolicyRejectsPoisonedAPIServerStorageMetadata(t *testing.T) {
	for _, test := range []struct {
		name   string
		mutate func(map[string]interface{})
	}{
		{name: "invalid creation timestamp", mutate: func(document map[string]interface{}) {
			document["metadata"].(map[string]interface{})["creationTimestamp"] = "not-a-time"
		}},
		{name: "annotation", mutate: func(document map[string]interface{}) {
			document["metadata"].(map[string]interface{})["annotations"] = map[string]interface{}{"security.example.io/poison": "true"}
		}},
		{name: "finalizer", mutate: func(document map[string]interface{}) {
			document["metadata"].(map[string]interface{})["finalizers"] = []interface{}{"security.example.io/poison"}
		}},
		{name: "owner reference", mutate: func(document map[string]interface{}) {
			document["metadata"].(map[string]interface{})["ownerReferences"] = []interface{}{map[string]interface{}{
				"apiVersion": "v1", "kind": "Pod", "name": "poison", "uid": "poison-uid",
			}}
		}},
		{name: "managed fields", mutate: func(document map[string]interface{}) {
			document["metadata"].(map[string]interface{})["managedFields"] = []interface{}{map[string]interface{}{"manager": "poison"}}
		}},
		{name: "empty managed fields", mutate: func(document map[string]interface{}) {
			document["metadata"].(map[string]interface{})["managedFields"] = []interface{}{}
		}},
		{name: "too many managed fields", mutate: func(document map[string]interface{}) {
			entries := make([]interface{}, 33)
			for index := range entries {
				entries[index] = helmV3195ValidManagedFieldsEntry()
			}
			document["metadata"].(map[string]interface{})["managedFields"] = entries
		}},
		{name: "managed fields unknown key", mutate: func(document map[string]interface{}) {
			entry := helmV3195ValidManagedFieldsEntry()
			entry["poison"] = true
			document["metadata"].(map[string]interface{})["managedFields"] = []interface{}{entry}
		}},
		{name: "managed fields unsafe manager", mutate: func(document map[string]interface{}) {
			entry := helmV3195ValidManagedFieldsEntry()
			entry["manager"] = "poison\nmanager"
			document["metadata"].(map[string]interface{})["managedFields"] = []interface{}{entry}
		}},
		{name: "managed fields operation", mutate: func(document map[string]interface{}) {
			entry := helmV3195ValidManagedFieldsEntry()
			entry["operation"] = "Delete"
			document["metadata"].(map[string]interface{})["managedFields"] = []interface{}{entry}
		}},
		{name: "managed fields API version", mutate: func(document map[string]interface{}) {
			entry := helmV3195ValidManagedFieldsEntry()
			entry["apiVersion"] = "../../v1"
			document["metadata"].(map[string]interface{})["managedFields"] = []interface{}{entry}
		}},
		{name: "managed fields timestamp", mutate: func(document map[string]interface{}) {
			entry := helmV3195ValidManagedFieldsEntry()
			entry["time"] = "not-a-time"
			document["metadata"].(map[string]interface{})["managedFields"] = []interface{}{entry}
		}},
		{name: "managed fields type", mutate: func(document map[string]interface{}) {
			entry := helmV3195ValidManagedFieldsEntry()
			entry["fieldsType"] = "FieldsV2"
			document["metadata"].(map[string]interface{})["managedFields"] = []interface{}{entry}
		}},
		{name: "managed fields payload", mutate: func(document map[string]interface{}) {
			entry := helmV3195ValidManagedFieldsEntry()
			entry["fieldsV1"] = "poison"
			document["metadata"].(map[string]interface{})["managedFields"] = []interface{}{entry}
		}},
		{name: "managed fields depth", mutate: func(document map[string]interface{}) {
			entry := helmV3195ValidManagedFieldsEntry()
			deepest := map[string]interface{}{}
			entry["fieldsV1"] = deepest
			for depth := 0; depth < 70; depth++ {
				next := map[string]interface{}{}
				deepest["f:next"] = next
				deepest = next
			}
			document["metadata"].(map[string]interface{})["managedFields"] = []interface{}{entry}
		}},
		{name: "managed fields subresource", mutate: func(document map[string]interface{}) {
			entry := helmV3195ValidManagedFieldsEntry()
			entry["subresource"] = "scale"
			document["metadata"].(map[string]interface{})["managedFields"] = []interface{}{entry}
		}},
		{name: "unknown metadata", mutate: func(document map[string]interface{}) {
			document["metadata"].(map[string]interface{})["generation"] = float64(1)
		}},
		{name: "unknown outer field", mutate: func(document map[string]interface{}) {
			document["immutable"] = true
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			requestEvidence := helmTransportInstallRequest(t)
			policy, err := buildHelmMutationTransportPolicy(requestEvidence)
			if err != nil {
				t.Fatal(err)
			}
			server := &helmV3195APIServerRoundTripper{mutate: test.mutate}
			transport := guardedRoundTripper{
				next: server, guard: func(*http.Request) error { return nil }, policy: policy,
			}
			body := helmTransportStorageSecretBody(t, requestEvidence, 1, "pending-install", nil)
			request := helmMutationHTTPRequest(t, context.Background(), http.MethodPost,
				"/api/v1/namespaces/logging/secrets", "application/json", body)
			if _, err := transport.RoundTrip(request); !errors.Is(err, errHelmMutationTransportDenied) {
				t.Fatalf("poisoned API-server storage response metadata was accepted: %v", err)
			}
			if server.calls != 1 {
				t.Fatalf("request did not reach the modeled API server exactly once: %d", server.calls)
			}
		})
	}
}

func TestHelmV3195ExactPolicyAcceptsBoundedAPIServerManagedFieldsButRejectsThemOnRequest(t *testing.T) {
	requestEvidence := helmTransportInstallRequest(t)
	newPolicy := func(t *testing.T) *helmMutationTransportPolicy {
		t.Helper()
		policy, err := buildHelmMutationTransportPolicy(requestEvidence)
		if err != nil {
			t.Fatal(err)
		}
		return policy
	}
	validManagedFields := []interface{}{helmV3195ValidManagedFieldsEntry()}

	t.Run("response", func(t *testing.T) {
		server := &helmV3195APIServerRoundTripper{mutate: func(document map[string]interface{}) {
			document["metadata"].(map[string]interface{})["managedFields"] = validManagedFields
		}}
		transport := guardedRoundTripper{
			next: server, guard: func(*http.Request) error { return nil }, policy: newPolicy(t),
		}
		body := helmTransportStorageSecretBody(t, requestEvidence, 1, "pending-install", nil)
		request := helmMutationHTTPRequest(t, context.Background(), http.MethodPost,
			"/api/v1/namespaces/logging/secrets", "application/json", body)
		response, err := transport.RoundTrip(request)
		if err != nil {
			t.Fatalf("bounded API-server managedFields were rejected: %v", err)
		}
		if response == nil || response.Body == nil || server.calls != 1 {
			t.Fatalf("successful response evidence is incomplete: response=%v calls=%d", response, server.calls)
		}
		_ = response.Body.Close()
	})

	t.Run("request", func(t *testing.T) {
		server := &helmV3195APIServerRoundTripper{}
		transport := guardedRoundTripper{
			next: server, guard: func(*http.Request) error { return nil }, policy: newPolicy(t),
		}
		body := helmTransportMutateJSON(t,
			helmTransportStorageSecretBody(t, requestEvidence, 1, "pending-install", nil),
			func(document map[string]interface{}) {
				document["metadata"].(map[string]interface{})["managedFields"] = validManagedFields
			},
		)
		request := helmMutationHTTPRequest(t, context.Background(), http.MethodPost,
			"/api/v1/namespaces/logging/secrets", "application/json", body)
		if _, err := transport.RoundTrip(request); !errors.Is(err, errHelmMutationTransportDenied) {
			t.Fatalf("client-supplied managedFields reached the API server: %v", err)
		}
		if server.calls != 0 {
			t.Fatalf("client-supplied managedFields reached the API server %d times", server.calls)
		}
	})
}

func helmV3195ValidManagedFieldsEntry() map[string]interface{} {
	return map[string]interface{}{
		"manager":    "helm",
		"operation":  "Update",
		"apiVersion": "v1",
		"time":       "2026-09-06T06:00:00Z",
		"fieldsType": "FieldsV1",
		"fieldsV1": map[string]interface{}{
			"f:data": map[string]interface{}{`f:release`: map[string]interface{}{}},
		},
	}
}

func TestHelmV3195SystemLabelFilteringDriverNormalizesSystemLabelsAndRejectsCustomLabels(t *testing.T) {
	memory := helmdriver.NewMemory()
	storage := &systemLabelFilteringHelmDriver{next: memory}
	key := "sh.helm.release.v1.sample.v1"
	record := &helmrelease.Release{
		Name: "sample", Namespace: "logging", Version: 1,
		Info: &helmrelease.Info{Status: helmrelease.StatusDeployed},
		Labels: map[string]string{
			"name": "sample", "owner": "helm", "status": "deployed", "version": "1", "modifiedAt": "1700000000",
		},
	}
	if err := storage.Create(key, record); err != nil {
		t.Fatalf("system labels should be normalized at Create: %v", err)
	}
	if record.Labels != nil {
		t.Fatalf("system labels survived the write boundary: %#v", record.Labels)
	}
	read, err := storage.Get(key)
	if err != nil || read.Labels != nil {
		t.Fatalf("normalized release read = %#v, err=%v", read, err)
	}

	poisonKey := "sh.helm.release.v1.sample.v2"
	poison := &helmrelease.Release{
		Name: "sample", Namespace: "logging", Version: 2,
		Info:   &helmrelease.Info{Status: helmrelease.StatusDeployed},
		Labels: map[string]string{"name": "sample", "security.example.io/poison": "true"},
	}
	if err := memory.Create(poisonKey, poison); err != nil {
		t.Fatal(err)
	}
	if _, err := storage.Get(poisonKey); !errors.Is(err, errHelmMutationTransportDenied) {
		t.Fatalf("custom label from Helm storage Get was accepted: %v", err)
	}
	if _, err := storage.Query(map[string]string{"name": "sample", "owner": "helm"}); !errors.Is(err, errHelmMutationTransportDenied) {
		t.Fatalf("custom label from Helm storage Query was accepted: %v", err)
	}
	if err := storage.Update(poisonKey, poison); !errors.Is(err, errHelmMutationTransportDenied) {
		t.Fatalf("custom label at Helm storage Update was accepted: %v", err)
	}
}

type helmV3195StorageWireRequest struct {
	method        string
	path          string
	rawQuery      string
	contentType   string
	contentLength int64
	body          []byte
}

// helmV3195APIServerRoundTripper models only metadata which a real Kubernetes
// API server adds to a successful Secret create/update response. Request and
// response metadata intentionally have distinct closed sets.
type helmV3195APIServerRoundTripper struct {
	calls  int
	mutate func(map[string]interface{})
}

func (server *helmV3195APIServerRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	server.calls++
	body, err := io.ReadAll(request.Body)
	if err != nil {
		return nil, err
	}
	var document map[string]interface{}
	if err := json.Unmarshal(body, &document); err != nil {
		return nil, err
	}
	metadata, ok := document["metadata"].(map[string]interface{})
	if !ok {
		return nil, errors.New("storage request has no metadata")
	}
	if metadata["uid"] == nil || metadata["uid"] == "" {
		metadata["uid"] = "server-storage-uid"
	}
	metadata["resourceVersion"] = fmt.Sprint(100 + server.calls)
	metadata["creationTimestamp"] = "2026-09-06T06:00:00Z"
	if server.mutate != nil {
		server.mutate(document)
	}
	responseBody, err := json.Marshal(document)
	zeroBytes(body)
	if err != nil {
		return nil, err
	}
	return helmMutationHTTPResponse(responseBody), nil
}

type helmV3195StorageWireSpy struct {
	next     http.RoundTripper
	requests []helmV3195StorageWireRequest
}

func (spy *helmV3195StorageWireSpy) RoundTrip(request *http.Request) (*http.Response, error) {
	body, err := io.ReadAll(request.Body)
	if err != nil {
		return nil, err
	}
	request.Body = io.NopCloser(bytes.NewReader(body))
	spy.requests = append(spy.requests, helmV3195StorageWireRequest{
		method: request.Method, path: request.URL.Path, rawQuery: request.URL.RawQuery,
		contentType: request.Header.Get("Content-Type"), contentLength: request.ContentLength,
		body: append([]byte(nil), body...),
	})
	return spy.next.RoundTrip(request)
}

func (spy *helmV3195StorageWireSpy) lastBody() []byte {
	if spy == nil || len(spy.requests) == 0 {
		return nil
	}
	return spy.requests[len(spy.requests)-1].body
}

func helmV3195AssertStorageWire(
	t *testing.T,
	request helmV3195StorageWireRequest,
	method, status, timestampLabel string,
) {
	t.Helper()
	if request.method != method || request.rawQuery != "" || request.contentType != "application/json" ||
		request.contentLength != int64(len(request.body)) {
		t.Fatalf("unexpected real storage request envelope: method=%q path=%q query=%q type=%q length=%d/%d",
			request.method, request.path, request.rawQuery, request.contentType, request.contentLength, len(request.body))
	}
	var document map[string]json.RawMessage
	if err := json.Unmarshal(request.body, &document); err != nil {
		t.Fatal(err)
	}
	if keys := helmV3195SortedRawKeys(document); fmt.Sprint(keys) != "[apiVersion data kind metadata type]" {
		t.Fatalf("real storage top-level keys = %v", keys)
	}
	var metadata map[string]json.RawMessage
	if err := json.Unmarshal(document["metadata"], &metadata); err != nil {
		t.Fatal(err)
	}
	if keys := helmV3195SortedRawKeys(metadata); fmt.Sprint(keys) != "[labels name]" {
		t.Fatalf("real pre-policy storage metadata keys = %v", keys)
	}
	var labels map[string]string
	if err := json.Unmarshal(metadata["labels"], &labels); err != nil {
		t.Fatal(err)
	}
	wantLabels := []string{"name", "owner", "status", "version", timestampLabel}
	sort.Strings(wantLabels)
	actualLabels := make([]string, 0, len(labels))
	for key := range labels {
		actualLabels = append(actualLabels, key)
	}
	sort.Strings(actualLabels)
	if fmt.Sprint(actualLabels) != fmt.Sprint(wantLabels) || labels["status"] != status {
		t.Fatalf("real storage label keys/status = %v/%q, want %v/%q", actualLabels, labels["status"], wantLabels, status)
	}
	releaseJSON, err := helmV3195DecodeStorageReleaseJSON(document["data"])
	if err != nil {
		t.Fatal(err)
	}
	defer zeroBytes(releaseJSON)
	var releaseDocument map[string]json.RawMessage
	if err := json.Unmarshal(releaseJSON, &releaseDocument); err != nil {
		t.Fatal(err)
	}
	if keys := helmV3195SortedRawKeys(releaseDocument); fmt.Sprint(keys) != "[chart config info manifest name namespace version]" {
		t.Fatalf("real Helm Release keys = %v", keys)
	}
	var info map[string]json.RawMessage
	if err := json.Unmarshal(releaseDocument["info"], &info); err != nil {
		t.Fatal(err)
	}
	if keys := helmV3195SortedRawKeys(info); fmt.Sprint(keys) != "[deleted description first_deployed last_deployed notes status]" {
		t.Fatalf("real Helm Info keys = %v", keys)
	}
	var chart map[string]json.RawMessage
	if err := json.Unmarshal(releaseDocument["chart"], &chart); err != nil {
		t.Fatal(err)
	}
	if keys := helmV3195SortedRawKeys(chart); fmt.Sprint(keys) != "[files lock metadata schema templates values]" {
		t.Fatalf("real Helm Chart keys = %v", keys)
	}
}

func helmV3195DecodeStorageReleaseJSON(rawData json.RawMessage) ([]byte, error) {
	var data map[string]json.RawMessage
	if json.Unmarshal(rawData, &data) != nil || len(data) != 1 {
		return nil, errors.New("invalid Helm storage data envelope")
	}
	kubernetesEncoded, err := decodeJSONStringBytes(data["release"], defaultMaximumHelmReleaseEncodedBytes)
	if err != nil {
		return nil, err
	}
	defer zeroBytes(kubernetesEncoded)
	helmEncoded, err := base64.StdEncoding.DecodeString(string(kubernetesEncoded))
	if err != nil {
		return nil, err
	}
	defer zeroBytes(helmEncoded)
	compressed, err := base64.StdEncoding.DecodeString(string(helmEncoded))
	if err != nil {
		return nil, err
	}
	defer zeroBytes(compressed)
	return gunzipHelmReleaseBounded(compressed, defaultMaximumHelmReleaseUncompressedBytes)
}

func helmV3195SortedRawKeys(document map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(document))
	for key := range document {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func helmV3195StorageWireSummary(body []byte) string {
	var document map[string]json.RawMessage
	if json.Unmarshal(body, &document) != nil {
		return "unparseable outer body"
	}
	var metadata map[string]json.RawMessage
	_ = json.Unmarshal(document["metadata"], &metadata)
	var labels map[string]string
	_ = json.Unmarshal(metadata["labels"], &labels)
	return fmt.Sprintf("outer=%v metadata=%v labels=%v", helmV3195SortedRawKeys(document),
		helmV3195SortedRawKeys(metadata), helmV3195SortedStringKeys(labels))
}

func helmV3195SortedStringKeys(document map[string]string) []string {
	keys := make([]string, 0, len(document))
	for key := range document {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
