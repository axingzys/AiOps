package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/ydcloud-dy/opshub/pkg/agentlogs"
)

type capturedLogPushServer struct {
	srv      *httptest.Server
	mu       sync.Mutex
	messages []string
}

func newCapturedLogPushServer(t *testing.T) *capturedLogPushServer {
	t.Helper()
	c := &capturedLogPushServer{}
	c.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/push") {
			var payload struct {
				Streams []struct {
					Stream map[string]string `json:"stream"`
					Values [][2]string       `json:"values"`
				} `json:"streams"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			c.mu.Lock()
			for _, st := range payload.Streams {
				for _, v := range st.Values {
					c.messages = append(c.messages, v[1])
				}
			}
			c.mu.Unlock()
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0}`))
	}))
	t.Cleanup(c.srv.Close)
	return c
}

func TestApplicationLogWorkerDoesNotSkipLinesWhenSiblingFileMissing(t *testing.T) {
	logDir := t.TempDir()
	stateRoot := t.TempDir()
	accessPath := filepath.Join(logDir, "access.log")
	errorPath := filepath.Join(logDir, "error.log")

	if err := os.WriteFile(accessPath, nil, 0644); err != nil {
		t.Fatal(err)
	}

	collector := newCapturedLogPushServer(t)
	src := agentlogs.Source{
		ID:          1,
		Application: "gateway",
		Directory:   logDir,
		Files:       []string{"access.log", "error.log"},
		Format:      "line",
	}
	src.Revision = agentlogs.Revision(src)

	w := &applicationLogWorker{
		source:  src,
		http:    &applicationLogHTTP{base: collector.srv.URL, token: "t", version: "test", client: collector.srv.Client()},
		dir:     filepath.Join(stateRoot, "1"),
		budget:  newApplicationLogHostBudget(stateRoot),
		readers: map[string]*applicationLogReader{},
	}
	t.Cleanup(func() {
		for _, r := range w.readers {
			_ = r.file.Close()
		}
	})
	if err := w.load(); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	// Initial step while error.log is still missing
	w.step(ctx)

	// Write 2 lines (8 bytes) to access.log before error.log exists
	if err := os.WriteFile(accessPath, []byte("a1\na2\n"), 0644); err != nil {
		t.Fatal(err)
	}
	// Now error.log appears
	if err := os.WriteFile(errorPath, nil, 0644); err != nil {
		t.Fatal(err)
	}

	// Step twice: read & commit -> upload
	w.step(ctx)
	w.step(ctx)

	collector.mu.Lock()
	got := append([]string(nil), collector.messages...)
	collector.mu.Unlock()

	if len(got) != 2 || got[0] != "a1" || got[1] != "a2" {
		t.Fatalf("expected 2 lines [a1 a2] from access.log without skipping, got %v", got)
	}
}

func TestApplicationLogWorkerSplitsDenseShortLinesWithoutStoragePause(t *testing.T) {
	logDir := t.TempDir()
	stateRoot := t.TempDir()
	appPath := filepath.Join(logDir, "app.log")
	if err := os.WriteFile(appPath, nil, 0644); err != nil {
		t.Fatal(err)
	}

	collector := newCapturedLogPushServer(t)
	src := agentlogs.Source{
		ID:          2,
		Application: "dense-app",
		Directory:   logDir,
		Files:       []string{"app.log"},
		Format:      "line",
	}
	src.Revision = agentlogs.Revision(src)

	budget := newApplicationLogHostBudget(stateRoot)
	// Raise rate limiter burst in unit test so 90,000 lines test completes in <1s without wall-clock waiting
	budget.reads.SetLimit(100 << 20)
	budget.reads.SetBurst(100 << 20)

	w := &applicationLogWorker{
		source:  src,
		http:    &applicationLogHTTP{base: collector.srv.URL, token: "t", version: "test", client: collector.srv.Client()},
		dir:     filepath.Join(stateRoot, "2"),
		budget:  budget,
		readers: map[string]*applicationLogReader{},
	}
	t.Cleanup(func() {
		for _, r := range w.readers {
			_ = r.file.Close()
		}
	})
	if err := w.load(); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	w.step(ctx)

	const totalLines = 90000
	payload := strings.Repeat("ok\n", totalLines) // 270,000 bytes > 256 KiB CatchupReadBudget
	if err := os.WriteFile(appPath, []byte(payload), 0644); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 80; i++ {
		w.step(ctx)
		if w.storageFailed {
			t.Fatalf("worker entered storageFailed on step %d: %s", i, w.lastIssue)
		}
		collector.mu.Lock()
		done := len(collector.messages) >= totalLines && w.pendingBatches == 0
		collector.mu.Unlock()
		if done {
			break
		}
	}

	collector.mu.Lock()
	gotCount := len(collector.messages)
	collector.mu.Unlock()
	if gotCount != totalLines {
		t.Fatalf("expected all %d dense short lines to be uploaded without loss or duplication, got %d (pendingBatches=%d issue=%q)", totalLines, gotCount, w.pendingBatches, w.lastIssue)
	}
}
