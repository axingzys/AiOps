package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"regexp"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/pkg/agentprocess"
)

func TestProcessPreviewChild(t *testing.T) {
	if os.Getenv("OPSHUB_AGENT_PROCESS_PREVIEW_CHILD") != "1" {
		return
	}
	fmt.Println("ready")
	for {
		time.Sleep(time.Second)
	}
}

func TestProcessPreviewScansAllMatchingProcesses(t *testing.T) {
	marker := "opshub-preview-" + uuid.NewString()
	for i := 0; i < 2; i++ {
		child := exec.Command(os.Args[0], "-test.run=^TestProcessPreviewChild$", "--", marker)
		child.Env = append(os.Environ(), "OPSHUB_AGENT_PROCESS_PREVIEW_CHILD=1")
		output, err := child.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = child.Process.Kill(); _ = child.Wait() })
		if !bufio.NewScanner(output).Scan() {
			t.Fatal("child process did not become ready")
		}
	}
	request := agentprocess.Request{CmdlineRegex: regexp.QuoteMeta(marker)}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result, err := collectProcessPreview(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Complete || result.Count != 2 || result.CollectedAt.IsZero() {
		t.Fatalf("unexpected full count: %#v", result)
	}
	if result.CPUPercent != nil || result.MemoryPercent != nil {
		t.Fatal("count preview collected unrequested usage")
	}
	app := &agentApp{cfg: &agentConfig{AccessToken: "test-token"}}
	body, _ := json.Marshal(request)
	r := httptest.NewRequest(http.MethodPost, agentprocess.PreviewPath, bytes.NewReader(body))
	r.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()
	app.requireAgentAuth(app.handleProcessPreview)(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("preview HTTP status=%d body=%s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || result.Count != 2 {
		t.Fatalf("HTTP preview did not return the full count: %v %#v", err, result)
	}
}

func TestProcessPreviewRejectsUnauthorizedInvalidAndCanceledRequests(t *testing.T) {
	app := &agentApp{cfg: &agentConfig{AccessToken: "test-token"}}
	for _, test := range []struct {
		name, method, body, token string
		status                    int
	}{
		{"unauthorized", http.MethodPost, `{"nameRegex":"java"}`, "wrong", http.StatusUnauthorized},
		{"method", http.MethodGet, "", "test-token", http.StatusMethodNotAllowed},
		{"empty", http.MethodPost, `{}`, "test-token", http.StatusBadRequest},
		{"regex", http.MethodPost, `{"nameRegex":"["}`, "test-token", http.StatusBadRequest},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := httptest.NewRequest(test.method, agentprocess.PreviewPath, bytes.NewBufferString(test.body))
			r.Header.Set("Authorization", "Bearer "+test.token)
			w := httptest.NewRecorder()
			app.requireAgentAuth(app.handleProcessPreview)(w, r)
			if w.Code != test.status {
				t.Fatalf("status=%d want=%d", w.Code, test.status)
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := collectProcessPreview(ctx, agentprocess.Request{NameRegex: "java"}); err == nil {
		t.Fatal("canceled collection was accepted")
	}
	app.processPreviewOnce.Do(func() { app.processPreviewGate = make(chan struct{}, 1) })
	app.processPreviewGate <- struct{}{}
	r := httptest.NewRequest(http.MethodPost, agentprocess.PreviewPath, bytes.NewBufferString(`{"nameRegex":"java"}`)).WithContext(ctx)
	w := httptest.NewRecorder()
	app.handleProcessPreview(w, r)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("busy canceled request returned %d", w.Code)
	}
}
