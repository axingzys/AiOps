package asset

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/asn1"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/internal/conf"
	"github.com/ydcloud-dy/opshub/pkg/desktop/gateway"
)

type desktopTunnelHostRepo struct{ assetbiz.HostRepo }

func (desktopTunnelHostRepo) GetByID(_ context.Context, id uint) (*assetbiz.Host, error) {
	host := &assetbiz.Host{IP: "192.0.2.10", OSType: "windows", DesktopEnabled: true,
		DesktopProtocol: "rdp", DesktopPort: 3389, DesktopSecurity: "nla", DesktopIgnoreCert: true, DesktopCredentialID: 23}
	host.ID = id
	return host, nil
}

type desktopTunnelCredentialRepo struct{ assetbiz.CredentialRepo }

func (desktopTunnelCredentialRepo) GetByIDDecrypted(_ context.Context, id uint) (*assetbiz.Credential, error) {
	return &assetbiz.Credential{ID: id, Protocol: "rdp", Type: "password", Username: "test-user", Password: "test-password"}, nil
}

type desktopTunnelFrame struct {
	kind int
	data []byte
}

type desktopTunnelFixture struct {
	revoked       atomic.Bool
	useCase       *assetbiz.DesktopSessionUseCase
	prepared      *assetbiz.DesktopConnectResponse
	browser       *websocket.Conn
	frames        chan desktopTunnelFrame
	gatewayClosed chan struct{}
	proxyClosed   chan struct{}
	gatewayURL    string
	keyFile       string
}

func newDesktopTunnelFixture(t *testing.T) *desktopTunnelFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)
	f := &desktopTunnelFixture{frames: make(chan desktopTunnelFrame, 8), gatewayClosed: make(chan struct{}), proxyClosed: make(chan struct{})}
	upstreamHandler := http.NewServeMux()
	upstreamHandler.HandleFunc("POST /jet/preflight", func(w http.ResponseWriter, r *http.Request) {
		var operations []struct {
			ID string `json:"id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&operations); err != nil || len(operations) != 1 || operations[0].ID == "" {
			http.Error(w, "invalid preflight", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]map[string]string{{"kind": "ack", "operation_id": operations[0].ID}})
	})
	upstreamHandler.HandleFunc("POST /jet/session/{id}/terminate", func(w http.ResponseWriter, _ *http.Request) {
		// Deliberately do not close the WebSocket here: the proxy's lifecycle
		// cancellation must close both sockets without relying on the Gateway.
		w.WriteHeader(http.StatusNoContent)
	})
	upstreamHandler.HandleFunc("GET /jet/rdp", func(w http.ResponseWriter, r *http.Request) {
		defer close(f.gatewayClosed)
		upgrader := websocket.Upgrader{Subprotocols: []string{"test.rdp.v1"}}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("fake Gateway upgrade failed: %v", err)
			return
		}
		defer conn.Close()
		_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
		for {
			kind, payload, err := conn.ReadMessage()
			if err != nil {
				return
			}
			f.frames <- desktopTunnelFrame{kind: kind, data: payload}
			if err := conn.WriteMessage(kind, payload); err != nil {
				return
			}
		}
	})
	upstream := httptest.NewServer(upstreamHandler)
	t.Cleanup(upstream.Close)
	f.gatewayURL = upstream.URL
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f.keyFile = filepath.Join(t.TempDir(), "provisioner.key")
	if err := os.WriteFile(f.keyFile, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), 0600); err != nil {
		t.Fatal(err)
	}
	repo := &desktopGatewayTestRepo{session: assetbiz.DesktopSession{ID: 11, HostID: 97, UserID: 7,
		SessionUUID: uuid.NewString(), Provider: "ironrdp", Protocol: "rdp", Status: "creating", UpdatedAt: time.Now()}}
	f.useCase = assetbiz.NewDesktopSessionUseCase(desktopTunnelHostRepo{}, desktopTunnelCredentialRepo{}, repo,
		conf.DesktopConfig{Enabled: true, Provider: "ironrdp", GatewayURL: upstream.URL, GatewayProvisionerPrivateKeyFile: f.keyFile, TokenTTLSeconds: 60})
	f.prepared, err = f.useCase.PrepareConnection(context.Background(), 11, 7, &assetbiz.DesktopConnectRequest{
		Authorize: func(context.Context) error {
			if f.revoked.Load() {
				return errors.New("session revoked")
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	s := NewDesktopService(f.useCase, nil, &desktopFileTestPermissions{allowed: true})
	router := gin.New()
	router.GET("/api/v1/public/desktop-sessions/:id/tunnel", func(c *gin.Context) {
		defer close(f.proxyClosed)
		s.TunnelDesktopSession(c)
	})
	platform := httptest.NewServer(router)
	t.Cleanup(platform.Close)
	t.Cleanup(func() {
		if f.browser != nil {
			_ = f.browser.Close()
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = f.useCase.Close(ctx, 11, 7, "test_cleanup")
	})
	dialer := websocket.Dialer{HandshakeTimeout: 2 * time.Second, Subprotocols: []string{"test.rdp.v1", "fallback"}}
	f.browser, _, err = dialer.Dial("ws"+strings.TrimPrefix(platform.URL, "http")+f.prepared.GatewayURL, http.Header{"Origin": {platform.URL}})
	if err != nil {
		t.Fatalf("platform tunnel upgrade failed: %v", err)
	}
	if f.browser.Subprotocol() != "test.rdp.v1" {
		t.Fatalf("Gateway subprotocol was not preserved: %q", f.browser.Subprotocol())
	}
	return f
}

func desktopTunnelCleanPath(t *testing.T, token, destination string) []byte {
	t.Helper()
	var fields []byte
	for _, field := range []struct {
		tag   int
		value any
	}{{0, 3390}, {2, destination}, {3, token}, {6, []byte{3, 0, 0, 19, 14, 224, 0, 0, 0, 0, 0, 1, 0, 8, 0, 3, 0, 0, 0}}} {
		var inner []byte
		var err error
		if value, ok := field.value.(string); ok {
			inner, err = asn1.MarshalWithParams(value, "utf8")
		} else {
			inner, err = asn1.Marshal(field.value)
		}
		if err != nil {
			t.Fatal(err)
		}
		outer, err := asn1.Marshal(asn1.RawValue{Class: asn1.ClassContextSpecific, Tag: field.tag, IsCompound: true, Bytes: inner})
		if err != nil {
			t.Fatal(err)
		}
		fields = append(fields, outer...)
	}
	pdu, err := asn1.Marshal(asn1.RawValue{Tag: asn1.TagSequence, IsCompound: true, Bytes: fields})
	if err != nil {
		t.Fatal(err)
	}
	return pdu
}

func assertDesktopTunnelClosed(t *testing.T, f *desktopTunnelFixture) {
	t.Helper()
	_ = f.browser.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, _, err := f.browser.ReadMessage()
	var networkError net.Error
	if err == nil || (errors.As(err, &networkError) && networkError.Timeout()) {
		t.Fatalf("browser socket was not closed promptly: %v", err)
	}
	for name, closed := range map[string]<-chan struct{}{"Gateway": f.gatewayClosed, "proxy handler": f.proxyClosed} {
		select {
		case <-closed:
		case <-time.After(2 * time.Second):
			t.Fatalf("%s did not close promptly", name)
		}
	}
}

func TestDesktopTunnelRejectsAnotherSessionTokenBeforeForwarding(t *testing.T) {
	f := newDesktopTunnelFixture(t)
	// Obtain a second genuinely signed token from the same production client,
	// proving that a valid Gateway token still cannot replace this session's token.
	client, err := gateway.NewClient(gateway.Config{BaseURL: f.gatewayURL, ProvisionerPrivateKeyFile: f.keyFile})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	other, err := client.Prepare(context.Background(), uuid.NewString(), f.prepared.Destination, gateway.Credential{Username: "test-user", Password: "test-password"})
	if err != nil {
		t.Fatal(err)
	}
	frame := desktopTunnelCleanPath(t, other.Token, f.prepared.Destination)
	if err := f.browser.WriteMessage(websocket.BinaryMessage, frame); err != nil {
		t.Fatal(err)
	}
	assertDesktopTunnelClosed(t, f)
	select {
	case <-f.frames:
		t.Fatal("another session's token reached the Gateway")
	default:
	}
}

func TestDesktopTunnelCloseInterruptsWaitingForFirstFrame(t *testing.T) {
	f := newDesktopTunnelFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := f.useCase.Close(ctx, 11, 7, "user_closed"); err != nil {
		t.Fatal(err)
	}
	assertDesktopTunnelClosed(t, f)
	select {
	case <-f.frames:
		t.Fatal("Gateway received data before the first frame was sent")
	default:
	}
}

func TestDesktopTunnelRelaysBoundPDUAndClosesBothSockets(t *testing.T) {
	f := newDesktopTunnelFixture(t)
	for _, payload := range [][]byte{
		desktopTunnelCleanPath(t, f.prepared.AuthToken, f.prepared.Destination),
		{0x03, 0x00, 0x00, 0x08, 0x01, 0x02, 0x03, 0x04},
	} {
		if err := f.browser.WriteMessage(websocket.BinaryMessage, payload); err != nil {
			t.Fatal(err)
		}
		select {
		case frame := <-f.frames:
			if frame.kind != websocket.BinaryMessage || !bytes.Equal(frame.data, payload) {
				t.Fatal("Gateway received a changed frame")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("Gateway did not receive the frame")
		}
		_ = f.browser.SetReadDeadline(time.Now().Add(2 * time.Second))
		kind, echoed, err := f.browser.ReadMessage()
		if err != nil || kind != websocket.BinaryMessage || !bytes.Equal(echoed, payload) {
			t.Fatalf("Gateway reply was not relayed intact: kind=%d err=%v", kind, err)
		}
	}
	if err := f.useCase.Connected(context.Background(), 11, 7); err != nil {
		t.Fatal(err)
	}
	if err := f.useCase.Close(context.Background(), 11, 7, "user_closed"); err != nil {
		t.Fatal(err)
	}
	assertDesktopTunnelClosed(t, f)
}

func TestDesktopTunnelClosesWhenSessionIsRevoked(t *testing.T) {
	f := newDesktopTunnelFixture(t)
	f.revoked.Store(true)
	timer := time.NewTimer(8 * time.Second)
	defer timer.Stop()
	select {
	case <-f.proxyClosed:
	case <-timer.C:
		t.Fatal("desktop tunnel stayed open after the human session was revoked")
	}
	assertDesktopTunnelClosed(t, f)
	session, err := f.useCase.GetByID(context.Background(), 11, 7)
	if err != nil || session.Status != "closed" || session.CloseReason != "permission_revoked" {
		t.Fatalf("revoked desktop state was not persisted: %+v, %v", session, err)
	}
}
