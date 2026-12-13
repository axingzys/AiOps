package asset

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"
)

const desktopRecordingCloseGrace = 2 * time.Minute

// A brief close grace permits the recorder's final dataavailable chunk to
// finish after the remote socket disconnects. It does not reopen file access.
func (uc *DesktopSessionUseCase) recordingSession(ctx context.Context, id, userID uint) (*DesktopSession, error) {
	session, err := uc.sessionRepo.GetByID(ctx, id)
	if err != nil || userID == 0 || session.UserID != userID {
		return nil, ErrDesktopAccess
	}
	if session.Provider != "ironrdp" || session.RecordingPath == "" || session.StartedAt == nil {
		return nil, fmt.Errorf("此会话未启用浏览器录像")
	}
	if session.Status != "active" && (session.EndedAt == nil || time.Since(*session.EndedAt) > desktopRecordingCloseGrace) {
		return nil, ErrDesktopState
	}
	if err := uc.validateRecordingPath(session); err != nil {
		return nil, err
	}
	expected, err := filepath.Abs(filepath.Join(uc.cfg.RecordingPath, session.SessionUUID+".webm"))
	if err != nil || expected != session.RecordingPath {
		return nil, fmt.Errorf("录像会话路径不匹配")
	}
	return session, nil
}

func (uc *DesktopSessionUseCase) AppendRecording(ctx context.Context, id, userID uint, seq int, body io.Reader) (*RecordingMetadata, error) {
	// Read the bounded HTTP payload outside the lifecycle lock so a slow sender
	// cannot prevent permission revocation or closing the remote desktop.
	if _, err := uc.recordingSession(ctx, id, userID); err != nil {
		return nil, err
	}
	chunk, err := io.ReadAll(io.LimitReader(body, DesktopRecordingMaxChunkBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(chunk)) > DesktopRecordingMaxChunkBytes {
		return nil, ErrDesktopRecordingTooLarge
	}

	mu := uc.sessionLock(id)
	mu.Lock()
	defer mu.Unlock()
	session, err := uc.recordingSession(ctx, id, userID)
	if err != nil {
		return nil, err
	}
	return uc.recordings.Append(session.RecordingPath, seq, bytes.NewReader(chunk))
}

// AppendAndCompleteRecording atomically appends the final WebM chunk and seals
// the recording in a single HTTP round-trip so tab-close (pagehide + keepalive)
// does not depend on a second request after the tab's JS context terminates.
func (uc *DesktopSessionUseCase) AppendAndCompleteRecording(ctx context.Context, id, userID uint, seq int, body io.Reader, complete bool) (*RecordingMetadata, error) {
	if _, err := uc.recordingSession(ctx, id, userID); err != nil {
		return nil, err
	}
	chunk, err := io.ReadAll(io.LimitReader(body, DesktopRecordingMaxChunkBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(chunk)) > DesktopRecordingMaxChunkBytes {
		return nil, ErrDesktopRecordingTooLarge
	}

	mu := uc.sessionLock(id)
	mu.Lock()
	defer mu.Unlock()
	session, err := uc.recordingSession(ctx, id, userID)
	if err != nil {
		return nil, err
	}
	appended, err := uc.recordings.Append(session.RecordingPath, seq, bytes.NewReader(chunk))
	if err != nil {
		if errors.Is(err, ErrDesktopRecordingFinalized) {
			if existing, readErr := uc.recordings.ReadMetadata(session.RecordingPath); readErr == nil && existing != nil && seq == existing.Chunks-1 {
				return existing, nil
			}
		}
		return nil, err
	}
	if session.Status == "active" {
		if err := uc.stopDesktop(ctx, session); err != nil {
			return nil, err
		}
		now := time.Now()
		session.Status = "closed"
		session.CloseReason = "recording_finished"
		session.EndedAt = &now
		if err := uc.sessionRepo.Update(ctx, session); err != nil {
			return nil, err
		}
	}
	return uc.recordings.Complete(session.RecordingPath, appended.Chunks, appended.Bytes, complete)
}

func (uc *DesktopSessionUseCase) CompleteRecording(ctx context.Context, id, userID uint, chunks int, bytes int64, complete bool) (*RecordingMetadata, error) {
	mu := uc.sessionLock(id)
	mu.Lock()
	defer mu.Unlock()
	session, err := uc.recordingSession(ctx, id, userID)
	if err != nil {
		return nil, err
	}
	// Finalization must accompany a closed desktop so a user cannot accidentally
	// leave an active session with an already finalized recording.
	if session.Status == "active" {
		if err := uc.stopDesktop(ctx, session); err != nil {
			return nil, err
		}
		now := time.Now()
		session.Status = "closed"
		session.CloseReason = "recording_finished"
		session.EndedAt = &now
		if err := uc.sessionRepo.Update(ctx, session); err != nil {
			return nil, err
		}
	}
	return uc.recordings.Complete(session.RecordingPath, chunks, bytes, complete)
}

func (uc *DesktopSessionUseCase) prepareSessionRecording(session *DesktopSession) *RecordingMetadata {
	if session == nil || session.Provider != "ironrdp" || uc.recordings == nil {
		return nil
	}
	recordingPath := strings.TrimSpace(session.RecordingPath)
	if recordingPath == "" || uc.validateRecordingPath(session) != nil {
		return nil
	}
	isClosed := session.Status != "active" && session.Status != "creating"
	pastGrace := isClosed && (session.EndedAt == nil || time.Since(*session.EndedAt) > desktopRecordingCloseGrace)
	healEligible := isClosed && session.CloseReason != "recording_failed" && session.CloseReason != "heartbeat_timeout"
	var expectedDurationMs int64
	if session.StartedAt != nil && session.EndedAt != nil && session.EndedAt.After(*session.StartedAt) {
		expectedDurationMs = session.EndedAt.Sub(*session.StartedAt).Milliseconds()
	}
	if isClosed {
		if meta, err := uc.recordings.EnsureFinalizedAndIndexed(recordingPath, EnsureRecordingOptions{
			FinalizeIfUnfinalized: pastGrace,
			HealCompleteEligible:  healEligible,
			SessionEndedAt:        session.EndedAt,
			ExpectedDurationMs:    expectedDurationMs,
		}); err == nil {
			return meta
		}
	}
	meta, err := uc.recordings.ReadMetadata(recordingPath)
	if err != nil {
		return nil
	}
	return meta
}

// ReconcileHistoricalRecordings ensures closed IronRDP recordings on disk have
// finalized EBML Duration + Cues headers so historical sessions play and seek
// accurately without manual intervention.
func (uc *DesktopSessionUseCase) ReconcileHistoricalRecordings(ctx context.Context) {
	if uc == nil || uc.sessionRepo == nil || uc.recordings == nil || strings.TrimSpace(uc.cfg.RecordingPath) == "" {
		return
	}
	const batchSize = 50
	for page := 1; page <= 100; page++ {
		if ctx.Err() != nil {
			return
		}
		list, total, err := uc.sessionRepo.List(ctx, page, batchSize, "", "", 0)
		if err != nil || len(list) == 0 {
			return
		}
		for _, session := range list {
			if ctx.Err() != nil {
				return
			}
			_ = uc.prepareSessionRecording(session)
		}
		if int64(page*batchSize) >= total {
			return
		}
	}
}
