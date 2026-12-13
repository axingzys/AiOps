package server

import (
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
)

var defaultSensitiveQueryKeys = []string{
	"token", "access_token", "refresh_token", "password", "passwd", "pwd",
	"secret", "sign", "signature", "code", "session", "sessionid", "session_id",
	"key", "api_key", "apikey", "auth", "authorization", "phone", "mobile",
	"email", "idcard", "card", "credential",
}

func maskAccessLogsForSource(source *model.NginxSource, logs []model.NginxAccessLog) {
	if source == nil {
		return
	}
	keys := sensitiveQueryKeySet(source.SensitiveQueryKeys)
	for i := range logs {
		if source.MaskIPEnabled {
			logs[i].RemoteAddr = maskIPAddress(logs[i].RemoteAddr)
			logs[i].OriginalRemoteAddr = maskIPAddress(logs[i].OriginalRemoteAddr)
		}
		if source.MaskQueryEnabled {
			logs[i].URI = maskSensitiveURL(logs[i].URI, keys)
			logs[i].Request = maskSensitiveRequest(logs[i].Request, keys)
			logs[i].HTTPReferer = maskSensitiveURL(logs[i].HTTPReferer, keys)
		}
	}
}

func maskAccessLogViewsForSource(source *model.NginxSource, logs []model.AccessLogView) {
	if source == nil {
		return
	}
	keys := sensitiveQueryKeySet(source.SensitiveQueryKeys)
	for i := range logs {
		if source.MaskIPEnabled {
			logs[i].RemoteAddr = maskIPAddress(logs[i].RemoteAddr)
			logs[i].OriginalRemoteAddr = maskIPAddress(logs[i].OriginalRemoteAddr)
		}
		if source.MaskQueryEnabled {
			logs[i].URI = maskSensitiveURL(logs[i].URI, keys)
			logs[i].HTTPReferer = maskSensitiveURL(logs[i].HTTPReferer, keys)
		}
	}
}

func maskSessionItemsForSource(source *model.NginxSource, items []model.NginxSessionListItem) {
	if source == nil {
		return
	}
	keys := sensitiveQueryKeySet(source.SensitiveQueryKeys)
	for i := range items {
		if source.MaskIPEnabled {
			items[i].IP = maskIPAddress(items[i].IP)
		}
		if source.MaskQueryEnabled {
			items[i].EntryURL = maskSensitiveURL(items[i].EntryURL, keys)
			items[i].ExitURL = maskSensitiveURL(items[i].ExitURL, keys)
			items[i].Referer = maskSensitiveURL(items[i].Referer, keys)
		}
	}
}

func maskSessionPathForSource(source *model.NginxSource, items []model.NginxSessionPathItem) {
	if source == nil || !source.MaskQueryEnabled {
		return
	}
	keys := sensitiveQueryKeySet(source.SensitiveQueryKeys)
	for i := range items {
		items[i].URL = maskSensitiveURL(items[i].URL, keys)
		items[i].Referer = maskSensitiveURL(items[i].Referer, keys)
	}
}

func sensitiveQueryKeySet(config string) map[string]struct{} {
	keys := make(map[string]struct{}, len(defaultSensitiveQueryKeys))
	for _, key := range defaultSensitiveQueryKeys {
		keys[strings.ToLower(key)] = struct{}{}
	}
	parts := strings.FieldsFunc(config, func(r rune) bool {
		return r == ',' || r == '\n' || r == '\r' || r == ';' || r == ' '
	})
	for _, part := range parts {
		part = strings.ToLower(strings.TrimSpace(part))
		if part != "" {
			keys[part] = struct{}{}
		}
	}
	return keys
}

func maskIPAddress(ip string) string {
	ip = strings.TrimSpace(ip)
	if ip == "" || ip == "-" {
		return ip
	}
	if host, port, err := net.SplitHostPort(ip); err == nil {
		return maskIPAddress(host) + ":" + port
	}
	parsed := net.ParseIP(strings.Trim(ip, "[]"))
	if parsed == nil {
		return ip
	}
	if v4 := parsed.To4(); v4 != nil {
		return strings.Join([]string{strconv.Itoa(int(v4[0])), strconv.Itoa(int(v4[1])), strconv.Itoa(int(v4[2])), "*"}, ".")
	}
	parts := strings.Split(parsed.String(), ":")
	if len(parts) <= 4 {
		return parsed.String() + ":****"
	}
	return strings.Join(parts[:4], ":") + "::****"
}

func maskSensitiveRequest(request string, keys map[string]struct{}) string {
	parts := strings.SplitN(request, " ", 3)
	if len(parts) < 2 {
		return maskSensitiveURL(request, keys)
	}
	parts[1] = maskSensitiveURL(parts[1], keys)
	return strings.Join(parts, " ")
}

func maskSensitiveURL(raw string, keys map[string]struct{}) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "-" || !strings.Contains(raw, "?") {
		return raw
	}
	prefix, rest, ok := strings.Cut(raw, "?")
	if !ok {
		return raw
	}
	query := rest
	fragment := ""
	if before, after, found := strings.Cut(rest, "#"); found {
		query = before
		fragment = "#" + after
	}
	pairs := strings.Split(query, "&")
	for i, pair := range pairs {
		if pair == "" {
			continue
		}
		key, _, hasValue := strings.Cut(pair, "=")
		decodedKey, err := url.QueryUnescape(key)
		if err != nil {
			decodedKey = key
		}
		if _, ok := keys[strings.ToLower(decodedKey)]; ok {
			if hasValue {
				pairs[i] = key + "=******"
			} else {
				pairs[i] = key + "=******"
			}
		}
	}
	return prefix + "?" + strings.Join(pairs, "&") + fragment
}
