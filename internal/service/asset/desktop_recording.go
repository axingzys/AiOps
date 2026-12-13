package asset

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/pkg/middleware"
	"github.com/ydcloud-dy/opshub/pkg/response"
)

func (s *DesktopService) AppendDesktopRecording(c *gin.Context) {
	session, ok := s.authorizeDesktop(c, false)
	if !ok {
		return
	}
	seq, err := strconv.Atoi(c.Query("seq"))
	if err != nil || seq < 0 {
		desktopFileErrorResponse(c, http.StatusBadRequest, "录像分片序号无效")
		return
	}
	controller := http.NewResponseController(c.Writer)
	_ = controller.SetReadDeadline(time.Now().Add(30 * time.Second))
	defer controller.SetReadDeadline(time.Time{})
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, assetbiz.DesktopRecordingMaxChunkBytes)
	isFinal := c.Query("final") == "1" || strings.EqualFold(c.Query("final"), "true")
	isComplete := c.Query("complete") == "1" || strings.EqualFold(c.Query("complete"), "true")
	var meta *assetbiz.RecordingMetadata
	if isFinal {
		meta, err = s.useCase.AppendAndCompleteRecording(c.Request.Context(), session.ID, session.UserID, seq, c.Request.Body, isComplete)
	} else {
		meta, err = s.useCase.AppendRecording(c.Request.Context(), session.ID, session.UserID, seq, c.Request.Body)
	}
	status := "uploaded"
	if err != nil {
		status = "failed"
	}
	size := int64(0)
	if meta != nil {
		size = meta.Bytes
	}
	middleware.SetFileTransferAuditMetadata(c, middleware.FileTransferAuditMetadata{HostID: session.HostID, SessionID: session.ID, Filename: "desktop.webm", Size: size, Status: status})
	if err != nil {
		_ = s.useCase.Close(c.Request.Context(), session.ID, session.UserID, "recording_failed")
		var maxBytesErr *http.MaxBytesError
		if errors.Is(err, assetbiz.ErrDesktopRecordingTooLarge) || errors.As(err, &maxBytesErr) {
			desktopFileErrorResponse(c, http.StatusRequestEntityTooLarge, "录像分片超过大小限制")
			return
		}
		desktopGatewayError(c, err)
		return
	}
	response.Success(c, gin.H{"seq": seq, "bytes": meta.Bytes, "chunks": meta.Chunks, "complete": meta.Complete, "finalized": meta.Finalized})
}

func (s *DesktopService) CompleteDesktopRecording(c *gin.Context) {
	session, ok := s.authorizeDesktop(c, false)
	if !ok {
		return
	}
	var body struct {
		Chunks   int   `json:"chunks"`
		Bytes    int64 `json:"bytes"`
		Complete bool  `json:"complete"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	if err := c.ShouldBindJSON(&body); err != nil {
		desktopFileErrorResponse(c, http.StatusBadRequest, "录像统计无效")
		return
	}
	meta, err := s.useCase.CompleteRecording(c.Request.Context(), session.ID, session.UserID, body.Chunks, body.Bytes, body.Complete)
	if err != nil {
		desktopGatewayError(c, err)
		return
	}
	response.Success(c, meta)
}
