package asset

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
)

type siteRDPConnector interface {
	SiteRDPGatewayID(context.Context, *Host) (uint, error)
	OpenSiteRDP(context.Context, context.Context, *Host, uint) (net.Conn, string, error)
}

type desktopSiteRelay struct {
	listener    *net.TCPListener
	site        net.Conn
	gatewayName string
	peers       []netip.Addr
	ctx         context.Context
	cancel      context.CancelFunc
}

type siteDesktopDiagnosticsKey struct{}

// SiteDesktopDiagnostics connects the authenticated RDP WebSocket to its
// desktop session's measurements. Terminal and preflight contexts omit it.
func SiteDesktopDiagnostics(ctx context.Context) *agentgateway.WebSocketLinkDiagnostics {
	diagnostics, _ := ctx.Value(siteDesktopDiagnosticsKey{}).(*agentgateway.WebSocketLinkDiagnostics)
	return diagnostics
}

func (uc *DesktopSessionUseCase) SetSiteRDPConnector(connector siteRDPConnector) {
	uc.siteRDP = connector
}

func (uc *DesktopSessionUseCase) SetSitePreflightRepo(repo SiteGatewayPreflightRepo) {
	uc.sitePreflightRepo = repo
}

func (uc *DesktopSessionUseCase) resolveSitePreflightGatewayID(ctx context.Context, host *Host, hostID uint) uint {
	if uc.sitePreflightRepo == nil || uc.siteRDP == nil {
		return 0
	}
	if host == nil && uc.hostRepo != nil {
		if loaded, err := uc.hostRepo.GetByID(ctx, hostID); err == nil {
			host = loaded
		}
	}
	if host == nil {
		return 0
	}
	if host.AgentSiteGatewayID != 0 {
		return host.AgentSiteGatewayID
	}
	gatewayID, err := uc.siteRDP.SiteRDPGatewayID(ctx, host)
	if err != nil {
		return 0
	}
	return gatewayID
}

func (uc *DesktopSessionUseCase) RunSiteRDPPreflight(ctx context.Context, hostID uint) (string, error) {
	if !uc.cfg.Enabled || uc.gateway == nil || uc.gatewayErr != nil {
		err := errors.New("平台桌面网关未就绪")
		if gwID := uc.resolveSitePreflightGatewayID(ctx, nil, hostID); gwID != 0 {
			saveSitePreflightRecord(ctx, uc.sitePreflightRepo, gwID, hostID, SitePreflightKindDesktop, SitePreflightStatusFailed, err.Error())
		}
		return "", err
	}
	host, _, err := uc.desktopTarget(ctx, hostID)
	if err != nil {
		if gwID := uc.resolveSitePreflightGatewayID(ctx, host, hostID); gwID != 0 {
			saveSitePreflightRecord(ctx, uc.sitePreflightRepo, gwID, hostID, SitePreflightKindDesktop, SitePreflightStatusFailed, err.Error())
		}
		return "", err
	}
	relay, err := uc.openSiteDesktopRelay(ctx, host, nil)
	if err != nil {
		if gwID := uc.resolveSitePreflightGatewayID(ctx, host, hostID); gwID != 0 {
			saveSitePreflightRecord(ctx, uc.sitePreflightRepo, gwID, hostID, SitePreflightKindDesktop, SitePreflightStatusFailed, err.Error())
		}
		return "", err
	}
	if relay == nil {
		return "", errors.New("主机未关联站点网关")
	}
	relay.close()
	if gwID := uc.resolveSitePreflightGatewayID(ctx, host, hostID); gwID != 0 {
		saveSitePreflightRecord(ctx, uc.sitePreflightRepo, gwID, hostID, SitePreflightKindDesktop, SitePreflightStatusPassed, "经 "+relay.gatewayName+" 访问 RDP 端口成功，桌面配置和凭据检查通过。")
	}
	return relay.gatewayName, nil
}

func (uc *DesktopSessionUseCase) openSiteDesktopRelay(ctx context.Context, host *Host, diagnostics *agentgateway.WebSocketLinkDiagnostics) (*desktopSiteRelay, error) {
	if uc.siteRDP == nil {
		if host.AgentSiteGatewayID == 0 {
			return nil, nil
		}
		return nil, errors.New("平台尚未配置站点远程桌面中转")
	}
	gatewayID, err := uc.siteRDP.SiteRDPGatewayID(ctx, host)
	if err != nil || gatewayID == 0 {
		return nil, err
	}
	listenHost := strings.TrimSpace(uc.cfg.SiteRelayHost)
	if listenHost == "" {
		return nil, errors.New("平台尚未配置站点远程桌面中转")
	}
	gatewayURL, err := url.Parse(uc.cfg.GatewayURL)
	if err != nil || gatewayURL.Hostname() == "" {
		return nil, errors.New("平台桌面网关地址无效")
	}
	peers, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", gatewayURL.Hostname())
	if err != nil || len(peers) == 0 {
		return nil, errors.New("无法解析平台桌面网关地址")
	}
	// Bind only the backend address on the private container network. Keep the
	// listener unpublished and accept the configured desktop gateway alone.
	listenConfig := &net.ListenConfig{}
	listener, err := listenConfig.Listen(ctx, "tcp4", net.JoinHostPort(listenHost, "0"))
	if err != nil {
		return nil, errors.New("无法建立平台内部的站点 RDP 中转端口")
	}
	tcpListener := listener.(*net.TCPListener)
	if tcpListener.Addr().(*net.TCPAddr).IP.IsUnspecified() {
		_ = tcpListener.Close()
		return nil, errors.New("站点 RDP 中转需要指定平台内部监听地址")
	}
	relayCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	if diagnostics != nil {
		relayCtx = context.WithValue(relayCtx, siteDesktopDiagnosticsKey{}, diagnostics)
	}
	site, name, err := uc.siteRDP.OpenSiteRDP(ctx, relayCtx, host, gatewayID)
	if err != nil {
		cancel()
		_ = listener.Close()
		return nil, err
	}
	return &desktopSiteRelay{listener: tcpListener, site: site, gatewayName: name,
		peers: peers, ctx: relayCtx, cancel: cancel}, nil
}

func (relay *desktopSiteRelay) close() {
	relay.cancel()
	_ = relay.listener.Close()
	_ = relay.site.Close()
}

func (relay *desktopSiteRelay) serve(expires time.Time) {
	defer relay.close()
	_ = relay.listener.SetDeadline(expires)
	for {
		peer, err := relay.listener.AcceptTCP()
		if err != nil {
			return
		}
		address := peer.RemoteAddr().(*net.TCPAddr).AddrPort().Addr().Unmap()
		if !relay.accepts(address) {
			_ = peer.Close()
			continue
		}
		_ = relay.listener.Close()
		relay.bridge(peer)
		return
	}
}

func (relay *desktopSiteRelay) accepts(address netip.Addr) bool {
	for _, peer := range relay.peers {
		if peer.Unmap() == address {
			return true
		}
	}
	return false
}

func (relay *desktopSiteRelay) bridge(peer net.Conn) {
	defer peer.Close()
	stop := context.AfterFunc(relay.ctx, func() { _ = peer.Close() })
	defer stop()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = io.Copy(relay.site, peer)
		_ = relay.site.Close()
		_ = peer.Close()
	}()
	_, _ = io.Copy(peer, relay.site)
	_ = relay.site.Close()
	_ = peer.Close()
	<-done
}
