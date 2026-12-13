package capability

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

func TestS3ArtifactStoreProductionConfigurationFailsClosed(t *testing.T) {
	valid := testS3ArtifactConfig("primary")
	valid.Environment = "production"
	if err := valid.ValidateProduction(); err != nil {
		t.Fatalf("valid production configuration: %v", err)
	}

	tests := []struct {
		name   string
		mutate func(*S3ArtifactStoreConfig)
	}{
		{"local environment", func(config *S3ArtifactStoreConfig) { config.Environment = "kind" }},
		{"not shared", func(config *S3ArtifactStoreConfig) { config.Shared = false }},
		{"plaintext endpoint", func(config *S3ArtifactStoreConfig) { config.Endpoint = "http://minio.internal.test" }},
		{"endpoint credentials", func(config *S3ArtifactStoreConfig) { config.Endpoint = "https://user:password@minio.internal.test" }},
		{"missing immutable credential ref", func(config *S3ArtifactStoreConfig) { config.CredentialRef = "" }},
		{"inline credential", func(config *S3ArtifactStoreConfig) { config.CredentialRef = "AKIA-not-a-reference" }},
		{"kubernetes credential ref", func(config *S3ArtifactStoreConfig) {
			config.CredentialRef = "k8s-secret://clusters/c/namespaces/n/secrets/s?resourceVersion=1"
		}},
		{"under retained", func(config *S3ArtifactStoreConfig) { config.RetentionDays = config.RevisionRetentionDays - 1 }},
		{"missing encryption", func(config *S3ArtifactStoreConfig) { config.ServerSideEncryption = "" }},
		{"kms without key", func(config *S3ArtifactStoreConfig) {
			config.ServerSideEncryption = string(types.ServerSideEncryptionAwsKms)
			config.KMSKeyID = ""
		}},
		{"unsafe prefix", func(config *S3ArtifactStoreConfig) { config.Prefix = "capability/../artifacts" }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			config := valid
			test.mutate(&config)
			if err := config.ValidateProduction(); !errors.Is(err, ErrSharedArtifactConfiguration) {
				t.Fatalf("ValidateProduction error = %v", err)
			}
		})
	}
}

func TestS3ArtifactStoreWritesOnceAndVerifiesEveryByte(t *testing.T) {
	ctx := context.Background()
	client := newMemoryS3Client()
	store, err := NewS3CompatibleArtifactStore(client, testS3ArtifactConfig("primary"))
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("immutable production chart")
	digestBytes := sha256.Sum256(payload)
	digest := hex.EncodeToString(digestBytes[:])
	location, err := store.Put(ctx, "sha256:"+digest, bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	if location.Digest != digest || location.Size != int64(len(payload)) ||
		location.StorageRef != "s3://opshub-capability-test/capability/primary/sha256/"+digest[:2]+"/"+digest {
		t.Fatalf("unexpected location: %#v", location)
	}
	reader, err := store.OpenImmutableArtifact(ctx, location.StorageRef)
	if err != nil {
		t.Fatal(err)
	}
	read, err := io.ReadAll(reader)
	closeErr := reader.Close()
	if err != nil || closeErr != nil || !bytes.Equal(read, payload) {
		t.Fatalf("read = %q, %v/%v", read, err, closeErr)
	}
	partial, err := store.Open(ctx, digest)
	if err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, 3)
	if _, err := partial.Read(buffer); err != nil {
		t.Fatal(err)
	}
	if err := partial.Close(); err != nil {
		t.Fatalf("partial read Close must drain and verify: %v", err)
	}
	// The second Put follows the conditional-write conflict path and succeeds
	// only because the existing bytes and metadata verify completely.
	if _, err := store.Put(ctx, digest, bytes.NewReader(payload)); err != nil {
		t.Fatalf("idempotent Put: %v", err)
	}
	if client.putCalls != 2 {
		t.Fatalf("PutObject calls = %d", client.putCalls)
	}
	if _, err := store.OpenImmutableArtifact(ctx, "s3://other-bucket/capability/primary/sha256/"+digest[:2]+"/"+digest); !errors.Is(err, ErrSharedArtifactIntegrity) {
		t.Fatalf("cross-bucket reference error = %v", err)
	}
}

func TestS3ArtifactStoreRejectsTamperingAndOversize(t *testing.T) {
	ctx := context.Background()
	client := newMemoryS3Client()
	config := testS3ArtifactConfig("primary")
	config.MaximumArtifactBytes = 8
	store, err := NewS3CompatibleArtifactStore(client, config)
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("12345678")
	digestBytes := sha256.Sum256(payload)
	digest := hex.EncodeToString(digestBytes[:])
	location, err := store.Put(ctx, digest, bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	client.tamper(location.StorageRef, store.config.Bucket, store.keyFor(digest), []byte("87654321"))
	reader, err := store.Open(ctx, digest)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(reader); !errors.Is(err, ErrSharedArtifactIntegrity) {
		t.Fatalf("tampered read error = %v", err)
	}
	_ = reader.Close()
	partial, err := store.Open(ctx, digest)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := partial.Read(make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	if err := partial.Close(); !errors.Is(err, ErrSharedArtifactIntegrity) {
		t.Fatalf("tampered partial read Close error = %v", err)
	}

	tooLarge := []byte("123456789")
	tooLargeDigest := sha256.Sum256(tooLarge)
	if _, err := store.Put(ctx, hex.EncodeToString(tooLargeDigest[:]), bytes.NewReader(tooLarge)); !errors.Is(err, ErrSharedArtifactIntegrity) {
		t.Fatalf("oversize error = %v", err)
	}
}

func TestArtifactRestoreDrillUsesDistinctRecoveryBackendAndValidatesReceipt(t *testing.T) {
	ctx := context.Background()
	primary, err := NewS3CompatibleArtifactStore(newMemoryS3Client(), testS3ArtifactConfig("primary"))
	if err != nil {
		t.Fatal(err)
	}
	recovery, err := NewS3CompatibleArtifactStore(newMemoryS3Client(), testS3ArtifactConfig("recovery-drill"))
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("artifact retained for immutable revision")
	digestBytes := sha256.Sum256(payload)
	digest := hex.EncodeToString(digestBytes[:])
	if _, err := primary.Put(ctx, digest, bytes.NewReader(payload)); err != nil {
		t.Fatal(err)
	}
	completedAt := time.Date(2026, 9, 5, 6, 0, 0, 0, time.UTC)
	receipt, err := RunArtifactRestoreDrill(ctx, primary, recovery, digest, completedAt)
	if err != nil {
		t.Fatal(err)
	}
	fingerprint, _ := primary.ConfigurationFingerprint()
	if err := ValidateArtifactRestoreDrillReceipt(receipt, fingerprint, completedAt.Add(time.Hour), 24*time.Hour); err != nil {
		t.Fatalf("receipt validation: %v", err)
	}
	if receipt.SourceConfiguration == receipt.RecoveryConfiguration || receipt.SourceStorageRef == receipt.RecoveredStorageRef {
		t.Fatalf("restore was not isolated: %#v", receipt)
	}

	tampered := receipt
	tampered.Size++
	if err := ValidateArtifactRestoreDrillReceipt(tampered, fingerprint, completedAt.Add(time.Hour), 24*time.Hour); !errors.Is(err, ErrArtifactRestoreDrill) {
		t.Fatalf("tampered receipt error = %v", err)
	}
	if err := ValidateArtifactRestoreDrillReceipt(receipt, fingerprint, completedAt.Add(25*time.Hour), 24*time.Hour); !errors.Is(err, ErrArtifactRestoreDrill) {
		t.Fatalf("stale receipt error = %v", err)
	}
	if _, err := RunArtifactRestoreDrill(ctx, primary, primary, digest, completedAt); !errors.Is(err, ErrArtifactRestoreDrill) {
		t.Fatalf("same-backend drill error = %v", err)
	}
}

func testS3ArtifactConfig(prefix string) S3ArtifactStoreConfig {
	return S3ArtifactStoreConfig{
		Environment: "test", Backend: ArtifactBackendMinIO, Endpoint: "https://minio.internal.test", Region: "us-east-1",
		Bucket: "opshub-capability-test", Prefix: "capability/" + prefix,
		CredentialRef:        "opshub-secret://tenants/platform/secrets/artifact-store?version=7",
		CASecretRef:          "opshub-secret://tenants/platform/secrets/artifact-store-ca?version=3",
		ServerSideEncryption: string(types.ServerSideEncryptionAes256), MaximumArtifactBytes: 1 << 20,
		RetentionDays: 180, RevisionRetentionDays: 180, Shared: true,
	}
}

type memoryS3Object struct {
	content    []byte
	metadata   map[string]string
	encryption types.ServerSideEncryption
	kmsKeyID   *string
}

type memoryS3Client struct {
	mu       sync.Mutex
	objects  map[string]memoryS3Object
	putCalls int
}

func newMemoryS3Client() *memoryS3Client {
	return &memoryS3Client{objects: map[string]memoryS3Object{}}
}

func (client *memoryS3Client) PutObject(_ context.Context, input *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	client.mu.Lock()
	defer client.mu.Unlock()
	client.putCalls++
	key := aws.ToString(input.Bucket) + "/" + aws.ToString(input.Key)
	if _, exists := client.objects[key]; exists && aws.ToString(input.IfNoneMatch) == "*" {
		return nil, errors.New("precondition failed")
	}
	content, err := io.ReadAll(input.Body)
	if err != nil {
		return nil, err
	}
	metadata := make(map[string]string, len(input.Metadata))
	for name, value := range input.Metadata {
		metadata[name] = value
	}
	client.objects[key] = memoryS3Object{
		content: append([]byte(nil), content...), metadata: metadata, encryption: input.ServerSideEncryption,
		kmsKeyID: cloneStringPointer(input.SSEKMSKeyId),
	}
	return &s3.PutObjectOutput{ServerSideEncryption: input.ServerSideEncryption, SSEKMSKeyId: cloneStringPointer(input.SSEKMSKeyId)}, nil
}

func (client *memoryS3Client) GetObject(_ context.Context, input *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	client.mu.Lock()
	defer client.mu.Unlock()
	item, exists := client.objects[aws.ToString(input.Bucket)+"/"+aws.ToString(input.Key)]
	if !exists {
		return nil, errors.New("not found")
	}
	length := int64(len(item.content))
	return &s3.GetObjectOutput{
		Body: io.NopCloser(bytes.NewReader(append([]byte(nil), item.content...))), ContentLength: &length,
		Metadata: cloneStringMap(item.metadata), ServerSideEncryption: item.encryption, SSEKMSKeyId: cloneStringPointer(item.kmsKeyID),
	}, nil
}

func (client *memoryS3Client) HeadObject(_ context.Context, input *s3.HeadObjectInput, _ ...func(*s3.Options)) (*s3.HeadObjectOutput, error) {
	client.mu.Lock()
	defer client.mu.Unlock()
	item, exists := client.objects[aws.ToString(input.Bucket)+"/"+aws.ToString(input.Key)]
	if !exists {
		return nil, errors.New("not found")
	}
	length := int64(len(item.content))
	return &s3.HeadObjectOutput{
		ContentLength: &length, Metadata: cloneStringMap(item.metadata), ServerSideEncryption: item.encryption,
		SSEKMSKeyId: cloneStringPointer(item.kmsKeyID),
	}, nil
}

func (client *memoryS3Client) tamper(_ string, bucket, key string, contents []byte) {
	client.mu.Lock()
	defer client.mu.Unlock()
	item := client.objects[bucket+"/"+key]
	item.content = append([]byte(nil), contents...)
	client.objects[bucket+"/"+key] = item
}

func cloneStringMap(source map[string]string) map[string]string {
	result := make(map[string]string, len(source))
	for key, value := range source {
		result[key] = value
	}
	return result
}

func cloneStringPointer(source *string) *string {
	if source == nil {
		return nil
	}
	value := *source
	return &value
}
