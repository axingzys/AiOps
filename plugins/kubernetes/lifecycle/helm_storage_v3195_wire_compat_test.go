// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package lifecycle

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage/driver"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
)

// This fixture uses Helm's actual v3.19.5 Secrets driver rather than a
// hand-built payload. It pins the wire envelope and immutable release content
// accepted by the exact mutation transport policy.
func TestHelmV3195StorageCreateEnvelopeMatchesExactPolicy(t *testing.T) {
	archive := lifecycleChartArchive(t)
	values := map[string]interface{}{"replicas": 1}
	bundle, err := (HelmRenderer{}).Render(context.Background(), RenderCommand{
		ChartArchive: archive, ReleaseName: "sample", Namespace: "logging", Revision: 1,
		Values: values, OwnershipAnnotations: map[string]string{
			AnnotationInstallationUID: helmSnapshotTestInstallationUID, AnnotationOwnershipEpoch: "1",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	request := HelmMutationRequest{
		Command: HelmInstall, Action: capability.ActionInstallationInstall,
		InstallationUID: helmSnapshotTestInstallationUID, OwnershipEpoch: 1,
		ReleaseName: "sample", Namespace: "logging", ChartArchive: archive, Values: values,
		ApprovedBundle: bundle,
	}
	plan := testInstallHelmMutationPlan(t, bundle, request.Namespace, request.ReleaseName)
	request.HelmMutationPlan = &plan
	policy, err := buildHelmMutationTransportPolicy(request)
	if err != nil {
		t.Fatal(err)
	}
	chart, err := loader.LoadArchive(bytes.NewReader(archive))
	if err != nil {
		t.Fatal(err)
	}
	if err := chartutil.ProcessDependenciesWithMerge(chart, values); err != nil {
		t.Fatal(err)
	}
	notes, err := renderHelmStorageExpectedNotes(chart, request, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	record := &release.Release{
		Name: "sample", Namespace: "logging", Version: 1, Chart: chart, Config: values,
		Manifest: helmSnapshotManifest(bundle.Regular...),
		Info:     &release.Info{Status: release.StatusPendingInstall, Description: "Initial install underway", Notes: notes},
	}
	client := fake.NewSimpleClientset()
	storage := driver.NewSecrets(client.CoreV1().Secrets("logging"))
	if err := storage.Create("sh.helm.release.v1.sample.v1", record); err != nil {
		t.Fatal(err)
	}
	secret, err := client.CoreV1().Secrets("logging").Get(context.Background(), "sh.helm.release.v1.sample.v1", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	secret.APIVersion, secret.Kind, secret.Namespace = "v1", "Secret", "logging"
	body, err := json.Marshal(secret)
	if err != nil {
		t.Fatal(err)
	}
	target := policy.targets[helmTransportTargetKey("", "v1", "secrets", "logging", secret.Name, helmMutationTargetPhaseHelm)]
	if _, _, _, err := validateHelmStorageMutationEnvelope(body, target, "sample", "create", false); err != nil {
		t.Fatal(err)
	}
}
