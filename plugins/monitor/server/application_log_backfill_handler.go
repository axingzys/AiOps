package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/pkg/agentlogs"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"github.com/ydcloud-dy/opshub/plugins/monitor/service"
)

func (h *ApplicationLogHandler) Backfills(c *gin.Context) {
	src, ok := h.source(c, false)
	if !ok {
		return
	}
	rows, err := h.svc.Backfills(c.Request.Context(), src.ID)
	appLogReply(c, gin.H{"list": rows, "minimumTime": service.BackfillMinimumTime(time.Now().UTC())}, err)
}

func (h *ApplicationLogHandler) StartBackfill(c *gin.Context) {
	src, ok := h.source(c, true)
	if !ok {
		return
	}
	var req service.ApplicationLogBackfillRequest
	if c.ShouldBindJSON(&req) != nil {
		appLogReply(c, nil, errors.New("历史补采参数无效"))
		return
	}
	job, err := h.svc.StartBackfill(c.Request.Context(), src, req)
	appLogReply(c, job, err)
}

func (h *ApplicationLogHandler) SetBackfillState(c *gin.Context) {
	src, ok := h.source(c, true)
	if !ok {
		return
	}
	var req struct {
		Action string `json:"action"`
	}
	id := appLogID(c, "backfillId")
	if id == 0 || c.ShouldBindJSON(&req) != nil {
		appLogReply(c, nil, errors.New("历史补采任务操作无效"))
		return
	}
	job, err := h.svc.SetBackfillState(c.Request.Context(), src.ID, id, req.Action)
	appLogReply(c, job, err)
}

func (h *ApplicationLogHandler) receiveBackfill(c *gin.Context, src model.ApplicationLogSource, jobID string) {
	if src.CollectorMode != "agent" || !service.ApplicationLogBackfillCapable(c.GetHeader("User-Agent")) {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}
	if !strings.HasPrefix(c.GetHeader("Content-Type"), "application/json") {
		c.AbortWithStatus(http.StatusUnsupportedMediaType)
		return
	}
	n, err := strconv.ParseUint(jobID, 10, 32)
	var batch agentlogs.BackfillBatch
	if err != nil || n == 0 || json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 2<<20)).Decode(&batch) != nil {
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}
	err = h.svc.AcceptBackfill(c.Request.Context(), src, uint(n), batch)
	if errors.Is(err, service.ErrApplicationLogBackfillStorage) {
		c.JSON(http.StatusServiceUnavailable, gin.H{"message": err.Error()})
		return
	}
	if err != nil {
		appLogReply(c, nil, err)
		return
	}
	c.Status(http.StatusNoContent)
}
