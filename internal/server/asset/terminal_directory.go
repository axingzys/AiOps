package asset

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"golang.org/x/crypto/ssh"
)

// The login shell keeps the PID of its exec wrapper. A private startup marker
// binds /proc reads to this SSH channel without changing shell startup files.
type terminalDirectoryIdentity struct {
	mu       sync.Mutex
	prefix   []byte
	pending  []byte
	pid      int
	finished bool
}

func newTerminalDirectoryIdentity() *terminalDirectoryIdentity {
	return &terminalDirectoryIdentity{prefix: []byte("\x1eopshub-cwd:" + uuid.NewString() + "=")}
}

func (d *terminalDirectoryIdentity) command() string {
	script := fmt.Sprintf("printf '\\036%s%%s\\037' \"$$\"; exec \"${SHELL:-/bin/sh}\" -l", string(d.prefix[1:]))
	return terminalDirectoryShellCommand(script)
}

func terminalDirectoryShellCommand(script string) string {
	return "exec /bin/sh -c '" + strings.ReplaceAll(script, "'", "'\"'\"'") + "'"
}

func (d *terminalDirectoryIdentity) filter(data []byte) []byte {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.finished {
		return data
	}
	d.pending = append(d.pending, data...)
	start := bytes.Index(d.pending, d.prefix)
	if start < 0 {
		n := max(0, len(d.pending)-len(d.prefix)+1)
		out := append([]byte(nil), d.pending[:n]...)
		d.pending = append([]byte(nil), d.pending[n:]...)
		return out
	}
	end := bytes.IndexByte(d.pending[start+len(d.prefix):], '\x1f')
	if end < 0 && len(d.pending)-start < len(d.prefix)+32 {
		return nil
	}
	d.finished = true
	if end < 0 {
		return d.pending
	}
	end += start + len(d.prefix)
	pid, err := strconv.Atoi(string(d.pending[start+len(d.prefix) : end]))
	if err != nil || pid <= 0 {
		return d.pending
	}
	d.pid = pid
	out := append([]byte(nil), d.pending[:start]...)
	out = append(out, d.pending[end+1:]...)
	d.pending = nil
	return out
}

type terminalDirectoryEvent struct {
	Type           string `json:"type"`
	SubscriptionID string `json:"subscriptionId"`
	Status         string `json:"status"`
	Path           string `json:"path,omitempty"`
	Message        string `json:"message,omitempty"`
}

type terminalDirectory struct {
	mu         sync.Mutex
	id         string
	enabled    bool
	generation uint64
	wake       chan struct{}
	events     chan terminalWSMessage
	done       chan struct{}
	cancel     context.CancelFunc
	identity   *terminalDirectoryIdentity
	execute    func(context.Context, string) ([]byte, error)
}

func newTerminalDirectory(parent context.Context, client *ssh.Client, identity *terminalDirectoryIdentity) *terminalDirectory {
	ctx, cancel := context.WithCancel(parent)
	runner := &terminalMonitorSSHRunner{client: client, pending: make(chan struct{}, 1)}
	d := &terminalDirectory{wake: make(chan struct{}, 1), events: make(chan terminalWSMessage, 1), done: make(chan struct{}), cancel: cancel, identity: identity, execute: runner.execute}
	go d.run(ctx)
	return d
}

func (d *terminalDirectory) subscribe(enabled bool, id string) {
	if id == "" || len(id) > 128 {
		return
	}
	d.mu.Lock()
	if (!enabled && id != d.id) || (id == d.id && enabled == d.enabled) {
		d.mu.Unlock()
		return
	}
	d.id, d.enabled = id, enabled
	d.generation++
	d.mu.Unlock()
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

func (d *terminalDirectory) close() { d.cancel(); <-d.done }

func (d *terminalDirectory) sample(ctx context.Context) terminalDirectoryEvent {
	event := terminalDirectoryEvent{Type: "directory", Status: "unsupported", Message: "终端目录暂不可用，可手动浏览"}
	if d.identity == nil {
		return event
	}
	d.identity.mu.Lock()
	pid := d.identity.pid
	d.identity.mu.Unlock()
	if pid == 0 {
		event.Status = "waiting"
		return event
	}
	// The PID is obtained from this channel, never from a browser control frame.
	command := fmt.Sprintf(`p=%d
test -d /proc/$p || exit 1
fg=$(ps -o tpgid= -p "$p" 2>/dev/null)
set -- $fg
case "$1" in
  ''|*[!0-9]*) ;;
  *)
    if test "$1" -gt 0 && test -r "/proc/$1/comm"; then
      IFS= read -r program < "/proc/$1/comm"
      case "$program" in
        ssh|mosh*|tmux*|screen*) exit 3 ;;
        bash|zsh|sh|dash|fish|ksh|csh|tcsh) p=$1 ;;
      esac
    fi
    ;;
esac
printf '\036opshub-cwd='
readlink "/proc/$p/cwd" || exit 1
printf '\037'
`, pid)
	output, err := d.execute(ctx, terminalDirectoryShellCommand(command))
	if err != nil {
		event.Status = "error"
		return event
	}
	start := bytes.Index(output, []byte("\x1eopshub-cwd="))
	if start < 0 {
		return event
	}
	path := output[start+len("\x1eopshub-cwd="):]
	end := bytes.IndexByte(path, '\x1f')
	if end < 0 {
		return event
	}
	value := strings.TrimSuffix(string(path[:end]), "\n")
	if !strings.HasPrefix(value, "/") || len(value) > 4096 || strings.ContainsAny(value, "\x00\r\n") || !utf8.ValidString(value) {
		return event
	}
	event.Status, event.Path, event.Message = "ready", value, ""
	return event
}

func (d *terminalDirectory) run(ctx context.Context) {
	defer close(d.done)
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	var next time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-d.wake:
		case <-ticker.C:
		}
		d.mu.Lock()
		id, enabled, generation := d.id, d.enabled, d.generation
		d.mu.Unlock()
		if !enabled || time.Now().Before(next) {
			continue
		}
		next = time.Now().Add(1500 * time.Millisecond)
		work, cancel := context.WithTimeout(ctx, terminalMonitorTimeout)
		event := d.sample(work)
		cancel()
		d.mu.Lock()
		current := d.enabled && d.generation == generation
		d.mu.Unlock()
		if !current || ctx.Err() != nil {
			continue
		}
		event.SubscriptionID = id
		data, _ := json.Marshal(event)
		select {
		case <-d.events:
		default:
		}
		select {
		case d.events <- terminalWSMessage{messageType: websocket.TextMessage, data: data}:
		default:
		}
	}
}
