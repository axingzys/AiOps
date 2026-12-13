package capability

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalOCILayoutPublishesDigestAddressedArtifact(t *testing.T) {
	root := t.TempDir()
	layout, err := NewLocalOCILayout(root, "ci", "registry.local.test")
	if err != nil {
		t.Fatal(err)
	}
	chart := testOCIChartArchive(t)
	receipt, err := layout.Publish(context.Background(), "opshub/opshub-logging", "0.1.0", HelmChartLayerMediaType, chart, map[string]string{
		"org.opencontainers.image.version": "0.1.0",
	})
	if err != nil {
		t.Fatal(err)
	}
	wantArtifact := sha256.Sum256(chart)
	if receipt.ArtifactDigest != hex.EncodeToString(wantArtifact[:]) ||
		receipt.Reference != "oci://registry.local.test/opshub/opshub-logging@sha256:"+receipt.ManifestDigest {
		t.Fatalf("unexpected receipt: %#v", receipt)
	}
	for _, digest := range []string{receipt.ArtifactDigest, receipt.ManifestDigest} {
		contents, err := os.ReadFile(filepath.Join(root, "blobs", "sha256", digest))
		if err != nil {
			t.Fatal(err)
		}
		actual := sha256.Sum256(contents)
		if hex.EncodeToString(actual[:]) != digest {
			t.Fatalf("blob %s failed digest check", digest)
		}
	}
	var index ociIndex
	contents, err := os.ReadFile(filepath.Join(root, "index.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(contents, &index); err != nil || len(index.Manifests) != 1 || index.Manifests[0].Digest != "sha256:"+receipt.ManifestDigest {
		t.Fatalf("invalid OCI index: %#v, %v", index, err)
	}
	if _, err := InspectHelmArchive(bytes.NewReader(chart), ArchiveLimits{MaxCompressedBytes: 1 << 20, MaxUncompressedBytes: 1 << 20, MaxFileBytes: 1 << 20, MaxFiles: 10}); err != nil {
		t.Fatalf("published chart is invalid: %v", err)
	}
}

func TestLocalOCILayoutIsEnvironmentAndInputRestricted(t *testing.T) {
	if _, err := NewLocalOCILayout(t.TempDir(), "production", "registry.local.test"); err == nil {
		t.Fatal("production local OCI layout must be rejected")
	}
	layout, err := NewLocalOCILayout(t.TempDir(), "test", "registry.local.test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := layout.Publish(context.Background(), "../escape", "latest", HelmChartLayerMediaType, []byte("bad"), nil); err == nil {
		t.Fatal("unsafe repository must be rejected")
	}
	if _, err := layout.Publish(context.Background(), "opshub/logging", "0.1.0", "application/octet-stream", []byte("bad"), nil); err == nil {
		t.Fatal("unexpected media type must be rejected")
	}
}

func testOCIChartArchive(t *testing.T) []byte {
	t.Helper()
	var raw bytes.Buffer
	gzipWriter := gzip.NewWriter(&raw)
	tarWriter := tar.NewWriter(gzipWriter)
	contents := []byte("apiVersion: v2\nname: fixture\nversion: 0.1.0\n")
	if err := tarWriter.WriteHeader(&tar.Header{Name: "fixture/Chart.yaml", Mode: 0o440, Size: int64(len(contents))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tarWriter.Write(contents); err != nil {
		t.Fatal(err)
	}
	if err := tarWriter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(raw.String(), "../") {
		t.Fatal("unsafe archive generated")
	}
	return raw.Bytes()
}
