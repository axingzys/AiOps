package agentfilehandler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentfiles"
)

func validHexSha256(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, ch := range s {
		if !(ch >= '0' && ch <= '9' || ch >= 'a' && ch <= 'f') {
			return false
		}
	}
	return true
}

func (s *Service) initOrResumeTransfer(w http.ResponseWriter, r *http.Request, id string) {
	r.Body = http.MaxBytesReader(w, r.Body, 32*1024)
	var req agentfiles.ResumableInitRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid resumable transfer payload", agentUploadHTTPStatus(err, http.StatusBadRequest))
		return
	}
	if req.TransferID != "" && req.TransferID != id {
		http.Error(w, "transferId in payload does not match URL", http.StatusBadRequest)
		return
	}
	if err := validateAgentUploadFilename(req.Filename); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if s.root != nil && strings.HasPrefix(strings.ToLower(req.Filename), agentUploadTempPrefix) {
		http.Error(w, "filename uses the reserved staging prefix", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(req.Path) == "" {
		http.Error(w, "destination path is required", http.StatusBadRequest)
		return
	}
	if req.Size < 0 {
		http.Error(w, "invalid file size", http.StatusBadRequest)
		return
	}
	if req.Size > agentfiles.MaxResumableUploadBytes {
		http.Error(w, "file exceeds resumable upload limit", http.StatusRequestEntityTooLarge)
		return
	}
	policy := req.ConflictPolicy
	if policy == "" {
		policy = "rename"
	}
	switch policy {
	case "overwrite", "skip", "rename", "error":
	default:
		http.Error(w, "invalid conflictPolicy", http.StatusBadRequest)
		return
	}

	directory, err := s.uploadDirectory(req.Path)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	defer directory.close()

	store, err := s.transferStore()
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}

	destPath := filepath.Join(directory.path, req.Filename)

	store.mu.Lock()
	existing := store.items[id]
	if existing == nil {
		store.pruneLocked(time.Now(), 1)
		active := 0
		for _, rec := range store.items {
			rec.mu.Lock()
			if !agentFileTransferTerminal(rec.receipt.Status) {
				active++
			}
			rec.mu.Unlock()
		}
		if active >= maxAgentActiveTransfers {
			store.mu.Unlock()
			http.Error(w, "too many active file transfers", http.StatusServiceUnavailable)
			return
		}

		// Fast pre-flight check for skip/error conflict policies before creating a staging file.
		if info, statErr := directory.lstat(req.Filename); statErr == nil {
			if policy == "skip" {
				record := &agentFileTransfer{
					receipt: agentFileReceipt{
						Transfer: agentfiles.Transfer{
							UploadResult: agentfiles.UploadResult{
								Status:         "skipped",
								TransferID:     id,
								Filename:       req.Filename,
								RemotePath:     destPath,
								Size:           info.Size(),
								Offset:         req.Size,
								TotalSize:      req.Size,
								Resumable:      true,
								ConflictPolicy: policy,
								Transport:      "agent",
								Atomic:         false,
							},
							UpdatedAt: time.Now().UTC(),
						},
					},
				}
				if err := store.persistLocked(record); err != nil {
					store.mu.Unlock()
					http.Error(w, err.Error(), http.StatusServiceUnavailable)
					return
				}
				store.items[id] = record
				store.mu.Unlock()
				writeAgentFileJSON(w, record.receipt.Transfer)
				return
			}
			if policy == "error" {
				store.mu.Unlock()
				http.Error(w, "destination file already exists", http.StatusConflict)
				return
			}
		}

		tempFile, err := directory.createTemp(id)
		if err != nil {
			store.mu.Unlock()
			http.Error(w, fmt.Sprintf("create staging file: %v", err), http.StatusInternalServerError)
			return
		}
		tempPath := filepath.Join(directory.path, filepath.Base(tempFile.Name()))
		_ = tempFile.Close()

		record := &agentFileTransfer{
			receipt: agentFileReceipt{
				Transfer: agentfiles.Transfer{
					UploadResult: agentfiles.UploadResult{
						Status:         "uploading",
						TransferID:     id,
						Filename:       req.Filename,
						RemotePath:     destPath,
						Size:           req.Size,
						Offset:         0,
						TotalSize:      req.Size,
						Resumable:      true,
						ConflictPolicy: policy,
						Transport:      "agent",
						Atomic:         fileCommitAtomic,
					},
					UpdatedAt: time.Now().UTC(),
				},
				TempPath: tempPath,
			},
		}
		if err := store.persistLocked(record); err != nil {
			_ = directory.remove(filepath.Base(tempPath))
			store.mu.Unlock()
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		store.items[id] = record
		store.mu.Unlock()

		if req.Size == 0 {
			status, commitErr := store.commitResumable(record, directory)
			if commitErr != nil {
				http.Error(w, commitErr.Error(), status)
				return
			}
		}
		record.mu.Lock()
		transfer := record.receipt.Transfer
		record.mu.Unlock()
		writeAgentFileJSON(w, transfer)
		return
	}
	store.mu.Unlock()

	existing.mu.Lock()
	if !existing.receipt.Resumable ||
		existing.receipt.TotalSize != req.Size ||
		filepath.Dir(existing.receipt.RemotePath) != directory.path ||
		existing.receipt.ConflictPolicy != policy {
		existing.mu.Unlock()
		http.Error(w, "transferId already exists with incompatible metadata", http.StatusConflict)
		return
	}
	if existing.receipt.Status == "uploaded" || existing.receipt.Status == "skipped" {
		transfer := existing.receipt.Transfer
		existing.mu.Unlock()
		writeAgentFileJSON(w, transfer)
		return
	}
	if existing.receipt.Status == "cancelled" || existing.receipt.Status == "cancelling" {
		existing.mu.Unlock()
		http.Error(w, "transfer was cancelled", http.StatusConflict)
		return
	}
	if existing.receipt.Status == "unknown" {
		transfer := existing.receipt.Transfer
		existing.mu.Unlock()
		writeAgentFileJSON(w, transfer)
		return
	}
	if existing.chunkActive {
		transfer := existing.receipt.Transfer
		existing.mu.Unlock()
		writeAgentFileJSON(w, transfer)
		return
	}

	var diskOffset int64
	hasValidTemp := false
	if existing.receipt.TempPath != "" {
		if info, statErr := directory.lstat(filepath.Base(existing.receipt.TempPath)); statErr == nil && info.Mode().IsRegular() && info.Size() <= req.Size {
			diskOffset = info.Size()
			hasValidTemp = true
		} else {
			_ = directory.remove(filepath.Base(existing.receipt.TempPath))
			existing.receipt.TempPath = ""
		}
	}
	if !hasValidTemp {
		tempFile, createErr := directory.createTemp(id)
		if createErr != nil {
			existing.mu.Unlock()
			http.Error(w, fmt.Sprintf("recreate staging file: %v", createErr), http.StatusInternalServerError)
			return
		}
		existing.receipt.TempPath = filepath.Join(directory.path, filepath.Base(tempFile.Name()))
		_ = tempFile.Close()
		diskOffset = 0
	}

	existing.receipt.Offset = diskOffset
	existing.receipt.Status = "uploading"
	existing.receipt.Error = ""
	existing.receipt.UpdatedAt = time.Now().UTC()
	if err := store.persistLocked(existing); err != nil {
		existing.mu.Unlock()
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	needsCommit := diskOffset == req.Size
	transfer := existing.receipt.Transfer
	existing.mu.Unlock()

	if needsCommit {
		status, commitErr := store.commitResumable(existing, directory)
		if commitErr != nil {
			http.Error(w, commitErr.Error(), status)
			return
		}
		existing.mu.Lock()
		transfer = existing.receipt.Transfer
		existing.mu.Unlock()
	}
	writeAgentFileJSON(w, transfer)
}

func (s *Service) appendTransferChunk(w http.ResponseWriter, r *http.Request, id string) {
	rawOffset := strings.TrimSpace(r.Header.Get("X-Upload-Offset"))
	reqOffset, err := strconv.ParseInt(rawOffset, 10, 64)
	if err != nil || reqOffset < 0 {
		http.Error(w, "invalid or missing X-Upload-Offset header", http.StatusBadRequest)
		return
	}
	wantSha256 := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Chunk-Sha256")))
	if wantSha256 != "" && !validHexSha256(wantSha256) {
		http.Error(w, "invalid X-Chunk-Sha256 header", http.StatusBadRequest)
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
		http.Error(w, "transfer not found", http.StatusNotFound)
		return
	}

	record.mu.Lock()
	if !record.receipt.Resumable {
		record.mu.Unlock()
		http.Error(w, "transfer is not resumable", http.StatusBadRequest)
		return
	}
	if record.receipt.Status == "uploaded" || record.receipt.Status == "skipped" {
		transfer := record.receipt.Transfer
		record.mu.Unlock()
		writeAgentFileJSON(w, transfer)
		return
	}
	if record.receipt.Status == "cancelled" || record.receipt.Status == "cancelling" {
		record.mu.Unlock()
		http.Error(w, "transfer cancelled", http.StatusConflict)
		return
	}
	if record.chunkActive {
		record.mu.Unlock()
		http.Error(w, "chunk upload already in progress", http.StatusConflict)
		return
	}
	destDir := filepath.Dir(record.receipt.RemotePath)
	tempPath := record.receipt.TempPath
	totalSize := record.receipt.TotalSize
	record.mu.Unlock()

	directory, err := s.uploadDirectory(destDir)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	defer directory.close()

	record.mu.Lock()
	if record.chunkActive || record.receipt.Status == "cancelled" || record.receipt.Status == "cancelling" {
		record.mu.Unlock()
		http.Error(w, "transfer state changed", http.StatusConflict)
		return
	}
	if record.receipt.Status == "uploaded" || record.receipt.Status == "skipped" {
		transfer := record.receipt.Transfer
		record.mu.Unlock()
		writeAgentFileJSON(w, transfer)
		return
	}
	tempPath = record.receipt.TempPath
	if tempPath == "" {
		record.mu.Unlock()
		http.Error(w, "staging file unavailable; re-initialize transfer", http.StatusConflict)
		return
	}
	file, err := directory.openReadWrite(filepath.Base(tempPath))
	if err != nil {
		record.mu.Unlock()
		http.Error(w, "staging file missing; re-initialize transfer", http.StatusConflict)
		return
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		record.mu.Unlock()
		http.Error(w, fmt.Sprintf("stat staging file: %v", err), http.StatusInternalServerError)
		return
	}
	diskOffset := info.Size()
	record.receipt.Offset = diskOffset
	if reqOffset != diskOffset {
		_ = file.Close()
		_ = store.persistLocked(record)
		transfer := record.receipt.Transfer
		record.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(transfer)
		return
	}

	chunkCtx, chunkCancel := context.WithCancel(r.Context())
	defer chunkCancel()
	record.chunkActive = true
	record.cancel = chunkCancel
	record.body = r.Body
	record.interruptRead = func() {
		_ = http.NewResponseController(w).SetReadDeadline(time.Now())
	}
	record.mu.Unlock()

	remaining := totalSize - diskOffset
	maxChunk := min(remaining, agentfiles.MaxResumableChunkBytes)
	if r.ContentLength > maxChunk {
		_ = file.Close()
		record.mu.Lock()
		record.chunkActive, record.cancel, record.body, record.interruptRead = false, nil, nil, nil
		record.mu.Unlock()
		http.Error(w, "chunk exceeds allowed remaining or maximum chunk size", http.StatusRequestEntityTooLarge)
		return
	}

	var chunkErr error
	var written int64
	if _, seekErr := file.Seek(diskOffset, io.SeekStart); seekErr != nil {
		chunkErr = fmt.Errorf("seek staging file: %w", seekErr)
	} else {
		limitedBody := http.MaxBytesReader(w, r.Body, maxChunk)
		hasher := sha256.New()
		tee := io.TeeReader(agentFileContextReader{ctx: chunkCtx, reader: limitedBody}, hasher)
		written, chunkErr = io.Copy(file, tee)
		if chunkErr == nil && r.ContentLength >= 0 && written != r.ContentLength {
			chunkErr = errors.New("incomplete chunk body")
		}
		if chunkErr == nil && diskOffset+written > totalSize {
			chunkErr = errors.New("chunk exceeds declared file size")
		}
		if chunkErr == nil && wantSha256 != "" {
			gotSha256 := hex.EncodeToString(hasher.Sum(nil))
			if gotSha256 != wantSha256 {
				chunkErr = fmt.Errorf("chunk sha256 mismatch: got %s want %s", gotSha256, wantSha256)
			}
		}
		if chunkErr == nil {
			if syncErr := file.Sync(); syncErr != nil {
				chunkErr = fmt.Errorf("flush chunk: %w", syncErr)
			}
		}
	}

	if chunkErr != nil {
		_ = file.Truncate(diskOffset)
		_ = file.Close()

		record.mu.Lock()
		record.chunkActive, record.cancel, record.body, record.interruptRead = false, nil, nil, nil
		if record.receipt.Status == "cancelling" {
			_ = directory.remove(filepath.Base(tempPath))
			record.receipt.TempPath = ""
			record.receipt.Status = "cancelled"
			record.receipt.Error = "upload cancelled before commit"
			record.receipt.UpdatedAt = time.Now().UTC()
			_ = store.persistLocked(record)
			record.mu.Unlock()
			http.Error(w, "upload cancelled", http.StatusConflict)
			return
		}
		record.receipt.Offset = diskOffset
		record.receipt.UpdatedAt = time.Now().UTC()
		_ = store.persistLocked(record)
		record.mu.Unlock()

		httpStatus := agentUploadHTTPStatus(chunkErr, http.StatusBadRequest)
		if errors.Is(chunkErr, context.Canceled) {
			httpStatus = http.StatusConflict
		}
		http.Error(w, chunkErr.Error(), httpStatus)
		return
	}

	if closeErr := file.Close(); closeErr != nil {
		record.mu.Lock()
		record.chunkActive, record.cancel, record.body, record.interruptRead = false, nil, nil, nil
		record.mu.Unlock()
		http.Error(w, fmt.Sprintf("close staging file: %v", closeErr), http.StatusInternalServerError)
		return
	}

	newOffset := diskOffset + written
	record.mu.Lock()
	record.chunkActive, record.cancel, record.body, record.interruptRead = false, nil, nil, nil
	if record.receipt.Status == "cancelling" {
		_ = directory.remove(filepath.Base(tempPath))
		record.receipt.TempPath = ""
		record.receipt.Status = "cancelled"
		record.receipt.Error = "upload cancelled before commit"
		record.receipt.UpdatedAt = time.Now().UTC()
		_ = store.persistLocked(record)
		record.mu.Unlock()
		http.Error(w, "upload cancelled", http.StatusConflict)
		return
	}
	record.receipt.Offset = newOffset
	record.receipt.UpdatedAt = time.Now().UTC()
	if newOffset < totalSize {
		_ = store.persistLocked(record)
		transfer := record.receipt.Transfer
		record.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(transfer)
		return
	}
	record.mu.Unlock()

	status, commitErr := store.commitResumable(record, directory)
	if commitErr != nil {
		http.Error(w, commitErr.Error(), status)
		return
	}
	record.mu.Lock()
	transfer := record.receipt.Transfer
	record.mu.Unlock()
	writeAgentFileJSON(w, transfer)
}

func (s *agentFileTransferStore) commitResumable(record *agentFileTransfer, dir uploadDirectory) (int, error) {
	s.commitMu.Lock()
	defer s.commitMu.Unlock()

	record.mu.Lock()
	defer record.mu.Unlock()

	if record.receipt.Status == "uploaded" || record.receipt.Status == "skipped" {
		return http.StatusOK, nil
	}
	if record.receipt.Status == "cancelling" || record.receipt.Status == "cancelled" {
		if record.receipt.TempPath != "" {
			_ = dir.remove(filepath.Base(record.receipt.TempPath))
			record.receipt.TempPath = ""
		}
		record.receipt.Status = "cancelled"
		record.receipt.Error = "upload cancelled before commit"
		record.receipt.UpdatedAt = time.Now().UTC()
		_ = s.persistLocked(record)
		return http.StatusConflict, context.Canceled
	}

	tempPath := record.receipt.TempPath
	if tempPath == "" {
		return http.StatusConflict, errors.New("staging file already consumed")
	}

	record.receipt.Status = "committing"
	record.receipt.Size = record.receipt.TotalSize
	record.receipt.Offset = record.receipt.TotalSize
	record.receipt.UpdatedAt = time.Now().UTC()
	if err := s.persistLocked(record); err != nil {
		return http.StatusInternalServerError, fmt.Errorf("save commit intent: %w", err)
	}

	result, err := commitAgentUploadWithPolicy(tempPath, dir, record.receipt.UploadResult)
	_ = dir.remove(filepath.Base(tempPath))
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, os.ErrExist) {
			status = http.StatusConflict
		}
		record.receipt.TempPath = ""
		record.receipt.Status = "failed"
		record.receipt.Error = fmt.Sprintf("commit file: %v", err)
		record.receipt.UpdatedAt = time.Now().UTC()
		_ = s.persistLocked(record)
		return status, fmt.Errorf("commit file: %w", err)
	}

	result.Offset = record.receipt.TotalSize
	result.TotalSize = record.receipt.TotalSize
	result.Resumable = true
	record.receipt.UploadResult = result
	record.receipt.TempPath = ""
	record.receipt.Error = ""
	record.receipt.UpdatedAt = time.Now().UTC()
	if err := s.persistLocked(record); err != nil {
		record.receipt.Status = "unknown"
		record.receipt.Error = "file commit completed but result could not be persisted; verify destination"
		return http.StatusInternalServerError, errors.New(record.receipt.Error)
	}
	return http.StatusOK, nil
}
