// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package capability

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/url"
	"os"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

const (
	ArtifactBackendAWSS3 = "aws-s3"
	ArtifactBackendMinIO = "minio"

	ArtifactRestoreReceiptSchema = "opshub-artifact-restore-receipt/v1"
)

var (
	ErrSharedArtifactConfiguration = errors.New("shared artifact store configuration is invalid")
	ErrSharedArtifactUnavailable   = errors.New("shared artifact store is unavailable")
	ErrSharedArtifactIntegrity     = errors.New("shared artifact integrity check failed")
	ErrArtifactRestoreDrill        = errors.New("artifact restore drill failed")

	s3BucketPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	s3PrefixPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._/-]{0,254}$`)
)

// S3ArtifactClient is the narrow AWS SDK boundary used by the artifact store.
// Both AWS S3 and recent MinIO releases implement these three operations.
type S3ArtifactClient interface {
	PutObject(context.Context, *s3.PutObjectInput, ...func(*s3.Options)) (*s3.PutObjectOutput, error)
	GetObject(context.Context, *s3.GetObjectInput, ...func(*s3.Options)) (*s3.GetObjectOutput, error)
	HeadObject(context.Context, *s3.HeadObjectInput, ...func(*s3.Options)) (*s3.HeadObjectOutput, error)
}

// S3ArtifactStoreConfig contains only non-secret storage coordinates. The
// authenticated client is constructed by the caller from the immutable
// CredentialRef and passed separately; credential material is never retained.
type S3ArtifactStoreConfig struct {
	Environment           string `json:"environment"`
	Backend               string `json:"backend"`
	Endpoint              string `json:"endpoint,omitempty"`
	Region                string `json:"region"`
	Bucket                string `json:"bucket"`
	Prefix                string `json:"prefix"`
	CredentialRef         string `json:"credentialRef"`
	CASecretRef           string `json:"caSecretRef,omitempty"`
	ServerSideEncryption  string `json:"serverSideEncryption"`
	KMSKeyID              string `json:"kmsKeyId,omitempty"`
	MaximumArtifactBytes  int64  `json:"maximumArtifactBytes"`
	RetentionDays         int    `json:"retentionDays"`
	RevisionRetentionDays int    `json:"revisionRetentionDays"`
	Shared                bool   `json:"shared"`
	// The following switches exist only for disposable integration tests. They
	// are excluded from serialized configuration and always rejected by
	// ValidateProduction.
	AllowInsecureEndpointForTests bool `json:"-"`
	AllowUnencryptedForTests      bool `json:"-"`
}

// ValidateProduction rejects every local, plaintext, mutable-credential or
// under-retained configuration. It performs no network I/O and is therefore
// safe to call before constructing a worker or registering a write route.
func (config S3ArtifactStoreConfig) ValidateProduction() error {
	if strings.ToLower(strings.TrimSpace(config.Environment)) != "production" || !config.Shared ||
		config.AllowInsecureEndpointForTests || config.AllowUnencryptedForTests {
		return ErrSharedArtifactConfiguration
	}
	if err := config.validateCoordinates(); err != nil {
		return err
	}
	if config.RetentionDays <= 0 || config.RevisionRetentionDays <= 0 || config.RetentionDays < config.RevisionRetentionDays {
		return ErrSharedArtifactConfiguration
	}
	return nil
}

func (config S3ArtifactStoreConfig) validateCoordinates() error {
	backend := strings.ToLower(strings.TrimSpace(config.Backend))
	if backend != ArtifactBackendAWSS3 && backend != ArtifactBackendMinIO {
		return ErrSharedArtifactConfiguration
	}
	if strings.TrimSpace(config.Region) != config.Region || config.Region == "" ||
		!validS3Bucket(config.Bucket) || !validS3Prefix(config.Prefix) || config.MaximumArtifactBytes <= 0 {
		return ErrSharedArtifactConfiguration
	}
	environment := strings.ToLower(strings.TrimSpace(config.Environment))
	allowInsecure := config.AllowInsecureEndpointForTests && environment != "production"
	if err := validateSharedArtifactEndpoint(backend, config.Endpoint, allowInsecure); err != nil {
		return err
	}
	credentialRef, err := ParseSecretRef(config.CredentialRef)
	if err != nil || credentialRef.Provider != SecretProviderOpsHub || credentialRef.String() != config.CredentialRef {
		return ErrSharedArtifactConfiguration
	}
	if config.CASecretRef != "" {
		caRef, parseErr := ParseSecretRef(config.CASecretRef)
		if parseErr != nil || caRef.Provider != SecretProviderOpsHub || caRef.String() != config.CASecretRef || caRef.TenantUID != credentialRef.TenantUID {
			return ErrSharedArtifactConfiguration
		}
	}
	switch config.ServerSideEncryption {
	case "":
		if !config.AllowUnencryptedForTests || environment == "production" || strings.TrimSpace(config.KMSKeyID) != "" {
			return ErrSharedArtifactConfiguration
		}
	case string(types.ServerSideEncryptionAes256):
		if strings.TrimSpace(config.KMSKeyID) != "" {
			return ErrSharedArtifactConfiguration
		}
	case string(types.ServerSideEncryptionAwsKms):
		if strings.TrimSpace(config.KMSKeyID) != config.KMSKeyID || config.KMSKeyID == "" || len(config.KMSKeyID) > 2048 {
			return ErrSharedArtifactConfiguration
		}
	default:
		return ErrSharedArtifactConfiguration
	}
	return nil
}

func validateSharedArtifactEndpoint(backend, raw string, allowInsecure bool) error {
	if raw == "" {
		if backend == ArtifactBackendMinIO {
			return ErrSharedArtifactConfiguration
		}
		return nil
	}
	if strings.TrimSpace(raw) != raw {
		return ErrSharedArtifactConfiguration
	}
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "https" && !(allowInsecure && parsed.Scheme == "http")) || parsed.Host == "" ||
		parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Path != "" {
		return ErrSharedArtifactConfiguration
	}
	return nil
}

func validS3Bucket(value string) bool {
	if !s3BucketPattern.MatchString(value) || strings.Contains(value, "..") {
		return false
	}
	for _, part := range strings.Split(value, ".") {
		if part == "" || strings.HasPrefix(part, "-") || strings.HasSuffix(part, "-") {
			return false
		}
	}
	return true
}

func validS3Prefix(value string) bool {
	value = strings.Trim(value, "/")
	if value == "" || !s3PrefixPattern.MatchString(value) || strings.Contains(value, "//") {
		return false
	}
	for _, segment := range strings.Split(value, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

// ConfigurationFingerprint binds readiness and restore evidence to exact
// non-secret backend coordinates. A SecretRef is safe to include because it is
// immutable metadata rather than secret material.
func (config S3ArtifactStoreConfig) ConfigurationFingerprint() (string, error) {
	if err := config.validateCoordinates(); err != nil {
		return "", err
	}
	normalized := config
	normalized.Environment = strings.ToLower(strings.TrimSpace(normalized.Environment))
	normalized.Backend = strings.ToLower(strings.TrimSpace(normalized.Backend))
	normalized.Prefix = strings.Trim(normalized.Prefix, "/")
	encoded, err := json.Marshal(normalized)
	if err != nil {
		return "", ErrSharedArtifactConfiguration
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:]), nil
}

// S3CompatibleArtifactStore stores immutable artifacts under a SHA-256 key.
// PutObject uses If-None-Match and every successful write is read back and
// hashed. It can satisfy lifecycle.ImmutableArtifactOpener without importing
// the lifecycle package.
type S3CompatibleArtifactStore struct {
	client S3ArtifactClient
	config S3ArtifactStoreConfig
	prefix string
}

func NewS3CompatibleArtifactStore(client S3ArtifactClient, config S3ArtifactStoreConfig) (*S3CompatibleArtifactStore, error) {
	if client == nil || config.Environment != strings.TrimSpace(config.Environment) {
		return nil, ErrSharedArtifactConfiguration
	}
	environment := strings.ToLower(config.Environment)
	switch environment {
	case "test", "ci", "kind", "production":
	default:
		return nil, ErrSharedArtifactConfiguration
	}
	if err := config.validateCoordinates(); err != nil {
		return nil, err
	}
	if environment == "production" {
		if err := config.ValidateProduction(); err != nil {
			return nil, err
		}
	}
	config.Environment = environment
	config.Backend = strings.ToLower(strings.TrimSpace(config.Backend))
	config.Prefix = strings.Trim(config.Prefix, "/")
	return &S3CompatibleArtifactStore{client: client, config: config, prefix: config.Prefix}, nil
}

func (store *S3CompatibleArtifactStore) ConfigurationFingerprint() (string, error) {
	if store == nil {
		return "", ErrSharedArtifactConfiguration
	}
	return store.config.ConfigurationFingerprint()
}

func (store *S3CompatibleArtifactStore) Put(ctx context.Context, expectedDigest string, source io.Reader) (ArtifactLocation, error) {
	if store == nil || ctx == nil || source == nil {
		return ArtifactLocation{}, ErrSharedArtifactConfiguration
	}
	digest, err := NormalizeSHA256(expectedDigest)
	if err != nil {
		return ArtifactLocation{}, err
	}
	temporary, err := os.CreateTemp("", "opshub-capability-artifact-*")
	if err != nil {
		return ArtifactLocation{}, ErrSharedArtifactUnavailable
	}
	temporaryName := temporary.Name()
	defer os.Remove(temporaryName)

	hasher := sha256.New()
	limited := &contextReader{ctx: ctx, reader: io.LimitReader(source, store.config.MaximumArtifactBytes+1)}
	size, copyErr := io.Copy(io.MultiWriter(temporary, hasher), limited)
	if copyErr != nil {
		_ = temporary.Close()
		return ArtifactLocation{}, errors.Join(ErrSharedArtifactUnavailable, copyErr)
	}
	if size > store.config.MaximumArtifactBytes || hex.EncodeToString(hasher.Sum(nil)) != digest {
		_ = temporary.Close()
		return ArtifactLocation{}, ErrSharedArtifactIntegrity
	}
	if _, err := temporary.Seek(0, io.SeekStart); err != nil {
		_ = temporary.Close()
		return ArtifactLocation{}, ErrSharedArtifactUnavailable
	}
	key := store.keyFor(digest)
	checksumBytes, _ := hex.DecodeString(digest)
	input := &s3.PutObjectInput{
		Bucket: aws.String(store.config.Bucket), Key: aws.String(key), Body: temporary,
		ContentLength: aws.Int64(size), ContentType: aws.String("application/vnd.cncf.helm.chart.content.v1.tar+gzip"),
		ChecksumSHA256: aws.String(base64.StdEncoding.EncodeToString(checksumBytes)), IfNoneMatch: aws.String("*"),
		Metadata:             map[string]string{"opshub-sha256": digest, "opshub-content-addressed": "v1"},
		ServerSideEncryption: types.ServerSideEncryption(store.config.ServerSideEncryption),
	}
	if store.config.KMSKeyID != "" {
		input.SSEKMSKeyId = aws.String(store.config.KMSKeyID)
	}
	_, uploadErr := store.client.PutObject(ctx, input)
	closeErr := temporary.Close()
	if closeErr != nil {
		return ArtifactLocation{}, ErrSharedArtifactUnavailable
	}
	// A conditional-write conflict is an expected idempotency path. For any
	// ambiguous upload error, only a complete digest-verified read can convert
	// the result to success.
	if verifyErr := store.verifyStored(ctx, digest, size); verifyErr != nil {
		if uploadErr != nil {
			return ArtifactLocation{}, errors.Join(ErrSharedArtifactUnavailable, verifyErr)
		}
		return ArtifactLocation{}, verifyErr
	}
	return ArtifactLocation{Digest: digest, Size: size, StorageRef: store.storageRef(digest)}, nil
}

func (store *S3CompatibleArtifactStore) Open(ctx context.Context, rawDigest string) (io.ReadCloser, error) {
	if store == nil || ctx == nil {
		return nil, ErrSharedArtifactConfiguration
	}
	digest, err := NormalizeSHA256(rawDigest)
	if err != nil {
		return nil, err
	}
	output, err := store.client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(store.config.Bucket), Key: aws.String(store.keyFor(digest))})
	if err != nil || output == nil || output.Body == nil {
		return nil, ErrSharedArtifactUnavailable
	}
	if err := store.validateObjectMetadata(output.Metadata, output.ContentLength, output.ServerSideEncryption, output.SSEKMSKeyId, digest); err != nil {
		_ = output.Body.Close()
		return nil, err
	}
	return &digestVerifyingReadCloser{body: output.Body, hasher: sha256.New(), expected: digest, maximum: store.config.MaximumArtifactBytes}, nil
}

// OpenImmutableArtifact accepts only the exact s3:// reference generated by
// this store, preventing a caller from redirecting reads to another bucket or
// mutable key.
func (store *S3CompatibleArtifactStore) OpenImmutableArtifact(ctx context.Context, storageRef string) (io.ReadCloser, error) {
	if store == nil {
		return nil, ErrSharedArtifactConfiguration
	}
	digest, err := store.digestFromStorageRef(storageRef)
	if err != nil {
		return nil, err
	}
	return store.Open(ctx, digest)
}

func (store *S3CompatibleArtifactStore) verifyStored(ctx context.Context, digest string, expectedSize int64) error {
	key := store.keyFor(digest)
	head, err := store.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(store.config.Bucket), Key: aws.String(key)})
	if err != nil || head == nil {
		return ErrSharedArtifactUnavailable
	}
	if head.ContentLength == nil || *head.ContentLength != expectedSize {
		return ErrSharedArtifactIntegrity
	}
	if err := store.validateObjectMetadata(head.Metadata, head.ContentLength, head.ServerSideEncryption, head.SSEKMSKeyId, digest); err != nil {
		return err
	}
	stream, err := store.Open(ctx, digest)
	if err != nil {
		return err
	}
	read, readErr := io.Copy(io.Discard, stream)
	closeErr := stream.Close()
	if readErr != nil || closeErr != nil || read != expectedSize {
		return ErrSharedArtifactIntegrity
	}
	return nil
}

func (store *S3CompatibleArtifactStore) validateObjectMetadata(
	metadata map[string]string,
	contentLength *int64,
	encryption types.ServerSideEncryption,
	kmsKeyID *string,
	digest string,
) error {
	if metadata["opshub-sha256"] != digest || metadata["opshub-content-addressed"] != "v1" ||
		contentLength == nil || *contentLength <= 0 || *contentLength > store.config.MaximumArtifactBytes ||
		string(encryption) != store.config.ServerSideEncryption {
		return ErrSharedArtifactIntegrity
	}
	if store.config.KMSKeyID != "" && (kmsKeyID == nil || *kmsKeyID != store.config.KMSKeyID) {
		return ErrSharedArtifactIntegrity
	}
	return nil
}

func (store *S3CompatibleArtifactStore) keyFor(digest string) string {
	return path.Join(store.prefix, "sha256", digest[:2], digest)
}

func (store *S3CompatibleArtifactStore) storageRef(digest string) string {
	return "s3://" + store.config.Bucket + "/" + store.keyFor(digest)
}

func (store *S3CompatibleArtifactStore) digestFromStorageRef(raw string) (string, error) {
	if strings.TrimSpace(raw) != raw || raw == "" {
		return "", ErrSharedArtifactIntegrity
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "s3" || parsed.Host != store.config.Bucket || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", ErrSharedArtifactIntegrity
	}
	key := strings.TrimPrefix(parsed.EscapedPath(), "/")
	decoded, err := url.PathUnescape(key)
	if err != nil || decoded != key {
		return "", ErrSharedArtifactIntegrity
	}
	base := path.Base(key)
	digest, err := NormalizeSHA256(base)
	if err != nil || key != store.keyFor(digest) {
		return "", ErrSharedArtifactIntegrity
	}
	return digest, nil
}

type digestVerifyingReadCloser struct {
	body     io.ReadCloser
	hasher   hash.Hash
	expected string
	maximum  int64
	read     int64
	verified bool
	failed   bool
	closed   bool
}

func (reader *digestVerifyingReadCloser) Read(buffer []byte) (int, error) {
	if reader.failed {
		return 0, ErrSharedArtifactIntegrity
	}
	read, err := reader.body.Read(buffer)
	if read > 0 {
		reader.read += int64(read)
		_, _ = reader.hasher.Write(buffer[:read])
		if reader.read > reader.maximum {
			reader.failed = true
			return read, ErrSharedArtifactIntegrity
		}
	}
	if errors.Is(err, io.EOF) {
		if hex.EncodeToString(reader.hasher.Sum(nil)) != reader.expected {
			reader.failed = true
			return read, ErrSharedArtifactIntegrity
		}
		reader.verified = true
	}
	return read, err
}

func (reader *digestVerifyingReadCloser) Close() error {
	if reader == nil || reader.body == nil {
		return nil
	}
	if reader.closed {
		if reader.failed || !reader.verified {
			return ErrSharedArtifactIntegrity
		}
		return nil
	}
	reader.closed = true
	var verificationErr error
	if !reader.verified && !reader.failed {
		if _, err := io.Copy(io.Discard, reader); err != nil {
			verificationErr = err
		}
	}
	if reader.failed || !reader.verified {
		verificationErr = errors.Join(verificationErr, ErrSharedArtifactIntegrity)
	}
	return errors.Join(verificationErr, reader.body.Close())
}

// ArtifactRestoreDrillReceipt is redacted, deterministic evidence that bytes
// were read from the primary backend and written to a distinct recovery
// backend. EvidenceDigest detects hand editing but is not an approval signature.
type ArtifactRestoreDrillReceipt struct {
	SchemaVersion         string    `json:"schemaVersion"`
	Digest                string    `json:"digest"`
	Size                  int64     `json:"size"`
	SourceConfiguration   string    `json:"sourceConfigurationFingerprint"`
	RecoveryConfiguration string    `json:"recoveryConfigurationFingerprint"`
	SourceStorageRef      string    `json:"sourceStorageRef"`
	RecoveredStorageRef   string    `json:"recoveredStorageRef"`
	CompletedAt           time.Time `json:"completedAt"`
	EvidenceDigest        string    `json:"evidenceDigest"`
}

// RunArtifactRestoreDrill performs a real byte round-trip between two distinct
// configured backends. The caller should use a disposable recovery bucket or
// prefix and retain the receipt with independent CI/audit signing evidence.
func RunArtifactRestoreDrill(
	ctx context.Context,
	source *S3CompatibleArtifactStore,
	recovery *S3CompatibleArtifactStore,
	rawDigest string,
	completedAt time.Time,
) (ArtifactRestoreDrillReceipt, error) {
	if ctx == nil || source == nil || recovery == nil || completedAt.IsZero() {
		return ArtifactRestoreDrillReceipt{}, ErrArtifactRestoreDrill
	}
	digest, err := NormalizeSHA256(rawDigest)
	if err != nil {
		return ArtifactRestoreDrillReceipt{}, ErrArtifactRestoreDrill
	}
	sourceFingerprint, err := source.ConfigurationFingerprint()
	if err != nil {
		return ArtifactRestoreDrillReceipt{}, ErrArtifactRestoreDrill
	}
	recoveryFingerprint, err := recovery.ConfigurationFingerprint()
	if err != nil || sourceFingerprint == recoveryFingerprint {
		return ArtifactRestoreDrillReceipt{}, ErrArtifactRestoreDrill
	}
	stream, err := source.Open(ctx, digest)
	if err != nil {
		return ArtifactRestoreDrillReceipt{}, ErrArtifactRestoreDrill
	}
	location, putErr := recovery.Put(ctx, digest, stream)
	closeErr := stream.Close()
	if putErr != nil || closeErr != nil || location.Digest != digest || location.Size <= 0 {
		return ArtifactRestoreDrillReceipt{}, ErrArtifactRestoreDrill
	}
	receipt := ArtifactRestoreDrillReceipt{
		SchemaVersion: ArtifactRestoreReceiptSchema, Digest: digest, Size: location.Size,
		SourceConfiguration: sourceFingerprint, RecoveryConfiguration: recoveryFingerprint,
		SourceStorageRef: source.storageRef(digest), RecoveredStorageRef: location.StorageRef,
		CompletedAt: completedAt.UTC(),
	}
	receipt.EvidenceDigest, err = artifactRestoreReceiptDigest(receipt)
	if err != nil {
		return ArtifactRestoreDrillReceipt{}, ErrArtifactRestoreDrill
	}
	return receipt, nil
}

func ValidateArtifactRestoreDrillReceipt(receipt ArtifactRestoreDrillReceipt, sourceFingerprint string, now time.Time, maximumAge time.Duration) error {
	if receipt.SchemaVersion != ArtifactRestoreReceiptSchema || receipt.Size <= 0 || receipt.SourceConfiguration != sourceFingerprint ||
		receipt.SourceConfiguration == receipt.RecoveryConfiguration || receipt.SourceStorageRef == receipt.RecoveredStorageRef ||
		now.IsZero() || maximumAge <= 0 || receipt.CompletedAt.After(now.Add(time.Minute)) || now.Sub(receipt.CompletedAt) > maximumAge {
		return ErrArtifactRestoreDrill
	}
	digest, err := NormalizeSHA256(receipt.Digest)
	if err != nil || digest != receipt.Digest {
		return ErrArtifactRestoreDrill
	}
	want, err := artifactRestoreReceiptDigest(receipt)
	if err != nil || receipt.EvidenceDigest != want {
		return ErrArtifactRestoreDrill
	}
	return nil
}

func artifactRestoreReceiptDigest(receipt ArtifactRestoreDrillReceipt) (string, error) {
	receipt.EvidenceDigest = ""
	encoded, err := json.Marshal(receipt)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:]), nil
}

func (config S3ArtifactStoreConfig) String() string {
	fingerprint, err := config.ConfigurationFingerprint()
	if err != nil {
		return "s3-artifact-store:invalid"
	}
	return fmt.Sprintf("s3-artifact-store:%s", fingerprint)
}
