package lifecycle

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type DNSResolver interface {
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
}

type IntegrationEndpointPolicy struct {
	AllowHTTP             bool
	AllowedPrivateHosts   map[string]struct{}
	AllowedPrivateCIDRs   []*net.IPNet
	DNSResolver           DNSResolver
	DNSTimeout            time.Duration
	ConnectTimeout        time.Duration
	TLSHandshakeTimeout   time.Duration
	ResponseHeaderTimeout time.Duration
	TotalTimeout          time.Duration
	MaxResponseBytes      int64
	MaxRedirects          int
}

func DefaultIntegrationEndpointPolicy() IntegrationEndpointPolicy {
	return IntegrationEndpointPolicy{
		AllowedPrivateHosts: map[string]struct{}{}, AllowedPrivateCIDRs: []*net.IPNet{},
		DNSResolver: net.DefaultResolver, DNSTimeout: 3 * time.Second, ConnectTimeout: 5 * time.Second,
		TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 10 * time.Second,
		TotalTimeout: 20 * time.Second, MaxResponseBytes: 2 << 20, MaxRedirects: 3,
	}
}

type ValidatedEndpoint struct {
	URL       *url.URL
	Addresses []net.IP
}

func ValidateIntegrationEndpoint(ctx context.Context, raw string, policy IntegrationEndpointPolicy) (ValidatedEndpoint, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.Opaque != "" {
		return ValidatedEndpoint{}, errors.New("integration endpoint is invalid")
	}
	if parsed.User != nil || parsed.Fragment != "" {
		return ValidatedEndpoint{}, errors.New("integration endpoint must not contain userinfo or fragment")
	}
	if parsed.Scheme != "https" && !(parsed.Scheme == "http" && policy.AllowHTTP) {
		return ValidatedEndpoint{}, errors.New("integration endpoint requires HTTPS")
	}
	host := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return ValidatedEndpoint{}, errors.New("loopback integration endpoint is forbidden")
	}
	if policy.DNSResolver == nil {
		return ValidatedEndpoint{}, errors.New("integration DNS resolver is not configured")
	}
	lookupContext := ctx
	cancel := func() {}
	if policy.DNSTimeout > 0 {
		lookupContext, cancel = context.WithTimeout(ctx, policy.DNSTimeout)
	}
	defer cancel()
	var resolved []net.IPAddr
	if direct := net.ParseIP(host); direct != nil {
		resolved = []net.IPAddr{{IP: direct}}
	} else {
		resolved, err = policy.DNSResolver.LookupIPAddr(lookupContext, host)
		if err != nil {
			return ValidatedEndpoint{}, errors.New("integration endpoint DNS lookup failed")
		}
	}
	if len(resolved) == 0 {
		return ValidatedEndpoint{}, errors.New("integration endpoint has no address")
	}
	addresses := make([]net.IP, 0, len(resolved))
	for _, address := range resolved {
		if err := validateIntegrationIP(host, address.IP, policy); err != nil {
			return ValidatedEndpoint{}, err
		}
		addresses = append(addresses, append(net.IP(nil), address.IP...))
	}
	parsed.Host = normalizedURLHost(host, parsed.Port())
	return ValidatedEndpoint{URL: parsed, Addresses: addresses}, nil
}

func validateIntegrationIP(host string, ip net.IP, policy IntegrationEndpointPolicy) error {
	if ip == nil || ip.IsUnspecified() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() {
		return errors.New("integration endpoint resolves to a forbidden address")
	}
	if isMetadataAddress(ip) {
		return errors.New("metadata service address is forbidden")
	}
	if ip.IsPrivate() {
		if _, hostAllowed := policy.AllowedPrivateHosts[host]; !hostAllowed {
			return errors.New("private integration endpoint host is not allowlisted")
		}
		for _, network := range policy.AllowedPrivateCIDRs {
			if network != nil && network.Contains(ip) {
				return nil
			}
		}
		return errors.New("private integration endpoint address is not allowlisted")
	}
	return nil
}

func isMetadataAddress(ip net.IP) bool {
	metadata := []net.IP{
		net.ParseIP("169.254.169.254"),
		net.ParseIP("100.100.100.200"),
		net.ParseIP("fd00:ec2::254"),
	}
	for _, candidate := range metadata {
		if ip.Equal(candidate) {
			return true
		}
	}
	return false
}

func normalizedURLHost(host, port string) string {
	if strings.Contains(host, ":") {
		if port == "" {
			return "[" + host + "]"
		}
		return net.JoinHostPort(host, port)
	}
	if port == "" {
		return host
	}
	return net.JoinHostPort(host, port)
}

func NewIntegrationHTTPClient(policy IntegrationEndpointPolicy) (*http.Client, error) {
	if policy.ConnectTimeout <= 0 || policy.TLSHandshakeTimeout <= 0 || policy.ResponseHeaderTimeout <= 0 || policy.TotalTimeout <= 0 || policy.MaxResponseBytes <= 0 || policy.MaxRedirects < 0 {
		return nil, errors.New("integration HTTP policy has invalid limits")
	}
	dialer := &net.Dialer{Timeout: policy.ConnectTimeout, KeepAlive: 30 * time.Second}
	transport := &http.Transport{
		Proxy:                 nil,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:   policy.TLSHandshakeTimeout,
		ResponseHeaderTimeout: policy.ResponseHeaderTimeout,
		IdleConnTimeout:       30 * time.Second,
		MaxIdleConns:          16,
		MaxIdleConnsPerHost:   2,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, errors.New("integration dial address is invalid")
			}
			scheme := "https"
			if port == "80" {
				scheme = "http"
			}
			validated, err := ValidateIntegrationEndpoint(ctx, scheme+"://"+normalizedURLHost(host, port), policy)
			if err != nil {
				return nil, err
			}
			var lastErr error
			for _, ip := range validated.Addresses {
				connection, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
				if dialErr == nil {
					return connection, nil
				}
				lastErr = dialErr
			}
			return nil, fmt.Errorf("integration endpoint connection failed: %w", lastErr)
		},
	}
	client := &http.Client{Transport: validatingIntegrationTransport{policy: policy, next: transport}, Timeout: policy.TotalTimeout}
	client.CheckRedirect = func(request *http.Request, via []*http.Request) error {
		if len(via) >= policy.MaxRedirects {
			return errors.New("integration redirect limit exceeded")
		}
		if _, err := ValidateIntegrationEndpoint(request.Context(), request.URL.String(), policy); err != nil {
			return err
		}
		request.Header.Del("Cookie")
		if len(via) > 0 && !strings.EqualFold(via[len(via)-1].URL.Hostname(), request.URL.Hostname()) {
			request.Header.Del("Authorization")
		}
		return nil
	}
	return client, nil
}

type validatingIntegrationTransport struct {
	policy IntegrationEndpointPolicy
	next   http.RoundTripper
}

func (transport validatingIntegrationTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request == nil || request.URL == nil {
		return nil, errors.New("integration request is invalid")
	}
	if _, err := ValidateIntegrationEndpoint(request.Context(), request.URL.String(), transport.policy); err != nil {
		return nil, err
	}
	request.Header.Del("Cookie")
	return transport.next.RoundTrip(request)
}

func ReadLimitedIntegrationResponse(response *http.Response, maxBytes int64) ([]byte, error) {
	if response == nil || response.Body == nil || maxBytes <= 0 {
		return nil, errors.New("invalid integration response")
	}
	defer response.Body.Close()
	if response.ContentLength > maxBytes {
		return nil, errors.New("integration response exceeds size limit")
	}
	payload, err := io.ReadAll(io.LimitReader(response.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(payload)) > maxBytes {
		return nil, errors.New("integration response exceeds size limit")
	}
	return payload, nil
}

func ValidatedExternalLink(ctx context.Context, raw string, policy IntegrationEndpointPolicy, allowedQueryKeys map[string]struct{}) (string, error) {
	validated, err := ValidateIntegrationEndpoint(ctx, raw, policy)
	if err != nil {
		return "", err
	}
	query := validated.URL.Query()
	for key := range query {
		if _, allowed := allowedQueryKeys[key]; !allowed {
			query.Del(key)
		}
	}
	validated.URL.RawQuery = query.Encode()
	return validated.URL.String(), nil
}

func ParseAllowedCIDRs(values []string) ([]*net.IPNet, error) {
	result := make([]*net.IPNet, 0, len(values))
	for index, value := range values {
		_, network, err := net.ParseCIDR(strings.TrimSpace(value))
		if err != nil {
			return nil, fmt.Errorf("invalid CIDR at index %s", strconv.Itoa(index))
		}
		result = append(result, network)
	}
	return result, nil
}
