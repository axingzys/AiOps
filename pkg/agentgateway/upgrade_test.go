package agentgateway

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"regexp"
	"strings"
	"testing"
)

func TestCurrentGatewayVersionFormat(t *testing.T) {
	if !ValidGatewayVersion(CurrentVersion) {
		t.Fatalf("CurrentVersion %q failed ValidGatewayVersion", CurrentVersion)
	}
	if !regexp.MustCompile(`^\d+\.\d+\.\d+$`).MatchString(CurrentVersion) {
		t.Fatalf("CurrentVersion %q should use semantic version X.Y.Z", CurrentVersion)
	}
}

func TestSignedGatewayRelease(t *testing.T) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	key, fingerprint, err := ParseGatewayReleaseKey(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
	if err != nil || !ValidGatewayDigest(fingerprint) {
		t.Fatalf("parse public key: %q %v", fingerprint, err)
	}
	valid := GatewayRelease{Product: "opshub-site-gateway", Protocol: 1, OS: "windows", Arch: "amd64",
		Version: "dev-target", Size: 2048, Digest: strings.Repeat("a", 64)}
	manifest, err := json.Marshal(valid)
	if err != nil {
		t.Fatal(err)
	}
	signature := ed25519.Sign(private, manifest)
	release := SignedGatewayRelease{Manifest: manifest, Signature: signature}
	if actual, err := release.Verify(key); err != nil || actual != valid {
		t.Fatalf("signed release = %+v, %v", actual, err)
	}

	t.Run("tampered version", func(t *testing.T) {
		release.Manifest = []byte(strings.ReplaceAll(string(manifest), "dev-target", "dev-other"))
		if _, err := release.Verify(key); err == nil {
			t.Fatal("accepted a changed manifest")
		}
	})
	t.Run("signed wrong target", func(t *testing.T) {
		valid.Arch = "arm64"
		data, err := json.Marshal(valid)
		if err != nil {
			t.Fatal(err)
		}
		release = SignedGatewayRelease{Manifest: data, Signature: ed25519.Sign(private, data)}
		if _, err := release.Verify(key); err == nil {
			t.Fatal("accepted a release for another architecture")
		}
	})
}
