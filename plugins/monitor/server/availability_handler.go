package server

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	rbacdata "github.com/ydcloud-dy/opshub/internal/data/rbac"
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"github.com/ydcloud-dy/opshub/plugins/monitor/service"
	"gorm.io/gorm"
)

type AvailabilityHandler struct {
	db          *gorm.DB
	svc         *service.AvailabilityService
	permissions rbacbiz.AssetPermissionRepo
	menuChecker monitorMenuPermissionChecker
}

const AvailabilityMenuPermission = "_monitor_monitor_domain"

func NewAvailabilityHandler(db *gorm.DB, checker monitorMenuPermissionChecker) *AvailabilityHandler {
	return &AvailabilityHandler{db: db, svc: service.NewAvailabilityService(db), permissions: rbacdata.NewAssetPermissionRepo(db), menuChecker: checker}
}
func availabilityReply(c *gin.Context, data any, err error) {
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, gorm.ErrRecordNotFound) {
			status = http.StatusNotFound
		}
		if errors.Is(err, service.ErrAvailabilityCredentialScope) {
			status = http.StatusForbidden
		}
		if errors.Is(err, service.ErrAvailabilityBusy) {
			status = http.StatusConflict
		}
		message := err.Error()
		if strings.Contains(message, "Error ") || strings.Contains(message, "sql:") {
			status = 500
			message = "监控数据暂时无法读取，请稍后重试"
		}
		c.JSON(status, gin.H{"code": status, "message": message})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": data})
}
func (h *AvailabilityHandler) actor(c *gin.Context) (service.AvailabilityActor, bool) {
	userID := rbacservice.GetUserID(c)
	if userID == 0 {
		c.JSON(401, gin.H{"code": 401, "message": "未登录"})
		return service.AvailabilityActor{}, false
	}
	actor, err := h.actorForUser(c.Request.Context(), userID)
	if err != nil {
		availabilityReply(c, nil, err)
		return service.AvailabilityActor{}, false
	}
	return actor, true
}

func (h *AvailabilityHandler) actorForUser(ctx context.Context, userID uint) (service.AvailabilityActor, error) {
	roles, err := rbacdata.NewRoleRepo(h.db).GetByUserID(ctx, userID)
	if err != nil {
		return service.AvailabilityActor{}, err
	}
	return service.AvailabilityActor{UserID: userID, Admin: rbacbiz.HasPlatformAction(roles, rbacbiz.ActionPlatformAdminister)}, nil
}
func availabilityID(c *gin.Context) uint {
	n, _ := strconv.ParseUint(c.Param("id"), 10, 32)
	return uint(n)
}
func (h *AvailabilityHandler) hostAllowed(ctx context.Context, actor service.AvailabilityActor, id uint) bool {
	if id == 0 {
		return true
	}
	ok, err := h.permissions.CheckHostOperationPermission(ctx, actor.UserID, id, rbacbiz.PermissionView)
	return err == nil && ok
}
func (h *AvailabilityHandler) ensureMonitor(c *gin.Context, actor service.AvailabilityActor, id uint, write bool) (*model.AvailabilityMonitor, bool) {
	if id == 0 {
		availabilityReply(c, nil, errors.New("监控 ID 无效"))
		return nil, false
	}
	m, err := h.svc.Get(c.Request.Context(), actor, id)
	if err != nil {
		availabilityReply(c, nil, err)
		return nil, false
	}
	if (write && !actor.Admin && m.OwnerID != actor.UserID) || !h.hostAllowed(c.Request.Context(), actor, m.HostID) {
		c.JSON(403, gin.H{"code": 403, "message": "无权操作此监控"})
		return nil, false
	}
	return m, true
}
func (h *AvailabilityHandler) List(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	items, err := h.svc.List(c.Request.Context(), actor)
	if err != nil {
		availabilityReply(c, nil, err)
		return
	}
	visible := make([]service.AvailabilityItem, 0, len(items))
	for _, m := range items {
		if h.hostAllowed(c.Request.Context(), actor, m.HostID) {
			visible = append(visible, m)
		}
	}
	availabilityReply(c, gin.H{"list": visible, "total": len(visible)}, nil)
}
func (h *AvailabilityHandler) Detail(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	id := availabilityID(c)
	if _, ok = h.ensureMonitor(c, actor, id, false); !ok {
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	data, err := h.svc.Detail(c.Request.Context(), actor, id, c.DefaultQuery("window", "24h"), page)
	availabilityReply(c, data, err)
}
func (h *AvailabilityHandler) Save(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	id := uint(0)
	if c.Request.Method == http.MethodPut {
		id = availabilityID(c)
		if _, ok = h.ensureMonitor(c, actor, id, true); !ok {
			return
		}
	}
	var in service.AvailabilityInput
	if err := c.ShouldBindJSON(&in); err != nil {
		availabilityReply(c, nil, errors.New("监控配置格式不正确"))
		return
	}
	if !h.hostAllowed(c.Request.Context(), actor, in.HostID) {
		c.JSON(403, gin.H{"code": 403, "message": "无权关联该主机"})
		return
	}
	if !h.ensureExecution(c, actor, in) {
		return
	}
	if in.CredentialID != 0 || in.Options.ProxyCredentialID != 0 {
		allowed, err := h.menuChecker(c.Request.Context(), actor.UserID, credentialBindPermission)
		if err != nil || !allowed {
			c.JSON(403, gin.H{"code": 403, "message": "缺少凭据绑定权限"})
			return
		}
	}
	m, err := h.svc.Save(c.Request.Context(), actor, id, in)
	if err != nil {
		availabilityReply(c, nil, err)
		return
	}
	availabilityReply(c, gin.H{"id": m.ID, "revision": m.Revision}, nil)
}
func (h *AvailabilityHandler) Delete(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	id := availabilityID(c)
	if _, ok = h.ensureMonitor(c, actor, id, true); !ok {
		return
	}
	availabilityReply(c, nil, h.svc.Delete(c.Request.Context(), actor, id))
}
func (h *AvailabilityHandler) Check(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	id := availabilityID(c)
	if _, ok = h.ensureMonitor(c, actor, id, true); !ok {
		return
	}
	availabilityReply(c, nil, h.svc.Schedule(c.Request.Context(), actor, id))
}
func (h *AvailabilityHandler) Batch(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var in struct {
		IDs              []uint     `json:"ids"`
		Enabled          *bool      `json:"enabled"`
		MaintenanceStart *time.Time `json:"maintenanceStart"`
		MaintenanceEnd   *time.Time `json:"maintenanceEnd"`
		ClearMaintenance bool       `json:"clearMaintenance"`
	}
	if c.ShouldBindJSON(&in) != nil || len(in.IDs) == 0 || len(in.IDs) > 100 {
		availabilityReply(c, nil, errors.New("请选择 1～100 个监控项"))
		return
	}
	if in.Enabled == nil && !in.ClearMaintenance && in.MaintenanceStart == nil {
		availabilityReply(c, nil, errors.New("请选择批量操作"))
		return
	}
	monitors := make([]*model.AvailabilityMonitor, 0, len(in.IDs))
	seen := map[uint]bool{}
	for _, id := range in.IDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		m, allowed := h.ensureMonitor(c, actor, id, true)
		if !allowed {
			return
		}
		monitors = append(monitors, m)
	}
	err := h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		for _, m := range monitors {
			cfg := service.AvailabilityInputFromMonitor(m)
			if in.Enabled != nil {
				cfg.Enabled = *in.Enabled
			}
			if in.MaintenanceStart != nil || in.ClearMaintenance {
				cfg.MaintenanceStart, cfg.MaintenanceEnd = in.MaintenanceStart, in.MaintenanceEnd
			}
			if _, err := service.NewAvailabilityService(tx).Save(c.Request.Context(), actor, m.ID, cfg); err != nil {
				return err
			}
		}
		return nil
	})
	availabilityReply(c, nil, err)
}
func (h *AvailabilityHandler) Groups(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	data, err := h.svc.Groups(c.Request.Context(), actor)
	availabilityReply(c, data, err)
}
func (h *AvailabilityHandler) CreateGroup(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if c.ShouldBindJSON(&in) != nil {
		availabilityReply(c, nil, errors.New("分组配置无效"))
		return
	}
	data, err := h.svc.CreateGroup(c.Request.Context(), actor, in.Name)
	availabilityReply(c, data, err)
}
func (h *AvailabilityHandler) DeleteGroup(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	availabilityReply(c, nil, h.svc.DeleteGroup(c.Request.Context(), actor, availabilityID(c)))
}
func (h *AvailabilityHandler) Options(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var channels []struct {
		ID          uint   `json:"id"`
		Name        string `json:"name"`
		ChannelType string `json:"channelType"`
	}
	if err := h.db.WithContext(c.Request.Context()).Model(&model.AlertChannel{}).Select("id,name,channel_type").Where("enabled = ?", true).Find(&channels).Error; err != nil {
		availabilityReply(c, nil, err)
		return
	}
	credentials := []map[string]any{}
	allowed, err := h.menuChecker(c.Request.Context(), actor.UserID, credentialBindPermission)
	if err == nil && allowed {
		var rows []struct {
			ID         uint
			Name       string
			AuthMethod string
			Category   string
			TargetType string
		}
		if err := h.db.WithContext(c.Request.Context()).Table("credentials").Select("id,name,auth_method,category,target_type").Where("deleted_at IS NULL AND status = ? AND auth_method IN ? AND (expires_at IS NULL OR expires_at > ?)", "enabled", []string{"basic", "bearer", "db_password", "redis_password", "redis_acl", "sasl_plain"}, time.Now()).Find(&rows).Error; err != nil {
			availabilityReply(c, nil, err)
			return
		}
		for _, r := range rows {
			credentials = append(credentials, map[string]any{"id": r.ID, "name": r.Name, "authMethod": r.AuthMethod, "category": r.Category, "targetType": r.TargetType})
		}
	}
	availabilityReply(c, gin.H{"channels": channels, "credentials": credentials, "admin": actor.Admin}, nil)
}

func RegisterAvailabilityRoutes(group *gin.RouterGroup, db *gorm.DB, checker monitorMenuPermissionChecker) {
	h := NewAvailabilityHandler(db, checker)
	routes := group.Group("/availability", requireMonitorMenuPermission(checker, AvailabilityMenuPermission))
	routes.Use(func(c *gin.Context) { c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8<<20); c.Next() })
	routes.GET("", h.List)
	routes.GET("/options", h.Options)
	routes.GET("/https-options", h.HTTPSPortalOptions)
	routes.GET("/groups", h.Groups)
	routes.POST("/groups", h.CreateGroup)
	routes.DELETE("/groups/:id", h.DeleteGroup)
	routes.POST("/batch", h.Batch)
	routes.POST("/import", h.Import)
	routes.GET("/nodes", h.Nodes)
	routes.POST("/nodes", h.SaveNode)
	routes.PUT("/nodes/:id", h.SaveNode)
	routes.DELETE("/nodes/:id", h.DeleteNode)
	routes.GET("/retention", h.Retention)
	routes.PUT("/retention", h.Retention)
	routes.GET("/status-pages", h.StatusPages)
	routes.POST("/status-pages", h.StatusPages)
	routes.PUT("/status-pages/:id", h.StatusPages)
	routes.DELETE("/status-pages/:id", h.StatusPages)
	routes.GET("/export", h.Export)
	routes.POST("/metrics-token", h.MetricsToken)
	routes.POST("/:id/clone", h.Clone)
	routes.POST("/:id/push-token", h.PushToken)
	routes.GET("/:id", h.Detail)
	routes.POST("", h.Save)
	routes.PUT("/:id", h.Save)
	routes.DELETE("/:id", h.Delete)
	routes.POST("/:id/check", h.Check)
}
