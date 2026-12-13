package agentgateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	PublicPath         = "/api/v1/public/site-gateways"
	RelayTokenHeader   = "X-OpsHub-Site-Gateway"
	MetricGatewayLabel = "opshub_gateway_id"

	ActionPreflight           = "preflight"
	ActionInstall             = "install"
	ActionSnapshot            = "snapshot"
	ActionProcessSnapshot     = "process_snapshot"
	ActionSelfProcessSnapshot = "self_process_snapshot"
	ActionUpgrade             = "upgrade"

	UnsupportedTaskError = "未知的站点网关任务"

	MaxSnapshotBytes   = 16 << 20
	MaxSelfReportBytes = 512 << 10
)

type SelfCollection struct {
	HostID      uint       `json:"hostId"`
	RequestedAt *time.Time `json:"requestedAt,omitempty"`
}

type Identity struct {
	ID    uint   `json:"id"`
	URL   string `json:"url"`
	Token string `json:"token"`
}

type Target struct {
	Address    string `json:"address"`
	Port       int    `json:"port"`
	OS         string `json:"os"`
	Username   string `json:"username,omitempty"`
	Password   string `json:"password,omitempty"`
	Key        string `json:"key,omitempty"`
	Passphrase string `json:"passphrase,omitempty"`
}

type Assignment struct {
	ID            uint      `json:"id"`
	Lease         string    `json:"lease"`
	Deadline      time.Time `json:"deadline"`
	Action        string    `json:"action"`
	HostID        uint      `json:"hostId,omitempty"`
	Target        Target    `json:"target"`
	SiteURL       string    `json:"siteUrl"`
	InstallToken  string    `json:"installToken,omitempty"`
	SnapshotToken string    `json:"snapshotToken,omitempty"`
	Version       string    `json:"version,omitempty"`
	BinaryPath    string    `json:"binaryPath,omitempty"`
	Service       string    `json:"service,omitempty"`
	Packages      string    `json:"packages,omitempty"`
}

type Result struct {
	Lease    string          `json:"lease"`
	Error    string          `json:"error,omitempty"`
	Snapshot json.RawMessage `json:"snapshot,omitempty"`
}

type MetricTarget struct {
	Targets []string          `json:"targets"`
	Labels  map[string]string `json:"labels"`
}

// NormalizeHTTPSOrigin accepts a fixed origin shared by node Agents and the
// gateway. Agent install, registration and log APIs use absolute paths.
func NormalizeHTTPSOrigin(raw string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil ||
		(parsed.Path != "" && parsed.Path != "/") || parsed.RawPath != "" || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return "", fmt.Errorf("需要不带路径、参数或凭据的 HTTPS 地址")
	}
	return "https://" + parsed.Host, nil
}

var (
	agentDownload = regexp.MustCompile(`^/api/v1/public/agents/download/(linux|windows)/(amd64|arm64)$`)
	logDiscovery  = regexp.MustCompile(`^/api/v1/public/application-log-agent/discovery/[0-9]+$`)
	logPush       = regexp.MustCompile(`^/api/v1/public/application-logs/[0-9]+/(push|heartbeat)$`)
)

// IsRelayRoute is checked at the site and again at the central API boundary.
func IsRelayRoute(method, path string) bool {
	switch method {
	case http.MethodGet:
		switch path {
		case "/api/v1/public/agents/install.sh", "/api/v1/public/agents/install.ps1",
			"/api/v1/public/agents/echo-ip", "/api/v1/public/application-log-agent/config":
			return true
		}
		return agentDownload.MatchString(path)
	case http.MethodPost:
		switch path {
		case "/api/v1/public/agents/register", "/api/v1/public/agents/report", "/api/v1/public/application-log-agent/control":
			return true
		}
		return logDiscovery.MatchString(path) || logPush.MatchString(path)
	}
	return false
}
