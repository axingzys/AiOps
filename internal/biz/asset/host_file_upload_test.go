package asset

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestParseHostFileConflictPolicy(t *testing.T) {
	tests := []struct {
		input string
		want  HostFileConflictPolicy
	}{
		{"", HostFileConflictPolicyError},
		{" ERROR ", HostFileConflictPolicyError},
		{"overwrite", HostFileConflictPolicyOverwrite},
		{"rename", HostFileConflictPolicyRename},
		{"skip", HostFileConflictPolicySkip},
	}
	for _, test := range tests {
		got, err := ParseHostFileConflictPolicy(test.input)
		if err != nil || got != test.want {
			t.Fatalf("ParseHostFileConflictPolicy(%q) = %q, %v; want %q", test.input, got, err, test.want)
		}
	}
	if _, err := ParseHostFileConflictPolicy("replace"); !errors.Is(err, ErrHostFileInvalidRequest) {
		t.Fatalf("expected invalid request error, got %v", err)
	}
}

func TestSanitizeHostUploadFilenameRejectsPathsAndControls(t *testing.T) {
	invalid := []string{"", ".", "..", "../secret", `folder\secret`, "bad\x00name", "bad\nname"}
	for _, value := range invalid {
		if _, err := SanitizeHostUploadFilename(value); !errors.Is(err, ErrHostFileInvalidRequest) {
			t.Errorf("expected %q to be rejected, got %v", value, err)
		}
	}
	if got, err := SanitizeHostUploadFilename(" release.tar.gz "); err != nil || got != "release.tar.gz" {
		t.Fatalf("unexpected sanitized filename %q, %v", got, err)
	}
}

func TestHostUploadLimitReaderReturnsExplicitError(t *testing.T) {
	data, err := io.ReadAll(newHostUploadLimitReader(bytes.NewBufferString("1234"), 3))
	if string(data) != "123" {
		t.Fatalf("unexpected limited data %q", data)
	}
	if !errors.Is(err, ErrHostFileUploadTooLarge) {
		t.Fatalf("expected upload-too-large error, got %v", err)
	}
}

func TestResolveAgentUploadName(t *testing.T) {
	entries := []*HostFileEntry{
		{Name: "release.tar.gz"},
		{Name: "release (1).tar.gz"},
	}

	if _, _, err := resolveAgentUploadName(entries, "release.tar.gz", HostFileConflictPolicyError, false); !errors.Is(err, ErrHostFileConflict) {
		t.Fatalf("expected conflict error, got %v", err)
	}
	name, exists, err := resolveAgentUploadName(entries, "release.tar.gz", HostFileConflictPolicyRename, false)
	if err != nil || exists || name != "release (2).tar.gz" {
		t.Fatalf("unexpected rename result name=%q exists=%v err=%v", name, exists, err)
	}
	name, exists, err = resolveAgentUploadName(entries, "RELEASE.TAR.GZ", HostFileConflictPolicySkip, true)
	if err != nil || !exists || name != "RELEASE.TAR.GZ" {
		t.Fatalf("unexpected case-insensitive skip result name=%q exists=%v err=%v", name, exists, err)
	}
}

func TestAgentUploadSkipDoesNotSendFile(t *testing.T) {
	postCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode([]*HostFileEntry{{Name: "release.tar.gz"}})
		case http.MethodPost:
			postCount++
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer server.Close()

	result, err := (&HostUseCase{}).uploadFileViaAgentWithAuth(
		context.Background(), agentFileEndpoint{address: server.URL, token: "token"}, &Host{OSType: OSTypeWindows},
		bytes.NewBufferString("payload"), `C:\deploy`, "release.tar.gz", HostFileConflictPolicySkip,
	)
	if err != nil {
		t.Fatalf("unexpected upload error: %v", err)
	}
	if result.Status != "skipped" || result.Atomic || postCount != 0 {
		t.Fatalf("unexpected result: %+v postCount=%d", result, postCount)
	}
}

func TestAgentUploadRenameForwardsPolicyAndFinalName(t *testing.T) {
	var uploadedName, forwardedPolicy string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode([]*HostFileEntry{
				{Name: "release.tar.gz"},
				{Name: "release (1).tar.gz"},
			})
		case http.MethodPost:
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			forwardedPolicy = r.FormValue("conflictPolicy")
			file, header, err := r.FormFile("file")
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			defer file.Close()
			uploadedName = header.Filename
			payload, _ := io.ReadAll(file)
			if string(payload) != "payload" {
				http.Error(w, "unexpected payload", http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer server.Close()

	result, err := (&HostUseCase{}).uploadFileViaAgentWithAuth(
		context.Background(), agentFileEndpoint{address: server.URL, token: "token"}, &Host{OSType: OSTypeWindows},
		bytes.NewBufferString("payload"), `C:\deploy`, "release.tar.gz", HostFileConflictPolicyRename,
	)
	if err != nil {
		t.Fatalf("unexpected upload error: %v", err)
	}
	if uploadedName != "release (2).tar.gz" || forwardedPolicy != "rename" {
		t.Fatalf("unexpected forwarded upload name=%q policy=%q", uploadedName, forwardedPolicy)
	}
	if result.Filename != uploadedName || result.RemotePath != `C:\deploy\release (2).tar.gz` || result.Atomic {
		t.Fatalf("unexpected result: %+v", result)
	}
}
