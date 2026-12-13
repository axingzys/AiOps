//go:build artifactstoreintegration

package capability

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// TestS3CompatibleArtifactStoreIntegration is opt-in and intended only for a
// disposable S3-compatible service. It never logs credential environment
// variables and refuses buckets/prefixes that are not explicitly test-scoped.
func TestS3CompatibleArtifactStoreIntegration(t *testing.T) {
	endpoint := requireArtifactIntegrationEnv(t, "OPSHUB_ARTIFACT_STORE_ENDPOINT")
	accessKey := requireArtifactIntegrationEnv(t, "OPSHUB_ARTIFACT_STORE_ACCESS_KEY")
	secretKey := requireArtifactIntegrationEnv(t, "OPSHUB_ARTIFACT_STORE_SECRET_KEY")
	primaryBucket := requireArtifactIntegrationEnv(t, "OPSHUB_ARTIFACT_STORE_PRIMARY_BUCKET")
	recoveryBucket := requireArtifactIntegrationEnv(t, "OPSHUB_ARTIFACT_STORE_RECOVERY_BUCKET")
	primaryPrefix := requireArtifactIntegrationEnv(t, "OPSHUB_ARTIFACT_STORE_PRIMARY_PREFIX")
	recoveryPrefix := requireArtifactIntegrationEnv(t, "OPSHUB_ARTIFACT_STORE_RECOVERY_PREFIX")
	region := strings.TrimSpace(os.Getenv("OPSHUB_ARTIFACT_STORE_REGION"))
	if region == "" {
		region = "us-east-1"
	}
	if !testScopedArtifactCoordinate(primaryBucket) || !testScopedArtifactCoordinate(recoveryBucket) ||
		!testScopedArtifactCoordinate(primaryPrefix) || !testScopedArtifactCoordinate(recoveryPrefix) ||
		(primaryBucket == recoveryBucket && primaryPrefix == recoveryPrefix) {
		t.Fatal("integration buckets/prefixes must be distinct and contain test or ci")
	}
	parsedEndpoint, err := url.Parse(endpoint)
	if err != nil || (parsedEndpoint.Scheme != "http" && parsedEndpoint.Scheme != "https") || parsedEndpoint.Host == "" {
		t.Fatal("OPSHUB_ARTIFACT_STORE_ENDPOINT is invalid")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	awsConfig, err := awsconfig.LoadDefaultConfig(ctx,
		awsconfig.WithRegion(region),
		awsconfig.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(accessKey, secretKey, "")),
	)
	if err != nil {
		t.Fatal("load isolated S3-compatible client configuration")
	}
	client := s3.NewFromConfig(awsConfig, func(options *s3.Options) {
		options.BaseEndpoint = aws.String(endpoint)
		options.UsePathStyle = true
	})
	ensureArtifactIntegrationBucket(t, ctx, client, primaryBucket)
	ensureArtifactIntegrationBucket(t, ctx, client, recoveryBucket)

	encryption := strings.TrimSpace(os.Getenv("OPSHUB_ARTIFACT_STORE_SSE"))
	if encryption != "" && encryption != string(types.ServerSideEncryptionAes256) && encryption != string(types.ServerSideEncryptionAwsKms) {
		t.Fatal("OPSHUB_ARTIFACT_STORE_SSE must be AES256, aws:kms, or empty for disposable tests")
	}
	base := S3ArtifactStoreConfig{
		Environment: "test", Backend: ArtifactBackendMinIO, Endpoint: endpoint, Region: region,
		CredentialRef:        "opshub-secret://tenants/integration-test/secrets/artifact-store?version=1",
		ServerSideEncryption: encryption, KMSKeyID: strings.TrimSpace(os.Getenv("OPSHUB_ARTIFACT_STORE_KMS_KEY_ID")),
		MaximumArtifactBytes: 2 << 20, RetentionDays: 1, RevisionRetentionDays: 1, Shared: true,
		AllowInsecureEndpointForTests: parsedEndpoint.Scheme == "http", AllowUnencryptedForTests: encryption == "",
	}
	primaryConfig := base
	primaryConfig.Bucket, primaryConfig.Prefix = primaryBucket, primaryPrefix
	recoveryConfig := base
	recoveryConfig.Bucket, recoveryConfig.Prefix = recoveryBucket, recoveryPrefix
	primary, err := NewS3CompatibleArtifactStore(client, primaryConfig)
	if err != nil {
		t.Fatalf("construct primary artifact store: %v", err)
	}
	recovery, err := NewS3CompatibleArtifactStore(client, recoveryConfig)
	if err != nil {
		t.Fatalf("construct recovery artifact store: %v", err)
	}

	payload := make([]byte, 256<<10)
	if _, err := rand.Read(payload); err != nil {
		t.Fatal(err)
	}
	digestBytes := sha256.Sum256(payload)
	digest := hex.EncodeToString(digestBytes[:])
	primaryLocation, err := primary.Put(ctx, digest, bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("primary Put/Head/Get verification failed: %v", err)
	}
	stream, err := primary.OpenImmutableArtifact(ctx, primaryLocation.StorageRef)
	if err != nil {
		t.Fatalf("open immutable primary artifact: %v", err)
	}
	readBack, readErr := io.ReadAll(stream)
	closeErr := stream.Close()
	if readErr != nil || closeErr != nil || !bytes.Equal(readBack, payload) {
		t.Fatalf("primary full-byte verification failed: %v/%v", readErr, closeErr)
	}

	completedAt := time.Now().UTC()
	receipt, err := RunArtifactRestoreDrill(ctx, primary, recovery, digest, completedAt)
	if err != nil {
		t.Fatalf("primary to recovery restore drill: %v", err)
	}
	primaryFingerprint, _ := primary.ConfigurationFingerprint()
	if err := ValidateArtifactRestoreDrillReceipt(receipt, primaryFingerprint, completedAt, time.Hour); err != nil {
		t.Fatalf("validate restore receipt: %v", err)
	}
	encoded, err := json.MarshalIndent(receipt, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if evidencePath := strings.TrimSpace(os.Getenv("OPSHUB_ARTIFACT_STORE_EVIDENCE_PATH")); evidencePath != "" {
		absolute, err := filepath.Abs(evidencePath)
		if err != nil || absolute == string(filepath.Separator) || filepath.Dir(absolute) == string(filepath.Separator) {
			t.Fatal("OPSHUB_ARTIFACT_STORE_EVIDENCE_PATH must be a narrow absolute path")
		}
		if err := os.WriteFile(absolute, append(encoded, '\n'), 0o440); err != nil {
			t.Fatalf("write redacted restore evidence: %v", err)
		}
		t.Logf("redacted restore evidence written to %s", absolute)
	} else {
		t.Logf("restore receipt sha256=%s", receipt.EvidenceDigest)
	}
}

func requireArtifactIntegrationEnv(t *testing.T, name string) string {
	t.Helper()
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		t.Skipf("%s is required for the opt-in artifact store integration test", name)
	}
	return value
}

func testScopedArtifactCoordinate(value string) bool {
	value = strings.ToLower(value)
	return strings.Contains(value, "test") || strings.Contains(value, "ci")
}

func ensureArtifactIntegrationBucket(t *testing.T, ctx context.Context, client *s3.Client, bucket string) {
	t.Helper()
	if _, err := client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(bucket)}); err == nil {
		return
	}
	if _, err := client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String(bucket)}); err != nil {
		t.Fatal("create disposable integration bucket failed")
	}
	if _, err := client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(bucket)}); err != nil {
		t.Fatal("disposable integration bucket is not reachable")
	}
}
