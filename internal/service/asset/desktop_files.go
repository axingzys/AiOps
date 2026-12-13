package asset

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/internal/biz/rbac"
	rbacService "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/agentfiles"
	"github.com/ydcloud-dy/opshub/pkg/middleware"
	"github.com/ydcloud-dy/opshub/pkg/response"
)

type desktopFileSessionReader interface {
	GetByID(context.Context, uint, uint) (*asset.DesktopSessionInfo, error)
}

type DesktopFilePermissionChecker interface {
	CheckHostOperationPermission(context.Context, uint, uint, uint) (bool, error)
}

// DesktopFileOperations deliberately reuses the host file transport. A desktop
// session identifies the host; no host identifier from the browser is trusted.
type DesktopFileOperations interface {
	FileCapabilities(context.Context, uint) (*agentfiles.Capabilities, error)
	ListFiles(context.Context, uint, string) ([]*asset.HostFileEntry, error)
	UploadFileWithOptions(context.Context, uint, io.Reader, string, string, string, asset.HostFileUploadOptions) (*asset.HostFileUploadResult, error)
	OpenFileDownload(context.Context, uint, string) (io.ReadCloser, int64, error)
	GetFileTransfer(context.Context, uint, string) (*agentfiles.Transfer, error)
	CancelFileTransfer(context.Context, uint, string) (*agentfiles.Transfer, error)
}

type DesktopResumableFileOperations interface {
	InitResumableFileUpload(context.Context, uint, agentfiles.ResumableInitRequest) (*agentfiles.Transfer, error)
	AppendResumableFileChunk(context.Context, uint, string, int64, int64, string, io.Reader) (*agentfiles.Transfer, int, error)
}

type DesktopRangeDownloadOperations interface {
	OpenFileDownloadWithRange(context.Context, uint, string, string, string) (*asset.HostFileDownloadStream, error)
}

func (s *DesktopService) authorizeDesktopFiles(c *gin.Context, active bool) (*asset.DesktopSessionInfo, bool) {
	userID := rbacService.GetUserID(c)
	if userID == 0 {
		desktopFileErrorResponse(c, http.StatusUnauthorized, "请先登录")
		return nil, false
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		desktopFileErrorResponse(c, http.StatusBadRequest, "无效的会话ID")
		return nil, false
	}
	if s.fileSessions == nil || s.filePermissions == nil || s.files == nil {
		desktopFileErrorResponse(c, http.StatusServiceUnavailable, "桌面文件服务未初始化")
		return nil, false
	}
	session, err := s.fileSessions.GetByID(c.Request.Context(), uint(id), userID)
	if err != nil || session == nil || session.UserID != userID || session.HostID == 0 {
		desktopFileErrorResponse(c, http.StatusForbidden, "无权访问该桌面会话")
		return nil, false
	}
	allowed, err := s.filePermissions.CheckHostOperationPermission(c.Request.Context(), userID, session.HostID, rbac.PermissionFile)
	if err != nil {
		desktopFileErrorResponse(c, http.StatusInternalServerError, "文件权限检查失败")
		return nil, false
	}
	if !allowed {
		desktopFileErrorResponse(c, http.StatusForbidden, "没有该主机的文件管理权限")
		return nil, false
	}
	if active && session.Status != "active" {
		desktopFileErrorResponse(c, http.StatusConflict, "桌面会话已结束，请重新连接后操作文件")
		return nil, false
	}
	return session, true
}

func (s *DesktopService) desktopFilePolicy() (bool, bool) {
	if s.useCase == nil {
		return true, true
	}
	return s.useCase.FileTransferPolicy()
}

func (s *DesktopService) GetDesktopFileCapabilities(c *gin.Context) {
	session, ok := s.authorizeDesktopFiles(c, true)
	if !ok {
		return
	}
	caps, err := s.files.FileCapabilities(c.Request.Context(), session.HostID)
	if err != nil || caps == nil {
		reason := "无法连接 Windows Agent 文件服务"
		if err != nil {
			reason = err.Error()
		}
		response.Success(c, gin.H{"available": false, "reason": reason})
		return
	}
	view := *caps
	upload, download := s.desktopFilePolicy()
	view.Upload = view.Upload && upload
	view.Download = view.Download && download
	if !view.Upload {
		view.ResumableUpload = false
		view.MaxResumableBytes = 0
	}
	if !view.Download {
		view.RangeDownload = false
	}
	available := view.ProtocolVersion >= 2 && view.Browse && view.ReliableCommit && view.Status && view.Cancel
	reason := ""
	if !available {
		reason = "请升级 Windows Agent 后使用桌面文件管理"
	}
	response.Success(c, struct {
		agentfiles.Capabilities
		Available bool   `json:"available"`
		Reason    string `json:"reason,omitempty"`
	}{view, available, reason})
}

func (s *DesktopService) ListDesktopSessionFiles(c *gin.Context) {
	session, ok := s.authorizeDesktopFiles(c, true)
	if !ok {
		return
	}
	files, err := s.files.ListFiles(c.Request.Context(), session.HostID, c.Query("path"))
	if err != nil {
		writeDesktopFileError(c, err)
		return
	}
	response.Success(c, files)
}

func (s *DesktopService) UploadDesktopSessionFile(c *gin.Context) {
	session, ok := s.authorizeDesktopFiles(c, true)
	if !ok {
		return
	}
	upload, _ := s.desktopFilePolicy()
	if !upload {
		desktopFileErrorResponse(c, http.StatusForbidden, "管理员已禁用桌面文件上传")
		return
	}
	meta := middleware.FileTransferAuditMetadata{HostID: session.HostID, SessionID: session.ID, Status: "failed"}
	defer func() { middleware.SetFileTransferAuditMetadata(c, meta) }()
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, asset.HostFileMaxUploadBytes+asset.HostFileMultipartOverhead)
	defer func() {
		// An Agent can reject a request while the browser is still sending it.
		// Unblock the proxy's reader before closing the HTTP request body.
		controller := http.NewResponseController(c.Writer)
		_ = controller.SetReadDeadline(time.Now())
		_ = c.Request.Body.Close()
		_ = controller.SetReadDeadline(time.Time{})
	}()
	request, err := readDesktopUpload(c.Request)
	if err != nil {
		meta.Error = err.Error()
		writeDesktopFileError(c, err)
		return
	}
	meta.TransferID, meta.Path, meta.Filename, meta.Size, meta.ConflictPolicy = request.id, request.path, request.filename, request.size, request.policy
	result, err := s.files.UploadFileWithOptions(c.Request.Context(), session.HostID, request.reader, request.path, request.filename, request.policy, asset.HostFileUploadOptions{
		TransferID: desktopAgentTransferID(session, request.id), Size: request.size, RequireReliable: true,
	})
	if err != nil {
		meta.Error = err.Error()
		if errors.Is(err, asset.ErrHostFileOutcomeUnknown) {
			meta.Status = "unknown"
		}
		writeDesktopFileError(c, err)
		return
	}
	if result == nil {
		meta.Status = "unknown"
		writeDesktopFileError(c, asset.ErrHostFileOutcomeUnknown)
		return
	}
	// Expose the browser's receipt key, never the internal cross-session key.
	result.TransferID = request.id
	meta.Path, meta.Filename, meta.Size, meta.Status = result.RemotePath, result.Filename, result.Size, result.Status
	message := "文件已写入 Windows 目标目录"
	if result.Status == "skipped" {
		message = "目标文件已存在，已跳过"
	}
	response.SuccessWithMessage(c, message, result)
}

func (s *DesktopService) DownloadDesktopSessionFile(c *gin.Context) {
	session, ok := s.authorizeDesktopFiles(c, true)
	if !ok {
		return
	}
	_, download := s.desktopFilePolicy()
	if !download {
		desktopFileErrorResponse(c, http.StatusForbidden, "管理员已禁用桌面文件下载")
		return
	}
	path := c.Query("path")
	if strings.TrimSpace(path) == "" {
		desktopFileErrorResponse(c, http.StatusBadRequest, "请选择要下载的文件")
		return
	}
	meta := middleware.FileTransferAuditMetadata{HostID: session.HostID, SessionID: session.ID, Path: path, Filename: extractRemoteFileName(path), Status: "failed"}
	defer func() { middleware.SetFileTransferAuditMetadata(c, meta) }()
	rangeHeader := strings.TrimSpace(c.GetHeader("Range"))
	ifRangeHeader := strings.TrimSpace(c.GetHeader("If-Range"))
	var (
		reader     io.ReadCloser
		size       int64
		statusCode = http.StatusOK
		extraHdrs  map[string]string
		err        error
	)
	if rangeOps, hasRange := s.files.(DesktopRangeDownloadOperations); hasRange && rangeHeader != "" {
		var stream *asset.HostFileDownloadStream
		stream, err = rangeOps.OpenFileDownloadWithRange(c.Request.Context(), session.HostID, path, rangeHeader, ifRangeHeader)
		if err == nil && stream != nil {
			reader, size, statusCode = stream.Body, stream.ContentLength, stream.StatusCode
			extraHdrs = map[string]string{
				"Content-Range": stream.ContentRange,
				"ETag":          stream.ETag,
				"Last-Modified": stream.LastModified,
				"Accept-Ranges": stream.AcceptRanges,
			}
		}
	} else {
		reader, size, err = s.files.OpenFileDownload(c.Request.Context(), session.HostID, path)
	}
	if err != nil {
		meta.Error = err.Error()
		writeDesktopFileError(c, err)
		return
	}
	defer reader.Close()
	writer := &desktopDownloadWriter{c: c, filename: meta.Filename, size: size, statusCode: statusCode, headers: extraHdrs}
	written, copyErr := io.Copy(writer, reader)
	if copyErr == nil && written != size {
		copyErr = io.ErrUnexpectedEOF
	}
	if err := copyErr; err != nil {
		meta.Error, meta.Size = err.Error(), writer.bytes
		if !writer.started {
			writeDesktopFileError(c, err)
		} else {
			_ = c.Error(err)
		}
		return
	}
	if !writer.started {
		_, _ = writer.Write(nil)
	}
	meta.Status, meta.Size = "downloaded", writer.bytes
}

type desktopDownloadWriter struct {
	c          *gin.Context
	filename   string
	started    bool
	bytes      int64
	size       int64
	statusCode int
	headers    map[string]string
}

func (w *desktopDownloadWriter) Write(p []byte) (int, error) {
	if !w.started {
		w.c.Header("Content-Type", "application/octet-stream")
		w.c.Header("Content-Length", strconv.FormatInt(w.size, 10))
		w.c.Header("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": w.filename}))
		for k, v := range w.headers {
			if v != "" {
				w.c.Header(k, v)
			}
		}
		if w.statusCode == http.StatusPartialContent {
			w.c.Status(http.StatusPartialContent)
		}
		w.started = true
	}
	n, err := w.c.Writer.Write(p)
	w.bytes += int64(n)
	return n, err
}

func (s *DesktopService) GetDesktopFileTransfer(c *gin.Context)    { s.desktopFileTransfer(c, false) }
func (s *DesktopService) CancelDesktopFileTransfer(c *gin.Context) { s.desktopFileTransfer(c, true) }

func (s *DesktopService) desktopFileTransfer(c *gin.Context, cancel bool) {
	// A finished session may still have a committed upload whose acknowledgement
	// was lost. Its owner can reconcile or cancel it while retaining file access.
	session, ok := s.authorizeDesktopFiles(c, false)
	if !ok {
		return
	}
	id, err := uuid.Parse(c.Param("transferId"))
	if err != nil || id == uuid.Nil {
		desktopFileErrorResponse(c, http.StatusBadRequest, "无效的传输ID")
		return
	}
	resumableHint := c.Query("resumable") == "1" || c.Query("resumable") == "true"
	keys := []string{desktopAgentTransferID(session, id.String()), desktopResumableTransferID(session, id.String())}
	if resumableHint {
		keys = []string{desktopResumableTransferID(session, id.String()), desktopAgentTransferID(session, id.String())}
	}
	var transfer *agentfiles.Transfer
	for idx, key := range keys {
		if cancel {
			transfer, err = s.files.CancelFileTransfer(c.Request.Context(), session.HostID, key)
		} else {
			transfer, err = s.files.GetFileTransfer(c.Request.Context(), session.HostID, key)
		}
		if err == nil || idx == len(keys)-1 || !errors.Is(err, asset.ErrHostFileTransferNotFound) {
			break
		}
	}
	if err != nil {
		writeDesktopFileError(c, err)
		return
	}
	if transfer == nil {
		writeDesktopFileError(c, asset.ErrHostFileOutcomeUnknown)
		return
	}
	transfer.TransferID = id.String()
	if cancel {
		middleware.SetFileTransferAuditMetadata(c, middleware.FileTransferAuditMetadata{HostID: session.HostID, SessionID: session.ID, TransferID: id.String(), Path: transfer.RemotePath, Filename: transfer.Filename, Size: transfer.Size, Status: transfer.Status})
	}
	response.Success(c, transfer)
}

func (s *DesktopService) InitDesktopFileTransfer(c *gin.Context) {
	session, ok := s.authorizeDesktopFiles(c, true)
	if !ok {
		return
	}
	upload, _ := s.desktopFilePolicy()
	if !upload {
		desktopFileErrorResponse(c, http.StatusForbidden, "管理员已禁用桌面文件上传")
		return
	}
	resumableOps, supported := s.files.(DesktopResumableFileOperations)
	if !supported {
		desktopFileErrorResponse(c, http.StatusConflict, asset.ErrHostFileAgentUpgradeRequired.Error())
		return
	}
	id, err := uuid.Parse(c.Param("transferId"))
	if err != nil || id == uuid.Nil {
		desktopFileErrorResponse(c, http.StatusBadRequest, "无效的传输ID")
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16*1024)
	var req agentfiles.ResumableInitRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		desktopFileErrorResponse(c, http.StatusBadRequest, "断点续传参数无效")
		return
	}
	path := strings.TrimSpace(req.Path)
	if len(path) < 3 || !((path[0] >= 'A' && path[0] <= 'Z') || (path[0] >= 'a' && path[0] <= 'z')) || path[1] != ':' || (path[2] != '\\' && path[2] != '/') {
		desktopFileErrorResponse(c, http.StatusBadRequest, "请选择 Windows 目标目录，例如 D:\\Deploy")
		return
	}
	if strings.ContainsAny(req.Filename, "/\\") {
		desktopFileErrorResponse(c, http.StatusBadRequest, "文件名不能包含目录")
		return
	}
	if _, err := asset.SanitizeHostUploadFilename(req.Filename); err != nil {
		writeDesktopFileError(c, err)
		return
	}
	if req.Size < 0 {
		desktopFileErrorResponse(c, http.StatusBadRequest, "文件大小无效")
		return
	}
	if req.Size > agentfiles.MaxResumableUploadBytes {
		desktopFileErrorResponse(c, http.StatusRequestEntityTooLarge, "文件超过断点续传上限")
		return
	}
	policy, err := asset.ParseHostFileConflictPolicy(req.ConflictPolicy)
	if err != nil {
		writeDesktopFileError(c, err)
		return
	}

	meta := middleware.FileTransferAuditMetadata{
		HostID:         session.HostID,
		SessionID:      session.ID,
		TransferID:     id.String(),
		Path:           path,
		Filename:       req.Filename,
		Size:           req.Size,
		ConflictPolicy: string(policy),
		Status:         "failed",
	}
	defer func() { middleware.SetFileTransferAuditMetadata(c, meta) }()

	transfer, err := resumableOps.InitResumableFileUpload(c.Request.Context(), session.HostID, agentfiles.ResumableInitRequest{
		TransferID:     desktopResumableTransferID(session, id.String()),
		Path:           path,
		Filename:       req.Filename,
		Size:           req.Size,
		ConflictPolicy: string(policy),
	})
	if err != nil {
		meta.Error = err.Error()
		writeDesktopFileError(c, err)
		return
	}
	if transfer == nil {
		meta.Status = "unknown"
		writeDesktopFileError(c, asset.ErrHostFileOutcomeUnknown)
		return
	}
	transfer.TransferID = id.String()
	meta.Path, meta.Filename, meta.Size, meta.Status = transfer.RemotePath, transfer.Filename, transfer.Size, transfer.Status
	response.Success(c, transfer)
}

func (s *DesktopService) AppendDesktopFileTransferChunk(c *gin.Context) {
	session, ok := s.authorizeDesktopFiles(c, true)
	if !ok {
		return
	}
	upload, _ := s.desktopFilePolicy()
	if !upload {
		desktopFileErrorResponse(c, http.StatusForbidden, "管理员已禁用桌面文件上传")
		return
	}
	resumableOps, supported := s.files.(DesktopResumableFileOperations)
	if !supported {
		desktopFileErrorResponse(c, http.StatusConflict, asset.ErrHostFileAgentUpgradeRequired.Error())
		return
	}
	id, err := uuid.Parse(c.Param("transferId"))
	if err != nil || id == uuid.Nil {
		desktopFileErrorResponse(c, http.StatusBadRequest, "无效的传输ID")
		return
	}
	offset, err := strconv.ParseInt(strings.TrimSpace(c.GetHeader("X-Upload-Offset")), 10, 64)
	if err != nil || offset < 0 {
		desktopFileErrorResponse(c, http.StatusBadRequest, "缺少有效的分片偏移量 X-Upload-Offset")
		return
	}
	if c.Request.ContentLength > agentfiles.MaxResumableChunkBytes {
		desktopFileErrorResponse(c, http.StatusRequestEntityTooLarge, "单个分片大小超出限制")
		return
	}
	chunkSha256 := strings.TrimSpace(c.GetHeader("X-Chunk-Sha256"))
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, agentfiles.MaxResumableChunkBytes)
	defer func() {
		controller := http.NewResponseController(c.Writer)
		_ = controller.SetReadDeadline(time.Now())
		_ = c.Request.Body.Close()
		_ = controller.SetReadDeadline(time.Time{})
	}()

	meta := middleware.FileTransferAuditMetadata{
		HostID:     session.HostID,
		SessionID:  session.ID,
		TransferID: id.String(),
		Size:       c.Request.ContentLength,
		Status:     "failed",
	}
	defer func() { middleware.SetFileTransferAuditMetadata(c, meta) }()

	transfer, statusCode, err := resumableOps.AppendResumableFileChunk(
		c.Request.Context(),
		session.HostID,
		desktopResumableTransferID(session, id.String()),
		offset,
		c.Request.ContentLength,
		chunkSha256,
		c.Request.Body,
	)
	if err != nil {
		var mismatch *asset.HostFileOffsetMismatchError
		if errors.As(err, &mismatch) && mismatch.Transfer != nil {
			mismatch.Transfer.TransferID = id.String()
			meta.Status = "offset_mismatch"
			meta.Error = mismatch.Error()
			c.JSON(http.StatusConflict, response.Response{
				Code:      http.StatusConflict,
				Message:   mismatch.Error(),
				Data:      mismatch.Transfer,
				Timestamp: time.Now().Unix(),
			})
			return
		}
		meta.Error = err.Error()
		if errors.Is(err, asset.ErrHostFileOutcomeUnknown) {
			meta.Status = "unknown"
		}
		writeDesktopFileError(c, err)
		return
	}
	if transfer == nil {
		meta.Status = "unknown"
		writeDesktopFileError(c, asset.ErrHostFileOutcomeUnknown)
		return
	}
	transfer.TransferID = id.String()
	meta.Path, meta.Filename, meta.Size, meta.ConflictPolicy, meta.Status = transfer.RemotePath, transfer.Filename, transfer.Size, transfer.ConflictPolicy, transfer.Status
	if statusCode == http.StatusAccepted {
		c.JSON(http.StatusAccepted, response.Response{
			Code:      0,
			Message:   "chunk accepted",
			Data:      transfer,
			Timestamp: time.Now().Unix(),
		})
		return
	}
	message := "文件已写入 Windows 目标目录"
	if transfer.Status == "skipped" {
		message = "目标文件已存在，已跳过"
	}
	response.SuccessWithMessage(c, message, transfer)
}

func desktopAgentTransferID(session *asset.DesktopSessionInfo, id string) string {
	// Deterministic receipt scoping survives API restarts without an unbounded
	// in-memory map and prevents querying another session's known transfer UUID.
	scope := fmt.Sprintf("desktop-file:%d:%d:%d:%s:%s", session.UserID, session.ID, session.HostID, session.SessionUUID, id)
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte(scope)).String()
}

func desktopResumableTransferID(session *asset.DesktopSessionInfo, id string) string {
	// Scoped to (userId, hostId, clientTransferId) so the same user reconnecting
	// in a new desktop session can resume an unfinished large upload on the same
	// host while remaining strictly isolated across users and hosts.
	scope := fmt.Sprintf("desktop-resumable-file:%d:%d:%s", session.UserID, session.HostID, id)
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte(scope)).String()
}

func writeDesktopFileError(c *gin.Context, err error) {
	code := http.StatusBadGateway
	var limit *http.MaxBytesError
	switch {
	case errors.Is(err, asset.ErrHostFileUploadTooLarge), errors.As(err, &limit):
		code = http.StatusRequestEntityTooLarge
	case errors.Is(err, asset.ErrHostFileInvalidRequest):
		code = http.StatusBadRequest
	case errors.Is(err, asset.ErrHostFileConflict):
		code = http.StatusConflict
	case errors.Is(err, asset.ErrHostFileTransferNotFound):
		code = http.StatusNotFound
	case errors.Is(err, asset.ErrHostFileAgentUpgradeRequired):
		code = http.StatusConflict
	case errors.Is(err, asset.ErrHostFileOutcomeUnknown):
		code = http.StatusGatewayTimeout
	}
	desktopFileErrorResponse(c, code, err.Error())
}

type desktopUploadRequest struct {
	id, path, filename, policy string
	size                       int64
	reader                     io.Reader
}

func invalidDesktopUpload(message string) error {
	return fmt.Errorf("%w: %s", asset.ErrHostFileInvalidRequest, message)
}

// readDesktopUpload parses only bounded metadata. File contents are streamed
// directly to the Agent, without FormFile/ParseMultipartForm temporary storage.
func readDesktopUpload(r *http.Request) (*desktopUploadRequest, error) {
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, invalidDesktopUpload("请选择要上传的文件")
	}
	fields := map[string]string{}
	for {
		part, err := mr.NextPart()
		if err != nil {
			return nil, invalidDesktopUpload("上传表单不完整")
		}
		if part.FileName() != "" {
			if part.FormName() != "file" {
				return nil, invalidDesktopUpload("文件字段无效")
			}
			_, disposition, err := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
			if err != nil {
				return nil, invalidDesktopUpload("文件名无效")
			}
			filename := disposition["filename"]
			if strings.ContainsAny(filename, "/\\") {
				return nil, invalidDesktopUpload("文件名不能包含目录")
			}
			if _, err := asset.SanitizeHostUploadFilename(filename); err != nil {
				return nil, err
			}
			id, err := uuid.Parse(fields["transferId"])
			if err != nil || id == uuid.Nil {
				return nil, invalidDesktopUpload("请在文件之前提供传输ID")
			}
			size, err := strconv.ParseInt(fields["size"], 10, 64)
			if err != nil || size < 0 {
				return nil, invalidDesktopUpload("请在文件之前提供文件大小")
			}
			if size > asset.HostFileMaxUploadBytes {
				return nil, asset.ErrHostFileUploadTooLarge
			}
			path := strings.TrimSpace(fields["path"])
			if len(path) < 3 || !((path[0] >= 'A' && path[0] <= 'Z') || (path[0] >= 'a' && path[0] <= 'z')) || path[1] != ':' || (path[2] != '\\' && path[2] != '/') {
				return nil, invalidDesktopUpload("请选择 Windows 目标目录，例如 D:\\Deploy")
			}
			policy, err := asset.ParseHostFileConflictPolicy(fields["conflictPolicy"])
			if err != nil {
				return nil, err
			}
			return &desktopUploadRequest{id: id.String(), path: path, filename: filename, policy: string(policy), size: size, reader: &desktopUploadReader{part: part, multipart: mr, expected: size}}, nil
		}
		name := part.FormName()
		if name != "path" && name != "conflictPolicy" && name != "transferId" && name != "size" {
			return nil, invalidDesktopUpload("上传字段无效")
		}
		if _, exists := fields[name]; exists {
			return nil, invalidDesktopUpload("上传字段重复")
		}
		value, err := io.ReadAll(io.LimitReader(part, 4097))
		if err != nil {
			return nil, err
		}
		if len(value) > 4096 {
			return nil, invalidDesktopUpload("上传参数过长")
		}
		fields[name] = string(value)
	}
}

type desktopUploadReader struct {
	part           *multipart.Part
	multipart      *multipart.Reader
	expected, read int64
	done           bool
}

func (r *desktopUploadReader) Read(p []byte) (int, error) {
	if r.done {
		return 0, io.EOF
	}
	n, err := r.part.Read(p)
	r.read += int64(n)
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return n, invalidDesktopUpload("文件传输不完整")
	}
	if r.read > r.expected {
		return n, invalidDesktopUpload("实际文件大小与声明不一致")
	}
	if err == io.EOF {
		if r.read != r.expected {
			return n, invalidDesktopUpload("文件传输不完整")
		}
		// EOF is released to the downstream writer only after the original
		// multipart request's closing boundary has been validated.
		_, finalErr := r.multipart.NextPart()
		if finalErr != io.EOF {
			return n, invalidDesktopUpload("一次只能上传一个文件，元数据必须在文件之前")
		}
		r.done = true
	}
	return n, err
}

func desktopFileErrorResponse(c *gin.Context, status int, message string) {
	c.JSON(status, response.Response{Code: status, Message: message, Timestamp: time.Now().Unix()})
}

type desktopClipboardFileAuditRequest struct {
	TransferID string `json:"transferId"`
	Direction  string `json:"direction"`
	Filename   string `json:"filename"`
	Path       string `json:"path"`
	Size       int64  `json:"size"`
	Status     string `json:"status"`
	Error      string `json:"error"`
}

func (s *DesktopService) RecordDesktopClipboardFileAudit(c *gin.Context) {
	var (
		session *asset.DesktopSessionInfo
		ok      bool
	)
	if s.useCase != nil {
		session, ok = s.authorizeDesktop(c, false)
	} else {
		session, ok = s.authorizeDesktopFiles(c, false)
	}
	if !ok {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	var req desktopClipboardFileAuditRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		desktopFileErrorResponse(c, http.StatusBadRequest, "剪贴板文件审计参数无效")
		return
	}
	req.Filename = strings.TrimSpace(req.Filename)
	if req.Filename == "" || req.Size < 0 {
		desktopFileErrorResponse(c, http.StatusBadRequest, "剪贴板文件审计信息不完整")
		return
	}
	switch req.Direction {
	case "upload", "download":
	default:
		desktopFileErrorResponse(c, http.StatusBadRequest, "剪贴板文件传输方向无效")
		return
	}
	switch req.Status {
	case "uploaded", "downloaded", "cancelled", "failed":
	default:
		desktopFileErrorResponse(c, http.StatusBadRequest, "剪贴板文件传输状态无效")
		return
	}
	auditPath := strings.TrimSpace(req.Path)
	if auditPath == "" {
		auditPath = "rdp-clipboard://" + req.Direction + "/" + req.Filename
	}
	middleware.SetFileTransferAuditMetadata(c, middleware.FileTransferAuditMetadata{
		HostID:     session.HostID,
		SessionID:  session.ID,
		TransferID: req.TransferID,
		Path:       auditPath,
		Filename:   req.Filename,
		Size:       req.Size,
		Status:     "clipboard_" + req.Status,
		Error:      req.Error,
	})
	response.Success(c, gin.H{"recorded": true})
}
