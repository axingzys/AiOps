package server

import (
	"testing"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
	"github.com/ydcloud-dy/opshub/plugins/nginx/service"
)

func TestSplitCompleteLogLinesDropsPartialBoundaries(t *testing.T) {
	lines, nextOffset := splitCompleteLogLines([]byte("partial\nline1\nline2"), 100, true)
	if len(lines) != 1 {
		t.Fatalf("expected 1 complete line, got %d", len(lines))
	}
	if lines[0].Text != "line1" {
		t.Fatalf("unexpected line text: %q", lines[0].Text)
	}
	if lines[0].OffsetStart != 108 || lines[0].OffsetEnd != 114 {
		t.Fatalf("unexpected line offsets: start=%d end=%d", lines[0].OffsetStart, lines[0].OffsetEnd)
	}
	if nextOffset != 114 {
		t.Fatalf("unexpected next offset: %d", nextOffset)
	}
}

func TestSplitCompleteLogLinesKeepsOffsetBeforeIncompleteTail(t *testing.T) {
	lines, nextOffset := splitCompleteLogLines([]byte("line1\nline2\npartial"), 0, false)
	if len(lines) != 2 {
		t.Fatalf("expected 2 complete lines, got %d", len(lines))
	}
	if lines[1].Text != "line2" {
		t.Fatalf("unexpected second line text: %q", lines[1].Text)
	}
	if nextOffset != int64(len("line1\nline2\n")) {
		t.Fatalf("unexpected next offset: %d", nextOffset)
	}
}

func TestValidateRemoteLogPath(t *testing.T) {
	valid := []string{
		"/var/log/nginx/access.log",
		"/data/logs/nginx/access log.log",
		"/var/log/nginx/access.log.1",
	}
	for _, path := range valid {
		if err := validateRemoteLogPath(path); err != nil {
			t.Fatalf("expected %q to be valid: %v", path, err)
		}
	}

	invalid := []string{
		"var/log/nginx/access.log",
		"/var/log/../nginx/access.log",
		"/var/log/nginx/access.log;rm -rf /",
		"/var/log/nginx/$(whoami).log",
		"/var/log/nginx/`whoami`.log",
		"/var/log/nginx/access.log\ncat /etc/passwd",
	}
	for _, path := range invalid {
		if err := validateRemoteLogPath(path); err == nil {
			t.Fatalf("expected %q to be invalid", path)
		}
	}
}

func TestShellQuoteEscapesSingleQuote(t *testing.T) {
	got := shellQuote("/var/log/nginx/access'1.log")
	want := "'/var/log/nginx/access'\\''1.log'"
	if got != want {
		t.Fatalf("unexpected shell quote: got %q want %q", got, want)
	}
}

func TestDetermineReadStartUsesCheckpointOffset(t *testing.T) {
	checkpoint := &model.NginxCollectCheckpoint{
		FileInode:  88,
		LastOffset: 4096,
	}

	startOffset, wasRotated := determineReadStart(8192, 88, checkpoint)
	if wasRotated {
		t.Fatalf("expected unchanged inode to stay incremental")
	}
	if startOffset != checkpoint.LastOffset {
		t.Fatalf("unexpected start offset: got %d want %d", startOffset, checkpoint.LastOffset)
	}
}

func TestDetermineReadStartHandlesFirstCollectAndRotation(t *testing.T) {
	initialStart, initialRotated := determineReadStart(int64(maxInitialChunkSize)+128, 88, &model.NginxCollectCheckpoint{})
	if initialRotated {
		t.Fatalf("expected first collect to not be marked as rotation")
	}
	if initialStart != 128 {
		t.Fatalf("unexpected first collect start offset: %d", initialStart)
	}

	rotatedStart, rotated := determineReadStart(1024, 99, &model.NginxCollectCheckpoint{
		FileInode:  88,
		LastOffset: 4096,
	})
	if !rotated {
		t.Fatalf("expected inode change to be marked as rotation")
	}
	if rotatedStart != 0 {
		t.Fatalf("unexpected rotated start offset: %d", rotatedStart)
	}
}

func TestDetermineReadStartHandlesCopytruncate(t *testing.T) {
	startOffset, wasRotated := determineReadStart(1024, 88, &model.NginxCollectCheckpoint{
		FileInode:  88,
		LastOffset: 4096,
	})
	if !wasRotated {
		t.Fatalf("expected file shrink to be treated as rotation")
	}
	if startOffset != 0 {
		t.Fatalf("unexpected copytruncate start offset: %d", startOffset)
	}
}

func TestChunkDuplicateHashLookupAvoidsMySQLPlaceholderLimit(t *testing.T) {
	hashes := make([]string, duplicateHashLookupBatchSize*2+7)
	for i := range hashes {
		hashes[i] = "hash"
	}

	chunks := chunkDuplicateHashLookup(hashes)
	if len(chunks) != 3 {
		t.Fatalf("expected 3 chunks, got %d", len(chunks))
	}
	for i, chunk := range chunks {
		if len(chunk) > duplicateHashLookupBatchSize {
			t.Fatalf("chunk %d has %d hashes, limit is %d", i, len(chunk), duplicateHashLookupBatchSize)
		}
	}

	total := 0
	for _, chunk := range chunks {
		total += len(chunk)
	}
	if total != len(hashes) {
		t.Fatalf("chunked hash count = %d, want %d", total, len(hashes))
	}
}

func TestSourceCheckpointIdentity(t *testing.T) {
	hostID := uint(12)
	gotHost := sourceCheckpointIdentity(&model.NginxSource{
		ID:     3,
		Type:   model.SourceTypeHost,
		HostID: &hostID,
	})
	if gotHost != "host:12" {
		t.Fatalf("unexpected host identity: %s", gotHost)
	}

	clusterID := uint(2)
	gotK8s := sourceCheckpointIdentity(&model.NginxSource{
		ID:               9,
		Type:             model.SourceTypeK8sIngress,
		ClusterID:        &clusterID,
		Namespace:        "ingress-nginx",
		K8sPodSelector:   "app=ingress",
		K8sContainerName: "controller",
	})
	wantK8s := "k8s:2:ingress-nginx:app=ingress:controller"
	if gotK8s != wantK8s {
		t.Fatalf("unexpected k8s identity: got %q want %q", gotK8s, wantK8s)
	}
}

func TestPrepareCollectCheckpointKey(t *testing.T) {
	checkpoint := &model.NginxCollectCheckpoint{
		SourceID:       1,
		SourceIdentity: "host:12",
		FilePath:       "/var/log/nginx/access.log",
	}
	prepareCollectCheckpointKey(checkpoint)

	if got, want := checkpoint.SourceIdentityHash, sha256Hex("host:12"); got != want {
		t.Fatalf("unexpected identity hash: got %q want %q", got, want)
	}
	if got, want := checkpoint.FilePathHash, sha256Hex("/var/log/nginx/access.log"); got != want {
		t.Fatalf("unexpected file path hash: got %q want %q", got, want)
	}
	if len(checkpoint.SourceIdentityHash) != 64 || len(checkpoint.FilePathHash) != 64 {
		t.Fatalf("expected fixed sha256 hashes, got identity=%d path=%d", len(checkpoint.SourceIdentityHash), len(checkpoint.FilePathHash))
	}
}

func TestCheckpointLineHashUsesLastLine(t *testing.T) {
	lines := []rawLogLine{
		{Text: "first"},
		{Text: "last"},
	}
	if got, want := checkpointLineHash(lines), sha256Hex("last"); got != want {
		t.Fatalf("unexpected checkpoint line hash: got %q want %q", got, want)
	}
}

func TestK8sStableRawHashIgnoresPodUID(t *testing.T) {
	ts := time.Date(2026, 5, 18, 12, 0, 0, 0, time.UTC)
	line := `127.0.0.1 - - [18/May/2026:12:00:00 +0000] "GET / HTTP/1.1" 200 1 "-" "-"`
	first := k8sStableRawHash(1, "k8s://2/default/nginx-abc/controller", ts, line)
	second := k8sStableRawHash(1, "k8s://2/default/nginx-abc/controller", ts, line)
	if first == "" || first != second {
		t.Fatalf("k8s stable hash should be deterministic: %q %q", first, second)
	}
	if first == k8sStableRawHash(2, "k8s://2/default/nginx-abc/controller", ts, line) {
		t.Fatalf("k8s stable hash should keep source isolation")
	}
	if first == k8sStableRawHash(1, "k8s://2/default/nginx-other/controller", ts, line) {
		t.Fatalf("k8s stable hash should keep pod stream isolation")
	}
}

func TestClassifyRequestTypes(t *testing.T) {
	cases := []struct {
		name        string
		uri         string
		status      int
		ua          service.UAInfo
		requestType string
	}{
		{name: "api", uri: "/api/users", status: 200, requestType: "api"},
		{name: "static", uri: "/assets/app.js", status: 200, requestType: "static"},
		{name: "health", uri: "/metrics", status: 200, requestType: "healthcheck"},
		{name: "bot", uri: "/", status: 200, ua: service.UAInfo{IsBot: true, Browser: "Googlebot"}, requestType: "bot"},
		{name: "error", uri: "/missing", status: 404, requestType: "other"},
		{name: "empty bad request", uri: "", status: 400, requestType: "bad_request"},
		{name: "empty non error", uri: "", status: 200, requestType: "other"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyRequest(tc.uri, tc.status, tc.ua)
			if got.RequestType != tc.requestType {
				t.Fatalf("unexpected request type: got %q want %q", got.RequestType, tc.requestType)
			}
		})
	}
}

func TestClassifyMalformedRequestLineAsBadRequest(t *testing.T) {
	cases := []struct {
		name     string
		method   string
		uri      string
		protocol string
	}{
		{name: "http2 preface", method: "PRI", uri: "*", protocol: "HTTP/2.0"},
		{name: "connect probe", method: "CONNECT", uri: "example.com:443", protocol: "HTTP/1.1"},
		{name: "absolute uri proxy scan", method: "GET", uri: "http://example.com/.env", protocol: "HTTP/1.1"},
		{name: "invalid protocol bytes removed", method: "GET", uri: "/", protocol: string([]byte{'H', 'T', 'T', 'P', '/', '1', '.', '1', 0xc2})},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyRequestLine(tc.method, tc.uri, tc.protocol, 400, service.UAInfo{})
			if got.RequestType != "bad_request" {
				t.Fatalf("unexpected request type: got %q want bad_request", got.RequestType)
			}
		})
	}
}

func TestTruncateStringNormalizesInvalidUTF8(t *testing.T) {
	raw := "HTTP/1.1" + string([]byte{0xc2})
	got := truncateString(raw, 50)
	if !utf8.ValidString(got) {
		t.Fatalf("expected valid utf8 after truncation, got %q", got)
	}
	if got != "HTTP/1.1" {
		t.Fatalf("unexpected sanitized protocol: %q", got)
	}

	got = truncateString("请求路径", 7)
	if !utf8.ValidString(got) {
		t.Fatalf("multi-byte truncation produced invalid utf8: %q", got)
	}
}

func TestCollectTaskPayloadComputesProgressAndDuration(t *testing.T) {
	startedAt := time.Now().Add(-5 * time.Second)
	finishedAt := startedAt.Add(2 * time.Second)
	payload := collectTaskPayload(model.NginxCollectBatch{
		ID:           7,
		SourceID:     3,
		Status:       collectBatchStatusWarning,
		LineTotal:    10,
		LineParsed:   7,
		LineFailed:   3,
		StartedAt:    startedAt,
		FinishedAt:   &finishedAt,
		ErrorMessage: "部分解析失败",
	}, "edge-nginx")

	if payload["sourceName"] != "edge-nginx" {
		t.Fatalf("unexpected source name: %v", payload["sourceName"])
	}
	if payload["progress"] != 100.0 {
		t.Fatalf("unexpected progress: %v", payload["progress"])
	}
	if payload["durationSeconds"] != int64(2) {
		t.Fatalf("unexpected duration: %v", payload["durationSeconds"])
	}
}

func TestRegisterRoutesIncludesSessionRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()

	RegisterRoutes(router.Group("/api/v1/plugins"), nil)

	routes := router.Routes()
	want := map[string]bool{
		"GET /api/v1/plugins/nginx/sessions/summary":               false,
		"GET /api/v1/plugins/nginx/sessions":                       false,
		"GET /api/v1/plugins/nginx/sessions/:id":                   false,
		"GET /api/v1/plugins/nginx/sessions/:id/path":              false,
		"POST /api/v1/plugins/nginx/sessions/rebuild":              false,
		"GET /api/v1/plugins/nginx/sessions/rebuild/jobs":          false,
		"GET /api/v1/plugins/nginx/sessions/rebuild/jobs/:id":      false,
		"POST /api/v1/plugins/nginx/cleanup/retention":             false,
		"GET /api/v1/plugins/nginx/cleanup/tasks":                  false,
		"POST /api/v1/plugins/nginx/sources/:id/backfill":          false,
		"GET /api/v1/plugins/nginx/parser/configs":                 false,
		"POST /api/v1/plugins/nginx/parser/configs":                false,
		"PUT /api/v1/plugins/nginx/parser/configs/:id":             false,
		"POST /api/v1/plugins/nginx/parser/configs/:id/test":       false,
		"POST /api/v1/plugins/nginx/parser/configs/:id/enable":     false,
		"GET /api/v1/plugins/nginx/access-logs/export":             false,
		"GET /api/v1/plugins/nginx/access-logs/exports":            false,
		"GET /api/v1/plugins/nginx/alert-rules":                    false,
		"POST /api/v1/plugins/nginx/alert-rules":                   false,
		"POST /api/v1/plugins/nginx/alert-rules/:id/evaluate":      false,
		"GET /api/v1/plugins/nginx/reports/subscriptions":          false,
		"POST /api/v1/plugins/nginx/reports/subscriptions":         false,
		"POST /api/v1/plugins/nginx/reports/subscriptions/:id/run": false,
		"GET /api/v1/plugins/nginx/reports/tasks":                  false,
	}
	for _, route := range routes {
		key := route.Method + " " + route.Path
		if _, ok := want[key]; ok {
			want[key] = true
		}
	}
	for route, found := range want {
		if !found {
			t.Fatalf("session route not registered: %s", route)
		}
	}
}

func TestParseCombinedLogLineAllowsEmptyRequest(t *testing.T) {
	line := `80.82.77.33 - - [18/May/2026:11:55:49 +0800] "" 400 0 "-" "-" "-"`
	entry, err := parseNginxLogLine(line, "combined")
	if err != nil {
		t.Fatalf("empty request should be parsed as malformed 4xx access log: %v", err)
	}
	if entry.RemoteAddr != "80.82.77.33" || entry.Status != 400 || entry.BodyBytesSent != 0 {
		t.Fatalf("unexpected parsed entry: %+v", entry)
	}
	if entry.Request != "" || entry.Method != "" || entry.URI != "" || entry.Protocol != "" {
		t.Fatalf("empty request should not be expanded into request parts: %+v", entry)
	}

	classification := classifyRequest(entry.URI, entry.Status, service.UAInfo{})
	if classification.RequestType != "bad_request" {
		t.Fatalf("empty 4xx request should be classified as bad_request, got %q", classification.RequestType)
	}
}

func TestParseCombinedLogLineToleratesDashAndUpstreamMultiValue(t *testing.T) {
	line := `127.0.0.1 - - [18/May/2026:12:00:00 +0800] "GET /api/users HTTP/1.1" 200 - "-" "curl/8.0" - 0.012,0.034 example.com`
	entry, err := parseNginxLogLine(line, "combined")
	if err != nil {
		t.Fatalf("combined parser should tolerate dash bytes/timing and upstream multi value: %v", err)
	}
	if entry.BodyBytesSent != 0 || entry.RequestTime != 0 {
		t.Fatalf("dash body bytes/request time should parse as zero: %+v", entry)
	}
	if entry.UpstreamTime != 0.034 {
		t.Fatalf("upstream multi value should use max value, got %v", entry.UpstreamTime)
	}
	if entry.Host != "example.com" {
		t.Fatalf("expected optional host to be parsed, got %q", entry.Host)
	}
}

func TestParseCombinedLogLineDetectsHostBeforeRequestTime(t *testing.T) {
	line := `127.0.0.1 - - [18/May/2026:12:00:00 +0800] "GET /docs HTTP/1.1" 200 123 "-" "Mozilla/5.0" example.com 0.132`
	entry, err := parseNginxLogLine(line, "combined")
	if err != nil {
		t.Fatalf("combined parser should support host before request_time: %v", err)
	}
	if entry.Host != "example.com" || entry.RequestTime != 0.132 {
		t.Fatalf("unexpected optional host/request_time fields: %+v", entry)
	}
}

func TestParseJSONLogEntryAcceptsStringNumbers(t *testing.T) {
	line := `{"time_local":"18/May/2026:12:00:00 +0800","remote_addr":"127.0.0.1","request":"GET / HTTP/1.1","status":"200","body_bytes_sent":"123","request_time":"0.123","upstream_response_time":"0.012,0.034","http_user_agent":"Mozilla/5.0"}`
	entry, err := parseNginxLogLine(line, "json")
	if err != nil {
		t.Fatalf("json parser should accept numeric fields encoded as strings: %v", err)
	}
	if entry.Status != 200 || entry.BodyBytesSent != 123 || entry.RequestTime != 0.123 || entry.UpstreamTime != 0.034 {
		t.Fatalf("unexpected parsed JSON entry: %+v", entry)
	}
}

func TestParseCustomLogFormatLine(t *testing.T) {
	source := &model.NginxSource{
		LogFormat:       string(model.LogFormatCustom),
		LogFormatConfig: `log_format main '$remote_addr - $remote_user [$time_local] "$request" $status $body_bytes_sent "$http_referer" "$http_user_agent" $request_time "$host"';`,
	}
	line := `127.0.0.1 - - [10/May/2026:13:45:22 +0800] "GET /docs HTTP/1.1" 200 123 "-" "Mozilla/5.0" 0.132 "example.com"`
	entry, err := parseNginxLogLineForSource(line, source)
	if err != nil {
		t.Fatalf("custom parser failed: %v", err)
	}
	if entry.RemoteAddr != "127.0.0.1" || entry.Method != "GET" || entry.URI != "/docs" || entry.Status != 200 {
		t.Fatalf("unexpected parsed entry: %+v", entry)
	}
	if entry.RequestTime != 0.132 || entry.Host != "example.com" {
		t.Fatalf("unexpected timing or host: request_time=%v host=%q", entry.RequestTime, entry.Host)
	}
}

func TestParseCustomLogFormatLineAllowsEmptyRequestFor4xx(t *testing.T) {
	source := &model.NginxSource{
		LogFormat:       string(model.LogFormatCustom),
		LogFormatConfig: `log_format main '$remote_addr - $remote_user [$time_local] "$request" $status $body_bytes_sent "$http_referer" "$http_user_agent"';`,
	}
	line := `80.82.77.33 - - [18/May/2026:11:55:49 +0800] "" 400 0 "-" "-"`
	entry, err := parseNginxLogLineForSource(line, source)
	if err != nil {
		t.Fatalf("custom parser should allow empty request for 4xx malformed logs: %v", err)
	}
	if entry.RemoteAddr != "80.82.77.33" || entry.Status != 400 || entry.Request != "" || entry.URI != "" {
		t.Fatalf("unexpected parsed entry: %+v", entry)
	}
}

func TestComputeNextReportRun(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 5, 16, 10, 0, 0, 0, loc)
	daily := computeNextReportRun("daily", "09:00", now)
	if daily == nil || !daily.Equal(time.Date(2026, 5, 17, 9, 0, 0, 0, loc)) {
		t.Fatalf("unexpected daily next run: %v", daily)
	}
	weekly := computeNextReportRun("weekly", "09:00", now)
	if weekly == nil || !weekly.Equal(time.Date(2026, 5, 18, 9, 0, 0, 0, loc)) {
		t.Fatalf("unexpected weekly next run: %v", weekly)
	}
	monthly := computeNextReportRun("monthly", "09:00", now)
	if monthly == nil || !monthly.Equal(time.Date(2026, 6, 1, 9, 0, 0, 0, loc)) {
		t.Fatalf("unexpected monthly next run: %v", monthly)
	}
}

func TestSessionHelpers(t *testing.T) {
	source := &model.NginxSource{ID: 8, SessionTimeoutMinutes: 0}
	if got := sessionTimeoutMinutes(source); got != defaultSessionTimeoutMinutes {
		t.Fatalf("unexpected default timeout: %d", got)
	}

	hashA := buildVisitorKeyHash(8, defaultVisitorKeyStrategy, "1.1.1.1", "Mozilla", "", 1, 1)
	hashB := buildVisitorKeyHash(8, defaultVisitorKeyStrategy, "1.1.1.1", "Mozilla", "", 1, 1)
	if hashA != hashB || len(hashA) != 64 {
		t.Fatalf("visitor hash should be stable sha256, got %q and %q", hashA, hashB)
	}

	sessionKey := buildSessionKey(8, hashA, time.Unix(100, 0), 12)
	if sessionKey == "" || len(sessionKey) > 80 {
		t.Fatalf("invalid session key: %q", sessionKey)
	}

	if shouldTrackSessionFact(&model.NginxFactAccessLog{IsHealthCheck: true}) {
		t.Fatalf("healthcheck request should not be tracked as a session")
	}
	if !shouldTrackSessionFact(&model.NginxFactAccessLog{IsPV: true, RequestType: "page", Status: 200}) {
		t.Fatalf("page request should be tracked as a session")
	}
}

func TestSessionTrackingOnlyConsumesCleanPV(t *testing.T) {
	cases := []struct {
		name string
		fact model.NginxFactAccessLog
		want bool
	}{
		{name: "clean page", fact: model.NginxFactAccessLog{IsPV: true, RequestType: "page", Status: 200}, want: true},
		{name: "bad request", fact: model.NginxFactAccessLog{RequestType: "bad_request", Status: 400}, want: false},
		{name: "api", fact: model.NginxFactAccessLog{IsPV: true, RequestType: "api", IsAPIRequest: true, Status: 200}, want: false},
		{name: "static", fact: model.NginxFactAccessLog{IsPV: true, RequestType: "static", IsStaticAsset: true, Status: 200}, want: false},
		{name: "bot", fact: model.NginxFactAccessLog{IsPV: true, RequestType: "bot", IsBot: true, Status: 200}, want: false},
		{name: "4xx page", fact: model.NginxFactAccessLog{IsPV: true, RequestType: "page", Status: 404}, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldTrackSessionFact(&tc.fact); got != tc.want {
				t.Fatalf("unexpected session inclusion: got %v want %v", got, tc.want)
			}
		})
	}
}

func TestStatScopeHelpersSeparatePVAndSecurity(t *testing.T) {
	if !includeAccessLogInPV(model.NginxAccessLog{URI: "/", Status: 200, RequestType: "page"}) {
		t.Fatalf("clean page access log should be included in PV")
	}
	if includeAccessLogInPV(model.NginxAccessLog{URI: "", Status: 400, RequestType: "bad_request"}) {
		t.Fatalf("bad request should not be included in PV")
	}
	if !includeFactInSecurityStats(&model.NginxFactAccessLog{RequestType: "bad_request", Status: 400}) {
		t.Fatalf("bad request should be included in security stats")
	}
	if includeFactInSecurityStats(&model.NginxFactAccessLog{RequestType: "page", Status: 200}) {
		t.Fatalf("normal page should not be included in security stats")
	}
	if !includeFactInErrorStats(&model.NginxFactAccessLog{RequestType: "page", Status: 500}) {
		t.Fatalf("5xx request should be included in error stats")
	}
	if got := securityEventTypeForAccessLog(model.NginxAccessLog{RequestType: "bad_request", Status: 400}); got != "empty_request" {
		t.Fatalf("empty bad request should be classified, got %q", got)
	}
	if got := securityEventTypeForAccessLog(model.NginxAccessLog{Method: "CONNECT", URI: "example.com:443", Status: 400}); got != "connect_tunnel_probe" {
		t.Fatalf("CONNECT should be classified as tunnel probe, got %q", got)
	}
}

func TestResolveRealClientIPUsesTrustedProxyChain(t *testing.T) {
	source := &model.NginxSource{
		RealIPEnabled:        true,
		RealIPHeaderPriority: "X-Forwarded-For, remote_addr",
		RealIPXFFMode:        "first_untrusted",
		TrustedProxyCIDRs:    "10.0.0.0/8, 172.16.0.0/12",
	}
	entry := NginxLogEntry{
		RemoteAddr:    "10.0.0.12",
		XForwardedFor: "203.0.113.9, 172.16.1.10, 10.0.0.12",
	}

	ip, sourceName := resolveRealClientIP(source, entry)
	if ip != "203.0.113.9" {
		t.Fatalf("expected first untrusted client ip, got %q", ip)
	}
	if sourceName != "X-Forwarded-For" {
		t.Fatalf("unexpected real ip source: %q", sourceName)
	}
}

func TestResolveRealClientIPHeaderPriority(t *testing.T) {
	source := &model.NginxSource{
		RealIPEnabled:        true,
		RealIPHeaderPriority: "CF-Connecting-IP, X-Real-IP, remote_addr",
	}
	entry := NginxLogEntry{
		RemoteAddr:     "10.0.0.12",
		XRealIP:        "198.51.100.8",
		CFConnectingIP: "203.0.113.18",
		XForwardedFor:  "198.51.100.8",
	}

	ip, sourceName := resolveRealClientIP(source, entry)
	if ip != "203.0.113.18" || sourceName != "CF-Connecting-IP" {
		t.Fatalf("expected CF header to win, got ip=%q source=%q", ip, sourceName)
	}
}

func TestPrivacyMasking(t *testing.T) {
	if got := maskIPAddress("192.168.1.123"); got != "192.168.1.*" {
		t.Fatalf("unexpected masked ipv4: %q", got)
	}

	keys := sensitiveQueryKeySet("")
	got := maskSensitiveURL("/callback?token=abc&code=123&ok=1", keys)
	want := "/callback?token=******&code=******&ok=1"
	if got != want {
		t.Fatalf("unexpected masked url: got %q want %q", got, want)
	}
}
