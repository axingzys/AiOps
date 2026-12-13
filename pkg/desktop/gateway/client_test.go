package gateway

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

var testKeyOnce sync.Once
var testKey *rsa.PrivateKey

func keyForTest(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	testKeyOnce.Do(func() {
		var err error
		testKey, err = rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			panic(err)
		}
	})
	return testKey
}
func keyFileForTest(t *testing.T) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "provisioner.key")
	if err := os.WriteFile(file, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(keyForTest(t))}), 0600); err != nil {
		t.Fatal(err)
	}
	return file
}
func clientForTest(t *testing.T, serverURL string) *Client {
	t.Helper()
	c, err := NewClient(Config{BaseURL: serverURL, ProvisionerPrivateKeyFile: keyFileForTest(t), TokenTTL: time.Minute, SessionTTLMinutes: 240})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}
func verifyTestToken(t *testing.T, encoded, contentType string) jwt.MapClaims {
	t.Helper()
	token, err := jwt.Parse(encoded, func(token *jwt.Token) (any, error) { return &keyForTest(t).PublicKey, nil }, jwt.WithValidMethods([]string{"RS256"}), jwt.WithExpirationRequired())
	if err != nil || !token.Valid {
		t.Fatalf("invalid signed token: %v", err)
	}
	if token.Header["cty"] != contentType {
		t.Fatalf("wrong content type: %v", token.Header["cty"])
	}
	claims := token.Claims.(jwt.MapClaims)
	if _, err := uuid.Parse(claims["jti"].(string)); err != nil {
		t.Fatal("missing UUID jti")
	}
	return claims
}

func TestPrepareProvisionsTargetSecretAndReturnsOnlySyntheticCredentials(t *testing.T) {
	id := uuid.NewString()
	var issuedToken string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/jet/preflight" || r.URL.RawQuery != "" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		scope := verifyTestToken(t, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), "SCOPE")
		if scope["scope"] != "gateway.preflight" {
			t.Error("incorrect preflight scope")
		}
		var operations []provisionOperation
		if err := json.NewDecoder(r.Body).Decode(&operations); err != nil || len(operations) != 1 {
			t.Fatalf("invalid preflight request: %v", err)
		}
		op := operations[0]
		if op.Kind != "provision-credentials" || op.TimeToLive != 60 {
			t.Errorf("incorrect provisioning kind or expiry")
		}
		if op.Target.Username != `LAB\Administrator` || op.Target.Password != "real-windows-secret" {
			t.Error("target credentials not forwarded")
		}
		if op.Proxy.Username == op.Target.Username || op.Proxy.Password == op.Target.Password || len(op.Proxy.Password) < 32 {
			t.Error("proxy credentials must be independent random values")
		}
		if op.Target.Kind != "username-password" || op.Proxy.Kind != "username-password" {
			t.Error("incorrect credential kind")
		}
		claims := verifyTestToken(t, op.Token, "ASSOCIATION")
		for key, want := range map[string]any{"jet_aid": id, "jet_ap": "rdp", "jet_cm": "fwd", "dst_hst": "192.168.1.9:3389", "jet_rec": "none", "jet_ttl": float64(240), "jet_reuse": float64(0)} {
			if claims[key] != want {
				t.Errorf("claim %s=%v want %v", key, claims[key], want)
			}
		}
		if claims["exp"].(float64)-claims["nbf"].(float64) != 65 {
			t.Error("token TTL and session duration were confused")
		}
		issuedToken = op.Token
		_ = json.NewEncoder(w).Encode([]preflightResponse{{OperationID: op.ID, Kind: "ack"}})
	}))
	defer server.Close()
	c := clientForTest(t, server.URL)
	prepared, err := c.Prepare(context.Background(), id, "192.168.1.9:3389", Credential{Username: "Administrator", Password: "real-windows-secret", Domain: "LAB"})
	if err != nil {
		t.Fatal(err)
	}
	if prepared.Token != issuedToken || prepared.Destination != "192.168.1.9:3389" || prepared.ProxyUsername == "" || prepared.ProxyPassword == "" {
		t.Fatal("incomplete prepared session")
	}
	serialized, _ := json.Marshal(prepared)
	if strings.Contains(string(serialized), "real-windows-secret") || strings.Contains(string(serialized), "Administrator") {
		t.Fatal("target credential leaked to browser material")
	}
}

func TestPrepareRejectsMissingAckAndSanitizesUpstreamAlerts(t *testing.T) {
	for _, mode := range []string{"empty", "alert", "wrong-id", "not-json", "http-error"} {
		t.Run(mode, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var ops []provisionOperation
				_ = json.NewDecoder(r.Body).Decode(&ops)
				switch mode {
				case "empty":
					_, _ = w.Write([]byte("[]"))
				case "alert":
					_ = json.NewEncoder(w).Encode([]map[string]string{{"operation_id": ops[0].ID, "kind": "alert", "alert_status": "invalid-parameters", "alert_message": "real-password " + ops[0].Token}})
				case "wrong-id":
					_ = json.NewEncoder(w).Encode([]preflightResponse{{OperationID: uuid.NewString(), Kind: "ack"}})
				case "not-json":
					_, _ = w.Write([]byte("real-password"))
				case "http-error":
					http.Error(w, "real-password "+ops[0].Token, http.StatusForbidden)
				}
			}))
			defer server.Close()
			_, err := clientForTest(t, server.URL).Prepare(context.Background(), uuid.NewString(), "host:3389", Credential{Username: "user", Password: "real-password"})
			if err == nil {
				t.Fatal("expected provisioning failure")
			}
			if strings.Contains(err.Error(), "real-password") || strings.Contains(err.Error(), "eyJ") {
				t.Fatal("upstream credential or JWT leaked in error")
			}
			if mode == "http-error" && !errors.Is(err, ErrUnauthorized) {
				t.Fatal("authorization error lost")
			}
		})
	}
}

func TestManagementAPIScopesAndIdempotentTermination(t *testing.T) {
	id := uuid.NewString()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claims := verifyTestToken(t, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), "SCOPE")
		if r.URL.Path == "/jet/sessions" {
			if r.Method != "GET" || claims["scope"] != "gateway.sessions.read" {
				t.Error("incorrect listing scope")
			}
			_ = json.NewEncoder(w).Encode([]Session{{ID: id, ApplicationProtocol: "rdp", DestinationHost: "192.168.1.9:3389", StartedAt: time.Now().UTC(), TimeToLiveMinutes: 240}})
			return
		}
		if r.Method != "POST" || r.URL.Path != "/jet/session/"+id+"/terminate" || claims["scope"] != "gateway.session.terminate" {
			t.Error("incorrect termination request or scope")
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	c := clientForTest(t, server.URL)
	sessions, err := c.ListSessions(context.Background())
	if err != nil || len(sessions) != 1 || sessions[0].ID != id || sessions[0].TimeToLiveMinutes != 240 {
		t.Fatalf("sessions=%v err=%v", sessions, err)
	}
	if err := c.Terminate(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if err := c.Terminate(context.Background(), "../session"); !errors.Is(err, ErrInvalidRequest) {
		t.Fatal("invalid ID accepted")
	}
}

func TestClientTimeoutAndCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer server.Close()
	c := clientForTest(t, server.URL)
	c.http.Timeout = 20 * time.Millisecond
	_, err := c.ListSessions(context.Background())
	if !errors.Is(err, ErrUnavailable) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout error=%v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = c.ListSessions(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation error=%v", err)
	}
}

func TestProvisioningDoesNotFollowRedirectWithCredentials(t *testing.T) {
	var called bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
	defer target.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	_, err := clientForTest(t, server.URL).Prepare(context.Background(), uuid.NewString(), "host:3389", Credential{Username: "user", Password: "secret"})
	if err == nil || called {
		t.Fatal("redirect forwarded credentials")
	}
}

func TestPrivateKeyFormatsAndInvalidMaterial(t *testing.T) {
	key := keyForTest(t)
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	for _, block := range []*pem.Block{{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}, {Type: "PRIVATE KEY", Bytes: pkcs8}} {
		parsed, err := parsePrivateKey(pem.EncodeToMemory(block))
		if err != nil || parsed.N.Cmp(key.N) != 0 {
			t.Fatalf("failed to read %s: %v", block.Type, err)
		}
	}
	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecData, _ := x509.MarshalPKCS8PrivateKey(ec)
	weak, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	for _, data := range [][]byte{[]byte("secret-invalid-key"), pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pkcs8}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: ecData}), pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(weak)})} {
		_, err := parsePrivateKey(data)
		if !errors.Is(err, ErrInvalidConfig) || strings.Contains(err.Error(), "secret-invalid-key") {
			t.Fatalf("unsafe key validation error=%v", err)
		}
	}
}

func TestTLSVerifiesGatewayAndAcceptsConfiguredCA(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("[]")) }))
	defer server.Close()
	config := Config{BaseURL: server.URL, ProvisionerPrivateKeyFile: keyFileForTest(t)}
	c, err := NewClient(config)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err = c.ListSessions(context.Background()); err == nil {
		t.Fatal("untrusted TLS certificate accepted")
	}
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	config.TLSCAFile = ca
	trusted, err := NewClient(config)
	if err != nil {
		t.Fatal(err)
	}
	defer trusted.Close()
	if _, err = trusted.ListSessions(context.Background()); err != nil {
		t.Fatal(err)
	}
	if trusted.TLSConfig().InsecureSkipVerify || trusted.TLSConfig().RootCAs == nil {
		t.Fatal("TLS trust policy not preserved for WebSocket dialer")
	}
	if !strings.HasPrefix(trusted.WebSocketURL(), "wss://") || !strings.HasSuffix(trusted.WebSocketURL(), "/jet/rdp") {
		t.Fatal("invalid private WebSocket endpoint")
	}
}

func TestPrepareValidationAndDomainFormatting(t *testing.T) {
	c := clientForTest(t, "http://127.0.0.1:1")
	for _, target := range []string{"host", "host:0", "host:65536", "https://host:3389", "user@host:3389", "host:3389/path", "white space:3389"} {
		_, err := c.Prepare(context.Background(), uuid.NewString(), target, Credential{Username: "user", Password: "secret"})
		if !errors.Is(err, ErrInvalidRequest) {
			t.Fatalf("invalid destination %q accepted: %v", target, err)
		}
	}
	for _, value := range []string{"http://user:secret@host", "http://host/path", "http://host?secret=value", "file:///tmp/key"} {
		_, err := NewClient(Config{BaseURL: value, ProvisionerPrivateKeyFile: keyFileForTest(t)})
		if !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("invalid Gateway URL accepted: %q", value)
		}
	}
	for _, test := range []struct {
		input Credential
		want  string
	}{{Credential{Username: "user", Password: "x", Domain: "LAB"}, `LAB\user`}, {Credential{Username: `OTHER\user`, Password: "x", Domain: "LAB"}, `OTHER\user`}, {Credential{Username: "user@example.com", Password: "x", Domain: "LAB"}, "user@example.com"}} {
		got, err := credentialUsername(test.input)
		if err != nil || got != test.want {
			t.Fatalf("username=%q err=%v", got, err)
		}
	}
}
