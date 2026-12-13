package asset

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/crypto/ssh"
)

const (
	terminalMonitorInterval     = 3 * time.Second
	terminalMonitorTimeout      = 2500 * time.Millisecond
	terminalMonitorDiskInterval = 30 * time.Second
	terminalMonitorOutputLimit  = 256 * 1024
)

var (
	errTerminalMonitorUnsupported = errors.New("当前系统不支持实时监控，仅支持 Linux SSH 主机")
	errTerminalMonitorOutputLimit = errors.New("监控采集输出超出限制")
	errTerminalMonitorBusy        = errors.New("上一次监控采集尚未结束")
)

type terminalMonitorEvent struct {
	Type           string                   `json:"type"`
	SubscriptionID string                   `json:"subscriptionId"`
	Status         string                   `json:"status"`
	Message        string                   `json:"message,omitempty"`
	Snapshot       *terminalMonitorSnapshot `json:"snapshot,omitempty"`
}

type terminalMonitorSnapshot struct {
	SampledAt      time.Time                `json:"sampledAt"`
	System         *terminalMonitorSystem   `json:"system,omitempty"`
	CPU            *terminalMonitorCPU      `json:"cpu,omitempty"`
	Memory         *terminalMonitorMemory   `json:"memory,omitempty"`
	Network        []terminalMonitorNetwork `json:"network"`
	Disks          []terminalMonitorDisk    `json:"disks"`
	DisksSampledAt *time.Time               `json:"disksSampledAt,omitempty"`
	Errors         map[string]string        `json:"errors,omitempty"`
}

type terminalMonitorSystem struct {
	Hostname      string  `json:"hostname"`
	OS            string  `json:"os"`
	Architecture  string  `json:"architecture"`
	Kernel        string  `json:"kernel"`
	UptimeSeconds float64 `json:"uptimeSeconds"`
}

type terminalMonitorCPU struct {
	UsagePercent *float64 `json:"usagePercent"`
	Cores        int      `json:"cores"`
	Load1        float64  `json:"load1"`
	Load5        float64  `json:"load5"`
	Load15       float64  `json:"load15"`
}

type terminalMonitorMemory struct {
	TotalBytes     uint64 `json:"totalBytes"`
	AvailableBytes uint64 `json:"availableBytes"`
	UsedBytes      uint64 `json:"usedBytes"`
	CachedBytes    uint64 `json:"cachedBytes"`
	SwapTotalBytes uint64 `json:"swapTotalBytes"`
	SwapUsedBytes  uint64 `json:"swapUsedBytes"`
}

type terminalMonitorNetwork struct {
	Name                   string   `json:"name"`
	ReceiveBytesPerSecond  *float64 `json:"receiveBytesPerSecond"`
	TransmitBytesPerSecond *float64 `json:"transmitBytesPerSecond"`
}

type terminalMonitorDisk struct {
	Mount          string  `json:"mount"`
	Filesystem     string  `json:"filesystem"`
	TotalBytes     uint64  `json:"totalBytes"`
	UsedBytes      uint64  `json:"usedBytes"`
	AvailableBytes uint64  `json:"availableBytes"`
	UsagePercent   float64 `json:"usagePercent"`
}

type terminalMonitorSubscription struct {
	id         string
	enabled    bool
	generation uint64
}

// One controller belongs to one authenticated terminal connection. No host ID,
// credentials or shell command can be supplied by a subscription message.
type terminalMonitor struct {
	mu           sync.Mutex
	subscription terminalMonitorSubscription
	sampleCancel context.CancelFunc
	wake         chan struct{}
	events       chan terminalWSMessage
	done         chan struct{}
	cancel       context.CancelFunc
	interval     time.Duration
	collector    *terminalMonitorCollector
}

func newTerminalMonitor(ctx context.Context, client *ssh.Client) *terminalMonitor {
	runner := &terminalMonitorSSHRunner{client: client, pending: make(chan struct{}, 1)}
	return startTerminalMonitor(ctx, &terminalMonitorCollector{execute: runner.execute}, terminalMonitorInterval)
}

func startTerminalMonitor(parent context.Context, collector *terminalMonitorCollector, interval time.Duration) *terminalMonitor {
	ctx, cancel := context.WithCancel(parent)
	m := &terminalMonitor{
		wake: make(chan struct{}, 1), events: make(chan terminalWSMessage, 1),
		done: make(chan struct{}), cancel: cancel, interval: interval, collector: collector,
	}
	go m.run(ctx)
	return m
}

func (m *terminalMonitor) subscribe(enabled bool, id string) {
	if len(id) == 0 || len(id) > 128 {
		return
	}
	m.mu.Lock()
	if (!enabled && id != m.subscription.id) || (id == m.subscription.id && enabled == m.subscription.enabled) {
		m.mu.Unlock()
		return
	}
	m.subscription = terminalMonitorSubscription{id: id, enabled: enabled, generation: m.subscription.generation + 1}
	cancel := m.sampleCancel
	m.sampleCancel = nil
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *terminalMonitor) close() {
	m.cancel()
	<-m.done
}

func (m *terminalMonitor) run(ctx context.Context) {
	defer close(m.done)
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	var next time.Time
	var generation uint64
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.wake:
		case <-timer.C:
		}
		m.mu.Lock()
		sub := m.subscription
		m.mu.Unlock()
		if !sub.enabled {
			timer.Stop()
			continue
		}
		if delay := time.Until(next); delay > 0 {
			timer.Reset(delay)
			continue
		}
		// The deadline survives subscription changes, preventing toggle floods.
		next = time.Now().Add(m.interval)
		if sub.generation != generation {
			m.collector.previous = nil
			generation = sub.generation
		}
		sampleCtx, cancel := context.WithTimeout(ctx, terminalMonitorTimeout)
		m.mu.Lock()
		if m.subscription.generation != sub.generation {
			m.mu.Unlock()
			cancel()
			continue
		}
		m.sampleCancel = cancel
		m.mu.Unlock()
		snapshot, err := m.collector.collect(sampleCtx)
		cancel()
		m.mu.Lock()
		current := m.subscription.generation == sub.generation && m.subscription.enabled
		m.sampleCancel = nil
		m.mu.Unlock()
		if ctx.Err() != nil {
			return
		}
		if !current {
			continue
		}
		event := terminalMonitorEvent{Type: "monitor", SubscriptionID: sub.id, Status: "ready", Snapshot: snapshot}
		if errors.Is(err, errTerminalMonitorUnsupported) {
			event.Status, event.Message = "unsupported", err.Error()
		} else if err != nil {
			event.Status, event.Message = "error", "监控采集暂不可用，将自动重试"
			if errors.Is(err, context.DeadlineExceeded) {
				event.Message = "监控采集超时，将自动重试"
			}
		}
		data, marshalErr := json.Marshal(event)
		if marshalErr == nil {
			// Telemetry must never block shell output or the websocket reader.
			select {
			case <-m.events:
			default:
			}
			select {
			case m.events <- terminalWSMessage{messageType: websocket.TextMessage, data: data}:
			default:
			}
		}
		if !errors.Is(err, errTerminalMonitorUnsupported) {
			timer.Reset(max(time.Until(next), 0))
		}
	}
}

// SSH channel creation does not support context cancellation. Keep at most one
// outstanding attempt for this terminal, including after a timeout, and close
// its channel when it eventually arrives. Closing the owning SSH connection
// releases even a server that never answers channel-open/exec requests.
type terminalMonitorSSHRunner struct {
	client  *ssh.Client
	pending chan struct{}
}

func (r *terminalMonitorSSHRunner) execute(ctx context.Context, command string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case r.pending <- struct{}{}:
	default:
		return nil, errTerminalMonitorBusy
	}
	type result struct {
		data []byte
		err  error
	}
	done := make(chan result, 1)
	go func() {
		defer func() { <-r.pending }()
		session, err := r.client.NewSession()
		if err != nil {
			done <- result{err: err}
			return
		}
		var closeOnce sync.Once
		closeSession := func() { closeOnce.Do(func() { _ = session.Close() }) }
		defer closeSession()
		if err := ctx.Err(); err != nil {
			done <- result{err: err}
			return
		}
		stop := context.AfterFunc(ctx, closeSession)
		defer stop()
		output := &terminalMonitorBoundedBuffer{limit: terminalMonitorOutputLimit}
		session.Stdout = output
		session.Stderr = &terminalMonitorBoundedBuffer{limit: 8192}
		err = session.Run(command)
		done <- result{data: output.Bytes(), err: err}
	}()
	select {
	case result := <-done:
		return result.data, result.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type terminalMonitorBoundedBuffer struct {
	buffer bytes.Buffer
	limit  int
}

func (b *terminalMonitorBoundedBuffer) Write(data []byte) (int, error) {
	remaining := b.limit - b.buffer.Len()
	if len(data) > remaining {
		n, _ := b.buffer.Write(data[:max(remaining, 0)])
		return n, errTerminalMonitorOutputLimit
	}
	return b.buffer.Write(data)
}

func (b *terminalMonitorBoundedBuffer) Bytes() []byte { return b.buffer.Bytes() }
func (b *terminalMonitorBoundedBuffer) Len() int      { return b.buffer.Len() }

var _ io.Writer = (*terminalMonitorBoundedBuffer)(nil)
