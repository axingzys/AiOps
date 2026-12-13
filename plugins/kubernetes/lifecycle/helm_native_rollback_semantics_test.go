// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package lifecycle

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/kube/fake"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage"
	"helm.sh/helm/v3/pkg/storage/driver"
)

// Helm native rollback does not render the selected chart again. It copies
// the historical target manifest verbatim into a new release record whose
// version is current+1. This matters for charts that branch on
// .Release.Revision or .Release.IsUpgrade: verification must authenticate the
// historical manifest, not compare it with a current+1 re-render.
func TestSDKHelmNativeRollbackCopiesHistoricalManifestIntoNextVersion(t *testing.T) {
	archive := helmNativeRollbackRevisionSensitiveChart(t)
	ownership := map[string]string{
		AnnotationInstallationUID: "01ROLLBACKSEMANTICS00000000",
		AnnotationOwnershipEpoch:  "7",
	}
	targetBundle, err := (HelmRenderer{}).Render(context.Background(), RenderCommand{
		ChartArchive: archive, ReleaseName: "sample", Namespace: "logging", Revision: 1,
		IsUpgrade: false, OwnershipAnnotations: ownership,
	})
	if err != nil {
		t.Fatal(err)
	}
	currentBundle, err := (HelmRenderer{}).Render(context.Background(), RenderCommand{
		ChartArchive: archive, ReleaseName: "sample", Namespace: "logging", Revision: 2,
		IsUpgrade: true, OwnershipAnnotations: ownership,
	})
	if err != nil {
		t.Fatal(err)
	}
	targetManifest := helmNativeRollbackTestManifest(targetBundle)
	currentManifest := helmNativeRollbackTestManifest(currentBundle)
	if targetManifest == currentManifest || !strings.Contains(targetManifest, `test.opshub.io/revision":"1`) ||
		!strings.Contains(targetManifest, `test.opshub.io/is-upgrade":"false`) {
		t.Fatalf("test chart did not produce revision-sensitive historical evidence: target=%s current=%s", targetManifest, currentManifest)
	}

	loaded, err := loadImmutableChart(archive)
	if err != nil {
		t.Fatal(err)
	}
	memory := driver.NewMemory()
	releases := storage.Init(memory)
	if err := releases.Create(&release.Release{
		Name: "sample", Namespace: "logging", Version: 1, Manifest: targetManifest,
		Chart: loaded, Config: map[string]interface{}{}, Info: &release.Info{Status: release.StatusSuperseded},
	}); err != nil {
		t.Fatal(err)
	}
	if err := releases.Create(&release.Release{
		Name: "sample", Namespace: "logging", Version: 2, Manifest: currentManifest,
		Chart: loaded, Config: map[string]interface{}{}, Info: &release.Info{Status: release.StatusDeployed},
	}); err != nil {
		t.Fatal(err)
	}
	configuration := &action.Configuration{
		Releases: releases,
		KubeClient: &fake.PrintingKubeClient{
			Out: io.Discard, LogOutput: io.Discard,
		},
		Log: func(string, ...interface{}) {},
	}
	if err := (SDKHelmActionRuntime{}).Rollback(context.Background(), configuration, HelmActionOptions{
		ReleaseName: "sample", Namespace: "logging", Target: 1,
		Timeout: time.Second, MaxHistory: DefaultHelmMaxHistory,
	}); err != nil {
		t.Fatal(err)
	}

	rolledBack, err := releases.Last("sample")
	if err != nil {
		t.Fatal(err)
	}
	if rolledBack.Version != 3 {
		t.Fatalf("native rollback release version = %d, want current+1 (3)", rolledBack.Version)
	}
	if rolledBack.Manifest != targetManifest {
		t.Fatal("native rollback re-rendered or altered the historical target manifest")
	}
	if bytes.Equal([]byte(rolledBack.Manifest), []byte(currentManifest)) {
		t.Fatal("native rollback retained the current manifest instead of the historical target")
	}
	if rolledBack.Info == nil || rolledBack.Info.Status != release.StatusDeployed {
		t.Fatalf("native rollback status = %#v, want deployed", rolledBack.Info)
	}
}

func TestNativeRollbackAuthenticatesHistoricalManifestWithoutRerenderingItAsCurrent(t *testing.T) {
	archive := helmNativeRollbackRevisionSensitiveChart(t)
	ownership := map[string]string{
		AnnotationInstallationUID: "01ROLLBACKSEMANTICS00000000",
		AnnotationOwnershipEpoch:  "7",
	}
	historical, err := (HelmRenderer{}).Render(context.Background(), RenderCommand{
		ChartArchive: archive, ReleaseName: "sample", Namespace: "logging", Revision: 1,
		IsUpgrade: false, OwnershipAnnotations: ownership,
	})
	if err != nil {
		t.Fatal(err)
	}
	historicalVerifier, err := NewVerifiedPostRenderer(historical, ownership)
	if err != nil {
		t.Fatal(err)
	}
	rawHistorical := helmNativeRollbackTestManifest(historical)
	if err := verifyStoredHelmManifest(rawHistorical, historicalVerifier, ownership); err != nil {
		t.Fatalf("signed historical target rejected: %v", err)
	}

	// A current+1 upgrade render is legitimately different for this chart and
	// therefore is not evidence for Helm's native historical target.
	currentPlusOne, err := (HelmRenderer{}).Render(context.Background(), RenderCommand{
		ChartArchive: archive, ReleaseName: "sample", Namespace: "logging", Revision: 3,
		IsUpgrade: true, OwnershipAnnotations: ownership,
	})
	if err != nil {
		t.Fatal(err)
	}
	wrongVerifier, err := NewVerifiedPostRenderer(currentPlusOne, ownership)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyStoredHelmManifest(rawHistorical, wrongVerifier, ownership); err == nil {
		t.Fatal("historical target was incorrectly authenticated by a current+1 re-render")
	}

	unsigned := strings.Replace(rawHistorical, `"opshub.io/installation-uid":"01ROLLBACKSEMANTICS00000000",`, "", 1)
	if err := verifyStoredHelmManifest(unsigned, historicalVerifier, ownership); err == nil {
		t.Fatal("historical target without ownership signature was accepted")
	}
	tampered := strings.Replace(rawHistorical, `"value":"historical"`, `"value":"poisoned"`, 1)
	if err := verifyStoredHelmManifest(tampered, historicalVerifier, ownership); err == nil {
		t.Fatal("tampered historical target was accepted")
	}
}

func helmNativeRollbackRevisionSensitiveChart(t *testing.T) []byte {
	t.Helper()
	return testChartArchive(t, map[string]string{
		"Chart.yaml":  "apiVersion: v2\nname: rollback-semantics\nversion: 1.0.0\n",
		"values.yaml": "{}\n",
		"templates/configmap.yaml": `apiVersion: v1
kind: ConfigMap
metadata:
  name: rollback-semantics
  namespace: {{ .Release.Namespace }}
  annotations:
    test.opshub.io/revision: {{ .Release.Revision | quote }}
    test.opshub.io/is-upgrade: {{ .Release.IsUpgrade | quote }}
data: {value: historical}
`,
	})
}

func helmNativeRollbackTestManifest(bundle RenderedBundle) string {
	var result strings.Builder
	for _, object := range bundle.Regular {
		result.WriteString("---\n")
		result.Write(object.Canonical)
		result.WriteByte('\n')
	}
	return result.String()
}
