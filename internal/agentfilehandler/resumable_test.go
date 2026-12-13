package agentfilehandler

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/ydcloud-dy/opshub/pkg/agentfiles"
)

func sha256String(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestResumableUploadSurvivesRestartValidatesChecksumsAndCommitsAtomically(t *testing.T) {
	root, state := t.TempDir(), t.TempDir()
	subdir := filepath.Join(root, "补丁包")
	if err := os.Mkdir(subdir, 0700); err != nil {
		t.Fatal(err)
	}
	svc, err := NewScoped(root, state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	chunk1 := []byte("first-4mib-like-segment-")
	chunk2 := []byte("second-segment-after-restart-")
	chunk3 := []byte("final-segment-commit!")
	fullPayload := append(append([]byte{}, chunk1...), chunk2...)
	fullPayload = append(fullPayload, chunk3...)

	initTransfer := func(service *Service) agentfiles.Transfer {
		t.Helper()
		payload, _ := json.Marshal(agentfiles.ResumableInitRequest{
			TransferID:     "resumable-patch-1",
			Path:           subdir,
			Filename:       "win2016.msu",
			Size:           int64(len(fullPayload)),
			ConflictPolicy: "rename",
		})
		req := httptest.NewRequest(http.MethodPut, "/files/transfers/resumable-patch-1", bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		service.Transfer(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("PUT init/resume returned HTTP %d: %s", w.Code, w.Body.String())
		}
		var tr agentfiles.Transfer
		if err := json.Unmarshal(w.Body.Bytes(), &tr); err != nil {
			t.Fatal(err)
		}
		return tr
	}

	tr := initTransfer(svc)
	if tr.Offset != 0 || !tr.Resumable || tr.Status != "uploading" {
		t.Fatalf("unexpected initial transfer: %+v", tr)
	}

	// Append chunk 1 -> HTTP 202 Accepted
	req := httptest.NewRequest(http.MethodPatch, "/files/transfers/resumable-patch-1", bytes.NewReader(chunk1))
	req.Header.Set("X-Upload-Offset", "0")
	req.Header.Set("X-Chunk-Sha256", sha256String(chunk1))
	w := httptest.NewRecorder()
	svc.Transfer(w, req)
	if w.Code != http.StatusAccepted {
		t.Fatalf("chunk 1 expected 202, got %d: %s", w.Code, w.Body.String())
	}

	// Simulate Agent / Site Gateway restart: staging .tmp must survive and report exact byte offset.
	_ = svc.Close()
	restarted, err := NewScoped(root, state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = restarted.Close() })

	tr = initTransfer(restarted)
	if tr.Offset != int64(len(chunk1)) || tr.Status != "uploading" {
		t.Fatalf("expected resumed offset %d after restart, got %+v", len(chunk1), tr)
	}

	// Wrong X-Upload-Offset must return 409 Conflict with authoritative server offset.
	req = httptest.NewRequest(http.MethodPatch, "/files/transfers/resumable-patch-1", bytes.NewReader(chunk2))
	req.Header.Set("X-Upload-Offset", "0")
	w = httptest.NewRecorder()
	restarted.Transfer(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("wrong offset expected 409, got %d", w.Code)
	}
	var mismatch agentfiles.Transfer
	if err := json.Unmarshal(w.Body.Bytes(), &mismatch); err != nil || mismatch.Offset != int64(len(chunk1)) {
		t.Fatalf("expected authoritative offset %d in 409 response, got %+v", len(chunk1), mismatch)
	}

	// Bad SHA-256 must be rejected and rolled back without advancing offset.
	req = httptest.NewRequest(http.MethodPatch, "/files/transfers/resumable-patch-1", bytes.NewReader(chunk2))
	req.Header.Set("X-Upload-Offset", strconv.Itoa(len(chunk1)))
	req.Header.Set("X-Chunk-Sha256", "0000000000000000000000000000000000000000000000000000000000000000")
	w = httptest.NewRecorder()
	restarted.Transfer(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("corrupted chunk expected 400, got %d", w.Code)
	}

	// Valid chunk 2 -> HTTP 202 Accepted
	req = httptest.NewRequest(http.MethodPatch, "/files/transfers/resumable-patch-1", bytes.NewReader(chunk2))
	req.Header.Set("X-Upload-Offset", strconv.Itoa(len(chunk1)))
	req.Header.Set("X-Chunk-Sha256", sha256String(chunk2))
	w = httptest.NewRecorder()
	restarted.Transfer(w, req)
	if w.Code != http.StatusAccepted {
		t.Fatalf("chunk 2 expected 202, got %d: %s", w.Code, w.Body.String())
	}

	// Final chunk 3 -> HTTP 200 OK & atomic destination commit
	req = httptest.NewRequest(http.MethodPatch, "/files/transfers/resumable-patch-1", bytes.NewReader(chunk3))
	req.Header.Set("X-Upload-Offset", strconv.Itoa(len(chunk1)+len(chunk2)))
	req.Header.Set("X-Chunk-Sha256", sha256String(chunk3))
	w = httptest.NewRecorder()
	restarted.Transfer(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("final chunk expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var committed agentfiles.Transfer
	if err := json.Unmarshal(w.Body.Bytes(), &committed); err != nil || committed.Status != "uploaded" || committed.Size != int64(len(fullPayload)) {
		t.Fatalf("unexpected committed receipt: %+v", committed)
	}

	saved, err := os.ReadFile(filepath.Join(subdir, "win2016.msu"))
	if err != nil || !bytes.Equal(saved, fullPayload) {
		t.Fatalf("committed bytes mismatch: got %q want %q (err=%v)", saved, fullPayload, err)
	}
	entries, err := os.ReadDir(subdir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected staging file to be cleaned up, entries=%v", entries)
	}
}

func TestCancellingIdleResumableUploadRemovesStagingFile(t *testing.T) {
	root, state := t.TempDir(), t.TempDir()
	svc, err := NewScoped(root, state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	payload, _ := json.Marshal(agentfiles.ResumableInitRequest{
		TransferID:     "cancel-paused-1",
		Path:           root,
		Filename:       "big.iso",
		Size:           1024,
		ConflictPolicy: "overwrite",
	})
	req := httptest.NewRequest(http.MethodPut, "/files/transfers/cancel-paused-1", bytes.NewReader(payload))
	w := httptest.NewRecorder()
	svc.Transfer(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("init failed: %d %s", w.Code, w.Body.String())
	}

	req = httptest.NewRequest(http.MethodPatch, "/files/transfers/cancel-paused-1", bytes.NewReader([]byte("partial-bytes")))
	req.Header.Set("X-Upload-Offset", "0")
	w = httptest.NewRecorder()
	svc.Transfer(w, req)
	if w.Code != http.StatusAccepted {
		t.Fatalf("chunk failed: %d %s", w.Code, w.Body.String())
	}

	req = httptest.NewRequest(http.MethodDelete, "/files/transfers/cancel-paused-1", nil)
	w = httptest.NewRecorder()
	svc.Transfer(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("cancel failed: %d %s", w.Code, w.Body.String())
	}
	var cancelled agentfiles.Transfer
	_ = json.Unmarshal(w.Body.Bytes(), &cancelled)
	if cancelled.Status != "cancelled" {
		t.Fatalf("expected cancelled status, got %+v", cancelled)
	}
	entries, _ := os.ReadDir(root)
	if len(entries) != 0 {
		t.Fatalf("staging file leaked after cancel: %v", entries)
	}
}
