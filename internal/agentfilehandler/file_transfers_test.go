package agentfilehandler

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentfiles"
)

func TestAgentUploadFilenameAndWindowsDirectoryValidation(t *testing.T) {
	for _, name := range []string{"", ".", "..", "CON", "prn.txt", "COM1.txt", "LPT².log", "NUL ", "name.", "test:stream", "dir/file", `dir\file`, "name\x00", strings.Repeat("a", 181)} {
		if validateAgentUploadFilename(name) == nil {
			t.Errorf("accepted filename %q", name)
		}
	}
	for _, name := range []string{"COM10.txt", "report 中文.txt", "normal.zip"} {
		if err := validateAgentUploadFilename(name); err != nil {
			t.Errorf("rejected filename %q: %v", name, err)
		}
	}
	for _, path := range []string{`C:relative`, `\\server\share`, `1:\invalid`, `C:\dir:stream`, `C:\CON\dir`} {
		if validateAgentWindowsUploadDirectory(path) == nil {
			t.Errorf("accepted directory %q", path)
		}
	}
	for _, path := range []string{`C:\`, `D:\目录\a b`, `c:/Users/Public`} {
		if err := validateAgentWindowsUploadDirectory(path); err != nil {
			t.Errorf("rejected directory %q: %v", path, err)
		}
	}
}

func TestAgentRestartMarksIncompleteAndUnknownAndCleansOwnTemps(t *testing.T) {
	for _, state := range []string{"uploading", "committing"} {
		t.Run(state, func(t *testing.T) {
			dir, stateDir := t.TempDir(), t.TempDir()
			s, err := newAgentFileTransferStore(stateDir, os.Remove)
			if err != nil {
				t.Fatal(err)
			}
			file, err := os.CreateTemp(dir, agentUploadTempPrefix+"restart-*.tmp")
			if err != nil {
				t.Fatal(err)
			}
			_ = file.Close()
			unrelated := filepath.Join(dir, "unrelated.tmp")
			_ = os.WriteFile(unrelated, []byte("keep"), 0600)
			record := &agentFileTransfer{receipt: agentFileReceipt{Transfer: agentfiles.Transfer{UploadResult: agentfiles.UploadResult{TransferID: "restart", Status: state, RemotePath: filepath.Join(dir, "result.txt")}, UpdatedAt: time.Now()}, TempPath: file.Name()}}
			if err := s.persistLocked(record); err != nil {
				t.Fatal(err)
			}
			reloaded, err := newAgentFileTransferStore(stateDir, os.Remove)
			if err != nil {
				t.Fatal(err)
			}
			want := "failed"
			if state == "committing" {
				want = "unknown"
			}
			if reloaded.items["restart"].receipt.Status != want {
				t.Fatalf("restart state: %+v", reloaded.items["restart"].receipt)
			}
			if _, err := os.Stat(file.Name()); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("staging not removed: %v", err)
			}
			if _, err := os.Stat(unrelated); err != nil {
				t.Fatal("unrelated file removed")
			}
		})
	}
}
