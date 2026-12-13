package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const TracingExternalSourcesConfigEnv = "OPSHUB_TRACING_EXTERNAL_SOURCES_CONFIG"
const tracingExternalSourcesSchema = "tracing-external-sources/v1"

var (
	ErrTracingExternalUnavailable   = errors.New("external tracing source is unavailable")
	ErrTracingExternalConfigInvalid = errors.New("external tracing registry is invalid")
	ErrTracingExternalScopeMismatch = errors.New("external tracing source scope does not match this cluster")
	ErrTracingExternalChanged       = errors.New("external tracing source changed during the request")
	ErrTracingExternalUpstream      = errors.New("external tracing endpoint is unavailable")
	tracingExternalID               = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	tracingTenantID                 = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,149}$`)
)

// ExternalTraceSources reloads administrator-controlled configuration for every
// request. The browser can select an ID, but cannot supply a URL or credentials.
// Revalidation includes file contents so secret rotation invalidates old queries.
type ExternalTraceSources struct{ path string }

func NewExternalTraceSources(path string) *ExternalTraceSources {
	return &ExternalTraceSources{path: strings.TrimSpace(path)}
}
func NewEnvironmentExternalTraceSources() *ExternalTraceSources {
	return NewExternalTraceSources(os.Getenv(TracingExternalSourcesConfigEnv))
}

type ExternalTraceSourceSummary struct {
	ID               string         `json:"id"`
	Name             string         `json:"name"`
	EndpointOrigin   string         `json:"endpointOrigin"`
	TenantConfigured bool           `json:"tenantConfigured"`
	AuthMode         string         `json:"authMode"`
	TLSMode          string         `json:"tlsMode"`
	DataScope        TraceDataScope `json:"dataScope"`
}

type externalTraceRegistry struct {
	SchemaVersion string                      `json:"schemaVersion"`
	Sources       []externalTraceSourceConfig `json:"sources"`
}

type externalTraceSourceConfig struct {
	ID        string                 `json:"id"`
	Name      string                 `json:"name"`
	URL       string                 `json:"url"`
	AllowHTTP bool                   `json:"allowHttp,omitempty"`
	TenantID  string                 `json:"tenantId,omitempty"`
	Auth      externalTraceAuth      `json:"auth,omitempty"`
	TLS       externalTraceTLS       `json:"tls,omitempty"`
	Clusters  []externalTraceCluster `json:"clusters"`
}

type externalTraceAuth struct {
	Type         string `json:"type,omitempty"`
	TokenFile    string `json:"tokenFile,omitempty"`
	UsernameFile string `json:"usernameFile,omitempty"`
	PasswordFile string `json:"passwordFile,omitempty"`
}

type externalTraceTLS struct {
	CAFile   string `json:"caFile,omitempty"`
	CertFile string `json:"certFile,omitempty"`
	KeyFile  string `json:"keyFile,omitempty"`
}

type externalTraceCluster struct {
	ClusterID  uint64         `json:"clusterId"`
	ClusterUID string         `json:"clusterUid"`
	DataScope  TraceDataScope `json:"dataScope"`
}

type loadedExternalTraceSource struct {
	config        externalTraceSourceConfig
	base          *url.URL
	authorization string
	tls           *tls.Config
	fingerprint   string
}

// ExternalTraceSource is scoped to exactly one registered application cluster.
// No token, password, certificate, or filesystem path is serialized.
type ExternalTraceSource struct {
	ClusterUID  string
	DataScope   TraceDataScope
	registry    *ExternalTraceSources
	sourceID    string
	clusterID   uint64
	fingerprint string
	base        *url.URL
	client      *http.Client
}

func (registry *ExternalTraceSources) List(ctx context.Context, clusterID uint64) ([]ExternalTraceSourceSummary, string) {
	loaded, err := registry.load(ctx)
	if errors.Is(err, ErrTracingExternalUnavailable) {
		return nil, "unconfigured"
	}
	if err != nil {
		return nil, "invalid"
	}
	result := []ExternalTraceSourceSummary{}
	for _, source := range loaded {
		for _, cluster := range source.config.Clusters {
			if cluster.ClusterID != clusterID {
				continue
			}
			authMode := source.config.Auth.Type
			if authMode == "" {
				authMode = "none"
			}
			tlsMode := "system"
			if source.base.Scheme == "http" {
				tlsMode = "plain-http"
			}
			if source.config.TLS.CAFile != "" {
				tlsMode = "custom-ca"
			}
			if source.config.TLS.CertFile != "" {
				tlsMode = "mtls"
			}
			result = append(result, ExternalTraceSourceSummary{ID: source.config.ID, Name: source.config.Name, EndpointOrigin: source.base.Scheme + "://" + source.base.Host, TenantConfigured: source.config.TenantID != "", AuthMode: authMode, TLSMode: tlsMode, DataScope: cluster.DataScope})
		}
	}
	return result, "ready"
}

func (registry *ExternalTraceSources) Resolve(ctx context.Context, clusterID uint64, id string, scope TraceDataScope) (*ExternalTraceSource, error) {
	loaded, err := registry.load(ctx)
	if err != nil {
		return nil, err
	}
	for _, source := range loaded {
		if source.config.ID != id {
			continue
		}
		for _, cluster := range source.config.Clusters {
			if cluster.ClusterID != clusterID {
				continue
			}
			if cluster.DataScope != scope {
				return nil, ErrTracingExternalScopeMismatch
			}
			transport := &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext, TLSClientConfig: source.tls, ForceAttemptHTTP2: true, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: TraceDetailTimeout, IdleConnTimeout: 15 * time.Second, MaxIdleConns: 2, MaxIdleConnsPerHost: 2, MaxResponseHeaderBytes: 64 << 10}
			guard := &externalTraceTransport{base: source.base, scope: cluster.DataScope, authorization: source.authorization, tenantID: source.config.TenantID, next: transport}
			client := &http.Client{Transport: guard, Timeout: TraceDetailTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			return &ExternalTraceSource{ClusterUID: cluster.ClusterUID, DataScope: cluster.DataScope, registry: registry, sourceID: id, clusterID: clusterID, fingerprint: source.fingerprint, base: source.base, client: client}, nil
		}
		return nil, ErrTracingExternalScopeMismatch
	}
	return nil, ErrTracingExternalUnavailable
}

func (source *ExternalTraceSource) Close() {
	if source != nil && source.client != nil {
		source.client.CloseIdleConnections()
	}
}

func (source *ExternalTraceSource) ValidateCurrent(ctx context.Context) error {
	if source == nil {
		return ErrTracingExternalUnavailable
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	loaded, err := source.registry.load(ctx)
	if err != nil {
		return ErrTracingExternalChanged
	}
	for _, current := range loaded {
		if current.config.ID == source.sourceID && current.fingerprint == source.fingerprint {
			return nil
		}
	}
	return ErrTracingExternalChanged
}

func (source *ExternalTraceSource) GET(ctx context.Context, path string, query url.Values, limit int64) ([]byte, error) {
	if source == nil || source.client == nil || limit <= 0 || limit > TraceMaxBytes || !allowedExternalTraceRead(path, query, source.DataScope) {
		return nil, ErrTracingExternalUnavailable
	}
	target := *source.base
	target.Path = strings.TrimSuffix(source.base.Path, "/") + "/" + path
	target.RawQuery = query.Encode()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, ErrTracingExternalUnavailable
	}
	request.Header.Set("Accept", "application/json")
	response, err := source.client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var networkError net.Error
		if errors.As(err, &networkError) && networkError.Timeout() {
			return nil, context.DeadlineExceeded
		}
		return nil, ErrTracingExternalUpstream
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		if response.StatusCode >= 200 && response.StatusCode < 300 {
			return nil, ErrTraceInvalidResponse
		}
		return nil, tracingExternalHTTPError(response.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, ErrTraceInvalidResponse
		}
		return nil, ErrTracingExternalUpstream
	}
	if int64(len(raw)) > limit {
		return nil, ErrTraceTooLarge
	}
	return raw, nil
}

func tracingExternalHTTPError(status int) error {
	reason := metav1.StatusReasonUnknown
	switch status {
	case 404:
		reason = metav1.StatusReasonNotFound
	case 405:
		reason = metav1.StatusReasonMethodNotAllowed
	case 401:
		reason = metav1.StatusReasonUnauthorized
	case 403:
		reason = metav1.StatusReasonForbidden
	case 429:
		reason = metav1.StatusReasonTooManyRequests
	}
	return &k8serrors.StatusError{ErrStatus: metav1.Status{Status: metav1.StatusFailure, Code: int32(status), Reason: reason, Message: "Tempo read endpoint rejected the request"}}
}

type externalTraceTransport struct {
	base                    *url.URL
	scope                   TraceDataScope
	authorization, tenantID string
	next                    *http.Transport
}

func (transport *externalTraceTransport) CloseIdleConnections() {
	transport.next.CloseIdleConnections()
}
func (transport *externalTraceTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request == nil || request.URL == nil || request.Method != http.MethodGet || request.URL.Scheme != transport.base.Scheme || request.URL.Host != transport.base.Host || request.Host != "" && request.Host != transport.base.Host || request.URL.User != nil || request.URL.Fragment != "" || request.URL.RawPath != "" {
		return nil, ErrTracingExternalUnavailable
	}
	prefix := strings.TrimSuffix(transport.base.Path, "/") + "/"
	query, err := url.ParseQuery(request.URL.RawQuery)
	if err != nil || !strings.HasPrefix(request.URL.Path, prefix) || !allowedExternalTraceRead(strings.TrimPrefix(request.URL.Path, prefix), query, transport.scope) {
		return nil, ErrTracingExternalUnavailable
	}
	copy := request.Clone(request.Context())
	copy.Header = request.Header.Clone()
	copy.Header.Del("Authorization")
	copy.Header.Del("X-Scope-OrgID")
	copy.Header.Del("Cookie")
	copy.Header.Del("Proxy-Authorization")
	if transport.authorization != "" {
		copy.Header.Set("Authorization", transport.authorization)
	}
	if transport.tenantID != "" {
		copy.Header.Set("X-Scope-OrgID", transport.tenantID)
	}
	return transport.next.RoundTrip(copy)
}

// A shared external endpoint cannot issue even a canonical search without its
// registered cluster filter. Direct trace lookups authorize every returned span.
func allowedExternalTraceRead(path string, query url.Values, scope TraceDataScope) bool {
	if !AllowedTempoReadRequest(path, query) {
		return false
	}
	if path != "api/search" {
		return true
	}
	parts := boundedTempoSearch.FindStringSubmatch(query.Get("q"))
	if parts == nil || scope.Mode != "shared" || parts[2] != scope.ClusterAttribute {
		return false
	}
	value, err := strconv.Unquote(parts[3])
	return err == nil && value == scope.ClusterValue
}

func (registry *ExternalTraceSources) load(ctx context.Context) ([]loadedExternalTraceSource, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if registry == nil || registry.path == "" {
		return nil, ErrTracingExternalUnavailable
	}
	raw, err := readTracingConfigurationFile(registry.path, false, 1<<20)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrTracingExternalUnavailable
	}
	if err != nil {
		return nil, ErrTracingExternalConfigInvalid
	}
	var document externalTraceRegistry
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&document) != nil || decoder.Decode(&struct{}{}) != io.EOF || document.SchemaVersion != tracingExternalSourcesSchema || len(document.Sources) > 64 {
		return nil, ErrTracingExternalConfigInvalid
	}
	seen := map[string]bool{}
	result := make([]loadedExternalTraceSource, 0, len(document.Sources))
	for _, config := range document.Sources {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if seen[config.ID] {
			return nil, ErrTracingExternalConfigInvalid
		}
		seen[config.ID] = true
		source, err := loadExternalTraceSource(config, raw)
		if err != nil {
			return nil, ErrTracingExternalConfigInvalid
		}
		result = append(result, source)
	}
	return result, nil
}

func readTracingConfigurationFile(path string, private bool, limit int64) ([]byte, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, ErrTracingExternalConfigInvalid
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 || private && info.Mode().Perm()&0077 != 0 || info.Size() > limit {
		return nil, ErrTracingExternalConfigInvalid
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, ErrTracingExternalConfigInvalid
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, ErrTracingExternalConfigInvalid
	}
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(raw)) > limit {
		return nil, ErrTracingExternalConfigInvalid
	}
	return raw, nil
}

func loadExternalTraceSource(config externalTraceSourceConfig, registryRaw []byte) (loadedExternalTraceSource, error) {
	result := loadedExternalTraceSource{config: config}
	if !tracingExternalID.MatchString(config.ID) || config.Name == "" || len(config.Name) > 160 || strings.TrimSpace(config.Name) != config.Name || strings.ContainsAny(config.Name, "\r\n\x00") || len(config.Clusters) == 0 || len(config.Clusters) > 1000 {
		return result, ErrTracingExternalConfigInvalid
	}
	base, err := url.Parse(config.URL)
	if err != nil || base.Host == "" || base.User != nil || base.RawQuery != "" || base.ForceQuery || base.Fragment != "" || base.Opaque != "" || base.RawPath != "" || strings.ContainsAny(config.URL, "\\\r\n\x00") || (base.Scheme != "https" && (base.Scheme != "http" || !config.AllowHTTP)) {
		return result, ErrTracingExternalConfigInvalid
	}
	if base.Path != "" && (!strings.HasPrefix(base.Path, "/") || strings.Contains(base.Path, "//")) {
		return result, ErrTracingExternalConfigInvalid
	}
	for _, segment := range strings.Split(base.Path, "/") {
		if segment == "." || segment == ".." {
			return result, ErrTracingExternalConfigInvalid
		}
	}
	if port := base.Port(); port != "" {
		number, err := strconv.Atoi(port)
		if err != nil || number < 1 || number > 65535 || strconv.Itoa(number) != port {
			return result, ErrTracingExternalConfigInvalid
		}
	}
	if strings.ContainsAny(base.Hostname(), "% \t") || base.Hostname() == "" {
		return result, ErrTracingExternalConfigInvalid
	}
	if config.TenantID != "" && !tracingTenantID.MatchString(config.TenantID) {
		return result, ErrTracingExternalConfigInvalid
	}
	clusterIDs := map[uint64]bool{}
	for _, cluster := range config.Clusters {
		if cluster.ClusterID == 0 || clusterIDs[cluster.ClusterID] || !capabilityReadOnlyIdentityPattern.MatchString(cluster.ClusterUID) || cluster.DataScope.Mode != "shared" || !ValidTraceDataScope(cluster.DataScope) {
			return result, ErrTracingExternalConfigInvalid
		}
		clusterIDs[cluster.ClusterID] = true
		if (cluster.DataScope.ClusterAttribute == "k8s.cluster.uid" || cluster.DataScope.ClusterAttribute == "k8s_cluster_uid") && cluster.DataScope.ClusterValue != cluster.ClusterUID {
			return result, ErrTracingExternalConfigInvalid
		}
	}
	fingerprint := sha256.New()
	fingerprint.Write(registryRaw)
	read := func(path string, private bool, limit int64) ([]byte, error) {
		raw, err := readTracingConfigurationFile(path, private, limit)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(fingerprint, "\x00%d:%s:%d:", len(path), path, len(raw))
		fingerprint.Write(raw)
		return raw, nil
	}
	readSecret := func(path string) (string, error) {
		raw, err := read(path, true, 16<<10)
		if err != nil {
			return "", err
		}
		text := strings.TrimSuffix(strings.TrimSuffix(string(raw), "\n"), "\r")
		if text == "" || strings.ContainsAny(text, "\r\n\x00") {
			return "", ErrTracingExternalConfigInvalid
		}
		for _, r := range text {
			if r < 0x20 || r == 0x7f {
				return "", ErrTracingExternalConfigInvalid
			}
		}
		return text, nil
	}
	switch config.Auth.Type {
	case "", "none":
		if config.Auth.TokenFile != "" || config.Auth.UsernameFile != "" || config.Auth.PasswordFile != "" {
			return result, ErrTracingExternalConfigInvalid
		}
	case "bearer":
		if config.Auth.TokenFile == "" || config.Auth.UsernameFile != "" || config.Auth.PasswordFile != "" {
			return result, ErrTracingExternalConfigInvalid
		}
		token, err := readSecret(config.Auth.TokenFile)
		if err != nil || strings.TrimSpace(token) != token || strings.ContainsAny(token, " \t") {
			return result, ErrTracingExternalConfigInvalid
		}
		result.authorization = "Bearer " + token
	case "basic":
		if config.Auth.TokenFile != "" || config.Auth.UsernameFile == "" || config.Auth.PasswordFile == "" {
			return result, ErrTracingExternalConfigInvalid
		}
		username, e1 := readSecret(config.Auth.UsernameFile)
		password, e2 := readSecret(config.Auth.PasswordFile)
		if e1 != nil || e2 != nil || strings.Contains(username, ":") {
			return result, ErrTracingExternalConfigInvalid
		}
		result.authorization = "Basic " + base64.StdEncoding.EncodeToString([]byte(username+":"+password))
	default:
		return result, ErrTracingExternalConfigInvalid
	}
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if base.Scheme == "http" && (config.TLS.CAFile != "" || config.TLS.CertFile != "" || config.TLS.KeyFile != "") {
		return result, ErrTracingExternalConfigInvalid
	}
	if config.TLS.CAFile != "" {
		raw, err := read(config.TLS.CAFile, false, 1<<20)
		if err != nil {
			return result, err
		}
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(raw) {
			return result, ErrTracingExternalConfigInvalid
		}
		tlsConfig.RootCAs = pool
	}
	if (config.TLS.CertFile == "") != (config.TLS.KeyFile == "") {
		return result, ErrTracingExternalConfigInvalid
	}
	if config.TLS.CertFile != "" {
		cert, e1 := read(config.TLS.CertFile, false, 1<<20)
		key, e2 := read(config.TLS.KeyFile, true, 1<<20)
		if e1 != nil || e2 != nil {
			return result, ErrTracingExternalConfigInvalid
		}
		certificate, err := tls.X509KeyPair(cert, key)
		if err != nil {
			return result, ErrTracingExternalConfigInvalid
		}
		tlsConfig.Certificates = []tls.Certificate{certificate}
	}
	result.base = base
	result.tls = tlsConfig
	result.fingerprint = hex.EncodeToString(fingerprint.Sum(nil))
	return result, nil
}
