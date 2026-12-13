package asset

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/internal/biz/rbac"
	"github.com/ydcloud-dy/opshub/internal/conf"
	rbacService "github.com/ydcloud-dy/opshub/internal/service/rbac"
)

// Copy on reads, like the database repository, so concurrent close/upload tests
// exercise lifecycle locking instead of sharing a mutable session pointer.
type desktopGatewayTestRepo struct {
	assetbiz.DesktopSessionRepo
	mu      sync.Mutex
	session assetbiz.DesktopSession
}

func (r *desktopGatewayTestRepo) GetByID(_ context.Context, id uint) (*assetbiz.DesktopSession, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if id != r.session.ID {
		return nil, os.ErrNotExist
	}
	session := r.session
	return &session, nil
}

func (r *desktopGatewayTestRepo) Update(_ context.Context, session *assetbiz.DesktopSession) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.session = *session
	return nil
}

func (r *desktopGatewayTestRepo) Touch(_ context.Context, id uint, at time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if id != r.session.ID {
		return os.ErrNotExist
	}
	r.session.UpdatedAt = at
	return nil
}

func newDesktopGatewayTestService(t *testing.T) (*DesktopService, *desktopGatewayTestRepo, *desktopFileTestPermissions) {
	t.Helper()
	root := t.TempDir()
	started := time.Now().Add(-time.Minute)
	id := uuid.NewString()
	repo := &desktopGatewayTestRepo{session: assetbiz.DesktopSession{
		ID: 11, HostID: 97, UserID: 7, SessionUUID: id,
		Provider: "ironrdp", Protocol: "rdp", Status: "active",
		StartedAt: &started, UpdatedAt: time.Now(), RecordingPath: filepath.Join(root, id+".webm"),
	}}
	uc := assetbiz.NewDesktopSessionUseCase(nil, nil, repo, conf.DesktopConfig{RecordingPath: root})
	permissions := &desktopFileTestPermissions{allowed: true}
	return NewDesktopService(uc, nil, permissions), repo, permissions
}

func desktopGatewayRequest(t *testing.T, serviceHandler gin.HandlerFunc, method, target string, body io.Reader, userID uint) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, body)
	if strings.Contains(target, "/complete") {
		req.Header.Set("Content-Type", "application/json")
	}
	return runDesktopFileHandler(t, method, target, req, userID, serviceHandler)
}

func assertDesktopHTTPStatus(t *testing.T, response *httptest.ResponseRecorder, expected int) {
	t.Helper()
	if response.Code != expected {
		t.Fatalf("HTTP status=%d want=%d, body=%s", response.Code, expected, response.Body)
	}
	if expected >= 400 && desktopFileResponseCode(t, response) != expected {
		t.Fatalf("error response does not match HTTP status: %s", response.Body)
	}
}

var desktopTestWebMChunk = []byte{0x1a, 0x45, 0xdf, 0xa3, 0x01, 0x02, 0x03, 0x04}

func TestDesktopConnectRejectsMalformedOptions(t *testing.T) {
	for _, body := range []string{`{"connectionMode":"unlimited"}`, `{"width":-1}`, `{"height":16385}`, `{"width":"1280"}`, `{`} {
		s, _, _ := newDesktopGatewayTestService(t)
		response := desktopGatewayRequest(t, s.ConnectDesktopSession, http.MethodPost, "/connect", strings.NewReader(body), 7)
		assertDesktopHTTPStatus(t, response, http.StatusBadRequest)
		if !strings.Contains(response.Body.String(), "桌面连接参数无效") {
			t.Fatalf("options not validated: %s", response.Body)
		}
	}
}

func TestDesktopDiagnosticsValidatesAccessAndSampleBounds(t *testing.T) {
	s, _, _ := newDesktopGatewayTestService(t)
	const target = "/api/v1/desktop-sessions/11/diagnostics"
	for _, test := range []struct {
		userID   uint
		body     string
		expected int
	}{
		{0, `{"stallMarked":true}`, http.StatusUnauthorized},
		{8, `{"stallMarked":true}`, http.StatusForbidden},
		{7, `{"recordingPendingBytes":-1}`, http.StatusBadRequest},
		{7, `{"maxRecordingUploadMs":600001}`, http.StatusBadRequest},
		{7, `{"longTaskCount":0,"unused":"` + strings.Repeat("x", 4096) + `"}`, http.StatusBadRequest},
	} {
		assertDesktopHTTPStatus(t, desktopGatewayRequest(t, s.RecordDesktopDiagnostics, http.MethodPost, target, strings.NewReader(test.body), test.userID), test.expected)
	}
	assertDesktopHTTPStatus(t, desktopGatewayRequest(t, s.GetDesktopDiagnostics, http.MethodGet, target, nil, 8), http.StatusForbidden)
	assertDesktopHTTPStatus(t, desktopGatewayRequest(t, s.GetDesktopDiagnostics, http.MethodGet, target, nil, 7), http.StatusOK)
}

func TestDesktopGatewayOriginPreservesAuthorityPort(t *testing.T) {
	for _, tc := range []struct {
		name, host, origin string
		allowed            bool
	}{
		{"non-default-port", "opshub.example:42880", "http://opshub.example:42880", true},
		{"https", "opshub.example", "https://opshub.example", true},
		{"case-insensitive-host", "OpsHub.Example:42880", "http://opshub.example:42880", true},
		{"ipv6", "[::1]:42880", "http://[::1]:42880", true},
		{"missing-port", "opshub.example:42880", "http://opshub.example", false},
		{"different-port", "opshub.example:42880", "http://opshub.example:42881", false},
		{"other-host", "opshub.example:42880", "http://evil.example:42880", false},
		{"userinfo", "opshub.example:42880", "http://user@opshub.example:42880", false},
		{"unsupported-scheme", "opshub.example:42880", "ws://opshub.example:42880", false},
		{"missing-origin", "opshub.example:42880", "", false},
		{"null-origin", "opshub.example:42880", "null", false},
		{"multiple-origins", "opshub.example:42880", "http://opshub.example:42880 http://evil.example", false},
		{"path-is-not-origin", "opshub.example:42880", "http://opshub.example:42880/other", false},
		{"query-is-not-origin", "opshub.example:42880", "http://opshub.example:42880?ticket=other", false},
		{"fragment-is-not-origin", "opshub.example:42880", "http://opshub.example:42880#other", false},
		{"opaque-url", "opshub.example:42880", "http:opshub.example:42880", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "http://"+tc.host+"/api/v1/public/desktop-sessions/11/tunnel?ticket=opaque", nil)
			req.Header.Set("Origin", tc.origin)
			if got := desktopSameOrigin(req); got != tc.allowed {
				t.Fatalf("origin=%q host=%q accepted=%v want=%v", tc.origin, req.Host, got, tc.allowed)
			}
		})
	}
}

func TestDesktopGatewayTunnelRejectsForeignOriginBeforeTicket(t *testing.T) {
	s, _, _ := newDesktopGatewayTestService(t)
	for _, tc := range []struct {
		origin string
		status int
	}{{"http://opshub.example", http.StatusForbidden}, {"http://opshub.example:42880", http.StatusUnauthorized}} {
		req := httptest.NewRequest(http.MethodGet, "http://opshub.example:42880/api/v1/public/desktop-sessions/11/tunnel?ticket=missing", nil)
		req.Header.Set("Origin", tc.origin)
		response := runDesktopFileHandler(t, http.MethodGet, "", req, 0, s.TunnelDesktopSession)
		assertDesktopHTTPStatus(t, response, tc.status)
		if response.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("ticket response may be cached")
		}
	}
}

func TestDesktopGatewayOwnerIsolation(t *testing.T) {
	for _, userID := range []uint{0, 8} {
		for _, endpoint := range []string{"connect", "connected", "heartbeat", "chunks", "complete"} {
			t.Run(fmt.Sprintf("user-%d/%s", userID, endpoint), func(t *testing.T) {
				s, repo, _ := newDesktopGatewayTestService(t)
				handler := map[string]gin.HandlerFunc{
					"connect": s.ConnectDesktopSession, "connected": s.ConnectedDesktopSession,
					"heartbeat": s.HeartbeatDesktopSession, "chunks": s.AppendDesktopRecording, "complete": s.CompleteDesktopRecording,
				}[endpoint]
				response := desktopGatewayRequest(t, handler, http.MethodPost, "/"+endpoint+"?seq=0", bytes.NewReader(desktopTestWebMChunk), userID)
				status := http.StatusForbidden
				if userID == 0 {
					status = http.StatusUnauthorized
				}
				assertDesktopHTTPStatus(t, response, status)
				session, _ := repo.GetByID(context.Background(), 11)
				if session.Status != "active" {
					t.Fatal("another user changed the desktop lifecycle")
				}
				if _, err := os.Stat(session.RecordingPath); !os.IsNotExist(err) {
					t.Fatalf("unauthorized recording created: %v", err)
				}
			})
		}
	}
}

func TestDesktopGatewayPermissionRevocationClosesSession(t *testing.T) {
	s, repo, permissions := newDesktopGatewayTestService(t)
	permissions.allowed = false
	response := desktopGatewayRequest(t, s.HeartbeatDesktopSession, http.MethodPost, "/heartbeat", nil, 7)
	assertDesktopHTTPStatus(t, response, http.StatusForbidden)
	session, _ := repo.GetByID(context.Background(), 11)
	if session.Status != "closed" || session.CloseReason != "permission_revoked" {
		t.Fatalf("revoked desktop was left open: %+v", session)
	}
	if permissions.hostID != 97 || permissions.permission != rbac.PermissionDesktop {
		t.Fatal("permission was not checked against the session host")
	}
}

func TestDesktopRecordingOrderedRetryAndCompletion(t *testing.T) {
	s, repo, _ := newDesktopGatewayTestService(t)
	for _, seq := range []int{0, 0} {
		response := desktopGatewayRequest(t, s.AppendDesktopRecording, http.MethodPost, fmt.Sprintf("/chunks?seq=%d", seq), bytes.NewReader(desktopTestWebMChunk), 7)
		assertDesktopHTTPStatus(t, response, http.StatusOK)
	}
	session, _ := repo.GetByID(context.Background(), 11)
	stored, err := os.ReadFile(session.RecordingPath)
	if err != nil || !bytes.Equal(stored, desktopTestWebMChunk) {
		t.Fatalf("retry duplicated or changed recording: %x, %v", stored, err)
	}
	tail := []byte{0x05, 0x06}
	response := desktopGatewayRequest(t, s.AppendDesktopRecording, http.MethodPost, "/chunks?seq=1", bytes.NewReader(tail), 7)
	assertDesktopHTTPStatus(t, response, http.StatusOK)
	total := len(desktopTestWebMChunk) + len(tail)
	completion := fmt.Sprintf(`{"chunks":2,"bytes":%d,"complete":true}`, total)
	response = desktopGatewayRequest(t, s.CompleteDesktopRecording, http.MethodPost, "/complete", strings.NewReader(completion), 7)
	assertDesktopHTTPStatus(t, response, http.StatusOK)
	var result struct {
		Data assetbiz.RecordingMetadata `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if !result.Data.Complete || !result.Data.Finalized || result.Data.Chunks != 2 || result.Data.Bytes != int64(total) {
		t.Fatalf("incorrect acknowledged recording: %+v", result.Data)
	}
	session, _ = repo.GetByID(context.Background(), 11)
	if session.Status != "closed" || session.EndedAt == nil {
		t.Fatal("finalized recording left an active desktop")
	}
	response = desktopGatewayRequest(t, s.AppendDesktopRecording, http.MethodPost, "/chunks?seq=2", bytes.NewReader(tail), 7)
	assertDesktopHTTPStatus(t, response, http.StatusBadRequest)
	stored, err = os.ReadFile(session.RecordingPath)
	if err != nil || len(stored) != total {
		t.Fatal("finalized recording was modified")
	}
}

func TestDesktopRecordingErrorsHaveRealHTTPStatus(t *testing.T) {
	for _, tc := range []struct {
		name, target string
		body         []byte
		status       int
	}{
		{"invalid-sequence", "/chunks?seq=invalid", desktopTestWebMChunk, http.StatusBadRequest},
		{"missing-first-chunk", "/chunks?seq=1", desktopTestWebMChunk, http.StatusBadRequest},
		{"invalid-webm", "/chunks?seq=0", []byte("not a video"), http.StatusBadRequest},
		{"oversized", "/chunks?seq=0", bytes.Repeat([]byte{1}, int(assetbiz.DesktopRecordingMaxChunkBytes)+1), http.StatusRequestEntityTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, repo, _ := newDesktopGatewayTestService(t)
			response := desktopGatewayRequest(t, s.AppendDesktopRecording, http.MethodPost, tc.target, bytes.NewReader(tc.body), 7)
			assertDesktopHTTPStatus(t, response, tc.status)
			session, _ := repo.GetByID(context.Background(), 11)
			if _, err := os.Stat(session.RecordingPath); !os.IsNotExist(err) {
				t.Fatalf("failed chunk produced recording: %v", err)
			}
		})
	}
}

func TestDesktopRecordingCloseGraceAndExpiredSession(t *testing.T) {
	for _, age := range []time.Duration{time.Minute, 3 * time.Minute} {
		t.Run(age.String(), func(t *testing.T) {
			s, repo, _ := newDesktopGatewayTestService(t)
			session, _ := repo.GetByID(context.Background(), 11)
			ended := time.Now().Add(-age)
			session.Status, session.EndedAt = "closed", &ended
			_ = repo.Update(context.Background(), session)
			response := desktopGatewayRequest(t, s.AppendDesktopRecording, http.MethodPost, "/chunks?seq=0", bytes.NewReader(desktopTestWebMChunk), 7)
			status := http.StatusOK
			if age > 2*time.Minute {
				status = http.StatusConflict
			}
			assertDesktopHTTPStatus(t, response, status)
			completion := fmt.Sprintf(`{"chunks":1,"bytes":%d,"complete":true}`, len(desktopTestWebMChunk))
			response = desktopGatewayRequest(t, s.CompleteDesktopRecording, http.MethodPost, "/complete", strings.NewReader(completion), 7)
			assertDesktopHTTPStatus(t, response, status)
			if age > 2*time.Minute {
				if _, err := os.Stat(session.RecordingPath); !os.IsNotExist(err) {
					t.Fatal("expired session created a recording")
				}
			}
		})
	}
}

func TestDesktopRecordingMissingFileCannotLookLikeDownload(t *testing.T) {
	for _, endpoint := range []string{"download", "play"} {
		t.Run(endpoint, func(t *testing.T) {
			s, _, _ := newDesktopGatewayTestService(t)
			handler := s.DownloadDesktopSessionRecording
			if endpoint == "play" {
				handler = s.PlayDesktopSessionRecording
			}
			response := desktopGatewayRequest(t, handler, http.MethodGet, "/recording", nil, 7)
			assertDesktopHTTPStatus(t, response, http.StatusNotFound)
			if response.Header().Get("Content-Disposition") != "" || strings.HasPrefix(response.Header().Get("Content-Type"), "video/") {
				t.Fatal("missing file was emitted as downloadable video")
			}
		})
	}
}

func TestDesktopRecordingPlaybackSupportsByteRange(t *testing.T) {
	s, _, _ := newDesktopGatewayTestService(t)
	response := desktopGatewayRequest(t, s.AppendDesktopRecording, http.MethodPost, "/chunks?seq=0", bytes.NewReader(desktopTestWebMChunk), 7)
	assertDesktopHTTPStatus(t, response, http.StatusOK)
	req := httptest.NewRequest(http.MethodGet, "/recording/play", nil)
	req.Header.Set("Range", "bytes=0-3")
	response = runDesktopFileHandler(t, http.MethodGet, "", req, 7, s.PlayDesktopSessionRecording)
	assertDesktopHTTPStatus(t, response, http.StatusPartialContent)
	if !bytes.Equal(response.Body.Bytes(), desktopTestWebMChunk[:4]) || response.Header().Get("Content-Type") != "video/webm" || response.Header().Get("Content-Range") != "bytes 0-3/8" {
		t.Fatalf("range playback response invalid: headers=%v body=%x", response.Header(), response.Body.Bytes())
	}
	if response.Header().Get("Cache-Control") != "private, no-store" || response.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("recording response lacks private playback headers")
	}
}

type desktopRecordingObservedBody struct {
	io.ReadCloser
	once    sync.Once
	entered chan struct{}
}

func (r *desktopRecordingObservedBody) Read(p []byte) (int, error) {
	r.once.Do(func() { close(r.entered) })
	return r.ReadCloser.Read(p)
}

func TestDesktopRecordingStalledHTTPChunkDoesNotBlockClose(t *testing.T) {
	s, repo, _ := newDesktopGatewayTestService(t)
	entered := make(chan struct{})
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set(rbacService.UserIdKey, uint(7)) })
	router.POST("/desktop-sessions/:id/recording/chunks", func(c *gin.Context) {
		c.Request.Body = &desktopRecordingObservedBody{ReadCloser: c.Request.Body, entered: entered}
		s.AppendDesktopRecording(c)
	})
	router.POST("/desktop-sessions/:id/close", s.CloseDesktopSession)
	server := httptest.NewServer(router)
	defer server.Close()
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	request, err := http.NewRequest(http.MethodPost, server.URL+"/desktop-sessions/11/recording/chunks?seq=0", reader)
	if err != nil {
		t.Fatal(err)
	}
	type uploadOutcome struct {
		status int
		err    error
	}
	finished := make(chan uploadOutcome, 1)
	go func() {
		resp, err := server.Client().Do(request)
		if err != nil {
			finished <- uploadOutcome{err: err}
			return
		}
		defer resp.Body.Close()
		_, err = io.Copy(io.Discard, resp.Body)
		finished <- uploadOutcome{status: resp.StatusCode, err: err}
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("upload did not begin reading its body")
	}
	closeClient := &http.Client{Timeout: time.Second}
	closeResponse, err := closeClient.Post(server.URL+"/desktop-sessions/11/close", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatalf("close blocked behind a stalled recording: %v", err)
	}
	defer closeResponse.Body.Close()
	if closeResponse.StatusCode != http.StatusOK {
		t.Fatalf("close HTTP status=%d", closeResponse.StatusCode)
	}
	session, _ := repo.GetByID(context.Background(), 11)
	if session.Status != "closed" {
		t.Fatal("desktop remained active while body was stalled")
	}
	if _, err := writer.Write(desktopTestWebMChunk); err != nil {
		t.Fatal(err)
	}
	_ = writer.Close()
	select {
	case result := <-finished:
		if result.err != nil || result.status != http.StatusOK {
			t.Fatalf("final chunk did not finish within close grace: %+v", result)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("recording upload did not finish")
	}
}

type desktopScopedPermissionStub struct {
	desktopAllowed bool
	fileAllowed    bool
}

func (p *desktopScopedPermissionStub) CheckHostOperationPermission(_ context.Context, _, _, permission uint) (bool, error) {
	switch permission {
	case rbac.PermissionDesktop:
		return p.desktopAllowed, nil
	case rbac.PermissionFile:
		return p.fileAllowed, nil
	default:
		return false, nil
	}
}

func TestConnectDesktopSessionGatesFileDownloadByPolicyAndPermission(t *testing.T) {
	for _, tc := range []struct {
		name            string
		disableUpload   bool
		disableDownload bool
		fileAllowed     bool
		wantUpload      bool
		wantDownload    bool
	}{
		{"allowed", false, false, true, true, true},
		{"no-file-permission", false, false, false, false, false},
		{"upload-policy-disabled", true, false, true, false, true},
		{"download-policy-disabled", false, true, true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDesktopTunnelFixture(t)
			repo := &desktopGatewayTestRepo{session: assetbiz.DesktopSession{
				ID: 11, HostID: 97, UserID: 7, SessionUUID: uuid.NewString(),
				Provider: "ironrdp", Protocol: "rdp", Status: "creating", UpdatedAt: time.Now(),
			}}
			uc := assetbiz.NewDesktopSessionUseCase(desktopTunnelHostRepo{}, desktopTunnelCredentialRepo{}, repo, conf.DesktopConfig{
				Enabled: true, Provider: "ironrdp", GatewayURL: f.gatewayURL, GatewayProvisionerPrivateKeyFile: f.keyFile,
				TokenTTLSeconds: 60, DisableUpload: tc.disableUpload, DisableDownload: tc.disableDownload,
			})
			perms := &desktopScopedPermissionStub{desktopAllowed: true, fileAllowed: tc.fileAllowed}
			s := NewDesktopService(uc, nil, perms)
			s.SetSessionValidator(func(context.Context, *rbacService.JwtClaims) error { return nil })

			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/desktop-sessions/11/connect", strings.NewReader(`{"width":1280,"height":720,"connectionMode":"high_quality"}`))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Set(rbacService.UserIdKey, uint(7))
			c.Set("rbac_session_claims", &rbacService.JwtClaims{UserID: 7})
			c.Params = gin.Params{{Key: "id", Value: "11"}}
			s.ConnectDesktopSession(c)

			assertDesktopHTTPStatus(t, w, http.StatusOK)
			var body struct {
				Data assetbiz.DesktopConnectResponse `json:"data"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if body.Data.FileUploadEnabled == nil || *body.Data.FileUploadEnabled != tc.wantUpload {
				t.Fatalf("got fileUploadEnabled=%v want %v", body.Data.FileUploadEnabled, tc.wantUpload)
			}
			if body.Data.FileDownloadEnabled == nil || *body.Data.FileDownloadEnabled != tc.wantDownload {
				t.Fatalf("got fileDownloadEnabled=%v want %v", body.Data.FileDownloadEnabled, tc.wantDownload)
			}
		})
	}
}
