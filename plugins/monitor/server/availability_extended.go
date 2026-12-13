package server

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"github.com/ydcloud-dy/opshub/plugins/monitor/service"
	"gorm.io/gorm"
)

func (h *AvailabilityHandler) ensureExecution(c *gin.Context, a service.AvailabilityActor, in service.AvailabilityInput) bool {
	if in.ProbeNodeID != 0 {
		var n model.AvailabilityProbeNode
		q := h.db.WithContext(c.Request.Context())
		if !a.Admin {
			q = q.Where("owner_id IN ?", []uint{0, a.UserID})
		}
		if q.First(&n, in.ProbeNodeID).Error != nil || !h.hostAllowed(c.Request.Context(), a, n.HostID) {
			c.JSON(403, gin.H{"code": 403, "message": "无权使用该探测节点"})
			return false
		}
	}
	ids := append([]uint{}, in.Dependencies...)
	if in.Type == "group" {
		ids = append(ids, in.Options.MemberIDs...)
	}
	for _, id := range ids {
		if _, ok := h.ensureMonitor(c, a, id, false); !ok {
			return false
		}
	}
	return true
}
func (h *AvailabilityHandler) Nodes(c *gin.Context) {
	a, ok := h.actor(c)
	if !ok {
		return
	}
	q := h.db.WithContext(c.Request.Context())
	if !a.Admin {
		q = q.Where("owner_id IN ?", []uint{0, a.UserID})
	}
	rows := []model.AvailabilityProbeNode{}
	if e := q.Order("name,id").Find(&rows).Error; e != nil {
		availabilityReply(c, nil, e)
		return
	}
	out := []gin.H{}
	for _, n := range rows {
		if !h.hostAllowed(c.Request.Context(), a, n.HostID) {
			continue
		}
		var host assetbiz.Host
		if h.db.WithContext(c.Request.Context()).Select("id,os_type,agent_version,agent_last_heartbeat_at").First(&host, n.HostID).Error != nil {
			continue
		}
		online := host.AgentLastHeartbeatAt != nil && time.Since(*host.AgentLastHeartbeatAt) < 3*time.Minute
		out = append(out, gin.H{"id": n.ID, "hostId": n.HostID, "name": n.Name, "location": n.Location, "enabled": n.Enabled, "agentVersion": host.AgentVersion, "osType": host.OSType, "online": online, "canEdit": a.Admin || n.OwnerID == a.UserID})
	}
	availabilityReply(c, out, nil)
}
func (h *AvailabilityHandler) SaveNode(c *gin.Context) {
	a, ok := h.actor(c)
	if !ok {
		return
	}
	var in model.AvailabilityProbeNode
	if c.ShouldBindJSON(&in) != nil {
		availabilityReply(c, nil, errors.New("节点配置格式无效"))
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	in.Location = strings.TrimSpace(in.Location)
	if in.HostID == 0 || in.Name == "" || len(in.Name) > 100 || len(in.Location) > 100 {
		availabilityReply(c, nil, errors.New("请填写节点名称、主机和机房位置"))
		return
	}
	if !h.hostAllowed(c.Request.Context(), a, in.HostID) {
		c.JSON(403, gin.H{"code": 403, "message": "无权使用该主机"})
		return
	}
	var host assetbiz.Host
	if h.db.WithContext(c.Request.Context()).First(&host, in.HostID).Error != nil || host.AgentID == "" {
		availabilityReply(c, nil, errors.New("请先在该主机部署 Agent"))
		return
	}
	in.ID = availabilityID(c)
	if in.ID == 0 {
		in.OwnerID = a.UserID
		availabilityReply(c, &in, h.db.WithContext(c.Request.Context()).Create(&in).Error)
		return
	}
	var old model.AvailabilityProbeNode
	q := h.db.WithContext(c.Request.Context())
	if !a.Admin {
		q = q.Where("owner_id = ?", a.UserID)
	}
	if e := q.First(&old, in.ID).Error; e != nil {
		availabilityReply(c, nil, e)
		return
	}
	if old.HostID != in.HostID {
		availabilityReply(c, nil, errors.New("节点主机不可更换，请新建节点"))
		return
	}
	old.Name, old.Location, old.Enabled = in.Name, in.Location, in.Enabled
	availabilityReply(c, &old, h.db.WithContext(c.Request.Context()).Save(&old).Error)
}
func (h *AvailabilityHandler) DeleteNode(c *gin.Context) {
	a, ok := h.actor(c)
	if !ok {
		return
	}
	id := availabilityID(c)
	var n model.AvailabilityProbeNode
	q := h.db.WithContext(c.Request.Context())
	if !a.Admin {
		q = q.Where("owner_id = ?", a.UserID)
	}
	if e := q.First(&n, id).Error; e != nil {
		availabilityReply(c, nil, e)
		return
	}
	if !h.hostAllowed(c.Request.Context(), a, n.HostID) {
		c.JSON(403, gin.H{"code": 403, "message": "无权操作该节点"})
		return
	}
	var count int64
	if e := h.db.Model(&model.AvailabilityMonitor{}).Where("probe_node_id = ?", id).Count(&count).Error; e != nil {
		availabilityReply(c, nil, e)
		return
	}
	if count > 0 {
		availabilityReply(c, nil, errors.New("请先移出使用该节点的监控项"))
		return
	}
	availabilityReply(c, nil, h.db.Delete(&n).Error)
}
func (h *AvailabilityHandler) Retention(c *gin.Context) {
	a, ok := h.actor(c)
	if !ok {
		return
	}
	if c.Request.Method == http.MethodGet {
		availabilityReply(c, h.svc.Retention(c.Request.Context()), nil)
		return
	}
	if !a.Admin {
		c.JSON(403, gin.H{"code": 403, "message": "仅管理员可以设置保留策略"})
		return
	}
	var in model.AvailabilityRetention
	if c.ShouldBindJSON(&in) != nil {
		availabilityReply(c, nil, errors.New("保留策略格式无效"))
		return
	}
	availabilityReply(c, nil, h.svc.SaveRetention(c.Request.Context(), in))
}
func (h *AvailabilityHandler) PushToken(c *gin.Context) {
	a, ok := h.actor(c)
	if !ok {
		return
	}
	id := availabilityID(c)
	if _, ok := h.ensureMonitor(c, a, id, true); !ok {
		return
	}
	token, e := h.svc.RotatePushToken(c.Request.Context(), a, id)
	c.Header("Cache-Control", "no-store")
	availabilityReply(c, gin.H{"token": token, "endpoint": "/api/v1/public/availability/push"}, e)
}
func (h *AvailabilityHandler) StatusPages(c *gin.Context) {
	a, ok := h.actor(c)
	if !ok {
		return
	}
	if !a.Admin {
		c.JSON(403, gin.H{"code": 403, "message": "仅管理员可以管理状态页"})
		return
	}
	ctx := c.Request.Context()
	switch c.Request.Method {
	case http.MethodGet:
		rows := []model.AvailabilityStatusPage{}
		availabilityReply(c, &rows, h.db.WithContext(ctx).Order("id DESC").Find(&rows).Error)
	case http.MethodDelete:
		availabilityReply(c, nil, h.db.WithContext(ctx).Delete(&model.AvailabilityStatusPage{}, availabilityID(c)).Error)
	default:
		var in model.AvailabilityStatusPage
		if c.ShouldBindJSON(&in) != nil {
			availabilityReply(c, nil, errors.New("状态页配置格式无效"))
			return
		}
		in.ID = availabilityID(c)
		for _, entry := range in.Entries {
			if _, ok := h.ensureMonitor(c, a, entry.MonitorID, false); !ok {
				return
			}
		}
		out, e := h.svc.SaveStatusPage(ctx, a, in)
		availabilityReply(c, out, e)
	}
}
func (h *AvailabilityHandler) Export(c *gin.Context) {
	a, ok := h.actor(c)
	if !ok {
		return
	}
	rows, e := h.svc.List(c.Request.Context(), a)
	if e != nil {
		availabilityReply(c, nil, e)
		return
	}
	groups, e := h.svc.Groups(c.Request.Context(), a)
	if e != nil {
		availabilityReply(c, nil, e)
		return
	}
	names := map[uint]string{}
	for _, g := range groups {
		names[g.ID] = g.Name
	}
	items := []gin.H{}
	for _, row := range rows {
		if !h.hostAllowed(c.Request.Context(), a, row.HostID) {
			continue
		}
		in := service.AvailabilityInputFromMonitor(&row.AvailabilityMonitor)
		in.Notify = false
		in.ChannelIDs = nil
		in.GroupID = 0
		in.HostID = 0
		in.ProbeNodeID = 0
		in.Dependencies = nil
		in.Revision = 0
		if in.CredentialID != 0 || row.RequestConfigured || in.Options.ProxyCredentialID != 0 || in.Type == "push" || in.Type == "group" || in.Type == "docker" || in.Type == "system_service" || in.Type == "pm2" {
			in.Enabled = false
		}
		in.CredentialID = 0
		in.Options.ProxyCredentialID = 0
		in.Options.MemberIDs = nil
		items = append(items, gin.H{"sourceKey": "native:" + strconv.FormatUint(uint64(row.ID), 10) + ":" + strconv.FormatInt(row.CreatedAt.Unix(), 10), "groupName": names[row.GroupID], "config": in, "needsCredential": row.CredentialID != 0, "needsRequest": row.RequestConfigured})
	}
	c.Header("Cache-Control", "no-store")
	availabilityReply(c, gin.H{"format": "opshub-availability-v2", "items": items}, nil)
}

// Public routes are separately registered; none bypass authentication on admin APIs.
func RegisterAvailabilityPublicRoutes(r *gin.RouterGroup, db *gorm.DB, enabled func() bool) {
	svc := service.NewAvailabilityService(db)
	g := r.Group("/availability")
	g.Use(func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		if !enabled() {
			c.AbortWithStatus(404)
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
		c.Next()
	})
	registerAvailabilitySharing(g, svc)
	g.GET("/status/:slug", func(c *gin.Context) {
		out, e := svc.PublicPage(c.Request.Context(), c.Param("slug"))
		if e != nil {
			c.JSON(404, gin.H{"code": 404, "message": "状态页不存在"})
			return
		}
		availabilityReply(c, out, nil)
	})
	g.POST("/push", func(c *gin.Context) {
		token := strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")
		var in struct {
			Status  string   `json:"status"`
			Latency *float64 `json:"latency"`
		}
		if c.ShouldBindJSON(&in) != nil {
			c.JSON(400, gin.H{"code": 400, "message": "心跳参数无效"})
			return
		}
		if in.Status == "" {
			in.Status = "up"
		}
		if e := svc.IngestPush(c.Request.Context(), token, in.Status, in.Latency); e != nil {
			c.JSON(400, gin.H{"code": 400, "message": e.Error()})
			return
		}
		availabilityReply(c, gin.H{"accepted": true}, nil)
	})
}
