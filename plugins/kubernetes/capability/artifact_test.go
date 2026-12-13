package capability

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"testing"
)

func TestLocalArtifactStoreIsContentAddressedAndDevOnly(t *testing.T) {
	if _, err := NewLocalArtifactStore(t.TempDir(), "production", 1024); err == nil {
		t.Fatal("production local store must be rejected")
	}
	store, err := NewLocalArtifactStore(t.TempDir(), "kind", 1024)
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("immutable chart")
	digestBytes := sha256.Sum256(payload)
	digest := hex.EncodeToString(digestBytes[:])
	location, err := store.Put(context.Background(), "sha256:"+digest, bytes.NewReader(payload))
	if err != nil || location.Digest != digest || location.Size != int64(len(payload)) {
		t.Fatalf("Put = %#v, %v", location, err)
	}
	reader, err := store.Open(context.Background(), digest)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	got, _ := io.ReadAll(reader)
	if !bytes.Equal(got, payload) {
		t.Fatalf("stored payload = %q", got)
	}
	if _, err := store.Put(context.Background(), digest, bytes.NewReader([]byte("tampered"))); err != nil {
		t.Fatalf("existing verified digest should be idempotent: %v", err)
	}
}

func TestLocalArtifactStoreRejectsDigestAndSizeMismatch(t *testing.T) {
	store, _ := NewLocalArtifactStore(t.TempDir(), "test", 4)
	digestBytes := sha256.Sum256([]byte("five!"))
	if _, err := store.Put(context.Background(), hex.EncodeToString(digestBytes[:]), bytes.NewBufferString("five!")); err == nil {
		t.Fatal("oversize artifact must fail")
	}
	if _, err := store.Put(context.Background(), string(make([]byte, 64)), bytes.NewBufferString("ok")); err == nil {
		t.Fatal("invalid digest must fail")
	}
}

func TestInspectHelmArchiveRejectsTraversalAndLinks(t *testing.T) {
	limits := ArchiveLimits{MaxCompressedBytes: 4096, MaxUncompressedBytes: 4096, MaxFileBytes: 2048, MaxFiles: 10}
	valid := chartArchive(t, []tar.Header{{Name: "chart/Chart.yaml", Mode: 0o600, Size: 3, Typeflag: tar.TypeReg}}, [][]byte{[]byte("abc")})
	inspection, err := InspectHelmArchive(bytes.NewReader(valid), limits)
	if err != nil || inspection.Files != 1 {
		t.Fatalf("valid archive = %#v, %v", inspection, err)
	}
	unsafe := chartArchive(t, []tar.Header{{Name: "../escape", Size: 1, Typeflag: tar.TypeReg}}, [][]byte{[]byte("x")})
	if _, err := InspectHelmArchive(bytes.NewReader(unsafe), limits); err == nil {
		t.Fatal("path traversal must fail")
	}
	linked := chartArchive(t, []tar.Header{{Name: "chart/link", Linkname: "/etc/passwd", Typeflag: tar.TypeSymlink}}, [][]byte{nil})
	if _, err := InspectHelmArchive(bytes.NewReader(linked), limits); err == nil {
		t.Fatal("symlink must fail")
	}
}

func TestEvaluateSupplyChainFailsClosed(t *testing.T) {
	violations := EvaluateSupplyChain(SupplyChainPolicy{RequireProvenance: true, RequireSignature: true, RequireSBOM: true}, ArtifactVerificationEvidence{})
	if len(violations) != 5 {
		t.Fatalf("expected digest, archive, provenance, signature and SBOM violations, got %#v", violations)
	}
}

func chartArchive(t *testing.T, headers []tar.Header, contents [][]byte) []byte {
	t.Helper()
	var output bytes.Buffer
	gzipWriter := gzip.NewWriter(&output)
	tarWriter := tar.NewWriter(gzipWriter)
	for index := range headers {
		header := headers[index]
		if err := tarWriter.WriteHeader(&header); err != nil {
			t.Fatal(err)
		}
		if len(contents[index]) > 0 {
			if _, err := tarWriter.Write(contents[index]); err != nil {
				t.Fatal(err)
			}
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
