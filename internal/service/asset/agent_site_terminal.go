package asset

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
)

var siteTerminalUpgrader = websocket.Upgrader{HandshakeTimeout: 5 * time.Second}

func (s *AgentService) SiteTerminalAttach(c *gin.Context) {
	s.siteStreamAttach(c, agentgateway.ActionTerminal, agentgateway.TerminalTicketHeader, "SSH")
}

func (s *AgentService) SiteRDPAttach(c *gin.Context) {
	s.siteStreamAttach(c, agentgateway.ActionRDP, agentgateway.RDPTicketHeader, "RDP")
}

func (s *AgentService) SiteFilesAttach(c *gin.Context) {
	s.siteStreamAttach(c, agentgateway.ActionFiles, agentgateway.FilesTicketHeader, "文件传输")
}

func (s *AgentService) siteStreamAttach(c *gin.Context, action, ticketHeader, protocol string) {
	gateway, ok := s.siteGatewayIdentity(c)
	if !ok {
		return
	}
	if !websocket.IsWebSocketUpgrade(c.Request) {
		siteProtocolError(c, http.StatusBadRequest, "站点 "+protocol+" 需要 WebSocket 升级")
		return
	}

	upgraded := false
	err := s.useCase.AttachSiteStream(c.Request.Context(), gateway, c.GetHeader(ticketHeader), action,
		func(ctx context.Context, deadline time.Time) (net.Conn, error) {
			ws, err := siteTerminalUpgrader.Upgrade(c.Writer, c.Request, nil)
			if err != nil {
				return nil, errors.New("站点 " + protocol + " WebSocket 升级失败")
			}
			upgraded = true
			stop := context.AfterFunc(ctx, func() { _ = ws.Close() })
			defer stop()
			ws.SetReadLimit(4096)
			_ = ws.SetReadDeadline(deadline)
			var opened agentgateway.TerminalOpenResult
			if err := ws.ReadJSON(&opened); err != nil {
				_ = ws.Close()
				return nil, errors.New("未收到站点网关的 " + protocol + " 建连结果")
			}
			if opened.Error != "" {
				_ = ws.Close()
				return nil, errors.New(opened.Error)
			}
			if !opened.Ready {
				_ = ws.Close()
				return nil, errors.New("站点网关返回了无效的 " + protocol + " 建连结果")
			}

			stream, peer := net.Pipe()
			go agentgateway.BridgeTerminalWithDiagnostics(ctx, peer, ws, assetbiz.SiteDesktopDiagnostics(ctx))
			return stream, nil
		})
	if !upgraded && errors.Is(err, assetbiz.ErrSiteTerminalTicket) {
		siteProtocolError(c, http.StatusForbidden, err.Error())
	}
}
