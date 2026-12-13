package asset

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/pem"
	"testing"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"golang.org/x/crypto/ssh"
)

func TestParseTerminalPrivateKeyUsesCredentialPassphrase(t *testing.T) {
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate private key: %v", err)
	}

	const passphrase = "dedicated-private-key-passphrase"
	block, err := ssh.MarshalPrivateKeyWithPassphrase(privateKey, "terminal-test", []byte(passphrase))
	if err != nil {
		t.Fatalf("marshal encrypted private key: %v", err)
	}
	encodedKey := pem.EncodeToMemory(block)

	credential := &assetbiz.Credential{
		Type:       "key",
		PrivateKey: string(encodedKey),
		Password:   "unrelated-login-password",
		Passphrase: passphrase,
	}
	if _, err := parseTerminalPrivateKey(credential); err != nil {
		t.Fatalf("parse key with credential passphrase: %v", err)
	}

	credential.Password = passphrase
	credential.Passphrase = ""
	if _, err := parseTerminalPrivateKey(credential); err == nil {
		t.Fatal("encrypted key unexpectedly used credential password as its passphrase")
	}
}
