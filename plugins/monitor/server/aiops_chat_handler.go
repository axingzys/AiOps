package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	biz "github.com/ydcloud-dy/opshub/internal/biz/aiops"
	aiopsservice "github.com/ydcloud-dy/opshub/internal/service/aiops"
	"github.com/ydcloud-dy/opshub/pkg/response"
)

func (h *AIOpsHandler) ListChatSessions(c *gin.Context) {
	actor, ok := h.resolveActor(c)
	if !ok {
		return
	}
	baseRunID, _ := strconv.ParseUint(c.Query("baseRunId"), 10, 64)
	keyword := strings.TrimSpace(c.Query("keyword"))
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "25"))
	list, err := h.orchestrator.ListChatSessions(c.Request.Context(), actor, baseRunID, keyword, limit)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, err.Error())
		return
	}
	response.Success(c, list)
}

func (h *AIOpsHandler) RenameChatSession(c *gin.Context) {
	actor, ok := h.resolveActor(c)
	if !ok {
		return
	}
	sessionID, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	if sessionID == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "无效的会话 ID")
		return
	}
	var body struct {
		Title string `json:"title"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "请求参数格式错误")
		return
	}
	vo, err := h.orchestrator.RenameChatSession(c.Request.Context(), actor, sessionID, body.Title)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	response.Success(c, vo)
}

func (h *AIOpsHandler) GetChatSessionDetail(c *gin.Context) {
	actor, ok := h.resolveActor(c)
	if !ok {
		return
	}
	sessionID, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	if sessionID == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "无效的会话 ID")
		return
	}
	detail, err := h.orchestrator.GetChatSessionDetail(c.Request.Context(), actor, sessionID)
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, err.Error())
		return
	}
	response.Success(c, detail)
}

func (h *AIOpsHandler) DeleteChatSession(c *gin.Context) {
	actor, ok := h.resolveActor(c)
	if !ok {
		return
	}
	sessionID, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	if sessionID == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "无效的会话 ID")
		return
	}
	if err := h.orchestrator.DeleteChatSession(c.Request.Context(), actor, sessionID); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	response.Success(c, gin.H{"deleted": true})
}

func (h *AIOpsHandler) GetChatQuickSuggestions(c *gin.Context) {
	_, ok := h.resolveActor(c)
	if !ok {
		return
	}
	scenario := c.Query("scenario")
	response.Success(c, aiopsservice.BuildQuickFollowUpSuggestions(scenario, nil))
}

func (h *AIOpsHandler) SendChatMessageStream(c *gin.Context) {
	actor, ok := h.resolveActor(c)
	if !ok {
		return
	}
	var req aiopsservice.ChatSendRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "对话请求参数格式错误")
		return
	}

	c.Writer.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	c.Writer.Header().Set("Cache-Control", "no-cache, no-transform")
	c.Writer.Header().Set("Connection", "keep-alive")
	c.Writer.Header().Set("X-Accel-Buffering", "no")
	c.Writer.WriteHeader(http.StatusOK)
	c.Writer.Flush()

	writeSSE := func(ev aiopsservice.StreamEvent) {
		raw, err := json.Marshal(ev.Data)
		if err != nil {
			return
		}
		_, _ = fmt.Fprintf(c.Writer, "event: %s\ndata: %s\n\n", ev.Event, string(raw))
		c.Writer.Flush()
	}

	if err := h.orchestrator.SendChatMessageStream(c.Request.Context(), actor, req, writeSSE); err != nil {
		writeSSE(aiopsservice.StreamEvent{
			Event: "error",
			Data:  map[string]string{"message": err.Error()},
		})
	}
}

func (h *AIOpsHandler) ApproveChatSSHStream(c *gin.Context) {
	actor, ok := h.resolveActor(c)
	if !ok {
		return
	}
	var req aiopsservice.ChatApproveRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.SessionID == 0 || req.MessageID == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "审批请求参数无效")
		return
	}

	c.Writer.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	c.Writer.Header().Set("Cache-Control", "no-cache, no-transform")
	c.Writer.Header().Set("Connection", "keep-alive")
	c.Writer.Header().Set("X-Accel-Buffering", "no")
	c.Writer.WriteHeader(http.StatusOK)
	c.Writer.Flush()

	writeSSE := func(ev aiopsservice.StreamEvent) {
		raw, err := json.Marshal(ev.Data)
		if err != nil {
			return
		}
		_, _ = fmt.Fprintf(c.Writer, "event: %s\ndata: %s\n\n", ev.Event, string(raw))
		c.Writer.Flush()
	}

	if err := h.orchestrator.ApproveChatSSHStream(c.Request.Context(), actor, req, writeSSE); err != nil {
		writeSSE(aiopsservice.StreamEvent{
			Event: "error",
			Data:  map[string]string{"message": err.Error()},
		})
	}
}

func (h *AIOpsHandler) ListHostCommandAudits(c *gin.Context) {
	actor, ok := h.resolveActor(c)
	if !ok {
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "15"))
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 15
	}
	q := h.db.WithContext(c.Request.Context()).Model(&biz.HostCommandAudit{})
	if !actor.IsPlatformAdmin {
		q = q.Where("user_id = ?", actor.UserID)
	}
	if kw := strings.TrimSpace(c.Query("keyword")); kw != "" {
		like := "%" + kw + "%"
		q = q.Where("host_name LIKE ? OR host_ip LIKE ? OR command LIKE ? OR username LIKE ?", like, like, like, like)
	}
	var total int64
	_ = q.Count(&total).Error
	var rows []biz.HostCommandAudit
	_ = q.Order("id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&rows).Error
	response.Pagination(c, total, page, pageSize, rows)
}
