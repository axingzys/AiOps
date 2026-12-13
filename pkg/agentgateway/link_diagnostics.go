package agentgateway

import (
	"strconv"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// WebSocketLinkSnapshot measures one WebSocket direction pair from the local
// relay's perspective. MaxWriteMS measures relay writes, not TCP queue size.
type WebSocketLinkSnapshot struct {
	RTTMS         *float64 `json:"rttMs,omitempty"`
	SentBytes     int64    `json:"sentBytes"`
	ReceivedBytes int64    `json:"receivedBytes"`
	MaxWriteMS    float64  `json:"maxWriteMs"`
}

type WebSocketLinkDiagnostics struct {
	mu        sync.Mutex
	data      WebSocketLinkSnapshot
	updatedAt time.Time
	pingAt    time.Time
	ping      string
}

func (d *WebSocketLinkDiagnostics) Snapshot() (*WebSocketLinkSnapshot, time.Time) {
	if d == nil {
		return nil, time.Time{}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.updatedAt.IsZero() {
		return nil, time.Time{}
	}
	result := d.data
	return &result, d.updatedAt
}

func (d *WebSocketLinkDiagnostics) Received(n int64) {
	if d == nil || n <= 0 {
		return
	}
	d.mu.Lock()
	d.data.ReceivedBytes += n
	d.updatedAt = time.Now()
	d.mu.Unlock()
}

func (d *WebSocketLinkDiagnostics) Wrote(n int64, elapsed time.Duration) {
	if d == nil || (n <= 0 && elapsed <= 0) {
		return
	}
	d.mu.Lock()
	d.data.SentBytes += n
	d.data.MaxWriteMS = max(d.data.MaxWriteMS, durationMS(elapsed))
	d.updatedAt = time.Now()
	d.mu.Unlock()
}

// ObservePongs is installed before the WebSocket's read loop starts. Preserve
// the caller's existing keepalive/deadline handling, including unsolicited Pongs.
func (d *WebSocketLinkDiagnostics) ObservePongs(ws *websocket.Conn) {
	previous := ws.PongHandler()
	ws.SetPongHandler(func(payload string) error {
		d.pong(payload, time.Now())
		return previous(payload)
	})
}

func (d *WebSocketLinkDiagnostics) pong(payload string, now time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.ping == "" || payload != d.ping {
		return
	}
	rtt := durationMS(now.Sub(d.pingAt))
	d.data.RTTMS = &rtt
	d.updatedAt = now
	d.ping = ""
}

// Ping sends an RFC 6455 control frame so probes never enter the byte stream.
func (d *WebSocketLinkDiagnostics) Ping(ws *websocket.Conn, deadline time.Time) error {
	started := time.Now()
	payload := strconv.FormatInt(started.UnixNano(), 36)
	d.mu.Lock()
	d.ping, d.pingAt = payload, started
	d.mu.Unlock()
	return ws.WriteControl(websocket.PingMessage, []byte(payload), deadline)
}

func durationMS(elapsed time.Duration) float64 {
	return float64(elapsed.Microseconds()) / 1000
}
