package asset

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

type siteRDPTestConnector struct {
	hostID        uint
	gateway       uint
	selfGatewayID uint
	stream        net.Conn
	err           error
}

func (connector *siteRDPTestConnector) SiteRDPGatewayID(_ context.Context, host *Host) (uint, error) {
	if host.AgentSiteGatewayID != 0 {
		return host.AgentSiteGatewayID, nil
	}
	return connector.selfGatewayID, nil
}

func (connector *siteRDPTestConnector) OpenSiteRDP(_ context.Context, _ context.Context, host *Host, gatewayID uint) (net.Conn, string, error) {
	connector.hostID = host.ID
	connector.gateway = gatewayID
	return connector.stream, "dev-site", connector.err
}

func siteDesktopUseCase(t *testing.T, connector *siteRDPTestConnector) (*DesktopSessionUseCase, *fakeDesktopGateway) {
	t.Helper()
	uc, _, gateway := gatewayUseCase(t)
	uc.hostRepo.(*capabilityHostRepo).host.AgentSiteGatewayID = 9
	uc.cfg.GatewayURL = "http://127.0.0.1:7171"
	uc.cfg.SiteRelayHost = "127.0.0.1"
	uc.SetSiteRDPConnector(connector)
	return uc, gateway
}

func TestSiteDesktopTransportSurvivesPrepareRequestAndClosesWithSession(t *testing.T) {
	stream, sitePeer := net.Pipe()
	defer sitePeer.Close()
	connector := &siteRDPTestConnector{stream: stream}
	uc, gateway := siteDesktopUseCase(t, connector)
	ctx, cancel := context.WithCancel(context.Background())
	response, err := uc.PrepareConnection(ctx, 11, 7, nil)
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = uc.Close(context.Background(), 11, 7, "test_cleanup") })
	host, _, err := net.SplitHostPort(response.Destination)
	if err != nil || host != "127.0.0.1" || response.SiteGatewayName != "dev-site" ||
		connector.hostID != 2 || connector.gateway != 9 {
		t.Fatalf("unexpected desktop relay destination %s for host %d and site %d", response.Destination, connector.hostID, connector.gateway)
	}
	desktopPeer, err := net.DialTimeout("tcp4", response.Destination, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer desktopPeer.Close()
	deadline := time.Now().Add(2 * time.Second)
	_ = desktopPeer.SetDeadline(deadline)
	_ = sitePeer.SetDeadline(deadline)
	for _, direction := range [][2]net.Conn{{desktopPeer, sitePeer}, {sitePeer, desktopPeer}} {
		if _, err := direction[0].Write([]byte("rdp")); err != nil {
			t.Fatal(err)
		}
		data := make([]byte, 3)
		if _, err := io.ReadFull(direction[1], data); err != nil || string(data) != "rdp" {
			t.Fatalf("forwarded %q: %v", data, err)
		}
	}
	if err := uc.Close(context.Background(), 11, 7, "test_complete"); err != nil {
		t.Fatal(err)
	}
	var buffer [1]byte
	if _, err := sitePeer.Read(buffer[:]); !errors.Is(err, io.EOF) || gateway.terminated.Load() != 1 {
		t.Fatalf("site connection did not close with the desktop session: %v", err)
	}
}

func TestBoundDesktopRequiresItsSiteGateway(t *testing.T) {
	uc, gateway := siteDesktopUseCase(t, &siteRDPTestConnector{err: ErrSiteGatewayOffline})
	if _, err := uc.PrepareConnection(context.Background(), 11, 7, nil); !errors.Is(err, ErrSiteGatewayOffline) {
		t.Fatalf("expected the site error, got %v", err)
	}
	if gateway.calls.Load() != 0 {
		t.Fatal("the desktop gateway was asked to prepare a direct connection")
	}
}

func TestRDPPreflightClosesTheSiteTransport(t *testing.T) {
	stream, peer := net.Pipe()
	defer peer.Close()
	uc, gateway := siteDesktopUseCase(t, &siteRDPTestConnector{stream: stream})
	name, err := uc.RunSiteRDPPreflight(context.Background(), 2)
	if err != nil || name != "dev-site" || gateway.calls.Load() != 0 {
		t.Fatalf("site preflight returned %q, %v", name, err)
	}
	_ = peer.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := peer.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("site preflight left the TCP session open: %v", err)
	}
}

func TestGatewaySelfDesktopAndPreflightUseItsSiteRelay(t *testing.T) {
	ctx := context.Background()
	preflight, preflightPeer := net.Pipe()
	defer preflightPeer.Close()
	connector := &siteRDPTestConnector{stream: preflight, selfGatewayID: 9}
	uc, gateway := siteDesktopUseCase(t, connector)
	host := uc.hostRepo.(*capabilityHostRepo).host
	host.AgentSiteGatewayID = 0

	name, err := uc.RunSiteRDPPreflight(ctx, host.ID)
	if err != nil || name != "dev-site" || connector.gateway != 9 || gateway.calls.Load() != 0 {
		t.Fatalf("unexpected self desktop preflight: site %q, gateway %d, error %v", name, connector.gateway, err)
	}

	connector.gateway = 0
	desktop, desktopPeer := net.Pipe()
	defer desktopPeer.Close()
	connector.stream = desktop
	response, err := uc.PrepareConnection(ctx, 11, 7, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = uc.Close(ctx, 11, 7, "test_cleanup") })
	address, _, err := net.SplitHostPort(response.Destination)
	if err != nil || address != "127.0.0.1" || response.SiteGatewayName != name ||
		connector.hostID != host.ID || connector.gateway != 9 {
		t.Fatalf("unexpected self desktop destination %s for host %d and site %d", response.Destination, connector.hostID, connector.gateway)
	}
}
