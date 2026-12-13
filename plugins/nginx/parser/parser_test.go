package parser

import (
	"encoding/json"
	"os"
	"testing"
	"unicode/utf8"
)

type goldenCase struct {
	Name       string      `json:"name"`
	Format     string      `json:"format"`
	FormatText string      `json:"formatText"`
	Line       string      `json:"line"`
	Want       goldenEntry `json:"want"`
}

type goldenEntry struct {
	RemoteAddr      string  `json:"remoteAddr"`
	Status          int     `json:"status"`
	BodyBytesSent   int64   `json:"bodyBytesSent"`
	Method          string  `json:"method"`
	URI             string  `json:"uri"`
	HTTPReferer     string  `json:"httpReferer"`
	HTTPUserAgent   string  `json:"httpUserAgent"`
	RequestTime     float64 `json:"requestTime"`
	UpstreamTime    float64 `json:"upstreamTime"`
	Host            string  `json:"host"`
	XForwardedFor   string  `json:"xForwardedFor"`
	CFConnectingIP  string  `json:"cfConnectingIp"`
	VisitorKeyValue string  `json:"visitorKeyValue"`
}

func TestGoldenCases(t *testing.T) {
	data, err := os.ReadFile("testdata/golden_cases.json")
	if err != nil {
		t.Fatalf("read golden cases: %v", err)
	}
	var cases []goldenCase
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatalf("decode golden cases: %v", err)
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			got, err := ParseLine(tc.Line, Config{Format: tc.Format, FormatText: tc.FormatText})
			if err != nil {
				t.Fatalf("parse failed: %v", err)
			}
			assertGoldenEntry(t, got, tc.Want)
		})
	}
}

func TestParserDoesNotPanicOnArbitraryInput(t *testing.T) {
	inputs := []string{
		"",
		"not nginx",
		"127.0.0.1 - - [bad time] \"GET / HTTP/1.1\" 200 1 \"-\" \"-\"",
		"127.0.0.1 - - [18/May/2026:12:00:00 +0800] \"unterminated 200 1 \"-\" \"-\"",
	}
	for _, input := range inputs {
		_, _ = ParseLine(input, Config{Format: "combined"})
	}
}

func TestParseCombinedLineNormalizesInvalidRequestBytes(t *testing.T) {
	line := "213.209.159.186 - - [18/May/2026:22:56:01 +0800] \"GET / HTTP/1.1" + string([]byte{0xc2}) + "\" 400 157 \"-\" \"-\""
	entry, err := ParseLine(line, Config{Format: "combined"})
	if err != nil {
		t.Fatalf("parse failed: %v", err)
	}
	if !utf8.ValidString(entry.Protocol) {
		t.Fatalf("protocol should be valid UTF-8, got %q", entry.Protocol)
	}
	if entry.Protocol != "HTTP/1.1" {
		t.Fatalf("unexpected protocol after normalization: %q", entry.Protocol)
	}
}

func TestParseCombinedLineOptionalHostBeforeTiming(t *testing.T) {
	line := `127.0.0.1 - - [18/May/2026:12:00:00 +0800] "GET /docs HTTP/1.1" 200 123 "-" "Mozilla/5.0" example.com 0.132 0.012,0.034`
	entry, err := ParseLine(line, Config{Format: "combined"})
	if err != nil {
		t.Fatalf("parse failed: %v", err)
	}
	if entry.Host != "example.com" || entry.RequestTime != 0.132 || entry.UpstreamTime != 0.034 {
		t.Fatalf("unexpected optional fields: host=%q request_time=%v upstream_time=%v", entry.Host, entry.RequestTime, entry.UpstreamTime)
	}
}

func TestParseCombinedLineOptionalTimingBeforeHost(t *testing.T) {
	line := `127.0.0.1 - - [18/May/2026:12:00:00 +0800] "GET /docs HTTP/1.1" 200 123 "-" "Mozilla/5.0" 0.132 0.012 : 0.034 example.com`
	entry, err := ParseLine(line, Config{Format: "combined"})
	if err != nil {
		t.Fatalf("parse failed: %v", err)
	}
	if entry.Host != "example.com" || entry.RequestTime != 0.132 || entry.UpstreamTime != 0.034 {
		t.Fatalf("unexpected optional fields: host=%q request_time=%v upstream_time=%v", entry.Host, entry.RequestTime, entry.UpstreamTime)
	}
}

func TestParseJSONLineWithMappingAndVisitorKey(t *testing.T) {
	line := `{"ts":"2026-05-18T12:00:00+08:00","client":{"ip":"203.0.113.10"},"url":"/docs","code":"200","bytes":"42","ua":"Mozilla/5.0","headers":{"x-visitor-id":"visitor-9"}}`
	entry, err := ParseLine(line, Config{
		Format:           "json",
		JSONMapping:      `{"time":"ts","remote_addr":"client.ip","request_uri":"url","status":"code","body_bytes_sent":"bytes","http_user_agent":"ua","visitor_key":"headers.x-visitor-id"}`,
		VisitorKeyHeader: "X-Visitor-ID",
	})
	if err != nil {
		t.Fatalf("parse mapped json failed: %v", err)
	}
	if entry.RemoteAddr != "203.0.113.10" || entry.URI != "/docs" || entry.Status != 200 || entry.BodyBytesSent != 42 {
		t.Fatalf("unexpected mapped entry: %+v", entry)
	}
	if entry.VisitorKeyValue != "visitor-9" {
		t.Fatalf("visitor key mismatch: %q", entry.VisitorKeyValue)
	}
}

func TestParseJSONLineMappingSupportsArrays(t *testing.T) {
	line := `{"ts":"2026-05-18T12:00:00+08:00","client":{"ips":["198.51.100.1","203.0.113.10"]},"req":{"parts":["GET","/aliyun","HTTP/1.1"]},"status":"200","bytes":"42"}`
	entry, err := ParseLine(line, Config{
		Format:      "json",
		JSONMapping: `{"time":"ts","remote_addr":"client.ips[1]","request_method":"req.parts[0]","request_uri":"req.parts[1]","server_protocol":"req.parts[2]","status":"status","body_bytes_sent":"bytes"}`,
	})
	if err != nil {
		t.Fatalf("parse mapped array json failed: %v", err)
	}
	if entry.RemoteAddr != "203.0.113.10" || entry.Method != "GET" || entry.URI != "/aliyun" || entry.Protocol != "HTTP/1.1" {
		t.Fatalf("unexpected mapped array entry: %+v", entry)
	}
}

func TestParseJSONLineMappingTransformsValues(t *testing.T) {
	line := `{"ts":"2026-05-18T12:00:00+08:00","client":{"ips":["198.51.100.1","203.0.113.10"]},"duration_ms":"123","upstream":{"times":[12,34]},"req":{"method":"GET","uri":"/metrics","protocol":"HTTP/1.1"},"status":"200","bytes":"42"}`
	entry, err := ParseLine(line, Config{
		Format:      "json",
		JSONMapping: `{"time":"ts","remote_addr":"client.ips|last|string","request_method":"req.method|string","request_uri":"req.uri|string","server_protocol":"req.protocol|string","status":"status|int","body_bytes_sent":"bytes|int64","request_time":"duration_ms|ms","upstream_response_time":"upstream.times|join:,|ms"}`,
	})
	if err != nil {
		t.Fatalf("parse transformed mapped json failed: %v", err)
	}
	if entry.RemoteAddr != "203.0.113.10" || entry.Status != 200 || entry.BodyBytesSent != 42 {
		t.Fatalf("unexpected transformed entry: %+v", entry)
	}
	if entry.RequestTime != 0.123 || entry.UpstreamTime != 0.034 {
		t.Fatalf("unexpected transformed timings: request=%v upstream=%v", entry.RequestTime, entry.UpstreamTime)
	}
}

func TestParseCustomLineAllowsRepeatedVariables(t *testing.T) {
	formatText := `log_format main '$remote_addr [$time_local] "$request" $status $body_bytes_sent "$request" "$http_user_agent"';`
	line := `127.0.0.1 [18/May/2026:12:00:00 +0800] "GET / HTTP/1.1" 200 12 "GET /duplicate HTTP/1.1" "Mozilla/5.0"`
	entry, err := ParseLine(line, Config{Format: "custom", FormatText: formatText})
	if err != nil {
		t.Fatalf("parse custom with repeated variables failed: %v", err)
	}
	if entry.Request != "GET / HTTP/1.1" || entry.URI != "/" {
		t.Fatalf("first request value should be preserved, got %+v", entry)
	}
}

func FuzzParseLine(f *testing.F) {
	seeds := []struct {
		line   string
		format string
	}{
		{`127.0.0.1 - - [18/May/2026:12:00:00 +0800] "GET / HTTP/1.1" 200 123 "-" "Mozilla/5.0"`, "combined"},
		{`80.82.77.33 - - [18/May/2026:11:55:49 +0800] "" 400 0 "-" "-" "-"`, "combined"},
		{`{"remote_addr":"127.0.0.1","request":"GET / HTTP/1.1","status":200}`, "json"},
		{"", "combined"},
		{"not nginx", "combined"},
	}
	for _, seed := range seeds {
		f.Add(seed.line, seed.format)
	}
	f.Fuzz(func(t *testing.T, line string, format string) {
		switch format {
		case "combined", "json":
		default:
			format = "combined"
		}
		_, _ = ParseLine(line, Config{Format: format})
	})
}

func assertGoldenEntry(t *testing.T, got Entry, want goldenEntry) {
	t.Helper()
	if got.RemoteAddr != want.RemoteAddr {
		t.Fatalf("remoteAddr mismatch: got %q want %q", got.RemoteAddr, want.RemoteAddr)
	}
	if got.Status != want.Status {
		t.Fatalf("status mismatch: got %d want %d", got.Status, want.Status)
	}
	if got.BodyBytesSent != want.BodyBytesSent {
		t.Fatalf("bodyBytesSent mismatch: got %d want %d", got.BodyBytesSent, want.BodyBytesSent)
	}
	if got.Method != want.Method {
		t.Fatalf("method mismatch: got %q want %q", got.Method, want.Method)
	}
	if got.URI != want.URI {
		t.Fatalf("uri mismatch: got %q want %q", got.URI, want.URI)
	}
	if got.HTTPReferer != want.HTTPReferer {
		t.Fatalf("referer mismatch: got %q want %q", got.HTTPReferer, want.HTTPReferer)
	}
	if got.HTTPUserAgent != want.HTTPUserAgent {
		t.Fatalf("userAgent mismatch: got %q want %q", got.HTTPUserAgent, want.HTTPUserAgent)
	}
	if got.RequestTime != want.RequestTime {
		t.Fatalf("requestTime mismatch: got %v want %v", got.RequestTime, want.RequestTime)
	}
	if got.UpstreamTime != want.UpstreamTime {
		t.Fatalf("upstreamTime mismatch: got %v want %v", got.UpstreamTime, want.UpstreamTime)
	}
	if got.Host != want.Host {
		t.Fatalf("host mismatch: got %q want %q", got.Host, want.Host)
	}
	if got.XForwardedFor != want.XForwardedFor {
		t.Fatalf("xForwardedFor mismatch: got %q want %q", got.XForwardedFor, want.XForwardedFor)
	}
	if got.CFConnectingIP != want.CFConnectingIP {
		t.Fatalf("cfConnectingIp mismatch: got %q want %q", got.CFConnectingIP, want.CFConnectingIP)
	}
	if got.VisitorKeyValue != want.VisitorKeyValue {
		t.Fatalf("visitorKeyValue mismatch: got %q want %q", got.VisitorKeyValue, want.VisitorKeyValue)
	}
}
