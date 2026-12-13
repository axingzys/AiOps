package service

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	k8serrors "k8s.io/apimachinery/pkg/api/errors"
)

func externalTraceTestConfig(endpoint string) externalTraceSourceConfig {
	return externalTraceSourceConfig{
		ID: "central", Name: "Central Tempo", URL: endpoint,
		Clusters: []externalTraceCluster{{ClusterID: 20, ClusterUID: "cluster-a", DataScope: TraceDataScope{Mode: "shared", ClusterAttribute: "k8s.cluster.name", ClusterValue: "production"}}},
	}
}

func writeExternalTraceFile(t *testing.T, path string, raw []byte, mode os.FileMode) string {
	t.Helper()
	if err := os.WriteFile(path, raw, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeExternalTraceRegistry(t *testing.T, path string, configs ...externalTraceSourceConfig) *ExternalTraceSources {
	t.Helper()
	raw, err := json.Marshal(externalTraceRegistry{SchemaVersion: tracingExternalSourcesSchema, Sources: configs})
	if err != nil {
		t.Fatal(err)
	}
	writeExternalTraceFile(t, path, raw, 0600)
	return NewExternalTraceSources(path)
}

func TestTracingExternalTLSAuthenticationAndScopedRegistry(t *testing.T) {
	dir := t.TempDir()
	var calls atomic.Int32
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/tempo/api/echo" || r.Header.Get("Authorization") != "Bearer private-token" || r.Header.Get("X-Scope-OrgID") != "tenant-a" || r.Header.Get("Accept") != "application/json" {
			t.Errorf("unexpected external request: %s", r.URL.Path)
		}
		fmt.Fprint(w, "echo")
	}))
	defer upstream.Close()
	config := externalTraceTestConfig(upstream.URL + "/tempo/")
	config.Auth = externalTraceAuth{Type: "bearer", TokenFile: writeExternalTraceFile(t, filepath.Join(dir, "token"), []byte("private-token\n"), 0600)}
	config.TenantID = "tenant-a"
	config.TLS.CAFile = writeExternalTraceFile(t, filepath.Join(dir, "ca.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: upstream.Certificate().Raw}), 0644)
	secondScope := TraceDataScope{Mode: "shared", ClusterAttribute: "k8s.cluster.name", ClusterValue: "staging"}
	config.Clusters = append(config.Clusters, externalTraceCluster{ClusterID: 21, ClusterUID: "cluster-b", DataScope: secondScope})
	otherTenant := config
	otherTenant.ID = "other-tenant"
	otherTenant.TenantID = "tenant-b"
	registry := writeExternalTraceRegistry(t, filepath.Join(dir, "sources.json"), config, otherTenant)

	summaries, state := registry.List(context.Background(), 20)
	raw, _ := json.Marshal(summaries)
	if state != "ready" || len(summaries) != 2 || summaries[0].TLSMode != "custom-ca" || summaries[0].EndpointOrigin != upstream.URL || strings.Contains(string(raw), "private-token") || strings.Contains(string(raw), config.Auth.TokenFile) || strings.Contains(string(raw), "tenant-a") {
		t.Fatalf("unsafe or incorrect summary: %s %s", state, raw)
	}
	if other, _ := registry.List(context.Background(), 99); len(other) != 0 {
		t.Fatal("registry exposed a source not mapped to this cluster")
	}
	source, err := registry.Resolve(context.Background(), 20, "central", config.Clusters[0].DataScope)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	body, err := source.GET(context.Background(), "api/echo", nil, 4096)
	if err != nil || string(body) != "echo" || source.ClusterUID != "cluster-a" || calls.Load() != 1 {
		t.Fatalf("external GET failed: %q %v", body, err)
	}
	if err := source.ValidateCurrent(context.Background()); err != nil {
		t.Fatal(err)
	}
	second, err := registry.Resolve(context.Background(), 21, "central", secondScope)
	if err != nil || second.ClusterUID != "cluster-b" {
		t.Fatalf("shared source mapping failed: %v", err)
	}
	second.Close()
	for _, request := range []struct {
		cluster uint64
		scope   TraceDataScope
	}{{99, config.Clusters[0].DataScope}, {20, secondScope}, {20, TraceDataScope{Mode: "dedicated"}}} {
		if _, err := registry.Resolve(context.Background(), request.cluster, "central", request.scope); !errors.Is(err, ErrTracingExternalScopeMismatch) {
			t.Fatalf("scope mismatch accepted: %v", err)
		}
	}
	// TLS validation is mandatory even when the administrator allows plain HTTP
	// for other registered endpoints; a self-signed HTTPS endpoint needs its CA.
	config.TLS = externalTraceTLS{}
	writeExternalTraceRegistry(t, registry.path, config)
	untrusted, err := registry.Resolve(context.Background(), 20, "central", config.Clusters[0].DataScope)
	if err != nil {
		t.Fatal(err)
	}
	defer untrusted.Close()
	if _, err := untrusted.GET(context.Background(), "api/echo", nil, 4096); !errors.Is(err, ErrTracingExternalUpstream) {
		t.Fatalf("untrusted TLS was accepted: %v", err)
	}
}

func TestTracingExternalRegistryRejectsUnsafeConfiguration(t *testing.T) {
	for name, mutate := range map[string]func(*externalTraceSourceConfig){
		"http without opt in": func(c *externalTraceSourceConfig) { c.URL = "http://tempo.example" },
		"userinfo":            func(c *externalTraceSourceConfig) { c.URL = "https://user:password@tempo.example" },
		"query":               func(c *externalTraceSourceConfig) { c.URL += "?token=secret" },
		"empty query":         func(c *externalTraceSourceConfig) { c.URL += "?" },
		"fragment":            func(c *externalTraceSourceConfig) { c.URL += "#token" },
		"traversal":           func(c *externalTraceSourceConfig) { c.URL += "/../admin" },
		"encoded traversal":   func(c *externalTraceSourceConfig) { c.URL += "/%2e%2e/admin" },
		"double slash":        func(c *externalTraceSourceConfig) { c.URL += "//admin" },
		"tenant injection":    func(c *externalTraceSourceConfig) { c.TenantID = "a\r\nX-Foo: x" },
		"tenant federation":   func(c *externalTraceSourceConfig) { c.TenantID = "a|b" },
		"unscoped source":     func(c *externalTraceSourceConfig) { c.Clusters = nil },
		"dedicated shared source": func(c *externalTraceSourceConfig) {
			c.Clusters[0].DataScope = TraceDataScope{Mode: "dedicated"}
		},
		"conflicting uid": func(c *externalTraceSourceConfig) {
			c.Clusters[0].DataScope.ClusterAttribute = "k8s.cluster.uid"
		},
		"duplicate cluster": func(c *externalTraceSourceConfig) { c.Clusters = append(c.Clusters, c.Clusters[0]) },
		"auth conflict": func(c *externalTraceSourceConfig) {
			c.Auth = externalTraceAuth{Type: "bearer", TokenFile: "/private", PasswordFile: "/other"}
		},
		"relative secret": func(c *externalTraceSourceConfig) {
			c.Auth = externalTraceAuth{Type: "bearer", TokenFile: "token"}
		},
		"missing declared secret": func(c *externalTraceSourceConfig) {
			c.Auth = externalTraceAuth{Type: "bearer", TokenFile: "/nonexistent-tracing-token"}
		},
		"half mtls": func(c *externalTraceSourceConfig) { c.TLS.CertFile = "/cert.pem" },
		"tls over http": func(c *externalTraceSourceConfig) {
			c.URL = "http://tempo.example"
			c.AllowHTTP = true
			c.TLS.CAFile = "/ca.pem"
		},
	} {
		t.Run(name, func(t *testing.T) {
			config := externalTraceTestConfig("https://tempo.example")
			mutate(&config)
			registry := writeExternalTraceRegistry(t, filepath.Join(t.TempDir(), "sources.json"), config)
			if _, state := registry.List(context.Background(), 20); state != "invalid" {
				t.Fatalf("unsafe config state=%s", state)
			}
			if _, err := registry.Resolve(context.Background(), 20, config.ID, TraceDataScope{Mode: "shared", ClusterAttribute: "k8s.cluster.name", ClusterValue: "production"}); err == nil {
				t.Fatal("unsafe source resolved")
			}
		})
	}
}

func TestTracingExternalConfigFilesAndSecretInjection(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sources.json")
	if _, state := NewExternalTraceSources(path).List(context.Background(), 20); state != "unconfigured" {
		t.Fatalf("optional missing registry should be unconfigured, got %s", state)
	}
	for _, raw := range []string{
		`{"schemaVersion":"tracing-external-sources/v1","sources":[],"secret":"plaintext"}`,
		`{"schemaVersion":"tracing-external-sources/v1","sources":[]} {}`,
		`{"schemaVersion":"tracing-external-sources/v2","sources":[]}`,
	} {
		writeExternalTraceFile(t, path, []byte(raw), 0600)
		if _, state := NewExternalTraceSources(path).List(context.Background(), 20); state != "invalid" {
			t.Fatalf("invalid JSON registry accepted: %s", raw)
		}
	}
	config := externalTraceTestConfig("https://tempo.example")
	for name, content := range map[string]string{"newline": "token\nX-Scope-OrgID: other", "space": "two tokens", "empty": "", "control": "token\x7f"} {
		t.Run(name, func(t *testing.T) {
			config.Auth = externalTraceAuth{Type: "bearer", TokenFile: writeExternalTraceFile(t, filepath.Join(dir, name), []byte(content), 0600)}
			registry := writeExternalTraceRegistry(t, path, config)
			if _, state := registry.List(context.Background(), 20); state != "invalid" {
				t.Fatal("unsafe secret accepted")
			}
		})
	}
	config.Auth = externalTraceAuth{Type: "bearer", TokenFile: writeExternalTraceFile(t, filepath.Join(dir, "public-token"), []byte("private"), 0644)}
	registry := writeExternalTraceRegistry(t, path, config)
	if _, state := registry.List(context.Background(), 20); state != "invalid" {
		t.Fatal("group-readable secret accepted")
	}
	link := filepath.Join(dir, "linked-token")
	if err := os.Symlink(config.Auth.TokenFile, link); err != nil {
		t.Fatal(err)
	}
	config.Auth.TokenFile = link
	writeExternalTraceRegistry(t, path, config)
	if _, state := registry.List(context.Background(), 20); state != "invalid" {
		t.Fatal("symlink secret accepted")
	}
	config.Auth = externalTraceAuth{}
	writeExternalTraceRegistry(t, path, config)
	if err := os.Chmod(path, 0666); err != nil {
		t.Fatal(err)
	}
	if _, state := registry.List(context.Background(), 20); state != "invalid" {
		t.Fatal("world-writable registry accepted")
	}
}

func TestTracingExternalCredentialAndRegistryChangesInvalidateQueries(t *testing.T) {
	for _, change := range []string{"token", "tenant", "scope", "uid", "remove", "deleted registry"} {
		t.Run(change, func(t *testing.T) {
			dir := t.TempDir()
			config := externalTraceTestConfig("https://tempo.example")
			config.Auth = externalTraceAuth{Type: "bearer", TokenFile: writeExternalTraceFile(t, filepath.Join(dir, "token"), []byte("before"), 0600)}
			registry := writeExternalTraceRegistry(t, filepath.Join(dir, "sources.json"), config)
			source, err := registry.Resolve(context.Background(), 20, config.ID, config.Clusters[0].DataScope)
			if err != nil {
				t.Fatal(err)
			}
			defer source.Close()
			switch change {
			case "token":
				writeExternalTraceFile(t, config.Auth.TokenFile, []byte("after"), 0600)
			case "tenant":
				config.TenantID = "changed"
				writeExternalTraceRegistry(t, registry.path, config)
			case "scope":
				config.Clusters[0].DataScope.ClusterValue = "changed"
				writeExternalTraceRegistry(t, registry.path, config)
			case "uid":
				config.Clusters[0].ClusterUID = "cluster-b"
				writeExternalTraceRegistry(t, registry.path, config)
			case "remove":
				writeExternalTraceRegistry(t, registry.path)
			case "deleted registry":
				if err := os.Remove(registry.path); err != nil {
					t.Fatal(err)
				}
			}
			if !errors.Is(source.ValidateCurrent(context.Background()), ErrTracingExternalChanged) {
				t.Fatal("stale source remained valid")
			}
		})
	}
}

func TestTracingExternalTransportLimitsRedirectsAndReadonlyBoundary(t *testing.T) {
	var upstreamCalls, redirectCalls, proxyCalls atomic.Int32
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirectCalls.Add(1)
		t.Error("redirect target received request")
	}))
	defer redirect.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { proxyCalls.Add(1) }))
	defer proxy.Close()
	t.Setenv("HTTP_PROXY", proxy.URL)
	t.Setenv("HTTPS_PROXY", proxy.URL)
	t.Setenv("ALL_PROXY", proxy.URL)
	t.Setenv("NO_PROXY", "")
	var mode atomic.Value
	mode.Store("ok")
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls.Add(1)
		switch mode.Load().(string) {
		case "redirect":
			http.Redirect(w, r, redirect.URL+"/ready", http.StatusFound)
		case "partial":
			w.WriteHeader(http.StatusPartialContent)
		case "missing":
			http.Error(w, "SECRET_FROM_UPSTREAM", 404)
		case "truncated":
			w.Header().Set("Content-Length", "1000")
			fmt.Fprint(w, "short")
		case "slow":
			<-r.Context().Done()
		default:
			fmt.Fprint(w, strings.Repeat("a", 100))
		}
	}))
	defer upstream.Close()
	config := externalTraceTestConfig(upstream.URL + "/tempo")
	config.AllowHTTP = true
	registry := writeExternalTraceRegistry(t, filepath.Join(t.TempDir(), "sources.json"), config)
	summaries, _ := registry.List(context.Background(), 20)
	if len(summaries) != 1 || summaries[0].TLSMode != "plain-http" {
		t.Fatal("plain HTTP summary implied TLS")
	}
	source, err := registry.Resolve(context.Background(), 20, config.ID, config.Clusters[0].DataScope)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	if _, err := source.GET(context.Background(), "ready", nil, 32); !errors.Is(err, ErrTraceTooLarge) {
		t.Fatalf("oversize body accepted: %v", err)
	}
	initialCalls := upstreamCalls.Load()
	for _, request := range []struct {
		path  string
		query url.Values
	}{
		{"../ready", nil}, {"/ready", nil}, {"api/push", nil}, {"ready", url.Values{"token": {"user"}}},
		{"api/search", url.Values{"q": {"{}"}}},
		{"api/search", url.Values{"q": {`{ resource.k8s.namespace.name = "apps" }`}, "start": {"1770000000"}, "end": {"1770000060"}, "limit": {"1"}}},
		{"api/search", url.Values{"q": {`{ resource.k8s.namespace.name = "apps" && resource."k8s.cluster.name" = "another-cluster" }`}, "start": {"1770000000"}, "end": {"1770000060"}, "limit": {"1"}}},
		{"api/traces/863ac2e631d154f8928f12fafca6076f", url.Values{"start": {"1"}, "end": {"9999999999"}}},
	} {
		if _, err := source.GET(context.Background(), request.path, request.query, 4096); err == nil {
			t.Fatalf("unsafe read accepted: %s", request.path)
		}
	}
	for _, mutation := range []func(*http.Request){
		func(r *http.Request) { r.Method = "POST" },
		func(r *http.Request) { r.Host = "another-tenant.example" },
		func(r *http.Request) { r.URL.Host = "another-host.example" },
		func(r *http.Request) { r.URL.Path = "/ready" },
		func(r *http.Request) { r.URL.Path = "/tempo/../ready" },
		func(r *http.Request) { r.URL.RawQuery = "ignored=%zz" },
	} {
		request, _ := http.NewRequest("GET", upstream.URL+"/tempo/ready", nil)
		mutation(request)
		if _, err := source.client.Do(request); err == nil {
			t.Fatal("transport guard accepted an unsafe request")
		}
	}
	if upstreamCalls.Load() != initialCalls {
		t.Fatal("invalid request reached the upstream")
	}
	mode.Store("redirect")
	if _, err := source.GET(context.Background(), "ready", nil, 4096); err == nil || redirectCalls.Load() != 0 {
		t.Fatal("redirect followed")
	}
	mode.Store("partial")
	if _, err := source.GET(context.Background(), "ready", nil, 4096); !errors.Is(err, ErrTraceInvalidResponse) {
		t.Fatalf("partial response accepted: %v", err)
	}
	mode.Store("missing")
	if _, err := source.GET(context.Background(), "ready", nil, 4096); !k8serrors.IsNotFound(err) || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("unsafe 404: %v", err)
	}
	mode.Store("truncated")
	if _, err := source.GET(context.Background(), "ready", nil, 4096); !errors.Is(err, ErrTraceInvalidResponse) {
		t.Fatalf("truncated response accepted: %v", err)
	}
	mode.Store("slow")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := source.GET(ctx, "ready", nil, 4096); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("query did not honor deadline: %v", err)
	}
	if proxyCalls.Load() != 0 {
		t.Fatal("environment proxy was used")
	}
	if guard := source.client.Transport.(*externalTraceTransport); guard.next.Proxy != nil {
		t.Fatal("external transport must not inherit environment proxy routing")
	}
}

func TestTracingExternalMutualTLSAndBasicAuth(t *testing.T) {
	dir := t.TempDir()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test-client-ca"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caPool := x509.NewCertPool()
	caPool.AppendCertsFromPEM(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}))
	clientKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	clientCert := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "tracing-reader"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	clientDER, err := x509.CreateCertificate(rand.Reader, clientCert, ca, &clientKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(clientKey)
	if err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		username, password, ok := r.BasicAuth()
		if !ok || username != "reader" || password != "private-password" || len(r.TLS.PeerCertificates) != 1 || r.TLS.PeerCertificates[0].Subject.CommonName != "tracing-reader" {
			t.Error("mTLS/basic authentication did not arrive")
		}
		if r.Header.Get("Cookie") != "" || r.Header.Get("X-Scope-OrgID") != "" || r.Header.Get("Proxy-Authorization") != "" {
			t.Error("caller credentials reached the upstream")
		}
		fmt.Fprint(w, "ready")
	}))
	upstream.TLS = &tls.Config{ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: caPool, MinVersion: tls.VersionTLS12}
	upstream.StartTLS()
	defer upstream.Close()
	config := externalTraceTestConfig(upstream.URL)
	config.Auth = externalTraceAuth{Type: "basic", UsernameFile: writeExternalTraceFile(t, filepath.Join(dir, "user"), []byte("reader"), 0600), PasswordFile: writeExternalTraceFile(t, filepath.Join(dir, "password"), []byte("private-password"), 0600)}
	config.TLS = externalTraceTLS{
		CAFile:   writeExternalTraceFile(t, filepath.Join(dir, "ca.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: upstream.Certificate().Raw}), 0644),
		CertFile: writeExternalTraceFile(t, filepath.Join(dir, "client.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: clientDER}), 0644),
		KeyFile:  writeExternalTraceFile(t, filepath.Join(dir, "client.key"), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0600),
	}
	registry := writeExternalTraceRegistry(t, filepath.Join(dir, "sources.json"), config)
	source, err := registry.Resolve(context.Background(), 20, config.ID, config.Clusters[0].DataScope)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	if _, err := source.GET(context.Background(), "ready", nil, 4096); err != nil {
		t.Fatal(err)
	}
	summaries, state := registry.List(context.Background(), 20)
	if state != "ready" || summaries[0].TLSMode != "mtls" || summaries[0].AuthMode != "basic" {
		t.Fatal("mTLS summary missing")
	}
	// Configured credentials always replace caller headers, including tenant
	// hints, and browser cookies must never reach the upstream.
	request, _ := http.NewRequest("GET", upstream.URL+"/ready", nil)
	request.Header.Set("Authorization", "Bearer override")
	request.Header.Set("Cookie", "session=private")
	request.Header.Set("X-Scope-OrgID", "override")
	request.Header.Set("Proxy-Authorization", "Basic override")
	response, err := source.client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, response.Body)
	response.Body.Close()
}
