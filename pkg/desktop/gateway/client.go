// Package gateway provisions browser RDP sessions through Devolutions Gateway.
// The wire contract is pinned to Devolutions Gateway v2026.3.2. The browser gets
// short-lived synthetic credentials; target credentials only go to preflight.
package gateway

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const Version = "2026.3.2"

var (
	ErrInvalidConfig   = errors.New("desktop gateway configuration is invalid")
	ErrInvalidRequest  = errors.New("desktop gateway request is invalid")
	ErrUnavailable     = errors.New("desktop gateway is unavailable")
	ErrUnauthorized    = errors.New("desktop gateway rejected authorization")
	ErrProvisionFailed = errors.New("desktop gateway did not accept session credentials")
	ErrInvalidResponse = errors.New("desktop gateway returned an invalid response")
)

// Config addresses a private Gateway API. Plain HTTP is intended only for the
// internal Compose network or loopback. For remote Gateways, use HTTPS and an
// optional PEM CA bundle; verification is never disabled by this client.
type Config struct {
	BaseURL                   string
	ProvisionerPrivateKeyFile string
	TLSCAFile                 string
	RequestTimeout            time.Duration
	TokenTTL                  time.Duration
	// SessionTTLMinutes caps established sessions. Zero means unlimited and is
	// independent of TokenTTL, which only controls connection authorization.
	SessionTTLMinutes uint64
}

type Credential struct {
	Username string
	Password string
	Domain   string
}

// Prepared contains browser-facing synthetic authentication material only.
// Do not log it: Token and ProxyPassword authorize this one remote session.
type Prepared struct {
	Token         string    `json:"token"`
	ProxyUsername string    `json:"proxyUsername"`
	ProxyPassword string    `json:"proxyPassword"`
	Destination   string    `json:"destination"`
	ExpiresAt     time.Time `json:"expiresAt"`
}

type Session struct {
	ID                  string    `json:"association_id"`
	ApplicationProtocol string    `json:"application_protocol"`
	DestinationHost     string    `json:"destination_host"`
	StartedAt           time.Time `json:"start_timestamp"`
	TimeToLiveMinutes   uint64    `json:"time_to_live"`
}

type Client struct {
	baseURL           *url.URL
	key               *rsa.PrivateKey
	http              *http.Client
	tokenTTL          time.Duration
	sessionTTLMinutes uint64
	now               func() time.Time
}

// APIError omits upstream bodies, credential material and tokens. StatusCode is
// available for diagnostics without returning the upstream message to users.
type APIError struct {
	Operation  string
	StatusCode int
	cause      error
}

func (e *APIError) Error() string {
	if e.StatusCode != 0 {
		return fmt.Sprintf("desktop gateway %s failed (HTTP %d)", e.Operation, e.StatusCode)
	}
	return fmt.Sprintf("desktop gateway %s failed", e.Operation)
}
func (e *APIError) Unwrap() error { return e.cause }

func NewClient(config Config) (*Client, error) {
	base, err := url.Parse(strings.TrimSpace(config.BaseURL))
	if err != nil || base.Hostname() == "" || (base.Scheme != "http" && base.Scheme != "https") || base.User != nil || base.RawQuery != "" || base.Fragment != "" || (base.Path != "" && base.Path != "/") {
		return nil, fmt.Errorf("%w: base URL must be an HTTP(S) origin", ErrInvalidConfig)
	}
	if config.RequestTimeout == 0 {
		config.RequestTimeout = 10 * time.Second
	}
	if config.RequestTimeout < 0 {
		return nil, fmt.Errorf("%w: request timeout must be positive", ErrInvalidConfig)
	}
	if config.TokenTTL == 0 {
		config.TokenTTL = time.Minute
	}
	if config.TokenTTL < 10*time.Second || config.TokenTTL > 10*time.Minute {
		return nil, fmt.Errorf("%w: connection token TTL must be between 10 seconds and 10 minutes", ErrInvalidConfig)
	}
	keyData, err := os.ReadFile(config.ProvisionerPrivateKeyFile)
	if err != nil {
		return nil, fmt.Errorf("%w: cannot read provisioner private key", ErrInvalidConfig)
	}
	key, err := parsePrivateKey(keyData)
	for i := range keyData {
		keyData[i] = 0
	}
	if err != nil {
		return nil, err
	}
	rootCAs, err := x509.SystemCertPool()
	if err != nil {
		rootCAs = x509.NewCertPool()
	}
	if config.TLSCAFile != "" {
		bundle, err := os.ReadFile(config.TLSCAFile)
		if err != nil || !rootCAs.AppendCertsFromPEM(bundle) {
			return nil, fmt.Errorf("%w: cannot load Gateway TLS CA certificates", ErrInvalidConfig)
		}
	}
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: config.RequestTimeout, KeepAlive: 30 * time.Second}).DialContext,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: rootCAs},
		TLSHandshakeTimeout:   config.RequestTimeout,
		ResponseHeaderTimeout: config.RequestTimeout,
		IdleConnTimeout:       30 * time.Second,
		MaxIdleConns:          8,
		MaxIdleConnsPerHost:   4,
	}
	base.Path = ""
	return &Client{
		baseURL: base, key: key,
		http:     &http.Client{Timeout: config.RequestTimeout, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		tokenTTL: config.TokenTTL, sessionTTLMinutes: config.SessionTTLMinutes, now: time.Now,
	}, nil
}

func parsePrivateKey(data []byte) (*rsa.PrivateKey, error) {
	block, rest := pem.Decode(data)
	if block == nil || len(bytes.TrimSpace(rest)) != 0 {
		return nil, fmt.Errorf("%w: expected one PEM RSA private key", ErrInvalidConfig)
	}
	var key *rsa.PrivateKey
	switch block.Type {
	case "RSA PRIVATE KEY":
		parsed, err := x509.ParsePKCS1PrivateKey(block.Bytes)
		if err == nil {
			key = parsed
		}
	case "PRIVATE KEY":
		parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err == nil {
			key, _ = parsed.(*rsa.PrivateKey)
		}
	}
	if key == nil || key.N.BitLen() < 2048 || key.Validate() != nil {
		return nil, fmt.Errorf("%w: provisioner key must be an unencrypted RSA private key of at least 2048 bits", ErrInvalidConfig)
	}
	return key, nil
}

func (c *Client) Close() { c.http.CloseIdleConnections() }

// WebSocketURL is the private upstream endpoint for the platform's authenticated
// WebSocket proxy. This URL must not be exposed as a public bypass route.
func (c *Client) WebSocketURL() string {
	endpoint := *c.baseURL
	endpoint.Path = "/jet/rdp"
	if endpoint.Scheme == "https" {
		endpoint.Scheme = "wss"
	} else {
		endpoint.Scheme = "ws"
	}
	return endpoint.String()
}

// TLSConfig returns a clone for the platform's WebSocket dialer, preserving the
// same verified Gateway TLS trust policy used for API calls.
func (c *Client) TLSConfig() *tls.Config {
	return c.http.Transport.(*http.Transport).TLSClientConfig.Clone()
}

func (c *Client) Prepare(ctx context.Context, sessionUUID, targetHostPort string, credential Credential) (*Prepared, error) {
	id, err := uuid.Parse(sessionUUID)
	if err != nil || id == uuid.Nil {
		return nil, fmt.Errorf("%w: session ID must be a UUID", ErrInvalidRequest)
	}
	destination, err := normalizeDestination(targetHostPort)
	if err != nil {
		return nil, err
	}
	targetUsername, err := credentialUsername(credential)
	if err != nil {
		return nil, err
	}
	proxyUsername, proxyPassword, err := syntheticCredentials(targetUsername, credential.Password)
	if err != nil {
		return nil, &APIError{Operation: "generate proxy credentials", cause: err}
	}
	now := c.now().UTC()
	expires := now.Add(c.tokenTTL)
	claims := jwt.MapClaims{
		"jet_aid": id.String(), "jet_ap": "rdp", "jet_cm": "fwd", "dst_hst": destination,
		"jet_rec": "none", "jet_flt": false, "jet_ttl": c.sessionTTLMinutes, "jet_reuse": 0,
		"jti": uuid.NewString(), "nbf": now.Add(-5 * time.Second).Unix(), "exp": expires.Unix(),
	}
	token, err := c.sign("ASSOCIATION", claims)
	if err != nil {
		return nil, err
	}
	operationID := uuid.NewString()
	operations := []provisionOperation{{
		ID: operationID, Kind: "provision-credentials", Token: token,
		TimeToLive: int64((c.tokenTTL + time.Second - 1) / time.Second),
		Proxy:      wireCredential{Kind: "username-password", Username: proxyUsername, Password: proxyPassword},
		Target:     wireCredential{Kind: "username-password", Username: targetUsername, Password: credential.Password},
	}}
	var responses []preflightResponse
	if err := c.request(ctx, http.MethodPost, "/jet/preflight", "gateway.preflight", "provision credentials", operations, &responses, false); err != nil {
		return nil, err
	}
	accepted := false
	for _, response := range responses {
		if response.OperationID != operationID {
			return nil, &APIError{Operation: "provision credentials", cause: ErrInvalidResponse}
		}
		switch response.Kind {
		case "ack":
			accepted = true
		case "alert":
			if response.AlertStatus != "info" {
				return nil, &APIError{Operation: "provision credentials", cause: ErrProvisionFailed}
			}
		default:
			return nil, &APIError{Operation: "provision credentials", cause: ErrInvalidResponse}
		}
	}
	if !accepted {
		return nil, &APIError{Operation: "provision credentials", cause: ErrProvisionFailed}
	}
	return &Prepared{Token: token, ProxyUsername: proxyUsername, ProxyPassword: proxyPassword, Destination: destination, ExpiresAt: expires}, nil
}

func normalizeDestination(value string) (string, error) {
	host, port, err := net.SplitHostPort(strings.TrimSpace(value))
	numericPort, portErr := strconv.Atoi(port)
	if err != nil || portErr != nil || numericPort < 1 || numericPort > 65535 || len(host) == 0 || len(host) > 253 || strings.ContainsAny(host, "/\\@?#") || strings.IndexFunc(host, unicode.IsSpace) >= 0 || strings.IndexFunc(host, unicode.IsControl) >= 0 {
		return "", fmt.Errorf("%w: destination must contain a host and numeric port", ErrInvalidRequest)
	}
	return net.JoinHostPort(host, strconv.Itoa(numericPort)), nil
}

func credentialUsername(credential Credential) (string, error) {
	username := strings.TrimSpace(credential.Username)
	domain := strings.TrimSpace(credential.Domain)
	if username == "" || credential.Password == "" || strings.IndexFunc(username+domain, unicode.IsControl) >= 0 || strings.ContainsRune(credential.Password, '\x00') {
		return "", fmt.Errorf("%w: Windows username and password are required", ErrInvalidRequest)
	}
	if domain != "" && !strings.ContainsAny(username, "\\@") {
		username = domain + `\` + username
	}
	return username, nil
}

func syntheticCredentials(targetUsername, targetPassword string) (string, string, error) {
	var userBytes [6]byte
	var passwordBytes [32]byte
	for {
		if _, err := rand.Read(userBytes[:]); err != nil {
			return "", "", err
		}
		if _, err := rand.Read(passwordBytes[:]); err != nil {
			return "", "", err
		}
		username := "opshub_" + hex.EncodeToString(userBytes[:])
		password := base64.RawURLEncoding.EncodeToString(passwordBytes[:])
		if username != targetUsername && password != targetPassword {
			return username, password, nil
		}
	}
}

func (c *Client) Terminate(ctx context.Context, sessionUUID string) error {
	id, err := uuid.Parse(sessionUUID)
	if err != nil || id == uuid.Nil {
		return fmt.Errorf("%w: session ID must be a UUID", ErrInvalidRequest)
	}
	return c.request(ctx, http.MethodPost, "/jet/session/"+id.String()+"/terminate", "gateway.session.terminate", "terminate session", nil, nil, true)
}

func (c *Client) ListSessions(ctx context.Context) ([]Session, error) {
	var sessions []Session
	if err := c.request(ctx, http.MethodGet, "/jet/sessions", "gateway.sessions.read", "list sessions", nil, &sessions, false); err != nil {
		return nil, err
	}
	return sessions, nil
}

func (c *Client) sign(contentType string, claims jwt.MapClaims) (string, error) {
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	token.Header["cty"] = contentType
	encoded, err := token.SignedString(c.key)
	if err != nil {
		return "", &APIError{Operation: "sign authorization", cause: ErrInvalidConfig}
	}
	return encoded, nil
}

func (c *Client) request(ctx context.Context, method, path, scope, operation string, body any, out any, notFoundOK bool) error {
	now := c.now().UTC()
	token, err := c.sign("SCOPE", jwt.MapClaims{"scope": scope, "jti": uuid.NewString(), "nbf": now.Add(-5 * time.Second).Unix(), "exp": now.Add(30 * time.Second).Unix()})
	if err != nil {
		return err
	}
	var payload []byte
	if body != nil {
		payload, err = json.Marshal(body)
		if err != nil {
			return &APIError{Operation: operation, cause: ErrInvalidRequest}
		}
		defer func() {
			for i := range payload {
				payload[i] = 0
			}
		}()
	}
	endpoint := *c.baseURL
	endpoint.Path = path
	req, err := http.NewRequestWithContext(ctx, method, endpoint.String(), bytes.NewReader(payload))
	if err != nil {
		return &APIError{Operation: operation, cause: ErrInvalidRequest}
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	response, err := c.http.Do(req)
	if err != nil {
		cause := ErrUnavailable
		if ctx.Err() != nil {
			cause = errors.Join(cause, ctx.Err())
		} else if errors.Is(err, context.DeadlineExceeded) {
			cause = errors.Join(cause, context.DeadlineExceeded)
		}
		return &APIError{Operation: operation, cause: cause}
	}
	defer response.Body.Close()
	if notFoundOK && response.StatusCode == http.StatusNotFound {
		return nil
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		cause := ErrUnavailable
		if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
			cause = ErrUnauthorized
		}
		return &APIError{Operation: operation, StatusCode: response.StatusCode, cause: cause}
	}
	if out == nil {
		return nil
	}
	decoder := json.NewDecoder(io.LimitReader(response.Body, 1024*1024))
	if err := decoder.Decode(out); err != nil {
		return &APIError{Operation: operation, cause: ErrInvalidResponse}
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return &APIError{Operation: operation, cause: ErrInvalidResponse}
	}
	return nil
}

type wireCredential struct {
	Kind     string `json:"kind"`
	Username string `json:"username"`
	Password string `json:"password"`
}
type provisionOperation struct {
	ID         string         `json:"id"`
	Kind       string         `json:"kind"`
	Token      string         `json:"token"`
	TimeToLive int64          `json:"time_to_live"`
	Proxy      wireCredential `json:"proxy_credential"`
	Target     wireCredential `json:"target_credential"`
}
type preflightResponse struct {
	OperationID string `json:"operation_id"`
	Kind        string `json:"kind"`
	AlertStatus string `json:"alert_status"`
}
