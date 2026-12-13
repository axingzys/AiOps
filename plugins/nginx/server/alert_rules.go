package server

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/pkg/response"
	monitormodel "github.com/ydcloud-dy/opshub/plugins/monitor/model"
	monitorservice "github.com/ydcloud-dy/opshub/plugins/monitor/service"
	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
	"github.com/ydcloud-dy/opshub/plugins/nginx/repository"
)

type alertRuleRequest struct {
	Name            string  `json:"name"`
	SourceID        *uint   `json:"sourceId"`
	Metric          string  `json:"metric"`
	Operator        string  `json:"operator"`
	Threshold       float64 `json:"threshold"`
	WindowMinutes   int     `json:"windowMinutes"`
	CooldownMinutes int     `json:"cooldownMinutes"`
	Severity        string  `json:"severity"`
	Enabled         bool    `json:"enabled"`
	ChannelIDs      string  `json:"channelIds"`
	SilencedUntil   string  `json:"silencedUntil"`
}

func (h *Handler) ListAlertRules(c *gin.Context) {
	var rules []model.NginxAlertRule
	query := h.db.Model(&model.NginxAlertRule{})
	if sourceID := c.Query("sourceId"); sourceID != "" {
		query = query.Where("source_id = ? OR source_id IS NULL", sourceID)
	}
	if err := query.Order("enabled DESC, id DESC").Find(&rules).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取告警规则失败")
		return
	}
	response.Success(c, gin.H{"list": rules, "metrics": supportedNginxAlertMetrics()})
}

func (h *Handler) ListAlertHistory(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "20"))
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 20
	}
	query := h.db.Model(&monitormodel.AlertLog{}).Where("domain = ? AND resource_type = ?", "nginx", "nginx")
	if sourceID := c.Query("sourceId"); sourceID != "" {
		query = query.Where("resource_id = ?", sourceID)
	}
	if metric := c.Query("metric"); metric != "" {
		query = query.Where("metric = ?", metric)
	}
	if status := c.Query("status"); status != "" {
		query = query.Where("status = ?", status)
	}
	if severity := c.Query("severity"); severity != "" {
		query = query.Where("severity = ?", severity)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取告警触发历史数量失败")
		return
	}
	var logs []monitormodel.AlertLog
	if err := query.Order("sent_at DESC, id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&logs).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取告警触发历史失败")
		return
	}
	response.Success(c, gin.H{"list": logs, "total": total, "page": page, "pageSize": pageSize})
}

func (h *Handler) CreateAlertRule(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermAlertManage) {
		return
	}
	var req alertRuleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	rule, err := buildNginxAlertRule(req, 0)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	if err := h.db.Create(rule).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "创建告警规则失败")
		return
	}
	response.Success(c, rule)
}

func (h *Handler) UpdateAlertRule(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermAlertManage) {
		return
	}
	id, ok := parseUintPath(c, "id")
	if !ok {
		return
	}
	var req alertRuleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	rule, err := buildNginxAlertRule(req, uint(id))
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	if err := h.db.Save(rule).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "更新告警规则失败")
		return
	}
	response.Success(c, rule)
}

func (h *Handler) DeleteAlertRule(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermAlertManage) {
		return
	}
	id, ok := parseUintPath(c, "id")
	if !ok {
		return
	}
	if err := h.db.Delete(&model.NginxAlertRule{}, id).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "删除告警规则失败")
		return
	}
	response.Success(c, gin.H{"id": id})
}

func (h *Handler) EvaluateAlertRuleNow(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermAlertManage) {
		return
	}
	id, ok := parseUintPath(c, "id")
	if !ok {
		return
	}
	var rule model.NginxAlertRule
	if err := h.db.First(&rule, id).Error; err != nil {
		response.ErrorCode(c, http.StatusNotFound, "告警规则不存在")
		return
	}
	result, err := h.evaluateAlertRule(c.Request.Context(), &rule, true)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "执行告警规则失败: "+err.Error())
		return
	}
	response.Success(c, result)
}

func (h *Handler) EvaluateEnabledAlertRules(ctx context.Context) error {
	var rules []model.NginxAlertRule
	if err := h.db.WithContext(ctx).Where("enabled = ?", true).Find(&rules).Error; err != nil {
		return err
	}
	for i := range rules {
		if _, err := h.evaluateAlertRule(ctx, &rules[i], false); err != nil {
			_ = h.db.Model(&model.NginxAlertRule{}).Where("id = ?", rules[i].ID).Updates(map[string]interface{}{
				"last_error":        truncateString(err.Error(), 1000),
				"last_evaluated_at": time.Now(),
			}).Error
		}
	}
	return nil
}

func buildNginxAlertRule(req alertRuleRequest, id uint) (*model.NginxAlertRule, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, fmt.Errorf("请填写规则名称")
	}
	metric := strings.TrimSpace(req.Metric)
	if !isSupportedNginxAlertMetric(metric) {
		return nil, fmt.Errorf("不支持的告警指标: %s", metric)
	}
	operator := strings.TrimSpace(req.Operator)
	if operator == "" {
		operator = ">"
	}
	if operator != ">" && operator != ">=" && operator != "<" && operator != "<=" && operator != "==" {
		return nil, fmt.Errorf("不支持的比较符: %s", operator)
	}
	windowMinutes := req.WindowMinutes
	if windowMinutes <= 0 {
		windowMinutes = 5
	}
	if windowMinutes > 1440 {
		windowMinutes = 1440
	}
	cooldownMinutes := req.CooldownMinutes
	if cooldownMinutes < 0 {
		cooldownMinutes = 0
	}
	if cooldownMinutes > 1440 {
		cooldownMinutes = 1440
	}
	severity := strings.TrimSpace(req.Severity)
	if severity == "" {
		severity = "warning"
	}
	var silencedUntil *time.Time
	if strings.TrimSpace(req.SilencedUntil) != "" {
		if parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(req.SilencedUntil)); err == nil {
			silencedUntil = &parsed
		} else if parsed, err := time.ParseInLocation("2006-01-02 15:04:05", strings.TrimSpace(req.SilencedUntil), time.Local); err == nil {
			silencedUntil = &parsed
		}
	}
	return &model.NginxAlertRule{
		ID:              id,
		Name:            truncateString(name, 120),
		SourceID:        req.SourceID,
		Metric:          metric,
		Operator:        operator,
		Threshold:       req.Threshold,
		WindowMinutes:   windowMinutes,
		CooldownMinutes: cooldownMinutes,
		Severity:        severity,
		Enabled:         req.Enabled,
		ChannelIDs:      strings.TrimSpace(req.ChannelIDs),
		SilencedUntil:   silencedUntil,
	}, nil
}

func (h *Handler) evaluateAlertRule(ctx context.Context, rule *model.NginxAlertRule, force bool) (gin.H, error) {
	now := time.Now()
	value, total, err := h.queryAlertMetricValue(rule, now)
	if err != nil {
		return nil, err
	}
	triggered := compareAlertValue(value, rule.Operator, rule.Threshold)
	silenced := rule.SilencedUntil != nil && rule.SilencedUntil.After(now)
	updates := map[string]interface{}{
		"last_value":        value,
		"last_evaluated_at": now,
		"last_error":        "",
	}
	cooldownMinutes := rule.CooldownMinutes
	if cooldownMinutes <= 0 {
		cooldownMinutes = rule.WindowMinutes
	}
	if triggered && !silenced && (force || rule.LastTriggeredAt == nil || now.Sub(*rule.LastTriggeredAt) >= time.Duration(cooldownMinutes)*time.Minute) {
		updates["last_triggered_at"] = now
		if err := h.dispatchNginxAlert(ctx, rule, value, total, now); err != nil {
			updates["last_error"] = truncateString(err.Error(), 1000)
		}
	}
	if err := h.db.WithContext(ctx).Model(&model.NginxAlertRule{}).Where("id = ?", rule.ID).Updates(updates).Error; err != nil {
		return nil, err
	}
	return gin.H{
		"ruleId":     rule.ID,
		"metric":     rule.Metric,
		"value":      value,
		"threshold":  rule.Threshold,
		"operator":   rule.Operator,
		"triggered":  triggered,
		"silenced":   silenced,
		"sourceId":   rule.SourceID,
		"sampleSize": total,
	}, nil
}

func (h *Handler) queryAlertMetricValue(rule *model.NginxAlertRule, now time.Time) (float64, int64, error) {
	start := now.Add(-time.Duration(rule.WindowMinutes) * time.Minute)
	query := h.db.Table(repository.AccessHistoryTable).Where("timestamp >= ? AND timestamp < ?", start, now)
	if rule.SourceID != nil {
		query = query.Where("source_id = ?", *rule.SourceID)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return 0, 0, err
	}
	switch rule.Metric {
	case "security_event_count":
		count, err := h.countSecurityEvents(rule.SourceID, start, now, "")
		return float64(count), count, err
	case "bad_request_count":
		count, err := h.countSecurityEvents(rule.SourceID, start, now, "bad_request")
		return float64(count), count, err
	case "probe_count":
		count, err := h.countSecurityEvents(rule.SourceID, start, now, "probe")
		return float64(count), count, err
	case "5xx_count":
		var count int64
		err := query.Where("status >= ? AND status < ?", 500, 600).Count(&count).Error
		return float64(count), total, err
	case "5xx_rate":
		if total == 0 {
			return 0, total, nil
		}
		var count int64
		if err := query.Where("status >= ? AND status < ?", 500, 600).Count(&count).Error; err != nil {
			return 0, total, err
		}
		return float64(count) / float64(total) * 100, total, nil
	case "4xx_count":
		var count int64
		err := query.Where("status >= ? AND status < ?", 400, 500).Count(&count).Error
		return float64(count), total, err
	case "qps":
		if rule.WindowMinutes <= 0 {
			return 0, total, nil
		}
		return float64(total) / float64(rule.WindowMinutes*60), total, nil
	case "qps_spike_rate", "qps_drop_rate":
		currentQPS := 0.0
		if rule.WindowMinutes > 0 {
			currentQPS = float64(total) / float64(rule.WindowMinutes*60)
		}
		prevStart := start.Add(-time.Duration(rule.WindowMinutes) * time.Minute)
		prevQuery := h.db.Table(repository.AccessHistoryTable).Where("timestamp >= ? AND timestamp < ?", prevStart, start)
		if rule.SourceID != nil {
			prevQuery = prevQuery.Where("source_id = ?", *rule.SourceID)
		}
		var prevTotal int64
		if err := prevQuery.Count(&prevTotal).Error; err != nil {
			return 0, total, err
		}
		prevQPS := 0.0
		if rule.WindowMinutes > 0 {
			prevQPS = float64(prevTotal) / float64(rule.WindowMinutes*60)
		}
		if prevQPS <= 0 {
			if currentQPS > 0 && rule.Metric == "qps_spike_rate" {
				return 100, total, nil
			}
			return 0, total, nil
		}
		changeRate := (currentQPS - prevQPS) / prevQPS * 100
		if rule.Metric == "qps_drop_rate" {
			return -changeRate, total, nil
		}
		return changeRate, total, nil
	case "bot_rate":
		if total == 0 {
			return 0, total, nil
		}
		var count int64
		if err := query.Where("is_bot = ?", true).Count(&count).Error; err != nil {
			return 0, total, err
		}
		return float64(count) / float64(total) * 100, total, nil
	case "slow_request_count":
		var count int64
		err := query.Where("request_time >= ?", 1.0).Count(&count).Error
		return float64(count), total, err
	case "top_ip_request_count":
		type ipCount struct {
			Count int64
		}
		var row ipCount
		err := query.Select("COUNT(*) AS count").Group("remote_addr").Order("count DESC").Limit(1).Scan(&row).Error
		return float64(row.Count), total, err
	case "sensitive_path_count":
		var sourceID *uint
		if rule.SourceID != nil {
			value := *rule.SourceID
			sourceID = &value
		}
		rows, _, err := h.loadAnalysisRows(sourceID, start, now)
		if err != nil {
			return 0, total, err
		}
		var count int64
		for _, row := range rows {
			for _, feature := range detectSecurityFeatures(row) {
				if feature == "sensitive_path" {
					count++
					break
				}
			}
		}
		return float64(count), int64(len(rows)), nil
	case "avg_response_time":
		var avg float64
		err := query.Select("COALESCE(AVG(request_time), 0)").Scan(&avg).Error
		return avg, total, err
	case "p95_response_time":
		var values []float64
		if err := query.Where("request_time > 0").Order("request_time ASC").Pluck("request_time", &values).Error; err != nil {
			return 0, total, err
		}
		return percentile(values, 0.95), int64(len(values)), nil
	case "collect_delay_seconds":
		var health model.NginxSourceHealth
		healthQuery := h.db.Model(&model.NginxSourceHealth{})
		if rule.SourceID != nil {
			healthQuery = healthQuery.Where("source_id = ?", *rule.SourceID)
		}
		if err := healthQuery.Order("collect_delay_seconds DESC").First(&health).Error; err != nil {
			return 0, 0, nil
		}
		return float64(health.CollectDelaySeconds), 1, nil
	case "parse_failure_rate":
		var health model.NginxSourceHealth
		healthQuery := h.db.Model(&model.NginxSourceHealth{})
		if rule.SourceID != nil {
			healthQuery = healthQuery.Where("source_id = ?", *rule.SourceID)
		}
		if err := healthQuery.Order("parse_failure_rate DESC").First(&health).Error; err != nil {
			return 0, 0, nil
		}
		return health.ParseFailureRate * 100, 1, nil
	default:
		return 0, 0, fmt.Errorf("不支持的告警指标: %s", rule.Metric)
	}
}

func (h *Handler) countSecurityEvents(sourceID *uint, start, end time.Time, eventGroup string) (int64, error) {
	if h.repo.TableExists("nginx_security_events") {
		query := h.db.Model(&model.NginxSecurityEvent{}).Where("detected_at >= ? AND detected_at < ?", start, end)
		if sourceID != nil {
			query = query.Where("source_id = ?", *sourceID)
		}
		switch eventGroup {
		case "bad_request":
			query = query.Where("event_type IN ?", []string{"bad_request", "empty_request"})
		case "probe":
			query = query.Where("event_type LIKE ? OR event_type LIKE ?", "%probe%", "%scan%")
		}
		var count int64
		err := query.Count(&count).Error
		return count, err
	}
	query := h.db.Table(repository.FactHistoryTable).Where("timestamp >= ? AND timestamp < ? AND include_in_security_stats = ?", start, end, true)
	if sourceID != nil {
		query = query.Where("source_id = ?", *sourceID)
	}
	switch eventGroup {
	case "bad_request":
		query = query.Where("security_event_type IN ?", []string{"bad_request", "empty_request"})
	case "probe":
		query = query.Where("security_event_type LIKE ? OR security_event_type LIKE ?", "%probe%", "%scan%")
	}
	var count int64
	err := query.Count(&count).Error
	return count, err
}

func (h *Handler) dispatchNginxAlert(ctx context.Context, rule *model.NginxAlertRule, value float64, sampleSize int64, at time.Time) error {
	resourceName := "全部 Nginx 数据源"
	resourceID := uint(0)
	if rule.SourceID != nil {
		resourceID = *rule.SourceID
		if source, err := h.repo.GetSourceByID(*rule.SourceID); err == nil {
			resourceName = source.Name
		}
	}
	threshold := rule.Threshold
	message := monitorservice.AlertMessage{
		AlertType:      "nginx_" + rule.Metric,
		ResourceType:   "nginx",
		ResourceID:     resourceID,
		ResourceName:   resourceName,
		ResourceTarget: resourceName,
		Metric:         rule.Metric,
		Severity:       rule.Severity,
		CurrentValue:   &value,
		ThresholdValue: &threshold,
		AlertRuleID:    &rule.ID,
		Domain:         "nginx",
		Status:         "firing",
		Message:        fmt.Sprintf("Nginx 告警：%s，当前 %.3f %s %.3f，样本 %d，时间 %s%s", rule.Name, value, rule.Operator, rule.Threshold, sampleSize, at.Format("2006-01-02 15:04:05"), alertSuggestedAction(rule.Metric)),
		Timestamp:      at.Format(time.RFC3339),
	}
	channelIDs := parseUintList(rule.ChannelIDs)
	channelSummary, err := monitorservice.NewAlertDispatcher(h.db).Dispatch(message, channelIDs...)
	status := collectBatchStatusSuccess
	errorMsg := ""
	if err != nil {
		status = collectBatchStatusFailed
		errorMsg = err.Error()
	}
	alertLog := &monitormodel.AlertLog{
		AlertType:       message.AlertType,
		ResourceType:    message.ResourceType,
		ResourceID:      message.ResourceID,
		ResourceName:    message.ResourceName,
		ResourceTarget:  message.ResourceTarget,
		Metric:          message.Metric,
		Severity:        message.Severity,
		CurrentValue:    message.CurrentValue,
		ThresholdValue:  message.ThresholdValue,
		AlertRuleID:     message.AlertRuleID,
		DomainMonitorID: 0,
		Domain:          "nginx",
		Status:          status,
		Message:         message.Message,
		ChannelType:     channelSummary,
		ErrorMsg:        errorMsg,
		SentAt:          at,
		CreatedAt:       at,
	}
	if dbErr := h.db.WithContext(ctx).Create(alertLog).Error; dbErr != nil && err == nil {
		return dbErr
	}
	return err
}

func supportedNginxAlertMetrics() []string {
	return []string{
		"5xx_count",
		"5xx_rate",
		"4xx_count",
		"qps",
		"qps_spike_rate",
		"qps_drop_rate",
		"bot_rate",
		"slow_request_count",
		"top_ip_request_count",
		"sensitive_path_count",
		"security_event_count",
		"bad_request_count",
		"probe_count",
		"avg_response_time",
		"p95_response_time",
		"collect_delay_seconds",
		"parse_failure_rate",
	}
}

func alertSuggestedAction(metric string) string {
	switch metric {
	case "security_event_count", "bad_request_count", "probe_count", "sensitive_path_count", "top_ip_request_count":
		return "；建议在安全分析中查看攻击 IP，并按需加入黑名单或忽略规则"
	default:
		return ""
	}
}

func isSupportedNginxAlertMetric(metric string) bool {
	for _, item := range supportedNginxAlertMetrics() {
		if metric == item {
			return true
		}
	}
	return false
}

func compareAlertValue(value float64, operator string, threshold float64) bool {
	switch operator {
	case ">":
		return value > threshold
	case ">=":
		return value >= threshold
	case "<":
		return value < threshold
	case "<=":
		return value <= threshold
	case "==":
		return math.Abs(value-threshold) < 0.000001
	default:
		return false
	}
}

func parseUintList(raw string) []uint {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\n' || r == '\r'
	})
	result := make([]uint, 0, len(parts))
	for _, part := range parts {
		value, err := strconv.ParseUint(strings.TrimSpace(part), 10, 32)
		if err == nil && value > 0 {
			result = append(result, uint(value))
		}
	}
	return result
}
