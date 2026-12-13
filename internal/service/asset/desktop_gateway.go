package asset

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/internal/biz/rbac"
	rbacService "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
	"github.com/ydcloud-dy/opshub/pkg/desktop/gateway"
	"github.com/ydcloud-dy/opshub/pkg/response"
)

func (s *DesktopService) authorizeDesktop(c *gin.Context, permission bool) (*assetbiz.DesktopSessionInfo, bool) {
	userID := rbacService.GetUserID(c)
	if userID == 0 {
		desktopFileErrorResponse(c, http.StatusUnauthorized, "请先登录")
		return nil, false
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		desktopFileErrorResponse(c, http.StatusBadRequest, "无效的会话ID")
		return nil, false
	}
	session, err := s.useCase.GetByID(c.Request.Context(), uint(id), userID)
	if err != nil {
		desktopFileErrorResponse(c, http.StatusForbidden, "无权访问该桌面会话")
		return nil, false
	}
	if permission {
		allowed := false
		if s.filePermissions != nil {
			allowed, err = s.filePermissions.CheckHostOperationPermission(c.Request.Context(), userID, session.HostID, rbac.PermissionDesktop)
		}
		if err != nil || !allowed {
			_ = s.useCase.Close(c.Request.Context(), session.ID, userID, "permission_revoked")
			desktopFileErrorResponse(c, http.StatusForbidden, "没有该主机的桌面访问权限")
			return nil, false
		}
	}
	return session, true
}

func desktopGatewayError(c *gin.Context, err error) {
	status := http.StatusBadRequest
	if errors.Is(err, assetbiz.ErrDesktopAccess) {
		status = http.StatusForbidden
	}
	if errors.Is(err, assetbiz.ErrDesktopState) {
		status = http.StatusConflict
	}
	if errors.Is(err, assetbiz.ErrDesktopTicket) {
		status = http.StatusUnauthorized
	}
	desktopFileErrorResponse(c, status, err.Error())
}

func (s *DesktopService) ConnectDesktopSession(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	session, ok := s.authorizeDesktop(c, true)
	if !ok {
		return
	}
	var req assetbiz.DesktopConnectRequest
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		desktopFileErrorResponse(c, http.StatusBadRequest, "桌面连接参数无效，请选择省带宽或高清模式")
		return
	}
	claims := rbacService.GetSessionClaims(c)
	if claims == nil || s.validateSession == nil {
		desktopFileErrorResponse(c, http.StatusUnauthorized, "桌面会话身份不可用")
		return
	}
	identity := *claims
	req.Authorize = func(ctx context.Context) error {
		if err := s.validateSession(ctx, &identity); err != nil {
			return err
		}
		allowed, err := s.filePermissions.CheckHostOperationPermission(ctx, identity.UserID, session.HostID, rbac.PermissionDesktop)
		if err != nil || !allowed {
			return assetbiz.ErrDesktopAccess
		}
		return nil
	}
	prepared, err := s.useCase.PrepareConnection(c.Request.Context(), session.ID, session.UserID, &req)
	if err != nil {
		desktopGatewayError(c, err)
		return
	}
	uploadPolicy, downloadPolicy := s.desktopFilePolicy()
	fileUploadEnabled := uploadPolicy && (prepared.FileUploadEnabled == nil || *prepared.FileUploadEnabled)
	fileDownloadEnabled := downloadPolicy && (prepared.FileDownloadEnabled == nil || *prepared.FileDownloadEnabled)
	if fileUploadEnabled || fileDownloadEnabled {
		fileAllowed := false
		if s.filePermissions != nil {
			if allowed, err := s.filePermissions.CheckHostOperationPermission(c.Request.Context(), session.UserID, session.HostID, rbac.PermissionFile); err == nil && allowed {
				fileAllowed = true
			}
		}
		if !fileAllowed {
			fileUploadEnabled = false
			fileDownloadEnabled = false
		}
	}
	prepared.FileUploadEnabled = &fileUploadEnabled
	prepared.FileDownloadEnabled = &fileDownloadEnabled
	response.Success(c, prepared)
}

func (s *DesktopService) SiteRDPPreflight(c *gin.Context) {
	hostID, ok := siteGatewayID(c)
	if !ok {
		return
	}
	name, err := s.useCase.RunSiteRDPPreflight(c.Request.Context(), hostID)
	if err != nil {
		desktopGatewayError(c, err)
		return
	}
	response.Success(c, gin.H{"siteGatewayName": name})
}

func (s *DesktopService) ConnectedDesktopSession(c *gin.Context) {
	session, ok := s.authorizeDesktop(c, true)
	if !ok {
		return
	}
	if err := s.useCase.Connected(c.Request.Context(), session.ID, session.UserID); err != nil {
		desktopGatewayError(c, err)
		return
	}
	response.Success(c, nil)
}

func (s *DesktopService) GetDesktopDiagnostics(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	session, ok := s.authorizeDesktop(c, true)
	if !ok {
		return
	}
	diagnostics, err := s.useCase.Diagnostics(c.Request.Context(), session.ID, session.UserID)
	if err != nil {
		desktopGatewayError(c, err)
		return
	}
	response.Success(c, diagnostics)
}

func (s *DesktopService) RecordDesktopDiagnostics(c *gin.Context) {
	session, ok := s.authorizeDesktop(c, true)
	if !ok {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	var sample assetbiz.DesktopDiagnosticsSample
	if err := c.ShouldBindJSON(&sample); err != nil {
		desktopFileErrorResponse(c, http.StatusBadRequest, "桌面诊断数据无效")
		return
	}
	if err := s.useCase.RecordDiagnostics(c.Request.Context(), session.ID, session.UserID, sample); err != nil {
		desktopGatewayError(c, err)
		return
	}
	response.Success(c, nil)
}

func desktopSameOrigin(r *http.Request) bool {
	origin, err := url.Parse(r.Header.Get("Origin"))
	return err == nil && (origin.Scheme == "http" || origin.Scheme == "https") && strings.EqualFold(origin.Host, r.Host) && origin.User == nil && origin.Path == "" && origin.RawQuery == "" && origin.Fragment == "" && origin.Opaque == ""
}

// The only public desktop route uses a one-use opaque platform ticket. The
// actual Windows password is injected by the private Gateway, never relayed to
// the browser in launch URLs, websocket query strings, or localStorage.
func (s *DesktopService) TunnelDesktopSession(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if !desktopSameOrigin(c.Request) {
		desktopFileErrorResponse(c, http.StatusForbidden, "桌面连接来源无效")
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		desktopFileErrorResponse(c, http.StatusBadRequest, "无效的会话ID")
		return
	}
	tunnel, err := s.useCase.ClaimTunnel(c.Request.Context(), uint(id), c.Query("ticket"))
	if err != nil {
		desktopGatewayError(c, err)
		return
	}
	var revoked atomic.Bool
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		reason := "connection_closed"
		if revoked.Load() {
			reason = "permission_revoked"
		}
		_ = s.useCase.Close(ctx, uint(id), tunnel.UserID, reason)
	}()
	if tunnel.Authorize == nil || tunnel.Authorize(c.Request.Context()) != nil {
		revoked.Store(true)
		desktopFileErrorResponse(c, http.StatusForbidden, "桌面会话已失效或权限已撤销")
		return
	}
	tunnelCtx, stopTunnel := context.WithCancel(tunnel.Context)
	defer stopTunnel()
	go rbacService.WatchSession(tunnelCtx, tunnel.Authorize, func() {
		revoked.Store(true)
		stopTunnel()
	})
	dialer := websocket.Dialer{HandshakeTimeout: 10 * time.Second, TLSClientConfig: tunnel.TLSConfig, Subprotocols: websocket.Subprotocols(c.Request)}
	upstream, resp, err := dialer.DialContext(tunnelCtx, tunnel.URL, nil)
	if resp != nil && resp.Body != nil {
		defer resp.Body.Close()
	}
	if err != nil {
		desktopFileErrorResponse(c, http.StatusBadGateway, "连接 RDP 网关失败")
		return
	}
	defer upstream.Close()
	upgrader := websocket.Upgrader{CheckOrigin: desktopSameOrigin}
	if upstream.Subprotocol() != "" {
		upgrader.Subprotocols = []string{upstream.Subprotocol()}
	}
	browser, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return
	}
	defer browser.Close()
	stopCancellation := context.AfterFunc(tunnelCtx, func() { _ = browser.Close(); _ = upstream.Close() })
	defer stopCancellation()

	// Bind the RDCleanPath authorization to the same session as the platform
	// ticket. Otherwise a browser could swap another session's valid JWT here.
	browser.SetReadLimit(gateway.MaxCleanPathRequestBytes)
	_ = browser.SetReadDeadline(time.Now().Add(15 * time.Second))
	message, first, err := browser.ReadMessage()
	if err != nil || tunnelCtx.Err() != nil || message != websocket.BinaryMessage || gateway.ValidateCleanPathRequest(first, tunnel.Token, tunnel.Destination) != nil {
		return
	}
	diagnostics := tunnel.BrowserDiagnostics
	diagnostics.Received(int64(len(first)))
	_ = browser.SetReadDeadline(time.Time{})
	_ = upstream.SetWriteDeadline(time.Now().Add(15 * time.Second))
	if err := upstream.WriteMessage(websocket.BinaryMessage, first); err != nil {
		return
	}
	upstream.SetReadLimit(64 << 20)
	browser.SetReadLimit(16 << 20)
	diagnostics.ObservePongs(browser)
	probeCtx, cancelProbes := context.WithCancel(tunnelCtx)
	defer cancelProbes()
	go probeDesktopBrowser(probeCtx, browser, diagnostics)

	finished := make(chan struct{}, 2)
	relay := func(dst, src *websocket.Conn, toBrowser bool) {
		defer func() { finished <- struct{}{} }()
		for {
			message, reader, err := src.NextReader()
			if err != nil {
				return
			}
			if message != websocket.BinaryMessage && message != websocket.TextMessage {
				continue
			}
			_ = dst.SetWriteDeadline(time.Now().Add(30 * time.Second))
			started := time.Now()
			writer, err := dst.NextWriter(message)
			openTime := time.Since(started)
			if err != nil {
				if toBrowser {
					diagnostics.Wrote(0, openTime)
				}
				return
			}
			output := io.Writer(writer)
			measured := desktopMeasuredWriter{Writer: writer, longest: openTime}
			if toBrowser {
				output = &measured
			}
			n, err := io.Copy(output, reader)
			started = time.Now()
			closeErr := writer.Close()
			if toBrowser {
				diagnostics.Wrote(n, max(measured.longest, time.Since(started)))
			} else {
				diagnostics.Received(n)
			}
			if err != nil || closeErr != nil {
				return
			}
		}
	}
	go relay(upstream, browser, false)
	go relay(browser, upstream, true)
	waiting := 2
	select {
	case <-finished:
		waiting--
	case <-tunnelCtx.Done():
	case <-c.Request.Context().Done():
	}
	_ = browser.Close()
	_ = upstream.Close()
	for range waiting {
		<-finished
	}
}

type desktopMeasuredWriter struct {
	io.Writer
	longest time.Duration
}

func (w *desktopMeasuredWriter) Write(p []byte) (int, error) {
	started := time.Now()
	n, err := w.Writer.Write(p)
	w.longest = max(w.longest, time.Since(started))
	return n, err
}

func probeDesktopBrowser(ctx context.Context, browser *websocket.Conn, diagnostics *agentgateway.WebSocketLinkDiagnostics) {
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	for ctx.Err() == nil {
		// A failed diagnostic Ping leaves desktop lifecycle decisions to the
		// relay. Use its normal write deadline when sharing the connection.
		_ = diagnostics.Ping(browser, time.Now().Add(30*time.Second))
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
