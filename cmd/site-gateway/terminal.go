package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/gorilla/websocket"

	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
)

func (g *gateway) serveSiteStream(ctx context.Context, assignment *agentgateway.Assignment) {
	openCtx, cancel := context.WithDeadline(ctx, assignment.Deadline)
	defer cancel()
	path, ticketHeader, protocol := agentgateway.TerminalPath, agentgateway.TerminalTicketHeader, "SSH"
	rdp := assignment.Action == agentgateway.ActionRDP
	if rdp {
		path, ticketHeader, protocol = agentgateway.RDPPath, agentgateway.RDPTicketHeader, "RDP"
	}
	ws := g.dialSiteStream(openCtx, path, ticketHeader, assignment.Lease, protocol)
	if ws == nil {
		return
	}
	defer ws.Close()

	target := assignment.Target
	var opened agentgateway.TerminalOpenResult
	var stream net.Conn
	if assignment.SiteURL != g.identity.URL || !g.allowed(target.Address) || target.Port < 1 || target.Port > 65535 || (rdp && target.OS != "windows") {
		opened.Error = "目标地址或系统类型超出本站点 " + protocol + " 授权范围"
	} else {
		address := net.JoinHostPort(target.Address, strconv.Itoa(target.Port))
		var err error
		stream, err = (&net.Dialer{Timeout: 5 * time.Second}).DialContext(openCtx, "tcp", address)
		if err != nil {
			opened.Error = fmt.Sprintf("站点网关连接目标 %s 端口 %s 失败: %s", protocol, address, limitError(err.Error()))
		} else {
			opened.Ready = true
			defer stream.Close()
		}
	}
	_ = ws.SetWriteDeadline(assignment.Deadline)
	if err := ws.WriteJSON(opened); err != nil || !opened.Ready {
		return
	}
	agentgateway.BridgeTerminal(ctx, stream, ws)
}

func (g *gateway) dialSiteStream(ctx context.Context, path, ticketHeader, lease, protocol string) *websocket.Conn {
	endpoint := *g.upstream
	endpoint.Scheme = "wss"
	endpoint.Path = path
	tlsConfig := g.transport.TLSClientConfig.Clone()
	tlsConfig.NextProtos = []string{"http/1.1"}
	dialer := websocket.Dialer{
		TLSClientConfig:  tlsConfig,
		HandshakeTimeout: 5 * time.Second,
	}
	headers := http.Header{}
	headers.Set("Authorization", "Bearer "+g.identity.Token)
	headers.Set(ticketHeader, lease)
	ws, response, err := dialer.DialContext(ctx, endpoint.String(), headers)
	if err != nil {
		if response != nil {
			_ = response.Body.Close()
			log.Printf("站点 %s 连接平台失败（HTTP %d）", protocol, response.StatusCode)
		} else if ctx.Err() == nil {
			log.Printf("站点 %s 连接平台失败: %v", protocol, err)
		}
		return nil
	}
	return ws
}
