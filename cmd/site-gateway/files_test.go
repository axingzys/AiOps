package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
)

const testFileSiteURL = "https://gateway.example"

func TestSiteFileRoutesPreserveControlDuringTransfer(t *testing.T) {
	transfers := make(chan struct{}, 1)
	transfers <- struct{}{}
	handler := restrictSiteFileRequests(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}), transfers, false)

	tests := []struct {
		method string
		path   string
		want   int
	}{
		{http.MethodGet, "/files?path=C%3A%5CIncoming", http.StatusNoContent},
		{http.MethodGet, "/files/capabilities", http.StatusNoContent},
		{http.MethodGet, "/files/transfers/task_1", http.StatusNoContent},
		{http.MethodPut, "/files/transfers/task_1", http.StatusNoContent},
		{http.MethodDelete, "/files/transfers/task_1", http.StatusNoContent},
		{http.MethodPost, "/files/upload", http.StatusTooManyRequests},
		{http.MethodPatch, "/files/transfers/task_1", http.StatusTooManyRequests},
		{http.MethodGet, "/files/download?path=x", http.StatusNotFound},
		{http.MethodDelete, "/files?path=x", http.StatusNotFound},
		{http.MethodGet, "/files/transfers/task/other", http.StatusNotFound},
		{http.MethodGet, "/files/%63apabilities", http.StatusNotFound},
		{http.MethodGet, "http://another.example/files", http.StatusNotFound},
	}
	for _, tt := range tests {
		req := httptest.NewRequest(tt.method, tt.path, nil)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != tt.want {
			t.Errorf("%s %s = %d, want %d", tt.method, tt.path, w.Code, tt.want)
		}
	}
}

func TestSiteFileDownstreamProxyUsesOnlyBoundTarget(t *testing.T) {
	const remoteIP = "10.42.188.95"
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer target-token" || r.Header.Get("Cookie") != "" {
			t.Error("agent did not get only its own authorization")
		}
		if r.URL.Path == "/files/download" {
			http.Redirect(w, r, "http://unbound.example", http.StatusFound)
			return
		}
		if r.URL.Path != "/files" || r.URL.Query().Get("path") != `D:\上传` {
			t.Errorf("target Agent received incorrect path: %s", r.URL)
		}
		_, _ = io.WriteString(w, "target")
	}))
	defer agent.Close()
	address := agent.Listener.Addr().(*net.TCPAddr)
	g := &gateway{
		identity: agentgateway.Identity{URL: testFileSiteURL},
		networks: []netip.Prefix{netip.MustParsePrefix(remoteIP + "/32")},
	}
	assignment := &agentgateway.Assignment{
		SiteURL: testFileSiteURL,
		Target:  agentgateway.Target{Address: remoteIP, Port: address.Port, OS: "windows"},
	}
	transport := newSiteFilesHTTPTransport()
	defer transport.CloseIdleConnections()
	transport.DialContext = func(ctx context.Context, network, endpoint string) (net.Conn, error) {
		if endpoint != net.JoinHostPort(remoteIP, strconv.Itoa(address.Port)) {
			t.Errorf("unexpected upstream: %s", endpoint)
		}
		return (&net.Dialer{}).DialContext(ctx, network, address.String())
	}
	transfers := make(chan struct{}, 1)
	handler, err := g.siteFileTargetHandler(assignment, transport, transfers)
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/files?path="+url.QueryEscape(`D:\上传`), nil)
	req.Header.Set("Authorization", "Bearer target-token")
	req.Header.Set("Cookie", "browser-session=not-for-target")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK || w.Body.String() != "target" {
		t.Fatalf("proxy response: %d %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/files/download?path=x", nil)
	req.Header.Set("Authorization", "Bearer target-token")
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusBadGateway || w.Header().Get("Location") != "" {
		t.Fatalf("redirect reached frontend: %d %v", w.Code, w.Header())
	}
	assignment.Target.Address = "10.42.188.94"
	if _, err := g.siteFileTargetHandler(assignment, transport, transfers); err == nil {
		t.Fatal("accepted a target outside nodeNetworks")
	}
}

func TestSiteFileHTTPRunsInsideAuthenticatedOutboundStream(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	attached := make(chan net.Conn, 1)
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != agentgateway.FilesPath ||
			r.Header.Get("Authorization") != "Bearer gateway-identity" ||
			r.Header.Get(agentgateway.FilesTicketHeader) != "gateway-file-ticket" {
			http.Error(w, "invalid file attach", http.StatusUnauthorized)
			return
		}
		upgrader := websocket.Upgrader{}
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer ws.Close()
		var opened agentgateway.TerminalOpenResult
		if err := ws.ReadJSON(&opened); err != nil || !opened.Ready {
			t.Errorf("gateway file handshake: %+v, %v", opened, err)
			return
		}
		bridge, client := net.Pipe()
		attached <- client
		agentgateway.BridgeTerminal(ctx, bridge, ws)
	}))
	defer api.Close()
	upstream, err := url.Parse(api.URL)
	if err != nil {
		t.Fatal(err)
	}
	g := &gateway{
		identity:  agentgateway.Identity{Token: "gateway-identity", URL: testFileSiteURL},
		upstream:  upstream,
		transport: api.Client().Transport.(*http.Transport),
		localFiles: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			_, _ = io.Copy(w, req.Body)
		}),
	}
	gatewayDone := make(chan struct{})
	go func() {
		defer close(gatewayDone)
		g.serveSiteFiles(ctx, &agentgateway.Assignment{
			SiteURL:  testFileSiteURL,
			Target:   agentgateway.Target{OS: "windows"},
			Lease:    "gateway-file-ticket",
			Deadline: time.Now().Add(3 * time.Second),
		}, nil, make(chan struct{}, 1))
	}()
	client := &http.Client{Transport: &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			select {
			case conn := <-attached:
				return conn, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://site-file/files/upload", strings.NewReader("upload content"))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK || string(body) != "upload content" {
		t.Fatalf("file stream response: %d %q, %v", resp.StatusCode, body, err)
	}
	select {
	case <-gatewayDone:
	case <-ctx.Done():
		t.Fatal("file exchange did not close its outbound WebSocket")
	}
}
