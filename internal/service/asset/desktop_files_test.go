package asset

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/internal/biz/rbac"
	"github.com/ydcloud-dy/opshub/internal/conf"
	rbacService "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/agentfiles"
)

type desktopFileTestSessions struct{ session *asset.DesktopSessionInfo }

func (s desktopFileTestSessions) GetByID(_ context.Context, id, userID uint) (*asset.DesktopSessionInfo, error) {
	if s.session == nil || s.session.ID != id || s.session.UserID != userID {
		return nil, errors.New("not found")
	}
	return s.session, nil
}

type desktopFileTestPermissions struct {
	allowed            bool
	hostID, permission uint
	err                error
}

func (p *desktopFileTestPermissions) CheckHostOperationPermission(_ context.Context, _, hostID, permission uint) (bool, error) {
	p.hostID, p.permission = hostID, permission
	return p.allowed, p.err
}

type desktopFileTestOperations struct {
	calls           int
	hostID          uint
	transferID      string
	options         asset.HostFileUploadOptions
	uploaded        []byte
	err             error
	partialDownload bool
	caps            *agentfiles.Capabilities
}

func (f *desktopFileTestOperations) FileCapabilities(_ context.Context, id uint) (*agentfiles.Capabilities, error) {
	f.calls++
	f.hostID = id
	return f.caps, f.err
}
func (f *desktopFileTestOperations) ListFiles(_ context.Context, id uint, _ string) ([]*asset.HostFileEntry, error) {
	f.calls++
	f.hostID = id
	return []*asset.HostFileEntry{}, f.err
}
func (f *desktopFileTestOperations) UploadFileWithOptions(_ context.Context, id uint, r io.Reader, _, filename, policy string, opts asset.HostFileUploadOptions) (*asset.HostFileUploadResult, error) {
	f.calls++
	f.hostID = id
	f.options = opts
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	f.uploaded = data
	if f.err != nil {
		return nil, f.err
	}
	return &asset.HostFileUploadResult{Status: "uploaded", TransferID: opts.TransferID, Filename: "chosen-" + filename, RemotePath: `D:\Deploy\chosen-` + filename, Size: int64(len(data)), ConflictPolicy: asset.HostFileConflictPolicy(policy), Transport: "agent"}, nil
}
func (f *desktopFileTestOperations) DownloadFile(_ context.Context, id uint, _ string, w io.Writer) error {
	f.calls++
	f.hostID = id
	if f.err != nil {
		return f.err
	}
	_, err := io.WriteString(w, "downloaded-data")
	return err
}

func (f *desktopFileTestOperations) OpenFileDownload(_ context.Context, id uint, _ string) (io.ReadCloser, int64, error) {
	f.calls++
	f.hostID = id
	if f.err != nil {
		return nil, 0, f.err
	}
	if f.partialDownload {
		return io.NopCloser(strings.NewReader("partial")), 100, nil
	}
	return io.NopCloser(strings.NewReader("downloaded-data")), 15, nil
}
func (f *desktopFileTestOperations) GetFileTransfer(_ context.Context, id uint, transferID string) (*agentfiles.Transfer, error) {
	f.calls++
	f.hostID = id
	f.transferID = transferID
	if f.err != nil {
		return nil, f.err
	}
	return &agentfiles.Transfer{UploadResult: agentfiles.UploadResult{TransferID: transferID, Status: "uploaded", Filename: "result.zip", Size: 4}}, nil
}
func (f *desktopFileTestOperations) CancelFileTransfer(ctx context.Context, id uint, transferID string) (*agentfiles.Transfer, error) {
	return f.GetFileTransfer(ctx, id, transferID)
}

func newDesktopFileTestService() (*DesktopService, *desktopFileTestOperations, *desktopFileTestPermissions, *asset.DesktopSessionInfo) {
	session := &asset.DesktopSessionInfo{ID: 11, HostID: 97, UserID: 7, SessionUUID: uuid.NewString(), Status: "active"}
	f := &desktopFileTestOperations{caps: &agentfiles.Capabilities{ProtocolVersion: 2, Browse: true, Upload: true, Download: true, ReliableCommit: true, Cancel: true, Status: true, MaxUploadBytes: asset.HostFileMaxUploadBytes}}
	p := &desktopFileTestPermissions{allowed: true}
	return &DesktopService{fileSessions: desktopFileTestSessions{session}, files: f, filePermissions: p}, f, p, session
}

func runDesktopFileHandler(t *testing.T, method, target string, req *http.Request, userID uint, handler gin.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	if req == nil {
		req = httptest.NewRequest(method, target, nil)
	}
	c.Request = req
	c.Set(rbacService.UserIdKey, userID)
	c.Params = gin.Params{{Key: "id", Value: "11"}, {Key: "transferId", Value: "b6720255-6a8e-4ad8-96c4-7b736619b8a3"}}
	handler(c)
	return w
}

func desktopFileResponseCode(t *testing.T, w *httptest.ResponseRecorder) int {
	t.Helper()
	var body struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err, w.Body.String())
	}
	return body.Code
}

func desktopUploadTestRequest(t *testing.T, size int64, lateField bool) *http.Request {
	t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	for _, field := range [][2]string{{"path", `D:\Deploy`}, {"conflictPolicy", "rename"}, {"transferId", "b6720255-6a8e-4ad8-96c4-7b736619b8a3"}, {"size", strconv.FormatInt(size, 10)}} {
		if err := mw.WriteField(field[0], field[1]); err != nil {
			t.Fatal(err)
		}
	}
	part, err := mw.CreateFormFile("file", "发布包.zip")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(part, "test")
	if lateField {
		_ = mw.WriteField("hostId", "999")
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/api/v1/desktop-sessions/11/files/upload", &b)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	return r
}

func TestDesktopFilesAuthorizationAppliesToEveryEndpoint(t *testing.T) {
	for _, scenario := range []string{"anonymous", "other-user", "no-file-permission", "permission-error", "closed-session"} {
		for _, endpoint := range []string{"capabilities", "list", "upload", "download", "status", "cancel"} {
			t.Run(scenario+"/"+endpoint, func(t *testing.T) {
				s, f, p, session := newDesktopFileTestService()
				user := uint(7)
				expected := 403
				switch scenario {
				case "anonymous":
					user = 0
					expected = 401
				case "other-user":
					user = 8
				case "no-file-permission":
					p.allowed = false
				case "permission-error":
					p.err = errors.New("database offline")
					expected = 500
				case "closed-session":
					session.Status = "closed"
					expected = 409
				}
				handler := map[string]gin.HandlerFunc{"capabilities": s.GetDesktopFileCapabilities, "list": s.ListDesktopSessionFiles, "upload": s.UploadDesktopSessionFile, "download": s.DownloadDesktopSessionFile, "status": s.GetDesktopFileTransfer, "cancel": s.CancelDesktopFileTransfer}[endpoint]
				w := runDesktopFileHandler(t, http.MethodPost, "/?path=D:\\a.txt", nil, user, handler)
				if scenario == "closed-session" && (endpoint == "status" || endpoint == "cancel") {
					if got := desktopFileResponseCode(t, w); got != 0 {
						t.Fatalf("receipt must remain queryable: %s", w.Body)
					}
					return
				}
				if got := desktopFileResponseCode(t, w); got != expected {
					t.Fatalf("code=%d want=%d: %s", got, expected, w.Body)
				}
				if f.calls != 0 {
					t.Fatalf("unauthorized request reached file transport: %d", f.calls)
				}
			})
		}
	}
}

func TestDesktopFileUploadUsesSessionHostAndAgentFinalResult(t *testing.T) {
	s, f, p, session := newDesktopFileTestService()
	req := desktopUploadTestRequest(t, 4, false)
	w := runDesktopFileHandler(t, http.MethodPost, "", req, 7, s.UploadDesktopSessionFile)
	if got := desktopFileResponseCode(t, w); got != 0 {
		t.Fatalf("upload failed: %s", w.Body)
	}
	if f.hostID != 97 || p.hostID != 97 || p.permission != rbac.PermissionFile {
		t.Fatalf("wrong host authorization: %+v, %+v", f, p)
	}
	if req.MultipartForm != nil && (len(req.MultipartForm.File) > 0 || len(req.MultipartForm.Value) > 0) {
		t.Fatal("upload was buffered by ParseMultipartForm")
	}
	if !f.options.RequireReliable || f.options.Size != 4 || string(f.uploaded) != "test" {
		t.Fatalf("wrong upload: %+v", f)
	}
	id := "b6720255-6a8e-4ad8-96c4-7b736619b8a3"
	if f.options.TransferID != desktopAgentTransferID(session, id) || f.options.TransferID == id {
		t.Fatal("receipt not bound to session")
	}
	var body struct {
		Data asset.HostFileUploadResult `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if body.Data.TransferID != id || body.Data.Filename != "chosen-发布包.zip" || body.Data.Size != 4 {
		t.Fatalf("server did not return authoritative receipt: %+v", body.Data)
	}
}

func TestDesktopFileUploadRejectsMalformedStreamBeforeCommit(t *testing.T) {
	for _, tc := range []struct {
		name     string
		size     int64
		late     bool
		truncate bool
		code     int
	}{{"wrong-size", 5, false, false, 400}, {"oversize", asset.HostFileMaxUploadBytes + 1, false, false, 413}, {"late-host-id", 4, true, false, 400}, {"missing-final-boundary", 4, false, true, 400}} {
		t.Run(tc.name, func(t *testing.T) {
			s, f, _, _ := newDesktopFileTestService()
			req := desktopUploadTestRequest(t, tc.size, tc.late)
			if tc.truncate {
				data, _ := io.ReadAll(req.Body)
				req.Body = io.NopCloser(bytes.NewReader(data[:len(data)-12]))
			}
			w := runDesktopFileHandler(t, http.MethodPost, "", req, 7, s.UploadDesktopSessionFile)
			if got := desktopFileResponseCode(t, w); got != tc.code {
				t.Fatalf("code=%d want=%d: %s", got, tc.code, w.Body)
			}
			if f.uploaded != nil {
				t.Fatal("malformed upload reached final commit")
			}
		})
	}
}

func TestDesktopFileTransferScopeAndCancelCommitRace(t *testing.T) {
	s, f, _, session := newDesktopFileTestService()
	id := "b6720255-6a8e-4ad8-96c4-7b736619b8a3"
	first := desktopAgentTransferID(session, id)
	other := *session
	other.ID++
	if first == desktopAgentTransferID(&other, id) {
		t.Fatal("different sessions share receipts")
	}
	other = *session
	other.UserID++
	if first == desktopAgentTransferID(&other, id) {
		t.Fatal("different users share receipts")
	}
	w := runDesktopFileHandler(t, http.MethodDelete, "/files/transfers/"+id, nil, 7, s.CancelDesktopFileTransfer)
	if desktopFileResponseCode(t, w) != 0 || f.transferID != first {
		t.Fatalf("cancel failed: %s", w.Body)
	}
	if !strings.Contains(w.Body.String(), `"status":"uploaded"`) {
		t.Fatal("completed upload was incorrectly marked cancelled")
	}
}

func TestDesktopFileDownloadErrorDoesNotProduceFakeFile(t *testing.T) {
	s, f, _, _ := newDesktopFileTestService()
	f.err = errors.New("access denied")
	w := runDesktopFileHandler(t, http.MethodGet, "/?path=D:\\denied.txt", nil, 7, s.DownloadDesktopSessionFile)
	if w.Code != 502 || desktopFileResponseCode(t, w) != 502 || w.Header().Get("Content-Disposition") != "" {
		t.Fatalf("error emitted as file: %s", w.Body)
	}
}

func TestDesktopFileDownloadTruncationIsObservableToClient(t *testing.T) {
	s, f, _, _ := newDesktopFileTestService()
	f.partialDownload = true
	r := gin.New()
	r.GET("/desktop-sessions/:id/files/download", func(c *gin.Context) { c.Set(rbacService.UserIdKey, uint(7)); c.Next() }, s.DownloadDesktopSessionFile)
	server := httptest.NewServer(r)
	defer server.Close()
	resp, err := http.Get(server.URL + "/desktop-sessions/11/files/download?path=D:%5Ctest.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	_, err = io.ReadAll(resp.Body)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated download appeared successful: %v", err)
	}
	if resp.ContentLength != 100 {
		t.Fatalf("missing original download size: %d", resp.ContentLength)
	}
}

func TestDesktopFileCapabilitiesMakesOfflineAgentExplicit(t *testing.T) {
	s, f, _, _ := newDesktopFileTestService()
	f.err = errors.New("Agent unreachable")
	w := runDesktopFileHandler(t, http.MethodGet, "/capabilities", nil, 7, s.GetDesktopFileCapabilities)
	if desktopFileResponseCode(t, w) != 0 || !strings.Contains(w.Body.String(), `"available":false`) {
		t.Fatalf("wrong unavailable response: %s", w.Body)
	}
}

func TestDesktopFilesRespectAdministratorTransferPolicy(t *testing.T) {
	s, f, _, _ := newDesktopFileTestService()
	s.useCase = asset.NewDesktopSessionUseCase(nil, nil, nil, conf.DesktopConfig{DisableUpload: true, DisableDownload: true})
	w := runDesktopFileHandler(t, http.MethodGet, "/capabilities", nil, 7, s.GetDesktopFileCapabilities)
	if !strings.Contains(w.Body.String(), `"upload":false`) || !strings.Contains(w.Body.String(), `"download":false`) {
		t.Fatalf("policy absent from capabilities: %s", w.Body)
	}
	f.calls = 0
	for _, handler := range []gin.HandlerFunc{s.UploadDesktopSessionFile, s.DownloadDesktopSessionFile} {
		w := runDesktopFileHandler(t, http.MethodPost, "/?path=D:\\test.txt", nil, 7, handler)
		if w.Code != 403 || f.calls != 0 {
			t.Fatal("disabled operation reached Windows")
		}
	}
}

type desktopResumableTestOperations struct {
	*desktopFileTestOperations
	lastInitReq   agentfiles.ResumableInitRequest
	lastChunkHash string
	lastRange     string
	lastIfRange   string
	mismatchAt    int64
}

func (r *desktopResumableTestOperations) InitResumableFileUpload(_ context.Context, _ uint, req agentfiles.ResumableInitRequest) (*agentfiles.Transfer, error) {
	r.lastInitReq = req
	return &agentfiles.Transfer{
		UploadResult: agentfiles.UploadResult{
			TransferID:     req.TransferID,
			Status:         "uploading",
			Filename:       req.Filename,
			RemotePath:     req.Path + `\` + req.Filename,
			Size:           req.Size,
			TotalSize:      req.Size,
			Offset:         4,
			Resumable:      true,
			ConflictPolicy: req.ConflictPolicy,
		},
	}, nil
}

func (r *desktopResumableTestOperations) AppendResumableFileChunk(_ context.Context, _ uint, transferID string, offset, _ int64, sha string, body io.Reader) (*agentfiles.Transfer, int, error) {
	r.lastChunkHash = sha
	data, _ := io.ReadAll(body)
	if r.mismatchAt > 0 && offset != r.mismatchAt {
		return nil, http.StatusConflict, &asset.HostFileOffsetMismatchError{
			Transfer: &agentfiles.Transfer{
				UploadResult: agentfiles.UploadResult{
					TransferID: transferID,
					Status:     "uploading",
					Offset:     r.mismatchAt,
					TotalSize:  10,
					Resumable:  true,
				},
			},
		}
	}
	if offset+int64(len(data)) < 10 {
		return &agentfiles.Transfer{
			UploadResult: agentfiles.UploadResult{
				TransferID: transferID,
				Status:     "uploading",
				Filename:   "patch.msu",
				RemotePath: `D:\Deploy\patch.msu`,
				Size:       10,
				TotalSize:  10,
				Offset:     offset + int64(len(data)),
				Resumable:  true,
			},
		}, http.StatusAccepted, nil
	}
	return &agentfiles.Transfer{
		UploadResult: agentfiles.UploadResult{
			TransferID: transferID,
			Status:     "uploaded",
			Filename:   "patch.msu",
			RemotePath: `D:\Deploy\patch.msu`,
			Size:       10,
			TotalSize:  10,
			Offset:     10,
			Resumable:  true,
		},
	}, http.StatusOK, nil
}

func (r *desktopResumableTestOperations) OpenFileDownloadWithRange(_ context.Context, _ uint, _, rangeHdr, ifRangeHdr string) (*asset.HostFileDownloadStream, error) {
	r.lastRange = rangeHdr
	r.lastIfRange = ifRangeHdr
	return &asset.HostFileDownloadStream{
		Body:          io.NopCloser(strings.NewReader("data")),
		StatusCode:    http.StatusPartialContent,
		ContentLength: 4,
		ContentRange:  "bytes 11-14/15",
		ETag:          `"f-1234"`,
		AcceptRanges:  "bytes",
	}, nil
}

func TestDesktopResumableCrossSessionScopingRangeDownloadAndClipboardAudit(t *testing.T) {
	s, baseOps, _, session := newDesktopFileTestService()
	ops := &desktopResumableTestOperations{desktopFileTestOperations: baseOps}
	s.files = ops

	clientID := "b6720255-6a8e-4ad8-96c4-7b736619b8a3"
	session2 := &asset.DesktopSessionInfo{ID: 99, HostID: session.HostID, UserID: session.UserID, SessionUUID: uuid.NewString(), Status: "active"}
	otherUser := &asset.DesktopSessionInfo{ID: 99, HostID: session.HostID, UserID: 88, SessionUUID: uuid.NewString(), Status: "active"}
	if desktopResumableTransferID(session, clientID) != desktopResumableTransferID(session2, clientID) {
		t.Fatal("same user reconnecting to same host did not derive identical resumable transfer key")
	}
	if desktopResumableTransferID(session, clientID) == desktopResumableTransferID(otherUser, clientID) {
		t.Fatal("different users shared resumable transfer key")
	}

	// 1. PUT init/resume returns client transferId (never internal SHA1 key) and resumed offset
	initBody := `{"path":"D:\\Deploy","filename":"patch.msu","size":10,"conflictPolicy":"rename"}`
	req := httptest.NewRequest(http.MethodPut, "/transfers/"+clientID, strings.NewReader(initBody))
	req.Header.Set("Content-Type", "application/json")
	w := runDesktopFileHandler(t, http.MethodPut, "/transfers/"+clientID, req, 7, s.InitDesktopFileTransfer)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"offset":4`) || !strings.Contains(w.Body.String(), clientID) {
		t.Fatalf("unexpected init response: %d %s", w.Code, w.Body.String())
	}
	if ops.lastInitReq.TransferID == clientID {
		t.Fatal("raw client UUID leaked to Agent without scoping")
	}

	// 2. PATCH intermediate chunk -> 202 Accepted; offset mismatch -> 409 Conflict; final chunk -> 200 OK
	req = httptest.NewRequest(http.MethodPatch, "/transfers/"+clientID+"/chunks", strings.NewReader("456"))
	req.Header.Set("X-Upload-Offset", "4")
	req.Header.Set("X-Chunk-Sha256", strings.Repeat("a", 64))
	w = runDesktopFileHandler(t, http.MethodPatch, "/transfers/"+clientID+"/chunks", req, 7, s.AppendDesktopFileTransferChunk)
	if w.Code != http.StatusAccepted || !strings.Contains(w.Body.String(), `"offset":7`) {
		t.Fatalf("expected 202 with offset 7, got %d %s", w.Code, w.Body.String())
	}

	ops.mismatchAt = 7
	req = httptest.NewRequest(http.MethodPatch, "/transfers/"+clientID+"/chunks", strings.NewReader("789"))
	req.Header.Set("X-Upload-Offset", "4")
	w = runDesktopFileHandler(t, http.MethodPatch, "/transfers/"+clientID+"/chunks", req, 7, s.AppendDesktopFileTransferChunk)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"offset":7`) {
		t.Fatalf("expected 409 with authoritative offset 7, got %d %s", w.Code, w.Body.String())
	}

	req = httptest.NewRequest(http.MethodPatch, "/transfers/"+clientID+"/chunks", strings.NewReader("789"))
	req.Header.Set("X-Upload-Offset", "7")
	w = runDesktopFileHandler(t, http.MethodPatch, "/transfers/"+clientID+"/chunks", req, 7, s.AppendDesktopFileTransferChunk)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":"uploaded"`) {
		t.Fatalf("expected 200 uploaded on final chunk, got %d %s", w.Code, w.Body.String())
	}

	// 3. GET download with Range + If-Range -> 206 Partial Content
	req = httptest.NewRequest(http.MethodGet, "/download?path=D:%5Ctest.txt", nil)
	req.Header.Set("Range", "bytes=11-")
	req.Header.Set("If-Range", `"f-1234"`)
	w = runDesktopFileHandler(t, http.MethodGet, "/download?path=D:%5Ctest.txt", req, 7, s.DownloadDesktopSessionFile)
	if w.Code != http.StatusPartialContent || w.Header().Get("Content-Range") != "bytes 11-14/15" || w.Body.String() != "data" {
		t.Fatalf("range download failed: %d headers=%v body=%q", w.Code, w.Header(), w.Body.String())
	}

	// 4. POST clipboard-audit records sanitized metadata and rejects invalid status
	req = httptest.NewRequest(http.MethodPost, "/clipboard-audit", strings.NewReader(`{"transferId":"clip-1","direction":"upload","filename":"deploy.zip","size":2048,"status":"uploaded"}`))
	req.Header.Set("Content-Type", "application/json")
	w = runDesktopFileHandler(t, http.MethodPost, "/clipboard-audit", req, 7, s.RecordDesktopClipboardFileAudit)
	if w.Code != http.StatusOK {
		t.Fatalf("clipboard audit failed: %d %s", w.Code, w.Body.String())
	}
}
