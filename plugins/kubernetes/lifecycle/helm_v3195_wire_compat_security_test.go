// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package lifecycle

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

// Helm action v3.19.5 calls setMetadataVisitor before kube.Client.Create or
// Update.  Those three ownership entries are deterministic wire metadata, but
// they are not written back into release.Manifest/ApprovedBundle.
func TestHelmV3195ActionOwnershipMetadataIsExactlyBoundAtTransport(t *testing.T) {
	requestEvidence := helmTransportInstallRequest(t)
	body := helmV3195ActionWireObject(t, requestEvidence, "sample", "logging")
	policy, err := buildHelmMutationTransportPolicy(requestEvidence)
	if err != nil {
		t.Fatal(err)
	}
	next := &helmMutationCaptureRoundTripper{}
	transport := guardedRoundTripper{next: next, guard: func(*http.Request) error { return nil }, policy: policy}
	request := helmMutationHTTPRequest(t, context.Background(), http.MethodPost,
		"/api/v1/namespaces/logging/configmaps?fieldManager=opshub-helm", "application/json", body)
	if _, err := transport.RoundTrip(request); err != nil {
		t.Fatalf("deterministic Helm v3.19.5 action ownership metadata was rejected: %v", err)
	}
	if next.calls != 1 {
		t.Fatalf("valid Helm action wire object network calls = %d, want 1", next.calls)
	}

	for _, poison := range []struct {
		name             string
		releaseName      string
		releaseNamespace string
	}{
		{name: "foreign release", releaseName: "foreign", releaseNamespace: "logging"},
		{name: "foreign namespace", releaseName: "sample", releaseNamespace: "other"},
	} {
		t.Run(poison.name, func(t *testing.T) {
			policy, buildErr := buildHelmMutationTransportPolicy(requestEvidence)
			if buildErr != nil {
				t.Fatal(buildErr)
			}
			capture := &helmMutationCaptureRoundTripper{}
			guarded := guardedRoundTripper{next: capture, guard: func(*http.Request) error { return nil }, policy: policy}
			request := helmMutationHTTPRequest(t, context.Background(), http.MethodPost,
				"/api/v1/namespaces/logging/configmaps?fieldManager=opshub-helm", "application/json",
				helmV3195ActionWireObject(t, requestEvidence, poison.releaseName, poison.releaseNamespace))
			if _, err := guarded.RoundTrip(request); !errors.Is(err, errHelmMutationTransportDenied) {
				t.Fatalf("foreign Helm action ownership metadata was accepted: %v", err)
			}
			if capture.calls != 0 {
				t.Fatalf("foreign Helm action metadata reached Kubernetes %d times", capture.calls)
			}
		})
	}
}

func helmV3195ActionWireObject(
	t *testing.T,
	request HelmMutationRequest,
	releaseName, releaseNamespace string,
) string {
	t.Helper()
	object := deepCopyJSONMap(request.ApprovedBundle.Regular[0].Object)
	metadata := object["metadata"].(map[string]interface{})
	labels, _ := metadata["labels"].(map[string]interface{})
	if labels == nil {
		labels = map[string]interface{}{}
	}
	labels["app.kubernetes.io/managed-by"] = "Helm"
	metadata["labels"] = labels
	annotations, _ := metadata["annotations"].(map[string]interface{})
	if annotations == nil {
		annotations = map[string]interface{}{}
	}
	annotations["meta.helm.sh/release-name"] = releaseName
	annotations["meta.helm.sh/release-namespace"] = releaseNamespace
	metadata["annotations"] = annotations
	return string(mustJSONMarshal(t, object))
}
