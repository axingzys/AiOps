//go:build windows

package main

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// Run on Windows: a destination opened without sharing must survive a failed
// replacement byte-for-byte, with a failed receipt and no staging leftovers.
func TestAgentWindowsLockedDestinationPreservesOriginal(t *testing.T) {
	a, dir := newFileTestAgent(t), t.TempDir()
	destination := filepath.Join(dir, "locked.txt")
	const original = "original contents must survive"
	if err := os.WriteFile(destination, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	path, err := windows.UTF16PtrFromString(destination)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(path, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if handle != windows.InvalidHandle {
			_ = windows.CloseHandle(handle)
		}
	})
	w, _ := runAgentUpload(t, a, dir, "locked.txt", "overwrite", "windows-locked", "11", "replacement")
	if w.Code == http.StatusOK {
		t.Fatalf("locked destination unexpectedly replaced: %s", w.Body.String())
	}
	if err := windows.CloseHandle(handle); err != nil {
		t.Fatal(err)
	}
	handle = windows.InvalidHandle
	data, err := os.ReadFile(destination)
	if err != nil || string(data) != original {
		t.Fatalf("failed replacement changed original: %q, %v", data, err)
	}
	status, receipt := agentTransferResponse(t, a, http.MethodGet, "windows-locked")
	if status != http.StatusOK || receipt.Status != "failed" {
		t.Fatalf("failed replacement receipt: HTTP %d, %+v", status, receipt)
	}
	assertNoAgentUploadTemps(t, dir)
}
