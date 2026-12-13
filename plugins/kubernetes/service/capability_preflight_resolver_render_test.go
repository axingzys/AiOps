package service

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/lifecycle"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

func TestUninstallRenderModeComesFromImmutableRevision(t *testing.T) {
	archive := conditionalReleaseModeChart(t)
	uid := "06G79TTEST0000000000000000"
	target := capabilityPreflightTargetDocument{Namespace: "logging", ReleaseName: "conditional"}
	scope := capability.SecretScope{TenantUID: "tenant-a", ClusterUID: "kind-a", Namespace: "logging"}
	baseEvidence := capabilityPreflightLifecycleEvidence{
		Installation: model.Installation{CapabilityV2Identity: model.CapabilityV2Identity{UID: uid}},
		Ownership:    model.EngineOwnership{OwnershipEpoch: 1},
		ExecutionPreflight: model.Preflight{
			CapabilityV2Identity: model.CapabilityV2Identity{ID: 1},
			TargetJSON:           `{"namespace":"logging","releaseName":"conditional"}`,
			ResultJSON:           `{"actorTenantUid":"tenant-a","clusterUid":"kind-a"}`,
		},
	}
	for _, test := range []struct {
		name      string
		revision  uint32
		isUpgrade bool
	}{{"installed", 1, false}, {"upgraded", 2, true}} {
		t.Run(test.name, func(t *testing.T) {
			command := lifecycle.RenderCommand{
				ChartArchive: archive, ReleaseName: target.ReleaseName, Namespace: target.Namespace,
				Revision: int(test.revision), IsUpgrade: test.isUpgrade, Values: map[string]interface{}{},
				OwnershipAnnotations: map[string]string{
					lifecycle.AnnotationInstallationUID: uid, lifecycle.AnnotationOwnershipEpoch: "1",
				},
			}
			bundle, err := (lifecycle.HelmRenderer{}).Render(context.Background(), command)
			if err != nil {
				t.Fatal(err)
			}
			evidence := baseEvidence
			evidence.ExecutionRevision = model.Revision{
				HelmRevision: &test.revision, RevisionNumber: uint64(test.revision),
				DisplayManifestDigest: bundle.Digest(), SecretRefsJSON: `[]`,
			}
			got, err := resolveCapabilityPreflightUninstallRenderMode(
				context.Background(), archive, map[string]interface{}{}, "", nil, target, evidence, scope,
			)
			if err != nil || got != test.isUpgrade {
				t.Fatalf("resolved IsUpgrade=%t error=%v, want %t", got, err, test.isUpgrade)
			}
		})
	}
}

func conditionalReleaseModeChart(t *testing.T) []byte {
	t.Helper()
	files := map[string]string{
		"conditional/Chart.yaml":  "apiVersion: v2\nname: conditional\nversion: 1.0.0\n",
		"conditional/values.yaml": "{}\n",
		"conditional/templates/state.yaml": `apiVersion: v1
kind: ConfigMap
metadata:
  name: {{ .Release.Name }}-state
data:
  mode: {{ if .Release.IsUpgrade }}upgrade{{ else }}install{{ end }}
`,
	}
	var output bytes.Buffer
	gzipWriter := gzip.NewWriter(&output)
	tarWriter := tar.NewWriter(gzipWriter)
	for name, content := range files {
		if err := tarWriter.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(content))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tarWriter.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tarWriter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}
