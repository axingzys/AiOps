package asset

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentprocess"
)

func TestPreviewAgentProcessesUsesAuthenticatedDirectTransport(t *testing.T) {
	key := []byte("process-preview-key")
	sealed, err := encryptAgentSecret(key, "preview-token")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != agentprocess.PreviewPath || r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer preview-token" {
			t.Errorf("unexpected authenticated request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var request agentprocess.Request
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.NameRegex != "^java$" || request.CmdlineRegex != "twms" {
			t.Errorf("wrong matching request: %#v %v", request, err)
		}
		_ = json.NewEncoder(w).Encode(agentprocess.Result{Complete: true, Count: 45, CollectedAt: time.Now()})
	}))
	defer server.Close()
	uc := &HostUseCase{agentRepo: &fakeSnapshotAgentRepo{item: &AssetAgent{AccessToken: sealed, LastEndpoint: server.URL}}, agentSecretKey: key}
	result, err := uc.PreviewAgentProcesses(context.Background(), &Host{}, agentprocess.Request{NameRegex: "^java$", CmdlineRegex: "twms"})
	if err != nil || !result.Complete || result.Count != 45 {
		t.Fatalf("preview result=%#v err=%v", result, err)
	}
}

func TestPreviewAgentProcessesRejectsLegacyAndIncompleteResponses(t *testing.T) {
	for _, test := range []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"legacy", http.StatusNotFound, "not found", ErrAgentProcessPreviewUnsupported},
		{"partial", http.StatusOK, `{"complete":false,"count":6}`, ErrAgentProcessPreviewIncomplete},
		{"collection error", http.StatusUnprocessableEntity, "incomplete", ErrAgentProcessPreviewIncomplete},
		{"missing timestamp", http.StatusOK, `{"complete":true,"count":45}`, ErrAgentProcessPreviewIncomplete},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(test.status)
				_, _ = w.Write([]byte(test.body))
			}))
			defer server.Close()
			key := []byte("test-key")
			sealed, _ := encryptAgentSecret(key, "token")
			uc := &HostUseCase{agentRepo: &fakeSnapshotAgentRepo{item: &AssetAgent{AccessToken: sealed, LastEndpoint: server.URL}}, agentSecretKey: key}
			_, err := uc.PreviewAgentProcesses(context.Background(), &Host{}, agentprocess.Request{NameRegex: "java"})
			if !errors.Is(err, test.want) {
				t.Fatalf("got %v want %v", err, test.want)
			}
		})
	}
}
