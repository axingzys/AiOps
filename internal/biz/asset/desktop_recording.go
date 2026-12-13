package asset

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	DesktopRecordingMaxChunkBytes int64 = 8 * 1024 * 1024
	DesktopRecordingMaxBytes      int64 = 2 * 1024 * 1024 * 1024
)

var (
	ErrDesktopRecordingSequence     = errors.New("录像分片序号或统计不匹配")
	ErrDesktopRecordingTooLarge     = errors.New("录像超过大小限制")
	ErrDesktopRecordingFinalized    = errors.New("录像已结束，不能继续写入")
	ErrDesktopRecordingInvalidChunk = errors.New("录像分片无效")
	ErrDesktopRecordingCorrupt      = errors.New("录像文件与元数据不一致")
)

// RecordingMetadata describes browser-captured WebM. Complete is false until
// the browser explicitly finalizes all acknowledged chunks. An interrupted
// process therefore leaves an incomplete recording that can still be replayed.
type RecordingMetadata struct {
	Format    string    `json:"format"`
	Source    string    `json:"source"`
	Complete  bool      `json:"complete"`
	Finalized bool      `json:"finalized"`
	Chunks    int       `json:"chunks"`
	Bytes     int64     `json:"bytes"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type recordingDiskMetadata struct {
	RecordingMetadata
	LastChunkHash    string `json:"lastChunkSha256,omitempty"`
	LastChunkBytes   int64  `json:"lastChunkBytes,omitempty"`
	UploadedBytes    int64  `json:"uploadedBytes,omitempty"`
	Indexed          bool   `json:"indexed,omitempty"`
	DurationMs       int64  `json:"durationMs,omitempty"`
	HadTruncatedTail bool   `json:"hadTruncatedTail,omitempty"`
}

type recordingPathLock struct {
	mu    sync.Mutex
	users int
}

// DesktopRecordingStore serializes writes per recording while permitting
// independent sessions to upload concurrently. Session ownership, authorization
// and the generated recording path must be checked by the use case before use.
// A path must be owned by one server process; multi-writer shared storage needs
// a distributed lock above this store.
type DesktopRecordingStore struct {
	mu    sync.Mutex
	locks map[string]*recordingPathLock
}

func NewDesktopRecordingStore() *DesktopRecordingStore { return &DesktopRecordingStore{} }

func (s *DesktopRecordingStore) lock(path string) func() {
	s.mu.Lock()
	if s.locks == nil {
		s.locks = make(map[string]*recordingPathLock)
	}
	lock := s.locks[path]
	if lock == nil {
		lock = &recordingPathLock{}
		s.locks[path] = lock
	}
	lock.users++
	s.mu.Unlock()
	lock.mu.Lock()
	return func() {
		lock.mu.Unlock()
		s.mu.Lock()
		lock.users--
		if lock.users == 0 {
			delete(s.locks, path)
		}
		s.mu.Unlock()
	}
}

func recordingPath(path string) (string, error) {
	if strings.TrimSpace(path) == "" || !filepath.IsAbs(path) || !strings.EqualFold(filepath.Ext(path), ".webm") {
		return "", fmt.Errorf("%w: 录像路径无效", ErrDesktopRecordingInvalidChunk)
	}
	return filepath.Clean(path), nil
}

func (s *DesktopRecordingStore) Append(path string, seq int, body io.Reader) (*RecordingMetadata, error) {
	path, err := recordingPath(path)
	if err != nil {
		return nil, err
	}
	if seq < 0 || body == nil {
		return nil, ErrDesktopRecordingInvalidChunk
	}
	chunk, err := io.ReadAll(io.LimitReader(body, DesktopRecordingMaxChunkBytes+1))
	if err != nil {
		return nil, fmt.Errorf("读取录像分片失败: %w", err)
	}
	if len(chunk) == 0 {
		return nil, ErrDesktopRecordingInvalidChunk
	}
	if int64(len(chunk)) > DesktopRecordingMaxChunkBytes {
		return nil, ErrDesktopRecordingTooLarge
	}
	digest := sha256.Sum256(chunk)
	hash := hex.EncodeToString(digest[:])
	unlock := s.lock(path)
	defer unlock()
	meta, _, err := loadRecordingMetadata(path)
	if errors.Is(err, os.ErrNotExist) {
		meta = newRecordingMetadata()
	} else if err != nil {
		return nil, err
	}
	if meta.Finalized {
		return nil, ErrDesktopRecordingFinalized
	}
	if seq == meta.Chunks-1 && meta.Chunks > 0 {
		if meta.LastChunkHash != hash || meta.LastChunkBytes != int64(len(chunk)) {
			return nil, ErrDesktopRecordingSequence
		}
		result := meta.RecordingMetadata
		return &result, nil
	}
	if seq != meta.Chunks {
		return nil, ErrDesktopRecordingSequence
	}
	if meta.Bytes+int64(len(chunk)) > DesktopRecordingMaxBytes {
		return nil, ErrDesktopRecordingTooLarge
	}
	if seq == 0 && !bytes.HasPrefix(chunk, []byte{0x1a, 0x45, 0xdf, 0xa3}) {
		return nil, fmt.Errorf("%w: 首个分片必须包含 WebM EBML 头", ErrDesktopRecordingInvalidChunk)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	flags := os.O_WRONLY
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		flags |= os.O_CREATE | os.O_EXCL
	} else if err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, flags, 0600)
	if err != nil {
		return nil, err
	}
	// Bytes beyond the acknowledged sidecar are an interrupted append. Remove
	// only that unacknowledged tail before accepting the next ordered chunk.
	writeErr := file.Truncate(meta.Bytes)
	if writeErr == nil {
		_, writeErr = file.Seek(meta.Bytes, io.SeekStart)
	}
	if writeErr == nil {
		var n int
		n, writeErr = file.Write(chunk)
		if writeErr == nil && n != len(chunk) {
			writeErr = io.ErrShortWrite
		}
	}
	if writeErr == nil {
		writeErr = file.Sync()
	}
	closeErr := file.Close()
	if writeErr == nil {
		writeErr = closeErr
	}
	if writeErr != nil {
		_ = truncateRecording(path, meta.Bytes)
		return nil, fmt.Errorf("写入录像分片失败: %w", writeErr)
	}
	next := *meta
	next.Chunks++
	next.Bytes += int64(len(chunk))
	next.LastChunkHash = hash
	next.LastChunkBytes = int64(len(chunk))
	next.UpdatedAt = time.Now().UTC()
	committed, err := writeRecordingMetadata(path, &next)
	if err != nil {
		if !committed {
			_ = truncateRecording(path, meta.Bytes)
		}
		return nil, fmt.Errorf("确认录像分片失败: %w", err)
	}
	result := next.RecordingMetadata
	return &result, nil
}

// Complete verifies the browser's acknowledged totals. Finalized recordings
// reject further chunks. Repeated completion is idempotent; cleanup requesting
// incomplete must never downgrade an already complete recording.
func (s *DesktopRecordingStore) Complete(path string, chunks int, totalBytes int64, complete bool) (*RecordingMetadata, error) {
	path, err := recordingPath(path)
	if err != nil {
		return nil, err
	}
	if chunks < 0 || totalBytes < 0 {
		return nil, ErrDesktopRecordingSequence
	}
	unlock := s.lock(path)
	defer unlock()
	meta, fileSize, err := loadRecordingMetadata(path)
	if errors.Is(err, os.ErrNotExist) {
		meta = newRecordingMetadata()
	} else if err != nil {
		return nil, err
	}
	if meta.Finalized {
		expectedMatch := chunks == meta.Chunks && (totalBytes == meta.Bytes || (meta.UploadedBytes > 0 && totalBytes == meta.UploadedBytes))
		if !expectedMatch {
			return nil, ErrDesktopRecordingSequence
		}
		if complete && !meta.Complete {
			return nil, ErrDesktopRecordingFinalized
		}
		result := meta.RecordingMetadata
		return &result, nil
	}
	if chunks != meta.Chunks || totalBytes != meta.Bytes {
		return nil, ErrDesktopRecordingSequence
	}
	if complete && (meta.Chunks == 0 || meta.Bytes == 0) {
		return nil, ErrDesktopRecordingInvalidChunk
	}
	if fileSize > meta.Bytes {
		if err := truncateRecording(path, meta.Bytes); err != nil {
			return nil, err
		}
	}
	if meta.Bytes > 0 {
		if indexed, indexErr := finalizeWebMContainer(path); indexErr == nil && indexed.Indexed {
			meta.UploadedBytes = meta.Bytes
			meta.Bytes = indexed.NewSize
			if meta.LastChunkBytes > meta.Bytes {
				meta.LastChunkBytes = meta.Bytes
			}
			meta.Indexed = true
			meta.DurationMs = indexed.DurationMs
			meta.HadTruncatedTail = indexed.TruncatedTail
		}
	}
	meta.Complete = complete
	meta.Finalized = true
	meta.UpdatedAt = time.Now().UTC()
	if _, err := writeRecordingMetadata(path, meta); err != nil {
		return nil, err
	}
	result := meta.RecordingMetadata
	return &result, nil
}

// EnsureRecordingOptions controls post-close WebM container indexing and
// completeness reconciliation for closed sessions.
type EnsureRecordingOptions struct {
	FinalizeIfUnfinalized bool
	HealCompleteEligible  bool
	SessionEndedAt        *time.Time
	ExpectedDurationMs    int64
}

const cleanEOFDurationSlackMs int64 = 2500

// EnsureFinalizedAndIndexed indexes an already finalized WebM recording (adding
// SeekHead, Info.Duration, and Cues if missing) and optionally seals abandoned
// recordings once the post-close upload grace window has elapsed.
func (s *DesktopRecordingStore) EnsureFinalizedAndIndexed(path string, opts EnsureRecordingOptions) (*RecordingMetadata, error) {
	path, err := recordingPath(path)
	if err != nil {
		return nil, err
	}
	unlock := s.lock(path)
	defer unlock()
	meta, fileSize, err := loadRecordingMetadata(path)
	if err != nil {
		return nil, err
	}
	if !meta.Finalized && !opts.FinalizeIfUnfinalized {
		result := meta.RecordingMetadata
		return &result, nil
	}
	if meta.Finalized && meta.Indexed {
		if !meta.Complete && !meta.HadTruncatedTail && opts.HealCompleteEligible &&
			opts.ExpectedDurationMs > 0 && meta.DurationMs > 0 &&
			meta.DurationMs+cleanEOFDurationSlackMs >= opts.ExpectedDurationMs {
			meta.Complete = true
			meta.UpdatedAt = time.Now().UTC()
			if _, err := writeRecordingMetadata(path, meta); err != nil {
				return nil, err
			}
		}
		result := meta.RecordingMetadata
		return &result, nil
	}

	wasFinalized := meta.Finalized
	wasComplete := meta.Complete
	lastUploadAt := meta.UpdatedAt
	changed := false

	if !meta.Finalized && fileSize > meta.Bytes {
		if err := truncateRecording(path, meta.Bytes); err != nil {
			return nil, err
		}
	}
	if meta.Bytes > 0 && !meta.Indexed {
		if indexed, indexErr := finalizeWebMContainer(path); indexErr == nil && indexed.Indexed {
			if meta.UploadedBytes == 0 {
				meta.UploadedBytes = meta.Bytes
			}
			meta.Bytes = indexed.NewSize
			if meta.LastChunkBytes > meta.Bytes {
				meta.LastChunkBytes = meta.Bytes
			}
			meta.Indexed = true
			meta.DurationMs = indexed.DurationMs
			meta.HadTruncatedTail = indexed.TruncatedTail
			if !wasComplete && opts.HealCompleteEligible && !indexed.TruncatedTail {
				arrivedAtClose := opts.SessionEndedAt != nil && !lastUploadAt.IsZero() && !lastUploadAt.Before(opts.SessionEndedAt.Add(-2*time.Second))
				coversFullSession := opts.ExpectedDurationMs > 0 && indexed.DurationMs > 0 && indexed.DurationMs+cleanEOFDurationSlackMs >= opts.ExpectedDurationMs
				if wasFinalized || arrivedAtClose || coversFullSession {
					meta.Complete = true
				}
			}
			changed = true
		}
	}
	if !meta.Finalized {
		meta.Finalized = true
		changed = true
	}
	if changed {
		meta.UpdatedAt = time.Now().UTC()
		if _, err := writeRecordingMetadata(path, meta); err != nil {
			return nil, err
		}
	}
	result := meta.RecordingMetadata
	return &result, nil
}

func (s *DesktopRecordingStore) ReadMetadata(path string) (*RecordingMetadata, error) {
	path, err := recordingPath(path)
	if err != nil {
		return nil, err
	}
	unlock := s.lock(path)
	defer unlock()
	meta, _, err := loadRecordingMetadata(path)
	if err != nil {
		return nil, err
	}
	result := meta.RecordingMetadata
	return &result, nil
}

func newRecordingMetadata() *recordingDiskMetadata {
	return &recordingDiskMetadata{RecordingMetadata: RecordingMetadata{Format: "webm", Source: "browser", UpdatedAt: time.Now().UTC()}}
}

func loadRecordingMetadata(path string) (*recordingDiskMetadata, int64, error) {
	info, fileErr := os.Lstat(path)
	if fileErr != nil && !errors.Is(fileErr, os.ErrNotExist) {
		return nil, 0, fileErr
	}
	var fileSize int64
	if info != nil {
		if !info.Mode().IsRegular() {
			return nil, 0, ErrDesktopRecordingCorrupt
		}
		fileSize = info.Size()
	}
	metaPath := path + ".meta.json"
	metaInfo, err := os.Lstat(metaPath)
	if errors.Is(err, os.ErrNotExist) {
		if errors.Is(fileErr, os.ErrNotExist) {
			return nil, 0, os.ErrNotExist
		}
		// A crash before the first sidecar commit leaves no trustworthy chunk
		// sequence. Keep the partial bytes playable but prevent unsafe resume.
		meta := newRecordingMetadata()
		meta.Bytes = fileSize
		meta.Finalized = fileSize > 0
		return meta, fileSize, nil
	}
	if err != nil {
		return nil, 0, err
	}
	if !metaInfo.Mode().IsRegular() {
		return nil, 0, ErrDesktopRecordingCorrupt
	}
	file, err := os.Open(metaPath)
	if err != nil {
		return nil, 0, err
	}
	defer file.Close()
	var meta recordingDiskMetadata
	decoder := json.NewDecoder(io.LimitReader(file, 16*1024))
	if err := decoder.Decode(&meta); err != nil {
		return nil, 0, ErrDesktopRecordingCorrupt
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return nil, 0, ErrDesktopRecordingCorrupt
	}
	if meta.Format != "webm" || meta.Source != "browser" || meta.Chunks < 0 || meta.Bytes < 0 || meta.Bytes > DesktopRecordingMaxBytes || meta.LastChunkBytes < 0 || meta.LastChunkBytes > DesktopRecordingMaxChunkBytes || meta.LastChunkBytes > meta.Bytes || meta.Bytes > fileSize || meta.Complete && !meta.Finalized {
		return nil, 0, ErrDesktopRecordingCorrupt
	}
	if meta.Chunks > 0 && (len(meta.LastChunkHash) != 64 || meta.LastChunkBytes == 0) {
		return nil, 0, ErrDesktopRecordingCorrupt
	}
	if meta.Finalized && fileSize != meta.Bytes {
		return nil, 0, ErrDesktopRecordingCorrupt
	}
	return &meta, fileSize, nil
}

func truncateRecording(path string, size int64) error {
	file, err := os.OpenFile(path, os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	if err := file.Truncate(size); err != nil {
		return err
	}
	return file.Sync()
}

// writeRecordingMetadata reports whether rename happened even if directory
// syncing fails. The caller must not roll back data after the new metadata has
// become visible. The Compose backend stores these files on a Unix filesystem.
func writeRecordingMetadata(path string, meta *recordingDiskMetadata) (bool, error) {
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0700); err != nil {
		return false, err
	}
	file, err := os.CreateTemp(directory, ".recording-meta-*")
	if err != nil {
		return false, err
	}
	temporary := file.Name()
	defer os.Remove(temporary)
	err = json.NewEncoder(file).Encode(meta)
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return false, err
	}
	if err := os.Rename(temporary, path+".meta.json"); err != nil {
		return false, err
	}
	dir, err := os.Open(directory)
	if err != nil {
		return true, err
	}
	defer dir.Close()
	return true, dir.Sync()
}
