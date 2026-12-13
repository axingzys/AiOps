package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	"github.com/ydcloud-dy/opshub/pkg/agentlogs"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"github.com/ydcloud-dy/opshub/plugins/monitor/service"
	"golang.org/x/time/rate"
	"gorm.io/gorm"
)

type ApplicationLogHandler struct {
	db            *gorm.DB
	svc           *service.ApplicationLogService
	access        *AvailabilityHandler
	limits        sync.Map
	historyLimits sync.Map
}

func NewApplicationLogHandler(db *gorm.DB, checker monitorMenuPermissionChecker) *ApplicationLogHandler {
	return &ApplicationLogHandler{db: db, svc: service.NewApplicationLogService(db), access: NewAvailabilityHandler(db, checker)}
}
func appLogID(c *gin.Context, key string) uint {
	n, _ := strconv.ParseUint(c.Param(key), 10, 32)
	return uint(n)
}
func appLogReply(c *gin.Context, data any, err error) {
	if err != nil {
		status := 400
		message := err.Error()
		if errors.Is(err, gorm.ErrRecordNotFound) {
			status = 404
			message = "日志源、规则或事件不存在"
		}
		if strings.Contains(message, "sql:") || strings.Contains(message, "Error ") {
			status = 500
			message = "日志数据暂时不可用"
		}
		c.JSON(status, gin.H{"code": status, "message": message})
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": data})
}
func (h *ApplicationLogHandler) source(c *gin.Context, write bool) (model.ApplicationLogSource, bool) {
	a, ok := h.access.actor(c)
	if !ok {
		return model.ApplicationLogSource{}, false
	}
	id := appLogID(c, "id")
	if id == 0 {
		appLogReply(c, nil, errors.New("日志源 ID 无效"))
		return model.ApplicationLogSource{}, false
	}
	src, err := h.svc.GetSource(c.Request.Context(), id)
	if err != nil {
		appLogReply(c, nil, err)
		return src, false
	}
	permission := uint(rbacbiz.PermissionView)
	if write {
		permission = rbacbiz.PermissionEdit
	}
	allowed, err := h.access.permissions.CheckHostOperationPermission(c.Request.Context(), a.UserID, src.HostID, permission)
	if err != nil || !allowed || (write && !a.Admin && src.OwnerID != a.UserID) {
		c.JSON(403, gin.H{"code": 403, "message": "无权访问该主机的应用日志"})
		return src, false
	}
	return src, true
}
func (h *ApplicationLogHandler) Options(c *gin.Context) {
	a, ok := h.access.actor(c)
	if !ok {
		return
	}
	ids, err := h.access.permissions.GetUserAccessibleHostIDs(c.Request.Context(), a.UserID)
	if err != nil {
		appLogReply(c, nil, err)
		return
	}
	type hostOption struct {
		ID           uint   `json:"id"`
		Name         string `json:"name"`
		IP           string `json:"ip"`
		AgentVersion string `json:"agentVersion"`
	}
	hosts := []hostOption{}
	q := h.db.WithContext(c.Request.Context()).Model(&assetbiz.Host{}).Select("id,name,ip,agent_version")
	if !a.Admin {
		q = q.Where("id IN ?", ids)
	}
	if err := q.Order("name,id").Limit(3000).Find(&hosts).Error; err != nil {
		appLogReply(c, nil, err)
		return
	}
	type channelOption struct {
		ID          uint   `json:"id"`
		Name        string `json:"name"`
		ChannelType string `json:"channelType"`
	}
	channels := []channelOption{}
	if err := h.db.WithContext(c.Request.Context()).Model(&model.AlertChannel{}).Select("id,name,channel_type").Where("enabled = ?", true).Order("id").Find(&channels).Error; err != nil {
		appLogReply(c, nil, err)
		return
	}
	appLogReply(c, gin.H{"hosts": hosts, "channels": channels, "rawRetentionDays": 14, "eventRetentionDays": 90}, nil)
}
func (h *ApplicationLogHandler) List(c *gin.Context) {
	a, ok := h.access.actor(c)
	if !ok {
		return
	}
	ids, err := h.access.permissions.GetUserAccessibleHostIDs(c.Request.Context(), a.UserID)
	if err != nil {
		appLogReply(c, nil, err)
		return
	}
	rows := []model.ApplicationLogSource{}
	q := h.db.WithContext(c.Request.Context()).Where("deleted_at IS NULL")
	if !a.Admin {
		q = q.Where("host_id IN ?", ids)
	}
	if err := q.Order("id DESC").Limit(1000).Find(&rows).Error; err != nil {
		appLogReply(c, nil, err)
		return
	}
	sourceIDs := []uint{}
	hostIDs := []uint{}
	for _, src := range rows {
		sourceIDs = append(sourceIDs, src.ID)
		hostIDs = append(hostIDs, src.HostID)
	}
	type hostInfo struct {
		ID   uint
		Name string
		IP   string
	}
	hosts := []hostInfo{}
	if len(hostIDs) > 0 {
		if err := h.db.WithContext(c.Request.Context()).Model(&assetbiz.Host{}).Select("id,name,ip").Where("id IN ?", hostIDs).Find(&hosts).Error; err != nil {
			appLogReply(c, nil, err)
			return
		}
	}
	byHost := map[uint]hostInfo{}
	for _, host := range hosts {
		byHost[host.ID] = host
	}
	type countInfo struct {
		SourceID uint
		Count    int
	}
	rules := []countInfo{}
	incidents := []countInfo{}
	if len(sourceIDs) > 0 {
		if err := h.db.WithContext(c.Request.Context()).Model(&model.ApplicationLogRule{}).Select("source_id,count(*) AS count").Where("source_id IN ? AND enabled = ? AND deleted_at IS NULL", sourceIDs, true).Group("source_id").Find(&rules).Error; err != nil {
			appLogReply(c, nil, err)
			return
		}
		if err := h.db.WithContext(c.Request.Context()).Model(&model.ApplicationLogIncident{}).Select("source_id,count(*) AS count").Where("source_id IN ? AND status = ?", sourceIDs, "firing").Group("source_id").Find(&incidents).Error; err != nil {
			appLogReply(c, nil, err)
			return
		}
	}
	ruleCounts := map[uint]int{}
	active := map[uint]int{}
	for _, v := range rules {
		ruleCounts[v.SourceID] = v.Count
	}
	for _, v := range incidents {
		active[v.SourceID] = v.Count
	}
	out := []gin.H{}
	for _, src := range rows {
		host, exists := byHost[src.HostID]
		if !exists {
			continue
		}
		out = append(out, gin.H{"source": src, "hostName": host.Name, "hostIp": host.IP, "health": service.ApplicationLogHealth(src, time.Now()), "controlStatus": service.ApplicationLogControlStatus(src), "ruleCount": ruleCounts[src.ID], "firingCount": active[src.ID], "canEdit": a.Admin || src.OwnerID == a.UserID})
	}
	appLogReply(c, gin.H{"list": out, "total": len(out)}, nil)
}
func (h *ApplicationLogHandler) Detail(c *gin.Context) {
	src, ok := h.source(c, false)
	if !ok {
		return
	}
	rules, err := h.svc.Rules(c.Request.Context(), src.ID)
	if err != nil {
		appLogReply(c, nil, err)
		return
	}
	appLogReply(c, gin.H{"source": src, "health": service.ApplicationLogHealth(src, time.Now()), "controlStatus": service.ApplicationLogControlStatus(src), "rules": rules}, nil)
}
func (h *ApplicationLogHandler) Save(c *gin.Context) {
	a, ok := h.access.actor(c)
	if !ok {
		return
	}
	var in struct {
		model.ApplicationLogSource
		DiscoveryID string `json:"discoveryId"`
	}
	if c.ShouldBindJSON(&in) != nil {
		appLogReply(c, nil, errors.New("日志源配置格式无效"))
		return
	}
	id := uint(0)
	if c.Request.Method == http.MethodPut {
		src, ok := h.source(c, true)
		if !ok {
			return
		}
		id = src.ID
	}
	if in.HostID == 0 {
		appLogReply(c, nil, errors.New("请选择主机"))
		return
	}
	allowed, err := h.access.permissions.CheckHostOperationPermission(c.Request.Context(), a.UserID, in.HostID, rbacbiz.PermissionEdit)
	if err != nil || !allowed {
		c.JSON(403, gin.H{"code": 403, "message": "无权配置该主机的日志采集"})
		return
	}
	var host assetbiz.Host
	if h.db.WithContext(c.Request.Context()).Select("id").First(&host, in.HostID).Error != nil {
		appLogReply(c, nil, errors.New("所选主机不存在"))
		return
	}
	if in.DiscoveryID != "" {
		if err := h.svc.ValidateDiscoveredSourceFiles(c.Request.Context(), in.DiscoveryID, a.UserID, a.Admin, in.ApplicationLogSource); err != nil {
			appLogReply(c, nil, err)
			return
		}
	}
	out, err := h.svc.SaveSource(c.Request.Context(), id, a.UserID, in.ApplicationLogSource)
	appLogReply(c, out, err)
}
func (h *ApplicationLogHandler) Delete(c *gin.Context) {
	src, ok := h.source(c, true)
	if !ok {
		return
	}
	appLogReply(c, nil, h.svc.DeleteSource(c.Request.Context(), src.ID))
}
func (h *ApplicationLogHandler) Rules(c *gin.Context) {
	src, ok := h.source(c, false)
	if !ok {
		return
	}
	rows, err := h.svc.Rules(c.Request.Context(), src.ID)
	appLogReply(c, rows, err)
}
func (h *ApplicationLogHandler) SaveRule(c *gin.Context) {
	src, ok := h.source(c, true)
	if !ok {
		return
	}
	var in model.ApplicationLogRule
	if c.ShouldBindJSON(&in) != nil {
		appLogReply(c, nil, errors.New("规则格式无效"))
		return
	}
	id := uint(0)
	if c.Request.Method == http.MethodPut {
		id = appLogID(c, "ruleId")
		if id == 0 {
			appLogReply(c, nil, errors.New("规则 ID 无效"))
			return
		}
	}
	out, err := h.svc.SaveRule(c.Request.Context(), src.ID, id, in)
	appLogReply(c, out, err)
}
func (h *ApplicationLogHandler) DeleteRule(c *gin.Context) {
	src, ok := h.source(c, true)
	if !ok {
		return
	}
	id := appLogID(c, "ruleId")
	if id == 0 {
		appLogReply(c, nil, errors.New("规则 ID 无效"))
		return
	}
	appLogReply(c, nil, h.svc.DeleteRule(c.Request.Context(), src.ID, id))
}
func (h *ApplicationLogHandler) Preview(c *gin.Context) {
	src, ok := h.source(c, false)
	if !ok {
		return
	}
	var in model.ApplicationLogRule
	if c.ShouldBindJSON(&in) != nil {
		appLogReply(c, nil, errors.New("预览条件无效"))
		return
	}
	out, err := h.svc.Preview(c.Request.Context(), src, in)
	appLogReply(c, out, err)
}
func (h *ApplicationLogHandler) Incidents(c *gin.Context) {
	src, ok := h.source(c, false)
	if !ok {
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	rows, total, err := h.svc.Incidents(c.Request.Context(), src.ID, page)
	appLogReply(c, gin.H{"list": rows, "total": total}, err)
}
func (h *ApplicationLogHandler) Close(c *gin.Context) {
	src, ok := h.source(c, true)
	if !ok {
		return
	}
	id := appLogID(c, "incidentId")
	if id == 0 {
		appLogReply(c, nil, errors.New("事件 ID 无效"))
		return
	}
	appLogReply(c, nil, h.svc.CloseIncident(c.Request.Context(), src.ID, id))
}
func (h *ApplicationLogHandler) CollectorBundle(c *gin.Context) {
	src, ok := h.source(c, true)
	if !ok {
		return
	}
	var in struct {
		BaseURL string `json:"baseUrl"`
	}
	if c.ShouldBindJSON(&in) != nil {
		appLogReply(c, nil, errors.New("平台地址无效"))
		return
	}
	// Validate all bundle inputs before invalidating an existing collector token.
	if _, err := h.svc.CollectorBundle(src.ID, in.BaseURL, src.Directory, src.Application, src.Files, strings.Repeat("0", 64)); err != nil {
		appLogReply(c, nil, err)
		return
	}
	_, token, err := h.svc.RotateCollector(c.Request.Context(), src.ID)
	if err != nil {
		appLogReply(c, nil, err)
		return
	}
	archive, err := h.svc.CollectorBundle(src.ID, in.BaseURL, src.Directory, src.Application, src.Files, token)
	if err != nil {
		appLogReply(c, nil, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Header("Content-Disposition", `attachment; filename="opshub-log-collector-`+strconv.Itoa(int(src.ID))+`.zip"`)
	c.Data(200, "application/zip", archive)
}
func (h *ApplicationLogHandler) Query(c *gin.Context) {
	src, ok := h.source(c, false)
	if !ok {
		return
	}
	var in struct {
		Start      string `json:"start"`
		End        string `json:"end"`
		Level      string `json:"level"`
		Pattern    string `json:"pattern"`
		Regex      bool   `json:"regex"`
		Exclude    string `json:"exclude"`
		Limit      int    `json:"limit"`
		ContextAt  string `json:"contextAt"`
		Historical bool   `json:"historical"`
	}
	if c.ShouldBindJSON(&in) != nil {
		appLogReply(c, nil, errors.New("查询条件无效"))
		return
	}
	now := time.Now().UTC()
	start := now.Add(-15 * time.Minute)
	end := now
	var err error
	if in.Start != "" {
		start, err = time.Parse(time.RFC3339Nano, in.Start)
		if err != nil {
			appLogReply(c, nil, errors.New("开始时间无效"))
			return
		}
	}
	if in.End != "" {
		end, err = time.Parse(time.RFC3339Nano, in.End)
		if err != nil {
			appLogReply(c, nil, errors.New("结束时间无效"))
			return
		}
	}
	if in.ContextAt != "" {
		anchor, e := time.Parse(time.RFC3339Nano, in.ContextAt)
		if e != nil {
			appLogReply(c, nil, errors.New("上下文时间无效"))
			return
		}
		start = anchor.Add(-30 * time.Second)
		end = anchor.Add(30 * time.Second)
		if end.After(now) {
			end = now
		}
		in.Level = ""
		in.Pattern = ""
		in.Exclude = ""
		in.Regex = false
	}
	if !end.After(start) || end.After(now.Add(10*time.Second)) || end.Sub(start) > 14*24*time.Hour || start.Before(now.Add(-15*24*time.Hour)) {
		appLogReply(c, nil, errors.New("请选择最近 14 天内的有效查询区间"))
		return
	}
	level := strings.ToUpper(in.Level)
	if level != "" && level != "ERROR" && level != "WARN" && level != "INFO" && level != "DEBUG" {
		appLogReply(c, nil, errors.New("日志级别无效"))
		return
	}
	if len(in.Pattern) > 500 || len(in.Exclude) > 500 {
		appLogReply(c, nil, errors.New("查询关键词过长"))
		return
	}
	if in.Regex {
		if _, err := regexp.Compile(in.Pattern); err != nil {
			appLogReply(c, nil, errors.New("正则表达式无效"))
			return
		}
	}
	loki := h.svc.Loki
	if in.Historical {
		loki = loki.Historical()
	}
	lines, more, err := loki.Lines(c.Request.Context(), src.ID, model.ApplicationLogRule{Level: level, Pattern: in.Pattern, Regex: in.Regex, Exclude: in.Exclude}, start, end, in.Limit)
	appLogReply(c, gin.H{"lines": lines, "truncated": more, "start": start, "end": end, "health": service.ApplicationLogHealth(src, now)}, err)
}
func RegisterApplicationLogRoutes(group *gin.RouterGroup, db *gorm.DB, checker monitorMenuPermissionChecker) {
	h := NewApplicationLogHandler(db, checker)
	g := group.Group("/application-logs", requireMonitorMenuPermission(checker, "_monitor_monitor_application_logs"))
	g.Use(func(c *gin.Context) { c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10); c.Next() })
	g.GET("/options", h.Options)
	g.GET("", h.List)
	g.POST("", h.Save)
	g.POST("/discoveries", h.StartDiscovery)
	g.GET("/discoveries/:discoveryId", h.GetDiscovery)
	g.POST("/bulk", h.BulkCreate)
	g.POST("/bulk-control", h.BulkControl)
	g.GET("/templates", h.Templates)
	g.POST("/templates", h.SaveTemplate)
	g.PUT("/templates/:templateId", h.SaveTemplate)
	g.POST("/templates/:templateId/sync", h.SyncTemplate)
	g.GET("/:id", h.Detail)
	g.PUT("/:id", h.Save)
	g.DELETE("/:id", h.Delete)
	g.POST("/:id/state", h.SetState)
	g.GET("/:id/rules", h.Rules)
	g.POST("/:id/rules", h.SaveRule)
	g.PUT("/:id/rules/:ruleId", h.SaveRule)
	g.DELETE("/:id/rules/:ruleId", h.DeleteRule)
	g.POST("/:id/preview", h.Preview)
	g.POST("/:id/query", h.Query)
	g.GET("/:id/backfills", h.Backfills)
	g.POST("/:id/backfills", h.StartBackfill)
	g.POST("/:id/backfills/:backfillId/state", h.SetBackfillState)
	g.GET("/:id/incidents", h.Incidents)
	g.POST("/:id/incidents/:incidentId/close", h.Close)
	g.POST("/:id/collector-bundle", h.CollectorBundle)
}

type ApplicationLogAgentAuthenticator func(context.Context, string) (uint, error)

func RegisterApplicationLogPublicRoutes(group *gin.RouterGroup, db *gorm.DB, enabled func() bool, authenticators ...ApplicationLogAgentAuthenticator) {
	h := NewApplicationLogHandler(db, nil)
	var authenticate ApplicationLogAgentAuthenticator
	if len(authenticators) > 0 {
		authenticate = authenticators[0]
	}
	group.GET("/application-log-agent/config", func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		token := strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")
		if authenticate == nil || token == "" {
			c.AbortWithStatus(401)
			return
		}
		hostID, err := authenticate(c.Request.Context(), token)
		if err != nil {
			c.AbortWithStatus(401)
			return
		}
		if enabled == nil || !enabled() {
			appLogReply(c, agentlogs.Assignment{Sources: []agentlogs.Source{}}, nil)
			return
		}
		assignment, err := h.svc.AgentSources(c.Request.Context(), hostID)
		if err == nil {
			assignment.Discovery, err = h.svc.AgentDiscoveryTasks(c.Request.Context(), hostID)
		}
		if err == nil && service.ApplicationLogBackfillCapable(c.GetHeader("User-Agent")) {
			// A problem in the optional history queue must never suppress the
			// normal log assignment or its discovery and control tasks.
			historyCtx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
			assignment.Backfill, _ = h.svc.AgentBackfill(historyCtx, hostID)
			cancel()
		}
		appLogReply(c, assignment, err)
	})
	group.POST("/application-log-agent/discovery/:discoveryId", func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		if authenticate == nil || enabled == nil || !enabled() {
			c.AbortWithStatus(404)
			return
		}
		token := strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")
		hostID, err := authenticate(c.Request.Context(), token)
		if err != nil {
			c.AbortWithStatus(401)
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
		var result agentlogs.DiscoveryResult
		if c.ShouldBindJSON(&result) != nil {
			c.AbortWithStatus(400)
			return
		}
		appLogReply(c, gin.H{"accepted": true}, h.svc.CompleteDiscovery(c.Request.Context(), hostID, c.Param("discoveryId"), result))
	})
	group.POST("/application-log-agent/control", func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		if authenticate == nil || enabled == nil || !enabled() {
			c.AbortWithStatus(404)
			return
		}
		token := strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")
		hostID, err := authenticate(c.Request.Context(), token)
		if err != nil {
			c.AbortWithStatus(401)
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
		var result agentlogs.ControlResult
		if c.ShouldBindJSON(&result) != nil || result.SourceID == 0 || len(result.Error) > 1000 {
			c.AbortWithStatus(400)
			return
		}
		appLogReply(c, gin.H{"accepted": true}, h.svc.AcknowledgeControl(c.Request.Context(), hostID, result))
	})
	g := group.Group("/application-logs/:id")
	g.Use(func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		if enabled == nil || !enabled() {
			c.AbortWithStatus(404)
			return
		}
		id := appLogID(c, "id")
		header := c.GetHeader("Authorization")
		if !strings.HasPrefix(header, "Bearer ") {
			c.AbortWithStatus(401)
			return
		}
		token := strings.TrimPrefix(header, "Bearer ")
		var src model.ApplicationLogSource
		var err error
		if strings.Count(token, ".") == 2 && authenticate != nil {
			var hostID uint
			hostID, err = authenticate(c.Request.Context(), token)
			if err == nil {
				src, err = h.svc.GetSource(c.Request.Context(), id)
				if err == nil && (src.HostID != hostID || src.CollectorMode != "agent" || !src.Enabled) {
					err = errors.New("日志源未分配给该 Agent")
				}
			}
		} else {
			src, err = h.svc.Collector(c.Request.Context(), id, token)
		}
		if err != nil {
			c.AbortWithStatus(401)
			return
		}
		if src.CollectorMode == "agent" && c.GetHeader("X-OpsHub-Log-Revision") != service.ApplicationLogAgentSource(src).Revision {
			c.AbortWithStatus(409)
			return
		}
		var host assetbiz.Host
		if h.db.WithContext(c.Request.Context()).Select("id,agent_version").First(&host, src.HostID).Error != nil {
			c.AbortWithStatus(403)
			return
		}
		if src.CollectorMode == "agent" {
			header := c.GetHeader("X-OpsHub-Log-Control-Revision")
			if header != "" {
				n, err := strconv.ParseUint(header, 10, 64)
				if err != nil || uint(n) != src.ControlRevision {
					c.AbortWithStatus(409)
					return
				}
			} else if service.ApplicationLogControlCapable(host.AgentVersion) {
				c.AbortWithStatus(409)
				return
			}
		}
		limits := &h.limits
		perSecond, burst := rate.Limit(2), 10
		if c.Query("backfill") != "" {
			limits = &h.historyLimits
			perSecond, burst = 1, 2
		}
		value, _ := limits.LoadOrStore(id, rate.NewLimiter(perSecond, burst))
		if !value.(*rate.Limiter).Allow() {
			c.AbortWithStatus(429)
			return
		}
		c.Set("applicationLogSource", src)
		c.Next()
	})
	g.POST("/push", func(c *gin.Context) {
		src := c.MustGet("applicationLogSource").(model.ApplicationLogSource)
		if jobID, historical := c.GetQuery("backfill"); historical {
			h.receiveBackfill(c, src, jobID)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 4<<20))
		if err != nil || len(body) == 0 {
			c.AbortWithStatus(413)
			return
		}
		kind := c.GetHeader("Content-Type")
		if !strings.HasPrefix(kind, "application/x-protobuf") && !strings.HasPrefix(kind, "application/json") {
			c.AbortWithStatus(415)
			return
		}
		err = h.svc.Loki.Push(c.Request.Context(), src.ID, bytes.NewReader(body), kind)
		if err != nil {
			h.db.WithContext(c.Request.Context()).Model(&model.ApplicationLogSource{}).Where("id = ?", src.ID).Update("last_push_error", "日志存储写入失败")
			c.JSON(503, gin.H{"message": "日志存储暂时不可用"})
			return
		}
		now := time.Now().UTC()
		h.db.WithContext(c.Request.Context()).Model(&model.ApplicationLogSource{}).Where("id = ?", src.ID).Updates(map[string]any{"last_ingested_at": now, "last_push_error": ""})
		c.Status(204)
	})
	g.POST("/heartbeat", func(c *gin.Context) {
		src := c.MustGet("applicationLogSource").(model.ApplicationLogSource)
		var in struct {
			agentlogs.Health
			Healthy *bool `json:"healthy"`
		}
		if json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 4096)).Decode(&in) != nil || in.Healthy == nil {
			c.AbortWithStatus(400)
			return
		}
		var err error
		if src.CollectorMode == "agent" {
			in.Health.Healthy = *in.Healthy && in.ActiveFiles == len(src.Files)
			if header := c.GetHeader("X-OpsHub-Log-Control-Revision"); header != "" {
				n, _ := strconv.ParseUint(header, 10, 64)
				if in.Health.ControlRevision != uint(n) {
					c.AbortWithStatus(409)
					return
				}
			}
			err = h.svc.AgentHeartbeat(c.Request.Context(), src, in.Health)
		} else {
			err = h.svc.Heartbeat(c.Request.Context(), src.ID, *in.Healthy)
		}
		if err != nil {
			c.AbortWithStatus(503)
			return
		}
		c.Status(204)
	})
}
