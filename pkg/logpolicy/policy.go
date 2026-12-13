// Package logpolicy defines the platform's bounded, route-specific log policy.
package logpolicy

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/ydcloud-dy/opshub/pkg/agentdb"
	"gorm.io/gorm"
)

const (
	DeletionKey         = "log_retention_deletion_enabled"
	NginxDeletionKey    = "log_retention_nginx_deletion_enabled"
	CapacityDeletionKey = "log_retention_capacity_deletion_enabled"
)

// DeletionEnabled fails closed. Saving retention settings is not approval to
// delete data. This gate is deliberately separate from automatic scheduling.
func DeletionEnabled(db *gorm.DB) bool {
	return deletionKeyEnabled(db, DeletionKey)
}

// Category approvals do not enable audit or replication history deletion.
// Keep the original global gate compatible with existing installations.
func NginxDeletionEnabled(db *gorm.DB) bool {
	return deletionKeyEnabled(db, NginxDeletionKey) || DeletionEnabled(db)
}

func CapacityDeletionEnabled(db *gorm.DB) bool {
	return deletionKeyEnabled(db, CapacityDeletionKey) || DeletionEnabled(db)
}

func deletionKeyEnabled(db *gorm.DB, key string) bool {
	if db == nil {
		return false
	}
	var value string
	err := db.Table("sys_config").Select("value").Where("`key` = ? AND deleted_at IS NULL", key).Limit(1).Scan(&value).Error
	return err == nil && value == "true"
}
func positiveID(s string) bool {
	if s == "" || s[0] == '0' {
		return false
	}
	for _, v := range s {
		if v < '0' || v > '9' {
			return false
		}
	}
	return true
}
func SessionRoute(path, suffix string) bool {
	for _, prefix := range []string{"/api/v1/desktop-sessions/", "/api/v1/terminal-sessions/"} {
		if rest, ok := strings.CutPrefix(path, prefix); ok {
			id, action, ok := strings.Cut(rest, "/")
			return ok && positiveID(id) && action == suffix
		}
	}
	return false
}

// RoutineTransport identifies exact automatic protocols, never a broad API
// prefix. Failed requests and unexpected response codes must remain visible.
func RoutineTransport(method, path string, status int) bool {
	path, _, _ = strings.Cut(path, "?")
	if SiteGatewayTransport(method, path) {
		return status >= 200 && status < 300
	}
	if method == http.MethodPost && status == 204 {
		if rest, ok := strings.CutPrefix(path, "/api/v1/public/application-logs/"); ok {
			id, op, ok := strings.Cut(rest, "/")
			return ok && positiveID(id) && (op == "push" || op == "heartbeat")
		}
	}
	if method == http.MethodGet && status == 200 && (path == "/api/v1/public/application-log-agent/config" || path == "/api/v1/public/agents/echo-ip" || path == agentdb.ConfigPath) {
		return true
	}
	if method == http.MethodPost && status == 200 {
		switch path {
		case "/api/v1/public/agents/report", "/api/v1/public/agents/heartbeat", agentdb.SamplePath, agentdb.CapacityPath:
			return true
		}
		return SessionRoute(path, "heartbeat") || SessionRoute(path, "recording/chunks")
	}
	if method == http.MethodPatch && status == http.StatusAccepted {
		if rest, ok := strings.CutPrefix(path, "/api/v1/desktop-sessions/"); ok {
			id, tail, ok := strings.Cut(rest, "/files/transfers/")
			if ok && positiveID(id) {
				transferID, action, ok := strings.Cut(tail, "/")
				return ok && transferID != "" && action == "chunks"
			}
		}
	}
	return false
}

func SiteGatewayTransport(method, path string) bool {
	if method == http.MethodGet {
		return path == "/api/v1/public/site-gateways/health" || path == "/api/v1/public/site-gateways/metrics/targets"
	}
	if method != http.MethodPost {
		return false
	}
	switch path {
	case "/api/v1/public/site-gateways/heartbeat", "/api/v1/public/site-gateways/claim", "/api/v1/public/site-gateways/metrics/write", "/api/v1/public/site-gateways/self-report", "/api/v1/public/site-gateways/upgrade/claim":
		return true
	}
	if rest, ok := strings.CutPrefix(path, "/api/v1/public/site-gateways/tasks/"); ok {
		id, action, ok := strings.Cut(rest, "/")
		return ok && positiveID(id) && action == "result"
	}
	return false
}
func RoutineRead(method, path string, status int) bool {
	if method != http.MethodGet || status != 200 {
		return false
	}
	path, _, _ = strings.Cut(path, "?")
	switch path {
	case "/api/v1/hosts/resource-summaries", "/api/v1/plugins/monitor/domains/stats", "/api/v1/plugins/monitor/availability/stats", "/api/v1/databases/monitoring", "/api/v1/network-device-monitoring":
		return true
	}
	if rest, ok := strings.CutPrefix(path, "/api/v1/network-device-monitoring/"); ok {
		id, action, hasAction := strings.Cut(rest, "/")
		return positiveID(id) && (!hasAction || action == "trend")
	}
	if rest, ok := strings.CutPrefix(path, "/api/v1/databases/instances/"); ok {
		id, action, ok := strings.Cut(rest, "/")
		if !ok || !positiveID(id) {
			return false
		}
		switch action {
		case "performance", "mysql-performance", "metrics", "capacity-trend", "topology", "replication-status":
			return true
		}
	}
	return false
}
func RoutineSuccess(method, path string, status int) bool {
	return RoutineTransport(method, path, status) || RoutineRead(method, path, status)
}
func AuditClass(method, path string, status int) string {
	if status >= 400 {
		return "critical"
	}
	if RoutineSuccess(method, path, status) {
		return "transport"
	}
	if method != http.MethodGet && method != http.MethodHead {
		return "critical"
	}
	for _, part := range []string{"credential", "download", "export", "kubeconfig", "/terminal", "/sql", "/query/", "/query?", "/backup", "/restore", "/secret"} {
		if strings.Contains(strings.ToLower(path), part) {
			return "critical"
		}
	}
	return "standard"
}
func BoundParams(params string) string {
	if len(params) <= 4096 {
		return params
	}
	sum := sha256.Sum256([]byte(params))
	// JSON escaping can expand each byte to six bytes. Bound the summary
	// before encoding as well, so even HTML/control-heavy input stays small.
	prefix := params[:512]
	for !utf8.ValidString(prefix) {
		prefix = prefix[:len(prefix)-1]
	}
	b, _ := json.Marshal(map[string]any{"truncated": true, "originalBytes": len(params), "sha256": hex.EncodeToString(sum[:]), "summary": prefix})
	return string(b)
}
