package lifecycle

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
)

type resolverMap map[string][]net.IPAddr

func (resolver resolverMap) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	return resolver[host], nil
}

func TestValidateIntegrationEndpointBlocksSSRFAndRequiresExplicitPrivatePolicy(t *testing.T) {
	policy := DefaultIntegrationEndpointPolicy()
	policy.DNSResolver = resolverMap{
		"public.example":   {{IP: net.ParseIP("93.184.216.34")}},
		"private.example":  {{IP: net.ParseIP("10.0.0.8")}},
		"mixed.example":    {{IP: net.ParseIP("93.184.216.34")}, {IP: net.ParseIP("127.0.0.1")}},
		"metadata.example": {{IP: net.ParseIP("169.254.169.254")}},
	}
	if _, err := ValidateIntegrationEndpoint(context.Background(), "https://public.example/api", policy); err != nil {
		t.Fatalf("public endpoint: %v", err)
	}
	for _, endpoint := range []string{"https://private.example", "https://mixed.example", "https://metadata.example", "https://localhost", "http://public.example"} {
		if _, err := ValidateIntegrationEndpoint(context.Background(), endpoint, policy); err == nil {
			t.Fatalf("unsafe endpoint accepted: %s", endpoint)
		}
	}
	policy.AllowHTTP = true
	policy.AllowedPrivateHosts["private.example"] = struct{}{}
	policy.AllowedPrivateCIDRs, _ = ParseAllowedCIDRs([]string{"10.0.0.0/24"})
	if _, err := ValidateIntegrationEndpoint(context.Background(), "http://private.example:3100", policy); err != nil {
		t.Fatalf("explicit internal endpoint: %v", err)
	}
}

func TestExternalLinkDropsUnapprovedQueryAndCredentials(t *testing.T) {
	policy := DefaultIntegrationEndpointPolicy()
	policy.DNSResolver = resolverMap{"grafana.example": {{IP: net.ParseIP("93.184.216.34")}}}
	link, err := ValidatedExternalLink(context.Background(), "https://grafana.example/explore?orgId=1&token=secret", policy, map[string]struct{}{"orgId": {}})
	if err != nil || link != "https://grafana.example/explore?orgId=1" {
		t.Fatalf("external link = %q, %v", link, err)
	}
	if _, err := ValidatedExternalLink(context.Background(), "https://user:password@grafana.example", policy, nil); err == nil {
		t.Fatal("userinfo must fail")
	}
}

func TestReadLimitedIntegrationResponse(t *testing.T) {
	response := &http.Response{Body: io.NopCloser(strings.NewReader("12345")), ContentLength: -1}
	if _, err := ReadLimitedIntegrationResponse(response, 4); err == nil {
		t.Fatal("oversize response must fail")
	}
}
