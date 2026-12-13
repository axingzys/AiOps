package middleware

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestStreamingFileAuditUsesExplicitMetadataWithoutReadingPayload(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			body := &auditTrackingReadCloser{reader: strings.NewReader("secret-file-content")}
			c.Request = httptest.NewRequest(method, "/api/v1/desktop-sessions/11/files/upload", body)
			c.Request.Header.Set("Content-Type", "multipart/form-data; boundary=unused")
			SetFileTransferAuditMetadata(c, FileTransferAuditMetadata{HostID: 97, SessionID: 11, TransferID: "receipt", Path: `D:\Deploy\发布包.zip`, Size: 42, Status: "uploaded", Error: "token=private-value"})
			raw := getRequestParams(c, nil)
			if body.reads != 0 || strings.Contains(raw, "secret-file-content") || strings.Contains(raw, "private-value") {
				t.Fatal("audit read payload or exposed a secret")
			}
			var metadata FileTransferAuditMetadata
			if err := json.Unmarshal([]byte(raw), &metadata); err != nil {
				t.Fatal(err)
			}
			if metadata.HostID != 97 || metadata.SessionID != 11 || metadata.Status != "uploaded" || metadata.Size != 42 {
				t.Fatalf("incomplete transfer metadata: %+v", metadata)
			}
		})
	}
}

func TestDesktopRecordingAuditNeverReadsChunkRegardlessOfContentType(t *testing.T) {
	for _, contentType := range []string{"application/octet-stream", "video/webm", "application/json", ""} {
		body := &auditTrackingReadCloser{reader: strings.NewReader("private-screen-bytes")}
		req := httptest.NewRequest(http.MethodPost, "/api/v1/desktop-sessions/11/recording/chunks?seq=0", body)
		req.Header.Set("Content-Type", contentType)
		if got := readAuditRequestBody(req); len(got) != 0 || body.reads != 0 {
			t.Fatalf("recording read by audit for %q", contentType)
		}
		chunkBody := &auditTrackingReadCloser{reader: strings.NewReader("private-file-chunk-bytes")}
		chunkReq := httptest.NewRequest(http.MethodPatch, "/api/v1/desktop-sessions/11/files/transfers/abc/chunks", chunkBody)
		chunkReq.Header.Set("Content-Type", contentType)
		if got := readAuditRequestBody(chunkReq); len(got) != 0 || chunkBody.reads != 0 {
			t.Fatalf("resumable file chunk read by audit for %q", contentType)
		}
	}
}
