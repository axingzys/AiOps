package asset

import (
	"context"
	"sync"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
	"github.com/ydcloud-dy/opshub/pkg/logger"
	"go.uber.org/zap"
)

type DesktopClientMeasurements struct {
	LongTaskCount            *int     `json:"longTaskCount,omitempty" binding:"omitempty,gte=0,lte=10000000"`
	MaxLongTaskMS            *float64 `json:"maxLongTaskMs,omitempty" binding:"omitempty,gte=0,lte=600000"`
	RecordingUploads         *int     `json:"recordingUploads,omitempty" binding:"omitempty,gte=0,lte=10000000"`
	MaxRecordingUploadMS     *float64 `json:"maxRecordingUploadMs,omitempty" binding:"omitempty,gte=0,lte=600000"`
	RecordingQueuedChunks    *int     `json:"recordingQueuedChunks,omitempty" binding:"omitempty,gte=0,lte=1000000"`
	MaxRecordingQueuedChunks *int     `json:"maxRecordingQueuedChunks,omitempty" binding:"omitempty,gte=0,lte=1000000"`
	RecordingPendingBytes    *int64   `json:"recordingPendingBytes,omitempty" binding:"omitempty,gte=0,lte=134217728"`
}

type DesktopDiagnosticsSample struct {
	DesktopClientMeasurements
	StallMarked bool `json:"stallMarked"`
}

type DesktopClientDiagnostics struct {
	DesktopClientMeasurements
	LastStallAt *time.Time `json:"lastStallAt,omitempty"`
}

type DesktopDiagnostics struct {
	Browser   *agentgateway.WebSocketLinkSnapshot `json:"browser,omitempty"`
	Site      *agentgateway.WebSocketLinkSnapshot `json:"site,omitempty"`
	Client    *DesktopClientDiagnostics           `json:"client,omitempty"`
	UpdatedAt time.Time                           `json:"updatedAt"`
}

type desktopDiagnostics struct {
	browser agentgateway.WebSocketLinkDiagnostics
	site    *agentgateway.WebSocketLinkDiagnostics

	mu              sync.Mutex
	client          DesktopClientDiagnostics
	clientUpdatedAt time.Time
}

func (d *desktopDiagnostics) snapshot() *DesktopDiagnostics {
	browser, browserAt := d.browser.Snapshot()
	site, siteAt := d.site.Snapshot()
	result := &DesktopDiagnostics{Browser: browser, Site: site, UpdatedAt: browserAt}
	if siteAt.After(result.UpdatedAt) {
		result.UpdatedAt = siteAt
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.clientUpdatedAt.IsZero() {
		client := d.client
		result.Client = &client
		if d.clientUpdatedAt.After(result.UpdatedAt) {
			result.UpdatedAt = d.clientUpdatedAt
		}
	}
	if result.UpdatedAt.IsZero() {
		return nil
	}
	return result
}

func retainDesktopMaximum[T int | float64](previous, sample *T) *T {
	if sample != nil && (previous == nil || *sample > *previous) {
		return sample
	}
	return previous
}

func (d *desktopDiagnostics) record(sample DesktopDiagnosticsSample, now time.Time) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	client := &d.client
	metrics := sample.DesktopClientMeasurements
	if metrics != (DesktopClientMeasurements{}) {
		client.LongTaskCount = retainDesktopMaximum(client.LongTaskCount, metrics.LongTaskCount)
		client.MaxLongTaskMS = retainDesktopMaximum(client.MaxLongTaskMS, metrics.MaxLongTaskMS)
		client.RecordingUploads = retainDesktopMaximum(client.RecordingUploads, metrics.RecordingUploads)
		client.MaxRecordingUploadMS = retainDesktopMaximum(client.MaxRecordingUploadMS, metrics.MaxRecordingUploadMS)
		client.MaxRecordingQueuedChunks = retainDesktopMaximum(client.MaxRecordingQueuedChunks, metrics.MaxRecordingQueuedChunks)
		if metrics.RecordingQueuedChunks != nil {
			client.RecordingQueuedChunks = metrics.RecordingQueuedChunks
		}
		if metrics.RecordingPendingBytes != nil {
			client.RecordingPendingBytes = metrics.RecordingPendingBytes
		}
		d.clientUpdatedAt = now
	}
	if sample.StallMarked && (client.LastStallAt == nil || now.Sub(*client.LastStallAt) >= 5*time.Second) {
		client.LastStallAt = &now
		d.clientUpdatedAt = now
		return true
	}
	return false
}

// Cache recent closed sessions for the desktop UI. The structured summary log
// remains the historical source after eviction or a backend restart.
type desktopDiagnosticsArchive struct {
	mu      sync.Mutex
	next    int
	entries [128]struct {
		id      uint
		closed  time.Time
		summary *DesktopDiagnostics
	}
}

func (a *desktopDiagnosticsArchive) remember(id uint, summary *DesktopDiagnostics) {
	a.mu.Lock()
	defer a.mu.Unlock()
	entry := &a.entries[a.next]
	entry.id, entry.closed, entry.summary = id, time.Now(), summary
	a.next = (a.next + 1) % len(a.entries)
}

func (a *desktopDiagnosticsArchive) find(id uint) *DesktopDiagnostics {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, entry := range a.entries {
		if entry.id == id && time.Since(entry.closed) < 30*time.Minute {
			return entry.summary
		}
	}
	return nil
}

func (uc *DesktopSessionUseCase) Diagnostics(ctx context.Context, id, userID uint) (*DesktopDiagnostics, error) {
	mu := uc.sessionLock(id)
	mu.Lock()
	defer mu.Unlock()
	session, err := uc.sessionRepo.GetByID(ctx, id)
	if err != nil || userID == 0 || session.UserID != userID {
		return nil, ErrDesktopAccess
	}
	if value, ok := uc.runtimes.Load(id); ok {
		return value.(*desktopRuntime).diagnostics.snapshot(), nil
	}
	return uc.diagnosticsArchive.find(id), nil
}

func (uc *DesktopSessionUseCase) RecordDiagnostics(ctx context.Context, id, userID uint, sample DesktopDiagnosticsSample) error {
	mu := uc.sessionLock(id)
	mu.Lock()
	defer mu.Unlock()
	session, err := uc.sessionRepo.GetByID(ctx, id)
	if err != nil || userID == 0 || session.UserID != userID {
		return ErrDesktopAccess
	}
	value, ok := uc.runtimes.Load(id)
	if !ok || session.Status != "active" {
		return ErrDesktopState
	}
	diagnostics := &value.(*desktopRuntime).diagnostics
	if diagnostics.record(sample, time.Now()) {
		logDesktopDiagnostics("desktop_diagnostics_stall", session, diagnostics.snapshot())
	}
	return nil
}

func logDesktopDiagnostics(event string, session *DesktopSession, summary *DesktopDiagnostics) {
	if logger.Log == nil {
		return
	}
	logger.Info(event, zap.Uint("sessionId", session.ID), zap.Uint("hostId", session.HostID),
		zap.String("connectionMode", session.ConnectionMode), zap.String("resolution", session.Resolution),
		zap.Any("diagnostics", summary))
}
