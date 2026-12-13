package agentgateway

import (
	"context"
	"io"
	"net"
	"time"

	"github.com/gorilla/websocket"
)

const (
	ActionTerminal       = "terminal"
	TerminalPath         = PublicPath + "/terminal"
	TerminalTicketHeader = "X-OpsHub-Terminal-Ticket"
	TerminalSessionLimit = 4

	ActionRDP       = "rdp"
	RDPPath         = PublicPath + "/rdp"
	RDPTicketHeader = "X-OpsHub-RDP-Ticket"

	ActionFiles       = "files"
	FilesPath         = PublicPath + "/files"
	FilesTicketHeader = "X-OpsHub-Files-Ticket"
	FileSessionLimit  = 3
)

type Heartbeat struct {
	RDP                 bool   `json:"rdp,omitempty"`
	WindowsFiles        bool   `json:"windowsFiles,omitempty"`
	SelfProcessSnapshot bool   `json:"selfProcessSnapshot,omitempty"`
	Version             string `json:"version,omitempty"`
}

type TerminalOpenResult struct {
	Ready bool   `json:"ready"`
	Error string `json:"error,omitempty"`
}

// BridgeTerminal carries a binary stream after the gateway's open response.
// Close the peer on either failure, including when the originating session ends.
func BridgeTerminal(ctx context.Context, stream net.Conn, ws *websocket.Conn) {
	BridgeTerminalWithDiagnostics(ctx, stream, ws, nil)
}

// BridgeTerminalWithDiagnostics observes the server-facing WebSocket only.
// The gateway peer continues to use the standard WebSocket binary stream.
func BridgeTerminalWithDiagnostics(ctx context.Context, stream net.Conn, ws *websocket.Conn, diagnostics *WebSocketLinkDiagnostics) {
	closePeers := func() {
		_ = stream.Close()
		_ = ws.Close()
	}
	stop := context.AfterFunc(ctx, closePeers)
	defer stop()
	ws.SetReadLimit(64 << 10)
	_ = ws.SetReadDeadline(time.Now().Add(60 * time.Second))
	ws.SetPongHandler(func(string) error {
		return ws.SetReadDeadline(time.Now().Add(60 * time.Second))
	})
	if diagnostics != nil {
		diagnostics.ObservePongs(ws)
	}

	done := make(chan struct{}, 2)
	go func() {
		defer func() { done <- struct{}{} }()
		buffer := make([]byte, 32<<10)
		for {
			frame, reader, err := ws.NextReader()
			if err != nil || frame != websocket.BinaryMessage {
				return
			}
			n, err := io.CopyBuffer(stream, reader, buffer)
			diagnostics.Received(n)
			if err != nil {
				return
			}
		}
	}()
	go func() {
		defer func() { done <- struct{}{} }()
		buffer := make([]byte, 32<<10)
		for {
			n, err := stream.Read(buffer)
			if n > 0 {
				_ = ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
				var started time.Time
				if diagnostics != nil {
					started = time.Now()
				}
				writeErr := ws.WriteMessage(websocket.BinaryMessage, buffer[:n])
				if diagnostics != nil {
					written := int64(n)
					if writeErr != nil {
						written = 0
					}
					diagnostics.Wrote(written, time.Since(started))
				}
				if writeErr != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()

	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	sendPing := func() error {
		deadline := time.Now().Add(5 * time.Second)
		if diagnostics != nil {
			return diagnostics.Ping(ws, deadline)
		}
		return ws.WriteControl(websocket.PingMessage, nil, deadline)
	}
	if diagnostics != nil {
		// Best effort on attach; ordinary keepalive behavior remains periodic.
		_ = sendPing()
	}
	remaining := 2
bridge:
	for {
		select {
		case <-ctx.Done():
			break bridge
		case <-done:
			remaining--
			break bridge
		case <-ping.C:
			if err := sendPing(); err != nil {
				break bridge
			}
		}
	}
	closePeers()
	for range remaining {
		<-done
	}
}
