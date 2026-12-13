package main

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
)

func TestGatewayCheckAndEnrollmentPreserveIdentityUntilRegistration(t *testing.T) {
	const siteURL = "https://127.0.0.1"
	const token = "test-once-token"
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case agentgateway.PublicPath + "/health":
			if r.Method != http.MethodGet || r.Header.Get("Authorization") != "" {
				t.Errorf("unexpected preflight request %s", r.Method)
			}
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]int{"code": http.StatusUnauthorized})
		case agentgateway.PublicPath + "/enroll":
			var request map[string]string
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Errorf("invalid enrollment body: %v", err)
			}
			if request["siteUrl"] != siteURL || request["enrollmentToken"] != token {
				t.Error("enrollment must verify the site address alongside the token")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": agentgateway.Identity{ID: 1, URL: siteURL, Token: "test-runtime-token"},
			})
		default:
			t.Errorf("one-shot command unexpectedly requested %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	root := t.TempDir()
	writeFile := func(name string, content []byte) string {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, content, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	certificate := upstream.TLS.Certificates[0]
	cert := writeFile("cert.pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate.Certificate[0]}))
	private, err := x509.MarshalPKCS8PrivateKey(certificate.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	identityPath := filepath.Join(root, "identity.json")
	cfg := gatewayConfig{
		CentralURL: upstream.URL, SiteURL: siteURL, Listen: "127.0.0.1:0",
		CertFile: cert, CentralCAFile: cert, IdentityFile: identityPath,
		KeyFile: writeFile("key.pem", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private})),
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	configPath := writeFile("config.json", data)
	if err := run(context.Background(), gatewayOptions{configPath: configPath, checkOnly: true}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(identityPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("preflight must not write identity, got %v", err)
	}
	tokenFile := writeFile("token.txt", []byte("\uFEFF"+token+"\r\n"))
	if err := run(context.Background(), gatewayOptions{configPath: configPath, enrollFile: tokenFile, enrollOnly: true}, nil); err != nil {
		t.Fatal(err)
	}
	var identity agentgateway.Identity
	if err := readJSONFile(identityPath, &identity); err != nil {
		t.Fatal(err)
	}
	if identity.ID != 1 || identity.Token != "test-runtime-token" || identity.URL != siteURL {
		t.Fatal("one-shot enrollment did not persist the runtime identity")
	}
}
