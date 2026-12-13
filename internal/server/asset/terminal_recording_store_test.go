package asset

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ydcloud-dy/opshub/internal/conf"
)

func TestTerminalRecordingStoreValidate(t *testing.T) {
	dir := t.TempDir()
	store := newTerminalRecordingStore(conf.TerminalConfig{RecordingPath: dir})

	validPath := filepath.Join(dir, "valid.cast")
	if err := os.WriteFile(validPath, []byte("{\"version\":2,\"width\":80,\"height\":24}\n[0,\"o\",\"ok\"]\n"), 0644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if _, err := store.Validate(validPath); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}

	invalidPath := filepath.Join(dir, "invalid.cast")
	if err := os.WriteFile(invalidPath, []byte("{\"code\":404,\"message\":\"录屏文件不存在\"}\n"), 0644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if _, err := store.Validate(invalidPath); !errors.Is(err, ErrTerminalRecordingInvalid) {
		t.Fatalf("Validate() error = %v, want ErrTerminalRecordingInvalid", err)
	}
}

func TestTerminalRecordingStoreInspectStatsExtractsLastEventAndHandlesOversizedLine(t *testing.T) {
	dir := t.TempDir()
	store := newTerminalRecordingStore(conf.TerminalConfig{RecordingPath: dir})

	castPath := filepath.Join(dir, "session-391.cast")
	hugeLine := strings.Repeat("A", 100*1024)
	content := "{\"version\":2,\"width\":113,\"height\":39,\"timestamp\":1796959840}\n" +
		"[0.037506094,\"o\",\"\\u001b]0;root@efp-mid-test-59:~\\u0007\"]\n" +
		"[25.125,\"o\",\"" + hugeLine + "\"]\n" +
		"[50.220282482,\"o\",\"\\r\\u001b[K[root@efp-mid-test-59 ~]# \"]\n"
	if err := os.WriteFile(castPath, []byte(content), 0644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	stats, err := store.InspectStats(castPath)
	if err != nil {
		t.Fatalf("InspectStats() error = %v", err)
	}
	if stats.DurationSeconds != 50 {
		t.Fatalf("DurationSeconds = %d, want 50", stats.DurationSeconds)
	}
	if stats.FileSize != int64(len(content)) {
		t.Fatalf("FileSize = %d, want %d", stats.FileSize, len(content))
	}
}
