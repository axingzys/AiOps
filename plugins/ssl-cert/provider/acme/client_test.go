package acme

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"testing"
	"time"
)

func TestParseCertificatePEMDetectsKeyAlgorithm(t *testing.T) {
	tests := []struct {
		name       string
		privateKey crypto.Signer
		want       string
	}{
		{
			name:       "RSA 2048",
			privateKey: mustGenerateRSAKey(t, 2048),
			want:       "rsa2048",
		},
		{
			name:       "ECDSA P-256",
			privateKey: mustGenerateECDSAKey(t, elliptic.P256()),
			want:       "ec256",
		},
		{
			name:       "ECDSA P-384",
			privateKey: mustGenerateECDSAKey(t, elliptic.P384()),
			want:       "ec384",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			certPEM := mustCreateCertificatePEM(t, tt.privateKey)

			certInfo, err := ParseCertificatePEM(certPEM)
			if err != nil {
				t.Fatalf("ParseCertificatePEM() error = %v", err)
			}
			if certInfo.KeyAlgorithm != tt.want {
				t.Fatalf("KeyAlgorithm = %q, want %q", certInfo.KeyAlgorithm, tt.want)
			}
		})
	}
}

func mustGenerateRSAKey(t *testing.T, bits int) *rsa.PrivateKey {
	t.Helper()

	key, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		t.Fatalf("generate RSA key: %v", err)
	}
	return key
}

func mustGenerateECDSAKey(t *testing.T, curve elliptic.Curve) *ecdsa.PrivateKey {
	t.Helper()

	key, err := ecdsa.GenerateKey(curve, rand.Reader)
	if err != nil {
		t.Fatalf("generate ECDSA key: %v", err)
	}
	return key
}

func mustCreateCertificatePEM(t *testing.T, privateKey crypto.Signer) string {
	t.Helper()

	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "example.com"},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(time.Hour),
		DNSNames:     []string{"example.com"},
	}

	der, err := x509.CreateCertificate(rand.Reader, template, template, privateKey.Public(), privateKey)
	if err != nil {
		t.Fatalf("create certificate: %v", err)
	}

	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}
