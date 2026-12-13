package asset

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestDesktopDiagnosticsBindsToOwnerAndRetainsClosedSummary(t *testing.T) {
	ctx := context.Background()
	uc, _, _ := gatewayUseCase(t)
	connection, err := uc.PrepareConnection(ctx, 11, 7, nil)
	if err != nil {
		t.Fatal(err)
	}
	if summary, err := uc.Diagnostics(ctx, 11, 7); summary != nil || err != nil {
		t.Fatalf("unmeasured session showed diagnostic values: %+v, %v", summary, err)
	}
	tunnel, err := uc.ClaimTunnel(ctx, 11, preparedTicket(t, connection))
	if err != nil {
		t.Fatal(err)
	}
	if err := uc.Connected(ctx, 11, 7); err != nil {
		t.Fatal(err)
	}
	if _, err := uc.Diagnostics(ctx, 11, 8); !errors.Is(err, ErrDesktopAccess) {
		t.Fatalf("non-owner read: %v", err)
	}
	if err := uc.RecordDiagnostics(ctx, 11, 8, DesktopDiagnosticsSample{StallMarked: true}); !errors.Is(err, ErrDesktopAccess) {
		t.Fatalf("non-owner write: %v", err)
	}
	tunnel.BrowserDiagnostics.Wrote(512, 15*time.Millisecond)
	tunnel.BrowserDiagnostics.Received(65)
	firstCount, firstMax, firstPending := 3, 105.25, int64(1024)
	secondCount, secondMax, secondPending := 1, 102.0, int64(0)
	for _, sample := range []DesktopClientMeasurements{
		{LongTaskCount: &firstCount, MaxLongTaskMS: &firstMax, RecordingPendingBytes: &firstPending},
		{LongTaskCount: &secondCount, MaxLongTaskMS: &secondMax, RecordingPendingBytes: &secondPending},
	} {
		if err := uc.RecordDiagnostics(ctx, 11, 7, DesktopDiagnosticsSample{DesktopClientMeasurements: sample, StallMarked: true}); err != nil {
			t.Fatal(err)
		}
	}
	if err := uc.Close(ctx, 11, 7, "user_closed"); err != nil {
		t.Fatal(err)
	}
	summary, err := uc.Diagnostics(ctx, 11, 7)
	if err != nil || summary == nil || summary.Browser == nil || summary.Browser.SentBytes != 512 || summary.Browser.ReceivedBytes != 65 || summary.Browser.MaxWriteMS != 15 || summary.Browser.RTTMS != nil || summary.Site != nil {
		t.Fatalf("unexpected archived transport measurements: %+v, %v", summary, err)
	}
	client := summary.Client
	if client == nil || client.LongTaskCount == nil || *client.LongTaskCount != firstCount || client.MaxLongTaskMS == nil || *client.MaxLongTaskMS != firstMax || client.RecordingPendingBytes == nil || *client.RecordingPendingBytes != secondPending || client.LastStallAt == nil {
		t.Fatalf("unexpected archived browser measurements: %+v", client)
	}
	if err := uc.RecordDiagnostics(ctx, 11, 7, DesktopDiagnosticsSample{StallMarked: true}); !errors.Is(err, ErrDesktopState) {
		t.Fatalf("closed session accepted an update: %v", err)
	}
}
