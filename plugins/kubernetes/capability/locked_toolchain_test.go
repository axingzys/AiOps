package capability

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestLockedToolchainExecutesOnlyChecksumPinnedBinary(t *testing.T) {
	root, work := t.TempDir(), t.TempDir()
	binary := filepath.Join(root, "scanner")
	contents := []byte("#!/bin/sh\nprintf 'verified:%s' \"$1\"\n")
	if err := os.WriteFile(binary, contents, 0o750); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(contents)
	lock := VerificationToolLock{
		SchemaVersion: SupplyChainToolLockSchema, Target: runtime.GOOS + "-" + runtime.GOARCH,
		Tools: []VerificationTool{{
			Name: "scanner", Version: "1.2.3", URL: "https://github.com/example/scanner/releases/download/v1.2.3/scanner",
			SHA256: hex.EncodeToString(digest[:]), ExecutableSHA256: hex.EncodeToString(digest[:]),
		}},
	}
	toolchain, err := NewLockedToolchain(root, work, lock, 1024)
	if err != nil {
		t.Fatal(err)
	}
	result, err := toolchain.Run(context.Background(), "scanner", nil, "artifact")
	if err != nil {
		t.Fatal(err)
	}
	if string(result.Stdout) != "verified:artifact" || result.Evidence.Name != "scanner" || result.Evidence.SHA256 != hex.EncodeToString(digest[:]) {
		t.Fatalf("unexpected locked invocation result: %#v", result)
	}

	if err := os.WriteFile(binary, append(contents, '#'), 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := toolchain.Run(context.Background(), "scanner", nil, "artifact"); !errors.Is(err, ErrLockedToolTampered) {
		t.Fatalf("tampered binary error = %v", err)
	}
}

func TestLockedToolchainRejectsUnsafeTargetPathAndOutput(t *testing.T) {
	root, work := t.TempDir(), t.TempDir()
	contents := []byte("#!/bin/sh\nprintf '123456789'\n")
	digest := sha256.Sum256(contents)
	if err := os.WriteFile(filepath.Join(root, "scanner"), contents, 0o750); err != nil {
		t.Fatal(err)
	}
	lock := VerificationToolLock{
		SchemaVersion: SupplyChainToolLockSchema, Target: runtime.GOOS + "-" + runtime.GOARCH,
		Tools: []VerificationTool{{Name: "scanner", Version: "1.2.3", URL: "https://github.com/example/scanner/releases/download/v1.2.3/scanner", SHA256: hex.EncodeToString(digest[:]), ExecutableSHA256: hex.EncodeToString(digest[:])}},
	}
	toolchain, err := NewLockedToolchain(root, work, lock, 4)
	if err != nil {
		t.Fatal(err)
	}
	result, runErr := toolchain.Run(context.Background(), "scanner", nil)
	if !errors.Is(runErr, ErrLockedToolFailed) || !strings.Contains(runErr.Error(), "output exceeded") {
		t.Fatalf("output limit result/error = %q/%v", result.Stdout, runErr)
	}
	if _, err := toolchain.Run(context.Background(), "../scanner", nil); !errors.Is(err, ErrLockedToolUnavailable) {
		t.Fatalf("unsafe name error = %v", err)
	}
	if _, err := NewLockedToolchain(string(filepath.Separator), work, lock, 1); err == nil {
		t.Fatal("filesystem root must not be accepted as a tool directory")
	}
}

func TestLockedToolchainRejectsWrongRuntimeTargetAndSymlink(t *testing.T) {
	root, work := t.TempDir(), t.TempDir()
	contents := []byte("#!/bin/sh\nexit 0\n")
	digest := sha256.Sum256(contents)
	realBinary := filepath.Join(root, "real-scanner")
	if err := os.WriteFile(realBinary, contents, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realBinary, filepath.Join(root, "scanner")); err != nil {
		t.Fatal(err)
	}
	lock := VerificationToolLock{
		SchemaVersion: SupplyChainToolLockSchema, Target: runtime.GOOS + "-" + runtime.GOARCH,
		Tools: []VerificationTool{{Name: "scanner", Version: "1.2.3", URL: "https://github.com/example/scanner/releases/download/v1.2.3/scanner", SHA256: hex.EncodeToString(digest[:]), ExecutableSHA256: hex.EncodeToString(digest[:])}},
	}
	toolchain, err := NewLockedToolchain(root, work, lock, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := toolchain.Evidence("scanner"); !errors.Is(err, ErrLockedToolUnavailable) {
		t.Fatalf("symlink error = %v", err)
	}

	lock.Target = "linux-arm64"
	if lock.Target == runtime.GOOS+"-"+runtime.GOARCH {
		lock.Target = "linux-amd64"
	}
	if _, err := NewLockedToolchain(root, work, lock, 1024); err == nil {
		t.Fatal("mismatched runtime target must be rejected")
	}
}
