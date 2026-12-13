package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentfiles"
)

func newFileTestAgent(t *testing.T) *agentApp {
	t.Helper()
	return &agentApp{cfg: &agentConfig{AccessToken: "secret", FileTransferStateDir: t.TempDir()}}
}

func agentUploadRequest(t *testing.T, dir, name, policy, id, size, contents string) (*http.Request, []byte) {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	for _, field := range [][2]string{{"path", dir}, {"conflictPolicy", policy}, {"transferId", id}, {"size", size}} {
		if field[1] != "" {
			if err := w.WriteField(field[0], field[1]); err != nil {
				t.Fatal(err)
			}
		}
	}
	f, err := w.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(f, contents)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/files/upload", bytes.NewReader(body.Bytes()))
	r.Header.Set("Content-Type", w.FormDataContentType())
	return r, body.Bytes()
}

func runAgentUpload(t *testing.T, a *agentApp, dir, name, policy, id, size, contents string) (*httptest.ResponseRecorder, agentfiles.UploadResult) {
	t.Helper()
	r, _ := agentUploadRequest(t, dir, name, policy, id, size, contents)
	w := httptest.NewRecorder()
	a.handleFileUpload(w, r)
	var result agentfiles.UploadResult
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
	}
	return w, result
}

func agentTransferResponse(t *testing.T, a *agentApp, method, id string) (int, agentfiles.Transfer) {
	t.Helper()
	w := httptest.NewRecorder()
	a.handleFileTransfer(w, httptest.NewRequest(method, "/files/transfers/"+id, nil))
	var result agentfiles.Transfer
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
	}
	return w.Code, result
}

func assertNoAgentUploadTemps(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".opshub-upload-") {
			t.Fatalf("staging file left behind: %s", entry.Name())
		}
	}
}

func TestAgentDirectUploadPersistsActualResult(t *testing.T) {
	a, dir := newFileTestAgent(t), t.TempDir()
	w, result := runAgentUpload(t, a, dir, "中文 文件.txt", "rename", "upload-1", "7", "payload")
	if w.Code != http.StatusOK {
		t.Fatalf("upload: %d %s", w.Code, w.Body.String())
	}
	if result.Status != "uploaded" || result.TransferID != "upload-1" || result.RemotePath != filepath.Join(dir, "中文 文件.txt") || result.Size != 7 {
		t.Fatalf("unexpected result: %+v", result)
	}
	data, err := os.ReadFile(result.RemotePath)
	if err != nil || string(data) != "payload" {
		t.Fatalf("destination: %q %v", data, err)
	}
	assertNoAgentUploadTemps(t, dir)
	restarted := &agentApp{cfg: a.cfg}
	status, receipt := agentTransferResponse(t, restarted, http.MethodGet, "upload-1")
	if status != 200 || receipt.Status != "uploaded" || receipt.RemotePath != result.RemotePath {
		t.Fatalf("restart receipt: %+v", receipt)
	}
	_, receipt = agentTransferResponse(t, restarted, http.MethodDelete, "upload-1")
	if receipt.Status != "uploaded" {
		t.Fatalf("cancel after commit must preserve success: %+v", receipt)
	}
	w, _ = runAgentUpload(t, restarted, dir, "中文 文件.txt", "overwrite", "upload-1", "9", "different")
	if w.Code != http.StatusConflict {
		t.Fatalf("duplicate transfer: %d", w.Code)
	}
	data, _ = os.ReadFile(result.RemotePath)
	if string(data) != "payload" {
		t.Fatal("duplicate id overwrote destination")
	}
}

func TestAgentUploadConflictPolicies(t *testing.T) {
	for _, policy := range []string{"overwrite", "skip", "rename", "error"} {
		t.Run(policy, func(t *testing.T) {
			a, dir := newFileTestAgent(t), t.TempDir()
			original := filepath.Join(dir, "same.txt")
			if err := os.WriteFile(original, []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			w, result := runAgentUpload(t, a, dir, "same.txt", policy, "conflict", "3", "new")
			if policy == "error" {
				if w.Code != http.StatusConflict {
					t.Fatalf("expected conflict: %d %s", w.Code, w.Body.String())
				}
			} else if w.Code != 200 {
				t.Fatalf("upload: %d %s", w.Code, w.Body.String())
			}
			data, _ := os.ReadFile(original)
			want := "original"
			if policy == "overwrite" {
				want = "new"
			}
			if string(data) != want {
				t.Fatalf("original changed: %q", data)
			}
			if policy == "skip" && (result.Status != "skipped" || result.Size != 8) {
				t.Fatalf("skip result: %+v", result)
			}
			if policy == "rename" {
				if result.Filename != "same (1).txt" {
					t.Fatalf("rename result: %+v", result)
				}
				data, _ = os.ReadFile(result.RemotePath)
				if string(data) != "new" {
					t.Fatalf("renamed data: %q", data)
				}
			}
			assertNoAgentUploadTemps(t, dir)
		})
	}
}

func TestAgentUploadRejectsPartialAndMismatchedPayloads(t *testing.T) {
	for _, mode := range []string{"truncated-boundary", "size-mismatch", "extra-part"} {
		t.Run(mode, func(t *testing.T) {
			a, dir := newFileTestAgent(t), t.TempDir()
			path := filepath.Join(dir, "target.txt")
			_ = os.WriteFile(path, []byte("original"), 0600)
			size := "3"
			if mode == "size-mismatch" {
				size = "20"
			}
			r, data := agentUploadRequest(t, dir, "target.txt", "overwrite", "partial", size, "new")
			if mode == "truncated-boundary" {
				data = data[:len(data)-8]
				r.Body = io.NopCloser(bytes.NewReader(data))
				r.ContentLength = int64(len(data))
			}
			if mode == "extra-part" {
				var body bytes.Buffer
				writer := multipart.NewWriter(&body)
				_ = writer.WriteField("path", dir)
				_ = writer.WriteField("conflictPolicy", "overwrite")
				_ = writer.WriteField("transferId", "partial")
				file, _ := writer.CreateFormFile("file", "target.txt")
				_, _ = io.WriteString(file, "new")
				_ = writer.WriteField("size", "3")
				_ = writer.Close()
				r = httptest.NewRequest(http.MethodPost, "/files/upload", &body)
				r.Header.Set("Content-Type", writer.FormDataContentType())
			}
			w := httptest.NewRecorder()
			a.handleFileUpload(w, r)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("expected malformed: %d %s", w.Code, w.Body.String())
			}
			got, _ := os.ReadFile(path)
			if string(got) != "original" {
				t.Fatalf("incomplete upload replaced original: %q", got)
			}
			_, receipt := agentTransferResponse(t, a, http.MethodGet, "partial")
			if receipt.Status != "failed" {
				t.Fatalf("receipt: %+v", receipt)
			}
			assertNoAgentUploadTemps(t, dir)
		})
	}
}

func TestAgentUploadValidatesMetadataAndLimits(t *testing.T) {
	for _, tc := range []struct {
		name, size, id string
		status         int
	}{
		{"../escape", "1", "test", 400}, {`C:\escape`, "1", "test", 400}, {"CON.txt", "1", "test", 400}, {"normal.txt", strconv.FormatInt(agentfiles.MaxUploadBytes+1, 10), "test", 413}, {"normal.txt", "-1", "test", 400}, {"normal.txt", "1", "../bad", 400},
	} {
		t.Run(tc.name+tc.size+tc.id, func(t *testing.T) {
			a, dir := newFileTestAgent(t), t.TempDir()
			w, _ := runAgentUpload(t, a, dir, tc.name, "rename", tc.id, tc.size, "x")
			if w.Code != tc.status {
				t.Fatalf("expected %d: %d %s", tc.status, w.Code, w.Body.String())
			}
			entries, _ := os.ReadDir(dir)
			if len(entries) != 0 {
				t.Fatal("invalid upload created files")
			}
		})
	}
	a := newFileTestAgent(t)
	r, _ := agentUploadRequest(t, t.TempDir(), "large.txt", "rename", "large", "1", "x")
	r.ContentLength = agentfiles.MaxUploadBytes + agentfiles.MultipartOverheadBytes + 1
	w := httptest.NewRecorder()
	a.handleFileUpload(w, r)
	if w.Code != 413 {
		t.Fatalf("expected body limit rejection: %d", w.Code)
	}
}

func TestAgentConcurrentRenameDoesNotOverwrite(t *testing.T) {
	a, dir := newFileTestAgent(t), t.TempDir()
	var wg sync.WaitGroup
	results := make(chan agentfiles.UploadResult, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			content := strconv.Itoa(i)
			w, result := runAgentUpload(t, a, dir, "same.txt", "rename", "parallel-"+content, "1", content)
			if w.Code != 200 {
				t.Errorf("parallel upload: %d %s", w.Code, w.Body.String())
				return
			}
			results <- result
		}(i)
	}
	wg.Wait()
	close(results)
	paths, contents := make(map[string]bool), make(map[string]bool)
	for result := range results {
		if paths[result.RemotePath] {
			t.Fatal("duplicate path selected")
		}
		paths[result.RemotePath] = true
		data, err := os.ReadFile(result.RemotePath)
		if err != nil {
			t.Fatal(err)
		}
		contents[string(data)] = true
	}
	if len(paths) != 8 || len(contents) != 8 {
		t.Fatalf("uploads lost: paths=%d contents=%d", len(paths), len(contents))
	}
	assertNoAgentUploadTemps(t, dir)
}

func TestAgentCancelStopsStreamAndPreservesOriginal(t *testing.T) {
	a, dir := newFileTestAgent(t), t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "target.txt"), []byte("original"), 0600)
	reader, writer := io.Pipe()
	multipartWriter := multipart.NewWriter(writer)
	r := httptest.NewRequest(http.MethodPost, "/files/upload", reader)
	r.Header.Set("Content-Type", multipartWriter.FormDataContentType())
	requestDone := make(chan *httptest.ResponseRecorder, 1)
	go func() { w := httptest.NewRecorder(); a.handleFileUpload(w, r); requestDone <- w }()
	go func() {
		_ = multipartWriter.WriteField("path", dir)
		_ = multipartWriter.WriteField("transferId", "cancel-1")
		_ = multipartWriter.WriteField("conflictPolicy", "overwrite")
		file, err := multipartWriter.CreateFormFile("file", "target.txt")
		if err == nil {
			_, _ = io.WriteString(file, strings.Repeat("x", 8192))
		}
	}()
	deadline := time.Now().Add(3 * time.Second)
	for {
		code, _ := agentTransferResponse(t, a, http.MethodGet, "cancel-1")
		if code == 200 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("upload did not start")
		}
		time.Sleep(time.Millisecond)
	}
	code, result := agentTransferResponse(t, a, http.MethodDelete, "cancel-1")
	if code != 200 || result.Status != "cancelling" {
		t.Fatalf("cancel acknowledgement: %d %+v", code, result)
	}
	select {
	case response := <-requestDone:
		if response.Code != 409 {
			t.Fatalf("cancel response: %d %s", response.Code, response.Body.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cancel did not unblock read")
	}
	_ = writer.Close()
	_, result = agentTransferResponse(t, a, http.MethodGet, "cancel-1")
	if result.Status != "cancelled" {
		t.Fatalf("cancel result: %+v", result)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "target.txt"))
	if string(data) != "original" {
		t.Fatal("cancel changed original")
	}
	assertNoAgentUploadTemps(t, dir)
}

func TestAgentCapabilitiesAndTransferAuth(t *testing.T) {
	a := newFileTestAgent(t)
	for _, endpoint := range []struct {
		path    string
		handler http.HandlerFunc
	}{{"/files/capabilities", a.handleFileCapabilities}, {"/files/transfers/unknown", a.handleFileTransfer}, {"/files/upload", a.handleFileUpload}} {
		r := httptest.NewRequest(http.MethodGet, endpoint.path, nil)
		w := httptest.NewRecorder()
		a.requireAgentAuth(endpoint.handler)(w, r)
		if w.Code != 401 {
			t.Errorf("unauthenticated %s returned %d", endpoint.path, w.Code)
		}
	}
	r := httptest.NewRequest(http.MethodGet, "/files/capabilities", nil)
	r.Header.Set("Authorization", "Bearer secret")
	w := httptest.NewRecorder()
	a.requireAgentAuth(a.handleFileCapabilities)(w, r)
	var caps agentfiles.Capabilities
	_ = json.Unmarshal(w.Body.Bytes(), &caps)
	if w.Code != 200 || caps.ProtocolVersion != agentfiles.ProtocolVersion || !caps.ResumableUpload || !caps.RangeDownload || !caps.ReliableCommit || !caps.Cancel || !caps.Browse || caps.MaxUploadBytes != agentfiles.MaxUploadBytes {
		t.Fatalf("capabilities: %d %+v", w.Code, caps)
	}
	status, _ := agentTransferResponse(t, a, http.MethodDelete, "unknown")
	if status != 404 {
		t.Fatalf("unknown cancellation returned %d", status)
	}
}

func TestAgentCancelledContextDoesNotCommit(t *testing.T) {
	a, dir := newFileTestAgent(t), t.TempDir()
	r, _ := agentUploadRequest(t, dir, "cancel.txt", "rename", "cancelled", "3", "new")
	ctx, cancel := context.WithCancel(r.Context())
	cancel()
	r = r.WithContext(ctx)
	w := httptest.NewRecorder()
	a.handleFileUpload(w, r)
	if w.Code != 409 {
		t.Fatalf("cancelled request: %d %s", w.Code, w.Body.String())
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Fatal("cancelled request wrote files")
	}
}

func TestAgentHTTPCancelUnblocksStalledSender(t *testing.T) {
	a, dir := newFileTestAgent(t), t.TempDir()
	originalPath := filepath.Join(dir, "stalled.txt")
	if err := os.WriteFile(originalPath, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/files/upload", a.requireAgentAuth(a.handleFileUpload))
	mux.HandleFunc("/files/transfers/", a.requireAgentAuth(a.handleFileTransfer))
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	conn, err := net.Dial("tcp", server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	var prefix bytes.Buffer
	multipartWriter := multipart.NewWriter(&prefix)
	for _, field := range [][2]string{{"path", dir}, {"transferId", "stalled-http"}, {"conflictPolicy", "overwrite"}} {
		if err := multipartWriter.WriteField(field[0], field[1]); err != nil {
			t.Fatal(err)
		}
	}
	file, err := multipartWriter.CreateFormFile("file", "stalled.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(file, strings.Repeat("x", 8192))
	// Keep the connection open without finishing the body. A synthetic pipe
	// does not reproduce net/http's request-body Read/Close locking behavior.
	header := "POST /files/upload HTTP/1.1\r\nHost: localhost\r\nAuthorization: Bearer secret\r\nContent-Type: " + multipartWriter.FormDataContentType() + "\r\nContent-Length: 1000000\r\n\r\n"
	if _, err := io.WriteString(conn, header+prefix.String()); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		code, _ := agentTransferResponse(t, a, http.MethodGet, "stalled-http")
		if code == 200 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("HTTP upload did not start")
		}
		time.Sleep(time.Millisecond)
	}
	client := &http.Client{Timeout: 2 * time.Second}
	req, _ := http.NewRequest(http.MethodDelete, server.URL+"/files/transfers/stalled-http", nil)
	req.Header.Set("Authorization", "Bearer secret")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("cancel blocked behind stalled upload: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("cancel status: %d", resp.StatusCode)
	}
	deadline = time.Now().Add(3 * time.Second)
	for {
		_, receipt := agentTransferResponse(t, a, http.MethodGet, "stalled-http")
		if receipt.Status == "cancelled" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("stalled transfer did not finish cancellation: %+v", receipt)
		}
		time.Sleep(time.Millisecond)
	}
	data, err := os.ReadFile(originalPath)
	if err != nil || string(data) != "original" {
		t.Fatalf("cancel changed original: %q %v", data, err)
	}
	assertNoAgentUploadTemps(t, dir)
}

func TestAgentFileDownloadSupportsRangeAndIfRange(t *testing.T) {
	a, dir := newFileTestAgent(t), t.TempDir()
	filePath := filepath.Join(dir, "patch.msu")
	content := []byte("0123456789abcdefghijklmnopqrstuvwxyz")
	if err := os.WriteFile(filePath, content, 0600); err != nil {
		t.Fatal(err)
	}

	// Full GET returns 200 OK + ETag + Accept-Ranges: bytes
	req := httptest.NewRequest(http.MethodGet, "/files/download?path="+filePath, nil)
	w := httptest.NewRecorder()
	a.handleFileDownload(w, req)
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), content) {
		t.Fatalf("full download failed: %d %q", w.Code, w.Body.String())
	}
	etag := w.Header().Get("ETag")
	if etag == "" || w.Header().Get("Accept-Ranges") != "bytes" {
		t.Fatalf("missing ETag or Accept-Ranges: %v", w.Header())
	}

	// Range GET with matching If-Range returns 206 Partial Content from exact byte offset
	req = httptest.NewRequest(http.MethodGet, "/files/download?path="+filePath, nil)
	req.Header.Set("Range", "bytes=10-")
	req.Header.Set("If-Range", etag)
	w = httptest.NewRecorder()
	a.handleFileDownload(w, req)
	if w.Code != http.StatusPartialContent || string(w.Body.Bytes()) != "abcdefghijklmnopqrstuvwxyz" {
		t.Fatalf("range download failed: %d %q", w.Code, w.Body.String())
	}

	// Range GET with mismatched If-Range falls back to 200 OK full payload
	req = httptest.NewRequest(http.MethodGet, "/files/download?path="+filePath, nil)
	req.Header.Set("Range", "bytes=10-")
	req.Header.Set("If-Range", `"stale-etag"`)
	w = httptest.NewRecorder()
	a.handleFileDownload(w, req)
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), content) {
		t.Fatalf("If-Range mismatch expected 200 full body, got %d %q", w.Code, w.Body.String())
	}
}
