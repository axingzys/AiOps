package server

import "testing"

func TestLoggingTailSessionStreamURLIsCanonical(t *testing.T) {
	clusterID := uint(20)
	sessionID := "tail-session"
	got := canonicalLoggingTailStreamURL(clusterID, sessionID)
	want := "/api/v1/plugins/kubernetes/clusters/20/logging-workbench/tail/sessions/tail-session/stream"
	if got != want {
		t.Fatalf("canonical tail stream URL = %q, want %q", got, want)
	}
}

func TestLoggingShareURLIsCanonicalAndEscaped(t *testing.T) {
	got := canonicalLoggingShareURL(20, "share +/id")
	want := "/kubernetes/logging?clusterId=20&shareId=share+%2B%2Fid"
	if got != want {
		t.Fatalf("canonical logging share URL = %q, want %q", got, want)
	}
}
