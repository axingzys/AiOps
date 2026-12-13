package server

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
)

type securityActionRuleRequest struct {
	SourceID  *uint  `json:"sourceId"`
	Action    string `json:"action"`
	Scope     string `json:"scope"`
	Value     string `json:"value"`
	Reason    string `json:"reason"`
	Enabled   bool   `json:"enabled"`
	ExpiresAt string `json:"expiresAt"`
}

type securityActionExecuteRequest struct {
	Provider    string         `json:"provider"`
	Mode        string         `json:"mode"`
	DryRun      bool           `json:"dryRun"`
	RequestBody map[string]any `json:"requestBody"`
}

func (h *Handler) ListSecurityActionRules(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "50"))
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 50
	}
	query := h.db.Model(&model.NginxSecurityActionRule{})
	if sourceID := c.Query("sourceId"); sourceID != "" {
		query = query.Where("source_id = ? OR source_id IS NULL", sourceID)
	}
	if action := strings.TrimSpace(c.Query("action")); action != "" {
		query = query.Where("action = ?", action)
	}
	if scope := strings.TrimSpace(c.Query("scope")); scope != "" {
		query = query.Where("scope = ?", scope)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取安全处置规则数量失败")
		return
	}
	var rules []model.NginxSecurityActionRule
	if err := query.Order("enabled DESC, id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&rules).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取安全处置规则失败")
		return
	}
	response.Success(c, gin.H{"list": rules, "total": total, "page": page, "pageSize": pageSize})
}

func (h *Handler) CreateSecurityActionRule(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermAlertManage) {
		return
	}
	var req securityActionRuleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	rule, err := buildSecurityActionRule(req, 0, rbac.GetUserID(c))
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	if err := h.db.Create(rule).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "创建安全处置规则失败")
		return
	}
	response.Success(c, rule)
}

func (h *Handler) UpdateSecurityActionRule(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermAlertManage) {
		return
	}
	id, ok := parseUintPath(c, "id")
	if !ok {
		return
	}
	var existing model.NginxSecurityActionRule
	if err := h.db.First(&existing, id).Error; err != nil {
		response.ErrorCode(c, http.StatusNotFound, "安全处置规则不存在")
		return
	}
	var req securityActionRuleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	rule, err := buildSecurityActionRule(req, id, existing.CreatedBy)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	rule.CreatedAt = existing.CreatedAt
	if err := h.db.Save(rule).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "更新安全处置规则失败")
		return
	}
	response.Success(c, rule)
}

func (h *Handler) DeleteSecurityActionRule(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermAlertManage) {
		return
	}
	id, ok := parseUintPath(c, "id")
	if !ok {
		return
	}
	if err := h.db.Delete(&model.NginxSecurityActionRule{}, id).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "删除安全处置规则失败")
		return
	}
	response.Success(c, gin.H{"id": id})
}

func (h *Handler) ListSecurityActionExecutions(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "50"))
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 50
	}
	query := h.db.Model(&model.NginxSecurityActionExecution{})
	if sourceID := strings.TrimSpace(c.Query("sourceId")); sourceID != "" {
		query = query.Where("source_id = ?", sourceID)
	}
	if ruleID := strings.TrimSpace(c.Query("ruleId")); ruleID != "" {
		query = query.Where("rule_id = ?", ruleID)
	}
	if status := strings.TrimSpace(c.Query("status")); status != "" {
		query = query.Where("status = ?", status)
	}
	if provider := strings.TrimSpace(c.Query("provider")); provider != "" {
		query = query.Where("provider = ?", provider)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取安全处置执行数量失败")
		return
	}
	var executions []model.NginxSecurityActionExecution
	if err := query.Order("started_at DESC, id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&executions).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取安全处置执行记录失败")
		return
	}
	response.Success(c, gin.H{"list": executions, "total": total, "page": page, "pageSize": pageSize})
}

func (h *Handler) ExecuteSecurityActionRule(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermAlertManage) {
		return
	}
	id, ok := parseUintPath(c, "id")
	if !ok {
		return
	}
	var rule model.NginxSecurityActionRule
	if err := h.db.First(&rule, id).Error; err != nil {
		response.ErrorCode(c, http.StatusNotFound, "安全处置规则不存在")
		return
	}
	var req securityActionExecuteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	provider := strings.ToLower(strings.TrimSpace(req.Provider))
	if provider == "" {
		provider = "manual"
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		mode = "manual"
	}
	status := "pending"
	responseBody := "external action recorded; awaiting external system execution"
	if req.DryRun || provider == "manual" || provider == "opshub" {
		status = collectBatchStatusSuccess
		responseBody = "security action execution recorded"
	}
	if !rule.Enabled {
		status = collectBatchStatusWarning
		responseBody = "rule is disabled; execution recorded for audit only"
	}
	requestBody := ""
	if req.RequestBody != nil {
		if data, err := json.Marshal(req.RequestBody); err == nil {
			requestBody = string(data)
		}
	}
	now := time.Now()
	execution := &model.NginxSecurityActionExecution{
		RuleID:       rule.ID,
		SourceID:     rule.SourceID,
		Action:       rule.Action,
		Scope:        rule.Scope,
		Value:        rule.Value,
		Provider:     truncateString(provider, 80),
		Mode:         truncateString(mode, 30),
		DryRun:       req.DryRun,
		Status:       status,
		RequestBody:  truncateString(requestBody, 4000),
		ResponseBody: truncateString(responseBody, 4000),
		ExecutedBy:   rbac.GetUserID(c),
		StartedAt:    now,
		FinishedAt:   &now,
	}
	if err := h.db.Create(execution).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "记录安全处置执行失败")
		return
	}
	response.Success(c, execution)
}

func buildSecurityActionRule(req securityActionRuleRequest, id uint64, userID uint) (*model.NginxSecurityActionRule, error) {
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action != "ignore" && action != "blacklist" {
		return nil, errBadSecurityRule("action 仅支持 ignore / blacklist")
	}
	scope := strings.ToLower(strings.TrimSpace(req.Scope))
	if scope != "ip" && scope != "uri" && scope != "feature" {
		return nil, errBadSecurityRule("scope 仅支持 ip / uri / feature")
	}
	value := strings.TrimSpace(req.Value)
	if value == "" {
		return nil, errBadSecurityRule("请填写处置规则值")
	}
	var expiresAt *time.Time
	if raw := strings.TrimSpace(req.ExpiresAt); raw != "" {
		if parsed, err := time.Parse(time.RFC3339, raw); err == nil {
			expiresAt = &parsed
		} else if parsed, err := time.ParseInLocation("2006-01-02 15:04:05", raw, time.Local); err == nil {
			expiresAt = &parsed
		}
	}
	return &model.NginxSecurityActionRule{
		ID:        id,
		SourceID:  req.SourceID,
		Action:    action,
		Scope:     scope,
		Value:     truncateString(value, 500),
		Reason:    truncateString(req.Reason, 500),
		Enabled:   req.Enabled,
		ExpiresAt: expiresAt,
		CreatedBy: userID,
	}, nil
}

type securityRuleError struct {
	message string
}

func (e securityRuleError) Error() string {
	return e.message
}

func errBadSecurityRule(message string) error {
	return securityRuleError{message: message}
}
