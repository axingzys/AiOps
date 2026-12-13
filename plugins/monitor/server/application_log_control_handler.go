package server

import (
	"errors"
	"strconv"

	"github.com/gin-gonic/gin"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"github.com/ydcloud-dy/opshub/plugins/monitor/service"
	"gorm.io/gorm"
)

func (h *ApplicationLogHandler) SetState(c *gin.Context) {
	src, ok := h.source(c, true)
	if !ok {
		return
	}
	var in struct {
		Enabled *bool `json:"enabled"`
	}
	if c.ShouldBindJSON(&in) != nil || in.Enabled == nil {
		appLogReply(c, nil, errors.New("请选择启动或暂停"))
		return
	}
	action := "pause"
	if *in.Enabled {
		action = "start"
	}
	out, changed, err := h.svc.ControlSource(c.Request.Context(), src.ID, action)
	appLogReply(c, gin.H{"source": out, "changed": changed, "controlStatus": service.ApplicationLogControlStatus(out)}, err)
}

type applicationLogControlResult struct {
	SourceID      uint   `json:"sourceId"`
	Application   string `json:"application"`
	Status        string `json:"status"`
	Message       string `json:"message"`
	ControlStatus string `json:"controlStatus,omitempty"`
}

func (h *ApplicationLogHandler) BulkControl(c *gin.Context) {
	a, ok := h.access.actor(c)
	if !ok {
		return
	}
	var in struct {
		SourceIDs []uint `json:"sourceIds"`
		Action    string `json:"action"`
	}
	if c.ShouldBindJSON(&in) != nil || len(in.SourceIDs) == 0 || len(in.SourceIDs) > 128 || (in.Action != "start" && in.Action != "pause" && in.Action != "delete") {
		appLogReply(c, nil, errors.New("请选择 1 至 128 项并指定启动、暂停或删除"))
		return
	}
	sources := []model.ApplicationLogSource{}
	results := []applicationLogControlResult{}
	seen := map[uint]bool{}
	// Authorize every existing target before changing the first one. Missing rows
	// remain per-item failures so users can retry only those that need attention.
	for _, id := range in.SourceIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		src, err := h.svc.GetSource(c.Request.Context(), id)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			results = append(results, applicationLogControlResult{SourceID: id, Application: "日志源 " + strconv.FormatUint(uint64(id), 10), Status: "failed", Message: "日志源不存在或已删除"})
			continue
		}
		if err != nil {
			appLogReply(c, nil, err)
			return
		}
		allowed, err := h.access.permissions.CheckHostOperationPermission(c.Request.Context(), a.UserID, src.HostID, rbacbiz.PermissionEdit)
		if err != nil || !allowed || (!a.Admin && src.OwnerID != a.UserID) {
			c.JSON(403, gin.H{"code": 403, "message": "无权操作所选日志源"})
			return
		}
		sources = append(sources, src)
	}
	for _, src := range sources {
		r := applicationLogControlResult{SourceID: src.ID, Application: src.Application, Status: "updated"}
		out, changed, err := h.svc.ControlSource(c.Request.Context(), src.ID, in.Action)
		if err != nil {
			r.Status = "failed"
			r.Message = "操作失败，请刷新后重试"
		} else if !changed {
			r.Status = "skipped"
			r.Message = "已处于目标状态"
		} else if in.Action == "delete" {
			r.Status = "deleted"
			r.Message = "已删除"
		} else {
			r.Message = "已提交，等待 Agent 同步"
		}
		if err == nil {
			r.ControlStatus = service.ApplicationLogControlStatus(out)
		}
		results = append(results, r)
	}
	appLogReply(c, gin.H{"list": results}, nil)
}
