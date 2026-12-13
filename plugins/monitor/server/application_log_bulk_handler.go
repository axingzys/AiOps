package server

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	"github.com/ydcloud-dy/opshub/pkg/agentlogs"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"github.com/ydcloud-dy/opshub/plugins/monitor/service"
)

func (h *ApplicationLogHandler) hostWrite(c *gin.Context, hostID uint) (uint, bool, bool) {
	a, ok := h.access.actor(c)
	if !ok {
		return 0, false, false
	}
	allowed, err := h.access.permissions.CheckHostOperationPermission(c.Request.Context(), a.UserID, hostID, uint(rbacbiz.PermissionEdit))
	if hostID == 0 || err != nil || !allowed {
		c.JSON(403, gin.H{"code": 403, "message": "无权管理该主机的应用日志"})
		return 0, false, false
	}
	return a.UserID, a.Admin, true
}
func (h *ApplicationLogHandler) StartDiscovery(c *gin.Context) {
	var in struct {
		HostID uint `json:"hostId"`
		agentlogs.DiscoveryRequest
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		appLogReply(c, nil, errors.New("扫描参数无效"))
		return
	}
	owner, _, ok := h.hostWrite(c, in.HostID)
	if !ok {
		return
	}
	out, err := h.svc.StartDiscovery(c.Request.Context(), in.HostID, owner, in.DiscoveryRequest)
	appLogReply(c, out, err)
}
func (h *ApplicationLogHandler) discovery(c *gin.Context, id string) (service.ApplicationLogDiscoveryView, uint, bool) {
	out, err := h.svc.Discovery(c.Request.Context(), id)
	if err != nil {
		appLogReply(c, nil, err)
		return out, 0, false
	}
	owner, admin, ok := h.hostWrite(c, out.HostID)
	if !ok {
		return out, 0, false
	}
	if !admin && out.OwnerID != owner {
		c.JSON(403, gin.H{"code": 403, "message": "无权使用此扫描任务"})
		return out, 0, false
	}
	return out, owner, true
}
func (h *ApplicationLogHandler) GetDiscovery(c *gin.Context) {
	out, _, ok := h.discovery(c, c.Param("discoveryId"))
	if ok {
		appLogReply(c, out, nil)
	}
}
func (h *ApplicationLogHandler) template(c *gin.Context, id uint) (model.ApplicationLogTemplate, bool) {
	a, ok := h.access.actor(c)
	var t model.ApplicationLogTemplate
	if !ok {
		return t, false
	}
	q := h.db.WithContext(c.Request.Context())
	if !a.Admin {
		q = q.Where("owner_id IN ?", []uint{0, a.UserID})
	}
	if err := q.First(&t, id).Error; err != nil {
		appLogReply(c, nil, err)
		return t, false
	}
	return t, true
}
func (h *ApplicationLogHandler) Templates(c *gin.Context) {
	a, ok := h.access.actor(c)
	if !ok {
		return
	}
	out := []model.ApplicationLogTemplate{}
	q := h.db.WithContext(c.Request.Context())
	if !a.Admin {
		q = q.Where("owner_id IN ?", []uint{0, a.UserID})
	}
	err := q.Order("owner_id,id").Limit(200).Find(&out).Error
	appLogReply(c, gin.H{"list": out}, err)
}
func (h *ApplicationLogHandler) SaveTemplate(c *gin.Context) {
	a, ok := h.access.actor(c)
	if !ok {
		return
	}
	var in model.ApplicationLogTemplate
	if err := c.ShouldBindJSON(&in); err != nil {
		appLogReply(c, nil, errors.New("模板参数无效"))
		return
	}
	in.ID = appLogID(c, "templateId")
	out, err := h.svc.SaveTemplate(c.Request.Context(), a.UserID, in, a.Admin)
	appLogReply(c, out, err)
}
func (h *ApplicationLogHandler) BulkCreate(c *gin.Context) {
	var in service.ApplicationLogBulkRequest
	if err := c.ShouldBindJSON(&in); err != nil {
		appLogReply(c, nil, errors.New("批量接入参数无效"))
		return
	}
	_, owner, ok := h.discovery(c, in.DiscoveryID)
	if !ok {
		return
	}
	templates := map[uint]model.ApplicationLogTemplate{}
	for _, id := range in.TemplateIDs {
		if id == 0 {
			continue
		}
		t, ok := h.template(c, id)
		if !ok {
			return
		}
		templates[id] = t
	}
	out, err := h.svc.BulkCreate(c.Request.Context(), owner, in, templates)
	appLogReply(c, gin.H{"list": out}, err)
}
func (h *ApplicationLogHandler) SyncTemplate(c *gin.Context) {
	t, ok := h.template(c, appLogID(c, "templateId"))
	if !ok {
		return
	}
	a, ok := h.access.actor(c)
	if !ok {
		return
	}
	var in struct {
		SourceIDs  []uint `json:"sourceIds"`
		ChannelIDs []uint `json:"channelIds"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || len(in.SourceIDs) == 0 || len(in.SourceIDs) > 128 {
		appLogReply(c, nil, errors.New("请选择 1 至 128 个日志源"))
		return
	}
	// Check all permissions before mutating the first source.
	sources := []model.ApplicationLogSource{}
	seen := map[uint]bool{}
	for _, id := range in.SourceIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		src, err := h.svc.GetSource(c.Request.Context(), id)
		if err != nil {
			appLogReply(c, nil, err)
			return
		}
		if _, _, ok := h.hostWrite(c, src.HostID); !ok {
			return
		}
		if !a.Admin && src.OwnerID != a.UserID {
			c.JSON(http.StatusForbidden, gin.H{"code": 403, "message": "无权修改所选日志源"})
			return
		}
		sources = append(sources, src)
	}
	out := []service.ApplicationLogBulkResult{}
	for _, src := range sources {
		r := service.ApplicationLogBulkResult{Application: src.Application, SourceID: src.ID, Status: "updated", Message: "已同步模板"}
		if err := h.svc.ApplyTemplate(c.Request.Context(), src.ID, t, in.ChannelIDs); err != nil {
			r.Status = "failed"
			r.Message = "同步失败：" + err.Error()
		}
		out = append(out, r)
	}
	appLogReply(c, gin.H{"list": out}, nil)
}
