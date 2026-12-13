package service

import "testing"

func TestParserServiceCombinedAllowsEmptyRequest(t *testing.T) {
	parser := NewParserService()
	entry, err := parser.parseCombinedLine(`80.82.77.33 - - [18/May/2026:11:55:49 +0800] "" 400 0 "-" "-" "-"`)
	if err != nil {
		t.Fatalf("combined parser should allow empty request 4xx access log: %v", err)
	}
	if entry.RemoteAddr != "80.82.77.33" || entry.Status != 400 || entry.Method != "" || entry.URI != "" {
		t.Fatalf("unexpected parsed entry: %+v", entry)
	}
}

func TestParserServiceCombinedToleratesDashAndUpstreamMultiValue(t *testing.T) {
	parser := NewParserService()
	entry, err := parser.parseCombinedLine(`127.0.0.1 - - [18/May/2026:12:00:00 +0800] "GET /api/users HTTP/1.1" 200 - "-" "curl/8.0" - 0.012,0.034 example.com`)
	if err != nil {
		t.Fatalf("combined parser should tolerate dash and upstream multi value: %v", err)
	}
	if entry.BodyBytesSent != 0 || entry.RequestTime != 0 || entry.UpstreamTime != 0.034 || entry.Host != "example.com" {
		t.Fatalf("unexpected parsed entry: %+v", entry)
	}
}

func TestParserServiceJSONAcceptsStringNumbers(t *testing.T) {
	parser := NewParserService()
	entry, err := parser.parseJSONLine(`{"time_local":"18/May/2026:12:00:00 +0800","remote_addr":"127.0.0.1","request":"GET / HTTP/1.1","status":"200","body_bytes_sent":"123","request_time":"0.123","upstream_response_time":"0.012,0.034","http_user_agent":"Mozilla/5.0"}`)
	if err != nil {
		t.Fatalf("json parser should accept numeric fields encoded as strings: %v", err)
	}
	if entry.Status != 200 || entry.BodyBytesSent != 123 || entry.RequestTime != 0.123 || entry.UpstreamTime != 0.034 {
		t.Fatalf("unexpected parsed JSON entry: %+v", entry)
	}
}
