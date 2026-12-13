package capability

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
)

const (
	OCIImageManifestMediaType = "application/vnd.oci.image.manifest.v1+json"
	OCIEmptyConfigMediaType   = "application/vnd.opshub.empty.config.v1+json"
	HelmChartLayerMediaType   = "application/vnd.cncf.helm.chart.content.v1.tar+gzip"
)

var localOCINamePattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9._/-]{0,158}[a-z0-9])?$`)
var localOCIHostPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9.-]*[a-z0-9])?(?::[0-9]+)?$`)

// LocalOCIPromotionReceipt represents a digest-addressed OCI artifact. The
// returned reference never relies on the mutable tag recorded in index.json.
type LocalOCIPromotionReceipt struct {
	Reference         string `json:"reference"`
	ArtifactDigest    string `json:"artifactDigest"`
	ManifestDigest    string `json:"manifestDigest"`
	ArtifactSize      int64  `json:"artifactSize"`
	ManifestSize      int64  `json:"manifestSize"`
	ArtifactMediaType string `json:"artifactMediaType"`
}

// LocalOCILayout is an OCI image-layout publisher for isolated CI/dev/kind
// only. Production promotion must use a shared authenticated registry.
type LocalOCILayout struct {
	root string
	host string
	mu   sync.Mutex
}

func NewLocalOCILayout(root, environment, host string) (*LocalOCILayout, error) {
	switch strings.ToLower(strings.TrimSpace(environment)) {
	case "development", "dev", "test", "ci", "kind":
	default:
		return nil, errors.New("local OCI layout is restricted to dev, test, ci, or kind")
	}
	host = strings.ToLower(strings.TrimSpace(host))
	if !localOCIHostPattern.MatchString(host) {
		return nil, errors.New("local OCI host is invalid")
	}
	absolute, err := filepath.Abs(strings.TrimSpace(root))
	if err != nil || absolute == string(filepath.Separator) {
		return nil, errors.New("local OCI root is invalid")
	}
	layout := &LocalOCILayout{root: filepath.Clean(absolute), host: host}
	if err := os.MkdirAll(filepath.Join(layout.root, "blobs", "sha256"), 0o750); err != nil {
		return nil, fmt.Errorf("create OCI layout: %w", err)
	}
	if err := atomicWriteFile(filepath.Join(layout.root, "oci-layout"), []byte("{\"imageLayoutVersion\":\"1.0.0\"}\n"), 0o440); err != nil {
		return nil, fmt.Errorf("write OCI layout metadata: %w", err)
	}
	return layout, nil
}

func (layout *LocalOCILayout) Publish(
	ctx context.Context,
	repository string,
	tag string,
	artifactMediaType string,
	artifact []byte,
	annotations map[string]string,
) (LocalOCIPromotionReceipt, error) {
	if layout == nil || ctx == nil || ctx.Err() != nil {
		return LocalOCIPromotionReceipt{}, firstContextError(ctx)
	}
	repository = strings.Trim(strings.ToLower(strings.TrimSpace(repository)), "/")
	tag = strings.TrimSpace(tag)
	if !safeLocalOCIName(repository) || !localOCINamePattern.MatchString(tag) || strings.Contains(tag, "/") {
		return LocalOCIPromotionReceipt{}, errors.New("OCI repository or tag is invalid")
	}
	if artifactMediaType != HelmChartLayerMediaType || len(artifact) == 0 {
		return LocalOCIPromotionReceipt{}, errors.New("OCI artifact media type or content is invalid")
	}
	artifactDigest, err := layout.putBlob(ctx, artifact)
	if err != nil {
		return LocalOCIPromotionReceipt{}, err
	}
	config := []byte("{}")
	configDigest, err := layout.putBlob(ctx, config)
	if err != nil {
		return LocalOCIPromotionReceipt{}, err
	}
	manifestAnnotations := map[string]string{
		"org.opencontainers.image.ref.name": repository + ":" + tag,
	}
	keys := make([]string, 0, len(annotations))
	for key := range annotations {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		value := annotations[key]
		if !strings.HasPrefix(key, "org.opencontainers.image.") || strings.TrimSpace(value) != value || value == "" {
			return LocalOCIPromotionReceipt{}, errors.New("OCI annotation is invalid")
		}
		manifestAnnotations[key] = value
	}
	manifest, err := json.Marshal(struct {
		SchemaVersion int               `json:"schemaVersion"`
		MediaType     string            `json:"mediaType"`
		ArtifactType  string            `json:"artifactType"`
		Config        ociDescriptor     `json:"config"`
		Layers        []ociDescriptor   `json:"layers"`
		Annotations   map[string]string `json:"annotations"`
	}{
		SchemaVersion: 2, MediaType: OCIImageManifestMediaType, ArtifactType: artifactMediaType,
		Config:      ociDescriptor{MediaType: OCIEmptyConfigMediaType, Digest: "sha256:" + configDigest, Size: int64(len(config))},
		Layers:      []ociDescriptor{{MediaType: artifactMediaType, Digest: "sha256:" + artifactDigest, Size: int64(len(artifact))}},
		Annotations: manifestAnnotations,
	})
	if err != nil {
		return LocalOCIPromotionReceipt{}, err
	}
	manifestDigest, err := layout.putBlob(ctx, manifest)
	if err != nil {
		return LocalOCIPromotionReceipt{}, err
	}
	if err := layout.updateIndex(repository, tag, manifestDigest, int64(len(manifest))); err != nil {
		return LocalOCIPromotionReceipt{}, err
	}
	return LocalOCIPromotionReceipt{
		Reference:      "oci://" + layout.host + "/" + repository + "@sha256:" + manifestDigest,
		ArtifactDigest: artifactDigest, ManifestDigest: manifestDigest, ArtifactSize: int64(len(artifact)),
		ManifestSize: int64(len(manifest)), ArtifactMediaType: artifactMediaType,
	}, nil
}

// PutEvidence stores an attestation as a content-addressed OCI blob. The
// caller is responsible for binding the document to a subject digest.
func (layout *LocalOCILayout) PutEvidence(ctx context.Context, document []byte) (string, error) {
	if layout == nil || len(document) == 0 {
		return "", errors.New("OCI evidence document is empty")
	}
	return layout.putBlob(ctx, document)
}

func (layout *LocalOCILayout) putBlob(ctx context.Context, contents []byte) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	digestBytes := sha256.Sum256(contents)
	digest := hex.EncodeToString(digestBytes[:])
	target := filepath.Join(layout.root, "blobs", "sha256", digest)
	if existing, err := os.ReadFile(target); err == nil {
		existingDigest := sha256.Sum256(existing)
		if hex.EncodeToString(existingDigest[:]) != digest {
			return "", errors.New("existing OCI blob failed integrity verification")
		}
		return digest, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err := atomicWriteFile(target, contents, 0o440); err != nil {
		return "", err
	}
	return digest, nil
}

func (layout *LocalOCILayout) updateIndex(repository, tag, digest string, size int64) error {
	layout.mu.Lock()
	defer layout.mu.Unlock()
	indexPath := filepath.Join(layout.root, "index.json")
	index := ociIndex{SchemaVersion: 2, Manifests: []ociDescriptor{}}
	if contents, err := os.ReadFile(indexPath); err == nil {
		if err := json.Unmarshal(contents, &index); err != nil || index.SchemaVersion != 2 {
			return errors.New("existing OCI index is invalid")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	refName := repository + ":" + tag
	descriptor := ociDescriptor{
		MediaType: OCIImageManifestMediaType, Digest: "sha256:" + digest, Size: size,
		Annotations: map[string]string{"org.opencontainers.image.ref.name": refName},
	}
	replaced := false
	for indexPosition := range index.Manifests {
		if index.Manifests[indexPosition].Annotations["org.opencontainers.image.ref.name"] == refName {
			index.Manifests[indexPosition], replaced = descriptor, true
			break
		}
	}
	if !replaced {
		index.Manifests = append(index.Manifests, descriptor)
	}
	sort.Slice(index.Manifests, func(left, right int) bool {
		return index.Manifests[left].Annotations["org.opencontainers.image.ref.name"] < index.Manifests[right].Annotations["org.opencontainers.image.ref.name"]
	})
	encoded, err := json.Marshal(index)
	if err != nil {
		return err
	}
	return atomicWriteFile(indexPath, append(encoded, '\n'), 0o440)
}

type ociIndex struct {
	SchemaVersion int             `json:"schemaVersion"`
	Manifests     []ociDescriptor `json:"manifests"`
}

type ociDescriptor struct {
	MediaType   string            `json:"mediaType"`
	Digest      string            `json:"digest"`
	Size        int64             `json:"size"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

func atomicWriteFile(target string, contents []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(target), ".oci-write-*")
	if err != nil {
		return err
	}
	name := temporary.Name()
	defer os.Remove(name)
	if _, err := temporary.Write(contents); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	if err := os.Chmod(name, mode); err != nil {
		return err
	}
	return os.Rename(name, target)
}

func firstContextError(ctx context.Context) error {
	if ctx == nil {
		return errors.New("context is nil")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return errors.New("local OCI layout is unavailable")
}

func safeLocalOCIName(value string) bool {
	if !localOCINamePattern.MatchString(value) || strings.Contains(value, "//") {
		return false
	}
	for _, segment := range strings.Split(value, "/") {
		if segment == "." || segment == ".." || segment == "" {
			return false
		}
	}
	return true
}
