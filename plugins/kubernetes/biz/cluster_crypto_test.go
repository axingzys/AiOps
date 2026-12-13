package biz

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"strings"
	"testing"
)

const legacyEncryptionKeyForTest = "opshub-k8s-encrypt-key-32bytes!!"

func TestKubeConfigEncryptionUsesFreshNonces(t *testing.T) {
	const content = "synthetic kubeconfig"
	result, err := encryptKubeConfig(content)
	if err != nil {
		t.Fatal(err)
	}
	second, err := encryptKubeConfig(content)
	if err != nil {
		t.Fatal(err)
	}
	if result == second {
		t.Fatal("two writes produced identical ciphertext")
	}
	for _, encrypted := range []string{result, second} {
		value, err := DecryptKubeConfig(encrypted)
		if err != nil || value != content {
			t.Fatalf("decrypt new ciphertext: %v", err)
		}
	}

	t.Setenv("OPSHUB_K8S_KUBECONFIG_KEY", "0123456789abcdef0123456789abcdef")
	v2Ciphertext, err := encryptKubeConfig(content)
	if err != nil || !strings.HasPrefix(v2Ciphertext, "k8s:enc:v2:") {
		t.Fatalf("expected v2 envelope, got %q err=%v", v2Ciphertext, err)
	}
	if got, err := DecryptKubeConfig(v2Ciphertext); err != nil || got != content {
		t.Fatalf("decrypt v2 ciphertext: got %q err=%v", got, err)
	}

	block, err := aes.NewCipher([]byte(legacyEncryptionKeyForTest))
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	oldNonce := make([]byte, gcm.NonceSize())
	legacy := base64.StdEncoding.EncodeToString(gcm.Seal(oldNonce, oldNonce, []byte(content), nil))
	value, err := DecryptKubeConfig(legacy)
	if err != nil || value != content {
		t.Fatalf("decrypt legacy ciphertext: %v", err)
	}
}
