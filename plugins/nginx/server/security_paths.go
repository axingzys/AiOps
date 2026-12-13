package server

import (
	"net/url"
	"strings"

	"github.com/ydcloud-dy/opshub/pkg/agentdb"
	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
)

func decodedSecurityURI(raw string) string {
	uri := strings.ToLower(strings.TrimSpace(raw))
	if decoded, err := url.QueryUnescape(uri); err == nil {
		uri += " " + strings.ToLower(decoded)
	}
	return uri
}

func strongURIThreat(uri string) string {
	switch {
	case containsAny(uri, []string{"../", "..%2f", "%2e%2e", "..\\"}):
		return "path_traversal"
	case containsAny(uri, []string{"union select", "union%20select", "information_schema", " or 1=1", "' or '1'='1", "sleep(", "benchmark(", "select%20"}):
		return "sql_injection"
	case containsAny(uri, []string{"<script", "%3cscript", "javascript:", "onerror=", "onload="}):
		return "xss"
	case containsAny(uri, []string{";cat ", ";wget ", ";curl ", "|", "&&", "$(", "`"}):
		return "command_injection"
	}
	return ""
}

func expectedPlatformConfigRequest(method, rawURI string, status int) bool {
	if status < 200 || status >= 300 || (method != "GET" && method != "PUT" && method != "POST") || strongURIThreat(decodedSecurityURI(rawURI)) != "" {
		return false
	}
	u, err := url.ParseRequestURI(rawURI)
	if err != nil || u.IsAbs() {
		return false
	}
	if (u.Path == "/api/v1/public/application-log-agent/config" || u.Path == agentdb.ConfigPath) && method == "GET" {
		return true
	}
	// Match only implemented platform endpoints; config backups, arbitrary
	// paths containing /config, denied requests and attack payloads remain risk.
	prefix := "/api/v1/system/config"
	if method == "GET" {
		switch u.Path {
		case prefix, prefix + "/basic", prefix + "/security", prefix + "/monitoring", prefix + "/audit-log", prefix + "/audit-log/preview", prefix + "/storage-usage", prefix + "/database-history", prefix + "/database-history/preview", prefix + "/log-history-preview", prefix + "/database", prefix + "/ldap":
			return true
		}
	}
	if method == "PUT" {
		switch u.Path {
		case prefix + "/basic", prefix + "/security", prefix + "/monitoring", prefix + "/audit-log", prefix + "/database-history", prefix + "/database", prefix + "/ldap":
			return true
		}
	}
	if method == "POST" && (u.Path == prefix+"/logo" || u.Path == prefix+"/ldap/test") {
		return true
	}

	return false
}

func benignMissingStatic(log model.NginxAccessLog) bool {
	if log.Status != 404 || (log.Method != "GET" && log.Method != "HEAD") || strongURIThreat(decodedSecurityURI(log.URI)) != "" {
		return false
	}
	u, err := url.ParseRequestURI(log.URI)
	return err == nil && !u.IsAbs() && (u.Path == "/robots.txt" || u.Path == "/favicon.ico")
}

func scannerUserAgent(ua string) bool {
	return containsAny(strings.ToLower(ua), []string{"sqlmap", "nikto", "nmap", "masscan", "zgrab", "acunetix", "nessus", "wpscan", "dirbuster", "gobuster"})
}
