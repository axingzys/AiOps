package asset

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/internal/conf"
)

var (
	ErrTerminalRecordingPathEmpty = errors.New("未找到录屏文件路径")
	ErrTerminalRecordingMissing   = errors.New("录屏文件不存在，可能已因容器重建或清理丢失")
	ErrTerminalRecordingInvalid   = errors.New("录屏文件格式无效")
)

type terminalRecordingStore struct {
	rootDir string
}

func newTerminalRecordingStore(cfg conf.TerminalConfig) *terminalRecordingStore {
	rootDir := strings.TrimSpace(cfg.GetRecordingPath())
	if rootDir == "" {
		rootDir = "./data/terminal-recordings"
	}
	if abs, err := filepath.Abs(rootDir); err == nil {
		rootDir = abs
	}
	return &terminalRecordingStore{rootDir: filepath.Clean(rootDir)}
}

func (s *terminalRecordingStore) RootDir() string {
	return s.rootDir
}

func (s *terminalRecordingStore) CreateRecorder(cols, rows int) (*AsciinemaRecorder, error) {
	return NewAsciinemaRecorder(s.rootDir, cols, rows)
}

func (s *terminalRecordingStore) NormalizeForSave(recordingPath string) string {
	cleaned := strings.TrimSpace(recordingPath)
	if cleaned == "" {
		return ""
	}
	if abs, err := filepath.Abs(cleaned); err == nil {
		return filepath.Clean(abs)
	}
	return filepath.Clean(cleaned)
}

func (s *terminalRecordingStore) Resolve(recordingPath string) (string, error) {
	cleaned := filepath.Clean(strings.TrimSpace(recordingPath))
	if cleaned == "" || cleaned == "." {
		return "", ErrTerminalRecordingPathEmpty
	}

	candidates := make([]string, 0, 4)
	pushCandidate := func(candidate string) {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			return
		}
		candidate = filepath.Clean(candidate)
		for _, existing := range candidates {
			if existing == candidate {
				return
			}
		}
		candidates = append(candidates, candidate)
	}

	if filepath.IsAbs(cleaned) {
		pushCandidate(cleaned)
	} else {
		if abs, err := filepath.Abs(cleaned); err == nil {
			pushCandidate(abs)
		}
	}

	if s.rootDir != "" {
		if strings.Contains(filepath.ToSlash(cleaned), "terminal-recordings/") {
			parts := strings.SplitN(filepath.ToSlash(cleaned), "terminal-recordings/", 2)
			if len(parts) == 2 && strings.TrimSpace(parts[1]) != "" {
				pushCandidate(filepath.Join(s.rootDir, filepath.FromSlash(parts[1])))
			}
		}
		if base := filepath.Base(cleaned); base != "" && base != "." && base != string(filepath.Separator) {
			pushCandidate(filepath.Join(s.rootDir, base))
		}
	}

	for _, candidate := range candidates {
		fileInfo, err := os.Stat(candidate)
		if err == nil {
			if fileInfo.IsDir() {
				return "", ErrTerminalRecordingInvalid
			}
			return candidate, nil
		}
		if err != nil && !os.IsNotExist(err) {
			return "", err
		}
	}

	return "", ErrTerminalRecordingMissing
}

func (s *terminalRecordingStore) ReadValidated(recordingPath string) ([]byte, string, error) {
	resolvedPath, err := s.Resolve(recordingPath)
	if err != nil {
		return nil, "", err
	}

	content, err := os.ReadFile(resolvedPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, "", ErrTerminalRecordingMissing
		}
		return nil, "", err
	}
	if err := validateAsciinemaCast(content); err != nil {
		return nil, "", err
	}

	return content, resolvedPath, nil
}

func (s *terminalRecordingStore) Validate(recordingPath string) (string, error) {
	resolvedPath, err := s.Resolve(recordingPath)
	if err != nil {
		return "", err
	}

	file, err := os.Open(resolvedPath)
	if err != nil {
		if os.IsNotExist(err) {
			return "", ErrTerminalRecordingMissing
		}
		return "", err
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	if !scanner.Scan() {
		if err := scanner.Err(); err != nil {
			return "", err
		}
		return "", ErrTerminalRecordingInvalid
	}
	if err := validateAsciinemaCastHeader(scanner.Bytes()); err != nil {
		return "", err
	}

	return resolvedPath, nil
}

func validateAsciinemaCast(content []byte) error {
	scanner := bufio.NewScanner(bytes.NewReader(content))
	if !scanner.Scan() {
		return ErrTerminalRecordingInvalid
	}
	if err := validateAsciinemaCastHeader(scanner.Bytes()); err != nil {
		return err
	}
	return nil
}

func validateAsciinemaCastHeader(headerBytes []byte) error {
	var header struct {
		Version int `json:"version"`
		Width   int `json:"width"`
		Height  int `json:"height"`
	}
	if err := json.Unmarshal(headerBytes, &header); err != nil {
		return fmt.Errorf("%w: %v", ErrTerminalRecordingInvalid, err)
	}
	if header.Version != 2 || header.Width <= 0 || header.Height <= 0 {
		return ErrTerminalRecordingInvalid
	}
	return nil
}

type terminalCastStats struct {
	ResolvedPath    string
	FileSize        int64
	ModTime         time.Time
	LastEventOffset time.Duration
	DurationSeconds int
}

// InspectStats resolves the .cast file and extracts its file size, modification
// time, and the timestamp of the last recorded asciinema event without line-size
// limits.
func (s *terminalRecordingStore) InspectStats(recordingPath string) (terminalCastStats, error) {
	resolvedPath, err := s.Resolve(recordingPath)
	if err != nil {
		return terminalCastStats{}, err
	}
	info, err := os.Stat(resolvedPath)
	if err != nil {
		if os.IsNotExist(err) {
			return terminalCastStats{}, ErrTerminalRecordingMissing
		}
		return terminalCastStats{}, err
	}
	file, err := os.Open(resolvedPath)
	if err != nil {
		return terminalCastStats{}, err
	}
	defer file.Close()

	reader := bufio.NewReaderSize(file, 32*1024)
	var maxElapsedSec float64
	lineStart := true
	for {
		slice, readErr := reader.ReadSlice('\n')
		if lineStart && len(slice) > 0 {
			if sec, ok := parseAsciinemaEventTimestamp(slice); ok && sec > maxElapsedSec {
				maxElapsedSec = sec
			}
		}
		if errors.Is(readErr, bufio.ErrBufferFull) {
			lineStart = false
			continue
		}
		lineStart = true
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return terminalCastStats{}, readErr
		}
	}

	var lastOffset time.Duration
	durationSec := 0
	if maxElapsedSec > 0 {
		lastOffset = time.Duration(maxElapsedSec * float64(time.Second))
		durationSec = int(math.Round(maxElapsedSec))
		if durationSec < 1 && maxElapsedSec >= 0.5 {
			durationSec = 1
		}
	}

	return terminalCastStats{
		ResolvedPath:    resolvedPath,
		FileSize:        info.Size(),
		ModTime:         info.ModTime(),
		LastEventOffset: lastOffset,
		DurationSeconds: durationSec,
	}, nil
}

func parseAsciinemaEventTimestamp(linePrefix []byte) (float64, bool) {
	trimmed := bytes.TrimLeft(linePrefix, " \t")
	if len(trimmed) < 3 || trimmed[0] != '[' {
		return 0, false
	}
	rest := trimmed[1:]
	limit := len(rest)
	if limit > 48 {
		limit = 48
	}
	comma := bytes.IndexByte(rest[:limit], ',')
	if comma <= 0 {
		return 0, false
	}
	token := strings.TrimSpace(string(rest[:comma]))
	sec, err := strconv.ParseFloat(token, 64)
	if err != nil || sec < 0 || math.IsNaN(sec) || math.IsInf(sec, 0) {
		return 0, false
	}
	return sec, true
}
