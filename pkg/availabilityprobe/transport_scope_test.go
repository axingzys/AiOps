package availabilityprobe

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
)

func TestScopedHTTPProbeDoesNotDialOutsideAuthenticatedOrigin(t *testing.T) {
	var dialed atomic.Uint32
	probe := Config{
		Type: "http", Target: "http://service.fixture", Timeout: 2,
		Method: "GET", RestrictRedirects: true,
		AuthMethod: "basic", Username: "fixture", Password: "fixture",
		DialContext: func(_ context.Context, _ string, address string) (net.Conn, error) {
			dialed.Add(1)
			if address != "service.fixture:80" {
				return nil, fmt.Errorf("unexpected network destination %q", address)
			}
			client, server := net.Pipe()
			go func() {
				defer server.Close()
				req, err := http.ReadRequest(bufio.NewReader(server))
				if err != nil {
					return
				}
				req.Body.Close()
				fmt.Fprint(server, "HTTP/1.1 302 Found\r\nLocation: http://elsewhere.fixture/\r\nContent-Length: 0\r\n\r\n")
			}()
			return client, nil
		},
	}
	result := Run(context.Background(), probe)
	if result.Status != "abnormal" || dialed.Load() != 1 {
		t.Fatalf("unexpected redirect result: %#v with %d dials", result, dialed.Load())
	}
}

func TestScopedTransportDoesNotUseProxy(t *testing.T) {
	transport, err := probeTransport(context.Background(), Config{DialContext: (&net.Dialer{}).DialContext})
	if err != nil || transport.Proxy != nil {
		t.Fatalf("scoped dialer must bypass environment proxies: %v", err)
	}
	if _, err := probeTransport(context.Background(), Config{
		DialContext: (&net.Dialer{}).DialContext,
		Options:     Options{ProxyURL: "http://proxy.fixture:3128"},
	}); err == nil {
		t.Fatal("scoped dialer accepted explicit proxy")
	}
}
