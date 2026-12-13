package server

import (
	"strings"

	"github.com/ydcloud-dy/opshub/pkg/agentlogs"
	"github.com/ydcloud-dy/opshub/pkg/logpolicy"
	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
)

func excludeSuccessfulAgentLogRequest(source *model.NginxSource, log NginxLogEntry) bool {
	if strongURIThreat(decodedSecurityURI(log.URI)) != "" || scannerUserAgent(log.HTTPUserAgent) {
		return false
	}
	return logpolicy.RoutineTransport(log.Method, log.URI, log.Status) || (source.ExcludeAgentLogSuccess && logpolicy.RoutineRead(log.Method, log.URI, log.Status))
}

func routineApplicationLogRequest(method, uri string, status int) bool {
	if status < 200 || status >= 300 {
		return false
	}
	path, _, _ := strings.Cut(uri, "?")
	return agentlogs.RoutineResponseStatus(method, path) == status
}

func includeAccessLogInPV(log model.NginxAccessLog) bool {
	if strings.TrimSpace(log.URI) == "" {
		return false
	}
	if log.Status < 200 || log.Status >= 400 {
		return false
	}
	if log.RequestType != "" && log.RequestType != "page" {
		return false
	}
	if log.IsStaticAsset || log.IsAPIRequest || log.IsHealthCheck || log.IsBot {
		return false
	}
	return true
}

func includeFactInPV(fact *model.NginxFactAccessLog) bool {
	if fact == nil {
		return false
	}
	if !fact.IsPV {
		return false
	}
	if fact.Status < 200 || fact.Status >= 400 {
		return false
	}
	if fact.RequestType != "" && fact.RequestType != "page" {
		return false
	}
	if fact.IsStaticAsset || fact.IsAPIRequest || fact.IsHealthCheck || fact.IsBot {
		return false
	}
	return true
}

func includeFactInSession(fact *model.NginxFactAccessLog) bool {
	return includeFactInPV(fact)
}

func includeFactInSecurityStats(fact *model.NginxFactAccessLog) bool {
	if fact == nil {
		return false
	}
	return fact.SecurityEventType != "" || fact.RequestType == "bad_request" || fact.Status >= 400
}

func includeFactInErrorStats(fact *model.NginxFactAccessLog) bool {
	if fact == nil {
		return false
	}
	return fact.IncludeInErrorStats || fact.Status >= 400
}

func securityEventTypeForAccessLog(log model.NginxAccessLog) string {
	method := strings.ToUpper(strings.TrimSpace(log.Method))
	uri := strings.ToLower(strings.TrimSpace(log.URI))
	ua := strings.ToLower(strings.TrimSpace(log.HTTPUserAgent))
	threat := strongURIThreat(decodedSecurityURI(log.URI))

	switch {
	case log.RequestType == "bad_request" && uri == "":
		return "empty_request"
	case log.RequestType == "bad_request":
		return "bad_request"
	case method == "CONNECT":
		return "connect_tunnel_probe"
	case strings.HasPrefix(uri, "http://") || strings.HasPrefix(uri, "https://"):
		return "absolute_uri_proxy_scan"
	case containsAny(ua, []string{"sqlmap", "nikto", "nmap", "masscan", "zgrab", "acunetix", "nessus", "wpscan", "dirbuster", "gobuster"}):
		return "scanner_user_agent"
	case threat != "":
		return threat
	case routineApplicationLogRequest(method, log.URI, log.Status):
		return ""
	case containsAny(decodedSecurityURI(log.URI), []string{"/.env", "/.git", "/admin", "/wp-admin", "/phpmyadmin", "/config", "/actuator"}) && !expectedPlatformConfigRequest(method, log.URI, log.Status):
		return "sensitive_path_probe"
	case log.Status == 401 || log.Status == 403:
		return "auth_probe"
	case log.Status == 400:
		return "bad_request"
	case log.Status == 404 && !benignMissingStatic(log):
		return "not_found_probe"
	case log.Status == 429:
		return "rate_limited"
	case log.Status == 444:
		return "nginx_closed_connection"
	case log.Status == 499:
		return "client_closed_request"
	case log.Status >= 500:
		return "server_error"
	default:
		return ""
	}
}
