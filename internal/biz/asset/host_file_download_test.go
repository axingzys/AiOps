package asset

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAgentDesktopDownloadPreservesLengthAndDetectsTruncation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer private-test-token" || r.URL.Query().Get("path") != `D:\发布包.zip` {
			t.Error("invalid request metadata")
			http.Error(w, "unauthorized", 401)
			return
		}
		w.Header().Set("Content-Length", "100")
		_, _ = io.WriteString(w, "partial")
	}))
	defer server.Close()
	reader, size, err := openAgentFileDownload(context.Background(), agentFileEndpoint{address: server.URL, token: "private-test-token"}, `D:\发布包.zip`)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if size != 100 {
		t.Fatalf("wrong original size: %d", size)
	}
	_, err = io.ReadAll(reader)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated download appeared successful: %v", err)
	}
}

func TestAgentDesktopDownloadRejectsErrorAndMissingLength(t *testing.T) {
	for _, mode := range []string{"missing-length", "denied"} {
		t.Run(mode, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if mode == "denied" {
					http.Error(w, "access denied", 403)
					return
				}
				w.(http.Flusher).Flush()
				_, _ = io.WriteString(w, strings.Repeat("x", 10))
			}))
			defer server.Close()
			reader, _, err := openAgentFileDownload(context.Background(), agentFileEndpoint{address: server.URL, token: "test"}, "D:\\test.txt")
			if reader != nil {
				reader.Close()
				t.Fatal("invalid download exposed as a file")
			}
			if err == nil {
				t.Fatal("expected invalid download error")
			}
		})
	}
}
