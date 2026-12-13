package agentgateway

import (
	"testing"
	"time"
)

func TestWebSocketDiagnosticsOnlyAcceptsMatchingPong(t *testing.T) {
	started := time.Now()
	diagnostics := &WebSocketLinkDiagnostics{ping: "probe", pingAt: started}
	if data, _ := diagnostics.Snapshot(); data != nil {
		t.Fatal("a pending Ping is not a measurement")
	}
	diagnostics.pong("unsolicited", started.Add(25*time.Millisecond))
	if data, _ := diagnostics.Snapshot(); data != nil {
		t.Fatal("an unrelated Pong became a measurement")
	}
	diagnostics.pong("probe", started.Add(70*time.Millisecond))
	diagnostics.pong("probe", started.Add(time.Second))
	diagnostics.Wrote(4096, 15*time.Millisecond)
	diagnostics.Wrote(2048, 6*time.Millisecond)
	diagnostics.Received(256)
	data, at := diagnostics.Snapshot()
	if data == nil || data.RTTMS == nil || *data.RTTMS != 70 || data.MaxWriteMS != 15 || data.SentBytes != 6144 || data.ReceivedBytes != 256 || at.IsZero() {
		t.Fatalf("unexpected snapshot %+v at %v", data, at)
	}
}
