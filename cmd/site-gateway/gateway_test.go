package main

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"testing"

	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
)

func TestGatewayOnlyRelaysAgentRoutesAndUsesItsOwnIdentity(t *testing.T) {
	var seen string
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.URL.Path
		switch seen {
		case "/api/v1/public/agents/report":
			if r.Header.Get(agentgateway.RelayTokenHeader) != "gateway-token" || r.Header.Get("Authorization") != "Bearer node-token" {
				t.Error("gateway identity or node token changed")
			}
		case agentgateway.PublicPath + "/health":
			if r.Header.Get("Authorization") != "Bearer gateway-token" || r.Header.Get(agentgateway.RelayTokenHeader) != "" {
				t.Error("health used the wrong identity")
			}
		default:
			t.Errorf("unexpected upstream path %q", seen)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()
	base, _ := url.Parse(upstream.URL)
	g := gateway{upstream: base, transport: upstream.Client().Transport.(*http.Transport), identity: agentgateway.Identity{Token: "gateway-token"}}
	for _, route := range []struct {
		method, path, upstream string
		status                 int
	}{
		{http.MethodPost, "/api/v1/public/agents/report", "/api/v1/public/agents/report", 200},
		{http.MethodGet, "/health", agentgateway.PublicPath + "/health", 200},
		{http.MethodGet, "/api/v1/hosts", "", 404},
		{http.MethodGet, "/api/v1/public/agents/report", "", 404},
		{http.MethodPost, "/api/v1/public/site-gateways/claim", "", 404},
		{http.MethodPost, agentgateway.PublicPath + "/self-report", "", 404},
	} {
		seen = ""
		req := httptest.NewRequest(route.method, route.path, nil)
		req.Header.Set(agentgateway.RelayTokenHeader, "forged-gateway")
		req.Header.Set("Authorization", "Bearer node-token")
		recorder := httptest.NewRecorder()
		g.dataHandler().ServeHTTP(recorder, req)
		if recorder.Code != route.status || seen != route.upstream {
			t.Fatalf("%s got HTTP %d and upstream %q", route.path, recorder.Code, seen)
		}
	}
}

func TestGatewayOnlyDialsConfiguredNodeNetworks(t *testing.T) {
	g := gateway{networks: []netip.Prefix{netip.MustParsePrefix("192.168.10.0/24")}}
	if !g.allowed("192.168.10.41") || g.allowed("192.168.11.41") || g.allowed("127.0.0.1") || g.allowed("node.example.com") {
		t.Fatal("gateway accepted an address outside its configured site")
	}
}
