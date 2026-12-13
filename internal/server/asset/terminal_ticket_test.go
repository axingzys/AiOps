package asset

import (
	"crypto/tls"
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTerminalTicketIsHostBoundAndSingleUse(t *testing.T) {
	clock := time.Date(2026, 9, 5, 1, 2, 3, 0, time.UTC)
	store := newTerminalTicketStore(45 * time.Second)
	store.now = func() time.Time { return clock }

	ticket, expiresAt, err := store.Issue(&rbacservice.JwtClaims{UserID: 17, Username: "operator"}, 23)
	if err != nil {
		t.Fatalf("issue ticket: %v", err)
	}
	if ticket == "" || expiresAt.Sub(clock) != 45*time.Second {
		t.Fatalf("unexpected ticket response: ticket=%q expiresAt=%s", ticket, expiresAt)
	}
	if _, err := store.Consume(ticket, 24); err == nil {
		t.Fatal("ticket must not be accepted for another host")
	}

	record, err := store.Consume(ticket, 23)
	if err != nil {
		t.Fatalf("consume ticket: %v", err)
	}
	if record.UserID != 17 || record.Username != "operator" || record.HostID != 23 {
		t.Fatalf("unexpected ticket record: %#v", record)
	}
	if _, err := store.Consume(ticket, 23); err == nil {
		t.Fatal("ticket must only be consumed once")
	}
}

func TestTerminalTicketExpires(t *testing.T) {
	clock := time.Date(2026, 9, 5, 1, 2, 3, 0, time.UTC)
	store := newTerminalTicketStore(30 * time.Second)
	store.now = func() time.Time { return clock }
	ticket, _, err := store.Issue(&rbacservice.JwtClaims{UserID: 17, Username: "operator"}, 23)
	if err != nil {
		t.Fatalf("issue ticket: %v", err)
	}

	clock = clock.Add(30 * time.Second)
	if _, err := store.Consume(ticket, 23); err == nil {
		t.Fatal("expired ticket must be rejected")
	}
}

func TestTerminalTicketConcurrentConsumeSucceedsOnce(t *testing.T) {
	store := newTerminalTicketStore(45 * time.Second)
	ticket, _, err := store.Issue(&rbacservice.JwtClaims{UserID: 17, Username: "operator"}, 23)
	if err != nil {
		t.Fatalf("issue ticket: %v", err)
	}

	var successes atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, consumeErr := store.Consume(ticket, 23); consumeErr == nil {
				successes.Add(1)
			}
		}()
	}
	wg.Wait()
	if got := successes.Load(); got != 1 {
		t.Fatalf("single-use ticket consumed %d times", got)
	}
}

func TestTerminalWebSocketOriginAllowed(t *testing.T) {
	tests := []struct {
		name           string
		host           string
		origin         string
		forwardedHost  string
		forwardedProto string
		tls            bool
		want           bool
	}{
		{name: "same http origin", host: "192.168.1.12", origin: "http://192.168.1.12", want: true},
		{name: "same https origin", host: "ops.example.com", origin: "https://ops.example.com", tls: true, want: true},
		{name: "forwarded https origin", host: "backend:9876", origin: "https://ops.example.com", forwardedHost: "ops.example.com", forwardedProto: "https", want: true},
		{name: "different hostname", host: "ops.example.com", origin: "https://evil.example.com", tls: true, want: false},
		{name: "different port", host: "ops.example.com:8443", origin: "https://ops.example.com", tls: true, want: false},
		{name: "scheme mismatch", host: "ops.example.com", origin: "https://ops.example.com", want: false},
		{name: "missing origin", host: "ops.example.com", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "http://"+tt.host+"/terminal", nil)
			req.Host = tt.host
			req.Header.Set("Origin", tt.origin)
			if tt.forwardedHost != "" {
				req.Header.Set("X-Forwarded-Host", tt.forwardedHost)
			}
			if tt.forwardedProto != "" {
				req.Header.Set("X-Forwarded-Proto", tt.forwardedProto)
			}
			if tt.tls {
				req.TLS = &tls.ConnectionState{}
			}
			if got := terminalWebSocketOriginAllowed(req); got != tt.want {
				t.Fatalf("terminalWebSocketOriginAllowed() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestTerminalTicketComesFromDedicatedSubprotocol(t *testing.T) {
	req := httptest.NewRequest("GET", "http://opshub.example/terminal", nil)
	req.Header.Set("Sec-WebSocket-Protocol", "opshub-terminal, opshub-ticket.ticket-value")
	if got := terminalTicketFromSubprotocol(req); got != "ticket-value" {
		t.Fatalf("unexpected terminal ticket: %q", got)
	}

	req.Header.Set("Sec-WebSocket-Protocol", "opshub-ticket.ticket-value")
	if got := terminalTicketFromSubprotocol(req); got != "" {
		t.Fatalf("ticket without terminal protocol must be rejected: %q", got)
	}

	req.Header.Set("Sec-WebSocket-Protocol", "opshub-terminal, opshub-ticket.first, opshub-ticket.second")
	if got := terminalTicketFromSubprotocol(req); got != "" {
		t.Fatalf("multiple ticket protocols must be rejected: %q", got)
	}

	// A long-lived JWT in the legacy URL parameter is deliberately ignored by
	// the public WebSocket endpoint. Only an opaque ticket issued into the
	// in-memory store and sent through the dedicated subprotocol can be consumed.
	req = httptest.NewRequest("GET", "http://opshub.example/terminal?token=header.payload.signature", nil)
	req.Header.Set("Sec-WebSocket-Protocol", terminalWSSubprotocol)
	if got := terminalTicketFromSubprotocol(req); got != "" {
		t.Fatalf("legacy JWT query must not authenticate public terminal route: %q", got)
	}
}
