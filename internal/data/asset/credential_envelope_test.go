package asset

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func writeTestCredentialKeyring(t *testing.T, path, activeKeyID string, keys map[string][]byte) {
	t.Helper()
	encodedKeys := make(map[string]string, len(keys))
	for keyID, key := range keys {
		encodedKeys[keyID] = base64.StdEncoding.EncodeToString(key)
	}
	raw, err := json.Marshal(&credentialFileKeyring{ActiveKeyID: activeKeyID, Keys: encodedKeys})
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
}

func TestCredentialEnvelopeV2EncryptDecryptRoundTrip(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	keyring := credentialFileKeyring{
		ActiveKeyID: "test-key",
		Keys: map[string]string{
			"test-key": base64.StdEncoding.EncodeToString(key),
		},
	}
	raw, err := json.Marshal(&keyring)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	path := filepath.Join(t.TempDir(), "credential-keyring.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	t.Setenv("OPSHUB_CREDENTIAL_KEYRING_FILE", path)

	repo := &credentialRepo{}
	encoded, err := repo.encryptEnvelopeV2(context.Background(), 42, "password", "correct-horse-battery-staple")
	if err != nil {
		t.Fatalf("encryptEnvelopeV2() error = %v", err)
	}
	if !strings.HasPrefix(encoded, credentialEnvelopePrefixV2) {
		t.Fatalf("ciphertext %q does not use V2 envelope", encoded)
	}
	if strings.Contains(encoded, "correct-horse-battery-staple") {
		t.Fatal("ciphertext contains plaintext")
	}
	plaintext, err := repo.decryptWithScope(context.Background(), 42, "password", encoded)
	if err != nil {
		t.Fatalf("decryptWithScope() error = %v", err)
	}
	if plaintext != "correct-horse-battery-staple" {
		t.Fatalf("decrypted value = %q", plaintext)
	}
	if _, err := repo.decryptWithScope(context.Background(), 43, "password", encoded); err == nil {
		t.Fatal("ciphertext decrypted with the wrong credential scope")
	}
	if _, err := repo.decryptWithScope(context.Background(), 42, "private_key", encoded); err == nil {
		t.Fatal("ciphertext decrypted with the wrong field scope")
	}
}

func TestCredentialEnvelopeRewrapsToActiveKey(t *testing.T) {
	oldKey := []byte("0123456789abcdef0123456789abcdef")
	newKey := []byte("abcdef0123456789abcdef0123456789")
	path := filepath.Join(t.TempDir(), "credential-keyring.json")
	writeTestCredentialKeyring(t, path, "old-key", map[string][]byte{"old-key": oldKey})
	t.Setenv("OPSHUB_CREDENTIAL_KEYRING_FILE", path)

	repo := &credentialRepo{}
	encoded, err := repo.encryptEnvelopeV2(context.Background(), 42, "password", "rotated-secret")
	if err != nil {
		t.Fatalf("encryptEnvelopeV2() error = %v", err)
	}
	writeTestCredentialKeyring(t, path, "new-key", map[string][]byte{"old-key": oldKey, "new-key": newKey})

	rewrapped, changed, err := rewrapCredentialEnvelopeV2(context.Background(), 42, "password", encoded, "new-key", newKey)
	if err != nil {
		t.Fatalf("rewrapCredentialEnvelopeV2() error = %v", err)
	}
	if !changed {
		t.Fatal("old envelope was not rewrapped")
	}
	envelope, err := parseCredentialEnvelopeV2(rewrapped)
	if err != nil || envelope.KeyID != "new-key" {
		t.Fatalf("rewrapped key id = %q, error = %v", envelope.KeyID, err)
	}
	writeTestCredentialKeyring(t, path, "new-key", map[string][]byte{"new-key": newKey})
	plaintext, err := repo.decryptWithScope(context.Background(), 42, "password", rewrapped)
	if err != nil || plaintext != "rotated-secret" {
		t.Fatalf("decrypt rewrapped envelope = %q, error = %v", plaintext, err)
	}
}

func TestCredentialRuntimeRejectsLegacyCiphertext(t *testing.T) {
	legacyKey := []byte("0123456789abcdef0123456789abcdef")
	block, err := aes.NewCipher(legacyKey)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		t.Fatal(err)
	}
	encoded := base64.StdEncoding.EncodeToString(gcm.Seal(nonce, nonce, []byte("legacy-secret"), nil))
	if plaintext, err := decryptLegacyCredentialCiphertext(encoded, legacyKey); err != nil || plaintext != "legacy-secret" {
		t.Fatalf("controlled legacy decrypt = %q, error = %v", plaintext, err)
	}
	if _, err := (&credentialRepo{}).decryptWithScope(context.Background(), 42, "password", encoded); err == nil {
		t.Fatal("runtime path accepted legacy ciphertext")
	}
}

func TestCredentialMetadataUpdateDoesNotWriteSecretColumns(t *testing.T) {
	db, err := gorm.Open(mysql.New(mysql.Config{
		DSN:                       "gorm:gorm@tcp(localhost:9910)/gorm?charset=utf8&parseTime=True&loc=Local",
		SkipInitializeWithVersion: true,
	}), &gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatalf("gorm.Open() error = %v", err)
	}
	var statement string
	if err := db.Callback().Update().After("gorm:update").Register("test:capture_credential_update", func(tx *gorm.DB) {
		statement = tx.Statement.SQL.String()
	}); err != nil {
		t.Fatalf("register callback error = %v", err)
	}
	repo := &credentialRepo{db: db}
	err = repo.Update(context.Background(), &assetbiz.Credential{
		ID:           9,
		Name:         "metadata only",
		Protocol:     "ssh",
		Type:         "password",
		Category:     assetbiz.CredentialCategoryHost,
		TargetType:   "linux",
		AuthMethod:   assetbiz.CredentialAuthPassword,
		Status:       assetbiz.CredentialStatusEnabled,
		VerifyStatus: assetbiz.CredentialVerifyHealthy,
		Password:     "opshub:enc:v2:existing-ciphertext",
	})
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	for _, secretColumn := range []string{"`password`", "`private_key`", "`passphrase`"} {
		if strings.Contains(statement, secretColumn) {
			t.Fatalf("metadata-only SQL unexpectedly writes %s: %s", secretColumn, statement)
		}
	}
}
