package asset

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func recordingFirstChunk() []byte {
	return append([]byte{0x1a, 0x45, 0xdf, 0xa3}, []byte("webm first frames")...)
}
func testRecordingPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "session.webm")
}

func TestDesktopRecordingOrderedChunksRetryAndFinalize(t *testing.T) {
	store := NewDesktopRecordingStore()
	path := testRecordingPath(t)
	first := recordingFirstChunk()
	meta, err := store.Append(path, 0, bytes.NewReader(first))
	if err != nil {
		t.Fatal(err)
	}
	if meta.Chunks != 1 || meta.Bytes != int64(len(first)) || meta.Complete || meta.Finalized || meta.Source != "browser" || meta.Format != "webm" {
		t.Fatalf("unexpected metadata %+v", meta)
	}
	retried, err := store.Append(path, 0, bytes.NewReader(first))
	if err != nil || retried.Bytes != meta.Bytes || retried.Chunks != 1 {
		t.Fatalf("last duplicate not idempotent: %+v %v", retried, err)
	}
	if _, err := store.Append(path, 0, bytes.NewReader(recordingFirstChunk()[:5])); !errors.Is(err, ErrDesktopRecordingSequence) {
		t.Fatalf("different duplicate accepted: %v", err)
	}
	if _, err := store.Append(path, 2, strings.NewReader("future")); !errors.Is(err, ErrDesktopRecordingSequence) {
		t.Fatalf("out of order accepted: %v", err)
	}
	meta, err = store.Append(path, 1, strings.NewReader("second"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Complete(path, 1, meta.Bytes, true); !errors.Is(err, ErrDesktopRecordingSequence) {
		t.Fatalf("inconsistent totals finalized: %v", err)
	}
	meta, err = store.Complete(path, 2, meta.Bytes, true)
	if err != nil || !meta.Complete || !meta.Finalized {
		t.Fatalf("finalize metadata=%+v err=%v", meta, err)
	}
	if _, err := store.Append(path, 2, strings.NewReader("late")); !errors.Is(err, ErrDesktopRecordingFinalized) {
		t.Fatalf("finalized recording appended: %v", err)
	}
	meta, err = store.Complete(path, 2, meta.Bytes, false)
	if err != nil || !meta.Complete {
		t.Fatalf("cleanup downgraded complete recording: %+v %v", meta, err)
	}
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(data, append(first, []byte("second")...)) {
		t.Fatalf("unexpected recording data=%q err=%v", data, err)
	}
	reloaded, err := NewDesktopRecordingStore().ReadMetadata(path)
	if err != nil || *reloaded != *meta {
		t.Fatalf("metadata did not persist: %+v %v", reloaded, err)
	}
}

func TestDesktopRecordingRejectsInvalidChunksWithoutFileWrites(t *testing.T) {
	for _, test := range []struct {
		name string
		seq  int
		data []byte
		want error
	}{
		{"empty", 0, nil, ErrDesktopRecordingInvalidChunk},
		{"not-webm", 0, []byte("not webm"), ErrDesktopRecordingInvalidChunk},
		{"too-large", 0, make([]byte, DesktopRecordingMaxChunkBytes+1), ErrDesktopRecordingTooLarge},
		{"negative", -1, recordingFirstChunk(), ErrDesktopRecordingInvalidChunk},
		{"out-of-order", 1, recordingFirstChunk(), ErrDesktopRecordingSequence},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := testRecordingPath(t)
			_, err := NewDesktopRecordingStore().Append(path, test.seq, bytes.NewReader(test.data))
			if !errors.Is(err, test.want) {
				t.Fatalf("error=%v want=%v", err, test.want)
			}
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("invalid chunk created recording")
			}
		})
	}
	if _, err := NewDesktopRecordingStore().Append("relative.webm", 0, bytes.NewReader(recordingFirstChunk())); !errors.Is(err, ErrDesktopRecordingInvalidChunk) {
		t.Fatal("relative recording path accepted")
	}
}

func TestDesktopRecordingInterruptedReaderDoesNotAppend(t *testing.T) {
	store := NewDesktopRecordingStore()
	path := testRecordingPath(t)
	first := recordingFirstChunk()
	if _, err := store.Append(path, 0, bytes.NewReader(first)); err != nil {
		t.Fatal(err)
	}
	_, err := store.Append(path, 1, io.MultiReader(strings.NewReader("partial"), desktopRecordingErrorReader{}))
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("reader error lost: %v", err)
	}
	data, _ := os.ReadFile(path)
	if !bytes.Equal(data, first) {
		t.Fatal("failed reader modified acknowledged data")
	}
}

type desktopRecordingErrorReader struct{}

func (desktopRecordingErrorReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestDesktopRecordingCrashRecoveryKeepsIncompleteAndDiscardsUnacknowledgedTail(t *testing.T) {
	path := testRecordingPath(t)
	first := recordingFirstChunk()
	if _, err := NewDesktopRecordingStore().Append(path, 0, bytes.NewReader(first)); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = file.WriteString("interrupted tail")
	_ = file.Close()
	store := NewDesktopRecordingStore()
	meta, err := store.ReadMetadata(path)
	if err != nil || meta.Complete || meta.Finalized || meta.Bytes != int64(len(first)) {
		t.Fatalf("crash metadata %+v %v", meta, err)
	}
	meta, err = store.Append(path, 1, strings.NewReader("replacement"))
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if !bytes.Equal(data, append(first, []byte("replacement")...)) {
		t.Fatalf("unacknowledged tail survived: %q", data)
	}
	meta, err = store.Complete(path, meta.Chunks, meta.Bytes, false)
	if err != nil || meta.Complete || !meta.Finalized {
		t.Fatalf("incomplete finalization=%+v err=%v", meta, err)
	}
	if _, err := store.Complete(path, meta.Chunks, meta.Bytes, true); !errors.Is(err, ErrDesktopRecordingFinalized) {
		t.Fatalf("incomplete recording silently upgraded: %v", err)
	}
}

func TestDesktopRecordingOrphanedFirstChunkRemainsIncomplete(t *testing.T) {
	path := testRecordingPath(t)
	first := recordingFirstChunk()
	if err := os.WriteFile(path, first, 0600); err != nil {
		t.Fatal(err)
	}
	store := NewDesktopRecordingStore()
	meta, err := store.ReadMetadata(path)
	if err != nil || meta.Complete || !meta.Finalized || meta.Chunks != 0 || meta.Bytes != int64(len(first)) {
		t.Fatalf("orphan metadata=%+v err=%v", meta, err)
	}
	if _, err := store.Append(path, 0, bytes.NewReader(first)); !errors.Is(err, ErrDesktopRecordingFinalized) {
		t.Fatalf("orphan recording resumed unsafely: %v", err)
	}
}

func TestDesktopRecordingConcurrentDuplicateOnlyWritesOnce(t *testing.T) {
	path := testRecordingPath(t)
	store := NewDesktopRecordingStore()
	first := recordingFirstChunk()
	var wait sync.WaitGroup
	failures := make(chan error, 10)
	for i := 0; i < 10; i++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			_, err := store.Append(path, 0, bytes.NewReader(first))
			if err != nil {
				failures <- err
			}
		}()
	}
	wait.Wait()
	close(failures)
	for err := range failures {
		t.Error(err)
	}
	data, _ := os.ReadFile(path)
	if !bytes.Equal(data, first) {
		t.Fatal("concurrent duplicate wrote multiple copies")
	}
	store.mu.Lock()
	lockCount := len(store.locks)
	store.mu.Unlock()
	if lockCount != 0 {
		t.Fatal("per-session locks leaked")
	}
}

func TestDesktopRecordingSessionLimitAndTamperedSidecar(t *testing.T) {
	path := testRecordingPath(t)
	store := NewDesktopRecordingStore()
	if _, err := store.Append(path, 0, bytes.NewReader(recordingFirstChunk())); err != nil {
		t.Fatal(err)
	}
	meta, _, err := loadRecordingMetadata(path)
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(DesktopRecordingMaxBytes); err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	meta.Bytes = DesktopRecordingMaxBytes
	if _, err := writeRecordingMetadata(path, meta); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Append(path, 1, strings.NewReader("x")); !errors.Is(err, ErrDesktopRecordingTooLarge) {
		t.Fatalf("session limit not enforced: %v", err)
	}
	if err := os.WriteFile(path+".meta.json", []byte(`{"format":"webm","source":"browser","bytes":-1}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReadMetadata(path); !errors.Is(err, ErrDesktopRecordingCorrupt) {
		t.Fatalf("invalid sidecar accepted: %v", err)
	}
}

func TestDesktopRecordingMetadataCommitFailurePreservesAcknowledgedData(t *testing.T) {
	path := testRecordingPath(t)
	store := NewDesktopRecordingStore()
	first := recordingFirstChunk()
	if _, err := store.Append(path, 0, bytes.NewReader(first)); err != nil {
		t.Fatal(err)
	}
	// A directory at the metadata path is rejected before appending bytes.
	if err := os.Remove(path + ".meta.json"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path+".meta.json", 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Append(path, 1, strings.NewReader("new")); !errors.Is(err, ErrDesktopRecordingCorrupt) {
		t.Fatalf("invalid sidecar accepted: %v", err)
	}
	data, _ := os.ReadFile(path)
	if !bytes.Equal(data, first) {
		t.Fatal("metadata failure modified recording")
	}
}
