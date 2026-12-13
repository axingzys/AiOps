package server

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
)

func (h *Handler) ExportAccessLogs(c *gin.Context) {
	sourceID, _ := strconv.ParseUint(c.Query("sourceId"), 10, 32)
	if sourceID == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "请指定数据源ID")
		return
	}
	source, err := h.repo.GetSourceByID(uint(sourceID))
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "数据源不存在")
		return
	}
	if !h.requireSourceReadAccess(c, source) {
		return
	}
	rawExport := c.Query("raw") == "true" || c.Query("raw") == "1"
	if rawExport && !h.currentUserIsAdmin(c) {
		response.ErrorCode(c, http.StatusForbidden, "原始日志导出仅限管理员")
		return
	}

	audit := &model.NginxExportAudit{
		SourceID:     source.ID,
		UserID:       rbac.GetUserID(c),
		Username:     rbac.GetUsername(c),
		ExportType:   "access_logs",
		Format:       "csv",
		RawExport:    rawExport,
		MaskedExport: !rawExport,
		Status:       collectBatchStatusRunning,
		StartedAt:    time.Now(),
	}
	filterSummary := h.exportFilterSummary(c)
	audit.FilterSummary = filterSummary
	_ = h.db.Create(audit).Error

	logs, total, err := h.loadExportAccessLogs(c, source)
	if err != nil {
		h.finishExportAudit(audit, collectBatchStatusFailed, 0, err.Error())
		response.ErrorCode(c, http.StatusInternalServerError, "导出访问日志失败: "+err.Error())
		return
	}
	if !rawExport {
		maskAccessLogsForSource(source, logs)
	}

	var buf bytes.Buffer
	writer := csv.NewWriter(&buf)
	_ = writer.Write([]string{"timestamp", "remote_addr", "original_remote_addr", "real_ip_source", "method", "uri", "status", "body_bytes_sent", "request_time", "host", "referer", "user_agent"})
	for _, item := range logs {
		_ = writer.Write([]string{
			item.Timestamp.Format(time.RFC3339),
			item.RemoteAddr,
			item.OriginalRemoteAddr,
			item.RealIPSource,
			item.Method,
			item.URI,
			strconv.Itoa(item.Status),
			strconv.FormatInt(item.BodyBytesSent, 10),
			strconv.FormatFloat(item.RequestTime, 'f', 3, 64),
			item.Host,
			item.HTTPReferer,
			item.HTTPUserAgent,
		})
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		h.finishExportAudit(audit, collectBatchStatusFailed, 0, err.Error())
		response.ErrorCode(c, http.StatusInternalServerError, "生成 CSV 失败")
		return
	}

	h.finishExportAudit(audit, collectBatchStatusSuccess, total, "")
	filename := fmt.Sprintf("nginx_access_logs_%d_%s.csv", source.ID, time.Now().Format("20060102150405"))
	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	c.String(http.StatusOK, "\ufeff"+buf.String())
}

func (h *Handler) ListExportAudits(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "20"))
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 20
	}
	query := h.db.Model(&model.NginxExportAudit{})
	if allowedIDs, isAdmin, err := h.accessibleSourceIDs(c); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "校验数据源权限失败")
		return
	} else if !isAdmin {
		if len(allowedIDs) == 0 {
			response.Success(c, gin.H{"list": []model.NginxExportAudit{}, "total": 0, "page": page, "pageSize": pageSize})
			return
		}
		query = query.Where("source_id IN ?", allowedIDs)
	}
	if sourceID := c.Query("sourceId"); sourceID != "" {
		query = query.Where("source_id = ?", sourceID)
	}
	if exportType := c.Query("exportType"); exportType != "" {
		query = query.Where("export_type = ?", exportType)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取导出审计数量失败")
		return
	}
	var audits []model.NginxExportAudit
	if err := query.Order("started_at DESC, id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&audits).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取导出审计失败")
		return
	}
	response.Success(c, gin.H{"list": audits, "total": total, "page": page, "pageSize": pageSize})
}

func (h *Handler) loadExportAccessLogs(c *gin.Context, source *model.NginxSource) ([]model.NginxAccessLog, int64, error) {
	var startTime, endTime *time.Time
	if st := c.Query("startTime"); st != "" {
		if t, err := parseFlexibleTime(st); err == nil {
			startTime = &t
		}
	}
	if et := c.Query("endTime"); et != "" {
		if t, err := parseFlexibleTime(et); err == nil {
			endTime = &t
		}
	}
	filters := make(map[string]interface{})
	if v := c.Query("remoteAddr"); v != "" {
		filters["remoteAddr"] = v
	}
	if v := c.Query("uri"); v != "" {
		filters["uri"] = v
	}
	if v := c.Query("status"); v != "" {
		if s, err := strconv.Atoi(v); err == nil {
			filters["status"] = s
		}
	}
	if v := c.Query("method"); v != "" {
		filters["method"] = v
	}
	if v := c.Query("host"); v != "" {
		filters["host"] = v
	}
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "10000"))
	if limit <= 0 || limit > 50000 {
		limit = 10000
	}
	logs, total, _, err := h.repo.ListAccessLogs(source.ID, 1, limit, startTime, endTime, filters)
	return logs, total, err
}

func (h *Handler) exportFilterSummary(c *gin.Context) string {
	values := map[string]string{}
	for _, key := range []string{"sourceId", "startTime", "endTime", "remoteAddr", "uri", "status", "method", "host", "raw", "limit"} {
		if value := c.Query(key); value != "" {
			values[key] = value
		}
	}
	data, _ := json.Marshal(values)
	return string(data)
}

func (h *Handler) finishExportAudit(audit *model.NginxExportAudit, status string, rows int64, message string) {
	if audit == nil || audit.ID == 0 {
		return
	}
	now := time.Now()
	audit.Status = status
	audit.RowCount = rows
	audit.ErrorMessage = truncateString(message, 1000)
	audit.FinishedAt = &now
	expires := now.Add(24 * time.Hour)
	audit.ExpiresAt = &expires
	_ = h.db.Save(audit).Error
}

func (h *Handler) currentUserIsAdmin(c *gin.Context) bool {
	userID := rbac.GetUserID(c)
	if userID == 0 {
		return false
	}
	var count int64
	if err := h.db.Table("sys_user_role AS ur").
		Joins("JOIN sys_role AS r ON ur.role_id = r.id AND r.status = 1 AND r.deleted_at IS NULL").
		Joins("JOIN sys_user AS u ON ur.user_id = u.id AND u.status = 1 AND u.deleted_at IS NULL").
		Where("ur.user_id = ? AND r.code = ?", userID, "admin").
		Count(&count).Error; err != nil {
		return false
	}
	return count > 0
}
