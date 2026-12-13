package agentfilehandler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/pkg/agentfiles"
)

const (
	maxAgentFileReceipts    = 1024
	maxAgentActiveTransfers = 32
	agentFileReceiptTTL     = 24 * time.Hour
	agentUploadTempPrefix   = ".opshub-upload-"
)

type agentFileReceipt struct {
	agentfiles.Transfer
	TempPath string `json:"tempPath,omitempty"`
}

type agentFileTransfer struct {
	mu            sync.Mutex
	receipt       agentFileReceipt
	chunkActive   bool
	cancel        context.CancelFunc
	body          io.Closer
	interruptRead func()
}

type agentFileTransferStore struct {
	mu            sync.Mutex
	commitMu      sync.Mutex
	dir           string
	removeStaging func(string) error
	items         map[string]*agentFileTransfer
}

func (s *agentFileTransferStore) cleanRecordStagingLocked(receipt *agentFileReceipt) {
	if receipt.TempPath == "" || s.removeStaging == nil {
		receipt.TempPath = ""
		return
	}
	if filepath.Dir(receipt.TempPath) == filepath.Dir(receipt.RemotePath) &&
		strings.HasPrefix(filepath.Base(receipt.TempPath), agentUploadTempPrefix+receipt.TransferID+"-") {
		_ = s.removeStaging(receipt.TempPath)
	}
	receipt.TempPath = ""
}

func newAgentFileTransferStore(dir string, removeStaging func(string) error) (*agentFileTransferStore, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	s := &agentFileTransferStore{dir: dir, removeStaging: removeStaging, items: make(map[string]*agentFileTransfer)}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		id := strings.TrimSuffix(entry.Name(), ".json")
		if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 || !strings.HasSuffix(entry.Name(), ".json") || !validAgentTransferID(id) {
			continue
		}
		f, err := os.Open(filepath.Join(dir, entry.Name()))
		if err != nil {
			continue
		}
		var receipt agentFileReceipt
		err = json.NewDecoder(io.LimitReader(f, 32*1024)).Decode(&receipt)
		_ = f.Close()
		if err != nil || receipt.TransferID != id {
			continue
		}
		preserveResumable := false
		if receipt.Resumable && receipt.Status == "uploading" && time.Since(receipt.UpdatedAt) < agentFileReceiptTTL &&
			receipt.TempPath != "" && filepath.Dir(receipt.TempPath) == filepath.Dir(receipt.RemotePath) &&
			strings.HasPrefix(filepath.Base(receipt.TempPath), agentUploadTempPrefix+id+"-") {
			if info, statErr := os.Lstat(receipt.TempPath); statErr == nil && info.Mode().IsRegular() && info.Size() <= receipt.TotalSize {
				receipt.Offset = info.Size()
				receipt.UpdatedAt = time.Now().UTC()
				preserveResumable = true
			}
		}
		if !preserveResumable {
			if !agentFileTransferTerminal(receipt.Status) {
				oldStatus := receipt.Status
				receipt.Status, receipt.Error = "failed", "Agent restarted before upload completed"
				if oldStatus == "committing" {
					receipt.Status, receipt.Error = "unknown", "Agent restarted during final commit; verify destination before retrying"
				}
				receipt.UpdatedAt = time.Now().UTC()
			}
			// Only delete the exact staging file registered in our own receipt.
			s.cleanRecordStagingLocked(&receipt)
		}
		record := &agentFileTransfer{receipt: receipt}
		s.items[id] = record
		if err := s.persistLocked(record); err != nil {
			return nil, err
		}
	}
	s.mu.Lock()
	s.pruneLocked(time.Now(), 0)
	s.mu.Unlock()
	return s, nil
}

func agentFileTransferTerminal(status string) bool {
	switch status {
	case "uploaded", "skipped", "failed", "cancelled", "unknown":
		return true
	}
	return false
}

func validAgentTransferID(id string) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// Caller holds record.mu, or owns a record not yet published to other goroutines.
func (s *agentFileTransferStore) persistLocked(record *agentFileTransfer) error {
	data, err := json.Marshal(record.receipt)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(s.dir, ".receipt-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return commitAgentUpload(f.Name(), filepath.Join(s.dir, record.receipt.TransferID+".json"), true)
}

func (s *agentFileTransferStore) pruneLocked(now time.Time, reserve int) {
	type candidate struct {
		id string
		at time.Time
	}
	var candidates []candidate
	for id, record := range s.items {
		record.mu.Lock()
		terminal, at := agentFileTransferTerminal(record.receipt.Status), record.receipt.UpdatedAt
		expiredResumable := !terminal && record.receipt.Resumable && !record.chunkActive && record.cancel == nil && now.Sub(at) >= agentFileReceiptTTL
		record.mu.Unlock()
		if terminal || expiredResumable {
			candidates = append(candidates, candidate{id, at})
		}
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].at.Before(candidates[j].at) })
	for _, entry := range candidates {
		if len(s.items)+reserve <= maxAgentFileReceipts && now.Sub(entry.at) < agentFileReceiptTTL {
			break
		}
		if rec := s.items[entry.id]; rec != nil {
			rec.mu.Lock()
			s.cleanRecordStagingLocked(&rec.receipt)
			rec.mu.Unlock()
		}
		delete(s.items, entry.id)
		_ = os.Remove(filepath.Join(s.dir, entry.id+".json"))
	}
}

func (s *agentFileTransferStore) begin(result agentfiles.UploadResult, cancel context.CancelFunc, body io.Closer, interruptRead func()) (*agentFileTransfer, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(time.Now(), 1)
	if _, exists := s.items[result.TransferID]; exists {
		return nil, http.StatusConflict, errors.New("transferId already exists; query its status before retrying")
	}
	active := 0
	for _, record := range s.items {
		record.mu.Lock()
		if !agentFileTransferTerminal(record.receipt.Status) {
			active++
		}
		record.mu.Unlock()
	}
	if active >= maxAgentActiveTransfers {
		return nil, http.StatusServiceUnavailable, errors.New("too many active file transfers")
	}
	record := &agentFileTransfer{receipt: agentFileReceipt{Transfer: agentfiles.Transfer{UploadResult: result, UpdatedAt: time.Now().UTC()}}, cancel: cancel, body: body, interruptRead: interruptRead}
	if err := s.persistLocked(record); err != nil {
		return nil, http.StatusServiceUnavailable, err
	}
	s.items[result.TransferID] = record
	return record, 0, nil
}

func (s *Service) Capabilities(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if _, err := s.transferStore(); err != nil {
		http.Error(w, "file transfer state unavailable: "+err.Error(), http.StatusServiceUnavailable)
		return
	}
	writeAgentFileJSON(w, agentfiles.Capabilities{
		ProtocolVersion:       agentfiles.ProtocolVersion,
		Browse:                true,
		Upload:                true,
		Download:              s.root == nil,
		ReliableCommit:        true,
		Cancel:                true,
		Status:                true,
		MaxUploadBytes:        agentfiles.MaxUploadBytes,
		AtomicCommit:          fileCommitAtomic,
		ResumableUpload:       true,
		RangeDownload:         s.root == nil,
		MaxResumableBytes:     agentfiles.MaxResumableUploadBytes,
		RecommendedChunkBytes: agentfiles.RecommendedResumableChunkBytes,
		RootPath:              s.rootPath(),
	})
}

func (s *Service) Transfer(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/files/transfers/")
	if !validAgentTransferID(id) {
		http.Error(w, "invalid transferId", http.StatusBadRequest)
		return
	}
	switch r.Method {
	case http.MethodPut:
		s.initOrResumeTransfer(w, r, id)
		return
	case http.MethodPatch:
		s.appendTransferChunk(w, r, id)
		return
	case http.MethodGet, http.MethodDelete:
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	store, err := s.transferStore()
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	store.mu.Lock()
	record := store.items[id]
	store.mu.Unlock()
	if record == nil {
		http.Error(w, "transfer not found; outcome is unknown", http.StatusNotFound)
		return
	}
	record.mu.Lock()
	var body io.Closer
	if r.Method == http.MethodDelete && !agentFileTransferTerminal(record.receipt.Status) {
		if !record.chunkActive && record.cancel == nil {
			store.cleanRecordStagingLocked(&record.receipt)
			record.receipt.Status = "cancelled"
			record.receipt.Error = "upload cancelled before commit"
			record.receipt.UpdatedAt = time.Now().UTC()
			_ = store.persistLocked(record)
		} else {
			record.receipt.Status, record.receipt.UpdatedAt = "cancelling", time.Now().UTC()
			body = record.body
			_ = store.persistLocked(record)
			if record.cancel != nil {
				record.cancel()
			}
			// net/http's HTTP/1 request body Close can wait behind a blocked Read.
			// Expire the socket read first so a stalled sender cannot block cancel.
			// Hold the record lock until this finishes: its request must still be
			// active when we change the connection's read deadline.
			if record.interruptRead != nil {
				record.interruptRead()
			}
		}
	}
	result := record.receipt.Transfer
	record.mu.Unlock()
	if body != nil {
		_ = body.Close()
	}
	writeAgentFileJSON(w, result)
}

func writeAgentFileJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}

func validateAgentUploadFilename(name string) error {
	if name == "" || name == "." || name == ".." || len(name) > 180 || !utf8.ValidString(name) || strings.TrimSpace(name) != name || strings.HasSuffix(name, ".") {
		return errors.New("invalid filename")
	}
	for _, c := range name {
		if c < 32 || c == 127 || strings.ContainsRune(`<>:"/\|?*`, c) {
			return errors.New("invalid filename")
		}
	}
	stem := strings.ToUpper(strings.TrimRight(strings.SplitN(name, ".", 2)[0], " "))
	switch stem {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return errors.New("reserved Windows filename")
	}
	if len(stem) > 3 && (strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT")) {
		suffix := strings.TrimPrefix(strings.TrimPrefix(stem, "COM"), "LPT")
		if strings.Contains("123456789¹²³", suffix) && utf8.RuneCountInString(suffix) == 1 {
			return errors.New("reserved Windows filename")
		}
	}
	return nil
}

type agentFileContextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r agentFileContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.reader.Read(p)
	if ctxErr := r.ctx.Err(); ctxErr != nil {
		return n, ctxErr
	}
	return n, err
}

func (s *Service) Upload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.ContentLength > agentfiles.MaxUploadBytes+agentfiles.MultipartOverheadBytes {
		http.Error(w, "request exceeds upload limit", http.StatusRequestEntityTooLarge)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, agentfiles.MaxUploadBytes+agentfiles.MultipartOverheadBytes)
	reader, err := r.MultipartReader()
	if err != nil {
		http.Error(w, "invalid multipart upload", http.StatusBadRequest)
		return
	}
	metadata := make(map[string]string)
	for {
		part, err := reader.NextPart()
		if err != nil {
			http.Error(w, "missing upload file or incomplete multipart body", agentUploadHTTPStatus(err, http.StatusBadRequest))
			return
		}
		_, disposition, parseErr := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
		if parseErr != nil {
			http.Error(w, "invalid multipart disposition", http.StatusBadRequest)
			return
		}
		if part.FormName() != "file" {
			name := part.FormName()
			if _, duplicate := metadata[name]; duplicate {
				http.Error(w, "duplicate upload metadata", http.StatusBadRequest)
				return
			}
			switch name {
			case "path", "size", "conflictPolicy", "transferId":
			default:
				http.Error(w, "unknown upload metadata", http.StatusBadRequest)
				return
			}
			if _, isFile := disposition["filename"]; isFile {
				http.Error(w, "unexpected upload file", http.StatusBadRequest)
				return
			}
			data, readErr := io.ReadAll(io.LimitReader(part, 8193))
			if readErr != nil || len(data) > 8192 {
				http.Error(w, "invalid upload metadata", agentUploadHTTPStatus(readErr, http.StatusBadRequest))
				return
			}
			metadata[name] = string(data)
			continue
		}
		filename := disposition["filename"] // Preserve the raw name; Part.FileName silently strips traversal components.
		if err := validateAgentUploadFilename(filename); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if s.root != nil && strings.HasPrefix(strings.ToLower(filename), agentUploadTempPrefix) {
			http.Error(w, "filename uses the reserved staging prefix", http.StatusBadRequest)
			return
		}
		requestPath, hasPath := metadata["path"]
		if !hasPath || strings.TrimSpace(requestPath) == "" {
			http.Error(w, "path metadata must precede file", http.StatusBadRequest)
			return
		}
		directory, err := s.uploadDirectory(requestPath)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		defer directory.close()
		policy := metadata["conflictPolicy"]
		if policy == "" {
			policy = "error"
		}
		switch policy {
		case "overwrite", "skip", "rename", "error":
		default:
			http.Error(w, "invalid conflictPolicy", http.StatusBadRequest)
			return
		}
		id := metadata["transferId"]
		if id == "" {
			id = uuid.NewString()
		}
		if !validAgentTransferID(id) {
			http.Error(w, "invalid transferId", http.StatusBadRequest)
			return
		}
		size := int64(-1)
		if rawSize, provided := metadata["size"]; provided {
			size, err = strconv.ParseInt(rawSize, 10, 64)
			if err != nil || size < 0 {
				http.Error(w, "invalid file size", http.StatusBadRequest)
				return
			}
			if size > agentfiles.MaxUploadBytes {
				http.Error(w, "file exceeds upload limit", http.StatusRequestEntityTooLarge)
				return
			}
		}
		store, err := s.transferStore()
		if err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		result := agentfiles.UploadResult{Status: "uploading", TransferID: id, Filename: filename, RemotePath: filepath.Join(directory.path, filename), ConflictPolicy: policy, Transport: "agent", Atomic: fileCommitAtomic}
		record, status, err := store.begin(result, cancel, r.Body, func() {
			_ = http.NewResponseController(w).SetReadDeadline(time.Now())
		})
		if err != nil {
			http.Error(w, err.Error(), status)
			return
		}
		status, err = store.receive(ctx, record, part, reader.NextPart, size, directory)
		if err != nil {
			http.Error(w, err.Error(), status)
			return
		}
		record.mu.Lock()
		result = record.receipt.UploadResult
		record.mu.Unlock()
		writeAgentFileJSON(w, result)
		return
	}
}

func agentUploadHTTPStatus(err error, fallback int) int {
	var limit *http.MaxBytesError
	if errors.As(err, &limit) {
		return http.StatusRequestEntityTooLarge
	}
	return fallback
}

func (s *agentFileTransferStore) receive(ctx context.Context, record *agentFileTransfer, source io.Reader, nextPart func() (*multipart.Part, error), expectedSize int64, dir uploadDirectory) (status int, uploadErr error) {
	status = http.StatusInternalServerError
	var target *os.File
	var tempPath string
	defer func() {
		if target != nil {
			_ = target.Close()
		}
		if tempPath != "" {
			_ = dir.remove(filepath.Base(tempPath))
		}
		record.mu.Lock()
		defer record.mu.Unlock()
		record.body, record.cancel, record.interruptRead = nil, nil, nil
		record.receipt.TempPath = ""
		if uploadErr != nil && !agentFileTransferTerminal(record.receipt.Status) {
			record.receipt.Status, record.receipt.Error = "failed", uploadErr.Error()
			if ctx.Err() != nil || errors.Is(uploadErr, context.Canceled) {
				record.receipt.Status, record.receipt.Error = "cancelled", "upload cancelled before commit"
				status = http.StatusConflict
			}
			record.receipt.UpdatedAt = time.Now().UTC()
		}
		_ = s.persistLocked(record)
	}()
	if err := ctx.Err(); err != nil {
		return http.StatusConflict, err
	}
	var err error
	target, err = dir.createTemp(record.receipt.TransferID)
	if err != nil {
		return status, fmt.Errorf("create staging file: %w", err)
	}
	tempPath = target.Name()
	record.mu.Lock()
	record.receipt.TempPath = tempPath
	err = s.persistLocked(record)
	record.mu.Unlock()
	if err != nil {
		return status, fmt.Errorf("save transfer state: %w", err)
	}
	written, err := io.Copy(target, io.LimitReader(agentFileContextReader{ctx: ctx, reader: source}, agentfiles.MaxUploadBytes+1))
	if err != nil {
		return agentUploadHTTPStatus(err, http.StatusBadRequest), fmt.Errorf("incomplete upload: %w", err)
	}
	if written > agentfiles.MaxUploadBytes {
		return http.StatusRequestEntityTooLarge, errors.New("file exceeds upload limit")
	}
	if expectedSize >= 0 && written != expectedSize {
		return http.StatusBadRequest, errors.New("received file size does not match declared size")
	}
	// Reading the file part alone is insufficient: a truncated request may have
	// delivered all expected bytes without the terminating multipart boundary.
	_, err = nextPart()
	if err != io.EOF {
		return agentUploadHTTPStatus(err, http.StatusBadRequest), errors.New("upload must end with a complete multipart boundary after one file")
	}
	if err := target.Sync(); err != nil {
		return status, fmt.Errorf("flush staging file: %w", err)
	}
	if err := target.Close(); err != nil {
		target = nil
		return status, fmt.Errorf("close staging file: %w", err)
	}
	target = nil
	s.commitMu.Lock()
	defer s.commitMu.Unlock()
	record.mu.Lock()
	defer record.mu.Unlock()
	if ctx.Err() != nil || record.receipt.Status == "cancelling" {
		return http.StatusConflict, context.Canceled
	}
	record.receipt.Status, record.receipt.Size, record.receipt.UpdatedAt = "committing", written, time.Now().UTC()
	if err := s.persistLocked(record); err != nil {
		return status, fmt.Errorf("save commit intent: %w", err)
	}
	result, err := commitAgentUploadWithPolicy(tempPath, dir, record.receipt.UploadResult)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			status = http.StatusConflict
		}
		return status, fmt.Errorf("commit file: %w", err)
	}
	record.receipt.UploadResult = result
	record.receipt.UpdatedAt = time.Now().UTC()
	record.receipt.TempPath = ""
	if err := s.persistLocked(record); err != nil {
		// Destination may already be committed. Never describe this as cancelled
		// or encourage an automatic retry when the receipt could not be saved.
		record.receipt.Status, record.receipt.Error = "unknown", "file commit completed but result could not be persisted; verify destination"
		return status, errors.New(record.receipt.Error)
	}
	return http.StatusOK, nil
}

func validateAgentWindowsUploadDirectory(path string) error {
	path = strings.TrimSpace(strings.ReplaceAll(path, "/", `\`))
	if len(path) < 3 || !(path[0] >= 'A' && path[0] <= 'Z' || path[0] >= 'a' && path[0] <= 'z') || path[1] != ':' || path[2] != '\\' {
		return errors.New("Windows upload directory must be an absolute drive path")
	}
	for _, component := range strings.Split(path[3:], `\`) {
		if component == "" || component == "." || component == ".." {
			continue
		}
		if err := validateAgentUploadFilename(component); err != nil {
			return fmt.Errorf("invalid Windows directory component: %w", err)
		}
	}
	return nil
}

func commitAgentUploadWithPolicy(tempPath string, dir uploadDirectory, result agentfiles.UploadResult) (agentfiles.UploadResult, error) {
	name := result.Filename
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for attempt := 0; attempt < 10000; attempt++ {
		candidate := name
		if attempt > 0 {
			candidate = fmt.Sprintf("%s (%d)%s", stem, attempt, ext)
		}
		destination := filepath.Join(dir.path, candidate)
		info, err := dir.lstat(candidate)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return result, err
		}
		exists := err == nil
		if exists {
			switch result.ConflictPolicy {
			case "skip":
				result.Status, result.Filename, result.RemotePath, result.Size, result.Atomic = "skipped", candidate, destination, info.Size(), false
				return result, nil
			case "rename":
				continue
			case "error":
				return result, os.ErrExist
			case "overwrite":
				if !info.Mode().IsRegular() {
					return result, errors.New("cannot overwrite a directory or link")
				}
			}
		}
		err = dir.commit(filepath.Base(tempPath), candidate, result.ConflictPolicy == "overwrite")
		if errors.Is(err, os.ErrExist) {
			if result.ConflictPolicy == "rename" {
				continue
			}
			if result.ConflictPolicy == "skip" {
				info, statErr := dir.lstat(candidate)
				if statErr != nil {
					return result, statErr
				}
				result.Status, result.Filename, result.RemotePath, result.Size, result.Atomic = "skipped", candidate, destination, info.Size(), false
				return result, nil
			}
		}
		if err != nil {
			return result, err
		}
		result.Status, result.Filename, result.RemotePath = "uploaded", candidate, destination
		return result, nil
	}
	return result, errors.New("too many files with the same name")
}
