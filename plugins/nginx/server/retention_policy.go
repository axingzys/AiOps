package server

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/pkg/logpolicy"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type retentionPolicyRow struct {
	ID                          uint       `json:"id"`
	Name                        string     `json:"name"`
	Status                      int        `json:"status"`
	RetentionDays               int        `json:"retentionDays"`
	SecurityRetentionDays       int        `json:"securityRetentionDays"`
	SecurityHighRetentionDays   int        `json:"securityHighRetentionDays"`
	SessionRetentionDays        int        `json:"sessionRetentionDays"`
	HourlyRetentionDays         int        `json:"hourlyRetentionDays"`
	DailyRetentionDays          int        `json:"dailyRetentionDays"`
	TaskRetentionDays           int        `json:"taskRetentionDays"`
	ParseFailureRetentionDays   int        `json:"parseFailureRetentionDays"`
	RetentionAutoCleanupEnabled bool       `json:"retentionAutoCleanupEnabled"`
	NextRetentionCleanupAt      *time.Time `json:"nextRetentionCleanupAt"`
	ExcludeAgentLogSuccess      bool       `json:"excludeAgentLogSuccess"`
	CleanupStatus               string     `json:"cleanupStatus"`
	CleanupStartedAt            *time.Time `json:"cleanupStartedAt"`
	CleanupRowsDeleted          int64      `json:"cleanupRowsDeleted"`
}

func (h *Handler) ListRetentionPolicies(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermSourceManage) {
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	page = max(1, page)
	const pageSize = 20
	query := h.db.WithContext(c.Request.Context()).Table("nginx_sources AS source").Where("source.deleted_at IS NULL")
	var total int64
	if err := query.Count(&total).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "读取 Nginx 数据源数量失败")
		return
	}
	page = min(page, max(1, int((total+pageSize-1)/pageSize)))
	rows := make([]retentionPolicyRow, 0, pageSize)
	if err := query.Select(`
		source.id, source.name, source.status, source.retention_days, source.parse_failure_retention_days, source.retention_auto_cleanup_enabled,
		source.security_retention_days, source.security_high_retention_days, source.session_retention_days, source.hourly_retention_days, source.daily_retention_days, source.task_retention_days, source.next_retention_cleanup_at, source.exclude_agent_log_success,
		COALESCE(audit.status, '') AS cleanup_status, audit.started_at AS cleanup_started_at,
		COALESCE(audit.rows_deleted, 0) AS cleanup_rows_deleted`).
		Joins(`LEFT JOIN nginx_retention_cleanup_audits AS audit ON audit.id = (
			SELECT latest.id FROM nginx_retention_cleanup_audits AS latest
			WHERE latest.source_id = source.id ORDER BY latest.started_at DESC, latest.id DESC LIMIT 1)`).
		Order("source.id ASC").Offset((page - 1) * pageSize).Limit(pageSize).Scan(&rows).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "读取 Nginx 留存策略失败")
		return
	}
	for i := range rows {
		if rows[i].RetentionDays < 1 {
			rows[i].RetentionDays = defaultRetentionDays
		}
	}
	response.Success(c, gin.H{"list": rows, "total": total, "page": page, "pageSize": pageSize, "deletionExecutionEnabled": logpolicy.NginxDeletionEnabled(h.db)})
}

type retentionPolicyUpdate struct {
	SourceIDs                 []uint `json:"sourceIds" binding:"required,min=1,max=100,dive,gt=0"`
	RetentionDays             *int   `json:"retentionDays" binding:"omitempty,min=1,max=3650"`
	SecurityRetentionDays     *int   `json:"securityRetentionDays" binding:"omitempty,min=1,max=3650"`
	SecurityHighRetentionDays *int   `json:"securityHighRetentionDays" binding:"omitempty,min=1,max=3650"`
	SessionRetentionDays      *int   `json:"sessionRetentionDays" binding:"omitempty,min=1,max=3650"`
	HourlyRetentionDays       *int   `json:"hourlyRetentionDays" binding:"omitempty,min=1,max=3650"`
	DailyRetentionDays        *int   `json:"dailyRetentionDays" binding:"omitempty,min=1,max=3650"`
	TaskRetentionDays         *int   `json:"taskRetentionDays" binding:"omitempty,min=1,max=3650"`
	ParseFailureRetentionDays *int   `json:"parseFailureRetentionDays" binding:"omitempty,min=0,max=3650"`
	AutoCleanupEnabled        *bool  `json:"autoCleanupEnabled"`
	ExcludeAgentLogSuccess    *bool  `json:"excludeAgentLogSuccess"`
}

func (h *Handler) UpdateRetentionPolicies(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermSourceManage) {
		return
	}
	var req retentionPolicyUpdate
	if c.ShouldBindJSON(&req) != nil || (req.RetentionDays == nil && req.SecurityRetentionDays == nil && req.SecurityHighRetentionDays == nil && req.SessionRetentionDays == nil && req.HourlyRetentionDays == nil && req.DailyRetentionDays == nil && req.TaskRetentionDays == nil && req.ParseFailureRetentionDays == nil && req.AutoCleanupEnabled == nil && req.ExcludeAgentLogSuccess == nil) {
		response.ErrorCode(c, http.StatusBadRequest, "请选择数据源并填写留存设置")
		return
	}
	if (req.RetentionDays != nil || req.SecurityRetentionDays != nil || req.SecurityHighRetentionDays != nil || req.SessionRetentionDays != nil || req.HourlyRetentionDays != nil || req.DailyRetentionDays != nil || req.TaskRetentionDays != nil || req.ParseFailureRetentionDays != nil || req.AutoCleanupEnabled != nil) && !h.requireNginxPermission(c, nginxPermCleanupRun) {
		return
	}
	ids := make(map[uint]struct{}, len(req.SourceIDs))
	for _, id := range req.SourceIDs {
		ids[id] = struct{}{}
	}
	type change struct {
		before, after model.NginxSource
	}
	var changes []change
	err := h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var sources []model.NginxSource
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id IN ?", req.SourceIDs).Order("id ASC").Find(&sources).Error; err != nil {
			return err
		}
		if len(sources) != len(ids) {
			return gorm.ErrRecordNotFound
		}
		for _, source := range sources {
			before := source
			updates := make(map[string]interface{}, 5)
			if req.RetentionDays != nil && source.RetentionDays != *req.RetentionDays {
				source.RetentionDays = *req.RetentionDays
				updates["retention_days"] = source.RetentionDays
			}
			if req.SecurityRetentionDays != nil {
				source.SecurityRetentionDays = *req.SecurityRetentionDays
				updates["security_retention_days"] = source.SecurityRetentionDays
			}
			if req.SecurityHighRetentionDays != nil {
				source.SecurityHighRetentionDays = *req.SecurityHighRetentionDays
				updates["security_high_retention_days"] = source.SecurityHighRetentionDays
			}
			if req.SessionRetentionDays != nil {
				source.SessionRetentionDays = *req.SessionRetentionDays
				updates["session_retention_days"] = source.SessionRetentionDays
			}
			if req.HourlyRetentionDays != nil {
				source.HourlyRetentionDays = *req.HourlyRetentionDays
				updates["hourly_retention_days"] = source.HourlyRetentionDays
			}
			if req.DailyRetentionDays != nil {
				source.DailyRetentionDays = *req.DailyRetentionDays
				updates["daily_retention_days"] = source.DailyRetentionDays
			}
			if req.TaskRetentionDays != nil {
				source.TaskRetentionDays = *req.TaskRetentionDays
				updates["task_retention_days"] = source.TaskRetentionDays
			}
			if req.ParseFailureRetentionDays != nil && source.ParseFailureRetentionDays != *req.ParseFailureRetentionDays {
				source.ParseFailureRetentionDays = *req.ParseFailureRetentionDays
				updates["parse_failure_retention_days"] = source.ParseFailureRetentionDays
			}
			if req.AutoCleanupEnabled != nil && source.RetentionAutoCleanupEnabled != *req.AutoCleanupEnabled {
				source.RetentionAutoCleanupEnabled = *req.AutoCleanupEnabled
				updates["retention_auto_cleanup_enabled"] = source.RetentionAutoCleanupEnabled
				updates["next_retention_cleanup_at"] = nil
			}
			if req.ExcludeAgentLogSuccess != nil && source.ExcludeAgentLogSuccess != *req.ExcludeAgentLogSuccess {
				source.ExcludeAgentLogSuccess = *req.ExcludeAgentLogSuccess
				updates["exclude_agent_log_success"] = source.ExcludeAgentLogSuccess
			}
			if len(updates) == 0 {
				continue
			}
			if err := tx.Model(&model.NginxSource{}).Where("id = ?", source.ID).Updates(updates).Error; err != nil {
				return err
			}
			changes = append(changes, change{before: before, after: source})
		}
		return nil
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		response.ErrorCode(c, http.StatusNotFound, "所选数据源已变更，请刷新后重试")
		return
	}
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "保存 Nginx 留存策略失败")
		return
	}
	for i := range changes {
		h.recordSourcePolicyAudits(c, &changes[i].before, &changes[i].after)
	}
	response.Success(c, gin.H{"updated": len(changes)})
}
