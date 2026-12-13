package server

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"testing"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
)

func TestCredentialSSHAuthMethodsSupportsKeyAliasesAndPassphrase(t *testing.T) {
	privateKey, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatalf("generate private key: %v", err)
	}

	const passphrase = "test-passphrase"
	block, err := x509.EncryptPEMBlock(
		rand.Reader,
		"RSA PRIVATE KEY",
		x509.MarshalPKCS1PrivateKey(privateKey),
		[]byte(passphrase),
		x509.PEMCipherAES256,
	)
	if err != nil {
		t.Fatalf("encrypt private key: %v", err)
	}

	tests := []struct {
		name       string
		credential *assetbiz.Credential
	}{
		{
			name: "key with passphrase",
			credential: &assetbiz.Credential{
				Type:       "key",
				PrivateKey: string(pem.EncodeToMemory(block)),
				Passphrase: passphrase,
			},
		},
		{
			name: "private_key without passphrase",
			credential: &assetbiz.Credential{
				Type: "private_key",
				PrivateKey: string(pem.EncodeToMemory(&pem.Block{
					Type:  "RSA PRIVATE KEY",
					Bytes: x509.MarshalPKCS1PrivateKey(privateKey),
				})),
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			authMethods, err := credentialSSHAuthMethods(test.credential)
			if err != nil {
				t.Fatalf("build SSH auth methods: %v", err)
			}
			if len(authMethods) != 1 {
				t.Fatalf("expected one SSH auth method, got %d", len(authMethods))
			}
		})
	}
}
