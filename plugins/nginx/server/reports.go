package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/xuri/excelize/v2"
	"github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/response"
	monitormodel "github.com/ydcloud-dy/opshub/plugins/monitor/model"
	monitorservice "github.com/ydcloud-dy/opshub/plugins/monitor/service"
	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
)

type reportSubscriptionRequest struct {
	Name                string `json:"name"`
	SourceID            uint   `json:"sourceId"`
	Period              string `json:"period"`
	SendTime            string `json:"sendTime"`
	ChannelIDs          string `json:"channelIds"`
	AttachmentFormats   string `json:"attachmentFormats"`
	RetryEnabled        bool   `json:"retryEnabled"`
	MaxRetryCount       int    `json:"maxRetryCount"`
	RetryBackoffMinutes int    `json:"retryBackoffMinutes"`
	Enabled             bool   `json:"enabled"`
}

func (h *Handler) ListReportSubscriptions(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "20"))
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 20
	}

	query := h.db.Model(&model.NginxReportSubscription{})
	if sourceID := c.Query("sourceId"); sourceID != "" {
		query = query.Where("source_id = ?", sourceID)
	}
	if enabled := c.Query("enabled"); enabled != "" {
		query = query.Where("enabled = ?", enabled == "true" || enabled == "1")
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取报表订阅数量失败")
		return
	}

	var subscriptions []model.NginxReportSubscription
	if err := query.Order("enabled DESC, id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&subscriptions).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取报表订阅失败")
		return
	}
	response.Success(c, gin.H{"list": subscriptions, "total": total, "page": page, "pageSize": pageSize})
}

func (h *Handler) CreateReportSubscription(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermReportManage) {
		return
	}
	var req reportSubscriptionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	subscription, err := h.buildReportSubscription(req, nil, rbac.GetUserID(c))
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	if err := h.db.Create(subscription).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "创建报表订阅失败")
		return
	}
	h.recordReportSubscriptionAudit(subscription.ID, subscription.SourceID, "create", rbac.GetUserID(c), nil, subscription)
	response.Success(c, subscription)
}

func (h *Handler) UpdateReportSubscription(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermReportManage) {
		return
	}
	id, ok := parseUintPath(c, "id")
	if !ok {
		return
	}
	var existing model.NginxReportSubscription
	if err := h.db.First(&existing, id).Error; err != nil {
		response.ErrorCode(c, http.StatusNotFound, "报表订阅不存在")
		return
	}
	var req reportSubscriptionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	subscription, err := h.buildReportSubscription(req, &existing, existing.CreatedBy)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	if err := h.db.Save(subscription).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "更新报表订阅失败")
		return
	}
	h.recordReportSubscriptionAudit(subscription.ID, subscription.SourceID, "update", rbac.GetUserID(c), &existing, subscription)
	response.Success(c, subscription)
}

func (h *Handler) DeleteReportSubscription(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermReportManage) {
		return
	}
	id, ok := parseUintPath(c, "id")
	if !ok {
		return
	}
	var existing model.NginxReportSubscription
	_ = h.db.First(&existing, id).Error
	if err := h.db.Delete(&model.NginxReportSubscription{}, id).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "删除报表订阅失败")
		return
	}
	if existing.ID > 0 {
		h.recordReportSubscriptionAudit(existing.ID, existing.SourceID, "delete", rbac.GetUserID(c), &existing, nil)
	}
	response.Success(c, gin.H{"id": id})
}

func (h *Handler) RunReportSubscriptionNow(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermReportManage) {
		return
	}
	id, ok := parseUintPath(c, "id")
	if !ok {
		return
	}
	var subscription model.NginxReportSubscription
	if err := h.db.First(&subscription, id).Error; err != nil {
		response.ErrorCode(c, http.StatusNotFound, "报表订阅不存在")
		return
	}
	task, err := h.runReportSubscription(c.Request.Context(), &subscription, true)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "发送报表失败: "+err.Error())
		return
	}
	response.Success(c, task)
}

func (h *Handler) ListReportTasks(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "20"))
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 20
	}

	query := h.db.Model(&model.NginxReportTask{})
	if sourceID := c.Query("sourceId"); sourceID != "" {
		query = query.Where("source_id = ?", sourceID)
	}
	if subscriptionID := c.Query("subscriptionId"); subscriptionID != "" {
		query = query.Where("subscription_id = ?", subscriptionID)
	}
	if status := c.Query("status"); status != "" {
		query = query.Where("status = ?", status)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取报表任务数量失败")
		return
	}
	var tasks []model.NginxReportTask
	if err := query.Order("started_at DESC, id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&tasks).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取报表任务失败")
		return
	}
	response.Success(c, gin.H{"list": tasks, "total": total, "page": page, "pageSize": pageSize})
}

func (h *Handler) RetryReportTask(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermReportManage) {
		return
	}
	id, ok := parseUintPath(c, "id")
	if !ok {
		return
	}
	var task model.NginxReportTask
	if err := h.db.First(&task, id).Error; err != nil {
		response.ErrorCode(c, http.StatusNotFound, "报表任务不存在")
		return
	}
	var subscription model.NginxReportSubscription
	if err := h.db.First(&subscription, task.SubscriptionID).Error; err != nil {
		response.ErrorCode(c, http.StatusNotFound, "报表订阅不存在")
		return
	}
	newTask, err := h.runReportSubscription(c.Request.Context(), &subscription, true)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "重试报表任务失败: "+err.Error())
		return
	}
	response.Success(c, newTask)
}

func (h *Handler) ExportReportTask(c *gin.Context) {
	id, ok := parseUintPath(c, "id")
	if !ok {
		return
	}
	var task model.NginxReportTask
	if err := h.db.First(&task, id).Error; err != nil {
		response.ErrorCode(c, http.StatusNotFound, "报表任务不存在")
		return
	}
	format := strings.ToLower(strings.TrimSpace(c.DefaultQuery("format", "txt")))
	filename := fmt.Sprintf("nginx-report-%d.%s", task.ID, format)
	content := task.Summary
	contentType := "text/plain; charset=utf-8"
	if format == "csv" {
		contentType = "text/csv; charset=utf-8"
		content = reportSummaryToCSV(task)
		filename = fmt.Sprintf("nginx-report-%d.csv", task.ID)
	}
	if format == "xlsx" || format == "excel" {
		data, err := reportSummaryToXLSX(task)
		if err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "生成 Excel 报表失败: "+err.Error())
			return
		}
		c.Header("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
		c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", fmt.Sprintf("nginx-report-%d.xlsx", task.ID)))
		c.Data(http.StatusOK, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", data)
		return
	}
	if format == "pdf" {
		data := reportSummaryToPDF(task)
		c.Header("Content-Type", "application/pdf")
		c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", fmt.Sprintf("nginx-report-%d.pdf", task.ID)))
		c.Data(http.StatusOK, "application/pdf", data)
		return
	}
	if format != "txt" && format != "csv" {
		response.ErrorCode(c, http.StatusBadRequest, "当前支持 txt/csv/xlsx/pdf 报表附件导出")
		return
	}
	if content == "" {
		content = task.ErrorMessage
	}
	c.Header("Content-Type", contentType)
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	c.String(http.StatusOK, content)
}

func (h *Handler) RunDueReportSubscriptions(ctx context.Context) error {
	now := time.Now()
	var subscriptions []model.NginxReportSubscription
	if err := h.db.WithContext(ctx).
		Where("enabled = ? AND (next_run_at IS NULL OR next_run_at <= ?)", true, now).
		Order("next_run_at ASC, id ASC").
		Limit(20).
		Find(&subscriptions).Error; err != nil {
		return err
	}
	for i := range subscriptions {
		if _, err := h.runReportSubscription(ctx, &subscriptions[i], false); err != nil {
			_ = h.db.WithContext(ctx).Model(&model.NginxReportSubscription{}).Where("id = ?", subscriptions[i].ID).Updates(map[string]interface{}{
				"last_status": collectBatchStatusFailed,
				"last_error":  truncateString(err.Error(), 1000),
				"last_run_at": now,
				"next_run_at": computeNextReportRun(subscriptions[i].Period, subscriptions[i].SendTime, now),
			}).Error
		}
	}
	return h.runDueReportRetries(ctx, now)
}

func (h *Handler) ListReportSubscriptionAudits(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "20"))
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 20
	}
	query := h.db.Model(&model.NginxReportSubscriptionAudit{})
	if sourceID := c.Query("sourceId"); sourceID != "" {
		query = query.Where("source_id = ?", sourceID)
	}
	if subscriptionID := c.Query("subscriptionId"); subscriptionID != "" {
		query = query.Where("subscription_id = ?", subscriptionID)
	}
	if action := strings.TrimSpace(c.Query("action")); action != "" {
		query = query.Where("action = ?", action)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取报表订阅审计数量失败")
		return
	}
	var audits []model.NginxReportSubscriptionAudit
	if err := query.Order("created_at DESC, id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&audits).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取报表订阅审计失败")
		return
	}
	response.Success(c, gin.H{"list": audits, "total": total, "page": page, "pageSize": pageSize})
}

func (h *Handler) buildReportSubscription(req reportSubscriptionRequest, existing *model.NginxReportSubscription, createdBy uint) (*model.NginxReportSubscription, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, fmt.Errorf("请填写订阅名称")
	}
	if req.SourceID == 0 {
		return nil, fmt.Errorf("请选择数据源")
	}
	if _, err := h.repo.GetSourceByID(req.SourceID); err != nil {
		return nil, fmt.Errorf("数据源不存在")
	}
	period := strings.TrimSpace(req.Period)
	if period == "" {
		period = "daily"
	}
	if period != "daily" && period != "weekly" && period != "monthly" {
		return nil, fmt.Errorf("不支持的报表周期: %s", period)
	}
	sendTime := normalizeReportSendTime(req.SendTime)
	nextRunAt := computeNextReportRun(period, sendTime, time.Now())

	subscription := &model.NginxReportSubscription{
		Name:                truncateString(name, 120),
		SourceID:            req.SourceID,
		Period:              period,
		SendTime:            sendTime,
		ChannelIDs:          strings.TrimSpace(req.ChannelIDs),
		AttachmentFormats:   normalizeReportAttachmentFormats(req.AttachmentFormats),
		RetryEnabled:        req.RetryEnabled,
		MaxRetryCount:       normalizeReportMaxRetryCount(req.MaxRetryCount),
		RetryBackoffMinutes: normalizeReportBackoffMinutes(req.RetryBackoffMinutes),
		Enabled:             req.Enabled,
		NextRunAt:           nextRunAt,
		CreatedBy:           createdBy,
	}
	if existing != nil {
		subscription.ID = existing.ID
		subscription.LastRunAt = existing.LastRunAt
		subscription.LastStatus = existing.LastStatus
		subscription.LastError = existing.LastError
		subscription.CreatedAt = existing.CreatedAt
	}
	return subscription, nil
}

func (h *Handler) runReportSubscription(ctx context.Context, subscription *model.NginxReportSubscription, manual bool) (*model.NginxReportTask, error) {
	return h.runReportSubscriptionAttempt(ctx, subscription, manual, 0, 0)
}

func (h *Handler) runReportSubscriptionAttempt(ctx context.Context, subscription *model.NginxReportSubscription, manual bool, retryOfTaskID uint64, retryCount int) (*model.NginxReportTask, error) {
	startedAt := time.Now()
	rangeStart, rangeEnd, reportDate := reportDateRange(subscription.Period, startedAt)
	task := &model.NginxReportTask{
		SubscriptionID:    subscription.ID,
		SourceID:          subscription.SourceID,
		Period:            subscription.Period,
		ReportDate:        reportDate,
		Status:            collectBatchStatusRunning,
		AttachmentFormats: normalizeReportAttachmentFormats(subscription.AttachmentFormats),
		RetryOfTaskID:     retryOfTaskID,
		RetryCount:        retryCount,
		StartedAt:         startedAt,
	}
	if err := h.db.WithContext(ctx).Create(task).Error; err != nil {
		return nil, err
	}

	summary, err := h.buildReportSummary(ctx, subscription, rangeStart, rangeEnd)
	if err != nil {
		if subscription.RetryEnabled && retryCount < subscription.MaxRetryCount {
			nextRetryAt := startedAt.Add(time.Duration(subscription.RetryBackoffMinutes*(1<<retryCount)) * time.Minute)
			task.NextRetryAt = &nextRetryAt
		}
		h.finishReportTask(ctx, task, collectBatchStatusFailed, "", err.Error(), "")
		return task, err
	}

	channelIDs := parseUintList(subscription.ChannelIDs)
	channelSummary, err := monitorservice.NewAlertDispatcher(h.db).Dispatch(summary.message, channelIDs...)
	status := collectBatchStatusSuccess
	errorMsg := ""
	if err != nil {
		status = collectBatchStatusFailed
		errorMsg = err.Error()
	}
	h.recordReportAlertLog(ctx, summary.message, channelSummary, status, errorMsg, startedAt)
	if status == collectBatchStatusFailed && subscription.RetryEnabled && retryCount < subscription.MaxRetryCount {
		nextRetryAt := startedAt.Add(time.Duration(subscription.RetryBackoffMinutes*(1<<retryCount)) * time.Minute)
		task.NextRetryAt = &nextRetryAt
	}
	h.finishReportTask(ctx, task, status, channelSummary, errorMsg, summary.text)

	nextRunAt := computeNextReportRun(subscription.Period, subscription.SendTime, startedAt)
	updates := map[string]interface{}{
		"last_status": status,
		"last_error":  truncateString(errorMsg, 1000),
		"last_run_at": startedAt,
	}
	if !manual || subscription.NextRunAt == nil || !subscription.NextRunAt.After(startedAt) {
		updates["next_run_at"] = nextRunAt
	}
	_ = h.db.WithContext(ctx).Model(&model.NginxReportSubscription{}).Where("id = ?", subscription.ID).Updates(updates).Error
	return task, err
}

type nginxReportSummary struct {
	text    string
	message monitorservice.AlertMessage
}

func (h *Handler) buildReportSummary(ctx context.Context, subscription *model.NginxReportSubscription, startDate, endDate time.Time) (*nginxReportSummary, error) {
	source, err := h.repo.GetSourceByID(subscription.SourceID)
	if err != nil {
		return nil, fmt.Errorf("数据源不存在")
	}
	var stats []model.NginxDailyStats
	if err := h.db.WithContext(ctx).
		Where("source_id = ? AND date >= ? AND date <= ?", subscription.SourceID, startDate, endDate).
		Order("date ASC").
		Find(&stats).Error; err != nil {
		return nil, err
	}

	var totalRequests, uniqueVisitors, totalBandwidth, status4xx, status5xx int64
	var weightedResponseTime float64
	for _, item := range stats {
		totalRequests += item.TotalRequests
		uniqueVisitors += item.UniqueVisitors
		totalBandwidth += item.TotalBandwidth
		status4xx += item.Status4xx
		status5xx += item.Status5xx
		weightedResponseTime += item.AvgResponseTime * float64(item.TotalRequests)
	}
	avgResponseTime := 0.0
	if totalRequests > 0 {
		avgResponseTime = weightedResponseTime / float64(totalRequests)
	}
	errorRate := 0.0
	if totalRequests > 0 {
		errorRate = float64(status4xx+status5xx) / float64(totalRequests) * 100
	}

	periodText := reportPeriodText(subscription.Period)
	dateText := formatReportDateRange(startDate, endDate)
	text := fmt.Sprintf(
		"Nginx %s报表：%s\n数据源：%s\n周期：%s\n请求数：%d\n独立访客：%d\n流量：%s\n4xx：%d\n5xx：%d\n错误率：%.2f%%\n平均响应时间：%.3fs\n数据天数：%d",
		periodText,
		subscription.Name,
		source.Name,
		dateText,
		totalRequests,
		uniqueVisitors,
		formatBytesText(totalBandwidth),
		status4xx,
		status5xx,
		errorRate,
		avgResponseTime,
		len(stats),
	)
	currentValue := float64(totalRequests)
	message := monitorservice.AlertMessage{
		AlertType:      "nginx_report_" + subscription.Period,
		ResourceType:   "nginx_report",
		ResourceID:     source.ID,
		ResourceName:   source.Name,
		ResourceTarget: source.Name,
		Metric:         "report_" + subscription.Period,
		Severity:       "info",
		CurrentValue:   &currentValue,
		Domain:         "nginx",
		Status:         "report",
		Message:        text,
		Timestamp:      time.Now().Format(time.RFC3339),
	}
	return &nginxReportSummary{text: text, message: message}, nil
}

func (h *Handler) finishReportTask(ctx context.Context, task *model.NginxReportTask, status, channelSummary, errorMsg, summary string) {
	if task == nil || task.ID == 0 {
		return
	}
	now := time.Now()
	task.Status = status
	task.ChannelSummary = truncateString(channelSummary, 500)
	task.ErrorMessage = truncateString(errorMsg, 1000)
	task.Summary = summary
	task.FinishedAt = &now
	_ = h.db.WithContext(ctx).Save(task).Error
}

func (h *Handler) recordReportAlertLog(ctx context.Context, message monitorservice.AlertMessage, channelSummary, status, errorMsg string, at time.Time) {
	alertLog := &monitormodel.AlertLog{
		AlertType:       message.AlertType,
		ResourceType:    message.ResourceType,
		ResourceID:      message.ResourceID,
		ResourceName:    message.ResourceName,
		ResourceTarget:  message.ResourceTarget,
		Metric:          message.Metric,
		Severity:        message.Severity,
		CurrentValue:    message.CurrentValue,
		DomainMonitorID: 0,
		Domain:          "nginx",
		Status:          status,
		Message:         message.Message,
		ChannelType:     channelSummary,
		ErrorMsg:        errorMsg,
		SentAt:          at,
		CreatedAt:       at,
	}
	_ = h.db.WithContext(ctx).Create(alertLog).Error
}

func normalizeReportSendTime(raw string) string {
	raw = strings.TrimSpace(raw)
	parts := strings.Split(raw, ":")
	if len(parts) < 2 {
		return "09:00"
	}
	hour, errH := strconv.Atoi(parts[0])
	minute, errM := strconv.Atoi(parts[1])
	if errH != nil || errM != nil || hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return "09:00"
	}
	return fmt.Sprintf("%02d:%02d", hour, minute)
}

func normalizeReportAttachmentFormats(raw string) string {
	parts := strings.FieldsFunc(strings.ToLower(strings.TrimSpace(raw)), func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\n' || r == '\r'
	})
	if len(parts) == 0 {
		parts = []string{"txt", "csv"}
	}
	allowed := map[string]string{"txt": "txt", "csv": "csv", "xlsx": "xlsx", "excel": "xlsx", "pdf": "pdf"}
	seen := map[string]struct{}{}
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		normalized, ok := allowed[strings.TrimSpace(part)]
		if !ok {
			continue
		}
		if _, exists := seen[normalized]; exists {
			continue
		}
		seen[normalized] = struct{}{}
		result = append(result, normalized)
	}
	if len(result) == 0 {
		result = []string{"txt", "csv"}
	}
	return strings.Join(result, ",")
}

func normalizeReportMaxRetryCount(value int) int {
	if value <= 0 {
		return 3
	}
	if value > 10 {
		return 10
	}
	return value
}

func normalizeReportBackoffMinutes(value int) int {
	if value <= 0 {
		return 5
	}
	if value > 1440 {
		return 1440
	}
	return value
}

func (h *Handler) runDueReportRetries(ctx context.Context, now time.Time) error {
	var tasks []model.NginxReportTask
	if err := h.db.WithContext(ctx).
		Where("status = ? AND next_retry_at IS NOT NULL AND next_retry_at <= ?", collectBatchStatusFailed, now).
		Order("next_retry_at ASC, id ASC").
		Limit(20).
		Find(&tasks).Error; err != nil {
		return err
	}
	for i := range tasks {
		var subscription model.NginxReportSubscription
		if err := h.db.WithContext(ctx).First(&subscription, tasks[i].SubscriptionID).Error; err != nil {
			continue
		}
		if !subscription.RetryEnabled || tasks[i].RetryCount >= subscription.MaxRetryCount {
			_ = h.db.WithContext(ctx).Model(&model.NginxReportTask{}).Where("id = ?", tasks[i].ID).Update("next_retry_at", nil).Error
			continue
		}
		_, _ = h.runReportSubscriptionAttempt(ctx, &subscription, false, tasks[i].ID, tasks[i].RetryCount+1)
		_ = h.db.WithContext(ctx).Model(&model.NginxReportTask{}).Where("id = ?", tasks[i].ID).Update("next_retry_at", nil).Error
	}
	return nil
}

func computeNextReportRun(period, sendTime string, now time.Time) *time.Time {
	sendTime = normalizeReportSendTime(sendTime)
	parts := strings.Split(sendTime, ":")
	hour, _ := strconv.Atoi(parts[0])
	minute, _ := strconv.Atoi(parts[1])

	loc := now.Location()
	today := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, loc)
	var next time.Time
	switch period {
	case "weekly":
		daysSinceMonday := (int(now.Weekday()) + 6) % 7
		next = today.AddDate(0, 0, -daysSinceMonday)
		if !next.After(now) {
			next = next.AddDate(0, 0, 7)
		}
	case "monthly":
		next = time.Date(now.Year(), now.Month(), 1, hour, minute, 0, 0, loc)
		if !next.After(now) {
			next = next.AddDate(0, 1, 0)
		}
	default:
		next = today
		if !next.After(now) {
			next = next.Add(24 * time.Hour)
		}
	}
	return &next
}

func reportDateRange(period string, now time.Time) (time.Time, time.Time, time.Time) {
	loc := now.Location()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	end := today.AddDate(0, 0, -1)
	switch period {
	case "weekly":
		return end.AddDate(0, 0, -6), end, end
	case "monthly":
		firstOfThisMonth := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc)
		lastOfPreviousMonth := firstOfThisMonth.AddDate(0, 0, -1)
		firstOfPreviousMonth := time.Date(lastOfPreviousMonth.Year(), lastOfPreviousMonth.Month(), 1, 0, 0, 0, 0, loc)
		return firstOfPreviousMonth, lastOfPreviousMonth, lastOfPreviousMonth
	default:
		return end, end, end
	}
}

func reportPeriodText(period string) string {
	switch period {
	case "weekly":
		return "周"
	case "monthly":
		return "月"
	default:
		return "日"
	}
}

func formatReportDateRange(startDate, endDate time.Time) string {
	if startDate.Format("2006-01-02") == endDate.Format("2006-01-02") {
		return startDate.Format("2006-01-02")
	}
	return fmt.Sprintf("%s ~ %s", startDate.Format("2006-01-02"), endDate.Format("2006-01-02"))
}

func formatBytesText(bytes int64) string {
	if bytes >= 1024*1024*1024 {
		return fmt.Sprintf("%.2f GB", float64(bytes)/1024/1024/1024)
	}
	if bytes >= 1024*1024 {
		return fmt.Sprintf("%.2f MB", float64(bytes)/1024/1024)
	}
	if bytes >= 1024 {
		return fmt.Sprintf("%.2f KB", float64(bytes)/1024)
	}
	return fmt.Sprintf("%d B", bytes)
}

func reportSummaryToCSV(task model.NginxReportTask) string {
	lines := []string{
		"field,value",
		fmt.Sprintf("task_id,%d", task.ID),
		fmt.Sprintf("subscription_id,%d", task.SubscriptionID),
		fmt.Sprintf("source_id,%d", task.SourceID),
		fmt.Sprintf("period,%s", task.Period),
		fmt.Sprintf("report_date,%s", task.ReportDate.Format("2006-01-02")),
		fmt.Sprintf("status,%s", task.Status),
		fmt.Sprintf("channel_summary,%s", csvEscape(task.ChannelSummary)),
		fmt.Sprintf("error_message,%s", csvEscape(task.ErrorMessage)),
	}
	for _, line := range strings.Split(task.Summary, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "：", 2)
		if len(parts) == 2 {
			lines = append(lines, fmt.Sprintf("%s,%s", csvEscape(parts[0]), csvEscape(parts[1])))
			continue
		}
		lines = append(lines, fmt.Sprintf("summary,%s", csvEscape(line)))
	}
	return strings.Join(lines, "\n") + "\n"
}

func reportSummaryToXLSX(task model.NginxReportTask) ([]byte, error) {
	f := excelize.NewFile()
	defer f.Close()
	sheet := "Report"
	f.SetSheetName("Sheet1", sheet)
	rows := [][]string{
		{"Field", "Value"},
		{"Task ID", strconv.FormatUint(task.ID, 10)},
		{"Subscription ID", strconv.FormatUint(uint64(task.SubscriptionID), 10)},
		{"Source ID", strconv.FormatUint(uint64(task.SourceID), 10)},
		{"Period", task.Period},
		{"Report Date", task.ReportDate.Format("2006-01-02")},
		{"Status", task.Status},
		{"Channel Summary", task.ChannelSummary},
		{"Error Message", task.ErrorMessage},
	}
	for _, line := range strings.Split(task.Summary, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "：", 2)
		if len(parts) == 2 {
			rows = append(rows, []string{parts[0], parts[1]})
		} else {
			rows = append(rows, []string{"Summary", line})
		}
	}
	for idx, row := range rows {
		cell, _ := excelize.CoordinatesToCellName(1, idx+1)
		if err := f.SetSheetRow(sheet, cell, &row); err != nil {
			return nil, err
		}
	}
	_ = f.SetColWidth(sheet, "A", "A", 24)
	_ = f.SetColWidth(sheet, "B", "B", 72)
	buf, err := f.WriteToBuffer()
	if err != nil {
		return nil, err
	}
	return bytes.Clone(buf.Bytes()), nil
}

func reportSummaryToPDF(task model.NginxReportTask) []byte {
	lines := []string{
		fmt.Sprintf("Nginx Report Task #%d", task.ID),
		fmt.Sprintf("Subscription ID: %d", task.SubscriptionID),
		fmt.Sprintf("Source ID: %d", task.SourceID),
		fmt.Sprintf("Period: %s", task.Period),
		fmt.Sprintf("Report Date: %s", task.ReportDate.Format("2006-01-02")),
		fmt.Sprintf("Status: %s", task.Status),
	}
	if task.ChannelSummary != "" {
		lines = append(lines, "Channel: "+task.ChannelSummary)
	}
	if task.ErrorMessage != "" {
		lines = append(lines, "Error: "+task.ErrorMessage)
	}
	for _, line := range strings.Split(task.Summary, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			lines = append(lines, line)
		}
	}
	stream := "BT\n/F1 10 Tf\n50 800 Td\n14 TL\n"
	for _, line := range lines {
		stream += "(" + pdfTextEscape(line) + ") Tj\nT*\n"
	}
	stream += "ET\n"
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(stream), stream),
	}
	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n")
	offsets := make([]int, 0, len(objects)+1)
	offsets = append(offsets, 0)
	for idx, obj := range objects {
		offsets = append(offsets, out.Len())
		out.WriteString(fmt.Sprintf("%d 0 obj\n%s\nendobj\n", idx+1, obj))
	}
	xref := out.Len()
	out.WriteString(fmt.Sprintf("xref\n0 %d\n0000000000 65535 f \n", len(objects)+1))
	for i := 1; i < len(offsets); i++ {
		out.WriteString(fmt.Sprintf("%010d 00000 n \n", offsets[i]))
	}
	out.WriteString(fmt.Sprintf("trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref))
	return out.Bytes()
}

func pdfTextEscape(value string) string {
	var b strings.Builder
	for _, r := range value {
		if r < 32 || r > 126 {
			b.WriteByte('?')
			continue
		}
		switch r {
		case '\\', '(', ')':
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func (h *Handler) recordReportSubscriptionAudit(subscriptionID uint, sourceID uint, action string, userID uint, before any, after any) {
	beforeJSON, _ := json.Marshal(before)
	afterJSON, _ := json.Marshal(after)
	audit := model.NginxReportSubscriptionAudit{
		SubscriptionID: subscriptionID,
		SourceID:       sourceID,
		Action:         action,
		UserID:         userID,
		Before:         string(beforeJSON),
		After:          string(afterJSON),
		CreatedAt:      time.Now(),
	}
	_ = h.db.Create(&audit).Error
}

func csvEscape(value string) string {
	value = strings.ReplaceAll(value, `"`, `""`)
	if strings.ContainsAny(value, ",\"\n\r") {
		return `"` + value + `"`
	}
	return value
}
