package lifecycle

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"testing"
)

func TestHelmRendererValidatesSchemaAndClassifiesHooks(t *testing.T) {
	chart := testChartArchive(t, map[string]string{
		"Chart.yaml":         "apiVersion: v2\nname: deterministic\nversion: 1.0.0\n",
		"values.yaml":        "replicas: 1\n",
		"values.schema.json": `{"type":"object","properties":{"replicas":{"type":"integer","minimum":1}},"required":["replicas"]}`,
		"templates/deployment.yaml": `apiVersion: apps/v1
kind: Deployment
metadata:
  name: {{ .Release.Name }}
  namespace: {{ .Release.Namespace }}
spec:
  replicas: {{ .Values.replicas }}
  selector: {matchLabels: {app: test}}
  template:
    metadata: {labels: {app: test}}
    spec:
      containers:
        - {name: app, image: "example.invalid/app@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}
`,
		"templates/hook.yaml": `apiVersion: batch/v1
kind: Job
metadata:
  name: hook
  annotations: {helm.sh/hook: pre-install}
spec:
  template:
    spec:
      restartPolicy: Never
      containers: [{name: hook, image: busybox}]
`,
	})
	renderer := HelmRenderer{}
	bundle, err := renderer.Render(testContext(), RenderCommand{ChartArchive: chart, ReleaseName: "sample", Namespace: "logging", Revision: 1, Values: map[string]interface{}{"replicas": 1}})
	if err != nil {
		t.Fatal(err)
	}
	if len(bundle.Regular) != 1 || len(bundle.Hooks) != 1 || bundle.Digest() == "" {
		t.Fatalf("unexpected bundle: %#v", bundle)
	}
	if _, err := renderer.Render(testContext(), RenderCommand{ChartArchive: chart, ReleaseName: "sample", Namespace: "logging", Values: map[string]interface{}{"replicas": 0}}); err == nil {
		t.Fatal("values.schema.json violation must fail")
	}
}

func TestHelmRendererRejectsInlineSecretMaterial(t *testing.T) {
	chart := testChartArchive(t, map[string]string{
		"Chart.yaml":  "apiVersion: v2\nname: secret\nversion: 1.0.0\n",
		"values.yaml": "{}\n",
		"templates/secret.yaml": `apiVersion: v1
kind: Secret
metadata: {name: leaked}
stringData: {password: should-not-render}
`,
	})
	_, err := (HelmRenderer{}).Render(testContext(), RenderCommand{ChartArchive: chart, ReleaseName: "sample", Namespace: "logging"})
	if err == nil || !bytes.Contains([]byte(err.Error()), []byte("INLINE_SECRET_MATERIAL_FORBIDDEN")) {
		t.Fatalf("inline Secret must fail, got %v", err)
	}
}

func testChartArchive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var output bytes.Buffer
	gzipWriter := gzip.NewWriter(&output)
	tarWriter := tar.NewWriter(gzipWriter)
	for name, contents := range files {
		data := []byte(contents)
		header := &tar.Header{Name: "chart/" + name, Mode: 0o600, Size: int64(len(data)), Typeflag: tar.TypeReg}
		if err := tarWriter.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if _, err := tarWriter.Write(data); err != nil {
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
