package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/pkg/logpolicy"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
	"gorm.io/gorm"
)

const (
	collectTriggerRetentionCleanup = "cleanup_retention"

	defaultRetentionDays     = 30
	maxRetentionDays         = 3650
	minTaskRetentionDays     = 90
	retentionCleanupFileKey  = "retention-cleanup"
	retentionDeleteBatchSize = 1000
)

var errRetentionBudget = errors.New("本轮清理达到时间上限，将在下一轮继续")

type retentionCleanupRequest struct {
	SourceID      uint `json:"sourceId"`
	RetentionDays int  `json:"retentionDays"`
	DryRun        bool `json:"dryRun"`
}

type retentionCleanupPlan struct {
	sourceID           uint
	retentionDays      int
	detailCutoff       time.Time
	securityCutoff     time.Time
	securityHighCutoff time.Time
	sessionCutoff      time.Time
	dailyCutoff        time.Time
	hourlyCutoff       time.Time
	taskCutoff         time.Time
	parseFailureCutoff time.Time
}

type retentionCleanupResult struct {
	DeletionExecutionEnabled bool      `json:"deletionExecutionEnabled"`
	SecurityCutoff           time.Time `json:"securityCutoff"`
	SecurityHighCutoff       time.Time `json:"securityHighCutoff"`
	SessionCutoff            time.Time `json:"sessionCutoff"`
	DailyCutoff              time.Time `json:"dailyCutoff"`
	SecurityHighRows         int64     `json:"securityHighRows"`
	LegacyStoredRows         int64     `json:"legacyStoredRows"`
	DailyRows                int64     `json:"dailyRows"`
	SourceID                 uint      `json:"sourceId"`
	RetentionDays            int       `json:"retentionDays"`
	DetailCutoff             time.Time `json:"detailCutoff"`
	HourlyCutoff             time.Time `json:"hourlyCutoff"`
	TaskCutoff               time.Time `json:"taskCutoff"`
	ParseFailureCutoff       time.Time `json:"parseFailureCutoff"`
	LegacyAccessLogRows      int64     `json:"legacyAccessLogRows"`
	FactAccessLogRows        int64     `json:"factAccessLogRows"`
	LegacyHourlyRows         int64     `json:"legacyHourlyRows"`
	AggHourlyRows            int64     `json:"aggHourlyRows"`
	AggDomainDailyRows       int64     `json:"aggDomainDailyRows"`
	SessionRows              int64     `json:"sessionRows"`
	SessionRebuildJobRows    int64     `json:"sessionRebuildJobRows"`
	SecurityEventRows        int64     `json:"securityEventRows"`
	SecurityActionRows       int64     `json:"securityActionRows"`
	SecurityActionExecRows   int64     `json:"securityActionExecutionRows"`
	CollectBatchRows         int64     `json:"collectBatchRows"`
	ParseFailureRows         int64     `json:"parseFailureRows"`
	ImportAuditRows          int64     `json:"importAuditRows"`
	ExportAuditRows          int64     `json:"exportAuditRows"`
	ReportTaskRows           int64     `json:"reportTaskRows"`
	ReportSubAuditRows       int64     `json:"reportSubscriptionAuditRows"`
	RetentionAuditRows       int64     `json:"retentionAuditRows"`
	PolicyAuditRows          int64     `json:"policyAuditRows"`
	TotalRows                int64     `json:"totalRows"`
	DeletedRows              int64     `json:"deletedRows"`
}

// CleanupRetention dry-runs or executes retention cleanup for one source.
func (h *Handler) CleanupRetention(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermCleanupRun) {
		return
	}
	var req retentionCleanupRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	if req.SourceID == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "请指定数据源")
		return
	}

	source, err := h.repo.GetSourceByID(req.SourceID)
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "数据源不存在")
		return
	}
	if !h.requireSourceAccess(c, source) {
		return
	}

	plan := buildSourceRetentionPlan(source, req.RetentionDays, time.Now())
	if req.DryRun {
		result, err := h.inspectRetentionCleanup(plan)
		if err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "数据清理预检查失败: "+err.Error())
			return
		}
		response.Success(c, gin.H{"dryRun": true, "result": result})
		return
	}

	if !logpolicy.NginxDeletionEnabled(h.db) {
		response.ErrorCode(c, http.StatusConflict, "删除执行已暂停，请先查看清理预览")
		return
	}
	batch, result, err := h.executeRetentionCleanup(plan, "manual")
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "数据清理失败: "+err.Error())
		return
	}
	response.Success(c, gin.H{
		"dryRun": false,
		"task":   collectTaskPayload(*batch, source.Name),
		"result": result,
	})
}

// ListRetentionCleanupTasks lists retention cleanup task records.
func (h *Handler) ListRetentionCleanupTasks(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "20"))
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 20
	}

	query := h.db.Model(&model.NginxCollectBatch{}).Where("trigger_type = ?", collectTriggerRetentionCleanup)
	if sourceID := c.Query("sourceId"); sourceID != "" {
		query = query.Where("source_id = ?", sourceID)
	}
	if status := c.Query("status"); status != "" {
		query = query.Where("status = ?", status)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取数据清理任务数量失败")
		return
	}

	var batches []model.NginxCollectBatch
	if err := query.Order("started_at DESC, id DESC").
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&batches).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取数据清理任务失败")
		return
	}

	sourceNames := h.loadSourceNames(batches)
	list := make([]gin.H, 0, len(batches))
	for _, batch := range batches {
		list = append(list, collectTaskPayload(batch, sourceNames[batch.SourceID]))
	}

	response.Success(c, gin.H{
		"list":     list,
		"total":    total,
		"page":     page,
		"pageSize": pageSize,
	})
}

func (h *Handler) ListRetentionCleanupAudits(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "20"))
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 20
	}
	query := h.db.Model(&model.NginxRetentionCleanupAudit{})
	if sourceID := c.Query("sourceId"); sourceID != "" {
		query = query.Where("source_id = ?", sourceID)
	}
	if status := c.Query("status"); status != "" {
		query = query.Where("status = ?", status)
	}
	if mode := c.Query("mode"); mode != "" {
		query = query.Where("mode = ?", mode)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取清理审计数量失败")
		return
	}
	var audits []model.NginxRetentionCleanupAudit
	if err := query.Order("started_at DESC, id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&audits).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取清理审计失败")
		return
	}
	response.Success(c, gin.H{"list": audits, "total": total, "page": page, "pageSize": pageSize})
}

func (h *Handler) RunDueRetentionCleanups(ctx context.Context) error {
	if !logpolicy.NginxDeletionEnabled(h.db) {
		return nil
	}
	now := time.Now()
	var sources []model.NginxSource
	if err := h.db.WithContext(ctx).
		Where("deleted_at IS NULL AND status = ? AND retention_auto_cleanup_enabled = ? AND (next_retention_cleanup_at IS NULL OR next_retention_cleanup_at <= ?)", 1, true, now).
		Order("next_retention_cleanup_at ASC, id ASC").
		Limit(10).
		Find(&sources).Error; err != nil {
		return err
	}
	for i := range sources {
		source := &sources[i]
		plan := buildSourceRetentionPlan(source, 0, now)
		runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		worker := *h
		worker.db = h.db.WithContext(runCtx)
		_, _, err := worker.executeRetentionCleanup(plan, "auto")
		cancel()
		updates := retentionScheduleUpdates(source, now)
		if err != nil {
			updates["next_retention_cleanup_at"] = now.Add(5 * time.Minute)
		}
		if dbErr := h.db.WithContext(ctx).Model(&model.NginxSource{}).Where("id = ?", source.ID).Updates(updates).Error; dbErr != nil && err == nil {
			return dbErr
		}
	}
	return nil
}

func normalizeRetentionDays(requested int, source *model.NginxSource) int {
	retentionDays := requested
	if retentionDays <= 0 && source != nil {
		retentionDays = source.RetentionDays
	}
	if retentionDays <= 0 {
		retentionDays = defaultRetentionDays
	}
	if retentionDays > maxRetentionDays {
		retentionDays = maxRetentionDays
	}
	return retentionDays
}

func buildRetentionCleanupPlan(sourceID uint, retentionDays, parseFailureRetentionDays int, now time.Time) retentionCleanupPlan {
	if retentionDays <= 0 {
		retentionDays = defaultRetentionDays
	}
	return buildSourceRetentionPlan(&model.NginxSource{ID: sourceID, RetentionDays: retentionDays, ParseFailureRetentionDays: parseFailureRetentionDays}, retentionDays, now)
}

func retentionDaysOr(value, fallback int) int {
	if value < 1 {
		return fallback
	}
	return min(value, maxRetentionDays)
}
func buildSourceRetentionPlan(source *model.NginxSource, requested int, now time.Time) retentionCleanupPlan {
	accessDays := normalizeRetentionDays(requested, source)
	taskDays := retentionDaysOr(source.TaskRetentionDays, 90)
	return retentionCleanupPlan{sourceID: source.ID, retentionDays: accessDays,
		detailCutoff:       now.AddDate(0, 0, -accessDays),
		securityCutoff:     now.AddDate(0, 0, -retentionDaysOr(source.SecurityRetentionDays, 30)),
		securityHighCutoff: now.AddDate(0, 0, -max(retentionDaysOr(source.SecurityHighRetentionDays, 90), retentionDaysOr(source.SecurityRetentionDays, 30))),
		sessionCutoff:      now.AddDate(0, 0, -retentionDaysOr(source.SessionRetentionDays, 14)),
		hourlyCutoff:       now.AddDate(0, 0, -retentionDaysOr(source.HourlyRetentionDays, 90)),
		dailyCutoff:        now.AddDate(0, 0, -retentionDaysOr(source.DailyRetentionDays, 180)),
		taskCutoff:         now.AddDate(0, 0, -taskDays), parseFailureCutoff: now.AddDate(0, 0, -retentionDaysOr(source.ParseFailureRetentionDays, taskDays))}
}

const expiredSecurity = "source_id = ? AND ((COALESCE(severity,'') NOT IN ('high','critical') AND detected_at < ?) OR (severity IN ('high','critical') AND detected_at < ?))"

func (h *Handler) inspectRetentionCleanup(plan retentionCleanupPlan) (*retentionCleanupResult, error) {
	result := newRetentionCleanupResult(plan)
	if h.repo.TableExists("nginx_access_logs") {
		count, err := countRetentionRows(h.db, &model.NginxAccessLog{}, "source_id = ? AND timestamp < ?", plan.sourceID, plan.detailCutoff)
		if err != nil {
			return nil, err
		}
		result.LegacyAccessLogRows = count
		if err := h.db.Model(&model.NginxAccessLog{}).Where("source_id = ?", plan.sourceID).Count(&result.LegacyStoredRows).Error; err != nil {
			return nil, err
		}
	}
	if h.repo.TableExists("nginx_fact_access_logs") {
		count, err := countRetentionRows(h.db, &model.NginxFactAccessLog{}, "source_id = ? AND timestamp < ?", plan.sourceID, plan.detailCutoff)
		if err != nil {
			return nil, err
		}
		result.FactAccessLogRows = count
	}
	if h.repo.TableExists("nginx_hourly_stats") {
		count, err := countRetentionRows(h.db, &model.NginxHourlyStats{}, "source_id = ? AND hour < ?", plan.sourceID, plan.hourlyCutoff)
		if err != nil {
			return nil, err
		}
		result.LegacyHourlyRows = count
	}
	if h.repo.TableExists("nginx_agg_hourly") {
		count, err := countRetentionRows(h.db, &model.NginxAggHourly{}, "source_id = ? AND hour < ?", plan.sourceID, plan.hourlyCutoff)
		if err != nil {
			return nil, err
		}
		result.AggHourlyRows = count
	}
	if h.repo.TableExists("nginx_agg_domain_daily") {
		count, err := countRetentionRows(h.db, &model.NginxAggDomainDaily{}, "source_id = ? AND date < ?", plan.sourceID, plan.dailyCutoff)
		if err != nil {
			return nil, err
		}
		result.AggDomainDailyRows = count
	}
	if h.repo.TableExists("nginx_sessions") {
		count, err := countRetentionRows(h.db, &model.NginxSession{}, "source_id = ? AND last_seen_at < ?", plan.sourceID, plan.sessionCutoff)
		if err != nil {
			return nil, err
		}
		result.SessionRows = count
	}
	if h.repo.TableExists("nginx_session_rebuild_jobs") {
		count, err := countRetentionRows(h.db, &model.NginxSessionRebuildJob{}, "source_id = ? AND started_at < ?", plan.sourceID, plan.taskCutoff)
		if err != nil {
			return nil, err
		}
		result.SessionRebuildJobRows = count
	}
	if h.repo.TableExists("nginx_security_events") {
		count, err := countRetentionRows(h.db, &model.NginxSecurityEvent{}, expiredSecurity, plan.sourceID, plan.securityCutoff, plan.securityHighCutoff)
		if err != nil {
			return nil, err
		}
		result.SecurityEventRows = count
	}
	if h.repo.TableExists("nginx_security_action_rules") {
		count, err := countRetentionRows(h.db, &model.NginxSecurityActionRule{}, "source_id = ? AND expires_at IS NOT NULL AND expires_at < ?", plan.sourceID, plan.taskCutoff)
		if err != nil {
			return nil, err
		}
		result.SecurityActionRows = count
	}
	if h.repo.TableExists("nginx_security_action_executions") {
		count, err := countRetentionRows(h.db, &model.NginxSecurityActionExecution{}, "source_id = ? AND started_at < ?", plan.sourceID, plan.taskCutoff)
		if err != nil {
			return nil, err
		}
		result.SecurityActionExecRows = count
	}
	if h.repo.TableExists("nginx_collect_batches") {
		count, err := countRetentionRows(h.db, &model.NginxCollectBatch{}, "source_id = ? AND started_at < ?", plan.sourceID, plan.taskCutoff)
		if err != nil {
			return nil, err
		}
		result.CollectBatchRows = count
	}
	if h.repo.TableExists("nginx_parse_failure_samples") {
		count, err := countRetentionRows(h.db, &model.NginxParseFailureSample{}, "source_id = ? AND created_at < ?", plan.sourceID, plan.parseFailureCutoff)
		if err != nil {
			return nil, err
		}
		result.ParseFailureRows = count
	}
	if h.repo.TableExists("nginx_import_audits") {
		count, err := countRetentionRows(h.db, &model.NginxImportAudit{}, "source_id = ? AND started_at < ?", plan.sourceID, plan.taskCutoff)
		if err != nil {
			return nil, err
		}
		result.ImportAuditRows = count
	}
	if h.repo.TableExists("nginx_export_audits") {
		count, err := countRetentionRows(h.db, &model.NginxExportAudit{}, "source_id = ? AND created_at < ?", plan.sourceID, plan.taskCutoff)
		if err != nil {
			return nil, err
		}
		result.ExportAuditRows = count
	}
	if h.repo.TableExists("nginx_report_tasks") {
		count, err := countRetentionRows(h.db, &model.NginxReportTask{}, "source_id = ? AND started_at < ?", plan.sourceID, plan.taskCutoff)
		if err != nil {
			return nil, err
		}
		result.ReportTaskRows = count
	}
	if h.repo.TableExists("nginx_report_subscription_audits") {
		count, err := countRetentionRows(h.db, &model.NginxReportSubscriptionAudit{}, "source_id = ? AND created_at < ?", plan.sourceID, plan.taskCutoff)
		if err != nil {
			return nil, err
		}
		result.ReportSubAuditRows = count
	}
	if h.repo.TableExists("nginx_retention_cleanup_audits") {
		count, err := countRetentionRows(h.db, &model.NginxRetentionCleanupAudit{}, "source_id = ? AND started_at < ?", plan.sourceID, plan.taskCutoff)
		if err != nil {
			return nil, err
		}
		result.RetentionAuditRows = count
	}
	if h.repo.TableExists("nginx_policy_change_audits") {
		count, err := countRetentionRows(h.db, &model.NginxPolicyChangeAudit{}, "source_id = ? AND created_at < ?", plan.sourceID, plan.taskCutoff)
		if err != nil {
			return nil, err
		}
		result.PolicyAuditRows = count
	}
	for _, table := range []string{"nginx_agg_daily", "nginx_daily_stats"} {
		if h.repo.TableExists(table) {
			var count int64
			if err := h.db.Table(table).Where("source_id=? AND date<?", plan.sourceID, plan.dailyCutoff).Count(&count).Error; err != nil {
				return nil, err
			}
			result.DailyRows += count
		}
	}
	if h.repo.TableExists("nginx_security_events") {
		if err := h.db.Model(&model.NginxSecurityEvent{}).Where("source_id=? AND severity IN ('high','critical') AND detected_at<?", plan.sourceID, plan.securityHighCutoff).Count(&result.SecurityHighRows).Error; err != nil {
			return nil, err
		}
	}
	result.DeletionExecutionEnabled = logpolicy.NginxDeletionEnabled(h.db)

	result.TotalRows = result.sumRows()
	return result, nil
}

func (h *Handler) executeRetentionCleanup(plan retentionCleanupPlan, mode string) (*model.NginxCollectBatch, *retentionCleanupResult, error) {
	if !logpolicy.NginxDeletionEnabled(h.db) {
		return nil, nil, fmt.Errorf("删除执行已暂停，请先查看清理预览")
	}
	startedAt := time.Now()
	if mode == "" {
		mode = "manual"
	}
	batch := &model.NginxCollectBatch{
		SourceID:    plan.sourceID,
		TriggerType: collectTriggerRetentionCleanup,
		Status:      collectBatchStatusRunning,
		FilePath:    retentionCleanupFileKey,
		OffsetStart: plan.detailCutoff.Unix(),
		OffsetEnd:   startedAt.Unix(),
		StartedAt:   startedAt,
	}
	if err := h.db.Create(batch).Error; err != nil {
		return nil, nil, err
	}
	audit := &model.NginxRetentionCleanupAudit{
		SourceID:       plan.sourceID,
		Mode:           mode,
		CollectBatchID: batch.ID,
		RetentionDays:  plan.retentionDays,
		DetailCutoff:   plan.detailCutoff,
		HourlyCutoff:   plan.hourlyCutoff,
		TaskCutoff:     plan.taskCutoff,
		Status:         collectBatchStatusRunning,
		StartedAt:      startedAt,
	}
	_ = h.db.Create(audit).Error

	result := newRetentionCleanupResult(plan)
	if mode != "auto" {
		var err error
		result, err = h.inspectRetentionCleanup(plan)
		if err != nil {
			h.markRetentionCleanupBatchFailed(batch, err.Error())
			h.finishRetentionCleanupAudit(audit, result, collectBatchStatusFailed, err.Error())
			return batch, nil, err
		}
	}

	// Each delete batch commits separately. Holding every table's deletions in
	// one transaction can exhaust InnoDB's lock memory and block Agent reports.
	deleted, err := h.deleteRetentionRows(h.db, plan)
	result.DeletedRows = deleted
	if mode == "auto" {
		result.TotalRows = deleted
	}
	batch.LineTotal = result.TotalRows
	batch.LineInserted = deleted
	if err != nil {
		h.markRetentionCleanupBatchFailed(batch, err.Error())
		h.finishRetentionCleanupAudit(audit, result, collectBatchStatusFailed, err.Error())
		return batch, nil, err
	}
	now := time.Now()
	batch.Status = collectBatchStatusSuccess
	batch.LineParsed = result.TotalRows
	batch.ErrorMessage = truncateString(result.summary(), 1000)
	if mode == "auto" {
		batch.ErrorMessage = fmt.Sprintf("按留存策略分批清理 %d 条", deleted)
	}
	batch.FinishedAt = &now
	if err := h.db.Save(batch).Error; err != nil {
		h.markRetentionCleanupBatchFailed(batch, err.Error())
		h.finishRetentionCleanupAudit(audit, result, collectBatchStatusFailed, err.Error())
		return batch, nil, err
	}
	h.finishRetentionCleanupAudit(audit, result, collectBatchStatusSuccess, "")
	return batch, result, nil
}

func (h *Handler) deleteRetentionRows(tx *gorm.DB, plan retentionCleanupPlan) (int64, error) {
	var deleted int64
	if h.repo.TableExists("nginx_access_logs") {
		rows, err := deleteRetentionRows(tx, &model.NginxAccessLog{}, "source_id = ? AND timestamp < ?", plan.sourceID, plan.detailCutoff)
		if err != nil {
			return deleted + rows, err
		}
		deleted += rows
	}
	if h.repo.TableExists("nginx_fact_access_logs") {
		rows, err := deleteRetentionRows(tx, &model.NginxFactAccessLog{}, "source_id = ? AND timestamp < ?", plan.sourceID, plan.detailCutoff)
		if err != nil {
			return deleted + rows, err
		}
		deleted += rows
	}
	if h.repo.TableExists("nginx_hourly_stats") {
		rows, err := deleteRetentionRows(tx, &model.NginxHourlyStats{}, "source_id = ? AND hour < ?", plan.sourceID, plan.hourlyCutoff)
		if err != nil {
			return deleted + rows, err
		}
		deleted += rows
	}
	if h.repo.TableExists("nginx_agg_hourly") {
		rows, err := deleteRetentionRows(tx, &model.NginxAggHourly{}, "source_id = ? AND hour < ?", plan.sourceID, plan.hourlyCutoff)
		if err != nil {
			return deleted + rows, err
		}
		deleted += rows
	}
	if h.repo.TableExists("nginx_agg_domain_daily") {
		rows, err := deleteRetentionRows(tx, &model.NginxAggDomainDaily{}, "source_id = ? AND date < ?", plan.sourceID, plan.dailyCutoff)
		if err != nil {
			return deleted + rows, err
		}
		deleted += rows
	}
	if h.repo.TableExists("nginx_sessions") {
		rows, err := deleteRetentionRows(tx, &model.NginxSession{}, "source_id = ? AND last_seen_at < ?", plan.sourceID, plan.sessionCutoff)
		if err != nil {
			return deleted + rows, err
		}
		deleted += rows
	}
	if h.repo.TableExists("nginx_security_events") {
		rows, err := deleteRetentionRows(tx, &model.NginxSecurityEvent{}, expiredSecurity, plan.sourceID, plan.securityCutoff, plan.securityHighCutoff)
		if err != nil {
			return deleted + rows, err
		}
		deleted += rows
	}
	if h.repo.TableExists("nginx_security_action_rules") {
		rows, err := deleteRetentionRows(tx, &model.NginxSecurityActionRule{}, "source_id = ? AND expires_at IS NOT NULL AND expires_at < ?", plan.sourceID, plan.taskCutoff)
		if err != nil {
			return deleted + rows, err
		}
		deleted += rows
	}
	if h.repo.TableExists("nginx_security_action_executions") {
		rows, err := deleteRetentionRows(tx, &model.NginxSecurityActionExecution{}, "source_id = ? AND started_at < ?", plan.sourceID, plan.taskCutoff)
		if err != nil {
			return deleted + rows, err
		}
		deleted += rows
	}
	if h.repo.TableExists("nginx_session_rebuild_jobs") {
		rows, err := deleteRetentionRows(tx, &model.NginxSessionRebuildJob{}, "source_id = ? AND started_at < ?", plan.sourceID, plan.taskCutoff)
		if err != nil {
			return deleted + rows, err
		}
		deleted += rows
	}
	if h.repo.TableExists("nginx_collect_batches") {
		rows, err := deleteRetentionRows(tx, &model.NginxCollectBatch{}, "source_id = ? AND started_at < ?", plan.sourceID, plan.taskCutoff)
		if err != nil {
			return deleted + rows, err
		}
		deleted += rows
	}
	if h.repo.TableExists("nginx_parse_failure_samples") {
		rows, err := deleteRetentionRows(tx, &model.NginxParseFailureSample{}, "source_id = ? AND created_at < ?", plan.sourceID, plan.parseFailureCutoff)
		if err != nil {
			return deleted + rows, err
		}
		deleted += rows
	}
	if h.repo.TableExists("nginx_import_audits") {
		rows, err := deleteRetentionRows(tx, &model.NginxImportAudit{}, "source_id = ? AND started_at < ?", plan.sourceID, plan.taskCutoff)
		if err != nil {
			return deleted + rows, err
		}
		deleted += rows
	}
	if h.repo.TableExists("nginx_export_audits") {
		rows, err := deleteRetentionRows(tx, &model.NginxExportAudit{}, "source_id = ? AND created_at < ?", plan.sourceID, plan.taskCutoff)
		if err != nil {
			return deleted + rows, err
		}
		deleted += rows
	}
	if h.repo.TableExists("nginx_report_tasks") {
		rows, err := deleteRetentionRows(tx, &model.NginxReportTask{}, "source_id = ? AND started_at < ?", plan.sourceID, plan.taskCutoff)
		if err != nil {
			return deleted + rows, err
		}
		deleted += rows
	}
	if h.repo.TableExists("nginx_report_subscription_audits") {
		rows, err := deleteRetentionRows(tx, &model.NginxReportSubscriptionAudit{}, "source_id = ? AND created_at < ?", plan.sourceID, plan.taskCutoff)
		if err != nil {
			return deleted + rows, err
		}
		deleted += rows
	}
	if h.repo.TableExists("nginx_retention_cleanup_audits") {
		rows, err := deleteRetentionRows(tx, &model.NginxRetentionCleanupAudit{}, "source_id = ? AND started_at < ?", plan.sourceID, plan.taskCutoff)
		if err != nil {
			return deleted + rows, err
		}
		deleted += rows
	}
	if h.repo.TableExists("nginx_policy_change_audits") {
		rows, err := deleteRetentionRows(tx, &model.NginxPolicyChangeAudit{}, "source_id = ? AND created_at < ?", plan.sourceID, plan.taskCutoff)
		if err != nil {
			return deleted + rows, err
		}
		deleted += rows
	}
	for _, target := range []struct {
		table string
		value interface{}
	}{{"nginx_agg_daily", &model.NginxAggDaily{}}, {"nginx_daily_stats", &model.NginxDailyStats{}}} {
		if h.repo.TableExists(target.table) {
			rows, err := deleteRetentionRows(tx, target.value, "source_id=? AND date<?", plan.sourceID, plan.dailyCutoff)
			deleted += rows
			if err != nil {
				return deleted, err
			}
		}
	}

	return deleted, nil
}

func newRetentionCleanupResult(plan retentionCleanupPlan) *retentionCleanupResult {
	return &retentionCleanupResult{
		SecurityCutoff: plan.securityCutoff, SecurityHighCutoff: plan.securityHighCutoff, SessionCutoff: plan.sessionCutoff, DailyCutoff: plan.dailyCutoff,
		SourceID:           plan.sourceID,
		RetentionDays:      plan.retentionDays,
		DetailCutoff:       plan.detailCutoff,
		HourlyCutoff:       plan.hourlyCutoff,
		TaskCutoff:         plan.taskCutoff,
		ParseFailureCutoff: plan.parseFailureCutoff,
	}
}

func (r *retentionCleanupResult) sumRows() int64 {
	return r.DailyRows + r.LegacyAccessLogRows +
		r.FactAccessLogRows +
		r.LegacyHourlyRows +
		r.AggHourlyRows +
		r.AggDomainDailyRows +
		r.SessionRows +
		r.SessionRebuildJobRows +
		r.SecurityEventRows +
		r.SecurityActionRows +
		r.SecurityActionExecRows +
		r.CollectBatchRows +
		r.ParseFailureRows +
		r.ImportAuditRows +
		r.ExportAuditRows +
		r.ReportTaskRows +
		r.ReportSubAuditRows +
		r.RetentionAuditRows +
		r.PolicyAuditRows
}

func (r *retentionCleanupResult) summary() string {
	return fmt.Sprintf(
		"清理访问日志 %d 条、事实日志 %d 条、小时统计 %d 条、小时聚合 %d 条、域名日聚合 %d 条、会话 %d 条、会话重算任务 %d 条、安全事件 %d 条、安全处置规则 %d 条、安全处置执行 %d 条、采集任务 %d 条、解析失败样例 %d 条、导入审计 %d 条、导出审计 %d 条、报表任务 %d 条、报表订阅审计 %d 条、清理审计 %d 条、策略审计 %d 条",
		r.LegacyAccessLogRows,
		r.FactAccessLogRows,
		r.LegacyHourlyRows,
		r.AggHourlyRows,
		r.AggDomainDailyRows,
		r.SessionRows,
		r.SessionRebuildJobRows,
		r.SecurityEventRows,
		r.SecurityActionRows,
		r.SecurityActionExecRows,
		r.CollectBatchRows,
		r.ParseFailureRows,
		r.ImportAuditRows,
		r.ExportAuditRows,
		r.ReportTaskRows,
		r.ReportSubAuditRows,
		r.RetentionAuditRows,
		r.PolicyAuditRows,
	)
}

func countRetentionRows(db *gorm.DB, modelValue interface{}, query string, args ...interface{}) (int64, error) {
	var count int64
	err := retentionRowsQuery(db, modelValue, query, args...).Count(&count).Error
	return count, err
}

func deleteRetentionRows(db *gorm.DB, modelValue interface{}, query string, args ...interface{}) (int64, error) {
	var deleted int64
	base := retentionRowsQuery(db, modelValue, query, args...)
	if base.Error != nil {
		return 0, base.Error
	}
	deadline := time.Now().Add(2 * time.Minute)
	var lastID uint64
	var lastTimestamp time.Time
	_, facts := modelValue.(*model.NginxFactAccessLog)
	for {
		if !logpolicy.NginxDeletionEnabled(db) {
			return deleted, fmt.Errorf("删除执行已暂停")
		}
		if time.Now().After(deadline) {
			return deleted, errRetentionBudget
		}
		// Select without locking, then delete only these primary keys. DELETE
		// ... LIMIT alone may still lock an unindexed predicate's entire scan.
		var ids []uint64
		batchCtx, cancel := context.WithTimeout(db.Statement.Context, 15*time.Second)
		q := base.Session(&gorm.Session{}).WithContext(batchCtx)
		var selectErr error
		if facts {
			if !lastTimestamp.IsZero() {
				q = q.Where("(timestamp,id)>(?,?)", lastTimestamp, lastID)
			}
			var batch []struct {
				ID        uint64
				Timestamp time.Time
			}
			selectErr = q.Select("id,timestamp").Order("timestamp,id").Limit(retentionDeleteBatchSize).Scan(&batch).Error
			for _, row := range batch {
				ids = append(ids, row.ID)
			}
			if len(batch) > 0 {
				lastTimestamp = batch[len(batch)-1].Timestamp
			}
		} else {
			selectErr = q.Where("id>?", lastID).Order("id").Limit(retentionDeleteBatchSize).Pluck("id", &ids).Error
		}
		if selectErr != nil {
			cancel()
			return deleted, selectErr
		}
		if len(ids) == 0 {
			cancel()
			return deleted, nil
		}
		// Recheck the cutoff in case another writer changed a selected row.
		result := base.Session(&gorm.Session{}).WithContext(batchCtx).Where("id IN ?", ids).Delete(modelValue)
		cancel()
		deleted += result.RowsAffected
		if result.Error != nil {
			return deleted, result.Error
		}
		if result.RowsAffected == 0 {
			return deleted, nil
		}
		lastID = ids[len(ids)-1]
		select {
		case <-db.Statement.Context.Done():
			return deleted, db.Statement.Context.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}

func retentionRowsQuery(db *gorm.DB, value interface{}, predicate string, args ...interface{}) *gorm.DB {
	q := db.Model(value).Where(predicate, args...)
	stmt := &gorm.Statement{DB: db}
	if err := stmt.Parse(value); err != nil {
		q.AddError(err)
		return q
	}
	switch stmt.Table {
	case "nginx_security_action_rules", "nginx_security_action_executions", "nginx_report_tasks", "nginx_report_subscription_audits", "nginx_policy_change_audits", "nginx_import_audits", "nginx_export_audits", "nginx_retention_cleanup_audits":
		// Log expiration must not erase operator decisions or report evidence.
		return q.Where("1=0")
	case "nginx_fact_access_logs":
		if db.Migrator().HasTable("nginx_security_events") {
			q = q.Where("NOT EXISTS (SELECT 1 FROM nginx_security_events evidence WHERE evidence.fact_id=nginx_fact_access_logs.id)")
		}
		if db.Migrator().HasTable("nginx_sessions") {
			q = q.Where("NOT EXISTS (SELECT 1 FROM nginx_sessions boundary WHERE boundary.first_fact_id=nginx_fact_access_logs.id)")
			q = q.Where("NOT EXISTS (SELECT 1 FROM nginx_sessions boundary WHERE boundary.last_fact_id=nginx_fact_access_logs.id)")
		}
	case "nginx_security_events":
		q = q.Where(logpolicy.NginxEventEvidenceGuard(db, "nginx_security_events"))
	case "nginx_collect_batches":
		q = q.Where("status NOT IN ('running','pending')")
		for _, table := range []string{"nginx_fact_access_logs", "nginx_security_events", "nginx_parse_failure_samples"} {
			if db.Migrator().HasTable(table) {
				q = q.Where("NOT EXISTS (SELECT 1 FROM " + table + " evidence WHERE evidence.collect_batch_id=nginx_collect_batches.id)")
			}
		}
	case "nginx_session_rebuild_jobs":
		q = q.Where("status NOT IN ('running','pending')")
	}
	return q
}

func (h *Handler) markRetentionCleanupBatchFailed(batch *model.NginxCollectBatch, message string) {
	now := time.Now()
	batch.Status = collectBatchStatusFailed
	batch.ErrorMessage = truncateString(message, 1000)
	batch.FinishedAt = &now
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = h.db.WithContext(ctx).Save(batch).Error
}

func (h *Handler) finishRetentionCleanupAudit(audit *model.NginxRetentionCleanupAudit, result *retentionCleanupResult, status, message string) {
	if audit == nil || audit.ID == 0 {
		return
	}
	now := time.Now()
	audit.Status = status
	audit.ErrorMessage = truncateString(message, 1000)
	if result != nil {
		audit.RowsMatched = result.TotalRows
		audit.RowsDeleted = result.DeletedRows
	}
	audit.FinishedAt = &now
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = h.db.WithContext(ctx).Save(audit).Error
}

func retentionScheduleUpdates(source *model.NginxSource, now time.Time) map[string]interface{} {
	intervalHours := source.RetentionCleanupIntervalHour
	if intervalHours <= 0 {
		intervalHours = 24
	}
	if intervalHours < 1 {
		intervalHours = 1
	}
	if intervalHours > 24*30 {
		intervalHours = 24 * 30
	}
	next := now.Add(time.Duration(intervalHours) * time.Hour)
	return map[string]interface{}{
		"last_retention_cleanup_at": now,
		"next_retention_cleanup_at": next,
	}
}
