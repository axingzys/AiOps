package asset

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
)

const (
	siteTerminalOpenTimeout = 18 * time.Second
	siteTerminalLifetime    = 4 * time.Hour
)

var ErrSiteTerminalTicket = errors.New("站点终端会话凭据无效或已过期")

type siteTerminalSessions struct {
	mu       sync.Mutex
	sessions map[string]*siteTerminalSession
}

type siteTerminalSession struct {
	ctx         context.Context
	cancel      context.CancelFunc
	gatewayID   uint
	runtimeHash string
	hostID      uint
	assignment  agentgateway.Assignment
	offered     bool
	attached    bool
	ready       chan siteTerminalResult
}

type siteTerminalResult struct {
	conn net.Conn
	err  error
}

type siteTerminalConn struct {
	net.Conn
	cancel context.CancelFunc
}

func (conn *siteTerminalConn) Close() error {
	conn.cancel()
	return conn.Conn.Close()
}

func (uc *AgentUseCase) OpenSiteTerminal(ctx context.Context, hostID, gatewayID uint) (net.Conn, string, error) {
	host, err := uc.hostRepo.GetByID(ctx, hostID)
	if err != nil || host == nil || gatewayID == 0 || host.AgentSiteGatewayID != gatewayID || !host.AllowsSSHAccess() {
		return nil, "", errors.New("主机的站点终端配置已变更")
	}
	address, err := gatewayTargetIP(host.IP)
	if err != nil || host.Port < 1 || host.Port > 65535 {
		return nil, "", errors.New("主机的 SSH 地址或端口无效")
	}
	gateway, err := uc.onlineSiteGateway(ctx, gatewayID)
	if err != nil {
		return nil, "", err
	}
	target := agentgateway.Target{Address: address, Port: host.Port, OS: host.OSType}
	return uc.openSiteStream(ctx, ctx, gateway, host.ID, agentgateway.ActionTerminal, target)
}

func (uc *AgentUseCase) openSiteStream(ctx, lifetime context.Context, gateway *AgentSiteGateway, hostID uint, action string, target agentgateway.Target) (net.Conn, string, error) {
	// The long-lived session and its short-lived rendezvous share cancellation.
	sessionCtx, cancel := context.WithTimeout(lifetime, siteTerminalLifetime)
	request := &siteTerminalSession{
		ctx: sessionCtx, cancel: cancel, gatewayID: gateway.ID,
		runtimeHash: *gateway.RuntimeHash, hostID: hostID,
		assignment: agentgateway.Assignment{
			Action: action, Lease: newSiteToken(),
			Deadline: time.Now().Add(siteTerminalOpenTimeout), SiteURL: gateway.URL,
			Target: target,
		},
		ready: make(chan siteTerminalResult, 1),
	}
	if err := uc.siteTerminals.add(request); err != nil {
		cancel()
		return nil, "", err
	}
	openCtx, stopOpen := context.WithDeadline(ctx, request.assignment.Deadline)
	defer stopOpen()
	select {
	case result := <-request.ready:
		if result.err != nil {
			cancel()
			return nil, "", result.err
		}
		return &siteTerminalConn{Conn: result.conn, cancel: cancel}, gateway.Name, nil
	case <-sessionCtx.Done():
		cancel()
		return nil, "", errors.New("站点会话已关闭")
	case <-openCtx.Done():
		cancel()
		if !errors.Is(openCtx.Err(), context.DeadlineExceeded) {
			return nil, "", errors.New("站点会话已关闭")
		}
		if action == agentgateway.ActionRDP {
			return nil, "", fmt.Errorf("站点网关 %s 未在期限内建立 RDP 连接，请检查网关的 WebSocket 通道", gateway.Name)
		}
		if action == agentgateway.ActionFiles {
			return nil, "", fmt.Errorf("站点网关 %s 未在期限内建立文件连接，请检查网关的 WebSocket 通道", gateway.Name)
		}
		return nil, "", fmt.Errorf("站点网关 %s 未在期限内建立终端连接，请检查网关版本及 WebSocket 通道", gateway.Name)
	}
}

func (sessions *siteTerminalSessions) add(request *siteTerminalSession) error {
	sessions.mu.Lock()
	defer sessions.mu.Unlock()
	count := 0
	files := request.assignment.Action == agentgateway.ActionFiles
	for _, active := range sessions.sessions {
		if active.gatewayID == request.gatewayID && (active.assignment.Action == agentgateway.ActionFiles) == files && active.ctx.Err() == nil {
			count++
		}
	}
	if files && count >= agentgateway.FileSessionLimit {
		return errors.New("站点网关文件连接已达到并发上限")
	}
	if !files && count >= agentgateway.TerminalSessionLimit {
		return errors.New("站点网关交互会话已达到并发上限")
	}
	if sessions.sessions == nil {
		sessions.sessions = make(map[string]*siteTerminalSession)
	}
	ticket := request.assignment.Lease
	sessions.sessions[ticket] = request
	context.AfterFunc(request.ctx, func() {
		sessions.mu.Lock()
		delete(sessions.sessions, ticket)
		sessions.mu.Unlock()
	})
	return nil
}

func (request *siteTerminalSession) matches(gateway *AgentSiteGateway) bool {
	return request.gatewayID == gateway.ID && gateway.Enabled && gateway.RuntimeHash != nil &&
		request.runtimeHash == *gateway.RuntimeHash && request.ctx.Err() == nil &&
		time.Now().Before(request.assignment.Deadline)
}

func (uc *AgentUseCase) ClaimSiteTerminal(gateway *AgentSiteGateway) *agentgateway.Assignment {
	return uc.siteTerminals.claim(gateway, agentgateway.ActionTerminal)
}

func (uc *AgentUseCase) ClaimSiteRDP(gateway *AgentSiteGateway) *agentgateway.Assignment {
	return uc.siteTerminals.claim(gateway, agentgateway.ActionRDP)
}

func (sessions *siteTerminalSessions) claim(gateway *AgentSiteGateway, action string) *agentgateway.Assignment {
	sessions.mu.Lock()
	defer sessions.mu.Unlock()
	var next *siteTerminalSession
	for _, request := range sessions.sessions {
		if request.offered || request.assignment.Action != action || !request.matches(gateway) {
			continue
		}
		if next == nil || request.assignment.Deadline.Before(next.assignment.Deadline) {
			next = request
		}
	}
	if next == nil {
		return nil
	}
	next.offered = true
	assignment := next.assignment
	return &assignment
}

func (sessions *siteTerminalSessions) take(gateway *AgentSiteGateway, ticket, action string) *siteTerminalSession {
	sessions.mu.Lock()
	defer sessions.mu.Unlock()
	request := sessions.sessions[ticket]
	if request == nil || request.assignment.Action != action || !request.offered || request.attached || !request.matches(gateway) {
		return nil
	}
	request.attached = true
	return request
}

// AttachSiteStream consumes the offered ticket and confirms the asset is
// still bound to the authenticated gateway before upgrading the connection.
func (uc *AgentUseCase) AttachSiteStream(ctx context.Context, gateway *AgentSiteGateway, ticket, action string,
	open func(context.Context, time.Time) (net.Conn, error)) error {
	request := uc.siteTerminals.take(gateway, ticket, action)
	if request == nil {
		return ErrSiteTerminalTicket
	}
	if !uc.siteStreamTargetCurrent(ctx, request) {
		request.ready <- siteTerminalResult{err: errors.New("主机的站点访问配置已变更")}
		return ErrSiteTerminalTicket
	}
	conn, err := open(request.ctx, request.assignment.Deadline)
	request.ready <- siteTerminalResult{conn: conn, err: err}
	return err
}

func (uc *AgentUseCase) siteStreamTargetCurrent(ctx context.Context, request *siteTerminalSession) bool {
	host, err := uc.hostRepo.GetByID(ctx, request.hostID)
	if err != nil || host == nil {
		return false
	}
	if request.assignment.Action == agentgateway.ActionRDP {
		gatewayID, err := uc.SiteRDPGatewayID(ctx, host)
		if err != nil || gatewayID != request.gatewayID {
			return false
		}
		target, err := siteRDPTarget(host)
		return err == nil && target.Address == request.assignment.Target.Address && target.Port == request.assignment.Target.Port
	}
	if request.assignment.Action == agentgateway.ActionFiles {
		gateway, err := uc.onlineSiteGateway(ctx, request.gatewayID)
		if err != nil || *gateway.RuntimeHash != request.runtimeHash || !hasSiteStreamCapability(&uc.siteFileCapabilities, gateway, time.Now()) {
			return false
		}
		target, err := uc.siteFileTarget(ctx, host, gateway)
		return err == nil && target == request.assignment.Target
	}
	address, err := gatewayTargetIP(host.IP)
	return host.AgentSiteGatewayID == request.gatewayID && host.AllowsSSHAccess() &&
		err == nil && address == request.assignment.Target.Address && host.Port == request.assignment.Target.Port
}

func (sessions *siteTerminalSessions) closeGateway(id uint) {
	sessions.mu.Lock()
	defer sessions.mu.Unlock()
	for _, request := range sessions.sessions {
		if request.gatewayID == id {
			request.cancel()
		}
	}
}

func (sessions *siteTerminalSessions) closeHost(id uint) {
	sessions.mu.Lock()
	defer sessions.mu.Unlock()
	for _, request := range sessions.sessions {
		if request.hostID == id {
			request.cancel()
		}
	}
}
