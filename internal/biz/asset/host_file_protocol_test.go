package asset

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentfiles"
	"gorm.io/gorm"
)

func reliableTestFileCapabilities() agentfiles.Capabilities {
	return agentfiles.Capabilities{ProtocolVersion: 2, Browse: true, Upload: true, Download: true, ReliableCommit: true, Status: true, Cancel: true, MaxUploadBytes: HostFileMaxUploadBytes}
}

func newFileProtocolUseCase(t *testing.T, endpoint string, mode string) *HostUseCase {
	t.Helper()
	address, port := splitTestServerHostPort(t, endpoint)
	key := []byte("file-test-secret")
	token, err := encryptAgentSecret(key, "file-test-token")
	if err != nil {
		t.Fatal(err)
	}
	return &HostUseCase{
		hostRepo:       &capabilityHostRepo{host: &Host{Model: gorm.Model{ID: 12}, OSType: OSTypeWindows, IP: address, ManagementMode: mode}},
		agentRepo:      &fakeSnapshotAgentRepo{item: &AssetAgent{HostID: 12, ListenPort: port, AccessToken: token}},
		agentSecretKey: key,
	}
}

func TestAgentV2UploadUsesRemoteCommitResultAndMetadataFirst(t *testing.T) {
	var parts []string
	var fields = make(map[string]string)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer file-test-token" {
			t.Error("missing agent authorization")
		}
		switch r.URL.Path {
		case "/files/capabilities":
			_ = json.NewEncoder(w).Encode(reliableTestFileCapabilities())
		case "/files/upload":
			multi, err := r.MultipartReader()
			if err != nil {
				t.Error(err)
				return
			}
			for {
				part, err := multi.NextPart()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Error(err)
					return
				}
				parts = append(parts, part.FormName())
				data, _ := io.ReadAll(part)
				fields[part.FormName()] = string(data)
				if part.FormName() == "file" && part.FileName() != "release.zip" {
					t.Errorf("backend must not rename based on a stale snapshot: %q", part.FileName())
				}
			}
			_ = json.NewEncoder(w).Encode(agentfiles.UploadResult{Status: "uploaded", TransferID: fields["transferId"], Filename: "release (4).zip", RemotePath: `D:\Deploy\release (4).zip`, Size: 7, ConflictPolicy: "rename", Transport: "agent", Atomic: false})
		default:
			t.Errorf("unexpected request: %s (v2 must not list target names)", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	uc := newFileProtocolUseCase(t, server.URL, ManagementModeWinRM)
	result, err := uc.UploadFileWithOptions(context.Background(), 12, strings.NewReader("payload"), `D:\Deploy`, "release.zip", "rename", HostFileUploadOptions{TransferID: "session_12_upload_1", Size: 7, RequireReliable: true})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(parts, []string{"path", "conflictPolicy", "transferId", "size", "file"}) {
		t.Fatalf("metadata ordering = %v", parts)
	}
	if fields["path"] != `D:\Deploy` || fields["conflictPolicy"] != "rename" || fields["size"] != "7" || fields["file"] != "payload" {
		t.Fatalf("incorrect metadata/payload: %v", fields)
	}
	if result.Filename != "release (4).zip" || result.RemotePath != `D:\Deploy\release (4).zip` || result.Size != 7 || result.TransferID != "session_12_upload_1" || result.Atomic {
		t.Fatalf("incorrect commit result: %+v", result)
	}
}

func TestAgentFileTransportIsIndependentOfManagementMode(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/files/capabilities":
			_ = json.NewEncoder(w).Encode(reliableTestFileCapabilities())
		case "/files":
			_ = json.NewEncoder(w).Encode([]*HostFileEntry{{Name: "Deploy", Path: `D:\Deploy`, IsDir: true}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	for _, mode := range []string{ManagementModeAgent, ManagementModeWinRM, ManagementModeSSH} {
		t.Run(mode, func(t *testing.T) {
			uc := newFileProtocolUseCase(t, server.URL, mode)
			caps, err := uc.FileCapabilities(context.Background(), 12)
			if err != nil || !caps.ReliableCommit {
				t.Fatalf("capabilities=%+v error=%v", caps, err)
			}
			entries, err := uc.ListFiles(context.Background(), 12, `D:\`)
			if err != nil || len(entries) != 1 || entries[0].Name != "Deploy" {
				t.Fatalf("list files=%+v error=%v", entries, err)
			}
		})
	}
}

func TestAgentFileMissingBindingHasClearError(t *testing.T) {
	uc := &HostUseCase{hostRepo: &capabilityHostRepo{host: &Host{OSType: OSTypeWindows, ManagementMode: ManagementModeWinRM}}}
	_, err := uc.ListFiles(context.Background(), 12, `D:\`)
	if !errors.Is(err, ErrHostFileAgentUnavailable) {
		t.Fatalf("expected unavailable agent, got %v", err)
	}
}

func TestAgentV1CompatibilityAndReliableGate(t *testing.T) {
	var uploads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/files/capabilities":
			http.NotFound(w, r)
		case "/files":
			_ = json.NewEncoder(w).Encode([]*HostFileEntry{})
		case "/files/upload":
			uploads.Add(1)
			_, _ = io.Copy(io.Discard, r.Body)
			_, _ = io.WriteString(w, "ok")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	uc := newFileProtocolUseCase(t, server.URL, ManagementModeWinRM)
	_, err := uc.UploadFileWithOptions(context.Background(), 12, strings.NewReader("data"), `C:\`, "file.txt", "rename", HostFileUploadOptions{Size: 4, RequireReliable: true})
	if !errors.Is(err, ErrHostFileAgentUpgradeRequired) || uploads.Load() != 0 {
		t.Fatalf("reliable upload fell back: err=%v uploads=%d", err, uploads.Load())
	}
	result, err := uc.UploadFile(context.Background(), 12, strings.NewReader("data"), `C:\`, "file.txt", "rename")
	if err != nil || result.Atomic || result.Status != "uploaded" || uploads.Load() != 1 {
		t.Fatalf("legacy upload failed: result=%+v err=%v uploads=%d", result, err, uploads.Load())
	}
}

func TestAgentV2TransferQueriesPreserveFinalStateOnCancel(t *testing.T) {
	var deletes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/files/capabilities" {
			_ = json.NewEncoder(w).Encode(reliableTestFileCapabilities())
			return
		}
		if r.URL.Path == "/files/transfers/missing" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Path != "/files/transfers/done" {
			t.Errorf("unexpected transfer path %q", r.URL.Path)
		}
		if r.Method == http.MethodDelete {
			deletes.Add(1)
		}
		_ = json.NewEncoder(w).Encode(agentfiles.Transfer{UploadResult: agentfiles.UploadResult{Status: "uploaded", TransferID: "done", Filename: "file.txt", RemotePath: `D:\file.txt`, Size: 7}})
	}))
	defer server.Close()
	uc := newFileProtocolUseCase(t, server.URL, ManagementModeWinRM)
	result, err := uc.CancelFileTransfer(context.Background(), 12, "done")
	if err != nil || result.Status != "uploaded" || deletes.Load() != 1 {
		t.Fatalf("cancel lost committed outcome: result=%+v err=%v", result, err)
	}
	_, err = uc.GetFileTransfer(context.Background(), 12, "missing")
	if !errors.Is(err, ErrHostFileTransferNotFound) {
		t.Fatalf("missing transfer err=%v", err)
	}
	_, err = uc.GetFileTransfer(context.Background(), 12, "../done")
	if !errors.Is(err, ErrHostFileInvalidRequest) {
		t.Fatalf("unsafe transfer ID accepted: %v", err)
	}
}

func TestAgentV2UploadRejectsMismatchAndLimitBeforeCommit(t *testing.T) {
	for _, test := range []struct {
		name    string
		payload string
		size    int64
		limit   int64
		want    error
	}{
		{"short", "abc", 4, 10, ErrHostFileInvalidRequest},
		{"long", "abcd", 3, 10, ErrHostFileInvalidRequest},
		{"limit", "abcd", -1, 3, ErrHostFileUploadTooLarge},
	} {
		t.Run(test.name, func(t *testing.T) {
			var complete atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				multi, err := r.MultipartReader()
				if err != nil {
					return
				}
				for {
					part, err := multi.NextPart()
					if err == io.EOF {
						complete.Store(true)
						break
					}
					if err != nil {
						break
					}
					if _, err := io.Copy(io.Discard, part); err != nil {
						break
					}
				}
				http.Error(w, "incomplete upload", http.StatusBadRequest)
			}))
			defer server.Close()
			_, err := uploadFileViaAgentV2(context.Background(), agentFileEndpoint{address: server.URL, token: "token"}, strings.NewReader(test.payload), `D:\`, "file.txt", HostFileConflictPolicyRename, HostFileUploadOptions{Size: test.size}, test.limit)
			if !errors.Is(err, test.want) {
				t.Fatalf("error=%v want %v", err, test.want)
			}
			if complete.Load() {
				t.Fatal("invalid payload was finalized")
			}
		})
	}
}

func TestAgentV2UploadLostReceiptIsUnknown(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		conn, _, _ := w.(http.Hijacker).Hijack()
		_ = conn.Close()
	}))
	defer server.Close()
	_, err := uploadFileViaAgentV2(context.Background(), agentFileEndpoint{address: server.URL, token: "token"}, bytes.NewReader([]byte("data")), `D:\`, "file.txt", HostFileConflictPolicyRename, HostFileUploadOptions{TransferID: "lost", Size: 4}, 20)
	if !errors.Is(err, ErrHostFileOutcomeUnknown) || calls.Load() != 1 {
		t.Fatalf("lost receipt error=%v calls=%d", err, calls.Load())
	}
}

func TestAgentV2UploadCancellationStopsStream(t *testing.T) {
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		_, _ = io.Copy(io.Discard, r.Body)
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pr, pw := io.Pipe()
	defer pr.Close()
	defer pw.Close()
	done := make(chan error, 1)
	go func() {
		_, err := uploadFileViaAgentV2(ctx, agentFileEndpoint{address: server.URL, token: "token"}, pr, `D:\`, "file.txt", HostFileConflictPolicyRename, HostFileUploadOptions{Size: -1}, 20)
		done <- err
	}()
	<-started
	cancel()
	_ = pw.CloseWithError(context.Canceled)
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel error=%v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("upload did not stop after cancellation")
	}
}

func TestAgentCapabilitiesProbeFallsBackBeforeUpload(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(reliableTestFileCapabilities())
	}))
	defer server.Close()
	stale := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "old endpoint", http.StatusUnauthorized)
	}))
	defer stale.Close()
	uc := newFileProtocolUseCase(t, server.URL, ManagementModeWinRM)
	uc.agentRepo.(*fakeSnapshotAgentRepo).item.LastEndpoint = stale.URL
	caps, err := uc.FileCapabilities(context.Background(), 12)
	if err != nil || !caps.ReliableCommit {
		t.Fatalf("live fallback failed: caps=%+v err=%v", caps, err)
	}
}

func TestAgentV2AdvertisedLimitRejectsBeforeSendingBody(t *testing.T) {
	var uploads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/files/capabilities" {
			caps := reliableTestFileCapabilities()
			caps.MaxUploadBytes = 3
			_ = json.NewEncoder(w).Encode(caps)
			return
		}
		uploads.Add(1)
	}))
	defer server.Close()
	uc := newFileProtocolUseCase(t, server.URL, ManagementModeWinRM)
	reader := strings.NewReader("data")
	_, err := uc.UploadFileWithOptions(context.Background(), 12, reader, `D:\`, "file.txt", "rename", HostFileUploadOptions{Size: 4, RequireReliable: true})
	if !errors.Is(err, ErrHostFileUploadTooLarge) || uploads.Load() != 0 || reader.Len() != 4 {
		t.Fatalf("size preflight failed err=%v uploads=%d remaining=%d", err, uploads.Load(), reader.Len())
	}
}

func TestAgentV2RejectsForgedReceiptAndMapsConflict(t *testing.T) {
	for _, test := range []struct {
		name string
		code int
		body string
		want error
	}{
		{"wrong id", 200, `{"status":"uploaded","transferId":"other","filename":"file.txt","remotePath":"D:\\file.txt","size":4}`, ErrHostFileOutcomeUnknown},
		{"plain response", 200, "ok", ErrHostFileOutcomeUnknown},
		{"conflict", 409, "transfer already exists", ErrHostFileConflict},
		{"limit", 413, "too large", ErrHostFileUploadTooLarge},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				w.WriteHeader(test.code)
				_, _ = io.WriteString(w, test.body)
			}))
			defer server.Close()
			_, err := uploadFileViaAgentV2(context.Background(), agentFileEndpoint{address: server.URL, token: "token"}, strings.NewReader("data"), `D:\`, "file.txt", HostFileConflictPolicyRename, HostFileUploadOptions{TransferID: "expected", Size: 4}, 20)
			if !errors.Is(err, test.want) {
				t.Fatalf("error=%v want=%v", err, test.want)
			}
		})
	}
}

func TestReliableUploadCannotFallBackToSSH(t *testing.T) {
	uc := &HostUseCase{hostRepo: &capabilityHostRepo{host: &Host{OSType: OSTypeLinux, ManagementMode: ManagementModeSSH}}}
	_, err := uc.UploadFileWithOptions(context.Background(), 12, strings.NewReader("data"), "/tmp", "file.txt", "rename", HostFileUploadOptions{Size: 4, RequireReliable: true})
	if !errors.Is(err, ErrHostFileInvalidRequest) {
		t.Fatalf("reliable upload should require Windows Agent, got %v", err)
	}
}
