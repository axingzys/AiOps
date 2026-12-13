package capability

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const defaultLockedToolOutputLimit int64 = 4 << 20

var (
	ErrLockedToolUnavailable = errors.New("locked supply-chain tool is unavailable")
	ErrLockedToolTampered    = errors.New("locked supply-chain tool checksum does not match")
	ErrLockedToolFailed      = errors.New("locked supply-chain tool invocation failed")
)

// LockedToolEvidence is safe to persist. It identifies the exact verifier
// binary used for a check, without retaining command arguments or output that
// could contain registry or key material.
type LockedToolEvidence struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
}

// LockedToolResult deliberately keeps command output in memory only. Callers
// must parse it and persist a redacted summary rather than the raw stream.
type LockedToolResult struct {
	Stdout   []byte
	Stderr   []byte
	Evidence LockedToolEvidence
}

// LockedToolchain executes only binaries whose bytes match the embedded or
// injected tool lock. It never resolves a binary through PATH.
type LockedToolchain struct {
	root          string
	workDir       string
	lock          VerificationToolLock
	outputLimit   int64
	baseEnv       []string
	runtimeTarget string
}

// NewLockedToolchain constructs a checksum-enforcing command boundary. root
// and workDir must be explicit narrow directories; production credentials are
// expected to be materialized outside this type and are never accepted here.
func NewLockedToolchain(root, workDir string, lock VerificationToolLock, outputLimit int64) (*LockedToolchain, error) {
	if err := lock.Validate(); err != nil {
		return nil, err
	}
	target := runtime.GOOS + "-" + runtime.GOARCH
	if lock.Target != target {
		return nil, fmt.Errorf("tool lock target %q does not match runtime %q", lock.Target, target)
	}
	cleanRoot, err := narrowAbsoluteDirectory(root)
	if err != nil {
		return nil, fmt.Errorf("tool root: %w", err)
	}
	cleanWorkDir, err := narrowAbsoluteDirectory(workDir)
	if err != nil {
		return nil, fmt.Errorf("tool work directory: %w", err)
	}
	if outputLimit <= 0 {
		outputLimit = defaultLockedToolOutputLimit
	}
	return &LockedToolchain{
		root: cleanRoot, workDir: cleanWorkDir, lock: lock, outputLimit: outputLimit,
		baseEnv:       []string{"HOME=" + cleanWorkDir, "LANG=C.UTF-8", "LC_ALL=C.UTF-8", "PATH=/usr/bin:/bin"},
		runtimeTarget: target,
	}, nil
}

func narrowAbsoluteDirectory(raw string) (string, error) {
	absolute, err := filepath.Abs(strings.TrimSpace(raw))
	if err != nil || absolute == string(filepath.Separator) || absolute == "." {
		return "", errors.New("directory is invalid")
	}
	info, err := os.Stat(absolute)
	if err != nil || !info.IsDir() {
		return "", errors.New("directory does not exist")
	}
	return filepath.Clean(absolute), nil
}

// Evidence verifies a locked binary and returns its immutable identity without
// executing it.
func (toolchain *LockedToolchain) Evidence(name string) (LockedToolEvidence, error) {
	_, evidence, err := toolchain.resolve(name)
	return evidence, err
}

// Run re-hashes the binary immediately before each invocation. Arguments are
// passed directly to exec.CommandContext; a shell is never involved.
func (toolchain *LockedToolchain) Run(ctx context.Context, name string, stdin []byte, arguments ...string) (LockedToolResult, error) {
	if toolchain == nil {
		return LockedToolResult{}, ErrLockedToolUnavailable
	}
	for _, argument := range arguments {
		if strings.ContainsRune(argument, '\x00') {
			return LockedToolResult{}, ErrLockedToolFailed
		}
	}
	path, evidence, err := toolchain.resolve(name)
	if err != nil {
		return LockedToolResult{}, err
	}
	command := exec.CommandContext(ctx, path, arguments...)
	command.Dir = toolchain.workDir
	command.Env = append([]string(nil), toolchain.baseEnv...)
	if stdin != nil {
		command.Stdin = bytes.NewReader(stdin)
	}
	stdout := newCappedBuffer(toolchain.outputLimit)
	stderr := newCappedBuffer(toolchain.outputLimit)
	command.Stdout = stdout
	command.Stderr = stderr
	if err := command.Run(); err != nil {
		if contextErr := ctx.Err(); contextErr != nil {
			return LockedToolResult{}, errors.Join(ErrLockedToolFailed, contextErr)
		}
		return LockedToolResult{}, fmt.Errorf("%w: %s", ErrLockedToolFailed, name)
	}
	if stdout.exceeded || stderr.exceeded {
		return LockedToolResult{}, fmt.Errorf("%w: %s output exceeded limit", ErrLockedToolFailed, name)
	}
	return LockedToolResult{
		Stdout: append([]byte(nil), stdout.Bytes()...), Stderr: append([]byte(nil), stderr.Bytes()...), Evidence: evidence,
	}, nil
}

func (toolchain *LockedToolchain) resolve(name string) (string, LockedToolEvidence, error) {
	if toolchain == nil || toolchain.runtimeTarget == "" || strings.TrimSpace(name) != name || name == "" || strings.ContainsAny(name, `/\\`) {
		return "", LockedToolEvidence{}, ErrLockedToolUnavailable
	}
	var locked *VerificationTool
	for index := range toolchain.lock.Tools {
		if toolchain.lock.Tools[index].Name == name {
			locked = &toolchain.lock.Tools[index]
			break
		}
	}
	if locked == nil {
		return "", LockedToolEvidence{}, ErrLockedToolUnavailable
	}
	binaryPath := filepath.Join(toolchain.root, name)
	info, err := os.Lstat(binaryPath)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&0o111 == 0 {
		return "", LockedToolEvidence{}, ErrLockedToolUnavailable
	}
	file, err := os.Open(binaryPath)
	if err != nil {
		return "", LockedToolEvidence{}, ErrLockedToolUnavailable
	}
	hasher := sha256.New()
	_, copyErr := io.Copy(hasher, file)
	closeErr := file.Close()
	if copyErr != nil || closeErr != nil {
		return "", LockedToolEvidence{}, ErrLockedToolUnavailable
	}
	actual := hex.EncodeToString(hasher.Sum(nil))
	if actual != locked.ExecutableSHA256 {
		return "", LockedToolEvidence{}, ErrLockedToolTampered
	}
	return binaryPath, LockedToolEvidence{Name: locked.Name, Version: locked.Version, SHA256: locked.ExecutableSHA256}, nil
}

type cappedBuffer struct {
	buffer   bytes.Buffer
	limit    int64
	written  int64
	exceeded bool
}

func newCappedBuffer(limit int64) *cappedBuffer {
	return &cappedBuffer{limit: limit}
}

func (buffer *cappedBuffer) Write(value []byte) (int, error) {
	originalLength := len(value)
	remaining := buffer.limit - buffer.written
	if remaining <= 0 {
		buffer.exceeded = true
		return originalLength, nil
	}
	if int64(len(value)) > remaining {
		value = value[:remaining]
		buffer.exceeded = true
	}
	_, _ = buffer.buffer.Write(value)
	buffer.written += int64(len(value))
	return originalLength, nil
}

func (buffer *cappedBuffer) Bytes() []byte {
	return buffer.buffer.Bytes()
}
