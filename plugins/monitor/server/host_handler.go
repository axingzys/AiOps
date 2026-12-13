package server

import (
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/internal/biz/inspection"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	rbacdata "github.com/ydcloud-dy/opshub/internal/data/rbac"
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"github.com/ydcloud-dy/opshub/plugins/monitor/service"
	"gorm.io/gorm"
)

type HostHandler struct {
	hostService  *service.HostMonitorService
	alertService *service.HostAlertService
	permissions  rbacbiz.AssetPermissionRepo
	roles        rbacbiz.RoleRepo
	db           *gorm.DB
}

func NewHostHandler(db *gorm.DB) *HostHandler {
	return &HostHandler{
		hostService:  service.NewHostMonitorService(db),
		alertService: service.NewHostAlertService(db),
		permissions:  rbacdata.NewAssetPermissionRepo(db),
		roles:        rbacdata.NewRoleRepo(db),
		db:           db,
	}
}

// A nil scope means a verified administrator. A non-nil empty scope grants
// no hosts and must remain restricted when passed to a query.
func (h *HostHandler) hostScope(c *gin.Context, permission uint) ([]uint, bool) {
	actor := rbacservice.GetUserID(c)
	if actor == 0 {
		c.JSON(401, gin.H{"code": 401, "message": "未登录"})
		return nil, false
	}
	ctx := c.Request.Context()
	active, err := rbacdata.IsActiveUser(ctx, h.db, actor)
	if err != nil {
		c.JSON(500, gin.H{"code": 500, "message": "主机访问权限检查失败"})
		return nil, false
	}
	if !active {
		denyHostMonitorScope(c)
		return nil, false
	}
	roles, err := h.roles.GetByUserID(ctx, actor)
	if err != nil {
		c.JSON(500, gin.H{"code": 500, "message": "主机访问权限检查失败"})
		return nil, false
	}
	if rbacbiz.HasPlatformAction(roles, rbacbiz.ActionHostManageAll) {
		return nil, true
	}
	ids, err := h.permissions.GetUserAccessibleHostIDsWithPermission(ctx, actor, permission)
	if err != nil {
		c.JSON(500, gin.H{"code": 500, "message": "主机访问权限检查失败"})
		return nil, false
	}
	if ids == nil {
		ids = []uint{}
	}
	return ids, true
}

func denyHostMonitorScope(c *gin.Context) {
	c.JSON(403, gin.H{"code": 403, "message": "主机告警或监控目标不在授权范围内"})
}

func allowMonitorHost(c *gin.Context, ids []uint, hostID uint) bool {
	if hostID != 0 && (ids == nil || slices.Contains(ids, hostID)) {
		return true
	}
	denyHostMonitorScope(c)
	return false
}

func handleHostAlertWriteError(c *gin.Context, err error, failure string) {
	switch {
	case errors.Is(err, service.ErrHostAlertScopeDenied):
		denyHostMonitorScope(c)
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.JSON(404, gin.H{"code": 404, "message": "主机告警规则或事件不存在"})
	default:
		c.JSON(500, gin.H{"code": 500, "message": failure})
	}
}

func filterHostMonitorRules(rules []model.HostAlertRule, ids []uint) []model.HostAlertRule {
	if ids == nil {
		return rules
	}
	filtered := make([]model.HostAlertRule, 0, len(rules))
	for i := range rules {
		if service.HostAlertRuleWithinScope(&rules[i], ids) {
			filtered = append(filtered, rules[i])
		}
	}
	return filtered
}

func ruleEventVisible(event inspection.RuleEvent, ids []uint) bool {
	if ids == nil {
		return true
	}
	if event.Before == nil && event.After == nil {
		return false
	}
	for _, snapshot := range []*inspection.RuleSnapshot{event.Before, event.After} {
		if snapshot == nil {
			continue
		}
		if len(snapshot.Resources) != 0 || len(snapshot.HostIDs) == 0 {
			return false
		}
		for _, hostID := range snapshot.HostIDs {
			if !slices.Contains(ids, hostID) {
				return false
			}
		}
	}
	return true
}

func (h *HostHandler) ListHosts(c *gin.Context) {
	ids, allowed := h.hostScope(c, rbacbiz.PermissionView)
	if !allowed {
		return
	}

	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "10"))

	data, err := h.hostService.ListHostsForScope(c.Request.Context(), c.Query("keyword"), c.Query("health"), c.Query("osType"), page, pageSize, ids)
	if err != nil {
		c.JSON(500, gin.H{"code": 500, "message": "获取主机监控列表失败", "error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"code": 0, "message": "success", "data": data})
}

func (h *HostHandler) GetHostOverview(c *gin.Context) {
	hostID, ok := parseUintParam(c, "id")
	if !ok {
		return
	}

	ids, allowed := h.hostScope(c, rbacbiz.PermissionView)
	if !allowed || !allowMonitorHost(c, ids, hostID) {
		return
	}

	data, err := h.hostService.GetOverview(c.Request.Context(), hostID)
	if err != nil {
		c.JSON(500, gin.H{"code": 500, "message": "获取主机监控详情失败", "error": err.Error()})
		return
	}
	data.AlertRules = filterHostMonitorRules(data.AlertRules, ids)
	c.JSON(200, gin.H{"code": 0, "message": "success", "data": data})
}

func (h *HostHandler) GetHostHistory(c *gin.Context) {
	hostID, ok := parseUintParam(c, "id")
	if !ok {
		return
	}

	ids, allowed := h.hostScope(c, rbacbiz.PermissionView)
	if !allowed || !allowMonitorHost(c, ids, hostID) {
		return
	}

	data, err := h.hostService.GetHistory(c.Request.Context(), hostID, c.DefaultQuery("range", "1h"))
	if err != nil {
		c.JSON(500, gin.H{"code": 500, "message": "获取主机历史趋势失败", "error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"code": 0, "message": "success", "data": data})
}

func (h *HostHandler) ListHostProcesses(c *gin.Context) {
	hostID, ok := parseUintParam(c, "id")
	if !ok {
		return
	}

	ids, allowed := h.hostScope(c, rbacbiz.PermissionView)
	if !allowed || !allowMonitorHost(c, ids, hostID) {
		return
	}

	data, err := h.hostService.GetProcesses(c.Request.Context(), hostID)
	if err != nil {
		c.JSON(500, gin.H{"code": 500, "message": "获取主机进程失败", "error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"code": 0, "message": "success", "data": data})
}

func (h *HostHandler) ListHostPorts(c *gin.Context) {
	hostID, ok := parseUintParam(c, "id")
	if !ok {
		return
	}

	ids, allowed := h.hostScope(c, rbacbiz.PermissionView)
	if !allowed || !allowMonitorHost(c, ids, hostID) {
		return
	}

	data, err := h.hostService.GetPorts(c.Request.Context(), hostID)
	if err != nil {
		c.JSON(500, gin.H{"code": 500, "message": "获取监听端口失败", "error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"code": 0, "message": "success", "data": data})
}

func (h *HostHandler) ListHostAlertRules(c *gin.Context) {
	ids, allowed := h.hostScope(c, rbacbiz.PermissionView)
	if !allowed {
		return
	}

	data, err := h.alertService.ListRules(c.Request.Context())
	if err != nil {
		c.JSON(500, gin.H{"code": 500, "message": "获取主机告警规则失败", "error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"code": 0, "message": "success", "data": filterHostMonitorRules(data, ids)})
}

func (h *HostHandler) GetHostAlertRule(c *gin.Context) {
	ruleID, ok := parseUintParam(c, "id")
	if !ok {
		return
	}

	ids, allowed := h.hostScope(c, rbacbiz.PermissionView)
	if !allowed {
		return
	}

	data, err := h.alertService.GetRule(c.Request.Context(), ruleID)
	if err != nil {
		c.JSON(404, gin.H{"code": 404, "message": "主机告警规则不存在", "error": err.Error()})
		return
	}
	if !service.HostAlertRuleWithinScope(data, ids) {
		denyHostMonitorScope(c)
		return
	}
	c.JSON(200, gin.H{"code": 0, "message": "success", "data": data})
}

func (h *HostHandler) GetHostAlertRuleHistory(c *gin.Context) {
	ruleID, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	ids, allowed := h.hostScope(c, rbacbiz.PermissionView)
	if !allowed {
		return
	}

	data, err := h.alertService.ListRuleHistory(c.Request.Context(), ruleID)
	if err != nil {
		c.JSON(500, gin.H{"code": 500, "message": "获取规则记录失败"})
		return
	}
	filtered := make([]inspection.RuleEvent, 0, len(data))
	for _, event := range data {
		if ruleEventVisible(event, ids) {
			filtered = append(filtered, event)
		}
	}
	c.JSON(200, gin.H{"code": 0, "message": "success", "data": filtered})
}

func (h *HostHandler) CreateHostAlertRule(c *gin.Context) {
	var input struct {
		model.HostAlertRule
		Enabled *bool `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(400, gin.H{"code": 400, "message": "请求参数错误", "error": err.Error()})
		return
	}
	req := input.HostAlertRule
	req.Enabled = true
	if input.Enabled != nil {
		req.Enabled = *input.Enabled
	}
	ids, allowed := h.hostScope(c, rbacbiz.PermissionEdit)
	if !allowed {
		return
	}

	if !service.HostAlertRuleWithinScope(&req, ids) {
		denyHostMonitorScope(c)
		return
	}
	if err := h.alertService.CreateRule(c.Request.Context(), &req); err != nil {
		c.JSON(500, gin.H{"code": 500, "message": "创建主机告警规则失败", "error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"code": 0, "message": "创建成功", "data": req})
}

func (h *HostHandler) UpdateHostAlertRule(c *gin.Context) {
	ruleID, ok := parseUintParam(c, "id")
	if !ok {
		return
	}

	var req model.HostAlertRule
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(400, gin.H{"code": 400, "message": "请求参数错误", "error": err.Error()})
		return
	}
	ids, allowed := h.hostScope(c, rbacbiz.PermissionEdit)
	if !allowed {
		return
	}

	data, err := h.alertService.UpdateRuleForScope(c.Request.Context(), ruleID, &req, ids)
	if err != nil {
		handleHostAlertWriteError(c, err, "更新主机告警规则失败")
		return
	}
	c.JSON(200, gin.H{"code": 0, "message": "更新成功", "data": data})
}

func (h *HostHandler) DeleteHostAlertRule(c *gin.Context) {
	ruleID, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	ids, allowed := h.hostScope(c, rbacbiz.PermissionEdit)
	if !allowed {
		return
	}

	if err := h.alertService.DeleteRuleForScope(c.Request.Context(), ruleID, ids); err != nil {
		handleHostAlertWriteError(c, err, "删除主机告警规则失败")
		return
	}
	c.JSON(200, gin.H{"code": 0, "message": "删除成功"})
}

func (h *HostHandler) GetHostAlertRuleStats(c *gin.Context) {
	ids, allowed := h.hostScope(c, rbacbiz.PermissionView)
	if !allowed {
		return
	}

	data, err := h.alertService.GetStatsForScope(c.Request.Context(), ids)
	if err != nil {
		c.JSON(500, gin.H{"code": 500, "message": "获取规则统计失败", "error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"code": 0, "message": "success", "data": data})
}

func (h *HostHandler) ListHostAlertRuleTemplates(c *gin.Context) {
	data, err := h.alertService.ListRuleTemplates(c.Request.Context())
	if err != nil {
		c.JSON(500, gin.H{"code": 500, "message": "获取规则模板失败", "error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"code": 0, "message": "success", "data": data})
}

func (h *HostHandler) PreviewHostAlertRule(c *gin.Context) {
	var req model.HostAlertRule
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(400, gin.H{"code": 400, "message": "请求参数错误", "error": err.Error()})
		return
	}
	permission := uint(rbacbiz.PermissionView)
	refresh := c.Query("refresh") == "true"
	if refresh {
		permission |= rbacbiz.PermissionCollect
	}
	ids, allowed := h.hostScope(c, permission)
	if !allowed {
		return
	}
	if !service.HostAlertRuleWithinScope(&req, ids) {
		denyHostMonitorScope(c)
		return
	}
	data, err := h.alertService.PreviewRuleWithRefresh(c.Request.Context(), &req, refresh)
	if err != nil {
		c.JSON(500, gin.H{"code": 500, "message": "预览主机告警规则失败", "error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"code": 0, "message": "success", "data": data})
}

func (h *HostHandler) ListHostAlertIncidents(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "20"))
	hostID := uint(0)
	if raw := c.Query("hostId"); raw != "" {
		parsed, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			c.JSON(400, gin.H{"code": 400, "message": "无效的主机ID"})
			return
		}
		hostID = uint(parsed)
	}

	ids, allowed := h.hostScope(c, rbacbiz.PermissionView)
	if !allowed {
		return
	}

	if hostID != 0 && !allowMonitorHost(c, ids, hostID) {
		return
	}
	data, err := h.alertService.ListIncidentsForScope(c.Request.Context(), c.Query("status"), hostID, page, pageSize, ids)
	if err != nil {
		c.JSON(500, gin.H{"code": 500, "message": "获取主机告警事件失败", "error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"code": 0, "message": "success", "data": data})
}

func (h *HostHandler) AcknowledgeHostAlertIncident(c *gin.Context) {
	incidentID, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	var req struct {
		Note string `json:"note"`
	}
	_ = c.ShouldBindJSON(&req)
	ids, allowed := h.hostScope(c, rbacbiz.PermissionEdit)
	if !allowed {
		return
	}

	data, err := h.alertService.AcknowledgeIncidentForScope(c.Request.Context(), incidentID, rbacservice.GetUsername(c), req.Note, ids)
	if err != nil {
		handleHostAlertWriteError(c, err, "确认告警事件失败")
		return
	}
	service.SharedMonitorOverviewService(h.db).InvalidateCache()
	c.JSON(200, gin.H{"code": 0, "message": "确认成功", "data": data})
}

func (h *HostHandler) UnacknowledgeHostAlertIncident(c *gin.Context) {
	incidentID, ok := parseUintParam(c, "id")
	if !ok {
		return
	}
	ids, allowed := h.hostScope(c, rbacbiz.PermissionEdit)
	if !allowed {
		return
	}

	data, err := h.alertService.UnacknowledgeIncidentForScope(c.Request.Context(), incidentID, ids)
	if err != nil {
		handleHostAlertWriteError(c, err, "取消确认告警事件失败")
		return
	}
	service.SharedMonitorOverviewService(h.db).InvalidateCache()
	c.JSON(200, gin.H{"code": 0, "message": "取消确认成功", "data": data})
}

func (h *HostHandler) ListAssignableHosts(c *gin.Context) {
	ids, allowed := h.hostScope(c, rbacbiz.PermissionView)
	if !allowed {
		return
	}

	data, err := h.alertService.ListAssignableHostsForScope(c.Request.Context(), ids)
	if err != nil {
		c.JSON(500, gin.H{"code": 500, "message": "获取主机列表失败", "error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"code": 0, "message": "success", "data": data})
}

func parseUintParam(c *gin.Context, key string) (uint, bool) {
	var id uint
	if _, err := fmt.Sscanf(c.Param(key), "%d", &id); err != nil {
		c.JSON(400, gin.H{"code": 400, "message": "无效的ID"})
		return 0, false
	}
	return id, true
}
