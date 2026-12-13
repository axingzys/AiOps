package middleware

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/pkg/agentdb"
	"github.com/ydcloud-dy/opshub/pkg/logpolicy"
)

type machineAuditState struct {
	signature   string
	lastWritten time.Time
	lastSeen    time.Time
	suppressed  uint64
}

// Bounded per-identity aggregation, never a blanket suppression of API errors.
// The first error, a changed error, each ten-minute summary and recovery survive.
type machineAuditLimiter struct {
	mu     sync.Mutex
	states map[string]machineAuditState
}

func newMachineAuditLimiter() *machineAuditLimiter {
	return &machineAuditLimiter{states: make(map[string]machineAuditState)}
}

func (l *machineAuditLimiter) observe(key, signature string, failed bool, now time.Time) (emit bool, suppressed uint64, recovered bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	state, found := l.states[key]
	if !failed {
		if found {
			delete(l.states, key)
			return true, state.suppressed, true
		}
		return false, 0, false
	}
	if found && state.signature == signature && now.Sub(state.lastWritten) < 10*time.Minute {
		state.suppressed++
		state.lastSeen = now
		l.states[key] = state
		return false, 0, false
	}
	if !found && len(l.states) >= 2048 {
		oldestKey := ""
		var oldest time.Time
		for k, v := range l.states {
			if oldestKey == "" || v.lastSeen.Before(oldest) {
				oldestKey, oldest = k, v.lastSeen
			}
		}
		delete(l.states, oldestKey)
	}
	l.states[key] = machineAuditState{signature: signature, lastWritten: now, lastSeen: now}
	return true, state.suppressed, false
}

func routineMachineAuditProtocol(method, path string) bool {
	if databaseMonitorAuditProtocol(method, path) ||
		(method == http.MethodPost && (path == "/api/v1/public/agents/report" || path == "/api/v1/public/agents/heartbeat")) {
		return true
	}
	return method == http.MethodPost && logpolicy.RoutineTransport(method, path, http.StatusNoContent)
}

func databaseMonitorAuditProtocol(method, path string) bool {
	return (method == http.MethodGet && path == agentdb.ConfigPath) ||
		(method == http.MethodPost && (path == agentdb.SamplePath || path == agentdb.CapacityPath))
}

func machineAuditIdentity(c *gin.Context) string {
	// Hash identity material; neither tokens nor uploaded request bodies enter
	// the map or audit. Distinct tokens on a shared NAT retain separate errors.
	auth := c.GetHeader("Authorization") + "\x00" + c.GetHeader("X-Agent-Token") + "\x00" + c.GetHeader("X-API-Key")
	sum := sha256.Sum256([]byte(auth))
	return fmt.Sprintf("%s\x00%s\x00%s\x00%x", c.ClientIP(), c.Request.Method, c.Request.URL.Path, sum)
}

func machineAuditSignature(status, code int, errs string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(errs)))
	return fmt.Sprintf("%d:%d:%x", status, code, sum)
}

func machineBusinessErrorKey(prefix []byte) string {
	decoder := json.NewDecoder(bytes.NewReader(prefix))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return string(prefix)
	}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			break
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			break
		}
		if token == "message" || token == "msg" || token == "error" {
			return string(value)
		}
	}
	// Unknown envelopes are kept distinct rather than collapsing unrelated errors.
	return string(prefix)
}
