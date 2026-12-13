package asset

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/internal/conf"
	"github.com/ydcloud-dy/opshub/pkg/desktop/gateway"
	"gorm.io/gorm"
)

type fakeDesktopGateway struct {
	credential    gateway.Credential
	calls         atomic.Int32
	terminated    atomic.Int32
	failTerminate bool
}

func (g *fakeDesktopGateway) Prepare(_ context.Context, _, target string, c gateway.Credential) (*gateway.Prepared, error) {
	g.calls.Add(1)
	g.credential = c
	return &gateway.Prepared{Token: "scoped-jwt", ProxyUsername: "temporary-user", ProxyPassword: "temporary-password", Destination: target, ExpiresAt: time.Now().Add(time.Minute)}, nil
}
func (g *fakeDesktopGateway) Terminate(context.Context, string) error {
	g.terminated.Add(1)
	if g.failTerminate {
		return errors.New("unavailable")
	}
	return nil
}
func (g *fakeDesktopGateway) WebSocketURL() string { return "ws://127.0.0.1:7171/jet/rdp" }
func (g *fakeDesktopGateway) TLSConfig() *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12}
}

func gatewayUseCase(t *testing.T) (*DesktopSessionUseCase, *fakeDesktopSessionRepo, *fakeDesktopGateway) {
	t.Helper()
	session := &DesktopSession{ID: 11, SessionUUID: uuid.NewString(), HostID: 2, UserID: 7, Provider: "ironrdp", Status: "creating", CreatedAt: time.Now(), UpdatedAt: time.Now()}
	repo := &fakeDesktopSessionRepo{sessions: map[uint]*DesktopSession{11: session}}
	host := &Host{Model: gorm.Model{ID: 2}, OSType: "windows", IP: "192.0.2.2", DesktopEnabled: true, DesktopIgnoreCert: true, DesktopCredentialID: 3}
	cred := &credentialCenterRepoStub{credential: &Credential{Type: "password", Protocol: "rdp", Username: "real-user", Password: "real-password", Domain: "real-domain"}}
	uc := NewDesktopSessionUseCase(&capabilityHostRepo{host: host}, cred, repo, conf.DesktopConfig{Enabled: true, Provider: "ironrdp", RecordingPath: t.TempDir()})
	gw := &fakeDesktopGateway{}
	uc.gateway = gw
	uc.gatewayErr = nil
	return uc, repo, gw
}
func preparedTicket(t *testing.T, r *DesktopConnectResponse) string {
	t.Helper()
	u, err := url.Parse(r.GatewayURL)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query().Get("ticket")
}

func TestDesktopConnectKeepsTargetSecretServerSide(t *testing.T) {
	uc, _, gw := gatewayUseCase(t)
	r, err := uc.PrepareConnection(context.Background(), 11, 7, nil)
	if err != nil {
		t.Fatal(err)
	}
	if gw.credential.Password != "real-password" || gw.credential.Domain != "real-domain" {
		t.Fatal("target credentials not supplied to private preflight")
	}
	b, _ := json.Marshal(r)
	for _, secret := range []string{"real-password", "real-user", "real-domain", "127.0.0.1:7171"} {
		if strings.Contains(string(b), secret) {
			t.Fatalf("browser response leaked %q", secret)
		}
	}
	if _, err := uc.PrepareConnection(context.Background(), 11, 7, nil); !errors.Is(err, ErrDesktopState) {
		t.Fatal("duplicate preparation permitted")
	}
	if _, err := uc.PrepareConnection(context.Background(), 11, 8, nil); !errors.Is(err, ErrDesktopAccess) {
		t.Fatal("other owner permitted")
	}
}

func TestDesktopConnectionModeControlsEffectsWithoutReducingResolution(t *testing.T) {
	for _, tc := range []struct {
		name                              string
		req                               *DesktopConnectRequest
		width, height, frameRate, bitrate int
		mode                              string
		performanceFlags                  uint32
	}{
		{"legacy-client", nil, 2560, 1440, 8, 2_000_000, DesktopModeHighQuality, 0x180},
		{"viewport-overrides-launch", &DesktopConnectRequest{Width: 1500, Height: 900}, 1500, 900, 8, 2_000_000, DesktopModeHighQuality, 0x180},
		{"low-4k", &DesktopConnectRequest{Width: 3840, Height: 2160, ConnectionMode: DesktopModeLowBandwidth}, 2560, 1440, 4, 800_000, DesktopModeLowBandwidth, 0xaf},
		{"high-4k", &DesktopConnectRequest{Width: 3840, Height: 2160, ConnectionMode: DesktopModeHighQuality}, 2560, 1440, 8, 2_000_000, DesktopModeHighQuality, 0x180},
		{"low-16-10", &DesktopConnectRequest{Width: 1920, Height: 1200, ConnectionMode: DesktopModeLowBandwidth}, 1920, 1200, 4, 800_000, DesktopModeLowBandwidth, 0xaf},
		{"high-16-10", &DesktopConnectRequest{Width: 1920, Height: 1200, ConnectionMode: DesktopModeHighQuality}, 1920, 1200, 8, 2_000_000, DesktopModeHighQuality, 0x180},
		{"narrow-window", &DesktopConnectRequest{Width: 390, Height: 700, ConnectionMode: DesktopModeLowBandwidth}, 640, 700, 4, 800_000, DesktopModeLowBandwidth, 0xaf},
		{"fixed-low-4k", &DesktopConnectRequest{Width: 3840, Height: 2160, ConnectionMode: DesktopModeLowBandwidth, FixedResolution: true}, 1280, 720, 4, 800_000, DesktopModeLowBandwidth, 0xaf},
	} {
		t.Run(tc.name, func(t *testing.T) {
			uc, repo, _ := gatewayUseCase(t)
			repo.sessions[11].Resolution = "3840x2160"
			response, err := uc.PrepareConnection(context.Background(), 11, 7, tc.req)
			if err != nil {
				t.Fatal(err)
			}
			if response.Width != tc.width || response.Height != tc.height || response.ConnectionMode != tc.mode || response.PerformanceFlags != tc.performanceFlags || response.Recording.FrameRate != tc.frameRate || response.Recording.VideoBitsPerSecond != tc.bitrate {
				t.Fatalf("unexpected connection configuration: %+v", response)
			}
			if response.FixedResolution != (tc.req != nil && tc.req.FixedResolution) {
				t.Fatal("response does not reflect the accepted fixed resolution setting")
			}
			info, err := uc.GetByID(context.Background(), 11, 7)
			if err != nil || info.ConnectionMode != tc.mode || info.Resolution != fmt.Sprintf("%dx%d", tc.width, tc.height) {
				t.Fatalf("mode or negotiated resolution missing from audit: %+v, %v", info, err)
			}
		})
	}
}

func TestDesktopConnectionRejectsInvalidModeBeforeIssuingTicket(t *testing.T) {
	for _, req := range []DesktopConnectRequest{{ConnectionMode: "unlimited"}, {Width: -1}, {Height: 20000}, {ConnectionMode: DesktopModeHighQuality, FixedResolution: true}} {
		uc, repo, gw := gatewayUseCase(t)
		if _, err := uc.PrepareConnection(context.Background(), 11, 7, &req); err == nil {
			t.Fatalf("accepted %+v", req)
		}
		if gw.calls.Load() != 0 || len(repo.updated) != 0 {
			t.Fatal("invalid options prepared a connection or changed the session")
		}
		if _, err := uc.PrepareConnection(context.Background(), 11, 7, nil); err != nil {
			t.Fatalf("invalid options consumed the connection: %v", err)
		}
	}
}
func TestDesktopTicketIsSingleUseBoundAndExpiring(t *testing.T) {
	for _, mode := range []string{"wrong-session", "expired", "replay", "concurrent"} {
		t.Run(mode, func(t *testing.T) {
			uc, _, _ := gatewayUseCase(t)
			r, _ := uc.PrepareConnection(context.Background(), 11, 7, nil)
			ticket := preparedTicket(t, r)
			switch mode {
			case "wrong-session":
				if _, err := uc.ClaimTunnel(context.Background(), 12, ticket); !errors.Is(err, ErrDesktopTicket) {
					t.Fatal(err)
				}
			case "expired":
				value, _ := uc.runtimes.Load(uint(11))
				value.(*desktopRuntime).expires = time.Now().Add(-time.Second)
				if _, err := uc.ClaimTunnel(context.Background(), 11, ticket); !errors.Is(err, ErrDesktopTicket) {
					t.Fatal(err)
				}
			case "replay":
				if _, err := uc.ClaimTunnel(context.Background(), 11, ticket); err != nil {
					t.Fatal(err)
				}
				if _, err := uc.ClaimTunnel(context.Background(), 11, ticket); !errors.Is(err, ErrDesktopTicket) {
					t.Fatal(err)
				}
			case "concurrent":
				var successes atomic.Int32
				var wg sync.WaitGroup
				for range 12 {
					wg.Add(1)
					go func() {
						defer wg.Done()
						if _, err := uc.ClaimTunnel(context.Background(), 11, ticket); err == nil {
							successes.Add(1)
						}
					}()
				}
				wg.Wait()
				if successes.Load() != 1 {
					t.Fatalf("claims=%d", successes.Load())
				}
			}
		})
	}
}
func TestDesktopCloseAndTimeoutCancelActualTunnel(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		t.Run(map[bool]string{false: "close", true: "timeout"}[timeout], func(t *testing.T) {
			uc, repo, gw := gatewayUseCase(t)
			r, _ := uc.PrepareConnection(context.Background(), 11, 7, nil)
			tunnel, err := uc.ClaimTunnel(context.Background(), 11, preparedTicket(t, r))
			if err != nil {
				t.Fatal(err)
			}
			if err := uc.Connected(context.Background(), 11, 7); err != nil {
				t.Fatal(err)
			}
			if timeout {
				repo.sessions[11].UpdatedAt = time.Now().Add(-3 * time.Minute)
				repo.staleSessions = []*DesktopSession{repo.sessions[11]}
				if n, err := uc.ReconcileStaleOpenSessions(context.Background(), time.Now()); err != nil || n != 1 {
					t.Fatalf("%d %v", n, err)
				}
			} else {
				if err := uc.Close(context.Background(), 11, 7, "test"); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case <-tunnel.Context.Done():
			default:
				t.Fatal("actual websocket context not cancelled")
			}
			if gw.terminated.Load() != 1 {
				t.Fatal("gateway session not terminated")
			}
			if err := uc.Connected(context.Background(), 11, 7); !errors.Is(err, ErrDesktopState) {
				t.Fatal("closed session became active")
			}
		})
	}
}
func TestDesktopTargetStrictCertificatePolicyIsNotSilentlyIgnored(t *testing.T) {
	uc, _, gw := gatewayUseCase(t)
	uc.hostRepo.(*capabilityHostRepo).host.DesktopIgnoreCert = false
	if _, err := uc.PrepareConnection(context.Background(), 11, 7, nil); err == nil {
		t.Fatal("strict policy ignored")
	}
	if gw.calls.Load() != 0 {
		t.Fatal("contacted gateway despite unsupported policy")
	}
}
func TestDesktopDeleteRejectsOutsideRecordingAndOpenSession(t *testing.T) {
	uc, repo, _ := gatewayUseCase(t)
	file := filepath.Join(t.TempDir(), "keep.webm")
	if err := os.WriteFile(file, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	repo.sessions[11].RecordingPath = file
	if err := uc.Delete(context.Background(), 11); err == nil {
		t.Fatal("deleted active session")
	}
	repo.sessions[11].Status = "closed"
	if err := uc.Delete(context.Background(), 11); err == nil {
		t.Fatal("deleted outside path")
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal(err)
	}
}
func TestDesktopReconcilerDoesNotCloseRefreshedSession(t *testing.T) {
	uc, repo, gw := gatewayUseCase(t)
	repo.staleSessions = []*DesktopSession{{ID: 11, UpdatedAt: time.Now().Add(-3 * time.Minute)}}
	if n, err := uc.ReconcileStaleOpenSessions(context.Background(), time.Now()); err != nil || n != 0 {
		t.Fatalf("%d %v", n, err)
	}
	if gw.terminated.Load() != 0 {
		t.Fatal("refreshed session terminated")
	}
}

func TestDesktopConnectReflectsDownloadPolicy(t *testing.T) {
	for _, disableUpload := range []bool{false, true} {
		for _, disableDownload := range []bool{false, true} {
			uc, _, _ := gatewayUseCase(t)
			uc.cfg.DisableUpload = disableUpload
			uc.cfg.DisableDownload = disableDownload
			resp, err := uc.PrepareConnection(context.Background(), 11, 7, nil)
			if err != nil {
				t.Fatal(err)
			}
			if resp.FileUploadEnabled == nil || *resp.FileUploadEnabled != !disableUpload {
				t.Fatalf("disableUpload=%v got fileUploadEnabled=%v", disableUpload, resp.FileUploadEnabled)
			}
			if resp.FileDownloadEnabled == nil || *resp.FileDownloadEnabled != !disableDownload {
				t.Fatalf("disableDownload=%v got fileDownloadEnabled=%v", disableDownload, resp.FileDownloadEnabled)
			}
		}
	}
}
