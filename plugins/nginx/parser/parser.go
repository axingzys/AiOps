package parser

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Format           string
	FormatText       string
	JSONMapping      string
	VisitorKeyHeader string
	VisitorKeyCookie string
}

type Entry struct {
	Timestamp       time.Time
	RemoteAddr      string
	RemoteUser      string
	Request         string
	Method          string
	URI             string
	Protocol        string
	Status          int
	BodyBytesSent   int64
	HTTPReferer     string
	HTTPUserAgent   string
	RequestTime     float64
	UpstreamTime    float64
	Host            string
	XForwardedFor   string
	XRealIP         string
	CFConnectingIP  string
	TrueClientIP    string
	XClientIP       string
	VisitorKeyValue string
	IngressName     string
	ServiceName     string
	PodName         string
}

func ParseLine(line string, cfg Config) (Entry, error) {
	format := strings.ToLower(strings.TrimSpace(cfg.Format))
	if format == "" {
		format = "combined"
	}
	formatText := strings.TrimSpace(cfg.FormatText)
	if (format == "custom" || strings.Contains(formatText, "$")) && formatText != "" {
		return ParseCustomLineWithConfig(line, cfg)
	}
	switch format {
	case "json":
		return ParseJSONLineWithConfig(line, cfg)
	case "combined", "":
		return ParseCombinedLine(line)
	default:
		return ParseCombinedLine(line)
	}
}

func ParseCombinedLine(line string) (Entry, error) {
	var entry Entry
	scanner := newLineScanner(line)

	var err error
	if entry.RemoteAddr, err = scanner.scanToken(); err != nil {
		return entry, fmt.Errorf("无法解析 remote_addr: %w", err)
	}
	if _, err = scanner.scanToken(); err != nil {
		return entry, fmt.Errorf("无法解析 ident 字段: %w", err)
	}
	if entry.RemoteUser, err = scanner.scanToken(); err != nil {
		return entry, fmt.Errorf("无法解析 remote_user: %w", err)
	}
	entry.RemoteUser = cleanLogValue(entry.RemoteUser)

	timeStr, err := scanner.scanBracket()
	if err != nil {
		return entry, fmt.Errorf("无法解析时间字段: %w", err)
	}
	entry.Timestamp, err = parseLogTime(timeStr)
	if err != nil {
		return entry, err
	}

	request, err := scanner.scanQuoted()
	if err != nil {
		return entry, fmt.Errorf("无法解析 request 字段: %w", err)
	}
	entry.Request = strings.TrimSpace(request)
	applyRequest(&entry, entry.Request)

	status, err := scanner.scanToken()
	if err != nil {
		return entry, fmt.Errorf("无法解析 status: %w", err)
	}
	entry.Status, _ = strconv.Atoi(cleanLogValue(status))

	bodyBytes, err := scanner.scanToken()
	if err != nil {
		return entry, fmt.Errorf("无法解析 body_bytes_sent: %w", err)
	}
	entry.BodyBytesSent = parseLogInt64(bodyBytes)

	entry.HTTPReferer, err = scanner.scanQuoted()
	if err != nil {
		return entry, fmt.Errorf("无法解析 referer 字段: %w", err)
	}
	entry.HTTPReferer = cleanLogValue(entry.HTTPReferer)

	entry.HTTPUserAgent, err = scanner.scanQuoted()
	if err != nil {
		return entry, fmt.Errorf("无法解析 user_agent 字段: %w", err)
	}
	entry.HTTPUserAgent = cleanLogValue(entry.HTTPUserAgent)

	optional := scanner.remainingTokens()
	applyOptionalFields(&entry, optional)
	if entry.Host == "" {
		entry.Host = extractHost(entry.URI, entry.HTTPReferer)
	}
	return entry, nil
}

func ParseCustomLine(line string, formatText string) (Entry, error) {
	return ParseCustomLineWithConfig(line, Config{FormatText: formatText})
}

func ParseCustomLineWithConfig(line string, cfg Config) (Entry, error) {
	body := extractNginxLogFormatBody(cfg.FormatText)
	if body == "" {
		return Entry{}, fmt.Errorf("自定义 log_format 为空")
	}
	pattern, err := compileNginxLogFormatPattern(body)
	if err != nil {
		return Entry{}, err
	}
	matches := pattern.FindStringSubmatch(line)
	if matches == nil {
		return Entry{}, fmt.Errorf("自定义 log_format 无法匹配样例日志")
	}
	values := map[string]string{}
	for i, name := range pattern.SubexpNames() {
		if i == 0 || name == "" || i >= len(matches) {
			continue
		}
		baseName := customLogBaseGroupName(name)
		if _, exists := values[baseName]; exists && cleanLogValue(values[baseName]) != "" {
			continue
		}
		values[baseName] = unescapeLogString(matches[i])
	}
	return buildEntryFromCustomValues(values, cfg)
}

func ParseJSONLine(line string) (Entry, error) {
	return ParseJSONLineWithConfig(line, Config{})
}

func ParseJSONLineWithConfig(line string, cfg Config) (Entry, error) {
	rawLine := line
	if strings.TrimSpace(cfg.JSONMapping) != "" {
		mapped, err := applyJSONMapping(line, cfg.JSONMapping)
		if err != nil {
			return Entry{}, err
		}
		rawLine = mapped
	}
	return parseJSONLineCanonical(rawLine, cfg.VisitorKeyHeader, cfg.VisitorKeyCookie)
}

func parseJSONLineCanonical(line string, visitorKeyHeader string, visitorKeyCookie string) (Entry, error) {
	var entry Entry
	var raw map[string]any
	_ = json.Unmarshal([]byte(line), &raw)
	type jsonLog struct {
		TimeLocal          string `json:"time_local"`
		Time               string `json:"time"`
		Timestamp          string `json:"@timestamp"`
		RemoteAddr         string `json:"remote_addr"`
		ClientIP           string `json:"client_ip"`
		RemoteUser         string `json:"remote_user"`
		Request            string `json:"request"`
		RequestMethod      string `json:"request_method"`
		Method             string `json:"method"`
		RequestURI         string `json:"request_uri"`
		URI                string `json:"uri"`
		Protocol           string `json:"protocol"`
		ServerProtocol     string `json:"server_protocol"`
		Status             any    `json:"status"`
		StatusCode         any    `json:"status_code"`
		Bytes              any    `json:"bytes"`
		BodyBytes          any    `json:"body_bytes_sent"`
		BytesSent          any    `json:"bytes_sent"`
		Referer            string `json:"referer"`
		HTTPReferer        string `json:"http_referer"`
		UserAgent          string `json:"user_agent"`
		HTTPUserAgent      string `json:"http_user_agent"`
		RequestTime        any    `json:"request_time"`
		UpstreamTime       any    `json:"upstream_time"`
		UpstreamRespTime   any    `json:"upstream_response_time"`
		Host               string `json:"host"`
		ServerName         string `json:"server_name"`
		XForwarded         string `json:"x_forwarded"`
		XForwardedFor      string `json:"x_forwarded_for"`
		HTTPXForwardedFor  string `json:"http_x_forwarded_for"`
		XFF                string `json:"xff"`
		XRealIP            string `json:"x_real_ip"`
		HTTPXRealIP        string `json:"http_x_real_ip"`
		CFConnectingIP     string `json:"cf_connecting_ip"`
		HTTPCFConnectingIP string `json:"http_cf_connecting_ip"`
		TrueClientIP       string `json:"true_client_ip"`
		HTTPTrueClientIP   string `json:"http_true_client_ip"`
		XClientIP          string `json:"x_client_ip"`
		HTTPXClientIP      string `json:"http_x_client_ip"`
		VisitorKey         string `json:"visitor_key"`
		HTTPXVisitorID     string `json:"http_x_visitor_id"`
		HTTPXSessionID     string `json:"http_x_session_id"`
		HTTPXUserID        string `json:"http_x_user_id"`
		CookieVisitorID    string `json:"cookie_visitor_id"`
		CookieSession      string `json:"cookie_session"`
		CookieSID          string `json:"cookie_sid"`
		HTTPCookie         string `json:"http_cookie"`
		Cookie             string `json:"cookie"`
		IngressName        string `json:"ingress_name"`
		ServiceName        string `json:"service_name"`
		PodName            string `json:"pod_name"`
	}

	var jlog jsonLog
	if err := json.Unmarshal([]byte(line), &jlog); err != nil {
		return entry, fmt.Errorf("JSON解析失败: %w", err)
	}

	timeStr := firstNonEmpty(jlog.TimeLocal, jlog.Time, jlog.Timestamp)
	var err error
	entry.Timestamp, err = parseLogTime(timeStr)
	if err != nil {
		return entry, err
	}

	entry.RemoteAddr = firstNonEmpty(jlog.RemoteAddr, jlog.ClientIP)
	entry.XForwardedFor = firstNonEmpty(jlog.HTTPXForwardedFor, jlog.XForwardedFor, jlog.XForwarded, jlog.XFF)
	entry.XRealIP = firstNonEmpty(jlog.HTTPXRealIP, jlog.XRealIP)
	entry.CFConnectingIP = firstNonEmpty(jlog.HTTPCFConnectingIP, jlog.CFConnectingIP)
	entry.TrueClientIP = firstNonEmpty(jlog.HTTPTrueClientIP, jlog.TrueClientIP)
	entry.XClientIP = firstNonEmpty(jlog.HTTPXClientIP, jlog.XClientIP)
	if entry.RemoteAddr == "" {
		entry.RemoteAddr = firstValidIP(entry.CFConnectingIP, entry.TrueClientIP, entry.XRealIP, entry.XClientIP, firstIPFromList(entry.XForwardedFor))
	}

	entry.RemoteUser = cleanLogValue(jlog.RemoteUser)
	entry.Request = strings.TrimSpace(jlog.Request)
	if entry.Request != "" {
		applyRequest(&entry, entry.Request)
	} else {
		entry.Method = firstNonEmpty(jlog.RequestMethod, jlog.Method)
		entry.URI = firstNonEmpty(jlog.RequestURI, jlog.URI)
		entry.Protocol = firstNonEmpty(jlog.Protocol, jlog.ServerProtocol)
		entry.Request = strings.TrimSpace(entry.Method + " " + entry.URI + " " + entry.Protocol)
	}
	entry.Status = jsonInt(jlog.Status)
	if entry.Status == 0 {
		entry.Status = jsonInt(jlog.StatusCode)
	}
	entry.BodyBytesSent = firstNonZeroInt64(jsonInt64(jlog.BodyBytes), jsonInt64(jlog.Bytes), jsonInt64(jlog.BytesSent))
	entry.HTTPReferer = cleanLogValue(firstNonEmpty(jlog.Referer, jlog.HTTPReferer))
	entry.HTTPUserAgent = cleanLogValue(firstNonEmpty(jlog.UserAgent, jlog.HTTPUserAgent))
	entry.RequestTime = jsonFloat(jlog.RequestTime)
	entry.UpstreamTime = jsonFloatMax(firstNonNil(jlog.UpstreamRespTime, jlog.UpstreamTime))
	entry.Host = firstNonEmpty(jlog.Host, jlog.ServerName, extractHost(entry.URI, entry.HTTPReferer))
	entry.VisitorKeyValue = firstNonEmpty(
		jlog.VisitorKey,
		jlog.HTTPXVisitorID,
		jlog.HTTPXSessionID,
		jlog.HTTPXUserID,
		jlog.CookieVisitorID,
		jlog.CookieSession,
		jlog.CookieSID,
		extractCookieValue(firstNonEmpty(jlog.HTTPCookie, jlog.Cookie), "visitor_id"),
		extractCookieValue(firstNonEmpty(jlog.HTTPCookie, jlog.Cookie), "session"),
		extractCookieValue(firstNonEmpty(jlog.HTTPCookie, jlog.Cookie), "sid"),
	)
	if entry.VisitorKeyValue == "" {
		entry.VisitorKeyValue = extractVisitorKeyFromJSON(raw, visitorKeyHeader, visitorKeyCookie)
	}
	entry.IngressName = jlog.IngressName
	entry.ServiceName = jlog.ServiceName
	entry.PodName = jlog.PodName

	if entry.RemoteAddr == "" || entry.Status == 0 || (entry.URI == "" && entry.Status < 400) {
		return entry, fmt.Errorf("JSON 日志缺少 remote_addr/status/request_uri 等必要字段")
	}
	return entry, nil
}

func applyJSONMapping(line string, mappingText string) (string, error) {
	var raw map[string]any
	if err := json.Unmarshal([]byte(line), &raw); err != nil {
		return "", fmt.Errorf("JSON解析失败: %w", err)
	}
	mappings, err := parseJSONMapping(mappingText)
	if err != nil {
		return "", err
	}
	if len(mappings) == 0 {
		return line, nil
	}
	for target, sourcePath := range mappings {
		path, transforms := splitJSONMappingSpec(sourcePath)
		value, ok := lookupJSONPath(raw, path)
		if !ok {
			continue
		}
		value = applyJSONMappingTransforms(value, transforms)
		raw[target] = value
	}
	mapped, err := json.Marshal(raw)
	if err != nil {
		return "", fmt.Errorf("JSON mapping 应用失败: %w", err)
	}
	return string(mapped), nil
}

func splitJSONMappingSpec(spec string) (string, []string) {
	parts := strings.Split(spec, "|")
	if len(parts) == 0 {
		return strings.TrimSpace(spec), nil
	}
	path := strings.TrimSpace(parts[0])
	transforms := make([]string, 0, len(parts)-1)
	for _, part := range parts[1:] {
		part = strings.TrimSpace(part)
		if part != "" {
			transforms = append(transforms, part)
		}
	}
	return path, transforms
}

func applyJSONMappingTransforms(value any, transforms []string) any {
	current := value
	for _, transform := range transforms {
		name := strings.ToLower(strings.TrimSpace(transform))
		switch {
		case name == "string" || name == "str":
			current = jsonValueString(current)
		case name == "int" || name == "integer":
			current = int(jsonFloat(current))
		case name == "int64":
			current = jsonInt64(current)
		case name == "float" || name == "number":
			current = jsonFloat(current)
		case name == "bool" || name == "boolean":
			current = jsonBool(current)
		case name == "ms" || name == "millisecond" || name == "milliseconds":
			current = jsonFloatMax(current) / 1000
		case name == "sec" || name == "secs" || name == "second" || name == "seconds":
			current = jsonFloat(current)
		case name == "first":
			if values, ok := current.([]any); ok && len(values) > 0 {
				current = values[0]
			}
		case name == "last":
			if values, ok := current.([]any); ok && len(values) > 0 {
				current = values[len(values)-1]
			}
		case strings.HasPrefix(name, "join"):
			sep := ","
			if idx := strings.Index(transform, ":"); idx >= 0 {
				sep = transform[idx+1:]
			}
			current = joinJSONValues(current, sep)
		}
	}
	return current
}

func jsonValueString(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		return v
	case fmt.Stringer:
		return v.String()
	case []any:
		return joinJSONValues(v, ",")
	default:
		return strings.TrimSpace(fmt.Sprint(v))
	}
}

func joinJSONValues(value any, sep string) string {
	values, ok := value.([]any)
	if !ok {
		return jsonValueString(value)
	}
	parts := make([]string, 0, len(values))
	for _, item := range values {
		text := strings.TrimSpace(jsonValueString(item))
		if text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, sep)
}

func jsonBool(value any) bool {
	switch v := value.(type) {
	case bool:
		return v
	case string:
		parsed, _ := strconv.ParseBool(strings.TrimSpace(v))
		return parsed
	case float64:
		return v != 0
	case int:
		return v != 0
	case int64:
		return v != 0
	default:
		return false
	}
}

func parseJSONMapping(mappingText string) (map[string]string, error) {
	mappingText = strings.TrimSpace(mappingText)
	if mappingText == "" {
		return nil, nil
	}
	var input map[string]string
	if err := json.Unmarshal([]byte(mappingText), &input); err != nil {
		return nil, fmt.Errorf("JSON mapping 必须是对象格式: %w", err)
	}
	result := make(map[string]string, len(input))
	for key, value := range input {
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if key == "" || value == "" {
			continue
		}
		if target, ok := canonicalJSONTarget(key); ok {
			result[target] = value
			continue
		}
		if target, ok := canonicalJSONTarget(value); ok {
			result[target] = key
			continue
		}
		return nil, fmt.Errorf("JSON mapping 中无法识别目标字段: %s -> %s", key, value)
	}
	return result, nil
}

func canonicalJSONTarget(value string) (string, bool) {
	value = strings.ToLower(strings.TrimSpace(value))
	value = strings.TrimPrefix(value, "$")
	value = strings.ReplaceAll(value, "-", "_")
	switch value {
	case "time", "timestamp", "@timestamp", "time_iso8601", "msec":
		return "time", true
	case "time_local":
		return "time_local", true
	case "remote_addr", "client_ip", "remote_ip":
		return "remote_addr", true
	case "remote_user":
		return "remote_user", true
	case "request", "raw_request":
		return "request", true
	case "request_method", "method":
		return "request_method", true
	case "request_uri", "uri", "url", "path":
		return "request_uri", true
	case "protocol", "server_protocol":
		return "server_protocol", true
	case "status", "status_code":
		return "status", true
	case "body_bytes_sent", "bytes", "bytes_sent", "response_bytes":
		return "body_bytes_sent", true
	case "referer", "http_referer", "referrer":
		return "http_referer", true
	case "user_agent", "http_user_agent", "ua":
		return "http_user_agent", true
	case "request_time", "duration", "latency":
		return "request_time", true
	case "upstream_time", "upstream_response_time":
		return "upstream_response_time", true
	case "host", "server_name", "domain":
		return "host", true
	case "xff", "x_forwarded_for", "http_x_forwarded_for":
		return "http_x_forwarded_for", true
	case "x_real_ip", "http_x_real_ip":
		return "http_x_real_ip", true
	case "cf_connecting_ip", "http_cf_connecting_ip":
		return "http_cf_connecting_ip", true
	case "true_client_ip", "http_true_client_ip":
		return "http_true_client_ip", true
	case "x_client_ip", "http_x_client_ip":
		return "http_x_client_ip", true
	case "visitor_key", "visitor_id", "session_key":
		return "visitor_key", true
	case "http_cookie", "cookie":
		return "http_cookie", true
	case "ingress_name", "ingress":
		return "ingress_name", true
	case "service_name", "service":
		return "service_name", true
	case "pod_name", "pod":
		return "pod_name", true
	default:
		return "", false
	}
}

func lookupJSONPath(raw map[string]any, path string) (any, bool) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, false
	}
	if value, ok := raw[path]; ok {
		return value, true
	}
	normalized := strings.ReplaceAll(path, "-", "_")
	if value, ok := raw[normalized]; ok {
		return value, true
	}
	parts := strings.Split(path, ".")
	var current any = raw
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, false
		}
		name, indexes, ok := parseJSONPathPart(part)
		if !ok {
			return nil, false
		}
		if name != "" {
			object, ok := current.(map[string]any)
			if !ok {
				return nil, false
			}
			value, ok := object[name]
			if !ok {
				value, ok = object[strings.ReplaceAll(name, "-", "_")]
			}
			if !ok {
				return nil, false
			}
			current = value
		}
		for _, index := range indexes {
			array, ok := current.([]any)
			if !ok || index < 0 || index >= len(array) {
				return nil, false
			}
			current = array[index]
		}
	}
	return current, true
}

func parseJSONPathPart(part string) (string, []int, bool) {
	name := part
	indexes := make([]int, 0)
	for {
		open := strings.Index(name, "[")
		if open < 0 {
			break
		}
		close := strings.Index(name[open:], "]")
		if close < 0 {
			return "", nil, false
		}
		close += open
		indexRaw := strings.TrimSpace(name[open+1 : close])
		index, err := strconv.Atoi(indexRaw)
		if err != nil {
			return "", nil, false
		}
		indexes = append(indexes, index)
		name = name[:open] + name[close+1:]
	}
	return strings.TrimSpace(name), indexes, true
}

type lineScanner struct {
	line string
	pos  int
}

func newLineScanner(line string) *lineScanner {
	return &lineScanner{line: line}
}

func (s *lineScanner) skipSpaces() {
	for s.pos < len(s.line) && (s.line[s.pos] == ' ' || s.line[s.pos] == '\t') {
		s.pos++
	}
}

func (s *lineScanner) scanToken() (string, error) {
	s.skipSpaces()
	if s.pos >= len(s.line) {
		return "", fmt.Errorf("unexpected end of line")
	}
	if s.line[s.pos] == '"' {
		return s.scanQuoted()
	}
	start := s.pos
	for s.pos < len(s.line) && s.line[s.pos] != ' ' && s.line[s.pos] != '\t' {
		s.pos++
	}
	return s.line[start:s.pos], nil
}

func (s *lineScanner) scanBracket() (string, error) {
	s.skipSpaces()
	if s.pos >= len(s.line) || s.line[s.pos] != '[' {
		return "", fmt.Errorf("expected '['")
	}
	s.pos++
	start := s.pos
	for s.pos < len(s.line) && s.line[s.pos] != ']' {
		s.pos++
	}
	if s.pos >= len(s.line) {
		return "", fmt.Errorf("missing closing ']'")
	}
	value := s.line[start:s.pos]
	s.pos++
	return value, nil
}

func (s *lineScanner) scanQuoted() (string, error) {
	s.skipSpaces()
	if s.pos >= len(s.line) || s.line[s.pos] != '"' {
		return "", fmt.Errorf("expected quoted string")
	}
	s.pos++
	var out strings.Builder
	for s.pos < len(s.line) {
		ch := s.line[s.pos]
		if ch == '"' {
			s.pos++
			return out.String(), nil
		}
		if ch == '\\' {
			value, consumed := consumeEscaped(s.line[s.pos:])
			out.WriteString(value)
			s.pos += consumed
			continue
		}
		out.WriteByte(ch)
		s.pos++
	}
	return "", fmt.Errorf("missing closing quote")
}

func (s *lineScanner) remainingTokens() []string {
	tokens := make([]string, 0)
	for {
		token, err := s.scanToken()
		if err != nil {
			return tokens
		}
		if token != "" {
			tokens = append(tokens, token)
		}
	}
}

func consumeEscaped(value string) (string, int) {
	if len(value) == 0 || value[0] != '\\' {
		return "", 0
	}
	if len(value) >= 4 && value[1] == 'x' {
		if parsed, err := strconv.ParseUint(value[2:4], 16, 8); err == nil {
			return string(rune(parsed)), 4
		}
	}
	if len(value) >= 2 {
		return string(value[1]), 2
	}
	return "\\", 1
}

func unescapeLogString(value string) string {
	var out strings.Builder
	for i := 0; i < len(value); {
		if value[i] == '\\' {
			parsed, consumed := consumeEscaped(value[i:])
			out.WriteString(parsed)
			i += consumed
			continue
		}
		out.WriteByte(value[i])
		i++
	}
	return out.String()
}

func applyOptionalFields(entry *Entry, tokens []string) {
	if len(tokens) == 0 {
		return
	}
	requestTimeTokens := make([]string, 0, 1)
	upstreamTimeTokens := make([]string, 0, 2)

	for _, token := range tokens {
		token = strings.TrimSpace(token)
		if token == "" {
			continue
		}
		if isTimingValueToken(token) {
			if len(requestTimeTokens) == 0 {
				requestTimeTokens = append(requestTimeTokens, token)
				continue
			}
			upstreamTimeTokens = append(upstreamTimeTokens, token)
			continue
		}
		if len(upstreamTimeTokens) > 0 && isTimingDelimiterToken(token) {
			upstreamTimeTokens = append(upstreamTimeTokens, token)
			continue
		}
		if host := cleanLogValue(token); host != "" && entry.Host == "" {
			entry.Host = host
		}
	}

	if len(requestTimeTokens) > 0 {
		entry.RequestTime = parseLogFloat(strings.Join(requestTimeTokens, " "))
	}
	if len(upstreamTimeTokens) > 0 {
		entry.UpstreamTime = parseLogFloatMax(strings.Join(upstreamTimeTokens, " "))
	}
}

func isTimingValueToken(value string) bool {
	value = strings.TrimSpace(value)
	if value == "-" {
		return true
	}
	value = strings.Trim(cleanLogValue(value), ",:")
	if value == "" {
		return false
	}
	parts := strings.FieldsFunc(value, func(r rune) bool {
		return r == ',' || r == ':'
	})
	found := false
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if _, err := strconv.ParseFloat(part, 64); err != nil {
			return false
		}
		found = true
	}
	return found
}

func isTimingDelimiterToken(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" {
		return false
	}
	return strings.Trim(value, ",:") == ""
}

func applyRequest(entry *Entry, request string) {
	parts := strings.SplitN(cleanLogValue(request), " ", 3)
	if len(parts) >= 2 {
		entry.Method = cleanLogValue(parts[0])
		entry.URI = cleanLogValue(parts[1])
		if len(parts) >= 3 {
			entry.Protocol = cleanLogValue(parts[2])
		}
	}
}

func extractNginxLogFormatBody(formatText string) string {
	text := strings.TrimSpace(formatText)
	if text == "" {
		return ""
	}
	text = strings.TrimSuffix(text, ";")
	extractedFromStatement := false
	if strings.HasPrefix(text, "log_format") {
		firstQuote := strings.IndexAny(text, "'\"")
		lastQuote := strings.LastIndexAny(text, "'\"")
		if firstQuote >= 0 && lastQuote > firstQuote {
			text = text[firstQuote+1 : lastQuote]
			extractedFromStatement = true
		}
	}
	if !extractedFromStatement {
		text = strings.Trim(text, "'\"")
	}
	return strings.TrimSpace(text)
}

func compileNginxLogFormatPattern(formatText string) (*regexp.Regexp, error) {
	var pattern strings.Builder
	pattern.WriteString("^")
	varName := regexp.MustCompile(`^\$[A-Za-z0-9_]+`)
	seenNames := map[string]int{}
	for i := 0; i < len(formatText); {
		remaining := formatText[i:]
		if match := varName.FindString(remaining); match != "" {
			name := strings.TrimPrefix(match, "$")
			seenNames[name]++
			groupName := name
			if seenNames[name] > 1 {
				groupName = fmt.Sprintf("%s__%d", name, seenNames[name])
			}
			pattern.WriteString(customLogVarPattern(name, groupName))
			i += len(match)
			continue
		}
		ch := formatText[i]
		if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' {
			for i < len(formatText) && (formatText[i] == ' ' || formatText[i] == '\t' || formatText[i] == '\n' || formatText[i] == '\r') {
				i++
			}
			pattern.WriteString(`\s+`)
			continue
		}
		pattern.WriteString(regexp.QuoteMeta(string(ch)))
		i++
	}
	pattern.WriteString("$")
	compiled, err := regexp.Compile(pattern.String())
	if err != nil {
		return nil, fmt.Errorf("编译自定义 log_format 失败: %w", err)
	}
	return compiled, nil
}

func customLogBaseGroupName(name string) string {
	if idx := strings.LastIndex(name, "__"); idx > 0 {
		suffix := name[idx+2:]
		if _, err := strconv.Atoi(suffix); err == nil {
			return name[:idx]
		}
	}
	return name
}

func customLogVarPattern(name string, groupName string) string {
	if strings.HasPrefix(name, "http_") || strings.HasPrefix(name, "cookie_") {
		return fmt.Sprintf(`(?P<%s>(?:\\.|[^"\\])*)`, groupName)
	}
	switch name {
	case "time_local":
		return fmt.Sprintf(`(?P<%s>[^\]]+)`, groupName)
	case "request":
		return fmt.Sprintf(`(?P<%s>(?:\\.|[^"\\])*)`, groupName)
	case "status":
		return fmt.Sprintf(`(?P<%s>\d{3})`, groupName)
	case "body_bytes_sent", "bytes_sent", "bytes":
		return fmt.Sprintf(`(?P<%s>\d+|-)`, groupName)
	case "request_time":
		return fmt.Sprintf(`(?P<%s>[\d.]+|-)`, groupName)
	case "upstream_response_time":
		return fmt.Sprintf(`(?P<%s>[\d.,:\s]+|-)`, groupName)
	case "http_referer", "http_user_agent", "http_x_forwarded_for", "http_x_real_ip", "http_cf_connecting_ip", "http_true_client_ip", "http_x_client_ip":
		return fmt.Sprintf(`(?P<%s>(?:\\.|[^"\\])*)`, groupName)
	case "remote_addr", "remote_user", "host", "server_name", "request_method", "request_uri", "server_protocol":
		return fmt.Sprintf(`(?P<%s>\S+)`, groupName)
	default:
		return fmt.Sprintf(`(?P<%s>\S+|-)`, groupName)
	}
}

func buildEntryFromCustomValues(values map[string]string, cfg Config) (Entry, error) {
	entry := Entry{}
	timeStr := firstNonEmpty(values["time_local"], values["time"], values["@timestamp"])
	var err error
	entry.Timestamp, err = parseLogTime(timeStr)
	if err != nil {
		return entry, err
	}

	entry.RemoteAddr = cleanLogValue(values["remote_addr"])
	entry.RemoteUser = cleanLogValue(values["remote_user"])
	entry.Request = cleanLogValue(values["request"])
	if entry.Request != "" {
		applyRequest(&entry, entry.Request)
	} else {
		entry.Method = cleanLogValue(values["request_method"])
		entry.URI = cleanLogValue(values["request_uri"])
		entry.Protocol = cleanLogValue(values["server_protocol"])
		entry.Request = strings.TrimSpace(entry.Method + " " + entry.URI + " " + entry.Protocol)
	}
	entry.Status, _ = strconv.Atoi(cleanLogValue(values["status"]))
	entry.BodyBytesSent = parseLogInt64(firstNonEmpty(values["body_bytes_sent"], values["bytes_sent"], values["bytes"]))
	entry.HTTPReferer = cleanLogValue(values["http_referer"])
	entry.HTTPUserAgent = cleanLogValue(values["http_user_agent"])
	entry.XForwardedFor = cleanLogValue(values["http_x_forwarded_for"])
	entry.XRealIP = cleanLogValue(values["http_x_real_ip"])
	entry.CFConnectingIP = cleanLogValue(values["http_cf_connecting_ip"])
	entry.TrueClientIP = cleanLogValue(values["http_true_client_ip"])
	entry.XClientIP = cleanLogValue(values["http_x_client_ip"])
	entry.VisitorKeyValue = firstNonEmpty(
		cleanLogValue(values["visitor_key"]),
		cleanLogValue(values["http_x_visitor_id"]),
		cleanLogValue(values["http_x_session_id"]),
		cleanLogValue(values["http_x_user_id"]),
		cleanLogValue(values["cookie_visitor_id"]),
		cleanLogValue(values["cookie_session"]),
		cleanLogValue(values["cookie_sid"]),
		extractCookieValue(cleanLogValue(values["http_cookie"]), "visitor_id"),
		extractCookieValue(cleanLogValue(values["http_cookie"]), "session"),
		extractCookieValue(cleanLogValue(values["http_cookie"]), "sid"),
	)
	if entry.VisitorKeyValue == "" {
		headerKey := normalizeHeaderJSONKey(cfg.VisitorKeyHeader)
		cookieKey := "cookie_" + strings.ToLower(strings.ReplaceAll(strings.TrimSpace(cfg.VisitorKeyCookie), "-", "_"))
		entry.VisitorKeyValue = firstNonEmpty(
			cleanLogValue(values[headerKey]),
			cleanLogValue(values[cookieKey]),
			extractCookieValue(cleanLogValue(values["http_cookie"]), cfg.VisitorKeyCookie),
		)
	}
	entry.RequestTime = parseLogFloat(values["request_time"])
	entry.UpstreamTime = parseLogFloatMax(values["upstream_response_time"])
	entry.Host = firstNonEmpty(cleanLogValue(values["host"]), cleanLogValue(values["server_name"]), extractHost(entry.URI, entry.HTTPReferer))
	if entry.RemoteAddr == "" || entry.Status == 0 || (entry.URI == "" && entry.Status < 400) {
		return entry, fmt.Errorf("日志缺少 remote_addr/status/request_uri 等必要字段")
	}
	return entry, nil
}

func parseLogTime(value string) (time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, fmt.Errorf("无法解析时间: %s", value)
	}
	formatsWithTZ := []string{
		"02/Jan/2006:15:04:05 -0700",
		time.RFC3339,
		"2006-01-02T15:04:05Z07:00",
		"2006-01-02T15:04:05Z",
		"2006-01-02T15:04:05.000Z",
	}
	for _, layout := range formatsWithTZ {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.Local(), nil
		}
	}
	formatsNoTZ := []string{
		"02/Jan/2006:15:04:05",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05",
	}
	for _, layout := range formatsNoTZ {
		if parsed, err := time.ParseInLocation(layout, value, time.Local); err == nil {
			return parsed, nil
		}
	}
	return time.Time{}, fmt.Errorf("无法解析时间: %s", value)
}

func cleanLogValue(value string) string {
	value = strings.ToValidUTF8(value, "")
	value = strings.ReplaceAll(value, "\x00", "")
	value = strings.TrimSpace(value)
	if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
		value = value[1 : len(value)-1]
	}
	if value == "-" {
		return ""
	}
	return value
}

func parseLogInt64(value string) int64 {
	value = cleanLogValue(value)
	if value == "" {
		return 0
	}
	parsed, _ := strconv.ParseInt(value, 10, 64)
	return parsed
}

func parseLogFloat(value string) float64 {
	return parseLogFloatValue(value, false)
}

func parseLogFloatMax(value any) float64 {
	return parseLogFloatValue(jsonString(value), true)
}

func parseLogFloatValue(value string, useMax bool) float64 {
	value = cleanLogValue(value)
	if value == "" {
		return 0
	}
	parts := strings.FieldsFunc(value, func(r rune) bool {
		return r == ',' || r == ':' || r == ' ' || r == '\t'
	})
	var result float64
	found := false
	for _, part := range parts {
		part = strings.Trim(cleanLogValue(part), ",:")
		if part == "" {
			continue
		}
		parsed, err := strconv.ParseFloat(part, 64)
		if err != nil {
			continue
		}
		if !useMax {
			return parsed
		}
		if !found || parsed > result {
			result = parsed
			found = true
		}
	}
	return result
}

func firstNonNil(values ...any) any {
	for _, value := range values {
		if value == nil {
			continue
		}
		if cleanLogValue(jsonString(value)) == "" {
			continue
		}
		return value
	}
	return nil
}

func jsonString(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case int:
		return strconv.Itoa(v)
	case int64:
		return strconv.FormatInt(v, 10)
	case json.Number:
		return v.String()
	default:
		return fmt.Sprint(v)
	}
}

func jsonInt(value any) int {
	parsed, _ := strconv.Atoi(cleanLogValue(jsonString(value)))
	return parsed
}

func jsonInt64(value any) int64 {
	return parseLogInt64(jsonString(value))
}

func jsonFloat(value any) float64 {
	return parseLogFloat(jsonString(value))
}

func jsonFloatMax(value any) float64 {
	return parseLogFloatMax(value)
}

func firstNonZeroInt64(values ...int64) int64 {
	for _, value := range values {
		if value != 0 {
			return value
		}
	}
	return 0
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" && value != "-" {
			return value
		}
	}
	return ""
}

func extractCookieValue(cookieHeader string, name string) string {
	cookieHeader = strings.TrimSpace(cookieHeader)
	name = strings.TrimSpace(name)
	if cookieHeader == "" || name == "" {
		return ""
	}
	parts := strings.Split(cookieHeader, ";")
	for _, part := range parts {
		pair := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(pair) != 2 {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(pair[0]), name) {
			return strings.TrimSpace(pair[1])
		}
	}
	return ""
}

func extractVisitorKeyFromJSON(raw map[string]any, headerName string, cookieName string) string {
	if len(raw) == 0 {
		return ""
	}
	headerKey := normalizeHeaderJSONKey(headerName)
	if headerKey != "" {
		if value := firstJSONValue(raw, headerKey, strings.TrimSpace(headerName)); value != "" {
			return value
		}
	}
	cookieName = strings.TrimSpace(cookieName)
	if cookieName != "" {
		cookieKey := "cookie_" + strings.ToLower(strings.ReplaceAll(cookieName, "-", "_"))
		if value := firstJSONValue(raw, cookieKey, cookieName); value != "" {
			return value
		}
		if cookieHeader := firstJSONValue(raw, "http_cookie", "cookie"); cookieHeader != "" {
			if value := extractCookieValue(cookieHeader, cookieName); value != "" {
				return value
			}
		}
	}
	return ""
}

func normalizeHeaderJSONKey(headerName string) string {
	headerName = strings.TrimSpace(headerName)
	if headerName == "" {
		return ""
	}
	normalized := strings.ToLower(strings.ReplaceAll(headerName, "-", "_"))
	if !strings.HasPrefix(normalized, "http_") {
		normalized = "http_" + normalized
	}
	return normalized
}

func firstJSONValue(raw map[string]any, keys ...string) string {
	for _, key := range keys {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		candidates := []string{key, strings.ReplaceAll(key, "-", "_"), strings.ToLower(strings.ReplaceAll(key, "-", "_"))}
		for _, candidate := range candidates {
			if value, ok := raw[candidate]; ok {
				if text := cleanLogValue(jsonString(value)); text != "" {
					return text
				}
			}
		}
	}
	return ""
}

func extractHost(uri, referer string) string {
	if referer != "" && referer != "-" {
		if parsed, err := url.Parse(referer); err == nil && parsed.Host != "" {
			return parsed.Hostname()
		}
	}
	return ""
}

func firstValidIP(values ...string) string {
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || value == "-" {
			continue
		}
		if strings.Contains(value, ",") {
			if ip := firstIPFromList(value); ip != "" {
				return ip
			}
			continue
		}
		if host, _, err := net.SplitHostPort(value); err == nil {
			value = host
		}
		trimmed := strings.Trim(value, "[]")
		if parsed := net.ParseIP(trimmed); parsed != nil {
			return trimmed
		}
	}
	return ""
}

func firstIPFromList(value string) string {
	parts := strings.Split(value, ",")
	for _, part := range parts {
		if ip := firstValidIP(part); ip != "" {
			return ip
		}
	}
	return ""
}
