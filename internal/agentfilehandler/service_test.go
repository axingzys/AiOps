package agentfilehandler

import (
	"bytes"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/ydcloud-dy/opshub/pkg/agentfiles"
)

func TestScopedTransfersUseAuthorizedDirectoryAndPersistentReceipts(t *testing.T) {
	root, state := t.TempDir(), t.TempDir()
	subdir := filepath.Join(root, "部署")
	if err := os.Mkdir(subdir, 0700); err != nil {
		t.Fatal(err)
	}
	service, err := NewScoped(root, state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Close() })
	recorder := httptest.NewRecorder()
	service.Capabilities(recorder, httptest.NewRequest(http.MethodGet, "/files/capabilities", nil))
	var capabilities agentfiles.Capabilities
	if err := json.Unmarshal(recorder.Body.Bytes(), &capabilities); err != nil {
		t.Fatal(err)
	}
	if !capabilities.Upload || !capabilities.Browse || capabilities.Download || capabilities.RootPath != root {
		t.Fatalf("unexpected capabilities: %+v", capabilities)
	}

	recorder = httptest.NewRecorder()
	service.Browse(recorder, httptest.NewRequest(http.MethodGet, "/files", nil))
	var entries []directoryEntry
	if err := json.Unmarshal(recorder.Body.Bytes(), &entries); err != nil || len(entries) != 1 ||
		!entries[0].IsDir || entries[0].Path != subdir {
		t.Fatalf("browse root: %s", recorder.Body.String())
	}
	expected := filepath.Join(subdir, "中文.txt")
	response := scopedUpload(t, service, subdir, "中文.txt", "site-upload", "payload")
	var result agentfiles.UploadResult
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil ||
		result.Status != "uploaded" || result.RemotePath != expected || result.Size != 7 {
		t.Fatalf("upload: HTTP %d %s", response.Code, response.Body.String())
	}
	data, err := os.ReadFile(expected)
	if err != nil || string(data) != "payload" {
		t.Fatalf("committed content: %q %v", data, err)
	}
	files, err := os.ReadDir(subdir)
	if err != nil || len(files) != 1 || files[0].Name() != "中文.txt" {
		t.Fatalf("unexpected remaining entries: %v %v", files, err)
	}

	restarted, err := NewScoped(root, state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = restarted.Close() })
	recorder = httptest.NewRecorder()
	restarted.Transfer(recorder, httptest.NewRequest(http.MethodGet, "/files/transfers/site-upload", nil))
	var receipt agentfiles.Transfer
	if err := json.Unmarshal(recorder.Body.Bytes(), &receipt); err != nil ||
		receipt.Status != "uploaded" || receipt.RemotePath != expected {
		t.Fatalf("reloaded receipt: HTTP %d %s", recorder.Code, recorder.Body.String())
	}
	response = scopedUpload(t, restarted, subdir, "中文.txt", "site-upload", "payload")
	if response.Code != http.StatusConflict {
		t.Fatalf("duplicate transfer: HTTP %d %s", response.Code, response.Body.String())
	}
}

func TestScopedTransfersRejectDirectoryEscape(t *testing.T) {
	root, state, other := t.TempDir(), t.TempDir(), t.TempDir()
	service, err := NewScoped(root, state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Close() })
	assertRejects := func(t *testing.T, path string) {
		t.Helper()
		recorder := httptest.NewRecorder()
		service.Browse(recorder, httptest.NewRequest(http.MethodGet, "/files?path="+url.QueryEscape(path), nil))
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("browse escape %q: HTTP %d %s", path, recorder.Code, recorder.Body.String())
		}
		recorder = scopedUpload(t, service, path, "escaped.txt", "escape", "payload")
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("upload escape %q: HTTP %d %s", path, recorder.Code, recorder.Body.String())
		}
	}
	t.Run("outside", func(t *testing.T) { assertRejects(t, other) })
	t.Run("relative", func(t *testing.T) { assertRejects(t, "../outside") })
	t.Run("link", func(t *testing.T) {
		link := filepath.Join(root, "link")
		if err := os.Symlink(other, link); err != nil {
			t.Skipf("directory symlinks unavailable: %v", err)
		}
		assertRejects(t, link)
		if _, err := os.Stat(filepath.Join(other, "escaped.txt")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("escaped upload touched the outside directory: %v", err)
		}
	})
}

func scopedUpload(t *testing.T, service *Service, path, name, id, contents string) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for _, field := range [][2]string{{"path", path}, {"transferId", id}, {"conflictPolicy", "rename"}} {
		if err := writer.WriteField(field[0], field[1]); err != nil {
			t.Fatal(err)
		}
	}
	file, err := writer.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte(contents)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/files/upload", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	recorder := httptest.NewRecorder()
	service.Upload(recorder, request)
	return recorder
}
