package capability

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

var sha256Pattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

type ArtifactLocation struct {
	Digest     string
	Size       int64
	StorageRef string
}

type ArtifactStore interface {
	Put(ctx context.Context, expectedDigest string, source io.Reader) (ArtifactLocation, error)
	Open(ctx context.Context, digest string) (io.ReadCloser, error)
}

type LocalArtifactStore struct {
	root     string
	maxBytes int64
}

// NewLocalArtifactStore intentionally permits the filesystem backend only for
// isolated development/test/kind environments. Production must use a shared
// content-addressed backend such as S3 or MinIO.
func NewLocalArtifactStore(root, environment string, maxBytes int64) (*LocalArtifactStore, error) {
	switch strings.ToLower(strings.TrimSpace(environment)) {
	case "development", "dev", "test", "kind":
	default:
		return nil, errors.New("local artifact store is restricted to dev, test, or kind")
	}
	if maxBytes <= 0 {
		return nil, errors.New("artifact size limit must be positive")
	}
	absolute, err := filepath.Abs(root)
	if err != nil || absolute == string(filepath.Separator) {
		return nil, errors.New("artifact store root is invalid")
	}
	return &LocalArtifactStore{root: filepath.Clean(absolute), maxBytes: maxBytes}, nil
}

func NormalizeSHA256(value string) (string, error) {
	value = strings.ToLower(strings.TrimSpace(value))
	value = strings.TrimPrefix(value, "sha256:")
	if !sha256Pattern.MatchString(value) {
		return "", errors.New("artifact digest must be a sha256 value")
	}
	return value, nil
}

func (s *LocalArtifactStore) Put(ctx context.Context, expectedDigest string, source io.Reader) (ArtifactLocation, error) {
	digest, err := NormalizeSHA256(expectedDigest)
	if err != nil {
		return ArtifactLocation{}, err
	}
	target := s.pathFor(digest)
	if info, statErr := os.Stat(target); statErr == nil {
		if info.Size() > s.maxBytes {
			return ArtifactLocation{}, errors.New("existing artifact exceeds size limit")
		}
		if verifyErr := verifyFileDigest(target, digest, s.maxBytes); verifyErr != nil {
			return ArtifactLocation{}, verifyErr
		}
		return ArtifactLocation{Digest: digest, Size: info.Size(), StorageRef: target}, nil
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return ArtifactLocation{}, fmt.Errorf("inspect artifact: %w", statErr)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
		return ArtifactLocation{}, fmt.Errorf("create artifact directory: %w", err)
	}
	temporary, err := os.CreateTemp(filepath.Dir(target), ".artifact-*")
	if err != nil {
		return ArtifactLocation{}, fmt.Errorf("create temporary artifact: %w", err)
	}
	temporaryName := temporary.Name()
	defer os.Remove(temporaryName)

	hasher := sha256.New()
	limited := &contextReader{ctx: ctx, reader: io.LimitReader(source, s.maxBytes+1)}
	size, copyErr := io.Copy(io.MultiWriter(temporary, hasher), limited)
	closeErr := temporary.Close()
	if copyErr != nil {
		return ArtifactLocation{}, fmt.Errorf("store artifact: %w", copyErr)
	}
	if closeErr != nil {
		return ArtifactLocation{}, fmt.Errorf("close artifact: %w", closeErr)
	}
	if size > s.maxBytes {
		return ArtifactLocation{}, errors.New("artifact exceeds size limit")
	}
	actual := hex.EncodeToString(hasher.Sum(nil))
	if actual != digest {
		return ArtifactLocation{}, errors.New("artifact digest mismatch")
	}
	if err := os.Chmod(temporaryName, 0o440); err != nil {
		return ArtifactLocation{}, fmt.Errorf("secure artifact permissions: %w", err)
	}
	if err := os.Rename(temporaryName, target); err != nil {
		if info, statErr := os.Stat(target); statErr == nil && verifyFileDigest(target, digest, s.maxBytes) == nil {
			return ArtifactLocation{Digest: digest, Size: info.Size(), StorageRef: target}, nil
		}
		return ArtifactLocation{}, fmt.Errorf("publish artifact: %w", err)
	}
	return ArtifactLocation{Digest: digest, Size: size, StorageRef: target}, nil
}

func (s *LocalArtifactStore) Open(ctx context.Context, rawDigest string) (io.ReadCloser, error) {
	digest, err := NormalizeSHA256(rawDigest)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return os.Open(s.pathFor(digest))
}

func (s *LocalArtifactStore) pathFor(digest string) string {
	return filepath.Join(s.root, "sha256", digest[:2], digest)
}

func verifyFileDigest(filename, expected string, maxBytes int64) error {
	file, err := os.Open(filename)
	if err != nil {
		return err
	}
	defer file.Close()
	hasher := sha256.New()
	size, err := io.Copy(hasher, io.LimitReader(file, maxBytes+1))
	if err != nil {
		return err
	}
	if size > maxBytes || hex.EncodeToString(hasher.Sum(nil)) != expected {
		return errors.New("stored artifact integrity check failed")
	}
	return nil
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r *contextReader) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(buffer)
}

type ArchiveLimits struct {
	MaxCompressedBytes   int64
	MaxUncompressedBytes int64
	MaxFileBytes         int64
	MaxFiles             int
}

type ArchiveInspection struct {
	Files             int
	UncompressedBytes int64
	Names             []string
}

func InspectHelmArchive(source io.Reader, limits ArchiveLimits) (ArchiveInspection, error) {
	if limits.MaxCompressedBytes <= 0 || limits.MaxUncompressedBytes <= 0 || limits.MaxFileBytes <= 0 || limits.MaxFiles <= 0 {
		return ArchiveInspection{}, errors.New("archive limits must be positive")
	}
	compressed := &countingReader{reader: io.LimitReader(source, limits.MaxCompressedBytes+1)}
	gzipReader, err := gzip.NewReader(compressed)
	if err != nil {
		return ArchiveInspection{}, errors.New("invalid chart gzip stream")
	}
	defer gzipReader.Close()

	result := ArchiveInspection{Names: []string{}}
	seen := map[string]struct{}{}
	tarReader := tar.NewReader(gzipReader)
	for {
		header, nextErr := tarReader.Next()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			return ArchiveInspection{}, errors.New("invalid chart tar stream")
		}
		if compressed.count > limits.MaxCompressedBytes {
			return ArchiveInspection{}, errors.New("chart compressed size exceeds limit")
		}
		name, nameErr := safeArchiveName(header.Name)
		if nameErr != nil {
			return ArchiveInspection{}, nameErr
		}
		if _, duplicate := seen[name]; duplicate {
			return ArchiveInspection{}, errors.New("chart contains duplicate archive path")
		}
		seen[name] = struct{}{}
		switch header.Typeflag {
		case tar.TypeDir:
			continue
		case tar.TypeReg, tar.TypeRegA:
		default:
			return ArchiveInspection{}, errors.New("chart contains unsupported link or special entry")
		}
		if header.Size < 0 || header.Size > limits.MaxFileBytes {
			return ArchiveInspection{}, errors.New("chart file size exceeds limit")
		}
		result.Files++
		if result.Files > limits.MaxFiles {
			return ArchiveInspection{}, errors.New("chart file count exceeds limit")
		}
		result.UncompressedBytes += header.Size
		if result.UncompressedBytes > limits.MaxUncompressedBytes {
			return ArchiveInspection{}, errors.New("chart uncompressed size exceeds limit")
		}
		copied, copyErr := io.Copy(io.Discard, io.LimitReader(tarReader, limits.MaxFileBytes+1))
		if copyErr != nil || copied != header.Size {
			return ArchiveInspection{}, errors.New("chart entry size is inconsistent")
		}
		result.Names = append(result.Names, name)
	}
	if compressed.count > limits.MaxCompressedBytes {
		return ArchiveInspection{}, errors.New("chart compressed size exceeds limit")
	}
	return result, nil
}

func safeArchiveName(name string) (string, error) {
	if name == "" || strings.Contains(name, "\\") || strings.HasPrefix(name, "/") {
		return "", errors.New("chart contains unsafe archive path")
	}
	cleaned := path.Clean(name)
	if cleaned == "." || cleaned != strings.TrimSuffix(name, "/") || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", errors.New("chart contains unsafe archive path")
	}
	return cleaned, nil
}

type countingReader struct {
	reader io.Reader
	count  int64
}

func (r *countingReader) Read(buffer []byte) (int, error) {
	read, err := r.reader.Read(buffer)
	r.count += int64(read)
	return read, err
}

type ArtifactVerificationEvidence struct {
	DigestMatched       bool
	ProvenanceVerified  bool
	SignatureVerified   bool
	SBOMPresent         bool
	CriticalCVEs        int
	HighCVEs            int
	ArchiveInspected    bool
	VerificationToolset string
}

type SupplyChainPolicy struct {
	RequireProvenance bool
	RequireSignature  bool
	RequireSBOM       bool
	MaxCriticalCVEs   int
	MaxHighCVEs       int
}

type SupplyChainViolation struct {
	Code    string
	Message string
}

func EvaluateSupplyChain(policy SupplyChainPolicy, evidence ArtifactVerificationEvidence) []SupplyChainViolation {
	violations := []SupplyChainViolation{}
	if !evidence.DigestMatched {
		violations = append(violations, SupplyChainViolation{Code: "ARTIFACT_DIGEST_MISMATCH", Message: "制品摘要不匹配"})
	}
	if !evidence.ArchiveInspected {
		violations = append(violations, SupplyChainViolation{Code: "ARTIFACT_ARCHIVE_UNVERIFIED", Message: "制品归档尚未通过安全检查"})
	}
	if policy.RequireProvenance && !evidence.ProvenanceVerified {
		violations = append(violations, SupplyChainViolation{Code: "HELM_PROVENANCE_REQUIRED", Message: "Helm provenance 校验未通过"})
	}
	if policy.RequireSignature && !evidence.SignatureVerified {
		violations = append(violations, SupplyChainViolation{Code: "OCI_SIGNATURE_REQUIRED", Message: "OCI 签名校验未通过"})
	}
	if policy.RequireSBOM && !evidence.SBOMPresent {
		violations = append(violations, SupplyChainViolation{Code: "SBOM_REQUIRED", Message: "制品缺少 SBOM"})
	}
	if evidence.CriticalCVEs > policy.MaxCriticalCVEs {
		violations = append(violations, SupplyChainViolation{Code: "CRITICAL_CVE_THRESHOLD_EXCEEDED", Message: "Critical 漏洞超过允许阈值"})
	}
	if evidence.HighCVEs > policy.MaxHighCVEs {
		violations = append(violations, SupplyChainViolation{Code: "HIGH_CVE_THRESHOLD_EXCEEDED", Message: "High 漏洞超过允许阈值"})
	}
	return violations
}
